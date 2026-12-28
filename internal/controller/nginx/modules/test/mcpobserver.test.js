import { default as mcp } from '../src/mcpobserver.js';
import { describe, expect, it } from 'vitest';

// Creates an NGINX HTTP Request Object for testing js_body_filter handlers.
function createRequest(
	headersOut = { 'Content-Type': 'application/json' },
	variables = { [mcp.SAMPLED_VAR]: 'on' },
) {
	const r = {
		headersOut,
		variables,
		sent: [],
		doneCalled: false,
		sendBuffer(data, flags) {
			r.sent.push({ data, flags });
		},
		done() {
			r.doneCalled = true;
		},
	};
	return r;
}

function expectVariablesUnset(r) {
	expect(r.variables[mcp.RPC_STATUS_CODE_VAR]).to.equal(undefined);
	expect(r.variables[mcp.SERVER_NAME_VAR]).to.equal(undefined);
	expect(r.variables[mcp.RESPONSE_ERROR_VAR]).to.equal(undefined);
}

function send(r, chunks) {
	chunks.forEach((chunk, i) => {
		mcp.observe(r, Buffer.from(chunk), { last: i === chunks.length - 1 });
	});
}

describe('extract', () => {
	const tests = [
		{
			name: 'returns the JSON-RPC error code',
			msg: { jsonrpc: '2.0', id: 1, error: { code: -32602, message: 'bad' } },
			expected: { rpcStatusCode: '-32602', serverName: '', errorType: '-32602' },
		},
		{
			name: 'returns the server name from an initialize result',
			msg: { jsonrpc: '2.0', id: 1, result: { serverInfo: { name: 'weather' } } },
			expected: { rpcStatusCode: '', serverName: 'weather', errorType: '' },
		},
		{
			name: 'returns empty values for a successful result',
			msg: { jsonrpc: '2.0', id: 1, result: { content: [] } },
			expected: { rpcStatusCode: '', serverName: '', errorType: '' },
		},
		{
			name: 'returns empty values when jsonrpc is not 2.0',
			msg: { id: 1, error: { code: -32602 } },
			expected: { rpcStatusCode: '', serverName: '', errorType: '' },
		},
		{
			name: 'returns empty values for a non-integer error code',
			msg: { jsonrpc: '2.0', id: 1, error: { code: 'x' } },
			expected: { rpcStatusCode: '', serverName: '', errorType: '' },
		},
		{
			name: 'returns empty values for a non-string server name',
			msg: { jsonrpc: '2.0', id: 1, result: { serverInfo: { name: 5 } } },
			expected: { rpcStatusCode: '', serverName: '', errorType: '' },
		},
		{
			name: 'returns empty values for an array',
			msg: [{ jsonrpc: '2.0', id: 1, error: { code: -32602 } }],
			expected: { rpcStatusCode: '', serverName: '', errorType: '' },
		},
		{
			name: 'returns _OTHER for a tool result with isError true',
			msg: { jsonrpc: '2.0', id: 1, result: { content: [], isError: true } },
			expected: { rpcStatusCode: '', serverName: '', errorType: '_OTHER' },
		},
		{
			name: 'returns an empty error type for a tool result with isError false',
			msg: { jsonrpc: '2.0', id: 1, result: { content: [], isError: false } },
			expected: { rpcStatusCode: '', serverName: '', errorType: '' },
		},
		{
			name: 'returns an empty error type when isError is not a boolean',
			msg: { jsonrpc: '2.0', id: 1, result: { content: [], isError: 'true' } },
			expected: { rpcStatusCode: '', serverName: '', errorType: '' },
		},
		{
			name: 'returns an empty error type for isError when jsonrpc is not 2.0',
			msg: { id: 1, result: { isError: true } },
			expected: { rpcStatusCode: '', serverName: '', errorType: '' },
		},
		{
			name: 'returns empty values for an error without a code',
			msg: { jsonrpc: '2.0', id: 1, error: { message: 'bad' } },
			expected: { rpcStatusCode: '', serverName: '', errorType: '' },
		},
		{
			name: 'returns empty values for null',
			msg: null,
			expected: { rpcStatusCode: '', serverName: '', errorType: '' },
		},
	];

	tests.forEach((test) => {
		it(test.name, () => {
			expect(mcp.extract(test.msg)).to.deep.equal(test.expected);
		});
	});
});

describe('observable', () => {
	const tests = [
		{ name: 'json', headers: { 'Content-Type': 'application/json' }, expected: true },
		{
			name: 'json with charset',
			headers: { 'Content-Type': 'application/json; charset=utf-8' },
			expected: true,
		},
		{ name: 'event stream', headers: { 'Content-Type': 'text/event-stream' }, expected: false },
		{
			name: 'json compressed by the upstream',
			headers: { 'Content-Type': 'application/json', 'Content-Encoding': 'gzip' },
			variables: { upstream_http_content_encoding: 'gzip' },
			expected: false,
		},
		{
			// The gzip filter sets Content-Encoding before the body filter runs, but the body is still plain.
			name: 'json compressed by NGINX after the filter',
			headers: { 'Content-Type': 'application/json', 'Content-Encoding': 'gzip' },
			expected: true,
		},
		{
			name: 'json with identity encoding from the upstream',
			headers: { 'Content-Type': 'application/json', 'Content-Encoding': 'identity' },
			variables: { upstream_http_content_encoding: 'Identity' },
			expected: true,
		},
		{ name: 'no content type', headers: {}, expected: false },
	];

	tests.forEach((test) => {
		it(test.name, () => {
			expect(mcp.observable(createRequest(test.headers, test.variables))).to.equal(
				test.expected,
			);
		});
	});
});

describe('sampled', () => {
	const tests = [
		{ name: 'ratio on', value: 'on', expected: true },
		{ name: 'ratio off', value: 'off', expected: false },
		{ name: 'parent sampled', value: '1', expected: true },
		{ name: 'parent not sampled', value: '0', expected: false },
		{ name: 'not set', value: undefined, expected: false },
	];

	tests.forEach((test) => {
		it(test.name, () => {
			const r = createRequest(undefined, { [mcp.SAMPLED_VAR]: test.value });
			expect(mcp.sampled(r)).to.equal(test.expected);
		});
	});
});

describe('observe', () => {
	it('sets the variables from a response split across chunks', () => {
		const r = createRequest();
		send(r, ['{"jsonrpc":"2.0","id":1,', '"error":{"code":-32601,"message":"x"}}']);

		expect(r.variables[mcp.RPC_STATUS_CODE_VAR]).to.equal('-32601');
		expect(r.variables[mcp.RESPONSE_ERROR_VAR]).to.equal('-32601');
		expect(r.variables[mcp.SERVER_NAME_VAR]).to.equal('');
		expect(r.sent.length).to.equal(2);
		expect(r.sent[0].flags).to.deep.equal({ last: false, flush: true });
		expect(r.sent[1].flags).to.deep.equal({ last: true, flush: true });
		expect(r.doneCalled).to.equal(true);
	});

	it('sets the error type to _OTHER for a tool result with isError true', () => {
		const r = createRequest();
		send(r, ['{"jsonrpc":"2.0","id":1,"result":{"content":[],"isError":true}}']);

		expect(r.variables[mcp.RESPONSE_ERROR_VAR]).to.equal('_OTHER');
		expect(r.variables[mcp.RPC_STATUS_CODE_VAR]).to.equal('');
	});

	it('passes the response through unchanged', () => {
		const r = createRequest();
		const body = '{"jsonrpc":"2.0","id":1,"result":{"serverInfo":{"name":"srv"}}}';
		send(r, [body]);

		expect(r.sent[0].data.toString()).to.equal(body);
		expect(r.sent[0].flags.last).to.equal(true);
		expect(r.variables[mcp.SERVER_NAME_VAR]).to.equal('srv');
	});

	it('leaves the variables unset for a response that is not JSON', () => {
		const r = createRequest();
		send(r, ['not json']);

		expectVariablesUnset(r);
		expect(r.doneCalled).to.equal(true);
	});

	it('stops reading an SSE response', () => {
		const r = createRequest({ 'Content-Type': 'text/event-stream' });
		mcp.observe(r, Buffer.from('data: {}\n\n'), { last: false });

		expect(r.doneCalled).to.equal(true);
		expect(r.ngfMCP).to.equal(undefined);
		expectVariablesUnset(r);
	});

	it('flushes the first chunk of an SSE response, so the event is not held', () => {
		const r = createRequest({ 'Content-Type': 'text/event-stream' });
		mcp.observe(r, Buffer.from('data: {}\n\n'), { last: false });

		expect(r.sent.length).to.equal(1);
		expect(r.sent[0].data.toString()).to.equal('data: {}\n\n');
		expect(r.sent[0].flags).to.deep.equal({ last: false, flush: true });
	});

	it('stops reading a response larger than the limit', () => {
		const r = createRequest();
		mcp.observe(r, Buffer.alloc(mcp.MAX_BYTES), { last: false });
		expect(r.doneCalled).to.equal(false);

		mcp.observe(r, Buffer.from('x'), { last: false });
		expect(r.sent[1].flags).to.deep.equal({ last: false, flush: true });
		expect(r.doneCalled).to.equal(true);
		expect(r.ngfMCP).to.equal(undefined);
		expectVariablesUnset(r);
	});

	it('stops reading the response of a request that is not traced', () => {
		const r = createRequest(undefined, { [mcp.SAMPLED_VAR]: 'off' });
		const body = '{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"x"}}';
		mcp.observe(r, Buffer.from(body), { last: true });

		expect(r.sent[0].data.toString()).to.equal(body);
		expect(r.sent[0].flags).to.deep.equal({ last: true, flush: true });
		expect(r.doneCalled).to.equal(true);
		expect(r.ngfMCP).to.equal(undefined);
		expectVariablesUnset(r);
	});
});

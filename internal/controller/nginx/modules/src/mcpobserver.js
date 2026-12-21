// Reads MCP (Model Context Protocol) JSON-RPC responses to fill the response-side span attributes.
// Responses are always passed through unchanged.
// Adapted from https://github.com/nginx/nginx-mcp-js (njs/mcp-observer.mjs).

const MAX_BYTES = 65536;
const RPC_STATUS_CODE_VAR = 'ngf_mcp_rpc_status_code';
const SERVER_NAME_VAR = 'ngf_mcp_server_name';
const RESPONSE_ERROR_VAR = 'ngf_mcp_response_error';
const OTHER_ERROR = '_OTHER';
const SAMPLED_VAR = 'ngf_mcp_sampled';

// Returns true if the request is traced. The variable holds the location's otel_trace value:
// "on" or "1" when traced, "off" or "0" when not.
function sampled(r) {
	const value = r.variables[SAMPLED_VAR];
	return value === 'on' || value === '1';
}

// Only uncompressed JSON responses are read. SSE (text/event-stream) responses are not.
// The upstream Content-Encoding is checked rather than the response header, because the gzip filter,
// enabled by NginxProxy compression, sets the response header before this filter sees the body, which
// is still uncompressed at this point.
function observable(r) {
	const contentType = r.headersOut['Content-Type'] || '';
	const encoding = (r.variables.upstream_http_content_encoding || '').trim();
	return (
		/^application\/json(?:\s*;|$)/i.test(contentType) &&
		(encoding === '' || /^identity$/i.test(encoding))
	);
}

// Returns the values for the response-side attributes from a parsed JSON-RPC response.
function extract(message) {
	const values = { rpcStatusCode: '', serverName: '', errorType: '' };
	if (!message || typeof message !== 'object' || Array.isArray(message)) {
		return values;
	}
	if (message.jsonrpc !== '2.0') {
		return values;
	}

	const error = message.error;
	if (error && typeof error === 'object' && Number.isInteger(error.code)) {
		values.rpcStatusCode = String(error.code);
		values.errorType = values.rpcStatusCode;
	}

	const result = message.result;
	if (result && typeof result === 'object') {
		if (result.isError === true && values.errorType === '') {
			values.errorType = OTHER_ERROR;
		}
		if (result.serverInfo) {
			const name = result.serverInfo.name;
			if (typeof name === 'string') {
				values.serverName = name;
			}
		}
	}

	return values;
}

function stop(r) {
	delete r.ngfMCP;
	r.done();
}

// Every chunk is sent with a flush. njs doesn't pass on the upstream's flush, so without it NGINX holds
// small chunks (postpone_output) until more data arrives. For an SSE stream, that delays an event until the
// server sends the next one.
function observe(r, data, flags) {
	r.sendBuffer(data, { last: flags.last, flush: true });

	let state = r.ngfMCP;
	if (state === undefined) {
		if (!sampled(r) || !observable(r)) {
			r.done();
			return;
		}

		state = { chunks: [], bytes: 0 };
		r.ngfMCP = state;
	}

	if (data.length > MAX_BYTES - state.bytes) {
		stop(r);
		return;
	}
	if (data.length !== 0) {
		state.chunks.push(data);
		state.bytes += data.length;
	}

	if (!flags.last) {
		return;
	}

	const body =
		state.chunks.length === 1 ? state.chunks[0] : Buffer.concat(state.chunks, state.bytes);
	stop(r);

	let message;
	try {
		message = JSON.parse(body.toString('utf8'));
	} catch (e) {
		return;
	}

	const values = extract(message);
	r.variables[RPC_STATUS_CODE_VAR] = values.rpcStatusCode;
	r.variables[SERVER_NAME_VAR] = values.serverName;
	r.variables[RESPONSE_ERROR_VAR] = values.errorType;
}

export default {
	observe,
	extract,
	observable,
	sampled,
	MAX_BYTES,
	RPC_STATUS_CODE_VAR,
	SERVER_NAME_VAR,
	RESPONSE_ERROR_VAR,
	SAMPLED_VAR,
};

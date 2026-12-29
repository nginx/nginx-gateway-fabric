//! MCP (2026-07-28) request handling for serving several MCP servers through one endpoint.

use std::collections::BTreeMap;

use base64::Engine;
use base64::engine::general_purpose::{STANDARD, URL_SAFE_NO_PAD};
use serde::{Deserialize, Serialize};
use serde_json::error::Category;
use serde_json::value::{RawValue, to_raw_value};
use serde_json::{Number, json};

const PROTOCOL_VERSION: &str = "2026-07-28";
const SERVER_NAME: &str = "nginx-gateway-fabric";
const SEPARATOR: &str = "__";
const SENTINEL_PREFIX: &str = "=?base64?";
const SENTINEL_SUFFIX: &str = "?=";

const PARSE_ERROR: i64 = -32700;
const INVALID_REQUEST: i64 = -32600;
const METHOD_NOT_FOUND: i64 = -32601;
const INVALID_PARAMS: i64 = -32602;
const INTERNAL_ERROR: i64 = -32603;
const HEADER_MISMATCH: i64 = -32020;

// Nested values stay raw so they are forwarded verbatim.
type Object = BTreeMap<String, Box<RawValue>>;

pub struct Settings<'a> {
    pub prefixes: Vec<&'a str>,
    pub generation: &'a str,
    pub version: &'a str,
}

#[derive(Debug, PartialEq)]
pub struct Response {
    pub status: u16,
    pub body: Vec<u8>,
}

#[derive(Debug)]
pub enum Action {
    Respond(Response),
    /// Fetch a tools/list page from each member that has a body; `None` marks an exhausted member.
    List {
        id: Box<RawValue>,
        bodies: Vec<Option<Vec<u8>>>,
    },
    /// Forward `body` to `member` with `name` as its Mcp-Name header value.
    Call {
        member: usize,
        body: Vec<u8>,
        name: String,
    },
}

/// What a member's tools/list subrequest produced.
pub enum Outcome {
    Exhausted,
    Failed(String),
    Fetched(Vec<u8>),
}

#[derive(Serialize, Deserialize)]
struct Cursor {
    g: String,
    c: Vec<Option<String>>,
}

#[derive(Serialize, Deserialize)]
struct RpcError {
    code: i64,
    #[serde(default)]
    message: String,
}

#[derive(Serialize)]
struct Reply<'a, T> {
    jsonrpc: &'static str,
    #[serde(skip_serializing_if = "Option::is_none")]
    id: Option<&'a RawValue>,
    #[serde(skip_serializing_if = "Option::is_none")]
    result: Option<T>,
    #[serde(skip_serializing_if = "Option::is_none")]
    error: Option<RpcError>,
}

#[derive(Deserialize)]
struct MemberReply {
    result: Option<ListResult>,
    error: Option<RpcError>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ListResult {
    #[serde(default)]
    tools: Vec<Object>,
    next_cursor: Option<String>,
    ttl_ms: Option<Number>,
    cache_scope: Option<String>,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct MergedList {
    result_type: &'static str,
    tools: Vec<Object>,
    #[serde(skip_serializing_if = "Option::is_none")]
    next_cursor: Option<String>,
    ttl_ms: Number,
    cache_scope: &'static str,
    #[serde(rename = "_meta", skip_serializing_if = "Option::is_none")]
    meta: Option<serde_json::Value>,
}

/// Identifies the aggregator, which produces the response, rather than any member.
fn meta(s: &Settings) -> Option<serde_json::Value> {
    (!s.version.is_empty()).then(|| {
        json!({"io.modelcontextprotocol/serverInfo": {"name": SERVER_NAME, "version": s.version}})
    })
}

/// Decides how to serve a client request given its body and Mcp-Method/Mcp-Name headers.
pub fn dispatch(
    body: &[u8],
    method_header: Option<&str>,
    name_header: Option<&str>,
    s: &Settings,
) -> Action {
    handle(body, method_header, name_header, s).unwrap_or_else(Action::Respond)
}

fn handle(
    body: &[u8],
    method_header: Option<&str>,
    name_header: Option<&str>,
    s: &Settings,
) -> Result<Action, Response> {
    let req: Object = serde_json::from_slice(body).map_err(|e| match e.classify() {
        Category::Data => error(None, INVALID_REQUEST, "request must be a JSON-RPC object"),
        _ => error(None, PARSE_ERROR, "invalid JSON"),
    })?;
    let id = req.get("id").cloned();
    let method = req
        .get("method")
        .and_then(|m| string(m))
        .ok_or_else(|| error(id.as_deref(), INVALID_REQUEST, "missing method"))?;
    if method_header != Some(method.as_str()) {
        return Err(error(
            id.as_deref(),
            HEADER_MISMATCH,
            "Mcp-Method header does not match the request body",
        ));
    }
    let Some(id) = id else {
        return Ok(Action::Respond(Response {
            status: 202,
            body: Vec::new(),
        }));
    };
    match method.as_str() {
        "server/discover" => Ok(Action::Respond(result(&id, discover(s)))),
        "tools/list" => list(req, id, s),
        "tools/call" => call(req, &id, name_header, s),
        _ => Err(error(Some(&id), METHOD_NOT_FOUND, "method not found")),
    }
}

fn discover(s: &Settings) -> serde_json::Value {
    let mut v = json!({
        "resultType": "complete",
        "supportedVersions": [PROTOCOL_VERSION],
        "capabilities": {"tools": {}},
        "ttlMs": 0,
        "cacheScope": "public",
    });
    if let Some(meta) = meta(s) {
        v["_meta"] = meta;
    }
    v
}

fn list(req: Object, id: Box<RawValue>, s: &Settings) -> Result<Action, Response> {
    let mut params = params(&req, &id)?;
    // Per member: None when exhausted, else the cursor to send (None for the first page).
    let pages: Vec<Option<Option<String>>> = match params.remove("cursor") {
        None => vec![Some(None); s.prefixes.len()],
        Some(cursor) => decode_cursor(&cursor, s)
            .ok_or_else(|| error(Some(&id), INVALID_PARAMS, "invalid or expired cursor"))?
            .into_iter()
            .map(|c| c.map(Some))
            .collect(),
    };
    let bodies = pages
        .into_iter()
        .map(|page| {
            page.map(|cursor| {
                let mut p = params.clone();
                if let Some(c) = cursor {
                    p.insert("cursor".into(), raw(&c));
                }
                with_params(req.clone(), &p)
            })
        })
        .collect();
    Ok(Action::List { id, bodies })
}

fn call(
    req: Object,
    id: &RawValue,
    name_header: Option<&str>,
    s: &Settings,
) -> Result<Action, Response> {
    let mut params = params(&req, id)?;
    let name = params
        .get("name")
        .and_then(|n| string(n))
        .ok_or_else(|| error(Some(id), INVALID_PARAMS, "missing tool name"))?;
    if name_header.and_then(decode_header).as_deref() != Some(name.as_str()) {
        return Err(error(
            Some(id),
            HEADER_MISMATCH,
            "Mcp-Name header does not match the request body",
        ));
    }
    let (member, tool) = s
        .prefixes
        .iter()
        .enumerate()
        .find_map(|(i, p)| Some((i, name.strip_prefix(p)?.strip_prefix(SEPARATOR)?)))
        .ok_or_else(|| error(Some(id), INVALID_PARAMS, &format!("unknown tool: {name}")))?;
    params.insert("name".into(), raw(tool));
    Ok(Action::Call {
        member,
        name: encode_header(tool),
        body: with_params(req, &params),
    })
}

/// Merges member tools/list pages into one response; also returns the failures to log.
pub fn merge_lists(
    id: &RawValue,
    outcomes: Vec<Outcome>,
    s: &Settings,
) -> (Response, Vec<(usize, String)>) {
    let mut tools = Vec::new();
    let mut cursors = Vec::with_capacity(outcomes.len());
    let mut failures = Vec::new();
    let mut ttl: Option<Number> = None;
    let mut private = false;
    let mut answered = false;

    for (i, outcome) in outcomes.into_iter().enumerate() {
        let page = match outcome {
            Outcome::Exhausted => None,
            Outcome::Failed(reason) => {
                failures.push((i, reason));
                None
            }
            Outcome::Fetched(bytes) => match parse_page(&bytes) {
                Ok(page) => {
                    answered = true;
                    page
                }
                Err(reason) => {
                    failures.push((i, reason));
                    None
                }
            },
        };
        let Some(page) = page else {
            cursors.push(None);
            continue;
        };
        private |= page.cache_scope.as_deref() != Some("public");
        let page_ttl = page.ttl_ms.unwrap_or_else(|| 0.into());
        if ttl.as_ref().is_none_or(|t| page_ttl.as_f64() < t.as_f64()) {
            ttl = Some(page_ttl);
        }
        for mut tool in page.tools {
            let Some(name) = tool.get("name").and_then(|n| string(n)) else {
                continue;
            };
            tool.insert(
                "name".into(),
                raw(&format!("{}{SEPARATOR}{name}", s.prefixes[i])),
            );
            tools.push(tool);
        }
        cursors.push(page.next_cursor);
    }

    if !answered && !failures.is_empty() {
        return (
            error(Some(id), INTERNAL_ERROR, "no MCP server answered"),
            failures,
        );
    }
    // A list missing a failed member's tools must not be cached.
    if !failures.is_empty() {
        ttl = None;
    }
    let next_cursor = cursors
        .iter()
        .any(Option::is_some)
        .then(|| encode_cursor(s.generation, cursors));
    let merged = MergedList {
        result_type: "complete",
        tools,
        next_cursor,
        ttl_ms: ttl.unwrap_or_else(|| 0.into()),
        cache_scope: if private { "private" } else { "public" },
        meta: meta(s),
    };
    (result(id, merged), failures)
}

/// Parses a member's tools/list reply; `Ok(None)` means the member has no tools.
fn parse_page(bytes: &[u8]) -> Result<Option<ListResult>, String> {
    let reply = member_reply(bytes).ok_or("not a JSON-RPC tools/list response")?;
    match (reply.result, reply.error) {
        (Some(result), _) => Ok(Some(result)),
        (None, Some(e)) if e.code == METHOD_NOT_FOUND => Ok(None),
        // The member's message is not logged: it is unbounded and may echo the credential.
        (None, e) => Err(e.map_or_else(
            || "empty response".into(),
            |e| format!("JSON-RPC error {}", e.code),
        )),
    }
}

/// Reads a JSON body, or the last JSON-RPC response event of an SSE body.
fn member_reply(bytes: &[u8]) -> Option<MemberReply> {
    let complete = |r: &MemberReply| r.result.is_some() || r.error.is_some();
    if let Some(reply) = serde_json::from_slice(bytes).ok().filter(complete) {
        return Some(reply);
    }
    let text = std::str::from_utf8(bytes).ok()?.replace("\r\n", "\n");
    text.split("\n\n")
        .filter_map(|event| {
            let data: Vec<&str> = event
                .lines()
                .filter_map(|l| l.strip_prefix("data:"))
                .map(|d| d.strip_prefix(' ').unwrap_or(d))
                .collect();
            serde_json::from_str(&data.join("\n")).ok()
        })
        .filter(complete)
        .last()
}

fn params(req: &Object, id: &RawValue) -> Result<Object, Response> {
    req.get("params").map_or(Ok(Object::new()), |p| {
        serde_json::from_str(p.get())
            .map_err(|_| error(Some(id), INVALID_PARAMS, "params must be an object"))
    })
}

fn with_params(mut req: Object, params: &Object) -> Vec<u8> {
    req.insert("params".into(), raw(params));
    serde_json::to_vec(&req).expect("a map of JSON values serializes")
}

fn encode_cursor(generation: &str, c: Vec<Option<String>>) -> String {
    let cursor = Cursor {
        g: generation.into(),
        c,
    };
    URL_SAFE_NO_PAD.encode(serde_json::to_vec(&cursor).expect("a cursor serializes"))
}

fn decode_cursor(value: &RawValue, s: &Settings) -> Option<Vec<Option<String>>> {
    let bytes = URL_SAFE_NO_PAD.decode(string(value)?).ok()?;
    let cursor: Cursor = serde_json::from_slice(&bytes).ok()?;
    (cursor.g == s.generation && cursor.c.len() == s.prefixes.len()).then_some(cursor.c)
}

fn decode_header(value: &str) -> Option<String> {
    match value
        .strip_prefix(SENTINEL_PREFIX)
        .and_then(|v| v.strip_suffix(SENTINEL_SUFFIX))
    {
        Some(encoded) => String::from_utf8(STANDARD.decode(encoded).ok()?).ok(),
        None => Some(value.to_owned()),
    }
}

fn encode_header(value: &str) -> String {
    let plain = value.bytes().all(|b| (0x20..0x7f).contains(&b))
        && value.trim() == value
        && !(value.starts_with(SENTINEL_PREFIX) && value.ends_with(SENTINEL_SUFFIX));
    if plain {
        value.to_owned()
    } else {
        format!(
            "{SENTINEL_PREFIX}{}{SENTINEL_SUFFIX}",
            STANDARD.encode(value)
        )
    }
}

fn result<T: Serialize>(id: &RawValue, result: T) -> Response {
    reply(200, Some(id), Some(result), None)
}

fn error(id: Option<&RawValue>, code: i64, message: &str) -> Response {
    let status = match code {
        METHOD_NOT_FOUND => 404,
        INTERNAL_ERROR => 502,
        _ => 400,
    };
    let error = RpcError {
        code,
        message: message.into(),
    };
    reply::<()>(status, id, None, Some(error))
}

fn reply<T: Serialize>(
    status: u16,
    id: Option<&RawValue>,
    result: Option<T>,
    error: Option<RpcError>,
) -> Response {
    let reply = Reply {
        jsonrpc: "2.0",
        id,
        result,
        error,
    };
    Response {
        status,
        body: serde_json::to_vec(&reply).expect("a JSON-RPC reply serializes"),
    }
}

fn raw<T: Serialize + ?Sized>(value: &T) -> Box<RawValue> {
    to_raw_value(value).expect("a JSON value serializes")
}

fn string(value: &RawValue) -> Option<String> {
    serde_json::from_str(value.get()).ok()
}

#[cfg(test)]
mod tests {
    use serde_json::Value;

    use super::*;

    fn settings() -> Settings<'static> {
        Settings {
            prefixes: vec!["a", "b"],
            generation: "gen1",
            version: "1.2.3",
        }
    }

    fn json_of(bytes: &[u8]) -> Value {
        serde_json::from_slice(bytes).unwrap()
    }

    fn respond(action: Action) -> (u16, Value) {
        match action {
            Action::Respond(r) if r.body.is_empty() => (r.status, Value::Null),
            Action::Respond(r) => (r.status, json_of(&r.body)),
            other => panic!("expected a response, got {other:?}"),
        }
    }

    #[test]
    fn dispatch_responds_locally() {
        let s = settings();
        let expired = format!(
            r#"{{"id":1,"method":"tools/list","params":{{"cursor":"{}"}}}}"#,
            encode_cursor("old", vec![None, None])
        );
        let tests = [
            ("parse error", "{", None, None, 400, json!(PARSE_ERROR)),
            ("batch", "[]", None, None, 400, json!(INVALID_REQUEST)),
            (
                "no method",
                r#"{"id":1}"#,
                None,
                None,
                400,
                json!(INVALID_REQUEST),
            ),
            (
                "missing method header",
                r#"{"id":1,"method":"tools/list"}"#,
                None,
                None,
                400,
                json!(HEADER_MISMATCH),
            ),
            (
                "method header mismatch",
                r#"{"id":1,"method":"tools/list"}"#,
                Some("tools/call"),
                None,
                400,
                json!(HEADER_MISMATCH),
            ),
            (
                "unknown method",
                r#"{"id":1,"method":"resources/list"}"#,
                Some("resources/list"),
                None,
                404,
                json!(METHOD_NOT_FOUND),
            ),
            (
                "bad params",
                r#"{"id":1,"method":"tools/list","params":[]}"#,
                Some("tools/list"),
                None,
                400,
                json!(INVALID_PARAMS),
            ),
            (
                "invalid cursor",
                r#"{"id":1,"method":"tools/list","params":{"cursor":"x"}}"#,
                Some("tools/list"),
                None,
                400,
                json!(INVALID_PARAMS),
            ),
            (
                "expired cursor",
                expired.as_str(),
                Some("tools/list"),
                None,
                400,
                json!(INVALID_PARAMS),
            ),
            (
                "call without name header",
                r#"{"id":1,"method":"tools/call","params":{"name":"a__t"}}"#,
                Some("tools/call"),
                None,
                400,
                json!(HEADER_MISMATCH),
            ),
            (
                "call with other name header",
                r#"{"id":1,"method":"tools/call","params":{"name":"a__t"}}"#,
                Some("tools/call"),
                Some("a__u"),
                400,
                json!(HEADER_MISMATCH),
            ),
            (
                "call unknown prefix",
                r#"{"id":1,"method":"tools/call","params":{"name":"c__t"}}"#,
                Some("tools/call"),
                Some("c__t"),
                400,
                json!(INVALID_PARAMS),
            ),
            (
                "call without separator",
                r#"{"id":1,"method":"tools/call","params":{"name":"at"}}"#,
                Some("tools/call"),
                Some("at"),
                400,
                json!(INVALID_PARAMS),
            ),
        ];
        for (name, body, method, tool, status, code) in tests {
            let (got_status, got) = respond(dispatch(body.as_bytes(), method, tool, &s));
            assert_eq!(got_status, status, "{name}");
            assert_eq!(got["error"]["code"], code, "{name}");
        }
    }

    #[test]
    fn dispatch_notification_and_discover() {
        let s = settings();
        let note = br#"{"method":"notifications/x"}"#;
        assert_eq!(
            respond(dispatch(note, Some("notifications/x"), None, &s)),
            (202, Value::Null)
        );

        let body = br#"{"jsonrpc":"2.0","id":"d","method":"server/discover"}"#;
        let (status, got) = respond(dispatch(body, Some("server/discover"), None, &s));
        assert_eq!(status, 200);
        assert_eq!(got["id"], "d");
        assert_eq!(
            got["result"]["supportedVersions"],
            json!([PROTOCOL_VERSION])
        );
        assert_eq!(got["result"]["capabilities"], json!({"tools": {}}));
        assert_eq!(
            got["result"]["_meta"]["io.modelcontextprotocol/serverInfo"],
            json!({"name": SERVER_NAME, "version": "1.2.3"})
        );

        let s = Settings {
            version: "",
            ..settings()
        };
        let (_, got) = respond(dispatch(body, Some("server/discover"), None, &s));
        assert!(got["result"].get("_meta").is_none());
    }

    #[test]
    fn dispatch_list_builds_member_bodies() {
        let s = settings();
        let first = br#"{"id":7,"method":"tools/list","params":{"_meta":{"k":1.50}}}"#;
        let Action::List { id, bodies } = dispatch(first, Some("tools/list"), None, &s) else {
            panic!("expected list");
        };
        assert_eq!(id.get(), "7");
        for body in &bodies {
            let body = String::from_utf8(body.clone().unwrap()).unwrap();
            assert!(body.contains(r#""_meta":{"k":1.50}"#), "{body}");
            assert!(!body.contains("cursor"), "{body}");
        }

        let cursor = encode_cursor("gen1", vec![None, Some("next-b".into())]);
        let next = format!(r#"{{"id":7,"method":"tools/list","params":{{"cursor":"{cursor}"}}}}"#);
        let Action::List { bodies, .. } = dispatch(next.as_bytes(), Some("tools/list"), None, &s)
        else {
            panic!("expected list");
        };
        assert!(bodies[0].is_none());
        assert_eq!(
            json_of(bodies[1].as_ref().unwrap())["params"]["cursor"],
            "next-b"
        );
    }

    #[test]
    fn dispatch_call_strips_prefix() {
        let s = Settings {
            prefixes: vec!["a", "a__b"],
            ..settings()
        };
        let tests = [
            ("a__t", "a__t", 0, "t"),
            ("a__b__t", "a__b__t", 0, "b__t"),
            ("a__ t", "=?base64?YV9fIHQ=?=", 0, "=?base64?IHQ=?="),
            ("a__ü", "=?base64?YV9fw7w=?=", 0, "=?base64?w7w=?="),
        ];
        for (tool, header, want_member, want_header) in tests {
            let body = format!(
                r#"{{"id":1,"method":"tools/call","params":{{"name":"{tool}","arguments":{{"x":1}}}}}}"#
            );
            let Action::Call { member, body, name } =
                dispatch(body.as_bytes(), Some("tools/call"), Some(header), &s)
            else {
                panic!("expected call for {tool}");
            };
            assert_eq!(member, want_member, "{tool}");
            assert_eq!(name, want_header, "{tool}");
            assert_eq!(
                decode_header(&name).unwrap(),
                tool.split_once("__").unwrap().1
            );
            let body = json_of(&body);
            assert_eq!(body["params"]["arguments"], json!({"x": 1}), "{tool}");
        }
    }

    #[test]
    fn header_encoding() {
        for (value, encoded) in [
            ("plain", false),
            ("tab\t", true),
            (" lead", true),
            ("=?base64?eA==?=", true),
            ("ü", true),
        ] {
            let got = encode_header(value);
            assert_eq!(got != value, encoded, "{value}");
            assert_eq!(decode_header(&got).as_deref(), Some(value));
        }
    }

    #[test]
    fn merge_lists_combines_members() {
        let s = Settings {
            prefixes: vec!["a", "b", "c", "d", "e"],
            ..settings()
        };
        let id = raw(&1);
        let outcomes = vec![
            Outcome::Fetched(
                br#"{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"t","inputSchema":{"n":1.0}}],"nextCursor":"n","ttlMs":500,"cacheScope":"public"}}"#.to_vec(),
            ),
            Outcome::Fetched(
                b"event: message\r\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\r\n\r\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\r\ndata: \"result\":{\"tools\":[{\"name\":\"u\"},{\"title\":\"nameless\"}],\"ttlMs\":100,\"cacheScope\":\"public\"}}\r\n\r\n".to_vec(),
            ),
            Outcome::Fetched(br#"{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"no"}}"#.to_vec()),
            Outcome::Failed("timed out".into()),
            Outcome::Exhausted,
        ];
        let (resp, failures) = merge_lists(&id, outcomes, &s);
        assert_eq!(resp.status, 200);
        assert_eq!(failures, vec![(3, "timed out".to_string())]);
        assert!(String::from_utf8_lossy(&resp.body).contains(r#""inputSchema":{"n":1.0}"#));

        let got = json_of(&resp.body);
        let names: Vec<&str> = got["result"]["tools"]
            .as_array()
            .unwrap()
            .iter()
            .map(|t| t["name"].as_str().unwrap())
            .collect();
        assert_eq!(names, ["a__t", "b__u"]);
        assert_eq!(got["result"]["resultType"], "complete");
        assert_eq!(got["result"]["ttlMs"], 0);
        assert_eq!(got["result"]["cacheScope"], "public");
        assert_eq!(Some(&got["result"]["_meta"]), meta(&s).as_ref());

        let cursor = raw(got["result"]["nextCursor"].as_str().unwrap());
        assert_eq!(
            decode_cursor(&cursor, &s),
            Some(vec![Some("n".into()), None, None, None, None])
        );
    }

    #[test]
    fn merge_lists_scope_and_failures() {
        let s = settings();
        let id = raw(&1);

        let page = |ttl: u32, scope: &str| {
            Outcome::Fetched(
                format!(r#"{{"result":{{"tools":[],"ttlMs":{ttl}{scope}}}}}"#).into_bytes(),
            )
        };
        let (resp, _) = merge_lists(
            &id,
            vec![page(5, r#","cacheScope":"public""#), page(3, "")],
            &s,
        );
        let got = json_of(&resp.body);
        assert_eq!(got["result"]["cacheScope"], "private");
        assert_eq!(got["result"]["ttlMs"], 3);
        assert!(got["result"].get("nextCursor").is_none());

        let (resp, failures) = merge_lists(
            &id,
            vec![
                Outcome::Fetched(b"<html>".to_vec()),
                Outcome::Fetched(br#"{"error":{"code":-32603,"message":"boom"}}"#.to_vec()),
            ],
            &s,
        );
        assert_eq!(resp.status, 502);
        assert_eq!(json_of(&resp.body)["error"]["code"], INTERNAL_ERROR);
        assert_eq!(failures.len(), 2);
        assert_eq!(failures[1].1, "JSON-RPC error -32603");
    }
}

//! h2-based gRPC stream client for the Endpoint Picker Protocol.
//!
//! Drives a bidirectional ext_proc gRPC stream over h2. Stream operations poll
//! a [`ConnDriver`] alongside: either the h2 connection itself, or a handle to
//! a pooled connection that a separate task drives.

use core::pin::Pin;
use core::task::{Context, Poll};
use std::collections::VecDeque;

use bytes::Bytes;
use h2::client::{Connection, SendRequest};
use h2::{RecvStream, SendStream};
use http::Request;
use tokio::io::{AsyncRead, AsyncWrite};

use crate::codec::grpc::FrameReader;
use crate::codec::mutations::MutationSet;
use crate::codec::notify;
use crate::codec::response::{self, EppResult, RequestReplyDecoder};
use crate::error::ModuleError;

/// The gRPC service method path for ext_proc.
const EXT_PROC_PATH: &str = "/envoy.service.ext_proc.v3.ExternalProcessor/Process";

/// Maximum framed EPP message size (1 MiB). The reader buffers up to this
/// limit, with at most one partially consumed h2 DATA chunk retained separately.
const MAX_RESPONSE_BUF: usize = 1024 * 1024;

/// Upper bound on a single queued DATA chunk, so replies are polled between sends.
const SEND_CHUNK: usize = 16 * 1024;

const GRPC_MEDIA_TYPE: &str = "application/grpc";

/// An h2 connection to an EPP.
pub(crate) type EppConnection = Connection<Pin<Box<crate::net::peer_conn::PeerConnection>>, Bytes>;

/// h2 settings for EPP connections. Larger receive windows keep streams
/// sharing one connection (and echoed response bodies) from stalling on
/// window updates.
pub(crate) fn h2_builder() -> h2::client::Builder {
    let mut builder = h2::client::Builder::new();
    builder
        .initial_window_size(1024 * 1024)
        .initial_connection_window_size(16 * 1024 * 1024)
        .max_frame_size(64 * 1024);
    builder
}

/// An open ext_proc stream, retained after the request phase so the
/// response phase can be sent on the same stream.
pub(crate) struct EppStream {
    send: SendStream<Bytes>,
    recv: RecvStream,
    reader: FrameReader,
    /// Unconsumed portion of one h2 DATA chunk, retained across phases.
    pending: Bytes,
    closed: bool,
    /// Terminal error received after the endpoint was chosen.
    error: Option<ModuleError>,
}

impl EppStream {
    /// Abort the stream; used when the caller abandons it on error.
    pub(crate) fn cancel(&mut self) {
        self.send.send_reset(h2::Reason::CANCEL);
    }

    /// The EPP ended the stream, so there is no response phase.
    pub(crate) fn is_closed(&self) -> bool {
        self.closed
    }

    /// The error that ended the stream after the request phase, if any.
    pub(crate) fn take_error(&mut self) -> Option<ModuleError> {
        self.error.take()
    }
}

fn transport(what: &str, e: impl core::fmt::Display) -> ModuleError {
    ModuleError::Transport(format!("{what}: {e}"))
}

/// Map an h2 error, marking streams the EPP refused or never processed.
pub(crate) fn h2_error(what: &str, e: h2::Error) -> ModuleError {
    if !e.is_remote() {
        transport(what, e)
    } else if e.is_go_away() {
        ModuleError::Unprocessed(format!("{what}: {e}"))
    } else if e.reason() == Some(h2::Reason::REFUSED_STREAM) {
        ModuleError::Refused(format!("{what}: {e}"))
    } else {
        transport(what, e)
    }
}

/// Advances the h2 connection that carries a stream.
pub(crate) trait ConnDriver {
    /// `Ready` once the connection can no longer serve the stream.
    fn poll_conn(&mut self, cx: &mut Context<'_>) -> Poll<ModuleError>;
}

impl<IO: AsyncRead + AsyncWrite + Unpin> ConnDriver for Connection<IO, Bytes> {
    fn poll_conn(&mut self, cx: &mut Context<'_>) -> Poll<ModuleError> {
        Pin::new(self).poll(cx).map(|result| match result {
            Ok(()) => ModuleError::Transport("h2 connection closed unexpectedly".into()),
            Err(e) => transport("h2 connection", e),
        })
    }
}

/// Execute the request phase of an EPP call: send request headers and body,
/// then read replies until the RequestBody reply arrives.
///
/// The send side is kept open so the response phase can be sent later.
pub(crate) async fn epp_call<D: ConnDriver>(
    send_request: &mut SendRequest<Bytes>,
    conn: &mut D,
    authority: &str,
    ssl: bool,
    headers_frame: Bytes,
    body_frames: &[Bytes],
) -> Result<(EppResult, EppStream), ModuleError> {
    // Nothing has been sent if the connection cannot open a stream.
    drive(
        conn,
        |cx, sr| {
            sr.poll_ready(cx)
                .map_err(|e| ModuleError::Unprocessed(format!("h2 poll_ready: {e}")))
        },
        send_request,
    )
    .await?;

    let scheme = if ssl { "https" } else { "http" };
    let request = Request::builder()
        .method("POST")
        .uri(format!("{scheme}://{authority}{EXT_PROC_PATH}"))
        .header("content-type", "application/grpc")
        .header("te", "trailers")
        .body(())
        .map_err(|e| transport("build request", e))?;

    let (response_fut, mut send) = send_request
        .send_request(request, false)
        .map_err(|e| ModuleError::Unprocessed(format!("h2 send_request: {e}")))?;

    let receive = async {
        let response = response_fut.await.map_err(|e| h2_error("h2 response", e))?;
        check_response(&response)?;
        // Only END_STREAM initial headers can carry the terminal status.
        let mut closed = response.body().is_end_stream();
        if closed {
            check_grpc_status(response.headers())?;
        }
        let mut recv = response.into_body();
        let mut reader = FrameReader::new(MAX_RESPONSE_BUF);
        let mut pending = Bytes::new();
        let mut decoder = RequestReplyDecoder::default();

        loop {
            if closed {
                return Ok((decoder.finish()?, recv, reader, pending, closed, None));
            }
            match read_message(&mut recv, &mut reader, &mut pending).await? {
                Some(msg) => {
                    if decoder.on_message(&msg)? {
                        let result = decoder.finish()?;
                        // Like a status that arrives later, an error doesn't change the routing.
                        let mut error = None;
                        let closed = !reader.has_partial()
                            && pending.is_empty()
                            && ended(&mut recv, &mut pending).await.unwrap_or_else(|e| {
                                error = Some(e);
                                true
                            });
                        return Ok((result, recv, reader, pending, closed, error));
                    }
                }
                None => {
                    check_trailers(&mut recv).await?;
                    closed = true;
                }
            }
        }
    };
    let total = headers_frame.len() + body_frames.iter().map(Bytes::len).sum::<usize>();
    let frames = if total <= SEND_CHUNK {
        // One DATA frame and send step for a typical small request.
        let mut buf = bytes::BytesMut::with_capacity(total);
        buf.extend_from_slice(&headers_frame);
        body_frames.iter().for_each(|f| buf.extend_from_slice(f));
        vec![buf.freeze()]
    } else {
        let mut frames = Vec::with_capacity(1 + body_frames.len());
        frames.push(headers_frame);
        frames.extend_from_slice(body_frames);
        frames
    };
    let result = exchange(conn, &mut send, &frames, false, receive).await;

    match result {
        Ok((epp, recv, reader, pending, closed, error)) => Ok((
            epp,
            EppStream {
                send,
                recv,
                reader,
                pending,
                closed,
                error,
            },
        )),
        Err(e) => {
            send.send_reset(h2::Reason::CANCEL);
            Err(e)
        }
    }
}

/// Send the response-phase messages (ResponseHeaders + streaming ResponseBody)
/// and consume replies through stream completion, validating the terminal
/// status.
///
/// `body_poll` is polled for upstream body chunks. It returns
/// `Ready(Some((data, is_last)))` for each chunk and `Ready(None)` when the
/// sender was dropped without a final chunk (treated as an implicit EOS with
/// empty body). The body is encoded into gRPC-framed `ResponseBody` messages,
/// chunked at ≤62 KB to match the EPP's `BodyByteLimit`.
///
/// Returns the decoded response-header mutations (empty if the EPP ended the
/// stream without replying).
pub(crate) async fn send_response_phase<D, B>(
    stream: &mut EppStream,
    conn: &mut D,
    response_headers_frame: Bytes,
    body_poll: &B,
) -> Result<MutationSet, ModuleError>
where
    D: ConnDriver,
    B: BodyPoll,
{
    send_response_phase_with_epp_timeout(
        stream,
        conn,
        response_headers_frame,
        body_poll,
        core::future::pending::<()>,
    )
    .await
}

/// Like [`send_response_phase`], but bounds each wait on the EPP with a timer
/// from `make_epp_timer`: while queued frames are blocked on HTTP/2 send
/// capacity (reset on every send), and while awaiting the terminal reply and
/// status after `END_STREAM`. Waiting on `body_poll` for upstream data is not
/// bounded, so long-running streamed responses are never cut off.
pub(crate) async fn send_response_phase_with_epp_timeout<D, B, TF, T>(
    stream: &mut EppStream,
    conn: &mut D,
    response_headers_frame: Bytes,
    body_poll: &B,
    make_epp_timer: TF,
) -> Result<MutationSet, ModuleError>
where
    D: ConnDriver,
    B: BodyPoll,
    TF: FnMut() -> T,
    T: core::future::Future<Output = ()>,
{
    if stream.closed {
        return Ok(MutationSet::default());
    }
    let receive = async {
        let mut reply = None;
        loop {
            if let Some(msg) =
                read_message(&mut stream.recv, &mut stream.reader, &mut stream.pending).await?
            {
                if let Some(mutations) = response::decode_response_headers_reply(&msg)? {
                    if reply.is_some() {
                        return Err(ModuleError::InvalidResponse(
                            "duplicate response headers response".into(),
                        ));
                    }
                    reply = Some(mutations);
                }
            } else {
                check_trailers(&mut stream.recv).await?;
                stream.closed = true;
                return Ok(reply.unwrap_or_default());
            }
        }
    };
    let result = exchange_streaming(
        conn,
        &mut stream.send,
        response_headers_frame,
        body_poll,
        receive,
        make_epp_timer,
    )
    .await;

    if result.is_err() {
        stream.cancel();
    }
    result
}

/// Trait for polling body chunks from a channel or similar source.
///
/// Used by `send_response_phase` to decouple h2 sending from the channel
/// implementation in handler.rs.
pub(crate) trait BodyPoll {
    /// Returns `Ready(Some((data, is_last)))` for each body chunk,
    /// `Ready(None)` if the sender was dropped without a final chunk,
    /// or `Pending` while waiting.
    fn poll_chunk(&self, cx: &mut Context<'_>) -> Poll<Option<(Vec<u8>, bool)>>;

    /// `Ready` once body data was dropped, so the report would be incomplete;
    /// otherwise wakes `cx` when that happens.
    fn poll_overflow(&self, _cx: &mut Context<'_>) -> Poll<()> {
        Poll::Pending
    }
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

/// Poll the h2 connection alongside an arbitrary operation on `state`.
async fn drive<T, D, S, F>(conn: &mut D, mut op: F, state: &mut S) -> Result<T, ModuleError>
where
    D: ConnDriver,
    F: FnMut(&mut Context<'_>, &mut S) -> Poll<Result<T, ModuleError>>,
{
    core::future::poll_fn(|cx| {
        let connection = conn.poll_conn(cx);
        // Consume a queued response/EOF before reporting connection closure.
        if let Poll::Ready(result) = op(cx, state) {
            return Poll::Ready(result);
        }
        connection.map(Err)
    })
    .await
}

/// Assemble one message within the reader's cap, retaining at most one DATA
/// chunk outside it. Never fetch another chunk while bytes remain unconsumed.
async fn read_message(
    body: &mut RecvStream,
    reader: &mut FrameReader,
    pending: &mut Bytes,
) -> Result<Option<Bytes>, ModuleError> {
    loop {
        if let Some(message) = reader.next_message()? {
            return Ok(Some(message));
        }
        if pending.is_empty() {
            let Some(chunk) = read_chunk(body).await? else {
                check_eof(reader)?;
                return Ok(None);
            };
            *pending = chunk;
        }
        reader.push_partial(pending)?;
    }
}

/// Read the next DATA chunk, releasing its flow-control capacity.
async fn read_chunk(body: &mut RecvStream) -> Result<Option<Bytes>, ModuleError> {
    core::future::poll_fn(|cx| match body.poll_data(cx) {
        Poll::Ready(Some(Ok(chunk))) => {
            body.flow_control()
                .release_capacity(chunk.len())
                .map_err(|e| transport("h2 release capacity", e))?;
            Poll::Ready(Ok(Some(chunk)))
        }
        Poll::Ready(Some(Err(e))) => Poll::Ready(Err(h2_error("h2 data", e))),
        Poll::Ready(None) => Poll::Ready(Ok(None)),
        Poll::Pending => Poll::Pending,
    })
    .await
}

/// Without waiting, whether the EPP already ended the stream, checking its
/// status. Data that already arrived is kept in `pending`.
async fn ended(recv: &mut RecvStream, pending: &mut Bytes) -> Result<bool, ModuleError> {
    core::future::poll_fn(|cx| {
        Poll::Ready(match recv.poll_data(cx) {
            Poll::Ready(None) => match recv.poll_trailers(cx) {
                Poll::Ready(Ok(Some(t))) => check_grpc_status(&t).map(|()| true),
                Poll::Ready(Ok(None)) => Err(ModuleError::Transport(
                    "missing terminal grpc-status".into(),
                )),
                Poll::Ready(Err(e)) => Err(h2_error("h2 trailers", e)),
                Poll::Pending => Ok(false),
            },
            Poll::Ready(Some(Ok(chunk))) => recv
                .flow_control()
                .release_capacity(chunk.len())
                .map_err(|e| transport("h2 release capacity", e))
                .map(|()| {
                    *pending = chunk;
                    false
                }),
            // A stream error is reported by the response phase, as before.
            Poll::Ready(Some(Err(_))) | Poll::Pending => Ok(false),
        })
    })
    .await
}

/// Read the trailers at end of stream and fail on a non-OK `grpc-status`.
async fn check_trailers(body: &mut RecvStream) -> Result<(), ModuleError> {
    let trailers = core::future::poll_fn(|cx| {
        body.poll_trailers(cx)
            .map_err(|e| h2_error("h2 trailers", e))
    })
    .await?;
    match trailers {
        Some(t) => check_grpc_status(&t),
        None => Err(ModuleError::Transport(
            "missing terminal grpc-status".into(),
        )),
    }
}

/// Poll application replies before every bounded send step. In particular, a
/// peer need not consume a large request body before sending ImmediateResponse
/// or closing ext_proc cleanly. No runtime or detached connection driver is used.
async fn exchange<T, D: ConnDriver>(
    conn: &mut D,
    stream: &mut SendStream<Bytes>,
    frames: &[Bytes],
    end_of_stream: bool,
    receive: impl core::future::Future<Output = Result<T, ModuleError>>,
) -> Result<T, ModuleError> {
    // Copy frame references so the send loop can consume them progressively.
    let mut owned: Vec<Bytes> = frames.to_vec();
    let mut index = 0;
    let mut sent = false;
    let mut receive = core::pin::pin!(receive);
    drive(
        conn,
        |cx, stream| {
            if let Poll::Ready(result) = receive.as_mut().poll(cx) {
                // Release any unused capacity reservation on early completion.
                stream.reserve_capacity(0);
                return Poll::Ready(result);
            }
            if sent {
                return Poll::Pending;
            }
            while index < owned.len() && owned[index].is_empty() {
                index += 1;
            }
            if index == owned.len() {
                if end_of_stream {
                    stream
                        .send_data(Bytes::new(), true)
                        .map_err(|e| transport("h2 send_data", e))?;
                }
                sent = true;
            } else {
                let data = &mut owned[index];
                stream.reserve_capacity(data.len().min(SEND_CHUNK));
                let capacity = match stream.poll_capacity(cx) {
                    Poll::Ready(Some(Ok(n))) if n > 0 => n,
                    Poll::Ready(Some(Ok(_))) | Poll::Pending => return Poll::Pending,
                    Poll::Ready(Some(Err(e))) => {
                        return Poll::Ready(Err(h2_error("h2 capacity", e)));
                    }
                    Poll::Ready(None) => {
                        return Poll::Ready(Err(ModuleError::Transport(
                            "h2 stream closed before send completed".into(),
                        )));
                    }
                };
                let chunk = data.split_to(capacity.min(data.len()).min(SEND_CHUNK));
                stream
                    .send_data(chunk, false)
                    .map_err(|e| transport("h2 send_data", e))?;
            }
            // Drive the newly queued DATA and give reception priority on the next poll.
            cx.waker().wake_by_ref();
            Poll::Pending
        },
        stream,
    )
    .await
}

/// Like [`exchange`], but after sending `initial_frame`, dynamically polls
/// `body_source` for additional body chunks, encodes them as gRPC-framed
/// `ResponseBody` messages, and sends those too. END_STREAM is set after the
/// last body chunk (or after the initial frame if no body arrives).
async fn exchange_streaming<T, D, B, TF, Fut>(
    conn: &mut D,
    stream: &mut SendStream<Bytes>,
    initial_frame: Bytes,
    body_source: &B,
    receive: impl core::future::Future<Output = Result<T, ModuleError>>,
    mut make_epp_timer: TF,
) -> Result<T, ModuleError>
where
    D: ConnDriver,
    B: BodyPoll,
    TF: FnMut() -> Fut,
    Fut: core::future::Future<Output = ()>,
{
    // Phase 1: send the initial frame (ResponseHeaders).
    // Phase 2: poll body_source, encode and send body frames.
    // Phase 3: END_STREAM once body is complete.
    //
    // `epp_deadline` runs only while waiting on the EPP: blocked on h2 send
    // capacity with queued frames, or awaiting the terminal status after
    // `all_sent`. It is disarmed while waiting on `body_source` for upstream data.
    let mut pending_send: VecDeque<Bytes> = VecDeque::new();
    pending_send.push_back(initial_frame);
    let mut body_done = false;
    let mut all_sent = false;
    let mut epp_deadline: Option<Pin<Box<Fut>>> = None;
    let mut receive = core::pin::pin!(receive);

    drive(
        conn,
        |cx, stream| {
            // Priority: check for a completed receive (reply + trailers).
            if let Poll::Ready(result) = receive.as_mut().poll(cx) {
                stream.reserve_capacity(0);
                return Poll::Ready(result);
            }

            if all_sent {
                let timer = epp_deadline.get_or_insert_with(|| Box::pin(make_epp_timer()));
                if timer.as_mut().poll(cx).is_ready() {
                    return Poll::Ready(Err(ModuleError::Timeout));
                }
                return Poll::Pending;
            }

            // Checked before send capacity, which may be what the task waits on.
            if !body_done && body_source.poll_overflow(cx).is_ready() {
                return Poll::Ready(Err(ModuleError::BodyOverflow));
            }

            // Drain send queue.
            while let Some(front) = pending_send.front_mut() {
                if front.is_empty() {
                    pending_send.pop_front();
                    continue;
                }
                stream.reserve_capacity(front.len().min(SEND_CHUNK));
                let capacity = match stream.poll_capacity(cx) {
                    Poll::Ready(Some(Ok(n))) if n > 0 => n,
                    Poll::Ready(Some(Ok(_))) | Poll::Pending => {
                        let timer = epp_deadline.get_or_insert_with(|| Box::pin(make_epp_timer()));
                        if timer.as_mut().poll(cx).is_ready() {
                            return Poll::Ready(Err(ModuleError::Timeout));
                        }
                        return Poll::Pending;
                    }
                    Poll::Ready(Some(Err(e))) => {
                        return Poll::Ready(Err(transport("h2 capacity", e)));
                    }
                    Poll::Ready(None) => {
                        return Poll::Ready(Err(ModuleError::Transport(
                            "h2 stream closed before send completed".into(),
                        )));
                    }
                };
                let chunk = front.split_to(capacity.min(front.len()).min(SEND_CHUNK));
                stream
                    .send_data(chunk, false)
                    .map_err(|e| transport("h2 send_data", e))?;
                // Send progress resets the stall deadline.
                epp_deadline = None;
                cx.waker().wake_by_ref();
                return Poll::Pending;
            }

            // Send queue is drained; waiting on upstream data is not an EPP stall.
            epp_deadline = None;

            // Poll for more body data.
            if !body_done {
                match body_source.poll_chunk(cx) {
                    Poll::Ready(Some((data, is_last))) => {
                        let eos = is_last;
                        match notify::encode_response_body_frames(&data, eos) {
                            Ok(frames) => {
                                for frame in frames {
                                    pending_send.push_back(Bytes::from(frame));
                                }
                            }
                            Err(_) => {
                                // Encoding failure on a non-critical path: send
                                // an empty EOS to gracefully close the stream.
                                let fallback =
                                    notify::encode_response_body_frames(b"", true).unwrap();
                                pending_send
                                    .push_back(Bytes::from(fallback.into_iter().next().unwrap()));
                                body_done = true;
                                cx.waker().wake_by_ref();
                                return Poll::Pending;
                            }
                        }
                        if is_last {
                            body_done = true;
                        }
                        cx.waker().wake_by_ref();
                        return Poll::Pending;
                    }
                    Poll::Ready(None) => {
                        // Sender dropped without sending last_buf. Send
                        // empty EOS to cleanly close the gRPC stream.
                        let eos_frame = notify::encode_response_body_frames(b"", true).unwrap();
                        pending_send.push_back(Bytes::from(eos_frame.into_iter().next().unwrap()));
                        body_done = true;
                        cx.waker().wake_by_ref();
                        return Poll::Pending;
                    }
                    Poll::Pending => return Poll::Pending,
                }
            }

            // Body is done and send queue is fully drained → set END_STREAM
            // and bound the wait for the EPP's terminal status.
            stream
                .send_data(Bytes::new(), true)
                .map_err(|e| transport("h2 send_data", e))?;
            all_sent = true;
            epp_deadline = Some(Box::pin(make_epp_timer()));
            cx.waker().wake_by_ref();
            Poll::Pending
        },
        stream,
    )
    .await
}

fn check_response(response: &http::Response<RecvStream>) -> Result<(), ModuleError> {
    if response.status() != http::StatusCode::OK {
        return Err(ModuleError::Transport(format!(
            "unexpected HTTP status {}",
            response.status()
        )));
    }
    let content_type = response
        .headers()
        .get("content-type")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("");
    let media_type = content_type.split(';').next().unwrap_or("").trim();
    // Accept "application/grpc" and "application/grpc+<subtype>", case-insensitively.
    let is_grpc = media_type
        .get(..GRPC_MEDIA_TYPE.len())
        .is_some_and(|p| p.eq_ignore_ascii_case(GRPC_MEDIA_TYPE))
        && matches!(
            media_type.as_bytes().get(GRPC_MEDIA_TYPE.len()),
            None | Some(b'+')
        );
    if !is_grpc {
        return Err(ModuleError::Transport(
            "expected application/grpc content-type".into(),
        ));
    }
    Ok(())
}

fn check_eof(reader: &FrameReader) -> Result<(), ModuleError> {
    if reader.has_partial() {
        return Err(ModuleError::GrpcFrame("truncated gRPC frame".into()));
    }
    Ok(())
}

/// Terminal gRPC status is mandatory, including in trailers-only responses.
fn check_grpc_status(headers: &http::HeaderMap) -> Result<(), ModuleError> {
    let Some(status_val) = headers.get("grpc-status") else {
        return Err(ModuleError::Transport(
            "missing terminal grpc-status".into(),
        ));
    };
    let code = status_val
        .to_str()
        .ok()
        .and_then(|s| s.parse::<u32>().ok())
        .ok_or_else(|| ModuleError::Transport("malformed grpc-status".into()))?;
    if code == 0 {
        return Ok(());
    }
    let msg = headers
        .get("grpc-message")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("unknown");
    Err(ModuleError::Transport(format!("gRPC error {code}: {msg}")))
}

#[cfg(test)]
mod tests {
    use super::*;
    use core::future::Future;
    use std::sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    };
    use std::task::{Wake, Waker};

    use envoy_types::pb::envoy::config::core::v3::{HeaderValue, HeaderValueOption};
    use envoy_types::pb::envoy::service::ext_proc::v3::{
        CommonResponse, HeaderMutation, HeadersResponse, ImmediateResponse, ProcessingResponse,
        processing_response::Response,
    };
    use prost::Message;

    use crate::codec::grpc;

    /// A test `BodyPoll` that immediately yields an empty EOS body chunk.
    struct ImmediateEos(std::cell::Cell<bool>);

    impl ImmediateEos {
        fn new() -> Self {
            Self(std::cell::Cell::new(false))
        }
    }

    impl BodyPoll for ImmediateEos {
        fn poll_chunk(&self, _cx: &mut Context<'_>) -> Poll<Option<(Vec<u8>, bool)>> {
            if self.0.get() {
                // Already sent EOS — no more chunks.
                Poll::Ready(None)
            } else {
                self.0.set(true);
                Poll::Ready(Some((Vec::new(), true)))
            }
        }
    }

    struct Ready(AtomicBool);

    impl Wake for Ready {
        fn wake(self: Arc<Self>) {
            self.0.store(true, Ordering::Relaxed);
        }

        fn wake_by_ref(self: &Arc<Self>) {
            self.0.store(true, Ordering::Relaxed);
        }
    }

    /// A bounded, single-thread executor: all I/O is in-memory and every
    /// pending future must arrange a wake. A flow-control deadlock fails instead
    /// of hanging the test. No Tokio runtime, timers, sockets or spawned tasks.
    fn run<T>(client: impl Future<Output = T>, server: impl Future<Output = ()>) -> T {
        let ready = Arc::new(Ready(AtomicBool::new(true)));
        let waker = Waker::from(ready.clone());
        let mut cx = Context::from_waker(&waker);
        let mut client = core::pin::pin!(client);
        let mut server = core::pin::pin!(server);
        for _ in 0..10_000 {
            assert!(
                ready.0.swap(false, Ordering::Relaxed),
                "duplex exchange stalled"
            );
            if let Poll::Ready(value) = client.as_mut().poll(&mut cx) {
                return value;
            }
            assert!(server.as_mut().poll(&mut cx).is_pending());
        }
        panic!("duplex exchange exceeded poll budget");
    }

    fn framed(response: Response) -> Vec<u8> {
        grpc::encode(
            &pb!(ProcessingResponse {
                response: Some(response),
                ..Default::default()
            })
            .encode_to_vec(),
        )
    }

    fn endpoint_reply() -> Vec<u8> {
        framed(Response::RequestHeaders(pb!(HeadersResponse {
            response: Some(pb!(CommonResponse {
                header_mutation: Some(pb!(HeaderMutation {
                    set_headers: vec![pb!(HeaderValueOption {
                        header: Some(pb!(HeaderValue {
                            key: "x-gateway-destination-endpoint".into(),
                            value: "127.0.0.1:8080".into(),
                            ..Default::default()
                        })),
                        ..Default::default()
                    })],
                    ..Default::default()
                })),
                ..Default::default()
            })),
        })))
    }

    /// The server consumes one small DATA chunk but never releases capacity.
    /// Both request and response-phase sends exceed its 32-byte stream window.
    fn duplex(
        response: http::Response<()>,
        data: Vec<u8>,
        trailers: Option<http::HeaderMap>,
        trailers_only: bool,
        response_phase: bool,
    ) -> Result<(), ModuleError> {
        let (client_io, server_io) = tokio::io::duplex(4096);
        let client = async {
            let (mut sender, mut conn) = h2::client::handshake(client_io).await.unwrap();
            let (_, mut stream) = epp_call(
                &mut sender,
                &mut conn,
                "epp",
                false,
                grpc::encode(b"headers").into(),
                &[vec![0; 256 * 1024].into()],
            )
            .await?;
            if response_phase {
                send_response_phase(
                    &mut stream,
                    &mut conn,
                    vec![0; 256 * 1024].into(),
                    &ImmediateEos::new(),
                )
                .await?;
            }
            Ok(())
        };
        let server = async {
            let mut conn = h2::server::Builder::new()
                .initial_window_size(32)
                .handshake::<_, Bytes>(server_io)
                .await
                .unwrap();
            let mut request = None;
            let mut response = Some(response);
            let mut data = Some(data);
            let mut trailers = trailers;
            core::future::poll_fn(|cx| {
                if let Poll::Ready(Some(incoming)) = conn.poll_accept(cx) {
                    assert!(request.is_none());
                    request = Some(incoming.unwrap());
                }
                if let Some((req, send)) = &mut request
                    && response.is_some()
                    && let Poll::Ready(Some(chunk)) = req.body_mut().poll_data(cx)
                {
                    assert!(!chunk.unwrap().is_empty());
                    let mut body = send
                        .send_response(response.take().unwrap(), trailers_only)
                        .unwrap();
                    if !trailers_only {
                        body.send_data(Bytes::from(data.take().unwrap()), trailers.is_none())
                            .unwrap();
                        if let Some(t) = trailers.take() {
                            body.send_trailers(t).unwrap();
                        }
                    }
                    cx.waker().wake_by_ref();
                }
                Poll::<()>::Pending
            })
            .await;
        };
        run(client, server)
    }

    fn ok_response() -> http::Response<()> {
        http::Response::builder()
            .header("content-type", "application/grpc")
            .body(())
            .unwrap()
    }

    fn status(code: &str) -> http::HeaderMap {
        let mut headers = http::HeaderMap::new();
        headers.insert("grpc-status", code.parse().unwrap());
        headers
    }

    #[test]
    fn immediate_response_interrupts_flow_control_stall() {
        let data = framed(Response::ImmediateResponse(ImmediateResponse::default()));
        assert!(matches!(
            duplex(ok_response(), data, Some(status("0")), false, false),
            Err(ModuleError::ImmediateResponse(500))
        ));
    }

    #[test]
    fn clean_early_close_preserves_endpoint_and_skips_response_send() {
        assert!(
            duplex(
                ok_response(),
                endpoint_reply(),
                Some(status("0")),
                false,
                true
            )
            .is_ok()
        );
    }

    #[test]
    fn invalid_http_or_content_type_is_rejected_before_body_send_completes() {
        for (code, content_type) in [
            (503, "application/grpc"),
            (200, "text/plain"),
            (200, "application/grpc-web"),
        ] {
            let response = http::Response::builder()
                .status(code)
                .header("content-type", content_type)
                .body(())
                .unwrap();
            assert!(matches!(
                duplex(response, endpoint_reply(), Some(status("0")), false, false),
                Err(ModuleError::Transport(_))
            ));
        }
    }

    #[test]
    fn grpc_content_type_suffix_and_parameters_are_accepted() {
        for content_type in ["application/grpc+proto", "application/grpc; charset=utf-8"] {
            let response = http::Response::builder()
                .header("content-type", content_type)
                .body(())
                .unwrap();
            assert!(duplex(response, endpoint_reply(), Some(status("0")), false, false).is_ok());
        }
    }

    #[test]
    fn trailers_only_status_is_checked() {
        for code in [None, Some("0"), Some("14"), Some("invalid")] {
            let mut response = ok_response();
            if let Some(code) = code {
                *response.headers_mut() = status(code);
                response
                    .headers_mut()
                    .insert("content-type", "application/grpc".parse().unwrap());
            }
            let result = duplex(response, vec![], None, true, false);
            if code == Some("0") {
                // Transport succeeded; no endpoint was supplied by ext_proc.
                assert!(matches!(result, Err(ModuleError::NoEndpoint)));
            } else {
                assert!(matches!(result, Err(ModuleError::Transport(_))));
            }
        }
    }

    #[test]
    fn terminal_status_is_required_even_if_initial_headers_have_status() {
        let mut response = ok_response();
        response
            .headers_mut()
            .insert("grpc-status", "0".parse().unwrap());
        assert!(matches!(
            duplex(response, endpoint_reply(), None, false, false),
            Err(ModuleError::Transport(_))
        ));
    }

    #[test]
    fn non_ok_trailers_are_rejected() {
        assert!(matches!(
            duplex(
                ok_response(),
                endpoint_reply(),
                Some(status("14")),
                false,
                false
            ),
            Err(ModuleError::Transport(_))
        ));
    }

    #[test]
    fn overflow_while_waiting_for_send_capacity_aborts_the_report() {
        use std::cell::{Cell, RefCell};

        #[derive(Default)]
        struct LateOverflow {
            sent: Cell<bool>,
            overflowed: Cell<bool>,
            waker: RefCell<Option<Waker>>,
        }
        impl BodyPoll for LateOverflow {
            fn poll_chunk(&self, _cx: &mut Context<'_>) -> Poll<Option<(Vec<u8>, bool)>> {
                if self.sent.replace(true) {
                    Poll::Pending
                } else {
                    Poll::Ready(Some((vec![0; 1024], false)))
                }
            }
            fn poll_overflow(&self, cx: &mut Context<'_>) -> Poll<()> {
                if self.overflowed.get() {
                    return Poll::Ready(());
                }
                *self.waker.borrow_mut() = Some(cx.waker().clone());
                Poll::Pending
            }
        }

        use envoy_types::pb::envoy::service::ext_proc::v3::BodyResponse;
        let mut data = endpoint_reply();
        data.extend(framed(Response::RequestBody(BodyResponse::default())));
        let body = LateOverflow::default();

        let (client_io, server_io) = tokio::io::duplex(4096);
        let client = async {
            let (mut sender, mut conn) = h2::client::handshake(client_io).await.unwrap();
            let (_, mut stream) = epp_call(
                &mut sender,
                &mut conn,
                "epp",
                false,
                grpc::encode(b"headers").into(),
                &[],
            )
            .await?;
            send_response_phase(
                &mut stream,
                &mut conn,
                grpc::encode(b"response headers").into(),
                &body,
            )
            .await
        };
        // The EPP never grants more than its initial 64-byte window, so the
        // reporter blocks on send capacity; only the overflow waker can wake it.
        let server = async {
            let mut conn = h2::server::Builder::new()
                .initial_window_size(64)
                .handshake::<_, Bytes>(server_io)
                .await
                .unwrap();
            let mut open = None;
            let mut data = Some(data);
            let mut received = 0;
            core::future::poll_fn(|cx| {
                if let Poll::Ready(Some(incoming)) = conn.poll_accept(cx) {
                    let (request, mut respond) = incoming.unwrap();
                    let mut body = respond.send_response(ok_response(), false).unwrap();
                    body.send_data(Bytes::from(data.take().unwrap()), false)
                        .unwrap();
                    open = Some((request, body));
                    cx.waker().wake_by_ref();
                }
                if let Some((request, _)) = &mut open {
                    while let Poll::Ready(Some(Ok(chunk))) = request.body_mut().poll_data(cx) {
                        received += chunk.len();
                    }
                    if received == 64 && !body.overflowed.replace(true) {
                        let waker = body.waker.borrow_mut().take();
                        waker.expect("overflow waker registered").wake();
                    }
                }
                Poll::<()>::Pending
            })
            .await;
        };
        assert!(matches!(
            run(client, server),
            Err(ModuleError::BodyOverflow)
        ));
    }

    #[test]
    fn status_after_the_request_body_reply_keeps_the_endpoint_whenever_it_arrives() {
        use envoy_types::pb::envoy::service::ext_proc::v3::BodyResponse;
        let mut data = endpoint_reply();
        data.extend(framed(Response::RequestBody(BodyResponse::default())));

        for (code, queued) in [("0", true), ("14", true), ("14", false)] {
            let (client_io, server_io) = tokio::io::duplex(4096);
            let client = async {
                let (mut sender, mut conn) = h2::client::handshake(client_io).await.unwrap();
                let (epp, mut stream) = epp_call(
                    &mut sender,
                    &mut conn,
                    "epp",
                    false,
                    grpc::encode(b"headers").into(),
                    &[],
                )
                .await?;
                assert_eq!(epp.endpoints[0].address, "127.0.0.1:8080");
                assert_eq!(stream.is_closed(), queued);
                let late = if queued {
                    Ok(MutationSet::default())
                } else {
                    send_response_phase(
                        &mut stream,
                        &mut conn,
                        grpc::encode(b"response headers").into(),
                        &ImmediateEos::new(),
                    )
                    .await
                };
                Ok::<_, ModuleError>((stream.take_error(), late))
            };
            let data = data.clone();
            let server = async {
                let mut conn = h2::server::handshake(server_io).await.unwrap();
                let mut open = None;
                let mut data = Some(data);
                let mut chunks = 0;
                let mut trailers = Some(status(code));
                core::future::poll_fn(|cx| {
                    if let Poll::Ready(Some(incoming)) = conn.poll_accept(cx) {
                        let (request, mut respond) = incoming.unwrap();
                        let mut body = respond.send_response(ok_response(), false).unwrap();
                        body.send_data(Bytes::from(data.take().unwrap()), false)
                            .unwrap();
                        if queued {
                            body.send_trailers(trailers.take().unwrap()).unwrap();
                        }
                        open = Some((request, body));
                        cx.waker().wake_by_ref();
                    }
                    if let Some((request, body)) = &mut open {
                        while let Poll::Ready(Some(Ok(_))) = request.body_mut().poll_data(cx) {
                            chunks += 1;
                        }
                        // Not queued: the status follows the first response-phase DATA.
                        if chunks > 1
                            && let Some(t) = trailers.take()
                        {
                            body.send_trailers(t).unwrap();
                            cx.waker().wake_by_ref();
                        }
                    }
                    Poll::<()>::Pending
                })
                .await;
            };
            let (error, late) = run(client, server).unwrap();
            match (code, queued) {
                ("0", _) => assert!(error.is_none() && late.is_ok()),
                (_, true) => {
                    assert!(late.is_ok() && matches!(error, Some(ModuleError::Transport(_))))
                }
                _ => assert!(error.is_none() && matches!(late, Err(ModuleError::Transport(_)))),
            }
        }
    }

    #[test]
    fn response_phase_checks_status_and_partial_frame_after_reply() {
        use envoy_types::pb::envoy::service::ext_proc::v3::BodyResponse;
        let mut data = endpoint_reply();
        data.extend(framed(Response::RequestBody(BodyResponse::default())));
        data.extend(framed(
            Response::ResponseHeaders(HeadersResponse::default()),
        ));
        assert!(duplex(ok_response(), data.clone(), Some(status("0")), false, true).is_ok());
        for trailers in [None, Some(status("14"))] {
            assert!(matches!(
                duplex(ok_response(), data.clone(), trailers, false, true),
                Err(ModuleError::Transport(_))
            ));
        }
        for partial in [vec![0, 0], vec![0, 0, 0, 0, 2, 1]] {
            let mut truncated = data.clone();
            truncated.extend(partial);
            assert!(matches!(
                duplex(ok_response(), truncated, Some(status("0")), false, true),
                Err(ModuleError::GrpcFrame(_))
            ));
        }
    }

    #[test]
    fn near_limit_messages_work_across_request_and_response_phases() {
        use envoy_types::pb::envoy::service::ext_proc::v3::BodyResponse;

        // A length-delimited unknown protobuf field pads a valid reply without
        // introducing header mutations or exceeding their separate limits.
        fn padded(frame: Vec<u8>) -> Vec<u8> {
            let mut payload = grpc::decode(&frame).unwrap().0.to_vec();
            let padding = MAX_RESPONSE_BUF - 5 - payload.len() - 2 - 3;
            prost::encoding::encode_varint((100 << 3) | 2, &mut payload);
            prost::encoding::encode_varint(padding as u64, &mut payload);
            payload.resize(payload.len() + padding, 0);
            let frame = grpc::encode(&payload);
            assert_eq!(frame.len(), MAX_RESPONSE_BUF);
            frame
        }

        let mut data = endpoint_reply();
        data.extend(padded(framed(Response::RequestBody(
            BodyResponse::default(),
        ))));
        data.extend(padded(framed(Response::ResponseHeaders(
            HeadersResponse::default(),
        ))));
        data.extend(framed(Response::ResponseBody(BodyResponse::default())));
        assert!(duplex(ok_response(), data, Some(status("0")), false, true).is_ok());
    }

    #[test]
    fn grpc_status_required() {
        let mut h = http::HeaderMap::new();
        assert!(check_grpc_status(&h).is_err());
        h.insert("grpc-status", "0".parse().unwrap());
        assert!(check_grpc_status(&h).is_ok());
    }

    #[test]
    fn grpc_status_error() {
        let mut h = http::HeaderMap::new();
        h.insert("grpc-status", "14".parse().unwrap());
        h.insert("grpc-message", "unavailable".parse().unwrap());
        assert!(check_grpc_status(&h).is_err());
        h.insert("grpc-status", "x".parse().unwrap());
        assert!(check_grpc_status(&h).is_err());
    }

    /// Test EPP timer that expires after a fixed number of polls.
    struct CountdownTimer {
        remaining: std::cell::Cell<usize>,
    }

    impl Future for CountdownTimer {
        type Output = ();
        fn poll(self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<()> {
            let r = self.remaining.get();
            if r == 0 {
                Poll::Ready(())
            } else {
                self.remaining.set(r - 1);
                cx.waker().wake_by_ref();
                Poll::Pending
            }
        }
    }

    #[test]
    fn slow_upstream_body_does_not_trigger_epp_timeout_but_stalled_epp_does() {
        use envoy_types::pb::envoy::service::ext_proc::v3::BodyResponse;
        use std::cell::Cell;

        struct SlowUpstreamBody {
            polls: Cell<usize>,
        }
        impl BodyPoll for SlowUpstreamBody {
            fn poll_chunk(&self, cx: &mut Context<'_>) -> Poll<Option<(Vec<u8>, bool)>> {
                let p = self.polls.get() + 1;
                self.polls.set(p);
                if p == 1 {
                    Poll::Ready(Some((b"data: first\n\n".to_vec(), false)))
                } else if p < 25 {
                    // Simulate 23 polls of upstream LLM decode silence (> 5-poll EPP timer!)
                    cx.waker().wake_by_ref();
                    Poll::Pending
                } else if p == 25 {
                    Poll::Ready(Some((b"data: [DONE]\n\n".to_vec(), true)))
                } else {
                    Poll::Ready(None)
                }
            }
        }

        // 1) Slow upstream (25 polls) with a tight 5-poll EPP timer succeeds cleanly.
        // 2) Stalled EPP trailers after END_STREAM triggers ModuleError::Timeout after 5 polls.
        let run_case = |stall_trailers: bool| -> Result<(), ModuleError> {
            let (client_io, server_io) = tokio::io::duplex(65536);
            let body = SlowUpstreamBody {
                polls: Cell::new(0),
            };
            let client = async {
                let (mut sender, mut conn) = h2::client::handshake(client_io).await.unwrap();
                let (_, mut stream) = epp_call(
                    &mut sender,
                    &mut conn,
                    "epp",
                    false,
                    grpc::encode(b"headers").into(),
                    &[grpc::encode(b"body").into()],
                )
                .await?;
                send_response_phase_with_epp_timeout(
                    &mut stream,
                    &mut conn,
                    Bytes::from(
                        notify::encode_response_headers(
                            "127.0.0.1:8080",
                            notify::UpstreamResponse::default(),
                        )
                        .unwrap(),
                    ),
                    &body,
                    || CountdownTimer {
                        remaining: Cell::new(5),
                    },
                )
                .await?;
                Ok(())
            };
            let server = async {
                let mut conn = h2::server::handshake(server_io).await.unwrap();
                let mut active: Option<(http::Request<RecvStream>, h2::SendStream<Bytes>)> = None;
                let mut trailers_sent = false;
                core::future::poll_fn(|cx| {
                    if let Poll::Ready(Some(inc)) = conn.poll_accept(cx) {
                        assert!(active.is_none());
                        let (req, mut send) = inc.unwrap();
                        let mut reply = endpoint_reply();
                        reply.extend(framed(Response::RequestBody(BodyResponse::default())));
                        let mut resp_stream = send.send_response(ok_response(), false).unwrap();
                        resp_stream.send_data(Bytes::from(reply), false).unwrap();
                        active = Some((req, resp_stream));
                    }
                    if let Some((req, resp_stream)) = &mut active {
                        while let Poll::Ready(Some(Ok(chunk))) = req.body_mut().poll_data(cx) {
                            let _ = req.body_mut().flow_control().release_capacity(chunk.len());
                        }
                        if req.body().is_end_stream() && !trailers_sent && !stall_trailers {
                            trailers_sent = true;
                            resp_stream
                                .send_data(
                                    Bytes::from(framed(Response::ResponseHeaders(
                                        HeadersResponse::default(),
                                    ))),
                                    false,
                                )
                                .unwrap();
                            resp_stream.send_trailers(status("0")).unwrap();
                            cx.waker().wake_by_ref();
                        }
                    }
                    Poll::<()>::Pending
                })
                .await;
            };
            run(client, server)
        };

        assert!(run_case(false).is_ok());
        assert!(matches!(run_case(true), Err(ModuleError::Timeout)));
    }

    #[test]
    fn epp_timeout_resets_on_send_progress_and_fires_on_flow_control_stall() {
        use envoy_types::pb::envoy::service::ext_proc::v3::BodyResponse;

        // The EPP's 32-byte stream window forces the 4 KiB response headers
        // frame through ~128 window updates, far more polls than the 5-poll
        // timer allows unless it resets on each send.
        let run_case = |release_capacity: bool| -> Result<(), ModuleError> {
            let (client_io, server_io) = tokio::io::duplex(65536);
            let client = async {
                let (mut sender, mut conn) = h2::client::handshake(client_io).await.unwrap();
                let (_, mut stream) = epp_call(
                    &mut sender,
                    &mut conn,
                    "epp",
                    false,
                    grpc::encode(b"headers").into(),
                    &[],
                )
                .await?;
                send_response_phase_with_epp_timeout(
                    &mut stream,
                    &mut conn,
                    vec![0; 4096].into(),
                    &ImmediateEos::new(),
                    || CountdownTimer {
                        remaining: std::cell::Cell::new(5),
                    },
                )
                .await?;
                Ok(())
            };
            let server = async {
                let mut conn = h2::server::Builder::new()
                    .initial_window_size(32)
                    .handshake::<_, Bytes>(server_io)
                    .await
                    .unwrap();
                let mut active: Option<(http::Request<RecvStream>, h2::SendStream<Bytes>)> = None;
                let mut trailers_sent = false;
                core::future::poll_fn(|cx| {
                    if let Poll::Ready(Some(inc)) = conn.poll_accept(cx) {
                        let (req, mut send) = inc.unwrap();
                        let mut reply = endpoint_reply();
                        reply.extend(framed(Response::RequestBody(BodyResponse::default())));
                        let mut resp_stream = send.send_response(ok_response(), false).unwrap();
                        resp_stream.send_data(Bytes::from(reply), false).unwrap();
                        active = Some((req, resp_stream));
                    }
                    if let Some((req, resp_stream)) = &mut active {
                        while let Poll::Ready(Some(Ok(chunk))) = req.body_mut().poll_data(cx) {
                            if release_capacity {
                                let _ = req.body_mut().flow_control().release_capacity(chunk.len());
                            }
                        }
                        if req.body().is_end_stream() && !trailers_sent {
                            trailers_sent = true;
                            resp_stream.send_trailers(status("0")).unwrap();
                            cx.waker().wake_by_ref();
                        }
                    }
                    Poll::<()>::Pending
                })
                .await;
            };
            run(client, server)
        };

        assert!(run_case(true).is_ok());
        assert!(matches!(run_case(false), Err(ModuleError::Timeout)));
    }
}

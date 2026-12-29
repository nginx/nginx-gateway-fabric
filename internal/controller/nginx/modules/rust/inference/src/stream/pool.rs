//! Per-worker pool of HTTP/2 connections to EPPs.
//!
//! Requests open streams on a shared connection instead of connecting, doing
//! TLS and the h2 handshake per request. Each connection is driven by its own
//! detached task; requests hold a [`Lease`] while their stream is in use.
//!
//! Every task that polls pooled h2 state must run under
//! [`super::defer::deferred`] (see that module for why).

use core::cell::{Cell, RefCell};
use core::future::Future;
use core::pin::Pin;
use core::ptr::{self, NonNull};
use core::task::{Context, Poll, Waker};
use core::time::Duration;
use std::collections::HashMap;
use std::net::SocketAddr;
use std::rc::Rc;

use bytes::Bytes;
use h2::client::SendRequest;
use h2::{Ping, PingPong};
use ngx::async_::Sleep;

use super::client::{self, ConnDriver};
use super::defer::deferred;
use super::timeout::with_cancelable_timeout;
use crate::config::types::{LocationConfig, SslContext};
use crate::error::ModuleError;
use crate::net::peer_conn::{PeerConnection, SocketHandle};

/// Connections per EPP while one still has a free stream slot. A second one
/// opens once the first carries a stream.
const MAX_CONNS: usize = 2;

/// Dials are shared by locations with different timeouts; each request still
/// bounds its own wait with `inference_epp_timeout`.
const CONNECT_TIMEOUT: Duration = Duration::from_secs(10);

/// Sockets per EPP, including dials and retired connections still finishing
/// streams. Dialing and age rotation wait for room. When every connection is at
/// the EPP's stream limit, more open up to this, so a worker runs at most
/// `MAX_LIVE` × that limit requests at once; each Notify report holds its stream
/// until the upstream response ends.
const MAX_LIVE: usize = 4;

/// Connections are replaced after this, so new or failed-over EPP pods get traffic.
const MAX_AGE: Duration = Duration::from_secs(60);

/// How often a connection due for rotation rechecks for room.
const ROTATE_RETRY: Duration = Duration::from_secs(10);

/// A connection that doesn't answer a probe PING within this is closed.
const PING_TIMEOUT: Duration = Duration::from_secs(10);

/// Pool key: locations with the same EPP and TLS settings share connections.
#[derive(Clone, PartialEq, Eq, Hash)]
struct Key {
    endpoint: String,
    ssl: Option<SslContext>,
}

/// Connections to one EPP, kept for the worker's lifetime so requests and
/// connections always share one waiter queue.
struct Pool {
    key: Key,
    /// Connections taking new streams, and dials in progress.
    entries: RefCell<Vec<Slot>>,
    /// Open connections, including retired ones still finishing streams.
    live: RefCell<Vec<Rc<PooledConn>>>,
    /// Requests waiting for a connection or a stream slot.
    waiters: RefCell<Waiters>,
}

impl Pool {
    fn new(key: Key) -> Self {
        Self {
            key,
            entries: RefCell::default(),
            live: RefCell::default(),
            waiters: RefCell::default(),
        }
    }

    /// Open and dialing sockets, counted against `MAX_LIVE`.
    fn sockets(&self) -> usize {
        let entries = self.entries.borrow();
        let dialing = entries
            .iter()
            .filter(|s| matches!(s, Slot::Connecting(_)))
            .count();
        self.live.borrow().len() + dialing
    }

    fn wake_one(&self) {
        let waker = self.waiters.borrow_mut().wake_one();
        if let Some(waker) = waker {
            waker.wake();
        }
    }

    fn wake_all(&self) {
        let wakers = self.waiters.borrow_mut().wake_all();
        for waker in wakers {
            waker.wake();
        }
    }
}

/// FIFO of waiting requests. Vacated slots are reused, so memory and wakeups
/// track the peak number of concurrent waiters.
#[derive(Default)]
struct Waiters {
    slots: Vec<WaitSlot>,
    free: Vec<usize>,
    head: Option<usize>,
    tail: Option<usize>,
}

#[derive(Default)]
struct WaitSlot {
    waker: Option<Waker>,
    /// In the queue; cleared once woken.
    queued: bool,
    prev: Option<usize>,
    next: Option<usize>,
}

impl Waiters {
    fn insert(&mut self, waker: &Waker) -> usize {
        let i = self.free.pop().unwrap_or_else(|| {
            self.slots.push(WaitSlot::default());
            self.slots.len() - 1
        });
        self.slots[i].waker = Some(waker.clone());
        self.slots[i].queued = true;
        self.slots[i].prev = self.tail;
        match self.tail {
            Some(t) => self.slots[t].next = Some(i),
            None => self.head = Some(i),
        }
        self.tail = Some(i);
        i
    }

    /// Vacate a slot; returns whether it had been woken.
    fn remove(&mut self, i: usize) -> bool {
        let woken = !self.slots[i].queued;
        if !woken {
            self.unlink(i);
        }
        self.slots[i] = WaitSlot::default();
        self.free.push(i);
        woken
    }

    fn wake_one(&mut self) -> Option<Waker> {
        let i = self.head?;
        self.unlink(i);
        self.slots[i].waker.take()
    }

    fn wake_all(&mut self) -> Vec<Waker> {
        core::iter::from_fn(|| self.wake_one()).collect()
    }

    fn unlink(&mut self, i: usize) {
        let (prev, next) = (self.slots[i].prev.take(), self.slots[i].next.take());
        match prev {
            Some(p) => self.slots[p].next = next,
            None => self.head = next,
        }
        match next {
            Some(n) => self.slots[n].prev = prev,
            None => self.tail = prev,
        }
        self.slots[i].queued = false;
    }
}

struct PooledConn {
    /// Taken on retirement, so h2 closes the connection once its streams end.
    send_request: RefCell<Option<SendRequest<Bytes>>>,
    in_flight: Cell<usize>,
    /// Owned here rather than by the driver task so worker exit can close it.
    conn: RefCell<Option<client::EppConnection>>,
    probe: Cell<bool>,
    /// A probe PING is outstanding, so new streams go elsewhere.
    probing: Cell<bool>,
    driver: RefCell<Option<Waker>>,
    socket: Option<SocketHandle>,
}

impl PooledConn {
    fn new(send_request: Option<SendRequest<Bytes>>, in_flight: usize) -> Self {
        Self {
            send_request: RefCell::new(send_request),
            in_flight: Cell::new(in_flight),
            conn: RefCell::new(None),
            probe: Cell::new(false),
            probing: Cell::new(false),
            driver: RefCell::new(None),
            socket: None,
        }
    }

    /// An idle socket is in nginx's reusable queue, so ordinary traffic can
    /// reclaim it when the worker runs low on connections.
    fn set_idle(&self, idle: bool) {
        if let Some(socket) = &self.socket {
            socket.set_reusable(idle);
        }
    }

    /// nginx closed the socket, before the driver has seen it.
    fn reclaimed(&self) -> bool {
        self.socket.as_ref().is_some_and(SocketHandle::is_closed)
    }

    /// Close the socket now.
    fn close(&self) {
        // Dropped outside the borrows: h2 may wake tasks.
        let (send_request, conn) = (
            self.send_request.borrow_mut().take(),
            self.conn.borrow_mut().take(),
        );
        drop((send_request, conn));
    }

    /// Below the EPP's concurrent stream limit, so a new stream opens without queueing.
    fn has_slot(&self) -> bool {
        !self.reclaimed()
            && !self.probing.get()
            && self
                .max_streams()
                .is_none_or(|max| self.in_flight.get() < max)
    }

    fn max_streams(&self) -> Option<usize> {
        self.send_request
            .borrow()
            .as_ref()
            .map(SendRequest::current_max_send_streams)
    }

    /// Records the EPP's current stream limit; true if it rose and freed a slot.
    fn limit_raised(&self, last: &mut Option<usize>) -> bool {
        let max = self.max_streams();
        let prev = core::mem::replace(last, max);
        max > prev && self.has_slot()
    }
}

enum Slot {
    Connecting(Rc<Connecting>),
    Ready(Rc<PooledConn>),
}

type Dialed = (
    SendRequest<Bytes>,
    client::EppConnection,
    PingPong,
    SocketHandle,
);
type Dial = Pin<Box<dyn Future<Output = Result<Dialed, ModuleError>>>>;

#[derive(Default)]
struct Connecting {
    result: RefCell<Option<Result<Rc<PooledConn>, ModuleError>>>,
    /// Owned here rather than by the dial task so worker exit can close it.
    dial: RefCell<Option<Dial>>,
}

thread_local! {
    static POOL: RefCell<HashMap<Key, Rc<Pool>>> = RefCell::new(HashMap::new());
}

/// A request's claim on a pooled connection.
pub(crate) struct Lease {
    conn: Rc<PooledConn>,
    send_request: SendRequest<Bytes>,
    pool: Rc<Pool>,
}

impl Lease {
    /// A handle for opening the stream, separate so the lease can drive alongside.
    pub(crate) fn send_request(&self) -> SendRequest<Bytes> {
        self.send_request.clone()
    }

    /// Stop handing this connection to new requests. Existing streams finish.
    pub(crate) fn retire(&self) {
        retire(&self.pool, &self.conn);
    }

    /// Check the connection is alive with a PING; it closes if there's no reply.
    pub(crate) fn probe(&self) {
        self.conn.probe.set(true);
        self.conn.probing.set(true);
        if let Some(waker) = &*self.conn.driver.borrow() {
            waker.wake_by_ref();
        }
    }
}

impl Drop for Lease {
    fn drop(&mut self) {
        let in_flight = self.conn.in_flight.get() - 1;
        self.conn.in_flight.set(in_flight);
        if in_flight == 0 {
            self.conn.set_idle(true);
        }
        self.pool.wake_one();
    }
}

impl ConnDriver for Lease {
    fn poll_conn(&mut self, _cx: &mut Context<'_>) -> Poll<ModuleError> {
        // The driver task polls the connection; h2 fails streams when it closes.
        if self.conn.conn.borrow().is_some() {
            Poll::Pending
        } else {
            Poll::Ready(ModuleError::Transport("EPP connection closed".into()))
        }
    }
}

enum Pick {
    /// A connection with a free stream slot, and another connection to dial.
    Use(Rc<PooledConn>, Option<Rc<Connecting>>),
    /// Wait for a slot, a connection change, or this dial.
    Wait(Option<Rc<Connecting>>),
    Connect(Rc<Connecting>),
    /// This request's dial failed and no connection remains.
    Fail,
}

/// Lease a connection to the location's EPP, connecting if needed.
pub(crate) async fn acquire(conf: &LocationConfig) -> Result<Lease, ModuleError> {
    let pool = pool_for(Key {
        endpoint: conf.endpoint().to_owned(),
        ssl: conf.ssl_ctx.clone(),
    });
    let mut dial_error = None;
    let conn = loop {
        let dial = match pick(&pool, dial_error.is_none()) {
            Pick::Use(conn, grow) => {
                if let Some(dial) = grow {
                    spawn_connect(&pool, dial);
                }
                break conn;
            }
            Pick::Wait(dial) => dial,
            Pick::Connect(dial) => {
                spawn_connect(&pool, Rc::clone(&dial));
                Some(dial)
            }
            Pick::Fail => return Err(dial_error.expect("fails only after a dial error")),
        };
        // After a failed dial, keep waiting for a slot on the remaining connections.
        if let Err(e) = wait(&pool, dial).await {
            dial_error = Some(e);
        }
    };

    let send_request = conn
        .send_request
        .borrow()
        .clone()
        .ok_or_else(|| ModuleError::Unprocessed("EPP connection retired".into()))?;
    conn.in_flight.set(conn.in_flight.get() + 1);
    if conn.in_flight.get() == 1 {
        conn.set_idle(false);
    }
    Ok(Lease {
        conn,
        send_request,
        pool,
    })
}

fn pool_for(key: Key) -> Rc<Pool> {
    POOL.with_borrow_mut(|pools| {
        Rc::clone(
            pools
                .entry(key)
                .or_insert_with_key(|key| Rc::new(Pool::new(key.clone()))),
        )
    })
}

/// A dialed connection that closed or retired before the waiter resumed would
/// make the next pick dial again; fail instead so the caller's retry limit applies.
fn usable(conn: &Rc<PooledConn>) -> Result<(), ModuleError> {
    if conn.conn.borrow().is_some() && !conn.reclaimed() && conn.send_request.borrow().is_some() {
        Ok(())
    } else {
        Err(ModuleError::Unprocessed(
            "EPP connection closed after connecting".into(),
        ))
    }
}

/// Without `may_dial`, the request only waits for a slot on the remaining
/// connections, failing once none remain.
fn pick(pool: &Pool, may_dial: bool) -> Pick {
    let entries = pool.entries.borrow();
    let mut ready: Option<&Rc<PooledConn>> = None;
    let mut connecting = None;
    for slot in entries.iter() {
        match slot {
            Slot::Ready(conn) if conn.has_slot() => {
                if ready.is_none_or(|r| conn.in_flight.get() < r.in_flight.get()) {
                    ready = Some(conn);
                }
            }
            Slot::Ready(_) => {}
            Slot::Connecting(c) => connecting = connecting.or(Some(c)),
        }
    }
    let (ready, connecting) = (ready.cloned(), connecting.cloned());
    let (empty, below_conns) = (entries.is_empty(), entries.len() < MAX_CONNS);
    drop(entries);
    // Counted only when another socket is an option.
    let can_dial = || may_dial && connecting.is_none() && pool.sockets() < MAX_LIVE;
    match ready {
        Some(conn) => {
            let grow =
                (conn.in_flight.get() > 0 && below_conns && can_dial()).then(|| push_dial(pool));
            Pick::Use(conn, grow)
        }
        None if can_dial() => Pick::Connect(push_dial(pool)),
        None if empty && !may_dial => Pick::Fail,
        None => Pick::Wait(connecting),
    }
}

fn push_dial(pool: &Pool) -> Rc<Connecting> {
    let dial = Rc::new(Connecting::default());
    pool.entries
        .borrow_mut()
        .push(Slot::Connecting(Rc::clone(&dial)));
    dial
}

fn wait(pool: &Pool, dial: Option<Rc<Connecting>>) -> Wait<'_> {
    Wait {
        pool,
        dial,
        slot: None,
    }
}

/// Waits until the caller should pick again, or fails with `dial`'s error.
struct Wait<'a> {
    pool: &'a Pool,
    dial: Option<Rc<Connecting>>,
    /// Registered queue slot; cleared once the wait completes.
    slot: Option<usize>,
}

impl Future for Wait<'_> {
    type Output = Result<(), ModuleError>;

    fn poll(mut self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<Self::Output> {
        let this = &mut *self;
        if let Some(dial) = &this.dial
            && let Some(result) = &*dial.result.borrow()
        {
            if let Some(i) = this.slot.take() {
                this.pool.waiters.borrow_mut().remove(i);
            }
            return Poll::Ready(match result {
                Ok(conn) => usable(conn),
                Err(e) => Err(e.clone()),
            });
        }
        let mut waiters = this.pool.waiters.borrow_mut();
        match this.slot {
            Some(i) if !waiters.slots[i].queued => {
                waiters.remove(i);
                this.slot = None;
                return Poll::Ready(Ok(()));
            }
            Some(i) => match &mut waiters.slots[i].waker {
                Some(waker) => waker.clone_from(cx.waker()),
                none => *none = Some(cx.waker().clone()),
            },
            None => this.slot = Some(waiters.insert(cx.waker())),
        }
        Poll::Pending
    }
}

impl Drop for Wait<'_> {
    fn drop(&mut self) {
        let Some(i) = self.slot else {
            return;
        };
        let woken = self.pool.waiters.borrow_mut().remove(i);
        // An unused wakeup may be the only one for a freed stream slot.
        if woken {
            self.pool.wake_one();
        }
    }
}

fn spawn_connect(pool: &Rc<Pool>, connecting: Rc<Connecting>) {
    let dial_pool = Rc::clone(pool);
    *connecting.dial.borrow_mut() = Some(Box::pin(async move { connect(&dial_pool.key).await }));
    let pool = Rc::clone(pool);
    // The task may run inline; no pool borrow is held here.
    ngx::async_::spawn(deferred(async move {
        let dial = core::future::poll_fn(|cx| match connecting.dial.borrow_mut().as_mut() {
            Some(dial) => dial.as_mut().poll(cx),
            None => Poll::Ready(Err(ModuleError::Transport("worker exiting".into()))),
        });
        // Requests waiting on the dial bound their own wait, so exit needn't wait for it.
        let result = with_cancelable_timeout(CONNECT_TIMEOUT, dial)
            .await
            .and_then(|r| r);
        drop(connecting.dial.take());
        let (result, ping_pong) = match result {
            Ok((send_request, conn, ping_pong, socket)) => {
                let mut pooled = PooledConn::new(Some(send_request), 0);
                *pooled.conn.borrow_mut() = Some(conn);
                pooled.socket = Some(socket);
                (Ok(Rc::new(pooled)), Some(ping_pong))
            }
            Err(e) => (Err(e), None),
        };

        {
            let mut entries = pool.entries.borrow_mut();
            let pos = entries
                .iter()
                .position(|s| matches!(s, Slot::Connecting(c) if Rc::ptr_eq(c, &connecting)));
            match (&result, pos) {
                (Ok(conn), Some(i)) => entries[i] = Slot::Ready(Rc::clone(conn)),
                (Err(_), Some(i)) => drop(entries.remove(i)),
                (_, None) => {}
            }
        }
        // Pooled before its driver starts, which may run inline and retire it.
        if let (Ok(conn), Some(ping_pong)) = (&result, ping_pong) {
            spawn_driver(&pool, Rc::clone(conn), ping_pong);
            conn.set_idle(true);
        }
        *connecting.result.borrow_mut() = Some(result);
        pool.wake_all();
    }))
    .detach();
}

fn spawn_driver(pool: &Rc<Pool>, pooled: Rc<PooledConn>, ping_pong: PingPong) {
    pool.live.borrow_mut().push(Rc::clone(&pooled));
    let pool = Rc::clone(pool);
    ngx::async_::spawn(deferred(async move {
        if let Err(e) = drive(&pool, &pooled, ping_pong).await {
            ngx::ngx_log_error!(
                nginx_sys::NGX_LOG_INFO,
                ngx::log::ngx_cycle_log().as_ptr(),
                "inference: EPP connection to {} closed: {}",
                pool.key.endpoint,
                e
            );
        }
        pool.live.borrow_mut().retain(|c| !Rc::ptr_eq(c, &pooled));
        pooled.close();
        // Also wakes waiters, which may now dial in the closed socket's place.
        retire(&pool, &pooled);
    }))
    .detach();
}

/// An idle connection closes as soon as it is retired; a busy one keeps its
/// socket until its streams end, so its replacement needs room under `MAX_LIVE`.
fn may_rotate(in_flight: usize, live: usize) -> bool {
    in_flight == 0 || live < MAX_LIVE
}

/// Run the connection until it closes, retiring it at `MAX_AGE` or on GOAWAY,
/// and closing it if a probe PING goes unanswered.
async fn drive(
    pool: &Pool,
    pooled: &Rc<PooledConn>,
    mut ping_pong: PingPong,
) -> Result<(), String> {
    let mut age = Some(ngx::async_::sleep(MAX_AGE));
    let mut pong_deadline: Option<Sleep> = None;
    let mut max_streams = pooled.max_streams();

    core::future::poll_fn(|cx| {
        {
            let mut driver = pooled.driver.borrow_mut();
            if !driver.as_ref().is_some_and(|w| w.will_wake(cx.waker())) {
                *driver = Some(cx.waker().clone());
            }
        }

        while let Some(sleep) = &mut age
            && Pin::new(sleep).poll(cx).is_ready()
        {
            if may_rotate(pooled.in_flight.get(), pool.sockets()) {
                age = None;
                retire(pool, pooled);
            } else {
                age = Some(ngx::async_::sleep(ROTATE_RETRY));
            }
        }

        if pong_deadline.is_none() && pooled.probe.take() {
            if let Err(e) = ping_pong.send_ping(Ping::opaque()) {
                return Poll::Ready(Err(e.to_string()));
            }
            pooled.probing.set(true);
            pong_deadline = Some(ngx::async_::sleep(PING_TIMEOUT));
        }
        if let Some(deadline) = &mut pong_deadline {
            match ping_pong.poll_pong(cx) {
                Poll::Ready(Ok(_)) => {
                    pong_deadline = None;
                    pooled.probing.set(false);
                    pool.wake_all();
                }
                Poll::Ready(Err(e)) => return Poll::Ready(Err(e.to_string())),
                Poll::Pending => {
                    if Pin::new(deadline).poll(cx).is_ready() {
                        return Poll::Ready(Err("no reply to PING".into()));
                    }
                }
            }
        }

        let polled = match pooled.conn.borrow_mut().as_mut() {
            Some(conn) => Pin::new(conn).poll(cx).map_err(|e| e.to_string()),
            None => return Poll::Ready(Ok(())),
        };
        let refused = pooled
            .send_request
            .borrow_mut()
            .as_mut()
            .and_then(|s| new_stream_error(s, cx));
        if refused.is_some() {
            // A graceful GOAWAY: existing streams finish, new ones go elsewhere.
            retire(pool, pooled);
        } else if pooled.limit_raised(&mut max_streams) {
            pool.wake_all();
        }
        polled
    })
    .await
}

/// The error new streams would fail with, such as a received GOAWAY.
fn new_stream_error(
    send_request: &mut SendRequest<Bytes>,
    cx: &mut Context<'_>,
) -> Option<h2::Error> {
    match send_request.poll_ready(cx) {
        Poll::Ready(Err(e)) => Some(e),
        _ => None,
    }
}

/// Close every EPP connection, including dials in progress. Called at worker
/// exit, after which no task runs again, so nginx doesn't find the sockets open.
pub(crate) fn close_all() {
    for pool in POOL.take().into_values() {
        let dials: Vec<_> = pool
            .entries
            .borrow()
            .iter()
            .filter_map(|s| match s {
                Slot::Connecting(c) => c.dial.take(),
                Slot::Ready(_) => None,
            })
            .collect();
        drop(dials);
        for conn in pool.live.take() {
            conn.close();
        }
    }
}

fn retire(pool: &Pool, conn: &Rc<PooledConn>) {
    // Drop outside the entries borrow: h2 may wake the driver task.
    let send_request = conn.send_request.borrow_mut().take();
    pool.entries
        .borrow_mut()
        .retain(|s| !matches!(s, Slot::Ready(c) if Rc::ptr_eq(c, conn)));
    drop(send_request);
    // Waiters may need to dial a replacement.
    pool.wake_all();
}

/// Parse the `IP:port` (or `[IPv6]:port`) the controller emits for the EPP.
fn parse_endpoint_addr(
    endpoint: &str,
) -> Result<(libc::sockaddr_storage, nginx_sys::socklen_t), ModuleError> {
    let addr: SocketAddr = endpoint.parse().map_err(|e| {
        ModuleError::Transport(format!("invalid EPP endpoint address '{endpoint}': {e}"))
    })?;
    Ok(crate::balancer::sockaddr_from(addr))
}

/// Connect, optionally handshake TLS, handshake h2 and wait for the EPP's settings.
async fn connect(key: &Key) -> Result<Dialed, ModuleError> {
    let endpoint = key.endpoint.as_str();
    let (mut sockaddr, socklen) = parse_endpoint_addr(endpoint)?;
    let ngx_addr = nginx_sys::ngx_addr_t {
        sockaddr: ptr::from_mut(&mut sockaddr).cast(),
        socklen,
        name: nginx_sys::ngx_str_t::empty(),
    };

    // The connection outlives any request, so it logs to the cycle log.
    let log = NonNull::new(ngx::log::ngx_cycle_log().as_ptr())
        .ok_or_else(|| ModuleError::Transport("null log pointer".into()))?;
    let mut pc: Pin<Box<PeerConnection>> = Box::pin(
        PeerConnection::new(log)
            .map_err(|e| ModuleError::Transport(format!("peer connection init: {e}")))?,
    );
    pc.as_mut()
        .connect(&ngx_addr)
        .await
        .map_err(|e| ModuleError::Transport(format!("connect to {endpoint}: {e}")))?;

    if let Some(ssl_ctx) = &key.ssl {
        let ssl = ssl_ctx.as_ngx_ssl();
        core::future::poll_fn(|cx| pc.as_mut().poll_ssl_handshake(&ssl, ssl_ctx.name(), cx))
            .await
            .map_err(|e| ModuleError::Transport(format!("TLS handshake: {e}")))?;
    }

    let socket = pc.socket();
    let (mut send_request, mut conn) = client::h2_builder()
        .handshake(pc)
        .await
        .map_err(|e| ModuleError::Transport(format!("h2 handshake: {e}")))?;

    // The EPP's SETTINGS precede its PING reply, so afterwards its stream limit
    // is known and a burst isn't assigned past it.
    let mut ping_pong = conn
        .ping_pong()
        .ok_or_else(|| ModuleError::Transport("h2 PING unavailable".into()))?;
    let settings_error = |e| client::h2_error("h2 connection before settings", e);
    ping_pong
        .send_ping(Ping::opaque())
        .map_err(settings_error)?;
    // No stream is open yet, so a GOAWAY or clean close is safe to retry.
    core::future::poll_fn(|cx| {
        if let Poll::Ready(result) = Pin::new(&mut conn).poll(cx) {
            return Poll::Ready(Err(result.map_or_else(settings_error, |()| {
                ModuleError::Unprocessed("h2 connection closed before settings".into())
            })));
        }
        if let Some(e) = new_stream_error(&mut send_request, cx) {
            return Poll::Ready(Err(settings_error(e)));
        }
        ping_pong
            .poll_pong(cx)
            .map(|r| r.map(drop).map_err(settings_error))
    })
    .await?;
    Ok((send_request, conn, ping_pong, socket))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn key() -> Key {
        Key {
            endpoint: "10.0.0.1:9002".into(),
            ssl: None,
        }
    }

    fn ready(in_flight: usize) -> PooledConn {
        PooledConn::new(None, in_flight)
    }

    /// A connection whose EPP allows two concurrent streams.
    fn limited(in_flight: usize) -> PooledConn {
        PooledConn::new(Some(h2_pair(2).0), in_flight)
    }

    /// A pool of open connections that take new streams.
    fn pool_of(conns: Vec<PooledConn>) -> Pool {
        let pool = Pool::new(key());
        for conn in conns.into_iter().map(Rc::new) {
            pool.live.borrow_mut().push(Rc::clone(&conn));
            pool.entries.borrow_mut().push(Slot::Ready(conn));
        }
        pool
    }

    /// Retired connections still finishing streams.
    fn draining(pool: &Pool, n: usize) {
        for _ in 0..n {
            pool.live.borrow_mut().push(Rc::new(ready(1)));
        }
    }

    #[test]
    fn locations_with_same_tls_settings_share_a_key() {
        use core::hash::BuildHasher;

        let key = |endpoint: &str, name: Option<&str>| Key {
            endpoint: endpoint.into(),
            ssl: name.map(|n| SslContext::new(false, None, Some(n)).unwrap()),
        };
        let tls = |verify, ca| Key {
            ssl: Some(SslContext::new(verify, ca, Some("epp")).unwrap()),
            ..key("10.0.0.1:9002", None)
        };
        let state = std::hash::RandomState::new();

        // Separate contexts, as built per location, with identical settings.
        let (a, b) = (
            key("10.0.0.1:9002", Some("epp")),
            key("10.0.0.1:9002", Some("epp")),
        );
        assert!(a == b);
        assert_eq!(state.hash_one(&a), state.hash_one(&b));

        assert!(a != key("10.0.0.1:9002", Some("other")));
        assert!(a != key("10.0.0.2:9002", Some("epp")));
        assert!(a != key("10.0.0.1:9002", None));
        assert!(key("10.0.0.1:9002", None) == key("10.0.0.1:9002", None));
        // The CA bundle is ignored without verification.
        assert!(a == tls(false, Some("/unused.pem")));
        assert!(a != tls(true, None));
    }

    #[test]
    fn pick_dials_once_reuses_idle_and_grows_when_busy() {
        let pool = pool_of(vec![]);
        assert!(matches!(pick(&pool, true), Pick::Connect(_)));
        assert!(matches!(pool.entries.borrow()[..], [Slot::Connecting(_)]));
        assert!(matches!(pick(&pool, true), Pick::Wait(Some(_))));
        assert_eq!(pool.entries.borrow().len(), 1);

        assert!(matches!(
            pick(&pool_of(vec![ready(0)]), true),
            Pick::Use(_, None)
        ));

        // A busy connection grows the pool once.
        let pool = pool_of(vec![ready(1)]);
        assert!(matches!(pick(&pool, true), Pick::Use(_, Some(_))));
        assert!(matches!(pick(&pool, true), Pick::Use(_, None)));

        // Past MAX_CONNS, a connection with a free slot doesn't grow the pool.
        let Pick::Use(conn, None) = pick(&pool_of(vec![ready(3), ready(1), ready(2)]), true) else {
            panic!("expected the least loaded connection");
        };
        assert_eq!(conn.in_flight.get(), 1);
    }

    #[test]
    fn draining_sockets_and_dials_count_against_the_limit() {
        let pool = pool_of(vec![]);
        draining(&pool, MAX_LIVE);
        assert!(matches!(pick(&pool, true), Pick::Wait(None)));
        assert!(pool.entries.borrow().is_empty());

        // The grow dial is counted.
        let pool = pool_of(vec![ready(1)]);
        draining(&pool, MAX_LIVE - 2);
        assert!(matches!(pick(&pool, true), Pick::Use(_, Some(_))));
        assert_eq!(pool.sockets(), MAX_LIVE);
        let full = pool_of(vec![ready(1)]);
        draining(&full, MAX_LIVE - 1);
        assert!(matches!(pick(&full, true), Pick::Use(_, None)));

        // A busy connection rotates only with room for its replacement.
        assert!(may_rotate(0, MAX_LIVE));
        assert!(may_rotate(3, MAX_LIVE - 1));
        assert!(!may_rotate(3, MAX_LIVE));
    }

    /// An in-memory client and server whose SETTINGS allow `max_streams` concurrent streams.
    fn h2_pair(
        max_streams: u32,
    ) -> (
        SendRequest<Bytes>,
        h2::client::Connection<tokio::io::DuplexStream, Bytes>,
        h2::server::Connection<tokio::io::DuplexStream, Bytes>,
    ) {
        let (client_io, server_io) = tokio::io::duplex(4096);
        let mut cx = Context::from_waker(Waker::noop());
        let mut client = Box::pin(h2::client::handshake(client_io));
        let mut server = Box::pin(
            h2::server::Builder::new()
                .max_concurrent_streams(max_streams)
                .handshake::<_, Bytes>(server_io),
        );
        let (mut sender, mut conn, mut srv) = (None, None, None);
        for _ in 0..100 {
            if sender.is_none()
                && let Poll::Ready(r) = client.as_mut().poll(&mut cx)
            {
                let (s, c) = r.unwrap();
                (sender, conn) = (Some(s), Some(c));
            }
            if srv.is_none()
                && let Poll::Ready(r) = server.as_mut().poll(&mut cx)
            {
                srv = Some(r.unwrap());
            }
            if let Some(c) = &mut conn {
                let _ = Pin::new(c).poll(&mut cx);
            }
            if let Some(s) = &mut srv {
                let _ = s.poll_accept(&mut cx);
            }
            if let (Some(s), Some(_), Some(_)) = (&sender, &conn, &srv)
                && s.current_max_send_streams() == max_streams as usize
            {
                return (sender.unwrap(), conn.unwrap(), srv.unwrap());
            }
        }
        panic!("SETTINGS were not exchanged");
    }

    #[test]
    fn burst_waits_for_a_stream_slot_instead_of_queueing_on_a_full_connection() {
        // The first connection is at the EPP's limit: dial the second.
        assert!(matches!(
            pick(&pool_of(vec![limited(1)]), true),
            Pick::Use(_, Some(_))
        ));
        let pool = pool_of(vec![limited(2)]);
        assert!(matches!(pick(&pool, true), Pick::Connect(_)));
        // The rest of the burst waits for that dial rather than queueing on the first.
        assert!(matches!(pick(&pool, true), Pick::Wait(Some(_))));
        // Long Notify reports fill both connections: dial past MAX_CONNS.
        assert!(matches!(
            pick(&pool_of(vec![limited(2), limited(2)]), true),
            Pick::Connect(_)
        ));
        // No room for another socket: wait for a slot.
        let all = pool_of((0..MAX_LIVE).map(|_| limited(2)).collect());
        assert!(matches!(pick(&all, true), Pick::Wait(None)));
        let full = pool_of(vec![limited(2)]);
        draining(&full, MAX_LIVE - 1);
        assert!(matches!(pick(&full, true), Pick::Wait(None)));
        // A freed slot is used.
        let Pick::Use(conn, _) = pick(&pool_of(vec![limited(2), limited(1)]), true) else {
            panic!("expected the connection with a free slot");
        };
        assert_eq!(conn.in_flight.get(), 1);

        // A raised stream limit is reported only when it frees a slot.
        let conn = limited(1);
        let mut last = Some(1);
        assert!(conn.limit_raised(&mut last));
        assert_eq!(last, Some(2));
        assert!(!conn.limit_raised(&mut last));
        conn.in_flight.set(2);
        assert!(!conn.limit_raised(&mut Some(1)));
    }

    #[test]
    fn after_a_failed_dial_a_request_waits_for_a_slot_without_redialing() {
        assert!(matches!(
            pick(&pool_of(vec![limited(2)]), false),
            Pick::Wait(None)
        ));
        assert!(matches!(
            pick(&pool_of(vec![limited(1)]), false),
            Pick::Use(_, None)
        ));
        assert!(matches!(pick(&pool_of(vec![]), false), Pick::Fail));
    }

    #[test]
    fn waiters_reuse_vacated_slots_and_wake_in_order() {
        let mut waiters = Waiters::default();
        let noop = Waker::noop();
        let a = waiters.insert(noop);
        let b = waiters.insert(noop);
        // A waiter that gave up frees its slot for the next one.
        assert!(!waiters.remove(a));
        let c = waiters.insert(noop);
        assert_eq!(c, a);
        assert_eq!(waiters.slots.len(), 2);

        assert!(waiters.wake_one().is_some());
        assert!(!waiters.slots[b].queued && waiters.slots[c].queued);
        assert!(waiters.remove(b));
        assert_eq!(waiters.wake_all().len(), 1);
        assert!(waiters.wake_one().is_none());
    }

    #[test]
    fn wait_registers_once_and_passes_on_an_unused_wakeup() {
        let pool = pool_of(vec![]);
        let mut cx = Context::from_waker(Waker::noop());
        let mut first = Box::pin(wait(&pool, None));
        let mut second = Box::pin(wait(&pool, None));
        assert!(first.as_mut().poll(&mut cx).is_pending());
        assert!(first.as_mut().poll(&mut cx).is_pending());
        assert!(second.as_mut().poll(&mut cx).is_pending());
        assert_eq!(pool.waiters.borrow().slots.len(), 2);

        // The first waiter is woken for a freed slot but gives up, so the second gets it.
        pool.wake_one();
        drop(first);
        assert!(matches!(second.as_mut().poll(&mut cx), Poll::Ready(Ok(()))));
        drop(second);
        assert_eq!(pool.waiters.borrow().free.len(), 2);

        let dial = Rc::new(Connecting::default());
        *dial.result.borrow_mut() = Some(Err(ModuleError::Timeout));
        let failed = core::pin::pin!(wait(&pool, Some(dial)));
        assert!(matches!(
            failed.poll(&mut cx),
            Poll::Ready(Err(ModuleError::Timeout))
        ));

        // A dialed connection that already closed or retired is unprocessed.
        let dial = Rc::new(Connecting::default());
        *dial.result.borrow_mut() = Some(Ok(Rc::new(ready(0))));
        let closed = core::pin::pin!(wait(&pool, Some(dial)));
        assert!(matches!(
            closed.poll(&mut cx),
            Poll::Ready(Err(ModuleError::Unprocessed(_)))
        ));
    }

    #[test]
    fn retiring_the_last_connection_keeps_the_pools_queue() {
        let pool = pool_for(key());
        let conn = Rc::new(ready(0));
        pool.entries
            .borrow_mut()
            .push(Slot::Ready(Rc::clone(&conn)));
        let mut cx = Context::from_waker(Waker::noop());
        let mut waiting = Box::pin(wait(&pool, None));
        assert!(waiting.as_mut().poll(&mut cx).is_pending());

        retire(&pool, &conn);
        assert!(Rc::ptr_eq(&pool_for(key()), &pool));
        assert!(matches!(
            waiting.as_mut().poll(&mut cx),
            Poll::Ready(Ok(()))
        ));
        drop(POOL.take());
    }

    #[test]
    fn graceful_goaway_is_detected_and_unprocessed() {
        let (mut sender, mut conn, mut srv) = h2_pair(2);
        let mut cx = Context::from_waker(Waker::noop());
        assert!(new_stream_error(&mut sender, &mut cx).is_none());

        srv.graceful_shutdown();
        for _ in 0..100 {
            let _ = srv.poll_accept(&mut cx);
            let _ = Pin::new(&mut conn).poll(&mut cx);
            if let Some(e) = new_stream_error(&mut sender, &mut cx) {
                assert!(matches!(
                    client::h2_error("test", e),
                    ModuleError::Unprocessed(_)
                ));
                return;
            }
        }
        panic!("GOAWAY was not seen");
    }

    #[test]
    fn reclaimed_or_probed_connection_takes_no_streams() {
        let mut conn = ready(0);
        assert!(conn.has_slot());
        // A handle whose socket is closed.
        conn.socket = Some(SocketHandle::default());
        assert!(!conn.has_slot());
        assert!(matches!(
            pick(&pool_of(vec![conn]), false),
            Pick::Wait(None)
        ));

        // While a probe PING is outstanding, another EPP connection is dialed instead.
        let conn = ready(0);
        conn.probing.set(true);
        let pool = pool_of(vec![conn]);
        assert!(matches!(pick(&pool, true), Pick::Connect(_)));
        let Slot::Ready(conn) = &pool.entries.borrow()[0] else {
            panic!("expected the probed connection");
        };
        conn.probing.set(false);
        assert!(conn.has_slot());
    }

    #[test]
    fn parse_endpoint_addr_rejects_hostnames_and_missing_ports() {
        assert!(parse_endpoint_addr("my-svc.ns.svc.cluster.local:9002").is_err());
        assert!(parse_endpoint_addr("10.96.0.42").is_err());
    }
}

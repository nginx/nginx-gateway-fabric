//! Timeout wrapper using nginx timers.
//!
//! `with_timeout` races a future against a non-cancelable timer, which is backed
//! by the nginx event timer tree, so an exiting worker waits for the request.
//! `with_cancelable_timeout` bounds background work such as pooled dials.

use core::future::Future;
use core::ptr;
use core::task::{Context, Poll, Waker};
use core::time::Duration;

use nginx_sys::{ngx_add_timer, ngx_del_timer, ngx_event_t, ngx_msec_int_t, ngx_msec_t};

use crate::error::ModuleError;

/// Race `fut` against an nginx timer of the given duration.
///
/// Returns the future's output on success, or `ModuleError::Timeout` if the
/// timer fires first.
pub(crate) async fn with_timeout<F>(duration: Duration, fut: F) -> Result<F::Output, ModuleError>
where
    F: Future,
{
    race(duration, false, fut).await
}

/// Like [`with_timeout`], but an exiting worker doesn't wait for the timer.
/// For background work that no request is waiting on.
pub(crate) async fn with_cancelable_timeout<F>(
    duration: Duration,
    fut: F,
) -> Result<F::Output, ModuleError>
where
    F: Future,
{
    race(duration, true, fut).await
}

async fn race<F>(duration: Duration, cancelable: bool, fut: F) -> Result<F::Output, ModuleError>
where
    F: Future,
{
    if duration.is_zero() {
        return Err(ModuleError::Timeout);
    }

    let mut deadline = Deadline::new(duration, cancelable);
    let mut fut = core::pin::pin!(fut);

    core::future::poll_fn(|cx| {
        // Check the timer first — if it fired, we're done.
        if deadline.poll(cx).is_ready() {
            return Poll::Ready(Err(ModuleError::Timeout));
        }

        // Poll the real work.
        if let Poll::Ready(val) = fut.as_mut().poll(cx) {
            return Poll::Ready(Ok(val));
        }

        Poll::Pending
    })
    .await
}

/// A timer that, unless `cancelable`, keeps an exiting worker running until it
/// fires, so requests aren't dropped mid-call after a reload.
#[repr(C)]
struct Deadline {
    event: ngx_event_t,
    waker: Option<Waker>,
}

impl Deadline {
    fn new(duration: Duration, cancelable: bool) -> Box<Self> {
        // Read as a connection by nginx's debug logging of timer events.
        static IDENT: [usize; 4] = [0, 0, 0, 0x4153594e];

        let mut this = Box::new(Self {
            event: unsafe { core::mem::zeroed() },
            waker: None,
        });
        this.event.data = ptr::addr_of!(IDENT).cast_mut().cast();
        this.event.handler = Some(Self::fire);
        this.event.log = ngx::log::ngx_cycle_log().as_ptr();
        this.event.set_cancelable(cancelable.into());
        let msec = duration.as_millis().min(ngx_msec_int_t::MAX as u128) as ngx_msec_t;
        unsafe { ngx_add_timer(&mut this.event, msec) };
        this
    }

    fn poll(&mut self, cx: &mut Context<'_>) -> Poll<()> {
        if self.event.timedout() != 0 {
            return Poll::Ready(());
        }
        match &mut self.waker {
            Some(waker) => waker.clone_from(cx.waker()),
            none => *none = Some(cx.waker().clone()),
        }
        Poll::Pending
    }

    unsafe extern "C" fn fire(ev: *mut ngx_event_t) {
        let this = unsafe { &mut *ev.cast::<Self>() };
        if let Some(waker) = this.waker.take() {
            waker.wake();
        }
    }
}

impl Drop for Deadline {
    fn drop(&mut self) {
        if self.event.timer_set() != 0 {
            unsafe { ngx_del_timer(&mut self.event) };
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn zero_duration_is_immediate_timeout() {
        let fut = async { 42u32 };
        let mut timeout_fut = core::pin::pin!(with_timeout(Duration::ZERO, fut));
        let waker = core::task::Waker::noop();
        let mut cx = core::task::Context::from_waker(waker);
        match timeout_fut.as_mut().poll(&mut cx) {
            Poll::Ready(Err(ModuleError::Timeout)) => {}
            other => panic!("expected Ready(Err(Timeout)), got {other:?}"),
        }
    }
}

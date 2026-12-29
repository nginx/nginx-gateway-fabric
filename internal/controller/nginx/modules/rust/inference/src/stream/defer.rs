//! Deferred wakeups for tasks that share a pooled h2 connection.
//!
//! The ngx executor runs a woken task inline unless it is already running, and
//! h2 wakes tasks while holding its connection lock. A task woken that way that
//! touches the same connection would deadlock. Every task that polls pooled h2
//! state therefore runs under [`deferred`], which hands h2 wakers that only
//! queue the wakeup; a posted nginx event performs it once the stack unwinds.

use core::cell::RefCell;
use core::future::Future;
use core::pin::Pin;
use core::ptr;
use core::task::{Context, Poll, Waker};
use std::sync::Arc;
use std::task::Wake;

use nginx_sys::{ngx_event_t, ngx_post_event, ngx_posted_events};

thread_local! {
    static QUEUE: RefCell<Vec<Waker>> = const { RefCell::new(Vec::new()) };
}

// Worker-thread only, like the ngx executor's own event.
static mut EVENT: ngx_event_t = unsafe { core::mem::zeroed() };

struct DeferredWake(Waker);

impl Wake for DeferredWake {
    fn wake(self: Arc<Self>) {
        defer(self.0.clone());
    }

    fn wake_by_ref(self: &Arc<Self>) {
        defer(self.0.clone());
    }
}

fn defer(waker: Waker) {
    QUEUE.with_borrow_mut(|q| q.push(waker));
    let ev = &raw mut EVENT;
    unsafe {
        if (*ev).posted() == 0 {
            (*ev).handler = Some(run_deferred);
            (*ev).log = ngx::log::ngx_cycle_log().as_ptr();
            ngx_post_event(ev, ptr::addr_of_mut!(ngx_posted_events));
        }
    }
}

extern "C" fn run_deferred(_ev: *mut ngx_event_t) {
    // Wakes may defer again; those go to a fresh queue and a re-posted event.
    for waker in QUEUE.with_borrow_mut(core::mem::take) {
        waker.wake();
    }
}

/// Wrap `fut` so every waker it registers defers through a posted event.
pub(crate) fn deferred<F: Future>(fut: F) -> Deferred<F> {
    Deferred {
        fut: Box::pin(fut),
        waker: None,
    }
}

pub(crate) struct Deferred<F> {
    fut: Pin<Box<F>>,
    /// The task's waker and its deferring wrapper, rebuilt if the task changes.
    waker: Option<(Waker, Waker)>,
}

impl<F: Future> Future for Deferred<F> {
    type Output = F::Output;

    fn poll(mut self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<F::Output> {
        let this = &mut *self;
        let waker = match &this.waker {
            Some((task, waker)) if task.will_wake(cx.waker()) => waker,
            _ => {
                let task = cx.waker().clone();
                let waker = Waker::from(Arc::new(DeferredWake(task.clone())));
                &this.waker.insert((task, waker)).1
            }
        };
        this.fut.as_mut().poll(&mut Context::from_waker(waker))
    }
}

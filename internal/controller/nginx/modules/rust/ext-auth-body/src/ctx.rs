//! Per-request state for the ext-auth-body module.

use std::ffi::c_void;
use std::ptr::{self, NonNull};

use ngx::ffi::{ngx_http_request_t, ngx_pool_cleanup_add};
use ngx::http::HttpModule;

use crate::Module;

#[derive(Default)]
pub struct RequestState {
    /// Set once the auth subrequest has finished (or could not be started).
    pub done: bool,
    /// Auth subrequest response status; 0 if no response was received.
    pub status: u16,
    /// Auth subrequest, kept to copy `WWW-Authenticate` on 401.
    pub subrequest: Option<NonNull<ngx_http_request_t>>,
    /// Auth server response headers (name, value), read by `$ext_auth_body_header_*`.
    pub auth_headers: Vec<(Vec<u8>, Vec<u8>)>,
}

unsafe extern "C" fn request_state_cleanup(data: *mut c_void) {
    if !data.is_null() {
        drop(unsafe { Box::from_raw(data as *mut RequestState) });
    }
}

/// # Safety
/// `r` must be a valid request pointer.
pub(crate) unsafe fn get_request_state(r: *mut ngx_http_request_t) -> *mut RequestState {
    unsafe { *(*r).ctx.add(Module::module().ctx_index) as *mut RequestState }
}

/// Returns null only on allocation failure.
///
/// Freed by a pool cleanup, which runs after the access log (reads the header variables) and
/// after subrequests. `ngx_http_cleanup_add` runs before logging, so it is unsuitable.
///
/// # Safety
/// `r` must be a valid request pointer.
pub(crate) unsafe fn get_or_create_request_state(r: *mut ngx_http_request_t) -> *mut RequestState {
    unsafe {
        let existing = get_request_state(r);
        if !existing.is_null() {
            return existing;
        }

        let raw = Box::into_raw(Box::new(RequestState::default()));
        let cln = ngx_pool_cleanup_add((*r).pool, 0);
        if cln.is_null() {
            drop(Box::from_raw(raw));
            return ptr::null_mut();
        }
        (*cln).handler = Some(request_state_cleanup);
        (*cln).data = raw as *mut c_void;

        *(*r).ctx.add(Module::module().ctx_index) = raw as *mut c_void;
        raw
    }
}

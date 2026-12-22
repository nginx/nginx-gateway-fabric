//! ACCESS-phase handler: reads the client body, sends it to the auth server in a WAITED subrequest,
//! and allows/denies on the response.
//!
//! Modeled on `ngx_http_auth_request_module` (waited subrequest wakes the parent) and
//! `ngx_http_mirror_module` with `mirror_request_body on` (read body first, share `request_body`,
//! set `preserve_body`). Unlike `auth_request`, the subrequest keeps the body and client method.
//!
//! Re-entry: no state -> read body; not done -> NGX_AGAIN; done -> apply verdict.
//! Body read errors (NGX_ERROR, or a status such as 413) are returned unchanged.

use std::ffi::c_void;
use std::ptr::{self, NonNull};

use ngx::core::Status;
use ngx::ffi::{
    NGX_HTTP_INTERNAL_SERVER_ERROR, NGX_HTTP_SPECIAL_RESPONSE, NGX_HTTP_SUBREQUEST_WAITED,
    NGX_LOG_ERR, ngx_http_core_run_phases, ngx_http_post_subrequest_t,
    ngx_http_read_client_request_body, ngx_http_request_t, ngx_http_subrequest, ngx_int_t,
    ngx_list_push, ngx_palloc, ngx_str_t, ngx_table_elt_t,
};
use ngx::http::{HttpModuleLocationConf, Request};
use ngx::ngx_log_error;

use crate::Module;
use crate::ctx::{RequestState, get_or_create_request_state, get_request_state};
use crate::variable::add_auth_header;
use crate::verdict::{Verdict, verdict_for_status};

unsafe extern "C" {
    fn ngx_ext_auth_body_set_preserve_body(r: *mut ngx_http_request_t);
    fn ngx_ext_auth_body_set_header_only(sr: *mut ngx_http_request_t);
}

/// # Safety
/// Called by nginx with a valid request pointer.
pub(crate) unsafe extern "C" fn ext_auth_body_access_handler(
    r: *mut ngx_http_request_t,
) -> ngx_int_t {
    unsafe {
        if r.is_null() || r != (*r).main {
            return Status::NGX_DECLINED.into();
        }

        let request = Request::from_ngx_http_request(r);
        let Some(conf) = Module::location_conf(request) else {
            return Status::NGX_DECLINED.into();
        };
        if conf.auth_uri.is_none() {
            return Status::NGX_DECLINED.into();
        }

        let existing = get_request_state(r);
        if !existing.is_null() {
            let state = &*existing;
            if !state.done {
                return Status::NGX_AGAIN.into();
            }
            return apply_verdict(r, state);
        }

        let state = get_or_create_request_state(r);
        if state.is_null() {
            return NGX_HTTP_INTERNAL_SERVER_ERROR as ngx_int_t;
        }

        // As in the mirror module: body_read_handler runs inline or later from a read event.
        // Errors are returned as-is; the handler then never runs.
        let rc = ngx_http_read_client_request_body(r, Some(body_read_handler));
        if body_read_failed(rc) {
            return rc;
        }

        // Balance the `r->main->count++` done by ngx_http_read_client_request_body.
        ngx::ffi::ngx_http_finalize_request(r, Status::NGX_DONE.into());
        Status::NGX_DONE.into()
    }
}

/// A failed read returns NGX_ERROR (from a body filter) or an HTTP status, and never calls the handler.
fn body_read_failed(rc: ngx_int_t) -> bool {
    rc == Status::NGX_ERROR.into() || rc >= NGX_HTTP_SPECIAL_RESPONSE as ngx_int_t
}

unsafe extern "C" fn body_read_handler(r: *mut ngx_http_request_t) {
    unsafe {
        let state = get_request_state(r);
        if state.is_null() {
            // Not reachable: the state is created before the body read starts.
            ngx::ffi::ngx_http_finalize_request(r, NGX_HTTP_INTERNAL_SERVER_ERROR as ngx_int_t);
            return;
        }

        // The body reader leaves the empty write handler; the subrequest wakes the parent through it.
        (*r).write_event_handler = Some(ngx_http_core_run_phases);

        if let Err(msg) = start_subrequest(r, state) {
            ngx_log_error!(
                NGX_LOG_ERR,
                (*(*r).connection).log,
                "ext_auth_body: {}",
                msg
            );
            // Status 0 -> 500; re-run phases so the phase checker finalizes once.
            (*state).status = 0;
            (*state).done = true;
            ngx_http_core_run_phases(r);
        }
    }
}

unsafe fn start_subrequest(
    r: *mut ngx_http_request_t,
    state: *mut RequestState,
) -> Result<(), &'static str> {
    unsafe {
        let pool = (*r).pool;

        let ps = ngx_palloc(pool, size_of::<ngx_http_post_subrequest_t>())
            as *mut ngx_http_post_subrequest_t;
        if ps.is_null() {
            return Err("post_subrequest allocation failed");
        }
        // SAFETY: state is freed by a main-request pool cleanup, so it outlives the subrequest.
        (*ps).handler = Some(auth_subrequest_done);
        (*ps).data = state as *mut c_void;

        // The location has not changed since the access handler ran.
        let auth_uri = Module::location_conf(Request::from_ngx_http_request(r))
            .and_then(|c| c.auth_uri.as_deref())
            .ok_or("no ext_auth_body_request uri")?;
        let mut uri =
            ngx_str_t::from_bytes(pool, auth_uri.as_bytes()).ok_or("auth uri allocation failed")?;

        let mut sr: *mut ngx_http_request_t = ptr::null_mut();
        let rc = ngx_http_subrequest(
            r,
            &mut uri,
            ptr::null_mut(),
            &mut sr,
            ps,
            NGX_HTTP_SUBREQUEST_WAITED as usize,
        );
        if rc != Status::NGX_OK.into() || sr.is_null() {
            return Err("ngx_http_subrequest failed");
        }

        // Keep the temp file open for the backend after the subrequest finishes (as mirror does).
        ngx_ext_auth_body_set_preserve_body(r);

        // sr shares the parent's request_body and gets a headers_in copy taken after the body read, so
        // content_length_n is the de-chunked length. The copy feeds `proxy_set_header ... $http_<name>`;
        // `proxy_pass_request_headers off` keeps other client headers from the auth server.
        ngx_ext_auth_body_set_header_only(sr);
        (*sr).method = (*r).method;
        (*sr).method_name = (*r).method_name;

        (*state).subrequest = NonNull::new(sr);
        Ok(())
    }
}

/// `post_subrequest` handler; can run more than once. Records status and response headers.
unsafe extern "C" fn auth_subrequest_done(
    sr: *mut ngx_http_request_t,
    data: *mut c_void,
    rc: ngx_int_t,
) -> ngx_int_t {
    unsafe {
        let state = data as *mut RequestState;
        if state.is_null() {
            return rc;
        }
        let state = &mut *state;

        let already_done = state.done;
        state.done = true;
        state.status = u16::try_from((*sr).headers_out.status).unwrap_or(0);

        // Fill once: the variable getter hands nginx raw pointers into `auth_headers`, which a re-fill
        // would invalidate.
        if already_done {
            return rc;
        }

        let upstream = (*sr).upstream;
        if !upstream.is_null() {
            for elt in list_elts(&(*upstream).headers_in.headers) {
                // hash == 0 marks a header nginx removed.
                if (*elt).hash == 0 {
                    continue;
                }
                add_auth_header(
                    &mut state.auth_headers,
                    (*elt).key.as_bytes(),
                    (*elt).value.as_bytes(),
                );
            }
        }
        rc
    }
}

unsafe fn apply_verdict(r: *mut ngx_http_request_t, state: &RequestState) -> ngx_int_t {
    match verdict_for_status(state.status) {
        Verdict::Allow => Status::NGX_OK.into(),
        Verdict::Deny(401) => unsafe {
            if copy_www_authenticate(r, state).is_err() {
                return Status::NGX_ERROR.into();
            }
            401
        },
        Verdict::Deny(403) => 403,
        Verdict::Deny(status) => {
            unsafe {
                let log = (*(*r).connection).log;
                if state.status == 0 {
                    ngx_log_error!(
                        NGX_LOG_ERR,
                        log,
                        "ext_auth_body: no response from auth server"
                    );
                } else {
                    ngx_log_error!(
                        NGX_LOG_ERR,
                        log,
                        "ext_auth_body: auth request unexpected status: {}",
                        state.status
                    );
                }
            }
            status as ngx_int_t
        }
    }
}

/// Copy `WWW-Authenticate` to the client response, as `ngx_http_auth_request_module` does.
unsafe fn copy_www_authenticate(
    r: *mut ngx_http_request_t,
    state: &RequestState,
) -> Result<(), ()> {
    unsafe {
        let Some(sr) = state.subrequest else {
            return Ok(());
        };
        let sr = sr.as_ptr();

        let mut h = (*sr).headers_out.www_authenticate;
        if h.is_null() && !(*sr).upstream.is_null() {
            h = (*(*sr).upstream).headers_in.www_authenticate;
        }

        let mut ph: *mut *mut ngx_table_elt_t = &mut (*r).headers_out.www_authenticate;
        while !h.is_null() {
            let ho = ngx_list_push(&mut (*r).headers_out.headers) as *mut ngx_table_elt_t;
            if ho.is_null() {
                return Err(());
            }
            // SAFETY: strings live in the request pool, so a shallow copy is fine.
            *ho = *h;
            (*ho).next = ptr::null_mut();
            *ph = ho;
            ph = &mut (*ho).next;
            h = (*h).next;
        }
        Ok(())
    }
}

/// # Safety
/// `list` must be an initialized list of `ngx_table_elt_t` that is not modified
/// while the iterator is in use.
unsafe fn list_elts(list: &ngx::ffi::ngx_list_t) -> impl Iterator<Item = *const ngx_table_elt_t> {
    let mut part: *const ngx::ffi::ngx_list_part_t = &list.part;
    let mut i = 0usize;
    std::iter::from_fn(move || unsafe {
        while !part.is_null() {
            if i < (*part).nelts {
                let elt = ((*part).elts as *const ngx_table_elt_t).add(i);
                i += 1;
                return Some(elt);
            }
            part = (*part).next;
            i = 0;
        }
        None
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn body_read_failed_detects_errors() {
        let cases: [(ngx_int_t, bool); 9] = [
            (Status::NGX_OK.into(), false),
            (Status::NGX_AGAIN.into(), false),
            (Status::NGX_DONE.into(), false),
            (Status::NGX_DECLINED.into(), false),
            (Status::NGX_ERROR.into(), true),
            (NGX_HTTP_SPECIAL_RESPONSE as ngx_int_t, true),
            (400, true),
            (413, true),
            (NGX_HTTP_INTERNAL_SERVER_ERROR as ngx_int_t, true),
        ];
        for (rc, want) in cases {
            assert_eq!(body_read_failed(rc), want, "rc {rc}");
        }
    }
}

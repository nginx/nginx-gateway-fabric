//! Request handling: local answers, tools/list fan-out over subrequests, and tools/call redirects.

use std::ffi::c_void;
use std::mem::{size_of, take, zeroed};
use std::{ptr, slice};

use ngx::core::Status;
use ngx::ffi::{
    NGX_AGAIN, NGX_ERROR, NGX_HTTP_INTERNAL_SERVER_ERROR, NGX_HTTP_POST,
    NGX_HTTP_REQUEST_ENTITY_TOO_LARGE, NGX_HTTP_SPECIAL_RESPONSE, NGX_HTTP_SUBREQUEST_BACKGROUND,
    NGX_LOG_ERR, NGX_LOG_WARN, NGX_OK, ngx_add_timer, ngx_alloc_chain_link, ngx_buf_t, ngx_chain_t,
    ngx_create_temp_buf, ngx_del_timer, ngx_event_t, ngx_http_complex_value,
    ngx_http_finalize_request, ngx_http_internal_redirect, ngx_http_output_body_filter_pt,
    ngx_http_output_filter, ngx_http_post_subrequest_t, ngx_http_read_client_request_body,
    ngx_http_request_body_t, ngx_http_request_empty_handler, ngx_http_request_t,
    ngx_http_send_header, ngx_http_subrequest, ngx_int_t, ngx_list_init, ngx_list_part_t,
    ngx_list_push, ngx_list_t, ngx_pcalloc, ngx_pool_t, ngx_post_event, ngx_posted_events,
    ngx_str_t, ngx_table_elt_t, ngx_uint_t, off_t,
};
use ngx::http::{HttpModule, HttpModuleLocationConf};
use ngx::{ngx_log_error, ngx_string};
use serde_json::value::RawValue;

use crate::config::LocationConf;
use crate::protocol::{self, Action, Outcome, Response};
use crate::{HeaderFilter, Module};

pub(crate) static mut NEXT_HEADER_FILTER: HeaderFilter = None;
pub(crate) static mut NEXT_BODY_FILTER: ngx_http_output_body_filter_pt = None;

/// Per-request tools/list fan-out state, stored in the main request's module ctx.
struct Fanout {
    request: *mut ngx_http_request_t,
    id: Box<RawValue>,
    members: Vec<Capture>,
    pending: usize,
    max_size: usize,
    finished: bool,
    deadline: ngx_event_t,
}

/// One member's tools/list subrequest, stored in the subrequest's module ctx.
struct Capture {
    fanout: *mut Fanout,
    active: bool,
    done: bool,
    status: ngx_uint_t,
    body: Vec<u8>,
    error: Option<String>,
}

impl Drop for Fanout {
    fn drop(&mut self) {
        if self.deadline.timer_set() != 0 {
            unsafe { ngx_del_timer(&mut self.deadline) };
        }
    }
}

impl Capture {
    fn outcome(&mut self) -> Outcome {
        if !self.active {
            Outcome::Exhausted
        } else if let Some(error) = self.error.take() {
            Outcome::Failed(error)
        } else if !self.done {
            Outcome::Failed("no response before the list timeout".into())
        } else if self.status != 200 {
            Outcome::Failed(format!("HTTP status {}", self.status))
        } else {
            Outcome::Fetched(take(&mut self.body))
        }
    }
}

pub(crate) unsafe extern "C" fn content_handler(r: *mut ngx_http_request_t) -> ngx_int_t {
    unsafe {
        let rc = ngx_http_read_client_request_body(r, Some(body_handler));
        if rc >= NGX_HTTP_SPECIAL_RESPONSE as ngx_int_t {
            return rc;
        }
        Status::NGX_DONE.into()
    }
}

unsafe extern "C" fn body_handler(r: *mut ngx_http_request_t) {
    unsafe {
        if let Some(rc) = serve(r) {
            ngx_http_finalize_request(r, rc);
        }
    }
}

/// Serves the request; returns the code to finalize with, or `None` while a fan-out is running.
unsafe fn serve(r: *mut ngx_http_request_t) -> Option<ngx_int_t> {
    unsafe {
        let Some(conf) = Module::location_conf(&*r) else {
            return Some(NGX_HTTP_INTERNAL_SERVER_ERROR as ngx_int_t);
        };
        let Some(body) = request_body(r) else {
            ngx_log_error!(
                NGX_LOG_ERR,
                (*(*r).connection).log,
                "mcp_aggregator: request body exceeds client_body_buffer_size"
            );
            return Some(NGX_HTTP_REQUEST_ENTITY_TOO_LARGE as ngx_int_t);
        };
        let action = protocol::dispatch(
            &body,
            header(r, "Mcp-Method"),
            header(r, "Mcp-Name"),
            &conf.settings(),
        );
        match action {
            Action::Respond(resp) => Some(send(r, &resp)),
            Action::List { id, bodies } => fan_out(r, conf, id, bodies),
            Action::Call { member, body, name } => Some(redirect(r, conf, member, &body, &name)),
        }
    }
}

unsafe fn redirect(
    r: *mut ngx_http_request_t,
    conf: &LocationConf,
    member: usize,
    body: &[u8],
    name: &str,
) -> ngx_int_t {
    unsafe {
        let pool = (*r).pool;
        let (Some(()), Some(bufs), Some(mut uri)) = (
            set_headers(r, conf, Some(("Mcp-Name", name))),
            chain(pool, body),
            ngx_str_t::from_bytes(pool, conf.members[member].call_uri.as_bytes()),
        ) else {
            return NGX_HTTP_INTERNAL_SERVER_ERROR as ngx_int_t;
        };
        (*(*r).request_body).bufs = bufs;
        (*r).headers_in.content_length_n = body.len() as off_t;
        (*r).headers_in.set_chunked(0);
        ngx_http_internal_redirect(r, &mut uri, ptr::null_mut())
    }
}

unsafe fn fan_out(
    r: *mut ngx_http_request_t,
    conf: &LocationConf,
    id: Box<RawValue>,
    bodies: Vec<Option<Vec<u8>>>,
) -> Option<ngx_int_t> {
    unsafe {
        if set_headers(r, conf, None).is_none() {
            return Some(NGX_HTTP_INTERNAL_SERVER_ERROR as ngx_int_t);
        }
        let members = bodies
            .iter()
            .map(|body| Capture {
                fanout: ptr::null_mut(),
                active: body.is_some(),
                done: false,
                status: 0,
                body: Vec::new(),
                error: None,
            })
            .collect();
        let fanout = ngx::core::Pool::from_ngx_pool((*r).pool).allocate(Fanout {
            request: r,
            id,
            members,
            pending: 0,
            max_size: conf.list_max_size(),
            finished: false,
            deadline: zeroed(),
        });
        if fanout.is_null() {
            return Some(NGX_HTTP_INTERNAL_SERVER_ERROR as ngx_int_t);
        }
        set_ctx(r, fanout.cast());
        (*r).write_event_handler = Some(fanout_write_handler);

        let f = &mut *fanout;
        f.deadline.handler = Some(deadline_handler);
        f.deadline.data = r.cast();
        f.deadline.log = (*(*r).connection).log;
        ngx_add_timer(&mut f.deadline, conf.list_timeout());

        for (i, body) in bodies.into_iter().enumerate() {
            let Some(body) = body else { continue };
            let capture = &mut f.members[i];
            capture.fanout = fanout;
            if subrequest(r, &conf.members[i].list_uri, &body, capture).is_some() {
                f.pending += 1;
            } else {
                capture.error = Some("could not create the subrequest".into());
            }
        }
        // Runs the posted subrequests, or finishes now if none were started.
        wake(r);
        None
    }
}

unsafe fn subrequest(
    r: *mut ngx_http_request_t,
    uri: &str,
    body: &[u8],
    capture: *mut Capture,
) -> Option<()> {
    unsafe {
        let pool = (*r).pool;
        let mut uri = ngx_str_t::from_bytes(pool, uri.as_bytes())?;
        let bufs = chain(pool, body)?;
        let rb: *mut ngx_http_request_body_t = alloc(pool)?;
        let ps: *mut ngx_http_post_subrequest_t = alloc(pool)?;
        (*rb).bufs = bufs;
        (*ps).handler = Some(subrequest_done);
        (*ps).data = capture.cast();

        let mut sr = ptr::null_mut();
        let flags = NGX_HTTP_SUBREQUEST_BACKGROUND as ngx_uint_t;
        if ngx_http_subrequest(r, &mut uri, ptr::null_mut(), &mut sr, ps, flags)
            != NGX_OK as ngx_int_t
        {
            return None;
        }
        set_ctx(sr, capture.cast());
        (*sr).method = NGX_HTTP_POST as ngx_uint_t;
        (*sr).method_name = ngx_string!("POST");
        (*sr).request_body = rb;
        (*sr).headers_in.content_length_n = body.len() as off_t;
        (*sr).headers_in.set_chunked(0);
        Some(())
    }
}

/// Records a finished member subrequest; it may be called more than once per subrequest.
unsafe extern "C" fn subrequest_done(
    _sr: *mut ngx_http_request_t,
    data: *mut c_void,
    rc: ngx_int_t,
) -> ngx_int_t {
    unsafe {
        if rc == NGX_AGAIN as ngx_int_t {
            return rc;
        }
        let capture = &mut *(data as *mut Capture);
        if !capture.done {
            capture.done = true;
            if rc != NGX_OK as ngx_int_t && capture.error.is_none() {
                capture.error = Some(format!("subrequest finished with {rc}"));
            }
            let f = &mut *capture.fanout;
            f.pending -= 1;
            if f.pending == 0 && !f.finished {
                wake(f.request);
            }
        }
        // A member error must not terminate the client request.
        if rc == NGX_ERROR as ngx_int_t || rc >= NGX_HTTP_SPECIAL_RESPONSE as ngx_int_t {
            NGX_OK as ngx_int_t
        } else {
            rc
        }
    }
}

unsafe extern "C" fn deadline_handler(ev: *mut ngx_event_t) {
    unsafe { wake((*ev).data.cast()) }
}

/// Merges the member pages once every member answered or the deadline passed.
unsafe extern "C" fn fanout_write_handler(r: *mut ngx_http_request_t) {
    unsafe {
        let f = ctx(r) as *mut Fanout;
        if f.is_null() {
            return;
        }
        let f = &mut *f;
        if f.finished || (f.pending > 0 && f.deadline.timedout() == 0) {
            return;
        }
        f.finished = true;
        if f.deadline.timer_set() != 0 {
            ngx_del_timer(&mut f.deadline);
        }
        (*r).write_event_handler = Some(ngx_http_request_empty_handler);

        let Some(conf) = Module::location_conf(&*r) else {
            ngx_http_finalize_request(r, NGX_HTTP_INTERNAL_SERVER_ERROR as ngx_int_t);
            return;
        };
        let outcomes = f.members.iter_mut().map(Capture::outcome).collect();
        let (resp, failures) = protocol::merge_lists(&f.id, outcomes, &conf.settings());
        for (i, reason) in failures {
            ngx_log_error!(
                NGX_LOG_WARN,
                (*(*r).connection).log,
                "mcp_aggregator: dropped MCP server \"{}\" from tools/list: {}",
                conf.members[i].prefix,
                reason
            );
        }
        ngx_http_finalize_request(r, send(r, &resp));
    }
}

pub(crate) unsafe extern "C" fn header_filter(r: *mut ngx_http_request_t) -> ngx_int_t {
    unsafe {
        match capture(r) {
            Some(capture) => {
                (*capture).status = (*r).headers_out.status;
                NGX_OK as ngx_int_t
            }
            None => NEXT_HEADER_FILTER.expect("next header filter")(r),
        }
    }
}

pub(crate) unsafe extern "C" fn body_filter(
    r: *mut ngx_http_request_t,
    mut cl: *mut ngx_chain_t,
) -> ngx_int_t {
    unsafe {
        let Some(capture) = capture(r) else {
            return NEXT_BODY_FILTER.expect("next body filter")(r, cl);
        };
        let capture = &mut *capture;
        let (max, finished) = ((*capture.fanout).max_size, (*capture.fanout).finished);
        while !cl.is_null() {
            let b = &mut *(*cl).buf;
            if !finished && capture.error.is_none() && !b.pos.is_null() && b.pos < b.last {
                let data = slice::from_raw_parts(b.pos, b.last.offset_from(b.pos) as usize);
                if capture.body.len() + data.len() > max {
                    capture.error = Some(format!("response exceeds {max} bytes"));
                    capture.body = Vec::new();
                } else {
                    capture.body.extend_from_slice(data);
                }
            }
            b.pos = b.last;
            b.file_pos = b.file_last;
            cl = (*cl).next;
        }
        NGX_OK as ngx_int_t
    }
}

/// Returns the capture of one of our subrequests.
unsafe fn capture(r: *mut ngx_http_request_t) -> Option<*mut Capture> {
    unsafe {
        if r == (*r).main {
            return None;
        }
        let capture = ctx(r) as *mut Capture;
        (!capture.is_null()).then_some(capture)
    }
}

unsafe fn ctx(r: *mut ngx_http_request_t) -> *mut c_void {
    unsafe { *(*r).ctx.add(Module::module().ctx_index) }
}

unsafe fn set_ctx(r: *mut ngx_http_request_t, value: *mut c_void) {
    unsafe { *(*r).ctx.add(Module::module().ctx_index) = value }
}

/// Posts the main request's write event so the fan-out progresses on a clean event-loop pass.
unsafe fn wake(r: *mut ngx_http_request_t) {
    unsafe {
        ngx_post_event(
            (*(*r).connection).write,
            ptr::addr_of_mut!(ngx_posted_events),
        )
    }
}

unsafe fn send(r: *mut ngx_http_request_t, resp: &Response) -> ngx_int_t {
    unsafe {
        let out = &mut (*r).headers_out;
        out.status = resp.status.into();
        out.content_length_n = resp.body.len() as off_t;
        if !resp.body.is_empty() {
            out.content_type = ngx_string!("application/json");
            out.content_type_len = out.content_type.len;
        }
        let rc = ngx_http_send_header(r);
        if rc == NGX_ERROR as ngx_int_t || rc > NGX_OK as ngx_int_t || (*r).header_only() != 0 {
            return rc;
        }
        match chain((*r).pool, &resp.body) {
            Some(cl) => ngx_http_output_filter(r, cl),
            None => NGX_ERROR as ngx_int_t,
        }
    }
}

/// Collects the in-memory request body; `None` when it was buffered to a file.
unsafe fn request_body(r: *mut ngx_http_request_t) -> Option<Vec<u8>> {
    unsafe {
        let mut body = Vec::new();
        let rb = (*r).request_body;
        let mut cl = if rb.is_null() {
            ptr::null_mut()
        } else {
            (*rb).bufs
        };
        while !cl.is_null() {
            let b = &*(*cl).buf;
            if b.in_file() != 0 {
                return None;
            }
            if !b.pos.is_null() && b.pos < b.last {
                body.extend_from_slice(slice::from_raw_parts(
                    b.pos,
                    b.last.offset_from(b.pos) as usize,
                ));
            }
            cl = (*cl).next;
        }
        Some(body)
    }
}

/// Builds a single-buffer chain holding `bytes`, marked as the last buffer.
unsafe fn chain(pool: *mut ngx_pool_t, bytes: &[u8]) -> Option<*mut ngx_chain_t> {
    unsafe {
        let b = if bytes.is_empty() {
            alloc::<ngx_buf_t>(pool)?
        } else {
            let b = ngx_create_temp_buf(pool, bytes.len());
            if b.is_null() {
                return None;
            }
            ptr::copy_nonoverlapping(bytes.as_ptr(), (*b).pos, bytes.len());
            (*b).last = (*b).pos.add(bytes.len());
            b
        };
        (*b).set_last_buf(1);
        (*b).set_last_in_chain(1);
        let cl = ngx_alloc_chain_link(pool);
        if cl.is_null() {
            return None;
        }
        (*cl).buf = b;
        (*cl).next = ptr::null_mut();
        Some(cl)
    }
}

unsafe fn alloc<T>(pool: *mut ngx_pool_t) -> Option<*mut T> {
    unsafe {
        let p = ngx_pcalloc(pool, size_of::<T>()) as *mut T;
        (!p.is_null()).then_some(p)
    }
}

unsafe fn headers(list: &ngx_list_t) -> impl Iterator<Item = &ngx_table_elt_t> {
    let mut part: *const ngx_list_part_t = &list.part;
    std::iter::from_fn(move || unsafe {
        let p = part.as_ref()?;
        part = p.next;
        Some(slice::from_raw_parts(
            p.elts as *const ngx_table_elt_t,
            p.nelts,
        ))
    })
    .flatten()
}

unsafe fn header<'a>(r: *mut ngx_http_request_t, name: &str) -> Option<&'a str> {
    unsafe {
        headers(&(*r).headers_in.headers)
            .find(|h| h.key.as_bytes().eq_ignore_ascii_case(name.as_bytes()))
            .and_then(|h| h.value.to_str().ok())
    }
}

/// Replaces the client's copies of the configured headers (and `extra`) with their values.
unsafe fn set_headers(
    r: *mut ngx_http_request_t,
    conf: &LocationConf,
    extra: Option<(&str, &str)>,
) -> Option<()> {
    unsafe {
        let mut values = Vec::with_capacity(conf.headers.len() + 1);
        for h in &conf.headers {
            let mut value = ngx_str_t::default();
            let cv = ptr::from_ref(&h.value).cast_mut();
            if ngx_http_complex_value(r, cv, &mut value) != NGX_OK as ngx_int_t {
                return None;
            }
            // The value lives in the request pool.
            let bytes: &[u8] = if value.len == 0 {
                &[]
            } else {
                slice::from_raw_parts(value.data, value.len)
            };
            values.push((h.name.as_str(), bytes));
        }
        values.extend(extra.map(|(name, value)| (name, value.as_bytes())));
        if values.is_empty() {
            return Some(());
        }

        let old = (*r).headers_in.headers;
        let list = &mut (*r).headers_in.headers;
        if ngx_list_init(list, (*r).pool, 20, size_of::<ngx_table_elt_t>()) != NGX_OK as ngx_int_t {
            return None;
        }
        let replaced = |h: &ngx_table_elt_t| {
            values
                .iter()
                .any(|(name, _)| h.key.as_bytes().eq_ignore_ascii_case(name.as_bytes()))
        };
        for h in headers(&old).filter(|h| !replaced(h)) {
            *push(list)? = *h;
        }
        for (name, value) in &values {
            let h = push(list)?;
            ngx::ffi::add_to_ngx_table(h, (*r).pool, name, value)?;
            h.next = ptr::null_mut();
        }
        Some(())
    }
}

unsafe fn push(list: &mut ngx_list_t) -> Option<&mut ngx_table_elt_t> {
    unsafe { (ngx_list_push(list) as *mut ngx_table_elt_t).as_mut() }
}

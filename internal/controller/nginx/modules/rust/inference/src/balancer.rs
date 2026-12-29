//! `inference_peer` upstream balancer.
//!
//! Placed in the InferencePool's `upstream {}` block, it connects each request
//! to the endpoint chosen by the EPP instead of a balancer-selected server, so
//! the block's `keepalive*` settings apply
//! to model-server connections. Fail-open requests use round-robin over the
//! `inference_failopen` upstream's servers; locations without `inference_epp`
//! use the block's own.
//!
//! ```nginx
//! upstream pool_svc_8000 {
//!     inference_peer;
//!     server 10.0.0.1:8000;
//!     keepalive 64;
//! }
//! ```

use core::ffi::{c_char, c_void};
use core::{mem, ptr};
use std::net::SocketAddr;

use nginx_sys::{
    NGX_LOG_ERR, NGX_LOG_WARN, ngx_command_t, ngx_conf_t, ngx_http_conf_ctx_t, ngx_http_request_t,
    ngx_http_upstream_init_round_robin, ngx_http_upstream_init_round_robin_peer,
    ngx_http_upstream_main_conf_t, ngx_http_upstream_module, ngx_http_upstream_srv_conf_t,
    ngx_int_t, ngx_peer_connection_t, ngx_str_t, ngx_uint_t,
};
use ngx::core::{NGX_CONF_ERROR, NGX_CONF_OK, Status};
use ngx::{ngx_conf_log_error, ngx_log_error};

use crate::handler::{self, PeerSelection};

/// The EPP-selected endpoint, allocated in the request pool.
#[derive(Clone, Copy)]
struct PeerData {
    sockaddr: *mut nginx_sys::sockaddr,
    socklen: nginx_sys::socklen_t,
    name: ngx_str_t,
}

/// `inference_peer;` directive handler (upstream context).
pub(crate) extern "C" fn ngx_http_inference_peer(
    cf: *mut ngx_conf_t,
    _cmd: *mut ngx_command_t,
    _conf: *mut c_void,
) -> *mut c_char {
    unsafe {
        let ctx = (*cf).ctx as *mut ngx_http_conf_ctx_t;
        let uscf = *(*ctx).srv_conf.add(ngx_http_upstream_module.ctx_index)
            as *mut ngx_http_upstream_srv_conf_t;
        if uscf.is_null() {
            return NGX_CONF_ERROR;
        }
        if (*uscf).peer.init_upstream.is_some() {
            ngx_conf_log_error!(NGX_LOG_WARN, cf, "load balancing method redefined");
        }
        (*uscf).peer.init_upstream = Some(init_upstream);
    }
    NGX_CONF_OK
}

unsafe extern "C" fn init_upstream(
    cf: *mut ngx_conf_t,
    us: *mut ngx_http_upstream_srv_conf_t,
) -> ngx_int_t {
    // Round-robin state backs the fallback path and keeps the upstream
    // compatible with modules that expect it (zone, keepalive, NGINX Plus API).
    let rc = unsafe { ngx_http_upstream_init_round_robin(cf, us) };
    if rc != Status::NGX_OK.into() {
        return rc;
    }
    unsafe { (*us).peer.init = Some(init_peer) };
    Status::NGX_OK.into()
}

unsafe extern "C" fn init_peer(
    r: *mut ngx_http_request_t,
    us: *mut ngx_http_upstream_srv_conf_t,
) -> ngx_int_t {
    let addr = match unsafe { handler::selected_peer(r) } {
        PeerSelection::None => return unsafe { ngx_http_upstream_init_round_robin_peer(r, us) },
        PeerSelection::FailOpen(name) => {
            let Some(target) = (unsafe { find_upstream(r, name.as_bytes()) }) else {
                ngx_log_error!(
                    NGX_LOG_ERR,
                    unsafe { (*(*r).connection).log },
                    "inference: inference_failopen upstream '{}' not found",
                    name
                );
                return Status::NGX_ERROR.into();
            };
            return unsafe { ngx_http_upstream_init_round_robin_peer(r, target) };
        }
        PeerSelection::Addr(addr) => addr,
        PeerSelection::Invalid(ep) => {
            ngx_log_error!(
                NGX_LOG_ERR,
                unsafe { (*(*r).connection).log },
                "inference: EPP endpoint '{}' is not an IP address and port",
                ep
            );
            return Status::NGX_ERROR.into();
        }
    };

    let pool = unsafe { ngx::core::Pool::from_ngx_pool((*r).pool) };
    let (storage, socklen) = sockaddr_from(addr);
    let text = addr.to_string();
    let sa = pool.alloc(socklen as usize) as *mut u8;
    let name = pool.alloc_unaligned(text.len()) as *mut u8;
    let data = pool.alloc_type::<PeerData>();
    if sa.is_null() || name.is_null() || data.is_null() {
        return Status::NGX_ERROR.into();
    }

    unsafe {
        ptr::copy_nonoverlapping(ptr::from_ref(&storage).cast::<u8>(), sa, socklen as usize);
        ptr::copy_nonoverlapping(text.as_ptr(), name, text.len());
        data.write(PeerData {
            sockaddr: sa.cast(),
            socklen,
            name: ngx_str_t {
                len: text.len(),
                data: name,
            },
        });

        let peer = &mut (*(*r).upstream).peer;
        peer.data = data.cast();
        peer.get = Some(get_peer);
        peer.free = Some(free_peer);
        peer.tries = 1;
        peer.set_session = Some(set_session);
        peer.save_session = Some(save_session);
    }

    Status::NGX_OK.into()
}

unsafe extern "C" fn get_peer(pc: *mut ngx_peer_connection_t, data: *mut c_void) -> ngx_int_t {
    unsafe {
        let pc = &mut *pc;
        let data = &mut *(data as *mut PeerData);
        pc.set_cached(0);
        pc.connection = ptr::null_mut();
        pc.sockaddr = data.sockaddr;
        pc.socklen = data.socklen;
        pc.name = &mut data.name;
    }
    Status::NGX_OK.into()
}

// Like a single-server round-robin peer: no further tries, except the one
// nginx re-adds after a stale keepalive connection fails.
unsafe extern "C" fn free_peer(pc: *mut ngx_peer_connection_t, _data: *mut c_void, _: ngx_uint_t) {
    unsafe { (*pc).tries = 0 };
}

// nginx calls these unconditionally with proxy_ssl_session_reuse; there is no
// per-peer session store for EPP-selected endpoints.
unsafe extern "C" fn set_session(_pc: *mut ngx_peer_connection_t, _data: *mut c_void) -> ngx_int_t {
    Status::NGX_OK.into()
}

unsafe extern "C" fn save_session(_pc: *mut ngx_peer_connection_t, _data: *mut c_void) {}

/// Look up an explicitly defined `upstream {}` block by name.
unsafe fn find_upstream(
    r: *mut ngx_http_request_t,
    name: &[u8],
) -> Option<*mut ngx_http_upstream_srv_conf_t> {
    unsafe {
        let umcf = *(*r).main_conf.add(ngx_http_upstream_module.ctx_index)
            as *const ngx_http_upstream_main_conf_t;
        let ups = &(*umcf).upstreams;
        if ups.nelts == 0 {
            return None;
        }
        let elts = core::slice::from_raw_parts(
            ups.elts as *const *mut ngx_http_upstream_srv_conf_t,
            ups.nelts,
        );
        // Implicit upstreams created by proxy_pass have no srv_conf.
        elts.iter()
            .copied()
            .find(|&us| !(*us).srv_conf.is_null() && (*us).host.as_bytes() == name)
    }
}

pub(crate) fn sockaddr_from(addr: SocketAddr) -> (libc::sockaddr_storage, nginx_sys::socklen_t) {
    let mut storage: libc::sockaddr_storage = unsafe { mem::zeroed() };
    let len = match addr {
        SocketAddr::V4(v4) => {
            let sin = unsafe { &mut *ptr::from_mut(&mut storage).cast::<libc::sockaddr_in>() };
            sin.sin_family = libc::AF_INET as _;
            sin.sin_port = v4.port().to_be();
            sin.sin_addr.s_addr = u32::from_ne_bytes(v4.ip().octets());
            mem::size_of::<libc::sockaddr_in>()
        }
        SocketAddr::V6(v6) => {
            let sin6 = unsafe { &mut *ptr::from_mut(&mut storage).cast::<libc::sockaddr_in6>() };
            sin6.sin6_family = libc::AF_INET6 as _;
            sin6.sin6_port = v6.port().to_be();
            sin6.sin6_addr.s6_addr = v6.ip().octets();
            sin6.sin6_scope_id = v6.scope_id();
            mem::size_of::<libc::sockaddr_in6>()
        }
    };
    (storage, len as nginx_sys::socklen_t)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sockaddr_from_ipv4() {
        let (ss, len) = sockaddr_from("10.1.2.3:8000".parse().unwrap());
        assert_eq!(len as usize, mem::size_of::<libc::sockaddr_in>());
        let sin = unsafe { &*ptr::from_ref(&ss).cast::<libc::sockaddr_in>() };
        assert_eq!(sin.sin_family as i32, libc::AF_INET);
        assert_eq!(u16::from_be(sin.sin_port), 8000);
        assert_eq!(sin.sin_addr.s_addr.to_ne_bytes(), [10, 1, 2, 3]);
    }

    #[test]
    fn sockaddr_from_ipv6() {
        let (ss, len) = sockaddr_from("[fd00::1]:9000".parse().unwrap());
        assert_eq!(len as usize, mem::size_of::<libc::sockaddr_in6>());
        let sin6 = unsafe { &*ptr::from_ref(&ss).cast::<libc::sockaddr_in6>() };
        assert_eq!(sin6.sin6_family as i32, libc::AF_INET6);
        assert_eq!(u16::from_be(sin6.sin6_port), 9000);
        assert_eq!(
            sin6.sin6_addr.s6_addr,
            "fd00::1".parse::<std::net::Ipv6Addr>().unwrap().octets()
        );
    }
}

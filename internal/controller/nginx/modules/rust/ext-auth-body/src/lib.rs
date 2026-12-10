//! NGINX module that forwards the request body to an auth subrequest, so that
//! HTTPRoute ExternalAuth `forwardBody` works (`auth_request` never does).

use std::ffi::{c_char, c_void};
use std::ptr;

use ngx::core::{NGX_CONF_ERROR, NGX_CONF_OK, Status};
use ngx::ffi::{
    NGX_HTTP_MODULE, NGX_LOG_EMERG, NGX_LOG_ERR, ngx_conf_t, ngx_http_conf_ctx_t,
    ngx_http_core_main_conf_t, ngx_http_core_module, ngx_http_handler_pt, ngx_http_module_t,
    ngx_http_phases_NGX_HTTP_ACCESS_PHASE, ngx_int_t, ngx_module_t,
};
use ngx::http::{self, HttpModule, HttpModuleLocationConf};
use ngx::ngx_conf_log_error;

mod config;
mod ctx;
mod directives;
mod handler;
mod layout;
mod variable;
mod verdict;

use config::LocConf;

pub(crate) struct Module;

impl http::HttpModule for Module {
    fn module() -> &'static ngx_module_t {
        unsafe { &*ptr::addr_of!(ngx_http_ext_auth_body_module) }
    }

    unsafe extern "C" fn preconfiguration(cf: *mut ngx_conf_t) -> ngx_int_t {
        unsafe { variable::register_variable(cf) }
    }

    unsafe extern "C" fn postconfiguration(cf: *mut ngx_conf_t) -> ngx_int_t {
        unsafe {
            // Fail config load if the nginx-sys layout differs from C (see layout.rs).
            let mismatches = layout::check();
            if !mismatches.is_empty() {
                for m in &mismatches {
                    ngx_conf_log_error!(
                        NGX_LOG_EMERG,
                        cf,
                        "ext_auth_body: nginx-sys binding layout mismatch: {}",
                        m
                    );
                }
                return Status::NGX_ERROR.into();
            }

            // ngx_http_conf_get_module_main_conf(cf, ngx_http_core_module)
            let http_ctx = (*cf).ctx as *mut ngx_http_conf_ctx_t;
            if http_ctx.is_null() {
                ngx_conf_log_error!(NGX_LOG_ERR, cf, "ext_auth_body: null http conf ctx");
                return Status::NGX_ERROR.into();
            }
            let core_ctx_index = ngx_http_core_module.ctx_index;
            let cmcf = *(*http_ctx).main_conf.add(core_ctx_index) as *mut ngx_http_core_main_conf_t;
            if cmcf.is_null() {
                ngx_conf_log_error!(NGX_LOG_ERR, cf, "ext_auth_body: no core main conf");
                return Status::NGX_ERROR.into();
            }
            // nginx runs phase handlers in reverse registration order (ngx_http_init_phase_handlers).
            // Insert at index 0 so this runs last in ACCESS, after allow/deny/auth_basic/auth_jwt,
            // like auth_request.
            let handlers =
                &mut (*cmcf).phases[ngx_http_phases_NGX_HTTP_ACCESS_PHASE as usize].handlers;
            if ngx::ffi::ngx_array_push(handlers).is_null() {
                ngx_conf_log_error!(NGX_LOG_ERR, cf, "ext_auth_body: cannot push access handler");
                return Status::NGX_ERROR.into();
            }
            // ngx_array_push may realloc; read elts after it.
            let elts = handlers.elts as *mut ngx_http_handler_pt;
            ptr::copy(elts, elts.add(1), handlers.nelts - 1);
            *elts = Some(handler::ext_auth_body_access_handler);
            Status::NGX_OK.into()
        }
    }
}

unsafe impl HttpModuleLocationConf for Module {
    type LocationConf = LocConf;
}

/// Inherit `ext_auth_body_request` from the parent location (including `if` blocks).
unsafe extern "C" fn merge_loc_conf(
    cf: *mut ngx_conf_t,
    prev: *mut c_void,
    conf: *mut c_void,
) -> *mut c_char {
    if prev.is_null() || conf.is_null() {
        ngx_conf_log_error!(NGX_LOG_EMERG, cf, "ext_auth_body: null location conf");
        return NGX_CONF_ERROR;
    }
    let prev = unsafe { &*(prev as *const LocConf) };
    let conf = unsafe { &mut *(conf as *mut LocConf) };
    conf.merge_from(prev);
    NGX_CONF_OK
}

static NGX_HTTP_EXT_AUTH_BODY_MODULE_CTX: ngx_http_module_t = ngx_http_module_t {
    preconfiguration: Some(Module::preconfiguration),
    postconfiguration: Some(Module::postconfiguration),
    create_main_conf: None,
    init_main_conf: None,
    create_srv_conf: None,
    merge_srv_conf: None,
    create_loc_conf: Some(Module::create_loc_conf),
    merge_loc_conf: Some(merge_loc_conf),
};

ngx::ngx_modules!(ngx_http_ext_auth_body_module);

#[used]
#[allow(non_upper_case_globals)]
#[unsafe(no_mangle)]
pub static mut ngx_http_ext_auth_body_module: ngx_module_t = ngx_module_t {
    ctx: ptr::addr_of!(NGX_HTTP_EXT_AUTH_BODY_MODULE_CTX) as _,
    commands: unsafe { &directives::NGX_HTTP_EXT_AUTH_BODY_COMMANDS[0] as *const _ as *mut _ },
    type_: NGX_HTTP_MODULE as _,
    ..ngx_module_t::default()
};

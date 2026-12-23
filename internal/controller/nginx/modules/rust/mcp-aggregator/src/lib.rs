//! NGINX module that serves several MCP servers through one MCPRoute endpoint.

mod config;
mod handler;
mod protocol;

use std::ptr;

use ngx::core::Status;
use ngx::ffi::{
    NGX_HTTP_MODULE, ngx_conf_t, ngx_http_module_t, ngx_http_request_t, ngx_http_top_body_filter,
    ngx_int_t, ngx_module_t,
};
use ngx::http::{HttpModule, HttpModuleLocationConf};

use crate::config::LocationConf;

pub(crate) type HeaderFilter = Option<unsafe extern "C" fn(*mut ngx_http_request_t) -> ngx_int_t>;

unsafe extern "C" {
    // Not exposed by the ngx crate.
    static mut ngx_http_top_header_filter: HeaderFilter;
}

pub(crate) struct Module;

impl HttpModule for Module {
    fn module() -> &'static ngx_module_t {
        unsafe { &*ptr::addr_of!(ngx_http_mcp_aggregator_module) }
    }

    unsafe extern "C" fn postconfiguration(_cf: *mut ngx_conf_t) -> ngx_int_t {
        unsafe {
            handler::NEXT_HEADER_FILTER = ngx_http_top_header_filter;
            ngx_http_top_header_filter = Some(handler::header_filter);
            handler::NEXT_BODY_FILTER = ngx_http_top_body_filter;
            ngx_http_top_body_filter = Some(handler::body_filter);
        }
        Status::NGX_OK.into()
    }
}

unsafe impl HttpModuleLocationConf for Module {
    type LocationConf = LocationConf;
}

static MODULE_CTX: ngx_http_module_t = ngx_http_module_t {
    preconfiguration: None,
    postconfiguration: Some(Module::postconfiguration),
    create_main_conf: None,
    init_main_conf: None,
    create_srv_conf: None,
    merge_srv_conf: None,
    create_loc_conf: Some(Module::create_loc_conf),
    merge_loc_conf: None,
};

ngx::ngx_modules!(ngx_http_mcp_aggregator_module);

#[used]
#[allow(non_upper_case_globals)]
#[unsafe(no_mangle)]
pub static mut ngx_http_mcp_aggregator_module: ngx_module_t = ngx_module_t {
    ctx: ptr::addr_of!(MODULE_CTX) as _,
    commands: unsafe { &config::COMMANDS[0] as *const _ as *mut _ },
    type_: NGX_HTTP_MODULE as _,
    ..ngx_module_t::default()
};

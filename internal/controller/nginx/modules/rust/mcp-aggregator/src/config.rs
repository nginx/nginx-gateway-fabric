//! Location configuration and directives.

use std::ffi::{c_char, c_void};
use std::mem::{offset_of, zeroed};
use std::ptr;

use ngx::core;
use ngx::ffi::{
    NGX_CONF_TAKE1, NGX_CONF_TAKE2, NGX_CONF_TAKE3, NGX_HTTP_LOC_CONF, NGX_HTTP_LOC_CONF_OFFSET,
    NGX_LOG_EMERG, NGX_OK, ngx_command_t, ngx_conf_set_msec_slot, ngx_conf_set_size_slot,
    ngx_conf_t, ngx_http_compile_complex_value, ngx_http_compile_complex_value_t,
    ngx_http_complex_value_t, ngx_int_t, ngx_msec_t, ngx_str_t, ngx_uint_t,
};
use ngx::http::{HttpModuleLocationConf, NgxHttpCoreModule};
use ngx::{ngx_conf_log_error, ngx_string};

use crate::handler::content_handler;
use crate::protocol::Settings;

const DEFAULT_LIST_TIMEOUT: ngx_msec_t = 10_000;
const DEFAULT_LIST_MAX_SIZE: usize = 1024 * 1024;

pub struct Member {
    pub prefix: String,
    pub list_uri: String,
    pub call_uri: String,
}

pub struct Header {
    pub name: String,
    pub value: ngx_http_complex_value_t,
}

pub struct LocationConf {
    pub members: Vec<Member>,
    pub headers: Vec<Header>,
    generation: String,
    server_version: String,
    // Set by nginx's msec/size slots, which require the unset sentinels below.
    list_timeout: ngx_msec_t,
    list_max_size: usize,
}

impl Default for LocationConf {
    fn default() -> Self {
        Self {
            members: Vec::new(),
            headers: Vec::new(),
            generation: String::new(),
            server_version: String::new(),
            list_timeout: ngx_msec_t::MAX,
            list_max_size: usize::MAX,
        }
    }
}

impl LocationConf {
    pub fn list_timeout(&self) -> ngx_msec_t {
        if self.list_timeout == ngx_msec_t::MAX {
            DEFAULT_LIST_TIMEOUT
        } else {
            self.list_timeout
        }
    }

    pub fn list_max_size(&self) -> usize {
        if self.list_max_size == usize::MAX {
            DEFAULT_LIST_MAX_SIZE
        } else {
            self.list_max_size
        }
    }

    pub fn settings(&self) -> Settings<'_> {
        Settings {
            prefixes: self.members.iter().map(|m| m.prefix.as_str()).collect(),
            generation: &self.generation,
            version: &self.server_version,
        }
    }
}

/// Runs a directive setter with the parsed arguments, logging its error on failure.
unsafe fn apply(
    cf: *mut ngx_conf_t,
    conf: *mut c_void,
    set: impl FnOnce(&mut LocationConf, &[ngx_str_t]) -> Result<(), String>,
) -> *mut c_char {
    unsafe {
        let conf = &mut *(conf as *mut LocationConf);
        let args: &[ngx_str_t] = (*(*cf).args).as_slice();
        match set(conf, &args[1..]) {
            Ok(()) => core::NGX_CONF_OK,
            Err(msg) => {
                ngx_conf_log_error!(NGX_LOG_EMERG, cf, "{}", msg);
                core::NGX_CONF_ERROR
            }
        }
    }
}

fn text(arg: &ngx_str_t) -> Result<String, String> {
    arg.to_str()
        .map(str::to_owned)
        .map_err(|_| "mcp_aggregator: argument is not UTF-8".into())
}

extern "C" fn set_member(
    cf: *mut ngx_conf_t,
    _: *mut ngx_command_t,
    conf: *mut c_void,
) -> *mut c_char {
    unsafe {
        apply(cf, conf, |conf, args| {
            conf.members.push(Member {
                prefix: text(&args[0])?,
                list_uri: text(&args[1])?,
                call_uri: text(&args[2])?,
            });
            let clcf = NgxHttpCoreModule::location_conf_mut(&*cf)
                .ok_or("mcp_aggregator_member: no core location configuration")?;
            clcf.handler = Some(content_handler);
            Ok(())
        })
    }
}

extern "C" fn set_header(
    cf: *mut ngx_conf_t,
    _: *mut ngx_command_t,
    conf: *mut c_void,
) -> *mut c_char {
    unsafe {
        apply(cf, conf, |conf, args| {
            let mut source = args[1];
            let mut value: ngx_http_complex_value_t = zeroed();
            let mut ccv: ngx_http_compile_complex_value_t = zeroed();
            ccv.cf = cf;
            ccv.value = &mut source;
            ccv.complex_value = &mut value;
            if ngx_http_compile_complex_value(&mut ccv) != NGX_OK as ngx_int_t {
                return Err("mcp_aggregator_header: invalid value".into());
            }
            conf.headers.push(Header {
                name: text(&args[0])?,
                value,
            });
            Ok(())
        })
    }
}

/// Sets the String field at the command's offset.
extern "C" fn set_string(
    cf: *mut ngx_conf_t,
    cmd: *mut ngx_command_t,
    conf: *mut c_void,
) -> *mut c_char {
    unsafe {
        let offset = (*cmd).offset;
        apply(cf, conf, |conf, args| {
            let field = (conf as *mut LocationConf as *mut u8).add(offset) as *mut String;
            *field = text(&args[0])?;
            Ok(())
        })
    }
}

const fn command(
    name: ngx_str_t,
    args: u32,
    set: unsafe extern "C" fn(*mut ngx_conf_t, *mut ngx_command_t, *mut c_void) -> *mut c_char,
    offset: usize,
) -> ngx_command_t {
    ngx_command_t {
        name,
        type_: (NGX_HTTP_LOC_CONF | args) as ngx_uint_t,
        set: Some(set),
        conf: NGX_HTTP_LOC_CONF_OFFSET,
        offset,
        post: ptr::null_mut(),
    }
}

pub(crate) static mut COMMANDS: [ngx_command_t; 7] = [
    command(
        ngx_string!("mcp_aggregator_member"),
        NGX_CONF_TAKE3,
        set_member,
        0,
    ),
    command(
        ngx_string!("mcp_aggregator_header"),
        NGX_CONF_TAKE2,
        set_header,
        0,
    ),
    command(
        ngx_string!("mcp_aggregator_generation"),
        NGX_CONF_TAKE1,
        set_string,
        offset_of!(LocationConf, generation),
    ),
    command(
        ngx_string!("mcp_aggregator_server_version"),
        NGX_CONF_TAKE1,
        set_string,
        offset_of!(LocationConf, server_version),
    ),
    command(
        ngx_string!("mcp_aggregator_list_timeout"),
        NGX_CONF_TAKE1,
        ngx_conf_set_msec_slot,
        offset_of!(LocationConf, list_timeout),
    ),
    command(
        ngx_string!("mcp_aggregator_list_max_size"),
        NGX_CONF_TAKE1,
        ngx_conf_set_size_slot,
        offset_of!(LocationConf, list_max_size),
    ),
    ngx_command_t::empty(),
];

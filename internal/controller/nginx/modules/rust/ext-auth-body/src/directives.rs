//! NGINX configuration directives for the ext-auth-body module.

use std::ffi::{c_char, c_void};
use std::ptr;

use ngx::core;
use ngx::ffi::{
    NGX_CONF_TAKE1, NGX_HTTP_LOC_CONF, NGX_HTTP_LOC_CONF_OFFSET, NGX_LOG_EMERG, ngx_command_t,
    ngx_conf_t, ngx_str_t, ngx_uint_t,
};
use ngx::{ngx_conf_log_error, ngx_string};

use crate::config::LocConf;

fn parse_auth_uri(val: &str) -> Result<String, String> {
    if !val.starts_with('/') {
        return Err(format!(
            "ext_auth_body_request: invalid URI \"{val}\", must start with \"/\""
        ));
    }
    Ok(val.to_string())
}

/// `ext_auth_body_request <uri>;`
extern "C" fn ngx_http_ext_auth_body_set_request(
    cf: *mut ngx_conf_t,
    _cmd: *mut ngx_command_t,
    conf: *mut c_void,
) -> *mut c_char {
    unsafe {
        if cf.is_null() || conf.is_null() {
            return core::NGX_CONF_ERROR;
        }
        let conf = &mut *(conf as *mut LocConf);
        let args: &[ngx_str_t] = (*(*cf).args).as_slice();
        if args.len() < 2 {
            ngx_conf_log_error!(
                NGX_LOG_EMERG,
                cf,
                "`ext_auth_body_request` missing argument"
            );
            return core::NGX_CONF_ERROR;
        }
        let Ok(val) = args[1].to_str() else {
            ngx_conf_log_error!(
                NGX_LOG_EMERG,
                cf,
                "`ext_auth_body_request` argument not utf-8"
            );
            return core::NGX_CONF_ERROR;
        };
        match parse_auth_uri(val) {
            Ok(uri) => conf.auth_uri = Some(uri),
            Err(msg) => {
                ngx_conf_log_error!(NGX_LOG_EMERG, cf, "{}", msg);
                return core::NGX_CONF_ERROR;
            }
        }
    }
    core::NGX_CONF_OK
}

pub(crate) static mut NGX_HTTP_EXT_AUTH_BODY_COMMANDS: [ngx_command_t; 2] = [
    ngx_command_t {
        name: ngx_string!("ext_auth_body_request"),
        type_: (NGX_HTTP_LOC_CONF | NGX_CONF_TAKE1) as ngx_uint_t,
        set: Some(ngx_http_ext_auth_body_set_request),
        conf: NGX_HTTP_LOC_CONF_OFFSET,
        offset: 0,
        post: ptr::null_mut(),
    },
    ngx_command_t::empty(),
];

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn auth_uri_must_start_with_slash() {
        assert_eq!(parse_auth_uri("/_ext_auth").unwrap(), "/_ext_auth");
        assert!(parse_auth_uri("ext_auth").is_err());
        assert!(parse_auth_uri("").is_err());
    }
}

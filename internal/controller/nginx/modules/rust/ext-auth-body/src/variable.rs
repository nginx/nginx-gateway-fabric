//! `$ext_auth_body_header_<name>` prefix variable: auth server response headers.

use ngx::core::Status;
use ngx::ffi::{ngx_http_request_t, ngx_int_t, ngx_str_t};

use crate::ctx::get_request_state;

pub(crate) const VARIABLE_PREFIX: &str = "ext_auth_body_header_";

/// Whether a variable suffix names the given header (case-insensitive, `_` == `-`).
pub fn variable_suffix_matches(suffix: &[u8], header_name: &[u8]) -> bool {
    suffix.len() == header_name.len()
        && suffix.iter().zip(header_name).all(|(s, h)| {
            let norm = |b: u8| {
                if b == b'-' {
                    b'_'
                } else {
                    b.to_ascii_lowercase()
                }
            };
            norm(*s) == norm(*h)
        })
}

/// Appends a header, joining a repeated name's values with ", " as `$upstream_http_*` does.
pub(crate) fn add_auth_header(headers: &mut Vec<(Vec<u8>, Vec<u8>)>, name: &[u8], value: &[u8]) {
    match headers
        .iter_mut()
        .find(|(n, _)| n.eq_ignore_ascii_case(name))
    {
        Some((_, existing)) => {
            existing.extend_from_slice(b", ");
            existing.extend_from_slice(value);
        }
        None => headers.push((name.to_vec(), value.to_vec())),
    }
}

/// Register the prefix variable (NOCACHEABLE: values are set during the request).
pub(crate) unsafe fn register_variable(cf: *mut nginx_sys::ngx_conf_t) -> ngx_int_t {
    let mut name = ngx_str_t {
        len: VARIABLE_PREFIX.len(),
        data: VARIABLE_PREFIX.as_ptr() as *mut u8,
    };

    let var = unsafe {
        nginx_sys::ngx_http_add_variable(
            cf,
            &mut name,
            (nginx_sys::NGX_HTTP_VAR_PREFIX | nginx_sys::NGX_HTTP_VAR_NOCACHEABLE) as _,
        )
    };
    if var.is_null() {
        return Status::NGX_ERROR.into();
    }

    unsafe {
        (*var).get_handler = Some(header_variable_getter);
        (*var).data = 0;
    }
    Status::NGX_OK.into()
}

/// For prefix variables nginx passes a pointer to the full variable name in `data`.
unsafe extern "C" fn header_variable_getter(
    r: *mut ngx_http_request_t,
    v: *mut nginx_sys::ngx_http_variable_value_t,
    data: usize,
) -> ngx_int_t {
    let v = unsafe { &mut *v };

    let state = unsafe { get_request_state(r) };
    if state.is_null() || data == 0 {
        v.set_not_found(1);
        return Status::NGX_OK.into();
    }

    let full = unsafe { &*(data as *const ngx_str_t) };
    let full = full.as_bytes();
    let Some(suffix) = full.strip_prefix(VARIABLE_PREFIX.as_bytes()) else {
        v.set_not_found(1);
        return Status::NGX_OK.into();
    };

    let state = unsafe { &*state };
    match state
        .auth_headers
        .iter()
        .find(|(name, _)| variable_suffix_matches(suffix, name))
    {
        Some((_, value)) => {
            // SAFETY: value lives in the boxed state, which is freed after logging.
            v.set_valid(1);
            v.set_no_cacheable(0);
            v.set_not_found(0);
            v.set_len(value.len() as _);
            v.data = value.as_ptr() as *mut u8;
        }
        None => v.set_not_found(1),
    }
    Status::NGX_OK.into()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn variable_suffix_matches_header() {
        for (suffix, header, want) in [
            (&b"x_auth_user"[..], &b"X-Auth-User"[..], true),
            (b"X_AUTH-USER", b"x-auth-user", true),
            (b"x_auth", b"X-Auth-User", false),
            (b"x_auth_user_2", b"X-Auth-User", false),
        ] {
            assert_eq!(
                variable_suffix_matches(suffix, header),
                want,
                "{} vs {}",
                String::from_utf8_lossy(suffix),
                String::from_utf8_lossy(header)
            );
        }
    }

    #[test]
    fn add_auth_header_joins_repeated_values() {
        let mut headers = Vec::new();
        for (name, value) in [
            (&b"X-Groups"[..], &b"a"[..]),
            (b"X-User", b"alice"),
            (b"x-groups", b"b"),
            (b"X-GROUPS", b"c"),
        ] {
            add_auth_header(&mut headers, name, value);
        }
        assert_eq!(
            headers,
            vec![
                (b"X-Groups".to_vec(), b"a, b, c".to_vec()),
                (b"X-User".to_vec(), b"alice".to_vec()),
            ]
        );
    }
}

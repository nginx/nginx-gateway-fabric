//! Layout guard: shim.c exports C `sizeof`/`offsetof` for every field accessed via nginx-sys;
//! `postconfiguration` compares them with the bindings and fails `nginx -t` on mismatch.

use std::ffi::{CStr, c_char};
use std::mem::{offset_of, size_of};

use ngx::ffi::{
    ngx_array_t, ngx_conf_t, ngx_connection_t, ngx_http_conf_ctx_t, ngx_http_core_main_conf_t,
    ngx_http_headers_out_t, ngx_http_phase_t, ngx_http_post_subrequest_t, ngx_http_request_t,
    ngx_http_upstream_headers_in_t, ngx_http_upstream_t, ngx_http_variable_t,
    ngx_http_variable_value_t, ngx_list_part_t, ngx_list_t, ngx_pool_cleanup_t, ngx_table_elt_t,
};

#[repr(C)]
struct CLayoutEntry {
    name: *const c_char,
    value: usize,
}

unsafe extern "C" {
    fn ngx_ext_auth_body_layout_table(n: *mut usize) -> *const CLayoutEntry;
}

macro_rules! size {
    ($t:ident) => {
        (concat!("sizeof(", stringify!($t), ")"), size_of::<$t>())
    };
}

macro_rules! off {
    ($t:ident, $f:ident) => {
        (
            concat!(stringify!($t), ".", stringify!($f)),
            offset_of!($t, $f),
        )
    };
}

/// Must list the same entries/names as `ngx_ext_auth_body_layout` in shim.c.
fn rust_layout() -> Vec<(&'static str, usize)> {
    vec![
        size!(ngx_http_request_t),
        off!(ngx_http_request_t, connection),
        off!(ngx_http_request_t, loc_conf),
        off!(ngx_http_request_t, ctx),
        off!(ngx_http_request_t, write_event_handler),
        off!(ngx_http_request_t, upstream),
        off!(ngx_http_request_t, pool),
        off!(ngx_http_request_t, headers_in),
        off!(ngx_http_request_t, headers_out),
        off!(ngx_http_request_t, request_body),
        off!(ngx_http_request_t, method),
        off!(ngx_http_request_t, method_name),
        off!(ngx_http_request_t, main),
        off!(ngx_http_request_t, post_subrequest),
        size!(ngx_http_headers_out_t),
        off!(ngx_http_headers_out_t, headers),
        off!(ngx_http_headers_out_t, status),
        off!(ngx_http_headers_out_t, www_authenticate),
        size!(ngx_http_upstream_t),
        off!(ngx_http_upstream_t, headers_in),
        size!(ngx_http_upstream_headers_in_t),
        off!(ngx_http_upstream_headers_in_t, headers),
        off!(ngx_http_upstream_headers_in_t, www_authenticate),
        size!(ngx_http_post_subrequest_t),
        off!(ngx_http_post_subrequest_t, handler),
        off!(ngx_http_post_subrequest_t, data),
        size!(ngx_table_elt_t),
        off!(ngx_table_elt_t, hash),
        off!(ngx_table_elt_t, key),
        off!(ngx_table_elt_t, value),
        off!(ngx_table_elt_t, next),
        size!(ngx_list_t),
        off!(ngx_list_t, part),
        size!(ngx_list_part_t),
        off!(ngx_list_part_t, elts),
        off!(ngx_list_part_t, nelts),
        off!(ngx_list_part_t, next),
        size!(ngx_pool_cleanup_t),
        off!(ngx_pool_cleanup_t, handler),
        off!(ngx_pool_cleanup_t, data),
        size!(ngx_connection_t),
        off!(ngx_connection_t, log),
        size!(ngx_conf_t),
        off!(ngx_conf_t, args),
        off!(ngx_conf_t, pool),
        off!(ngx_conf_t, ctx),
        size!(ngx_array_t),
        off!(ngx_array_t, elts),
        off!(ngx_array_t, nelts),
        off!(ngx_array_t, size),
        off!(ngx_array_t, nalloc),
        size!(ngx_http_phase_t),
        off!(ngx_http_phase_t, handlers),
        size!(ngx_http_core_main_conf_t),
        off!(ngx_http_core_main_conf_t, phases),
        size!(ngx_http_conf_ctx_t),
        off!(ngx_http_conf_ctx_t, main_conf),
        size!(ngx_http_variable_t),
        off!(ngx_http_variable_t, get_handler),
        off!(ngx_http_variable_t, data),
        size!(ngx_http_variable_value_t),
        off!(ngx_http_variable_value_t, data),
    ]
}

/// One message per mismatch; a name on only one side counts (tables drifted).
pub(crate) fn compare<'a>(c: &[(&'a str, usize)], rust: &[(&'a str, usize)]) -> Vec<String> {
    let mut errors = Vec::new();
    for (name, rust_value) in rust {
        match c.iter().find(|(n, _)| n == name) {
            Some((_, c_value)) if c_value == rust_value => {}
            Some((_, c_value)) => errors.push(format!(
                "{name}: C value {c_value}, nginx-sys value {rust_value}"
            )),
            None => errors.push(format!("{name}: missing from the C layout table")),
        }
    }
    for (name, _) in c {
        if !rust.iter().any(|(n, _)| n == name) {
            errors.push(format!("{name}: missing from the Rust layout table"));
        }
    }
    errors
}

pub(crate) fn check() -> Vec<String> {
    let c: Vec<(&str, usize)> = unsafe {
        let mut n = 0usize;
        let table = ngx_ext_auth_body_layout_table(&mut n);
        if table.is_null() {
            return vec!["C layout table unavailable".to_string()];
        }
        std::slice::from_raw_parts(table, n)
            .iter()
            .map(|e| {
                let name = CStr::from_ptr(e.name).to_str().unwrap_or("<non-utf8 name>");
                (name, e.value)
            })
            .collect()
    };
    compare(&c, &rust_layout())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn compare_reports_mismatches() {
        for (c, rust, want) in [
            (vec![("a", 1), ("b", 8)], vec![("a", 1), ("b", 8)], vec![]),
            (
                vec![("r.f", 16)],
                vec![("r.f", 24)],
                vec!["r.f: C value 16, nginx-sys value 24"],
            ),
            (
                vec![("only_c", 1)],
                vec![("only_rust", 2)],
                vec![
                    "only_rust: missing from the C layout table",
                    "only_c: missing from the Rust layout table",
                ],
            ),
        ] {
            assert_eq!(compare(&c, &rust), want, "c {c:?} rust {rust:?}");
        }
    }

    #[test]
    fn rust_layout_names_are_unique() {
        let layout = rust_layout();
        for (i, (name, _)) in layout.iter().enumerate() {
            assert!(
                !layout[i + 1..].iter().any(|(n, _)| n == name),
                "duplicate {name}"
            );
        }
    }
}

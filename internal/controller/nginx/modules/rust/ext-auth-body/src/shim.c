#include <ngx_config.h>
#include <ngx_core.h>
#include <ngx_http.h>


void
ngx_ext_auth_body_set_preserve_body(ngx_http_request_t *r)
{
    r->preserve_body = 1;
}


void
ngx_ext_auth_body_set_header_only(ngx_http_request_t *sr)
{
    sr->header_only = 1;
}


/* Layout as the C compiler sees it, compared with the bindings in layout.rs (names must match). */

typedef struct {
    const char  *name;
    size_t       value;
} ngx_ext_auth_body_layout_t;

#define EAB_SIZE(t)      { "sizeof(" #t ")", sizeof(t) }
#define EAB_OFF(t, f)    { #t "." #f, offsetof(t, f) }

static const ngx_ext_auth_body_layout_t  ngx_ext_auth_body_layout[] = {
    EAB_SIZE(ngx_http_request_t),
    EAB_OFF(ngx_http_request_t, connection),
    EAB_OFF(ngx_http_request_t, loc_conf),
    EAB_OFF(ngx_http_request_t, ctx),
    EAB_OFF(ngx_http_request_t, write_event_handler),
    EAB_OFF(ngx_http_request_t, upstream),
    EAB_OFF(ngx_http_request_t, pool),
    EAB_OFF(ngx_http_request_t, headers_in),
    EAB_OFF(ngx_http_request_t, headers_out),
    EAB_OFF(ngx_http_request_t, request_body),
    EAB_OFF(ngx_http_request_t, method),
    EAB_OFF(ngx_http_request_t, method_name),
    EAB_OFF(ngx_http_request_t, main),
    EAB_OFF(ngx_http_request_t, post_subrequest),

    EAB_SIZE(ngx_http_headers_out_t),
    EAB_OFF(ngx_http_headers_out_t, headers),
    EAB_OFF(ngx_http_headers_out_t, status),
    EAB_OFF(ngx_http_headers_out_t, www_authenticate),

    EAB_SIZE(ngx_http_upstream_t),
    EAB_OFF(ngx_http_upstream_t, headers_in),
    EAB_SIZE(ngx_http_upstream_headers_in_t),
    EAB_OFF(ngx_http_upstream_headers_in_t, headers),
    EAB_OFF(ngx_http_upstream_headers_in_t, www_authenticate),

    EAB_SIZE(ngx_http_post_subrequest_t),
    EAB_OFF(ngx_http_post_subrequest_t, handler),
    EAB_OFF(ngx_http_post_subrequest_t, data),

    EAB_SIZE(ngx_table_elt_t),
    EAB_OFF(ngx_table_elt_t, hash),
    EAB_OFF(ngx_table_elt_t, key),
    EAB_OFF(ngx_table_elt_t, value),
    EAB_OFF(ngx_table_elt_t, next),

    EAB_SIZE(ngx_list_t),
    EAB_OFF(ngx_list_t, part),
    EAB_SIZE(ngx_list_part_t),
    EAB_OFF(ngx_list_part_t, elts),
    EAB_OFF(ngx_list_part_t, nelts),
    EAB_OFF(ngx_list_part_t, next),

    EAB_SIZE(ngx_pool_cleanup_t),
    EAB_OFF(ngx_pool_cleanup_t, handler),
    EAB_OFF(ngx_pool_cleanup_t, data),

    EAB_SIZE(ngx_connection_t),
    EAB_OFF(ngx_connection_t, log),

    EAB_SIZE(ngx_conf_t),
    EAB_OFF(ngx_conf_t, args),
    EAB_OFF(ngx_conf_t, pool),
    EAB_OFF(ngx_conf_t, ctx),

    EAB_SIZE(ngx_array_t),
    EAB_OFF(ngx_array_t, elts),
    EAB_OFF(ngx_array_t, nelts),
    EAB_OFF(ngx_array_t, size),
    EAB_OFF(ngx_array_t, nalloc),

    EAB_SIZE(ngx_http_phase_t),
    EAB_OFF(ngx_http_phase_t, handlers),
    EAB_SIZE(ngx_http_core_main_conf_t),
    EAB_OFF(ngx_http_core_main_conf_t, phases),
    EAB_SIZE(ngx_http_conf_ctx_t),
    EAB_OFF(ngx_http_conf_ctx_t, main_conf),

    EAB_SIZE(ngx_http_variable_t),
    EAB_OFF(ngx_http_variable_t, get_handler),
    EAB_OFF(ngx_http_variable_t, data),
    EAB_SIZE(ngx_http_variable_value_t),
    EAB_OFF(ngx_http_variable_value_t, data),
};


const ngx_ext_auth_body_layout_t *
ngx_ext_auth_body_layout_table(size_t *n)
{
    *n = sizeof(ngx_ext_auth_body_layout) / sizeof(ngx_ext_auth_body_layout[0]);
    return ngx_ext_auth_body_layout;
}

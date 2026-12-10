# ext-auth-body NGINX Module

An NGINX dynamic module written in Rust (`libext_auth_body.so`, module `ngx_http_ext_auth_body_module`).

NGINX `auth_request` never forwards the client request body to the auth server, which breaks
HTTPRoute `ExternalAuth` with `forwardBody`. This module reads the request body in the ACCESS
phase and sends it to the auth server via a subrequest.

## Directives

- `ext_auth_body_request <uri>;` (location) - internal location URI of the auth subrequest. Must start with `/`.

## Variables

- `$ext_auth_body_header_<name>` - value of the response header `<name>` returned by the auth server
  (lowercase, `-` written as `_`, e.g. `$ext_auth_body_header_x_auth_user`).

## Upgrades: control plane and data plane together

For a Gateway with at least one HTTPRoute using `ExternalAuth` with `forwardBody`, the controller emits
`load_module modules/libext_auth_body.so;` and `ext_auth_body_request`. An nginx image built before this
module was added does not have the module, so `nginx -t` fails and configuration updates for that Gateway
stall until its data plane is rolled to the new image. Upgrade the control plane and data plane together.
Gateways without `forwardBody` routes are not affected.

## How it works

- Handler order: the ACCESS handler is inserted at the start of the ACCESS phase handler array, so it runs
  last among the ACCESS handlers (nginx runs them in reverse order), after `allow`/`deny`, `auth_basic` and
  `auth_jwt`, exactly as `auth_request` does. Requests those modules reject never reach the auth server, and
  under `satisfy any` a request they allow is not sent to the auth server either.
- Location settings are inherited by nested configuration, including the one a location-level `if` creates.
- ACCESS phase (main request only): the client body is read first (as `mirror_request_body on` does);
  body read errors such as 413 are returned unchanged and no subrequest is made.
- A waited subrequest to the `ext_auth_body_request` URI is created with the client's method. It shares
  the parent's `request_body` (memory and/or temp file; `preserve_body` keeps the temp file for the
  backend) and is header-only. Status handling matches `auth_request`: 2xx allows, 401 (with the auth
  server's `WWW-Authenticate` copied to the client) and 403 are returned, anything else is 500.
- Headers to the auth server: the subrequest keeps nginx's copy of `headers_in`, which the internal
  location's `proxy_set_header ... $http_<name>` lines read; `proxy_pass_request_headers off` blocks all
  other client headers. `Content-Type` is not sent unless listed in `allowedHeaders`; `Content-Length` is
  derived from the read body (absent when there is no body, `0` for an explicit empty body).
- Internal redirects (`try_files`, `error_page`, `rewrite ... last`) into another location with
  `ext_auth_body_request` run the auth subrequest again, as `auth_request` does.
- Per-request state is freed by a request pool cleanup, so `$ext_auth_body_header_<name>` stays valid
  for the access log.
- Layout guard: `src/shim.c` exports the C `sizeof`/`offsetof` of every field accessed via nginx-sys; the
  module compares them with `src/layout.rs` at config load and fails `nginx -t` on mismatch.
- A Rust panic or allocation failure at the FFI boundary aborts the nginx worker process; the master
  process respawns it. In-flight requests on that worker are lost.

## Build & test

From the repository root: `make rust-unit-test`, `make rust-lint`, `make build-rust-modules-oss`.

Functional tests (mock auth server on kind): `make -C tests test GINKGO_LABEL=ext-auth`. They include
the maxSize boundary cases until NGF runs the Gateway API `HTTPRouteExternalAuthForwardBodyLimit`
conformance test.

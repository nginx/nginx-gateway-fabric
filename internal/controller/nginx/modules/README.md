# NGINX Modules

This directory contains the NGINX dynamic modules that NGINX Gateway Fabric builds and ships in its data plane
images. They are written in Rust using [ngx-rust](https://github.com/nginx/ngx-rust).

## Modules

- [ai-guardrails](./rust/ai-guardrails): inspects the request and response bodies of LLM traffic, forwards the
  extracted text to an external Guardrails API, and blocks content that the policy rejects.
- [inference](./rust/inference): communicates with the EndpointPicker (EPP) component. It acquires a specific AI
  endpoint to route client traffic to when using the Gateway API Inference Extension.

See each module's README for build, test, and debugging instructions.

## Development

| Command | What it does |
| --- | --- |
| `make rust-fmt` | Runs `cargo fmt` against every module. |
| `make rust-lint` | Runs `clippy` against every module. |
| `make rust-unit-test` | Runs the unit tests for every module. |

These targets run in Docker. `make dev-all` runs `rust-fmt` and `rust-unit-test`; run `make rust-lint` separately.

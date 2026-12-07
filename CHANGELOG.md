# Changelog

This document includes a curated changelog for each release. We also publish a changelog as the description of
a [GitHub release](https://github.com/nginx/nginx-gateway-fabric/releases), which, by contrast, is auto-generated
and includes links to all PRs that went into the release.

## Release 2.9.2

_December 9, 2026_

DEPENDENCIES:

- Update NGINX OSS to 1.31.11
- Update NGINX Agent to v3.13.0
- Update F5 WAF on NGINX to 5.16.4

BUG FIXES:

- Improve validation and scoping of route configuration and NGINX Agent connections. RegularExpression path matches with named capturing groups continue to work; the group names are no longer exposed as NGINX variables. A small number of RegularExpression patterns are now rejected: patterns that combine the extended mode (x) inline option with a '#' comment and a line break, or with whitespace and a character class; patterns that combine named groups with the n inline option, reuse a group name, or use branch reset groups. A RequestMirror filter whose backendRef name is not a valid Kubernetes name now makes its rule invalid.
    - This addresses the following CVEs:
        - CVE-2026-129557 - Agent API connection identifier allows cross-Gateway access
        - CVE-2026-133570 - RequestMirror configuration injection in shared data plane
        - CVE-2026-136269 - HTTPRoute regular expression path causes data plane denial of service
        - CVE-2026-137447 - AuthenticationFilter credentials distributed to all Gateways
- NginxProxy patches can no longer change the metadata.name or metadata.namespace of the Deployment, DaemonSet, or Service that NGF provisions. Such patches are rejected and the resource is created unpatched in the Gateway's namespace. If you upgrade from an affected version, check for ownerless *-nginx Deployments, DaemonSets, or Services outside Gateway namespaces and remove them.
    - This addresses CVE-2026-144316 - NGINX Gateway Fabric NginxProxy Deployment patch runs a Gateway owner's pod in the control

HELM CHART:

- The version of the Helm chart is now 2.9.2

COMPATIBILITY:

- Gateway API version: `1.7.0`
- Gateway API Inference Extension version: `1.6.2`
- NGINX version: `1.31.11`
- NGINX Plus version: `R37.3`
- F5 WAF on NGINX version: `5.16.4`
- NGINX Agent version: `v3.13.0`
- Kubernetes version: `1.32+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.9.2`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.9.2`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.9.2`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.9.2`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.7.2`

## Release 2.9.1

_November 23, 2026_

DEPENDENCIES:

- Update NGINX OSS to 1.31.10
- Update NGINX Agent to v3.12.5
- Update F5 WAF on NGINX to 5.16.3

HELM CHART:

- The version of the Helm chart is now 2.8.1

COMPATIBILITY:

- Gateway API version: `1.7.0`
- Gateway API Inference Extension version: `1.6.2`
- NGINX version: `1.31.10`
- NGINX Plus version: `R37.3`
- F5 WAF on NGINX version: `5.16.3`
- NGINX Agent version: `v3.12.5`
- Kubernetes version: `1.32+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.9.1`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.9.1`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.9.1`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.9.1`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.7.1`

## Release 2.9.0

_November 18, 2026_

BREAKING CHANGES:

- Gateway API has been updated to v1.7.0. [6191](https://github.com/nginx/nginx-gateway-fabric/pull/6191)
  - The session persistence cookie's Path now defaults to "/" instead of being derived from the route's match path. If your routes relied on the previous automatic path scoping, set `sessionPersistence.cookie.path` explicitly to restore the prior behavior.
  - The session persistence cookie name field moved from `sessionPersistence.sessionName` to `sessionPersistence.cookie.name`. Update any existing SessionPersistence configurations to use the new field location.

FEATURES:

- Support traffic splitting for TLSRoutes. [6062](https://github.com/nginx/nginx-gateway-fabric/pull/6062)
- Support for the `stream` and `stream.server` contexts in `SnippetsPolicy`, enabling snippet injection for Gateway-managed TCP and UDP traffic. [6061](https://github.com/nginx/nginx-gateway-fabric/pull/6061)
- Support automatic upstream zone sizing via the new zoneSize "auto" value. [5979](https://github.com/nginx/nginx-gateway-fabric/pull/5979)
- Add support for configurable request failure behavior for F5 AI Guardrails. [6158](https://github.com/nginx/nginx-gateway-fabric/pull/6158)
- Add API Key Authentication support to the AuthenticationFilter. Users can protect routes by requiring a valid API key sent via a request header, URL query parameter, or both. [6141](https://github.com/nginx/nginx-gateway-fabric/pull/6141)
- Inference Extension: The NJS-based Endpoint Picker module has been replaced with a native Rust module that fully implements the ext_proc bidirectional streaming protocol. The served endpoint and response body are now reported back to the EPP, enabling in-flight accounting and token-count tracking. [6083](https://github.com/nginx/nginx-gateway-fabric/pull/6083)
- Adds a `--watch-secret-namespaces` flag to the control plane, restricting the Secret watch to the listed namespaces (plus the controller's own). This allows running NGINX Gateway Fabric without cluster-wide read access to Secrets. [6180](https://github.com/nginx/nginx-gateway-fabric/pull/6180). Thanks to [mzimry](https://github.com/mzimry).
- Apply TLS certificate updates without reloads. [6163](https://github.com/nginx/nginx-gateway-fabric/pull/6163)

BUG FIXES:

- Fix misleading "NGINX configuration was successfully updated" logs when configuration files are unchanged (for example EndpointSlice churn with useClusterIP enabled). [5875](https://github.com/nginx/nginx-gateway-fabric/pull/5875). Thanks to [SidharathBansal](https://github.com/SidharathBansal).
- Automatically retry failed NGINX config applies with backoff and keep the Gateway `Programmed=False` status until the retry succeeds. [6039](https://github.com/nginx/nginx-gateway-fabric/pull/6039)
- Preserve all hostnames and IPs reported to ingress status. [6125](https://github.com/nginx/nginx-gateway-fabric/pull/6125)
- HTTPRoutes and GRPCRoutes now report a `gateway.nginx.org/NoReadyEndpoints` condition when a backend Service has no ready endpoints, instead of silently serving 503s. [6093](https://github.com/nginx/nginx-gateway-fabric/pull/6093)
- Restart container when nginx master process stops unexpectedly. [6160](https://github.com/nginx/nginx-gateway-fabric/pull/6160)
- Fixed a TLSRoute attached by `sectionName` to one of several listeners that share a hostname on different ports getting no stream server. [6182](https://github.com/nginx/nginx-gateway-fabric/pull/6182). Thanks to [somaz94](https://github.com/somaz94).
- Fix NGINX data plane Pods never receiving configuration when a mutating admission webhook rewrites their image, for example with Zarf or a registry mirror policy. Data plane Pods restart once after upgrading because their template gains the gateway.nginx.org/nginx-image annotation. The check now compares the image the Pod template asks for, so it no longer notices an image replaced after admission. [6193](https://github.com/nginx/nginx-gateway-fabric/pull/6193). Thanks to [somaz94](https://github.com/somaz94).
- Fetch NIM Bundle by compiler version. [6188](https://github.com/nginx/nginx-gateway-fabric/pull/6188)
- Fix routes with a Gateway parentRef and no sectionName being dropped when an attached ListenerSet reuses a Gateway listener name. [6237](https://github.com/nginx/nginx-gateway-fabric/pull/6237). Thanks to [locker95](https://github.com/locker95).

DEPENDENCIES:

- Support Gateway API v1.7.0. [6191](https://github.com/nginx/nginx-gateway-fabric/pull/6191)
- Update NGINX OSS to 1.31.9
- Update NGINX Plus to R37.3
- Update NGINX Agent to v3.12.4
- Update F5 WAF on NGINX to 5.16.2

HELM CHART:

- The version of the Helm chart is now 2.9.0
- The `gateways` Helm value and its `spec.listeners` now accept a map keyed by name as well as a list. Maps are deep-merged by Helm, so a values file can override a single gateway or listener field without re-declaring the whole list. Existing list-form values are unaffected. [6002](https://github.com/nginx/nginx-gateway-fabric/pull/6002). Thanks to [owaisaamir](https://github.com/owaisaamir).
- Add the `nginxGateway.watchSecretLabelSelector` Helm value to restrict which Secrets the control plane watches by label. [6179](https://github.com/nginx/nginx-gateway-fabric/pull/6179). Thanks to [dollarsmoney](https://github.com/dollarsmoney).

UPGRADE:

- Gateway API has been updated to v1.7.0. Ensure you upgrade to this version before upgrading NGINX Gateway Fabric. See the BREAKING CHANGES section for APIs that have changed.

COMPATIBILITY:

- Gateway API version: `1.7.0`
- Gateway API Inference Extension version: `1.6.2`
- NGINX version: `1.31.9`
- NGINX Plus version: `R37.3`
- F5 WAF on NGINX version: `5.16.2`
- NGINX Agent version: `v3.12.4`
- Kubernetes version: `1.32+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.9.0`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.9.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.9.0`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.9.0`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.7.0`

## Release 2.8.1

_November 3, 2026_

DEPENDENCIES:

- Update NGINX Agent to v3.12.3
- Update F5 WAF on NGINX to 5.16.1
- Update Go compiler version to 1.27.3

HELM CHART:

- The version of the Helm chart is now 2.8.1

COMPATIBILITY:

- Gateway API version: `1.6.3`
- Gateway API Inference Extension version: `1.6.2`
- NGINX version: `1.31.7`
- NGINX Plus version: `R37.2`
- F5 WAF on NGINX version: `5.16.1`
- NGINX Agent version: `v3.12.3`
- Kubernetes version: `1.32+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.8.1`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.8.1`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.8.1`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.8.1`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.6.1`

## Release 2.8.0

_October 14, 2026_

UPGRADE:

- Removed deprecated support for secrets of type `nginx.org/htpasswd` in AuthenticationFilter. Please use `Opaque` secrets with the `auth` key instead. [5808](https://github.com/nginx/nginx-gateway-fabric/pull/5808). Thanks to [devaniketh](https://github.com/devaniketh).

FEATURES:

- Add support for active (NGINX Plus only) and passive health checks. [6000](https://github.com/nginx/nginx-gateway-fabric/pull/6000).
- Adds AccessPolicy, which lets users configure allow and deny lists to control incoming traffic to the Gateway by client IP address or CIDR range. [6063](https://github.com/nginx/nginx-gateway-fabric/pull/6063).
- Added cookie-based session persistence support for OSS deployments. Warning: the HTTPRoute Session Persistence API is deprecated and will be replaced in a future release by a new API in the Backend resource. [6028](https://github.com/nginx/nginx-gateway-fabric/pull/6028).
- Inference Extension: Add support for TLS validation between NGINX and the llm-d Router EndpointPicker (EPP) Service via BackendTLSPolicy. NGINX validates the EndpointPicker server certificate against the trusted CA certificate specified in the policy. When an InferencePool references an EndpointPicker without an attached BackendTLSPolicy, TLS remains active but certificate verification is skipped and a warning status condition is posted to the associated HTTPRoute. [5980](https://github.com/nginx/nginx-gateway-fabric/pull/5980).
- Support configuring access log destinations (file and syslog) in `NginxProxy` via `spec.logging.accessLog.destination`. [5765](https://github.com/nginx/nginx-gateway-fabric/pull/5765).
- Adds a `--watch-secret-label-selector` flag to the control plane, allowing users to filter which secrets are watched. This helps mitigate OOMKill errors in environments with a large number of unrelated secrets. [5946](https://github.com/nginx/nginx-gateway-fabric/pull/5946).
- Increments default zone size for upstreams to 2MB for NGINX Plus users. [5859](https://github.com/nginx/nginx-gateway-fabric/pull/5859).

BUG FIXES:

- Fix Kubernetes informer watches reconnecting every 10 seconds due to a client-wide REST config timeout. [5814](https://github.com/nginx/nginx-gateway-fabric/pull/5814). Thanks to [akshar27](https://github.com/akshar27).
- Fixed a control plane panic when a BackendTLSPolicy set an empty `caCertificateRefs` list together with `wellKnownCACertificates`. [5953](https://github.com/nginx/nginx-gateway-fabric/pull/5953). Thanks to [somaz94](https://github.com/somaz94).
- Sort resolved endpoints by address and port to ensure deterministic NGINX upstream configuration and prevent spurious reloads. [5805](https://github.com/nginx/nginx-gateway-fabric/pull/5805). Thanks to [devaniketh](https://github.com/devaniketh).
- Fixed waf-config-mgr container logging constant "Error with config_set.json" errors on startup when WAF is enabled and no WafPolicy has been loaded yet. [5863](https://github.com/nginx/nginx-gateway-fabric/pull/5863). Thanks to [divyanshu1810](https://github.com/divyanshu1810).
- Ensure that config is rebuilt when EndpointSlice is deleted. [5968](https://github.com/nginx/nginx-gateway-fabric/pull/5968).
- Fixes an issue where control plane was sending config updates to data plane even when the version was mismatched causing intermittent failures during upgrades. [5927](https://github.com/nginx/nginx-gateway-fabric/pull/5927).
- Do not unconditionally set `loadBalancerClass` on the Gateway Service, fixing an issue where load balancers in front of NGINX could not manage the Gateway Service when `Gateway.spec.addresses` are defined. An existing `loadBalancerClass` on the Gateway Service, whether set by an earlier version of NGINX Gateway Fabric or by another controller, is kept, because Kubernetes does not allow it to be changed in place. To have another load balancer manage a Service upgraded from 2.7 (for example, after removing `Gateway.spec.addresses`), delete the Gateway Service so it is recreated without a class. The recreated Service gets a new ClusterIP and NodePorts. [5971](https://github.com/nginx/nginx-gateway-fabric/pull/5971).
- Fixed missing request path in requests sent to the Endpoint Picker, which could cause incorrect responses. [5995](https://github.com/nginx/nginx-gateway-fabric/pull/5995).
- Ensure correct Connection headers are set for NGINX default keepalive. [6010](https://github.com/nginx/nginx-gateway-fabric/pull/6010).
- Clear stale status from resources that are no longer handled by the controller, including Gateway API routes and policies, NGF policies, filters, external load balancers, and listener sets, preventing outdated controller-owned status from remaining on orphaned resources. [5978](https://github.com/nginx/nginx-gateway-fabric/pull/5978).
- Inference: Forward EPP response headers to upstreams; requires a SnippetsFilter configured by the user to define the specific headers. [6065](https://github.com/nginx/nginx-gateway-fabric/pull/6065).
- Harden validation for Auth realm and WAF security logs fields.
- Fix issue where agent gRPC connection to the control plane could be spoofed.

HELM CHART:

- The version of the Helm chart is now 2.8.0
- Add an optional ServiceMonitor resource for the control plane and data plane. The data plane ServiceMonitor scrapes NGINX metrics through a separate headless ClusterIP Service, so metrics are never exposed on the Gateway's LoadBalancer or NodePort Service. [5776](https://github.com/nginx/nginx-gateway-fabric/pull/5776).
- Expose PodDisruptionBudget for NGINX data plane deployments via helm values [5964](https://github.com/nginx/nginx-gateway-fabric/pull/5964). Thanks to [owaisaamir](https://github.com/owaisaamir).

COMPATIBILITY:

- Gateway API version: `1.6.3`
- Gateway API Inference Extension version: `1.6.2`
- NGINX version: `1.31.7`
- NGINX Plus version: `R37.2`
- F5 WAF on NGINX version: `5.16.0`
- NGINX Agent version: `v3.12.2`
- Kubernetes version: `1.32+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.8.0`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.8.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.8.0`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.8.0`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.6.0`

## Release 2.7.2

_September 16, 2026_

DEPENDENCIES:

- Update NGINX Plus to 37.1.1.2

HELM CHART:

- The version of the Helm chart is now 2.7.2

COMPATIBILITY:

- Gateway API version: `1.6.1`
- Gateway API Inference Extension version: `1.6.0`
- NGINX version: `1.31.6`
- NGINX Plus version: `R37.1`
- F5 WAF on NGINX version: `5.15.0`
- NGINX Agent version: `v3.12.0`
- Kubernetes version: `1.32+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.7.2`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.7.2`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.7.2`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.7.2`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.5.2`

## Release 2.7.1

_September 15, 2026_

DEPRECATION:

- Service ExternalIPs are deprecated in [Kubernetes v1.36](https://kubernetes.io/blog/2026/05/14/kubernetes-v1-36-deprecation-and-removal-of-service-externalips/), and will be removed in a future release. If you rely on ExternalIPs being set via Gateway.Spec.Addresses, please develop a migration strategy to ensure a smooth transition when this field is no longer supported.

BUG FIXES:

- Restore support for ExternalIPs. The field will be supported until Kubernetes [removes it](https://kubernetes.io/blog/2026/05/14/kubernetes-v1-36-deprecation-and-removal-of-service-externalips/). [5896](https://github.com/nginx/nginx-gateway-fabric/pull/5896)
- Fix an issue where NGINX pods would crash-loop with a read-only file system error when `caSecretName` or `clientSSLSecretName` was set for NGINX Plus usage reporting during pod startup. [5877](https://github.com/nginx/nginx-gateway-fabric/pull/5877)
- Fix issue where WAF security log bundle could not be found if used across multiple Gateways. [5895](https://github.com/nginx/nginx-gateway-fabric/pull/5895)
- Fix an issue where data-plane pods failed to recover after init container re-execution when Telemetry or WAF was enabled. [5858](https://github.com/nginx/nginx-gateway-fabric/pull/5858). Thanks to [devaniketh](https://github.com/devaniketh).
- Create CertBundles for Opaque secrets with ca.crt key. [5913](https://github.com/nginx/nginx-gateway-fabric/pull/5913)

HELM CHART:

- The version of the Helm chart is now 2.7.1
- Fix NGINX Service patches rendering in Helm chart. [5857](https://github.com/nginx/nginx-gateway-fabric/pull/5857). Thanks to [devaniketh](https://github.com/devaniketh).

DEPENDENCIES:

- NGINX OSS version is updated to 1.31.6. [5921](github.com/nginx/nginx-gateway-fabric/pull/5921)

COMPATIBILITY:

- Gateway API version: `1.6.1`
- Gateway API Inference Extension version: `1.6.0`
- NGINX version: `1.31.6`
- NGINX Plus version: `R37.1`
- F5 WAF on NGINX version: `5.15.0`
- NGINX Agent version: `v3.12.0`
- Kubernetes version: `1.32+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.7.1`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.7.1`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.7.1`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.7.1`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.5.1`

## Release 2.7.0

_September 2, 2026_

DEPRECATION:

- Service ExternalIPs are deprecated in [Kubernetes v1.36](https://kubernetes.io/blog/2026/05/14/kubernetes-v1-36-deprecation-and-removal-of-service-externalips/), and will be removed in a future release. If you rely on ExternalIPs being set via Gateway.Spec.Addresses, please develop a migration strategy to ensure a smooth transition when this field is no longer supported.

FEATURES:

- Add support for F5 Policy Lifecycle Manager as a policy bundle source for F5 WAF, providing a Kubernetes native, in cluster compilation using APPolicy and APLogConf CRDs. [5405](https://github.com/nginx/nginx-gateway-fabric/pull/5405)
- Integration with F5 AI Guardrails to scan and protect LLM traffic. [5697](https://github.com/nginx/nginx-gateway-fabric/pull/5697).
- Add the ExternalLoadBalancer CRD, letting you front a Gateway with an external load balancer. The first supported integration provisions an F5 BIG-IP as that load balancer through F5 Container Ingress Services. [5668](https://github.com/nginx/nginx-gateway-fabric/pull/5668).
- Add support for External Authentication using [HTTPExternalAuthFilter](https://gateway-api.sigs.k8s.io/reference/spec/#httpexternalauthfilter) for HTTPRoutes. [5145](https://github.com/nginx/nginx-gateway-fabric/pull/5145).
- Support Gateway API v1.6.1. [5569](https://github.com/nginx/nginx-gateway-fabric/pull/5569).
- Support v1 TCPRoute and UDPRoute. [5604](https://github.com/nginx/nginx-gateway-fabric/pull/5604).
- Allow for disabling default X-Forwarded headers. [5288](https://github.com/nginx/nginx-gateway-fabric/pull/5288).
- Support Terminate mode for TLSRoutes. [5287](https://github.com/nginx/nginx-gateway-fabric/pull/5287).
- Added HTTP response compression (gzip) support to the NginxProxy CRD via a new `spec.compression` field, allowing declarative configuration of NGINX gzip settings including compression level, minimum response length, MIME types, buffer size, proxied conditions, and Vary header. [5064](https://github.com/nginx/nginx-gateway-fabric/pull/5064). Thanks to [oyiz-michael](https://github.com/oyiz-michael).
- Adds support for configuring `error_log` output in JSON format for NGINX Plus. When no custom `access_log` is defined, the default `access_log` is converted to JSON automatically. Custom `access_log` configurations are left unchanged. [5302](https://github.com/nginx/nginx-gateway-fabric/pull/5302).
- Add support for upstream HTTP/2 via appProtocol being set to kubernetes.io/h2c on a Service. [5308](https://github.com/nginx/nginx-gateway-fabric/pull/5308).
- Adds configurable TLS domain suffix support for mutual TLS between the control plane and data plane. [5380](https://github.com/nginx/nginx-gateway-fabric/pull/5380).
- "least_time" load balancing method is now available for NGINX OSS users. [5381](https://github.com/nginx/nginx-gateway-fabric/pull/5381). Thanks to [yogarajalakshmi-s](https://github.com/yogarajalakshmi-s).
- Add Claim validation to JWT and OIDC AuthenticationFilters. [5387](https://github.com/nginx/nginx-gateway-fabric/pull/5387) and [5484](https://github.com/nginx/nginx-gateway-fabric/pull/).
- Add the GEP-713 Programmed status condition to ClientSettingsPolicy, UpstreamSettingsPolicy, ObservabilityPolicy, ProxySettingsPolicy, RateLimitPolicy, and SnippetsPolicy. [5392](https://github.com/nginx/nginx-gateway-fabric/pull/5392). Thanks to [somaz94](https://github.com/somaz94).
- Added `useClusterIP` field to `UpstreamSettingsPolicy`. When enabled, NGINX routes to the Service ClusterIP instead of individual Pod IPs, enabling compatibility with service meshes (Linkerd, Istio) and F5 BIG-IP/CIS integration patterns. [5280](https://github.com/nginx/nginx-gateway-fabric/pull/5280). Thanks to [oyiz-michael](https://github.com/oyiz-michael).
- Add `useClusterIP` to the NginxProxy resource to globally route upstream traffic to a Service's ClusterIP instead of individual Pod IPs. [5557](https://github.com/nginx/nginx-gateway-fabric/pull/5557). Thanks to [SidharathBansal](https://github.com/SidharathBansal).
- Add configurable `workerRlimitNofile` to the NginxProxy API, and support `ssl_session_cache`, `ssl_session_timeout`, and `ssl_ecdh_curve` per listener via Gateway Listener TLS options. [5534](https://github.com/nginx/nginx-gateway-fabric/pull/5534). Thanks to [SidharathBansal](https://github.com/SidharathBansal).
- Added auto IP family detection for the LoadBalancer Service. NginxProxy `ipFamily` now defaults to "auto", which detects the cluster's IP family at startup instead of always using PreferDualStack. [5530](https://github.com/nginx/nginx-gateway-fabric/pull/5530). Thanks to [tanayarun](https://github.com/tanayarun).
- Add native support for `client_body_buffer_size` to the ClientSettingsPolicy. [5700](https://github.com/nginx/nginx-gateway-fabric/pull/5700).
- Support sending WAF Security Telemetry to NGINX Instance Manager. [5751](https://github.com/nginx/nginx-gateway-fabric/pull/5751).
- Support configurable leader lease timeouts. [5761](https://github.com/nginx/nginx-gateway-fabric/pull/5761).
- Add supports for specifying podDisruptionBudget for control plane and data plane. [5370](https://github.com/nginx/nginx-gateway-fabric/pull/5370).
- Add `workerProcesses` field to the NginxProxy API to control the number of NGINX worker processes. [5519](https://github.com/nginx/nginx-gateway-fabric/pull/5519). Thanks to [SidharathBansal](https://github.com/SidharathBansal).

BUG FIXES:

- Service field externalIPs is being deprecated. When Gateway.Spec.Addresses is set, the LoadBalancer service field status.loadBalancer.ingress will be used instead. [5294](https://github.com/nginx/nginx-gateway-fabric/pull/5294).
- Set memory usage limits on NGINX Agent process to resolve increasing memory consumption on long lived instances. [5349](https://github.com/nginx/nginx-gateway-fabric/pull/5349).
- Fixed non-deterministic NGINX config output (stream upstreams, L4 servers, and add-header maps) that could cause spurious reloads. [5486](https://github.com/nginx/nginx-gateway-fabric/pull/5486). Thanks to [ItsVigneshMurugan](https://github.com/ItsVigneshMurugan).
- Add fix to InferencePool failureMode so FailClose is honored correctly. [5494](https://github.com/nginx/nginx-gateway-fabric/pull/5494).
- Restore support for hostname-type addresses in NginxProxy dnsResolver (regression from v2.2.1). NGINX now receives the hostname unchanged in the `resolver` directive instead of a silent drop that produced an invalid config. [5531](https://github.com/nginx/nginx-gateway-fabric/pull/5531). Thanks to [mzimry](https://github.com/mzimry).
- Fixed Gateway status to report Accepted=False when infrastructure.parametersRef references an unsupported or invalid resource, conforming to the Gateway API specification. [5601](https://github.com/nginx/nginx-gateway-fabric/pull/5601).
- Omit 0-weighted backends from stream (UDP/TCP) maps to prevent nginx reload failures. [5601](https://github.com/nginx/nginx-gateway-fabric/pull/5601).
- Fixed a panic that could occur during NGINX resource name generation when a GatewayClass name exceeds 53 characters. [5599](https://github.com/nginx/nginx-gateway-fabric/pull/5599).
- Fixed a panic that could occur during route processing when a namespace is deleted while routes referencing it are being reconciled. [5599](https://github.com/nginx/nginx-gateway-fabric/pull/5599).
- Fixed an issue where a GRPCRoute with multiple matches could produce incorrect NGINX path configuration when a method match is followed by a headers-only match, causing the second match to incorrectly inherit the path of the first. [5599](https://github.com/nginx/nginx-gateway-fabric/pull/5599).
- Fixed an issue where a BackendTLSPolicy could incorrectly be applied to a Service backend if a non-Service resource (e.g. ConfigMap) with the same name existed as a targetRef in the policy. [5599](https://github.com/nginx/nginx-gateway-fabric/pull/5599).
- Fixed an issue where an OIDC authentication filter shared by routes on both HTTP and HTTPS listeners would be marked globally invalid, causing the HTTPS routes to be unnecessarily rejected. Only the non-HTTPS routes are now affected. [5599](https://github.com/nginx/nginx-gateway-fabric/pull/5599).
- Prevent an additional data plane rollout after restarting an NGF-managed workload. [5628](https://github.com/nginx/nginx-gateway-fabric/pull/5628). Thanks to [theoilie](https://github.com/theoilie).
- Detect conflicting route-attached policies when routes have partially overlapping hostname sets. [5605](https://github.com/nginx/nginx-gateway-fabric/pull/5605). Thanks to [floze-the-genius](https://github.com/floze-the-genius).
- Honor securityContext.capabilities.drop in WAF container and always run as non-root user. [5630](https://github.com/nginx/nginx-gateway-fabric/pull/5630).
- Fix owner reference and error handling on headless Services created for InferencePools. [5631](https://github.com/nginx/nginx-gateway-fabric/pull/5631).
- Prevent user-supplied Gateway `infrastructure.labels`/`infrastructure.annotations` from overwriting NGF-managed labels on generated resources. [5631](https://github.com/nginx/nginx-gateway-fabric/pull/5631).
- Fix HorizontalPodAutoscaler and ServiceAccount reconciliation overwriting existing annotations instead of merging them. [5631](https://github.com/nginx/nginx-gateway-fabric/pull/5631).
- Add validation and path escaping to NIM log profile URL. [5633](https://github.com/nginx/nginx-gateway-fabric/pull/5633).
- Correctly resolve auth secrets for WAF Policies. [5646](https://github.com/nginx/nginx-gateway-fabric/pull/5646).
- Fixed a race where stopping or restarting a WAF poller could leave stale bundle data or a stale poll error behind in the manager if a poll was in flight during teardown. [5687](https://github.com/nginx/nginx-gateway-fabric/pull/5687). Thanks to [locker95](https://github.com/locker95).
- Fix an issue where ExternalName Service updates were not propagated to the NGINX configuration. [5762](https://github.com/nginx/nginx-gateway-fabric/pull/5762).
- Generate unique policy and log conf bundles. [5651](https://github.com/nginx/nginx-gateway-fabric/pull/5651).

HELM CHART:

- The version of the Helm chart is now 2.7.0
- Added `nginxGateway.serviceAccount.automountServiceAccountToken` and `certGenerator.automountServiceAccountToken` Helm values to allow disabling automatic service account token mounting. Added `certGenerator.extraVolumes` and `certGenerator.extraVolumeMounts` to support custom volume mounts in the cert-generator Job. [5242](https://github.com/nginx/nginx-gateway-fabric/pull/5242). Thanks to [dap0am](https://github.com/dap0am).
- Fix Prometheus scraping on the control plane by exposing metrics port on the Service when `nginxGateway.metrics.enable` is true. [5326](https://github.com/nginx/nginx-gateway-fabric/pull/5326). Thanks to [Alja9](https://github.com/Alja9).
- Support configuring `allowedListeners` on Gateways in the Helm chart. [5553](https://github.com/nginx/nginx-gateway-fabric/pull/5553). Thanks to [sgavrylenko](https://github.com/sgavrylenko).
- Add missing nameOverride/fullnameOverride in values. [5383](https://github.com/nginx/nginx-gateway-fabric/pull/5383). Thanks to [Alja9](https://github.com/Alja9).
- Add `helm.sh/hook-delete-policy` and `pre-upgrade` scope to cert-generator RBAC hook resources so Helm cleans them up after each install/upgrade. Removes orphan `ServiceAccount`/`Role`/`RoleBinding`/`SecurityContextConstraints` resources that left ArgoCD Applications in `Degraded` state. [5663](https://github.com/nginx/nginx-gateway-fabric/pull/5663).

DEPENDENCIES:

- Support Gateway API v1.6.1. [5569](https://github.com/nginx/nginx-gateway-fabric/pull/5569).

UPGRADE:

- Gateway API has been updated to 1.6.1. TCPRoute and UDPRoute have been promoted to the standard channel v1. Ensure that this version of the Gateway API is installed before upgrading NGINX Gateway Fabric.
- Removes references to idleTimeout field in HTTPRoute sessionPersistence spec as it is removed from the Gateway API in version 1.6. [5556](https://github.com/nginx/nginx-gateway-fabric/pull/5556).

COMPATIBILITY:

- Gateway API version: `1.6.1`
- Gateway API Inference Extension version: `1.6.0`
- NGINX version: `1.31.4`
- NGINX Plus version: `R37.1`
- F5 WAF on NGINX version: `5.15.0`
- NGINX Agent version: `v3.11.4`
- Kubernetes version: `1.32+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.7.0`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.7.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.7.0`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.7.0`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.5.0`

## Release 2.6.8

_September 2, 2026_

BUG FIXES:

- Add additional validation to OIDC auth fields [5823](https://github.com/nginx/nginx-gateway-fabric/pull/5823)

HELM CHART:

- The version of the Helm chart is now 2.6.8

COMPATIBILITY:

- Gateway API version: `1.5.1`
- Gateway API Inference Extension version: `1.5.0`
- NGINX version: `1.31.3`
- NGINX Plus version: `R37.0`
- F5 WAF on NGINX version: `5.13.2`
- NGINX Agent version: `v3.11.2`
- Kubernetes version: `1.31+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.6.8`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.6.8`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.6.8`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.6.8`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.4.8`

## Release 2.6.7

_July 15, 2026_

DEPENDENCIES:

- Update NGINX OSS to 1.31.3 [5580](https://github.com/nginx/nginx-gateway-fabric/pull/5580).

HELM CHART:

- The version of the Helm chart is now 2.6.7

COMPATIBILITY:

- Gateway API version: `1.5.1`
- Gateway API Inference Extension version: `1.5.0`
- NGINX version: `1.31.3`
- NGINX Plus version: `R37.0`
- F5 WAF on NGINX version: `5.13.2`
- NGINX Agent version: `v3.11.2`
- Kubernetes version: `1.31+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.6.7`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.6.7`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.6.7`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.6.7`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.4.7`

## Release 2.6.6

_June 26, 2026_

DEPENDENCIES:

- F5 WAF on NGINX to 5.13.2 [5505](https://github.com/nginx/nginx-gateway-fabric/pull/5505)
- NGINX Agent to 3.11.2 [5510](https://github.com/nginx/nginx-gateway-fabric/pull/5510)

BUG FIXES:

- Change gRPC error code from NotFound to Internal for connection or deployment not found errors [5502](https://github.com/nginx/nginx-gateway-fabric/pull/5502)
- Fix agent startup race condition when waf is enabled [5513](https://github.com/nginx/nginx-gateway-fabric/pull/5513)
- Sort map-derived NGINX config for deterministic output [5511](https://github.com/nginx/nginx-gateway-fabric/pull/5511). Thanks to [ItsVigneshMurugan](https://github.com/ItsVigneshMurugan)

HELM CHART:

- The version of the Helm chart is now 2.6.6

COMPATIBILITY:

- Gateway API version: `1.5.1`
- Gateway API Inference Extension version: `1.5.0`
- NGINX version: `1.31.2`
- NGINX Plus version: `R37.0`
- F5 WAF on NGINX version: `5.13.2`
- NGINX Agent version: `v3.11.2`
- Kubernetes version: `1.31+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.6.6`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.6.6`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.6.6`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.6.6`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.4.6`

## Release 2.6.5

_June 17, 2026_

DEPENDENCIES:

- Update NGINX OSS to 1.31.2 [5472](https://github.com/nginx/nginx-gateway-fabric/pull/5472).

HELM CHART:

- The version of the Helm chart is now 2.6.5

COMPATIBILITY:

- Gateway API version: `1.5.1`
- Gateway API Inference Extension version: `1.5.0`
- NGINX version: `1.31.2`
- NGINX Plus version: `R37.0`
- F5 WAF on NGINX version: `5.13.1`
- NGINX Agent version: `v3.11.1`
- Kubernetes version: `1.31+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.6.5`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.6.5`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.6.5`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.6.5`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.4.5`

## Release 2.6.4

_June 17, 2026_

SECURITY:

- Extend validation for OIDC extra args in AuthenticationFilter and Server Tokens in NginxProxy [5467](https://github.com/nginx/nginx-gateway-fabric/pull/5467). This addresses [CVE-2026-11311](https://my.f5.com/manage/s/article/K000161611)
- Extend validation for Access Log Format in NginxProxy [5467](https://github.com/nginx/nginx-gateway-fabric/pull/5467). This addresses [CVE-2026-50107](https://my.f5.com/manage/s/article/K000161785)
- Fix GRPCRoute BackendRef filter panic [5467](https://github.com/nginx/nginx-gateway-fabric/pull/5467). This addresses [CVE-2026-32682](https://my.f5.com/manage/s/article/K000161786)

BUG FIXES:

- Fixes a bug where live gateway resources were incorrectly deleted after leader failover, causing traffic disruption. [5451](https://github.com/nginx/nginx-gateway-fabric/pull/5451)

HELM CHART:

- The version of the Helm chart is now 2.6.4

COMPATIBILITY:

- Gateway API version: `1.5.1`
- Gateway API Inference Extension version: `1.5.0`
- NGINX version: `1.31.1`
- NGINX Plus version: `R37.0`
- F5 WAF on NGINX version: `5.13.1`
- NGINX Agent version: `v3.11.1`
- Kubernetes version: `1.31+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.6.4`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.6.4`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.6.4`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.6.4`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.4.4`

## Release 2.6.3

_May 29, 2026_

BUG FIXES:

- Fixed an issue where the NGINX Agent loses its mTLS connection to the control plane after the certificates are overwritten with a new CA and cannot reconnect. [5344](https://github.com/nginx/nginx-gateway-fabric/pull/5344)
- Fixed an issue where some policies, SnippetsFilters, and validation were being skipped for routes attached to a Gateway via ListenerSet. [5353](https://github.com/nginx/nginx-gateway-fabric/pull/5353)
- Fixed an issue where policies were reporting a false TargetConflict when unrelated routes in other namespaces share a hostname and path with each other. [5359](https://github.com/nginx/nginx-gateway-fabric/pull/5359)
- Fixed an issue where ListenerSet listener ports were not being exposed on the provisioned NGINX Service and container. [5360](https://github.com/nginx/nginx-gateway-fabric/pull/5360)

HELM CHART:

- The version of the Helm chart is now 2.6.3

KNOWN ISSUES:

- New upstream 110 error against stale IP after 2.6.1. [5330](https://github.com/nginx/nginx-gateway-fabric/issues/5330)
- Corrupted gRPC subscriber streams. [5348](https://github.com/nginx/nginx-gateway-fabric/issues/5348)

COMPATIBILITY:

- Gateway API version: `1.5.1`
- Gateway API Inference Extension version: `1.5.0`
- NGINX version: `1.31.1`
- NGINX Plus version: `R37.0`
- F5 WAF on NGINX version: `5.13.1`
- NGINX Agent version: `v3.10.3`
- Kubernetes version: `1.31+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.6.3`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.6.3`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.6.3`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.6.3`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.4.3`

## Release 2.6.2

_May 22, 2026_

BUG FIXES:

- Fix CVE-2026-9256 by updating NGINX to v1.31.1 and NGINX Plus to R37.0.1. Additionally, updates F5 WAF to 5.13.1. [5318](https://github.com/nginx/nginx-gateway-fabric/pull/5318)

HELM CHART:

- The version of the Helm chart is now 2.6.2

COMPATIBILITY:

- Gateway API version: `1.5.1`
- Gateway API Inference Extension version: `1.5.0`
- NGINX version: `1.31.1`
- NGINX Plus version: `R37.0`
- F5 WAF on NGINX version: `5.13.1`
- NGINX Agent version: `v3.10.1`
- Kubernetes version: `1.31+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.6.2`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.6.2`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.6.2`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.6.2`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.4.2`

## Release 2.6.1

_May 20, 2026_

BUG FIXES:

- Fix an issue where "AllowPrivilegeEscalation: false" was inadvertently removed from the NGINX and init containers' security contexts. [5277](https://github.com/nginx/nginx-gateway-fabric/pull/5277)
- Update the NGINX Agent version to v3.10.1, NGINX to v1.31.0, NGINX Plus to R37.0 and F5 WAF to 5.13.0. [5289](https://github.com/nginx/nginx-gateway-fabric/pull/5289)

HELM CHART:

- The version of the Helm chart is now 2.6.1

COMPATIBILITY:

- Gateway API version: `1.5.1`
- Gateway API Inference Extension version: `1.5.0`
- NGINX version: `1.31.0`
- NGINX Plus version: `R37.0`
- F5 WAF on NGINX version: `5.13.0`
- NGINX Agent version: `v3.10.1`
- Kubernetes version: `1.31+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.6.1`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.6.1`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.6.1`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.6.1`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.4.1`

## Release 2.6.0

_May 7, 2026_

FEATURES:

- Add support for F5 WAF for NGINX using references to externally compiled WAF policy bundles. [5215](https://github.com/nginx/nginx-gateway-fabric/pull/5215)
- Add support for ListenerSet Gateway API resource so application developers can define their own set of listeners and manage their own application certificates. [5208](https://github.com/nginx/nginx-gateway-fabric/pull/5208)
- Support client verification at the Gateway with FrontendTLS [5127](https://github.com/nginx/nginx-gateway-fabric/pull/5127)
- Support multiple TLS certificates per HTTPS Listener. [5037](https://github.com/nginx/nginx-gateway-fabric/pull/5037)
- Adds `keepAlive.minTimeout` field to ClientSettingsPolicy API for configuring the `keepalive_min_timeout` directive. [5040](https://github.com/nginx/nginx-gateway-fabric/pull/5040)
- Extend ProxySettingsPolicy to support proxy timeouts for connect, read and send. [5165](https://github.com/nginx/nginx-gateway-fabric/pull/5165)
- Allows specifying NGINX variables in RequestHeaderModifier and ResponseHeaderModifier filters along with allowing the use of colon and dollar sign in RegularExpression path match for headers and query params. [5008](https://github.com/nginx/nginx-gateway-fabric/pull/5008)
- When using a BackendTLSPolicy, the proxy_ssl_verify_depth is now set to 4, enabling intermediate cert chain validation. [5174](https://github.com/nginx/nginx-gateway-fabric/pull/5174)

BUG FIXES:

- Fixes an issue where CORS preflight was bypassed when used with URLRewrite. [5194](https://github.com/nginx/nginx-gateway-fabric/pull/5194)
- Fix an issue where an InferencePool would not be processed if added after the HTTPRoute that referenced it. [5207](https://github.com/nginx/nginx-gateway-fabric/pull/5207)
- Fix issue where rewrite would fail if path had a `$` character in it. [5122](https://github.com/nginx/nginx-gateway-fabric/pull/5122)
- Ensure controller max gRPC message size matches agent max message size. [5161](https://github.com/nginx/nginx-gateway-fabric/pull/5161)
- Fix issue where NGF errors trying to update the status of a gateway that has a listener with an invalid protocol. [5216](https://github.com/nginx/nginx-gateway-fabric/pull/5216)

HELM CHART:

- The version of the Helm chart is now 2.6.0
- Added `extraObjects` support to the Helm chart. Users can now specify a list of raw Kubernetes manifest strings under `extraObjects` in their values file to deploy additional resources alongside the chart. [5011](https://github.com/nginx/nginx-gateway-fabric/pull/5011). Thanks to [sinux-l5d](https://github.com/sinux-l5d).
- Add additional controller Readiness Probe options in helm chart. [5200](https://github.com/nginx/nginx-gateway-fabric/pull/5200)

COMPATIBILITY:

- Gateway API version: `1.5.1`
- Gateway API Inference Extension version: `1.5.0`
- NGINX version: `1.30.0`
- NGINX Plus version: `R36`
- F5 WAF on NGINX version: `5.12.1`
- NGINX Agent version: `v3.9.1`
- Kubernetes version: `1.31+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.6.0`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.6.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.6.0`
- Data plane with NGINX Plus and F5 WAF: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf:2.6.0`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.4.0`

## Release 2.5.1

_April 8, 2026_

BUG FIXES:

- Increased map_hash_bucket_size and server_names_hash_bucket_size in the http context to fix config failures with very long hostnames. [5034](https://github.com/nginx/nginx-gateway-fabric/pull/5034)
- Fix a timing issue with communication between the controller and NGINX Pods which could lead to deadlocking and the controller no longer sending NGINX configuration. [4978](https://github.com/nginx/nginx-gateway-fabric/pull/4978)
- Resolved Agent and Plus communication rate limiting by moving gateway-level RateLimitPolicy directives from HTTP context to server context. [4993](https://github.com/nginx/nginx-gateway-fabric/pull/4993)
- Fixed an issue where TCPRoute and UDPRoute attached to the same Gateway port (e.g., port 53 for DNS) would cause both routes to fail. TCP and UDP listeners on the same port are now correctly supported. [5016](https://github.com/nginx/nginx-gateway-fabric/pull/5016) Thanks to [oyiz-michael](https://github.com/oyiz-michael).
- Fix an issue where DaemonSet settings would be ignored on an NginxProxy attached to a Gateway if there is an NginxProxy attached to the GatewayClass that sets Deployment settings. [5058](https://github.com/nginx/nginx-gateway-fabric/pull/5058)
- Fix an issue where dual-stack Services were incorrectly rejected during IP family validation when a single-stack `NginxProxy` was configured, even if the required IP family was present in the Service's list. [5052](https://github.com/nginx/nginx-gateway-fabric/pull/5052)
- Fix an issue where the NGINX One Console dataplane key was not being picked up by the controller. [5072](https://github.com/nginx/nginx-gateway-fabric/pull/5072)
- Fix an issue where CORS would not work when attached to an HTTPS Listener, causing invalid NGINX config. [5071](https://github.com/nginx/nginx-gateway-fabric/pull/5071)
- Fix an issue where `externalTrafficPolicy: Local` could not be set on a ClusterIP service with externalIPs configured via Gateway `spec.addresses`. The field [externalIPs](https://kubernetes.io/blog/2026/03/30/kubernetes-v1-36-sneak-peek/#deprecation-of-spec-externalips-in-service) for the Service spec will be deprecated and removed completely by Kubernetes v1.43. [5075](https://github.com/nginx/nginx-gateway-fabric/pull/5075)

HELM CHART:

- The version of the Helm chart is now 2.5.1

KNOWN ISSUES:

- Data plane configuration can go stale due to connection issues between control plane and data plane. [4697](https://github.com/nginx/nginx-gateway-fabric/issues/4697), [4068](https://github.com/nginx/nginx-gateway-fabric/issues/4068)

COMPATIBILITY:

- Gateway API version: `1.5.1`
- Gateway API Inference Extension version: `1.4.0`
- NGINX version: `1.29.7`
- NGINX Plus version: `R36`
- NGINX Agent version: `v3.8.0`
- Kubernetes version: `1.31+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.5.1`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.5.1`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.5.1`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.3.1`

## Release 2.5.0

_March 30, 2026_

FEATURES:

- Support Gateway API v1.5. TLSRoute has moved to the standard channel and is now v1. ReferenceGrant has also been promoted to v1. [4839](https://github.com/nginx/nginx-gateway-fabric/pull/4839)
- Add ability to define Cross-Origin Request Sharing (CORS) using the HTTPCORSFilter. [4813](https://github.com/nginx/nginx-gateway-fabric/pull/4813)
- JWT validation support in the AuthenticationFilter for NGINX Plus users. [4975](https://github.com/nginx/nginx-gateway-fabric/pull/4975)
- OpenID Connect (OIDC) support in the AuthenticationFilter for NGINX Plus users. [4944](https://github.com/nginx/nginx-gateway-fabric/pull/4944)
- Extended the readiness probe configuration to enable configuring the health check path and added a toggle to optionally expose the endpoint on the Gateway service for external load balancer health checks. [4673](https://github.com/nginx/nginx-gateway-fabric/pull/4673)
- Adds support to add owner references to all data plane resources. [4684](https://github.com/nginx/nginx-gateway-fabric/pull/4684)
- Adds support for `server_tokens`. Allowed values for NGINX OSS users is "on", "off", "build" and NGINX Plus users can provide custom strings. [4817](https://github.com/nginx/nginx-gateway-fabric/pull/4817)


BUG FIXES:

- Client requests without SNI can now be routed properly as long as an HTTPS Listener without a hostname is defined on the Gateway. Also aligned 421 Misdirected Requests behavior with the Gateway API specifications, adding flexibility to mismatched SNI and Host header values based on the Listener that these requests are intended for. [4878](https://github.com/nginx/nginx-gateway-fabric/pull/4878)
- Reduce controller memory consumption by adjusting what we add to the API cache. [4680](https://github.com/nginx/nginx-gateway-fabric/pull/4680)
- Fix regex location ordering to use descending path length (longest-first) so specific regex patterns match before catch-all patterns. Remove `^~` modifier from prefix locations to allow regex fallthrough. Anchor regex paths with `^` to prevent mid-URI matching. [4764](https://github.com/nginx/nginx-gateway-fabric/pull/4764) Thanks to [sanmeshkakade](https://github.com/sanmeshkakade).
- Fix an issue where Gateways with long names would not get their status set. [4774](https://github.com/nginx/nginx-gateway-fabric/pull/4774)
- Fix a crash that could occur due to concurrent map writes when provisioning NGINX resources. [4830](https://github.com/nginx/nginx-gateway-fabric/pull/4830)
- Fix an issue with false positive wildcard matching with bare domains and wildcard hostnames when determining overlapping hostnames. [4843](https://github.com/nginx/nginx-gateway-fabric/pull/4843)
- Fix a scenario where TargetConflicts prevent policies from attaching to shared Routes for multiple Gateways. [4855](https://github.com/nginx/nginx-gateway-fabric/pull/4855)
- Fix a bug where `$request_uri` was unconditionally appended to `proxy_pass` for all non-gRPC routes, breaking SSI (server-side includes). `$request_uri` is now only appended for internal locations. [4935](https://github.com/nginx/nginx-gateway-fabric/pull/4935) Thanks to [oyiz-michael](https://github.com/oyiz-michael).
- Fix an issue where a policy may incorrectly report a TargetConflict when a route exists with overlapping paths. [4899](https://github.com/nginx/nginx-gateway-fabric/pull/4899)

HELM CHART:

- The version of the Helm chart is now 2.5.0.
- Minimum supported Kubernetes version is now 1.31.
- Helm upgrade now works properly when autoscaling is enabled. [4897](https://github.com/nginx/nginx-gateway-fabric/pull/4897)

UPGRADE:

- Minimum supported Kubernetes version is now 1.31.
- Gateway API has been updated to 1.5.1. TLSRoute has been promoted to the standard channel v1. ReferenceGrants are moved from v1beta1 to v1. Ensure that this version of the Gateway API is installed before upgrading NGINX Gateway Fabric.
- `nginx.org/htpasswd` Secret type for Basic Auth has been deprecated in favor of using an Opaque Secret type.

KNOWN ISSUES:

- Data plane configuration can go stale due to connection issues between control plane and data plane. [4697](https://github.com/nginx/nginx-gateway-fabric/issues/4697), [4068](https://github.com/nginx/nginx-gateway-fabric/issues/4068)
- TCPRoute and UDPRoute on same gateway with same port number causes failure for both. [4945](https://github.com/nginx/nginx-gateway-fabric/issues/4945)
- verifyIPFamily rejects dual-stack and cross-family backend Services. [4959](https://github.com/nginx/nginx-gateway-fabric/issues/4959)

COMPATIBILITY:

- Gateway API version: `1.5.1`
- Gateway API Inference Extension version: `1.4.0`
- NGINX version: `1.29.7`
- NGINX Plus version: `R36`
- NGINX Agent version: `v3.8.0`
- Kubernetes version: `1.31+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.5.0`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.5.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.5.0`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.3.0`

## Release 2.4.2

_February 18, 2026_

DEPENDENCIES:

- Update NGINX Agent to v3.7.1

HELM CHART:

- The version of the Helm chart is now 2.4.2

COMPATIBILITY:

- Gateway API version: `1.4.1`
- Gateway API Inference Extension version: `1.1.0`
- NGINX version: `1.29.5`
- NGINX Plus version: `R36`
- NGINX Agent version: `v3.7.1`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.4.2`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.4.2`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.4.2`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.2.2`

## Release 2.4.1

_February 6, 2026_

BUG FIXES:

- Fix CVE-2026-1642 affecting NGINX OSS and NGINX Plus images.

HELM CHART:

- The version of the Helm chart is now 2.4.1
- Fix and update Helm json validation for `dnsResolver.addresses.value` type back to string.

COMPATIBILITY:

- Gateway API version: `1.4.1`
- Gateway API Inference Extension version: `1.1.0`
- NGINX version: `1.29.5`
- NGINX Plus version: `R36`
- NGINX Agent version: `v3.7.0`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.4.1`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.4.1`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.4.1`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.2.1`

## Release 2.4.0

_January 29, 2026_

FEATURES:

- Add session persistence support for NGINX OSS and NGINX Plus. OSS and Plus users can configure `ip_hash` via `UpstreamSettingsPolicy` to provide client IP–based session affinity, while NGINX Plus users can configure `sessionPersistence` on `HTTPRoute` and `GRPCRoute` rules to enable cookie-based session persistence. Cookie-based session persistence is available only to NGINX Plus users and is currently in experimental mode. [4471](https://github.com/nginx/nginx-gateway-fabric/pull/4471)
- Support Rate Limiting through RateLimitPolicy API. [4633](https://github.com/nginx/nginx-gateway-fabric/pull/4633)
- Allow configuring specific namespaces to watch for resources, instead of watching all namespaces by default. [4606](https://github.com/nginx/nginx-gateway-fabric/pull/4606)
- Allow users to specify `escape` format when customizing the data plane access logs. [4530](https://github.com/nginx/nginx-gateway-fabric/pull/4530). Thanks to [michasHL](https://github.com/michasHL).
- Enables the `keepAlive` directive with a default value of 16 to reduce connection setup overhead. This default can be overridden by an UpstreamSettingsPolicy, or disabled entirely by setting `keepAlive.connections` to 0. [4524](https://github.com/nginx/nginx-gateway-fabric/pull/4524)
- Support for TCPRoute and UDPRoute. [4518](https://github.com/nginx/nginx-gateway-fabric/pull/4518). Thanks to [Skcey](https://github.com/Skcey).
- Support Basic Auth through AuthenticationFilter. [4575](https://github.com/nginx/nginx-gateway-fabric/pull/4575)
- Add CRD discovery for BackendTLSPolicy and experimental CRDs to enable running in clusters with older Gateway API versions installed. [4569](https://github.com/nginx/nginx-gateway-fabric/pull/4569)
- Support for Snippets at the Gateway level through SnippetsPolicy. [4461](https://github.com/nginx/nginx-gateway-fabric/pull/4461). Thanks to [fabian4](https://github.com/fabian4).
- Add ability to configure proxy buffer settings through the new ProxySettingsPolicy API. [4592](https://github.com/nginx/nginx-gateway-fabric/pull/4592)
- Add support for TLS options on Gateway. [4639](https://github.com/nginx/nginx-gateway-fabric/pull/4639)

BUG FIXES:

- Fix an issue where the data plane would restart whenever the control plane restarted. [4555](https://github.com/nginx/nginx-gateway-fabric/pull/4555)
- Write agent collector logs to stdout instead of disk to fix memory consumption issues. [4656](https://github.com/nginx/nginx-gateway-fabric/pull/4656)

HELM CHART:

- The version of the Helm chart is now 2.4.0
- Allow setting priorityClassName on control plane pod. [4356](https://github.com/nginx/nginx-gateway-fabric/pull/4356). Thanks to [starlightromero](https://github.com/starlightromero).
- Add support for the `gatway.spec.tls` field. [4514](https://github.com/nginx/nginx-gateway-fabric/pull/4514). Thanks to [kwentine](https://github.com/kwentine).
- Add support for `gateway.spec.addresses` to Gateway configuration. [4605](https://github.com/nginx/nginx-gateway-fabric/pull/4605) Thanks to [rushikesh-outbound](https://github.com/rushikesh-outbound).
- `nginxGateway.snippetsFilters.enable` value in the Helm chart and `--snippets-filters` flag in Kubernetes manifests has been deprecated in favour of the `nginxGateway.snippets.enable` value and `--snippets` flag. The new `snippets` value and flag will enable both `SnippetsFilter` and `SnippetsPolicy` APIs. View the updated guide on [Snippets](https://docs.nginx.com/nginx-gateway-fabric/traffic-management/snippets/) for more.

MAINTENANCE:

- Refactor unit tests to use `t.Context()` instead of `context.TODO()` or `context.Background()` to prevent potential goroutine leaks. [4355](https://github.com/nginx/nginx-gateway-fabric/pull/4355). Thanks to [richie-king](https://github.com/richie-king).

COMPATIBILITY:

- Gateway API version: `1.4.1`
- Gateway API Inference Extension version: `1.1.0`
- NGINX version: `1.29.4`
- NGINX Plus version: `R36`
- NGINX Agent version: `v3.6.2`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.4.0`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.4.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.4.0`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.2.0`

## Release 2.3.0

_December 18, 2025_

FEATURES:

- Support Gateway API v1.4, moving BackendTLSPolicy from experimental to standard. [4166](https://github.com/nginx/nginx-gateway-fabric/pull/4166)
- Add SupportedFeatures to GatewayClassStatus. [4236](https://github.com/nginx/nginx-gateway-fabric/pull/4236)
- Add ability to configure access log format or turn logging off. [4102](https://github.com/nginx/nginx-gateway-fabric/pull/4102)
- Added support for configuring backend TLS on Gateways to enable secure communication between the gateway and upstream. [3900](https://github.com/nginx/nginx-gateway-fabric/pull/3900)
- Updated validation for pathType RegularExpression to support PCRE-style patterns while remaining RE2-friendly, improving compatibility with other projects. [4450](https://github.com/nginx/nginx-gateway-fabric/pull/4450)
- Add support for multiple InferencePool backends on a Route. [4439](https://github.com/nginx/nginx-gateway-fabric/pull/4439)

BUG FIXES:

- Fix an issue where duplicate status entries could be written on routes. [4250](https://github.com/nginx/nginx-gateway-fabric/pull/4250)
- Removed k8s API access from the NGINX data plane pod. [4368](https://github.com/nginx/nginx-gateway-fabric/pull/4368)
- Fix an issue regarding configuring IPv6 DNS resolvers for ExternalName services. Thanks to [lucasl0st](https://github.com/lucasl0st). [4378](https://github.com/nginx/nginx-gateway-fabric/pull/4378)
- Fix a bug where NGINX Service could not be created if the Gateway name was very long. [4387](https://github.com/nginx/nginx-gateway-fabric/pull/4387)
- Fix an issue where NginxProxy config might not be honored if applied at the same time as the Gateway. [4399](https://github.com/nginx/nginx-gateway-fabric/pull/4399)
- Fix issue where agent's Pod IP cannot be used to track the connecting data plane Pod. [4470](https://github.com/nginx/nginx-gateway-fabric/pull/4470)
- Fix a bug to preserve external controller annotations for Deployment and DaemonSets to avoid constant updates. [4468](https://github.com/nginx/nginx-gateway-fabric/pull/4468)
- Fix an issue where nginx pod could not connect to control plane when hostnetwork is enabled. [4481](https://github.com/nginx/nginx-gateway-fabric/pull/4481)

HELM CHART:

- The version of the Helm chart is now 2.3.0

UPGRADE:

- The Gateway API version has been updated to 1.4. This version of Gateway API must be installed before installing NGINX Gateway Fabric v2.3.0 [4166](https://github.com/nginx/nginx-gateway-fabric/pull/4166)
- Remove deprecated v1alpha1 ObservabilityPolicy API. [4215](https://github.com/nginx/nginx-gateway-fabric/pull/4215)

COMPATIBILITY:

- Gateway API version: `1.4.1`
- Gateway API Inference Extension version: `1.1.0`
- NGINX version: `1.29.3`
- NGINX Plus version: `R36`
- NGINX Agent version: `v3.6.0`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.3.0`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.3.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.3.0`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.1.0`

## Release 2.2.2

_December 10, 2025_

BUG FIXES:

- Complete processing in flight requests and ensure only main NGINX process is reloaded. [1319](https://github.com/nginx/agent/pull/1391)
- Fix permission issue with nginx-gateway container for UBI. [4404](https://github.com/nginx/nginx-gateway-fabric/pull/4404)

HELM CHART:

- The version of the Helm chart is now 2.2.2

COMPATIBILITY:

- Gateway API version: `1.3.0`
- Gateway API Inference Extension version: `1.0.1`
- NGINX version: `1.29.2`
- NGINX Plus version: `R35`
- NGINX Agent version: `v3.6.0`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.2.2`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.2.2`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.2.2`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.0.2`

## Release 2.2.1

_November 13, 2025_

FEATURES:

- Add support to make endpoint picker communication settings configurable. [4105](https://github.com/nginx/nginx-gateway-fabric/pull/4105)

BUG FIXES:

- Support mixed externalname and local services in single route. [4188](https://github.com/nginx/nginx-gateway-fabric/pull/4188)
- Preserve HPA replicas on deployment. [4214](https://github.com/nginx/nginx-gateway-fabric/pull/4214)
- Preserve external controller annotations. [4182](https://github.com/nginx/nginx-gateway-fabric/pull/4182)
- Fix bug where user mounted files were being removed by NGINX. [4178](https://github.com/nginx/nginx-gateway-fabric/pull/4178)
- Fix bug that prevented HPA from working when Inference Extension was enabled. [4247](https://github.com/nginx/nginx-gateway-fabric/pull/4247)

HELM CHART:

- Allow disabling cert-generator with a Helm value. [4186](https://github.com/nginx/nginx-gateway-fabric/pull/4186). Thanks to [fabian4](https://github.com/fabian4)
- The version of the Helm chart is now 2.2.1


KNOWN ISSUES:

- Data plane sometimes does not sync upstream server IPs. [3626](https://github.com/nginx/nginx-gateway-fabric/issues/3626)

COMPATIBILITY:

- Gateway API version: `1.3.0`
- Gateway API Inference Extension version: `1.0.1`
- NGINX version: `1.29.2`
- NGINX Plus version: `R35`
- NGINX Agent version: `v3.5.0`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.2.1`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.2.1`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.2.1`

## Release 2.2.0

_October 22, 2025_

FEATURES:

- Add first class OpenShift support, including UBI based images and an Operator. [4001](https://github.com/nginx/nginx-gateway-fabric/pull/4001)
- Add regex for path matching. [3874](https://github.com/nginx/nginx-gateway-fabric/pull/3874). Thanks to [fabian4](https://github.com/fabian4)
- Add support for Inference Extension. [4091](https://github.com/nginx/nginx-gateway-fabric/pull/4091)
- Support ExternalName Services. [3759](https://github.com/nginx/nginx-gateway-fabric/pull/3759)
- Add support for Gateway addresses field. [3896](https://github.com/nginx/nginx-gateway-fabric/pull/3896)
- Add support for Port in ParentReference. [3778](https://github.com/nginx/nginx-gateway-fabric/pull/3778)

BUG FIXES:

- Handle duplicate kinds in listener allowed kinds. [3810](https://github.com/nginx/nginx-gateway-fabric/pull/3810)
- Align with BackendTLSPolicy validation. [3871](https://github.com/nginx/nginx-gateway-fabric/pull/3871)

HELM CHART:

- The version of the Helm chart is now 2.2.0
- Set NGINX Plus default image. [3919](https://github.com/nginx/nginx-gateway-fabric/pull/3919)

KNOWN ISSUES:

- Data plane sometimes does not sync upstream server IPs. [3626](https://github.com/nginx/nginx-gateway-fabric/issues/3626)

COMPATIBILITY:

- Gateway API version: `1.3.0`
- NGINX version: `1.29.2`
- NGINX Plus version: `R35`
- NGINX Agent version: `v3.3.2`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.2.0`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.2.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.2.0`
- Operator: `ghcr.io/nginx/nginx-gateway-fabric/operator:1.0.0`

## Release 2.1.4

_October 1, 2025_

BUG FIXES:

- Update Alpine packages libcrpyto3 and libssl3 to fix cves. [3993](https://github.com/nginx/nginx-gateway-fabric/pull/3993)

HELM CHART:

- The version of the Helm chart is now 2.1.4

COMPATIBILITY:

- Gateway API version: `1.3.0`
- NGINX version: `1.29.1`
- NGINX Plus version: `R35`
- NGINX Agent version: `v3.3.1`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.1.4`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.1.4`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.1.4`

## Release 2.1.3

_October 1, 2025_

BUG FIXES:

- Update Alpine packages libexpat and tiff to fix cves. [3973](https://github.com/nginx/nginx-gateway-fabric/pull/3973)

HELM CHART:

- The version of the Helm chart is now 2.1.3

COMPATIBILITY:

- Gateway API version: `1.3.0`
- NGINX version: `1.29.1`
- NGINX Plus version: `R35`
- NGINX Agent version: `v3.3.1`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.1.3`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.1.3`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.1.3`

## Release 2.1.2

_September 25, 2025_

BUG FIXES:

- Fixes a bug where the subscribe method was incorrectly intercepting initial configuration operations after a ServiceAccountToken rotation and signaling broadcast completion. [3905](https://github.com/nginx/nginx-gateway-fabric/pull/3905)
- Fixes an issue where a failed configuration reload caused all HTTPRoutes to be marked as invalid (Accepted: false). This led to external-dns removing DNS records even though the configuration had been rolled back. Routes now retain their valid state during reload failures, preventing unnecessary DNS disruptions. [3936](https://github.com/nginx/nginx-gateway-fabric/pull/3936)
- Adds NGINX image version validation during agent connections to prevent newer config being sent to pods running previous image versions during upgrades. [3928](https://github.com/nginx/nginx-gateway-fabric/pull/3928)

NGINX AGENT BUG FIXES:

- The NGINX Agent v3.3.1 update fixes connection reset issues during config apply by reusing existing connections, adds rollback on failures, and improves logging for more reliable configuration updates. [1261](https://github.com/nginx/agent/pull/1261)

HELM CHART:

- The version of the Helm chart is now 2.1.2

COMPATIBILITY:

- Gateway API version: `1.3.0`
- NGINX version: `1.29.1`
- NGINX Plus version: `R35`
- NGINX Agent version: `v3.3.1`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.1.2`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.1.2`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.1.2`

## Release 2.1.1

_September 3, 2025_

BUG FIXES:

- Fix remove patch label/ annotation cross contamination. [3754](https://github.com/nginx/nginx-gateway-fabric/pull/3754)
- Fix host readiness probe on ipv6 in addition to ipv4. [3765](https://github.com/nginx/nginx-gateway-fabric/pull/3765). Thanks to [lucasl0st](https://github.com/lucasl0st).
- Prevent policy `includes` duplication in advanced routing configuration. [3799](https://github.com/nginx/nginx-gateway-fabric/pull/3799)
- Adjust nginx agent backoff settings and revert request timeout. [3820](https://github.com/nginx/nginx-gateway-fabric/pull/3820)

HELM CHART:

- The version of the Helm chart is now 2.1.1
- Add patches to helm chart spec. [3773](https://github.com/nginx/nginx-gateway-fabric/pull/3773)

COMPATIBILITY:

- Gateway API version: `1.3.0`
- NGINX version: `1.29.1`
- NGINX Plus version: `R35`
- NGINX Agent version: `v3.2.1`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.1.1`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.1.1`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.1.1`

## Release 2.1.0

_August 14, 2025_

FEATURES:

- Add policyAffected status for policy target refs. [3535](https://github.com/nginx/nginx-gateway-fabric/pull/3535)
- Add support for appProtocol on BackendRefs which point to a Kubernetes Service with a specified appProtocol on the target Service Port. [3511](https://github.com/nginx/nginx-gateway-fabric/pull/3511)
- Support configurable hostPorts in NGINX container. [3321](https://github.com/nginx/nginx-gateway-fabric/pull/3321)
- Add support for configuring NGINX `worker_connections` directive. [3611](https://github.com/nginx/nginx-gateway-fabric/pull/3611)
- Add support for percentage based request mirroring. [3627](https://github.com/nginx/nginx-gateway-fabric/pull/3627)
- NGINX Pod now has a configurable readiness probe. [3629](https://github.com/nginx/nginx-gateway-fabric/pull/3629)
- Add the ability to patch the dataplane Service, Deployment, and DaemonSet resources through NginxProxy. [3630](https://github.com/nginx/nginx-gateway-fabric/pull/3630)
- Add disableSNIHostValidation field to NginxProxy CRD to resolve HTTP/2 connection reuse issues with wildcard certificates, with documented security trade-offs. [3659](https://github.com/nginx/nginx-gateway-fabric/pull/3659)
- Enable connection to NGINX One Console. [3676](https://github.com/nginx/nginx-gateway-fabric/pull/3676)
- Add HorizontalPodAutoscaling support for both control plane and data plane deployments. [3702](https://github.com/nginx/nginx-gateway-fabric/pull/3702). Thanks to [nowjean](https://github.com/nowjean).
- Set the OverlappingTLSConfig condition on Listeners with overlapping TLS hostnames. [3709](https://github.com/nginx/nginx-gateway-fabric/pull/3709)

BUG FIXES:

- Fix an issue where the NGINX Pod couldn't connect to control plane if multiple Pods shared the NGINX Pod's IP address. [3673](https://github.com/nginx/nginx-gateway-fabric/pull/3673)

DOCUMENTATION:

- Add simplified architecture diagrams for traffic flow and config changes. [3557](https://github.com/nginx/nginx-gateway-fabric/pull/3557)

HELM CHART:

- The version of the Helm chart is now 2.1.0.
- Allow users to specify nginxGateway.name to configure names of deployments. [3528](https://github.com/nginx/nginx-gateway-fabric/pull/3528)
- Fix Helm Schema for data plane volume mounts. [3588](https://github.com/nginx/nginx-gateway-fabric/pull/3588). Thanks to [vazkarvishal](https://github.com/vazkarvishal).
- Update Helm Chart README to recommend using server-side apply when applying NGF CRDs. [3589](https://github.com/nginx/nginx-gateway-fabric/pull/3589)

UPGRADE:

- **Important:** Upgrading from v2.0.x to 2.1 requires the NGINX Gateway Fabric control plane to be uninstalled and then reinstalled to avoid any downtime to user traffic. CRDs do not need to be removed. The NGINX data plane deployment is not affected by this process, and traffic should still flow uninterrupted. For more information on how to do so, view our guide on [Upgrading NGINX Gateway Fabric](https://docs.nginx.com/nginx-gateway-fabric/install/upgrade-version/)

COMPATIBILITY:

- Gateway API version: `1.3.0`
- NGINX version: `1.29.0`
- NGINX Plus version: `R35`
- NGINX Agent version: `v3.2.0`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.1.0`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.1.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.1.0`

## Release 2.0.2

_July 8, 2025_

Bug Fixes:

- Fix crash when BackendRef filter is specified. [3508](https://github.com/nginx/nginx-gateway-fabric/pull/3508)
- Fix index out of bounds error when building status. [3513](https://github.com/nginx/nginx-gateway-fabric/pull/3513)
- Disable automountServiceAccountToken on ServiceAccount, and instead enable on the Pods directly. [3573](https://github.com/nginx/nginx-gateway-fabric/pull/3573)
- Fix port binding with reduced privileges. [3574](https://github.com/nginx/nginx-gateway-fabric/pull/3574)
- Fixed an issue where SnippetsFilters were being included in NGINX configuration for all gateways regardless of whether routes attached to those specific gateways actually referenced the filters. [3586](https://github.com/nginx/nginx-gateway-fabric/pull/3586)

HELM CHART:

- The version of the Helm chart is now 2.0.2.
- Removes Extra keyword from volumeMounts and Volumes for the data plane. [3588](https://github.com/nginx/nginx-gateway-fabric/pull/3588). Thanks to [vazkarvishal](https://github.com/vazkarvishal).

COMPATIBILITY:

- Gateway API version: `1.3.0`
- NGINX version: `1.28.0`
- NGINX Plus version: `R34`
- NGINX Agent version: `v3.0.1`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.0.2`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.0.2`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.0.2`

## Release 2.0.1

_June 11, 2025_

Bug Fixes:

- Set proper IP family policy on NGINX LB Service. [3475](https://github.com/nginx/nginx-gateway-fabric/pull/3475).

HELM CHART:

- The version of the Helm chart is now 2.0.1.
- Add support to configure `cert-generator` job pod placement. [3493](https://github.com/nginx/nginx-gateway-fabric/pull/3493). Thanks to [Baburciu](https://github.com/baburciu).
- Add support for configuring the `ttlSecondsAfterFinished` field for the cert-generator job. The default is set to 30s. [3487](https://github.com/nginx/nginx-gateway-fabric/pull/3487). Thanks to [Ab-andresc](https://github.com/ab-andresc).
- Adds support for all additional labels for the control plane service. [3499](https://github.com/nginx/nginx-gateway-fabric/pull/3499). Thanks to [MichasHL](https://github.com/michasHL).

COMPATIBILITY:

- Gateway API version: `1.3.0`
- NGINX version: `1.28.0`
- NGINX Plus version: `R34`
- NGINX Agent version: `v3.0.1`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.0.1`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.0.1`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.0.1`

## Release 2.0.0

_June 5, 2025_

BREAKING CHANGES:

[How to upgrade to 2.0.0](https://docs.nginx.com/nginx-gateway-fabric/install/upgrade-version/#upgrade-from-v1x-to-v2x).

The following changes are breaking and require users to fully uninstall NGINX Gateway Fabric (including NGINX Gateway Fabric CRDs) before re-installing the new version. Gateway API resources (such as Gateway, HTTPRoute, etc) are unaffected and can be left alone. [3318](https://github.com/nginx/nginx-gateway-fabric/pull/3318)

- Control plane and data plane have been separated into different Deployments. The control plane will provision an NGINX data plane Deployment and Service when a Gateway object is created.
- NginxProxy CRD resource is now namespace-scoped (was cluster-scoped).
- NginxProxy resource controls infrastructure fields for the NGINX Deployment and Service, such as replicas, loadBalancerIP, serviceType, etc. Users who want to set or update these fields must do so either at installation time through the helm chart (which sets them globally), or per Gateway. Updating these fields directly on a provisioned nginx Deployment or Service will not take effect. This does not apply to the the NGINX Gateway Fabric control plane Deployment.
- Helm values structure has changed slightly to better support the separate Deployments.
- `nginxGateway.replicaCount` Helm value has been renamed to `nginxGateway.replicas`.

FEATURES:

- Support for creating and deploying multiple Gateways. [3318](https://github.com/nginx/nginx-gateway-fabric/pull/3318)
- NginxProxy resource can now additionally be attached to a Gateway, and will overwrite any settings that are attached at the GatewayClass level, for the Gateway that it's attached to. [3318](https://github.com/nginx/nginx-gateway-fabric/pull/3318)
- Listener isolation supported for all routes. [3067](https://github.com/nginx/nginx-gateway-fabric/pull/3067)
- Allow configuration of NGINX Plus API access. [3066](https://github.com/nginx/nginx-gateway-fabric/pull/3066)
- Adds regex matching for headers and query params for HTTPRoutes and headers for GRPCRoutes. [3093](https://github.com/nginx/nginx-gateway-fabric/pull/3093)
- Add support for request mirroring using the RequestMirror filter. [3066](https://github.com/nginx/nginx-gateway-fabric/pull/3306)
- Adds support for Secrets to be used in BackendTLSPolicy for TLS certificates and CA certificates. [3084](https://github.com/nginx/nginx-gateway-fabric/pull/3084). Thanks to [porthorian](https://github.com/porthorian).

BUG FIXES:

- Fix an issue where default headers were still being set when overwritten by a user. [3249](https://github.com/nginx/nginx-gateway-fabric/pull/3249)
- Add 503 status code when there are zero upstream endpoints. [3406](https://github.com/nginx/nginx-gateway-fabric/pull/3406)
- Fixed bug that occurred when a route's ParentRef does not include a sectionName and the Gateway's listeners have duplicate hostnames. This would cause conflicts when the route tries to attach to all the listeners and falsely trigger validation checks around overlapping routes. [3418](https://github.com/nginx/nginx-gateway-fabric/pull/3418)

DOCUMENTATION:

- Migrated the documentation website into the [NGINX documentation repository](https://github.com/nginx/documentation). [3047](https://github.com/nginx/nginx-gateway-fabric/pull/3047)

HELM CHART:

- The version of the Helm chart is now 2.0.0
- Helm values structure has changed slightly to better support the separate Deployments.
- `nginxGateway.replicaCount` Helm value has been renamed to `nginxGateway.replicas`.
- Add support for control plane Deployment labels. [3194](https://github.com/nginx/nginx-gateway-fabric/pull/3194). Thanks to [Butterneck](https://github.com/Butterneck).

UPGRADE:

- [Upgrade to 2.0.0](https://docs.nginx.com/nginx-gateway-fabric/install/upgrade-version/#upgrade-from-v1x-to-v2x)

KNOWN ISSUES:

- NGINX LoadBalancer Service IPFamily uses Kubernetes default (likely SingleStack IPv4) instead of matching the ipFamily set in the NginxProxy resource, which defaults to DualStack. [3473](https://github.com/nginx/nginx-gateway-fabric/issues/3473)

DEPENDENCIES:

- NGINX Plus was updated to R34. [3281](https://github.com/nginx/nginx-gateway-fabric/pull/3281)
- Update to v1.3.0 of the Gateway API. [3348](https://github.com/nginx/nginx-gateway-fabric/pull/3348)

COMPATIBILITY:

- Gateway API version: `1.3.0`
- NGINX version: `1.28.0`
- NGINX Plus version: `R34`
- NGINX Agent version: `v3.0.0`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:2.0.0`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:2.0.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:2.0.0`

## Release 1.6.2

_March 11, 2025_

HELM CHART:

- The version of the Helm chart is now 1.6.2

UPGRADE:

- Update golang.org/x/oauth2. [3185](https://github.com/nginx/nginx-gateway-fabric/pull/3185)

COMPATIBILITY:

- Gateway API version: `1.2.1`
- NGINX version: `1.27.4`
- NGINX Plus version: `R33`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:1.6.2`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:1.6.2`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:1.6.2`

## Release 1.6.1

_February 6, 2025_

HELM CHART:

- The version of the Helm chart is now 1.6.1

UPGRADE:

- Update nginx to version 1.27.4. [3102](https://github.com/nginx/nginx-gateway-fabric/pull/3102)

COMPATIBILITY:

- Gateway API version: `1.2.1`
- NGINX version: `1.27.4`
- NGINX Plus version: `R33`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:1.6.1`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:1.6.1`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:1.6.1`

## Release 1.6.0

_January 15, 2025_

FEATURES:

- Add UpstreamSettingsPolicy to allow users to configure upstream settings for Services. [2941](https://github.com/nginx/nginx-gateway-fabric/pull/2941)
- Add path support for RequestRedirect Filter. [2979](https://github.com/nginx/nginx-gateway-fabric/pull/2979)
- Use state files for NGINX Plus upstream servers instead of the NGINX config. [2897](https://github.com/nginx/nginx-gateway-fabric/pull/2897)

BUG FIXES:

- Fix rewrite path for ReplacePrefixMatch to parse request arguments correctly. [2951](https://github.com/nginx/nginx-gateway-fabric/pull/2951)
- Fix an issue where updating upstreams with the NGINX Plus API would not occur if metrics were disabled. [2897](https://github.com/nginx/nginx-gateway-fabric/pull/2897)
- Support updating stream upstreams with the NGINX Plus API instead of reloading NGINX. [2897](https://github.com/nginx/nginx-gateway-fabric/pull/2897)

DOCUMENTATION:

- Docs: Update support referencing support package tool. [2789](https://github.com/nginx/nginx-gateway-fabric/pull/2789). Thanks to [mrajagopal](https://github.com/mrajagopal).
- Add how-to guide for configuring upstream settings for services using the UpstreamSettingsPolicy API. Find it [here](https://docs.nginx.com/nginx-gateway-fabric/how-to/traffic-management/upstream-settings/). [2987](https://github.com/nginx/nginx-gateway-fabric/pull/2987)

HELM CHART:

- The version of the Helm chart is now 1.6.0

UPGRADE:

- The Gateway API version has been updated to 1.2.1. [2868](https://github.com/nginx/nginx-gateway-fabric/pull/2868)
- ObservabilityPolicy API version has been increased to `v1alpha2` due to a strengthening of validation rules. [2998](https://github.com/nginx/nginx-gateway-fabric/pull/2998)

COMPATIBILITY:

- Gateway API version: `1.2.1`
- NGINX version: `1.27.3`
- NGINX Plus version: `R33`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:1.6.0`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:1.6.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:1.6.0`

## Release 1.5.1

_December 16, 2024_

BUG FIXES:

- Write NGINX Plus R33 deployment context in init container. [2905](https://github.com/nginx/nginx-gateway-fabric/pull/2905)
- SnippetsFilter CRD missing from CRDs manifest. [2822](https://github.com/nginx/nginx-gateway-fabric/pull/2822)
- Omit empty deployment context fields in NGINX Plus R33 reporting. [2910](https://github.com/nginx/nginx-gateway-fabric/pull/2910)

HELM CHART:

- The version of the Helm chart is now 1.5.1

COMPATIBILITY:

- Gateway API version: `1.2.0`
- NGINX version: `1.27.2`
- NGINX Plus version: `R33`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginx/nginx-gateway-fabric:1.5.1`
- Data plane: `ghcr.io/nginx/nginx-gateway-fabric/nginx:1.5.1`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:1.5.1`

## Release 1.5.0

_November 20, 2024_

BREAKING CHANGES:

- NGINX Plus R33 support added. The NGINX Plus release now requires a valid JSON Web Token (JWT) in order to run. Users of NGINX Plus _must_ have this JWT added to a Secret before installing NGINX Gateway Fabric v1.5.0. See the [NGINX Plus JWT](https://docs.nginx.com/nginx-gateway-fabric/installation/nginx-plus-jwt/) guide for information on setting this up. [2760](https://github.com/nginx/nginx-gateway-fabric/pull/2760)

FEATURES:

- Add support to retain client IP information. [2284](https://github.com/nginx/nginx-gateway-fabric/pull/2284)
- Add the ability to configure data plane error log level. [2603](https://github.com/nginx/nginx-gateway-fabric/pull/2603)
- Introduce SnippetsFilter API, which allows users to inject custom NGINX configuration via an HTTPRoute or GRPCRoute filter. See the [SnippetsFilter guide](https://docs.nginx.com/nginx-gateway-fabric/how-to/traffic-management/snippets/) for information on how to use SnippetsFilters. [2604](https://github.com/nginx/nginx-gateway-fabric/pull/2604)
- Reduce logging verbosity of default Info log level. [2455](https://github.com/nginx/nginx-gateway-fabric/pull/2455)

BUG FIXES:

- Stream status_zone directive is no longer set if its value is empty. [2684](https://github.com/nginx/nginx-gateway-fabric/pull/2684)
- Fix an issue with upstream names when split clients are used with a namespace name that starts with a number. [2730](https://github.com/nginx/nginx-gateway-fabric/pull/2730)
- A 503 http response code is now returned to the client when a service has no ready endpoints. [2696](https://github.com/nginx/nginx-gateway-fabric/pull/2696)

DOCUMENTATION:

- Add a [guide](https://docs.nginx.com/nginx-gateway-fabric/how-to/traffic-management/snippets) for SnippetsFilter. [2721](https://github.com/nginx/nginx-gateway-fabric/pull/2721)
- Add a new [Get started](https://docs.nginx.com/nginx-gateway-fabric/get-started/) document. [2721](https://github.com/nginx/nginx-gateway-fabric/pull/2717)
- Add documentation for [proxyProtocol and rewriteClientIP](https://docs.nginx.com/nginx-gateway-fabric/how-to/data-plane-configuration/#configure-proxy-protocol-and-rewriteclientip-settings) settings. [2701](https://github.com/nginx/nginx-gateway-fabric/pull/2701)
- Fix indentation in lifecycle examples. [2588](https://github.com/nginx/nginx-gateway-fabric/pull/2588). Thanks to [Derek F](https://github.com/defrank).

HELM CHART:

- The version of the Helm chart is now 1.5.0
- Add `loadBalancerSourceRanges` to helm parameters to use during install/upgrade. [2773](https://github.com/nginx/nginx-gateway-fabric/pull/2773)
- Add `loadBalancerIP` as a helm parameter to use during install/upgrade. [2766](https://github.com/nginx/nginx-gateway-fabric/pull/2766)
- Add Helm schema. [2492](https://github.com/nginx/nginx-gateway-fabric/pull/2492)
- Add capability to configure `topologySpreadConstraints`. [2703](https://github.com/nginx/nginx-gateway-fabric/pull/2703). Thanks to [Robsta86](https://github.com/Robsta86)

DEPENDENCIES:

- NGINX Plus was updated to R33. [2760](https://github.com/nginx/nginx-gateway-fabric/pull/2760)
- Update to v1.2.0 of the Gateway API. [2694](https://github.com/nginx/nginx-gateway-fabric/pull/2694)

COMPATIBILITY:

- Gateway API version: `1.2.0`
- NGINX version: `1.27.2`
- NGINX Plus version: `R33`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-gateway-fabric:1.5.0`
- Data plane: `ghcr.io/nginxinc/nginx-gateway-fabric/nginx:1.5.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:1.5.0`

## Release 1.4.0

_August 20, 2024_

FEATURES:

- Support IPv6. [2190](https://github.com/nginx/nginx-gateway-fabric/pull/2190)
- Add support for TLS Passthrough using TLSRoutes. [2356](https://github.com/nginx/nginx-gateway-fabric/pull/2356)
- Support cross-namespace routing with TLSRoutes. [2379](https://github.com/nginx/nginx-gateway-fabric/pull/2379)
- Added server_zone metrics for NGINX Plus users. [2360](https://github.com/nginx/nginx-gateway-fabric/pull/2360)

BUG FIXES:

- Fixed issue where NGF Pod cannot recover if NGINX master process fails without cleaning up. [2131](https://github.com/nginx/nginx-gateway-fabric/pull/2131)
- Leader election couldn't be disabled. [2307](https://github.com/nginx/nginx-gateway-fabric/pull/2307)
- Disallow routes from attaching to listeners if not present in allowed routes. [2314](https://github.com/nginx/nginx-gateway-fabric/pull/2314)
- Honor ReferenceGrants that allow GRPCRoutes to reference Services in different namespaces. [2337](https://github.com/nginx/nginx-gateway-fabric/pull/2337)
- Fixed an issue that prevented ClientSettingsPolicies and ObservabilityPolicies from working when attached to an HTTPRoute where matching conditions were defined. [2318](https://github.com/nginx/nginx-gateway-fabric/pull/2318)
- Replace TODO route condition with an Accepted/False condition. [2228](https://github.com/nginx/nginx-gateway-fabric/pull/2228)

DOCUMENTATION:

- Enhanced the troubleshooting guide with more details and scenarios. [2141](https://github.com/nginx/nginx-gateway-fabric/pull/2141)
- Update kubectl exec syntax to remove deprecation warning. [2218](https://github.com/nginx/nginx-gateway-fabric/pull/2218). Thanks [aknot242](https://github.com/aknot242).
- Add info on setting up host network access. [2263](https://github.com/nginx/nginx-gateway-fabric/pull/2263). Thanks [fardarter](https://github.com/fardarter).

HELM CHART:

- The version of the Helm chart is now 1.4.0
- Add capability to set resource requests and limits on nginx-gateway deployment. [2216](https://github.com/nginx/nginx-gateway-fabric/pull/2216). Thanks to [anwbtom](https://github.com/anwbtom).
- Add capability to configure custom annotations for the nginx-gateway-fabric pod(s). [2250](https://github.com/nginx/nginx-gateway-fabric/pull/2250). Thanks to [Robsta86](https://github.com/Robsta86).
- Add helm chart examples. [2292](https://github.com/nginx/nginx-gateway-fabric/pull/2292)
- Add seccompProfile. [2323](https://github.com/nginx/nginx-gateway-fabric/pull/2323)

COMPATIBILITY:

- Gateway API version: `1.1.0`
- NGINX version: `1.27.1`
- NGINX Plus version: `R32`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-gateway-fabric:1.4.0`
- Data plane: `ghcr.io/nginxinc/nginx-gateway-fabric/nginx:1.4.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:1.4.0`

## Release 1.3.0

_June 11, 2024_

FEATURES:

- Support for [GRPCRoute](https://gateway-api.sigs.k8s.io/api-types/grpcroute/):
  - Exact Method Matching, Header Matching, and Listener Hostname Matching. [1835](https://github.com/nginx/nginx-gateway-fabric/pull/1835)
  - RequestHeaderModifier Filter. [1909](https://github.com/nginx/nginx-gateway-fabric/pull/1909)
  - ResponseHeaderModifier filter. [1983](https://github.com/nginx/nginx-gateway-fabric/pull/1983)
- Support tracing via the ObservabilityPolicy CRD. [2004](https://github.com/nginx/nginx-gateway-fabric/pull/2004)
- NginxProxy CRD added to configure global settings (such as tracing endpoint) at the GatewayClass level. [1870](https://github.com/nginx/nginx-gateway-fabric/pull/1870)
  - Add configuration option to disable HTTP2 to the NginxProxy CRD. [1925](https://github.com/nginx/nginx-gateway-fabric/pull/1925)
- Introduce ClientSettingsPolicy CRD. This CRD allows users to configure the behavior of the connection between the client and NGINX. [1940](https://github.com/nginx/nginx-gateway-fabric/pull/1940)
- Introduce support for the HTTP filter `ResponseHeaderModifier`, enabling the modification of response headers within HTTPRoutes. [1880](https://github.com/nginx/nginx-gateway-fabric/pull/1880). With help from [Kai-Hsun Chen](https://github.com/kevin85421).
- Collect BackendTLSPolicy and GRPCRoute counts configured with NGINX Gateway Fabric. [1954](https://github.com/nginx/nginx-gateway-fabric/pull/1954)

BUG FIXES:

- Remove zone size for invalid backend ref. [1931](https://github.com/nginx/nginx-gateway-fabric/pull/1931)
- Fixed issue when using BackendTLSPolicy that led to failed connections. [1934](https://github.com/nginx/nginx-gateway-fabric/pull/1934).
- Update secrets on resource version change only. [2047](https://github.com/nginx/nginx-gateway-fabric/pull/2047)
- Fix reload errors due to long matching conditions. [1829](https://github.com/nginx/nginx-gateway-fabric/pull/1829).
- Add SecurityContextConstraints so NGF can run on Openshift. [1976](https://github.com/nginx/nginx-gateway-fabric/pull/1976)

DOCUMENTATION:

- Helm docs are now automatically generated. [2058](https://github.com/nginx/nginx-gateway-fabric/pull/2058)
- Add [guide](https://docs.nginx.com/nginx-gateway-fabric/how-to/monitoring/tracing/) on how to configure tracing for HTTPRoutes and GRPCRoutes. [2026](https://github.com/nginx/nginx-gateway-fabric/pull/2026).
- Add [guide](https://docs.nginx.com/nginx-gateway-fabric/how-to/traffic-management/client-settings/) on how to use the ClientSettingsPolicy API. [2071](https://github.com/nginx/nginx-gateway-fabric/pull/2071).
- Document how to upgrade from Open Source NGINX to NGINX Plus. [2104](https://github.com/nginx/nginx-gateway-fabric/pull/2104)
- Add [overview](https://docs.nginx.com/nginx-gateway-fabric/overview/custom-policies) of how custom policies work in NGINX Gateway Fabric. [2088](https://github.com/nginx/nginx-gateway-fabric/pull/2088)

HELM CHART:

- The version of the Helm chart is now 1.3.0
- Specify minimum Kubernetes version in Helm chart. [1885](https://github.com/nginx/nginx-gateway-fabric/pull/1885)
- Use kustomize to install Gateway API and NGINX Gateway Fabric CRDs. [1886](https://github.com/nginx/nginx-gateway-fabric/pull/1886) and [2011](https://github.com/nginx/nginx-gateway-fabric/pull/2011)
- Annotations for GatewayClass and NginxGateway are now configurable. [1993](https://github.com/nginx/nginx-gateway-fabric/pull/1993). Thanks to [sgavrylenko](https://github.com/sgavrylenko).
- Fix RBAC ServiceAccount ImagePullSecrets template which caused errors when running NGF with NGINX+. [1953](https://github.com/nginx/nginx-gateway-fabric/pull/1953)

DEPENDENCIES:

- The minimum supported version of Kubernetes is now 1.25. [1885](https://github.com/nginx/nginx-gateway-fabric/pull/1885)
- NGINX Plus was updated to R32. [2057](https://github.com/nginx/nginx-gateway-fabric/pull/2057)
- Update to v1.1.0 of the Gateway API. This includes a breaking change to BackendTLSPolicies - see [the release notes](https://github.com/kubernetes-sigs/gateway-api/releases/tag/v1.1.0) for further details. [1975](https://github.com/nginx/nginx-gateway-fabric/pull/1975)

UPGRADE:

- This version of NGINX Gateway Fabric is not compatible with v1.0.0 of the Gateway API. You must upgrade the Gateway API CRDs to v1.1.0 before upgrading NGINX Gateway Fabric. For instructions, see the upgrade documentation for [helm](https://docs.nginx.com/nginx-gateway-fabric/installation/installing-ngf/helm/#upgrade-nginx-gateway-fabric) or [manifests](https://docs.nginx.com/nginx-gateway-fabric/installation/installing-ngf/manifests/#upgrade-nginx-gateway-fabric). If you are using the v1.0.0 or earlier experimental versions of GRPCRoute or BackendTLSPolicy, see [v1.1.0 Upgrade Notes](https://gateway-api.sigs.k8s.io/guides/#v11-upgrade-notes) for instructions on upgrading the Gateway API CRDs.

KNOWN ISSUES:

- Tracing does not work on HTTPRoutes with matching conditions. [2105](https://github.com/nginx/nginx-gateway-fabric/issues/2105)
- ClientSettingsPolicy does not work on HTTPRoutes with matching conditions. [2079](https://github.com/nginx/nginx-gateway-fabric/issues/2079)
- In restrictive environments, the NGF Pod may fail to become ready due to a permissions issue that causes nginx reloads to fail. [1695](https://github.com/nginx/nginx-gateway-fabric/issues/1695)

COMPATIBILITY:

- Gateway API version: `1.1.0`. This release is not compatible with v1.0.0 of the Gateway API. See the UPGRADE section above for instructions on how to upgrade.
- NGINX version: `1.27.0`
- NGINX Plus version: `R32`
- Kubernetes version: `1.25+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-gateway-fabric:1.3.0`
- Data plane: `ghcr.io/nginxinc/nginx-gateway-fabric/nginx:1.3.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:1.3.0`

## Release 1.2.0

_March 21, 2024_

FEATURES:

- [NGINX Plus](https://docs.nginx.com/nginx-gateway-fabric/overview/nginx-plus) can now be used as the data plane. [PR-1394](https://github.com/nginx/nginx-gateway-fabric/pull/1394)
  - Supports dynamic upstream reloads. [PR-1469](https://github.com/nginx/nginx-gateway-fabric/pull/1469)
  - Contains advanced Prometheus metrics. [PR-1394](https://github.com/nginx/nginx-gateway-fabric/pull/1394)
  - Includes the NGINX Plus monitoring dashboard. [PR-1488](https://github.com/nginx/nginx-gateway-fabric/pull/1488)
- Support for [BackendTLSPolicy](https://gateway-api.sigs.k8s.io/api-types/backendtlspolicy/). [PR-1487](https://github.com/nginx/nginx-gateway-fabric/pull/1487)
- Support for URLRewrite HTTPRoute Filter. [PR-1396](https://github.com/nginx/nginx-gateway-fabric/pull/1396)
- NGINX Gateway Fabric will collect and report product telemetry to an F5 telemetry service every 24h. Read https://docs.nginx.com/nginx-gateway-fabric/overview/product-telemetry/ for more info, including what gets collected and how to opt out. [PR-1699](https://github.com/nginx/nginx-gateway-fabric/pull/1699)

ENHANCEMENTS:

- Stop processing resources that haven't changed. [PR-1422](https://github.com/nginx/nginx-gateway-fabric/pull/1422) Thanks to [Kai-Hsun Chen](https://github.com/kevin85421).
- Maintain Gateway Status order. [PR-1324](https://github.com/nginx/nginx-gateway-fabric/pull/1324) Thanks to [Kai-Hsun Chen](https://github.com/kevin85421).

BUG FIXES:

- Prevent paths in HTTPRoute matches from conflicting with internal locations in NGINX. [PR-1445](https://github.com/nginx/nginx-gateway-fabric/pull/1445)

DOCUMENTATION:

- Sample Grafana dashboard added. [PR-1620](https://github.com/nginx/nginx-gateway-fabric/pull/1620)
- Add a document about how to get support. [PR-1388](https://github.com/nginx/nginx-gateway-fabric/pull/1388)
- [Documentation](https://docs.nginx.com/nginx-gateway-fabric/installation/ngf-images) on how to build or install the NGINX Plus image.

HELM CHART:

- The version of the Helm chart is now 1.2.0
- nodeSelector is now configurable. [PR-1531](https://github.com/nginx/nginx-gateway-fabric/pull/1531) Thanks to [Leandro Martins](https://github.com/leandrocostam)

KNOWN ISSUES:

- Shutdown of non-leader Pods starts leader jobs. [1738](https://github.com/nginx/nginx-gateway-fabric/issues/1738)
- Too many matching conditions can cause reload errors. [1107](https://github.com/nginx/nginx-gateway-fabric/issues/1107)
- NGF Pod fails to become ready due to nginx reload failure. [1695](https://github.com/nginx/nginx-gateway-fabric/issues/1695)

COMPATIBILITY:

- Gateway API version: `1.0.0`
- NGINX version: `1.25.4`
- NGINX Plus version: `R31`
- Kubernetes version: `1.23+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-gateway-fabric:1.2.0`
- Data plane: `ghcr.io/nginxinc/nginx-gateway-fabric/nginx:1.2.0`
- Data plane with NGINX Plus: `private-registry.nginx.com/nginx-gateway-fabric/nginx-plus:1.2.0`

## Release 1.1.0

_December 14, 2023_

This release updates NGINX Gateway Fabric to support version 1.0.0 of the Gateway API in addition to bug fixes and documentation updates. Our docs are now available at https://docs.nginx.com/nginx-gateway-fabric.

FEATURES:

- Update to v1.0.0 of the Gateway API. [PR-1250](https://github.com/nginx/nginx-gateway-fabric/pull/1250)
- Set the SupportedVersion Condition on GatewayClass. [PR-1301](https://github.com/nginx/nginx-gateway-fabric/pull/1301)

BUG FIXES:

- Merge HTTPRoute conditions from all Gateway controllers. [PR-1220](https://github.com/nginx/nginx-gateway-fabric/pull/1220)
- Validate header names and report validation errors in the HTTPRoute status. [PR-1239](https://github.com/nginx/nginx-gateway-fabric/pull/1239)
- Remove usage info from log output. [PR-1242](https://github.com/nginx/nginx-gateway-fabric/pull/1242)
- Set the Gateway Listener status AttachedRoutes field to the number of Routes associated with a Listener regardless of Gateway or Route status. [PR-1275](https://github.com/nginx/nginx-gateway-fabric/pull/1275)
- Set file mode explicitly for regular NGINX configuration files. [PR-1323](https://github.com/nginx/nginx-gateway-fabric/pull/1323). Thanks to [Kai-Hsun Chen](https://github.com/kevin85421).

DOCUMENTATION:

- Documentation is now available on docs.nginx.com. [Link](https://docs.nginx.com/nginx-gateway-fabric/)
- Update the resource validation documents to cover CEL validation. [Link](https://docs.nginx.com/nginx-gateway-fabric/overview/resource-validation/)
- Non-functional testing results. [Link](https://github.com/nginx/nginx-gateway-fabric/tree/main/tests)

HELM CHART:

- The version of the Helm chart is now 1.1.0.
- Add tolerations to the helm chart. [PR-1192](https://github.com/nginx/nginx-gateway-fabric/pull/1192). Thanks to [Jerome Brown](https://github.com/oWretch).
- Add extra volume mounts to the helm chart. [PR-1193](https://github.com/nginx/nginx-gateway-fabric/pull/1193). Thanks to [Jerome Brown](https://github.com/oWretch).
- Fix broken helm chart icon links. [PR-1290](https://github.com/nginx/nginx-gateway-fabric/pull/1290). Thanks to [arukiidou](https://github.com/arukiidou).

UPGRADE:

- This version of NGINX Gateway Fabric is not compatible with v0.8.0 of the Gateway API. You must upgrade the Gateway API CRDs to v1.0.0 before upgrading NGINX Gateway Fabric. For instructions, see the upgrade documentation for [helm](https://docs.nginx.com/nginx-gateway-fabric/installation/installing-ngf/helm/#upgrade-nginx-gateway-fabric) or [manifests](https://docs.nginx.com/nginx-gateway-fabric/installation/installing-ngf/manifests/#upgrade-nginx-gateway-fabric).

COMPATIBILITY:

- Gateway API version: `1.0.0`
- NGINX version: `1.25.3`
- Kubernetes version: `1.23+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-gateway-fabric:1.1.0`
- Data plane: `ghcr.io/nginxinc/nginx-gateway-fabric/nginx:1.1.0`

## Release 1.0.0

_October 24, 2023_

This is the official v1.0.0 release of NGINX Gateway Fabric.

BREAKING CHANGES:

- Rename the product from NGINX Kubernetes Gateway to NGINX Gateway Fabric. [PR-1070](https://github.com/nginx/nginx-gateway-fabric/pull/1070)

FEATURES:

- Add readiness probe. [PR-1047](https://github.com/nginx/nginx-gateway-fabric/pull/1047)
- Support horizontal scaling. [PR-1048](https://github.com/nginx/nginx-gateway-fabric/pull/1048)
- Add NGINX reload metrics. [PR-1049](https://github.com/nginx/nginx-gateway-fabric/pull/1049)
- Retry status updater on failures. [PR-1062](https://github.com/nginx/nginx-gateway-fabric/pull/1062)
- Add event processing histogram metric. [PR-1134](https://github.com/nginx/nginx-gateway-fabric/pull/1134)
- Set Service address in Gateway Status. [PR-1141](https://github.com/nginx/nginx-gateway-fabric/pull/1141)

BUG FIXES:

- Optimize default NGINX config. [PR-1040](https://github.com/nginx/nginx-gateway-fabric/pull/1040)
- Ensure NGINX reload occurs. [PR-1033](https://github.com/nginx/nginx-gateway-fabric/pull/1033)
- Fix failure to recover if conf files are unexpectedly removed. [PR-1132](https://github.com/nginx/nginx-gateway-fabric/pull/1132)
- Only update a resource's status if it has changed. [PR-1151](https://github.com/nginx/nginx-gateway-fabric/pull/1151)

DOCUMENTATION:

- Non-functional testing guides and results. [Link](https://github.com/nginx/nginx-gateway-fabric/tree/main/tests)

COMPATIBILITY:

- Gateway API version: `0.8.1`
- NGINX version: `1.25.2`
- Kubernetes version: `1.23+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-gateway-fabric:1.0.0`
- Data plane: `ghcr.io/nginxinc/nginx-gateway-fabric/nginx:1.0.0`

## Release 0.6.0

_August 31, 2023_

This release adds a Helm chart, dynamic control plane logging, Prometheus metrics, and in-depth guides for various use cases.

FEATURES:

- Helm chart. [PR-840](https://github.com/nginx/nginx-gateway-fabric/pull/840)
- Use custom nginx container. [PR-934](https://github.com/nginx/nginx-gateway-fabric/pull/934)
- Support dynamic control plane logging. [PR-943](https://github.com/nginx/nginx-gateway-fabric/pull/943)
- Support websocket connections. [PR-962](https://github.com/nginx/nginx-gateway-fabric/pull/962)
- Support Prometheus metrics. [PR-999](https://github.com/nginx/nginx-gateway-fabric/pull/999)

BUG FIXES:

- Ensure NGINX Kubernetes Gateway has least privileges. [PR-1004](https://github.com/nginx/nginx-gateway-fabric/pull/1004)

DOCUMENTATION:

- Use case guides: https://github.com/nginx/nginx-gateway-fabric/tree/v0.6.0/docs/guides

COMPATIBILITY:

- Gateway API version: `0.8.0`
- NGINX version: `1.25.2`
- Kubernetes version: `1.23+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-kubernetes-gateway:0.6.0`
- Data plane: `ghcr.io/nginxinc/nginx-kubernetes-gateway/nginx:0.6.0`

## Release 0.5.0

_July 17, 2023_

This release completes all v1beta1 Core features of the Gateway API resources. See the [Gateway Compatibility doc](https://github.com/nginx/nginx-gateway-fabric/blob/v0.5.0/docs/gateway-api-compatibility.md)

FEATURES:

- Support cross-namespace BackendRefs in HTTPRoutes. [PR-806](https://github.com/nginx/nginx-gateway-fabric/pull/806)
- Support dynamic certificate rotation with Kubernetes Secrets. [PR-807](https://github.com/nginx/nginx-gateway-fabric/pull/807)
- Support SupportedKinds in ListenerStatus. [PR-809](https://github.com/nginx/nginx-gateway-fabric/pull/809)

BUG FIXES:

- Set redirect port in location header according to the scheme. [PR-801](https://github.com/nginx/nginx-gateway-fabric/pull/801)
- Set proxy host header to the exact value of the request host header. [PR-827](https://github.com/nginx/nginx-gateway-fabric/pull/827)
- Ensure Prefix matching requires trailing slash. [PR-817](https://github.com/nginx/nginx-gateway-fabric/pull/817)

COMPATIBILITY:

- Gateway API version: `0.7.1`
- NGINX version: `1.25.x` \*
- Kubernetes version: `1.21+`

\*the installation manifests use the `nginx:1.25` image, which always points to the latest version of 1.25.x releases.

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-kubernetes-gateway:0.5.0`

## Release 0.4.0

_July 6, 2023_

This release brings:

- Support for more features of the Gateway API resources. See the [Gateway Compatibility doc](https://github.com/nginx/nginx-gateway-fabric/blob/v0.4.0/docs/gateway-api-compatibility.md)
- Support for running the conformance test suite. See the [Conformance tests README](https://github.com/nginx/nginx-gateway-fabric/blob/v0.4.0/conformance/README.md).
- Defined Enhancement Proposal process for NGINX Kubernetes Gateway project. See the [Enhancement Proposal README](https://github.com/nginx/nginx-gateway-fabric/blob/v0.4.0/docs/proposals/README.md).
- Improved developer documentation for contributing to the project. See the [Development quickstart](https://github.com/nginx/nginx-gateway-fabric/blob/v0.4.0/docs/developer/quickstart.md).
- Architecture document that explains how NGINX Kubernetes Gateway works at a high level. See the [Architecture doc](https://github.com/nginx/nginx-gateway-fabric/blob/v0.4.0/docs/architecture.md)
- Miscellaneous enhancements and bug fixes.

FEATURES:

- Allow empty sectionName in HTTPRoute parentRef. [PR-626](https://github.com/nginx/nginx-gateway-fabric/pull/626)
- Exact PathMatch support for HTTPRoutes. [PR-603](https://github.com/nginx/nginx-gateway-fabric/pull/603)
- Set ResolvedRefs condition to true on HTTPRoutes. [PR-645](https://github.com/nginx/nginx-gateway-fabric/pull/645)
- Set gateway Pod IP as GatewayStatus address. [PR-638](https://github.com/nginx/nginx-gateway-fabric/pull/638)
- Set Accepted condition type on Gateway status. [PR-633](https://github.com/nginx/nginx-gateway-fabric/pull/633)
- Drop unrequired capabilities from containers. [PR-677](https://github.com/nginx/nginx-gateway-fabric/pull/677)
- Update route condition where listener is not found. [PR-675](https://github.com/nginx/nginx-gateway-fabric/pull/675)
- Set Gateway Programmed condition. [PR-658](https://github.com/nginx/nginx-gateway-fabric/pull/658)
- AllowedRoutes support for Listeners. [PR-721](https://github.com/nginx/nginx-gateway-fabric/pull/721)
- Support custom listener ports. [PR-745](https://github.com/nginx/nginx-gateway-fabric/pull/745)
- Add support for RequestHeaderModifier for HTTPRouteRule objects. [PR-717](https://github.com/nginx/nginx-gateway-fabric/pull/717)
- Add wildcard hostname support. [PR-769](https://github.com/nginx/nginx-gateway-fabric/pull/769)
- Add Programmed status for listener. [PR-786](https://github.com/nginx/nginx-gateway-fabric/pull/786)
- ReferenceGrant from Gateway to Secret. [PR-791](https://github.com/nginx/nginx-gateway-fabric/pull/791)

BUG FIXES:

- Set upstream zone size to 512k. [PR-609](https://github.com/nginx/nginx-gateway-fabric/pull/609)
- Allow empty HTTPRoute hostnames. [PR-650](https://github.com/nginx/nginx-gateway-fabric/pull/650)
- Allow long server names. [PR-651](https://github.com/nginx/nginx-gateway-fabric/pull/651)
- Add in required capabilities for writing TLS secrets. [PR-718](https://github.com/nginx/nginx-gateway-fabric/pull/718)
- Fix binding to multiple listeners with empty section name. [PR-730](https://github.com/nginx/nginx-gateway-fabric/pull/730)
- Add timeout and retry logic for finding NGINX PID file. [PR-676](https://github.com/nginx/nginx-gateway-fabric/pull/676)
- Prioritize method matching. [PR-789](https://github.com/nginx/nginx-gateway-fabric/pull/789)
- Add NewListenerInvalidRouteKinds condition. [PR-799](https://github.com/nginx/nginx-gateway-fabric/pull/799)
- Set ResolvedRefs/False/InvalidKind condition on the HTTPRoute if a BackendRef specifies an unknown kind. [PR-800](https://github.com/nginx/nginx-gateway-fabric/pull/800)
- Set GatewayClass status for ignored GatewayClasses. [PR-804](https://github.com/nginx/nginx-gateway-fabric/pull/804)

DEPENDENCIES:

- Bump sigs.k8s.io/gateway-api from 0.7.0 to 0.7.1. [PR-711](https://github.com/nginx/nginx-gateway-fabric/pull/711)

COMPATIBILITY:

- Gateway API version: `0.7.1`
- NGINX version: `1.25.x` \*
- Kubernetes version: `1.21+`

\*the installation manifests use the `nginx:1.25` image, which always points to the latest version of 1.25.x releases.

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-kubernetes-gateway:0.4.0`

## Release 0.3.0

_April 24, 2023_

This release brings:

- Extensive validation of Gateway API resources for robustness, security and correctness. See the [validation doc](https://github.com/nginx/nginx-gateway-fabric/blob/v0.3.0/docs/resource-validation.md)
  for more details.
- Defined open-source development process for NGINX Kubernetes Gateway project. See the [Issue lifecycle doc](https://github.com/nginx/nginx-gateway-fabric/blob/v0.3.0/ISSUE_LIFECYCLE.md).
- Miscellaneous enhancements and bug fixes.

FEATURES:

- Report proper Conditions in status of HTTPRoute and Gateway when GatewayClass is invalid or doesn't exist. [PR-576](https://github.com/nginx/nginx-gateway-fabric/pull/576)
- Implement NKG-specific field validation for GatewayClasses. [PR-295](https://github.com/nginx/nginx-gateway-fabric/pull/495)
- Implement NKG-specific field validation for HTTPRoutes. [PR-455](https://github.com/nginx/nginx-gateway-fabric/pull/455)
- Implement NKG-specific field validation for Gateways. [PR-407](https://github.com/nginx/nginx-gateway-fabric/pull/407)
- Run webhook validation rules inside NKG control plane. [PR-388](https://github.com/nginx/nginx-gateway-fabric/pull/388)
- Make NGINX error log visible in NGINX container logs. [PR-319](https://github.com/nginx/nginx-gateway-fabric/pull/319)
- Always generate a root "/" location block in NGINX config to handle unmatched requests with 404 response. [PR-356](https://github.com/nginx/nginx-gateway-fabric/pull/356)

BUG FIXES:

- Fix HTTPRoute section name related bugs. [PR-568](https://github.com/nginx/nginx-gateway-fabric/pull/568)
- Fix Observed Generation for Gateway Status. [PR-351](https://github.com/nginx/nginx-gateway-fabric/pull/351)
- Fix status for parentRef with invalid listener in HTTPRoute. [PR-350](https://github.com/nginx/nginx-gateway-fabric/pull/350)
- Fix initContainer failure during pod restart. [PR-337](https://github.com/nginx/nginx-gateway-fabric/pull/337).
  Thanks to [Tom Plant](https://github.com/pl4nty)
- Generate default http server in NGINX if http listener exists in Gateway. [PR-320](https://github.com/nginx/nginx-gateway-fabric/pull/320)

DEPENDENCIES:

- Bump sigs.k8s.io/gateway-api from 0.6.0 to 0.6.2. [PR-471](https://github.com/nginx/nginx-gateway-fabric/pull/471)

COMPATIBILITY:

- Gateway API version: `0.6.2`
- NGINX version: `1.23.x` \*
- Kubernetes version: `1.21+`

\*the installation manifests use the `nginx:1.23` image, which always points to the latest version of 1.23.x releases.

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-kubernetes-gateway:0.3.0`

## Release 0.2.0

_October 25, 2022_

This release extends the support of the features of the Gateway API resources.

FEATURES:

- Support the Pod IPs instead of the virtual IP of a Service in the NGINX upstream. Additionally, NGINX Gateway
  Fabric will pick up any changes to the Pod IPs and update the NGINX upstream
  accordingly. [PR-221](https://github.com/nginx/nginx-gateway-fabric/pull/221)
- Support the redirect filter in an HTTPRoute rule. [PR-218](https://github.com/nginx/nginx-gateway-fabric/pull/218)
- Support weights in backendRefs in the HTTPRoute (traffic splitting). [PR-261](https://github.com/nginx/nginx-gateway-fabric/pull/261)
- Support the ObservedGeneration field in the HTTPRoute status. [PR-254](https://github.com/nginx/nginx-gateway-fabric/pull/254)

BUG FIXES:

- Do not require the namespace in the `--gateway-ctlr-name` cli argument. [PR-235](https://github.com/nginx/nginx-gateway-fabric/pull/235)
- Ensure NGINX Kubernetes Gateway exits gracefully during shutdown. [PR-250](https://github.com/nginx/nginx-gateway-fabric/pull/250)
- Handle query param names in case-sensitive way. [PR-220](https://github.com/nginx/nginx-gateway-fabric/pull/220)

DEPENDENCIES:

- Use the latest NGINX 1.23 image. [PR-275](https://github.com/nginx/nginx-gateway-fabric/pull/275)
- Bump sigs.k8s.io/gateway-api from 0.5.0 to 0.5.1 [PR-251](https://github.com/nginx/nginx-gateway-fabric/pull/251)

COMPATIBILITY:

- Gateway API version: `0.5.1`
- NGINX version: `1.21.x` \*
- Kubernetes version: `1.21+`

\*the installation manifests use the `nginx:1.21` image, which always points to the latest version of 1.21.x releases.

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-kubernetes-gateway:0.2.0`

## Release 0.1.0

_August 22, 2022_

This is an initial release of NGINX Kubernetes Gateway project.

The release includes:

- A control plane agent (a Kubernetes controller) that updates date plane (NGINX) configuration based on the state of
  the resources in the cluster.
- Support for NGINX as a data plane.
- Kubernetes manifests for a Deployment with a single Pod with the control plane and data plane containers as well as
  Services to enable external connectivity to that Pod.
- Support for a subset of features of GatewayClass, Gateway and HTTPRoute resources (see the [Gateway API Compatibility doc](https://github.com/nginx/nginx-gateway-fabric/blob/v0.1.0/README.md)).

We expect that the architecture of NGINX Kubernetes Gateway -- the number of pods and containers and their
interaction -- will change as the project evolves.

NGINX Kubernetes Gateway is ready for experimental usage. We included
the [docs](https://github.com/nginx/nginx-gateway-fabric/tree/v0.1.0/docs) as well
as [examples](https://github.com/nginx/nginx-gateway-fabric/tree/v0.1.0/examples).

If you'd like to give us feedback or get involved, see
the [README](https://github.com/nginx/nginx-gateway-fabric) to learn how.

COMPATIBILITY:

- Gateway API version: `0.5.0`
- NGINX version: `1.21.3`
- Kubernetes version: `1.19+`

CONTAINER IMAGES:

- Control plane: `ghcr.io/nginxinc/nginx-kubernetes-gateway:0.1.0`

# Enhancement Proposal-6334: MCP Gateway -- MCPRoute, Routing and Server Health

- Issue: https://github.com/nginx/nginx-gateway-fabric/issues/6334
- Status: Provisional

## Summary

This Enhancement Proposal defines how NGINX Gateway Fabric (NGF) exposes MCP (Model Context Protocol) servers
through client-facing MCP endpoints. `MCPRoute` is a new route kind whose `rules` are independent merged
endpoints, each selected by an exact path and optionally narrowed by request headers, whose `backendRefs` are
that endpoint's members: the gateway proxies the Streamable HTTP transport to them, names every tool and prompt
`<prefix>__<name>` and every resource URI `<prefix>+<uri>` and routes by that prefix, answers the four list
methods with one merged list whose URIs can all be read back through the endpoint, and probes each member with
the protocol's mandatory `server/discover`, reporting the outcome in status. Nothing is stored along the way:
merged lists are assembled per request, and status answers only what a client call cannot -- whether each member
is reachable from the pods that serve the endpoint.

## Goals

- Merge multiple MCP servers (`Service`s or `Backend`s) into one client-facing endpoint with `MCPRoute`: each
  `rules[]` entry is an endpoint selected by an exact path and optional header matches, and its `backendRefs` are the members -- up
  to 16, no per-tool configuration. Route-targeting NGF policies add `MCPRoute` to their accepted target kinds,
  so MCP traffic gets the same coverage as HTTP traffic.
- Proxy the Streamable HTTP transport at protocol version 2026-07-28 with no configuration required: JSON-RPC,
  per-request SSE, the long-lived `subscriptions/listen` stream, and the transport's metadata headers.
- Classify requests from those headers -- `MCP-Protocol-Version`, `Mcp-Method`, `Mcp-Name` -- with header matching
  alone, and reject non-conforming traffic (missing version or method header, a version other than 2026-07-28,
  any method other than `POST`) from the route kind itself, where no operator can configure the checks away.
- Name every tool and prompt `<prefix>__<name>` and every resource URI `<prefix>+<uri>` from
  `backendRefs[*].prefix`, route `tools/call`, `prompts/get`, `resources/read` and `completion/complete` from the
  prefix alone, and verify `Mcp-Name` and the body's name or URI agree before rewriting either.
- Answer `tools/list`, `prompts/list`, `resources/list` and `resources/templates/list` with one merged list
  built per request, rewrite every URI the endpoint shows so the same read succeeds through it, answer
  `server/discover` as the endpoint itself, and refuse the one method it does not merge with 404
  `Method not found`.
- Inject per-member credentials from a Secret into requests to that member only.
- Probe every member with `server/discover` over the path client traffic takes, classifying failures as
  unreachable versus answering-but-wrong-protocol-version, and report per-member last-success time and a
  per-Gateway health condition in status. Health checking never blocks or alters data-plane configuration.
- Implement `MCPRoute` in NGF under `gateway.nginx.org/v1alpha1` and propose it upstream to the Gateway API route
  set, aligned with [kube-agentic-networking](https://github.com/kubernetes-sigs/kube-agentic-networking).

## Non-Goals

- **Tool allow/deny lists and per-caller access control.** The
  [MCP access policy proposal](mcp-access-policy.md), which the
  [Access Control Policy proposal](access-control.md) already reserved as future work.
- **Merging change notifications.** The [notifications proposal](mcp-notifications.md); `subscriptions/listen`
  stays refused on multi-member endpoints meanwhile.
- **Rewriting URIs inside opaque payloads.** `structuredContent` and `_meta` keys other than `ui.resourceUri`
  are server payload the gateway does not interpret.
- **Renaming the resource `name` field.** Only URIs are rewritten; `name` and `title` stay the server's display
  data.
- **Client-side direct fetch of resource URIs.** Every URI on the endpoint carries a prefix, `https` ones
  included, so a read is always served by the owning member -- the trade that makes cross-member reads
  routable.
- **Caching the merged list, renaming tools, and a gateway-side inventory.** Lists are built live and names
  are reported as prefixed; these are open questions, not goals.
- **Merging across rules or `MCPRoute`s.** Each rule is its own endpoint; merging happens within one rule.
- **Matching on MCP headers to pick a member.** Rules match on path and ordinary headers; `Mcp-Method`,
  `Mcp-Name` and `MCP-Protocol-Version` are rejected in matches, because the prefix already chooses the member
  and the merged lists require every member to answer every list method.
- **The reporting channel's wire format.** Its own design; this proposal fixes only what is reported and by whom.
- **Metrics, dashboards and alerting for MCP traffic** (separate epic); this proposal fixes only the shape of the
  spans MCP requests produce.
- **Protocol versions other than 2026-07-28.** Only the latest version is supported; older versions may be added
  in a future release.
- **Browser clients.** MCP servers are accessed by agents, not browsers, so there is no CORS support and an
  `OPTIONS` preflight gets 405 like every method other than `POST`.
- **Substitute health checks for other upstreams** (`UpstreamSettingsPolicy` checks keep their current role)
  and **`stdio`-based servers**.

## Introduction

MCP is a JSON-RPC 2.0 protocol that lets an AI application discover and invoke the tools a server exposes. At
protocol version 2026-07-28 it is stateless: every request carries its protocol version and client identity in
`_meta` and stands entirely on its own. Over HTTP the Streamable HTTP transport POSTs each request to one URL and
returns a JSON response or a request-scoped SSE stream, and `subscriptions/listen` opens a long-lived stream.

The transport is gateway-friendly: it mirrors the fields that identify a request -- the JSON-RPC `method` into
`Mcp-Method`, and a tool, resource or prompt name into `Mcp-Name` -- so intermediaries can route without parsing
the body. Even so, an application developer pointing an `HTTPRoute` at MCP servers hits a wall:

| Problem | Why HTTPRoute can't solve it | What this proposal does |
| -------- | ---------------------------- | ----------------------- |
| 4 MCP servers, 40+ tools, one endpoint | Per-tool `Mcp-Name` matches must be written and updated by hand | Every name becomes `<prefix>__<tool>` and dispatch is a prefix lookup |
| A client calls `tools/list` and expects one list | HTTPRoute proxies to one backend; it can't call four and merge | The gateway calls every member and merges one response |
| A member adds a tool, or a team adds a server | Match rules are static; someone has to notice | The member table is generated from `backendRefs`, so the next list carries the change |
| Each member has its own credential | One rule, one transformation shared by whoever matches it | Each upstream request carries only its own member's credential |
| A client wants to know which server a tool belongs to | Nothing in the route says | The name says it: `github__create_issue` |
| Two servers both list `file:///README.md` | A read cannot say which one is meant | URIs reach the client prefixed -- `docs+file:///README.md`, `wiki+file:///README.md` -- and the prefix picks the member |
| A tool result links a URI the endpoint cannot route back | The gateway forwards whatever the server wrote | Every URI leaving the endpoint is rewritten to its prefixed form, and the follow-up read routes by that prefix |

Two protocol properties make the rest tractable: the mirrored headers choose a destination without the body, and
servers must reject a request whose headers and body disagree -- this proposal edits that field, so it takes
responsibility for the check too.

### The MCP series

This is the first of four MCP proposals; each builds only on what came before:

1. **This proposal** -- endpoint model, Streamable HTTP proxying, header-based classification, credential
   injection, prefixed routing of tools, prompts, resources and completion, the merged lists, and
   `server/discover` health.
2. **[MCP access rules in `AccessPolicy`](mcp-access-policy.md)** -- the hard floor, enforced on calls and
   lists, closed-unless-named for every category.
3. **[Caller identity sources](mcp-caller-identity.md)** -- claim-derived tool permissions, fail-closed default.
4. **[Merged change notifications](mcp-notifications.md)** -- one `subscriptions/listen` stream fed by one per
   server.

## API, Customer Driven Interfaces, and User Experience

### MCPRoute

`MCPRoute` is proposed as a new route kind in the Gateway API route set, alongside `HTTPRoute` and `GRPCRoute`.
Its `rules` are independent merged endpoints sharing the route's hostnames, each selected the way `HTTPRoute`
rules are: an exact path, optionally narrowed by header matches. A rule's `backendRefs` *are* the members, so
aggregation is stated rather than hidden and the transport conformance checks belong to the kind itself. Until
upstream accepts the kind, NGF serves it under `gateway.nginx.org/v1alpha1`:

```go
// MCPRouteSpec defines the desired state of MCPRoute.
type MCPRouteSpec struct {
	// ParentRefs references the Gateways this route attaches to. Declared
	// directly, rather than by embedding CommonRouteSpec, so it carries the
	// standard-channel HTTPRoute validations and omits the experimental
	// useDefaultGateways field.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:XValidation:message="sectionName must be specified when parentRefs includes 2 or more references to the same parent",rule="..."
	// +kubebuilder:validation:XValidation:message="sectionName must be unique when parentRefs includes 2 or more references to the same parent",rule="..."
	ParentRefs []gatewayv1.ParentReference `json:"parentRefs,omitempty"`

	// Hostnames qualifies this route's endpoints, as on HTTPRoute. When
	// omitted, the route takes the hostname of the listener it attaches to.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=16
	Hostnames []gatewayv1.Hostname `json:"hostnames,omitempty"`

	// Rules are independent merged endpoints sharing the route's hostnames,
	// selected by their matches. Rule order breaks ties between equally
	// specific matches.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	// +listType=atomic
	// +kubebuilder:validation:XValidation:message="Rule name must be unique within the route",rule="self.all(l1, !has(l1.name) || self.exists_one(l2, has(l2.name) && l1.name == l2.name))"
	Rules []MCPRouteRule `json:"rules"`
}

// MCPRouteRule is one merged endpoint: its matches select it, its backendRefs
// are its members.
//
// +kubebuilder:validation:XValidation:message="backendRef prefix, or its name when prefix is omitted, must start with a lowercase letter, contain only lowercase letters, digits and hyphens, not end with a hyphen, and be at most 63 characters",rule="!has(self.backendRefs) || self.backendRefs.all(b, (has(b.prefix) ? b.prefix : b.name).matches('^[a-z]([-a-z0-9]*[a-z0-9])?$') && size(has(b.prefix) ? b.prefix : b.name) <= 63)"
// +kubebuilder:validation:XValidation:message="backendRef prefixes, or their names when prefix is omitted, must be unique within the rule",rule="!has(self.backendRefs) || self.backendRefs.all(b1, self.backendRefs.exists_one(b2, (has(b1.prefix) ? b1.prefix : b1.name) == (has(b2.prefix) ? b2.prefix : b2.name)))"
//nolint:lll
type MCPRouteRule struct {
	// Name is the name of the route rule. It MUST be unique within the Route.
	// Policies target rules by this name, and it identifies the rule in status.
	Name gatewayv1.SectionName `json:"name"`

	// Matches select this rule; a request matching several rules gets the
	// HTTPRoute precedence -- more header matches wins, then rule order.
	// Precedence against other route kinds on the same path is settled by
	// testing; see "Route precedence".
	//
	// If no matches are specified, the default is an exact path match on "/".
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:default={{path:{type: "Exact", value: "/"}}}
	Matches []MCPRouteMatch `json:"matches,omitempty"`

	// Filters process the rule's requests before they are forwarded,
	// mirroring the HTTPRoute ExtensionRef pattern.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=16
	Filters []MCPRouteFilter `json:"filters,omitempty"`

	// BackendRefs are this endpoint's members -- not a weighted traffic
	// split. With one entry the gateway forwards to it; with more it prefixes
	// tool names and routes by prefix. Not keyed by name, as on HTTPRoute: team-a/github and team-b/github
	// are different members. As with HTTPRoute, a request matching a rule
	// with no backendRefs receives a 500 response.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=16
	BackendRefs []MCPRouteBackendRef `json:"backendRefs,omitempty"`
}

// MCPRouteMatch selects a rule: an exact endpoint path, optionally narrowed by
// ordinary request headers.
//
// +kubebuilder:validation:XValidation:message="MCP route matches cannot match MCP transport headers",rule="!has(self.headers) || self.headers.all(h, !(h.name.lowerAscii() in ['mcp-method', 'mcp-name', 'mcp-protocol-version']))"
//nolint:lll
type MCPRouteMatch struct {
	// Path is the endpoint URL clients POST JSON-RPC requests to. Exact only:
	// an MCP client is configured with one URL, so a prefix match would
	// accept sub-paths no client sends and turn a typo into a live endpoint.
	// The embedded type defaults to PathPrefix, so the type must be written.
	// When omitted, the path is an exact match on "/".
	// +kubebuilder:validation:XValidation:message="MCP route path matches must be type Exact",rule="has(self.type) && self.type == 'Exact'"
	// +kubebuilder:validation:XValidation:message="path value must start with / and must not contain whitespace, {, }, ;, $ or \\",rule="!has(self.value) || self.value.matches('^/[^\\\\s{};$\\\\\\\\]*$')"
	// +optional
	// +kubebuilder:default={type: "Exact", value: "/"}
	Path *gatewayv1.HTTPPathMatch `json:"path,omitempty"`

	// Headers are ANDed with the path and with each other. They select an
	// endpoint; they are not access control -- a header the client chooses is
	// a route hint, and AccessPolicy or a filter is what restricts a caller.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=16
	Headers []gatewayv1.HTTPHeaderMatch `json:"headers,omitempty"`
}

// MCPRouteFilter references request processing to apply to one rule's endpoint.
//
// +kubebuilder:validation:XValidation:message="filter.extensionRef must be specified for ExtensionRef filter.type",rule="!(!has(self.extensionRef) && self.type == 'ExtensionRef')"
//nolint:lll
type MCPRouteFilter struct {
	// ExtensionRef references an implementation filter such as an
	// AuthenticationFilter.
	// +optional
	ExtensionRef *gatewayv1.LocalObjectReference `json:"extensionRef,omitempty"`

	// Type is the type of the filter. Only ExtensionRef is supported.
	// +required
	Type MCPRouteFilterType `json:"type"`
}

// MCPRouteBackendRef names one member and its endpoint-side attributes.
type MCPRouteBackendRef struct {
	// BackendObjectReference identifies the member with the same fields and
	// rules as an HTTPRoute backendRef: group, kind, name, namespace and
	// port. A member is a Service (internal or ExternalName) or a Backend
	// with protocol MCP. Namespace defaults to the route's namespace, a cross-namespace
	// reference needs a ReferenceGrant, and a Service reference needs a
	// port. There is no weight: members are merged, not a traffic split.
	gatewayv1.BackendObjectReference `json:",inline"`

	// Prefix is the member's tool-name prefix; tool names read
	// <prefix>__<tool>. Unique within the rule; the underscore-free pattern
	// is what makes prefixes parseable. Defaults to Name, which must then
	// satisfy the same pattern and length.
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	Prefix *string `json:"prefix,omitempty"`

	// Path is the member's MCP endpoint path; requests are rewritten to it.
	// Defaults to "/".
	// +optional
	// +kubebuilder:validation:MaxLength=1024
	// +kubebuilder:validation:Pattern=`^(/[A-Za-z0-9\-._~!&'()*+,/:@=]*)$`
	Path *string `json:"path,omitempty"`

	// Credentials is a credential injected into requests to this member
	// only. It replaces any other Authorization header on those requests.
	// +optional
	Credentials *MemberCredentials `json:"credentials,omitempty"`

	// HealthCheck controls health probing for this member.
	// +optional
	HealthCheck *MCPHealthCheck `json:"healthCheck,omitempty"`
}

// MemberCredentials names the credential to inject into requests for one member.
type MemberCredentials struct {
	// SecretRef names a Secret in the route's namespace. Local, like every
	// Secret reference in the API, so a member cannot read across namespaces.
	SecretRef LocalObjectReference `json:"secretRef"`
}

// MCPHealthCheck configures the server/discover health probe for one member.
type MCPHealthCheck struct {
	// Interval between probes. Defaults to "1m"; 10s floor, because every NGINX
	// pod probes independently. The floor is a new rule in the Go validator
	// that handles Duration fields.
	// +optional
	Interval *Duration `json:"interval,omitempty"`
}
```

Everything an endpoint does is derived from its rule's `backendRefs`: no other spec or status field records what
an endpoint exposes. Members are referenced the way an HTTPRoute references its backends: a Kubernetes
`Service`, or a `Backend` with `protocol: MCP`. An `ExternalName` Service also reaches a server outside the
cluster and, as for HTTPRoute, needs a DNS resolver in the Gateway's NginxProxy, but it carries no TLS settings;
a `Backend` pins and verifies the external hostname:

```yaml
apiVersion: v1
kind: Service
metadata:
  name: github-mcp
spec:
  selector:
    app: mcp-github
  ports:
  - port: 8080
---
apiVersion: gateway.networking.k8s.io/v1
kind: Backend
metadata:
  name: copilot-mcp
spec:
  type: ExternalHostname
  protocol: MCP
  port:
    number: 443
  externalHostname:
    hostname: api.githubcopilot.com
  tls:
    mode: ServerOnly
    validation:
      caCertificateRefs:
      - group: ""
        kind: ConfigMap
        name: copilot-ca
      hostname: api.githubcopilot.com
```

```yaml
apiVersion: gateway.nginx.org/v1alpha1
kind: MCPRoute
metadata:
  name: team-tools
spec:
  parentRefs: [{name: prod-gateway}]
  rules:
  - name: default
    matches: [{path: {type: Exact, value: /mcp/tools}}]
    filters:
    - type: ExtensionRef
      extensionRef: {group: gateway.nginx.org, kind: AuthenticationFilter, name: corp-jwt}
    backendRefs:
    - name: github-mcp
      port: 8080
      prefix: github
      path: /mcp
    - group: gateway.networking.k8s.io
      kind: Backend
      name: copilot-mcp
      prefix: copilot
      path: /mcp
      credentials:
        secretRef:
          name: copilot-pat
      healthCheck:
        interval: 30s
```

The credential Secret carries a single `token` data key whose value is the raw Bearer token. The controller
sets the `Authorization` header to `Bearer <token>` on proxied requests to this member:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: copilot-pat
type: Opaque
data:
  token: <base64-encoded PAT>
```

Clients of that endpoint see `github__create_issue` and `copilot__search_code`, and neither member learns the
other exists or receives the other's credential.

Because rules are independent endpoints, two teams' server sets can share one route -- their hostnames,
`parentRefs` and future route-level policy stay written once -- while keeping their own URLs, filters and
status:

```yaml
apiVersion: gateway.nginx.org/v1alpha1
kind: MCPRoute
metadata:
  name: tenant-tools
spec:
  parentRefs: [{name: prod-gateway}]
  hostnames: [mcp.example.com]
  rules:
  - name: team-a
    matches: [{path: {type: Exact, value: /mcp/team-a}}]
    filters:
    - type: ExtensionRef
      extensionRef: {group: gateway.nginx.org, kind: AuthenticationFilter, name: team-a-jwt}
    backendRefs: [{name: github-mcp, port: 8080, prefix: github}]
  - name: team-b
    matches: [{path: {type: Exact, value: /mcp/team-b}}]
    filters:
    - type: ExtensionRef
      extensionRef: {group: gateway.nginx.org, kind: AuthenticationFilter, name: team-b-jwt}
    backendRefs: [{name: jira-mcp, port: 8080, prefix: jira}]
```

A header-narrowed variant -- one path, two server sets picked by a client-supplied header -- is written
the same way with `matches: [{path: ..., headers: [{name: X-Tenant, value: team-a}]}]`. A header is chosen by
the client, so it is a route hint, not a fence: what keeps tenants apart is each rule's filter or an
`AccessPolicy` targeting the rule.

### Credential injection

Each member's credential is read from the `token` data key of a Secret in the route's namespace. The reference carries a name and no namespace, so another namespace's Secret cannot be named at all. The controller sets the `Authorization` header to `Bearer <token>` on proxied requests to that member. A client-supplied `Authorization` header is stripped first, the value reaches the data plane as a secret file ID rather than directive text so it never appears in `nginx.conf`, and it never reaches status, events or logs. A member without a credential also has the client's `Authorization` header stripped, so a token sent to the gateway never leaks to a member. The multi-member fan-out reuses this path unchanged.

The Secret is handled the way existing policies and authentication filters handle theirs, with no special case.
The credential wins over every other `Authorization` header on the member's requests, including one an
`ExtensionRef` filter adds (a JWT `AuthenticationFilter` claim can set `proxySetHeader: Authorization`). NGINX
forwards every `proxy_set_header` it is given, so the member's location carries exactly one `Authorization`: the
credential. A filter's `Authorization` header that is dropped this way is reported on the route as an
`UnsupportedField` warning naming the rule and the filter.

A missing or unusable Secret is treated like an invalid backend. The route stays `Accepted`, its `ResolvedRefs`
condition is `False` with reason `SecretNotFound` when the Secret does not exist, or `InvalidSecret` when it exists
but its `token` key is missing, empty or malformed, and that member is not programmed with a credential it does
not have: requests for it get 500, as an invalid backend's share does today.

### Status

Status is the standard route status -- per-Gateway `parents` entries with `Accepted`, plus `ResolvedRefs` for
reference failures (reasons `BackendNotFound`, `InvalidKind`, `InvalidMemberProtocol`, `InvalidSecret`,
`RefNotPermitted`, `SecretNotFound`) -- beside one
MCP-specific field. `MCPRoute` is one of the default `supportedKinds` of every HTTP and HTTPS listener, so a
listener without `allowedRoutes.kinds` accepts it, and a listener whose `allowedRoutes.kinds` omits it rejects
the route.

```go
// MCPRouteStatus is the standard route status plus per-member health.
type MCPRouteStatus struct {
	// RouteStatus -- the per-Gateway parents entries -- is embedded as the
	// Gateway API defines it.
	// ...

	// Members is the per-member health status, one entry per member of every
	// rule, so its cap is the rule cap times the member cap.
	// +kubebuilder:validation:MaxItems=128
	// +listType=map
	// +listMapKey=rule
	// +listMapKey=prefix
	// +optional
	Members []MCPMemberStatus `json:"members,omitempty"`
}

// MCPMemberStatus reports the health state of one member of one rule.
type MCPMemberStatus struct {
	// Rule is the name of the rule in spec.rules that the member belongs to.
	Rule string `json:"rule"`

	// Prefix matches the member's effective prefix within that rule.
	// +kubebuilder:validation:MaxLength=63
	Prefix string `json:"prefix"`

	// LastSuccessTime is when a probe of this member last succeeded on any
	// pod; absent while no probe has ever succeeded.
	// +optional
	LastSuccessTime *metav1.Time `json:"lastSuccessTime,omitempty"`
}
```

Each `parents` entry gains `gateway.nginx.org/MembersReachable`, following the newer
`gateway.nginx.org/WAFPolicyAffected` convention, reflecting what that Gateway's own pods observe:

| Reason | Meaning |
| ------ | ------- |
| `Reachable` | Every member's latest probe succeeded. |
| `Unreachable` | At least one member's latest probe failed to get a usable answer; the name is in the message. |
| `UnsupportedProtocolVersion` | No member is unreachable, but at least one answers `server/discover` without supporting 2026-07-28. |

`Unreachable` outranks `UnsupportedProtocolVersion`, and the message names every affected member as
`<rule index>/<prefix>`, or `<rule name>/<prefix>` when the rule is named. Health is per Gateway because each Gateway's pods reach the members through their own
configuration, while `members` merges across pods: the newest successful report wins. A member that is a
member of two rules is probed once per rule, because the rules can give it different credentials and paths.
Entries are fixed-size and hold no member-supplied text, so 128 of them stay far inside the etcd object limits.

```yaml
status:
  parents:
  - parentRef: {name: prod-gateway}
    conditions:
    - {type: Accepted, status: "True", reason: Accepted}
    - type: gateway.nginx.org/MembersReachable
      status: "False"
      reason: Unreachable
      message: 'Member "default/slack" is failing: upstream returned 503'
  members:
  - {rule: 0, prefix: github, lastSuccessTime: "2026-10-16T13:45:02Z"}
  - {rule: 0, prefix: slack, lastSuccessTime: "2026-10-16T13:31:07Z"}
```

A frozen `lastSuccessTime` is what tells "unreachable" from "removed". Following the repository's anti-churn
precedent (the WAF `BundleUpdated` condition), status is written only when reported state changed.

Attaching a policy to an `MCPRoute` also needs the controller to treat the kind as a route when it reports
attachment: `addPolicyAffectedStatusToTargetRefs` in `internal/controller/state/graph/policies.go` handles
`Gateway`, `HTTPRoute` and `GRPCRoute` today, so without an `MCPRoute` case a valid policy would be programmed
and enforced while its target showed no `*PolicyAffected` condition. One case in that shared switch covers
every route-targeting NGF policy, `AccessPolicy` included.

The route-targeting policies that accept `MCPRoute` are `AccessPolicy`, `ClientSettingsPolicy`,
`ProxySettingsPolicy`, `RateLimitPolicy` and `ObservabilityPolicy`. Their `targetRefs` use
group `gateway.nginx.org` for `MCPRoute` and keep `gateway.networking.k8s.io` for the other kinds. A policy
applies to the whole route, every rule included; none takes a `sectionName`. `ProxySettingsPolicy` caching is
not applied to an `MCPRoute`, since MCP responses are per-request and often streamed: the rest of the policy is
programmed, and its ancestor status reports `Programmed=True` with reason `PartiallyProgrammed` when caching is
enabled. The NGINX config generator decides this per location: when the policy has caching settings, MCP
locations include a separate copy of the policy without them, so a policy that targets both an `MCPRoute` and
another route keeps caching for the other route, even when the two share a host and path. MCP locations set
`proxy_cache off`, so caching from a Gateway-level `ProxySettingsPolicy` is not inherited either. NGF puts the
policies of all routes on a shared host and path in one location, so a policy on a route that shares a host and
path with an `MCPRoute`, or a policy on that `MCPRoute`, is rejected with `Accepted=False` and reason
`TargetConflict`, even when the routes are in different namespaces. Routes of other kinds keep the existing rule,
which only reports this conflict within one namespace. `PayloadProcessor` does not target `MCPRoute`, and a
Gateway-level one does not apply to MCP locations: the guardrails module doesn't parse MCP bodies and holds SSE
responses until the stream ends. `WAFPolicy` does not target `MCPRoute` yet. Policies on a member `Service`
(`UpstreamSettingsPolicy`, `BackendTLSPolicy`) apply as they do for any other route.

### Request handling

#### Transport gates and single-member forwarding

For each member, NGF generates a location along the lines of:

```nginx
location @mcp_github {
    proxy_http_version 1.1;
    proxy_buffering off;               # SSE default; a ProxySettingsPolicy value replaces it
    proxy_read_timeout 1h;             # long-lived streams; a ProxySettingsPolicy value replaces it
    proxy_set_header Authorization $mcp_github_credential;  # the only Authorization sent
    rewrite ^ /mcp break;              # the member's path
    proxy_pass http://<member upstream>;
}
```

The upstream comes from the member exactly as for an HTTPRoute backendRef -- a `Service`'s endpoints or resolved
external name, the selected pod set for an `EndpointSelector` `Backend`, resolved addresses with inline TLS for an
`ExternalHostname` one -- and NGF's normal load balancing applies. A `BackendTLSPolicy` targeting a member's
`Service` is honored the same way as for HTTPRoute: the gateway terminates TLS to that upstream using the
policy's CA certificates and hostname verification.

A `ProxySettingsPolicy` that targets the `MCPRoute` wins over these defaults: when it sets `buffering` or a read
timeout, its value is rendered instead, and each directive appears once per location, because a repeated one
fails the Gateway's configuration apply. A Gateway-level `ProxySettingsPolicy` does not replace them: its values
are inherited from the `server` block, and the location's own directives take precedence. With buffering on, SSE
still streams when the server sends `X-Accel-Buffering: no`. On a rule with several members, the policies of the
`MCPRoute` also apply to each member's internal list and call locations, the way they apply to other internal
locations. `ProxySettingsPolicy` applies only to the call locations: the `tools/list` fan-out keeps fixed timeouts
tied to the aggregator's list deadline, and buffering stays off there because the aggregator reads list responses
from memory. The aggregator location keeps its own `client_body_buffer_size`, since the aggregator reads request
bodies from memory: a `ClientSettingsPolicy` `body.bufferSize` applies to the member locations but not there.

Non-conforming traffic is rejected from the headers alone before it reaches any member: a POST without
`Mcp-Method`, or with an `MCP-Protocol-Version` other than 2026-07-28, gets a 400, and any method other than
`POST` gets a 405. Batch bodies are excluded twice over: the body must be a single request or notification, and a
batch has no single `method` to match. With one member that is the whole implementation for that rule -- nginx configuration
plus header matches, no new data-plane component: names pass through and responses return untouched.

There is no session to manage at 2026-07-28, so any request can go to any replica. Streams are just responses:
per-request SSE and `subscriptions/listen` flow through with buffering off by default (servers should also send
`X-Accel-Buffering: no`), their lifetime governed by `ProxySettingsPolicy` read timeouts.

### Routing across members

Within the selected rule -- prefixes are unique within a rule, never across rules, so the member table and every
decision below are the rule's own -- the transport gates run first, and then the three methods that mirror a
name into `Mcp-Name` -- `tools/call`, `prompts/get` and `resources/read` -- are handled the same way:

1. Read `Mcp-Name`, decoding the sentinel form if present, and split the name: at the first `__` for a tool or
   prompt, at the first `+` for a resource URI.
2. Look the prefix up in the member table. No such member: 400 `InvalidParams` (`-32602`), nothing sent upstream.
3. Compare the header against the body's `params.name` or `params.uri`, decoded the same way. Different: 400
   `HeaderMismatch` (`-32020`), the response the specification prescribes for this disagreement.
4. Strip the prefix from header and body. Nothing else is touched -- not `_meta`, the JSON-RPC id, `arguments`,
   `requestState` or `inputResponses`.
5. Forward through that member's location: path rewrite, credential, upstream, TLS.
6. Return the response with its resource URIs rewritten (below) and everything else byte-for-byte, JSON or
   per-request SSE.

Rewriting only one half would give the member a mismatch to reject, so both halves move together. Routing stays
header-driven -- the body is consulted only after the prefix has picked the member -- which is why none of this
needs [Body-Based Routing](body-based-routing.md).

`completion/complete` is the one method with no mirrored name: its reference lives in `params.ref`. Route it
inside the endpoint -- split a `ref/prompt` at the first `__`, a `ref/resource` at the first `+`, strip, and
forward. The body is size-capped like every body the module parses, and a malformed or memberless ref is refused
rather than forwarded. There is no fan-out: completions are ranked candidate values whose merge is meaningless,
and `params.ref` already names exactly one owner.

### Naming prompts and resource URIs

Prompt names are opaque strings, so the tool argument applies unchanged: `<prefix>__<prompt>`, and splitting at
the first separator is unambiguous because prefixes contain no underscore. Resource URIs are not opaque: clients
parse them, validate their schemes, and some render `ui://` specially, so the prefixed form must stay a
syntactically valid URI. An underscore is not legal in a URI scheme -- RFC 3986 defines a scheme as
`ALPHA *( ALPHA / DIGIT / "+" / "-" / "." )` -- so `docs__file:///README.md` is not a URI, while
`docs+file:///README.md` is an unregistered scheme every URI parser accepts. Two consequences carry the design:

- **The prefix pattern already makes a prefix a legal scheme.** `^[a-z]([-a-z0-9]*[a-z0-9])?$` demands the
  leading letter RFC 3986 requires of a scheme; a digit-leading name like `3d-models` is rejected at admission.
- **Splitting at the first `+` is unambiguous**: prefixes cannot contain a `+`, and original schemes that do
  survive intact -- `repos+git+ssh://...` splits into member `repos` and real URI `git+ssh://...`.

`ui://` gets an exception: the prefix goes in as the authority, because clients and MCP-UI render `ui://` links
on their authority -- `ui://chart-7` on member `charts` becomes `ui://charts/chart-7`, the rest being the
server's own URI.

| Member's own URI | URI the endpoint shows | Read routes to |
| ---------------- | ---------------------- | -------------- |
| `file:///srv/report.csv` on `data` | `data+file:///srv/report.csv` | `data` |
| `https://docs.example.com/oncall` on `docs` | `docs+https://docs.example.com/oncall` | `docs` |
| `git+ssh://git@github.com/acme/app.git` on `repos` | `repos+git+ssh://git@github.com/acme/app.git` | `repos` |
| `ui://chart-7` on `charts` | `ui://charts/chart-7` | `charts` |
| `notes/today` on `data` | omitted from lists; in responses, `data+notes/today` | `data` |

A scheme-less URI like `notes/today` is not a URI in the sense the specification's `AnyUri` type means, so the
merged lists do not advertise one -- the endpoint will not advertise what it considers malformed, logging the
condition once per discovery -- but inside responses, where a URI is the server's content rather than the
endpoint's advertisement, even a scheme-less URI gets its prefix so a link the server wrote stays readable back.
Templates are rewritten the same way, in front of the scheme: `data+file:///srv/{path}` carries the `{path}`
variable untouched -- a template variable never lives inside the scheme. The client expands, the gateway strips
the prefix, the server expands as it always has.

### Answering tools/list and server/discover

For each member that still has pages to give, the gateway issues a `tools/list` carrying the client's
`params._meta` and that member's upstream cursor, with the member's own credential and path. Replies arrive as
JSON or SSE; either is parsed. Each tool gets its prefix and pages are concatenated in `backendRefs` order, with
`ttlMs` the smallest value any member reported, `cacheScope` `private` if any member said `private`, and a
composite `nextCursor` while any member still has a page:

```json
{
  "resultType": "complete",
  "tools": [
    { "name": "github__create_issue", "description": "..." },
    { "name": "slack__post_message", "description": "..." }
  ],
  "ttlMs": 30000,
  "cacheScope": "private",
  "nextCursor": "eyJnIjoi..."
}
```

**The composite cursor** is one opaque token per client page recording the rule it was issued by, that
endpoint's generation and, for every member, its next upstream cursor or "finished". Members are handed back
only the cursor values they issued; the generation makes a cursor issued before `backendRefs` changed
unresumable, and a cursor replayed against a different rule is refused the same way -- a second endpoint's
pagination state is not resumable either. Both cases answer 400 `InvalidParams`, and the client re-lists.

A member that errors or times out mid-listing is dropped from that page and logged: a broken member costs its own
tools, not the endpoint. One client page costs at most one upstream page per member -- 16 requests, each under a
page-count and response-size cap, under one shared deadline.

`prompts/list`, `resources/list` and `resources/templates/list` merge with exactly this machinery -- the same
fan-out, `backendRefs`-order concatenation, hint merging, partial results and composite cursor, a member's
`-32601` counting as an empty contribution. The cursor records which list kind it was issued for, so a resource
cursor resumed against `prompts/list` is rejected.

`server/discover` is answered by the endpoint itself rather than forwarded: it reports the endpoint's own identity
and versions and advertises the `tools`, `prompts`, `resources` and `completions` capabilities, with no
`listChanged` and no `subscribe` until the [notifications proposal](mcp-notifications.md) merges the streams.
`subscriptions/listen` is the one method the endpoint does not merge, and it is refused with 404
`Method not found` (`-32601`) rather than forwarded to whichever member is first.

### Rewriting URIs in responses

Every URI the endpoint shows a client carries its prefix: the merged resource and template lists, a
`resources/read` result's contents, the `resource_link` and embedded `resource` blocks inside tool results and
prompt messages, and a tool's `_meta.ui.resourceUri` -- so whatever a client is shown can be read back through
the same endpoint. The gateway prefixes what it receives, so a member that emits a URI already prefixed as
another member's gets its own prefix applied on the way out and cannot forge a cross-member URI into a client's
view. `structuredContent` and other `_meta` keys are opaque server payload and stay as written.

### Health probing

```text
NGINX pod (MCP module) --server/discover--> each member
        | probe outcomes, over the agent channel
        v
control plane (leader) --> MCPRoute status
```

The specification provides exactly one probe and requires it of every server: `server/discover`. Because requests
are self-contained, a probe is one self-contained `POST` whose result lists the server's supported versions,
capabilities and identity:

```json
{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{}}
```

It is mandatory of every conforming server, cheap whatever the server's tool count, and protocol-aware, so the
reply settles the most common misconfiguration -- a server that does not support 2026-07-28 and would fail every
client call -- in a way reachability alone cannot.

Probing is implicit: once an `MCPRoute` is attached, every member of every rule is probed -- a member that
is a member of two rules is probed once per rule, since the rules can give it different credentials and paths.
Every interval, for each member, the module sends one `server/discover` POST carrying the member's credential
and metadata headers, rewritten to the member's `path`, with a per-probe timeout. The outcome is one of:

| Outcome | When |
| ------- | ---- |
| `succeeded` | The result lists 2026-07-28 in `supportedVersions`. |
| `unsupported-version` | A 400 `UnsupportedProtocolVersion`, or `supportedVersions` without 2026-07-28. |
| `unreachable` | Anything else: connect failure, timeout, non-2xx, unparseable body. |

Probes are jittered and back off on failure; the only state kept is when each member is next due. A lease in a
small shared-memory zone picks one worker per pod. Every pod probes independently, so a server sees one probe per
pod per interval -- hence the one-minute default and 10s floor.

Every pod reports each outcome over the agent channel: outcome, probe time, last-success time and a bounded reason
string, and nothing else from the response. The leader turns reports into status -- `members` keeps the newest
success across pods, `MembersReachable` marks a member failing only when every pod of that Gateway reports it
failing, and status is written only on content change. A restarted pod probes immediately, and a failed probe
never blocks configuration.

### Observability

One client request is the unit of work, so it is the unit of tracing. Measured against
nginx 1.31.10 with the OTel module, on the merged endpoint in
[examples/mcp](../../examples/mcp) ([findings](../../examples/mcp/findings.md)): a `tools/list`
that fans out to two members and a `tools/call` that redirects to one each export **one** span,
named `{mcp.method.name} {target}` -- `tools/call docs__search`. Subrequests and internal locations
add none.

**Attributes come from the body, without a module.** The #5695 mechanism -- the native JSON module's
`json_set` with `client_body_early_read`, then `otel_span_attr` -- fills `mcp.method.name`,
`jsonrpc.request.id`, `mcp.protocol.version`, `mcp.client.name`, `gen_ai.tool.name`,
`gen_ai.operation.name`, `nginx.upstream.status` and `nginx.upstream.response_time` on the request
span. Version and client name are read from `params._meta`, which 2026-07-28 requires on every
request, so nothing waits on an `initialize` handshake. That JSON module is already built into the
data-plane image (`--with-http_json_module`) in both the OSS and Plus builds. Names follow the
[MCP semantic conventions](https://github.com/open-telemetry/semantic-conventions-genai/blob/main/docs/gen-ai/mcp.md)
where it registers an attribute, and #5695's `nginx.upstream.*` where the body is the only source.

**Members have no span, and nothing in the endpoint can give them one.** The module treats an internal
request as its parent (`onRequestStart` declines `r->internal`, `getOtelCtx()` recovers the parent
context through the request pool's cleanup) and exposes no API for another module to open a child span,
so the fan-out is invisible: both members are handed the endpoint's own span ID, and the only per-member
signal is `nginx.upstream.status`/`nginx.upstream.response_time`, which a fan-out cannot fill per member
(measured empty on `tools/list`, where `$upstream_status` refers to the main request). Per-member latency
and per-member outcome -- what an operator of a merged endpoint asks first -- therefore wait on client
spans in the module ([nginx/nginx-otel#17](https://github.com/nginx/nginx-otel/issues/17)). Its open fix,
[PR #97](https://github.com/nginx/nginx-otel/pull/97), adds a per-`upstream` CLIENT span and covers upstream
calls made from subrequests, but implements only the span, not the attributes #17 also asks for; without them
the span will carry neither `mcp.method.name` nor the unprefixed tool name its own location knows.

**Two traps for whoever generates this configuration.** `otel_span_attr` and `otel_span_name` are read
from the location the request *ends* in, and `internalRedirect()` changes that location, so declaring
them on the endpoint alone loses the name and every custom attribute on `tools/call` -- they must be
included from the member call locations too. And the module emits every configured attribute on every
request, empty ones included (`gen_ai.tool.name: Str()` on a `tools/list`, `jsonrpc.request.id: Str()`
on a notification), where the conventions say those SHOULD NOT be captured; there is no config for
omitting one. Both are in the findings, both belong in the module request alongside client spans.

**Context is propagated by the endpoint, not by the module.** The conventions put `traceparent` in
`params._meta` and say a server SHOULD parent on it; the module extracts from HTTP headers only. So njs
stamps the module's own `00-$otel_trace_id-$otel_span_id-01` (there is no `$otel_traceparent`) into
`params._meta`, guarded: a client context carrying a different trace ID is left in place rather than
overwritten, because the exported span is parented to the HTTP header and rewriting the other half would
split the member from the trace the client is watching. A client that follows the conventions and sends
its context only in `_meta` is still orphaned -- closing that needs body extraction in the module.

**Health probes are not traced** -- the probe location sets `otel_trace off` (measured: three probes,
zero spans), because a probe is the gateway's work rather than a client's and would otherwise multiply
span count by members per pod per interval. Rejected requests are traced whether or not they reach a
member (405 and 400 each produced a span), which bounds what a probe-only client can generate through
the method map below.

**Span count is bounded by construction.** `mcp.method.name` is Required and names the span, so an
unbounded method value from a client becomes span cardinality. The endpoint maps the body's method
through the registry's 25 values plus `server/discover` and defaults everything else to `_OTHER`
(measured: `subscriptions/listen` exported as `_OTHER`).

**Metrics stay out of scope, and one convention is waiting on that epic.** The module exports traces only, so
the conventions' `mcp.server.operation.duration` histogram cannot be produced from configuration -- per-member
duration today is an attribute on a span that does not exist yet, which is a second reason client spans are the
first item in the module request.

### The data-plane module

Multi-member dispatch is the first MCP behavior in the series that is not plain nginx configuration plus header
matches, and it shares a home with probing: one new Rust dynamic module, loaded only when an `MCPRoute` is
attached, reusing the existing build pipeline and credential-file plumbing. The control plane renders everything
as directives -- per rule its mode and member table, and per member the endpoint, path, interval, protocol
version and the credential as a secret file ID. Keeping dispatch in the module is what avoids generating a match
rule per server-and-tool. Whether that dispatch is an internal request or a fresh request per member is open,
and tracing is the only thing that distinguishes the two today -- see
[Observability](#observability) and [Open Questions](#open-questions).

```nginx
# Indicative only: names and mechanism to be settled in implementation.
# One exact location per rule match; the module instance carries that rule's table.
location = /mcp/team-a {
    mcp_mode multi;                                  # single when the rule has one member
    mcp_server github @mcp_team_a_github;            # prefix -> member location
    mcp_health_interval 1m;                          # probing directives, same module
}
location = /mcp/team-b {
    mcp_mode single;
}
```

Rule selection itself stays in nginx: exact paths are exact locations, and when several rules share one path
the header matches resolve to the member table to use through a `map`, in the rule-precedence order above.
With one member the control plane renders `mcp_mode single` and no request-phase directives: the module still
runs probes, and requests stay on the nginx path above.

### Delivery

Application Developers write `MCPRoute`s, as they write every Gateway API route; the Cluster Operator controls
where they may attach through `allowedRoutes`. This proposal describes the end state; work lands in stories:

- [#6335](https://github.com/nginx/nginx-gateway-fabric/issues/6335): one member per rule, `Service` members only
  (internal or `ExternalName`). Only the first `backendRef` is used and the rest are ignored; names and responses
  pass through; no health checks.
- [#6380](https://github.com/nginx/nginx-gateway-fabric/issues/6380): several members, prefixes and merged lists.
- Health probing, and `Backend` members once NGF supports `XBackend`
  ([#5796](https://github.com/nginx/nginx-gateway-fabric/issues/5796)), follow.

### Open Questions

- **Route precedence against other route kinds.** An `MCPRoute` and an `HTTPRoute` or `GRPCRoute` can claim the
  same host and path. The rule is to be settled by testing real configurations, keeping
  [#6192](https://github.com/nginx/nginx-gateway-fabric/issues/6192) (original-hostname precedence) in mind. Today
  NGF merges an `HTTPRoute` and a `GRPCRoute` on the same host and path into one location set whose protocol is
  taken from whichever route is processed last,
  so `MCPRoute` should not join that merge without a defined rule.
  An `MCPRoute`'s Exact path takes that URL from any `PathPrefix` or `RegularExpression` route that covers it, the same as an Exact `HTTPRoute`, so non-MCP requests to it get the MCP 400 and 405 responses rather than reaching the other route.

- **Body validation as defense in depth.** Verifying the body's `method` against `Mcp-Method` would protect
  against a server that skips its own validation. The native JSON module is already built into the data-plane
  image and `json_set` with `client_body_early_read` was measured doing exactly this in prototyping, so what is
  left to settle is the buffering cost the [Body-Based Routing](body-based-routing.md) proposal carries, not
  whether it can be done.
- **Gateway-side name validation.** Checking calls against a maintained tool inventory means fetching it, keeping
  it fresh and setting a staleness cutoff; nothing here keeps such a store.
- **Agent reporting channel.** Message type, cadence and backpressure; payloads are fixed-size per member. Its own
  design, blocking implementation but not the API.
- **Outbound call mechanism for probes.** An internal-location request follows exactly the client path; a native
  client in the module reuses its connection stack at the cost of re-deriving upstream settings. Probes are not
  traced either way, so unlike member fan-out the choice is cost only.
- **Member spans, and what they cost.** Nothing inside the endpoint gives a member its own span: a subrequest
  inherits the endpoint's span ID and an internal redirect rewrites the endpoint's span, both measured. The one
  mechanism that produced real child spans was a fresh request to a listener bound inside the pod, at an extra hop
  per member -- measured to three members with JSON replies, leaving its connection and port cost at 16 members and
  its behavior with per-request SSE through `proxy_buffering off` unmeasured. Client spans in the module
  ([nginx/nginx-otel#17](https://github.com/nginx/nginx-otel/issues/17), open fix
  [PR #97](https://github.com/nginx/nginx-otel/pull/97)) would answer the latency and outcome question, but
  they carry no custom attributes, so the attribute half stays open.
- **A client-supplied `traceparent`.** Joining a trace the client started works over the HTTP header and was
  measured end to end. The conventions put the context in `params._meta` instead and the module reads headers only,
  so a client that follows them is parented to nothing: the endpoint starts its own trace while the member keeps the
  client's. Parenting on `_meta`, and linking the two contexts, is a module change rather than a config choice.
- **Disagreement policy.** The newest-successful merge, or per-pod views in status.
- **Name length.** A prefixed name can reach 193 characters, above the specification's recommendation and some
  tool-calling APIs' limits: leave it, or drop over-long tools with a status count.
- **Caching the merged list.** A cache keyed on endpoint generation removes the fan-out but cannot be shared
  across authorization contexts once per-caller rules land.
- **Request-body cost.** Rewriting `params.name` buffers every tool-call body; the cost on large `arguments`
  should be measured in prototyping.
- **Cancellation.** A client disconnect propagates by closing the upstream request; a POSTed
  `notifications/cancelled` names an id the gateway does not track, so it is acknowledged with 202 and dropped.
- **Merged list ordering.** `backendRefs` order is deterministic; ordering affects LLM prompt caching more than
  correctness.
- **`structuredContent` and other `_meta` keys may embed URIs.** The schema-named places plus `ui.resourceUri`
  are rewritten and the rest is left alone; whether a general `_meta` walk is worth the breakage risk to
  unrelated keys is open.
- **Advertising capabilities no member implements.** Empty lists beneath an unconditional advertisement is
  defensible; consulting members' own `server/discover` answers to trim it would put discovery freshness back in
  a client-visible path.
- **Prefixing the resource `name` field.** Not done here; agent-router does it. If client UIs turn out to
  identify resources by `name` rather than `uri`, this flips.
- **`PathPrefix` rule matches.** Exact only today: an MCP client POSTs to one URL, and a prefix match accepts
  sub-paths no client sends. If real servers need subtree paths, relaxing the CEL to allow `PathPrefix` is a
  widening, not a break.
- **Weighted traffic split inside a rule.** Canarying one member wants an optional per-member `weight` beside
  `backendRefs`; with rules already in place it is a field addition, not the restructure it would be on a flat
  spec.
- **Per-method timeouts.** The `subscriptions/listen` stream already wants a longer read timeout than ordinary
  requests, which `ProxySettingsPolicy` covers coarsely; a per-method setting waits for proof the difference is
  not enough.

## Use Cases

- As an Application Developer, I want NGF in front of a single MCP server to get authentication, rate limiting, TLS
  and observability on MCP traffic, with no per-tool configuration and no change to my server or clients, and to
  expose an out-of-cluster server with its credential injected at the gateway and verified TLS.
- As an Application Developer, I want one gateway endpoint that behaves exactly like a direct connection, and to
  tell which server a tool belongs to from its name alone.
- As an Application Developer, I want four teams' servers behind one URL, no per-tool rules, and a team's new tool to
  appear on the next client request with no configuration change.
- As an Application Developer, I want `/mcp/team-a` and `/mcp/team-b` to front different server sets with different
  authentication, in one `MCPRoute`: two rules, each with its own path, filter and members, and one hostname and
  gateway reference written once.
- As an Application Developer, a `tools/call` result embeds a `resource_link`; I follow it and the read
  succeeds, because the URI in the link was rewritten to the form the endpoint routes.
- As an Application Developer, argument autocompletion works against the merged endpoint: the completion for
  `wiki__draft_post` goes to the wiki member because `params.ref` names it.
- As an Application Developer, the server that implements no prompts can sit beside one that does: prompts merge, the
  tools-only server contributes nothing, and nothing mentions which is which.
- As a Security Reviewer, I want each server's credential presented only to that server, including during
  fan-out, and one `tools/list` to answer "what can this endpoint do" in full.
- When a server goes down I want status to name it and freeze its `lastSuccessTime` while clients keep seeing
  every other server's tools.

## Testing

The full plan is settled with the Implementable review; the shape:

- **Go tests**: CEL validation rules -- Exact-only paths, MCP transport headers rejected from matches, a filter
  with `type` and no `extensionRef` rejected, unique rule names, valid and unique member prefixes, distinct `parentRefs` -- graph resolution
  of member `Service`s (internal and `ExternalName`, cross-namespace with and without a ReferenceGrant),
  `Backend`s and credential Secrets, `SecretNotFound` on a missing Secret, `InvalidSecret` on a malformed one, a `ProxySettingsPolicy` `buffering` or read timeout replacing the defaults with each
  directive rendered once, exactly one `Authorization` on a member with a credential, the `*PolicyAffected` condition reaching a targeted `MCPRoute`,
  listener rejection when `allowedRoutes.kinds` omits the kind, and config-generation golden files for one
  member and for several, one rule and two rules sharing a path, covering the conditional rendering of
  multi-member mode, the rule-selection `map`, health directives and the lease zone, and credentials delivered
  as file IDs.
- **Rust unit tests** in the module crate, following the ai-guardrails pattern: probe request shape and outcome
  classification, scheduling, backoff and the 10s floor, lease takeover, prefix split including the Base64
  sentinel and URI splitting across plain schemes, `+` in the original scheme, `ui://` and scheme-less forms,
  header/body comparison for names and URIs, response URI rewriting in contents, links and
  `_meta.ui.resourceUri`, templates with `{var}` intact, completion routing by both ref types, merged assembly
  and hint merging, cursor encode/decode, list-kind mismatch and cross-rule rejection, partial results, and
  JSON and SSE parsing.
- **Functional tests** against two or three instances of a test MCP server serving 2026-07-28, with distinct
  credentials and overlapping tool, prompt and URI names: transport round-trips and SSE, the 400 and 405 cases,
  credential injection, dispatch of names and URIs, the three merged list kinds with two servers' identical
  `file:///README.md` listed under distinct prefixes, a read of a prefixed URI reaching its owner, an embedded
  `resource_link` arriving prefixed and reading back, completions reaching the ref's owner, the merged-list
  cursor walk, partial results, 404 for `subscriptions/listen`, the single-member regression, rule selection by
  exact path and by header narrowing, two rules on one path never seeing each other's members or cursors, a
  path claimed by an `MCPRoute` and another route resolved as the precedence tests settle, 405 for every method
  other than `POST`, a missing credential Secret returning 500 for that member, and the health cases
  down to per-Gateway scope and credential rotation. Each case is proven twice: crossplane config
  assertions plus end-to-end traffic. Spans are checked the same way: one per client request, named
  `{mcp.method.name} {target}` and carrying the `_meta`-derived attributes, `_OTHER` for a method outside the
  registry, the attributes intact across a `tools/call` redirect rather than relabeled to the member location --
  and none at all for health probes. Per-member spans join the list only if the
  [Open Question](#open-questions) on them lands that way.
- **Scale**: 16 members at 256 tools and resources each, asserting the per-page and per-response caps and
  measuring merged-page latency, module memory, request-body rewrite cost, the fan-out's connection cost at
  that member count and the response-rewrite pass on a large tool result.

## Security Considerations

- **Credential handling.** Secrets are read in the route's namespace like every NGF Secret reference; the value
  goes only to the owning member's location under its own rule -- a rule never receives another rule's
  credential -- a client-supplied `Authorization` header is stripped, it is the only `Authorization` the member
  receives, and it never reaches status, events, logs or merged responses. Like the `APIKey` authentication
  filter's key file today, it is a secret file outside `nginx.conf`.
- **Egress.** The route cannot name a destination an ordinary `HTTPRoute` backendRef could not already name, and
  namespace boundaries apply (ReferenceGrant for cross-namespace members). An external `Backend` member pins and
  verifies the destination hostname through its inline TLS. An `ExternalName` member works as it does for
  `HTTPRoute`; TLS to it is not enforced, so a credential sent to it without TLS crosses the network in the
  clear, and Gateway API discourages `ExternalName` backends (CVE-2021-25740). Reports arrive over the existing authenticated agent channel.
- **Fail closed.** A request missing the version or method header, or on an unsupported version, is rejected
  before reaching any member; an unknown prefix and every non-merged method are refused rather than forwarded to
  a default member, with distinct codes (404 `-32601`, 400 `-32602`) so clients can tell them apart.
- **Header/body integrity only where the gateway edits.** Elsewhere it never compares headers to bodies: serving
  2026-07-28 guarantees the server-side `HeaderMismatch` check runs on everything forwarded. Where the gateway
  rewrote a name it checks the two itself and rejects a mismatch rather than overwriting the body, which would let
  a client's header and body name different tools to intermediaries and hide broken clients.
- **Server-controlled data is untrusted input.** Probe responses are parsed for `supportedVersions` under a size
  cap and discarded, and reach status only as sanitized message text. Cursors are size- and shape-checked, carry a
  generation and only values returned to the member that issued them, so a forged cursor enables at most page
  requests a client could already make.
- **A prefix grants no reach.** An unknown prefix is refused, and a known one can only name a configured member:
  wrapping an `https` URI in `docs+https://...` does not make the gateway fetch that URL -- it routes a read to
  the `docs` member, which performs it with its own credentials from its own network position. URIs, names and
  titles in responses are server data re-emitted under the series' page and size caps, and the completion body
  is size-capped and refused when malformed.
- **Amplification is bounded and there is no state to leak.** One probe per member per pod per interval with
  jitter, backoff and timeouts; one client list costs at most 16 capped upstream requests under one deadline.

## Alternatives

| Option | Why rejected |
| ------ | ------------ |
| `HTTPRoute` plus an aggregator `Backend` (closest to upstream `XBackend`) | Merging servers is routing behavior, and this hides it inside a destination object; the transport checks become ordinary matches an operator can omit; per-caller tool sets mean several routes pointed at one aggregator |
| A flat spec -- route-level path, `backendRefs` on the route, no `rules` | Simpler until a second endpoint on one route, per-endpoint filters or per-endpoint policy targeting is wanted, and every one of those then forces the `rules` restructure through a `v1alpha2`; starting with one unnamed rule costs a level of nesting that one-endpoint users barely notice |
| A route-level path shared by all rules, with header-only matches | One place to set the URL until two teams need two URLs under one hostname -- the common case -- and then the path lives in both places with a precedence to explain |
| `HTTPRoute`-style matches on `Mcp-Name` or `Mcp-Method` | The transport headers must pass the conformance checks first, and a rule selecting members by name or method breaks the merged lists, which require every member to answer every list method; the prefix already routes by name |
| An NGF-owned `MCPBackend` CRD | Forks destination semantics from the `Backend` API upstream is actively shaping for this purpose; every feature added to the fork widens the migration |
| A gateway-owned scheme `mcp-gw://<member>/<escaped-uri>` | Escapes the server's URI a second time, so a client cannot recover the original from the URI it was given and a server that re-mentions its own URI no longer matches its listed form; the `<member>+<uri>` convention is emerging in the ecosystem, and following it converges on whatever upstream standardizes |
| Routing reads by a stored URI table | The same polling failure as the section below, worse here: two members listing `file:///README.md` collide in the table itself, while prefixing makes the collision visible and addressable |
| Passing scheme-less URIs through the lists | The client holds a URI the endpoint can name no member for, and an advertisement that promises a failing read is worse than none; links in responses are still prefixed |
| Listing `https` URIs unprefixed for direct fetch | Keeps native `https` fetching alive at the cost of a third URI form and clients guessing which URIs are direct URLs -- a second rule where "every URI carries a prefix" already answers |
| Serving completion by forwarding to every member | Completions are ranked candidate values whose merge is meaningless, the fan-out cost is absurd for a keystroke, and `params.ref` already names exactly one owner |
| Member spans from subrequests, in njs or in the module | Measured: a subrequest is not a span boundary for the OTel module -- without `log_subrequest` the member produces no span and shares the endpoint's span ID, with it several spans share one ID and have no parent. The module exposes no API for a third-party module to open a child span, so the only mechanism measured to yield real member spans is a fresh request to a listener bound inside the pod -- an extra hop and a listener per member for a signal the module should produce itself, so the endpoint ships one span and asks for client spans instead |

### Polling tools/list and keeping an inventory

Poll each member's list, keep it in shared memory, and route and answer from the copy -- an earlier revision of
this design did exactly that. Rejected: lists are read live, so the gateway would reject calls for tools it had
just advertised and accept calls for tools a member removed, and the copy could not honor a `private` `cacheScope`
or any per-caller rule, while costing shared memory proportional to servers x tools x pods and putting
server-controlled text into the pod for no consumer. The prefix carries the same routing information with no
freshness requirement, and the endpoint routes correctly before its first probe completes.

## References

- [MCP Access Policy Enhancement Proposal](mcp-access-policy.md) -- filters the merged tool list this proposal builds
- [MCP Caller Identity Enhancement Proposal](mcp-caller-identity.md) -- claim-derived permissions, the reason the
  merged list is built per request rather than cached
- [MCP Notifications Enhancement Proposal](mcp-notifications.md) -- merges the `subscriptions/listen` stream
  this proposal refuses on multi-member endpoints
- [Body-Based Routing Enhancement Proposal](body-based-routing.md) -- not a dependency: no decision here reads a
  body before route selection
- [nginx/nginx-gateway-fabric#5695](https://github.com/nginx/nginx-gateway-fabric/issues/5695) -- the MCP span
  attributes and the native-JSON-module mechanism that fills them
- [examples/mcp](../../examples/mcp) -- a merged endpoint in plain nginx plus njs, and
  [its traced variant](../../examples/mcp/findings.md): the measurements behind the Observability section
  (spans per fan-out mechanism, attribute behavior, span status, probe behavior, overhead),
  with the [exported traces](../../examples/mcp/traces.md) behind them
- [MCP semantic conventions](https://github.com/open-telemetry/semantic-conventions-genai/blob/main/docs/gen-ai/mcp.md)
  -- `mcp.method.name`, the `{mcp.method.name} {target}` span name, `_meta` context propagation, and the
  `mcp.server.operation.duration` histogram this proposal leaves to the metrics epic
- [nginx/nginx-otel#17](https://github.com/nginx/nginx-otel/issues/17) -- client spans for upstream requests, the
  prerequisite for a member span, and its open fix [PR #97](https://github.com/nginx/nginx-otel/pull/97), which
  covers subrequest-originated upstream calls but adds no way to set custom attributes on the client span
- [nginx/nginx-otel#119](https://github.com/nginx/nginx-otel/issues/119) -- trace context not injected for
  internal subrequests ([PR #120](https://github.com/nginx/nginx-otel/pull/120)); the fan-out measured here
  propagated the context to both members, so this POC does not exhibit the bug
- [MCP specification -- resources](https://modelcontextprotocol.io/specification/2026-07-28/server/resources),
  [prompts](https://modelcontextprotocol.io/specification/2026-07-28/server/prompts),
  [completion](https://modelcontextprotocol.io/specification/2026-07-28/server/utilities/completion) and
  [schema](https://modelcontextprotocol.io/specification/2026-07-28/schema) -- the routed methods and reference
  types, `ResourceLinkContent` and `EmbeddedResource`, `AnyUri`, and the `-32602`/`-32601` errors
- [RFC 3986](https://www.rfc-editor.org/rfc/rfc3986) -- the scheme grammar that decides the separator

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// +genclient
// +kubebuilder:object:root=true
// +kubebuilder:storageversion
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=nginx-gateway-fabric,scope=Namespaced,shortName=l4uspolicy
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:metadata:labels="gateway.networking.k8s.io/policy=direct"

// L4UpstreamSettingsPolicy is a Direct Attached Policy. It provides a way to configure the behavior of
// the connection between NGINX and the upstream applications for stream (L4) traffic, such as
// TCPRoute and UDPRoute backends.
type L4UpstreamSettingsPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec defines the desired state of the L4UpstreamSettingsPolicy.
	Spec L4UpstreamSettingsPolicySpec `json:"spec"`

	// Status defines the state of the L4UpstreamSettingsPolicy.
	Status gatewayv1.PolicyStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// L4UpstreamSettingsPolicyList contains a list of L4UpstreamSettingsPolicies.
type L4UpstreamSettingsPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []L4UpstreamSettingsPolicy `json:"items"`
}

// L4UpstreamSettingsPolicySpec defines the desired state of the L4UpstreamSettingsPolicy.
// +kubebuilder:validation:XValidation:rule="!(has(self.loadBalancingMethod) && (self.loadBalancingMethod == 'hash' || self.loadBalancingMethod == 'hash consistent')) || has(self.hashMethodKey)",message="hashMethodKey is required when loadBalancingMethod is 'hash' or 'hash consistent'"
//
//nolint:lll
type L4UpstreamSettingsPolicySpec struct {
	// ZoneSize is the size of the shared memory zone used by the upstream. This memory zone is used to share
	// the upstream configuration between nginx worker processes. The more servers that an upstream has,
	// the larger memory zone is required.
	// Default: inherited from NginxProxy.ZoneSize.
	// Directive: https://nginx.org/en/docs/stream/ngx_stream_upstream_module.html#zone
	//
	// +optional
	ZoneSize *ZoneSize `json:"zoneSize,omitempty"`

	// LoadBalancingMethod specifies the load balancing algorithm to be used for the stream upstream.
	// If not specified, NGINX Gateway Fabric defaults to `random two least_conn`.
	//
	// +optional
	LoadBalancingMethod *StreamLoadBalancingType `json:"loadBalancingMethod,omitempty"`

	// HashMethodKey defines the key used for hash-based load balancing methods.
	// This field is required when `LoadBalancingMethod` is set to `hash` or `hash consistent`.
	//
	// +optional
	HashMethodKey *HashMethodKey `json:"hashMethodKey,omitempty"`

	// HealthCheck defines the health check settings for the stream upstream.
	//
	// +optional
	HealthCheck *L4HealthCheck `json:"healthCheck,omitempty"`

	// TargetRefs identifies API object(s) to apply the policy to.
	// Objects must be in the same namespace as the policy.
	// Support: Service
	//
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:XValidation:message="TargetRefs Kind must be: Service",rule="self.all(t, t.kind=='Service')"
	// +kubebuilder:validation:XValidation:message="TargetRefs Group must be core",rule="self.exists(t, t.group=='') || self.exists(t, t.group=='core')"
	// +kubebuilder:validation:XValidation:message="TargetRef Name must be unique",rule="self.all(p1, self.exists_one(p2, p1.name == p2.name))"
	//nolint:lll
	TargetRefs []gatewayv1.LocalPolicyTargetReference `json:"targetRefs"`
}

// StreamLoadBalancingType defines the load balancing methods for stream (L4) upstreams.
//
// Combination of NGINX stream directive
// - https://nginx.org/en/docs/stream/ngx_stream_upstream_module.html#random
// - https://nginx.org/en/docs/stream/ngx_stream_upstream_module.html#least_conn
// - https://nginx.org/en/docs/stream/ngx_stream_upstream_module.html#least_time
// - https://nginx.org/en/docs/stream/ngx_stream_upstream_module.html#upstream
// - https://nginx.org/en/docs/stream/ngx_stream_upstream_module.html#hash
//
// +kubebuilder:validation:Enum=round_robin;least_conn;hash;"hash consistent";random;"random two";"random two least_conn";"least_time connect";"least_time first_byte";"least_time last_byte";"least_time connect inflight";"least_time first_byte inflight";"least_time last_byte inflight"
//
//nolint:lll
type StreamLoadBalancingType string

const (
	// StreamLoadBalancingMethods supported by NGINX OSS and NGINX Plus.

	// StreamLoadBalancingTypeRoundRobin enables round-robin load balancing,
	// distributing connections evenly across all upstream servers.
	StreamLoadBalancingTypeRoundRobin StreamLoadBalancingType = "round_robin"

	// StreamLoadBalancingTypeLeastConnection enables least-connections load balancing,
	// routing connections to the upstream server with the fewest active connections.
	StreamLoadBalancingTypeLeastConnection StreamLoadBalancingType = "least_conn"

	// StreamLoadBalancingTypeHash enables generic hash-based load balancing,
	// routing connections to upstream servers based on a hash of a specified key.
	// HashMethodKey field must be set when this method is selected.
	// Example configuration: hash $remote_addr;.
	StreamLoadBalancingTypeHash StreamLoadBalancingType = "hash"

	// StreamLoadBalancingTypeHashConsistent enables consistent hash-based load balancing,
	// which minimizes the number of keys remapped when a server is added or removed.
	// HashMethodKey field must be set when this method is selected.
	// Example configuration: hash $remote_addr consistent;.
	StreamLoadBalancingTypeHashConsistent StreamLoadBalancingType = "hash consistent"

	// StreamLoadBalancingTypeRandom enables random load balancing,
	// routing connections to upstream servers in a random manner.
	StreamLoadBalancingTypeRandom StreamLoadBalancingType = "random"

	// StreamLoadBalancingTypeRandomTwo enables a variation of random load balancing
	// that randomly selects two servers and forwards traffic to one of them.
	// The default method is least_conn which passes a connection to a server with the least
	// number of active connections.
	StreamLoadBalancingTypeRandomTwo StreamLoadBalancingType = "random two"

	// StreamLoadBalancingTypeRandomTwoLeastConnection enables a variation of least-connections
	// balancing that randomly selects two servers and forwards traffic to the one with
	// fewer active connections.
	StreamLoadBalancingTypeRandomTwoLeastConnection StreamLoadBalancingType = "random two least_conn"

	// StreamLoadBalancingMethods supported by NGINX Plus only.

	// StreamLoadBalancingTypeLeastTimeConnect enables least-time load balancing,
	// routing connections to the upstream server with the least time to connect.
	// Directive: https://nginx.org/en/docs/stream/ngx_stream_upstream_module.html#least_time
	StreamLoadBalancingTypeLeastTimeConnect StreamLoadBalancingType = "least_time connect"

	// StreamLoadBalancingTypeLeastTimeFirstByte enables least-time load balancing,
	// routing connections to the upstream server with the least time to receive the first byte.
	StreamLoadBalancingTypeLeastTimeFirstByte StreamLoadBalancingType = "least_time first_byte"

	// StreamLoadBalancingTypeLeastTimeLastByte enables least-time load balancing,
	// routing connections to the upstream server with the least time to receive the last byte.
	StreamLoadBalancingTypeLeastTimeLastByte StreamLoadBalancingType = "least_time last_byte"

	// StreamLoadBalancingTypeLeastTimeConnectInflight enables least-time load balancing,
	// routing connections to the upstream server with the least time to connect,
	// considering the incomplete connections.
	StreamLoadBalancingTypeLeastTimeConnectInflight StreamLoadBalancingType = "least_time connect inflight"

	// StreamLoadBalancingTypeLeastTimeFirstByteInflight enables least-time load balancing,
	// routing connections to the upstream server with the least time to receive the first byte,
	// considering the incomplete connections.
	StreamLoadBalancingTypeLeastTimeFirstByteInflight StreamLoadBalancingType = "least_time first_byte inflight"

	// StreamLoadBalancingTypeLeastTimeLastByteInflight enables least-time load balancing,
	// routing connections to the upstream server with the least time to receive the last byte,
	// considering the incomplete connections.
	StreamLoadBalancingTypeLeastTimeLastByteInflight StreamLoadBalancingType = "least_time last_byte inflight"
)

// L4HealthCheck defines the passive and/or active health check settings for a stream upstream.
type L4HealthCheck struct {
	// Passive defines the passive health check settings for the stream upstream. Passive health checks are
	// supported by NGINX OSS and NGINX Plus.
	//
	// +optional
	Passive *PassiveHealthCheck `json:"passive,omitempty"`

	// Active defines the active health check settings for the stream upstream. Active health checks are only
	// supported by NGINX Plus. Setting this field while running NGINX OSS will cause the Policy to be
	// rejected.
	//
	// +optional
	Active *L4ActiveHealthCheck `json:"active,omitempty"`
}

// L4ActiveHealthCheck defines the active health check settings for a stream upstream.
// This is an NGINX Plus-only feature.
// Directive: https://nginx.org/en/docs/stream/ngx_stream_upstream_hc_module.html#health_check
//
// +kubebuilder:validation:XValidation:message="persistent can only be true when mandatory is true",rule="!(has(self.persistent) && self.persistent == true) || (has(self.mandatory) && self.mandatory == true)"
//
//nolint:lll
type L4ActiveHealthCheck struct {
	// Interval sets the interval between two consecutive health checks.
	//
	// +optional
	Interval *Duration `json:"interval,omitempty"`

	// Jitter sets the time within which each health check will be randomly delayed.
	//
	// +optional
	Jitter *Duration `json:"jitter,omitempty"`

	// Fails sets the number of consecutive failed health checks of a particular server after which this
	// server will be considered unhealthy.
	//
	// +optional
	// +kubebuilder:validation:Minimum=1
	Fails *int32 `json:"fails,omitempty"`

	// Passes sets the number of consecutive passed health checks of a particular server after which the
	// server will be considered healthy.
	//
	// +optional
	// +kubebuilder:validation:Minimum=1
	Passes *int32 `json:"passes,omitempty"`

	// Port defines the port used when connecting to a server to perform a health check.
	//
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port *int32 `json:"port,omitempty"`

	// Match defines the send/expect criteria used to determine whether a health check to a stream server
	// passes. If not set, the health check simply verifies that a TCP connection can be established.
	// Directive: https://nginx.org/en/docs/stream/ngx_stream_upstream_hc_module.html#match
	//
	// +optional
	Match *L4Match `json:"match,omitempty"`

	// Mandatory requires every newly added server to pass the configured health check(s) before NGINX Plus
	// sends traffic to it.
	//
	// +optional
	Mandatory *bool `json:"mandatory,omitempty"`

	// Persistent sets the initial "up" state for a server after a reload, if the server was considered
	// healthy before the reload. Requires Mandatory to be set to true.
	//
	// +optional
	Persistent *bool `json:"persistent,omitempty"`
}

// L4Match defines the send/expect criteria for a stream health check match block.
// Directive: https://nginx.org/en/docs/stream/ngx_stream_upstream_hc_module.html#match
type L4Match struct {
	// Send is the string sent to the server. If omitted, no data is sent and the health check
	// only verifies that a connection can be established.
	//
	// +optional
	// +kubebuilder:validation:MaxLength=1024
	Send *string `json:"send,omitempty"`

	// Expect is the data string or regular expression that the server response must contain or match
	// for the health check to pass. If omitted, the connection must simply be established successfully.
	//
	// +optional
	// +kubebuilder:validation:MaxLength=1024
	Expect *string `json:"expect,omitempty"`
}

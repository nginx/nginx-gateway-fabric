package grpcinfo

import (
	"context"

	"k8s.io/apimachinery/pkg/types"
)

// GrpcInfo for storing identity information for the gRPC client.
type GrpcInfo struct {
	UUID        string `json:"uuid"`        // unique identifier for the gRPC client
	Token       string `json:"token"`       // auth token that was provided by the gRPC client
	SANamespace string `json:"saNamespace"` // namespace of the ServiceAccount that the gRPC client authenticated as
	SAName      string `json:"saName"`      // name of the ServiceAccount that the gRPC client authenticated as
	PodName     string `json:"podName,omitempty"`
}

// ConnectionKey returns the key the control plane tracks this client's connection under. The UUID is
// chosen by the client, so the key also includes the authenticated ServiceAccount.
func (g GrpcInfo) ConnectionKey() string {
	return g.SANamespace + "/" + g.SAName + "/" + g.UUID
}

// IsAuthenticatedAs reports whether the client authenticated as the ServiceAccount with the given namespace
// and name. The data plane of a Gateway runs as a ServiceAccount named after its Deployment or DaemonSet.
func (g GrpcInfo) IsAuthenticatedAs(serviceAccount types.NamespacedName) bool {
	return g.SANamespace != "" && g.SAName != "" &&
		g.SANamespace == serviceAccount.Namespace && g.SAName == serviceAccount.Name
}

type contextGRPCKey struct{}

// NewGrpcContext returns a new context.Context that has the provided GrpcInfo attached.
func NewGrpcContext(ctx context.Context, r GrpcInfo) context.Context {
	return context.WithValue(ctx, contextGRPCKey{}, r)
}

// FromContext returns the GrpcInfo saved in ctx if it exists.
// Returns false if there's no GrpcInfo in the context.
func FromContext(ctx context.Context) (GrpcInfo, bool) {
	v, ok := ctx.Value(contextGRPCKey{}).(GrpcInfo)
	return v, ok
}

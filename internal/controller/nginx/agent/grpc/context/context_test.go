package grpcinfo_test

import (
	"testing"

	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/types"

	grpcContext "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/context"
)

func TestGrpcInfoInContext(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	grpcInfo := grpcContext.GrpcInfo{Token: "test"}

	newCtx := grpcContext.NewGrpcContext(t.Context(), grpcInfo)
	info, ok := grpcContext.FromContext(newCtx)
	g.Expect(ok).To(BeTrue())
	g.Expect(info).To(Equal(grpcInfo))
}

func TestGrpcInfoNotInContext(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	info, ok := grpcContext.FromContext(t.Context())
	g.Expect(ok).To(BeFalse())
	g.Expect(info).To(Equal(grpcContext.GrpcInfo{}))
}

func TestConnectionKeyIsScopedToIdentity(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	first := grpcContext.GrpcInfo{UUID: "shared", SANamespace: "ns-a", SAName: "gateway-a-nginx"}
	second := grpcContext.GrpcInfo{UUID: "shared", SANamespace: "ns-b", SAName: "gateway-b-nginx"}

	g.Expect(first.ConnectionKey()).ToNot(Equal(second.ConnectionKey()))
	g.Expect(first.ConnectionKey()).To(Equal("ns-a/gateway-a-nginx/shared"))
}

func TestIsAuthenticatedAs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		info           grpcContext.GrpcInfo
		serviceAccount types.NamespacedName
		expected       bool
	}{
		{
			name:           "matching identity",
			info:           grpcContext.GrpcInfo{SANamespace: "ns", SAName: "gw-nginx"},
			serviceAccount: types.NamespacedName{Namespace: "ns", Name: "gw-nginx"},
			expected:       true,
		},
		{
			name:           "different namespace",
			info:           grpcContext.GrpcInfo{SANamespace: "other", SAName: "gw-nginx"},
			serviceAccount: types.NamespacedName{Namespace: "ns", Name: "gw-nginx"},
		},
		{
			name:           "different name",
			info:           grpcContext.GrpcInfo{SANamespace: "ns", SAName: "other"},
			serviceAccount: types.NamespacedName{Namespace: "ns", Name: "gw-nginx"},
		},
		{
			name: "unauthenticated identity never matches",
			info: grpcContext.GrpcInfo{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			g.Expect(test.info.IsAuthenticatedAs(test.serviceAccount)).To(Equal(test.expected))
		})
	}
}

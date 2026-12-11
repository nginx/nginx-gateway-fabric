package shared_test

import (
	"testing"

	. "github.com/onsi/gomega"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/shared"
)

func TestProxyCacheZoneNameAndPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		levels       string
		expectedName string
		expectedPath string
	}{
		{
			levels:       "",
			expectedName: "nginx_gateway_cache_default",
			expectedPath: "/var/cache/nginx/nginx_gateway_cache_default",
		},
		{
			levels:       "1",
			expectedName: "nginx_gateway_cache_1",
			expectedPath: "/var/cache/nginx/nginx_gateway_cache_1",
		},
		{
			levels:       "1:2",
			expectedName: "nginx_gateway_cache_1_2",
			expectedPath: "/var/cache/nginx/nginx_gateway_cache_1_2",
		},
		{
			levels:       "2:2:1",
			expectedName: "nginx_gateway_cache_2_2_1",
			expectedPath: "/var/cache/nginx/nginx_gateway_cache_2_2_1",
		},
	}

	for _, test := range tests {
		t.Run("levels "+test.levels, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			name := shared.ProxyCacheZoneName(test.levels)
			g.Expect(name).To(Equal(test.expectedName))
			g.Expect(shared.ProxyCachePath(name)).To(Equal(test.expectedPath))
		})
	}
}

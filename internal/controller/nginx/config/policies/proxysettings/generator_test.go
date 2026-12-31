package proxysettings_test

import (
	"strings"
	"testing"

	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/http"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/proxysettings"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

// testCacheZoneName is deliberately not a name NGF generates, so the tests show the generator uses the given name.
const testCacheZoneName = "test_cache_zone"

func TestGenerate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		policy     policies.Policy
		expStrings []string
		notStrings []string
		plus       bool
	}{
		{
			name: "buffering disabled",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Buffering: &ngfAPIv1alpha1.ProxyBuffering{
						Disable: helpers.GetPointer(true),
					},
				},
			},
			expStrings: []string{
				"proxy_buffering off;",
			},
		},
		{
			name: "buffering enabled",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Buffering: &ngfAPIv1alpha1.ProxyBuffering{
						Disable: helpers.GetPointer(false),
					},
				},
			},
			expStrings: []string{
				"proxy_buffering on;",
			},
		},
		{
			name: "buffer size populated",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Buffering: &ngfAPIv1alpha1.ProxyBuffering{
						BufferSize: helpers.GetPointer[ngfAPIv1alpha1.Size]("16k"),
					},
				},
			},
			expStrings: []string{
				"proxy_buffer_size 16k;",
			},
		},
		{
			name: "buffers populated",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Buffering: &ngfAPIv1alpha1.ProxyBuffering{
						Buffers: &ngfAPIv1alpha1.ProxyBuffers{
							Number: 8,
							Size:   "4k",
						},
					},
				},
			},
			expStrings: []string{
				"proxy_buffers 8 4k;",
			},
		},
		{
			name: "busy buffers size populated",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Buffering: &ngfAPIv1alpha1.ProxyBuffering{
						BusyBuffersSize: helpers.GetPointer[ngfAPIv1alpha1.Size]("32k"),
					},
				},
			},
			expStrings: []string{
				"proxy_busy_buffers_size 32k;",
			},
		},
		{
			name: "connect timeout populated",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Timeout: &ngfAPIv1alpha1.ProxyTimeout{
						Connect: helpers.GetPointer[ngfAPIv1alpha1.Duration]("5s"),
					},
				},
			},
			expStrings: []string{
				"proxy_connect_timeout 5s;",
			},
		},
		{
			name: "read timeout populated",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Timeout: &ngfAPIv1alpha1.ProxyTimeout{
						Read: helpers.GetPointer[ngfAPIv1alpha1.Duration]("60s"),
					},
				},
			},
			expStrings: []string{
				"proxy_read_timeout 60s;",
			},
		},
		{
			name: "send timeout populated",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Timeout: &ngfAPIv1alpha1.ProxyTimeout{
						Send: helpers.GetPointer[ngfAPIv1alpha1.Duration]("30s"),
					},
				},
			},
			expStrings: []string{
				"proxy_send_timeout 30s;",
			},
		},
		{
			name: "all timeout fields populated",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Timeout: &ngfAPIv1alpha1.ProxyTimeout{
						Connect: helpers.GetPointer[ngfAPIv1alpha1.Duration]("5s"),
						Read:    helpers.GetPointer[ngfAPIv1alpha1.Duration]("60s"),
						Send:    helpers.GetPointer[ngfAPIv1alpha1.Duration]("30s"),
					},
				},
			},
			expStrings: []string{
				"proxy_connect_timeout 5s;",
				"proxy_read_timeout 60s;",
				"proxy_send_timeout 30s;",
			},
		},
		{
			name: "all buffering fields populated",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Buffering: &ngfAPIv1alpha1.ProxyBuffering{
						Disable:    helpers.GetPointer(false),
						BufferSize: helpers.GetPointer[ngfAPIv1alpha1.Size]("16k"),
						Buffers: &ngfAPIv1alpha1.ProxyBuffers{
							Number: 8,
							Size:   "4k",
						},
						BusyBuffersSize: helpers.GetPointer[ngfAPIv1alpha1.Size]("32k"),
					},
				},
			},
			expStrings: []string{
				"proxy_buffering on;",
				"proxy_buffer_size 16k;",
				"proxy_buffers 8 4k;",
				"proxy_busy_buffers_size 32k;",
			},
		},
		{
			name: "all caching fields populated",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Caching: &ngfAPIv1alpha1.ProxyCache{
						Enable: helpers.GetPointer(true),
						Valid: []ngfAPIv1alpha1.ProxyCacheValid{{
							Codes: []intstr.IntOrString{intstr.FromInt(200), intstr.FromString("any")},
							Time:  helpers.GetPointer[ngfAPIv1alpha1.Duration]("10s"),
						}},
						Key: helpers.GetPointer("$scheme$proxy_host$request_uri"),
						UseStale: []ngfAPIv1alpha1.UseStale{
							ngfAPIv1alpha1.UseStaleError, ngfAPIv1alpha1.UseStaleTimeout,
						},
						Revalidate:       helpers.GetPointer(ngfAPIv1alpha1.ProxyCacheRevalidateOn),
						BackgroundUpdate: helpers.GetPointer(ngfAPIv1alpha1.ProxyCacheBackgroundUpdateOn),
						MinUses:          helpers.GetPointer(int32(2)),
						Methods:          []string{"GET", "POST"},
						Lock: &ngfAPIv1alpha1.ProxyCacheLock{
							Enable:  helpers.GetPointer(ngfAPIv1alpha1.ProxyCacheLockEnableOn),
							Timeout: helpers.GetPointer[ngfAPIv1alpha1.Duration]("10s"),
							Age:     helpers.GetPointer[ngfAPIv1alpha1.Duration]("20s"),
						},
						Conditions: &ngfAPIv1alpha1.ProxyCacheConditions{
							NoCache: []string{"$cookie_nocache"},
							Bypass:  []string{"$arg_bypass"},
						},
						IgnoreHeaders: []ngfAPIv1alpha1.ProxyCacheIgnoreHeader{
							ngfAPIv1alpha1.ProxyCacheIgnoreHeaderExpires,
							ngfAPIv1alpha1.ProxyCacheIgnoreHeaderVary,
						},
					},
				},
			},
			expStrings: []string{
				"proxy_cache " + testCacheZoneName + ";",
				"proxy_cache_valid 200 any 10s;",
				"proxy_cache_key \"$scheme$proxy_host$request_uri\";",
				"proxy_cache_use_stale error timeout;",
				"proxy_cache_revalidate on;",
				"proxy_cache_background_update on;",
				"proxy_cache_min_uses 2;",
				"proxy_cache_methods GET POST;",
				"proxy_cache_lock on;",
				"proxy_cache_lock_age 20s;",
				"proxy_cache_lock_timeout 10s;",
				`proxy_no_cache "$cookie_nocache";`,
				`proxy_cache_bypass "$arg_bypass";`,
				"proxy_ignore_headers Expires Vary;",
			},
		},
		{
			name: "unset caching directives are omitted",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Caching: &ngfAPIv1alpha1.ProxyCache{},
				},
			},
			notStrings: []string{
				"proxy_cache off;",
				"proxy_cache_key",
				"proxy_cache_revalidate",
				"proxy_cache_background_update",
			},
		},
		{
			name: "min uses does not configure unrelated cache directives",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Caching: &ngfAPIv1alpha1.ProxyCache{
						MinUses: helpers.GetPointer(int32(3)),
					},
				},
			},
			expStrings: []string{
				"proxy_cache_min_uses 3;",
			},
			notStrings: []string{
				"proxy_cache off;",
				"proxy_cache_key",
				"proxy_cache_revalidate",
				"proxy_cache_background_update",
			},
		},
		{
			name: "enabling caching without a key does not emit a cache key",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Caching: &ngfAPIv1alpha1.ProxyCache{
						Enable: helpers.GetPointer(true),
					},
				},
			},
			expStrings: []string{
				"proxy_cache " + testCacheZoneName + ";",
			},
			notStrings: []string{
				"proxy_cache_key",
			},
		},
		{
			name: "disabling caching does not emit a default cache key",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Caching: &ngfAPIv1alpha1.ProxyCache{
						Enable: helpers.GetPointer(false),
					},
				},
			},
			expStrings: []string{
				"proxy_cache off;",
			},
			notStrings: []string{
				"proxy_cache_key",
			},
		},
		{
			name: "explicitly disabled caching flags",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Caching: &ngfAPIv1alpha1.ProxyCache{
						Enable:           helpers.GetPointer(false),
						Revalidate:       helpers.GetPointer(ngfAPIv1alpha1.ProxyCacheRevalidateOff),
						BackgroundUpdate: helpers.GetPointer(ngfAPIv1alpha1.ProxyCacheBackgroundUpdateOff),
						Lock: &ngfAPIv1alpha1.ProxyCacheLock{
							Enable: helpers.GetPointer(ngfAPIv1alpha1.ProxyCacheLockEnableOff),
						},
					},
				},
			},
			expStrings: []string{
				"proxy_cache off;",
				"proxy_cache_revalidate off;",
				"proxy_cache_background_update off;",
				"proxy_cache_lock off;",
			},
		},
		{
			name: "cache lock duration without enable flag",
			policy: &ngfAPIv1alpha1.ProxySettingsPolicy{
				Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
					Caching: &ngfAPIv1alpha1.ProxyCache{
						Lock: &ngfAPIv1alpha1.ProxyCacheLock{
							Timeout: helpers.GetPointer[ngfAPIv1alpha1.Duration]("10s"),
							Age:     helpers.GetPointer[ngfAPIv1alpha1.Duration]("20s"),
						},
					},
				},
			},
			expStrings: []string{
				"proxy_cache_lock_age 20s;",
				"proxy_cache_lock_timeout 10s;",
			},
		},
	}

	checkResults := func(
		t *testing.T,
		resFiles policies.GenerateResultFiles,
		expStrings, notStrings []string,
	) {
		t.Helper()
		g := NewWithT(t)
		g.Expect(resFiles).To(HaveLen(1))

		for _, str := range expStrings {
			g.Expect(string(resFiles[0].Content)).To(ContainSubstring(str))
		}
		for _, str := range notStrings {
			g.Expect(string(resFiles[0].Content)).NotTo(ContainSubstring(str))
		}
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			generator := proxysettings.NewGenerator(test.plus, testCacheZoneName)

			resFiles := generator.GenerateForHTTP([]policies.Policy{test.policy})
			checkResults(t, resFiles, test.expStrings, test.notStrings)

			resFiles = generator.GenerateForLocation([]policies.Policy{test.policy}, http.Location{})
			checkResults(t, resFiles, test.expStrings, test.notStrings)

			resFiles = generator.GenerateForInternalLocation([]policies.Policy{test.policy}, http.Location{})
			checkResults(t, resFiles, test.expStrings, test.notStrings)
		})
	}
}

func TestGenerateCachePurgeAllowDistinctNames(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	generator := proxysettings.NewGenerator(true, testCacheZoneName)

	first := cachePurgePolicy([]string{"10.0.0.0/8"})
	first.Name = "foo-bar"
	second := cachePurgePolicy([]string{"203.0.113.5"})
	second.Name = "foo.bar"

	files := generator.GenerateForHTTP([]policies.Policy{first, second})
	var contents []string
	for _, file := range files {
		if strings.HasSuffix(file.Name, "_cache_purge_geo.conf") {
			contents = append(contents, string(file.Content))
		}
	}

	g.Expect(contents).To(HaveLen(2))
	g.Expect(contents).To(ContainElement(ContainSubstring(
		"geo $nginx_gateway_cache_allow_746573742d6e73_666f6f2d626172 {",
	)))
	g.Expect(contents).To(ContainElement(ContainSubstring(
		"geo $nginx_gateway_cache_allow_746573742d6e73_666f6f2e626172 {",
	)))
	g.Expect(contents).To(ContainElement(
		ContainSubstring("map $request_method $nginx_gateway_cache_purge_746573742d6e73_666f6f2d626172 {"),
	))
	g.Expect(contents).To(ContainElement(
		ContainSubstring("map $request_method $nginx_gateway_cache_purge_746573742d6e73_666f6f2e626172 {"),
	))
}

func TestGenerateCachePurgeVariableNamesAvoidCollisions(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	policiesToGenerate := []*ngfAPIv1alpha1.ProxySettingsPolicy{}
	for _, policyID := range []struct{ namespace, name string }{
		{namespace: "a", name: "hb-hc"},
		{namespace: "a-b", name: "hhc"},
		{namespace: "allow-x", name: "policy"},
		{namespace: "hx", name: "policy"},
	} {
		policy := cachePurgePolicy([]string{"10.0.0.0/8"})
		policy.Namespace = policyID.namespace
		policy.Name = policyID.name
		policiesToGenerate = append(policiesToGenerate, policy)
	}

	files := proxysettings.NewGenerator(true, testCacheZoneName).GenerateForHTTP([]policies.Policy{
		policiesToGenerate[0], policiesToGenerate[1], policiesToGenerate[2], policiesToGenerate[3],
	})
	var contents []string
	for _, file := range files {
		if strings.HasSuffix(file.Name, "_cache_purge_geo.conf") {
			contents = append(contents, string(file.Content))
		}
	}

	generated := strings.Join(contents, "\n")
	for _, variable := range []string{
		"$nginx_gateway_cache_purge_61_68622d6863",
		"$nginx_gateway_cache_purge_612d62_686863",
		"$nginx_gateway_cache_allow_61_68622d6863",
		"$nginx_gateway_cache_allow_612d62_686863",
		"$nginx_gateway_cache_purge_616c6c6f772d78_706f6c696379",
		"$nginx_gateway_cache_allow_616c6c6f772d78_706f6c696379",
		"$nginx_gateway_cache_purge_6878_706f6c696379",
		"$nginx_gateway_cache_allow_6878_706f6c696379",
	} {
		g.Expect(generated).To(ContainSubstring(variable))
	}
}

func TestGenerateForHTTPShadowOnlyGeneratesCachePurgeGeoBlock(t *testing.T) {
	t.Parallel()

	policy := cachePurgePolicy([]string{"10.0.0.0/8"})
	policy.Annotations = map[string]string{
		dataplane.InternalPSPAnnotationKey: dataplane.InternalPSPAnnotationValue,
	}
	policy.Spec.Buffering = &ngfAPIv1alpha1.ProxyBuffering{
		Disable: helpers.GetPointer(true),
	}

	files := proxysettings.NewGenerator(true, testCacheZoneName).GenerateForHTTP([]policies.Policy{policy})

	g := NewWithT(t)
	g.Expect(files).To(HaveLen(1))
	g.Expect(files[0].Name).To(HaveSuffix("_cache_purge_geo.conf"))
	g.Expect(string(files[0].Content)).To(ContainSubstring("geo "))
	g.Expect(string(files[0].Content)).NotTo(ContainSubstring("proxy_buffering"))
}

func TestGeneratePolicyFileIsIndependentOfOtherPolicies(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	generator := proxysettings.NewGenerator(false, testCacheZoneName)

	enablePolicy := &ngfAPIv1alpha1.ProxySettingsPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "enable", Namespace: "test"},
		Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
			Caching: &ngfAPIv1alpha1.ProxyCache{Enable: helpers.GetPointer(true)},
		},
	}
	keyPolicy := &ngfAPIv1alpha1.ProxySettingsPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "key", Namespace: "test"},
		Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
			Caching: &ngfAPIv1alpha1.ProxyCache{
				Key: helpers.GetPointer("$scheme$proxy_host$request_uri"),
			},
		},
	}

	// The enable-only policy targets two routes; only one of them also has the key policy.
	// Include files are deduplicated by name, so the enable-only file must be identical for both.
	withKey := generator.GenerateForLocation([]policies.Policy{enablePolicy, keyPolicy}, http.Location{})
	withoutKey := generator.GenerateForLocation([]policies.Policy{enablePolicy}, http.Location{})
	g.Expect(withKey).To(HaveLen(2))
	g.Expect(withoutKey).To(HaveLen(1))
	g.Expect(withKey[0]).To(Equal(withoutKey[0]))
	g.Expect(string(withoutKey[0].Content)).NotTo(ContainSubstring("proxy_cache_key"))
	g.Expect(string(withKey[1].Content)).To(ContainSubstring(`proxy_cache_key "$scheme$proxy_host$request_uri";`))

	internalWithKey := generator.GenerateForInternalLocation([]policies.Policy{enablePolicy, keyPolicy}, http.Location{})
	internalWithoutKey := generator.GenerateForInternalLocation([]policies.Policy{enablePolicy}, http.Location{})
	g.Expect(internalWithKey[0]).To(Equal(internalWithoutKey[0]))
}

func TestGenerateForMCPLocation(t *testing.T) {
	t.Parallel()
	generator := proxysettings.NewGenerator(false, testCacheZoneName)

	psp := func(name string, spec ngfAPIv1alpha1.ProxySettingsPolicySpec) policies.Policy {
		return &ngfAPIv1alpha1.ProxySettingsPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "test"},
			Spec:       spec,
		}
	}
	// The same policy can target an HTTPRoute and an MCPRoute. Include files are deduplicated by name, so the
	// file for MCP locations, without caching, must not have the name of the file that keeps caching.
	caching := psp("caching", ngfAPIv1alpha1.ProxySettingsPolicySpec{
		Timeout: &ngfAPIv1alpha1.ProxyTimeout{Read: helpers.GetPointer[ngfAPIv1alpha1.Duration]("30s")},
		Caching: &ngfAPIv1alpha1.ProxyCache{Enable: helpers.GetPointer(true)},
	})
	buffering := psp("buffering", ngfAPIv1alpha1.ProxySettingsPolicySpec{
		Buffering: &ngfAPIv1alpha1.ProxyBuffering{Disable: helpers.GetPointer(false)},
	})
	other := psp("other", ngfAPIv1alpha1.ProxySettingsPolicySpec{
		Buffering: &ngfAPIv1alpha1.ProxyBuffering{BufferSize: helpers.GetPointer[ngfAPIv1alpha1.Size]("4k")},
		Timeout:   &ngfAPIv1alpha1.ProxyTimeout{Send: helpers.GetPointer[ngfAPIv1alpha1.Duration]("5s")},
	})

	tests := []struct {
		expFiles map[string][]string
		absent   map[string][]string
		name     string
		pols     []policies.Policy
		location http.Location
	}{
		{
			name:     "non-MCP location",
			location: http.Location{Type: http.ExternalLocationType},
			pols:     []policies.Policy{caching},
			expFiles: map[string][]string{
				"ProxySettingsPolicy_test_caching.conf": {"proxy_cache " + testCacheZoneName + ";"},
			},
		},
		{
			name:     "MCP location without policies",
			location: http.Location{Type: http.ExternalLocationType, MCPLocation: http.MCPLocationProxy},
			expFiles: map[string][]string{
				"MCPProxyDefaults_buffering.conf":    {"proxy_buffering off;"},
				"MCPProxyDefaults_read_timeout.conf": {"proxy_read_timeout 1h;"},
			},
		},
		{
			name:     "MCP location with a policy that doesn't replace the defaults",
			location: http.Location{Type: http.InternalLocationType, MCPLocation: http.MCPLocationProxy},
			pols:     []policies.Policy{other, &ngfAPIv1alpha1.ClientSettingsPolicy{}},
			expFiles: map[string][]string{
				"ProxySettingsPolicy_test_other.conf": {"proxy_buffer_size 4k;"},
				"MCPProxyDefaults_buffering.conf":     {"proxy_buffering off;"},
				"MCPProxyDefaults_read_timeout.conf":  {"proxy_read_timeout 1h;"},
			},
		},
		{
			name:     "MCP location with a caching policy that replaces the read timeout",
			location: http.Location{Type: http.ExternalLocationType, MCPLocation: http.MCPLocationProxy},
			pols:     []policies.Policy{caching},
			expFiles: map[string][]string{
				"ProxySettingsPolicy_test_caching_mcp.conf": {"proxy_read_timeout 30s;"},
				"MCPProxyDefaults_buffering.conf":           {"proxy_buffering off;"},
			},
			absent: map[string][]string{
				"ProxySettingsPolicy_test_caching_mcp.conf": {"proxy_cache"},
				"MCPProxyDefaults_buffering.conf":           {"proxy_read_timeout"},
			},
		},
		{
			name:     "MCP location with a policy that replaces buffering",
			location: http.Location{Type: http.InternalLocationType, MCPLocation: http.MCPLocationProxy},
			pols:     []policies.Policy{buffering},
			expFiles: map[string][]string{
				"ProxySettingsPolicy_test_buffering.conf": {"proxy_buffering on;"},
				"MCPProxyDefaults_read_timeout.conf":      {"proxy_read_timeout 1h;"},
			},
			absent: map[string][]string{
				"MCPProxyDefaults_read_timeout.conf": {"proxy_buffering"},
			},
		},
		{
			name:     "MCP location with policies that replace both defaults",
			location: http.Location{Type: http.ExternalLocationType, MCPLocation: http.MCPLocationProxy},
			pols:     []policies.Policy{caching, buffering},
			expFiles: map[string][]string{
				"ProxySettingsPolicy_test_caching_mcp.conf": {"proxy_read_timeout 30s;"},
				"ProxySettingsPolicy_test_buffering.conf":   {"proxy_buffering on;"},
			},
		},
		{
			name:     "MCP member call location",
			location: http.Location{Type: http.InternalLocationType, MCPLocation: http.MCPLocationMemberCall},
			pols:     []policies.Policy{caching, other},
			expFiles: map[string][]string{
				"ProxySettingsPolicy_test_caching_mcp.conf": {"proxy_read_timeout 30s;"},
				"ProxySettingsPolicy_test_other.conf":       {"proxy_send_timeout 5s;"},
				"MCPProxyDefaults_buffering.conf":           {"proxy_buffering off;"},
			},
			absent: map[string][]string{
				"ProxySettingsPolicy_test_caching_mcp.conf": {"proxy_cache"},
			},
		},
		{
			name:     "MCP member list location",
			location: http.Location{Type: http.InternalLocationType, MCPLocation: http.MCPLocationMemberList},
			pols:     []policies.Policy{caching, buffering, other},
		},
		{
			name:     "MCP aggregator location",
			location: http.Location{Type: http.ExternalLocationType, MCPLocation: http.MCPLocationAggregator},
			pols:     []policies.Policy{caching},
			expFiles: map[string][]string{
				"ProxySettingsPolicy_test_caching_mcp.conf": {"proxy_read_timeout 30s;"},
			},
			absent: map[string][]string{
				"ProxySettingsPolicy_test_caching_mcp.conf": {"proxy_cache"},
			},
		},
		{
			name:     "MCP redirect location",
			location: http.Location{Type: http.RedirectLocationType, MCPLocation: http.MCPLocationRedirect},
			pols:     []policies.Policy{caching},
			expFiles: map[string][]string{
				"ProxySettingsPolicy_test_caching_mcp.conf": {"proxy_read_timeout 30s;"},
			},
			absent: map[string][]string{
				"ProxySettingsPolicy_test_caching_mcp.conf": {"proxy_cache"},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			for _, generate := range []func([]policies.Policy, http.Location) policies.GenerateResultFiles{
				generator.GenerateForLocation,
				generator.GenerateForInternalLocation,
			} {
				g := NewWithT(t)
				files := generate(test.pols, test.location)

				contents := make(map[string]string, len(files))
				for _, file := range files {
					contents[file.Name] = string(file.Content)
				}
				g.Expect(contents).To(HaveLen(len(test.expFiles)))

				for name, expected := range test.expFiles {
					g.Expect(contents).To(HaveKey(name))
					for _, s := range expected {
						g.Expect(contents[name]).To(ContainSubstring(s))
					}
				}
				for name, absent := range test.absent {
					for _, s := range absent {
						g.Expect(contents[name]).ToNot(ContainSubstring(s))
					}
				}
			}
		})
	}
}

func TestGenerateNoPolicies(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	generator := proxysettings.NewGenerator(false, testCacheZoneName)

	resFiles := generator.GenerateForHTTP([]policies.Policy{})
	g.Expect(resFiles).To(BeEmpty())

	resFiles = generator.GenerateForHTTP([]policies.Policy{&ngfAPIv1alpha2.ObservabilityPolicy{}})
	g.Expect(resFiles).To(BeEmpty())

	resFiles = generator.GenerateForLocation([]policies.Policy{}, http.Location{})
	g.Expect(resFiles).To(BeEmpty())

	resFiles = generator.GenerateForLocation([]policies.Policy{&ngfAPIv1alpha2.ObservabilityPolicy{}}, http.Location{})
	g.Expect(resFiles).To(BeEmpty())

	resFiles = generator.GenerateForInternalLocation([]policies.Policy{}, http.Location{})
	g.Expect(resFiles).To(BeEmpty())

	resFiles = generator.GenerateForInternalLocation(
		[]policies.Policy{&ngfAPIv1alpha2.ObservabilityPolicy{}},
		http.Location{},
	)
	g.Expect(resFiles).To(BeEmpty())
}

func cachePurgePolicy(allow []string) *ngfAPIv1alpha1.ProxySettingsPolicy {
	return &ngfAPIv1alpha1.ProxySettingsPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test-ns",
			Name:      "test-psp",
		},
		Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
			Caching: &ngfAPIv1alpha1.ProxyCache{
				CachePurgeAllow: allow,
			},
		},
	}
}

func TestGenerateCachePurgeAllow(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name               string
		expGeoStrings      []string
		expLocationStrings []string
		notLocationStrings []string
		allow              []string
		plus               bool
	}{
		{
			name:  "plus with IP/CIDR allowlist emits geo block and references its variable",
			plus:  true,
			allow: []string{"10.0.0.0/8", "203.0.113.5"},
			expGeoStrings: []string{
				"geo $nginx_gateway_cache_allow_746573742d6e73_746573742d707370 {",
				"default 0;",
				"10.0.0.0/8 1;",
				"203.0.113.5 1;",
				"map $request_method $nginx_gateway_cache_purge_746573742d6e73_746573742d707370 {",
				"PURGE   $nginx_gateway_cache_allow_746573742d6e73_746573742d707370;",
			},
			expLocationStrings: []string{"proxy_cache_purge $nginx_gateway_cache_purge_746573742d6e73_746573742d707370;"},
			notLocationStrings: []string{"10.0.0.0/8"},
		},
		{
			name:               "no plus does not emit geo block or purge directive",
			plus:               false,
			allow:              []string{"10.0.0.0/8"},
			expGeoStrings:      nil,
			notLocationStrings: []string{"proxy_cache_purge"},
		},
		{
			name:               "empty allowlist does not emit geo block or purge directive",
			plus:               true,
			allow:              nil,
			expGeoStrings:      nil,
			notLocationStrings: []string{"proxy_cache_purge"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			generator := proxysettings.NewGenerator(test.plus, testCacheZoneName)
			policy := cachePurgePolicy(test.allow)

			httpFiles := generator.GenerateForHTTP([]policies.Policy{policy})
			var geoFile *policies.File
			for i := range httpFiles {
				if strings.HasSuffix(httpFiles[i].Name, "_cache_purge_geo.conf") {
					geoFile = &httpFiles[i]
				}
			}
			if len(test.expGeoStrings) == 0 {
				g.Expect(geoFile).To(BeNil())
			} else {
				g.Expect(geoFile).NotTo(BeNil())
				g.Expect(geoFile.Name).To(Equal("ProxySettingsPolicy_test-ns_test-psp_cache_purge_geo.conf"))
				for _, str := range test.expGeoStrings {
					g.Expect(string(geoFile.Content)).To(ContainSubstring(str))
				}
			}

			for _, locFiles := range []policies.GenerateResultFiles{
				generator.GenerateForLocation([]policies.Policy{policy}, http.Location{}),
				generator.GenerateForInternalLocation([]policies.Policy{policy}, http.Location{}),
			} {
				g.Expect(locFiles).To(HaveLen(1))
				content := string(locFiles[0].Content)
				for _, str := range test.expLocationStrings {
					g.Expect(content).To(ContainSubstring(str))
				}
				for _, str := range test.notLocationStrings {
					g.Expect(content).NotTo(ContainSubstring(str))
				}
			}
		})
	}
}

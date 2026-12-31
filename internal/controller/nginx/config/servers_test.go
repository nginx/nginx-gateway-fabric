package config

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/format"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	inference "sigs.k8s.io/gateway-api-inference-extension/api/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/http"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/clientsettings"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/policiesfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/proxysettings"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/shared"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

var (
	httpBaseHeaders             = createBaseProxySetHeaders("", httpUpgradeHeader, httpConnectionHeader)
	grpcBaseHeaders             = createBaseProxySetHeaders("", grpcAuthorityHeader)
	alwaysFalseKeepAliveChecker = func(_ string) bool { return false }
)

//nolint:gosec // Tests with mock SSL/TLS configuration data, not real credentials.
func TestExecuteServers(t *testing.T) {
	t.Parallel()

	conf := dataplane.Configuration{
		HTTPServers: []dataplane.VirtualServer{
			{
				IsDefault: true,
				Port:      8080,
			},
			{
				Hostname: "example.com",
				Port:     8080,
			},
			{
				Hostname: "cafe.example.com",
				Port:     8080,
				Policies: []policies.Policy{
					&policiesfakes.PolicyMock{},
				},
				PathRules: []dataplane.PathRule{
					{
						Path:     "/",
						PathType: dataplane.PathTypePrefix,
						MatchRules: []dataplane.MatchRule{
							{
								Filters: dataplane.HTTPFilters{
									SnippetsFilters: []dataplane.SnippetsFilter{
										{
											LocationSnippet: &dataplane.Snippet{
												Name:     "location-snippet",
												Contents: "location snippet contents",
											},
											ServerSnippet: &dataplane.Snippet{
												Name:     "server-snippet",
												Contents: "server snippet contents",
											},
										},
									},
									RequestMirrors: []*dataplane.HTTPRequestMirrorFilter{
										{
											Name:      helpers.GetPointer("mirror-filter"),
											Namespace: helpers.GetPointer("test-ns"),
											Target:    helpers.GetPointer(http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-0"),
											Percent:   helpers.GetPointer(float64(50)),
										},
									},
									AuthenticationFilter: &dataplane.AuthenticationFilter{
										Basic: &dataplane.AuthBasic{
											SecretName:      "auth-basic-filter",
											SecretNamespace: "test-ns",
											Realm:           "Basic Restricted",
											Data:            []byte("user:$apr1$cred"),
										},
									},
								},
								Match: dataplane.Match{},
								BackendGroup: dataplane.BackendGroup{
									Source:  types.NamespacedName{Namespace: "test", Name: "route1"},
									RuleIdx: 0,
									Backends: []dataplane.Backend{
										{
											UpstreamName: "test_foo_443",
											Valid:        true,
											Weight:       1,
										},
									},
								},
							},
						},
					},
					{
						Path:     http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-0",
						PathType: dataplane.PathTypeExact,
						MatchRules: []dataplane.MatchRule{
							{
								Match: dataplane.Match{},
								BackendGroup: dataplane.BackendGroup{
									Source:  types.NamespacedName{Namespace: "test", Name: "route1"},
									RuleIdx: 0,
									Backends: []dataplane.Backend{
										{
											UpstreamName: "test_foo_443",
											Valid:        true,
											Weight:       1,
										},
									},
								},
							},
						},
					},
				},
			},
		},
		SSLServers: []dataplane.VirtualServer{
			{
				IsDefault: true,
				Port:      8443,
			},
			{
				Hostname: "example.com",
				SSL: &dataplane.SSL{
					KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"},
				},
				Port: 8443,
			},
			{
				Hostname: "cafe.example.com",
				SSL: &dataplane.SSL{
					KeyPairIDs:          []dataplane.SSLKeyPairID{"test-keypair"},
					Protocols:           "TLSv1.2 TLSv1.3",
					Ciphers:             "ECDHE-RSA-AES128-GCM-SHA256:ECDHE-RSA-AES256-GCM-SHA384:HIGH:!aNULL:!MD5",
					PreferServerCiphers: true,
				},
				Port: 8443,
				PathRules: []dataplane.PathRule{
					{
						Path:     "/",
						PathType: dataplane.PathTypePrefix,
						MatchRules: []dataplane.MatchRule{
							{
								Match: dataplane.Match{},
								BackendGroup: dataplane.BackendGroup{
									Source:  types.NamespacedName{Namespace: "test", Name: "route1"},
									RuleIdx: 0,
									Backends: []dataplane.Backend{
										{
											UpstreamName: "test_foo_443",
											Valid:        true,
											Weight:       1,
											VerifyTLS: &dataplane.VerifyTLS{
												CertBundleID: "test-foo",
												Hostname:     "test-foo.example.com",
											},
										},
									},
								},
								Filters: dataplane.HTTPFilters{
									AuthenticationFilter: &dataplane.AuthenticationFilter{
										JWT: &dataplane.AuthJWT{
											SecretName:      "auth-jwt-filter",
											SecretNamespace: "test-ns",
											Realm:           "JWT Restricted",
											KeyCache:        helpers.GetPointer(ngfAPIv1alpha1.Duration("10s")),
											Data:            []byte("token"),
										},
									},
								},
							},
						},
					},
				},
				Policies: []policies.Policy{
					&policiesfakes.PolicyMock{},
				},
			},
		},
	}

	expSubStrings := map[string]int{
		"listen 8080 default_server;":     1,
		"listen 8080;":                    2,
		"listen 8443 ssl;":                2,
		"listen 8443 ssl default_server;": 1,
		"server_name example.com;":        2,
		"server_name cafe.example.com;":   2,
		"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;":              2,
		"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;":          2,
		"ssl_protocols TLSv1.2 TLSv1.3;":                                                        1,
		"ssl_ciphers ECDHE-RSA-AES128-GCM-SHA256:ECDHE-RSA-AES256-GCM-SHA384:HIGH:!aNULL:!MD5;": 1,
		"ssl_prefer_server_ciphers on;":                                                         1,
		"proxy_ssl_server_name on;":                                                             1,
		"proxy_ssl_verify on;":                                                                  1,
		"proxy_ssl_verify_depth 4;":                                                             1,
		"status_zone":                                                                           0,
		"include /etc/nginx/includes/location-snippet.conf":                                     1,
		"include /etc/nginx/includes/server-snippet.conf":                                       1,
		"auth_basic \"Basic Restricted\";":                                                      1,
		"auth_basic_user_file /etc/nginx/secrets/basic_auth_test-ns_auth-basic-filter;":         1,
		"auth_jwt \"JWT Restricted\";":                                                          1,
		"auth_jwt_key_file /etc/nginx/secrets/jwt_auth_test-ns_auth-jwt-filter;":                1,
		"auth_jwt_key_cache 10s;":                                                               1,
		"mirror /_ngf-internal-mirror-my-backend-test/route1-0;":                                1,
		"if ($__ngf_internal_mirror_my_backend_test_route1_0_50_00 = \"\")":                     1,
		"return 204": 1,
	}

	type assertion func(g *WithT, data string)

	expectedResults := map[string]assertion{
		httpConfigFile: func(g *WithT, data string) {
			for expSubStr, expCount := range expSubStrings {
				g.Expect(strings.Count(data, expSubStr)).To(
					Equal(expCount), fmt.Sprintf("expected '%s' to appear %d times in generated config", expSubStr, expCount),
				)
			}

			mirrorLoc := locationBlock(data, "= /_ngf-internal-mirror-my-backend-test/route1-0")
			g.Expect(mirrorLoc).ToNot(BeEmpty())
			g.Expect(mirrorLoc).To(ContainSubstring("proxy_cache off;"))
		},
		httpMatchVarsFile: func(g *WithT, data string) {
			g.Expect(data).To(Equal("{}"))
		},
		includesFolder + "/include-1.conf": func(g *WithT, data string) {
			g.Expect(data).To(Equal("include-1"))
		},
		includesFolder + "/include-2.conf": func(g *WithT, data string) {
			g.Expect(data).To(Equal("include-2"))
		},
		includesFolder + "/location-snippet.conf": func(g *WithT, data string) {
			g.Expect(data).To(Equal("location snippet contents"))
		},
		includesFolder + "/server-snippet.conf": func(g *WithT, data string) {
			g.Expect(data).To(Equal("server snippet contents"))
		},
	}

	g := NewWithT(t)

	fakeGenerator := newEmptyPolicyGenerator()
	fakeGenerator.GenerateForServerFunc = func([]policies.Policy, http.Server) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{
				Name:    "include-1.conf",
				Content: []byte("include-1"),
			},
			{
				Name:    "include-2.conf",
				Content: []byte("include-2"),
			},
		}
	}

	var upstreams []http.Upstream

	gen := GeneratorImpl{}
	results := gen.executeServers(conf, fakeGenerator, alwaysFalseKeepAliveChecker, upstreams)
	g.Expect(results).To(HaveLen(len(expectedResults)))

	for _, res := range results {
		g.Expect(expectedResults).To(HaveKey(res.dest), "executeServers returned unexpected result destination")

		assertData := expectedResults[res.dest]
		assertData(g, string(res.data))
	}
}

func newEmptyPolicyGenerator() *policiesfakes.GeneratorMock {
	return &policiesfakes.GeneratorMock{
		GenerateForServerFunc: func([]policies.Policy, http.Server) policies.GenerateResultFiles {
			return nil
		},
		GenerateForLocationFunc: func([]policies.Policy, http.Location) policies.GenerateResultFiles {
			return nil
		},
		GenerateForInternalLocationFunc: func([]policies.Policy, http.Location) policies.GenerateResultFiles {
			return nil
		},
	}
}

func TestExecuteServers_TLSOptions(t *testing.T) {
	t.Parallel()
	conf := dataplane.Configuration{
		SSLServers: []dataplane.VirtualServer{
			{
				Hostname: "test-protocols-only.com",
				SSL: &dataplane.SSL{
					KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair-1"},
					Protocols:  "TLSv1.3",
				},
				Port: 8443,
			},
			{
				Hostname: "test-ciphers-only.com",
				SSL: &dataplane.SSL{
					KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair-2"},
					Ciphers:    "ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384",
				},
				Port: 8443,
			},
			{
				Hostname: "test-prefer-server-ciphers.com",
				SSL: &dataplane.SSL{
					KeyPairIDs:          []dataplane.SSLKeyPairID{"test-keypair-3"},
					PreferServerCiphers: true,
				},
				Port: 8443,
			},
			{
				Hostname: "test-all-options.com",
				SSL: &dataplane.SSL{
					KeyPairIDs:          []dataplane.SSLKeyPairID{"test-keypair-4"},
					Protocols:           "TLSv1.2 TLSv1.3",
					Ciphers:             "ECDHE-RSA-AES128-GCM-SHA256:ECDHE-RSA-AES256-GCM-SHA384:HIGH:!aNULL:!MD5",
					PreferServerCiphers: true,
					SessionCache:        "shared:ssl_gw_https:10m",
					SessionTimeout:      "1d",
					EcdhCurve:           "secp384r1:prime256v1",
					CertificateCache:    "max=1000 inactive=20s valid=1m",
				},
				Port: 8443,
			},
		},
	}

	expSubStrings := map[string]int{
		"ssl_protocols TLSv1.3;": 1,
		"ssl_ciphers ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384;":                1,
		"ssl_prefer_server_ciphers on;":                                                         2,
		"ssl_protocols TLSv1.2 TLSv1.3;":                                                        1,
		"ssl_ciphers ECDHE-RSA-AES128-GCM-SHA256:ECDHE-RSA-AES256-GCM-SHA384:HIGH:!aNULL:!MD5;": 1,
		"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair-1.pem;":            1,
		"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair-2.pem;":            1,
		"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair-3.pem;":            1,
		"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair-4.pem;":            1,
		"ssl_session_cache shared:ssl_gw_https:10m;":                                            1,
		"ssl_session_timeout 1d;":                                                               1,
		"ssl_ecdh_curve secp384r1:prime256v1;":                                                  1,
		"ssl_certificate_cache max=1000 inactive=20s valid=1m;":                                 1,
	}

	type assertion func(g *WithT, data string)

	expectedResults := map[string]assertion{
		httpConfigFile: func(g *WithT, data string) {
			for expSubStr, expCount := range expSubStrings {
				g.Expect(strings.Count(data, expSubStr)).To(Equal(expCount))
			}
		},
		httpMatchVarsFile: func(g *WithT, data string) {
			g.Expect(data).To(Equal("{}"))
		},
	}

	g := NewWithT(t)

	upstreams := make([]http.Upstream, 1)

	fakeGenerator := newEmptyPolicyGenerator()
	gen := GeneratorImpl{}
	results := gen.executeServers(conf, fakeGenerator, alwaysFalseKeepAliveChecker, upstreams)

	g.Expect(results).To(HaveLen(len(expectedResults)))

	for _, res := range results {
		g.Expect(expectedResults).To(HaveKey(res.dest))
		assertData := expectedResults[res.dest]
		assertData(g, string(res.data))
	}
}

func TestExecuteServers_MultiCertSNI(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	conf := dataplane.Configuration{
		SSLServers: []dataplane.VirtualServer{
			{
				Hostname: "multi-cert.example.com",
				SSL: &dataplane.SSL{
					KeyPairIDs: []dataplane.SSLKeyPairID{"keypair-rsa", "keypair-ecdsa"},
				},
				Port: 8443,
			},
		},
	}

	expSubStrings := map[string]int{
		"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/keypair-rsa.pem;":       1,
		"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/keypair-ecdsa.pem;":     1,
		"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/keypair-rsa.pem;":   1,
		"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/keypair-ecdsa.pem;": 1,
	}

	var upstreams []http.Upstream

	fakeGenerator := newEmptyPolicyGenerator()
	gen := GeneratorImpl{}
	results := gen.executeServers(conf, fakeGenerator, alwaysFalseKeepAliveChecker, upstreams)

	var configData string
	for _, res := range results {
		if res.dest == httpConfigFile {
			configData = string(res.data)
			break
		}
	}

	g.Expect(configData).NotTo(BeEmpty(), "expected http config file to be generated")

	for expSubStr, expCount := range expSubStrings {
		g.Expect(strings.Count(configData, expSubStr)).To(
			Equal(expCount),
			fmt.Sprintf("expected '%s' to appear %d time(s) in generated config", expSubStr, expCount),
		)
	}
}

func TestExecuteServers_IPFamily(t *testing.T) {
	t.Parallel()
	httpServers := []dataplane.VirtualServer{
		{
			IsDefault: true,
			Port:      8080,
		},
		{
			Hostname: "example.com",
			Port:     8080,
		},
	}
	sslServers := []dataplane.VirtualServer{
		{
			IsDefault: true,
			Port:      8443,
		},
		{
			Hostname: "example.com",
			SSL: &dataplane.SSL{
				KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"},
			},
			Port: 8443,
		},
	}
	sslServers443 := []dataplane.VirtualServer{
		{
			IsDefault: true,
			Port:      443,
		},
		{
			Hostname: "example.com",
			SSL: &dataplane.SSL{
				KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"},
			},
			Port: 443,
		},
	}
	tlsServers := []dataplane.Layer4VirtualServer{
		{
			IsDefault: true,
			Hostname:  "*.example.com",
			Port:      8443,
		},
	}
	tests := []struct {
		msg                string
		expectedHTTPConfig map[string]int
		config             dataplane.Configuration
	}{
		{
			msg: "http and ssl servers with IPv4 IP family",
			config: dataplane.Configuration{
				HTTPServers: httpServers,
				SSLServers:  sslServers,
				BaseHTTPConfig: dataplane.BaseHTTPConfig{
					IPFamily: dataplane.IPv4,
				},
			},
			expectedHTTPConfig: map[string]int{
				"listen 8080 default_server;":     1,
				"listen 8080;":                    1,
				"listen 8443 ssl default_server;": 1,
				"listen 8443 ssl;":                1,
				"server_name example.com;":        2,
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;":     1,
				"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;": 1,
				"ssl_reject_handshake on;": 1,
			},
		},
		{
			msg: "http, ssl servers, and tls servers with IPv6 IP family",
			config: dataplane.Configuration{
				HTTPServers: httpServers,
				SSLServers:  append(sslServers, sslServers443...),
				BaseHTTPConfig: dataplane.BaseHTTPConfig{
					IPFamily: dataplane.IPv6,
				},
				TLSServers: tlsServers,
			},
			expectedHTTPConfig: map[string]int{
				"listen [::]:8080 default_server;":                                             1,
				"listen [::]:8080;":                                                            1,
				"listen [::]:443 ssl default_server;":                                          1,
				"listen [::]:443 ssl;":                                                         1,
				fmt.Sprintf("listen %shttps8443.sock ssl;", SocketBasePath):                    1,
				fmt.Sprintf("listen %shttps8443.sock ssl default_server;", SocketBasePath):     1,
				"server_name example.com;":                                                     3,
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;":     2,
				"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;": 2,
				"ssl_reject_handshake on;":                                                     2,
			},
		},
		{
			msg: "http and ssl servers with Dual IP family",
			config: dataplane.Configuration{
				HTTPServers: httpServers,
				SSLServers:  sslServers,
				BaseHTTPConfig: dataplane.BaseHTTPConfig{
					IPFamily: dataplane.Dual,
				},
			},
			expectedHTTPConfig: map[string]int{
				"listen 8080 default_server;":     1,
				"listen 8080;":                    1,
				"listen 8443 ssl default_server;": 1,
				"listen 8443 ssl;":                1,
				"server_name example.com;":        2,
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;":     1,
				"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;": 1,
				"ssl_reject_handshake on;":             1,
				"listen [::]:8080 default_server;":     1,
				"listen [::]:8080;":                    1,
				"listen [::]:8443 ssl default_server;": 1,
				"listen [::]:8443 ssl;":                1,
				"status_zone":                          0,
				"real_ip_header proxy-protocol;":       0,
				"real_ip_recursive on;":                0,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			var upstreams []http.Upstream

			gen := GeneratorImpl{}
			results := gen.executeServers(test.config, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, upstreams)

			g.Expect(results).To(HaveLen(2))
			serverConf := string(results[0].data)
			httpMatchConf := string(results[1].data)
			g.Expect(httpMatchConf).To(Equal("{}"))

			for expSubStr, expCount := range test.expectedHTTPConfig {
				g.Expect(strings.Count(serverConf, expSubStr)).To(Equal(expCount))
			}
		})
	}
}

func TestExecuteServers_RewriteClientIP(t *testing.T) {
	t.Parallel()
	httpServers := []dataplane.VirtualServer{
		{
			IsDefault: true,
			Port:      8080,
		},
		{
			Hostname: "example.com",
			Port:     8080,
		},
	}

	sslServers := []dataplane.VirtualServer{
		{
			IsDefault: true,
			Port:      8443,
		},
		{
			Hostname: "example.com",
			SSL: &dataplane.SSL{
				KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"},
			},
			Port: 8443,
		},
	}
	tests := []struct {
		msg                string
		expectedHTTPConfig map[string]int
		config             dataplane.Configuration
	}{
		{
			msg: "rewrite client IP settings configured with proxy protocol",
			config: dataplane.Configuration{
				HTTPServers: httpServers,
				SSLServers:  sslServers,
				BaseHTTPConfig: dataplane.BaseHTTPConfig{
					IPFamily: dataplane.Dual,
					RewriteClientIPSettings: dataplane.RewriteClientIPSettings{
						Mode:             dataplane.RewriteIPModeProxyProtocol,
						TrustedAddresses: []string{"10.56.73.51/32"},
						IPRecursive:      false,
					},
				},
			},
			expectedHTTPConfig: map[string]int{
				"set_real_ip_from 10.56.73.51/32;":                                             4,
				"real_ip_header proxy_protocol;":                                               4,
				"listen 8080 default_server proxy_protocol;":                                   1,
				"listen 8080 proxy_protocol;":                                                  1,
				"listen 8443 ssl default_server proxy_protocol;":                               1,
				"listen 8443 ssl proxy_protocol;":                                              1,
				"server_name example.com;":                                                     2,
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;":     1,
				"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;": 1,
				"ssl_reject_handshake on;":                                                     1,
				"listen [::]:8080 default_server proxy_protocol;":                              1,
				"listen [::]:8080 proxy_protocol;":                                             1,
				"listen [::]:8443 ssl default_server proxy_protocol;":                          1,
				"listen [::]:8443 ssl proxy_protocol;":                                         1,
				"real_ip_recursive on;":                                                        0,
			},
		},
		{
			msg: "rewrite client IP settings configured with x-forwarded-for",
			config: dataplane.Configuration{
				HTTPServers: httpServers,
				SSLServers:  sslServers,
				BaseHTTPConfig: dataplane.BaseHTTPConfig{
					IPFamily: dataplane.Dual,
					RewriteClientIPSettings: dataplane.RewriteClientIPSettings{
						Mode:             dataplane.RewriteIPModeXForwardedFor,
						TrustedAddresses: []string{"10.1.1.3/32", "2.2.2.2", "2001:db8::/32"},
						IPRecursive:      true,
					},
				},
			},
			expectedHTTPConfig: map[string]int{
				"set_real_ip_from 10.1.1.3/32;":   4,
				"set_real_ip_from 2.2.2.2;":       4,
				"set_real_ip_from 2001:db8::/32;": 4,
				"real_ip_header X-Forwarded-For;": 4,
				"real_ip_recursive on;":           4,
				"listen 8080 default_server;":     1,
				"listen 8080;":                    1,
				"listen 8443 ssl default_server;": 1,
				"listen 8443 ssl;":                1,
				"server_name example.com;":        2,
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;":     1,
				"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;": 1,
				"ssl_reject_handshake on;":             1,
				"listen [::]:8080 default_server;":     1,
				"listen [::]:8080;":                    1,
				"listen [::]:8443 ssl default_server;": 1,
				"listen [::]:8443 ssl;":                1,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			var upstreams []http.Upstream

			gen := GeneratorImpl{}
			results := gen.executeServers(test.config, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, upstreams)
			g.Expect(results).To(HaveLen(2))
			serverConf := string(results[0].data)
			httpMatchConf := string(results[1].data)
			g.Expect(httpMatchConf).To(Equal("{}"))

			for expSubStr, expCount := range test.expectedHTTPConfig {
				g.Expect(strings.Count(serverConf, expSubStr)).To(Equal(expCount))
			}
		})
	}
}

func TestExecuteServers_Plus(t *testing.T) {
	t.Parallel()
	config := dataplane.Configuration{
		HTTPServers: []dataplane.VirtualServer{
			{
				Hostname: "example.com",
			},
			{
				Hostname: "example2.com",
			},
		},
		SSLServers: []dataplane.VirtualServer{
			{
				Hostname: "example.com",
				SSL: &dataplane.SSL{
					KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"},
				},
			},
		},
	}

	expectedHTTPConfig := map[string]int{
		"status_zone example.com;":  2,
		"status_zone example2.com;": 1,
	}

	g := NewWithT(t)

	gen := GeneratorImpl{plus: true}
	generator := &policiesfakes.GeneratorMock{
		GenerateForServerFunc: func([]policies.Policy, http.Server) policies.GenerateResultFiles {
			return nil
		},
		GenerateForLocationFunc: func([]policies.Policy, http.Location) policies.GenerateResultFiles {
			return nil
		},
		GenerateForInternalLocationFunc: func([]policies.Policy, http.Location) policies.GenerateResultFiles {
			return nil
		},
	}

	upstreams := []http.Upstream{
		{
			Name: "healthcheck_backend_443",
			HealthCheck: http.HealthCheck{
				Active: &http.ActiveHealthCheck{
					Interval:   helpers.GetPointer("5s"),
					Path:       helpers.GetPointer("/healthz"),
					Mandatory:  helpers.GetPointer(false),
					Persistent: helpers.GetPointer(false),
				},
			},
			ProxySSLVerify: &http.ProxySSLVerify{
				Name:               "backend.example.com",
				TrustedCertificate: "/etc/nginx/secrets/backend-ca.pem",
			},
		},
	}
	results := gen.executeServers(config, generator, alwaysFalseKeepAliveChecker, upstreams)
	g.Expect(results).To(HaveLen(2))

	serverConf := string(results[0].data)

	for expSubStr, expCount := range expectedHTTPConfig {
		g.Expect(strings.Count(serverConf, expSubStr)).To(Equal(expCount))
	}

	for _, directive := range []string{
		"location @hc-healthcheck_backend_443",
		"proxy_pass https://healthcheck_backend_443;",
		"proxy_ssl_server_name on;",
		"proxy_ssl_verify on;",
		"proxy_ssl_verify_depth 4;",
		"proxy_ssl_name backend.example.com;",
		"proxy_ssl_trusted_certificate /etc/nginx/secrets/backend-ca.pem;",
		"health_check interval=5s uri=/healthz;",
	} {
		g.Expect(serverConf).To(ContainSubstring(directive))
	}
}

func TestExecuteForDefaultServers(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		msg       string
		httpPorts []int
		sslPorts  []int
		conf      dataplane.Configuration
	}{
		{
			conf: dataplane.Configuration{},
			msg:  "no default servers",
		},
		{
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						IsDefault: true,
						Port:      80,
					},
				},
			},
			httpPorts: []int{80},
			msg:       "only HTTP default server",
		},
		{
			conf: dataplane.Configuration{
				SSLServers: []dataplane.VirtualServer{
					{
						IsDefault: true,
						Port:      443,
					},
				},
			},
			sslPorts: []int{443},
			msg:      "only HTTPS default server",
		},
		{
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						IsDefault: true,
						Port:      80,
					},
					{
						IsDefault: true,
						Port:      8080,
					},
				},
				SSLServers: []dataplane.VirtualServer{
					{
						IsDefault: true,
						Port:      443,
					},
					{
						IsDefault: true,
						Port:      8443,
					},
				},
			},
			httpPorts: []int{80, 8080},
			sslPorts:  []int{443, 8443},
			msg:       "multiple HTTP and HTTPS default servers",
		},
	}

	sslDefaultFmt := "listen %d ssl default_server"
	httpDefaultFmt := "listen %d default_server"

	for _, tc := range testcases {
		t.Run(tc.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gen := GeneratorImpl{}
			var upstreams []http.Upstream
			serverResults := gen.executeServers(tc.conf, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, upstreams)
			g.Expect(serverResults).To(HaveLen(2))
			serverConf := string(serverResults[0].data)
			httpMatchConf := string(serverResults[1].data)
			g.Expect(httpMatchConf).To(Equal("{}"))

			for _, expPort := range tc.httpPorts {
				g.Expect(serverConf).To(ContainSubstring(fmt.Sprintf(httpDefaultFmt, expPort)))
			}

			for _, expPort := range tc.sslPorts {
				g.Expect(serverConf).To(ContainSubstring(fmt.Sprintf(sslDefaultFmt, expPort)))
			}
		})
	}
}

//nolint:gosec // Tests with mock SSL/TLS configuration data, not real credentials.
func TestCreateServers(t *testing.T) {
	t.Parallel()
	const (
		sslKeyPairID = "test-keypair"
	)

	hrNsName := types.NamespacedName{Namespace: "test", Name: "route1"}

	fooGroup := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_foo_80",
				Valid:        true,
				Weight:       1,
			},
		},
	}

	// barGroup has two backends, which should generate a proxy pass with a variable.
	barGroup := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 1,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_bar_80",
				Valid:        true,
				Weight:       50,
			},
			{
				UpstreamName: "test_bar2_80",
				Valid:        true,
				Weight:       50,
			},
		},
	}

	// baz group has an invalid backend, which should generate a proxy pass to the invalid ref backend.
	bazGroup := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 2,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_baz_80",
				Valid:        false,
				Weight:       1,
			},
		},
	}

	btpGroup := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 3,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_btp_80",
				Valid:        true,
				Weight:       1,
				VerifyTLS: &dataplane.VerifyTLS{
					CertBundleID: "test-btp",
					Hostname:     "test-btp.example.com",
				},
			},
		},
	}

	keepAliveGroup := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 4,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_keep_alive_80",
				Valid:        true,
				Weight:       1,
			},
		},
	}

	filterGroup1 := dataplane.BackendGroup{Source: hrNsName, RuleIdx: 3}

	filterGroup2 := dataplane.BackendGroup{Source: hrNsName, RuleIdx: 4}

	invalidFilterGroup := dataplane.BackendGroup{Source: hrNsName, RuleIdx: 5}

	cafePathRules := []dataplane.PathRule{
		{
			Path:     "/",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{
						Method: helpers.GetPointer("POST"),
					},
					BackendGroup: fooGroup,
				},
				{
					Match: dataplane.Match{
						Method: helpers.GetPointer("PATCH"),
					},
					BackendGroup: fooGroup,
				},
				{
					// should generate an "any" httpmatch since other matches exists for /
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/test",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					// A match with all possible fields set
					Match: dataplane.Match{
						Method: helpers.GetPointer("GET"),
						Headers: []dataplane.HTTPHeaderMatch{
							{
								Name:  "Version",
								Value: "V1",
								Type:  dataplane.MatchTypeExact,
							},
							{
								Name:  "test",
								Value: "foo",
								Type:  dataplane.MatchTypeExact,
							},
							{
								Name:  "my-header",
								Value: "my-value",
								Type:  dataplane.MatchTypeExact,
							},
						},
						QueryParams: []dataplane.HTTPQueryParamMatch{
							{
								// query names and values should not be normalized to lowercase
								Name:  "GrEat",
								Value: "EXAMPLE",
								Type:  dataplane.MatchTypeExact,
							},
							{
								Name:  "test",
								Value: "foo=bar",
								Type:  dataplane.MatchTypeExact,
							},
						},
					},
					BackendGroup: barGroup,
				},
			},
		},
		{
			Path:     "/path-only",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: bazGroup,
				},
			},
		},
		{
			Path:     "/backend-tls-policy",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: btpGroup,
				},
			},
		},
		{
			Path:     "/redirect-implicit-port",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						RequestRedirect: &dataplane.HTTPRequestRedirectFilter{
							Hostname: helpers.GetPointer("foo.example.com"),
						},
					},
					BackendGroup: filterGroup1,
				},
			},
		},
		{
			Path:     "/redirect-explicit-port",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						RequestRedirect: &dataplane.HTTPRequestRedirectFilter{
							Hostname: helpers.GetPointer("bar.example.com"),
							Port:     helpers.GetPointer[int32](8080),
						},
					},
					BackendGroup: filterGroup2,
				},
			},
		},
		{
			Path:     "/redirect-with-headers",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{
						Headers: []dataplane.HTTPHeaderMatch{
							{
								Name:  "redirect",
								Value: "this",
								Type:  dataplane.MatchTypeExact,
							},
						},
					},
					Filters: dataplane.HTTPFilters{
						RequestRedirect: &dataplane.HTTPRequestRedirectFilter{
							Hostname: helpers.GetPointer("foo.example.com"),
							Port:     helpers.GetPointer[int32](8080),
						},
					},
					BackendGroup: filterGroup1,
				},
			},
		},
		{
			Path:     "/rewrite",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						RequestURLRewrite: &dataplane.HTTPURLRewriteFilter{
							Hostname: helpers.GetPointer("new.example.com"),
							Path: &dataplane.HTTPPathModifier{
								Type:        dataplane.ReplaceFullPath,
								Replacement: "/replacement",
							},
						},
					},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/rewrite-with-headers",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{
						Headers: []dataplane.HTTPHeaderMatch{
							{
								Name:  "rewrite",
								Value: "this",
								Type:  dataplane.MatchTypeExact,
							},
						},
					},
					Filters: dataplane.HTTPFilters{
						RequestURLRewrite: &dataplane.HTTPURLRewriteFilter{
							Hostname: helpers.GetPointer("new.example.com"),
							Path: &dataplane.HTTPPathModifier{
								Type:        dataplane.ReplacePrefixMatch,
								Replacement: "/prefix-replacement",
							},
						},
					},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/mirror",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						RequestMirrors: []*dataplane.HTTPRequestMirrorFilter{
							{
								Name:      helpers.GetPointer("mirror-filter"),
								Namespace: helpers.GetPointer("test-ns"),
								Target:    helpers.GetPointer(http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-0"),
							},
						},
					},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-0",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/mirror-filter-percentage-defined",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						RequestMirrors: []*dataplane.HTTPRequestMirrorFilter{
							{
								Name:      helpers.GetPointer("mirror-filter-percentage-defined"),
								Namespace: helpers.GetPointer("test-ns"),
								Target:    helpers.GetPointer(http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-1"),
								Percent:   helpers.GetPointer(float64(50)),
							},
						},
					},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-1",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/mirror-filter-100-percent",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						RequestMirrors: []*dataplane.HTTPRequestMirrorFilter{
							{
								Name:      helpers.GetPointer("mirror-filter-100-percent"),
								Namespace: helpers.GetPointer("test-ns"),
								Target:    helpers.GetPointer(http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-2"),
								Percent:   helpers.GetPointer(float64(100)),
							},
						},
					},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-2",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/mirror-filter-0-percent",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						RequestMirrors: []*dataplane.HTTPRequestMirrorFilter{
							{
								Name:      helpers.GetPointer("mirror-filter-0-percent"),
								Namespace: helpers.GetPointer("test-ns"),
								Target:    helpers.GetPointer(http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-3"),
								Percent:   helpers.GetPointer(float64(0)),
							},
						},
					},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-3",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/mirror-filter-duplicate-targets",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						RequestMirrors: []*dataplane.HTTPRequestMirrorFilter{
							{
								Name:      helpers.GetPointer("mirror-filter-duplicate-targets-0-percent"),
								Namespace: helpers.GetPointer("test-ns"),
								Target:    helpers.GetPointer(http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-4"),
								Percent:   helpers.GetPointer(float64(0)),
							},
							{
								Name:      helpers.GetPointer("mirror-filter-duplicate-targets-25-percent"),
								Namespace: helpers.GetPointer("test-ns"),
								Target:    helpers.GetPointer(http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-4"),
								Percent:   helpers.GetPointer(float64(25)),
							},
							{
								Name:      helpers.GetPointer("mirror-filter-duplicate-targets-50-percent"),
								Namespace: helpers.GetPointer("test-ns"),
								Target:    helpers.GetPointer(http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-4"),
								Percent:   helpers.GetPointer(float64(50)),
							},
						},
					},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     http.InternalMirrorRoutePathPrefix + "-my-backend-test/route1-4",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/grpc/mirror",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						RequestMirrors: []*dataplane.HTTPRequestMirrorFilter{
							{
								Name:      helpers.GetPointer("grpc-mirror-filter"),
								Namespace: helpers.GetPointer("test-ns"),
								Target:    helpers.GetPointer(http.InternalMirrorRoutePathPrefix + "-my-grpc-backend-test/route1-0"),
							},
						},
					},
					BackendGroup: fooGroup,
					GRPC:         true,
				},
			},
		},
		{
			Path:     http.InternalMirrorRoutePathPrefix + "-my-grpc-backend-test/route1-0",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
					GRPC:         true,
				},
			},
		},
		{
			Path:     "/invalid-filter",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						InvalidFilter: &dataplane.InvalidHTTPFilter{},
					},
					BackendGroup: invalidFilterGroup,
				},
			},
		},
		{
			Path:     "/invalid-filter-with-headers",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{
						Headers: []dataplane.HTTPHeaderMatch{
							{
								Name:  "filter",
								Value: "this",
								Type:  dataplane.MatchTypeExact,
							},
						},
					},
					Filters: dataplane.HTTPFilters{
						InvalidFilter: &dataplane.InvalidHTTPFilter{},
					},
					BackendGroup: invalidFilterGroup,
				},
			},
		},
		{
			Path:     "/exact",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/test",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{
						Method: helpers.GetPointer("GET"),
					},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/proxy-set-headers",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
					Filters: dataplane.HTTPFilters{
						RequestHeaderModifiers: &dataplane.HTTPHeaderFilter{
							Add: []dataplane.HTTPHeader{
								{
									Name:  "my-header",
									Value: "some-value-123",
								},
							},
						},
						ResponseHeaderModifiers: &dataplane.HTTPHeaderFilter{
							Add: []dataplane.HTTPHeader{
								{
									Name:  "my-header-response",
									Value: "some-value-response-123",
								},
							},
						},
					},
				},
			},
		},
		{
			Path:     "/grpc/method",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
					GRPC:         true,
				},
			},
		},
		{
			Path:     "/grpc-with-backend-tls-policy/method",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: btpGroup,
					GRPC:         true,
				},
			},
		},
		{
			Path:     "/include-path-only-match",
			PathType: dataplane.PathTypeExact,
			Policies: []policies.Policy{
				&policiesfakes.PolicyMock{},
			},
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/include-header-match",
			PathType: dataplane.PathTypeExact,
			Policies: []policies.Policy{
				&policiesfakes.PolicyMock{},
			},
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{
						Method: helpers.GetPointer("GET"),
					},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/keep-alive-enabled",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: keepAliveGroup,
				},
			},
		},
		{
			Path:     "/redirect-with-path",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						RequestRedirect: &dataplane.HTTPRequestRedirectFilter{
							Hostname:   helpers.GetPointer("redirect.example.com"),
							StatusCode: helpers.GetPointer(301),
							Port:       helpers.GetPointer[int32](8080),
							Path: &dataplane.HTTPPathModifier{
								Type:        dataplane.ReplaceFullPath,
								Replacement: "/replacement",
							},
						},
					},
					BackendGroup: fooGroup,
				},
			},
		},
	}

	conf := dataplane.Configuration{
		HTTPServers: []dataplane.VirtualServer{
			{
				IsDefault: true,
				Port:      8080,
			},
			{
				Hostname:  "cafe.example.com",
				PathRules: cafePathRules,
				Port:      8080,
				Policies: []policies.Policy{
					&policiesfakes.PolicyMock{},
					&policiesfakes.PolicyMock{},
				},
			},
		},
		SSLServers: []dataplane.VirtualServer{
			{
				IsDefault: true,
				Port:      8443,
			},
			{
				Hostname:  "cafe.example.com",
				SSL:       &dataplane.SSL{KeyPairIDs: []dataplane.SSLKeyPairID{sslKeyPairID}},
				PathRules: cafePathRules,
				Port:      8443,
				Policies: []policies.Policy{
					&policiesfakes.PolicyMock{},
					&policiesfakes.PolicyMock{},
				},
			},
		},
		TLSServers: []dataplane.Layer4VirtualServer{
			{
				Hostname: "app.example.com",
				Port:     8443,
				Upstreams: []dataplane.Layer4Upstream{
					{Name: "sup", Weight: 0},
				},
			},
		},
	}

	expMatchPairs := httpMatchPairs{
		"1_0": {
			{Method: "POST", RedirectPath: "/_ngf-internal-rule0-route0"},
			{Method: "PATCH", RedirectPath: "/_ngf-internal-rule0-route1"},
			{RedirectPath: "/_ngf-internal-rule0-route2", Any: true},
		},
		"1_1": {
			{
				Method:       "GET",
				Headers:      []string{"Version:Exact:V1", "test:Exact:foo", "my-header:Exact:my-value"},
				QueryParams:  []string{"GrEat=Exact=EXAMPLE", "test=Exact=foo=bar"},
				RedirectPath: "/_ngf-internal-rule1-route0",
			},
		},
		"1_6": {
			{RedirectPath: "/_ngf-internal-rule6-route0", Headers: []string{"redirect:Exact:this"}},
		},
		"1_8": {
			{
				Headers:      []string{"rewrite:Exact:this"},
				RedirectPath: "/_ngf-internal-rule8-route0",
			},
		},
		"1_22": {
			{
				Headers:      []string{"filter:Exact:this"},
				RedirectPath: "/_ngf-internal-rule22-route0",
			},
		},
		"1_24": {
			{
				Method:       "GET",
				RedirectPath: "/_ngf-internal-rule24-route0",
				Headers:      nil,
				QueryParams:  nil,
				Any:          false,
			},
		},
		"1_29": {
			{
				Method:       "GET",
				RedirectPath: "/_ngf-internal-rule29-route0",
			},
		},
	}

	allExpMatchPair := make(httpMatchPairs)
	maps.Copy(allExpMatchPair, expMatchPairs)
	modifiedMatchPairs := modifyMatchPairs(expMatchPairs)
	maps.Copy(allExpMatchPair, modifiedMatchPairs)

	rewriteProxySetHeaders := []http.Header{
		{
			Name:  "Host",
			Value: "new.example.com",
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedFor),
			Value: "$proxy_add_x_forwarded_for",
		},
		{
			Name:  string(v1alpha2.HeaderXRealIP),
			Value: "$remote_addr",
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedProto),
			Value: "$scheme",
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedHost),
			Value: "$host",
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedPort),
			Value: "$server_port",
		},
		{
			Name:  "Upgrade",
			Value: "$http_upgrade",
		},
		{
			Name:  "Connection",
			Value: "$connection_upgrade",
		},
	}

	externalIncludes := []shared.Include{
		{Name: "/etc/nginx/includes/include-1.conf", Content: []byte("include-1")},
	}

	internalIncludes := []shared.Include{
		{Name: "/etc/nginx/includes/internal-include-1.conf", Content: []byte("include-1")},
	}

	getExpectedLocations := func(isHTTPS bool) []http.Location {
		port := 8080
		ssl := ""
		if isHTTPS {
			port = 8443
			ssl = "SSL_"
		}

		return []http.Location{
			{
				Path:         "/",
				HTTPMatchKey: ssl + "1_0",
				Type:         http.RedirectLocationType,
				Includes:     externalIncludes,
			},
			{
				Path:            "/_ngf-internal-rule0-route0",
				ProxyPass:       "http://test_foo_80$request_uri",
				ProxySetHeaders: httpBaseHeaders,
				Type:            http.InternalLocationType,
				Includes:        internalIncludes,
			},
			{
				Path:            "/_ngf-internal-rule0-route1",
				ProxyPass:       "http://test_foo_80$request_uri",
				ProxySetHeaders: httpBaseHeaders,
				Type:            http.InternalLocationType,
				Includes:        internalIncludes,
			},
			{
				Path:            "/_ngf-internal-rule0-route2",
				ProxyPass:       "http://test_foo_80$request_uri",
				ProxySetHeaders: httpBaseHeaders,
				Type:            http.InternalLocationType,
				Includes:        internalIncludes,
			},
			{
				Path:         "/test/",
				HTTPMatchKey: ssl + "1_1",
				Type:         http.RedirectLocationType,
				Includes:     externalIncludes,
			},
			{
				Path:            "/_ngf-internal-rule1-route0",
				ProxyPass:       "http://$group_test__route1_rule1_pathRule0$request_uri",
				ProxySetHeaders: httpBaseHeaders,
				Type:            http.InternalLocationType,
				Includes:        internalIncludes,
			},
			{
				Path:            "/path-only/",
				ProxyPass:       "http://invalid-backend-ref",
				ProxySetHeaders: httpBaseHeaders,
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:            "= /path-only",
				ProxyPass:       "http://invalid-backend-ref",
				ProxySetHeaders: httpBaseHeaders,
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:            "/backend-tls-policy/",
				ProxyPass:       "https://test_btp_80",
				ProxySetHeaders: httpBaseHeaders,
				ProxySSLVerify: &http.ProxySSLVerify{
					Name:               "test-btp.example.com",
					TrustedCertificate: "/etc/nginx/secrets/test-btp.crt",
				},
				Type:     http.ExternalLocationType,
				Includes: externalIncludes,
			},
			{
				Path:            "= /backend-tls-policy",
				ProxyPass:       "https://test_btp_80",
				ProxySetHeaders: httpBaseHeaders,
				ProxySSLVerify: &http.ProxySSLVerify{
					Name:               "test-btp.example.com",
					TrustedCertificate: "/etc/nginx/secrets/test-btp.crt",
				},
				Type:     http.ExternalLocationType,
				Includes: externalIncludes,
			},
			{
				Path: "/redirect-implicit-port/",
				Return: &http.Return{
					Code: 302,
					Body: fmt.Sprintf("$scheme://foo.example.com:%d$request_uri", port),
				},
				Type:     http.HTTPRedirectLocationType,
				Includes: externalIncludes,
			},
			{
				Path: "= /redirect-implicit-port",
				Return: &http.Return{
					Code: 302,
					Body: fmt.Sprintf("$scheme://foo.example.com:%d$request_uri", port),
				},
				Type:     http.HTTPRedirectLocationType,
				Includes: externalIncludes,
			},
			{
				Path: "/redirect-explicit-port/",
				Return: &http.Return{
					Code: 302,
					Body: "$scheme://bar.example.com:8080$request_uri",
				},
				Type:     http.HTTPRedirectLocationType,
				Includes: externalIncludes,
			},
			{
				Path: "= /redirect-explicit-port",
				Return: &http.Return{
					Code: 302,
					Body: "$scheme://bar.example.com:8080$request_uri",
				},
				Type:     http.HTTPRedirectLocationType,
				Includes: externalIncludes,
			},
			{
				Path:         "/redirect-with-headers/",
				HTTPMatchKey: ssl + "1_6",
				Type:         http.RedirectLocationType,
				Includes:     externalIncludes,
			},
			{
				Path:         "= /redirect-with-headers",
				HTTPMatchKey: ssl + "1_6",
				Type:         http.RedirectLocationType,
				Includes:     externalIncludes,
			},
			{
				Path: "/_ngf-internal-rule6-route0",
				Return: &http.Return{
					Body: "$scheme://foo.example.com:8080$request_uri",
					Code: 302,
				},
				Type:     http.InternalLocationType,
				Includes: internalIncludes,
			},
			{
				Path:            "/rewrite/",
				Rewrites:        []string{"^ /replacement break"},
				ProxyPass:       "http://test_foo_80",
				ProxySetHeaders: rewriteProxySetHeaders,
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:            "= /rewrite",
				Rewrites:        []string{"^ /replacement break"},
				ProxyPass:       "http://test_foo_80",
				ProxySetHeaders: rewriteProxySetHeaders,
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:         "/rewrite-with-headers/",
				HTTPMatchKey: ssl + "1_8",
				Type:         http.RedirectLocationType,
				Includes:     externalIncludes,
			},
			{
				Path:         "= /rewrite-with-headers",
				HTTPMatchKey: ssl + "1_8",
				Type:         http.RedirectLocationType,
				Includes:     externalIncludes,
			},
			{
				Path:            "/_ngf-internal-rule8-route0",
				Rewrites:        []string{"^ $request_uri", "^/rewrite-with-headers([^?]*)? /prefix-replacement$1?$args? break"},
				ProxyPass:       "http://test_foo_80",
				ProxySetHeaders: rewriteProxySetHeaders,
				Type:            http.InternalLocationType,
				Includes:        internalIncludes,
			},
			{
				Path:            "/mirror/",
				ProxyPass:       "http://test_foo_80",
				ProxySetHeaders: httpBaseHeaders,
				MirrorPaths:     []string{"/_ngf-internal-mirror-my-backend-test/route1-0"},
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:            "= /mirror",
				ProxyPass:       "http://test_foo_80",
				ProxySetHeaders: httpBaseHeaders,
				MirrorPaths:     []string{"/_ngf-internal-mirror-my-backend-test/route1-0"},
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:              "= /_ngf-internal-mirror-my-backend-test/route1-0",
				ProxyPass:         "http://test_foo_80$request_uri",
				ProxySetHeaders:   httpBaseHeaders,
				Type:              http.InternalLocationType,
				DisableProxyCache: true,
				Includes:          externalIncludes,
			},
			{
				Path:            "= /mirror-filter-percentage-defined",
				ProxyPass:       "http://test_foo_80",
				ProxySetHeaders: httpBaseHeaders,
				MirrorPaths:     []string{"/_ngf-internal-mirror-my-backend-test/route1-1"},
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:                           "= /_ngf-internal-mirror-my-backend-test/route1-1",
				ProxyPass:                      "http://test_foo_80$request_uri",
				ProxySetHeaders:                httpBaseHeaders,
				MirrorSplitClientsVariableName: "__ngf_internal_mirror_my_backend_test_route1_1_50_00",
				Type:                           http.InternalLocationType,
				DisableProxyCache:              true,
				Includes:                       externalIncludes,
			},
			{
				Path:            "= /mirror-filter-100-percent",
				ProxyPass:       "http://test_foo_80",
				ProxySetHeaders: httpBaseHeaders,
				MirrorPaths:     []string{"/_ngf-internal-mirror-my-backend-test/route1-2"},
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:              "= /_ngf-internal-mirror-my-backend-test/route1-2",
				ProxyPass:         "http://test_foo_80$request_uri",
				ProxySetHeaders:   httpBaseHeaders,
				Type:              http.InternalLocationType,
				DisableProxyCache: true,
				Includes:          externalIncludes,
			},
			{
				Path:            "= /mirror-filter-0-percent",
				ProxyPass:       "http://test_foo_80",
				ProxySetHeaders: httpBaseHeaders,
				MirrorPaths:     []string{"/_ngf-internal-mirror-my-backend-test/route1-3"},
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:                           "= /_ngf-internal-mirror-my-backend-test/route1-3",
				ProxyPass:                      "http://test_foo_80$request_uri",
				ProxySetHeaders:                httpBaseHeaders,
				MirrorSplitClientsVariableName: "__ngf_internal_mirror_my_backend_test_route1_3_0_00",
				Type:                           http.InternalLocationType,
				DisableProxyCache:              true,
				Includes:                       externalIncludes,
			},
			{
				Path:            "= /mirror-filter-duplicate-targets",
				ProxyPass:       "http://test_foo_80",
				ProxySetHeaders: httpBaseHeaders,
				MirrorPaths:     []string{"/_ngf-internal-mirror-my-backend-test/route1-4"},
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:                           "= /_ngf-internal-mirror-my-backend-test/route1-4",
				ProxyPass:                      "http://test_foo_80$request_uri",
				ProxySetHeaders:                httpBaseHeaders,
				MirrorSplitClientsVariableName: "__ngf_internal_mirror_my_backend_test_route1_4_50_00",
				Type:                           http.InternalLocationType,
				DisableProxyCache:              true,
				Includes:                       externalIncludes,
			},
			{
				Path:            "= /grpc/mirror",
				GRPC:            true,
				ProxyPass:       "grpc://test_foo_80",
				ProxySetHeaders: grpcBaseHeaders,
				MirrorPaths:     []string{"/_ngf-internal-mirror-my-grpc-backend-test/route1-0"},
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:              "= /_ngf-internal-mirror-my-grpc-backend-test/route1-0",
				GRPC:              true,
				ProxyPass:         "grpc://test_foo_80",
				Rewrites:          []string{"^ $request_uri break"},
				ProxySetHeaders:   grpcBaseHeaders,
				Type:              http.InternalLocationType,
				DisableProxyCache: true,
				Includes:          externalIncludes,
			},
			{
				Path: "/invalid-filter/",
				Return: &http.Return{
					Code: http.StatusInternalServerError,
				},
				Type:     http.ExternalLocationType,
				Includes: externalIncludes,
			},
			{
				Path: "= /invalid-filter",
				Return: &http.Return{
					Code: http.StatusInternalServerError,
				},
				Type:     http.ExternalLocationType,
				Includes: externalIncludes,
			},
			{
				Path:         "/invalid-filter-with-headers/",
				HTTPMatchKey: ssl + "1_22",
				Type:         http.RedirectLocationType,
				Includes:     externalIncludes,
			},
			{
				Path:         "= /invalid-filter-with-headers",
				HTTPMatchKey: ssl + "1_22",
				Type:         http.RedirectLocationType,
				Includes:     externalIncludes,
			},
			{
				Path: "/_ngf-internal-rule22-route0",
				Return: &http.Return{
					Code: http.StatusInternalServerError,
				},
				Type:     http.InternalLocationType,
				Includes: internalIncludes,
			},
			{
				Path:            "= /exact",
				ProxyPass:       "http://test_foo_80",
				ProxySetHeaders: httpBaseHeaders,
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:         "= /test",
				HTTPMatchKey: ssl + "1_24",
				Type:         http.RedirectLocationType,
				Includes:     externalIncludes,
			},
			{
				Path:            "/_ngf-internal-rule24-route0",
				ProxyPass:       "http://test_foo_80$request_uri",
				ProxySetHeaders: httpBaseHeaders,
				Type:            http.InternalLocationType,
				Includes:        internalIncludes,
			},
			{
				Path:      "/proxy-set-headers/",
				ProxyPass: "http://test_foo_80",
				ProxySetHeaders: append([]http.Header{
					{
						Name:  "my-header",
						Value: "${my_header_header_var}some-value-123",
					},
				}, httpBaseHeaders...),
				ResponseHeaders: http.ResponseHeaders{
					Add: []http.Header{
						{
							Name:  "my-header-response",
							Value: "some-value-response-123",
						},
					},
					Set:    []http.Header{},
					Remove: []string{},
				},
				Type:     http.ExternalLocationType,
				Includes: externalIncludes,
			},
			{
				Path:      "= /proxy-set-headers",
				ProxyPass: "http://test_foo_80",
				ProxySetHeaders: append([]http.Header{
					{
						Name:  "my-header",
						Value: "${my_header_header_var}some-value-123",
					},
				}, httpBaseHeaders...),
				ResponseHeaders: http.ResponseHeaders{
					Add: []http.Header{
						{
							Name:  "my-header-response",
							Value: "some-value-response-123",
						},
					},
					Set:    []http.Header{},
					Remove: []string{},
				},
				Type:     http.ExternalLocationType,
				Includes: externalIncludes,
			},
			{
				Path:            "= /grpc/method",
				ProxyPass:       "grpc://test_foo_80",
				GRPC:            true,
				ProxySetHeaders: grpcBaseHeaders,
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:      "= /grpc-with-backend-tls-policy/method",
				ProxyPass: "grpcs://test_btp_80",
				ProxySSLVerify: &http.ProxySSLVerify{
					Name:               "test-btp.example.com",
					TrustedCertificate: "/etc/nginx/secrets/test-btp.crt",
				},
				GRPC:            true,
				ProxySetHeaders: grpcBaseHeaders,
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:            "= /include-path-only-match",
				ProxyPass:       "http://test_foo_80",
				ProxySetHeaders: httpBaseHeaders,
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path:         "= /include-header-match",
				HTTPMatchKey: ssl + "1_29",
				Type:         http.RedirectLocationType,
				Includes:     externalIncludes,
			},
			{
				Path:            "/_ngf-internal-rule29-route0",
				ProxyPass:       "http://test_foo_80$request_uri",
				ProxySetHeaders: httpBaseHeaders,
				Type:            http.InternalLocationType,
				Includes:        internalIncludes,
			},
			{
				Path:            "= /keep-alive-enabled",
				ProxyPass:       "http://test_keep_alive_80",
				ProxySetHeaders: createBaseProxySetHeaders("", httpUpgradeHeader, keepAliveConnectionHeader),
				Type:            http.ExternalLocationType,
				Includes:        externalIncludes,
			},
			{
				Path: "/redirect-with-path/",
				Type: http.HTTPRedirectLocationType,
				Return: &http.Return{
					Code: 301,
					Body: "$scheme://redirect.example.com:8080$uri$is_args$args",
				},
				Rewrites: []string{"^ /replacement"},
				Includes: externalIncludes,
			},
			{
				Path: "= /redirect-with-path",
				Type: http.HTTPRedirectLocationType,
				Return: &http.Return{
					Code: 301,
					Body: "$scheme://redirect.example.com:8080$uri$is_args$args",
				},
				Rewrites: []string{"^ /replacement"},
				Includes: externalIncludes,
			},
		}
	}

	expectedPEMPath := fmt.Sprintf("/etc/nginx/secrets/%s.pem", sslKeyPairID)

	expectedServers := []http.Server{
		{
			IsDefaultHTTP: true,
			Listen:        "8080",
		},
		{
			ServerName: "cafe.example.com",
			Locations:  getExpectedLocations(false),
			Includes:   []shared.Include{},
			Listen:     "8080",
			GRPC:       true,
		},
		{
			IsDefaultSSL: true,
			Listen:       getSocketNameHTTPS(8443),
			IsSocket:     true,
		},
		{
			ServerName: "cafe.example.com",
			SSL: &http.SSL{
				Certificates:    []string{expectedPEMPath},
				CertificateKeys: []string{expectedPEMPath},
			},
			MisdirectedRequestVars: &http.MisdirectedRequestVars{
				SNIVar:  "$sni_listener_id_8443",
				HostVar: "$host_listener_id_8443",
			},
			Locations: getExpectedLocations(true),
			Includes:  []shared.Include{},
			Listen:    getSocketNameHTTPS(8443),
			IsSocket:  true,
			GRPC:      true,
		},
	}

	g := NewWithT(t)

	fakeGenerator := newEmptyPolicyGenerator()
	fakeGenerator.GenerateForLocationFunc = func([]policies.Policy, http.Location) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{
				Name:    "include-1.conf",
				Content: []byte("include-1"),
			},
		}
	}
	fakeGenerator.GenerateForInternalLocationFunc = func([]policies.Policy, http.Location) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{
				Name:    "internal-include-1.conf",
				Content: []byte("include-1"),
			},
		}
	}

	keepAliveEnabledUpstream := http.Upstream{
		Name: "test_keep_alive_80",
		KeepAlive: http.UpstreamKeepAlive{
			Connections: helpers.GetPointer[int32](1),
		},
	}
	keepAliveCheck := newKeepAliveChecker([]http.Upstream{keepAliveEnabledUpstream})

	result, httpMatchPair := createServers(conf, fakeGenerator, keepAliveCheck, nil)

	format.MaxLength = 10000
	g.Expect(httpMatchPair).To(Equal(allExpMatchPair))
	g.Expect(helpers.Diff(expectedServers, result)).To(BeEmpty())
}

func modifyMatchPairs(matchPairs httpMatchPairs) httpMatchPairs {
	modified := make(httpMatchPairs)
	for k, v := range matchPairs {
		modifiedKey := "SSL_" + k
		modified[modifiedKey] = v
	}

	return modified
}

//nolint:gosec // Tests with mock SSL/TLS configuration data, not real credentials.
func TestCreateServersConflicts(t *testing.T) {
	t.Parallel()
	fooGroup := dataplane.BackendGroup{
		Source:  types.NamespacedName{Namespace: "test", Name: "route"},
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_foo_80",
				Valid:        true,
				Weight:       1,
			},
		},
	}
	barGroup := dataplane.BackendGroup{
		Source:  types.NamespacedName{Namespace: "test", Name: "route"},
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_bar_80",
				Valid:        true,
				Weight:       1,
			},
		},
	}
	bazGroup := dataplane.BackendGroup{
		Source:  types.NamespacedName{Namespace: "test", Name: "route"},
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_baz_80",
				Valid:        true,
				Weight:       1,
			},
		},
	}

	tests := []struct {
		name    string
		rules   []dataplane.PathRule
		expLocs []http.Location
	}{
		{
			name: "/coffee prefix, /coffee exact",
			rules: []dataplane.PathRule{
				{
					Path:     "/coffee",
					PathType: dataplane.PathTypePrefix,
					MatchRules: []dataplane.MatchRule{
						{
							Match:        dataplane.Match{},
							BackendGroup: fooGroup,
						},
					},
				},
				{
					Path:     "/coffee",
					PathType: dataplane.PathTypeExact,
					MatchRules: []dataplane.MatchRule{
						{
							Match:        dataplane.Match{},
							BackendGroup: barGroup,
						},
					},
				},
			},
			expLocs: []http.Location{
				{
					Path:            "/coffee/",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "= /coffee",
					ProxyPass:       "http://test_bar_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				createDefaultRootLocation(),
			},
		},
		{
			name: "/coffee prefix, /coffee/ prefix",
			rules: []dataplane.PathRule{
				{
					Path:     "/coffee",
					PathType: dataplane.PathTypePrefix,
					MatchRules: []dataplane.MatchRule{
						{
							Match:        dataplane.Match{},
							BackendGroup: fooGroup,
						},
					},
				},
				{
					Path:     "/coffee/",
					PathType: dataplane.PathTypePrefix,
					MatchRules: []dataplane.MatchRule{
						{
							Match:        dataplane.Match{},
							BackendGroup: barGroup,
						},
					},
				},
			},
			expLocs: []http.Location{
				{
					Path:            "= /coffee",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "/coffee/",
					ProxyPass:       "http://test_bar_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				createDefaultRootLocation(),
			},
		},
		{
			name: "/coffee prefix, /coffee/ prefix, /coffee exact",
			rules: []dataplane.PathRule{
				{
					Path:     "/coffee",
					PathType: dataplane.PathTypePrefix,
					MatchRules: []dataplane.MatchRule{
						{
							Match:        dataplane.Match{},
							BackendGroup: fooGroup,
						},
					},
				},
				{
					Path:     "/coffee/",
					PathType: dataplane.PathTypePrefix,
					MatchRules: []dataplane.MatchRule{
						{
							Match:        dataplane.Match{},
							BackendGroup: barGroup,
						},
					},
				},
				{
					Path:     "/coffee",
					PathType: dataplane.PathTypeExact,
					MatchRules: []dataplane.MatchRule{
						{
							Match:        dataplane.Match{},
							BackendGroup: bazGroup,
						},
					},
				},
			},
			expLocs: []http.Location{
				{
					Path:            "/coffee/",
					ProxyPass:       "http://test_bar_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "= /coffee",
					ProxyPass:       "http://test_baz_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				createDefaultRootLocation(),
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			httpServers := []dataplane.VirtualServer{
				{
					IsDefault: true,
					Port:      8080,
				},
				{
					Hostname:  "cafe.example.com",
					PathRules: test.rules,
					Port:      8080,
				},
			}
			expectedServers := []http.Server{
				{
					IsDefaultHTTP: true,
					Listen:        "8080",
				},
				{
					ServerName: "cafe.example.com",
					Locations:  test.expLocs,
					Listen:     "8080",
					Includes:   []shared.Include{},
				},
			}

			g := NewWithT(t)

			result, _ := createServers(
				dataplane.Configuration{HTTPServers: httpServers},
				newEmptyPolicyGenerator(),
				alwaysFalseKeepAliveChecker,
				nil,
			)
			g.Expect(helpers.Diff(expectedServers, result)).To(BeEmpty())
		})
	}
}

func TestCreateServers_Includes(t *testing.T) {
	t.Parallel()

	pathRules := []dataplane.PathRule{
		{
			Path:     "/",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Filters: dataplane.HTTPFilters{
						SnippetsFilters: []dataplane.SnippetsFilter{
							{
								LocationSnippet: &dataplane.Snippet{
									Name:     "location-snippet",
									Contents: "location snippet contents",
								},
								ServerSnippet: &dataplane.Snippet{
									Name:     "server-snippet",
									Contents: "server snippet contents",
								},
							},
						},
					},
				},
			},
		},
	}

	httpServers := []dataplane.VirtualServer{
		{
			IsDefault: true,
			Port:      8080,
		},
		{
			Hostname:  "http.example.com",
			PathRules: pathRules,
			Port:      8080,
			Policies: []policies.Policy{
				&policiesfakes.PolicyMock{},
			},
		},
	}

	sslServers := []dataplane.VirtualServer{
		{
			IsDefault: true,
			Port:      8443,
		},
		{
			Hostname:  "ssl.example.com",
			SSL:       &dataplane.SSL{KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"}},
			PathRules: pathRules,
			Port:      8443,
			Policies: []policies.Policy{
				&policiesfakes.PolicyMock{},
			},
		},
	}

	fakeGenerator := newEmptyPolicyGenerator()
	fakeGenerator.GenerateForLocationFunc = func([]policies.Policy, http.Location) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{
				Name:    "ext-policy.conf",
				Content: []byte("external policy conf"),
			},
		}
	}
	fakeGenerator.GenerateForServerFunc = func([]policies.Policy, http.Server) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{
				Name:    "server-policy.conf",
				Content: []byte("server policy conf"),
			},
		}
	}

	expServers := []http.Server{
		{
			IsDefaultHTTP: true,
		},
		{
			ServerName: "http.example.com",
			Locations: []http.Location{
				{
					Path: "= /",
					Includes: []shared.Include{
						{
							Name:    includesFolder + "/location-snippet.conf",
							Content: []byte("location snippet contents"),
						},
						{
							Name:    includesFolder + "/ext-policy.conf",
							Content: []byte("external policy conf"),
						},
					},
				},
			},
			Includes: []shared.Include{
				{
					Name:    includesFolder + "/server-policy.conf",
					Content: []byte("server policy conf"),
				},
				{
					Name:    includesFolder + "/server-snippet.conf",
					Content: []byte("server snippet contents"),
				},
			},
			Listen: "8080",
			GRPC:   true,
		},
		{
			IsDefaultSSL: true,
		},
		{
			ServerName: "ssl.example.com",
			Locations: []http.Location{
				{
					Path: "= /",
					Includes: []shared.Include{
						{
							Name:    includesFolder + "/location-snippet.conf",
							Content: []byte("location snippet contents"),
						},
						{
							Name:    includesFolder + "/ext-policy.conf",
							Content: []byte("external policy conf"),
						},
					},
				},
			},
			Includes: []shared.Include{
				{
					Name:    includesFolder + "/server-policy.conf",
					Content: []byte("server policy conf"),
				},
				{
					Name:    includesFolder + "/server-snippet.conf",
					Content: []byte("server snippet contents"),
				},
			},
		},
	}

	g := NewWithT(t)

	conf := dataplane.Configuration{HTTPServers: httpServers, SSLServers: sslServers}

	actualServers, matchPairs := createServers(conf, fakeGenerator, alwaysFalseKeepAliveChecker, nil)
	g.Expect(matchPairs).To(BeEmpty())
	g.Expect(actualServers).To(HaveLen(len(expServers)))

	for i, expServer := range expServers {
		g.Expect(actualServers[i].ServerName).To(Equal(expServer.ServerName))

		if actualServers[i].IsDefaultHTTP || actualServers[i].IsDefaultSSL {
			g.Expect(actualServers[i].Includes).To(BeEmpty())
		} else {
			g.Expect(actualServers[i].Includes).To(ConsistOf(expServer.Includes))
			g.Expect(actualServers[i].Locations).To(HaveLen(1))
			g.Expect(actualServers[i].Locations[0].Path).To(Equal(expServer.Locations[0].Path))
			g.Expect(actualServers[i].Locations[0].Includes).To(ConsistOf(expServer.Locations[0].Includes))
		}
	}
}

func TestCreateLocations_Includes(t *testing.T) {
	t.Parallel()

	httpServer := dataplane.VirtualServer{
		Hostname: "example.com",
		PathRules: []dataplane.PathRule{
			{
				Path:     "/",
				PathType: dataplane.PathTypeExact,
				MatchRules: []dataplane.MatchRule{
					{
						Filters: dataplane.HTTPFilters{
							SnippetsFilters: []dataplane.SnippetsFilter{
								{
									LocationSnippet: &dataplane.Snippet{
										Name:     "location-snippet",
										Contents: "location snippet contents",
									},
									ServerSnippet: &dataplane.Snippet{
										Name:     "server-snippet",
										Contents: "server snippet 2 contents",
									},
								},
							},
						},
					},
				},
			},
			{
				Path:     "/snippets-prefix-path",
				PathType: dataplane.PathTypePrefix,
				MatchRules: []dataplane.MatchRule{
					{
						Filters: dataplane.HTTPFilters{
							SnippetsFilters: []dataplane.SnippetsFilter{
								{
									LocationSnippet: &dataplane.Snippet{
										Name:     "prefix-path-location-snippet",
										Contents: "prefix path location snippet contents",
									},
								},
							},
						},
					},
				},
			},
			{
				Path:     "/snippets-with-method-match",
				PathType: dataplane.PathTypeExact,
				MatchRules: []dataplane.MatchRule{
					{
						Match: dataplane.Match{
							Method: helpers.GetPointer("GET"),
						},
						Filters: dataplane.HTTPFilters{
							SnippetsFilters: []dataplane.SnippetsFilter{
								{
									LocationSnippet: &dataplane.Snippet{
										Name:     "method-match-location-snippet",
										Contents: "method match location snippet contents",
									},
								},
							},
						},
					},
				},
			},
		},
		Port: 80,
	}

	externalPolicyInclude := shared.Include{
		Name:    includesFolder + "/ext-policy.conf",
		Content: []byte("external policy conf"),
	}

	internalPolicyInclude := shared.Include{
		Name:    includesFolder + "/int-policy.conf",
		Content: []byte("internal policy conf"),
	}

	// this test only covers the includes generated for locations, it does not test other location fields.
	expLocations := []http.Location{
		{
			Path: "= /",
			Includes: []shared.Include{
				{
					Name:    includesFolder + "/location-snippet.conf",
					Content: []byte("location snippet contents"),
				},
				externalPolicyInclude,
			},
		},
		{
			Path: "/snippets-prefix-path/",
			Includes: []shared.Include{
				{
					Name:    includesFolder + "/prefix-path-location-snippet.conf",
					Content: []byte("prefix path location snippet contents"),
				},
				externalPolicyInclude,
			},
		},
		{
			Path: "= /snippets-prefix-path",
			Includes: []shared.Include{
				{
					Name:    includesFolder + "/prefix-path-location-snippet.conf",
					Content: []byte("prefix path location snippet contents"),
				},
				externalPolicyInclude,
			},
		},
		{
			Path:     "= /snippets-with-method-match",
			Includes: []shared.Include{externalPolicyInclude},
		},
		{
			Path: "/_ngf-internal-rule2-route0",
			Includes: []shared.Include{
				{
					Name:    includesFolder + "/method-match-location-snippet.conf",
					Content: []byte("method match location snippet contents"),
				},
				internalPolicyInclude,
			},
		},
	}

	fakeGenerator := newEmptyPolicyGenerator()
	fakeGenerator.GenerateForLocationFunc = func([]policies.Policy, http.Location) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{
				Name:    "ext-policy.conf",
				Content: []byte("external policy conf"),
			},
		}
	}
	fakeGenerator.GenerateForInternalLocationFunc = func([]policies.Policy, http.Location) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{
				Name:    "int-policy.conf",
				Content: []byte("internal policy conf"),
			},
		}
	}

	locations, matches, grpc := createLocations(&httpServer, "1", fakeGenerator, alwaysFalseKeepAliveChecker, nil, nil)

	g := NewWithT(t)
	g.Expect(grpc).To(BeFalse())
	g.Expect(matches).To(HaveLen(1))
	g.Expect(locations).To(HaveLen(len(expLocations)))
	for i, location := range locations {
		g.Expect(location.Path).To(Equal(expLocations[i].Path))
		g.Expect(location.Includes).To(ConsistOf(expLocations[i].Includes))
	}
}

func TestCreateLocations_PolicyLocationSignal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		wantType http.LocationType
		filters  dataplane.HTTPFilters
	}{
		{
			name:     "Redirect rule produces HTTPRedirectLocationType.",
			filters:  dataplane.HTTPFilters{RequestRedirect: &dataplane.HTTPRequestRedirectFilter{}},
			wantType: http.HTTPRedirectLocationType,
		},
		{
			name:     "CORS rule produces CORSLocationType.",
			filters:  dataplane.HTTPFilters{CORSFilter: &dataplane.HTTPCORSFilter{}},
			wantType: http.CORSLocationType,
		},
		{
			name:     "Plain proxy rule produces ExternalLocationType.",
			wantType: http.ExternalLocationType,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			server := dataplane.VirtualServer{
				Hostname: "example.com",
				PathRules: []dataplane.PathRule{
					{
						Path:     "/",
						PathType: dataplane.PathTypeExact,
						MatchRules: []dataplane.MatchRule{
							{Filters: tc.filters},
						},
					},
				},
				Port: 80,
			}

			fakeGen := &policiesfakes.GeneratorMock{
				GenerateForLocationFunc: func(_ []policies.Policy, _ http.Location) policies.GenerateResultFiles {
					return nil
				},
			}
			createLocations(&server, "1", fakeGen, alwaysFalseKeepAliveChecker, nil, nil)

			calls := fakeGen.GenerateForLocationCalls()
			g.Expect(calls).To(HaveLen(1))
			g.Expect(calls[0].Location.Type).To(Equal(tc.wantType))
		})
	}
}

func TestCreateLocations_UnsafeMirrorPathsAreDropped(t *testing.T) {
	t.Parallel()

	const (
		safeTarget   = "/_ngf-internal-mirror-svc-test/route1-0"
		unsafeTarget = "/_ngf-internal-mirror-svc;} b-test/route1-0"
	)

	tests := []struct {
		name            string
		target          string
		expMirrorPaths  []string
		expInternalLocs int
	}{
		{
			name:            "safe target is kept",
			target:          safeTarget,
			expMirrorPaths:  []string{safeTarget},
			expInternalLocs: 1,
		},
		{
			name:            "unsafe target is dropped",
			target:          unsafeTarget,
			expMirrorPaths:  nil,
			expInternalLocs: 0,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			server := dataplane.VirtualServer{
				Hostname: "example.com",
				Port:     80,
				PathRules: []dataplane.PathRule{
					{
						Path:     "/",
						PathType: dataplane.PathTypePrefix,
						MatchRules: []dataplane.MatchRule{
							{
								Filters: dataplane.HTTPFilters{
									RequestMirrors: []*dataplane.HTTPRequestMirrorFilter{
										{Target: helpers.GetPointer(test.target)},
									},
								},
							},
						},
					},
					{
						Path:     test.target,
						PathType: dataplane.PathTypeExact,
						MatchRules: []dataplane.MatchRule{
							{},
						},
					},
				},
			}

			locs, _, _ := createLocations(
				&server,
				"1",
				&policiesfakes.GeneratorMock{
					GenerateForLocationFunc: func(_ []policies.Policy, _ http.Location) policies.GenerateResultFiles {
						return nil
					},
				},
				alwaysFalseKeepAliveChecker,
				nil,
				nil,
			)

			var mirrorPaths []string
			var internalLocs int
			for _, loc := range locs {
				mirrorPaths = append(mirrorPaths, loc.MirrorPaths...)
				if strings.Contains(loc.Path, http.InternalMirrorRoutePathPrefix) {
					internalLocs++
				}
			}

			g.Expect(mirrorPaths).To(Equal(test.expMirrorPaths))
			g.Expect(internalLocs).To(Equal(test.expInternalLocs))
			g.Expect(extractMirrorTargetsWithPercentages(server.PathRules)).To(HaveLen(test.expInternalLocs))
		})
	}
}

//nolint:gosec // Tests with mock SSL/TLS configuration data, not real credentials.
func TestCreateLocations_InferenceBackends(t *testing.T) {
	t.Parallel()

	hrNsName := types.NamespacedName{Namespace: "testNS", Name: "routeName"}
	// Expected paths encode the complete backend group identity, including route and path-rule indices.
	group0Path := fmt.Sprintf("/_ngf-internal-inference-%x-", "group_testNS__routeName_rule0_pathRule0")
	group1Path := fmt.Sprintf("/_ngf-internal-inference-%x-", "group_testNS__routeName_rule1_pathRule1")
	group2Path := fmt.Sprintf("/_ngf-internal-inference-%x-", "group_testNS__routeName_rule2_pathRule2")
	group3Path := fmt.Sprintf("/_ngf-internal-inference-%x-", "group_testNS__routeName_rule3_pathRule3")

	createInferenceBackend := func(
		upstreamName string, weight int32, eppName, clusterIP string,
	) dataplane.Backend {
		return dataplane.Backend{
			UpstreamName: upstreamName,
			Valid:        true,
			Weight:       weight,
			EndpointPickerConfig: &dataplane.EndpointPickerConfig{
				EndpointPickerRef: &inference.EndpointPickerRef{
					Name: inference.ObjectName(eppName),
					Port: &inference.Port{Number: 80},
				},
				NsName:    hrNsName.Namespace,
				ClusterIP: clusterIP,
			},
		}
	}

	singleInferenceBackend := createInferenceBackend("test_foo_80", 1, "test-epp", "10.96.0.10")

	multiInferencePrimaryBackend := createInferenceBackend("test_primary_pool_80", 70, "primary-pool", "10.96.0.20")
	multiInferenceSecondaryBackend := createInferenceBackend("test_secondary_pool_80", 30, "secondary-pool", "10.96.0.30")

	createBackendGroup := func(backends []dataplane.Backend) dataplane.BackendGroup {
		return dataplane.BackendGroup{
			Source:   hrNsName,
			Backends: backends,
		}
	}

	singleInferenceGroup := createBackendGroup([]dataplane.Backend{singleInferenceBackend})
	multipleInferenceGroup := createBackendGroup([]dataplane.Backend{
		multiInferencePrimaryBackend,
		multiInferenceSecondaryBackend,
	})

	// setBackendGroupIndices returns a new PathRule with updated RuleIdx and PathRuleIdx in all BackendGroups
	setBackendGroupIndices := func(pathRule dataplane.PathRule, ruleIdx int, pathRuleIdx int) dataplane.PathRule {
		// Create a copy of the PathRule
		newPathRule := pathRule

		// Create a copy of the MatchRules slice
		newPathRule.MatchRules = make([]dataplane.MatchRule, len(pathRule.MatchRules))
		copy(newPathRule.MatchRules, pathRule.MatchRules)

		// Update the BackendGroup indices in the copied MatchRules
		for matchRuleIdx := range newPathRule.MatchRules {
			newPathRule.MatchRules[matchRuleIdx].BackendGroup.RuleIdx = ruleIdx
			newPathRule.MatchRules[matchRuleIdx].BackendGroup.PathRuleIdx = pathRuleIdx
		}

		return newPathRule
	}

	// Helper function to create path rules
	createPathRule := func(path string, matchRules []dataplane.MatchRule) dataplane.PathRule {
		for i := range matchRules {
			matchRules[i].Inference = true
		}
		return dataplane.PathRule{
			Path:       path,
			PathType:   dataplane.PathTypeExact,
			MatchRules: matchRules,
		}
	}

	pathRuleInferenceOnly := createPathRule("/inference", []dataplane.MatchRule{
		{
			Match:        dataplane.Match{},
			BackendGroup: singleInferenceGroup,
		},
	})

	pathRuleInferenceWithMatch := createPathRule("/inference-match", []dataplane.MatchRule{
		{
			Match: dataplane.Match{
				Method: helpers.GetPointer("POST"),
			},
			BackendGroup: singleInferenceGroup,
		},
	})

	pathRuleMultipleInferenceBackends := createPathRule("/weighted-inference", []dataplane.MatchRule{
		{
			Match:        dataplane.Match{},
			BackendGroup: multipleInferenceGroup,
		},
	})

	pathRuleMultipleInferenceWithMatch := createPathRule("/weighted-inference-match", []dataplane.MatchRule{
		{
			Match: dataplane.Match{
				Method: helpers.GetPointer("GET"),
			},
			BackendGroup: multipleInferenceGroup,
		},
	})

	singleRouteMultipleMatchesSingleBackend := createPathRule(
		"/inference-multiple-matches-single-backend",
		[]dataplane.MatchRule{
			{
				Match:        dataplane.Match{},
				BackendGroup: singleInferenceGroup,
			},
			{
				Match:        dataplane.Match{},
				BackendGroup: singleInferenceGroup,
			},
		},
	)

	singleRouteMultipleMatchesMultipleBackends := createPathRule(
		"/inference-multiple-matches-multiple-backends",
		[]dataplane.MatchRule{
			{
				Match:        dataplane.Match{},
				BackendGroup: multipleInferenceGroup,
			},
			{
				Match:        dataplane.Match{},
				BackendGroup: multipleInferenceGroup,
			},
		},
	)

	proxySetHeaders := []http.Header{
		{Name: "Host", Value: "$gw_api_compliant_host"},
		{Name: string(v1alpha2.HeaderXForwardedFor), Value: "$proxy_add_x_forwarded_for"},
		{Name: string(v1alpha2.HeaderXRealIP), Value: "$remote_addr"},
		{Name: string(v1alpha2.HeaderXForwardedProto), Value: "$scheme"},
		{Name: string(v1alpha2.HeaderXForwardedHost), Value: "$host"},
		{Name: string(v1alpha2.HeaderXForwardedPort), Value: "$server_port"},
		{Name: "Upgrade", Value: "$http_upgrade"},
		{Name: "Connection", Value: "$connection_upgrade"},
	}

	tests := []struct {
		expMatches httpMatchPairs
		name       string
		pathRules  []dataplane.PathRule
		expLocs    []http.Location
	}{
		{
			name:      "inference only, no internal locations for matches",
			pathRules: []dataplane.PathRule{pathRuleInferenceOnly},
			expLocs: []http.Location{
				{
					Path:            "= /inference",
					Type:            http.InferenceExternalLocationType,
					ProxyPass:       "http://$inference_endpoint",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.10:80"},
				},
				createDefaultRootLocation(),
			},
			expMatches: httpMatchPairs{},
		},
		{
			name:      "inference with match, needs internal locations for matches",
			pathRules: []dataplane.PathRule{pathRuleInferenceWithMatch},
			expLocs: []http.Location{
				{
					Path:         "= /inference-match",
					Type:         http.RedirectLocationType,
					HTTPMatchKey: "1_0",
				},
				{
					Path:            group0Path + "backend0",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.10:80"},
				},
				createDefaultRootLocation(),
			},
			expMatches: httpMatchPairs{
				"1_0": {
					{Method: "POST", RedirectPath: group0Path + "backend0"},
				},
			},
		},
		{
			name:      "multiple weighted inference backends, no match conditions",
			pathRules: []dataplane.PathRule{pathRuleMultipleInferenceBackends},
			expLocs: []http.Location{
				{
					Path:            group0Path + "backend0",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.20:80"},
				},
				{
					Path:            group0Path + "backend1",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.30:80"},
				},
				{
					Path:     "= /weighted-inference",
					Type:     http.ExternalLocationType,
					Rewrites: []string{"^ $inference_backend_group_testNS__routeName_rule0_pathRule0 last"},
				},
				createDefaultRootLocation(),
			},
			expMatches: httpMatchPairs{},
		},
		{
			name:      "single route multiple matches with single backend",
			pathRules: []dataplane.PathRule{singleRouteMultipleMatchesSingleBackend},
			expLocs: []http.Location{
				{
					Path:         "= /inference-multiple-matches-single-backend",
					Type:         http.RedirectLocationType,
					HTTPMatchKey: "1_0",
				},
				{
					Path:            group0Path + "backend0",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.10:80"},
				},
				createDefaultRootLocation(),
			},
			expMatches: httpMatchPairs{
				"1_0": {
					{Any: true, RedirectPath: group0Path + "backend0"},
					{Any: true, RedirectPath: group0Path + "backend0"},
				},
			},
		},
		{
			name:      "single route multiple matches with multiple backends",
			pathRules: []dataplane.PathRule{singleRouteMultipleMatchesMultipleBackends},
			expLocs: []http.Location{
				{
					Path:         "= /inference-multiple-matches-multiple-backends",
					Type:         http.RedirectLocationType,
					HTTPMatchKey: "1_0",
				},
				{
					Path:            group0Path + "backend0",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.20:80"},
				},
				{
					Path:            group0Path + "backend1",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.30:80"},
				},
				{
					Path:     group0Path + "split-clients",
					Type:     http.InternalLocationType,
					Rewrites: []string{"^ $inference_backend_group_testNS__routeName_rule0_pathRule0 last"},
				},
				createDefaultRootLocation(),
			},
			expMatches: httpMatchPairs{
				"1_0": {
					{Any: true, RedirectPath: group0Path + "split-clients"},
					{Any: true, RedirectPath: group0Path + "split-clients"},
				},
			},
		},
		{
			name:      "multiple weighted inference backends with match conditions",
			pathRules: []dataplane.PathRule{pathRuleMultipleInferenceWithMatch},
			expLocs: []http.Location{
				{
					Path:         "= /weighted-inference-match",
					Type:         http.RedirectLocationType,
					HTTPMatchKey: "1_0",
				},
				{
					Path:            group0Path + "backend0",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.20:80"},
				},
				{
					Path:            group0Path + "backend1",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.30:80"},
				},
				{
					Path:     group0Path + "split-clients",
					Type:     http.InternalLocationType,
					Rewrites: []string{"^ $inference_backend_group_testNS__routeName_rule0_pathRule0 last"},
				},
				createDefaultRootLocation(),
			},
			expMatches: httpMatchPairs{
				"1_0": {
					{Method: "GET", RedirectPath: group0Path + "split-clients"},
				},
			},
		},
		{
			name: "mixed multiple path rules with different inference configurations",
			pathRules: []dataplane.PathRule{
				setBackendGroupIndices(pathRuleInferenceOnly, 0, 0),
				setBackendGroupIndices(pathRuleInferenceWithMatch, 1, 1),
				setBackendGroupIndices(pathRuleMultipleInferenceBackends, 2, 2),
				setBackendGroupIndices(pathRuleMultipleInferenceWithMatch, 3, 3),
			},
			expLocs: []http.Location{
				// 1. Single inference pool locations (rule index 0) — single backend, no match
				{
					Path:            "= /inference",
					Type:            http.InferenceExternalLocationType,
					ProxyPass:       "http://$inference_endpoint",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.10:80"},
				},
				// 2. Single inference pool with match (rule index 1)
				{
					Path:         "= /inference-match",
					Type:         http.RedirectLocationType,
					HTTPMatchKey: "1_1",
				},
				{
					Path:            group1Path + "backend0",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.10:80"},
				},
				// 3. Multiple inference pools, no match (rule index 2)
				{
					Path:            group2Path + "backend0",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.20:80"},
				},
				{
					Path:            group2Path + "backend1",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.30:80"},
				},
				{
					Path:     "= /weighted-inference",
					Type:     http.ExternalLocationType,
					Rewrites: []string{"^ $inference_backend_group_testNS__routeName_rule2_pathRule2 last"},
				},
				// 4. Multiple inference pools with match (rule index 3)
				{
					Path:         "= /weighted-inference-match",
					Type:         http.RedirectLocationType,
					HTTPMatchKey: "1_3",
				},
				{
					Path:            group3Path + "backend0",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.20:80"},
				},
				{
					Path:            group3Path + "backend1",
					Type:            http.InternalLocationType,
					ProxyPass:       "http://$inference_endpoint$request_uri",
					ProxySetHeaders: proxySetHeaders,
					InferenceEPP:    &http.InferenceEPPConfig{Endpoint: "10.96.0.30:80"},
				},
				{
					Path:     group3Path + "split-clients",
					Type:     http.InternalLocationType,
					Rewrites: []string{"^ $inference_backend_group_testNS__routeName_rule3_pathRule3 last"},
				},
				createDefaultRootLocation(),
			},
			expMatches: httpMatchPairs{
				"1_1": {
					{Method: "POST", RedirectPath: group1Path + "backend0"},
				},
				"1_3": {
					{
						Method:       "GET",
						RedirectPath: group3Path + "split-clients",
					},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			locs, matches, _ := createLocations(
				&dataplane.VirtualServer{
					Hostname:  "example.com",
					PathRules: tc.pathRules,
					Port:      80,
				},
				"1",
				newEmptyPolicyGenerator(),
				alwaysFalseKeepAliveChecker,
				nil,
				nil,
			)

			g.Expect(helpers.Diff(tc.expLocs, locs)).To(BeEmpty())
			g.Expect(matches).To(Equal(tc.expMatches))
		})
	}
}

func TestCreateLocations_InferenceRoutesSharingPath(t *testing.T) {
	t.Parallel()

	for _, backendCount := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d backends per route", backendCount), func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			rule := dataplane.PathRule{
				Path:     "/inference",
				PathType: dataplane.PathTypeExact,
			}
			var groups []dataplane.BackendGroup
			ipCounter := 0
			for _, routeName := range []string{"route-a", "route-b"} {
				// Both routes have rule zero and the same path-rule index, but distinct header matches.
				group := dataplane.BackendGroup{
					Source: types.NamespacedName{Namespace: "test", Name: routeName},
				}
				for backendIdx := range backendCount {
					eppName := fmt.Sprintf("%s-epp-%d", routeName, backendIdx)
					ipCounter++
					group.Backends = append(group.Backends, dataplane.Backend{
						UpstreamName: eppName,
						Valid:        true,
						Weight:       1,
						EndpointPickerConfig: &dataplane.EndpointPickerConfig{
							NsName:    "test",
							ClusterIP: fmt.Sprintf("10.96.0.%d", ipCounter),
							EndpointPickerRef: &inference.EndpointPickerRef{
								Name: inference.ObjectName(eppName),
								Port: &inference.Port{Number: 9002},
							},
						},
					})
				}
				groups = append(groups, group)
				rule.MatchRules = append(rule.MatchRules, dataplane.MatchRule{
					BackendGroup: group,
					Inference:    true,
					Match: dataplane.Match{Headers: []dataplane.HTTPHeaderMatch{
						{Name: "X-Route", Value: routeName, Type: dataplane.MatchTypeExact},
					}},
				})
			}

			server := &dataplane.VirtualServer{Hostname: "example.com", Port: 80, PathRules: []dataplane.PathRule{rule}}
			locs, matches, _ := createLocations(
				server, "1", newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, nil, nil,
			)
			locationsByPath := make(map[string]http.Location, len(locs))
			for _, loc := range locs {
				g.Expect(locationsByPath).NotTo(HaveKey(loc.Path), "duplicate location %s", loc.Path)
				locationsByPath[loc.Path] = loc
			}
			maxLocs, _ := getMaxLocationCountAndPathMap(server.PathRules)
			g.Expect(maxLocs).To(Equal(len(locs)))
			g.Expect(matches["1_0"]).To(HaveLen(2))
			g.Expect(matches["1_0"][0].RedirectPath).NotTo(Equal(matches["1_0"][1].RedirectPath))
			splits := createBackendGroupSplitClients(groups)
			if backendCount == 1 {
				g.Expect(splits).To(BeEmpty())
			} else {
				g.Expect(splits).To(HaveLen(2))
			}
			for routeIdx, group := range groups {
				match := matches["1_0"][routeIdx]
				g.Expect(match.Headers).To(Equal([]string{"X-Route:Exact:" + group.Source.Name}))
				prefix := fmt.Sprintf("/_ngf-internal-inference-%x-", group.Name())
				if backendCount == 1 {
					g.Expect(match.RedirectPath).To(Equal(prefix + "backend0"))
				} else {
					g.Expect(match.RedirectPath).To(Equal(prefix + "split-clients"))
					g.Expect(locationsByPath).To(HaveKey(match.RedirectPath))
					g.Expect(locationsByPath[match.RedirectPath].Rewrites).To(Equal(
						[]string{"^ $" + splits[routeIdx].VariableName + " last"},
					))
					g.Expect(splits[routeIdx].Distributions).To(HaveLen(backendCount))
				}
				for backendIdx, backend := range group.Backends {
					path := prefix + fmt.Sprintf("backend%d", backendIdx)
					g.Expect(locationsByPath).To(HaveKey(path))
					g.Expect(locationsByPath[path].InferenceEPP).To(Equal(&http.InferenceEPPConfig{
						Endpoint: backend.EndpointPickerConfig.ClusterIP + ":9002",
					}))
					g.Expect(locationsByPath[path].ProxyPass).To(Equal("http://$inference_endpoint$request_uri"))
					if backendCount > 1 {
						g.Expect(splits[routeIdx].Distributions[backendIdx]).To(Equal(http.SplitClientDistribution{
							Percent: "50.00",
							Value:   path,
						}))
					}
				}
			}
		})
	}
}

func TestCreateLocations_InferenceMatchesSharingBackendGroup(t *testing.T) {
	t.Parallel()

	for _, backendCount := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d backends", backendCount), func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			group := dataplane.BackendGroup{Source: types.NamespacedName{Namespace: "test", Name: "route"}}
			for backendIdx := range backendCount {
				eppName := fmt.Sprintf("epp-%d", backendIdx)
				group.Backends = append(group.Backends, dataplane.Backend{
					UpstreamName: eppName,
					Valid:        true,
					Weight:       1,
					EndpointPickerConfig: &dataplane.EndpointPickerConfig{
						NsName:    "test",
						ClusterIP: fmt.Sprintf("10.96.1.%d", backendIdx),
						EndpointPickerRef: &inference.EndpointPickerRef{
							Name: inference.ObjectName(eppName),
							Port: &inference.Port{Number: 9002},
						},
					},
				})
			}
			// One route rule with two matches: both share the same backend group.
			rule := dataplane.PathRule{
				Path:     "/inference",
				PathType: dataplane.PathTypeExact,
			}
			for _, method := range []string{"GET", "POST"} {
				rule.MatchRules = append(rule.MatchRules, dataplane.MatchRule{
					BackendGroup: group,
					Inference:    true,
					Match:        dataplane.Match{Method: helpers.GetPointer(method)},
				})
			}

			server := &dataplane.VirtualServer{Hostname: "example.com", Port: 80, PathRules: []dataplane.PathRule{rule}}
			locs, matches, _ := createLocations(
				server, "1", newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, nil, nil,
			)

			locationsByPath := make(map[string]http.Location, len(locs))
			for _, loc := range locs {
				g.Expect(locationsByPath).NotTo(HaveKey(loc.Path), "duplicate location %s", loc.Path)
				locationsByPath[loc.Path] = loc
			}
			maxLocs, _ := getMaxLocationCountAndPathMap(server.PathRules)
			g.Expect(len(locs)).To(BeNumerically("<=", maxLocs))

			prefix := fmt.Sprintf("/_ngf-internal-inference-%x-", group.Name())
			want := prefix + "backend0"
			if backendCount > 1 {
				want = prefix + "split-clients"
			}
			g.Expect(matches["1_0"]).To(HaveLen(2))
			for _, m := range matches["1_0"] {
				g.Expect(m.RedirectPath).To(Equal(want))
			}
			g.Expect(locationsByPath).To(HaveKey(want))
			for backendIdx := range backendCount {
				g.Expect(locationsByPath).To(HaveKey(prefix + fmt.Sprintf("backend%d", backendIdx)))
			}
		})
	}
}

func TestCreateInternalInferenceLocationPath(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// Punctuation must be encoded, not removed or normalized into another group's identity.
	seen := make(map[string]struct{})
	for _, groupName := range []string{"a-b", "a.b", "a_b", "a/b", "a%2fb", "a $b;\"{}?#\\\n"} {
		for _, suffix := range []string{"backend0", "backend1", "split-clients"} {
			path := createInternalInferenceLocationPath(groupName, suffix)
			g.Expect(path).To(MatchRegexp(`^/_ngf-internal-inference-[0-9a-f]+-(backend[01]|split-clients)$`))
			g.Expect(seen).NotTo(HaveKey(path))
			seen[path] = struct{}{}
			g.Expect(createInternalInferenceLocationPath(groupName, suffix)).To(Equal(path))
		}
	}
	g.Expect(createInternalInferenceLocationPath("a-b", "backend0")).To(
		Equal("/_ngf-internal-inference-612d62-backend0"),
	)
}

//nolint:gosec // Tests with mock SSL/TLS configuration data, not real credentials.
func TestCreateLocationsRootPath(t *testing.T) {
	t.Parallel()
	hrNsName := types.NamespacedName{Namespace: "test", Name: "route1"}

	fooGroup := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_foo_80",
				Valid:        true,
				Weight:       1,
			},
		},
	}

	getPathRules := func(rootPath bool, grpc bool) []dataplane.PathRule {
		rules := []dataplane.PathRule{
			{
				Path:     "/path-1",
				PathType: dataplane.PathTypeExact,
				MatchRules: []dataplane.MatchRule{
					{
						Match:        dataplane.Match{},
						BackendGroup: fooGroup,
					},
				},
			},
			{
				Path:     "/path-2",
				PathType: dataplane.PathTypeExact,
				MatchRules: []dataplane.MatchRule{
					{
						Match:        dataplane.Match{},
						BackendGroup: fooGroup,
					},
				},
			},
		}

		if rootPath {
			rules = append(rules, dataplane.PathRule{
				Path:     "/",
				PathType: dataplane.PathTypeExact,
				MatchRules: []dataplane.MatchRule{
					{
						Match:        dataplane.Match{},
						BackendGroup: fooGroup,
					},
				},
			})
		}

		if grpc {
			rules = append(rules, dataplane.PathRule{
				Path:     "/grpc",
				PathType: dataplane.PathTypeExact,
				MatchRules: []dataplane.MatchRule{
					{
						Match:        dataplane.Match{},
						BackendGroup: fooGroup,
						GRPC:         true,
					},
				},
			})
		}

		return rules
	}

	tests := []struct {
		name         string
		pathRules    []dataplane.PathRule
		expLocations []http.Location
		grpc         bool
	}{
		{
			name:      "path rules with no root path should generate a default 404 root location",
			pathRules: getPathRules(false /* rootPath */, false /* grpc */),
			expLocations: []http.Location{
				{
					Path:            "= /path-1",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "= /path-2",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path: "= /",
					Return: &http.Return{
						Code: http.StatusNotFound,
					},
				},
			},
		},
		{
			name:      "path rules with grpc & with no root path should generate a default 404 root location and GRPC true",
			pathRules: getPathRules(false /* rootPath */, true /* grpc */),
			grpc:      true,
			expLocations: []http.Location{
				{
					Path:            "= /path-1",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "= /path-2",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "= /grpc",
					ProxyPass:       "grpc://test_foo_80",
					GRPC:            true,
					ProxySetHeaders: grpcBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path: "= /",
					Return: &http.Return{
						Code: http.StatusNotFound,
					},
				},
			},
		},
		{
			name:      "path rules with a root path should not generate a default 404 root path",
			pathRules: getPathRules(true /* rootPath */, false /* grpc */),
			expLocations: []http.Location{
				{
					Path:            "= /path-1",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "= /path-2",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "= /",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
			},
		},
		{
			name:      "nil path rules should generate a default 404 root path",
			pathRules: nil,
			expLocations: []http.Location{
				{
					Path: "= /",
					Return: &http.Return{
						Code: http.StatusNotFound,
					},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			locs, httpMatchPair, grpc := createLocations(
				&dataplane.VirtualServer{
					PathRules: test.pathRules,
					Port:      80,
				},
				"1",
				newEmptyPolicyGenerator(),
				alwaysFalseKeepAliveChecker,
				nil,
				nil,
			)
			g.Expect(locs).To(Equal(test.expLocations))
			g.Expect(httpMatchPair).To(BeEmpty())
			g.Expect(grpc).To(Equal(test.grpc))
		})
	}
}

//nolint:gosec // Tests with mock SSL/TLS configuration data, not real credentials.
func TestCreateLocationsPath(t *testing.T) {
	t.Parallel()
	hrNsName := types.NamespacedName{Namespace: "test", Name: "route1"}

	fooGroup := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_foo_80",
				Valid:        true,
				Weight:       1,
			},
		},
	}

	pathRules := []dataplane.PathRule{
		{
			Path:     "/exact-path",
			PathType: dataplane.PathTypeExact,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/prefix-path-with-trailing-slash/",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/prefix-path-without-trailing-slash",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
		{
			Path:     "/regular-expression-path/(.*)$",
			PathType: dataplane.PathTypeRegularExpression,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
	}

	tests := []struct {
		name         string
		pathRules    []dataplane.PathRule
		expLocations []http.Location
		grpc         bool
	}{
		{
			name:      "path rules with pathType.Exact/pathType.Prefix/pathType.RegularExpression",
			pathRules: pathRules,
			expLocations: []http.Location{
				{
					Path:            "= /exact-path",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "/prefix-path-with-trailing-slash/",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "/prefix-path-without-trailing-slash/",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "= /prefix-path-without-trailing-slash",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path:            "~ ^/regular-expression-path/(.*)$",
					ProxyPass:       "http://test_foo_80",
					ProxySetHeaders: httpBaseHeaders,
					Type:            http.ExternalLocationType,
				},
				{
					Path: "= /",
					Return: &http.Return{
						Code: http.StatusNotFound,
					},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			locs, httpMatchPair, grpc := createLocations(
				&dataplane.VirtualServer{
					PathRules: test.pathRules,
					Port:      80,
				},
				"1",
				newEmptyPolicyGenerator(),
				alwaysFalseKeepAliveChecker,
				nil,
				nil,
			)
			g.Expect(locs).To(Equal(test.expLocations))
			g.Expect(httpMatchPair).To(BeEmpty())
			g.Expect(grpc).To(Equal(test.grpc))
		})
	}
}

func TestCreateReturnValForRedirectFilter(t *testing.T) {
	t.Parallel()
	const listenerPortCustom = 123
	const listenerPortHTTP = 80
	const listenerPortHTTPS = 443

	createBasicHTTPRequestRedirectFilter := func() *dataplane.HTTPRequestRedirectFilter {
		return &dataplane.HTTPRequestRedirectFilter{
			Scheme:     helpers.GetPointer("http"),
			Hostname:   helpers.GetPointer("foo.example.com"),
			StatusCode: helpers.GetPointer(301),
		}
	}

	modifiedHTTPRequestRedirectFilter := func(
		mod func(
			filter *dataplane.HTTPRequestRedirectFilter,
		) *dataplane.HTTPRequestRedirectFilter,
	) *dataplane.HTTPRequestRedirectFilter {
		return mod(createBasicHTTPRequestRedirectFilter())
	}

	tests := []struct {
		filter          *dataplane.HTTPRequestRedirectFilter
		expectedReturn  *http.Return
		expectedRewrite *rewriteConfig
		msg             string
		pathRule        dataplane.PathRule
		listenerPort    int32
	}{
		{
			filter:         nil,
			expectedReturn: nil,
			listenerPort:   listenerPortCustom,
			msg:            "filter is nil",
		},
		{
			filter:       &dataplane.HTTPRequestRedirectFilter{},
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: http.StatusFound,
				Body: "$scheme://$host:123$request_uri",
			},
			expectedRewrite: &rewriteConfig{},
			msg:             "all fields are empty",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Scheme = helpers.GetPointer("https")
				filter.Port = helpers.GetPointer[int32](2022)
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplaceFullPath,
					Replacement: "/full-path",
				}
				return filter
			}),
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "https://foo.example.com:2022$uri$is_args$args",
			},
			expectedRewrite: &rewriteConfig{
				MainRewrite: "^ /full-path",
			},
			msg: "all fields are set",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Scheme = helpers.GetPointer("https")
				return filter
			}),
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "https://foo.example.com$request_uri",
			},
			expectedRewrite: &rewriteConfig{},
			msg:             "listenerPort is custom, scheme is set, no port",
		},
		{
			filter: &dataplane.HTTPRequestRedirectFilter{
				Hostname:   helpers.GetPointer("foo.example.com"),
				StatusCode: helpers.GetPointer(301),
			},
			listenerPort: listenerPortHTTPS,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "$scheme://foo.example.com:443$request_uri",
			},
			expectedRewrite: &rewriteConfig{},
			msg:             "no scheme, listenerPort https, no port is set",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Scheme = helpers.GetPointer("https")
				return filter
			}),
			listenerPort: listenerPortHTTPS,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "https://foo.example.com$request_uri",
			},
			expectedRewrite: &rewriteConfig{},
			msg:             "scheme is https, listenerPort https, no port is set",
		},
		{
			filter:       createBasicHTTPRequestRedirectFilter(),
			listenerPort: listenerPortHTTP,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "http://foo.example.com$request_uri",
			},
			expectedRewrite: &rewriteConfig{},
			msg:             "scheme is http, listenerPort http, no port is set",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Scheme = helpers.GetPointer("https")
				filter.Port = helpers.GetPointer[int32](2022)
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplaceFullPath,
					Replacement: "/full-path",
				}
				return filter
			}),
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypeExact,
			},
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "https://foo.example.com:2022$uri$is_args$args",
			},
			expectedRewrite: &rewriteConfig{
				MainRewrite: "^ /full-path",
			},
			msg: "exact path with ReplaceFullPath",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Scheme = helpers.GetPointer("https")
				filter.Port = helpers.GetPointer[int32](2022)
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplaceFullPath,
					Replacement: "/full-path",
				}
				return filter
			}),
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypePrefix,
			},
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "https://foo.example.com:2022$uri$is_args$args",
			},
			expectedRewrite: &rewriteConfig{
				MainRewrite: "^ /full-path",
			},
			msg: "prefix path with ReplaceFullPath",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Scheme = helpers.GetPointer("https")
				filter.Port = helpers.GetPointer[int32](2022)
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplaceFullPath,
					Replacement: "/full-path",
				}
				return filter
			}),
			pathRule: dataplane.PathRule{
				Path:     "/original/v[0-9]+",
				PathType: dataplane.PathTypeRegularExpression,
			},
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "https://foo.example.com:2022$uri$is_args$args",
			},
			expectedRewrite: &rewriteConfig{
				MainRewrite: "^ /full-path",
			},
			msg: "regex path with ReplaceFullPath",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Port = helpers.GetPointer[int32](80)
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "",
				}
				return filter
			}),
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypeExact,
			},
			listenerPort:    listenerPortCustom,
			expectedReturn:  nil,
			expectedRewrite: nil,
			msg:             "exact path with ReplacePrefixMatch will be ignored",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Port = helpers.GetPointer[int32](80)
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "",
				}
				return filter
			}),
			pathRule: dataplane.PathRule{
				Path:     "/original/v[0-9]+",
				PathType: dataplane.PathTypeRegularExpression,
			},
			listenerPort:    listenerPortCustom,
			expectedReturn:  nil,
			expectedRewrite: nil,
			msg:             "regex path with ReplacePrefixMatch will be ignored",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Port = helpers.GetPointer[int32](80)
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "",
				}
				return filter
			}),
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypePrefix,
			},
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "http://foo.example.com$uri$is_args$args",
			},
			expectedRewrite: &rewriteConfig{
				MainRewrite: "^/original(?:/([^?]*))? /$1?$args?",
			},
			msg: "scheme is http, port http, prefix path is empty",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Port = helpers.GetPointer[int32](443)
				filter.Scheme = helpers.GetPointer("https")
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/",
				}
				return filter
			}),
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypePrefix,
			},
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "https://foo.example.com$uri$is_args$args",
			},
			expectedRewrite: &rewriteConfig{
				MainRewrite: "^/original(?:/([^?]*))? /$1?$args?",
			},
			msg: "scheme is https, port https and prefix path is /",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Port = helpers.GetPointer[int32](80)
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/prefix-path",
				}
				return filter
			}),
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypePrefix,
			},
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "http://foo.example.com$uri$is_args$args",
			},
			expectedRewrite: &rewriteConfig{
				MainRewrite: "^/original([^?]*)? /prefix-path$1?$args?",
			},
			msg: "scheme is http, port http, prefix path with no trailing slashes",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Port = helpers.GetPointer[int32](80)
				filter.StatusCode = helpers.GetPointer(302)
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/trailing/",
				}
				return filter
			}),
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypePrefix,
			},
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: 302,
				Body: "http://foo.example.com$uri$is_args$args",
			},
			expectedRewrite: &rewriteConfig{
				MainRewrite: "^/original(?:/([^?]*))? /trailing/$1?$args?",
			},
			msg: "scheme is http, port http, prefix path replacement with trailing /",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Port = helpers.GetPointer[int32](80)
				filter.StatusCode = helpers.GetPointer(301)
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/trailing",
				}
				return filter
			}),
			pathRule: dataplane.PathRule{
				Path:     "/original/",
				PathType: dataplane.PathTypePrefix,
			},
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "http://foo.example.com$uri$is_args$args",
			},
			expectedRewrite: &rewriteConfig{
				MainRewrite: "^/original/([^?]*)? /trailing/$1?$args?",
			},
			msg: "scheme is http, port http, prefix path original with trailing /",
		},
		{
			filter: modifiedHTTPRequestRedirectFilter(func(
				filter *dataplane.HTTPRequestRedirectFilter,
			) *dataplane.HTTPRequestRedirectFilter {
				filter.Port = helpers.GetPointer[int32](80)
				filter.StatusCode = helpers.GetPointer(301)
				filter.Path = &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/trailing/",
				}
				return filter
			}),
			pathRule: dataplane.PathRule{
				Path:     "/original/",
				PathType: dataplane.PathTypePrefix,
			},
			listenerPort: listenerPortCustom,
			expectedReturn: &http.Return{
				Code: 301,
				Body: "http://foo.example.com$uri$is_args$args",
			},
			expectedRewrite: &rewriteConfig{
				MainRewrite: "^/original/([^?]*)? /trailing/$1?$args?",
			},
			msg: "scheme is http, port http, prefix path both with trailing slashes",
		},
	}

	for _, test := range tests {
		t.Run(test.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result, rewriteConfig := createReturnAndRewriteConfigForRedirectFilter(test.filter, test.listenerPort, test.pathRule)
			g.Expect(helpers.Diff(test.expectedReturn, result)).To(BeEmpty())
			g.Expect(helpers.Diff(test.expectedRewrite, rewriteConfig)).To(BeEmpty())
		})
	}
}

func TestCreateRewritesValForRewriteFilter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		filter   *dataplane.HTTPURLRewriteFilter
		expected *rewriteConfig
		msg      string
		pathRule dataplane.PathRule
	}{
		{
			filter:   nil,
			expected: nil,
			msg:      "filter is nil",
		},
		{
			filter:   &dataplane.HTTPURLRewriteFilter{},
			expected: &rewriteConfig{},
			msg:      "all fields are empty",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypeExact,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplaceFullPath,
					Replacement: "/full-path",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     "^ /full-path break",
			},
			msg: "exact path with full replacement",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypePrefix,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplaceFullPath,
					Replacement: "/full-path",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     "^ /full-path break",
			},
			msg: "prefix path with full replacement",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/original/v[0-9]+",
				PathType: dataplane.PathTypeRegularExpression,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplaceFullPath,
					Replacement: "/full-path",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     "^ /full-path break",
			},
			msg: "regex path with full replacement",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypeExact,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/prefix-path",
				},
			},
			expected: nil,
			msg:      "exact path with prefix replacement should be ignored",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/original/v[0-9]+",
				PathType: dataplane.PathTypeRegularExpression,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/prefix-path",
				},
			},
			expected: nil,
			msg:      "regex path with prefix replacement should be ignored",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypePrefix,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/prefix-path",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     "^/original([^?]*)? /prefix-path$1?$args? break",
			},
			msg: "prefix path no trailing slashes",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypePrefix,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     "^/original(?:/([^?]*))? /$1?$args? break",
			},
			msg: "prefix path empty string",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypePrefix,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     "^/original(?:/([^?]*))? /$1?$args? break",
			},
			msg: "prefix path /",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/original",
				PathType: dataplane.PathTypePrefix,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/trailing/",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     "^/original(?:/([^?]*))? /trailing/$1?$args? break",
			},
			msg: "prefix path replacement with trailing /",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/original/",
				PathType: dataplane.PathTypePrefix,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/prefix-path",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     "^/original/([^?]*)? /prefix-path/$1?$args? break",
			},
			msg: "prefix path original with trailing /",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/original/",
				PathType: dataplane.PathTypePrefix,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/trailing/",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     "^/original/([^?]*)? /trailing/$1?$args? break",
			},
			msg: "prefix path both with trailing slashes",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/$coffee",
				PathType: dataplane.PathTypePrefix,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     `^/\$coffee(?:/([^?]*))? /$1?$args? break`,
			},
			msg: "prefix path with dollar sign is escaped in regex",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/api(",
				PathType: dataplane.PathTypePrefix,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     `^/api\((?:/([^?]*))? /$1?$args? break`,
			},
			msg: "prefix path with unbalanced parenthesis is escaped in regex",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     "/a.b*+()/",
				PathType: dataplane.PathTypePrefix,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/new/",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				MainRewrite:     `^/a\.b\*\+\(\)/([^?]*)? /new/$1?$args? break`,
			},
			msg: "prefix path with regex metacharacters is escaped in regex",
		},
		{
			pathRule: dataplane.PathRule{
				Path:     `/a\b`,
				PathType: dataplane.PathTypePrefix,
			},
			filter: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{
					Type:        dataplane.ReplacePrefixMatch,
					Replacement: "/",
				},
			},
			expected: &rewriteConfig{
				InternalRewrite: "^ $request_uri",
				// NGINX reads \\\\ as \\, which PCRE matches as a literal backslash.
				MainRewrite: `^/a\\\\b(?:/([^?]*))? /$1?$args? break`,
			},
			msg: "prefix path with backslash is escaped for both NGINX and the regex",
		},
	}

	for _, test := range tests {
		t.Run(test.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := createRewritesValForRewriteFilter(test.filter, test.pathRule)
			g.Expect(helpers.Diff(test.expected, result)).To(BeEmpty())
		})
	}
}

func TestCreateRouteMatch(t *testing.T) {
	t.Parallel()
	testPath := "/internal_loc"

	testMethodMatch := helpers.GetPointer("PUT")
	testHeaderMatches := []dataplane.HTTPHeaderMatch{
		{
			Name:  "header-1",
			Value: "val-1",
			Type:  dataplane.MatchTypeExact,
		},
		{
			Name:  "header-2",
			Value: "val-2",
			Type:  dataplane.MatchTypeExact,
		},
		{
			Name:  "header-3",
			Value: "val-3",
			Type:  dataplane.MatchTypeExact,
		},
	}

	testDuplicateHeaders := make([]dataplane.HTTPHeaderMatch, 0, 4)
	duplicateHeaderMatch := dataplane.HTTPHeaderMatch{
		Name:  "HEADER-2", // header names are case-insensitive
		Value: "val-2",
	}
	testDuplicateHeaders = append(testDuplicateHeaders, testHeaderMatches...)
	testDuplicateHeaders = append(testDuplicateHeaders, duplicateHeaderMatch)

	testQueryParamMatches := []dataplane.HTTPQueryParamMatch{
		{
			Name:  "arg1",
			Value: "val1",
			Type:  dataplane.MatchTypeExact,
		},
		{
			Name:  "arg2",
			Value: "val2=another-val",
			Type:  dataplane.MatchTypeExact,
		},
		{
			Name:  "arg3",
			Value: "==val3",
			Type:  dataplane.MatchTypeExact,
		},
	}

	expectedHeaders := []string{"header-1:Exact:val-1", "header-2:Exact:val-2", "header-3:Exact:val-3"}
	expectedArgs := []string{"arg1=Exact=val1", "arg2=Exact=val2=another-val", "arg3=Exact===val3"}

	tests := []struct {
		match    dataplane.Match
		msg      string
		expected routeMatch
	}{
		{
			match: dataplane.Match{},
			expected: routeMatch{
				Any:          true,
				RedirectPath: testPath,
			},
			msg: "path only match",
		},
		{
			match: dataplane.Match{
				Method: testMethodMatch, // A path match with a method should not set the Any field to true
			},
			expected: routeMatch{
				Method:       "PUT",
				RedirectPath: testPath,
			},
			msg: "method only match",
		},
		{
			match: dataplane.Match{
				Headers: testHeaderMatches,
			},
			expected: routeMatch{
				RedirectPath: testPath,
				Headers:      expectedHeaders,
			},
			msg: "headers only match",
		},
		{
			match: dataplane.Match{
				QueryParams: testQueryParamMatches,
			},
			expected: routeMatch{
				QueryParams:  expectedArgs,
				RedirectPath: testPath,
			},
			msg: "query params only match",
		},
		{
			match: dataplane.Match{
				Method:      testMethodMatch,
				QueryParams: testQueryParamMatches,
			},
			expected: routeMatch{
				Method:       "PUT",
				QueryParams:  expectedArgs,
				RedirectPath: testPath,
			},
			msg: "method and query params match",
		},
		{
			match: dataplane.Match{
				Method:  testMethodMatch,
				Headers: testHeaderMatches,
			},
			expected: routeMatch{
				Method:       "PUT",
				Headers:      expectedHeaders,
				RedirectPath: testPath,
			},
			msg: "method and headers match",
		},
		{
			match: dataplane.Match{
				QueryParams: testQueryParamMatches,
				Headers:     testHeaderMatches,
			},
			expected: routeMatch{
				QueryParams:  expectedArgs,
				Headers:      expectedHeaders,
				RedirectPath: testPath,
			},
			msg: "query params and headers match",
		},
		{
			match: dataplane.Match{
				Headers:     testHeaderMatches,
				QueryParams: testQueryParamMatches,
				Method:      testMethodMatch,
			},
			expected: routeMatch{
				Method:       "PUT",
				Headers:      expectedHeaders,
				QueryParams:  expectedArgs,
				RedirectPath: testPath,
			},
			msg: "method, headers, and query params match",
		},
		{
			match: dataplane.Match{
				Headers: testDuplicateHeaders,
			},
			expected: routeMatch{
				Headers:      expectedHeaders,
				RedirectPath: testPath,
			},
			msg: "duplicate header names",
		},
	}
	for _, tc := range tests {
		t.Run(tc.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := createRouteMatch(tc.match, testPath)
			g.Expect(helpers.Diff(result, tc.expected)).To(BeEmpty())
		})
	}
}

func TestCreateQueryParamKeyValString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		msg      string
		input    dataplane.HTTPQueryParamMatch
		expected string
	}{
		{
			msg: "Exact match",
			input: dataplane.HTTPQueryParamMatch{
				Name:  "key",
				Value: "value",
				Type:  dataplane.MatchTypeExact,
			},
			expected: "key=Exact=value",
		},
		{
			msg: "RegularExpression match",
			input: dataplane.HTTPQueryParamMatch{
				Name:  "KeY",
				Value: "vaLUe-[a-z]==",
				Type:  dataplane.MatchTypeRegularExpression,
			},
			expected: "KeY=RegularExpression=vaLUe-[a-z]==",
		},
		{
			msg: "empty match type",
			input: dataplane.HTTPQueryParamMatch{
				Name:  "keY",
				Value: "vaLUe==",
				Type:  dataplane.MatchTypeExact,
			},
			expected: "keY=Exact=vaLUe==",
		},
	}

	for _, tc := range tests {
		t.Run(tc.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			result := createQueryParamKeyValString(tc.input)
			g.Expect(result).To(Equal(tc.expected))
		})
	}
}

func TestCreateHeaderKeyValString(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	expected := "kEy:Exact:vALUe"

	result := createHeaderKeyValString(
		dataplane.HTTPHeaderMatch{
			Name:  "kEy",
			Value: "vALUe",
			Type:  dataplane.MatchTypeExact,
		},
	)

	g.Expect(result).To(Equal(expected))

	expected = "kEy:RegularExpression:vALUe-[0-9]"

	result = createHeaderKeyValString(
		dataplane.HTTPHeaderMatch{
			Name:  "kEy",
			Value: "vALUe-[0-9]",
			Type:  dataplane.MatchTypeRegularExpression,
		},
	)

	g.Expect(result).To(Equal(expected))
}

func TestIsPathOnlyMatch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		msg      string
		match    dataplane.Match
		expected bool
	}{
		{
			match:    dataplane.Match{},
			expected: true,
			msg:      "path only match",
		},
		{
			match: dataplane.Match{
				Method: helpers.GetPointer("GET"),
			},
			expected: false,
			msg:      "method defined in match",
		},
		{
			match: dataplane.Match{
				Headers: []dataplane.HTTPHeaderMatch{
					{
						Name:  "header",
						Value: "val",
					},
				},
			},
			expected: false,
			msg:      "headers defined in match",
		},
		{
			match: dataplane.Match{
				QueryParams: []dataplane.HTTPQueryParamMatch{
					{
						Name:  "arg",
						Value: "val",
					},
				},
			},
			expected: false,
			msg:      "query params defined in match",
		},
	}

	for _, tc := range tests {
		t.Run(tc.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := isPathOnlyMatch(tc.match)
			g.Expect(result).To(Equal(tc.expected))
		})
	}
}

func TestCreateProxyPass(t *testing.T) {
	t.Parallel()

	tests := []struct {
		rewrite          *dataplane.HTTPURLRewriteFilter
		expected         string
		locationType     http.LocationType
		grp              dataplane.BackendGroup
		GRPC             bool
		inferenceBackend bool
	}{
		{
			expected: "http://10.0.0.1:80",
			grp: dataplane.BackendGroup{
				Backends: []dataplane.Backend{
					{
						UpstreamName: "10.0.0.1:80",
						Valid:        true,
						Weight:       1,
					},
				},
			},
			locationType: http.ExternalLocationType,
		},
		{
			expected: "http://10.0.0.1:80$request_uri",
			grp: dataplane.BackendGroup{
				Backends: []dataplane.Backend{
					{
						UpstreamName: "10.0.0.1:80",
						Valid:        true,
						Weight:       1,
					},
				},
			},
			locationType: http.InternalLocationType,
		},
		// Inference case (internal location)
		{
			expected: "http://$inference_endpoint$request_uri",
			grp: dataplane.BackendGroup{
				Backends: []dataplane.Backend{
					{
						UpstreamName: "upstream-inference",
						Valid:        true,
						Weight:       1,
					},
				},
			},
			inferenceBackend: true,
			locationType:     http.InternalLocationType,
		},
		{
			expected: "http://$group_ns1__bg_rule0_pathRule0",
			grp: dataplane.BackendGroup{
				Source: types.NamespacedName{Namespace: "ns1", Name: "bg"},
				Backends: []dataplane.Backend{
					{
						UpstreamName: "my-variable",
						Valid:        true,
						Weight:       1,
					},
					{
						UpstreamName: "my-variable2",
						Valid:        true,
						Weight:       1,
					},
				},
			},
			locationType: http.ExternalLocationType,
		},
		{
			expected: "http://10.0.0.1:80",
			rewrite: &dataplane.HTTPURLRewriteFilter{
				Path: &dataplane.HTTPPathModifier{},
			},
			grp: dataplane.BackendGroup{
				Backends: []dataplane.Backend{
					{
						UpstreamName: "10.0.0.1:80",
						Valid:        true,
						Weight:       1,
					},
				},
			},
			locationType: http.ExternalLocationType,
		},
		{
			expected: "grpc://10.0.0.1:80",
			grp: dataplane.BackendGroup{
				Backends: []dataplane.Backend{
					{
						UpstreamName: "10.0.0.1:80",
						Valid:        true,
						Weight:       1,
					},
				},
			},
			GRPC:         true,
			locationType: http.ExternalLocationType,
		},
	}

	for _, tc := range tests {
		t.Run(tc.expected, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			result := createProxyPass(
				tc.grp,
				tc.rewrite,
				generateProtocolString(nil, tc.GRPC),
				tc.GRPC,
				tc.inferenceBackend,
				tc.locationType,
			)
			g.Expect(result).To(Equal(tc.expected))
		})
	}
}

func TestCreateMatchLocation(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	expectedNoGRPC := http.Location{
		Path: "/path",
		Type: http.InternalLocationType,
	}

	grpc := false
	result := createMatchLocation("/path", grpc)
	g.Expect(result).To(Equal(expectedNoGRPC))

	expectedWithGRPC := http.Location{
		Path:     "/path",
		Type:     http.InternalLocationType,
		Rewrites: []string{"^ $request_uri break"},
	}

	grpc = true
	result = createMatchLocation("/path", grpc)
	g.Expect(result).To(Equal(expectedWithGRPC))
}

func TestGenerateProxySetHeaders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		filters         *dataplane.HTTPFilters
		msg             string
		expectedHeaders []http.Header
		baseHeaders     []http.Header
	}{
		{
			msg: "header filter",
			filters: &dataplane.HTTPFilters{
				RequestHeaderModifiers: &dataplane.HTTPHeaderFilter{
					Add: []dataplane.HTTPHeader{
						{
							Name:  "Authorization",
							Value: "my-auth",
						},
					},
					Set: []dataplane.HTTPHeader{
						{
							Name:  "Accept-Encoding",
							Value: "gzip",
						},
					},
					Remove: []string{"my-header"},
				},
			},
			expectedHeaders: append([]http.Header{
				{
					Name:  "Authorization",
					Value: "${authorization_header_var}my-auth",
				},
				{
					Name:  "Accept-Encoding",
					Value: "gzip",
				},
				{
					Name:  "my-header",
					Value: "",
				},
			}, httpBaseHeaders...),
			baseHeaders: httpBaseHeaders,
		},
		{
			msg: "header filter overwrite base header",
			filters: &dataplane.HTTPFilters{
				RequestHeaderModifiers: &dataplane.HTTPHeaderFilter{
					Set: []dataplane.HTTPHeader{
						{
							Name:  "X-Forwarded-Proto",
							Value: "new-proto",
						},
					},
				},
			},
			expectedHeaders: []http.Header{
				{
					Name:  string(v1alpha2.HeaderXForwardedProto),
					Value: "new-proto",
				},
				{
					Name:  "Host",
					Value: "$gw_api_compliant_host",
				},
				{
					Name:  string(v1alpha2.HeaderXForwardedFor),
					Value: "$proxy_add_x_forwarded_for",
				},
				{
					Name:  string(v1alpha2.HeaderXRealIP),
					Value: "$remote_addr",
				},
				{
					Name:  string(v1alpha2.HeaderXForwardedHost),
					Value: "$host",
				},
				{
					Name:  string(v1alpha2.HeaderXForwardedPort),
					Value: "$server_port",
				},
				{
					Name:  "Upgrade",
					Value: "$http_upgrade",
				},
				{
					Name:  "Connection",
					Value: "$connection_upgrade",
				},
			},
			baseHeaders: httpBaseHeaders,
		},
		{
			msg: "with url rewrite hostname",
			filters: &dataplane.HTTPFilters{
				RequestHeaderModifiers: &dataplane.HTTPHeaderFilter{
					Add: []dataplane.HTTPHeader{
						{
							Name:  "Authorization",
							Value: "my-auth",
						},
					},
				},
				RequestURLRewrite: &dataplane.HTTPURLRewriteFilter{
					Hostname: helpers.GetPointer("rewrite-hostname"),
				},
			},
			expectedHeaders: []http.Header{
				{
					Name:  "Authorization",
					Value: "${authorization_header_var}my-auth",
				},
				{
					Name:  "Host",
					Value: "rewrite-hostname",
				},
				{
					Name:  string(v1alpha2.HeaderXForwardedFor),
					Value: "$proxy_add_x_forwarded_for",
				},
				{
					Name:  string(v1alpha2.HeaderXRealIP),
					Value: "$remote_addr",
				},
				{
					Name:  string(v1alpha2.HeaderXForwardedProto),
					Value: "$scheme",
				},
				{
					Name:  string(v1alpha2.HeaderXForwardedHost),
					Value: "$host",
				},
				{
					Name:  string(v1alpha2.HeaderXForwardedPort),
					Value: "$server_port",
				},
				{
					Name:  "Upgrade",
					Value: "$http_upgrade",
				},
				{
					Name:  "Connection",
					Value: "$connection_upgrade",
				},
			},
			baseHeaders: createBaseProxySetHeaders("", httpUpgradeHeader, httpConnectionHeader),
		},
		{
			msg: "header filter with gRPC",
			filters: &dataplane.HTTPFilters{
				RequestHeaderModifiers: &dataplane.HTTPHeaderFilter{
					Add: []dataplane.HTTPHeader{
						{
							Name:  "Authorization",
							Value: "my-auth",
						},
					},
					Set: []dataplane.HTTPHeader{
						{
							Name:  "Accept-Encoding",
							Value: "gzip",
						},
					},
					Remove: []string{"my-header"},
				},
			},
			expectedHeaders: append([]http.Header{
				{
					Name:  "Authorization",
					Value: "${authorization_header_var}my-auth",
				},
				{
					Name:  "Accept-Encoding",
					Value: "gzip",
				},
				{
					Name:  "my-header",
					Value: "",
				},
			}, grpcBaseHeaders...),
			baseHeaders: grpcBaseHeaders,
		},
	}

	for _, tc := range tests {
		t.Run(tc.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			headers := generateProxySetHeaders(tc.filters, tc.baseHeaders)
			g.Expect(headers).To(Equal(tc.expectedHeaders))
		})
	}
}

func TestCreateBaseProxySetHeaders(t *testing.T) {
	t.Parallel()

	expBaseHeaders := []http.Header{
		{
			Name:  "Host",
			Value: "$gw_api_compliant_host",
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedFor),
			Value: "$proxy_add_x_forwarded_for",
		},
		{
			Name:  string(v1alpha2.HeaderXRealIP),
			Value: "$remote_addr",
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedProto),
			Value: "$scheme",
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedHost),
			Value: "$host",
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedPort),
			Value: "$server_port",
		},
	}

	tests := []struct {
		msg               string
		additionalHeaders []http.Header
		expBaseHeaders    []http.Header
	}{
		{
			msg:               "no additional headers",
			additionalHeaders: []http.Header{},
			expBaseHeaders:    expBaseHeaders,
		},
		{
			msg: "single additional headers",
			additionalHeaders: []http.Header{
				grpcAuthorityHeader,
			},
			expBaseHeaders: append(expBaseHeaders, grpcAuthorityHeader),
		},
		{
			msg: "multiple additional headers",
			additionalHeaders: []http.Header{
				httpConnectionHeader,
				httpUpgradeHeader,
			},
			expBaseHeaders: append(expBaseHeaders, httpConnectionHeader, httpUpgradeHeader),
		},
		{
			msg: "unset connection header and upgrade header",
			additionalHeaders: []http.Header{
				keepAliveConnectionHeader,
				httpUpgradeHeader,
			},
			expBaseHeaders: append(expBaseHeaders, keepAliveConnectionHeader, httpUpgradeHeader),
		},
	}

	for _, test := range tests {
		t.Run(test.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := createBaseProxySetHeaders("", test.additionalHeaders...)
			g.Expect(result).To(Equal(test.expBaseHeaders))
		})
	}
}

func TestForceStripAcceptEncoding(t *testing.T) {
	t.Parallel()

	emptyAcceptEncoding := http.Header{Name: "Accept-Encoding", Value: ""}

	tests := []struct {
		expLast http.Header
		msg     string
		headers []http.Header
		expLen  int
	}{
		{
			msg:     "no existing Accept-Encoding appends empty strip",
			headers: []http.Header{{Name: "Host", Value: "$gw_api_compliant_host"}},
			expLast: emptyAcceptEncoding,
			expLen:  2,
		},
		{
			msg:     "nil headers appends empty strip",
			headers: nil,
			expLast: emptyAcceptEncoding,
			expLen:  1,
		},
		{
			msg: "existing Accept-Encoding is overridden with empty (deduped)",
			headers: []http.Header{
				{Name: "Host", Value: "$gw_api_compliant_host"},
				{Name: "Accept-Encoding", Value: "gzip"},
			},
			expLast: emptyAcceptEncoding,
			expLen:  2,
		},
		{
			msg: "case-insensitive existing Accept-Encoding is overridden",
			headers: []http.Header{
				{Name: "accept-encoding", Value: "br"},
				{Name: "X-Real-IP", Value: "$remote_addr"},
			},
			expLast: emptyAcceptEncoding,
			expLen:  2,
		},
	}

	for _, test := range tests {
		t.Run(test.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := forceStripAcceptEncoding(test.headers)

			g.Expect(result).To(HaveLen(test.expLen))
			// Exactly one Accept-Encoding entry, empty-valued, and it is last.
			count := 0
			for _, h := range result {
				if strings.EqualFold(h.Name, "Accept-Encoding") {
					count++
					g.Expect(h.Value).To(Equal(""))
				}
			}
			g.Expect(count).To(Equal(1))
			g.Expect(result[len(result)-1]).To(Equal(test.expLast))
		})
	}
}

func TestFilterBaseProxySetHeaders(t *testing.T) {
	t.Parallel()

	baseHeaders := []http.Header{
		{Name: "Host", Value: "$gw_api_compliant_host"},
		{Name: string(v1alpha2.HeaderXForwardedFor), Value: "$proxy_add_x_forwarded_for"},
		{Name: string(v1alpha2.HeaderXRealIP), Value: "$remote_addr"},
		{Name: string(v1alpha2.HeaderXForwardedProto), Value: "$scheme"},
		{Name: string(v1alpha2.HeaderXForwardedHost), Value: "$host"},
		{Name: string(v1alpha2.HeaderXForwardedPort), Value: "$server_port"},
		{Name: "Upgrade", Value: "$http_upgrade"},
	}

	tests := []struct {
		msg                     string
		disableBaseProxyHeaders []string
		expected                []http.Header
	}{
		{
			msg:                     "no headers disabled",
			disableBaseProxyHeaders: nil,
			expected:                baseHeaders,
		},
		{
			msg:                     "disable single supported header",
			disableBaseProxyHeaders: []string{string(v1alpha2.HeaderXForwardedFor)},
			expected: []http.Header{
				{Name: "Host", Value: "$gw_api_compliant_host"},
				{Name: string(v1alpha2.HeaderXRealIP), Value: "$remote_addr"},
				{Name: string(v1alpha2.HeaderXForwardedProto), Value: "$scheme"},
				{Name: string(v1alpha2.HeaderXForwardedHost), Value: "$host"},
				{Name: string(v1alpha2.HeaderXForwardedPort), Value: "$server_port"},
				{Name: "Upgrade", Value: "$http_upgrade"},
			},
		},
		{
			msg: "disable multiple supported headers",
			disableBaseProxyHeaders: []string{
				string(v1alpha2.HeaderXForwardedProto),
				string(v1alpha2.HeaderXForwardedPort),
			},
			expected: []http.Header{
				{Name: "Host", Value: "$gw_api_compliant_host"},
				{Name: string(v1alpha2.HeaderXForwardedFor), Value: "$proxy_add_x_forwarded_for"},
				{Name: string(v1alpha2.HeaderXRealIP), Value: "$remote_addr"},
				{Name: string(v1alpha2.HeaderXForwardedHost), Value: "$host"},
				{Name: "Upgrade", Value: "$http_upgrade"},
			},
		},
		{
			msg:                     "disable all x-* headers with wildcard",
			disableBaseProxyHeaders: []string{"*"},
			expected: []http.Header{
				{Name: "Host", Value: "$gw_api_compliant_host"},
				{Name: "Upgrade", Value: "$http_upgrade"},
			},
		},
		{
			msg:                     "wildcard plus explicit X-* header disables all X-* headers",
			disableBaseProxyHeaders: []string{"*", string(v1alpha2.HeaderXForwardedProto)},
			expected: []http.Header{
				{Name: "Host", Value: "$gw_api_compliant_host"},
				{Name: "Upgrade", Value: "$http_upgrade"},
			},
		},
		{
			msg:                     "unknown header in disable list is ignored",
			disableBaseProxyHeaders: []string{"X-Not-A-Header"},
			expected:                baseHeaders,
		},
	}

	for _, tc := range tests {
		t.Run(tc.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := filterBaseProxySetHeaders(baseHeaders, tc.disableBaseProxyHeaders)
			g.Expect(result).To(Equal(tc.expected))
		})
	}
}

// TestExecuteServers_DisableBaseProxySetHeaders verifies that DisableBaseProxySetHeaders is tested end-to-end
// through createServers → createServer/createSSLServer → createLocations → updateLocations →
// updateLocation → updateLocationProxySettings, so that the rendered NGINX config omits the
// disabled proxy_set_header entries while keeping the rest.
func TestExecuteServers_DisableBaseProxySetHeaders(t *testing.T) {
	t.Parallel()

	backend := dataplane.BackendGroup{
		Source:  types.NamespacedName{Namespace: "test", Name: "route1"},
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{UpstreamName: "test_foo_80", Valid: true, Weight: 1},
		},
	}

	pathRule := dataplane.PathRule{
		Path:     "/coffee",
		PathType: dataplane.PathTypePrefix,
		MatchRules: []dataplane.MatchRule{
			{
				Match:        dataplane.Match{},
				BackendGroup: backend,
			},
		},
	}

	tests := []struct {
		name                       string
		disableBaseProxySetHeaders []string
		expPresent                 []string
		expAbsent                  []string
	}{
		{
			name:                       "no headers disabled – all base headers rendered",
			disableBaseProxySetHeaders: nil,
			expPresent: []string{
				`proxy_set_header Host "$gw_api_compliant_host";`,
				`proxy_set_header X-Forwarded-For "$proxy_add_x_forwarded_for";`,
				`proxy_set_header X-Real-IP "$remote_addr";`,
				`proxy_set_header X-Forwarded-Proto "$scheme";`,
				`proxy_set_header X-Forwarded-Host "$host";`,
				`proxy_set_header X-Forwarded-Port "$server_port";`,
			},
			expAbsent: nil,
		},
		{
			name: "disable X-Forwarded-For – omitted from proxy_set_header",
			disableBaseProxySetHeaders: []string{
				string(v1alpha2.HeaderXForwardedFor),
			},
			expPresent: []string{
				`proxy_set_header Host "$gw_api_compliant_host";`,
				`proxy_set_header X-Real-IP "$remote_addr";`,
				`proxy_set_header X-Forwarded-Proto "$scheme";`,
				`proxy_set_header X-Forwarded-Host "$host";`,
				`proxy_set_header X-Forwarded-Port "$server_port";`,
			},
			expAbsent: []string{
				`proxy_set_header X-Forwarded-For`,
			},
		},
		{
			name: "disable X-Forwarded-For and X-Forwarded-Proto",
			disableBaseProxySetHeaders: []string{
				string(v1alpha2.HeaderXForwardedFor),
				string(v1alpha2.HeaderXForwardedProto),
			},
			expPresent: []string{
				`proxy_set_header Host "$gw_api_compliant_host";`,
				`proxy_set_header X-Real-IP "$remote_addr";`,
				`proxy_set_header X-Forwarded-Host "$host";`,
				`proxy_set_header X-Forwarded-Port "$server_port";`,
			},
			expAbsent: []string{
				`proxy_set_header X-Forwarded-For`,
				`proxy_set_header X-Forwarded-Proto`,
			},
		},
		{
			name: "wildcard disables all X-* headers",
			disableBaseProxySetHeaders: []string{
				string(v1alpha2.AllXBaseHeaders),
			},
			expPresent: []string{
				`proxy_set_header Host "$gw_api_compliant_host";`,
			},
			expAbsent: []string{
				`proxy_set_header X-Forwarded-For`,
				`proxy_set_header X-Forwarded-Proto`,
				`proxy_set_header X-Forwarded-Host`,
				`proxy_set_header X-Forwarded-Port`,
				`proxy_set_header X-Real-IP`,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			conf := dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname:  "http.example.com",
						Port:      8080,
						PathRules: []dataplane.PathRule{pathRule},
					},
				},
				SSLServers: []dataplane.VirtualServer{
					{
						Hostname: "ssl.example.com",
						Port:     8443,
						SSL: &dataplane.SSL{
							KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"},
						},
						PathRules: []dataplane.PathRule{pathRule},
					},
				},
				BaseHTTPConfig: dataplane.BaseHTTPConfig{
					DisableBaseProxySetHeaders: tc.disableBaseProxySetHeaders,
				},
			}

			gen := GeneratorImpl{}
			var upstreams []http.Upstream
			results := gen.executeServers(conf, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, upstreams)

			var serverConf string
			for _, res := range results {
				if res.dest == httpConfigFile {
					serverConf = string(res.data)
					break
				}
			}
			g.Expect(serverConf).NotTo(BeEmpty())

			for _, s := range tc.expPresent {
				g.Expect(serverConf).To(ContainSubstring(s), "expected %q to be present", s)
			}
			for _, s := range tc.expAbsent {
				g.Expect(serverConf).NotTo(ContainSubstring(s), "expected %q to be absent", s)
			}
		})
	}
}

func TestGetConnectionHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		msg                 string
		upstreams           []http.Upstream
		expConnectionHeader http.Header
		backends            []dataplane.Backend
	}{
		{
			msg: "upstreams with no explicit keepAlive use NGINX default",
			upstreams: []http.Upstream{
				{
					Name: "upstream1",
				},
				{
					Name: "upstream2",
				},
				{
					Name: "upstream3",
				},
			},
			backends: []dataplane.Backend{
				{
					UpstreamName: "upstream1",
				},
				{
					UpstreamName: "upstream2",
				},
				{
					UpstreamName: "upstream3",
				},
			},
			expConnectionHeader: keepAliveConnectionHeader,
		},
		{
			msg: "upstreams with keepAlive explicitly disabled",
			upstreams: []http.Upstream{
				{
					Name: "upstream1",
					KeepAlive: http.UpstreamKeepAlive{
						Connections: helpers.GetPointer[int32](0),
					},
				},
			},
			backends: []dataplane.Backend{
				{
					UpstreamName: "upstream1",
				},
			},
			expConnectionHeader: httpConnectionHeader,
		},
		{
			msg: "upstream with keepAlive enabled",
			upstreams: []http.Upstream{
				{
					Name: "upstream",
					KeepAlive: http.UpstreamKeepAlive{
						Connections: helpers.GetPointer[int32](1),
					},
				},
			},
			backends: []dataplane.Backend{
				{
					UpstreamName: "upstream",
				},
			},
			expConnectionHeader: keepAliveConnectionHeader,
		},
		{
			msg: "multiple upstreams with keepAlive enabled",
			upstreams: []http.Upstream{
				{
					Name: "upstream1",
					KeepAlive: http.UpstreamKeepAlive{
						Connections: helpers.GetPointer[int32](1),
					},
				},
				{
					Name: "upstream2",
					KeepAlive: http.UpstreamKeepAlive{
						Connections: helpers.GetPointer[int32](2),
						Requests:    1,
					},
				},
				{
					Name: "upstream3",
					KeepAlive: http.UpstreamKeepAlive{
						Connections: helpers.GetPointer[int32](3),
						Time:        "5s",
					},
				},
			},
			backends: []dataplane.Backend{
				{
					UpstreamName: "upstream1",
				},
				{
					UpstreamName: "upstream2",
				},
				{
					UpstreamName: "upstream3",
				},
			},
			expConnectionHeader: keepAliveConnectionHeader,
		},
		{
			msg:                 "mix of upstreams with keepAlive enabled and disabled",
			expConnectionHeader: keepAliveConnectionHeader,
			upstreams: []http.Upstream{
				{
					Name: "upstream1",
					KeepAlive: http.UpstreamKeepAlive{
						Connections: helpers.GetPointer[int32](1),
					},
				},
				{
					Name: "upstream2",
				},
			},
			backends: []dataplane.Backend{
				{
					UpstreamName: "upstream1",
				},
				{
					UpstreamName: "upstream2",
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			keepAliveCheck := newKeepAliveChecker(tc.upstreams)

			connectionHeader := getConnectionHeader(keepAliveCheck, tc.backends)
			g.Expect(connectionHeader).To(Equal(tc.expConnectionHeader))
		})
	}
}

func TestConvertBackendTLSFromGroup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		expected *http.ProxySSLVerify
		msg      string
		grp      []dataplane.Backend
	}{
		{
			msg: "tls enabled, one backend",
			grp: []dataplane.Backend{
				{
					UpstreamName: "my-upstream",
					Valid:        true,
					Weight:       1,
					VerifyTLS: &dataplane.VerifyTLS{
						CertBundleID: "default-my-cert",
						Hostname:     "my-hostname",
					},
				},
			},
			expected: &http.ProxySSLVerify{
				TrustedCertificate: "/etc/nginx/secrets/default-my-cert.crt",
				Name:               "my-hostname",
			},
		},
		{
			msg: "tls disabled",
			grp: []dataplane.Backend{
				{
					UpstreamName: "my-upstream",
					Valid:        true,
					Weight:       1,
					VerifyTLS:    nil,
				},
			},
			expected: nil,
		},
		{
			msg: "tls enabled, multiple backends",
			grp: []dataplane.Backend{
				{
					UpstreamName: "my-upstream",
					Valid:        true,
					Weight:       1,
					VerifyTLS: &dataplane.VerifyTLS{
						CertBundleID: "default-my-cert",
						Hostname:     "my-hostname",
					},
				},
				{
					UpstreamName: "my-upstream",
					Valid:        true,
					Weight:       2,
				},
			},
			expected: &http.ProxySSLVerify{
				TrustedCertificate: "/etc/nginx/secrets/default-my-cert.crt",
				Name:               "my-hostname",
			},
		},
		{
			msg: "tls enabled, system certs enabled",
			grp: []dataplane.Backend{
				{
					UpstreamName: "my-upstream",
					Valid:        true,
					Weight:       1,
					VerifyTLS: &dataplane.VerifyTLS{
						Hostname:   "my-hostname",
						RootCAPath: "/etc/ssl/certs/ca-certificates.crt",
					},
				},
			},
			expected: &http.ProxySSLVerify{
				TrustedCertificate: "/etc/ssl/certs/ca-certificates.crt",
				Name:               "my-hostname",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := createProxyTLSFromBackends(tc.grp)
			g.Expect(result).To(Equal(tc.expected))
		})
	}
}

func TestGenerateResponseHeaders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		filters         *dataplane.HTTPFilters
		msg             string
		expectedHeaders http.ResponseHeaders
	}{
		{
			msg: "no filter set",
			filters: &dataplane.HTTPFilters{
				RequestHeaderModifiers: &dataplane.HTTPHeaderFilter{},
			},
			expectedHeaders: http.ResponseHeaders{},
		},
		{
			msg: "set filters correctly",
			filters: &dataplane.HTTPFilters{
				ResponseHeaderModifiers: &dataplane.HTTPHeaderFilter{
					Add: []dataplane.HTTPHeader{
						{
							Name:  "Accept-Encoding",
							Value: "gzip",
						},
						{
							Name:  "Authorization",
							Value: "my-auth",
						},
					},
					Set: []dataplane.HTTPHeader{
						{
							Name:  "Accept-Encoding",
							Value: "my-new-overwritten-value",
						},
					},
					Remove: []string{"Transfer-Encoding"},
				},
			},
			expectedHeaders: http.ResponseHeaders{
				Add: []http.Header{
					{
						Name:  "Accept-Encoding",
						Value: "gzip",
					},
					{
						Name:  "Authorization",
						Value: "my-auth",
					},
				},
				Set: []http.Header{
					{
						Name:  "Accept-Encoding",
						Value: "my-new-overwritten-value",
					},
				},
				Remove: []string{"Transfer-Encoding"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			headers := generateResponseHeaders(tc.filters)
			g.Expect(headers).To(Equal(tc.expectedHeaders))
		})
	}
}

func TestGetIPFamily(t *testing.T) {
	t.Parallel()
	test := []struct {
		msg            string
		baseHTTPConfig dataplane.BaseHTTPConfig
		expected       shared.IPFamily
	}{
		{
			msg:            "ipv4",
			baseHTTPConfig: dataplane.BaseHTTPConfig{IPFamily: dataplane.IPv4},
			expected:       shared.IPFamily{IPv4: true, IPv6: false},
		},
		{
			msg:            "ipv6",
			baseHTTPConfig: dataplane.BaseHTTPConfig{IPFamily: dataplane.IPv6},
			expected:       shared.IPFamily{IPv4: false, IPv6: true},
		},
		{
			msg:            "dual",
			baseHTTPConfig: dataplane.BaseHTTPConfig{IPFamily: dataplane.Dual},
			expected:       shared.IPFamily{IPv4: true, IPv6: true},
		},
	}

	for _, tc := range test {
		t.Run(tc.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := getIPFamily(tc.baseHTTPConfig)
			g.Expect(result).To(Equal(tc.expected))
		})
	}
}

func TestExecuteServers_DisableSNIHostValidation(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	sslServer := dataplane.VirtualServer{
		Hostname: "example.com",
		SSL: &dataplane.SSL{
			KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"},
		},
		Port: 8443,
	}
	gen := GeneratorImpl{}

	// Case 1: DisableSNIHostValidation = false (default)
	confWithValidation := dataplane.Configuration{
		SSLServers: []dataplane.VirtualServer{sslServer},
		BaseHTTPConfig: dataplane.BaseHTTPConfig{
			DisableSNIHostValidation: false,
		},
	}
	var upstreams []http.Upstream
	results := gen.executeServers(
		confWithValidation,
		newEmptyPolicyGenerator(),
		alwaysFalseKeepAliveChecker,
		upstreams,
	)
	serverConf := string(results[0].data)
	g.Expect(serverConf).To(ContainSubstring("if ($sni_listener_id_8443 != $host_listener_id_8443)"),
		"Expected SNI host validation block to be present when DisableSNIHostValidation is false")

	// Case 2: DisableSNIHostValidation = true
	confWithoutValidation := dataplane.Configuration{
		SSLServers: []dataplane.VirtualServer{sslServer},
		BaseHTTPConfig: dataplane.BaseHTTPConfig{
			DisableSNIHostValidation: true,
		},
	}
	results = gen.executeServers(
		confWithoutValidation,
		newEmptyPolicyGenerator(),
		alwaysFalseKeepAliveChecker,
		upstreams,
	)
	serverConf = string(results[0].data)
	g.Expect(serverConf).NotTo(ContainSubstring("if ($sni_listener_id_8443 != $host_listener_id_8443)"),
		"Expected SNI host validation block to be absent when DisableSNIHostValidation is true")
}

func TestCreateBaseProxySetHeadersWithExternalName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		msg                string
		externalHostname   string
		expectedHostHeader string
		additionalHeaders  []http.Header
	}{
		{
			msg:                "ExternalName service with httpbin.org",
			externalHostname:   "httpbin.org",
			additionalHeaders:  []http.Header{httpUpgradeHeader, httpConnectionHeader},
			expectedHostHeader: "httpbin.org",
		},
		{
			msg:                "Regular service (no ExternalName)",
			externalHostname:   "",
			additionalHeaders:  []http.Header{httpUpgradeHeader, httpConnectionHeader},
			expectedHostHeader: "$gw_api_compliant_host",
		},
	}

	for _, test := range tests {
		t.Run(test.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := createBaseProxySetHeaders(test.externalHostname, test.additionalHeaders...)

			// Find the Host header and verify it has the expected value
			var hostHeaderFound bool
			for _, header := range result {
				if header.Name == "Host" {
					hostHeaderFound = true
					g.Expect(header.Value).To(Equal(test.expectedHostHeader))
					break
				}
			}
			g.Expect(hostHeaderFound).To(BeTrue(), "Host header should be present")
		})
	}
}

// TestCreatePath_PrefixShouldNotUseCaretTilde verifies that prefix paths use implicit prefix (no ^~ modifier).
// Reproduces https://github.com/nginx/nginx-gateway-fabric/issues/4734
func TestCreatePath_PrefixShouldNotUseCaretTilde(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	rule := dataplane.PathRule{
		Path:     "/",
		PathType: dataplane.PathTypePrefix,
	}

	result := createPath(rule)

	g.Expect(result).To(Equal("/"), "prefix path should not use ^~ modifier")
}

// TestCreatePath_RegexShouldBeAnchored verifies that regex paths are anchored with ^ to match from URI start.
// Reproduces https://github.com/nginx/nginx-gateway-fabric/issues/4761
func TestCreatePath_RegexShouldBeAnchored(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	rule := dataplane.PathRule{
		Path:     "/api/.*",
		PathType: dataplane.PathTypeRegularExpression,
	}

	result := createPath(rule)

	g.Expect(result).To(Equal("~ ^/api/.*"), "regex path should be anchored with ^")
}

// TestCreatePath_RegexNamedGroupsAreRemoved verifies that named capturing groups in a regex path are written
// as unnamed groups, so NGINX does not register their names as variables shared across the http context.
func TestCreatePath_RegexNamedGroupsAreRemoved(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		path     string
		expected string
	}{
		{
			name:     "group name that collides with a built-in variable",
			path:     `/(?<uri>.*)`,
			expected: `~ ^/(.*)`,
		},
		{
			name:     "group name that collides with an NGF variable, with a named back reference",
			path:     `/(?P<path>[a-z]+)/\k<path>`,
			expected: `~ ^/([a-z]+)/(?:\g1)`,
		},
		{
			name:     "path without named groups is unchanged",
			path:     `/(a)/\1`,
			expected: `~ ^/(a)/\1`,
		},
		{
			name:     "path that cannot be rewritten never matches",
			path:     `/(?<n>a)|(?<n>b)`,
			expected: `~ ^(?!)`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := createPath(dataplane.PathRule{
				Path:     test.path,
				PathType: dataplane.PathTypeRegularExpression,
			})

			g.Expect(result).To(Equal(test.expected))
		})
	}
}

// TestCreateLocations_RegexPathWithUnsafeGroupsIsSkipped verifies that a regex path that cannot be written
// without named capturing groups gets no location, so it can never reach NGINX even if validation was skipped.
func TestCreateLocations_RegexPathWithUnsafeGroupsIsSkipped(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	group := dataplane.BackendGroup{
		Source:   types.NamespacedName{Namespace: "test", Name: "route1"},
		Backends: []dataplane.Backend{{UpstreamName: "test_foo_80", Valid: true, Weight: 1}},
	}

	locs, _, _ := createLocations(
		&dataplane.VirtualServer{
			PathRules: []dataplane.PathRule{
				{
					Path:       `/(?<n>a)|(?<n>b)`,
					PathType:   dataplane.PathTypeRegularExpression,
					MatchRules: []dataplane.MatchRule{{BackendGroup: group}},
				},
				{
					Path:       `/(?<id>[0-9]+)`,
					PathType:   dataplane.PathTypeRegularExpression,
					MatchRules: []dataplane.MatchRule{{BackendGroup: group}},
				},
			},
			Port: 80,
		},
		"1",
		newEmptyPolicyGenerator(),
		alwaysFalseKeepAliveChecker,
		nil,
		nil,
	)

	paths := make([]string, 0, len(locs))
	for _, loc := range locs {
		paths = append(paths, loc.Path)
	}

	g.Expect(paths).To(ContainElement(`~ ^/([0-9]+)`))
	for _, path := range paths {
		g.Expect(path).ToNot(ContainSubstring("(?<"))
	}
}

// TestCreateLocations_RegexCatchAllShouldSuppressDefault404 verifies that a regex catch-all pattern
// that covers / at runtime should suppress the auto-generated = / { return 404; } location.
// Reproduces https://github.com/nginx/nginx-gateway-fabric/issues/4761
func TestCreateLocations_RegexCatchAllShouldSuppressDefault404(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hrNsName := types.NamespacedName{Namespace: "test", Name: "route1"}

	fooGroup := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_foo_80",
				Valid:        true,
				Weight:       1,
			},
		},
	}

	pathRules := []dataplane.PathRule{
		{
			Path:     "/.*",
			PathType: dataplane.PathTypeRegularExpression,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
	}

	locs, _, _ := createLocations(
		&dataplane.VirtualServer{
			PathRules: pathRules,
			Port:      80,
		},
		"1",
		newEmptyPolicyGenerator(),
		alwaysFalseKeepAliveChecker,
		nil,
		nil,
	)

	for _, loc := range locs {
		hasDefault404 := loc.Path == "= /" && loc.Return != nil && loc.Return.Code == http.StatusNotFound
		g.Expect(hasDefault404).To(BeFalse(), "default 404 should be suppressed when regex catch-all covers /")
	}
}

// TestCreateLocations_RegexNonRootShouldNotSuppressDefault404 verifies that a regex pattern
// that does not cover / at runtime should NOT suppress the auto-generated = / { return 404; } location.
// Reproduces https://github.com/nginx/nginx-gateway-fabric/issues/4761
// TestMatchesRootPath_RegexThatPanicsInRegexp2 verifies that a regex path on which regexp2 panics, which
// validation rejects, does not crash config generation if it ever gets this far.
func TestMatchesRootPath_RegexThatPanicsInRegexp2(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	rule := dataplane.PathRule{
		Path:     `/((?(?P=0))(?<7>))`,
		PathType: dataplane.PathTypeRegularExpression,
	}

	g.Expect(func() { g.Expect(matchesRootPath(rule)).To(BeFalse()) }).ToNot(Panic())
}

// TestMatchesRootPath_Regex checks root detection against the pattern NGINX compiles, which is the path as
// NGINX reads it from the configuration file, after "^".
func TestMatchesRootPath_Regex(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		path     string
		expected bool
	}{
		{
			name:     "catch-all",
			path:     `/.*`,
			expected: true,
		},
		{
			name:     "non-root",
			path:     `/api/.*`,
			expected: false,
		},
		{
			name:     "escaped backslash that NGINX reads as a single one",
			path:     `/\\(?.*`,
			expected: true,
		},
		{
			name:     "escaped backslash before n that NGINX reads as an optional newline",
			path:     `/\\n?`,
			expected: true,
		},
		{
			name:     "named group",
			path:     `/(?<n>a)?`,
			expected: true,
		},
		{
			name:     "named back reference",
			path:     `/(?<n>a?)\k<n>`,
			expected: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			rule := dataplane.PathRule{
				Path:     test.path,
				PathType: dataplane.PathTypeRegularExpression,
			}

			g.Expect(matchesRootPath(rule)).To(Equal(test.expected))
		})
	}
}

func TestCreateLocations_RegexNonRootShouldNotSuppressDefault404(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hrNsName := types.NamespacedName{Namespace: "test", Name: "route1"}

	fooGroup := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_foo_80",
				Valid:        true,
				Weight:       1,
			},
		},
	}

	pathRules := []dataplane.PathRule{
		{
			Path:     "/api/.*",
			PathType: dataplane.PathTypeRegularExpression,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: fooGroup,
				},
			},
		},
	}

	locs, _, _ := createLocations(
		&dataplane.VirtualServer{
			PathRules: pathRules,
			Port:      80,
		},
		"1",
		newEmptyPolicyGenerator(),
		alwaysFalseKeepAliveChecker,
		nil,
		nil,
	)

	var hasDefault404 bool
	for _, loc := range locs {
		if loc.Path == "= /" && loc.Return != nil && loc.Return.Code == http.StatusNotFound {
			hasDefault404 = true
			break
		}
	}
	g.Expect(hasDefault404).To(BeTrue(), "default 404 root location should be present when regex does not cover /")
}

func TestGenerateCORSHeaders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		corsFilter   *dataplane.HTTPCORSFilter
		expected     []http.Header
		name         string
		pathRule     dataplane.PathRule
		listenerPort int32
	}{
		{
			name:         "nil corsFilter",
			corsFilter:   nil,
			listenerPort: 80,
			pathRule: dataplane.PathRule{
				Path:     "/api",
				PathType: dataplane.PathTypePrefix,
			},
			expected: nil,
		},
		{
			name:         "empty corsFilter",
			corsFilter:   &dataplane.HTTPCORSFilter{},
			listenerPort: 80,
			pathRule: dataplane.PathRule{
				Path:     "/api",
				PathType: dataplane.PathTypePrefix,
			},
			expected: []http.Header{},
		},
		{
			name: "corsFilter with AllowOrigins",
			corsFilter: &dataplane.HTTPCORSFilter{
				AllowOrigins: []string{"https://example.com", "*.test.com"},
			},
			listenerPort: 80,
			pathRule: dataplane.PathRule{
				Path:     "/api",
				PathType: dataplane.PathTypePrefix,
			},
			expected: []http.Header{
				{
					Name:  "Access-Control-Allow-Origin",
					Value: "$cors_allowed_origin_server0_path0_match1",
				},
			},
		},
		{
			name: "corsFilter with AllowCredentials",
			corsFilter: &dataplane.HTTPCORSFilter{
				AllowCredentials: true,
				AllowOrigins:     []string{"https://example.com"},
			},
			listenerPort: 443,
			pathRule: dataplane.PathRule{
				Path:     "/test-path",
				PathType: dataplane.PathTypeExact,
			},
			expected: []http.Header{
				{
					Name:  "Access-Control-Allow-Origin",
					Value: "$cors_allowed_origin_server0_path0_match1",
				},
				{
					Name:  "Access-Control-Allow-Credentials",
					Value: "$cors_allow_credentials_server0_path0_match1",
				},
			},
		},
		{
			name: "corsFilter with all fields",
			corsFilter: &dataplane.HTTPCORSFilter{
				AllowOrigins:     []string{"https://example.com"},
				AllowMethods:     []string{"GET", "POST", "PUT"},
				AllowHeaders:     []string{"Content-Type", "Authorization"},
				ExposeHeaders:    []string{"X-Custom-Header"},
				AllowCredentials: true,
				MaxAge:           86400,
			},
			listenerPort: 8080,
			pathRule: dataplane.PathRule{
				Path:     "/complex/path-with-hyphens",
				PathType: dataplane.PathTypePrefix,
			},
			expected: []http.Header{
				{
					Name:  "Access-Control-Allow-Origin",
					Value: "$cors_allowed_origin_server0_path0_match1",
				},
				{
					Name:  "Access-Control-Allow-Methods",
					Value: "GET, POST, PUT",
				},
				{
					Name:  "Access-Control-Allow-Headers",
					Value: "Content-Type, Authorization",
				},
				{
					Name:  "Access-Control-Expose-Headers",
					Value: "X-Custom-Header",
				},
				{
					Name:  "Access-Control-Allow-Credentials",
					Value: "$cors_allow_credentials_server0_path0_match1",
				},
				{
					Name:  "Access-Control-Max-Age",
					Value: "86400",
				},
			},
		},
		{
			name: "corsFilter with root path",
			corsFilter: &dataplane.HTTPCORSFilter{
				AllowOrigins: []string{"*"},
			},
			listenerPort: 80,
			pathRule: dataplane.PathRule{
				Path:     "/",
				PathType: dataplane.PathTypePrefix,
			},
			expected: []http.Header{
				{
					Name:  "Access-Control-Allow-Origin",
					Value: "$cors_allowed_origin_server0_path0_match1",
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := generateCORSHeaders(test.corsFilter, "0", 0, 1)

			if test.expected == nil {
				g.Expect(result).To(BeNil())
			} else {
				g.Expect(result).To(Equal(test.expected))
			}
		})
	}
}

func TestExtractUniqueJWKSLocations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		locations []http.Location
		expected  []http.Location
	}{
		{
			name:      "no locations with JWT",
			locations: []http.Location{{Path: "/path1"}, {Path: "/path2"}},
			expected:  nil,
		},
		{
			name: "single location with remote JWT",
			locations: []http.Location{
				{
					Path: "/path1",
					AuthJWT: &http.AuthJWT{
						Remote: &http.AuthJWTRemote{
							URI:  "https://example.com/jwks",
							Path: "/_ngf-internal-default_jwt-filter_jwks_uri",
						},
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-default_jwt-filter_jwks_uri", // #nosec G101
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "https://example.com/jwks",
				},
			},
		},
		{
			name: "multiple locations with same JWT filter (should deduplicate)",
			locations: []http.Location{
				{
					Path: "/path1",
					AuthJWT: &http.AuthJWT{
						Remote: &http.AuthJWTRemote{
							URI:  "https://example.com/jwks",
							Path: "/_ngf-internal-default_jwt-filter_jwks_uri",
						},
					},
				},
				{
					Path: "/path2",
					AuthJWT: &http.AuthJWT{
						Remote: &http.AuthJWTRemote{
							URI:  "https://example.com/jwks",
							Path: "/_ngf-internal-default_jwt-filter_jwks_uri",
						},
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-default_jwt-filter_jwks_uri", // #nosec G101
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "https://example.com/jwks",
				},
			},
		},
		{
			name: "multiple locations with different JWT filters",
			locations: []http.Location{
				{
					Path: "/path1",
					AuthJWT: &http.AuthJWT{
						Remote: &http.AuthJWTRemote{
							URI:  "https://example1.com/jwks",
							Path: "/_ngf-internal-default_jwt-filter-1_jwks_uri",
						},
					},
				},
				{
					Path: "/path2",
					AuthJWT: &http.AuthJWT{
						Remote: &http.AuthJWTRemote{
							URI:  "https://example2.com/jwks",
							Path: "/_ngf-internal-default_jwt-filter-2_jwks_uri",
						},
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-default_jwt-filter-1_jwks_uri", // #nosec G101
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "https://example1.com/jwks",
				},
				{
					Path:      "/_ngf-internal-default_jwt-filter-2_jwks_uri", // #nosec G101
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "https://example2.com/jwks",
				},
			},
		},
		{
			name: "mixed locations with and without JWT",
			locations: []http.Location{
				{Path: "/path1"},
				{
					Path: "/path2",
					AuthJWT: &http.AuthJWT{
						Remote: &http.AuthJWTRemote{
							URI:  "https://example.com/jwks",
							Path: "/_ngf-internal-default_jwt-filter_jwks_uri",
						},
					},
				},
				{Path: "/path3"},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-default_jwt-filter_jwks_uri", // #nosec G101
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "https://example.com/jwks",
				},
			},
		},
		{
			name: "JWT with file-based key (should be ignored)",
			locations: []http.Location{
				{
					Path: "/path1",
					AuthJWT: &http.AuthJWT{
						File: "/etc/nginx/secrets/jwt-keys",
					},
				},
			},
			expected: nil,
		},
		{
			name: "JWT with Trusted Certificate configuration",
			locations: []http.Location{
				{
					Path: "/path1",
					AuthJWT: &http.AuthJWT{
						Remote: &http.AuthJWTRemote{
							URI:                "https://example.com/jwks",
							Path:               "/_ngf-internal-default_jwt-filter_jwks_uri",
							TrustedCertificate: "/etc/nginx/certs/ca.crt",
						},
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-default_jwt-filter_jwks_uri", // #nosec G101
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "https://example.com/jwks",
					ProxySSLVerify: &http.ProxySSLVerify{
						TrustedCertificate: "/etc/nginx/certs/ca.crt",
					},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			result := extractUniqueJWKSLocations(test.locations)
			g.Expect(result).To(Equal(test.expected))
		})
	}
}

func TestUpdateLocationCORSFilter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		corsFilter   *dataplane.HTTPCORSFilter
		name         string
		pathRule     dataplane.PathRule
		location     http.Location
		expected     http.Location
		listenerPort int32
	}{
		{
			name: "nil corsFilter",
			location: http.Location{
				Path: "/api",
				Type: http.ExternalLocationType,
			},
			corsFilter:   nil,
			listenerPort: 80,
			pathRule: dataplane.PathRule{
				Path:     "/api",
				PathType: dataplane.PathTypePrefix,
			},
			expected: http.Location{
				Path: "/api",
				Type: http.ExternalLocationType,
			},
		},
		{
			name: "empty corsFilter",
			location: http.Location{
				Path: "/api",
				Type: http.ExternalLocationType,
			},
			corsFilter:   &dataplane.HTTPCORSFilter{},
			listenerPort: 80,
			pathRule: dataplane.PathRule{
				Path:     "/api",
				PathType: dataplane.PathTypePrefix,
			},
			expected: http.Location{
				Path:        "/api",
				Type:        http.ExternalLocationType,
				CORSHeaders: nil,
			},
		},
		{
			name: "corsFilter with AllowOrigins and credentials",
			location: http.Location{
				Path: "/test",
				Type: http.ExternalLocationType,
			},
			corsFilter: &dataplane.HTTPCORSFilter{
				AllowOrigins:     []string{"https://example.com"},
				AllowCredentials: true,
				MaxAge:           3600,
			},
			listenerPort: 443,
			pathRule: dataplane.PathRule{
				Path:     "/test",
				PathType: dataplane.PathTypeExact,
			},
			expected: http.Location{
				Path: "/test",
				Type: http.ExternalLocationType,
				CORSHeaders: []http.Header{
					{
						Name:  "Access-Control-Allow-Origin",
						Value: "$cors_allowed_origin_server0_path0_match1",
					},
					{
						Name:  "Access-Control-Allow-Credentials",
						Value: "$cors_allow_credentials_server0_path0_match1",
					},
					{
						Name:  "Access-Control-Max-Age",
						Value: "3600",
					},
				},
			},
		},
		{
			name: "corsFilter with all headers",
			location: http.Location{
				Path: "/complex-path",
				Type: http.ExternalLocationType,
			},
			corsFilter: &dataplane.HTTPCORSFilter{
				AllowOrigins:     []string{"https://example.com", "*.test.com"},
				AllowMethods:     []string{"GET", "POST", "DELETE"},
				AllowHeaders:     []string{"Content-Type", "X-Custom"},
				ExposeHeaders:    []string{"X-Total-Count"},
				AllowCredentials: true,
				MaxAge:           7200,
			},
			listenerPort: 8443,
			pathRule: dataplane.PathRule{
				Path:     "/complex-path",
				PathType: dataplane.PathTypePrefix,
			},
			expected: http.Location{
				Path: "/complex-path",
				Type: http.ExternalLocationType,
				CORSHeaders: []http.Header{
					{
						Name:  "Access-Control-Allow-Origin",
						Value: "$cors_allowed_origin_server0_path0_match1",
					},
					{
						Name:  "Access-Control-Allow-Methods",
						Value: "GET, POST, DELETE",
					},
					{
						Name:  "Access-Control-Allow-Headers",
						Value: "Content-Type, X-Custom",
					},
					{
						Name:  "Access-Control-Expose-Headers",
						Value: "X-Total-Count",
					},
					{
						Name:  "Access-Control-Allow-Credentials",
						Value: "$cors_allow_credentials_server0_path0_match1",
					},
					{
						Name:  "Access-Control-Max-Age",
						Value: "7200",
					},
				},
			},
		},
		{
			name: "corsFilter preserves existing location properties",
			location: http.Location{ //nolint:gosec //not sure why gosec cares
				Path:        "/api/v1",
				Type:        http.InternalLocationType,
				ProxyPass:   "http://backend",
				Rewrites:    []string{"rewrite1"},
				MirrorPaths: []string{"/mirror"},
			},
			corsFilter: &dataplane.HTTPCORSFilter{
				AllowOrigins: []string{"*"},
			},
			listenerPort: 80,
			pathRule: dataplane.PathRule{
				Path:     "/api/v1",
				PathType: dataplane.PathTypePrefix,
			},
			expected: http.Location{ //nolint:gosec //not sure why gosec cares
				Path:        "/api/v1",
				Type:        http.InternalLocationType,
				ProxyPass:   "http://backend",
				Rewrites:    []string{"rewrite1"},
				MirrorPaths: []string{"/mirror"},
				CORSHeaders: []http.Header{
					{
						Name:  "Access-Control-Allow-Origin",
						Value: "$cors_allowed_origin_server0_path0_match1",
					},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := updateLocationCORSFilter(test.location, test.corsFilter, "0", 0, 1)

			g.Expect(result).To(Equal(test.expected))
		})
	}
}

func TestUpdateLocationAuthenticationFilter(t *testing.T) {
	t.Parallel()

	baseLocation := http.Location{
		Path: "/",
		Type: http.ExternalLocationType,
	}

	tests := []struct {
		filter   *dataplane.AuthenticationFilter
		name     string
		expected http.Location
	}{
		{
			name:     "nil authentication filter",
			filter:   nil,
			expected: baseLocation,
		},
		{
			name:     "empty authentication filter",
			filter:   &dataplane.AuthenticationFilter{},
			expected: baseLocation,
		},
		{
			name: "authentication filter with Basic auth",
			filter: &dataplane.AuthenticationFilter{
				Basic: &dataplane.AuthBasic{
					SecretName:      "auth-secret",
					SecretNamespace: "test-ns",
					Realm:           "Restricted",
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthBasic: &http.AuthBasic{
					Realm: "Restricted",
					File:  "/etc/nginx/secrets/basic_auth_test-ns_auth-secret",
				},
			},
		},
		{
			name: "authentication filter with OIDC",
			filter: &dataplane.AuthenticationFilter{
				OIDC: &dataplane.AuthOIDC{Provider: &dataplane.OIDCProvider{
					Name: "oidc_test_my-filter",
				}},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthOIDC: &http.AuthOIDC{
					ProviderName: "oidc_test_my-filter",
				},
			},
		},
		{
			name: "authentication filter with JWT local file",
			filter: &dataplane.AuthenticationFilter{
				JWT: &dataplane.AuthJWT{
					SecretName:      "jwt-secret",
					SecretNamespace: "test-ns",
					Realm:           "JWT Realm",
					KeyCache:        helpers.GetPointer(ngfAPIv1alpha1.Duration("10s")),
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthJWT: &http.AuthJWT{
					Realm:    "JWT Realm",
					KeyCache: helpers.GetPointer(ngfAPIv1alpha1.Duration("10s")),
					File:     "/etc/nginx/secrets/jwt_auth_test-ns_jwt-secret",
				},
			},
		},
		{
			name: "authentication filter with JWT remote JWKS",
			filter: &dataplane.AuthenticationFilter{
				JWT: &dataplane.AuthJWT{
					Realm: "Remote Realm",
					Remote: &dataplane.AuthJWTRemote{
						URI:              "https://idp.example.com/jwks",
						Path:             "/_jwks_test_my-filter",
						CACertBundlePath: "ca_bundle_test_my-ca",
					},
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthJWT: &http.AuthJWT{
					Realm: "Remote Realm",
					Remote: &http.AuthJWTRemote{
						URI:                "https://idp.example.com/jwks",
						Path:               "/_jwks_test_my-filter",
						TrustedCertificate: "/etc/nginx/secrets/ca_bundle_test_my-ca.crt",
					},
				},
			},
		},
		{
			name: "authentication filter with JWT remote JWKS without CA cert uses Alpine default",
			filter: &dataplane.AuthenticationFilter{
				JWT: &dataplane.AuthJWT{
					Realm: "Remote Realm",
					Remote: &dataplane.AuthJWTRemote{
						URI:  "https://idp.example.com/jwks",
						Path: "/_jwks_test_my-filter",
					},
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthJWT: &http.AuthJWT{
					Realm: "Remote Realm",
					Remote: &http.AuthJWTRemote{
						URI:                "https://idp.example.com/jwks",
						Path:               "/_jwks_test_my-filter",
						TrustedCertificate: dataplane.AlpineSSLRootCAPath,
					},
				},
			},
		},
		{
			name: "authentication filter with JWT and AuthRequireVariable",
			filter: &dataplane.AuthenticationFilter{
				JWT: &dataplane.AuthJWT{
					SecretName:          "jwt-secret",
					SecretNamespace:     "test-ns",
					Realm:               "AuthZ Realm",
					AuthRequireVariable: "$test_authz_all",
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthJWT: &http.AuthJWT{
					Realm: "AuthZ Realm",
					File:  "/etc/nginx/secrets/jwt_auth_test-ns_jwt-secret",
					AuthZConfig: &http.AuthZConfig{
						AuthRequire: "$test_authz_all",
					},
				},
			},
		},
		{
			name: "authentication filter with JWT and AuthZProxySetHeaders",
			filter: &dataplane.AuthenticationFilter{
				JWT: &dataplane.AuthJWT{
					SecretName:      "jwt-secret",
					SecretNamespace: "test-ns",
					Realm:           "AuthZ Realm",
					AuthZProxySetHeaders: []dataplane.HTTPHeader{
						{Name: "X-User-Role", Value: "$jwt_claim_role"},
						{Name: "X-User-Sub", Value: "$jwt_claim_sub"},
					},
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthJWT: &http.AuthJWT{
					Realm: "AuthZ Realm",
					File:  "/etc/nginx/secrets/jwt_auth_test-ns_jwt-secret",
					AuthZConfig: &http.AuthZConfig{
						ProxySetHeaders: []http.Header{
							{Name: "X-User-Role", Value: "$jwt_claim_role"},
							{Name: "X-User-Sub", Value: "$jwt_claim_sub"},
						},
					},
				},
			},
		},
		{
			name: "authentication filter with JWT AuthRequireVariable and AuthZProxySetHeaders combined",
			filter: &dataplane.AuthenticationFilter{
				JWT: &dataplane.AuthJWT{
					SecretName:          "jwt-secret",
					SecretNamespace:     "test-ns",
					Realm:               "Full AuthZ",
					KeyCache:            helpers.GetPointer(ngfAPIv1alpha1.Duration("5m")),
					Leeway:              helpers.GetPointer(ngfAPIv1alpha1.Duration("30s")),
					AuthRequireVariable: "$test_authz_any",
					AuthZProxySetHeaders: []dataplane.HTTPHeader{
						{Name: "X-Audience", Value: "$jwt_claim_aud"},
					},
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthJWT: &http.AuthJWT{
					Realm:    "Full AuthZ",
					File:     "/etc/nginx/secrets/jwt_auth_test-ns_jwt-secret",
					KeyCache: helpers.GetPointer(ngfAPIv1alpha1.Duration("5m")),
					Leeway:   helpers.GetPointer(ngfAPIv1alpha1.Duration("30s")),
					AuthZConfig: &http.AuthZConfig{
						AuthRequire: "$test_authz_any",
						ProxySetHeaders: []http.Header{
							{Name: "X-Audience", Value: "$jwt_claim_aud"},
						},
					},
				},
			},
		},
		{
			name: "authentication filter with JWT empty AuthRequireVariable is not set",
			filter: &dataplane.AuthenticationFilter{
				JWT: &dataplane.AuthJWT{
					SecretName:          "jwt-secret",
					SecretNamespace:     "test-ns",
					Realm:               "No Require",
					AuthRequireVariable: "",
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthJWT: &http.AuthJWT{
					Realm: "No Require",
					File:  "/etc/nginx/secrets/jwt_auth_test-ns_jwt-secret",
				},
			},
		},
		{
			name: "authentication filter with JWT empty AuthZProxySetHeaders is not set",
			filter: &dataplane.AuthenticationFilter{
				JWT: &dataplane.AuthJWT{
					SecretName:           "jwt-secret",
					SecretNamespace:      "test-ns",
					Realm:                "No Headers",
					AuthZProxySetHeaders: []dataplane.HTTPHeader{},
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthJWT: &http.AuthJWT{
					Realm: "No Headers",
					File:  "/etc/nginx/secrets/jwt_auth_test-ns_jwt-secret",
				},
			},
		},
		{
			name: "authentication filter with OIDC and AuthRequireVariable",
			filter: &dataplane.AuthenticationFilter{
				OIDC: &dataplane.AuthOIDC{
					Provider:            &dataplane.OIDCProvider{Name: "oidc_test_my-filter"},
					AuthRequireVariable: "$oidc_authz_all",
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthOIDC: &http.AuthOIDC{
					ProviderName: "oidc_test_my-filter",
					AuthZConfig: &http.AuthZConfig{
						AuthRequire: "$oidc_authz_all",
					},
				},
			},
		},
		{
			name: "authentication filter with OIDC and AuthZProxySetHeaders",
			filter: &dataplane.AuthenticationFilter{
				OIDC: &dataplane.AuthOIDC{
					Provider: &dataplane.OIDCProvider{Name: "oidc_test_my-filter"},
					AuthZProxySetHeaders: []dataplane.HTTPHeader{
						{Name: "X-OIDC-Email", Value: "$oidc_claim_email"},
						{Name: "X-OIDC-Sub", Value: "$oidc_claim_sub"},
					},
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthOIDC: &http.AuthOIDC{
					ProviderName: "oidc_test_my-filter",
					AuthZConfig: &http.AuthZConfig{
						ProxySetHeaders: []http.Header{
							{Name: "X-OIDC-Email", Value: "$oidc_claim_email"},
							{Name: "X-OIDC-Sub", Value: "$oidc_claim_sub"},
						},
					},
				},
			},
		},
		{
			name: "authentication filter with OIDC AuthRequireVariable and AuthZProxySetHeaders combined",
			filter: &dataplane.AuthenticationFilter{
				OIDC: &dataplane.AuthOIDC{
					Provider:            &dataplane.OIDCProvider{Name: "oidc_test_my-filter"},
					AuthRequireVariable: "$oidc_authz_any",
					AuthZProxySetHeaders: []dataplane.HTTPHeader{
						{Name: "X-OIDC-Role", Value: "$oidc_claim_role"},
					},
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthOIDC: &http.AuthOIDC{
					ProviderName: "oidc_test_my-filter",
					AuthZConfig: &http.AuthZConfig{
						AuthRequire: "$oidc_authz_any",
						ProxySetHeaders: []http.Header{
							{Name: "X-OIDC-Role", Value: "$oidc_claim_role"},
						},
					},
				},
			},
		},
		{
			name: "authentication filter with OIDC empty AuthRequireVariable and no AuthZProxySetHeaders",
			filter: &dataplane.AuthenticationFilter{
				OIDC: &dataplane.AuthOIDC{
					Provider:            &dataplane.OIDCProvider{Name: "oidc_test_my-filter"},
					AuthRequireVariable: "",
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthOIDC: &http.AuthOIDC{
					ProviderName: "oidc_test_my-filter",
				},
			},
		},
		{
			name: "authentication filter with OIDC empty AuthZProxySetHeaders is not set",
			filter: &dataplane.AuthenticationFilter{
				OIDC: &dataplane.AuthOIDC{
					Provider:             &dataplane.OIDCProvider{Name: "oidc_test_my-filter"},
					AuthZProxySetHeaders: []dataplane.HTTPHeader{},
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthOIDC: &http.AuthOIDC{
					ProviderName: "oidc_test_my-filter",
				},
			},
		},
		{
			name: "authentication filter with APIKey header source",
			filter: &dataplane.AuthenticationFilter{
				APIKey: &dataplane.AuthAPIKey{
					SecretName:      "apikey-secret",
					SecretNamespace: "test-ns",
					Sources: []dataplane.AuthAPIKeySource{
						{Type: "Header", Name: "X-API-Key"},
					},
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthAPIKey: &http.AuthAPIKey{
					ResultVar: "apikey_auth_test_hns_apikey_hsecret_3f1ca83f_result",
				},
			},
		},
		{
			name: "authentication filter with APIKey multiple sources",
			filter: &dataplane.AuthenticationFilter{
				APIKey: &dataplane.AuthAPIKey{
					SecretName:      "apikey-secret",
					SecretNamespace: "test-ns",
					Sources: []dataplane.AuthAPIKeySource{
						{Type: "Header", Name: "X-API-Key"},
						{Type: "Query", Name: "api_key"},
					},
				},
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				AuthAPIKey: &http.AuthAPIKey{
					ResultVar: "apikey_auth_test_hns_apikey_hsecret_07bcf62b_result",
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := updateLocationAuthenticationFilter(baseLocation, test.filter)
			g.Expect(result).To(Equal(test.expected))
		})
	}
}

func TestAPIKeySourceToNginxVar(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		source   dataplane.AuthAPIKeySource
		expected string
	}{
		{
			name:     "header source",
			source:   dataplane.AuthAPIKeySource{Type: "Header", Name: "X-API-Key"},
			expected: "$http_x_api_key",
		},
		{
			name:     "query source",
			source:   dataplane.AuthAPIKeySource{Type: "Query", Name: "api_key"},
			expected: "$arg_api_key",
		},
		{
			name:     "unknown source type returns empty",
			source:   dataplane.AuthAPIKeySource{Type: "Cookie", Name: "token"},
			expected: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := apiKeySourceToNginxVar(test.source)
			g.Expect(result).To(Equal(test.expected))
		})
	}
}

func TestExecuteServers_OIDCAuth(t *testing.T) {
	t.Parallel()

	backend := dataplane.BackendGroup{
		Source:  types.NamespacedName{Namespace: "test", Name: "route1"},
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{UpstreamName: "test_foo_80", Valid: true, Weight: 1},
		},
	}

	tests := []struct {
		name       string
		expPresent []string
		expAbsent  []string
		conf       dataplane.Configuration
	}{
		{
			name: "OIDC auth present in location when authentication filter with OIDC is set",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												OIDC: &dataplane.AuthOIDC{Provider: &dataplane.OIDCProvider{
													Name: "oidc_test_my-filter",
												}},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{"auth_oidc oidc_test_my-filter;"},
			expAbsent:  []string{"auth_basic", "auth_jwt"},
		},
		{
			name: "nil AuthenticationFilter results in no auth_oidc in location",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
									},
								},
							},
						},
					},
				},
			},
			expAbsent: []string{"auth_oidc", "auth_basic", "auth_jwt"},
		},
		{
			name: "Empty authentication filter results in no auth_oidc in location",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{},
										},
									},
								},
							},
						},
					},
				},
			},
			expAbsent: []string{"auth_oidc", "auth_jwt", "auth_basic"},
		},
		{
			name: "OIDC filter with redirect URI generates a callback location with auth_oidc",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/hello",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												OIDC: &dataplane.AuthOIDC{Provider: &dataplane.OIDCProvider{
													Name:        "oidc_test_my-filter",
													RedirectURI: "/oidc_callback_test_my-filter",
												}},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"location = /oidc_callback_test_my-filter {",
				"auth_oidc oidc_test_my-filter;",
			},
			expAbsent: []string{
				"auth_basic",
				"auth_jwt",
			},
		},
		{
			name: "OIDC auth with authorization - single rule with one claim",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/protected",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												OIDC: &dataplane.AuthOIDC{
													Provider: &dataplane.OIDCProvider{
														Name: "oidc_test_my-filter",
													},
													AuthRequireVariable: "$oidc_authz_all",
													AuthZProxySetHeaders: []dataplane.HTTPHeader{
														{Name: "X-User-Role", Value: "$jwt_claim_role"},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				`auth_oidc oidc_test_my-filter;`,
				`auth_jwt "" token=$oidc_id_token;`,
				`auth_jwt_require $oidc_authz_all;`,
				`proxy_set_header X-User-Role $jwt_claim_role;`,
			},
			expAbsent: []string{
				"auth_basic",
			},
		},
		{
			name: "OIDC auth with authorization - single rule with no proxy set headers",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/protected",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												OIDC: &dataplane.AuthOIDC{
													Provider: &dataplane.OIDCProvider{
														Name: "oidc_test_my-filter",
													},
													AuthRequireVariable: "$oidc_authz_all",
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				`auth_oidc oidc_test_my-filter;`,
				`auth_jwt "" token=$oidc_id_token;`,
				`auth_jwt_require $oidc_authz_all;`,
			},
			expAbsent: []string{
				`proxy_set_header X-User-Role`,
				"auth_basic",
			},
		},
		{
			name: "two path rules with different OIDC providers each generate their own callback location in the server block",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "cafe.example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/hello",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												OIDC: &dataplane.AuthOIDC{Provider: &dataplane.OIDCProvider{
													Name:        "oidc_test_filter-one",
													RedirectURI: "/oidc_callback_test_filter-one",
												}},
											},
										},
									},
								},
							},
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												OIDC: &dataplane.AuthOIDC{Provider: &dataplane.OIDCProvider{
													Name:        "oidc_test_filter-two",
													RedirectURI: "/oidc_callback_test_filter-two",
												}},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"location = /oidc_callback_test_filter-one {",
				"auth_oidc oidc_test_filter-one;",
				"location = /oidc_callback_test_filter-two {",
				"auth_oidc oidc_test_filter-two;",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gen := GeneratorImpl{}
			var upstreams []http.Upstream
			results := gen.executeServers(test.conf, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, upstreams)

			var httpData string
			for _, res := range results {
				if res.dest == httpConfigFile {
					httpData = string(res.data)
					break
				}
			}

			for _, sub := range test.expPresent {
				g.Expect(httpData).To(ContainSubstring(sub))
			}
			for _, absent := range test.expAbsent {
				g.Expect(httpData).NotTo(ContainSubstring(absent))
			}
		})
	}
}

func TestExecuteServers_JWTAuth(t *testing.T) {
	t.Parallel()

	backend := dataplane.BackendGroup{
		Source:  types.NamespacedName{Namespace: "test", Name: "route1"},
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{UpstreamName: "test_foo_80", Valid: true, Weight: 1},
		},
	}

	tests := []struct {
		name       string
		expPresent []string
		expAbsent  []string
		conf       dataplane.Configuration
	}{
		{
			name: "JWT auth with local key file present in location",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												JWT: &dataplane.AuthJWT{
													SecretName:      "jwt-secret",
													SecretNamespace: "test-ns",
													Realm:           "JWT Restricted",
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				`auth_jwt "JWT Restricted";`,
				"auth_jwt_key_file /etc/nginx/secrets/jwt_auth_test-ns_jwt-secret;",
			},
			expAbsent: []string{"auth_basic", "auth_oidc", "auth_jwt_key_request", "auth_jwt_key_cache", "auth_jwt_leeway"},
		},
		{
			name: "JWT auth with key cache and leeway",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												JWT: &dataplane.AuthJWT{
													SecretName:      "jwt-secret",
													SecretNamespace: "test-ns",
													Realm:           "JWT Restricted",
													KeyCache:        helpers.GetPointer(ngfAPIv1alpha1.Duration("10s")),
													Leeway:          helpers.GetPointer(ngfAPIv1alpha1.Duration("30s")),
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				`auth_jwt "JWT Restricted";`,
				"auth_jwt_key_file /etc/nginx/secrets/jwt_auth_test-ns_jwt-secret;",
				"auth_jwt_key_cache 10s;",
				"auth_jwt_leeway 30s;",
			},
			expAbsent: []string{"auth_basic", "auth_oidc", "auth_jwt_key_request"},
		},
		{
			name: "JWT auth with remote JWKS URI",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												JWT: &dataplane.AuthJWT{
													Realm: "Remote JWT",
													Remote: &dataplane.AuthJWTRemote{
														URI:  "https://idp.example.com/jwks",
														Path: "/_jwks_test_my-filter",
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				`auth_jwt "Remote JWT";`,
				"auth_jwt_key_request /_jwks_test_my-filter;",
				"location /_jwks_test_my-filter {",
				"proxy_cache off;",
			},
			expAbsent: []string{"auth_basic", "auth_oidc", "auth_jwt_key_file"},
		},
		{
			name: "JWT auth with authorization require and proxy set headers",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/protected",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												JWT: &dataplane.AuthJWT{
													SecretName:          "jwt-secret",
													SecretNamespace:     "test-ns",
													Realm:               "AuthZ Realm",
													AuthRequireVariable: "$test_authz_all",
													AuthZProxySetHeaders: []dataplane.HTTPHeader{
														{Name: "X-User-Role", Value: "$jwt_claim_role"},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				`auth_jwt "AuthZ Realm";`,
				"auth_jwt_key_file /etc/nginx/secrets/jwt_auth_test-ns_jwt-secret;",
				"auth_jwt_require $test_authz_all;",
				"proxy_set_header X-User-Role $jwt_claim_role;",
			},
			expAbsent: []string{"auth_basic", "auth_oidc", "auth_jwt_key_request", "auth_jwt_key_cache", "auth_jwt_leeway"},
		},
		{
			name: "nil AuthenticationFilter results in no auth_jwt in location",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
									},
								},
							},
						},
					},
				},
			},
			expAbsent: []string{"auth_jwt", "auth_basic", "auth_oidc"},
		},
		{
			name: "empty authentication filter results in no auth_jwt in location",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{},
										},
									},
								},
							},
						},
					},
				},
			},
			expAbsent: []string{"auth_jwt", "auth_basic", "auth_oidc"},
		},
		{
			name: "JWT auth on SSL server with key cache",
			conf: dataplane.Configuration{
				SSLServers: []dataplane.VirtualServer{
					{
						Hostname: "secure.example.com",
						Port:     8443,
						SSL: &dataplane.SSL{
							KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"},
						},
						PathRules: []dataplane.PathRule{
							{
								Path:     "/api",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												JWT: &dataplane.AuthJWT{
													SecretName:      "jwt-secret",
													SecretNamespace: "default",
													Realm:           "SSL JWT",
													KeyCache:        helpers.GetPointer(ngfAPIv1alpha1.Duration("5m")),
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				`auth_jwt "SSL JWT";`,
				"auth_jwt_key_file /etc/nginx/secrets/jwt_auth_default_jwt-secret;",
				"auth_jwt_key_cache 5m;",
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
			},
			expAbsent: []string{"auth_basic", "auth_oidc", "auth_jwt_key_request"},
		},
		{
			name: "two path rules where one has JWT auth and the other does not",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/protected",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											AuthenticationFilter: &dataplane.AuthenticationFilter{
												JWT: &dataplane.AuthJWT{
													SecretName:      "jwt-secret",
													SecretNamespace: "test-ns",
													Realm:           "Protected",
												},
											},
										},
									},
								},
							},
							{
								Path:     "/public",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"location /protected",
				`auth_jwt "Protected";`,
				"auth_jwt_key_file /etc/nginx/secrets/jwt_auth_test-ns_jwt-secret;",
				"location /public",
			},
			expAbsent: []string{"auth_basic", "auth_oidc", "auth_jwt_key_request"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gen := GeneratorImpl{}
			var upstreams []http.Upstream
			results := gen.executeServers(test.conf, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, upstreams)

			var httpData string
			for _, res := range results {
				if res.dest == httpConfigFile {
					httpData = string(res.data)
					break
				}
			}

			for _, sub := range test.expPresent {
				g.Expect(httpData).To(ContainSubstring(sub))
			}
			for _, absent := range test.expAbsent {
				g.Expect(httpData).NotTo(ContainSubstring(absent))
			}
		})
	}
}

func TestOIDCCallbackLocation(t *testing.T) {
	t.Parallel()

	const (
		providerName     = "oidc_test_my-filter"
		oidcCallbackPath = "/oidc_callback_test_my-filter"
	)

	hrNsName := types.NamespacedName{Namespace: "test", Name: "route1"}

	oidcFilter := &dataplane.AuthenticationFilter{
		OIDC: &dataplane.AuthOIDC{Provider: &dataplane.OIDCProvider{Name: providerName, RedirectURI: oidcCallbackPath}},
	}

	singleBackend := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{UpstreamName: "test_coffee_80", Valid: true, Weight: 1},
		},
	}

	weightedBackend := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{UpstreamName: "test_coffee_80", Valid: true, Weight: 80},
			{UpstreamName: "test_coffee_canary_80", Valid: true, Weight: 20},
		},
	}

	inferenceBackend := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{
				UpstreamName: "test_model_pool_80",
				Valid:        true,
				Weight:       1,
				EndpointPickerConfig: &dataplane.EndpointPickerConfig{
					EndpointPickerRef: &inference.EndpointPickerRef{
						Name: "test-epp",
						Port: &inference.Port{Number: 80},
					},
					NsName:    hrNsName.Namespace,
					ClusterIP: "10.96.0.50",
				},
			},
		},
	}

	oidcPathRule := func(bg dataplane.BackendGroup, hasInference bool) dataplane.PathRule {
		return dataplane.PathRule{
			Path:     "/coffee",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match:        dataplane.Match{},
					BackendGroup: bg,
					Inference:    hasInference,
					Filters:      dataplane.HTTPFilters{AuthenticationFilter: oidcFilter},
				},
			},
		}
	}

	callbackFrom := func(pathRules []dataplane.PathRule) *http.Location {
		locs, _, _ := createLocations(
			&dataplane.VirtualServer{PathRules: pathRules, Port: 80},
			"1",
			newEmptyPolicyGenerator(),
			alwaysFalseKeepAliveChecker,
			nil,
			nil,
		)
		for i := range locs {
			if locs[i].Path == "= "+oidcCallbackPath {
				return &locs[i]
			}
		}
		return nil
	}

	tests := []struct {
		run  func(t *testing.T)
		name string
	}{
		{
			name: "createOIDCCallbackLocation: creates a minimal location with only auth_oidc and the callback path",
			run: func(t *testing.T) {
				t.Helper()
				g := NewWithT(t)
				provider := &dataplane.OIDCProvider{
					Name:        providerName,
					RedirectURI: oidcCallbackPath,
				}
				cb := createOIDCCallbackLocation(provider, oidcCallbackPath)
				g.Expect(cb.Path).To(Equal("= " + oidcCallbackPath))
				g.Expect(cb.Type).To(Equal(http.ExternalLocationType))
				g.Expect(cb.AuthOIDC.ProviderName).To(Equal(providerName))
				g.Expect(cb.ProxyPass).To(BeEmpty())
				g.Expect(cb.ProxySetHeaders).To(BeNil())
			},
		},
		{
			name: "single backend with OIDC generates callback location with only auth_oidc",
			run: func(t *testing.T) {
				t.Helper()
				g := NewWithT(t)
				cb := callbackFrom([]dataplane.PathRule{oidcPathRule(singleBackend, false)})
				g.Expect(cb).NotTo(BeNil())
				g.Expect(cb.AuthOIDC.ProviderName).To(Equal(providerName))
				g.Expect(cb.Type).To(Equal(http.ExternalLocationType))
				g.Expect(cb.ProxyPass).To(BeEmpty())
			},
		},
		{
			name: "weighted backends with OIDC generate /oidc_callback",
			run: func(t *testing.T) {
				t.Helper()
				g := NewWithT(t)
				cb := callbackFrom([]dataplane.PathRule{oidcPathRule(weightedBackend, false)})
				g.Expect(cb).NotTo(BeNil())
				g.Expect(cb.AuthOIDC.ProviderName).To(Equal(providerName))
				g.Expect(cb.Type).To(Equal(http.ExternalLocationType))
			},
		},
		{
			name: "inference pool backend with OIDC generates /oidc_callback",
			run: func(t *testing.T) {
				t.Helper()
				g := NewWithT(t)
				cb := callbackFrom([]dataplane.PathRule{oidcPathRule(inferenceBackend, true)})
				g.Expect(cb).NotTo(BeNil())
				g.Expect(cb.AuthOIDC.ProviderName).To(Equal(providerName))
				g.Expect(cb.Type).To(Equal(http.ExternalLocationType))
			},
		},
		{
			name: "no OIDC filter does not generate /oidc_callback",
			run: func(t *testing.T) {
				t.Helper()
				g := NewWithT(t)
				cb := callbackFrom([]dataplane.PathRule{
					{
						Path:     "/coffee",
						PathType: dataplane.PathTypePrefix,
						MatchRules: []dataplane.MatchRule{
							{Match: dataplane.Match{}, BackendGroup: singleBackend},
						},
					},
				})
				g.Expect(cb).To(BeNil())
			},
		},
		{
			name: "callback path matching the derived trailing-slash of a non-slashed PathPrefix " +
				"rule generates an exact location because exact match takes precedence over the prefix location",
			run: func(t *testing.T) {
				t.Helper()
				g := NewWithT(t)

				coffeeSlashPath := "/coffee/"
				conflictingFilter := &dataplane.AuthenticationFilter{
					OIDC: &dataplane.AuthOIDC{Provider: &dataplane.OIDCProvider{
						Name:        providerName,
						RedirectURI: coffeeSlashPath,
					}},
				}

				locs, _, _ := createLocations(
					&dataplane.VirtualServer{
						Port: 80,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: singleBackend,
										Filters:      dataplane.HTTPFilters{AuthenticationFilter: conflictingFilter},
									},
								},
							},
						},
					},
					"1",
					newEmptyPolicyGenerator(),
					alwaysFalseKeepAliveChecker,
					nil,
					nil,
				)

				var exactCoffeeSlashLocs []http.Location
				for _, loc := range locs {
					if loc.Path == "= "+coffeeSlashPath {
						exactCoffeeSlashLocs = append(exactCoffeeSlashLocs, loc)
					}
				}
				g.Expect(exactCoffeeSlashLocs).To(HaveLen(1))
			},
		},
		{
			name: "callback path that matches an existing exact route is " +
				"not generated because it would duplicate the exact location",
			run: func(t *testing.T) {
				t.Helper()
				g := NewWithT(t)

				exactCallbackPath := "/my-callback"
				exactFilter := &dataplane.AuthenticationFilter{
					OIDC: &dataplane.AuthOIDC{Provider: &dataplane.OIDCProvider{
						Name:        providerName,
						RedirectURI: exactCallbackPath,
					}},
				}

				locs, _, _ := createLocations(
					&dataplane.VirtualServer{
						Port: 80,
						PathRules: []dataplane.PathRule{
							{
								Path:     exactCallbackPath,
								PathType: dataplane.PathTypeExact,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: singleBackend,
										Filters:      dataplane.HTTPFilters{AuthenticationFilter: exactFilter},
									},
								},
							},
						},
					},
					"1",
					newEmptyPolicyGenerator(),
					alwaysFalseKeepAliveChecker,
					nil,
					nil,
				)

				// The exact app route already occupies "= /my-callback", so no separate OIDC callback
				// location should be generated — that would create a duplicate exact location in nginx.
				var exactCallbackLocs []http.Location
				for _, loc := range locs {
					if loc.Path == "= "+exactCallbackPath {
						exactCallbackLocs = append(exactCallbackLocs, loc)
					}
				}
				g.Expect(exactCallbackLocs).To(HaveLen(1))
			},
		},
		{
			name: "two path rules with different OIDC providers each get their own callback location",
			run: func(t *testing.T) {
				t.Helper()
				g := NewWithT(t)

				provider2Name := "oidc_test_other-filter"
				provider2CallbackPath := "/oidc_callback_test_other-filter"
				oidcFilter2 := &dataplane.AuthenticationFilter{
					OIDC: &dataplane.AuthOIDC{Provider: &dataplane.OIDCProvider{
						Name:        provider2Name,
						RedirectURI: provider2CallbackPath,
					}},
				}

				locs, _, _ := createLocations(
					&dataplane.VirtualServer{
						Port: 80,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/tea",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: singleBackend,
										Filters:      dataplane.HTTPFilters{AuthenticationFilter: oidcFilter},
									},
								},
							},
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: singleBackend,
										Filters:      dataplane.HTTPFilters{AuthenticationFilter: oidcFilter2},
									},
								},
							},
						},
					},
					"1",
					newEmptyPolicyGenerator(),
					alwaysFalseKeepAliveChecker,
					nil,
					nil,
				)

				var callbackPaths []string
				var callbackProviders []string
				for _, loc := range locs {
					if loc.AuthOIDC != nil && loc.AuthOIDC.ProviderName != "" && loc.ProxyPass == "" {
						callbackPaths = append(callbackPaths, loc.Path)
						callbackProviders = append(callbackProviders, loc.AuthOIDC.ProviderName)
					}
				}

				g.Expect(callbackPaths).To(ConsistOf("= "+oidcCallbackPath, "= "+provider2CallbackPath))
				g.Expect(callbackProviders).To(ConsistOf(providerName, provider2Name))
			},
		},
		{
			name: "same OIDC provider on multiple path rules generates only one callback location",
			run: func(t *testing.T) {
				t.Helper()
				g := NewWithT(t)

				locs, _, _ := createLocations(
					&dataplane.VirtualServer{
						Port: 80,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/tea",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: singleBackend,
										Filters:      dataplane.HTTPFilters{AuthenticationFilter: oidcFilter},
									},
								},
							},
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: singleBackend,
										Filters:      dataplane.HTTPFilters{AuthenticationFilter: oidcFilter},
									},
								},
							},
						},
					},
					"1",
					newEmptyPolicyGenerator(),
					alwaysFalseKeepAliveChecker,
					nil,
					nil,
				)

				var callbackLocs []http.Location
				for _, loc := range locs {
					if loc.Path == "= "+oidcCallbackPath {
						callbackLocs = append(callbackLocs, loc)
					}
				}
				g.Expect(callbackLocs).To(HaveLen(1))
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			test.run(t)
		})
	}
}

func TestOIDCURILocations(t *testing.T) {
	t.Parallel()

	const (
		providerName     = "oidc_test_my-filter"
		oidcCallbackPath = "/oidc_callback_test_my-filter"
	)

	hrNsName := types.NamespacedName{Namespace: "test", Name: "route1"}

	singleBackend := dataplane.BackendGroup{
		Source:  hrNsName,
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{UpstreamName: "test_coffee_80", Valid: true, Weight: 1},
		},
	}

	// buildProvider creates an AuthOIDC with the specified URI field set.
	buildProvider := func(uriType, uriPath string) *dataplane.AuthOIDC {
		provider := &dataplane.OIDCProvider{
			Name:        providerName,
			RedirectURI: oidcCallbackPath,
		}
		switch uriType {
		case "LogoutURI":
			provider.LogoutURI = &uriPath
		case "FrontChannelLogoutURI":
			provider.FrontChannelLogoutURI = &uriPath
		}
		return &dataplane.AuthOIDC{Provider: provider}
	}

	// findOIDCCallbackLocation finds the OIDC callback location by its exact path.
	// OIDC callback locations have no ProxyPass (they only contain the auth_oidc directive).
	findOIDCCallbackLocation := func(locs []http.Location, path string) *http.Location {
		for i := range locs {
			if locs[i].Path == "= "+path && locs[i].ProxyPass == "" {
				return &locs[i]
			}
		}
		return nil
	}

	// runCreateLocations creates locations for a virtual server with the given path rule.
	runCreateLocations := func(pathRules []dataplane.PathRule) []http.Location {
		locs, _, _ := createLocations(
			&dataplane.VirtualServer{Port: 80, PathRules: pathRules},
			"1",
			newEmptyPolicyGenerator(),
			alwaysFalseKeepAliveChecker,
			nil,
			nil,
		)
		return locs
	}

	// Test cases for each URI type (LogoutURI and FrontChannelLogoutURI).
	uriTypes := []struct {
		name string
		path string
	}{
		{name: "LogoutURI", path: "/logged_out"},
		{name: "FrontChannelLogoutURI", path: "/frontchannel-logout"},
	}

	for _, uriType := range uriTypes {
		t.Run(uriType.name+" generates exact location even when prefix route occupies same path", func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			filter := &dataplane.AuthenticationFilter{OIDC: buildProvider(uriType.name, uriType.path)}
			locs := runCreateLocations([]dataplane.PathRule{
				{
					Path:     uriType.path,
					PathType: dataplane.PathTypePrefix,
					MatchRules: []dataplane.MatchRule{
						{
							Match:        dataplane.Match{},
							BackendGroup: singleBackend,
							Filters:      dataplane.HTTPFilters{AuthenticationFilter: filter},
						},
					},
				},
			})

			loc := findOIDCCallbackLocation(locs, uriType.path)
			g.Expect(loc).NotTo(BeNil(), "expected OIDC callback location for %s", uriType.name)
			g.Expect(loc.AuthOIDC.ProviderName).To(Equal(providerName))
			g.Expect(loc.Type).To(Equal(http.ExternalLocationType))
		})

		t.Run(uriType.name+" does not generate location when exact route already exists", func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			filter := &dataplane.AuthenticationFilter{OIDC: buildProvider(uriType.name, uriType.path)}
			locs := runCreateLocations([]dataplane.PathRule{
				{
					Path:     uriType.path,
					PathType: dataplane.PathTypeExact,
					MatchRules: []dataplane.MatchRule{
						{
							Match:        dataplane.Match{},
							BackendGroup: singleBackend,
							Filters:      dataplane.HTTPFilters{AuthenticationFilter: filter},
						},
					},
				},
			})

			// The exact app route occupies this path, so no separate OIDC callback location
			// should be generated (it would duplicate the exact location in nginx).
			loc := findOIDCCallbackLocation(locs, uriType.path)
			g.Expect(loc).To(BeNil(), "expected no separate OIDC callback location when exact route exists")
		})
	}

	t.Run("LogoutURI and FrontChannelLogoutURI both generate separate locations", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		logoutPath := "/logged_out"
		frontChannelPath := "/frontchannel-logout"
		filter := &dataplane.AuthenticationFilter{
			OIDC: &dataplane.AuthOIDC{Provider: &dataplane.OIDCProvider{
				Name:                  providerName,
				RedirectURI:           oidcCallbackPath,
				LogoutURI:             &logoutPath,
				FrontChannelLogoutURI: &frontChannelPath,
			}},
		}
		locs := runCreateLocations([]dataplane.PathRule{
			{
				Path:     "/coffee",
				PathType: dataplane.PathTypePrefix,
				MatchRules: []dataplane.MatchRule{
					{
						Match:        dataplane.Match{},
						BackendGroup: singleBackend,
						Filters:      dataplane.HTTPFilters{AuthenticationFilter: filter},
					},
				},
			},
		})

		logoutLoc := findOIDCCallbackLocation(locs, logoutPath)
		frontChannelLoc := findOIDCCallbackLocation(locs, frontChannelPath)

		g.Expect(logoutLoc).NotTo(BeNil(), "expected LogoutURI location")
		g.Expect(logoutLoc.AuthOIDC.ProviderName).To(Equal(providerName))
		g.Expect(logoutLoc.Type).To(Equal(http.ExternalLocationType))
		g.Expect(logoutLoc.ProxyPass).To(BeEmpty())

		g.Expect(frontChannelLoc).NotTo(BeNil(), "expected FrontChannelLogoutURI location")
		g.Expect(frontChannelLoc.AuthOIDC.ProviderName).To(Equal(providerName))
		g.Expect(frontChannelLoc.Type).To(Equal(http.ExternalLocationType))
		g.Expect(frontChannelLoc.ProxyPass).To(BeEmpty())
	})
}

func TestFindOIDCProviders(t *testing.T) {
	t.Parallel()

	provider1 := &dataplane.OIDCProvider{Name: "oidc_test_filter-one", RedirectURI: "/oidc_callback_test_filter-one"}
	provider2 := &dataplane.OIDCProvider{Name: "oidc_test_filter-two", RedirectURI: "/oidc_callback_test_filter-two"}

	makeRule := func(path string, provider *dataplane.OIDCProvider) dataplane.PathRule {
		var authFilter *dataplane.AuthenticationFilter
		if provider != nil {
			authFilter = &dataplane.AuthenticationFilter{OIDC: &dataplane.AuthOIDC{Provider: provider}}
		}
		return dataplane.PathRule{
			Path:     path,
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					Filters: dataplane.HTTPFilters{
						AuthenticationFilter: authFilter,
					},
				},
			},
		}
	}

	tests := []struct {
		name      string
		pathRules []dataplane.PathRule
		expNames  []string
	}{
		{
			name:      "no path rules returns no providers",
			pathRules: nil,
			expNames:  nil,
		},
		{
			name:      "path rules with no OIDC filters returns no providers",
			pathRules: []dataplane.PathRule{makeRule("/hello", nil), makeRule("/coffee", nil)},
			expNames:  nil,
		},
		{
			name:      "single path rule with OIDC filter returns that provider",
			pathRules: []dataplane.PathRule{makeRule("/hello", provider1)},
			expNames:  []string{provider1.Name},
		},
		{
			name: "two path rules with different OIDC providers returns both providers",
			pathRules: []dataplane.PathRule{
				makeRule("/hello", provider1),
				makeRule("/coffee", provider2),
			},
			expNames: []string{provider1.Name, provider2.Name},
		},
		{
			name: "same OIDC provider referenced by multiple path rules is de-duped to one entry",
			pathRules: []dataplane.PathRule{
				makeRule("/hello", provider1),
				makeRule("/coffee", provider1),
				makeRule("/tea", provider1),
			},
			expNames: []string{provider1.Name},
		},
		{
			name: "mix of OIDC and non-OIDC path rules returns only the OIDC providers",
			pathRules: []dataplane.PathRule{
				makeRule("/hello", provider1),
				makeRule("/no-auth", nil),
				makeRule("/coffee", provider2),
			},
			expNames: []string{provider1.Name, provider2.Name},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			providers := findOIDCProviders(test.pathRules)
			names := make([]string, 0, len(providers))
			for _, p := range providers {
				names = append(names, p.Name)
			}
			g.Expect(names).To(ConsistOf(test.expNames))
		})
	}
}

func TestExistingExactPathSet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		pathRules []dataplane.PathRule
		expPaths  []string
	}{
		{
			name:      "empty path rules returns empty set",
			pathRules: []dataplane.PathRule{},
			expPaths:  []string{},
		},
		{
			name: "exact path rule is included",
			pathRules: []dataplane.PathRule{
				{Path: "/exact", PathType: dataplane.PathTypeExact},
			},
			expPaths: []string{"/exact"},
		},
		{
			name: "non-slashed prefix path rule is excluded because an " +
				"exact location = /path is safe alongside a prefix location /path",
			pathRules: []dataplane.PathRule{
				{Path: "/coffee", PathType: dataplane.PathTypePrefix},
			},
			expPaths: []string{},
		},
		{
			name: "slashed prefix path rule is included because location /coffee/ occupies that path",
			pathRules: []dataplane.PathRule{
				{Path: "/coffee/", PathType: dataplane.PathTypePrefix},
			},
			expPaths: []string{"/coffee/"},
		},
		{
			name: "mixed path types include only exact and slashed-prefix paths",
			pathRules: []dataplane.PathRule{
				{Path: "/exact", PathType: dataplane.PathTypeExact},
				{Path: "/prefix", PathType: dataplane.PathTypePrefix},
				{Path: "/slashed/", PathType: dataplane.PathTypePrefix},
			},
			expPaths: []string{"/exact", "/slashed/"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := existingExactPathSet(test.pathRules)
			keys := make([]string, 0, len(result))
			for k := range result {
				keys = append(keys, k)
			}
			g.Expect(keys).To(ConsistOf(test.expPaths))
		})
	}
}

func TestBuildHTTPSSLFrontendTLS(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                      string
		ssl                       *dataplane.SSL
		expectedClientCertificate string
		expectedVerifyClient      string
		expectedRequireVerified   bool
	}{
		{
			name: "frontend TLS disabled by default",
			ssl: &dataplane.SSL{
				KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"},
			},
			expectedClientCertificate: "",
			expectedVerifyClient:      "",
			expectedRequireVerified:   false,
		},
		{
			name: "frontend TLS client certificate verification enabled",
			ssl: &dataplane.SSL{
				KeyPairIDs:          []dataplane.SSLKeyPairID{"test-keypair"},
				ClientCertBundleID:  dataplane.CertBundleID("test-ca-bundle"),
				VerifyClient:        dataplane.SSLVerifyClientOn,
				RequireVerifiedCert: true,
			},
			expectedClientCertificate: generateCertBundleFileName(dataplane.CertBundleID("test-ca-bundle")),
			expectedVerifyClient:      string(dataplane.SSLVerifyClientOn),
			expectedRequireVerified:   true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := buildHTTPSSL(test.ssl)

			g.Expect(result.ClientCertificate).To(Equal(test.expectedClientCertificate))
			g.Expect(result.VerifyClient).To(Equal(test.expectedVerifyClient))
			g.Expect(result.RequireVerifiedCert).To(Equal(test.expectedRequireVerified))
			g.Expect(result.Certificates).To(Equal([]string{generatePEMFileName(dataplane.SSLKeyPairID("test-keypair"))}))
			g.Expect(result.CertificateKeys).To(Equal([]string{generatePEMFileName(dataplane.SSLKeyPairID("test-keypair"))}))
		})
	}
}

func TestExecuteServers_FrontendTLS(t *testing.T) {
	t.Parallel()

	tests := []struct {
		ssl             *dataplane.SSL
		name            string
		expectedPresent []string
		expectedAbsent  []string
		isDefault       bool
	}{
		{
			name:      "frontend TLS disabled",
			isDefault: false,
			ssl: &dataplane.SSL{
				KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"},
			},
			expectedPresent: []string{
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
				"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
			},
			expectedAbsent: []string{
				"ssl_client_certificate ",
				"ssl_verify_client ",
				"ssl_verify_depth ",
				"error_page 495 496 = @frontend_tls_verify_failed;",
				"location @frontend_tls_verify_failed {",
				"return 444;",
			},
		},
		{
			name:      "frontend TLS enabled",
			isDefault: false,
			ssl: &dataplane.SSL{
				KeyPairIDs:          []dataplane.SSLKeyPairID{"test-keypair"},
				ClientCertBundleID:  dataplane.CertBundleID("test-ca-bundle"),
				VerifyClient:        dataplane.SSLVerifyClientOn,
				RequireVerifiedCert: true,
			},
			expectedPresent: []string{
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
				"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
				"ssl_client_certificate " + generateCertBundleFileName(dataplane.CertBundleID("test-ca-bundle")) + ";",
				"ssl_verify_client on;",
				"ssl_verify_depth ",
				"error_page 495 496 = @frontend_tls_verify_failed;",
				"location @frontend_tls_verify_failed {",
				"return 444;",
			},
		},
		{
			name:      "frontend TLS enabled, with mode: AllowInsecureFallback",
			isDefault: false,
			ssl: &dataplane.SSL{
				KeyPairIDs:   []dataplane.SSLKeyPairID{"test-keypair"},
				VerifyClient: dataplane.SSLVerifyClientOptionalNoCA,
			},
			expectedPresent: []string{
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
				"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
				"ssl_verify_client optional_no_ca;",
			},
			expectedAbsent: []string{
				"ssl_verify_depth ",
				"ssl_client_certificate ",
				"error_page 495 496 = @frontend_tls_verify_failed;",
				"location @frontend_tls_verify_failed {",
				"return 444;",
			},
		},
		{
			name:      "default SSL server without frontend TLS",
			isDefault: true,
			ssl: &dataplane.SSL{
				KeyPairIDs: []dataplane.SSLKeyPairID{"test-keypair"},
			},
			expectedPresent: []string{
				"listen 8443 ssl default_server;",
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
				"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
			},
			expectedAbsent: []string{
				"ssl_client_certificate ",
				"ssl_verify_client ",
				"ssl_verify_depth ",
				"error_page 495 496 = @frontend_tls_verify_failed;",
				"location @frontend_tls_verify_failed {",
				"return 444;",
			},
		},
		{
			name:      "default SSL server with frontend TLS enabled",
			isDefault: true,
			ssl: &dataplane.SSL{
				KeyPairIDs:          []dataplane.SSLKeyPairID{"test-keypair"},
				ClientCertBundleID:  dataplane.CertBundleID("test-ca-bundle"),
				VerifyClient:        dataplane.SSLVerifyClientOn,
				RequireVerifiedCert: true,
			},
			expectedPresent: []string{
				"listen 8443 ssl default_server;",
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
				"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
				"ssl_client_certificate " + generateCertBundleFileName(dataplane.CertBundleID("test-ca-bundle")) + ";",
				"ssl_verify_client on;",
				"ssl_verify_depth ",
				"error_page 495 496 = @frontend_tls_verify_failed;",
				"location @frontend_tls_verify_failed {",
				"return 444;",
			},
			expectedAbsent: []string{},
		},
		{
			name:      "default SSL server with frontend TLS in AllowInsecureFallback mode",
			isDefault: true,
			ssl: &dataplane.SSL{
				KeyPairIDs:   []dataplane.SSLKeyPairID{"test-keypair"},
				VerifyClient: dataplane.SSLVerifyClientOptionalNoCA,
			},
			expectedPresent: []string{
				"listen 8443 ssl default_server;",
				"ssl_certificate $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
				"ssl_certificate_key $dynamic_cert_prefix/etc/nginx/secrets/test-keypair.pem;",
				"ssl_verify_client optional_no_ca;",
			},
			expectedAbsent: []string{
				"ssl_client_certificate ",
				"ssl_verify_depth ",
				"error_page 495 496 = @frontend_tls_verify_failed;",
				"location @frontend_tls_verify_failed {",
				"return 444;",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			var server dataplane.VirtualServer
			if test.isDefault {
				server = dataplane.VirtualServer{
					IsDefault: true,
					Port:      8443,
					SSL:       test.ssl,
				}
			} else {
				server = dataplane.VirtualServer{
					Hostname: "example.com",
					Port:     8443,
					SSL:      test.ssl,
				}
			}

			conf := dataplane.Configuration{
				SSLServers: []dataplane.VirtualServer{server},
			}

			gen := GeneratorImpl{}
			var upstreams []http.Upstream
			results := gen.executeServers(conf, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, upstreams)

			var httpData string
			for _, res := range results {
				if res.dest == httpConfigFile {
					httpData = string(res.data)
					break
				}
			}

			g.Expect(httpData).NotTo(BeEmpty())

			for _, sub := range test.expectedPresent {
				g.Expect(httpData).To(ContainSubstring(sub))
			}
			for _, sub := range test.expectedAbsent {
				g.Expect(httpData).NotTo(ContainSubstring(sub))
			}
		})
	}
}

//nolint:gosec // Tests with mock SSL/TLS configuration data, not real credentials.
func TestExecuteServers_CORSOptionsShortCircuitPrecedesRewrite(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	serverConfig := http.ServerConfig{
		Servers: []http.Server{
			{
				ServerName: "cafe.example.com",
				Listen:     "8080",
				Locations: []http.Location{
					{
						Path:      "/api/",
						Type:      http.ExternalLocationType,
						ProxyPass: "http://test_coffee_80$request_uri",
						Rewrites:  []string{"^/api(?:/([^?]*))? /$1?$args? break"},
						CORSHeaders: []http.Header{
							{Name: "Access-Control-Allow-Origin", Value: "$cors_allowed_origin_server0_path0_match0"},
							{Name: "Access-Control-Allow-Methods", Value: "GET, POST"},
						},
					},
				},
			},
		},
	}

	rendered := string(helpers.MustExecuteTemplate(serversTemplate, serverConfig))

	optionsIdx := strings.Index(rendered, "if ($request_method = OPTIONS)")
	rewriteIdx := strings.Index(rendered, "rewrite ^/api")

	g.Expect(optionsIdx).To(BeNumerically(">=", 0))
	g.Expect(rewriteIdx).To(BeNumerically(">", optionsIdx))
}

func TestExecuteServers_ExternalAuth(t *testing.T) {
	t.Parallel()

	backend := dataplane.BackendGroup{
		Source:  types.NamespacedName{Namespace: "test", Name: "route1"},
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{UpstreamName: "test_foo_80", Valid: true, Weight: 1},
		},
	}

	tests := []struct {
		name       string
		expPresent []string
		expAbsent  []string
		conf       dataplane.Configuration
	}{
		{
			name: "regular location with external auth emits auth_request and internal location",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											ExternalAuthFilter: &dataplane.HTTPExternalAuthFilter{
												UpstreamName:           "default_ext-auth_80",
												InternalPath:           "/_ngf-internal-ext-auth-test_route1_rule0",
												PathPrefix:             "/check",
												AllowedRequestHeaders:  []string{"X-Custom-Token"},
												AllowedResponseHeaders: []string{"X-Auth-Status"},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"auth_request /_ngf-internal-ext-auth-test_route1_rule0;",
				`auth_request_set $ext_auth_response_x_auth_status $upstream_http_x_auth_status;`,
				`proxy_set_header X-Auth-Status $ext_auth_response_x_auth_status;`,
				"location /_ngf-internal-ext-auth-test_route1_rule0 {",
				"internal;",
				"proxy_cache off;",
				"proxy_pass http://default_ext-auth_80/check;",
				`proxy_set_header Host "$gw_api_compliant_host";`,
				`proxy_set_header Path "$request_uri";`,
				`proxy_set_header Method "$request_method";`,
				`proxy_set_header Authorization "$http_authorization";`,
				`proxy_set_header X-Custom-Token "$http_x_custom_token";`,
				"proxy_pass_request_headers off;",
				"proxy_pass_request_body off;",
				`proxy_set_header Content-Length "";`,
			},
			expAbsent: []string{
				"client_max_body_size",
				"proxy_pass_request_body on;",
			},
		},
		{
			name: "external auth with BTP emits https proxy_pass and ssl directives on internal location",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											ExternalAuthFilter: &dataplane.HTTPExternalAuthFilter{
												UpstreamName: "default_ext-auth_443",
												InternalPath: "/_ngf-internal-ext-auth-test_route1_rule0",
												VerifyTLS: &dataplane.VerifyTLS{
													Hostname:   "auth.example.com",
													RootCAPath: "/etc/ssl/certs/ca.crt",
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"auth_request /_ngf-internal-ext-auth-test_route1_rule0;",
				"location /_ngf-internal-ext-auth-test_route1_rule0 {",
				"proxy_pass https://default_ext-auth_443;",
				"proxy_ssl_server_name on;",
				"proxy_ssl_verify on;",
				"proxy_ssl_name auth.example.com;",
				"proxy_ssl_trusted_certificate /etc/ssl/certs/ca.crt;",
			},
		},
		{
			name: "external auth with forwardBody emits client_max_body_size and no proxy_pass_request_body directive",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											ExternalAuthFilter: &dataplane.HTTPExternalAuthFilter{
												UpstreamName: "default_ext-auth_80",
												InternalPath: "/_ngf-internal-ext-auth-test_route1_rule0",
												ForwardBody:  true,
												MaxBodySize:  512,
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"client_max_body_size 512;",
			},
			expAbsent: []string{
				`proxy_set_header Content-Length "";`,
				"proxy_pass_request_body",
			},
		},
		{
			name: "external auth coexists with mirror filter on the same location",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											ExternalAuthFilter: &dataplane.HTTPExternalAuthFilter{
												UpstreamName: "default_ext-auth_80",
												InternalPath: "/_ngf-internal-ext-auth-test_route1_rule0",
											},
											RequestMirrors: []*dataplane.HTTPRequestMirrorFilter{
												{
													Name:      helpers.GetPointer("mirror-backend"),
													Namespace: helpers.GetPointer("test"),
													Target:    helpers.GetPointer("/_ngf-internal-mirror-test/mirror-backend-test/route1-0"),
													Percent:   helpers.GetPointer(float64(100)),
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"auth_request /_ngf-internal-ext-auth-test_route1_rule0;",
				"mirror /_ngf-internal-mirror-test/mirror-backend-test/route1-0;",
			},
		},
		{
			name: "nil external auth filter results in no auth_request in location",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
									},
								},
							},
						},
					},
				},
			},
			expAbsent: []string{"auth_request", "proxy_pass_request_body"},
		},
		{
			name: "two path rules where one has external auth and the other does not",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/protected",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Filters: dataplane.HTTPFilters{
											ExternalAuthFilter: &dataplane.HTTPExternalAuthFilter{
												UpstreamName: "default_ext-auth_80",
												InternalPath: "/_ngf-internal-ext-auth-test_route1_rule0",
											},
										},
									},
								},
							},
							{
								Path:     "/public",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"location /protected",
				"auth_request /_ngf-internal-ext-auth-test_route1_rule0;",
				"location /public",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gen := GeneratorImpl{}
			var upstreams []http.Upstream
			results := gen.executeServers(test.conf, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, upstreams)

			var httpData string
			for _, res := range results {
				if res.dest == httpConfigFile {
					httpData = string(res.data)
					break
				}
			}

			for _, sub := range test.expPresent {
				g.Expect(httpData).To(ContainSubstring(sub))
			}
			for _, absent := range test.expAbsent {
				g.Expect(httpData).NotTo(ContainSubstring(absent))
			}
		})
	}
}

func TestExecuteServers_Guardrails(t *testing.T) {
	t.Parallel()

	backend := dataplane.BackendGroup{
		Source:  types.NamespacedName{Namespace: "test", Name: "route1"},
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{UpstreamName: "test_foo_80", Valid: true, Weight: 1},
		},
	}

	tests := []struct {
		name       string
		expPresent []string
		expAbsent  []string
		conf       dataplane.Configuration
	}{
		{
			name: "location with guardrails emits directives and internal inspection location",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Guardrails: &dataplane.GuardrailsConfig{
											Enabled:      true,
											APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
											InternalPath: "/_ngf-internal-guardrails-test_route1_rule0",
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"guardrails_filter on;",
				"guardrails_failure_mode fail_closed;",
				"guardrails_internal_uri /_ngf-internal-guardrails-test_route1_rule0;",
				"location /_ngf-internal-guardrails-test_route1_rule0 {",
				"internal;",
				"proxy_cache off;",
				"proxy_pass http://ext-svc.ns1.svc.cluster.local:9000/backend/v1/scans;",
				// Accept-Encoding is stripped so the upstream cannot return a
				// compressed (uninspectable) body.
				`proxy_set_header Accept-Encoding "";`,
			},
			expAbsent: []string{
				// In-cluster HTTP backend: no SNI directives.
				"proxy_ssl_server_name",
				"proxy_ssl_name",
				"guardrails_api_url",
				"guardrails_timeout_ms",
				"proxy_connect_timeout",
				"proxy_read_timeout",
				"proxy_send_timeout",
			},
		},
		{
			name: "location with guardrails fail-open emits guardrails_failure_mode fail_open",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Guardrails: &dataplane.GuardrailsConfig{
											Enabled:      true,
											APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
											InternalPath: "/_ngf-internal-guardrails-test_route1_rule0",
											FailOpen:     true,
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"guardrails_filter on;",
				"guardrails_failure_mode fail_open;",
			},
			expAbsent: []string{
				"guardrails_failure_mode fail_closed;",
			},
		},
		{
			// An https (ExternalName) guardrails backend always emits the variable proxy_pass. A
			// missing DNS resolver is rejected during policy resolution, so config generation never
			// sees an ExternalName guardrails backend without a resolver.
			name: "https backend emits variable proxy_pass for per-request resolution",
			conf: dataplane.Configuration{
				BaseHTTPConfig: dataplane.BaseHTTPConfig{
					DNSResolver: &dataplane.DNSResolverConfig{
						Addresses: []string{"10.96.0.10"},
					},
				},
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/coffee",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:        dataplane.Match{},
										BackendGroup: backend,
										Guardrails: &dataplane.GuardrailsConfig{
											Enabled:      true,
											APIURL:       "https://guardrails.example.com:443",
											InternalPath: "/_ngf-internal-guardrails-test_route1_rule0",
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"location /_ngf-internal-guardrails-test_route1_rule0 {",
				"set $guardrails_backend guardrails.example.com:443;",
				// Host carries the full authority (host:port) to match the proxy_pass
				// target; proxy_ssl_name below stays the bare hostname for TLS.
				`proxy_set_header Host "guardrails.example.com:443";`,
				"proxy_pass https://$guardrails_backend/backend/v1/scans;",
				"proxy_ssl_server_name on;",
				// The backend certificate and hostname must be verified against the system
				// trust store before the auth token and inspected content are sent.
				"proxy_ssl_verify on;",
				"proxy_ssl_verify_depth 4;",
				"proxy_ssl_name guardrails.example.com;",
				"proxy_ssl_trusted_certificate /etc/ssl/cert.pem;",
			},
			expAbsent: []string{
				// Must NOT emit the literal (stale-pinning) proxy_pass.
				"proxy_pass https://guardrails.example.com:443/backend/v1/scans;",
			},
		},
		{
			name: "single inference backend emits both guardrails and inference_epp directives",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/inference",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:     dataplane.Match{},
										Inference: true,
										BackendGroup: dataplane.BackendGroup{
											Source:  types.NamespacedName{Namespace: "test", Name: "route1"},
											RuleIdx: 0,
											Backends: []dataplane.Backend{
												{
													UpstreamName: "test_foo_80",
													Valid:        true,
													Weight:       1,
													EndpointPickerConfig: &dataplane.EndpointPickerConfig{
														EndpointPickerRef: &inference.EndpointPickerRef{
															Name: inference.ObjectName("test-epp"),
															Port: &inference.Port{Number: 80},
														},
														NsName:    "test",
														ClusterIP: "10.96.0.60",
													},
												},
											},
										},
										Guardrails: &dataplane.GuardrailsConfig{
											Enabled:      true,
											APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
											InternalPath: "/_ngf-internal-guardrails-test_route1_rule0",
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"guardrails_filter on;",
				"guardrails_internal_uri /_ngf-internal-guardrails-test_route1_rule0;",
				"location /_ngf-internal-guardrails-test_route1_rule0 {",
				"internal;",
				"proxy_pass http://ext-svc.ns1.svc.cluster.local:9000/backend/v1/scans;",
				"inference_epp on;",
				"inference_epp_endpoint 10.96.0.60:80;",
				"proxy_pass http://$inference_endpoint",
			},
		},
		{
			name: "multiple inference backends emit both guardrails and inference_epp on each proxy_pass location",
			conf: dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname: "example.com",
						Port:     8080,
						PathRules: []dataplane.PathRule{
							{
								Path:     "/inference",
								PathType: dataplane.PathTypePrefix,
								MatchRules: []dataplane.MatchRule{
									{
										Match:     dataplane.Match{},
										Inference: true,
										BackendGroup: dataplane.BackendGroup{
											Source:  types.NamespacedName{Namespace: "test", Name: "route1"},
											RuleIdx: 0,
											Backends: []dataplane.Backend{
												{
													UpstreamName: "test_primary_80",
													Valid:        true,
													Weight:       70,
													EndpointPickerConfig: &dataplane.EndpointPickerConfig{
														EndpointPickerRef: &inference.EndpointPickerRef{
															Name: inference.ObjectName("primary-epp"),
															Port: &inference.Port{Number: 80},
														},
														NsName:    "test",
														ClusterIP: "10.96.0.70",
													},
												},
												{
													UpstreamName: "test_secondary_80",
													Valid:        true,
													Weight:       30,
													EndpointPickerConfig: &dataplane.EndpointPickerConfig{
														EndpointPickerRef: &inference.EndpointPickerRef{
															Name: inference.ObjectName("secondary-epp"),
															Port: &inference.Port{Number: 80},
														},
														NsName:    "test",
														ClusterIP: "10.96.0.80",
													},
												},
											},
										},
										Guardrails: &dataplane.GuardrailsConfig{
											Enabled:      true,
											APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
											InternalPath: "/_ngf-internal-guardrails-test_route1_rule0",
										},
									},
								},
							},
						},
					},
				},
			},
			expPresent: []string{
				"guardrails_filter on;",
				"guardrails_internal_uri /_ngf-internal-guardrails-test_route1_rule0;",
				"location /_ngf-internal-guardrails-test_route1_rule0 {",
				"internal;",
				"proxy_pass http://ext-svc.ns1.svc.cluster.local:9000/backend/v1/scans;",
				"inference_epp on;",
				"inference_epp_endpoint 10.96.0.70:80;",
				"inference_epp_endpoint 10.96.0.80:80;",
				"proxy_pass http://$inference_endpoint$request_uri",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gen := GeneratorImpl{}
			var upstreams []http.Upstream
			results := gen.executeServers(test.conf, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, upstreams)

			var httpData string
			for _, res := range results {
				if res.dest == httpConfigFile {
					httpData = string(res.data)
					break
				}
			}

			for _, sub := range test.expPresent {
				g.Expect(httpData).To(ContainSubstring(sub))
			}
			for _, absent := range test.expAbsent {
				g.Expect(httpData).NotTo(ContainSubstring(absent))
			}
		})
	}
}

func TestUpdateLocationExternalAuthFilter(t *testing.T) {
	t.Parallel()

	baseLocation := http.Location{
		Path: "/coffee",
		Type: http.ExternalLocationType,
	}

	tests := []struct {
		filter   *dataplane.HTTPExternalAuthFilter
		name     string
		expected http.Location
	}{
		{
			name:     "nil external auth filter returns location unchanged",
			filter:   nil,
			expected: baseLocation,
		},
		{
			name: "basic external auth filter without forwardBody",
			filter: &dataplane.HTTPExternalAuthFilter{
				UpstreamName:           "default_ext-auth_80",
				InternalPath:           "/_ngf-internal-ext-auth-default_route_rule0",
				PathPrefix:             "/auth",
				AllowedRequestHeaders:  []string{"X-Custom-Token"},
				AllowedResponseHeaders: []string{"X-Auth-Status"},
			},
			expected: http.Location{
				Path: "/coffee",
				Type: http.ExternalLocationType,
				AuthExternalRequest: &http.AuthExternalRequest{
					InternalPath:           "/_ngf-internal-ext-auth-default_route_rule0",
					UpstreamName:           "default_ext-auth_80",
					PathPrefix:             "/auth",
					AllowedRequestHeaders:  []string{"X-Custom-Token"},
					AllowedResponseHeaders: []string{"X-Auth-Status"},
				},
			},
		},
		{
			name: "external auth filter with forwardBody sets ClientMaxBodySize",
			filter: &dataplane.HTTPExternalAuthFilter{
				UpstreamName: "default_ext-auth_80",
				InternalPath: "/_ngf-internal-ext-auth-default_route_rule0",
				ForwardBody:  true,
				MaxBodySize:  512,
			},
			expected: http.Location{
				Path: "/coffee",
				Type: http.ExternalLocationType,
				AuthExternalRequest: &http.AuthExternalRequest{
					InternalPath: "/_ngf-internal-ext-auth-default_route_rule0",
					UpstreamName: "default_ext-auth_80",
					ForwardBody:  true,
				},
				ClientMaxBodySize: 512,
			},
		},
		{
			name: "external auth filter with BackendTLSPolicy sets ProxySSLVerify",
			filter: &dataplane.HTTPExternalAuthFilter{
				UpstreamName: "default_ext-auth_80",
				InternalPath: "/_ngf-internal-ext-auth-default_route_rule0",
				VerifyTLS: &dataplane.VerifyTLS{
					Hostname:   "auth.example.com",
					RootCAPath: "/etc/ssl/certs/ca-certificates.crt",
				},
			},
			expected: http.Location{
				Path: "/coffee",
				Type: http.ExternalLocationType,
				AuthExternalRequest: &http.AuthExternalRequest{
					InternalPath: "/_ngf-internal-ext-auth-default_route_rule0",
					UpstreamName: "default_ext-auth_80",
					ProxySSLVerify: &http.ProxySSLVerify{
						Name:               "auth.example.com",
						TrustedCertificate: "/etc/ssl/certs/ca-certificates.crt",
					},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := updateLocationExternalAuthFilter(baseLocation, test.filter)
			g.Expect(result).To(Equal(test.expected))
		})
	}
}

//nolint:gosec
func TestExtractExternalAuthInternalLocations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		locations []http.Location
		expected  []http.Location
	}{
		{
			name: "no locations with external auth returns empty",
			locations: []http.Location{
				{Path: "/coffee", Type: http.ExternalLocationType},
			},
			expected: nil,
		},
		{
			name: "generates internal location for external auth with body forwarding off",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					AuthExternalRequest: &http.AuthExternalRequest{
						InternalPath:          "/_ngf-internal-ext-auth-default_route_rule0",
						UpstreamName:          "default_ext-auth_80",
						PathPrefix:            "/check",
						AllowedRequestHeaders: []string{"X-Custom-Token"},
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-ext-auth-default_route_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "http://default_ext-auth_80/check",
					ProxySetHeaders: []http.Header{
						{Name: "Host", Value: "$gw_api_compliant_host"},
						{Name: "Path", Value: "$request_uri"},
						{Name: "Method", Value: "$request_method"},
						{Name: "Authorization", Value: "$http_authorization"},
						{Name: "X-Custom-Token", Value: "$http_x_custom_token"},
					},
					ProxyPassRequestBody:    "off",
					ProxyPassRequestHeaders: "off",
				},
			},
		},
		{
			name: "generates internal location with body forwarding on",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					AuthExternalRequest: &http.AuthExternalRequest{
						InternalPath: "/_ngf-internal-ext-auth-default_route_rule0",
						UpstreamName: "default_ext-auth_80",
						ForwardBody:  true,
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-ext-auth-default_route_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "http://default_ext-auth_80",
					ProxySetHeaders: []http.Header{
						{Name: "Host", Value: "$gw_api_compliant_host"},
						{Name: "Path", Value: "$request_uri"},
						{Name: "Method", Value: "$request_method"},
						{Name: "Authorization", Value: "$http_authorization"},
					},
					ProxyPassRequestHeaders: "off",
				},
			},
		},
		{
			name: "generates https internal location when ProxySSLVerify is set",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					AuthExternalRequest: &http.AuthExternalRequest{
						InternalPath: "/_ngf-internal-ext-auth-default_route_rule0",
						UpstreamName: "default_ext-auth_443",
						ProxySSLVerify: &http.ProxySSLVerify{
							Name:               "auth.example.com",
							TrustedCertificate: "/etc/nginx/certs/ca.crt",
						},
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-ext-auth-default_route_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "https://default_ext-auth_443",
					ProxySetHeaders: []http.Header{
						{Name: "Host", Value: "$gw_api_compliant_host"},
						{Name: "Path", Value: "$request_uri"},
						{Name: "Method", Value: "$request_method"},
						{Name: "Authorization", Value: "$http_authorization"},
					},
					ProxyPassRequestBody:    "off",
					ProxyPassRequestHeaders: "off",
					ProxySSLVerify: &http.ProxySSLVerify{
						Name:               "auth.example.com",
						TrustedCertificate: "/etc/nginx/certs/ca.crt",
					},
				},
			},
		},
		{
			name: "deduplicates internal locations with same path",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					AuthExternalRequest: &http.AuthExternalRequest{
						InternalPath: "/_ngf-internal-ext-auth-default_route_rule0",
						UpstreamName: "default_ext-auth_80",
					},
				},
				{
					Path: "/tea",
					Type: http.ExternalLocationType,
					AuthExternalRequest: &http.AuthExternalRequest{
						InternalPath: "/_ngf-internal-ext-auth-default_route_rule0",
						UpstreamName: "default_ext-auth_80",
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-ext-auth-default_route_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "http://default_ext-auth_80",
					ProxySetHeaders: []http.Header{
						{Name: "Host", Value: "$gw_api_compliant_host"},
						{Name: "Path", Value: "$request_uri"},
						{Name: "Method", Value: "$request_method"},
						{Name: "Authorization", Value: "$http_authorization"},
					},
					ProxyPassRequestBody:    "off",
					ProxyPassRequestHeaders: "off",
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := extractExternalAuthInternalLocations(test.locations)
			g.Expect(result).To(Equal(test.expected))
		})
	}
}

func TestAllValidBackendsAreH2C(t *testing.T) {
	t.Parallel()

	h2c := graph.AppProtocolTypeH2C

	tests := []struct {
		name     string
		backends []dataplane.Backend
		expected bool
	}{
		{
			name:     "empty list – returns false",
			backends: []dataplane.Backend{},
			expected: false,
		},
		{
			name: "no valid backends – returns false",
			backends: []dataplane.Backend{
				{Valid: false, AppProtocol: h2c},
			},
			expected: false,
		},
		{
			name: "single h2c valid backend – returns true",
			backends: []dataplane.Backend{
				{Valid: true, AppProtocol: h2c},
			},
			expected: true,
		},
		{
			name: "all valid backends h2c – returns true",
			backends: []dataplane.Backend{
				{Valid: true, AppProtocol: h2c},
				{Valid: true, AppProtocol: h2c},
			},
			expected: true,
		},
		{
			name: "mixed h2c and non-h2c valid backends – returns false",
			backends: []dataplane.Backend{
				{Valid: true, AppProtocol: h2c},
				{Valid: true, AppProtocol: ""},
			},
			expected: false,
		},
		{
			name: "h2c valid + non-h2c invalid – still true (invalid ignored)",
			backends: []dataplane.Backend{
				{Valid: true, AppProtocol: h2c},
				{Valid: false, AppProtocol: ""},
			},
			expected: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(allValidBackendsAreH2C(tc.backends)).To(Equal(tc.expected))
		})
	}
}

// TestExecuteServers_ProxyHTTPVersion verifies end-to-end that proxy_http_version is
// rendered correctly in the generated NGINX config.
func TestExecuteServers_ProxyHTTPVersion(t *testing.T) {
	t.Parallel()

	makeBackend := func(appProtocol string, valid bool) dataplane.Backend {
		return dataplane.Backend{
			UpstreamName: "test_backend_80",
			Valid:        valid,
			Weight:       1,
			AppProtocol:  appProtocol,
		}
	}

	makePathRule := func(backends []dataplane.Backend, pols []policies.Policy) dataplane.PathRule {
		return dataplane.PathRule{
			Path:     "/app",
			PathType: dataplane.PathTypePrefix,
			MatchRules: []dataplane.MatchRule{
				{
					Match: dataplane.Match{},
					BackendGroup: dataplane.BackendGroup{
						Source:   types.NamespacedName{Namespace: "default", Name: "route1"},
						RuleIdx:  0,
						Backends: backends,
					},
				},
			},
			Policies: pols,
		}
	}

	tests := []struct {
		name           string
		expPresent     string
		expAbsent      string
		serverPolicies []policies.Policy
		pathRule       dataplane.PathRule
	}{
		{
			// NGINX's own default is 1.1 – the directive must be omitted entirely.
			name:      "no h2c backends – directive omitted (NGINX default)",
			pathRule:  makePathRule([]dataplane.Backend{makeBackend("", true)}, nil),
			expAbsent: "proxy_http_version",
		},
		{
			name:       "all backends h2c – emits version 2",
			pathRule:   makePathRule([]dataplane.Backend{makeBackend(graph.AppProtocolTypeH2C, true)}, nil),
			expPresent: "proxy_http_version 2;",
		},
		{
			// Mixed h2c/non-h2c falls back to NGINX default – directive omitted.
			name: "mixed backends – directive omitted (fallback to NGINX default)",
			pathRule: makePathRule([]dataplane.Backend{
				makeBackend(graph.AppProtocolTypeH2C, true),
				makeBackend("", true),
			}, nil),
			expAbsent: "proxy_http_version",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			conf := dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{
					{
						Hostname:  "http.example.com",
						Port:      8080,
						PathRules: []dataplane.PathRule{tc.pathRule},
						Policies:  tc.serverPolicies,
					},
				},
				BaseHTTPConfig: dataplane.BaseHTTPConfig{},
			}
			gen := GeneratorImpl{}
			var upstreams []http.Upstream
			results := gen.executeServers(conf, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, upstreams)

			var serverConf string
			for _, res := range results {
				if res.dest == httpConfigFile {
					serverConf = string(res.data)
					break
				}
			}

			g.Expect(serverConf).NotTo(BeEmpty())
			if tc.expPresent != "" {
				g.Expect(serverConf).To(ContainSubstring(tc.expPresent))
			}
			if tc.expAbsent != "" {
				g.Expect(serverConf).NotTo(ContainSubstring(tc.expAbsent))
			}
		})
	}
}

// TestUpdateLocationProxySettings_Headers verifies that the correct proxy_set_header directives
// are included or omitted depending on the backend protocol:
//   - h2c backends (proxy_http_version 2): Upgrade and Connection headers must be omitted
//   - plain HTTP backends: Upgrade and Connection headers must be present
//   - gRPC backends: Authority header present; Upgrade and Connection omitted
func TestUpdateLocationProxySettings_Headers(t *testing.T) {
	t.Parallel()

	h2cBackend := dataplane.Backend{
		UpstreamName: "test_h2c_80",
		Valid:        true,
		Weight:       1,
		AppProtocol:  graph.AppProtocolTypeH2C,
	}
	normalBackend := dataplane.Backend{
		UpstreamName: "test_normal_80",
		Valid:        true,
		Weight:       1,
	}

	makeMatchRule := func(backends ...dataplane.Backend) dataplane.MatchRule {
		return dataplane.MatchRule{
			Match: dataplane.Match{},
			BackendGroup: dataplane.BackendGroup{
				Source:   types.NamespacedName{Namespace: "default", Name: "route1"},
				RuleIdx:  0,
				Backends: backends,
			},
		}
	}

	tests := []struct {
		name       string
		expHeaders []http.Header
		expAbsent  []string
		matchRule  dataplane.MatchRule
		grpc       bool
	}{
		{
			name:      "h2c backend – Upgrade and Connection headers omitted",
			matchRule: makeMatchRule(h2cBackend),
			expAbsent: []string{"Upgrade", "Connection"},
		},
		{
			name:      "non-h2c backend – Upgrade and Connection headers present",
			matchRule: makeMatchRule(normalBackend),
			expHeaders: []http.Header{
				{Name: "Upgrade", Value: "$http_upgrade"},
				{Name: "Connection", Value: "$connection_upgrade"},
			},
		},
		{
			name:      "gRPC backend – Authority header present, Upgrade and Connection omitted",
			matchRule: makeMatchRule(normalBackend),
			grpc:      true,
			expHeaders: []http.Header{
				{Name: "Authority", Value: "$gw_api_compliant_host"},
			},
			expAbsent: []string{"Upgrade", "Connection"},
		},
		{
			name:      "mixed h2c and non-h2c – falls back to HTTP/1.1, Upgrade and Connection present",
			matchRule: makeMatchRule(h2cBackend, normalBackend),
			expHeaders: []http.Header{
				{Name: "Upgrade", Value: "$http_upgrade"},
				{Name: "Connection", Value: "$connection_upgrade"},
			},
		},
		{
			name:      "non-guardrails location – Accept-Encoding not stripped",
			matchRule: makeMatchRule(normalBackend),
			expAbsent: []string{"Accept-Encoding"},
		},
		{
			name: "guardrails enabled – Accept-Encoding stripped (empty value)",
			matchRule: func() dataplane.MatchRule {
				mr := makeMatchRule(normalBackend)
				mr.Guardrails = &dataplane.GuardrailsConfig{
					Enabled:      true,
					APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
					InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
				}
				return mr
			}(),
			expHeaders: []http.Header{
				{Name: "Accept-Encoding", Value: ""},
			},
		},
		{
			name: "guardrails disabled – Accept-Encoding not stripped",
			matchRule: func() dataplane.MatchRule {
				mr := makeMatchRule(normalBackend)
				mr.Guardrails = &dataplane.GuardrailsConfig{Enabled: false}
				return mr
			}(),
			expAbsent: []string{"Accept-Encoding"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			loc := updateLocationProxySettings(
				http.Location{},
				tc.matchRule,
				tc.grpc,
				false, // inferenceBackend
				alwaysFalseKeepAliveChecker,
				nil, // disableBaseProxySetHeaders
			)

			headersByName := make(map[string]string, len(loc.ProxySetHeaders))
			for _, h := range loc.ProxySetHeaders {
				headersByName[h.Name] = h.Value
			}

			for _, h := range tc.expHeaders {
				g.Expect(headersByName).To(HaveKeyWithValue(h.Name, h.Value))
			}
			for _, name := range tc.expAbsent {
				g.Expect(headersByName).NotTo(HaveKey(name))
			}
		})
	}
}

//nolint:gosec // Tests with mock APIURL and APITokenFile
func TestUpdateLocationGuardrails(t *testing.T) {
	t.Parallel()

	baseLocation := http.Location{
		Path: "/",
		Type: http.ExternalLocationType,
	}

	tests := []struct {
		guardrails *dataplane.GuardrailsConfig
		name       string
		expected   http.Location
	}{
		{
			name:       "nil guardrails config",
			guardrails: nil,
			expected:   baseLocation,
		},
		{
			name: "guardrails with token file",
			guardrails: &dataplane.GuardrailsConfig{
				Enabled:            true,
				APIURL:             "http://ext-svc.ns1.svc.cluster.local:9000",
				InternalPath:       "/_ngf-internal-guardrails-ns1_route1_rule0",
				APITokenAuthFileID: dataplane.GenerateGuardrailsTokenFileID("ns1", "token-secret"),
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				Guardrails: &http.GuardrailsConfig{
					Enabled:      true,
					APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
					APITokenFile: "/etc/nginx/secrets/guardrails_token_ns1_token-secret",
					InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
				},
			},
		},
		{
			name: "guardrails without token file",
			guardrails: &dataplane.GuardrailsConfig{
				Enabled:      true,
				APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
				InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
			},
			expected: http.Location{
				Path: "/",
				Type: http.ExternalLocationType,
				Guardrails: &http.GuardrailsConfig{
					Enabled:      true,
					APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
					InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := updateLocationGuardrails(baseLocation, test.guardrails)
			g.Expect(result).To(Equal(test.expected))
		})
	}
}

//nolint:gosec // Tests with mock APIURLs and other locations, not real credentials.
func TestExtractGuardrailsInternalLocations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		locations []http.Location
		expected  []http.Location
	}{
		{
			name: "no guardrails locations",
			locations: []http.Location{
				{Path: "/", Type: http.ExternalLocationType},
			},
			expected: nil,
		},
		{
			name: "guardrails without internal path is skipped",
			locations: []http.Location{
				{
					Path: "/",
					Type: http.ExternalLocationType,
					Guardrails: &http.GuardrailsConfig{
						Enabled: true,
						APIURL:  "http://ext-svc.ns1.svc.cluster.local:9000",
					},
				},
			},
			expected: nil,
		},
		{
			name: "single guardrails location",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					Guardrails: &http.GuardrailsConfig{
						Enabled:      true,
						APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
						InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-guardrails-ns1_route1_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "http://ext-svc.ns1.svc.cluster.local:9000/backend/v1/scans",
				},
			},
		},
		{
			name: "trailing slash in APIURL is trimmed",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					Guardrails: &http.GuardrailsConfig{
						Enabled:      true,
						APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000/",
						InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-guardrails-ns1_route1_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "http://ext-svc.ns1.svc.cluster.local:9000/backend/v1/scans",
				},
			},
		},
		{
			// An https (ExternalName) backend always uses the variable proxy_pass for per-request
			// re-resolution. A DNS resolver is guaranteed to be present here: an ExternalName
			// guardrails backend without a resolver is rejected during policy resolution and never
			// reaches config generation. VerifyTLS is nil for every ExternalName backend, including
			// when a BackendTLSPolicy targets its Service (that policy is ignored in the dataplane
			// layer), so an external backend can never fall into the fixed-proxy_pass in-cluster path.
			name: "https backend uses variable proxy_pass for per-request resolution",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					Guardrails: &http.GuardrailsConfig{
						Enabled:      true,
						APIURL:       "https://guardrails.example.com:443",
						InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-guardrails-ns1_route1_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "https://$guardrails_backend/backend/v1/scans",
					ProxySSLVerify: &http.ProxySSLVerify{
						Name:               "guardrails.example.com",
						TrustedCertificate: dataplane.AlpineSSLRootCAPath,
					},
					GuardrailsProxyPassVar: "guardrails.example.com:443",
					ProxySetHeaders:        []http.Header{{Name: "Host", Value: "guardrails.example.com:443"}},
				},
			},
		},
		{
			// A non-default backend port must be carried in the Host header so it
			// matches the proxy_pass authority; an edge validating the full
			// authority would otherwise reject the scan and fail traffic closed.
			// proxy_ssl_name stays the bare hostname (no port) for TLS verification.
			name: "https backend with non-default port keeps port in Host",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					Guardrails: &http.GuardrailsConfig{
						Enabled:      true,
						APIURL:       "https://guardrails.example.com:8443",
						InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-guardrails-ns1_route1_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "https://$guardrails_backend/backend/v1/scans",
					ProxySSLVerify: &http.ProxySSLVerify{
						Name:               "guardrails.example.com",
						TrustedCertificate: dataplane.AlpineSSLRootCAPath,
					},
					GuardrailsProxyPassVar: "guardrails.example.com:8443",
					ProxySetHeaders:        []http.Header{{Name: "Host", Value: "guardrails.example.com:8443"}},
				},
			},
		},
		{
			// An in-cluster (ClusterIP) https backend fronted by a BackendTLSPolicy uses a fixed
			// proxy_pass (stable cluster DNS name, no resolver needed) and verifies against the
			// policy's CA bundle and hostname, which also drives SNI and the Host header.
			name: "https ClusterIP backend with BackendTLSPolicy uses fixed proxy_pass and CA bundle",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					Guardrails: &http.GuardrailsConfig{
						Enabled:      true,
						APIURL:       "https://ext-svc.ns1.svc.cluster.local:9000",
						InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
						VerifyTLS: &http.ProxySSLVerify{
							Name:               "guardrails.internal",
							TrustedCertificate: "/etc/nginx/secrets/ns1-ca.crt",
						},
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-guardrails-ns1_route1_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "https://ext-svc.ns1.svc.cluster.local:9000/backend/v1/scans",
					ProxySSLVerify: &http.ProxySSLVerify{
						Name:               "guardrails.internal",
						TrustedCertificate: "/etc/nginx/secrets/ns1-ca.crt",
					},
					ProxySetHeaders: []http.Header{{Name: "Host", Value: "guardrails.internal"}},
				},
			},
		},
		{
			// A BackendTLSPolicy with no CA cert ref verifies against the system trust store
			// (RootCAPath) while still using a fixed proxy_pass for the in-cluster backend.
			name: "https ClusterIP backend with BackendTLSPolicy system store falls back to APIURL hostname",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					Guardrails: &http.GuardrailsConfig{
						Enabled:      true,
						APIURL:       "https://ext-svc.ns1.svc.cluster.local:9000",
						InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
						VerifyTLS: &http.ProxySSLVerify{
							TrustedCertificate: dataplane.AlpineSSLRootCAPath,
						},
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-guardrails-ns1_route1_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "https://ext-svc.ns1.svc.cluster.local:9000/backend/v1/scans",
					ProxySSLVerify: &http.ProxySSLVerify{
						Name:               "ext-svc.ns1.svc.cluster.local",
						TrustedCertificate: dataplane.AlpineSSLRootCAPath,
					},
					ProxySetHeaders: []http.Header{{Name: "Host", Value: "ext-svc.ns1.svc.cluster.local"}},
				},
			},
		},
		{
			name: "http backend uses literal proxy_pass",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					Guardrails: &http.GuardrailsConfig{
						Enabled:      true,
						APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
						InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-guardrails-ns1_route1_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "http://ext-svc.ns1.svc.cluster.local:9000/backend/v1/scans",
				},
			},
		},
		{
			// An in-cluster http backend needs no backend TLS verification.
			name: "http backend leaves ProxySSLVerify nil",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					Guardrails: &http.GuardrailsConfig{
						Enabled:      true,
						APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
						InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-guardrails-ns1_route1_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "http://ext-svc.ns1.svc.cluster.local:9000/backend/v1/scans",
				},
			},
		},
		{
			name: "deduplicates internal locations with same path",
			locations: []http.Location{
				{
					Path: "/coffee",
					Type: http.ExternalLocationType,
					Guardrails: &http.GuardrailsConfig{
						Enabled:      true,
						APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
						InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
					},
				},
				{
					Path: "/tea",
					Type: http.ExternalLocationType,
					Guardrails: &http.GuardrailsConfig{
						Enabled:      true,
						APIURL:       "http://ext-svc.ns1.svc.cluster.local:9000",
						InternalPath: "/_ngf-internal-guardrails-ns1_route1_rule0",
					},
				},
			},
			expected: []http.Location{
				{
					Path:      "/_ngf-internal-guardrails-ns1_route1_rule0",
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: "http://ext-svc.ns1.svc.cluster.local:9000/backend/v1/scans",
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := extractGuardrailsInternalLocations(test.locations)
			g.Expect(result).To(Equal(test.expected))
		})
	}
}

func TestExecuteServers_InternalLocationCaching(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	cachingInclude := shared.Include{
		Name:    "ProxySettingsPolicy_default_cache.conf",
		Content: []byte("proxy_cache nginx_gateway_cache;"),
	}

	serverConfig := http.ServerConfig{
		Servers: []http.Server{
			{
				ServerName: "example.com",
				Listen:     "80",
				Locations: []http.Location{
					{ //nolint:gosec // path is an NGINX location, not a credential
						Path:      "/_ngf-internal-rule0-route0",
						Type:      http.InternalLocationType,
						ProxyPass: "http://backend",
						Includes:  []shared.Include{cachingInclude},
					},
					{ //nolint:gosec // path is an NGINX location, not a credential
						Path:      "/_ngf-internal-ext-auth-default_route_rule0",
						Type:      http.AuxiliaryInternalLocationType,
						ProxyPass: "http://ext-auth",
					},
					{ //nolint:gosec // path is an NGINX location, not a credential
						Path:              "= /_ngf-internal-mirror-route0",
						Type:              http.InternalLocationType,
						ProxyPass:         "http://mirror",
						DisableProxyCache: true,
					},
				},
			},
		},
	}

	rendered := string(helpers.MustExecuteTemplate(serversTemplate, serverConfig))

	appLoc := locationBlock(rendered, "/_ngf-internal-rule0-route0")
	g.Expect(appLoc).To(ContainSubstring("internal;"))
	g.Expect(appLoc).To(ContainSubstring("include " + cachingInclude.Name + ";"))
	g.Expect(appLoc).NotTo(ContainSubstring("proxy_cache off;"))

	auxLoc := locationBlock(rendered, "/_ngf-internal-ext-auth-default_route_rule0")
	g.Expect(auxLoc).To(ContainSubstring("internal;"))
	g.Expect(auxLoc).To(ContainSubstring("proxy_cache off;"))

	mirrorLoc := locationBlock(rendered, "= /_ngf-internal-mirror-route0")
	g.Expect(mirrorLoc).To(ContainSubstring("internal;"))
	g.Expect(mirrorLoc).To(ContainSubstring("proxy_cache off;"))
}

// locationBlock returns the rendered text of the location block for the given path, up to the next
// location block (or end of config). It lets assertions target a single location's directives.
func locationBlock(rendered, path string) string {
	start := strings.Index(rendered, "location "+path+" {")
	if start == -1 {
		return ""
	}
	rest := rendered[start+len("location "+path+" {"):]
	if next := strings.Index(rest, "\n    location "); next != -1 {
		return rest[:next]
	}
	return rest
}

// serverBlock returns the rendered text of the server block with the given server_name, up to the next
// top-level server block (or end of config). It lets assertions target a single server's directives.
func serverBlock(rendered, serverName string) string {
	for _, block := range strings.Split(rendered, "\nserver {") {
		if strings.Contains(block, "server_name "+serverName+";") {
			return block
		}
	}
	return ""
}

// renderServers returns the rendered HTTP servers and the match variables of the configuration.
func renderServers(conf dataplane.Configuration) (rendered, matches string) {
	gen := GeneratorImpl{version: "1.2.3"}
	for _, res := range gen.executeServers(conf, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, nil) {
		switch res.dest {
		case httpConfigFile:
			rendered = string(res.data)
		case httpMatchVarsFile:
			matches = string(res.data)
		}
	}

	return rendered, matches
}

func renderServersWithProxySettings(conf dataplane.Configuration) string {
	gen := GeneratorImpl{version: "1.2.3"}
	var rendered string
	includes := make(map[string]string)
	generator := proxysettings.NewGenerator(false, "zone")
	for _, res := range gen.executeServers(conf, generator, alwaysFalseKeepAliveChecker, nil) {
		switch {
		case res.dest == httpConfigFile:
			rendered = string(res.data)
		case strings.HasPrefix(res.dest, includesFolder):
			includes[res.dest] = string(res.data)
		}
	}

	for name, content := range includes {
		rendered = strings.ReplaceAll(rendered, "include "+name+";", content)
	}

	return rendered
}

func TestExecuteServers_MCP(t *testing.T) {
	t.Parallel()

	credentialSecret := types.NamespacedName{Namespace: "test", Name: "token"}
	credentialVar := mcpCredentialVar(credentialSecret)
	transportChecks := []string{
		"if ($request_method != POST) {\n            return 405;",
		`if ($http_mcp_method = "") {` + "\n            return 400;",
		`if ($http_mcp_protocol_version != "` + mcpProtocolVersion + `") {` + "\n            return 400;",
		"proxy_buffering off;",
		"proxy_read_timeout 1h;",
		// Caching is not supported for MCP, so a Gateway-level cache is not inherited.
		"proxy_cache off;",
		// An internal redirect keeps $mcp_member, so the redirected location could read the member's credential.
		"proxy_ignore_headers X-Accel-Redirect;",
	}
	group := dataplane.BackendGroup{
		Source:    types.NamespacedName{Namespace: "test", Name: "mcp"},
		RouteType: graph.RouteTypeMCP,
		Backends:  []dataplane.Backend{{UpstreamName: "test_backend_80", Valid: true, Weight: 1}},
	}
	memberPath := func(idx int, suffix string) string { return createInternalMCPMemberPath(group.Name(), idx, suffix) }

	pspWith := func(spec ngfAPIv1alpha1.ProxySettingsPolicySpec) []policies.Policy {
		return []policies.Policy{&ngfAPIv1alpha1.ProxySettingsPolicy{
			ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "psp"},
			Spec:       spec,
		}}
	}

	tests := []struct {
		mcp        *dataplane.MCPSettings
		locations  map[string]OmegaMatcher
		name       string
		backends   []dataplane.Backend
		policies   []policies.Policy
		expPresent []string
		expAbsent  []string
	}{
		{
			name: "MCP route with a credential",
			mcp: &dataplane.MCPSettings{Members: []dataplane.MCPMember{{
				CredentialFileID: dataplane.GenerateMCPCredentialFileID("test", "token"),
				CredentialSecret: credentialSecret,
			}}},
			expPresent: append([]string{
				"proxy_set_header Authorization $" + credentialVar + ";",
				`set $mcp_member "test/token";`,
				"rewrite ^ /member break;",
				"proxy_pass http://test_backend_80;",
			}, transportChecks...),
			// The token is held by a map variable, so nothing in the location can carry it, and the credential file
			// is never included in the location, where the NGINX agent would parse and log it.
			expAbsent: []string{"Bearer", "include", `Authorization ""`},
		},
		{
			name:       "MCP route without a credential",
			mcp:        &dataplane.MCPSettings{},
			expPresent: append([]string{`proxy_set_header Authorization "";`}, transportChecks...),
			expAbsent:  []string{"include", "$mcp_cred_", "mcp_member", "mcp_aggregator"},
		},
		{
			name: "MCP route with multiple members",
			mcp: &dataplane.MCPSettings{Generation: "gen", Members: []dataplane.MCPMember{
				{
					Prefix:           "a",
					Path:             "/a",
					CredentialFileID: dataplane.GenerateMCPCredentialFileID("test", "token"),
					CredentialSecret: credentialSecret,
				},
				{Prefix: "b", Path: "/b"},
			}},
			backends: []dataplane.Backend{
				{UpstreamName: "a_80", Valid: true, Weight: 1},
				{UpstreamName: "b_80", Valid: true, Weight: 1},
			},
			locations: map[string]OmegaMatcher{
				"= /mcp": And(
					ContainSubstring(transportChecks[0]),
					ContainSubstring(transportChecks[1]),
					ContainSubstring(transportChecks[2]),
					ContainSubstring("client_body_buffer_size 1m;"),
					ContainSubstring("mcp_aggregator_generation gen;"),
					ContainSubstring("mcp_aggregator_server_version 1.2.3;"),
					ContainSubstring("mcp_aggregator_member a "+memberPath(0, "list")+" "+memberPath(0, "call")+";"),
					ContainSubstring("mcp_aggregator_member b "+memberPath(1, "list")+" "+memberPath(1, "call")+";"),
					Not(ContainSubstring("proxy_")),
					Not(ContainSubstring("rewrite")),
					Not(ContainSubstring("Authorization")),
					Not(ContainSubstring("mcp_member")),
				),
				memberPath(0, "list"): And(
					ContainSubstring("internal;"),
					ContainSubstring(`set $mcp_member "test/token";`),
					ContainSubstring("proxy_set_header Authorization $"+credentialVar+";"),
					ContainSubstring("rewrite ^ /a break;"),
					ContainSubstring(`proxy_set_header Accept-Encoding "";`),
					ContainSubstring("proxy_buffering off;"),
					ContainSubstring("proxy_read_timeout "+mcpListTimeout+";"),
					ContainSubstring("proxy_connect_timeout "+mcpListTimeout+";"),
					ContainSubstring("proxy_send_timeout "+mcpListTimeout+";"),
					ContainSubstring("proxy_pass http://a_80;"),
					Not(ContainSubstring("return 40")),
				),
				memberPath(0, "call"): And(
					ContainSubstring("internal;"),
					ContainSubstring(`set $mcp_member "test/token";`),
					ContainSubstring("rewrite ^ /a break;"),
					ContainSubstring("proxy_read_timeout 1h;"),
					ContainSubstring("proxy_ignore_headers X-Accel-Redirect;"),
					ContainSubstring("proxy_pass http://a_80;"),
					Not(ContainSubstring("Accept-Encoding")),
					Not(ContainSubstring("proxy_connect_timeout")),
				),
				memberPath(1, "list"): And(
					ContainSubstring(`proxy_set_header Authorization "";`),
					ContainSubstring("rewrite ^ /b break;"),
					ContainSubstring("proxy_pass http://b_80;"),
					Not(ContainSubstring("mcp_member")),
				),
				memberPath(1, "call"): And(
					ContainSubstring(`proxy_set_header Authorization "";`),
					ContainSubstring("proxy_pass http://b_80;"),
				),
			},
			expAbsent: []string{"Bearer", "include", "$group_mcp"},
		},
		{
			name: "MCP members keep their own backend TLS settings and validity",
			mcp: &dataplane.MCPSettings{Generation: "gen", Members: []dataplane.MCPMember{
				{Prefix: "a", Path: "/a"}, {Prefix: "b", Path: "/b"}, {Prefix: "c", Path: "/c"},
			}},
			backends: []dataplane.Backend{
				{
					UpstreamName: "a_80", Valid: true, Weight: 1,
					VerifyTLS: &dataplane.VerifyTLS{Hostname: "a.example.com", RootCAPath: "/a.crt"},
				},
				{
					UpstreamName: "b_80", Valid: true, Weight: 1,
					VerifyTLS: &dataplane.VerifyTLS{Hostname: "b.example.com", RootCAPath: "/b.crt"},
				},
				{UpstreamName: "c_80", Valid: false, Weight: 1},
			},
			locations: func() map[string]OmegaMatcher {
				tls := func(upstream, host, cert string) OmegaMatcher {
					return And(
						ContainSubstring("proxy_pass https://"+upstream+";"),
						ContainSubstring("proxy_ssl_name "+host+";"),
						ContainSubstring("proxy_ssl_trusted_certificate "+cert+";"),
					)
				}
				locs := make(map[string]OmegaMatcher)
				for i, matcher := range []OmegaMatcher{
					And(tls("a_80", "a.example.com", "/a.crt"), Not(ContainSubstring("b.example.com"))),
					And(tls("b_80", "b.example.com", "/b.crt"), Not(ContainSubstring("a.example.com"))),
					And(ContainSubstring("proxy_pass http://"+invalidBackendRef+";"), Not(ContainSubstring("proxy_ssl"))),
				} {
					locs[memberPath(i, mcpListSuffix)] = matcher
					locs[memberPath(i, mcpCallSuffix)] = matcher
				}

				return locs
			}(),
		},
		{
			name: "MCP route with buffering set by a ProxySettingsPolicy",
			mcp:  &dataplane.MCPSettings{},
			policies: pspWith(ngfAPIv1alpha1.ProxySettingsPolicySpec{
				Buffering: &ngfAPIv1alpha1.ProxyBuffering{Disable: helpers.GetPointer(false)},
			}),
			expPresent: []string{
				"proxy_buffering on;", "proxy_read_timeout 1h;", "proxy_ignore_headers X-Accel-Redirect;",
			},
			expAbsent: []string{"proxy_buffering off;"},
		},
		{
			name: "MCP route with the read timeout set by a ProxySettingsPolicy",
			mcp:  &dataplane.MCPSettings{},
			policies: pspWith(ngfAPIv1alpha1.ProxySettingsPolicySpec{
				Timeout: &ngfAPIv1alpha1.ProxyTimeout{Read: helpers.GetPointer[ngfAPIv1alpha1.Duration]("30s")},
			}),
			expPresent: []string{
				"proxy_buffering off;", "proxy_read_timeout 30s;", "proxy_ignore_headers X-Accel-Redirect;",
			},
			expAbsent: []string{"proxy_read_timeout 1h;"},
		},
		{
			name: "MCP route with buffering and the read timeout set by a ProxySettingsPolicy",
			mcp:  &dataplane.MCPSettings{},
			policies: pspWith(ngfAPIv1alpha1.ProxySettingsPolicySpec{
				Buffering: &ngfAPIv1alpha1.ProxyBuffering{Disable: helpers.GetPointer(true)},
				Timeout:   &ngfAPIv1alpha1.ProxyTimeout{Read: helpers.GetPointer[ngfAPIv1alpha1.Duration]("30s")},
			}),
			expPresent: []string{
				"return 405;", `proxy_set_header Authorization "";`, "proxy_ignore_headers X-Accel-Redirect;",
				"proxy_buffering off;", "proxy_read_timeout 30s;",
			},
			expAbsent: []string{"proxy_read_timeout 1h;", "MCPProxyDefaults"},
		},
		{
			// The ProxySettingsPolicy applies to the call locations only. The timeouts of the list locations are tied
			// to the aggregator's list deadline.
			name: "MCP route with multiple members and a ProxySettingsPolicy",
			mcp: &dataplane.MCPSettings{Generation: "gen", Members: []dataplane.MCPMember{
				{Prefix: "a", Path: "/a"}, {Prefix: "b", Path: "/b"},
			}},
			backends: []dataplane.Backend{
				{UpstreamName: "a_80", Valid: true, Weight: 1},
				{UpstreamName: "b_80", Valid: true, Weight: 1},
			},
			policies: pspWith(ngfAPIv1alpha1.ProxySettingsPolicySpec{
				Buffering: &ngfAPIv1alpha1.ProxyBuffering{Disable: helpers.GetPointer(false)},
				Timeout: &ngfAPIv1alpha1.ProxyTimeout{
					Connect: helpers.GetPointer[ngfAPIv1alpha1.Duration]("5s"),
					Read:    helpers.GetPointer[ngfAPIv1alpha1.Duration]("30s"),
					Send:    helpers.GetPointer[ngfAPIv1alpha1.Duration]("7s"),
				},
				Caching: &ngfAPIv1alpha1.ProxyCache{Enable: helpers.GetPointer(true)},
			}),
			locations: map[string]OmegaMatcher{
				"= /mcp": And(
					ContainSubstring("mcp_aggregator_generation gen;"),
					Not(ContainSubstring("proxy_cache zone;")),
					Not(ContainSubstring("proxy_buffering off;")),
					Not(ContainSubstring("proxy_read_timeout 1h;")),
				),
				memberPath(0, "call"): And(
					directiveOnce("proxy_buffering on;"),
					directiveOnce("proxy_connect_timeout 5s;"),
					directiveOnce("proxy_read_timeout 30s;"),
					directiveOnce("proxy_send_timeout 7s;"),
					ContainSubstring("proxy_cache off;"),
					Not(ContainSubstring("proxy_cache zone;")),
					Not(ContainSubstring("proxy_buffering off;")),
					Not(ContainSubstring("proxy_read_timeout 1h;")),
				),
				memberPath(1, "list"): And(
					directiveOnce("proxy_buffering off;"),
					directiveOnce("proxy_connect_timeout "+mcpListTimeout+";"),
					directiveOnce("proxy_read_timeout "+mcpListTimeout+";"),
					directiveOnce("proxy_send_timeout "+mcpListTimeout+";"),
					ContainSubstring("proxy_cache off;"),
					Not(ContainSubstring("proxy_buffering on;")),
					Not(ContainSubstring("proxy_cache zone;")),
				),
			},
		},
		{
			name: "route that is not an MCP route",
			expAbsent: []string{
				"return 405;", "$http_mcp_method", "proxy_buffering off;", "proxy_read_timeout", "Authorization",
				"mcp_member", "X-Accel-Redirect", "mcp_aggregator", "proxy_cache off;",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			backendGroup := group
			if test.backends != nil {
				backendGroup.Backends = test.backends
			}

			rendered := renderServersWithProxySettings(dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{{
					Hostname: "mcp.example.com",
					Port:     8080,
					PathRules: []dataplane.PathRule{{
						Path:     "/mcp",
						PathType: dataplane.PathTypeExact,
						Policies: test.policies,
						MatchRules: []dataplane.MatchRule{{
							MCP:          test.mcp,
							BackendGroup: backendGroup,
							Filters: dataplane.HTTPFilters{
								RequestURLRewrite: &dataplane.HTTPURLRewriteFilter{
									Path: &dataplane.HTTPPathModifier{Type: dataplane.ReplaceFullPath, Replacement: "/member"},
								},
							},
						}},
					}},
				}},
			})

			for _, s := range test.expPresent {
				g.Expect(rendered).To(ContainSubstring(s))
			}
			for _, s := range test.expAbsent {
				g.Expect(rendered).ToNot(ContainSubstring(s))
			}
			for path, matcher := range test.locations {
				g.Expect(locationBlock(rendered, path)).To(matcher, path)
			}

			// The member key is set before the rewrite, because "rewrite ... break" ends the rewrite directives.
			for _, loc := range []string{rendered, locationBlock(rendered, memberPath(0, "call"))} {
				if strings.Contains(loc, "set $mcp_member") {
					g.Expect(strings.Index(loc, "set $mcp_member")).
						To(BeNumerically("<", strings.Index(loc, " break;")))
				}
			}
		})
	}
}

// Route types that share a path keep their own protocol and, for MCP, their own transport checks.
func TestExecuteServers_RouteTypesOnSamePath(t *testing.T) {
	t.Parallel()

	group := func(name string) dataplane.BackendGroup {
		return dataplane.BackendGroup{
			Source: types.NamespacedName{Namespace: "test", Name: name},
			Backends: []dataplane.Backend{
				{UpstreamName: "test_" + name + "_80", Valid: true, Weight: 1},
			},
		}
	}
	inferenceGroup := group("pool")
	inferenceGroup.Backends[0].EndpointPickerConfig = &dataplane.EndpointPickerConfig{
		NsName:            "test",
		ClusterIP:         "10.96.0.10",
		EndpointPickerRef: &inference.EndpointPickerRef{Name: "epp", Port: &inference.Port{Number: 9002}},
	}

	tests := []struct {
		name         string
		otherLocPath string
		expOther     []string
		other        dataplane.MatchRule
	}{
		{
			name:         "MCPRoute and HTTPRoute",
			other:        dataplane.MatchRule{BackendGroup: group("http")},
			otherLocPath: "/_ngf-internal-rule0-route1",
			expOther:     []string{"proxy_pass http://test_http_80$request_uri;"},
		},
		{
			name:         "MCPRoute and GRPCRoute",
			other:        dataplane.MatchRule{GRPC: true, BackendGroup: group("grpc")},
			otherLocPath: "/_ngf-internal-rule0-route1",
			expOther:     []string{"grpc_pass grpc://test_grpc_80;"},
		},
		{
			name:         "MCPRoute and HTTPRoute with an InferencePool",
			other:        dataplane.MatchRule{Inference: true, BackendGroup: inferenceGroup},
			otherLocPath: fmt.Sprintf("/_ngf-internal-inference-%x-backend0", inferenceGroup.Name()),
			expOther:     []string{"inference_epp on;", "proxy_pass http://$inference_endpoint$request_uri;"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			mcpRule := dataplane.MatchRule{
				// The match the dataplane adds to MCP rules on a shared path.
				Match: dataplane.Match{Headers: []dataplane.HTTPHeaderMatch{
					{Name: "Mcp-Method", Value: ".+", Type: dataplane.MatchTypeRegularExpression},
					{Name: "MCP-Protocol-Version", Value: ".+", Type: dataplane.MatchTypeRegularExpression},
				}},
				MCP:          &dataplane.MCPSettings{},
				BackendGroup: group("mcp"),
			}
			rendered, matches := renderServers(dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{{
					Hostname: "cross.example.com",
					Port:     8080,
					PathRules: []dataplane.PathRule{{
						Path:       "/mcp",
						PathType:   dataplane.PathTypeExact,
						MatchRules: []dataplane.MatchRule{mcpRule, test.other},
					}},
				}},
			})

			// The matcher tries the MCP request match first, then falls back to the rule with no conditions.
			mcpIdx := strings.Index(
				matches,
				`"headers":["Mcp-Method:RegularExpression:.+","MCP-Protocol-Version:RegularExpression:.+"]`,
			)
			anyIdx := strings.Index(matches, `"any":true`)
			g.Expect(mcpIdx).To(BeNumerically(">=", 0))
			g.Expect(anyIdx).To(BeNumerically(">", mcpIdx))

			// The shared external location only redirects, so it carries no transport checks.
			g.Expect(locationBlock(rendered, "= /mcp")).ToNot(ContainSubstring("return 405;"))

			// Each location has its own protocol and the checks only exist for the MCP rule.
			mcpLoc := locationBlock(rendered, "/_ngf-internal-rule0-route0")
			g.Expect(mcpLoc).To(ContainSubstring("proxy_pass http://test_mcp_80$request_uri;"))
			g.Expect(mcpLoc).To(ContainSubstring("return 405;"))
			g.Expect(mcpLoc).ToNot(ContainSubstring("grpc_pass"))
			g.Expect(mcpLoc).ToNot(ContainSubstring("inference_"))

			otherLoc := locationBlock(rendered, test.otherLocPath)
			g.Expect(otherLoc).ToNot(ContainSubstring("return 405;"))
			g.Expect(otherLoc).ToNot(ContainSubstring("$http_mcp_method"))
			for _, s := range test.expOther {
				g.Expect(otherLoc).To(ContainSubstring(s))
			}
		})
	}
}

func TestExecuteServers_MCPAuthenticationFilter(t *testing.T) {
	t.Parallel()

	credentialSecret := types.NamespacedName{Namespace: "test", Name: "token"}
	credentialHeader := "proxy_set_header Authorization $" + mcpCredentialVar(credentialSecret) + ";"
	group := dataplane.BackendGroup{
		Source:   types.NamespacedName{Namespace: "test", Name: "mcp"},
		Backends: []dataplane.Backend{{UpstreamName: "test_backend_80", Valid: true, Weight: 1}},
	}
	basic := &dataplane.AuthenticationFilter{
		Basic: &dataplane.AuthBasic{SecretNamespace: "test", SecretName: "basic", Realm: "Restricted MCP"},
	}
	basicDirectives := []string{
		`auth_basic "Restricted MCP";`,
		"auth_basic_user_file " + generateAuthFileName(dataplane.GenerateAuthBasicFileID("test", "basic")) + ";",
	}
	claimHeaders := []dataplane.HTTPHeader{
		{Name: "authorization", Value: "$jwt_claim_token"},
		{Name: "X-User", Value: "$jwt_claim_sub"},
		{Name: "Authorization", Value: "$jwt_claim_other"},
	}

	render := func(matchRules ...dataplane.MatchRule) (string, string) {
		return renderServers(dataplane.Configuration{
			HTTPServers: []dataplane.VirtualServer{{
				Hostname: "mcp.example.com",
				Port:     8080,
				PathRules: []dataplane.PathRule{{
					Path:       "/mcp",
					PathType:   dataplane.PathTypeExact,
					MatchRules: matchRules,
				}},
			}},
		})
	}

	t.Run("Basic directives in the plain MCP location", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		rendered, _ := render(dataplane.MatchRule{
			MCP:          &dataplane.MCPSettings{},
			BackendGroup: group,
			Filters:      dataplane.HTTPFilters{AuthenticationFilter: basic},
		})

		loc := locationBlock(rendered, "= /mcp")
		for _, d := range basicDirectives {
			g.Expect(loc).To(ContainSubstring(d))
		}
		g.Expect(loc).To(ContainSubstring("return 405;"))
		// The transport checks come before the authentication directives.
		g.Expect(strings.Index(loc, "return 405;")).To(BeNumerically("<", strings.Index(loc, "auth_basic ")))
		g.Expect(strings.Index(loc, "return 400;")).To(BeNumerically("<", strings.Index(loc, "auth_basic ")))
	})

	t.Run("Basic directives only in the selected internal MCP location", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		headerMatch := dataplane.Match{Headers: []dataplane.HTTPHeaderMatch{
			{Name: "X-Tenant", Value: "a", Type: dataplane.MatchTypeExact},
		}}
		rendered, _ := render(
			dataplane.MatchRule{
				Match:        headerMatch,
				MCP:          &dataplane.MCPSettings{},
				BackendGroup: group,
				Filters:      dataplane.HTTPFilters{AuthenticationFilter: basic},
			},
			dataplane.MatchRule{MCP: &dataplane.MCPSettings{}, BackendGroup: group},
		)

		g.Expect(locationBlock(rendered, "/_ngf-internal-rule0-route0")).To(ContainSubstring("auth_basic "))
		g.Expect(locationBlock(rendered, "/_ngf-internal-rule0-route1")).ToNot(ContainSubstring("auth_basic"))
		g.Expect(locationBlock(rendered, "= /mcp")).ToNot(ContainSubstring("auth_basic"))
	})

	t.Run("credential and claim headers send exactly one Authorization", func(t *testing.T) {
		t.Parallel()

		jwt := &dataplane.AuthenticationFilter{JWT: &dataplane.AuthJWT{
			SecretNamespace: "test", SecretName: "jwt", Realm: "r",
			AuthRequireVariable: "$jwt_status", AuthZProxySetHeaders: claimHeaders,
		}}
		oidc := &dataplane.AuthenticationFilter{OIDC: &dataplane.AuthOIDC{
			Provider:             &dataplane.OIDCProvider{Name: "oidc"},
			AuthRequireVariable:  "$oidc_status",
			AuthZProxySetHeaders: claimHeaders,
		}}

		for name, filter := range map[string]*dataplane.AuthenticationFilter{"JWT": jwt, "OIDC": oidc} {
			for _, withCredential := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s credential=%t", name, withCredential), func(t *testing.T) {
					t.Parallel()
					g := NewWithT(t)

					mcp := &dataplane.MCPSettings{}
					if withCredential {
						mcp.Members = []dataplane.MCPMember{{
							CredentialFileID: dataplane.GenerateMCPCredentialFileID("test", "token"),
							CredentialSecret: credentialSecret,
						}}
					}

					rendered, _ := render(dataplane.MatchRule{
						MCP:          mcp,
						BackendGroup: group,
						Filters:      dataplane.HTTPFilters{AuthenticationFilter: filter},
					})
					loc := locationBlock(rendered, "= /mcp")

					g.Expect(loc).To(ContainSubstring("proxy_set_header X-User $jwt_claim_sub;"))

					if withCredential {
						g.Expect(loc).ToNot(ContainSubstring("$jwt_claim_token"))
						g.Expect(loc).ToNot(ContainSubstring("$jwt_claim_other"))
						g.Expect(loc).To(ContainSubstring(credentialHeader))
						// The credential is the only Authorization header the location sets.
						g.Expect(strings.Count(strings.ToLower(loc), "authorization")).To(Equal(1))
					} else {
						// Without a credential the claim headers are left untouched.
						g.Expect(loc).To(ContainSubstring("proxy_set_header authorization $jwt_claim_token;"))
						// The claim already replaces the client's Authorization header.
						g.Expect(loc).ToNot(ContainSubstring(`proxy_set_header Authorization "";`))
					}
				})
			}
		}
	})

	t.Run("no credential and no Authorization claim clears the client Authorization", func(t *testing.T) {
		t.Parallel()

		userOnly := []dataplane.HTTPHeader{{Name: "X-User", Value: "$jwt_claim_sub"}}
		jwt := &dataplane.AuthenticationFilter{JWT: &dataplane.AuthJWT{
			SecretNamespace: "test", SecretName: "jwt", Realm: "r",
			AuthRequireVariable: "$jwt_status", AuthZProxySetHeaders: userOnly,
		}}
		oidc := &dataplane.AuthenticationFilter{OIDC: &dataplane.AuthOIDC{
			Provider:             &dataplane.OIDCProvider{Name: "oidc"},
			AuthRequireVariable:  "$oidc_status",
			AuthZProxySetHeaders: userOnly,
		}}

		for name, filter := range map[string]*dataplane.AuthenticationFilter{"JWT": jwt, "OIDC": oidc} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				g := NewWithT(t)

				rendered, _ := render(dataplane.MatchRule{
					MCP:          &dataplane.MCPSettings{},
					BackendGroup: group,
					Filters:      dataplane.HTTPFilters{AuthenticationFilter: filter},
				})
				loc := locationBlock(rendered, "= /mcp")

				g.Expect(loc).To(ContainSubstring("proxy_set_header X-User $jwt_claim_sub;"))
				g.Expect(loc).To(ContainSubstring(`proxy_set_header Authorization "";`))
			})
		}
	})

	t.Run("the aggregator sets the auth headers on member requests", func(t *testing.T) {
		t.Parallel()

		jwt := &dataplane.AuthJWT{
			SecretNamespace: "test", SecretName: "jwt", Realm: "r", AuthZProxySetHeaders: claimHeaders[:2],
		}
		extAuth := &dataplane.HTTPExternalAuthFilter{
			InternalPath:           "/_ngf-internal-ext-auth",
			UpstreamName:           "auth_80",
			AllowedResponseHeaders: []string{"X-Ext"},
		}
		members := &dataplane.MCPSettings{Generation: "gen", Members: []dataplane.MCPMember{
			{
				Prefix:           "a",
				CredentialFileID: dataplane.GenerateMCPCredentialFileID("test", "token"),
				CredentialSecret: credentialSecret,
			},
			{Prefix: "b"},
		}}
		aggregated := group
		aggregated.Backends = []dataplane.Backend{group.Backends[0], group.Backends[0]}
		memberPath := func(idx int) string { return createInternalMCPMemberPath(aggregated.Name(), idx, mcpCallSuffix) }

		for _, claimAuthorization := range []bool{true, false} {
			t.Run(fmt.Sprintf("Authorization claim=%t", claimAuthorization), func(t *testing.T) {
				t.Parallel()
				g := NewWithT(t)

				filter := *jwt
				if !claimAuthorization {
					filter.AuthZProxySetHeaders = claimHeaders[1:2]
				}
				rendered, _ := render(dataplane.MatchRule{
					MCP:          members,
					BackendGroup: aggregated,
					Filters: dataplane.HTTPFilters{
						AuthenticationFilter: &dataplane.AuthenticationFilter{JWT: &filter},
						ExternalAuthFilter:   extAuth,
					},
				})
				loc := locationBlock(rendered, "= /mcp")

				g.Expect(loc).To(ContainSubstring("auth_request_set $ext_auth_response_x_ext $upstream_http_x_ext;"))
				g.Expect(loc).To(ContainSubstring("mcp_aggregator_header X-Ext $ext_auth_response_x_ext;"))
				g.Expect(loc).To(ContainSubstring("mcp_aggregator_header X-User $jwt_claim_sub;"))
				g.Expect(loc).ToNot(ContainSubstring("proxy_set_header"))
				// The member credential replaces the claim, and the claim replaces the client's Authorization header.
				g.Expect(locationBlock(rendered, memberPath(0))).To(ContainSubstring(credentialHeader))
				if claimAuthorization {
					g.Expect(loc).To(ContainSubstring("mcp_aggregator_header authorization $jwt_claim_token;"))
					g.Expect(locationBlock(rendered, memberPath(1))).ToNot(ContainSubstring("Authorization"))
				} else {
					g.Expect(locationBlock(rendered, memberPath(1))).To(ContainSubstring(`proxy_set_header Authorization "";`))
				}
			})
		}
	})
}

func TestExecuteServers_MCPSnippetsFilter(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	credentialSecret := types.NamespacedName{Namespace: "test", Name: "token"}
	render := func(members []dataplane.MCPMember, backends []dataplane.Backend) string {
		rendered, _ := renderServers(dataplane.Configuration{
			HTTPServers: []dataplane.VirtualServer{{
				Hostname: "mcp.example.com",
				Port:     8080,
				PathRules: []dataplane.PathRule{{
					Path:     "/mcp",
					PathType: dataplane.PathTypeExact,
					MatchRules: []dataplane.MatchRule{{
						MCP: &dataplane.MCPSettings{Members: members},
						BackendGroup: dataplane.BackendGroup{
							Source:   types.NamespacedName{Namespace: "test", Name: "mcp"},
							Backends: backends,
						},
						Filters: dataplane.HTTPFilters{
							SnippetsFilters: []dataplane.SnippetsFilter{{
								LocationSnippet: &dataplane.Snippet{Name: "location-snippet", Contents: "location snippet contents"},
								ServerSnippet:   &dataplane.Snippet{Name: "server-snippet", Contents: "server snippet contents"},
							}},
						},
					}},
				}},
			}},
		})

		return rendered
	}
	backend := func(name string) dataplane.Backend {
		return dataplane.Backend{UpstreamName: name, Valid: true, Weight: 1}
	}

	rendered := render([]dataplane.MCPMember{{
		CredentialFileID: dataplane.GenerateMCPCredentialFileID("test", "token"),
		CredentialSecret: credentialSecret,
	}}, []dataplane.Backend{backend("test_backend_80")})

	loc := locationBlock(rendered, "= /mcp")
	g.Expect(loc).To(ContainSubstring("include " + includesFolder + "/location-snippet.conf;"))
	g.Expect(loc).To(ContainSubstring("proxy_set_header Authorization $" + mcpCredentialVar(credentialSecret) + ";"))
	g.Expect(loc).To(ContainSubstring("return 405;"))
	// The server snippet belongs to the server block, not to the location.
	server := serverBlock(rendered, "mcp.example.com")
	g.Expect(server).ToNot(BeEmpty())
	g.Expect(server).To(ContainSubstring("listen 8080;"))
	g.Expect(server).To(ContainSubstring("include " + includesFolder + "/server-snippet.conf;"))
	g.Expect(loc).ToNot(ContainSubstring("server-snippet.conf"))

	// With multiple members, the member locations that proxy for the aggregator get the location snippet too.
	rendered = render(
		[]dataplane.MCPMember{{Prefix: "a", Path: "/a"}, {Prefix: "b", Path: "/b"}},
		[]dataplane.Backend{backend("a_80"), backend("b_80")},
	)
	backendGroup := dataplane.BackendGroup{Source: types.NamespacedName{Namespace: "test", Name: "mcp"}}
	group := backendGroup.Name()
	for _, path := range []string{
		"= /mcp",
		createInternalMCPMemberPath(group, 0, mcpListSuffix),
		createInternalMCPMemberPath(group, 0, mcpCallSuffix),
		createInternalMCPMemberPath(group, 1, mcpListSuffix),
		createInternalMCPMemberPath(group, 1, mcpCallSuffix),
	} {
		g.Expect(locationBlock(rendered, path)).
			To(ContainSubstring("include "+includesFolder+"/location-snippet.conf;"), path)
	}
}

func TestRuleHasGRPC(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	g.Expect(ruleHasGRPC(dataplane.PathRule{})).To(BeFalse())
	g.Expect(ruleHasGRPC(dataplane.PathRule{
		MatchRules: []dataplane.MatchRule{{Match: dataplane.Match{}}},
	})).To(BeFalse())
	g.Expect(ruleHasGRPC(dataplane.PathRule{
		MatchRules: []dataplane.MatchRule{{Match: dataplane.Match{}}, {GRPC: true}},
	})).To(BeTrue())
}

func TestExecuteServers_MCPProxySettingsPolicy(t *testing.T) {
	t.Parallel()

	psp := &ngfAPIv1alpha1.ProxySettingsPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "psp"},
		Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
			Buffering: &ngfAPIv1alpha1.ProxyBuffering{Disable: helpers.GetPointer(false)},
			Timeout:   &ngfAPIv1alpha1.ProxyTimeout{Read: helpers.GetPointer[ngfAPIv1alpha1.Duration]("30s")},
			Caching:   &ngfAPIv1alpha1.ProxyCache{Enable: helpers.GetPointer(true)},
		},
	}
	backendGroup := dataplane.BackendGroup{
		Source:   types.NamespacedName{Namespace: "test", Name: "mcp"},
		Backends: []dataplane.Backend{{UpstreamName: "test_backend_80", Valid: true, Weight: 1}},
	}
	headerMatch := dataplane.Match{Headers: []dataplane.HTTPHeaderMatch{{Name: "x-tenant", Value: "a"}}}

	tests := []struct {
		name       string
		location   string
		matchRules []dataplane.MatchRule
	}{
		{
			name:       "path match",
			location:   "= /mcp",
			matchRules: []dataplane.MatchRule{{MCP: &dataplane.MCPSettings{}, BackendGroup: backendGroup}},
		},
		{
			name:     "header match, rendered through an internal location",
			location: http.InternalRoutePathPrefix + "-rule0-route0",
			matchRules: []dataplane.MatchRule{
				{MCP: &dataplane.MCPSettings{}, BackendGroup: backendGroup, Match: headerMatch},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			conf := dataplane.Configuration{
				HTTPServers: []dataplane.VirtualServer{{
					Hostname: "mcp.example.com",
					Port:     8080,
					PathRules: []dataplane.PathRule{{
						Path:       "/mcp",
						PathType:   dataplane.PathTypeExact,
						Policies:   []policies.Policy{psp},
						MatchRules: test.matchRules,
					}},
				}},
			}

			gen := GeneratorImpl{}
			var rendered string
			includes := make(map[string]string)
			generator := proxysettings.NewGenerator(false, "zone")
			for _, res := range gen.executeServers(conf, generator, alwaysFalseKeepAliveChecker, nil) {
				switch {
				case res.dest == httpConfigFile:
					rendered = string(res.data)
				case strings.HasPrefix(res.dest, includesFolder):
					includes[res.dest] = string(res.data)
				}
			}

			// Only the MCP include is generated: every location of the rule is an MCP location.
			mcpInclude := includesFolder + "/ProxySettingsPolicy_test_psp_mcp.conf"
			g.Expect(includes).To(HaveLen(1))
			g.Expect(includes).To(HaveKey(mcpInclude))

			checkMCPInclude(g, rendered, test.location, includes)
		})
	}
}

func TestExecuteServers_MCPProxySettingsPolicySharedPath(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// A policy with caching that targets both an MCPRoute and an HTTPRoute on the same path: caching applies only
	// to the HTTPRoute's location.
	psp := &ngfAPIv1alpha1.ProxySettingsPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "psp"},
		Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
			Buffering: &ngfAPIv1alpha1.ProxyBuffering{Disable: helpers.GetPointer(false)},
			Timeout:   &ngfAPIv1alpha1.ProxyTimeout{Read: helpers.GetPointer[ngfAPIv1alpha1.Duration]("30s")},
			Caching:   &ngfAPIv1alpha1.ProxyCache{Enable: helpers.GetPointer(true)},
		},
	}
	backendGroup := dataplane.BackendGroup{
		Source:   types.NamespacedName{Namespace: "test", Name: "mcp"},
		Backends: []dataplane.Backend{{UpstreamName: "test_backend_80", Valid: true, Weight: 1}},
	}

	conf := dataplane.Configuration{
		HTTPServers: []dataplane.VirtualServer{{
			Hostname: "mcp.example.com",
			Port:     8080,
			PathRules: []dataplane.PathRule{{
				Path:     "/mcp",
				PathType: dataplane.PathTypeExact,
				Policies: []policies.Policy{psp},
				MatchRules: []dataplane.MatchRule{
					{MCP: &dataplane.MCPSettings{}, BackendGroup: backendGroup},
					{BackendGroup: backendGroup},
				},
			}},
		}},
	}

	gen := GeneratorImpl{}
	var rendered string
	includes := make(map[string]string)
	generator := proxysettings.NewGenerator(false, "zone")
	for _, res := range gen.executeServers(conf, generator, alwaysFalseKeepAliveChecker, nil) {
		switch {
		case res.dest == httpConfigFile:
			rendered = string(res.data)
		case strings.HasPrefix(res.dest, includesFolder):
			includes[res.dest] = string(res.data)
		}
	}

	include := includesFolder + "/ProxySettingsPolicy_test_psp.conf"
	g.Expect(includes).To(HaveLen(2))
	g.Expect(includes[include]).To(ContainSubstring("proxy_cache zone;"))

	checkMCPInclude(g, rendered, http.InternalRoutePathPrefix+"-rule0-route0", includes)

	// The external location redirects to the internal locations. It serves the MCPRoute too, so it doesn't get
	// the caching settings, and it doesn't proxy, so it doesn't get the MCP defaults.
	extLoc := locationBlock(rendered, "= /mcp")
	g.Expect(extLoc).To(ContainSubstring("include " + includesFolder + "/ProxySettingsPolicy_test_psp_mcp.conf;"))
	g.Expect(extLoc).ToNot(ContainSubstring("include " + include + ";"))
	g.Expect(extLoc).ToNot(ContainSubstring("MCPProxyDefaults"))

	httpLoc := locationBlock(rendered, http.InternalRoutePathPrefix+"-rule0-route1")
	g.Expect(httpLoc).To(ContainSubstring("include " + include + ";"))
	g.Expect(httpLoc).ToNot(ContainSubstring("_mcp.conf"))
	g.Expect(httpLoc).ToNot(ContainSubstring("proxy_cache off;"))
}

func TestExecuteServers_MCPMemberLocationPolicies(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	pol := &policiesfakes.PolicyMock{}
	generator := newEmptyPolicyGenerator()
	generator.GenerateForInternalLocationFunc = func(
		pols []policies.Policy,
		loc http.Location,
	) policies.GenerateResultFiles {
		if len(pols) != 1 || pols[0] != pol {
			return nil
		}
		return policies.GenerateResultFiles{{Name: "Policy_" + string(loc.MCPLocation) + ".conf"}}
	}

	group := dataplane.BackendGroup{
		Source:    types.NamespacedName{Namespace: "test", Name: "mcp"},
		RouteType: graph.RouteTypeMCP,
		Backends: []dataplane.Backend{
			{UpstreamName: "a_80", Valid: true, Weight: 1},
			{UpstreamName: "b_80", Valid: true, Weight: 1},
		},
	}
	conf := dataplane.Configuration{
		HTTPServers: []dataplane.VirtualServer{{
			Hostname: "mcp.example.com",
			Port:     8080,
			PathRules: []dataplane.PathRule{{
				Path:     "/mcp",
				PathType: dataplane.PathTypeExact,
				Policies: []policies.Policy{pol},
				MatchRules: []dataplane.MatchRule{{
					MCP: &dataplane.MCPSettings{Generation: "gen", Members: []dataplane.MCPMember{
						{Prefix: "a", Path: "/a"}, {Prefix: "b", Path: "/b"},
					}},
					BackendGroup: group,
					Filters: dataplane.HTTPFilters{
						SnippetsFilters: []dataplane.SnippetsFilter{{
							LocationSnippet: &dataplane.Snippet{Name: "location-snippet", Contents: "contents"},
						}},
					},
				}},
			}},
		}},
	}

	gen := GeneratorImpl{}
	var rendered string
	for _, res := range gen.executeServers(conf, generator, alwaysFalseKeepAliveChecker, nil) {
		if res.dest == httpConfigFile {
			rendered = string(res.data)
		}
	}

	for i := range 2 {
		for suffix, kind := range map[string]http.MCPLocationKind{
			mcpListSuffix: http.MCPLocationMemberList,
			mcpCallSuffix: http.MCPLocationMemberCall,
		} {
			loc := locationBlock(rendered, createInternalMCPMemberPath(group.Name(), i, suffix))
			policyInclude := "include " + includesFolder + "/Policy_" + string(kind) + ".conf;"
			snippetInclude := "include " + includesFolder + "/location-snippet.conf;"
			g.Expect(loc).To(ContainSubstring(policyInclude))
			g.Expect(loc).To(ContainSubstring(snippetInclude))
			g.Expect(strings.Index(loc, policyInclude)).To(BeNumerically("<", strings.Index(loc, snippetInclude)))
		}
	}
}

func TestExecuteServers_MCPDefaultsWithPolicyGenerator(t *testing.T) {
	t.Parallel()

	backend := func(name string) dataplane.Backend {
		return dataplane.Backend{UpstreamName: name, Valid: true, Weight: 1}
	}
	group := func(name string, backends ...dataplane.Backend) dataplane.BackendGroup {
		return dataplane.BackendGroup{
			Source:    types.NamespacedName{Namespace: "test", Name: name},
			RouteType: graph.RouteTypeMCP,
			Backends:  backends,
		}
	}
	multiGroup := group("multi", backend("a_80"), backend("b_80"))

	conf := dataplane.Configuration{
		HTTPServers: []dataplane.VirtualServer{
			{
				Hostname: "single.example.com",
				Port:     8080,
				PathRules: []dataplane.PathRule{{
					Path:     "/mcp",
					PathType: dataplane.PathTypeExact,
					MatchRules: []dataplane.MatchRule{
						{MCP: &dataplane.MCPSettings{}, BackendGroup: group("single", backend("a_80"))},
					},
				}},
			},
			{
				Hostname: "multi.example.com",
				Port:     8080,
				PathRules: []dataplane.PathRule{{
					Path:     "/mcp",
					PathType: dataplane.PathTypeExact,
					MatchRules: []dataplane.MatchRule{{
						MCP: &dataplane.MCPSettings{Generation: "gen", Members: []dataplane.MCPMember{
							{Prefix: "a", Path: "/a"}, {Prefix: "b", Path: "/b"},
						}},
						BackendGroup: multiGroup,
					}},
				}},
			},
		},
	}

	gen := GeneratorImpl{}
	var rendered string
	includes := make(map[string]string)
	for _, res := range gen.executeServers(conf, newPolicyGenerator(conf, false), alwaysFalseKeepAliveChecker, nil) {
		switch {
		case res.dest == httpConfigFile:
			rendered = string(res.data)
		case strings.HasPrefix(res.dest, includesFolder):
			includes[res.dest] = string(res.data)
		}
	}
	for name, content := range includes {
		rendered = strings.ReplaceAll(rendered, "include "+name+";", content)
	}

	type locationCheck struct {
		name       string
		location   string
		expPresent []string
		expAbsent  []string
	}
	tests := []locationCheck{
		{
			name:       "single-member location",
			location:   locationBlock(serverBlock(rendered, "single.example.com"), "= /mcp"),
			expPresent: []string{"proxy_buffering off;", "proxy_read_timeout 1h;"},
		},
		{
			name:      "aggregator location",
			location:  locationBlock(serverBlock(rendered, "multi.example.com"), "= /mcp"),
			expAbsent: []string{"proxy_buffering", "proxy_read_timeout"},
		},
	}
	for i := range 2 {
		tests = append(tests,
			locationCheck{
				name:       fmt.Sprintf("member %d call location", i),
				location:   locationBlock(rendered, createInternalMCPMemberPath(multiGroup.Name(), i, mcpCallSuffix)),
				expPresent: []string{"proxy_buffering off;", "proxy_read_timeout 1h;"},
			},
			locationCheck{
				name:     fmt.Sprintf("member %d list location", i),
				location: locationBlock(rendered, createInternalMCPMemberPath(multiGroup.Name(), i, mcpListSuffix)),
				expPresent: []string{
					"proxy_buffering off;",
					"proxy_read_timeout " + mcpListTimeout + ";",
					"proxy_connect_timeout " + mcpListTimeout + ";",
					"proxy_send_timeout " + mcpListTimeout + ";",
				},
				expAbsent: []string{"proxy_read_timeout 1h;"},
			},
		)
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			g.Expect(test.location).ToNot(BeEmpty())
			for _, s := range test.expPresent {
				g.Expect(strings.Count(test.location, s)).To(Equal(1), s)
			}
			for _, s := range test.expAbsent {
				g.Expect(test.location).ToNot(ContainSubstring(s))
			}
		})
	}
}

func TestExecuteServers_MCPAggregatorClientSettingsPolicy(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	csp := &ngfAPIv1alpha1.ClientSettingsPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "csp"},
		Spec: ngfAPIv1alpha1.ClientSettingsPolicySpec{
			Body: &ngfAPIv1alpha1.ClientBody{
				MaxSize:    helpers.GetPointer[ngfAPIv1alpha1.Size]("10m"),
				BufferSize: helpers.GetPointer[ngfAPIv1alpha1.Size]("8k"),
			},
		},
	}
	group := dataplane.BackendGroup{
		Source:    types.NamespacedName{Namespace: "test", Name: "mcp"},
		RouteType: graph.RouteTypeMCP,
		Backends: []dataplane.Backend{
			{UpstreamName: "a_80", Valid: true, Weight: 1},
			{UpstreamName: "b_80", Valid: true, Weight: 1},
		},
	}
	conf := dataplane.Configuration{
		HTTPServers: []dataplane.VirtualServer{{
			Hostname: "mcp.example.com",
			Port:     8080,
			PathRules: []dataplane.PathRule{{
				Path:     "/mcp",
				PathType: dataplane.PathTypeExact,
				Policies: []policies.Policy{csp},
				MatchRules: []dataplane.MatchRule{{
					MCP: &dataplane.MCPSettings{Generation: "gen", Members: []dataplane.MCPMember{
						{Prefix: "a", Path: "/a"}, {Prefix: "b", Path: "/b"},
					}},
					BackendGroup: group,
				}},
			}},
		}},
	}

	gen := GeneratorImpl{version: "1.2.3"}
	var rendered string
	includes := make(map[string]string)
	for _, res := range gen.executeServers(conf, clientsettings.NewGenerator(), alwaysFalseKeepAliveChecker, nil) {
		switch {
		case res.dest == httpConfigFile:
			rendered = string(res.data)
		case strings.HasPrefix(res.dest, includesFolder):
			includes[res.dest] = string(res.data)
		}
	}
	for name, content := range includes {
		rendered = strings.ReplaceAll(rendered, "include "+name+";", content)
	}

	aggregator := locationBlock(rendered, "= /mcp")
	g.Expect(aggregator).To(ContainSubstring("mcp_aggregator_generation gen;"))
	g.Expect(aggregator).To(directiveOnce("client_body_buffer_size"))
	g.Expect(aggregator).To(ContainSubstring("client_body_buffer_size 1m;"))
	g.Expect(aggregator).To(directiveOnce("client_max_body_size 10m;"))

	for i := range 2 {
		call := locationBlock(rendered, createInternalMCPMemberPath(group.Name(), i, mcpCallSuffix))
		g.Expect(call).To(directiveOnce("client_body_buffer_size 8k;"))
	}
}

// directiveOnce matches a location block that contains the directive exactly once.
func directiveOnce(directive string) OmegaMatcher {
	return WithTransform(func(loc string) int { return strings.Count(loc, directive) }, Equal(1))
}

// checkMCPInclude checks that the MCP location includes the MCP copy of the ProxySettingsPolicy "test/psp",
// which replaces the MCP buffering and read timeout defaults and has no caching.
func checkMCPInclude(g *WithT, rendered, location string, includes map[string]string) {
	mcpInclude := includesFolder + "/ProxySettingsPolicy_test_psp_mcp.conf"

	loc := locationBlock(rendered, location)
	g.Expect(loc).To(ContainSubstring("include " + mcpInclude + ";"))
	g.Expect(loc).ToNot(ContainSubstring("proxy_buffering"))
	g.Expect(loc).ToNot(ContainSubstring("proxy_read_timeout"))

	g.Expect(strings.Count(includes[mcpInclude], "proxy_buffering on;")).To(Equal(1))
	g.Expect(strings.Count(includes[mcpInclude], "proxy_read_timeout 30s;")).To(Equal(1))
	g.Expect(includes[mcpInclude]).ToNot(ContainSubstring("proxy_cache"))
}

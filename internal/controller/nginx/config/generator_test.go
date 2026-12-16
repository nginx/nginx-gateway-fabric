package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/go-logr/logr"
	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	filesHelper "github.com/nginx/agent/v3/pkg/files"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfConfig "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/shared"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/file"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

func TestGenerate(t *testing.T) {
	t.Parallel()
	bg := dataplane.BackendGroup{
		Source:  types.NamespacedName{Namespace: "test", Name: "hr"},
		RuleIdx: 0,
		Backends: []dataplane.Backend{
			{UpstreamName: "test", Valid: true, Weight: 1},
			{UpstreamName: "test2", Valid: true, Weight: 1},
		},
	}

	conf := dataplane.Configuration{
		HTTPServers: []dataplane.VirtualServer{
			{
				IsDefault: true,
				Port:      80,
			},
			{
				Hostname: "example.com",
				Port:     80,
			},
		},
		SSLServers: []dataplane.VirtualServer{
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
		},
		TLSServers: []dataplane.Layer4VirtualServer{
			{
				Hostname: "app.example.com",
				Port:     443,
				Upstreams: []dataplane.Layer4Upstream{
					{Name: "stream_up", Weight: 0},
				},
			},
		},
		Upstreams: []dataplane.Upstream{
			{
				Name:      "up",
				Endpoints: nil,
			},
		},
		StreamUpstreams: []dataplane.Upstream{
			{
				Name: "stream_up",
				Endpoints: []resolver.Endpoint{
					{
						Address: "1.1.1.1",
						Port:    80,
					},
				},
			},
		},
		BackendGroups: []dataplane.BackendGroup{bg},
		SSLKeyPairs: map[dataplane.SSLKeyPairID]dataplane.SSLKeyPair{
			"test-keypair": {
				Cert: []byte("test-cert"),
				Key:  []byte("test-key"),
			},
		},
		CertBundles: map[dataplane.CertBundleID]dataplane.CertBundle{
			"test-certbundle":               []byte("test-cert"),
			"crl_bundle_default_crl-secret": []byte("crl-data"),
		},
		AuthSecrets: map[dataplane.AuthFileID]dataplane.AuthFileData{
			"basic_auth_default_auth-basic-user": []byte("user:$apr1$cred"),
			"jwt_auth_default_auth-jwt-user":     []byte("token"),
		},
		Telemetry: dataplane.Telemetry{
			Endpoint:    "1.2.3.4:123",
			ServiceName: "ngf:gw-ns:gw-name:my-name",
			Interval:    "5s",
			BatchSize:   512,
			BatchCount:  4,
		},
		Logging: dataplane.Logging{
			ErrorLevel: "debug",
		},
		BaseHTTPConfig: dataplane.BaseHTTPConfig{
			HTTP2: true,
			Snippets: []dataplane.Snippet{
				{
					Name:     "http_snippet1",
					Contents: "http snippet 1 contents",
				},
				{
					Name:     "http_snippet2",
					Contents: "http 2 contents",
				},
			},
		},
		MainSnippets: []dataplane.Snippet{
			{
				Name:     "main_snippet1",
				Contents: "main snippet 1 contents",
			},
			{
				Name:     "main_snippet2",
				Contents: "main 2 contents",
			},
		},
		DeploymentContext: dataplane.DeploymentContext{
			Integration:      "ngf",
			ClusterID:        helpers.GetPointer("test-uid"),
			InstallationID:   helpers.GetPointer("test-uid-replicaSet"),
			ClusterNodeCount: helpers.GetPointer(1),
		},
		AuxiliarySecrets: map[graph.SecretFileType][]byte{
			graph.PlusReportJWTToken:             []byte("license"),
			graph.PlusReportCACertificate:        []byte("ca"),
			graph.PlusReportClientSSLCertificate: []byte("cert"),
			graph.PlusReportClientSSLKey:         []byte("key"),
		},
		NginxPlus: dataplane.NginxPlus{AllowedAddresses: []string{"127.0.0.3", "25.0.0.3", "24.0.0.3/32"}},
	}
	g := NewWithT(t)

	plus := true
	generator := config.NewGeneratorImpl(
		plus,
		&ngfConfig.UsageReportConfig{Endpoint: "test-endpoint"},
		nil,
	)

	result := generator.Generate(logr.Discard(), conf, config.Overrides{})

	// Verify that reload-requiring files are in ConfigApplyFiles.
	configApplyFileNames := make([]string, 0, len(result.ConfigApplyFiles))
	for _, f := range result.ConfigApplyFiles {
		configApplyFileNames = append(configApplyFileNames, f.Meta.Name)
	}
	g.Expect(configApplyFileNames).To(ContainElements(
		// Config template files
		"/etc/nginx/conf.d/http.conf",
		"/etc/nginx/conf.d/plus-api.conf",
		"/etc/nginx/events-includes/events.conf",
		"/etc/nginx/main-includes/main.conf",
		"/etc/nginx/stream-conf.d/stream.conf",
		// Mgmt files (Plus)
		"/etc/nginx/main-includes/mgmt.conf",
		"/etc/nginx/main-includes/deployment_ctx.json",
		"/etc/nginx/secrets/license.jwt",
		"/etc/nginx/secrets/mgmt-ca.crt",
		"/etc/nginx/secrets/mgmt-tls.crt",
		"/etc/nginx/secrets/mgmt-tls.key",
		// CertBundles and CRL bundles
		"/etc/nginx/secrets/test-certbundle.crt",
		"/etc/nginx/secrets/crl_bundle_default_crl-secret.pem",
		// Auth secret files (read at config-load time, require reload)
		"/etc/nginx/secrets/basic_auth_default_auth-basic-user",
		"/etc/nginx/secrets/jwt_auth_default_auth-jwt-user",
	))

	// Verify that content-only (no reload) files are in ContentUpdateFiles.
	contentUpdateFileNames := make([]string, 0, len(result.ContentUpdateFiles))
	for _, f := range result.ContentUpdateFiles {
		contentUpdateFileNames = append(contentUpdateFileNames, f.Meta.Name)
	}
	g.Expect(contentUpdateFileNames).To(ContainElements(
		// TLS keypairs (non-gateway) can be hot-updated via variable-path lazy loading
		"/etc/nginx/secrets/test-keypair.pem",
	))

	// Ensure content-update files do NOT contain any reload-requiring secrets.
	g.Expect(contentUpdateFileNames).NotTo(ContainElement(ContainSubstring("license.jwt")))
	g.Expect(contentUpdateFileNames).NotTo(ContainElement(ContainSubstring("mgmt-ca")))
	g.Expect(contentUpdateFileNames).NotTo(ContainElement(ContainSubstring("mgmt-tls")))
	g.Expect(contentUpdateFileNames).NotTo(ContainElement(ContainSubstring("basic_auth_")))
	g.Expect(contentUpdateFileNames).NotTo(ContainElement(ContainSubstring("jwt_auth_")))

	files := make([]agent.File, 0, len(result.ConfigApplyFiles)+len(result.ContentUpdateFiles))
	files = append(files, result.ConfigApplyFiles...)
	files = append(files, result.ContentUpdateFiles...)
	g.Expect(files).To(HaveLen(20))
	arrange := func(i, j int) bool {
		return files[i].Meta.Name < files[j].Meta.Name
	}
	sort.Slice(files, arrange)

	/*
		Order of files:
		/etc/nginx/conf.d/http.conf
		/etc/nginx/conf.d/plus-api.conf
		/etc/nginx/events-includes/events.conf
		/etc/nginx/includes/http_snippet1.conf
		/etc/nginx/includes/http_snippet2.conf
		/etc/nginx/includes/main_snippet1.conf
		/etc/nginx/includes/main_snippet2.conf
		/etc/nginx/main-includes/deployment_ctx.json
		/etc/nginx/main-includes/main.conf
		/etc/nginx/main-includes/mgmt.conf
		/etc/nginx/secrets/basic_auth_default_auth-basic-user
		/etc/nginx/secrets/crl_bundle_default_crl-secret.pem
		/etc/nginx/secrets/default_auth-basic-user
		/etc/nginx/secrets/jwt_auth_default_auth-jwt-user
		/etc/nginx/secrets/license.jwt
		/etc/nginx/secrets/mgmt-ca.crt
		/etc/nginx/secrets/mgmt-tls.crt
		/etc/nginx/secrets/mgmt-tls.key
		/etc/nginx/secrets/test-certbundle.crt
		/etc/nginx/secrets/test-keypair.pem
		/etc/nginx/stream-conf.d/stream.conf
	*/

	g.Expect(files[0].Meta.Permissions).To(Equal(file.RegularFileMode))
	g.Expect(files[0].Meta.Name).To(Equal("/etc/nginx/conf.d/http.conf"))
	httpCfg := string(files[0].Contents) // Converting to string so that on failure gomega prints strings not byte arrays
	// Note: this only verifies that Generate() returns a byte array with upstream, server, and split_client blocks.
	// It does not test the correctness of those blocks. That functionality is covered by other tests in this package.
	g.Expect(httpCfg).To(ContainSubstring("listen 80"))
	g.Expect(httpCfg).To(ContainSubstring(fmt.Sprintf("listen %shttps443.sock", config.SocketBasePath)))
	g.Expect(httpCfg).To(ContainSubstring("upstream"))
	g.Expect(httpCfg).To(ContainSubstring("split_clients"))

	g.Expect(httpCfg).To(ContainSubstring("endpoint 1.2.3.4:123;"))
	g.Expect(httpCfg).To(ContainSubstring("interval 5s;"))
	g.Expect(httpCfg).To(ContainSubstring("batch_size 512;"))
	g.Expect(httpCfg).To(ContainSubstring("batch_count 4;"))
	g.Expect(httpCfg).To(ContainSubstring("otel_service_name ngf:gw-ns:gw-name:my-name;"))
	g.Expect(httpCfg).To(ContainSubstring("http2 on;"))
	g.Expect(httpCfg).To(ContainSubstring("include /etc/nginx/includes/http_snippet1.conf;"))
	g.Expect(httpCfg).To(ContainSubstring("include /etc/nginx/includes/http_snippet2.conf;"))
	g.Expect(httpCfg).ToNot(ContainSubstring("js_"))

	for _, f := range files {
		g.Expect(f.Meta.Name).ToNot(HaveSuffix("matches.json"))
	}

	g.Expect(files[1].Meta.Name).To(Equal("/etc/nginx/conf.d/plus-api.conf"))
	g.Expect(files[1].Meta.Permissions).To(Equal(file.RegularFileMode))
	httpCfg = string(files[1].Contents)
	g.Expect(httpCfg).To(ContainSubstring(fmt.Sprintf("listen %snginx-plus-api.sock;", config.SocketBasePath)))
	g.Expect(httpCfg).To(ContainSubstring("access_log off;"))
	g.Expect(httpCfg).To(ContainSubstring("listen 8765;"))
	g.Expect(httpCfg).To(ContainSubstring("root /usr/share/nginx/html;"))
	g.Expect(httpCfg).To(ContainSubstring("allow 127.0.0.3;"))
	g.Expect(httpCfg).To(ContainSubstring("allow 25.0.0.3;"))
	g.Expect(httpCfg).To(ContainSubstring("allow 24.0.0.3/32;"))
	g.Expect(httpCfg).To(ContainSubstring("deny all;"))
	g.Expect(httpCfg).To(ContainSubstring("location = /dashboard.html {}"))

	// events config file
	g.Expect(files[2].Meta.Name).To(Equal("/etc/nginx/events-includes/events.conf"))
	g.Expect(string(files[2].Contents)).To(ContainSubstring("worker_connections"))

	// snippet include files
	// content is not checked in this test.
	g.Expect(files[3].Meta.Name).To(Equal("/etc/nginx/includes/http_snippet1.conf"))
	g.Expect(files[4].Meta.Name).To(Equal("/etc/nginx/includes/http_snippet2.conf"))
	g.Expect(files[5].Meta.Name).To(Equal("/etc/nginx/includes/main_snippet1.conf"))
	g.Expect(files[6].Meta.Name).To(Equal("/etc/nginx/includes/main_snippet2.conf"))

	g.Expect(files[7].Meta.Name).To(Equal("/etc/nginx/main-includes/deployment_ctx.json"))
	deploymentCtx := string(files[7].Contents)
	g.Expect(deploymentCtx).To(ContainSubstring("\"integration\":\"ngf\""))
	g.Expect(deploymentCtx).To(ContainSubstring("\"cluster_id\":\"test-uid\""))
	g.Expect(deploymentCtx).To(ContainSubstring("\"installation_id\":\"test-uid-replicaSet\""))
	g.Expect(deploymentCtx).To(ContainSubstring("\"cluster_node_count\":1"))

	g.Expect(files[8].Meta.Name).To(Equal("/etc/nginx/main-includes/main.conf"))
	mainConfStr := string(files[8].Contents)
	g.Expect(mainConfStr).To(ContainSubstring("load_module modules/ngx_otel_module.so;"))
	g.Expect(mainConfStr).To(ContainSubstring("include /etc/nginx/includes/main_snippet1.conf;"))
	g.Expect(mainConfStr).To(ContainSubstring("include /etc/nginx/includes/main_snippet2.conf;"))

	g.Expect(files[9].Meta.Name).To(Equal("/etc/nginx/main-includes/mgmt.conf"))
	mgmtConf := string(files[9].Contents)
	g.Expect(mgmtConf).To(ContainSubstring("usage_report endpoint=test-endpoint"))
	g.Expect(mgmtConf).To(ContainSubstring("license_token /etc/nginx/secrets/license.jwt"))
	g.Expect(mgmtConf).To(ContainSubstring("deployment_context /etc/nginx/main-includes/deployment_ctx.json"))
	g.Expect(mgmtConf).To(ContainSubstring("ssl_trusted_certificate /etc/nginx/secrets/mgmt-ca.crt"))
	g.Expect(mgmtConf).To(ContainSubstring("ssl_certificate /etc/nginx/secrets/mgmt-tls.crt"))
	g.Expect(mgmtConf).To(ContainSubstring("ssl_certificate_key /etc/nginx/secrets/mgmt-tls.key"))

	g.Expect(files[10].Meta.Name).To(Equal("/etc/nginx/secrets/basic_auth_default_auth-basic-user"))
	g.Expect(string(files[10].Contents)).To(Equal("user:$apr1$cred"))

	g.Expect(files[11].Meta.Name).To(Equal("/etc/nginx/secrets/crl_bundle_default_crl-secret.pem"))
	g.Expect(string(files[11].Contents)).To(Equal("crl-data"))
	g.Expect(files[11].Meta.Permissions).To(Equal(file.SecretFileMode))

	g.Expect(files[12].Meta.Name).To(Equal("/etc/nginx/secrets/jwt_auth_default_auth-jwt-user"))
	g.Expect(string(files[12].Contents)).To(Equal("token"))

	g.Expect(files[13].Meta.Name).To(Equal("/etc/nginx/secrets/license.jwt"))
	g.Expect(string(files[13].Contents)).To(Equal("license"))

	g.Expect(files[14].Meta.Name).To(Equal("/etc/nginx/secrets/mgmt-ca.crt"))
	g.Expect(string(files[14].Contents)).To(Equal("ca"))

	g.Expect(files[15].Meta.Name).To(Equal("/etc/nginx/secrets/mgmt-tls.crt"))
	g.Expect(string(files[15].Contents)).To(Equal("cert"))

	g.Expect(files[16].Meta.Name).To(Equal("/etc/nginx/secrets/mgmt-tls.key"))
	g.Expect(string(files[16].Contents)).To(Equal("key"))

	g.Expect(files[17].Meta.Name).To(Equal("/etc/nginx/secrets/test-certbundle.crt"))
	g.Expect(string(files[17].Contents)).To(Equal("test-cert"))

	g.Expect(files[18]).To(Equal(agent.File{
		Meta: &pb.FileMeta{
			Name:        "/etc/nginx/secrets/test-keypair.pem",
			Hash:        filesHelper.GenerateHash([]byte("test-cert\ntest-key")),
			Permissions: file.SecretFileMode,
			Size:        int64(len([]byte("test-cert\ntest-key"))),
		},
		Contents: []byte("test-cert\ntest-key"),
	}))

	g.Expect(files[19].Meta.Name).To(Equal("/etc/nginx/stream-conf.d/stream.conf"))
	g.Expect(files[19].Meta.Permissions).To(Equal(file.RegularFileMode))
	streamCfg := string(files[19].Contents)
	g.Expect(streamCfg).To(ContainSubstring(fmt.Sprintf("listen %sapp.example.com-443.sock", config.SocketBasePath)))
	g.Expect(streamCfg).To(ContainSubstring("listen 443"))
	g.Expect(streamCfg).To(ContainSubstring(
		fmt.Sprintf("app.example.com %sapp.example.com-443.sock", config.SocketBasePath),
	))
	g.Expect(streamCfg).To(ContainSubstring(fmt.Sprintf("example.com %shttps443.sock", config.SocketBasePath)))
}

func TestMainConfigDoesNotLoadJSModule(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"nginx.conf", "nginx-plus.conf"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			content, err := os.ReadFile(filepath.Join("..", "conf", name))
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(string(content)).ToNot(ContainSubstring("ngx_http_js_module"))
			g.Expect(string(content)).ToNot(ContainSubstring("js_import"))
		})
	}
}

func TestGenerate_ProxyCacheZoneMatchesLevels(t *testing.T) {
	t.Parallel()

	cachingPolicy := &ngfAPIv1alpha1.ProxySettingsPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "caching"},
		Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
			Caching: &ngfAPIv1alpha1.ProxyCache{Enable: helpers.GetPointer(true)},
		},
	}

	tests := []struct {
		name         string
		expectedZone string
		levels       string
	}{
		{
			name:         "levels unset",
			expectedZone: "nginx_gateway_cache_default",
		},
		{
			name:         "levels set",
			levels:       "1:2",
			expectedZone: "nginx_gateway_cache_1_2",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			zoneName := shared.ProxyCacheZoneName(test.levels)
			conf := dataplane.Configuration{
				BaseHTTPConfig: dataplane.BaseHTTPConfig{
					Cache: &dataplane.CacheConfig{
						ZoneName: zoneName,
						Path:     shared.ProxyCachePath(zoneName),
						Levels:   test.levels,
						ZoneSize: "10m",
					},
					Policies: []policies.Policy{cachingPolicy},
				},
			}

			result := config.NewGeneratorImpl(false, nil, nil).Generate(logr.Discard(), conf, config.Overrides{})

			files := make(map[string]string, len(result.ConfigApplyFiles))
			for _, f := range result.ConfigApplyFiles {
				files[f.Meta.Name] = string(f.Contents)
			}

			g.Expect(files).To(HaveKey("/etc/nginx/conf.d/http.conf"))
			g.Expect(files["/etc/nginx/conf.d/http.conf"]).To(ContainSubstring(
				fmt.Sprintf("proxy_cache_path /var/cache/nginx/%[1]s use_temp_path=off", test.expectedZone),
			))
			g.Expect(files["/etc/nginx/conf.d/http.conf"]).To(ContainSubstring(
				fmt.Sprintf("keys_zone=%s:10m", test.expectedZone),
			))

			g.Expect(files).To(HaveKey("/etc/nginx/includes/ProxySettingsPolicy_test_caching.conf"))
			g.Expect(files["/etc/nginx/includes/ProxySettingsPolicy_test_caching.conf"]).To(ContainSubstring(
				fmt.Sprintf("proxy_cache %s;", test.expectedZone),
			))
		})
	}
}

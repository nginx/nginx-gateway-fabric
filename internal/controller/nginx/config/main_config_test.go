package config

import (
	"sort"
	"testing"

	"github.com/go-logr/logr"
	. "github.com/onsi/gomega"

	ngfConfig "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/policiesfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/file"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

func TestExecuteMainConfig_Telemetry(t *testing.T) {
	t.Parallel()

	telemetryOff := dataplane.Configuration{
		Telemetry: dataplane.Telemetry{},
	}
	telemetryOn := dataplane.Configuration{
		Telemetry: dataplane.Telemetry{
			Endpoint: "endpoint",
		},
	}
	loadModuleDirective := "load_module modules/ngx_otel_module.so;"

	tests := []struct {
		name                   string
		conf                   dataplane.Configuration
		expLoadModuleDirective bool
	}{
		{
			name:                   "telemetry off",
			conf:                   telemetryOff,
			expLoadModuleDirective: false,
		},
		{
			name:                   "telemetry on",
			conf:                   telemetryOn,
			expLoadModuleDirective: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			res := executeMainConfig(test.conf, newEmptyMainPolicyGenerator())
			g.Expect(res).To(HaveLen(1))
			g.Expect(res[0].dest).To(Equal(mainIncludesConfigFile))
			if test.expLoadModuleDirective {
				g.Expect(res[0].data).To(ContainSubstring(loadModuleDirective))
			} else {
				g.Expect(res[0].data).ToNot(ContainSubstring(loadModuleDirective))
			}
		})
	}
}

func TestExecuteMainConfig_Waf(t *testing.T) {
	t.Parallel()

	wafOff := dataplane.Configuration{
		WAF: dataplane.WAFConfig{
			Enabled: false,
		},
	}
	wafOn := dataplane.Configuration{
		WAF: dataplane.WAFConfig{
			Enabled: true,
		},
	}
	loadModuleDirective := "load_module modules/ngx_http_app_protect_module.so;"

	tests := []struct {
		name                   string
		conf                   dataplane.Configuration
		expLoadModuleDirective bool
	}{
		{
			name:                   "waf off",
			conf:                   wafOff,
			expLoadModuleDirective: false,
		},
		{
			name:                   "waf on",
			conf:                   wafOn,
			expLoadModuleDirective: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			res := executeMainConfig(test.conf, newEmptyMainPolicyGenerator())
			g.Expect(res).To(HaveLen(1))
			g.Expect(res[0].dest).To(Equal(mainIncludesConfigFile))
			if test.expLoadModuleDirective {
				g.Expect(res[0].data).To(ContainSubstring(loadModuleDirective))
			} else {
				g.Expect(res[0].data).ToNot(ContainSubstring(loadModuleDirective))
			}
		})
	}
}

func TestExecuteMainConfig_Guardrails(t *testing.T) {
	t.Parallel()

	guardrailsOff := dataplane.Configuration{
		GuardrailsEnabled: false,
	}
	guardrailsOn := dataplane.Configuration{
		GuardrailsEnabled: true,
	}
	loadModuleDirective := "load_module modules/libai_guardrails.so;"

	tests := []struct {
		name                   string
		conf                   dataplane.Configuration
		expLoadModuleDirective bool
	}{
		{
			name:                   "guardrails off",
			conf:                   guardrailsOff,
			expLoadModuleDirective: false,
		},
		{
			name:                   "guardrails on",
			conf:                   guardrailsOn,
			expLoadModuleDirective: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			res := executeMainConfig(test.conf, newEmptyMainPolicyGenerator())
			g.Expect(res).To(HaveLen(1))
			g.Expect(res[0].dest).To(Equal(mainIncludesConfigFile))
			if test.expLoadModuleDirective {
				g.Expect(res[0].data).To(ContainSubstring(loadModuleDirective))
			} else {
				g.Expect(res[0].data).ToNot(ContainSubstring(loadModuleDirective))
			}
		})
	}
}

func TestExecuteMainConfig_ExtAuthBody(t *testing.T) {
	t.Parallel()

	extAuthBodyOff := dataplane.Configuration{
		ExtAuthBodyEnabled: false,
	}
	extAuthBodyOn := dataplane.Configuration{
		ExtAuthBodyEnabled: true,
	}
	loadModuleDirective := "load_module modules/libext_auth_body.so;"

	tests := []struct {
		name                   string
		conf                   dataplane.Configuration
		expLoadModuleDirective bool
	}{
		{
			name:                   "extAuthBody off",
			conf:                   extAuthBodyOff,
			expLoadModuleDirective: false,
		},
		{
			name:                   "extAuthBody on",
			conf:                   extAuthBodyOn,
			expLoadModuleDirective: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			res := executeMainConfig(test.conf, newEmptyMainPolicyGenerator())
			g.Expect(res).To(HaveLen(1))
			g.Expect(res[0].dest).To(Equal(mainIncludesConfigFile))
			if test.expLoadModuleDirective {
				g.Expect(res[0].data).To(ContainSubstring(loadModuleDirective))
			} else {
				g.Expect(res[0].data).ToNot(ContainSubstring(loadModuleDirective))
			}
		})
	}
}

func TestExecuteMainConfig_Inference(t *testing.T) {
	t.Parallel()

	inferenceOff := dataplane.Configuration{
		InferenceEnabled: false,
	}
	inferenceOn := dataplane.Configuration{
		InferenceEnabled: true,
	}
	loadModuleDirective := "load_module modules/libinference.so;"

	tests := []struct {
		name                   string
		conf                   dataplane.Configuration
		expLoadModuleDirective bool
	}{
		{
			name:                   "inference off",
			conf:                   inferenceOff,
			expLoadModuleDirective: false,
		},
		{
			name:                   "inference on",
			conf:                   inferenceOn,
			expLoadModuleDirective: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			res := executeMainConfig(test.conf, newEmptyMainPolicyGenerator())
			g.Expect(res).To(HaveLen(1))
			g.Expect(res[0].dest).To(Equal(mainIncludesConfigFile))
			if test.expLoadModuleDirective {
				g.Expect(res[0].data).To(ContainSubstring(loadModuleDirective))
			} else {
				g.Expect(res[0].data).ToNot(ContainSubstring(loadModuleDirective))
			}
		})
	}
}

func TestExecuteMainConfig_Logging(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		expDirective string
		logging      dataplane.Logging
		expectJSON   bool
	}{
		{
			name:         "error log uses default text format when JSON is false",
			logging:      dataplane.Logging{ErrorLevel: "info"},
			expDirective: "error_log stderr info;",
			expectJSON:   false,
		},
		{
			name:         "error log appends json keyword when ErrorLogFormat is json",
			logging:      dataplane.Logging{ErrorLevel: "info", ErrorLogFormat: "json"},
			expDirective: "error_log stderr info json;",
			expectJSON:   true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			res := executeMainConfig(dataplane.Configuration{Logging: test.logging}, newEmptyMainPolicyGenerator())
			g.Expect(res).To(HaveLen(1))
			g.Expect(res[0].dest).To(Equal(mainIncludesConfigFile))
			g.Expect(string(res[0].data)).To(ContainSubstring(test.expDirective))
			if !test.expectJSON {
				g.Expect(string(res[0].data)).ToNot(ContainSubstring("error_log stderr info json"))
			}
		})
	}
}

func newEmptyMainPolicyGenerator() *policiesfakes.GeneratorMock {
	return &policiesfakes.GeneratorMock{
		GenerateForMainFunc: func([]policies.Policy) policies.GenerateResultFiles {
			return nil
		},
	}
}

func TestExecuteMainConfig_Snippets(t *testing.T) {
	t.Parallel()

	conf := dataplane.Configuration{
		MainSnippets: []dataplane.Snippet{
			{
				Name:     "snippet1",
				Contents: "contents1",
			},
			{
				Name:     "snippet2",
				Contents: "contents2",
			},
			{
				Name:     "snippet3",
				Contents: "contents3",
			},
		},
	}

	g := NewWithT(t)

	res := executeMainConfig(conf, newEmptyMainPolicyGenerator())
	g.Expect(res).To(HaveLen(4))

	// sort results by filename
	sort.Slice(
		res, func(i, j int) bool {
			return res[i].dest < res[j].dest
		},
	)

	/*
		Order of files:
		/etc/nginx/includes/snippet1.conf
		/etc/nginx/includes/snippet2.conf
		/etc/nginx/includes/snippet3.conf
		/etc/nginx/main-includes/main.conf
	*/

	g.Expect(res[0].dest).To(Equal("/etc/nginx/includes/snippet1.conf"))
	g.Expect(string(res[0].data)).To(ContainSubstring("contents1"))

	g.Expect(res[1].dest).To(Equal("/etc/nginx/includes/snippet2.conf"))
	g.Expect(string(res[1].data)).To(ContainSubstring("contents2"))

	g.Expect(res[2].dest).To(Equal("/etc/nginx/includes/snippet3.conf"))
	g.Expect(string(res[2].data)).To(ContainSubstring("contents3"))

	g.Expect(res[3].dest).To(Equal(mainIncludesConfigFile))
}

func TestGenerateMgmtFiles_NoPlus(t *testing.T) {
	t.Parallel()

	gen := GeneratorImpl{}
	configFiles := gen.generateMgmtFiles(logr.Discard(), dataplane.Configuration{})

	g := NewWithT(t)
	g.Expect(configFiles).To(BeNil())
}

func TestGenerateMgmtFiles_Panic(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	gen := GeneratorImpl{plus: true}

	// panics if JWT token is not set in the AuxiliarySecrets map
	g.Expect(func() {
		gen.generateMgmtFiles(logr.Discard(), dataplane.Configuration{})
	}).To(Panic())
}

func TestGenerateMgmtFiles_Secrets(t *testing.T) {
	t.Parallel()

	tests := []struct {
		usageReportCfg   *ngfConfig.UsageReportConfig
		auxiliarySecrets map[graph.SecretFileType][]byte
		name             string
		expFileNames     []string
		expMgmtContains  []string
		expMgmtExcludes  []string
		expFileCount     int
	}{
		{
			name: "token only",
			usageReportCfg: &ngfConfig.UsageReportConfig{
				Endpoint: "test-endpoint",
			},
			auxiliarySecrets: map[graph.SecretFileType][]byte{
				graph.PlusReportJWTToken: []byte("jwt-token"),
			},
			// token, deployment ctx, mgmt.conf
			expFileCount: 3,
		},
		{
			name: "all SSL secrets",
			usageReportCfg: &ngfConfig.UsageReportConfig{
				Endpoint: "test-endpoint",
			},
			auxiliarySecrets: map[graph.SecretFileType][]byte{
				graph.PlusReportJWTToken:             []byte("jwt-token"),
				graph.PlusReportCACertificate:        []byte("ca-cert"),
				graph.PlusReportClientSSLCertificate: []byte("client-cert"),
				graph.PlusReportClientSSLKey:         []byte("client-key"),
			},
			expFileCount: 6,
			expFileNames: []string{
				secretsFolder + "/" + secrets.LicenseJWTKey,
				MgmtCAFile,
				MgmtClientSSLCertFile,
				MgmtClientSSLKeyFile,
				mainIncludesFolder + "/deployment_ctx.json",
				mgmtIncludesFile,
			},
		},
		{
			name: "proxy host with credentials",
			usageReportCfg: &ngfConfig.UsageReportConfig{
				ProxyHost: "proxy.example.com:3128",
			},
			auxiliarySecrets: map[graph.SecretFileType][]byte{
				graph.PlusReportJWTToken:      []byte("jwt-token"),
				graph.PlusReportProxyUsername: []byte("myuser"),
				graph.PlusReportProxyPassword: []byte("mypass"),
			},
			// token, deployment ctx, mgmt.conf
			expFileCount: 3,
			expMgmtContains: []string{
				"proxy proxy.example.com:3128;",
				`proxy_username "myuser";`,
				`proxy_password "mypass";`,
			},
		},
		{
			name: "proxy credentials with special characters are quoted and escaped",
			usageReportCfg: &ngfConfig.UsageReportConfig{
				ProxyHost: "proxy.example.com:3128",
			},
			auxiliarySecrets: map[graph.SecretFileType][]byte{
				graph.PlusReportJWTToken:      []byte("jwt-token"),
				graph.PlusReportProxyUsername: []byte(`user name`),
				graph.PlusReportProxyPassword: []byte(`pass;word\with"quotes`),
			},
			// token, deployment ctx, mgmt.conf
			expFileCount: 3,
			expMgmtContains: []string{
				`proxy_username "user name";`,
				`proxy_password "pass;word\\with\"quotes";`,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gen := GeneratorImpl{
				plus:              true,
				usageReportConfig: test.usageReportCfg,
			}
			conf := dataplane.Configuration{AuxiliarySecrets: test.auxiliarySecrets}

			configApplyFiles := gen.generateMgmtFiles(logr.Discard(), conf)

			g.Expect(configApplyFiles).To(HaveLen(test.expFileCount))

			if len(test.expFileNames) > 0 {
				fileNames := make([]string, 0, len(configApplyFiles))
				for _, f := range configApplyFiles {
					fileNames = append(fileNames, f.Meta.Name)
				}
				g.Expect(fileNames).To(ContainElements(test.expFileNames))
			}

			var mgmtConf string
			for _, f := range configApplyFiles {
				if f.Meta.Name == mgmtIncludesFile {
					mgmtConf = string(f.Contents)
					g.Expect(f.Meta.Permissions).To(Equal(file.SecretFileMode))
					break
				}
			}
			for _, s := range test.expMgmtContains {
				g.Expect(mgmtConf).To(ContainSubstring(s))
			}
			for _, s := range test.expMgmtExcludes {
				g.Expect(mgmtConf).NotTo(ContainSubstring(s))
			}
		})
	}
}

func TestExecuteMainConfig_WorkerConnections(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                 string
		expWorkerConnections string
		conf                 dataplane.Configuration
	}{
		{
			name: "custom worker connections",
			conf: dataplane.Configuration{
				WorkerConnections: 2048,
			},
			expWorkerConnections: "worker_connections 2048;",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			res := executeMainConfig(test.conf, newEmptyMainPolicyGenerator())
			g.Expect(res).To(HaveLen(1))
			g.Expect(res[0].dest).To(Equal(mainIncludesConfigFile))
			g.Expect(string(res[0].data)).To(ContainSubstring("error_log stderr"))
		})
	}
}

func TestExecuteMainConfig_WorkerProcesses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		expWorkerProcess string
		conf             dataplane.Configuration
	}{
		{
			name:             "custom worker processes",
			conf:             dataplane.Configuration{WorkerProcesses: "4"},
			expWorkerProcess: "worker_processes 4;",
		},
		{
			name:             "default worker processes",
			conf:             dataplane.Configuration{WorkerProcesses: dataplane.DefaultWorkerProcesses},
			expWorkerProcess: "worker_processes auto;",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			res := executeMainConfig(test.conf, newEmptyMainPolicyGenerator())
			g.Expect(res).To(HaveLen(1))
			g.Expect(res[0].dest).To(Equal(mainIncludesConfigFile))
			g.Expect(string(res[0].data)).To(ContainSubstring(test.expWorkerProcess))
		})
	}
}

func TestExecuteMainConfig_WorkerRlimitNofile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		expDirective string
		conf         dataplane.Configuration
		expOmitted   bool
	}{
		{
			name:         "custom worker_rlimit_nofile",
			conf:         dataplane.Configuration{WorkerRlimitNofile: helpers.GetPointer[int32](3124)},
			expDirective: "worker_rlimit_nofile 3124;",
		},
		{
			name:       "unset worker_rlimit_nofile is omitted",
			conf:       dataplane.Configuration{},
			expOmitted: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			res := executeMainConfig(test.conf, newEmptyMainPolicyGenerator())
			g.Expect(res).To(HaveLen(1))
			g.Expect(res[0].dest).To(Equal(mainIncludesConfigFile))

			if test.expOmitted {
				g.Expect(string(res[0].data)).ToNot(ContainSubstring("worker_rlimit_nofile"))
			} else {
				g.Expect(string(res[0].data)).To(ContainSubstring(test.expDirective))
			}
		})
	}
}

func TestExecuteEventsConfig_WorkerConnections(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                 string
		expWorkerConnections string
		conf                 dataplane.Configuration
	}{
		{
			name: "custom worker connections",
			conf: dataplane.Configuration{
				WorkerConnections: 2048,
			},
			expWorkerConnections: "worker_connections 2048;",
		},
		{
			name: "default worker connections",
			conf: dataplane.Configuration{
				WorkerConnections: dataplane.DefaultWorkerConnections,
			},
			expWorkerConnections: "worker_connections 1024;",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			res := executeEventsConfig(test.conf)
			g.Expect(res).To(HaveLen(1))
			g.Expect(res[0].dest).To(Equal(eventsIncludesConfigFile))
			g.Expect(string(res[0].data)).To(ContainSubstring(test.expWorkerConnections))
		})
	}
}

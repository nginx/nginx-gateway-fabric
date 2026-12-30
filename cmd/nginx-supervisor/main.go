// Command nginx-supervisor is the entrypoint of the NGINX data plane container. It starts and supervises
// NGINX and NGINX Agent.
package main

import (
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	debug := flag.Bool("debug", false, "Run the nginx-debug binary instead of nginx.")
	flag.Parse()

	nginxBinary := "/usr/sbin/nginx"
	if *debug {
		nginxBinary = "/usr/sbin/nginx-debug"
	}

	var touchFiles []string
	if os.Getenv("USE_NAP_WAF") == "true" {
		touchFiles = []string{
			"/opt/app_protect/bd_config/policy_path.map",
			"/opt/app_protect/config/config_set.json",
		}
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGQUIT)

	os.Exit(runSupervisor(
		config{
			logger:         slog.New(slog.NewTextHandler(os.Stdout, nil)),
			nginxBinary:    nginxBinary,
			agentBinary:    "/usr/bin/nginx-agent",
			socketDir:      "/var/run/nginx",
			pidFiles:       []string{"/var/run/nginx.pid", "/var/run/nginx/nginx.pid"},
			touchFiles:     touchFiles,
			agentEnv:       []string{"GOMEMLIMIT=150MiB", "GOGC=75"},
			pidFileTimeout: 30 * time.Second,
			pollInterval:   time.Second,
		},
		signals,
	))
}

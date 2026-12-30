package main

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	. "github.com/onsi/gomega"
)

const (
	helperEnv     = "SUPERVISOR_TEST_HELPER"
	recordEnv     = "SUPERVISOR_TEST_RECORD"
	pidFileEnv    = "SUPERVISOR_TEST_PID_FILE"
	nginxModeEnv  = "SUPERVISOR_TEST_NGINX_MODE"
	agentReady    = "agent:ready"
	nginxReady    = "nginx:ready"
	nginxNoPidSet = "no-pid"
)

// TestMain lets the test binary act as fake nginx and nginx-agent processes.
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		runHelper()
		return
	}

	os.Exit(m.Run())
}

// runHelper acts as nginx when started with "-g", otherwise as nginx-agent.
// It records received signals, exits 0 on SIGTERM/SIGQUIT, and exits with a role-specific code on SIGUSR1.
func runHelper() {
	role, usr1Code := "agent", 7
	if len(os.Args) > 1 && os.Args[1] == "-g" {
		role, usr1Code = "nginx", 3
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGUSR1)

	if role == "nginx" {
		if os.Getenv(nginxModeEnv) == nginxNoPidSet {
			record(nginxReady)
		} else if err := os.WriteFile( //nolint:gosec // path is set by the test
			os.Getenv(pidFileEnv), []byte(strconv.Itoa(os.Getpid())), 0o600,
		); err != nil {
			os.Exit(100)
		}
	}

	if role == "agent" {
		record(fmt.Sprintf("%s:%d:%s", agentReady, os.Getpid(), os.Getenv("GOMEMLIMIT")))
	}

	sig := <-signals
	if sig == syscall.SIGUSR1 {
		os.Exit(usr1Code)
	}

	record(role + ":" + sig.String())
	os.Exit(0)
}

func record(line string) {
	f, err := os.OpenFile( //nolint:gosec // path is set by the test
		os.Getenv(recordEnv), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600,
	)
	if err != nil {
		os.Exit(101)
	}

	_, err = fmt.Fprintln(f, line)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		os.Exit(102)
	}
}

func readRecord(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	return strings.Fields(string(data))
}

func TestRunSupervisor(t *testing.T) {
	tests := []struct {
		// act triggers the shutdown once the fake processes are ready.
		act          func(signals chan<- os.Signal, nginxPID, agentPID int)
		name         string
		nginxMode    string
		expRecord    []string
		expExitCode  int
		expAgentRuns bool
	}{
		{
			name: "SIGTERM stops nginx-agent then nginx",
			act: func(signals chan<- os.Signal, _, _ int) {
				signals <- syscall.SIGTERM
			},
			expAgentRuns: true,
			expRecord:    []string{"agent:terminated", "nginx:terminated"},
			expExitCode:  0,
		},
		{
			name: "SIGQUIT stops nginx-agent then nginx",
			act: func(signals chan<- os.Signal, _, _ int) {
				signals <- syscall.SIGQUIT
			},
			expAgentRuns: true,
			expRecord:    []string{"agent:quit", "nginx:quit"},
			expExitCode:  0,
		},
		{
			name: "nginx-agent exit gracefully stops nginx and returns the agent exit code",
			act: func(_ chan<- os.Signal, _, agentPID int) {
				_ = syscall.Kill(agentPID, syscall.SIGUSR1)
			},
			expAgentRuns: true,
			expRecord:    []string{"nginx:quit"},
			expExitCode:  7,
		},
		{
			name: "nginx exit stops nginx-agent and returns 1",
			act: func(_ chan<- os.Signal, nginxPID, _ int) {
				_ = syscall.Kill(nginxPID, syscall.SIGUSR1)
			},
			expAgentRuns: true,
			expRecord:    []string{"agent:terminated"},
			expExitCode:  1,
		},
		{
			name:        "missing nginx PID file times out and returns 1",
			nginxMode:   nginxNoPidSet,
			act:         func(chan<- os.Signal, int, int) {},
			expRecord:   []string{"nginx:terminated"},
			expExitCode: 1,
		},
		{
			name:      "signal while waiting for the nginx PID file stops nginx",
			nginxMode: nginxNoPidSet,
			act: func(signals chan<- os.Signal, _, _ int) {
				signals <- syscall.SIGQUIT
			},
			expRecord:   []string{"nginx:quit"},
			expExitCode: 0,
		},
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			g := NewWithT(t)

			dir := t.TempDir()
			recordFile := filepath.Join(dir, "record")
			pidFile := filepath.Join(dir, "nginx.pid")
			socket := filepath.Join(dir, "stale.sock")
			touchFile := filepath.Join(dir, "touched")

			g.Expect(os.WriteFile(socket, nil, 0o600)).To(Succeed())

			t.Setenv(helperEnv, "1")
			t.Setenv(recordEnv, recordFile)
			t.Setenv(pidFileEnv, pidFile)
			t.Setenv(nginxModeEnv, test.nginxMode)

			timeout := time.Minute
			if test.nginxMode == nginxNoPidSet && test.expExitCode != 0 {
				timeout = 2 * time.Second
			}

			cfg := config{
				logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
				nginxBinary:    self,
				agentBinary:    self,
				socketDir:      dir,
				pidFiles:       []string{filepath.Join(dir, "missing.pid"), pidFile},
				touchFiles:     []string{touchFile},
				agentEnv:       []string{"GOMEMLIMIT=150MiB"},
				pidFileTimeout: timeout,
				pollInterval:   10 * time.Millisecond,
			}

			signals := make(chan os.Signal, 1)
			exitCodes := make(chan int, 1)
			go func() {
				exitCodes <- runSupervisor(cfg, signals)
			}()

			var ready []string
			g.Eventually(func() []string {
				ready = readRecord(recordFile)
				return ready
			}).WithTimeout(10 * time.Second).Should(HaveLen(1))

			var nginxPID, agentPID int
			if test.expAgentRuns {
				parts := strings.Split(ready[0], ":")
				g.Expect(parts).To(HaveLen(4))
				g.Expect(parts[3]).To(Equal("150MiB"))
				agentPID, err = strconv.Atoi(parts[2])
				g.Expect(err).ToNot(HaveOccurred())

				pid, err := os.ReadFile(pidFile)
				g.Expect(err).ToNot(HaveOccurred())
				nginxPID, err = strconv.Atoi(string(pid))
				g.Expect(err).ToNot(HaveOccurred())
			} else {
				g.Expect(ready[0]).To(Equal(nginxReady))
			}

			test.act(signals, nginxPID, agentPID)

			g.Eventually(exitCodes).WithTimeout(10 * time.Second).Should(Receive(Equal(test.expExitCode)))

			g.Expect(readRecord(recordFile)[1:]).To(Equal(test.expRecord))

			g.Expect(socket).ToNot(BeAnExistingFile())
			g.Expect(touchFile).To(BeAnExistingFile())
		})
	}
}

func TestRunSupervisor_StartFailures(t *testing.T) {
	tests := []struct {
		name        string
		nginxBinary string
		agentBinary string
		socketDir   string
	}{
		{
			name:        "nginx fails to start",
			nginxBinary: "/does/not/exist",
		},
		{
			name:        "nginx-agent fails to start",
			agentBinary: "/does/not/exist",
		},
		{
			name:      "invalid socket dir pattern",
			socketDir: "[",
		},
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			g := NewWithT(t)

			dir := t.TempDir()
			pidFile := filepath.Join(dir, "nginx.pid")

			t.Setenv(helperEnv, "1")
			t.Setenv(recordEnv, filepath.Join(dir, "record"))
			t.Setenv(pidFileEnv, pidFile)

			cfg := config{
				logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
				nginxBinary:    self,
				agentBinary:    self,
				socketDir:      dir,
				pidFiles:       []string{pidFile},
				pidFileTimeout: time.Minute,
				pollInterval:   10 * time.Millisecond,
			}
			if test.nginxBinary != "" {
				cfg.nginxBinary = test.nginxBinary
			}
			if test.agentBinary != "" {
				cfg.agentBinary = test.agentBinary
			}
			if test.socketDir != "" {
				cfg.socketDir = test.socketDir
			}

			g.Expect(runSupervisor(cfg, make(chan os.Signal))).To(Equal(failureExitCode))
		})
	}
}

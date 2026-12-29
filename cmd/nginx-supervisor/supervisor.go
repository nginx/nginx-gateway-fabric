package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

const failureExitCode = 1

type config struct {
	logger      *slog.Logger
	nginxBinary string
	agentBinary string
	// socketDir is cleared of stale NGINX sockets before NGINX starts.
	socketDir string
	// pidFiles are the paths where NGINX may write its master process PID.
	pidFiles []string
	// touchFiles are created, if missing, before NGINX starts.
	touchFiles     []string
	agentEnv       []string
	pidFileTimeout time.Duration
	pollInterval   time.Duration
}

type supervisor struct {
	sigchld chan os.Signal
	exited  map[int]int
	cfg     config
}

// runSupervisor starts NGINX, waits for its PID file, then starts NGINX Agent, and returns the container exit code.
//
// A signal received on signals is sent to NGINX Agent and then NGINX, and 0 is returned once both have exited.
// If NGINX Agent exits, NGINX is gracefully stopped and the exit code of NGINX Agent is returned.
// If NGINX exits, NGINX Agent is stopped and 1 is returned.
// Orphaned processes are also reaped, since this runs as PID 1.
func runSupervisor(cfg config, signals <-chan os.Signal) int {
	s := &supervisor{
		cfg:     cfg,
		sigchld: make(chan os.Signal, 1),
		exited:  make(map[int]int),
	}

	signal.Notify(s.sigchld, syscall.SIGCHLD)
	defer signal.Stop(s.sigchld)

	return s.run(signals)
}

func (s *supervisor) run(signals <-chan os.Signal) int {
	log := s.cfg.logger

	if err := s.prepare(); err != nil {
		log.Error("Failed to prepare the container", "error", err)
		return failureExitCode
	}

	log.Info("Starting nginx", "binary", s.cfg.nginxBinary)
	nginxPID, err := start(s.cfg.nginxBinary, []string{"-g", "daemon off;"}, nil)
	if err != nil {
		log.Error("Failed to start nginx", "error", err)
		return failureExitCode
	}

	if code, done := s.waitForPidFile(nginxPID, signals); done {
		return code
	}

	log.Info("Starting nginx-agent", "binary", s.cfg.agentBinary)
	agentPID, err := start(s.cfg.agentBinary, nil, s.cfg.agentEnv)
	if err != nil {
		log.Error("Failed to start nginx-agent", "error", err)
		s.stop(nginxPID, syscall.SIGQUIT)
		return failureExitCode
	}

	return s.supervise(nginxPID, agentPID, signals)
}

// prepare removes stale sockets and creates the files that must exist before NGINX starts.
func (s *supervisor) prepare() error {
	sockets, err := filepath.Glob(filepath.Join(s.cfg.socketDir, "*.sock"))
	if err != nil {
		return err
	}

	for _, socket := range sockets {
		if err := os.RemoveAll(socket); err != nil {
			return fmt.Errorf("failed to remove socket: %w", err)
		}
	}

	for _, name := range s.cfg.touchFiles {
		f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("failed to create file: %w", err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("failed to close file: %w", err)
		}
	}

	return nil
}

// waitForPidFile waits for NGINX to write its PID file. If done is true, the supervisor must exit with code.
func (s *supervisor) waitForPidFile(nginxPID int, signals <-chan os.Signal) (code int, done bool) {
	ticker := time.NewTicker(s.cfg.pollInterval)
	defer ticker.Stop()

	deadline := time.After(s.cfg.pidFileTimeout)

	for !s.pidFileExists() {
		select {
		case sig := <-signals:
			s.cfg.logger.Info("Received signal, stopping nginx", "signal", sig)
			s.stop(nginxPID, toSyscall(sig))
			return 0, true
		case <-s.sigchld:
			s.reap()
			if _, exited := s.exited[nginxPID]; exited {
				s.cfg.logger.Error("nginx exited before writing its PID file")
				return failureExitCode, true
			}
		case <-deadline:
			s.cfg.logger.Error("Couldn't find nginx master process")
			s.stop(nginxPID, syscall.SIGTERM)
			return failureExitCode, true
		case <-ticker.C:
		}
	}

	return 0, false
}

func (s *supervisor) pidFileExists() bool {
	for _, name := range s.cfg.pidFiles {
		if _, err := os.Stat(name); err == nil {
			return true
		}
	}

	return false
}

// supervise waits until a signal is received or either process exits, then stops the other process.
func (s *supervisor) supervise(nginxPID, agentPID int, signals <-chan os.Signal) int {
	log := s.cfg.logger

	for {
		select {
		case sig := <-signals:
			log.Info("Received signal, stopping nginx-agent and nginx", "signal", sig)
			s.stop(agentPID, toSyscall(sig))
			s.stop(nginxPID, toSyscall(sig))
			return 0
		case <-s.sigchld:
		case <-time.After(s.cfg.pollInterval):
		}

		s.reap()

		if _, exited := s.exited[nginxPID]; exited {
			log.Error("nginx master process has stopped, stopping nginx-agent")
			s.stop(agentPID, syscall.SIGTERM)
			return failureExitCode
		}

		if code, exited := s.exited[agentPID]; exited {
			log.Info("nginx-agent process has stopped, stopping nginx", "exitCode", code)
			s.stop(nginxPID, syscall.SIGQUIT)
			return code
		}
	}
}

// stop sends sig to pid and waits for it to exit.
func (s *supervisor) stop(pid int, sig syscall.Signal) {
	if _, exited := s.exited[pid]; exited {
		return
	}

	if err := syscall.Kill(pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
		s.cfg.logger.Error("Failed to signal process", "pid", pid, "signal", sig, "error", err)
	}

	for {
		s.reap()
		if _, exited := s.exited[pid]; exited {
			return
		}

		select {
		case <-s.sigchld:
		case <-time.After(s.cfg.pollInterval):
		}
	}
}

// reap collects the exit status of all exited children, including orphans re-parented to PID 1.
func (s *supervisor) reap() {
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil || pid <= 0 {
			return
		}

		s.exited[pid] = exitCode(ws)
	}
}

func exitCode(ws syscall.WaitStatus) int {
	if ws.Signaled() {
		return 128 + int(ws.Signal())
	}

	return ws.ExitStatus()
}

func toSyscall(sig os.Signal) syscall.Signal {
	if s, ok := sig.(syscall.Signal); ok {
		return s
	}

	return syscall.SIGTERM
}

// start starts binary without waiting for it. The supervisor reaps it instead of exec.Cmd.Wait.
func start(binary string, args, extraEnv []string) (int, error) {
	cmd := exec.CommandContext(context.Background(), binary, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(), extraEnv...)

	if err := cmd.Start(); err != nil {
		return 0, err
	}

	pid := cmd.Process.Pid
	if err := cmd.Process.Release(); err != nil {
		return 0, err
	}

	return pid, nil
}

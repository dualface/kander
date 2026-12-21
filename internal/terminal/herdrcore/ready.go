package herdrcore

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
)

type SocketEnv struct {
	Getenv   func(string) string
	ReadFile func(string) ([]byte, error)
	IsDir    func(string) bool
	UID      int
}

func SystemSocketEnv() SocketEnv {
	return SocketEnv{
		Getenv:   os.Getenv,
		ReadFile: os.ReadFile,
		IsDir: func(path string) bool {
			info, err := os.Stat(path)
			return err == nil && info.IsDir()
		},
		UID: os.Getuid(),
	}
}

var (
	configSocketKey      = regexp.MustCompile(`^(?:socket|"socket"|'socket')\s*=(.*)$`)
	configSocketValue    = regexp.MustCompile(`^\s*(?:"([^"\\]*)"|'([^']*)')\s*(?:#.*)?$`)
	WindowsStatusTimeout = 5 * time.Second
)

func ResolveSocket(env SocketEnv) (string, error) {
	if socket := env.Getenv("HC_SOCKET"); socket != "" {
		return socket, nil
	}
	session := strings.TrimSpace(env.Getenv("HC_SESSION"))
	if session == "" {
		session = "default"
	}
	home := env.Getenv("HOME")
	if home == "" {
		home = "/"
	}
	xdg := func(name, fallback string) string {
		if value := env.Getenv(name); value != "" {
			return value
		}
		return filepath.Join(home, fallback)
	}
	socket, err := configuredSocket(env, filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "herdr-core", "config.toml"))
	if err != nil || socket != "" {
		return socket, err
	}
	run := env.Getenv("XDG_RUNTIME_DIR")
	if candidate := "/run/user/" + strconv.Itoa(env.UID); run == "" && env.IsDir(candidate) {
		run = candidate
	}
	if run != "" {
		return filepath.Join(run, "herdr-core", session+".sock"), nil
	}
	return filepath.Join(xdg("XDG_STATE_HOME", ".local/state"), "herdr-core", session, session+".sock"), nil
}

func configuredSocket(env SocketEnv, path string) (string, error) {
	data, err := env.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			break
		}
		key := configSocketKey.FindStringSubmatch(line)
		if key == nil {
			continue
		}
		value := configSocketValue.FindStringSubmatch(key[1])
		if value == nil {
			return "", errors.New(config.Text("herdr_core.doctor_socket_unreadable", path))
		}
		return value[1] + value[2], nil
	}
	return "", scanner.Err()
}

func ProbeServerSocket(env SocketEnv) string {
	return ProbeServerSocketContext(context.Background(), env)
}

func ProbeServerSocketContext(ctx context.Context, env SocketEnv) string {
	socket, err := ResolveSocket(env)
	if err != nil {
		return err.Error()
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return config.Text("herdr_core.doctor_no_core", socket, err.Error())
	}
	_ = conn.Close()
	return ""
}

type WindowsStatusResult struct {
	Running     bool
	Unavailable bool
	Detail      string
}

func ProbeWindowsStatus(ctx context.Context, program string, run terminal.Runner) WindowsStatusResult {
	if run == nil {
		run = terminal.ProbeRunner
	}
	result, err := run(ctx, program, []string{"server", "status", "--json"})
	if err != nil {
		return WindowsStatusResult{Detail: probe.FailureDetail(err)}
	}
	if result.Code == 0 {
		var running struct {
			PID *int64 `json:"pid"`
		}
		if json.Unmarshal([]byte(result.Stdout), &running) == nil && running.PID != nil {
			return WindowsStatusResult{Running: true}
		}
	} else {
		for _, output := range []string{result.Stderr, result.Stdout} {
			var failed struct {
				Error struct {
					Kind    string `json:"kind"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(output), &failed) == nil && failed.Error.Kind == "unavailable" {
				return WindowsStatusResult{Unavailable: true, Detail: failed.Error.Message}
			}
		}
	}
	return WindowsStatusResult{Detail: strings.TrimSpace(result.Stderr + result.Stdout)}
}

func BackgroundReady(ctx context.Context, call terminal.HookCall) terminal.HookResult {
	if call.Values["windows"] == "true" {
		probeCtx, cancel := context.WithTimeout(ctx, WindowsStatusTimeout)
		defer cancel()
		status := ProbeWindowsStatus(probeCtx, call.Conn.Program, call.Conn.Run)
		if status.Running {
			return terminal.HookResult{Status: terminal.HookOK}
		}
		if status.Unavailable {
			return degraded("herdr_core.doctor_status_unavailable", status.Detail)
		}
		return degraded("herdr_core.doctor_status_undecidable", status.Detail)
	}
	env := SystemSocketEnv()
	if call.Getenv != nil {
		env.Getenv = call.Getenv
	}
	if down := ProbeServerSocketContext(ctx, env); down != "" {
		return terminal.HookResult{Status: terminal.HookDegraded, Note: down}
	}
	return terminal.HookResult{Status: terminal.HookOK}
}

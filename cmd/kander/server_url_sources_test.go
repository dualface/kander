package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
)

// sourcesCLIEnv binds a scope config.json to target and project demo, in
// English, with a private client home, data directory and working directory
// (no project overlay).
func sourcesCLIEnv(t *testing.T, target string) {
	t.Helper()
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	t.Chdir(t.TempDir())
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(config.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Server.URL = target
	cfg.Project.Name = "demo"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
}

// closedLoopback is a loopback URL nothing listens on.
func closedLoopback(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	return "http://" + address
}

// jsonError decodes the error object of a --json failure.
func jsonError(t *testing.T, stderr string) command.Notice {
	t.Helper()
	var out struct{ Error command.Notice }
	if err := json.Unmarshal([]byte(stderr), &out); err != nil {
		t.Fatalf("stderr is no error object: %v %q", err, stderr)
	}
	return out.Error
}

func TestServerCommandsNameServerURLSources(t *testing.T) {
	target := closedLoopback(t)
	sourcesCLIEnv(t, target)
	notRunning := config.WithServerURLSources(config.Text("server.not_running", target), target, "")

	status := runKander(t, "server", "status")
	if status.code != 1 || status.stderr != notRunning+"\n" {
		t.Fatalf("status exit=%d\nstderr:\n%s\nwant:\n%s", status.code, status.stderr, notRunning)
	}
	statusJSON := runKander(t, "--json", "server", "status")
	if e := jsonError(t, statusJSON.stderr); statusJSON.code != 1 || e.Code != "server_not_running" || e.Message != notRunning {
		t.Fatalf("status --json exit=%d %+v", statusJSON.code, e)
	}

	stop := runKander(t, "server", "stop")
	if stop.code != 0 || stop.stdout != notRunning+"\n" {
		t.Fatalf("stop exit=%d\nstdout:\n%s\nwant:\n%s", stop.code, stop.stdout, notRunning)
	}

	_, cause := (servicectl.Controller{}).Restart(context.Background(), target)
	if !client.IsUnreachable(cause) {
		t.Fatalf("restart of a stopped server: %v", cause)
	}
	failed := config.WithServerURLSources(config.Text("server.command_failed", cause), target, "")
	restart := runKander(t, "server", "restart")
	if restart.code != 1 || restart.stderr != failed+"\n" {
		t.Fatalf("restart exit=%d\nstderr:\n%s\nwant:\n%s", restart.code, restart.stderr, failed)
	}
	code, _ := command.Describe(cause)
	restartJSON := runKander(t, "--json", "server", "restart")
	if e := jsonError(t, restartJSON.stderr); restartJSON.code != 1 || e.Code != code || e.Message != failed {
		t.Fatalf("restart --json exit=%d %+v want code %s", restartJSON.code, e, code)
	}
}

func TestServerRestartLocalOnlyKeepsItsText(t *testing.T) {
	sourcesCLIEnv(t, "http://192.0.2.1:7979")
	cause := errors.New(config.Text("server.local_only"))
	want := config.Text("server.command_failed", cause)
	restart := runKander(t, "server", "restart")
	if restart.code != 1 || restart.stderr != want+"\n" {
		t.Fatalf("restart exit=%d\nstderr:\n%s\nwant:\n%s", restart.code, restart.stderr, want)
	}
	code, _ := command.Describe(cause)
	restartJSON := runKander(t, "--json", "server", "restart")
	if e := jsonError(t, restartJSON.stderr); restartJSON.code != 1 || e.Code != code || e.Message != want {
		t.Fatalf("restart --json exit=%d %+v want code %s message %q", restartJSON.code, e, code, want)
	}
}

func TestHostListNamesServerURLSources(t *testing.T) {
	target := closedLoopback(t)
	sourcesCLIEnv(t, target)
	c, err := client.New(target, "sources-test")
	if err != nil {
		t.Fatal(err)
	}
	_, cause := c.Hosts(context.Background())
	if !client.IsUnreachable(cause) {
		t.Fatalf("hosts of a stopped server: %v", cause)
	}
	code, message := command.Describe(cause)
	want := config.WithServerURLSources(message, target, "")
	list := runKander(t, "--json", "host", "list")
	if e := jsonError(t, list.stderr); list.code != 1 || e.Code != code || e.Message != want {
		t.Fatalf("host list exit=%d %+v\nwant code %s message:\n%s", list.code, e, code, want)
	}
	plain := runKander(t, "host", "list")
	if plain.code != 1 || !strings.Contains(plain.stderr, want) {
		t.Fatalf("host list exit=%d\nstderr:\n%s\nwant:\n%s", plain.code, plain.stderr, want)
	}
}

func TestHostListServerErrorKeepsItsText(t *testing.T) {
	hs := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(hs.Close)
	sourcesCLIEnv(t, hs.URL)
	list := runKander(t, "--json", "host", "list")
	if e := jsonError(t, list.stderr); list.code != 1 || e.Code != remote.CodeStartOrderUnsupported || e.Message != config.Text("host.server_unsupported") {
		t.Fatalf("host list exit=%d %+v", list.code, e)
	}
}

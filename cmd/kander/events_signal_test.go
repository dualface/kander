//go:build !windows

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
)

const eventsSignalChildArgs = "KANDER_EVENTS_SIGNAL_CHILD_ARGS"

func TestEventsTailSignalChild(t *testing.T) {
	args := os.Getenv(eventsSignalChildArgs)
	if args == "" {
		t.Skip("child of TestEventsTailInterruptExitsZero")
	}
	os.Exit(cli.Run(append([]string{"kander", "--lang", "en"}, strings.Fields(args)...)))
}

func TestEventsTailInterruptExitsZero(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{
		DataDir:       t.TempDir(),
		TTL:           20 * time.Second,
		RenewInterval: time.Second,
		Logger:        logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)

	admin, err := client.New(httpSrv.URL, "signal-admin")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := admin.Register(t.Context(), "signal-demo", "https://example.com/signal-demo.git")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Project(proj.ID).NewTask(t.Context(), "", api.NewTask{
		Type:     "chore",
		Slug:     "sig-task",
		Title:    "Signal task",
		Language: "en",
	}); err != nil {
		t.Fatal(err)
	}

	since := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	home := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestEventsTailSignalChild$")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"HOME="+home,
		"USERPROFILE="+home,
		config.EnvConfig+"="+filepath.Join(home, "config.json"),
		remote.EnvClientHome+"="+filepath.Join(home, "client-home"),
		eventsSignalChildArgs+"=events tail --server "+httpSrv.URL+" --all-projects --since "+since+" --json",
	)
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()

	reader := bufio.NewReader(stdoutPipe)
	first := make(chan string, 1)
	go func() {
		line, _ := reader.ReadString('\n')
		first <- line
	}()

	select {
	case line := <-first:
		var ev api.Event
		if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &ev); err != nil {
			t.Fatalf("first line not valid event json %q: %v", line, err)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for first event line; stderr=%s", stderrBuf.String())
	}

	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _ = io.ReadAll(reader)
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("events tail did not exit 0 on SIGINT: %v; stderr=%q", err, stderrBuf.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("events tail did not exit after SIGINT; stderr=%q", stderrBuf.String())
	}
	if strings.TrimSpace(stderrBuf.String()) != "" {
		t.Fatalf("unexpected stderr on clean SIGINT exit: %q", stderrBuf.String())
	}
}

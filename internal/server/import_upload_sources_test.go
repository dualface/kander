package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
)

// A remote import target that cannot be reached names the server.url sources
// through config.WithServerURLSources; the code stays.
func TestRemoteImportUnreachableNamesServerURLSources(t *testing.T) {
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	const target = "http://boards.example.invalid"
	refused := errors.New("connect: connection refused")
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, refused }}
	client.SetDefaultTransport(transport)
	t.Cleanup(func() { client.SetDefaultTransport(nil) })
	t.Chdir(t.TempDir())
	configPath := filepath.Join(t.TempDir(), "config.json")
	if _, err := config.UpdateAt(configPath, func(cfg *config.Config) error {
		cfg.Server.URL = target
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.EnvConfig, configPath)
	useImportTarget(t, target)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	source := v1Board(t)
	_, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewImportCommand(), "--json", "--project", "demo", "--from", source)
	})
	var out struct{ Error command.Notice }
	if err := json.Unmarshal([]byte(stderr), &out); err != nil || stdout != "" {
		t.Fatalf("stdout=%q stderr=%q err=%v", stdout, stderr, err)
	}
	cause, _, found := strings.Cut(out.Error.Message, "\n")
	if !found || !strings.Contains(cause, refused.Error()) {
		t.Fatalf("message:\n%s", out.Error.Message)
	}
	want := config.WithServerURLSources(cause, target, "")
	code, _ := command.Describe(&client.TransportError{Err: refused})
	if out.Error.Message != want || out.Error.Code != code {
		t.Fatalf("code=%s want %s\nmessage:\n%s\nwant:\n%s", out.Error.Code, code, out.Error.Message, want)
	}
}

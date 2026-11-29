package remote

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

// sourcesFixture pins English, points the scope file at a temporary config.json
// with scopeURL and the project gate (no server key when empty), and returns a Git repository with a
// project overlay holding overlayURL (no overlay when empty).
func sourcesFixture(t *testing.T, scopeURL, overlayURL string) (scope, repo, overlay string) {
	t.Helper()
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	root := t.TempDir()
	scope = filepath.Join(root, "config.json")
	t.Setenv(config.EnvConfig, scope)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	if scopeURL != "" {
		cfg.Server.URL = scopeURL
		cfg.Project.Name = "gate"
	}
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	repo = filepath.Join(root, "repo")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if overlayURL != "" {
		overlay = filepath.Join(repo, config.OverlayFilename)
		if err := os.WriteFile(overlay, []byte(`{"server":{"url":"`+overlayURL+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return scope, repo, overlay
}

// requireSources checks that err is its cause with the text of
// config.WithServerURLSources added, and that the code and the transport
// failure stayed.
func requireSources(t *testing.T, err error, effective, dir, code string) {
	t.Helper()
	var failure *command.Failure
	if !errors.As(err, &failure) || failure.Err == nil {
		t.Fatalf("err=%v is not an annotated failure", err)
	}
	_, cause := command.Describe(failure.Err)
	want := config.WithServerURLSources(cause, effective, dir)
	got, message := command.Describe(err)
	if err.Error() != want || message != want || got != code {
		t.Fatalf("code=%s want %s\nerror:\n%s\nwant:\n%s", got, code, err, want)
	}
}

func TestOpenNamesServerURLSourcesWhenLocalServerIsNotRunning(t *testing.T) {
	cfg, _, _, _ := serverGateFixture(t)
	serverTerminal = func() bool { return false }
	_, repo, _ := sourcesFixture(t, "http://lab5900:7979", cfg.Server.URL)
	_, err := OpenWith(t.Context(), cfg, repo, OpenOptions{})
	requireSources(t, err, cfg.Server.URL, repo, CodeUnreachable)
}

func TestUnreachableTransportErrorKeepsTheCause(t *testing.T) {
	_, repo, _ := sourcesFixture(t, "", "")
	cause := &client.TransportError{Err: errors.New("dial tcp 192.0.2.1:7878: connect: connection refused")}
	err := unreachableWithSources(cause, config.DefaultConfig(), repo)
	if !client.IsUnreachable(err) {
		t.Fatalf("annotated error lost the transport failure: %v", err)
	}
	requireSources(t, err, config.DefaultServerURL, repo, CodeUnreachable)
}

func TestOpenReadOnlyNamesServerURLSources(t *testing.T) {
	cfg, _, _, _ := serverGateFixture(t)
	_, repo, _ := sourcesFixture(t, cfg.Server.URL, "")
	_, err := OpenReadOnly(t.Context(), cfg, repo)
	if !client.IsUnreachable(err) {
		t.Fatalf("err=%v", err)
	}
	requireSources(t, err, cfg.Server.URL, repo, CodeUnreachable)
}

func TestLookupHostNamesServerURLSources(t *testing.T) {
	cfg, _, _, _ := serverGateFixture(t)
	_, repo, _ := sourcesFixture(t, cfg.Server.URL, "")
	t.Chdir(repo)
	home, err := Home()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ClientID(home); err != nil {
		t.Fatal(err)
	}
	_, _, err = LookupHost(t.Context(), cfg)
	if !client.IsUnreachable(err) {
		t.Fatalf("err=%v", err)
	}
	requireSources(t, err, cfg.Server.URL, "", CodeUnreachable)
}

func TestOpenGCNamesServerURLSources(t *testing.T) {
	cfg, _, _, _ := serverGateFixture(t)
	_, repo, _ := sourcesFixture(t, cfg.Server.URL, "")
	t.Chdir(repo)
	_, _, err := openGC(t.Context())
	requireSources(t, err, cfg.Server.URL, "", CodeUnreachable)
}

func TestOtherErrorsKeepTheirText(t *testing.T) {
	t.Run("not configured", func(t *testing.T) {
		_, repo, _ := sourcesFixture(t, "http://lab5900:7979", "")
		if _, err := OpenWith(t.Context(), config.DefaultConfig(), repo, OpenOptions{}); err != ErrNotConfigured {
			t.Fatalf("open: %v", err)
		}
		if _, err := OpenReadOnly(t.Context(), config.DefaultConfig(), repo); err != ErrNotConfigured {
			t.Fatalf("read-only: %v", err)
		}
	})
	t.Run("protocol incompatible", func(t *testing.T) {
		cfg, available, v, _ := serverGateFixture(t)
		available.Store(true)
		v.MinProtocol = api.ProtocolVersion + 1
		v.Protocol = api.ProtocolVersion + 1
		_, repo, _ := sourcesFixture(t, cfg.Server.URL, "")
		_, direct := gateClient(t, cfg).CheckCompatible(t.Context())
		if direct == nil || client.IsUnreachable(direct) {
			t.Fatalf("incompatible server answered %v", direct)
		}
		wantCode, wantMessage := command.Describe(direct)
		_, err := OpenReadOnly(t.Context(), cfg, repo)
		if code, message := command.Describe(err); err == nil || code != wantCode || message != wantMessage || err.Error() != direct.Error() {
			t.Fatalf("incompatible server: code=%s message=%q err=%v\nwant code=%s message=%q", code, message, err, wantCode, wantMessage)
		}
	})
}

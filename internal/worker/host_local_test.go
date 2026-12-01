package worker

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
)

func TestHostRegistrationComparesLocalIdentity(t *testing.T) {
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	if _, err := config.Save(config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "client")
	id, err := remote.ClientID(home)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(hs.URL, id)
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("init %s %v", out, err)
	}
	binding, err := remote.ResolveRepositoryBinding(t.Context(), home, repo, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RegisterBinding(t.Context(), api.RegisterProject{Name: "local-host", Local: binding.Local, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	overlay := `{"server":{"url":"` + hs.URL + `"},"project":{"name":"local-host"}}`
	if err := os.WriteFile(filepath.Join(repo, config.OverlayFilename), []byte(overlay), 0600); err != nil {
		t.Fatal(err)
	}
	reg := remote.ProjectRegistration{ServerURL: hs.URL, Project: "local-host", Root: repo, RegisteredAt: time.Now()}
	if err := checkRegistrationFor(t.Context(), c, reg, home); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", other).CombinedOutput(); err != nil {
		t.Fatalf("init %s %v", out, err)
	}
	if err := os.WriteFile(filepath.Join(other, config.OverlayFilename), []byte(overlay), 0600); err != nil {
		t.Fatal(err)
	}
	reg.Root = other
	if err := checkRegistrationFor(t.Context(), c, reg, home); err == nil {
		t.Fatal("accepted another local repository")
	}
	reg.Root = repo
	if err := checkRegistrationFor(t.Context(), c, reg, filepath.Join(t.TempDir(), "missing-home")); err == nil {
		t.Fatal("accepted another client home")
	}
}

func TestHostRegistrationUnsafeOrigin(t *testing.T) {
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "absent"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if _, err := config.Save(config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "client")
	id, err := remote.ClientID(home)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(hs.URL, id)
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
	}
	git("init", "-q")
	binding, err := remote.ResolveRepositoryBinding(t.Context(), home, repo, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, local := range []bool{true, false} {
		name := map[bool]string{true: "local-host", false: "origin-host"}[local]
		req := api.RegisterProject{Name: name, Remote: "https://example.invalid/x.git"}
		if local {
			req.Local, req.Mode = binding.Local, "local"
		}
		if _, err := c.RegisterBinding(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		overlay := `{"server":{"url":"` + hs.URL + `"},"project":{"name":"` + name + `"}}`
		if err := os.WriteFile(filepath.Join(repo, config.OverlayFilename), []byte(overlay), 0600); err != nil {
			t.Fatal(err)
		}
		reg := remote.ProjectRegistration{ServerURL: hs.URL, Project: name, Root: repo, RegisteredAt: time.Now()}
		for _, origin := range []string{"https://kander-secret-user:kander-secret-token@example.invalid/x.git", "multiple", "git@example.invalid:x.git"} {
			value := origin
			if origin == "multiple" {
				value = "https://example.invalid/x.git"
			}
			git("config", "--replace-all", "remote.origin.url", value)
			if origin == "multiple" {
				git("config", "--add", "remote.origin.url", "https://example.invalid/y.git")
			}
			err := checkRegistrationFor(t.Context(), c, reg, home)
			if local && err != nil {
				t.Fatalf("local %s: %v", origin, err)
			}
			if !local && err == nil {
				t.Fatalf("origin binding accepted %s", origin)
			}
		}
	}
}

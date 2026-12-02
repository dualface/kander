package remote

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
)

func TestRepositoryBindingUnsafeOrigin(t *testing.T) {
	for _, origin := range []string{
		"https://kander-secret-user:kander-secret-token@example.invalid/x.git",
		"https://kander-secret-token@example.invalid/x.git",
		"http://kander-secret-user@example.invalid/x.git",
		"git://kander-secret-user@example.invalid/x.git",
		"file://kander-secret-user@example.invalid/x.git",
		"ssh://kander-secret-user:kander-secret-token@example.invalid/x.git",
		"https://example.invalid/x.git?token=kander-secret-token",
		"https://example.invalid/x.git#kander-secret-token",
		"multiple", "insteadOf",
	} {
		t.Run(origin, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "absent"))
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			repo := initRulesRepository(t)
			home := filepath.Join(t.TempDir(), "client")
			setOrigin := func(dir string) {
				t.Helper()
				value := origin
				if origin == "multiple" || origin == "insteadOf" {
					value = "https://example.invalid/x.git"
				}
				bindingGit(t, "-C", dir, "config", "--replace-all", "remote.origin.url", value)
				if origin == "multiple" {
					bindingGit(t, "-C", dir, "config", "--add", "remote.origin.url", "https://example.invalid/y.git")
				}
				if origin == "insteadOf" {
					bindingGit(t, "-C", dir, "config", "url.https://kander-secret-user:kander-secret-token@example.invalid/.insteadOf", "https://example.invalid/")
				}
			}
			checkError := func(err error) {
				t.Helper()
				if !errors.Is(fmt.Errorf("wrapped: %w", err), ErrUnsafeOrigin) {
					t.Fatalf("unsafe origin: %v", err)
				}
				for _, secret := range []string{"kander-secret-user", "kander-secret-token", "example.invalid"} {
					if strings.Contains(err.Error(), secret) {
						t.Fatalf("error leaks %s", secret)
					}
				}
			}
			setOrigin(repo)
			value, err := ResolveGitRemote(t.Context(), repo)
			checkError(err)
			if value != "" {
				t.Fatal("unsafe URL returned")
			}
			missing := filepath.Join(t.TempDir(), "missing")
			binding, err := ResolveRepositoryBinding(t.Context(), missing, repo, true)
			checkError(err)
			if binding != (RepositoryBinding{}) {
				t.Fatalf("read-only missing identity: %+v", binding)
			}
			if _, err := os.Stat(missing); !os.IsNotExist(err) {
				t.Fatalf("created missing home: %v", err)
			}
			binding, err = ResolveRepositoryBinding(t.Context(), home, repo, false)
			checkError(err)
			if binding.Origin != "" || !api.IsLocalRemote(binding.Local) {
				t.Fatalf("binding: %+v", binding)
			}
			readOnly, err := ResolveRepositoryBinding(t.Context(), home, repo, true)
			checkError(err)
			if readOnly != binding {
				t.Fatalf("read-only %+v != %+v", readOnly, binding)
			}
			bindingGit(t, "-C", repo, "remote", "remove", "origin")
			without, err := ResolveRepositoryBinding(t.Context(), home, repo, false)
			if err != nil || without != binding {
				t.Fatalf("without origin %+v != %+v: %v", without, binding, err)
			}
			bare := t.TempDir()
			bindingGit(t, "init", "--bare", "-q", bare)
			setOrigin(bare)
			binding, err = ResolveRepositoryBinding(t.Context(), home, bare, false)
			checkError(err)
			if binding != (RepositoryBinding{}) {
				t.Fatalf("bare binding: %+v", binding)
			}
		})
	}
}

func TestRepositoryBindingSSHOrigin(t *testing.T) {
	repo := initRulesRepository(t)
	for _, origin := range []string{"ssh://git@example.invalid/x.git", "git@example.invalid:x.git"} {
		bindingGit(t, "-C", repo, "remote", "set-url", "origin", origin)
		binding, err := ResolveRepositoryBinding(t.Context(), filepath.Join(t.TempDir(), "client"), repo, false)
		if err != nil || binding.Origin != origin {
			t.Fatalf("binding %+v: %v", binding, err)
		}
	}
}

func TestUnsafeOriginErrorUsesCurrentLanguage(t *testing.T) {
	langtest.Preserve(t)
	old := config.CLILanguage()
	t.Cleanup(func() { config.ApplyLanguageArgument([]string{"--lang", old}) })
	for _, lang := range []string{"en", "cn", "ja"} {
		config.ApplyLanguageArgument([]string{"--lang", lang})
		if ErrUnsafeOrigin.Error() != config.Text("remote.git_unsafe_origin") {
			t.Fatal("stale error language")
		}
		err := unsafeUnboundOriginError{}
		if !errors.Is(err, ErrUnsafeOrigin) || err.Error() != config.Text("remote.git_unsafe_origin_unbound") || !strings.Contains(err.Error(), "kander init --local") {
			t.Fatalf("unbound error: %v", err)
		}
	}
}

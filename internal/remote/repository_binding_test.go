package remote

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
)

func bindingGit(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestLocalRepositoryBindingPaths(t *testing.T) {
	repo := initRulesRepository(t)
	configPath := filepath.Join(repo, ".git", "config")
	before := readFile(t, configPath)
	home := filepath.Join(t.TempDir(), "client")
	resolve := func(dir string, readOnly bool) RepositoryBinding {
		t.Helper()
		binding, err := ResolveRepositoryBinding(t.Context(), home, dir, readOnly)
		if err != nil {
			t.Fatal(err)
		}
		return binding
	}
	first := resolve(repo, true)
	if first.Local != "" {
		t.Fatal("read-only lookup invented identity")
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("read-only lookup created home: %v", err)
	}
	first = resolve(repo, false)
	if !api.IsLocalRemote(first.Local) || first.Origin == "" {
		t.Fatalf("binding: %+v", first)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	bindingGit(t, "-C", repo, "worktree", "add", "-q", "-b", "linked", linked)
	sub := filepath.Join(linked, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{repo, linked, sub} {
		if got := resolve(dir, true); got != first {
			t.Fatalf("%s: %+v, want %+v", dir, got, first)
		}
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Logf("symlink unavailable: %v", err)
	} else if got := resolve(link, true); got != first {
		t.Fatalf("symlink: %+v", got)
	}
	clone := filepath.Join(t.TempDir(), "copy")
	bindingGit(t, "clone", "-q", "--no-hardlinks", repo, clone)
	if got := resolve(clone, true); got.Local == first.Local || got.Local == "" {
		t.Fatalf("copy: %+v", got)
	}
	bare := filepath.Join(t.TempDir(), "bare.git")
	bindingGit(t, "init", "-q", "--bare", bare)
	for _, dir := range []string{bare, t.TempDir()} {
		if got := resolve(dir, false); got.Local != "" {
			t.Fatalf("non-checkout %s: %+v", dir, got)
		}
	}
	if after := readFile(t, configPath); after != before {
		t.Fatal("binding resolution edited .git/config")
	}
	bindingGit(t, "-C", repo, "remote", "remove", "origin")
	afterRemove := readFile(t, configPath)
	if got := resolve(repo, false); got.Local != first.Local || got.Origin != "" {
		t.Fatalf("origin removed: %+v", got)
	}
	if readFile(t, configPath) != afterRemove {
		t.Fatal("no-origin resolution edited .git/config")
	}
}

func TestLocalRepositoryPathCase(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		upper := repositoryPathDigest("/Repo/APP/.git", goos)
		lower := repositoryPathDigest("/repo/app/.git", goos)
		if (upper == lower) != (goos != "linux") {
			t.Fatalf("%s: %s %s", goos, upper, lower)
		}
	}
}

func TestLocalRepositoryOriginValidation(t *testing.T) {
	repo := initRulesRepository(t)
	for _, origin := range []string{"https://user:secret@example.invalid/repo", "https://example.invalid/repo?token=secret"} {
		bindingGit(t, "-C", repo, "remote", "set-url", "origin", origin)
		if _, err := ResolveRepositoryBinding(t.Context(), filepath.Join(t.TempDir(), "client"), repo, false); err == nil {
			t.Fatal("unsafe origin accepted")
		}
	}
	bindingGit(t, "-C", repo, "remote", "set-url", "origin", "https://example.invalid/repo")
	bindingGit(t, "-C", repo, "remote", "set-url", "--add", "origin", "https://example.invalid/other")
	if _, err := ResolveRepositoryBinding(t.Context(), filepath.Join(t.TempDir(), "client"), repo, false); err == nil || !strings.Contains(err.Error(), "origin") {
		t.Fatalf("multiple origins: %v", err)
	}
}

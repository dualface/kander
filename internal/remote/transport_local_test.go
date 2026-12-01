package remote

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

func localTransportFixture(t *testing.T) (localTransport, string, string, string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "no-config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, home := t.TempDir(), filepath.Join(t.TempDir(), "client")
	localTestGit(t, dir, "init", "-b", "v2")
	for name, content := range map[string]string{"changed": "base\n", "untouched": "base\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	localTestGit(t, dir, "add", ".")
	localTestGit(t, dir, "commit", "-m", "base")
	base := localTestGit(t, dir, "rev-parse", "HEAD")
	binding, err := ResolveRepositoryBinding(t.Context(), home, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	transport := localTransport{expected: binding.Local, home: home, runGit: func(ctx context.Context, dir string, args ...string) (string, error) {
		for _, arg := range args {
			if arg == "push" || arg == "fetch" || arg == "ls-remote" {
				t.Fatalf("network operation: %v", args)
			}
		}
		return gitCommand(ctx, dir, args...)
	}}
	return transport, dir, base, home
}
func localTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}
func TestLocalTransportEvidenceAndFailures(t *testing.T) {
	transport, dir, base, _ := localTransportFixture(t)
	ctx := WithFetchOnce(t.Context())
	if err := transport.Verify(ctx, dir); err != nil {
		t.Fatal(err)
	}
	ref := api.DeliveryRef("project", "20261130-local-task", 1, base)
	if found, err := observeTransportRef(ctx, transport, dir, ref, base); err != nil || found {
		t.Fatalf("missing: %t %v", found, err)
	}
	err := transport.FetchObject(ctx, dir, ref)
	requireLocalFailureClass(t, err, "git_commit_unavailable")
	for range 2 {
		if err := transport.CreateRef(ctx, dir, ref, base, false); err != nil {
			t.Fatal(err)
		}
	}
	if got := localTestGit(t, dir, "show-ref", "--verify", localPhysicalRef(ref)); got != base+" "+localPhysicalRef(ref) {
		t.Fatal(got)
	}
	other := localTestGit(t, dir, "commit-tree", "-p", base, "-m", "other", base+"^{tree}")
	err = transport.CreateRef(ctx, dir, ref, other, true)
	requireLocalFailureClass(t, err, "git_ref_conflict")
	if !strings.Contains(err.Error(), config.Text("remote.local_git_ref_conflict")) {
		t.Fatal(err)
	}
	err = transport.FetchObject(ctx, dir, strings.Repeat("a", 40))
	requireLocalFailureClass(t, err, "git_commit_unavailable")
	if err := transport.Serves(ctx, dir, base); err != nil {
		t.Fatal(err)
	}
	if text, err := transport.ListRefs(ctx, dir, logicalEvidencePrefix+"project/*"); err != nil || text != base+"\t"+ref {
		t.Fatalf("list %s %v", text, err)
	}
	if err := transport.DeleteRefs(ctx, dir, []string{ref}); err != nil {
		t.Fatal(err)
	}
	if text, err := transport.ListRefs(ctx, dir, ref); err != nil || text != "" {
		t.Fatalf("deleted %q %v", text, err)
	}
	if got := localTestGit(t, dir, "for-each-ref", "--format=%(refname)", logicalEvidencePrefix); got != "" {
		t.Fatal(got)
	}
	foreign := t.TempDir()
	localTestGit(t, foreign, "init")
	if err := transport.Verify(ctx, foreign); err == nil {
		t.Fatal("accepted another repository")
	}
}

func TestLocalTransportAdvancesCheckedOutTargetWithoutStash(t *testing.T) {
	for _, kind := range []string{"unrelated", "modified", "untracked", "autostash", "in-progress", "multiple", "locked", "prunable", "moved", "not-checked-out"} {
		t.Run(kind, func(t *testing.T) {
			transport, dir, base, _ := localTransportFixture(t)
			task := filepath.Join(t.TempDir(), "task")
			localTestGit(t, dir, "worktree", "add", "-b", "task", task, base)
			changed := "changed"
			if kind == "untracked" {
				changed = "new-file"
			}
			if err := os.WriteFile(filepath.Join(task, changed), []byte("delivery\n"), 0600); err != nil {
				t.Fatal(err)
			}
			localTestGit(t, task, "add", changed)
			localTestGit(t, task, "commit", "-m", "delivery")
			commit := localTestGit(t, task, "rev-parse", "HEAD")
			switch kind {
			case "unrelated", "locked":
				if kind == "locked" {
					held := filepath.Join(t.TempDir(), "held")
					localTestGit(t, dir, "checkout", "--detach", base)
					localTestGit(t, dir, "worktree", "add", held, "v2")
					localTestGit(t, dir, "worktree", "lock", held)
					dir = held
				}
				if err := os.WriteFile(filepath.Join(dir, "untouched"), []byte("user work\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "modified", "untracked", "autostash":
				if err := os.WriteFile(filepath.Join(dir, changed), []byte("user work\n"), 0600); err != nil {
					t.Fatal(err)
				}
				if kind == "autostash" {
					localTestGit(t, dir, "config", "merge.autoStash", "true")
				}
			case "in-progress":
				if err := os.WriteFile(filepath.Join(dir, ".git", "MERGE_HEAD"), []byte(commit+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "multiple":
				localTestGit(t, dir, "worktree", "add", "--force", filepath.Join(t.TempDir(), "duplicate"), "v2")
			case "prunable":
				held := filepath.Join(t.TempDir(), "held")
				localTestGit(t, dir, "checkout", "--detach", base)
				localTestGit(t, dir, "worktree", "add", held, "v2")
				if err := os.RemoveAll(held); err != nil {
					t.Fatal(err)
				}
			case "moved":
				localTestGit(t, dir, "commit", "--allow-empty", "-m", "moved")
			case "not-checked-out":
				localTestGit(t, dir, "checkout", "--detach", base)
			}
			beforeHead := localTestGit(t, dir, "rev-parse", "HEAD")
			beforeRef := localTestGit(t, dir, "rev-parse", "v2")
			beforeIndex := localTestGit(t, dir, "ls-files", "--stage")
			beforeStatus := localTestGit(t, dir, "status", "--porcelain")
			err := transport.UpdateRef(t.Context(), task, "refs/heads/v2", commit, base)
			success := kind == "unrelated" || kind == "locked" || kind == "not-checked-out"
			if success {
				if err != nil {
					t.Fatal(err)
				}
				if after := localTestGit(t, dir, "rev-parse", "v2"); after != commit {
					t.Fatal(after)
				}
				if kind != "not-checked-out" {
					if after := localTestGit(t, dir, "status", "--porcelain"); after != beforeStatus {
						t.Fatalf("status %s -> %s", beforeStatus, after)
					}
					if raw, err := os.ReadFile(filepath.Join(dir, "untouched")); err != nil || string(raw) != "user work\n" {
						t.Fatalf("user content %q %v", raw, err)
					}
				}
				return
			}
			if kind == "moved" {
				if !errors.Is(err, errTargetMoved) {
					t.Fatalf("moved: %v", err)
				}
			} else if code, _ := command.Describe(err); code != "integration_target_checkout_blocked" {
				t.Fatalf("refusal %s: %v", code, err)
			}
			for _, check := range []struct {
				args []string
				want string
			}{
				{[]string{"rev-parse", "HEAD"}, beforeHead}, {[]string{"rev-parse", "v2"}, beforeRef}, {[]string{"ls-files", "--stage"}, beforeIndex}, {[]string{"status", "--porcelain"}, beforeStatus},
			} {
				if got := localTestGit(t, dir, check.args...); got != check.want {
					t.Fatalf("%v changed: %s -> %s", check.args, check.want, got)
				}
			}
			if got := localTestGit(t, dir, "stash", "list"); got != "" {
				t.Fatal("created a stash: " + got)
			}
			if kind == "modified" || kind == "autostash" || kind == "untracked" {
				if raw, err := os.ReadFile(filepath.Join(dir, changed)); err != nil || string(raw) != "user work\n" {
					t.Fatalf("user content %q %v", raw, err)
				}
			}
		})
	}
}

func TestLocalTransportUnheldTargetUsesExpectedOldValue(t *testing.T) {
	transport, dir, base, _ := localTransportFixture(t)
	localTestGit(t, dir, "checkout", "--detach", base)
	other := localTestGit(t, dir, "commit-tree", "-p", base, "-m", "other", base+"^{tree}")
	localTestGit(t, dir, "update-ref", "refs/heads/v2", other, base)
	if err := transport.UpdateRef(t.Context(), dir, "refs/heads/v2", base, base); err == nil {
		t.Fatal("overwrote moved target")
	}
	if got := localTestGit(t, dir, "rev-parse", "v2"); got != other {
		t.Fatal(got)
	}
	if err := transport.UpdateRef(t.Context(), dir, "refs/heads/group/test", base, ""); err != nil {
		t.Fatal(err)
	}
}

func requireLocalFailureClass(t *testing.T, err error, originID string) {
	t.Helper()
	if err == nil || strings.Contains(err.Error(), "remote") {
		t.Fatalf("local failure: %v", err)
	}
	got, _ := command.Describe(err)
	want, _ := command.Describe(errors.New(config.Text("remote." + originID)))
	if got != want {
		t.Fatalf("failure class %s, origin class %s: %v", got, want, err)
	}
}

func TestLocalTransportUnsafeOrigin(t *testing.T) {
	transport, dir, base, _ := localTransportFixture(t)
	localTestGit(t, dir, "remote", "add", "origin", "https://kander-secret-user:kander-secret-token@example.invalid/x.git")
	if err := transport.Verify(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	ref := api.DeliveryRef("project", "20261201-unsafe-task", 1, base)
	if err := transport.CreateRef(t.Context(), dir, ref, base, false); err != nil {
		t.Fatal(err)
	}
	if got := localTestGit(t, dir, "show-ref", "--verify", localPhysicalRef(ref)); got != base+" "+localPhysicalRef(ref) {
		t.Fatal(got)
	}
	if err := transport.VerifyDeletion(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if err := transport.DeleteRefs(t.Context(), dir, []string{ref}); err != nil {
		t.Fatal(err)
	}
	if got := localTestGit(t, dir, "for-each-ref", "--format=%(refname)", localEvidencePrefix); got != "" {
		t.Fatal(got)
	}
}

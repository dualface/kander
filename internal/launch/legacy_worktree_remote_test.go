package launch

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/remote"
)

// moveToLegacyWorktree turns the running generation into one an earlier
// release started: its worktree moves to the client-private location, and
// every private record of the client that names the worktree (credential,
// retained execution, intent) names that place instead, as if the earlier
// release had written them.
func moveToLegacyWorktree(t *testing.T, session *remote.Session, task string) string {
	t.Helper()
	credential, found, err := session.Credential(task)
	if err != nil || !found {
		t.Fatalf("credential: %v %v", found, err)
	}
	root, err := session.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	current := credential.Worktree
	legacy := filepath.Join(root, "worktrees", task, "g1")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatal(err)
	}
	lifecycleGit(t, current, "worktree", "move", current, legacy)
	oldJSON, _ := json.Marshal(current)
	newJSON, _ := json.Marshal(legacy)
	rewritten := 0
	err = filepath.WalkDir(session.Home, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) != ".json" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(data, oldJSON) {
			return nil
		}
		rewritten++
		return os.WriteFile(path, bytes.ReplaceAll(data, oldJSON, newJSON), 0o600)
	})
	if err != nil || rewritten == 0 {
		t.Fatalf("rewrote %d records: %v", rewritten, err)
	}
	if moved, _, err := session.Credential(task); err != nil || moved.Worktree != legacy {
		t.Fatalf("the credential names the legacy worktree: %+v %v", moved, err)
	}
	return legacy
}

// A generation an earlier release started below the client directory keeps
// working: its delivery publishes from there, and a native continuation from
// it creates the next generation below the project main worktree with the
// preserved edits.
func TestRemoteLegacyWorktreeDeliversAndContinuesIntoTheProject(t *testing.T) {
	skipOnWindows(t)
	t.Run("delivery", func(t *testing.T) {
		session, task, _ := remoteGitFixture(t, "legacy-worktree-delivery")
		t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
		if _, err := StartRemote("claude", "tmux", task.TaskID); err != nil {
			t.Fatal(err)
		}
		legacy := moveToLegacyWorktree(t, session, task.TaskID)
		if err := os.WriteFile(filepath.Join(legacy, "delivered.txt"), []byte("delivered\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		lifecycleGit(t, legacy, "add", "delivered.txt")
		lifecycleGit(t, legacy, "commit", "-m", "Deliver from the legacy worktree")
		commit := lifecycleGit(t, legacy, "rev-parse", "HEAD")
		moved, err := session.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: commit})
		if err != nil || moved.State != "review" || moved.Delivery == nil || moved.Delivery.Commit != commit {
			t.Fatalf("delivery from the legacy worktree: %+v %v", moved, err)
		}
	})
	t.Run("notify", func(t *testing.T) {
		session, task, _ := remoteGitFixture(t, "legacy-worktree-notify")
		t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
		if _, err := StartRemote("claude", "tmux", task.TaskID); err != nil {
			t.Fatal(err)
		}
		legacy := moveToLegacyWorktree(t, session, task.TaskID)
		if err := os.WriteFile(filepath.Join(legacy, "progress.txt"), []byte("progress\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		lifecycleGit(t, legacy, "add", "progress.txt")
		lifecycleGit(t, legacy, "commit", "-m", "Work in the legacy worktree")
		head := lifecycleGit(t, legacy, "rev-parse", "HEAD")
		// Without --base the proposal takes the HEAD of the worktree the
		// credential names.
		request, err := NotifyRemote(task.TaskID, "Synchronize the legacy worktree", "", "", true, 120, DispatchOptions{ID: "legacy-worktree-sync", Kind: "sync"})
		if err != nil || request.Dispatch == nil || request.Dispatch.Base != head {
			t.Fatalf("notify from the legacy worktree: %+v %v, want base %s", request, err, head)
		}
	})
	t.Run("continuation", func(t *testing.T) {
		session, task, _ := remoteGitFixture(t, "legacy-worktree-continuation")
		t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
		if _, err := StartRemote("claude", "tmux", task.TaskID); err != nil {
			t.Fatal(err)
		}
		legacy := moveToLegacyWorktree(t, session, task.TaskID)
		if err := os.WriteFile(filepath.Join(legacy, "untracked.txt"), []byte("kept\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		old := markRemoteExecutorStopped(t, session, task.TaskID)
		second := taskWorktreePath(t, task.TaskID, "g2")
		t.Setenv("KANBAN_LAUNCH_CWD", second)
		if code := RunResumeRemote([]string{task.TaskID, "--message", "Continue from the legacy worktree"}); code != 0 {
			t.Fatalf("resume exit %d", code)
		}
		next, found, err := session.Credential(task.TaskID)
		if err != nil || !found || next.Generation != old.Generation+1 || next.Worktree != second {
			t.Fatalf("the next generation lives below the project main worktree: %+v %v", next, err)
		}
		if data, err := os.ReadFile(filepath.Join(second, "untracked.txt")); err != nil || string(data) != "kept\n" {
			t.Fatalf("the continuation restores the legacy worktree's edits: %q %v", data, err)
		}
		if _, err := os.Stat(legacy); err != nil {
			t.Fatalf("the legacy worktree stays: %v", err)
		}
	})
}

// A repository without a main worktree is refused before the claim: the card
// stays in todo with no generation, intent, task branch or worktree.
func TestRemoteStartRefusesABareRepositoryBeforeTheClaim(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "bare-repository-start")
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	common := lifecycleGit(t, wd, "remote", "get-url", "origin")
	bare := filepath.Join(t.TempDir(), "work.git")
	lifecycleGit(t, wd, "clone", "--bare", common, bare)
	bare = lifecycleGit(t, bare, "rev-parse", "--path-format=absolute", "--git-common-dir")
	linked := filepath.Join(t.TempDir(), "checkout")
	lifecycleGit(t, bare, "worktree", "add", linked, "v2")
	t.Chdir(linked)
	t.Setenv("KANBAN_LAUNCH_CWD", linked)
	_, err = StartRemote("claude", "tmux", task.TaskID)
	var failure *command.Failure
	if !errors.As(err, &failure) || failure.Code != CodeMainWorktreeMissing || !strings.Contains(err.Error(), bare) {
		t.Fatalf("err = %v, want %s naming %s", err, CodeMainWorktreeMissing, bare)
	}
	card, err := session.Project.Show(t.Context(), task.TaskID)
	if err != nil || card.State != "todo" || card.Claim != nil {
		t.Fatalf("the card keeps its state without a claim: %+v %v", card, err)
	}
	if _, found, err := session.Credential(task.TaskID); err != nil || found {
		t.Fatalf("no credential: %v %v", found, err)
	}
	if refs := lifecycleGit(t, bare, "for-each-ref", "--format=%(refname)", "refs/heads/kander-task"); refs != "" {
		t.Fatalf("no task branch: %q", refs)
	}
	if _, err := os.Lstat(filepath.Join(bare, "worktrees", task.TaskID)); !os.IsNotExist(err) {
		t.Fatalf("nothing in Git's own worktrees directory: %v", err)
	}
}

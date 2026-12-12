package remote_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

// mainWorktreeOf returns the main worktree of the repository of dir as Git
// prints it; Git resolves symbolic links such as macOS's /var.
func mainWorktreeOf(t *testing.T, dir string) string {
	t.Helper()
	listing := deliveryGit(t, dir, "worktree", "list", "--porcelain")
	first, _, _ := strings.Cut(listing, "\n")
	return strings.TrimPrefix(first, "worktree ")
}

// infoExclude is the repository-local exclude file of the checkout at dir.
func infoExclude(t *testing.T, dir string) string {
	t.Helper()
	return deliveryGit(t, dir, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
}

// intentFile is the intent record of the first generation of task.
func (f *integrationFixture) intentFile(task api.Task) string {
	f.t.Helper()
	root, err := f.a.LocalDataRoot()
	if err != nil {
		f.t.Fatal(err)
	}
	return filepath.Join(root, "worktree-intents", task.TaskID, "g1.json")
}

// refusedWithoutTrace checks that a refused preparation left no intent, no
// task directory, no task branch and no registered worktree.
func (f *integrationFixture) refusedWithoutTrace(task api.Task, main string) {
	f.t.Helper()
	if _, err := os.Lstat(f.intentFile(task)); !os.IsNotExist(err) {
		f.t.Fatalf("a refusal writes no intent: %v", err)
	}
	if info, err := os.Lstat(filepath.Join(main, "worktrees", task.TaskID)); err == nil && info.IsDir() {
		f.t.Fatal("a refusal creates no task directory")
	}
	branch := api.ExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation)
	if refs := deliveryGit(f.t, f.first, "for-each-ref", "--format=%(refname)", "refs/heads/"+branch); refs != "" {
		f.t.Fatalf("a refusal creates no task branch: %q", refs)
	}
	if listing := deliveryGit(f.t, f.first, "worktree", "list", "--porcelain"); strings.Contains(listing, task.TaskID) {
		f.t.Fatalf("a refusal registers no worktree: %s", listing)
	}
}

// A new generation's worktree lives below the project main worktree, the main
// worktree's status does not show it, and the intent stays in the client's
// private directory.
func TestPrepareWorktreeCreatesTheWorktreeBelowTheProjectMainWorktree(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	main := mainWorktreeOf(t, f.first)
	exclude := infoExclude(t, f.first)
	if err := os.RemoveAll(filepath.Dir(exclude)); err != nil {
		t.Fatal(err)
	}
	worktree, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(main, "worktrees", task.TaskID, "g1")
	if worktree.Path != want {
		t.Fatalf("worktree = %q, want %q", worktree.Path, want)
	}
	if data, err := os.ReadFile(exclude); err != nil || string(data) != "/worktrees/\n" {
		t.Fatalf("a missing info/exclude is created with the worktrees line: %q %v", data, err)
	}
	if status := deliveryGit(t, f.first, "status", "--porcelain", "--untracked-files=all"); strings.Contains(status, "worktrees") {
		t.Fatalf("the main worktree's status shows the task worktree: %q", status)
	}
	if _, err := os.Lstat(filepath.Join(main, ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf(".gitignore must not be written: %v", err)
	}
	data, err := os.ReadFile(f.intentFile(task))
	if err != nil {
		t.Fatal(err)
	}
	var intent remote.ExecutionWorktree
	if err := json.Unmarshal(data, &intent); err != nil || intent.Path != want {
		t.Fatalf("the intent in the client directory records %q: %+v %v", want, intent, err)
	}
	again, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
	if err != nil || again.Path != want {
		t.Fatalf("a retry keeps the recorded worktree: %+v %v", again, err)
	}
}

// A start from a linked worktree, such as an orchestrator's group worktree,
// still puts the task worktree below the project main worktree.
func TestPrepareWorktreeFromALinkedWorktreeUsesTheMainWorktree(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	main := mainWorktreeOf(t, f.first)
	linked := filepath.Join(main, "worktrees", "20261101-sample-group")
	deliveryGit(t, f.first, "worktree", "add", "-b", "group/20261101-sample-group", linked, f.base)
	worktree, err := f.a.PrepareWorktree(t.Context(), linked, f.base, f.credential)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(main, "worktrees", task.TaskID, "g1"); worktree.Path != want {
		t.Fatalf("worktree = %q, want %q", worktree.Path, want)
	}
}

// Rules that already ignore the worktrees directory leave info/exclude and
// .gitignore byte for byte as they were.
func TestPrepareWorktreeLeavesExistingIgnoreRulesAlone(t *testing.T) {
	for name, place := range map[string]string{"gitignore": ".gitignore", "exclude": ""} {
		t.Run(name, func(t *testing.T) {
			isolateGlobalGit(t)
			f := newIntegrationGitFixture(t)
			f.publishedBaseline()
			main := mainWorktreeOf(t, f.first)
			exclude := infoExclude(t, f.first)
			gitignore := filepath.Join(main, ".gitignore")
			if err := os.WriteFile(gitignore, []byte("*.log\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			target := exclude
			if place != "" {
				target = filepath.Join(main, place)
			}
			if err := os.WriteFile(target, []byte("*.log\n/worktrees/\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := map[string][]byte{}
			for _, path := range []string{exclude, gitignore} {
				before[path], _ = os.ReadFile(path)
			}
			if _, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential); err != nil {
				t.Fatal(err)
			}
			for path, data := range before {
				if after, _ := os.ReadFile(path); string(after) != string(data) {
					t.Fatalf("%s changed: %q -> %q", path, data, after)
				}
			}
		})
	}
}

// A .gitignore rule that re-includes the worktrees directory defeats the
// exclude line; the preparation stops before it records or creates anything.
func TestPrepareWorktreeRefusesWhenGitignoreReincludesTheWorktrees(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	main := mainWorktreeOf(t, f.first)
	if err := os.WriteFile(filepath.Join(main, ".gitignore"), []byte("!/worktrees/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
	if err == nil || !strings.Contains(err.Error(), config.Text("remote.worktrees_not_ignored", filepath.Join(main, "worktrees"), infoExclude(t, f.first))) {
		t.Fatalf("err = %v", err)
	}
	f.refusedWithoutTrace(task, main)
}

// A symbolic link at the worktrees directory or at the task directory is
// refused before anything is written.
func TestPrepareWorktreeRefusesALinkOnTheWay(t *testing.T) {
	for _, level := range []string{"worktrees", "task"} {
		t.Run(level, func(t *testing.T) {
			isolateGlobalGit(t)
			f := newIntegrationGitFixture(t)
			task := f.publishedBaseline()
			main := mainWorktreeOf(t, f.first)
			link := filepath.Join(main, "worktrees")
			if level == "task" {
				if err := os.Mkdir(link, 0o755); err != nil {
					t.Fatal(err)
				}
				link = filepath.Join(link, task.TaskID)
			}
			outside := t.TempDir()
			makeDirectoryLink(t, link, outside)
			exclude := infoExclude(t, f.first)
			before, _ := os.ReadFile(exclude)
			_, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
			if err == nil || !strings.Contains(err.Error(), link) {
				t.Fatalf("err = %v, want a refusal naming %s", err, link)
			}
			if after, _ := os.ReadFile(exclude); string(after) != string(before) {
				t.Fatalf("a refusal leaves info/exclude alone: %q -> %q", before, after)
			}
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Fatalf("nothing is created through the link: %v %v", entries, err)
			}
			f.refusedWithoutTrace(task, main)
		})
	}
}

// An intent of an earlier release names the client-private location; its
// retry keeps that location. An intent naming any other place stops.
func TestPrepareWorktreeRetryKeepsTheLocationItsIntentRecorded(t *testing.T) {
	t.Run("client-private location", func(t *testing.T) {
		isolateGlobalGit(t)
		f := newIntegrationGitFixture(t)
		task := f.publishedBaseline()
		f.recordWorktreeIntent(task, api.ExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation))
		root, err := f.a.LocalDataRoot()
		if err != nil {
			t.Fatal(err)
		}
		worktree, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(root, "worktrees", task.TaskID, "g1"); worktree.Path != want {
			t.Fatalf("worktree = %q, want the recorded %q", worktree.Path, want)
		}
	})
	t.Run("another place", func(t *testing.T) {
		isolateGlobalGit(t)
		f := newIntegrationGitFixture(t)
		task := f.publishedBaseline()
		intent := remote.ExecutionWorktree{Path: filepath.Join(t.TempDir(), "worktrees", task.TaskID, "g1"), Branch: api.ExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation), Base: f.base, ExecutionID: f.credential.ExecutionID, Generation: f.credential.Generation, Phase: "creating"}
		data, _ := json.Marshal(intent)
		path := f.intentFile(task)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
		if err == nil || !strings.Contains(err.Error(), config.Text("remote.worktree_recovery_required")) {
			t.Fatalf("err = %v", err)
		}
	})
}

// A bare repository has no main worktree: the preparation refuses before it
// fetches, records or creates anything.
func TestPrepareWorktreeRefusesABareRepository(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	bare := filepath.Join(f.root, "work.git")
	deliveryGit(t, f.root, "clone", "--bare", f.bare, bare)
	linked := filepath.Join(f.root, "bare-checkout")
	deliveryGit(t, bare, "worktree", "add", linked, "v2")
	_, err := f.a.PrepareWorktree(t.Context(), linked, f.base, f.credential)
	var missing *remote.MainWorktreeMissingError
	if !errors.As(err, &missing) || filepath.Base(missing.Repository) != "work.git" {
		t.Fatalf("err = %v, want a missing main worktree naming the bare repository", err)
	}
	if _, err := os.Lstat(f.intentFile(task)); !os.IsNotExist(err) {
		t.Fatalf("a refusal writes no intent: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(bare, "worktrees", task.TaskID)); !os.IsNotExist(err) {
		t.Fatalf("nothing is created in Git's own worktrees directory: %v", err)
	}
}

func TestPrepareWorktreeRefusesAnUnknownIntentPhase(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	branch := api.ExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation)
	f.recordWorktreeIntent(task, branch)
	path := f.intentFile(task)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var intent remote.ExecutionWorktree
	if err := json.Unmarshal(data, &intent); err != nil {
		t.Fatal(err)
	}
	intent.Phase = "unknown"
	data, err = json.Marshal(intent)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential); err == nil {
		t.Fatal("accepted an unknown worktree phase")
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(data) {
		t.Fatalf("intent changed on refusal: %q %v", after, err)
	}
	if _, err := os.Lstat(intent.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree created on refusal: %v", err)
	}
}

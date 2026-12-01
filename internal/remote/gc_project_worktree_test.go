package remote

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
)

// projectWorktree creates the worktree of one generation below main, the way
// a start of this release does, with its intent. main is a project main
// worktree, or any other directory to record a path whose main worktree Git
// does not confirm.
func (f *gcFixture) projectWorktree(main, task string, generation uint64) ExecutionWorktree {
	f.t.Helper()
	value := ExecutionWorktree{
		Path:        filepath.Join(main, worktreesDir, task, fmt.Sprintf("g%d", generation)),
		Branch:      api.ExecutionBranch(f.s.Info.ID, task, generation),
		Base:        f.base,
		ExecutionID: fmt.Sprintf("x-gc-%d", generation),
		Generation:  generation,
		Phase:       "ready",
	}
	f.write(filepath.Join(f.repo, ".git", "info"), "exclude", worktreesExclude+"\n")
	if err := os.MkdirAll(filepath.Dir(value.Path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	gcGit(f.t, f.repo, "worktree", "add", "-b", value.Branch, value.Path, f.base)
	data, _ := json.Marshal(value)
	f.write(filepath.Join(f.root, "worktree-intents", task), fmt.Sprintf("g%d.json", generation), string(data))
	return value
}

// mainOf returns the project main worktree of the fixture repository as Git
// prints it, which resolves symbolic links such as macOS's /var.
func (f *gcFixture) mainOf() string {
	f.t.Helper()
	listing := gcGit(f.t, f.repo, "worktree", "list", "--porcelain")
	first, _, _ := strings.Cut(listing, "\n")
	return strings.TrimPrefix(first, "worktree ")
}

// A worktree below the project main worktree goes with its branch and intent,
// and so does its emptied task directory; the worktrees directory stays.
func TestGCRemovesProjectWorktreeAndItsEmptiedTaskDirectory(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	main := f.mainOf()
	w := f.projectWorktree(main, gcTask, 1)
	plan := f.run(true)
	if plan.Worktrees.Count != 1 || plan.Branches.Count != 1 || plan.Incomplete() || !f.registered(w.Path) {
		t.Fatalf("plan: %+v", plan)
	}
	result := f.run(false)
	if result.Worktrees.Count != 1 || result.Branches.Count != 1 || result.Incomplete() {
		t.Fatalf("result: %+v", result)
	}
	if f.registered(w.Path) || f.branchExists(w.Branch) {
		t.Fatal("the worktree and its branch must be gone")
	}
	for _, path := range []string{filepath.Join(main, worktreesDir, gcTask), filepath.Join(f.root, "worktree-intents", gcTask)} {
		if exists(t, path) {
			t.Fatalf("%s must be removed once empty", path)
		}
	}
	if !exists(t, filepath.Join(main, worktreesDir)) {
		t.Fatal("the worktrees directory of the project stays")
	}
}

// A path below a directory that is not the main worktree Git reports for the
// worktree's repository, and a path in neither place, keep the worktree as a
// damaged intent.
func TestGCKeepsProjectWorktreeWhoseMainWorktreeGitDoesNotConfirm(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	elsewhere := filepath.Join(t.TempDir(), "not-the-main-worktree")
	w := f.projectWorktree(elsewhere, gcTask, 1)
	intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
	result := f.run(false)
	if reason := keptReason(result.Worktrees, gcTask+"/g1"); reason != config.Text("gc.client_intent_damaged", intent) {
		t.Fatalf("kept reason = %q: %+v", reason, result)
	}
	if !f.registered(w.Path) || !f.branchExists(w.Branch) || !exists(t, intent) {
		t.Fatal("the worktree, its branch and its intent must stay")
	}

	other := "x-gc-other-task"
	f.card(other, "done")
	stray := ExecutionWorktree{Path: filepath.Join(t.TempDir(), other, "g1"), Branch: api.ExecutionBranch(f.s.Info.ID, other, 1), Base: f.base, ExecutionID: "x-gc-1", Generation: 1, Phase: "ready"}
	data, _ := json.Marshal(stray)
	f.write(filepath.Join(f.root, "worktree-intents", other), "g1.json", string(data))
	strayIntent := filepath.Join(f.root, "worktree-intents", other, "g1.json")
	result = f.run(false)
	if reason := keptReason(result.Worktrees, other+"/g1"); reason != config.Text("gc.client_intent_damaged", strayIntent) {
		t.Fatalf("kept reason of a path in neither place = %q: %+v", reason, result)
	}
}

// A removal interrupted after the worktree directory went finishes on the next
// run once Git no longer registers the worktree, and empties the task
// directory below the project main worktree.
func TestGCFinishesAnInterruptedProjectWorktreeRemoval(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	main := f.mainOf()
	w := f.projectWorktree(main, gcTask, 1)
	intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
	record := filepath.Join(f.root, "gc-removals", gcTask, "g1.json")
	path := os.Getenv("PATH")
	wrapGit(t, gcRemoveLeavesRegistration)
	result := f.run(false)
	if exists(t, w.Path) || !exists(t, record) || !exists(t, intent) || !f.branchExists(w.Branch) || !result.Incomplete() {
		t.Fatalf("the interrupted removal keeps its record, intent and branch: %+v", result)
	}
	t.Setenv("PATH", path)
	result = f.run(false)
	if result.Incomplete() || f.registered(w.Path) || f.branchExists(w.Branch) || exists(t, intent) || exists(t, record) {
		t.Fatalf("the next run finishes the removal: %+v", result)
	}
	if exists(t, filepath.Join(main, worktreesDir, gcTask)) || !exists(t, filepath.Join(main, worktreesDir)) {
		t.Fatal("the emptied task directory goes and the worktrees directory stays")
	}
}

func TestGCMissingGenerationRemovesOnlyEmptyTerminalTaskDirectory(t *testing.T) {
	for _, mode := range []string{"remove", "dry-run", "nonempty", "working", "inside"} {
		t.Run(mode, func(t *testing.T) {
			f := newGCFixture(t)
			state := "done"
			if mode == "working" {
				state = "working"
			}
			f.card(gcTask, state)
			main := f.mainOf()
			w := f.projectWorktree(main, gcTask, 1)
			gcGit(t, main, "worktree", "remove", w.Path)
			taskDir := filepath.Dir(w.Path)
			if mode == "nonempty" {
				f.write(taskDir, "notes", "keep")
			}
			if mode == "inside" {
				f.checkout = taskDir
			}
			plan := f.run(true)
			if mode == "remove" || mode == "dry-run" {
				if plan.Empty() {
					t.Fatalf("empty-directory plan is empty: %+v", plan)
				}
			}
			if !exists(t, taskDir) {
				t.Fatal("dry run removed task directory")
			}
			if mode != "dry-run" {
				f.run(false)
			}
			wantGone := mode == "remove"
			if exists(t, taskDir) == wantGone {
				t.Fatalf("task directory existence, mode=%s", mode)
			}
			if !exists(t, filepath.Join(main, worktreesDir)) || !f.branchExists(w.Branch) || !exists(t, filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")) {
				t.Fatal("worktrees root, branch or intent was removed")
			}
		})
	}
}

func TestGCCommandAsksForOnlyMissingGenerationTaskDirectory(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.projectWorktree(f.mainOf(), gcTask, 1)
	gcGit(t, f.repo, "worktree", "remove", w.Path)
	c := &gcCommand{f: f, answer: "n\n"}
	_, out, _ := c.run(t, "--client-only")
	if strings.Contains(out, config.Text("gc.nothing")) || !strings.Contains(c.prompt.String(), config.Text("gc.question")) || !exists(t, filepath.Dir(w.Path)) {
		t.Fatalf("plan=%s prompt=%s", out, c.prompt.String())
	}
}

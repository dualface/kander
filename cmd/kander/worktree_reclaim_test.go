package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
)

// reclaimRepo is a self-claimed card ready for done, run from the main
// worktree of a repository that holds its generation-1 task worktree with the
// intent record a start writes.
type reclaimRepo struct {
	session            *remote.Session
	task               api.Task
	repo, path, branch string
	intent             string
}

func newReclaimRepo(t *testing.T, slug string) reclaimRepo {
	t.Helper()
	session, _ := moveServiceFixture(t)
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: slug, Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	task = readyServiceCard(t, session, task)
	closeNonGitFixturePlan(t, session, task)
	recordNoResidualsFixture(t, session, task, board.ExecutionAuthorization{})
	repo, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if repo, err = filepath.EvalSymlinks(repo); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "Base")
	base := git("rev-parse", "HEAD")
	r := reclaimRepo{session: session, task: task, repo: repo,
		path:   filepath.Join(repo, "worktrees", task.TaskID, "g1"),
		branch: api.ExecutionBranch(session.Info.ID, task.TaskID, 1)}
	git("worktree", "add", "-q", "-b", r.branch, r.path, base)
	root, err := session.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	r.intent = filepath.Join(root, "worktree-intents", task.TaskID, "g1.json")
	if err := os.MkdirAll(filepath.Dir(r.intent), 0o700); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(remote.ExecutionWorktree{Path: r.path, Branch: r.branch, Base: base, ExecutionID: "x-reclaim", Generation: 1, Phase: "ready"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.intent, record, 0o600); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r reclaimRepo) done(t *testing.T) commandResult {
	t.Helper()
	output := runKander(t, "move", r.task.TaskID, "done", "--result", "completed").require(t, "complete")
	resource := "kander-server:" + r.session.Info.Name + "/" + r.task.TaskID
	if output.stdout != resource+"\n" || !strings.Contains(output.stderr, "# Kanban Task Completion Report") {
		t.Fatalf("stdout=%q stderr=%s", output.stdout, output.stderr)
	}
	return output
}

func (r reclaimRepo) exists() bool {
	_, err := os.Stat(r.path)
	return err == nil
}

// A card completed from the main worktree loses its task worktree and branch at
// once: the claim the move released does not keep it.
func TestServiceCLIDoneReclaimsTheTaskWorktree(t *testing.T) {
	r := newReclaimRepo(t, "reclaim-done")
	output := r.done(t)
	if r.exists() {
		t.Fatalf("the worktree stayed:\n%s", output.stderr)
	}
	if out, err := exec.Command("git", "-C", r.repo, "for-each-ref", "refs/heads/"+r.branch).Output(); err != nil || len(out) != 0 {
		t.Fatalf("the task branch stayed: %q %v", out, err)
	}
	if _, err := os.Stat(r.intent); !os.IsNotExist(err) {
		t.Fatalf("the intent stayed: %v", err)
	}
	if strings.Contains(output.stderr, "task worktree") {
		t.Fatalf("a removal needs no notice:\n%s", output.stderr)
	}
}

// The notices name the worktrees that stay.
func TestServiceCLIDoneNamesTheKeptTaskWorktree(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(t *testing.T, r reclaimRepo)
		want    func(r reclaimRepo) string
	}{
		{"inside the worktree", func(t *testing.T, r reclaimRepo) { t.Chdir(r.path) }, func(r reclaimRepo) string {
			return "task worktrees " + r.task.TaskID + "/g1 will be removed automatically after the executor stops"
		}},
		{"uncommitted change", func(t *testing.T, r reclaimRepo) {
			if err := os.WriteFile(filepath.Join(r.path, "draft.txt"), []byte("draft\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, func(r reclaimRepo) string { return "kept task worktree " + r.task.TaskID + "/g1: " }},
		// Another repository cannot hold the worktree: nothing is said and
		// the worker takes it later.
		{"another repository", func(t *testing.T, r reclaimRepo) {
			other := t.TempDir()
			if out, err := exec.Command("git", "-C", other, "init", "-q").CombinedOutput(); err != nil {
				t.Fatalf("git init: %v\n%s", err, out)
			}
			t.Chdir(other)
		}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newReclaimRepo(t, "reclaim-kept")
			c.prepare(t, r)
			output := r.done(t)
			if !r.exists() {
				t.Fatal("the worktree was removed")
			}
			if c.want == nil {
				if strings.Contains(output.stderr, "task worktree") {
					t.Fatalf("unexpected notice:\n%s", output.stderr)
				}
				return
			}
			if got := strings.Count(output.stderr, c.want(r)); got != 1 {
				t.Fatalf("want %q once:\n%s", c.want(r), output.stderr)
			}
		})
	}
}

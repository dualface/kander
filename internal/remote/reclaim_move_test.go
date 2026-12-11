package remote

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
)

func TestReclaimsAfterMove(t *testing.T) {
	cases := []struct {
		state, dispatch string
		replayed        bool
		want            bool
	}{
		{"done", "", false, true},
		{"done", "dispatch-1", false, false},
		{"done", "", true, false},
		{"review", "", false, false},
		{"archived", "", false, false},
	}
	for _, c := range cases {
		if got := reclaimsAfterMove(c.state, c.dispatch, c.replayed); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

// reclaimNotices runs the notices of a completion with a fake reclaim in a
// checkout of the card's repository, and returns what went to stderr and the
// options of the call.
func reclaimNotices(t *testing.T, report TaskWorktreeReport) (string, []TaskWorktreeOptions) {
	t.Helper()
	f := newGCFixture(t)
	f.card(gcTask, "done")
	f.worktree(gcTask, 1)
	t.Chdir(f.repo)
	var calls []TaskWorktreeOptions
	previous, previousStderr := reclaimTaskWorktrees, stderr
	t.Cleanup(func() { reclaimTaskWorktrees, stderr = previous, previousStderr })
	var out bytes.Buffer
	stderr = &out
	reclaimTaskWorktrees = func(_ *Session, _ context.Context, task string, opts TaskWorktreeOptions) TaskWorktreeReport {
		if task != gcTask {
			t.Fatalf("task %q", task)
		}
		calls = append(calls, opts)
		return report
	}
	cfg := config.DefaultConfig()
	reclaimAfterDone(t.Context(), f.s, cfg, api.Task{TaskID: gcTask, State: "done"})
	return out.String(), calls
}

func TestReclaimAfterDoneMergesTheEntriesThatWaitForTheExecutor(t *testing.T) {
	out, calls := reclaimNotices(t, TaskWorktreeReport{Kept: []GCEntry{
		{ID: "t/g1", Reason: "inside", Wait: WorktreeWaitInside},
		{ID: "t/g2", Reason: "running", Wait: WorktreeWaitExecutor},
		{ID: "t/g3", Reason: "dirty"},
	}, Errors: []string{"boom"}})
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].Checkout != cwd || calls[0].Mainline != config.MainlineBranch(config.DefaultConfig()) {
		t.Fatalf("calls: %+v", calls)
	}
	want := []string{
		config.Text("remote.worktree_kept", "t/g3", "dirty"),
		config.Text("remote.worktree_reclaim_pending", "t/g1, t/g2"),
		config.Text("remote.worktree_reclaim_failed", gcTask, "boom"),
	}
	if got := strings.Split(strings.TrimSpace(out), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("notices:\n%s\nwant:\n%s", out, strings.Join(want, "\n"))
	}
}

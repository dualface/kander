package takeover

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

type reclaimCall struct {
	task     string
	opts     remote.TaskWorktreeOptions
	live     bool
	deadline bool
}

// fakeReclaim replaces the reclaim of task worktrees and registers a probe the
// calls must carry.
func fakeReclaim(t *testing.T, report remote.TaskWorktreeReport) (*[]reclaimCall, remote.ExecutorProbe) {
	t.Helper()
	probe := remote.ExecutorProbe(func(context.Context, []remote.RetainedExecution) []string { return nil })
	previousProbe, previous := remote.RegisteredExecutorProbe(), reclaimTaskWorktrees
	remote.RegisterExecutorProbe(probe)
	t.Cleanup(func() {
		remote.RegisterExecutorProbe(previousProbe)
		reclaimTaskWorktrees = previous
	})
	calls := &[]reclaimCall{}
	reclaimTaskWorktrees = func(_ *remote.Session, ctx context.Context, task string, opts remote.TaskWorktreeOptions) remote.TaskWorktreeReport {
		_, deadline := ctx.Deadline()
		*calls = append(*calls, reclaimCall{task: task, opts: opts, live: ctx.Err() == nil, deadline: deadline})
		return report
	}
	return calls, probe
}

// checkoutOfTask makes the working directory a checkout that holds the
// recorded worktree of the card.
func (d *remoteDismiss) checkoutOfTask(t *testing.T) string {
	t.Helper()
	cwd := t.TempDir()
	t.Chdir(cwd)
	if out, err := exec.Command("git", "init", "-q", cwd).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	root, err := d.service.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	intent := filepath.Join(root, "worktree-intents", d.task, "g1.json")
	record, err := json.Marshal(remote.ExecutionWorktree{Path: filepath.Join(cwd, "worktrees", d.task, "g1")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(intent), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(intent, record, 0o600); err != nil {
		t.Fatal(err)
	}
	return cwd
}

func TestRemoteDismissReclaimsTheWorktreesOnEverySuccessPath(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(t *testing.T, d *remoteDismiss)
		runs    int
	}{
		{"exit and replay", func(*testing.T, *remoteDismiss) {}, 2},
		{"target gone and replay", func(t *testing.T, d *remoteDismiss) { t.Setenv("KANBAN_HERDR_STALE_PANE", "w1:p8") }, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newRemoteDismiss(t, "reclaim-dismiss")
			d.retain(t, nil)
			bindDismissProcess(t, "", "")
			calls, probe := fakeReclaim(t, remote.TaskWorktreeReport{})
			cwd := d.checkoutOfTask(t)
			c.arrange(t, d)
			for range c.runs {
				if code, _, stderr := d.run(t); code != 0 {
					t.Fatalf("exit %d: %s", code, stderr)
				}
			}
			if len(*calls) != c.runs {
				t.Fatalf("calls %+v", *calls)
			}
			for _, call := range *calls {
				if call.task != d.task || call.opts.Checkout != cwd || !call.live || !call.deadline ||
					call.opts.Mainline != config.MainlineBranch(config.DefaultConfig()) ||
					reflect.ValueOf(call.opts.Probe).Pointer() != reflect.ValueOf(probe).Pointer() {
					t.Fatalf("call %+v, want checkout %s", call, cwd)
				}
			}
		})
	}
}

// Outside the repository the command cannot be inside a worktree, and the
// kept entries and failures only add notices.
func TestRemoteDismissOutputStandsWhenTheReclaimKeeps(t *testing.T) {
	d := newRemoteDismiss(t, "reclaim-kept")
	d.retain(t, nil)
	bindDismissProcess(t, "", "")
	calls, _ := fakeReclaim(t, remote.TaskWorktreeReport{Kept: []remote.GCEntry{{ID: "t/g1", Reason: "dirty"}, {ID: "t/g2", Reason: "running", Wait: remote.WorktreeWaitExecutor}}, Errors: []string{"boom"}})
	code, stdout, stderr := d.run(t)
	if code != 0 || strings.TrimSpace(stdout) != t_("remote.execution_dismissed", d.task) {
		t.Fatalf("exit %d: %q %s", code, stdout, stderr)
	}
	for _, want := range []string{
		t_("remote.worktree_kept", "t/g1", "dirty"),
		t_("remote.worktree_kept", "t/g2", "running"),
		t_("remote.worktree_reclaim_failed", d.task, "boom"),
	} {
		if strings.Count(stderr, want) != 1 {
			t.Fatalf("want %q once: %s", want, stderr)
		}
	}
	if len(*calls) != 1 || (*calls)[0].opts.Checkout != "" {
		t.Fatalf("calls %+v", *calls)
	}
}

// A refused dismiss removes nothing.
func TestRemoteDismissRefusalReclaimsNothing(t *testing.T) {
	d := newRemoteDismiss(t, "reclaim-refused")
	d.retain(t, nil)
	bindDismissProcess(t, "predecessor-exec", "")
	calls, _ := fakeReclaim(t, remote.TaskWorktreeReport{})
	if code, _, _ := d.run(t); code == 0 || len(*calls) != 0 {
		t.Fatalf("exit %d calls %+v", code, *calls)
	}
}

// The wait for the executor may have spent the context of the dismiss.
func TestReclaimAfterDismissRunsOnItsOwnBudget(t *testing.T) {
	d := newRemoteDismiss(t, "reclaim-budget")
	calls, _ := fakeReclaim(t, remote.TaskWorktreeReport{})
	spent, cancel := context.WithCancel(t.Context())
	cancel()
	reclaimDismissed(spent, config.DefaultConfig(), d.service, api.Task{TaskID: d.task, State: "done"}, "")
	if len(*calls) != 1 || !(*calls)[0].live || !(*calls)[0].deadline {
		t.Fatalf("calls %+v", *calls)
	}
}

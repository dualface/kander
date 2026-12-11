package remote

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

const gcPane = "herdr:pane-1"

func (f *gcFixture) credentialPath(w ExecutionWorktree) string {
	return filepath.Join(credentialDir(f.s.Home, f.s.ServerURL, f.s.Info.ID, gcTask), w.ExecutionID+".json")
}

// sealStop records a successful stop of the current target of c.
func sealStop(c *Credential) {
	target := c.StopTarget()
	c.StopAttempts, c.StopResult = []string{target}, "stopped: "+target
}

// lostCredential writes the credential of a taken-over execution whose
// terminal the worker already stopped, changed by change, and returns its path.
func (f *gcFixture) lostCredential(w ExecutionWorktree, change ...func(*Credential)) string {
	f.t.Helper()
	c := Credential{ServerURL: f.s.ServerURL, ClientID: f.s.Client.ClientID(), ProjectID: f.s.Info.ID, TaskID: gcTask, ExecutionID: w.ExecutionID,
		Generation: w.Generation, Token: "secret-token", Window: gcPane, Session: "claude s-1", Lost: true, LostReason: "taken_over"}
	sealStop(&c)
	for _, apply := range change {
		apply(&c)
	}
	f.writeJSON(filepath.Dir(f.credentialPath(w)), filepath.Base(f.credentialPath(w)), c)
	return f.credentialPath(w)
}

func (f *gcFixture) launchReceipt(name, text string) {
	f.t.Helper()
	f.write(filepath.Join(f.root, "launch-actions"), name, text)
}

func TestGCTreatsASafelyStoppedLostCredentialAsNotHeld(t *testing.T) {
	for _, status := range []string{"stopped", "alive", "unknown"} {
		t.Run(status, func(t *testing.T) {
			f := newGCFixture(t)
			f.card(gcTask, "done")
			w := f.worktree(gcTask, 1)
			path := f.lostCredential(w)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var seen []RetainedExecution
			f.probe = []string{status}
			options := f.options(false)
			probe := options.Probe
			options.Probe = func(ctx context.Context, executions []RetainedExecution) []string {
				seen = append(seen, executions...)
				return probe(ctx, executions)
			}
			result := f.s.CollectGarbage(t.Context(), options)
			if len(seen) != 1 || seen[0].Window != gcPane || seen[0].Session != "claude s-1" || seen[0].ExecutionID != w.ExecutionID || seen[0].TaskID != gcTask || seen[0].Generation != 1 {
				t.Fatalf("probed executions: %+v", seen)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("the credential changed or is gone: %v", err)
			}
			if status == "stopped" {
				if result.Worktrees.Count != 1 || f.registered(w.Path) || f.branchExists(w.Branch) {
					t.Fatalf("the worktree stayed: %+v", result.Worktrees)
				}
				return
			}
			wait := WorktreeWaitExecutor
			if status == "unknown" {
				wait = WorktreeWaitUnconfirmed
			}
			want := GCEntry{ID: gcTask + "/g1", Reason: config.Text("gc.client_executor", gcPane+" "+status, gcTask), Wait: wait}
			if len(result.Worktrees.Kept) != 1 || result.Worktrees.Kept[0] != want || !f.registered(w.Path) {
				t.Fatalf("kept: %+v, want %+v", result.Worktrees.Kept, want)
			}
		})
	}
}

// The credential is the newest record of its execution: an older retained
// record of the same execution is not probed as well.
func TestGCProbesTheCredentialInPlaceOfItsRetainedRecord(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	f.retain(w, "herdr:old-pane")
	f.lostCredential(w)
	var windows []string
	options := f.options(false)
	options.Probe = func(_ context.Context, executions []RetainedExecution) []string {
		for _, e := range executions {
			windows = append(windows, e.Window)
		}
		return slices.Repeat([]string{"stopped"}, len(executions))
	}
	if result := f.s.CollectGarbage(t.Context(), options); result.Worktrees.Count != 1 || !slices.Equal(windows, []string{gcPane}) {
		t.Fatalf("windows %v, result %+v", windows, result.Worktrees)
	}
}

// Every condition of a safe stop is needed; without one the credential still
// holds the worktree, as before.
func TestGCKeepsTheWorktreeOfALostCredentialThatIsNotSafelyStopped(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Credential)
	}{
		{"stop pending", func(c *Credential) { c.StopResult = "pending: " + c.StopTarget() }},
		{"stop unresolved", func(c *Credential) { c.StopResult = "unresolved: " + c.StopTarget() }},
		{"stop not run", func(c *Credential) { c.StopResult = "not-run: " + c.StopTarget() }},
		{"stop result empty", func(c *Credential) { c.StopResult = "" }},
		{"stop result of an older target", func(c *Credential) { c.Window = "herdr:pane-2" }},
		{"no stop attempt", func(c *Credential) { c.StopAttempts = nil }},
		{"no window", func(c *Credential) { c.Window = ""; sealStop(c) }},
		{"no session", func(c *Credential) { c.Session = ""; sealStop(c) }},
		{"process target", func(c *Credential) { c.AgentPID, c.AgentStart, c.BootID = 4242, "start", "boot"; sealStop(c) }},
		{"group credential", func(c *Credential) { c.ResourceKind = "group" }},
		{"integration credential", func(c *Credential) { c.ResourceKind = "integration"; c.StopResult = "ended: " + c.StopTarget() }},
		{"not lost", func(c *Credential) { c.Lost = false }},
		{"other project", func(c *Credential) { c.ProjectID = "p-other" }},
		{"other server", func(c *Credential) { c.ServerURL = "http://127.0.0.1:2" }},
		{"other client", func(c *Credential) { c.ClientID = "c-other" }},
		{"other generation", func(c *Credential) { c.Generation = 2 }},
		{"other task", func(c *Credential) { c.TaskID = "20261101-other-task" }},
		{"other execution", func(c *Credential) { c.ExecutionID = "x-other" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newGCFixture(t)
			f.card(gcTask, "done")
			w := f.worktree(gcTask, 1)
			path := f.lostCredential(w, c.change)
			before, _ := os.ReadFile(path)
			for _, dry := range []bool{true, false} {
				result := f.run(dry)
				if result.Worktrees.Count != 0 || keptReason(result.Worktrees, gcTask+"/g1") != config.Text("gc.client_credential", path) || !f.registered(w.Path) {
					t.Fatalf("dry run %v: %+v", dry, result.Worktrees)
				}
			}
			if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
				t.Fatal("the credential changed")
			}
		})
	}
}

func TestGCKeepsTheWorktreeWhileTheLaunchIsNotComplete(t *testing.T) {
	cases := []struct {
		name     string
		receipts map[string]string
		// record is the receipt the reason names; empty for the plain credential reason.
		record string
		// keep says the worktree stays.
		keep bool
	}{
		{"claim pending", map[string]string{"a.json": `{"schema":1,"kind":"task-launch","execution_id":"x-gc-1","task_id":"` + gcTask + `","phase":"claim-pending"}`}, "", true},
		{"launch complete", map[string]string{"a.json": `{"schema":1,"kind":"task-launch","execution_id":"x-gc-1","task_id":"` + gcTask + `","phase":"complete"}`}, "", false},
		{"unfinished launch of another execution", map[string]string{"a.json": `{"schema":1,"kind":"task-launch","execution_id":"x-gc-9","task_id":"` + gcTask + `","phase":"claim-pending"}`}, "", false},
		{"undecodable receipt", map[string]string{"bad.json": `{`}, "bad.json", true},
		{"receipt of another schema", map[string]string{"s2.json": `{"schema":2,"kind":"task-launch","execution_id":"x-gc-1","task_id":"` + gcTask + `","phase":"complete"}`}, "s2.json", true},
		{"receipt without a task", map[string]string{"nt.json": `{"schema":1,"kind":"task-launch","execution_id":"x-gc-1","phase":"complete"}`}, "nt.json", true},
		{"other schema of another execution", map[string]string{"s2.json": `{"schema":2,"kind":"task-launch","execution_id":"x-gc-9","phase":"claim-pending"}`}, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newGCFixture(t)
			f.card(gcTask, "done")
			w := f.worktree(gcTask, 1)
			path := f.lostCredential(w)
			for name, text := range c.receipts {
				f.launchReceipt(name, text)
			}
			for _, dry := range []bool{true, false} {
				result := f.run(dry)
				if !c.keep {
					if result.Worktrees.Count != 1 {
						t.Fatalf("dry run %v: %+v", dry, result.Worktrees)
					}
					continue
				}
				reason := keptReason(result.Worktrees, gcTask+"/g1")
				if c.record == "" && reason != config.Text("gc.client_credential", path) {
					t.Fatalf("dry run %v: reason %q", dry, reason)
				}
				if c.record != "" && (!strings.Contains(reason, c.record) || !strings.Contains(reason, path) || !strings.Contains(reason, config.Text("remote.launch_receipt_damaged"))) {
					t.Fatalf("dry run %v: reason %q does not name %s", dry, reason, c.record)
				}
				if !f.registered(w.Path) {
					t.Fatal("the worktree is gone")
				}
			}
		})
	}
}

func TestGCKeepsTheWorktreeWhenTheLaunchReceiptsCannotBeRead(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	path := f.lostCredential(w)
	f.write(f.root, "launch-actions", "not a directory\n")
	reason := keptReason(f.run(false).Worktrees, gcTask+"/g1")
	if !strings.Contains(reason, path) || !strings.Contains(reason, filepath.Join(f.root, "launch-actions")) || !f.registered(w.Path) {
		t.Fatalf("reason %q", reason)
	}
}

func TestGCKeepsTheWorktreeOfACredentialThatCannotBeRead(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(f *gcFixture, path string)
		damaged bool
	}{
		{"not JSON", func(f *gcFixture, path string) { f.write(filepath.Dir(path), filepath.Base(path), `{"token":`) }, true},
		{"wrong type", func(f *gcFixture, path string) {
			f.write(filepath.Dir(path), filepath.Base(path), `{"generation":"one","token":"secret-token"}`)
		}, true},
		{"a directory", func(f *gcFixture, path string) {
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newGCFixture(t)
			f.card(gcTask, "done")
			w := f.worktree(gcTask, 1)
			path := f.credentialPath(w)
			c.prepare(f, path)
			reason := keptReason(f.run(false).Worktrees, gcTask+"/g1")
			if reason == "" || !f.registered(w.Path) || strings.Contains(reason, "secret-token") {
				t.Fatalf("reason %q", reason)
			}
			if c.damaged && reason != config.Text("gc.client_credential_damaged", path) {
				t.Fatalf("reason %q", reason)
			}
		})
	}
}

// A dry run and a real run judge the credential alike.
func TestGCDryRunAndRunGiveTheSameReasonForTheCredential(t *testing.T) {
	for _, status := range []string{"alive", "unknown"} {
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		f.lostCredential(w)
		f.probe = []string{status}
		plan, result := f.run(true).Worktrees, f.run(false).Worktrees
		if keptReason(plan, gcTask+"/g1") == "" || keptReason(plan, gcTask+"/g1") != keptReason(result, gcTask+"/g1") {
			t.Fatalf("%s: dry run %q, run %q", status, keptReason(plan, gcTask+"/g1"), keptReason(result, gcTask+"/g1"))
		}
	}
}

// The automatic reclaim shares the judgment: a stopped executor of a lost
// credential does not hold the worktree of a finished card.
func TestReclaimRemovesTheWorktreeOfASafelyStoppedLostCredential(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	path := f.lostCredential(w)
	before, _ := os.ReadFile(path)
	f.requireRemoved(f.reclaim(), w)
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the credential changed or is gone: %v", err)
	}
	other := newGCFixture(t)
	other.card(gcTask, "done")
	kept := other.worktree(gcTask, 1)
	other.lostCredential(kept)
	report := other.reclaim(func(o *TaskWorktreeOptions) { o.Probe = stoppedProbe("alive") })
	if len(report.Removed) != 0 || len(report.Kept) != 1 || report.Kept[0].Wait != WorktreeWaitExecutor {
		t.Fatalf("report: %+v", report)
	}
}

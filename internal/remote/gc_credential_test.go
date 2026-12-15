package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
			before := []byte(testkit.ReadFile(t, path))
			var seen []RetainedExecution
			f.probe = []string{status}
			options := f.options(false)
			probe := options.Probe
			options.Probe = func(ctx context.Context, executions []RetainedExecution) []string {
				seen = append(seen, executions...)
				return probe(ctx, executions)
			}
			result := f.s.CollectGarbage(t.Context(), options)
			testassert.False(t, len(seen) != 1 || seen[0].Window != gcPane || seen[0].Session != "claude s-1" || seen[0].ExecutionID != w.ExecutionID || seen[0].TaskID != gcTask || seen[0].Generation != 1, "probed executions: %+v", seen)
			after, err := os.ReadFile(path)
			testassert.False(t, err != nil || !bytes.Equal(before, after), "the credential changed or is gone: %v", err)
			if status == "stopped" {
				testassert.False(t, result.Worktrees.Count != 1 || f.registered(w.Path) || f.branchExists(w.Branch), "the worktree stayed: %+v", result.Worktrees)
				return
			}
			wait := WorktreeWaitExecutor
			if status == "unknown" {
				wait = WorktreeWaitUnconfirmed
			}
			want := GCEntry{ID: gcTask + "/g1", Reason: config.Text("gc.client_executor", gcPane+" "+status, gcTask), Wait: wait}
			testassert.False(t, len(result.Worktrees.Kept) != 1 || result.Worktrees.Kept[0] != want || !f.registered(w.Path), "kept: %+v, want %+v", result.Worktrees.Kept, want)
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
	result := f.s.CollectGarbage(t.Context(), options)
	testassert.False(t, result.Worktrees.Count != 1 || !slices.Equal(windows, []string{gcPane}), "windows %v, result %+v", windows, result.Worktrees)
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
				testassert.False(t, result.Worktrees.Count != 0 || keptReason(result.Worktrees, gcTask+"/g1") != config.Text("gc.client_credential", path) || !f.registered(w.Path), "dry run %v: %+v", dry, result.Worktrees)
			}
			after, _ := os.ReadFile(path)
			testassert.True(t, bytes.Equal(before, after), "the credential changed")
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
					testassert.Eq(t, result.Worktrees.Count, 1, "dry run %v: %+v", dry, result.Worktrees)
					continue
				}
				reason := keptReason(result.Worktrees, gcTask+"/g1")
				testassert.False(t, c.record == "" && reason != config.Text("gc.client_credential", path), "dry run %v: reason %q", dry, reason)
				testassert.False(t, c.record != "" && (!strings.Contains(reason, c.record) || !strings.Contains(reason, path) || !strings.Contains(reason, config.Text("remote.launch_receipt_damaged"))), "dry run %v: reason %q does not name %s", dry, reason, c.record)
				testassert.True(t, f.registered(w.Path), "the worktree is gone")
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
	testassert.False(t, !strings.Contains(reason, path) || !strings.Contains(reason, filepath.Join(f.root, "launch-actions")) || !f.registered(w.Path), "reason %q", reason)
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
			testassert.NoErr(t, os.MkdirAll(path, 0o700))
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
			testassert.False(t, reason == "" || !f.registered(w.Path) || strings.Contains(reason, "secret-token"), "reason %q", reason)
			testassert.False(t, c.damaged && reason != config.Text("gc.client_credential_damaged", path), "reason %q", reason)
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
	after, err := os.ReadFile(path)
	testassert.False(t, err != nil || !bytes.Equal(before, after), "the credential changed or is gone: %v", err)
	other := newGCFixture(t)
	other.card(gcTask, "done")
	kept := other.worktree(gcTask, 1)
	other.lostCredential(kept)
	report := other.reclaim(func(o *TaskWorktreeOptions) { o.Probe = stoppedProbe("alive") })
	testassert.False(t, len(report.Removed) != 0 || len(report.Kept) != 1 || report.Kept[0].Wait != WorktreeWaitExecutor, "report: %+v", report)
}

// moveTargetPast integrates tip and then moves the integration target past it
// from another clone, so the fixture's repository lacks the target commit and
// a dry run must defer the worktree to the fetch of a run.
func (f *gcFixture) moveTargetPast(w ExecutionWorktree, tip string) {
	f.t.Helper()
	other := filepath.Join(f.t.TempDir(), "other")
	gcGit(f.t, filepath.Dir(other), "clone", f.bare, other)
	gcGit(f.t, w.Path, "push", "origin", tip+":refs/heads/v2")
	gcGit(f.t, other, "fetch", "origin", "v2")
	gcGit(f.t, other, "checkout", "-q", "FETCH_HEAD")
	f.write(other, "later.txt", "later\n")
	gcGit(f.t, other, "add", "later.txt")
	gcGit(f.t, other, "commit", "-m", "Later")
	gcGit(f.t, other, "push", "origin", "HEAD:refs/heads/v2")
}

// The integration fetch changes only its own tracking ref: a configured
// refmap that maps the target onto a local branch, tag following and tag
// pruning leave the user's refs alone.
func TestGCIntegrationFetchChangesNoOtherRef(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	tip := f.commit(w, "delivered\n")
	gcGit(t, f.repo, "push", "origin", tip+":refs/heads/v2")
	gcGit(t, f.repo, "tag", "-a", "-m", "Release", "release-1", tip)
	gcGit(t, f.repo, "push", "origin", "release-1")
	gcGit(t, f.repo, "tag", "-d", "release-1")
	gcGit(t, f.repo, "tag", "local-only", f.base)
	gcGit(t, f.repo, "branch", "mine", f.base)
	for _, setting := range [][]string{{"fetch.prune", "true"}, {"fetch.pruneTags", "true"}, {"remote.origin.pruneTags", "true"}} {
		gcGit(t, f.repo, "config", setting[0], setting[1])
	}
	gcGit(t, f.repo, "config", "--add", "remote.origin.fetch", "+refs/heads/v2:refs/heads/mine")
	result := f.run(false)
	testassert.False(t, result.Worktrees.Count != 1 || result.Incomplete(), "result: %+v", result)
	testassert.Eq(t, gcGit(t, f.repo, "rev-parse", "mine"), f.base, "the refmap must not move the user's branch")
	testassert.Eq(t, gcGit(t, f.repo, "tag"), "local-only", "no tag may be fetched or pruned")
}

// Stale tracking refs below the project's evidence prefix go, also when no
// remote ref was deleted in the same run; other refs stay.
func TestGCRemovesStaleEvidenceTrackingRefs(t *testing.T) {
	f := newGCFixture(t)
	live := api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base)
	f.pushEvidence(live)
	gcGit(t, f.repo, "fetch", "origin", "+refs/heads/kander/*:refs/remotes/origin/kander/*")
	stale := evidenceTracking(f.s.Info.ID) + gcTask + "/g9/" + f.base
	gcGit(t, f.repo, "update-ref", stale, f.base)
	gcGit(t, f.repo, "update-ref", "refs/remotes/origin/feature", f.base)
	refs := gcGit(t, f.repo, "for-each-ref")
	plan := f.run(true)
	testassert.False(t, plan.TrackingRefs.Count != 1 || refs != gcGit(t, f.repo, "for-each-ref"), "plan: %+v", plan.TrackingRefs)
	result := f.run(false)
	testassert.False(t, result.TrackingRefs.Count != 1 || result.Incomplete(), "result: %+v", result)
	after := gcGit(t, f.repo, "for-each-ref", "--format=%(refname)")
	testassert.False(t, strings.Contains(after, stale) || !strings.Contains(after, "refs/remotes/origin/kander/"+strings.TrimPrefix(live, "refs/heads/kander/")) || !strings.Contains(after, "refs/remotes/origin/feature"), "only the stale tracking ref goes:\n%s", after)
}

// A standalone card's integration source ref belongs to the card's scope: it
// goes when it is the only evidence ref left.
func TestGCDeletesTheIntegrationSourceOfAStandaloneCard(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	source := api.IntegrationSourceRef(f.s.Info.ID, "x-integration", f.base)
	f.pushEvidence(source)
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Tasks: []string{gcTask}, Sources: []api.EvidenceSource{{ExecutionID: "x-integration", Commit: f.base}}}
	plan := f.run(true)
	testassert.False(t, plan.EvidenceRefs.Count != 1 || !f.remoteHas(source), "plan: %+v", plan.EvidenceRefs)
	result := f.run(false)
	testassert.False(t, result.EvidenceRefs.Count != 1 || result.Incomplete() || f.remoteHas(source), "result: %+v", result)
}

// Without a client project directory the bound project's evidence refs are
// still handled through the checkout; the directory is not created.
func TestGCHandlesEvidenceRefsWithoutAProjectDirectory(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	ref := api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base)
	f.pushEvidence(ref)
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Tasks: []string{gcTask}}
	testassert.NoErr(t, os.RemoveAll(f.root))
	plan := f.run(true)
	testassert.False(t, plan.EvidenceRefs.Count != 1 || exists(t, f.root), "plan: %+v", plan)
	result := f.run(false)
	testassert.False(t, result.EvidenceRefs.Count != 1 || result.Incomplete() || f.remoteHas(ref), "result: %+v", result)
}

// A plan whose only items are a deferred worktree or an emptied task
// directory still runs: the deferred worktree is judged after the fetch.
func TestGCCommandRunsAPlanWithOnlyDeferredOrDirectoryWork(t *testing.T) {
	t.Run("deferred", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		f.moveTargetPast(w, f.commit(w, "delivered\n"))
		c := &gcCommand{f: f, skipped: "remote"}
		code, out, errOut := c.run(t, "--yes")
		testassert.False(t, code != 0 || f.registered(w.Path) || !strings.Contains(out, config.Text("gc.result_header")), "exit %d\n%s\n%s", code, out, errOut)
	})
	t.Run("empty directory", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "done")
		dir := filepath.Join(f.root, "worktrees", gcTask)
		testassert.NoErr(t, os.MkdirAll(dir, 0o700))
		c := &gcCommand{f: f, skipped: "remote"}
		code, out, errOut := c.run(t, "--yes")
		testassert.False(t, code != 0 || exists(t, dir), "exit %d\n%s\n%s", code, out, errOut)
	})
}

// interruptAfterWorktree leaves what a run interrupted right after the
// worktree removal leaves: the removal record, the branch and the intent.
func (f *gcFixture) interruptAfterWorktree(w ExecutionWorktree, tip string) string {
	f.t.Helper()
	record := gcRemoval{Schema: 1, Repository: f.repo, Path: w.Path, Branch: w.Branch, Tip: tip, ExecutionID: w.ExecutionID, Generation: w.Generation}
	data, _ := json.Marshal(record)
	path := filepath.Join(f.root, "gc-removals", gcTask, "g1.json")
	f.write(filepath.Dir(path), filepath.Base(path), string(data))
	gcGit(f.t, f.repo, "worktree", "remove", w.Path)
	return path
}

func TestGCFinishesARemovalInterruptedAfterTheWorktree(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	record := f.interruptAfterWorktree(w, f.base)
	intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
	plan := f.run(true)
	testassert.False(t, plan.Branches.Count != 1 || plan.Empty() || !f.branchExists(w.Branch) || !exists(t, record), "plan: %+v", plan)
	result := f.run(false)
	testassert.False(t, result.Branches.Count != 1 || result.Incomplete() || f.branchExists(w.Branch) || exists(t, intent) || exists(t, record), "result: %+v", result)
}

func TestGCKeepsABranchThatMovedAfterAnInterruptedRemoval(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	moved := f.commit(w, "later work\n")
	record := f.interruptAfterWorktree(w, f.base)
	result := f.run(false)
	testassert.False(t, keptReason(result.Branches, w.Branch) != config.Text("gc.client_branch_moved", f.base, moved) || !f.branchExists(w.Branch) || exists(t, record), "result: %+v", result)
}

// usePartialClone makes the fixture work in a blobless partial clone of its
// origin, whose promisor remote would serve missing objects on demand.
func (f *gcFixture) usePartialClone() string {
	f.t.Helper()
	gcGit(f.t, f.bare, "config", "uploadpack.allowFilter", "true")
	gcGit(f.t, f.bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	partial := filepath.Join(f.t.TempDir(), "partial")
	gcGit(f.t, filepath.Dir(partial), "clone", "--filter=blob:none", "--no-checkout", "file://"+f.bare, partial)
	gcGit(f.t, partial, "remote", "set-url", "origin", f.bare)
	gcGit(f.t, partial, "checkout", "-q", "-B", "main", f.base)
	f.repo, f.checkout = partial, partial
	return partial
}

// withoutLazyFetchControl stands for a Git older than 2.45, which cannot be
// kept from fetching lazily.
func withoutLazyFetchControl(t *testing.T) {
	previous := gcLazyFetchControl
	t.Cleanup(func() { gcLazyFetchControl = previous })
	gcLazyFetchControl = func() bool { return false }
}

// A Git that cannot be kept from fetching lazily runs no probe in a partial
// clone's dry run: the worktree is deferred before any of them, and the object
// store does not change. A full clone has nothing to fetch lazily.
func TestGCDryRunDefersAPartialCloneWhenGitCannotStopLazyFetch(t *testing.T) {
	withoutLazyFetchControl(t)
	f := newGCFixture(t)
	partial := f.usePartialClone()
	f.card(gcTask, "done")
	f.worktree(gcTask, 1)
	before := gcGit(t, partial, "count-objects", "-v")
	plan := f.run(true)
	testassert.False(t, len(plan.Worktrees.Deferred) != 1 || plan.Worktrees.Deferred[0].Reason != config.Text("gc.client_lazy_fetch_deferred") || plan.Worktrees.Count != 0, "plan: %+v", plan.Worktrees)
	testassert.Eq(t, gcGit(t, partial, "count-objects", "-v"), before, "the object store changed")
	full := newGCFixture(t)
	full.card(gcTask, "done")
	full.worktree(gcTask, 1)
	if plan := full.run(true); plan.Worktrees.Count != 1 || len(plan.Worktrees.Deferred) != 0 {
		t.Fatalf("a full clone is judged as before: %+v", plan.Worktrees)
	}
}

// A dry run in a partial clone never fetches a missing object lazily: the
// worktree is deferred and the object store does not change.
func TestGCDryRunNeverFetchesLazilyInAPartialClone(t *testing.T) {
	f := newGCFixture(t)
	partial := f.usePartialClone()
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	tip := f.commit(w, "delivered\n")
	f.moveTargetPast(w, tip)
	target := strings.Fields(gcGit(t, f.bare, "rev-parse", "refs/heads/v2"))[0]
	objects := func() string { return gcGit(t, partial, "count-objects", "-v") }
	before := objects()
	plan := f.run(true)
	testassert.False(t, len(plan.Worktrees.Deferred) != 1 || plan.Worktrees.Count != 0, "plan: %+v", plan)
	testassert.Eq(t, objects(), before, "the object store changed:\n%s\n%s", before, objects())
	probe := exec.Command("git", "-C", partial, "cat-file", "-e", target+"^{commit}")
	probe.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1")
	testassert.NotNil(t, probe.Run(), "the target commit must still be missing")
}

// A journal record that cannot be read or decoded is a kept entry with the
// reason, never silently skipped.
func TestGCReportsJournalRecordsItCannotRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions that bind the user")
	}
	f := newGCFixture(t)
	f.card(gcTask, "done")
	f.write(filepath.Join(f.root, "launch-actions"), "damaged.json", "{not json")
	f.write(filepath.Join(f.root, "request-calls"), "locked.json", `{"schema":1,"task_id":"`+gcTask+`","phase":"complete"}`)
	locked := filepath.Join(f.root, "request-calls", "locked.json")
	testassert.NoErr(t, os.Chmod(locked, 0))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o600) })
	result := f.run(true)
	testassert.False(t, keptReason(result.Journal, "launch-actions/damaged.json") == "" || keptReason(result.Journal, "request-calls/locked.json") == "" || !result.Incomplete(), "result: %+v", result.Journal)
}

// The working directory guard compares physical paths: a checkout entered
// through a symbolic link still protects its worktree.
func TestGCKeepsTheWorktreeTheCommandEnteredThroughALink(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(w.Path, link); err != nil {
		t.Skip("symbolic links are not available: ", err)
	}
	f.checkout = link
	result := f.run(false)
	testassert.False(t, keptReason(result.Worktrees, gcTask+"/g1") != config.Text("gc.client_inside") || !f.registered(w.Path), "result: %+v", result.Worktrees)
}

// Integration evidence counts only from the project's common remote: a clone
// whose origin is a fork keeps the worktree even when the fork integrated it.
func TestGCKeepsAWorktreeWhoseCloneTracksAnotherRemote(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	tip := f.commit(w, "delivered\n")
	fork := filepath.Join(t.TempDir(), "fork.git")
	gcGit(t, filepath.Dir(fork), "clone", "--bare", f.bare, fork)
	gcGit(t, f.repo, "remote", "set-url", "origin", fork)
	gcGit(t, f.repo, "push", "origin", tip+":refs/heads/v2")
	f.checkout = ""
	result := f.run(false)
	testassert.False(t, !strings.HasPrefix(keptReason(result.Worktrees, gcTask+"/g1"), strings.SplitN(config.Text("gc.client_origin_unverified", f.repo, "x"), ":", 2)[0]) || !f.registered(w.Path) || !f.branchExists(w.Branch), "result: %+v", result.Worktrees)
}

// gcCLI runs `kander gc` with the production open against a fake server and
// records the requests it makes.
func gcCLI(t *testing.T, home string, project api.Project) (run func(args ...string) (int, string, string), methods func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(project)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/"+project.ID+"/tasks":
			_ = json.NewEncoder(w).Encode(api.TaskList{})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: r.URL.Path})
		}
	}))
	t.Cleanup(hs.Close)
	t.Setenv(EnvClientHome, home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv(EnvExecutionID, "")
	t.Setenv(EnvCoordinatorExecutionID, "")
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Server.URL = hs.URL
	cfg.Project.Name = project.Name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	chdir(t, t.TempDir())
	return func(args ...string) (int, string, string) {
			return commandtest.Capture(func() int { return commandtest.Run(NewGCCommand(nil), args...) })
		}, func() []string {
			mu.Lock()
			defer mu.Unlock()
			return append([]string(nil), seen...)
		}
}

// On a host that never ran a client command, a dry run creates no client
// identity or directory and sends only reads; the server part is still
// planned, because a local server can hold data without a client here.
func TestGCCommandCreatesNothingOnAnEmptyHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	run, methods := gcCLI(t, home, api.Project{ID: "p-gcopen", Name: "demo"})
	previous := resolveServerGC
	t.Cleanup(func() { resolveServerGC = previous })
	planned := 0
	resolveServerGC = func(context.Context, string) (serverGC, string, error) {
		return func(_ context.Context, req api.ServerGCRequest) (api.ServerGCReport, error) {
			planned++
			return api.ServerGCReport{DryRun: req.DryRun}, nil
		}, "", nil
	}
	code, out, errOut := run("--dry-run", "--json")
	var report GCReport
	err := json.Unmarshal([]byte(out), &report)
	testassert.False(t, err != nil || code != 0 || len(report.Projects) != 1 || exists(t, home) || planned != 1, "exit %d, planned %d\n%s\n%s", code, planned, out, errOut)
	for _, request := range methods() {
		if !strings.HasPrefix(request, http.MethodGet+" ") || !strings.Contains(request, "/api/v1/") {
			t.Fatalf("an unidentified plan sends only reads: %v", methods())
		}
	}
}

// Without a client identity the local categories cannot tell this host's
// claims and credentials: local data of the project is reported and kept,
// while the evidence refs are still handled through the checkout.
func TestGCReportsLocalDataItCannotJudgeWithoutAnIdentity(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	ref := api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base)
	f.pushEvidence(ref)
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Tasks: []string{gcTask}}
	before := snapshot(t, f.root)
	opts := f.options(false)
	opts.Unidentified = true
	result := f.s.CollectGarbage(t.Context(), opts)
	testassert.False(t, len(result.Errors) != 1 || !strings.Contains(result.Errors[0], "client-id") || result.EvidenceRefs.Count != 1 || f.remoteHas(ref), "result: %+v", result)
	testassert.False(t, !f.registered(w.Path) || !sameSnapshot(before, snapshot(t, f.root)), "the local data must stay")
}

// With a client identity the plan only reads: it registers no project,
// starts no worker and writes nothing below the client directory.
func TestGCCommandOnlyReadsWhilePlanning(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	testassert.NoErr(t, os.MkdirAll(home, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(home, "client-id"), []byte("c-gc-open\n"), 0o600))
	run, methods := gcCLI(t, home, api.Project{ID: "p-gcopen", Name: "demo"})
	before := snapshot(t, home)
	code, out, errOut := run("--dry-run", "--client-only")
	testassert.False(t, code != 0 || !sameSnapshot(before, snapshot(t, home)), "exit %d\n%s\n%s", code, out, errOut)
	entries, _ := os.ReadDir(home)
	testassert.Eq(t, len(entries), 1, "the client directory gained entries")
	for _, request := range methods() {
		if !strings.HasPrefix(request, http.MethodGet+" ") {
			t.Fatalf("a plan sends only reads: %v", methods())
		}
	}
}

// A failed `git worktree remove` whose worktree directory is gone and whose
// registration Git dropped finishes the removal: the branch, the intent and
// the record go in the same run, and the Git error is reported. A Git wrapper
// runs the real removal and then reports an error, the way a removal that
// finished before its process was reaped does.
func TestGCFinishesARemovalWhoseGitErrorLeftNoDirectory(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	wrapGit(t, `"$real" "$@"
code=$?
case "$*" in *"worktree remove"*) echo "`+gcRemoveFailure+`" >&2; exit 1;; esac
exit $code
`)
	result := f.run(false)
	testassert.False(t, result.Worktrees.Count != 1 || !result.Incomplete() || len(result.Errors) != 1 || !strings.Contains(result.Errors[0], gcRemoveFailure), "the removal counts and its Git error is reported: %+v", result)
	testassert.False(t, f.registered(w.Path) || f.branchExists(w.Branch) || exists(t, filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")) || exists(t, filepath.Join(f.root, "gc-removals", gcTask, "g1.json")), "worktree, branch, intent and record must go: %+v", result)
}

// gcRemoveFailure is the stderr line the Git wrappers print for a failed
// removal.
const gcRemoveFailure = "fatal: simulated worktree removal failure"

// wrapGit puts a POSIX shell script named git first on PATH for the rest of
// the test. The script body sees the real Git as $real.
func wrapGit(t *testing.T, body string) {
	t.Helper()
	testkit.SkipOnWindows(t, "the Git wrapper is a POSIX shell script")
	real, err := exec.LookPath("git")
	testassert.NoErr(t, err)
	bin := t.TempDir()
	testassert.NoErr(t, os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nreal='"+real+"'\n"+body), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

package remote

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/integrationaction"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// gcRemoveLeavesRegistration is a Git wrapper whose `worktree remove` deletes
// only the directory and fails, and whose `worktree prune` fails, so Git keeps
// the registration of a worktree whose directory is gone.
const gcRemoveLeavesRegistration = `case "$*" in
*"worktree remove "*) for last; do :; done; rm -rf "$last"; echo "` + gcRemoveFailure + `" >&2; exit 1;;
*"worktree prune"*) echo "fatal: simulated prune failure" >&2; exit 1;;
esac
exec "$real" "$@"
`

// A Git error of the removal makes `kander gc` exit 1 even when the worktree
// went.
func TestGCCommandExitsOneAfterAFailedWorktreeRemoval(t *testing.T) {
	f, w := removable(t)
	wrapGit(t, `"$real" "$@"
code=$?
case "$*" in *"worktree remove"*) echo "`+gcRemoveFailure+`" >&2; exit 1;; esac
exit $code
`)
	c := &gcCommand{f: f, skipped: "remote"}
	code, out, errOut := c.run(t, "--yes")
	testassert.False(t, code != 1 || f.registered(w.Path) || !strings.Contains(out, gcRemoveFailure), "exit %d\n%s\n%s", code, out, errOut)
}

// While Git still registers a worktree whose directory is gone, the branch, the
// intent and the removal record stay, in the run that removed the directory
// and in the run that resumes the record; a dry run then changes nothing in
// Git's registry, and the first run whose prune clears the registration
// finishes the removal.
func TestGCKeepsTheRemovalWhileGitStillRegistersTheWorktree(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
	record := filepath.Join(f.root, "gc-removals", gcTask, "g1.json")
	stays := func(step string, result GCProject) {
		t.Helper()
		testassert.False(t, exists(t, w.Path) || !f.registered(w.Path) || !f.branchExists(w.Branch) || !exists(t, intent) || !exists(t, record) || !result.Incomplete(), "%s: the branch, the intent and the record must stay: %+v", step, result)
		reason := keptReason(result.Worktrees, gcTask+"/g1")
		testassert.True(t, strings.HasPrefix(reason, config.Text("gc.client_still_registered", w.Path)), "%s: the kept reason names the registration: %q", step, reason)
	}
	path := os.Getenv("PATH")
	wrapGit(t, gcRemoveLeavesRegistration)

	result := f.run(false)
	stays("removal", result)
	testassert.False(t, !strings.Contains(strings.Join(result.Errors, "\n"), gcRemoveFailure) || result.Worktrees.Count != 0, "the Git error is reported and nothing counts as removed: %+v", result)
	stays("resumed removal", f.run(false))

	t.Setenv("PATH", path)
	registry := filepath.Join(f.repo, ".git", "worktrees")
	before := snapshot(t, registry)
	plan := f.run(true)
	testassert.False(t, !sameSnapshot(before, snapshot(t, registry)) || !f.registered(w.Path) || !f.branchExists(w.Branch) || !exists(t, record) || plan.Incomplete() || plan.Branches.Count != 1, "a dry run prunes nothing and plans the branch: %+v", plan)

	prunes := filepath.Join(t.TempDir(), "prunes")
	wrapGit(t, `case "$*" in *"worktree prune"*) echo prune >> '`+prunes+`';; esac
exec "$real" "$@"
`)
	result = f.run(false)
	testassert.False(t, result.Incomplete() || f.registered(w.Path) || f.branchExists(w.Branch) || exists(t, intent) || exists(t, record), "the run that clears the registration finishes the removal: %+v", result)
	log, err := os.ReadFile(prunes)
	testassert.False(t, err != nil || string(log) != "prune\n", "the registry is pruned once: %q %v", log, err)
}

// A second launcher has its own action key. The original failed launch
// remains on disk after the later invocation completes the task.
func rollbackGCFixture(t *testing.T, window string) (*gcFixture, ExecutionWorktree, LocalAction) {
	t.Helper()
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	c := Credential{
		ServerURL: f.s.ServerURL, ClientID: f.s.Client.ClientID(), ProjectID: f.s.Info.ID,
		TaskID: gcTask, ExecutionID: w.ExecutionID, Generation: w.Generation,
		Token: "fixture", Session: "codex first", Window: window,
	}
	if window != "" {
		c.Worktree, c.Branch, c.BaseCommit = w.Path, w.Branch, w.Base
	}
	testassert.NoErr(t, f.s.SaveCredential(c))
	testassert.NoErr(t, RemoveCredential(f.s.Home, c))
	f.writeJSON(f.s.launchActionsDir(), "second.json", LocalAction{Schema: 1, Kind: "task-launch", TaskID: gcTask, ExecutionID: "x-gc-2", Phase: "complete"})
	return f, w, LocalAction{
		Schema: 1, Kind: "task-launch", TaskID: gcTask, ExecutionID: w.ExecutionID, Phase: "failed",
		Session: c.Session, AgentCommand: AgentCommandPending, ClaimKey: client.NewKey(),
		ClaimInput: &api.ClaimRequest{ClientID: c.ClientID, ExecutionID: c.ExecutionID, Start: &api.StartInput{Session: c.Session}},
	}
}

func TestGCRolledBackLaunchAllowsReclaim(t *testing.T) {
	for _, mode := range []string{"gc", "worker"} {
		t.Run(mode, func(t *testing.T) {
			f, w, action := rollbackGCFixture(t, gcPane)
			f.writeJSON(f.s.launchActionsDir(), "first.json", action)
			plan := f.run(true)
			testassert.False(t, plan.Worktrees.Count != 1 || !f.registered(w.Path), "settled launch preview: %+v", plan)
			if mode == "worker" {
				opts := f.options(false)
				got := f.s.ReclaimTaskWorktrees(t.Context(), gcTask, TaskWorktreeOptions{Checkout: opts.Checkout, Mainline: opts.Mainline, Probe: opts.Probe})
				testassert.False(t, len(got.Removed) != 1 || len(got.Errors)+len(got.Kept) != 0, "worker reclaim: %+v", got)
			} else if got := f.run(false); got.Worktrees.Count != 1 || got.Branches.Count != 1 {
				t.Fatalf("gc: %+v", got)
			}
			testassert.False(t, exists(t, w.Path) || f.registered(w.Path) || f.branchExists(w.Branch) || !exists(t, filepath.Join(f.s.launchActionsDir(), "first.json")), "reclamation must remove the tree and branch while preserving the retry receipt")
		})
	}
}

func TestGCRolledBackLaunchRequiresSettlementAndSafeTree(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*gcFixture, ExecutionWorktree, *LocalAction)
	}{
		{"launching", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.Phase = "launching" }},
		{"unresolved", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.Phase = "unresolved" }},
		{"uncertain rollback", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) {
			a.Phase = "claim-pending"
			a.Result = json.RawMessage(`{"key":"pending"}`)
		}},
		{"pending payload", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) {
			a.Result = json.RawMessage(`{"key":"pending"}`)
		}},
		{"foreign task", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.TaskID = "other-task" }},
		{"other journal", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.Kind = "native-resume-command" }},
		{"missing claim key", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.ClaimKey = "" }},
		{"missing claim", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.ClaimInput = nil }},
		{"foreign execution", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.ClaimInput.ExecutionID = "other-execution" }},
		{"foreign client", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.ClaimInput.ClientID = "other-client" }},
		{"credential remains", func(f *gcFixture, w ExecutionWorktree, _ *LocalAction) { f.lostCredential(w) }},
		{"retained executor alive", func(f *gcFixture, _ ExecutionWorktree, _ *LocalAction) { f.probe = []string{"alive"} }},
		{"dirty", func(f *gcFixture, w ExecutionWorktree, _ *LocalAction) { f.write(w.Path, "work.txt", "user edit\n") }},
		{"unintegrated", func(f *gcFixture, w ExecutionWorktree, _ *LocalAction) { f.commit(w, "new commit\n") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, w, action := rollbackGCFixture(t, gcPane)
			tc.change(f, w, &action)
			f.writeJSON(f.s.launchActionsDir(), "first.json", action)
			for _, dry := range []bool{true, false} {
				got := f.run(dry)
				testassert.False(t, got.Worktrees.Count != 0 || len(got.Worktrees.Kept) != 1 || !exists(t, w.Path) || !f.registered(w.Path) || !f.branchExists(w.Branch), "dry=%v: unsafe reclaim: %+v", dry, got)
			}
		})
	}
}

func rollbackBeforePane(t *testing.T) (*gcFixture, ExecutionWorktree, LocalAction, RetainedExecution, string) {
	t.Helper()
	f, w, a := rollbackGCFixture(t, "")
	dir := filepath.Join(f.s.Home, "retained-executions", projectNamespace(f.s.ServerURL, f.s.Info.ID), gcTask)
	e := testkit.ReadJSON[RetainedExecution](t, filepath.Join(dir, w.ExecutionID+".json"))
	return f, w, a, e, dir
}

// ExerciseRollbackBeforePane lets the external test inject the production
// liveness probe, which imports remote. The worker uses its registered probe.
func ExerciseRollbackBeforePane(t *testing.T, probe ExecutorProbe) {
	t.Helper()
	for _, mode := range []string{"gc", "worker"} {
		t.Run(mode, func(t *testing.T) {
			f, w, a, e, dir := rollbackBeforePane(t)
			if got := probe(t.Context(), []RetainedExecution{e}); len(got) != 1 || got[0] != "unknown" {
				t.Fatalf("session without a window: %v", got)
			}
			opts := f.options(false)
			opts.Probe = probe
			run := func(want int) {
				t.Helper()
				if mode == "worker" {
					got := f.s.ReclaimTaskWorktrees(t.Context(), gcTask, TaskWorktreeOptions{Checkout: opts.Checkout, Mainline: opts.Mainline})
					testassert.False(t, len(got.Removed) != want || len(got.Errors) != 0, "worker: %+v", got)
				} else {
					got := f.s.CollectGarbage(t.Context(), opts)
					testassert.False(t, got.Worktrees.Count != want || got.Branches.Count != want, "gc: %+v", got)
				}
			}
			run(0) // No proof yet.
			if mode == "worker" {
				a.Takeover = true
				a.AllocationState = AllocationReady
				a.ClaimInput.Start.Session = "codex"
				e.Worktree, e.Branch, e.BaseCommit = w.Path, w.Branch, w.Base
				f.writeJSON(dir, e.ExecutionID+".json", e)
			}
			f.writeJSON(f.s.launchActionsDir(), "first.json", a)
			other := e
			other.ExecutionID = "other-execution"
			f.writeJSON(dir, other.ExecutionID+".json", other)
			run(0)
			testassert. // Another unknown executor shares the generation.
					NoErr(t, os.Remove(filepath.Join(dir, other.ExecutionID+".json")))
			f.write(w.Path, "unsaved", "edit")
			run(0)
			testassert.NoErr(t, os.Remove(filepath.Join(w.Path, "unsaved")))
			opts.DryRun = true
			plan := f.s.CollectGarbage(t.Context(), opts)
			testassert.False(t, plan.Worktrees.Count != 1 || !f.registered(w.Path), "preview: %+v", plan)
			opts.DryRun = false
			run(1)
			run(0)
			testassert.False(t, f.registered(w.Path) || exists(t, w.Path) || f.branchExists(w.Branch) || !exists(t, filepath.Join(dir, w.ExecutionID+".json")) || !exists(t, filepath.Join(f.s.launchActionsDir(), "first.json")), "expected only the worktree and branch to be removed")
		})
	}
}

func TestGCRolledBackProbeRequiresExactUndeliveredRecord(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*LocalAction, *RetainedExecution)
	}{
		{"successful", func(a *LocalAction, _ *RetainedExecution) { a.Phase = "complete" }},
		{"sent", func(a *LocalAction, _ *RetainedExecution) { a.AgentCommand = AgentCommandSent }},
		{"legacy", func(a *LocalAction, _ *RetainedExecution) { a.AgentCommand = "" }},
		{"no start", func(a *LocalAction, _ *RetainedExecution) { a.ClaimInput.Start = nil }},
		{"foreign frozen session", func(a *LocalAction, _ *RetainedExecution) { a.ClaimInput.Start.Session = "codex other" }},
		{"unconfirmed allocation", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState = "codex", "codex", AllocationPending
		}},
		{"other allocated agent", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState = "other", "other", AllocationReady
		}},
		{"invalid allocation", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState, a.Session = "codex", "codex", AllocationReady, "codex bad id"
		}},
		{"unrelated allocation", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState = "codex", "codex other", AllocationReady
		}},
		{"sent after allocation", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState, a.AgentCommand = "codex", "codex", AllocationReady, AgentCommandSent
		}},
		{"non-container allocation", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState = "codex", "codex", AllocationReady
			a.ClaimInput.Start.Window, a.Window, e.Window = "terminal", "terminal", "terminal"
		}},
		{"foreign predecessor", func(a *LocalAction, _ *RetainedExecution) { a.Takeover = true; a.ClaimInput.ExpectedGeneration = 9 }},
		{"unexpected predecessor", func(a *LocalAction, _ *RetainedExecution) { a.ClaimInput.ExpectedGeneration = 9 }},
		{"addressed start", func(a *LocalAction, _ *RetainedExecution) { a.ClaimInput.Start.Window = gcPane }},
		{"addressed receipt", func(a *LocalAction, _ *RetainedExecution) { a.Window = gcPane }},
		{"pid", func(a *LocalAction, _ *RetainedExecution) { a.AgentPID = 1 }},
		{"process start", func(a *LocalAction, _ *RetainedExecution) { a.AgentStart = "1" }},
		{"boot", func(a *LocalAction, _ *RetainedExecution) { a.BootID = "boot" }},
		{"server", func(_ *LocalAction, e *RetainedExecution) { e.ServerURL = "other" }},
		{"client", func(_ *LocalAction, e *RetainedExecution) { e.ClientID = "other" }},
		{"project", func(_ *LocalAction, e *RetainedExecution) { e.ProjectID = "other" }},
		{"task", func(_ *LocalAction, e *RetainedExecution) { e.TaskID = "other" }},
		{"execution", func(_ *LocalAction, e *RetainedExecution) { e.ExecutionID = "other" }},
		{"generation", func(_ *LocalAction, e *RetainedExecution) { e.Generation++ }},
		{"session", func(_ *LocalAction, e *RetainedExecution) { e.Session = "codex other" }},
		{"window", func(_ *LocalAction, e *RetainedExecution) { e.Window = gcPane }},
		{"path", func(_ *LocalAction, e *RetainedExecution) { e.Worktree = "other" }},
		{"branch", func(_ *LocalAction, e *RetainedExecution) { e.Branch = "other" }},
		{"base", func(_ *LocalAction, e *RetainedExecution) { e.BaseCommit = "other" }},
		{"duplicate", func(*LocalAction, *RetainedExecution) {}},
		{"misnamed", func(*LocalAction, *RetainedExecution) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, w, a, e, dir := rollbackBeforePane(t)
			e.Worktree = w.Path
			tc.change(&a, &e)
			f.writeJSON(f.s.launchActionsDir(), "first.json", a)
			if tc.name == "duplicate" {
				f.writeJSON(f.s.launchActionsDir(), "another.json", a)
			}
			name := w.ExecutionID + ".json"
			if tc.name == "misnamed" {
				testassert.NoErr(t, os.Remove(filepath.Join(dir, name)))
				name = "other.json"
			}
			f.writeJSON(dir, name, e)
			f.probe = []string{"unknown"}
			got := f.run(false)
			testassert.False(t, got.Worktrees.Count != 0 || len(got.Worktrees.Kept) != 1 || !f.registered(w.Path) || !f.branchExists(w.Branch), "unsafe reclaim: %+v", got)
		})
	}
}

// ExerciseDeferredRollback persists the receipt and credential separately in
// launch order. Recovery can find the original session on the card even after
// the journal has recorded the allocated session.
func ExerciseDeferredRollback(t *testing.T, probe ExecutorProbe) {
	for _, tc := range []struct {
		name, allocation, session string
		updated                   bool
	}{
		{"before allocation", "", "codex", false},
		{"allocation in progress", AllocationPending, "codex", false},
		{"receipt only", AllocationReady, "codex first", false},
		{"credential updated", AllocationReady, "codex first", true},
	} {
		for _, mode := range []string{"gc", "worker"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				f := newGCFixture(t)
				f.card(gcTask, "done")
				takeover := mode == "worker"
				generation := uint64(1)
				if takeover {
					generation = 3
				}
				w := f.worktree(gcTask, generation)
				c := Credential{
					ServerURL: f.s.ServerURL, ClientID: f.s.Client.ClientID(), ProjectID: f.s.Info.ID,
					TaskID: gcTask, ExecutionID: w.ExecutionID, Generation: generation, Token: "fixture", Session: "codex",
				}
				a := LocalAction{
					Schema: 1, Kind: "task-launch", TaskID: gcTask, ExecutionID: c.ExecutionID, Phase: "claim-pending",
					Session: c.Session, AgentCommand: AgentCommandPending, ClaimKey: client.NewKey(), Takeover: takeover,
					ClaimInput: &api.ClaimRequest{
						ClientID: c.ClientID, ExecutionID: c.ExecutionID, ExpectedGeneration: generation - 1,
						Start: &api.StartInput{Session: c.Session},
					},
				}
				f.writeJSON(f.s.launchActionsDir(), "first.json", a)
				testassert.NoErr(t, f.s.SaveCredential(c))
				c.Worktree, c.Branch, c.BaseCommit = w.Path, w.Branch, w.Base
				testassert.NoErr(t, WriteCredential(f.s.Home, c))
				a.Session, a.AllocationState = tc.session, tc.allocation
				f.writeJSON(f.s.launchActionsDir(), "first.json", a)
				if tc.updated {
					c.Session = a.Session
					testassert.NoErr(t, WriteCredential(f.s.Home, c))
				}
				testassert.NoErr(t, RemoveCredential(f.s.Home, c))
				opts := f.options(false)
				opts.Probe = probe
				if got := f.s.CollectGarbage(t.Context(), opts); got.Worktrees.Count != 0 || !f.registered(w.Path) {
					t.Fatalf("unsettled: %+v", got)
				}
				a.Phase = "failed"
				f.writeJSON(f.s.launchActionsDir(), "first.json", a)
				if mode == "worker" {
					got := f.s.ReclaimTaskWorktrees(t.Context(), gcTask, TaskWorktreeOptions{Checkout: opts.Checkout, Mainline: opts.Mainline})
					testassert.False(t, len(got.Removed) != 1 || len(got.Errors) != 0, "reclaim: %+v", got)
				} else if got := f.s.CollectGarbage(t.Context(), opts); got.Worktrees.Count != 1 || got.Branches.Count != 1 {
					t.Fatalf("gc: %+v", got)
				}
				testassert.False(t, f.registered(w.Path) || exists(t, w.Path) || f.branchExists(w.Branch), "worktree or branch remains")
			})
		}
	}
}

func expiredContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	t.Cleanup(cancel)
	return ctx
}

func canceledContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

// requireTransportFailure checks one error of a Git process that did not run to
// its end: the cause class is reachable, the local text states the cause after
// the fixed text, and the text for the server is the fixed text alone.
func requireTransportFailure(t *testing.T, err, cause error) {
	t.Helper()
	testassert.Err(t, err, "no error")
	testassert.ErrIs(t, err, cause, "errors.Is(")
	var git *gitError
	testassert.True(t, errors.As(err, &git), "%T holds no *gitError", err)
	plain := config.Text("remote.git_interrupted")
	testassert.False(t, !strings.HasPrefix(err.Error(), plain) || len(err.Error()) <= len(plain), "local text %q does not state a cause after %q", err, plain)
	testassert.Eq(t, ServerText(err), plain, "ServerText")
}

func TestGitCommandTransportFailureKeepsTheCause(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			useLanguage(t, lang)
			dir := t.TempDir()
			_, err := gitCommand(expiredContext(t), dir, "version")
			requireTransportFailure(t, err, context.DeadlineExceeded)
			_, err = gitCommand(canceledContext(t), dir, "version")
			requireTransportFailure(t, err, context.Canceled)
			t.Setenv("PATH", t.TempDir())
			_, err = gitCommand(t.Context(), dir, "version")
			requireTransportFailure(t, err, exec.ErrNotFound)
		})
	}
}

func TestIntegrationGitCallsKeepTheTransportCause(t *testing.T) {
	useLanguage(t, "en")
	dir := t.TempDir()
	ctx := expiredContext(t)
	_, err := gitAncestor(ctx, dir, strings.Repeat("a", 40), strings.Repeat("b", 40))
	requireTransportFailure(t, err, context.DeadlineExceeded)
	_, err = gitStatus(ctx, dir, "version")
	requireTransportFailure(t, err, context.DeadlineExceeded)
	_, err = commitPatch(ctx, dir, strings.Repeat("a", 40))
	requireTransportFailure(t, err, context.DeadlineExceeded)
}

// IntegrationClientTrace records one observed IntegrationClient kernel step.
type IntegrationClientTrace struct {
	Before   integrationclient.State
	Event    integrationclient.Event
	Expected integrationclient.State
	Actual   integrationclient.State
	Accepted bool
}

// IntegrationActionTrace records one observed IntegrationAction kernel step.
type IntegrationActionTrace struct {
	Action   string
	Before   integrationaction.State
	Event    integrationaction.Event
	Expected integrationaction.State
	Actual   integrationaction.State
	Accepted bool
}

// IntegrationGuardTrace records one observed IntegrationClientGuards step.
type IntegrationGuardTrace struct {
	Event    integrationclientguards.Event
	Next     integrationclientguards.State
	Accepted bool
}

// ObserveIntegrationKernels attaches test observers to s so black-box tests can
// assert projection(after) == Step(projection(before), event) on every real
// Integrate run and inspect which guard and action steps fired.
func ObserveIntegrationKernels(
	s *Session,
	onClient func(IntegrationClientTrace),
	onAction func(IntegrationActionTrace),
	onGuard func(IntegrationGuardTrace),
) {
	if onClient != nil {
		s.integrationClientObserver = func(before integrationclient.State, ev integrationclient.Event, expected integrationclient.State, actual integrationclient.State, ok bool) {
			onClient(IntegrationClientTrace{Before: before, Event: ev, Expected: expected, Actual: actual, Accepted: ok})
		}
	} else {
		s.integrationClientObserver = nil
	}
	if onAction != nil {
		s.integrationActionObserver = func(action string, before integrationaction.State, ev integrationaction.Event, expected integrationaction.State, actual integrationaction.State, ok bool) {
			onAction(IntegrationActionTrace{
				Action:   action,
				Before:   before,
				Event:    ev,
				Expected: expected,
				Actual:   actual,
				Accepted: ok,
			})
		}
	} else {
		s.integrationActionObserver = nil
	}
	if onGuard != nil {
		s.integrationGuardObserver = func(ev integrationclientguards.Event, next integrationclientguards.State, ok bool) {
			onGuard(IntegrationGuardTrace{Event: ev, Next: next, Accepted: ok})
		}
	} else {
		s.integrationGuardObserver = nil
	}
}

// InjectAutoMergeRefCrash installs a test-only hook invoked immediately after
// recordAutoMerge runs git update-ref and before state.Attempts is persisted.
// Returning a non-nil error simulates SIGKILL (skipping defer dropAutoMerge).
func InjectAutoMergeRefCrash(s *Session, fn func(executionID string) error) {
	s.afterAutoMergeRefHook = fn
}

// isolateGitConfig keeps a test away from the developer's own user-level and
// system-level Git configuration, such as commit signing, global hooks and
// the default ignore file. The empty ignore file replaces the default one,
// which Git looks up below XDG_CONFIG_HOME or HOME. Package remote_test
// reaches it through IsolateGitConfig.
func isolateGitConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	ignore, config := filepath.Join(dir, "ignore"), filepath.Join(dir, "gitconfig")
	testassert.NoErr(t, os.WriteFile(ignore, nil, 0o600))
	testassert.NoErr(t, os.WriteFile(config, []byte("[core]\n\texcludesFile = "+filepath.ToSlash(ignore)+"\n"), 0o600))
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func probeGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid")
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "git %v: %s: %v", args, out, err)
	return strings.TrimSpace(string(out))
}

func TestRemoteServesAsksTheRemoteThroughTheClonesOwnOrigin(t *testing.T) {
	isolateGitConfig(t)
	root := t.TempDir()
	probeGit(t, root, "init", "-q", "--bare", "common.git")
	probeGit(t, root, "clone", "-q", "common.git", "work")
	work := filepath.Join(root, "work")
	// A relative origin resolves against the clone, never against a scratch directory.
	probeGit(t, work, "remote", "set-url", "origin", "../common.git")
	probeGit(t, work, "commit", "-q", "--allow-empty", "-m", "published")
	published := probeGit(t, work, "rev-parse", "HEAD")
	probeGit(t, work, "commit", "-q", "--allow-empty", "-m", "published tip")
	probeGit(t, work, "push", "-q", "origin", "HEAD:refs/heads/main")
	probeGit(t, work, "commit", "-q", "--allow-empty", "-m", "local only")
	local := probeGit(t, work, "rev-parse", "HEAD")
	testassert.NoErr(t, remoteServes(t.Context(), work, "../common.git", published), "a commit below the remote tip")
	testassert.Err(t, remoteServes(t.Context(), work, "../common.git", local), "a commit only the clone holds counted as published")
}

func TestRemoteServesFallsBackWhenNegotiationIsUnavailable(t *testing.T) {
	isolateGitConfig(t)
	// Negotiation needs protocol version 2; version 0 must still prove the remote.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.version")
	t.Setenv("GIT_CONFIG_VALUE_0", "0")
	root := t.TempDir()
	probeGit(t, root, "init", "-q", "--bare", "common.git")
	probeGit(t, root, "clone", "-q", "common.git", "work")
	work := filepath.Join(root, "work")
	probeGit(t, work, "remote", "set-url", "origin", "../common.git")
	probeGit(t, work, "commit", "-q", "--allow-empty", "-m", "published")
	published := probeGit(t, work, "rev-parse", "HEAD")
	probeGit(t, work, "push", "-q", "origin", "HEAD:refs/heads/main")
	probeGit(t, work, "commit", "-q", "--allow-empty", "-m", "local only")
	local := probeGit(t, work, "rev-parse", "HEAD")
	testassert.NoErr(t, remoteServes(t.Context(), work, "../common.git", published), "a published commit under protocol 0")
	testassert.Err(t, remoteServes(t.Context(), work, "../common.git", local), "a commit only the clone holds counted as published under protocol 0")
}

// Embed only the list operation. Unexpected per-member service calls fail.
type rosterVersionPages struct {
	ProjectService
	t     *testing.T
	calls int
	last  api.TaskList
}

func (p *rosterVersionPages) ListWithOptions(_ context.Context, q api.TaskListOptions) (api.TaskList, error) {
	p.t.Helper()
	p.calls++
	testassert.False(p.t, q.Group != "group" || q.Limit != api.RosterPartLimit, "unbounded or unscoped read: %+v", q)
	switch {
	case p.calls == 1 && q.Cursor == "":
		return api.TaskList{Tasks: []api.TaskSummary{{TaskID: "a", TaskGroup: "group", Revision: 3}}, NextCursor: "second"}, nil
	case p.calls == 2 && q.Cursor == "second":
		return p.last, nil
	default:
		p.t.Fatalf("unexpected cursor %q after %d calls", q.Cursor, p.calls)
		return api.TaskList{}, nil
	}
}

func TestRosterRefreshChecksAllVersionPages(t *testing.T) {
	req := api.IntegrationRequest{GroupID: "group", Purpose: "deliver", Members: []api.IntegrationMember{{TaskID: "a", Revision: 3}, {TaskID: "b", Revision: 4, Generation: 2}}}
	valid := api.TaskSummary{TaskID: "b", TaskGroup: req.GroupID, Revision: 4, Claim: &api.ClaimView{Generation: 2}}
	for _, test := range []struct {
		name            string
		change          func(*api.TaskSummary)
		absent, current bool
	}{
		{name: "complete", current: true},
		{name: "missing final member", absent: true},
		{name: "changed generation", change: func(m *api.TaskSummary) { m.Claim = nil }},
		{name: "changed revision", change: func(m *api.TaskSummary) { m.Revision++ }},
		{name: "replaced member", change: func(m *api.TaskSummary) { m.TaskID = "c" }},
		{name: "duplicate member", change: func(m *api.TaskSummary) { m.TaskID = "a" }},
		{name: "another group", change: func(m *api.TaskSummary) { m.TaskGroup = "other" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := &rosterVersionPages{t: t}
			last := valid
			if test.change != nil {
				test.change(&last)
			}
			if !test.absent {
				p.last.Tasks = []api.TaskSummary{last}
			}
			s := Session{Project: p}
			current, err := s.rosterVersionsCurrent(t.Context(), req, true)
			testassert.False(t, err != nil || current != test.current || p.calls != 2, "compared %d pages: current %v, err %v", p.calls, current, err)
		})
	}
}

func TestIntegrationFailureMessagesFollowRepositoryBinding(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "origin", true: "local"}[local], func(t *testing.T) {
			isolateGitConfig(t)
			t.Setenv(config.EnvLang, "en")
			t.Setenv(config.EnvLangCLI, "")
			config.ApplyLanguageArgument([]string{"--lang", "en"})
			t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
			for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL"} {
				t.Setenv(name, "")
			}
			binding := "https://example.invalid/project.git"
			if local {
				binding = api.LocalRemote("host", strings.Repeat("a", 64))
			}
			s := &Session{Home: t.TempDir(), Info: api.Project{Remote: binding}}
			repo := t.TempDir()
			localTestGit(t, repo, "init", "-q")
			unrelated := t.TempDir()
			t.Chdir(unrelated)
			for _, tc := range []struct {
				name, originID, localID string
				run                     func() error
			}{
				{"recovery", "remote.integration_recovery_required", "remote.local_integration_recovery_required", func() error { return s.VerifyIntegration(t.Context(), repo, api.Integration{}) }},
				{"identity", "remote.integration_auto_merge_identity", "remote.local_integration_auto_merge_identity", func() error { return s.gitIdentity(t.Context(), repo) }},
				{"checkout", "remote.wrap_up_checkout_required", "remote.local_wrap_up_checkout_required", func() error { _, err := s.completionCheckout(t.Context(), unrelated); return err }},
			} {
				t.Run(tc.name, func(t *testing.T) {
					id := tc.originID
					var args []any
					if tc.name == "checkout" {
						args = []any{unrelated, binding}
					}
					if local {
						id = tc.localID
						if tc.name == "checkout" {
							args = []any{unrelated}
						}
					}
					err := tc.run()
					testassert.Err(t, err, "expected binding-specific failure")
					message := err.Error()
					if tc.name == "checkout" {
						failure, ok := err.(*api.Error)
						testassert.False(t, !ok || failure.Code != api.CodeEvidenceIncomplete, "checkout=%v", err)
						message = failure.Message
					}
					testassert.Eq(t, message, config.Text(id, args...), "message=%s want %s", message, config.Text(id, args...))
				})
			}
		})
	}
}

func TestLocalCleanupWarningsShowPhysicalEvidenceRefs(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "")
	config.ApplyLanguageArgument([]string{"--lang", "en"})
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
	logical := "refs/heads/kander/project/task/g1/commit"
	for _, report := range []EvidenceCleanupReport{
		{Err: errors.New("failed"), Scope: []string{logical + "*"}},
		{Kept: []KeptEvidenceRef{{Ref: logical, Reason: "failed"}}},
		{Kept: []KeptEvidenceRef{{Ref: logical, Reason: "failed", Unconfirmed: true}}},
	} {
		report.Local = true
		warning := report.Warning()
		testassert.False(t, strings.Contains(warning, "remote") || strings.Contains(warning, "refs/heads/kander/") || !strings.Contains(warning, "refs/kander/evidence/"), "warning=%s", warning)
	}
}

func TestGCSelectsLocalBindingMessages(t *testing.T) {
	for _, local := range []bool{false, true} {
		binding := "https://example.invalid/repo"
		if local {
			binding = api.LocalRemote("host", strings.Repeat("a", 64))
		}
		r := gcRun{s: &Session{Info: api.Project{Remote: binding}}}
		for _, id := range []string{"gc.client_origin_unverified", "gc.client_fetch_deferred", "gc.client_unintegrated"} {
			want := id
			if local {
				want = strings.Replace(id, "gc.client_", "gc.client_local_", 1)
			}
			testassert.Eq(t, r.bindingText(id, "commit", "target"), config.Text(want, "commit", "target"), "%s", id)
		}
	}
}

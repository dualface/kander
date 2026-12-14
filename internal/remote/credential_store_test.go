package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientgcremoval"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestCredentialWritersPreserveLauncherAndWorkerFacts(t *testing.T) {
	session := &Session{Home: t.TempDir(), Info: api.Project{ID: "project"}}
	initial := Credential{ProjectID: "project", TaskID: "20261112-credential-task", ExecutionID: "exec-one", Generation: 1, Token: "secret", RenewedAt: time.Now()}
	testassert.NoErr(t, session.SaveCredential(initial))
	launcher, worker := initial, initial
	launcher.AgentPID = 4242
	launcher.Worktree, launcher.Branch, launcher.BaseCommit = "/private/worktree", "execution-branch", "base-sha"
	worker.RenewedAt = initial.RenewedAt.Add(time.Minute)
	worker.Delivered = []string{"request-one"}
	var writers sync.WaitGroup
	failures := make(chan error, 2)
	for _, value := range []Credential{launcher, worker} {
		writers.Go(func() { failures <- WriteCredential(session.Home, value) })
	}
	writers.Wait()
	close(failures)
	for err := range failures {
		testassert.NoErr(t, err)
	}
	current, found, err := session.Credential(initial.TaskID)
	testassert.False(t, err != nil || !found || current.AgentPID != 4242 || current.Worktree != launcher.Worktree || current.Branch != launcher.Branch || current.BaseCommit != launcher.BaseCommit || !current.RenewedAt.Equal(worker.RenewedAt) || len(current.Delivered) != 1, "independent execution facts were lost: %+v %v", current, err)
	current.Lost, current.LostReason = true, "lease expired"
	testassert.NoErr(t, WriteCredential(session.Home, current))
	// A delayed launch callback was prepared before the worker recorded loss.
	launcher.Delivered = []string{"request-two"}
	testassert.NoErr(t, WriteCredential(session.Home, launcher))
	current, _, err = session.Credential(initial.TaskID)
	testassert.False(t, err != nil || !current.Lost || current.LostReason != "lease expired" || len(current.Delivered) != 2, "late metadata erased irreversible worker facts: %+v %v", current, err)
}

func TestCredentialReleaseFencesLateWritesAndKeepsSuccessorPointer(t *testing.T) {
	session := &Session{Home: t.TempDir(), Info: api.Project{ID: "project"}}
	old := Credential{ProjectID: "project", TaskID: "20261112-credential-task", ExecutionID: "exec-old", Generation: 1, Token: "old-secret"}
	next := old
	next.ExecutionID, next.Generation, next.Token = "exec-next", 2, "next-secret"
	testassert.NoErr(t, session.SaveCredential(old))
	var writers sync.WaitGroup
	failures := make(chan error, 2)
	writers.Go(func() { failures <- RemoveCredential(session.Home, old) })
	writers.Go(func() { failures <- session.SaveCredential(next) })
	writers.Wait()
	close(failures)
	for err := range failures {
		testassert.NoErr(t, err)
	}
	testassert.ErrIs(t, WriteCredential(session.Home, old), ErrCredentialReleased, "late writer recreated a released secret")
	current, found, err := session.Credential(next.TaskID)
	testassert.False(t, err != nil || !found || current.ExecutionID != next.ExecutionID, "old release erased the successor pointer: %+v %v", current, err)
	all, err := Credentials(session.Home)
	testassert.False(t, err != nil || len(all) != 1 || all[0].ExecutionID != next.ExecutionID, "released execution was rediscovered by the worker: %+v %v", all, err)
}

func TestCredentialHeadNeverRegressesAfterSuccessorRelease(t *testing.T) {
	session := &Session{Home: t.TempDir(), Info: api.Project{ID: "project"}}
	old := Credential{ProjectID: "project", TaskID: "20261112-generation-task", ExecutionID: "old-execution", Generation: 1, Token: "old"}
	testassert.NoErr(t, session.SaveCredential(old))
	next := old
	next.Generation, next.ExecutionID, next.Token = 2, "next-execution", "next"
	testassert.NoErr(t, session.SaveCredential(next))
	testassert.Err(t, session.SaveCredential(old), "late initial save replaced the successor")
	testassert.NoErr(t, RemoveCredential(session.Home, next))
	testassert.Err(t, session.SaveCredential(old), "successor release let an old execution reclaim latest")
	_, found, err := session.Credential(old.TaskID)
	testassert.False(t, err != nil || found, "released generation became active: %v %v", found, err)
}

func TestCredentialRemovalRetainsLatestRoutingWithoutAnySecret(t *testing.T) {
	cl, _ := client.New("http://127.0.0.1:1", "local-client")
	session := &Session{Home: t.TempDir(), Info: api.Project{ID: "project"}, Client: cl, ServerURL: "http://127.0.0.1:1"}
	old := Credential{ServerURL: session.ServerURL, ClientID: cl.ClientID(), ProjectID: "project", TaskID: "20261112-retained-task", ExecutionID: "executor", Generation: 1, Token: "never-retain-this-secret"}
	testassert.NoErr(t, session.SaveCredential(old))
	latest := old
	latest.Session, latest.Window, latest.Worktree = "claude retained", "tmux:$1:@1:%1", "/private/worktree"
	testassert.NoErr(t, WriteCredential(session.Home, latest))
	testassert.NoErr(t, RemoveCredential(session.Home, old))
	testassert.NoErr(t, RemoveCredential(session.Home, old))
	task := api.Task{TaskID: old.TaskID, Claim: &api.ClaimView{ClientID: old.ClientID, ExecutionID: old.ExecutionID, Generation: old.Generation, Status: api.ClaimReleased}}
	retained, err := session.Retained(task)
	testassert.False(t, err != nil || retained.Session != latest.Session || retained.Window != latest.Window || retained.Worktree != latest.Worktree, "retained facts: %+v %v", retained, err)
	data, err := os.ReadFile(filepath.Join(session.Home, "retained-executions", projectNamespace(old.ServerURL, old.ProjectID), old.TaskID, old.ExecutionID+".json"))
	testassert.False(t, err != nil || strings.Contains(string(data), old.Token) || strings.Contains(string(data), "token"), "retained a secret: %v", err)
	t.Setenv(EnvExecutionID, "predecessor")
	testassert.Err(t, testassert.ErrOf(session.Retained(task)), "predecessor borrowed successor routing")
}

func TestCredentialSessionDiscoveryIsMonotonic(t *testing.T) {
	session := &Session{Home: t.TempDir(), Info: api.Project{ID: "project"}}
	initial := Credential{ProjectID: "project", TaskID: "20261112-session-task", ExecutionID: "executor", Generation: 1, Token: "secret", Session: "devin"}
	testassert.NoErr(t, session.SaveCredential(initial))
	discovered := initial
	discovered.Session = "devin discovered-reference"
	testassert.NoErr(t, WriteCredential(session.Home, discovered))
	testassert.NoErr(t, WriteCredential(session.Home, initial))
	actual, _, err := session.Credential(initial.TaskID)
	testassert.False(t, err != nil || actual.Session != discovered.Session, "discovery regressed: %+v %v", actual, err)
	discovered.Session = "devin another-reference"
	testassert.Err(t, WriteCredential(session.Home, discovered), "replaced an immutable discovered session")
}

func TestRemoveCredentialRetainedSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name               string
		existing, preserve bool
	}{
		{"preserve existing", true, true},
		{"create missing while preserving", false, true},
		{"replace existing by default", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := &Session{Home: t.TempDir(), Info: api.Project{ID: "project"}}
			c := Credential{
				ProjectID: "project", TaskID: "20261212-snapshot-task", ExecutionID: "exec-one", Generation: 1, Token: "secret",
				Worktree: "/current", Branch: "current", BaseCommit: "current-base",
			}
			testassert.NoErr(t, session.SaveCredential(c))
			path := filepath.Join(session.Home, "retained-executions", projectNamespace(c.ServerURL, c.ProjectID), c.TaskID, c.ExecutionID+".json")
			var before []byte
			if tc.existing {
				old := c
				old.Worktree, old.Branch, old.BaseCommit = "/prior", "prior", "prior-base"
				testassert.NoErr(t, retainExecution(session.Home, old, true))
				var err error
				before, err = os.ReadFile(path)
				testassert.NoErr(t, err)
			}
			testassert.NoErr(t, RemoveCredential(session.Home, c, CredentialRemovalOptions{PreserveRetained: tc.preserve}))
			dir := credentialDir(session.Home, c.ServerURL, c.ProjectID, c.TaskID)
			testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(dir, c.ExecutionID+".released"))))
			testassert.ErrIs(t, testassert.ErrOf(os.Stat(filepath.Join(dir, c.ExecutionID+".json"))), os.ErrNotExist, "credential removal: stat")
			after := []byte(testkit.ReadFile(t, path))
			if tc.existing && tc.preserve {
				testassert.True(t, bytes.Equal(after, before), "preserved snapshot changed")
				return
			}
			got := testkit.UnmarshalJSON[RetainedExecution](t, after)
			testassert.False(t, got.Worktree != c.Worktree || got.Branch != c.Branch || got.BaseCommit != c.BaseCommit, "unexpected recovery facts: %+v", got)
		})
	}
}

func TestGCKeepsUnfinishedLaunchWithoutCredential(t *testing.T) {
	for _, receipt := range []string{`{"schema":1,"task_id":"` + gcTask + `","execution_id":"x-gc-1","phase":"launching"}`, `{`} {
		f := newGCFixture(t)
		ref := f.terminatedEvidence("trash")
		w := f.worktree(gcTask, 1)
		f.launchReceipt("unfinished.json", receipt)
		for _, dry := range []bool{true, false} {
			got := f.run(dry)
			testassert.False(t, got.Worktrees.Count != 0 || len(got.Worktrees.Kept) != 1 || !exists(t, w.Path) || got.EvidenceRefs.Count != 0 || !f.remoteHas(ref), "dry=%t: unfinished launch lost its worktree or evidence: %+v", dry, got)
		}
	}
}

func TestGCFailedRegistrationScanKeepsTerminatedEvidence(t *testing.T) {
	f := newGCFixture(t)
	ref := f.terminatedEvidence("archived")
	opts := f.options(false)
	opts.ScanCheckout = filepath.Join(t.TempDir(), "missing")
	got := f.s.CollectGarbage(t.Context(), opts)
	testassert.False(t, got.EvidenceRefs.Count != 0 || !f.remoteHas(ref), "an incomplete local scan authorized evidence deletion: %+v", got)
}

// Inject refusals at specific steps of the real removal path. A rejected
// observation after an external write must leave the recovery records intact.
func rejectGCStep(t *testing.T, reject func(clientgcremoval.Event) bool) {
	t.Helper()
	previous := clientGCRemovalStepFunc
	rejected := false
	clientGCRemovalStepFunc = func(s clientgcremoval.State, e clientgcremoval.Event, p clientgcremoval.Params) (clientgcremoval.State, bool) {
		if reject(e) {
			rejected = true
			return s, false
		}
		return previous(s, e, p)
	}
	t.Cleanup(func() {
		clientGCRemovalStepFunc = previous
		testassert.CheckTrue(t, rejected, "the rejected kernel transition was never reached")
	})
}

func TestGCRefusedDirectoryStepBlocksPlanAndRemoval(t *testing.T) {
	f := newGCFixture(t)
	ref := f.terminatedEvidence("trash")
	w := f.worktree(gcTask, 1)
	rejectGCStep(t, func(event clientgcremoval.Event) bool { _, ok := event.(clientgcremoval.RemoveWorktreeDir); return ok })
	for _, dry := range []bool{true, false} {
		got := f.run(dry)
		testassert.False(t, got.Worktrees.Count != 0 || got.Branches.Count != 0 || got.EvidenceRefs.Count != 0 || keptReason(got.Worktrees, gcTask+"/g1") != config.Text("gc.client_step_refused") || !f.remoteHas(ref) || !f.registered(w.Path) || !exists(t, w.Path) || exists(t, filepath.Join(f.root, "gc-removals", gcTask, "g1.json")), "dry=%t: removal passed a refused directory step: %+v", dry, got)
	}
}

func TestGCRefusedStaleDropCannotRestartAsFreshRemoval(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	record := writeRemovalRecordFixture(t, f, gcTask, w, f.base)
	rejectGCStep(t, func(event clientgcremoval.Event) bool { _, ok := event.(clientgcremoval.DropStaleRecord); return ok })
	got := f.run(false)
	testassert.False(t, !got.Incomplete() || got.Worktrees.Count != 0 || !exists(t, record) || !exists(t, w.Path) || !f.branchExists(w.Branch), "a rejected restart was bypassed: %+v", got)
}

func TestGCRefusedRecoveryObservationKeepsBothRecords(t *testing.T) {
	for _, stage := range []string{"branch moved", "prune result"} {
		t.Run(stage, func(t *testing.T) {
			f := newGCFixture(t)
			f.card(gcTask, "done")
			w := f.worktree(gcTask, 1)
			record := writeRemovalRecordFixture(t, f, gcTask, w, f.base)
			intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
			if stage == "branch moved" {
				f.commit(w, "moved\n")
				gcGit(t, f.repo, "worktree", "remove", w.Path)
				rejectGCStep(t, func(event clientgcremoval.Event) bool { _, ok := event.(clientgcremoval.BranchMoved); return ok })
			} else {
				testassert.NoErr(t, os.RemoveAll(w.Path))
				calls := 0
				rejectGCStep(t, func(event clientgcremoval.Event) bool {
					if _, ok := event.(clientgcremoval.PruneRegistration); !ok {
						return false
					}
					calls++
					return calls == 2
				})
			}
			got := f.run(false)
			testassert.False(t, !got.Incomplete() || !f.branchExists(w.Branch) || !exists(t, record) || !exists(t, intent), "rejected observation discarded recovery facts: %+v", got)
		})
	}
}

func TestGCRefusedDryRunTailDoesNotCountRemoval(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	rejectGCStep(t, func(event clientgcremoval.Event) bool {
		_, ok := event.(clientgcremoval.RemoveIntent)
		return ok
	})
	got := f.run(true)
	testassert.False(t, !got.Incomplete() || got.Worktrees.Count != 0 || got.Branches.Count != 0 || !exists(t, w.Path) || !f.branchExists(w.Branch), "dry run counted a refused plan: %+v", got)
}

func TestGCRefusedObservationAfterGitFailure(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		t.Run(map[bool]string{false: "directory", true: "pinned"}[pinned], func(t *testing.T) {
			f := newGCFixture(t)
			f.card(gcTask, "done")
			w := f.worktree(gcTask, 1)
			if pinned {
				gcGit(t, f.repo, "worktree", "lock", w.Path)
			}
			wrapGit(t, gcRemoveLeavesRegistration)
			rejectGCStep(t, func(event clientgcremoval.Event) bool {
				if pinned {
					_, ok := event.(clientgcremoval.ObservePinned)
					return ok
				}
				step, ok := event.(clientgcremoval.RemoveWorktreeDir)
				return ok && !step.UnregisteredNow
			})
			got := f.run(false)
			record := filepath.Join(f.root, "gc-removals", gcTask, "g1.json")
			intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
			testassert.False(t, keptReason(got.Worktrees, gcTask+"/g1") != config.Text("gc.client_step_refused") || !f.branchExists(w.Branch) || !exists(t, record) || !exists(t, intent), "a rejected observation lost the recovery facts: %+v", got)
		})
	}
}

// gcCommand runs `kander gc` against the fixture. answer is the terminal's
// reply; empty means no terminal. server, when set, is the local server gc.
type gcCommand struct {
	f       *gcFixture
	answer  string
	server  serverGC
	skipped string
	opened  bool
	calls   []api.ServerGCRequest
	prompt  bytes.Buffer
	// promptIn and promptOut, when set, replace the answer and the prompt
	// buffer; promptIn alone makes a terminal.
	promptIn  io.Reader
	promptOut io.Writer
}

func (c *gcCommand) run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	open, terminal, in, out, resolve := gcOpen, gcTerminal, gcPromptIn, gcPromptOut, resolveServerGC
	t.Cleanup(func() {
		gcOpen, gcTerminal, gcPromptIn, gcPromptOut, resolveServerGC = open, terminal, in, out, resolve
	})
	gcOpen = func(context.Context) (*Session, *config.Config, error) {
		c.opened = true
		cfg := &config.Config{}
		cfg.Git.BranchMode = config.GitBranchModeMainOnly
		return c.f.s, cfg, nil
	}
	gcTerminal = func() bool { return c.answer != "" || c.promptIn != nil }
	gcPromptIn, gcPromptOut = strings.NewReader(c.answer), &c.prompt
	if c.promptIn != nil {
		gcPromptIn = c.promptIn
	}
	if c.promptOut != nil {
		gcPromptOut = c.promptOut
	}
	resolveServerGC = func(context.Context, string) (serverGC, string, error) {
		if c.server == nil {
			return nil, c.skipped, nil
		}
		return func(ctx context.Context, req api.ServerGCRequest) (api.ServerGCReport, error) {
			c.calls = append(c.calls, req)
			return c.server(ctx, req)
		}, "", nil
	}
	chdir(t, c.f.repo)
	probe := c.f.options(true).Probe
	return commandtest.Capture(func() int { return commandtest.Run(NewGCCommand(probe), args...) })
}

func chdir(t *testing.T, dir string) {
	t.Helper()
	previous, err := os.Getwd()
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.Chdir(dir))
	t.Cleanup(func() { _ = os.Chdir(previous) })
}

// removable prepares one worktree the gc removes.
func removable(t *testing.T) (*gcFixture, ExecutionWorktree) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	return f, f.worktree(gcTask, 1)
}

func TestGCCommandRefusesWithoutConfirmation(t *testing.T) {
	f, w := removable(t)
	for _, args := range [][]string{{"--json"}, {}, {"--older-than", "30m", "--yes"}, {"--older-than", "soon", "--yes"}, {"extra"}} {
		c := &gcCommand{f: f}
		code, out, errOut := c.run(t, args...)
		testassert.False(t, code != 2 || c.opened || !f.registered(w.Path), "%v: exit %d, opened %v: %s %s", args, code, c.opened, out, errOut)
		testassert.False(t, len(args) == 1 && args[0] == "--json" && !strings.Contains(errOut, "interactive_required"), "--json without --yes or --dry-run must say interactive_required: %s", errOut)
	}
}

func TestGCCommandAsksBeforeRemoving(t *testing.T) {
	for _, answer := range []string{"n\n", "\n"} {
		f, w := removable(t)
		c := &gcCommand{f: f, answer: answer}
		code, out, _ := c.run(t)
		testassert.False(t, code != 1 || !f.registered(w.Path), "answer %q: exit %d: %s", answer, code, out)
		if !strings.Contains(out, config.Text("gc.plan_header")) || !strings.Contains(c.prompt.String(), config.Text("gc.question")) {
			t.Fatalf("the plan goes to stdout and the question to stderr: %q %q", out, c.prompt.String())
		}
	}
	f, w := removable(t)
	c := &gcCommand{f: f, answer: "y\n"}
	if code, out, errOut := c.run(t); code != 0 || f.registered(w.Path) {
		t.Fatalf("yes must remove: %d %s %s", code, out, errOut)
	}
}

func TestGCCommandMergesTheLocalServerGC(t *testing.T) {
	f, w := removable(t)
	c := &gcCommand{f: f}
	c.server = func(_ context.Context, req api.ServerGCRequest) (api.ServerGCReport, error) {
		testassert.CheckFalse(t, !req.DryRun && f.registered(w.Path), "the client part must run before the server gc")
		return api.ServerGCReport{DryRun: req.DryRun, Projects: []api.ServerGCProject{{Name: "demo", Receipts: api.ServerGCReceipts{Files: 3, Bytes: 300}}}}, nil
	}
	code, out, errOut := c.run(t, "--json", "--yes")
	var report GCReport
	err := json.Unmarshal([]byte(out), &report)
	testassert.False(t, err != nil || code != 0, "exit %d: %s %s", code, out, errOut)
	testassert.False(t, report.Server.Report == nil || report.Server.Report.Projects[0].Receipts.Files != 3 || report.Projects[0].Worktrees.Count != 1, "the server result must be part of the output: %s", out)
	testassert.False(t, len(c.calls) != 2 || !c.calls[0].DryRun || c.calls[1].DryRun || c.calls[0].Project != "demo" || c.calls[0].OlderThan != "168h0m0s", "the server is asked for its plan, then runs: %+v", c.calls)
}

func TestGCCommandRunsTheClientPartWhenTheServerRefuses(t *testing.T) {
	f, w := removable(t)
	c := &gcCommand{f: f}
	c.server = func(context.Context, api.ServerGCRequest) (api.ServerGCReport, error) {
		return api.ServerGCReport{}, &api.Error{Status: http.StatusForbidden, Code: api.CodeInvalidRequest}
	}
	code, out, _ := c.run(t, "--json", "--yes")
	var report GCReport
	err := json.Unmarshal([]byte(out), &report)
	testassert.False(t, err != nil || code != 1, "a refused server part exits 1: %d %s", code, out)
	testassert.False(t, report.Server.Refused != config.Text("gc.refused") || f.registered(w.Path) || len(c.calls) != 1, "the client part still runs and the server is not asked again: %s %d", out, len(c.calls))
}

func TestGCCommandSkipsTheServer(t *testing.T) {
	f, _ := removable(t)
	c := &gcCommand{f: f, server: func(context.Context, api.ServerGCRequest) (api.ServerGCReport, error) {
		return api.ServerGCReport{}, nil
	}}
	code, out, _ := c.run(t, "--dry-run", "--client-only")
	testassert.False(t, code != 0 || len(c.calls) != 0 || !strings.Contains(out, config.Text("gc.client_server_skipped", config.Text("gc.client_server_client_only"))), "--client-only never calls the server: %d %d %s", code, len(c.calls), out)
	c = &gcCommand{f: f, skipped: "remote"}
	if code, out, _ := c.run(t, "--dry-run"); code != 0 || !strings.Contains(out, config.Text("gc.client_server_skipped", "remote")) {
		t.Fatalf("a skipped server part is reported: %d %s", code, out)
	}
}

func TestResolveServerGCSkipsRemoteServersAndUnreadableKeys(t *testing.T) {
	call, skipped, err := resolveServerGC(t.Context(), "http://kander.example.invalid:7878")
	testassert.False(t, call != nil || err != nil || skipped != config.Text("gc.client_server_remote", "http://kander.example.invalid:7878") || !strings.Contains(skipped, "kander server gc"), "a remote server is skipped: %q %v", skipped, err)
	data := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.ServerInfo{DataDir: data})
	}))
	t.Cleanup(server.Close)
	call, skipped, err = resolveServerGC(t.Context(), server.URL)
	testassert.False(t, call != nil || err != nil || !strings.HasPrefix(skipped, strings.SplitN(config.Text("gc.client_server_no_key", data, "x"), "(", 2)[0]) || !strings.Contains(skipped, "kander server gc"), "an unreadable key skips the server part: %q %v", skipped, err)
}

// --all-projects matches each client project directory by the project ID its
// own records name, confirmed by a read of that project, also without a
// server gc: a directory of another server or of a project the server does
// not have is unmatched, one that names no project is unverified (exit 1),
// and neither changes.
func TestGCCommandAllProjectsMatchesDirectoriesByTheirRecords(t *testing.T) {
	f := newGCFixture(t)
	other := api.Project{ID: api.ProjectID("other"), Name: "other", Remote: f.bare}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/projects/" + other.ID:
			_ = json.NewEncoder(w).Encode(other)
		case "/api/v1/projects/" + other.ID + "/tasks":
			_ = json.NewEncoder(w).Encode(api.TaskList{})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: r.URL.Path})
		}
	}))
	t.Cleanup(server.Close)
	cl, err := client.New(server.URL, "c-gc-host")
	testassert.NoErr(t, err)
	cl.Retries = 0
	testassert.
		// Bind the fixture to this server before anything is created below its
		// namespace.
		NoErr(t, os.RemoveAll(f.root))
	f.s.ServerURL, f.s.Client = server.URL, cl
	f.root, err = f.s.LocalDataRoot()
	testassert.NoErr(t, err)
	f.card(gcTask, "done")
	f.worktree(gcTask, 1)
	retained := func(serverURL, project string) string {
		namespace := projectNamespace(serverURL, project)
		data, _ := json.Marshal(RetainedExecution{ServerURL: serverURL, ProjectID: project, TaskID: gcTask, ExecutionID: "x-1", Generation: 1})
		f.write(filepath.Join(f.s.Home, "retained-executions", namespace, gcTask), "x-1.json", string(data))
		dir := filepath.Join(f.s.Home, "projects", namespace)
		f.write(dir, "launch-actions/a.json", `{"schema":1,"phase":"complete","task_id":"`+gcTask+`"}`)
		return dir
	}
	retained(server.URL, other.ID)
	foreign := retained("http://kander.example.invalid:7878", "p-elsewhere")
	gone := retained(server.URL, "p-gone")
	stray := filepath.Join(f.s.Home, "projects", strings.Repeat("ab", 32))
	f.write(stray, "launch-actions/a.json", `{"schema":1,"phase":"complete","task_id":"`+gcTask+`"}`)
	before := map[string]map[string]string{}
	for _, dir := range []string{foreign, gone, stray} {
		before[dir] = snapshot(t, dir)
	}
	c := &gcCommand{f: f}
	code, out, errOut := c.run(t, "--json", "--yes", "--all-projects", "--client-only")
	var report GCReport
	testassert.False(t, json.Unmarshal([]byte(out), &report) != nil || code != 1, "an unverified directory exits 1: %d %s %s", code, out, errOut)
	unmatched := []string{filepath.Base(foreign), filepath.Base(gone)}
	slices.Sort(unmatched)
	testassert.False(t, len(report.Projects) != 2 || report.Projects[1].Name != "other" || !slices.Equal(report.Unmatched, unmatched), "the matched project is covered and the others are unmatched: %s", out)
	testassert.False(t, len(report.Unverified) != 1 || report.Unverified[0].ID != filepath.Base(stray) || report.Unverified[0].Reason == "", "a directory that names no project is unverified, with the reason: %s", out)
	for dir, files := range before {
		testassert.True(t, sameSnapshot(files, snapshot(t, dir)), "%s must not change", dir)
	}
}

// With a server gc the server covers every project.
func TestGCCommandAllProjectsAsksTheServerForEveryProject(t *testing.T) {
	f, _ := removable(t)
	c := &gcCommand{f: f, server: func(_ context.Context, req api.ServerGCRequest) (api.ServerGCReport, error) {
		return api.ServerGCReport{DryRun: req.DryRun}, nil
	}}
	code, out, errOut := c.run(t, "--json", "--dry-run", "--all-projects")
	testassert.False(t, code != 0 || len(c.calls) != 1 || c.calls[0].Project != "", "exit %d, calls %+v: %s %s", code, c.calls, out, errOut)
}

func TestGCCommandExitsOneAfterHandlingTheRest(t *testing.T) {
	f, w := removable(t)
	dirty := "20261101-gc-dirty-task"
	f.card(dirty, "done")
	kept := f.worktree(dirty, 1)
	f.write(kept.Path, "notes.txt", "draft\n")
	c := &gcCommand{f: f, skipped: "remote"}
	code, out, _ := c.run(t, "--yes")
	testassert.False(t, code != 1 || f.registered(w.Path) || !f.registered(kept.Path) || !strings.Contains(out, config.Text("gc.client_kept_worktree", dirty+"/g1", config.Text("gc.client_dirty"))), "a kept candidate exits 1 after the others were removed: %d %s", code, out)
}

// With --yes the text output shows the plan before the result.
func TestGCCommandPrintsThePlanBeforeAYesRun(t *testing.T) {
	f, w := removable(t)
	c := &gcCommand{f: f, skipped: "remote"}
	code, out, errOut := c.run(t, "--yes")
	plan, result := strings.Index(out, config.Text("gc.plan_header")), strings.Index(out, config.Text("gc.result_header"))
	testassert.False(t, code != 0 || plan < 0 || result < plan || f.registered(w.Path), "exit %d\n%s\n%s", code, out, errOut)
}

// The tail an interrupted server.log trim saved is a plan item of its own:
// the command asks for it and runs the server gc, also when nothing else is
// due.
func TestGCCommandOffersTheRecoveryOfASavedServerLogTail(t *testing.T) {
	f := newGCFixture(t)
	c := &gcCommand{f: f, answer: "y\n"}
	c.server = func(_ context.Context, req api.ServerGCRequest) (api.ServerGCReport, error) {
		return api.ServerGCReport{DryRun: req.DryRun, Projects: []api.ServerGCProject{{Name: "demo"}}, Log: &api.ServerGCLog{Path: "server.log", Recovered: 2048}}, nil
	}
	code, out, errOut := c.run(t)
	testassert.False(t, code != 0 || len(c.calls) != 2 || c.calls[1].DryRun || !strings.Contains(c.prompt.String(), config.Text("gc.question")), "a pending recovery must be confirmed and run: exit %d, calls %+v\n%s\n%s", code, c.calls, out, errOut)
	testassert.False(t, !strings.Contains(out, config.Text("gc.log_recover", command.FormatBytes(2048))) || !strings.Contains(out, config.Text("gc.log_recovered", command.FormatBytes(2048))), "the plan and the result name the recovered tail:\n%s", out)
}

// An interrupt while the prompt waits ends the command: nothing is removed.
func TestGCCommandStopsAtAnInterruptDuringThePrompt(t *testing.T) {
	f, w := removable(t)
	in, writer := io.Pipe()
	t.Cleanup(func() { writer.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	previous := gcInterrupt
	t.Cleanup(func() { gcInterrupt = previous })
	gcInterrupt = func() (context.Context, context.CancelFunc) { return ctx, cancel }
	c := &gcCommand{f: f, skipped: "remote", promptIn: in, promptOut: writerFunc(func(p []byte) (int, error) {
		if bytes.Contains(p, []byte(config.Text("gc.question"))) {
			cancel()
		}
		return len(p), nil
	})}
	finished := make(chan int, 1)
	go func() {
		code, _, _ := c.run(t)
		finished <- code
	}()
	select {
	case code := <-finished:
		testassert.Eq(t, code, 1, "an interrupted prompt: exit")
	case <-time.After(10 * time.Second):
		t.Fatal("the command kept waiting for an answer after the interrupt")
	}
	testassert.True(t, f.registered(w.Path), "an interrupted prompt must not remove the worktree")
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// A project that only sent collaboration requests from here is matched by its
// request-call records, and one whose directory holds no record at all by the
// administration's server gc plan.
func TestGCCommandAllProjectsMatchesRequestCallsAndThePlan(t *testing.T) {
	f := newGCFixture(t)
	requester := api.Project{ID: api.ProjectID("requester"), Name: "requester"}
	planned := api.Project{ID: api.ProjectID("planned"), Name: "planned"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/projects" && r.URL.Query().Get("name") == planned.Name:
			_ = json.NewEncoder(w).Encode(planned)
		case r.URL.Path == "/api/v1/projects/"+requester.ID:
			_ = json.NewEncoder(w).Encode(requester)
		case r.URL.Path == "/api/v1/projects/"+planned.ID:
			_ = json.NewEncoder(w).Encode(planned)
		case strings.HasSuffix(r.URL.Path, "/tasks"):
			_ = json.NewEncoder(w).Encode(api.TaskList{})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: r.URL.Path})
		}
	}))
	t.Cleanup(server.Close)
	cl, err := client.New(server.URL, "c-gc-host")
	testassert.NoErr(t, err)
	cl.Retries = 0
	testassert.NoErr(t, os.RemoveAll(f.root))
	f.s.ServerURL, f.s.Client = server.URL, cl
	f.root, err = f.s.LocalDataRoot()
	testassert.NoErr(t, err)
	call, _ := json.Marshal(requestCall{Schema: 1, ServerURL: server.URL, ProjectID: requester.ID, TaskID: gcTask, Phase: "complete"})
	f.write(filepath.Join(f.s.Home, "projects", projectNamespace(server.URL, requester.ID), "request-calls"), "a.json", string(call))
	f.write(filepath.Join(f.s.Home, "projects", projectNamespace(server.URL, planned.ID), "launch-actions"), "a.json", `{"schema":1,"phase":"complete","task_id":"`+gcTask+`"}`)
	c := &gcCommand{f: f, server: func(_ context.Context, req api.ServerGCRequest) (api.ServerGCReport, error) {
		return api.ServerGCReport{DryRun: req.DryRun, Projects: []api.ServerGCProject{{Name: "demo"}, {Name: planned.Name}}}, nil
	}}
	code, out, errOut := c.run(t, "--json", "--dry-run", "--all-projects")
	var report GCReport
	testassert.False(t, json.Unmarshal([]byte(out), &report) != nil || code != 0, "exit %d: %s %s", code, out, errOut)
	var names []string
	for _, project := range report.Projects {
		names = append(names, project.Name)
	}
	slices.Sort(names)
	testassert.False(t, !slices.Equal(names, []string{"demo", "planned", "requester"}) || len(report.Unmatched)+len(report.Unverified) != 0, "both directories are matched: %s", out)
}

// The text plan gives every category its bytes, 0 B for the ref categories.
func TestGCCommandTextPlanShowsTheBytesOfEveryCategory(t *testing.T) {
	f, _ := removable(t)
	c := &gcCommand{f: f, skipped: "remote"}
	code, out, _ := c.run(t, "--dry-run")
	line := config.Text("gc.client_project_line", "demo", 1, "X", 1, command.FormatBytes(0), 0, command.FormatBytes(0), 0, command.FormatBytes(0), 0, command.FormatBytes(0), 0, command.FormatBytes(0))
	prefix, _, _ := strings.Cut(line, "X")
	suffix := line[strings.Index(line, "X")+1:]
	testassert.False(t, code != 0 || !strings.Contains(out, prefix) || !strings.Contains(out, suffix) || strings.Contains(out, "{{"), "the line must carry every byte count:\n%s", out)
}

// A server plan that only ends members of an interrupted receipt gc still has
// work: running it removes the intent record.
func TestGCReportWithOnlySettledReceiptsIsNotEmpty(t *testing.T) {
	report := GCReport{Server: GCServer{Report: &api.ServerGCReport{DryRun: true, Projects: []api.ServerGCProject{{Name: "demo", Receipts: api.ServerGCReceipts{Settled: 1}}}}}}
	testassert.False(t, report.Empty(), "a plan with a settled receipt intent member must not be empty")
}

func TestGCCommandServerRostersRenderingAndExitCode(t *testing.T) {
	// A server plan with only staged rosters is non-empty and renders cleanly across locales.
	rosterOnly := GCReport{Server: GCServer{Report: &api.ServerGCReport{
		DryRun:   true,
		Projects: []api.ServerGCProject{{Name: "demo", Rosters: api.ServerGCRosters{Rosters: 2, Files: 5, Bytes: 4096}}},
	}}}
	if rosterOnly.Empty() || rosterOnly.Incomplete() {
		t.Fatalf("rosters-only plan must be non-empty and complete: empty=%v incomplete=%v", rosterOnly.Empty(), rosterOnly.Incomplete())
	}

	// A server report with Rosters.Kept makes kander gc Incomplete() -> exit 1 and renders gc.kept_roster.
	f := newGCFixture(t)
	c := &gcCommand{f: f, server: func(_ context.Context, req api.ServerGCRequest) (api.ServerGCReport, error) {
		return api.ServerGCReport{
			DryRun: req.DryRun,
			Projects: []api.ServerGCProject{{
				Name: "demo",
				Rosters: api.ServerGCRosters{
					Rosters: 1,
					Files:   3,
					Bytes:   2048,
					Kept:    []api.ServerGCKept{{ID: "publication-rosters/a/b/c", Reason: "damaged entry"}},
				},
			}},
		}, nil
	}}
	t.Setenv(config.EnvLang, os.Getenv(config.EnvLang))
	t.Setenv(config.EnvLangCLI, os.Getenv(config.EnvLangCLI))
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
	for _, lang := range []string{"en", "ja", "cn"} {
		config.ApplyLanguageArgument([]string{"--lang", lang})
		code, out, errOut := c.run(t, "--dry-run")
		testassert.False(t, code != 1 || !strings.Contains(out, "publication-rosters/a/b/c") || !strings.Contains(out, "damaged entry") || strings.Contains(out, "<no value>") || strings.Contains(out, "%!") || strings.Contains(out, "{{"), "locale %s server rosters rendering failed: exit=%d out=%q err=%q", lang, code, out, errOut)
	}
}

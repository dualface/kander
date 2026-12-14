package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// startPaneTimeout starts a pane-delivery card whose agent never becomes ready
// and returns the fake-clock time the ready wait took plus every herdr
// wait-output argument the launch sent.
func startPaneTimeout(t *testing.T, extended bool) (time.Duration, string) {
	t.Helper()
	root, _, bin := setupBoard(t)
	cfg := usePaneAgent(t, root, bin, "herdr")
	cfg.ExtendedLaunchTimeouts = extended
	def := config.AgentFor("panecli")
	def.PromptDelivery.Ready.TimeoutMS = 30000
	installGlobalAgentDef(t, "panecli", def)
	log := filepath.Join(root, "herdr-extended.log")
	t.Setenv("KANBAN_HERDR_LOG", log)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	t.Setenv("KANBAN_HERDR_AGENT_OUTPUT", "still starting")
	writeFakeHerdr(t, filepath.Join(bin, "herdr"), log)
	freezeClock(t)
	id, _ := makeTodo(t, root, "pane-extended")
	start := nowFn()
	testassert.ErrContains(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "panecli", "herdr", id) })), "still starting")
	waits := []byte(testkit.ReadFile(t, log+".wait-all"))
	return nowFn().Sub(start), string(waits)
}

func TestExtendedLaunchTimeoutsRaisePaneWaits(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX fakes")
	elapsed, waits := startPaneTimeout(t, true)
	testassert.Contains(t, waits, "visible\n--timeout\n120000\n", "pane ready wait did not use 120000ms")
	testassert.False(t, elapsed < config.ExtendedLaunchTimeout || elapsed >= config.ExtendedLaunchTimeout+time.Second, "prompt delivery waited %v, want %v", elapsed, config.ExtendedLaunchTimeout)
}

func TestLaunchTimeoutsKeepBaseWhenOff(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX fakes")
	elapsed, waits := startPaneTimeout(t, false)
	testassert.Contains(t, waits, "visible\n--timeout\n15000\n", "pane ready wait did not use 15000ms")
	testassert.False(t, elapsed < 30*time.Second || elapsed >= 31*time.Second, "prompt delivery waited %v, want 30s", elapsed)
}

// enumerationBudget records the context budget of one session enumeration.
func enumerationBudget(t *testing.T) *time.Duration {
	t.Helper()
	var budget time.Duration
	previous := enumerateSessionsFn
	enumerateSessionsFn = func(ctx context.Context, _ *config.SessionDiscovery, _ *process.AgentProgram, _, _ string) ([]string, error) {
		if deadline, ok := ctx.Deadline(); ok {
			budget = time.Until(deadline).Round(time.Second)
		}
		return []string{"existing"}, nil
	}
	t.Cleanup(func() { enumerateSessionsFn = previous })
	return &budget
}

func TestExtendedLaunchTimeoutsRaiseSessionDiscovery(t *testing.T) {
	session := &config.AgentSessionDefinition{Mode: "discovered", Discovery: devinDiscovery(t)}
	for _, tc := range []struct {
		name     string
		extended bool
		want     time.Duration
	}{
		{"off", false, 30 * time.Second},
		{"on", true, config.ExtendedLaunchTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := LaunchPlan{extendedTimeouts: tc.extended}
			budget := enumerationBudget(t)
			testassert.NoErr(t, testassert.ErrOf(sessionDiscoverSnapshot(session, "task", true, &process.AgentProgram{}, t.TempDir(), plan.launchTimeout)))
			testassert.Eq(t, *budget, tc.want, "snapshot budget")
			freezeClock(t)
			start := nowFn()
			testassert.Err(t, testassert.ErrOf(runSessionDiscoverHook(session, "task", map[string]struct{}{"existing": {}}, start, &process.AgentProgram{}, t.TempDir(), plan.launchTimeout)), "discovery without a new session succeeded")
			elapsed := nowFn().Sub(start)
			testassert.False(t, elapsed < tc.want || elapsed >= tc.want+time.Second, "discovery waited %v, want %v", elapsed, tc.want)
		})
	}
}

func TestExtendedLaunchTimeoutsRaiseCodexDiscovery(t *testing.T) {
	_, cwd := codexScanFixture(t)
	session := &config.AgentSessionDefinition{Mode: "hook:codex-rollout"}
	for _, tc := range []struct {
		name     string
		extended bool
		want     time.Duration
	}{
		{"off", false, sessionDiscoverWait},
		{"on", true, config.ExtendedLaunchTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := LaunchPlan{extendedTimeouts: tc.extended}
			freezeClock(t)
			start := nowFn()
			testassert.Err(t, testassert.ErrOf(runSessionDiscoverHook(session, "task", nil, start, nil, cwd, plan.launchTimeout)), "discovery without a rollout succeeded")
			elapsed := nowFn().Sub(start)
			testassert.False(t, elapsed < tc.want || elapsed >= tc.want+time.Second, "codex discovery waited %v, want %v", elapsed, tc.want)
		})
	}
}

func localLaunchFixture(t *testing.T) (startBaseFixture, string) {
	t.Helper()
	skipOnWindows(t)
	fake, _, _ := setupBoard(t)
	cwd, base := integrationGit(t)
	lifecycleGit(t, cwd, "branch", "v2", base)
	t.Chdir(cwd)
	t.Setenv("KANBAN_LAUNCH_CWD", cwd)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(board.EnvBoardDir, filepath.Join(t.TempDir(), "forbidden-board"))
	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { hs.Close(); _ = srv.Close() })
	cfg := envConfig("claude", "tmux", nil)
	cfg.Server.URL, cfg.Project.Name = hs.URL, "local-launch"
	loadEffective = func() (*config.Config, error) { return cfg, nil }
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	s, err := remote.Open(t.Context(), cfg, cwd)
	testassert.NoErr(t, err)
	testassert.True(t, api.IsLocalRemote(s.Info.Remote), s.Info.Remote)
	initTestPolicy(t, s)
	previous := ensureRemoteWorker
	ensureRemoteWorker = func(string) (string, error) { return "", nil }
	t.Cleanup(func() { ensureRemoteWorker = previous })
	return startBaseFixture{cfg: cfg, session: s, cwd: cwd, commits: map[string]string{"v2": base}}, fake
}

func localLaunchClosePlan(t *testing.T, s *remote.Session, card api.Task, base, head string, credential remote.Credential) {
	t.Helper()
	current, err := s.Project.Show(t.Context(), card.TaskID)
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(current.Text, "- [ ]", "- [x]")
	testassert.NoErr(t, testassert.ErrOf(s.Project.PutDocument(t.Context(), "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: current.Revision}, credential.Claim())))
	testassert.NoErr(t, testassert.ErrOf(s.Client.Project(s.Info.ID).RecordResiduals(t.Context(), "", card.TaskID, api.ResidualRecord{None: true}, credential.Claim())))
	plan := board.ReviewPlan{Schema: 1, PolicyRevision: s.PolicyRevision(), PlanID: "local-launch-plan-" + card.TaskID, Sealed: true, Author: "executor", Basis: "local lifecycle fixture", CWD: "project:" + s.Info.ID, ReportLanguage: "en", TaskIDs: []string{card.TaskID}, Batches: []board.ReviewPlanBatch{{BatchID: "local-launch-batch-" + card.TaskID, TaskIDs: []string{card.TaskID}, Base: base, TargetCommit: head, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}}}}
	testassert.NoErr(t, testassert.ErrOf(s.Project.ReviewPlan(t.Context(), "", plan, credential.Claim())))
	raw, err := s.Project.ReviewBatchView(t.Context(), "local-launch-batch-"+card.TaskID)
	testassert.NoErr(t, err)
	view := testkit.UnmarshalJSON[board.ReviewBatchView](t, raw)
	request := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "executor", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)
	body := map[string]any{"request": request, "evidence": board.ReviewGitEvidence{CWD: plan.CWD, Head: head, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}}
	testassert.NoErr(t, testassert.ErrOf(s.Project.ReviewClose(t.Context(), "", body, credential.Claim())))
}

func TestLocalProjectStartsDeliversIntegratesAndCompletes(t *testing.T) {
	for _, origin := range []bool{false, true} {
		t.Run(map[bool]string{false: "no-origin", true: "decoy-origin"}[origin], func(t *testing.T) { localProjectLifecycle(t, origin) })
	}
}
func localProjectLifecycle(t *testing.T, origin bool) {
	t.Helper()
	f, fake := localLaunchFixture(t)
	var bare, before string
	if origin {
		bare = filepath.Join(t.TempDir(), "decoy.git")
		lifecycleGit(t, f.cwd, "clone", "--bare", f.cwd, bare)
		lifecycleGit(t, f.cwd, "remote", "add", "origin", bare)
		before = lifecycleGit(t, bare, "for-each-ref", "--format=%(objectname) %(refname)")
	}
	card := f.todo(t, "local-complete", "- INTEGRATION_TARGET: v2")
	f.start(t, card.TaskID, f.commits["v2"])
	dir := f.worktree(t, card.TaskID)
	credential, found, err := f.session.Credential(card.TaskID)
	testassert.False(t, err != nil || !found, "credential %t %v", found, err)
	// Git reports canonical paths, including macOS's /var symlink.
	main, err := filepath.EvalSymlinks(f.cwd)
	testassert.NoErr(t, err)
	want := filepath.Join(main, "worktrees", card.TaskID, "g1")
	testassert.False(t, dir != want, "worktree %s, want %s", dir, want)
	testassert.Eq(t, lifecycleGit(t, dir, "branch", "--show-current"), api.ExecutionBranch(f.session.Info.ID, card.TaskID, 1))
	taskFile := taskFileFromCommand(t, lastCommand(t, fake))
	raw, err := os.ReadFile(taskFile)
	testassert.False(t, err != nil || !strings.Contains(string(raw), config.Text("launch.local_repository_prompt")), "prompt %s %v", raw, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "delivery.txt"), []byte("local delivery\n"), 0600))
	lifecycleGit(t, dir, "add", "delivery.txt")
	lifecycleGit(t, dir, "commit", "-m", "local delivery")
	head := lifecycleGit(t, dir, "rev-parse", "HEAD")
	localLaunchClosePlan(t, f.session, card, f.commits["v2"], head, credential)
	testassert.NoErr(t, testassert.ErrOf(f.session.MoveTask(t.Context(), card.TaskID, api.Move{State: "review", DeliveryCommit: head})))
	for _, sha := range []string{f.commits["v2"], head} {
		ref := "refs/kander/evidence/" + f.session.Info.ID + "/" + card.TaskID + "/g1/" + sha
		testassert.Eq(t, lifecycleGit(t, dir, "rev-parse", ref), sha)
	}
	input := filepath.Join(t.TempDir(), "integration.json")
	data := testkit.MarshalJSON(t, remote.IntegrationOptions{OperationID: "local-launch-deliver", Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: head, TaskID: card.TaskID, Decision: "local lifecycle test"})
	testassert.NoErr(t, os.WriteFile(input, data, 0600))
	var result api.Integration
	for _, args := range [][]string{{"integrate", input}, {"integration-show", "refs/heads/v2"}} {
		code, out, diagnostics := commandtest.Capture(func() int { return RunCoordinatorRemote(args) })
		var output integrationOutput
		testassert.False(t, code != 0 || json.Unmarshal([]byte(out), &output) != nil, "%v code=%d output=%s diagnostics=%s", args, code, out, diagnostics)
		result = output.Integration
		testassert.False(t, output.LocalSourceRef == "" || output.SourceRef != api.IntegrationSourceRef(f.session.Info.ID, result.Request.ExecutionID, head), "refs=%s", out)
		testassert.Eq(t, lifecycleGit(t, dir, "rev-parse", "--verify", output.LocalSourceRef), head, "source")
	}
	g := board.DispatchIntegration{IntegrationID: result.ID, IntegrationExecution: result.Request.ExecutionID, IntegrationGeneration: result.Generation, TaskID: card.TaskID, DispatchID: "local-wrap", CWD: "project:" + f.session.Info.ID, SourceCommit: head, ReviewBase: f.commits["v2"], ReviewTarget: head, TargetCommit: result.ObservedTarget, TargetRef: "refs/heads/v2", VerifiedAt: time.Now().UTC()}
	checks, err := reconcileGitChecks(t.Context(), f.session, dir, filepath.Join(t.TempDir(), "reconcile.json"), []board.CoordinatorGitFacts{{IntegrationTarget: "v2", Integration: g}})
	testassert.False(t, err != nil || len(checks) != 1 || checks[0].Error != "", "reconcile %+v %v", checks, err)
	testassert.NoErr(t, testassert.ErrOf3(f.session.MoveTaskCleaningEvidence(t.Context(), card.TaskID, api.Move{State: "done", Result: "completed"})))
	testassert.Eq(t, lifecycleGit(t, dir, "for-each-ref", "--format=%(refname)", "refs/heads/kander/"), "")
	testassert.Eq(t, lifecycleGit(t, dir, "for-each-ref", "--format=%(refname)", "refs/kander/evidence/"), "")
	testassert.False(t, origin && before != lifecycleGit(t, bare, "for-each-ref", "--format=%(objectname) %(refname)"), "local lifecycle changed origin refs")
}

func TestLocalProjectTakeoverStartsAtPublishedDelivery(t *testing.T) {
	f, fake := localLaunchFixture(t)
	card := f.todo(t, "local-takeover", "- INTEGRATION_TARGET: v2")
	f.start(t, card.TaskID, f.commits["v2"])
	first := f.worktree(t, card.TaskID)
	lifecycleGit(t, first, "commit", "--allow-empty", "-m", "published delivery")
	head := lifecycleGit(t, first, "rev-parse", "HEAD")
	old, _, _ := f.session.Credential(card.TaskID)
	testassert.NoErr(t, testassert.ErrOf(f.session.PublishCommit(t.Context(), first, card.TaskID, head, old)))
	testassert.NoErr(t, os.WriteFile(filepath.Join(first, "user-work"), []byte("keep predecessor\n"), 0600))
	markRemoteExecutorStopped(t, f.session, card.TaskID)
	next := taskWorktreePath(t, card.TaskID, "g2")
	t.Setenv("KANBAN_LAUNCH_CWD", next)
	testassert.Eq(t, RunResumeRemote([]string{card.TaskID, "--agent", "claude", "--decision", "explicit local takeover", "--message", "Continue locally"}), 0)
	credential, found, err := f.session.Credential(card.TaskID)
	testassert.False(t, err != nil || !found || credential.Generation != 2 || credential.BaseCommit != head, "successor %+v %t %v", credential, found, err)
	testassert.Eq(t, lifecycleGit(t, next, "rev-parse", "HEAD"), head)
	if raw, err := os.ReadFile(filepath.Join(first, "user-work")); err != nil || string(raw) != "keep predecessor\n" {
		t.Fatalf("predecessor %q %v", raw, err)
	}
	if raw, err := os.ReadFile(taskFileFromCommand(t, lastCommand(t, fake))); err != nil || !strings.Contains(string(raw), config.Text("launch.local_repository_prompt")) {
		t.Fatalf("takeover prompt %q %v", raw, err)
	}
}

func TestLocalDispatchInputVerifiesItsBaseLocally(t *testing.T) {
	f, _ := localLaunchFixture(t)
	input := board.DispatchInput{Base: f.commits["v2"], Kind: "fix"}
	testassert.NoErr(t, completeRemoteDispatchInput(t.Context(), f.session, f.cwd, api.Task{}, &input))
	input.Base = strings.Repeat("f", 40)
	testassert.Err(t, completeRemoteDispatchInput(t.Context(), f.session, f.cwd, api.Task{}, &input), "accepted unavailable local baseline")
}

func TestRepositoryPromptFollowsBindingEvenWithOrigin(t *testing.T) {
	for _, binding := range []string{"", "https://example.invalid/repo.git", api.LocalRemote("client", strings.Repeat("a", 64))} {
		text := localRepositoryPrompt(binding)
		testassert.Eq(t, api.IsLocalRemote(binding), (text != ""), "binding")
	}
}

func TestLocalProjectNativeResumeAndOrchestratePrompts(t *testing.T) {
	t.Run("resume", func(t *testing.T) {
		f, fake := localLaunchFixture(t)
		card := f.todo(t, "local-native-resume", "- INTEGRATION_TARGET: v2")
		f.start(t, card.TaskID, f.commits["v2"])
		prior := markRemoteExecutorStopped(t, f.session, card.TaskID)
		t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g2"))
		testassert.Eq(t, RunResumeRemote([]string{card.TaskID, "--message", "Continue the local session"}), 0)
		current, found, err := f.session.Credential(card.TaskID)
		testassert.False(t, err != nil || !found || current.Generation != 2 || current.Session != prior.Session, "native resume %+v %v", current, err)
		raw, err := os.ReadFile(taskFileFromCommand(t, lastCommand(t, fake)))
		testassert.False(t, err != nil || !strings.Contains(string(raw), config.Text("launch.local_repository_prompt")), "resume prompt %q %v", raw, err)
	})
	t.Run("orchestrate", func(t *testing.T) {
		f, fake := localLaunchFixture(t)
		card := f.todo(t, "local-orchestrator", "- INTEGRATION_TARGET: v2")
		testassert.NoErr(t, testassert.ErrOf(StartOrchestrator(OrchestrateRequest{References: []string{card.TaskID}, Handover: "Execute locally", Agent: "claude", Launcher: "tmux"})))
		raw, err := os.ReadFile(taskFileFromCommand(t, lastCommand(t, fake)))
		testassert.False(t, err != nil || !strings.Contains(string(raw), config.Text("launch.local_repository_prompt")), "orchestrator prompt %q %v", raw, err)
	})
}

// refusedNativeFixture leaves a real command pending after requireAgentProgram refuses its
// launch, before freezeRemoteLaunch can send a claim.
func refusedNativeFixture(t *testing.T, launcher string) (*remote.Session, []string, nativeResumeReceipt, remote.LocalAction, nativeResumeIntent) {
	t.Helper()
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "native-redecide")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	markRemoteExecutorStopped(t, session, task.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	missingDef := config.AgentFor("claude")
	missingPath := t.TempDir() + "/missing-agent"
	missingDef.Path = missingPath
	prevDirs := config.AgentDefinitionDirs
	installGlobalAgentDef(t, "claude", missingDef)
	logical := nativeResumeReceipt{Task: task.TaskID, Launcher: launcher, Message: "Retry the refused native continuation"}
	args := []string{task.TaskID, "--message", logical.Message}
	if launcher != "" {
		args = append(args, "--launcher", launcher)
	}
	before, recordBefore, requestsBefore := nativeRetrySnapshot(t, session, task.TaskID)
	code, _, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	after, recordAfter, requestsAfter := nativeRetrySnapshot(t, session, task.TaskID)
	testassert.False(t, !reflect.DeepEqual(before.Claim, after.Claim) || !reflect.DeepEqual(recordBefore, recordAfter) || !reflect.DeepEqual(requestsBefore, requestsAfter), "pre-handoff refusal changed service state")
	config.AgentDefinitionDirs = prevDirs
	config.ReloadAgentDefinitions()
	testassert.False(t, code == 0 || !strings.Contains(stderr, missingPath), "missing agent: exit=%d stderr=%s", code, stderr)
	command, found, err := session.PeekAction("native-resume-command", logical)
	testassert.False(t, err != nil || !found || command.Phase != "pending", "command: %+v %t %v", command, found, err)
	saved := testkit.UnmarshalJSON[nativeResumeIntent](t, command.Result)
	child, found, err := session.PeekAction("task-launch", launchReceiptInput{task.TaskID, saved.Input})
	testassert.False(t, err != nil || !found || child.Phase != "prepared", "launch: %+v %t %v", child, found, err)
	return session, args, logical, command, saved
}

func nativeRetrySnapshot(t *testing.T, session *remote.Session, task string) (api.Task, board.ExecutionRecord, []api.CollabRequest) {
	t.Helper()
	card, err := session.Project.Show(t.Context(), task)
	testassert.NoErr(t, err)
	record, err := session.Project.ExecutionRecord(t.Context(), task)
	testassert.NoErr(t, err)
	requests, err := session.Project.Requests(t.Context(), task)
	testassert.NoErr(t, err)
	return card, record, requests
}

func TestRefusedNativeResumeDecidesAgain(t *testing.T) {
	for _, mode := range []string{"alive", "unknown", "launcher", "missing-launch", "native", "damaged-launch"} {
		t.Run(mode, func(t *testing.T) {
			launcher := ""
			if mode == "launcher" {
				launcher = "tmux"
			}
			session, args, logical, prior, saved := refusedNativeFixture(t, launcher)
			child, _, err := session.BeginActionGated("task-launch", launchReceiptInput{logical.Task, saved.Input}, false, nil)
			testassert.NoErr(t, err)
			childPath, childExecution := child.Path, child.Value.ExecutionID
			testassert.NoErr(t, child.Close())
			if mode == "missing-launch" {
				testassert.NoErr(t, os.Remove(childPath))
			}
			if mode == "damaged-launch" {
				testassert.NoErr(t, os.WriteFile(childPath, []byte("invalid JSON"), 0o600))
			}
			status := "alive"
			if mode == "unknown" {
				status = "unknown"
			}
			if mode == "native" {
				status = "stopped"
			}
			stubProbe(t, observedAs(status, false))
			before, recordBefore, requestsBefore := nativeRetrySnapshot(t, session, logical.Task)
			root, err := session.LocalDataRoot()
			testassert.NoErr(t, err)
			receiptCount := len(receiptFiles(t, root))
			code, _, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
			after, recordAfter, requestsAfter := nativeRetrySnapshot(t, session, logical.Task)
			command, found, err := session.PeekAction("native-resume-command", logical)
			testassert.False(t, err != nil || !found, "command: %t %v", found, err)
			testassert.Eq(t, command.ExecutionID, prior.ExecutionID, "decision identity rotated")
			switch mode {
			case "native":
				testassert.Eq(t, len(receiptFiles(t, root)), receiptCount, "native retry created another receipt")
				testassert.False(t, code != 0 || after.Claim.Generation != before.Claim.Generation+1 || after.Claim.ExecutionID != childExecution || command.Phase != "complete", "native: exit=%d claim=%+v command=%+v stderr=%s", code, after.Claim, command, stderr)
				// The exact original child was completed, rather than a second launch receipt being used.
				var completed remote.LocalAction
				data, err := os.ReadFile(childPath)
				testassert.False(t, err != nil || json.Unmarshal(data, &completed) != nil || completed.Phase != "complete" || completed.ExecutionID != childExecution, "child: %+v %v", completed, err)
			case "launcher", "damaged-launch":
				want := config.Text("remote.launcher_requires_takeover")
				if mode == "damaged-launch" {
					want = config.Text("remote.launch_receipt_damaged")
				}
				testassert.False(t, code != 1 || strings.TrimSpace(stderr) != "kander: "+want, "refusal: exit=%d stderr=%q want=%q", code, stderr, want)
				testassert.False(t, !reflect.DeepEqual(command, prior) || !reflect.DeepEqual(requestsAfter, requestsBefore), "refusal changed command or requests")
			default:
				testassert.False(t, code != 0 || len(requestsAfter) != len(requestsBefore)+1, "queue: exit=%d requests=%+v stderr=%s", code, requestsAfter, stderr)
			}
			testassert.False(t, mode != "native" && (!reflect.DeepEqual(before.Claim, after.Claim) || !reflect.DeepEqual(recordBefore, recordAfter)), "retry changed execution authority")
		})
	}
}

func TestPendingNativeResumeReplaysHandedOffLaunchWithoutProbing(t *testing.T) {
	for _, phase := range []string{"claim-pending", "unresolved", "failed"} {
		t.Run(phase, func(t *testing.T) {
			session, args, logical, prior, saved := refusedNativeFixture(t, "")
			journal, _, err := session.BeginActionGated("task-launch", launchReceiptInput{logical.Task, saved.Input}, false, nil)
			testassert.NoErr(t, err)
			journal.Value.Phase = phase
			testassert.NoErr(t, journal.Save())
			path := journal.Path
			testassert.NoErr(t, journal.Close())
			probe := stubProbe(t, observedAs("alive", false))
			before, recordBefore, requestsBefore := nativeRetrySnapshot(t, session, logical.Task)
			code, _, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
			key := "remote.launch_reconciliation_required"
			if phase == "failed" {
				key = "remote.native_attempt_settled"
			}
			if code != 1 || strings.TrimSpace(stderr) != "kander: "+config.Text(key, path) || probe.calls.Load() != 0 {
				t.Fatalf("replay: exit=%d probes=%d stderr=%s", code, probe.calls.Load(), stderr)
			}
			after, recordAfter, requestsAfter := nativeRetrySnapshot(t, session, logical.Task)
			command, _, err := session.PeekAction("native-resume-command", logical)
			testassert.False(t, err != nil || !reflect.DeepEqual(command, prior) || !reflect.DeepEqual(before.Claim, after.Claim) || !reflect.DeepEqual(recordBefore, recordAfter) || !reflect.DeepEqual(requestsBefore, requestsAfter), "replay changed authority, requests, or command")
		})
	}
}

func TestPendingUnhandedNativeResumeRefusesSelfClaimWithoutWriting(t *testing.T) {
	f := newUnresumableFixture(t, "native-redecide-claim")
	f.claim(t, nil)
	logical := nativeResumeReceipt{Task: f.card.TaskID, Message: "Retry the unhanded command"}
	journal, _, err := f.session.BeginAction("native-resume-command", logical)
	testassert.NoErr(t, err)
	saved := nativeResumeIntent{Input: takeoverInput(logical.Task, "", logical.Message, nil, DispatchOptions{Decision: "native-resume:" + journal.Value.ExecutionID}, false)}
	journal.Value.Result, err = json.Marshal(saved)
	testassert.NoErr(t, err)
	journal.Value.Phase = "pending"
	testassert.NoErr(t, journal.Save())
	testassert.NoErr(t, journal.Close())
	child, _, err := f.session.BeginAction("task-launch", launchReceiptInput{logical.Task, saved.Input})
	testassert.NoErr(t, err)
	testassert.NoErr(t, child.Close())
	prior, _, err := f.session.PeekAction("native-resume-command", logical)
	testassert.NoErr(t, err)
	probe := stubProbe(t, observedAs("stopped", false))
	code, _, stderr := commandtest.Capture(func() int { return RunResumeRemote([]string{logical.Task, "--message", logical.Message}) })
	if code != 1 || strings.TrimSpace(stderr) != "kander: "+config.Text("launch.self_claim_has_no_session", logical.Task, board.ExecutionClaim) || probe.calls.Load() != 0 {
		t.Fatalf("refusal: exit=%d probes=%d stderr=%s", code, probe.calls.Load(), stderr)
	}
	command, _, err := f.session.PeekAction("native-resume-command", logical)
	_, _, requests := nativeRetrySnapshot(t, f.session, logical.Task)
	testassert.False(t, err != nil || !reflect.DeepEqual(command, prior) || len(requests) != 0, "self-claim refusal changed command or requests")
}

func TestNativeResumeWouldStartByHandoff(t *testing.T) {
	for _, phase := range []string{"absent", "prepared", "complete", "pending"} {
		for _, childPhase := range []string{"absent", "prepared", "session-ready", "claim-pending", "launching", "prompt-attempted", "unresolved", "complete", "failed", "future"} {
			for _, continuation := range []bool{false, true} {
				for _, native := range []bool{false, true} {
					name := fmt.Sprintf("%s/%s/continue=%t/native=%t", phase, childPhase, continuation, native)
					t.Run(name, func(t *testing.T) {
						var command, child *remote.LocalAction
						if phase != "absent" {
							data := testkit.MarshalJSON(t, nativeResumeIntent{Input: remoteLaunchInput{Native: native}, CompletedExecution: "current"})
							command = &remote.LocalAction{Phase: phase, Result: data}
						}
						if childPhase != "absent" {
							child = &remote.LocalAction{Phase: childPhase}
						}
						want := continuation
						if phase == "pending" && childPhase != "absent" && childPhase != "prepared" && childPhase != "session-ready" {
							want = childPhase == "failed" && !native
						}
						got := nativeResumeWouldStart(command, child, continuation, "current")
						testassert.False(t, got != want, "native=%t continue=%t got=%t want=%t", native, continuation, got, want)
						testassert.False(t, phase == "complete" && nativeResumeWouldStart(command, child, continuation, "later"), "completed older execution starts again")
					})
				}
			}
		}
	}
}

const (
	bareResumeUnmatchedKey   = "launch.native_resume_new_session_unmatched"
	bareResumeAmbiguousKey   = "launch.native_resume_new_session_ambiguous"
	bareResumeScanFailedKey  = "launch.native_resume_new_session_scan_failed"
	bareResumeUnprovableKey  = "launch.native_resume_new_session_unprovable"
	resumeReferenceMissingID = "launch.resume_session_reference_missing"
)

// resumableAgent reports whether the session provider of agent under cfg can
// resume a session.
func resumableAgent(t *testing.T, cfg *config.Config, agent string) bool {
	t.Helper()
	session := config.AgentFor(agent).Session
	provider, err := sessionProviderFor(cfg, agent, &session)
	testassert.NoErr(t, err)
	return provider.Resumable()
}

func TestResumeArgumentsRequireASessionReference(t *testing.T) {
	cfg := config.DefaultConfig()
	tested := 0
	for _, agent := range config.ExecutionAgents {
		if !resumableAgent(t, cfg, agent) {
			continue
		}
		tested++
		t.Run(agent, func(t *testing.T) {
			args, err := expandAgentInvocation(agent, "model", "high", AgentSession{Agent: agent}, true, cfg)
			testassert.False(t, err == nil || args != nil, "args=%q err=%v, want an error and no arguments", args, err)
			args, err = expandAgentInvocation(agent, "model", "high", AgentSession{Agent: agent, Reference: "session-id"}, true, cfg)
			testassert.NoErr(t, err)
			testassert.False(t, !slices.Contains(args, "session-id") || slices.Contains(args, ""), "args=%q, want session-id and no empty argument", args)
		})
	}
	testassert.NotEq(t, tested, 0, "no built-in agent is resumable")
}

func TestBareSessionResumeTextsNameTheirFacts(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			const task, agent = "20261203-example-task", "codex"
			for key, extra := range map[string]string{
				bareResumeUnmatchedKey:  "",
				bareResumeAmbiguousKey:  "7",
				bareResumeScanFailedKey: "rollout directory unreadable",
				bareResumeUnprovableKey: "",
			} {
				args := []any{task, agent}
				if extra != "" {
					args = append(args, extra)
				}
				text := i18n.Text(lang, key, args...)
				testassert.False(t, text == key || !strings.Contains(text, task) || !strings.Contains(text, agent) || !strings.Contains(text, extra), "%s lacks the task, the agent, or %q: %s", key, extra, text)
			}
			text := i18n.Text(lang, resumeReferenceMissingID, agent)
			testassert.False(t, text == resumeReferenceMissingID || !strings.Contains(text, agent), "the guard text lacks the agent name: %s", text)
		})
	}
}

// bareCodexExecution starts a Codex execution on a launcher that neither marks
// the pane nor reports the session, so SESSION records only codex, and marks
// its executor stopped. The fake terminal writes no rollout of its own; each
// test writes the rollouts it needs. prepare runs in the first generation
// worktree before the stop.
func bareCodexExecution(t *testing.T, slug string, prepare func(worktree string)) (*remote.Session, string, remote.Credential) {
	t.Helper()
	skipOnWindows(t)
	launcher := registerCapsLauncher(t, "caps-unmarked-bare", unmarkedCaps)
	session, task, _ := remoteGitFixture(t, slug)
	t.Setenv("KANBAN_TMUX_SKIP_CODEX_ROLLOUT", "1")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("codex", launcher, task.TaskID)))
	facts := readRemoteSessionFacts(t, session, task.TaskID)
	testassert.False(t, facts.card != "codex", "card SESSION=%q, want codex", facts.card)
	if prepare != nil {
		prepare(taskWorktreePath(t, task.TaskID, "g1"))
	}
	return session, task.TaskID, markRemoteExecutorStopped(t, session, task.TaskID)
}

// bareResume is what one native resume printed and ran.
type bareResume struct {
	warnings []string
	command  string
}

// resumeNatively runs a native resume of task on launcher in the worktree of
// generation and returns its launch warnings and the agent command.
func resumeNatively(t *testing.T, task, launcher, generation string) bareResume {
	t.Helper()
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task, generation))
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{"--json", task, "--launcher", launcher, "--message", "Continue after the stop"})
	})
	testassert.Eq(t, code, 0, "resume exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	var result struct {
		Notices []command.Notice `json:"notices"`
	}
	err := json.Unmarshal([]byte(stdout), &result)
	testassert.False(t, err != nil, "result: %v\n%s", err, stdout)
	var out bareResume
	for _, notice := range result.Notices {
		if notice.Code == "launch_warning" {
			out.warnings = append(out.warnings, notice.Message)
		}
	}
	out.command = lastCommand(t, filepath.Dir(os.Getenv("KANBAN_TMUX_LOG")))
	return out
}

// newSessionWarnings are the launch warnings that report a new session for a
// bare SESSION of task: every such text names the task and SESSION.
func (r bareResume) newSessionWarnings(task string) []string {
	var found []string
	for _, warning := range r.warnings {
		if strings.Contains(warning, task) && strings.Contains(warning, "SESSION") {
			found = append(found, warning)
		}
	}
	return found
}

func (r bareResume) requireWarning(t *testing.T, task, want string) {
	t.Helper()
	found := r.newSessionWarnings(task)
	testassert.False(t, len(found) != 1 || strings.TrimSuffix(found[0], "\n") != want, "new session warnings %q, want exactly %q", found, want)
}

// requireNewSessionCommand checks that the agent command starts a session: no
// resume subcommand and no empty argument.
func (r bareResume) requireNewSessionCommand(t *testing.T) {
	t.Helper()
	testassert.NotContains(t, r.command, "/codex resume ", "the agent command resumes a session")
	requireNoEmptyArgument(t, r.command)
}

func requireNoEmptyArgument(t *testing.T, command string) {
	t.Helper()
	for field := range strings.FieldsSeq(command) {
		testassert.False(t, field == "''" || field == `""`, "the agent command has an empty argument: %s", command)
	}
}

// resumedSessions reads the session of the card, the execution record, and the
// credential after a resume. A native resume leaves two task-launch receipts,
// so readRemoteSessionFacts, which reads the one receipt, does not apply.
func resumedSessions(t *testing.T, session *remote.Session, task string) (card, record string, credential remote.Credential) {
	t.Helper()
	current, err := session.Project.Show(t.Context(), task)
	testassert.NoErr(t, err)
	execution, err := session.Project.ExecutionRecord(t.Context(), task)
	testassert.NoErr(t, err)
	credential, found, err := session.Credential(task)
	testassert.False(t, err != nil || !found, "credential: found=%t err=%v", found, err)
	return board.MetadataFrom(current.Text, board.FieldSession), execution.Session, credential
}

func requireResumedSession(t *testing.T, session *remote.Session, task string, old remote.Credential, want string) remote.Credential {
	t.Helper()
	card, record, credential := resumedSessions(t, session, task)
	testassert.False(t, card != want || record != want || credential.Session != want, "sessions card=%q record=%q credential=%q, want %q", card, record, credential.Session, want)
	testassert.Eq(t, credential.Generation, old.Generation+1, "credential generation=%d, want %d", credential.Generation, old.Generation+1)
	return credential
}

// writeLaunchRolloutOf writes a rollout of the execution's launch: in its
// worktree, after its start, and whose first user message is the task's start
// instruction.
func writeLaunchRolloutOf(t *testing.T, credential remote.Credential, id string) {
	t.Helper()
	prompt := codexPromptPrefixes(credential.TaskID)[0] + " full instructions are in the task file."
	writeTestRollout(t, id, credential.Worktree, prompt, time.Now().UTC())
}

func TestNativeResumeContinuesTheProvenBareCodexSession(t *testing.T) {
	session, task, old := bareCodexExecution(t, "bare-codex-proven", nil)
	writeLaunchRolloutOf(t, old, "proven-codex-session")
	resumed := resumeNatively(t, task, "caps-unmarked-bare", "g2")
	testassert.False(t, !strings.Contains(resumed.command, "/codex resume ") || !strings.Contains(resumed.command, " proven-codex-session ") && !strings.Contains(resumed.command, " proven-codex-session'"), "the agent command does not resume the proven session: %s", resumed.command)
	requireNoEmptyArgument(t, resumed.command)
	requireLaunchPrompt(t, task, true)
	requireResumedSession(t, session, task, old, "codex proven-codex-session")
	found := resumed.newSessionWarnings(task)
	testassert.False(t, len(found) != 0, "a proven session warned about a new session: %q", found)
}

func TestNativeResumeOfAnUnmatchedBareSessionStartsANewSession(t *testing.T) {
	binary := []byte{0, 1, 2, 0, 255, '\n'}
	session, task, old := bareCodexExecution(t, "bare-codex-unmatched", func(worktree string) {
		file := filepath.Join(worktree, "staged.txt")
		testassert.NoErr(t, os.WriteFile(file, []byte("staged version\n"), 0o600))
		lifecycleGit(t, worktree, "add", "staged.txt")
		testassert.NoErr(t, os.WriteFile(file, []byte("unstaged version\n"), 0o600))
		testassert.NoErr(t, os.WriteFile(filepath.Join(worktree, "untracked.bin"), binary, 0o600))
	})
	resumed := resumeNatively(t, task, "caps-unmarked-bare", "g2")
	resumed.requireNewSessionCommand(t)
	resumed.requireWarning(t, task, config.Text(bareResumeUnmatchedKey, task, "codex"))
	requireLaunchPrompt(t, task, false)
	requireResumedSession(t, session, task, old, "codex")
	second := taskWorktreePath(t, task, "g2")
	testassert.Eq(t, lifecycleGit(t, second, "show", ":staged.txt"), "staged version", "index in the new generation")
	actual, err := os.ReadFile(filepath.Join(second, "staged.txt"))
	testassert.False(t, err != nil || string(actual) != "unstaged version\n", "working content in the new generation: %q %v", actual, err)
	if actual, err := os.ReadFile(filepath.Join(second, "untracked.bin")); err != nil || !bytes.Equal(actual, binary) {
		t.Fatalf("untracked bytes in the new generation: %q %v", actual, err)
	}
}

func TestNativeResumeOfAnAmbiguousBareSessionStartsANewSession(t *testing.T) {
	session, task, old := bareCodexExecution(t, "bare-codex-ambiguous", nil)
	writeLaunchRolloutOf(t, old, "first-codex-session")
	writeLaunchRolloutOf(t, old, "second-codex-session")
	resumed := resumeNatively(t, task, "caps-unmarked-bare", "g2")
	resumed.requireNewSessionCommand(t)
	resumed.requireWarning(t, task, config.Text(bareResumeAmbiguousKey, task, "codex", "2"))
	requireResumedSession(t, session, task, old, "codex")
}

func TestNativeResumeOfABareSessionWhoseLookupFailsStartsANewSession(t *testing.T) {
	session, task, old := bareCodexExecution(t, "bare-codex-scan-failed", nil)
	dir := filepath.Join(codexSessionsRoot(), filepath.FromSlash(time.Now().UTC().Format("2006/01/02")))
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(dir), 0o700))
	testassert.NoErr(t, os.WriteFile(dir, nil, 0o600))
	_, readErr := os.ReadDir(dir)
	testassert.Err(t, readErr, "the rollout directory stayed readable")
	resumed := resumeNatively(t, task, "caps-unmarked-bare", "g2")
	resumed.requireNewSessionCommand(t)
	resumed.requireWarning(t, task, config.Text(bareResumeScanFailedKey, task, "codex", readErr.Error()))
	requireResumedSession(t, session, task, old, "codex")
}

// unprovableCodex is the Codex provider without its adoption scan: it can
// resume and discover a session but cannot prove a past one.
type unprovableCodex struct{ sessionDiscoverer }

func TestNativeResumeOfABareSessionTheProviderCannotProveStartsANewSession(t *testing.T) {
	session, task, old := bareCodexExecution(t, "bare-codex-unprovable", nil)
	const mode = "hook:codex-rollout"
	original := sessionProviders[mode]
	sessionProviders[mode] = unprovableCodex{original.(sessionDiscoverer)}
	t.Cleanup(func() { sessionProviders[mode] = original })
	writeLaunchRolloutOf(t, old, "unprovable-codex-session")
	resumed := resumeNatively(t, task, "caps-unmarked-bare", "g2")
	resumed.requireNewSessionCommand(t)
	resumed.requireWarning(t, task, config.Text(bareResumeUnprovableKey, task, "codex"))
	requireResumedSession(t, session, task, old, "codex")
}

// provingRolloutWriter is codexRolloutWriter that keeps the adoption scan of
// the Codex provider, so a resume proves against the real rollouts and a new
// launch still finds the rollout the writer creates for it.
type provingRolloutWriter struct {
	codexRolloutWriter
	repairer sessionMarkerRepairer
}

func (w provingRolloutWriter) AdoptionScan(task, cwd, taskFile string, floor time.Time) (sessionScan, error) {
	return w.repairer.AdoptionScan(task, cwd, taskFile, floor)
}

// A bare session resumed on a launcher that marks the pane starts a new
// session and records the discovered id as a start does, so the next native
// resume passes the identity check and continues that session.
func TestNativeResumeOfABareSessionOnAMarkingLauncherRecordsTheNewSession(t *testing.T) {
	updates := observeExecutionUpdates(t, nil)
	session, task, old := bareCodexExecution(t, "bare-codex-marking", nil)
	marking := registerCapsLauncher(t, "caps-herdr-core-bare", herdrCoreCaps)
	const mode = "hook:codex-rollout"
	original := sessionProviders[mode]
	scans := new(int)
	sessionProviders[mode] = provingRolloutWriter{
		codexRolloutWriter: codexRolloutWriter{sessionDiscoverer: original.(sessionDiscoverer), t: t, scans: scans},
		repairer:           original.(sessionMarkerRepairer),
	}
	t.Cleanup(func() { sessionProviders[mode] = original })

	resumed := resumeNatively(t, task, marking, "g2")
	resumed.requireNewSessionCommand(t)
	resumed.requireWarning(t, task, config.Text(bareResumeUnmatchedKey, task, "codex"))
	want := "codex " + launchedCodexSession
	requireResumedSession(t, session, task, old, want)
	testassert.Eq(t, paneMarker(t, filepath.Dir(os.Getenv("KANBAN_TMUX_LOG"))), launchedCodexSession, "pane marker")
	var replaced []api.ExecutionUpdate
	for _, confirm := range updates.confirms() {
		if confirm.SessionAfter != "" {
			replaced = append(replaced, confirm)
		}
	}
	testassert.False(t, len(replaced) != 1 || replaced[0].SessionBefore != "codex" || replaced[0].SessionAfter != want, "session replacements=%+v, want one codex -> %s", replaced, want)

	prior := markRemoteExecutorStopped(t, session, task)
	again := resumeNatively(t, task, marking, "g3")
	identity := config.Text("launch.start_identity_changed")
	testassert.False(t, slices.ContainsFunc(again.warnings, func(w string) bool { return strings.Contains(w, identity) }), "the next resume reported a changed identity: %q", again.warnings)
	testassert.False(t, !strings.Contains(again.command, "/codex resume ") || !strings.Contains(again.command, " "+launchedCodexSession+" ") && !strings.Contains(again.command, " "+launchedCodexSession+"'"), "the next resume does not continue the new session: %s", again.command)
	requireResumedSession(t, session, task, prior, want)
}

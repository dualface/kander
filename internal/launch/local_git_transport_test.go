package launch

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
)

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
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { hs.Close(); _ = srv.Close() })
	cfg := envConfig("claude", "tmux", nil)
	cfg.Server.URL, cfg.Project.Name = hs.URL, "local-launch"
	loadEffective = func() (*config.Config, error) { return cfg, nil }
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	s, err := remote.Open(t.Context(), cfg, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if !api.IsLocalRemote(s.Info.Remote) {
		t.Fatal(s.Info.Remote)
	}
	initTestPolicy(t, s)
	previous := ensureRemoteWorker
	ensureRemoteWorker = func(string) (string, error) { return "", nil }
	t.Cleanup(func() { ensureRemoteWorker = previous })
	return startBaseFixture{cfg: cfg, session: s, cwd: cwd, commits: map[string]string{"v2": base}}, fake
}

func localLaunchClosePlan(t *testing.T, s *remote.Session, card api.Task, base, head string, credential remote.Credential) {
	t.Helper()
	current, err := s.Project.Show(t.Context(), card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(current.Text, "- [ ]", "- [x]")
	if _, err := s.Project.PutDocument(t.Context(), "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: current.Revision}, credential.Claim()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Client.Project(s.Info.ID).RecordResiduals(t.Context(), "", card.TaskID, api.ResidualRecord{None: true}, credential.Claim()); err != nil {
		t.Fatal(err)
	}
	plan := board.ReviewPlan{Schema: 1, PolicyRevision: s.PolicyRevision(), PlanID: "local-launch-plan-" + card.TaskID, Sealed: true, Author: "executor", Basis: "local lifecycle fixture", CWD: "project:" + s.Info.ID, ReportLanguage: "en", TaskIDs: []string{card.TaskID}, Batches: []board.ReviewPlanBatch{{BatchID: "local-launch-batch-" + card.TaskID, TaskIDs: []string{card.TaskID}, Base: base, TargetCommit: head, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}}}}
	if _, err := s.Project.ReviewPlan(t.Context(), "", plan, credential.Claim()); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Project.ReviewBatchView(t.Context(), "local-launch-batch-"+card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	var view board.ReviewBatchView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	request := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "executor", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"request": request, "evidence": board.ReviewGitEvidence{CWD: plan.CWD, Head: head, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}}
	if _, err := s.Project.ReviewClose(t.Context(), "", body, credential.Claim()); err != nil {
		t.Fatal(err)
	}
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
	if err != nil || !found {
		t.Fatalf("credential %t %v", found, err)
	}
	// Git reports canonical paths, including macOS's /var symlink.
	main, err := filepath.EvalSymlinks(f.cwd)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(main, "worktrees", card.TaskID, "g1"); dir != want {
		t.Fatalf("worktree %s, want %s", dir, want)
	}
	if branch := lifecycleGit(t, dir, "branch", "--show-current"); branch != api.ExecutionBranch(f.session.Info.ID, card.TaskID, 1) {
		t.Fatal(branch)
	}
	taskFile := taskFileFromCommand(t, lastCommand(t, fake))
	if raw, err := os.ReadFile(taskFile); err != nil || !strings.Contains(string(raw), config.Text("launch.local_repository_prompt")) {
		t.Fatalf("prompt %s %v", raw, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "delivery.txt"), []byte("local delivery\n"), 0600); err != nil {
		t.Fatal(err)
	}
	lifecycleGit(t, dir, "add", "delivery.txt")
	lifecycleGit(t, dir, "commit", "-m", "local delivery")
	head := lifecycleGit(t, dir, "rev-parse", "HEAD")
	localLaunchClosePlan(t, f.session, card, f.commits["v2"], head, credential)
	if _, err := f.session.MoveTask(t.Context(), card.TaskID, api.Move{State: "review", DeliveryCommit: head}); err != nil {
		t.Fatal(err)
	}
	for _, sha := range []string{f.commits["v2"], head} {
		ref := "refs/kander/evidence/" + f.session.Info.ID + "/" + card.TaskID + "/g1/" + sha
		if got := lifecycleGit(t, dir, "rev-parse", ref); got != sha {
			t.Fatal(got)
		}
	}
	input := filepath.Join(t.TempDir(), "integration.json")
	data, err := json.Marshal(remote.IntegrationOptions{OperationID: "local-launch-deliver", Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: head, TaskID: card.TaskID, Decision: "local lifecycle test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, data, 0600); err != nil {
		t.Fatal(err)
	}
	var result api.Integration
	for _, args := range [][]string{{"integrate", input}, {"integration-show", "refs/heads/v2"}} {
		code, out, diagnostics := commandtest.Capture(func() int { return RunCoordinatorRemote(args) })
		var output integrationOutput
		if code != 0 || json.Unmarshal([]byte(out), &output) != nil {
			t.Fatalf("%v code=%d output=%s diagnostics=%s", args, code, out, diagnostics)
		}
		result = output.Integration
		if output.LocalSourceRef == "" || output.SourceRef != api.IntegrationSourceRef(f.session.Info.ID, result.Request.ExecutionID, head) {
			t.Fatalf("refs=%s", out)
		}
		if actual := lifecycleGit(t, dir, "rev-parse", "--verify", output.LocalSourceRef); actual != head {
			t.Fatalf("source=%s", actual)
		}
	}
	g := board.DispatchIntegration{IntegrationID: result.ID, IntegrationExecution: result.Request.ExecutionID, IntegrationGeneration: result.Generation, TaskID: card.TaskID, DispatchID: "local-wrap", CWD: "project:" + f.session.Info.ID, SourceCommit: head, ReviewBase: f.commits["v2"], ReviewTarget: head, TargetCommit: result.ObservedTarget, TargetRef: "refs/heads/v2", VerifiedAt: time.Now().UTC()}
	checks, err := reconcileGitChecks(t.Context(), f.session, dir, filepath.Join(t.TempDir(), "reconcile.json"), []board.CoordinatorGitFacts{{IntegrationTarget: "v2", Integration: g}})
	if err != nil || len(checks) != 1 || checks[0].Error != "" {
		t.Fatalf("reconcile %+v %v", checks, err)
	}
	if _, _, err := f.session.MoveTaskCleaningEvidence(t.Context(), card.TaskID, api.Move{State: "done", Result: "completed"}); err != nil {
		t.Fatal(err)
	}
	if refs := lifecycleGit(t, dir, "for-each-ref", "--format=%(refname)", "refs/heads/kander/"); refs != "" {
		t.Fatal(refs)
	}
	if refs := lifecycleGit(t, dir, "for-each-ref", "--format=%(refname)", "refs/kander/evidence/"); refs != "" {
		t.Fatal(refs)
	}
	if origin && before != lifecycleGit(t, bare, "for-each-ref", "--format=%(objectname) %(refname)") {
		t.Fatal("local lifecycle changed origin refs")
	}
}

func TestLocalProjectTakeoverStartsAtPublishedDelivery(t *testing.T) {
	f, fake := localLaunchFixture(t)
	card := f.todo(t, "local-takeover", "- INTEGRATION_TARGET: v2")
	f.start(t, card.TaskID, f.commits["v2"])
	first := f.worktree(t, card.TaskID)
	lifecycleGit(t, first, "commit", "--allow-empty", "-m", "published delivery")
	head := lifecycleGit(t, first, "rev-parse", "HEAD")
	old, _, _ := f.session.Credential(card.TaskID)
	if _, err := f.session.PublishCommit(t.Context(), first, card.TaskID, head, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first, "user-work"), []byte("keep predecessor\n"), 0600); err != nil {
		t.Fatal(err)
	}
	markRemoteExecutorStopped(t, f.session, card.TaskID)
	next := taskWorktreePath(t, card.TaskID, "g2")
	t.Setenv("KANBAN_LAUNCH_CWD", next)
	if code := RunResumeRemote([]string{card.TaskID, "--agent", "claude", "--decision", "explicit local takeover", "--message", "Continue locally"}); code != 0 {
		t.Fatal(code)
	}
	credential, found, err := f.session.Credential(card.TaskID)
	if err != nil || !found || credential.Generation != 2 || credential.BaseCommit != head {
		t.Fatalf("successor %+v %t %v", credential, found, err)
	}
	if got := lifecycleGit(t, next, "rev-parse", "HEAD"); got != head {
		t.Fatal(got)
	}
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
	if err := completeRemoteDispatchInput(t.Context(), f.session, f.cwd, api.Task{}, &input); err != nil {
		t.Fatal(err)
	}
	input.Base = strings.Repeat("f", 40)
	if err := completeRemoteDispatchInput(t.Context(), f.session, f.cwd, api.Task{}, &input); err == nil {
		t.Fatal("accepted unavailable local baseline")
	}
}

func TestRepositoryPromptFollowsBindingEvenWithOrigin(t *testing.T) {
	for _, binding := range []string{"", "https://example.invalid/repo.git", api.LocalRemote("client", strings.Repeat("a", 64))} {
		text := localRepositoryPrompt(binding)
		if api.IsLocalRemote(binding) != (text != "") {
			t.Fatalf("binding %s prompt %q", binding, text)
		}
	}
}

func TestLocalProjectNativeResumeAndOrchestratePrompts(t *testing.T) {
	t.Run("resume", func(t *testing.T) {
		f, fake := localLaunchFixture(t)
		card := f.todo(t, "local-native-resume", "- INTEGRATION_TARGET: v2")
		f.start(t, card.TaskID, f.commits["v2"])
		prior := markRemoteExecutorStopped(t, f.session, card.TaskID)
		t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g2"))
		if code := RunResumeRemote([]string{card.TaskID, "--message", "Continue the local session"}); code != 0 {
			t.Fatal(code)
		}
		current, found, err := f.session.Credential(card.TaskID)
		if err != nil || !found || current.Generation != 2 || current.Session != prior.Session {
			t.Fatalf("native resume %+v %v", current, err)
		}
		if raw, err := os.ReadFile(taskFileFromCommand(t, lastCommand(t, fake))); err != nil || !strings.Contains(string(raw), config.Text("launch.local_repository_prompt")) {
			t.Fatalf("resume prompt %q %v", raw, err)
		}
	})
	t.Run("orchestrate", func(t *testing.T) {
		f, fake := localLaunchFixture(t)
		card := f.todo(t, "local-orchestrator", "- INTEGRATION_TARGET: v2")
		if _, err := StartOrchestrator(OrchestrateRequest{References: []string{card.TaskID}, Handover: "Execute locally", Agent: "claude", Launcher: "tmux"}); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(taskFileFromCommand(t, lastCommand(t, fake))); err != nil || !strings.Contains(string(raw), config.Text("launch.local_repository_prompt")) {
			t.Fatalf("orchestrator prompt %q %v", raw, err)
		}
	})
}

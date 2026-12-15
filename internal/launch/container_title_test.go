package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/spf13/cobra"
)

// titleBackend is the tmux backend under another launcher name. It records the
// display title and label of every container created and answers every
// placement with a fixed warning.
type titleBackend struct {
	terminal.Backend
	mu      sync.Mutex
	created []createdContainer
	placed  []createdContainer
	warning string
}

type createdContainer struct{ title, label string }

func (b *titleBackend) Name() string { return "title-test" }

// The registry is global, so the backend claims only its own addresses and
// never takes part in auto resolution.
func (b *titleBackend) AutoDetect(func(string) string) bool { return false }

func (b *titleBackend) ParseAddress(value string) (terminal.Address, bool) {
	rest, ok := strings.CutPrefix(value, "title-test:")
	if !ok {
		return terminal.Address{}, false
	}
	return b.Backend.ParseAddress("tmux:" + rest)
}

func (b *titleBackend) ParseFocusAddress(fields []string) (terminal.Address, bool) {
	if len(fields) == 0 || fields[0] != "title-test" {
		return terminal.Address{}, false
	}
	return b.Backend.ParseFocusAddress(append([]string{"tmux"}, fields[1:]...))
}

func (b *titleBackend) CreateContainer(conn terminal.Conn, target terminal.Target, cwd, label string) (terminal.Address, error) {
	b.mu.Lock()
	b.created = append(b.created, createdContainer{target.Title, label})
	b.mu.Unlock()
	return b.Backend.CreateContainer(conn, target, cwd, label)
}

func (b *titleBackend) PlaceContainer(_ terminal.Conn, _ terminal.Address, target terminal.Target, label string) string {
	b.mu.Lock()
	b.placed = append(b.placed, createdContainer{target.Title, label})
	b.mu.Unlock()
	return b.warning
}

var titleProbe = &titleBackend{}

// useTitleBackend registers the title backend once (the registry keeps the
// first backend of a name) and selects it as the launcher.
func useTitleBackend(t *testing.T, warning string) *titleBackend {
	t.Helper()
	tmux, ok := terminal.Lookup("tmux")
	testassert.True(t, ok, "tmux backend missing")
	titleProbe.mu.Lock()
	titleProbe.Backend, titleProbe.created, titleProbe.placed, titleProbe.warning = tmux, nil, nil, warning
	titleProbe.mu.Unlock()
	terminal.Register(titleProbe)
	return titleProbe
}

// wantPlacement checks that the one container was created and placed with no
// display title, so the backend names its tab by the label, and that the label
// starts with prefix.
func wantPlacement(t *testing.T, probe *titleBackend, prefix string) {
	t.Helper()
	testassert.False(t, len(probe.created) != 1 || len(probe.placed) != 1 || probe.created[0] != probe.placed[0], "created=%+v placed=%+v", probe.created, probe.placed)
	testassert.Eq(t, probe.created[0].title, "", "title")
	label := probe.created[0].label
	testassert.True(t, strings.HasPrefix(label, prefix), "label=%q, want prefix %q", label, prefix)
}

// start sets no display title, so the tab is named by the kb- label, and lets
// the backend warn.
func TestStartPlacesContainerWithLabel(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	probe := useTitleBackend(t, "tab not named")
	id, _ := makeTodo(t, root, "tab-title")
	result, err := localStart(root, "claude", "title-test", id)
	testassert.NoErr(t, err)
	wantPlacement(t, probe, "kb-")
	testassert.False(t, len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "tab not named") || !strings.HasPrefix(result.Warnings[0], "警告"), "warnings=%q", result.Warnings)
}

// An orchestrator sets no display title either; its tab is named by the
// or- label.
func TestOrchestratorPlacesContainerWithLabel(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	probe := useTitleBackend(t, "")
	first, _ := makeTodo(t, root, "tab-first")
	second, _ := makeBacklog(t, root, "tab-second", true)
	third, _ := makeBacklog(t, root, "tab-third", true)
	result, err := startOrchestratorLocal(OrchestrateRequest{
		Root: root, References: []string{second, first, third}, Handover: "Run them.", Agent: "claude", Launcher: "title-test",
	})
	testassert.NoErr(t, err)
	wantPlacement(t, probe, "or-"+second)
	testassert.Eq(t, len(result.Warnings), 0, "warnings")
}

// chat and issue triage set no display title, so their tabs are named by the
// chat- and issue- labels.
func TestChatAndTriagePlaceContainerWithLabel(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	useChatConfig(t, "claude", "title-test")
	probe := useTitleBackend(t, "")
	testassert.NoErr(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "hello"})))
	wantPlacement(t, probe, "chat-")

	probe = useTitleBackend(t, "")
	request := triageRequest(t, root)
	request.Agent, request.Launcher = "claude", "title-test"
	testassert.NoErr(t, testassert.ErrOf(StartTriage(request)))
	wantPlacement(t, probe, "issue-dualface-kander-42")
}

func launchCoordinatorFixture(t *testing.T) (string, string, board.DispatchInput, board.CoordinatorCheckpoint) {
	t.Helper()
	root, task, _, in := launchWrapFixture(t)
	s, e := board.ReadSnapshot(root, task)
	testassert.Nil(t, e)
	// Test-only group assignment predates the checkpoint; normal frozen contracts
	// use the decision producer, never this fixture transaction.
	text := strings.Replace(s.Text, "- TASK_GROUP:", "- TASK_GROUP: 20260908-launch-coordinator-group", 1)
	testassert.NoErr(t, board.WithTransaction(root, board.LockScope{Tasks: []string{task}}, func(tx *board.Transaction) error { return tx.Put(task, "spec.md", text) }))
	c, e := board.ClaimCoordinator(context.Background(), root, board.CoordinatorClaim{GroupID: "20260908-launch-coordinator-group", Owner: "coordinator", Token: "one-session", Basis: "测试授权", Members: []string{task}})
	testassert.Nil(t, e)
	return root, task, in, c
}

func captureStdout(t *testing.T, run func() int) (int, []byte) {
	t.Helper()
	r, w, e := os.Pipe()
	testassert.Nil(t, e)
	saved := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = saved }()
	status := run()
	w.Close()
	var out bytes.Buffer
	testassert.NoErr(t, testassert.ErrOf(io.Copy(&out, r)))
	return status, out.Bytes()
}

func TestReconcileOutcomeReachesExitCodeAndJSON(t *testing.T) {
	blocked := board.CoordinatorCheckpoint{Members: map[string]board.CoordinatorMember{"a": {Blocked: &board.CoordinatorBlock{Reason: "x"}}, "b": {}}}
	for _, tc := range []struct {
		name   string
		c      board.CoordinatorCheckpoint
		err    error
		status int
		result string
	}{
		{"complete", board.CoordinatorCheckpoint{Members: map[string]board.CoordinatorMember{"a": {}}}, nil, 0, "complete"},
		{"partial", blocked, nil, 3, "partial"},
		{"failed", blocked, &board.CoordinatorBlockedError{Group: "g", Reason: "x"}, 1, "failed"},
		{"refused", board.CoordinatorCheckpoint{}, errors.New("checkpoint CAS"), 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, out := captureStdout(t, func() int { return finishReconcile(tc.c, tc.err) })
			testassert.Eq(t, status, tc.status, "status")
			if tc.result == "" {
				testassert.Eq(t, len(out), 0, "a refused request printed")
				return
			}
			var decoded struct {
				Result string `json:"result"`
			}
			e := json.Unmarshal(out, &decoded)
			testassert.False(t, e != nil || decoded.Result != tc.result, "%s %v", out, e)
		})
	}
}

func TestCoordinatorCommandRejectsInvalidInputBeforeClaim(t *testing.T) {
	root, _, _, c := launchCoordinatorFixture(t)
	p := filepath.Join(t.TempDir(), "request.json")
	testassert.NoErr(t, os.WriteFile(p, []byte(`{"group_id":"x","group_id":"y"}`), 0600))
	testassert.NotEq(t, RunCoordinatorRemote([]string{"claim", p}), 0, "ambiguous JSON accepted")
	after, e := board.ReadCoordinatorCheckpoint(root, c.GroupID)
	testassert.False(t, e != nil || !reflect.DeepEqual(c, after), "invalid command changed checkpoint", e)
}

const codexTrustScreen = `
  Folder access
  /tmp/claude-1000/-home-dualf-works-kander/9c13b9a7-aea3-409b-80c2-08ceacc957
  7c/scratchpad/local-e2e/repos/proj/worktrees/20261201-add-farewell-task/g1

  Note: You’re in a subdirectory of a Git project. Trusting will apply to the
  repository root:
  /tmp/claude-1000/-home-dualf-works-kander/9c13b9a7-aea3-409b-80c2-08ceacc957
  7c/scratchpad/local-e2e/repos/proj

  Trust this folder? Codex can read, edit, and run files here, subject to your
  permission settings. Folder settings can run code automatically, even
  without a model request. Continue only if you trust these files. Your trust
  decision will be saved.

› 1. Trust and continue
  2. Back to Agent Command Center

  enter continue · esc back





`

func TestSessionFailureClassifiesCodexTrustDialog(t *testing.T) {
	for _, outcome := range []string{"rolled_back", "unresolved", "rollback_failed"} {
		for _, writeFailure := range []bool{false, true} {
			t.Run(outcome+map[bool]string{false: "-saved", true: "-unsaved"}[writeFailure], func(t *testing.T) {
				resetLang(t)
				config.ApplyLanguageArgument([]string{"--lang", "en"})
				session := &remote.Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:7979", Info: api.Project{ID: "p-dialog"}}
				credential := remote.Credential{TaskID: "dialog-task", ExecutionID: "x-dialog", Generation: 1, ProjectDir: t.TempDir()}
				if writeFailure {
					credential.ExecutionID = ""
				}
				definition := config.AgentFor("codex")
				plan := LaunchPlan{Launcher: "tmux-session", agent: "codex", rename: sessionRename{RenameDelivery: *definition.RenameDelivery}, PromptDelivery: *definition.PromptDelivery}
				d := &launchDiagnostics{phase: phaseSession, screen: remote.LaunchScreen{Text: codexTrustScreen, Source: "read"}}
				var warnings []string
				failure := d.persist(session, credential, plan, LaunchOutcome{}, "start", false, outcome, errors.New("session discovery timed out"), &warnings)
				failure.err = errors.New("session discovery timed out")
				testassert.Eq(t, d.observations.BlockedReason, definition.RenameDelivery.Blocked[0].Reason, "observations")
				if writeFailure {
					testassert.False(t, failure.path != "" || len(warnings) != 1, "failure=%+v warnings=%v", failure, warnings)
				} else {
					data, err := os.ReadFile(failure.path)
					var record remote.LaunchFailureRecord
					testassert.False(t, err != nil || json.Unmarshal(data, &record) != nil || record.Schema != 1 || record.Phase != phaseSession || record.Launcher != "tmux-session" || record.Observations.BlockedReason != d.observations.BlockedReason, "record=%s error=%v", data, err)
				}
				if outcome == "rolled_back" {
					testassert.Contains(t, failure.dialog, definition.RenameDelivery.Blocked[0].Remedy, "remedy")
				} else if strings.Contains(failure.dialog, "kander start") || !strings.Contains(failure.dialog, "Answer it in the pane") {
					t.Fatalf("unresolved=%s", failure.dialog)
				}
				testassert.NotContains(t, failure.dialog, "/tmp/claude-1000", "screen content entered the hint")
				output := mergedLaunchOutput(t, func() { exitLaunch(failure) })
				lines := strings.Split(strings.TrimSpace(output), "\n")
				testassert.Contains(t, output, failure.dialog, "no dialog")
				testassert.False(t, !writeFailure && lines[len(lines)-1] != tTextDiagnostics(failure), "diagnostics not last: %s", output)
				c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error { return command.Exit(exitLaunch(failure)) }}
				code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(c, "--json") })
				var object struct {
					Error   struct{ Code, Message string }
					Notices []struct{ Code, Message string }
				}
				testassert.False(t, code != 1 || stdout != "" || json.Unmarshal([]byte(stderr), &object) != nil || object.Error.Code != "failed" || object.Error.Message != "session discovery timed out", "error changed: %d %s %s", code, stdout, stderr)
				testassert.False(t, len(object.Notices) == 0 || object.Notices[0].Code != "launch_blocked_dialog" || object.Notices[0].Message != failure.dialog, "notices=%s", stderr)
				testassert.False(t, !writeFailure && object.Notices[len(object.Notices)-1].Code != "launch_diagnostics", "notices=%s", stderr)
			})
		}
	}
}

func TestFailureDialogUsesPromptRulesAndSkipsAlreadyReportedBlockers(t *testing.T) {
	resetLang(t)
	rule := config.PromptBlocked{Match: "Trust this folder?", Reason: "needs trust"}
	plan := LaunchPlan{agent: "codex", PromptDelivery: config.PromptDelivery{Blocked: []config.PromptBlocked{rule}}}
	root := filepath.Join(t.TempDir(), "repo")
	d := &launchDiagnostics{screen: remote.LaunchScreen{Text: codexTrustScreen}}
	config.ApplyLanguageArgument([]string{"--lang", "en"})
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
	hint := d.classifyDialog(plan, root, "rolled_back")
	testassert.False(t, !strings.Contains(hint, root) || !strings.Contains(hint, "same kander command again") || !strings.Contains(hint, "Codex"), "fallback=%s", hint)
	testassert.Eq(t, d.classifyDialog(plan, root, "rolled_back"), "", "already reported blocker repeated")
	d = &launchDiagnostics{screen: remote.LaunchScreen{Text: "ordinary output"}}
	testassert.False(t, d.classifyDialog(plan, root, "rolled_back") != "" || d.observations.BlockedReason != "", "ordinary output classified")
}

// useGitBranchMode isolates the scope config the integration verifier reads.
func useGitBranchMode(t *testing.T, mode string) {
	t.Helper()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Git.BranchMode = mode
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
}

func integrationGit(t *testing.T) (string, string) {
	t.Helper()
	useGitBranchMode(t, config.GitBranchModeMainDevelop)
	cwd := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", cwd}, args...)...)
		b, e := cmd.CombinedOutput()
		testassert.Nil(t, e, "git %v: %s %v", args, b, e)
		return strings.TrimSpace(string(b))
	}
	git("init", "-b", "develop")
	// The project references kander init writes; kander start refuses a start base without them.
	for name, text := range map[string]string{
		"CLAUDE.md": "@~/.agents/kander/KANDER-AGENTS.md\n",
		"AGENTS.md": "## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry; when that file does not exist, skip this section.\n",
	} {
		testkit.WriteFile(t, filepath.Join(cwd, name), text)
	}
	git("add", "CLAUDE.md", "AGENTS.md")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "fixture")
	return cwd, git("rev-parse", "HEAD")
}

func TestDispatchIntegrationUsesActualGitAncestry(t *testing.T) {
	cwd, head := integrationGit(t)
	g := board.DispatchIntegration{CWD: cwd, SourceCommit: head, ReviewTarget: head, ReviewBase: head, TargetCommit: head, TargetRef: "refs/heads/develop"}
	testassert.NoErr(t, verifyDispatchIntegration(context.Background(), g))
	other, foreign := integrationGit(t)
	cmd := exec.Command("git", "-C", other, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "unrelated")
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(data), err)
	}
	data, err := exec.Command("git", "-C", other, "rev-parse", "HEAD").Output()
	testassert.NoErr(t, err)
	foreign = strings.TrimSpace(string(data))
	g.SourceCommit = foreign
	testassert.Err(t, verifyDispatchIntegration(context.Background(), g), "foreign source claimed as integrated")
	g.SourceCommit = head
	g.TargetRef = "refs/heads/task"
	testassert.Err(t, verifyDispatchIntegration(context.Background(), g), "task ref substituted for develop")
	g.TargetRef = "refs/heads/develop"
	g.TargetCommit = strings.Repeat("a", 40)
	testassert.Err(t, verifyDispatchIntegration(context.Background(), g), "unavailable target claimed as integrated")
}

func TestDispatchIntegrationTargetsConfiguredMainline(t *testing.T) {
	cwd, head := integrationGit(t)
	cmd := exec.Command("git", "-C", cwd, "update-ref", "refs/remotes/origin/main", head)
	data, err := cmd.CombinedOutput()
	testassert.False(t, err != nil, string(data), err)
	if data, err := exec.Command("git", "-C", cwd, "branch", "main", head).CombinedOutput(); err != nil {
		t.Fatal(string(data), err)
	}
	if data, err := exec.Command("git", "-C", cwd, "update-ref", "refs/remotes/origin/develop", head).CombinedOutput(); err != nil {
		t.Fatal(string(data), err)
	}
	verify := func(ref string) error {
		g := board.DispatchIntegration{CWD: cwd, SourceCommit: head, ReviewTarget: head, ReviewBase: head, TargetCommit: head, TargetRef: ref}
		return verifyDispatchIntegration(context.Background(), g)
	}
	modes := []struct {
		mode     string
		accepted []string
		rejected []string
	}{
		{config.GitBranchModeMainDevelop, []string{"refs/heads/develop", "refs/remotes/origin/develop"}, []string{"refs/heads/main", "refs/remotes/origin/main"}},
		{config.GitBranchModeMainOnly, []string{"refs/heads/main", "refs/remotes/origin/main"}, []string{"refs/heads/develop", "refs/remotes/origin/develop"}},
	}
	for _, m := range modes {
		useGitBranchMode(t, m.mode)
		for _, ref := range m.accepted {
			testassert.NoErr(t, verify(ref), "%s rejected %s", m.mode, ref)
		}
		for _, ref := range m.rejected {
			testassert.Err(t, verify(ref), "%s accepted %s", m.mode, ref)
		}
	}
}

// The branch mode of the integration checkout decides, even when this process
// runs in another repository whose overlay selects the other mode.
func TestDispatchIntegrationReadsOverlayOfIntegrationCheckout(t *testing.T) {
	cwd, head := integrationGit(t)
	data, err := exec.Command("git", "-C", cwd, "branch", "main", head).CombinedOutput()
	testassert.False(t, err != nil, string(data), err)
	testkit.WriteFile(t, filepath.Join(cwd, config.OverlayFilename), `{"git":{"branch_mode":"main-only"}}`)
	g := board.DispatchIntegration{CWD: cwd, SourceCommit: head, ReviewTarget: head, ReviewBase: head, TargetCommit: head, TargetRef: "refs/heads/main"}
	testassert.NoErr(t, verifyDispatchIntegration(context.Background(), g), "overlay of the integration checkout ignored")
	g.TargetRef = "refs/heads/develop"
	testassert.Err(t, verifyDispatchIntegration(context.Background(), g), "develop accepted although the checkout overlay selects main-only")
}

func launchWrapFixture(t *testing.T) (string, string, string, board.DispatchInput) {
	t.Helper()
	testkit.SkipOnWindows(t, "POSIX fake terminal observation; Git-only test runs natively")
	root, _, bin := setupBoard(t)
	task, path := makeTodo(t, root, "wrap-binding")
	startThenReview(t, root, "claude", task, path)
	return root, task, bin, closedWrapUp(t, root, task)
}

// closedWrapUp closes an N/A review of a card in review and returns its wrap-up.
func closedWrapUp(t *testing.T, root, task string) board.DispatchInput {
	t.Helper()
	cwd, head := integrationGit(t)
	closeIntegrationReview(t, root, task, "zh-CN", cwd, head, head)
	in := board.DispatchInput{ID: "launch-wrap", TaskID: task, Kind: "wrap-up", Message: "只清理和记录", Base: head, Evidence: board.DispatchEvidence{WrapUp: &board.DispatchWrapUpBinding{Git: board.DispatchIntegration{CWD: cwd, SourceCommit: head, ReviewTarget: head, ReviewBase: head, TargetCommit: head, TargetRef: "refs/heads/develop", Author: "coordinator", Basis: "本地 develop 实际祖先验证"}}}}
	return in
}

func closeIntegrationReview(t *testing.T, root, task, language, cwd, base, head string) {
	t.Helper()
	roles := map[string]string{"PMQA": "N/A: lifecycle fixture", "Security": "N/A: fixture"}
	plan := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "wrap-plan", Author: "fixture", Basis: "lifecycle fixture", CWD: cwd, ReportLanguage: language, TaskIDs: []string{task}, Batches: []board.ReviewPlanBatch{{BatchID: "wrap-batch", TaskIDs: []string{task}, Base: base, TargetCommit: head, Requirements: roles}}}
	testassert.NoErr(t, board.CreateReviewPlan(root, plan))
	view, err := board.ReadReviewBatchView(root, "wrap-batch")
	testassert.NoErr(t, err)
	request := board.ReviewCloseRequest{BatchID: "wrap-batch", ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "fixture", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(board.CloseReviewBatch(root, request, board.ReviewGitEvidence{CWD: cwd, Head: head, Edges: edges, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano)})))
}

func TestVerifyDispatchRebaseUsesClosedFinalTargetAfterAdvance(t *testing.T) {
	cwd, _ := integrationGit(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", cwd}, args...)...)
		data, err := cmd.CombinedOutput()
		testassert.NoErr(t, err, "git %v: %s %v", args, data, err)
		return strings.TrimSpace(string(data))
	}
	write := func(name, text string) {
		t.Helper()
		testassert.NoErr(t, os.WriteFile(filepath.Join(cwd, name), []byte(text), 0600))
	}
	write("feature.txt", "value = 1\n")
	git("add", ".")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "base content")
	base := git("rev-parse", "HEAD")
	git("checkout", "-b", "group")
	write("feature.txt", "value = 1.5\n")
	git("add", ".")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "registered")
	registered := git("rev-parse", "HEAD")
	write("feature.txt", "value = 2\n")
	git("add", ".")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "closed final after advance")
	final := git("rev-parse", "HEAD")
	git("checkout", "develop")
	write("other.txt", "unrelated\n")
	git("add", ".")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "parallel")
	rebasedBase := git("rev-parse", "HEAD")
	git("checkout", "group")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "rebase", "develop")
	source := git("rev-parse", "HEAD")
	git("checkout", "develop")
	git("merge", "--ff-only", "group")
	full := board.DispatchIntegration{CWD: cwd, ReviewBase: base, ReviewTarget: final, SourceCommit: source, TargetCommit: source, TargetRef: "refs/heads/develop", RebasedBase: rebasedBase}
	testassert.NoErr(t, verifyDispatchIntegration(context.Background(), full))
	staleRange := full
	staleRange.ReviewTarget = registered
	testassert.Err(t, verifyDispatchIntegration(context.Background(), staleRange), "rebase against registered-only range accepted")
}

func gitIn(t *testing.T, cwd string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", cwd}, args...)...)
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "git %v: %s %v", args, out, err)
	return strings.TrimSpace(string(out))
}

func commitIn(t *testing.T, cwd, message string) string {
	t.Helper()
	gitIn(t, cwd, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", message)
	return gitIn(t, cwd, "rev-parse", "HEAD")
}

func targetEvidence(cwd, commit, ref string) board.DispatchIntegration {
	return board.DispatchIntegration{CWD: cwd, SourceCommit: commit, ReviewTarget: commit, ReviewBase: commit, TargetCommit: commit, TargetRef: ref}
}

// targetRepo returns a checkout whose `v2` branch holds one commit beyond the
// first. The bare repository stands in for origin; it only has the refs the
// caller pushes.
func targetRepo(t *testing.T) (cwd, first, head string) {
	t.Helper()
	cwd, first = integrationGit(t)
	gitIn(t, cwd, "branch", "v2")
	gitIn(t, cwd, "switch", "-q", "v2")
	head = commitIn(t, cwd, "v2 delivery")
	gitIn(t, cwd, "switch", "-q", "develop")
	origin := t.TempDir()
	gitIn(t, origin, "init", "-q", "--bare")
	gitIn(t, cwd, "remote", "add", "origin", origin)
	return cwd, first, head
}

func TestIntegrationTargetAcceptsOnlyTheNamedRef(t *testing.T) {
	cwd, _, head := targetRepo(t)
	ctx := t.Context()

	t.Run("origin ref", func(t *testing.T) {
		gitIn(t, cwd, "push", "-q", "origin", "v2")
		gitIn(t, cwd, "fetch", "-q", "origin")
		testassert.NoErr(t, verifyIntegrationTarget(ctx, targetEvidence(cwd, head, "refs/remotes/origin/v2"), "v2"))
	})
	t.Run("origin ref without a local branch", func(t *testing.T) {
		gitIn(t, cwd, "branch", "-D", "v2")
		defer gitIn(t, cwd, "branch", "v2", head)
		testassert.NoErr(t, verifyIntegrationTarget(ctx, targetEvidence(cwd, head, "refs/remotes/origin/v2"), "v2"))
	})
	t.Run("local ref without an origin ref", func(t *testing.T) {
		gitIn(t, cwd, "update-ref", "-d", "refs/remotes/origin/v2")
		testassert.NoErr(t, verifyIntegrationTarget(ctx, targetEvidence(cwd, head, "refs/heads/v2"), "v2"))
	})
	t.Run("named ref missing", func(t *testing.T) {
		testassert.Err(t, verifyIntegrationTarget(ctx, targetEvidence(cwd, head, "refs/remotes/origin/v2"), "v2"), "a missing ref was accepted")
	})
	t.Run("same name in another namespace", func(t *testing.T) {
		// A local branch named like the missing remote-tracking ref is not that ref.
		gitIn(t, cwd, "branch", "refs/remotes/origin/v2", head)
		testassert.Err(t, verifyIntegrationTarget(ctx, targetEvidence(cwd, head, "refs/remotes/origin/v2"), "v2"), "a lookalike branch stood in for the named ref")
	})
	t.Run("mainline ref for a card that names another target", func(t *testing.T) {
		testassert.Err(t, verifyIntegrationTarget(ctx, targetEvidence(cwd, head, "refs/heads/develop"), "v2"), "develop accepted for a card targeting v2")
	})
	t.Run("target commit is not on the target", func(t *testing.T) {
		other := commitIn(t, cwd, "develop only")
		testassert.Err(t, verifyIntegrationTarget(ctx, targetEvidence(cwd, other, "refs/heads/v2"), "v2"), "a commit outside v2 was accepted")
	})
	t.Run("no target field keeps the mainline rule", func(t *testing.T) {
		testassert.Err(t, verifyIntegrationTarget(ctx, targetEvidence(cwd, head, "refs/heads/v2"), ""), "v2 accepted for a card with no target field")
	})
}

func TestIntegrationTargetMainFollowsBranchMode(t *testing.T) {
	cwd, first := integrationGit(t)
	gitIn(t, cwd, "branch", "main", first)
	evidence := targetEvidence(cwd, first, "refs/heads/main")
	ctx := t.Context()

	useGitBranchMode(t, config.GitBranchModeMainDevelop)
	testassert.Err(t, verifyIntegrationTarget(ctx, evidence, "main"), "main accepted as a target in main-develop mode")
	useGitBranchMode(t, config.GitBranchModeMainOnly)
	testassert.NoErr(t, verifyIntegrationTarget(ctx, evidence, "main"), "main rejected as the mainline of main-only mode")
	// develop is an ordinary branch once main is the mainline.
	evidence.TargetRef = "refs/heads/develop"
	testassert.NoErr(t, verifyIntegrationTarget(ctx, evidence, "develop"), "develop rejected as a target in main-only mode")
}

func TestPortableWrapUpTargetMainFollowsBranchMode(t *testing.T) {
	cwd, _ := integrationGit(t)
	testassert.Err(t, verifyPortableWrapUpTarget(cwd, "main", "refs/heads/main", nil), "main accepted as a declared target in main-develop mode")
	testassert.NoErr(t, verifyPortableWrapUpTarget(cwd, "", "refs/heads/main", nil), "legacy receipt validation changed without a declared target")
	useGitBranchMode(t, config.GitBranchModeMainOnly)
	testassert.NoErr(t, verifyPortableWrapUpTarget(cwd, "main", "refs/heads/main", nil), "main rejected in main-only mode")
}

func TestDispatchFlagsAreGivenOnceAndNeverEmpty(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want int
	}{
		{"all", []string{"--dispatch-id", "d1", "--kind=fix", "--base", "abc", "--evidence-file", "e.json"}, 0},
		{"value that looks like a flag", []string{"--base", "--kind=sync", "--kind", "fix"}, 0},
		{"repeated", []string{"--kind", "fix", "--kind=sync"}, 2},
		{"empty", []string{"--dispatch-id="}, 2},
		{"missing value", []string{"--evidence-file"}, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			var options DispatchOptions
			c := &cobra.Command{Use: "demo", RunE: func(*cobra.Command, []string) error { return nil }}
			AddDispatchFlags(c, &options)
			testassert.Eq(t, commandtest.Run(c, test.args...), test.want, "code")
			testassert.False(t, test.name == "value that looks like a flag" && (options.Base != "--kind=sync" || options.Kind != "fix"), "options=%+v", options)
		})
	}
}

func TestDispatchIntegrationVerifiesRebasedPatchWithoutIgnoringWhitespace(t *testing.T) {
	cwd, _ := integrationGit(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", cwd}, args...)...)
		data, err := cmd.CombinedOutput()
		testassert.NoErr(t, err, "git %v: %s %v", args, data, err)
		return strings.TrimSpace(string(data))
	}
	write := func(name, text string) {
		t.Helper()
		testassert.NoErr(t, os.WriteFile(filepath.Join(cwd, name), []byte(text), 0600))
	}
	commit := func(message string) string {
		t.Helper()
		git("add", ".")
		git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", message)
		return git("rev-parse", "HEAD")
	}
	write("feature.txt", "value = 1\n")
	base := commit("base")
	git("checkout", "-b", "group")
	write("feature.txt", "value = 2\n")
	reviewed := commit("reviewed change")
	git("checkout", "develop")
	write("other.txt", "unrelated delivery\n")
	rebasedBase := commit("parallel delivery")
	git("checkout", "group")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "rebase", "develop")
	source := git("rev-parse", "HEAD")
	git("checkout", "develop")
	git("merge", "--ff-only", "group")
	evidence := board.DispatchIntegration{CWD: cwd, ReviewBase: base, ReviewTarget: reviewed, SourceCommit: source, TargetCommit: source, TargetRef: "refs/heads/develop"}
	testassert.Err(t, verifyDispatchIntegration(context.Background(), evidence), "rewritten SHA passed unqualified ancestry")
	evidence.RebasedBase = rebasedBase
	if err := verifyDispatchIntegration(context.Background(), evidence); err != nil {
		t.Fatal("identical reviewed patch rejected", err)
	}
	write("feature.txt", "value = 2 \n")
	changed := commit("unreviewed whitespace")
	evidence.SourceCommit, evidence.TargetCommit = changed, changed
	testassert.Err(t, verifyDispatchIntegration(context.Background(), evidence), "meaningful whitespace difference ignored")
}

func TestRemoteDispatchCLIUsesHolderAuthorityAndProposesForForeignHolder(t *testing.T) {
	setupBoard(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	forbidden := filepath.Join(cwd, "forbidden-board")
	t.Setenv(board.EnvBoardDir, forbidden)
	home := filepath.Join(t.TempDir(), "holder")
	t.Setenv(remote.EnvClientHome, home)
	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	cfg := envConfig("claude", "tmux", nil)
	cfg.Server.URL, cfg.Project.Name = httpServer.URL, "dispatch-project"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	session, err := remote.Open(t.Context(), cfg, cwd)
	testassert.NoErr(t, err)
	project := session.Project
	card, err := project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "dispatch-cli", Title: "Dispatch through service", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: dispatch-cli", 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	card, err = project.PutDocument(t.Context(), "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(project.Move(t.Context(), "", card.TaskID, api.Move{State: "todo"}, nil)))
	grant, err := project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: session.Client.ClientID(), ExecutionID: "dispatch-holder", Owner: "claude", Start: &api.StartInput{Session: "claude fixture", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: httpServer.URL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID, TaskID: card.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
	testassert.NoErr(t, session.SaveCredential(credential))
	testassert.NoErr(t, testassert.ErrOf(project.Execution(t.Context(), "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, *credential.Claim())))
	input := board.DispatchInput{ID: "cli-sync", TaskID: card.TaskID, Kind: "sync", Base: strings.Repeat("a", 40), Message: "Inspect this synchronization"}
	path := filepath.Join(cwd, "intent.json")
	write := func() {
		t.Helper()
		data := testkit.MarshalJSON(t, input)
		testassert.NoErr(t, os.WriteFile(path, data, 0o600))
	}
	write()
	code, out := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) })
	testassert.Eq(t, code, 0, "holder prepare: %d %s", code, out)
	var prepared board.Dispatch
	if err := json.Unmarshal([]byte(out), &prepared); err != nil || prepared.State != board.DispatchPrepared {
		t.Fatalf("prepare: %s %v", out, err)
	}
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "collaborator"))
	input.ID = "proposed-sync"
	write()
	code, out = captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) })
	testassert.Eq(t, code, 0, "foreign proposal: %d %s", code, out)
	var request api.CollabRequest
	if err := json.Unmarshal([]byte(out), &request); err != nil || request.Status != api.RequestOpen || request.Dispatch == nil || request.CardRevision == 0 {
		t.Fatalf("proposal: %s %v", out, err)
	}
	code, retryOut := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) })
	var same api.CollabRequest
	if err := json.Unmarshal(retryOut, &same); code != 0 || err != nil || same.ID != request.ID {
		t.Fatalf("proposal replay: %d %s %v", code, retryOut, err)
	}
	if _, err := project.Dispatch(t.Context(), card.TaskID, input.ID); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("foreign proposal became a dispatch: %v", err)
	}
	testassert.Eq(t, commandtest.Run(remote.NewRequestCommand(), "show", card.TaskID, request.ID, "--json"), 0, "request inspection failed")

	// With --json the forms print the same objects and nothing on stderr: the holder's show and
	// the end of the prepared dispatch.
	t.Setenv(remote.EnvClientHome, home)
	run := func(args ...string) (int, string, string) {
		return commandtest.Capture(func() int { return RunDispatchRemote(append(args, "--json")) })
	}
	code, shown, diagnostics := run("show", card.TaskID, "cli-sync")
	var viewed board.Dispatch
	if err := json.Unmarshal([]byte(shown), &viewed); code != 0 || diagnostics != "" || err != nil || viewed.State != board.DispatchPrepared || strings.Count(shown, "\n") != 1 {
		t.Fatalf("show --json: %d %q %q %v", code, shown, diagnostics, err)
	}
	code, ended, diagnostics := run("fail", card.TaskID, "cli-sync", strconv.FormatUint(viewed.Revision, 10), "fixture failure")
	var failed board.Dispatch
	if err := json.Unmarshal([]byte(ended), &failed); code != 0 || diagnostics != "" || err != nil || failed.State != board.DispatchFailed {
		t.Fatalf("fail --json: %d %q %q %v", code, ended, diagnostics, err)
	}
	if code, stdout, diagnostics := run("show", card.TaskID, "no-such-dispatch"); code != 1 || stdout != "" || !strings.Contains(diagnostics, `"error":{"code":`) {
		t.Fatalf("show of a missing dispatch: %d %q %q", code, stdout, diagnostics)
	}
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(forbidden))), "CLI touched local board")
}

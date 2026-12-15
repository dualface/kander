package launch

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// sealedGroupMemberFixture creates a group member in review/ with a closed,
// sealed all-N/A review plan. When launcherStarted is true, the card holds a
// launcher-started active execution (with SESSION and WINDOW); otherwise it
// holds a launcherless active self-claim (empty SESSION and WINDOW).
func sealedGroupMemberFixture(t *testing.T, slug string, launcherStarted bool) (*unresumableFixture, remote.Credential, string, string) {
	t.Helper()
	f := newUnresumableFixture(t, slug)
	f.useGroupMember(t, slug+"-member")
	var start *api.StartInput
	if launcherStarted {
		start = &api.StartInput{Session: "claude sess-sealed", Window: "tmux:$9:@1:%1"}
	}
	cred := f.claim(t, start)
	if launcherStarted {
		f.execution(t, cred, api.ExecutionConfirm)
	}
	proof := client.Claim{Token: cred.Token, Generation: cred.Generation}
	shown, err := f.session.Project.Show(t.Context(), f.card.TaskID)
	testassert.NoErr(t, err)
	text := strings.Replace(shown.Text, "- TASK_BRANCH:", "- TASK_BRANCH: feat/"+slug, 1)
	testassert.NoErr(t, testassert.ErrOf(f.session.Project.PutDocument(t.Context(), "", f.card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: shown.Revision}, &proof)))
	testassert.NoErr(t, testassert.ErrOf(f.session.Project.Move(t.Context(), "", f.card.TaskID, api.Move{State: "review"}, &proof)))
	base, target := strings.Repeat("a", 40), strings.Repeat("b", 40)
	planID, batchID := slug+"-plan", slug+"-batch"
	plan := board.ReviewPlan{
		Schema: 1, Sealed: true, PlanID: planID, Author: "claude", Basis: "sealed boundary fixture",
		CWD: "project:" + f.session.Info.ID, ReportLanguage: "en", TaskIDs: []string{f.card.TaskID},
		PolicyRevision: f.session.PolicyRevision(),
		Batches: []board.ReviewPlanBatch{{
			BatchID: batchID, TaskIDs: []string{f.card.TaskID}, Base: base, TargetCommit: target,
			Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"},
		}},
	}
	testassert.NoErr(t, testassert.ErrOf(f.session.Project.ReviewPlan(t.Context(), "", plan, &proof)))
	raw, err := f.session.Project.ReviewAggregate(t.Context(), "", batchID, &proof)
	testassert.NoErr(t, err)
	view := testkit.UnmarshalJSON[board.ReviewBatchView](t, raw)
	closeReq := board.ReviewCloseRequest{
		BatchID: batchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "claude",
		Roles: map[string]board.ReviewRoleConclusion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, closeReq)
	testassert.NoErr(t, err)
	evidence := board.ReviewGitEvidence{
		CWD: "project:" + f.session.Info.ID, Head: target,
		VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges,
	}
	testassert.NoErr(t, testassert.ErrOf(f.session.Project.ReviewClose(t.Context(), "", map[string]any{"request": closeReq, "evidence": evidence}, &proof)))
	return f, cred, planID, batchID
}

// TestSealedPlanGroupMemberHandoffBoundary exercises the actual CLI commands on
// a sealed review plan to distinguish:
//  1. A launcher-started group member whose stopped execution can be released,
//     reclaimed into a new execution cycle, rebound, and extended with a cycle
//     batch while preserving delivery intent.
//  2. A launcherless active self-claimed group member, which has no declared-stop
//     release command under rules/snippets/failure-recovery.md: release and
//     reclaim are refused, archive without explicit user cancellation decision is
//     refused, and only an explicit user-authorized archive from the holding
//     execution can exclude the card (changing its outcome to cancelled rather
//     than borrowing archive authorization for delivery).
func TestSealedPlanGroupMemberHandoffBoundary(t *testing.T) {
	t.Run("launcher_started_member_can_release_reclaim_and_append_cycle_batch", func(t *testing.T) {
		f, cred, planID, batchID := sealedGroupMemberFixture(t, "sealed-launcher", true)
		stubProbe(t, observedAs("stopped", false))

		// 1. Holding host releases the confirmed-stopped launcher execution.
		code, stdout, stderr := f.resume("--release", "--decision", reclaimDecision)
		testassert.Eq(t, code, 0, "launcher release: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
		claim := claimOf(t, f.session, f.card.TaskID)
		testassert.False(t, claim.Status != api.ClaimLost, "claim after release = %q, want lost", claim.Status)

		// 2. A process with a fresh execution ID reclaims the review card into a new cycle.
		t.Setenv(remote.EnvExecutionID, remote.NewExecutionID())
		code, stdout, stderr = commandtest.Capture(func() int {
			return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "working", "--owner", "codex", "--decision", reclaimDecision)
		})
		testassert.Eq(t, code, 0, "reclaim after release: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
		afterReclaim, err := f.session.Project.Show(t.Context(), f.card.TaskID)
		testassert.NoErr(t, err)
		testassert.False(t, afterReclaim.State != "working" || afterReclaim.Claim == nil || afterReclaim.Claim.Generation != cred.Generation+1, "unexpected state after reclaim: %+v", afterReclaim)

		// 3. Rebind cycles and append a cycle batch on the sealed plan using the new holder credential.
		newCred, found, err := f.session.Credential(f.card.TaskID)
		testassert.False(t, err != nil || !found, "missing reclaimed credential: found=%t err=%v", found, err)
		newProof := client.Claim{Token: newCred.Token, Generation: newCred.Generation}
		rawProg, err := f.session.Project.ReviewProgress(t.Context(), f.card.TaskID)
		testassert.NoErr(t, err)
		progress := testkit.UnmarshalJSON[board.ReviewProgress](t, rawProg)
		testassert.False(t, len(progress.RebindCycles) != 1 || progress.RebindCycles[f.card.TaskID] == "", "expected rebind_cycles after reclaim, got %+v", progress)
		rawPlan, err := f.session.Project.ReviewResource(t.Context(), "plans", planID)
		testassert.NoErr(t, err)
		storedPlan := testkit.UnmarshalJSON[board.ReviewPlan](t, rawPlan)
		testassert.NoErr(t, testassert.ErrOf(f.session.Project.ReviewAction(t.Context(), "", "extend-plan", board.ReviewPlanExtension{PlanID: planID, ExpectedRevision: storedPlan.Revision, RebindCycles: progress.RebindCycles, Author: "codex", Basis: "rebind after launcher reclaim"}, &newProof)), "rebind_cycles failed")
		rawPlan, err = f.session.Project.ReviewResource(t.Context(), "plans", planID)
		testassert.NoErr(t, err)
		testassert.NoErr(t, json.Unmarshal(rawPlan, &storedPlan))
		cycleBatch := board.ReviewPlanBatch{
			BatchID: "sealed-launcher-cycle-2", PreviousBatchID: batchID,
			TaskIDs: []string{f.card.TaskID}, Base: strings.Repeat("b", 40), TargetCommit: strings.Repeat("c", 40),
			Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"},
		}
		testassert.NoErr(t, testassert.ErrOf(f.session.Project.ReviewAction(t.Context(), "", "extend-plan", board.ReviewPlanExtension{PlanID: planID, ExpectedRevision: storedPlan.Revision, PolicyRevision: f.session.PolicyRevision(), Batch: &cycleBatch, Author: "codex", Basis: "append cycle batch on sealed plan"}, &newProof)), "append cycle batch on sealed plan failed")
	})

	t.Run("launcherless_active_group_member_cannot_release_reclaim_or_borrow_archive", func(t *testing.T) {
		f, cred, _, _ := sealedGroupMemberFixture(t, "sealed-launcherless", false)
		stubProbe(t, observedAs("unknown", false))

		// 1. Declared-stop release is unavailable for a launcherless group member.
		f.refusedRelease(t, config.Text("remote.restart_needs_stopped"))
		claim := claimOf(t, f.session, f.card.TaskID)
		testassert.False(t, claim.Status != api.ClaimActive, "claim changed after refused release: %+v", claim)

		// 2. Reclaiming from another execution ID while active is refused with lease_active.
		otherExec := remote.NewExecutionID()
		t.Setenv(remote.EnvExecutionID, otherExec)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "working", "--owner", "codex", "--decision", reclaimDecision)
		})
		testassert.False(t, code == 0 || !strings.Contains(stderr, config.Text("remote.error_lease_active")), "reclaim on active launcherless group member: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)

		// 3. Archive cannot be borrowed without an explicit user cancellation decision and reason.
		t.Setenv(remote.EnvExecutionID, cred.ExecutionID)
		code, stdout, stderr = commandtest.Capture(func() int {
			return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "archived", "--result", "cancelled")
		})
		testassert.NotEq(t, code, 0, "archive succeeded without explicit reason and decision:\nstdout=%s\nstderr=%s", stdout, stderr)
		if card, err := f.session.Project.Show(t.Context(), f.card.TaskID); err != nil || card.State != "review" {
			t.Fatalf("card moved after refused archive: %+v %v", card, err)
		}

		// 4. Only an explicit user-authorized archive from the holding execution succeeds,
		//    and it records RESULT: cancelled with an exclusion (never delivery).
		code, stdout, stderr = commandtest.Capture(func() int {
			return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "archived",
				"--result", "cancelled", "--reason", "user cancelled blocked launcherless member",
				"--decision", "user 2026-12-10: cancel and exclude member")
		})
		testassert.Eq(t, code, 0, "authorized archive by holder failed: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
		archived, err := f.session.Project.Show(t.Context(), f.card.TaskID)
		testassert.NoErr(t, err)
		testassert.False(t, archived.State != "archived" || !strings.Contains(archived.Text, "- RESULT: cancelled"), "unexpected archived card: %+v", archived)
		rawProg, err := f.session.Project.ReviewProgress(t.Context(), f.card.TaskID)
		testassert.NoErr(t, err)
		progress := testkit.UnmarshalJSON[board.ReviewProgress](t, rawProg)
		testassert.False(t, progress.Status != "excluded" || progress.Exclusion == nil || progress.Exclusion.Result != "cancelled", "expected cancelled exclusion after authorized archive, got %+v", progress)
	})
}

// The helpers below drive the session provider entry points the way the
// discovery tests set a launch up, so each test states only what it varies.

func mustSessionProvider(def *config.AgentSessionDefinition) sessionProvider {
	provider, err := sessionProviderFor(nil, "test", def)
	if err != nil {
		panic(err)
	}
	return provider
}

func fixedBudget(wait time.Duration) func(time.Duration) time.Duration {
	return func(time.Duration) time.Duration { return wait }
}

// sessionDiscoverSnapshot records the sessions before a launch.
func sessionDiscoverSnapshot(def *config.AgentSessionDefinition, task string, discover bool, program *process.AgentProgram, cwd string, budget func(time.Duration) time.Duration) (map[string]struct{}, error) {
	l := sessionLaunch{TaskID: task, CWD: cwd, Program: program, Definition: def, Budget: budget}
	return snapshotSessions(mustSessionProvider(def), l, discover)
}

// runSessionDiscoverHook finds the session a launch of def created.
func runSessionDiscoverHook(def *config.AgentSessionDefinition, task string, previous map[string]struct{}, start time.Time, program *process.AgentProgram, cwd string, budget func(time.Duration) time.Duration) (string, error) {
	l := sessionLaunch{TaskID: task, CWD: cwd, Start: start, Program: program, Definition: def, Budget: budget}
	return discoverLaunchSession(mustSessionProvider(def), l, previous)
}

// discoverNewAgentSession runs discovered-mode discovery with the given wait.
func discoverNewAgentSession(disc *config.SessionDiscovery, wait time.Duration, task string, previous map[string]struct{}, program *process.AgentProgram, cwd string) (string, error) {
	def := &config.AgentSessionDefinition{Mode: "discovered", Discovery: disc}
	return runSessionDiscoverHook(def, task, previous, time.Time{}, program, cwd, fixedBudget(wait))
}

// discoverNewCodexSession runs Codex rollout discovery with the given wait.
func discoverNewCodexSession(task string, start time.Time, cwd string, wait time.Duration) (string, error) {
	def := &config.AgentSessionDefinition{Mode: "hook:codex-rollout"}
	return runSessionDiscoverHook(def, task, nil, start, nil, cwd, fixedBudget(wait))
}

// discoverNewDroidSession runs Droid session discovery with the given wait.
func discoverNewDroidSession(previous map[string]struct{}, cwd string, wait time.Duration) (string, error) {
	def := &config.AgentSessionDefinition{Mode: "hook:droid-sessions"}
	return runSessionDiscoverHook(def, "task", previous, time.Time{}, nil, cwd, fixedBudget(wait))
}

// promptRecorder wraps the provider of one session mode and records the launch
// facts of every discovery scan it opens; the wrapped provider does the work.
type promptRecorder struct {
	sessionDiscoverer
	seen *[]sessionLaunch
}

func (r promptRecorder) Scan(l sessionLaunch, previous map[string]struct{}) (sessionScan, error) {
	*r.seen = append(*r.seen, l)
	return r.sessionDiscoverer.Scan(l, previous)
}

func recordDiscoveryLaunches(t *testing.T, mode string) *[]sessionLaunch {
	t.Helper()
	wrapped, ok := sessionProviders[mode].(sessionDiscoverer)
	testassert.True(t, ok, "%s is not a discovering provider", mode)
	var seen []sessionLaunch
	sessionProviders[mode] = promptRecorder{sessionDiscoverer: wrapped, seen: &seen}
	t.Cleanup(func() { sessionProviders[mode] = wrapped })
	return &seen
}

// stubNewDevinSession makes the second enumeration of a discovered-mode launch
// list one session that was not there before the launch.
func stubNewDevinSession(t *testing.T) {
	t.Helper()
	stubDiscovery(t, func(call int) []string {
		if call == 1 {
			return []string{"existing"}
		}
		return []string{"existing", "devin-new-session"}
	})
}

// requireDiscoveryPrompt checks that the one discovery of a launch saw the
// instruction the launch sent to the agent: it is in the terminal command.
func requireDiscoveryPrompt(t *testing.T, seen []sessionLaunch, command string) {
	t.Helper()
	testassert.Eq(t, len(seen), 1, "discovery scans")
	prompt := seen[0].Prompt
	testassert.False(t, !strings.Contains(prompt, "task file at ") || !strings.Contains(command, prompt), "prompt=%q, command=%q", prompt, command)
}

func TestLocalStartHandsTheInstructionToSessionDiscovery(t *testing.T) {
	skipOnWindows(t)
	root, _, _ := setupBoard(t)
	taskID, _ := makeTodo(t, root, "discovery-prompt")
	seen := recordDiscoveryLaunches(t, "discovered")
	stubNewDevinSession(t)
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "devin", "tmux", taskID) })))
	requireDiscoveryPrompt(t, *seen, lastCommand(t, root))
	testassert.Eq(t, (*seen)[0].TaskID, taskID, "task=%q", (*seen)[0].TaskID)
}

func TestRemoteStartHandsTheInstructionToSessionDiscovery(t *testing.T) {
	skipOnWindows(t)
	_, _, task, _, fakeRoot := remoteLifecycleFixture(t, "remote-discovery-prompt")
	seen := recordDiscoveryLaunches(t, "discovered")
	stubNewDevinSession(t)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("devin", "tmux", task.TaskID)))
	requireDiscoveryPrompt(t, *seen, lastCommand(t, fakeRoot))
}

func TestRemoteOrchestratorHandsTheInstructionToSessionDiscovery(t *testing.T) {
	skipOnWindows(t)
	_, _, task, _, fakeRoot := remoteLifecycleFixture(t, "orchestrate-discovery-prompt")
	seen := recordDiscoveryLaunches(t, "discovered")
	stubNewDevinSession(t)
	request := OrchestrateRequest{References: []string{task.TaskID}, Handover: "Run this confirmed plan once.", Agent: "devin", Launcher: "tmux"}
	testassert.NoErr(t, testassert.ErrOf(StartOrchestrator(request)))
	requireDiscoveryPrompt(t, *seen, lastCommand(t, fakeRoot))
}

func TestSessionName(t *testing.T) {
	for label, want := range map[string]string{
		"kb-v2-worker-投递协作请求时确认执行端已提交，不再把输入框草稿记为已送达":            "kb-v2-worker-投递协作请求时确认执行端已提交-不再把输入框草稿记为已送达",
		" --kb-中文。＠@ /\"'a\u0301\u202eb\t\n\u007fc ٣②　x.y_z-- ": "kb-中文-a\u0301bc-٣-x.y_z",
		"chat-20261127-013000": "chat-20261127-013000",
		"/\u202e\x00 -@":       "",
	} {
		got := sessionName(label)
		testassert.CheckFalse(t, got != want, "sessionName(%q) = %q, want %q", label, got, want)
	}
}

type renameTestBackend struct {
	terminal.Backend
	name          string
	programStatus bool
	agentIdentity bool
	screens       []string
	reads         int
	facts         terminal.PaneFacts
	command       string
	stopped       bool
	delivered     []string
	deliveryReads []int
	sendErr       error
}

func (b *renameTestBackend) Name() string                        { return b.name }
func (b *renameTestBackend) Executable() string                  { return os.Args[0] }
func (b *renameTestBackend) AutoDetect(func(string) string) bool { return false }
func (b *renameTestBackend) ParseAddress(string) (terminal.Address, bool) {
	return terminal.Address{}, false
}
func (b *renameTestBackend) Capabilities() terminal.Capabilities {
	return terminal.Capabilities{Container: true, ProgramStatus: b.programStatus, AgentIdentity: b.agentIdentity}
}
func (b *renameTestBackend) CreateContainer(terminal.Conn, terminal.Target, string, string) (terminal.Address, error) {
	return terminal.Address{Container: "window", Pane: "pane"}, nil
}
func (b *renameTestBackend) CloseContainer(context.Context, terminal.Conn, terminal.Address) error {
	b.stopped = true
	return nil
}
func (b *renameTestBackend) WaitReady(terminal.Conn, string, int) error { return nil }
func (b *renameTestBackend) RunCommand(_ terminal.Conn, _, _, command string, _ bool) error {
	b.command = command
	return nil
}
func (b *renameTestBackend) ReadOutput(context.Context, terminal.Conn, string) (string, error) {
	b.reads++
	return b.screens[min(b.reads, len(b.screens))-1], nil
}
func (b *renameTestBackend) PaneFacts(context.Context, terminal.Conn, string) (terminal.PaneFacts, error) {
	return b.facts, nil
}
func (b *renameTestBackend) DeliverText(_ context.Context, _ terminal.Conn, _ string, text string) error {
	b.delivered = append(b.delivered, text)
	b.deliveryReads = append(b.deliveryReads, b.reads)
	if strings.HasPrefix(text, "/rename ") {
		return b.sendErr
	}
	return nil
}

// Terminals of TestRenameLaunchDelivery: the default reports program status,
// identityTerminal reports a recognized agent, and plainTerminal reports
// neither.
const (
	identityTerminal = "identity"
	plainTerminal    = "plain"
)

func TestRenameLaunchDelivery(t *testing.T) {
	resetLang(t)
	const label = "kb-中文 @/Name_3.0"
	const rename = "/rename kb-中文-Name_3.0"
	const acknowledgement = "renamed kb-中文-Name_3.0"
	const prompt = "task instruction"
	const suggestion = "❯\u00a0Try \"fix lint errors\""
	const history = "❯ " + rename + "\n" + acknowledgement + "\nready"
	const beforeFixedScroll = "first\nsecond\nthird\nretained heading\nretained body\n" + history
	const beforeFixedScrollWithDrop = acknowledgement + "\nsecond\nthird\nretained heading\nretained body\n" + history
	const afterFixedScroll = "retained heading\nretained body\n" + history + "\n" + history
	for _, tc := range []struct {
		name          string
		command       string
		mode          string
		afterArgv     bool
		terminal      string
		unreported    bool
		paneAgent     string
		dialect       string
		busy          bool
		noComplete    bool
		completeMatch string
		screens       []string
		sendErr       error
		wantSends     []string
		wantCode      string
		wantWarning   string
		firstReadAt   int
	}{
		{name: "no-rename-argv", mode: "argv"},
		{name: "no-rename-pane", mode: "pane", screens: []string{"ready"}, wantSends: []string{prompt}},
		{name: "ready", command: "/rename {name}", screens: []string{"ready", "ready\n❯ " + rename + "\n" + acknowledgement}, wantSends: []string{rename, prompt}},
		{name: "composer-suggestion-is-not-a-draft", command: "/rename {name}", screens: []string{suggestion, suggestion + "\n" + acknowledgement}, wantSends: []string{rename, prompt}},
		{name: "working-status-timeout", command: "/rename {name}", busy: true, screens: []string{suggestion}, wantCode: "launch.pane_ready_timeout"},
		{name: "recognized-agent", command: "/rename {name}", terminal: identityTerminal, screens: []string{suggestion, suggestion + "\n" + acknowledgement}, wantSends: []string{rename, prompt}},
		{name: "recognized-other-agent-timeout", command: "/rename {name}", terminal: identityTerminal, paneAgent: "other", screens: []string{suggestion}, wantCode: "launch.pane_ready_timeout"},
		{name: "recognized-agent-working-timeout", command: "/rename {name}", terminal: identityTerminal, busy: true, screens: []string{suggestion}, wantCode: "launch.pane_ready_timeout"},
		{name: "no-agent-status-keeps-argv", command: "/rename {name}", terminal: plainTerminal, screens: []string{suggestion}, wantWarning: "launch.rename_no_status"},
		{name: "no-agent-status-pane-prompt", command: "/rename {name}", mode: "pane", terminal: plainTerminal, screens: []string{"ready"}, wantSends: []string{prompt}, wantWarning: "launch.rename_no_status"},
		{name: "unreported-agent-keeps-argv", command: "/rename {name}", unreported: true, screens: []string{suggestion}, wantWarning: "launch.rename_no_status"},
		{name: "unreported-agent-pane-ready-by-screen", command: "/rename {name}", mode: "pane", unreported: true, screens: []string{"ready"}, wantSends: []string{prompt}, wantWarning: "launch.rename_no_status"},
		{name: "unreported-agent-pane-without-rename", mode: "pane", unreported: true, screens: []string{"ready"}, wantSends: []string{prompt}},
		{name: "unreported-agent-pane-waits-for-screen", mode: "pane", unreported: true, screens: []string{"loading"}, wantCode: "launch.pane_ready_timeout"},
		{name: "completion-rule-with-leading-line-break", command: "/rename {name}", completeMatch: `regex:(?:^|\r?\n)renamed {name}(?:\r?\n|$)`, screens: []string{"ready", "❯ " + rename + "\r\n" + acknowledgement + "\r\nready"}, wantSends: []string{rename, prompt}},
		{name: "regex-acknowledgement-keeps-its-spacing", command: "/rename {name}", completeMatch: `regex:renamed[ ]+{name}`, screens: []string{"❯ " + rename + "\nrenamed  kb-中文-Name_3.0\nready", "❯ " + rename + "\n" + acknowledgement + "\nready"}, wantSends: []string{rename, prompt}},
		{name: "unchanged-help-is-not-a-draft", command: "/rename {name}", noComplete: true, screens: []string{"Help: /rename <title>\nready", "Help: /rename <title>\nready\nstatus updated"}, wantSends: []string{rename, prompt}},
		{name: "same-name-new-acknowledgement", command: "/rename {name}", screens: []string{"❯ " + rename + "\n" + acknowledgement + "\nready", "❯ " + rename + "\n" + acknowledgement + "\n❯ " + rename + "\n" + acknowledgement + "\nready"}, wantSends: []string{rename, prompt}},
		{name: "same-name-acknowledgement-replaces-scrolled-one", command: "/rename {name}", screens: []string{acknowledgement + "\nready", "ready\n❯ " + rename + "\n" + acknowledgement + "\nready"}, wantSends: []string{rename, prompt}},
		{name: "new-acknowledgement-reuses-row-of-retained-history", command: "/rename {name}", screens: []string{beforeFixedScroll, afterFixedScroll}, wantSends: []string{rename, prompt}},
		{name: "reused-acknowledgement-row-does-not-hide-independent-draft", command: "/rename {name}", screens: []string{beforeFixedScroll, afterFixedScroll + " ❯ " + rename}, wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "reused-row-with-another-acknowledgement-scrolled-out", command: "/rename {name}", screens: []string{beforeFixedScrollWithDrop, afterFixedScroll}, wantSends: []string{rename, prompt}},
		{name: "reused-row-with-scrolled-acknowledgement-still-blocks-draft", command: "/rename {name}", screens: []string{beforeFixedScrollWithDrop, afterFixedScroll + " ❯ " + rename}, wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "scrolled-acknowledgement-does-not-hide-another-draft", command: "/rename {name}", screens: []string{acknowledgement + "\nready", "ready\n❯ " + rename + "\n" + acknowledgement + "\nready\n❯ " + rename}, wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "same-name-stale-acknowledgement-with-draft", command: "/rename {name}", screens: []string{acknowledgement + "\nready", acknowledgement + "\nready\n❯ " + rename}, wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "scrolled-echo-is-not-proof-of-a-clean-composer", command: "/rename {name}", screens: []string{"❯ " + rename + "\n" + acknowledgement + "\nready", acknowledgement + "\nready\n❯ " + rename}, wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "fresh-acknowledgement-with-another-draft", command: "/rename {name}", screens: []string{"ready", "❯ " + rename + "\n" + acknowledgement + "\nready\n❯ " + rename}, wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "dialog-clears", command: "/rename {name}", screens: []string{"ready\ntrust", "ready\ntrust", "ready", "ready\nrenamed kb-中文-Name_3.0"}, wantSends: []string{rename, prompt}, firstReadAt: 3},
		{name: "dialog-timeout-while-idle", command: "/rename {name}", screens: []string{"ready\ntrust"}, wantCode: "launch.pane_ready_blocked"},
		{name: "send-failure", command: "/rename {name}", screens: []string{"ready"}, sendErr: errors.New("send failed"), wantSends: []string{rename, prompt}, wantWarning: "launch.rename_unconfirmed"},
		{name: "enter-failure-leaves-a-draft", command: "/rename {name}", screens: []string{"ready", "ready\n/rename kb-中文"}, sendErr: errors.New("Enter failed after typing"), wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "enter-failure-leaves-draft-above-unchanged-acknowledgement", command: "/rename {name}", screens: []string{"ready\n❯ \n" + acknowledgement, "ready\n❯ " + rename + "\n" + acknowledgement}, sendErr: errors.New("Enter failed after typing"), wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "transport-success-does-not-refresh-stationary-acknowledgement", command: "/rename {name}", screens: []string{"ready\n❯ \n" + acknowledgement, "ready\n❯ " + rename + "\n" + acknowledgement}, wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "repaint-is-not-proof-an-acknowledgement-scrolled", command: "/rename {name}", screens: []string{"ready\n❯ \n" + acknowledgement, "ready\nrepaint\n❯ " + rename + "\n" + acknowledgement}, wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "failed-delivery-does-not-discount-visible-command", command: "/rename {name}", screens: []string{"ready", "❯ " + rename + "\n" + acknowledgement + "\nready"}, sendErr: errors.New("Enter failed after typing"), wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "completion-timeout", command: "/rename {name}", screens: []string{"ready"}, wantSends: []string{rename, prompt}, wantWarning: "launch.rename_unconfirmed"},
		{name: "completion-timeout-leaves-a-draft", command: "/rename {name}", screens: []string{"ready", "ready\n" + rename}, wantSends: []string{rename}, wantCode: "launch.pane_ready_timeout", wantWarning: "launch.rename_unconfirmed"},
		{name: "after-argv", command: "/rename {name}", afterArgv: true, screens: []string{"ready", "ready\nrenamed kb-中文-Name_3.0"}, wantSends: []string{rename}},
		{name: "after-argv-dialog", command: "/rename {name}", afterArgv: true, screens: []string{"ready\ntrust", "ready"}, wantWarning: "launch.rename_not_ready"},
		{name: "after-argv-working-status-is-not-ready", command: "/rename {name}", afterArgv: true, busy: true, screens: []string{"ready"}, wantWarning: "launch.rename_not_ready"},
		{name: "after-argv-no-agent-status", command: "/rename {name}", afterArgv: true, terminal: plainTerminal, screens: []string{"ready"}, wantWarning: "launch.rename_no_status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			freezeClock(t)
			dir := t.TempDir()
			paneAgent := tc.paneAgent
			if paneAgent == "" {
				paneAgent = "sample"
			}
			b := &renameTestBackend{
				name: "rename-" + terminal.ProjectKey(dir), screens: tc.screens,
				programStatus: tc.terminal == "", agentIdentity: tc.terminal != plainTerminal, sendErr: tc.sendErr,
				facts: terminal.PaneFacts{Agent: paneAgent, AgentApp: "sample", AgentStatus: "idle"},
			}
			if tc.busy {
				b.facts.AgentStatus = "working"
			}
			programStatusApp := "sample"
			if tc.unreported {
				// The agent never reports, so the pane names no app or status.
				b.facts.AgentApp, b.facts.AgentStatus, programStatusApp = "", "", ""
			}
			terminal.Register(b)
			complete := "renamed {name}"
			if tc.completeMatch != "" {
				complete = tc.completeMatch
			}
			if tc.noComplete {
				complete = ""
			}
			agent := "sample"
			if tc.dialect != "" {
				agent = "wrapped"
			}
			var warnings []string
			plan := LaunchPlan{
				Launcher: b.Name(), agent: agent, programStatusApp: programStatusApp,
				PromptDelivery: config.PromptDelivery{Mode: tc.mode, Ready: &config.PromptReady{Match: "ready", TimeoutMS: 500}},
				rename: sessionRename{command: tc.command, RenameDelivery: config.RenameDelivery{
					Blocked:  []config.PromptBlocked{{Match: "trust", Reason: "confirm trust"}},
					Complete: complete, AfterArgv: tc.afterArgv,
				}},
				warning: func(message string) { warnings = append(warnings, message) },
			}
			argv := attachPrompt(&plan, []string{"agent"}, prompt)
			wantArgvPrompt := tc.mode != "pane" && (tc.command == "" || tc.afterArgv || tc.terminal == plainTerminal || tc.unreported)
			testassert.Eq(t, slices.Contains(argv, prompt), wantArgvPrompt, "argv")
			locationAfter := -1
			location := func(LaunchOutcome) error { locationAfter = len(b.delivered); return nil }
			_, err := launchAgent(plan, filepath.Join(dir, "context"), label, process.ProcessInvocation{Argv: argv}, location, nil, nil, true)
			if tc.wantCode != "" {
				var failure *LaunchFailure
				detail := b.screens[len(b.screens)-1]
				var want error = launchError(tc.wantCode, detail)
				if tc.wantCode == "launch.pane_ready_blocked" {
					want = launchError(tc.wantCode, "confirm trust", detail)
				}
				testassert.False(t, !errors.As(err, &failure) || failure.Err.Error() != want.Error() || failure.DeliveryUnknown || !b.stopped || locationAfter != -1, "expected clean rollback with no WINDOW write, got %v, closed=%t, window slot=%d", err, b.stopped, locationAfter)
			} else if err != nil {
				t.Fatal(err)
			} else {
				wantLocationAfter := 0
				if !wantArgvPrompt {
					wantLocationAfter = len(tc.wantSends)
				}
				testassert.False(t, locationAfter != wantLocationAfter || b.stopped, "window slot=%d, want %d; closed=%t", locationAfter, wantLocationAfter, b.stopped)
			}
			testassert.True(t, slices.Equal(b.delivered, tc.wantSends), "pane input=%q, want %q", b.delivered, tc.wantSends)
			if tc.firstReadAt != 0 && b.deliveryReads[0] != tc.firstReadAt {
				t.Fatalf("rename sent on poll %d, want %d", b.deliveryReads[0], tc.firstReadAt)
			}
			var wantWarnings []string
			if tc.wantWarning != "" {
				wantWarnings = []string{config.Text(tc.wantWarning)}
			}
			testassert.CheckTrue(t, slices.Equal(warnings, wantWarnings), "warnings=%q, want %q", warnings, wantWarnings)
		})
	}
}

func TestRenameDirectLaunchKeepsBaselineArgvAndWarns(t *testing.T) {
	resetLang(t)
	previous := startProcessFn
	t.Cleanup(func() { startProcessFn = previous })
	for _, launcher := range []string{"foreground", "console"} {
		t.Run(launcher, func(t *testing.T) {
			var warnings []string
			plan := LaunchPlan{Launcher: launcher, warning: func(s string) { warnings = append(warnings, s) }}
			want := attachPrompt(&plan, []string{"agent", "--interactive"}, "task instruction")
			plan.rename.command = "/rename {name}"
			argv := attachPrompt(&plan, []string{"agent", "--interactive"}, plan.Prompt)
			startProcessFn = func(got []string, _ map[string]string, _ string, _ bool) (*startedProc, error) {
				testassert.True(t, slices.Equal(got, want), "argv=%q, baseline=%q", got, want)
				wait := make(chan int, 1)
				wait <- 0
				close(wait)
				return &startedProc{wait: wait}, nil
			}
			o, err := launchAgent(plan, filepath.Join(t.TempDir(), "context"), "kb-label", process.ProcessInvocation{Argv: argv}, nil, nil, nil)
			testassert.NoErr(t, err)
			code, err := o.Wait()
			testassert.False(t, err != nil || code != 0, "exit=%d, %v", code, err)
			testassert.CheckTrue(t, slices.Equal(warnings, []string{config.Text("launch.rename_no_pane")}), "warnings=%q", warnings)
		})
	}
}

// repairRollout writes a rollout created an hour ago, before any launch a test
// starts, so discovery treats it as a pre-existing session.
func repairRollout(t *testing.T, task, name, id, prompt string) process.OpenFile {
	t.Helper()
	return codexRolloutAt(t, task, name, id, prompt, time.Now().Add(-time.Hour))
}

// codexRolloutAt writes rollout-<name>.jsonl into the UTC date directory of
// created, with created as the session_meta timestamp. An empty prompt uses
// this task's start prompt.
func codexRolloutAt(t *testing.T, task, name, id, prompt string, created time.Time) process.OpenFile {
	t.Helper()
	root := filepath.Join(codexSessionsRoot(), filepath.FromSlash(created.UTC().Format("2006/01/02")))
	testassert.NoErr(t, os.MkdirAll(root, 0o700))
	path := filepath.Join(root, "rollout-"+name+".jsonl")
	if prompt == "" {
		prompt = codexPromptPrefixes(task)[0] + " full instructions"
	}
	records := []any{
		map[string]any{"type": "session_meta", "payload": map[string]any{"id": id, "cwd": filepath.Dir(os.Getenv(board.EnvBoardDir)), "timestamp": created.UTC().Format(time.RFC3339Nano)}},
		map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": prompt}}}},
	}
	file, err := os.Create(path)
	testassert.NoErr(t, err)
	for _, record := range records {
		testassert.NoErr(t, json.NewEncoder(file).Encode(record))
	}
	testassert.NoErr(t, file.Close())
	info, err := os.Stat(path)
	testassert.NoErr(t, err)
	return process.OpenFile{Path: path, Info: info}
}

func rewriteRolloutDirectory(t *testing.T, observed process.OpenFile, cwd string) process.OpenFile {
	t.Helper()
	data := []byte(testkit.ReadFile(t, observed.Path))
	lines := strings.SplitN(string(data), "\n", 2)
	header := testkit.UnmarshalJSON[map[string]any](t, []byte(lines[0]))
	payload := header["payload"].(map[string]any)
	if cwd == "" {
		delete(payload, "cwd")
	} else {
		payload["cwd"] = cwd
	}
	encoded := testkit.MarshalJSON(t, header)
	testassert.NoErr(t, os.WriteFile(observed.Path, []byte(string(encoded)+"\n"+lines[1]), 0o600))
	info, err := os.Stat(observed.Path)
	testassert.NoErr(t, err)
	return process.OpenFile{Path: observed.Path, Info: info}
}

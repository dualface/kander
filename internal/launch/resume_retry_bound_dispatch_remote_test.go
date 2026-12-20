package launch

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

func claimOf(t *testing.T, session *remote.Session, task string) api.ClaimView {
	t.Helper()
	card, err := session.Project.Show(t.Context(), task)
	testassert.NoErr(t, err)
	testassert.NotNil(t, card.Claim, "the card has no claim")
	return *card.Claim
}

func moveClaimAway(t *testing.T, session *remote.Session, task string) {
	t.Helper()
	markRemoteExecutorStopped(t, session, task)
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{task, "--agent", "claude", "--decision", "test-takeover-2", "--message", "Take over again"})
	})
	testassert.False(t, code != 0, "second takeover exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	third := markRemoteExecutorStopped(t, session, task)
	testassert.False(t, third.Generation != 3, "third generation: %+v", third)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task, "g4"))
}

func TestTakeoverRetryUnboundRefusedWhenClaimMoved(t *testing.T) {
	skipOnWindows(t)
	session, task, old, _ := stoppedFirstGeneration(t, "retry-unbound-moved")
	args := []string{task.TaskID, "--agent", "claude", "--decision", "test-takeover", "--message", "Recover the task"}
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	testassert.False(t, code != 0, "handoff exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	claim := claimOf(t, session, task.TaskID)
	testassert.False(t, claim.Generation != old.Generation+1, "successor claim: %+v", claim)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g3"))
	moveClaimAway(t, session, task.TaskID)
	testassert.NotEq(t, RunResumeRemote(args), 0)
}

func TestWrapTolerantPattern(t *testing.T) {
	for _, tc := range []struct {
		name, literal, screen string
		want                  bool
	}{
		{"unwrapped", "Session renamed to: kb-a", "  ⎿  Session renamed to: kb-a", true},
		{"wrap-at-blank", "Session renamed to: kb-a", "⎿  Session renamed to:\n     kb-a", true},
		{"wrap-inside-word", "Session renamed to: kb-abcdef", "Session renamed to: kb-abc\n     def", true},
		{"trailing-blanks-and-indent", "Session renamed to: kb-abcdef", "Session renamed to: kb-abc   \r\n     def", true},
		{"wrap-without-indent", "/rename kb-a", "❯ /rename\nkb-a", true},
		{"boxed-dialog", "WARNING: Claude Code running in Bypass Permissions mode", "│ WARNING: Claude Code running in Bypass │\n│ Permissions mode                       │", true},
		{"boxed-dialog-inside-word", "Bypass Permissions", "│ Bypass Permi │\n│ ssions       │", true},
		{"blank-run-stays-one-break", "to: kb", "to:\n\n kb", false},
		{"other-text-between", "Session renamed to: kb-a", "Session renamed to: x kb-a", false},
		{"other-text-on-next-row", "Session renamed to: kb-abcdef", "Session renamed to: kb-abc\n  > def", false},
		{"two-breaks-between-characters", "kb-abcdef", "kb-abc\n\ndef", false},
		{"blank-required", "to: kb", "to:kb", false},
		{"quoted-metacharacters", "? for help", "  ? for\n  help", true},
		{"metacharacters-are-literal", "? for help", "x for help", false},
		{"unwrapped-ideographic-space", "準備完了　入力待ち", "状態 準備完了　入力待ち", true},
		{"ideographic-space-wraps", "準備完了　入力待ち", "準備完了\n入力待ち", true},
		{"unwrapped-blank-count-is-exact", "a  b", "x a b", false},
		{"unwrapped-single-blank-is-exact", "a b", "x a  b", false},
		{"unwrapped-blank-kind-is-exact", "a b", "x a\tb", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			re := regexp.MustCompile(wrapTolerantPattern(tc.literal))
			got := re.MatchString(tc.screen)
			testassert.False(t, got != tc.want, "match %q in %q = %t, want %t (pattern %s)", tc.literal, tc.screen, got, tc.want, re)
		})
	}
}

func TestCompileDeliveryMatchWraps(t *testing.T) {
	literal, err := compileDeliveryMatch("Trust this folder?")
	testassert.NoErr(t, err)
	testassert.False(t, !literal("  Trust this\n  folder? Codex can read") || literal("Trust this folder"), "a literal matcher must tolerate a soft wrap and stay literal")

	pattern, err := compileDeliveryMatch("regex:Trust this folder")
	testassert.NoErr(t, err)
	testassert.False(t, !pattern("Trust this folder") || pattern("Trust this\nfolder"), "a regex: matcher must keep its own semantics")
}

func TestScreenTextIgnoresWrapPosition(t *testing.T) {
	a := screenText("Session renamed to: kb-abc\n     def")
	b := screenText("Session renamed to:\n kb-abcdef")
	testassert.False(t, a != b || a != "Sessionrenamedto:kb-abcdef", "screenText = %q and %q", a, b)
}

const (
	narrowLabel   = "kb-Recognize wrapped screen text on narrow termina"
	narrowName    = "kb-Recognize-wrapped-screen-text-on-narrow-termina"
	narrowRename  = "/rename " + narrowName
	narrowBanner  = "           Claude Code v2.1.345\n ▐▛███▛█   Sonnet 5.5 with high effort\n\n"
	narrowEcho    = "❯ /rename\n" + narrowName + "\n"
	narrowClaude  = "  ⎿  Session renamed to: kb-Recognize-wrapped-screen-t\n     ext-on-narrow-termina\n"
	narrowCursor  = "  Renamed chat to kb-Recognize-wrapped-screen-text-on-\n  narrow-termina\n"
	narrowEmpty   = "─ " + narrowName + " ─\n❯ \n──────────────────────────────────────────────────────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	narrowDraft   = "──────────────────────────────────────────────────────\n❯ /rename\n" + narrowName + "\n──────────────────────────────────────────────────────"
	narrowBefore  = narrowBanner + "\n" + narrowEmpty
	narrowPrompt  = "task instruction"
	narrowWarning = "╭────────────────────────────────────────╮\n│ WARNING: Claude Code running in Bypass │\n│ Permissions mode                       │\n╰────────────────────────────────────────╯"
)

type narrowLaunch struct {
	label    string
	agent    string
	mode     string
	terminal string
	screens  []string
}

type narrowResult struct {
	delivered []string
	warnings  []string
	err       error
	stopped   bool
}

func runNarrowLaunch(t *testing.T, tc narrowLaunch) narrowResult {
	t.Helper()
	freezeClock(t)
	resetLang(t)
	dir := t.TempDir()
	definition := config.AgentFor(tc.agent)
	b := &renameTestBackend{
		name: "narrow-" + terminal.ProjectKey(dir), screens: tc.screens,
		programStatus: tc.terminal == "", agentIdentity: tc.terminal != plainTerminal,
		facts: terminal.PaneFacts{Agent: tc.agent, AgentApp: tc.agent, AgentStatus: "idle"},
	}
	terminal.Register(b)
	delivery := *definition.PromptDelivery
	if tc.mode != "" {
		delivery.Mode = tc.mode
	}
	if delivery.Ready != nil {
		ready := *delivery.Ready
		ready.TimeoutMS = 500
		delivery.Ready = &ready
	}
	var result narrowResult
	plan := LaunchPlan{
		Launcher: b.Name(), agent: tc.agent, programStatusApp: tc.agent,
		PromptDelivery: delivery,
		rename:         resolveSessionRename(definition, delivery.Blocked),
		warning:        func(message string) { result.warnings = append(result.warnings, message) },
	}
	if tc.terminal == plainTerminal {
		plan.rename = sessionRename{}
	}
	argv := attachPrompt(&plan, []string{"agent"}, narrowPrompt)
	label := tc.label
	if label == "" {
		label = narrowLabel
	}
	_, result.err = launchAgent(plan, filepath.Join(dir, "context"), label, process.ProcessInvocation{Argv: argv}, nil, nil, nil, true)
	result.delivered, result.stopped = b.delivered, b.stopped
	return result
}

func wantLaunchCode(t *testing.T, err error, code string) {
	t.Helper()
	var failure *LaunchFailure
	var launch *Error
	testassert.False(t, !errors.As(err, &failure) || !errors.As(failure.Err, &launch) || launch.Code != code, "err = %v, want %s", err, code)
}

func TestNarrowPaneRenameDelivery(t *testing.T) {
	testassert.Eq(t, sessionName(narrowLabel), narrowName, "sessionName")
	unconfirmed := []string{"launch.rename_unconfirmed"}
	for _, tc := range []struct {
		name         string
		agent        string
		screens      []string
		wantSends    []string
		wantCode     string
		wantWarnings []string
	}{
		{
			name: "claude-wrapped-echo-and-acknowledgement", agent: "claude",
			screens:   []string{narrowBefore, narrowBanner + narrowEcho + narrowClaude + "\n" + narrowEmpty},
			wantSends: []string{narrowRename, narrowPrompt},
		},
		{
			name: "claude-acknowledgement-wrapped-at-blank", agent: "claude",
			screens:   []string{narrowBefore, narrowBanner + narrowEcho + "  ⎿  Session renamed to:\n     " + narrowName + "\n\n" + narrowEmpty},
			wantSends: []string{narrowRename, narrowPrompt},
		},
		{
			name: "cursor-wrapped-echo-and-acknowledgement", agent: "cursor",
			screens:   []string{narrowBefore, narrowBanner + narrowEcho + narrowCursor + "\n" + narrowEmpty},
			wantSends: []string{narrowRename, narrowPrompt},
		},
		{
			name: "wrapped-draft-without-acknowledgement", agent: "claude",
			screens:   []string{narrowBefore, narrowBanner + "\n" + narrowDraft},
			wantSends: []string{narrowRename}, wantCode: "launch.pane_ready_timeout", wantWarnings: unconfirmed,
		},
		{
			name: "acknowledgement-with-another-wrapped-draft", agent: "claude",
			screens:   []string{narrowBefore, narrowBanner + narrowEcho + narrowClaude + "\n" + narrowDraft},
			wantSends: []string{narrowRename}, wantCode: "launch.pane_ready_timeout", wantWarnings: unconfirmed,
		},
		{
			name: "wrapped-blocked-dialog", agent: "claude",
			screens:  []string{narrowBanner + narrowWarning},
			wantCode: "launch.pane_ready_blocked",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runNarrowLaunch(t, narrowLaunch{agent: tc.agent, screens: tc.screens})
			if tc.wantCode != "" {
				wantLaunchCode(t, got.err, tc.wantCode)
				testassert.True(t, got.stopped, "a failed launch must close its container")
			} else if got.err != nil {
				t.Fatal(got.err)
			}
			testassert.True(t, slices.Equal(got.delivered, tc.wantSends), "pane input = %q, want %q", got.delivered, tc.wantSends)
			var wantWarnings []string
			for _, id := range tc.wantWarnings {
				wantWarnings = append(wantWarnings, config.Text(id))
			}
			testassert.True(t, slices.Equal(got.warnings, wantWarnings), "warnings = %q, want %q", got.warnings, wantWarnings)
		})
	}
}

func TestNarrowPaneScreenDelivery(t *testing.T) {

	kimi := config.AgentFor("kimi")
	testassert.False(t, kimi.PromptDelivery == nil || kimi.PromptDelivery.Ready == nil || len(kimi.PromptDelivery.Blocked) == 0, "the test needs Kimi's ready and blocked screen marks")
	ready := kimi.PromptDelivery.Ready.Match
	blocked := kimi.PromptDelivery.Blocked[0].Match
	wrap := func(text string) string {

		cut := len(text) - 2
		return "status line " + text[:cut] + "\n  " + text[cut:]
	}
	testassert.False(t, strings.Contains(wrap(ready), ready) || strings.Contains(wrap(blocked), blocked), "the fixtures must wrap the marks")
	t.Run("wrapped-ready-mark", func(t *testing.T) {
		got := runNarrowLaunch(t, narrowLaunch{agent: "kimi", terminal: plainTerminal, screens: []string{wrap(ready)}})
		testassert.Nil(t, got.err, got.err)
		testassert.True(t, slices.Equal(got.delivered, []string{narrowPrompt}), "pane input = %q", got.delivered)
	})
	t.Run("wrapped-blocked-mark", func(t *testing.T) {
		got := runNarrowLaunch(t, narrowLaunch{agent: "kimi", terminal: plainTerminal, screens: []string{wrap(blocked)}})
		wantLaunchCode(t, got.err, "launch.pane_ready_blocked")
		testassert.Eq(t, len(got.delivered), 0, "pane input")
	})
}

func TestClassifyDialogOnWrappedScreen(t *testing.T) {
	resetLang(t)
	definition := config.AgentFor("claude")
	plan := LaunchPlan{agent: "claude", rename: resolveSessionRename(definition, definition.PromptDelivery.Blocked), PromptDelivery: *definition.PromptDelivery}
	d := &launchDiagnostics{phase: phaseSession}
	d.screen.Text = narrowBanner + narrowWarning
	hint := d.classifyDialog(plan, t.TempDir(), "rolled_back")
	want := "Claude Code is asking to confirm Bypass Permissions mode."
	testassert.False(t, d.observations.BlockedReason != want || hint == "", "reason = %q, hint = %q", d.observations.BlockedReason, hint)
}

const (
	name40      = "20261211-mobile-rename-wrap-detection-task"
	echo40      = "❯ /rename\n20261211-mobile-rename-wrap-detection-ta\nsk\n"
	claude40    = "  ⎿  Session renamed to:\n     20261211-mobile-rename-wrap-detecti\n     on-task\n"
	cursor40    = "  Renamed chat to\n  20261211-mobile-rename-wrap-detection-\n  task\n"
	composer40  = "────────────────────────────────────────\n❯ \n────────────────────────────────────────"
	draft40     = "────────────────────────────────────────\n❯ /rename\n20261211-mobile-rename-wrap-detection-ta\nsk\n────────────────────────────────────────"
	before40    = "Claude Code\n\n" + composer40
	wrapRows40  = 40
	rename40Cmd = "/rename " + name40
)

func TestRenameAt40Columns(t *testing.T) {
	for _, screen := range []string{echo40, claude40, cursor40, composer40, draft40} {
		for _, row := range strings.Split(screen, "\n") {
			n := len([]rune(row))
			testassert.False(t, n > wrapRows40, "fixture row %q has %d columns", row, n)
		}
	}
	for _, tc := range []struct{ agent, acknowledgement string }{{"claude", claude40}, {"cursor", cursor40}} {
		t.Run(tc.agent, func(t *testing.T) {
			after := "Claude Code\n\n" + echo40 + tc.acknowledgement + "\n" + composer40
			definition := config.AgentFor(tc.agent)
			plan := LaunchPlan{agent: tc.agent, rename: resolveSessionRename(definition, nil)}
			probe, err := newRenameProbe(plan, LaunchOutcome{}, name40)
			testassert.NoErr(t, err)
			acks := probe.acknowledgements(after, rename40Cmd)
			testassert.False(t, len(acks) != 1 || !acks[0].hasEcho(), "acknowledgements = %+v", acks)
			rest := after[:acks[0].echoStart] + after[acks[0].lineStart:]
			restRows := strings.Split(rest, "\n")
			for _, row := range strings.Split(echo40, "\n") {
				testassert.False(t, row != "" && slices.Contains(restRows, row), "echo row %q left after removing the echo:\n%s", row, rest)
			}
			testassert.False(t, renameDraftVisible(before40, rest, rename40Cmd), "draft visible after removing the echo:\n%s", rest)
			got := runNarrowLaunch(t, narrowLaunch{label: name40, agent: tc.agent, screens: []string{before40, after}})
			testassert.False(t, got.err != nil || len(got.warnings) != 0, "err = %v, warnings = %q", got.err, got.warnings)
			testassert.True(t, slices.Equal(got.delivered, []string{rename40Cmd, narrowPrompt}), "pane input = %q", got.delivered)
		})
	}
	t.Run("wrapped-draft-holds-the-prompt", func(t *testing.T) {
		got := runNarrowLaunch(t, narrowLaunch{label: name40, agent: "claude", screens: []string{before40, "Claude Code\n\n" + echo40 + claude40 + "\n" + draft40}})
		wantLaunchCode(t, got.err, "launch.pane_ready_timeout")
		testassert.True(t, slices.Equal(got.delivered, []string{rename40Cmd}), "pane input = %q", got.delivered)
	})
}

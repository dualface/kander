package launch

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
)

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
			if got := re.MatchString(tc.screen); got != tc.want {
				t.Fatalf("match %q in %q = %t, want %t (pattern %s)", tc.literal, tc.screen, got, tc.want, re)
			}
		})
	}
}

func TestCompileDeliveryMatchWraps(t *testing.T) {
	literal, err := compileDeliveryMatch("Trust this folder?")
	if err != nil {
		t.Fatal(err)
	}
	if !literal("  Trust this\n  folder? Codex can read") || literal("Trust this folder") {
		t.Fatal("a literal matcher must tolerate a soft wrap and stay literal")
	}
	// A regex: matcher is applied as written: its author decides about line breaks.
	pattern, err := compileDeliveryMatch("regex:Trust this folder")
	if err != nil {
		t.Fatal(err)
	}
	if !pattern("Trust this folder") || pattern("Trust this\nfolder") {
		t.Fatal("a regex: matcher must keep its own semantics")
	}
}

func TestScreenTextIgnoresWrapPosition(t *testing.T) {
	a := screenText("Session renamed to: kb-abc\n     def")
	b := screenText("Session renamed to:\n kb-abcdef")
	if a != b || a != "Sessionrenamedto:kb-abcdef" {
		t.Fatalf("screenText = %q and %q", a, b)
	}
}

// The screen of the first start of this fix's own card, on a herdr-core pane
// 54 columns wide with Claude Code v2.1.345: the echo wraps at the blank with
// no indent, the acknowledgement wraps inside the name with a five-column
// indent, and the composer border shows the session name.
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

// runNarrowLaunch starts an agent with its embedded definition on a fake
// terminal that shows the given screens.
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
	if !errors.As(err, &failure) || !errors.As(failure.Err, &launch) || launch.Code != code {
		t.Fatalf("err = %v, want %s", err, code)
	}
}

func TestNarrowPaneRenameDelivery(t *testing.T) {
	if got := sessionName(narrowLabel); got != narrowName {
		t.Fatalf("sessionName = %q, want %q", got, narrowName)
	}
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
				if !got.stopped {
					t.Fatal("a failed launch must close its container")
				}
			} else if got.err != nil {
				t.Fatal(got.err)
			}
			if !slices.Equal(got.delivered, tc.wantSends) {
				t.Fatalf("pane input = %q, want %q", got.delivered, tc.wantSends)
			}
			var wantWarnings []string
			for _, id := range tc.wantWarnings {
				wantWarnings = append(wantWarnings, config.Text(id))
			}
			if !slices.Equal(got.warnings, wantWarnings) {
				t.Fatalf("warnings = %q, want %q", got.warnings, wantWarnings)
			}
		})
	}
}

func TestNarrowPaneScreenDelivery(t *testing.T) {
	// Kimi delivers its prompt in the pane and is read by its screen marks
	// on a terminal without agent status.
	kimi := config.AgentFor("kimi")
	if kimi.PromptDelivery == nil || kimi.PromptDelivery.Ready == nil || len(kimi.PromptDelivery.Blocked) == 0 {
		t.Fatal("the test needs Kimi's ready and blocked screen marks")
	}
	ready := kimi.PromptDelivery.Ready.Match
	blocked := kimi.PromptDelivery.Blocked[0].Match
	wrap := func(text string) string {
		// Split the text inside its last word, as a narrow pane wraps it.
		cut := len(text) - 2
		return "status line " + text[:cut] + "\n  " + text[cut:]
	}
	if strings.Contains(wrap(ready), ready) || strings.Contains(wrap(blocked), blocked) {
		t.Fatal("the fixtures must wrap the marks")
	}
	t.Run("wrapped-ready-mark", func(t *testing.T) {
		got := runNarrowLaunch(t, narrowLaunch{agent: "kimi", terminal: plainTerminal, screens: []string{wrap(ready)}})
		if got.err != nil {
			t.Fatal(got.err)
		}
		if !slices.Equal(got.delivered, []string{narrowPrompt}) {
			t.Fatalf("pane input = %q", got.delivered)
		}
	})
	t.Run("wrapped-blocked-mark", func(t *testing.T) {
		got := runNarrowLaunch(t, narrowLaunch{agent: "kimi", terminal: plainTerminal, screens: []string{wrap(blocked)}})
		wantLaunchCode(t, got.err, "launch.pane_ready_blocked")
		if len(got.delivered) != 0 {
			t.Fatalf("pane input = %q", got.delivered)
		}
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
	if d.observations.BlockedReason != want || hint == "" {
		t.Fatalf("reason = %q, hint = %q", d.observations.BlockedReason, hint)
	}
}

// Screens 40 columns wide: the echo wraps at the blank and inside the name,
// the acknowledgement at the blank and inside the name.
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
			if n := len([]rune(row)); n > wrapRows40 {
				t.Fatalf("fixture row %q has %d columns", row, n)
			}
		}
	}
	for _, tc := range []struct{ agent, acknowledgement string }{{"claude", claude40}, {"cursor", cursor40}} {
		t.Run(tc.agent, func(t *testing.T) {
			after := "Claude Code\n\n" + echo40 + tc.acknowledgement + "\n" + composer40
			definition := config.AgentFor(tc.agent)
			plan := LaunchPlan{agent: tc.agent, rename: resolveSessionRename(definition, nil)}
			probe, err := newRenameProbe(plan, LaunchOutcome{}, name40)
			if err != nil {
				t.Fatal(err)
			}
			acks := probe.acknowledgements(after, rename40Cmd)
			if len(acks) != 1 || !acks[0].hasEcho() {
				t.Fatalf("acknowledgements = %+v", acks)
			}
			rest := after[:acks[0].echoStart] + after[acks[0].lineStart:]
			restRows := strings.Split(rest, "\n")
			for _, row := range strings.Split(echo40, "\n") {
				if row != "" && slices.Contains(restRows, row) {
					t.Fatalf("echo row %q left after removing the echo:\n%s", row, rest)
				}
			}
			if renameDraftVisible(before40, rest, rename40Cmd) {
				t.Fatalf("draft visible after removing the echo:\n%s", rest)
			}
			got := runNarrowLaunch(t, narrowLaunch{label: name40, agent: tc.agent, screens: []string{before40, after}})
			if got.err != nil || len(got.warnings) != 0 {
				t.Fatalf("err = %v, warnings = %q", got.err, got.warnings)
			}
			if !slices.Equal(got.delivered, []string{rename40Cmd, narrowPrompt}) {
				t.Fatalf("pane input = %q", got.delivered)
			}
		})
	}
	t.Run("wrapped-draft-holds-the-prompt", func(t *testing.T) {
		got := runNarrowLaunch(t, narrowLaunch{label: name40, agent: "claude", screens: []string{before40, "Claude Code\n\n" + echo40 + claude40 + "\n" + draft40}})
		wantLaunchCode(t, got.err, "launch.pane_ready_timeout")
		if !slices.Equal(got.delivered, []string{rename40Cmd}) {
			t.Fatalf("pane input = %q", got.delivered)
		}
	})
}

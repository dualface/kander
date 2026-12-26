package launch

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestLaunchDiagnosticIdentityAndSummary(t *testing.T) {
	resetLang(t)
	for _, language := range []string{"en", "cn", "ja"} {
		config.ApplyLanguageArgument([]string{"kander", "--lang", language})
		hint := config.Text("launch.failure_diagnostics", "launch.example", "/tmp/diagnostic.json")
		testassert.False(t, !strings.Contains(hint, "launch.example") || !strings.Contains(hint, "/tmp/diagnostic.json"), "untranslated diagnostic hint: %s", hint)
		for _, tc := range []struct {
			id   string
			args []any
		}{
			{"launch.pane_ready_timeout", []any{"UNIQUE_SCREEN"}},
			{"launch.pane_ready_blocked", []any{"blocked", "UNIQUE_SCREEN"}},
			{"launch.pane_ready_blocked_remedy", []any{"blocked", "remedy", "UNIQUE_SCREEN"}},
			{"launch.pane_prompt_rejected", []any{"rejected", "UNIQUE_SCREEN"}},
		} {
			err := launchPaneError(tc.id, tc.args...)
			code, summary := launchFailureIdentity(fmt.Errorf("wrapped: %w", err))
			testassert.False(t, code != tc.id || strings.Contains(summary, "UNIQUE_SCREEN") || err.PaneOutput != "UNIQUE_SCREEN" || err.Error() != config.Text(tc.id, tc.args...), "identity or summary: %s %s %+v", code, summary, err)
		}
	}
	code, summary := launchFailureIdentity(launchError("launch.pane_ready_timeout", "configuration-error"))
	testassert.False(t, code != "launch.pane_ready_timeout" || !strings.Contains(summary, "configuration-error"), "non-screen argument omitted from summary")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "cn"})
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errors.New("raw"), "launch.unclassified"},
		{&command.Failure{Code: "specific", Err: errors.New("raw")}, "specific"},
		{&Error{Message: "missing", Err: process.ErrExecutableNotFound}, CodeExecutableNotFound},
	} {
		code, _ := launchFailureIdentity(tc.err)
		testassert.False(t, code != tc.want, "code=%s want %s", code, tc.want)
	}
}

func TestRollbackReasonKeepsTruncationMarker(t *testing.T) {
	for name, summary := range map[string]string{"ascii": strings.Repeat("x", 400), "multibyte": "a" + strings.Repeat("界", 200)} {
		t.Run(name, func(t *testing.T) {
			got := (&launchDiagnostics{phase: "prompt"}).rollbackReason(&Error{Code: "launch.example", Message: summary})
			testassert.False(t, len(got) > 300 || !utf8.ValidString(got) || !strings.HasSuffix(got, "..."), "rollback reason: %d bytes %q", len(got), got)
		})
	}
}

type diagnosticBackend struct {
	*renameTestBackend
	readErr          error
	readTimeout      bool
	factsErr         error
	closedBeforeRead bool
}

func (b *diagnosticBackend) ReadOutput(ctx context.Context, conn terminal.Conn, pane string) (string, error) {
	b.closedBeforeRead = b.stopped
	if b.readTimeout {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if b.readErr != nil {
		return "", b.readErr
	}
	return b.renameTestBackend.ReadOutput(ctx, conn, pane)
}
func (b *diagnosticBackend) DeliverText(ctx context.Context, conn terminal.Conn, pane, text string) error {
	sleepFn(250 * time.Millisecond)
	return b.renameTestBackend.DeliverText(ctx, conn, pane, text)
}
func (b *diagnosticBackend) PaneFacts(ctx context.Context, conn terminal.Conn, pane string) (terminal.PaneFacts, error) {
	if len(b.delivered) > 0 && b.factsErr != nil {
		return terminal.PaneFacts{}, b.factsErr
	}
	return b.renameTestBackend.PaneFacts(ctx, conn, pane)
}
func diagnosticPlan(t *testing.T, b *diagnosticBackend) LaunchPlan {
	t.Helper()
	b.name = "diagnostics-" + terminal.ProjectKey(t.TempDir())
	terminal.Register(b)
	return LaunchPlan{Launcher: b.name, agent: "sample", programStatusApp: "sample", diagnostics: &launchDiagnostics{}, warning: func(string) {}}
}

func TestLaunchDiagnosticCaptureBeforeClose(t *testing.T) {
	for _, mode := range []string{"read", "error", "read_failed", "timeout", "no_container"} {
		t.Run(mode, func(t *testing.T) {
			b := &diagnosticBackend{renameTestBackend: &renameTestBackend{screens: []string{"live-screen"}}}
			plan := diagnosticPlan(t, b)
			var cause error = errors.New("failed")
			switch mode {
			case "error":
				cause = launchPaneError("launch.pane_ready_timeout", "error-screen")
			case "read_failed":
				b.readErr = errors.New("read refused")
			case "timeout":
				b.readTimeout = true
			case "no_container":
				plan.Launcher = "foreground"
			}
			var err error
			if mode != "no_container" {
				_, err = launchAgent(plan, filepath.Join(t.TempDir(), "context"), "label", process.ProcessInvocation{Argv: []string{os.Args[0]}}, func(LaunchOutcome) error { return cause }, nil, nil)
			}
			if mode == "no_container" {

				plan.diagnostics.capture(plan, LaunchOutcome{}, cause)
			} else if err == nil || !b.stopped || b.closedBeforeRead {
				t.Fatalf("capture order: %v stopped=%t before=%t", err, b.stopped, b.closedBeforeRead)
			}
			screen := plan.diagnostics.screen
			switch mode {
			case "error":
				testassert.False(t, screen.Text != "error-screen" || screen.Source != "error" || b.reads != 0, "screen: %+v", screen)
			case "read":
				testassert.False(t, screen.Text != "live-screen" || screen.Source != "read", "screen: %+v", screen)
			default:
				testassert.False(t, screen.Text != "" || !strings.HasPrefix(screen.MissingReason, mode), "screen: %+v", screen)
			}
		})
	}
}

func TestLaunchDiagnosticRenameObservations(t *testing.T) {
	for _, mode := range []string{"draft", "observe-error", "blocked"} {
		t.Run(mode, func(t *testing.T) {
			freezeClock(t)
			b := &diagnosticBackend{renameTestBackend: &renameTestBackend{programStatus: true, screens: []string{"ready", "ready\n/rename label"}, facts: terminal.PaneFacts{AgentApp: "sample", AgentStatus: "idle"}, sendErr: errors.New("send warning")}}
			if mode == "observe-error" {
				b.factsErr = context.DeadlineExceeded
			}
			if mode == "blocked" {
				b.screens = []string{"ready", "trust"}
			}
			plan := diagnosticPlan(t, b)
			plan.rename = sessionRename{command: "/rename {name}", RenameDelivery: config.RenameDelivery{Blocked: []config.PromptBlocked{{Match: "trust", Reason: "needs trust"}}}}
			err := renameAgentSession(plan, LaunchOutcome{Container: "window", Pane: "pane"}, "label")
			testassert.False(t, err == nil || plan.diagnostics.phase != phaseRenameWait, "failure phase: %v %s", err, plan.diagnostics.phase)
			o := plan.diagnostics.observations
			testassert.False(t, o.RenameSend.StartedAt.IsZero() || o.RenameSend.DurationMS != 250 || o.RenameSend.Error != "send warning" || o.ObserveCount < 2 || o.LastFacts.App != "sample" || o.LastFacts.Status != "idle", "observations: %+v", o)
			testassert.False(t, mode == "draft" && !o.DraftVisible, "draft not recorded")
			testassert.False(t, mode == "observe-error" && (o.ObserveErrors == 0 || o.LastObserveError != context.DeadlineExceeded.Error()), "errors: %+v", o)
			testassert.False(t, mode == "blocked" && o.BlockedReason != "needs trust", "blocker: %+v", o)
		})
	}
}

func TestLaunchDiagnosticSanitizesEveryText(t *testing.T) {
	secret := "\x1b[31mhello\x1b[0m\x00\x1b]0;hidden\a\nghp_abcdefghijklmnopqrst\tend"
	r := remote.LaunchFailureRecord{Error: secret, Agent: secret, Observations: remote.LaunchObservations{RenameSend: remote.LaunchRenameSend{Error: secret}, LastObserveError: secret, BlockedReason: secret, LastFacts: remote.LaunchPaneFacts{App: secret, Status: secret}}, Screen: remote.LaunchScreen{Text: secret, MissingReason: secret}}
	sanitizeLaunchRecord(&r)
	data, _ := json.Marshal(r)
	testassert.False(t, strings.Contains(string(data), "ghp_") || strings.Contains(string(data), "hidden") || strings.Contains(string(data), `\u001b`) || strings.Contains(string(data), `\u0000`) || !strings.Contains(r.Screen.Text, "\n[REDACTED]\t"), "unclean record: %s", data)
}

func mergedLaunchOutput(t *testing.T, run func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	testassert.NoErr(t, err)
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	done := make(chan string, 1)
	go func() { data, _ := io.ReadAll(r); _ = r.Close(); done <- string(data) }()
	run()
	_ = w.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	return <-done
}
func TestLaunchDiagnosticFinalOutputBeforeHold(t *testing.T) {
	resetLang(t)
	for _, unresolved := range []bool{false, true} {
		var cause error = errors.New("failure\nUNIQUE_SCREEN")
		if unresolved {
			cause = &UnresolvedError{TaskID: "task", Reason: "failed", Command: "kander", hold: func() { fmt.Println("HOLD") }}
		}
		d := &diagnosticFailure{err: cause, code: "launch.pane_ready_timeout", path: filepath.Join(t.TempDir(), "record.json")}
		var status int
		output := mergedLaunchOutput(t, func() { status = exitLaunch(d) })
		lines := strings.Split(strings.TrimSpace(output), "\n")
		last := len(lines) - 1
		if unresolved {
			testassert.False(t, lines[last] != "HOLD" || status != 3, "hold output: %s", output)
			last--
		} else if status != 1 {
			t.Fatalf("status=%d", status)
		}
		testassert.Eq(t, lines[last], tTextDiagnostics(d), "final line: %s", output)
	}
}
func tTextDiagnostics(d *diagnosticFailure) string {
	return t("launch.failure_diagnostics", d.code, d.path)
}

func jsonError(t *testing.T, stderr string) command.Notice {
	t.Helper()
	scanner := bufio.NewScanner(strings.NewReader(stderr))
	for scanner.Scan() {
		var line struct {
			Error *command.Notice `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &line) == nil && line.Error != nil {
			return *line.Error
		}
	}
	t.Fatalf("no JSON error on stderr:\n%s", stderr)
	return command.Notice{}
}

func assertNotCreated(t *testing.T, f requestKindFixture, creating *atomic.Int32) {
	t.Helper()
	if requests := f.requests(t); creating.Load() != 0 || len(requests) != 0 {
		t.Fatalf("a refused proposal was sent: %d creations, requests %+v", creating.Load(), requests)
	}
}

func TestRemoteQueuedResumeRefusesAMismatchedShape(t *testing.T) {
	f := newRequestKindFixture(t, "resume-shape")
	_, creating := countServerCalls(t)
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{"--json", "--dispatch-id", "shape-resume", "--kind", "wrap-up", "--base", strings.Repeat("a", 40), "--message", "Wrap up", f.task})
	})
	testassert.False(t, code != 2 || stdout != "", "exit %d\n%s\n%s", code, stdout, stderr)
	e := jsonError(t, stderr)
	testassert.False(t, e.Code != "usage", "error %+v", e)
	assertNotCreated(t, f, creating)
}

func droidHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return filepath.Join(home, ".factory", "sessions")
}

func writeDroidSession(t *testing.T, root, dir, id, header string) string {
	t.Helper()
	path := filepath.Join(root, dir, id+".jsonl")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o700))
	testassert.NoErr(t, os.WriteFile(path, []byte(header), 0o600))
	return path
}

func droidHeader(id, cwd string) string {
	return `{"type":"session_start","id":"` + id + `","title":"New Session","version":2,"cwd":"` + jsonPath(cwd) + `"}` + "\n"
}

func TestDroidSessionIsDiscoveredAfterStart(t *testing.T) {
	cfg := config.DefaultConfig()
	session, err := newAgentSession("droid", &process.AgentProgram{}, cfg)
	testassert.NoErr(t, err)
	testassert.False(t, session.Agent != "droid" || session.Reference != "", "session=%+v", session)
	def := config.AgentFor("droid").Session
	testassert.False(t, def.Mode != "hook:droid-sessions" || !config.SessionDiscoversAfterStart(&def) || !config.SessionPersistsAfterStart(&def) || config.SessionResolvesEmptyReference(&def) || config.SessionAllocatesBeforeStart(&def), "mode=%q", def.Mode)
}

func TestDroidSnapshotToleratesMissingRoot(t *testing.T) {
	droidHome(t)
	previous, err := droidSessionSnapshot(time.Second)
	testassert.False(t, err != nil || len(previous) != 0, "previous=%v err=%v", previous, err)
}

func TestDroidDiscoveryPicksTheNewSessionOfTheLaunchDirectory(t *testing.T) {
	root := droidHome(t)
	cwd, other := t.TempDir(), t.TempDir()
	writeDroidSession(t, root, "-project", "0d1c-old", droidHeader("0d1c-old", cwd))
	def := config.AgentFor("droid").Session
	budget := func(d time.Duration) time.Duration { return d }
	previous, err := sessionDiscoverSnapshot(&def, "task", true, nil, cwd, budget)
	testassert.NoErr(t, err)
	want := map[string]struct{}{"0d1c-old": {}}
	testassert.True(t, reflect.DeepEqual(previous, want), "previous=%v", previous)
	writeDroidSession(t, root, "-project", "1a2b-mine", droidHeader("1a2b-mine", cwd))
	writeDroidSession(t, root, "-other", "3c4d-other", droidHeader("3c4d-other", other))
	writeDroidSession(t, root, "-project", "5e6f-renamed", droidHeader("not-the-file-name", cwd))
	writeDroidSession(t, root, "-project", "7a8b-message", `{"type":"message","id":"7a8b-message"}`+"\n")
	writeDroidSession(t, root, "-project", "9c0d-garbage", "not json\n")
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "-project", "1a2b-mine.settings.json"), []byte("{}"), 0o600))
	got, err := runSessionDiscoverHook(&def, "task", previous, time.Now(), nil, cwd, budget)
	testassert.False(t, err != nil || got != "1a2b-mine", "got=%q err=%v", got, err)
}

func TestDroidDiscoveryRejectsSeveralNewSessions(t *testing.T) {
	root := droidHome(t)
	cwd := t.TempDir()
	writeDroidSession(t, root, "-project", "aaaa", droidHeader("aaaa", cwd))
	writeDroidSession(t, root, "-project", "bbbb", droidHeader("bbbb", cwd))
	testassert.ErrContains(t, testassert.ErrOf(discoverNewDroidSession(map[string]struct{}{}, cwd, time.Second)), "2")
}

func TestDroidDiscoveryTimesOutWithoutANewSession(t *testing.T) {
	root := droidHome(t)
	cwd := t.TempDir()
	writeDroidSession(t, root, "-project", "aaaa", droidHeader("aaaa", cwd))
	previousNow, previousSleep := nowFn, sleepFn
	t.Cleanup(func() { nowFn, sleepFn = previousNow, previousSleep })
	clock := time.Unix(1_800_000_000, 0)
	nowFn = func() time.Time { return clock }
	sleepFn = func(d time.Duration) { clock = clock.Add(d) }
	testassert.Err(t, testassert.ErrOf(discoverNewDroidSession(map[string]struct{}{"aaaa": {}}, cwd, time.Second)), "discovery bound an existing session")
}

func TestDroidScanRetriesAHeaderStillBeingWritten(t *testing.T) {
	root := droidHome(t)
	cwd := t.TempDir()
	header := droidHeader("cccc", cwd)
	path := writeDroidSession(t, root, "-project", "cccc", strings.TrimSuffix(header, "\n"))
	scan := &droidSessionScan{root: root, previous: map[string]struct{}{}, cwd: cwd, settled: map[string]struct{}{}}
	got, err := scan.Candidates(t.Context())
	testassert.False(t, err != nil || len(got) != 0, "partial header: got=%q err=%v", got, err)
	testassert.NoKey(t, scan.settled, "cccc", "a partial header must be read again")
	testassert.NoErr(t, os.WriteFile(path, []byte(header), 0o600))
	got, err = scan.Candidates(t.Context())
	testassert.False(t, err != nil || !reflect.DeepEqual(got, []string{"cccc"}), "complete header: got=%q err=%v", got, err)
}

func writeUnreadableDroidSession(t *testing.T, root, dir, id, cwd string) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file mode 0 does not deny reads on Windows or to root")
	}
	path := writeDroidSession(t, root, dir, id, droidHeader(id, cwd))
	testassert.NoErr(t, os.Chmod(path, 0))
}

func TestDroidDiscoveryReadsPastAnUnreadableSession(t *testing.T) {
	root := droidHome(t)
	cwd := t.TempDir()
	writeUnreadableDroidSession(t, root, "-project", "eeee", cwd)
	writeDroidSession(t, root, "-project", "ffff", droidHeader("ffff", cwd))
	got, err := discoverNewDroidSession(map[string]struct{}{}, cwd, time.Second)
	testassert.False(t, err != nil || got != "ffff", "got=%q err=%v", got, err)
}

func TestDroidDiscoveryReportsTheReadErrorWithoutASession(t *testing.T) {
	root := droidHome(t)
	cwd := t.TempDir()
	writeUnreadableDroidSession(t, root, "-project", "eeee", cwd)
	previousNow, previousSleep := nowFn, sleepFn
	t.Cleanup(func() { nowFn, sleepFn = previousNow, previousSleep })
	clock := time.Unix(1_800_000_000, 0)
	nowFn = func() time.Time { return clock }
	sleepFn = func(d time.Duration) { clock = clock.Add(d) }
	testassert.ErrIs(t, testassert.ErrOf(discoverNewDroidSession(map[string]struct{}{}, cwd, time.Second)), os.ErrPermission)
}

func TestDroidScanSettlesSessionsOfOtherDirectories(t *testing.T) {
	root := droidHome(t)
	cwd := t.TempDir()
	writeDroidSession(t, root, "-other", "dddd", droidHeader("dddd", t.TempDir()))
	scan := &droidSessionScan{root: root, previous: map[string]struct{}{}, cwd: cwd, settled: map[string]struct{}{}}
	got, err := scan.Candidates(t.Context())
	testassert.False(t, err != nil || len(got) != 0, "got=%q err=%v", got, err)
	testassert.HasKey(t, scan.settled, "dddd", "a session of another directory is never read again")
}

func TestExecutionTierRoutingAndFallbacks(t *testing.T) {
	cases := []struct {
		name string
		size string
		text string
		want string
	}{
		{
			name: "routine",
			size: "small",
			text: "# Card\n\n- TYPE: Chore\n- SIZE: small\n- DIFFICULTY: routine\n- RISK: low\n- SCALE: S\n",
			want: "routine",
		},
		{
			name: "standard",
			size: "small",
			text: "# Card\n\n- TYPE: Feature\n- SIZE: small\n- DIFFICULTY: standard\n- RISK: medium\n- SCALE: M\n",
			want: "standard",
		},
		{
			name: "hard",
			size: "large",
			text: "# Card\n\n- TYPE: Feature\n- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n",
			want: "hard",
		},
		{
			name: "frontier",
			size: "large",
			text: "# Card\n\n- TYPE: Feature\n- SIZE: large\n- DIFFICULTY: frontier\n- RISK: critical\n- SCALE: L\n",
			want: "frontier",
		},
		{
			name: "legacy_large",
			size: "large",
			text: "# Legacy Large\n\n- TYPE: Feature\n- SIZE: large\n",
			want: "hard",
		},
		{
			name: "legacy_small",
			size: "small",
			text: "# Legacy Small\n\n- TYPE: Chore\n- SIZE: small\n",
			want: "standard",
		},
		{
			name: "empty_difficulty_falls_back_to_size_large",
			size: "large",
			text: "# Empty Diff\n\n- TYPE: Feature\n- SIZE: large\n- DIFFICULTY:\n- RISK: high\n- SCALE: M\n",
			want: "hard",
		},
		{
			name: "empty_difficulty_falls_back_to_size_small",
			size: "small",
			text: "# Empty Diff Small\n\n- TYPE: Chore\n- SIZE: small\n- DIFFICULTY:\n- RISK: low\n- SCALE: S\n",
			want: "standard",
		},
		{
			name: "invalid_difficulty_falls_back_to_size",
			size: "small",
			text: "# Invalid Diff\n\n- TYPE: Chore\n- SIZE: small\n- DIFFICULTY: bogus\n- RISK: low\n- SCALE: S\n",
			want: "standard",
		},
	}

	cfg := envConfig("codex", "tmux", map[string]string{"routine": "cursor", "standard": "claude", "hard": "codex", "frontier": "agy"})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := executionTier(tc.size, tc.text)
			testassert.Eq(t, got, tc.want, "executionTier")
			choice, err := resolveExecution(cfg, tc.text, got, "", execStart)
			testassert.NoErr(t, err, "resolveExecution(%s): %v", got, err)
			wantAgent := cfg.KanbanAgents[tc.want]
			testassert.Eq(t, choice.Agent, wantAgent, "agent")
		})
	}
}

func TestLegacyReceiptReplayMapsTierFromSize(t *testing.T) {
	for _, tc := range []struct {
		size, wantTier string
	}{
		{"large", "hard"},
		{"small", "standard"},
	} {
		raw := testkit.MarshalJSON(t, map[string]any{"TaskID": "20261208-legacy-task", "Size": tc.size, "Agent": "codex", "Launcher": "tmux", "Target": terminal.Target{}})
		journal := &remote.ActionJournal{
			Path:  "/tmp/j.json",
			Value: remote.LocalAction{TaskID: "20261208-legacy-task", ExecutionID: "exec-1", Result: raw},
		}
		res, err := completedRemoteLaunch(journal)
		testassert.NoErr(t, err, "%s: %v", tc.size, err)
		testassert.Eq(t, res.Tier, tc.wantTier)
	}
}

func TestScaleAgentLabelAcrossLocales(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	cases := []struct {
		lang      string
		wantLabel string
	}{
		{"en", "size="},
		{"cn", "SIZE="},
		{"ja", "SIZE="},
	}
	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			config.ApplyLanguageArgument([]string{"--lang", tc.lang})
			out := tLaunchScaleAgent("20261208-example-task", "large", "frontier", "agy")
			testassert.Contains(t, out, tc.wantLabel, "lang")
			testassert.Contains(t, out, "tier=frontier", "lang=%s output %q missing tier=frontier", tc.lang, out)
		})
	}
}

func tLaunchScaleAgent(taskID, size, tier, agent string) string {
	scale := size
	if id, ok := map[string]string{"large": "launch.large_task", "small": "launch.small_task"}[size]; ok {
		scale = t(id)
	}
	return t("launch.scale_agent", t("launch.started"), taskID, scale, tier, agent)
}

func TestLaunchResultJSONIncludesTier(t *testing.T) {
	res := launchResult{
		Action: "start",
		TaskID: "20261208-example-task",
		Size:   "large",
		Tier:   "frontier",
		Agent:  "agy",
	}
	data := testkit.MarshalJSON(t, res)
	decoded := testkit.UnmarshalJSON[map[string]any](t, data)
	testassert.False(t, decoded["tier"] != "frontier" || decoded["size"] != "large", "decoded=%v", decoded)
	testassert.
		Eq(t, board.PinSourceConfig("frontier"), "config:frontier", "PinSourceConfig")
}

type stubReceiptReader struct {
	action remote.LocalAction
	found  bool
}

func (s stubReceiptReader) PeekAction(kind string, _ any) (remote.LocalAction, bool, error) {
	if kind == "task-launch" && s.found {
		return s.action, true, nil
	}
	return remote.LocalAction{}, false, nil
}

func TestReportNativeReceiptReplaysTierAndSizeText(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"--lang", "en"})

	rawChild := testkit.MarshalJSON(t, taskLaunchReceipt{TaskID: "20261208-frontier-task", Size: "large", Tier: "frontier", Agent: "codex", Launcher: "herdr-core"})
	reader := stubReceiptReader{
		found:  true,
		action: remote.LocalAction{TaskID: "20261208-frontier-task", Phase: "complete", Result: rawChild},
	}
	card := api.Task{TaskID: "20261208-frontier-task"}
	saved := nativeResumeIntent{Input: remoteLaunchInput{Agent: "codex"}}

	code, stdout, stderr := commandtest.Capture(func() int {
		return reportNativeReceipt(reader, card, saved)
	})
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q stdout=%q", code, stderr, stdout)
	testassert.Contains(t, stdout, "already confirmed", "expected historical receipt notice,")
	testassert.False(t, !strings.Contains(stdout, "tier=frontier") || !strings.Contains(stdout, "codex"), "expected tier and agent line in replayed text, got %q", stdout)
}

package launch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

func TestLaunchDiagnosticIdentityAndSummary(t *testing.T) {
	resetLang(t)
	for _, language := range []string{"en", "cn", "ja"} {
		config.ApplyLanguageArgument([]string{"kander", "--lang", language})
		hint := config.Text("launch.failure_diagnostics", "launch.example", "/tmp/diagnostic.json")
		if !strings.Contains(hint, "launch.example") || !strings.Contains(hint, "/tmp/diagnostic.json") {
			t.Fatalf("untranslated diagnostic hint: %s", hint)
		}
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
			if code != tc.id || strings.Contains(summary, "UNIQUE_SCREEN") || err.PaneOutput != "UNIQUE_SCREEN" || err.Error() != config.Text(tc.id, tc.args...) {
				t.Fatalf("identity or summary: %s %s %+v", code, summary, err)
			}
		}
	}
	code, summary := launchFailureIdentity(launchError("launch.pane_ready_timeout", "configuration-error"))
	if code != "launch.pane_ready_timeout" || !strings.Contains(summary, "configuration-error") {
		t.Fatal("non-screen argument omitted from summary")
	}
	config.ApplyLanguageArgument([]string{"kander", "--lang", "cn"})
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errors.New("raw"), "launch.unclassified"},
		{&command.Failure{Code: "specific", Err: errors.New("raw")}, "specific"},
		{&Error{Message: "missing", Err: process.ErrExecutableNotFound}, CodeExecutableNotFound},
	} {
		if code, _ := launchFailureIdentity(tc.err); code != tc.want {
			t.Fatalf("code=%s want %s", code, tc.want)
		}
	}
}

func TestRollbackReasonKeepsTruncationMarker(t *testing.T) {
	for name, summary := range map[string]string{"ascii": strings.Repeat("x", 400), "multibyte": "a" + strings.Repeat("界", 200)} {
		t.Run(name, func(t *testing.T) {
			got := (&launchDiagnostics{phase: "prompt"}).rollbackReason(&Error{Code: "launch.example", Message: summary})
			if len(got) > 300 || !utf8.ValidString(got) || !strings.HasSuffix(got, "...") {
				t.Fatalf("rollback reason: %d bytes %q", len(got), got)
			}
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
				// No process is needed to exercise the no-container read boundary.
				plan.diagnostics.capture(plan, LaunchOutcome{}, cause)
			} else if err == nil || !b.stopped || b.closedBeforeRead {
				t.Fatalf("capture order: %v stopped=%t before=%t", err, b.stopped, b.closedBeforeRead)
			}
			screen := plan.diagnostics.screen
			switch mode {
			case "error":
				if screen.Text != "error-screen" || screen.Source != "error" || b.reads != 0 {
					t.Fatalf("screen: %+v", screen)
				}
			case "read":
				if screen.Text != "live-screen" || screen.Source != "read" {
					t.Fatalf("screen: %+v", screen)
				}
			default:
				if screen.Text != "" || !strings.HasPrefix(screen.MissingReason, mode) {
					t.Fatalf("screen: %+v", screen)
				}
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
			if err == nil || plan.diagnostics.phase != phaseRenameWait {
				t.Fatalf("failure phase: %v %s", err, plan.diagnostics.phase)
			}
			o := plan.diagnostics.observations
			if o.RenameSend.StartedAt.IsZero() || o.RenameSend.DurationMS != 250 || o.RenameSend.Error != "send warning" || o.ObserveCount < 2 || o.LastFacts.App != "sample" || o.LastFacts.Status != "idle" {
				t.Fatalf("observations: %+v", o)
			}
			if mode == "draft" && !o.DraftVisible {
				t.Fatal("draft not recorded")
			}
			if mode == "observe-error" && (o.ObserveErrors == 0 || o.LastObserveError != context.DeadlineExceeded.Error()) {
				t.Fatalf("errors: %+v", o)
			}
			if mode == "blocked" && o.BlockedReason != "needs trust" {
				t.Fatalf("blocker: %+v", o)
			}
		})
	}
}

func TestLaunchDiagnosticSanitizesEveryText(t *testing.T) {
	secret := "\x1b[31mhello\x1b[0m\x00\x1b]0;hidden\a\nghp_abcdefghijklmnopqrst\tend"
	r := remote.LaunchFailureRecord{Error: secret, Agent: secret, Observations: remote.LaunchObservations{RenameSend: remote.LaunchRenameSend{Error: secret}, LastObserveError: secret, BlockedReason: secret, LastFacts: remote.LaunchPaneFacts{App: secret, Status: secret}}, Screen: remote.LaunchScreen{Text: secret, MissingReason: secret}}
	sanitizeLaunchRecord(&r)
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "ghp_") || strings.Contains(string(data), "hidden") || strings.Contains(string(data), `\u001b`) || strings.Contains(string(data), `\u0000`) || !strings.Contains(r.Screen.Text, "\n[REDACTED]\t") {
		t.Fatalf("unclean record: %s", data)
	}
}

func mergedLaunchOutput(t *testing.T, run func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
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
			if lines[last] != "HOLD" || status != 3 {
				t.Fatalf("hold output: %s", output)
			}
			last--
		} else if status != 1 {
			t.Fatalf("status=%d", status)
		}
		if lines[last] != tTextDiagnostics(d) {
			t.Fatalf("final line: %s", output)
		}
	}
}
func tTextDiagnostics(d *diagnosticFailure) string {
	return t("launch.failure_diagnostics", d.code, d.path)
}

package launch

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
)

type readyDeadlineBackend struct {
	*renameTestBackend
	read func(context.Context) (string, error)
	fact func(context.Context) (terminal.PaneFacts, error)
	send func(context.Context)
}

func (b *readyDeadlineBackend) ReadOutput(ctx context.Context, conn terminal.Conn, pane string) (string, error) {
	if b.read != nil {
		return b.read(ctx)
	}
	return b.renameTestBackend.ReadOutput(ctx, conn, pane)
}
func (b *readyDeadlineBackend) PaneFacts(ctx context.Context, conn terminal.Conn, pane string) (terminal.PaneFacts, error) {
	if b.fact != nil {
		return b.fact(ctx)
	}
	return b.renameTestBackend.PaneFacts(ctx, conn, pane)
}
func (b *readyDeadlineBackend) DeliverText(ctx context.Context, conn terminal.Conn, pane, text string) error {
	if b.send != nil && strings.HasPrefix(text, "/rename ") {
		b.send(ctx)
	}
	return b.renameTestBackend.DeliverText(ctx, conn, pane, text)
}

func readyDeadlinePlan(t *testing.T) (LaunchPlan, *readyDeadlineBackend) {
	t.Helper()
	b := &readyDeadlineBackend{renameTestBackend: &renameTestBackend{
		name: "deadline-" + terminal.ProjectKey(t.TempDir()), programStatus: true, agentIdentity: true,
		screens: []string{"ready"}, facts: terminal.PaneFacts{Agent: "sample", AgentApp: "sample", AgentStatus: "idle"},
	}}
	terminal.Register(b)
	return LaunchPlan{Launcher: b.name, agent: "sample", programStatusApp: "sample", diagnostics: &launchDiagnostics{},
		Prompt: "task instruction", PromptDelivery: config.PromptDelivery{Mode: "argv", Ready: &config.PromptReady{Match: "ready", TimeoutMS: 15000}},
		rename: sessionRename{command: "/rename {name}"}, warning: func(string) {}}, b
}

func contextBudget(t *testing.T, ctx context.Context, want time.Duration) time.Duration {
	t.Helper()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("observation has no caller deadline")
	}
	remaining := time.Until(deadline)
	if remaining > want || remaining < want-100*time.Millisecond {
		t.Fatalf("caller budget = %v, want %v", remaining, want)
	}
	return remaining
}

func TestLaunchCommandCap(t *testing.T) {
	if launchCommandTimeout != 30*time.Second || probe.DefaultCommandTimeout != 10*time.Second {
		t.Fatalf("launch=%v probe=%v", launchCommandTimeout, probe.DefaultCommandTimeout)
	}
	previous := spawnRunnerWithin
	t.Cleanup(func() { spawnRunnerWithin = previous })
	var got time.Duration
	spawnRunnerWithin = func(timeout time.Duration) terminal.Runner {
		got = timeout
		return terminal.SpawnRunner
	}
	boundedSpawnConn(LaunchPlan{})
	if got != 30*time.Second {
		t.Fatalf("spawn command budget=%v", got)
	}
}

func TestReadyObservationDeadlines(t *testing.T) {
	for _, kind := range []string{"tui", "recognized", "program", "rename"} {
		for _, extended := range []bool{false, true} {
			t.Run(kind+"/"+map[bool]string{false: "default", true: "extended"}[extended], func(t *testing.T) {
				freezeClock(t)
				plan, b := readyDeadlinePlan(t)
				plan.extendedTimeouts = extended
				timeout := plan.launchTimeout(terminal.DefaultReadyTimeout)
				start := nowFn()
				deadline := start.Add(timeout)
				calls := 0
				hang := func(ctx context.Context) {
					calls++
					want := min(30*time.Second, deadline.Sub(nowFn()))
					if want <= 0 || ctx.Err() != nil {
						t.Fatal("observation started after its deadline")
					}
					remaining := contextBudget(t, ctx, want)
					// Advance the test clock as though this command waited for
					// cancellation. No wall-clock sleep is needed.
					sleepFn(remaining)
				}
				b.read = func(ctx context.Context) (string, error) { hang(ctx); return "", context.DeadlineExceeded }
				b.fact = func(ctx context.Context) (terminal.PaneFacts, error) {
					hang(ctx)
					return terminal.PaneFacts{}, context.DeadlineExceeded
				}
				var err error
				switch kind {
				case "tui":
					_, err = waitAgentTUI(plan, LaunchOutcome{Pane: "pane"})
				case "recognized":
					b.programStatus = false
					waitAgentRecognized(plan, LaunchOutcome{Pane: "pane"}, deadline)
				case "program":
					err = waitProgramStatus(plan, LaunchOutcome{Pane: "pane"})
				case "rename":
					p, probeErr := newRenameProbe(plan, LaunchOutcome{Pane: "pane"}, "label")
					if probeErr != nil {
						t.Fatal(probeErr)
					}
					_, err = p.waitReady(true, func(string) bool { return true })
				}
				if kind != "recognized" && err == nil {
					t.Fatal("hung observation succeeded")
				}
				if elapsed := nowFn().Sub(start); calls == 0 || elapsed < timeout || elapsed > timeout+notifyPollInterval {
					t.Fatalf("wait=%v budget=%v calls=%d", elapsed, timeout, calls)
				}
			})
		}
	}
}

func TestRenamePostCompletionWait(t *testing.T) {
	resetLang(t)
	for _, scenario := range []string{"busy-then-ready", "read-errors-then-ready", "draft", "late-echo", "failed-send-echo", "after-argv", "pane"} {
		for _, extended := range []bool{false, true} {
			t.Run(scenario+"/"+map[bool]string{false: "default", true: "extended"}[extended], func(t *testing.T) {
				freezeClock(t)
				plan, b := readyDeadlinePlan(t)
				plan.extendedTimeouts = extended
				var warnings []string
				plan.warning = func(s string) { warnings = append(warnings, s) }
				start := nowFn()
				outcome := LaunchOutcome{Container: "window", Pane: "pane"}
				b.send = func(ctx context.Context) { contextBudget(t, ctx, 30*time.Second) }
				if scenario == "late-echo" || scenario == "failed-send-echo" {
					plan.rename.Complete = "renamed {name}"
				}
				if scenario == "failed-send-echo" {
					b.sendErr = errors.New("send failed")
				}
				if scenario == "after-argv" {
					plan.rename.AfterArgv = true
				}
				if scenario == "pane" {
					plan.PromptDelivery.Mode = "pane"
				}
				waitReads := 0
				b.read = func(context.Context) (string, error) {
					if plan.diagnostics.phase == phaseRenameWait {
						waitReads++
					}
					if len(b.delivered) == 0 {
						return "ready", nil
					}
					if scenario == "read-errors-then-ready" && nowFn().Sub(start) < 4*time.Second {
						return "", errors.New("read unavailable")
					}
					if scenario == "draft" || scenario == "pane" || scenario == "after-argv" {
						return "ready\n/rename label", nil
					}
					if nowFn().Sub(start) >= 4*time.Second && (scenario == "late-echo" || scenario == "failed-send-echo") {
						return "ready\n/rename label\nrenamed label", nil
					}
					return "ready", nil
				}
				b.fact = func(context.Context) (terminal.PaneFacts, error) {
					facts := b.facts
					if len(b.delivered) > 0 && nowFn().Sub(start) < 4*time.Second {
						facts.AgentStatus = "working"
					}
					return facts, nil
				}
				var err error
				if scenario == "after-argv" {
					err = renameAgentSession(plan, outcome, "label")
				} else {
					err = completePaneDelivery(plan, outcome, "label")
				}
				fails := scenario == "draft" || scenario == "failed-send-echo" || scenario == "pane"
				if fails {
					var failure *Error
					if !errors.As(err, &failure) || failure.Code != "launch.pane_ready_timeout" {
						t.Fatalf("error=%v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
				wantSends := []string{"/rename label"}
				if !fails && scenario != "after-argv" {
					wantSends = append(wantSends, plan.Prompt)
				}
				if !slices.Equal(b.delivered, wantSends) || !slices.Equal(warnings, []string{config.Text("launch.rename_unconfirmed")}) {
					t.Fatalf("sends=%q warnings=%q", b.delivered, warnings)
				}
				elapsed := nowFn().Sub(start)
				if scenario == "pane" || scenario == "after-argv" {
					if waitReads != 0 || elapsed != renameCompletionBudget {
						t.Fatalf("unexpected post-completion wait: reads=%d elapsed=%v", waitReads, elapsed)
					}
					if fails && plan.diagnostics.phase != phaseRenameComplete {
						t.Fatalf("phase=%s", plan.diagnostics.phase)
					}
				} else if fails {
					want := renameCompletionBudget + plan.launchTimeout(terminal.DefaultReadyTimeout)
					if elapsed != want || waitReads == 0 || plan.diagnostics.phase != phaseRenameWait || !plan.diagnostics.observations.DraftVisible {
						t.Fatalf("elapsed=%v want=%v reads=%d diagnostics=%+v", elapsed, want, waitReads, plan.diagnostics)
					}
				} else if waitReads == 0 || elapsed < 4*time.Second || elapsed >= 4*time.Second+notifyPollInterval {
					t.Fatalf("readiness not awaited: reads=%d elapsed=%v", waitReads, elapsed)
				}
				if scenario == "read-errors-then-ready" {
					o := plan.diagnostics.observations
					if o.ObserveErrors == 0 || o.LastObserveError != "read unavailable" || o.LastFacts.Status != "idle" {
						t.Fatalf("observations=%+v", o)
					}
				}
			})
		}
	}
}

func TestRenameDoesNotQueryFactsAfterReadCancellation(t *testing.T) {
	plan, b := readyDeadlinePlan(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b.read = func(context.Context) (string, error) {
		cancel()
		return "ready", nil
	}
	b.fact = func(context.Context) (terminal.PaneFacts, error) {
		t.Fatal("facts command started after the read exhausted the context")
		return terminal.PaneFacts{}, nil
	}
	p, err := newRenameProbe(plan, LaunchOutcome{Pane: "pane"}, "label")
	if err != nil {
		t.Fatal(err)
	}
	_, ready, _, ok := p.observe(ctx)
	if !ok || ready || plan.diagnostics.observations.LastObserveError != context.Canceled.Error() {
		t.Fatalf("ready=%t ok=%t observations=%+v", ready, ok, plan.diagnostics.observations)
	}
}

package launch

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/spf13/cobra"
)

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
				definition := config.AgentFor(nil, "codex")
				plan := LaunchPlan{Launcher: "tmux-session", agent: "codex", rename: sessionRename{RenameDelivery: *definition.RenameDelivery}, PromptDelivery: *definition.PromptDelivery}
				d := &launchDiagnostics{phase: phaseSession, screen: remote.LaunchScreen{Text: codexTrustScreen, Source: "read"}}
				var warnings []string
				failure := d.persist(session, credential, plan, LaunchOutcome{}, "start", false, outcome, errors.New("session discovery timed out"), &warnings)
				failure.err = errors.New("session discovery timed out")
				if d.observations.BlockedReason != definition.RenameDelivery.Blocked[0].Reason {
					t.Fatalf("observations=%+v", d.observations)
				}
				if writeFailure {
					if failure.path != "" || len(warnings) != 1 {
						t.Fatalf("failure=%+v warnings=%v", failure, warnings)
					}
				} else {
					data, err := os.ReadFile(failure.path)
					var record remote.LaunchFailureRecord
					if err != nil || json.Unmarshal(data, &record) != nil || record.Schema != 1 || record.Phase != phaseSession || record.Launcher != "tmux-session" || record.Observations.BlockedReason != d.observations.BlockedReason {
						t.Fatalf("record=%s error=%v", data, err)
					}
				}
				if outcome == "rolled_back" {
					if !strings.Contains(failure.dialog, definition.RenameDelivery.Blocked[0].Remedy) {
						t.Fatalf("remedy=%s", failure.dialog)
					}
				} else if strings.Contains(failure.dialog, "kander start") || !strings.Contains(failure.dialog, "Answer it in the pane") {
					t.Fatalf("unresolved=%s", failure.dialog)
				}
				if strings.Contains(failure.dialog, "/tmp/claude-1000") {
					t.Fatal("screen content entered the hint")
				}
				output := mergedLaunchOutput(t, func() { exitLaunch(failure) })
				lines := strings.Split(strings.TrimSpace(output), "\n")
				if !strings.Contains(output, failure.dialog) {
					t.Fatalf("no dialog: %s", output)
				}
				if !writeFailure && lines[len(lines)-1] != tTextDiagnostics(failure) {
					t.Fatalf("diagnostics not last: %s", output)
				}
				c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error { return command.Exit(exitLaunch(failure)) }}
				code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(c, "--json") })
				var object struct {
					Error   struct{ Code, Message string }
					Notices []struct{ Code, Message string }
				}
				if code != 1 || stdout != "" || json.Unmarshal([]byte(stderr), &object) != nil || object.Error.Code != "failed" || object.Error.Message != "session discovery timed out" {
					t.Fatalf("error changed: %d %s %s", code, stdout, stderr)
				}
				if len(object.Notices) == 0 || object.Notices[0].Code != "launch_blocked_dialog" || object.Notices[0].Message != failure.dialog {
					t.Fatalf("notices=%s", stderr)
				}
				if !writeFailure && object.Notices[len(object.Notices)-1].Code != "launch_diagnostics" {
					t.Fatalf("notices=%s", stderr)
				}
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
	if !strings.Contains(hint, root) || !strings.Contains(hint, "same kander command again") || !strings.Contains(hint, "Codex") {
		t.Fatalf("fallback=%s", hint)
	}
	if d.classifyDialog(plan, root, "rolled_back") != "" {
		t.Fatal("already reported blocker repeated")
	}
	d = &launchDiagnostics{screen: remote.LaunchScreen{Text: "ordinary output"}}
	if d.classifyDialog(plan, root, "rolled_back") != "" || d.observations.BlockedReason != "" {
		t.Fatal("ordinary output classified")
	}
}

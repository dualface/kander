package launch

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/spf13/cobra"
)

type titleBackend struct {
	terminal.Backend
	mu      sync.Mutex
	created []createdContainer
	placed  []createdContainer
	warning string
}

type createdContainer struct{ title, label string }

func (b *titleBackend) Name() string { return "title-test" }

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

func wantPlacement(t *testing.T, probe *titleBackend, prefix string) {
	t.Helper()
	testassert.False(t, len(probe.created) != 1 || len(probe.placed) != 1 || probe.created[0] != probe.placed[0], "created=%+v placed=%+v", probe.created, probe.placed)
	testassert.Eq(t, probe.created[0].title, "", "title")
	label := probe.created[0].label
	testassert.True(t, strings.HasPrefix(label, prefix), "label=%q, want prefix %q", label, prefix)
}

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

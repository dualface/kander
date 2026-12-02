package launch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// Sentences of a launch task file that tell the prompts apart, and the parts
// that remoteLaunch adds around the rendered body.
const (
	resumedContextSentence = "This session continues with its earlier context in a new execution generation."
	resumedCheckClause     = "check the Git history and status of the current worktree"
	freshSessionSentence   = "this is a fresh session without its context."
	serverReadPrefix       = "Read the current task from the configured server before writing. The embedded card is a pre-handoff snapshot. Reconcile existing receipts and pending external effects before continuing; never repeat an already accepted or completed action blindly.\n\n"
	generationNote         = "\n\nThe current directory is the worktree and branch prepared for this execution generation. Use this worktree for implementation and keep all predecessor worktrees intact. Task documents and execution authority belong to the configured server project; do not create a local kanban directory.\n"
	earlierGenerationNote  = "Your earlier context may name the worktree and branch of an earlier generation; keep them intact and work only in the current directory."
)

// requireLaunchPrompt checks the task file and the one-line instruction of the
// last launch, a native resume or a takeover of task. continued says that the
// launch resumed the recorded session. It returns the agent command.
func requireLaunchPrompt(t *testing.T, task string, continued bool) string {
	t.Helper()
	command := lastCommand(t, filepath.Dir(os.Getenv("KANBAN_TMUX_LOG")))
	if line := "'Resume Kanban task " + task + "; full instructions are in the UTF-8 task file at "; !strings.Contains(command, line) {
		t.Fatalf("the one-line instruction changed: %s", command)
	}
	taskFile := taskFileFromCommand(t, command)
	t.Cleanup(func() { _ = os.Remove(taskFile) })
	body := mustRead(t, taskFile)
	want := []string{serverReadPrefix, generationNote}
	var unwanted []string
	if continued {
		want = append(want, "Resume Kanban task "+task+".", resumedContextSentence, resumedCheckClause, earlierGenerationNote)
		unwanted = []string{"fresh session"}
	} else {
		want = append(want, "Take over Kanban task "+task+".", freshSessionSentence)
		unwanted = []string{resumedContextSentence, earlierGenerationNote}
	}
	for _, text := range want {
		if !strings.Contains(body, text) {
			t.Fatalf("task file lacks %q:\n%s", text, body)
		}
	}
	for _, text := range unwanted {
		if strings.Contains(body, text) {
			t.Fatalf("task file carries %q:\n%s", text, body)
		}
	}
	return command
}

func TestNativeResumeThatContinuesTheSessionUsesTheResumePrompt(t *testing.T) {
	skipOnWindows(t)
	_, prior := resumeStoppedExecutor(t, "native-resume-prompt", nil)
	command := requireLaunchPrompt(t, prior.TaskID, true)
	reference, ok := strings.CutPrefix(prior.Session, "claude ")
	if !ok || reference == "" {
		t.Fatalf("the stopped execution records no claude session: %q", prior.Session)
	}
	if !strings.Contains(command, "--resume") || !strings.Contains(command, reference) {
		t.Fatalf("the agent command does not resume %s: %s", reference, command)
	}
}

func TestNativeResumeOfANoneSessionAgentUsesTheTakeoverPrompt(t *testing.T) {
	skipOnWindows(t)
	_, prior := resumeStoppedExecutor(t, "native-prompt-none", &config.AgentSessionDefinition{Mode: "none"})
	requireLaunchPrompt(t, prior.TaskID, false)
}

// A takeover keeps the takeover body, with nothing of a continued session.
func TestTakeoverKeepsTheTakeoverTaskFile(t *testing.T) {
	skipOnWindows(t)
	service, card, _ := remoteGitFixture(t, "takeover-prompt")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g1"))
	if _, err := StartRemote("claude", "tmux", card.TaskID); err != nil {
		t.Fatal(err)
	}
	markRemoteExecutorStopped(t, service, card.TaskID)
	current, err := service.Project.Show(t.Context(), card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := currentInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := takeoverAgentPrompt(card.TaskID, "Continue after the stop", paths, "claude", current.State, current.Text)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := captureTaskFile(t)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g2"))
	if code := RunResumeRemote([]string{card.TaskID, "--agent", "claude", "--decision", "Take over the stopped executor", "--message", "Continue after the stop"}); code != 0 {
		t.Fatalf("takeover exit %d", code)
	}
	if want := serverReadPrefix + rendered + generationNote; *body != want {
		t.Fatalf("takeover task file:\n%s\nwant:\n%s", *body, want)
	}
	if command := requireLaunchPrompt(t, card.TaskID, false); strings.Contains(command, "--resume") {
		t.Fatalf("the takeover resumes a session: %s", command)
	}
}

package launch

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/remote"
)

const nativeResumeNewSessionKey = "launch.native_resume_new_session"

func TestNativeResumeNewSessionTextNamesTheAgent(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			text := i18n.Text(lang, nativeResumeNewSessionKey, "opencode")
			if text == nativeResumeNewSessionKey || !strings.Contains(text, "opencode") {
				t.Fatalf("the text lacks the agent name: %s", text)
			}
		})
	}
}

// resumeStoppedExecutor starts a card with the given claude session definition,
// marks its executor stopped, resumes it natively with --json, and returns the
// launch_warning messages of the resume and the credential of the stopped
// execution.
func resumeStoppedExecutor(t *testing.T, slug string, session *config.AgentSessionDefinition) ([]string, remote.Credential) {
	t.Helper()
	service, card, _ := remoteGitFixture(t, slug)
	cfg, err := loadEffective()
	if err != nil {
		t.Fatal(err)
	}
	if session != nil {
		cfg.Agents = map[string]config.AgentDefinition{"claude": {Session: session}}
	}
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g1"))
	if _, err := StartRemote("claude", "tmux", card.TaskID); err != nil {
		t.Fatal(err)
	}
	prior := markRemoteExecutorStopped(t, service, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g2"))
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{"--json", card.TaskID, "--message", "Continue after the stop"})
	})
	if code != 0 {
		t.Fatalf("resume: code=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	current, found, err := service.Credential(card.TaskID)
	if err != nil || !found || current.Generation != prior.Generation+1 {
		t.Fatalf("the resume started no new generation: %+v %v", current, err)
	}
	var result struct {
		Notices []command.Notice `json:"notices"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("result: %v\n%s", err, stdout)
	}
	var warnings []string
	for _, notice := range result.Notices {
		if notice.Code == "launch_warning" {
			warnings = append(warnings, notice.Message)
		}
	}
	return warnings, prior
}

func TestNativeResumeOfNoneSessionAgentWarnsAboutTheNewSession(t *testing.T) {
	skipOnWindows(t)
	warnings, _ := resumeStoppedExecutor(t, "native-resume-none", &config.AgentSessionDefinition{Mode: "none"})
	want := config.Text(nativeResumeNewSessionKey, "claude")
	count := 0
	for _, message := range warnings {
		if message == want {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("launch warnings %q, want exactly one %q", warnings, want)
	}
}

func TestNativeResumeOfResumableAgentDoesNotWarnAboutANewSession(t *testing.T) {
	skipOnWindows(t)
	warnings, _ := resumeStoppedExecutor(t, "native-resume-resumable", nil)
	if want := config.Text(nativeResumeNewSessionKey, "claude"); slices.Contains(warnings, want) {
		t.Fatalf("a resumable agent warned about a new session: %q", warnings)
	}
}

// A resume request for an agent without a restorable session expands the start
// template without a session reference instead of failing.
func TestResumeArgumentsOfNoneSessionAgentUseTheStartTemplate(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents = map[string]config.AgentDefinition{"claude": {Session: &config.AgentSessionDefinition{Mode: "none"}}}
	session := AgentSession{Agent: "claude", Reference: "terminal-marker"}
	start, err := expandAgentInvocation("claude", "model", "high", session, false, cfg)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := expandAgentInvocation("claude", "model", "high", session, true, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(resumed, start) || slices.Contains(resumed, "terminal-marker") || slices.Contains(resumed, "--resume") {
		t.Fatalf("resume arguments %q, want the start arguments %q without a session reference", resumed, start)
	}
}

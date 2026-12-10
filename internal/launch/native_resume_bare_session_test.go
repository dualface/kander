package launch

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/remote"
)

const (
	bareResumeUnmatchedKey   = "launch.native_resume_new_session_unmatched"
	bareResumeAmbiguousKey   = "launch.native_resume_new_session_ambiguous"
	bareResumeScanFailedKey  = "launch.native_resume_new_session_scan_failed"
	bareResumeUnprovableKey  = "launch.native_resume_new_session_unprovable"
	resumeReferenceMissingID = "launch.resume_session_reference_missing"
)

// resumableAgent reports whether the session provider of agent under cfg can
// resume a session.
func resumableAgent(t *testing.T, cfg *config.Config, agent string) bool {
	t.Helper()
	session := config.AgentFor(agent).Session
	provider, err := sessionProviderFor(cfg, agent, &session)
	if err != nil {
		t.Fatal(err)
	}
	return provider.Resumable()
}

func TestResumeArgumentsRequireASessionReference(t *testing.T) {
	cfg := config.DefaultConfig()
	tested := 0
	for _, agent := range config.ExecutionAgents {
		if !resumableAgent(t, cfg, agent) {
			continue
		}
		tested++
		t.Run(agent, func(t *testing.T) {
			args, err := expandAgentInvocation(agent, "model", "high", AgentSession{Agent: agent}, true, cfg)
			if err == nil || args != nil {
				t.Fatalf("args=%q err=%v, want an error and no arguments", args, err)
			}
			args, err = expandAgentInvocation(agent, "model", "high", AgentSession{Agent: agent, Reference: "session-id"}, true, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(args, "session-id") || slices.Contains(args, "") {
				t.Fatalf("args=%q, want session-id and no empty argument", args)
			}
		})
	}
	if tested == 0 {
		t.Fatal("no built-in agent is resumable")
	}
}

func TestBareSessionResumeTextsNameTheirFacts(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			const task, agent = "20261203-example-task", "codex"
			for key, extra := range map[string]string{
				bareResumeUnmatchedKey:  "",
				bareResumeAmbiguousKey:  "7",
				bareResumeScanFailedKey: "rollout directory unreadable",
				bareResumeUnprovableKey: "",
			} {
				args := []any{task, agent}
				if extra != "" {
					args = append(args, extra)
				}
				text := i18n.Text(lang, key, args...)
				if text == key || !strings.Contains(text, task) || !strings.Contains(text, agent) || !strings.Contains(text, extra) {
					t.Fatalf("%s lacks the task, the agent, or %q: %s", key, extra, text)
				}
			}
			text := i18n.Text(lang, resumeReferenceMissingID, agent)
			if text == resumeReferenceMissingID || !strings.Contains(text, agent) {
				t.Fatalf("the guard text lacks the agent name: %s", text)
			}
		})
	}
}

// bareCodexExecution starts a Codex execution on a launcher that neither marks
// the pane nor reports the session, so SESSION records only codex, and marks
// its executor stopped. The fake terminal writes no rollout of its own; each
// test writes the rollouts it needs. prepare runs in the first generation
// worktree before the stop.
func bareCodexExecution(t *testing.T, slug string, prepare func(worktree string)) (*remote.Session, string, remote.Credential) {
	t.Helper()
	skipOnWindows(t)
	launcher := registerCapsLauncher(t, "caps-unmarked-bare", unmarkedCaps)
	session, task, _ := remoteGitFixture(t, slug)
	t.Setenv("KANBAN_TMUX_SKIP_CODEX_ROLLOUT", "1")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	if _, err := StartRemote("codex", launcher, task.TaskID); err != nil {
		t.Fatal(err)
	}
	if facts := readRemoteSessionFacts(t, session, task.TaskID); facts.card != "codex" {
		t.Fatalf("card SESSION=%q, want codex", facts.card)
	}
	if prepare != nil {
		prepare(taskWorktreePath(t, task.TaskID, "g1"))
	}
	return session, task.TaskID, markRemoteExecutorStopped(t, session, task.TaskID)
}

// bareResume is what one native resume printed and ran.
type bareResume struct {
	warnings []string
	command  string
}

// resumeNatively runs a native resume of task on launcher in the worktree of
// generation and returns its launch warnings and the agent command.
func resumeNatively(t *testing.T, task, launcher, generation string) bareResume {
	t.Helper()
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task, generation))
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{"--json", task, "--launcher", launcher, "--message", "Continue after the stop"})
	})
	if code != 0 {
		t.Fatalf("resume exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	var result struct {
		Notices []command.Notice `json:"notices"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("result: %v\n%s", err, stdout)
	}
	var out bareResume
	for _, notice := range result.Notices {
		if notice.Code == "launch_warning" {
			out.warnings = append(out.warnings, notice.Message)
		}
	}
	out.command = lastCommand(t, filepath.Dir(os.Getenv("KANBAN_TMUX_LOG")))
	return out
}

// newSessionWarnings are the launch warnings that report a new session for a
// bare SESSION of task: every such text names the task and SESSION.
func (r bareResume) newSessionWarnings(task string) []string {
	var found []string
	for _, warning := range r.warnings {
		if strings.Contains(warning, task) && strings.Contains(warning, "SESSION") {
			found = append(found, warning)
		}
	}
	return found
}

func (r bareResume) requireWarning(t *testing.T, task, want string) {
	t.Helper()
	if found := r.newSessionWarnings(task); len(found) != 1 || strings.TrimSuffix(found[0], "\n") != want {
		t.Fatalf("new session warnings %q, want exactly %q", found, want)
	}
}

// requireNewSessionCommand checks that the agent command starts a session: no
// resume subcommand and no empty argument.
func (r bareResume) requireNewSessionCommand(t *testing.T) {
	t.Helper()
	if strings.Contains(r.command, "/codex resume ") {
		t.Fatalf("the agent command resumes a session: %s", r.command)
	}
	requireNoEmptyArgument(t, r.command)
}

func requireNoEmptyArgument(t *testing.T, command string) {
	t.Helper()
	for field := range strings.FieldsSeq(command) {
		if field == "''" || field == `""` {
			t.Fatalf("the agent command has an empty argument: %s", command)
		}
	}
}

// resumedSessions reads the session of the card, the execution record, and the
// credential after a resume. A native resume leaves two task-launch receipts,
// so readRemoteSessionFacts, which reads the one receipt, does not apply.
func resumedSessions(t *testing.T, session *remote.Session, task string) (card, record string, credential remote.Credential) {
	t.Helper()
	current, err := session.Project.Show(t.Context(), task)
	if err != nil {
		t.Fatal(err)
	}
	execution, err := session.Project.ExecutionRecord(t.Context(), task)
	if err != nil {
		t.Fatal(err)
	}
	credential, found, err := session.Credential(task)
	if err != nil || !found {
		t.Fatalf("credential: found=%t err=%v", found, err)
	}
	return board.MetadataFrom(current.Text, board.FieldSession), execution.Session, credential
}

func requireResumedSession(t *testing.T, session *remote.Session, task string, old remote.Credential, want string) remote.Credential {
	t.Helper()
	card, record, credential := resumedSessions(t, session, task)
	if card != want || record != want || credential.Session != want {
		t.Fatalf("sessions card=%q record=%q credential=%q, want %q", card, record, credential.Session, want)
	}
	if credential.Generation != old.Generation+1 {
		t.Fatalf("credential generation=%d, want %d", credential.Generation, old.Generation+1)
	}
	return credential
}

// writeLaunchRolloutOf writes a rollout of the execution's launch: in its
// worktree, after its start, and whose first user message is the task's start
// instruction.
func writeLaunchRolloutOf(t *testing.T, credential remote.Credential, id string) {
	t.Helper()
	prompt := codexPromptPrefixes(credential.TaskID)[0] + " full instructions are in the task file."
	writeTestRollout(t, id, credential.Worktree, prompt, time.Now().UTC())
}

func TestNativeResumeContinuesTheProvenBareCodexSession(t *testing.T) {
	session, task, old := bareCodexExecution(t, "bare-codex-proven", nil)
	writeLaunchRolloutOf(t, old, "proven-codex-session")
	resumed := resumeNatively(t, task, "caps-unmarked-bare", "g2")
	if !strings.Contains(resumed.command, "/codex resume ") || !strings.Contains(resumed.command, " proven-codex-session ") && !strings.Contains(resumed.command, " proven-codex-session'") {
		t.Fatalf("the agent command does not resume the proven session: %s", resumed.command)
	}
	requireNoEmptyArgument(t, resumed.command)
	requireLaunchPrompt(t, task, true)
	requireResumedSession(t, session, task, old, "codex proven-codex-session")
	if found := resumed.newSessionWarnings(task); len(found) != 0 {
		t.Fatalf("a proven session warned about a new session: %q", found)
	}
}

func TestNativeResumeOfAnUnmatchedBareSessionStartsANewSession(t *testing.T) {
	binary := []byte{0, 1, 2, 0, 255, '\n'}
	session, task, old := bareCodexExecution(t, "bare-codex-unmatched", func(worktree string) {
		file := filepath.Join(worktree, "staged.txt")
		if err := os.WriteFile(file, []byte("staged version\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		lifecycleGit(t, worktree, "add", "staged.txt")
		if err := os.WriteFile(file, []byte("unstaged version\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(worktree, "untracked.bin"), binary, 0o600); err != nil {
			t.Fatal(err)
		}
	})
	resumed := resumeNatively(t, task, "caps-unmarked-bare", "g2")
	resumed.requireNewSessionCommand(t)
	resumed.requireWarning(t, task, config.Text(bareResumeUnmatchedKey, task, "codex"))
	requireLaunchPrompt(t, task, false)
	requireResumedSession(t, session, task, old, "codex")
	second := taskWorktreePath(t, task, "g2")
	if actual := lifecycleGit(t, second, "show", ":staged.txt"); actual != "staged version" {
		t.Fatalf("index in the new generation: %s", actual)
	}
	if actual, err := os.ReadFile(filepath.Join(second, "staged.txt")); err != nil || string(actual) != "unstaged version\n" {
		t.Fatalf("working content in the new generation: %q %v", actual, err)
	}
	if actual, err := os.ReadFile(filepath.Join(second, "untracked.bin")); err != nil || !bytes.Equal(actual, binary) {
		t.Fatalf("untracked bytes in the new generation: %q %v", actual, err)
	}
}

func TestNativeResumeOfAnAmbiguousBareSessionStartsANewSession(t *testing.T) {
	session, task, old := bareCodexExecution(t, "bare-codex-ambiguous", nil)
	writeLaunchRolloutOf(t, old, "first-codex-session")
	writeLaunchRolloutOf(t, old, "second-codex-session")
	resumed := resumeNatively(t, task, "caps-unmarked-bare", "g2")
	resumed.requireNewSessionCommand(t)
	resumed.requireWarning(t, task, config.Text(bareResumeAmbiguousKey, task, "codex", "2"))
	requireResumedSession(t, session, task, old, "codex")
}

func TestNativeResumeOfABareSessionWhoseLookupFailsStartsANewSession(t *testing.T) {
	session, task, old := bareCodexExecution(t, "bare-codex-scan-failed", nil)
	dir := filepath.Join(codexSessionsRoot(), filepath.FromSlash(time.Now().UTC().Format("2006/01/02")))
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, readErr := os.ReadDir(dir)
	if readErr == nil {
		t.Fatal("the rollout directory stayed readable")
	}
	resumed := resumeNatively(t, task, "caps-unmarked-bare", "g2")
	resumed.requireNewSessionCommand(t)
	resumed.requireWarning(t, task, config.Text(bareResumeScanFailedKey, task, "codex", readErr.Error()))
	requireResumedSession(t, session, task, old, "codex")
}

// unprovableCodex is the Codex provider without its adoption scan: it can
// resume and discover a session but cannot prove a past one.
type unprovableCodex struct{ sessionDiscoverer }

func TestNativeResumeOfABareSessionTheProviderCannotProveStartsANewSession(t *testing.T) {
	session, task, old := bareCodexExecution(t, "bare-codex-unprovable", nil)
	const mode = "hook:codex-rollout"
	original := sessionProviders[mode]
	sessionProviders[mode] = unprovableCodex{original.(sessionDiscoverer)}
	t.Cleanup(func() { sessionProviders[mode] = original })
	writeLaunchRolloutOf(t, old, "unprovable-codex-session")
	resumed := resumeNatively(t, task, "caps-unmarked-bare", "g2")
	resumed.requireNewSessionCommand(t)
	resumed.requireWarning(t, task, config.Text(bareResumeUnprovableKey, task, "codex"))
	requireResumedSession(t, session, task, old, "codex")
}

// provingRolloutWriter is codexRolloutWriter that keeps the adoption scan of
// the Codex provider, so a resume proves against the real rollouts and a new
// launch still finds the rollout the writer creates for it.
type provingRolloutWriter struct {
	codexRolloutWriter
	repairer sessionMarkerRepairer
}

func (w provingRolloutWriter) AdoptionScan(task, cwd, taskFile string, floor time.Time) (sessionScan, error) {
	return w.repairer.AdoptionScan(task, cwd, taskFile, floor)
}

// A bare session resumed on a launcher that marks the pane starts a new
// session and records the discovered id as a start does, so the next native
// resume passes the identity check and continues that session.
func TestNativeResumeOfABareSessionOnAMarkingLauncherRecordsTheNewSession(t *testing.T) {
	updates := observeExecutionUpdates(t, nil)
	session, task, old := bareCodexExecution(t, "bare-codex-marking", nil)
	marking := registerCapsLauncher(t, "caps-herdr-core-bare", herdrCoreCaps)
	const mode = "hook:codex-rollout"
	original := sessionProviders[mode]
	scans := new(int)
	sessionProviders[mode] = provingRolloutWriter{
		codexRolloutWriter: codexRolloutWriter{sessionDiscoverer: original.(sessionDiscoverer), t: t, scans: scans},
		repairer:           original.(sessionMarkerRepairer),
	}
	t.Cleanup(func() { sessionProviders[mode] = original })

	resumed := resumeNatively(t, task, marking, "g2")
	resumed.requireNewSessionCommand(t)
	resumed.requireWarning(t, task, config.Text(bareResumeUnmatchedKey, task, "codex"))
	want := "codex " + launchedCodexSession
	requireResumedSession(t, session, task, old, want)
	if marker := paneMarker(t, filepath.Dir(os.Getenv("KANBAN_TMUX_LOG"))); marker != launchedCodexSession {
		t.Fatalf("pane marker=%q, want %q", marker, launchedCodexSession)
	}
	var replaced []api.ExecutionUpdate
	for _, confirm := range updates.confirms() {
		if confirm.SessionAfter != "" {
			replaced = append(replaced, confirm)
		}
	}
	if len(replaced) != 1 || replaced[0].SessionBefore != "codex" || replaced[0].SessionAfter != want {
		t.Fatalf("session replacements=%+v, want one codex -> %s", replaced, want)
	}

	prior := markRemoteExecutorStopped(t, session, task)
	again := resumeNatively(t, task, marking, "g3")
	if identity := config.Text("launch.start_identity_changed"); slices.ContainsFunc(again.warnings, func(w string) bool { return strings.Contains(w, identity) }) {
		t.Fatalf("the next resume reported a changed identity: %q", again.warnings)
	}
	if !strings.Contains(again.command, "/codex resume ") || !strings.Contains(again.command, " "+launchedCodexSession+" ") && !strings.Contains(again.command, " "+launchedCodexSession+"'") {
		t.Fatalf("the next resume does not continue the new session: %s", again.command)
	}
	requireResumedSession(t, session, task, prior, want)
}

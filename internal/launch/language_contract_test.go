package launch

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// assertTaskLanguage checks that the language contract travels in the task file,
// while the delivered command ends at the task-file instruction.
func assertTaskLanguage(t *testing.T, command, taskFile, language string) {
	t.Helper()
	testassert.NotContains(t, command, "follow it exactly. ", "delivered line carries a suffix")
	body := mustRead(t, taskFile)
	testassert.Contains(t, body, `Hard requirement for every conversation related to this task: communicate with the user in "`+language+`".`, "task file lacks the")
}

// configuredAgentLanguage is the agent_language the prompt builders read from the test scope.
func configuredAgentLanguage(t *testing.T) string {
	t.Helper()
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	return cfg.AgentLanguage
}

func TestHeadedTaskFileInstructionEndsAtFileProtocol(t *testing.T) {
	paths := config.InstallPaths{RulesDir: filepath.Join(t.TempDir(), "rules")}
	for _, kind := range []string{"start", "resume", "takeover", "orchestrate", "triage", "refine", "result", "chat"} {
		line, err := headedTaskFileInstruction(paths, kind, "20260101-a-task", "dualface/kander#42", 2, "/tmp/task.md")
		testassert.NoErr(t, err)
		testassert.False(t, !strings.HasSuffix(line, "follow it exactly.") || strings.ContainsAny(line, "\r\n"), "%s line=%q", kind, line)
	}
}

func TestInvalidCardLanguageDeliversNoReminder(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	taskID, path := makeTodo(t, root, "reminder-invalid")
	replaceInFile(t, path, "- LANGUAGE: en\n", "- LANGUAGE: ja\x1b[0m\n")
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "claude", "", taskID) })))
	cmd := lastCommand(t, root)
	testassert.False(t, strings.Contains(cmd, "follow it exactly. ") || strings.Contains(cmd, "\x1b"), "an invalid card LANGUAGE reached the delivered line: %q", cmd)
}

func TestOrchestrateLanguageFallsBackToConfigWhenCardsDisagree(t *testing.T) {
	setupBoard(t)
	paths := config.InstallPaths{RulesDir: filepath.Join(t.TempDir(), "rules")}
	got, err := orchestrateLanguage([]string{"- LANGUAGE: ja\n", "- LANGUAGE: ja\n"}, paths)
	testassert.False(t, err != nil || got != "ja", "shared language=%q err=%v", got, err)
	if got, err := orchestrateLanguage([]string{"- LANGUAGE: ja\n", "- LANGUAGE: en\n"}, paths); err != nil || got != configuredAgentLanguage(t) {
		t.Fatalf("mixed languages=%q err=%v", got, err)
	}
}

func TestStartOrchestratorCarriesConfiguredLanguageForMixedCards(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	firstID, _ := makeTodo(t, root, "reminder-first")
	secondID, secondPath := makeBacklog(t, root, "reminder-second", true)
	replaceInFile(t, secondPath, "- LANGUAGE: en\n", "- LANGUAGE: ja\n")
	testassert.NoErr(t, testassert.ErrOf(startOrchestratorLocal(OrchestrateRequest{Root: root, References: []string{firstID, secondID}, Handover: "plan", Agent: "claude", Launcher: "tmux"})))
	cmd := lastCommand(t, root)
	assertTaskLanguage(t, cmd, taskFileFromCommand(t, cmd), configuredAgentLanguage(t))
}

func TestStartChatCarriesTheConfiguredLanguageContract(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	oldLoad := loadEffective
	loadEffective = func() (*config.Config, error) {
		cfg := envConfig("codex", "tmux", map[string]string{"large": "claude", "small": "codex"})
		cfg.ChatAgent, cfg.AgentLanguage = "claude", "fr"
		return cfg, nil
	}
	t.Cleanup(func() { loadEffective = oldLoad })
	testassert.NoErr(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "bonjour"})))
	cmd := lastCommand(t, root)
	taskFile := taskFileFromCommand(t, cmd)
	t.Cleanup(func() { _ = os.Remove(taskFile) })
	assertTaskLanguage(t, cmd, taskFile, "fr")
}

// Service snapshots must supply the frozen card language without local board reads.
func TestRemoteSnapshotLanguageContract(t *testing.T) {
	setupBoard(t)
	paths := config.InstallPaths{RulesDir: filepath.Join(t.TempDir(), "rules")}
	for _, mode := range []string{"refine", "result"} {
		t.Run(mode, func(t *testing.T) {
			request := issue.TriageLaunch{Root: filepath.Join(t.TempDir(), "absent-board"), CardID: "20261114-snapshot-task"}
			state := "backlog"
			request.RefineCard = mode == "refine"
			request.ResultSync = mode == "result"
			if request.ResultSync {
				state = "done"
			}
			request.CardSnapshot = &board.TaskSummary{TaskID: request.CardID, State: state, Document: "# Snapshot\n\n- LANGUAGE: ja\n"}
			body, err := triageAgentPrompt(request, paths)
			testassert.NoErr(t, err)
			testassert.Contains(t, body, `Hard requirement for every conversation related to this task: communicate with the user in "ja".`, "snapshot language contract missing")
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(request.Root))), "snapshot touched local board")
		})
	}
}

func lateFailureClock(t *testing.T) *atomic.Int64 {
	t.Helper()
	var offset atomic.Int64
	remoteFixtureNow = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }
	t.Cleanup(func() { remoteFixtureNow = nil })
	return &offset
}

// endStartAttempt uses real service transitions, including the generation fence.
// It can run in an HTTP handler, so errors use Errorf rather than Fatalf.
func endStartAttempt(t *testing.T, session *remote.Session, id, action string, offset *atomic.Int64) {
	t.Helper()
	credential, found, err := session.Credential(id)
	if err != nil || !found {
		t.Errorf("launch credential: found=%v err=%v", found, err)
		return
	}
	if action == "takeover" {
		offset.Store(int64(api.DefaultTTL + time.Minute))
		other, err := client.New(session.ServerURL, "host-b")
		if err != nil {
			t.Errorf("successor client: %v", err)
			return
		}
		_, err = other.Project(session.Info.ID).Takeover(t.Context(), "", id, api.ClaimRequest{
			BranchMode: "main-develop", PolicyRevision: session.PolicyRevision(), ClientID: "host-b",
			ExecutionID: "successor-execution", Owner: "codex", Decision: "test takeover",
			ExpectedGeneration: credential.Generation,
		})
		testassert.CheckNoErr(t, err, "takeover")
		return
	}
	state, err := session.Project.ExecutionState(t.Context(), id, *credential.Claim())
	if err != nil {
		t.Errorf("adoption state: %v", err)
		return
	}
	_, err = session.Project.Execution(t.Context(), "test-adoption", id, api.ExecutionUpdate{
		Action: api.ExecutionAdopt, ExpectedRevision: state.Task.Revision,
		ObservationTicket: state.ObservationTicket,
		Presence:          &api.AgentObservation{Status: "alive", ObservedAt: time.Now()}, Decision: "test adoption",
	}, *credential.Claim())
	testassert.CheckNoErr(t, err, "adopt")
}

func requireAttemptSuccessor(t *testing.T, session *remote.Session, id, action string) {
	t.Helper()
	if action == "takeover" {
		current, err := session.Project.Show(t.Context(), id)
		testassert.False(t, err != nil || current.Claim == nil || current.Claim.ExecutionID != "successor-execution", "successor claim: %+v %v", current.Claim, err)
	} else {
		credential, found, err := session.Credential(id)
		testassert.False(t, err != nil || !found, "adopted credential: %v %v", found, err)
		state, err := session.Project.ExecutionState(t.Context(), id, *credential.Claim())
		testassert.False(t, err != nil || state.Record.Status != board.ExecutionRunning, "adopted execution: %+v %v", state.Record, err)
	}
	requireNoLaunchDiagnostic(t, session, id)
}

func requireSupersededOutput(t *testing.T, id string, code int, stdout, stderr string) {
	t.Helper()
	testassert.False(t, code != 0 || !strings.Contains(stdout, "superseded: "+id) || strings.Contains(stdout+stderr, "started-unresolved"), "superseded command: code=%d stdout=%q stderr=%q", code, stdout, stderr)
}

func TestRemoteDeliveryUnknownSuperseded(t *testing.T) {
	skipOnWindows(t)
	for _, action := range []string{"adopt", "takeover"} {
		for _, command := range []bool{false, true} {
			t.Run(action+map[bool]string{false: "/result", true: "/command"}[command], func(t *testing.T) {
				offset := lateFailureClock(t)
				_, session, card, _, fakeRoot := remoteLifecycleFixture(t, "unknown-superseded")
				lateDiscoveryFailure(t, func() { endStartAttempt(t, session, card.TaskID, action, offset) })
				if command {
					code, stdout, stderr := commandtest.Capture(func() int {
						return RunStartRemote([]string{"--agent", "devin", "--launcher", "tmux", card.TaskID})
					})
					requireSupersededOutput(t, card.TaskID, code, stdout, stderr)
				} else {
					result, err := StartRemote("devin", "tmux", card.TaskID)
					testassert.False(t, err != nil || !result.Superseded, "result=%+v err=%v", result, err)
				}
				testassert.False(t, containerClosed(fakeRoot), "superseded start closed the executor")
				requireAttemptSuccessor(t, session, card.TaskID, action)
			})
		}
	}
}

func TestRemoteConfirmationRefusedAfterLaunch(t *testing.T) {
	skipOnWindows(t)
	for _, action := range []string{"adopt", "takeover", "revision-conflict"} {
		t.Run(action, func(t *testing.T) {
			offset := lateFailureClock(t)
			var session *remote.Session
			var id string
			end := sync.OnceFunc(func() { endStartAttempt(t, session, id, action, offset) })
			observed := observeExecutionUpdates(t, func(update api.ExecutionUpdate) bool {
				if update.Action != api.ExecutionConfirm {
					return false
				}
				if action == "revision-conflict" {
					return true
				}
				end()
				return false
			})
			_, sessionValue, card, _, fakeRoot := remoteLifecycleFixture(t, "confirm-superseded")
			session, id = sessionValue, card.TaskID
			code, stdout, stderr := commandtest.Capture(func() int {
				return RunStartRemote([]string{"--agent", "claude", "--launcher", "tmux", id})
			})
			testassert.NotEq(t, len(observed.confirms()), 0, "confirmation was not attempted")
			if action == "revision-conflict" {
				testassert.False(t, code != 3 || !strings.Contains(stdout, "started-unresolved"), "other refusal: %d %q %q", code, stdout, stderr)
			} else {
				requireSupersededOutput(t, id, code, stdout, stderr)
				requireAttemptSuccessor(t, session, id, action)
			}
			testassert.False(t, containerClosed(fakeRoot), "refused confirmation closed the executor")
		})
	}
}

func TestRemoteDeliveryUnknownStateRefusal(t *testing.T) {
	skipOnWindows(t)
	for _, code := range []string{api.CodeHeldByOther, api.CodeLeaseInvalid, api.CodeInternal} {
		t.Run(code, func(t *testing.T) {
			var active atomic.Bool
			remoteFixtureMiddleware = func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if active.Load() && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/execution") {
						w.Header().Set("Content-Type", "application/json")
						status := http.StatusConflict
						if code == api.CodeInternal {
							status = http.StatusInternalServerError
						}
						w.WriteHeader(status)
						_ = json.NewEncoder(w).Encode(api.Error{Code: code, Message: "injected state refusal"})
						return
					}
					next.ServeHTTP(w, r)
				})
			}
			t.Cleanup(func() { remoteFixtureMiddleware = nil })
			_, session, card, _, fakeRoot := remoteLifecycleFixture(t, "state-refusal")
			lateDiscoveryFailure(t, func() { active.Store(true) })
			result, err := StartRemote("devin", "tmux", card.TaskID)
			active.Store(false)
			if code == api.CodeInternal {
				requireUnresolved(t, err)
				testassert.Eq(t, exitLaunch(err), 3, "unresolved exit")
			} else if err != nil || !result.Superseded {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			testassert.False(t, containerClosed(fakeRoot), "state refusal closed the executor")
			testassert.NoErr(t, testassert.ErrOf(session.Project.Show(t.Context(), card.TaskID)))
		})
	}
}

func TestRemoteRejectedPanePromptSuperseded(t *testing.T) {
	skipOnWindows(t)
	for _, takeover := range []bool{false, true} {
		t.Run(map[bool]string{false: "unresolved", true: "takeover"}[takeover], func(t *testing.T) {
			offset := lateFailureClock(t)
			var session *remote.Session
			var id, log string
			var attempted atomic.Bool
			end := sync.OnceFunc(func() { endStartAttempt(t, session, id, "takeover", offset) })
			remoteFixtureMiddleware = func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if takeover && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/execution") {
						if _, err := os.Stat(log + ".prompt"); err == nil {
							attempted.Store(true)
							end()
						}
					}
					next.ServeHTTP(w, r)
				})
			}
			t.Cleanup(func() { remoteFixtureMiddleware = nil })
			_, sessionValue, card, _, fakeRoot := remoteLifecycleFixture(t, "pane-superseded")
			session, id = sessionValue, card.TaskID
			bin := filepath.Join(fakeRoot, "fake-bin")
			installGlobalAgentDef(t, "panecli", paneAgentDef(filepath.Join(bin, "claude")))
			log = filepath.Join(fakeRoot, "herdr-rejected.log")
			t.Setenv("KANBAN_HERDR_LOG", log)
			t.Setenv("HERDR_ENV", "1")
			t.Setenv("HERDR_WORKSPACE_ID", "w1")
			t.Setenv("KANBAN_HERDR_AGENT_OUTPUT", "TUI_READY")
			t.Setenv("KANBAN_HERDR_PROMPT_FAIL", "1")
			writeFakeHerdr(t, filepath.Join(bin, "herdr"), log)
			result, err := StartRemote("panecli", "herdr", id)
			if takeover {
				if err != nil || !result.Superseded || !attempted.Load() {
					t.Fatalf("result=%+v attempted=%v err=%v", result, attempted.Load(), err)
				}
				requireAttemptSuccessor(t, session, id, "takeover")
			} else {
				unresolved := requireUnresolved(t, err)
				testassert.False(t, !strings.Contains(unresolved.Reason, "pane 保留时，在 pane 中回答对话框，再按输出的下一步处理。") || strings.Contains(unresolved.Reason, "kander start"), "rejected prompt reason: %q", unresolved.Reason)
			}
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(log+".close"))), "rejected prompt closed the pane")
		})
	}
}

func TestRemoteLostClaimResponseRecoversOriginalKeyWithoutLaunching(t *testing.T) {
	skipOnWindows(t)
	cfg, direct, task, forbidden, _ := remoteLifecycleFixture(t, "lost-launch-claim")
	originalURL := cfg.Server.URL
	var hide atomic.Bool
	hide.Store(true)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request, err := http.NewRequestWithContext(r.Context(), r.Method, originalURL+r.URL.RequestURI(), r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		request.Header = r.Header.Clone()
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		defer response.Body.Close()
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/claim") && hide.Load() {
			_, _ = io.Copy(io.Discard, response.Body)
			http.Error(w, "hidden committed response", http.StatusServiceUnavailable)
			return
		}
		for key, values := range response.Header {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(response.StatusCode)
		_, _ = io.Copy(w, response.Body)
	}))
	t.Cleanup(proxy.Close)
	cfg.Server.URL = proxy.URL
	log := os.Getenv("KANBAN_TMUX_LOG")
	before, _ := os.ReadFile(log)
	testassert.Err(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)), "hidden claim response appeared successful")
	claimed, err := direct.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || claimed.Claim == nil || claimed.Claim.Generation != 1, "claim not committed: %+v %v", claimed, err)
	execution := claimed.Claim.ExecutionID
	hide.Store(false)
	testassert.
		// A new invocation opens the private journal before enforcing todo-only start.
		Err(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)), "recovery pretended it launched an executor")
	recovered, err := direct.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || recovered.State != "todo" || recovered.Claim.ExecutionID != execution || recovered.Claim.Status != "released", "claim recovery: %+v %v", recovered, err)
	after, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(before, after), "claim-response recovery invoked a terminal")
	requireNoLaunchDiagnostic(t, direct, task.TaskID)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(forbidden))), "local board used")
}

func TestRemoteOrchestratorUncertainLaunchIsNeverRepeated(t *testing.T) {
	skipOnWindows(t)
	_, service, task, _, fakeRoot := remoteLifecycleFixture(t, "orchestrate-action-recovery")
	request := OrchestrateRequest{References: []string{task.TaskID}, Handover: "Run this confirmed plan once.", Agent: "devin", Launcher: "tmux"}
	lateDiscoveryFailure(t, func() {})
	testassert.Err(t, testassert.ErrOf(StartOrchestrator(request)), "late discovery failure accepted")
	testassert.False(t, containerClosed(fakeRoot), "uncertain orchestrator was closed")
	log := os.Getenv("KANBAN_TMUX_LOG")
	first, _ := os.ReadFile(log)
	testassert.Err(t, testassert.ErrOf(StartOrchestrator(request)), "uncertain launch was replayed")
	second, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(first, second), "retry touched the terminal")
	journal, fresh, err := service.BeginAction("orchestrate", struct {
		References                             []string
		Handover, Agent, Launcher, OperationID string
	}{request.References, request.Handover, request.Agent, request.Launcher, request.OperationID})
	testassert.False(t, err != nil || fresh, "missing durable action: %v", err)
	defer journal.Close()
	testassert.False(t, (journal.Value.Phase != "prompt-attempted" && journal.Value.Phase != "launching") || journal.Value.Window == "" || journal.Value.TaskFile == "", "lost recovery facts: %+v", journal.Value)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(journal.Value.TaskFile)), "uncertain launch lost task file")
}

// renameRetryAgent renames claude sessions on a terminal that reports the
// agent idle, and shows a startup dialog until the test clears the screen. It
// returns the launcher to start on.
func renameRetryAgent(t *testing.T, _ *config.Config) string {
	t.Helper()
	freezeClock(t)
	def := config.AgentFor("claude")
	def.RenameCommand = "/rename {name}"
	def.RenameDelivery = &config.RenameDelivery{
		Blocked: []config.PromptBlocked{{Match: "TRUST_DIALOG", Reason: "test trust dialog"}},
	}
	installGlobalAgentDef(t, "claude", def)
	t.Setenv("KANBAN_TMUX_PANE_OUTPUT", "TRUST_DIALOG")
	return registerStatusLauncher(t, "status-rename-retry", "claude")
}

func TestRemoteOrchestratorCanRetryAClosedPaneThatNeverReceivedThePrompt(t *testing.T) {
	skipOnWindows(t)
	cfg, service, card, _, fakeRoot := remoteLifecycleFixture(t, "orchestrate-rename-retry")
	launcher := renameRetryAgent(t, cfg)
	request := OrchestrateRequest{References: []string{card.TaskID}, Handover: "Continue the plan.", Agent: "claude", Launcher: launcher}
	if _, err := StartOrchestrator(request); err == nil || err.Error() != config.Text("launch.pane_ready_blocked", "test trust dialog", "TRUST_DIALOG") {
		t.Fatalf("launch with startup dialog: %v", err)
	}
	logical := orchestrateReceiptInput{request.References, request.Handover, request.Agent, request.Launcher, request.OperationID}
	first, found, err := service.PeekAction("orchestrate", logical)
	testassert.False(t, err != nil || !found || first.Phase != "failed" || first.TaskFile != "" || !containerClosed(fakeRoot), "first launch not safely closed and recorded: %+v, found=%t, err=%v", first, found, err)
	t.Setenv("KANBAN_TMUX_PANE_OUTPUT", "READY")
	testassert.NoErr(t, testassert.ErrOf(StartOrchestrator(request)))
	next, found, err := service.PeekAction("orchestrate", logical)
	testassert.False(t, err != nil || !found || next.Phase != "complete" || next.ExecutionID == first.ExecutionID, "same action did not start a new execution: %+v, found=%t, err=%v", next, found, err)
	t.Cleanup(func() { _ = os.Remove(next.TaskFile) })
}

func TestIssueResultCanRetryAClosedPaneThatNeverReceivedThePrompt(t *testing.T) {
	skipOnWindows(t)
	cfg, service, card, _, fakeRoot := remoteLifecycleFixture(t, "issue-result-rename-retry")
	launcher := renameRetryAgent(t, cfg)
	request := triageRequest(t, fakeRoot)
	request.CardID, request.ResultSync, request.Agent, request.Launcher = card.TaskID, true, "claude", launcher
	request.CardSnapshot = &board.TaskSummary{TaskID: card.TaskID, State: "done", Document: card.Text}
	t.Setenv("KANBAN_LAUNCH_CWD", filepath.Dir(fakeRoot))
	logical := "test-issued-result-launch"
	run := func() (string, string, error) {
		journal, fresh, err := service.BeginAction("issue-result-start", logical)
		testassert.False(t, err != nil || !fresh, "expected a new receipt attempt, fresh=%t error=%v", fresh, err)
		defer journal.Close()
		request.Action = journal
		_, err = StartTriage(request)
		if file := journal.Value.TaskFile; file != "" {
			t.Cleanup(func() { _ = os.Remove(file) })
		}
		return journal.Value.ExecutionID, journal.Value.Phase, err
	}
	initial, phase, err := run()
	testassert.False(t, phase != "failed" || err == nil || !containerClosed(fakeRoot), "first result launch phase=%q, err=%v", phase, err)
	t.Setenv("KANBAN_TMUX_PANE_OUTPUT", "READY")
	retry, phase, err := run()
	testassert.False(t, phase != "launched" || retry == initial || err != nil, "result launch retry phase=%q, reused id=%t, err=%v", phase, retry == initial, err)
}

// A missing allocator refuses the start before the receipt records the
// allocation, so the same start reaches the allocator once it is installed.
func TestRemoteMissingSessionAllocatorKeepsStartRetryable(t *testing.T) {
	skipOnWindows(t)
	_, service, task, _, fakeRoot := remoteLifecycleFixture(t, "missing-session-allocator")
	allocator := filepath.Join(fakeRoot, "allocator")
	installGlobalAgent(t, "custom", map[string]any{
		"path": filepath.Join(fakeRoot, "fake-bin", "codex"),
		"args": map[string]any{"start": []string{"--session", "{session}"}, "resume": []string{"resume", "{session}"}},
		"session": map[string]any{
			"mode": "allocated",
			"allocate": map[string]any{
				"command": []string{allocator},
				"output":  map[string]any{"source": "stdout", "parse": "raw"},
			},
		},
	})
	if _, err := StartRemote("custom", "tmux", task.TaskID); err == nil || err.Error() != config.Text("launch.agent_is_not_in_path", allocator) {
		t.Fatalf("missing allocator: %v", err)
	}
	marker := filepath.Join(fakeRoot, "allocator-ran")
	script := "#!/bin/sh\ntouch '" + marker + "'\nexit 1\n"
	testassert.NoErr(t, os.WriteFile(allocator, []byte(script), 0o700))
	if _, err := StartRemote("custom", "tmux", task.TaskID); err == nil || err.Error() != config.Text("launch.agent_allocate_failed", 1) {
		t.Fatalf("retry after installing the allocator: %v", err)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(marker)), "retry did not reach the allocator")
	current, err := service.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.State != "todo" || current.Claim != nil, "refused start mutated the card: %+v %v", current, err)
}

func TestRemoteUncertainSessionAllocationIsNeverRepeated(t *testing.T) {
	skipOnWindows(t)
	_, service, task, _, fakeRoot := remoteLifecycleFixture(t, "session-allocation-recovery")
	log := filepath.Join(fakeRoot, "allocation-count")
	t.Setenv("KANDER_ALLOCATION_LOG", log)
	script := `#!/bin/sh
if [ "$1" = "create-chat" ]; then
 printf 'allocated\n' >> "$KANDER_ALLOCATION_LOG"
 printf 'allocation may have committed\n' >&2
 exit 1
fi
exit 0
`
	testassert.NoErr(t, os.WriteFile(filepath.Join(fakeRoot, "fake-bin", "cursor-agent"), []byte(script), 0o700))
	for range 2 {
		testassert.Err(t, testassert.ErrOf(StartRemote("cursor", "tmux", task.TaskID)), "uncertain allocation succeeded")
	}
	data, err := os.ReadFile(log)
	testassert.False(t, err != nil || string(data) != "allocated\n", "allocation was repeated: %q %v", data, err)
	current, err := service.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.State != "todo" || current.Claim != nil, "allocation mutated the card: %+v %v", current, err)
}

func freezeClock(t *testing.T) {
	t.Helper()
	origin := time.Now()
	var extra time.Duration
	nowFn = func() time.Time { return origin.Add(extra) }
	sleepFn = func(d time.Duration) {
		if d > 0 {
			extra += d
		}
	}
	t.Cleanup(func() {
		nowFn = time.Now
		sleepFn = time.Sleep
	})
}

func installHerdr(t *testing.T, root, fakeBin string) string {
	t.Helper()
	log := filepath.Join(root, "herdr.log")
	t.Setenv("KANBAN_HERDR_LOG", log)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	writeFakeHerdr(t, filepath.Join(fakeBin, "herdr"), log)
	return log
}

func startThenReview(t *testing.T, root, agent, taskID, path string) string {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, agent, "", taskID) })))
	working := filepath.Join(root, "working", filepath.Base(filepath.Dir(path)), "spec.md")
	setBranch(t, working)
	loaded, _ := board.LoadBoard(root)
	entry, _ := board.Locate(loaded, taskID)
	testassert.NoErr(t, testassert.ErrOf(board.MoveEntry(entry, root, "review")))
	return working
}

func taskFileFromCommand(t *testing.T, cmd string) string {
	t.Helper()
	idx := strings.Index(cmd, "UTF-8 task file at ")
	testassert.False(t, idx < 0, "no task file in %s", cmd)
	rest := cmd[idx+len("UTF-8 task file at "):]
	pathEnd := strings.IndexByte(rest, ';')
	testassert.False(t, pathEnd < 0, "no path end in %s", cmd)
	return strings.TrimSpace(rest[:pathEnd])
}

func TestAutoLauncherResolvesHerdrOverTmux(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux/herdr fakes are POSIX")
	root, _, fakeBin := setupBoard(t)
	installHerdr(t, root, fakeBin)
	taskID, path := makeTodo(t, root, "auto-herdr-first")
	out, _, err := capture(t, func() error { return commandStart(root, "", "auto", taskID) })
	testassert.NoErr(t, err)
	testassert.False(t, !strings.Contains(out, "启动方式=herdr") || strings.Contains(out, "启动方式=auto"), "stdout=%s", out)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "herdr.log.create"))), "herdr tab was not created")
	testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, "tmux.log"))), "tmux should not have launched")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "working", filepath.Base(filepath.Dir(path)), "spec.md"))))
}

func TestAutoLauncherUsesTmuxWhenNotInHerdr(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	t.Setenv("HERDR_ENV", "")
	taskID, path := makeTodo(t, root, "auto-tmux")
	out, _, err := capture(t, func() error { return commandStart(root, "", "auto", taskID) })
	testassert.NoErr(t, err)
	testassert.False(t, !strings.Contains(out, "启动方式=tmux") || strings.Contains(out, "启动方式=auto"), "stdout=%s", out)
	args := mustRead(t, filepath.Join(root, "tmux.log"))
	testassert.Contains(t, args, "new-window", "tmux")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "working", filepath.Base(filepath.Dir(path)), "spec.md"))))
}

func TestAutoLauncherWithoutHerdrOrTmuxDoesNotClaim(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("HERDR_ENV", "")
	loadEffective = func() (*config.Config, error) {
		return envConfig("codex", "auto", nil), nil
	}
	taskID, path := makeTodo(t, root, "auto-none")
	original, _ := os.ReadFile(path)
	_, _, err := capture(t, func() error { return commandStart(root, "", "", taskID) })
	testassert.ErrContains(t, err, "auto 无法解析")
	testassert.False(t, !strings.Contains(err.Error(), "tmux-session") || !strings.Contains(err.Error(), "foreground"), "err=%v", err)
	got, _ := os.ReadFile(path)
	testassert.Eq(t, string(got), string(original), "claimed")
	testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, "working", filepath.Base(filepath.Dir(path)), "spec.md"))), "should remain in todo")
}

func TestTmuxSessionLauncherCreateReuseForeignAndRollback(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, fakeBin := setupBoard(t)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	project := filepath.Dir(root)
	session := "kb-" + terminal.ProjectKey(project)

	taskID, _ := makeTodo(t, root, "session-create")
	out, _, err := capture(t, func() error { return commandStart(root, "", "tmux-session", taskID) })
	testassert.NoErr(t, err)
	testassert.False(t, !strings.Contains(out, "会话="+session) || !strings.Contains(out, "tmux attach -t "+session), "stdout=%s", out)
	args := mustRead(t, filepath.Join(root, "tmux.log"))
	testassert.False(t, !strings.HasPrefix(args, "new-session\n") || !strings.Contains(args, session), "tmux=%s", args)
	setopt := mustRead(t, filepath.Join(root, "tmux.log.setopt"))
	testassert.False(t, !strings.Contains(setopt, "@kander_project") || !strings.Contains(setopt, project), "setopt=%s", setopt)
	cmd := lastCommand(t, root)
	testassert.Contains(t, cmd, filepath.Join(fakeBin, "codex"), "command")

	reuseID, _ := makeTodo(t, root, "session-reuse")
	t.Setenv("KANBAN_TMUX_SESSIONS", session)
	t.Setenv("KANBAN_TMUX_PROJECT", project)
	t.Setenv("TMUX", "/tmp/fake-tmux,1,0")
	out, _, err = capture(t, func() error { return commandStart(root, "", "tmux-session", reuseID) })
	testassert.NoErr(t, err)
	args = mustRead(t, filepath.Join(root, "tmux.log"))
	testassert.False(t, !strings.HasPrefix(args, "new-window\n") || !strings.Contains(args, session+":"), "reuse tmux=%s", args)
	testassert.Contains(t, out, "tmux switch-client -t "+session, "stdout")

	t.Setenv("TMUX", "")
	t.Setenv("KANBAN_TMUX_PROJECT", "/somewhere/else")
	conflictID, _ := makeTodo(t, root, "session-conflict")
	out, _, err = capture(t, func() error { return commandStart(root, "", "tmux-session", conflictID) })
	testassert.NoErr(t, err)
	alt := "kb-" + terminal.ProjectKey(project) + "-2"
	args = mustRead(t, filepath.Join(root, "tmux.log"))
	testassert.False(t, !strings.HasPrefix(args, "new-session\n") || !strings.Contains(args, alt), "conflict tmux=%s", args)
	testassert.Contains(t, out, "会话="+alt, "stdout")

	failID, failPath := makeTodo(t, root, "session-rollback")
	original, _ := os.ReadFile(failPath)
	t.Setenv("KANBAN_TMUX_FAIL", "1")
	t.Setenv("KANBAN_TMUX_SESSIONS", "")
	t.Setenv("KANBAN_TMUX_PROJECT", "")
	_, _, err = capture(t, func() error { return commandStart(root, "", "tmux-session", failID) })
	testassert.ErrContains(t, err, "tmux new-session 失败")
	got, _ := os.ReadFile(failPath)
	testassert.Eq(t, string(got), string(original), "not restored")
}

func TestHerdrReportWarnsWithoutRollback(t *testing.T) {
	testkit.SkipOnWindows(t, "herdr fakes are POSIX")
	freezeClock(t)
	root, _, fakeBin := setupBoard(t)
	log := installHerdr(t, root, fakeBin)
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(root, "missing-herdr.sock"))
	taskID, path := makeTodo(t, root, "herdr-report-socket-fail")
	out, errb, err := capture(t, func() error { return commandStart(root, "cursor", "herdr", taskID) })
	testassert.NoErr(t, err)
	testassert.Contains(t, out, "已启动: "+taskID, "stdout")
	testassert.Eq(t, strings.Count(errb, "警告: herdr 会话身份上报失败"), 1, "stderr")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "working", filepath.Base(filepath.Dir(path)), "spec.md"))))
	testassert.Err(t, testassert.ErrOf(os.Stat(log+".close")), "should not close tab")
}

func TestHerdrTabAndPaneFailuresCloseAndRollback(t *testing.T) {
	testkit.SkipOnWindows(t, "herdr fakes are POSIX")
	root, _, fakeBin := setupBoard(t)
	installHerdr(t, root, fakeBin)

	createID, createPath := makeTodo(t, root, "herdr-create-fail")
	original, _ := os.ReadFile(createPath)
	t.Setenv("KANBAN_HERDR_CREATE_FAIL", "1")
	_, _, err := capture(t, func() error { return commandStart(root, "", "herdr", createID) })
	testassert.ErrContains(t, err, "herdr tab create 失败")
	got, _ := os.ReadFile(createPath)
	testassert.Eq(t, string(got), string(original), "create not restored")
	testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, "herdr.log.close"))), "create fail should not close")

	t.Setenv("KANBAN_HERDR_CREATE_FAIL", "")
	waitID, waitPath := makeTodo(t, root, "herdr-wait-fail")
	original, _ = os.ReadFile(waitPath)
	t.Setenv("KANBAN_HERDR_WAIT_FAIL", "1")
	_, _, err = capture(t, func() error { return commandStart(root, "", "herdr", waitID) })
	testassert.ErrContains(t, err, "herdr pane 未就绪")
	got, _ = os.ReadFile(waitPath)
	testassert.Eq(t, string(got), string(original), "wait not restored")
	testassert.Contains(t, mustRead(t, filepath.Join(root, "herdr.log.close")), "w1:t9", "wait fail should close tab")

	t.Setenv("KANBAN_HERDR_WAIT_FAIL", "")
	_ = os.Remove(filepath.Join(root, "herdr.log.close"))
	runID, runPath := makeTodo(t, root, "herdr-run-fail")
	original, _ = os.ReadFile(runPath)
	t.Setenv("KANBAN_HERDR_RUN_FAIL", "1")
	_, _, err = capture(t, func() error { return commandStart(root, "", "herdr", runID) })
	testassert.ErrContains(t, err, "herdr pane run 失败")
	got, _ = os.ReadFile(runPath)
	testassert.Eq(t, string(got), string(original), "run not restored")
	if !strings.Contains(mustRead(t, filepath.Join(root, "herdr.log.close")), "tab\nclose\nw1:t9") &&
		!strings.Contains(mustRead(t, filepath.Join(root, "herdr.log.close")), "w1:t9") {
		t.Fatalf("close=%s", mustRead(t, filepath.Join(root, "herdr.log.close")))
	}
}

func TestWindowsRejectsTmuxAndRequiresHerdrEnvCreateRollback(t *testing.T) {
	root, _, _ := setupBoard(t)
	runtimeWindows = func() bool { return true }
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	t.Setenv("HERDR_ENV", "")
	// tmux is still rejected by platform.
	for _, launcher := range []string{"tmux", "tmux-session"} {
		taskID, path := makeTodo(t, root, "win-"+launcher)
		original, _ := os.ReadFile(path)
		_, _, err := capture(t, func() error { return commandStart(root, "", launcher, taskID) })
		testassert.ErrContains(t, err, "Windows", "launcher=%s err=%v", launcher, err)
		got, _ := os.ReadFile(path)
		testassert.Eq(t, string(got), string(original), "claimed launcher=%s", launcher)
	}
	// herdr and auto are no longer rejected by platform on Windows, but they still require being inside herdr.
	for _, launcher := range []string{"auto", "herdr"} {
		taskID, path := makeTodo(t, root, "win-"+launcher)
		original, _ := os.ReadFile(path)
		_, _, err := capture(t, func() error { return commandStart(root, "", launcher, taskID) })
		testassert.False(t, err == nil || strings.Contains(err.Error(), "Windows"), "launcher=%s err=%v", launcher, err)
		testassert.Contains(t, err.Error(), "herdr", "launcher=%s err=%v", launcher, err)
		got, _ := os.ReadFile(path)
		testassert.Eq(t, string(got), string(original), "claimed launcher=%s", launcher)
	}
	loadEffective = func() (*config.Config, error) {
		return envConfig("codex", "tmux-session", nil), nil
	}
	taskID, path := makeTodo(t, root, "win-cfg-tmux")
	original, _ := os.ReadFile(path)
	_, _, err := capture(t, func() error { return commandStart(root, "", "", taskID) })
	testassert.ErrContains(t, err, "Windows", "configured tmux-session")
	got, _ := os.ReadFile(path)
	testassert.Eq(t, string(got), string(original), "configured tmux-session claimed")

	oldStart := startProcessFn
	startProcessFn = func([]string, map[string]string, string, bool) (*startedProc, error) {
		return nil, os.ErrPermission
	}
	t.Cleanup(func() { startProcessFn = oldStart })
	consoleID, consolePath := makeTodo(t, root, "console-create-fail")
	original, _ = os.ReadFile(consolePath)
	_, _, err = capture(t, func() error { return commandStart(root, "claude", "console", consoleID) })
	testassert.False(t, err == nil || (!strings.Contains(err.Error(), "permission denied") && !strings.Contains(err.Error(), "启动 Agent 失败")), "err=%v", err)
	got, _ = os.ReadFile(consolePath)
	testassert.Eq(t, string(got), string(original), "console create should restore todo")
	testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, "working", filepath.Base(filepath.Dir(consolePath)), "spec.md"))), "should not remain in working")
}

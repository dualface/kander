package launch

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func useEffectiveConfig(t *testing.T, cfg *config.Config, err error) {
	t.Helper()
	previous := loadEffective
	loadEffective = func() (*config.Config, error) { return cfg, err }
	t.Cleanup(func() { loadEffective = previous })
}

// Adoption can write a missing session marker when the card names the session
// or when the agent's sessions can be found again, which only the Codex
// rollout provider offers.
func TestMarkerRepairableByProviderCapability(t *testing.T) {
	useEffectiveConfig(t, config.DefaultConfig(), nil)
	for _, test := range []struct {
		session string
		want    bool
	}{
		{"codex", true},
		{"claude", false},
		{"devin", false},
		{"droid", false},
		{"agy", false},
		{"cursor", false},
		{"opencode", false},
		{"claude 7b2c2e93-6f7e-4e5b-8c50-1f1f4f2a9d11", true},
		{"ghost", false},
		{"", false},
		{"codex bad id", false},
	} {
		testassert.CheckEq(t, markerRepairable(test.session), test.want, "markerRepairable(")
	}
}

func TestSessionProviderLookupRefusesUnknownAgent(t *testing.T) {
	cfg := config.DefaultConfig()
	testassert.NoErr(t, testassert.ErrOf(sessionProviderOf(cfg, "codex")), "usable agent")
	_, err := sessionProviderOf(cfg, "missing-agent")
	want := config.UnavailableAgentError("missing-agent").Error()
	testassert.False(t, err == nil || err.Error() != want, "err=%v, want %q", err, want)
}

// Only an allocated session has an allocator to resolve; every other provider
// passes the check, and a missing allocator is the same plain refusal as before.
func TestRequireSessionAllocatorByProvider(t *testing.T) {
	cfg := config.DefaultConfig()
	for _, agent := range []string{"claude", "devin", "codex"} {
		provider, err := sessionProviderOf(cfg, agent)
		testassert.NoErr(t, err)
		def := config.AgentFor(agent)
		testassert.CheckNoErr(t, requireSessionAllocator(provider, sessionLaunch{Definition: &def.Session}), "%s", agent)
	}
	cursorProvider, err := sessionProviderOf(cfg, "cursor")
	testassert.NoErr(t, err)
	cursorDef := config.AgentFor("cursor")
	testassert.CheckNoErr(t, requireSessionAllocator(cursorProvider, sessionLaunch{AgentName: "cursor", AgentDef: cursorDef, Program: &process.AgentProgram{Path: "/bin/cursor-agent"}, Definition: &cursorDef.Session}), "cursor with resolved program")
	missing := filepath.Join(t.TempDir(), "allocator")
	definition := &config.AgentSessionDefinition{
		Mode: "allocated",
		Allocate: &config.SessionAllocate{
			Command: []string{missing},
			Output:  &process.OutputSpec{Source: process.SourceStdout, Parse: process.ParseRaw},
		},
	}
	provider, err := sessionProviderFor(nil, "custom", definition)
	testassert.NoErr(t, err)
	err = requireSessionAllocator(provider, sessionLaunch{Definition: definition})
	want := launchError("launch.agent_is_not_in_path", missing).Error()
	testassert.False(t, err == nil || err.Error() != want, "err=%v, want %q", err, want)
}

// receiptCheckingBackend reads the launch receipt from disk when the agent command is sent.
type receiptCheckingBackend struct {
	*renameTestBackend
	receipt string
	sent    []string
}

func (b *receiptCheckingBackend) RunCommand(conn terminal.Conn, pane, cwd, command string, posix bool) error {
	data, err := os.ReadFile(b.receipt)
	if err != nil {
		return err
	}
	var action remote.LocalAction
	if err := json.Unmarshal(data, &action); err != nil {
		return err
	}
	b.sent = append(b.sent, action.AgentCommand)
	return b.renameTestBackend.RunCommand(conn, pane, cwd, command, posix)
}

// The launch receipt records that the agent command was sent before the command is sent, for an
// argv and a pane prompt alike; a failed save sends nothing.
func TestLaunchAgentRecordsTheAgentCommandBeforeSendingIt(t *testing.T) {
	resetLang(t)
	for _, tc := range []struct {
		name    string
		mode    string
		saveErr error
	}{
		{name: "argv", mode: "argv"},
		{name: "pane", mode: "pane"},
		{name: "save-failure", mode: "argv", saveErr: errors.New("disk full")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			session := &remote.Session{Info: api.Project{ID: "hook-project"}, ServerURL: "http://hook.invalid", Home: t.TempDir()}
			journal, _, err := session.BeginActionGated("task-launch", tc.name, true, nil)
			testassert.NoErr(t, err)
			defer journal.Close()
			journal.Value.Phase, journal.Value.AgentCommand = "launching", remote.AgentCommandPending
			testassert.NoErr(t, journal.Save())
			b := &receiptCheckingBackend{receipt: journal.Path, renameTestBackend: &renameTestBackend{
				name: "receipt-" + terminal.ProjectKey(dir), screens: []string{"ready"}, programStatus: true, agentIdentity: true,
				facts: terminal.PaneFacts{Agent: "sample", AgentApp: "sample", AgentStatus: "idle"},
			}}
			terminal.Register(b)
			plan := LaunchPlan{
				Launcher: b.Name(), agent: "sample", programStatusApp: "sample",
				PromptDelivery: config.PromptDelivery{Mode: tc.mode, Ready: &config.PromptReady{Match: "ready", TimeoutMS: 500}},
				warning:        func(string) {},
			}
			// The hook of a server-mode launch (remote_start.go).
			plan.beforeAgentCommand = func() error {
				if tc.saveErr != nil {
					return tc.saveErr
				}
				journal.Value.AgentCommand = remote.AgentCommandSent
				return journal.Save()
			}
			argv := attachPrompt(&plan, []string{"agent"}, "task instruction")
			_, err = launchAgent(plan, filepath.Join(dir, "context"), "task", process.ProcessInvocation{Argv: argv}, func(LaunchOutcome) error { return nil }, nil, nil, true)
			if tc.saveErr != nil {
				var failure *LaunchFailure
				testassert.False(t, !errors.As(err, &failure) || !errors.Is(failure.Err, tc.saveErr) || failure.DeliveryUnknown, "launch error = %v", err)
				testassert.False(t, len(b.sent) != 0 || b.command != "", "the agent command was sent after a failed save: %q", b.command)
				return
			}
			testassert.NoErr(t, err)
			testassert.False(t, len(b.sent) != 1 || b.sent[0] != remote.AgentCommandSent, "receipt when the agent command was sent: %q", b.sent)
		})
	}
}

// receiptReadingLauncher is tmux whose RunCommand first reads the task-launch receipts of the
// client home from disk.
type receiptReadingLauncher struct {
	capsBackend
	home string
	seen *[]string
}

func (b receiptReadingLauncher) RunCommand(conn terminal.Conn, pane, cwd, command string, posix bool) error {
	paths, err := filepath.Glob(filepath.Join(b.home, "projects", "*", "launch-actions", "*.json"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var action remote.LocalAction
		if err := json.Unmarshal(data, &action); err != nil {
			return err
		}
		if action.Kind == "task-launch" {
			*b.seen = append(*b.seen, action.AgentCommand)
		}
	}
	return b.capsBackend.RunCommand(conn, pane, cwd, command, posix)
}

// A server-mode start binds the hook: when the agent command is sent, the receipt on disk
// already records it.
func TestRemoteStartRecordsTheAgentCommandBeforeSendingIt(t *testing.T) {
	skipOnWindows(t)
	t.Setenv(remote.EnvExecutionID, "")
	_, session, card, _, _ := remoteLifecycleFixture(t, "receipt-agent-command")
	tmux, ok := terminal.Lookup("tmux")
	testassert.True(t, ok, "tmux backend is not registered")
	var seen []string
	// The backend registry keeps the first backend of a name, so every run registers its own.
	launcher := "receipt-reading-" + terminal.ProjectKey(t.TempDir())
	terminal.Register(receiptReadingLauncher{capsBackend: capsBackend{Backend: tmux, name: launcher, caps: tmux.Capabilities()}, home: session.Home, seen: &seen})
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", launcher, card.TaskID)))
	testassert.False(t, len(seen) != 1 || seen[0] != remote.AgentCommandSent, "receipts when the agent command was sent: %q", seen)
}

// A server-mode start flushes the sent mark before it sends the agent command: when the flush
// fails, the command is never sent.
func TestRemoteStartSendsNothingWhenTheSentMarkCannotBeFlushed(t *testing.T) {
	skipOnWindows(t)
	t.Setenv(remote.EnvExecutionID, "")
	_, session, card, _, _ := remoteLifecycleFixture(t, "receipt-flush-failure")
	tmux, ok := terminal.Lookup("tmux")
	testassert.True(t, ok, "tmux backend is not registered")
	var seen []string
	launcher := "receipt-flush-" + terminal.ProjectKey(t.TempDir())
	terminal.Register(receiptReadingLauncher{capsBackend: capsBackend{Backend: tmux, name: launcher, caps: tmux.Capabilities()}, home: session.Home, seen: &seen})
	flushErr := errors.New("flush refused by the test")
	var flushed []string
	t.Cleanup(remote.UseActionSyncForTest(func(root, path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var receipt remote.LocalAction
		if err := json.Unmarshal(data, &receipt); err != nil {
			return err
		}
		marker := receipt.Phase + "/" + receipt.AgentCommand
		if len(receipt.Result) != 0 {
			var op launchAbandonment
			if err := json.Unmarshal(receipt.Result, &op); err != nil {
				return err
			}
			marker += "/" + op.Update.Action
		}
		flushed = append(flushed, marker)
		if receipt.AgentCommand == remote.AgentCommandSent {
			return flushErr
		}
		return nil
	}))
	testassert.Err(t, testassert.ErrOf(StartRemote("claude", launcher, card.TaskID)), "the start succeeded although the sent mark was not flushed")
	testassert.True(t, slices.Equal(flushed, []string{"claim-pending/pending", "launching/pending", "launching/sent", "launching/sent/rollback"}), "unexpected launch flushes: %v", flushed)
	testassert.Eq(t, len(seen), 0, "the agent command was sent after a failed flush")
	current, err := session.Project.Show(t.Context(), card.TaskID)
	testassert.False(t, err != nil || current.Claim == nil || !api.ClaimStands(current.Claim.Status), "rollback sent before the intent flush: %v %v", current.Claim, err)
}

const (
	agyLaunchedConversation = "agy-conversation-of-this-launch"
	agyOtherConversation    = "agy-conversation-of-another-launch"
)

// agyConversationWriter stands in for agy. When discovery opens its scan after
// the launch, it writes the conversation agy would have created for the
// instruction the launch command passed to --prompt-interactive, and a
// conversation of another launch whose first request only starts with that
// instruction. The request is read from the launch command, never from the
// facts discovery received, so the wrapped provider binds the conversation only
// when it was handed the same, complete instruction.
type agyConversationWriter struct {
	sessionDiscoverer
	t       *testing.T
	root    string
	command func() string
	scans   *int
}

func (w agyConversationWriter) Scan(l sessionLaunch, previous map[string]struct{}) (sessionScan, error) {
	*w.scans++
	request := launchedAgyRequest(w.t, w.command())
	writeAgyTranscript(w.t, w.root, agyOtherConversation, agyTranscriptLine(request+" and more"))
	writeAgyTranscript(w.t, w.root, agyLaunchedConversation, agyTranscriptLine(request))
	return w.sessionDiscoverer.Scan(l, previous)
}

// launchedAgyRequest returns the instruction a launch command passes to agy as
// the value of --prompt-interactive, decoded from its POSIX quoting: a single
// quote inside the value, such as one in the temporary directory of the task
// file, is written as '"'"'.
func launchedAgyRequest(t *testing.T, command string) string {
	t.Helper()
	const flag = " --prompt-interactive '"
	i := strings.LastIndex(command, flag)
	testassert.False(t, i < 0 || !strings.HasSuffix(command, "'\n"), "the launch command does not end with a quoted --prompt-interactive value: %q", command)
	request := strings.ReplaceAll(command[i+len(flag):len(command)-2], `'"'"'`, "'")
	testassert.False(t, !strings.Contains(request, "task file at ") || !strings.HasSuffix(request, "follow it exactly."), "request=%q is not the full launch instruction", request)
	return request
}

// fakeAgyConversations makes the next agy launch create its conversation from
// the command the launch sent to the terminal, which command returns, and
// counts the discovery scans.
func fakeAgyConversations(t *testing.T, command func() string) *int {
	t.Helper()
	const mode = "hook:agy-transcript"
	wrapped, ok := sessionProviders[mode].(sessionDiscoverer)
	testassert.True(t, ok, "%s is not a discovering provider", mode)
	frozenDiscoveryClock(t)
	scans := new(int)
	sessionProviders[mode] = agyConversationWriter{sessionDiscoverer: wrapped, t: t, root: agyBrainDir(t), command: command, scans: scans}
	t.Cleanup(func() { sessionProviders[mode] = wrapped })
	return scans
}

func TestLaunchedAgyRequestDecodesQuotedSingleQuotes(t *testing.T) {
	command := "cd -- /work && exec env X=1 /bin/agy --effort medium --prompt-interactive " +
		`'Execute Kanban task t; full instructions are in the UTF-8 task file at /tmp/it'"'"'s/task.md; read the complete file first and follow it exactly.'` + "\n"
	want := "Execute Kanban task t; full instructions are in the UTF-8 task file at /tmp/it's/task.md; read the complete file first and follow it exactly."
	testassert.Eq(t, launchedAgyRequest(t, command), want, "request")
}

func requireOneAgyScan(t *testing.T, scans *int) {
	t.Helper()
	testassert.Eq(t, *scans, 1, "discovery scans")
}

func TestRemoteStartRecordsTheAgyConversationOfTheLaunchInstruction(t *testing.T) {
	skipOnWindows(t)
	_, session, task, _, fakeRoot := remoteLifecycleFixture(t, "remote-agy-conversation")
	scans := fakeAgyConversations(t, func() string { return lastCommand(t, fakeRoot) })
	testassert.NoErr(t, testassert.ErrOf(StartRemote("agy", "tmux", task.TaskID)))
	requireOneAgyScan(t, scans)
	record, err := session.Project.ExecutionRecord(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, record.Session, "agy "+agyLaunchedConversation, "session")
}

func TestRemoteOrchestratorRecordsTheAgyConversationOfTheLaunchInstruction(t *testing.T) {
	skipOnWindows(t)
	_, _, task, _, fakeRoot := remoteLifecycleFixture(t, "orchestrate-agy-conversation")
	scans := fakeAgyConversations(t, func() string { return lastCommand(t, fakeRoot) })
	request := OrchestrateRequest{References: []string{task.TaskID}, Handover: "Run this confirmed plan once.", Agent: "agy", Launcher: "tmux"}
	testassert.NoErr(t, testassert.ErrOf(StartOrchestrator(request)))
	requireOneAgyScan(t, scans)
	files, err := filepath.Glob(filepath.Join(os.Getenv(remote.EnvClientHome), "sessions", "*", "*.json"))
	testassert.False(t, err != nil || len(files) != 1, "private session context: %v %v", files, err)
	data := []byte(testkit.ReadFile(t, files[0]))
	testassert.False(t, !strings.Contains(string(data), `"session": "agy `+agyLaunchedConversation+`"`) && !strings.Contains(string(data), `"session":"agy `+agyLaunchedConversation+`"`), "private session context does not name the conversation of this launch: %s", data)
}

func TestBuiltinAgentArgumentsMatchPreChangeOutput(t *testing.T) {
	cfg := config.DefaultConfig()
	models := cfg.Models.Kanban
	const sid = "session-id"
	for _, agent := range []string{"codex", "claude", "grok", "cursor", "pi", "devin", "opencode", "kimi", "droid", "agy"} {
		for _, tier := range config.ExecutionTiers {
			for _, resume := range []bool{false, true} {
				for _, hasSession := range []bool{true, false} {
					model := models[agent]
					modelID := config.KanbanModelFor(model, tier)
					effort := config.KanbanEffortFor(model, tier)
					ref := ""
					if hasSession {
						ref = sid
					}
					var want []string
					switch agent {
					case "codex":
						var options []string
						if modelID != "" {
							options = append(options, "--model", modelID)
						}
						options = append(options, "--config", `model_reasoning_effort="`+effort+`"`, "--dangerously-bypass-approvals-and-sandbox")
						if resume {
							want = append(append([]string{"resume"}, options...), ref)
						} else {
							want = options
						}
					case "claude":
						flag := "--session-id"
						if resume {
							flag = "--resume"
						}
						if modelID != "" {
							want = append(want, "--model", modelID)
						}
						want = append(want, "--effort", effort, "--dangerously-skip-permissions", flag, ref)
					case "grok":
						flag := "--session-id"
						if resume {
							flag = "--resume"
						}
						if modelID != "" {
							want = append(want, "--model", modelID)
						}
						want = append(want, "--effort", effort, "--permission-mode", "bypassPermissions", flag, ref)
					case "cursor":
						if modelID != "" {
							want = append(want, "--model", modelID)
						}
						want = append(want, "--trust", "--force", "--resume", ref)
					case "pi":
						// pi became a built-in after the four original agents; this case
						// pins its initial baseline rather than pre-change output.
						flag := "--session-id"
						if resume {
							flag = "--session"
						}
						want = append(want, "--approve")
						if ref != "" {
							want = append(want, flag, ref)
						}
						if modelID != "" {
							want = append(want, "--model", modelID)
						}
						want = append(want, "--thinking", effort)
					case "devin":
						if modelID != "" {
							want = append(want, "--model", modelID)
						}
						want = append(want, "--permission-mode", "dangerous", "--respect-workspace-trust", "false")
						if resume && ref != "" {
							want = append(want, "--resume", ref)
						}
						want = append(want, "--")
					case "opencode":
						if modelID != "" {
							want = append(want, "--model", modelID)
						}
						if resume && ref != "" {
							want = append(want, "--session", ref)
						}
						want = append(want, "--auto", "--prompt")
					case "kimi":
						want = append(want, "--auto")
						if modelID != "" {
							want = append(want, "--model", modelID)
						}
						if resume && ref != "" {
							want = append(want, "--session", ref)
						}
					case "droid":
						want = append(want, "--auto", "high")
						if resume && ref != "" {
							want = append(want, "--resume", ref)
						}
					case "agy":
						if resume && ref != "" {
							want = append(want, "--conversation", ref)
						}
						if modelID != "" {
							want = append(want, "--model", modelID)
						}
						want = append(want, "--effort", effort, "--dangerously-skip-permissions", "--prompt-interactive")
					}
					name := agent + "/" + tier
					if resume {
						name += "/resume"
					} else {
						name += "/start"
					}
					if hasSession {
						name += "/session"
					} else {
						name += "/nosession"
					}
					t.Run(name, func(t *testing.T) {
						got, err := agentArguments(agent, model, tier, AgentSession{Agent: agent, Reference: ref}, resume, cfg)
						if resume && !hasSession && resumableAgent(t, cfg, agent) {
							testassert.
								// Resuming without a session ID continues no session.
								False(t, err == nil || got != nil, "args=%q err=%v, want an error and no arguments", got, err)
							return
						}
						testassert.NoErr(t, err)
						testassert.DeepEq(t, got, want)
					})
				}
			}
		}
	}
}

func TestBuiltinStartWithRenameDisabledKeepsPromptOnArgv(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, bin := setupBoard(t)
	herdrLog := installHerdr(t, root, bin)
	var captured []string
	// onLaunch runs once the launch instruction is known, which is after the
	// pre-launch session snapshot, so it can stand in for an agent that writes
	// its session then.
	var onLaunch func(args []string)
	previous := newShellInvocation
	newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
		captured = append([]string{}, args...)
		if onLaunch != nil {
			onLaunch(captured)
		}
		return previous(p, args, env)
	}
	t.Cleanup(func() { newShellInvocation = previous })
	for _, launcher := range []string{"tmux", "herdr"} {
		for _, agent := range config.ExecutionAgents {
			definition := config.AgentFor(agent)
			if definition.PromptDelivery != nil && definition.PromptDelivery.Mode == "pane" {
				continue
			}
			t.Run(launcher+"/"+agent, func(t *testing.T) {
				session := definition.Session
				discovered := session.Mode == "discovered"
				if discovered {
					previousList := enumerateSessionsFn
					calls := 0
					enumerateSessionsFn = func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error) {
						calls++
						if calls == 1 {
							return nil, nil
						}
						return []string{agent + "-session"}, nil
					}
					defer func() { enumerateSessionsFn = previousList }()
				}
				captured = nil
				agyConversation := ""
				if definition.Session.Mode == "hook:agy-transcript" {
					// The fake agy writes the conversation the launch created.
					agyConversation = "agy-" + launcher
					onLaunch = func(args []string) {
						writeAgyTranscript(t, agyBrainDir(t), agyConversation, agyTranscriptLine(args[len(args)-1]))
					}
					defer func() { onLaunch = nil }()
				}
				id, _ := makeTodo(t, root, "argv-"+launcher+"-"+agent)
				_, _, err := capture(t, func() error { return commandStart(root, agent, launcher, id) })
				testassert.NoErr(t, err)
				testassert.False(t, len(captured) == 0 || !strings.Contains(captured[len(captured)-1], "UTF-8"), "prompt not last argv element: %q", captured)
				testassert.False(t, agent == "agy" && (len(captured) < 2 || captured[len(captured)-2] != "--prompt-interactive"), "the instruction must follow --prompt-interactive: %q", captured)
				testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, "tmux.log.send-keys"))), "argv path sent keys")
				testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(herdrLog+".prompt"))), "argv path used agent prompt")
				if discovered {
					snapshot, err := board.ReadSnapshot(root, id)
					testassert.NoErr(t, err)
					testassert.Contains(t, snapshot.Text, "- SESSION: "+agent+" "+agent+"-session\n", "card session was not persisted")
				}
				if agyConversation != "" {
					snapshot, err := board.ReadSnapshot(root, id)
					testassert.NoErr(t, err)
					testassert.Contains(t, snapshot.Text, "- SESSION: agy "+agyConversation+"\n", "the discovered conversation was not written to the card")
				}
			})
		}
	}
}

func TestPiStartUsesAGeneratedUUIDSession(t *testing.T) {
	cfg := config.DefaultConfig()
	session, err := newAgentSession("pi", nil, cfg)
	testassert.NoErr(t, err)
	testassert.False(t, session.Agent != "pi" || !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(session.Reference), "pi session %+v is not a generated UUID", session)
	got, err := agentArguments("pi", cfg.Models.Kanban["pi"], "standard", session, false, cfg)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, got[:3], []string{"--approve", "--session-id", session.Reference}, "start argv")
}

// orchestratorRolloutWriter reads what the terminal actually received, rather
// than discovery's facts, so a mismatched instruction or directory fails.
type orchestratorRolloutWriter struct {
	sessionDiscoverer
	t        *testing.T
	fakeRoot string
	pane     bool
	written  *bool
}

const orchestratorCodexSession = "codex-orchestrator-of-this-launch"

func (w orchestratorRolloutWriter) Scan(l sessionLaunch, previous map[string]struct{}) (sessionScan, error) {
	if !*w.written {
		*w.written = true
		command := lastCommand(w.t, w.fakeRoot)
		directory, rest, ok := strings.Cut(command, " && exec ")
		testassert.False(w.t, !ok || !strings.HasPrefix(directory, "cd -- "), "missing launch directory: %q", command)
		cwd := decodeOrchestratorShellWord(w.t, strings.TrimPrefix(directory, "cd -- "))
		var prompt string
		if w.pane {
			data, err := os.ReadFile(filepath.Join(w.fakeRoot, "tmux.log.send-keys"))
			testassert.NoErr(w.t, err)
			for line := range strings.SplitSeq(string(data), "\n") {
				if strings.HasPrefix(line, "Orchestrate ") {
					prompt = line
				}
			}
			testassert.False(w.t, prompt == "" || strings.Contains(command, prompt), "instruction was not exclusively delivered to the pane: command=%q sent=%q", command, data)
		} else {
			_, quoted, found := strings.Cut(rest, " 'Orchestrate ")
			testassert.True(w.t, found, "missing argv instruction: %q", command)
			prompt = decodeOrchestratorShellWord(w.t, "'Orchestrate "+strings.TrimSuffix(quoted, "\n"))
		}
		writeTestRollout(w.t, orchestratorCodexSession, cwd, prompt, nowFn().UTC())
	}
	return w.sessionDiscoverer.Scan(l, previous)
}

func decodeOrchestratorShellWord(t *testing.T, word string) string {
	t.Helper()
	if word != "" && !strings.ContainsAny(word, "'\" \t\n\\") {
		return word
	}
	testassert.False(t, len(word) < 2 || word[0] != '\'' || word[len(word)-1] != '\'', "expected a POSIX single-quoted word: %q", word)
	return strings.ReplaceAll(word[1:len(word)-1], `'"'"'`, "'")
}

func fakeOrchestratorRollout(t *testing.T, fakeRoot string, pane bool) {
	t.Helper()
	const mode = "hook:codex-rollout"
	previous := sessionProviders[mode]
	sessionProviders[mode] = orchestratorRolloutWriter{
		sessionDiscoverer: previous.(sessionDiscoverer), t: t,
		fakeRoot: fakeRoot, pane: pane, written: new(bool),
	}
	t.Cleanup(func() { sessionProviders[mode] = previous })
}

func cleanupOrchestratorTaskFile(t *testing.T, service *remote.Session, request OrchestrateRequest) {
	t.Helper()
	t.Cleanup(func() {
		input := orchestrateReceiptInput{request.References, request.Handover, request.Agent, request.Launcher, request.OperationID}
		receipt, found, err := service.PeekAction("orchestrate", input)
		if err != nil {
			t.Error(err)
		} else if found && receipt.TaskFile != "" {
			err := os.Remove(receipt.TaskFile)
			testassert.CheckFalse(t, err != nil && !os.IsNotExist(err), err)
		}
	})
}

func requireCodexOrchestratorSession(t *testing.T, service *remote.Session, request OrchestrateRequest, fakeRoot string) {
	t.Helper()
	input := orchestrateReceiptInput{request.References, request.Handover, request.Agent, request.Launcher, request.OperationID}
	receipt, found, err := service.PeekAction("orchestrate", input)
	testassert.False(t, err != nil || !found || receipt.Phase != "complete", "launch receipt=%+v found=%t err=%v", receipt, found, err)
	files, err := filepath.Glob(filepath.Join(service.Home, "sessions", "*", "*.json"))
	testassert.False(t, err != nil || len(files) != 1, "private session contexts=%v err=%v", files, err)
	value := testkit.ReadJSON[remote.ExecutionContext](t, files[0])
	testassert.Eq(t, value.Session, "codex "+orchestratorCodexSession, "private session")
	testassert.Eq(t, paneMarker(t, fakeRoot), orchestratorCodexSession, "pane marker")
}

func TestRemoteCodexOrchestratorRecordsTheArgvInstructionRollout(t *testing.T) {
	skipOnWindows(t)
	_, service, task, _, fakeRoot := remoteLifecycleFixture(t, "orchestrate-codex-argv")
	freezeClock(t)
	t.Setenv("KANBAN_TMUX_SKIP_CODEX_ROLLOUT", "1")
	fakeOrchestratorRollout(t, fakeRoot, false)
	request := OrchestrateRequest{References: []string{task.TaskID}, Handover: "Run the confirmed plan.", Agent: "codex", Launcher: "tmux"}
	cleanupOrchestratorTaskFile(t, service, request)
	testassert.NoErr(t, testassert.ErrOf(StartOrchestrator(request)))
	requireCodexOrchestratorSession(t, service, request, fakeRoot)
}

func TestRemoteCodexOrchestratorRecordsThePaneInstructionRollout(t *testing.T) {
	skipOnWindows(t)
	_, service, task, _, fakeRoot := remoteLifecycleFixture(t, "orchestrate-codex-pane")
	freezeClock(t)
	codexDef := config.AgentFor("codex")
	codexDef.RenameCommand = "/rename {name}"
	installGlobalAgentDef(t, "codex", codexDef)
	tmux, ok := terminal.Lookup("tmux")
	testassert.True(t, ok, "tmux backend is not registered")
	const launcher = "codex-orchestrator-pane"
	caps := terminal.Capabilities{Container: true, PaneMetadata: true, AgentIdentity: true}
	terminal.Register(statusCapsBackend{capsBackend{Backend: tmux, name: launcher, caps: caps}, "codex"})
	t.Setenv("KANBAN_TMUX_PANE_OUTPUT", "READY")
	t.Setenv("KANBAN_TMUX_SKIP_CODEX_ROLLOUT", "1")
	fakeOrchestratorRollout(t, fakeRoot, true)
	request := OrchestrateRequest{References: []string{task.TaskID}, Handover: "Run the confirmed plan.", Agent: "codex", Launcher: launcher}
	cleanupOrchestratorTaskFile(t, service, request)
	testassert.NoErr(t, testassert.ErrOf(StartOrchestrator(request)))
	requireCodexOrchestratorSession(t, service, request, fakeRoot)
}

func TestRemoteCodexOrchestratorWithoutRolloutKeepsThePane(t *testing.T) {
	skipOnWindows(t)
	_, service, task, _, fakeRoot := remoteLifecycleFixture(t, "orchestrate-codex-no-rollout")
	freezeClock(t)
	t.Setenv("KANBAN_TMUX_SKIP_CODEX_ROLLOUT", "1")
	request := OrchestrateRequest{References: []string{task.TaskID}, Handover: "Run the confirmed plan.", Agent: "codex", Launcher: "tmux"}
	cleanupOrchestratorTaskFile(t, service, request)
	testassert.ErrContains(t, testassert.ErrOf(StartOrchestrator(request)), config.Text("launch.the_newly_started_codex_session_has_not_appeared_yet"), "missing discovery failure")
	testassert.False(t, containerClosed(fakeRoot), "undiscovered orchestrator pane was closed")
}

// The tests drive each command the way the binary does, with the arguments after its name.

func RunStartRemote(args []string) int    { return commandtest.Run(NewStartCommand(), args...) }
func RunResumeRemote(args []string) int   { return commandtest.Run(NewResumeCommand(), args...) }
func RunDispatchRemote(args []string) int { return commandtest.Run(NewDispatchCommand(), args...) }
func RunCoordinatorRemote(args []string) int {
	return commandtest.Run(NewCoordinatorCommand(), args...)
}
func RunOrchestrateRemote(args []string) int {
	return commandtest.Run(NewOrchestrateCommand(), args...)
}
func runRequest(args []string) int { return commandtest.Run(remote.NewRequestCommand(), args...) }

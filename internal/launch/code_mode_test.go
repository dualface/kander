package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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

// stubAgentVersion answers the --version probe with version (or err) and
// records the programs it was asked about.
func stubAgentVersion(t *testing.T, version string, err error) *[]string {
	t.Helper()
	var probed []string
	previous := agentVersionFn
	agentVersionFn = func(_ context.Context, program process.AgentProgram) (string, error) {
		probed = append(probed, program.Path)
		return version, err
	}
	t.Cleanup(func() { agentVersionFn = previous })
	return &probed
}

func codeModeConfig(on bool) *config.Config {
	cfg := envConfig("claude", "tmux", nil)
	config.SetExecutorCodeMode(cfg, on)
	return cfg
}

func TestDecideCodeModeForAStartOrTakeover(t *testing.T) {
	program := &process.AgentProgram{Path: "/opt/claude/bin/claude"}
	for _, tc := range []struct {
		name, version string
		probeErr      error
		on            bool
		want          string
		warning       string
	}{
		{"switch off", "", nil, false, codeModeOff, ""},
		{"supported", "2.1.323 (Claude Code)", nil, true, codeModeOn, ""},
		{"newer", "2.2.0 (Claude Code)", nil, true, codeModeOn, ""},
		{"older", "2.1.322 (Claude Code)", nil, true, codeModeOff, "2.1.322"},
		{"unparsable", "Claude Code nightly", nil, true, codeModeOff, "Claude Code nightly"},
		{"probe failed", "", errors.New("exit status 2"), true, codeModeOff, "exit status 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probed := stubAgentVersion(t, tc.version, tc.probeErr)
			var warnings []string
			got := decideCodeMode(false, &remote.Credential{CodeMode: codeModeOn}, "claude", program, codeModeConfig(tc.on), func(m string) { warnings = append(warnings, m) })
			testassert.Eq(t, got, tc.want, "intent")
			if tc.on != (len(*probed) == 1) || tc.on && (*probed)[0] != program.Path {
				t.Fatalf("probed=%v; the probe must run once, on the resolved program, only when the switch is on", *probed)
			}
			testassert.False(t, tc.warning == "" && len(warnings) != 0 || tc.warning != "" && (len(warnings) != 1 || !strings.Contains(warnings[0], tc.warning) || !strings.Contains(warnings[0], program.Path)), "warnings=%q", warnings)
		})
	}
}

// A native resume reuses the previous generation's intent without reading the
// switch or probing; without a record it injects nothing.
func TestDecideCodeModeForANativeResume(t *testing.T) {
	probed := stubAgentVersion(t, "", errors.New("must not probe"))
	for _, tc := range []struct {
		previous string
		on       bool
		want     string
	}{
		{codeModeOn, false, codeModeOn},
		{codeModeOff, true, codeModeOff},
		{codeModeNone, true, codeModeNone},
		{"", true, codeModeNone},
	} {
		got := decideCodeMode(true, &remote.Credential{CodeMode: tc.previous}, "claude", &process.AgentProgram{Path: "claude"}, codeModeConfig(tc.on), func(m string) { t.Fatalf("warning %q", m) })
		testassert.Eq(t, got, tc.want, "previous")
	}
	testassert.Eq(t, len(*probed), 0, "a native resume probed")
}

// Only the built-in claude executor takes part; an external wrapper agent and
// any other agent inject nothing, whatever the switch says.
func TestDecideCodeModeLeavesOtherAgentsAlone(t *testing.T) {
	probed := stubAgentVersion(t, "2.1.400", nil)
	installGlobalAgent(t, "wrapper", map[string]any{
		"path":    "wrapper",
		"args":    map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
		"session": map[string]any{"mode": "generated"},
	})
	cfg := codeModeConfig(true)
	for _, agent := range []string{"codex", "wrapper"} {
		for _, native := range []bool{false, true} {
			testassert.Eq(t, decideCodeMode(native, &remote.Credential{CodeMode: codeModeOn}, agent, &process.AgentProgram{Path: agent}, cfg, func(string) {}), codeModeNone, "%s native=%t: intent", agent, native)
		}
	}
	testassert.Eq(t, len(*probed), 0, "probed")
}

// A replay of a launch takes the intent frozen in its journal value and neither
// reads the switch again nor probes.
func TestLaunchCodeModeReusesTheFrozenIntent(t *testing.T) {
	probed := stubAgentVersion(t, "2.1.400", nil)
	journal := &remote.ActionJournal{}
	program := &process.AgentProgram{Path: "claude"}
	got := launchCodeMode(journal, false, nil, "claude", program, codeModeConfig(true), func(string) {})
	testassert.False(t, got != codeModeOn || journal.Value.CodeMode != codeModeOn, "first decision=%q journal=%q", got, journal.Value.CodeMode)
	testassert.Eq(t, launchCodeMode(journal, false, nil, "claude", program, codeModeConfig(false), func(string) {}), codeModeOn, "replay after the switch changed")
	testassert.Eq(t, len(*probed), 1, "probed")
}

// The three ways a launch passes its environment all carry the variable: the
// process environment of a direct start, the env prefix of a POSIX terminal
// container, and ShellEnv of a Windows terminal container.
func TestCodeModeEnvironmentReachesEveryInvocationForm(t *testing.T) {
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	base := process.ProcessInvocation{Argv: []string{"/bin/claude", "--prompt"}}
	for _, tc := range []struct {
		intent, value string
	}{{codeModeOn, "1"}, {codeModeOff, "0"}} {
		values := agentStartEnvironment("exec-1", "", "claude", tc.intent)
		direct := withInvocationEnvironment(LaunchPlan{Launcher: "foreground"}, base, values)
		testassert.False(t, direct.Env[envClaudeCodeMode] != tc.value || slices.Contains(direct.Argv, envClaudeCodeMode+"="+tc.value), "direct %s: env=%v argv=%v", tc.intent, direct.Env, direct.Argv)
		runtimeWindows = func() bool { return false }
		posix := withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, base, values)
		posixLine, err := paneCommand(posix)
		testassert.NoErr(t, err, "posix %s paneCommand: %v", tc.intent, err)
		testassert.False(t, posix.ShellEnv[envClaudeCodeMode] != tc.value || !strings.HasPrefix(posixLine, "env ") || !strings.Contains(posixLine, envClaudeCodeMode+"="+tc.value), "posix %s: shell env=%v line=%q", tc.intent, posix.ShellEnv, posixLine)
		runtimeWindows = func() bool { return true }
		windows := withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, base, values)
		testassert.False(t, windows.ShellEnv[envClaudeCodeMode] != tc.value || windows.Argv[0] == "env", "windows %s: shell env=%v argv=%v", tc.intent, windows.ShellEnv, windows.Argv)
	}
	testassert.NoKey(t, agentStartEnvironment("exec-1", "", "claude", codeModeNone), envClaudeCodeMode, "intent none injected the variable")
}

// codexScanFixture returns the sessions root and launch directory of a fresh board.
func codexScanFixture(t *testing.T) (root, cwd string) {
	t.Helper()
	board, _, _ := setupBoard(t)
	root, err := filepath.Abs(codexSessionsRoot())
	testassert.NoErr(t, err)
	return root, filepath.Dir(board)
}

func TestCodexOrchestratorDiscoveryMatchesOnlyThisInstruction(t *testing.T) {
	const instruction = "Orchestrate 1 Kanban tasks as the plan orchestrator; full instructions are in the UTF-8 task file at /tmp/this-launch.md; read the complete file first and follow it exactly."
	const otherInstruction = "Orchestrate 1 Kanban tasks as the plan orchestrator; full instructions are in the UTF-8 task file at /tmp/other-launch.md; read the complete file first and follow it exactly."
	for _, test := range []struct {
		name, kind, prompt, message string
		want                        bool
	}{
		{"this orchestrator", sessionKindOrchestrate, instruction, instruction, true},
		{"instruction prefix", sessionKindOrchestrate, instruction, instruction + "\nMore context", true},
		{"another task file", sessionKindOrchestrate, instruction, otherInstruction, false},
		{"first card", sessionKindOrchestrate, instruction, codexPromptPrefixes("task-1")[0], false},
		{"empty instruction", sessionKindOrchestrate, "", instruction, false},
		{"card ignores orchestrator", "", instruction, instruction, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, cwd := codexScanFixture(t)
			start := nowFn().UTC()
			writeTestRollout(t, "candidate-session", cwd, test.message, start)
			scan, err := (codexSessionProvider{}).Scan(sessionLaunch{Kind: test.kind, TaskID: "task-1", Prompt: test.prompt, CWD: cwd, Start: start}, nil)
			testassert.NoErr(t, err)
			got, err := scan.Candidates(t.Context())
			testassert.NoErr(t, err)
			if test.want {
				testassert.False(t, len(got) != 1 || got[0] != "candidate-session", "candidates=%v, want candidate-session", got)
			} else if len(got) != 0 {
				t.Fatalf("unexpected candidates=%v", got)
			}
		})
	}
}

func TestCodexSnapshotReadsNoRollout(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions enforced for the current user")
	}
	codexScanFixture(t)
	unreadable := codexRolloutAt(t, "task", "unreadable", "unreadable-session", "", time.Now())
	testassert.NoErr(t, os.Chmod(unreadable.Path, 0))
	t.Cleanup(func() { _ = os.Chmod(unreadable.Path, 0o600) })
	def := config.AgentFor("codex").Session
	previous, err := sessionDiscoverSnapshot(&def, "task", true, nil, t.TempDir(), LaunchPlan{}.launchTimeout)
	testassert.False(t, err != nil || len(previous) != 0, "previous=%v err=%v", previous, err)
}

func TestCodexScanSkipsSessionsCreatedBeforeLaunch(t *testing.T) {
	root, cwd := codexScanFixture(t)
	const task = "task-1"
	launchStart := time.Now()
	// The same card's earlier session keeps writing during the launch: a fresh
	// mtime must not make it a candidate.
	old := codexRolloutAt(t, task, "running", "running-session", "", launchStart.Add(-time.Minute))
	appendRolloutPrompt(t, old.Path, codexPromptPrefixes(task)[0]+" again")
	undated := codexRolloutAt(t, task, "undated", "undated-session", "", launchStart.Add(time.Second))
	setRolloutTimestamp(t, undated.Path, nil)
	invalid := codexRolloutAt(t, task, "invalid-time", "invalid-time-session", "", launchStart.Add(time.Second))
	setRolloutTimestamp(t, invalid.Path, "not a time")
	scan := newCodexRolloutScan(root, codexPromptPrefixes(task), launchStart, cwd)
	got, err := scan.candidates(context.Background(), launchStart.Add(time.Second))
	testassert.False(t, err != nil || len(got) != 0, "candidates=%v err=%v", got, err)
	opened := scan.opened
	codexRolloutAt(t, task, "new", "new-session", "", launchStart.Add(time.Second))
	got, err = scan.candidates(context.Background(), launchStart.Add(2*time.Second))
	testassert.False(t, err != nil || len(got) != 1 || got[0] != "new-session", "candidates=%v err=%v", got, err)
	testassert.Eq(t, scan.opened, opened+1, "settled rollouts reopened: opened")
}

func TestCodexScanToleratesMissingDateDirectories(t *testing.T) {
	root, cwd := codexScanFixture(t)
	scan := newCodexRolloutScan(root, codexPromptPrefixes("task"), time.Now(), cwd)
	got, err := scan.candidates(context.Background(), time.Now())
	testassert.False(t, err != nil || len(got) != 0, "candidates=%v err=%v", got, err)
}

func TestCodexScanIgnoresCodexTimeZone(t *testing.T) {
	previous := time.Local
	time.Local = time.FixedZone("UTC+9", 9*60*60)
	t.Cleanup(func() { time.Local = previous })
	root, cwd := codexScanFixture(t)
	const task = "task-1"
	// The launch sits just before UTC midnight, so the new session lands in the
	// next UTC date directory.
	launchStart := time.Date(2026, 10, 13, 23, 59, 58, 0, time.UTC)
	created := launchStart.Add(3 * time.Second)
	for _, offset := range []int{-10, 0, 14} {
		zone := time.FixedZone("codex", offset*60*60)
		name := fmt.Sprintf("%s-tz%+d", created.In(zone).Format(codexRolloutNameLayout), offset)
		id := fmt.Sprintf("tz%d-session", offset+12) // ids allow no "+"
		file := codexRolloutAt(t, task, name, id, "", created)
		// Codex files the rollout under the date of its own time zone.
		local := filepath.Join(root, filepath.FromSlash(created.In(zone).Format("2006/01/02")))
		testassert.NoErr(t, os.MkdirAll(local, 0o700))
		moved := filepath.Join(local, filepath.Base(file.Path))
		testassert.NoErr(t, os.Rename(file.Path, moved))
		scan := newCodexRolloutScan(root, codexPromptPrefixes(task), launchStart, cwd)
		got, err := scan.candidates(context.Background(), created)
		testassert.False(t, err != nil || len(got) != 1 || got[0] != id, "offset %+d: candidates=%v err=%v", offset, got, err)
		testassert.NoErr(t, os.Remove(moved))
	}
}

func TestCodexScanOpensNoOldRollout(t *testing.T) {
	root, cwd := codexScanFixture(t)
	const task = "task-1"
	launchStart := time.Now()
	old := launchStart.AddDate(0, -3, 0)
	for index := range 2000 {
		created := old.Add(time.Duration(index) * time.Hour)
		codexRolloutAt(t, task, fmt.Sprintf("%s-old-%d", created.UTC().Format(codexRolloutNameLayout), index), fmt.Sprintf("old-%d", index), "", created)
	}
	// Named within the candidate days but more than the name skew before launch.
	stale := launchStart.Add(-codexRolloutNameSkew - time.Hour)
	codexRolloutAt(t, task, stale.UTC().Format(codexRolloutNameLayout)+"-stale", "stale-session", "", stale)
	codexRolloutAt(t, task, launchStart.UTC().Format(codexRolloutNameLayout)+"-new", "new-session", "", launchStart.Add(time.Second))
	scan := newCodexRolloutScan(root, codexPromptPrefixes(task), launchStart, cwd)
	got, err := scan.candidates(context.Background(), launchStart.Add(time.Second))
	testassert.False(t, err != nil || len(got) != 1 || got[0] != "new-session", "candidates=%v err=%v", got, err)
	testassert.Eq(t, scan.opened, 1, "opened")
}

func appendRolloutPrompt(t *testing.T, path, prompt string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	testassert.NoErr(t, err)
	defer file.Close()
	record := map[string]any{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": prompt}}
	testassert.NoErr(t, json.NewEncoder(file).Encode(record))
}

// setRolloutTimestamp rewrites the session_meta payload timestamp; nil removes it.
func setRolloutTimestamp(t *testing.T, path string, value any) {
	t.Helper()
	data := []byte(testkit.ReadFile(t, path))
	var records []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	for decoder.More() {
		var record map[string]any
		testassert.NoErr(t, decoder.Decode(&record))
		records = append(records, record)
	}
	payload := records[0]["payload"].(map[string]any)
	if value == nil {
		delete(payload, "timestamp")
	} else {
		payload["timestamp"] = value
	}
	file, err := os.Create(path)
	testassert.NoErr(t, err)
	defer file.Close()
	for _, record := range records {
		testassert.NoErr(t, json.NewEncoder(file).Encode(record))
	}
}

// capsBackend drives the fake tmux under its own launcher name with another
// capability set, so a remote start can run on the capabilities of a launcher
// the tests have no fake for.
type capsBackend struct {
	terminal.Backend
	name string
	caps terminal.Capabilities
}

func (b capsBackend) Name() string                        { return b.name }
func (b capsBackend) Capabilities() terminal.Capabilities { return b.caps }
func (b capsBackend) AutoDetect(func(string) string) bool { return false }

// ParseAddress claims only this backend's own addresses: the registry is
// global, so later tests probe every registered backend.
func (b capsBackend) ParseAddress(value string) (terminal.Address, bool) {
	rest, ok := strings.CutPrefix(value, b.name+":")
	if !ok {
		return terminal.Address{}, false
	}
	return b.Backend.ParseAddress("tmux:" + rest)
}

// Capability sets of the launchers under test.
var (
	herdrCoreCaps = terminal.Capabilities{Container: true, PaneMetadata: true, AgentIdentity: true, ProgramStatus: true}
	herdrCaps     = terminal.Capabilities{Container: true, AgentIdentity: true, SessionReport: true}
	unmarkedCaps  = terminal.Capabilities{Container: true}
)

// registerCapsLauncher registers name over the fake tmux with caps and returns it.
func registerCapsLauncher(t *testing.T, name string, caps terminal.Capabilities) string {
	t.Helper()
	tmux, ok := terminal.Lookup("tmux")
	testassert.True(t, ok, "tmux backend is not registered")
	terminal.Register(capsBackend{Backend: tmux, name: name, caps: caps})
	backend, _ := terminal.Lookup(name)
	testassert.False(t, backend.Capabilities() != caps, "launcher %s is registered with other capabilities", name)
	return name
}

// statusCapsBackend is a capsBackend whose terminal recognizes the agent of
// every live pane and reports it idle, the state a session rename waits for on
// an agent identity terminal.
type statusCapsBackend struct {
	capsBackend
	agent string
}

func (b statusCapsBackend) PaneFacts(ctx context.Context, conn terminal.Conn, pane string) (terminal.PaneFacts, error) {
	facts, err := b.capsBackend.PaneFacts(ctx, conn, pane)
	if err != nil || facts.Gone {
		return facts, err
	}
	facts.Agent, facts.AgentStatus = b.agent, "idle"
	return facts, nil
}

// registerStatusLauncher registers name over the fake tmux as an agent
// identity terminal that reports agent idle in every live pane.
func registerStatusLauncher(t *testing.T, name, agent string) string {
	t.Helper()
	tmux, ok := terminal.Lookup("tmux")
	testassert.True(t, ok, "tmux backend is not registered")
	terminal.Register(statusCapsBackend{capsBackend{Backend: tmux, name: name, caps: herdrCaps}, agent})
	return name
}

// executionUpdates records the execution updates the fixture server receives.
// refuse, when set, answers an update with a conflict instead of serving it.
type executionUpdates struct {
	mu      sync.Mutex
	updates []api.ExecutionUpdate
	refuse  func(api.ExecutionUpdate) bool
}

func observeExecutionUpdates(t *testing.T, refuse func(api.ExecutionUpdate) bool) *executionUpdates {
	t.Helper()
	observed := &executionUpdates{refuse: refuse}
	remoteFixtureMiddleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/execution") {
				next.ServeHTTP(w, r)
				return
			}
			data, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			var update api.ExecutionUpdate
			_ = json.Unmarshal(data, &update)
			observed.mu.Lock()
			observed.updates = append(observed.updates, update)
			observed.mu.Unlock()
			if observed.refuse != nil && observed.refuse(update) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeRevisionConflict, Message: "confirmation refused by the test"})
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
			next.ServeHTTP(w, r)
		})
	}
	t.Cleanup(func() { remoteFixtureMiddleware = nil })
	return observed
}

func (o *executionUpdates) confirms() []api.ExecutionUpdate {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []api.ExecutionUpdate
	for _, update := range o.updates {
		if update.Action == api.ExecutionConfirm {
			out = append(out, update)
		}
	}
	return out
}

// codexRolloutWriter stands in for Codex: the first discovery scan of a launch
// finds the rollout Codex writes for the launch prompt, in the launch
// directory. It also counts the scans.
type codexRolloutWriter struct {
	sessionDiscoverer
	t     *testing.T
	scans *int
}

// launchedCodexSession is the id of the rollout codexRolloutWriter writes.
const launchedCodexSession = "codex-rollout-of-this-launch"

func (w codexRolloutWriter) Scan(l sessionLaunch, previous map[string]struct{}) (sessionScan, error) {
	*w.scans++
	if *w.scans == 1 {
		writeLaunchRollout(w.t, l)
	}
	return w.sessionDiscoverer.Scan(l, previous)
}

func writeLaunchRollout(t *testing.T, l sessionLaunch) {
	t.Helper()
	writeTestRollout(t, launchedCodexSession, l.CWD, l.Prompt, time.Now().UTC())
}

func writeTestRollout(t *testing.T, id, cwd, prompt string, created time.Time) string {
	t.Helper()
	root := filepath.Join(codexSessionsRoot(), filepath.FromSlash(created.Format("2006/01/02")))
	testassert.NoErr(t, os.MkdirAll(root, 0o700))
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	header := map[string]any{"type": "session_meta", "payload": map[string]any{"id": id, "cwd": cwd, "timestamp": created.Format(time.RFC3339Nano)}}
	testassert.NoErr(t, encoder.Encode(header))
	for _, message := range []string{
		"# AGENTS.md instructions\n\n<INSTRUCTIONS>\nUse global rules.\n</INSTRUCTIONS>",
		"# AGENTS.md instructions for /work\n\n<INSTRUCTIONS>\nUse project rules.\n</INSTRUCTIONS>",
		"<environment_context>\n<cwd>/work</cwd>\n</environment_context>",
		prompt,
	} {
		record := map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": message}}}}
		testassert.NoErr(t, encoder.Encode(record))
	}
	path := filepath.Join(root, "rollout-"+id+".jsonl")
	testassert.NoErr(t, os.WriteFile(path, data.Bytes(), 0o600))
	return path
}

// fakeCodexRollouts makes the next Codex launch create its rollout and returns
// the count of discovery scans.
func fakeCodexRollouts(t *testing.T) *int {
	t.Helper()
	t.Setenv("KANBAN_TMUX_SKIP_CODEX_ROLLOUT", "1")
	const mode = "hook:codex-rollout"
	wrapped, ok := sessionProviders[mode].(sessionDiscoverer)
	testassert.True(t, ok, "%s is not a discovering provider", mode)
	scans := new(int)
	sessionProviders[mode] = codexRolloutWriter{sessionDiscoverer: wrapped, t: t, scans: scans}
	t.Cleanup(func() { sessionProviders[mode] = wrapped })
	return scans
}

// remoteSessionFacts is every place a remote start records the session.
type remoteSessionFacts struct {
	card, record, credential, journal string
}

func readRemoteSessionFacts(t *testing.T, session *remote.Session, taskID string) remoteSessionFacts {
	t.Helper()
	var facts remoteSessionFacts
	task, err := session.Project.Show(t.Context(), taskID)
	testassert.NoErr(t, err)
	facts.card = board.MetadataFrom(task.Text, board.FieldSession)
	record, err := session.Project.ExecutionRecord(t.Context(), taskID)
	testassert.NoErr(t, err)
	facts.record = record.Session
	credentials, err := remote.Credentials(session.Home)
	testassert.False(t, err != nil || len(credentials) != 1, "credentials=%+v err=%v", credentials, err)
	facts.credential = credentials[0].Session
	facts.journal = launchJournal(t, session).Session
	return facts
}

// launchJournal reads the one task-launch receipt.
func launchJournal(t *testing.T, session *remote.Session) remote.LocalAction {
	t.Helper()
	root, err := session.LocalDataRoot()
	testassert.NoErr(t, err)
	files, err := filepath.Glob(filepath.Join(root, "launch-actions", "*.json"))
	testassert.NoErr(t, err)
	var found []remote.LocalAction
	for _, file := range files {
		receipt := testkit.ReadJSON[remote.LocalAction](t, file)
		if receipt.Kind == "task-launch" {
			found = append(found, receipt)
		}
	}
	testassert.Eq(t, len(found), 1, "task-launch receipts")
	return found[0]
}

// paneMarker is the session marker the fake tmux pane carries.
func paneMarker(t *testing.T, fakeRoot string) string {
	t.Helper()
	data := []byte(testkit.ReadFile(t, filepath.Join(fakeRoot, "tmux.log.pane-session")))
	return strings.TrimSpace(string(data))
}

// A Codex start on a launcher with pane metadata, such as herdr-core, records
// the discovered session on the server card, the server execution record, the
// credential, and the journal alike, and confirms the replacement.
func TestRemoteCodexStartOnPaneMetadataConfirmsTheDiscoveredSession(t *testing.T) {
	skipOnWindows(t)
	launcher := registerCapsLauncher(t, "caps-herdr-core", herdrCoreCaps)
	updates := observeExecutionUpdates(t, nil)
	_, session, task, _, fakeRoot := remoteLifecycleFixture(t, "codex-confirm-herdr-core")
	scans := fakeCodexRollouts(t)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("codex", launcher, task.TaskID)))
	testassert.NotEq(t, *scans, 0, "the start did not discover the Codex session")
	facts := readRemoteSessionFacts(t, session, task.TaskID)
	reference, ok := strings.CutPrefix(facts.credential, "codex ")
	testassert.False(t, !ok || reference == "", "credential session=%q, want codex <id>", facts.credential)
	want := remoteSessionFacts{card: facts.credential, record: facts.credential, credential: facts.credential, journal: facts.credential}
	testassert.Eq(t, facts, want, "sessions")
	testassert.Eq(t, paneMarker(t, fakeRoot), reference, "pane marker")
	confirms := updates.confirms()
	testassert.False(t, len(confirms) != 1 || confirms[0].SessionBefore != "codex" || confirms[0].SessionAfter != "codex "+reference, "confirms=%+v, want one codex -> codex %s", confirms, reference)
}

// A refused confirmation of the discovered session leaves the pane that got
// the prompt running and records the execution unresolved.
func TestRemoteCodexStartKeepsThePaneWhenTheSessionConfirmationFails(t *testing.T) {
	skipOnWindows(t)
	launcher := registerCapsLauncher(t, "caps-herdr-core", herdrCoreCaps)
	observeExecutionUpdates(t, func(u api.ExecutionUpdate) bool {
		return u.Action == api.ExecutionConfirm && u.SessionAfter != ""
	})
	_, session, task, _, fakeRoot := remoteLifecycleFixture(t, "codex-confirm-refused")
	fakeCodexRollouts(t)
	_, err := StartRemote("codex", launcher, task.TaskID)
	unresolved := requireUnresolved(t, err)
	testassert.False(t, !strings.HasPrefix(err.Error(), "started-unresolved: "+task.TaskID+" ") || unresolved.Unmarked, "err=%v unresolved=%+v", err, unresolved)
	kill, statErr := os.ReadFile(filepath.Join(fakeRoot, "tmux.log.kill"))
	testassert.True(t, errors.Is(statErr, os.ErrNotExist), "the pane was closed: %s", kill)
	record, err := session.Project.ExecutionRecord(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, record.Status, board.ExecutionUnresolved, "execution record status")
	testassert.Eq(t, launchJournal(t, session).Phase, "unresolved", "launch receipt phase")
	current, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.State != "working", "the claim was rolled back: state=%q err=%v", current.State, err)
}

// Claude allocates its session before the launch, so pane metadata changes
// nothing: the card keeps the allocated session and the start confirms
// without a replacement.
func TestRemoteClaudeStartOnPaneMetadataKeepsTheAllocatedSession(t *testing.T) {
	skipOnWindows(t)
	launcher := registerCapsLauncher(t, "caps-herdr-core", herdrCoreCaps)
	updates := observeExecutionUpdates(t, nil)
	_, session, task, _, _ := remoteLifecycleFixture(t, "claude-herdr-core")
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", launcher, task.TaskID)))
	facts := readRemoteSessionFacts(t, session, task.TaskID)
	reference, ok := strings.CutPrefix(facts.card, "claude ")
	testassert.False(t, !ok || reference == "" || facts.credential != facts.card || facts.record != facts.card, "sessions=%+v, want one claude <id>", facts)
	confirms := updates.confirms()
	testassert.False(t, len(confirms) != 1 || confirms[0].SessionBefore != "" || confirms[0].SessionAfter != "", "confirms=%+v, want one without a session replacement", confirms)
}

// Without pane metadata or a session report there is nothing to mark, so a
// Codex start neither discovers its session nor records more than the agent.
func TestRemoteCodexStartWithoutPaneMetadataKeepsTheAgentSession(t *testing.T) {
	skipOnWindows(t)
	launcher := registerCapsLauncher(t, "caps-unmarked", unmarkedCaps)
	updates := observeExecutionUpdates(t, nil)
	_, session, task, _, _ := remoteLifecycleFixture(t, "codex-unmarked")
	scans := fakeCodexRollouts(t)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("codex", launcher, task.TaskID)))
	testassert.Eq(t, *scans, 0, "discovery scans")
	facts := readRemoteSessionFacts(t, session, task.TaskID)
	testassert.False(t, facts.card != "codex" || facts.record != "codex" || facts.credential != "codex", "sessions=%+v, want codex", facts)
	confirms := updates.confirms()
	testassert.False(t, len(confirms) != 1 || confirms[0].SessionAfter != "", "confirms=%+v, want one without a session replacement", confirms)
}

// A session-reporting launcher such as herdr already recorded the discovered
// Codex session before this change; it still does.
func TestRemoteCodexStartOnSessionReportRecordsTheDiscoveredSession(t *testing.T) {
	skipOnWindows(t)
	launcher := registerCapsLauncher(t, "caps-herdr", herdrCaps)
	_, session, task, _, _ := remoteLifecycleFixture(t, "codex-session-report")
	scans := fakeCodexRollouts(t)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("codex", launcher, task.TaskID)))
	testassert.NotEq(t, *scans, 0, "the start did not discover the Codex session")
	facts := readRemoteSessionFacts(t, session, task.TaskID)
	reference, ok := strings.CutPrefix(facts.card, "codex ")
	testassert.False(t, !ok || reference == "" || facts.record != facts.card || facts.credential != facts.card || facts.journal != facts.card, "sessions=%+v, want all codex <id>", facts)
}

// A Codex execution started on a pane metadata launcher records the same
// session on the card and the credential, so a native resume of the stopped
// executor passes the identity check and resumes that Codex session.
func TestRemoteNativeResumeContinuesTheConfirmedCodexSession(t *testing.T) {
	skipOnWindows(t)
	launcher := registerCapsLauncher(t, "caps-herdr-core", herdrCoreCaps)
	session, task, _ := remoteGitFixture(t, "codex-native-resume")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	fakeCodexRollouts(t)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("codex", launcher, task.TaskID)))
	old := markRemoteExecutorStopped(t, session, task.TaskID)
	testassert.Eq(t, old.Session, "codex "+launchedCodexSession, "credential session")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{task.TaskID, "--launcher", launcher, "--message", "Continue the Codex session"})
	})
	testassert.Eq(t, code, 0, "resume exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	next, found, err := session.Credential(task.TaskID)
	testassert.False(t, err != nil || !found || next.Generation != old.Generation+1 || next.Session != old.Session, "continuation credential: %+v %v", next, err)
	command := lastCommand(t, filepath.Dir(os.Getenv("KANBAN_TMUX_LOG")))
	testassert.False(t, !strings.Contains(command, "/codex resume ") || !strings.Contains(command, " "+launchedCodexSession+" ") && !strings.Contains(command, " "+launchedCodexSession+"'"), "resume command does not continue the Codex session: %s", command)
}

func readLaunchDiagnostic(t *testing.T, service *remote.Session, task string) remote.LaunchFailureRecord {
	t.Helper()
	root, err := service.LocalDataRoot()
	testassert.NoErr(t, err)
	entries, err := os.ReadDir(filepath.Join(root, "launch-failures", task))
	testassert.False(t, err != nil || len(entries) != 1, "diagnostics: %v %v", entries, err)
	record := testkit.ReadJSON[remote.LaunchFailureRecord](t, filepath.Join(root, "launch-failures", task, entries[0].Name()))
	return record
}
func TestRemoteLaunchFailureDiagnosticOutcomes(t *testing.T) {
	for _, mode := range []string{"rolled_back", "unresolved", "rollback_failed"} {
		t.Run(mode, func(t *testing.T) {
			skipOnWindows(t)
			cfg, service, task, _, _ := remoteLifecycleFixture(t, "diagnostics-"+strings.ReplaceAll(mode, "_", "-"))
			launcher := renameRetryAgent(t, cfg)
			if mode == "rollback_failed" {
				t.Setenv("KANBAN_TMUX_KILL_FAIL", "1")
			}
			agent := "claude"
			if mode == "unresolved" {
				agent = "devin"
				launcher = "tmux"
				lateDiscoveryFailure(t, func() {
					credential, found, err := service.Credential(task.TaskID)
					testassert.False(t, err != nil || !found, "credential: %v", err)
					current, err := service.Project.Show(t.Context(), task.TaskID)
					testassert.NoErr(t, err)
					_, err = service.Project.PutDocument(t.Context(), "progress", task.TaskID, documentForDiagnostic(current.Revision), credential.Claim())
					testassert.NoErr(t, err)
				})
			}
			_, err := StartRemote(agent, launcher, task.TaskID)
			var diagnostic *diagnosticFailure
			testassert.False(t, !errors.As(err, &diagnostic) || diagnostic.path == "", "diagnostic error: %v", err)
			record := readLaunchDiagnostic(t, service, task.TaskID)
			testassert.False(t, record.Outcome != mode || record.TaskID != task.TaskID || record.ExecutionID == "" || record.Generation != 1 || record.Verb != "start" || record.Takeover || record.KanderVersion == "", "record: %+v", record)
			testassert.False(t, mode != "unresolved" && (record.Screen.Text != "TRUST_DIALOG" || strings.Contains(record.Error, "TRUST_DIALOG") || record.Phase != phaseRenameReady || record.Code != "launch.pane_ready_blocked"), "rollback summary: %+v", record)
		})
	}
}

func TestRemoteLaunchDiagnosticWriteFailureOnlyWarns(t *testing.T) {
	skipOnWindows(t)
	cfg, service, task, _, _ := remoteLifecycleFixture(t, "diagnostic-write-failure")
	launcher := renameRetryAgent(t, cfg)
	root, err := service.LocalDataRoot()
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "launch-failures"), []byte("obstruction"), 0o600))
	result, err := StartRemote("claude", launcher, task.TaskID)
	var diagnostic *diagnosticFailure
	testassert.False(t, !errors.As(err, &diagnostic) || diagnostic.path != "" || len(result.Warnings) != 1, "write failure result=%+v error=%v", result, err)
	current, err := service.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.State != "todo", "write failure changed rollback: %+v %v", current, err)
}

func TestRemoteLaunchDiagnosticJSONNotice(t *testing.T) {
	skipOnWindows(t)
	cfg, service, task, _, _ := remoteLifecycleFixture(t, "diagnostic-json")
	launcher := renameRetryAgent(t, cfg)
	status, out, stderr := commandtest.Capture(func() int {
		return RunStartRemote([]string{"--json", "--agent", "claude", "--launcher", launcher, task.TaskID})
	})
	testassert.False(t, status != 1 || out != "", "JSON status=%d stderr=%q output=%s", status, stderr, out)
	object := testkit.UnmarshalJSON[struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
		Notices []struct{ Code, Message string } `json:"notices"`
	}](t, []byte(stderr))
	testassert.Eq(t, object.Error.Code, "failed", "error fields changed: %s", out)
	found := false
	for _, notice := range object.Notices {
		if notice.Code == "launch_diagnostics" {
			found = strings.Contains(notice.Message, "launch.pane_ready_blocked") && strings.Contains(notice.Message, service.Home)
		}
	}
	testassert.True(t, found, "missing JSON diagnostics: %s", out)
}

func TestRollbackReasonExcludesScreen(t *testing.T) {
	skipOnWindows(t)
	previous := remoteFixtureMiddleware
	t.Cleanup(func() { remoteFixtureMiddleware = previous })
	var reason string
	remoteFixtureMiddleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/execution") {
				// Read through a tee so the service receives exactly the same request.
				captureRollbackReason(r, &reason)
			}
			next.ServeHTTP(w, r)
		})
	}
	cfg, service, task, _, _ := remoteLifecycleFixture(t, "diagnostic-server-reason")
	launcher := renameRetryAgent(t, cfg)
	testassert.Err(t, testassert.ErrOf(StartRemote("claude", launcher, task.TaskID)), "expected failure")
	record, found, err := board.CurrentExecution(service.Info.BoardPath, task.TaskID)
	testassert.False(t, err != nil || !found || record.Failure != reason || strings.Contains(record.Failure, "TRUST_DIALOG"), "server failure: %+v %t %v", record, found, err)
	testassert.False(t, !strings.Contains(reason, "launch.pane_ready_blocked (rename-ready)") || strings.Contains(reason, "TRUST_DIALOG") || len(reason) > 300, "rollback reason: %s", reason)
}

func documentForDiagnostic(revision uint64) api.Document {
	return api.Document{Path: "progress.md", Text: "executor progress", ExpectedRevision: revision}
}
func captureRollbackReason(r *http.Request, reason *string) {
	data, _ := io.ReadAll(r.Body)
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(data))
	var update api.ExecutionUpdate
	if json.Unmarshal(data, &update) == nil && update.Action == api.ExecutionRollback {
		*reason = update.Reason
	}
}

func requireNoLaunchDiagnostic(t *testing.T, service *remote.Session, task string) {
	t.Helper()
	root, err := service.LocalDataRoot()
	testassert.NoErr(t, err)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(root, "launch-failures", task)))), "unexpected launch diagnostic")
}

func TestRemoteWorkspaceFailureHasNoLaunchDiagnostic(t *testing.T) {
	skipOnWindows(t)
	previous := remoteFixtureMiddleware
	t.Cleanup(func() { remoteFixtureMiddleware = previous })
	var reason string
	remoteFixtureMiddleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/execution") {
				data, _ := io.ReadAll(r.Body)
				_ = r.Body.Close()
				r.Body = io.NopCloser(bytes.NewReader(data))
				var update api.ExecutionUpdate
				if json.Unmarshal(data, &update) == nil {
					if update.Action == api.ExecutionWorkspace {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusBadRequest)
						_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInvalidRequest, Message: "workspace refused"})
						return
					}
					if update.Action == api.ExecutionRollback {
						reason = update.Reason
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
	f := newStartBaseFixture(t)
	task := f.todo(t, "diagnostic-workspace-failure", "- INTEGRATION_TARGET: v2")
	testassert.Err(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)), "workspace failure succeeded")
	testassert.Eq(t, reason, "", "workspace rollback reason")
	requireNoLaunchDiagnostic(t, f.session, task.TaskID)
	current, err := f.session.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.State != "todo", "workspace rollback: %+v %v", current, err)
}

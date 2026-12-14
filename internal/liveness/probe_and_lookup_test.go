package liveness

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/worker"
)

// The terminal programs are found through the base environment of the worker.
func TestTerminalProgramsAreFoundThroughTheBaseEnvironment(t *testing.T) {
	testassert.Eq(t, reflect.ValueOf(lookPath).Pointer(), reflect.ValueOf(process.LookPath).Pointer(), "lookPath is not process.LookPath")
}

// A missing terminal program is named by the backend that owns the WINDOW,
// not by the herdr or tmux wording.
func TestClassifyNamesMissingTerminalProgram(t *testing.T) {
	resetLang(t)
	original := lookPath
	lookPath = func(string) (string, error) { return "", errors.New("not found") }
	defer func() { lookPath = original }()
	for window, program := range map[string]string{"luvus:7:7": "luvus", "herdr:w1:t1:w1:p1": "herdr", "tmux:$1:@1:%1": "tmux"} {
		rep := ClassifyTaskContext(context.Background(), board.Entry{TaskID: "missing"}, "- SESSION: codex wanted\n- WINDOW: "+window+"\n")
		want := config.Text("terminal.executable_not_in_path", program)
		testassert.False(t, rep.Status != Unknown || rep.Detail != want, "%s: report=%+v; want %q", window, rep, want)
	}
}

func installGlobalAgent(t *testing.T, name, body string) {
	t.Helper()
	dir := t.TempDir()
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o600))
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Path: dir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
}

func TestConfiguredProcessNameReverseLookup(t *testing.T) {
	installPOSIXFakes(t, true)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	installGlobalAgent(t, "wrapped", `{
  "schema_version": 2,
  "name": "wrapped",
  "path": "wrapped",
  "process_name": "node",
  "args": {"start": ["--session-id", "{session}"], "resume": ["--resume", "{session}"]},
  "session": {"mode": "generated"}
}`)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	t.Setenv("KANBAN_TMUX_LIST_PANES", "%9\t$9\tnine\t@9\tnode\t0\twanted\t")
	got, err := ReverseLookup(context.Background(), backendFor(t, "tmux"), "tmux", TaskSession{Agent: "wrapped", Reference: "wanted"})
	testassert.False(t, err != nil || got.Pane != "%9", "%+v %v", got, err)
	testassert.NotNil(t, ParseTaskSession("- SESSION: wrapped wanted\n"), "custom metadata rejected")
}

func TestBuiltinPiProcessNameReverseLookup(t *testing.T) {
	installPOSIXFakes(t, true)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	t.Setenv("KANBAN_TMUX_LIST_PANES", "%8\t$8\teight\t@8\tnode\t0\twanted\t\n%9\t$9\tnine\t@9\tpi\t0\twanted\t")
	got, err := ReverseLookup(context.Background(), backendFor(t, "tmux"), "tmux", TaskSession{Agent: "pi", Reference: "wanted"})
	testassert.False(t, err != nil || got.Pane != "%9", "%+v %v", got, err)
}

// fakeAgentBackend answers agent lists and pane facts from memory and counts
// the calls. Unused Backend methods stay nil and would panic if called.
type fakeAgentBackend struct {
	terminal.Backend
	name     string
	identity bool
	process  bool
	lister   bool
	listErr  error
	panes    []terminal.AgentPane
	facts    map[string]terminal.PaneFacts

	mu         sync.Mutex
	listCalls  int
	factsCalls []string
}

func (b *fakeAgentBackend) Name() string       { return b.name }
func (b *fakeAgentBackend) Executable() string { return b.name }
func (b *fakeAgentBackend) Capabilities() terminal.Capabilities {
	return terminal.Capabilities{Container: true, AgentIdentity: b.identity, ForegroundProcess: b.process, PaneMetadata: b.process}
}

func (b *fakeAgentBackend) PaneFacts(_ context.Context, _ terminal.Conn, pane string) (terminal.PaneFacts, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.factsCalls = append(b.factsCalls, pane)
	facts, ok := b.facts[pane]
	if !ok {
		return terminal.PaneFacts{Gone: true}, nil
	}
	return facts, nil
}

func (b *fakeAgentBackend) AgentList(context.Context, terminal.Conn) ([]terminal.AgentPane, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.listCalls++
	if !b.lister {
		return nil, terminal.ErrUnsupported
	}
	return b.panes, b.listErr
}

// useFakeBackends routes WINDOW values "<name>:<pane>" to the given backends.
func useFakeBackends(t *testing.T, backends ...*fakeAgentBackend) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
	resetLang(t)
	byName := map[string]*fakeAgentBackend{}
	for _, backend := range backends {
		byName[backend.name] = backend
	}
	originalResolve, originalLook := resolveWindow, lookPath
	resolveWindow = func(window string) (terminal.Backend, terminal.Address, bool) {
		name, pane, ok := strings.Cut(window, ":")
		backend, known := byName[name]
		if !ok || !known {
			return nil, terminal.Address{}, false
		}
		return backend, terminal.Address{Container: "tab", Pane: pane}, true
	}
	lookPath = func(name string) (string, error) { return name, nil }
	t.Cleanup(func() { resolveWindow, lookPath = originalResolve, originalLook })
}

func TestObserveAgentStatusListsEachBackendOnce(t *testing.T) {
	herdr := &fakeAgentBackend{name: "herdr", identity: true, lister: true, panes: []terminal.AgentPane{
		{Pane: "p1", Agent: "claude", AgentStatus: "working", AgentSession: "s1", AgentSessionKind: "id"},
		{Pane: "p2", Agent: "claude", AgentStatus: "blocked", AgentSession: "s2", AgentSessionKind: "id"},
		{Pane: "p3", Agent: "claude", AgentStatus: "idle"},
		{Pane: "p4", Agent: "claude", AgentStatus: "done", AgentSession: "other", AgentSessionKind: "id"},
		{Pane: "p5", Agent: "codex", AgentStatus: "working"},
	}}
	useFakeBackends(t, herdr)
	reports := ObserveAgentStatus(context.Background(), []AgentStatusInput{
		{TaskID: "working", Session: "claude s1", Window: "herdr:p1"},
		{TaskID: "blocked", Session: "claude s2", Window: "herdr:p2"},
		{TaskID: "no-session-report", Session: "claude s3", Window: "herdr:p3"},
		{TaskID: "session-differs", Session: "claude s4", Window: "herdr:p4"},
		{TaskID: "agent-differs", Session: "claude s5", Window: "herdr:p5"},
	}, BatchOptions{})
	want := []struct{ status, runtime string }{
		{Alive, "working"}, {Alive, "blocked"}, {Alive, "idle"}, {Stopped, Unknown}, {Stopped, Unknown},
	}
	for index, rep := range reports {
		testassert.False(t, rep.Status != want[index].status || rep.RuntimeState != want[index].runtime || rep.ObservedAt.IsZero(), "%s: %+v; want %+v", rep.TaskID, rep, want[index])
	}
	testassert.False(t, herdr.listCalls != 1 || len(herdr.factsCalls) != 0, "list=%d facts=%v", herdr.listCalls, herdr.factsCalls)
}

func TestObserveAgentStatusFallsBackToPaneFacts(t *testing.T) {
	plain := &fakeAgentBackend{name: "plain", identity: true, facts: map[string]terminal.PaneFacts{"p1": {Agent: "claude", AgentStatus: "done"}}}
	listed := &fakeAgentBackend{name: "listed", identity: true, lister: true, facts: map[string]terminal.PaneFacts{"moved": {Agent: "claude", AgentStatus: "working"}}}
	useFakeBackends(t, plain, listed)
	reports := ObserveAgentStatus(context.Background(), []AgentStatusInput{
		{TaskID: "unsupported", Session: "claude", Window: "plain:p1"},
		{TaskID: "not-listed", Session: "claude", Window: "listed:moved"},
		{TaskID: "gone", Session: "claude", Window: "listed:gone"},
	}, BatchOptions{})
	testassert.False(t, reports[0].Status != Alive || reports[0].RuntimeState != "done", "unsupported list: %+v", reports[0])
	testassert.False(t, reports[1].Status != Alive || reports[1].RuntimeState != "working", "pane missing from list: %+v", reports[1])
	testassert.Eq(t, reports[2].Status, Stopped, "gone pane: %+v", reports[2])
	testassert.False(t, len(plain.factsCalls) != 1 || listed.listCalls != 1 || len(listed.factsCalls) != 2, "plain=%v listed list=%d facts=%v", plain.factsCalls, listed.listCalls, listed.factsCalls)
}

func TestObserveAgentStatusIsolatesFailedList(t *testing.T) {
	broken := &fakeAgentBackend{name: "broken", identity: true, lister: true, listErr: errors.New("socket refused")}
	healthy := &fakeAgentBackend{name: "healthy", identity: true, lister: true, panes: []terminal.AgentPane{{Pane: "p1", Agent: "claude", AgentStatus: "working"}}}
	useFakeBackends(t, broken, healthy)
	reports := ObserveAgentStatus(context.Background(), []AgentStatusInput{
		{TaskID: "broken", Session: "claude", Window: "broken:p1"},
		{TaskID: "healthy", Session: "claude", Window: "healthy:p1"},
	}, BatchOptions{})
	testassert.False(t, reports[0].Status != Unknown || !strings.Contains(reports[0].Detail, "socket refused") || len(broken.factsCalls) != 0, "broken: %+v facts=%v", reports[0], broken.factsCalls)
	testassert.False(t, reports[1].Status != Alive || reports[1].RuntimeState != "working", "healthy: %+v", reports[1])
}

func TestObserveAgentStatusRejectsUnobservableInputs(t *testing.T) {
	tmux := &fakeAgentBackend{name: "tmux", lister: true}
	useFakeBackends(t, tmux)
	reports := ObserveAgentStatus(context.Background(), []AgentStatusInput{
		{TaskID: "no-session", Window: "tmux:p1"},
		{TaskID: "bad-window", Session: "claude", Window: "nowhere"},
		{TaskID: "no-identity", Session: "claude", Window: "tmux:p1"},
	}, BatchOptions{})
	for _, rep := range reports {
		testassert.False(t, rep.Status != Unknown || rep.ObservationValid, "%s: %+v", rep.TaskID, rep)
	}
	testassert.False(t, tmux.listCalls != 0 || len(tmux.factsCalls) != 0, "probed an unobservable card: list=%d facts=%v", tmux.listCalls, tmux.factsCalls)
}

func TestObserveAgentStatusSkipsProbesAfterDeadline(t *testing.T) {
	plain := &fakeAgentBackend{name: "plain", identity: true}
	useFakeBackends(t, plain)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reports := ObserveAgentStatus(ctx, []AgentStatusInput{{TaskID: "late", Session: "claude", Window: "plain:p1"}}, BatchOptions{})
	testassert.False(t, reports[0].Status != Unknown || len(plain.factsCalls) != 0, "report=%+v facts=%v", reports[0], plain.factsCalls)
}

// A process-pane backend (tmux, dsh) is classified by the foreground command
// and the session marker, never by an agent list or a reverse lookup.
func TestObserveAgentStatusClassifiesProcessPanes(t *testing.T) {
	dsh := &fakeAgentBackend{name: "dsh", process: true, lister: true, facts: map[string]terminal.PaneFacts{
		"p1": {Command: "claude", Dead: "0", InMode: "0", SessionMarker: "s1"},
		"p2": {Command: "sh", Dead: "1", InMode: "0", SessionMarker: "s2"},
		"p3": {Command: "claude", Dead: "0", InMode: "0"},
	}}
	useFakeBackends(t, dsh)
	reports := ObserveAgentStatus(t.Context(), []AgentStatusInput{
		{TaskID: "alive", Session: "claude s1", Window: "dsh:p1"},
		{TaskID: "exited", Session: "claude s2", Window: "dsh:p2"},
		{TaskID: "unmarked", Session: "claude s3", Window: "dsh:p3"},
		{TaskID: "gone", Session: "claude s4", Window: "dsh:p4"},
	}, BatchOptions{})
	want := map[string]string{"alive": Alive, "exited": Stopped, "unmarked": Unknown, "gone": Stopped}
	for _, rep := range reports {
		testassert.False(t, rep.Status != want[rep.TaskID] || rep.ObservationValid != (rep.Status != Unknown), "%s: %+v", rep.TaskID, rep)
	}
	testassert.False(t, dsh.listCalls != 0 || len(dsh.factsCalls) != 4, "list=%d facts=%v", dsh.listCalls, dsh.factsCalls)
}

func TestObserveExecutorsKeepsUnobservableExecutorsUnknown(t *testing.T) {
	statuses := ObserveExecutors(t.Context(), []remote.RetainedExecution{{TaskID: "20261101-gc-task", Session: "claude s-1"}, {TaskID: "20261101-gc-task", Window: "herdr:pane-1"}})
	testassert.False(t, len(statuses) != 2 || statuses[0] != Unknown || statuses[1] != Unknown, "an execution without a session or a window is unknown: %v", statuses)
}

// A stale recorded pane is no proof the executor stopped: the session that
// moved to another pane is found by reverse lookup, and its worktree stays.
func TestObserveExecutorsFindsAnExecutorThatMovedPanes(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	file := writePiSessionFile(t, "wanted")
	t.Setenv("KANBAN_HERDR_STALE_PANE", "w1:p1")
	t.Setenv("KANBAN_HERDR_SESSION_KIND", "path")
	t.Setenv("KANBAN_HERDR_AGENT", "pi")
	t.Setenv("KANBAN_HERDR_SESSION", file)
	t.Setenv("KANBAN_HERDR_LIST_JSON", listJSON(herdrRow("w9:t9", "w9:p9", "pi", `{"kind":"path","value":"`+file+`"}`)))
	statuses := ObserveExecutors(t.Context(), []remote.RetainedExecution{{TaskID: "20261101-gc-task", Session: "pi wanted", Window: "herdr:w1:t1:w1:p1"}})
	testassert.False(t, len(statuses) != 1 || statuses[0] != Drifted, "an executor in another pane is found there, not taken for stopped: %v", statuses)
}

// A stale address of a session without a reference was never searched for:
// the card classification calls it stopped, the gc keeps it unknown.
func TestObserveExecutorsKeepsAnUnsearchedStaleSessionUnknown(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	t.Setenv("KANBAN_HERDR_STALE_PANE", "w1:p1")
	t.Setenv("KANBAN_HERDR_AGENT", "pi")
	report := ClassifyTask(board.Entry{TaskID: "20261101-gc-task"}, classifyText("pi", "herdr:w1:t1:w1:p1"))
	testassert.False(t, report.Status != Stopped, "the premise: a card classification calls it stopped: %+v", report)
	statuses := ObserveExecutors(t.Context(), []remote.RetainedExecution{{TaskID: "20261101-gc-task", Session: "pi", Window: "herdr:w1:t1:w1:p1"}})
	testassert.False(t, len(statuses) != 1 || statuses[0] != Unknown, "a stale session without a reference is unknown: %v", statuses)
}

// An executor without a terminal container is never classified through a
// local board: from a checkout that still holds a board, the gc reads it
// unknown and no file of that board, its locks and control directory
// included, is created or changed.
func TestObserveExecutorsNeverReadsALocalBoard(t *testing.T) {
	resetLang(t)
	dir := tempBoard(t)
	id := todayID("gc-probe")
	testassert.NoErr(t, testassert.ErrOf(board.NewTask(dir, "chore", "gc-probe", "gc-probe", "en", false)))
	t.Chdir(dir)
	before := treeState(t, dir)
	for _, window := range []string{"foreground", "console"} {
		statuses := ObserveExecutors(t.Context(), []remote.RetainedExecution{{TaskID: id, Session: "claude s-1", Window: window}})
		testassert.False(t, len(statuses) != 1 || statuses[0] != Unknown, "%s: %v", window, statuses)
	}
	testassert.Eq(t, treeState(t, dir), before, "the board changed")
}

// treeState lists every path below dir with the size of each file.
func treeState(t *testing.T, dir string) string {
	t.Helper()
	var out strings.Builder
	testassert.NoErr(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(&out, "%s %d\n", path, info.Size())
		return nil
	}))
	return out.String()
}

func processNameOverride(t *testing.T) {
	t.Helper()
	// The user environment is kept out before useFakeBackends saves the scope
	// configuration, whose launcher check loads the terminal definitions.
	global := filepath.Join(t.TempDir(), "gitconfig")
	testassert.NoErr(t, os.WriteFile(global, nil, 0o600))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	terminal.ReloadDefinitions()
	t.Cleanup(terminal.ReloadDefinitions)
	useFakeBackends(t, &fakeAgentBackend{name: "proc", process: true, facts: map[string]terminal.PaneFacts{
		"p1": {Command: "codex-project", Dead: "0", InMode: "0", SessionMarker: "id-1"},
	}})
	installGlobalAgent(t, "codex", `{
  "schema_version": 2,
  "name": "codex",
  "path": "codex",
  "process_name": "codex-project",
  "args": {"start": [], "resume": ["resume", "{session}"]},
  "session": {"mode": "discovered", "discovery": {"command": ["{path}", "sessions"], "format": "lines", "timeout_ms": 5000}}
}`)
}

func requireAlive(t *testing.T, address worker.AgentAddress) {
	t.Helper()
	got := observeWorkerAgent(t.Context(), address)
	testassert.False(t, got.Status != "alive", "observation = %+v, want alive", got)
}

func TestWorkerObservationReadsTheProcessNameOfGlobalAgentDefinition(t *testing.T) {
	processNameOverride(t)
	requireAlive(t, worker.AgentAddress{Window: "proc:p1", Session: "codex id-1"})
}

func TestWorkerObservationOfACoordinatorReadsGlobalAgentDefinition(t *testing.T) {
	processNameOverride(t)
	home := t.TempDir()
	const server, client, projectID, execution = "http://server", "c-1", "project", "exec-orchestrator"
	testassert.NoErr(t, remote.SaveExecutionContext(home, remote.ExecutionContext{ServerURL: server, ClientID: client, ProjectID: projectID, ExecutionID: execution, Window: "proc:p1", Session: "codex id-1", ProjectDir: t.TempDir()}))
	c := remote.Credential{ResourceKind: "group", ServerURL: server, ClientID: client, ProjectID: projectID, TaskID: "20261127-coordinated-group", ExecutionID: execution, Generation: 1, Token: "group-secret"}
	testassert.NoErr(t, remote.RefreshExecutionContext(home, &c))
	requireAlive(t, worker.AgentAddress{Window: c.Window, Session: c.Session})
}

func backendFor(t *testing.T, name string) terminal.Backend {
	t.Helper()
	backend, ok := terminal.Lookup(name)
	testassert.True(t, ok, "backend %q is not registered", name)
	return backend
}

func TestReverseLookupOutcomes(t *testing.T) {
	const herdrMatch = `{"pane_id":"w9:p9","tab_id":"w9:t9","agent":"codex","agent_session":{"value":"wanted"}}`
	const tmuxMatch = "%9\t$9\tnine\t@9\tcodex\t0\twanted\t"
	for _, test := range []struct {
		name, channel, output, status, window string
		matches                               int
	}{
		{"herdr-zero", "herdr", `{"result":{"panes":[]}}`, Stopped, "", 0},
		{"herdr-one", "herdr", `{"result":{"panes":[` + herdrMatch + `]}}`, Drifted, "herdr:w9:t9:w9:p9", 1},
		{"herdr-many", "herdr", `{"result":{"panes":[` + herdrMatch + `,` + herdrMatch + `]}}`, Unknown, "", 2},
		{"herdr-json", "herdr", "not json", Unknown, "", -1},
		{"herdr-missing-list", "herdr", `{"result":{}}`, Unknown, "", -1},
		{"herdr-invalid-row", "herdr", `{"result":{"panes":[null]}}`, Unknown, "", -1},
		{"herdr-invalid-id", "herdr", `{"result":{"panes":[{"agent":"codex","agent_session":{"value":"wanted"}}]}}`, Unknown, "", -1},
		{"herdr-invalid-session", "herdr", `{"result":{"panes":[` + strings.Replace(herdrMatch, `"wanted"`, `42`, 1) + `]}}`, Unknown, "", -1},
		{"herdr-partial-list", "herdr", `{"result":{"panes":[` + herdrMatch + `,null]}}`, Unknown, "", -1},
		{"tmux-zero", "tmux", strings.Replace(tmuxMatch, "wanted", "other", 1), Stopped, "", 0},
		{"tmux-one", "tmux", tmuxMatch, Drifted, "tmux:$9:@9:%9", 1},
		{"tmux-session-one", "tmux-session", tmuxMatch, Drifted, "tmux-session:nine:@9:%9", 1},
		{"tmux-many", "tmux", tmuxMatch + "\n" + tmuxMatch, Unknown, "", 2},
		{"tmux-empty", "tmux", "", Unknown, "", -1},
		{"tmux-invalid-row", "tmux", "bad output", Unknown, "", -1},
		{"tmux-invalid-id", "tmux", strings.Replace(tmuxMatch, "%9", "", 1), Unknown, "", -1},
		{"tmux-invalid-dead", "tmux", strings.Replace(tmuxMatch, "\t0\t", "\tbad\t", 1), Unknown, "", -1},
		{"tmux-partial-list", "tmux", tmuxMatch + "\nbad output", Unknown, "", -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			resetLang(t)
			installPOSIXFakes(t, true)
			session := TaskSession{Agent: "codex", Reference: "wanted"}
			var lookupErr error
			window := test.channel + ":$1:@1:%1"
			if test.channel == "herdr" {
				window = "herdr:w1:t1:w1:p1"
				t.Setenv("KANBAN_HERDR_STALE_PANE", "w1:p1")
				t.Setenv("KANBAN_HERDR_SESSION", "wanted")
				t.Setenv("KANBAN_HERDR_LIST_JSON", test.output)
				_, lookupErr = ReverseLookup(context.Background(), backendFor(t, "herdr"), "herdr", session)
			} else {
				t.Setenv("KANBAN_TMUX_STALE_PANE", "%1")
				t.Setenv("KANBAN_TMUX_LIST_PANES", test.output)
				_, lookupErr = ReverseLookup(context.Background(), backendFor(t, "tmux"), "tmux", session)
			}
			var matchErr *terminal.MatchError
			switch test.matches {
			case 1:
				testassert.NoErr(t, lookupErr)
			case -1:
				testassert.False(t, lookupErr == nil || errors.As(lookupErr, &matchErr), "invalid output is a collection failure: %v", lookupErr)
			default:
				testassert.False(t, !errors.As(lookupErr, &matchErr) || matchErr.Matches != test.matches, "matches=%d error=%v", test.matches, lookupErr)
			}
			report := ClassifyTask(board.Entry{TaskID: "lookup"}, "- SESSION: codex wanted\n- WINDOW: "+window+"\n")
			testassert.False(t, report.Status != test.status || report.NewWindow != test.window, "report=%+v", report)
			testassert.False(t, lookupErr != nil && (!strings.Contains(report.Detail, lookupErr.Error()) || !strings.Contains(report.Detail, "反查:")), "lookup cause or stage lost: %+v", report)
		})
	}
}

func TestReverseLookupTimeoutIsUnknown(t *testing.T) {
	for _, channel := range []string{"herdr", "tmux"} {
		t.Run(channel, func(t *testing.T) {
			resetLang(t)
			installPOSIXFakes(t, true)
			testassert.
				// exec leaves no child holding the output pipe after timeout kills it.
				NoErr(t, os.WriteFile(filepath.Join(os.Getenv("PATH"), channel), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755))
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
			defer cancel()
			report := staleReport(ctx, board.Entry{TaskID: "timeout"}, TaskSession{Agent: "codex", Reference: "wanted"}, channel, "old", "old pane gone", channel, backendFor(t, channel), staleSearch{reverse: true})
			testassert.False(t, report.Status != Unknown || report.NewWindow != "" || !strings.Contains(report.Detail, "context deadline exceeded") || !strings.Contains(report.Detail, "old pane gone") || !strings.Contains(report.Detail, "反查:"), "report=%+v", report)
		})
	}
}

func TestLivenessIdentityAndReadinessSemantics(t *testing.T) {
	for _, test := range []struct {
		name, channel, session, agent, reference, state, status string
		allowLookup                                             bool
	}{
		{"herdr-agent-mismatch", "herdr", "codex wanted", "claude", "wanted", "idle", Stopped, true},
		{"herdr-session-mismatch", "herdr", "codex wanted", "codex", "other", "idle", Stopped, true},
		{"herdr-working", "herdr", "codex wanted", "codex", "wanted", "working", Alive, true},
		{"herdr-blocked", "herdr", "codex wanted", "codex", "wanted", "blocked", Alive, true},
		{"herdr-codex-empty", "herdr", "codex", "claude", "", "idle", Stopped, true},
		{"herdr-no-lookup", "herdr", "codex wanted", "claude", "wanted", "idle", Stopped, false},
		{"tmux-process-mismatch", "tmux", "codex wanted", "claude", "wanted", "0", Stopped, true},
		{"tmux-session-mismatch", "tmux", "codex wanted", "codex", "other", "0", Stopped, true},
		{"tmux-copy-mode", "tmux", "codex wanted", "codex", "wanted", "1", Alive, true},
		{"tmux-codex-empty", "tmux", "codex", "claude", "", "0", Stopped, true},
		{"tmux-no-lookup", "tmux", "codex wanted", "claude", "wanted", "0", Stopped, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			resetLang(t)
			installPOSIXFakes(t, true)
			window := "tmux:$1:@1:%1"
			if test.channel == "herdr" {
				window = "herdr:w1:t1:w1:p1"
				t.Setenv("KANBAN_HERDR_AGENT", test.agent)
				t.Setenv("KANBAN_HERDR_SESSION", test.reference)
				t.Setenv("KANBAN_HERDR_STATUS", test.state)
				t.Setenv("KANBAN_HERDR_LIST_JSON", `{"result":{"panes":[]}}`)
				if !test.allowLookup || test.session == "codex" {
					t.Setenv("KANBAN_HERDR_LIST_JSON", "unexpected lookup")
				}
			} else {
				t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", test.agent)
				t.Setenv("KANBAN_TMUX_PANE_SESSION", test.reference)
				t.Setenv("KANBAN_TMUX_IN_MODE", test.state)
				t.Setenv("KANBAN_TMUX_LIST_PANES", "%9\t$9\tnine\t@9\tcodex\t0\tother")
				if !test.allowLookup || test.session == "codex" {
					t.Setenv("KANBAN_TMUX_LIST_PANES_FAIL", "1")
				}
			}
			report := ClassifyTaskLookup(board.Entry{TaskID: "identity"}, "- SESSION: "+test.session+"\n- WINDOW: "+window+"\n", test.allowLookup)
			testassert.False(t, report.Status != test.status || report.NewWindow != "", "report=%+v", report)
		})
	}
}

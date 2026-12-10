package launch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

// signalBackend is the fake tmux under a name of its own. It records the container calls and
// runs a test function inside WaitReady, RunCommand, and ReadOutput, where a test sends its
// signal. With agent set it is an agent identity terminal that reports the agent working, so a
// session rename never becomes ready.
type signalBackend struct {
	capsBackend
	agent string

	mu                              sync.Mutex
	created                         []terminal.Address
	closed                          []terminal.Address
	commands                        int
	texts                           []string
	onWaitReady, onRun, onReadPanes func()
}

func registerSignalBackend(t *testing.T, caps terminal.Capabilities) *signalBackend {
	t.Helper()
	tmux, ok := terminal.Lookup("tmux")
	if !ok {
		t.Fatal("tmux backend is not registered")
	}
	// The registry keeps the first backend of a name, so every run registers its own.
	b := &signalBackend{capsBackend: capsBackend{Backend: tmux, name: "signal-" + terminal.ProjectKey(t.TempDir()), caps: caps}}
	terminal.Register(b)
	return b
}

func (b *signalBackend) CreateContainer(conn terminal.Conn, target terminal.Target, dir, name string) (terminal.Address, error) {
	address, err := b.capsBackend.CreateContainer(conn, target, dir, name)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err == nil {
		b.created = append(b.created, address)
	}
	return address, err
}

func (b *signalBackend) CloseContainer(ctx context.Context, conn terminal.Conn, address terminal.Address) error {
	b.mu.Lock()
	b.closed = append(b.closed, address)
	b.mu.Unlock()
	return b.capsBackend.CloseContainer(ctx, conn, address)
}

func (b *signalBackend) WaitReady(conn terminal.Conn, pane string, ms int) error {
	if b.onWaitReady != nil {
		b.onWaitReady()
	}
	return b.capsBackend.WaitReady(conn, pane, ms)
}

func (b *signalBackend) RunCommand(conn terminal.Conn, pane, cwd, command string, posix bool) error {
	b.mu.Lock()
	b.commands++
	b.mu.Unlock()
	if b.onRun != nil {
		b.onRun()
	}
	return b.capsBackend.RunCommand(conn, pane, cwd, command, posix)
}

func (b *signalBackend) ReadOutput(ctx context.Context, conn terminal.Conn, pane string) (string, error) {
	if b.onReadPanes != nil {
		b.onReadPanes()
	}
	return b.capsBackend.ReadOutput(ctx, conn, pane)
}

func (b *signalBackend) PaneFacts(ctx context.Context, conn terminal.Conn, pane string) (terminal.PaneFacts, error) {
	facts, err := b.capsBackend.PaneFacts(ctx, conn, pane)
	if err != nil || facts.Gone || b.agent == "" {
		return facts, err
	}
	facts.Agent, facts.AgentStatus = b.agent, "working"
	return facts, nil
}

func (b *signalBackend) DeliverText(ctx context.Context, conn terminal.Conn, pane, text string) error {
	b.mu.Lock()
	b.texts = append(b.texts, text)
	b.mu.Unlock()
	return b.capsBackend.DeliverText(ctx, conn, pane, text)
}

func (b *signalBackend) calls() (created, closed []terminal.Address, commands int, texts []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.created), slices.Clone(b.closed), b.commands, slices.Clone(b.texts)
}

// jsonCommandOutput is the --json output of a command: the error object on stderr, or the
// notices of the result object on stdout.
type jsonCommandOutput struct {
	Error   command.Notice   `json:"error"`
	Notices []command.Notice `json:"notices"`
}

func parseJSONOutput(t *testing.T, stdout, stderr string) jsonCommandOutput {
	t.Helper()
	var out jsonCommandOutput
	text := strings.TrimSpace(stderr)
	if text == "" {
		text = strings.TrimSpace(stdout)
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("output is no JSON object: stdout=%q stderr=%q", stdout, stderr)
	}
	return out
}

// startSignalCommand runs kander start --json for the card with the agent and launcher.
func startSignalCommand(t *testing.T, task, launcher string, extra ...string) (int, jsonCommandOutput, string, string) {
	t.Helper()
	args := append([]string{"--json", "--agent", "claude", "--launcher", launcher}, extra...)
	args = append(args, task)
	code, stdout, stderr := commandtest.Capture(func() int { return RunStartRemote(args) })
	return code, parseJSONOutput(t, stdout, stderr), stdout, stderr
}

func startReceipt(t *testing.T, session *remote.Session, task, launcher string) remote.LocalAction {
	t.Helper()
	receipt, found, err := session.PeekAction("task-launch", launchReceiptInput{task, remoteLaunchInput{Agent: "claude", Launcher: launcher, TaskID: task}})
	if err != nil || !found {
		t.Fatalf("launch receipt: %v %v", found, err)
	}
	return receipt
}

func requireCancelled(t *testing.T, code, want int, out jsonCommandOutput) {
	t.Helper()
	if code != want || out.Error.Code != "cancelled" {
		t.Fatalf("exit %d error %+v, want %d cancelled", code, out.Error, want)
	}
}

func requireCardState(t *testing.T, session *remote.Session, task, state string) api.Task {
	t.Helper()
	card, err := session.Project.Show(t.Context(), task)
	if err != nil || card.State != state {
		t.Fatalf("card: %+v %v, want state %s", card, err, state)
	}
	return card
}

func requireRecordStatus(t *testing.T, session *remote.Session, task, status string) {
	t.Helper()
	record, err := session.Project.ExecutionRecord(t.Context(), task)
	if err != nil || record.Status != status {
		t.Fatalf("execution record: %+v %v, want %s", record, err, status)
	}
}

func signalNotices(notices []command.Notice) (stopping, continuing int) {
	for _, notice := range notices {
		for _, name := range []string{"SIGINT", "SIGTERM", "SIGHUP"} {
			switch notice.Message {
			case config.Text("launchsignal.warning_stopping", name):
				stopping++
			case config.Text("launchsignal.warning_continuing", name):
				continuing++
			}
		}
	}
	return stopping, continuing
}

// A signal before the first checkpoint cancels the start before the claim: the card stays in todo
// with its revision, and the server has no claim. The registered set is the platform's.
func TestStartSignalBeforeTheClaimLeavesTheCardUnclaimed(t *testing.T) {
	skipOnWindows(t)
	_, session, card, _, _ := remoteLifecycleFixture(t, "signal-before-claim")
	b := registerSignalBackend(t, unmarkedCaps)
	r := stubLaunchSignals(t)
	install := installLaunchInterrupt
	installLaunchInterrupt = func() *launchInterrupt {
		li := install()
		li.receive(os.Interrupt)
		return li
	}
	code, out, _, _ := startSignalCommand(t, card.TaskID, b.Name())
	requireCancelled(t, code, 130, out)
	if out.Error.Message != config.Text("launchsignal.cancelled_unclaimed", card.TaskID, "SIGINT") {
		t.Fatalf("message %q", out.Error.Message)
	}
	if stopping, _ := signalNotices(out.Notices); stopping != 1 {
		t.Fatalf("notices %+v", out.Notices)
	}
	current := requireCardState(t, session, card.TaskID, "todo")
	if current.Revision != card.Revision || current.Claim != nil {
		t.Fatalf("card changed: %+v", current)
	}
	if record, err := session.Project.ExecutionRecord(t.Context(), card.TaskID); err != nil || record.ID != "" {
		t.Fatalf("the server has an execution record: %+v %v", record, err)
	}
	if registered, _, _ := r.recorded(); !sameSignals(registered, wantLaunchSignals()) {
		t.Fatalf("registered %v, want %v", registered, wantLaunchSignals())
	}
	if created, _, _, _ := b.calls(); len(created) != 0 {
		t.Fatalf("containers %v", created)
	}
}

func sameSignals(got, want []os.Signal) bool {
	if len(got) != len(want) {
		return false
	}
	for _, sig := range want {
		if !slices.Contains(got, sig) {
			return false
		}
	}
	return true
}

// A signal after the claim and before launchAgent rolls the claim back: the card returns to todo
// and a second start succeeds.
func TestStartSignalAfterTheClaimRollsBackAndAllowsARetry(t *testing.T) {
	skipOnWindows(t)
	_, session, card, _, _ := remoteLifecycleFixture(t, "signal-after-claim")
	b := registerSignalBackend(t, unmarkedCaps)
	r := stubLaunchSignals(t)
	ensureRemoteWorker = func(string) (string, error) { r.send(t, syscall.SIGTERM); return "", nil }
	code, out, _, _ := startSignalCommand(t, card.TaskID, b.Name())
	requireCancelled(t, code, 143, out)
	if out.Error.Message != config.Text("launchsignal.cancelled_rolled_back", card.TaskID, "SIGTERM") {
		t.Fatalf("message %q", out.Error.Message)
	}
	requireCardState(t, session, card.TaskID, "todo")
	requireRecordStatus(t, session, card.TaskID, board.ExecutionRolledBack)
	if _, found, err := session.Credential(card.TaskID); err != nil || found {
		t.Fatalf("credential kept: %v %v", found, err)
	}
	receipt := startReceipt(t, session, card.TaskID, b.Name())
	if receipt.Phase != "failed" || receipt.TaskFile == "" {
		t.Fatalf("receipt %+v", receipt)
	}
	if _, err := os.Stat(receipt.TaskFile); !os.IsNotExist(err) {
		t.Fatalf("task file: %v", err)
	}
	if created, _, _, _ := b.calls(); len(created) != 0 {
		t.Fatalf("containers %v", created)
	}

	ensureRemoteWorker = func(string) (string, error) { return "", nil }
	if code, out, _, _ := startSignalCommand(t, card.TaskID, b.Name()); code != 0 {
		t.Fatalf("retry exit %d: %+v", code, out)
	}
	requireCardState(t, session, card.TaskID, "working")
}

// A refused rollback after the claim keeps the result of that failure path: exit 1, not cancelled.
func TestStartSignalAfterTheClaimWithARefusedRollbackIsNotCancelled(t *testing.T) {
	skipOnWindows(t)
	observeExecutionUpdates(t, func(update api.ExecutionUpdate) bool { return update.Action == api.ExecutionRollback })
	_, _, card, _, _ := remoteLifecycleFixture(t, "signal-rollback-refused")
	b := registerSignalBackend(t, unmarkedCaps)
	r := stubLaunchSignals(t)
	ensureRemoteWorker = func(string) (string, error) { r.send(t, os.Interrupt); return "", nil }
	code, out, _, _ := startSignalCommand(t, card.TaskID, b.Name())
	if code != 1 || out.Error.Code == "cancelled" {
		t.Fatalf("exit %d error %+v", code, out.Error)
	}
}

// A signal while the claim request is in flight, whose answer never succeeds, keeps the existing
// result: the receipt stays claim-pending for the next run to recover.
func TestStartSignalDuringAnUnansweredClaimIsNotCancelled(t *testing.T) {
	skipOnWindows(t)
	for _, failure := range []string{"server-error", "disconnect"} {
		t.Run(failure, func(t *testing.T) {
			var r *launchSignalRecorder
			var once sync.Once
			remoteFixtureMiddleware = func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/claim") || r == nil {
						next.ServeHTTP(w, req)
						return
					}
					once.Do(func() { r.send(t, os.Interrupt) })
					if failure == "disconnect" {
						conn, _, err := w.(http.Hijacker).Hijack()
						if err == nil {
							_ = conn.Close()
						}
						return
					}
					http.Error(w, "unavailable", http.StatusInternalServerError)
				})
			}
			t.Cleanup(func() { remoteFixtureMiddleware = nil })
			_, session, card, _, _ := remoteLifecycleFixture(t, "signal-claim-"+failure)
			b := registerSignalBackend(t, unmarkedCaps)
			r = stubLaunchSignals(t)
			code, out, _, _ := startSignalCommand(t, card.TaskID, b.Name())
			if code == 0 || out.Error.Code == "cancelled" {
				t.Fatalf("exit %d error %+v", code, out.Error)
			}
			if receipt := startReceipt(t, session, card.TaskID, b.Name()); receipt.Phase != "claim-pending" {
				t.Fatalf("receipt phase %q", receipt.Phase)
			}
		})
	}
}

// A signal in the ready wait of an argv delivery closes the container it created, sends no agent
// command, and rolls back.
func TestStartSignalBeforeTheAgentCommandClosesTheContainer(t *testing.T) {
	skipOnWindows(t)
	_, session, card, _, _ := remoteLifecycleFixture(t, "signal-wait-ready")
	b := registerSignalBackend(t, unmarkedCaps)
	r := stubLaunchSignals(t)
	b.onWaitReady = func() { r.send(t, os.Interrupt) }
	code, out, _, _ := startSignalCommand(t, card.TaskID, b.Name())
	requireCancelled(t, code, 130, out)
	created, closed, commands, _ := b.calls()
	if len(created) != 1 || len(closed) != 1 || closed[0] != created[0] || commands != 0 {
		t.Fatalf("created %v closed %v commands %d", created, closed, commands)
	}
	if receipt := startReceipt(t, session, card.TaskID, b.Name()); receipt.AgentCommand != remote.AgentCommandPending {
		t.Fatalf("agent command %q", receipt.AgentCommand)
	}
	requireCardState(t, session, card.TaskID, "todo")
}

// A pane prompt delivery: a signal after the agent command and before the prompt closes the
// container and rolls back; the prompt is never delivered.
func TestStartSignalBeforeThePanePromptClosesTheContainer(t *testing.T) {
	skipOnWindows(t)
	_, session, card, _, _ := remoteLifecycleFixture(t, "signal-pane-prompt")
	def := config.AgentFor("claude")
	def.PromptDelivery = &config.PromptDelivery{Mode: "pane", Ready: &config.PromptReady{Match: "never ready", TimeoutMS: 60000}}
	installGlobalAgentDef(t, "claude", def)
	b := registerSignalBackend(t, unmarkedCaps)
	r := stubLaunchSignals(t)
	b.onRun = func() { r.send(t, os.Interrupt) }
	code, out, _, _ := startSignalCommand(t, card.TaskID, b.Name())
	requireCancelled(t, code, 130, out)
	created, closed, commands, texts := b.calls()
	if len(created) != 1 || len(closed) != 1 || commands != 1 || len(texts) != 0 {
		t.Fatalf("created %v closed %v commands %d texts %q", created, closed, commands, texts)
	}
	requireCardState(t, session, card.TaskID, "todo")
}

// A rename that moves the prompt out of argv: a signal in the rename ready wait stops the wait at
// its next round.
func TestStartSignalInTheRenameWaitStopsWithinOneRound(t *testing.T) {
	skipOnWindows(t)
	_, session, card, _, _ := remoteLifecycleFixture(t, "signal-rename-wait")
	def := config.AgentFor("claude")
	def.RenameCommand = "/rename {name}"
	def.RenameDelivery = &config.RenameDelivery{}
	installGlobalAgentDef(t, "claude", def)
	b := registerSignalBackend(t, herdrCaps)
	b.agent = "claude"
	r := stubLaunchSignals(t)
	origin := time.Now()
	previousNow, previousSleep := nowFn, sleepFn
	t.Cleanup(func() { nowFn, sleepFn = previousNow, previousSleep })
	var mu sync.Mutex
	sleeps, atSignal := 0, -1
	nowFn = func() time.Time { return origin }
	sleepFn = func(time.Duration) { mu.Lock(); sleeps++; mu.Unlock() }
	var once sync.Once
	b.onReadPanes = func() {
		once.Do(func() {
			mu.Lock()
			atSignal = sleeps
			mu.Unlock()
			r.send(t, os.Interrupt)
		})
	}
	code, out, _, _ := startSignalCommand(t, card.TaskID, b.Name())
	requireCancelled(t, code, 130, out)
	mu.Lock()
	defer mu.Unlock()
	if atSignal < 0 || sleeps > atSignal+1 {
		t.Fatalf("sleeps %d after the signal at %d", sleeps, atSignal)
	}
	if _, closed, _, _ := b.calls(); len(closed) != 1 {
		t.Fatalf("closed %v", closed)
	}
	requireCardState(t, session, card.TaskID, "todo")
}

// Executor evidence or a refused rollback after a signal in launchAgent keep the existing late
// failure result: started-unresolved.
func TestStartSignalInLaunchAgentKeepsTheLateFailureResults(t *testing.T) {
	skipOnWindows(t)
	for _, scenario := range []string{"evidence", "rollback-refused"} {
		t.Run(scenario, func(t *testing.T) {
			if scenario == "rollback-refused" {
				observeExecutionUpdates(t, func(update api.ExecutionUpdate) bool { return update.Action == api.ExecutionRollback })
			}
			_, session, card, _, _ := remoteLifecycleFixture(t, "signal-late-"+scenario)
			b := registerSignalBackend(t, unmarkedCaps)
			r := stubLaunchSignals(t)
			b.onWaitReady = func() {
				if scenario == "evidence" {
					credential, found, err := session.Credential(card.TaskID)
					if err != nil || !found {
						t.Errorf("credential: %v %v", found, err)
						return
					}
					current, err := session.Project.Show(context.Background(), card.TaskID)
					if err == nil {
						_, err = session.Project.PutDocument(context.Background(), "signal-progress", card.TaskID, api.Document{Path: "progress.md", Text: "executor progress", ExpectedRevision: current.Revision}, credential.Claim())
					}
					if err != nil {
						t.Errorf("progress: %v", err)
					}
				}
				r.send(t, os.Interrupt)
			}
			code, out, _, _ := startSignalCommand(t, card.TaskID, b.Name())
			if code != exitUnresolved || out.Error.Code != "launch_unresolved" {
				t.Fatalf("exit %d error %+v", code, out.Error)
			}
			if _, closed, _, _ := b.calls(); scenario == "evidence" && len(closed) != 0 {
				t.Fatalf("closed %v", closed)
			}
		})
	}
}

// A signal after the delivery point lets the start finish: the card is in working, the container
// stays, and one warning says the launch continues.
func TestStartSignalAfterTheDeliveryPointFinishesTheStart(t *testing.T) {
	skipOnWindows(t)
	_, session, card, _, _ := remoteLifecycleFixture(t, "signal-after-delivery")
	b := registerSignalBackend(t, unmarkedCaps)
	r := stubLaunchSignals(t)
	b.onRun = func() { r.send(t, os.Interrupt) }
	code, out, stdout, stderr := startSignalCommand(t, card.TaskID, b.Name())
	if code != 0 {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if stopping, continuing := signalNotices(out.Notices); stopping != 0 || continuing != 1 {
		t.Fatalf("notices %+v", out.Notices)
	}
	requireCardState(t, session, card.TaskID, "working")
	requireRecordStatus(t, session, card.TaskID, board.ExecutionRunning)
	if _, closed, _, _ := b.calls(); len(closed) != 0 {
		t.Fatalf("closed %v", closed)
	}
}

// The TUI entry installs no signal handling.
func TestStartRemoteRegistersNoSignal(t *testing.T) {
	skipOnWindows(t)
	_, _, card, _, _ := remoteLifecycleFixture(t, "signal-tui")
	b := registerSignalBackend(t, unmarkedCaps)
	r := stubLaunchSignals(t)
	if _, err := StartRemote("claude", b.Name(), card.TaskID); err != nil {
		t.Fatal(err)
	}
	if registered, _, _ := r.recorded(); len(registered) != 0 || len(r.installed) != 0 {
		t.Fatalf("registered %v installed %d", registered, len(r.installed))
	}
}

// A takeover cancelled after the handoff releases its new generation: the claim is lost, the
// card keeps its column, and the receipt is failed.
func TestTakeoverSignalAfterTheHandoffReleasesTheGeneration(t *testing.T) {
	skipOnWindows(t)
	session, card, _ := remoteGitFixture(t, "signal-takeover")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g1"))
	if _, err := StartRemote("claude", "tmux", card.TaskID); err != nil {
		t.Fatal(err)
	}
	markRemoteExecutorStopped(t, session, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g2"))
	b := registerSignalBackend(t, unmarkedCaps)
	r := stubLaunchSignals(t)
	ensureRemoteWorker = func(string) (string, error) { r.send(t, os.Interrupt); return "", nil }
	const decision, message = "Signal takeover", "Continue"
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{card.TaskID, "--json", "--agent", "claude", "--launcher", b.Name(), "--decision", decision, "--message", message})
	})
	out := parseJSONOutput(t, stdout, stderr)
	requireCancelled(t, code, 130, out)
	if out.Error.Message != config.Text("launchsignal.cancelled_released", card.TaskID, "SIGINT") {
		t.Fatalf("message %q", out.Error.Message)
	}
	current := requireCardState(t, session, card.TaskID, "working")
	if current.Claim == nil || current.Claim.Status != api.ClaimLost || current.Claim.Generation != 2 {
		t.Fatalf("claim %+v", current.Claim)
	}
	agent := "claude"
	input := takeoverInput(card.TaskID, b.Name(), message, &agent, DispatchOptions{Decision: decision}, false)
	receipt, found, err := session.PeekAction("task-launch", launchReceiptInput{card.TaskID, input})
	if err != nil || !found || receipt.Phase != "failed" {
		t.Fatalf("receipt %+v %v %v", receipt, found, err)
	}
	if registered, _, _ := r.recorded(); !sameSignals(registered, wantLaunchSignals()) {
		t.Fatalf("registered %v", registered)
	}
	if created, _, _, _ := b.calls(); len(created) != 0 {
		t.Fatalf("containers %v", created)
	}
}

// A signal while an implicit native resume queues its new round counts as after the delivery
// point: the round is queued and the command receipt completes.
func TestNativeResumeSignalWhileQueueingTheRoundFinishes(t *testing.T) {
	skipOnWindows(t)
	session, card, old, head := stoppedFirstGeneration(t, "signal-native-round")
	r := stubLaunchSignals(t)
	queue := queueResumeRequest
	t.Cleanup(func() { queueResumeRequest = queue })
	queueResumeRequest = func(task, message string, timeout float64, options DispatchOptions, execution string) (api.CollabRequest, uint64, error) {
		r.send(t, os.Interrupt)
		return queue(task, message, timeout, options, execution)
	}
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{card.TaskID, "--json", "--kind", "sync", "--base", head, "--message", "Sync after a signal"})
	})
	if code != 0 {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	out := parseJSONOutput(t, stdout, stderr)
	if stopping, continuing := signalNotices(out.Notices); stopping != 0 || continuing != 1 {
		t.Fatalf("notices %+v", out.Notices)
	}
	requests, err := session.Project.Requests(t.Context(), card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	queued := slices.ContainsFunc(requests, func(request api.CollabRequest) bool {
		return request.Dispatch != nil && request.TargetGeneration == old.Generation+1
	})
	if !queued {
		t.Fatalf("requests %+v", requests)
	}
	root, err := session.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	complete := 0
	for _, data := range receiptFiles(t, root) {
		var receipt remote.LocalAction
		if json.Unmarshal([]byte(data), &receipt) == nil && receipt.Kind == "native-resume-command" && receipt.Phase == "complete" {
			complete++
		}
	}
	if complete != 1 {
		t.Fatalf("complete command receipts: %d", complete)
	}
}

// A foreground agent owns SIGINT: the start neither rolls back nor prints a signal message, and
// it returns only after the agent exits, also when SIGINT comes again during that wait.
func TestForegroundStartLeavesSIGINTToTheAgent(t *testing.T) {
	skipOnWindows(t)
	_, session, card, _, _ := remoteLifecycleFixture(t, "signal-foreground")
	r := stubLaunchSignals(t)
	previousTTY := []func() bool{stdinIsTTY, stdoutIsTTY, stderrIsTTY}
	previousStart := startProcessFn
	t.Cleanup(func() {
		stdinIsTTY, stdoutIsTTY, stderrIsTTY = previousTTY[0], previousTTY[1], previousTTY[2]
		startProcessFn = previousStart
	})
	yes := func() bool { return true }
	stdinIsTTY, stdoutIsTTY, stderrIsTTY = yes, yes, yes
	agent := exec.CommandContext(t.Context(), "sleep", "60")
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.Process.Kill(); _ = agent.Wait() })
	exit := make(chan int, 1)
	started := make(chan struct{})
	startProcessFn = func([]string, map[string]string, string, bool) (*startedProc, error) {
		close(started)
		return &startedProc{proc: agent.Process, wait: exit}, nil
	}
	returned := make(chan struct{})
	go func() {
		<-started
		r.send(t, os.Interrupt)
		li := r.current(t)
		// The second SIGINT comes while the command waits for the agent to exit.
		for {
			li.mu.Lock()
			finished := li.finished
			li.mu.Unlock()
			if finished {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		li.receive(os.Interrupt)
		select {
		case <-returned:
			t.Error("the start returned before the agent exited")
		case <-time.After(100 * time.Millisecond):
		}
		exit <- 0
		close(exit)
	}()
	code, stdout, stderr := commandtest.Capture(func() int {
		defer close(returned)
		return RunStartRemote([]string{"--agent", "claude", "--launcher", "foreground", card.TaskID})
	})
	if code != 0 {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, name := range []string{"SIGINT", "SIGTERM", "SIGHUP"} {
		for _, id := range []string{"launchsignal.warning_stopping", "launchsignal.warning_continuing", "launchsignal.cancelled_rolled_back"} {
			if strings.Contains(stderr, config.Text(id, name)) || strings.Contains(stderr, config.Text(id, card.TaskID, name)) {
				t.Fatalf("stderr has a signal message: %q", stderr)
			}
		}
	}
	requireCardState(t, session, card.TaskID, "working")
	if _, _, exits := r.recorded(); len(exits) != 0 {
		t.Fatalf("exits %v", exits)
	}
}

// A retry whose receipt holds an earlier attempt with a committed claim recovers that attempt
// even when a signal came before the first checkpoint: the recovery keeps its result, and the
// interruption never claims an unclaimed card.
func TestStartSignalBeforeTheFirstCheckpointKeepsTheReceiptRecovery(t *testing.T) {
	skipOnWindows(t)
	var hide atomic.Bool
	hide.Store(true)
	remoteFixtureMiddleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/claim") && hide.Load() {
				next.ServeHTTP(httptest.NewRecorder(), req)
				http.Error(w, "hidden committed response", http.StatusServiceUnavailable)
				return
			}
			next.ServeHTTP(w, req)
		})
	}
	t.Cleanup(func() { remoteFixtureMiddleware = nil })
	_, session, card, _, _ := remoteLifecycleFixture(t, "signal-receipt-recovery")
	b := registerSignalBackend(t, unmarkedCaps)
	if code, out, _, _ := startSignalCommand(t, card.TaskID, b.Name()); code == 0 || out.Error.Code == "cancelled" {
		t.Fatalf("hidden claim: exit %d error %+v", code, out.Error)
	}
	if receipt := startReceipt(t, session, card.TaskID, b.Name()); receipt.Phase != "claim-pending" {
		t.Fatalf("receipt phase %q", receipt.Phase)
	}
	hide.Store(false)
	stubLaunchSignals(t)
	install := installLaunchInterrupt
	installLaunchInterrupt = func() *launchInterrupt {
		li := install()
		li.receive(os.Interrupt)
		return li
	}
	code, out, _, _ := startSignalCommand(t, card.TaskID, b.Name())
	if code == 0 || code == 130 || out.Error.Code == "cancelled" {
		t.Fatalf("retry: exit %d error %+v", code, out.Error)
	}
	if !strings.HasPrefix(out.Error.Message, config.Text("remote.launch_no_executor_reconciled", "")) {
		t.Fatalf("retry message %q", out.Error.Message)
	}
	recovered := requireCardState(t, session, card.TaskID, "todo")
	if recovered.Claim == nil || recovered.Claim.Status != "released" {
		t.Fatalf("claim %+v", recovered.Claim)
	}
	if created, _, _, _ := b.calls(); len(created) != 0 {
		t.Fatalf("containers %v", created)
	}
}

package launch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

// A pane-delivery executor runs before WINDOW is registered with the service.
// Its claimed card write must not fail the remote start (DE-16). The agents
// come from their definitions so every pane-delivery agent runs this case.
func TestPaneDeliveryExecutorWriteKeepsTheStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tmux fakes are POSIX")
	}
	covered := map[string]bool{}
	setupBoard(t)
	if _, err := loadEffective(); err != nil {
		t.Fatal(err)
	}
	for _, name := range config.AgentNames() {
		definition := config.AgentFor(name)
		if definition.PromptDelivery == nil || definition.PromptDelivery.Mode != "pane" {
			continue
		}
		covered[name] = true
		t.Run(name, func(t *testing.T) {
			stub, ok := paneDiscoveryStubs[name]
			if !ok {
				t.Fatalf("%s delivers through a pane and has no discovery stub", name)
			}
			var (
				session       *remote.Session
				taskID        string
				sessionAppear func() error
				wrote         atomic.Bool
				wroteRev      atomic.Uint64
				writeErrMu    sync.Mutex
				writeErr      error
			)
			inject := sync.OnceFunc(func() {
				err := sessionAppear()
				if err == nil {
					var rev uint64
					rev, err = remoteExecutorWrite(t.Context(), session, taskID)
					wroteRev.Store(rev)
				}
				writeErrMu.Lock()
				writeErr = err
				writeErrMu.Unlock()
				wrote.Store(true)
			})
			observed := observeExecutionUpdates(t, func(update api.ExecutionUpdate) bool {
				if update.Action == api.ExecutionWindow {
					inject()
				}
				return false
			})
			_, sessionValue, card, _, fakeRoot := remoteLifecycleFixture(t, "pane-"+name)
			session, taskID = sessionValue, card.TaskID
			t.Setenv("KANBAN_TMUX_PANE_OUTPUT", definition.PromptDelivery.Ready.Match)
			launchDir, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			sessionAppear = stub(t, launchDir)
			result, err := StartRemote(name, "tmux", taskID)
			if err != nil || result.Superseded {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			writeErrMu.Lock()
			injectedErr := writeErr
			writeErrMu.Unlock()
			if injectedErr != nil {
				t.Fatalf("executor write before window update: %v", injectedErr)
			}
			if !wrote.Load() {
				t.Fatal("window update hook did not run")
			}
			if len(observed.confirms()) == 0 {
				t.Fatal("session confirmation did not run")
			}
			if containerClosed(fakeRoot) {
				t.Fatal("the confirmed launch closed its container")
			}
			after, err := session.Project.Show(t.Context(), taskID)
			if err != nil {
				t.Fatal(err)
			}
			if after.State != "working" || !strings.Contains(after.Text, "executor progress") || board.MetadataFrom(after.Text, board.FieldWindow) == "" {
				t.Fatalf("state=%s window=%q text=%q", after.State, board.MetadataFrom(after.Text, board.FieldWindow), after.Text)
			}
			if after.Revision <= wroteRev.Load() {
				t.Fatalf("revision did not advance after executor write: wrote=%d after=%d", wroteRev.Load(), after.Revision)
			}
			credential, found, err := session.Credential(taskID)
			if err != nil || !found {
				t.Fatalf("missing launch credential: found=%v err=%v", found, err)
			}
			state, err := session.Project.ExecutionState(t.Context(), taskID, *credential.Claim())
			if err != nil || state.Record.Status != board.ExecutionRunning || !strings.Contains(state.Record.Session, name+"-race") {
				t.Fatalf("state=%+v err=%v", state, err)
			}
		})
	}
	for _, name := range []string{"kimi", "droid"} {
		if !covered[name] {
			t.Errorf("%s no longer delivers through a pane: review DE-16 for it", name)
		}
	}
}

// DE-02: a fast executor's write no longer fails the session confirmation.
func TestStartConfirmsSessionOverExecutorWrite(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tmux fakes are POSIX")
	}
	root, _, _ := setupBoard(t)
	taskID, _ := makeTodo(t, root, "confirm-race")
	stubDiscovery(t, func(call int) []string {
		if call == 1 {
			return []string{"existing"}
		}
		if call == 2 {
			executorWrite(t, root, taskID)
		}
		return []string{"existing", "devin-new-session"}
	})
	if _, _, err := capture(t, func() error { return commandStart(root, "devin", "tmux", taskID) }); err != nil {
		t.Fatal(err)
	}
	record, _, err := board.CurrentExecution(root, taskID)
	if err != nil || record.Status != board.ExecutionRunning || !strings.Contains(record.Session, "devin-new-session") {
		t.Fatalf("record=%+v err=%v", record, err)
	}
	if _, err := os.Stat(filepath.Join(root, "tmux.log.kill")); err == nil {
		t.Fatal("the confirmed launch closed its container")
	}
}

// DE-02 reaches every agent whose session a launcher writes back after start. The
// list comes from the definitions, so a new agent cannot miss the fix.
func TestSessionConfirmationAppliesBySessionDefinition(t *testing.T) {
	setupBoard(t)
	if _, err := loadEffective(); err != nil {
		t.Fatal(err)
	}
	applies := map[string]bool{}
	for _, name := range config.AgentNames() {
		session := config.AgentFor(name).Session
		if config.SessionPersistsAfterStart(&session) {
			applies[name] = true
		}
	}
	for _, name := range []string{"agy", "devin", "droid", "kimi", "opencode"} {
		if !applies[name] {
			t.Errorf("%s no longer writes its session back after start: review DE-02 for it", name)
		}
	}
}

// executorWrite stands in for the executor publishing progress on the card.
func executorWrite(t *testing.T, root, taskID string) {
	t.Helper()
	s, err := board.ReadSnapshot(root, taskID)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimRight(s.Text, "\n") + "\n\n- executor progress\n"
	if err := board.UpdateDocument(root, taskID, board.UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}); err != nil {
		t.Fatalf("executor write: %v", err)
	}
}

// stubDiscovery lets poll run on each session enumeration of a launch.
func stubDiscovery(t *testing.T, poll func(call int) []string) {
	t.Helper()
	calls := 0
	previous := enumerateSessionsFn
	enumerateSessionsFn = func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error) {
		calls++
		return poll(calls), nil
	}
	t.Cleanup(func() { enumerateSessionsFn = previous })
}

// remoteExecutorWrite stands in for a claimed executor publishing progress
// through the service before WINDOW is recorded.
func remoteExecutorWrite(ctx context.Context, session *remote.Session, taskID string) (uint64, error) {
	credential, found, err := session.Credential(taskID)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, fmt.Errorf("missing launch credential for %s", taskID)
	}
	current, err := session.Project.Show(ctx, taskID)
	if err != nil {
		return 0, err
	}
	text := strings.TrimRight(current.Text, "\n") + "\n\n- executor progress\n"
	updated, err := session.Project.PutDocument(ctx, "pane-executor-progress", taskID, api.Document{
		Path:             "spec.md",
		Text:             text,
		ExpectedRevision: current.Revision,
	}, credential.Claim())
	if err != nil {
		return 0, err
	}
	if updated.Revision <= current.Revision {
		return 0, fmt.Errorf("executor write did not advance revision: before=%d after=%d", current.Revision, updated.Revision)
	}
	return updated.Revision, nil
}

// paneDiscoveryStubs prepares the session discovery of each pane agent. The
// function it returns runs after prompt delivery and before WINDOW is recorded.
var paneDiscoveryStubs = map[string]func(t *testing.T, launchDir string) func() error{
	"kimi": func(t *testing.T, _ string) func() error {
		stubKimiDiscovery(t, "kimi-race")
		return func() error { return nil }
	},
	"droid": func(t *testing.T, launchDir string) func() error {
		sessions := droidHome(t)
		return func() error {
			path := filepath.Join(sessions, "race", "droid-race.jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			return os.WriteFile(path, []byte(droidHeader("droid-race", launchDir)), 0o600)
		}
	},
}

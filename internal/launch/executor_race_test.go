package launch

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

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

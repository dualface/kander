package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

func runMaintainCLI(args ...string) (int, string, string) {
	root := command.NewRoot()
	serverCmd := &cobra.Command{Use: "server"}
	serverCmd.AddCommand(NewMaintainCommand())
	root.AddCommand(serverCmd)
	return commandtest.Capture(func() int {
		return command.Execute(root, append([]string{"server", "maintain"}, args...))
	})
}

func TestMaintainResetEventsCLIValidation(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"neither project nor reset-events", []string{"--data", t.TempDir()}},
		{"both project and reset-events", []string{"--data", t.TempDir(), "--project", "demo", "--reset-events", "--maintenance"}},
		{"reset-events without maintenance", []string{"--data", t.TempDir(), "--reset-events"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := runMaintainCLI(tc.args...)
			if code != 2 {
				t.Fatalf("args %v: exit = %d, want 2 (stderr: %s)", tc.args, code, stderr)
			}
		})
	}
}

func TestCorruptEventsDBFailFastAndOfflineResetDrainsOutbox(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Options{
		DataDir: dir,
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	c, err := client.New(h.URL, "maint-host")
	if err != nil {
		t.Fatal(err)
	}
	infoA, err := c.Register(t.Context(), "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Register(t.Context(), "beta", "")
	if err != nil {
		t.Fatal(err)
	}
	// Inject an outbox-before-drain fault so creating taskA commits to the board
	// and leaves an authentic committed outbox file on disk for offline replay.
	s.publicationFault = func(stage string) error {
		if stage == "outbox-before-drain" {
			return errors.New("simulated crash before outbox drain")
		}
		return nil
	}
	taskA, err := c.Project(infoA.ID).NewTask(t.Context(), "create-a", api.NewTask{Type: "feature", Slug: "alpha-1", Title: "Alpha 1"})
	if err != nil {
		t.Fatal(err)
	}
	s.publicationFault = nil
	oldEpoch := s.events.epoch()

	outboxDir := filepath.Join(projectRoot(dir, "alpha"), servicePath("outbox"))
	outboxEntries, err := os.ReadDir(outboxDir)
	if err != nil {
		t.Fatal(err)
	}
	var committedPath string
	for _, e := range outboxEntries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			committedPath = filepath.Join(outboxDir, e.Name())
			break
		}
	}
	if committedPath == "" {
		t.Fatalf("expected staged committed outbox file in %s", outboxDir)
	}

	// While server holds server.lock, ResetEvents must refuse with ErrDataDirInUse.
	if _, err := ResetEvents(Options{DataDir: dir}); !errors.Is(err, ErrDataDirInUse) {
		t.Fatalf("ResetEvents while server running = %v, want ErrDataDirInUse", err)
	}

	h.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Also place an uncommitted (prepared) board transaction + outbox batch
	// that RequirePublishedOperation rejects with board.transaction_pending.
	pendingOpDir := filepath.Join(projectBoardPath(dir, "alpha"), ".kander", "operations", "pending")
	if err := os.MkdirAll(pendingOpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pendingOpPath := filepath.Join(pendingOpDir, "op-never-committed.json")
	if err := os.WriteFile(pendingOpPath, []byte(`{"id":"op-never-committed","phase":"prepared"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	uncommittedBatch := stagedOutboxBatch{
		OpID: "op-never-committed",
		Events: []api.Event{{
			Kind:        "task_created",
			Type:        api.EventTypeTaskCreated,
			ProjectID:   infoA.ID,
			ProjectName: "alpha",
			TaskID:      "20261201-ghost-task",
			At:          time.Now().UTC(),
			Source:      "api",
		}},
	}
	rawUncommitted, err := json.Marshal(uncommittedBatch)
	if err != nil {
		t.Fatal(err)
	}
	uncommittedPath := filepath.Join(outboxDir, "op-never-committed.json")
	if err := os.WriteFile(uncommittedPath, rawUncommitted, 0o600); err != nil {
		t.Fatal(err)
	}

	// Corrupt events.sqlite with garbage bytes.
	corruptPayload := []byte("this is definitely not a valid sqlite database file")
	dbPath := filepath.Join(dir, "events.sqlite")
	if err := os.WriteFile(dbPath, corruptPayload, 0o600); err != nil {
		t.Fatal(err)
	}

	// Server.Open must fail fast on corrupt events.sqlite without silently recreating it.
	if reopened, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}); err == nil {
		_ = reopened.Close()
		t.Fatal("Server.Open succeeded on corrupt events.sqlite, want fail-fast error")
	}

	// Run offline CLI: kander server maintain --data DIR --reset-events --maintenance --json.
	code, stdout, stderr := runMaintainCLI("--data", dir, "--reset-events", "--maintenance", "--json")
	if code != 0 {
		t.Fatalf("maintain --reset-events exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	var res ResetEventsResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("decode maintain JSON %q: %v", stdout, err)
	}
	if res.BackupPath == "" || !strings.Contains(filepath.Base(res.BackupPath), "events.sqlite.corrupt-") {
		t.Fatalf("unexpected backup_path: %q", res.BackupPath)
	}
	backupBytes, err := os.ReadFile(res.BackupPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(backupBytes) != string(corruptPayload) {
		t.Fatalf("backup content mismatch: got %q", string(backupBytes))
	}
	if res.Epoch == "" || res.Epoch == oldEpoch {
		t.Fatalf("fresh epoch = %q, old = %q", res.Epoch, oldEpoch)
	}
	if res.DrainedProjects != 1 || res.DrainedEvents != 1 {
		t.Fatalf("drained = (%d projects, %d events), want (1, 1)", res.DrainedProjects, res.DrainedEvents)
	}
	if _, err := os.Stat(committedPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("committed outbox file was not removed: err=%v", err)
	}
	if _, err := os.Stat(uncommittedPath); err != nil {
		t.Fatalf("uncommitted outbox file should be preserved/skipped: err=%v", err)
	}
	// Remove synthetic prepared transaction & uncommitted outbox before verifying clean Server.Open.
	if err := os.Remove(pendingOpPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(uncommittedPath); err != nil {
		t.Fatal(err)
	}

	// Subsequent Server.Open succeeds and history returns the drained event (and NOT the uncommitted ghost).
	s2, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("Server.Open after --reset-events failed: %v", err)
	}
	defer func() { _ = s2.Close() }()
	if s2.events.epoch() != res.Epoch {
		t.Fatalf("reopened epoch = %q, want %q", s2.events.epoch(), res.Epoch)
	}
	hist, err := s2.events.queryHistory(t.Context(), eventstore.HistoryRequest{Order: "asc", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist.Events) != 1 || hist.Events[0].TaskID != taskA.TaskID {
		t.Fatalf("history after reset = %+v, want only %s", hist.Events, taskA.TaskID)
	}
}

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
	if err := os.WriteFile(pendingOpPath, []byte(`{"schema":1,"operation_id":"op-never-committed","phase":"prepared"}`), 0o600); err != nil {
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

func TestResetEventsResumesSameEpochAfterMidDrainFailure(t *testing.T) {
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
	c, err := client.New(h.URL, "maint-resume-host")
	if err != nil {
		t.Fatal(err)
	}
	infoA, err := c.Register(t.Context(), "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	s.publicationFault = func(stage string) error {
		if stage == "outbox-before-drain" {
			return errors.New("simulated crash before drain")
		}
		return nil
	}
	task1, err := c.Project(infoA.ID).NewTask(t.Context(), "k1", api.NewTask{Type: "feature", Slug: "batch-one", Title: "Batch One"})
	if err != nil {
		t.Fatal(err)
	}
	task2, err := c.Project(infoA.ID).NewTask(t.Context(), "k2", api.NewTask{Type: "feature", Slug: "batch-two", Title: "Batch Two"})
	if err != nil {
		t.Fatal(err)
	}
	s.publicationFault = nil
	h.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Corrupt events.sqlite so the first ResetEvents archives it and initializes a new epoch.
	if err := os.WriteFile(filepath.Join(dir, "events.sqlite"), []byte("corrupt-mid-drain"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Fail immediately after batch #1 is appended and unlinked.
	failedOnce := false
	firstRes, err := ResetEvents(Options{
		DataDir: dir,
		resetEventsFault: func(stage, _ string) error {
			if stage == "after-unlink" && !failedOnce {
				failedOnce = true
				return errors.New("simulated crash after first batch unlink")
			}
			return nil
		},
	})
	if err == nil {
		t.Fatal("expected first ResetEvents to fail mid-drain")
	}
	if firstRes.Epoch == "" || firstRes.BackupPath == "" {
		t.Fatalf("expected backup and epoch recorded before mid-drain failure: %+v", firstRes)
	}

	// Server.Open must refuse while events-reset-in-progress.json exists.
	if reopened, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}); err == nil {
		_ = reopened.Close()
		t.Fatal("Server.Open succeeded while event reset was still in progress")
	}

	// Retry ResetEvents: must resume the SAME epoch and backup without re-archiving the active DB.
	retryRes, err := ResetEvents(Options{DataDir: dir})
	if err != nil {
		t.Fatalf("retry ResetEvents failed: %v", err)
	}
	if retryRes.Epoch != firstRes.Epoch || retryRes.BackupPath != firstRes.BackupPath {
		t.Fatalf("retry rotated epoch/backup: got (%q, %q), want (%q, %q)", retryRes.Epoch, retryRes.BackupPath, firstRes.Epoch, firstRes.BackupPath)
	}
	if _, err := os.Stat(filepath.Join(dir, eventResetStateFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s to be removed on completion, err=%v", eventResetStateFile, err)
	}

	// Only one corrupt backup file should exist.
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	corruptCount := 0
	for _, e := range dirEntries {
		if strings.HasPrefix(e.Name(), "events.sqlite.corrupt-") {
			corruptCount++
		}
	}
	if corruptCount != 1 {
		t.Fatalf("corrupt backup count = %d, want 1", corruptCount)
	}

	// Both batch #1 and batch #2 must be present in the active store under the same epoch.
	s2, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("Server.Open after resumed reset failed: %v", err)
	}
	defer func() { _ = s2.Close() }()
	if s2.events.epoch() != firstRes.Epoch {
		t.Fatalf("reopened epoch = %q, want %q", s2.events.epoch(), firstRes.Epoch)
	}
	hist, err := s2.events.queryHistory(t.Context(), eventstore.HistoryRequest{Order: "asc", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist.Events) != 2 {
		t.Fatalf("active history count = %d, want 2: %+v", len(hist.Events), hist.Events)
	}
	gotTasks := map[string]bool{hist.Events[0].TaskID: true, hist.Events[1].TaskID: true}
	if !gotTasks[task1.TaskID] || !gotTasks[task2.TaskID] {
		t.Fatalf("missing drained tasks after resume: got %v, want %s and %s", gotTasks, task1.TaskID, task2.TaskID)
	}
}

func TestResetEventsReturnsErrorOnCorruptJournal(t *testing.T) {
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
	c, err := client.New(h.URL, "maint-corrupt-journal")
	if err != nil {
		t.Fatal(err)
	}
	infoA, err := c.Register(t.Context(), "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Stage an outbox batch paired with a corrupt (invalid JSON) pending journal file.
	outboxDir := filepath.Join(projectRoot(dir, "alpha"), servicePath("outbox"))
	if err := os.MkdirAll(outboxDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rawBatch, err := json.Marshal(stagedOutboxBatch{
		OpID: "op-corrupt-journal",
		Events: []api.Event{{
			Kind:        "task_created",
			Type:        api.EventTypeTaskCreated,
			ProjectID:   infoA.ID,
			ProjectName: "alpha",
			TaskID:      "20261201-corrupt-task",
			At:          time.Now().UTC(),
			Source:      "api",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outboxDir, "op-corrupt-journal.json"), rawBatch, 0o600); err != nil {
		t.Fatal(err)
	}
	pendingOpDir := filepath.Join(projectBoardPath(dir, "alpha"), ".kander", "operations", "pending")
	if err := os.MkdirAll(pendingOpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pendingOpDir, "op-corrupt-journal.json"), []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = ResetEvents(Options{DataDir: dir})
	if err == nil {
		t.Fatal("expected ResetEvents to fail on corrupt journal instead of silently skipping")
	}
	if !strings.Contains(err.Error(), "op-corrupt-journal.json") {
		t.Fatalf("error should include outbox file context, got: %v", err)
	}
}

func TestResetEventsResumeErrorsPreserveActiveStoreAndProgress(t *testing.T) {
	countCorruptBackups := func(t *testing.T, dir string) int {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "events.sqlite.corrupt-") {
				n++
			}
		}
		return n
	}

	setupInProgress := func(t *testing.T) (dir, epoch, backupPath string) {
		t.Helper()
		dir = t.TempDir()
		s, err := Open(Options{
			DataDir: dir,
			Version: "test",
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
		if err != nil {
			t.Fatal(err)
		}
		h := httptest.NewServer(s.Handler())
		c, err := client.New(h.URL, "resume-err-host")
		if err != nil {
			t.Fatal(err)
		}
		info, err := c.Register(t.Context(), "alpha", "")
		if err != nil {
			t.Fatal(err)
		}
		s.publicationFault = func(stage string) error {
			if stage == "outbox-before-drain" {
				return errors.New("pause before drain")
			}
			return nil
		}
		if _, err := c.Project(info.ID).NewTask(t.Context(), "k1", api.NewTask{Type: "feature", Slug: "first-batch", Title: "First"}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Project(info.ID).NewTask(t.Context(), "k2", api.NewTask{Type: "feature", Slug: "second-batch", Title: "Second"}); err != nil {
			t.Fatal(err)
		}
		s.publicationFault = nil
		h.Close()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "events.sqlite"), []byte("corrupt-initial"), 0o600); err != nil {
			t.Fatal(err)
		}
		failedOnce := false
		res, err := ResetEvents(Options{
			DataDir: dir,
			resetEventsFault: func(stage, _ string) error {
				if stage == "after-unlink" && !failedOnce {
					failedOnce = true
					return errors.New("interrupt after first batch")
				}
				return nil
			},
		})
		if err == nil || res.Epoch == "" || res.BackupPath == "" {
			t.Fatalf("expected mid-drain failure with recorded progress, got (%+v, %v)", res, err)
		}
		return dir, res.Epoch, res.BackupPath
	}

	t.Run("invalid progress file fails closed without re-archiving active store", func(t *testing.T) {
		dir, epoch, backupPath := setupInProgress(t)
		progPath := filepath.Join(dir, eventResetStateFile)
		origProgress, err := os.ReadFile(progPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(progPath, []byte("{corrupt progress"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ResetEvents(Options{DataDir: dir}); err == nil {
			t.Fatal("expected error on unreadable progress file")
		}
		if got := countCorruptBackups(t, dir); got != 1 {
			t.Fatalf("corrupt backups = %d, want 1 (active DB must not be re-archived)", got)
		}
		// Restore valid progress and verify full recovery succeeds on the original epoch.
		if err := os.WriteFile(progPath, origProgress, 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := ResetEvents(Options{DataDir: dir})
		if err != nil || res.Epoch != epoch || res.BackupPath != backupPath {
			t.Fatalf("resume after progress repair = (%+v, %v), want epoch=%q backup=%q", res, err, epoch, backupPath)
		}
	})

	t.Run("epoch mismatch fails closed and preserves active store and progress", func(t *testing.T) {
		dir, epoch, _ := setupInProgress(t)
		progPath := filepath.Join(dir, eventResetStateFile)
		if err := writeEventResetProgress(dir, eventResetProgress{
			Schema:     1,
			BackupPath: filepath.Join(dir, "events.sqlite.corrupt-orig"),
			Epoch:      "wrong-epoch",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := ResetEvents(Options{DataDir: dir}); err == nil || !strings.Contains(err.Error(), "does not match") {
			t.Fatalf("expected epoch mismatch error, got %v", err)
		}
		if got := countCorruptBackups(t, dir); got != 1 {
			t.Fatalf("corrupt backups = %d, want 1", got)
		}
		if _, err := os.Stat(progPath); err != nil {
			t.Fatalf("progress file must be preserved on resume error: %v", err)
		}
		// Active store still holds the original epoch and batch #1.
		st, err := eventstore.Open(dir, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		if st.Epoch() != epoch {
			t.Fatalf("active epoch = %q, want %q", st.Epoch(), epoch)
		}
	})

	t.Run("open failure while resuming fails closed without re-archiving active store", func(t *testing.T) {
		dir, _, _ := setupInProgress(t)
		dbPath := filepath.Join(dir, "events.sqlite")
		origDB, err := os.ReadFile(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		// Simulate unreadable/damaged active DB during resume probe.
		if err := os.WriteFile(dbPath, []byte("transient-corrupt-read"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ResetEvents(Options{DataDir: dir}); err == nil {
			t.Fatal("expected resume failure when active store fails to open")
		}
		if got := countCorruptBackups(t, dir); got != 1 {
			t.Fatalf("corrupt backups = %d, want 1 (must not re-archive on resume open error)", got)
		}
		if _, err := os.Stat(filepath.Join(dir, eventResetStateFile)); err != nil {
			t.Fatalf("progress file must remain on resume open failure: %v", err)
		}
		// Restore original DB bytes and verify resume still completes cleanly.
		if err := os.WriteFile(dbPath, origDB, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ResetEvents(Options{DataDir: dir}); err != nil {
			t.Fatalf("resume after restoring active DB failed: %v", err)
		}
	})
}

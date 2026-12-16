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
	"github.com/dualface/kander/v2/internal/testassert"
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
	t.Parallel()
	cases := []struct {
		name string
		args []string
	}{
		{"neither project nor reset-events", []string{"--data", FastTempDir(t)}},
		{"both project and reset-events", []string{"--data", FastTempDir(t), "--project", "demo", "--reset-events", "--maintenance"}},
		{"reset-events without maintenance", []string{"--data", FastTempDir(t), "--reset-events"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := runMaintainCLI(tc.args...)
			testassert.Eq(t, code, 2, "args %v: exit = %d, want 2 (stderr: %s)", tc.args, code, stderr)
		})
	}
}

func TestCorruptEventsDBFailFastAndOfflineResetDrainsOutbox(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)

	h := httptest.NewServer(s.Handler())
	c, err := client.New(h.URL, "maint-host")
	testassert.NoErr(t, err)

	infoA, err := c.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)

	_, err = c.Register(t.Context(), "beta", "")
	testassert.NoErr(t, err)

	s.publicationFault = func(stage string) error {
		if stage == "outbox-before-drain" {
			return errors.New("simulated crash before outbox drain")
		}
		return nil
	}
	taskA, err := c.Project(infoA.ID).NewTask(t.Context(), "create-a", api.NewTask{Type: "feature", Slug: "alpha-1", Title: "Alpha 1"})
	testassert.NoErr(t, err)

	s.publicationFault = nil
	oldEpoch := s.events.epoch()

	projA, err := s.project(infoA.ID)
	testassert.NoErr(t, err)

	if left := outboxFiles(t, projA); len(left) == 0 {
		t.Fatalf("expected staged committed outbox row in SQLite")
	}

	if _, err := ResetEvents(Options{DataDir: dir}); !errors.Is(err, ErrDataDirInUse) {
		t.Fatalf("ResetEvents while server running = %v, want ErrDataDirInUse", err)
	}

	h.Close()
	testassert.NoErr(t, s.Close())

	corruptPayload := []byte("this is definitely not a valid sqlite database file")
	dbPath := filepath.Join(dir, "events.sqlite")
	testassert.NoErr(t, os.WriteFile(dbPath, corruptPayload, 0o600))

	if reopened, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}); err == nil {
		_ = reopened.Close()
		t.Fatal("Server.Open succeeded on corrupt events.sqlite, want fail-fast error")
	}

	code, stdout, stderr := runMaintainCLI("--data", dir, "--reset-events", "--maintenance", "--json")
	testassert.Eq(t, code, 0, "maintain --reset-events exit = %d, stdout=%s stderr=%s", code, stdout, stderr)

	var res ResetEventsResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("decode maintain JSON %q: %v", stdout, err)
	}
	testassert.False(t, res.BackupPath == "" || !strings.Contains(filepath.Base(res.BackupPath), "events.sqlite.corrupt-"), "unexpected backup_path: %q", res.BackupPath)

	backupBytes, err := os.ReadFile(res.BackupPath)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(backupBytes), string(corruptPayload), "backup content mismatch: got %q", string(backupBytes))
	testassert.False(t, res.Epoch == "" || res.Epoch == oldEpoch, "fresh epoch = %q, old = %q", res.Epoch, oldEpoch)
	testassert.False(t, res.DrainedProjects != 1 || res.DrainedEvents != 1, "drained = (%d projects, %d events), want (1, 1)", res.DrainedProjects, res.DrainedEvents)

	s2, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err, "Server.Open after --reset-events failed")

	defer func() { _ = s2.Close() }()
	testassert.Eq(t, s2.events.epoch(), res.Epoch, "reopened epoch = %q, want %q", s2.events.epoch(), res.Epoch)

	hist, err := s2.events.queryHistory(t.Context(), eventstore.HistoryRequest{Order: "asc", Limit: 20})
	testassert.NoErr(t, err)
	testassert.False(t, len(hist.Events) != 1 || hist.Events[0].TaskID != taskA.TaskID, "history after reset = %+v, want only %s", hist.Events, taskA.TaskID)
}

func TestResetEventsResumesSameEpochAfterMidDrainFailure(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)

	h := httptest.NewServer(s.Handler())
	c, err := client.New(h.URL, "maint-resume-host")
	testassert.NoErr(t, err)

	infoA, err := c.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)

	s.publicationFault = func(stage string) error {
		if stage == "outbox-before-drain" {
			return errors.New("simulated crash before drain")
		}
		return nil
	}
	task1, err := c.Project(infoA.ID).NewTask(t.Context(), "k1", api.NewTask{Type: "feature", Slug: "batch-one", Title: "Batch One"})
	testassert.NoErr(t, err)

	task2, err := c.Project(infoA.ID).NewTask(t.Context(), "k2", api.NewTask{Type: "feature", Slug: "batch-two", Title: "Batch Two"})
	testassert.NoErr(t, err)

	s.publicationFault = nil
	h.Close()
	testassert.NoErr(t, s.Close())
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "events.sqlite"), []byte("corrupt-mid-drain"), 0o600))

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
	testassert.Err(t, err, "expected first ResetEvents to fail mid-drain")
	testassert.False(t, firstRes.Epoch == "" || firstRes.BackupPath == "", "expected backup and epoch recorded before mid-drain failure: %+v", firstRes)

	if reopened, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}); err == nil {
		_ = reopened.Close()
		t.Fatal("Server.Open succeeded while event reset was still in progress")
	}

	retryRes, err := ResetEvents(Options{DataDir: dir})
	testassert.NoErr(t, err, "retry ResetEvents failed")
	testassert.False(t, retryRes.Epoch != firstRes.Epoch || retryRes.BackupPath != firstRes.BackupPath, "retry rotated epoch/backup: got (%q, %q), want (%q, %q)", retryRes.Epoch, retryRes.BackupPath, firstRes.Epoch, firstRes.BackupPath)

	if _, err := os.Stat(filepath.Join(dir, eventResetStateFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s to be removed on completion, err=%v", eventResetStateFile, err)
	}

	dirEntries, err := os.ReadDir(dir)
	testassert.NoErr(t, err)

	corruptCount := 0
	for _, e := range dirEntries {
		if strings.HasPrefix(e.Name(), "events.sqlite.corrupt-") {
			corruptCount++
		}
	}
	testassert.Eq(t, corruptCount, 1, "corrupt backup count = %d, want 1", corruptCount)

	s2, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err, "Server.Open after resumed reset failed")

	defer func() { _ = s2.Close() }()
	testassert.Eq(t, s2.events.epoch(), firstRes.Epoch, "reopened epoch = %q, want %q", s2.events.epoch(), firstRes.Epoch)

	hist, err := s2.events.queryHistory(t.Context(), eventstore.HistoryRequest{Order: "asc", Limit: 20})
	testassert.NoErr(t, err)
	testassert.Eq(t, len(hist.Events), 2, "active history count = %d, want 2: %+v", len(hist.Events), hist.Events)

	gotTasks := map[string]bool{hist.Events[0].TaskID: true, hist.Events[1].TaskID: true}
	testassert.False(t, !gotTasks[task1.TaskID] || !gotTasks[task2.TaskID], "missing drained tasks after resume: got %v, want %s and %s", gotTasks, task1.TaskID, task2.TaskID)
}

func TestResetEventsReturnsErrorOnCorruptJournal(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)

	h := httptest.NewServer(s.Handler())
	c, err := client.New(h.URL, "maint-corrupt-journal")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(c.Register(t.Context(), "alpha", "")))

	h.Close()
	testassert.NoErr(t, s.Close())
	testassert.NoErr(t, os.WriteFile(projectBoardPath(dir, "alpha"), []byte("not-a-sqlite-db"), 0o600))

	_, err = ResetEvents(Options{DataDir: dir})
	testassert.Err(t, err, "expected ResetEvents to fail on corrupt project.sqlite instead of silently skipping")
}

func TestResetEventsResumeErrorsPreserveActiveStoreAndProgress(t *testing.T) {
	t.Parallel()
	countCorruptBackups := func(t *testing.T, dir string) int {
		t.Helper()
		entries, err := os.ReadDir(dir)
		testassert.NoErr(t, err)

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
		dir = FastTempDir(t)
		s, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		testassert.NoErr(t, err)

		h := httptest.NewServer(s.Handler())
		c, err := client.New(h.URL, "resume-err-host")
		testassert.NoErr(t, err)

		info, err := c.Register(t.Context(), "alpha", "")
		testassert.NoErr(t, err)

		s.publicationFault = func(stage string) error {
			if stage == "outbox-before-drain" {
				return errors.New("pause before drain")
			}
			return nil
		}
		testassert.NoErr(t, testassert.ErrOf(c.Project(info.ID).NewTask(t.Context(), "k1", api.NewTask{Type: "feature", Slug: "first-batch", Title: "First"})))
		testassert.NoErr(t, testassert.ErrOf(c.Project(info.ID).NewTask(t.Context(), "k2", api.NewTask{Type: "feature", Slug: "second-batch", Title: "Second"})))

		s.publicationFault = nil
		h.Close()
		testassert.NoErr(t, s.Close())
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "events.sqlite"), []byte("corrupt-initial"), 0o600))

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
		testassert.False(t, err == nil || res.Epoch == "" || res.BackupPath == "", "expected mid-drain failure with recorded progress, got (%+v, %v)", res, err)

		return dir, res.Epoch, res.BackupPath
	}

	t.Run("invalid progress file fails closed without re-archiving active store", func(t *testing.T) {
		dir, epoch, backupPath := setupInProgress(t)
		progPath := filepath.Join(dir, eventResetStateFile)
		origProgress, err := os.ReadFile(progPath)
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.WriteFile(progPath, []byte("{corrupt progress"), 0o600))
		testassert.Err(t, testassert.ErrOf(ResetEvents(Options{DataDir: dir})), "expected error on unreadable progress file")

		if got := countCorruptBackups(t, dir); got != 1 {
			t.Fatalf("corrupt backups = %d, want 1 (active DB must not be re-archived)", got)
		}
		testassert.NoErr(t, os.WriteFile(progPath, origProgress, 0o600))

		res, err := ResetEvents(Options{DataDir: dir})
		testassert.False(t, err != nil || res.Epoch != epoch || res.BackupPath != backupPath, "resume after progress repair = (%+v, %v), want epoch=%q backup=%q", res, err, epoch, backupPath)
	})

	t.Run("epoch mismatch fails closed and preserves active store and progress", func(t *testing.T) {
		dir, epoch, _ := setupInProgress(t)
		progPath := filepath.Join(dir, eventResetStateFile)
		testassert.NoErr(t, writeEventResetProgress(dir, eventResetProgress{Schema: 1, BackupPath: filepath.Join(dir, "events.sqlite.corrupt-orig"), Epoch: "wrong-epoch"}))

		if _, err := ResetEvents(Options{DataDir: dir}); err == nil || !strings.Contains(err.Error(), "does not match") {
			t.Fatalf("expected epoch mismatch error, got %v", err)
		}
		if got := countCorruptBackups(t, dir); got != 1 {
			t.Fatalf("corrupt backups = %d, want 1", got)
		}
		testassert.NoErr(t, testassert.ErrOf(os.Stat(progPath)), "progress file must be preserved on resume error")

		st, err := eventstore.Open(dir, time.Now)
		testassert.NoErr(t, err)

		defer func() { _ = st.Close() }()
		testassert.Eq(t, st.Epoch(), epoch, "active epoch = %q, want %q", st.Epoch(), epoch)
	})

	t.Run("open failure while resuming fails closed without re-archiving active store", func(t *testing.T) {
		dir, _, _ := setupInProgress(t)
		dbPath := filepath.Join(dir, "events.sqlite")
		origDB, err := os.ReadFile(dbPath)
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.WriteFile(dbPath, []byte("transient-corrupt-read"), 0o600))
		testassert.Err(t, testassert.ErrOf(ResetEvents(Options{DataDir: dir})), "expected resume failure when active store fails to open")

		if got := countCorruptBackups(t, dir); got != 1 {
			t.Fatalf("corrupt backups = %d, want 1 (must not re-archive on resume open error)", got)
		}
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(dir, eventResetStateFile))), "progress file must remain on resume open failure")
		testassert.NoErr(t, os.WriteFile(dbPath, origDB, 0o600))
		testassert.NoErr(t, testassert.ErrOf(ResetEvents(Options{DataDir: dir})), "resume after restoring active DB failed")
	})
}

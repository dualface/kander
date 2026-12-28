package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
)

func decodeTaskOutcome(t *testing.T, out outcome) api.Task {
	t.Helper()
	testassert.NoErr(t, out.err)
	testassert.Eq(t, out.status, http.StatusCreated, "unexpected status=%d body=%s", out.status, fmt.Sprint(out.body))
	if task, ok := out.body.(api.Task); ok {
		return task
	}
	raw, err := json.Marshal(out.body)
	testassert.NoErr(t, err)
	var task api.Task
	testassert.NoErr(t, json.Unmarshal(raw, &task))
	return task
}

func TestServerParallelProjectOpenAndPartialFailureIsolation(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	var clockOffset atomic.Int64
	clock := func() time.Time { return now.Add(time.Duration(clockOffset.Load())) }

	s, err := Open(Options{
		DataDir: dir,
		TTL:     90 * time.Second,
		Now:     clock,
		Version: "2.0.4-test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)

	names := make([]string, 10)
	projectIDs := make(map[string]string, 10)
	for i := range 10 {
		name := fmt.Sprintf("proj-%02d", i)
		names[i] = name
		info, created, err := s.register(api.RegisterProject{Name: name})
		testassert.NoErr(t, err)
		testassert.True(t, created)
		projectIDs[name] = info.ID
	}

	activeProj, err := s.project(projectIDs["proj-01"])
	testassert.NoErr(t, err)
	taskID := "20261228-active-lease-task"
	testassert.NoErr(t, activeProj.writeTx(t.Context(), func(tx *board.Tx) error {
		spec := "# Active Lease\n\n- TYPE: Feature\n- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n- LANGUAGE: en\n- CREATED_AT: 2026-12-28 10:00\n- OWNER: agent-a\n\n## GOAL\n\nActive lease.\n"
		if err := tx.PutTaskRaw(taskID, "working", 1, "op-active", true, spec, "null"); err != nil {
			return err
		}
		return activeProj.writeClaimTx(tx, claimRecord{
			TaskID:      taskID,
			ClientID:    "c-1",
			ExecutionID: "exec-1",
			Owner:       "agent-a",
			Generation:  1,
			Status:      api.ClaimActive,
			ExpiresAt:   now.Add(10 * time.Second),
			RenewedAt:   now,
		})
	}))

	pendingProj, err := s.project(projectIDs["proj-02"])
	testassert.NoErr(t, err)
	pendingTaskID := "20261228-pending-reconcile-task"
	testassert.NoErr(t, pendingProj.writeTx(t.Context(), func(tx *board.Tx) error {
		spec := "# Pending Reconcile\n\n- TYPE: Feature\n- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n- LANGUAGE: en\n- CREATED_AT: 2026-12-28 10:00\n- OWNER: agent-p\n\n## GOAL\n\nPending reconcile.\n"
		if err := tx.PutTaskRaw(pendingTaskID, "working", 1, "op-pending", true, spec, "null"); err != nil {
			return err
		}
		return pendingProj.writeClaimTx(tx, claimRecord{
			TaskID:      pendingTaskID,
			ClientID:    "c-2",
			ExecutionID: "exec-2",
			Owner:       "agent-p",
			Generation:  1,
			Status:      claimPending,
			ExpiresAt:   now.Add(10 * time.Second),
			RenewedAt:   now,
		})
	}))

	integrationProj, err := s.project(projectIDs["proj-04"])
	testassert.NoErr(t, err)
	integrationID := "i-" + string(bytes.Repeat([]byte("1"), 64))
	testassert.NoErr(t, integrationProj.writeTx(t.Context(), func(tx *board.Tx) error {
		return integrationProj.putServiceJSON(tx, integrationName(integrationID), integrationRecord{
			Value: api.Integration{
				ID:         integrationID,
				SourceRef:  "refs/heads/main",
				ClientID:   "c-4",
				Generation: 1,
				Revision:   1,
				Status:     api.ClaimActive,
				Phase:      "reserved",
				ExpiresAt:  now.Add(10 * time.Second),
				RenewedAt:  now,
			},
		})
	}))

	pruneProj, err := s.project(projectIDs["proj-03"])
	testassert.NoErr(t, err)
	archID := "20261228-startup-prune-task"
	testassert.NoErr(t, pruneProj.writeTx(t.Context(), func(tx *board.Tx) error {
		spec := "# Startup Prune\n\n- TYPE: Feature\n- SIZE: small\n- LANGUAGE: en\n- CREATED_AT: 2026-12-28 10:00\n- RESULT: cancelled\n\n## GOAL\n\nPrune on startup.\n"
		if err := tx.PutTaskRaw(archID, "archived", 1, "op-arch", true, spec, "null"); err != nil {
			return err
		}
		runRaw, err := json.Marshal(board.ReviewRun{Schema: 1, ReviewInput: board.ReviewInput{RunID: "startup-run", BatchID: "startup-batch", TaskIDs: []string{archID}}})
		if err != nil {
			return err
		}
		return tx.PutGroupDocument(board.ReviewControlGroup, "runs/startup-run/run.json", runRaw)
	}))

	testassert.NoErr(t, s.Close())

	clockOffset.Store(int64(30 * time.Second))
	var logBuf bytes.Buffer
	var faultCount atomic.Int32
	enteredFirst := make(chan struct{})
	enteredSecond := make(chan struct{})
	var firstOnce, secondOnce sync.Once
	var observedOverlap atomic.Bool
	reopened, err := Open(Options{
		DataDir:            dir,
		TTL:                90 * time.Second,
		Now:                clock,
		Version:            "2.0.4-test",
		Logger:             slog.New(slog.NewJSONHandler(&logBuf, nil)),
		openProjectWorkers: 4,
		openRetryDelay: func(int, time.Duration) time.Duration {
			return 5 * time.Millisecond
		},
		openFault: func(p *project) error {
			switch p.info.Name {
			case "proj-01":
				firstOnce.Do(func() { close(enteredFirst) })
				select {
				case <-enteredSecond:
					observedOverlap.Store(true)
				case <-time.After(5 * time.Second):
					return errors.New("proj-01 did not observe concurrent open of proj-02")
				}
			case "proj-02":
				secondOnce.Do(func() { close(enteredSecond) })
				select {
				case <-enteredFirst:
					observedOverlap.Store(true)
				case <-time.After(5 * time.Second):
					return errors.New("proj-02 did not observe concurrent open of proj-01")
				}
			}
			if p.info.Name == "proj-05" && faultCount.Add(1) == 1 {
				return errors.New("injected parallel open failure")
			}
			return nil
		},
	})
	testassert.NoErr(t, err)
	defer reopened.Close()
	testassert.True(t, observedOverlap.Load(), "expected concurrent project open workers to overlap")

	for _, name := range names {
		if name == "proj-05" {
			continue
		}
		got, err := reopened.projectByName(name)
		testassert.NoErr(t, err, "healthy project %s must be open", name)
		testassert.Eq(t, got.ID, projectIDs[name])
	}

	reopenedPending, err := reopened.project(projectIDs["proj-02"])
	testassert.NoErr(t, err)
	rec, found, err := reopenedPending.readClaim(pendingTaskID)
	testassert.NoErr(t, err)
	testassert.True(t, found)
	testassert.Eq(t, rec.Status, api.ClaimActive, "pending claim matching card owner must reconcile to active")

	reopenedActive, err := reopened.project(projectIDs["proj-01"])
	testassert.NoErr(t, err)
	activeRec, found, err := reopenedActive.readClaim(taskID)
	testassert.NoErr(t, err)
	testassert.True(t, found)
	testassert.Eq(t, activeRec.ExpiresAt, clock().Add(90*time.Second))

	reopenedPrune, err := reopened.project(projectIDs["proj-03"])
	testassert.NoErr(t, err)
	testassert.NoErr(t, reopenedPrune.readTx(t.Context(), func(r *board.ReadTx) error {
		_, exists, err := r.ReadGroupDocument(board.ReviewControlGroup, "runs/startup-run/run.json")
		testassert.NoErr(t, err)
		testassert.False(t, exists, "unpruned archived run must be pruned on startup")
		return nil
	}))

	reopenedInt, err := reopened.project(projectIDs["proj-04"])
	testassert.NoErr(t, err)
	var gotInt integrationRecord
	var gotIntFound bool
	testassert.NoErr(t, reopenedInt.readTx(t.Context(), func(r *board.ReadTx) error {
		var e error
		gotIntFound, e = reopenedInt.readServiceJSON(r, integrationName(integrationID), &gotInt)
		return e
	}))
	testassert.True(t, gotIntFound)
	testassert.Eq(t, gotInt.Value.ExpiresAt, clock().Add(90*time.Second))

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := reopened.projectByName("proj-05"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failed project proj-05 did not reopen via background worker")
		}
		time.Sleep(5 * time.Millisecond)
	}
	testassert.NoErr(t, reopened.Close())

	leaseLogCount := 0
	for line := range bytes.SplitSeq(bytes.TrimSpace(logBuf.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var entry map[string]any
		if json.Unmarshal(line, &entry) == nil && entry["msg"] == "active leases extended for server startup" && entry["project"] == projectIDs["proj-01"] {
			leaseLogCount++
		}
	}
	testassert.Eq(t, leaseLogCount, 1, "startup leases must extend once per project, not twice")
}

func TestMaintainRunsStoreIntegrityCheck(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s, err := Open(Options{
		DataDir: dir,
		Version: "2.0.4-test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	info, _, err := s.register(api.RegisterProject{Name: "demo"})
	testassert.NoErr(t, err)
	p, err := s.project(info.ID)
	testassert.NoErr(t, err)
	taskID := decodeTaskOutcome(t, p.newTask(receiptScope{key: "new-demo"}, api.NewTask{Type: "feature", Slug: "maintain-fts", Title: "Original Title", Language: "en", Difficulty: "standard", Risk: "low", Scale: "S"}, "tester", api.ProtocolVersion)).TaskID
	testassert.NoErr(t, s.Close())

	dbPath := projectBoardPath(dir, "demo")
	raw, err := os.ReadFile(dbPath)
	testassert.NoErr(t, err)
	testassert.NotEq(t, len(raw), 0)

	st, err := board.OpenStore(dbPath)
	testassert.NoErr(t, err)
	testassert.NoErr(t, st.Write(t.Context(), func(tx *board.Tx) error {
		return nil
	}))
	testassert.NoErr(t, st.Close())

	res, err := Maintain(Options{
		DataDir: dir,
		Version: "2.0.4-test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, "demo", false)
	testassert.NoErr(t, err)
	testassert.Eq(t, res.Project.Name, "demo")

	rawDB, err := os.OpenFile(dbPath, os.O_RDWR, 0)
	testassert.NoErr(t, err)
	testassert.NoErr(t, rawDB.Close())

	corruptDB, err := board.OpenStore(dbPath)
	testassert.NoErr(t, err)
	testassert.NoErr(t, corruptDB.Write(t.Context(), func(tx *board.Tx) error {
		return tx.PutDocument(taskID, "notes/blob.txt", bytes.Repeat([]byte("z"), 8192))
	}))
	testassert.NoErr(t, corruptDB.Close())

	data, err := os.ReadFile(dbPath)
	testassert.NoErr(t, err)
	testassert.True(t, len(data) >= 3*4096)
	tailPageStart := len(data) - 4096
	for i := tailPageStart; i < tailPageStart+512; i++ {
		data[i] ^= 0xFF
	}
	testassert.NoErr(t, os.WriteFile(dbPath, data, 0o600))

	_, err = Maintain(Options{
		DataDir: dir,
		Version: "2.0.4-test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, "demo", false)
	testassert.ErrIs(t, err, board.ErrStoreCorrupt)
}

func TestServerUpgradeWithPreIndexDispatchDBReadyBeforeLegacyModeIndexBackfill(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := FastTempDir(t)
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	seed, err := Open(Options{
		DataDir: dir,
		Now:     func() time.Time { return now },
		Version: "2.0.4-test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, seed.Close())

	dispatchPath := filepath.Join(dir, hooks.DispatchDBName)
	fileURI := func(path, query string) string {
		u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: query}
		return u.String()
	}
	rawDB, err := sql.Open("sqlite", fileURI(dispatchPath, "mode=rwc&_pragma=journal_mode(WAL)"))
	testassert.NoErr(t, err)
	preIndexDDL := `
CREATE TABLE dispatch_meta (
	id             INTEGER PRIMARY KEY CHECK (id = 1),
	schema_version INTEGER NOT NULL,
	created_at     TEXT    NOT NULL
);
CREATE TABLE hook_cursors (
	server_key    TEXT    NOT NULL,
	hook_name     TEXT    NOT NULL,
	epoch         TEXT    NOT NULL,
	last_seq      INTEGER NOT NULL,
	initial_seq   INTEGER NOT NULL DEFAULT 0,
	reset_count   INTEGER NOT NULL DEFAULT 0,
	last_reset_at TEXT    NOT NULL DEFAULT '',
	updated_at    TEXT    NOT NULL,
	updated_at_ns INTEGER NOT NULL,
	PRIMARY KEY (server_key, hook_name)
);
CREATE TABLE project_recovery_cursors (
	server_key    TEXT    NOT NULL,
	project_id    TEXT    NOT NULL,
	epoch         TEXT    NOT NULL,
	last_seq      INTEGER NOT NULL,
	updated_at    TEXT    NOT NULL,
	updated_at_ns INTEGER NOT NULL,
	PRIMARY KEY (server_key, project_id)
);
CREATE TABLE deliveries (
	id                 INTEGER PRIMARY KEY AUTOINCREMENT,
	server_key         TEXT    NOT NULL,
	hook_name          TEXT    NOT NULL,
	mode               TEXT    NOT NULL DEFAULT '',
	dedupe_key         TEXT    NOT NULL,
	event_id           TEXT    NOT NULL,
	seq                INTEGER NOT NULL,
	event_type         TEXT    NOT NULL,
	project_id         TEXT    NOT NULL DEFAULT '',
	payload            TEXT    NOT NULL,
	status             TEXT    NOT NULL,
	attempts           INTEGER NOT NULL DEFAULT 0,
	max_attempts       INTEGER NOT NULL,
	next_attempt_at_ns INTEGER NOT NULL DEFAULT 0,
	last_status_code   INTEGER NOT NULL DEFAULT 0,
	last_error         TEXT    NOT NULL DEFAULT '',
	created_at_ns      INTEGER NOT NULL,
	updated_at_ns      INTEGER NOT NULL,
	UNIQUE (server_key, hook_name, dedupe_key)
);
CREATE INDEX idx_deliveries_due   ON deliveries (status, next_attempt_at_ns, id);
CREATE INDEX idx_deliveries_hook  ON deliveries (server_key, hook_name, status, seq, id);
CREATE INDEX idx_deliveries_prune ON deliveries (status, updated_at_ns, id);
`
	_, err = rawDB.ExecContext(ctx, preIndexDDL)
	testassert.NoErr(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO dispatch_meta (id, schema_version, created_at) VALUES (1, 1, ?)`, now.Format(time.RFC3339Nano))
	testassert.NoErr(t, err)
	tx, err := rawDB.BeginTx(ctx, nil)
	testassert.NoErr(t, err)
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO deliveries (server_key, hook_name, mode, dedupe_key, event_id, seq, event_type, payload, status, attempts, max_attempts, next_attempt_at_ns, created_at_ns, updated_at_ns)
		 VALUES ('local', 'upgrade-hook', ?, ?, ?, ?, 'task.moved', '{}', ?, 1, 5, 0, ?, ?)`)
	testassert.NoErr(t, err)
	for i := range 10000 {
		id := fmt.Sprintf("ep-1:%d", i+1)
		_, err = stmt.ExecContext(ctx, hooks.ModeWebhook, id, id, i+1, hooks.DeliveryStatusSucceeded, now.UnixNano(), now.UnixNano())
		testassert.NoErr(t, err)
	}
	testassert.NoErr(t, stmt.Close())
	testassert.NoErr(t, tx.Commit())
	_, err = rawDB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	testassert.NoErr(t, err)
	testassert.NoErr(t, rawDB.Close())
	testassert.NoErr(t, os.Chmod(dispatchPath, 0o600))
	for _, suffix := range []string{"-wal", "-shm"} {
		_, statErr := os.Stat(dispatchPath + suffix)
		testassert.True(t, errors.Is(statErr, os.ErrNotExist), "expected no %s before startup", suffix)
	}
	beforeMain, err := os.ReadFile(dispatchPath)
	testassert.NoErr(t, err)

	var checkedAtReady atomic.Bool
	var readyIdxPresent atomic.Int32
	var readyMainChanged atomic.Bool
	var readyWALNonEmpty atomic.Bool

	s, err := Open(Options{
		DataDir:     dir,
		Now:         func() time.Time { return now },
		Version:     "2.0.4-test",
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		HooksPolicy: ServerHooksPolicy{Enabled: true},
		startupProgressWrite: func(root, path, text string) error {
			var progress servicectl.StartupProgress
			if json.Unmarshal([]byte(text), &progress) == nil && progress.Step == servicectl.StartupStepReady {
				checkedAtReady.Store(true)
				if curMain, readErr := os.ReadFile(dispatchPath); readErr != nil || !bytes.Equal(curMain, beforeMain) {
					readyMainChanged.Store(true)
				}
				if st, statErr := os.Stat(dispatchPath + "-wal"); statErr == nil && st.Size() > 0 {
					readyWALNonEmpty.Store(true)
				}
				roDB, openErr := sql.Open("sqlite", fileURI(dispatchPath, "mode=ro&immutable=1&_pragma=query_only(1)"))
				if openErr == nil {
					var exists int
					if roDB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = 'idx_deliveries_legacy_mode')`).Scan(&exists) == nil {
						readyIdxPresent.Store(int32(exists))
					}
					_ = roDB.Close()
				}
			}
			return nil
		},
	})
	testassert.NoErr(t, err)
	defer s.Close()

	testassert.True(t, checkedAtReady.Load(), "expected StartupStepReady hook to execute")
	testassert.Eq(t, readyIdxPresent.Load(), int32(0), "idx_deliveries_legacy_mode must not be built before server ready")
	testassert.False(t, readyMainChanged.Load(), "dispatch.sqlite must not be modified before server ready")
	testassert.False(t, readyWALNonEmpty.Load(), "dispatch.sqlite-wal must remain empty before server ready")

	deadline := time.Now().Add(5 * time.Second)
	for s.eventHooks.Store().NeedsLegacyModeIndex() {
		if time.Now().After(deadline) {
			t.Fatal("background dispatcher did not backfill idx_deliveries_legacy_mode after server ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	testassert.NoErr(t, s.Close())

	roDB, err := sql.Open("sqlite", fileURI(dispatchPath, "mode=ro&immutable=1&_pragma=query_only(1)"))
	testassert.NoErr(t, err)
	defer roDB.Close()
	var exists int
	testassert.NoErr(t, roDB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = 'idx_deliveries_legacy_mode')`).Scan(&exists))
	testassert.Eq(t, exists, 1, "expected idx_deliveries_legacy_mode after background backfill")
	var rowCount int
	testassert.NoErr(t, roDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM deliveries WHERE status = ? AND mode = ?`, hooks.DeliveryStatusSucceeded, hooks.ModeWebhook).Scan(&rowCount))
	testassert.Eq(t, rowCount, 10000)
}

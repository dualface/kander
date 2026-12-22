package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
)

func seedRichLegacyProject(t *testing.T, dataDir, name string, fixedNow time.Time, secret []byte) (api.Project, string, claimRecord) {
	t.Helper()
	info := api.Project{ID: api.ProjectID(name), Name: name, CreatedAt: fixedNow.Add(-24 * time.Hour)}
	root := projectRoot(dataDir, name)
	boardDir := filepath.Join(root, "board")
	var taskID string
	v1WithStore(t, boardDir, func(tx *board.Tx) error {
		s, err := tx.NewTask(board.NewTaskInput{Kind: "feature", Slug: "rich-legacy", Title: "Rich legacy task", Language: "en"})
		if err != nil {
			return err
		}
		taskID = s.Entry.TaskID
		text := strings.ReplaceAll(s.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
		if err := tx.UpdateDocumentFull(taskID, board.UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}); err != nil {
			return err
		}
		if err := tx.UpdateDocumentFull(taskID, board.UpdateOptions{Document: "notes.md", Text: "exact notes 日本語\n", ExpectedRevision: s.Revision + 1}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "todo", board.MoveOptions{}); err != nil {
			return err
		}
		_, err = tx.MoveTask(taskID, "working", board.MoveOptions{Owner: "codex"})
		return err
	})
	groupDir := filepath.Join(boardDir, ".kander", "groups", "20261201-demo-group")
	testassert.NoErr(t, os.MkdirAll(groupDir, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(groupDir, "checkpoint.json"), []byte(`{"schema":4,"group":"20261201-demo-group"}`), 0o600))

	serviceRoot := filepath.Join(boardDir, ".kander", "groups", serviceGroup)
	for _, sub := range []string{"claims", "group-claims", "start-orders", "receipts", "outbox", "publication-rosters/p1/g1/h1/parts"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(serviceRoot, sub), 0o700))
	}
	tmpServer := &Server{secret: secret}
	claim := claimRecord{
		TaskID: taskID, ClientID: "host-a", ExecutionID: "exec-active-1", Owner: "codex",
		Generation: 1, Status: api.ClaimActive, RenewedAt: fixedNow.Add(-10 * time.Second), ExpiresAt: fixedNow.Add(80 * time.Second),
		TokenHash: tokenHash(tmpServer.token(info.ID, taskID, "exec-active-1", 1)),
	}
	testassert.NoErr(t, writeJSON(root, filepath.Join("board", ".kander", "groups", serviceGroup, "claims", taskID+".json"), claim))
	gc := claimRecord{
		ClientID: "host-a", ExecutionID: "coord-1", Owner: "codex", Generation: 1,
		Status: api.ClaimReleased, RenewedAt: fixedNow.Add(-time.Minute), ExpiresAt: fixedNow.Add(time.Minute),
	}
	testassert.NoErr(t, writeJSON(root, filepath.Join("board", ".kander", "groups", serviceGroup, "group-claims", "20261201-demo-group.json"), gc))
	order := api.StartOrder{
		ID: "ord-1", ProjectID: info.ID, TaskID: taskID, TargetHost: "host-a", TargetClientID: "host-a",
		RequesterClientID: "host-a", State: api.StartOrderPending, CreatedAt: fixedNow.Add(-time.Minute), UpdatedAt: fixedNow.Add(-time.Minute),
	}
	testassert.NoErr(t, writeJSON(root, filepath.Join("board", ".kander", "groups", serviceGroup, "start-orders", "ord-1.json"), order))
	rec := receipt{
		Schema: receiptSchema, Key: "key-rich-1", Operation: "put:" + taskID, Digest: "digest-1",
		Status: receiptDone, HTTP: http.StatusOK, Body: json.RawMessage(`{"ok":true}`), CreatedAt: fixedNow.Add(-time.Minute),
	}
	testassert.NoErr(t, writeJSON(root, filepath.Join("board", ".kander", "groups", serviceGroup, "receipts", "rec-1.json"), rec))
	testassert.NoErr(t, os.WriteFile(filepath.Join(serviceRoot, "publication-rosters", "p1", "g1", "h1", "parts", "0.json"), []byte(`{"members":[]}`), 0o600))
	outboxEv := api.Event{
		At: fixedNow.Add(-time.Minute), ProjectID: info.ID, ProjectName: info.Name, Kind: api.EventTaskChanged,
		Type: api.EventTypeTaskCreated, SubjectKind: "task", SubjectID: taskID, TaskID: taskID, Source: "api",
		Data: json.RawMessage(`{"title":"Rich legacy task"}`),
	}
	testassert.NoErr(t, writeJSON(root, filepath.Join("board", ".kander", "groups", serviceGroup, "outbox", "00000000000000000001-op1.json"), stagedOutboxBatch{Seq: 1, OpID: "op1", Events: []api.Event{outboxEv}}))

	testassert.NoErr(t, os.MkdirAll(filepath.Join(root, "control", "imports"), 0o700))
	testassert.NoErr(t, writeJSON(root, filepath.Join("control", "residual-activation.json"), map[string]any{"schema": 1, "activated_at": fixedNow.Format("2006-01-02 15:04")}))
	testassert.NoErr(t, writeJSON(root, filepath.Join("control", "imports", "snap1.json"), importRecord{Snapshot: "snap1", Source: "/src", Files: 2, Tasks: 1, ImportedAt: fixedNow.Add(-time.Hour)}))
	pol := api.ProjectPolicy{Epoch: "ep-1", Revision: 1, Values: policyValues("main-develop"), UpdatedAt: fixedNow.Add(-time.Hour), UpdatedBy: "user"}
	testassert.NoErr(t, writeJSON(root, filepath.Join("control", "policy.json"), pol))
	auditLine, err := json.Marshal(policyAuditRecord{policyAuditWrite: policyAuditWrite{Attempt: "att-1", Epoch: "ep-1", Revision: 1, At: fixedNow.Add(-time.Hour), UpdatedBy: "user", NewValues: pol.Values}})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "control", "policy-audit.jsonl"), append(auditLine, '\n'), 0o600))
	bindLine, err := json.Marshal(bindingAudit{Attempt: "bind-1", Revision: 1, At: fixedNow.Add(-time.Hour), ClientID: "host-a", NewRemote: "https://example.invalid/repo.git"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "control", "binding-audit.jsonl"), append(bindLine, '\n'), 0o600))
	testassert.NoErr(t, writeJSON(root, filepath.Join("control", pendingControlEventsDir, "00000000000000000001-reg.json"), pendingControlEvent{Seq: 1, OutboxID: info.ID + ":register:1", Check: pendingCommitCheck{Kind: "register"}, Event: outboxEv}))

	reg, _, regErr := readRegistryState(dataDir)
	testassert.NoErr(t, regErr)
	reg.Projects = append(reg.Projects, registryProjectFrom(info, api.ProjectDirName(info.Name)))
	testassert.NoErr(t, writeJSON(dataDir, "projects.json", reg))
	return info, taskID, claim
}

func dumpSQLiteTableRows(t *testing.T, dbPath, table string, excludeCols map[string]bool) []map[string]any {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	testassert.NoErr(t, err)
	defer db.Close()

	rows, err := db.Query("SELECT * FROM " + table)
	testassert.NoErr(t, err)
	defer rows.Close()
	cols, err := rows.Columns()
	testassert.NoErr(t, err)
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		testassert.NoErr(t, rows.Scan(ptrs...))
		row := make(map[string]any, len(cols))
		for i, col := range cols {
			if excludeCols[col] {
				continue
			}
			if b, ok := vals[i].([]byte); ok {
				row[col] = string(b)
			} else {
				row[col] = vals[i]
			}
		}
		out = append(out, row)
	}
	testassert.NoErr(t, rows.Err())
	slices.SortFunc(out, func(a, b map[string]any) int {
		ab, _ := json.Marshal(a)
		bb, _ := json.Marshal(b)
		return bytes.Compare(ab, bb)
	})
	return out
}

func serveMigrationFixture(t *testing.T, dir string) (*Server, *httptest.Server) {
	s, err := openMigrationFixture(maintenanceOptions(dir))
	testassert.NoErr(t, err)
	return s, httptest.NewServer(s.Handler())
}

func TestAutoMigrationStartupAndLogs(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	s0, err := openMigrationFixture(maintenanceOptions(dataDir))
	testassert.NoErr(t, err)
	healthyInfo, _, err := s0.register(api.RegisterProject{Name: "healthy"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, s0.Close())

	legacyInfo, taskID, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")

	var logBuf bytes.Buffer
	opts := Options{
		DataDir:              dataDir,
		Logger:               slog.New(slog.NewJSONHandler(&logBuf, nil)),
		Version:              "2.0.0-test",
		migrationLogInterval: 10 * time.Millisecond,
		migrationFault: func(stage string) error {
			if stage == "before-writing" {
				time.Sleep(35 * time.Millisecond)
			}
			return nil
		},
	}
	s, err := openMigrationFixture(opts)
	testassert.NoErr(t, err)
	defer s.Close()
	endpoint := httptest.NewServer(s.Handler())
	defer endpoint.Close()

	conn, err := client.New(endpoint.URL, "auto-test")
	testassert.NoErr(t, err)
	list, err := conn.Project(legacyInfo.ID).List(t.Context(), "")
	testassert.NoErr(t, err)
	testassert.Eq(t, len(list.Tasks), 1, "legacy task list count")
	shown, err := conn.Project(legacyInfo.ID).Show(t.Context(), taskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, shown.TaskID, taskID, "legacy task show")
	testassert.NoErr(t, testassert.ErrOf(conn.Project(healthyInfo.ID).List(t.Context(), "")))

	root := projectRoot(dataDir, "legacy")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "board.v2-legacy"))))
	testassert.NoErr(t, board.WithReadOnlySnapshot(filepath.Join(root, board.ProjectStoreFilename), func(r *board.ReadTx) error {
		state, found, err := r.GetMeta(v2BetaMigrationMetaKey)
		testassert.NoErr(t, err)
		testassert.True(t, found && state == v2BetaMigrationDone, "meta state=%q found=%v", state, found)
		return nil
	}))

	logs := logBuf.String()
	testassert.Contains(t, logs, `"msg":"migrating legacy project"`)
	testassert.Contains(t, logs, `"msg":"migrating legacy project progress"`)
	testassert.Contains(t, logs, `"msg":"migrated legacy project"`)
	testassert.Contains(t, logs, `"cards":1`)
	testassert.Contains(t, logs, `"files":`)
	testassert.Contains(t, logs, `"duration":`)
	testassert.NotContains(t, logs, `"level":"ERROR"`)
}

func copyDirTree(t *testing.T, src, dst string) {
	t.Helper()
	testassert.NoErr(t, filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	}))
}

func TestAutoMigrationMatchesOfflineMaintainRowForRow(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	fixedClock := func() time.Time { return fixedNow }

	seedDir := FastTempDir(t)
	secretBytes := bytes.Repeat([]byte{0xab}, 32)
	secret := struct {
		Secret string `json:"secret"`
	}{Secret: strings.Repeat("ab", 32)}
	testassert.NoErr(t, writeJSON(seedDir, "secret.json", secret))
	seedRichLegacyProject(t, seedDir, "demo", fixedNow, secretBytes)

	dirA := FastTempDir(t)
	dirB := FastTempDir(t)
	copyDirTree(t, seedDir, dirA)
	copyDirTree(t, seedDir, dirB)

	optsA := Options{DataDir: dirA, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: fixedClock}
	sA, err := openMigrationFixture(optsA)
	testassert.NoErr(t, err)
	testassert.NoErr(t, sA.Close())

	optsB := Options{DataDir: dirB, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: fixedClock}
	_, err = maintainMigrationFixture(optsB, "demo", true)
	testassert.NoErr(t, err)
	sB, err := openMigrationFixture(optsB)
	testassert.NoErr(t, err)
	testassert.NoErr(t, sB.Close())

	dbA := projectBoardPath(dirA, "demo")
	dbB := projectBoardPath(dirB, "demo")

	tables := []string{
		"tasks",
		"task_documents",
		"group_documents",
		"claims",
		"group_claims",
		"start_orders",
		"receipts",
		"roster_parts",
		"project_policy",
		"project_policy_audit",
		"binding_audit",
		"import_records",
		"event_outbox",
		"pending_control_events",
		"project_meta",
	}
	allowedDiffCols := map[string]map[string]bool{}
	for _, table := range tables {
		rowsA := dumpSQLiteTableRows(t, dbA, table, allowedDiffCols[table])
		rowsB := dumpSQLiteTableRows(t, dbB, table, allowedDiffCols[table])
		rawA, err := json.Marshal(rowsA)
		testassert.NoErr(t, err)
		rawB, err := json.Marshal(rowsB)
		testassert.NoErr(t, err)
		testassert.Eq(t, string(rawA), string(rawB), "table %s mismatch between auto-migration and offline maintain+open", table)
	}
}

func TestAutoMigrationFinalizesPendingBackupAndMetaOnly(t *testing.T) {
	t.Parallel()
	t.Run("board renamed but meta still pending_backup", func(t *testing.T) {
		dataDir := FastTempDir(t)
		legacyInfo, taskID, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
		opts := maintenanceOptions(dataDir)
		opts.migrationFault = func(stage string) error {
			if stage == "before-meta-done" {
				return errors.New("simulated crash before meta done")
			}
			return nil
		}
		s0, err := openMigrationFixture(opts)
		testassert.NoErr(t, err)
		_, openErr := s0.project(legacyInfo.ID)
		expectCode(t, openErr, api.CodeNotReady)
		testassert.NoErr(t, s0.Close())

		root := projectRoot(dataDir, "legacy")
		dbPath := filepath.Join(root, board.ProjectStoreFilename)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(dbPath)))
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "board.v2-legacy"))))
		if _, err := os.Stat(filepath.Join(root, "board")); !os.IsNotExist(err) {
			t.Fatalf("board should already be renamed: %v", err)
		}
		testassert.NoErr(t, board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
			state, found, err := r.GetMeta(v2BetaMigrationMetaKey)
			testassert.NoErr(t, err)
			testassert.True(t, found && state == v2BetaMigrationPendingBackup, "state=%q found=%v", state, found)
			return nil
		}))

		s1, endpoint := serveMigrationFixture(t, dataDir)
		defer s1.Close()
		defer endpoint.Close()

		conn, err := client.New(endpoint.URL, "meta-finalize")
		testassert.NoErr(t, err)
		got, err := conn.Project(legacyInfo.ID).Show(t.Context(), taskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, got.TaskID, taskID, "show after meta finalization")

		testassert.NoErr(t, board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
			state, found, err := r.GetMeta(v2BetaMigrationMetaKey)
			testassert.NoErr(t, err)
			testassert.True(t, found && state == v2BetaMigrationDone, "state=%q found=%v", state, found)
			return nil
		}))
	})

	t.Run("before-backup-rename failure preserves project.sqlite and finishes on restart", func(t *testing.T) {
		dataDir := FastTempDir(t)
		legacyInfo, taskID, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
		opts := maintenanceOptions(dataDir)
		opts.migrationFault = func(stage string) error {
			if stage == "before-backup-rename" {
				return errors.New("simulated rename failure")
			}
			return nil
		}
		s0, err := openMigrationFixture(opts)
		testassert.NoErr(t, err)
		_, openErr := s0.project(legacyInfo.ID)
		expectCode(t, openErr, api.CodeNotReady)
		testassert.NoErr(t, s0.Close())

		root := projectRoot(dataDir, "legacy")
		dbPath := filepath.Join(root, board.ProjectStoreFilename)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(dbPath)))
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "board"))))
		testassert.NoErr(t, board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
			state, found, err := r.GetMeta(v2BetaMigrationMetaKey)
			testassert.NoErr(t, err)
			testassert.True(t, found && state == v2BetaMigrationPendingBackup, "state=%q found=%v", state, found)
			return nil
		}))

		s1, endpoint := serveMigrationFixture(t, dataDir)
		defer s1.Close()
		defer endpoint.Close()

		conn, err := client.New(endpoint.URL, "rename-finalize")
		testassert.NoErr(t, err)
		got, err := conn.Project(legacyInfo.ID).Show(t.Context(), taskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, got.TaskID, taskID, "show after rename finalization")
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "board.v2-legacy"))))
	})
}

func TestAutoMigrationCleansUpInterruptedTmpFiles(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	legacyInfo, taskID, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
	dbPath := projectBoardPath(dataDir, "legacy")
	for _, suffix := range []string{".tmp", ".tmp-wal", ".tmp-shm", ".tmp-journal"} {
		testassert.NoErr(t, os.WriteFile(dbPath+suffix, []byte("interrupted leftover"), 0o600))
	}

	s, endpoint := serveMigrationFixture(t, dataDir)
	defer s.Close()
	defer endpoint.Close()

	for _, suffix := range []string{".tmp", ".tmp-wal", ".tmp-shm", ".tmp-journal"} {
		if _, err := os.Stat(dbPath + suffix); !os.IsNotExist(err) {
			t.Fatalf("leftover %s must be removed: %v", suffix, err)
		}
	}
	conn, err := client.New(endpoint.URL, "tmp-cleanup")
	testassert.NoErr(t, err)
	got, err := conn.Project(legacyInfo.ID).Show(t.Context(), taskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, got.TaskID, taskID, "task show after tmp cleanup")
}

func TestAutoMigrationFailureIsolatesProjectAndReopenNeverMigrates(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	s0, err := openMigrationFixture(maintenanceOptions(dataDir))
	testassert.NoErr(t, err)
	healthyInfo, _, err := s0.register(api.RegisterProject{Name: "healthy"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, s0.Close())

	legacyInfo, _, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")

	var logBuf bytes.Buffer
	var migrationCalls atomic.Int32
	var reopenAttempts atomic.Int32
	reopenDone := make(chan struct{})
	var closeOnce sync.Once
	opts := Options{
		DataDir: dataDir,
		Logger:  slog.New(slog.NewJSONHandler(&logBuf, nil)),
		migrationFault: func(stage string) error {
			if stage == "during-writing" {
				migrationCalls.Add(1)
				return errors.New("disk full during write")
			}
			return nil
		},
		openRetryDelay: func(attempt int, _ time.Duration) time.Duration {
			if reopenAttempts.Add(1) >= 3 {
				closeOnce.Do(func() { close(reopenDone) })
			}
			return 5 * time.Millisecond
		},
	}
	s, err := openMigrationFixture(opts)
	testassert.NoErr(t, err)
	defer s.Close()

	select {
	case <-reopenDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for reopen worker attempts")
	}

	testassert.Eq(t, migrationCalls.Load(), int32(1), "reopen worker must never invoke migration again")
	testassert.NoErr(t, testassert.ErrOf(s.project(healthyInfo.ID)), "healthy project must keep serving")

	_, openErr := s.project(legacyInfo.ID)
	expectCode(t, openErr, api.CodeNotReady)
	testassert.Contains(t, openErr.Error(), "automatic migration")
	testassert.Contains(t, openErr.Error(), "server log")
	testassert.Contains(t, openErr.Error(), "restart the server")
	testassert.NotContains(t, openErr.Error(), "kander server maintain")

	root := projectRoot(dataDir, "legacy")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "board"))), "board/ must remain intact")
	for _, path := range []string{
		filepath.Join(root, board.ProjectStoreFilename),
		filepath.Join(root, board.ProjectStoreFilename+".tmp"),
		filepath.Join(root, board.ProjectStoreFilename+".tmp-wal"),
		filepath.Join(root, board.ProjectStoreFilename+".tmp-shm"),
		filepath.Join(root, board.ProjectStoreFilename+".tmp-journal"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s must not exist after pre-publish failure: %v", path, err)
		}
	}
	testassert.Contains(t, logBuf.String(), `"level":"ERROR"`)
	testassert.Contains(t, logBuf.String(), "disk full during write")
}

func TestAutoMigrationPreservesActiveClaimAndHolderCanRenew(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	dataDir := FastTempDir(t)
	secretBytes := bytes.Repeat([]byte{0xcd}, 32)
	secret := struct {
		Secret string `json:"secret"`
	}{Secret: strings.Repeat("cd", 32)}
	testassert.NoErr(t, writeJSON(dataDir, "secret.json", secret))

	info, taskID, claim := seedRichLegacyProject(t, dataDir, "active-claim", fixedNow, secretBytes)
	s, err := openMigrationFixture(Options{DataDir: dataDir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return fixedNow }})
	testassert.NoErr(t, err)
	defer s.Close()
	endpoint := httptest.NewServer(s.Handler())
	defer endpoint.Close()

	token := s.token(info.ID, taskID, claim.ExecutionID, claim.Generation)
	conn, err := client.New(endpoint.URL, claim.ClientID)
	testassert.NoErr(t, err)

	shown, err := conn.Project(info.ID).Show(t.Context(), taskID)
	testassert.NoErr(t, err)
	testassert.False(t, shown.Claim == nil || shown.Claim.Status != api.ClaimActive, "migrated claim = %+v, want active", shown.Claim)

	renewed, err := conn.Project(info.ID).Renew(t.Context(), taskID, client.Claim{Token: token, Generation: claim.Generation})
	testassert.NoErr(t, err, "holder must be able to renew active claim after auto-migration")
	testassert.Eq(t, renewed.Claim.Status, api.ClaimActive, "renewed claim status")
}

func TestLegacyCardStreamsNonSpecDocumentsAndLargeAttachment(t *testing.T) {
	t.Parallel()
	cardType := reflect.TypeFor[legacyCard]()
	byteSliceType := reflect.TypeFor[[]byte]()
	for i := range cardType.NumField() {
		f := cardType.Field(i)
		if f.Type == byteSliceType || (f.Type.Kind() == reflect.Map && f.Type.Elem() == byteSliceType) {
			t.Fatalf("legacyCard field %s (%s) must not hold document byte slices in memory", f.Name, f.Type)
		}
	}

	dataDir := FastTempDir(t)
	info, taskID, _ := seedLegacyV2BetaProject(t, dataDir, "large-doc")
	payload := bytes.Repeat([]byte("0123456789abcdef"), 128*1024)
	attachPath := filepath.Join(projectRoot(dataDir, "large-doc"), "board", "backlog", taskID, "attachments", "blob.txt")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(attachPath), 0o700))
	testassert.NoErr(t, os.WriteFile(attachPath, payload, 0o600))

	s, endpoint := serveMigrationFixture(t, dataDir)
	defer s.Close()
	defer endpoint.Close()

	conn, err := client.New(endpoint.URL, "large-doc-reader")
	testassert.NoErr(t, err)
	doc, err := conn.Project(info.ID).Document(t.Context(), taskID, "attachments/blob.txt")
	testassert.NoErr(t, err)
	testassert.Eq(t, len(doc.Text), len(payload), "large attachment length")
	testassert.True(t, doc.Text == string(payload), "large attachment bytes mismatch")
}

func TestStartupProgressFileLifecycleAndGuarantees(t *testing.T) {
	t.Parallel()
	testassert.Eq(t, defaultStartupProgressInterval, 5*time.Second, "default progress interval must be 5s")

	t.Run("writes during writing phase, refreshes updated_at, and finishes ready", func(t *testing.T) {
		dataDir := FastTempDir(t)
		seedLegacyV2BetaProject(t, dataDir, "alpha")
		seedLegacyV2BetaProject(t, dataDir, "beta")

		enteredBeta := make(chan struct{})
		releaseBeta := make(chan struct{})
		var writingHits atomic.Int32
		opts := Options{
			DataDir:                 dataDir,
			Logger:                  slog.New(slog.NewTextHandler(io.Discard, nil)),
			Version:                 "2.0.0-progress-test",
			startupProgressInterval: 15 * time.Millisecond,
			migrationFault: func(stage string) error {
				if stage == "before-writing" && writingHits.Add(1) == 2 {
					close(enteredBeta)
					<-releaseBeta
				}
				return nil
			},
		}

		openDone := make(chan struct {
			s   *Server
			err error
		}, 1)
		go func() {
			s, err := openMigrationFixture(opts)
			openDone <- struct {
				s   *Server
				err error
			}{s, err}
		}()

		select {
		case <-enteredBeta:
		case res := <-openDone:
			t.Fatalf("ended before beta: %v", res.err)
		case <-time.After(20 * time.Second):
			close(releaseBeta)
			t.Fatal("no migration progress")
		}
		var first servicectl.StartupProgress
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			p, ok, err := servicectl.ReadStartupProgress(dataDir)
			if err == nil && ok && p.Project == "beta" && p.Migration != nil && p.Migration.Phase == servicectl.MigrationPhaseWriting {
				first = p
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if first.Project != "beta" || first.Migration == nil {
			close(releaseBeta)
			t.Fatalf("did not observe beta writing progress, got %+v", first)
		}
		testassert.Eq(t, first.Schema, 1, "schema")
		testassert.Eq(t, first.PID, os.Getpid(), "pid")
		testassert.Eq(t, first.Step, servicectl.StartupStepProjects, "step")
		testassert.Eq(t, first.ProjectIndex, 2, "project_index")
		testassert.Eq(t, first.ProjectTotal, 2, "project_total")
		testassert.True(t, first.Migration.FilesTotal > 0 && first.Migration.BytesTotal > 0, "totals: %+v", first.Migration)
		testassert.Eq(t, len(first.Migrated), 1, "migrated should contain alpha: %+v", first.Migrated)
		testassert.Eq(t, first.Migrated[0].Project, "alpha", "first migrated project")
		_, err := time.Parse(time.RFC3339Nano, first.StartedAt)
		testassert.NoErr(t, err, "started_at RFC3339Nano")
		firstUpd, err := time.Parse(time.RFC3339Nano, first.UpdatedAt)
		testassert.NoErr(t, err, "updated_at RFC3339Nano")

		refreshed := false
		deadline = time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			p, ok, err := servicectl.ReadStartupProgress(dataDir)
			if err == nil && ok {
				if upd, parseErr := time.Parse(time.RFC3339Nano, p.UpdatedAt); parseErr == nil && upd.After(firstUpd) {
					refreshed = true
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		close(releaseBeta)
		res := <-openDone
		testassert.NoErr(t, res.err)
		defer res.s.Close()
		testassert.True(t, refreshed, "updated_at must refresh periodically while writing")

		finalProg, ok, err := servicectl.ReadStartupProgress(dataDir)
		testassert.NoErr(t, err)
		testassert.True(t, ok, "startup progress file must not be deleted")
		testassert.Eq(t, finalProg.Step, servicectl.StartupStepReady, "final step")
		testassert.Eq(t, len(finalProg.Migrated), 2, "final migrated list: %+v", finalProg.Migrated)
		testassert.Eq(t, finalProg.Migrated[0].Project, "alpha", "first migrated")
		testassert.Eq(t, finalProg.Migrated[1].Project, "beta", "second migrated")
	})

	t.Run("failure writes failed before lock release", func(t *testing.T) {
		dataDir := FastTempDir(t)
		testassert.NoErr(t, os.WriteFile(filepath.Join(dataDir, "secret.json"), []byte(`{"secret":"bad"}`), 0o600))
		var stepBeforeUnlock string
		_, err := openMigrationFixture(Options{
			DataDir: dataDir,
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			beforeUnlock: func() {
				if p, ok, readErr := servicectl.ReadStartupProgress(dataDir); readErr == nil && ok {
					stepBeforeUnlock = p.Step
				}
			},
		})
		testassert.Err(t, err)
		testassert.Eq(t, stepBeforeUnlock, servicectl.StartupStepFailed, "failed step must be written before releasing server.lock")
	})

	t.Run("unacquired lock, offline maintain, and offline import do not write startup progress", func(t *testing.T) {
		dataDir := FastTempDir(t)
		seedLegacyV2BetaProject(t, dataDir, "legacy")

		_, err := maintainMigrationFixture(maintenanceOptions(dataDir), "legacy", true)
		testassert.NoErr(t, err)
		if _, found, err := servicectl.ReadStartupProgress(dataDir); err != nil || found {
			t.Fatalf("offline maintain must not write startup-progress.json: found=%v err=%v", found, err)
		}

		impOpts := maintenanceOptions(dataDir)
		impOpts.offlineImportProject = "legacy"
		sImp, err := openMigrationFixture(impOpts)
		testassert.NoErr(t, err)
		testassert.NoErr(t, sImp.Close())
		if _, found, err := servicectl.ReadStartupProgress(dataDir); err != nil || found {
			t.Fatalf("offline import Open must not write startup-progress.json: found=%v err=%v", found, err)
		}

		lockFile, err := fs.OpenLockFile(dataDir, filepath.Join(dataDir, servicectl.DataLockName))
		testassert.NoErr(t, err)
		defer lockFile.Close()
		lock, err := fs.LockExclusive(lockFile)
		testassert.NoErr(t, err)
		defer lock.Unlock()
		_, err = openMigrationFixture(maintenanceOptions(dataDir))
		testassert.ErrIs(t, err, ErrDataDirInUse, "expected ErrDataDirInUse")
		if _, found, err := servicectl.ReadStartupProgress(dataDir); err != nil || found {
			t.Fatalf("Open that failed to acquire lock must not write startup-progress.json: found=%v err=%v", found, err)
		}
	})

	t.Run("write failure logs WARN and Open still succeeds", func(t *testing.T) {
		dataDir := FastTempDir(t)
		var logBuf bytes.Buffer
		s, err := openMigrationFixture(Options{
			DataDir: dataDir,
			Logger:  slog.New(slog.NewJSONHandler(&logBuf, nil)),
			startupProgressWrite: func(string, string, string) error {
				return errors.New("injected progress write failure")
			},
		})
		testassert.NoErr(t, err)
		defer s.Close()
		testassert.Contains(t, logBuf.String(), `"level":"WARN"`)
		testassert.Contains(t, logBuf.String(), "injected progress write failure")
	})
}

func TestOfflineGCAndOfflineImportLegacyMessages(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	seedLegacyV2BetaProject(t, dataDir, "legacy")

	gc, err := OpenOfflineGC(dataDir, "2.0.0-test")
	testassert.NoErr(t, err)
	report, err := gc.Run(t.Context(), api.ServerGCRequest{DryRun: true, OlderThan: "168h", LogKeep: 64 * 1024 * 1024})
	testassert.NoErr(t, err)
	testassert.NoErr(t, gc.Close())
	testassert.Eq(t, len(report.Projects), 1, "gc project count")
	testassert.Eq(t, len(report.Projects[0].Errors), 1, "gc legacy error count")
	gcMsg := report.Projects[0].Errors[0]
	testassert.Contains(t, gcMsg, "start the online server to migrate it automatically")
	testassert.Contains(t, gcMsg, "kander server maintain --project legacy --maintenance")

	impOpts := maintenanceOptions(dataDir)
	impOpts.offlineImportProject = "legacy"
	_, impErr := openMigrationFixture(impOpts)
	testassert.Err(t, impErr)
	testassert.Contains(t, impErr.Error(), "start the online server to migrate it automatically")
	testassert.Contains(t, impErr.Error(), "kander server maintain --project legacy --maintenance")

	res, err := maintainMigrationFixture(maintenanceOptions(dataDir), "legacy", true)
	testassert.NoErr(t, err)
	testassert.Eq(t, res.ChangedTasks, 1, "offline maintain still migrates")
}

func TestAutoMigrationDeletesLegacyEventsAndIndexFiles(t *testing.T) {
	t.Parallel()
	seedLegacyLeftovers := func(t *testing.T, root string) []string {
		t.Helper()
		testassert.NoErr(t, os.MkdirAll(filepath.Join(root, "control"), 0o700))
		targets := []string{
			filepath.Join(root, "control", "events.jsonl"),
			filepath.Join(root, "index.sqlite"),
			filepath.Join(root, "index.sqlite-wal"),
			filepath.Join(root, "index.sqlite-shm"),
			filepath.Join(root, "index.sqlite-journal"),
		}
		for _, path := range targets {
			testassert.NoErr(t, os.WriteFile(path, []byte("legacy leftover"), 0o600))
		}
		return targets
	}

	t.Run("deleted after online auto-migration while keeping board.v2-legacy and other control files", func(t *testing.T) {
		dataDir := FastTempDir(t)
		info, taskID, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
		root := projectRoot(dataDir, "legacy")
		targets := seedLegacyLeftovers(t, root)

		s, endpoint := serveMigrationFixture(t, dataDir)
		defer s.Close()
		defer endpoint.Close()

		for _, path := range targets {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("legacy file %s must be removed after migration: %v", path, err)
			}
		}
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "board.v2-legacy"))))
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "control", "policy.json"))))
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "control", "policy-audit.jsonl"))))
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "control", "binding-audit.jsonl"))))
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "control", "residual-activation.json"))))
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "control", "imports", "snap1.json"))))

		conn, err := client.New(endpoint.URL, "cleanup-check")
		testassert.NoErr(t, err)
		got, err := conn.Project(info.ID).Show(t.Context(), taskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, got.TaskID, taskID, "show after cleanup")
	})

	t.Run("deleted on startup when meta already done, and failure logs WARN and retries on next startup", func(t *testing.T) {
		dataDir := FastTempDir(t)
		info, _, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
		_, err := maintainMigrationFixture(maintenanceOptions(dataDir), "legacy", true)
		testassert.NoErr(t, err)

		root := projectRoot(dataDir, "legacy")
		targets := seedLegacyLeftovers(t, root)

		var logBuf bytes.Buffer
		sFail, err := openMigrationFixture(Options{
			DataDir: dataDir,
			Logger:  slog.New(slog.NewJSONHandler(&logBuf, nil)),
			legacyCleanupRemove: func(root, path string) (bool, error) {
				return false, errors.New("injected unlink failure")
			},
		})
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(sFail.project(info.ID)), "project must still serve when legacy file removal fails")
		testassert.NoErr(t, sFail.Close())
		testassert.Contains(t, logBuf.String(), `"level":"WARN"`)
		testassert.Contains(t, logBuf.String(), "injected unlink failure")
		for _, path := range targets {
			testassert.NoErr(t, testassert.ErrOf(os.Stat(path)), "file should remain until retry")
		}

		sRetry, err := openMigrationFixture(maintenanceOptions(dataDir))
		testassert.NoErr(t, err)
		defer sRetry.Close()
		testassert.NoErr(t, testassert.ErrOf(sRetry.project(info.ID)))
		for _, path := range targets {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("legacy file %s must be removed on next startup: %v", path, err)
			}
		}
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "board.v2-legacy"))))
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "control", "policy.json"))))
	})
}

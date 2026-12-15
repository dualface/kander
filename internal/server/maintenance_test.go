package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
)

func maintenanceOptions(dir string) Options {
	return Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func seedLegacyV2BetaProject(t *testing.T, dataDir, name string) (api.Project, string, string) {
	t.Helper()
	info := api.Project{
		ID:        api.ProjectID(name),
		Name:      name,
		CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	}
	root := projectRoot(dataDir, name)
	boardDir := filepath.Join(root, "board")
	if err := board.InitStorage(boardDir); err != nil {
		t.Fatal(err)
	}
	taskPath, err := board.NewTask(boardDir, "chore", "legacy-migrated", "Legacy migrated task", "en", false)
	if err != nil {
		t.Fatal(err)
	}
	taskID := filepath.Base(taskPath)
	snap, err := board.ReadSnapshot(boardDir, taskID)
	if err != nil {
		t.Fatal(err)
	}
	report := "# Legacy report\nExact bytes: 日本語\n"
	if err := board.UpdateDocument(boardDir, taskID, board.UpdateOptions{Document: "report.md", Text: report, ExpectedRevision: snap.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := board.RecoverTransactions(boardDir); err != nil {
		t.Fatal(err)
	}

	serviceRoot := filepath.Join(boardDir, ".kander", "groups", serviceGroup)
	for _, sub := range []string{"claims", "group-claims", "start-orders", "receipts", "outbox"} {
		if err := os.MkdirAll(filepath.Join(serviceRoot, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	claim := claimRecord{
		TaskID:      taskID,
		ClientID:    "legacy-host",
		ExecutionID: "exec-legacy-1",
		Owner:       "codex",
		Generation:  2,
		Status:      api.ClaimReleased,
		RenewedAt:   now,
		ExpiresAt:   now.Add(time.Hour),
	}
	if err := writeJSON(root, filepath.Join("board", ".kander", "groups", serviceGroup, "claims", taskID+".json"), claim); err != nil {
		t.Fatal(err)
	}
	rec := receipt{
		Schema:    receiptSchema,
		Key:       "legacy-key-1",
		Operation: "put:" + taskID,
		Digest:    "abc",
		Status:    receiptDone,
		HTTP:      http.StatusOK,
		Body:      json.RawMessage(`{"ok":true}`),
		CreatedAt: now,
	}
	if err := writeJSON(root, filepath.Join("board", ".kander", "groups", serviceGroup, "receipts", "legacy-rec.json"), rec); err != nil {
		t.Fatal(err)
	}
	outboxEv := api.Event{
		At:          now,
		ProjectID:   info.ID,
		ProjectName: info.Name,
		Kind:        api.EventTaskChanged,
		Type:        api.EventTypeTaskCreated,
		SubjectKind: "task",
		SubjectID:   taskID,
		TaskID:      taskID,
		Source:      "api",
		Data:        json.RawMessage(`{"title":"Legacy migrated task"}`),
	}
	if err := writeJSON(root, filepath.Join("board", ".kander", "groups", serviceGroup, "outbox", "00000000000000000001-op1.json"), stagedOutboxBatch{
		Seq:    1,
		OpID:   "op1",
		Events: []api.Event{outboxEv},
	}); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(root, "control", "imports"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(root, filepath.Join("control", "residual-activation.json"), board.NewResidualActivation()); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(root, filepath.Join("control", "imports", "snap1.json"), importRecord{
		Snapshot:   "snap1",
		Source:     "/legacy/src",
		Files:      3,
		Tasks:      1,
		ImportedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	pol := api.ProjectPolicy{
		Epoch:     "ep-1",
		Revision:  1,
		Values:    policyValues("main-develop"),
		UpdatedAt: now,
		UpdatedBy: "user",
	}
	if err := writeJSON(root, filepath.Join("control", "policy.json"), pol); err != nil {
		t.Fatal(err)
	}
	auditLine, err := json.Marshal(policyAuditRecord{
		policyAuditWrite: policyAuditWrite{
			Attempt:   "att-1",
			Epoch:     "ep-1",
			Revision:  1,
			At:        now,
			UpdatedBy: "user",
			NewValues: pol.Values,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "control", "policy-audit.jsonl"), append(auditLine, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	bindLine, err := json.Marshal(bindingAudit{
		Attempt:   "bind-1",
		Revision:  1,
		At:        now,
		ClientID:  "legacy-host",
		NewRemote: "https://example.invalid/repo.git",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "control", "binding-audit.jsonl"), append(bindLine, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(root, filepath.Join("control", pendingControlEventsDir, "00000000000000000001-register.json"), pendingControlEvent{
		Seq:      1,
		OutboxID: info.ID + ":register:1",
		Check:    pendingCommitCheck{Kind: "register"},
		Event:    outboxEv,
	}); err != nil {
		t.Fatal(err)
	}

	var reg registry
	_, _ = readJSON(dataDir, "projects.json", &reg)
	reg.Projects = append(reg.Projects, info)
	if err := writeJSON(dataDir, "projects.json", reg); err != nil {
		t.Fatal(err)
	}
	return info, taskID, report
}

func TestV2BetaOfflineMigrationAndServerOpenIsolation(t *testing.T) {
	dataDir := t.TempDir()
	s0, err := Open(maintenanceOptions(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	healthyInfo, _, err := s0.register(api.RegisterProject{Name: "healthy"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s0.Close(); err != nil {
		t.Fatal(err)
	}

	legacyInfo, taskID, report := seedLegacyV2BetaProject(t, dataDir, "legacy")

	s1, err := Open(maintenanceOptions(dataDir))
	if err != nil {
		t.Fatalf("Server.Open should isolate unmigrated project, not fail whole server: %v", err)
	}
	if _, err := s1.project(healthyInfo.ID); err != nil {
		t.Fatalf("healthy project must remain available: %v", err)
	}
	if _, err := s1.project(legacyInfo.ID); !api.IsCode(err, api.CodeNotReady) {
		t.Fatalf("unmigrated project must be unavailable (not_ready), got %v", err)
	}
	s1.mu.Lock()
	u := s1.unopened[legacyInfo.ID]
	s1.mu.Unlock()
	if u == nil || !strings.Contains(u.err.Error(), "kander server maintain --project legacy --maintenance") {
		t.Fatalf("unopened error must name maintain command, got %+v", u)
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := Maintain(maintenanceOptions(dataDir), "legacy", false); err == nil {
		t.Fatal("maintain without --maintenance must fail")
	}

	res, err := Maintain(maintenanceOptions(dataDir), "legacy", true)
	if err != nil {
		t.Fatalf("maintain --maintenance: %v", err)
	}
	if res.Project.ID != legacyInfo.ID || res.ChangedTasks != 1 || res.Snapshot == "" {
		t.Fatalf("unexpected MaintenanceResult: %+v", res)
	}

	root := projectRoot(dataDir, "legacy")
	if _, err := os.Stat(filepath.Join(root, board.ProjectStoreFilename)); err != nil {
		t.Fatalf("project.sqlite missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "board.v2-legacy")); err != nil {
		t.Fatalf("board.v2-legacy backup must be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "board")); !os.IsNotExist(err) {
		t.Fatalf("legacy board dir should be renamed away: %v", err)
	}

	err = board.WithReadOnlySnapshot(filepath.Join(root, board.ProjectStoreFilename), func(r *board.ReadTx) error {
		doc, found, err := r.ReadDocument(taskID, "report.md")
		if err != nil || !found || string(doc) != report {
			t.Fatalf("migrated report.md mismatch: found=%t err=%v got=%q", found, err, doc)
		}
		if _, found, err := r.GetClaim(taskID); err != nil || !found {
			t.Fatalf("migrated claim missing: found=%t err=%v", found, err)
		}
		if receipts, err := r.ListReceipts(); err != nil || len(receipts) != 1 {
			t.Fatalf("migrated receipts = %d, err = %v", len(receipts), err)
		}
		if _, found, err := r.GetImportRecord("snap1"); err != nil || !found {
			t.Fatalf("migrated import record missing: found=%t err=%v", found, err)
		}
		if pol, found, err := r.GetPolicy(); err != nil || !found || pol.Epoch != "ep-1" {
			t.Fatalf("migrated policy = %+v found=%t err=%v", pol, found, err)
		}
		if audits, err := r.ListPolicyAudit(); err != nil || len(audits) != 1 {
			t.Fatalf("migrated policy audit = %d err=%v", len(audits), err)
		}
		if binds, err := r.ListBindingAudit(); err != nil || len(binds) != 1 {
			t.Fatalf("migrated binding audit = %d err=%v", len(binds), err)
		}
		if meta, found, err := r.GetMeta("residual_activation"); err != nil || !found || meta == "" {
			t.Fatalf("migrated residual_activation missing: found=%t err=%v", found, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	reopened, endpoint := openTest(t, dataDir, nil)
	defer reopened.Close()
	defer endpoint.Close()
	conn, err := client.New(endpoint.URL, "post-migration")
	if err != nil {
		t.Fatal(err)
	}
	got, err := conn.Project(legacyInfo.ID).Show(t.Context(), taskID)
	if err != nil || got.TaskID != taskID {
		t.Fatalf("migrated task show: %+v err=%v", got, err)
	}
}

func TestV2BetaMigrationRefusesUnfinishedPendingAndImportPending(t *testing.T) {
	t.Run("pending board operation", func(t *testing.T) {
		dataDir := t.TempDir()
		seedLegacyV2BetaProject(t, dataDir, "legacy")
		pendingFile := filepath.Join(projectRoot(dataDir, "legacy"), "board", ".kander", "operations", "pending", "op-unfinished.json")
		if err := os.MkdirAll(filepath.Dir(pendingFile), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pendingFile, []byte(`{"id":"op-unfinished","phase":"prepared"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Maintain(maintenanceOptions(dataDir), "legacy", true); err == nil {
			t.Fatal("expected migration refusal for pending board operation")
		}
		if _, err := os.Stat(filepath.Join(projectRoot(dataDir, "legacy"), board.ProjectStoreFilename)); !os.IsNotExist(err) {
			t.Fatalf("failed migration must not publish project.sqlite: %v", err)
		}
	})

	t.Run("control import-pending", func(t *testing.T) {
		dataDir := t.TempDir()
		seedLegacyV2BetaProject(t, dataDir, "legacy")
		if err := writeJSON(projectRoot(dataDir, "legacy"), filepath.Join("control", "import-pending.json"), map[string]any{"schema": 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := Maintain(maintenanceOptions(dataDir), "legacy", true); err == nil {
			t.Fatal("expected migration refusal for control/import-pending.json")
		}
	})
}

func TestMaintainCommandUsesTheOfflineProducerAndReleasesItsLock(t *testing.T) {
	dataDir := t.TempDir()
	legacyInfo, _, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = write
	code := commandtest.Run(NewMaintainCommand(), "--data", dataDir, "--project", "legacy", "--maintenance")
	os.Stdout = previous
	_ = write.Close()
	raw, err := io.ReadAll(read)
	_ = read.Close()
	if err != nil {
		t.Fatal(err)
	}
	var result MaintenanceResult
	if err := json.Unmarshal(raw, &result); err != nil || code != 0 || result.ChangedTasks != 1 || result.Project.ID != legacyInfo.ID {
		t.Fatalf("maintenance command: %s code=%d err=%v", raw, code, err)
	}
	service, err := Open(maintenanceOptions(dataDir))
	if err != nil {
		t.Fatal("maintenance kept the server data lock: ", err)
	}
	defer service.Close()
}

func TestOfflineMaintenanceInstanceNeverEnablesDomainRequests(t *testing.T) {
	dataDir := t.TempDir()
	legacyInfo, _, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
	options := maintenanceOptions(dataDir)
	options.maintenance = &maintenanceRequest{Project: "legacy", Acknowledged: true}
	service, err := Open(options)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if service.ready.Load() {
		t.Fatal("offline maintenance became a serving instance")
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+legacyInfo.ID+"/tasks", nil)
	request.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	response := httptest.NewRecorder()
	service.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("offline domain read was served: %d %s", response.Code, response.Body.String())
	}
}

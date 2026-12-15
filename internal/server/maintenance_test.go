package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

func TestV2BetaMigrationSingleFileSmallCardPreservesSizeAndCompletesWithSummary(t *testing.T) {
	dataDir := t.TempDir()
	legacyInfo, _, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
	boardDir := filepath.Join(projectRoot(dataDir, "legacy"), "board")
	smallTarget, err := board.NewTask(boardDir, "chore", "legacy-small", "Legacy small single-file task", "en", false)
	if err != nil {
		t.Fatal(err)
	}
	smallID := filepath.Base(smallTarget)
	snap, err := board.ReadSnapshot(boardDir, smallID)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(snap.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	text = strings.Replace(text, "## SUMMARY\n", "## SUMMARY\n\nCompleted using SUMMARY without report.md.\n", 1)
	if err := board.UpdateDocument(boardDir, smallID, board.UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: snap.Revision}); err != nil {
		t.Fatal(err)
	}
	for _, st := range []string{"todo", "working"} {
		view, err := board.LoadBoard(boardDir)
		if err != nil {
			t.Fatal(err)
		}
		entry, err := board.Locate(view, smallID)
		if err != nil {
			t.Fatal(err)
		}
		opts := board.MoveOptions{}
		if st == "working" {
			opts.Owner = "codex"
		}
		if _, err := board.MoveWithOptions(entry, boardDir, st, opts); err != nil {
			t.Fatal(err)
		}
	}
	snap, err = board.ReadSnapshot(boardDir, smallID)
	if err != nil {
		t.Fatal(err)
	}
	legacyNoSize := strings.Replace(snap.Text, "- SIZE: small\n", "", 1)
	if strings.Contains(legacyNoSize, "- SIZE:") {
		t.Fatalf("failed to strip SIZE line from legacy fixture:\n%s", legacyNoSize)
	}
	if err := os.RemoveAll(filepath.Join(boardDir, "working", smallID)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(boardDir, "working", smallID+".md"), []byte(legacyNoSize), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := Maintain(maintenanceOptions(dataDir), "legacy", true)
	if err != nil {
		t.Fatalf("maintain --maintenance: %v", err)
	}
	if res.ChangedTasks != 2 {
		t.Fatalf("ChangedTasks = %d, want 2", res.ChangedTasks)
	}

	dbPath := filepath.Join(projectRoot(dataDir, "legacy"), board.ProjectStoreFilename)
	if err := board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
		snap, err := r.Snapshot(smallID)
		if err != nil {
			return err
		}
		if snap.Entry.Kind != "small" {
			t.Fatalf("migrated single-file card Kind = %q, want small: %+v", snap.Entry.Kind, snap.Entry)
		}
		if !strings.Contains(snap.Text, "SIZE: small") {
			t.Fatalf("migrated single-file spec missing SIZE: small:\n%s", snap.Text)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	reopened, endpoint := openTest(t, dataDir, nil)
	defer reopened.Close()
	defer endpoint.Close()
	conn, err := client.New(endpoint.URL, "small-check")
	if err != nil {
		t.Fatal(err)
	}
	proj := conn.Project(legacyInfo.ID)
	grant, err := proj.Takeover(t.Context(), "", smallID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "small-check", ExecutionID: "exec-small", Owner: "codex", Decision: "user:migration",
	})
	if err != nil {
		t.Fatalf("takeover migrated single-file small card: %v", err)
	}
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	cwd := t.TempDir()
	plan := map[string]any{
		"schema": 1, "sealed": true, "plan_id": "plan-" + smallID, "policy_revision": 1,
		"author": "codex", "basis": "small card completion test", "cwd": cwd, "report_language": "en",
		"task_ids": []string{smallID},
		"batches": []map[string]any{{
			"batch_id": "batch-" + smallID, "task_ids": []string{smallID},
			"base": "N/A", "target_commit": "N/A",
			"requirements": map[string]string{"PMQA": "N/A: test", "Security": "N/A: test"},
		}},
	}
	if _, err := proj.ReviewPlan(t.Context(), "", plan, &proof); err != nil {
		t.Fatal(err)
	}
	aggRaw, err := proj.ReviewAggregate(t.Context(), "", "batch-"+smallID, &proof)
	if err != nil {
		t.Fatal(err)
	}
	var view board.ReviewBatchView
	if err := json.Unmarshal(aggRaw, &view); err != nil {
		t.Fatal(err)
	}
	closeReq := board.ReviewCloseRequest{
		BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "codex",
		Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{},
		Opinions: []board.ReviewOpinion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, closeReq)
	if err != nil {
		t.Fatal(err)
	}
	evidence := board.ReviewGitEvidence{
		CWD: cwd, Head: "N/A", NotApplicable: "test", VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges,
	}
	if _, err := proj.ReviewClose(t.Context(), "", map[string]any{"request": closeReq, "evidence": evidence}, &proof); err != nil {
		t.Fatal(err)
	}
	if _, err := proj.RecordResiduals(t.Context(), "", smallID, api.ResidualRecord{None: true, RecordedBy: "codex"}, &proof); err != nil {
		t.Fatal(err)
	}
	moved, err := proj.Move(t.Context(), "", smallID, api.Move{State: "done", Result: "completed"}, &proof)
	if err != nil {
		t.Fatalf("completing migrated single-file small card with SUMMARY must succeed without report.md: %v", err)
	}
	if moved.State != "done" || !strings.Contains(moved.Text, "SIZE: small") {
		t.Fatalf("moved card = %+v, want state=done with SIZE: small", moved)
	}
}

func TestV2BetaMigrationResumesInterruptedBackup(t *testing.T) {
	dataDir := t.TempDir()
	legacyInfo, taskID, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
	opts := maintenanceOptions(dataDir)
	opts.migrationFault = func(step string) error {
		if step == "before-backup-rename" {
			return errors.New("simulated crash before backup rename")
		}
		return nil
	}
	if _, err := Maintain(opts, "legacy", true); err == nil || !strings.Contains(err.Error(), "simulated crash before backup rename") {
		t.Fatalf("expected simulated crash error, got %v", err)
	}

	root := projectRoot(dataDir, "legacy")
	dbPath := filepath.Join(root, board.ProjectStoreFilename)
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("project.sqlite should exist after partial migration: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "board")); err != nil {
		t.Fatalf("legacy board dir should still exist before backup rename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "board.v2-legacy")); !os.IsNotExist(err) {
		t.Fatalf("board.v2-legacy should not exist yet: %v", err)
	}
	if err := board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
		state, found, err := r.GetMeta(v2BetaMigrationMetaKey)
		if err != nil || !found || state != v2BetaMigrationPendingBackup {
			t.Fatalf("migration state = %q found=%t err=%v, want %q", state, found, err, v2BetaMigrationPendingBackup)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	s1, err := Open(maintenanceOptions(dataDir))
	if err != nil {
		t.Fatalf("Server.Open must isolate pending-backup project: %v", err)
	}
	_, openErr := s1.project(legacyInfo.ID)
	if !api.IsCode(openErr, api.CodeNotReady) || !strings.Contains(openErr.Error(), "kander server maintain --project legacy --maintenance") {
		_ = s1.Close()
		t.Fatalf("pending-backup project must fail closed with maintain command, got %v", openErr)
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}

	res, err := Maintain(maintenanceOptions(dataDir), "legacy", true)
	if err != nil {
		t.Fatalf("resuming maintain --maintenance must succeed: %v", err)
	}
	if res.Project.ID != legacyInfo.ID || res.ChangedTasks != 0 || res.Snapshot == "" {
		t.Fatalf("resumed MaintenanceResult = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "board.v2-legacy")); err != nil {
		t.Fatalf("board.v2-legacy must exist after resumed migration: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "board")); !os.IsNotExist(err) {
		t.Fatalf("legacy board dir must be moved aside after resumed migration: %v", err)
	}
	if err := board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
		state, found, err := r.GetMeta(v2BetaMigrationMetaKey)
		if err != nil || !found || state != v2BetaMigrationDone {
			t.Fatalf("migration state = %q found=%t err=%v, want %q", state, found, err, v2BetaMigrationDone)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	reopened, endpoint := openTest(t, dataDir, nil)
	defer reopened.Close()
	defer endpoint.Close()
	conn, err := client.New(endpoint.URL, "post-resume")
	if err != nil {
		t.Fatal(err)
	}
	got, err := conn.Project(legacyInfo.ID).Show(t.Context(), taskID)
	if err != nil || got.TaskID != taskID {
		t.Fatalf("post-resume show: %+v err=%v", got, err)
	}
}

func TestLegacyProjectHTTPNotReadyIncludesMaintainCommand(t *testing.T) {
	dataDir := t.TempDir()
	legacyInfo, _, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
	s, endpoint := openTest(t, dataDir, nil)
	defer s.Close()
	defer endpoint.Close()

	conn, err := client.New(endpoint.URL, "http-caller")
	if err != nil {
		t.Fatal(err)
	}
	wantCmd := "kander server maintain --project legacy --maintenance"
	if _, err := conn.Project(legacyInfo.ID).List(t.Context(), ""); !api.IsCode(err, api.CodeNotReady) || !strings.Contains(err.Error(), wantCmd) {
		t.Fatalf("HTTP list on legacy project = %v, want not_ready with %q", err, wantCmd)
	}
	if _, err := conn.Register(t.Context(), "legacy", ""); !api.IsCode(err, api.CodeNotReady) || !strings.Contains(err.Error(), wantCmd) {
		t.Fatalf("HTTP register on legacy project = %v, want not_ready with %q", err, wantCmd)
	}
	if _, err := conn.ProjectByName(t.Context(), "legacy"); !api.IsCode(err, api.CodeNotReady) || !strings.Contains(err.Error(), wantCmd) {
		t.Fatalf("HTTP project lookup on legacy project = %v, want not_ready with %q", err, wantCmd)
	}
}

func TestConcurrentCloseWithTaskAccessAndCheck(t *testing.T) {
	s, endpoint := openTest(t, t.TempDir(), nil)
	defer endpoint.Close()
	info, _, err := s.register(api.RegisterProject{Name: "race-demo"})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := client.New(endpoint.URL, "race-client")
	if err != nil {
		t.Fatal(err)
	}
	created, err := conn.Project(info.ID).NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "race-task", Title: "Race task"})
	if err != nil {
		t.Fatal(err)
	}

	p, err := s.project(info.ID)
	if err != nil {
		t.Fatal(err)
	}

	type closeReadKey struct{}
	type checkResp struct {
		code int
		body string
	}
	waitCtx, cancelWait := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelWait()

	accessInTx := make(chan struct{})
	checkInTx := make(chan struct{})
	closingStore := make(chan struct{})
	releaseReads := make(chan struct{})
	var accessOnce, checkOnce, closeOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseReads) }) }
	var stopRacers atomic.Bool
	var wg sync.WaitGroup
	defer wg.Wait()
	defer stopRacers.Store(true)
	defer release()

	p.storeMu.Lock()
	p.readTxHook = func(ctx context.Context) {
		switch ctx.Value(closeReadKey{}) {
		case "access":
			accessOnce.Do(func() { close(accessInTx) })
		case "check":
			checkOnce.Do(func() { close(checkInTx) })
		default:
			return
		}
		select {
		case <-releaseReads:
		case <-waitCtx.Done():
		}
	}
	p.storeMu.Unlock()

	p.mu.Lock()
	p.closeStoreHook = func() {
		closeOnce.Do(func() { close(closingStore) })
	}
	p.mu.Unlock()

	callCheck := func(ctx context.Context) checkResp {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/"+info.ID+"/check", strings.NewReader(`{}`)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return checkResp{code: rec.Code, body: rec.Body.String()}
	}
	verifyCheckOK := func(resp checkResp) error {
		if resp.code != http.StatusOK {
			return fmt.Errorf("status=%d body=%q", resp.code, resp.body)
		}
		var res api.CheckResult
		if err := json.Unmarshal([]byte(resp.body), &res); err != nil {
			return fmt.Errorf("invalid JSON body=%q: %w", resp.body, err)
		}
		if res.Code != 0 {
			return fmt.Errorf("check code=%d output=%q diagnostics=%v", res.Code, res.Output, res.Diagnostics)
		}
		return nil
	}

	accessDone := make(chan error, 1)
	wg.Go(func() {
		_, err := s.TaskAccess(context.WithValue(waitCtx, closeReadKey{}, "access"), info.ID, created.TaskID)
		accessDone <- err
	})
	checkDone := make(chan checkResp, 1)
	wg.Go(func() {
		checkDone <- callCheck(context.WithValue(waitCtx, closeReadKey{}, "check"))
	})

	select {
	case <-accessInTx:
	case err := <-accessDone:
		t.Fatalf("TaskAccess returned before entering SQLite readTx: err=%v", err)
	case <-waitCtx.Done():
		t.Fatalf("timed out waiting for TaskAccess to enter SQLite readTx")
	}
	select {
	case <-checkInTx:
	case resp := <-checkDone:
		t.Fatalf("POST /check returned before entering SQLite readTx: status=%d body=%q", resp.code, resp.body)
	case <-waitCtx.Done():
		t.Fatalf("timed out waiting for POST /check to enter SQLite readTx")
	}

	racerErrs := make(chan string, 16)
	recordRacerErr := func(msg string) {
		select {
		case racerErrs <- msg:
		default:
		}
	}
	wg.Go(func() {
		for !stopRacers.Load() && waitCtx.Err() == nil {
			if _, err := s.TaskAccess(waitCtx, info.ID, created.TaskID); err != nil && !api.IsCode(err, api.CodeNotReady) {
				recordRacerErr(fmt.Sprintf("concurrent TaskAccess error: %v", err))
				return
			}
		}
	})
	wg.Go(func() {
		for !stopRacers.Load() && waitCtx.Err() == nil {
			resp := callCheck(waitCtx)
			if resp.code == http.StatusServiceUnavailable {
				continue
			}
			if err := verifyCheckOK(resp); err != nil {
				recordRacerErr(fmt.Sprintf("concurrent POST /check unexpected response: %v", err))
				return
			}
		}
	})

	closeDone := make(chan error, 1)
	wg.Go(func() {
		closeDone <- s.Close()
	})

	select {
	case <-closingStore:
	case err := <-closeDone:
		t.Fatalf("Server.Close returned before reaching project store close boundary: %v", err)
	case <-waitCtx.Done():
		t.Fatalf("timed out waiting for Server.Close to reach project store close boundary")
	}
	select {
	case err := <-closeDone:
		t.Fatalf("Server.Close completed while SQLite readTx was still held: %v", err)
	default:
	}

	release()

	select {
	case err := <-accessDone:
		if err != nil {
			t.Fatalf("paused in-flight TaskAccess failed during close: %v", err)
		}
	case <-waitCtx.Done():
		t.Fatalf("timed out waiting for paused TaskAccess to finish after release")
	}
	select {
	case resp := <-checkDone:
		if err := verifyCheckOK(resp); err != nil {
			t.Fatalf("paused in-flight POST /check failed during close: %v", err)
		}
	case <-waitCtx.Done():
		t.Fatalf("timed out waiting for paused POST /check to finish after release")
	}
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Server.Close failed under concurrent TaskAccess/check: %v", err)
		}
	case <-waitCtx.Done():
		t.Fatalf("timed out waiting for Server.Close to finish after releasing reads")
	}

	stopRacers.Store(true)
	wg.Wait()
	select {
	case msg := <-racerErrs:
		t.Fatal(msg)
	default:
	}

	if _, err := s.TaskAccess(t.Context(), info.ID, created.TaskID); !api.IsCode(err, api.CodeNotReady) {
		t.Fatalf("post-close TaskAccess = %v, want code %s", err, api.CodeNotReady)
	}
	if resp := callCheck(t.Context()); resp.code != http.StatusServiceUnavailable {
		t.Fatalf("post-close POST /check status=%d body=%q, want %d", resp.code, resp.body, http.StatusServiceUnavailable)
	}
}

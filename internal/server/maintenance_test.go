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
	"github.com/dualface/kander/v2/internal/testassert"
)

func maintenanceOptions(dir string) Options {
	return Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func seedLegacyV2BetaProject(t *testing.T, dataDir, name string) (api.Project, string, string) {
	t.Helper()
	info := api.Project{ID: api.ProjectID(name), Name: name, CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}

	root := projectRoot(dataDir, name)
	boardDir := filepath.Join(root, "board")
	var taskID string
	report := "# Legacy report\nExact bytes: 日本語\n"
	v1WithStore(t, boardDir, func(tx *board.Tx) error {
		s, err := tx.NewTask(board.NewTaskInput{Kind: "chore", Slug: "legacy-migrated", Title: "Legacy migrated task", Language: "en"})
		if err != nil {
			return err
		}
		taskID = s.Entry.TaskID
		return tx.UpdateDocumentFull(taskID, board.UpdateOptions{Document: "report.md", Text: report, ExpectedRevision: s.Revision})
	})

	serviceRoot := filepath.Join(boardDir, ".kander", "groups", serviceGroup)
	for _, sub := range []string{"claims", "group-claims", "start-orders", "receipts", "outbox"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(serviceRoot, sub), 0o700))
	}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	claim := claimRecord{TaskID: taskID, ClientID: "legacy-host", ExecutionID: "exec-legacy-1", Owner: "codex", Generation: 2, Status: api.ClaimReleased, RenewedAt: now, ExpiresAt: now.Add(time.Hour)}
	testassert.NoErr(t, writeJSON(root, filepath.Join("board", ".kander", "groups", serviceGroup, "claims", taskID+".json"), claim))

	rec := receipt{Schema: receiptSchema, Key: "legacy-key-1", Operation: "put:" + taskID, Digest: "abc", Status: receiptDone, HTTP: http.StatusOK, Body: json.RawMessage(`{"ok":true}`), CreatedAt: now}
	testassert.NoErr(t, writeJSON(root, filepath.Join("board", ".kander", "groups", serviceGroup, "receipts", "legacy-rec.json"), rec))

	outboxEv := api.Event{At: now, ProjectID: info.ID, ProjectName: info.Name, Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, SubjectKind: "task", SubjectID: taskID, TaskID: taskID, Source: "api", Data: json.RawMessage(`{"title":"Legacy migrated task"}`)}
	testassert.NoErr(t, writeJSON(root, filepath.Join("board", ".kander", "groups", serviceGroup, "outbox", "00000000000000000001-op1.json"), stagedOutboxBatch{Seq: 1, OpID: "op1", Events: []api.Event{outboxEv}}))
	testassert.NoErr(t, os.MkdirAll(filepath.Join(root, "control", "imports"), 0o700))
	testassert.NoErr(t, writeJSON(root, filepath.Join("control", "residual-activation.json"), board.NewResidualActivation()))
	testassert.NoErr(t, writeJSON(root, filepath.Join("control", "imports", "snap1.json"), importRecord{Snapshot: "snap1", Source: "/legacy/src", Files: 3, Tasks: 1, ImportedAt: now}))

	pol := api.ProjectPolicy{Epoch: "ep-1", Revision: 1, Values: policyValues("main-develop"), UpdatedAt: now, UpdatedBy: "user"}
	testassert.NoErr(t, writeJSON(root, filepath.Join("control", "policy.json"), pol))

	auditLine, err := json.Marshal(policyAuditRecord{policyAuditWrite: policyAuditWrite{Attempt: "att-1", Epoch: "ep-1", Revision: 1, At: now, UpdatedBy: "user", NewValues: pol.Values}})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "control", "policy-audit.jsonl"), append(auditLine, '\n'), 0o600))

	bindLine, err := json.Marshal(bindingAudit{Attempt: "bind-1", Revision: 1, At: now, ClientID: "legacy-host", NewRemote: "https://example.invalid/repo.git"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "control", "binding-audit.jsonl"), append(bindLine, '\n'), 0o600))
	testassert.NoErr(t, writeJSON(root, filepath.Join("control", pendingControlEventsDir, "00000000000000000001-register.json"), pendingControlEvent{Seq: 1, OutboxID: info.ID + ":register:1", Check: pendingCommitCheck{Kind: "register"}, Event: outboxEv}))

	reg, _, regErr := readRegistryState(dataDir)
	testassert.NoErr(t, regErr)
	reg.Projects = append(reg.Projects, registryProjectFrom(info, api.ProjectDirName(info.Name)))
	testassert.NoErr(t, writeJSON(dataDir, "projects.json", reg))

	return info, taskID, report
}

func openMigrationFixture(opts Options) (*Server, error) {
	return openWithRegistry(opts, func(s *Server) (registry, error) {
		reg, _, err := readRegistryState(s.data)
		return reg, err
	})
}

func maintainMigrationFixture(opts Options, project string, ack bool) (MaintenanceResult, error) {
	opts.maintenance = &maintenanceRequest{Project: project, Acknowledged: ack}
	s, err := openMigrationFixture(opts)
	if err != nil {
		return MaintenanceResult{}, err
	}
	return s.finishMaintenance(project)
}

func TestV2BetaOfflineMigrationAndServerOpenIsolation(t *testing.T) {
	t.Parallel()
	t.Run("online auto-migration", func(t *testing.T) {
		dataDir := FastTempDir(t)
		s0, err := openMigrationFixture(maintenanceOptions(dataDir))
		testassert.NoErr(t, err)
		healthyInfo, _, err := s0.register(api.RegisterProject{Name: "healthy"})
		testassert.NoErr(t, err)
		testassert.NoErr(t, s0.Close())

		legacyInfo, taskID, report := seedLegacyV2BetaProject(t, dataDir, "legacy")

		s1, endpoint := serveMigrationFixture(t, dataDir)
		defer s1.Close()
		defer endpoint.Close()

		testassert.NoErr(t, testassert.ErrOf(s1.project(healthyInfo.ID)), "healthy project must remain available")
		testassert.NoErr(t, testassert.ErrOf(s1.project(legacyInfo.ID)), "legacy project must auto-migrate on online open")

		conn, err := client.New(endpoint.URL, "post-auto-migration")
		testassert.NoErr(t, err)
		got, err := conn.Project(legacyInfo.ID).Show(t.Context(), taskID)
		testassert.False(t, err != nil || got.TaskID != taskID, "migrated task show: %+v err=%v", got, err)
		doc, err := conn.Project(legacyInfo.ID).Document(t.Context(), taskID, "report.md")
		testassert.False(t, err != nil || doc.Text != report, "migrated report.md mismatch: %+v err=%v", doc, err)

		root := projectRoot(dataDir, "legacy")
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, board.ProjectStoreFilename))), "project.sqlite missing")
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "board.v2-legacy"))), "board.v2-legacy backup must be preserved")
		if _, err := os.Stat(filepath.Join(root, "board")); !os.IsNotExist(err) {
			t.Fatalf("legacy board dir should be renamed away: %v", err)
		}
	})

	t.Run("offline maintain", func(t *testing.T) {
		dataDir := FastTempDir(t)
		legacyInfo, taskID, report := seedLegacyV2BetaProject(t, dataDir, "legacy")
		testassert.Err(t, testassert.ErrOf(maintainMigrationFixture(maintenanceOptions(dataDir), "legacy", false)), "maintain without --maintenance must fail")

		res, err := maintainMigrationFixture(maintenanceOptions(dataDir), "legacy", true)
		testassert.NoErr(t, err, "maintain --maintenance")
		testassert.False(t, res.Project.ID != legacyInfo.ID || res.ChangedTasks != 1 || res.Snapshot == "", "unexpected MaintenanceResult: %+v", res)

		root := projectRoot(dataDir, "legacy")
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, board.ProjectStoreFilename))), "project.sqlite missing")
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "board.v2-legacy"))), "board.v2-legacy backup must be preserved")

		if _, err := os.Stat(filepath.Join(root, "board")); !os.IsNotExist(err) {
			t.Fatalf("legacy board dir should be renamed away: %v", err)
		}

		err = board.WithReadOnlySnapshot(filepath.Join(root, board.ProjectStoreFilename), func(r *board.ReadTx) error {
			doc, found, err := r.ReadDocument(taskID, "report.md")
			testassert.False(t, err != nil || !found || string(doc) != report, "migrated report.md mismatch: found=%t err=%v got=%q", found, err, doc)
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
		testassert.NoErr(t, err)
	})
}

func TestV2BetaMigrationRefusesUnfinishedPendingAndImportPending(t *testing.T) {
	t.Parallel()
	t.Run("pending board operation", func(t *testing.T) {
		dataDir := FastTempDir(t)
		legacyInfo, _, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
		pendingFile := filepath.Join(projectRoot(dataDir, "legacy"), "board", ".kander", "operations", "pending", "op-unfinished.json")
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(pendingFile), 0o700))
		testassert.NoErr(t, os.WriteFile(pendingFile, []byte(`{"id":"op-unfinished","phase":"prepared"}`), 0o600))
		testassert.Err(t, testassert.ErrOf(maintainMigrationFixture(maintenanceOptions(dataDir), "legacy", true)), "expected migration refusal for pending board operation")

		if _, err := os.Stat(filepath.Join(projectRoot(dataDir, "legacy"), board.ProjectStoreFilename)); !os.IsNotExist(err) {
			t.Fatalf("failed migration must not publish project.sqlite: %v", err)
		}

		s, err := openMigrationFixture(maintenanceOptions(dataDir))
		testassert.NoErr(t, err)
		defer s.Close()
		_, openErr := s.project(legacyInfo.ID)
		if !api.IsCode(openErr, api.CodeNotReady) || !strings.Contains(openErr.Error(), "server log") || strings.Contains(openErr.Error(), "kander server maintain") {
			t.Fatalf("online open error = %v, want not_ready pointing to server log without maintain", openErr)
		}
		if _, err := os.Stat(filepath.Join(projectRoot(dataDir, "legacy"), board.ProjectStoreFilename)); !os.IsNotExist(err) {
			t.Fatalf("failed online migration must not publish project.sqlite: %v", err)
		}
	})

	t.Run("control import-pending", func(t *testing.T) {
		dataDir := FastTempDir(t)
		legacyInfo, _, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
		testassert.NoErr(t, writeJSON(projectRoot(dataDir, "legacy"), filepath.Join("control", "import-pending.json"), map[string]any{"schema": 1}))
		testassert.Err(t, testassert.ErrOf(maintainMigrationFixture(maintenanceOptions(dataDir), "legacy", true)), "expected migration refusal for control/import-pending.json")

		s, err := openMigrationFixture(maintenanceOptions(dataDir))
		testassert.NoErr(t, err)
		defer s.Close()
		_, openErr := s.project(legacyInfo.ID)
		if !api.IsCode(openErr, api.CodeNotReady) || !strings.Contains(openErr.Error(), "server log") || strings.Contains(openErr.Error(), "kander server maintain") {
			t.Fatalf("online open error = %v, want not_ready pointing to server log without maintain", openErr)
		}
		if _, err := os.Stat(filepath.Join(projectRoot(dataDir, "legacy"), board.ProjectStoreFilename)); !os.IsNotExist(err) {
			t.Fatalf("failed online migration must not publish project.sqlite: %v", err)
		}
	})
}

func TestMaintainCommandUsesTheOfflineProducerAndReleasesItsLock(t *testing.T) {
	dataDir := FastTempDir(t)
	service0, err := Open(maintenanceOptions(dataDir))
	testassert.NoErr(t, err)
	legacyInfo := registerName(t, service0, "legacy")
	testassert.NoErr(t, service0.Close())
	read, write, err := os.Pipe()
	testassert.NoErr(t, err)

	previous := os.Stdout
	os.Stdout = write
	code := commandtest.Run(NewMaintainCommand(), "--data", dataDir, "--project", "legacy", "--maintenance")
	os.Stdout = previous
	_ = write.Close()
	raw, err := io.ReadAll(read)
	_ = read.Close()
	testassert.NoErr(t, err)

	var result MaintenanceResult
	if err := json.Unmarshal(raw, &result); err != nil || code != 0 || result.ChangedTasks != 0 || result.Project.ID != legacyInfo.ID {
		t.Fatalf("maintenance command: %s code=%d err=%v", raw, code, err)
	}
	service, err := Open(maintenanceOptions(dataDir))
	if err != nil {
		t.Fatal("maintenance kept the server data lock: ", err)
	}
	defer service.Close()
}

func TestOfflineMaintenanceInstanceNeverEnablesDomainRequests(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	legacyInfo, _, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
	options := maintenanceOptions(dataDir)
	options.maintenance = &maintenanceRequest{Project: "legacy", Acknowledged: true}
	service, err := openMigrationFixture(options)
	testassert.NoErr(t, err)

	defer service.Close()
	testassert.False(t, service.ready.Load(), "offline maintenance became a serving instance")

	request := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+legacyInfo.ID+"/tasks", nil)
	request.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	response := httptest.NewRecorder()
	service.Handler().ServeHTTP(response, request)
	testassert.Eq(t, response.Code, http.StatusServiceUnavailable, "offline domain read was served: %d %s", response.Code, response.Body.String())
}

func TestV2BetaMigrationSingleFileSmallCardPreservesSizeAndCompletesWithSummary(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	legacyInfo, _, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
	boardDir := filepath.Join(projectRoot(dataDir, "legacy"), "board")
	var smallID, workingSpec string
	v1WithStore(t, boardDir, func(tx *board.Tx) error {
		s, err := tx.NewTask(board.NewTaskInput{Kind: "chore", Slug: "legacy-small", Title: "Legacy small single-file task", Language: "en"})
		if err != nil {
			return err
		}
		smallID = s.Entry.TaskID
		text := strings.ReplaceAll(s.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
		text = strings.Replace(text, "## SUMMARY\n", "## SUMMARY\n\nCompleted using SUMMARY without report.md.\n", 1)
		if err := tx.UpdateDocumentFull(smallID, board.UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(smallID, "todo", board.MoveOptions{}); err != nil {
			return err
		}
		moved, err := tx.MoveTask(smallID, "working", board.MoveOptions{Owner: "codex"})
		if err != nil {
			return err
		}
		workingSpec = moved.Text
		return nil
	})
	legacyNoSize := strings.Replace(workingSpec, "- SIZE: small\n", "", 1)
	testassert.NotContains(t, legacyNoSize, "- SIZE:", "failed to strip SIZE line from legacy fixture:\n%s", legacyNoSize)
	testassert.NoErr(t, os.RemoveAll(filepath.Join(boardDir, "working", smallID)))
	testassert.NoErr(t, os.WriteFile(filepath.Join(boardDir, "working", smallID+".md"), []byte(legacyNoSize), 0o600))

	res, err := maintainMigrationFixture(maintenanceOptions(dataDir), "legacy", true)
	testassert.NoErr(t, err, "maintain --maintenance")
	testassert.Eq(t, res.ChangedTasks, 2, "ChangedTasks = %d, want 2", res.ChangedTasks)

	dbPath := filepath.Join(projectRoot(dataDir, "legacy"), board.ProjectStoreFilename)
	testassert.NoErr(t, board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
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
	}))

	reopened, endpoint := serveMigrationFixture(t, dataDir)
	defer reopened.Close()
	defer endpoint.Close()
	conn, err := client.New(endpoint.URL, "small-check")
	testassert.NoErr(t, err)

	proj := conn.Project(legacyInfo.ID)
	grant, err := proj.Takeover(t.Context(), "", smallID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "small-check", ExecutionID: "exec-small", Owner: "codex", Decision: "user:migration"})
	testassert.NoErr(t, err, "takeover migrated single-file small card")

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	cwd := FastTempDir(t)
	plan := map[string]any{
		"schema": 1, "sealed": true, "plan_id": "plan-" + smallID, "policy_revision": 1,
		"author": "codex", "basis": "small card completion test", "cwd": cwd, "report_language": "en",
		"task_ids": []string{smallID},
		"batches":  []map[string]any{{"batch_id": "batch-" + smallID, "task_ids": []string{smallID}, "base": "N/A", "target_commit": "N/A", "requirements": map[string]string{"PMQA": "N/A: test", "Security": "N/A: test"}}},
	}
	testassert.NoErr(t, testassert.ErrOf(proj.ReviewPlan(t.Context(), "", plan, &proof)))

	aggRaw, err := proj.ReviewAggregate(t.Context(), "", "batch-"+smallID, &proof)
	testassert.NoErr(t, err)

	var view board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(aggRaw, &view))

	closeReq := board.ReviewCloseRequest{
		BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "codex",
		Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{},
		Opinions: []board.ReviewOpinion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, closeReq)
	testassert.NoErr(t, err)

	evidence := board.ReviewGitEvidence{CWD: cwd, Head: "N/A", NotApplicable: "test", VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	testassert.NoErr(t, testassert.ErrOf(proj.ReviewClose(t.Context(), "", map[string]any{"request": closeReq, "evidence": evidence}, &proof)))
	testassert.NoErr(t, testassert.ErrOf(proj.RecordResiduals(t.Context(), "", smallID, api.ResidualRecord{None: true, RecordedBy: "codex"}, &proof)))

	moved, err := proj.Move(t.Context(), "", smallID, api.Move{State: "done", Result: "completed"}, &proof)
	testassert.NoErr(t, err, "completing migrated single-file small card with SUMMARY must succeed without report.md")
	testassert.False(t, moved.State != "done" || !strings.Contains(moved.Text, "SIZE: small"), "moved card = %+v, want state=done with SIZE: small", moved)
}

func TestV2BetaMigrationResumesInterruptedBackup(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	legacyInfo, taskID, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
	opts := maintenanceOptions(dataDir)
	opts.migrationFault = func(step string) error {
		if step == "before-backup-rename" {
			return errors.New("simulated crash before backup rename")
		}
		return nil
	}
	if _, err := maintainMigrationFixture(opts, "legacy", true); err == nil || !strings.Contains(err.Error(), "simulated crash before backup rename") {
		t.Fatalf("expected simulated crash error, got %v", err)
	}

	root := projectRoot(dataDir, "legacy")
	dbPath := filepath.Join(root, board.ProjectStoreFilename)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(dbPath)), "project.sqlite should exist after partial migration")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "board"))), "legacy board dir should still exist before backup rename")

	if _, err := os.Stat(filepath.Join(root, "board.v2-legacy")); !os.IsNotExist(err) {
		t.Fatalf("board.v2-legacy should not exist yet: %v", err)
	}
	testassert.NoErr(t, board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
		state, found, err := r.GetMeta(v2BetaMigrationMetaKey)
		if err != nil || !found || state != v2BetaMigrationPendingBackup {
			t.Fatalf("migration state = %q found=%t err=%v, want %q", state, found, err, v2BetaMigrationPendingBackup)
		}
		return nil
	}))

	reopened, endpoint := serveMigrationFixture(t, dataDir)
	defer reopened.Close()
	defer endpoint.Close()

	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "board.v2-legacy"))), "board.v2-legacy must exist after online auto-resume")
	if _, err := os.Stat(filepath.Join(root, "board")); !os.IsNotExist(err) {
		t.Fatalf("legacy board dir must be moved aside after online auto-resume: %v", err)
	}
	testassert.NoErr(t, board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
		state, found, err := r.GetMeta(v2BetaMigrationMetaKey)
		if err != nil || !found || state != v2BetaMigrationDone {
			t.Fatalf("migration state = %q found=%t err=%v, want %q", state, found, err, v2BetaMigrationDone)
		}
		return nil
	}))

	conn, err := client.New(endpoint.URL, "post-resume")
	testassert.NoErr(t, err)

	got, err := conn.Project(legacyInfo.ID).Show(t.Context(), taskID)
	testassert.False(t, err != nil || got.TaskID != taskID, "post-resume show: %+v err=%v", got, err)
}

func TestLegacyProjectHTTPNotReadyIncludesMaintainCommand(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	legacyInfo, _, _ := seedLegacyV2BetaProject(t, dataDir, "legacy")
	opts := maintenanceOptions(dataDir)
	opts.migrationFault = func(stage string) error {
		if stage == "during-writing" {
			return errors.New("injected migration failure")
		}
		return nil
	}
	s, err := openMigrationFixture(opts)
	testassert.NoErr(t, err)
	defer s.Close()
	endpoint := httptest.NewServer(s.Handler())
	defer endpoint.Close()

	conn, err := client.New(endpoint.URL, "http-caller")
	testassert.NoErr(t, err)

	checkErr := func(label string, err error) {
		t.Helper()
		if !api.IsCode(err, api.CodeNotReady) {
			t.Fatalf("%s = %v, want not_ready", label, err)
		}
		msg := err.Error()
		if !strings.Contains(msg, "automatic migration") || !strings.Contains(msg, "server log") || !strings.Contains(msg, "restart the server") || strings.Contains(msg, "kander server maintain") {
			t.Fatalf("%s = %q, want auto-migration failed message pointing to server log and restart without maintain", label, msg)
		}
	}
	_, err = conn.Project(legacyInfo.ID).List(t.Context(), "")
	checkErr("HTTP list", err)
	_, err = conn.Register(t.Context(), "legacy", "")
	checkErr("HTTP register", err)
	_, err = conn.ProjectByName(t.Context(), "legacy")
	checkErr("HTTP project lookup", err)
}

func TestConcurrentCloseWithTaskAccessAndCheck(t *testing.T) {
	t.Parallel()
	s, endpoint := openTest(t, FastTempDir(t), nil)
	defer endpoint.Close()
	info, _, err := s.register(api.RegisterProject{Name: "race-demo"})
	testassert.NoErr(t, err)

	conn, err := client.New(endpoint.URL, "race-client")
	testassert.NoErr(t, err)

	created, err := conn.Project(info.ID).NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "race-task", Title: "Race task"})
	testassert.NoErr(t, err)

	p, err := s.project(info.ID)
	testassert.NoErr(t, err)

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
		testassert.NoErr(t, err, "paused in-flight TaskAccess failed during close")

	case <-waitCtx.Done():
		t.Fatalf("timed out waiting for paused TaskAccess to finish after release")
	}
	select {
	case resp := <-checkDone:
		testassert.NoErr(t, verifyCheckOK(resp), "paused in-flight POST /check failed during close")

	case <-waitCtx.Done():
		t.Fatalf("timed out waiting for paused POST /check to finish after release")
	}
	select {
	case err := <-closeDone:
		testassert.NoErr(t, err, "Server.Close failed under concurrent TaskAccess/check")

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
	expectCode(t, testassert.ErrOf(s.TaskAccess(t.Context(), info.ID, created.TaskID)), api.CodeNotReady)

	if resp := callCheck(t.Context()); resp.code != http.StatusServiceUnavailable {
		t.Fatalf("post-close POST /check status=%d body=%q, want %d", resp.code, resp.body, http.StatusServiceUnavailable)
	}
}

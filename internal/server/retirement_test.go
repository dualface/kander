package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

const retirementGroup = "20261219-retiring-group"

func retirementImport(t *testing.T) (string, string) {
	t.Helper()
	source, id := newImportFixture(t, "retiring")
	editSpec(t, source, "backlog", id, func(text string) string {
		return strings.Replace(text, "- LANGUAGE:", "- TASK_GROUP: "+retirementGroup+"\n- LANGUAGE:", 1)
	})
	return source, id
}

func legacyRegistryFixture(t *testing.T, dir string) {
	reg, _, err := readRegistryState(dir)
	testassert.NoErr(t, err)
	testassert.NoErr(t, writeRegistryState(dir, reg, false))
}
func TestRetirementFinalScanAfterImportAndRestart(t *testing.T) {
	dir := FastTempDir(t)
	ctx := t.Context()
	s, h := openTest(t, dir, nil)
	prepareTodo(t, h.URL)
	_, err := runRetirement(ctx, dir, true, true)
	testassert.True(t, errors.Is(err, ErrDataDirInUse))
	h.Close()
	testassert.NoErr(t, s.Close())
	legacyRegistryFixture(t, dir)
	before, err := runRetirement(ctx, dir, false, false)
	testassert.NoErr(t, err)
	testassert.True(t, before.ServerReady && !before.HostsConfirmed && !before.Sealed)
	source, id := retirementImport(t)
	original := scanImportTestTree(t, source)
	spec := "# Legacy\n\n- TASK_GROUP: " + retirementGroup + "\n"
	save := func(state string) {
		db, err := board.OpenStore(projectBoardPath(dir, "demo"))
		testassert.NoErr(t, err)
		testassert.NoErr(t, db.Write(ctx, func(tx *board.Tx) error { return tx.PutTaskRaw(id, state, 1, "", false, spec, "null") }))
		testassert.NoErr(t, db.Close())
	}
	save("backlog")
	raw, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.NoErr(t, err)
	report, err := runRetirement(ctx, dir, true, true)
	testassert.NoErr(t, err)
	if report.ServerReady || report.Sealed || report.firstBlocked() != "demo" {
		t.Fatalf("missed late import: %+v", report)
	}
	after, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.NoErr(t, err)
	testassert.DeepEq(t, after, raw)
	save("archived")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = runRetirement(cancelled, dir, true, true)
	testassert.True(t, errors.Is(err, context.Canceled))
	_, err = runRetirement(ctx, dir, true, false)
	testassert.Err(t, err)
	_, sealed, err := readRegistryState(dir)
	testassert.NoErr(t, err)
	testassert.False(t, sealed)
	report, err = runRetirement(ctx, dir, true, true)
	testassert.NoErr(t, err)
	testassert.True(t, report.Sealed, "post-drain: %+v", report)
	var old registry
	_, err = readJSON(dir, "projects.json", &old)
	testassert.Err(t, err)
	s, h = openTest(t, dir, nil)
	p, err := s.projectByName("demo")
	testassert.NoErr(t, err)
	proj, err := s.project(p.ID)
	testassert.NoErr(t, err)
	task, err := proj.show(id)
	testassert.NoErr(t, err)
	testassert.Eq(t, board.TaskGroupFrom(task.Text), retirementGroup)
	firstImport, err := s.Import("another", "", source)
	testassert.NoErr(t, err)
	testassert.False(t, firstImport.Existing)
	testassert.Eq(t, len(firstImport.UnfinishedTaskGroups), 1)
	testassert.Eq(t, firstImport.UnfinishedTaskGroups[0].GroupID, retirementGroup)
	testassert.DeepEq(t, firstImport.UnfinishedTaskGroups[0].UnfinishedMembers, []string{id})
	secondImport, err := s.Import("another", "", source)
	testassert.NoErr(t, err)
	testassert.True(t, secondImport.Existing)
	testassert.DeepEq(t, secondImport.UnfinishedTaskGroups, firstImport.UnfinishedTaskGroups)
	importedProj, err := s.projectByName("another")
	testassert.NoErr(t, err)
	testassert.Eq(t, importedProj.Name, "another")
	h.Close()
	testassert.NoErr(t, s.Close())
	assertOriginalImportFiles(t, original, scanImportTestTree(t, source))
	db, err := board.OpenStore(projectBoardPath(dir, "demo"))
	testassert.NoErr(t, err)
	testassert.NoErr(t, db.Write(ctx, func(tx *board.Tx) error {
		return tx.PutTaskRaw(id, "todo", 1, "", false, "# Late\n\n- TASK_GROUP: "+retirementGroup+"\n", "null")
	}))
	testassert.NoErr(t, db.Close())
	s, h = openTest(t, dir, nil)
	defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()
	p, err = s.projectByName("demo")
	testassert.NoErr(t, err)
	proj, err = s.project(p.ID)
	testassert.NoErr(t, err)
	task, err = proj.show(id)
	testassert.NoErr(t, err)
	testassert.Eq(t, board.TaskGroupFrom(task.Text), retirementGroup)
	claimed := proj.claim(receiptScope{key: "late-group-claim"}, id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-1", Owner: "claude"})
	raw, err = json.Marshal(claimed.body)
	testassert.NoErr(t, err)
	testassert.True(t, claimed.status == http.StatusUnprocessableEntity && strings.Contains(string(raw), `"code":"board_rejected"`), "claim of a group card: %d %s", claimed.status, raw)
	task, err = proj.show(id)
	testassert.NoErr(t, err)
	converted := "# Late\n"
	testassert.NoErr(t, proj.writeTx(ctx, func(tx *board.Tx) error {
		return tx.SetTaskClaimJSON(id, "null")
	}))
	task, err = proj.show(id)
	testassert.NoErr(t, err)
	put := proj.putDocument(receiptScope{key: "late-group-convert"}, id, api.Document{Path: "spec.md", Text: converted, SHA256: digest(converted), ExpectedRevision: task.Revision, ContractDecision: "user approved the task group conversion"}, holder{})
	testassert.True(t, put.err == nil && put.status == http.StatusOK, "conversion of a group card: %d %v %+v", put.status, put.err, put.body)
	task, err = proj.show(id)
	testassert.NoErr(t, err)
	testassert.Eq(t, board.TaskGroupFrom(task.Text), "")
	moved := proj.move(receiptScope{key: "late-group-trash"}, id, api.Move{State: "trash", Result: "trashed", Reason: "retired task group", Decision: "user"}, holder{})
	testassert.True(t, moved.err == nil && moved.status == http.StatusOK, "trash of a group card: %d %v %+v", moved.status, moved.err, moved.body)
	task, err = proj.show(id)
	testassert.NoErr(t, err)
	testassert.Eq(t, task.State, "trash")
}

func TestRetirementUnreadableProjectAndPendingWork(t *testing.T) {
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	remote, id := prepareTodo(t, h.URL)
	p, err := s.project(remote.ID())
	testassert.NoErr(t, err)
	info, _, err := s.register(api.RegisterProject{Name: "unreadable"})
	testassert.NoErr(t, err)
	ctx := t.Context()
	testassert.NoErr(t, p.writeTx(ctx, func(tx *board.Tx) error {
		claim := claimRecord{TaskID: retirementGroup, Status: api.ClaimActive, ExecutionID: "coord", Generation: 1, ExpiresAt: time.Unix(100, 0)}
		if err := p.writeGroupClaimTx(tx, retirementGroup, claim); err != nil {
			return err
		}
		claim.TaskID = id
		claim.Status = claimPending
		if err := p.writeClaimTx(tx, claim); err != nil {
			return err
		}
		row, err := storedStartOrderFromAPI(api.StartOrder{ID: "o-1", State: api.StartOrderAccepted, ProjectID: p.info.ID, TaskID: id})
		if err != nil {
			return err
		}
		if err := tx.PutStartOrder(row); err != nil {
			return err
		}
		if err := p.putServiceJSON(tx, requestName(id, "r-1"), api.CollabRequest{ID: "r-1", TaskID: id, Dispatch: &board.DispatchInput{ID: "d-1"}, Status: api.RequestOpen}); err != nil {
			return err
		}
		if err := p.putServiceJSON(tx, publicationName("pub"), api.Publication{Status: "prepared", PublicationPrepare: api.PublicationPrepare{ID: "pub", Members: []api.PublicationMember{{TaskID: id}}}}); err != nil {
			return err
		}
		if err := p.writeReceiptTx(tx, receiptAt{name: "unresolved"}, receipt{Key: "unresolved", Operation: "claim:" + id, Status: receiptPending}); err != nil {
			return err
		}
		ref := "refs/heads/v2"
		return p.stageIntegration(tx, nil, integrationRecord{Value: api.Integration{ID: api.IntegrationID(ref), Phase: "uncertain", Request: api.IntegrationRequest{TargetRef: ref, ExecutionID: "push", GroupID: retirementGroup}}})
	}))
	h.Close()
	testassert.NoErr(t, s.Close())
	legacyRegistryFixture(t, dir)
	testassert.NoErr(t, os.Rename(info.BoardPath, info.BoardPath+".backup"))
	report, err := runRetirement(ctx, dir, true, true)
	testassert.NoErr(t, err)
	var reasons []string
	for _, project := range report.Projects {
		if project.Name == "unreadable" {
			testassert.True(t, project.ReadError != "")
			continue
		}
		for _, b := range project.Blockers {
			reasons = append(reasons, b.Reason)
		}
	}
	for _, reason := range []string{"group_lease", "task_lease", "start_order", "dispatch_request", "review_publication", "integration", "operation"} {
		testassert.True(t, slices.Contains(reasons, reason), "missing %s in %+v", reason, report)
	}
	testassert.False(t, report.Sealed || report.ServerReady)
	_, err = os.Stat(info.BoardPath)
	testassert.True(t, errors.Is(err, os.ErrNotExist))
}

func TestRetirementPrunedReviewHistory(t *testing.T) {
	db, err := board.OpenMemory()
	testassert.NoErr(t, err)
	defer db.Close()
	id := "20261219-archive-task"
	index := board.ReviewIndex{RunID: "gone", BatchID: "batch", Role: "PMQA", ExecutionStatus: "ok", Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), Report: "reviews/gone/report.md"}
	raw, err := json.Marshal(index)
	testassert.NoErr(t, err)
	spec := "# Archived\n\n- TASK_GROUP: " + retirementGroup + "\n\n## REVIEWS\n\n- " + string(raw) + "\n"
	testassert.NoErr(t, db.Write(t.Context(), func(tx *board.Tx) error {
		if err := tx.PutTaskRaw(id, "archived", 1, "", true, spec, "null"); err != nil {
			return err
		}
		if _, err := tx.RetirementView(true); err == nil {
			t.Fatal("missing review lacked a prune receipt")
		}
		return tx.PutGroupDocument("00000000-prune-group", "receipts/"+id+".json", []byte(`{"schema":1,"task_id":"`+id+`","runs":["gone"]}`))
	}))
	testassert.NoErr(t, db.Read(t.Context(), func(r *board.ReadTx) error {
		view, err := r.RetirementView(true)
		if err != nil {
			return err
		}
		if len(view.Blockers) != 0 || len(view.History) != 1 || !slices.Equal(view.History[0].Pruned, []string{"gone"}) {
			t.Fatalf("history: %+v", view)
		}
		return nil
	}))
}

func TestRetirementRechecksNegotiatedSessionAfterSwitch(t *testing.T) {
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	prepareTodo(t, h.URL)
	var legacy atomic.Bool
	var handler atomic.Pointer[Server]
	handler.Store(s)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if legacy.Load() {
			r.Header.Set(api.HeaderOrchestration, "compatible")
		}
		handler.Load().Handler().ServeHTTP(w, r)
	}))
	defer proxy.Close()
	c, err := client.New(proxy.URL, "upgrading")
	testassert.NoErr(t, err)
	_, err = c.CheckCompatible(t.Context())
	testassert.NoErr(t, err)
	h.Close()
	testassert.NoErr(t, s.Close())
	report, err := runRetirement(t.Context(), dir, true, true)
	testassert.NoErr(t, err)
	testassert.True(t, report.Sealed)
	s, h = openTest(t, dir, nil)
	defer s.Close()
	defer h.Close()
	handler.Store(s)
	legacy.Store(true)
	_, err = c.Register(t.Context(), "replay", "")
	testassert.True(t, api.IsCode(err, api.CodeProtocolIncompatible))
	source, _ := newImportFixture(t, "replay")
	for _, method := range []string{"local", "upload"} {
		t.Run(method, func(t *testing.T) {
			request := api.ImportRequest{Project: method, From: source}
			var err error
			if method == "local" {
				_, err = c.Import(t.Context(), s.adminToken, request)
			} else {
				var body bytes.Buffer
				testassert.NoErr(t, writeBoardUpload(t.Context(), &body, request, nil, nil))
				_, err = c.UploadImport(t.Context(), method, io.NopCloser(&body), nil, nil)
			}
			testassert.True(t, api.IsCode(err, api.CodeProtocolIncompatible), "unexpected import result %v", err)
			_, err = s.projectByName(method)
			testassert.True(t, api.IsCode(err, api.CodeNotFound))
		})
	}
	legacy.Store(false)
	_, err = c.CheckCompatible(t.Context())
	testassert.NoErr(t, err)
	_, err = c.Register(t.Context(), "fresh", "")
	testassert.NoErr(t, err)
}

func TestRetirementRetryRegistration(t *testing.T) {
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	prepareTodo(t, h.URL)
	h.Close()
	testassert.NoErr(t, s.Close())
	report, err := runRetirement(t.Context(), dir, true, true)
	testassert.NoErr(t, err)
	testassert.True(t, report.Sealed)
	s, h = openTest(t, dir, nil)
	req := api.RegisterProject{Name: "retry"}
	s.registryFault = func() error { return errors.New("injected registry failure") }
	_, _, err = s.register(req)
	testassert.Err(t, err)
	h.Close()
	testassert.NoErr(t, s.Close())
	_, err = os.Stat(projectBoardPath(dir, req.Name))
	testassert.NoErr(t, err)
	s, h = openTest(t, dir, nil)
	_, _, err = s.register(req)
	testassert.NoErr(t, err)
	h.Close()
	testassert.NoErr(t, s.Close())
	saved, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.NoErr(t, err)
	dir2 := projectRoot(dir, "unregistered")
	testassert.NoErr(t, os.Rename(projectRoot(dir, "demo"), dir2))
	for range 2 {
		report, err = runRetirement(t.Context(), dir, true, true)
		testassert.NoErr(t, err)
		testassert.True(t, slices.ContainsFunc(report.Projects, func(v retirementProject) bool { return v.Name == filepath.Base(dir2) && v.ReadError != "" }))
		testassert.False(t, report.ServerReady)
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir2, board.ProjectStoreFilename), []byte("unreadable"), 0600))
	}
	after, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.NoErr(t, err)
	testassert.DeepEq(t, after, saved)
}

func (p *project) writeGroupClaimTx(tx *board.Tx, group string, r claimRecord) error {
	sc, err := storedGroupClaimFromRecord(group, r)
	if err != nil {
		return err
	}
	return tx.PutGroupClaim(sc)
}

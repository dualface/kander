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
		return board.FieldLineRe(board.FieldTaskGroup).ReplaceAllString(text, board.RenderField(board.FieldTaskGroup, retirementGroup))
	})
	return source, id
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
	before, err := runRetirement(ctx, dir, false, false)
	testassert.NoErr(t, err)
	testassert.True(t, before.ServerReady && !before.HostsConfirmed && !before.Sealed)
	source, id := retirementImport(t)
	original := scanImportTestTree(t, source)
	s, h = openTest(t, dir, nil)
	info, err := s.Import("late", "", source)
	testassert.NoErr(t, err)
	h.Close()
	testassert.NoErr(t, s.Close())
	raw, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.NoErr(t, err)
	report, err := runRetirement(ctx, dir, true, true)
	testassert.NoErr(t, err)
	if report.ServerReady || report.Sealed || report.firstBlocked() != "late" {
		t.Fatalf("missed late import: %+v", report)
	}
	after, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.NoErr(t, err)
	testassert.DeepEq(t, after, raw)
	s, h = openTest(t, dir, nil)
	p, err := s.project(info.Project.ID)
	testassert.NoErr(t, err)
	task, err := p.show(id)
	testassert.NoErr(t, err)
	testassert.Eq(t, board.TaskGroupFrom(task.Text), retirementGroup)
	res := p.move(receiptScope{key: "archive-draft"}, id, api.Move{State: "archived", Result: "cancelled", Reason: "approved exit", Decision: "fixture"}, holder{})
	testassert.NoErr(t, res.err)
	h.Close()
	testassert.NoErr(t, s.Close())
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
	for range 2 {
		_, err = s.Import("another", "", source)
		testassert.Err(t, err)
	}
	_, err = s.projectByName("another")
	testassert.True(t, api.IsCode(err, api.CodeNotFound))
	h.Close()
	testassert.NoErr(t, s.Close())
	assertOriginalImportFiles(t, original, scanImportTestTree(t, source))
	db, err := board.OpenStore(projectBoardPath(dir, "demo"))
	testassert.NoErr(t, err)
	testassert.NoErr(t, db.Write(ctx, func(tx *board.Tx) error {
		return tx.PutTaskRaw(id, "todo", 1, "", false, "# Late\n\n- TASK_GROUP: "+retirementGroup+"\n", "null")
	}))
	testassert.NoErr(t, db.Close())
	_, err = Open(Options{DataDir: dir})
	if err == nil || !strings.Contains(err.Error(), "demo") {
		t.Fatalf("restart admitted late group: %v", err)
	}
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
	var handler atomic.Pointer[Server]
	handler.Store(s)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.Load().Handler().ServeHTTP(w, r)
	}))
	defer proxy.Close()
	c, err := client.New(proxy.URL, "upgrading")
	testassert.NoErr(t, err)
	_, err = c.CheckCompatible(t.Context())
	testassert.NoErr(t, err)
	testassert.False(t, c.GroupsRetired())
	h.Close()
	testassert.NoErr(t, s.Close())
	report, err := runRetirement(t.Context(), dir, true, true)
	testassert.NoErr(t, err)
	testassert.True(t, report.Sealed)
	s, h = openTest(t, dir, nil)
	defer s.Close()
	defer h.Close()
	handler.Store(s)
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
	_, err = c.CheckCompatible(t.Context())
	testassert.NoErr(t, err)
	testassert.True(t, c.GroupsRetired())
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

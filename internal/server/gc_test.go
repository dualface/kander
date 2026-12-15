package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/servicectl"
)

type gcClock struct{ at atomic.Int64 }

func (c *gcClock) now() time.Time          { return time.Unix(0, c.at.Load()) }
func (c *gcClock) advance(d time.Duration) { c.at.Add(int64(d)) }

type gcFixture struct {
	t     *testing.T
	s     *Server
	http  *httptest.Server
	clock *gcClock
}

func newGCFixture(t *testing.T) *gcFixture {
	t.Helper()
	c := &gcClock{}
	c.at.Store(time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC).UnixNano())
	s, err := Open(Options{DataDir: t.TempDir(), Now: c.now, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })
	return &gcFixture{t: t, s: s, http: h, clock: c}
}

func (f *gcFixture) project(name string) *client.Project {
	f.t.Helper()
	c, err := client.New(f.http.URL, "gc-host")
	if err != nil {
		f.t.Fatal(err)
	}
	c.Backoff = time.Millisecond
	p, err := c.Register(f.t.Context(), name, "")
	if err != nil {
		f.t.Fatal(err)
	}
	return c.Project(p.ID)
}

func (f *gcFixture) gc(req api.ServerGCRequest) (api.ServerGCReport, error) {
	c, err := client.New(f.http.URL, "gc-host")
	if err != nil {
		f.t.Fatal(err)
	}
	return c.ServerGC(f.t.Context(), f.s.adminToken, req)
}

func gcTodoTask(t *testing.T, p *client.Project, slug, group string) api.Task {
	t.Helper()
	ctx := t.Context()
	task, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: slug, Title: "Demo " + slug, Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	if group != "" {
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nCARD_REVIEW: PASS\n", 1)
	}
	if task, err = p.PutDocument(ctx, "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	if task, err = p.Move(ctx, "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
	return task
}

func receiptFiles(t *testing.T, s *Server, name string) map[string]string {
	t.Helper()
	info, err := s.projectByName(name)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.project(info.ID)
	out := map[string]string{}
	if err := p.readTx(t.Context(), func(rd *board.ReadTx) error {
		rows, err := rd.ListReceipts()
		if err != nil {
			return err
		}
		for _, row := range rows {
			var r receipt
			if err := json.Unmarshal(row.Payload, &r); err != nil {
				return err
			}
			out[strings.TrimPrefix(row.ReceiptKey, "receipts/")] = r.Status + " " + r.Operation
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func notServerError(t *testing.T, label string, err error) {
	t.Helper()
	var e *api.Error
	if errors.As(err, &e) && e.Status >= 500 {
		t.Fatalf("%s: a retry after the receipt was removed must not fail with a 5xx: %v", label, err)
	}
	if client.IsUnreachable(err) {
		t.Fatalf("%s: %v", label, err)
	}
}

func dataFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	lock := filepath.Join(dir, servicectl.DataLockName)
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if path == lock {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[path] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func gcRequest(r *http.Request, peer, token string, body api.ServerGCRequest) *http.Request {
	data, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/server/gc", bytes.NewReader(data))
	req.RemoteAddr = peer
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	req.Header.Set(api.HeaderAdminToken, token)
	if r != nil {
		req = req.WithContext(r.Context())
	}
	return req
}

func TestServerGCRouteRequiresTheAdministrator(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	log := bytes.Repeat([]byte("{\"line\":\"x\"}\n"), (2<<20)/13+1)
	if err := os.WriteFile(filepath.Join(f.s.data, "server.log"), log, 0o600); err != nil {
		t.Fatal(err)
	}
	before := dataFiles(t, f.s.data)
	request := api.ServerGCRequest{OlderThan: "1h", LogKeep: 1 << 20}
	for _, tc := range []struct{ peer, token string }{{"192.0.2.1:4567", f.s.adminToken}, {"127.0.0.1:4567", ""}, {"127.0.0.1:4567", strings.Repeat("a", 64)}} {
		out := httptest.NewRecorder()
		f.s.Handler().ServeHTTP(out, gcRequest(nil, tc.peer, tc.token, request))
		if out.Code != http.StatusForbidden || strings.Contains(out.Body.String(), f.s.adminToken) {
			t.Fatalf("%s %q: refusal = %d %s", tc.peer, tc.token, out.Code, out.Body.String())
		}
	}
	if after := dataFiles(t, f.s.data); !mapsEqual(before, after) {
		t.Fatal("a refused gc must not change any file")
	}
	out := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(out, gcRequest(nil, "127.0.0.1:4567", f.s.adminToken, request))
	var report api.ServerGCReport
	if out.Code != http.StatusOK || json.Unmarshal(out.Body.Bytes(), &report) != nil || report.Log == nil || report.Log.Bytes == 0 {
		t.Fatalf("authenticated gc = %d %s", out.Code, out.Body.String())
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func TestServerGCAcceptsTheNextGCAfterAnAnswer(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	release := make(chan struct{})
	defer close(release)
	var reports atomic.Int32
	f.s.gcReported = func() {
		if reports.Add(1) == 1 {
			<-release
		}
	}
	request := api.ServerGCRequest{OlderThan: "1h", LogKeep: 1 << 20, DryRun: true}
	if _, err := f.gc(request); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	request.DryRun = false
	if _, err := f.gc(request); err != nil {
		t.Fatalf("the gc right after the dry run answered must run, got %v", err)
	}
}

func TestServerGCRefusesASecondGCAndInvalidRequests(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	before := dataFiles(t, f.s.data)
	f.s.gcBusy.Store(true)
	_, err := f.gc(api.ServerGCRequest{OlderThan: "1h", LogKeep: 1 << 20})
	if !api.IsCode(err, api.CodeGCRunning) {
		t.Fatalf("a second gc must be refused with gc_running, got %v", err)
	}
	f.s.gcBusy.Store(false)
	for _, tc := range []struct {
		request api.ServerGCRequest
		code    string
	}{
		{api.ServerGCRequest{OlderThan: "59m", LogKeep: 1 << 20}, api.CodeInvalidRequest},
		{api.ServerGCRequest{OlderThan: "7 days", LogKeep: 1 << 20}, api.CodeInvalidRequest},
		{api.ServerGCRequest{OlderThan: "1h", LogKeep: 1<<20 - 1}, api.CodeInvalidRequest},
		{api.ServerGCRequest{Project: "bad name", OlderThan: "1h", LogKeep: 1 << 20}, api.CodeInvalidRequest},
		{api.ServerGCRequest{Project: "unknown", OlderThan: "1h", LogKeep: 1 << 20}, api.CodeNotFound},
	} {
		if _, err := f.gc(tc.request); !api.IsCode(err, tc.code) {
			t.Fatalf("%+v: want %s, got %v", tc.request, tc.code, err)
		}
	}
	if after := dataFiles(t, f.s.data); !mapsEqual(before, after) {
		t.Fatal("a refused gc must not change any file")
	}
}

func TestServerGCCompactsWithTheRetentionAndReportsKeptRuns(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	f.project("other")
	var calls []board.CompactionOptions
	defer func(previous func(context.Context, string, board.CompactionOptions) (board.CompactionReport, error)) {
		gcCompact = previous
	}(gcCompact)
	gcCompact = func(_ context.Context, _ string, o board.CompactionOptions) (board.CompactionReport, error) {
		calls = append(calls, o)
		return board.CompactionReport{
			Runs: []board.CompactedRun{{RunID: "r1", Files: 3, Bytes: 30}}, Files: 3, Bytes: 30,
			Skipped: []board.SkippedRun{
				{RunID: "unfinished", Conditions: []board.CompactionCondition{board.CompactionRunFinal}, Reason: "not final"},
				{RunID: "busy", Conditions: []board.CompactionCondition{board.CompactionRunLock}, Reason: "lock held"},
				{RunID: "open", Conditions: []board.CompactionCondition{board.CompactionRunFinal, board.CompactionMembersFinal}, Reason: "members open"},
				{RunID: "recent", Conditions: []board.CompactionCondition{board.CompactionRetention}, Reason: "too recent"},
			},
			Warnings: []string{"runs/x: invalid intent"},
		}, nil
	}
	report, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: true, OlderThan: "36h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].OlderThan != 36*time.Hour || !calls[0].DryRun || calls[0].KanderVersion != "test" {
		t.Fatalf("compaction calls = %+v", calls)
	}
	if len(report.Projects) != 1 || report.Projects[0].Name != "demo" || report.Log != nil {
		t.Fatalf("--project must cover only that project and leave the log alone: %+v", report)
	}
	compaction := report.Projects[0].Compaction
	kept := []string{}
	for _, k := range compaction.Kept {
		kept = append(kept, k.ID)
	}
	if compaction.Runs != 1 || compaction.Files != 3 || compaction.Bytes != 30 || !slices.Equal(kept, []string{"unfinished", "busy"}) || len(report.Projects[0].Warnings) != 1 {
		t.Fatalf("compaction = %+v, warnings %v", compaction, report.Projects[0].Warnings)
	}
	if !report.Incomplete() {
		t.Fatal("kept runs must make the gc incomplete")
	}
}

func TestReceiptBindings(t *testing.T) {
	for operation, want := range map[string]receiptBinding{
		"move:20261101-a-task":                 {"task", "20261101-a-task"},
		"reclaim:20261101-a-task":              {"task", "20261101-a-task"},
		"put:20261101-a-task:spec.md":          {"task", "20261101-a-task"},
		"dispatch:20261101-a-task:accept":      {"task", "20261101-a-task"},
		"answer:20261101-a-task:req-1":         {"task", "20261101-a-task"},
		"decision-leader:20261101-a-task":      {"task", "20261101-a-task"},
		"group-claim:20261101-g-group":         {},
		"group-remove-member:20261101-g-group": {},
		"review-runtime:run-1:finalize":        {},
		"review-publish:run-1":                 {},
		"new":                                  {},
		"issue-import":                         {},
		"issue-result-save:github.com/a/b#1":   {},
		"integration-claim:x":                  {},
		"review-plan":                          {},
		"review-close:batch-1":                 {},
		"move:":                                {},
		"observation:20261101-a-task":          {},
		"group-observation:20261101-g-group":   {},
	} {
		if got := bindingOf(operation); got != want {
			t.Errorf("%s: %+v, want %+v", operation, got, want)
		}
	}
	if !livenessReceipt("observation:x") || !livenessReceipt("group-observation:g") || livenessReceipt("group-claim:g") {
		t.Fatal("liveness operations")
	}
}

func writeReceipt(t *testing.T, s *Server, name string, r receipt) string {
	t.Helper()
	info, _ := s.projectByName(name)
	p, _ := s.project(info.ID)
	at := legacyReceipt(r.Key)
	if err := p.writeReceipt(at, r); err != nil {
		t.Fatal(err)
	}
	return filepath.Base(at.key())
}

func TestServerGCExpiresReceipts(t *testing.T) {
	f := newGCFixture(t)
	p := f.project("demo")
	ctx := t.Context()

	a := gcTodoTask(t, p, "alpha", "20261101-closed-group")
	grantA, err := p.Claim(ctx, "", a.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "gc-host", ExecutionID: "exec-a", Owner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	proofA := client.Claim{Token: grantA.Token, Generation: grantA.Claim.Generation}
	observeA := api.AgentObservation{Status: "alive"}
	if _, err := p.ObserveAgent(ctx, "observe-a", a.TaskID, observeA, proofA); err != nil {
		t.Fatal(err)
	}
	archive := api.Move{State: "archived", Result: "cancelled", Reason: "test", Decision: "user"}
	if _, err := p.Move(ctx, "archive-a", a.TaskID, archive, &proofA); err != nil {
		t.Fatal(err)
	}
	c := gcTodoTask(t, p, "gamma", "")
	grantC, err := p.Claim(ctx, "", c.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "gc-host", ExecutionID: "exec-c", Owner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	proofC := client.Claim{Token: grantC.Token, Generation: grantC.Claim.Generation}
	observeC := api.AgentObservation{Status: "alive"}
	if _, err := p.ObserveAgent(ctx, "observe-c", c.TaskID, observeC, proofC); err != nil {
		t.Fatal(err)
	}
	b := gcTodoTask(t, p, "beta", "20261101-open-group")
	old := f.clock.now().UTC()
	closedGroup := writeReceipt(t, f.s, "demo", receipt{Key: "group-closed", Operation: "group-claim:20261101-closed-group", Digest: "d", Status: receiptDone, CreatedAt: old})
	for key, operation := range map[string]string{"group-open": "group-claim:20261101-open-group", "group-empty": "group-claim:20261101-empty-group", "run-gone": "review-publish:run-gone"} {
		writeReceipt(t, f.s, "demo", receipt{Key: key, Operation: operation, Digest: "d", Status: receiptDone, CreatedAt: old})
	}
	pending := writeReceipt(t, f.s, "demo", receipt{Schema: receiptSchema, Key: "pending-a", Operation: "move:" + a.TaskID, Digest: "d", Status: receiptPending, CreatedAt: f.clock.now().UTC()})
	initial := receiptFiles(t, f.s, "demo")
	count := func(match func(string) bool) int {
		n := 0
		for _, v := range initial {
			if match(v) {
				n++
			}
		}
		return n
	}
	boundA := count(func(v string) bool {
		return strings.HasPrefix(v, "done ") && !strings.Contains(v, "observation:") && (strings.HasSuffix(v, ":"+a.TaskID) || strings.Contains(v, ":"+a.TaskID+":"))
	})
	if boundA < 3 || count(func(v string) bool { return strings.Contains(v, "observation:") }) != 2 {
		t.Fatalf("unexpected receipts: %v", initial)
	}
	request := api.ServerGCRequest{OlderThan: "48h", LogKeep: 1 << 20}

	f.clock.advance(23 * time.Hour)
	report, err := f.gc(request)
	if err != nil || report.Projects[0].Receipts.Files != 0 || !mapsEqual(initial, receiptFiles(t, f.s, "demo")) {
		t.Fatalf("23h: %+v %v", report, err)
	}

	f.clock.advance(2 * time.Hour)
	request.DryRun = true
	plan, err := f.gc(request)
	if err != nil || plan.Projects[0].Receipts.Files != 2 || !mapsEqual(initial, receiptFiles(t, f.s, "demo")) {
		t.Fatalf("25h plan: %+v %v", plan, err)
	}
	request.DryRun = false
	report, err = f.gc(request)
	if err != nil || report.Projects[0].Receipts.Files != plan.Projects[0].Receipts.Files || report.Projects[0].Receipts.Bytes != plan.Projects[0].Receipts.Bytes || report.Incomplete() {
		t.Fatalf("25h run: %+v %v (plan %+v)", report, err, plan)
	}
	for _, v := range receiptFiles(t, f.s, "demo") {
		if strings.Contains(v, "observation:") {
			t.Fatalf("a liveness receipt older than 24 hours must go: %v", v)
		}
	}
	_, err = p.ObserveAgent(ctx, "observe-c", c.TaskID, observeC, proofC)
	notServerError(t, "replayed liveness receipt", err)

	f.clock.advance(24 * time.Hour)
	report, err = f.gc(request)

	if err != nil || report.Projects[0].Receipts.Files != boundA+1 || report.Incomplete() {
		t.Fatalf("49h: %+v %v (want %d)", report, err, boundA+1)
	}
	left := receiptFiles(t, f.s, "demo")
	if left[pending] != "pending move:"+a.TaskID {
		t.Fatal("a pending receipt must stay")
	}
	if _, ok := left[closedGroup]; !ok {
		t.Fatal("a group lease receipt must stay: a late retry can still refresh an active lease")
	}
	for _, operation := range []string{"group-claim:20261101-open-group", "group-claim:20261101-empty-group", "review-publish:run-gone"} {
		if !slices.Contains(slices.Collect(mapValues(left)), "done "+operation) {
			t.Fatalf("%s must stay: group and run receipts are bound to nothing a gc can rely on", operation)
		}
	}
	for _, v := range left {
		if strings.HasPrefix(v, "done ") && (strings.HasSuffix(v, ":"+a.TaskID) || strings.Contains(v, ":"+a.TaskID+":")) {
			t.Fatalf("a done receipt bound to the archived card must go: %v", v)
		}
	}
	if !slices.ContainsFunc(slices.Collect(mapValues(left)), func(v string) bool { return v == "done move:"+b.TaskID }) {
		t.Fatalf("receipts of an open card must stay: %v", left)
	}
	if !slices.Contains(slices.Collect(mapValues(left)), "done new") {
		t.Fatalf("receipts bound to nothing must stay: %v", left)
	}
	_, err = p.Move(ctx, "archive-a", a.TaskID, archive, &proofA)
	notServerError(t, "replayed move receipt", err)

	info, _ := f.s.projectByName("demo")
	project, _ := f.s.project(info.ID)
	if err := project.readTx(t.Context(), func(rd *board.ReadTx) error {
		if code, _, problems, err := rd.CheckBoardForImport(); err != nil || code != 0 {
			t.Fatalf("check after gc: %d %v %v", code, problems, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestServerGCReceiptRetentionAllFiveBranches(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	olderThan := 24 * time.Hour
	const (
		todoID     = "20261215-todo-task"
		doneID     = "20261215-done-task"
		trashID    = "20261215-trash-task"
		archivedID = "20261215-archived-task"
		endedGrp   = "20261215-ended-group"
		openGrp    = "20261215-open-group"
	)
	store, err := board.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err := store.Write(t.Context(), func(tx *board.Tx) error {
		spec := func(title, group string) string {
			line := ""
			if group != "" {
				line = "- TASK_GROUP: " + group + "\n"
			}
			return "# " + title + "\n\n- TYPE: Chore\n- SIZE: small\n" + line
		}
		if err := tx.PutTaskRaw(todoID, "todo", 1, "", false, spec("Todo", openGrp), "null"); err != nil {
			return err
		}
		if err := tx.PutTaskRaw(doneID, "done", 1, "", false, spec("Done", ""), "null"); err != nil {
			return err
		}
		if err := tx.PutTaskRaw(trashID, "trash", 1, "", false, spec("Trash", endedGrp), "null"); err != nil {
			return err
		}
		return tx.PutTaskRaw(archivedID, "archived", 1, "", false, spec("Archived", endedGrp), "null")
	}); err != nil {
		t.Fatal(err)
	}

	old := now.Add(-48 * time.Hour)
	young := now.Add(-1 * time.Hour)
	cases := []struct {
		name string
		rec  receipt
		want bool
	}{
		{"branch1 pending kept", receipt{Status: receiptPending, Operation: "observation:" + todoID, CreatedAt: old}, false},
		{"branch1 zero timestamp kept", receipt{Status: receiptDone, Operation: "observation:" + todoID}, false},
		{"branch2 liveness young kept", receipt{Status: receiptDone, Operation: "observation:" + todoID, CreatedAt: young}, false},
		{"branch2 liveness 24h expired", receipt{Status: receiptDone, Operation: "observation:" + todoID, CreatedAt: old}, true},
		{"branch2 group-observation 24h expired", receipt{Status: receiptDone, Operation: "group-observation:" + openGrp, CreatedAt: old}, true},
		{"branch3 claim on todo kept", receipt{Status: receiptDone, Operation: "claim:" + todoID, CreatedAt: old}, false},
		{"branch3 claim on done expired", receipt{Status: receiptDone, Operation: "claim:" + doneID, CreatedAt: old}, true},
		{"branch3 takeover on trash expired", receipt{Status: receiptDone, Operation: "takeover:" + trashID, CreatedAt: old}, true},
		{"branch3 reclaim on archived expired", receipt{Status: receiptDone, Operation: "reclaim:" + archivedID, CreatedAt: old}, true},
		{"branch3 confirm on done expired", receipt{Status: receiptDone, Operation: "confirm:" + doneID, CreatedAt: old}, true},
		{"branch3 claim young kept", receipt{Status: receiptDone, Operation: "claim:" + doneID, CreatedAt: young}, false},
		{"branch4 move on done kept", receipt{Status: receiptDone, Operation: "move:" + doneID, CreatedAt: old}, false},
		{"branch4 move on trash kept", receipt{Status: receiptDone, Operation: "move:" + trashID, CreatedAt: old}, false},
		{"branch4 move on archived expired", receipt{Status: receiptDone, Operation: "move:" + archivedID, CreatedAt: old}, true},
		{"branch4 assign on archived expired", receipt{Status: receiptDone, Operation: "assign:" + archivedID, CreatedAt: old}, true},
		{"branch5 group-release ended 200 expired", receipt{Status: receiptDone, Operation: "group-release:" + endedGrp, HTTP: http.StatusOK, CreatedAt: old}, true},
		{"branch5 group-release ended non-200 kept", receipt{Status: receiptDone, Operation: "group-release:" + endedGrp, HTTP: http.StatusConflict, CreatedAt: old}, false},
		{"branch5 group-release open kept", receipt{Status: receiptDone, Operation: "group-release:" + openGrp, HTTP: http.StatusOK, CreatedAt: old}, false},
		{"branch5 unbound op kept", receipt{Status: receiptDone, Operation: "new", HTTP: http.StatusCreated, CreatedAt: old}, false},
	}
	if err := store.Read(t.Context(), func(r *board.ReadTx) error {
		facts := &receiptBindingFacts{r: r}
		for _, tc := range cases {
			got, err := receiptDueSQLite(tc.rec, now, olderThan, facts)
			if err != nil || got != tc.want {
				t.Errorf("%s: got (%t, %v), want (%t, nil)", tc.name, got, err, tc.want)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestServerGCSQLiteRosterExpiry(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	expiredSubj, err := publicationRosterDir("pub-old", "host-a", api.PublicationRosterBinding{Digest: rosterDigestHex('1'), Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	activeSubj, err := publicationRosterDir("pub-active", "host-a", api.PublicationRosterBinding{Digest: rosterDigestHex('2'), Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.writeTx(t.Context(), func(tx *board.Tx) error {
		if err := tx.PutRosterPart(rosterKindPublication, expiredSubj, 0, []byte(`{"digest":"`+rosterDigestHex('1')+`"}`)); err != nil {
			return err
		}
		if err := tx.PutRosterPart(rosterKindPublication, activeSubj, 0, []byte(`{"digest":"`+rosterDigestHex('2')+`"}`)); err != nil {
			return err
		}
		return p.putServiceJSON(tx, publicationName("pub-active"), api.Publication{PublicationPrepare: api.PublicationPrepare{ID: "pub-active"}, Status: "prepared"})
	}); err != nil {
		t.Fatal(err)
	}
	f.clock.advance(48 * time.Hour)
	report, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil || report.Incomplete() || report.Projects[0].Rosters.Rosters != 1 || report.Projects[0].Rosters.Files != 1 {
		t.Fatalf("sqlite roster gc = %+v err=%v", report.Projects[0].Rosters, err)
	}
	if err := p.readTx(t.Context(), func(r *board.ReadTx) error {
		parts, err := r.ListAllRosterParts()
		if err != nil || len(parts) != 1 || parts[0].SubjectKey != activeSubj {
			t.Fatalf("remaining rosters = %+v err=%v", parts, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func mapValues(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for _, v := range m {
			if !yield(v) {
				return
			}
		}
	}
}

func TestOfflineGCHoldsTheDataDirectoryLock(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.register(api.RegisterProject{Name: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenOfflineGC(dir, "test"); !errors.Is(err, ErrDataDirInUse) {
		t.Fatalf("a held lock must refuse an offline gc, got %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before := dataFiles(t, dir)
	offline, err := OpenOfflineGC(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}); !errors.Is(err, ErrDataDirInUse) {
		t.Fatalf("an offline gc must keep a server from starting, got %v", err)
	}
	report, err := offline.Run(t.Context(), api.ServerGCRequest{DryRun: true, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil || len(report.Projects) != 1 || report.Projects[0].Name != "demo" || report.Log == nil {
		t.Fatalf("offline dry run: %+v %v", report, err)
	}
	if _, err := offline.Run(t.Context(), api.ServerGCRequest{Project: "unknown", OlderThan: "1h", LogKeep: 1 << 20}); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("an unknown project must be not_found, got %v", err)
	}
	if err := offline.Close(); err != nil {
		t.Fatal(err)
	}
	after := dataFiles(t, dir)
	if !mapsEqual(before, after) {
		t.Fatal("an offline dry run must not change any data file")
	}
}

func TestServerGCExpiresReclaimReceiptForTerminalCard(t *testing.T) {
	f := newGCFixture(t)
	p := f.project("demo")
	ctx := t.Context()

	card := gcTodoTask(t, p, "reclaim-gc", "")
	grant1, err := p.Claim(ctx, "", card.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "gc-host", ExecutionID: "exec-1", Owner: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	proof1 := client.Claim{Token: grant1.Token, Generation: grant1.Claim.Generation}
	text := strings.Replace(grant1.Task.Text, "- TASK_BRANCH:", "- TASK_BRANCH: feat/reclaim-gc", 1)
	if _, err := p.PutDocument(ctx, "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: grant1.Task.Revision}, &proof1); err != nil {
		t.Fatal(err)
	}
	revCard, err := p.Move(ctx, "", card.TaskID, api.Move{State: "review"}, &proof1)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.advance(DefaultTTL + time.Minute)
	grant2, err := p.Reclaim(ctx, "reclaim-gc-key", card.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "gc-host", ExecutionID: "exec-2", Owner: "codex",
		Decision: "user: reclaim", ExpectedRevision: revCard.Revision, ExpectedGeneration: grant1.Claim.Generation,
	})
	if err != nil {
		t.Fatal(err)
	}
	proof2 := client.Claim{Token: grant2.Token, Generation: grant2.Claim.Generation}

	hasReclaimReceipt := func() bool {
		for _, v := range receiptFiles(t, f.s, "demo") {
			if v == "done reclaim:"+card.TaskID {
				return true
			}
		}
		return false
	}
	if !hasReclaimReceipt() {
		t.Fatalf("expected reclaim receipt after reclaim, got %v", receiptFiles(t, f.s, "demo"))
	}

	f.clock.advance(49 * time.Hour)
	if _, err := f.gc(api.ServerGCRequest{OlderThan: "48h", LogKeep: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if !hasReclaimReceipt() {
		t.Fatal("gc removed reclaim receipt while card was still working")
	}

	if _, err := p.Renew(ctx, card.TaskID, proof2); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Move(ctx, "", card.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "done test", Decision: "user"}, &proof2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.gc(api.ServerGCRequest{OlderThan: "48h", LogKeep: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if hasReclaimReceipt() {
		t.Fatalf("gc kept expired reclaim receipt of terminal card: %v", receiptFiles(t, f.s, "demo"))
	}
}

func TestServerGCProjectStoreRollsBackAtomically(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	p := gcProject(t, f, "demo")
	ctx := t.Context()
	baseNow := f.clock.now()
	expiredSubj, err := publicationRosterDir("pub-atomic", "host-a", api.PublicationRosterBinding{Digest: rosterDigestHex('a'), Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	var taskID string
	runID := "run-atomic-1"
	batchID := "batch-atomic-1"
	if err := p.writeTx(ctx, func(tx *board.Tx) error {
		created, err := tx.NewTask(board.NewTaskInput{Kind: "chore", Slug: "atomic-gc", Title: "Atomic GC task", Language: "en", Large: true})
		if err != nil {
			return err
		}
		taskID = created.Entry.TaskID
		snap, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		filled := strings.ReplaceAll(snap.Text, "<FILL_IN>", "filled for atomic gc test")
		filled = strings.Replace(filled, "- TASK_BRANCH:", "- TASK_BRANCH: kander-task/demo/"+taskID+"/g1", 1)
		filled = strings.Replace(filled, "## DISCUSSION", "## DISCUSSION\n\nSELF_REVIEW: looks good\nCARD_REVIEW: approved", 1)
		if err := tx.UpdateDocumentFull(taskID, board.UpdateOptions{
			Document:         "spec.md",
			Text:             filled,
			ExpectedRevision: snap.Revision,
		}); err != nil {
			return err
		}
		snap, err = tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		if err := tx.UpdateDocumentFull(taskID, board.UpdateOptions{
			Document:         "report.md",
			Text:             "# Report\n\nDone.\n",
			ExpectedRevision: snap.Revision,
		}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "todo", board.MoveOptions{}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "working", board.MoveOptions{Owner: "codex"}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "review", board.MoveOptions{}); err != nil {
			return err
		}
		plan := board.ReviewPlan{
			Schema:  1,
			PlanID:  "plan-atomic",
			Author:  "agent-1",
			Basis:   "test",
			CWD:     "/repo",
			TaskIDs: []string{taskID},
			Batches: []board.ReviewPlanBatch{{
				BatchID:      batchID,
				TaskIDs:      []string{taskID},
				Base:         strings.Repeat("a", 40),
				TargetCommit: strings.Repeat("b", 40),
				Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
			}},
		}
		if err := tx.CreateReviewPlanFull(plan, nil); err != nil {
			return err
		}
		cleanReport := []byte("```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")
		run, _, err := tx.PrepareReviewRunFull(board.ReviewInput{
			RunID:          runID,
			BatchID:        batchID,
			TaskIDs:        []string{taskID},
			Role:           "PMQA",
			Reviewer:       "codex",
			Model:          "model",
			Effort:         "high",
			CWD:            "/repo",
			ReportLanguage: "en",
			Base:           strings.Repeat("a", 40),
			Commit:         strings.Repeat("b", 40),
		}, nil, nil, nil, map[string][]byte{"task-context.md": []byte("task context\n"), "review-context.md": []byte("review context\n")}, "2.0.0")
		if err != nil {
			return err
		}
		if err := tx.PutGroupDocument("00000000-review-archive-group", "runs/"+runID+"/inputs/prompt.txt", []byte("large prompt payload")); err != nil {
			return err
		}
		run.LaunchStatus = "started"
		run.ExecutionStatus = "ok"
		run.FinishedAt = baseNow.Format(time.RFC3339Nano)
		if _, err := tx.FinalizeUploadedReview(run, cleanReport, map[string][]byte{"output.raw": []byte("large output payload")}); err != nil {
			return err
		}
		if _, err := tx.PublishReviewRunFull(runID); err != nil {
			return err
		}
		if err := tx.AssignReviewFindings(board.ReviewAssignment{
			RunID:   runID,
			BatchID: batchID,
			Author:  "agent-1",
			Basis:   "zero findings",
			Items:   map[string][]string{},
		}); err != nil {
			return err
		}
		view, err := tx.ReadReviewBatchView(batchID)
		if err != nil {
			return err
		}
		closeReq := board.ReviewCloseRequest{
			BatchID:          batchID,
			ExpectedRevision: 1,
			ViewHash:         board.ReviewViewDigest(view),
			Author:           "agent-1",
			Roles: map[string]board.ReviewRoleConclusion{
				"PMQA": {RunID: runID, PassedAt: strings.Repeat("b", 40), Basis: "zero findings"},
			},
		}
		edges, _, err := board.ReviewClosureEdges(view, closeReq)
		if err != nil {
			return err
		}
		if _, err := tx.CloseReviewBatchFull(closeReq, board.ReviewGitEvidence{
			CWD:        "/repo",
			Head:       strings.Repeat("b", 40),
			VerifiedAt: baseNow.Format(time.RFC3339Nano),
			Edges:      edges,
		}); err != nil {
			return err
		}
		if err := tx.ExtendReviewPlanFull(board.ReviewPlanExtension{
			PlanID:           "plan-atomic",
			ExpectedRevision: 1,
			Author:           "agent-1",
			Basis:            "seal plan",
			Seal:             true,
		}, nil); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "done", board.MoveOptions{Result: "completed"}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "archived", board.MoveOptions{Decision: "user", Reason: "archived for gc"}); err != nil {
			return err
		}
		recBytes, err := json.Marshal(receipt{
			Schema:    receiptSchema,
			Key:       "atomic-rec",
			Operation: "put:" + taskID,
			Digest:    "abc",
			Status:    receiptDone,
			HTTP:      http.StatusOK,
			Body:      json.RawMessage(`{"ok":true}`),
			CreatedAt: baseNow,
		})
		if err != nil {
			return err
		}
		if err := tx.PutReceipt(board.StoredReceipt{
			ReceiptKey:     "atomic-rec.json",
			IdempotencyKey: "atomic-rec",
			Operation:      "put:" + taskID,
			Digest:         "abc",
			Status:         receiptDone,
			HTTPStatus:     http.StatusOK,
			Body:           []byte(`{"ok":true}`),
			Payload:        recBytes,
			CreatedAt:      baseNow.Format(time.RFC3339Nano),
		}); err != nil {
			return err
		}
		return tx.PutRosterPart(rosterKindPublication, expiredSubj, 0, []byte(`{"digest":"`+rosterDigestHex('a')+`"}`))
	}); err != nil {
		t.Fatal(err)
	}

	f.clock.advance(48 * time.Hour)
	dry, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: true, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil || dry.Incomplete() || len(dry.Projects) != 1 ||
		dry.Projects[0].Compaction.Runs != 1 || dry.Projects[0].Receipts.Files != 1 || dry.Projects[0].Rosters.Rosters != 1 {
		t.Fatalf("dry-run must find all three eligible GC targets: %+v err=%v", dry, err)
	}

	prevHook := gcBeforeCommit
	t.Cleanup(func() { gcBeforeCommit = prevHook })
	gcBeforeCommit = func() error { return errors.New("injected commit failure") }

	failed, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil || !failed.Incomplete() || len(failed.Projects) != 1 ||
		!slices.Contains(failed.Projects[0].Errors, "injected commit failure") ||
		failed.Projects[0].Compaction.Runs != 0 || failed.Projects[0].Receipts.Files != 0 || failed.Projects[0].Rosters.Rosters != 0 {
		t.Fatalf("failed single-tx GC must report error without staged counts: %+v err=%v", failed, err)
	}

	if err := p.readTx(ctx, func(r *board.ReadTx) error {
		receipts, err := r.ListReceipts()
		if err != nil || len(receipts) != 1 {
			t.Fatalf("receipts after rollback = %d err=%v, want 1", len(receipts), err)
		}
		parts, err := r.ListAllRosterParts()
		if err != nil || len(parts) != 1 {
			t.Fatalf("rosters after rollback = %d err=%v, want 1", len(parts), err)
		}
		dryAfterRollback, err := r.DryRunCompactReviewRuns(board.CompactionOptions{OlderThan: time.Hour, Now: f.clock.now(), DryRun: true})
		if err != nil || len(dryAfterRollback.Runs) != 1 {
			t.Fatalf("review run must still be uncompacted after rollback: %+v err=%v", dryAfterRollback, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	gcBeforeCommit = nil
	applied, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil || applied.Incomplete() || len(applied.Projects) != 1 ||
		applied.Projects[0].Compaction.Runs != 1 || applied.Projects[0].Receipts.Files != 1 || applied.Projects[0].Rosters.Rosters != 1 {
		t.Fatalf("clean single-tx GC must commit all three targets: %+v err=%v", applied, err)
	}
}

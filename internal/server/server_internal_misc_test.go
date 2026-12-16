package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestServerCloseWithConcurrentTaskRequests(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	entered, release := make(chan struct{}), make(chan struct{})
	releaseWrite := sync.OnceFunc(func() { close(release) })
	var once sync.Once
	s, err := Open(Options{DataDir: dir, Logger: quietIndexLogger()})
	testassert.NoErr(t, err)

	s.createFault = func(api.Task) {
		once.Do(func() {
			close(entered)
			<-release
		})
	}
	t.Cleanup(func() { _ = s.Close() })
	defer releaseWrite()
	info, _, err := s.register(api.RegisterProject{Name: "demo"})
	testassert.NoErr(t, err)

	handler := s.Handler()
	request := func(method, key, body string) <-chan *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), method, "/api/v1/projects/"+info.ID+"/tasks", strings.NewReader(body))
		r.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		r.Header.Set(api.HeaderIdempotencyKey, key)
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			done <- w
		}()
		return done
	}
	active := request(http.MethodPost, "active-write", `{"type":"chore","slug":"active","title":"Active write"}`)
	waitFor(t, entered, "active write in authorize")
	closed := make(chan error, 2)
	go func() { closed <- s.Close() }()
	waitFor(t, s.shutdown.Done(), "Close starting")
	go func() { closed <- s.Close() }()
	other, err := Open(Options{DataDir: dir, Logger: quietIndexLogger()})
	if err == nil {
		_ = other.Close()
	}
	testassert.ErrIs(t, err, ErrDataDirInUse, "Open during Close: %v, want ErrDataDirInUse", err)

	releaseWrite()
	for range 2 {
		testassert.NoErr(t, waitFor(t, closed, "Close after write release"))
	}
	w := waitFor(t, active, "active write response")
	testassert.False(t, w.Code != http.StatusCreated && w.Code != http.StatusServiceUnavailable, "active request: %d %s", w.Code, w.Body)
	testassert.False(t, w.Code == http.StatusServiceUnavailable && !containsErrorCode(w, api.CodeNotReady), "unexpected error response: %d %s", w.Code, w.Body)

	var count int
	err = board.WithReadOnlySnapshot(info.BoardPath, func(r *board.ReadTx) error {
		v, e := r.BoardView()
		count = len(v.Entries)
		return e
	})
	testassert.NoErr(t, err)
	testassert.False(t, w.Code == http.StatusCreated && count != 1, "expected 1 task in sqlite, got %d", count)
}

func TestServerCloseRejectsDirectRegistration(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s, err := Open(Options{DataDir: dir, Logger: quietIndexLogger()})
	testassert.NoErr(t, err)
	testassert.NoErr(t, s.Close())

	expectCode(t, testassert.ErrOf3(s.register(api.RegisterProject{Name: "late"})), api.CodeNotReady)

	if _, err := os.Stat(projectRoot(dir, "late")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("register after Close left a project directory: %v", err)
	}
}

func TestOnlineImportRoutesSourceRemarks(t *testing.T) {
	source := v1Board(t)
	var fallback []string
	old := board.Remark
	board.Remark = func(code, _ string) { fallback = append(fallback, code) }
	t.Cleanup(func() { board.Remark = old })

	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, nil))
	s, err := Open(Options{DataDir: FastTempDir(t), Logger: logger, Remarks: func(code, text string) {
		logger.Info("board remark", "code", code, "text", strings.TrimRight(text, "\r\n"))
	}})
	testassert.NoErr(t, err)

	t.Cleanup(func() {
		testassert.CheckNoErr(t, s.Close())
	})
	testassert.NoErr(t, testassert.ErrOf3(s.register(api.RegisterProject{Name: "online"})))

	output.Reset()
	h := httptest.NewServer(s.Handler())
	t.Cleanup(h.Close)
	testassert.NoErr(t, testassert.ErrOf(onlineImport(t, s, h.URL, api.ImportRequest{Project: "online", From: source})))

	h.Close()
	const partitioned = "board_journal_partitioned"
	if got := output.String(); strings.Contains(got, `code=`+partitioned) || len(fallback) != 0 {
		t.Fatalf("read-only v1 import must not run writable recovery remarks: fallback %v, log:\n%s", fallback, got)
	}
	info, err := s.projectByName("online")
	testassert.NoErr(t, err)

	output.Reset()
	board.EmitRemark(info.BoardPath, partitioned, "routed remark\n")
	if got := output.String(); strings.Count(got, `msg="board remark" code=`+partitioned) != 1 || len(fallback) != 0 {
		t.Fatalf("project remark not routed to its instance: fallback %v, log:\n%s", fallback, got)
	}
	testassert.NoErr(t, s.Close())

	board.EmitRemark(info.BoardPath, partitioned, "fallback remark\n")
	testassert.True(t, slices.Equal(fallback, []string{partitioned}), "project remark sink outlived Close: fallback %v", fallback)
}

func TestStandaloneProjectOpenAndOfflineImportUseBoardRemark(t *testing.T) {
	source := v1Board(t)
	var fallback []string
	old := board.Remark
	board.Remark = func(code, _ string) { fallback = append(fallback, code) }
	t.Cleanup(func() { board.Remark = old })
	options := Options{DataDir: FastTempDir(t), Logger: slog.New(slog.DiscardHandler)}
	s, err := Open(options)
	testassert.NoErr(t, err)

	if _, _, err := s.register(api.RegisterProject{Name: "offline"}); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	testassert.NoErr(t, s.Close())

	const partitioned = "board_journal_partitioned"
	fallback = nil
	s, err = Open(options)
	testassert.NoErr(t, err)

	t.Cleanup(func() {
		testassert.CheckNoErr(t, s.Close())
	})
	testassert.NoErr(t, testassert.ErrOf(s.ImportWithProgress(t.Context(), "offline", "", source, func(api.ImportProgress) {
	})))
	testassert.Eq(t, len(fallback), 0, "read-only offline v1 import must not run writable recovery remarks: %v", fallback)

	info, err := s.projectByName("offline")
	testassert.NoErr(t, err)

	board.EmitRemark(info.BoardPath, partitioned, "standalone remark\n")
	testassert.True(t, slices.Equal(fallback, []string{partitioned}), "standalone project without Options.Remarks bypassed board.Remark: %v", fallback)
}

func TestRecordHeartbeatCapsRecentWorkers(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	s, h := openTest(t, FastTempDir(t), func() time.Time { return at })
	defer func() { h.Close(); s.Close() }()

	const clientID = "c-000000000001-hostb"
	total := maxRecentWorkers + 3
	for i := range total {
		hb := api.HostHeartbeat{ClientID: clientID, Name: "hostb", WorkerID: fmt.Sprintf("w-%02d", i), Version: "test"}
		testassert.NoErr(t, testassert.ErrOf(s.recordHeartbeat(hb)))

		at = at.Add(time.Second)
	}

	record, ok := s.hostByClient(clientID)
	testassert.True(t, ok, "host not recorded")

	var want []string
	for i := total - maxRecentWorkers; i < total; i++ {
		want = append(want, fmt.Sprintf("w-%02d", i))
	}
	if got := slices.Sorted(maps.Keys(record.RecentWorkers)); !slices.Equal(got, want) {
		t.Fatalf("recent workers = %v, want %v", got, want)
	}
}

func TestTaskListFiltersSearchAndKeysetPagination(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	c, _ := client.New(h.URL, "host-a")
	info, err := c.Register(t.Context(), "demo", "")
	testassert.NoErr(t, err)

	p := c.Project(info.ID)
	makeTask := func(slug, title, submitter, assignee, group string) api.Task {
		t.Helper()
		task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: slug, Title: title, Submitter: submitter})
		testassert.NoErr(t, err)

		if group != "" {
			text := strings.Replace(task.Text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
			task, err = p.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
			testassert.NoErr(t, err)
		}
		if assignee != "" {
			task, err = p.Assign(t.Context(), "", task.TaskID, api.Assign{Assignee: assignee})
			testassert.NoErr(t, err)
		}
		return task
	}
	const group = "20261125-release-group"
	chinese := makeTask("login-zh", `登录页改版 "100%_done"`, "lin", "mika", group)
	english := makeTask("login-en", "Redesign the Login page", "lin", "mika", "")
	other := makeTask("other", "Shipping times", "lee", "max", group)
	testassert.NoErr(t, testassert.ErrOf(p.SetDecisionMode(t.Context(), "", other.TaskID, api.SetDecisionMode{Mode: api.DecisionModeAssignee})))

	zulu := makeTask("zulu", "Console login", "lee", "", "")
	differentState := makeTask("trash", "Obsolete login screen", "lee", "", "")
	testassert.NoErr(t, testassert.ErrOf(p.Move(t.Context(), "", differentState.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "test", Decision: "discard fixture"}, nil)))

	for _, tc := range []struct {
		name  string
		query api.TaskListOptions
		want  []string
	}{
		{"assignee", api.TaskListOptions{Assignee: "mika"}, []string{chinese.TaskID, english.TaskID}},
		{"submitter", api.TaskListOptions{Submitter: "lin"}, []string{chinese.TaskID, english.TaskID}},
		{"group", api.TaskListOptions{Group: group}, []string{chinese.TaskID, other.TaskID}},
		{"assignee mode", api.TaskListOptions{DecisionMode: api.DecisionModeAssignee, Group: group}, []string{other.TaskID}},
		{"leader mode", api.TaskListOptions{DecisionMode: api.DecisionModeLeader, Group: group}, []string{chinese.TaskID}},
		{"english substring", api.TaskListOptions{State: "backlog", Search: "OGiN"}, []string{english.TaskID, zulu.TaskID}},
		{"chinese trigram", api.TaskListOptions{Search: "登录页"}, []string{chinese.TaskID}},
		{"short substring", api.TaskListOptions{Search: "登录"}, []string{chinese.TaskID}},
		{"literal FTS query", api.TaskListOptions{Search: `"100%_`}, []string{chinese.TaskID}},
		{"literal LIKE wildcards", api.TaskListOptions{Search: "%_"}, []string{chinese.TaskID}},
		{"combined", api.TaskListOptions{State: "backlog", Assignee: "mika", Submitter: "lin", Group: group, Search: "登录页"}, []string{chinese.TaskID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := p.ListWithOptions(t.Context(), tc.query)
			testassert.NoErr(t, err)

			var ids []string
			for _, row := range out.Tasks {
				ids = append(ids, row.TaskID)
			}
			testassert.True(t, slices.Equal(slices.Sorted(slices.Values(ids)), slices.Sorted(slices.Values(tc.want))), "query matched %v, want %v", ids, tc.want)
		})
	}
	all, err := p.List(t.Context(), "")
	testassert.False(t, err != nil || len(all.Tasks) != 5 || all.NextCursor != "", "unpaginated list: %+v %v", all, err)

	var paginated []api.TaskSummary
	q := api.TaskListOptions{Limit: 2}
	for page := range 3 {
		out, err := p.ListWithOptions(t.Context(), q)
		testassert.NoErr(t, err)
		testassert.False(t, out.Cursor != all.Cursor || (out.NextCursor == "") != (page == 2) || len(out.Tasks) != min(2, 5-2*page), "page %d: %+v", page+1, out)

		if page == 0 {
			expectCode(t, testassert.ErrOf(p.ListWithOptions(t.Context(), api.TaskListOptions{Limit: 2, State: "trash", Cursor: out.NextCursor})), api.CodeInvalidRequest)
			expectCode(t, testassert.ErrOf(p.ListWithOptions(t.Context(), api.TaskListOptions{Limit: 2, DecisionMode: api.DecisionModeLeader, Cursor: out.NextCursor})), api.CodeInvalidRequest)
		}
		paginated = append(paginated, out.Tasks...)
		q.Cursor = out.NextCursor
	}
	testassert.DeepEq(t, paginated, all.Tasks, "paged order %v differs from unpaginated order %v", paginated, all.Tasks)

	project, _ := s.project(info.ID)
	testassert.NoErr(t, project.checkIndex(t.Context()))

	for _, invalid := range []string{"limit=0", "limit=1001", "limit=z", "cursor=opaque", "limit=2&cursor=!", "limit=2&limit=3", "q=%00", "decision_mode=", "decision_mode=other", "decision_mode=leader&decision_mode=assignee"} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/projects/"+info.ID+"/tasks?"+invalid, nil)
		r.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		testassert.CheckFalse(t, w.Code != http.StatusBadRequest || !containsErrorCode(w, api.CodeInvalidRequest), "invalid query %q returned %d %s", invalid, w.Code, w.Body)
	}
}

var legacyCreatedLineRe = regexp.MustCompile(`(?m)^- CREATED_AT:.*$`)

func legacyForm(text string) string {
	text = legacyCreatedLineRe.ReplaceAllString(text, "- 创建时间: 2026-09-06 23:30")
	text = strings.Replace(text, "- SIZE: small\n", "", 1)
	for _, pair := range [][2]string{{"- TYPE:", "- 类型:"}, {"- OWNER:", "- 负责人:"}, {"- RESULT:", "- 结果:"}, {"## GOAL", "## 任务目标"}, {"## DISCUSSION", "## 讨论与决策"}, {"<FILL_IN>", "<填写>"}} {
		text = strings.ReplaceAll(text, pair[0], pair[1])
	}
	return text
}

func TestImportedLegacyCardIsReadWithEnglishNames(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	matches, err := filepath.Glob(filepath.Join(source, "backlog", "*", "spec.md"))
	testassert.False(t, err != nil || len(matches) != 1, "backlog fixture: %v %v", matches, err)

	id := filepath.Base(filepath.Dir(matches[0]))
	editSpec(t, source, "backlog", id, legacyForm)
	original, err := os.ReadFile(matches[0])
	testassert.NoErr(t, err)

	_, before, err := snapshotTree(source)
	testassert.NoErr(t, err)

	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	result, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || result.Existing || len(result.DefaultedSize) != 1 || result.DefaultedSize[0] != id, "import: %+v %v", result, err)

	if _, after, _ := snapshotTree(source); after != before {
		t.Fatal("the source board must stay byte-identical")
	}
	proj, err := s.project(result.Project.ID)
	testassert.NoErr(t, err)

	published, found := readProjectDoc(t, proj, id, "spec.md")
	testassert.True(t, found, "spec.md not found in project store")

	want := board.DefaultedSizeText(string(original))
	testassert.False(t, string(published) != want || len(published) != len(original)+len("- SIZE: large\n"), "the imported card differs from the source by more than the inserted SIZE line:\n%s", published)

	c, _ := client.New(h.URL, "host-b")
	p := c.Project(result.Project.ID)
	shown, err := p.Show(t.Context(), id)
	testassert.NoErr(t, err)

	for _, name := range []string{"## GOAL", "## DISCUSSION", "- TYPE: Feature", "<FILL_IN>"} {
		testassert.Contains(t, shown.Text, name, "show lacks %q:\n%s", name, shown.Text)
	}
	testassert.False(t, strings.ContainsAny(shown.Text, "类型任务目标讨论与决策填写负责人") || board.MetadataFrom(shown.Text, board.FieldSize) != "large" || board.MetadataFrom(shown.Text, board.FieldCreatedAt) != "2026-09-06 23:30", "show carries Chinese schema names or misses a field:\n%s", shown.Text)

	doc, err := p.Document(t.Context(), id, "spec.md")
	testassert.False(t, err != nil || doc.Text != shown.Text, "the spec document differs from show: %v\n%s", err, doc.Text)

	snapshot, err := p.Snapshot(t.Context(), api.SnapshotQuery{})
	testassert.NoErr(t, err)

	restored, err := board.RestoreView(snapshot.View)
	testassert.NoErr(t, err)

	if text, err := restored.Document(id); err != nil || text != shown.Text {
		t.Fatalf("the restored view differs from show: %v\n%s", err, text)
	}
	if disk, found := readProjectDoc(t, proj, id, "spec.md"); !found || string(disk) != want {
		t.Fatalf("reading a legacy card must not write it: found=%v", found)
	}

	text := strings.Replace(shown.Text, "## DISCUSSION\n", "## DISCUSSION\n\n- 结果: x\n", 1)
	testassert.NoErr(t, testassert.ErrOf(p.PutDocument(t.Context(), "", id, api.Document{Path: "spec.md", Text: text, ExpectedRevision: shown.Revision}, nil)), "update")

	disk, found := readProjectDoc(t, proj, id, "spec.md")
	testassert.False(t, !found || !strings.Contains(string(disk), "## GOAL") || strings.Contains(string(disk), "## 任务目标") || strings.Count(string(disk), "- 结果: x") != 1, "the update must store English schema names: found=%v\n%s", found, disk)
}

func TestBodyFieldLinesDoNotChangeCardMetadataOnTheServer(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	p, id := prepareTodo(t, h.URL)
	shown, err := p.Show(t.Context(), id)
	testassert.NoErr(t, err)

	text := strings.Replace(shown.Text, "## DISCUSSION\n", "## DISCUSSION\n\n- RESULT: x\n- OWNER: x\n- 结果: y\n", 1)
	updated, err := p.PutDocument(t.Context(), "", id, api.Document{Path: "spec.md", Text: text, ExpectedRevision: shown.Revision}, nil)
	testassert.NoErr(t, err, "update")

	for _, field := range []string{board.FieldResult, board.FieldOwner} {
		if value := board.MetadataFrom(updated.Text, field); value != "" {
			t.Fatalf("%s read %q from the body", field, value)
		}
	}
	testassert.Contains(t, updated.Text, "- 结果: y", "the body line is lost:\n%s", updated.Text)
}

func postRecoveryConfirmation(t *testing.T, s *Server, project, key string, card api.Task) *httptest.ResponseRecorder {
	t.Helper()
	body := fmt.Sprintf(`{"expected_revision":%d,"confirmed_by":"Alice"}`, card.Revision)
	url := "/api/v1/projects/" + project + "/tasks/" + card.TaskID + "/confirm"
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(body))
	r.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	r.Header.Set(api.HeaderClientID, "host-a")
	r.Header.Set(api.HeaderIdempotencyKey, key)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func prepareRequestCard(t *testing.T, url string) (*client.Project, api.Task) {
	t.Helper()
	c, err := client.New(url, "host-a")
	testassert.NoErr(t, err)

	info, err := c.Register(t.Context(), "demo", "")
	testassert.NoErr(t, err)

	p := c.Project(info.ID)
	card, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "confirm-recovery", Title: "Confirmation recovery", Description: "Original request"})
	testassert.NoErr(t, err)

	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	card, err = p.PutDocument(t.Context(), "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
	testassert.NoErr(t, err)

	return p, card
}

func TestRequestMoveDoesNotReplayAnIndependentConfirmation(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, card := prepareRequestCard(t, h.URL)
	proj, err := s.project(p.ID())
	testassert.NoErr(t, err)

	const key = "interrupted-request-move"
	op := "move:" + card.TaskID
	move := api.Move{State: "todo", ExpectedRevision: &card.Revision}
	testassert.NoErr(t, writeJSON(proj.root, scopedReceiptPath(op, key, ""), receipt{Schema: receiptSchema, Key: key, Operation: op, Digest: requestDigest(op, move), Status: receiptPending}))

	confirmed, err := p.Confirm(t.Context(), "independent-confirmation", card.TaskID, api.Confirm{ExpectedRevision: card.Revision, ConfirmedBy: "Alice"})
	testassert.False(t, err != nil || confirmed.State != "todo", "independent confirmation returned state %s, %v", confirmed.State, err)

	_, err = p.Move(t.Context(), key, card.TaskID, move, nil)
	expectCode(t, err, api.CodeRevisionConflict)

	after, err := p.Show(t.Context(), card.TaskID)
	testassert.False(t, err != nil || after.OperationID != confirmed.OperationID || after.Revision != confirmed.Revision || after.Text != confirmed.Text, "retry changed the confirmation: operation=%q, revision=%d, err=%v", after.OperationID, after.Revision, err)
}

func TestConfirmPublishesOnceWhenReceiptReadFails(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, card := prepareRequestCard(t, h.URL)
	proj, err := s.project(p.ID())
	testassert.NoErr(t, err)

	cursor := mustHeadCursor(t, s.events)
	const key = "confirm-with-uncertain-response"
	rel := scopedReceiptPath(confirmOperation+card.TaskID, key, "")
	var injected bool
	proj.receiptReadFault = func(path string) error {
		if path == rel && !injected {
			injected = true
			return io.ErrUnexpectedEOF
		}
		return nil
	}
	first := postRecoveryConfirmation(t, s, p.ID(), key, card)
	var failure api.Error
	testassert.False(t, !injected || first.Code != http.StatusInternalServerError || json.Unmarshal(first.Body.Bytes(), &failure) != nil || failure.Code != api.CodeInternal, "fault=%t, confirmation returned HTTP %d: %.200s, want 500 internal", injected, first.Code, first.Body.String())

	saved, found, err := proj.readReceipt(rel)
	testassert.False(t, err != nil || !found || saved.Status != receiptDone || saved.HTTP != http.StatusOK, "confirmation must have committed its success receipt: status=%q, HTTP=%d, found=%t, err=%v", saved.Status, saved.HTTP, found, err)

	checkEvent := func(phase string) {
		t.Helper()
		page, err := p.Events(t.Context(), cursor, 0)
		if err != nil || page.Reset || len(page.Events) != 1 {
			t.Errorf("%s: old cursor did not see exactly one event: %+v, %v", phase, page, err)
			return
		}
		e := page.Events[0]
		testassert.CheckFalse(t, e.Kind != api.EventTaskChanged || e.TaskID != card.TaskID || e.State != "todo" || e.Revision != card.Revision+1, "%s: wrong confirmation event: %+v", phase, e)
	}
	checkEvent("after the response error")
	retry := postRecoveryConfirmation(t, s, p.ID(), key, card)
	testassert.False(t, retry.Code != http.StatusOK || retry.Body.String() != string(saved.Body)+"\n", "same-process retry did not return the original response: HTTP %d: %.200s", retry.Code, retry.Body.String())

	checkEvent("after replay")
}

package server

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server/taskindex"
)

// independentScanTasks performs an independent authoritative file-scan query
// directly from p.scanIndex (bypassing SQLite) and applies the exact same
// filtering, case-insensitive substring matching, sorting, and clock-driven
// claim standing projection as GET .../tasks.
func independentScanTasks(t *testing.T, p *project, opts api.TaskListOptions, now time.Time) []api.TaskSummary {
	t.Helper()
	rows, _, err := p.scanIndex(t.Context())
	if err != nil {
		t.Fatalf("independent scanIndex: %v", err)
	}
	var filtered []taskindex.Row
	for _, r := range rows {
		s := r.Summary
		if opts.State != "" && s.State != opts.State {
			continue
		}
		if opts.Assignee != "" && s.Assignee != opts.Assignee {
			continue
		}
		if opts.Submitter != "" && s.Submitter != opts.Submitter {
			continue
		}
		if opts.Group != "" && s.TaskGroup != opts.Group {
			continue
		}
		if opts.DecisionMode != "" && s.DecisionMode != opts.DecisionMode {
			continue
		}
		if opts.Search != "" && !strings.Contains(strings.ToLower(s.Title), strings.ToLower(opts.Search)) {
			continue
		}
		filtered = append(filtered, r)
	}
	slices.SortFunc(filtered, func(a, b taskindex.Row) int {
		if c := cmp.Compare(a.StateRank, b.StateRank); c != 0 {
			return c
		}
		if c := cmp.Compare(b.Summary.Time, a.Summary.Time); c != 0 {
			return c
		}
		return cmp.Compare(b.Summary.TaskID, a.Summary.TaskID)
	})
	out := make([]api.TaskSummary, 0, len(filtered))
	for _, r := range filtered {
		s := r.Summary
		if r.Claim != nil {
			s.Claim = visibleClaim(*r.Claim, now)
		}
		out = append(out, s)
	}
	return out
}

func assertListMatchesFileScan(t *testing.T, label string, projClient *client.Project, proj *project, opts api.TaskListOptions, now time.Time) api.TaskList {
	t.Helper()
	got, err := projClient.ListWithOptions(t.Context(), opts)
	if err != nil {
		t.Fatalf("%s: ListWithOptions(%+v): %v", label, opts, err)
	}
	want := independentScanTasks(t, proj, opts, now)
	if !reflect.DeepEqual(got.Tasks, want) {
		t.Fatalf("%s: SQLite list != independent file scan for %+v:\n got (%d): %+v\nwant (%d): %+v",
			label, opts, len(got.Tasks), got.Tasks, len(want), want)
	}
	return got
}

// TestTaskIndexRefinementFiltersSearchPaginationAndClock verifies that SQLite
// taskindex agrees 1-to-1 with independent file scans across:
//   - all 5 exact filters (state, assignee, submitter, group, decision_mode)
//     and multi-filter combinations;
//   - <3-rune LIKE escaping (%, _, \) without wildcard leakage;
//   - >=3-rune FTS5 trigram search with quotes and Unicode/Chinese titles;
//   - multi-page keyset cursor pagination and cross-scope cursor refusal;
//   - clock crossing ExpiresAt rendering ClaimLapsed without mutating board files;
//   - embedded server.TaskAccess agreement.
func TestTaskIndexRefinementFiltersSearchPaginationAndClock(t *testing.T) {
	var clock indexTestClock
	clock.seconds.Store(time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC).Unix())

	s, h := openTest(t, t.TempDir(), clock.now)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	c, err := client.New(h.URL, "host-refine")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(t.Context(), "demo-idx", "git@example.invalid:demo-idx.git")
	if err != nil {
		t.Fatal(err)
	}
	pc := c.Project(info.ID)
	proj, err := s.project(info.ID)
	if err != nil {
		t.Fatal(err)
	}

	type seedSpec struct {
		slug      string
		title     string
		submitter string
		assignee  string
		group     string
		mode      api.DecisionMode
		toTodo    bool
		claim     bool
	}
	seeds := []seedSpec{
		{slug: "pct", title: "Discount 50% off banner", submitter: "alice", assignee: "bob", group: "20261211-alpha-group", mode: api.DecisionModeLeader, toTodo: true, claim: true},
		{slug: "under", title: "snake_case identifier fix", submitter: "alice", assignee: "carol", group: "20261211-alpha-group", mode: api.DecisionModeAssignee, toTodo: true},
		{slug: "slash", title: `Windows C:\temp path`, submitter: "dave", assignee: "bob", group: "20261211-beta-group", mode: api.DecisionModeLeader, toTodo: true},
		{slug: "quote", title: `Handle "quoted" phrase safely`, submitter: "dave", assignee: "carol", group: "20261211-beta-group", mode: api.DecisionModeAssignee},
		{slug: "cjk1", title: "统一工作流状态机验证测试", submitter: "erin", assignee: "bob", group: "20261211-alpha-group", mode: api.DecisionModeLeader, toTodo: true},
		{slug: "cjk2", title: "索引重建一致性中文检查", submitter: "erin", assignee: "frank", group: "20261211-beta-group", mode: api.DecisionModeAssignee},
		{slug: "plain", title: "Plain ordinary backlog item", submitter: "alice", assignee: "frank", group: "", mode: api.DecisionModeLeader},
	}

	var claimedID string
	var claimedExp time.Time
	createdIDs := make([]string, 0, len(seeds))

	for i, sp := range seeds {
		// Advance clock slightly so display_time ordering is strictly deterministic.
		clock.seconds.Add(5)
		task, err := pc.NewTask(t.Context(), "", api.NewTask{
			Type:      "chore",
			Slug:      sp.slug,
			Title:     sp.title,
			Submitter: sp.submitter,
		})
		if err != nil {
			t.Fatalf("seed[%d] NewTask: %v", i, err)
		}
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
		if sp.group != "" {
			text = strings.Replace(text, "- TYPE: chore\n", "- TYPE: chore\n- TASK_GROUP: "+sp.group+"\n", 1)
		}
		if text != task.Text {
			task, err = pc.PutDocument(t.Context(), "", task.TaskID, api.Document{
				Path:             "spec.md",
				Text:             text,
				ExpectedRevision: task.Revision,
			}, nil)
			if err != nil {
				t.Fatalf("seed[%d] update spec.md: %v", i, err)
			}
		}
		if sp.assignee != "" {
			task, err = pc.Assign(t.Context(), "", task.TaskID, api.Assign{Assignee: sp.assignee, ExpectedRevision: &task.Revision})
			if err != nil {
				t.Fatalf("seed[%d] Assign: %v", i, err)
			}
		}
		if sp.mode == api.DecisionModeAssignee {
			res, err := pc.SetDecisionMode(t.Context(), "", task.TaskID, api.SetDecisionMode{Mode: api.DecisionModeAssignee})
			if err != nil {
				t.Fatalf("seed[%d] SetDecisionMode: %v", i, err)
			}
			task.Revision = res.Revision
		}
		if sp.toTodo {
			task, err = pc.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
			if err != nil {
				t.Fatalf("seed[%d] move todo: %v", i, err)
			}
		}
		if sp.claim {
			grant, err := pc.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{
				BranchMode:  "main-develop",
				ClientID:    "host-refine",
				ExecutionID: "exec-idx-1",
				Owner:       "codex",
			})
			if err != nil {
				t.Fatalf("seed[%d] Claim: %v", i, err)
			}
			claimedID = task.TaskID
			claimedExp = grant.Claim.ExpiresAt
		}
		createdIDs = append(createdIDs, task.TaskID)
	}

	if err := proj.checkIndex(t.Context()); err != nil {
		t.Fatalf("initial checkIndex: %v", err)
	}

	// 1. All 5 exact filters + combinations.
	filterCases := []struct {
		name string
		opts api.TaskListOptions
	}{
		{"all", api.TaskListOptions{}},
		{"state=backlog", api.TaskListOptions{State: "backlog"}},
		{"state=todo", api.TaskListOptions{State: "todo"}},
		{"state=working", api.TaskListOptions{State: "working"}},
		{"assignee=bob", api.TaskListOptions{Assignee: "bob"}},
		{"assignee=carol", api.TaskListOptions{Assignee: "carol"}},
		{"submitter=alice", api.TaskListOptions{Submitter: "alice"}},
		{"submitter=erin", api.TaskListOptions{Submitter: "erin"}},
		{"group=alpha", api.TaskListOptions{Group: "20261211-alpha-group"}},
		{"group=beta", api.TaskListOptions{Group: "20261211-beta-group"}},
		{"decision_mode=leader", api.TaskListOptions{DecisionMode: api.DecisionModeLeader}},
		{"decision_mode=assignee", api.TaskListOptions{DecisionMode: api.DecisionModeAssignee}},
		{"combo state+group", api.TaskListOptions{State: "todo", Group: "20261211-alpha-group"}},
		{"combo assignee+mode", api.TaskListOptions{Assignee: "carol", DecisionMode: api.DecisionModeAssignee}},
		{"combo submitter+state+group", api.TaskListOptions{Submitter: "alice", State: "todo", Group: "20261211-alpha-group"}},
	}
	for _, tc := range filterCases {
		assertListMatchesFileScan(t, tc.name, pc, proj, tc.opts, clock.now())
	}

	// 2. < 3 rune LIKE escaping (%, _, \) must NOT act as SQL wildcards.
	likeCases := []struct {
		query   string
		wantLen int
	}{
		{query: "%", wantLen: 1},
		{query: "50%", wantLen: 1}, // 3 runes FTS5 check too
		{query: "_", wantLen: 1},
		{query: `\`, wantLen: 1},
		{query: `:\`, wantLen: 1},
		{query: "中文", wantLen: 1},
	}
	for _, lc := range likeCases {
		res := assertListMatchesFileScan(t, "search="+lc.query, pc, proj, api.TaskListOptions{Search: lc.query}, clock.now())
		if len(res.Tasks) != lc.wantLen {
			t.Fatalf("search %q returned %d tasks, want %d: %+v", lc.query, len(res.Tasks), lc.wantLen, res.Tasks)
		}
	}

	// 3. >= 3 rune FTS5 trigram search: quotes, Unicode/Chinese, case-insensitive ASCII.
	ftsCases := []struct {
		query   string
		wantLen int
	}{
		{query: `"quoted"`, wantLen: 1},
		{query: `quoted`, wantLen: 1},
		{query: `统一工作流`, wantLen: 1},
		{query: `中文检查`, wantLen: 1},
		{query: `SNAKE_CASE`, wantLen: 1},
		{query: `C:\temp`, wantLen: 1},
		{query: `nonexistent-phrase-xyz`, wantLen: 0},
	}
	for _, fc := range ftsCases {
		res := assertListMatchesFileScan(t, "fts="+fc.query, pc, proj, api.TaskListOptions{Search: fc.query}, clock.now())
		if len(res.Tasks) != fc.wantLen {
			t.Fatalf("FTS search %q returned %d tasks, want %d: %+v", fc.query, len(res.Tasks), fc.wantLen, res.Tasks)
		}
	}

	// 4. Multi-page keyset cursor pagination + cross-scope cursor refusal.
	var paged []api.TaskSummary
	var firstCursor string
	cursor := ""
	for page := 0; ; page++ {
		res, err := pc.ListWithOptions(t.Context(), api.TaskListOptions{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if len(res.Tasks) > 2 {
			t.Fatalf("page %d exceeded limit 2: got %d", page, len(res.Tasks))
		}
		paged = append(paged, res.Tasks...)
		if page == 0 {
			firstCursor = res.NextCursor
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
		if page > 10 {
			t.Fatal("pagination did not terminate")
		}
	}
	wantAll := independentScanTasks(t, proj, api.TaskListOptions{}, clock.now())
	if !reflect.DeepEqual(paged, wantAll) {
		t.Fatalf("concatenated paged list != file scan:\n got: %+v\nwant: %+v", paged, wantAll)
	}
	if firstCursor == "" {
		t.Fatal("expected non-empty first page cursor for 7 tasks with limit=2")
	}
	// Cross-scope cursor reuse MUST fail closed with CodeInvalidRequest.
	for name, wrongOpts := range map[string]api.TaskListOptions{
		"different state":   {State: "todo", Limit: 2, Cursor: firstCursor},
		"different group":   {Group: "20261211-alpha-group", Limit: 2, Cursor: firstCursor},
		"different search":  {Search: "Plain", Limit: 2, Cursor: firstCursor},
		"different mode":    {DecisionMode: api.DecisionModeAssignee, Limit: 2, Cursor: firstCursor},
		"different creator": {Submitter: "alice", Limit: 2, Cursor: firstCursor},
	} {
		if _, err := pc.ListWithOptions(t.Context(), wrongOpts); !api.IsCode(err, api.CodeInvalidRequest) {
			t.Fatalf("cross-scope cursor (%s) must return %s, got: %v", name, api.CodeInvalidRequest, err)
		}
	}

	// 5. Embedded server.TaskAccess agrees with authoritative file state for every seeded card.
	byID := make(map[string]api.TaskSummary, len(wantAll))
	for _, s := range wantAll {
		byID[s.TaskID] = s
	}
	for _, id := range createdIDs {
		meta := byID[id]
		acc, err := s.TaskAccess(t.Context(), info.ID, id)
		if err != nil {
			t.Fatalf("TaskAccess(%s): %v", id, err)
		}
		wantAcc := api.TaskAccess{
			Submitter:    meta.Submitter,
			Request:      meta.Request,
			Assignee:     meta.Assignee,
			DecisionMode: meta.DecisionMode,
			State:        meta.State,
			Revision:     meta.Revision,
		}
		if acc != wantAcc {
			t.Fatalf("TaskAccess(%s) = %+v, want %+v", id, acc, wantAcc)
		}
	}

	// 6. Controlled clock crossing ExpiresAt renders ClaimLapsed on GET .../tasks
	//    while agreeing 1-to-1 with independent file scan.
	beforeExpiry := assertListMatchesFileScan(t, "before expiry", pc, proj, api.TaskListOptions{State: "working"}, clock.now())
	if len(beforeExpiry.Tasks) != 1 || beforeExpiry.Tasks[0].TaskID != claimedID || beforeExpiry.Tasks[0].Claim == nil || beforeExpiry.Tasks[0].Claim.Status != api.ClaimActive {
		t.Fatalf("expected active claim before expiry: %+v", beforeExpiry.Tasks)
	}
	clock.seconds.Store(claimedExp.Unix())
	afterExpiry := assertListMatchesFileScan(t, "at expiry", pc, proj, api.TaskListOptions{State: "working"}, clock.now())
	if len(afterExpiry.Tasks) != 1 || afterExpiry.Tasks[0].Claim == nil || afterExpiry.Tasks[0].Claim.Status != api.ClaimLapsed {
		t.Fatalf("expected lapsed claim at ExpiresAt: %+v", afterExpiry.Tasks)
	}
}

// TestTaskIndexRefinementRebuildingFailClosedAndCorruptStartupRepair verifies:
//   - indexRebuilding=true via injected s.indexFault refuses BOTH GET .../tasks
//     (including filtered & paginated queries) and embedded server.TaskAccess
//     with CodeIndexRebuilding;
//   - after rebuild completes, both views match the independent file scan;
//   - truncating/corrupting index.sqlite and reopening repairs automatically
//     and restores exact SQLite-vs-file-scan agreement.
func TestTaskIndexRefinementRebuildingFailClosedAndCorruptStartupRepair(t *testing.T) {
	dir := t.TempDir()
	var clock indexTestClock
	clock.seconds.Store(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC).Unix())

	s, h := openTest(t, dir, clock.now)
	closed := false
	t.Cleanup(func() {
		if !closed {
			h.Close()
			_ = s.Close()
		}
	})
	c, err := client.New(h.URL, "host-fault")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(t.Context(), "demo-corrupt", "")
	if err != nil {
		t.Fatal(err)
	}
	pc := c.Project(info.ID)
	t1, err := pc.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "c1", Title: "故障注入与索引重建", Submitter: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := pc.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "c2", Title: "Second card 100% safe", Submitter: "bob"})
	if err != nil {
		t.Fatal(err)
	}

	reached, release := make(chan struct{}), make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	defer releaseOnce()
	var failed atomic.Bool
	var once sync.Once
	s.indexRetryDelay = func(int) time.Duration { return 5 * time.Millisecond }
	s.indexFault = func(_ *project, phase string) error {
		switch phase {
		case "update":
			if !failed.Swap(true) {
				return errors.New("injected SQLite update error")
			}
		case "reconcile":
			once.Do(func() { close(reached); <-release })
		}
		return nil
	}

	updated, err := pc.Assign(t.Context(), "inject-fault", t1.TaskID, api.Assign{Assignee: "carol", ExpectedRevision: &t1.Revision})
	if err != nil {
		t.Fatalf("assign during injected index fault should still commit to files: %v", err)
	}
	waitFor(t, reached, "rebuild worker reached reconcile")

	// While indexRebuilding=true, filtered GET .../tasks, search GET .../tasks, and server.TaskAccess MUST fail closed.
	for name, opts := range map[string]api.TaskListOptions{
		"unfiltered": {},
		"filtered":   {Assignee: "carol"},
		"search":     {Search: "索引重建"},
	} {
		errCh := make(chan error, 1)
		go func(o api.TaskListOptions) {
			_, err := pc.ListWithOptions(t.Context(), o)
			errCh <- err
		}(opts)
		if err := waitFor(t, errCh, "fail-closed "+name); !api.IsCode(err, api.CodeIndexRebuilding) {
			t.Fatalf("list (%s) during indexRebuilding = %v, want %s", name, err, api.CodeIndexRebuilding)
		}
	}
	accCh := make(chan error, 1)
	go func() {
		_, err := s.TaskAccess(t.Context(), info.ID, t1.TaskID)
		accCh <- err
	}()
	if err := waitFor(t, accCh, "TaskAccess fail-closed"); !api.IsCode(err, api.CodeIndexRebuilding) {
		t.Fatalf("TaskAccess during indexRebuilding = %v, want %s", err, api.CodeIndexRebuilding)
	}

	releaseOnce()
	s.indexWorkers.Wait()
	proj, err := s.project(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := proj.checkIndex(t.Context()); err != nil {
		t.Fatalf("checkIndex after rebuild: %v", err)
	}
	assertListMatchesFileScan(t, "after rebuild", pc, proj, api.TaskListOptions{Assignee: "carol"}, clock.now())
	acc, err := s.TaskAccess(t.Context(), info.ID, t1.TaskID)
	if err != nil || acc.Assignee != "carol" || acc.Revision != updated.Revision {
		t.Fatalf("TaskAccess after rebuild: %+v %v", acc, err)
	}

	// Corrupt index.sqlite with garbage bytes and reopen the server to verify startup repair.
	indexPath := filepath.Join(proj.root, "index.sqlite")
	h.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	closed = true
	if err := os.WriteFile(indexPath, []byte("corrupted-non-sqlite-header-payload"), 0o600); err != nil {
		t.Fatal(err)
	}

	s2, h2 := openTest(t, dir, clock.now)
	t.Cleanup(func() { h2.Close(); _ = s2.Close() })
	c2, err := client.New(h2.URL, "host-fault")
	if err != nil {
		t.Fatal(err)
	}
	pc2 := c2.Project(info.ID)
	proj2, err := s2.project(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := proj2.checkIndex(t.Context()); err != nil {
		t.Fatalf("checkIndex after corrupt startup repair: %v", err)
	}
	got := assertListMatchesFileScan(t, "repaired all", pc2, proj2, api.TaskListOptions{}, clock.now())
	if len(got.Tasks) != 2 {
		t.Fatalf("repaired task count = %d, want 2", len(got.Tasks))
	}
	gotSearch := assertListMatchesFileScan(t, "repaired chinese search", pc2, proj2, api.TaskListOptions{Search: "索引重建"}, clock.now())
	if len(gotSearch.Tasks) != 1 || gotSearch.Tasks[0].TaskID != t1.TaskID {
		t.Fatalf("repaired chinese search: %+v", gotSearch.Tasks)
	}
	gotPct := assertListMatchesFileScan(t, "repaired like escape", pc2, proj2, api.TaskListOptions{Search: "%"}, clock.now())
	if len(gotPct.Tasks) != 1 || gotPct.Tasks[0].TaskID != t2.TaskID {
		t.Fatalf("repaired LIKE escape: %+v", gotPct.Tasks)
	}
	acc2, err := s2.TaskAccess(t.Context(), info.ID, t1.TaskID)
	if err != nil || acc2.Assignee != "carol" || acc2.Revision != updated.Revision {
		t.Fatalf("TaskAccess after corrupt repair: %+v %v", acc2, err)
	}
	_ = context.Background()
}

package server

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

var independentStates = []string{"backlog", "todo", "working", "review", "done", "archived", "trash"}

type diskVersionRecord struct {
	Revision uint64 `json:"revision"`
}

type diskClaimRecord struct {
	Observation    *api.AgentObservation `json:"observation,omitempty"`
	ClientID       string                `json:"client_id"`
	ExecutionID    string                `json:"execution_id"`
	Owner          string                `json:"owner"`
	Generation     uint64                `json:"generation"`
	Status         string                `json:"status"`
	ExpiresAt      time.Time             `json:"expires_at"`
	RenewedAt      time.Time             `json:"renewed_at"`
	BranchSnapshot *api.BranchSnapshot   `json:"branch_snapshot,omitempty"`
}

func parseSpecMarkdown(text string) (title string, fields map[string]string) {
	fields = make(map[string]string)
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, "\r")
		if title == "" && strings.HasPrefix(line, "# ") {
			title = strings.TrimSpace(strings.TrimPrefix(line, "# "))
			continue
		}
		if strings.HasPrefix(line, "## ") {
			break
		}
		if strings.HasPrefix(line, "- ") {
			if k, v, ok := strings.Cut(strings.TrimPrefix(line, "- "), ":"); ok {
				key := strings.TrimSpace(k)
				if _, seen := fields[key]; !seen {
					fields[key] = strings.TrimSpace(v)
				}
			}
		}
	}
	return title, fields
}

func independentDisplayTime(state string, fields map[string]string) string {
	switch state {
	case "working", "review":
		if v := fields["STARTED_AT"]; v != "" {
			return v
		}
	case "done", "archived", "trash":
		if v := fields["FINISHED_AT"]; v != "" {
			return v
		}
		if v := fields["STARTED_AT"]; v != "" {
			return v
		}
	}
	return fields["CREATED_AT"]
}

func independentScanTasks(t *testing.T, p *project, opts api.TaskListOptions, now time.Time) []api.TaskSummary {
	t.Helper()
	type row struct {
		stateRank int
		summary   api.TaskSummary
	}
	var rows []row
	stateRankMap := map[string]int{}
	for i, s := range independentStates {
		stateRankMap[s] = i
	}
	if err := p.readTx(t.Context(), func(r *board.ReadTx) error {
		view, err := r.BoardView()
		if err != nil {
			return err
		}
		for taskID, entry := range view.Entries {
			rank, ok := stateRankMap[entry.State]
			if !ok {
				continue
			}
			specBytes, found, err := r.ReadDocument(taskID, "spec.md")
			if err != nil || !found {
				t.Fatalf("independent read spec.md (%s/%s): found=%v err=%v", entry.State, taskID, found, err)
			}
			title, fields := parseSpecMarkdown(string(specBytes))
			kind := strings.ToLower(fields["SIZE"])
			if kind == "" {
				kind = "small"
			}
			taskType := fields["TYPE"]
			if taskType == "" {
				taskType = "-"
			}
			mode := api.DecisionMode(strings.ToLower(fields["DECISION_MODE"]))
			if mode == "" {
				mode = api.DecisionModeLeader
			}
			taskRow, _, err := r.GetTaskRow(taskID)
			if err != nil {
				t.Fatalf("independent GetTaskRow (%s): %v", taskID, err)
			}
			summary := api.TaskSummary{
				TaskID:       taskID,
				Revision:     taskRow.Revision,
				Title:        title,
				State:        entry.State,
				Kind:         kind,
				Difficulty:   fields["DIFFICULTY"],
				Risk:         fields["RISK"],
				Scale:        fields["SCALE"],
				Type:         taskType,
				Session:      fields["SESSION"],
				Window:       fields["WINDOW"],
				TaskGroup:    fields["TASK_GROUP"],
				Owner:        fields["OWNER"],
				Submitter:    fields["SUBMITTER"],
				Request:      strings.EqualFold(fields["TYPE"], "request"),
				Assignee:     fields["ASSIGNEE"],
				DecisionMode: mode,
				CreatedAt:    fields["CREATED_AT"],
				StartedAt:    fields["STARTED_AT"],
				CompletedAt:  fields["FINISHED_AT"],
				Time:         independentDisplayTime(entry.State, fields),
				Result:       fields["RESULT"],
			}
			if rec, hasClaim, err := p.readClaimTx(r, taskID); err != nil {
				return err
			} else if hasClaim {
				status := rec.Status
				if status == api.ClaimActive && !now.Before(rec.ExpiresAt) {
					status = api.ClaimLapsed
				}
				summary.Claim = &api.ClaimView{
					Observation:    rec.Observation,
					ClientID:       rec.ClientID,
					ExecutionID:    rec.ExecutionID,
					Owner:          rec.Owner,
					Generation:     rec.Generation,
					Status:         status,
					ExpiresAt:      rec.ExpiresAt,
					RenewedAt:      rec.RenewedAt,
					BranchSnapshot: rec.BranchSnapshot,
				}
			}
			if opts.State != "" && summary.State != opts.State {
				continue
			}
			if opts.Assignee != "" && summary.Assignee != opts.Assignee {
				continue
			}
			if opts.Submitter != "" && summary.Submitter != opts.Submitter {
				continue
			}
			if opts.Group != "" && summary.TaskGroup != opts.Group {
				continue
			}
			if opts.DecisionMode != "" && summary.DecisionMode != opts.DecisionMode {
				continue
			}
			if opts.Search != "" && !strings.Contains(strings.ToLower(summary.Title), strings.ToLower(opts.Search)) {
				continue
			}
			rows = append(rows, row{stateRank: rank, summary: summary})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	slices.SortFunc(rows, func(a, b row) int {
		if c := cmp.Compare(a.stateRank, b.stateRank); c != 0 {
			return c
		}
		if c := cmp.Compare(b.summary.Time, a.summary.Time); c != 0 {
			return c
		}
		return cmp.Compare(b.summary.TaskID, a.summary.TaskID)
	})
	out := make([]api.TaskSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.summary)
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
		t.Fatalf("%s: SQLite list != independent disk scan for %+v:\n got (%d): %+v\nwant (%d): %+v",
			label, opts, len(got.Tasks), got.Tasks, len(want), want)
	}
	return got
}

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
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n\nCARD_REVIEW: PASS\n", 1)
		if sp.group != "" {
			if !strings.Contains(text, "- TASK_GROUP:\n") {
				t.Fatalf("seed[%d] spec.md missing empty TASK_GROUP header line:\n%s", i, text)
			}
			text = strings.Replace(text, "- TASK_GROUP:\n", "- TASK_GROUP: "+sp.group+"\n", 1)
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
		if sp.group != "" {
			if _, gotFields := parseSpecMarkdown(task.Text); gotFields["TASK_GROUP"] != sp.group {
				t.Fatalf("seed[%d] TASK_GROUP after PutDocument = %q, want %q", i, gotFields["TASK_GROUP"], sp.group)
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

	filterCases := []struct {
		name    string
		opts    api.TaskListOptions
		wantLen int
	}{
		{"all", api.TaskListOptions{}, 7},
		{"state=backlog", api.TaskListOptions{State: "backlog"}, 3},
		{"state=todo", api.TaskListOptions{State: "todo"}, 3},
		{"state=working", api.TaskListOptions{State: "working"}, 1},
		{"assignee=bob", api.TaskListOptions{Assignee: "bob"}, 3},
		{"assignee=carol", api.TaskListOptions{Assignee: "carol"}, 2},
		{"submitter=alice", api.TaskListOptions{Submitter: "alice"}, 3},
		{"submitter=erin", api.TaskListOptions{Submitter: "erin"}, 2},
		{"group=alpha", api.TaskListOptions{Group: "20261211-alpha-group"}, 3},
		{"group=beta", api.TaskListOptions{Group: "20261211-beta-group"}, 3},
		{"decision_mode=leader", api.TaskListOptions{DecisionMode: api.DecisionModeLeader}, 4},
		{"decision_mode=assignee", api.TaskListOptions{DecisionMode: api.DecisionModeAssignee}, 3},
		{"combo state+group", api.TaskListOptions{State: "todo", Group: "20261211-alpha-group"}, 2},
		{"combo assignee+mode", api.TaskListOptions{Assignee: "carol", DecisionMode: api.DecisionModeAssignee}, 2},
		{"combo submitter+state+group", api.TaskListOptions{Submitter: "alice", State: "todo", Group: "20261211-alpha-group"}, 1},
	}
	for _, tc := range filterCases {
		got := assertListMatchesFileScan(t, tc.name, pc, proj, tc.opts, clock.now())
		if len(got.Tasks) != tc.wantLen || len(got.Tasks) == 0 {
			t.Fatalf("%s: got %d tasks, want exact non-zero count %d: %+v", tc.name, len(got.Tasks), tc.wantLen, got.Tasks)
		}
	}

	likeCases := []struct {
		query   string
		wantLen int
	}{
		{query: "%", wantLen: 1},
		{query: "50%", wantLen: 1},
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
		t.Fatalf("concatenated paged list != independent disk scan:\n got: %+v\nwant: %+v", paged, wantAll)
	}
	if firstCursor == "" {
		t.Fatal("expected non-empty first page cursor for 7 tasks with limit=2")
	}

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

func TestWorkflowReadWriteEventRetentionOverflowAndSubscribe(t *testing.T) {
	ctx := t.Context()
	var clock indexTestClock
	clock.seconds.Store(time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC).Unix())

	s, h := openTest(t, t.TempDir(), clock.now)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	c, err := client.New(h.URL, "host-ev-ring")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(ctx, "demo-ev-ring", "")
	if err != nil {
		t.Fatal(err)
	}
	pc := c.Project(info.ID)

	page0, err := pc.Events(ctx, "", 0)
	if err != nil || !strings.Contains(page0.Cursor, ":") {
		t.Fatalf("initial GET /events cursor: %+v %v", page0, err)
	}
	validBeforeOverflow := page0.Cursor
	initialEpoch, _, _ := strings.Cut(validBeforeOverflow, ":")

	const total = 40
	var nearTipCursor string
	for i := 1; i <= total; i++ {
		if _, err := s.events.appendBatch(ctx, []eventstore.Record{{
			OutboxID: fmt.Sprintf("ring-policy-%d", i),
			Event: api.Event{
				Kind:      api.EventProjectPolicyChanged,
				Type:      api.EventTypeProjectPolicyUpdated,
				ProjectID: info.ID,
				Revision:  uint64(i),
				At:        clock.now(),
			},
		}}); err != nil {
			t.Fatalf("append event %d: %v", i, err)
		}
		if i == total-5 {
			nearTipCursor = mustHeadCursor(t, s.events)
		}
	}
	if _, err := s.events.store.Prune(ctx, eventstore.PruneRequest{MaxRows: 10}); err != nil {
		t.Fatalf("prune events: %v", err)
	}

	tipCursor := mustHeadCursor(t, s.events)
	tipEpoch, _, _ := strings.Cut(tipCursor, ":")
	if tipEpoch != initialEpoch {
		t.Fatalf("eventStore epoch unexpectedly changed (%q -> %q)", initialEpoch, tipEpoch)
	}

	type subItem struct {
		event  api.Event
		cursor string
		reset  bool
	}
	mkSub := func(cursor string) <-chan subItem {
		ch, err := Subscribe(ctx, s, info.ID, cursor, func(ev api.Event, cur string, reset bool) subItem {
			return subItem{event: ev, cursor: cur, reset: reset}
		})
		if err != nil {
			t.Fatalf("Subscribe(%q): %v", cursor, err)
		}
		return ch
	}

	agedPage, err := pc.Events(ctx, validBeforeOverflow, 0)
	if err != nil || !agedPage.Reset || agedPage.Cursor != tipCursor {
		t.Fatalf("aged same-epoch cursor %q HTTP GET /events = %+v (want Reset=true, cursor=%q) err=%v",
			validBeforeOverflow, agedPage, tipCursor, err)
	}
	agedSub := mkSub(validBeforeOverflow)
	select {
	case got := <-agedSub:
		if !got.reset || got.cursor != agedPage.Cursor {
			t.Fatalf("aged same-epoch cursor %q Subscribe = %+v, want reset=true cursor=%q",
				validBeforeOverflow, got, agedPage.Cursor)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("aged same-epoch Subscribe did not emit reset")
	}

	tailPage, err := pc.Events(ctx, nearTipCursor, 0)
	if err != nil || tailPage.Reset || len(tailPage.Events) != 5 || tailPage.Cursor != agedPage.Cursor {
		t.Fatalf("near-tip cursor %q HTTP GET /events = %+v (want Reset=false, 5 events, cursor=%q) err=%v",
			nearTipCursor, tailPage, agedPage.Cursor, err)
	}
	tailSub := mkSub(nearTipCursor)
	subEvents := make([]api.Event, 0, 5)
	var subLastCursor string
	for range 5 {
		select {
		case got := <-tailSub:
			if got.reset {
				t.Fatalf("near-tip Subscribe unexpectedly reset: %+v", got)
			}
			subEvents = append(subEvents, got.event)
			subLastCursor = got.cursor
		case <-time.After(3 * time.Second):
			t.Fatalf("near-tip Subscribe timed out after %d events", len(subEvents))
		}
	}
	if !reflect.DeepEqual(subEvents, tailPage.Events) || subLastCursor != tailPage.Cursor {
		t.Fatalf("near-tip Subscribe != HTTP GET /events:\n sub: %+v (cur=%q)\nhttp: %+v (cur=%q)",
			subEvents, subLastCursor, tailPage.Events, tailPage.Cursor)
	}
	for i, ev := range tailPage.Events {
		wantRev := uint64(total - 4 + i)
		if ev.Revision != wantRev {
			t.Fatalf("tail event[%d] revision = %d, want %d", i, ev.Revision, wantRev)
		}
		if i > 0 && ev.Seq <= tailPage.Events[i-1].Seq {
			t.Fatalf("tail event seq not strictly increasing: %+v", tailPage.Events)
		}
	}
}

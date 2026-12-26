package web

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/liveness"
)

const (
	testClientID = "c-42f1216e5b1c-center5900"
	cardSpec     = "# Add the web thing\n\n- TYPE: Feature\n- SIZE: large\n- DIFFICULTY: frontier\n- RISK: critical\n- SCALE: M\n- OWNER: agy\n\n## GOAL\n\nSee <script>alert(1)</script> [link](javascript:alert(2)) [ok](https://example.com)\n\n- [x] done item\n- [ ] open item\n\n| a | b |\n| - | - |\n| 1 | 2 |\n"
)

func getJSON(t *testing.T, h *harness, path string, into any) *http.Response {
	t.Helper()
	response := h.do(http.MethodGet, path, "", nil)
	defer response.Body.Close()
	if into != nil && response.StatusCode == http.StatusOK {
		if err := decodeJSON(response, into); err != nil {
			t.Fatal(err)
		}
	}
	return response
}

func seedBoard(h *harness) {
	now := time.Now()
	claim := &api.ClaimView{
		ClientID: testClientID, ExecutionID: "e1", Owner: "agy", Generation: 1, Status: api.ClaimActive,
		RenewedAt: now, ExpiresAt: now.Add(time.Minute),
		Observation: &api.AgentObservation{Status: "alive", RuntimeState: "working", Reason: "typing\x1b[31m now", ObservedAt: now},
	}
	local := &api.ClaimView{ClientID: testClientID, ExecutionID: "e2", Owner: "codex", Generation: 1, Status: api.ClaimActive, RenewedAt: now, ExpiresAt: now.Add(time.Minute)}
	lost := &api.ClaimView{ClientID: testClientID, ExecutionID: "e3", Owner: "claude", Generation: 2, Status: api.ClaimLost}
	h.backend.list = api.TaskList{
		ObservedAt: now, Cursor: "cur-1", Warnings: []string{"warned"},
		Tasks: []api.TaskSummary{
			{TaskID: "20261217-a-task", Title: "Backlog card", State: "backlog", Revision: 3, Kind: "large", Type: "Feature", Difficulty: "hard", Risk: "high", Scale: "M"},
			{TaskID: "20261217-b-task", Title: "Remote card", State: "working", Revision: 7, Owner: "agy", Claim: claim},
			{TaskID: "20261217-c-task", Title: "Local card", State: "review", Revision: 9, Owner: "codex", Claim: local, Window: "herdr-core:t8", Session: "codex s1"},
			{TaskID: "20261217-d-task", Title: "Lost card", State: "working", Revision: 4, Owner: "claude", Claim: lost},
			{TaskID: "20261217-e-task", Title: "Done card", State: "done", Revision: 2},
			{TaskID: "20261217-f-task", Title: "Archived card", State: "archived", Revision: 5},
			{TaskID: "20261217-g-task", Title: "Trash card", State: "trash", Revision: 6},
		},
	}
	h.backend.local["20261217-c-task"] = true
	h.backend.observed = []liveness.Report{{Status: liveness.Alive, RuntimeState: "blocked", Detail: "needs\ninput", ObservedAt: now, ObservationValid: true}}
}

func TestMetaServesCatalogsForEveryLanguage(t *testing.T) {
	h := newHarness(t)
	h.login()
	var meta MetaResponse
	if response := getJSON(t, h, "/api/meta", &meta); response.StatusCode != http.StatusOK {
		t.Fatalf("meta status = %d", response.StatusCode)
	}
	if meta.ActiveProject.Name != "demo" || meta.ServerURL != "http://127.0.0.1:7979" || meta.Language != "en" || meta.CSRFToken != h.guard.csrfToken || meta.ThemeDefault != "auto" {
		t.Fatalf("meta = %+v", meta)
	}
	if strings.Join(meta.SupportedLanguages, ",") != "cn,tw,en,ja,ko" || !meta.Capabilities["events"] || !meta.Capabilities["start"] {
		t.Fatalf("meta capabilities = %+v %v", meta.Capabilities, meta.SupportedLanguages)
	}
	english := meta.I18n["web.srv_listen_invalid"]
	if !strings.Contains(english, "numeric port") || meta.I18n["actions.start"] == "" {
		t.Fatal("english catalog is incomplete")
	}
	seen := map[string]string{"en": english}
	for _, tc := range []struct {
		query string
		want  string
	}{
		{"cn", "cn"},
		{"zh-CN", "cn"},
		{"tw", "tw"},
		{"zh-TW", "tw"},
		{"zh_HK.UTF-8", "tw"},
		{"zh-Hant-TW", "tw"},
		{"ja", "ja"},
		{"ko", "ko"},
		{"ko-kr", "ko"},
		{"ko_KR.UTF-8", "ko"},
	} {
		var localized MetaResponse
		getJSON(t, h, "/api/meta?lang="+tc.query, &localized)
		if localized.Language != tc.want {
			t.Errorf("lang %s resolved to %q, want %q", tc.query, localized.Language, tc.want)
		}
		seen[tc.want] = localized.I18n["web.srv_listen_invalid"]
		if localized.I18n["actions.start"] == meta.I18n["actions.start"] {
			t.Errorf("actions catalog was not localized for %s", tc.query)
		}
	}
	if seen["en"] == seen["cn"] || seen["en"] == seen["tw"] || seen["en"] == seen["ja"] || seen["en"] == seen["ko"] || seen["cn"] == seen["tw"] || seen["cn"] == seen["ja"] || seen["cn"] == seen["ko"] || seen["tw"] == seen["ja"] || seen["tw"] == seen["ko"] || seen["ja"] == seen["ko"] {
		t.Fatalf("catalogs were not switched: %v", seen)
	}
	for _, bad := range []string{"xx", "tw_GH.UTF-8"} {
		var fallback MetaResponse
		getJSON(t, h, "/api/meta?lang="+bad, &fallback)
		if fallback.Language != "en" {
			t.Fatalf("unknown language %s resolved to %q", bad, fallback.Language)
		}
	}
}

func TestProjectGateDistinguishesUnknownAndInactive(t *testing.T) {
	h := newHarness(t)
	h.login()
	seedBoard(h)
	cases := map[string]struct {
		status int
		code   string
	}{"demo": {200, ""}, "other": {403, "readonly_project"}, "ghost": {404, "not_found"}}
	for name, want := range cases {
		for _, path := range []string{"/board", "/events/history", "/chat/preview", "/tasks/20261217-a-task"} {
			response := h.do(http.MethodGet, "/api/projects/"+name+path, "", nil)
			if response.StatusCode == 500 || (want.status != 200 && response.StatusCode != want.status) || (want.status == 200 && (response.StatusCode == 403 || response.StatusCode == 404 && path != "/tasks/20261217-a-task")) {
				t.Errorf("%s%s status = %d", name, path, response.StatusCode)
			}
			if want.code != "" {
				if code := errorCode(t, response); code != want.code {
					t.Errorf("%s%s code = %q, want %q", name, path, code, want.code)
				}
			} else {
				response.Body.Close()
			}
		}
	}
	write := h.post("/api/projects/other/tasks/20261217-a-task/move", `{"action":"pick","expected_revision":3}`)
	if write.StatusCode != http.StatusForbidden || errorCode(t, write) != "readonly_project" || len(h.backend.moves) != 0 {
		t.Fatal("a write to an inactive project was not refused")
	}
}

func TestBoardColumnsStatusesAndSearch(t *testing.T) {
	h := newHarness(t)
	h.login()
	seedBoard(h)
	var board BoardResponse
	getJSON(t, h, "/api/projects/demo/board", &board)
	if board.Cursor != "cur-1" || board.Project != "demo" || len(board.Warnings) != 1 {
		t.Fatalf("board header = %+v", board)
	}
	if len(board.Tasks) != 5 || board.ArchivedCount != 1 || board.TrashCount != 1 || board.IncludeArchived {
		t.Fatalf("default board = %d tasks, archived %d, trash %d", len(board.Tasks), board.ArchivedCount, board.TrashCount)
	}
	byID := map[string]Card{}
	for _, card := range board.Tasks {
		byID[card.TaskID] = card
	}
	backlog := byID["20261217-a-task"]
	if backlog.Revision != 3 || backlog.Difficulty != "hard" || backlog.Risk != "high" || backlog.Scale != "M" || backlog.AgentStatus != nil {
		t.Fatalf("backlog card = %+v", backlog)
	}
	remoteCard := byID["20261217-b-task"]
	if remoteCard.ExecutionLabel != "agy@center5900" || remoteCard.Claim == nil || remoteCard.Claim.Host != "center5900" || remoteCard.Local {
		t.Fatalf("remote card label = %q claim = %+v", remoteCard.ExecutionLabel, remoteCard.Claim)
	}
	if remoteCard.AgentStatus == nil || remoteCard.AgentStatus.Class != "working" || !remoteCard.AgentStatus.Valid || strings.ContainsRune(remoteCard.AgentStatus.Reason, 0x1b) {
		t.Fatalf("remote agent status = %+v", remoteCard.AgentStatus)
	}
	localCard := byID["20261217-c-task"]
	if !localCard.Local || localCard.ExecutionLabel != "codex@center5900" || localCard.AgentStatus == nil || localCard.AgentStatus.Class != "blocked" || localCard.AgentStatus.Reason != "needs input" {
		t.Fatalf("local card = %+v status = %+v", localCard, localCard.AgentStatus)
	}
	if len(h.backend.observeSeen) != 1 || h.backend.observeSeen[0].TaskID != "20261217-c-task" || h.backend.observeSeen[0].Window != "herdr-core:t8" {
		t.Fatalf("observed inputs = %+v", h.backend.observeSeen)
	}
	lostCard := byID["20261217-d-task"]
	if lostCard.AgentStatus == nil || lostCard.AgentStatus.Class != "lost" || lostCard.ExecutionLabel != "claude@center5900" {
		t.Fatalf("lost card = %+v", lostCard.AgentStatus)
	}
	if byID["20261217-e-task"].ExecutionLabel != "" || byID["20261217-e-task"].AgentStatus != nil {
		t.Fatal("a card without a claim must have neither label nor status")
	}

	var all BoardResponse
	getJSON(t, h, "/api/projects/demo/board?include_archived=true&q="+url.QueryEscape("  needle "), &all)
	if len(all.Tasks) != 7 || !all.IncludeArchived || h.backend.lastSearch != "needle" || all.Query != "needle" {
		t.Fatalf("full board = %d tasks, search %q", len(all.Tasks), h.backend.lastSearch)
	}
	long := h.do(http.MethodGet, "/api/projects/demo/board?q="+strings.Repeat("x", 201), "", nil)
	if long.StatusCode != http.StatusBadRequest || errorCode(t, long) != "invalid_request" {
		t.Fatalf("long search status = %d", long.StatusCode)
	}
	h.backend.listErr = &api.Error{Code: api.CodeNotReady, Message: "warming", Status: http.StatusServiceUnavailable}
	failed := h.do(http.MethodGet, "/api/projects/demo/board", "", nil)
	if failed.StatusCode != http.StatusServiceUnavailable || errorCode(t, failed) != api.CodeNotReady {
		t.Fatalf("backend error status = %d", failed.StatusCode)
	}
}

func seedTask(h *harness, id, state string, extra string) {
	h.backend.tasks[id] = api.Task{
		TaskID: id, State: state, Revision: 11, ObservedAt: time.Now(),
		Text: strings.Replace(cardSpec, "- OWNER: agy\n", "- OWNER: agy\n"+extra, 1),
	}
}

func TestTaskDetailRendersSanitizedMarkdownAndActions(t *testing.T) {
	h := newHarness(t)
	h.login()
	seedTask(h, "20261217-a-task", "backlog", "")
	h.backend.documents["20261217-a-task/plan.md"] = api.Document{Path: "plan.md", Text: "# Plan\n\n<img src=x onerror=alert(1)>"}
	h.backend.documents["20261217-a-task/report.md"] = api.Document{Path: "report.md", Text: "   \n\t  "}
	h.backend.documents["20261217-a-task/source/github-issue.json"] = api.Document{Path: "source/github-issue.json", Text: "{}"}
	h.backend.decisions = api.DecisionList{Decisions: []api.DecisionRecord{{ID: "d1", Kind: api.DecisionLeader}}}
	rawResponse := h.do(http.MethodGet, "/api/projects/demo/tasks/20261217-a-task", "", nil)
	defer rawResponse.Body.Close()
	if rawResponse.StatusCode != http.StatusOK {
		t.Fatalf("detail status = %d", rawResponse.StatusCode)
	}
	rawBody, err := io.ReadAll(rawResponse.Body)
	if err != nil {
		t.Fatal(err)
	}
	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &rawFields); err != nil {
		t.Fatal(err)
	}
	if _, hasHTML := rawFields["html"]; hasHTML {
		t.Fatalf("detail json must not include html field: %s", rawBody)
	}
	var detail TaskDetail
	if err := json.Unmarshal(rawBody, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Title != "Add the web thing" || detail.State != "backlog" || detail.Revision != 11 || detail.Difficulty != "frontier" || detail.Risk != "critical" || detail.Scale != "M" {
		t.Fatalf("detail header = %+v", detail.Card)
	}
	if len(detail.Sections) != 1 || detail.Sections[0].Key != "GOAL" {
		t.Fatalf("detail sections = %+v", detail.Sections)
	}
	sectionHTML := detail.Sections[0].HTML
	for _, banned := range []string{"<script", "javascript:", "onerror", "<img", "<h1"} {
		if strings.Contains(strings.ToLower(sectionHTML), banned) {
			t.Errorf("section HTML keeps %q: %s", banned, sectionHTML)
		}
	}
	for _, wanted := range []string{"<table>", `href="https://example.com"`, `type="checkbox"`, "rel="} {
		if !strings.Contains(sectionHTML, wanted) {
			t.Errorf("section HTML lacks %q: %s", wanted, sectionHTML)
		}
	}
	if !strings.Contains(detail.Text, "<script>") {
		t.Fatal("the raw text must stay untouched")
	}
	var paths []string
	for _, document := range detail.Documents {
		paths = append(paths, document.Path)
	}
	if strings.Join(paths, ",") != "spec.md,plan.md,source/github-issue.json" {
		t.Fatalf("documents = %v", paths)
	}
	if len(detail.Decisions) != 1 || detail.Decisions[0].ID != "d1" {
		t.Fatalf("decisions = %+v", detail.Decisions)
	}
	if strings.Join(detail.AvailableActions, ",") != "start,pick,archive,trash" || detail.StartProblem != "" {
		t.Fatalf("actions = %v problem = %q", detail.AvailableActions, detail.StartProblem)
	}

	h.backend.problem = fmt.Errorf("contract is incomplete")
	var blocked TaskDetail
	getJSON(t, h, "/api/projects/demo/tasks/20261217-a-task?lang=ja", &blocked)
	if strings.Join(blocked.AvailableActions, ",") != "talk,pick,archive,trash" || blocked.StartProblem != "contract is incomplete" {
		t.Fatalf("blocked actions = %v", blocked.AvailableActions)
	}
	if !strings.Contains(blocked.TalkPrompt, "20261217-a-task") || !strings.Contains(blocked.TalkPrompt, "/srv/demo/20261217-a-task") || !strings.Contains(blocked.TalkPrompt, "contract is incomplete") || !strings.Contains(blocked.TalkPrompt, "backlog") {
		t.Fatalf("talk prompt = %q", blocked.TalkPrompt)
	}
	if strings.Contains(blocked.TalkPrompt, "Task card") {
		t.Fatal("talk prompt was not localized")
	}

	missing := h.do(http.MethodGet, "/api/projects/demo/tasks/20261217-missing-task", "", nil)
	if missing.StatusCode != http.StatusNotFound || errorCode(t, missing) != "not_found" {
		t.Fatalf("missing task status = %d", missing.StatusCode)
	}
	invalid := h.do(http.MethodGet, "/api/projects/demo/tasks/not%20an%20id", "", nil)
	if invalid.StatusCode != http.StatusBadRequest || errorCode(t, invalid) != "invalid_task_id" {
		t.Fatalf("invalid id status = %d", invalid.StatusCode)
	}
}

func TestTaskDetailLegacyGroupTalkPromptAndGroupPrerequisite(t *testing.T) {
	h := newHarness(t)
	h.login()
	group := "20261219-web-legacy-group"
	doneMember := "20261219-web-done-member-task"
	todoMember := "20261219-web-todo-member-task"
	seedTask(h, "20261219-web-lg-task", "backlog", "- TASK_GROUP: "+group+"\n")
	for _, lang := range []string{"en", "cn", "tw", "ja", "ko"} {
		var detail TaskDetail
		getJSON(t, h, "/api/projects/demo/tasks/20261219-web-lg-task?lang="+lang, &detail)
		if strings.Join(detail.AvailableActions, ",") != "talk,pick,archive,trash" {
			t.Fatalf("lang=%s actions = %v", lang, detail.AvailableActions)
		}
		want := config.LegacyGroupConversionPrompt(lang, "demo", []string{group})
		if detail.TalkPrompt != want {
			t.Fatalf("lang=%s talk_prompt = %q, want %q", lang, detail.TalkPrompt, want)
		}
	}

	seedTask(h, doneMember, "done", "- TASK_GROUP: "+group+"\n- RESULT: completed\n")
	seedTask(h, todoMember, "todo", "- TASK_GROUP: "+group+"\n")
	seedTask(h, "20261219-web-ord-task", "backlog", "")
	ord := h.backend.tasks["20261219-web-ord-task"]
	ord.Text += "\n## DISCUSSION\n\n```text\nPREREQUISITES: " + group + "\n```\n"
	h.backend.tasks["20261219-web-ord-task"] = ord

	h.backend.list = api.TaskList{
		ObservedAt: time.Now(),
		Tasks: []api.TaskSummary{
			{TaskID: doneMember, Title: "Done member", State: "done", TaskGroup: group, Result: "completed"},
			{TaskID: "20261219-web-ord-task", Title: "Ordinary", State: "backlog"},
		},
	}
	var doneDetail TaskDetail
	getJSON(t, h, "/api/projects/demo/tasks/20261219-web-ord-task?lang=en", &doneDetail)
	if len(doneDetail.Warnings) != 0 {
		t.Fatalf("unexpected warnings for completed group prerequisite: %v", doneDetail.Warnings)
	}
	if len(doneDetail.Prerequisites) != 1 || doneDetail.Prerequisites[0].TaskID != doneMember || doneDetail.Prerequisites[0].State != "done" || !doneDetail.Prerequisites[0].Satisfied {
		t.Fatalf("completed group prerequisites = %+v", doneDetail.Prerequisites)
	}

	h.backend.list = api.TaskList{
		ObservedAt: time.Now(),
		Tasks: []api.TaskSummary{
			{TaskID: todoMember, Title: "Todo member", State: "todo", TaskGroup: group},
			{TaskID: "20261219-web-ord-task", Title: "Ordinary", State: "backlog"},
		},
	}
	var todoDetail TaskDetail
	getJSON(t, h, "/api/projects/demo/tasks/20261219-web-ord-task?lang=en", &todoDetail)
	if len(todoDetail.Warnings) != 0 {
		t.Fatalf("unexpected warnings for unfinished group prerequisite: %v", todoDetail.Warnings)
	}
	if len(todoDetail.Prerequisites) != 1 || todoDetail.Prerequisites[0].TaskID != todoMember || todoDetail.Prerequisites[0].State != "todo" || todoDetail.Prerequisites[0].Satisfied {
		t.Fatalf("unfinished group prerequisites = %+v", todoDetail.Prerequisites)
	}
	var memberDetail TaskDetail
	resp := getJSON(t, h, "/api/projects/demo/tasks/"+todoDetail.Prerequisites[0].TaskID+"?lang=en", &memberDetail)
	if resp.StatusCode != http.StatusOK || memberDetail.TaskID != todoMember {
		t.Fatalf("opening member card failed: status=%d task=%q", resp.StatusCode, memberDetail.TaskID)
	}
}

func TestTaskDetailFocusNeedsLocalWindowAndRequestDocument(t *testing.T) {
	h := newHarness(t)
	h.login()
	seedTask(h, "20261217-c-task", "working", "- REQUEST: abc\n- WINDOW: herdr-core:t8\n- SESSION: codex s1\n")
	task := h.backend.tasks["20261217-c-task"]
	task.Claim = &api.ClaimView{ClientID: testClientID, Owner: "codex", Status: api.ClaimActive}
	h.backend.tasks["20261217-c-task"] = task
	h.backend.documents["20261217-c-task/request.md"] = api.Document{Path: "request.md", Text: "ask"}
	var remoteDetail TaskDetail
	getJSON(t, h, "/api/projects/demo/tasks/20261217-c-task", &remoteDetail)
	if strings.Contains(strings.Join(remoteDetail.AvailableActions, ","), "focus") {
		t.Fatalf("a remote card offers focus: %v", remoteDetail.AvailableActions)
	}
	if !remoteDetail.Request || len(remoteDetail.Documents) != 2 || remoteDetail.Documents[1].Path != "request.md" {
		t.Fatalf("request card documents = %+v", remoteDetail.Documents)
	}
	h.backend.local["20261217-c-task"] = true
	var localDetail TaskDetail
	getJSON(t, h, "/api/projects/demo/tasks/20261217-c-task", &localDetail)
	if localDetail.AvailableActions == nil || localDetail.AvailableActions[len(localDetail.AvailableActions)-1] != "focus" && len(localDetail.AvailableActions) != 1 {
		t.Fatalf("a local card does not offer focus: %v", localDetail.AvailableActions)
	}
}

func TestDocumentEndpointRejectsNonCanonicalPaths(t *testing.T) {
	h := newHarness(t)
	h.login()
	seedTask(h, "20261217-a-task", "backlog", "")
	h.backend.documents["20261217-a-task/plan.md"] = api.Document{Path: "plan.md", Text: "# Plan", SHA256: "abc", ExpectedRevision: 11}
	h.backend.documents["20261217-a-task/source/github-issue.json"] = api.Document{Path: "source/github-issue.json", Text: "{\"a\":1}"}
	var plan DocumentResponse
	getJSON(t, h, "/api/projects/demo/tasks/20261217-a-task/documents/plan.md", &plan)
	if plan.Path != "plan.md" || plan.SHA256 != "abc" || plan.Revision != 11 || !strings.Contains(plan.HTML, "<h1>") {
		t.Fatalf("plan = %+v", plan)
	}
	var spec DocumentResponse
	getJSON(t, h, "/api/projects/demo/tasks/20261217-a-task/documents/spec.md", &spec)
	if spec.Path != "spec.md" || !strings.Contains(spec.Text, "Add the web thing") || spec.Revision != 11 {
		t.Fatalf("spec = %+v", spec)
	}
	var source DocumentResponse
	getJSON(t, h, "/api/projects/demo/tasks/20261217-a-task/documents/source/github-issue.json", &source)
	if source.HTML != "" || source.Text != "{\"a\":1}" {
		t.Fatalf("json document = %+v", source)
	}
	for _, path := range []string{"..%2Fsecret.md", "a%2F..%2F..%2Fsecret.md", "a%5Cb.md", "%2Fetc%2Fpasswd", ".hidden", "a%2F.hidden%2Fb.md", "a%3Ab.md", "dir%2F..", "trailing.%20"} {
		response := h.do(http.MethodGet, "/api/projects/demo/tasks/20261217-a-task/documents/"+path, "", nil)
		response.Body.Close()
		if response.StatusCode != http.StatusBadRequest && response.StatusCode != http.StatusNotFound && response.StatusCode != http.StatusMovedPermanently && response.StatusCode != http.StatusTemporaryRedirect {
			t.Errorf("document path %q status = %d", path, response.StatusCode)
		}
		if response.StatusCode == http.StatusOK {
			t.Errorf("document path %q was served", path)
		}
	}
	for _, valid := range []string{"plan.md", "source/github-issue.md", "reviews/run-1/report.json"} {
		if !documentPathValid(valid) {
			t.Errorf("%q should be valid", valid)
		}
	}
	for _, invalid := range []string{"", "/abs", "a//b", "a/./b", "../x", "a/..", ".hid", "a/.hid", "a\\b", "a:b", "bad.", "bad /x"} {
		if documentPathValid(invalid) {
			t.Errorf("%q should be invalid", invalid)
		}
	}
	missing := h.do(http.MethodGet, "/api/projects/demo/tasks/20261217-a-task/documents/report.md", "", nil)
	if missing.StatusCode != http.StatusNotFound || errorCode(t, missing) != "not_found" {
		t.Fatalf("missing document status = %d", missing.StatusCode)
	}
}

func TestHistoryEndpointValidatesAndForwardsOptions(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.backend.history = api.EventHistoryPage{HeadSeq: 9, HasMore: true, NextBeforeSeq: 4, Events: []api.Event{{Seq: 8, Type: "task.moved", TaskID: "20261217-a-task"}}}
	var page api.EventHistoryPage
	getJSON(t, h, "/api/projects/demo/events/history?task=20261217-a-task&limit=500&before=9", &page)
	if len(page.Events) != 1 || page.NextBeforeSeq != 4 {
		t.Fatalf("history = %+v", page)
	}
	opts := h.backend.historyOpts[0]
	if opts.TaskID != "20261217-a-task" || opts.Limit != maxHistoryLimit || opts.BeforeSeq != 9 || opts.Order != "desc" {
		t.Fatalf("history options = %+v", opts)
	}
	getJSON(t, h, "/api/projects/demo/events/history", nil)
	if h.backend.historyOpts[1].Limit != defaultHistoryLimit || h.backend.historyOpts[1].TaskID != "" {
		t.Fatalf("default history options = %+v", h.backend.historyOpts[1])
	}
	for _, query := range []string{"limit=0", "limit=x", "before=-1", "before=abc", "task=bad%20id", "group=old", "group_id="} {
		response := h.do(http.MethodGet, "/api/projects/demo/events/history?"+query, "", nil)
		response.Body.Close()
		if response.StatusCode != http.StatusBadRequest {
			t.Errorf("history query %q status = %d", query, response.StatusCode)
		}
	}
	h.backend.history = api.EventHistoryPage{}
	var empty struct {
		Events []api.Event `json:"events"`
	}
	response := h.do(http.MethodGet, "/api/projects/demo/events/history", "", nil)
	raw, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if err := json.Unmarshal(raw, &empty); err != nil || empty.Events == nil {
		t.Fatalf("empty history must encode events as an array: %s", raw)
	}
}

type sseReader struct {
	scanner *bufio.Scanner
}

func (r *sseReader) next(t *testing.T) (event, data string) {
	t.Helper()
	for r.scanner.Scan() {
		line := r.scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		case line == "" && event != "":
			return event, data
		}
	}
	t.Fatal("event stream ended early")
	return "", ""
}

func openStream(t *testing.T, h *harness, query string) (*sseReader, context.CancelFunc, *http.Response) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, h.server.URL+"/api/projects/demo/events"+query, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: h.client.Jar}
	response, err := client.Do(request)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
		cancel()
		t.Fatalf("stream status = %d type = %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	return &sseReader{scanner: bufio.NewScanner(response.Body)}, cancel, response
}

func TestEventStreamDeliversEventsErrorsAndReset(t *testing.T) {
	h := newHarness(t)
	h.login()
	reader, cancel, response := openStream(t, h, "?cursor=c0&types=task.*")
	defer response.Body.Close()
	defer cancel()
	h.backend.pages <- api.EventPage{Cursor: "c1", Events: []api.Event{{Seq: 1, Type: "task.moved", TaskID: "20261217-a-task"}}}
	event, data := reader.next(t)
	var page api.EventPage
	if event != "events" || json.Unmarshal([]byte(data), &page) != nil || page.Cursor != "c1" || len(page.Events) != 1 {
		t.Fatalf("events frame = %s %s", event, data)
	}
	h.backend.streamErr <- &api.Error{Code: api.CodeNotReady, Message: "warming"}
	event, data = reader.next(t)
	if event != "stream_error" || !strings.Contains(data, "not_ready") {
		t.Fatalf("error frame = %s %s", event, data)
	}
	h.backend.pages <- api.EventPage{Cursor: "c2", Events: []api.Event{{Seq: 2, Type: "task.moved"}}}
	if event, _ = reader.next(t); event != "events" {
		t.Fatalf("stream did not recover: %s", event)
	}
	h.backend.pages <- api.EventPage{Cursor: "c3", Reset: true}
	if event, _ = reader.next(t); event != "reset" {
		t.Fatalf("reset frame = %s", event)
	}
	if reader.scanner.Scan() && strings.TrimSpace(reader.scanner.Text()) != "" {
		t.Fatalf("stream stayed open after reset: %q", reader.scanner.Text())
	}
	h.backend.mu.Lock()
	calls := append([]api.EventStreamOptions(nil), h.backend.streamCalls...)
	h.backend.mu.Unlock()
	if len(calls) < 3 || calls[0].Cursor != "c0" || calls[1].Cursor != "c1" || calls[2].Cursor != "c1" || strings.Join(calls[0].Types, ",") != "task.*" || calls[0].Wait != eventWait {
		t.Fatalf("stream calls = %+v", calls)
	}
}

func TestEventStreamStopsWhenClientLeavesOrServerStops(t *testing.T) {
	h := newHarness(t)
	h.login()
	_, cancel, response := openStream(t, h, "")
	cancel()
	response.Body.Close()
	waitFor(t, "poller to exit after disconnect", func() bool {
		h.backend.mu.Lock()
		defer h.backend.mu.Unlock()
		return len(h.backend.streamCalls) >= 1
	})
	reader, cancel2, response2 := openStream(t, h, "")
	defer response2.Body.Close()
	defer cancel2()
	h.cancel()
	done := make(chan struct{})
	go func() {
		for reader.scanner.Scan() {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not end when the server context was canceled")
	}
	bad := h.do(http.MethodGet, "/api/projects/demo/events?types=nope.nope", "", nil)
	if bad.StatusCode != http.StatusBadRequest || errorCode(t, bad) != "invalid_request" {
		t.Fatalf("bad type filter status = %d", bad.StatusCode)
	}
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestStartPreviewAndStartFlow(t *testing.T) {
	h := newHarness(t)
	h.login()
	seedTask(h, "20261217-a-task", "backlog", "")
	h.backend.preview = launch.StartPreview{TaskID: "20261217-a-task", State: "backlog", Size: "large", Tier: "frontier", Agent: "claude", Launcher: "tmux", Warnings: []string{"w1"}}
	h.backend.startResult = launch.StartResult{TaskID: "20261217-a-task", Agent: "claude", Plan: launch.LaunchPlan{Launcher: "tmux"}}
	var preview StartPreviewResponse
	getJSON(t, h, "/api/projects/demo/tasks/20261217-a-task/start-preview", &preview)
	if preview.Agent != "claude" || preview.Launcher != "tmux" || !preview.ContainerSupported || !preview.Startable || preview.Size != "large" || len(preview.Warnings) != 1 {
		t.Fatalf("preview = %+v", preview)
	}
	var overridden StartPreviewResponse
	getJSON(t, h, "/api/projects/demo/tasks/20261217-a-task/start-preview?agent=codex&launcher=foreground", &overridden)
	if overridden.Agent != "codex" || overridden.Launcher != "foreground" || overridden.ContainerSupported {
		t.Fatalf("overridden preview = %+v", overridden)
	}
	bad := h.do(http.MethodGet, "/api/projects/demo/tasks/20261217-a-task/start-preview?agent=a%20b", "", nil)
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad override status = %d", bad.StatusCode)
	}

	response := h.post("/api/projects/demo/tasks/20261217-a-task/start", `{"agent":"codex","launcher":"foreground","expected_revision":11}`)
	if response.StatusCode != http.StatusConflict || errorCode(t, response) != "launcher_not_supported" || len(h.backend.startCalls) != 0 || len(h.backend.moves) != 0 {
		t.Fatal("a non-container launcher was not refused before any change")
	}
	retired := h.post("/api/projects/demo/tasks/20261217-a-task/start?task_group=legacy", `{"expected_revision":11}`)
	if retired.StatusCode != http.StatusBadRequest || len(h.backend.moves) != 0 || len(h.backend.startCalls) != 0 {
		t.Fatalf("retired group parameter started a task, status %d", retired.StatusCode)
	}
	retired.Body.Close()
	missing := h.post("/api/projects/demo/tasks/20261217-a-task/start", `{}`)
	if missing.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing revision status = %d", missing.StatusCode)
	}
	for _, field := range []string{"extra", "task_group", "group_id", "orchestrator_agent", "dispatch_id"} {
		unknown := h.post("/api/projects/demo/tasks/20261217-a-task/start", `{"expected_revision":11,"`+field+`":"legacy"}`)
		if unknown.StatusCode != http.StatusBadRequest || len(h.backend.moves) != 0 || len(h.backend.startCalls) != 0 {
			t.Fatalf("unexpected execution using %s, status %d", field, unknown.StatusCode)
		}
		unknown.Body.Close()
	}

	ok := h.post("/api/projects/demo/tasks/20261217-a-task/start", `{"agent":"claude","expected_revision":11}`)
	var started StartResponse
	if ok.StatusCode != http.StatusOK {
		t.Fatalf("start status = %d", ok.StatusCode)
	}
	if err := decodeJSON(ok, &started); err != nil || started.TaskID != "20261217-a-task" || started.Launcher != "tmux" || started.Agent != "claude" {
		t.Fatalf("start = %+v %v", started, err)
	}
	if len(h.backend.moves) != 1 || h.backend.moves[0].State != "todo" || h.backend.moves[0].ExpectedRevision == nil || *h.backend.moves[0].ExpectedRevision != 11 {
		t.Fatalf("a backlog start must first move the card to todo at the expected revision: %+v", h.backend.moves)
	}
	if len(h.backend.startCalls) != 1 || h.backend.startCalls[0] != "claude||20261217-a-task" {
		t.Fatalf("start calls = %v", h.backend.startCalls)
	}

	seedTask(h, "20261217-t-task", "todo", "")
	h.backend.moves = nil
	todo := h.post("/api/projects/demo/tasks/20261217-t-task/start", `{"expected_revision":11}`)
	todo.Body.Close()
	if todo.StatusCode != http.StatusOK || len(h.backend.moves) != 0 {
		t.Fatalf("a todo start status = %d, moves = %+v", todo.StatusCode, h.backend.moves)
	}
}

func TestStartRefusesWrongStateRequestCardAndUnresolved(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.backend.preview = launch.StartPreview{Launcher: "tmux"}
	seedTask(h, "20261217-w-task", "working", "")
	seedTask(h, "20261217-r-task", "backlog", "- REQUEST: abc\n")
	seedTask(h, "20261217-u-task", "todo", "")
	cases := []struct {
		id, code string
		status   int
	}{{"20261217-w-task", "invalid_state", 409}, {"20261217-r-task", api.CodeConfirmationRequired, 409}}
	for _, c := range cases {
		response := h.post("/api/projects/demo/tasks/"+c.id+"/start", `{"expected_revision":11}`)
		if response.StatusCode != c.status || errorCode(t, response) != c.code {
			t.Errorf("%s status = %d", c.id, response.StatusCode)
		}
	}
	if len(h.backend.startCalls) != 0 || len(h.backend.moves) != 0 {
		t.Fatal("a refused start reached the launcher")
	}
	h.backend.startErr = &launch.UnresolvedError{}
	response := h.post("/api/projects/demo/tasks/20261217-u-task/start", `{"expected_revision":11}`)
	if response.StatusCode != http.StatusConflict || errorCode(t, response) != "launch_unresolved" {
		t.Fatalf("unresolved start status = %d", response.StatusCode)
	}
}

func TestStartRefusesConcurrentDoubleSubmit(t *testing.T) {
	h := newHarness(t)
	h.login()
	seedTask(h, "20261217-t-task", "todo", "")
	h.backend.preview = launch.StartPreview{Launcher: "tmux"}
	h.backend.startGate = make(chan struct{})
	first := make(chan int, 1)
	go func() {
		response := h.post("/api/projects/demo/tasks/20261217-t-task/start", `{"expected_revision":11}`)
		response.Body.Close()
		first <- response.StatusCode
	}()
	waitFor(t, "first start to reach the launcher", func() bool {
		h.backend.mu.Lock()
		defer h.backend.mu.Unlock()
		return len(h.backend.startCalls) == 1
	})
	second := h.post("/api/projects/demo/tasks/20261217-t-task/start", `{"expected_revision":11}`)
	if second.StatusCode != http.StatusConflict || errorCode(t, second) != "busy" {
		t.Fatalf("second start status = %d", second.StatusCode)
	}
	other := h.post("/api/projects/demo/tasks/20261217-t-task/move", `{"action":"backlog","expected_revision":11}`)
	if other.StatusCode != http.StatusConflict || errorCode(t, other) != "busy" {
		t.Fatalf("move during start status = %d", other.StatusCode)
	}
	close(h.backend.startGate)
	if status := <-first; status != http.StatusOK {
		t.Fatalf("first start status = %d", status)
	}
	again := h.post("/api/projects/demo/tasks/20261217-t-task/start", `{"expected_revision":11}`)
	again.Body.Close()
	if again.StatusCode != http.StatusOK {
		t.Fatalf("start after completion status = %d", again.StatusCode)
	}
}

func TestMoveActionsMapToBoardMoves(t *testing.T) {
	h := newHarness(t)
	h.login()
	path := func(id string) string { return "/api/projects/demo/tasks/" + id + "/move" }
	seedTask(h, "20261217-b-task", "backlog", "")
	seedTask(h, "20261217-t-task", "todo", "")
	seedTask(h, "20261217-d-task", "done", "")
	seedTask(h, "20261217-w-task", "working", "")

	response := h.post(path("20261217-b-task"), `{"action":"pick","expected_revision":11}`)
	var moved MoveResponse
	if response.StatusCode != http.StatusOK || decodeJSON(response, &moved) != nil || moved.State != "todo" || moved.Revision != 12 {
		t.Fatalf("pick = %d %+v", response.StatusCode, moved)
	}
	if m := h.backend.moves[0]; m.State != "todo" || *m.ExpectedRevision != 11 {
		t.Fatalf("pick move = %+v", m)
	}
	h.post(path("20261217-t-task"), `{"action":"backlog","expected_revision":11}`).Body.Close()
	if m := h.backend.moves[1]; m.State != "backlog" {
		t.Fatalf("backlog move = %+v", m)
	}
	h.post(path("20261217-d-task"), `{"action":"archive","expected_revision":11,"reason":" why ","decision":"dec-1","result":"wontfix"}`).Body.Close()
	if m := h.backend.moves[2]; m.State != "archived" || m.Result != "completed" || m.Reason != "why" || m.Decision != "dec-1" || m.DuplicateOf != "" {
		t.Fatalf("done archive move = %+v", m)
	}
	seedTask(h, "20261217-x-task", "todo", "")
	h.post(path("20261217-x-task"), `{"action":"archive","expected_revision":11,"reason":"r","decision":"d","result":"duplicate","duplicate_of":"20261217-y-task"}`).Body.Close()
	if m := h.backend.moves[3]; m.State != "archived" || m.Result != "duplicate" || m.DuplicateOf != "20261217-y-task" {
		t.Fatalf("duplicate archive move = %+v", m)
	}
	seedTask(h, "20261217-z-task", "backlog", "")
	h.post(path("20261217-z-task"), `{"action":"trash","expected_revision":11,"reason":"r","decision":"d","result":"cancelled"}`).Body.Close()
	if m := h.backend.moves[4]; m.State != "trash" || m.Result != "trashed" || m.Reason != "r" {
		t.Fatalf("trash move = %+v", m)
	}
}

func TestMoveRefusesInvalidInput(t *testing.T) {
	h := newHarness(t)
	h.login()
	path := func(id string) string { return "/api/projects/demo/tasks/" + id + "/move" }
	seedTask(h, "20261217-t-task", "todo", "")
	seedTask(h, "20261217-w-task", "working", "")
	seedTask(h, "20261217-d-task", "done", "")
	cases := []struct {
		name, id, body string
		status         int
		code           string
	}{
		{"missing revision", "20261217-t-task", `{"action":"pick"}`, 400, "invalid_request"},
		{"unknown action", "20261217-t-task", `{"action":"explode","expected_revision":1}`, 400, "invalid_request"},
		{"pick a todo card", "20261217-t-task", `{"action":"pick","expected_revision":11}`, 409, "invalid_state"},
		{"archive a working card", "20261217-w-task", `{"action":"archive","expected_revision":11,"reason":"r","decision":"d","result":"cancelled"}`, 409, "invalid_state"},
		{"backlog a done card", "20261217-d-task", `{"action":"backlog","expected_revision":11}`, 409, "invalid_state"},
		{"missing reason", "20261217-t-task", `{"action":"trash","expected_revision":11,"decision":"d"}`, 400, "invalid_request"},
		{"blank decision", "20261217-t-task", `{"action":"trash","expected_revision":11,"reason":"r","decision":"  "}`, 400, "invalid_request"},
		{"archive without result", "20261217-t-task", `{"action":"archive","expected_revision":11,"reason":"r","decision":"d"}`, 400, "invalid_request"},
		{"archive with bad result", "20261217-t-task", `{"action":"archive","expected_revision":11,"reason":"r","decision":"d","result":"completed"}`, 400, "invalid_request"},
		{"duplicate without target", "20261217-t-task", `{"action":"archive","expected_revision":11,"reason":"r","decision":"d","result":"duplicate"}`, 400, "invalid_request"},
		{"unknown card", "20261217-nope-task", `{"action":"pick","expected_revision":1}`, 404, "not_found"},
		{"malformed json", "20261217-t-task", `{`, 400, "invalid_request"},
	}
	for _, c := range cases {
		response := h.post(path(c.id), c.body)
		if response.StatusCode != c.status || errorCode(t, response) != c.code {
			t.Errorf("%s: status = %d", c.name, response.StatusCode)
		}
	}
	if len(h.backend.moves) != 0 {
		t.Fatalf("invalid requests reached the board: %+v", h.backend.moves)
	}
	h.backend.moveErr = &api.Error{Code: api.CodeRevisionConflict, Message: "changed"}
	conflict := h.post(path("20261217-t-task"), `{"action":"backlog","expected_revision":3}`)
	if conflict.StatusCode != http.StatusConflict || errorCode(t, conflict) != api.CodeRevisionConflict {
		t.Fatalf("conflict status = %d", conflict.StatusCode)
	}
}

func TestFocusOnlyForLocalExecutions(t *testing.T) {
	h := newHarness(t)
	h.login()
	path := "/api/projects/demo/tasks/20261217-c-task/focus"
	seedTask(h, "20261217-c-task", "working", "- WINDOW: herdr-core:t8\n- SESSION: codex s1\n")
	remote := h.post(path, `{}`)
	if remote.StatusCode != http.StatusConflict || errorCode(t, remote) != "not_local" || len(h.backend.focusCalls) != 0 {
		t.Fatalf("remote focus status = %d", remote.StatusCode)
	}
	h.backend.local["20261217-c-task"] = true
	ok := h.post(path, `{}`)
	var body FocusResponse
	if ok.StatusCode != http.StatusOK || decodeJSON(ok, &body) != nil || body.Message != "focused" || len(h.backend.focusCalls) != 1 || h.backend.focusCalls[0] != "herdr-core:t8" {
		t.Fatalf("local focus status = %d calls = %v", ok.StatusCode, h.backend.focusCalls)
	}
	h.backend.focusOK, h.backend.focusMsg = false, "no such window"
	failed := h.post(path, `{}`)
	if failed.StatusCode != http.StatusConflict || errorCode(t, failed) != "focus_failed" {
		t.Fatalf("failed focus status = %d", failed.StatusCode)
	}
	seedTask(h, "20261217-n-task", "working", "")
	h.backend.local["20261217-n-task"] = true
	empty := h.post("/api/projects/demo/tasks/20261217-n-task/focus", `{}`)
	if empty.StatusCode != http.StatusConflict || errorCode(t, empty) != "not_local" {
		t.Fatalf("windowless focus status = %d", empty.StatusCode)
	}
}

func TestChatPreviewAndStart(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.backend.chatPreview = launch.ChatPreview{Agent: "claude", Launcher: "tmux"}
	h.backend.chatResult = launch.ChatResult{Agent: "claude", Launcher: "tmux", Address: "tmux:$1", Warnings: []string{"w"}}
	var preview ChatPreviewResponse
	getJSON(t, h, "/api/projects/demo/chat/preview", &preview)
	if preview.Agent != "claude" || !preview.ContainerSupported {
		t.Fatalf("chat preview = %+v", preview)
	}
	blank := h.post("/api/projects/demo/chat/start", `{"message":"  "}`)
	if blank.StatusCode != http.StatusBadRequest {
		t.Fatalf("blank chat status = %d", blank.StatusCode)
	}
	ok := h.post("/api/projects/demo/chat/start", `{"message":"hello there"}`)
	var started ChatResponse
	if ok.StatusCode != http.StatusOK || decodeJSON(ok, &started) != nil || started.Address != "tmux:$1" || len(h.backend.chatCalls) != 1 || h.backend.chatCalls[0] != "hello there" {
		t.Fatalf("chat start status = %d calls = %v", ok.StatusCode, h.backend.chatCalls)
	}
	h.backend.chatPreview.Launcher = "foreground"
	refused := h.post("/api/projects/demo/chat/start", `{"message":"again"}`)
	if refused.StatusCode != http.StatusConflict || errorCode(t, refused) != "launcher_not_supported" || len(h.backend.chatCalls) != 1 {
		t.Fatalf("non-container chat status = %d", refused.StatusCode)
	}
}

func TestDetailEncodesEmptyListsAsArrays(t *testing.T) {
	h := newHarness(t)
	h.login()
	seedTask(h, "20261217-w-task", "working", "")
	response := h.do(http.MethodGet, "/api/projects/demo/tasks/20261217-w-task", "", nil)
	raw, _ := io.ReadAll(response.Body)
	response.Body.Close()
	for _, field := range []string{`"available_actions":[]`, `"decisions":[]`} {
		if !strings.Contains(string(raw), field) {
			t.Errorf("detail lacks %s: %s", field, raw)
		}
	}
}

func TestStartAndPreviewPassOverridesWhenAutoFails(t *testing.T) {
	h := newHarness(t)
	h.login()
	seedTask(h, "20261217-t-task", "todo", "")
	h.backend.startResult = launch.StartResult{TaskID: "20261217-t-task", Agent: "codex", Plan: launch.LaunchPlan{Launcher: "tmux"}}
	h.backend.previewFn = func(_ context.Context, id, agent, launcher string) (launch.StartPreview, error) {
		if launcher == "" {
			return launch.StartPreview{}, fmt.Errorf("auto launcher cannot be resolved")
		}
		resolvedAgent := agent
		if resolvedAgent == "" {
			resolvedAgent = "claude"
		}
		return launch.StartPreview{TaskID: id, State: "todo", Size: "large", Tier: "frontier", Agent: resolvedAgent, Launcher: launcher}, nil
	}

	autoPreview := h.do(http.MethodGet, "/api/projects/demo/tasks/20261217-t-task/start-preview", "", nil)
	autoPreview.Body.Close()
	if autoPreview.StatusCode == http.StatusOK {
		t.Fatal("preview with unresolved auto launcher unexpectedly succeeded")
	}

	var overridden StartPreviewResponse
	resp := getJSON(t, h, "/api/projects/demo/tasks/20261217-t-task/start-preview?agent=codex&launcher=tmux", &overridden)
	if resp.StatusCode != http.StatusOK || overridden.Launcher != "tmux" || overridden.Agent != "codex" || !overridden.ContainerSupported {
		t.Fatalf("overridden preview = %d %+v", resp.StatusCode, overridden)
	}

	autoStart := h.post("/api/projects/demo/tasks/20261217-t-task/start", `{"expected_revision":11}`)
	autoStart.Body.Close()
	if autoStart.StatusCode == http.StatusOK || len(h.backend.startCalls) != 0 {
		t.Fatalf("start with unresolved auto launcher status = %d calls = %v", autoStart.StatusCode, h.backend.startCalls)
	}

	ok := h.post("/api/projects/demo/tasks/20261217-t-task/start", `{"agent":"codex","launcher":"tmux","expected_revision":11}`)
	var started StartResponse
	if ok.StatusCode != http.StatusOK || decodeJSON(ok, &started) != nil || started.Launcher != "tmux" || started.Agent != "codex" {
		t.Fatalf("overridden start = %d %+v", ok.StatusCode, started)
	}
	if len(h.backend.startCalls) != 1 || h.backend.startCalls[0] != "codex|tmux|20261217-t-task" {
		t.Fatalf("start calls = %v", h.backend.startCalls)
	}
}

func TestStartRejectsStaleExpectedRevisionAndForwardsPostMoveRevision(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.backend.preview = launch.StartPreview{Launcher: "tmux", Agent: "claude"}
	h.backend.startResult = launch.StartResult{TaskID: "20261217-t-task", Agent: "claude", Plan: launch.LaunchPlan{Launcher: "tmux"}}
	seedTask(h, "20261217-t-task", "todo", "")
	seedTask(h, "20261217-b-task", "backlog", "")

	stale := h.post("/api/projects/demo/tasks/20261217-t-task/start", `{"expected_revision":10}`)
	if stale.StatusCode != http.StatusConflict || errorCode(t, stale) != api.CodeRevisionConflict || len(h.backend.startCalls) != 0 || len(h.backend.moves) != 0 {
		t.Fatalf("stale todo start = %d, calls = %v, moves = %v", stale.StatusCode, h.backend.startCalls, h.backend.moves)
	}

	okTodo := h.post("/api/projects/demo/tasks/20261217-t-task/start", `{"expected_revision":11}`)
	okTodo.Body.Close()
	if okTodo.StatusCode != http.StatusOK || len(h.backend.startRevs) != 1 || h.backend.startRevs[0] == nil || *h.backend.startRevs[0] != 11 {
		t.Fatalf("todo start status = %d revs = %+v", okTodo.StatusCode, h.backend.startRevs)
	}

	okBacklog := h.post("/api/projects/demo/tasks/20261217-b-task/start", `{"expected_revision":11}`)
	okBacklog.Body.Close()
	if okBacklog.StatusCode != http.StatusOK || len(h.backend.moves) != 1 || len(h.backend.startRevs) != 2 || h.backend.startRevs[1] == nil || *h.backend.startRevs[1] != 12 {
		t.Fatalf("backlog start status = %d moves = %+v revs = %+v", okBacklog.StatusCode, h.backend.moves, h.backend.startRevs)
	}
}

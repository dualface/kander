package web

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/launch"
)

type fakeIssueProvider struct {
	mu         sync.Mutex
	repo       issue.Repository
	resolveErr error
	page       issue.IssuePage
	listErr    error
	lastQuery  issue.IssueQuery
	snapshots  map[int]issue.IssueSnapshot
	getErr     error
	getCalls   int
}

func (p *fakeIssueProvider) ResolveRepository(context.Context, string, string) (issue.Repository, error) {
	return p.repo, p.resolveErr
}

func (p *fakeIssueProvider) ListIssues(_ context.Context, _ issue.Repository, query issue.IssueQuery) (issue.IssuePage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastQuery = query
	if p.listErr != nil {
		return issue.IssuePage{}, p.listErr
	}
	return p.page, nil
}

func (p *fakeIssueProvider) GetIssue(_ context.Context, _ issue.Repository, number int, _ bool) (issue.IssueSnapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.getCalls++
	if p.getErr != nil {
		return issue.IssueSnapshot{}, p.getErr
	}
	snap, ok := p.snapshots[number]
	if !ok {
		return issue.IssueSnapshot{}, issue.NewError(issue.ErrorNotFound, "issue", "missing")
	}
	return snap, nil
}

type fakeResultIssueProvider struct {
	*fakeIssueProvider
}

func (p *fakeResultIssueProvider) ReadResult(context.Context, issue.Repository, int) (issue.ResultRemote, error) {
	return issue.ResultRemote{}, nil
}

func (p *fakeResultIssueProvider) PostResult(context.Context, issue.Repository, int, string) (issue.ResultComment, error) {
	return issue.ResultComment{}, nil
}

func (p *fakeResultIssueProvider) CloseResult(context.Context, issue.Repository, int) error {
	return nil
}

type fakeIssuesBackend struct {
	*fakeBackend
	mu            sync.Mutex
	provider      issue.IssueProvider
	index         issue.Index
	indexErr      error
	cache         map[int]issue.IssueSnapshot
	cacheReads    int
	cacheWrites   int
	importResult  issue.ImportResult
	importErr     error
	importCalls   []issue.ImportOptions
	triagePreview launch.TriagePreview
	triagePrevErr error
	triageOutcome issue.TriageOutcome
	triageErr     error
	triageCalls   []struct {
		opts   issue.TriageOptions
		refine bool
	}
	resultOutcome issue.TriageOutcome
	resultErr     error
	resultCalls   []issue.TriageOptions
}

func (b *fakeIssuesBackend) IssueProvider() issue.IssueProvider { return b.provider }

func (b *fakeIssuesBackend) ResolveIssueRepo(ctx context.Context, provider issue.IssueProvider) (issue.Repository, error) {
	return provider.ResolveRepository(ctx, "/srv/demo", "")
}

func (b *fakeIssuesBackend) IssueIndex(context.Context) (issue.Index, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.index, b.indexErr
}

func (b *fakeIssuesBackend) ReadIssueCache(_ issue.Repository, number int) (issue.IssueSnapshot, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cacheReads++
	snap, ok := b.cache[number]
	return snap, ok
}

func (b *fakeIssuesBackend) WriteIssueCache(snapshot issue.IssueSnapshot) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cacheWrites++
	if b.cache == nil {
		b.cache = map[int]issue.IssueSnapshot{}
	}
	b.cache[snapshot.Number] = snapshot
	return nil
}

func (b *fakeIssuesBackend) ImportIssue(_ context.Context, _ issue.IssueProvider, _ issue.Repository, _ int, opts issue.ImportOptions) (issue.ImportResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.importCalls = append(b.importCalls, opts)
	return b.importResult, b.importErr
}

func (b *fakeIssuesBackend) PreviewTriage(string, string) (launch.TriagePreview, error) {
	return b.triagePreview, b.triagePrevErr
}

func (b *fakeIssuesBackend) StartIssueTriage(_ context.Context, _ issue.IssueProvider, _ issue.Repository, _ int, opts issue.TriageOptions, refine bool) (issue.TriageOutcome, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.triageCalls = append(b.triageCalls, struct {
		opts   issue.TriageOptions
		refine bool
	}{opts: opts, refine: refine})
	return b.triageOutcome, b.triageErr
}

func (b *fakeIssuesBackend) StartIssueResult(_ context.Context, _ issue.ResultProvider, _ issue.Repository, _ int, opts issue.TriageOptions) (issue.TriageOutcome, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.resultCalls = append(b.resultCalls, opts)
	return b.resultOutcome, b.resultErr
}

func newIssuesHarness(t *testing.T, withResultProvider bool) (*harness, *fakeIssuesBackend, *fakeIssueProvider) {
	t.Helper()
	repo := issue.Repository{Host: "github.com", Owner: "dualface", Name: "kander", URL: "https://github.com/dualface/kander"}
	base := &fakeIssueProvider{
		repo:      repo,
		snapshots: map[int]issue.IssueSnapshot{},
	}
	var provider issue.IssueProvider = base
	if withResultProvider {
		provider = &fakeResultIssueProvider{fakeIssueProvider: base}
	}
	var wrapped *fakeIssuesBackend
	h := newHarnessWrapped(t, func(fb *fakeBackend) Backend {
		wrapped = &fakeIssuesBackend{
			fakeBackend:   fb,
			provider:      provider,
			index:         issue.Index{},
			cache:         map[int]issue.IssueSnapshot{},
			triagePreview: launch.TriagePreview{Agent: "claude", Launcher: "tmux"},
			triageOutcome: issue.TriageOutcome{Agent: "claude", Launcher: "tmux", Address: "tmux:$1:@1:%1"},
			resultOutcome: issue.TriageOutcome{Agent: "claude", Launcher: "tmux", Address: "tmux:$1:@2:%2"},
		}
		return wrapped
	})
	h.login()
	return h, wrapped, base
}

func TestIssuesListAndDetailWithIndexAndCache(t *testing.T) {
	h, ib, prov := newIssuesHarness(t, true)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	key42, err := prov.repo.IssueSourceKey(42)
	if err != nil {
		t.Fatal(err)
	}
	ib.index[key42] = issue.LocalCard{
		TaskID: "20261217-fix-task", State: "backlog", WorkDone: 0, WorkTotal: 1, WorkReady: false,
	}
	prov.page = issue.IssuePage{
		Repository: prov.repo,
		More:       true,
		Issues: []issue.IssueSummary{
			{Number: 42, Title: "Fix \x1b[31mcrash\x1b[0m", State: "open", URL: "https://github.com/dualface/kander/issues/42", Labels: []string{"bug", "p1\x1b[32m"}, UpdatedAt: now},
			{Number: 43, Title: "New idea", State: "open", URL: "javascript:alert(1)", Labels: nil, UpdatedAt: now},
		},
	}
	var list IssueListResponse
	resp := getJSON(t, h, "/api/projects/demo/issues?state=open&label=bug&q=crash&limit=20", &list)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	if list.Repository.Owner != "dualface" || list.Repository.Name != "kander" || !list.More || list.State != "open" || list.Query != "crash" {
		t.Fatalf("list header = %+v", list)
	}
	if prov.lastQuery.Limit != 20 || len(prov.lastQuery.Labels) != 1 || prov.lastQuery.Labels[0] != "bug" {
		t.Fatalf("provider query = %+v", prov.lastQuery)
	}
	if len(list.Issues) != 2 {
		t.Fatalf("issues len = %d", len(list.Issues))
	}
	if list.Issues[0].Title != "Fix crash" || list.Issues[0].Labels[1] != "p1" || list.Issues[0].BoundCard == nil || list.Issues[0].BoundCard.TaskID != "20261217-fix-task" {
		t.Fatalf("issue 42 = %+v", list.Issues[0])
	}
	if list.Issues[1].URL != "" || list.Issues[1].BoundCard != nil || list.Issues[1].Labels == nil {
		t.Fatalf("issue 43 = %+v", list.Issues[1])
	}

	prov.snapshots[42] = issue.IssueSnapshot{
		Repository: prov.repo, Number: 42, Title: "Fix crash", State: "open", Author: "alice",
		URL: "https://github.com/dualface/kander/issues/42", Labels: []string{"bug"}, Assignees: []string{"bob"},
		Body: "## Details\n\nCrash on startup.", CreatedAt: now, UpdatedAt: now, CommentsLoaded: true,
		Comments: []issue.IssueComment{{Author: "bob", Body: "Reproduced.", CreatedAt: now, URL: "https://github.com/dualface/kander/issues/42#issuecomment-1"}},
	}
	var detail IssueDetailResponse
	if resp := getJSON(t, h, "/api/projects/demo/issues/42", &detail); resp.StatusCode != http.StatusOK {
		t.Fatalf("detail status = %d", resp.StatusCode)
	}
	if detail.FromCache || ib.cacheReads != 1 || ib.cacheWrites != 1 {
		t.Fatalf("cache stats reads=%d writes=%d fromCache=%v", ib.cacheReads, ib.cacheWrites, detail.FromCache)
	}
	if detail.BoundCard == nil || detail.BoundCard.TaskID != "20261217-fix-task" || strings.Join(detail.AvailableActions, ",") != "refine" {
		t.Fatalf("bound detail = %+v actions=%v", detail.BoundCard, detail.AvailableActions)
	}
	if !strings.Contains(detail.HTML, "<h2>Details</h2>") || len(detail.Comments) != 1 || !strings.Contains(detail.Comments[0].HTML, "Reproduced.") {
		t.Fatalf("detail html = %q comments = %+v", detail.HTML, detail.Comments)
	}

	prov.getErr = issue.NewError(issue.ErrorCommandFailed, "gh", "network offline")
	var cached IssueDetailResponse
	if resp := getJSON(t, h, "/api/projects/demo/issues/42", &cached); resp.StatusCode != http.StatusOK {
		t.Fatalf("cached fallback status = %d", resp.StatusCode)
	}
	if !cached.FromCache || len(cached.Warnings) == 0 || cached.Title != "Fix crash" {
		t.Fatalf("cached fallback = %+v", cached)
	}
}

func TestIssuesXSSSanitizationRegression(t *testing.T) {
	h, _, prov := newIssuesHarness(t, false)
	now := time.Now().UTC()
	prov.snapshots[99] = issue.IssueSnapshot{
		Repository:     prov.repo,
		Number:         99,
		Title:          "Title <script>alert(1)</script> \x1b[31mred\u202ebidi",
		State:          "open",
		Author:         "eve\x1b[31m",
		URL:            "javascript:alert(5)",
		Body:           "<script>alert(1)</script>\n\n<img src=x onerror=alert(2)>\n\n[js](javascript:alert(3)) [data](data:text/html,<script>alert(4)</script>) [mail](mailto:eve@example.com) [safe](https://github.com/dualface/kander/issues/99)",
		CreatedAt:      now,
		UpdatedAt:      now,
		CommentsLoaded: true,
		Comments: []issue.IssueComment{
			{
				Author: "mallory",
				Body:   "<svg onload=alert(6)><script>evil()</script> [bad](javascript:void(0)) [good](http://example.com/ok)",
				URL:    "javascript:alert(7)",
			},
		},
	}
	var detail IssueDetailResponse
	if resp := getJSON(t, h, "/api/projects/demo/issues/99", &detail); resp.StatusCode != http.StatusOK {
		t.Fatalf("xss detail status = %d", resp.StatusCode)
	}
	if strings.ContainsRune(detail.Title, 0x1b) || strings.ContainsRune(detail.Title, '\u202e') {
		t.Fatalf("title kept unsafe control chars: %q", detail.Title)
	}
	if detail.URL != "" || detail.Comments[0].URL != "" {
		t.Fatalf("unsafe urls were not stripped: issue=%q comment=%q", detail.URL, detail.Comments[0].URL)
	}
	for _, html := range []string{detail.HTML, detail.Comments[0].HTML} {
		lower := strings.ToLower(html)
		for _, banned := range []string{"<script", "onerror", "onload", "javascript:", "data:text/html", "mailto:", "<svg", "<img"} {
			if strings.Contains(lower, banned) {
				t.Errorf("sanitized HTML retained %q: %s", banned, html)
			}
		}
	}
	if !strings.Contains(detail.HTML, `href="https://github.com/dualface/kander/issues/99"`) || !strings.Contains(detail.HTML, "rel=") || !strings.Contains(detail.HTML, `target="_blank"`) {
		t.Fatalf("safe https link missing attributes: %s", detail.HTML)
	}
	if !strings.Contains(detail.Comments[0].HTML, `href="http://example.com/ok"`) {
		t.Fatalf("safe http link missing in comment: %s", detail.Comments[0].HTML)
	}
}

func TestIssuesErrorsAndUnavailableProvider(t *testing.T) {
	h, ib, prov := newIssuesHarness(t, false)
	prov.resolveErr = issue.NewError(issue.ErrorNoRemote, "repo", "no github remote")
	resp := h.do(http.MethodGet, "/api/projects/demo/issues", "", nil)
	if resp.StatusCode != http.StatusConflict || errorCode(t, resp) != "issues_unavailable" {
		t.Fatalf("no remote status = %d", resp.StatusCode)
	}

	prov.resolveErr = issue.NewError(issue.ErrorCLIUnavailable, "gh", "gh not found")
	resp = h.do(http.MethodGet, "/api/projects/demo/issues", "", nil)
	if resp.StatusCode != http.StatusConflict || errorCode(t, resp) != "issues_unavailable" {
		t.Fatalf("cli unavailable status = %d", resp.StatusCode)
	}

	prov.resolveErr = nil
	prov.listErr = issue.NewError(issue.ErrorUnauthenticated, "gh", "login required")
	resp = h.do(http.MethodGet, "/api/projects/demo/issues", "", nil)
	if resp.StatusCode != http.StatusConflict || errorCode(t, resp) != "issues_unauthenticated" {
		t.Fatalf("unauthenticated status = %d", resp.StatusCode)
	}

	prov.listErr = nil
	resp = h.do(http.MethodGet, "/api/projects/demo/issues/999", "", nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "not_found" {
		t.Fatalf("missing issue status = %d", resp.StatusCode)
	}

	for _, bad := range []string{"0", "-1", "abc"} {
		resp = h.do(http.MethodGet, "/api/projects/demo/issues/"+bad, "", nil)
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_request" {
			t.Errorf("bad number %q status = %d", bad, resp.StatusCode)
		}
	}

	ib.provider = nil
	resp = h.do(http.MethodGet, "/api/projects/demo/issues", "", nil)
	if resp.StatusCode != http.StatusConflict || errorCode(t, resp) != "issues_unavailable" {
		t.Fatalf("nil provider status = %d", resp.StatusCode)
	}
}

func TestIssuesActionsImportTakeoverRefineResult(t *testing.T) {
	h, ib, prov := newIssuesHarness(t, true)
	key42, _ := prov.repo.IssueSourceKey(42)
	ib.importResult = issue.ImportResult{
		TaskID: "20261217-imp-task", State: "backlog", Path: "kanban/backlog/20261217-imp-task",
		SourceKey: key42, SourceURL: "https://github.com/dualface/kander/issues/42", CommentsLoaded: true,
	}

	imp := h.post("/api/projects/demo/issues/42/import", `{}`)
	var impResp IssueImportResponse
	if imp.StatusCode != http.StatusOK || decodeJSON(imp, &impResp) != nil || impResp.TaskID != "20261217-imp-task" || !impResp.CommentsLoaded {
		t.Fatalf("import = %d %+v", imp.StatusCode, impResp)
	}
	if len(ib.importCalls) != 1 || !ib.importCalls[0].Comments {
		t.Fatalf("import options = %+v", ib.importCalls)
	}

	tak := h.post("/api/projects/demo/issues/42/takeover", `{}`)
	var takResp IssueTriageResponse
	if tak.StatusCode != http.StatusOK || decodeJSON(tak, &takResp) != nil || takResp.Address != "tmux:$1:@1:%1" {
		t.Fatalf("takeover = %d %+v", tak.StatusCode, takResp)
	}
	if len(ib.triageCalls) != 1 || ib.triageCalls[0].refine {
		t.Fatalf("takeover calls = %+v", ib.triageCalls)
	}

	ib.triagePreview.Launcher = "foreground"
	badLauncher := h.post("/api/projects/demo/issues/42/takeover", `{}`)
	if badLauncher.StatusCode != http.StatusConflict || errorCode(t, badLauncher) != "launcher_not_supported" {
		t.Fatalf("non-container takeover status = %d", badLauncher.StatusCode)
	}
	ib.triagePreview.Launcher = "tmux"

	unboundRefine := h.post("/api/projects/demo/issues/42/refine", `{}`)
	if unboundRefine.StatusCode != http.StatusConflict || errorCode(t, unboundRefine) != "not_bound" {
		t.Fatalf("unbound refine status = %d", unboundRefine.StatusCode)
	}

	ib.index[key42] = issue.LocalCard{TaskID: "20261217-imp-task", State: "working"}
	alreadyBound := h.post("/api/projects/demo/issues/42/takeover", `{}`)
	if alreadyBound.StatusCode != http.StatusConflict || errorCode(t, alreadyBound) != "already_bound" {
		t.Fatalf("already bound takeover status = %d", alreadyBound.StatusCode)
	}
	nonBacklog := h.post("/api/projects/demo/issues/42/refine", `{}`)
	if nonBacklog.StatusCode != http.StatusConflict || errorCode(t, nonBacklog) != "invalid_state" {
		t.Fatalf("non-backlog refine status = %d", nonBacklog.StatusCode)
	}

	ib.index[key42] = issue.LocalCard{TaskID: "20261217-imp-task", State: "backlog"}
	ref := h.post("/api/projects/demo/issues/42/refine", `{}`)
	var refResp IssueTriageResponse
	if ref.StatusCode != http.StatusOK || decodeJSON(ref, &refResp) != nil || refResp.TaskID != "20261217-imp-task" {
		t.Fatalf("refine = %d %+v", ref.StatusCode, refResp)
	}
	if len(ib.triageCalls) != 2 || !ib.triageCalls[1].refine || ib.triageCalls[1].opts.CardID != "20261217-imp-task" {
		t.Fatalf("refine calls = %+v", ib.triageCalls)
	}

	notReady := h.post("/api/projects/demo/issues/42/result", `{}`)
	if notReady.StatusCode != http.StatusConflict || errorCode(t, notReady) != "work_not_ready" {
		t.Fatalf("work not ready result status = %d", notReady.StatusCode)
	}

	ib.index[key42] = issue.LocalCard{TaskID: "20261217-imp-task", State: "done", WorkDone: 1, WorkTotal: 1, WorkReady: true}
	res := h.post("/api/projects/demo/issues/42/result", `{"operation_id":"op-1"}`)
	var resResp IssueTriageResponse
	if res.StatusCode != http.StatusOK || decodeJSON(res, &resResp) != nil || resResp.Address != "tmux:$1:@2:%2" {
		t.Fatalf("result = %d %+v", res.StatusCode, resResp)
	}
	if len(ib.resultCalls) != 1 || ib.resultCalls[0].CardID != "20261217-imp-task" || ib.resultCalls[0].OperationID != "op-1" {
		t.Fatalf("result calls = %+v", ib.resultCalls)
	}

	ib.triagePreview.Launcher = "foreground"
	badResLauncher := h.post("/api/projects/demo/issues/42/result", `{}`)
	if badResLauncher.StatusCode != http.StatusConflict || errorCode(t, badResLauncher) != "launcher_not_supported" {
		t.Fatalf("non-container result status = %d", badResLauncher.StatusCode)
	}
	ib.triagePreview.Launcher = "tmux"

	ib.provider = prov
	noResult := h.post("/api/projects/demo/issues/42/result", `{}`)
	if noResult.StatusCode != http.StatusConflict || errorCode(t, noResult) != "result_unavailable" {
		t.Fatalf("missing ResultProvider status = %d", noResult.StatusCode)
	}
}

func TestIssuesProjectGateAndSecurityGuard(t *testing.T) {
	h, _, _ := newIssuesHarness(t, true)
	routes := []struct {
		method string
		suffix string
	}{
		{http.MethodGet, "/issues"},
		{http.MethodGet, "/issues/42"},
		{http.MethodPost, "/issues/42/import"},
		{http.MethodPost, "/issues/42/takeover"},
		{http.MethodPost, "/issues/42/refine"},
		{http.MethodPost, "/issues/42/result"},
	}
	for _, route := range routes {
		var resp *http.Response
		if route.method == http.MethodGet {
			resp = h.do(http.MethodGet, "/api/projects/other"+route.suffix, "", nil)
		} else {
			resp = h.post("/api/projects/other"+route.suffix, `{}`)
		}
		if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "readonly_project" {
			t.Errorf("other %s %s status = %d", route.method, route.suffix, resp.StatusCode)
		}

		if route.method == http.MethodGet {
			resp = h.do(http.MethodGet, "/api/projects/ghost"+route.suffix, "", nil)
		} else {
			resp = h.post("/api/projects/ghost"+route.suffix, `{}`)
		}
		if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "not_found" {
			t.Errorf("ghost %s %s status = %d", route.method, route.suffix, resp.StatusCode)
		}
	}

	noCSRF := h.do(http.MethodPost, "/api/projects/demo/issues/42/import", `{}`, map[string]string{"Content-Type": "application/json", "Origin": h.server.URL})
	noCSRF.Body.Close()
	if noCSRF.StatusCode != http.StatusForbidden {
		t.Fatalf("missing csrf status = %d", noCSRF.StatusCode)
	}

	unauthClient := &http.Client{Timeout: 5 * time.Second}
	unauthReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, h.server.URL+"/api/projects/demo/issues", nil)
	if err != nil {
		t.Fatal(err)
	}
	unauthResp, err := unauthClient.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth issues status = %d", unauthResp.StatusCode)
	}
}

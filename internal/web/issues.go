package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/launch"
)

type issuesBackend interface {
	IssueProvider() issue.IssueProvider
	ResolveIssueRepo(ctx context.Context, provider issue.IssueProvider) (issue.Repository, error)
	IssueIndex(ctx context.Context) (issue.Index, error)
	ReadIssueCache(repo issue.Repository, number int) (issue.IssueSnapshot, bool)
	WriteIssueCache(snapshot issue.IssueSnapshot) error
	ImportIssue(ctx context.Context, provider issue.IssueProvider, repo issue.Repository, number int, opts issue.ImportOptions) (issue.ImportResult, error)
	PreviewTriage(agent, launcher string) (launch.TriagePreview, error)
	StartIssueTriage(ctx context.Context, provider issue.IssueProvider, repo issue.Repository, number int, opts issue.TriageOptions, refine bool) (issue.TriageOutcome, error)
	StartIssueResult(ctx context.Context, provider issue.ResultProvider, repo issue.Repository, number int, opts issue.TriageOptions) (issue.TriageOutcome, error)
}

func init() { registerRoutes(registerIssues) }

func registerIssues(s *server, mux *http.ServeMux) {
	mux.HandleFunc("GET /api/projects/{project}/issues", s.guarded(s.project(s.handleIssuesList)))
	mux.HandleFunc("GET /api/projects/{project}/issues/{number}", s.guarded(s.project(s.handleIssueDetail)))
	mux.HandleFunc("POST /api/projects/{project}/issues/{number}/import", s.guarded(s.project(s.handleIssueImport)))
	mux.HandleFunc("POST /api/projects/{project}/issues/{number}/takeover", s.guarded(s.project(s.handleIssueTakeover)))
	mux.HandleFunc("POST /api/projects/{project}/issues/{number}/refine", s.guarded(s.project(s.handleIssueRefine)))
	mux.HandleFunc("POST /api/projects/{project}/issues/{number}/result", s.guarded(s.project(s.handleIssueResult)))
}

type IssueRepoInfo struct {
	Host    string `json:"host"`
	Owner   string `json:"owner"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Private bool   `json:"private"`
}

type IssueBoundCard struct {
	TaskID        string `json:"task_id"`
	State         string `json:"state"`
	WorkDone      int    `json:"work_done"`
	WorkTotal     int    `json:"work_total"`
	WorkExcluded  int    `json:"work_excluded"`
	WorkReady     bool   `json:"work_ready"`
	ResultPending bool   `json:"result_pending"`
}

type IssueListItem struct {
	Number    int             `json:"number"`
	Title     string          `json:"title"`
	State     string          `json:"state"`
	URL       string          `json:"url"`
	Labels    []string        `json:"labels"`
	UpdatedAt string          `json:"updated_at,omitempty"`
	BoundCard *IssueBoundCard `json:"bound_card,omitempty"`
}

type IssueListResponse struct {
	Repository IssueRepoInfo   `json:"repository"`
	State      string          `json:"state"`
	Query      string          `json:"query,omitempty"`
	Labels     []string        `json:"labels"`
	More       bool            `json:"more"`
	Issues     []IssueListItem `json:"issues"`
	Warnings   []string        `json:"warnings,omitempty"`
}

type IssueCommentView struct {
	Author    string `json:"author"`
	Body      string `json:"body"`
	HTML      string `json:"html"`
	CreatedAt string `json:"created_at,omitempty"`
	URL       string `json:"url,omitempty"`
}

type IssueDetailResponse struct {
	Repository       IssueRepoInfo      `json:"repository"`
	Number           int                `json:"number"`
	Title            string             `json:"title"`
	State            string             `json:"state"`
	Author           string             `json:"author"`
	URL              string             `json:"url"`
	Labels           []string           `json:"labels"`
	Assignees        []string           `json:"assignees"`
	Body             string             `json:"body"`
	HTML             string             `json:"html"`
	CreatedAt        string             `json:"created_at,omitempty"`
	UpdatedAt        string             `json:"updated_at,omitempty"`
	FetchedAt        string             `json:"fetched_at,omitempty"`
	FromCache        bool               `json:"from_cache"`
	CommentsLoaded   bool               `json:"comments_loaded"`
	Comments         []IssueCommentView `json:"comments"`
	BoundCard        *IssueBoundCard    `json:"bound_card,omitempty"`
	AvailableActions []string           `json:"available_actions"`
	Warnings         []string           `json:"warnings,omitempty"`
}

type IssueImportRequest struct {
	Type       string `json:"type"`
	Large      bool   `json:"large"`
	Comments   *bool  `json:"comments"`
	Language   string `json:"language"`
	Difficulty string `json:"difficulty"`
	Risk       string `json:"risk"`
	Scale      string `json:"scale"`
}

type IssueImportResponse struct {
	TaskID         string `json:"task_id"`
	State          string `json:"state"`
	Path           string `json:"path"`
	Existing       bool   `json:"existing"`
	SourceKey      string `json:"source_key"`
	SourceURL      string `json:"source_url"`
	CommentsLoaded bool   `json:"comments_loaded"`
}

type IssueActionRequest struct {
	Agent       string `json:"agent"`
	Launcher    string `json:"launcher"`
	OperationID string `json:"operation_id"`
}

type IssueTriageResponse struct {
	Number   int      `json:"number"`
	TaskID   string   `json:"task_id,omitempty"`
	Agent    string   `json:"agent"`
	Launcher string   `json:"launcher"`
	Address  string   `json:"address"`
	Warnings []string `json:"warnings,omitempty"`
}

func (s *server) issuesBackend() (issuesBackend, error) {
	backend, ok := s.backend.(issuesBackend)
	if !ok {
		return nil, newStatusError(http.StatusConflict, "issues_unavailable", "github issues integration is not available")
	}
	return backend, nil
}

func issueNumber(r *http.Request) (int, error) {
	raw := strings.TrimSpace(r.PathValue("number"))
	number, err := strconv.Atoi(raw)
	if err != nil || number <= 0 {
		return 0, newStatusError(http.StatusBadRequest, "invalid_request", "issue number must be a positive integer")
	}
	return number, nil
}

func decodeOptionalBody(r *http.Request, into any) error {
	if r.Body == nil {
		return nil
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return newStatusError(http.StatusBadRequest, "invalid_request", err.Error())
	}
	return nil
}

func mapIssueError(err error) error {
	if err == nil {
		return nil
	}
	var ie *issue.Error
	if !errors.As(err, &ie) {
		return err
	}
	msg := issue.Sanitize(ie.Error())
	switch ie.Kind {
	case issue.ErrorInvalidReference, issue.ErrorInvalidQuery:
		return newStatusError(http.StatusBadRequest, "invalid_request", msg)
	case issue.ErrorNotRepository, issue.ErrorNoRemote, issue.ErrorAmbiguousRemotes,
		issue.ErrorInsecureRemote, issue.ErrorUnsupportedHost, issue.ErrorInvalidDirectory,
		issue.ErrorGitUnavailable, issue.ErrorCLIUnavailable, issue.ErrorCLIUnsupported:
		return newStatusError(http.StatusConflict, "issues_unavailable", msg)
	case issue.ErrorUnauthenticated, issue.ErrorUnauthorized, issue.ErrorSSORequired:
		return newStatusError(http.StatusConflict, "issues_unauthenticated", msg)
	case issue.ErrorNotFound, issue.ErrorNotAnIssue:
		return newStatusError(http.StatusNotFound, "not_found", msg)
	case issue.ErrorImportConflict:
		return newStatusError(http.StatusConflict, "import_conflict", msg)
	case issue.ErrorRateLimited:
		return newStatusError(http.StatusTooManyRequests, "rate_limited", msg)
	case issue.ErrorTimeout:
		return newStatusError(http.StatusGatewayTimeout, "timeout", msg)
	default:
		return newStatusError(http.StatusBadGateway, "issues_provider_error", msg)
	}
}

func safeExternalURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ""
	}
	return parsed.String()
}

func sanitizeStrings(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, issue.SanitizeRemoteText(item))
	}
	return out
}

func formatIssueTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func issueRepoInfo(repo issue.Repository) IssueRepoInfo {
	return IssueRepoInfo{
		Host:    issue.SanitizeRemoteText(repo.Host),
		Owner:   issue.SanitizeRemoteText(repo.Owner),
		Name:    issue.SanitizeRemoteText(repo.Name),
		URL:     safeExternalURL(repo.URL),
		Private: repo.Private,
	}
}

func boundCardOf(index issue.Index, repo issue.Repository, number int) *IssueBoundCard {
	if len(index) == 0 {
		return nil
	}
	key, err := repo.IssueSourceKey(number)
	if err != nil {
		return nil
	}
	card, ok := index[key]
	if !ok {
		return nil
	}
	return &IssueBoundCard{
		TaskID:        card.TaskID,
		State:         card.State,
		WorkDone:      card.WorkDone,
		WorkTotal:     card.WorkTotal,
		WorkExcluded:  card.WorkExcluded,
		WorkReady:     card.WorkReady,
		ResultPending: card.ResultPending,
	}
}

func issueAvailableActions(bound *IssueBoundCard, hasResultProvider bool) []string {
	if bound == nil {
		return []string{"import", "takeover"}
	}
	actions := []string{}
	if bound.State == "backlog" {
		actions = append(actions, "refine")
	}
	if bound.WorkReady && hasResultProvider {
		actions = append(actions, "result")
	}
	return actions
}

func (s *server) resolveIssuesContext(ctx context.Context) (issuesBackend, issue.IssueProvider, issue.Repository, error) {
	backend, err := s.issuesBackend()
	if err != nil {
		return nil, nil, issue.Repository{}, err
	}
	provider := backend.IssueProvider()
	if provider == nil {
		return nil, nil, issue.Repository{}, newStatusError(http.StatusConflict, "issues_unavailable", "no issue provider is registered")
	}
	repo, err := backend.ResolveIssueRepo(ctx, provider)
	if err != nil {
		return nil, nil, issue.Repository{}, mapIssueError(err)
	}
	return backend, provider, repo, nil
}

func (s *server) handleIssuesList(w http.ResponseWriter, r *http.Request) {
	queryValues := r.URL.Query()
	var labels []string
	for _, raw := range queryValues["label"] {
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" {
			labels = append(labels, trimmed)
		}
	}
	limit := 0
	if raw := strings.TrimSpace(queryValues.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", "limit must be an integer")
			return
		}
		limit = parsed
	}
	query, err := (issue.IssueQuery{
		State:  queryValues.Get("state"),
		Labels: labels,
		Search: queryValues.Get("q"),
		Limit:  limit,
	}).Normalize()
	if err != nil {
		writeError(w, mapIssueError(err))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
	defer cancel()
	backend, provider, repo, err := s.resolveIssuesContext(ctx)
	if err != nil {
		writeError(w, err)
		return
	}
	page, err := provider.ListIssues(ctx, repo, query)
	if err != nil {
		writeError(w, mapIssueError(err))
		return
	}
	var warnings []string
	index, indexErr := backend.IssueIndex(ctx)
	if indexErr != nil {
		warnings = append(warnings, issue.Sanitize(indexErr.Error()))
	}
	items := make([]IssueListItem, 0, len(page.Issues))
	for _, item := range page.Issues {
		items = append(items, IssueListItem{
			Number:    item.Number,
			Title:     issue.SanitizeRemoteText(item.Title),
			State:     issue.SanitizeRemoteText(item.State),
			URL:       safeExternalURL(item.URL),
			Labels:    sanitizeStrings(item.Labels),
			UpdatedAt: formatIssueTime(item.UpdatedAt),
			BoundCard: boundCardOf(index, repo, item.Number),
		})
	}
	queryLabels := query.Labels
	if queryLabels == nil {
		queryLabels = []string{}
	}
	writeJSON(w, http.StatusOK, IssueListResponse{
		Repository: issueRepoInfo(repo),
		State:      query.State,
		Query:      query.Search,
		Labels:     queryLabels,
		More:       page.More,
		Issues:     items,
		Warnings:   warnings,
	})
}

func (s *server) handleIssueDetail(w http.ResponseWriter, r *http.Request) {
	number, err := issueNumber(r)
	if err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
	defer cancel()
	backend, provider, repo, err := s.resolveIssuesContext(ctx)
	if err != nil {
		writeError(w, err)
		return
	}
	cached, hasCache := backend.ReadIssueCache(repo, number)
	var snapshot issue.IssueSnapshot
	var fromCache bool
	var warnings []string
	fresh, fetchErr := provider.GetIssue(ctx, repo, number, true)
	if fetchErr == nil {
		if fresh.Repository.Host == "" {
			fresh.Repository = repo
		}
		if fresh.FetchedAt.IsZero() {
			fresh.FetchedAt = s.now().UTC()
		}
		snapshot = fresh
		_ = backend.WriteIssueCache(snapshot)
	} else if hasCache {
		snapshot = cached
		fromCache = true
		warnings = append(warnings, issue.Sanitize(fetchErr.Error()))
	} else {
		writeError(w, mapIssueError(fetchErr))
		return
	}
	index, indexErr := backend.IssueIndex(ctx)
	if indexErr != nil {
		warnings = append(warnings, issue.Sanitize(indexErr.Error()))
	}
	bound := boundCardOf(index, repo, number)
	_, hasResultProvider := provider.(issue.ResultProvider)

	cleanBody := issue.SanitizeRemoteText(snapshot.Body)
	comments := make([]IssueCommentView, 0, len(snapshot.Comments))
	for _, comment := range snapshot.Comments {
		cleanComment := issue.SanitizeRemoteText(comment.Body)
		comments = append(comments, IssueCommentView{
			Author:    issue.SanitizeRemoteText(comment.Author),
			Body:      cleanComment,
			HTML:      RenderIssueMarkdown(cleanComment),
			CreatedAt: formatIssueTime(comment.CreatedAt),
			URL:       safeExternalURL(comment.URL),
		})
	}
	writeJSON(w, http.StatusOK, IssueDetailResponse{
		Repository:       issueRepoInfo(repo),
		Number:           snapshot.Number,
		Title:            issue.SanitizeRemoteText(snapshot.Title),
		State:            issue.SanitizeRemoteText(snapshot.State),
		Author:           issue.SanitizeRemoteText(snapshot.Author),
		URL:              safeExternalURL(snapshot.URL),
		Labels:           sanitizeStrings(snapshot.Labels),
		Assignees:        sanitizeStrings(snapshot.Assignees),
		Body:             cleanBody,
		HTML:             RenderIssueMarkdown(cleanBody),
		CreatedAt:        formatIssueTime(snapshot.CreatedAt),
		UpdatedAt:        formatIssueTime(snapshot.UpdatedAt),
		FetchedAt:        formatIssueTime(snapshot.FetchedAt),
		FromCache:        fromCache,
		CommentsLoaded:   snapshot.CommentsLoaded,
		Comments:         comments,
		BoundCard:        bound,
		AvailableActions: issueAvailableActions(bound, hasResultProvider),
		Warnings:         warnings,
	})
}

func (s *server) handleIssueImport(w http.ResponseWriter, r *http.Request) {
	number, err := issueNumber(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req IssueImportRequest
	if err := decodeOptionalBody(r, &req); err != nil {
		writeError(w, err)
		return
	}
	lockKey := "issue:" + strconv.Itoa(number)
	if !s.acquire(lockKey) {
		writeJSONError(w, http.StatusConflict, "busy", "another action on this issue is still running")
		return
	}
	defer s.release(lockKey)
	ctx, cancel := context.WithTimeout(r.Context(), writeTimeout)
	defer cancel()
	backend, provider, repo, err := s.resolveIssuesContext(ctx)
	if err != nil {
		writeError(w, err)
		return
	}
	comments := true
	if req.Comments != nil {
		comments = *req.Comments
	}
	result, err := backend.ImportIssue(ctx, provider, repo, number, issue.ImportOptions{
		Type:       strings.TrimSpace(req.Type),
		Large:      req.Large,
		Comments:   comments,
		Language:   strings.TrimSpace(req.Language),
		Difficulty: strings.TrimSpace(req.Difficulty),
		Risk:       strings.TrimSpace(req.Risk),
		Scale:      strings.TrimSpace(req.Scale),
	})
	if err != nil {
		writeError(w, mapIssueError(err))
		return
	}
	writeJSON(w, http.StatusOK, IssueImportResponse{
		TaskID:         result.TaskID,
		State:          result.State,
		Path:           result.Path,
		Existing:       result.Existing,
		SourceKey:      result.SourceKey,
		SourceURL:      safeExternalURL(result.SourceURL),
		CommentsLoaded: result.CommentsLoaded,
	})
}

func parseIssueActionRequest(r *http.Request) (IssueActionRequest, error) {
	var req IssueActionRequest
	if err := decodeOptionalBody(r, &req); err != nil {
		return IssueActionRequest{}, err
	}
	req.Agent = strings.TrimSpace(req.Agent)
	req.Launcher = strings.TrimSpace(req.Launcher)
	req.OperationID = strings.TrimSpace(req.OperationID)
	for _, value := range []string{req.Agent, req.Launcher} {
		if value != "" && !overridePattern.MatchString(value) {
			return IssueActionRequest{}, newStatusError(http.StatusBadRequest, "invalid_request", "agent and launcher must be valid names")
		}
	}
	return req, nil
}

func (s *server) resolveTriageSettings(backend issuesBackend, req IssueActionRequest) (launch.TriagePreview, error) {
	preview, err := backend.PreviewTriage(req.Agent, req.Launcher)
	if err != nil {
		return launch.TriagePreview{}, mapIssueError(err)
	}
	launcher := cmp.Or(req.Launcher, preview.Launcher)
	if !s.backend.ContainerLauncher(launcher) {
		return launch.TriagePreview{}, newStatusError(http.StatusConflict, "launcher_not_supported", "launcher "+launcher+" cannot start an agent without a terminal")
	}
	preview.Launcher = launcher
	if req.Agent != "" {
		preview.Agent = req.Agent
	}
	return preview, nil
}

func (s *server) handleIssueTakeover(w http.ResponseWriter, r *http.Request) {
	number, err := issueNumber(r)
	if err != nil {
		writeError(w, err)
		return
	}
	req, err := parseIssueActionRequest(r)
	if err != nil {
		writeError(w, err)
		return
	}
	lockKey := "issue:" + strconv.Itoa(number)
	if !s.acquire(lockKey) {
		writeJSONError(w, http.StatusConflict, "busy", "another action on this issue is still running")
		return
	}
	defer s.release(lockKey)
	ctx, cancel := context.WithTimeout(r.Context(), writeTimeout)
	defer cancel()
	backend, provider, repo, err := s.resolveIssuesContext(ctx)
	if err != nil {
		writeError(w, err)
		return
	}
	index, err := backend.IssueIndex(ctx)
	if err != nil {
		writeError(w, mapIssueError(err))
		return
	}
	if bound := boundCardOf(index, repo, number); bound != nil {
		writeJSONError(w, http.StatusConflict, "already_bound", "issue is already bound to card "+bound.TaskID)
		return
	}
	preview, err := s.resolveTriageSettings(backend, req)
	if err != nil {
		writeError(w, err)
		return
	}
	outcome, err := backend.StartIssueTriage(ctx, provider, repo, number, issue.TriageOptions{
		OperationID: req.OperationID,
		Agent:       preview.Agent,
		Launcher:    preview.Launcher,
	}, false)
	if err != nil {
		writeError(w, mapIssueError(err))
		return
	}
	writeJSON(w, http.StatusOK, IssueTriageResponse{
		Number:   number,
		Agent:    outcome.Agent,
		Launcher: outcome.Launcher,
		Address:  outcome.Address,
		Warnings: outcome.Warnings,
	})
}

func (s *server) handleIssueRefine(w http.ResponseWriter, r *http.Request) {
	number, err := issueNumber(r)
	if err != nil {
		writeError(w, err)
		return
	}
	req, err := parseIssueActionRequest(r)
	if err != nil {
		writeError(w, err)
		return
	}
	lockKey := "issue:" + strconv.Itoa(number)
	if !s.acquire(lockKey) {
		writeJSONError(w, http.StatusConflict, "busy", "another action on this issue is still running")
		return
	}
	defer s.release(lockKey)
	ctx, cancel := context.WithTimeout(r.Context(), writeTimeout)
	defer cancel()
	backend, provider, repo, err := s.resolveIssuesContext(ctx)
	if err != nil {
		writeError(w, err)
		return
	}
	index, err := backend.IssueIndex(ctx)
	if err != nil {
		writeError(w, mapIssueError(err))
		return
	}
	bound := boundCardOf(index, repo, number)
	if bound == nil {
		writeJSONError(w, http.StatusConflict, "not_bound", "issue is not bound to a task card")
		return
	}
	if bound.State != "backlog" {
		writeJSONError(w, http.StatusConflict, "invalid_state", "only issues bound to a backlog card can be refined")
		return
	}
	preview, err := s.resolveTriageSettings(backend, req)
	if err != nil {
		writeError(w, err)
		return
	}
	outcome, err := backend.StartIssueTriage(ctx, provider, repo, number, issue.TriageOptions{
		OperationID: req.OperationID,
		CardID:      bound.TaskID,
		Agent:       preview.Agent,
		Launcher:    preview.Launcher,
	}, true)
	if err != nil {
		writeError(w, mapIssueError(err))
		return
	}
	writeJSON(w, http.StatusOK, IssueTriageResponse{
		Number:   number,
		TaskID:   bound.TaskID,
		Agent:    outcome.Agent,
		Launcher: outcome.Launcher,
		Address:  outcome.Address,
		Warnings: outcome.Warnings,
	})
}

func (s *server) handleIssueResult(w http.ResponseWriter, r *http.Request) {
	number, err := issueNumber(r)
	if err != nil {
		writeError(w, err)
		return
	}
	req, err := parseIssueActionRequest(r)
	if err != nil {
		writeError(w, err)
		return
	}
	lockKey := "issue:" + strconv.Itoa(number)
	if !s.acquire(lockKey) {
		writeJSONError(w, http.StatusConflict, "busy", "another action on this issue is still running")
		return
	}
	defer s.release(lockKey)
	ctx, cancel := context.WithTimeout(r.Context(), writeTimeout)
	defer cancel()
	backend, provider, repo, err := s.resolveIssuesContext(ctx)
	if err != nil {
		writeError(w, err)
		return
	}
	resultProvider, ok := provider.(issue.ResultProvider)
	if !ok {
		writeJSONError(w, http.StatusConflict, "result_unavailable", "the issue provider does not support result synchronization")
		return
	}
	index, err := backend.IssueIndex(ctx)
	if err != nil {
		writeError(w, mapIssueError(err))
		return
	}
	bound := boundCardOf(index, repo, number)
	if bound == nil {
		writeJSONError(w, http.StatusConflict, "not_bound", "issue is not bound to a task card")
		return
	}
	if !bound.WorkReady {
		writeJSONError(w, http.StatusConflict, "work_not_ready", "bound task work is not ready for result synchronization")
		return
	}
	preview, err := s.resolveTriageSettings(backend, req)
	if err != nil {
		writeError(w, err)
		return
	}
	outcome, err := backend.StartIssueResult(ctx, resultProvider, repo, number, issue.TriageOptions{
		OperationID: req.OperationID,
		CardID:      bound.TaskID,
		Agent:       preview.Agent,
		Launcher:    preview.Launcher,
	})
	if err != nil {
		writeError(w, mapIssueError(err))
		return
	}
	writeJSON(w, http.StatusOK, IssueTriageResponse{
		Number:   number,
		TaskID:   bound.TaskID,
		Agent:    outcome.Agent,
		Launcher: outcome.Launcher,
		Address:  outcome.Address,
		Warnings: outcome.Warnings,
	})
}

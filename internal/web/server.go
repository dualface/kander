package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

var supportedLanguages = []string{"cn", "en", "ja"}

type server struct {
	backend   Backend
	ctx       context.Context
	csrfToken string
	language  string
	assets    http.Handler
	now       func() time.Time
	busyMu    sync.Mutex
	busy      map[string]struct{}
}

func newServer(ctx context.Context, backend Backend, csrfToken, language string, assets http.Handler) *server {
	return &server{backend: backend, ctx: ctx, csrfToken: csrfToken, language: normalizeLanguage(language, "cn"), assets: assets, now: time.Now, busy: map[string]struct{}{}}
}

func normalizeLanguage(value, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "cn", "zh", "zh-cn":
		return "cn"
	case "en":
		return "en"
	case "ja":
		return "ja"
	}
	return fallback
}

func (s *server) requestLanguage(r *http.Request) string {
	return normalizeLanguage(r.URL.Query().Get("lang"), s.language)
}

func (s *server) acquire(key string) bool {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	if _, taken := s.busy[key]; taken {
		return false
	}
	s.busy[key] = struct{}{}
	return true
}

func (s *server) release(key string) {
	s.busyMu.Lock()
	delete(s.busy, key)
	s.busyMu.Unlock()
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/projects/{project}/board", s.project(s.handleBoard))
	mux.HandleFunc("GET /api/projects/{project}/tasks/{id}", s.project(s.handleTask))
	mux.HandleFunc("GET /api/projects/{project}/tasks/{id}/documents/{path...}", s.project(s.handleDocument))
	mux.HandleFunc("GET /api/projects/{project}/events", s.project(s.handleEvents))
	mux.HandleFunc("GET /api/projects/{project}/events/history", s.project(s.handleHistory))
	mux.HandleFunc("GET /api/projects/{project}/tasks/{id}/start-preview", s.project(s.handleStartPreview))
	mux.HandleFunc("POST /api/projects/{project}/tasks/{id}/start", s.project(s.handleStart))
	mux.HandleFunc("POST /api/projects/{project}/tasks/{id}/move", s.project(s.handleMove))
	mux.HandleFunc("POST /api/projects/{project}/tasks/{id}/focus", s.project(s.handleFocus))
	mux.HandleFunc("GET /api/projects/{project}/chat/preview", s.project(s.handleChatPreview))
	mux.HandleFunc("POST /api/projects/{project}/chat/start", s.project(s.handleChatStart))
	mux.Handle("/", s.assets)
	return mux
}

func (s *server) project(next func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("project")
		active := s.backend.Project().Name
		if name != active {
			ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
			known, err := s.backend.KnownProject(ctx, name)
			cancel()
			switch {
			case err != nil:
				writeError(w, err)
			case !known:
				writeJSONError(w, http.StatusNotFound, "not_found", "unknown project")
			default:
				writeJSONError(w, http.StatusForbidden, "readonly_project", "only the active project of this directory is available")
			}
			return
		}
		next(w, r)
	}
}

func normalizeTask(value string) (string, error) {
	id, err := board.NormalizeTaskID(value)
	if err != nil {
		return "", newStatusError(http.StatusBadRequest, "invalid_task_id", err.Error())
	}
	return id, nil
}

func taskID(r *http.Request) (string, error) { return normalizeTask(r.PathValue("id")) }

func parseBool(value string) bool {
	parsed, err := strconv.ParseBool(value)
	return err == nil && parsed
}

type ProjectMeta struct {
	Name string `json:"name"`
	ID   string `json:"id"`
	Root string `json:"root"`
}

type MetaResponse struct {
	ActiveProject      ProjectMeta       `json:"active_project"`
	ServerURL          string            `json:"server_url"`
	Language           string            `json:"language"`
	SupportedLanguages []string          `json:"supported_languages"`
	CSRFToken          string            `json:"csrf_token"`
	ThemeDefault       string            `json:"theme_default"`
	I18n               map[string]string `json:"i18n"`
	Capabilities       map[string]bool   `json:"capabilities"`
}

func (s *server) handleMeta(w http.ResponseWriter, r *http.Request) {
	lang := s.requestLanguage(r)
	messages, err := loadCatalog(lang)
	if err != nil {
		writeError(w, err)
		return
	}
	info := s.backend.Project()
	writeJSON(w, http.StatusOK, MetaResponse{
		ActiveProject: ProjectMeta{Name: info.Name, ID: info.ID, Root: info.Root}, ServerURL: info.ServerURL, Language: lang,
		SupportedLanguages: supportedLanguages, CSRFToken: s.csrfToken, ThemeDefault: "auto", I18n: messages,
		Capabilities: map[string]bool{"events": true, "start": true, "move": true, "focus": true, "chat": true, "history": true},
	})
}

func (s *server) handleBoard(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(query) > 200 {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "search text too long")
		return
	}
	response, err := s.buildBoard(r.Context(), parseBool(r.URL.Query().Get("include_archived")), query)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func defaultLanguage() string {
	return normalizeLanguage(config.ResolveLanguage(), "en")
}

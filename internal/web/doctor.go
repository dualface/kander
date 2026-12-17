package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	doctorSlot     = "doctor"
	doctorMaxLines = 5000
	doctorMaxText  = 4096
)

var (
	doctorPing        = heartbeat
	doctorAttachGrace = time.Minute
)

type doctorLine struct {
	Seq     int    `json:"seq"`
	Level   string `json:"level"`
	Section string `json:"section"`
	Text    string `json:"text"`
}

type doctorOutcome struct {
	Healthy  bool
	Canceled bool
}

type doctorBackend interface {
	StreamDoctor(ctx context.Context, show func(level, section, text string)) doctorOutcome
}

type doctorSummary struct {
	Lines      int    `json:"lines"`
	OK         int    `json:"ok"`
	Warnings   int    `json:"warnings"`
	Errors     int    `json:"errors"`
	Actions    int    `json:"actions"`
	Truncated  bool   `json:"truncated"`
	Conclusion string `json:"conclusion"`
}

type doctorDone struct {
	Healthy  bool          `json:"healthy"`
	Canceled bool          `json:"canceled"`
	Summary  doctorSummary `json:"summary"`
}

type doctorRunResponse struct {
	RunID string `json:"run_id"`
}

type doctorRun struct {
	id           string
	ctx          context.Context
	cancel       context.CancelFunc
	mu           sync.Mutex
	lines        []doctorLine
	summary      doctorSummary
	finished     bool
	outcome      doctorOutcome
	changed      chan struct{}
	attached     int
	everAttached bool
	orphan       *time.Timer
}

func newDoctorRun(id string, ctx context.Context, cancel context.CancelFunc) *doctorRun {
	return &doctorRun{id: id, ctx: ctx, cancel: cancel, changed: make(chan struct{})}
}

func (r *doctorRun) notifyLocked() {
	close(r.changed)
	r.changed = make(chan struct{})
}

func (r *doctorRun) push(level, section, text string) {
	text = sanitizeDoctorText(text)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished || r.ctx.Err() != nil {
		return
	}
	if len(r.lines) >= doctorMaxLines {
		r.summary.Truncated = true
		return
	}
	line := doctorLine{Seq: len(r.lines) + 1, Level: level, Section: section, Text: text}
	r.lines = append(r.lines, line)
	r.summary.Lines++
	switch level {
	case "ok":
		r.summary.OK++
	case "warn":
		r.summary.Warnings++
	case "error":
		r.summary.Errors++
	case "action":
		r.summary.Actions++
	}
	if text != "" {
		r.summary.Conclusion = text
	}
	r.notifyLocked()
}

func (r *doctorRun) finish(outcome doctorOutcome) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.orphan != nil {
		r.orphan.Stop()
	}
	r.finished = true
	r.outcome = outcome
	r.notifyLocked()
}

func (r *doctorRun) attach() {
	r.mu.Lock()
	r.attached++
	r.everAttached = true
	r.mu.Unlock()
}

func (r *doctorRun) detach() {
	r.mu.Lock()
	r.attached--
	abandoned := r.attached == 0 && !r.finished
	r.mu.Unlock()
	if abandoned {
		r.cancel()
	}
}

func (r *doctorRun) abandonIfOrphaned() {
	r.mu.Lock()
	orphaned := !r.everAttached && !r.finished
	r.mu.Unlock()
	if orphaned {
		r.cancel()
	}
}

type doctorView struct {
	lines   []doctorLine
	done    *doctorDone
	changed <-chan struct{}
}

func (r *doctorRun) view(after int) doctorView {
	r.mu.Lock()
	defer r.mu.Unlock()
	view := doctorView{changed: r.changed}
	if after < len(r.lines) {
		view.lines = append([]doctorLine(nil), r.lines[max(after, 0):]...)
	}
	if r.finished {
		view.done = &doctorDone{Healthy: r.outcome.Healthy && !r.outcome.Canceled, Canceled: r.outcome.Canceled, Summary: r.summary}
	}
	return view
}

type doctorManager struct {
	mu      sync.Mutex
	current *doctorRun
	wg      sync.WaitGroup
}

var doctorManagers sync.Map

func (s *server) doctor() *doctorManager {
	if existing, ok := doctorManagers.Load(s); ok {
		return existing.(*doctorManager)
	}
	manager := &doctorManager{}
	actual, loaded := doctorManagers.LoadOrStore(s, manager)
	if !loaded {
		context.AfterFunc(s.ctx, func() {
			manager.mu.Lock()
			current := manager.current
			manager.mu.Unlock()
			if current != nil {
				current.cancel()
			}
			manager.wg.Wait()
			doctorManagers.Delete(s)
		})
	}
	return actual.(*doctorManager)
}

func (m *doctorManager) lookup(id string) *doctorRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil && m.current.id == id {
		return m.current
	}
	return nil
}

func newRunID() (string, error) {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func init() { registerRoutes(registerDoctor) }

func registerDoctor(s *server, mux *http.ServeMux) {
	mux.HandleFunc("POST /api/doctor/run", s.guarded(s.handleDoctorRun))
	mux.HandleFunc("GET /api/doctor/stream/{run}", s.guarded(s.handleDoctorStream))
}

func (s *server) doctorBackend() (doctorBackend, error) {
	backend, ok := s.backend.(doctorBackend)
	if !ok {
		return nil, newStatusError(http.StatusNotImplemented, "not_available", "doctor is not available")
	}
	return backend, nil
}

func (s *server) handleDoctorRun(w http.ResponseWriter, r *http.Request) {
	backend, err := s.doctorBackend()
	if err != nil {
		writeError(w, err)
		return
	}
	id, err := newRunID()
	if err != nil {
		writeError(w, err)
		return
	}
	if !s.acquire(doctorSlot) {
		writeJSONError(w, http.StatusConflict, "doctor_running", "a doctor run is already in progress")
		return
	}
	manager := s.doctor()
	ctx, cancel := context.WithCancel(s.ctx)
	run := newDoctorRun(id, ctx, cancel)
	run.orphan = time.AfterFunc(doctorAttachGrace, run.abandonIfOrphaned)
	manager.mu.Lock()
	manager.current = run
	manager.mu.Unlock()
	manager.wg.Add(1)
	go func() {
		defer manager.wg.Done()
		defer cancel()
		outcome := backend.StreamDoctor(ctx, run.push)
		if ctx.Err() != nil {
			outcome.Canceled = true
		}
		s.release(doctorSlot)
		run.finish(outcome)
	}()
	writeJSON(w, http.StatusOK, doctorRunResponse{RunID: id})
}

func (s *server) handleDoctorStream(w http.ResponseWriter, r *http.Request) {
	run := s.doctor().lookup(r.PathValue("run"))
	if run == nil {
		writeJSONError(w, http.StatusNotFound, "not_found", "unknown doctor run")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "internal", "streaming unsupported")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	after, _ := strconv.Atoi(strings.TrimSpace(r.Header.Get("Last-Event-ID")))
	run.attach()
	defer run.detach()
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		return
	}
	flusher.Flush()
	ticker := time.NewTicker(doctorPing)
	defer ticker.Stop()
	for {
		view := run.view(after)
		for _, line := range view.lines {
			if err := writeSSEWithID(w, flusher, line.Seq, "line", line); err != nil {
				return
			}
			after = line.Seq
		}
		if view.done != nil {
			_ = writeSSE(w, flusher, "done", view.done)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-view.changed:
		}
	}
}

func writeSSEWithID(w http.ResponseWriter, flusher http.Flusher, id int, event string, value any) error {
	if _, err := fmt.Fprintf(w, "id: %d\n", id); err != nil {
		return err
	}
	return writeSSE(w, flusher, event, value)
}

var (
	ansiSequence  = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|\x1b[@-Z\\\\-_]")
	bearerToken   = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`)
	secretAssigns = regexp.MustCompile(`(?i)\b([A-Za-z0-9_.-]*(?:token|secret|passw(?:or)?d|api[_-]?key|authorization|credential)[A-Za-z0-9_.-]*)(\s*[=:]\s*)\S+`)
)

func sanitizeDoctorText(text string) string {
	text = ansiSequence.ReplaceAllString(text, "")
	var builder strings.Builder
	for _, r := range text {
		switch {
		case r == '\t':
			builder.WriteString("    ")
		case unicode.IsControl(r):
		default:
			builder.WriteRune(r)
		}
	}
	text = strings.TrimRight(builder.String(), " ")
	text = bearerToken.ReplaceAllString(text, "Bearer ***")
	text = secretAssigns.ReplaceAllString(text, "${1}${2}***")
	if runes := []rune(text); len(runes) > doctorMaxText {
		text = string(runes[:doctorMaxText]) + "…"
	}
	return text
}

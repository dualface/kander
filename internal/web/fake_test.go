package web

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/liveness"
)

type fakeBackend struct {
	mu sync.Mutex

	project     ProjectInfo
	known       map[string]bool
	list        api.TaskList
	listErr     error
	lastSearch  string
	tasks       map[string]api.Task
	documents   map[string]api.Document
	decisions   api.DecisionList
	local       map[string]bool
	observed    []liveness.Report
	observeSeen []liveness.AgentStatusInput
	problem     error
	preview     launch.StartPreview
	previewErr  error
	previewFn   func(ctx context.Context, id, agent, launcher string) (launch.StartPreview, error)
	containers  map[string]bool
	startResult launch.StartResult
	startErr    error
	startCalls  []string
	startRevs   []*uint64
	startGate   chan struct{}
	moves       []api.Move
	moveErr     error
	focusOK     bool
	focusMsg    string
	focusCalls  []string
	chatPreview launch.ChatPreview
	chatResult  launch.ChatResult
	chatErr     error
	chatCalls   []string

	pages       chan api.EventPage
	streamErr   chan error
	streamCalls []api.EventStreamOptions
	history     api.EventHistoryPage
	historyOpts []api.EventHistoryOptions
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{
		project:    ProjectInfo{Name: "demo", ID: "p-demo", ServerURL: "http://127.0.0.1:7979", Root: "/srv/demo"},
		known:      map[string]bool{"demo": true, "other": true},
		tasks:      map[string]api.Task{},
		documents:  map[string]api.Document{},
		local:      map[string]bool{},
		containers: map[string]bool{"tmux": true, "foreground": false},
		pages:      make(chan api.EventPage, 8),
		streamErr:  make(chan error, 8),
		focusOK:    true,
		focusMsg:   "focused",
	}
}

func (f *fakeBackend) Project() ProjectInfo        { return f.project }
func (f *fakeBackend) Location(task string) string { return f.project.Root + "/" + task }
func (f *fakeBackend) KnownProject(_ context.Context, name string) (bool, error) {
	return f.known[name], nil
}

func (f *fakeBackend) List(_ context.Context, search string) (api.TaskList, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastSearch = search
	return f.list, f.listErr
}

func (f *fakeBackend) Task(_ context.Context, id string) (api.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	task, ok := f.tasks[id]
	if !ok {
		return api.Task{}, &api.Error{Code: api.CodeNotFound, Message: "missing " + id}
	}
	return task, nil
}

func (f *fakeBackend) Decisions(context.Context, string) (api.DecisionList, error) {
	return f.decisions, nil
}

func (f *fakeBackend) Document(_ context.Context, id, path string) (api.Document, error) {
	document, ok := f.documents[id+"/"+path]
	if !ok {
		return api.Document{}, &api.Error{Code: api.CodeNotFound, Message: "missing " + path}
	}
	return document, nil
}

func (f *fakeBackend) EventStream(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error) {
	f.mu.Lock()
	f.streamCalls = append(f.streamCalls, options)
	f.mu.Unlock()
	select {
	case page := <-f.pages:
		return page, nil
	case err := <-f.streamErr:
		return api.EventPage{}, err
	case <-ctx.Done():
		return api.EventPage{}, ctx.Err()
	}
}

func (f *fakeBackend) EventHistory(_ context.Context, options api.EventHistoryOptions) (api.EventHistoryPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.historyOpts = append(f.historyOpts, options)
	return f.history, nil
}

func (f *fakeBackend) SceneIsLocal(task string, _ *api.ClaimView, _, _ string) bool {
	return f.local[task]
}

func (f *fakeBackend) ObserveAgents(_ context.Context, inputs []liveness.AgentStatusInput) []liveness.Report {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.observeSeen = append(f.observeSeen, inputs...)
	return f.observed
}

func (f *fakeBackend) StartProblem(api.Task) error { return f.problem }

func (f *fakeBackend) PreviewStart(ctx context.Context, id, agent, launcher string) (launch.StartPreview, error) {
	if f.previewFn != nil {
		return f.previewFn(ctx, id, agent, launcher)
	}
	if f.previewErr != nil {
		return launch.StartPreview{}, f.previewErr
	}
	preview := f.preview
	if agent != "" {
		preview.Agent = agent
	}
	if launcher != "" {
		preview.Launcher = launcher
	}
	return preview, nil
}

func (f *fakeBackend) ContainerLauncher(name string) bool { return f.containers[name] }

func (f *fakeBackend) Start(_ context.Context, agent, launcher, id string, expectedRevision *uint64) (launch.StartResult, error) {
	f.mu.Lock()
	f.startCalls = append(f.startCalls, agent+"|"+launcher+"|"+id)
	var revCopy *uint64
	if expectedRevision != nil {
		v := *expectedRevision
		revCopy = &v
	}
	f.startRevs = append(f.startRevs, revCopy)
	gate := f.startGate
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return f.startResult, f.startErr
}

func (f *fakeBackend) Move(_ context.Context, id string, request api.Move) (api.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moves = append(f.moves, request)
	if f.moveErr != nil {
		return api.Task{}, f.moveErr
	}
	task := f.tasks[id]
	task.State = request.State
	task.Revision++
	f.tasks[id] = task
	return task, nil
}

func (f *fakeBackend) Focus(_ context.Context, window string) (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.focusCalls = append(f.focusCalls, window)
	return f.focusOK, f.focusMsg
}

func (f *fakeBackend) PreviewChat() (launch.ChatPreview, error) { return f.chatPreview, nil }

func (f *fakeBackend) StartChat(message string) (launch.ChatResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chatCalls = append(f.chatCalls, message)
	return f.chatResult, f.chatErr
}

type harness struct {
	t       *testing.T
	backend *fakeBackend
	server  *httptest.Server
	guard   *guard
	client  *http.Client
	web     *server
	cancel  context.CancelFunc
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWrapped(t, func(backend *fakeBackend) Backend { return backend })
}

func newHarnessWrapped(t *testing.T, wrap func(*fakeBackend) Backend) *harness {
	t.Helper()
	backend := newFakeBackend()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	assets, err := newAssetHandler()
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewUnstartedServer(nil)
	httpServer.Start()
	t.Cleanup(httpServer.Close)
	bound := netip.MustParseAddrPort(httpServer.Listener.Addr().String())
	handler, err := newGuardedHandler(ctx, bound, nil, wrap(backend), "en", assets)
	if err != nil {
		t.Fatal(err)
	}
	httpServer.Config.Handler = handler.guard
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &harness{t: t, backend: backend, server: httpServer, guard: handler.guard, client: client, web: handler.server, cancel: cancel}
}

func (h *harness) login() {
	h.t.Helper()
	response, err := h.client.Get(h.server.URL + "/?token=" + h.guard.launchToken)
	if err != nil {
		h.t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusSeeOther {
		h.t.Fatalf("login status = %d", response.StatusCode)
	}
}

func (h *harness) do(method, path, body string, headers map[string]string) *http.Response {
	h.t.Helper()
	request, err := http.NewRequest(method, h.server.URL+path, strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := h.client.Do(request)
	if err != nil {
		h.t.Fatal(err)
	}
	return response
}

func (h *harness) post(path, body string) *http.Response {
	h.t.Helper()
	return h.do(http.MethodPost, path, body, map[string]string{
		"Content-Type": "application/json", csrfHeader: h.guard.csrfToken, "Origin": h.server.URL,
	})
}

func errorCode(t *testing.T, response *http.Response) string {
	t.Helper()
	defer response.Body.Close()
	var body errorBody
	if err := decodeJSON(response, &body); err != nil {
		t.Fatal(err)
	}
	return body.Error.Code
}

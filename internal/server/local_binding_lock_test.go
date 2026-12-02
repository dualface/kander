package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

// bindingGate stops a registration at the local-scan stage of bindRepository
// until the test releases it, and records whether Server.mu was free at the
// local-scan stage and held at the local-write stage.
type bindingGate struct {
	arrived    chan struct{}
	release    chan struct{}
	releaseOne sync.Once
	scanFree   chan bool
	writeHeld  chan bool
}

// installBindingGate sets the hook once, before the test sends any request:
// the hook field has no lock, so it never changes while the server runs.
func installBindingGate(f *policyFixture) *bindingGate {
	g := &bindingGate{arrived: make(chan struct{}, 1), release: make(chan struct{}), scanFree: make(chan bool, 1), writeHeld: make(chan bool, 1)}
	s := f.srv
	f.policyProject().bindingFaultHook = func(stage string) {
		switch stage {
		case "local-scan":
			// Background work such as the start order sweep holds Server.mu
			// briefly; retry before deciding the scan runs under it.
			free := false
			for range 50 {
				if s.mu.TryLock() {
					s.mu.Unlock()
					free = true
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			record(g.scanFree, free)
			record(g.arrived, struct{}{})
			<-g.release
		case "local-write":
			if s.mu.TryLock() {
				s.mu.Unlock()
				record(g.writeHeld, false)
				return
			}
			record(g.writeHeld, true)
		}
		// Other stages, such as the audit-appended and registry-replaced
		// stages of a rebind, pass without blocking.
	}
	f.t.Cleanup(g.open)
	return g
}

func record[T any](ch chan T, value T) {
	select {
	case ch <- value:
	default:
	}
}

func (g *bindingGate) open() { g.releaseOne.Do(func() { close(g.release) }) }

func (g *bindingGate) waitScan(t *testing.T) {
	t.Helper()
	select {
	case <-g.arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("registration never reached the local scan")
	}
}

type bindingAnswer struct {
	status int
	body   []byte
	err    error
}

func (a bindingAnswer) project(t *testing.T) api.Project {
	t.Helper()
	if a.err != nil {
		t.Fatal(a.err)
	}
	var info api.Project
	if err := json.Unmarshal(a.body, &info); err != nil {
		t.Fatalf("decode %s: %v", a.body, err)
	}
	return info
}

// bindingCall sends one raw request so the test sees the HTTP status.
func bindingCall(f *policyFixture, timeout time.Duration, method, path string, body any, key string) bindingAnswer {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return bindingAnswer{err: err}
		}
	}
	req, err := http.NewRequest(method, f.http.URL+path, bytes.NewReader(payload))
	if err != nil {
		return bindingAnswer{err: err}
	}
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	req.Header.Set(api.HeaderClientID, "policy-client")
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set(api.HeaderIdempotencyKey, key)
	}
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return bindingAnswer{err: err}
	}
	defer resp.Body.Close()
	var out bytes.Buffer
	_, err = out.ReadFrom(resp.Body)
	return bindingAnswer{status: resp.StatusCode, body: out.Bytes(), err: err}
}

func bindingAsync(call func() bindingAnswer) chan bindingAnswer {
	done := make(chan bindingAnswer, 1)
	go func() { done <- call() }()
	return done
}

func awaitBinding(t *testing.T, done chan bindingAnswer) bindingAnswer {
	t.Helper()
	select {
	case answer := <-done:
		return answer
	case <-time.After(10 * time.Second):
		t.Fatal("request did not return")
		return bindingAnswer{}
	}
}

func bindingLocal() string { return api.LocalRemote("policy-client", strings.Repeat("a", 64)) }

func registerLocal(f *policyFixture, req api.RegisterProject) chan bindingAnswer {
	return bindingAsync(func() bindingAnswer {
		return bindingCall(f, 30*time.Second, http.MethodPost, "/api/v1/projects", req, "")
	})
}

func bindingRegistryBytes(t *testing.T, f *policyFixture) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.data, "projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLocalBindingScanReleasesServerLock(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	g := installBindingGate(f)
	done := registerLocal(f, api.RegisterProject{Name: "golf", Local: bindingLocal()})
	g.waitScan(t)
	g.open()
	answer := awaitBinding(t, done)
	if answer.status != http.StatusOK || answer.project(t).Remote != bindingLocal() {
		t.Fatalf("registration: %d %s", answer.status, answer.body)
	}
	if !<-g.scanFree {
		t.Fatal("the in-flight work scan ran under Server.mu")
	}
	select {
	case held := <-g.writeHeld:
		if !held {
			t.Fatal("the binding write ran without Server.mu")
		}
	default:
		t.Fatal("the binding write never reached the local-write stage")
	}
}

func TestLocalBindingWriteRacesNoRegistryReader(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	g := installBindingGate(f)
	done := registerLocal(f, api.RegisterProject{Name: "golf", Local: bindingLocal()})
	g.waitScan(t)
	// A scan under Server.mu would block the reader below until the release
	// it waits for; fail at once instead (the gate cleanup releases the scan).
	if !<-g.scanFree {
		t.Fatal("the in-flight work scan ran under Server.mu")
	}
	stop := make(chan struct{})
	started := make(chan struct{})
	reader := make(chan struct{})
	go func() {
		defer close(reader)
		for reads := 0; ; reads++ {
			// Read once before checking stop, so the reader covers the
			// whole span from the release to the answer.
			for _, info := range f.srv.projectInfos() {
				_ = info.Remote
			}
			if reads == 0 {
				close(started)
			}
			select {
			case <-stop:
				return
			default:
			}
		}
	}()
	var stopOnce sync.Once
	stopReader := func() {
		stopOnce.Do(func() { close(stop) })
		<-reader
	}
	// Release the scan before waiting for the reader: it may wait for Server.mu.
	t.Cleanup(func() {
		g.open()
		stopReader()
	})
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the registry reader never completed a read during the scan")
	}
	g.open()
	answer := awaitBinding(t, done)
	stopReader()
	if answer.status != http.StatusOK || answer.project(t).Remote != bindingLocal() {
		t.Fatalf("registration: %d %s", answer.status, answer.body)
	}
}

func TestLocalBindingScanDoesNotBlockOtherProjects(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	id := f.todo("binding-busy")
	if _, err := f.project.Claim(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-only", ClientID: "policy-client", ExecutionID: "exec-local", Owner: "codex"}); err != nil {
		t.Fatal(err)
	}
	other, err := f.client.Register(t.Context(), "hotel", "")
	if err != nil {
		t.Fatal(err)
	}
	before := bindingRegistryBytes(t, f)
	g := installBindingGate(f)
	// Rule 7: no origin and no mode keeps a busy project unbound.
	done := registerLocal(f, api.RegisterProject{Name: "golf", Local: bindingLocal()})
	g.waitScan(t)
	read := bindingCall(f, 2*time.Second, http.MethodGet, "/api/v1/projects/"+other.ID, nil, "")
	if read.err != nil || read.status != http.StatusOK {
		t.Fatalf("other project during the scan: %d %v", read.status, read.err)
	}
	g.open()
	answer := awaitBinding(t, done)
	if answer.status != http.StatusOK || answer.project(t).Remote != "" {
		t.Fatalf("busy registration: %d %s", answer.status, answer.body)
	}
	if !bytes.Equal(before, bindingRegistryBytes(t, f)) {
		t.Fatal("a deferred binding changed projects.json")
	}
}

func TestLocalBindingScanAllowsNewProjectRegistration(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	g := installBindingGate(f)
	done := registerLocal(f, api.RegisterProject{Name: "golf", Local: bindingLocal()})
	g.waitScan(t)
	created := bindingCall(f, 2*time.Second, http.MethodPost, "/api/v1/projects", api.RegisterProject{Name: "india"}, "")
	if created.err != nil || created.status != http.StatusCreated {
		t.Fatalf("new project during the scan: %d %s %v", created.status, created.body, created.err)
	}
	g.open()
	answer := awaitBinding(t, done)
	if answer.status != http.StatusOK || answer.project(t).Remote != bindingLocal() {
		t.Fatalf("registration: %d %s", answer.status, answer.body)
	}
	var reg registry
	if err := json.Unmarshal(bindingRegistryBytes(t, f), &reg); err != nil {
		t.Fatal(err)
	}
	remotes := map[string]string{}
	for _, p := range reg.Projects {
		remotes[p.Name] = p.Remote
	}
	if remote, ok := remotes["india"]; !ok || remote != "" {
		t.Fatalf("projects.json lost the concurrent registration: %+v", reg.Projects)
	}
	if remotes["golf"] != bindingLocal() {
		t.Fatalf("projects.json lost the binding: %+v", reg.Projects)
	}
}

func TestLocalBindingScanSerializesRebind(t *testing.T) {
	// Authorize runs in the server before the rebind takes the project lock,
	// so its signal proves the rebind reached the server during the scan.
	rebindArrived := make(chan struct{}, 1)
	f := newPolicyFixture(t, Hooks{Authorize: func(_ context.Context, r Request) error {
		if r.Method == http.MethodPost && strings.HasSuffix(r.Pattern, "/binding") {
			record(rebindArrived, struct{}{})
		}
		return nil
	}})
	g := installBindingGate(f)
	done := registerLocal(f, api.RegisterProject{Name: "golf", Local: bindingLocal()})
	g.waitScan(t)
	const target = "https://example.invalid/new"
	rebound := bindingAsync(func() bindingAnswer {
		return bindingCall(f, 30*time.Second, http.MethodPost, "/api/v1/projects/"+f.info.ID+"/binding", api.ProjectBindingUpdate{ExpectedRemote: bindingLocal(), Remote: target}, "rebind-during-scan")
	})
	select {
	case <-rebindArrived:
	case answer := <-rebound:
		t.Fatalf("rebind answered before it reached the server: %d %s %v", answer.status, answer.body, answer.err)
	case <-time.After(10 * time.Second):
		t.Fatal("rebind never reached the server")
	}
	select {
	case answer := <-rebound:
		t.Fatalf("rebind answered while the registration held the project: %d %s %v", answer.status, answer.body, answer.err)
	case <-time.After(200 * time.Millisecond):
	}
	g.open()
	if answer := awaitBinding(t, done); answer.status != http.StatusOK || answer.project(t).Remote != bindingLocal() {
		t.Fatalf("registration: %d %s", answer.status, answer.body)
	}
	answer := awaitBinding(t, rebound)
	if answer.status != http.StatusOK || answer.project(t).Remote != target {
		t.Fatalf("rebind: %d %s", answer.status, answer.body)
	}
}

func TestLocalBindingShutdownDuringScan(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	g := installBindingGate(f)
	s := f.srv
	type result struct{ err error }
	registered := make(chan result, 1)
	// Call register directly so HTTP shutdown does not interfere.
	go func() {
		_, _, err := s.register(api.RegisterProject{Name: "golf", Local: bindingLocal()})
		registered <- result{err}
	}()
	g.waitScan(t)
	closed := make(chan error, 1)
	// One deadline from the start of Close bounds the whole shutdown.
	limit := time.NewTimer(10 * time.Second)
	defer limit.Stop()
	go func() { closed <- s.Close() }()
	for !s.closing.Load() {
		select {
		case <-limit.C:
			t.Fatal("shutdown never started")
		case <-time.After(time.Millisecond):
		}
	}
	g.open()
	select {
	case r := <-registered:
		if !api.IsCode(r.err, api.CodeNotReady) {
			t.Fatalf("registration during shutdown: %v", r.err)
		}
	case <-limit.C:
		t.Fatal("registration did not return")
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-limit.C:
		t.Fatal("shutdown did not finish within 10 seconds")
	}
	var reg registry
	if err := json.Unmarshal(bindingRegistryBytes(t, f), &reg); err != nil {
		t.Fatal(err)
	}
	for _, p := range reg.Projects {
		if p.Name == "golf" && p.Remote != "" {
			t.Fatalf("shutdown let the binding through: %+v", p)
		}
	}
}

package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

type gatewayMode int

const (
	_ gatewayMode = iota

	gatewayAuditFails

	gatewayLostReply

	gatewayRefuse

	gatewayHangUp
)

type gatewayReply struct {
	mode   gatewayMode
	status int
	code   string
}

type gatewaySend struct {
	request string
	key     string
	body    []byte
	answer  api.CollabAnswer
	at      time.Time

	status int
	code   string
}

func (s gatewaySend) String() string {
	return fmt.Sprintf("{%s %s rev=%d %q at=%s status=%d}", s.request, s.key, s.answer.ExpectedRevision, s.answer.Note, s.at.Format(time.TimeOnly), s.status)
}

type gatewayTap struct {
	now func() time.Time

	reply func(send gatewaySend, prior int) gatewayReply

	mu     sync.Mutex
	sends  []gatewaySend
	audits map[string]int
}

func newGateway(reply func(gatewaySend, int) gatewayReply) *gatewayTap {
	return &gatewayTap{reply: reply, audits: map[string]int{}}
}

func (g *gatewayTap) harness(t *testing.T) *harness {
	h := newHarnessWrapped(t, 0, g.wrap)
	g.now = h.now
	return h
}

func (g *gatewayTap) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/answer") {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		var answer api.CollabAnswer
		if err != nil || json.Unmarshal(body, &answer) != nil {
			http.Error(w, "unreadable test answer", http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		segments := strings.Split(r.URL.Path, "/")
		send := gatewaySend{request: segments[len(segments)-2], key: r.Header.Get(api.HeaderIdempotencyKey), body: body, answer: answer}
		if g.now != nil {
			send.at = g.now()
		}
		g.mu.Lock()
		prior := 0
		for _, earlier := range g.sends {
			if earlier.key == send.key {
				prior++
			}
		}
		var reply gatewayReply
		if g.reply != nil {
			reply = g.reply(send, prior)
		}
		index := len(g.sends)
		g.sends = append(g.sends, send)
		g.mu.Unlock()
		status, code := g.serve(w, r, next, send.key, reply)
		g.mu.Lock()
		g.sends[index].status, g.sends[index].code = status, code
		g.mu.Unlock()
	})
}

func (g *gatewayTap) serve(w http.ResponseWriter, r *http.Request, next http.Handler, key string, reply gatewayReply) (int, string) {
	switch reply.mode {
	case gatewayRefuse:
		denyTestAnswer(w, reply.status, reply.code)
		return reply.status, reply.code
	case gatewayHangUp:
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
		return 0, ""
	}
	recorded := httptest.NewRecorder()
	next.ServeHTTP(recorded, r)
	committed := recorded.Code < 300
	switch {
	case reply.mode == gatewayLostReply:
		denyTestAnswer(w, http.StatusBadGateway, api.CodeInternal)
		return http.StatusBadGateway, api.CodeInternal
	case committed && reply.mode == gatewayAuditFails:
		denyTestAnswer(w, http.StatusServiceUnavailable, api.CodeNotReady)
		return http.StatusServiceUnavailable, api.CodeNotReady
	case committed:
		g.mu.Lock()
		if g.audits[key] == 0 {
			g.audits[key] = 1
		}
		g.mu.Unlock()
	}
	for name, values := range recorded.Header() {
		w.Header()[name] = values
	}
	w.WriteHeader(recorded.Code)
	_, _ = w.Write(recorded.Body.Bytes())
	var refusal api.Error
	if !committed {
		_ = json.Unmarshal(recorded.Body.Bytes(), &refusal)
	}
	return recorded.Code, refusal.Code
}

func (g *gatewayTap) sendsOf(request, note string) []gatewaySend {
	g.mu.Lock()
	defer g.mu.Unlock()
	var found []gatewaySend
	for _, send := range g.sends {
		if send.request == request && send.answer.Note == note {
			found = append(found, send)
		}
	}
	return found
}

func (g *gatewayTap) ofRequest(request string) []gatewaySend {
	g.mu.Lock()
	defer g.mu.Unlock()
	var found []gatewaySend
	for _, send := range g.sends {
		if send.request == request {
			found = append(found, send)
		}
	}
	return found
}

func (g *gatewayTap) withKey(key string) []gatewaySend {
	g.mu.Lock()
	defer g.mu.Unlock()
	var found []gatewaySend
	for _, send := range g.sends {
		if send.key == key {
			found = append(found, send)
		}
	}
	return found
}

func (g *gatewayTap) all() []gatewaySend {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]gatewaySend(nil), g.sends...)
}

func (g *gatewayTap) audited(key string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.audits[key]
}

func (g *gatewayTap) requireStableSends(t *testing.T) {
	t.Helper()
	checker := stableSends{}
	for _, send := range g.all() {
		checker.add(t, send.request, send.key, send.body, send.answer)
	}
}

type stableSends struct {
	bodies map[string][]byte
	keys   map[string]string
}

func (s *stableSends) add(t *testing.T, request, key string, body []byte, answer api.CollabAnswer) {
	t.Helper()
	if s.bodies == nil {
		s.bodies, s.keys = map[string][]byte{}, map[string]string{}
	}
	if first, seen := s.bodies[key]; seen && !bytes.Equal(first, body) {
		t.Fatalf("key %s was sent with two bodies: %s and %s", key, first, body)
	} else if !seen {
		s.bodies[key] = body
	}
	if !managedNote(answer.Note) {
		return
	}
	answerID := request + "\x00" + string(body)
	if first, seen := s.keys[answerID]; seen && first != key {
		t.Fatalf("answer %s of request %s was sent with two keys: %s and %s", body, request, first, key)
	} else if !seen {
		s.keys[answerID] = key
	}
}

func managedNote(note string) bool {
	switch note {
	case typedNote, ackedNote, unconfirmedNote:
		return true
	}
	return false
}

func requireOneAttempt(t *testing.T, what string, sends []gatewaySend) {
	t.Helper()
	testassert.NotEq(t, len(sends), 0, "%s: no send", what)
	for _, send := range sends[1:] {
		if send.key != sends[0].key || !bytes.Equal(send.body, sends[0].body) {
			t.Fatalf("%s: a send differs from the first: %v then %v", what, sends[0], send)
		}
	}
}

func (g *gatewayTap) requireContentKeys(t *testing.T, c remote.Credential, request string) {
	t.Helper()
	for _, send := range g.all() {
		switch send.answer.Note {
		case typedNote, ackedNote, unconfirmedNote:
			if want := contentKey(c.ExecutionID, request, send.answer); send.key != want {
				t.Fatalf("answer %+v was sent with key %s, want the content key %s", send.answer, send.key, want)
			}
		}
	}
}

func (h *harness) countRequestFiles() *atomic.Int32 {
	var n atomic.Int32
	create := h.loop.o.CreateRequestFile
	h.loop.o.CreateRequestFile = func(body string) (*kfs.TempDir, string, error) {
		n.Add(1)
		return create(body)
	}
	return &n
}

func (h *harness) debugLogs() *logSink {
	sink := &logSink{}
	h.loop.o.Logger = slog.New(slog.NewJSONHandler(sink, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return sink
}

func (h *harness) openAttempts(c remote.Credential) []*answerAttempt {
	if table := h.loop.replays[keyOf(c)]; table != nil {
		return table.attempts
	}
	return nil
}

func TestCodexExecutionWithTheConfirmedSessionGetsRequestsDelivered(t *testing.T) {
	h := newHarness(t)
	const window, session = "herdr-core:t5f", "codex 01a20fe4-5f0f-7a42-a040-cd6e31cc675c"
	_, c := h.claimedWith("codex-routing", "exec-a", &api.StartInput{Window: window, Session: session})
	testassert.False(t, c.Session != session || c.Window != window, "credential routing=%q %q", c.Window, c.Session)
	r := h.request(c, "look at this")
	pr, sink := h.target(nil), h.logs()
	var resolved [][2]string
	resolve := pr.resolve
	h.loop.o.Resolve = func(address AgentAddress) (*Target, error) {
		resolved = append(resolved, [2]string{address.Window, address.Session})
		return resolve(address)
	}
	h.workAfter(16 * time.Second)
	testassert.False(t, len(resolved) == 0 || resolved[0] != [2]string{window, session}, "resolved targets=%q, want %q %q", resolved, window, session)
	if len(pr.typedLines()) == 0 || !slices.Contains(h.credential().Delivered, r.ID) {
		t.Fatalf("the request was not delivered: typed=%q delivered=%v", pr.typedLines(), h.credential().Delivered)
	}
	delivered := sink.findAll("request typed")
	testassert.False(t, len(delivered) != 1 || delivered[0]["request"] != r.ID, "delivery log=%v", delivered)
	differs := sink.findAll("request routing differs from this execution's local facts")
	testassert.False(t, len(differs) != 0, "routing WARN logged: %v", differs)
}

func TestAgentExitIsReportedWithoutTreatingWorkerPresenceAsAgentLife(t *testing.T) {
	h := newHarness(t)
	project, credential := h.claimed("agent-exit")
	before, err := project.Show(t.Context(), credential.TaskID)
	testassert.NoErr(t, err)
	status := "alive"
	h.loop.o.Observe = func(context.Context, remote.Credential) api.AgentObservation {
		return api.AgentObservation{Status: status, Reason: "verified test process facts"}
	}
	h.advance(16 * time.Second)
	if live, err := h.pass(t.Context()); err != nil || live != 1 {
		t.Fatalf("alive observation: %d %v", live, err)
	}
	alive, err := project.Show(t.Context(), credential.TaskID)
	testassert.False(t, err != nil || alive.Claim.Observation == nil || alive.Claim.Observation.Status != "alive" || alive.Revision != before.Revision, "observation mutated the card or was missing: %+v %v", alive, err)
	status = "stopped"
	h.advance(16 * time.Second)
	if live, err := h.pass(t.Context()); err != nil || live != 1 {
		t.Fatalf("stopped observation ended the worker lease: %d %v", live, err)
	}
	stopped, err := project.Show(t.Context(), credential.TaskID)
	testassert.False(t, err != nil || stopped.Claim.Status != api.ClaimActive || stopped.Claim.Observation.Status != "stopped" || stopped.Revision != before.Revision, "agent exit not reported independently: %+v %v", stopped, err)
	successor := h.project("host-b")
	_, err = successor.Takeover(t.Context(), "no-preemption", credential.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "premature", Owner: "codex", Decision: "foreign takeover fixture", ExpectedGeneration: credential.Generation})
	testassert.True(t, api.IsCode(err, api.CodeLeaseActive), "agent presence preempted a healthy worker: %v", err)
	for range 7 {
		h.advance(16 * time.Second)
		live, err := h.pass(t.Context())
		testassert.False(t, err != nil || live != 1, "stopped task lost renewal: %d %v", live, err)
	}
	state, err := project.ExecutionState(t.Context(), credential.TaskID, *credential.Claim())
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(project.Execution(t.Context(), "release-for-handoff", credential.TaskID, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Decision: "holder explicitly releases the stopped executor", Presence: &api.AgentObservation{Status: "stopped"}}, *credential.Claim())))
	grant, err := successor.Takeover(t.Context(), "", credential.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "after-exit", Owner: "codex", Decision: "explicit takeover after confirmed exit", ExpectedGeneration: credential.Generation})
	testassert.False(t, err != nil || grant.Claim.Generation != credential.Generation+1, "confirmed exit did not allow explicit takeover: %+v %v", grant, err)
	_, err = project.ObserveAgent(t.Context(), "late-observation", credential.TaskID, api.AgentObservation{Status: "stopped"}, *credential.Claim())
	testassert.True(t, api.IsCode(err, api.CodeTakenOver), "old observation changed successor: %v", err)
}

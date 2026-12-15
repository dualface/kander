package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// gatewayMode is what the test gateway does with one request answer.
type gatewayMode int

const (
	// gatewayPass hands the answer to Kander and appends the audit after a 2xx.
	gatewayPass gatewayMode = iota
	// gatewayAuditFails hands the answer to Kander; after a 2xx the audit fails
	// and the worker gets 503 not_ready, as the commercial gateway answers.
	gatewayAuditFails
	// gatewayLostReply hands the answer to Kander and answers 502 without
	// audit: the reply is lost after the commit.
	gatewayLostReply
	// gatewayRefuse answers status and code without reaching Kander.
	gatewayRefuse
	// gatewayHangUp closes the connection without reaching Kander.
	gatewayHangUp
)

type gatewayReply struct {
	mode   gatewayMode
	status int
	code   string
}

// gatewaySend is one request answer as the gateway received it.
type gatewaySend struct {
	request string
	key     string
	body    []byte
	answer  api.CollabAnswer
	at      time.Time
	// status and code are what the worker received.
	status int
	code   string
}

func (s gatewaySend) String() string {
	return fmt.Sprintf("{%s %s rev=%d %q at=%s status=%d}", s.request, s.key, s.answer.ExpectedRevision, s.answer.Note, s.at.Format(time.TimeOnly), s.status)
}

// gatewayTap stands in for an embedder that audits request answers after
// Kander answered them, deduplicated by idempotency key.
type gatewayTap struct {
	now func() time.Time
	// reply chooses the mode of a send; prior counts the earlier sends of the
	// same key. It runs under mu.
	reply func(send gatewaySend, prior int) gatewayReply

	mu     sync.Mutex
	sends  []gatewaySend
	audits map[string]int
}

func newGateway(reply func(gatewaySend, int) gatewayReply) *gatewayTap {
	return &gatewayTap{reply: reply, audits: map[string]int{}}
}

// harness starts a harness behind the gateway, which reads its clock.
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

// sendsOf returns the sends of the request whose answer has the note.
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

// ofRequest returns every send of the request.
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

// withKey returns the sends of a key.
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

// requireStableSends checks the replay invariant in both directions: every
// send of one key carries the same body, byte for byte, and every send of one
// managed answer (one request and body) carries the same key.
func (g *gatewayTap) requireStableSends(t *testing.T) {
	t.Helper()
	checker := stableSends{}
	for _, send := range g.all() {
		checker.add(t, send.request, send.key, send.body, send.answer)
	}
}

// stableSends holds the first body of each key and the first key of each
// managed answer for requireStableSends.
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

// managedNote reports whether a note is one of the managed answers; the
// reservation and its confirmation use other keys by design.
func managedNote(note string) bool {
	switch note {
	case typedNote, ackedNote, unconfirmedNote, staleNote:
		return true
	}
	return strings.HasPrefix(note, expiredNote)
}

// requireOneAttempt checks that every send of one logical answer attempt,
// chosen by the test, carries the key and the raw body of its first send: a
// replay that rebuilt both would not pass.
func requireOneAttempt(t *testing.T, what string, sends []gatewaySend) {
	t.Helper()
	testassert.NotEq(t, len(sends), 0, "%s: no send", what)
	for _, send := range sends[1:] {
		if send.key != sends[0].key || !bytes.Equal(send.body, sends[0].body) {
			t.Fatalf("%s: a send differs from the first: %v then %v", what, sends[0], send)
		}
	}
}

// requireContentKeys checks that every typed note and acknowledgement result
// the worker sent for the request carries the content key of its body.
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

// countRequestFiles counts the request files the harness worker creates.
func (h *harness) countRequestFiles() *atomic.Int32 {
	var n atomic.Int32
	create := h.loop.o.CreateRequestFile
	h.loop.o.CreateRequestFile = func(body string) (*kfs.TempDir, string, error) {
		n.Add(1)
		return create(body)
	}
	return &n
}

// debugLogs routes the log of the harness worker, DEBUG included, into a sink.
func (h *harness) debugLogs() *logSink {
	sink := &logSink{}
	h.loop.o.Logger = slog.New(slog.NewJSONHandler(sink, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return sink
}

// openAttempts returns the open attempts of the credential.
func (h *harness) openAttempts(c remote.Credential) []*answerAttempt {
	if table := h.loop.replays[keyOf(c)]; table != nil {
		return table.attempts
	}
	return nil
}

// A Codex execution whose card and credential both record the discovered
// session, as a remote start on a pane metadata launcher now writes them, gets
// its open requests delivered to the recorded pane and session.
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

func TestWorkerRenewsGroupLeaseAndReportsCoordinatorExit(t *testing.T) {
	h := newHarness(t)
	project := h.project("host-a")
	group := "20261112-worker-group"
	task, err := project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "group-worker", Title: "Group worker fixture", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	task, err = project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	task, err = project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	request := api.GroupClaim{BranchMode: "main-develop", ExecutionID: "coordinator-execution", Request: board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "public-label", Basis: "group supervision fixture", Members: []string{task.TaskID}}}
	grant, err := project.ClaimGroup(t.Context(), "", group, request, nil)
	testassert.NoErr(t, err)
	c := remote.Credential{ResourceKind: "group", ServerURL: h.http.URL, ClientID: "host-a", ProjectID: project.ID(), TaskID: group, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, RenewInterval: grant.RenewInterval, TTL: grant.TTL, RenewedAt: grant.Claim.RenewedAt, AgentPID: 4242}
	testassert.NoErr(t, remote.WriteCredential(h.home, c))
	status := "alive"
	h.loop.o.Observe = func(context.Context, remote.Credential) api.AgentObservation {
		return api.AgentObservation{Status: status, Reason: "confirmed coordinator process"}
	}
	for range 10 {
		h.advance(16 * time.Second)
		live, err := h.pass(t.Context())
		testassert.False(t, err != nil || live != 1, "group renewal: %d %v", live, err)
	}
	view, err := project.Group(t.Context(), group)
	testassert.False(t, err != nil || view.Claim == nil || view.Claim.Status != api.ClaimActive || view.Checkpoint.Revision != grant.Checkpoint.Revision, "group supervision modified its checkpoint: %+v %v", view, err)
	after, err := project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || after.Revision != task.Revision, "group renewal modified a member card")
	status = "stopped"
	h.advance(16 * time.Second)
	if live, err := h.pass(t.Context()); err != nil || live != 0 {
		t.Fatalf("exited coordinator kept its lease: %d %v", live, err)
	}
	view, err = project.Group(t.Context(), group)
	testassert.False(t, err != nil || view.Claim.Status != api.ClaimLost || view.Claim.Observation.Status != "stopped" || len(h.stopped) != 1, "group exit was not reported and handled: %+v %v", view, err)
	successor := h.project("host-b")
	request.ExecutionID = "successor-coordinator"
	request.ExpectedGeneration = grant.Claim.Generation
	request.Decision = "explicit takeover after coordinator exit"
	request.Request.ExpectedRevision = view.Checkpoint.Revision
	request.Request.ExpectedEpoch = view.Checkpoint.Authority.Epoch
	next, err := successor.ClaimGroup(t.Context(), "", group, request, nil)
	testassert.False(t, err != nil || next.Claim.Generation != grant.Claim.Generation+1, "failed explicit group takeover: %+v %v", next, err)
}

// pinnedTime is an old modification time no rewrite can produce by accident.
var pinnedTime = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

// groupFixture claims a group for host-a and stores its credential with the
// given process facts. It returns the project and the credential as stored.
func groupFixture(t *testing.T, h *harness, pid int, window, session string) (*client.Project, remote.Credential) {
	t.Helper()
	project := h.project("host-a")
	group := "20261119-credential-group"
	task, err := project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "group-credential", Title: "Group credential fixture", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	task, err = project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	task, err = project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	request := api.GroupClaim{BranchMode: "main-develop", ExecutionID: "coordinator-execution", Request: board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "public-label", Basis: "group credential fixture", Members: []string{task.TaskID}}}
	grant, err := project.ClaimGroup(t.Context(), "", group, request, nil)
	testassert.NoErr(t, err)
	c := remote.Credential{ResourceKind: "group", ServerURL: h.http.URL, ClientID: "host-a", ProjectID: project.ID(), TaskID: group, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, RenewInterval: grant.RenewInterval, TTL: grant.TTL, RenewedAt: grant.Claim.RenewedAt, AgentPID: pid, Window: window, Session: session}
	testassert.NoErr(t, remote.WriteCredential(h.home, c))
	h.loop.o.Observe = func(context.Context, remote.Credential) api.AgentObservation {
		return api.AgentObservation{Status: "alive", Reason: "confirmed coordinator process"}
	}
	return project, c
}

// groupCredentialFile finds the credential file of an execution. It looks only
// below executions: the execution context file below sessions has the same name.
func groupCredentialFile(t *testing.T, home, execution string) string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(filepath.Join(home, "executions"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == execution+".json" {
			found = append(found, path)
		}
		return err
	})
	testassert.False(t, err != nil || len(found) != 1, "want one credential file of %s: %v %v", execution, found, err)
	return found[0]
}

// pinOldTime sets an old modification time on the file and returns its bytes.
// Every rewrite replaces the file and so moves the modification time to now.
func pinOldTime(t *testing.T, path string) []byte {
	t.Helper()
	testassert.NoErr(t, os.Chtimes(path, pinnedTime, pinnedTime))
	data := []byte(testkit.ReadFile(t, path))
	return data
}

// assertUntouched fails when the file was rewritten since pinOldTime.
func assertUntouched(t *testing.T, path string, before []byte) {
	t.Helper()
	info, err := os.Stat(path)
	testassert.NoErr(t, err)
	after := []byte(testkit.ReadFile(t, path))
	if !info.ModTime().Equal(pinnedTime) || !bytes.Equal(before, after) {
		t.Fatalf("the credential was rewritten: modified %s, content changed %t", info.ModTime(), !bytes.Equal(before, after))
	}
}

func TestWorkerDoesNotRewriteAnUnchangedGroupCredential(t *testing.T) {
	h := newHarness(t)
	_, c := groupFixture(t, h, 4242, "tmux:$1:@1:%1", "claude local-session")
	path := groupCredentialFile(t, h.home, c.ExecutionID)
	before := pinOldTime(t, path)
	for range 3 {
		live, err := h.pass(t.Context())
		testassert.False(t, err != nil || live != 1, "group pass: %d %v", live, err)
	}
	assertUntouched(t, path, before)
}

func TestWorkerDoesNotRewriteALostGroupCredential(t *testing.T) {
	h := newHarness(t)
	_, c := groupFixture(t, h, 4242, "tmux:$1:@1:%1", "claude local-session")
	h.loop.o.Observe = func(context.Context, remote.Credential) api.AgentObservation {
		return api.AgentObservation{Status: "stopped", Reason: "coordinator process is gone"}
	}
	h.advance(16 * time.Second)
	if live, err := h.pass(t.Context()); err != nil || live != 0 {
		t.Fatalf("exited coordinator kept its lease: %d %v", live, err)
	}
	got := h.credential()
	testassert.False(t, !got.Lost || len(h.stopped) != 1, "the lost group credential must be kept and its agent stopped once: %+v %v", got, h.stopped)
	path := groupCredentialFile(t, h.home, c.ExecutionID)
	before := pinOldTime(t, path)
	for range 3 {
		h.advance(16 * time.Second)
		live, err := h.pass(t.Context())
		testassert.False(t, err != nil || live != 0, "lost group pass: %d %v", live, err)
	}
	assertUntouched(t, path, before)
	testassert.Eq(t, len(h.stopped), 1, "the agent of a lost group credential is stopped once")
}

func TestWorkerSavesGroupContextFactsOnce(t *testing.T) {
	h := newHarness(t)
	_, c := groupFixture(t, h, 0, "", "")
	testassert.NoErr(t, remote.SaveExecutionContext(h.home, remote.ExecutionContext{ServerURL: c.ServerURL, ClientID: c.ClientID, ProjectID: c.ProjectID, ExecutionID: c.ExecutionID, AgentPID: 4242, AgentStart: "1234", BootID: "boot-1", Window: "tmux:$1:@1:%1", Session: "claude local-session"}))
	if live, err := h.pass(t.Context()); err != nil || live != 1 {
		t.Fatalf("group pass: %d %v", live, err)
	}
	got := h.credential()
	testassert.False(t, got.AgentPID != 4242 || got.AgentStart != "1234" || got.BootID != "boot-1" || got.Window != "tmux:$1:@1:%1" || got.Session != "claude local-session", "the context facts were not saved into the group credential: %+v", got)
	path := groupCredentialFile(t, h.home, c.ExecutionID)
	before := pinOldTime(t, path)
	for range 2 {
		live, err := h.pass(t.Context())
		testassert.False(t, err != nil || live != 1, "group pass: %d %v", live, err)
	}
	assertUntouched(t, path, before)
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

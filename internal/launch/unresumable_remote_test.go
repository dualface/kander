package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

type recordRoute struct {
	mu   sync.Mutex
	edit func(*board.ExecutionRecord)

	stateEdit func(*board.ExecutionRecord)

	stateTaskEdit func(*api.Task)
	status        int
	code          string

	loseRequests atomic.Bool
}

func (r *recordRoute) set(edit func(*board.ExecutionRecord)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.edit, r.status, r.code = edit, 0, ""
}

func (r *recordRoute) refuse(status int, code string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.edit, r.status, r.code = nil, status, code
}

func (r *recordRoute) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/requests") && r.loseRequests.Load() {
			if req.Method == http.MethodPost {
				next.ServeHTTP(httptest.NewRecorder(), req)
			}
			writeAPIError(w, http.StatusInternalServerError, api.CodeInternal)
			return
		}
		r.mu.Lock()
		edit, status, code, stateEdit, stateTaskEdit := r.edit, r.status, r.code, r.stateEdit, r.stateTaskEdit
		r.mu.Unlock()
		if req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/execution") && (stateEdit != nil || stateTaskEdit != nil) {
			recorded := httptest.NewRecorder()
			next.ServeHTTP(recorded, req)
			var state api.ExecutionState
			if recorded.Code != http.StatusOK || json.Unmarshal(recorded.Body.Bytes(), &state) != nil {
				panic("execution state route: " + recorded.Body.String())
			}
			if stateEdit != nil {
				stateEdit(&state.Record)
			}
			if stateTaskEdit != nil {
				stateTaskEdit(&state.Task)
			}
			for key, values := range recorded.Header() {
				w.Header()[key] = values
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(state)
			return
		}
		if req.Method != http.MethodGet || !strings.HasSuffix(req.URL.Path, "/execution/record") || edit == nil && status == 0 {
			next.ServeHTTP(w, req)
			return
		}
		if status != 0 {
			writeAPIError(w, status, code)
			return
		}
		recorded := httptest.NewRecorder()
		next.ServeHTTP(recorded, req)
		var record board.ExecutionRecord
		if recorded.Code != http.StatusOK || json.Unmarshal(recorded.Body.Bytes(), &record) != nil {
			panic("execution record route: " + recorded.Body.String())
		}
		edit(&record)
		for key, values := range recorded.Header() {
			w.Header()[key] = values
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(record)
	})
}

func writeAPIError(w http.ResponseWriter, status int, code string) {
	w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(api.Error{Code: code, Message: "injected " + code})
}

type probeCounter struct {
	calls    atomic.Int32
	observed localObservation
}

func stubProbe(t *testing.T, observed localObservation) *probeCounter {
	t.Helper()
	counter := &probeCounter{observed: observed}
	previous := observeExecution
	observeExecution = func(_ context.Context, _ *remote.Session, _ remote.Credential) localObservation {
		counter.calls.Add(1)
		return counter.observed
	}
	t.Cleanup(func() { observeExecution = previous })
	return counter
}

func observedAs(status string, unmarked bool) localObservation {
	return localObservation{Presence: api.AgentObservation{Status: status}, Unmarked: unmarked}
}

type unresumableFixture struct {
	cfg     *config.Config
	session *remote.Session
	card    api.Task
	route   *recordRoute
}

func newUnresumableFixture(t *testing.T, slug string) *unresumableFixture {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	route := &recordRoute{}
	previous := remoteFixtureMiddleware
	remoteFixtureMiddleware = route.middleware
	t.Cleanup(func() { remoteFixtureMiddleware = previous })
	cfg, session, card, _, _ := remoteLifecycleFixture(t, slug)
	return &unresumableFixture{cfg: cfg, session: session, card: card, route: route}
}

func (f *unresumableFixture) claim(t *testing.T, start *api.StartInput) remote.Credential {
	t.Helper()
	grant, err := f.session.Project.Claim(t.Context(), client.NewKey(), f.card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(),
		ClientID: f.session.Client.ClientID(), ExecutionID: remote.NewExecutionID(), Owner: "claude", Start: start})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: f.session.ServerURL, ClientID: f.session.Client.ClientID(), ProjectID: f.session.Info.ID,
		TaskID: f.card.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token,
		RenewInterval: grant.RenewInterval, TTL: grant.TTL, ProjectDir: remote.ProjectDir(mustGetwd(t))}
	if start != nil {
		credential.Session, credential.Window = start.Session, start.Window
	}
	testassert.NoErr(t, f.session.SaveCredential(credential))
	return credential
}

func (f *unresumableFixture) claimElsewhere(t *testing.T) {
	t.Helper()
	other, err := client.New(f.cfg.Server.URL, "other-host")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(other.Project(f.session.Info.ID).Claim(t.Context(), "", f.card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(), ClientID: "other-host", ExecutionID: "other-execution", Owner: "claude", Start: &api.StartInput{Session: "claude elsewhere", Window: "tmux:$9:@9:%9"}})))
}

func (f *unresumableFixture) execution(t *testing.T, credential remote.Credential, action string) {
	t.Helper()
	update := api.ExecutionUpdate{Action: action}
	if action == api.ExecutionUnresolve {
		update.Reason = "the launch failed late"
	}
	testassert.NoErr(t, testassert.ErrOf(f.session.Project.Execution(t.Context(), client.NewKey(), f.card.TaskID, update, *credential.Claim())))
}

func (f *unresumableFixture) record(t *testing.T) board.ExecutionRecord {
	t.Helper()
	record, err := f.session.Project.ExecutionRecord(t.Context(), f.card.TaskID)
	testassert.NoErr(t, err)
	return record
}

type cardState struct {
	Text       string
	Revision   uint64
	State      string
	Record     board.ExecutionRecord
	Generation uint64
	ClaimID    string
	Requests   []api.CollabRequest
}

func (f *unresumableFixture) state(t *testing.T) cardState {
	t.Helper()
	card, err := f.session.Project.Show(t.Context(), f.card.TaskID)
	testassert.NoErr(t, err)
	requests, err := f.session.Project.Requests(t.Context(), f.card.TaskID)
	testassert.NoErr(t, err)
	state := cardState{Text: card.Text, Revision: card.Revision, State: card.State, Record: f.record(t), Requests: requests}
	if card.Claim != nil {
		state.Generation, state.ClaimID = card.Claim.Generation, card.Claim.ExecutionID
	}
	return state
}

func (f *unresumableFixture) refusedNotify(t *testing.T, want string) error {
	t.Helper()
	before := f.state(t)
	_, err := NotifyRemote(f.card.TaskID, "x", "", "", true, 120)
	testassert.False(t, err == nil || err.Error() != want, "notify error:\n got %v\nwant %s", err, want)
	after := f.state(t)
	testassert.True(t, reflect.DeepEqual(before, after), "the refused notify changed the card:\nbefore %+v\nafter  %+v", before, after)
	return err
}

func (f *unresumableFixture) refusedResume(t *testing.T, want string) {
	t.Helper()
	before := f.state(t)
	log := os.Getenv("KANBAN_TMUX_LOG")
	prior, _ := os.ReadFile(log)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote([]string{f.card.TaskID, "--message", "Continue"}) })
	testassert.False(t, code != 1 || !strings.Contains(stderr, want), "resume: exit %d\nstdout=%s\nstderr=%s\nwant %s", code, stdout, stderr, want)
	after := f.state(t)
	testassert.True(t, reflect.DeepEqual(before, after), "the refused resume changed the card:\nbefore %+v\nafter  %+v", before, after)
	actual, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(prior, actual), "the refused resume called the terminal")
	_, found, err := f.session.PeekAction("native-resume-command", nativeResumeReceipt{Task: f.card.TaskID, Message: "Continue"})
	testassert.False(t, err != nil || found, "the refused resume wrote its receipt: %t %v", found, err)
}

func startUnfinishedText(t *testing.T, err error, want string) {
	t.Helper()
	var refused *board.Error
	testassert.False(t, !errors.As(err, &refused) || refused.Code != "board.dispatch_start_unfinished" || refused.Message != want, "start unfinished refusal: %#v", err)
}

func TestNotifyRefusesAClaimRecord(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-claim")
	f.claim(t, nil)
	probe := stubProbe(t, observedAs("unknown", false))
	record := f.record(t)
	testassert.False(t, record.Kind != board.ExecutionClaim, "record: %+v", record)
	want := config.Text("launch.self_claim_has_no_session", f.card.TaskID, board.ExecutionClaim)
	task := f.card.TaskID
	for _, next := range []string{"failure-recovery.md", "kander decision record", "kander resume " + task + " --release --decision", "kander resume " + task + " --agent <agent> --decision"} {
		testassert.Contains(t, want, next, "claim refusal misses")
	}
	f.refusedNotify(t, want)
	testassert.Eq(t, probe.calls.Load(), 0, "a self-claimed record was probed")
}

func TestNotifyRefusesAPendingStartOfAnotherHost(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-foreign")
	f.claimElsewhere(t)
	probe := stubProbe(t, observedAs("stopped", false))
	record := f.record(t)
	testassert.False(t, record.Status != board.ExecutionPending, "record: %+v", record)
	err := f.refusedNotify(t, config.Text("board.dispatch_start_unfinished", f.card.TaskID, board.ExecutionPending)+" "+config.Text("launch.adopt_runs_on_holder"))
	startUnfinishedText(t, err, err.Error())
	testassert.Eq(t, probe.calls.Load(), 0, "another host's execution was probed")
}

func TestNotifyRefusesAPendingStartOfAnUnknownExecutor(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-unknown")
	f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
	probe := stubProbe(t, observedAs("unknown", false))
	f.refusedNotify(t, config.Text("board.dispatch_start_unfinished", f.card.TaskID, board.ExecutionPending))
	testassert.Eq(t, probe.calls.Load(), 1, "probes")
}

func TestNotifyRefusesAnUnresolvedStartOfAnOldCardShape(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-old-shape")
	credential := f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
	f.execution(t, credential, api.ExecutionUnresolve)

	f.route.set(func(record *board.ExecutionRecord) { record.Session = "claude earlier" })
	stubProbe(t, observedAs("alive", false))
	want := config.Text("launch.dispatch_start_unfinished_takeover", f.card.TaskID, board.ExecutionUnresolved, config.Text("launch.start_identity_changed"))
	startUnfinishedText(t, f.refusedNotify(t, want), want)
}

func TestNotifyRefusesAnUnresolvedStartInAnUnmarkedPane(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-unmarked")
	const session = "opencode"
	testassert.False(t, markerRepairable(session), "%s is marker repairable", session)
	credential := f.claim(t, &api.StartInput{Session: session, Window: "tmux:$1:@1:%1"})
	f.execution(t, credential, api.ExecutionUnresolve)
	stubProbe(t, observedAs("unknown", true))
	want := config.Text("launch.dispatch_start_unfinished_takeover", f.card.TaskID, board.ExecutionUnresolved, config.Text("launch.unmarked_pane_cannot_adopt", "tmux:$1:@1:%1"))
	f.refusedNotify(t, want)
}

func TestNotifyRefusesAStoppedPendingStartWithoutAdoption(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-stopped")
	f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
	stubProbe(t, observedAs("stopped", false))
	err := f.refusedNotify(t, config.Text("launch.start_unfinished_stopped", f.card.TaskID, board.ExecutionPending))
	task := f.card.TaskID
	for _, next := range []string{"kander resume " + task + " --agent <agent> --decision", "kander resume " + task + " --release --decision"} {
		testassert.Contains(t, err.Error(), next, "missing")
	}
	testassert.NotContains(t, err.Error(), "kander resume "+task+" --adopt --decision", "a stopped executor was offered adoption")
}

func TestPlainResumeRefusesSelfClaimedRecordsWithoutAProbe(t *testing.T) {
	t.Run("claim", func(t *testing.T) {
		f := newUnresumableFixture(t, "unresumable-resume-claim")
		f.claim(t, nil)
		probe := stubProbe(t, observedAs("stopped", false))
		f.refusedResume(t, config.Text("launch.self_claim_has_no_session", f.card.TaskID, board.ExecutionClaim))
		testassert.Eq(t, probe.calls.Load(), 0, "a self-claimed record was probed")
	})
}

func TestPlainResumeRefusesUnfinishedStartsWithOneProbe(t *testing.T) {
	t.Run("pending", func(t *testing.T) {
		f := newUnresumableFixture(t, "unresumable-resume-pending")
		f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
		probe := stubProbe(t, observedAs("unknown", false))
		f.refusedResume(t, config.Text("board.dispatch_start_unfinished", f.card.TaskID, board.ExecutionPending))
		testassert.False(t, probe.calls.Load() > 1, "probes: %d", probe.calls.Load())
	})
	t.Run("unresolved", func(t *testing.T) {
		f := newUnresumableFixture(t, "unresumable-resume-unresolved")
		credential := f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
		f.execution(t, credential, api.ExecutionUnresolve)
		probe := stubProbe(t, observedAs("stopped", false))
		f.refusedResume(t, config.Text("launch.start_unfinished_stopped", f.card.TaskID, board.ExecutionUnresolved))
		testassert.False(t, probe.calls.Load() > 1, "probes: %d", probe.calls.Load())
	})
}

func TestNotifyReplaysARequestWhoseResponseWasLostAfterTheStartBecameUnfinished(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-lost-response")
	credential := f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
	f.execution(t, credential, api.ExecutionConfirm)
	f.route.loseRequests.Store(true)
	testassert.Err(t, testassert.ErrOf(NotifyRemote(f.card.TaskID, "Read this", "", "", true, 120)), "a lost response reported success")
	f.route.loseRequests.Store(false)
	requests, err := f.session.Project.Requests(t.Context(), f.card.TaskID)
	testassert.False(t, err != nil || len(requests) != 1, "committed request: %+v %v", requests, err)
	f.route.set(func(record *board.ExecutionRecord) { record.Status = board.ExecutionPending })
	replay, err := NotifyRemote(f.card.TaskID, "Read this", "", "", true, 120)
	testassert.False(t, err != nil || replay.ID != requests[0].ID, "replay: %+v %v", replay, err)
}

func TestNotifyQueuesForARunningLauncherStartAndWithoutARecord(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-running")
	credential := f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
	f.execution(t, credential, api.ExecutionConfirm)
	if record := f.record(t); record.Status != board.ExecutionRunning || record.Kind != board.ExecutionStart {
		t.Fatalf("record: %+v", record)
	}
	queue := func(message string) {
		t.Helper()
		request, err := NotifyRemote(f.card.TaskID, message, "", "", true, 120)
		testassert.False(t, err != nil || request.Status != api.RequestOpen || request.Message != message, "queued %q: %+v %v", message, request, err)
	}
	queue("running")
	f.route.set(func(record *board.ExecutionRecord) { *record = board.ExecutionRecord{} })
	queue("no record")

	f.route.refuse(http.StatusNotFound, api.CodeNotFound)
	queue("old server")
	f.route.refuse(http.StatusForbidden, api.CodeForbidden)
	if _, err := NotifyRemote(f.card.TaskID, "denied", "", "", true, 120); !api.IsCode(err, api.CodeForbidden) {
		t.Fatalf("a failed record read: %v", err)
	}
	requests, err := f.session.Project.Requests(t.Context(), f.card.TaskID)
	testassert.False(t, err != nil || len(requests) != 3, "requests: %+v %v", requests, err)
}

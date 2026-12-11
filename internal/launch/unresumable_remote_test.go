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
)

// recordRoute changes what the test server answers on the execution record route, and can lose
// the responses of request creation after the server committed them.
type recordRoute struct {
	mu   sync.Mutex
	edit func(*board.ExecutionRecord)
	// stateEdit changes the record of the execution state route, which a release and a takeover
	// read.
	stateEdit func(*board.ExecutionRecord)
	// stateTaskEdit changes the task of the execution state route, which a release and a takeover
	// read.
	stateTaskEdit func(*api.Task)
	status        int
	code          string
	// loseRequests commits every request creation and answers it, and every read of the
	// requests, with a server error.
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

// probeCounter replaces the local probe of the refusals with a fixed observation and counts the
// calls.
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

// claim claims the card for this host. Without start it is the claim of kander move --owner; with
// start the execution stays pending until it is confirmed or unresolved.
func (f *unresumableFixture) claim(t *testing.T, start *api.StartInput) remote.Credential {
	t.Helper()
	grant, err := f.session.Project.Claim(t.Context(), client.NewKey(), f.card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(),
		ClientID: f.session.Client.ClientID(), ExecutionID: remote.NewExecutionID(), Owner: "claude", Start: start})
	if err != nil {
		t.Fatal(err)
	}
	credential := remote.Credential{ServerURL: f.session.ServerURL, ClientID: f.session.Client.ClientID(), ProjectID: f.session.Info.ID,
		TaskID: f.card.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token,
		RenewInterval: grant.RenewInterval, TTL: grant.TTL, ProjectDir: remote.ProjectDir(mustGetwd(t))}
	if start != nil {
		credential.Session, credential.Window = start.Session, start.Window
	}
	if err := f.session.SaveCredential(credential); err != nil {
		t.Fatal(err)
	}
	return credential
}

// claimElsewhere claims the card with a launcher start on another host.
func (f *unresumableFixture) claimElsewhere(t *testing.T) {
	t.Helper()
	other, err := client.New(f.cfg.Server.URL, "other-host")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Project(f.session.Info.ID).Claim(t.Context(), "", f.card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(),
		ClientID: "other-host", ExecutionID: "other-execution", Owner: "claude", Start: &api.StartInput{Session: "claude elsewhere", Window: "tmux:$9:@9:%9"}}); err != nil {
		t.Fatal(err)
	}
}

func (f *unresumableFixture) execution(t *testing.T, credential remote.Credential, action string) {
	t.Helper()
	update := api.ExecutionUpdate{Action: action}
	if action == api.ExecutionUnresolve {
		update.Reason = "the launch failed late"
	}
	if _, err := f.session.Project.Execution(t.Context(), client.NewKey(), f.card.TaskID, update, *credential.Claim()); err != nil {
		t.Fatal(err)
	}
}

func (f *unresumableFixture) record(t *testing.T) board.ExecutionRecord {
	t.Helper()
	record, err := f.session.Project.ExecutionRecord(t.Context(), f.card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

// cardState is everything a refused command must leave as it was.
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
	if err != nil {
		t.Fatal(err)
	}
	requests, err := f.session.Project.Requests(t.Context(), f.card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	state := cardState{Text: card.Text, Revision: card.Revision, State: card.State, Record: f.record(t), Requests: requests}
	if card.Claim != nil {
		state.Generation, state.ClaimID = card.Claim.Generation, card.Claim.ExecutionID
	}
	return state
}

// refusedNotify runs notify and wants the error text want, with the requests of the card unchanged.
func (f *unresumableFixture) refusedNotify(t *testing.T, want string) error {
	t.Helper()
	before := f.state(t)
	_, err := NotifyRemote(f.card.TaskID, "x", "", "", true, 120, DispatchOptions{})
	if err == nil || err.Error() != want {
		t.Fatalf("notify error:\n got %v\nwant %s", err, want)
	}
	if after := f.state(t); !reflect.DeepEqual(before, after) {
		t.Fatalf("the refused notify changed the card:\nbefore %+v\nafter  %+v", before, after)
	}
	return err
}

// refusedResume runs a plain resume and wants exit 1 with want on stderr, with the card, its
// execution, claim and requests unchanged and no receipt of the command.
func (f *unresumableFixture) refusedResume(t *testing.T, want string) {
	t.Helper()
	before := f.state(t)
	log := os.Getenv("KANBAN_TMUX_LOG")
	prior, _ := os.ReadFile(log)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote([]string{f.card.TaskID, "--message", "Continue"}) })
	if code != 1 || !strings.Contains(stderr, want) {
		t.Fatalf("resume: exit %d\nstdout=%s\nstderr=%s\nwant %s", code, stdout, stderr, want)
	}
	if after := f.state(t); !reflect.DeepEqual(before, after) {
		t.Fatalf("the refused resume changed the card:\nbefore %+v\nafter  %+v", before, after)
	}
	if actual, _ := os.ReadFile(log); !bytes.Equal(prior, actual) {
		t.Fatal("the refused resume called the terminal")
	}
	if _, found, err := f.session.PeekAction("native-resume-command", nativeResumeReceipt{Task: f.card.TaskID, Message: "Continue"}); err != nil || found {
		t.Fatalf("the refused resume wrote its receipt: %t %v", found, err)
	}
}

func startUnfinishedText(t *testing.T, err error, want string) {
	t.Helper()
	var refused *board.Error
	if !errors.As(err, &refused) || refused.Code != "board.dispatch_start_unfinished" || refused.Message != want {
		t.Fatalf("start unfinished refusal: %#v", err)
	}
}

func TestNotifyRefusesAClaimRecord(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-claim")
	f.claim(t, nil)
	probe := stubProbe(t, observedAs("unknown", false))
	if record := f.record(t); record.Kind != board.ExecutionClaim {
		t.Fatalf("record: %+v", record)
	}
	want := config.Text("launch.self_claim_has_no_session", f.card.TaskID, board.ExecutionClaim)
	task := f.card.TaskID
	for _, next := range []string{"failure-recovery.md", "kander decision record", "kander resume " + task + " --release --decision", "kander resume " + task + " --agent <agent> --decision"} {
		if !strings.Contains(want, next) {
			t.Fatalf("claim refusal misses %q: %s", next, want)
		}
	}
	f.refusedNotify(t, want)
	if probe.calls.Load() != 0 {
		t.Fatal("a self-claimed record was probed")
	}
}

// claimRecovered recovers the card, the blocked member of a task group whose coordinator and
// member claim one other host holds: an owned recovery, which leaves a recover record.
func claimRecovered(t *testing.T, f *unresumableFixture) {
	t.Helper()
	connection, err := client.New(f.cfg.Server.URL, "recovery-host")
	if err != nil {
		t.Fatal(err)
	}
	project := connection.Project(f.session.Info.ID)
	group := "20261203-unresumable-recovery-group"
	var members []string
	for _, slug := range []string{"unresumable-recover-one", "unresumable-recover-two"} {
		task, err := f.session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Recover a blocked member", Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		if task, err = f.session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err = f.session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
			t.Fatal(err)
		}
		members = append(members, task.TaskID)
	}
	coordinator, err := project.ClaimGroup(t.Context(), "", group, api.GroupClaim{BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(), ExecutionID: "recovery-coordinator",
		Request: board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "public-session", Basis: "confirmed group fixture", Members: members}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	proof := client.Claim{Token: coordinator.Token, Generation: coordinator.Claim.Generation}
	grant, err := project.Claim(t.Context(), "", members[0], api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(), ClientID: "recovery-host", ExecutionID: "recovery-member", Owner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	reconcile := board.CoordinatorReconcile{GroupID: group, ExpectedRevision: coordinator.Checkpoint.Revision, Authority: coordinator.Checkpoint.Authority, Members: map[string]board.CoordinatorObservation{}}
	for _, id := range members {
		task, err := project.Show(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		reconcile.Members[id] = board.CoordinatorObservation{Revision: task.Revision}
	}
	reconcile.Members[members[0]] = board.CoordinatorObservation{Revision: grant.Task.Revision, DispatchID: "missing-round", Epoch: 1}
	checkpoint, err := project.CoordinatorAction(t.Context(), "", group, "reconcile", api.GroupReconcile{Request: reconcile}, proof)
	if err != nil || checkpoint.Members[members[0]].Blocked == nil {
		t.Fatalf("blocked member: %+v %v", checkpoint, err)
	}
	memberProof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	state, err := project.ExecutionState(t.Context(), members[0], memberProof)
	if err != nil {
		t.Fatal(err)
	}
	proof.Members = map[string]api.ClaimProof{members[0]: {Token: grant.Token, Generation: grant.Claim.Generation}}
	input := api.GroupRecover{Request: board.CoordinatorRecover{GroupID: group, Member: members[0], ExpectedRevision: checkpoint.Revision, ExpectedEpoch: checkpoint.Authority.Epoch,
		Decision: "user: recover the blocked member", Reason: "restore a blocked execution cycle"}, ObservedRevision: grant.Task.Revision,
		Observation: api.AgentObservation{Status: "stopped"}, ObservationTicket: state.ObservationTicket}
	if _, err := project.CoordinatorAction(t.Context(), "", group, "recover", input, proof); err != nil {
		t.Fatal(err)
	}
	if f.card, err = f.session.Project.Show(t.Context(), members[0]); err != nil {
		t.Fatal(err)
	}
	if record := f.record(t); record.Kind != board.ExecutionRecover || f.card.State != "working" {
		t.Fatalf("owned recovery: %s %+v", f.card.State, record)
	}
}

func TestNotifyRefusesARecoverRecord(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-recover")
	claimRecovered(t, f)
	probe := stubProbe(t, observedAs("unknown", false))
	want := config.Text("launch.recovered_execution_has_no_session", f.card.TaskID)
	if !strings.Contains(want, "kander resume "+f.card.TaskID+" --agent <agent> --decision") {
		t.Fatalf("recover refusal names no takeover: %s", want)
	}
	f.refusedNotify(t, want)
	if probe.calls.Load() != 0 {
		t.Fatal("a self-claimed record was probed")
	}
}

func TestNotifyRefusesAPendingStartOfAnotherHost(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-foreign")
	f.claimElsewhere(t)
	probe := stubProbe(t, observedAs("stopped", false))
	if record := f.record(t); record.Status != board.ExecutionPending {
		t.Fatalf("record: %+v", record)
	}
	err := f.refusedNotify(t, config.Text("board.dispatch_start_unfinished", f.card.TaskID, board.ExecutionPending)+" "+config.Text("launch.adopt_runs_on_holder"))
	startUnfinishedText(t, err, err.Error())
	if probe.calls.Load() != 0 {
		t.Fatal("another host's execution was probed")
	}
}

func TestNotifyRefusesAPendingStartOfAnUnknownExecutor(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-unknown")
	f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
	probe := stubProbe(t, observedAs("unknown", false))
	f.refusedNotify(t, config.Text("board.dispatch_start_unfinished", f.card.TaskID, board.ExecutionPending))
	if probe.calls.Load() != 1 {
		t.Fatalf("probes: %d", probe.calls.Load())
	}
}

func TestNotifyRefusesAnUnresolvedStartOfAnOldCardShape(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-old-shape")
	credential := f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
	f.execution(t, credential, api.ExecutionUnresolve)
	// A takeover by Kander 1.0.0 left the card with another SESSION than the attempt recorded.
	f.route.set(func(record *board.ExecutionRecord) { record.Session = "claude earlier" })
	stubProbe(t, observedAs("alive", false))
	want := config.Text("launch.dispatch_start_unfinished_takeover", f.card.TaskID, board.ExecutionUnresolved, config.Text("launch.start_identity_changed"))
	startUnfinishedText(t, f.refusedNotify(t, want), want)
}

func TestNotifyRefusesAnUnresolvedStartInAnUnmarkedPane(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-unmarked")
	const session = "opencode"
	if markerRepairable(session) {
		t.Fatalf("%s is marker repairable", session)
	}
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
		if !strings.Contains(err.Error(), next) {
			t.Fatalf("missing %q in %s", next, err)
		}
	}
	if strings.Contains(err.Error(), "kander resume "+task+" --adopt --decision") {
		t.Fatalf("a stopped executor was offered adoption: %s", err)
	}
}

func TestPlainResumeRefusesSelfClaimedRecordsWithoutAProbe(t *testing.T) {
	t.Run("claim", func(t *testing.T) {
		f := newUnresumableFixture(t, "unresumable-resume-claim")
		f.claim(t, nil)
		probe := stubProbe(t, observedAs("stopped", false))
		f.refusedResume(t, config.Text("launch.self_claim_has_no_session", f.card.TaskID, board.ExecutionClaim))
		if probe.calls.Load() != 0 {
			t.Fatal("a self-claimed record was probed")
		}
	})
	t.Run("recover", func(t *testing.T) {
		f := newUnresumableFixture(t, "unresumable-resume-recover")
		claimRecovered(t, f)
		probe := stubProbe(t, observedAs("stopped", false))
		f.refusedResume(t, config.Text("launch.recovered_execution_has_no_session", f.card.TaskID))
		if probe.calls.Load() != 0 {
			t.Fatal("a self-claimed record was probed")
		}
	})
}

func TestPlainResumeRefusesUnfinishedStartsWithOneProbe(t *testing.T) {
	t.Run("pending", func(t *testing.T) {
		f := newUnresumableFixture(t, "unresumable-resume-pending")
		f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
		probe := stubProbe(t, observedAs("unknown", false))
		f.refusedResume(t, config.Text("board.dispatch_start_unfinished", f.card.TaskID, board.ExecutionPending))
		if probe.calls.Load() > 1 {
			t.Fatalf("probes: %d", probe.calls.Load())
		}
	})
	t.Run("unresolved", func(t *testing.T) {
		f := newUnresumableFixture(t, "unresumable-resume-unresolved")
		credential := f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
		f.execution(t, credential, api.ExecutionUnresolve)
		probe := stubProbe(t, observedAs("stopped", false))
		f.refusedResume(t, config.Text("launch.start_unfinished_stopped", f.card.TaskID, board.ExecutionUnresolved))
		if probe.calls.Load() > 1 {
			t.Fatalf("probes: %d", probe.calls.Load())
		}
	})
}

func TestNotifyReplaysASameIDProposalAfterTheStartBecameUnfinished(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-same-id")
	credential := f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
	f.execution(t, credential, api.ExecutionConfirm)
	options := DispatchOptions{ID: "unresumable-sync", Kind: "sync", Base: strings.Repeat("a", 40)}
	first, err := NotifyRemote(f.card.TaskID, "Synchronize", "", "", true, 120, options)
	if err != nil {
		t.Fatal(err)
	}
	f.route.set(func(record *board.ExecutionRecord) { record.Status = board.ExecutionPending })
	replay, err := NotifyRemote(f.card.TaskID, "Synchronize", "", "", true, 120, options)
	if err != nil || replay.ID != first.ID {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	if _, err := NotifyRemote(f.card.TaskID, "Synchronize", "", "", true, 120, DispatchOptions{ID: "unresumable-next", Kind: "sync", Base: strings.Repeat("a", 40)}); err == nil {
		t.Fatal("a new proposal was queued for an unfinished start")
	}
}

func TestNotifyReplaysARequestWhoseResponseWasLostAfterTheStartBecameUnfinished(t *testing.T) {
	f := newUnresumableFixture(t, "unresumable-notify-lost-response")
	credential := f.claim(t, &api.StartInput{Session: "claude unresumable", Window: "tmux:$1:@1:%1"})
	f.execution(t, credential, api.ExecutionConfirm)
	f.route.loseRequests.Store(true)
	if _, err := NotifyRemote(f.card.TaskID, "Read this", "", "", true, 120, DispatchOptions{}); err == nil {
		t.Fatal("a lost response reported success")
	}
	f.route.loseRequests.Store(false)
	requests, err := f.session.Project.Requests(t.Context(), f.card.TaskID)
	if err != nil || len(requests) != 1 {
		t.Fatalf("committed request: %+v %v", requests, err)
	}
	f.route.set(func(record *board.ExecutionRecord) { record.Status = board.ExecutionPending })
	replay, err := NotifyRemote(f.card.TaskID, "Read this", "", "", true, 120, DispatchOptions{})
	if err != nil || replay.ID != requests[0].ID {
		t.Fatalf("replay: %+v %v", replay, err)
	}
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
		request, err := NotifyRemote(f.card.TaskID, message, "", "", true, 120, DispatchOptions{})
		if err != nil || request.Status != api.RequestOpen || request.Message != message {
			t.Fatalf("queued %q: %+v %v", message, request, err)
		}
	}
	queue("running")
	f.route.set(func(record *board.ExecutionRecord) { *record = board.ExecutionRecord{} })
	queue("no record")
	// A server without the route answers not_found; notify then behaves as before the check.
	f.route.refuse(http.StatusNotFound, api.CodeNotFound)
	queue("old server")
	f.route.refuse(http.StatusForbidden, api.CodeForbidden)
	if _, err := NotifyRemote(f.card.TaskID, "denied", "", "", true, 120, DispatchOptions{}); !api.IsCode(err, api.CodeForbidden) {
		t.Fatalf("a failed record read: %v", err)
	}
	requests, err := f.session.Project.Requests(t.Context(), f.card.TaskID)
	if err != nil || len(requests) != 3 {
		t.Fatalf("requests: %+v %v", requests, err)
	}
}

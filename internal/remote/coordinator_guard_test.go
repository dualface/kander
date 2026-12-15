package remote_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

const (
	firstCoordinator  = "coordinator-first"
	secondCoordinator = "coordinator-second"
)

// guardFixture is one group with two unstarted members on a server with a
// fake clock, and two client homes: host a runs the first coordinator
// execution, host b the second.
type guardFixture struct {
	t       *testing.T
	a, b    *remote.Session
	log     *writeLog
	clock   *atomic.Int64
	group   string
	members []string
}

func newGuardFixture(t *testing.T) *guardFixture {
	t.Helper()
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	clock := &atomic.Int64{}
	clock.Store(time.Now().UnixNano())
	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "server"), TTL: 90 * time.Second, RenewInterval: 15 * time.Second, Now: func() time.Time { return time.Unix(0, clock.Load()) }, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	log := &writeLog{}
	httpServer := httptest.NewServer(log.wrap(srv.Handler()))
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	first, _ := client.New(httpServer.URL, "host-a")
	second, _ := client.New(httpServer.URL, "host-b")
	info, err := first.Register(t.Context(), "coordinator-guard", "")
	testassert.NoErr(t, err)
	open := func(c *client.Client, name string) *remote.Session {
		s := &remote.Session{Client: c, Project: c.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: filepath.Join(t.TempDir(), name)}
		testassert.NoErr(t, os.MkdirAll(s.Home, 0o700))
		return s
	}
	f := &guardFixture{t: t, a: open(first, "a"), b: open(second, "b"), log: log, clock: clock, group: "20261118-guard-group"}
	for _, slug := range []string{"guard-one", "guard-two"} {
		task, err := f.a.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Guard a group", Language: "en"})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+f.group, 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		task, err = f.a.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		task, err = f.a.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
		testassert.NoErr(t, err)
		f.members = append(f.members, task.TaskID)
	}
	return f
}

func (f *guardFixture) request(basis string, checkpoint board.CoordinatorCheckpoint) board.CoordinatorClaim {
	return board.CoordinatorClaim{GroupID: f.group, ExpectedRevision: checkpoint.Revision, ExpectedEpoch: checkpoint.Authority.Epoch, Owner: "coordinator", Token: "label", Basis: basis, Members: f.members}
}

// acquire binds the process to a coordinator execution, as a coordinator
// agent's environment does, and claims the group.
func (f *guardFixture) acquire(s *remote.Session, execution string, request board.CoordinatorClaim) (api.GroupGrant, error) {
	f.t.Helper()
	f.t.Setenv(remote.EnvExecutionID, execution)
	f.t.Setenv(remote.EnvCoordinatorExecutionID, execution)
	return s.AcquireCoordinator(f.t.Context(), request, request.Basis)
}

// claimRequests counts the claim requests of the group since the last call.
func (f *guardFixture) claimRequests() int {
	n := 0
	for _, record := range f.log.take() {
		if strings.HasSuffix(record.Path, "/groups/"+f.group+"/claim") {
			n++
		}
	}
	return n
}

func (f *guardFixture) first() api.GroupGrant {
	f.t.Helper()
	grant, err := f.acquire(f.a, firstCoordinator, f.request("first claim", board.CoordinatorCheckpoint{}))
	testassert.NoErr(f.t, err)
	f.log.take()
	return grant
}

// refused runs a claim that must end after the group view was read and before
// any claim request is sent, and returns the text of the lease_invalid refusal.
func (f *guardFixture) refused(s *remote.Session, execution string, request board.CoordinatorClaim) string {
	f.t.Helper()
	_, err := f.acquire(s, execution, request)
	var refusal *api.Error
	testassert.False(f.t, !errors.As(err, &refusal) || refusal.Code != api.CodeLeaseInvalid, "claim of %s was not refused with lease_invalid: %v", execution, err)
	testassert.Eq(f.t, f.claimRequests(), 0, "the refused claim sent")
	return refusal.Message
}

func (f *guardFixture) release(s *remote.Session) {
	f.t.Helper()
	proof, err := s.CoordinatorAuthority(f.group, nil)
	testassert.NoErr(f.t, err)
	testassert.NoErr(f.t, testassert.ErrOf(s.Project.ReleaseGroup(f.t.Context(), client.NewKey(), f.group, api.GroupRelease{GroupID: f.group, Reason: "group done", Decision: "decision-1"}, proof)))
}

// takeOver lets the second execution take the group once the lease of the
// first one lapsed.
func (f *guardFixture) takeOver(grant api.GroupGrant) api.GroupGrant {
	f.t.Helper()
	f.clock.Add(int64(3 * time.Minute))
	taken, err := f.acquire(f.b, secondCoordinator, f.request("decision-handover", grant.Checkpoint))
	testassert.NoErr(f.t, err)
	f.log.take()
	return taken
}

func releasedText(f *guardFixture, execution string) string {
	return config.Text("remote.coordinator_execution_released", execution, f.group)
}

func TestAReleasedExecutionCannotClaimAgain(t *testing.T) {
	f := newGuardFixture(t)
	grant := f.first()
	f.release(f.a)
	f.log.take()
	want := releasedText(f, firstCoordinator)
	testassert.
		// The worker has not removed the credential yet: the service record says so.
		Eq(t, f.refused(f.a, firstCoordinator, f.request("again", grant.Checkpoint)), want, "service record released")
	// After the worker removed the credential only the tombstone is left.
	credential, found, err := f.a.CoordinatorCredential(f.group)
	testassert.False(t, err != nil || !found, "%v %v", found, err)
	testassert.NoErr(t, remote.RemoveCredential(f.a.Home, credential))
	testassert.Eq(t, f.refused(f.a, firstCoordinator, f.request("again", grant.Checkpoint)), want, "tombstone")
	// Another execution took the group over: the tombstone still decides.
	f.takeOver(grant)
	testassert.Eq(t, f.refused(f.a, firstCoordinator, f.request("again", grant.Checkpoint)), want, "tombstone and a record of another execution")
	testassert.NotContains(t, want, "lost coordinator execution", "released text speaks of a lost execution")
}

func TestALostExecutionCannotClaimAgain(t *testing.T) {
	t.Run("service record with a reason", func(t *testing.T) {
		f := newGuardFixture(t)
		grant := f.first()
		proof, err := f.a.CoordinatorAuthority(f.group, nil)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(f.a.Project.ObserveGroup(t.Context(), client.NewKey(), f.group, api.AgentObservation{Status: "stopped", Reason: "agent exited\nwith code 3"}, proof)))
		f.log.take()
		got := f.refused(f.a, firstCoordinator, f.request("again", grant.Checkpoint))
		want := config.Text("remote.coordinator_execution_lost_reason", firstCoordinator, f.group, grant.Claim.Generation, "agent exited with code 3")
		testassert.False(t, got != want, "%q, want %q", got, want)
	})
	t.Run("service record without a reason", func(t *testing.T) {
		f := newGuardFixture(t)
		grant := f.first()
		proof, _ := f.a.CoordinatorAuthority(f.group, nil)
		testassert.NoErr(t, testassert.ErrOf(f.a.Project.ObserveGroup(t.Context(), client.NewKey(), f.group, api.AgentObservation{Status: "stopped"}, proof)))
		f.log.take()
		got := f.refused(f.a, firstCoordinator, f.request("again", grant.Checkpoint))
		want := config.Text("remote.coordinator_execution_lost", firstCoordinator, f.group, grant.Claim.Generation)
		testassert.False(t, got != want, "%q, want %q", got, want)
	})
	t.Run("local credential marked lost", func(t *testing.T) {
		f := newGuardFixture(t)
		grant := f.first()
		credential, _, err := f.a.CoordinatorCredential(f.group)
		testassert.NoErr(t, err)
		credential.Lost, credential.LostReason = true, "the renewal was refused"
		testassert.NoErr(t, remote.WriteCredential(f.a.Home, credential))
		got := f.refused(f.a, firstCoordinator, f.request("again", grant.Checkpoint))
		want := config.Text("remote.coordinator_execution_lost_reason", firstCoordinator, f.group, grant.Claim.Generation, "the renewal was refused")
		testassert.False(t, got != want, "%q, want %q", got, want)
	})
	t.Run("long reason is cut", func(t *testing.T) {
		f := newGuardFixture(t)
		grant := f.first()
		proof, _ := f.a.CoordinatorAuthority(f.group, nil)
		testassert.NoErr(t, testassert.ErrOf(f.a.Project.ObserveGroup(t.Context(), client.NewKey(), f.group, api.AgentObservation{Status: "stopped", Reason: strings.Repeat("x", 1000)}, proof)))
		got := f.refused(f.a, firstCoordinator, f.request("again", grant.Checkpoint))
		testassert.False(t, strings.Contains(got, strings.Repeat("x", 201)) || !strings.Contains(got, strings.Repeat("x", 200)+"..."), "the reason was not cut to 200 characters: %q", got)
	})
}

func TestATakenOverExecutionCannotClaimAgain(t *testing.T) {
	f := newGuardFixture(t)
	grant := f.first()
	taken := f.takeOver(grant)
	testassert.Eq(t, taken.Claim.Generation, grant.Claim.Generation+1, "takeover generation")
	got := f.refused(f.a, firstCoordinator, f.request("again", grant.Checkpoint))
	want := config.Text("remote.coordinator_execution_taken_over", firstCoordinator, f.group, grant.Claim.Generation, taken.Claim.Generation)
	testassert.False(t, got != want, "%q, want %q", got, want)
	testassert.Contains(t, got, strconv.FormatUint(taken.Claim.Generation, 10), "the refusal does not name the new generation")
}

func TestTheThreeEndingsReadDifferently(t *testing.T) {
	texts := map[string]string{
		"released":   config.Text("remote.coordinator_execution_released", "e", "g"),
		"lost":       config.Text("remote.coordinator_execution_lost", "e", "g", 1),
		"lostReason": config.Text("remote.coordinator_execution_lost_reason", "e", "g", 1, "r"),
		"takenOver":  config.Text("remote.coordinator_execution_taken_over", "e", "g", 1, 2),
	}
	seen := map[string]string{}
	for name, text := range texts {
		other, dup := seen[text]
		testassert.False(t, dup, "%s and %s read the same: %q", name, other, text)
		seen[text] = name
	}
}

// A coordinator that is not bound to an execution takes a fresh execution ID
// whenever it cannot reuse its lease, so the refusals do not apply to it.
func TestAnUnboundCoordinatorStillClaimsWithAFreshExecution(t *testing.T) {
	f := newGuardFixture(t)
	grant := f.first()
	f.release(f.a)
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	taken, err := f.b.AcquireCoordinator(t.Context(), f.request("decision-unbound", grant.Checkpoint), "decision-unbound")
	testassert.NoErr(t, err)
	testassert.False(t, taken.Claim.Generation != grant.Claim.Generation+1 || taken.Claim.ExecutionID == firstCoordinator, "%+v", taken.Claim)
}

func TestAHolderClaimsAgainOnlyByReplay(t *testing.T) {
	f := newGuardFixture(t)
	request := f.request("first claim", board.CoordinatorCheckpoint{})
	grant, err := f.acquire(f.a, firstCoordinator, request)
	testassert.NoErr(t, err)
	// The same request replays the stored checkpoint.
	replay, err := f.acquire(f.a, firstCoordinator, request)
	testassert.NoErr(t, err)
	testassert.False(t, replay.Checkpoint.Revision != grant.Checkpoint.Revision || replay.Checkpoint.Authority.Epoch != grant.Checkpoint.Authority.Epoch, "replay changed the checkpoint: %+v %+v", replay.Checkpoint, grant.Checkpoint)
	// A changed request is refused, and the refusal says the claim is not needed.
	changed := request
	changed.Basis = "a different basis"
	_, err = f.acquire(f.a, firstCoordinator, changed)
	var refusal *api.Error
	testassert.False(t, !errors.As(err, &refusal) || refusal.Code != api.CodeBoardRejected || refusal.BoardCode != "board.coordinator_conflict", "a changed claim: %v", err)
	for _, part := range []string{firstCoordinator, f.group, "generation " + strconv.FormatUint(grant.Claim.Generation, 10), "needs no claim", "kander coordinator show " + f.group, "release"} {
		testassert.Contains(t, refusal.Message, part, "the refusal lacks")
	}
	testassert.Contains(t, refusal.Message, "claim CAS or reused token", "the refusal dropped the reason of the service")
}

// Every new text exists in all three languages with its arguments.
func TestGuardTextsInEveryLanguage(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		for _, tc := range []struct {
			id    string
			args  []any
			parts []string
		}{
			{"remote.coordinator_release_needs_end_execution", nil, []string{"dismiss"}},
			{"remote.coordinator_release_final", []any{"exec-1", "group-1", 4}, []string{"exec-1", "group-1", "4", "dismiss"}},
			{"remote.coordinator_execution_released", []any{"exec-1", "group-1"}, []string{"exec-1", "group-1", "kander coordinator show group-1"}},
			{"remote.coordinator_execution_lost", []any{"exec-1", "group-1", 4}, []string{"exec-1", "group-1", "4", "kander coordinator show group-1"}},
			{"remote.coordinator_execution_lost_reason", []any{"exec-1", "group-1", 4, "why"}, []string{"exec-1", "group-1", "4", "why", "kander coordinator show group-1"}},
			{"remote.coordinator_execution_taken_over", []any{"exec-1", "group-1", 4, 5}, []string{"exec-1", "group-1", "4", "5", "kander coordinator show group-1"}},
			{"remote.coordinator_claim_already_held", []any{"exec-1", "group-1", 4, "why"}, []string{"exec-1", "group-1", "4", "why", "kander coordinator show group-1", "release"}},
		} {
			text := i18n.Text(lang, tc.id, tc.args...)
			testassert.NotEq(t, text, tc.id, "%s/%s has no text", lang, tc.id)
			for _, part := range tc.parts {
				testassert.CheckContains(t, text, part, "%s/%s lacks %q: %s", lang, tc.id, part, text)
			}
		}
	}
}

// The text says which generation took the group over, never that it still runs
// it: the successor may have released the group since, and the replaced
// execution is refused all the same.
func TestATakenOverExecutionIsRefusedAfterTheSuccessorReleased(t *testing.T) {
	f := newGuardFixture(t)
	grant := f.first()
	taken := f.takeOver(grant)
	f.release(f.b)
	f.log.take()
	got := f.refused(f.a, firstCoordinator, f.request("again", grant.Checkpoint))
	want := config.Text("remote.coordinator_execution_taken_over", firstCoordinator, f.group, grant.Claim.Generation, taken.Claim.Generation)
	testassert.False(t, got != want, "%q, want %q", got, want)
	for _, claim := range []string{"is running", "still holds", "now holds"} {
		testassert.NotContains(t, got, claim, "the refusal speaks of a running successor")
	}
}

// errJoint ends a review authority at the point it would prepare a joint
// publication, so a test tells the joint flow from the coordinator proof.
var errJoint = errors.New("joint publication requested")

// reviewStub answers only what the choice of a review proof reads.
type reviewStub struct {
	remote.ProjectService
	tasks      map[string]api.Task
	dispatches map[string]board.DispatchState
	unreadable bool
	prepared   []api.PublicationPrepare
	published  map[string]api.Publication
}

func (s *reviewStub) Show(_ context.Context, id string) (api.Task, error) { return s.tasks[id], nil }

func (s *reviewStub) Dispatch(_ context.Context, _, id string) (board.Dispatch, error) {
	state, found := s.dispatches[id]
	if s.unreadable || !found {
		return board.Dispatch{}, &api.Error{Code: api.CodeNotFound, Message: "dispatch"}
	}
	return board.Dispatch{State: state}, nil
}

func (s *reviewStub) PreparePublication(_ context.Context, request api.PublicationPrepare) (api.Publication, error) {
	s.prepared = append(s.prepared, request)
	return api.Publication{}, errJoint
}

func (s *reviewStub) Publication(_ context.Context, id string) (api.Publication, error) {
	if value, found := s.published[id]; found {
		return value, nil
	}
	return api.Publication{}, &api.Error{Code: api.CodeNotFound, Message: "publication"}
}

const coordinatedGroup = "20261120-coordinated-group"

// coordinated is a two-member batch in review whose group a client process
// coordinates, with a stub in place of the server.
type coordinated struct {
	t       *testing.T
	stub    *reviewStub
	session *remote.Session
	ids     []string
}

func cardText(group, dispatch string) string {
	text := "# Review member\n\n- TYPE: Chore\n- SIZE: small\n- TASK_GROUP: " + group + "\n"
	if dispatch != "" {
		text += "- DISPATCH_ID: " + dispatch + "\n"
	}
	return text + "\n## GOAL\n\nx\n"
}

func newCoordinated(t *testing.T) *coordinated {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	f := &coordinated{t: t, stub: &reviewStub{tasks: map[string]api.Task{}, dispatches: map[string]board.DispatchState{}, published: map[string]api.Publication{}}, ids: []string{"20261120-first-task", "20261120-second-task"}}
	f.session = &remote.Session{Project: f.stub, Info: api.Project{ID: "stub-project"}, ServerURL: "http://stub.invalid", Home: t.TempDir()}
	for i, id := range f.ids {
		f.stub.tasks[id] = api.Task{TaskID: id, State: "review", Revision: uint64(10 + i), Text: cardText(coordinatedGroup, ""), Claim: &api.ClaimView{Status: api.ClaimActive, Generation: uint64(1 + i), ExecutionID: "execution-" + id, Owner: "codex"}}
	}
	f.save(remote.Credential{ResourceKind: "group", TaskID: coordinatedGroup, ExecutionID: "coordinator", Generation: 3, Token: strings.Repeat("c", 64)})
	return f
}

func (f *coordinated) save(credential remote.Credential) {
	f.t.Helper()
	credential.ServerURL, credential.ClientID, credential.ProjectID = f.session.ServerURL, "host-c", f.session.Info.ID
	testassert.NoErr(f.t, f.session.SaveCredential(credential))
}

// edit changes one card of the batch.
func (f *coordinated) edit(index int, change func(*api.Task)) {
	task := f.stub.tasks[f.ids[index]]
	change(&task)
	f.stub.tasks[f.ids[index]] = task
}

func (f *coordinated) authority(operation string, ids ...string) (*client.Claim, error) {
	f.t.Helper()
	if len(ids) == 0 {
		ids = f.ids
	}
	return f.session.ReviewAuthority(f.t.Context(), operation, map[string]string{"run_id": "coordinated-run"}, ids)
}

// wantCoordinator checks the proof of a coordinator write and that no joint
// publication was prepared.
func (f *coordinated) wantCoordinator(operation string, ids ...string) {
	f.t.Helper()
	if len(ids) == 0 {
		ids = f.ids
	}
	proof, err := f.authority(operation, ids...)
	testassert.False(f.t, err != nil || proof == nil, "%s: %v", operation, err)
	testassert.False(f.t, proof.PublicationID != "" || proof.Members != nil || proof.Token != strings.Repeat("c", 64) || proof.Generation != 3 || proof.CoordinatorNote == "", "%s: not the group lease proof: %+v", operation, proof)
	testassert.Eq(f.t, len(proof.CoordinatorBasis), len(f.liveIDs(ids)), "%s: basis %+v", operation, proof.CoordinatorBasis)
	for _, member := range proof.CoordinatorBasis {
		task := f.stub.tasks[member.TaskID]
		testassert.False(f.t, member.Revision != task.Revision || member.Generation != task.Claim.Generation, "%s: basis %+v does not match the card read %+v", operation, member, task)
	}
	testassert.Eq(f.t, len(f.stub.prepared), 0, "%s: a joint publication was prepared: %+v", operation, f.stub.prepared)
}

func (f *coordinated) liveIDs(ids []string) []string {
	var live []string
	for _, id := range ids {
		if f.stub.tasks[id].State == "review" || f.stub.tasks[id].State == "working" {
			live = append(live, id)
		}
	}
	return live
}

// wantJoint checks that the choice stays with the joint publication.
func (f *coordinated) wantJoint(operation string) {
	f.t.Helper()
	_, err := f.authority(operation)
	testassert.False(f.t, !errors.Is(err, errJoint) || len(f.stub.prepared) != 1 || len(f.stub.prepared[0].Members) != len(f.ids), "%s: want a joint publication of all members: %v %+v", operation, err, f.stub.prepared)
}

func TestCoordinatorProofIsChosenForReviewMembersOfItsGroup(t *testing.T) {
	for _, operation := range []string{"review-plan", "review-extend-plan", "review-resolve-batch", "review-advance", "review-assign", "review-interpret", "review-map-legacy", "review-abandon", "review-aggregate:batch", "review-close:batch", "review-prepare", "review-publish:run"} {
		t.Run(operation, func(t *testing.T) {
			newCoordinated(t).wantCoordinator(operation)
		})
	}
	t.Run("one live member", func(t *testing.T) {
		f := newCoordinated(t)
		f.edit(1, func(task *api.Task) { task.State = "done" })
		f.wantCoordinator("review-plan")
	})
	t.Run("a completed dispatch", func(t *testing.T) {
		f := newCoordinated(t)
		f.stub.dispatches["round-1"] = board.DispatchCompleted
		f.edit(0, func(task *api.Task) { task.Text = cardText(coordinatedGroup, "round-1") })
		f.wantCoordinator("review-plan")
	})
	t.Run("a dispatch that ended without work", func(t *testing.T) {
		for _, state := range []board.DispatchState{board.DispatchFailed, board.DispatchCancelled} {
			f := newCoordinated(t)
			f.stub.dispatches["round-1"] = state
			f.edit(0, func(task *api.Task) { task.Text = cardText(coordinatedGroup, "round-1") })
			f.wantCoordinator("review-plan")
		}
	})
}

// Each case leaves the batch outside the conditions, so the whole operation
// stays with the joint publication of every live member.
func TestCoordinatorProofIsNotChosenOutsideItsConditions(t *testing.T) {
	inProgress := func(state board.DispatchState, unreadable bool) func(*coordinated) {
		return func(f *coordinated) {
			f.stub.dispatches["round-1"] = state
			f.stub.unreadable = unreadable
			f.edit(1, func(task *api.Task) { task.Text = cardText(coordinatedGroup, "round-1") })
		}
	}
	for _, step := range []struct {
		name  string
		setup func(*coordinated)
	}{
		{"a member in working", func(f *coordinated) { f.edit(1, func(task *api.Task) { task.State = "working" }) }},
		{"a prepared dispatch", inProgress(board.DispatchPrepared, false)},
		{"a delivery-unknown dispatch", inProgress(board.DispatchUnknown, false)},
		{"an accepted dispatch", inProgress(board.DispatchAccepted, false)},
		{"an unreadable dispatch", inProgress(board.DispatchCompleted, true)},
		{"a member of another group", func(f *coordinated) {
			f.edit(1, func(task *api.Task) { task.Text = cardText("20261120-other-group", "") })
		}},
		{"a member without a group", func(f *coordinated) { f.edit(1, func(task *api.Task) { task.Text = cardText("", "") }) }},
		{"no group credential", func(f *coordinated) {
			f.save(remote.Credential{ResourceKind: "group", TaskID: coordinatedGroup, ExecutionID: "coordinator", Generation: 3, Token: strings.Repeat("c", 64), Lost: true})
		}},
		{"a group credential of another group", func(f *coordinated) {
			f.save(remote.Credential{ResourceKind: "group", TaskID: coordinatedGroup, ExecutionID: "coordinator", Generation: 3, Token: strings.Repeat("c", 64), Lost: true})
			f.save(remote.Credential{ResourceKind: "group", TaskID: "20261120-other-group", ExecutionID: "coordinator", Generation: 1, Token: strings.Repeat("d", 64)})
		}},
		{"a member credential of this process", func(f *coordinated) {
			f.save(remote.Credential{TaskID: f.ids[0], ExecutionID: "execution-" + f.ids[0], Generation: 1, Token: strings.Repeat("a", 64)})
		}},
	} {
		t.Run(step.name, func(t *testing.T) {
			f := newCoordinated(t)
			step.setup(f)
			f.wantJoint("review-plan")
		})
	}
}

// The process that holds a member's own credential proves it directly. A
// disposition is never written by a coordinator.
func TestCoordinatorProofGivesWayToTheHolderAndNeverCoversDisposition(t *testing.T) {
	t.Run("the holder of a single member", func(t *testing.T) {
		f := newCoordinated(t)
		f.save(remote.Credential{TaskID: f.ids[0], ExecutionID: "execution-" + f.ids[0], Generation: 1, Token: strings.Repeat("a", 64)})
		proof, err := f.authority("review-plan", f.ids[0])
		testassert.False(t, err != nil || proof.CoordinatorBasis != nil || proof.Members[f.ids[0]].Generation != 1 || proof.Token != "", "the holder's own proof was not used: %+v %v", proof, err)
	})
	t.Run("a disposition", func(t *testing.T) {
		f := newCoordinated(t)
		_, err := f.authority("review-disposition", f.ids[0])
		testassert.False(t, !api.IsCode(err, api.CodeHeldByOther) || len(f.stub.prepared) != 0, "a coordinator submitted a disposition: %v", err)
	})
}

// A joint publication that was published before the coordinator write existed
// still answers a retry: the saved result comes back and no coordinator proof
// is built, although the members now meet every condition.
func TestPublishedJointPublicationReplaysBeforeCoordinatorProof(t *testing.T) {
	f := newCoordinated(t)
	f.edit(1, func(task *api.Task) { task.State = "working" })
	f.wantJoint("review-aggregate:batch")
	prepared := f.stub.prepared[0]
	f.stub.published[prepared.ID] = api.Publication{PublicationPrepare: prepared, Status: "published", Result: []byte(`{"batch_id":"batch"}`)}
	f.stub.prepared = nil
	f.edit(1, func(task *api.Task) { task.State = "review" })
	proof, err := f.authority("review-aggregate:batch")
	testassert.False(t, err != nil || proof.PublicationID != prepared.ID || proof.CoordinatorBasis != nil || proof.Token != "" || len(f.stub.prepared) != 0, "the saved joint publication was not replayed: %+v %v", proof, err)
}

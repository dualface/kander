package server_test

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func groupRequest(t *testing.T, p *client.Project) api.GroupClaim {
	t.Helper()
	group := "20261112-coordinator-group"
	one := todoTask(t, p, "coordinator-one", group)
	two := todoTask(t, p, "coordinator-two", group)
	return api.GroupClaim{BranchMode: "main-develop", ExecutionID: "first-coordinator", Request: board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "public-session", Basis: "confirmed group fixture", Members: []string{one.TaskID, two.TaskID}}}
}

func TestCoordinatorLeaseHasOneWinnerAndItsPublicTokenGrantsNoAuthority(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	request := groupRequest(t, a)
	inputs := []api.GroupClaim{request, request}
	inputs[1].ExecutionID = "second-coordinator"
	projects := []*client.Project{a, b}
	grants := make([]api.GroupGrant, 2)
	errs := make([]error, 2)
	var workers sync.WaitGroup
	for i := range 2 {
		workers.Go(func() {
			grants[i], errs[i] = projects[i].ClaimGroup(t.Context(), "", request.Request.GroupID, inputs[i], nil)
		})
	}
	workers.Wait()
	winner := -1
	for i, err := range errs {
		if err == nil {
			testassert.Eq(t, winner, -1, "two coordinator leases were granted")

			winner = i
		} else {
			expectCode(t, err, api.CodeLeaseActive)
		}
	}
	testassert.False(t, winner < 0, "no winner: %v", errs)

	grant := grants[winner]
	view, err := a.Group(t.Context(), request.Request.GroupID)
	testassert.NoErr(t, err)
	testassert.False(t, view.Checkpoint == nil || view.Claim == nil || view.Claim.Generation != 1 || view.Checkpoint.Authority.Epoch != 1, "incomplete atomic group claim: %+v", view)

	raw, err := json.Marshal(view)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(raw), grant.Token, "public group view leaked its private bearer token")

	fake := client.Claim{Token: view.Checkpoint.Authority.Token, Generation: grant.Claim.Generation}
	_, err = projects[1-winner].RenewGroup(t.Context(), request.Request.GroupID, fake)
	expectCode(t, err, api.CodeHeldByOther)
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	f.clock.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(projects[winner].RenewGroup(t.Context(), request.Request.GroupID, proof)))

	after, err := a.Group(t.Context(), request.Request.GroupID)
	testassert.False(t, err != nil || after.Checkpoint.Revision != view.Checkpoint.Revision || after.Checkpoint.ContentHash != view.Checkpoint.ContentHash, "renewal changed the group checkpoint")

	for _, id := range request.Request.Members {
		task, err := a.Show(t.Context(), id)
		testassert.False(t, err != nil || task.State != "todo", "coordinator claim mutated an executing card")
	}
}

func TestCoordinatorTakeoverFencesLateWritesAndRecoversItsReceipt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	request := groupRequest(t, a)
	first, err := a.ClaimGroup(t.Context(), "claim-first", request.Request.GroupID, request, nil)
	testassert.NoErr(t, err)

	firstProof := client.Claim{Token: first.Token, Generation: first.Claim.Generation}
	f.clock.advance(91 * time.Second)
	secondInput := request
	secondInput.ExecutionID = "successor-coordinator"
	secondInput.ExpectedGeneration = first.Claim.Generation
	secondInput.Decision = "explicit coordinator handoff after lease loss"
	secondInput.Request.ExpectedRevision = first.Checkpoint.Revision
	secondInput.Request.ExpectedEpoch = first.Checkpoint.Authority.Epoch
	second, err := b.ClaimGroup(t.Context(), "claim-second", request.Request.GroupID, secondInput, nil)
	testassert.NoErr(t, err)
	testassert.False(t, second.Claim.Generation != 2 || second.Checkpoint.Authority.Epoch != first.Checkpoint.Authority.Epoch+1, "handoff failed: %+v", second)

	_, err = a.RenewGroup(t.Context(), request.Request.GroupID, firstProof)
	expectCode(t, err, api.CodeTakenOver)
	reconcile := board.CoordinatorReconcile{GroupID: request.Request.GroupID, CWD: "/first/clone", ExpectedRevision: first.Checkpoint.Revision, Authority: first.Checkpoint.Authority, Members: map[string]board.CoordinatorObservation{}}
	for id, member := range first.Checkpoint.Members {
		reconcile.Members[id] = board.CoordinatorObservation{Revision: member.Revision}
	}
	_, err = a.CoordinatorAction(t.Context(), "late-checkpoint", request.Request.GroupID, "reconcile", api.GroupReconcile{Request: reconcile}, firstProof)
	expectCode(t, err, api.CodeTakenOver)
	dir, clock := f.dir, f.clock
	f.stop()
	f = start(t, dir, clock)
	b = f.project("host-b")
	replay, err := b.ClaimGroup(t.Context(), "claim-second", request.Request.GroupID, secondInput, nil)
	testassert.False(t, err != nil || replay.Token != second.Token || replay.Checkpoint.ContentHash != second.Checkpoint.ContentHash, "group handoff receipt lost: %+v %v", replay, err)

	current, err := b.Group(t.Context(), request.Request.GroupID)
	testassert.False(t, err != nil || current.Checkpoint.Revision != second.Checkpoint.Revision, "late coordinator wrote over the successor")

	reconcile.ExpectedRevision = second.Checkpoint.Revision
	reconcile.Authority = second.Checkpoint.Authority
	reconcile.CWD = "/other/clone"
	facts, err := b.CoordinatorFacts(t.Context(), request.Request.GroupID, reconcile)
	testassert.NoErr(t, err)

	checks := make([]api.CoordinatorGitCheck, len(facts))
	for i, fact := range facts {
		checks[i] = api.CoordinatorGitCheck{Facts: fact}
	}
	_, err = b.CoordinatorAction(t.Context(), "current-checkpoint", request.Request.GroupID, "reconcile", api.GroupReconcile{Request: reconcile, Checks: checks}, client.Claim{Token: second.Token, Generation: second.Claim.Generation})
	testassert.NoErr(t, err)
}

func TestCoordinatorRequiresVerdictsForTheExactCurrentGitFacts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	project := f.project("host-a")
	input := groupRequest(t, project)
	grant, err := project.ClaimGroup(t.Context(), "", input.Request.GroupID, input, nil)
	testassert.NoErr(t, err)

	id := input.Request.Members[0]
	executor, err := project.Claim(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "member-execution", Owner: "codex", Start: &api.StartInput{Session: "codex member-session", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)

	taskProof := client.Claim{Token: executor.Token, Generation: executor.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(project.Execution(t.Context(), "", id, api.ExecutionUpdate{Action: api.ExecutionConfirm}, taskProof)))

	card, err := project.Show(t.Context(), id)
	testassert.NoErr(t, err)

	text := strings.Replace(card.Text, "- TASK_BRANCH:", "- TASK_BRANCH: member-delivery", 1)
	testassert.NoErr(t, testassert.ErrOf(project.PutDocument(t.Context(), "", id, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, &taskProof)))

	stageDelivery(t, project, executor, strings.Repeat("b", 40))
	card, err = project.Move(t.Context(), "", id, api.Move{State: "review", DeliveryCommit: strings.Repeat("b", 40)}, &taskProof)
	testassert.NoErr(t, err)

	request := board.CoordinatorReconcile{CWD: "/independent/clone", GroupID: input.Request.GroupID, ExpectedRevision: grant.Checkpoint.Revision, Authority: grant.Checkpoint.Authority, Members: map[string]board.CoordinatorObservation{}}
	for task, member := range grant.Checkpoint.Members {
		request.Members[task] = board.CoordinatorObservation{Revision: member.Revision}
	}
	commit := strings.Repeat("b", 40)
	request.Members[id] = board.CoordinatorObservation{Revision: card.Revision, DeliveryCommit: commit}
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	blocked, err := project.CoordinatorAction(t.Context(), "without-git-facts", input.Request.GroupID, "reconcile", api.GroupReconcile{Request: request}, proof)
	testassert.NoErr(t, err)
	testassert.False(t, blocked.Members[id].Blocked == nil || blocked.Members[id].DeliveryCommit != "", "unverified Git delivery advanced its checkpoint")

	request.ExpectedRevision = blocked.Revision
	facts, err := project.CoordinatorFacts(t.Context(), input.Request.GroupID, request)
	testassert.False(t, err != nil || len(facts) != 1 || facts[0].Delivery == nil, "missing producer facts: %+v %v", facts, err)

	wrong := facts[0]
	wrong.Delivery = &board.CoordinatorDelivery{TaskID: id, Branch: facts[0].Delivery.Branch, Commit: strings.Repeat("c", 40)}
	rejected, err := project.CoordinatorAction(t.Context(), "changed-git-facts", input.Request.GroupID, "reconcile", api.GroupReconcile{Request: request, Checks: []api.CoordinatorGitCheck{{Facts: wrong}}}, proof)
	testassert.NoErr(t, err)
	testassert.False(t, rejected.Members[id].Blocked == nil || rejected.Members[id].DeliveryCommit != "", "a verdict for different Git facts was accepted")

	request.ExpectedRevision = rejected.Revision
	checked, err := project.CoordinatorAction(t.Context(), "verified-git-facts", input.Request.GroupID, "reconcile", api.GroupReconcile{Request: request, Checks: []api.CoordinatorGitCheck{{Facts: facts[0]}}}, proof)
	testassert.False(t, err != nil || checked.Members[id].Blocked != nil || checked.Members[id].DeliveryCommit != commit, "exact verified delivery refused: %+v %v", checked.Members[id], err)
}

func TestRefusedSameExecutionClaimNamesTheRecordState(t *testing.T) {
	t.Parallel()
	refusal := func(t *testing.T, end func(f *fixture, a *client.Project, group string, grant api.GroupGrant), claimant func(f *fixture, a *client.Project) *client.Project) string {
		t.Helper()
		f := newFixture(t)
		a := f.project("host-a")
		request := groupRequest(t, a)
		group := request.Request.GroupID
		grant, err := a.ClaimGroup(t.Context(), "", group, request, nil)
		testassert.NoErr(t, err)

		end(f, a, group, grant)
		again := request
		again.ExpectedGeneration = grant.Claim.Generation
		_, err = claimant(f, a).ClaimGroup(t.Context(), "", group, again, nil)
		var failure *api.Error
		testassert.False(t, !errors.As(err, &failure) || failure.Code != api.CodeLeaseInvalid, "the claim of an ended execution: %v", err)

		return failure.Message
	}
	same := func(_ *fixture, a *client.Project) *client.Project { return a }
	proof := func(grant api.GroupGrant) client.Claim {
		return client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	}
	released := refusal(t, func(_ *fixture, a *client.Project, group string, grant api.GroupGrant) {
		testassert.NoErr(t, testassert.ErrOf(a.ReleaseGroup(t.Context(), "", group, api.GroupRelease{GroupID: group, Reason: "done", Decision: "user:release"}, proof(grant))))
	}, same)
	lost := refusal(t, func(_ *fixture, a *client.Project, group string, grant api.GroupGrant) {
		testassert.NoErr(t, testassert.ErrOf(a.ObserveGroup(t.Context(), "", group, api.AgentObservation{Status: "stopped"}, proof(grant))))
	}, same)
	foreign := refusal(t, func(*fixture, *client.Project, string, api.GroupGrant) {}, func(f *fixture, _ *client.Project) *client.Project { return f.project("host-b") })
	for state, text := range map[string]string{"released": released, "lost": lost, "another client": foreign} {
		testassert.CheckContains(t, text, "first-coordinator", "%s: the diagnostic does not name the execution: %q", state, text)
	}
	testassert.False(t, !strings.Contains(released, "released its lease at generation 1") || !strings.Contains(lost, "lost its lease at generation 1") || !strings.Contains(foreign, "belongs to another client"), "diagnostics: %q / %q / %q", released, lost, foreign)
	testassert.False(t, released == lost || lost == foreign || released == foreign, "two states share a diagnostic: %q / %q / %q", released, lost, foreign)
	testassert.NotContains(t, released, "lost coordinator execution", "a released lease is called lost: %q", released)
}

type removalFixture struct {
	fixture *fixture
	host    *client.Project
	grant   api.GroupGrant
	proof   client.Claim
	members []string
}

func newRemovalFixture(t *testing.T) *removalFixture {
	t.Helper()
	f := newFixture(t)
	a := f.project("host-a")
	group := "20261118-removal-group"
	var ids []string
	for _, slug := range []string{"removal-one", "removal-two", "removal-three"} {
		ids = append(ids, todoTask(t, a, slug, group).TaskID)
	}
	grant, err := a.ClaimGroup(t.Context(), "", group, api.GroupClaim{BranchMode: "main-develop", ExecutionID: "removal-coordinator", Request: board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "public-session", Basis: "confirmed group fixture", Members: ids}}, nil)
	testassert.NoErr(t, err)

	return &removalFixture{fixture: f, host: a, grant: grant, proof: client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}, members: ids}
}

func (f *removalFixture) request(member string) board.CoordinatorRemoveMember {
	c := f.grant.Checkpoint
	return board.CoordinatorRemoveMember{GroupID: c.GroupID, Member: member, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Decision: "user-decision-2", Reason: "the card depends on another group"}
}

func (f *removalFixture) remove(t *testing.T, key string, r board.CoordinatorRemoveMember, proof client.Claim) (board.CoordinatorCheckpoint, error) {
	t.Helper()
	return f.host.CoordinatorAction(t.Context(), key, r.GroupID, "remove-member", r, proof)
}

func (f *removalFixture) requireUnchanged(t *testing.T) {
	t.Helper()
	view, err := f.host.Group(t.Context(), f.grant.Checkpoint.GroupID)
	testassert.False(t, err != nil || view.Checkpoint.Revision != f.grant.Checkpoint.Revision || len(view.Checkpoint.Members) != 3 || len(view.Checkpoint.Removals) != 0, "a refused removal changed the group: %+v %v", view.Checkpoint, err)

	for _, id := range f.members {
		task, err := f.host.Show(t.Context(), id)
		testassert.False(t, err != nil || board.TaskGroupFrom(task.Text) != f.grant.Checkpoint.GroupID, "a refused removal changed %s: %v", id, err)
	}
}

func TestRemoveMemberRouteTakesAnUnstartedMemberOutAndReplays(t *testing.T) {
	t.Parallel()
	f := newRemovalFixture(t)
	r := f.request(f.members[0])
	before, err := f.host.Events(t.Context(), "", 0)
	testassert.NoErr(t, err)

	next, err := f.remove(t, "remove-first", r, f.proof)
	testassert.NoErr(t, err)
	testassert.False(t, len(next.Members) != 2 || next.Revision != f.grant.Checkpoint.Revision+1 || next.Authority != f.grant.Checkpoint.Authority || len(next.Removals) != 1 || next.Removals[0].TaskID != r.Member, "checkpoint: %+v", next)

	task, err := f.host.Show(t.Context(), r.Member)
	testassert.False(t, err != nil || board.TaskGroupFrom(task.Text) != "" || task.State != "todo", "card: %+v %v", task, err)

	if decisions, _ := board.SectionBody(task.Text, "CONTRACT_DECISIONS"); !strings.Contains(decisions, "user-decision-2") {
		t.Fatalf("decisions: %s", decisions)
	}
	view, err := f.host.Group(t.Context(), r.GroupID)
	testassert.False(t, err != nil || view.Checkpoint.Revision != next.Revision || len(view.Checkpoint.Removals) != 1, "view: %+v %v", view, err)

	replay, err := f.remove(t, "remove-first", r, f.proof)
	testassert.False(t, err != nil || replay.Revision != next.Revision || replay.ContentHash != next.ContentHash, "replay: %+v %v", replay, err)
	testassert.Err(t, testassert.ErrOf(f.remove(t, "remove-again", r, f.proof)), "a second request on the old revision was accepted")

	page, err := f.host.Events(t.Context(), before.Cursor, 0)
	testassert.NoErr(t, err)

	var group, card bool
	for _, e := range page.Events {
		group = group || (e.Kind == api.EventGroupChanged && e.GroupID == r.GroupID)
		card = card || (e.Kind == api.EventTaskChanged && e.TaskID == r.Member)
	}
	testassert.False(t, !group || !card, "events: %+v", page.Events)
}

func TestRemoveMemberRouteNeedsTheGroupLease(t *testing.T) {
	t.Parallel()
	f := newRemovalFixture(t)
	r := f.request(f.members[0])
	other := f.fixture.project("host-b")
	t.Run("no lease", func(t *testing.T) {
		_, err := other.CoordinatorAction(t.Context(), "no-lease", r.GroupID, "remove-member", r, client.Claim{Token: f.grant.Checkpoint.Authority.Token, Generation: f.grant.Claim.Generation})
		expectCode(t, err, api.CodeHeldByOther)
		f.requireUnchanged(t)
	})
	t.Run("route group differs", func(t *testing.T) {
		wrong := r
		wrong.GroupID = "20261118-another-group"
		_, err := f.host.CoordinatorAction(t.Context(), "wrong-group", r.GroupID, "remove-member", wrong, f.proof)
		expectCode(t, err, api.CodeInvalidRequest)
		f.requireUnchanged(t)
	})
	t.Run("lost", func(t *testing.T) {
		g := newRemovalFixture(t)
		testassert.NoErr(t, testassert.ErrOf(g.host.ObserveGroup(t.Context(), "", g.grant.Checkpoint.GroupID, api.AgentObservation{Status: "stopped"}, g.proof)))

		_, err := g.remove(t, "lost", g.request(g.members[0]), g.proof)
		testassert.Err(t, err, "a lost lease removed a member")

		g.requireUnchanged(t)
	})
	t.Run("released", func(t *testing.T) {
		g := newRemovalFixture(t)
		testassert.NoErr(t, testassert.ErrOf(g.host.ReleaseGroup(t.Context(), "", g.grant.Checkpoint.GroupID, api.GroupRelease{GroupID: g.grant.Checkpoint.GroupID, Reason: "done", Decision: "user-decision-5"}, g.proof)))
		testassert.Err(t, testassert.ErrOf(g.remove(t, "released", g.request(g.members[0]), g.proof)), "a released lease removed a member")

		g.requireUnchanged(t)
	})
	t.Run("taken over", func(t *testing.T) {
		g := newRemovalFixture(t)
		g.fixture.clock.advance(91 * time.Second)
		b := g.fixture.project("host-b")
		c := g.grant.Checkpoint
		claim := api.GroupClaim{BranchMode: "main-develop", ExecutionID: "successor-coordinator", ExpectedGeneration: g.grant.Claim.Generation, Decision: "explicit coordinator handoff after lease loss", Request: board.CoordinatorClaim{GroupID: c.GroupID, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Owner: "codex", Token: "successor-session", Basis: "confirmed group fixture", Members: g.members}}
		testassert.NoErr(t, testassert.ErrOf(b.ClaimGroup(t.Context(), "takeover", c.GroupID, claim, nil)))

		_, err := g.remove(t, "late", g.request(g.members[0]), g.proof)
		expectCode(t, err, api.CodeTakenOver)
	})
}

func TestRemoveMemberRouteRefusesAMemberTheServerClaimed(t *testing.T) {
	t.Parallel()
	f := newRemovalFixture(t)
	_, own := startClaim(t, f.host, f.members[0])
	testassert.Err(t, testassert.ErrOf(f.remove(t, "claimed-working", f.request(f.members[0]), f.proof)), "a claimed member left the group")

	task, err := f.host.Execution(t.Context(), "", f.members[0], api.ExecutionUpdate{Action: api.ExecutionRollback}, own)
	testassert.False(t, err != nil || task.State != "todo" || task.Claim == nil, "%+v %v", task, err)

	_, err = f.remove(t, "claimed-todo", f.request(f.members[0]), f.proof)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "server claim record"), "a member with a claim record: %v", err)
	testassert.NoErr(t, testassert.ErrOf(f.remove(t, "unclaimed", f.request(f.members[1]), f.proof)))
}

func TestRemoveMemberRouteRefusesAStaleRequest(t *testing.T) {
	t.Parallel()
	f := newRemovalFixture(t)
	before, err := f.host.Events(t.Context(), "", 0)
	testassert.NoErr(t, err)

	stale := f.request(f.members[0])
	stale.ExpectedRevision++
	testassert.Err(t, testassert.ErrOf(f.remove(t, "stale", stale, f.proof)), "a request on another revision was accepted")

	blank := f.request(f.members[0])
	blank.Reason = " "
	testassert.Err(t, testassert.ErrOf(f.remove(t, "blank", blank, f.proof)), "a blank reason was accepted")

	f.requireUnchanged(t)

	page, err := f.host.Events(t.Context(), before.Cursor, 0)
	testassert.NoErr(t, err)

	for _, e := range page.Events {
		testassert.NotEq(t, e.Kind, api.EventTaskChanged, "a refused removal published %+v", e)
	}
}

func TestRemoveMemberRouteWorksUnderALapsedLease(t *testing.T) {
	t.Parallel()
	f := newRemovalFixture(t)
	f.fixture.clock.advance(91 * time.Second)
	view, err := f.host.Group(t.Context(), f.grant.Checkpoint.GroupID)
	testassert.False(t, err != nil || view.Claim == nil || view.Claim.Status != api.ClaimLapsed, "the fixture lease did not lapse: %+v %v", view.Claim, err)

	next, err := f.remove(t, "lapsed", f.request(f.members[0]), f.proof)
	testassert.False(t, err != nil || len(next.Members) != 2 || len(next.Removals) != 1, "%+v %v", next, err)
}

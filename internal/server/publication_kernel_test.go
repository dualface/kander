package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/statemachine/reviewpublication"
	"github.com/dualface/kander/v2/internal/testassert"
)

type pubProbe struct {
	t     *testing.T
	f     *fixture
	pid   string
	steps []server.PublicationStepRecord
}

func newPubProbe(t *testing.T, f *fixture, pid string) *pubProbe {
	t.Helper()
	p := &pubProbe{t: t, f: f, pid: pid}
	srv := f.srv
	srv.ObservePublicationSteps(func(rec server.PublicationStepRecord) {
		p.steps = append(p.steps, rec)
	})
	t.Cleanup(func() {
		srv.ObservePublicationSteps(nil)
	})
	return p
}

func (p *pubProbe) state(pubID, member string) reviewpublication.State {
	p.t.Helper()
	st, err := p.f.srv.PublicationState(p.pid, pubID, member)
	if err != nil {
		p.t.Fatal(err)
	}
	return st
}

func (p *pubProbe) refines(pubID, viewed string, allMembers []string, ev reviewpublication.Event, code string, fn func() error) {
	p.t.Helper()
	beforeViewed := p.state(pubID, viewed)
	beforeAll := make(map[string]reviewpublication.State, len(allMembers))
	for _, id := range allMembers {
		beforeAll[id] = p.state(pubID, id)
	}
	p.steps = nil
	err := fn()
	afterViewed := p.state(pubID, viewed)
	want, ok := reviewpublication.Step(beforeViewed, ev, reviewpublication.Params{})
	switch {
	case ok != (code == ""):
		p.t.Fatalf("kernel acceptance of %T on %+v: got %v, want %v", ev, beforeViewed, ok, code == "")
	case code == "" && err != nil:
		p.t.Fatalf("%T failed: %v", ev, err)
	case code == "" && afterViewed != want:
		p.t.Fatalf("%T on %s: projection %+v, kernel %+v", ev, viewed, afterViewed, want)
	case code != "" && !api.IsCode(err, code):
		p.t.Fatalf("%T on %+v: error %v, want code %s", ev, beforeViewed, err, code)
	case code != "":
		for _, id := range allMembers {
			if after := p.state(pubID, id); after != beforeAll[id] {
				p.t.Fatalf("refused %T changed projection of %s: %+v -> %+v", ev, id, beforeAll[id], after)
			}
		}
	}
	if len(p.steps) == 0 {
		p.t.Fatalf("production server made no reviewpublication.Step call for %#v", ev)
	}
	matched := false
	for _, rec := range p.steps {
		if reflect.DeepEqual(rec.Event, ev) && rec.OK == ok && rec.Before.Status == beforeViewed.Status {
			if !ok || rec.After.Status == want.Status {
				matched = true
				break
			}
		}
	}
	if !matched {
		p.t.Fatalf("production kernel trace did not contain %#v (ok=%v, beforeStatus=%v): recorded %#v", ev, ok, beforeViewed.Status, p.steps)
	}
	last := p.steps[len(p.steps)-1]
	if last.OK != ok {
		p.t.Fatalf("final production kernel decision for %#v was ok=%v, want %v (trace: %#v)", ev, last.OK, ok, p.steps)
	}
}

func confirmEv(dm, mm, rm, ho, gm, rrm, rs, sa bool) reviewpublication.Confirm {
	return reviewpublication.Confirm{DigestMatch: dm, MemberMatch: mm, RevMatch: rm, HolderOk: ho, GenMatch: gm, RosterRevMatch: rrm, RosterStanding: rs, SameApproval: sa}
}

func TestReviewPublicationEntrancesRefineKernel(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	a, b := f.project("host-a"), f.project("host-b")
	first := todoTask(t, a, "pub-kernel-one", "20261210-pub-group")
	second := todoTask(t, b, "pub-kernel-two", "20261210-pub-group")
	one, err := a.Claim(ctx, "", first.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-1", Owner: "codex"})
	testassert.NoErr(t, err)

	two, err := b.Claim(ctx, "", second.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-2", Owner: "codex"})
	testassert.NoErr(t, err)

	members := []api.PublicationMember{{TaskID: first.TaskID, Revision: one.Task.Revision, Generation: one.Claim.Generation}, {TaskID: second.TaskID, Revision: two.Task.Revision, Generation: two.Claim.Generation}}

	ids := []string{first.TaskID, second.TaskID}
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "kernel-plan", Author: "coordinator", Basis: "publication kernel test",
		CWD: "project:" + a.ID(), ReportLanguage: "en", TaskIDs: ids,
		Batches: []board.ReviewPlanBatch{{BatchID: "kernel-batch", TaskIDs: ids, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: repository policy"}}},
	}
	payload, err := json.Marshal(plan)
	testassert.NoErr(t, err)

	probe := newPubProbe(t, f, a.ID())
	pubID := "pub-kernel-main"
	req := api.PublicationPrepare{ID: pubID, Operation: "review-plan", Payload: payload, Members: members}

	badOp := req
	badOp.Operation = "not-a-review-op"
	probe.refines(pubID, ids[0], ids, reviewpublication.Prepare{Valid: false, RosterOk: true, MembersValid: true, MembersRevMatch: true, MembersStanding: true}, api.CodeInvalidRequest, func() error {
		_, err := a.PreparePublication(ctx, badOp)
		return err
	})
	dupMembers := req
	dupMembers.Members = []api.PublicationMember{members[0], members[0]}
	probe.refines(pubID, ids[0], ids, reviewpublication.Prepare{Valid: true, RosterOk: true, MembersValid: false, MembersRevMatch: true, MembersStanding: true}, api.CodeInvalidRequest, func() error {
		_, err := a.PreparePublication(ctx, dupMembers)
		return err
	})
	staleRev := req
	staleRev.Members = []api.PublicationMember{{TaskID: first.TaskID, Revision: one.Task.Revision + 1, Generation: one.Claim.Generation}, members[1]}
	probe.refines(pubID, ids[0], ids, reviewpublication.Prepare{Valid: true, RosterOk: true, MembersValid: true, MembersRevMatch: false, MembersStanding: true}, api.CodeRevisionConflict, func() error {
		_, err := a.PreparePublication(ctx, staleRev)
		return err
	})
	wrongGen := req
	wrongGen.Members = []api.PublicationMember{{TaskID: first.TaskID, Revision: one.Task.Revision, Generation: one.Claim.Generation + 1}, members[1]}
	probe.refines(pubID, ids[0], ids, reviewpublication.Prepare{Valid: true, RosterOk: true, MembersValid: true, MembersRevMatch: true, MembersStanding: false}, api.CodeLeaseInvalid, func() error {
		_, err := a.PreparePublication(ctx, wrongGen)
		return err
	})

	var pub api.Publication
	probe.refines(pubID, ids[0], ids, reviewpublication.Prepare{Valid: true, RosterOk: true, MembersValid: true, MembersRevMatch: true, MembersStanding: true}, "", func() error {
		var e error
		pub, e = a.PreparePublication(ctx, req)
		return e
	})
	if st := probe.state(pubID, ids[1]); st.Status != reviewpublication.StatusPrepared || st.Approved {
		t.Fatalf("second member state after prepare = %+v", st)
	}

	probe.refines(pubID, ids[0], ids, reviewpublication.PrepareRetry{SameMaterial: true}, "", func() error {
		got, err := a.PreparePublication(ctx, req)
		testassert.False(t, err == nil && (got.Status != "prepared" || got.Digest != pub.Digest), "prepare retry mismatch: %+v", got)

		return err
	})
	diffOp := req
	diffOp.Operation = "review-close:kernel-batch"
	probe.refines(pubID, ids[0], ids, reviewpublication.PrepareRetry{SameMaterial: false}, api.CodeIdempotencyMismatch, func() error {
		_, err := a.PreparePublication(ctx, diffOp)
		return err
	})
	diffMembersOrder := req
	diffMembersOrder.Members = []api.PublicationMember{members[1], members[0]}
	probe.refines(pubID, ids[0], ids, reviewpublication.PrepareRetry{SameMaterial: false}, api.CodeIdempotencyMismatch, func() error {
		_, err := a.PreparePublication(ctx, diffMembersOrder)
		return err
	})
	diffPayload := req
	diffPayload.Payload = json.RawMessage(`{"plan_id":"other"}`)
	probe.refines(pubID, ids[0], ids, reviewpublication.PrepareRetry{SameMaterial: false}, api.CodeIdempotencyMismatch, func() error {
		_, err := a.PreparePublication(ctx, diffPayload)
		return err
	})

	claimA := client.Claim{Token: one.Token, Generation: one.Claim.Generation}
	claimB := client.Claim{Token: two.Token, Generation: two.Claim.Generation}
	probe.refines(pubID, ids[0], ids, confirmEv(false, true, true, true, true, true, true, true), api.CodeRevisionConflict, func() error {
		_, err := a.ConfirmPublication(ctx, pubID, api.PublicationApproval{TaskID: ids[0], Revision: members[0].Revision, Generation: members[0].Generation, Digest: strings.Repeat("0", 64)}, claimA)
		return err
	})
	probe.refines(pubID, ids[0], ids, confirmEv(true, false, true, true, true, true, true, true), api.CodeEvidenceIncomplete, func() error {
		_, err := a.ConfirmPublication(ctx, pubID, api.PublicationApproval{TaskID: ids[0], Revision: members[0].Revision + 1, Generation: members[0].Generation, Digest: pub.Digest}, claimA)
		return err
	})
	probe.refines(pubID, ids[0], ids, confirmEv(true, true, true, false, true, true, true, true), api.CodeHeldByOther, func() error {
		_, err := b.ConfirmPublication(ctx, pubID, api.PublicationApproval{TaskID: ids[0], Revision: members[0].Revision, Generation: members[0].Generation, Digest: pub.Digest}, claimB)
		return err
	})

	var firstAck api.Publication
	probe.refines(pubID, ids[0], ids, confirmEv(true, true, true, true, true, true, true, false), "", func() error {
		var e error
		firstAck, e = a.ConfirmPublication(ctx, pubID, api.PublicationApproval{TaskID: ids[0], Revision: members[0].Revision, Generation: members[0].Generation, Digest: pub.Digest}, claimA)
		return e
	})
	firstConfirmedAt := firstAck.Approvals[ids[0]].ConfirmedAt
	f.clock.advance(5 * time.Second)
	probe.refines(pubID, ids[0], ids, confirmEv(true, true, true, true, true, true, true, true), "", func() error {
		again, err := a.ConfirmPublication(ctx, pubID, api.PublicationApproval{TaskID: ids[0], Revision: members[0].Revision, Generation: members[0].Generation, Digest: pub.Digest}, claimA)
		testassert.False(t, err == nil && !again.Approvals[ids[0]].ConfirmedAt.Equal(firstConfirmedAt), "idempotent confirm rewrote ConfirmedAt: %v -> %v", firstConfirmedAt, again.Approvals[ids[0]].ConfirmedAt)

		return err
	})

	probe.refines(pubID, ids[1], ids, reviewpublication.ValidateMember{RevMatch: true, Standing: true, ApprovalMatch: false}, api.CodeEvidenceIncomplete, func() error {
		_, err := a.ReviewPlan(ctx, "missing-second", plan, &client.Claim{PublicationID: pubID})
		return err
	})
	if _, ok := reviewpublication.Step(probe.state(pubID, ids[1]), reviewpublication.Commit{AllValidated: true, ScopeOk: true, HasResult: true}, reviewpublication.Params{}); ok {
		t.Fatal("kernel accepted Commit for an unapproved member")
	}

	tamperedPlan := plan
	tamperedPlan.Basis = "tampered material"
	probe.refines(pubID, ids[0], ids, reviewpublication.BindPrepared{OpMatch: true, DigestMatch: false, MembersMatch: true}, api.CodeEvidenceIncomplete, func() error {
		_, err := a.ReviewPlan(ctx, "tampered-material", tamperedPlan, &client.Claim{PublicationID: pubID})
		return err
	})

	f.clock.advance(95 * time.Second)
	probe.refines(pubID, ids[1], ids, confirmEv(true, true, true, true, true, true, true, false), "", func() error {
		_, err := b.ConfirmPublication(ctx, pubID, api.PublicationApproval{TaskID: ids[1], Revision: members[1].Revision, Generation: members[1].Generation, Digest: pub.Digest}, claimB)
		return err
	})

	dir, clock := f.dir, f.clock
	f.stop()
	f = start(t, dir, clock)
	a, b = f.project("host-a"), f.project("host-b")
	probe = newPubProbe(t, f, a.ID())
	probe.refines(pubID, ids[0], ids, reviewpublication.Commit{AllValidated: true, ScopeOk: true, HasResult: true}, "", func() error {
		_, err := a.ReviewPlan(ctx, "commit-joint", plan, &client.Claim{PublicationID: pubID})
		return err
	})
	for _, id := range ids {
		st := probe.state(pubID, id)
		testassert.False(t, st.Status != reviewpublication.StatusPublished || !st.Approved, "post-commit state for %s = %+v", id, st)
	}

	probe.refines(pubID, ids[0], ids, reviewpublication.PrepareRetry{SameMaterial: true}, "", func() error {
		got, err := a.PreparePublication(ctx, req)
		testassert.False(t, err == nil && got.Status != "published", "published prepare retry status = %q", got.Status)

		return err
	})
	probe.refines(pubID, ids[0], ids, reviewpublication.PrepareRetry{SameMaterial: false}, api.CodeIdempotencyMismatch, func() error {
		_, err := a.PreparePublication(ctx, diffOp)
		return err
	})
	probe.refines(pubID, ids[0], ids, confirmEv(true, true, true, true, true, true, true, true), api.CodeRevisionConflict, func() error {
		_, err := a.ConfirmPublication(ctx, pubID, api.PublicationApproval{TaskID: ids[0], Revision: members[0].Revision, Generation: members[0].Generation, Digest: pub.Digest}, claimA)
		return err
	})
	probe.refines(pubID, ids[0], ids, reviewpublication.ReplayPublished{OpMatch: true, DigestMatch: true}, "", func() error {
		_, err := a.ReviewPlan(ctx, "replay-published-ok", plan, &client.Claim{PublicationID: pubID})
		return err
	})
	probe.refines(pubID, ids[0], ids, reviewpublication.ReplayPublished{OpMatch: true, DigestMatch: false}, api.CodeEvidenceIncomplete, func() error {
		_, err := a.ReviewPlan(ctx, "replay-published-tampered", tamperedPlan, &client.Claim{PublicationID: pubID})
		return err
	})
}

func TestReviewPublicationConfirmRejectsPeerDrift(t *testing.T) {
	t.Parallel()
	for _, drift := range []string{"revision", "takeover"} {
		t.Run(drift+"_blocks_fresh_confirm_and_preserves_confirmer_priority", func(t *testing.T) {
			j := prepareJointReview(t)
			ctx := t.Context()
			ids := j.plan.TaskIDs
			firstID, secondID := ids[0], ids[1]
			firstGrant, secondGrant := j.grants[firstID], j.grants[secondID]
			claimB := client.Claim{Token: secondGrant.Token, Generation: secondGrant.Claim.Generation}
			memberB := j.publication.Members[1]

			var wantCode string
			var wantEv reviewpublication.Confirm
			switch drift {
			case "revision":
				ownA := client.Claim{Token: firstGrant.Token, Generation: firstGrant.Claim.Generation}
				testassert.NoErr(t, testassert.ErrOf(j.first.PutDocument(ctx, "", firstID, api.Document{Path: "notes.md", Text: "member A changed", ExpectedRevision: firstGrant.Task.Revision}, &ownA)))

				wantCode = api.CodeRevisionConflict
				wantEv = confirmEv(true, true, true, true, true, false, true, true)
			case "takeover":
				j.fixture.clock.advance(45 * time.Second)
				testassert.NoErr(t, testassert.ErrOf(j.second.Renew(ctx, secondID, claimB)))

				j.fixture.clock.advance(46 * time.Second)
				successor := j.fixture.project("host-c")
				testassert.NoErr(t, testassert.ErrOf(successor.Takeover(ctx, "", firstID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-c", ExecutionID: "exec-successor", Owner: "codex", ExpectedGeneration: firstGrant.Claim.Generation, Decision: "explicit takeover test"})))

				wantCode = api.CodeLeaseInvalid
				wantEv = confirmEv(true, true, true, true, true, true, false, true)
			}

			probe := newPubProbe(t, j.fixture, j.first.ID())

			probe.refines(j.publication.ID, secondID, ids, confirmEv(false, true, true, true, true, true, true, true), api.CodeRevisionConflict, func() error {
				_, err := j.second.ConfirmPublication(ctx, j.publication.ID, api.PublicationApproval{TaskID: secondID, Revision: memberB.Revision, Generation: memberB.Generation, Digest: strings.Repeat("0", 64)}, claimB)
				return err
			})
			probe.refines(j.publication.ID, secondID, ids, confirmEv(true, false, true, true, true, true, true, true), api.CodeEvidenceIncomplete, func() error {
				_, err := j.second.ConfirmPublication(ctx, j.publication.ID, api.PublicationApproval{TaskID: secondID, Revision: memberB.Revision + 1, Generation: memberB.Generation, Digest: j.publication.Digest}, claimB)
				return err
			})
			probe.refines(j.publication.ID, secondID, ids, confirmEv(true, true, true, false, true, true, true, true), api.CodeHeldByOther, func() error {
				_, err := j.first.ConfirmPublication(ctx, j.publication.ID, api.PublicationApproval{TaskID: secondID, Revision: memberB.Revision, Generation: memberB.Generation, Digest: j.publication.Digest}, client.Claim{Token: firstGrant.Token, Generation: firstGrant.Claim.Generation})
				return err
			})

			probe.refines(j.publication.ID, secondID, ids, wantEv, wantCode, func() error {
				_, err := j.second.ConfirmPublication(ctx, j.publication.ID, api.PublicationApproval{TaskID: secondID, Revision: memberB.Revision, Generation: memberB.Generation, Digest: j.publication.Digest}, claimB)
				return err
			})
			stored, err := j.second.Publication(ctx, j.publication.ID)
			testassert.NoErr(t, err)
			testassert.Eq(t, len(stored.Approvals), 0, "stale publication recorded peer approval after %s drift: %+v", drift, stored.Approvals)
		})

		t.Run(drift+"_blocks_confirm_replay", func(t *testing.T) {
			j := prepareJointReview(t)
			ctx := t.Context()
			ids := j.plan.TaskIDs
			firstID, secondID := ids[0], ids[1]
			firstGrant, secondGrant := j.grants[firstID], j.grants[secondID]
			claimB := client.Claim{Token: secondGrant.Token, Generation: secondGrant.Claim.Generation}
			memberB := j.publication.Members[1]

			j.confirm(t, 1)

			var wantCode string
			var wantEv reviewpublication.Confirm
			switch drift {
			case "revision":
				ownA := client.Claim{Token: firstGrant.Token, Generation: firstGrant.Claim.Generation}
				testassert.NoErr(t, testassert.ErrOf(j.first.PutDocument(ctx, "", firstID, api.Document{Path: "notes.md", Text: "member A changed later", ExpectedRevision: firstGrant.Task.Revision}, &ownA)))

				wantCode = api.CodeRevisionConflict
				wantEv = confirmEv(true, true, true, true, true, false, true, true)
			case "takeover":
				j.fixture.clock.advance(45 * time.Second)
				testassert.NoErr(t, testassert.ErrOf(j.second.Renew(ctx, secondID, claimB)))

				j.fixture.clock.advance(46 * time.Second)
				successor := j.fixture.project("host-c")
				testassert.NoErr(t, testassert.ErrOf(successor.Takeover(ctx, "", firstID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-c", ExecutionID: "exec-successor-replay", Owner: "codex", ExpectedGeneration: firstGrant.Claim.Generation, Decision: "explicit takeover replay test"})))

				wantCode = api.CodeLeaseInvalid
				wantEv = confirmEv(true, true, true, true, true, true, false, true)
			}

			probe := newPubProbe(t, j.fixture, j.first.ID())
			probe.refines(j.publication.ID, secondID, ids, wantEv, wantCode, func() error {
				_, err := j.second.ConfirmPublication(ctx, j.publication.ID, api.PublicationApproval{TaskID: secondID, Revision: memberB.Revision, Generation: memberB.Generation, Digest: j.publication.Digest}, claimB)
				return err
			})
		})
	}
}

func TestReviewPublicationDefendsCorruptEmptyConflictAndOutOfScope(t *testing.T) {
	t.Parallel()
	t.Run("unknown_status_projects_to_other_and_refuses_all", func(t *testing.T) {
		j := prepareJointReview(t)
		ctx := t.Context()
		ids := j.plan.TaskIDs
		testassert.NoErr(t, j.fixture.srv.MutatePublication(j.first.ID(), j.publication.ID, func(pub *api.Publication) {
			pub.Status = "corrupt-status"
		}))

		probe := newPubProbe(t, j.fixture, j.first.ID())
		st := probe.state(j.publication.ID, ids[0])
		testassert.Eq(t, st.Status, reviewpublication.StatusOther, "unknown persisted status projected to %v, want StatusOther", st.Status)
		testassert.False(t, reviewpublication.Exists(st, reviewpublication.Params{}), "StatusOther reported Exists=true")

		probe.refines(j.publication.ID, ids[0], ids, reviewpublication.PrepareRetry{SameMaterial: true}, api.CodeRevisionConflict, func() error {
			_, err := j.first.PreparePublication(ctx, j.publication.PublicationPrepare)
			return err
		})
		g := j.grants[ids[0]]
		m := j.publication.Members[0]
		probe.refines(j.publication.ID, ids[0], ids, confirmEv(true, true, true, true, true, true, true, true), api.CodeRevisionConflict, func() error {
			_, err := j.first.ConfirmPublication(ctx, j.publication.ID, api.PublicationApproval{TaskID: m.TaskID, Revision: m.Revision, Generation: m.Generation, Digest: j.publication.Digest}, client.Claim{Token: g.Token, Generation: g.Claim.Generation})
			return err
		})
		probe.refines(j.publication.ID, ids[0], ids, reviewpublication.BindPrepared{OpMatch: true, DigestMatch: true, MembersMatch: true}, api.CodeRevisionConflict, func() error {
			_, err := j.first.ReviewPlan(ctx, "corrupt-publish", j.plan, &client.Claim{PublicationID: j.publication.ID})
			return err
		})
	})

	t.Run("empty_members_refused_without_vacuous_validation", func(t *testing.T) {
		j := prepareJointReview(t)
		ctx := t.Context()
		testassert.NoErr(t, j.fixture.srv.MutatePublication(j.first.ID(), j.publication.ID, func(pub *api.Publication) {
			pub.Members = nil
		}))

		_, err := j.first.ReviewPlan(ctx, "empty-members", j.plan, &client.Claim{PublicationID: j.publication.ID})
		expectCode(t, err, api.CodeEvidenceIncomplete)
		stored, err := j.first.Publication(ctx, j.publication.ID)
		testassert.False(t, err != nil || stored.Status != "prepared", "empty-members publication changed state: %+v %v", stored, err)
	})

	t.Run("nil_approvals_initializes_and_conflicting_approval_refused", func(t *testing.T) {
		j := prepareJointReview(t)
		ctx := t.Context()
		ids := j.plan.TaskIDs
		m := j.publication.Members[0]
		g := j.grants[m.TaskID]
		testassert.NoErr(t, j.fixture.srv.MutatePublication(j.first.ID(), j.publication.ID, func(pub *api.Publication) {
			pub.Approvals = nil
		}))

		probe := newPubProbe(t, j.fixture, j.first.ID())
		probe.refines(j.publication.ID, m.TaskID, ids, confirmEv(true, true, true, true, true, true, true, false), "", func() error {
			_, err := j.first.ConfirmPublication(ctx, j.publication.ID, api.PublicationApproval{TaskID: m.TaskID, Revision: m.Revision, Generation: m.Generation, Digest: j.publication.Digest}, client.Claim{Token: g.Token, Generation: g.Claim.Generation})
			return err
		})
		testassert.NoErr(t, j.fixture.srv.MutatePublication(j.first.ID(), j.publication.ID, func(pub *api.Publication) {
			a := pub.Approvals[m.TaskID]
			a.ExecutionID = "conflicting-execution"
			pub.Approvals[m.TaskID] = a
		}))

		probe.refines(j.publication.ID, m.TaskID, ids, confirmEv(true, true, true, true, true, true, true, false), api.CodeRevisionConflict, func() error {
			_, err := j.first.ConfirmPublication(ctx, j.publication.ID, api.PublicationApproval{TaskID: m.TaskID, Revision: m.Revision, Generation: m.Generation, Digest: j.publication.Digest}, client.Claim{Token: g.Token, Generation: g.Claim.Generation})
			return err
		})
		stored, err := j.first.Publication(ctx, j.publication.ID)
		testassert.False(t, err != nil || stored.Approvals[m.TaskID].ExecutionID != "conflicting-execution", "conflicting confirm overwrote stored approval: %+v %v", stored, err)
	})

	t.Run("outside_scope_claimed_card_write_refused", func(t *testing.T) {
		j := prepareJointReview(t)
		ctx := t.Context()
		j.confirm(t, 0)
		j.confirm(t, 1)
		outsiderProject := j.fixture.project("host-outsider")
		outsider := todoTask(t, outsiderProject, "pub-outsider", "20261210-joint-group")
		outGrant, err := outsiderProject.Claim(ctx, "", outsider.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-outsider", ExecutionID: "outsider-exec", Owner: "codex"})
		testassert.NoErr(t, err)

		probe := newPubProbe(t, j.fixture, j.first.ID())
		ids := j.plan.TaskIDs
		probe.refines(j.publication.ID, ids[0], ids, reviewpublication.Commit{AllValidated: true, ScopeOk: false, HasResult: false}, api.CodeEvidenceIncomplete, func() error {
			return j.fixture.srv.ReviewWriteOutOfScope(j.first.ID(), "out-of-scope", j.publication.ID, "review-plan", j.plan, ids, outsider.TaskID)
		})
		afterOutsider, err := outsiderProject.Show(ctx, outsider.TaskID)
		testassert.False(t, err != nil || afterOutsider.Revision != outGrant.Task.Revision, "out-of-scope write mutated outsider card: %+v %v", afterOutsider, err)

		stored, err := j.first.Publication(ctx, j.publication.ID)
		testassert.False(t, err != nil || stored.Status != "prepared", "out-of-scope write mutated publication status: %+v %v", stored, err)
	})

	t.Run("member_set_mismatch_refused_by_bind_prepared", func(t *testing.T) {
		j := prepareJointReview(t)
		ctx := t.Context()
		j.confirm(t, 0)
		j.confirm(t, 1)
		outsiderProject := j.fixture.project("host-c")
		extra := todoTask(t, outsiderProject, "pub-extra", "20261210-joint-group")
		testassert.NoErr(t, testassert.ErrOf(outsiderProject.Claim(ctx, "", extra.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-c", ExecutionID: "extra-exec", Owner: "codex"})))

		expanded := j.plan
		expanded.TaskIDs = append(slices.Clone(j.plan.TaskIDs), extra.TaskID)
		expanded.Batches = []board.ReviewPlanBatch{{BatchID: "joint-batch", TaskIDs: expanded.TaskIDs, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: publication fixture", "Security": "N/A: repository policy"}}}

		payload, err := json.Marshal(expanded)
		testassert.NoErr(t, err)

		pub, err := j.first.PreparePublication(ctx, api.PublicationPrepare{ID: "mismatch-members", Operation: "review-plan", Payload: payload, Members: j.publication.Members})
		testassert.NoErr(t, err)

		probe := newPubProbe(t, j.fixture, j.first.ID())
		probe.refines(pub.ID, j.plan.TaskIDs[0], j.plan.TaskIDs, reviewpublication.BindPrepared{OpMatch: true, DigestMatch: true, MembersMatch: false}, api.CodeEvidenceIncomplete, func() error {
			_, err := j.first.ReviewPlan(ctx, "expanded-plan", expanded, &client.Claim{PublicationID: pub.ID})
			return err
		})
	})

	t.Run("paged_roster_refines_prepare_and_roster_ok", func(t *testing.T) {
		j := prepareJointReview(t)
		ctx := t.Context()
		ids := j.plan.TaskIDs
		in := j.publication.PublicationPrepare
		in.ID = "paged-kernel-pub"
		digest, err := api.PublicationRosterDigest(in)
		testassert.NoErr(t, err)

		binding := api.PublicationRosterBinding{Digest: digest, Count: 1}
		part := api.PublicationRosterPart{PublicationRosterBinding: binding, Members: in.Members}
		pagedReq := in
		pagedReq.Members = nil
		pagedReq.Roster = &binding
		probe := newPubProbe(t, j.fixture, j.first.ID())

		probe.refines(in.ID, ids[0], ids, reviewpublication.Prepare{Valid: true, RosterOk: false, MembersValid: true, MembersRevMatch: true, MembersStanding: true}, api.CodeRosterIncomplete, func() error {
			_, err := j.first.PreparePublication(ctx, pagedReq)
			return err
		})

		rawPart, err := json.Marshal(part)
		testassert.NoErr(t, err)

		httpReq := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/projects/"+j.first.ID()+"/publications/"+in.ID+"/roster-parts", bytes.NewReader(rawPart))
		httpReq.Header.Set(api.HeaderProtocol, "8")
		httpReq.Header.Set(api.HeaderClientID, "host-a")
		httpReq.Header.Set(api.HeaderIdempotencyKey, client.NewKey())
		rw := httptest.NewRecorder()
		j.fixture.http.Config.Handler.ServeHTTP(rw, httpReq)
		testassert.Eq(t, rw.Code, http.StatusOK, "upload roster part: status %d, body %s", rw.Code, rw.Body.String())

		badOp := pagedReq
		badOp.Operation = "review-close:wrong"
		probe.refines(in.ID, ids[0], ids, reviewpublication.Prepare{Valid: true, RosterOk: false, MembersValid: true, MembersRevMatch: true, MembersStanding: true}, api.CodeEvidenceIncomplete, func() error {
			_, err := j.first.PreparePublication(ctx, badOp)
			return err
		})

		probe.refines(in.ID, ids[0], ids, reviewpublication.Prepare{Valid: true, RosterOk: true, MembersValid: true, MembersRevMatch: true, MembersStanding: true}, "", func() error {
			_, err := j.first.PreparePublication(ctx, pagedReq)
			return err
		})
	})
}

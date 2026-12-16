package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
	"github.com/dualface/kander/v2/internal/statemachine/servergrouplease"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestCoordinatorReviewDigestBindsRevisionsAndGenerations(t *testing.T) {
	t.Parallel()
	w := newCoordWorld(t)
	before := w.revisions()
	proof := w.proof()
	basis := slices.Clone(proof.CoordinatorBasis)
	var digest atomic.Value
	proxy := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		r.Header.Set(api.HeaderCoordinatorBasis, digest.Load().(string))
		w.f.http.Config.Handler.ServeHTTP(rw, r)
	}))
	defer proxy.Close()
	c, err := client.New(proxy.URL, "coordinator")
	testassert.NoErr(t, err)

	p := c.Project(w.coordinator.ID())
	plan := w.plan("digest-plan", notApplicable(), "N/A", "N/A")
	check := func(members api.CoordinatorBasis, key string) error {
		current, err := api.CoordinatorRosterDigest(members)
		testassert.NoErr(t, err)

		digest.Store(current)
		_, err = p.ReviewPlan(t.Context(), key, plan, proof)
		return err
	}
	basis[0].Revision++
	expectCode(t, check(basis, "wrong-rev"), api.CodeRevisionConflict)
	basis[0].Revision--
	basis[1].Generation++
	expectCode(t, check(basis, "wrong-gen"), api.CodeRevisionConflict)
	basis[1].Generation--
	expectCode(t, check(basis[:1], "missing"), api.CodeRevisionConflict)
	testassert.DeepEq(t, before, w.revisions(), "a stale basis changed the cards")

	slices.Reverse(basis)
	testassert.NoErr(t, check(basis, "digest"))

	for id, rev := range before {
		testassert.Eq(t, w.show(id).Revision, rev+1, "plan was not published once on %s", id)
	}
}

func TestJointPublicationRosterPersistsAndBindsMaterial(t *testing.T) {
	t.Parallel()
	j := prepareJointReview(t)
	in := j.publication.PublicationPrepare
	in.ID = "paged-joint"
	digest, err := api.PublicationRosterDigest(in)
	testassert.NoErr(t, err)

	binding := api.PublicationRosterBinding{Digest: digest, Count: 1}
	part := api.PublicationRosterPart{PublicationRosterBinding: binding, Members: in.Members}
	in.Members = nil
	in.Roster = &binding
	post := func(part api.PublicationRosterPart, protocol int) (int, string) {
		b, err := json.Marshal(part)
		testassert.NoErr(t, err)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/projects/"+j.first.ID()+"/publications/"+in.ID+"/roster-parts", bytes.NewReader(b))
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(protocol))
		req.Header.Set(api.HeaderClientID, "host-a")
		req.Header.Set(api.HeaderIdempotencyKey, client.NewKey())
		rw := httptest.NewRecorder()
		j.fixture.http.Config.Handler.ServeHTTP(rw, req)
		var refusal api.Error
		if rw.Code >= 400 {
			testassert.NoErr(t, json.Unmarshal(rw.Body.Bytes(), &refusal))
		}
		return rw.Code, refusal.Code
	}
	if _, code := post(part, 7); code != api.CodeProtocolIncompatible {
		t.Fatalf("old protocol: %q", code)
	}
	_, err = j.first.PreparePublication(t.Context(), in)
	expectCode(t, err, api.CodeRosterIncomplete)
	for range 2 {
		if status, code := post(part, 8); status != 200 {
			t.Fatalf("append/replay: %d %s", status, code)
		}
	}
	changed := part
	changed.Members = slices.Clone(part.Members)
	changed.Members[0].Revision++
	if _, code := post(changed, 8); code != api.CodeIdempotencyMismatch {
		t.Fatalf("different part: %q", code)
	}
	_, err = j.second.PreparePublication(t.Context(), in)
	expectCode(t, err, api.CodeRosterIncomplete)
	forged := in
	forged.Operation = "review-close"
	_, err = j.first.PreparePublication(t.Context(), forged)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	_, err = j.first.Publication(t.Context(), in.ID)
	expectCode(t, err, api.CodeNotFound)
	dir, clock := j.fixture.dir, j.fixture.clock
	j.fixture.stop()
	j.fixture = start(t, dir, clock)
	j.first, j.second = j.fixture.project("host-a"), j.fixture.project("host-b")
	value, err := j.first.PreparePublication(t.Context(), in)
	testassert.False(t, err != nil || value.Roster != nil || !slices.Equal(value.Members, part.Members) || len(value.Approvals) != 0, "prepare: id=%s approvals=%d err=%v", value.ID, len(value.Approvals), err)

	j.publication = value
	j.confirm(t, 0)
	j.confirm(t, 1)
	proof := &client.Claim{PublicationID: value.ID}
	testassert.NoErr(t, testassert.ErrOf(j.first.ReviewPlan(t.Context(), "publish-paged", j.plan, proof)))

	v, err := j.first.Publication(t.Context(), in.ID)
	testassert.False(t, err != nil || v.Status != "published" || len(v.Approvals) != 2, "final publication: %s %v", v.Status, err)
}

func readPlan(t *testing.T, p *client.Project, id string) board.ReviewPlan {
	t.Helper()
	raw, err := p.ReviewResource(t.Context(), "plans", id)
	testassert.NoErr(t, err)

	var plan board.ReviewPlan
	testassert.NoErr(t, json.Unmarshal(raw, &plan))

	return plan
}

func TestAddMembersNeedsTheConfirmationOfTheNewHolder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	hostA, hostB, coordinator := f.project("host-a"), f.project("host-b"), f.project("coordinator")
	first := todoTask(t, hostA, "add-first", "20261118-add-group")
	second := todoTask(t, hostB, "add-second", "20261118-add-group")
	grantA, err := claim(t, hostA, first.TaskID, "host-a")
	testassert.NoErr(t, err)

	grantB, err := claim(t, hostB, second.TaskID, "host-b")
	testassert.NoErr(t, err)

	plan := board.ReviewPlan{Schema: 1, PlanID: "add-plan", Author: "coordinator", Basis: "one member first", CWD: "project:" + hostA.ID(), ReportLanguage: "en", TaskIDs: []string{first.TaskID}, Batches: []board.ReviewPlanBatch{{BatchID: "add-batch", TaskIDs: []string{first.TaskID}, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: add_members fixture", "Security": "N/A: repository policy"}}}}
	payload, err := json.Marshal(plan)
	testassert.NoErr(t, err)

	created, err := coordinator.PreparePublication(t.Context(), api.PublicationPrepare{ID: "add-plan-material", Operation: "review-plan", Payload: payload, Members: []api.PublicationMember{{TaskID: first.TaskID, Revision: grantA.Task.Revision, Generation: grantA.Claim.Generation}}})
	testassert.NoErr(t, err)

	holderA := client.Claim{Token: grantA.Token, Generation: grantA.Claim.Generation}
	holderB := client.Claim{Token: grantB.Token, Generation: grantB.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(hostA.ConfirmPublication(t.Context(), created.ID, api.PublicationApproval{TaskID: first.TaskID, Revision: grantA.Task.Revision, Generation: grantA.Claim.Generation, Digest: created.Digest}, holderA)))
	testassert.NoErr(t, testassert.ErrOf(coordinator.ReviewPlan(t.Context(), "add-plan", plan, &client.Claim{PublicationID: created.ID})))

	stored := readPlan(t, coordinator, plan.PlanID)

	request := board.ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: stored.Revision, AddMembers: []string{second.TaskID}, Author: "coordinator", Basis: "the second card started"}
	body, err := json.Marshal(request)
	testassert.NoErr(t, err)

	members := func(ids ...string) []api.PublicationMember {
		var out []api.PublicationMember
		for _, id := range ids {
			current, err := coordinator.Show(t.Context(), id)
			testassert.NoErr(t, err)

			generation := grantA.Claim.Generation
			if id == second.TaskID {
				generation = grantB.Claim.Generation
			}
			out = append(out, api.PublicationMember{TaskID: id, Revision: current.Revision, Generation: generation})
		}
		return out
	}
	confirm := func(p *client.Project, publication api.Publication, id string, proof client.Claim) {
		t.Helper()
		for _, m := range publication.Members {
			if m.TaskID == id {
				testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(t.Context(), publication.ID, api.PublicationApproval{TaskID: id, Revision: m.Revision, Generation: m.Generation, Digest: publication.Digest}, proof)))

				return
			}
		}
		t.Fatalf("publication does not name %s", id)
	}
	unchanged := func() {
		t.Helper()
		if got := readPlan(t, coordinator, plan.PlanID); got.Revision != stored.Revision || !slices.Equal(got.TaskIDs, stored.TaskIDs) {
			t.Fatalf("the plan changed: %+v", got)
		}
	}

	narrow, err := coordinator.PreparePublication(t.Context(), api.PublicationPrepare{ID: "add-narrow", Operation: "review-extend-plan", Payload: body, Members: members(first.TaskID)})
	testassert.NoErr(t, err)

	confirm(hostA, narrow, first.TaskID, holderA)
	_, err = coordinator.ReviewAction(t.Context(), "add-narrow", "extend-plan", request, &client.Claim{PublicationID: narrow.ID})
	expectCode(t, err, api.CodeEvidenceIncomplete)
	unchanged()

	joint, err := coordinator.PreparePublication(t.Context(), api.PublicationPrepare{ID: "add-joint", Operation: "review-extend-plan", Payload: body, Members: members(first.TaskID, second.TaskID)})
	testassert.NoErr(t, err)

	proof := &client.Claim{PublicationID: joint.ID}
	_, err = coordinator.ReviewAction(t.Context(), "add-unconfirmed", "extend-plan", request, proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	confirm(hostA, joint, first.TaskID, holderA)
	_, err = coordinator.ReviewAction(t.Context(), "add-old-holder", "extend-plan", request, proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	unchanged()

	confirm(hostB, joint, second.TaskID, holderB)
	testassert.NoErr(t, testassert.ErrOf(coordinator.ReviewAction(t.Context(), "add-confirmed", "extend-plan", request, proof)), "the confirmed addition was refused")

	got := readPlan(t, coordinator, plan.PlanID)
	testassert.False(t, got.Revision != stored.Revision+1 || !slices.Equal(got.TaskIDs, []string{first.TaskID, second.TaskID}), "plan: %+v", got)

	again, err := coordinator.ReviewAction(t.Context(), "add-retry", "extend-plan", request, proof)
	testassert.NoErr(t, err, "the retry of a published addition was refused")
	testassert.Eq(t, readPlan(t, coordinator, plan.PlanID).Revision, got.Revision, "the retry changed the plan: %s", again)
}

func TestReviewPlanUsesIndependentProofsAndStableProjectIdentity(t *testing.T) {
	t.Parallel()
	fixture := newFixture(t)
	project := fixture.project("host-a")
	first := todoTask(t, project, "review-first", "20261112-joint-group")
	second := todoTask(t, project, "review-second", "20261112-joint-group")
	one, err := project.Claim(t.Context(), "", first.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-first", Owner: "codex"})
	testassert.NoErr(t, err)

	two, err := project.Claim(t.Context(), "", second.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-second", Owner: "codex"})
	testassert.NoErr(t, err)

	requirements := map[string]string{"PMQA": "N/A: authority test", "Security": "N/A: repository policy"}
	plan := board.ReviewPlan{Schema: 1, PlanID: "proof-plan", Author: "codex", Basis: "test service identity and per-card authority", CWD: "/clone-a/repo", ReportLanguage: "en", TaskIDs: []string{first.TaskID, second.TaskID}, Batches: []board.ReviewPlanBatch{{BatchID: "proof-batch", TaskIDs: []string{first.TaskID, second.TaskID}, Base: "N/A", TargetCommit: "N/A", Requirements: requirements}}}
	_, err = project.ReviewPlan(t.Context(), "single-proof", plan, &client.Claim{Token: one.Token, Generation: one.Claim.Generation})
	expectCode(t, err, api.CodeHeldByOther)
	proofs := &client.Claim{Members: map[string]api.ClaimProof{first.TaskID: {Token: one.Token, Generation: one.Claim.Generation}, second.TaskID: {Token: two.Token, Generation: two.Claim.Generation}}}

	_, err = project.ReviewPlan(t.Context(), "both-proofs", plan, proofs)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	canonical := plan
	canonical.CWD = "project:" + project.ID()
	payload, err := json.Marshal(canonical)
	testassert.NoErr(t, err)

	prepared, err := project.PreparePublication(t.Context(), api.PublicationPrepare{ID: "proof-publication", Operation: "review-plan", Payload: payload, Members: []api.PublicationMember{{TaskID: first.TaskID, Revision: one.Task.Revision, Generation: one.Claim.Generation}, {TaskID: second.TaskID, Revision: two.Task.Revision, Generation: two.Claim.Generation}}})
	testassert.NoErr(t, err)

	for i, member := range prepared.Members {
		proof := proofs.Members[member.TaskID]
		testassert.NoErr(t, testassert.ErrOf(project.ConfirmPublication(t.Context(), prepared.ID, api.PublicationApproval{TaskID: member.TaskID, Revision: member.Revision, Generation: member.Generation, Digest: prepared.Digest}, client.Claim{Token: proof.Token, Generation: proof.Generation})))

		if i == 0 {
			_, err := project.ReviewPlan(t.Context(), "partial-confirmation", plan, &client.Claim{PublicationID: prepared.ID})
			expectCode(t, err, api.CodeEvidenceIncomplete)
			current, err := project.Show(t.Context(), first.TaskID)
			testassert.False(t, err != nil || current.Revision != one.Task.Revision, "partial confirmation published a card: %+v %v", current, err)
		}
	}
	testassert.NoErr(t, testassert.ErrOf(project.ReviewPlan(t.Context(), "confirmed-plan", plan, &client.Claim{PublicationID: prepared.ID})))

	published, err := project.Publication(t.Context(), prepared.ID)
	testassert.False(t, err != nil || published.Status != "published" || len(published.Result) == 0, "publication receipt was not committed: %+v %v", published, err)

	raw, err := project.ReviewResource(t.Context(), "plans", plan.PlanID)
	testassert.NoErr(t, err)

	var stored board.ReviewPlan
	testassert.NoErr(t, json.Unmarshal(raw, &stored))
	testassert.Eq(t, stored.CWD, "project:"+project.ID(), "plan identity depends on client CWD: %s", stored.CWD)

	plan.CWD = "/clone-b/another-path"
	testassert.NoErr(t, testassert.ErrOf(project.ReviewPlan(t.Context(), "other-clone", plan, &client.Claim{PublicationID: prepared.ID})))

	proofs.Members[second.TaskID] = api.ClaimProof{Token: one.Token, Generation: one.Claim.Generation}
	_, err = project.ReviewAction(t.Context(), "bad-extension", "extend-plan", board.ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: stored.Revision, Seal: true, Author: "codex", Basis: "seal test"}, proofs)
	expectCode(t, err, api.CodeHeldByOther)
}

func TestCoordinatorReviewWriteLeavesTheLeaseAndTheClaimsToTheirKernels(t *testing.T) {
	t.Parallel()
	w := newCoordWorld(t)
	lease := leaseProbe{t: t, f: w.f, p: w.coordinator, group: coordGroup}
	members := [2]memberProbe{{t: t, f: w.f, p: w.hosts[0], task: w.tasks[0]}, {t: t, f: w.f, p: w.hosts[1], task: w.tasks[1]}}
	writes := 0
	write := func(proof *client.Claim) func() error {
		return func() error {
			writes++
			return w.writePlan(w.plan("kernel-plan", notApplicable(), "N/A", "N/A"), "kernel-"+strconv.Itoa(writes), proof)
		}
	}

	around := func(fn func()) {
		t.Helper()
		var before [2]serverclaim.State
		var base [2]uint64
		for i := range members {
			before[i], base[i] = members[i].state(nil)
		}
		fn()
		for i := range members {
			after, _ := members[i].state(&base[i])
			want, ok := serverclaim.Step(before[i], serverclaim.Standing{G: before[i].Gen}, serverclaim.Params{MaxGen: uint32(before[i].Gen + 1)})
			testassert.False(t, !ok || after != want || after != before[i], "member %d claim: before %+v, after %+v, standing step %+v (accepted %v)", i, before[i], after, want, ok)
		}
	}
	held := servergrouplease.Require{Hdr: true, G: 1, Tg: 1}
	old := w.proof()

	around(func() { lease.stays(held, "", write(w.proof())) })

	stale := w.proof()
	stale.CoordinatorBasis[0].Revision--
	around(func() { lease.stays(held, api.CodeRevisionConflict, write(stale)) })
	missing := w.proof(w.tasks[0])
	around(func() { lease.stays(held, api.CodeEvidenceIncomplete, write(missing)) })

	forged := w.proof()
	forged.Token = strings.Repeat("f", 64)
	around(func() {
		lease.refines(servergrouplease.Require{Hdr: true, G: 1, Tg: 2}, api.CodeHeldByOther, write(forged))
	})

	w.f.clock.advance(91 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(w.f.project("host-c").Takeover(t.Context(), "", w.tasks[0], api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-c", ExecutionID: "successor", Owner: "codex", Decision: "explicit takeover fixture", ExpectedGeneration: w.grants[0].Claim.Generation})))

	now, _ := members[0].state(nil)
	if _, ok := serverclaim.Step(now, serverclaim.Standing{G: now.Gen - 1}, serverclaim.Params{MaxGen: uint32(now.Gen + 1)}); ok {
		t.Fatalf("the claim kernel gives the replaced generation a standing: %+v", now)
	}
	replaced := w.proof()
	replaced.CoordinatorBasis[0].Generation = w.grants[0].Claim.Generation
	around(func() { lease.stays(held, api.CodeLeaseInvalid, write(replaced)) })

	w.takeOverLease()
	around(func() {
		lease.refines(servergrouplease.Require{Hdr: true, G: 3, Tg: 3}, api.CodeTakenOver, write(old))
	})
}

func TestHolderAppendsACorrectionRecordUnderAnAcceptedSyncRound(t *testing.T) {
	h := newReviewedHolder(t, "correction-record")
	root, err := h.f.srv.BoardRoot(h.holder.ID())
	testassert.NoErr(t, err)

	var run board.ReviewRun
	testassert.NoErr(t, board.WithReadOnlySnapshot(root, func(r *board.ReadTx) error {
		var e error
		run, e = r.ReadReviewRun(h.evidence.RunID)
		return e
	}))

	record := func(recordID, previous, fix string, a *board.ExecutionAuthorization) board.ReviewDisposition {
		return board.ReviewDisposition{RecordID: recordID, PreviousRecordID: previous, RunID: run.RunID, BatchID: run.BatchID, FindingID: h.evidence.FindingID, TaskID: h.task, Author: "claude", ReportHash: run.Hashes["report.md"], Original: "needs a fix", Status: "fixed", Basis: "fixture fix", FixCommit: fix, Verification: "fixture verification", Authorization: a}
	}
	submit := func(key string, d board.ReviewDisposition) error {
		card, err := h.holder.Show(t.Context(), h.task)
		testassert.NoErr(t, err)

		_, err = h.holder.ReviewAction(t.Context(), key, "disposition", server.ReviewDispositionSubmission{Disposition: d, ExpectedRevision: card.Revision}, &h.proof)
		return err
	}
	before, after := strings.Repeat("c", 40), strings.Repeat("d", 40)
	testassert.NoErr(t, submit("fix", record("fix", "", before, nil)), "the first record")

	card, err := h.holder.Show(t.Context(), h.task)
	testassert.NoErr(t, err)

	h.card = card
	input := h.input("correction-round")
	testassert.NoErr(t, h.prepare("prepare-correction", input))

	prepared, err := h.holder.Dispatch(t.Context(), h.task, input.ID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(h.holder.Move(t.Context(), "accept-correction", h.task, api.Move{State: "working", Authorization: prepared.Authorization}, &h.proof)))
	testassert.Err(t, submit("refused", record("fix-rebased", "fix", after, nil)), "the service took a correction record without the round authorization")
	testassert.NoErr(t, submit("correction", record("fix-rebased", "fix", after, &prepared.Authorization)), "the accepted sync round refused its correction record")

	var v board.ReviewBatchView
	testassert.NoErr(t, board.WithReadOnlySnapshot(root, func(r *board.ReadTx) error {
		var e error
		v, e = r.ReadReviewBatchView(run.BatchID)
		return e
	}))

	var fixCommit string
	for _, d := range v.Runs[0].Records {
		if d.RecordID == "fix-rebased" {
			fixCommit = d.FixCommit
		}
	}
	testassert.False(t, len(v.Runs[0].Records) != 2 || fixCommit != after, "the service did not keep both records: %+v", v.Runs[0].Records)
}

func TestReviewWriterContinuesAfterAuditedMemberExclusion(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	first := todoTask(t, a, "excluded-runtime-first", "20261112-runtime-group")
	second := todoTask(t, b, "excluded-runtime-second", "20261112-runtime-group")
	one, err := claim(t, a, first.TaskID, "host-a")
	testassert.NoErr(t, err)

	two, err := claim(t, b, second.TaskID, "host-b")
	testassert.NoErr(t, err)

	secret := strings.Repeat("a", 64)
	request := api.ReviewPrepare{Input: board.ReviewInput{RunID: "excluded-runtime-run", BatchID: "excluded-runtime-batch", TaskIDs: []string{first.TaskID, second.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", CWD: "project:" + a.ID(), Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), ReportLanguage: "en"}, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}, Originals: map[string][]byte{"task-context.md": []byte("frozen tasks"), "review-context.md": []byte("context")}, Version: "test", WriterHash: board.ReviewDigest([]byte(secret))}
	payload, _ := json.Marshal(request)
	publication, err := a.PreparePublication(t.Context(), api.PublicationPrepare{ID: "prepare-excluded-runtime", Operation: "review-prepare", Payload: payload, Members: []api.PublicationMember{{TaskID: first.TaskID, Revision: one.Task.Revision, Generation: one.Claim.Generation}, {TaskID: second.TaskID, Revision: two.Task.Revision, Generation: two.Claim.Generation}}})
	testassert.NoErr(t, err)

	for i, member := range publication.Members {
		grant, p := one, a
		if i == 1 {
			grant, p = two, b
		}
		testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(t.Context(), publication.ID, api.PublicationApproval{TaskID: member.TaskID, Digest: publication.Digest, Revision: member.Revision, Generation: member.Generation}, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})))
	}
	raw, err := a.ReviewRuntime(t.Context(), "prepare-excluded", request.Input.RunID, "prepare", request, &client.Claim{PublicationID: publication.ID, ReviewWriter: secret})
	testassert.NoErr(t, err)

	var preparation board.ReviewPreparation
	testassert.NoErr(t, json.Unmarshal(raw, &preparation))

	removed, err := b.Move(t.Context(), "exclude-member", second.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "work no longer required", Decision: "explicit fixture withdrawal"}, &client.Claim{Token: two.Token, Generation: two.Claim.Generation})
	testassert.NoErr(t, err)

	proof := client.Claim{Token: one.Token, Generation: one.Claim.Generation, ReviewWriter: secret}
	testassert.NoErr(t, testassert.ErrOf(a.ReviewRuntime(t.Context(), "finalize-excluded", request.Input.RunID, "finalize", runtimeFinalization(preparation.Run), &proof)))
	testassert.NoErr(t, testassert.ErrOf(a.ReviewRuntime(t.Context(), "publish-excluded", request.Input.RunID, "publish", map[string]string{}, &proof)))

	retained, err := b.Show(t.Context(), second.TaskID)
	testassert.False(t, err != nil || retained.Revision != removed.Revision, "publication rewrote an excluded member: %+v %v", retained, err)

	current, err := a.Show(t.Context(), first.TaskID)
	testassert.NoErr(t, err)

	indexes, err := board.ParseReviewIndexes(current.Text)
	testassert.False(t, err != nil || len(indexes) != 1, "remaining member lost publication: %+v %v", indexes, err)
}

func TestReviewPlanBatchIDConflictNamesItsHolder(t *testing.T) {
	english(t)
	project := newFixture(t).project("host-a")
	first := todoTask(t, project, "plan-conflict-first")
	second := todoTask(t, project, "plan-conflict-second")
	grant := func(id, execution string) client.Claim {
		g, err := project.Claim(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: execution, Owner: "codex"})
		testassert.NoErr(t, err)

		return client.Claim{Token: g.Token, Generation: g.Claim.Generation}
	}
	firstProof, secondProof := grant(first.TaskID, "exec-first"), grant(second.TaskID, "exec-second")
	requirements := map[string]string{"PMQA": "N/A: conflict fixture", "Security": "N/A: repository policy"}
	plan := func(planID, task string) board.ReviewPlan {
		return board.ReviewPlan{Schema: 1, PlanID: planID, Author: "coordinator", Basis: "conflict fixture", CWD: "project:" + project.ID(), ReportLanguage: "en", TaskIDs: []string{task}, Batches: []board.ReviewPlanBatch{{BatchID: "shared-batch", TaskIDs: []string{task}, Base: "N/A", TargetCommit: "N/A", Requirements: requirements}}}
	}
	testassert.NoErr(t, testassert.ErrOf(project.ReviewPlan(t.Context(), "plan-first", plan("plan-first", first.TaskID), &firstProof)))

	_, err := project.ReviewPlan(t.Context(), "plan-second", plan("plan-second", second.TaskID), &secondProof)
	refusal(t, err, api.CodeBoardRejected, http.StatusUnprocessableEntity, "board.review_evidence_invalid", "existing batch/plan mismatch", "batch shared-batch", "plan plan-first (members: "+first.TaskID+")", "differs from it in: task_ids")
}

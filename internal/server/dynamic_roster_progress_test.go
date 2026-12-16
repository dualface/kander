package server_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func replaceSpecGroup(text, nextGroup string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "- "+board.FieldTaskGroup+":") {
			if nextGroup == "" {
				lines[i] = "- " + board.FieldTaskGroup + ":"
			} else {
				lines[i] = "- " + board.FieldTaskGroup + ": " + nextGroup
			}
			return strings.Join(lines, "\n")
		}
	}
	return text
}

func seedOffPlanReviewRun(t *testing.T, f *fixture, projectID, group, runID, batchID string, taskIDs ...string) {
	t.Helper()
	root, err := f.srv.BoardRoot(projectID)
	testassert.NoErr(t, err)

	origTask := []byte("task snapshot\n")
	origReview := []byte("review snapshot\n")
	in := board.ReviewInput{
		FindingsSchema: 1,
		TaskGroup:      group,
		RunID:          runID,
		BatchID:        batchID,
		TaskIDs:        taskIDs,
		Role:           "PMQA",
		Reviewer:       "codex",
		Model:          "gpt-5.4",
		Effort:         "high",
		CWD:            "project:" + projectID,
		Base:           coordBase,
		Commit:         coordTarget,
		ReportLanguage: "en",
		InputHashes:    map[string]string{"task-context.md": board.ReviewDigest(origTask), "review-context.md": board.ReviewDigest(origReview)},
	}
	originals := map[string][]byte{"task-context.md": origTask, "review-context.md": origReview}

	st, err := board.OpenStore(root)
	testassert.NoErr(t, err)

	defer st.Close()
	if err := st.Write(t.Context(), func(tx *board.Tx) error {
		_, _, err := tx.PrepareReviewRunFull(in, map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}, nil, nil, originals, "test")
		return err
	}); err != nil {
		t.Fatalf("PrepareReviewRun(%s): %v", runID, err)
	}
}

func jointCloseNABatch(t *testing.T, p *client.Project, pubID, batchID, cwd, target string, holders map[string]client.Claim) {
	t.Helper()
	ctx := t.Context()
	raw, err := p.ReviewBatchView(ctx, batchID)
	testassert.NoErr(t, err)

	var view board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(raw, &view))

	req := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{}}

	edges, _, err := board.ReviewClosureEdges(view, req)
	testassert.NoErr(t, err)

	body := map[string]any{"request": req, "evidence": board.ReviewGitEvidence{CWD: cwd, Head: target, NotApplicable: "N/A: no delivery batch", VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}}

	if target != "N/A" {
		body["evidence"] = board.ReviewGitEvidence{CWD: cwd, Head: target, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	}
	payload, err := json.Marshal(body)
	testassert.NoErr(t, err)

	var members []api.PublicationMember
	for _, id := range view.Batch.TaskIDs {
		card, err := p.Show(ctx, id)
		testassert.NoErr(t, err)

		members = append(members, api.PublicationMember{TaskID: id, Revision: card.Revision, Generation: holders[id].Generation})
	}
	pub, err := p.PreparePublication(ctx, api.PublicationPrepare{ID: pubID, Operation: "review-close:" + batchID, Payload: payload, Members: members})
	testassert.NoErr(t, err)

	for _, m := range members {
		testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{TaskID: m.TaskID, Revision: m.Revision, Generation: m.Generation, Digest: pub.Digest}, holders[m.TaskID])))
	}
	if _, err := p.ReviewClose(ctx, pubID+"-commit", body, &client.Claim{PublicationID: pub.ID}); err != nil {
		t.Fatalf("ReviewClose(%s): %v", batchID, err)
	}
}

func TestServerStrayClosurePathsABC(t *testing.T) {
	t.Parallel()
	t.Run("pathA_and_pathC_over_http", func(t *testing.T) {
		const group = "20261211-srv-pathac"
		f := newFixture(t)
		hostA, hostB := f.project("host-a"), f.project("host-b")
		ctx := t.Context()

		a := todoTask(t, hostA, "srv-ac-a", group)
		b := todoTask(t, hostB, "srv-ac-b", group)
		grantA, err := claim(t, hostA, a.TaskID, "host-a")
		testassert.NoErr(t, err)

		grantB, err := claim(t, hostB, b.TaskID, "host-b")
		testassert.NoErr(t, err)

		proofA := client.Claim{Token: grantA.Token, Generation: grantA.Claim.Generation}
		proofB := client.Claim{Token: grantB.Token, Generation: grantB.Claim.Generation}

		seedOffPlanReviewRun(t, f, hostB.ID(), group, "srv-stray-run", "srv-stray-batch", b.TaskID)

		planA := board.ReviewPlan{
			Schema: 1, PlanID: "srv-plan-a-only", Sealed: false, Author: "host-a", Basis: "omit B with stray run",
			CWD: "project:" + hostA.ID(), ReportLanguage: "en", TaskIDs: []string{a.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "srv-batch-a", TaskIDs: []string{a.TaskID}, Base: coordBase, TargetCommit: coordTarget, Requirements: notApplicable()}},
		}
		_, err = hostA.ReviewPlan(ctx, "srv-patha-refuse", planA, &proofA)
		refusal := apiError(t, err)
		testassert.False(t, refusal.Code != api.CodeBoardRejected || !strings.Contains(refusal.Message, "srv-stray-batch") || !strings.Contains(refusal.Message, b.TaskID), "expected Path A refusal naming batch and B, got %+v", refusal)

		bBefore, err := hostB.Show(ctx, b.TaskID)
		testassert.NoErr(t, err)

		_, err = hostB.PutDocument(ctx, "srv-pathc-run", b.TaskID, api.Document{Path: "spec.md", Text: replaceSpecGroup(bBefore.Text, "20261211-srv-other"), ExpectedRevision: bBefore.Revision, ContractDecision: "user-decision-pathc"}, &proofB)

		expectCode(t, err, api.CodeBoardRejected)
		bAfter, err := hostB.Show(ctx, b.TaskID)
		testassert.False(t, err != nil || bAfter.Revision != bBefore.Revision || board.TaskGroupFrom(bAfter.Text) != group, "refused Path C regroup mutated B: %+v %v", bAfter, err)
	})

	t.Run("pathB_drop_batches_reopen_sealed_refused_over_http", func(t *testing.T) {
		const group = "20261211-srv-pathb"
		f := newFixture(t)
		hostA, hostB := f.project("host-a"), f.project("host-b")
		ctx := t.Context()

		a := todoTask(t, hostA, "srv-b-a", group)
		grantA, err := claim(t, hostA, a.TaskID, "host-a")
		testassert.NoErr(t, err)

		proofA := client.Claim{Token: grantA.Token, Generation: grantA.Claim.Generation}

		nextTarget := strings.Repeat("d", 40)
		plan := board.ReviewPlan{
			Schema: 1, PlanID: "srv-plan-b-sealed", Sealed: true, Author: "host-a", Basis: "two-batch sealed plan",
			CWD: "project:" + hostA.ID(), ReportLanguage: "en", TaskIDs: []string{a.TaskID},
			Batches: []board.ReviewPlanBatch{
				{BatchID: "srv-b-1", TaskIDs: []string{a.TaskID}, Base: coordBase, TargetCommit: coordTarget, Requirements: notApplicable()},
				{BatchID: "srv-b-2", PreviousBatchID: "srv-b-1", TaskIDs: []string{a.TaskID}, Base: coordTarget, TargetCommit: nextTarget, Requirements: notApplicable()},
			},
		}
		testassert.NoErr(t, testassert.ErrOf(hostA.ReviewPlan(ctx, "srv-b-create", plan, &proofA)))

		aBefore, err := hostA.Show(ctx, a.TaskID)
		testassert.NoErr(t, err)

		_, err = hostA.PutDocument(ctx, "srv-pathc-plan", a.TaskID, api.Document{Path: "spec.md", Text: replaceSpecGroup(aBefore.Text, ""), ExpectedRevision: aBefore.Revision, ContractDecision: "user-decision-pathc-plan"}, &proofA)

		expectCode(t, err, api.CodeBoardRejected)

		b := todoTask(t, hostB, "srv-b-b", group)
		testassert.NoErr(t, testassert.ErrOf(claim(t, hostB, b.TaskID, "host-b")))

		seedOffPlanReviewRun(t, f, hostB.ID(), group, "srv-pathb-run", "srv-pathb-stray", b.TaskID)

		stored := readPlan(t, hostA, plan.PlanID)
		dropReq := board.ReviewPlanExtension{PlanID: stored.PlanID, ExpectedRevision: stored.Revision, DropBatches: []string{"srv-b-2"}, Author: "host-a", Basis: "attempt reopen sealed plan while B has stray run"}

		_, err = hostA.ReviewAction(ctx, "srv-pathb-drop", "extend-plan", dropReq, &proofA)
		refusal := apiError(t, err)
		testassert.False(t, refusal.Code != api.CodeBoardRejected || !strings.Contains(refusal.Message, "srv-pathb-stray") || !strings.Contains(refusal.Message, b.TaskID), "expected Path B refusal naming stray batch and B, got %+v", refusal)

		if after := readPlan(t, hostA, plan.PlanID); !after.Sealed || after.Revision != stored.Revision || len(after.Batches) != 2 {
			t.Fatalf("refused Path B drop mutated plan: %+v", after)
		}
	})
}

func TestServerDynamicRemoveMemberLapsedLeaseUnblocksSealAndDualDelivery(t *testing.T) {
	t.Parallel()
	f := newRemovalFixture(t)
	ctx := t.Context()
	host := f.host
	keepA, keepB, removeC := f.members[0], f.members[1], f.members[2]

	_, ownB := startClaim(t, host, keepB)
	testassert.NoErr(t, testassert.ErrOf(host.Execution(ctx, "", keepB, api.ExecutionUpdate{Action: api.ExecutionRollback}, ownB)))

	_, err := f.remove(t, "refuse-claimed-b", f.request(keepB), f.proof)
	expectCode(t, err, api.CodeBoardRejected)

	grantA, err := claim(t, host, keepA, "host-a")
	testassert.NoErr(t, err)

	proofA := client.Claim{Token: grantA.Token, Generation: grantA.Claim.Generation}
	grantB2, err := claim(t, host, keepB, "host-a")
	testassert.NoErr(t, err)

	proofB2 := client.Claim{Token: grantB2.Token, Generation: grantB2.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(host.Move(ctx, "arch-b", keepB, api.Move{State: "archived", Result: "cancelled", Reason: "drop B", Decision: "user-drop-b"}, &proofB2)))

	cwd := "project:" + host.ID()
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "srv-rem-plan", Sealed: false, Author: "host-a", Basis: "unsealed plan blocked by unstarted C",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{keepA},
		Batches: []board.ReviewPlanBatch{{BatchID: "srv-rem-b1", TaskIDs: []string{keepA}, Base: "N/A", TargetCommit: "N/A", Requirements: notApplicable()}},
	}
	testassert.NoErr(t, testassert.ErrOf(host.ReviewPlan(ctx, "srv-rem-create", plan, &proofA)))

	jointCloseNABatch(t, host, "srv-rem-close-b1", "srv-rem-b1", cwd, "N/A", map[string]client.Claim{keepA: proofA})

	curPlan := readPlan(t, host, plan.PlanID)
	_, err = host.ReviewAction(ctx, "srv-rem-seal-early", "extend-plan", board.ReviewPlanExtension{PlanID: curPlan.PlanID, ExpectedRevision: curPlan.Revision, Seal: true, Author: "host-a", Basis: "early seal"}, &proofA)

	expectCode(t, err, api.CodeBoardRejected)

	f.fixture.clock.advance(91 * time.Second)
	nextCP, err := f.remove(t, "remove-c-lapsed", f.request(removeC), f.proof)
	testassert.False(t, err != nil || len(nextCP.Members) != 2 || nextCP.Revision != f.grant.Checkpoint.Revision+1, "remove C under lapsed lease: %+v %v", nextCP, err)

	cCard, err := host.Show(ctx, removeC)
	testassert.False(t, err != nil || board.TaskGroupFrom(cCard.Text) != "", "expected C TASK_GROUP cleared, got %+v %v", cCard, err)
	testassert.NoErr(t, testassert.ErrOf(host.ReviewAction(ctx, "srv-rem-seal-ok", "extend-plan", board.ReviewPlanExtension{PlanID: curPlan.PlanID, ExpectedRevision: curPlan.Revision, Seal: true, Author: "host-a", Basis: "seal after C removed"}, &proofA)), "seal after remove-member failed")
	testassert.NoErr(t, testassert.ErrOf(host.RecordResiduals(ctx, "res-a", keepA, api.ResidualRecord{None: true}, &proofA)), "record residuals keepA")

	doneA, err := host.Move(ctx, "done-a", keepA, api.Move{State: "done", Result: "completed"}, &proofA)
	testassert.False(t, err != nil || doneA.State != "done", "move keepA done: %+v %v", doneA, err)

	grantC, err := claim(t, host, removeC, "host-a")
	testassert.NoErr(t, err)

	proofC := client.Claim{Token: grantC.Token, Generation: grantC.Claim.Generation}
	soloPlan := board.ReviewPlan{
		Schema: 1, PlanID: "srv-solo-c-plan", Sealed: true, Author: "host-a", Basis: "standalone plan for removed C",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{removeC},
		Batches: []board.ReviewPlanBatch{{BatchID: "srv-solo-c-b1", TaskIDs: []string{removeC}, Base: "N/A", TargetCommit: "N/A", Requirements: notApplicable()}},
	}
	testassert.NoErr(t, testassert.ErrOf(host.ReviewPlan(ctx, "solo-c-plan", soloPlan, &proofC)))

	jointCloseNABatch(t, host, "solo-c-close-b1", "srv-solo-c-b1", cwd, "N/A", map[string]client.Claim{removeC: proofC})
	testassert.NoErr(t, testassert.ErrOf(host.RecordResiduals(ctx, "res-c", removeC, api.ResidualRecord{None: true}, &proofC)), "record residuals C")

	doneC, err := host.Move(ctx, "done-c", removeC, api.Move{State: "done", Result: "completed"}, &proofC)
	testassert.False(t, err != nil || doneC.State != "done" || board.TaskGroupFrom(doneC.Text) != "", "standalone move C done: %+v %v", doneC, err)
}

func TestServerReopenedGroupMultiMemberCrossPlanDelivery(t *testing.T) {
	t.Parallel()
	t.Run("two_pruned_withdrawals_and_two_new_contributors_cross_plan", func(t *testing.T) {
		const (
			group     = "20261211-reopen-multi-group"
			midTarget = "cccccccccccccccccccccccccccccccccccccccc"
		)
		f := newFixture(t)
		ctx := t.Context()
		p := f.project("member")
		cwd := "project:" + p.ID()

		h1 := startGroupMember(t, f, p, "member", "hist-one", group, midTarget, false)
		h2 := startGroupMember(t, f, p, "member", "hist-two", group, midTarget, false)
		c1, c2 := h1.claim(), h2.claim()

		histPlan := board.ReviewPlan{
			Schema: 1, PlanID: "reopen-hist-plan", Sealed: false, Author: "member", Basis: "historical withdrawn plan",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{h1.taskID, h2.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "reopen-hist-b1", TaskIDs: []string{h1.taskID, h2.taskID}, Base: coordBase, TargetCommit: midTarget, Requirements: notApplicable()}},
		}
		payload, err := json.Marshal(histPlan)
		testassert.NoErr(t, err)

		t1, err := p.Show(ctx, h1.taskID)
		testassert.NoErr(t, err)

		t2, err := p.Show(ctx, h2.taskID)
		testassert.NoErr(t, err)

		pub, err := p.PreparePublication(ctx, api.PublicationPrepare{
			ID: "reopen-hist-pub", Operation: "review-plan", Payload: payload,
			Members: []api.PublicationMember{{TaskID: h1.taskID, Revision: t1.Revision, Generation: c1.Generation}, {TaskID: h2.taskID, Revision: t2.Revision, Generation: c2.Generation}},
		})
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{TaskID: h1.taskID, Revision: t1.Revision, Generation: c1.Generation, Digest: pub.Digest}, c1)))
		testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{TaskID: h2.taskID, Revision: t2.Revision, Generation: c2.Generation, Digest: pub.Digest}, c2)))
		testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "reopen-hist-create", histPlan, &client.Claim{PublicationID: pub.ID})))

		exits := make([]api.Task, 2)
		for i, hm := range []struct {
			id    string
			claim client.Claim
		}{{h1.taskID, c1}, {h2.taskID, c2}} {
			exit, err := p.Move(ctx, "arch-h-"+string(rune('1'+i)), hm.id, api.Move{State: "archived", Result: "cancelled", Reason: "withdraw historical scope", Decision: "withdraw-hist"}, &hm.claim)
			testassert.False(t, err != nil || exit.State != "archived", "withdraw %s: %+v %v", hm.id, exit, err)

			exits[i] = exit
		}

		f.stop()
		f = start(t, f.dir, f.clock)
		p = f.project("member")
		for _, hid := range []string{h1.taskID, h2.taskID} {
			raw, err := p.ReviewProgress(ctx, hid)
			testassert.NoErr(t, err, "ReviewProgress(%s): %v", hid, err)

			var prog board.ReviewProgress
			testassert.NoErr(t, json.Unmarshal(raw, &prog))
			testassert.False(t, prog.Status != "excluded" || prog.Exclusion == nil || prog.Exclusion.Decision != "withdraw-hist", "expected preserved withdrawal exclusion for %s, got %+v", hid, prog)
		}

		n1 := startGroupMember(t, f, p, "member", "new-one", group, coordTarget, false)
		n2 := startGroupMember(t, f, p, "member", "new-two", group, coordTarget, false)
		clN1, clN2 := n1.claim(), n2.claim()

		allIDs := []string{h1.taskID, h2.taskID, n1.taskID, n2.taskID}
		remaining, err := p.ReviewRemaining(ctx, allIDs)
		testassert.NoErr(t, err, "ReviewRemaining")

		wantRemaining := []string{n1.taskID, n2.taskID}
		slices.Sort(wantRemaining)
		slices.Sort(remaining)
		testassert.True(t, slices.Equal(remaining, wantRemaining), "ReviewRemaining = %v, want %v", remaining, wantRemaining)

		reopenPlan := board.ReviewPlan{
			Schema: 1, PlanID: "reopen-new-plan", Sealed: true, Author: "member", Basis: "reopened multi-member plan",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{n1.taskID, n2.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "reopen-new-b1", TaskIDs: []string{n1.taskID, n2.taskID}, Base: coordBase, TargetCommit: coordTarget, Requirements: notApplicable()}},
		}
		reopenPayload, err := json.Marshal(reopenPlan)
		testassert.NoErr(t, err)

		sN1, err := p.Show(ctx, n1.taskID)
		testassert.NoErr(t, err)

		sN2, err := p.Show(ctx, n2.taskID)
		testassert.NoErr(t, err)

		pubNew, err := p.PreparePublication(ctx, api.PublicationPrepare{
			ID: "reopen-new-pub", Operation: "review-plan", Payload: reopenPayload,
			Members: []api.PublicationMember{{TaskID: n1.taskID, Revision: sN1.Revision, Generation: clN1.Generation}, {TaskID: n2.taskID, Revision: sN2.Revision, Generation: clN2.Generation}},
		})
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(ctx, pubNew.ID, api.PublicationApproval{TaskID: n1.taskID, Revision: sN1.Revision, Generation: clN1.Generation, Digest: pubNew.Digest}, clN1)))
		testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(ctx, pubNew.ID, api.PublicationApproval{TaskID: n2.taskID, Revision: sN2.Revision, Generation: clN2.Generation, Digest: pubNew.Digest}, clN2)))
		testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "reopen-new-create", reopenPlan, &client.Claim{PublicationID: pubNew.ID})), "create reopened plan")

		jointCloseNABatch(t, p, "reopen-close-pub", "reopen-new-b1", cwd, coordTarget, map[string]client.Claim{n1.taskID: clN1, n2.taskID: clN2})

		gotPlan := readPlan(t, p, reopenPlan.PlanID)
		testassert.False(t, !gotPlan.Sealed || !slices.Equal(gotPlan.TaskIDs, []string{n1.taskID, n2.taskID}), "reopened plan: %+v", gotPlan)

		req, lease := claimGroupCoordinator(t, p, group, allIDs)
		in := groupDeliverInput(t, p, group, req.ExecutionID, "reopen-cross-plan-delivery", coordBase, coordTarget, []groupDeliveryMember{{taskID: h1.taskID, done: true}, {taskID: h2.taskID, done: true}, n1, n2})

		grant, err := p.ClaimIntegration(ctx, "reopen-cross-plan", in, client.Claim{Generation: lease.Claim.Generation, Token: lease.Token})
		testassert.NoErr(t, err, "claim reopened cross-plan group integration")

		confirmGroupIntegration(t, f, p, grant, coordBase, coordTarget)

		for i, nm := range []struct {
			key   string
			mem   groupDeliveryMember
			entry api.IntegrationMember
		}{
			{"n1", n1, in.Members[2]},
			{"n2", n2, in.Members[3]},
		} {
			receipt, err := p.TaskIntegration(ctx, nm.mem.taskID)
			testassert.False(t, err != nil || receipt.Phase != "integrated" || receipt.Request.ExecutionID != in.ExecutionID || receipt.ObservedTarget != coordTarget, "reopened receipt for %s: %+v %v", nm.mem.taskID, receipt, err)

			var gotMembers []string
			for _, rm := range receipt.Request.Members {
				gotMembers = append(gotMembers, rm.TaskID)
				testassert.False(t, (rm.TaskID == h1.taskID || rm.TaskID == h2.taskID) && rm.DeliveryCommit != "", "excluded historical member %s unexpectedly carried delivery %s", rm.TaskID, rm.DeliveryCommit)
			}
			wantAll := slices.Clone(allIDs)
			slices.Sort(wantAll)
			slices.Sort(gotMembers)
			testassert.True(t, slices.Equal(gotMembers, wantAll), "receipt members = %v, want %v", gotMembers, wantAll)

			wrap := wrapUpRound(t, p, nm.entry, receipt, "reopen-wrap-"+nm.key)
			cl := nm.mem.claim()
			prep, err := p.DispatchAction(ctx, "reopen-prep-"+string(rune('1'+i)), nm.mem.taskID, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: nm.entry.Revision}, cl)
			testassert.NoErr(t, err, "prepare wrap-up for %s: %v", nm.mem.taskID, err)

			if _, err := p.Move(ctx, "reopen-work-"+string(rune('1'+i)), nm.mem.taskID, api.Move{State: "working", Authorization: prep.Authorization}, &cl); err != nil {
				t.Fatalf("move %s to working: %v", nm.mem.taskID, err)
			}
			done, err := p.Move(ctx, "reopen-done-"+string(rune('1'+i)), nm.mem.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: prep.Authorization}, &cl)
			testassert.False(t, err != nil || done.State != "done", "complete reopened member %s: %+v %v", nm.mem.taskID, done, err)
		}

		for _, want := range exits {
			got, err := p.Show(ctx, want.TaskID)
			testassert.False(t, err != nil || got.State != "archived" || got.Revision != want.Revision || got.Text != want.Text, "reopened group delivery altered withdrawn card %s: got (%s rev=%d) want (%s rev=%d), err=%v", want.TaskID, got.State, got.Revision, want.State, want.Revision, err)

			_, err = p.TaskIntegration(ctx, want.TaskID)
			expectCode(t, err, api.CodeNotFound)
		}
	})

	t.Run("mixed_historical_done_and_withdrawals_preserve_outcomes", func(t *testing.T) {
		const group = "20261211-reopen-mixed-group"
		f := newFixture(t)
		ctx := t.Context()
		p := f.project("member")
		cwd := "project:" + p.ID()

		h1 := backlogTask(t, p, "mix-hist-1", group)
		h2 := backlogTask(t, p, "mix-hist-2", group)
		exits := make([]api.Task, 2)
		for i, hc := range []api.Task{h1, h2} {
			ex, err := p.Move(ctx, "mix-arch-"+string(rune('1'+i)), hc.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "withdraw scope", Decision: "withdraw-mix"}, nil)
			testassert.False(t, err != nil || ex.State != "archived", "withdraw %s: %+v %v", hc.TaskID, ex, err)

			exits[i] = ex
		}

		hDone := startGroupMember(t, f, p, "member", "mix-done", group, coordTarget, false)
		n1 := startGroupMember(t, f, p, "member", "mix-new-1", group, coordTarget, false)
		n2 := startGroupMember(t, f, p, "member", "mix-new-2", group, coordTarget, false)
		cDone, cN1, cN2 := hDone.claim(), n1.claim(), n2.claim()

		activeIDs := []string{hDone.taskID, n1.taskID, n2.taskID}
		allIDs := []string{h1.TaskID, h2.TaskID, hDone.taskID, n1.taskID, n2.taskID}
		plan := board.ReviewPlan{
			Schema: 1, PlanID: "mix-plan", Sealed: true, Author: "member", Basis: "mixed historical done and active plan",
			CWD: cwd, ReportLanguage: "en", TaskIDs: activeIDs,
			Batches: []board.ReviewPlanBatch{{BatchID: "mix-b1", TaskIDs: activeIDs, Base: coordBase, TargetCommit: coordTarget, Requirements: notApplicable()}},
		}
		planPayload, err := json.Marshal(plan)
		testassert.NoErr(t, err)

		var pubMembers []api.PublicationMember
		for _, mm := range []groupDeliveryMember{hDone, n1, n2} {
			cur, err := p.Show(ctx, mm.taskID)
			testassert.NoErr(t, err)

			pubMembers = append(pubMembers, api.PublicationMember{TaskID: mm.taskID, Revision: cur.Revision, Generation: mm.claim().Generation})
		}
		pub, err := p.PreparePublication(ctx, api.PublicationPrepare{ID: "mix-plan-pub", Operation: "review-plan", Payload: planPayload, Members: pubMembers})
		testassert.NoErr(t, err)

		for i, mm := range []groupDeliveryMember{hDone, n1, n2} {
			testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{TaskID: mm.taskID, Revision: pubMembers[i].Revision, Generation: pubMembers[i].Generation, Digest: pub.Digest}, mm.claim())))
		}
		testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "mix-plan-create", plan, &client.Claim{PublicationID: pub.ID})), "create mix plan")

		jointCloseNABatch(t, p, "mix-close-pub", "mix-b1", cwd, coordTarget, map[string]client.Claim{hDone.taskID: cDone, n1.taskID: cN1, n2.taskID: cN2})

		req, lease := claimGroupCoordinator(t, p, group, allIDs)
		coordProof := client.Claim{Generation: lease.Claim.Generation, Token: lease.Token}
		in1 := groupDeliverInput(t, p, group, req.ExecutionID, "mix-delivery-1", coordBase, coordTarget, []groupDeliveryMember{{taskID: h1.TaskID, done: true}, {taskID: h2.TaskID, done: true}, hDone, n1, n2})

		grant1, err := p.ClaimIntegration(ctx, "mix-deliver-1", in1, coordProof)
		testassert.NoErr(t, err, "first mixed delivery")

		confirmGroupIntegration(t, f, p, grant1, coordBase, coordTarget)

		recDone, err := p.TaskIntegration(ctx, hDone.taskID)
		testassert.False(t, err != nil || recDone.Phase != "integrated", "hDone receipt: %+v %v", recDone, err)

		wrapDone := wrapUpRound(t, p, in1.Members[2], recDone, "mix-wrap-done")
		prepDone, err := p.DispatchAction(ctx, "mix-prep-done", hDone.taskID, "prepare", api.DispatchCommand{Input: &wrapDone, CardRevision: in1.Members[2].Revision}, cDone)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "mix-work-done", hDone.taskID, api.Move{State: "working", Authorization: prepDone.Authorization}, &cDone)))

		doneCard, err := p.Move(ctx, "mix-finish-done", hDone.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: prepDone.Authorization}, &cDone)
		testassert.False(t, err != nil || doneCard.State != "done", "complete hDone: %+v %v", doneCard, err)

		in2 := groupDeliverInput(t, p, group, req.ExecutionID, "mix-delivery-2", coordTarget, coordTarget, []groupDeliveryMember{{taskID: h1.TaskID, done: true}, {taskID: h2.TaskID, done: true}, {taskID: hDone.taskID, done: true}, n1, n2})

		in2.AlreadyContained = true
		grant2, err := p.ClaimIntegration(ctx, "mix-deliver-2", in2, coordProof)
		testassert.NoErr(t, err, "follow-up mixed delivery with historical done + withdrawals")

		obs, err := p.IntegrationObservation(ctx, grant2.Integration.ID)
		testassert.NoErr(t, err)

		confirmed, err := p.IntegrationAction(ctx, "mix-confirm-2", grant2.Integration.ID, api.IntegrationCommand{Action: "confirm", ExpectedRevision: grant2.Integration.Revision, ObservedTarget: coordTarget, ObservedAt: f.clock.now(), ObservationTicket: obs.Ticket, Edges: []api.IntegrationEdge{{Ancestor: coordTarget, Descendant: coordTarget}}}, client.Claim{Token: grant2.Token, Generation: grant2.Integration.Generation})
		testassert.False(t, err != nil || confirmed.Phase != "integrated", "confirm follow-up mixed delivery: %+v %v", confirmed, err)

		for i, nm := range []struct {
			key   string
			mem   groupDeliveryMember
			entry api.IntegrationMember
		}{{"n1", n1, in2.Members[3]}, {"n2", n2, in2.Members[4]}} {
			rec, err := p.TaskIntegration(ctx, nm.mem.taskID)
			testassert.False(t, err != nil || rec.Phase != "integrated" || rec.Request.ExecutionID != in2.ExecutionID, "mixed receipt for %s: %+v %v", nm.mem.taskID, rec, err)

			wrap := wrapUpRound(t, p, nm.entry, rec, "mix-wrap-"+nm.key)
			cl := nm.mem.claim()
			prep, err := p.DispatchAction(ctx, "mix-prep-"+string(rune('1'+i)), nm.mem.taskID, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: nm.entry.Revision}, cl)
			testassert.NoErr(t, err)
			testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "mix-work-"+string(rune('1'+i)), nm.mem.taskID, api.Move{State: "working", Authorization: prep.Authorization}, &cl)))

			done, err := p.Move(ctx, "mix-done-"+string(rune('1'+i)), nm.mem.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: prep.Authorization}, &cl)
			testassert.False(t, err != nil || done.State != "done", "complete %s: %+v %v", nm.mem.taskID, done, err)
		}

		for _, want := range []api.Task{doneCard, exits[0], exits[1]} {
			got, err := p.Show(ctx, want.TaskID)
			testassert.False(t, err != nil || got.State != want.State || got.Revision != want.Revision || got.Text != want.Text, "follow-up delivery altered historical card %s: got (%s rev=%d) want (%s rev=%d), err=%v", want.TaskID, got.State, got.Revision, want.State, want.Revision, err)
		}
	})
}

func TestServerDynamicAddMembersJointPublishSealAndDelivery(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("member")
	ctx := t.Context()
	cwd := "project:" + p.ID()
	group := "20261211-add-members-e2e"

	cardA := todoTask(t, p, "add-e2e-a", group)
	gA, err := claim(t, p, cardA.TaskID, "member")
	testassert.NoErr(t, err)

	clA := client.Claim{Token: gA.Token, Generation: gA.Claim.Generation}

	plan := board.ReviewPlan{
		Schema: 1, PlanID: "add-e2e-plan", Author: "member", Basis: "initial unsealed plan for A",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{cardA.TaskID},
		Batches: []board.ReviewPlanBatch{{BatchID: "add-e2e-b1", TaskIDs: []string{cardA.TaskID}, Base: "N/A", TargetCommit: "N/A", Requirements: notApplicable()}},
	}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "add-e2e-create", plan, &clA)), "create unsealed plan")

	jointCloseNABatch(t, p, "add-e2e-close-b1", "add-e2e-b1", cwd, "N/A", map[string]client.Claim{cardA.TaskID: clA})

	cardB := todoTask(t, p, "add-e2e-b", group)
	gB, err := claim(t, p, cardB.TaskID, "member")
	testassert.NoErr(t, err)

	clB := client.Claim{Token: gB.Token, Generation: gB.Claim.Generation}

	addExt := board.ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: readPlan(t, p, plan.PlanID).Revision, Author: "member", Basis: "add B into group plan", AddMembers: []string{cardB.TaskID}}

	_, err = p.ReviewAction(ctx, "add-e2e-narrow", "extend-plan", addExt, &clA)
	expectCode(t, err, api.CodeHeldByOther)

	addPayload, err := json.Marshal(addExt)
	testassert.NoErr(t, err)

	curA, err := p.Show(ctx, cardA.TaskID)
	testassert.NoErr(t, err)

	curB, err := p.Show(ctx, cardB.TaskID)
	testassert.NoErr(t, err)

	pubAdd, err := p.PreparePublication(ctx, api.PublicationPrepare{
		ID: "add-e2e-pub-add", Operation: "review-extend-plan", Payload: addPayload,
		Members: []api.PublicationMember{{TaskID: cardA.TaskID, Revision: curA.Revision, Generation: clA.Generation}, {TaskID: cardB.TaskID, Revision: curB.Revision, Generation: clB.Generation}},
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(ctx, pubAdd.ID, api.PublicationApproval{TaskID: cardA.TaskID, Revision: curA.Revision, Generation: clA.Generation, Digest: pubAdd.Digest}, clA)))
	testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(ctx, pubAdd.ID, api.PublicationApproval{TaskID: cardB.TaskID, Revision: curB.Revision, Generation: clB.Generation, Digest: pubAdd.Digest}, clB)))
	testassert.NoErr(t, testassert.ErrOf(p.ReviewAction(ctx, "add-e2e-full", "extend-plan", addExt, &client.Claim{PublicationID: pubAdd.ID})), "joint add_members")
	testassert.NoErr(t, testassert.ErrOf(p.RecordResiduals(ctx, "add-e2e-res-b", cardB.TaskID, api.ResidualRecord{None: true}, &clB)))

	_, err = p.Move(ctx, "add-e2e-b-early-done", cardB.TaskID, api.Move{State: "done", Result: "completed"}, &clB)
	expectCode(t, err, api.CodeBoardRejected)

	sealExt := board.ReviewPlanExtension{
		PlanID: plan.PlanID, ExpectedRevision: readPlan(t, p, plan.PlanID).Revision,
		Author: "member", Basis: "cover B and seal plan",
		Batch: &board.ReviewPlanBatch{BatchID: "add-e2e-b2", PreviousBatchID: "add-e2e-b1", TaskIDs: []string{cardB.TaskID}, Base: "N/A", TargetCommit: "N/A", Requirements: notApplicable()},
		Seal:  true,
	}
	sealPayload, err := json.Marshal(sealExt)
	testassert.NoErr(t, err)

	curA, _ = p.Show(ctx, cardA.TaskID)
	curB, _ = p.Show(ctx, cardB.TaskID)
	pubSeal, err := p.PreparePublication(ctx, api.PublicationPrepare{
		ID: "add-e2e-pub-seal", Operation: "review-extend-plan", Payload: sealPayload,
		Members: []api.PublicationMember{{TaskID: cardA.TaskID, Revision: curA.Revision, Generation: clA.Generation}, {TaskID: cardB.TaskID, Revision: curB.Revision, Generation: clB.Generation}},
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(ctx, pubSeal.ID, api.PublicationApproval{TaskID: cardA.TaskID, Revision: curA.Revision, Generation: clA.Generation, Digest: pubSeal.Digest}, clA)))
	testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(ctx, pubSeal.ID, api.PublicationApproval{TaskID: cardB.TaskID, Revision: curB.Revision, Generation: clB.Generation, Digest: pubSeal.Digest}, clB)))
	testassert.NoErr(t, testassert.ErrOf(p.ReviewAction(ctx, "add-e2e-seal", "extend-plan", sealExt, &client.Claim{PublicationID: pubSeal.ID})), "joint append+seal")

	jointCloseNABatch(t, p, "add-e2e-close-b2", "add-e2e-b2", cwd, "N/A", map[string]client.Claim{cardB.TaskID: clB})
	testassert.NoErr(t, testassert.ErrOf(p.RecordResiduals(ctx, "add-e2e-res-a", cardA.TaskID, api.ResidualRecord{None: true}, &clA)))

	for _, nm := range []struct {
		key   string
		id    string
		claim client.Claim
	}{{"a", cardA.TaskID, clA}, {"b", cardB.TaskID, clB}} {
		done, err := p.Move(ctx, "add-e2e-done-"+nm.key, nm.id, api.Move{State: "done", Result: "completed"}, &nm.claim)
		testassert.False(t, err != nil || done.State != "done", "move %s done: %+v %v", nm.id, done, err)
	}
}

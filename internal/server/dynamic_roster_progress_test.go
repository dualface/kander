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
	if err != nil {
		t.Fatal(err)
	}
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
		InputHashes: map[string]string{
			"task-context.md":   board.ReviewDigest(origTask),
			"review-context.md": board.ReviewDigest(origReview),
		},
	}
	originals := map[string][]byte{
		"task-context.md":   origTask,
		"review-context.md": origReview,
	}
	if _, _, err := board.PrepareReviewRun(root, in, map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}, nil, originals, "test"); err != nil {
		t.Fatalf("PrepareReviewRun(%s): %v", runID, err)
	}
}

func jointCloseNABatch(t *testing.T, p *client.Project, pubID, batchID, cwd, target string, holders map[string]client.Claim) {
	t.Helper()
	ctx := t.Context()
	raw, err := p.ReviewBatchView(ctx, batchID)
	if err != nil {
		t.Fatal(err)
	}
	var view board.ReviewBatchView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	req := board.ReviewCloseRequest{
		BatchID:          view.Batch.BatchID,
		ExpectedRevision: view.Batch.Revision,
		ViewHash:         board.ReviewViewDigest(view),
		Author:           "coordinator",
		Roles:            map[string]board.ReviewRoleConclusion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, req)
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{
		"request": req,
		"evidence": board.ReviewGitEvidence{
			CWD:           cwd,
			Head:          target,
			NotApplicable: "N/A: no delivery batch",
			VerifiedAt:    time.Now().UTC().Format(time.RFC3339Nano),
			Edges:         edges,
		},
	}
	if target != "N/A" {
		body["evidence"] = board.ReviewGitEvidence{
			CWD:        cwd,
			Head:       target,
			VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano),
			Edges:      edges,
		}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var members []api.PublicationMember
	for _, id := range view.Batch.TaskIDs {
		card, err := p.Show(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		members = append(members, api.PublicationMember{TaskID: id, Revision: card.Revision, Generation: holders[id].Generation})
	}
	pub, err := p.PreparePublication(ctx, api.PublicationPrepare{
		ID: pubID, Operation: "review-close:" + batchID, Payload: payload, Members: members,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if _, err := p.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{
			TaskID: m.TaskID, Revision: m.Revision, Generation: m.Generation, Digest: pub.Digest,
		}, holders[m.TaskID]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.ReviewClose(ctx, pubID+"-commit", body, &client.Claim{PublicationID: pub.ID}); err != nil {
		t.Fatalf("ReviewClose(%s): %v", batchID, err)
	}
}

func TestServerStrayClosurePathsABC(t *testing.T) {
	t.Run("pathA_and_pathC_over_http", func(t *testing.T) {
		const group = "20261211-srv-pathac"
		f := newFixture(t)
		hostA, hostB := f.project("host-a"), f.project("host-b")
		ctx := t.Context()

		a := todoTask(t, hostA, "srv-ac-a", group)
		b := todoTask(t, hostB, "srv-ac-b", group)
		grantA, err := claim(t, hostA, a.TaskID, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		grantB, err := claim(t, hostB, b.TaskID, "host-b")
		if err != nil {
			t.Fatal(err)
		}
		proofA := client.Claim{Token: grantA.Token, Generation: grantA.Claim.Generation}
		proofB := client.Claim{Token: grantB.Token, Generation: grantB.Claim.Generation}

		// Create an off-plan stray run on B before any group plan exists.
		seedOffPlanReviewRun(t, f, hostB.ID(), group, "srv-stray-run", "srv-stray-batch", b.TaskID)

		// Path A over HTTP: unsealed plan for A omitting sibling B (with stray run) is refused.
		planA := board.ReviewPlan{
			Schema: 1, PlanID: "srv-plan-a-only", Sealed: false, Author: "host-a", Basis: "omit B with stray run",
			CWD: "project:" + hostA.ID(), ReportLanguage: "en", TaskIDs: []string{a.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "srv-batch-a", TaskIDs: []string{a.TaskID}, Base: coordBase, TargetCommit: coordTarget, Requirements: notApplicable()}},
		}
		_, err = hostA.ReviewPlan(ctx, "srv-patha-refuse", planA, &proofA)
		refusal := apiError(t, err)
		if refusal.Code != api.CodeBoardRejected || !strings.Contains(refusal.Message, "srv-stray-batch") || !strings.Contains(refusal.Message, b.TaskID) {
			t.Fatalf("expected Path A refusal naming batch and B, got %+v", refusal)
		}

		// Path C over HTTP: regrouping B (which holds a review run) is refused with zero writes.
		bBefore, err := hostB.Show(ctx, b.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		_, err = hostB.PutDocument(ctx, "srv-pathc-run", b.TaskID, api.Document{
			Path: "spec.md", Text: replaceSpecGroup(bBefore.Text, "20261211-srv-other"),
			ExpectedRevision: bBefore.Revision, ContractDecision: "user-decision-pathc",
		}, &proofB)
		expectCode(t, err, api.CodeBoardRejected)
		bAfter, err := hostB.Show(ctx, b.TaskID)
		if err != nil || bAfter.Revision != bBefore.Revision || board.TaskGroupFrom(bAfter.Text) != group {
			t.Fatalf("refused Path C regroup mutated B: %+v %v", bAfter, err)
		}
	})

	t.Run("pathB_drop_batches_reopen_sealed_refused_over_http", func(t *testing.T) {
		const group = "20261211-srv-pathb"
		f := newFixture(t)
		hostA, hostB := f.project("host-a"), f.project("host-b")
		ctx := t.Context()

		a := todoTask(t, hostA, "srv-b-a", group)
		grantA, err := claim(t, hostA, a.TaskID, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		proofA := client.Claim{Token: grantA.Token, Generation: grantA.Claim.Generation}

		// Create a two-batch sealed plan for A alone (only card in group so far).
		nextTarget := strings.Repeat("d", 40)
		plan := board.ReviewPlan{
			Schema: 1, PlanID: "srv-plan-b-sealed", Sealed: true, Author: "host-a", Basis: "two-batch sealed plan",
			CWD: "project:" + hostA.ID(), ReportLanguage: "en", TaskIDs: []string{a.TaskID},
			Batches: []board.ReviewPlanBatch{
				{BatchID: "srv-b-1", TaskIDs: []string{a.TaskID}, Base: coordBase, TargetCommit: coordTarget, Requirements: notApplicable()},
				{BatchID: "srv-b-2", PreviousBatchID: "srv-b-1", TaskIDs: []string{a.TaskID}, Base: coordTarget, TargetCommit: nextTarget, Requirements: notApplicable()},
			},
		}
		if _, err := hostA.ReviewPlan(ctx, "srv-b-create", plan, &proofA); err != nil {
			t.Fatal(err)
		}
		// Path C over HTTP: regrouping A (which holds a task-plan pointer) is refused.
		aBefore, err := hostA.Show(ctx, a.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		_, err = hostA.PutDocument(ctx, "srv-pathc-plan", a.TaskID, api.Document{
			Path: "spec.md", Text: replaceSpecGroup(aBefore.Text, ""),
			ExpectedRevision: aBefore.Revision, ContractDecision: "user-decision-pathc-plan",
		}, &proofA)
		expectCode(t, err, api.CodeBoardRejected)

		// Now sibling B joins the group and runs an off-plan batch while plan is sealed.
		b := todoTask(t, hostB, "srv-b-b", group)
		if _, err := claim(t, hostB, b.TaskID, "host-b"); err != nil {
			t.Fatal(err)
		}
		seedOffPlanReviewRun(t, f, hostB.ID(), group, "srv-pathb-run", "srv-pathb-stray", b.TaskID)

		stored := readPlan(t, hostA, plan.PlanID)
		dropReq := board.ReviewPlanExtension{
			PlanID: stored.PlanID, ExpectedRevision: stored.Revision,
			DropBatches: []string{"srv-b-2"}, Author: "host-a", Basis: "attempt reopen sealed plan while B has stray run",
		}
		_, err = hostA.ReviewAction(ctx, "srv-pathb-drop", "extend-plan", dropReq, &proofA)
		refusal := apiError(t, err)
		if refusal.Code != api.CodeBoardRejected || !strings.Contains(refusal.Message, "srv-pathb-stray") || !strings.Contains(refusal.Message, b.TaskID) {
			t.Fatalf("expected Path B refusal naming stray batch and B, got %+v", refusal)
		}
		if after := readPlan(t, hostA, plan.PlanID); !after.Sealed || after.Revision != stored.Revision || len(after.Batches) != 2 {
			t.Fatalf("refused Path B drop mutated plan: %+v", after)
		}
	})
}

func TestServerDynamicRemoveMemberLapsedLeaseUnblocksSealAndDualDelivery(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := t.Context()
	host := f.host
	keepA, keepB, removeC := f.members[0], f.members[1], f.members[2]

	// Negative control: claim keepB and roll it back to todo; server claim record still refuses removal.
	_, ownB := startClaim(t, host, keepB)
	if _, err := host.Execution(ctx, "", keepB, api.ExecutionUpdate{Action: api.ExecutionRollback}, ownB); err != nil {
		t.Fatal(err)
	}
	_, err := f.remove(t, "refuse-claimed-b", f.request(keepB), f.proof)
	expectCode(t, err, api.CodeBoardRejected)

	// Start keepA; re-claim keepB and archive keepB so only keepA remains alongside unstarted removeC.
	grantA, err := claim(t, host, keepA, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	proofA := client.Claim{Token: grantA.Token, Generation: grantA.Claim.Generation}
	grantB2, err := claim(t, host, keepB, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	proofB2 := client.Claim{Token: grantB2.Token, Generation: grantB2.Claim.Generation}
	if _, err := host.Move(ctx, "arch-b", keepB, api.Move{
		State: "archived", Result: "cancelled", Reason: "drop B", Decision: "user-drop-b",
	}, &proofB2); err != nil {
		t.Fatal(err)
	}

	cwd := "project:" + host.ID()
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "srv-rem-plan", Sealed: false, Author: "host-a", Basis: "unsealed plan blocked by unstarted C",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{keepA},
		Batches: []board.ReviewPlanBatch{{BatchID: "srv-rem-b1", TaskIDs: []string{keepA}, Base: "N/A", TargetCommit: "N/A", Requirements: notApplicable()}},
	}
	if _, err := host.ReviewPlan(ctx, "srv-rem-create", plan, &proofA); err != nil {
		t.Fatal(err)
	}
	jointCloseNABatch(t, host, "srv-rem-close-b1", "srv-rem-b1", cwd, "N/A", map[string]client.Claim{keepA: proofA})

	// Sealing before removing C is refused because C is still an unplanned active group member.
	curPlan := readPlan(t, host, plan.PlanID)
	_, err = host.ReviewAction(ctx, "srv-rem-seal-early", "extend-plan", board.ReviewPlanExtension{
		PlanID: curPlan.PlanID, ExpectedRevision: curPlan.Revision, Seal: true, Author: "host-a", Basis: "early seal",
	}, &proofA)
	expectCode(t, err, api.CodeBoardRejected)

	// Let coordinator lease lapse (live = false, still active standing): remove-member on unstarted unclaimed C succeeds.
	f.fixture.clock.advance(91 * time.Second)
	nextCP, err := f.remove(t, "remove-c-lapsed", f.request(removeC), f.proof)
	if err != nil || len(nextCP.Members) != 2 || nextCP.Revision != f.grant.Checkpoint.Revision+1 {
		t.Fatalf("remove C under lapsed lease: %+v %v", nextCP, err)
	}
	cCard, err := host.Show(ctx, removeC)
	if err != nil || board.TaskGroupFrom(cCard.Text) != "" {
		t.Fatalf("expected C TASK_GROUP cleared, got %+v %v", cCard, err)
	}

	// 1. Original group plan can now seal and deliver keepA to done!
	if _, err := host.ReviewAction(ctx, "srv-rem-seal-ok", "extend-plan", board.ReviewPlanExtension{
		PlanID: curPlan.PlanID, ExpectedRevision: curPlan.Revision, Seal: true, Author: "host-a", Basis: "seal after C removed",
	}, &proofA); err != nil {
		t.Fatalf("seal after remove-member failed: %v", err)
	}
	if _, err := host.RecordResiduals(ctx, "res-a", keepA, api.ResidualRecord{None: true}, &proofA); err != nil {
		t.Fatalf("record residuals keepA: %v", err)
	}
	doneA, err := host.Move(ctx, "done-a", keepA, api.Move{State: "done", Result: "completed"}, &proofA)
	if err != nil || doneA.State != "done" {
		t.Fatalf("move keepA done: %+v %v", doneA, err)
	}

	// 2. Removed standalone card C can independently claim, open its own sealed plan, and move to done!
	grantC, err := claim(t, host, removeC, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	proofC := client.Claim{Token: grantC.Token, Generation: grantC.Claim.Generation}
	soloPlan := board.ReviewPlan{
		Schema: 1, PlanID: "srv-solo-c-plan", Sealed: true, Author: "host-a", Basis: "standalone plan for removed C",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{removeC},
		Batches: []board.ReviewPlanBatch{{BatchID: "srv-solo-c-b1", TaskIDs: []string{removeC}, Base: "N/A", TargetCommit: "N/A", Requirements: notApplicable()}},
	}
	if _, err := host.ReviewPlan(ctx, "solo-c-plan", soloPlan, &proofC); err != nil {
		t.Fatal(err)
	}
	jointCloseNABatch(t, host, "solo-c-close-b1", "srv-solo-c-b1", cwd, "N/A", map[string]client.Claim{removeC: proofC})
	if _, err := host.RecordResiduals(ctx, "res-c", removeC, api.ResidualRecord{None: true}, &proofC); err != nil {
		t.Fatalf("record residuals C: %v", err)
	}
	doneC, err := host.Move(ctx, "done-c", removeC, api.Move{State: "done", Result: "completed"}, &proofC)
	if err != nil || doneC.State != "done" || board.TaskGroupFrom(doneC.Text) != "" {
		t.Fatalf("standalone move C done: %+v %v", doneC, err)
	}
}

func TestServerReopenedGroupMultiMemberCrossPlanDelivery(t *testing.T) {
	t.Run("two_pruned_withdrawals_and_two_new_contributors_cross_plan", func(t *testing.T) {
		const (
			group     = "20261211-reopen-multi-group"
			midTarget = "cccccccccccccccccccccccccccccccccccccccc"
		)
		f := newFixture(t)
		ctx := t.Context()
		p := f.project("member")
		cwd := "project:" + p.ID()

		// m = 2 historical members open an initial plan, withdraw to archived, and get pruned across restart.
		h1 := startGroupMember(t, f, p, "member", "hist-one", group, midTarget, false)
		h2 := startGroupMember(t, f, p, "member", "hist-two", group, midTarget, false)
		c1, c2 := h1.claim(), h2.claim()

		histPlan := board.ReviewPlan{
			Schema: 1, PlanID: "reopen-hist-plan", Sealed: false, Author: "member", Basis: "historical withdrawn plan",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{h1.taskID, h2.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "reopen-hist-b1", TaskIDs: []string{h1.taskID, h2.taskID}, Base: coordBase, TargetCommit: midTarget, Requirements: notApplicable()}},
		}
		payload, err := json.Marshal(histPlan)
		if err != nil {
			t.Fatal(err)
		}
		t1, err := p.Show(ctx, h1.taskID)
		if err != nil {
			t.Fatal(err)
		}
		t2, err := p.Show(ctx, h2.taskID)
		if err != nil {
			t.Fatal(err)
		}
		pub, err := p.PreparePublication(ctx, api.PublicationPrepare{
			ID: "reopen-hist-pub", Operation: "review-plan", Payload: payload,
			Members: []api.PublicationMember{
				{TaskID: h1.taskID, Revision: t1.Revision, Generation: c1.Generation},
				{TaskID: h2.taskID, Revision: t2.Revision, Generation: c2.Generation},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{TaskID: h1.taskID, Revision: t1.Revision, Generation: c1.Generation, Digest: pub.Digest}, c1); err != nil {
			t.Fatal(err)
		}
		if _, err := p.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{TaskID: h2.taskID, Revision: t2.Revision, Generation: c2.Generation, Digest: pub.Digest}, c2); err != nil {
			t.Fatal(err)
		}
		if _, err := p.ReviewPlan(ctx, "reopen-hist-create", histPlan, &client.Claim{PublicationID: pub.ID}); err != nil {
			t.Fatal(err)
		}
		exits := make([]api.Task, 2)
		for i, hm := range []struct {
			id    string
			claim client.Claim
		}{{h1.taskID, c1}, {h2.taskID, c2}} {
			exit, err := p.Move(ctx, "arch-h-"+string(rune('1'+i)), hm.id, api.Move{
				State: "archived", Result: "cancelled", Reason: "withdraw historical scope", Decision: "withdraw-hist",
			}, &hm.claim)
			if err != nil || exit.State != "archived" {
				t.Fatalf("withdraw %s: %+v %v", hm.id, exit, err)
			}
			exits[i] = exit
		}

		// Restart server so archived pruning settles cleanly, then verify both historical withdrawals stay valid.
		f.stop()
		f = start(t, f.dir, f.clock)
		p = f.project("member")
		for _, hid := range []string{h1.taskID, h2.taskID} {
			raw, err := p.ReviewProgress(ctx, hid)
			if err != nil {
				t.Fatalf("ReviewProgress(%s): %v", hid, err)
			}
			var prog board.ReviewProgress
			if err := json.Unmarshal(raw, &prog); err != nil {
				t.Fatal(err)
			}
			if prog.Status != "excluded" || prog.Exclusion == nil || prog.Exclusion.Decision != "withdraw-hist" {
				t.Fatalf("expected preserved withdrawal exclusion for %s, got %+v", hid, prog)
			}
		}

		// n = 2 newly added contributors reopen the group in a fresh sealed plan and deliver via real group integration.
		n1 := startGroupMember(t, f, p, "member", "new-one", group, coordTarget, false)
		n2 := startGroupMember(t, f, p, "member", "new-two", group, coordTarget, false)
		clN1, clN2 := n1.claim(), n2.claim()

		allIDs := []string{h1.taskID, h2.taskID, n1.taskID, n2.taskID}
		remaining, err := p.ReviewRemaining(ctx, allIDs)
		if err != nil {
			t.Fatalf("ReviewRemaining: %v", err)
		}
		wantRemaining := []string{n1.taskID, n2.taskID}
		slices.Sort(wantRemaining)
		slices.Sort(remaining)
		if !slices.Equal(remaining, wantRemaining) {
			t.Fatalf("ReviewRemaining = %v, want %v", remaining, wantRemaining)
		}

		reopenPlan := board.ReviewPlan{
			Schema: 1, PlanID: "reopen-new-plan", Sealed: true, Author: "member", Basis: "reopened multi-member plan",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{n1.taskID, n2.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "reopen-new-b1", TaskIDs: []string{n1.taskID, n2.taskID}, Base: coordBase, TargetCommit: coordTarget, Requirements: notApplicable()}},
		}
		reopenPayload, err := json.Marshal(reopenPlan)
		if err != nil {
			t.Fatal(err)
		}
		sN1, err := p.Show(ctx, n1.taskID)
		if err != nil {
			t.Fatal(err)
		}
		sN2, err := p.Show(ctx, n2.taskID)
		if err != nil {
			t.Fatal(err)
		}
		pubNew, err := p.PreparePublication(ctx, api.PublicationPrepare{
			ID: "reopen-new-pub", Operation: "review-plan", Payload: reopenPayload,
			Members: []api.PublicationMember{
				{TaskID: n1.taskID, Revision: sN1.Revision, Generation: clN1.Generation},
				{TaskID: n2.taskID, Revision: sN2.Revision, Generation: clN2.Generation},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.ConfirmPublication(ctx, pubNew.ID, api.PublicationApproval{TaskID: n1.taskID, Revision: sN1.Revision, Generation: clN1.Generation, Digest: pubNew.Digest}, clN1); err != nil {
			t.Fatal(err)
		}
		if _, err := p.ConfirmPublication(ctx, pubNew.ID, api.PublicationApproval{TaskID: n2.taskID, Revision: sN2.Revision, Generation: clN2.Generation, Digest: pubNew.Digest}, clN2); err != nil {
			t.Fatal(err)
		}
		if _, err := p.ReviewPlan(ctx, "reopen-new-create", reopenPlan, &client.Claim{PublicationID: pubNew.ID}); err != nil {
			t.Fatalf("create reopened plan: %v", err)
		}
		jointCloseNABatch(t, p, "reopen-close-pub", "reopen-new-b1", cwd, coordTarget, map[string]client.Claim{
			n1.taskID: clN1,
			n2.taskID: clN2,
		})

		gotPlan := readPlan(t, p, reopenPlan.PlanID)
		if !gotPlan.Sealed || !slices.Equal(gotPlan.TaskIDs, []string{n1.taskID, n2.taskID}) {
			t.Fatalf("reopened plan: %+v", gotPlan)
		}

		req, lease := claimGroupCoordinator(t, p, group, allIDs)
		in := groupDeliverInput(t, p, group, req.ExecutionID, "reopen-cross-plan-delivery", coordBase, coordTarget, []groupDeliveryMember{
			{taskID: h1.taskID, done: true},
			{taskID: h2.taskID, done: true},
			n1,
			n2,
		})
		grant, err := p.ClaimIntegration(ctx, "reopen-cross-plan", in, client.Claim{Generation: lease.Claim.Generation, Token: lease.Token})
		if err != nil {
			t.Fatalf("claim reopened cross-plan group integration: %v", err)
		}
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
			if err != nil || receipt.Phase != "integrated" || receipt.Request.ExecutionID != in.ExecutionID || receipt.ObservedTarget != coordTarget {
				t.Fatalf("reopened receipt for %s: %+v %v", nm.mem.taskID, receipt, err)
			}
			var gotMembers []string
			for _, rm := range receipt.Request.Members {
				gotMembers = append(gotMembers, rm.TaskID)
				if (rm.TaskID == h1.taskID || rm.TaskID == h2.taskID) && rm.DeliveryCommit != "" {
					t.Fatalf("excluded historical member %s unexpectedly carried delivery %s", rm.TaskID, rm.DeliveryCommit)
				}
			}
			wantAll := slices.Clone(allIDs)
			slices.Sort(wantAll)
			slices.Sort(gotMembers)
			if !slices.Equal(gotMembers, wantAll) {
				t.Fatalf("receipt members = %v, want %v", gotMembers, wantAll)
			}
			wrap := wrapUpRound(t, p, nm.entry, receipt, "reopen-wrap-"+nm.key)
			cl := nm.mem.claim()
			prep, err := p.DispatchAction(ctx, "reopen-prep-"+string(rune('1'+i)), nm.mem.taskID, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: nm.entry.Revision}, cl)
			if err != nil {
				t.Fatalf("prepare wrap-up for %s: %v", nm.mem.taskID, err)
			}
			if _, err := p.Move(ctx, "reopen-work-"+string(rune('1'+i)), nm.mem.taskID, api.Move{State: "working", Authorization: prep.Authorization}, &cl); err != nil {
				t.Fatalf("move %s to working: %v", nm.mem.taskID, err)
			}
			done, err := p.Move(ctx, "reopen-done-"+string(rune('1'+i)), nm.mem.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: prep.Authorization}, &cl)
			if err != nil || done.State != "done" {
				t.Fatalf("complete reopened member %s: %+v %v", nm.mem.taskID, done, err)
			}
		}

		// Both historical withdrawn cards stay strictly untouched and hold no integration receipt.
		for _, want := range exits {
			got, err := p.Show(ctx, want.TaskID)
			if err != nil || got.State != "archived" || got.Revision != want.Revision || got.Text != want.Text {
				t.Fatalf("reopened group delivery altered withdrawn card %s: got (%s rev=%d) want (%s rev=%d), err=%v",
					want.TaskID, got.State, got.Revision, want.State, want.Revision, err)
			}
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

		// Two withdrawn historical members + three contributors share a group;
		// hDone completes first via initial group integration, then a follow-up group
		// integration delivers n1 and n2 while keeping hDone (done) and h1/h2 (archived) untouched.
		h1 := backlogTask(t, p, "mix-hist-1", group)
		h2 := backlogTask(t, p, "mix-hist-2", group)
		exits := make([]api.Task, 2)
		for i, hc := range []api.Task{h1, h2} {
			ex, err := p.Move(ctx, "mix-arch-"+string(rune('1'+i)), hc.TaskID, api.Move{
				State: "archived", Result: "cancelled", Reason: "withdraw scope", Decision: "withdraw-mix",
			}, nil)
			if err != nil || ex.State != "archived" {
				t.Fatalf("withdraw %s: %+v %v", hc.TaskID, ex, err)
			}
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
		if err != nil {
			t.Fatal(err)
		}
		var pubMembers []api.PublicationMember
		for _, mm := range []groupDeliveryMember{hDone, n1, n2} {
			cur, err := p.Show(ctx, mm.taskID)
			if err != nil {
				t.Fatal(err)
			}
			pubMembers = append(pubMembers, api.PublicationMember{TaskID: mm.taskID, Revision: cur.Revision, Generation: mm.claim().Generation})
		}
		pub, err := p.PreparePublication(ctx, api.PublicationPrepare{
			ID: "mix-plan-pub", Operation: "review-plan", Payload: planPayload, Members: pubMembers,
		})
		if err != nil {
			t.Fatal(err)
		}
		for i, mm := range []groupDeliveryMember{hDone, n1, n2} {
			if _, err := p.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{
				TaskID: mm.taskID, Revision: pubMembers[i].Revision, Generation: pubMembers[i].Generation, Digest: pub.Digest,
			}, mm.claim()); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.ReviewPlan(ctx, "mix-plan-create", plan, &client.Claim{PublicationID: pub.ID}); err != nil {
			t.Fatalf("create mix plan: %v", err)
		}
		jointCloseNABatch(t, p, "mix-close-pub", "mix-b1", cwd, coordTarget, map[string]client.Claim{
			hDone.taskID: cDone,
			n1.taskID:    cN1,
			n2.taskID:    cN2,
		})

		req, lease := claimGroupCoordinator(t, p, group, allIDs)
		coordProof := client.Claim{Generation: lease.Claim.Generation, Token: lease.Token}
		in1 := groupDeliverInput(t, p, group, req.ExecutionID, "mix-delivery-1", coordBase, coordTarget, []groupDeliveryMember{
			{taskID: h1.TaskID, done: true},
			{taskID: h2.TaskID, done: true},
			hDone,
			n1,
			n2,
		})
		grant1, err := p.ClaimIntegration(ctx, "mix-deliver-1", in1, coordProof)
		if err != nil {
			t.Fatalf("first mixed delivery: %v", err)
		}
		confirmGroupIntegration(t, f, p, grant1, coordBase, coordTarget)

		// hDone completes to done (becoming a historical completed member).
		recDone, err := p.TaskIntegration(ctx, hDone.taskID)
		if err != nil || recDone.Phase != "integrated" {
			t.Fatalf("hDone receipt: %+v %v", recDone, err)
		}
		wrapDone := wrapUpRound(t, p, in1.Members[2], recDone, "mix-wrap-done")
		prepDone, err := p.DispatchAction(ctx, "mix-prep-done", hDone.taskID, "prepare", api.DispatchCommand{Input: &wrapDone, CardRevision: in1.Members[2].Revision}, cDone)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Move(ctx, "mix-work-done", hDone.taskID, api.Move{State: "working", Authorization: prepDone.Authorization}, &cDone); err != nil {
			t.Fatal(err)
		}
		doneCard, err := p.Move(ctx, "mix-finish-done", hDone.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: prepDone.Authorization}, &cDone)
		if err != nil || doneCard.State != "done" {
			t.Fatalf("complete hDone: %+v %v", doneCard, err)
		}

		// Follow-up reconciled group delivery includes hDone (done=true, Historical) + h1/h2 (Excluded) + n1/n2 (active).
		in2 := groupDeliverInput(t, p, group, req.ExecutionID, "mix-delivery-2", coordTarget, coordTarget, []groupDeliveryMember{
			{taskID: h1.TaskID, done: true},
			{taskID: h2.TaskID, done: true},
			{taskID: hDone.taskID, done: true},
			n1,
			n2,
		})
		in2.AlreadyContained = true
		grant2, err := p.ClaimIntegration(ctx, "mix-deliver-2", in2, coordProof)
		if err != nil {
			t.Fatalf("follow-up mixed delivery with historical done + withdrawals: %v", err)
		}
		obs, err := p.IntegrationObservation(ctx, grant2.Integration.ID)
		if err != nil {
			t.Fatal(err)
		}
		confirmed, err := p.IntegrationAction(ctx, "mix-confirm-2", grant2.Integration.ID, api.IntegrationCommand{
			Action: "confirm", ExpectedRevision: grant2.Integration.Revision, ObservedTarget: coordTarget,
			ObservedAt: f.clock.now(), ObservationTicket: obs.Ticket,
			Edges: []api.IntegrationEdge{{Ancestor: coordTarget, Descendant: coordTarget}},
		}, client.Claim{Token: grant2.Token, Generation: grant2.Integration.Generation})
		if err != nil || confirmed.Phase != "integrated" {
			t.Fatalf("confirm follow-up mixed delivery: %+v %v", confirmed, err)
		}

		for i, nm := range []struct {
			key   string
			mem   groupDeliveryMember
			entry api.IntegrationMember
		}{{"n1", n1, in2.Members[3]}, {"n2", n2, in2.Members[4]}} {
			rec, err := p.TaskIntegration(ctx, nm.mem.taskID)
			if err != nil || rec.Phase != "integrated" || rec.Request.ExecutionID != in2.ExecutionID {
				t.Fatalf("mixed receipt for %s: %+v %v", nm.mem.taskID, rec, err)
			}
			wrap := wrapUpRound(t, p, nm.entry, rec, "mix-wrap-"+nm.key)
			cl := nm.mem.claim()
			prep, err := p.DispatchAction(ctx, "mix-prep-"+string(rune('1'+i)), nm.mem.taskID, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: nm.entry.Revision}, cl)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Move(ctx, "mix-work-"+string(rune('1'+i)), nm.mem.taskID, api.Move{State: "working", Authorization: prep.Authorization}, &cl); err != nil {
				t.Fatal(err)
			}
			done, err := p.Move(ctx, "mix-done-"+string(rune('1'+i)), nm.mem.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: prep.Authorization}, &cl)
			if err != nil || done.State != "done" {
				t.Fatalf("complete %s: %+v %v", nm.mem.taskID, done, err)
			}
		}

		// Historical completed (done) AND historical withdrawn (archived) cards remain strictly unchanged.
		for _, want := range []api.Task{doneCard, exits[0], exits[1]} {
			got, err := p.Show(ctx, want.TaskID)
			if err != nil || got.State != want.State || got.Revision != want.Revision || got.Text != want.Text {
				t.Fatalf("follow-up delivery altered historical card %s: got (%s rev=%d) want (%s rev=%d), err=%v",
					want.TaskID, got.State, got.Revision, want.State, want.Revision, err)
			}
		}
	})
}

func TestServerDynamicAddMembersJointPublishSealAndDelivery(t *testing.T) {
	f := newFixture(t)
	p := f.project("member")
	ctx := t.Context()
	cwd := "project:" + p.ID()
	group := "20261211-add-members-e2e"

	// Member A starts an unsealed group plan and closes batch 1.
	cardA := todoTask(t, p, "add-e2e-a", group)
	gA, err := claim(t, p, cardA.TaskID, "member")
	if err != nil {
		t.Fatal(err)
	}
	clA := client.Claim{Token: gA.Token, Generation: gA.Claim.Generation}

	plan := board.ReviewPlan{
		Schema: 1, PlanID: "add-e2e-plan", Author: "member", Basis: "initial unsealed plan for A",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{cardA.TaskID},
		Batches: []board.ReviewPlanBatch{{BatchID: "add-e2e-b1", TaskIDs: []string{cardA.TaskID}, Base: "N/A", TargetCommit: "N/A", Requirements: notApplicable()}},
	}
	if _, err := p.ReviewPlan(ctx, "add-e2e-create", plan, &clA); err != nil {
		t.Fatalf("create unsealed plan: %v", err)
	}
	jointCloseNABatch(t, p, "add-e2e-close-b1", "add-e2e-b1", cwd, "N/A", map[string]client.Claim{cardA.TaskID: clA})

	// Member B joins the same group dynamically.
	cardB := todoTask(t, p, "add-e2e-b", group)
	gB, err := claim(t, p, cardB.TaskID, "member")
	if err != nil {
		t.Fatal(err)
	}
	clB := client.Claim{Token: gB.Token, Generation: gB.Claim.Generation}

	// Narrow single-holder add_members (only A) is refused; full-holder joint confirmation succeeds.
	addExt := board.ReviewPlanExtension{
		PlanID: plan.PlanID, ExpectedRevision: readPlan(t, p, plan.PlanID).Revision,
		Author: "member", Basis: "add B into group plan",
		AddMembers: []string{cardB.TaskID},
	}
	_, err = p.ReviewAction(ctx, "add-e2e-narrow", "extend-plan", addExt, &clA)
	expectCode(t, err, api.CodeHeldByOther)

	addPayload, err := json.Marshal(addExt)
	if err != nil {
		t.Fatal(err)
	}
	curA, err := p.Show(ctx, cardA.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	curB, err := p.Show(ctx, cardB.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	pubAdd, err := p.PreparePublication(ctx, api.PublicationPrepare{
		ID: "add-e2e-pub-add", Operation: "review-extend-plan", Payload: addPayload,
		Members: []api.PublicationMember{
			{TaskID: cardA.TaskID, Revision: curA.Revision, Generation: clA.Generation},
			{TaskID: cardB.TaskID, Revision: curB.Revision, Generation: clB.Generation},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ConfirmPublication(ctx, pubAdd.ID, api.PublicationApproval{TaskID: cardA.TaskID, Revision: curA.Revision, Generation: clA.Generation, Digest: pubAdd.Digest}, clA); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ConfirmPublication(ctx, pubAdd.ID, api.PublicationApproval{TaskID: cardB.TaskID, Revision: curB.Revision, Generation: clB.Generation, Digest: pubAdd.Digest}, clB); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ReviewAction(ctx, "add-e2e-full", "extend-plan", addExt, &client.Claim{PublicationID: pubAdd.ID}); err != nil {
		t.Fatalf("joint add_members: %v", err)
	}

	// B has no covering batch yet, so moving B to done is refused.
	if _, err := p.RecordResiduals(ctx, "add-e2e-res-b", cardB.TaskID, api.ResidualRecord{None: true}, &clB); err != nil {
		t.Fatal(err)
	}
	_, err = p.Move(ctx, "add-e2e-b-early-done", cardB.TaskID, api.Move{State: "done", Result: "completed"}, &clB)
	expectCode(t, err, api.CodeBoardRejected)

	// Append covering batch 2 for B and seal the plan under full-holder joint confirmation.
	sealExt := board.ReviewPlanExtension{
		PlanID: plan.PlanID, ExpectedRevision: readPlan(t, p, plan.PlanID).Revision,
		Author: "member", Basis: "cover B and seal plan",
		Batch: &board.ReviewPlanBatch{BatchID: "add-e2e-b2", PreviousBatchID: "add-e2e-b1", TaskIDs: []string{cardB.TaskID}, Base: "N/A", TargetCommit: "N/A", Requirements: notApplicable()},
		Seal:  true,
	}
	sealPayload, err := json.Marshal(sealExt)
	if err != nil {
		t.Fatal(err)
	}
	curA, _ = p.Show(ctx, cardA.TaskID)
	curB, _ = p.Show(ctx, cardB.TaskID)
	pubSeal, err := p.PreparePublication(ctx, api.PublicationPrepare{
		ID: "add-e2e-pub-seal", Operation: "review-extend-plan", Payload: sealPayload,
		Members: []api.PublicationMember{
			{TaskID: cardA.TaskID, Revision: curA.Revision, Generation: clA.Generation},
			{TaskID: cardB.TaskID, Revision: curB.Revision, Generation: clB.Generation},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ConfirmPublication(ctx, pubSeal.ID, api.PublicationApproval{TaskID: cardA.TaskID, Revision: curA.Revision, Generation: clA.Generation, Digest: pubSeal.Digest}, clA); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ConfirmPublication(ctx, pubSeal.ID, api.PublicationApproval{TaskID: cardB.TaskID, Revision: curB.Revision, Generation: clB.Generation, Digest: pubSeal.Digest}, clB); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ReviewAction(ctx, "add-e2e-seal", "extend-plan", sealExt, &client.Claim{PublicationID: pubSeal.ID}); err != nil {
		t.Fatalf("joint append+seal: %v", err)
	}
	jointCloseNABatch(t, p, "add-e2e-close-b2", "add-e2e-b2", cwd, "N/A", map[string]client.Claim{cardB.TaskID: clB})

	// Both A and B now reach done cleanly.
	if _, err := p.RecordResiduals(ctx, "add-e2e-res-a", cardA.TaskID, api.ResidualRecord{None: true}, &clA); err != nil {
		t.Fatal(err)
	}
	for _, nm := range []struct {
		key   string
		id    string
		claim client.Claim
	}{{"a", cardA.TaskID, clA}, {"b", cardB.TaskID, clB}} {
		done, err := p.Move(ctx, "add-e2e-done-"+nm.key, nm.id, api.Move{State: "done", Result: "completed"}, &nm.claim)
		if err != nil || done.State != "done" {
			t.Fatalf("move %s done: %+v %v", nm.id, done, err)
		}
	}
}

package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

type mtMember struct {
	host     *client.Project
	hostID   string
	taskID   string
	grant    api.ClaimGrant
	delivery string
	cancel   bool
}

func (m *mtMember) claim() client.Claim {
	return client.Claim{Token: m.grant.Token, Generation: m.grant.Claim.Generation}
}

func mtCoordProof(t *testing.T, coord *client.Project, lease api.GroupGrant, liveIDs []string, writer string) *client.Claim {
	t.Helper()
	basis := make(api.CoordinatorBasis, 0, len(liveIDs))
	for _, id := range liveIDs {
		card, err := coord.Show(t.Context(), id)
		testassert.NoErr(t, err)

		var gen uint64
		if card.Claim != nil {
			gen = card.Claim.Generation
		}
		basis = append(basis, api.PublicationMember{TaskID: id, Revision: card.Revision, Generation: gen})
	}
	return &client.Claim{Token: lease.Token, Generation: lease.Claim.Generation, CoordinatorBasis: basis, ReviewWriter: writer}
}

func mtTakeoverGroupCoordinator(t *testing.T, f *fixture, nextCoord *client.Project, group string, members []string, execID string, prev api.GroupGrant, renewers ...func()) api.GroupGrant {
	t.Helper()
	ctx := t.Context()

	f.clock.advance(45 * time.Second)
	for _, renew := range renewers {
		renew()
	}
	f.clock.advance(46 * time.Second)
	for _, renew := range renewers {
		renew()
	}
	cur, err := nextCoord.Group(ctx, group)
	testassert.NoErr(t, err)
	testassert.False(t, cur.Claim == nil || cur.Claim.Status != api.ClaimLapsed, "expected lapsed group claim before takeover, got %+v", cur.Claim)

	req := api.GroupClaim{
		BranchMode:         "main-develop",
		ExecutionID:        execID,
		ExpectedGeneration: prev.Claim.Generation,
		Decision:           "explicit coordinator takeover " + execID,
		Request:            board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "public-" + execID, Basis: "multi-takeover coordinator handoff", Members: members, ExpectedRevision: cur.Checkpoint.Revision, ExpectedEpoch: cur.Checkpoint.Authority.Epoch},
	}
	next, err := nextCoord.ClaimGroup(ctx, "coord-takeover-"+execID, group, req, nil)
	testassert.NoErr(t, err)
	testassert.False(t, next.Claim.Generation != prev.Claim.Generation+1 || next.Checkpoint.Authority.Epoch != prev.Checkpoint.Authority.Epoch+1, "coordinator takeover failed to advance generation/epoch: prev=%+v next=%+v", prev, next)

	return next
}

func mtRenewLiveMembers(t *testing.T, members ...*mtMember) func() {
	return func() {
		t.Helper()
		for _, m := range members {
			if m.cancel {
				continue
			}
			if _, err := m.host.Renew(t.Context(), m.taskID, m.claim()); err != nil {
				t.Fatalf("renew live member %s: %v", m.taskID, err)
			}
		}
	}
}

func mtDeliverRequest(t *testing.T, coord *client.Project, group, actorExec, execID, base, target string, members []*mtMember) api.IntegrationRequest {
	t.Helper()
	gd := make([]groupDeliveryMember, 0, len(members))
	for _, m := range members {
		gd = append(gd, groupDeliveryMember{host: m.host, hostID: m.hostID, taskID: m.taskID, grant: m.grant, delivery: m.delivery, done: m.cancel})
	}
	req := groupDeliverInput(t, coord, group, actorExec, execID, base, target, gd)
	req.Containment = api.IntegrationFastForward
	req.Edges = []api.IntegrationEdge{edge(base, target)}
	for _, m := range members {
		if !m.cancel {
			req.Edges = append(req.Edges, edge(m.delivery, target))
		}
	}
	return req
}

func mtSeedHistoricalIntegrationGen1(t *testing.T, f *fixture, base0, base1 string) (string, string) {
	t.Helper()
	ctx := t.Context()
	p := f.project("hist-host")
	task := withTaskBranch(t, p, todoTask(t, p, "hist-seed"))
	grant, err := claim(t, p, task.TaskID, "hist-host")
	testassert.NoErr(t, err)

	own := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	recordNoResiduals(t, p, task.TaskID, own)
	stageDelivery(t, p, grant, base1)
	testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", task.TaskID, api.Move{State: "review", DeliveryCommit: base1}, &own)))

	cwd := "project:" + p.ID()
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "hist-seed-plan", Sealed: true, Author: "claude", Basis: "seed target gen 1",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{task.TaskID},
		Batches: []board.ReviewPlanBatch{{BatchID: "hist-seed-batch", TaskIDs: []string{task.TaskID}, Base: base0, TargetCommit: base1, Requirements: notApplicable()}},
	}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "", plan, &own)))

	closeNABatchOverHTTP(t, p, "hist-seed-batch", cwd, base1, &own)
	shown, err := p.Show(ctx, task.TaskID)
	testassert.NoErr(t, err)

	obs, err := p.IntegrationObservation(ctx, api.IntegrationID("refs/heads/v2"))
	testassert.NoErr(t, err)

	const histExecID = "exec-target-hist-gen1"
	req := api.IntegrationRequest{
		Purpose: "deliver", TargetRef: "refs/heads/v2", BaseCommit: base0, ExpectedTarget: base0, Commit: base1,
		ExecutionID: histExecID, ActorExecutionID: grant.Claim.ExecutionID,
		Decision: "confirm historical target gen 1", ObservationTicket: obs.Ticket,
		Members: []api.IntegrationMember{{TaskID: task.TaskID, Revision: shown.Revision, Generation: grant.Claim.Generation, DeliveryCommit: base1}},
		Edges:   []api.IntegrationEdge{{Ancestor: base0, Descendant: base1}, {Ancestor: base1, Descendant: base1}},
	}
	ig, err := p.ClaimIntegration(ctx, "hist-claim-gen1", req, own)
	testassert.NoErr(t, err)
	testassert.Eq(t, ig.Integration.Generation, 1, "expected target gen 1 for historical integration, got %d", ig.Integration.Generation)

	confirmGroupIntegration(t, f, p, ig, base0, base1)
	return ig.Integration.ID, histExecID
}

func TestMultiTakeoverFourMemberUnifiedWorkflowToIssueResult(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFixture(t)
	const (
		group  = "20261211-mt-unified-group"
		base0  = "0000000000000000000000000000000000000001"
		base1  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		v1SHA  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		fixSHA = "cccccccccccccccccccccccccccccccccccccccc"
	)

	targetID, histExecID := mtSeedHistoricalIntegrationGen1(t, f, base0, base1)

	hostA := f.project("host-a")
	hostB := f.project("host-b")
	hostC := f.project("host-c")
	hostD := f.project("host-d")
	hostE := f.project("host-e")
	hostF := f.project("host-f")
	coordA := f.project("coord-a")
	coordB := f.project("coord-b")
	coordC := f.project("coord-c")

	repo := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	snap, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: repo, Number: 99, Title: "Unified multi-takeover delivery", URL: "https://github.com/test/repo/issues/99", State: "open", CreatedAt: f.clock.now(), UpdatedAt: f.clock.now(), FetchedAt: f.clock.now()})
	testassert.NoErr(t, err)

	encoded, err := issue.MarshalImportSnapshot(snap)
	testassert.NoErr(t, err)

	rawImp, err := hostA.ImportIssue(ctx, "mt-issue-import", api.IssueImport{Snapshot: encoded, Language: "en"})
	testassert.NoErr(t, err)

	var imported issue.ImportResult
	testassert.NoErr(t, json.Unmarshal(rawImp, &imported))

	anchorCard, err := hostA.Show(ctx, imported.TaskID)
	testassert.NoErr(t, err)

	anchorText := strings.ReplaceAll(anchorCard.Text, "<FILL_IN>", "filled")
	anchorText = strings.Replace(anchorText, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	anchorText = strings.Replace(anchorText, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	anchorText = strings.Replace(anchorText, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	anchorText = strings.Replace(anchorText, "## DISCUSSION\n", "## DISCUSSION\n\nCARD_REVIEW: PASS\nSELF_REVIEW: PASS\n", 1)
	anchorText = strings.Replace(anchorText, "## SUMMARY", "## SUMMARY\n\nMulti-takeover group delivery resolved issue #99. Verified: go test ./...\n", 1)
	anchorCard, err = hostA.PutDocument(ctx, "mt-anchor-spec", imported.TaskID, api.Document{Path: "spec.md", Text: anchorText, ExpectedRevision: anchorCard.Revision}, nil)
	testassert.NoErr(t, err)

	anchorCard, err = hostA.Move(ctx, "mt-anchor-todo", imported.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)

	anchorCard = withTaskBranch(t, hostA, anchorCard)

	sourceBindLine := "SOURCE_ISSUE: " + imported.SourceKey + " (anchor: " + imported.TaskID + ")\n"
	createSibling := func(p *client.Project, slug string) api.Task {
		t.Helper()
		card := withTaskBranch(t, p, todoTask(t, p, slug, group))
		updated := strings.Replace(card.Text, "## DISCUSSION\n", "## DISCUSSION\n\n"+sourceBindLine, 1)
		card, err := p.PutDocument(ctx, "bind-"+slug, card.TaskID, api.Document{Path: "spec.md", Text: updated, ExpectedRevision: card.Revision}, nil)
		testassert.NoErr(t, err)

		return card
	}
	card1 := createSibling(hostB, "mt-sib1")
	card2 := createSibling(hostC, "mt-sib2-cancel")
	card3 := createSibling(hostD, "mt-sib3")

	g0, err := claim(t, hostA, anchorCard.TaskID, "host-a")
	testassert.NoErr(t, err)

	g1Old, err := claim(t, hostB, card1.TaskID, "host-b")
	testassert.NoErr(t, err)

	g2, err := claim(t, hostC, card2.TaskID, "host-c")
	testassert.NoErr(t, err)

	g3Old, err := claim(t, hostD, card3.TaskID, "host-d")
	testassert.NoErr(t, err)

	m0 := &mtMember{host: hostA, hostID: "host-a", taskID: anchorCard.TaskID, grant: g0, delivery: v1SHA}
	m1 := &mtMember{host: hostB, hostID: "host-b", taskID: card1.TaskID, grant: g1Old, delivery: v1SHA}
	m2 := &mtMember{host: hostC, hostID: "host-c", taskID: card2.TaskID, grant: g2, cancel: true}
	m3 := &mtMember{host: hostD, hostID: "host-d", taskID: card3.TaskID, grant: g3Old, delivery: v1SHA}

	_, err = hostE.Takeover(ctx, "preempt-active-m1", m1.taskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-e", ExecutionID: "exec-e-preempt", Owner: "codex", Decision: "illegal preemption", ExpectedGeneration: g1Old.Claim.Generation})

	expectCode(t, err, api.CodeLeaseActive)

	f.clock.advance(45 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(hostA.Renew(ctx, m0.taskID, m0.claim())))
	testassert.NoErr(t, testassert.ErrOf(hostC.Renew(ctx, m2.taskID, m2.claim())))

	f.clock.advance(46 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(hostA.Renew(ctx, m0.taskID, m0.claim())))
	testassert.NoErr(t, testassert.ErrOf(hostC.Renew(ctx, m2.taskID, m2.claim())))

	g1New, err := hostE.Takeover(ctx, "takeover-m1", m1.taskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-e", ExecutionID: "exec-host-e-m1", Owner: "codex", Decision: "user: takeover lapsed m1", ExpectedGeneration: g1Old.Claim.Generation})
	testassert.False(t, err != nil || g1New.Claim.Generation != 2, "m1 takeover: %+v %v", g1New, err)

	g3New, err := hostF.Takeover(ctx, "takeover-m3", m3.taskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-f", ExecutionID: "exec-host-f-m3", Owner: "codex", Decision: "user: takeover lapsed m3", ExpectedGeneration: g3Old.Claim.Generation})
	testassert.False(t, err != nil || g3New.Claim.Generation != 2, "m3 takeover: %+v %v", g3New, err)

	_, err = hostB.Renew(ctx, m1.taskID, client.Claim{Token: g1Old.Token, Generation: g1Old.Claim.Generation})
	expectCode(t, err, api.CodeTakenOver)
	_, err = hostD.Move(ctx, "stale-m3-move", m3.taskID, api.Move{State: "review", DeliveryCommit: v1SHA}, &client.Claim{Token: g3Old.Token, Generation: g3Old.Claim.Generation})
	expectCode(t, err, api.CodeTakenOver)

	m1.host, m1.hostID, m1.grant = hostE, "host-e", g1New
	m3.host, m3.hostID, m3.grant = hostF, "host-f", g3New
	testassert.NoErr(t, testassert.ErrOf(m1.host.Execution(ctx, "confirm-m1-takeover", m1.taskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, m1.claim())))
	testassert.NoErr(t, testassert.ErrOf(m3.host.Execution(ctx, "confirm-m3-takeover", m3.taskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, m3.claim())))

	recordNoResiduals(t, m0.host, m0.taskID, m0.claim())
	recordNoResiduals(t, m3.host, m3.taskID, m3.claim())
	m1Claim := m1.claim()
	rec1, err := m1.host.RecordResiduals(ctx, "mt-res-m1", m1.taskID, residualRecord("follow-up benchmark deferred"), &m1Claim)
	testassert.False(t, err != nil || len(rec1.Items) != 1, "record m1 residual: %+v %v", rec1, err)

	residualItemID := rec1.Items[0].ItemID
	testassert.NoErr(t, testassert.ErrOf(m1.host.TriageResiduals(ctx, "mt-res-agent-prop", api.ResidualAuthorAgent, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: residualItemID, State: "batched", Ref: "bench-wave"}}, RecordedBy: "triage-agent"})))

	liveMembers := []*mtMember{m0, m1, m3}
	liveIDs := []string{m0.taskID, m1.taskID, m3.taskID}
	allMembers := []*mtMember{m0, m1, m2, m3}
	allIDs := []string{m0.taskID, m1.taskID, m2.taskID, m3.taskID}
	for _, m := range liveMembers {
		stageDelivery(t, m.host, m.grant, v1SHA)
		own := m.claim()
		testassert.NoErr(t, testassert.ErrOf(m.host.Move(ctx, "to-review-"+m.taskID, m.taskID, api.Move{State: "review", DeliveryCommit: v1SHA}, &own)))
	}

	_, lease1 := claimGroupCoordinator(t, coordA, group, allIDs)
	testassert.Eq(t, lease1.Claim.Generation, 1, "expected coord gen 1, got %d", lease1.Claim.Generation)

	cwd := "project:" + coordA.ID()
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "mt-plan-1", Sealed: false, Author: "coordinator", Basis: "multi-takeover group review",
		CWD: cwd, ReportLanguage: "en", TaskIDs: liveIDs,
		Batches: []board.ReviewPlanBatch{{BatchID: "mt-batch-1", TaskIDs: liveIDs, Base: base1, TargetCommit: v1SHA, Requirements: required()}},
	}
	testassert.NoErr(t, testassert.ErrOf(coordA.ReviewPlan(ctx, "mt-write-plan", plan, mtCoordProof(t, coordA, lease1, liveIDs, ""))))

	m2Claim := m2.claim()
	testassert.NoErr(t, testassert.ErrOf(hostC.Move(ctx, "mt-withdraw-m2", m2.taskID, api.Move{State: "archived", Result: "cancelled", Reason: "scope withdrawn", Decision: "user-withdraw-m2"}, &m2Claim)))

	prematureReq := mtDeliverRequest(t, coordA, group, lease1.Claim.ExecutionID, "mt-premature", base1, v1SHA, allMembers)
	_, err = coordA.ClaimIntegration(ctx, "mt-premature", prematureReq, *mtCoordProof(t, coordA, lease1, liveIDs, ""))
	expectCode(t, err, api.CodeBoardRejected)

	writer := coordWriter[:64]
	prep1 := api.ReviewPrepare{
		Input: board.ReviewInput{RunID: "mt-pmqa-1", BatchID: "mt-batch-1", TaskIDs: liveIDs, Role: "PMQA", Reviewer: "claude", Model: "opus", Effort: "high", CWD: cwd, Base: base1, Commit: v1SHA, ReportLanguage: "en"},

		Requirements: required(),
		Originals:    map[string][]byte{"task-context.md": []byte("frozen"), "review-context.md": []byte("ctx")},
		Version:      "test",
		WriterHash:   board.ReviewDigest([]byte(writer)),
	}
	rawRun1, err := coordA.ReviewRuntime(ctx, "prep-run1", prep1.Input.RunID, "prepare", prep1, mtCoordProof(t, coordA, lease1, liveIDs, writer))
	testassert.NoErr(t, err)

	var prepared1 board.ReviewPreparation
	testassert.NoErr(t, json.Unmarshal(rawRun1, &prepared1))

	run1 := prepared1.Run
	fin1 := runtimeFinalization(run1)
	fin1.Report = []byte(findingReport)
	rawFin1, err := coordA.ReviewRuntime(ctx, "fin-run1", run1.RunID, "finalize", fin1, &client.Claim{ReviewWriter: writer})
	testassert.NoErr(t, err)
	testassert.NoErr(t, json.Unmarshal(rawFin1, &run1))
	testassert.NoErr(t, testassert.ErrOf(coordA.ReviewRuntime(ctx, "pub-run1", run1.RunID, "publish", map[string]string{}, mtCoordProof(t, coordA, lease1, liveIDs, writer))))
	testassert.NoErr(t, testassert.ErrOf(coordA.ReviewAction(ctx, "assign-run1", "assign", board.ReviewAssignment{RunID: run1.RunID, BatchID: run1.BatchID, Author: "coordinator", Basis: "assign PM-01 to m1", Items: map[string][]string{"PM-01": {m1.taskID}}}, mtCoordProof(t, coordA, lease1, liveIDs, ""))))

	fixInput := board.DispatchInput{
		ID: "mt-fix-m1", TaskID: m1.taskID, Kind: "fix", Message: "Fix PM-01", Base: v1SHA,
		Evidence: board.DispatchEvidence{Fix: &board.DispatchFixBinding{BatchID: run1.BatchID, Findings: []board.DispatchFindingReference{{FindingRef: board.FindingRef{RunID: run1.RunID, FindingID: "PM-01"}}}}},
	}
	m1Card, err := m1.host.Show(ctx, m1.taskID)
	testassert.NoErr(t, err)

	fixRound, err := m1.host.DispatchAction(ctx, "prep-fix-m1", m1.taskID, "prepare", api.DispatchCommand{Input: &fixInput, CardRevision: m1Card.Revision}, m1.claim())
	testassert.NoErr(t, err)

	m1Proof := m1.claim()
	testassert.NoErr(t, testassert.ErrOf(m1.host.Move(ctx, "fix-work-m1", m1.taskID, api.Move{State: "working", Authorization: fixRound.Authorization}, &m1Proof)))

	m1Card, err = m1.host.Show(ctx, m1.taskID)
	testassert.NoErr(t, err)

	disp := board.ReviewDisposition{
		RecordID: "mt-disp-pm01", RunID: run1.RunID, BatchID: run1.BatchID, TaskID: m1.taskID, FindingID: "PM-01",
		Author: m1.grant.Claim.Owner, ReportHash: board.ReviewDigest([]byte(findingReport)),
		Original: "needs a fix", Status: "fixed", Basis: "applied fix", FixCommit: fixSHA, Verification: "tests pass",
		Authorization: &fixRound.Authorization,
	}
	testassert.NoErr(t, testassert.ErrOf(m1.host.ReviewAction(ctx, "disp-m1", "disposition", server.ReviewDispositionSubmission{Disposition: disp, ExpectedRevision: m1Card.Revision}, &m1Proof)))

	stageDelivery(t, m1.host, m1.grant, fixSHA)
	testassert.NoErr(t, testassert.ErrOf(m1.host.Move(ctx, "fix-rev-m1", m1.taskID, api.Move{State: "review", DeliveryCommit: fixSHA, Authorization: fixRound.Authorization}, &m1Proof)))

	m1.delivery = fixSHA

	_, err = coordB.ClaimGroup(ctx, "preempt-coord1", group, api.GroupClaim{
		BranchMode: "main-develop", ExecutionID: "coord-b-preempt", ExpectedGeneration: lease1.Claim.Generation,
		Decision: "illegal preemption",
		Request:  board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "tok-preempt", Basis: "illegal", Members: allIDs, ExpectedRevision: lease1.Checkpoint.Revision, ExpectedEpoch: lease1.Checkpoint.Authority.Epoch},
	}, nil)
	expectCode(t, err, api.CodeLeaseActive)

	lease2 := mtTakeoverGroupCoordinator(t, f, coordB, group, allIDs, "coord-exec-gen2", lease1, mtRenewLiveMembers(t, liveMembers...))
	testassert.Eq(t, lease2.Claim.Generation, 2, "expected coord gen 2, got %d", lease2.Claim.Generation)

	_, err = coordA.RenewGroup(ctx, group, client.Claim{Token: lease1.Token, Generation: lease1.Claim.Generation})
	expectCode(t, err, api.CodeTakenOver)

	advance := board.ReviewAdvance{PreviousTarget: v1SHA, Target: fixSHA, Reason: "m1 fixed PM-01", Deliveries: map[string]string{fixSHA: m1.taskID}}
	prep2 := api.ReviewPrepare{
		Input: board.ReviewInput{RunID: "mt-pmqa-2", BatchID: "mt-batch-1", TaskIDs: liveIDs, Role: "PMQA", Reviewer: "claude", Model: "opus", Effort: "high", CWD: cwd, Base: base1, Commit: fixSHA, PreviousRunID: run1.RunID, ReviewedCommit: v1SHA, ReportLanguage: "en"},

		Advance:      &advance,
		Requirements: required(),
		Originals:    map[string][]byte{"task-context.md": []byte("frozen"), "review-context.md": []byte("ctx")},
		Version:      "test",
		WriterHash:   board.ReviewDigest([]byte(writer)),
	}
	rawRun2, err := coordB.ReviewRuntime(ctx, "prep-run2", prep2.Input.RunID, "prepare", prep2, mtCoordProof(t, coordB, lease2, liveIDs, writer))
	testassert.NoErr(t, err)

	var prepared2 board.ReviewPreparation
	testassert.NoErr(t, json.Unmarshal(rawRun2, &prepared2))

	run2 := prepared2.Run
	fin2 := runtimeFinalization(run2)
	fin2.Report = []byte(cleanReviewReport)
	rawFin2, err := coordB.ReviewRuntime(ctx, "fin-run2", run2.RunID, "finalize", fin2, &client.Claim{ReviewWriter: writer})
	testassert.NoErr(t, err)
	testassert.NoErr(t, json.Unmarshal(rawFin2, &run2))
	testassert.NoErr(t, testassert.ErrOf(coordB.ReviewRuntime(ctx, "pub-run2", run2.RunID, "publish", map[string]string{}, mtCoordProof(t, coordB, lease2, liveIDs, writer))))
	testassert.NoErr(t, testassert.ErrOf(coordB.ReviewAction(ctx, "assign-run2", "assign", board.ReviewAssignment{RunID: run2.RunID, BatchID: run2.BatchID, Author: "coordinator", Basis: "clean re-review", Items: map[string][]string{}}, mtCoordProof(t, coordB, lease2, liveIDs, ""))))

	rawView, err := coordB.ReviewBatchView(ctx, "mt-batch-1")
	testassert.NoErr(t, err)

	var bView board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(rawView, &bView))

	closeReq := board.ReviewCloseRequest{
		BatchID: "mt-batch-1", ExpectedRevision: bView.Batch.Revision, ViewHash: board.ReviewViewDigest(bView),
		Author: "coordinator",
		Roles:  map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run2.RunID, PassedAt: fixSHA, Basis: "clean post-rework review"}},
	}
	closeEdges, _, err := board.ReviewClosureEdges(bView, closeReq)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(coordB.ReviewClose(ctx, "close-mt-batch-1", map[string]any{"request": closeReq, "evidence": board.ReviewGitEvidence{CWD: cwd, Head: fixSHA, VerifiedAt: f.clock.now().UTC().Format(time.RFC3339Nano), Edges: closeEdges}}, mtCoordProof(t, coordB, lease2, liveIDs, ""))))

	sealExt := board.ReviewPlanExtension{PlanID: "mt-plan-1", ExpectedRevision: readPlan(t, coordB, "mt-plan-1").Revision, Seal: true, Author: "coordinator", Basis: "review complete"}
	testassert.NoErr(t, testassert.ErrOf(coordB.ReviewAction(ctx, "seal-mt-plan-1", "extend-plan", sealExt, mtCoordProof(t, coordB, lease2, liveIDs, ""))))

	lease3 := mtTakeoverGroupCoordinator(t, f, coordC, group, allIDs, "coord-exec-gen3", lease2, mtRenewLiveMembers(t, liveMembers...))
	testassert.Eq(t, lease3.Claim.Generation, 3, "expected coord gen 3, got %d", lease3.Claim.Generation)

	_, err = coordB.RenewGroup(ctx, group, client.Claim{Token: lease2.Token, Generation: lease2.Claim.Generation})
	expectCode(t, err, api.CodeTakenOver)
	staleCoordDeliver := mtDeliverRequest(t, coordB, group, lease2.Claim.ExecutionID, "stale-coord-deliv", base1, fixSHA, allMembers)
	_, err = coordB.ClaimIntegration(ctx, "stale-coord-deliv", staleCoordDeliver, client.Claim{Token: lease2.Token, Generation: lease2.Claim.Generation})
	expectCode(t, err, api.CodeTakenOver)

	forgedReq := mtDeliverRequest(t, coordC, group, lease3.Claim.ExecutionID, "forged-withdrawn", base1, fixSHA, allMembers)
	forgedReq.Members[2].DeliveryCommit = fixSHA
	_, err = coordC.ClaimIntegration(ctx, "forged-withdrawn", forgedReq, client.Claim{Token: lease3.Token, Generation: lease3.Claim.Generation})
	expectCode(t, err, api.CodeEvidenceIncomplete)

	coord3Proof := client.Claim{Token: lease3.Token, Generation: lease3.Claim.Generation}
	renewAll := mtRenewLiveMembers(t, liveMembers...)
	advancePastTargetTTL := func() {
		for range 2 {
			f.clock.advance(46 * time.Second)
			renewAll()
			testassert.NoErr(t, testassert.ErrOf(coordC.RenewGroup(ctx, group, coord3Proof)))
		}
	}
	startPushingTarget := func(keyPrefix, execID string, wantGen uint64) (api.IntegrationGrant, client.Claim) {
		req := mtDeliverRequest(t, coordC, group, lease3.Claim.ExecutionID, execID, base1, fixSHA, allMembers)
		grant, err := coordC.ClaimIntegration(ctx, keyPrefix+"-claim", req, coord3Proof)
		testassert.False(t, err != nil || grant.Integration.Generation != wantGen, "claim target gen %d: %+v %v", wantGen, grant, err)

		proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}
		obs, err := coordC.IntegrationObservation(ctx, targetID)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(coordC.IntegrationAction(ctx, keyPrefix+"-pushing", targetID, api.IntegrationCommand{Action: "pushing", ExpectedRevision: grant.Integration.Revision, ObservedTarget: base1, ObservationTicket: obs.Ticket}, proof)))

		preempt := mtDeliverRequest(t, coordC, group, lease3.Claim.ExecutionID, execID+"-preempt", base1, fixSHA, allMembers)
		_, err = coordC.ClaimIntegration(ctx, keyPrefix+"-preempt", preempt, coord3Proof)
		expectCode(t, err, api.CodeLeaseActive)
		return grant, proof
	}

	grantGen2, target2Proof := startPushingTarget("mt-target-gen2", "exec-target-gen2", 2)
	advancePastTargetTTL()

	grantGen3, target3Proof := startPushingTarget("mt-target-gen3", "exec-target-gen3", 3)
	advancePastTargetTTL()

	const finalExecID = "exec-target-gen4"
	reqGen4 := mtDeliverRequest(t, coordC, group, lease3.Claim.ExecutionID, finalExecID, base1, fixSHA, allMembers)
	grantGen4, err := coordC.ClaimIntegration(ctx, "mt-claim-target-gen4", reqGen4, coord3Proof)
	testassert.False(t, err != nil || grantGen4.Integration.Generation != 4, "claim target gen 4: %+v %v", grantGen4, err)

	obsAfter4, err := coordC.IntegrationObservation(ctx, targetID)
	testassert.NoErr(t, err)

	for _, stale := range []struct {
		key   string
		grant api.IntegrationGrant
		proof client.Claim
	}{
		{"stale-target-gen2-confirm", grantGen2, target2Proof},
		{"stale-target-gen3-confirm", grantGen3, target3Proof},
	} {
		_, err = coordC.IntegrationAction(ctx, stale.key, targetID, api.IntegrationCommand{Action: "confirm", ExpectedRevision: stale.grant.Integration.Revision + 1, ObservedTarget: fixSHA, ObservedAt: f.clock.now(), ObservationTicket: obsAfter4.Ticket, Edges: []api.IntegrationEdge{{Ancestor: fixSHA, Descendant: fixSHA}}}, stale.proof)
		expectCode(t, err, api.CodeTakenOver)
	}

	confirmGroupIntegration(t, f, coordC, grantGen4, base1, fixSHA)

	histExec, err := coordC.IntegrationExecution(ctx, targetID, histExecID)
	testassert.False(t, err != nil || histExec.Phase != "integrated" || histExec.ObservedTarget != base1 || histExec.Generation != 1, "historical gen-1 execution readback failed: %+v %v", histExec, err)

	latestExec, err := coordC.IntegrationExecution(ctx, targetID, finalExecID)
	testassert.False(t, err != nil || latestExec.Phase != "integrated" || latestExec.ObservedTarget != fixSHA || latestExec.Generation != 4, "latest gen-4 execution readback failed: %+v %v", latestExec, err)

	query := api.IssueResultQuery{SourceKey: imported.SourceKey, TaskID: imported.TaskID}
	testassert.Err(t, testassert.ErrOf(hostA.IssueResult(ctx, query)), "IssueResult admitted group before members completed wrap-up into done/")

	byID := make(map[string]api.IntegrationMember, len(latestExec.Request.Members))
	for _, im := range latestExec.Request.Members {
		byID[im.TaskID] = im
	}
	for _, m := range liveMembers {
		receipt, err := m.host.TaskIntegration(ctx, m.taskID)
		testassert.False(t, err != nil || receipt.Phase != "integrated" || receipt.Request.ExecutionID != finalExecID, "member %s receipt: %+v %v", m.taskID, receipt, err)

		card, err := m.host.Show(ctx, m.taskID)
		testassert.NoErr(t, err)

		wrap := wrapUpRound(t, m.host, byID[m.taskID], receipt, "wrap-"+m.taskID)
		prepWrap, err := m.host.DispatchAction(ctx, "prep-wrap-"+m.taskID, m.taskID, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: card.Revision}, m.claim())
		testassert.NoErr(t, err)

		own := m.claim()
		testassert.NoErr(t, testassert.ErrOf(m.host.Move(ctx, "wrap-work-"+m.taskID, m.taskID, api.Move{State: "working", Authorization: prepWrap.Authorization}, &own)))

		doneCard, err := m.host.Move(ctx, "wrap-done-"+m.taskID, m.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: fixSHA, Authorization: prepWrap.Authorization}, &own)
		testassert.False(t, err != nil || doneCard.State != "done", "wrap done %s: %+v %v", m.taskID, doneCard, err)
	}

	m2Card, err := coordC.Show(ctx, m2.taskID)
	testassert.False(t, err != nil || m2Card.State != "archived" || !strings.Contains(m2Card.Text, "- RESULT: cancelled"), "withdrawn m2 final state: %+v %v", m2Card, err)

	_, err = coordC.TaskIntegration(ctx, m2.taskID)
	expectCode(t, err, api.CodeNotFound)

	resDetail, err := hostE.Residual(ctx, residualItemID)
	testassert.False(t, err != nil || resDetail.Item.EffectiveState != "open" || resDetail.Item.Proposal == nil || resDetail.Item.Proposal.AuthorKind != api.ResidualAuthorAgent, "residual before human triage: %+v %v", resDetail, err)
	testassert.NoErr(t, testassert.ErrOf(hostE.AcceptResidualProposals(ctx, "mt-human-accept", api.ResidualAuthorHuman, api.ResidualAcceptRequest{Task: m1.taskID, RecordedBy: "human-reviewer"})))

	resAfter, err := hostE.Residual(ctx, residualItemID)
	testassert.False(t, err != nil || resAfter.Item.EffectiveState != "batched" || resAfter.Item.Proposal != nil, "residual after human triage: %+v %v", resAfter, err)

	cA, err := client.New(f.http.URL, "host-a")
	testassert.NoErr(t, err)

	home := filepath.Join(server.FastTempDir(t), "client-home")
	testassert.NoErr(t, os.MkdirAll(home, 0o700))

	info, err := cA.ProjectByName(ctx, "demo")
	testassert.NoErr(t, err)

	sess := &remote.Session{Client: cA, Project: hostA, Info: info, ServerURL: f.http.URL, Home: home}
	localRoot, err := sess.LocalDataRoot()
	testassert.NoErr(t, err)

	issueCtx := issue.WithRemoteResult(ctx, sess, server.FastTempDir(t))
	prov := &groupIssueStubProvider{repo: repo, sourceKey: imported.SourceKey, state: "open", stateVersion: "open-v1", actorID: 7}
	view, err := issue.InspectResult(issueCtx, prov, localRoot, repo, 99, imported.TaskID)
	testassert.NoErr(t, err)

	admittedIDs := make([]string, 0, len(view.Cards))
	for _, card := range view.Cards {
		admittedIDs = append(admittedIDs, card.TaskID)
	}
	testassert.True(t, slices.Equal(slices.Sorted(slices.Values(admittedIDs)), slices.Sorted(slices.Values(liveIDs))), "admitted issue work set = %v, want %v (withdrawn %s excluded)", admittedIDs, liveIDs, m2.taskID)

	var criteriaCount int
	for _, card := range view.Cards {
		section, _ := board.SectionBody(card.Spec, "ACCEPTANCE_CRITERIA")
		for line := range strings.SplitSeq(section, "\n") {
			if strings.HasPrefix(line, "- [ ] ") || strings.HasPrefix(line, "- [x] ") {
				criteriaCount++
			}
		}
	}
	outcomes := make([]string, criteriaCount)
	for i := range outcomes {
		outcomes[i] = "met"
	}
	pub, err := issue.ApplyResult(issueCtx, prov, localRoot, repo, 99, imported.TaskID, issue.ResultProposal{
		Token: view.Token, Outcomes: outcomes,
		Checks:             []issue.ResultCheck{{Command: "go test ./...", Status: "pass"}},
		Body:               "Multi-takeover 4-member delivery completed and verified.",
		FullyResolved:      true,
		ResolutionEvidence: "Multi-takeover group delivery resolved issue #99.",
	})
	testassert.False(t, err != nil || prov.posts != 1, "apply issue result: %+v %v posts=%d", pub, err, prov.posts)

	view, err = issue.InspectResult(issueCtx, prov, localRoot, repo, 99, imported.TaskID)
	testassert.NoErr(t, err)

	if _, err := issue.DecideResult(issueCtx, prov, localRoot, repo, 99, imported.TaskID, issue.ResultDecision{Token: view.Token, Version: pub.Version, Decision: "yes", UserReference: "mt-close-v1"}); err != nil || prov.closes != 1 {
		t.Fatalf("decide issue close: %v closes=%d", err, prov.closes)
	}
	central, err := hostA.IssueResult(ctx, query)
	testassert.False(t, err != nil || central.Revision == 0, "central issue readback: rev=%d err=%v", central.Revision, err)

	var store issue.ResultStore
	testassert.NoErr(t, json.Unmarshal(central.Store, &store))

	rec := store.Records[pub.Version]
	testassert.False(t, rec == nil || rec.Status != "published" || len(rec.Decisions) != 1 || rec.Decisions[0].Status != "closed", "unexpected persisted issue record: %+v", rec)
}

func TestMultiTakeoverPaged257RosterAcrossCoordinatorAndTargetTakeover(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFixture(t)
	hostPeer := f.project("host-peer")
	coordA := f.project("coord-a")
	coordB := f.project("coord-b")

	const (
		group = "20261211-paged-257-group"
		size  = 257
	)
	peer := startGroupMember(t, f, hostPeer, "host-peer", "paged-contributor", group, coordTarget, false)
	members := seedRosterWithdrawals(t, f, group, size-1)
	members = append(members, peer)
	ids := make([]string, len(members))
	for i, m := range members {
		ids[i] = m.taskID
	}

	cwd, holder := "project:"+hostPeer.ID(), peer.claim()
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "paged-257-plan", Sealed: true, Author: "codex", Basis: "review 257-member roster",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{peer.taskID},
		Batches: []board.ReviewPlanBatch{{BatchID: "paged-257-batch", TaskIDs: []string{peer.taskID}, Base: coordBase, TargetCommit: coordTarget, Requirements: notApplicable()}},
	}
	testassert.NoErr(t, testassert.ErrOf(hostPeer.ReviewPlan(ctx, "paged-plan", plan, &holder)))

	closeNABatchOverHTTP(t, hostPeer, "paged-257-batch", cwd, coordTarget, &holder)

	reqCoord1, lease1 := claimGroupCoordinator(t, coordA, group, ids)
	renewPeer := func() {
		testassert.NoErr(t, testassert.ErrOf(hostPeer.Renew(ctx, peer.taskID, holder)), "renew peer")
	}
	lease2 := mtTakeoverGroupCoordinator(t, f, coordB, group, ids, "paged-coord-gen2", lease1, renewPeer)
	testassert.Eq(t, lease2.Claim.Generation, 2, "expected paged coord gen 2, got %d", lease2.Claim.Generation)

	staleIn := groupDeliverInput(t, coordA, group, reqCoord1.ExecutionID, "paged-stale-coord", coordBase, coordTarget, members)
	_, err := coordA.ClaimIntegration(ctx, "paged-stale-coord", staleIn, client.Claim{Token: lease1.Token, Generation: lease1.Claim.Generation})
	expectCode(t, err, api.CodeTakenOver)

	coord2Proof := client.Claim{Token: lease2.Token, Generation: lease2.Claim.Generation}
	inGen1 := groupDeliverInput(t, coordB, group, lease2.Claim.ExecutionID, "paged-target-gen1", coordBase, coordTarget, members)
	g1, err := coordB.ClaimIntegration(ctx, "paged-claim-gen1", inGen1, coord2Proof)
	testassert.False(t, err != nil || g1.Integration.Generation != 1 || len(g1.Integration.Request.Members) != size, "paged target gen 1: gen=%d len=%d err=%v", g1.Integration.Generation, len(g1.Integration.Request.Members), err)

	obs1, err := coordB.IntegrationObservation(ctx, g1.Integration.ID)
	testassert.NoErr(t, err)

	t1Proof := client.Claim{Token: g1.Token, Generation: g1.Integration.Generation}
	testassert.NoErr(t, testassert.ErrOf(coordB.IntegrationAction(ctx, "paged-push-gen1", g1.Integration.ID, api.IntegrationCommand{Action: "pushing", ExpectedRevision: g1.Integration.Revision, ObservedTarget: coordBase, ObservationTicket: obs1.Ticket}, t1Proof)))

	f.clock.advance(45 * time.Second)
	renewPeer()
	testassert.NoErr(t, testassert.ErrOf(coordB.RenewGroup(ctx, group, coord2Proof)))

	f.clock.advance(46 * time.Second)
	renewPeer()
	testassert.NoErr(t, testassert.ErrOf(coordB.RenewGroup(ctx, group, coord2Proof)))

	inGen2 := groupDeliverInput(t, coordB, group, lease2.Claim.ExecutionID, "paged-target-gen2", coordBase, coordTarget, members)
	g2, err := coordB.ClaimIntegration(ctx, "paged-claim-gen2", inGen2, coord2Proof)
	testassert.False(t, err != nil || g2.Integration.Generation != 2 || len(g2.Integration.Request.Members) != size, "paged target gen 2: gen=%d len=%d err=%v", g2.Integration.Generation, len(g2.Integration.Request.Members), err)

	obs2, err := coordB.IntegrationObservation(ctx, g2.Integration.ID)
	testassert.NoErr(t, err)

	_, err = coordB.IntegrationAction(ctx, "paged-stale-confirm-gen1", g1.Integration.ID, api.IntegrationCommand{Action: "confirm", ExpectedRevision: g1.Integration.Revision + 1, ObservedTarget: coordTarget, ObservedAt: f.clock.now(), ObservationTicket: obs2.Ticket, Edges: []api.IntegrationEdge{{Ancestor: coordTarget, Descendant: coordTarget}}}, t1Proof)
	expectCode(t, err, api.CodeTakenOver)

	confirmGroupIntegration(t, f, coordB, g2, coordBase, coordTarget)

	receipt, err := hostPeer.TaskIntegration(ctx, peer.taskID)
	testassert.False(t, err != nil || receipt.Phase != "integrated" || receipt.Generation != 2 || len(receipt.Request.Members) != size, "paged peer receipt: phase=%s gen=%d len=%d err=%v", receipt.Phase, receipt.Generation, len(receipt.Request.Members), err)

	var contributor api.IntegrationMember
	for _, m := range receipt.Request.Members {
		if m.TaskID == peer.taskID {
			contributor = m
			break
		}
	}
	wrap := wrapUpRound(t, hostPeer, contributor, receipt, "wrap-paged-257")
	w, err := hostPeer.DispatchAction(ctx, "prep-wrap-257", peer.taskID, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: contributor.Revision}, holder)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(hostPeer.Move(ctx, "work-wrap-257", peer.taskID, api.Move{State: "working", Authorization: w.Authorization}, &holder)))
	testassert.NoErr(t, testassert.ErrOf(hostPeer.Move(ctx, "done-wrap-257", peer.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: w.Authorization}, &holder)))

	list, err := hostPeer.ListWithOptions(ctx, api.TaskListOptions{Group: group})
	testassert.False(t, err != nil || len(list.Tasks) != size, "final 257-member list len=%d err=%v", len(list.Tasks), err)

	_, err = hostPeer.TaskIntegration(ctx, members[0].taskID)
	expectCode(t, err, api.CodeNotFound)
}

package server_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

type groupDeliveryMember struct {
	host     *client.Project
	hostID   string
	taskID   string
	grant    api.ClaimGrant
	delivery string
	execKind string // "launcher" or "claim"
	done     bool
}

func (m groupDeliveryMember) claim() client.Claim {
	return client.Claim{Token: m.grant.Token, Generation: m.grant.Claim.Generation}
}

func startGroupMember(t *testing.T, f *fixture, p *client.Project, hostID, slug, group, commit string, launcher bool) groupDeliveryMember {
	t.Helper()
	task := todoTask(t, p, slug, group)
	task = withTaskBranch(t, p, task)
	req := api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    hostID,
		ExecutionID: "exec-" + slug,
		Owner:       "codex",
	}
	kind := "claim"
	if launcher {
		kind = "launcher"
		req.Start = &api.StartInput{Session: "codex session-" + slug}
	}
	grant, err := p.Claim(t.Context(), "", task.TaskID, req)
	if err != nil {
		t.Fatal(err)
	}
	own := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	recordNoResiduals(t, p, task.TaskID, own)
	if launcher {
		grant.Task, err = p.Execution(t.Context(), "", task.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, own)
		if err != nil {
			t.Fatal(err)
		}
	}
	stageDelivery(t, p, grant, commit)
	if _, err = p.Move(t.Context(), "", task.TaskID, api.Move{State: "review", DeliveryCommit: commit}, &own); err != nil {
		t.Fatal(err)
	}
	return groupDeliveryMember{
		host:     p,
		hostID:   hostID,
		taskID:   task.TaskID,
		grant:    grant,
		delivery: commit,
		execKind: kind,
	}
}

func claimGroupCoordinator(t *testing.T, coordinator *client.Project, group string, taskIDs []string) (api.GroupClaim, api.GroupGrant) {
	t.Helper()
	req := api.GroupClaim{
		BranchMode:  "main-develop",
		ExecutionID: "coord-" + group,
		Request: board.CoordinatorClaim{
			GroupID: group,
			Owner:   "codex",
			Token:   "public-coord-session",
			Basis:   "group delivery refusal fixture",
			Members: taskIDs,
		},
	}
	lease, err := coordinator.ClaimGroup(t.Context(), "", group, req, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req, lease
}

func closeNABatchOffline(t *testing.T, root, batchID, cwd, target string) {
	t.Helper()
	v, err := board.ReadReviewBatchView(root, batchID)
	if err != nil {
		t.Fatal(err)
	}
	req := board.ReviewCloseRequest{
		BatchID:          v.Batch.BatchID,
		ExpectedRevision: v.Batch.Revision,
		ViewHash:         board.ReviewViewDigest(v),
		Author:           "coordinator",
		Roles:            map[string]board.ReviewRoleConclusion{},
	}
	edges, _, err := board.ReviewClosureEdges(v, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := board.CloseReviewBatch(root, req, board.ReviewGitEvidence{
		CWD:        cwd,
		Head:       target,
		VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Edges:      edges,
	}); err != nil {
		t.Fatal(err)
	}
}

func closeNABatchOverHTTP(t *testing.T, p *client.Project, batchID, cwd, target string, proof *client.Claim) {
	t.Helper()
	raw, err := p.ReviewBatchView(t.Context(), batchID)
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
			CWD:        cwd,
			Head:       target,
			VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano),
			Edges:      edges,
		},
	}
	if _, err := p.ReviewClose(t.Context(), "", body, proof); err != nil {
		t.Fatal(err)
	}
}

func groupDeliverInput(t *testing.T, coordinator *client.Project, group, actorExec, executionID, base, commit string, members []groupDeliveryMember) api.IntegrationRequest {
	t.Helper()
	target := "refs/heads/v2"
	obs, err := coordinator.IntegrationObservation(t.Context(), api.IntegrationID(target))
	if err != nil {
		t.Fatal(err)
	}
	edges := []api.IntegrationEdge{{Ancestor: base, Descendant: commit}, {Ancestor: commit, Descendant: commit}}
	apiMembers := make([]api.IntegrationMember, 0, len(members))
	for _, m := range members {
		shown, err := coordinator.Show(t.Context(), m.taskID)
		if err != nil {
			t.Fatal(err)
		}
		var gen uint64
		if shown.Claim != nil {
			gen = shown.Claim.Generation
		}
		im := api.IntegrationMember{TaskID: m.taskID, Revision: shown.Revision, Generation: gen}
		if !m.done {
			im.DeliveryCommit = m.delivery
			if m.delivery != commit {
				edges = append(edges, api.IntegrationEdge{Ancestor: m.delivery, Descendant: commit})
			}
		}
		apiMembers = append(apiMembers, im)
	}
	req := api.IntegrationRequest{
		Purpose:           "deliver",
		TargetRef:         target,
		BaseCommit:        base,
		ExpectedTarget:    base,
		Commit:            commit,
		GroupID:           group,
		ExecutionID:       executionID,
		ActorExecutionID:  actorExec,
		Decision:          "integrate group delivery into v2",
		Members:           apiMembers,
		ObservationTicket: obs.Ticket,
		Edges:             edges,
	}
	if obs.Integration != nil {
		req.ExpectedRevision, req.ExpectedGeneration = obs.Integration.Revision, obs.Integration.Generation
	}
	return req
}

func confirmGroupIntegration(t *testing.T, f *fixture, coordinator *client.Project, grant api.IntegrationGrant, base, target string) {
	t.Helper()
	cmd, proof := groupConfirmCommand(t, f, coordinator, grant, base, target), client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}
	if _, err := coordinator.IntegrationAction(t.Context(), "", grant.Integration.ID, cmd, proof); err != nil {
		t.Fatal(err)
	}
}

func groupConfirmCommand(t *testing.T, f *fixture, coordinator *client.Project, grant api.IntegrationGrant, base, target string) api.IntegrationCommand {
	t.Helper()
	intProof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}
	obs, err := coordinator.IntegrationObservation(t.Context(), grant.Integration.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.IntegrationAction(t.Context(), "", grant.Integration.ID, api.IntegrationCommand{
		Action: "pushing", ExpectedRevision: grant.Integration.Revision, ObservedTarget: base, ObservationTicket: obs.Ticket,
	}, intProof); err != nil {
		t.Fatal(err)
	}
	obs, err = coordinator.IntegrationObservation(t.Context(), grant.Integration.ID)
	if err != nil {
		t.Fatal(err)
	}
	return api.IntegrationCommand{
		Action: "confirm", ExpectedRevision: grant.Integration.Revision + 1, ObservedTarget: target, ObservedAt: f.clock.now(),
		ObservationTicket: obs.Ticket, Edges: []api.IntegrationEdge{{Ancestor: target, Descendant: target}},
	}
}

func coordBasis(t *testing.T, p *client.Project, ids ...string) api.CoordinatorBasis {
	t.Helper()
	basis := make(api.CoordinatorBasis, 0, len(ids))
	for _, id := range ids {
		card, err := p.Show(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		var gen uint64
		if card.Claim != nil {
			gen = card.Claim.Generation
		}
		basis = append(basis, api.PublicationMember{TaskID: id, Revision: card.Revision, Generation: gen})
	}
	return basis
}

func requireMessageParts(t *testing.T, err error, wantCode string, want, forbid []string) {
	t.Helper()
	expectCode(t, err, wantCode)
	msg := err.Error()
	for _, s := range want {
		if !strings.Contains(msg, s) {
			t.Fatalf("message missing %q:\n%s", s, msg)
		}
	}
	for _, s := range forbid {
		if strings.Contains(msg, s) {
			t.Fatalf("message must not contain %q:\n%s", s, msg)
		}
	}
}

// Regression for the golf incident: a pre-upgrade two-plan state where member 2
// holds its own sealed single-member plan at an earlier commit while members 1
// and 3 closed a group plan at the newer delivery commit. No worker is stopped,
// no clock is advanced, and no lease expires.
func TestGroupDeliveryRefusalGolfScenarioWithoutFreezingWorker(t *testing.T) {
	f := newFixture(t)
	coordinator := f.project("coordinator")
	host1, host2, host3 := f.project("host-1"), f.project("host-2"), f.project("host-3")
	const (
		group       = "20261207-golf-group"
		base        = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		earlyTarget = "a44ea74fa44ea74fa44ea74fa44ea74fa44ea74f"
		finalTarget = "720f5712720f5712720f5712720f5712720f5712"
	)
	m1 := startGroupMember(t, f, host1, "host-1", "golf-c1", group, finalTarget, false)
	m2 := startGroupMember(t, f, host2, "host-2", "golf-c2", group, earlyTarget, false)
	m3 := startGroupMember(t, f, host3, "host-3", "golf-c3", group, finalTarget, false)
	coordReq, lease := claimGroupCoordinator(t, coordinator, group, []string{m1.taskID, m2.taskID, m3.taskID})
	projectID := coordinator.ID()
	cwd := "project:" + projectID

	// Build the pre-upgrade two-plan state offline via CreateHistoricalReviewPlan
	// without advancing f.clock or expiring any lease.
	f.stop()
	root := filepath.Join(f.dir, "projects", api.ProjectDirName("demo"), "board")
	naReqs := map[string]string{"PMQA": "N/A: historical fixture", "Security": "N/A: repository rule"}
	card2Plan := board.ReviewPlan{
		Schema: 1, PlanID: "plan-1", Sealed: true, Author: "codex", Basis: "historical member plan",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m2.taskID},
		Batches: []board.ReviewPlanBatch{{BatchID: "b-card2", TaskIDs: []string{m2.taskID}, Base: base, TargetCommit: earlyTarget, Requirements: naReqs}},
	}
	groupPlan := board.ReviewPlan{
		Schema: 1, PlanID: "plan-group", Sealed: true, Author: "coordinator", Basis: "historical group plan",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m1.taskID, m3.taskID},
		Batches: []board.ReviewPlanBatch{{BatchID: "b-group", TaskIDs: []string{m1.taskID, m3.taskID}, Base: base, TargetCommit: finalTarget, Requirements: naReqs}},
	}
	if err := board.CreateHistoricalReviewPlan(root, card2Plan); err != nil {
		t.Fatal(err)
	}
	closeNABatchOffline(t, root, "b-card2", cwd, earlyTarget)
	if err := board.CreateHistoricalReviewPlan(root, groupPlan); err != nil {
		t.Fatal(err)
	}
	closeNABatchOffline(t, root, "b-group", cwd, finalTarget)
	f = start(t, f.dir, f.clock)
	coordinator = f.project("coordinator")

	input := groupDeliverInput(t, coordinator, group, coordReq.ExecutionID, "golf-deliver-1", base, finalTarget, []groupDeliveryMember{m1, m2, m3})
	_, err := coordinator.ClaimIntegration(t.Context(), "golf-deliver", input, client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
	requireMessageParts(t, err, api.CodeEvidenceIncomplete,
		[]string{
			"integration requires the closed review target " + earlyTarget + " of member " + m2.taskID + "; the request names " + finalTarget,
			"review plan plan-1",
			"members: " + m2.taskID,
			"closed target: " + earlyTarget,
			"kander resume " + m2.taskID + " --release --decision",
			"different execution ID",
			"kander move " + m2.taskID + " working --owner <agent> --decision",
			"rebind_cycles",
			"append-cycle-batch",
			"no release path",
			"archive the member under a user decision",
			"holding execution on the holding host",
			"snippets/failure-recovery.md",
		},
		[]string{
			"plan-group", // server must not infer which plan is the group plan
			"review status",
			"worker",
			"kill -STOP",
			"current cycle",
			"当前周期内完成",
		},
	)
}

// Cause A1: member's review plan is not closed (status != "closed"), e.g. a
// done member whose shared group plan requires a new cycle batch after a
// sibling reclaimed a new execution cycle.
func TestGroupDeliveryRefusalReasonA1PlanNotClosed(t *testing.T) {
	f := newFixture(t)
	coordinator := f.project("coordinator")
	host1, host2 := f.project("host-1"), f.project("host-2")
	const (
		group  = "20261207-a1-group"
		base   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		first  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		second = "cccccccccccccccccccccccccccccccccccccccc"
	)
	m1 := startGroupMember(t, f, host1, "host-1", "a1-c1", group, first, false)
	m2 := startGroupMember(t, f, host2, "host-2", "a1-c2", group, first, true)
	coordReq, lease := claimGroupCoordinator(t, coordinator, group, []string{m1.taskID, m2.taskID})
	cwd := "project:" + coordinator.ID()
	naReqs := map[string]string{"PMQA": "N/A: A1 fixture", "Security": "N/A: repository rule"}

	// Create and close a sealed group plan covering both members at first.
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "plan-a1", Sealed: true, Author: "coordinator", Basis: "A1 fixture",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m1.taskID, m2.taskID},
		Batches: []board.ReviewPlanBatch{{BatchID: "batch-a1", TaskIDs: []string{m1.taskID, m2.taskID}, Base: base, TargetCommit: first, Requirements: naReqs}},
	}
	coordProof := &client.Claim{Token: lease.Token, Generation: lease.Claim.Generation, CoordinatorBasis: coordBasis(t, coordinator, m1.taskID, m2.taskID)}
	if _, err := coordinator.ReviewPlan(t.Context(), "a1-plan", plan, coordProof); err != nil {
		t.Fatal(err)
	}
	coordProof.CoordinatorBasis = coordBasis(t, coordinator, m1.taskID, m2.taskID)
	closeNABatchOverHTTP(t, coordinator, "batch-a1", cwd, first, coordProof)

	// Integrate the group at first, then move m1 to done.
	initDeliver := groupDeliverInput(t, coordinator, group, coordReq.ExecutionID, "a1-deliver-1", base, first, []groupDeliveryMember{m1, m2})
	grant, err := coordinator.ClaimIntegration(t.Context(), "a1-deliver-1", initDeliver, client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
	if err != nil {
		t.Fatal(err)
	}
	confirmGroupIntegration(t, f, coordinator, grant, base, first)
	m1Claim := m1.claim()
	if _, err := host1.Move(t.Context(), "a1-m1-done", m1.taskID, api.Move{State: "done", Result: "completed"}, &m1Claim); err != nil {
		t.Fatal(err)
	}
	m1.done = true

	// Release launcher-started m2 (no clock advance) and reclaim it with a new
	// execution ID so m2 enters a new execution cycle, causing plan-a1's
	// IntegrationReview status for done member m1 to become requirements-needed.
	m2Claim := m2.claim()
	execState, err := host2.ExecutionState(t.Context(), m2.taskID, m2Claim)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host2.Execution(t.Context(), "a1-release-m2", m2.taskID, api.ExecutionUpdate{
		Action: api.ExecutionRelease, ExpectedRevision: execState.Task.Revision,
		ObservationTicket: execState.ObservationTicket, Decision: "user:reopen-m2",
		Presence: &api.AgentObservation{Status: "stopped"},
	}, m2Claim); err != nil {
		t.Fatal(err)
	}
	m2AfterRelease, err := host2.Show(t.Context(), m2.taskID)
	if err != nil {
		t.Fatal(err)
	}
	reclaimed, err := host2.Reclaim(t.Context(), "a1-reclaim-m2", m2.taskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-2", ExecutionID: "exec-a1-c2-gen2", Owner: "codex", Decision: "user:reopen-m2", ExpectedRevision: m2AfterRelease.Revision, ExpectedGeneration: m2AfterRelease.Claim.Generation,
	})
	if err != nil {
		t.Fatal(err)
	}
	m2.grant = reclaimed
	m2.delivery = second
	stageDelivery(t, host2, reclaimed, second)
	m2Claim = m2.claim()
	if _, err := host2.Move(t.Context(), "a1-m2-review", m2.taskID, api.Move{State: "review", DeliveryCommit: second}, &m2Claim); err != nil {
		t.Fatal(err)
	}

	// Attempting group delivery now hits closedTargetMismatch on m1 with Status != "closed".
	input := groupDeliverInput(t, coordinator, group, coordReq.ExecutionID, "a1-deliver-2", first, second, []groupDeliveryMember{m1, m2})
	_, err = coordinator.ClaimIntegration(t.Context(), "a1-deliver-2", input, client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
	requireMessageParts(t, err, api.CodeEvidenceIncomplete,
		[]string{
			"(review status requirements-needed)",
			"review plan plan-a1",
			m1.taskID,
			m2.taskID,
			"closed target: " + first,
			"rebind with `rebind_cycles` from `kander review progress`",
		},
		[]string{
			"kander resume",
			"archive the member",
		},
	)
}

// Causes A2 and A3: a single closed group plan covers every member at C1, while
// delivery is requested with another commit C2. Because the server does not run
// Git, the refusal emits the A2 and A3 remedies as parallel conditional clauses.
func TestGroupDeliveryRefusalReasonA2AndA3(t *testing.T) {
	setupClosedGroup := func(t *testing.T, group, slugPrefix, closedTarget, requestedCommit string) (error, string, []string) {
		t.Helper()
		f := newFixture(t)
		coordinator := f.project("coordinator")
		host1, host2 := f.project("host-1"), f.project("host-2")
		const base = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		m1 := startGroupMember(t, f, host1, "host-1", slugPrefix+"-c1", group, requestedCommit, false)
		m2 := startGroupMember(t, f, host2, "host-2", slugPrefix+"-c2", group, requestedCommit, false)
		coordReq, lease := claimGroupCoordinator(t, coordinator, group, []string{m1.taskID, m2.taskID})
		cwd := "project:" + coordinator.ID()
		naReqs := map[string]string{"PMQA": "N/A: A2/A3 fixture", "Security": "N/A: repository rule"}
		planID := "plan-" + slugPrefix
		plan := board.ReviewPlan{
			Schema: 1, PlanID: planID, Sealed: true, Author: "coordinator", Basis: "A2/A3 fixture",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m1.taskID, m2.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "batch-" + slugPrefix, TaskIDs: []string{m1.taskID, m2.taskID}, Base: base, TargetCommit: closedTarget, Requirements: naReqs}},
		}
		proof := &client.Claim{Token: lease.Token, Generation: lease.Claim.Generation, CoordinatorBasis: coordBasis(t, coordinator, m1.taskID, m2.taskID)}
		if _, err := coordinator.ReviewPlan(t.Context(), slugPrefix+"-plan", plan, proof); err != nil {
			t.Fatal(err)
		}
		proof.CoordinatorBasis = coordBasis(t, coordinator, m1.taskID, m2.taskID)
		closeNABatchOverHTTP(t, coordinator, "batch-"+slugPrefix, cwd, closedTarget, proof)

		input := groupDeliverInput(t, coordinator, group, coordReq.ExecutionID, slugPrefix+"-deliver", base, requestedCommit, []groupDeliveryMember{m1, m2})
		_, err := coordinator.ClaimIntegration(t.Context(), slugPrefix+"-deliver", input, client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
		return err, planID, []string{m1.taskID, m2.taskID}
	}

	t.Run("reason_A2_intended_delivery_is_closed_target", func(t *testing.T) {
		const (
			closedTarget = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			wrongCommit  = "cccccccccccccccccccccccccccccccccccccccc"
		)
		err, planID, members := setupClosedGroup(t, "20261207-a2-group", "a2", closedTarget, wrongCommit)
		requireMessageParts(t, err, api.CodeEvidenceIncomplete,
			[]string{
				"review plan " + planID,
				members[0],
				members[1],
				"closed target: " + closedTarget,
				"if plan " + planID + " already covers all members of this delivery and the intended delivery commit is " + closedTarget + ", rerun group delivery with commit " + closedTarget,
			},
			[]string{"review status", "current cycle"},
		)
	})

	t.Run("reason_A3_new_commit_after_closed_target", func(t *testing.T) {
		const (
			closedTarget = "dddddddddddddddddddddddddddddddddddddddd"
			newerCommit  = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
		)
		err, planID, members := setupClosedGroup(t, "20261207-a3-group", "a3", closedTarget, newerCommit)
		requireMessageParts(t, err, api.CodeEvidenceIncomplete,
			[]string{
				"review plan " + planID,
				members[0],
				members[1],
				"closed target: " + closedTarget,
				"the group branch has new commits after " + closedTarget + " to deliver, append a batch targeting " + newerCommit + " with kander review extend-plan",
				"open a new execution cycle as below when the plan is sealed",
			},
			[]string{"review status", "current cycle"},
		)
	})
}

// Cause B by execution kind: launcher-started vs claim/reclaim/legacy-takeover.
func TestGroupDeliveryRefusalReasonBByExecutionKind(t *testing.T) {
	for _, launcher := range []bool{true, false} {
		name := "claim-execution"
		if launcher {
			name = "launcher-started"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			coordinator := f.project("coordinator")
			host1, host2 := f.project("host-1"), f.project("host-2")
			const (
				base        = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
				earlyTarget = "1111111111111111111111111111111111111111"
				finalTarget = "2222222222222222222222222222222222222222"
			)
			group := "20261207-b-" + name + "-group"
			m1 := startGroupMember(t, f, host1, "host-1", "b1-"+name, group, finalTarget, false)
			m2 := startGroupMember(t, f, host2, "host-2", "b2-"+name, group, earlyTarget, launcher)
			coordReq, lease := claimGroupCoordinator(t, coordinator, group, []string{m1.taskID, m2.taskID})
			cwd := "project:" + coordinator.ID()
			naReqs := map[string]string{"PMQA": "N/A: B fixture", "Security": "N/A: repository rule"}

			f.stop()
			root := filepath.Join(f.dir, "projects", api.ProjectDirName("demo"), "board")
			if err := board.CreateHistoricalReviewPlan(root, board.ReviewPlan{
				Schema: 1, PlanID: "plan-separate-" + name, Sealed: true, Author: "codex", Basis: "separate plan",
				CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m2.taskID},
				Batches: []board.ReviewPlanBatch{{BatchID: "b-sep-" + name, TaskIDs: []string{m2.taskID}, Base: base, TargetCommit: earlyTarget, Requirements: naReqs}},
			}); err != nil {
				t.Fatal(err)
			}
			closeNABatchOffline(t, root, "b-sep-"+name, cwd, earlyTarget)
			if err := board.CreateHistoricalReviewPlan(root, board.ReviewPlan{
				Schema: 1, PlanID: "plan-other-" + name, Sealed: true, Author: "coordinator", Basis: "group plan",
				CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m1.taskID},
				Batches: []board.ReviewPlanBatch{{BatchID: "b-grp-" + name, TaskIDs: []string{m1.taskID}, Base: base, TargetCommit: finalTarget, Requirements: naReqs}},
			}); err != nil {
				t.Fatal(err)
			}
			closeNABatchOffline(t, root, "b-grp-"+name, cwd, finalTarget)
			f = start(t, f.dir, f.clock)
			coordinator = f.project("coordinator")

			input := groupDeliverInput(t, coordinator, group, coordReq.ExecutionID, "b-deliver-"+name, base, finalTarget, []groupDeliveryMember{m1, m2})
			_, err := coordinator.ClaimIntegration(t.Context(), "b-deliver-"+name, input, client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
			want := []string{
				"review plan plan-separate-" + name,
				"members: " + m2.taskID,
				"closed target: " + earlyTarget,
				"settle or end any active or completed dispatch binding (`kander dispatch settle` or `kander dispatch fail|cancel --decision <reference>`) while still holding the lease",
				"on the holding host after confirming the executor stopped",
				"kander resume " + m2.taskID + " --release --decision <reference>",
				"reusing the released execution ID is refused",
				"kander move " + m2.taskID + " working --owner <agent> --decision <reference>",
				"rebind_cycles",
				"append-cycle-batch",
				"for a `claim`, `reclaim`, or legacy launcherless `takeover` execution",
				"this version has no release path for a group member",
				"archive the member under a user decision",
				"holding execution on the holding host",
				"snippets/failure-recovery.md",
			}
			forbid := []string{
				"plan-other-" + name,
				"review status",
				"current cycle",
				"当前周期内完成",
			}
			requireMessageParts(t, err, api.CodeEvidenceIncomplete, want, forbid)
		})
	}
}

// Golf prevention through the server HTTP review endpoints, without stopping
// any worker or advancing the server clock.
func TestGroupPlanGolfPreventionOverHTTP(t *testing.T) {
	t.Run("card2_first_all_three_seal_entrances_refused", func(t *testing.T) {
		f := newFixture(t)
		host1, host2, host3 := f.project("host-1"), f.project("host-2"), f.project("host-3")
		const (
			group = "20261207-http-golf-1-group"
			base  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			c1    = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			c2    = "cccccccccccccccccccccccccccccccccccccccc"
		)
		m1 := startGroupMember(t, f, host1, "host-1", "hg1-c1", group, c1, false)
		m2 := startGroupMember(t, f, host2, "host-2", "hg1-c2", group, c1, false)
		m3 := startGroupMember(t, f, host3, "host-3", "hg1-c3", group, c1, false)
		m2Claim := m2.claim()
		cwd := "project:" + host2.ID()
		naReqs := map[string]string{"PMQA": "N/A: http golf fixture", "Security": "N/A: repository rule"}

		// Entrance 1: sealed create refused.
		sealedCreate := board.ReviewPlan{
			Schema: 1, PlanID: "plan-hg1-sealed", Sealed: true, Author: "codex", Basis: "card2 alone",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m2.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "b-hg1-sealed", TaskIDs: []string{m2.taskID}, Base: base, TargetCommit: c1, Requirements: naReqs}},
		}
		_, err := host2.ReviewPlan(t.Context(), "hg1-e1", sealedCreate, &m2Claim)
		var apiErr *api.Error
		if !errors.As(err, &apiErr) || apiErr.Code != api.CodeBoardRejected || apiErr.BoardCode != "board.review_evidence_invalid" {
			t.Fatalf("entrance 1 refusal code mismatch: %v", err)
		}
		for _, part := range []string{m1.taskID, m3.taskID, "add_members", "coordinator remove-member"} {
			if !strings.Contains(apiErr.Message, part) {
				t.Fatalf("entrance 1 missing %q in %q", part, apiErr.Message)
			}
		}

		// Create unsealed plan for card2 and close its batch, then test entrances 2 and 3.
		openCreate := sealedCreate
		openCreate.PlanID, openCreate.Sealed = "plan-hg1-open", false
		openCreate.Batches[0].BatchID = "b-hg1-open-1"
		if _, err := host2.ReviewPlan(t.Context(), "hg1-open", openCreate, &m2Claim); err != nil {
			t.Fatal(err)
		}
		closeNABatchOverHTTP(t, host2, "b-hg1-open-1", cwd, c1, &m2Claim)
		stored := readPlan(t, host2, openCreate.PlanID)

		// Entrance 2: plain seal refused.
		_, err = host2.ReviewAction(t.Context(), "hg1-e2", "extend-plan", board.ReviewPlanExtension{
			PlanID: stored.PlanID, ExpectedRevision: stored.Revision, Seal: true, Author: "codex", Basis: "seal card2 alone",
		}, &m2Claim)
		if !errors.As(err, &apiErr) || apiErr.Code != api.CodeBoardRejected || apiErr.BoardCode != "board.review_evidence_invalid" {
			t.Fatalf("entrance 2 refusal code mismatch: %v", err)
		}
		for _, part := range []string{m1.taskID, m3.taskID, "add_members", "coordinator remove-member"} {
			if !strings.Contains(apiErr.Message, part) {
				t.Fatalf("entrance 2 missing %q in %q", part, apiErr.Message)
			}
		}

		// Entrance 3: batch + seal refused.
		nextBatch := board.ReviewPlanBatch{BatchID: "b-hg1-open-2", PreviousBatchID: "b-hg1-open-1", TaskIDs: []string{m2.taskID}, Base: c1, TargetCommit: c2, Requirements: naReqs}
		_, err = host2.ReviewAction(t.Context(), "hg1-e3", "extend-plan", board.ReviewPlanExtension{
			PlanID: stored.PlanID, ExpectedRevision: stored.Revision, Batch: &nextBatch, Seal: true, Author: "codex", Basis: "batch+seal card2 alone",
		}, &m2Claim)
		if !errors.As(err, &apiErr) || apiErr.Code != api.CodeBoardRejected || apiErr.BoardCode != "board.review_evidence_invalid" {
			t.Fatalf("entrance 3 refusal code mismatch: %v", err)
		}
		for _, part := range []string{m1.taskID, m3.taskID, "add_members", "coordinator remove-member"} {
			if !strings.Contains(apiErr.Message, part) {
				t.Fatalf("entrance 3 missing %q in %q", part, apiErr.Message)
			}
		}
	})

	t.Run("group_plan_first_unsealed_card2_parallel_plan_refused", func(t *testing.T) {
		f := newFixture(t)
		coordinator := f.project("coordinator")
		host1, host2, host3 := f.project("host-1"), f.project("host-2"), f.project("host-3")
		const (
			group = "20261207-http-golf-2-group"
			base  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			c1    = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		)
		m1 := startGroupMember(t, f, host1, "host-1", "hg2-c1", group, c1, false)
		m2 := startGroupMember(t, f, host2, "host-2", "hg2-c2", group, c1, false)
		m3 := startGroupMember(t, f, host3, "host-3", "hg2-c3", group, c1, false)
		_, lease := claimGroupCoordinator(t, coordinator, group, []string{m1.taskID, m2.taskID, m3.taskID})
		cwd := "project:" + coordinator.ID()
		naReqs := map[string]string{"PMQA": "N/A: http golf 2 fixture", "Security": "N/A: repository rule"}

		groupPlan := board.ReviewPlan{
			Schema: 1, PlanID: "plan-hg2-group", Sealed: false, Author: "coordinator", Basis: "group plan first",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m1.taskID, m3.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "b-hg2-group", TaskIDs: []string{m1.taskID, m3.taskID}, Base: base, TargetCommit: c1, Requirements: naReqs}},
		}
		coordProof := &client.Claim{Token: lease.Token, Generation: lease.Claim.Generation, CoordinatorBasis: coordBasis(t, coordinator, m1.taskID, m3.taskID)}
		if _, err := coordinator.ReviewPlan(t.Context(), "hg2-group-plan", groupPlan, coordProof); err != nil {
			t.Fatal(err)
		}

		// Card 2 tries to create its own plan while plan-hg2-group is unsealed.
		m2Claim := m2.claim()
		card2Plan := board.ReviewPlan{
			Schema: 1, PlanID: "plan-hg2-card2", Sealed: false, Author: "codex", Basis: "card2 parallel attempt",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m2.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "b-hg2-card2", TaskIDs: []string{m2.taskID}, Base: base, TargetCommit: c1, Requirements: naReqs}},
		}
		_, err := host2.ReviewPlan(t.Context(), "hg2-card2-plan", card2Plan, &m2Claim)
		var apiErr *api.Error
		if !errors.As(err, &apiErr) || apiErr.Code != api.CodeBoardRejected || apiErr.BoardCode != "board.review_evidence_invalid" {
			t.Fatalf("parallel plan refusal code mismatch: %v", err)
		}
		for _, part := range []string{"plan-hg2-group", "add_members"} {
			if !strings.Contains(apiErr.Message, part) {
				t.Fatalf("parallel plan refusal missing %q in %q", part, apiErr.Message)
			}
		}
	})
}

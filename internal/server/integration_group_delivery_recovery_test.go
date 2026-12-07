package server_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

// Active group members whose review plan still has an open batch, is unsealed
// (at either a matching or an earlier closed target), or owes rebind_cycles
// keep the original board_rejected / board.review_evidence_invalid code and
// "member <id>: " prefix while adding real plan facts and concrete next steps.
func TestGroupDeliveryRefusalActiveMemberReviewStatesOverHTTP(t *testing.T) {
	const (
		base   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		first  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		second = "cccccccccccccccccccccccccccccccccccccccc"
	)
	naReqs := map[string]string{"PMQA": "N/A: active review state fixture", "Security": "N/A: repository rule"}

	t.Run("active_open_batch_gives_close_and_seal_guidance", func(t *testing.T) {
		f := newFixture(t)
		coordinator := f.project("coordinator")
		host1, host2 := f.project("host-1"), f.project("host-2")
		const group = "20261207-active-open-group"
		m1 := startGroupMember(t, f, host1, "host-1", "ao-c1", group, first, false)
		m2 := startGroupMember(t, f, host2, "host-2", "ao-c2", group, first, false)
		coordReq, lease := claimGroupCoordinator(t, coordinator, group, []string{m1.taskID, m2.taskID})
		cwd := "project:" + coordinator.ID()
		plan := board.ReviewPlan{
			Schema: 1, PlanID: "plan-active-open", Sealed: false, Author: "coordinator", Basis: "open batch",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m1.taskID, m2.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "batch-active-open", TaskIDs: []string{m1.taskID, m2.taskID}, Base: base, TargetCommit: first, Requirements: naReqs}},
		}
		proof := &client.Claim{Token: lease.Token, Generation: lease.Claim.Generation, CoordinatorBasis: coordBasis(t, coordinator, m1.taskID, m2.taskID)}
		if _, err := coordinator.ReviewPlan(t.Context(), "ao-plan", plan, proof); err != nil {
			t.Fatal(err)
		}

		input := groupDeliverInput(t, coordinator, group, coordReq.ExecutionID, "ao-deliver", base, first, []groupDeliveryMember{m1, m2})
		_, err := coordinator.ClaimIntegration(t.Context(), "ao-deliver", input, client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
		var apiErr *api.Error
		if !errors.As(err, &apiErr) || apiErr.Code != api.CodeBoardRejected || apiErr.BoardCode != "board.review_evidence_invalid" {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.HasPrefix(apiErr.Message, "member "+m1.taskID+": ") {
			t.Fatalf("missing member prefix: %q", apiErr.Message)
		}
		for _, want := range []string{
			"batch-active-open",
			"review plan plan-active-open",
			m1.taskID,
			m2.taskID,
			"target: " + first,
			"this plan is not closed yet; finish and close its open batches",
			"seal the plan with `kander review extend-plan`",
		} {
			if !strings.Contains(apiErr.Message, want) {
				t.Fatalf("open batch refusal missing %q:\n%s", want, apiErr.Message)
			}
		}
	})

	t.Run("active_unsealed_plan_at_earlier_target_gives_A3_extend_and_seal_guidance", func(t *testing.T) {
		f := newFixture(t)
		coordinator := f.project("coordinator")
		host1, host2 := f.project("host-1"), f.project("host-2")
		const group = "20261207-active-unsealed-a3-group"
		m1 := startGroupMember(t, f, host1, "host-1", "au-c1", group, second, false)
		m2 := startGroupMember(t, f, host2, "host-2", "au-c2", group, second, false)
		coordReq, lease := claimGroupCoordinator(t, coordinator, group, []string{m1.taskID, m2.taskID})
		cwd := "project:" + coordinator.ID()
		plan := board.ReviewPlan{
			Schema: 1, PlanID: "plan-active-unsealed", Sealed: false, Author: "coordinator", Basis: "unsealed batch closed at first",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m1.taskID, m2.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "batch-active-unsealed", TaskIDs: []string{m1.taskID, m2.taskID}, Base: base, TargetCommit: first, Requirements: naReqs}},
		}
		proof := &client.Claim{Token: lease.Token, Generation: lease.Claim.Generation, CoordinatorBasis: coordBasis(t, coordinator, m1.taskID, m2.taskID)}
		if _, err := coordinator.ReviewPlan(t.Context(), "au-plan", plan, proof); err != nil {
			t.Fatal(err)
		}
		proof.CoordinatorBasis = coordBasis(t, coordinator, m1.taskID, m2.taskID)
		closeNABatchOverHTTP(t, coordinator, "batch-active-unsealed", cwd, first, proof)

		input := groupDeliverInput(t, coordinator, group, coordReq.ExecutionID, "au-deliver", base, second, []groupDeliveryMember{m1, m2})
		_, err := coordinator.ClaimIntegration(t.Context(), "au-deliver", input, client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
		var apiErr *api.Error
		if !errors.As(err, &apiErr) || apiErr.Code != api.CodeBoardRejected || apiErr.BoardCode != "board.review_evidence_invalid" {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.HasPrefix(apiErr.Message, "member "+m1.taskID+": ") || !strings.Contains(apiErr.Message, "unsealed-plan") {
			t.Fatalf("missing prefix or unsealed-plan: %q", apiErr.Message)
		}
		for _, want := range []string{
			"review plan plan-active-unsealed",
			m1.taskID,
			m2.taskID,
			"plan plan-active-unsealed is unsealed and its closed target " + first + " differs from requested commit " + second,
			"append a batch targeting " + second + " with `kander review extend-plan`, close its review, and seal the plan",
			"rerun group delivery with commit " + first,
		} {
			if !strings.Contains(apiErr.Message, want) {
				t.Fatalf("unsealed A3 refusal missing %q:\n%s", want, apiErr.Message)
			}
		}
	})

	for _, sealed := range []bool{true, false} {
		name := "active_member_on_sealed_plan_with_changed_cycle_omits_seal_step"
		if !sealed {
			name = "active_member_on_unsealed_plan_with_changed_cycle_instructs_rebind_and_seal"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			coordinator := f.project("coordinator")
			host1, host2 := f.project("host-1"), f.project("host-2")
			const group = "20261207-active-rebind-group"
			m1 := startGroupMember(t, f, host1, "host-1", "ar-c1", group, first, false)
			m2 := startGroupMember(t, f, host2, "host-2", "ar-c2", group, first, true)
			coordReq, lease := claimGroupCoordinator(t, coordinator, group, []string{m1.taskID, m2.taskID})
			cwd := "project:" + coordinator.ID()
			plan := board.ReviewPlan{
				Schema: 1, PlanID: "plan-active-rebind", Sealed: sealed, Author: "coordinator", Basis: "rebind fixture",
				CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m1.taskID, m2.taskID},
				Batches: []board.ReviewPlanBatch{{BatchID: "batch-active-rebind", TaskIDs: []string{m1.taskID, m2.taskID}, Base: base, TargetCommit: first, Requirements: naReqs}},
			}
			proof := &client.Claim{Token: lease.Token, Generation: lease.Claim.Generation, CoordinatorBasis: coordBasis(t, coordinator, m1.taskID, m2.taskID)}
			if _, err := coordinator.ReviewPlan(t.Context(), "ar-plan", plan, proof); err != nil {
				t.Fatal(err)
			}
			proof.CoordinatorBasis = coordBasis(t, coordinator, m1.taskID, m2.taskID)
			closeNABatchOverHTTP(t, coordinator, "batch-active-rebind", cwd, first, proof)

			// Release launcher-started m2 and reclaim with a new execution ID so the cycle changes.
			m2Claim := m2.claim()
			execState, err := host2.ExecutionState(t.Context(), m2.taskID, m2Claim)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := host2.Execution(t.Context(), "ar-release-m2", m2.taskID, api.ExecutionUpdate{
				Action: api.ExecutionRelease, ExpectedRevision: execState.Task.Revision,
				ObservationTicket: execState.ObservationTicket, Decision: "user:reopen-m2",
				Presence: &api.AgentObservation{Status: "stopped"},
			}, m2Claim); err != nil {
				t.Fatal(err)
			}
			m2After, err := host2.Show(t.Context(), m2.taskID)
			if err != nil {
				t.Fatal(err)
			}
			reclaimed, err := host2.Reclaim(t.Context(), "ar-reclaim-m2", m2.taskID, api.ClaimRequest{
				BranchMode: "main-develop", ClientID: "host-2", ExecutionID: "exec-ar-c2-gen2", Owner: "codex",
				Decision: "user:reopen-m2", ExpectedRevision: m2After.Revision, ExpectedGeneration: m2After.Claim.Generation,
			})
			if err != nil {
				t.Fatal(err)
			}
			m2.grant = reclaimed
			m2.delivery = second
			stageDelivery(t, host2, reclaimed, second)
			m2Claim = m2.claim()
			if _, err := host2.Move(t.Context(), "ar-m2-review", m2.taskID, api.Move{State: "review", DeliveryCommit: second}, &m2Claim); err != nil {
				t.Fatal(err)
			}

			input := groupDeliverInput(t, coordinator, group, coordReq.ExecutionID, "ar-deliver", base, second, []groupDeliveryMember{m1, m2})
			_, err = coordinator.ClaimIntegration(t.Context(), "ar-deliver", input, client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
			var apiErr *api.Error
			if !errors.As(err, &apiErr) || apiErr.Code != api.CodeBoardRejected || apiErr.BoardCode != "board.review_evidence_invalid" {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, want := range []string{
				"member " + m1.taskID + ": ",
				"review plan plan-active-rebind",
				"rebind_cycles",
				"kander review progress",
				"kander review extend-plan",
			} {
				if !strings.Contains(apiErr.Message, want) {
					t.Fatalf("active rebind refusal missing %q:\n%s", want, apiErr.Message)
				}
			}
			if sealed {
				if !strings.Contains(apiErr.Message, "keep the plan sealed; do not pass `seal: true`") {
					t.Fatalf("sealed active rebind refusal should explain keeping the plan sealed:\n%s", apiErr.Message)
				}
				if strings.Contains(apiErr.Message, "close and seal the plan") {
					t.Fatalf("sealed active rebind refusal must not instruct sealing again:\n%s", apiErr.Message)
				}
			} else {
				if !strings.Contains(apiErr.Message, "close and seal the plan") {
					t.Fatalf("unsealed active rebind refusal should instruct sealing the plan:\n%s", apiErr.Message)
				}
				if strings.Contains(apiErr.Message, "keep the plan sealed") {
					t.Fatalf("unsealed active rebind refusal must not claim the plan is sealed:\n%s", apiErr.Message)
				}
			}
		})
	}
}

// Launcher-started member carrying an unsettled completed dispatch binding in
// review/: verifies the refusal instructs settling/ending the binding before
// --release, proves releasing first strands dispatch cleanup and blocks reclaim,
// and proves settling first -> release -> reclaim with a different execution ID
// succeeds cleanly without advancing the server clock.
func TestGroupDeliveryLauncherMemberWithUnsettledDispatchOrder(t *testing.T) {
	setupBoundMember := func(t *testing.T, slugPrefix string) (f *fixture, coordinator, host2 *client.Project, group, earlyTarget, finalTarget string, m1, m2 groupDeliveryMember, coordReq api.GroupClaim, lease api.GroupGrant, round board.Dispatch) {
		t.Helper()
		f = newFixture(t)
		coordinator = f.project("coordinator")
		host1, host2 := f.project("host-1"), f.project("host-2")
		const base = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		earlyTarget = "3333333333333333333333333333333333333333"
		finalTarget = "4444444444444444444444444444444444444444"
		group = "20261207-" + slugPrefix + "-group"
		m1 = startGroupMember(t, f, host1, "host-1", slugPrefix+"-c1", group, finalTarget, false)
		m2 = startGroupMember(t, f, host2, "host-2", slugPrefix+"-c2", group, earlyTarget, true)
		coordReq, lease = claimGroupCoordinator(t, coordinator, group, []string{m1.taskID, m2.taskID})

		// Put a completed but unsettled sync dispatch binding onto launcher-started m2.
		m2Claim := m2.claim()
		shown, err := host2.Show(t.Context(), m2.taskID)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		dIn := board.DispatchInput{
			ID:        "disp-" + slugPrefix,
			TaskID:    m2.taskID,
			Kind:      "sync",
			Message:   "sync before delivery",
			Base:      base,
			CreatedAt: now,
			ConfirmBy: now.Add(time.Hour),
		}
		prepared, err := host2.DispatchAction(t.Context(), slugPrefix+"-prep", m2.taskID, "prepare", api.DispatchCommand{Input: &dIn, CardRevision: shown.Revision}, m2Claim)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := host2.Move(t.Context(), slugPrefix+"-acc", m2.taskID, api.Move{State: "working", Authorization: prepared.Authorization}, &m2Claim); err != nil {
			t.Fatal(err)
		}
		m2Shown, err := host2.Show(t.Context(), m2.taskID)
		if err != nil {
			t.Fatal(err)
		}
		m2.grant.Task = m2Shown
		stageDelivery(t, host2, m2.grant, earlyTarget)
		if _, err := host2.Move(t.Context(), slugPrefix+"-comp", m2.taskID, api.Move{State: "review", Authorization: prepared.Authorization, DeliveryCommit: earlyTarget}, &m2Claim); err != nil {
			t.Fatal(err)
		}
		round, err = host2.Dispatch(t.Context(), m2.taskID, dIn.ID)
		if err != nil || round.State != board.DispatchCompleted {
			t.Fatalf("expected completed unsettled dispatch: %+v %v", round, err)
		}

		// Create the historical two-plan split without advancing f.clock.
		cwd := "project:" + coordinator.ID()
		naReqs := map[string]string{"PMQA": "N/A: dispatch order fixture", "Security": "N/A: repository rule"}
		f.stop()
		root := filepath.Join(f.dir, "projects", api.ProjectDirName("demo"), "board")
		if err := board.CreateHistoricalReviewPlan(root, board.ReviewPlan{
			Schema: 1, PlanID: "plan-bound-" + slugPrefix, Sealed: true, Author: "codex", Basis: "separate plan",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m2.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "b-bound-" + slugPrefix, TaskIDs: []string{m2.taskID}, Base: base, TargetCommit: earlyTarget, Requirements: naReqs}},
		}); err != nil {
			t.Fatal(err)
		}
		closeNABatchOffline(t, root, "b-bound-"+slugPrefix, cwd, earlyTarget)
		if err := board.CreateHistoricalReviewPlan(root, board.ReviewPlan{
			Schema: 1, PlanID: "plan-grp-" + slugPrefix, Sealed: true, Author: "coordinator", Basis: "group plan",
			CWD: cwd, ReportLanguage: "en", TaskIDs: []string{m1.taskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "b-grp-" + slugPrefix, TaskIDs: []string{m1.taskID}, Base: base, TargetCommit: finalTarget, Requirements: naReqs}},
		}); err != nil {
			t.Fatal(err)
		}
		closeNABatchOffline(t, root, "b-grp-"+slugPrefix, cwd, finalTarget)
		f = start(t, f.dir, f.clock)
		coordinator = f.project("coordinator")
		host2 = f.project("host-2")
		return f, coordinator, host2, group, earlyTarget, finalTarget, m1, m2, coordReq, lease, round
	}

	t.Run("settle_before_release_enables_reclaim", func(t *testing.T) {
		const base = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		_, coordinator, host2, group, earlyTarget, finalTarget, m1, m2, coordReq, lease, round := setupBoundMember(t, "okord")

		// Group delivery refusal instructs settling/ending dispatch binding BEFORE --release.
		input := groupDeliverInput(t, coordinator, group, coordReq.ExecutionID, "okord-deliver", base, finalTarget, []groupDeliveryMember{m1, m2})
		_, err := coordinator.ClaimIntegration(t.Context(), "okord-deliver", input, client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
		requireMessageParts(t, err, api.CodeEvidenceIncomplete,
			[]string{
				"closed target: " + earlyTarget,
				"settle or end any active or completed dispatch binding (`kander dispatch settle` or `kander dispatch fail|cancel --decision <reference>`) while still holding the lease",
				"kander resume " + m2.taskID + " --release --decision <reference>",
			},
			[]string{"review status"},
		)

		// Follow documented order: settle while still holder -> release -> reclaim with different execution ID.
		m2Claim := m2.claim()
		if _, err := host2.DispatchAction(t.Context(), "okord-settle", m2.taskID, "settle", api.DispatchCommand{DispatchID: round.Input.ID, Revision: round.Revision}, m2Claim); err != nil {
			t.Fatalf("settle before release failed: %v", err)
		}
		execState, err := host2.ExecutionState(t.Context(), m2.taskID, m2Claim)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := host2.Execution(t.Context(), "okord-release", m2.taskID, api.ExecutionUpdate{
			Action: api.ExecutionRelease, ExpectedRevision: execState.Task.Revision,
			ObservationTicket: execState.ObservationTicket, Decision: "user:release-bound",
			Presence: &api.AgentObservation{Status: "stopped"},
		}, m2Claim); err != nil {
			t.Fatalf("release after settle failed: %v", err)
		}
		afterRelease, err := host2.Show(t.Context(), m2.taskID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := host2.Reclaim(t.Context(), "okord-reclaim", m2.taskID, api.ClaimRequest{
			BranchMode: "main-develop", ClientID: "host-2", ExecutionID: "exec-okord-gen2", Owner: "codex",
			Decision: "user:reclaim-bound", ExpectedRevision: afterRelease.Revision, ExpectedGeneration: afterRelease.Claim.Generation,
		}); err != nil {
			t.Fatalf("reclaim after settle+release failed: %v", err)
		}
	})

	t.Run("releasing_before_settle_blocks_holder_settle_and_reclaim", func(t *testing.T) {
		_, _, host2, _, _, _, _, m2, _, _, round := setupBoundMember(t, "badord")
		m2Claim := m2.claim()
		execState, err := host2.ExecutionState(t.Context(), m2.taskID, m2Claim)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := host2.Execution(t.Context(), "badord-release", m2.taskID, api.ExecutionUpdate{
			Action: api.ExecutionRelease, ExpectedRevision: execState.Task.Revision,
			ObservationTicket: execState.ObservationTicket, Decision: "user:release-early",
			Presence: &api.AgentObservation{Status: "stopped"},
		}, m2Claim); err != nil {
			t.Fatal(err)
		}
		// Released holder can no longer settle the dispatch.
		if _, err := host2.DispatchAction(t.Context(), "badord-settle", m2.taskID, "settle", api.DispatchCommand{DispatchID: round.Input.ID, Revision: round.Revision}, m2Claim); err == nil {
			t.Fatal("released holder unexpectedly settled dispatch")
		}
		// Reclaim is also refused while the completed dispatch remains unsettled.
		afterRelease, err := host2.Show(t.Context(), m2.taskID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := host2.Reclaim(t.Context(), "badord-reclaim", m2.taskID, api.ClaimRequest{
			BranchMode: "main-develop", ClientID: "host-2", ExecutionID: "exec-badord-gen2", Owner: "codex",
			Decision: "user:reclaim-early", ExpectedRevision: afterRelease.Revision, ExpectedGeneration: afterRelease.Claim.Generation,
		}); err == nil {
			t.Fatal("reclaim unexpectedly succeeded with unsettled dispatch binding")
		}
	})
}

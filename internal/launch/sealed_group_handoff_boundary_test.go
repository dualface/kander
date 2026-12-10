package launch

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

// sealedGroupMemberFixture creates a group member in review/ with a closed,
// sealed all-N/A review plan. When launcherStarted is true, the card holds a
// launcher-started active execution (with SESSION and WINDOW); otherwise it
// holds a launcherless active self-claim (empty SESSION and WINDOW).
func sealedGroupMemberFixture(t *testing.T, slug string, launcherStarted bool) (*unresumableFixture, remote.Credential, string, string) {
	t.Helper()
	f := newUnresumableFixture(t, slug)
	f.useGroupMember(t, slug+"-member")
	var start *api.StartInput
	if launcherStarted {
		start = &api.StartInput{Session: "claude sess-sealed", Window: "tmux:$9:@1:%1"}
	}
	cred := f.claim(t, start)
	if launcherStarted {
		f.execution(t, cred, api.ExecutionConfirm)
	}
	proof := client.Claim{Token: cred.Token, Generation: cred.Generation}
	shown, err := f.session.Project.Show(t.Context(), f.card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(shown.Text, "- TASK_BRANCH:", "- TASK_BRANCH: feat/"+slug, 1)
	if _, err := f.session.Project.PutDocument(t.Context(), "", f.card.TaskID, api.Document{
		Path: "spec.md", Text: text, ExpectedRevision: shown.Revision,
	}, &proof); err != nil {
		t.Fatal(err)
	}
	if _, err := f.session.Project.Move(t.Context(), "", f.card.TaskID, api.Move{State: "review"}, &proof); err != nil {
		t.Fatal(err)
	}
	base, target := strings.Repeat("a", 40), strings.Repeat("b", 40)
	planID, batchID := slug+"-plan", slug+"-batch"
	plan := board.ReviewPlan{
		Schema: 1, Sealed: true, PlanID: planID, Author: "claude", Basis: "sealed boundary fixture",
		CWD: "project:" + f.session.Info.ID, ReportLanguage: "en", TaskIDs: []string{f.card.TaskID},
		PolicyRevision: f.session.PolicyRevision(),
		Batches: []board.ReviewPlanBatch{{
			BatchID: batchID, TaskIDs: []string{f.card.TaskID}, Base: base, TargetCommit: target,
			Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"},
		}},
	}
	if _, err := f.session.Project.ReviewPlan(t.Context(), "", plan, &proof); err != nil {
		t.Fatal(err)
	}
	raw, err := f.session.Project.ReviewAggregate(t.Context(), "", batchID, &proof)
	if err != nil {
		t.Fatal(err)
	}
	var view board.ReviewBatchView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	closeReq := board.ReviewCloseRequest{
		BatchID: batchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "claude",
		Roles: map[string]board.ReviewRoleConclusion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, closeReq)
	if err != nil {
		t.Fatal(err)
	}
	evidence := board.ReviewGitEvidence{
		CWD: "project:" + f.session.Info.ID, Head: target,
		VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges,
	}
	if _, err := f.session.Project.ReviewClose(t.Context(), "", map[string]any{"request": closeReq, "evidence": evidence}, &proof); err != nil {
		t.Fatal(err)
	}
	return f, cred, planID, batchID
}

// TestSealedPlanGroupMemberHandoffBoundary exercises the actual CLI commands on
// a sealed review plan to distinguish:
//  1. A launcher-started group member whose stopped execution can be released,
//     reclaimed into a new execution cycle, rebound, and extended with a cycle
//     batch while preserving delivery intent.
//  2. A launcherless active self-claimed group member, which has no declared-stop
//     release command under rules/snippets/failure-recovery.md: release and
//     reclaim are refused, archive without explicit user cancellation decision is
//     refused, and only an explicit user-authorized archive from the holding
//     execution can exclude the card (changing its outcome to cancelled rather
//     than borrowing archive authorization for delivery).
func TestSealedPlanGroupMemberHandoffBoundary(t *testing.T) {
	t.Run("launcher_started_member_can_release_reclaim_and_append_cycle_batch", func(t *testing.T) {
		f, cred, planID, batchID := sealedGroupMemberFixture(t, "sealed-launcher", true)
		stubProbe(t, observedAs("stopped", false))

		// 1. Holding host releases the confirmed-stopped launcher execution.
		code, stdout, stderr := f.resume("--release", "--decision", reclaimDecision)
		if code != 0 {
			t.Fatalf("launcher release: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
		}
		if claim := claimOf(t, f.session, f.card.TaskID); claim.Status != api.ClaimLost {
			t.Fatalf("claim after release = %q, want lost", claim.Status)
		}

		// 2. A process with a fresh execution ID reclaims the review card into a new cycle.
		t.Setenv(remote.EnvExecutionID, remote.NewExecutionID())
		code, stdout, stderr = commandtest.Capture(func() int {
			return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "working", "--owner", "codex", "--decision", reclaimDecision)
		})
		if code != 0 {
			t.Fatalf("reclaim after release: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
		}
		afterReclaim, err := f.session.Project.Show(t.Context(), f.card.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if afterReclaim.State != "working" || afterReclaim.Claim == nil || afterReclaim.Claim.Generation != cred.Generation+1 {
			t.Fatalf("unexpected state after reclaim: %+v", afterReclaim)
		}

		// 3. Rebind cycles and append a cycle batch on the sealed plan using the new holder credential.
		newCred, found, err := f.session.Credential(f.card.TaskID)
		if err != nil || !found {
			t.Fatalf("missing reclaimed credential: found=%t err=%v", found, err)
		}
		newProof := client.Claim{Token: newCred.Token, Generation: newCred.Generation}
		rawProg, err := f.session.Project.ReviewProgress(t.Context(), f.card.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		var progress board.ReviewProgress
		if err := json.Unmarshal(rawProg, &progress); err != nil {
			t.Fatal(err)
		}
		if len(progress.RebindCycles) != 1 || progress.RebindCycles[f.card.TaskID] == "" {
			t.Fatalf("expected rebind_cycles after reclaim, got %+v", progress)
		}
		rawPlan, err := f.session.Project.ReviewResource(t.Context(), "plans", planID)
		if err != nil {
			t.Fatal(err)
		}
		var storedPlan board.ReviewPlan
		if err := json.Unmarshal(rawPlan, &storedPlan); err != nil {
			t.Fatal(err)
		}
		if _, err := f.session.Project.ReviewAction(t.Context(), "", "extend-plan", board.ReviewPlanExtension{
			PlanID: planID, ExpectedRevision: storedPlan.Revision,
			RebindCycles: progress.RebindCycles, Author: "codex", Basis: "rebind after launcher reclaim",
		}, &newProof); err != nil {
			t.Fatalf("rebind_cycles failed: %v", err)
		}
		rawPlan, err = f.session.Project.ReviewResource(t.Context(), "plans", planID)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(rawPlan, &storedPlan); err != nil {
			t.Fatal(err)
		}
		cycleBatch := board.ReviewPlanBatch{
			BatchID: "sealed-launcher-cycle-2", PreviousBatchID: batchID,
			TaskIDs: []string{f.card.TaskID}, Base: strings.Repeat("b", 40), TargetCommit: strings.Repeat("c", 40),
			Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"},
		}
		if _, err := f.session.Project.ReviewAction(t.Context(), "", "extend-plan", board.ReviewPlanExtension{
			PlanID: planID, ExpectedRevision: storedPlan.Revision,
			PolicyRevision: f.session.PolicyRevision(),
			Batch:          &cycleBatch, Author: "codex", Basis: "append cycle batch on sealed plan",
		}, &newProof); err != nil {
			t.Fatalf("append cycle batch on sealed plan failed: %v", err)
		}
	})

	t.Run("launcherless_active_group_member_cannot_release_reclaim_or_borrow_archive", func(t *testing.T) {
		f, cred, _, _ := sealedGroupMemberFixture(t, "sealed-launcherless", false)
		stubProbe(t, observedAs("unknown", false))

		// 1. Declared-stop release is unavailable for a launcherless group member.
		f.refusedRelease(t, config.Text("remote.restart_needs_stopped"))
		if claim := claimOf(t, f.session, f.card.TaskID); claim.Status != api.ClaimActive {
			t.Fatalf("claim changed after refused release: %+v", claim)
		}

		// 2. Reclaiming from another execution ID while active is refused with lease_active.
		otherExec := remote.NewExecutionID()
		t.Setenv(remote.EnvExecutionID, otherExec)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "working", "--owner", "codex", "--decision", reclaimDecision)
		})
		if code == 0 || !strings.Contains(stderr, config.Text("remote.error_lease_active")) {
			t.Fatalf("reclaim on active launcherless group member: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
		}

		// 3. Archive cannot be borrowed without an explicit user cancellation decision and reason.
		t.Setenv(remote.EnvExecutionID, cred.ExecutionID)
		code, stdout, stderr = commandtest.Capture(func() int {
			return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "archived", "--result", "cancelled")
		})
		if code == 0 {
			t.Fatalf("archive succeeded without explicit reason and decision:\nstdout=%s\nstderr=%s", stdout, stderr)
		}
		if card, err := f.session.Project.Show(t.Context(), f.card.TaskID); err != nil || card.State != "review" {
			t.Fatalf("card moved after refused archive: %+v %v", card, err)
		}

		// 4. Only an explicit user-authorized archive from the holding execution succeeds,
		//    and it records RESULT: cancelled with an exclusion (never delivery).
		code, stdout, stderr = commandtest.Capture(func() int {
			return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "archived",
				"--result", "cancelled", "--reason", "user cancelled blocked launcherless member",
				"--decision", "user 2026-12-10: cancel and exclude member")
		})
		if code != 0 {
			t.Fatalf("authorized archive by holder failed: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
		}
		archived, err := f.session.Project.Show(t.Context(), f.card.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if archived.State != "archived" || !strings.Contains(archived.Text, "- RESULT: cancelled") {
			t.Fatalf("unexpected archived card: %+v", archived)
		}
		rawProg, err := f.session.Project.ReviewProgress(t.Context(), f.card.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		var progress board.ReviewProgress
		if err := json.Unmarshal(rawProg, &progress); err != nil {
			t.Fatal(err)
		}
		if progress.Status != "excluded" || progress.Exclusion == nil || progress.Exclusion.Result != "cancelled" {
			t.Fatalf("expected cancelled exclusion after authorized archive, got %+v", progress)
		}
	})
}

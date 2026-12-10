package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
)

func closeResidualCLIFixturePlan(t *testing.T, session *remote.Session, task api.Task) {
	t.Helper()
	credential, found, err := session.Credential(task.TaskID)
	if err != nil || !found {
		t.Fatalf("credential: %v", err)
	}
	policy, err := session.Project.Policy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	planID := task.TaskID + "-plan"
	batchID := task.TaskID + "-batch"
	plan := board.ReviewPlan{
		Schema: 1, Sealed: true, PlanID: planID, Author: "codex",
		Basis: "isolated non-Git CLI fixture", CWD: "project:" + session.Info.ID,
		ReportLanguage: "en", PolicyRevision: policy.Revision, TaskIDs: []string{task.TaskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: "N/A", TargetCommit: "N/A",
			Requirements: map[string]string{"PMQA": "N/A: isolated fixture", "Security": "N/A: isolated fixture"},
		}},
	}
	if _, err := session.Project.ReviewPlan(t.Context(), "", plan, credential.Claim()); err != nil {
		t.Fatal(err)
	}
	raw, err := session.Project.ReviewAggregate(t.Context(), "", batchID, credential.Claim())
	if err != nil {
		t.Fatal(err)
	}
	var view board.ReviewBatchView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	request := board.ReviewCloseRequest{
		BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "codex",
		Roles: map[string]board.ReviewRoleConclusion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, request)
	if err != nil {
		t.Fatal(err)
	}
	evidence := board.ReviewGitEvidence{
		CWD: plan.CWD, Head: "N/A", NotApplicable: "isolated non-Git fixture",
		VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges,
	}
	if _, err := session.Project.ReviewClose(t.Context(), "", map[string]any{"request": request, "evidence": evidence}, credential.Claim()); err != nil {
		t.Fatal(err)
	}
}

func writeTempJSON(t *testing.T, name string, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func decodeCLIResult[T any](t *testing.T, raw string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode CLI result %q: %v", raw, err)
	}
	return out
}

// TestServiceCLIResidualProgressLifecycle exercises the end-to-end residual
// ledger workflow through normal CLI commands on an isolated service fixture:
//   - missing completion record blocks move done;
//   - --none completion record lets a card reach done;
//   - a card with recorded open residuals AND a waiting agent proposal still
//     reaches done without prior human/leader decision;
//   - ordinary replacement marks old items superseded while keeping them
//     readable via `kander residual show`;
//   - cross-card stale duplicate refusal writes zero decisions, then recovery
//     with a fresh proposal lets `--accept-proposed` succeed and repeat accept
//     returns 0 records;
//   - explicit cancellation archives a card with result=cancelled and decision.
func TestServiceCLIResidualProgressLifecycle(t *testing.T) {
	session, _ := moveServiceFixture(t)
	ctx := t.Context()

	// 1. Card A: missing record blocks done, --none unblocks done.
	cardA, err := session.Project.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: "cli-res-none", Title: "CLI residual none", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	cardA = readyServiceCard(t, session, cardA)
	closeResidualCLIFixturePlan(t, session, cardA)
	blocked := runKander(t, "move", cardA.TaskID, "done", "--result", "completed")
	if blocked.code == 0 {
		t.Fatalf("move done succeeded without completion record: stdout=%q stderr=%q", blocked.stdout, blocked.stderr)
	}
	recNone := runKander(t, "residual", "record", "--json", cardA.TaskID, "--none").require(t, "record --none")
	noneResult := decodeCLIResult[api.ResidualRecordResult](t, recNone.stdout)
	if noneResult.TaskID != cardA.TaskID || len(noneResult.Items) != 0 {
		t.Fatalf("record --none result = %+v", noneResult)
	}
	runKander(t, "move", cardA.TaskID, "done", "--result", "completed").require(t, "move A done")
	shownA, err := session.Project.Show(ctx, cardA.TaskID)
	if err != nil || shownA.State != "done" {
		t.Fatalf("card A after done = %+v, %v", shownA, err)
	}

	// 2. Card B: record items, replace items (keeping old readable), agent proposes
	// triage, yet Card B still completes to done without human triage beforehand.
	cardB, err := session.Project.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: "cli-res-open", Title: "CLI residual open", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	cardB = readyServiceCard(t, session, cardB)
	closeResidualCLIFixturePlan(t, session, cardB)

	initialFile := writeTempJSON(t, "initial.json", map[string]any{
		"items": []map[string]any{
			{"category": "environment", "text": "initial item to be replaced"},
		},
	})
	runKander(t, "residual", "record", "--json", cardB.TaskID, "--file", initialFile).require(t, "record B initial")

	replaceFile := writeTempJSON(t, "replace.json", map[string]any{
		"items": []map[string]any{
			{"category": "verification-gap", "text": "device check left"},
			{"category": "scope", "text": "follow-up cleanup"},
		},
	})
	recB := runKander(t, "residual", "record", "--json", cardB.TaskID, "--file", replaceFile).require(t, "record B replace")
	bRes := decodeCLIResult[api.ResidualRecordResult](t, recB.stdout)
	if len(bRes.Items) != 2 || bRes.Items[0].ItemID != cardB.TaskID+".002" || bRes.Items[1].ItemID != cardB.TaskID+".003" {
		t.Fatalf("replaced items = %+v", bRes)
	}
	// Superseded item .001 remains readable via `kander residual show`.
	oldShow := runKander(t, "residual", "show", "--json", cardB.TaskID+".001").require(t, "show superseded")
	oldDetail := decodeCLIResult[api.ResidualDetail](t, oldShow.stdout)
	if !oldDetail.Item.Superseded || oldDetail.Item.Text != "initial item to be replaced" {
		t.Fatalf("superseded detail = %+v", oldDetail)
	}

	// Card C holds an item that Card B's agent proposal points to via duplicate.
	cardC, err := session.Project.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: "cli-res-peer", Title: "CLI residual peer", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	cardC = readyServiceCard(t, session, cardC)
	cFile := writeTempJSON(t, "card-c.json", map[string]any{
		"items": []map[string]any{{"category": "scope", "text": "peer item"}},
	})
	runKander(t, "residual", "record", "--json", cardC.TaskID, "--file", cFile).require(t, "record C")

	propFile := writeTempJSON(t, "prop.json", []map[string]any{
		{"item_id": cardB.TaskID + ".002", "state": "duplicate", "ref": cardC.TaskID + ".001"},
		{"item_id": cardB.TaskID + ".003", "state": "batched", "ref": "device-run"},
	})
	runKander(t, "residual", "triage", "--json", "--file", propFile, "--proposal").require(t, "agent proposal")

	// Card B completes to done while its items remain open with pending proposals.
	runKander(t, "move", cardB.TaskID, "done", "--result", "completed").require(t, "move B done")
	shownB, err := session.Project.Show(ctx, cardB.TaskID)
	if err != nil || shownB.State != "done" {
		t.Fatalf("card B after done = %+v, %v", shownB, err)
	}
	listBefore := decodeCLIResult[api.ResidualList](t, runKander(t, "residual", "list", "--json", "--task", cardB.TaskID).require(t, "list B").stdout)
	if len(listBefore.Items) != 2 || listBefore.Items[0].EffectiveState != "open" || listBefore.Items[0].Proposal == nil {
		t.Fatalf("B items after done = %+v", listBefore)
	}

	// 3. Card C replaces its record with --none, making B.002's duplicate proposal stale.
	runKander(t, "residual", "record", "--json", cardC.TaskID, "--none").require(t, "replace C with --none")

	// Accept-proposed must refuse atomically and leave both B.002 and B.003 undecided.
	refusedAcc := runKander(t, "residual", "triage", "--accept-proposed", "--kind", "human")
	if refusedAcc.code == 0 {
		t.Fatalf("stale --accept-proposed succeeded: stdout=%q stderr=%q", refusedAcc.stdout, refusedAcc.stderr)
	}
	listAfterRefusal := decodeCLIResult[api.ResidualList](t, runKander(t, "residual", "list", "--json", "--task", cardB.TaskID).require(t, "list B after refusal").stdout)
	if len(listAfterRefusal.Items) != 2 || listAfterRefusal.Items[0].Decision != nil || listAfterRefusal.Items[1].Decision != nil {
		t.Fatalf("refused accept wrote partial decisions: %+v", listAfterRefusal)
	}

	// Refusal checks on bad CLI triage inputs: leader without --decision, agent with --accept-proposed.
	if res := runKander(t, "residual", "triage", "--accept-proposed", "--kind", "leader"); res.code == 0 {
		t.Fatal("leader --accept-proposed without --decision succeeded")
	}
	if res := runKander(t, "residual", "triage", "--accept-proposed", "--kind", "agent"); res.code == 0 {
		t.Fatal("agent --accept-proposed succeeded")
	}

	// 4. Recovery: submit a fresh valid proposal for B.002, then leader accepts with --decision.
	freshPropFile := writeTempJSON(t, "fresh-prop.json", []map[string]any{
		{"item_id": cardB.TaskID + ".002", "state": "no-action", "reason": "peer item superseded"},
	})
	runKander(t, "residual", "triage", "--json", "--file", freshPropFile, "--proposal").require(t, "fresh proposal")
	accOut := runKander(t, "residual", "triage", "--json", "--accept-proposed", "--kind", "leader", "--decision", "user 2026-12-10: accept triage").require(t, "leader accept")
	accRes := decodeCLIResult[api.ResidualTriageResult](t, accOut.stdout)
	if len(accRes.Records) != 2 {
		t.Fatalf("expected 2 accepted records, got %+v", accRes)
	}
	// Repeating accept returns 0 records cleanly.
	repOut := runKander(t, "residual", "triage", "--json", "--accept-proposed", "--kind", "human").require(t, "repeat accept")
	repRes := decodeCLIResult[api.ResidualTriageResult](t, repOut.stdout)
	if len(repRes.Records) != 0 {
		t.Fatalf("repeat accept = %+v, want 0 records", repRes)
	}

	// 5. Explicit cancellation of Card C from working into archived with result=cancelled and decision.
	runKander(t, "move", cardC.TaskID, "archived", "--result", "cancelled", "--reason", "scope withdrawn", "--decision", "user 2026-12-10: cancel peer").require(t, "cancel C")
	shownC, err := session.Project.Show(ctx, cardC.TaskID)
	if err != nil || shownC.State != "archived" || !strings.Contains(shownC.Text, "- RESULT: cancelled") ||
		!strings.Contains(shownC.Text, "## LIFECYCLE_DECISION") ||
		!strings.Contains(shownC.Text, `"decision_reference":"user 2026-12-10: cancel peer"`) {
		t.Fatalf("cancelled card C = %+v, %v", shownC, err)
	}
}

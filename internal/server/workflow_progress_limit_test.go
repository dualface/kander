package server_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

// A fixed roster can be created through the public API even when no request
// can both name it exactly and satisfy the integration wire limit.
func TestGroupRosterCanExceedIntegrationLimit(t *testing.T) {
	f := newFixture(t)
	host := f.project("coordinator")
	// Import the first 255 siblings in one transaction. Add the last card
	// through ordinary HTTP writes to cross the limit on a live board.
	seed := backlogTask(t, host, "limit-seed", coordGroup)
	root := filepath.Join(t.TempDir(), "kanban")
	if err := board.InitStorage(root); err != nil {
		t.Fatal(err)
	}
	for i := range 255 {
		dir := filepath.Join(root, "backlog", fmt.Sprintf("20261209-limit-%03d-task", i))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "spec.md"), []byte(seed.Text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	imported, err := f.srv.Import("demo", "git@example.invalid:demo.git", root)
	if err != nil || imported.AddedTasks != 255 {
		t.Fatalf("import roster prefix: added=%d err=%v", imported.AddedTasks, err)
	}
	holder := f.project("member")
	last := withTaskBranch(t, holder, todoTask(t, holder, "limit-last", coordGroup))
	memberGrant, err := claim(t, holder, last.TaskID, "member")
	if err != nil {
		t.Fatal(err)
	}
	stageDelivery(t, holder, memberGrant, coordTarget)
	ctx := t.Context()
	list, err := host.ListWithOptions(ctx, api.TaskListOptions{Group: coordGroup})
	if err != nil || len(list.Tasks) != 257 {
		t.Fatalf("actual roster: %d tasks, %v", len(list.Tasks), err)
	}
	var ids []string
	var members []api.IntegrationMember
	// Imported backlog cards can still have revision zero. A claim must name
	// a positive revision to reach the exact-roster check, which precedes CAS.
	for _, card := range list.Tasks {
		ids = append(ids, card.TaskID)
		members = append(members, api.IntegrationMember{TaskID: card.TaskID, Revision: max(1, card.Revision)})
	}
	actor := api.GroupClaim{BranchMode: "main-develop", ExecutionID: "fixed-roster-owner", Request: board.CoordinatorClaim{
		GroupID: coordGroup, Owner: "codex", Token: "fixed-roster", Basis: "deliver all members together", Members: ids,
	}}
	grant, err := host.ClaimGroup(ctx, "", coordGroup, actor, nil)
	if err != nil || len(grant.Checkpoint.Members) != len(ids) {
		t.Fatalf("claim full roster: members=%d err=%v", len(grant.Checkpoint.Members), err)
	}
	target := "refs/heads/v2"
	id := api.IntegrationID(target)
	obs, err := host.IntegrationObservation(ctx, id)
	if err != nil || obs.Integration != nil {
		t.Fatal("expected a fresh target", err)
	}
	input := api.IntegrationRequest{Purpose: "deliver", GroupID: coordGroup, TargetRef: target, ExpectedTarget: coordBase,
		BaseCommit: coordBase, Commit: coordTarget, ExecutionID: "fixed-roster-delivery", ActorExecutionID: actor.ExecutionID,
		ObservationTicket: obs.Ticket, Decision: "deliver the fixed roster", Members: members,
		Containment: api.IntegrationFastForward, Edges: []api.IntegrationEdge{edge(coordBase, coordTarget)}}
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	_, err = host.ClaimIntegration(ctx, "", input, proof)
	requireMessageParts(t, err, api.CodeInvalidRequest, []string{"complete member set"}, nil)
	input.Members = members[:256]
	_, err = host.ClaimIntegration(ctx, "", input, proof)
	requireMessageParts(t, err, api.CodeBoardRejected, []string{"group membership changed"}, nil)
	// A holder cannot bypass the roster by submitting a member as standalone.
	solo := groupDeliverInput(t, holder, "", memberGrant.Claim.ExecutionID, "single-delivery", coordBase, coordTarget,
		[]groupDeliveryMember{{taskID: last.TaskID, delivery: coordTarget}})
	_, err = holder.ClaimIntegration(ctx, "", solo, client.Claim{Token: memberGrant.Token, Generation: memberGrant.Claim.Generation})
	requireMessageParts(t, err, api.CodeEvidenceIncomplete, []string{"belongs to another group"}, nil)
	_, err = holder.TaskIntegration(ctx, last.TaskID)
	expectCode(t, err, api.CodeNotFound)
	after, err := host.IntegrationObservation(ctx, id)
	if err != nil || after.Integration != nil {
		t.Fatal("a refused roster reserved the target", err)
	}
}

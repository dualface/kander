package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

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
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/projects/"+host.ID()+"/integrations/"+id+"/claim", bytes.NewReader(data))
	req.Header.Set(api.HeaderProtocol, "7")
	req.Header.Set(api.HeaderClientID, "coordinator")
	req.Header.Set(api.HeaderIdempotencyKey, "legacy-large")
	req.Header.Set(api.HeaderClaimToken, proof.Token)
	req.Header.Set(api.HeaderClaimGen, strconv.FormatUint(proof.Generation, 10))
	resp := httptest.NewRecorder()
	f.http.Config.Handler.ServeHTTP(resp, req)
	var refusal api.Error
	if err := json.Unmarshal(resp.Body.Bytes(), &refusal); err != nil || resp.Code != http.StatusBadRequest ||
		refusal.Code != api.CodeInvalidRequest || !strings.Contains(refusal.Message, "complete member set") {
		t.Fatalf("legacy inline roster: status=%d, refusal=%+v, err=%v", resp.Code, refusal, err)
	}
	// Protocol 8 carries all 257 entries into the ordinary board checks. This
	// fixture deliberately includes unready members; staging must not reserve
	// the target or publish a member receipt.
	_, err = host.ClaimIntegration(ctx, "bounded-large", input, proof)
	if !api.IsCode(err, api.CodeRevisionConflict) && !api.IsCode(err, api.CodeBoardRejected) {
		t.Fatalf("bounded full roster should reach the board checks: %v", err)
	}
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

// All three writes enter the same column. The persisted result and decision
// reference determine which write fulfills the member's cancellation decision.
func TestWorkflowCancellationReadsAuthorizedResult(t *testing.T) {
	f := newFixture(t)
	host := f.project("coordinator")
	for _, tc := range []struct {
		name, result, reference string
		authorized              bool
	}{
		{"cancel", "cancelled", "withdraw-scope", true},
		{"different-result", "wontfix", "withdraw-scope", false},
		{"different-decision", "cancelled", "other-decision", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := backlogTask(t, host, tc.name, coordGroup)
			move := api.Move{State: "archived", Result: tc.result, Reason: "scope withdrawn", Decision: tc.reference}
			if _, err := host.Move(t.Context(), "", task.TaskID, move, nil); err != nil {
				t.Fatal(err)
			}
			card, err := host.Show(t.Context(), task.TaskID)
			if err != nil || card.State != "archived" {
				t.Fatalf("archive: %s, %v", card.State, err)
			}
			body, ok := board.SectionBody(card.Text, "LIFECYCLE_DECISION")
			if !ok {
				t.Fatal("missing lifecycle decision")
			}
			lines := strings.Split(strings.TrimSpace(body), "\n")
			var decision struct {
				Reference string `json:"decision_reference"`
				Reason    string `json:"reason"`
			}
			if err := json.Unmarshal([]byte(lines[len(lines)-1]), &decision); err != nil {
				t.Fatal(err)
			}
			result := board.MetadataFrom(card.Text, board.FieldResult)
			if result != tc.result || decision.Reference != tc.reference || decision.Reason != move.Reason {
				t.Fatalf("stored result %q, decision %+v", result, decision)
			}
			if got := result == "cancelled" && decision.Reference == "withdraw-scope"; got != tc.authorized {
				t.Fatalf("authorized cancellation: %t", got)
			}
		})
	}
}

func TestExpiredWrapUpCanFinishAgainstOriginalReceipt(t *testing.T) {
	f := newFixture(t)
	host := f.project("holder")
	ctx := t.Context()
	member, grant := integrationTask(t, f, host, "holder", "expired-wrap")
	id := member.TaskID
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	receipt := integrate(t, host, integrationInput(t, host, member, grant.Claim.ExecutionID, "original-integration"), "original", proof)
	original, err := host.TaskIntegration(ctx, id)
	if err != nil || original.Request.ExecutionID != receipt.Request.ExecutionID {
		t.Fatal("missing original receipt", err)
	}
	prepare := func(input board.DispatchInput) board.Dispatch {
		t.Helper()
		card, err := host.Show(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		round, err := host.DispatchAction(ctx, "", id, "prepare", api.DispatchCommand{Input: &input, CardRevision: card.Revision}, proof)
		if err != nil {
			t.Fatal(err)
		}
		return round
	}
	// A valid window entirely in the past gives a deterministic late acceptance.
	late := wrapUpRound(t, host, member, receipt, "expired-round")
	late.CreatedAt = time.Now().UTC().Add(-time.Minute)
	late.ConfirmBy = late.CreatedAt.Add(time.Second)
	expired := prepare(late)
	_, err = host.Move(ctx, "", id, api.Move{State: "working", Authorization: expired.Authorization}, &proof)
	if e := apiError(t, err); e.Code != api.CodeBoardRejected || e.BoardCode != "board.dispatch_conflict" {
		t.Fatalf("late acceptance: %+v", e)
	}
	ended, err := host.DispatchAction(ctx, "", id, "end", api.DispatchCommand{
		DispatchID: late.ID, Revision: expired.Revision, State: board.DispatchFailed, Reason: "acceptance expired",
	}, proof)
	if err != nil || ended.Release == nil || ended.Accepted != nil {
		t.Fatalf("release: %+v %v", ended, err)
	}
	recovered := prepare(wrapUpRound(t, host, member, receipt, "replacement-round"))
	if recovered.PreviousID != late.ID || recovered.Authorization == expired.Authorization {
		t.Fatal("expected a new bound round")
	}
	if _, err := host.Move(ctx, "", id, api.Move{State: "working", Authorization: recovered.Authorization}, &proof); err != nil {
		t.Fatal(err)
	}
	done, err := host.Move(ctx, "", id, api.Move{State: "done", Result: "completed", DeliveryCommit: receipt.Request.Commit, Authorization: recovered.Authorization}, &proof)
	if err != nil || done.State != "done" {
		t.Fatalf("completion: %s %v", done.State, err)
	}
	after, err := host.TaskIntegration(ctx, id)
	if err != nil || !reflect.DeepEqual(after, original) {
		t.Fatalf("changed receipt after retry: %+v %v", after, err)
	}
}

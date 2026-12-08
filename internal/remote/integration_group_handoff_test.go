package remote_test

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

func TestGroupDeliveryLeaseHandoff(t *testing.T) {
	for _, cut := range []integrationCut{
		{name: "intent-before-push", action: "pushing", phase: "pushing", committed: true},
		{name: "push-before-confirm", action: "confirm", phase: "pushing", pushed: true},
		{name: "committed-response-lost", action: "confirm", phase: "integrated", committed: true, pushed: true},
	} {
		t.Run(cut.name, func(t *testing.T) { testDeliveryHandoff(t, cut) })
	}
}

func testDeliveryHandoff(t *testing.T, cut integrationCut) {
	t.Helper()
	ctx := t.Context()
	g := newClaimedDeliveryGroup(t, "20261209-handoff-group")
	f := g.f
	type savedCall struct {
		key   string
		input api.IntegrationCommand
	}
	calls := make(chan savedCall, 1)
	archived, first, wantLog := interruptReviewedGroup(t, g, cut, func(key string, input api.IntegrationCommand) {
		select {
		case calls <- savedCall{key, input}:
		default:
			t.Error("more than one action at interruption")
		}
	})
	var oldCall savedCall
	select {
	case oldCall = <-calls:
	default:
		t.Fatal("missing interrupted action")
	}
	if oldCall.key == "" || oldCall.input.Action != cut.action {
		t.Fatal("incorrect interrupted action")
	}
	cred, found, err := f.a.Credential(first.ID)
	if err != nil || !found || cred.ResourceKind != "integration" || cred.ExecutionID != first.Request.ExecutionID || cred.Generation != first.Generation {
		t.Fatalf("original integration lease: %v", err)
	}

	ref := g.options.TargetRef
	beforeHandoffLog := f.targetLog(ref)
	grant := handoffCoordinator(t, g)
	prior := currentIntegration(t, g)
	// Retry while the service still has the original target generation. This
	// isolates loss of the coordinator from subsequent target replacement.
	if cut.phase != "integrated" {
		if _, err := f.a.Integrate(ctx, f.first, g.options); !api.IsCode(err, api.CodeLeaseInvalid) {
			t.Fatalf("former coordinator retry before replacement: %v", err)
		}
	}
	if got := currentIntegration(t, g); !reflect.DeepEqual(got, prior) || !slices.Equal(f.targetLog(ref), beforeHandoffLog) {
		t.Fatalf("former coordinator changed the original delivery: %+v", got)
	}
	checkRestartReceipts(t, g, first, cut.phase == "integrated")
	oldOwner := g.owners[0]
	successor := g.takeOver(t, 0)
	if successor.Generation != oldOwner.Generation+1 || successor.ExecutionID == oldOwner.ExecutionID {
		t.Fatal("member did not change generation")
	}
	if _, err := f.b.Project.TaskIntegration(ctx, g.ids[0]); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("prior receipt carried to successor: %v", err)
	}
	g.redeliver(t, g.ids[0], successor)
	nextOptions := g.options
	nextOptions.OperationID = "deliver-after-handoff"
	final, err := f.b.Integrate(ctx, f.second, nextOptions)
	if err != nil || final.Phase != "integrated" || final.ObservedTarget != f.commit {
		t.Fatalf("successor delivery: %+v %v", final, err)
	}
	if final.Generation != first.Generation+1 || final.Request.ExecutionID == first.Request.ExecutionID || final.AuthorityGeneration != grant.Claim.Generation || final.Request.ActorExecutionID != grant.Claim.ExecutionID ||
		final.Request.AlreadyContained != cut.pushed {
		t.Fatalf("successor delivery: %+v %v", final, err)
	}
	if cut.pushed && !slices.Equal(beforeHandoffLog, wantLog) {
		t.Fatalf("target was not advanced at handoff: %v", beforeHandoffLog)
	}
	if !slices.Equal(f.targetLog(ref), wantLog) {
		t.Fatalf("unexpected target history after successor delivery")
	}
	checkRestartReceipts(t, g, final, true)
	named := map[string]uint64{}
	for _, m := range final.Request.Members {
		if m.DeliveryCommit != "" {
			named[m.TaskID] = m.Generation
		}
	}
	if len(final.Request.Members) != 3 || !reflect.DeepEqual(named, map[string]uint64{g.ids[0]: successor.Generation, g.ids[1]: g.owners[1].Generation}) {
		t.Fatalf("successor roster: %+v", final.Request.Members)
	}

	// The disconnected predecessor first recovers its committed result after
	// replacement and a restart. Record the history GET to rule out a local hit.
	if cut.phase == "integrated" {
		f.restartServer(0)
	}
	var historyReads atomic.Int32
	historyPath := "/integrations/" + first.ID + "/executions/" + first.Request.ExecutionID
	f.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, historyPath) {
			historyReads.Add(1)
		}
		return false
	}
	late, err := f.a.Integrate(ctx, f.first, g.options)
	f.intercept = nil
	if cut.phase == "integrated" {
		if err != nil || historyReads.Load() == 0 || !reflect.DeepEqual(late, first) {
			t.Fatalf("historical restart recovery: reads=%d result=%+v error=%v", historyReads.Load(), late, err)
		}
	} else if err == nil || err.Error() != config.Text("remote.integration_members_changed") {
		t.Fatalf("replaced operation: %+v %v", late, err)
	}
	// Replay exactly the request that was interrupted, including its original
	// idempotency key. A committed push intent or confirmation has an immutable
	// response. An uncommitted command belongs to the predecessor generation.
	reply, err := f.a.Project.IntegrationAction(ctx, oldCall.key, first.ID, oldCall.input, *cred.Claim())
	if cut.committed {
		if err != nil || !reflect.DeepEqual(reply, first) {
			t.Fatalf("saved action result: %+v %v", reply, err)
		}
	} else if !api.IsCode(err, api.CodeTakenOver) {
		t.Fatalf("superseded confirmation: %v", err)
	}

	if got := currentIntegration(t, g); !reflect.DeepEqual(got, final) {
		t.Fatalf("late operation changed the target record")
	}
	before, err := f.b.Project.Show(ctx, g.ids[0])
	if err != nil || before.State != "review" {
		t.Fatalf("successor card before late move: %+v %v", before, err)
	}
	_, err = f.a.Project.Move(ctx, "", g.ids[0], api.Move{State: "done", Result: "completed"}, oldOwner.Claim())
	if !api.IsCode(err, api.CodeTakenOver) {
		t.Fatalf("old member completion: %v", err)
	}
	after, err := f.b.Project.Show(ctx, g.ids[0])
	if err != nil || after.Revision != before.Revision || after.State != before.State || after.Text != before.Text {
		t.Fatal("late completion changed successor card", err)
	}
	done := []api.Task{g.finishRedelivery(t, g.ids[0], successor, final), g.moveDone(t, 1)}
	for _, card := range done {
		if card.State != "done" || !strings.Contains(card.Text, "- RESULT: completed") {
			t.Fatalf("member not completed: %+v", card)
		}
	}
	replay, err := f.b.Integrate(ctx, f.second, nextOptions)
	if err != nil || !reflect.DeepEqual(replay, final) {
		t.Fatalf("successor replay: %+v %v", replay, err)
	}
	for _, card := range done {
		stored, err := f.b.Project.Show(ctx, card.TaskID)
		if err != nil || stored.Revision != card.Revision || stored.State != card.State || stored.Text != card.Text {
			t.Fatalf("replay changed completed card %s: %v", card.TaskID, err)
		}
	}
	checkRestartReceipts(t, g, final, true)
	excluded, err := f.b.Project.Show(ctx, g.ids[2])
	if err != nil || excluded.State != "archived" || excluded.Revision != archived.Revision || excluded.Text != archived.Text || f.targetHead() != f.commit || !slices.Equal(f.targetLog(ref), wantLog) {
		t.Fatal("handoff changed archived card or repeated target advancement", err)
	}
}

func handoffCoordinator(t *testing.T, g *redeliverGroup) api.GroupGrant {
	t.Helper()
	f, ctx := g.f, t.Context()
	// The running server's clock passes the old leases' deadlines. No service
	// restart extends those leases and neither disconnected holder renews.
	view, err := f.b.Project.Group(ctx, g.group)
	if err != nil || view.Claim == nil || view.Checkpoint == nil {
		t.Fatalf("original coordinator: %+v %v", view, err)
	}
	request := board.CoordinatorClaim{GroupID: g.group, Members: g.ids, Owner: "successor", Token: "successor-session", Basis: "continue the authorized group delivery", ExpectedRevision: view.Checkpoint.Revision, ExpectedEpoch: view.Checkpoint.Authority.Epoch}
	if _, err := f.b.AcquireCoordinator(ctx, request, "authorized handoff"); !api.IsCode(err, api.CodeLeaseActive) {
		t.Fatalf("live coordinator preemption: %v", err)
	}
	f.advanceClock(2 * api.DefaultTTL)
	grant, err := f.b.AcquireCoordinator(ctx, request, "authorized handoff")
	if err != nil || grant.Claim.Generation != view.Claim.Generation+1 || grant.Claim.ExecutionID == view.Claim.ExecutionID {
		t.Fatalf("successor coordinator: %+v %v", grant.Claim, err)
	}
	return grant
}

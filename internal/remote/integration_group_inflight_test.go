package remote_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
)

func TestGroupDeliveryWithPushInFlight(t *testing.T) {
	for _, order := range []string{"old-before-observation", "both-old-first", "both-new-first"} {
		t.Run(order, func(t *testing.T) { testInFlightHandoff(t, order) })
	}
}

func testInFlightHandoff(t *testing.T, order string) {
	t.Helper()
	g := newClaimedDeliveryGroup(t, "20261209-inflight-group")
	f, ref := g.f, g.options.TargetRef
	archived, initialLog := prepareReviewedGroup(t, g)
	gate := newReceiveGate(t, f)
	oldReply := gate.start(f.a, f.first, g.options)
	gate.arrived(t, "old", oldReply, ref)
	first := currentIntegration(t, g)
	if first.Phase != "pushing" || first.Request.AlreadyContained || f.targetHead() != f.base {
		t.Fatal("original push was not pending at takeover", first)
	}
	grant := handoffCoordinator(t, g)
	member := g.takeOver(t, 0)
	g.redeliver(t, g.ids[0], member)
	wantLog := append([]string{f.commit}, initialLog...)
	checkAdvanced := func() {
		t.Helper()
		if head, log := f.targetHead(), f.targetLog(ref); head != f.commit || !slices.Equal(log, wantLog) {
			t.Fatalf("expected one target advance: head=%s reflog=%v", head, log)
		}
	}
	contained := order == "old-before-observation"
	oldFinishes := func() {
		t.Helper()
		gate.release(t, "old")
		err := gate.result(t, oldReply).err
		if contained {
			if !api.IsCode(err, api.CodeLeaseInvalid) {
				t.Fatalf("old coordinator confirmation: %v", err)
			}
		} else if err == nil || err.Error() != config.Text("remote.integration_recovery_required") {
			t.Fatalf("old confirmation after target replacement: %v", err)
		}
		checkAdvanced()
	}
	if contained {
		oldFinishes()
		checkRestartReceipts(t, g, first, false)
	}

	options := g.options
	options.OperationID = "successor-inflight-delivery"
	next := gate.start(f.b, f.second, options)
	if !contained {
		gate.arrived(t, "new", next, ref)
		pending := currentIntegration(t, g)
		if pending.Generation != first.Generation+1 || pending.AuthorityGeneration != grant.Claim.Generation || pending.Phase != "pushing" ||
			f.targetHead() != f.base || !slices.Equal(f.targetLog(ref), initialLog) {
			t.Fatal("two outstanding pushes must target the original base", pending)
		}
		checkRestartReceipts(t, g, pending, false)
		if order == "both-old-first" {
			oldFinishes()
			checkRestartReceipts(t, g, pending, false)
		}
		gate.release(t, "new")
	}
	result := gate.result(t, next)
	final := result.record
	if result.err != nil || final.Phase != "integrated" || final.ObservedTarget != f.commit || final.Generation != first.Generation+1 ||
		final.Request.ExecutionID == first.Request.ExecutionID || final.Request.ActorExecutionID != grant.Claim.ExecutionID ||
		final.AuthorityGeneration != grant.Claim.Generation || final.Request.AlreadyContained != contained {
		t.Fatalf("successor confirmation: %+v %v", final, result.err)
	}
	checkAdvanced()
	checkRestartReceipts(t, g, final, true)
	if order == "both-new-first" {
		oldFinishes()
	}
	oldStatus, newStatus := "ok", "ng"
	if contained {
		newStatus = ""
	} else if order == "both-new-first" {
		oldStatus, newStatus = "ng", "ok"
	}
	gate.checkStatus(t, "old", ref, oldStatus)
	gate.checkStatus(t, "new", ref, newStatus)
	checkRestartReceipts(t, g, final, true)
	old, err := f.b.Project.IntegrationExecution(t.Context(), first.ID, first.Request.ExecutionID)
	if err != nil || old.Phase != "pushing" || old.Generation != first.Generation || old.Request.ExecutionID != first.Request.ExecutionID {
		t.Fatalf("old execution acquired a confirmation or disappeared: %+v %v", old, err)
	}
	if !reflect.DeepEqual(currentIntegration(t, g), final) {
		t.Fatal("late push changed the confirmed record")
	}
	contributors := map[string]uint64{}
	for _, m := range final.Request.Members {
		if m.DeliveryCommit != "" {
			if m.DeliveryCommit != f.commit {
				t.Fatal("unexpected member commit", m)
			}
			contributors[m.TaskID] = m.Generation
		}
	}
	if len(final.Request.Members) != 3 || !reflect.DeepEqual(contributors, map[string]uint64{g.ids[0]: member.Generation, g.ids[1]: g.owners[1].Generation}) {
		t.Fatal("incorrect member generations in final receipt", final.Request.Members)
	}
	g.finishRedelivery(t, g.ids[0], member, final)
	g.moveDone(t, 1)
	excluded, err := f.b.Project.Show(t.Context(), archived.TaskID)
	if err != nil || excluded.Revision != archived.Revision || excluded.Text != archived.Text || excluded.State != "archived" {
		t.Fatal("archived member changed", err)
	}
	checkAdvanced()
}

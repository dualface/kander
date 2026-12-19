package remote

import (
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestScheduleReconciliationRequiresPendingReceipt(t *testing.T) {
	s := Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:1", Info: api.Project{ID: "p-scheduled"}}
	order := api.StartOrder{ID: "so-1", ProjectID: s.Info.ID, TaskID: "20261219-join-task", TargetClientID: "original", Generation: 2}
	claim := api.ClaimView{ClientID: order.TargetClientID, ExecutionID: "original-execution", Generation: order.Generation, Status: api.ClaimActive}
	check := func(want bool) {
		t.Helper()
		ok, err := PendingOrderReceipt(t.Context(), s.Home, s.ServerURL, order, &claim)
		testassert.NoErr(t, err)
		testassert.Eq(t, ok, want)
	}
	check(false)
	j, _, err := s.BeginAction("task-launch", "first")
	testassert.NoErr(t, err)
	defer j.Close()
	a := LocalAction{Schema: 1, Kind: "task-launch", TaskID: order.TaskID, ExecutionID: claim.ExecutionID, Phase: "claim-pending", AgentCommand: AgentCommandPending, ClaimKey: "original-key", ClaimInput: &api.ClaimRequest{StartOrderID: order.ID, ExecutionID: claim.ExecutionID, ClientID: claim.ClientID}}
	j.Value = a
	testassert.NoErr(t, j.SaveDurable())
	check(true)
	claim.Generation++
	check(false)
	claim.Generation--
	for _, change := range []func(*LocalAction){
		func(a *LocalAction) { a.Window = "tty" },
		func(a *LocalAction) { a.AgentPID = 123 },
		func(a *LocalAction) { a.AgentCommand = AgentCommandSent },
		func(a *LocalAction) { a.Phase = "unresolved" },
		func(a *LocalAction) { a.Phase = "failed" },
		func(a *LocalAction) { a.ExecutionID = "new-execution" },
		func(a *LocalAction) {
			a.ClaimInput = &api.ClaimRequest{StartOrderID: "so-2", ExecutionID: claim.ExecutionID, ClientID: claim.ClientID}
		},
	} {
		j.Value = a
		change(&j.Value)
		testassert.NoErr(t, j.SaveDurable())
		check(false)
	}
	j.Value = a
	testassert.NoErr(t, j.SaveDurable())
	second, _, err := s.BeginAction("task-launch", "other")
	testassert.NoErr(t, err)
	defer second.Close()
	second.Value = a
	testassert.NoErr(t, second.SaveDurable())
	check(false)
}

package launch

import (
	"github.com/dualface/kander/v2/internal/remote"
	control "github.com/dualface/kander/v2/internal/statemachine/clientlaunchcontrol"
	receipt "github.com/dualface/kander/v2/internal/statemachine/clientlaunchreceipt"
)

// Project under the ActionJournal lock. Issue triage shares the pre-claim
// allocator and calls its prepared state "starting".
func launchSnapshot(a remote.LocalAction) receipt.State {
	if a.Kind != "task-launch" && a.Phase == "starting" {
		a.Phase = "prepared"
	}
	return a.LaunchReceipt()
}

// Stage a copy so that a refused transition changes neither the live journal
// nor its backing file. The caller may add payload fields before saving.
func nextLaunchReceipt(j *remote.ActionJournal, event receipt.Event) (remote.LocalAction, error) {
	s := launchSnapshot(j.Value)
	if !j.LockHeld() || (j.Value.AgentCommand != "" && s.Command == receipt.CommandUnset) || (j.Value.AllocationState != "" && s.Allocation == receipt.AllocationNone) {
		return remote.LocalAction{}, launchError("remote.launch_reconciliation_required", j.Path)
	}
	next, ok := receipt.Step(s, event, receipt.Params{})
	if !ok {
		return remote.LocalAction{}, launchError("remote.launch_reconciliation_required", j.Path)
	}
	return j.Value.WithLaunchReceipt(next), nil
}

func saveLaunchTransition(j *remote.ActionJournal, event receipt.Event, durable bool) error {
	next, err := nextLaunchReceipt(j, event)
	if err != nil {
		return err
	}
	j.Value = next
	if durable {
		return j.SaveDurable()
	}
	return j.Save()
}

// Recovery never uses the live starter's cleanup verdict. A saved pending
// marker, phase and address are checked together under the journal lock.
func restartLaunchDecision(j *remote.ActionJournal) (bool, error) {
	s := launchSnapshot(j.Value)
	p := control.Params{}
	next, ok := control.Step(control.Initial(p), control.RecoverOnRestart{
		LockHeld: j.LockHeld(), PreCommand: receipt.PreCommand(s, receipt.Params{}),
		WindowRecorded: s.WindowRecorded, Pending: s.Command == receipt.CommandPending, Sent: s.Command == receipt.CommandSent,
	}, p)
	if !ok || !j.LockHeld() {
		return false, launchError("remote.launch_reconciliation_required", j.Path)
	}
	return next.Result == control.ResultStopped, nil
}

func judgeLaunchPlan(superseded, known, evidence, attempted bool) launchVerdict {
	p := control.Params{}
	next, ok := control.Step(control.Initial(p), control.JudgePlan{
		Superseded: superseded, Known: known, Evidence: evidence, Attempted: attempted,
	}, p)
	if !ok {
		return verdictKeep
	}
	switch next.Result {
	case control.ResultSuperseded:
		return verdictSuperseded
	case control.ResultCleanup:
		return verdictCleanup
	default:
		return verdictKeep
	}
}

func liveLaunchCleanup(f *LaunchFailure) bool {
	p := control.Params{}
	next, ok := control.Step(control.Initial(p), control.SettleLive{
		Cleanup: f.Verdict == verdictCleanup, KnownDelivery: !f.DeliveryUnknown, Closed: f.CloseError == "",
	}, p)
	return ok && next.Result == control.ResultCleanup
}

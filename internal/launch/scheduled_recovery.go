package launch

import (
	"context"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

func beginTaskLaunch(s *remote.Session, cfg *config.Config, task api.Task, input remoteLaunchInput) (*remote.ActionJournal, bool, error) {
	logical := launchReceiptInput{task.TaskID, input}
	if input.StartOrder == "" || task.State == "todo" {
		return beginGatedAction(s, cfg, input.Launcher, "task-launch", logical, !input.Native)
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteCall)
	defer cancel()
	order, err := s.Project.StartOrder(ctx, input.StartOrder)
	if err != nil {
		return nil, false, err
	}
	if order.ScheduleAttempt == 0 {
		return beginGatedAction(s, cfg, input.Launcher, "task-launch", logical, !input.Native)
	}
	claim := task.Claim
	if claim == nil || order.Shared || order.State != api.StartOrderAccepted || order.ID != input.StartOrder || order.ProjectID != s.Info.ID || order.TaskID != task.TaskID || order.TargetClientID != s.Client.ClientID() || claim.ClientID != order.TargetClientID || claim.Generation != order.Generation || order.Generation == 0 || !api.ClaimStands(claim.Status) {
		return nil, false, launchError("remote.launch_reconciliation_required", input.StartOrder)
	}
	return s.BeginActionGated("task-launch", logical, false, func(a *remote.LocalAction) error {
		if a == nil || a.TaskID != task.TaskID || a.ExecutionID != claim.ExecutionID || a.Takeover || a.ClaimInput == nil || a.ClaimKey == "" || a.ClaimInput.StartOrderID != order.ID || a.ClaimInput.ClientID != claim.ClientID || a.ClaimInput.ExecutionID != claim.ExecutionID || launchWouldStart(a, false) {
			return launchError("remote.launch_reconciliation_required", order.ID)
		}
		return nil
	})
}

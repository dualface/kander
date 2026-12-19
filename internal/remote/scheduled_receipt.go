package remote

import (
	"context"
	"encoding/json"

	"github.com/dualface/kander/v2/api"
	receipt "github.com/dualface/kander/v2/internal/statemachine/clientlaunchreceipt"
)

func PendingOrderReceipt(ctx context.Context, home, url string, order api.StartOrder, claim *api.ClaimView) (bool, error) {
	if claim == nil || claim.ClientID != order.TargetClientID || claim.Generation != order.Generation || !api.ClaimStands(claim.Status) {
		return false, nil
	}
	s := Session{Home: home, ServerURL: url, Info: api.Project{ID: order.ProjectID}}
	var pending bool
	matches := 0
	err := s.readLaunchActions(ctx, func(_ string, data []byte) error {
		var action LocalAction
		if json.Unmarshal(data, &action) != nil || action.Kind != "task-launch" || action.ExecutionID != claim.ExecutionID {
			return nil
		}
		matches++
		request := action.ClaimInput
		if action.Schema != 1 || action.TaskID != order.TaskID || action.Takeover || action.ClaimKey == "" || request == nil || request.StartOrderID != order.ID || request.ClientID != claim.ClientID || request.ExecutionID != claim.ExecutionID || action.AgentPID != 0 || action.AgentStart != "" {
			return nil
		}
		_, pending = receipt.Step(action.LaunchReceipt(), receipt.AutoFail{}, receipt.Params{})
		return nil
	})
	return matches == 1 && pending && err == nil, err
}

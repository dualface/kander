package launch

import (
	"context"
	"fmt"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
)

func commandRemoteRelease(cfg *config.Config, task, decision string) error {
	ctx, cancel := context.WithTimeout(context.Background(), remoteCall)
	defer cancel()
	ctx, session, _, finishOperation, err := openRemoteOperation(ctx, cfg)
	if err != nil {
		return err
	}
	defer finishOperation()
	credential, found, err := session.Credential(task)
	if err != nil {
		return err
	}
	if !resumeAllows(clientresume.ActiveHolder{LocalHolder: found, Lost: credential.Lost}) {
		return launchError("remote.execution_holder_required")
	}
	state, err := session.Project.ExecutionState(ctx, task, *credential.Claim())
	if err != nil {
		return err
	}
	var presence api.AgentObservation
	if declaredSelfClaimStop(state.Task, state.Record, credential) ||
		declaredTakeoverStop(ctx, session, state.Task, state.Record, credential) {
		presence = api.AgentObservation{Status: "stopped", Reason: t("remote.self_claim_stop_declared"), ObservedAt: time.Now().UTC()}
	} else {
		presence = observeExecution(ctx, session, credential).Presence
	}
	if !resumeAllows(clientresume.Release{Found: found, Lost: credential.Lost, Stopped: presence.Status == "stopped"}) {
		return launchError("remote.restart_needs_stopped")
	}
	if _, err := session.Project.Execution(ctx, client.NewKey(), task, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Presence: &presence, Decision: decision}, *credential.Claim()); err != nil {
		return err
	}
	if err := remote.RemoveCredential(session.Home, credential); err != nil {
		return err
	}
	if !command.JSON() {
		fmt.Println(t("remote.execution_released", task))
	}
	return nil
}

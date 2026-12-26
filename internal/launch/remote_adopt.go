package launch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientadoption"
)

func commandRemoteAdopt(cfg *config.Config, task, decision string) error {
	ctx, cancel := context.WithTimeout(context.Background(), remoteCall)
	defer cancel()
	ctx, session, cwd, finishOperation, err := openRemoteOperation(ctx, cfg)
	if err != nil {
		return err
	}
	defer finishOperation()
	credential, found, err := session.Credential(task)
	if err != nil {
		return err
	}
	protocol := newAdoptionProtocol()
	if !protocol.advance(clientadoption.Holder{Found: found, Lost: credential.Lost}) {
		return launchError("remote.execution_holder_required")
	}
	state, err := session.Project.ExecutionState(ctx, task, *credential.Claim())
	if err != nil {
		return err
	}
	declared := declaredTakeoverStop(ctx, session, state.Task, state.Record, credential)
	unfinished := protocol.advance(clientadoption.Unfinished{Declared: declared, UnfinishedStart: state.Record.StartUnfinished()})
	if !unfinished && declared {
		return launchError("remote.launcherless_takeover_release_first", task)
	}
	snapshot := board.Snapshot{Entry: board.Entry{TaskID: task, State: state.Task.State}, Text: state.Task.Text, Revision: state.Task.Revision}
	if err := board.CheckAdoptable(snapshot, state.Record); err != nil {
		return err
	}
	if !unfinished {
		return launchError("board.adopt_needs_unfinished_start", task, state.Record.Status)
	}
	cardSession := board.MetadataFrom(state.Task.Text, board.FieldSession)
	parsed := parseSessionValue(cardSession)
	if !protocol.advance(clientadoption.Identify{
		SessionKnown: credential.Session != "", WindowSame: credential.Window == board.MetadataFrom(state.Task.Text, board.FieldWindow),
		SessionSame: credential.Session == cardSession, Reconcilable: parsed != nil && parsed.Reference != "" && parsed.Agent == credential.Session,
	}) {
		return launchError("launch.start_identity_changed")
	}
	observed := observeLocalExecutionEvidence(ctx, session, credential)
	presence, unmarked := observed.Presence, observed.Unmarked
	if !protocol.advance(clientadoption.Observe{Alive: presence.Status == "alive", Unmarked: unmarked}) {
		return launchError("launch.adopt_liveness_unconfirmed", task, presence.Status, presence.Reason)
	}
	if err := repairRemoteAdoptSession(ctx, cfg, cwd, session, state, &credential, &protocol); err != nil {
		return err
	}
	if protocol.Phase == clientadoption.ProtocolPhaseRepaired {
		state, err = recheckRemoteAdoption(ctx, session, credential, state, credential.Session, false)
		if err != nil {
			return err
		}
		if !protocol.advance(clientadoption.Recheck{}) {
			return launchError("launch.adopt_changed_after_marker", task)
		}
		presence = observeLocalExecution(ctx, session, credential)
	}
	if !protocol.advance(clientadoption.ServerAdopt{Alive: presence.Status == "alive"}) {
		return launchError("launch.adopt_liveness_unconfirmed", task, presence.Status, presence.Reason)
	}
	_, err = session.Project.Execution(ctx, client.NewKey(), task, api.ExecutionUpdate{Action: api.ExecutionAdopt, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Presence: &presence, Decision: decision}, *credential.Claim())
	if err != nil {
		return err
	}
	if !command.JSON() {
		fmt.Println(t("launch.adopted", task, orNA(credential.Window)))
	}
	return nil
}

type localObservation struct {
	Presence     api.AgentObservation
	Unmarked     bool
	ReceiptProof bool
}

func observeLocalExecution(ctx context.Context, session *remote.Session, credential remote.Credential) api.AgentObservation {
	return observeLocalExecutionEvidence(ctx, session, credential).Presence
}

func observeLocalExecutionEvidence(ctx context.Context, session *remote.Session, credential remote.Credential) localObservation {
	result := api.AgentObservation{Status: "unknown", ObservedAt: time.Now().UTC()}
	if credential.AgentPID > 0 {
		if credential.AgentStart == "" || credential.BootID == "" {
			return localObservation{Presence: result}
		}
		boot, err := process.BootIdentity()
		if err != nil {
			return localObservation{Presence: result}
		}
		if !process.SameBoot(credential.BootID, boot) {
			result.Status = "stopped"
			return localObservation{Presence: result}
		}
		facts, err := process.ObserveProcess(ctx, credential.AgentPID)
		if errors.Is(err, process.ErrProcessGone) || err == nil && facts.Start != credential.AgentStart {
			result.Status = "stopped"
		} else if err == nil {
			result.Status = "alive"
		}
		return localObservation{Presence: result}
	}
	if credential.Window == "" {
		proof, _ := session.TaskLaunchStopProof(ctx, credential)
		result.Reason = t(proof.Reason)
		if proof.Stopped {
			result.Status = "stopped"
		}
		return localObservation{Presence: result, ReceiptProof: proof.Stopped}
	}
	reports := liveness.ObserveAgentStatus(ctx, []liveness.AgentStatusInput{{TaskID: credential.TaskID, Session: credential.Session, Window: credential.Window}}, liveness.BatchOptions{})
	if len(reports) == 1 {
		report := reports[0]
		result.Reason, result.RuntimeState = report.Detail, report.RuntimeState
		if report.Status == liveness.Alive || report.Status == liveness.AliveOrphaned {
			result.Status = "alive"
		}
		if report.Status == liveness.Stopped || report.Status == liveness.IdentityMismatch {
			result.Status = "stopped"
		}
		return localObservation{Presence: result, Unmarked: report.Status == liveness.Unknown && report.Evidence != nil && report.Evidence.Unmarked}
	}
	return localObservation{Presence: result}
}

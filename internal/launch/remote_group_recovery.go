package launch

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientadoption"
)

type coordinatorRecoveryCall struct {
	Schema int                          `json:"schema"`
	Key    string                       `json:"key"`
	Input  api.GroupRecover             `json:"input"`
	Proof  client.Claim                 `json:"proof"`
	Result *board.CoordinatorCheckpoint `json:"result,omitempty"`
}

func prepareRemoteGroupRecovery(ctx context.Context, session *remote.Session, request board.CoordinatorRecover, execution string) (api.GroupRecover, client.Claim, error) {
	task, err := session.Project.Show(ctx, request.Member)
	if err != nil {
		return api.GroupRecover{}, client.Claim{}, err
	}
	input := api.GroupRecover{Request: request, ObservedRevision: task.Revision, Observation: api.AgentObservation{Status: "stopped", Reason: "finished member recovery"}}
	protocol := newAdoptionProtocol()
	member := clientadoption.Member{Active: task.State == "working" || task.State == "review", Missing: task.Claim == nil}
	var generation uint64
	if c := task.Claim; c != nil {
		member.Lost = c.Status == api.ClaimLost
		member.Lapsed = c.Status == api.ClaimLapsed
		member.Released = c.Status == api.ClaimReleased
		generation = c.Generation
	}
	if !protocol.advance(member) {
		return input, client.Claim{}, launchError("remote.coordinator_holder_recovery_required")
	}
	var tasks []string
	switch protocol.Phase {
	case clientadoption.ProtocolPhaseLostMember:
		input.Lost = &api.RecoveryLease{ExecutionID: execution, ExpectedGeneration: generation}
		input.Observation = api.AgentObservation{Status: "unknown", Reason: "the service lease is lost or released; the predecessor host was not probed"}
	case clientadoption.ProtocolPhaseHeldMember:
		own := task.Claim.ClientID == session.Client.ClientID()
		var credential remote.Credential
		var found bool
		if own {
			credential, found, err = session.Credential(task.TaskID)
			if err != nil {
				return input, client.Claim{}, err
			}
		}
		if !protocol.advance(clientadoption.MemberCredential{
			Own: own, Found: found, Lost: credential.Lost,
			Generation: credential.Generation == generation, Execution: credential.ExecutionID == task.Claim.ExecutionID,
		}) {
			return input, client.Claim{}, launchError("remote.coordinator_holder_recovery_required")
		}
		input.Observation = observeLocalExecution(ctx, session, credential)
		if !protocol.advance(clientadoption.MemberStop{Stopped: input.Observation.Status == "stopped"}) {
			return input, client.Claim{}, launchError("remote.coordinator_stopped_required")
		}
		state, err := session.Project.ExecutionState(ctx, task.TaskID, *credential.Claim())
		if err != nil {
			return input, client.Claim{}, err
		}
		if !protocol.advance(clientadoption.MemberRevision{Same: state.Task.Revision == task.Revision}) {
			return input, client.Claim{}, &api.Error{Code: api.CodeRevisionConflict, Message: config.Text("remote.delivery_card_changed")}
		}
		input.ObservationTicket = state.ObservationTicket
		tasks = []string{task.TaskID}
	}
	if !protocol.advance(clientadoption.Authority{}) {
		return input, client.Claim{}, launchError("remote.coordinator_holder_recovery_required")
	}
	proof, err := session.CoordinatorAuthority(request.GroupID, tasks)
	return input, proof, err
}

// restoreRecovery runs under the action lock, before even a failed journal
// can be replaced. A prepared receipt has never crossed the network. Only
// a frozen pending call can be resent, with its original key and proof.
func (call *coordinatorRecoveryCall) restoreRecovery(protocol *adoptionProtocol, action *remote.LocalAction, request board.CoordinatorRecover) error {
	var phase string
	payload := action != nil && len(action.Result) > 0
	if action != nil {
		phase = action.Phase
	}
	if payload {
		if err := json.Unmarshal(action.Result, call); err != nil {
			return launchError("remote.launch_receipt_damaged")
		}
		if !protocol.advance(clientadoption.ValidCall{
			Schema: call.Schema == 1, Key: api.ValidIdentity(call.Key), Same: reflect.DeepEqual(call.Input.Request, request),
			Execution: call.Input.Lost == nil || call.Input.Lost.ExecutionID == action.ExecutionID,
		}) {
			return launchError("remote.launch_receipt_damaged")
		}
	}
	if phase == "pending" || phase == "complete" {
		if !protocol.advance(clientadoption.LoadRecovery{
			Frozen: phase == "pending", Done: phase == "complete", Valid: payload, HasResult: call.Result != nil,
		}) {
			return launchError("remote.launch_receipt_damaged")
		}
	} else if !protocol.advance(clientadoption.BeginRecovery{
		Absent: action == nil, PreparedOnly: phase == "prepared", PriorFailure: phase == "failed", Payload: payload, HasResult: call.Result != nil,
	}) {
		return launchError("remote.launch_receipt_damaged")
	}
	return nil
}

func (call coordinatorRecoveryCall) persist(journal *remote.ActionJournal, phase clientadoption.ProtocolPhase) error {
	var name string
	switch phase {
	case clientadoption.ProtocolPhasePending:
		name = "pending"
	case clientadoption.ProtocolPhaseFailed:
		name = "failed"
	case clientadoption.ProtocolPhaseComplete:
		name = "complete"
	default:
		return launchError("remote.launch_receipt_damaged")
	}
	data, err := json.Marshal(call)
	if err != nil {
		return err
	}
	journal.Value.Phase = name
	journal.Value.Result = data
	return journal.Save()
}

func recoverRemoteCoordinatorMember(ctx context.Context, session *remote.Session, request board.CoordinatorRecover) (board.CoordinatorCheckpoint, error) {
	protocol := newAdoptionProtocol()
	var call coordinatorRecoveryCall
	journal, _, err := session.BeginActionGated("coordinator-recover", request, true, func(action *remote.LocalAction) error {
		return call.restoreRecovery(&protocol, action, request)
	})
	if err != nil {
		return board.CoordinatorCheckpoint{}, err
	}
	defer journal.Close()
	switch protocol.Phase {
	case clientadoption.ProtocolPhaseComplete:
		return *call.Result, nil
	case clientadoption.ProtocolPhasePrepared:
		call = coordinatorRecoveryCall{Schema: 1, Key: client.NewKey()}
		call.Input, call.Proof, err = prepareRemoteGroupRecovery(ctx, session, request, journal.Value.ExecutionID)
		if err != nil {
			return board.CoordinatorCheckpoint{}, err
		}
		if !protocol.advance(clientadoption.Freeze{}) {
			return board.CoordinatorCheckpoint{}, launchError("remote.launch_receipt_damaged")
		}
		if err := call.persist(journal, protocol.Phase); err != nil {
			return board.CoordinatorCheckpoint{}, err
		}
	}
	if !protocol.advance(clientadoption.Dispatch{}) {
		return board.CoordinatorCheckpoint{}, launchError("remote.launch_receipt_damaged")
	}
	value, err := session.Project.CoordinatorAction(ctx, call.Key, request.GroupID, "recover", call.Input, call.Proof)
	if !protocol.advance(clientadoption.Outcome{Success: err == nil, Known: err != nil && remote.RequestFailureKnown(err)}) {
		return board.CoordinatorCheckpoint{}, errors.Join(err, launchError("remote.launch_receipt_damaged"))
	}
	if protocol.Phase == clientadoption.ProtocolPhasePending {
		return value, err
	}
	if protocol.Phase == clientadoption.ProtocolPhaseComplete {
		call.Result = &value
	}
	return value, errors.Join(err, call.persist(journal, protocol.Phase))
}

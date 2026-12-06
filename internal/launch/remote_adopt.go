package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

func commandRemoteAdopt(cfg *config.Config, task, decision string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteCall)
	defer cancel()
	session, err := remote.Open(ctx, cfg, cwd)
	if err != nil {
		return err
	}
	operationCtx, finishOperation := session.OperationContext(ctx)
	defer finishOperation()
	ctx = operationCtx
	credential, found, err := session.Credential(task)
	if err != nil {
		return err
	}
	if !found || credential.Lost {
		return launchError("remote.execution_holder_required")
	}
	state, err := session.Project.ExecutionState(ctx, task, *credential.Claim())
	if err != nil {
		return err
	}
	if declaredTakeoverStop(ctx, session, state.Task, state.Record, credential) {
		return launchError("remote.launcherless_takeover_release_first", task)
	}
	snapshot := board.Snapshot{Entry: board.Entry{TaskID: task, State: state.Task.State}, Text: state.Task.Text, Revision: state.Task.Revision}
	if err := board.CheckAdoptable(snapshot, state.Record); err != nil {
		return err
	}
	if !state.Record.StartUnfinished() {
		return launchError("board.adopt_needs_unfinished_start", task, state.Record.Status)
	}
	cardSession := board.MetadataFrom(state.Task.Text, board.FieldSession)
	if credential.Session == "" || credential.Window != board.MetadataFrom(state.Task.Text, board.FieldWindow) {
		return launchError("launch.start_identity_changed")
	}
	if credential.Session != cardSession {
		// Only an earlier repair that wrote the server but not the local
		// credential can be reconciled. The pane must corroborate it below.
		parsed := parseSessionValue(cardSession)
		if parsed == nil || parsed.Reference == "" || parsed.Agent != credential.Session {
			return launchError("launch.start_identity_changed")
		}
	}
	observed := observeLocalExecutionEvidence(ctx, session, credential)
	presence, unmarked := observed.Presence, observed.Unmarked
	if presence.Status != "alive" && !unmarked {
		return launchError("launch.adopt_liveness_unconfirmed", task, presence.Status, presence.Reason)
	}
	repaired, err := repairRemoteAdoptSession(ctx, cfg, cwd, session, state, &credential)
	if err != nil {
		return err
	}
	if repaired {
		state, err = recheckRemoteAdoption(ctx, session, credential, state, credential.Session, false)
		if err != nil {
			return err
		}
		presence = observeLocalExecution(ctx, session, credential)
	}
	if presence.Status != "alive" {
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

// localObservation is the local probe of an execution with the facts that stay on this host:
// they never enter the api.AgentObservation sent to the service.
type localObservation struct {
	Presence api.AgentObservation
	// Unmarked preserves the narrow proof that a foreground-process backend
	// found the right agent but lacks the pane marker.
	Unmarked bool
	// ReceiptProof marks a stopped presence that only the launch receipt
	// proves: the starter ended before it sent the agent command, so the
	// session never ran. It allows a takeover or a release, never a native
	// continuation.
	ReceiptProof bool
}

// observeLocalExecution never reads a card path or searches a foreign pane.
func observeLocalExecution(ctx context.Context, session *remote.Session, credential remote.Credential) api.AgentObservation {
	return observeLocalExecutionEvidence(ctx, session, credential).Presence
}

// observeLocalExecutionEvidence probes the execution of credential on this host. An execution
// with neither a window nor an agent process records no address, which no terminal can be asked
// about; its launch receipt decides instead (remote.Session.TaskLaunchStopProof).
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
		// An error leaves the observation unknown with a fixed reason: the error
		// text may name local paths, and the reason is sent to the service.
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

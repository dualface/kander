package launch

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
	control "github.com/dualface/kander/v2/internal/statemachine/clientlaunchcontrol"
	receipt "github.com/dualface/kander/v2/internal/statemachine/clientlaunchreceipt"
)

// In a pre-command phase the schema-1 result slot holds a write-ahead
// intent. Only a proven live cleanup or automatic stop can create one.
type launchAbandonment struct {
	Key        string              `json:"abandonment_key"`
	ClaimKey   string              `json:"claim_key"`
	TaskID     string              `json:"task_id"`
	Generation uint64              `json:"generation"`
	Update     api.ExecutionUpdate `json:"update"`
}

// Bind the exact update and the evidence boundary to the original grant.
// Replaying its claim receipt recovers the token even after local removal.
func abandonmentKey(c remote.Credential, a remote.LocalAction, u api.ExecutionUpdate) (string, error) {
	mac := hmac.New(sha256.New, []byte(c.Token))
	err := json.NewEncoder(mac).Encode([]any{"launch-abandonment", c.ServerURL, c.ProjectID, c.ClientID, c.TaskID, c.ExecutionID, c.Generation, a.ClaimKey, a.Takeover, a.Phase, a.AgentCommand, a.Window, a.AllocationState, u})
	return hex.EncodeToString(mac.Sum(nil)), err
}

func commitAbandonment(ctx context.Context, service *remote.Session, c remote.Credential, takeover bool, j *remote.ActionJournal, failed remote.LocalAction, reason string) error {
	u := api.ExecutionUpdate{Action: api.ExecutionRollback, Reason: reason}
	if takeover {
		state, err := service.Project.ExecutionState(ctx, c.TaskID, *c.Claim())
		if err != nil {
			return err
		}
		u = api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket,
			Presence: &api.AgentObservation{Status: "stopped"}, Decision: "launcher proved no executor delivery: " + c.ExecutionID}
	}
	return stageAbandonment(ctx, service, c, j, failed, u)
}

func stageAbandonment(ctx context.Context, service *remote.Session, c remote.Credential, j *remote.ActionJournal, failed remote.LocalAction, u api.ExecutionUpdate) error {
	key, err := abandonmentKey(c, j.Value, u)
	if err != nil {
		return err
	}
	op := launchAbandonment{Key: key, ClaimKey: j.Value.ClaimKey, TaskID: c.TaskID, Generation: c.Generation, Update: u}
	data, err := json.Marshal(op)
	if err != nil {
		return err
	}
	j.Value.Result = data
	if err := j.SaveDurable(); err != nil {
		return err
	}
	return applyAbandonment(ctx, service, c, j, failed, op)
}

func recoverAbandonment(ctx context.Context, service *remote.Session, j *remote.ActionJournal) error {
	a := j.Value
	failed, err := nextLaunchReceipt(j, receipt.Fail{})
	if err != nil {
		return err
	}
	var op launchAbandonment
	action := api.ExecutionRollback
	if a.Takeover {
		action = api.ExecutionRelease
	}
	if a.Kind != "task-launch" || a.ClaimKey == "" || a.ClaimInput == nil || a.ExecutionID == "" || a.TaskID == "" ||
		a.ClaimInput.ExecutionID != a.ExecutionID || a.ClaimInput.ClientID != service.Client.ClientID() ||
		json.Unmarshal(a.Result, &op) != nil || op.ClaimKey != a.ClaimKey || op.TaskID != a.TaskID ||
		op.Generation == 0 || len(op.Key) != sha256.Size*2 || op.Update.Action != action {
		return launchError("remote.launch_reconciliation_required", j.Path)
	}
	grant, err := replayLaunchGrant(ctx, service, j)
	if err != nil {
		return err
	}
	if grant.Task.TaskID != a.TaskID || grant.Claim.ExecutionID != a.ExecutionID || grant.Claim.ClientID != a.ClaimInput.ClientID || grant.Claim.Generation != op.Generation || grant.Token == "" {
		return launchError("remote.launch_reconciliation_required", j.Path)
	}
	c := remote.Credential{ServerURL: service.ServerURL, ProjectID: service.Info.ID, ClientID: grant.Claim.ClientID, TaskID: a.TaskID, ExecutionID: a.ExecutionID, Generation: op.Generation, Token: grant.Token}
	key, err := abandonmentKey(c, a, op.Update)
	if err != nil || !hmac.Equal([]byte(key), []byte(op.Key)) {
		return launchError("remote.launch_reconciliation_required", j.Path)
	}
	err = applyAbandonment(ctx, service, c, j, failed, op)
	// A crash before submission may outlive the release ticket. Only a
	// definite refusal and the same live holder and revision allow renewal.
	// A committed release always replays before ticket validation.
	if a.Takeover && api.IsCode(err, api.CodeEvidenceIncomplete) {
		state, readErr := service.Project.ExecutionState(ctx, c.TaskID, *c.Claim())
		if readErr != nil {
			return readErr
		}
		if state.Task.Revision != op.Update.ExpectedRevision {
			return err
		}
		op.Update.ObservationTicket = state.ObservationTicket
		err = stageAbandonment(ctx, service, c, j, failed, op.Update)
	}
	if err != nil {
		return err
	}
	return launchError("remote.launch_no_executor_reconciled", j.Path)
}

var saveAbandonmentReceipt = (*remote.ActionJournal).SaveDurable

func applyAbandonment(ctx context.Context, service *remote.Session, c remote.Credential, j *remote.ActionJournal, failed remote.LocalAction, op launchAbandonment) error {
	task, err := service.Project.Execution(ctx, op.Key, c.TaskID, op.Update, *c.Claim())
	if err != nil {
		// A definitive rollback refusal leaves the generation active.
		// Let the live launcher record unresolved executor evidence.
		if op.Update.Action == api.ExecutionRollback && api.IsCode(err, api.CodeEvidenceIncomplete) {
			j.Value.Result = nil
			if saveErr := j.SaveDurable(); saveErr != nil {
				return saveErr
			}
		}
		return err
	}
	claim := task.Claim
	identity := task.TaskID == c.TaskID && claim != nil && claim.ClientID == c.ClientID && claim.ExecutionID == c.ExecutionID && claim.Generation == c.Generation
	settled := claim != nil && ((!j.Value.Takeover && claim.Status == api.ClaimReleased) || (j.Value.Takeover && claim.Status == api.ClaimLost))
	p := control.Params{}
	next, ok := control.Step(control.Initial(p), control.SettleIntent{LockHeld: j.LockHeld(), Identity: identity, Settled: settled}, p)
	if !ok || next.Result != control.ResultCleanup {
		return launchError("remote.launch_reconciliation_required", j.Path)
	}
	if err := remote.RemoveCredential(service.Home, c); err != nil {
		return err
	}
	pending := j.Value
	failed.Result = nil
	j.Value = failed
	if err := saveAbandonmentReceipt(j); err != nil {
		j.Value = pending
		return err
	}
	return nil
}

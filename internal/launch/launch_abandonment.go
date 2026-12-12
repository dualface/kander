package launch

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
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
	if err := flushAbandonment(j); err != nil {
		return err
	}
	return applyAbandonment(ctx, service, c, j, failed, op)
}

// Atomic replacement makes an intent visible before the file and directory
// syncs finish. Repeat both syncs on every restart, even for an exact replay.
func flushAbandonment(j *remote.ActionJournal) error {
	if !j.LockHeld() {
		return launchError("remote.launch_reconciliation_required", j.Path)
	}
	err := j.SaveDurable()
	p := control.Params{}
	next, ok := control.Step(control.Initial(p), control.SendIntent{LockHeld: j.LockHeld(), Flushed: err == nil}, p)
	if !ok || next.Result != control.ResultCleanup {
		if err != nil {
			return err
		}
		return launchError("remote.launch_reconciliation_required", j.Path)
	}
	return nil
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
	if err := flushAbandonment(j); err != nil {
		return err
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
	if a.Takeover && err != nil {
		err = refreshAbandonment(ctx, service, c, j, failed, op, err)
	}
	if err != nil {
		return err
	}
	return launchError("remote.launch_no_executor_reconciled", j.Path)
}

// Refresh only after the service definitively refuses the original operation.
// A committed release replays before the service checks revisions or tickets.
func refreshAbandonment(ctx context.Context, service *remote.Session, c remote.Credential, j *remote.ActionJournal, failed remote.LocalAction, op launchAbandonment, refusal error) error {
	refused := api.IsCode(refusal, api.CodeEvidenceIncomplete) || api.IsCode(refusal, api.CodeRevisionConflict)
	if !refused {
		return refusal
	}
	state, err := service.Project.ExecutionState(ctx, c.TaskID, *c.Claim())
	if err != nil {
		return err
	}
	stopped, err := restartLaunchDecision(j)
	if err != nil {
		return err
	}
	claim := state.Task.Claim
	holder := matchesLaunchClaim(state.Task, c) && api.ClaimStands(claim.Status) && !state.Standing.Superseded &&
		state.Task.Revision >= op.Update.ExpectedRevision && state.ObservationTicket != ""
	// Standing.Evidence includes human edits. Release preserves those edits.
	// Require the actual takeover record to remain pending and unaddressed.
	r := state.Record
	pending := r.TaskID == c.TaskID && r.Kind == board.ExecutionTakeover && r.Status == board.ExecutionPending &&
		r.Window == "" && r.Process == nil && j.Value.AgentPID == 0 && j.Value.AgentStart == "" &&
		claim != nil && (claim.Observation == nil || claim.Observation.Status != "alive")
	p := control.Params{}
	next, ok := control.Step(control.Initial(p), control.RefreshRelease{Refused: refused, Holder: holder, Stopped: stopped, Pending: pending}, p)
	if !ok {
		return refusal
	}
	switch next.Result {
	case control.ResultCleanup:
		op.Update.ExpectedRevision = state.Task.Revision
		op.Update.ObservationTicket = state.ObservationTicket
		return stageAbandonment(ctx, service, c, j, failed, op.Update)
	case control.ResultKeep:
		unresolved, err := nextLaunchReceipt(j, receipt.Unresolve{})
		if err != nil {
			return err
		}
		unresolved.Result = nil
		j.Value = unresolved
		if err := j.SaveDurable(); err != nil {
			return err
		}
		return &UnresolvedError{TaskID: c.TaskID, Window: r.Window, Reason: t("remote.launch_reconciliation_required", j.Path), Command: "kander"}
	default:
		return refusal
	}
}

func matchesLaunchClaim(task api.Task, c remote.Credential) bool {
	claim := task.Claim
	return task.TaskID == c.TaskID && claim != nil && claim.ClientID == c.ClientID && claim.ExecutionID == c.ExecutionID && claim.Generation == c.Generation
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
	identity := matchesLaunchClaim(task, c)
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

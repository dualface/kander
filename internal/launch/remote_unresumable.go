package launch

import (
	"context"
	"errors"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
)

// observeExecution is the local probe the refusals of notify and a plain resume use. Tests
// replace it to count the probes or to fake their result.
var observeExecution = observeLocalExecutionEvidence

// holdsExecution reports whether this host holds the card's current execution: the claim stands
// on this client, and the local credential names that execution and is not lost.
func holdsExecution(session *remote.Session, card api.Task, credential remote.Credential, found bool) bool {
	return resumeAllows(clientresume.SameHolder{
		Found: found, Lost: credential.Lost, Standing: card.Claim != nil && api.ClaimStands(card.Claim.Status),
		SameClient:    card.Claim != nil && card.Claim.ClientID == session.Client.ClientID(),
		SameExecution: sameResumeExecution(card.Claim, credential),
	})
}

// selfClaimReleasable reports whether the card's current execution is a self-claim that the
// holding host may release on the user's decision: an unfinished claim or reclaim record of a card
// outside a task group, with no session and no window recorded. v2 creates claim records
// (kander move --owner) and reclaim records (kander move --owner --decision on a review card),
// both with empty SESSION and WINDOW. A recover record is excluded because coordinator recover
// already released its claim, and a takeover or pending record is excluded here (legacy
// launcherless takeover/pending records are handled separately by launcherlessTakeover and
// declaredTakeoverStop). Group members keep the probe: their recovery follows the group rules. A
// server that answers without a record yields the zero record, which never qualifies.
func selfClaimReleasable(card api.Task, record board.ExecutionRecord) bool {
	return resumeAllows(clientresume.SelfClaim{
		Terminal: record.ExecutionTerminal(), ClaimKind: record.Kind == board.ExecutionClaim || record.Kind == board.ExecutionReclaim,
		BlankRecord: record.Session == "" && record.Window == "", Ungrouped: board.TaskGroupFrom(card.Text) == "",
	})
}

// declaredSelfClaimStop adds the local credential to selfClaimReleasable: it records no agent
// process, window, or session, so no probe and no launch receipt can observe the execution, and
// only the user's decision can declare that the claiming session ended.
func declaredSelfClaimStop(card api.Task, record board.ExecutionRecord, credential remote.Credential) bool {
	return resumeAllows(clientresume.Declare{Eligible: selfClaimReleasable(card, record), NoProcess: credential.AgentPID == 0, NoLocation: credential.Window == "" && credential.Session == ""})
}

// launcherlessTakeover reports whether the card's current execution is a legacy launcherless
// takeover (for example left by an earlier v2 kander move --owner --decision, or a direct
// POST .../takeover call without a Start input): a pending takeover outside a task group whose
// record and card header name neither a session nor a window. Every launcher takeover sends a
// non-empty Session in its claim request, so an empty session separates the two on the server
// side. Group members keep the probe.
func launcherlessTakeover(card api.Task, record board.ExecutionRecord) bool {
	return resumeAllows(clientresume.Legacy{
		Takeover: record.Kind == board.ExecutionTakeover, Pending: record.Status == board.ExecutionPending,
		BlankRecord: record.Session == "" && record.Window == "",
		BlankCard:   board.MetadataFrom(card.Text, board.FieldSession) == "" && board.MetadataFrom(card.Text, board.FieldWindow) == "",
		Ungrouped:   board.TaskGroupFrom(card.Text) == "",
	})
}

// declaredTakeoverStop adds the holding host's local facts to launcherlessTakeover: the local
// credential records no agent process, window, or session, and this host has no launch receipt
// for this task and execution (a valid schema-1 launch receipt belonging to another task that
// shared KANDER_EXECUTION_ID yields LaunchProofOtherTask and does not block release). Because a
// launcher freezes its launch receipt before sending a claim request and always writes a non-empty
// Session into both the claim and the credential, these independent facts distinguish a legacy
// launcherless takeover from a launcher takeover. Receipt read errors, ambiguity, an empty-TaskID
// receipt, or a receipt for this task all return false and keep the ordinary probe. Group members
// keep the probe.
func declaredTakeoverStop(ctx context.Context, session *remote.Session, card api.Task, record board.ExecutionRecord, credential remote.Credential) bool {
	if !resumeAllows(clientresume.Declare{Eligible: launcherlessTakeover(card, record), NoProcess: credential.AgentPID == 0, NoLocation: credential.Window == "" && credential.Session == ""}) {
		return false
	}
	proof, err := session.TaskLaunchStopProof(ctx, credential)
	return resumeAllows(clientresume.NoLaunch{Readable: err == nil, Missing: proof.Reason == remote.LaunchProofNoReceipt, OtherTask: proof.Reason == remote.LaunchProofOtherTask})
}

// currentExecutionRecord reads the card's current execution record for refuseUnresumable.
func currentExecutionRecord(ctx context.Context, session *remote.Session, task string) (board.ExecutionRecord, error) {
	return withoutRecordRoute(session.Project.ExecutionRecord(ctx, task))
}

// withoutRecordRoute reads a not_found answer to the execution record route as no record: a
// server that predates the route keeps the behavior notify and a plain resume had with it.
func withoutRecordRoute(record board.ExecutionRecord, err error) (board.ExecutionRecord, error) {
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Code == api.CodeNotFound {
		return board.ExecutionRecord{}, nil
	}
	return record, err
}

// refuseUnresumable is the shared check of notify and a plain resume: neither may queue a
// message for, or continue, an execution that has no executor session (a self-claimed record) or
// a start that has not ended. A message for such a card can never reach an executor, and a second
// process on an unfinished start would rewrite WINDOW under its launcher, adoption and takeover.
// The error names only the next steps that can work. It runs no session discovery and writes
// nothing; probe is called at most once, and only for the holder of a launcher-started unfinished
// start (not a launcherless takeover).
func refuseUnresumable(card api.Task, record board.ExecutionRecord, holder bool, probe func() localObservation) error {
	if resumeAllows(clientresume.PlainResume{Terminal: record.ExecutionTerminal(), Claimed: record.SelfClaimed(), Unfinished: record.StartUnfinished()}) {
		return nil
	}
	if record.SelfClaimed() {
		if record.Kind == board.ExecutionRecover {
			return launchError("launch.recovered_execution_has_no_session", card.TaskID)
		}
		if selfClaimReleasable(card, record) {
			// The text follows the claim, never the holder: while the claim is active only its
			// holder may release it; once it is lapsed, lost or released any host may take over.
			if card.Claim != nil && card.Claim.Status == api.ClaimActive {
				return launchError("launch.self_claim_has_no_session", card.TaskID, record.Kind)
			}
			return launchError("launch.self_claim_take_over", card.TaskID, record.Kind)
		}
		return launchError("launch.execution_has_no_session", card.TaskID, record.Kind)
	}

	if launcherlessTakeover(card, record) {
		// The text follows the claim, never the holder: while the claim is active only its holder
		// may release it; once it is lapsed, lost or released any host may take over. Keep the
		// board.dispatch_start_unfinished code so callers identify an unfinished start by one code.
		if card.Claim != nil && card.Claim.Status == api.ClaimActive {
			return &board.Error{Code: "board.dispatch_start_unfinished", Message: t("launch.launcherless_takeover_active", card.TaskID)}
		}
		return &board.Error{Code: "board.dispatch_start_unfinished", Message: t("launch.launcherless_takeover_take_over", card.TaskID)}
	}
	return startUnfinishedError(card, record, holder, probe)
}

// startUnfinishedError refuses a card whose start attempt has not ended. The error is a board
// error, which no other client path builds: its code is board.dispatch_start_unfinished, the
// code kander dispatch prepare gives the same refusal, so a script tells an unfinished start by
// one code whichever command met it. Only the text differs with the ways out.
func startUnfinishedError(card api.Task, record board.ExecutionRecord, holder bool, probe func() localObservation) error {
	const code = "board.dispatch_start_unfinished"
	refuse := func(message string) error { return &board.Error{Code: code, Message: message} }
	snapshot := board.Snapshot{Entry: board.Entry{TaskID: card.TaskID, State: card.State}, Text: card.Text, Revision: card.Revision}
	if board.StartIdentityChanged(snapshot, record) {
		return refuse(t("launch.dispatch_start_unfinished_takeover", card.TaskID, record.Status, t("launch.start_identity_changed")))
	}
	if !holder {
		// Adoption and the probe that could narrow the ways out run only on the holding host.
		return refuse(t(code, card.TaskID, record.Status) + " " + t("launch.adopt_runs_on_holder"))
	}
	observed := probe()
	if observed.Presence.Status == "stopped" {
		// Adoption needs a live executor, so it cannot end this attempt.
		return refuse(t("launch.start_unfinished_stopped", card.TaskID, record.Status))
	}
	if observed.Unmarked && !markerRepairable(board.MetadataFrom(card.Text, board.FieldSession)) {
		window := board.MetadataFrom(card.Text, board.FieldWindow)
		return refuse(t("launch.dispatch_start_unfinished_takeover", card.TaskID, record.Status, t("launch.unmarked_pane_cannot_adopt", orNA(window))))
	}
	return refuse(t(code, card.TaskID, record.Status))
}

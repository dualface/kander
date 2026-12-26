package takeover

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
	"github.com/dualface/kander/v2/internal/terminal"
)

var parseDismissWindow = terminal.ParseWindow

func commandRemoteDismiss(cfg *config.Config, task string, timeout float64) error {
	if err := launch.ValidateTimeout(timeout, "dismiss"); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	service, err := remote.Open(ctx, cfg, cwd)
	if err != nil {
		return err
	}
	operationCtx, finishOperation := service.OperationContext(ctx)
	defer finishOperation()
	ctx = operationCtx
	card, err := service.Project.Show(ctx, task)
	if err != nil {
		return err
	}
	stateDoneOrArchived := card.State == "done" || card.State == "archived"
	if !stateDoneOrArchived {
		evalDismissScenePreRPC(false, false, false, false)
		return takeoverError("takeover.only_tasks_in_done_or_archived_can_be_dismissed", card.TaskID, card.State)
	}
	local, err := service.RetainedForDismiss(card)
	if err != nil {
		return err
	}
	cardSession, cardWindow := board.MetadataFrom(card.Text, board.FieldSession), board.MetadataFrom(card.Text, board.FieldWindow)
	// recordedSession is what the card and the execution record must hold:
	// the retained session, or only its agent for an execution started before
	// remote starts confirmed the discovered session to the server.
	recordedSession := local.Session
	switch evalDismissScenePreRPC(true, local.Window == cardWindow, local.Session == cardSession, agentOnlySession(cardSession, local.Session)) {
	case clientlocalguards.DismissPreVerdictOkAgentOnly:
		recordedSession = cardSession
	case clientlocalguards.DismissPreVerdictSceneMismatch:
		return remote.LocalExecutionRefused(remote.RefusalSceneMismatch, remote.RefusalValue(local.Session), remote.RefusalValue(local.Window), remote.RefusalValue(cardSession), remote.RefusalValue(cardWindow))
	}
	record, err := service.Project.ExecutionRecord(ctx, card.TaskID)
	if err != nil {
		return err
	}
	mismatch := recordMismatch(record, board.MetadataFrom(card.Text, board.FieldOwner), recordedSession)
	switch evalDismissRecordPostRPC(record.SelfClaimed(), mismatch == "") {
	case clientlocalguards.DismissPostVerdictSelfClaimed:
		return remote.LocalExecutionRefused(remote.RefusalSelfClaimed, card.TaskID, record.Kind)
	case clientlocalguards.DismissPostVerdictRecordMismatch:
		return remote.LocalExecutionRefused(remote.RefusalRecordMismatch, mismatch)
	}
	backend, address, parsed := parseDismissWindow(local.Window)
	containerSupported := parsed && backend.Capabilities().Container
	agent, reference, _ := strings.Cut(local.Session, " ")
	switch evalDismissTargetPostRPC(containerSupported, agent != "" && reference != "") {
	case clientlocalguards.DismissTargetVerdictNoContainer:
		return takeoverError("takeover.task_has_no_dismissible_terminal_container", local.Window)
	case clientlocalguards.DismissTargetVerdictSessionInvalid:
		return remote.LocalExecutionRefused(remote.RefusalSessionInvalid, local.Session)
	}
	session := launch.AgentSession{Agent: agent, Reference: reference}
	journal, fresh, err := service.BeginAction("dismiss", local)
	if err != nil {
		return err
	}
	defer journal.Close()
	// Every successful outcome removes the card's task worktrees once the
	// executor is gone. Dismiss accepts only terminal cards.
	dismissed := func(text, outcome string) {
		reportDismiss(text, card.TaskID, outcome)
		reclaimDismissed(ctx, cfg, service, card, cwd)
	}
	if !fresh && journal.Value.Phase == "complete" {
		dismissed(t("remote.execution_dismissed", card.TaskID), "dismissed")
		return nil
	}
	program, err := lookPath(backend.Executable())
	if err != nil {
		return err
	}
	pane, err := backend.PaneFacts(ctx, probeConn(program), address.Pane)
	if err != nil {
		return err
	}
	if pane.Gone {
		if err := saveDismiss(journal, false, true); err != nil {
			return err
		}
		dismissed(t("remote.execution_target_gone", card.TaskID, local.Window), "target_gone")
		return nil
	}
	if !fresh && journal.Value.Phase != "prepared" {
		return takeoverError("remote.launch_reconciliation_required", journal.Path)
	}
	if err := sameWorkerPane(ctx, backend, pane, session, nil); err != nil {
		return err
	}
	exitCommand, err := AgentExitCommand(agent)
	if err != nil {
		return err
	}
	current, err := service.Project.Show(ctx, card.TaskID)
	if err != nil {
		return err
	}
	if changed := taskChanges(card, current, local); evalDismissPreSend(changed != "", false, false) == clientlocalguards.DismissSendVerdictTaskChanged {
		return remote.LocalExecutionRefused(remote.RefusalTaskChanged, card.TaskID, changed)
	}
	// The exit intent is recorded only once every pre-send check passed. A
	// check that fails sends nothing and leaves the receipt prepared, so the
	// dismiss can run again once the pane accepts delivery; from the first
	// send on the receipt stays exiting.
	var exit paneExit
	if backend.Capabilities().AgentIdentity {
		exit, err = checkAgentPaneAt(backend, address, true, toLive(session), false)
	} else {
		exit, err = checkProcessPaneAt(backend, address, toLive(session), false)
	}
	if err != nil {
		return err
	}
	if err := saveDismiss(journal, true, false); err != nil {
		return err
	}
	if err := exit.send(session, exitCommand, timeout); err != nil {
		return err
	}
	if err := saveDismiss(journal, false, false); err != nil {
		return err
	}
	dismissed(t("remote.execution_dismissed", card.TaskID), "dismissed")
	return nil
}

// saveDismiss records intent before a send and completion after a send or
// an observed disappearance. A rejected transition never touches the receipt.
func saveDismiss(journal *remote.ActionJournal, send, gone bool) error {
	p := clientlocalguards.Params{}
	_, ok := clientlocalguards.Step(clientlocalguards.Initial(p), clientlocalguards.DismissWrite{
		Prepared: journal.Value.Phase == "prepared", Exiting: journal.Value.Phase == "exiting",
		Send: send, Gone: gone,
	}, p)
	if !ok {
		return takeoverError("remote.launch_reconciliation_required", journal.Path)
	}
	if send {
		journal.Value.Phase = "exiting"
	} else {
		journal.Value.Phase = "complete"
	}
	return journal.SaveDurable()
}

// agentOnlySession reports whether the card session is only the agent of the
// retained session, which carries a reference. A remote start recorded that
// pair for a session it discovered without confirming it to the server; the
// retained session then identifies the executor, and the pane must still prove
// it before anything is sent.
func agentOnlySession(card, retained string) bool {
	agent, reference, _ := strings.Cut(retained, " ")
	return card != "" && card == agent && reference != ""
}

// recordMismatch names each field in which the execution record differs from
// the card or the retained execution, with both values; empty means they agree.
func recordMismatch(record board.ExecutionRecord, owner, session string) string {
	var fields []string
	if record.Owner != owner {
		fields = append(fields, remote.RefusalText("record_owner", fmt.Sprintf("%q", record.Owner), fmt.Sprintf("%q", owner)))
	}
	if record.Session != session {
		fields = append(fields, remote.RefusalText("record_session", fmt.Sprintf("%q", record.Session), fmt.Sprintf("%q", session)))
	}
	return strings.Join(fields, "; ")
}

// taskChanges names what changed on the server between the first read of the
// card and the read before the exit, with the values before and after; empty
// means nothing changed.
func taskChanges(before, after api.Task, local remote.RetainedExecution) string {
	var changes []string
	if after.Revision != before.Revision {
		changes = append(changes, remote.RefusalText("change_revision", before.Revision, after.Revision))
	}
	if after.State != before.State {
		changes = append(changes, remote.RefusalText("change_state", before.State, after.State))
	}
	if after.Claim == nil {
		return strings.Join(append(changes, remote.RefusalText("change_claim_removed")), "; ")
	}
	if after.Claim.ExecutionID != local.ExecutionID {
		changes = append(changes, remote.RefusalText("change_claim_execution", local.ExecutionID, after.Claim.ExecutionID))
	}
	if after.Claim.Generation != local.Generation {
		changes = append(changes, remote.RefusalText("change_claim_generation", local.Generation, after.Claim.Generation))
	}
	return strings.Join(changes, "; ")
}

func evalDismissScenePreRPC(stateDoneOrArchived, windowMatch, sessionExact, agentOnlyValid bool) clientlocalguards.DismissPreVerdict {
	st, _ := clientlocalguards.Step(clientlocalguards.Initial(clientlocalguards.Params{}), clientlocalguards.DismissScenePreRPC{
		StateDoneOrArchived: stateDoneOrArchived,
		WindowMatch:         windowMatch,
		SessionExact:        sessionExact,
		AgentOnlyValid:      agentOnlyValid,
	}, clientlocalguards.Params{})
	return st.DismissPre
}

func evalDismissRecordPostRPC(selfClaimed, recordMatch bool) clientlocalguards.DismissPostVerdict {
	st, _ := clientlocalguards.Step(clientlocalguards.Initial(clientlocalguards.Params{}), clientlocalguards.DismissRecordPostRPC{
		SelfClaimed: selfClaimed,
		RecordMatch: recordMatch,
	}, clientlocalguards.Params{})
	return st.DismissPost
}

func evalDismissTargetPostRPC(containerSupported, sessionValid bool) clientlocalguards.DismissTargetVerdict {
	st, _ := clientlocalguards.Step(clientlocalguards.Initial(clientlocalguards.Params{}), clientlocalguards.DismissTargetPostRPC{
		ContainerSupported: containerSupported,
		SessionValid:       sessionValid,
	}, clientlocalguards.Params{})
	return st.DismissTarget
}

func evalDismissPreSend(taskChanged, paneStale, allowReverse bool) clientlocalguards.DismissSendVerdict {
	st, _ := clientlocalguards.Step(clientlocalguards.Initial(clientlocalguards.Params{}), clientlocalguards.DismissPreSend{
		TaskChanged:  taskChanged,
		PaneStale:    paneStale,
		AllowReverse: allowReverse,
	}, clientlocalguards.Params{})
	return st.DismissSend
}

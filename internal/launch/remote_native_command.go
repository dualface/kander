package launch

import (
	"context"
	"encoding/json"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/remote"
)

type nativeResumeIntent struct {
	Input              remoteLaunchInput
	Options            DispatchOptions
	NewRound           bool
	CompletedExecution string
}

// The implicit decision must be durable before a handoff can change the current
// generation. A new invocation reads this command record before agent probing.
// afterEarlyNativeGate is a seam for tests: it runs between the read-only decision and the
// receipt writer, where a concurrent retry can change the receipt.
var afterEarlyNativeGate = func() {}

// nativeResumeReceipt is the logical input of the command receipt of an implicit resume.
type nativeResumeReceipt struct {
	Task, Launcher, Message string
	Options                 DispatchOptions
}

// The implicit decision must be durable before a handoff can change the current
// generation. A new invocation reads this command record before agent probing.
func runImplicitNativeResume(ctx context.Context, session *remote.Session, card api.Task, launcher, text, messageFile string, timeout float64, options DispatchOptions) int {
	logical := nativeResumeReceipt{card.TaskID, launcher, text, options}
	credential, found, err := session.Credential(card.TaskID)
	if err != nil {
		return fail(err)
	}
	// One probe of the executor serves every decision below. A second probe could see a process
	// that exited in between and send the command down another branch.
	holder := holdsExecution(session, card, credential, found)
	var observed localObservation
	var probed bool
	probe := func() localObservation {
		if !probed {
			probed = true
			observed = observeExecution(ctx, session, credential)
		}
		return observed
	}
	ownedStopped := func() bool { return holder && probe().Presence.Status == "stopped" }
	// One read of the current execution record serves the refusal and the continuation.
	var record board.ExecutionRecord
	var recordErr error
	var recordRead bool
	readRecord := func() (board.ExecutionRecord, error) {
		if !recordRead {
			recordRead = true
			record, recordErr = session.Project.ExecutionRecord(ctx, card.TaskID)
		}
		return record, recordErr
	}
	var continuable, continuableKnown bool
	var continuableErr error
	canContinue := func() bool {
		if !continuableKnown {
			continuableKnown = true
			continuable = ownedStopped()
			if continuable {
				var read board.ExecutionRecord
				read, continuableErr = readRecord()
				continuable = continuableErr == nil && !read.StartUnfinished() && !read.SelfClaimed()
			}
		}
		return continuable
	}
	// refuse is the refusal notify shares (refuseUnresumable). A receipt of this command in the
	// pending or complete phase is decided from that receipt: an earlier invocation already
	// started its continuation or finished, and its retry must reconcile it. The refusal writes
	// no receipt: it is taken before the receipt writer, and again under the receipt lock.
	refuse := func(existing *remote.LocalAction) error {
		if card.State != "working" && card.State != "review" {
			return nil
		}
		if existing != nil && (existing.Phase == "pending" || existing.Phase == "complete") {
			return nil
		}
		read, err := withoutRecordRoute(readRecord())
		if err != nil {
			return err
		}
		return refuseUnresumable(card, read, holder, probe)
	}
	// With --json a launcher that takes the terminal is refused where this command would start an
	// agent (launchWouldStart): the receipt of the command and, for a pending command, the receipt
	// of its launch are read without writing, and the same decision is taken again under the lock
	// of the command receipt, before anything is written.
	wouldStart := func(existing *remote.LocalAction) bool {
		var child *remote.LocalAction
		if existing != nil && existing.Phase == "pending" {
			var saved nativeResumeIntent
			_ = json.Unmarshal(existing.Result, &saved)
			if stored, found, err := session.PeekAction("task-launch", launchReceiptInput{card.TaskID, saved.Input}); err == nil && found {
				child = &stored
			}
		}
		return nativeResumeWouldStart(existing, child, canContinue(), credential.ExecutionID)
	}
	gate := func(existing *remote.LocalAction) error {
		if err := refuse(existing); err != nil {
			return err
		}
		if !command.JSON() {
			return nil
		}
		if !wouldStart(existing) {
			return nil
		}
		return RefuseTerminalLauncher(launcher)
	}
	var current *remote.LocalAction
	if stored, exists, err := session.PeekAction("native-resume-command", logical); err != nil {
		return fail(err)
	} else if exists {
		current = &stored
	}
	if err := gate(current); err != nil {
		return fail(err)
	}
	afterEarlyNativeGate()
	journal, _, err := session.BeginActionGated("native-resume-command", logical, false, gate)
	if err != nil {
		return fail(err)
	}
	defer journal.Close()
	var saved nativeResumeIntent
	if len(journal.Value.Result) != 0 {
		if err := json.Unmarshal(journal.Value.Result, &saved); err != nil {
			return fail(err)
		}
	}
	if journal.Value.Phase == "pending" {
		return executeRemoteResume(saved.Input, saved.Options, saved.NewRound, messageFile, timeout, journal)
	}
	if journal.Value.Phase == "complete" {
		if !ownedStopped() || saved.CompletedExecution == "" || saved.CompletedExecution != credential.ExecutionID {
			return reportNativeReceipt(card.TaskID)
		}
		// A later confirmed stop is a new intentional continuation. Keep the child
		// task-launch receipt; rotate only this command's next decision identity.
		journal.Value.ExecutionID = remote.NewExecutionID()
		journal.Value.Result = nil
		journal.Value.Phase = "prepared"
		if err := journal.Save(); err != nil {
			return fail(err)
		}
	}
	if !canContinue() {
		if continuableErr != nil {
			return fail(continuableErr)
		}
		if launcher != "" {
			return fail(launchError("remote.launcher_requires_takeover"))
		}
		request, err := NotifyRemote(card.TaskID, text, "", "", true, timeout, options)
		if err != nil {
			return fail(err)
		}
		if code := command.Object(request); code != 0 {
			return code
		}
		return 0
	}
	options.Decision = "native-resume:" + journal.Value.ExecutionID
	return runRemoteResumeLaunch(ctx, session, card, nil, launcher, text, messageFile, timeout, options, journal)
}

func reportNativeReceipt(task string) int {
	return startedExit("resume", board.Entry{TaskID: task}, "", LaunchPlan{}, LaunchOutcome{Replayed: true}, nil)
}

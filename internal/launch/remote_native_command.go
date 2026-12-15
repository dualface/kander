package launch

import (
	"context"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
)

type nativeResumeIntent struct {
	Input              remoteLaunchInput
	Options            DispatchOptions
	NewRound           bool
	CompletedExecution string
}

var afterEarlyNativeGate = func() {}

type nativeResumeReceipt struct {
	Task, Launcher, Message string
	Options                 DispatchOptions
}

func runImplicitNativeResume(ctx context.Context, session *remote.Session, card api.Task, launcher, text, messageFile string, timeout float64, options DispatchOptions) int {
	logical := nativeResumeReceipt{card.TaskID, launcher, text, options}
	credential, found, err := session.Credential(card.TaskID)
	if err != nil {
		return fail(err)
	}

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
				continuable = resumeAllows(clientresume.ContinueNative{OwnedStopped: continuable, Readable: continuableErr == nil, Unfinished: read.StartUnfinished(), Claimed: read.SelfClaimed()})
			}
		}
		return continuable
	}

	refuse := func(existing, child *remote.LocalAction) error {
		if !resumeAllows(clientresume.ResumableState{Working: card.State == "working", Review: card.State == "review"}) {
			return nil
		}
		if existing != nil && (existing.Phase == "complete" || existing.Phase == "pending" && !launchWouldStart(child, false)) {
			return nil
		}
		read, err := withoutRecordRoute(readRecord())
		if err != nil {
			return err
		}
		return refuseUnresumable(card, read, holder, probe)
	}

	gate := func(existing *remote.LocalAction) error {
		child, err := nativeResumeLaunchReceipt(session, card.TaskID, existing)
		if err != nil {
			return err
		}
		if err := refuse(existing, child); err != nil {
			return err
		}
		if !command.JSON() {
			return nil
		}
		var continuation bool
		if existing == nil || existing.Phase != "pending" || launchWouldStart(child, false) {
			continuation = canContinue()
		}
		if !nativeResumeWouldStart(existing, child, continuation, credential.ExecutionID) {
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
	saved, err := resumeIntent(card.TaskID, &journal.Value)
	if err != nil {
		return fail(err)
	}
	var handed bool
	if journal.Value.Phase == "pending" {
		child, err := nativeResumeLaunchReceipt(session, card.TaskID, &journal.Value)
		if err != nil {
			return fail(err)
		}
		handed = !launchWouldStart(child, false)
		if handed {
			if _, ok := resumeStep(&journal.Value, clientresume.Replay{
				SameTask:     saved.Input.TaskID == card.TaskID,
				SameDecision: saved.Input.Decision == "native-resume:"+journal.Value.ExecutionID,
				Handed:       handed, ChildMatches: child != nil && (child.TaskID == "" || child.TaskID == card.TaskID) && (saved.CompletedExecution == "" || saved.CompletedExecution == child.ExecutionID),
			}); !ok {
				return fail(launchError("remote.launch_receipt_damaged"))
			}
			return executeRemoteResume(session, saved.Input, saved.Options, saved.NewRound, messageFile, timeout, journal)
		}
	}
	if journal.Value.Phase == "complete" {
		rotate := clientresume.Rotate{Stopped: ownedStopped(), SameExecution: saved.CompletedExecution != "" && saved.CompletedExecution == credential.ExecutionID}
		if _, ok := resumeStep(&journal.Value, rotate); !ok {
			return reportNativeReceipt(session, card, saved)
		}

		if err := saveResumeStep(journal, rotate, nil); err != nil {
			return fail(err)
		}
	}
	continuation := canContinue()
	if !continuation {
		if continuableErr != nil {
			return fail(continuableErr)
		}
		if launcher != "" {
			return fail(launchError("remote.launcher_requires_takeover"))
		}
	}
	if journal.Value.Phase == "pending" {

		if err := saveResumeStep(journal, clientresume.Redecide{Handed: handed}, nil); err != nil {
			return fail(err)
		}
	}
	if !continuation {
		if _, ok := resumeStep(&journal.Value, clientresume.Notify{Continuing: continuation, Launcher: launcher != ""}); !ok {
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

func reportNativeReceipt(reader receiptReader, card api.Task, saved nativeResumeIntent) int {
	entry := board.Entry{TaskID: card.TaskID}
	var tier, agent string
	var plan LaunchPlan
	outcome := LaunchOutcome{Replayed: true}
	if reader != nil {
		if child, found, err := reader.PeekAction("task-launch", launchReceiptInput{card.TaskID, saved.Input}); err == nil && found && len(child.Result) != 0 {
			if rec, recTier, err := parseTaskLaunchReceipt(card.TaskID, child.Result); err == nil {
				entry.Kind, tier, agent = rec.Size, recTier, rec.Agent
				plan = LaunchPlan{Launcher: rec.Launcher, Target: rec.Target}
				outcome = LaunchOutcome{Container: rec.Container, Pane: rec.Pane, SessionMarked: rec.SessionMarked, Replayed: true}
			}
		}
	}
	if entry.Kind == "" {
		if size, err := board.CardTextSize(card.Text); err == nil {
			entry.Kind = size
		}
	}
	if tier == "" && entry.Kind != "" {
		tier = executionTier(card.Text, entry.Kind)
	}
	return startedExit("resume", entry, tier, agent, plan, outcome, nil)
}

func nativeResumeLaunchReceipt(reader receiptReader, task string, existing *remote.LocalAction) (*remote.LocalAction, error) {
	saved, err := resumeIntent(task, existing)
	if err != nil {
		return nil, err
	}
	if existing == nil || existing.Phase != "pending" {
		return nil, nil
	}
	child, found, err := reader.PeekAction("task-launch", launchReceiptInput{task, saved.Input})
	if err != nil || !found {
		return nil, err
	}
	if !resumeAllows(clientresume.ValidReceipt{
		MatchingTask:      child.TaskID == "" || child.TaskID == task,
		MatchingExecution: saved.CompletedExecution == "" || saved.CompletedExecution == child.ExecutionID,
	}) {
		return nil, launchError("remote.launch_receipt_damaged")
	}
	return &child, nil
}

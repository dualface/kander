package launch

import (
	"context"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
)

func runRemoteResume(cfg *config.Config, agent *string, launcher, task, message, messageFile string, messageSet bool, timeout float64, decision, base string) int {
	if err := ValidateTimeout(timeout, "resume"); err != nil {
		return fail(err)
	}
	text, err := ReadMessage(message, messageSet, messageFile, "resume")
	if err != nil {
		return fail(err)
	}
	implicit := resumeAllows(clientresume.Implicit{Agent: agent != nil, Decision: decision != ""})
	if !implicit {

		input := takeoverInput(task, launcher, text, agent, decision)
		input.Base = base
		key := launchReceiptInput{task, input}
		if err := refuseBeforeSession(cfg, launcher, "task-launch", agent != nil, key); err != nil {
			return fail(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctx, session, _, finishOperation, err := openRemoteOperation(ctx, cfg)
	if err != nil {
		return fail(err)
	}
	defer finishOperation()
	card, err := session.Project.Show(ctx, task)
	if err != nil {
		return fail(err)
	}
	if implicit {
		return runImplicitNativeResume(ctx, session, card, launcher, text, timeout)
	}
	return runRemoteResumeLaunch(ctx, session, card, agent, launcher, text, decision, base, nil)
}

func takeoverInput(task, launcher, text string, agent *string, decision string) remoteLaunchInput {
	input := remoteLaunchInput{Launcher: launcher, TaskID: task, Message: text, Decision: decision, Takeover: true, Native: agent == nil}
	if agent != nil {
		input.Agent = *agent
	}
	return input
}

func runRemoteResumeLaunch(ctx context.Context, session *remote.Session, card api.Task, agent *string, launcher, text, decision, base string, journal *remote.ActionJournal) int {
	if !resumeAllows(clientresume.Decision{Specified: strings.TrimSpace(decision) != ""}) {
		return fail(launchError("remote.takeover_decision_required"))
	}
	if board.TaskGroupFrom(card.Text) != "" || board.MetadataFrom(card.Text, "DISPATCH_ID") != "" {
		return fail(launchError("retirement.closed"))
	}
	input := takeoverInput(card.TaskID, launcher, text, agent, decision)
	input.Base = base
	if journal != nil {
		state := nativeResumeIntent{Input: input}
		if err := saveResumeStep(journal, clientresume.Freeze{
			SameTask: input.TaskID == card.TaskID, SameDecision: input.Decision == "native-resume:"+journal.Value.ExecutionID,
			Native: input.Native, Confirmed: input.Takeover && journal.Value.ExecutionID != "",
		}, &state); err != nil {
			return fail(err)
		}
	}
	return executeRemoteResume(session, input, journal)
}

func executeRemoteResume(reader receiptReader, input remoteLaunchInput, journal *remote.ActionJournal) int {
	input.SessionChecked = true
	interrupt := installLaunchInterrupt()
	defer interrupt.close()
	input.Interrupt = interrupt
	result, err := launchRemote(input)
	for _, warning := range result.Warnings {
		command.Notify("launch_warning", warning)
	}
	if err != nil {
		interrupt.finish()
		return exitLaunch(err)
	}

	interrupt.passDelivery()
	if result.Superseded {
		interrupt.finish()
		return supersededExit("resume", result.TaskID, result.Plan, result.Outcome)
	}
	interrupt.finish()
	if journal != nil {
		state, err := completedResumeChild(reader, &journal.Value, input, result)
		if err != nil {
			return fail(err)
		}
		state.CompletedExecution = result.executionID
		if err := saveResumeStep(journal, clientresume.Finish{SameInput: true, ChildMatches: result.TaskID == state.Input.TaskID, ExecutionKnown: result.executionID != "", RoundReady: true}, &state); err != nil {
			return fail(err)
		}
	}
	return startedExit("resume", board.Entry{TaskID: result.TaskID, Kind: result.Size}, result.Tier, result.Agent, result.Plan, result.Outcome)
}

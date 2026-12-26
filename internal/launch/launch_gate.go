package launch

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
)

func launchWouldStart(existing *remote.LocalAction, retryFailed bool) bool {
	var phase string
	if existing != nil {
		phase = existing.Phase
	}
	return resumeAllows(clientresume.BeginLaunch{Absent: existing == nil, Prepared: phase == "prepared", Ready: phase == "session-ready", Failed: phase == "failed", Retry: retryFailed})
}

func nativeResumeWouldStart(existing, child *remote.LocalAction, canContinue bool, execution string) bool {
	var event clientresume.Event = clientresume.PreparedLaunch{Continuing: canContinue}
	if existing != nil {
		var saved nativeResumeIntent
		if len(existing.Result) != 0 && json.Unmarshal(existing.Result, &saved) != nil {
			return true
		}
		switch existing.Phase {
		case "pending":
			event = clientresume.PendingLaunch{Handed: !launchWouldStart(child, false), Continuing: canContinue, RetryChild: launchWouldStart(child, !saved.Input.Native)}
		case "complete":
			event = clientresume.CompletedLaunch{Continuing: canContinue, SameExecution: saved.CompletedExecution != "" && saved.CompletedExecution == execution}
		}
	}
	_, ok := resumeStep(existing, event)
	return ok
}

func gateLaunch(cfg *config.Config, launcher string, starts bool) error {
	if !starts {
		return nil
	}
	return refuseConfiguredLauncher(cfg, launcher)
}

func actionGate(cfg *config.Config, launcher string, retryFailed bool) remote.ActionGate {
	return func(existing *remote.LocalAction) error {
		return gateLaunch(cfg, launcher, launchWouldStart(existing, retryFailed))
	}
}

func beginGatedAction(service *remote.Session, cfg *config.Config, launcher, kind string, logical any, retryFailed bool) (*remote.ActionJournal, bool, error) {
	var current *remote.LocalAction
	if stored, found, err := service.PeekAction(kind, logical); err != nil {
		return nil, false, err
	} else if found {
		current = &stored
	}
	if err := gateLaunch(cfg, launcher, launchWouldStart(current, retryFailed)); err != nil {
		return nil, false, err
	}
	return service.BeginActionGated(kind, logical, retryFailed, actionGate(cfg, launcher, retryFailed))
}

type receiptReader interface {
	PeekAction(kind string, logical any) (remote.LocalAction, bool, error)
}

var lookupHost = func(ctx context.Context, cfg *config.Config) (receiptReader, bool, error) {
	host, nothing, err := remote.LookupHost(ctx, cfg)
	if host == nil {
		return nil, nothing, err
	}
	return host, nothing, err
}

func refuseBeforeSession(cfg *config.Config, launcher, kind string, retryFailed bool, logicals ...any) error {
	refusal := gateLaunch(cfg, launcher, true)
	if refusal == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteCall)
	defer cancel()
	host, nothing, err := lookupHost(ctx, cfg)
	if err != nil {
		return err
	}
	if nothing {
		return refusal
	}
	for _, logical := range logicals {
		existing, found, err := host.PeekAction(kind, logical)
		if err != nil {
			return err
		}
		if found && !launchWouldStart(&existing, retryFailed) {
			return nil
		}
	}
	return refusal
}

func bindLaunchPromptReceipt(plan *LaunchPlan, journal *remote.ActionJournal) {
	plan.beforePrompt = func() error {
		journal.Value.Phase = "prompt-attempted"
		return journal.Save()
	}
	retryUnsent := plan.renameMovesPrompt()
	plan.judge = func() launchVerdict {
		if retryUnsent && journal.Value.Phase == "launching" {
			return verdictCleanup
		}
		return verdictKeep
	}
}

func recordLaunchPromptFailure(plan LaunchPlan, journal *remote.ActionJournal, err error) (handedOff bool, result error) {
	f := asLaunchFailure(err)
	if plan.renameMovesPrompt() && journal.Value.Phase == "launching" && !f.DeliveryUnknown &&
		f.Verdict == verdictCleanup && f.Outcome.Pane != "" && f.CloseError == "" {
		journal.Value.Phase, journal.Value.TaskFile = "failed", ""
		if saveErr := journal.Save(); saveErr == nil {
			return false, err
		} else {
			err = errors.Join(err, saveErr)
		}
	}
	return true, errors.Join(err, launchError("remote.launch_reconciliation_required", journal.Path))
}

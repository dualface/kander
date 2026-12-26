package launch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	receipt "github.com/dualface/kander/v2/internal/statemachine/clientlaunchreceipt"
	"github.com/dualface/kander/v2/internal/terminal"
)

type taskLaunchReceipt struct {
	TaskID, Size, Tier, Agent, Launcher, Container, Pane string
	Target                                               terminal.Target
	SessionMarked                                        bool
}

func parseTaskLaunchReceipt(taskID string, raw json.RawMessage) (taskLaunchReceipt, string, error) {
	var saved taskLaunchReceipt
	if err := json.Unmarshal(raw, &saved); err != nil {
		return taskLaunchReceipt{}, "", err
	}
	if saved.TaskID != taskID || saved.Agent == "" || saved.Launcher == "" {
		return taskLaunchReceipt{}, "", errors.New("invalid launch receipt")
	}
	tier := saved.Tier
	if tier == "" && saved.Size != "" {
		tier = config.LegacyExecutionTierForSize(saved.Size)
	}
	return saved, tier, nil
}

func completedRemoteLaunch(journal *remote.ActionJournal) (StartResult, error) {
	saved, tier, err := parseTaskLaunchReceipt(journal.Value.TaskID, journal.Value.Result)
	if err != nil {
		var syntax *json.SyntaxError
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &syntax) || errors.As(err, &typeErr) {
			return StartResult{}, err
		}
		return StartResult{}, launchError("remote.launch_reconciliation_required", journal.Path)
	}
	return StartResult{executionID: journal.Value.ExecutionID, TaskID: saved.TaskID, Size: saved.Size, Tier: tier, Agent: saved.Agent, Plan: LaunchPlan{Launcher: saved.Launcher, Target: saved.Target}, Outcome: LaunchOutcome{Container: saved.Container, Pane: saved.Pane, SessionMarked: saved.SessionMarked, Replayed: true}}, nil
}

func recoverRemoteLaunch(ctx context.Context, service *remote.Session, journal *remote.ActionJournal) error {
	value := &journal.Value
	if value.ClaimInput == nil {
		return launchError("remote.launch_reconciliation_required", journal.Path)
	}
	if len(value.Result) != 0 {
		if _, err := completedRemoteLaunch(journal); value.AgentCommand != remote.AgentCommandSent || err != nil {
			return recoverAbandonment(ctx, service, journal)
		}
	}
	stopped, err := restartLaunchDecision(journal)
	if err != nil {
		return err
	}
	var disposition receipt.Event = receipt.Unresolve{}
	if stopped {
		disposition = receipt.AutoFail{}
	}
	settled, err := nextLaunchReceipt(journal, disposition)
	if err != nil {
		return err
	}
	grant, err := replayLaunchGrant(ctx, service, journal)
	if err != nil {
		return joinDescribedFailure(err, launchError("remote.launch_reconciliation_required", journal.Path))
	}
	current, err := service.Project.Show(ctx, value.TaskID)
	if err != nil {
		return err
	}
	if current.Claim == nil || current.Claim.ExecutionID != value.ExecutionID || current.Claim.Generation != grant.Claim.Generation || !api.ClaimStands(current.Claim.Status) {
		return launchError("remote.launch_reconciliation_required", journal.Path)
	}
	credential := remote.Credential{ServerURL: service.ServerURL, ClientID: service.Client.ClientID(), ProjectID: service.Info.ID, TaskID: current.TaskID, ExecutionID: value.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, RenewInterval: grant.RenewInterval, TTL: grant.TTL, Session: cmp.Or(board.MetadataFrom(current.Text, board.FieldSession), value.Session), Window: cmp.Or(board.MetadataFrom(current.Text, board.FieldWindow), value.Window), RenewedAt: time.Now().UTC(), CodeMode: value.CodeMode}
	if err := service.SaveCredential(credential); err != nil {
		return err
	}
	if stopped {
		if err := commitAbandonment(ctx, service, credential, value.Takeover, journal, settled, ""); err != nil {
			return err
		}
		return launchError("remote.launch_no_executor_reconciled", journal.Path)
	}
	_ = startRemoteWorker(service.Home)
	value.Phase = settled.Phase
	if err := journal.SaveDurable(); err != nil {
		return err
	}
	return &UnresolvedError{TaskID: current.TaskID, Window: credential.Window, Reason: fmt.Sprintf("%s (%s)", t("remote.launch_reconciliation_required", journal.Path), value.ExecutionID), Command: "kander"}
}

var saveClaimJournal = (*remote.ActionJournal).SaveDurable

func joinDescribedFailure(cause, extra error) error {
	joined := errors.Join(cause, extra)
	code, causeMsg := command.Describe(cause)
	_, extraMsg := command.Describe(extra)
	status := 0
	var failure *command.Failure
	var usage *command.UsageError
	switch {
	case errors.As(cause, &failure) && failure.Status != 0:
		status = failure.Status
	case errors.As(cause, &usage):
		status = 2
	}
	message := causeMsg
	if extraMsg != "" {
		if message != "" {
			message += "\n"
		}
		message += extraMsg
	}
	return &command.Failure{
		Code:    code,
		Status:  status,
		Message: message,
		Err:     joined,
	}
}

func failClaimJournal(journal *remote.ActionJournal, cause error) error {
	previousPhase := journal.Value.Phase
	journal.Value.Phase = "failed"
	if saveErr := saveClaimJournal(journal); saveErr != nil {
		journal.Value.Phase = previousPhase
		return joinDescribedFailure(cause, saveErr)
	}
	return cause
}

func claimJournaled(ctx context.Context, service *remote.Session, journal *remote.ActionJournal, refreshed func() error) (api.ClaimGrant, error) {
	value := &journal.Value
	grant, err := service.Project.Claim(ctx, value.ClaimKey, value.TaskID, *value.ClaimInput)
	if !api.IsCode(err, api.CodePolicyRevisionStale) {
		return grant, err
	}
	if refreshed == nil && value.ClaimInput != nil && value.ClaimInput.PrerequisiteCheck != nil {
		return grant, failClaimJournal(journal, err)
	}
	if err := service.RefreshPolicy(ctx); err != nil {
		return grant, failClaimJournal(journal, err)
	}
	if refreshed != nil {
		if err := refreshed(); err != nil {
			return grant, failClaimJournal(journal, err)
		}
	}
	value.ClaimInput.PolicyRevision, value.ClaimInput.BranchMode = service.PolicyRevision(), service.BranchMode()
	if err := journal.Save(); err != nil {
		return grant, err
	}
	grant, err = service.Project.Claim(ctx, value.ClaimKey, value.TaskID, *value.ClaimInput)
	return grant, service.StillStale(ctx, err)
}

func freezeRemoteLaunch(journal *remote.ActionJournal, task string, input api.ClaimRequest, proof *client.Claim, takeover bool, taskFile string) error {
	next, err := nextLaunchReceipt(journal, receipt.ClaimPending{})
	if err != nil {
		return err
	}
	next.ClaimKey = client.NewKey()
	next.ClaimInput, next.PreviousProof = &input, proof
	next.TaskID, next.Takeover, next.TaskFile = task, takeover, taskFile
	if input.Start != nil {
		next.Session = input.Start.Session
		if input.Start.Window != "" {
			state, ok := receipt.Step(next.LaunchReceipt(), receipt.RecordWindow{}, receipt.Params{})
			if !ok {
				return launchError("remote.launch_reconciliation_required", journal.Path)
			}
			next = next.WithLaunchReceipt(state)
			next.Window = input.Start.Window
		}
	}
	journal.Value = next
	return journal.SaveDurable()
}

var abandonUnlaunchedGenerationFn = abandonUnlaunchedGeneration

func abandonUnlaunchedGeneration(ctx context.Context, service *remote.Session, credential remote.Credential, takeover bool, journal *remote.ActionJournal, reason string) error {
	failed, err := nextLaunchReceipt(journal, receipt.Fail{})
	if err != nil {
		return err
	}
	return commitAbandonment(ctx, service, credential, takeover, journal, failed, reason)
}

func replayLaunchGrant(ctx context.Context, service *remote.Session, journal *remote.ActionJournal) (api.ClaimGrant, error) {
	value := &journal.Value
	if !value.Takeover {
		return claimJournaled(ctx, service, journal, nil)
	}
	if value.PreviousProof != nil {
		return service.Project.Handoff(ctx, value.ClaimKey, value.TaskID, *value.ClaimInput, *value.PreviousProof)
	}
	return service.Project.Takeover(ctx, value.ClaimKey, value.TaskID, *value.ClaimInput)
}

func journalAgentSession(journal *remote.ActionJournal, l sessionLaunch, cfg *config.Config) (AgentSession, error) {
	return journalSessionAllocation(journal, l, cfg, false)
}

func journalDeferredAgentSession(journal *remote.ActionJournal, l sessionLaunch, cfg *config.Config) (AgentSession, error) {
	return journalSessionAllocation(journal, l, cfg, true)
}

func journalSessionAllocation(journal *remote.ActionJournal, l sessionLaunch, cfg *config.Config, deferred bool) (AgentSession, error) {
	agent := l.agentName()
	if journal == nil {
		return newAgentSessionWithContext(l, cfg)
	}
	reuse := receipt.ReuseSession
	var readyEvent receipt.Event = receipt.ReadyAllocate{}
	if deferred {
		reuse = receipt.ReuseDeferred
		readyEvent = receipt.ReadyDeferred{}
	}
	if reuse(launchSnapshot(journal.Value), receipt.Params{}) {
		name, reference, _ := strings.Cut(journal.Value.Session, " ")
		if name != agent || reference != "" && !config.ValidSessionReference(reference) {
			return AgentSession{}, launchError("remote.launch_reconciliation_required", journal.Path)
		}
		return AgentSession{Agent: name, Reference: reference}, nil
	}
	checkAllocator := func() error {
		provider, err := sessionProviderOf(cfg, agent)
		if err != nil {
			return err
		}
		def := config.AgentFor(agent)
		l.AgentName = agent
		l.AgentDef = def
		l.Definition = &def.Session
		return requireSessionAllocator(provider, l)
	}
	if deferred {
		allocating, err := nextLaunchReceipt(journal, receipt.BeginDeferred{})
		if err != nil {
			return AgentSession{}, err
		}
		if err := checkAllocator(); err != nil {
			return AgentSession{}, err
		}
		journal.Value = allocating
		if err := journal.Save(); err != nil {
			return AgentSession{}, err
		}
	} else {
		if err := checkAllocator(); err != nil {
			return AgentSession{}, err
		}
		if err := saveLaunchTransition(journal, receipt.BeginAllocate{}, false); err != nil {
			return AgentSession{}, err
		}
	}
	session, err := newAgentSessionWithContext(l, cfg)
	if err != nil {
		return session, err
	}
	next, err := nextLaunchReceipt(journal, readyEvent)
	if err != nil {
		return session, err
	}
	next.Session = session.Render()
	journal.Value = next
	return session, journal.Save()
}

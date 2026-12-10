package launch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

func recoverRemoteLaunch(ctx context.Context, service *remote.Session, journal *remote.ActionJournal) error {
	value := &journal.Value
	if value.ClaimInput == nil {
		return launchError("remote.launch_reconciliation_required", journal.Path)
	}
	var grant api.ClaimGrant
	var err error
	if value.Takeover {
		if value.PreviousProof != nil {
			grant, err = service.Project.Handoff(ctx, value.ClaimKey, value.TaskID, *value.ClaimInput, *value.PreviousProof)
		} else {
			grant, err = service.Project.Takeover(ctx, value.ClaimKey, value.TaskID, *value.ClaimInput)
		}
	} else {
		grant, err = claimJournaled(ctx, service, journal, nil)
	}
	if err != nil {
		return errors.Join(err, launchError("remote.launch_reconciliation_required", journal.Path))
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
	if value.Phase == "claim-pending" && (value.AgentCommand == "" || value.AgentCommand == remote.AgentCommandPending) {
		if err := abandonUnlaunchedGeneration(ctx, service, credential, value.Takeover, journal, ""); err != nil {
			return err
		}
		return launchError("remote.launch_no_executor_reconciled", journal.Path)
	}
	_ = startRemoteWorker(service.Home)
	value.Phase = "unresolved"
	if err := journal.Save(); err != nil {
		return err
	}
	return &UnresolvedError{TaskID: current.TaskID, Window: credential.Window, Reason: fmt.Sprintf("%s (%s)", t("remote.launch_reconciliation_required", journal.Path), value.ExecutionID), Command: "kander"}
}

// claimJournaled sends the claim the journal froze, with its key. When the
// server refuses its policy revision as stale, the policy is read again, the
// journal takes the new revision and branch mode in one atomic save, and the
// claim is sent once more with the same key: a stale refusal writes no
// receipt, and the revision is not part of the claim identity. refreshed
// runs after the refresh and before the journal save.
func claimJournaled(ctx context.Context, service *remote.Session, journal *remote.ActionJournal, refreshed func() error) (api.ClaimGrant, error) {
	value := &journal.Value
	grant, err := service.Project.Claim(ctx, value.ClaimKey, value.TaskID, *value.ClaimInput)
	if !api.IsCode(err, api.CodePolicyRevisionStale) {
		return grant, err
	}
	if err := service.RefreshPolicy(ctx); err != nil {
		return grant, err
	}
	if refreshed != nil {
		if err := refreshed(); err != nil {
			return grant, err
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
	journal.Value.ClaimKey = client.NewKey()
	journal.Value.ClaimInput, journal.Value.PreviousProof = &input, proof
	journal.Value.TaskID, journal.Value.Takeover, journal.Value.TaskFile = task, takeover, taskFile
	if input.Start != nil {
		journal.Value.Session, journal.Value.Window = input.Start.Session, input.Start.Window
	}
	journal.Value.Phase = "claim-pending"
	// Frozen before the claim: until the launch records that it sent the agent
	// command, the receipt proves the command was never sent.
	journal.Value.AgentCommand = remote.AgentCommandPending
	return journal.Save()
}

// abandonUnlaunchedGeneration is used only after the launcher proves that no
// executor was delivered and cleanup succeeded. Takeovers never restore an old
// card snapshot; they audit-release the failed new generation instead.
var abandonUnlaunchedGenerationFn = abandonUnlaunchedGeneration

func abandonUnlaunchedGeneration(ctx context.Context, service *remote.Session, credential remote.Credential, takeover bool, journal *remote.ActionJournal, reason string) error {
	var err error
	if takeover {
		state, readErr := service.Project.ExecutionState(ctx, credential.TaskID, *credential.Claim())
		if readErr != nil {
			return readErr
		}
		presence := api.AgentObservation{Status: "stopped"}
		_, err = service.Project.Execution(ctx, client.NewKey(), credential.TaskID, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Presence: &presence, Decision: "launcher proved no executor delivery: " + journal.Value.ExecutionID}, *credential.Claim())
	} else {
		_, err = service.Project.Execution(ctx, client.NewKey(), credential.TaskID, api.ExecutionUpdate{Action: api.ExecutionRollback, Reason: reason}, *credential.Claim())
	}
	if err != nil {
		return err
	}
	if err := remote.RemoveCredential(service.Home, credential); err != nil {
		return err
	}
	journal.Value.Phase = "failed"
	return journal.Save()
}

// journalAgentSession reserves session allocation too: custom allocation
// commands are external effects before the terminal launch itself.
func journalAgentSession(journal *remote.ActionJournal, l sessionLaunch, cfg *config.Config) (AgentSession, error) {
	agent := l.agentName()
	if journal == nil {
		return newAgentSessionWithContext(l, cfg)
	}
	if journal.Value.Phase == "session-ready" {
		name, reference, _ := strings.Cut(journal.Value.Session, " ")
		if name != agent || reference != "" && !config.ValidSessionReference(reference) {
			return AgentSession{}, launchError("remote.launch_reconciliation_required", journal.Path)
		}
		return AgentSession{Agent: name, Reference: reference}, nil
	}
	provider, err := sessionProviderOf(cfg, agent)
	if err != nil {
		return AgentSession{}, err
	}
	def := config.AgentFor(agent)
	l.AgentName = agent
	l.AgentDef = def
	l.Definition = &def.Session
	if err := requireSessionAllocator(provider, l); err != nil {
		return AgentSession{}, err
	}
	journal.Value.Phase = "allocating-session"
	if err := journal.Save(); err != nil {
		return AgentSession{}, err
	}
	session, err := newAgentSessionWithContext(l, cfg)
	if err != nil {
		return session, err
	}
	journal.Value.Session, journal.Value.Phase = session.Render(), "session-ready"
	return session, journal.Save()
}

// journalDeferredAgentSession runs post-claim session allocation once the final
// launch directory (generation worktree) exists. It persists progress in
// AllocationState without overwriting Phase ("claim-pending"), so an interrupt
// before launchAgent sends the command still proves no executor started and
// rolls back the claim while preventing blind replay of the external allocator.
func journalDeferredAgentSession(journal *remote.ActionJournal, l sessionLaunch, cfg *config.Config) (AgentSession, error) {
	agent := l.agentName()
	if journal == nil {
		return newAgentSessionWithContext(l, cfg)
	}
	if journal.Value.AllocationState == remote.AllocationReady {
		name, reference, _ := strings.Cut(journal.Value.Session, " ")
		if name != agent || reference != "" && !config.ValidSessionReference(reference) {
			return AgentSession{}, launchError("remote.launch_reconciliation_required", journal.Path)
		}
		return AgentSession{Agent: name, Reference: reference}, nil
	}
	if journal.Value.AllocationState == remote.AllocationPending {
		return AgentSession{}, launchError("remote.launch_reconciliation_required", journal.Path)
	}
	provider, err := sessionProviderOf(cfg, agent)
	if err != nil {
		return AgentSession{}, err
	}
	def := config.AgentFor(agent)
	l.AgentName = agent
	l.AgentDef = def
	l.Definition = &def.Session
	if err := requireSessionAllocator(provider, l); err != nil {
		return AgentSession{}, err
	}
	journal.Value.AllocationState = remote.AllocationPending
	if err := journal.Save(); err != nil {
		return AgentSession{}, err
	}
	session, err := newAgentSessionWithContext(l, cfg)
	if err != nil {
		return session, err
	}
	journal.Value.Session, journal.Value.AllocationState = session.Render(), remote.AllocationReady
	return session, journal.Save()
}

package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/statemachine/integrationaction"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

var errTargetMoved = errors.New("integration target moved during preparation")

const (
	retireTargetMoved   = "target_moved"
	retireClaimEnded    = "claim_ended"
	retireIdentity      = "identity_changed"
	retireScope         = "scope_invalid"
	retireAutoMergeLost = "auto_merge_lost"
)

func (s *Session) prepareIntegration(ctx context.Context, dir string, journal *ActionJournal, options IntegrationOptions, actor Credential, carried *api.IntegrationRequest) (request api.IntegrationRequest, adopted bool, err error) {
	request = api.IntegrationRequest{Purpose: options.Purpose, TargetRef: options.TargetRef, Commit: options.Commit, GroupID: options.GroupID, ExecutionID: NewExecutionID(), ActorExecutionID: actor.ExecutionID, Decision: options.Decision}
	defer func() {
		if err == nil || errors.Is(err, errSimulatedAutoMergeRefCrash) {
			return
		}
		registered, checkErr := s.hasPendingAutoMerge(journal, request.ExecutionID)
		if checkErr != nil {
			err = errors.Join(err, checkErr)
			return
		}
		if !registered && !request.ViaAutoMerge {
			return
		}
		if dropped := dropAutoMergeRef(ctx, dir, request.ExecutionID); dropped != nil {
			err = errors.Join(err, dropped)
			return
		}
		if registered {
			if cleared := s.unregisterPendingAutoMerge(journal, request.ExecutionID); cleared != nil {
				err = errors.Join(err, cleared)
			}
		}
	}()
	members, err := s.integrationMembers(ctx, options)
	if err != nil {
		return request, false, err
	}
	request.Members = members
	if _, err := gitCommand(ctx, dir, "cat-file", "-e", options.Commit+"^{commit}"); err != nil {
		if err := s.FetchCommit(ctx, dir, options.Commit); err != nil {
			return request, false, err
		}
	}
	for _, member := range members {
		if member.DeliveryCommit != "" {
			if _, err := s.FetchDelivery(ctx, dir, member.TaskID, member.DeliveryCommit); err != nil {
				return request, false, err
			}
		}
	}
	target, err := s.integrationTarget(ctx, dir, options.TargetRef)
	if err != nil {
		return request, false, err
	}
	request.ExpectedTarget, request.BaseCommit = target, target
	if options.Purpose == "initialize" {
		request.BaseCommit = options.Commit
		if target != "" && target != options.Commit {
			return request, false, integrationFailure("remote.git_ref_conflict")
		}
	}
	if request.BaseCommit == "" {
		return request, false, integrationFailure("remote.integration_input_required")
	}
	adopted, err = s.integrationContainment(ctx, dir, journal, options, &request, carried)
	if err != nil {
		return request, false, err
	}
	request.Edges = request.ContainmentEdges()
	for _, member := range members {
		if member.DeliveryCommit != "" {
			edges, err := s.integrationMemberEdges(ctx, dir, request, member.DeliveryCommit)
			if err != nil {
				return request, false, err
			}
			request.Edges = append(request.Edges, edges...)
		}
	}
	if err := s.integrationEdges(ctx, dir, request); err != nil {
		return request, false, err
	}
	observation, err := s.Project.IntegrationObservation(ctx, api.IntegrationID(options.TargetRef))
	if err != nil {
		return request, false, err
	}
	current, err := s.integrationTarget(ctx, dir, options.TargetRef)
	if err != nil {
		return request, false, err
	}
	if current != target {
		return request, false, errTargetMoved
	}
	request.ObservationTicket = observation.Ticket
	if observation.Integration != nil {
		request.ExpectedGeneration, request.ExpectedRevision = observation.Integration.Generation, observation.Integration.Revision
	}
	if actor.SharedWorktreeID != "" {
		if err := s.tail.signIntegration(ctx, dir, &request); err != nil {
			return request, false, err
		}
	}
	return request, adopted, nil
}

func (s *Session) integrationScopeCurrent(ctx context.Context, input api.IntegrationRequest) (bool, error) {
	if input.GroupID != "" && len(input.Members) > api.RosterPartLimit {
		return s.rosterVersionsCurrent(ctx, input, false)
	}
	for _, member := range input.Members {
		if input.Purpose != "deliver" && member.DeliveryCommit == "" {
			continue
		}
		current, err := s.Project.Show(ctx, member.TaskID)
		if err != nil {
			return false, err
		}
		generation := uint64(0)
		if current.Claim != nil {
			generation = current.Claim.Generation
		}
		if current.Revision != member.Revision || generation != member.Generation {
			return false, nil
		}
	}
	return true, nil
}

func (s *Session) Integrate(ctx context.Context, dir string, options IntegrationOptions) (api.Integration, error) {
	if err := validateIntegrationOptions(options); err != nil {
		return api.Integration{}, err
	}
	options.Contributors = slices.Sorted(slices.Values(options.Contributors))
	journal, fresh, err := s.BeginAction("integration", options.OperationID)
	if err != nil {
		return api.Integration{}, err
	}
	defer journal.Close()
	state := integrationOperation{Schema: 1, Options: options}
	var tracker integrationClientTracker
	decodedOk := true
	if !fresh {
		decodedOk = json.Unmarshal(journal.Value.Result, &state) == nil
	}
	journalSt, _ := s.evalGuard(integrationclientguards.ResumeJournalGuard{
		Fresh:       fresh,
		DecodedOk:   decodedOk,
		SchemaOne:   state.Schema == 1,
		SameOptions: decodedOk && sameIntegrationOptions(state.Options, options),
		HasResult:   decodedOk && state.Result != nil,
	})
	switch journalSt.Journal {
	case integrationclientguards.JournalRouteRejectChanged:
		return api.Integration{}, integrationFailure("remote.integration_operation_changed")
	case integrationclientguards.JournalRouteReturnResult:

		_, _ = s.stepIntegrationClient(&state, &tracker, integrationclient.NewInvocation{}, nil)
		err := s.dropAutoMerges(ctx, dir, journal, &state)
		if err == nil {
			_, _ = s.stepIntegrationClient(&state, &tracker, integrationclient.CleanupDone{}, func() {
				tracker.cleaned = true
			})
		}
		return *state.Result, err
	case integrationclientguards.JournalRouteResumePending:
		_, _ = s.stepIntegrationClient(&state, &tracker, integrationclient.NewInvocation{}, nil)
		if err := s.cleanupPendingAutoMerges(ctx, dir, journal, &state); err != nil {
			return api.Integration{}, err
		}
	}
	if err := storeIntegrationOperation(journal, &state); err != nil {
		return api.Integration{}, err
	}

	for _, attempt := range slices.Backward(state.Attempts) {
		previous, err := s.Project.IntegrationExecution(ctx, api.IntegrationID(options.TargetRef), attempt.Request.ExecutionID)
		if err == nil && previous.Phase == "integrated" {
			return s.finishIntegration(ctx, dir, journal, &state, &tracker, previous, true)
		}
		if err != nil && !api.IsCode(err, api.CodeNotFound) {
			return api.Integration{}, err
		}
	}
	actor, err := s.integrationRole(options)
	if err != nil {
		return api.Integration{}, err
	}
	if state.Actor != "" && state.Actor != actor.ExecutionID {
		return api.Integration{}, integrationFailure("remote.integration_members_changed")
	}
	state.Actor = actor.ExecutionID
	facts, boot, err := integrationProcess(ctx)
	if err != nil {
		return api.Integration{}, err
	}
	for !integrationclient.PassesExhausted(projectIntegrationClientState(&state, &tracker), integrationClientParams) {
		var attempt *integrationAttempt
		if len(state.Attempts) > 0 {
			attempt = state.Attempts[len(state.Attempts)-1]
		}
		curClient := projectIntegrationClientState(&state, &tracker)
		if curClient.Attempt == integrationclient.AttemptPhaseNone ||
			curClient.Attempt == integrationclient.AttemptPhaseRetired ||
			curClient.Attempt == integrationclient.AttemptPhaseFailed {
			if !integrationclient.CanNewAttempt(curClient, integrationClientParams) {
				return api.Integration{}, s.transportFailure("integration_recovery_required")
			}
			var carried *api.IntegrationRequest
			if integrationclient.HasCarriedMerge(curClient, integrationClientParams) {
				carried = carriedAutoMerge(&state)
			}
			request, adopted, err := s.prepareIntegration(ctx, dir, journal, options, actor, carried)
			if errors.Is(err, errTargetMoved) {
				if carried != nil {
					if err := dropAutoMerge(ctx, dir, *carried); err != nil {
						return api.Integration{}, err
					}
				}
				if _, ok := s.stepIntegrationClient(&state, &tracker, integrationclient.PrepTargetMoved{}, func() {
					tracker.passes++
					tracker.lastMoved = true
					tracker.carriedCleared = true
				}); !ok {
					return api.Integration{}, s.transportFailure("integration_recovery_required")
				}
				continue
			}
			if err != nil {
				return api.Integration{}, err
			}
			attempt = &integrationAttempt{Request: request, Key: client.NewKey(), Actions: map[string]*integrationActionCall{}}
			if _, ok := s.stepIntegrationClient(&state, &tracker, integrationclient.Prepare{
				Contained:    request.AlreadyContained,
				AutoMerge:    request.ViaAutoMerge,
				AdoptCarried: adopted,
			}, func() {
				state.Attempts = append(state.Attempts, attempt)
				tracker.carriedCleared = false
				tracker.lastMoved = false
				tracker.serverPushing = false
			}); !ok {
				if dropAutoMergeRef(ctx, dir, request.ExecutionID) == nil {
					_ = s.unregisterPendingAutoMerge(journal, request.ExecutionID)
				}
				return api.Integration{}, s.transportFailure("integration_recovery_required")
			}
			if err := storeIntegrationOperation(journal, &state); err != nil {
				return api.Integration{}, err
			}

			if err := s.unregisterPendingAutoMerge(journal, request.ExecutionID); err != nil {
				return api.Integration{}, err
			}

			if carried != nil {
				if err := dropAutoMerge(ctx, dir, *carried); err != nil {
					return api.Integration{}, err
				}
			}
		}
		knownClaim := attempt.Claimed
		grant, err := s.Project.ClaimIntegration(ctx, attempt.Key, attempt.Request, *actor.Claim())
		if api.IsCode(err, api.CodeRosterObservationExpired) && !tracker.refreshed {
			ok, refreshErr := s.refreshRosterObservation(ctx, dir, attempt)
			if refreshErr != nil {
				return api.Integration{}, refreshErr
			}
			if _, accepted := s.stepIntegrationClient(&state, &tracker, integrationclient.ClaimRefresh{Ok: ok}, func() {
				tracker.refreshed = true
				if !ok {
					attempt.Failed = true
					tracker.carriedCleared = false
					tracker.serverPushing = false
				}
			}); !accepted {
				return api.Integration{}, s.transportFailure("integration_recovery_required")
			}
			if saveErr := storeIntegrationOperation(journal, &state); saveErr != nil {
				return api.Integration{}, saveErr
			}
			if !ok {
				return api.Integration{}, err
			}
			grant, err = s.Project.ClaimIntegration(ctx, attempt.Key, attempt.Request, *actor.Claim())
		}
		if err != nil {
			if requestFailureKnown(err) {
				_, _ = s.stepIntegrationClient(&state, &tracker, integrationclient.Claim{Ok: false}, func() {
					attempt.Failed = true
					tracker.carriedCleared = false
					tracker.serverPushing = false
				})
				_ = storeIntegrationOperation(journal, &state)
			}
			return api.Integration{}, err
		}
		if !knownClaim {
			if _, ok := s.stepIntegrationClient(&state, &tracker, integrationclient.Claim{Ok: true}, func() {
				attempt.Claimed = true
			}); !ok {
				return api.Integration{}, s.transportFailure("integration_recovery_required")
			}
		}
		if err := storeIntegrationOperation(journal, &state); err != nil {
			return api.Integration{}, err
		}
		current, err := s.Project.Integration(ctx, grant.Integration.ID)
		if err != nil {
			return api.Integration{}, err
		}
		if current.Request.ExecutionID != attempt.Request.ExecutionID || current.Generation != grant.Integration.Generation {
			return api.Integration{}, integrationFailure("remote.integration_members_changed")
		}
		proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}
		releaseCall := attempt.Actions["release"]
		leaseSt, _ := s.evalGuard(integrationclientguards.ServerLeaseRoute{
			IsIntegrated:      current.Phase == "integrated",
			StatusReleased:    current.Status == api.ClaimReleased,
			StatusLost:        current.Status == api.ClaimLost,
			StatusStands:      api.ClaimStands(current.Status),
			HasReleaseCall:    releaseCall != nil,
			ReleaseCallFailed: releaseCall != nil && releaseCall.Failed,
		})
		switch leaseSt.Lease {
		case integrationclientguards.LeaseRouteFinishIntegrated:
			return s.finishIntegration(ctx, dir, journal, &state, &tracker, current, true)
		case integrationclientguards.LeaseRouteReplayReleaseThenRetire:
			if _, err := s.integrationActionCall(ctx, dir, journal, &state, &tracker, attempt, "release", proof); err != nil {
				return api.Integration{}, err
			}
			if err := s.retireIntegration(ctx, dir, journal, &state, &tracker, attempt, current, retireClaimEnded); err != nil {
				return api.Integration{}, err
			}
			continue
		case integrationclientguards.LeaseRouteRetireClaimEnded:
			if err := s.retireIntegration(ctx, dir, journal, &state, &tracker, attempt, current, retireClaimEnded); err != nil {
				return api.Integration{}, err
			}
			continue
		case integrationclientguards.LeaseRouteContinueActive:
			if current.Phase == "pushing" && projectIntegrationClientState(&state, &tracker).Attempt == integrationclient.AttemptPhaseClaimed {
				if _, ok := s.stepIntegrationClient(&state, &tracker, integrationclient.EnterPushing{}, func() {
					tracker.serverPushing = true
				}); !ok {
					return api.Integration{}, s.transportFailure("integration_recovery_required")
				}
			}
		default:
			return api.Integration{}, s.transportFailure("integration_recovery_required")
		}
		credential, found, err := s.credentialFor(current.ID, attempt.Request.ExecutionID)
		if err != nil {
			return api.Integration{}, err
		}
		valid, err := s.integrationScopeCurrent(ctx, attempt.Request)
		if err != nil {
			return api.Integration{}, err
		}
		head, err := s.integrationTarget(ctx, dir, options.TargetRef)
		if err != nil {
			return api.Integration{}, err
		}
		moved := head != attempt.Request.ExpectedTarget
		credOk := found && !credential.Lost && credential.AgentPID == facts.PID && credential.AgentStart == facts.Start && credential.BootID == boot
		preSt, _ := s.evalGuard(integrationclientguards.PreGitRetire{
			KnownClaim: knownClaim,
			CredOk:     credOk,
			ScopeOk:    valid,
			IsReserved: current.Phase == "reserved",
			Moved:      moved,
		})
		retireReason := preSt.Retire
		if retireReason == integrationclientguards.RetireReasonNone && current.Phase == "pushing" && moved {
			contained, err := s.integrationContains(ctx, dir, attempt.Request.PushCommit(), head)
			if err != nil {
				return api.Integration{}, err
			}
			pushSt, _ := s.evalGuard(integrationclientguards.PushingMovedRetire{
				IsPushing: true,
				Moved:     true,
				Contained: contained,
			})
			retireReason = pushSt.Retire
		}
		if retireReason == integrationclientguards.RetireReasonNone && attempt.Request.ViaAutoMerge {
			kept, err := s.autoMergeKept(ctx, dir, attempt.Request, head)
			if err != nil {
				return api.Integration{}, err
			}
			amSt, _ := s.evalGuard(integrationclientguards.AutoMergeRetire{
				AutoMerge: true,
				Kept:      kept,
			})
			retireReason = amSt.Retire
		}
		if retireReason == integrationclientguards.RetireReasonNone {
			relSt, _ := s.evalGuard(integrationclientguards.PendingReleaseRetire{
				Releasing: projectIntegrationClientState(&state, &tracker).Releasing,
			})
			retireReason = relSt.Retire
		}
		if reason := retireReasonString(retireReason); reason != "" {
			if err := s.rotateIntegration(ctx, dir, journal, &state, &tracker, attempt, current, proof, reason); err != nil {
				return api.Integration{}, err
			}
			continue
		}
		credential = Credential{ResourceKind: "integration", AuthorityExecutionID: actor.ExecutionID, ServerURL: s.ServerURL, ClientID: s.Client.ClientID(), ProjectID: s.Info.ID, TaskID: current.ID, ExecutionID: attempt.Request.ExecutionID, Generation: current.Generation, Token: grant.Token, RenewInterval: grant.RenewInterval, TTL: grant.TTL, RenewedAt: time.Now().UTC(), AgentPID: facts.PID, AgentStart: facts.Start, BootID: boot, Branch: options.TargetRef, BaseCommit: attempt.Request.BaseCommit}
		if err := s.SaveCredential(credential); err != nil {
			return api.Integration{}, err
		}
		starter := s.WorkerStarter
		if starter == nil {
			starter = EnsureWorker
		}
		if err := starter(s.Home); err != nil {
			return api.Integration{}, err
		}
		if err := s.publishIntegrationSource(ctx, dir, journal, &state, attempt, current, proof); err != nil {
			return api.Integration{}, err
		}
		if !attempt.Request.AlreadyContained {
			if current.Phase == "reserved" {
				pushing, err := s.integrationActionCall(ctx, dir, journal, &state, &tracker, attempt, "pushing", proof)
				if err != nil {

					moved, observeErr := s.integrationMoved(ctx, dir, attempt, err)
					if observeErr != nil || !moved {
						return api.Integration{}, errors.Join(err, observeErr)
					}
					if err := s.rotateIntegration(ctx, dir, journal, &state, &tracker, attempt, current, proof, retireTargetMoved); err != nil {
						return api.Integration{}, err
					}
					continue
				}
				current = pushing
			}
			if _, err := s.Project.RenewIntegration(ctx, current.ID, proof); err != nil {
				return api.Integration{}, err
			}
			head, err = s.integrationTarget(ctx, dir, options.TargetRef)
			if err != nil {
				return api.Integration{}, err
			}
			contains, err := s.integrationContains(ctx, dir, attempt.Request.PushCommit(), head)
			if err != nil {
				return api.Integration{}, err
			}
			prePushSt, _ := s.evalGuard(integrationclientguards.PrePushCheck{
				Contains:       contains,
				HeadAtExpected: head == attempt.Request.ExpectedTarget,
			})
			switch prePushSt.PushAction {
			case integrationclientguards.PushPlanRotateMoved:
				if err := s.rotateIntegration(ctx, dir, journal, &state, &tracker, attempt, current, proof, retireTargetMoved); err != nil {
					return api.Integration{}, err
				}
				continue
			case integrationclientguards.PushPlanProceedPush:
				attempt.PushAttempts++
				if err := storeIntegrationOperation(journal, &state); err != nil {
					return api.Integration{}, err
				}
				if _, err := s.Project.RenewIntegration(ctx, current.ID, proof); err != nil {
					return api.Integration{}, err
				}
				pushErr := s.transport().UpdateRef(ctx, dir, options.TargetRef, attempt.Request.PushCommit(), attempt.Request.ExpectedTarget)
				after, observeErr := s.integrationTarget(ctx, dir, options.TargetRef)
				if observeErr != nil {
					return api.Integration{}, errors.Join(pushErr, observeErr)
				}
				contains, verifyErr := s.integrationContains(ctx, dir, attempt.Request.PushCommit(), after)
				postPushSt, _ := s.evalGuard(integrationclientguards.PostPushCheck{
					VerifyOk:       verifyErr == nil,
					Contains:       contains,
					HeadAtExpected: after == attempt.Request.ExpectedTarget,
				})
				switch postPushSt.PostPush {
				case integrationclientguards.PushResultConfirmedOnRemote:
				case integrationclientguards.PushResultRotateMoved:

					if err := s.rotateIntegration(ctx, dir, journal, &state, &tracker, attempt, current, proof, retireTargetMoved); err != nil {
						return api.Integration{}, err
					}
					continue
				default:
					return api.Integration{}, errors.Join(pushErr, verifyErr, s.transportFailure("integration_recovery_required"))
				}
			}
		}
		confirmed, err := s.integrationActionCall(ctx, dir, journal, &state, &tracker, attempt, "confirm", proof)
		if err != nil {
			return api.Integration{}, err
		}
		return s.finishIntegration(ctx, dir, journal, &state, &tracker, confirmed, false)
	}
	if integrationclient.ExhaustedByMove(projectIntegrationClientState(&state, &tracker), integrationClientParams) {
		return api.Integration{}, integrationFailure("remote.integration_target_moving")
	}
	return api.Integration{}, s.transportFailure("integration_recovery_required")
}

func (s *Session) integrationMoved(ctx context.Context, dir string, attempt *integrationAttempt, refusal error) (bool, error) {

	if _, ok := s.evalGuard(integrationclientguards.IntentRefusalMoved{
		KnownFailure: requestFailureKnown(refusal),
		TargetMoved:  true,
	}); !ok {
		return false, nil
	}
	head, err := s.integrationTarget(ctx, dir, attempt.Request.TargetRef)
	if err != nil {
		return false, err
	}
	_, moved := s.evalGuard(integrationclientguards.IntentRefusalMoved{
		KnownFailure: true,
		TargetMoved:  head != attempt.Request.ExpectedTarget,
	})
	return moved, nil
}

const confirmObservations = 3

type integrationActionCall struct {
	Key    string                 `json:"key"`
	Input  api.IntegrationCommand `json:"input"`
	Failed bool                   `json:"failed,omitzero"`
	Result *api.Integration       `json:"result,omitempty"`
}

type integrationAttempt struct {
	Request        api.IntegrationRequest            `json:"request"`
	Key            string                            `json:"key"`
	Claimed        bool                              `json:"claimed,omitzero"`
	Retired        bool                              `json:"retired,omitzero"`
	RetiredFor     string                            `json:"retired_for,omitzero"`
	Failed         bool                              `json:"failed,omitzero"`
	SourceAttempts int                               `json:"source_attempts,omitzero"`
	PushAttempts   int                               `json:"push_attempts,omitzero"`
	Actions        map[string]*integrationActionCall `json:"actions"`
}

type integrationOperation struct {
	Schema   int                   `json:"schema"`
	Options  IntegrationOptions    `json:"options"`
	Actor    string                `json:"actor,omitempty"`
	Attempts []*integrationAttempt `json:"attempts"`
	Result   *api.Integration      `json:"result,omitempty"`
}

func storeIntegrationOperation(journal *ActionJournal, value *integrationOperation) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	journal.Value.Result = data
	journal.Value.Phase = "pending"
	if value.Result != nil {
		journal.Value.Phase = "complete"
	}
	return journal.Save()
}

func sameIntegrationOptions(a, b IntegrationOptions) bool {
	first, _ := json.Marshal(a)
	second, _ := json.Marshal(b)
	return bytes.Equal(first, second)
}

func (s *Session) integrationActionCall(ctx context.Context, dir string, journal *ActionJournal, state *integrationOperation, tracker *integrationClientTracker, attempt *integrationAttempt, action string, proof client.Claim) (api.Integration, error) {
	kind, knownKind := integrationActionKind(action)
	if !knownKind {
		return api.Integration{}, s.transportFailure("integration_recovery_required")
	}
	id := api.IntegrationID(attempt.Request.TargetRef)
	var obsCount uint64
	actState := projectIntegrationActionState(tracker, attempt, action, kind, obsCount)
	if integrationaction.HasSavedResult(actState, integrationActionParams) {
		if _, ok := s.stepActionAndClient(state, tracker, attempt, action, kind, &obsCount, integrationaction.ReplaySucceeded{}, nil, nil); !ok {
			return api.Integration{}, s.transportFailure("integration_recovery_required")
		}
		return *attempt.Actions[action].Result, nil
	}
	if integrationaction.CanStage(actState, integrationActionParams) {
		observation, err := s.Project.IntegrationObservation(ctx, id)
		if err != nil {
			return api.Integration{}, err
		}
		execMatch := observation.Integration != nil && observation.Integration.Request.ExecutionID == attempt.Request.ExecutionID
		if !execMatch {
			if _, ok := s.stepActionAndClient(state, tracker, attempt, action, kind, &obsCount, integrationaction.StageCall{Kind: kind, ExecMatch: false}, nil, nil); !ok {
				return api.Integration{}, s.transportFailure("integration_recovery_required")
			}
			return api.Integration{}, s.transportFailure("integration_recovery_required")
		}
		head, err := s.integrationTarget(ctx, dir, attempt.Request.TargetRef)
		if err != nil {
			return api.Integration{}, err
		}
		input := api.IntegrationCommand{Action: action, ExpectedRevision: observation.Integration.Revision, ObservationTicket: observation.Ticket, ObservedTarget: head, ObservedAt: time.Now().UTC()}
		stageEv := integrationaction.StageCall{Kind: kind, ExecMatch: true}
		switch kind {
		case integrationaction.ActionKindConfirm:

			for {
				contains, err := s.integrationContains(ctx, dir, attempt.Request.ConfirmAncestor(), head)
				if err != nil {
					return api.Integration{}, err
				}
				var obsSt integrationclientguards.State
				var again string
				execMatch := true
				targetSame := false
				if !contains {

					obsSt, _ = s.evalGuard(integrationclientguards.ConfirmObserve{Contains: false})
				} else {
					observation, err = s.Project.IntegrationObservation(ctx, id)
					if err != nil {
						return api.Integration{}, err
					}
					again, err = s.integrationTarget(ctx, dir, attempt.Request.TargetRef)
					if err != nil {
						return api.Integration{}, err
					}
					execMatch = observation.Integration != nil && observation.Integration.Request.ExecutionID == attempt.Request.ExecutionID
					targetSame = again == head
					curAct := projectIntegrationActionState(tracker, attempt, action, kind, obsCount)
					lastTry := integrationaction.ObsBudgetExhausted(curAct, integrationActionParams)
					obsSt, _ = s.evalGuard(integrationclientguards.ConfirmObserve{
						Contains:   true,
						ExecMatch:  execMatch,
						TargetSame: targetSame,
						LastTry:    lastTry,
					})
				}
				switch obsSt.ObserveResult {
				case integrationclientguards.ObserveOutcomeConfirmed:
					stageEv = integrationaction.StageCall{Kind: kind, ExecMatch: execMatch, Contains: contains, TargetStable: targetSame}
					goto stageReady
				case integrationclientguards.ObserveOutcomeRetry:
					if _, ok := s.stepActionAndClient(state, tracker, attempt, action, kind, &obsCount, integrationaction.ObserveConfirmMove{Contains: contains, ExecMatch: execMatch}, nil, func(next integrationaction.State) {
						obsCount = next.ObsCount
					}); !ok {
						return api.Integration{}, s.transportFailure("integration_recovery_required")
					}
					head = again
				default:
					if _, ok := s.stepActionAndClient(state, tracker, attempt, action, kind, &obsCount, integrationaction.StageCall{Kind: kind, ExecMatch: execMatch, Contains: contains, TargetStable: targetSame}, nil, nil); !ok {
						return api.Integration{}, s.transportFailure("integration_recovery_required")
					}
					return api.Integration{}, s.transportFailure("integration_recovery_required")
				}
			}
		stageReady:
			input.ObservedTarget, input.ObservedAt = head, time.Now().UTC()
			input.ExpectedRevision, input.ObservationTicket = observation.Integration.Revision, observation.Ticket
			input.Edges = []api.IntegrationEdge{{Ancestor: attempt.Request.ConfirmAncestor(), Descendant: head}}
		case integrationaction.ActionKindRelease:
			input.Decision = state.Options.Decision + "; recover completed local invocation " + attempt.Request.ExecutionID
		}
		call := &integrationActionCall{Key: client.NewKey(), Input: input}
		var cliEv integrationclient.Event
		if kind == integrationaction.ActionKindRelease {
			cliEv = integrationclient.StartRelease{}
		}
		nextAct, ok := s.stepActionAndClient(state, tracker, attempt, action, kind, &obsCount, stageEv, cliEv, func(next integrationaction.State) {
			attempt.Actions[action] = call
			obsCount = next.ObsCount
		})
		if !ok {
			return api.Integration{}, s.transportFailure("integration_recovery_required")
		}
		if err := storeIntegrationOperation(journal, state); err != nil {
			return api.Integration{}, err
		}
		actState = nextAct
	}
	if !integrationaction.NeedsRpc(actState, integrationActionParams) {
		return api.Integration{}, s.transportFailure("integration_recovery_required")
	}
	call := attempt.Actions[action]
	value, err := s.Project.IntegrationAction(ctx, call.Key, id, call.Input, proof)
	if err != nil {
		if requestFailureKnown(err) {
			var cliEv integrationclient.Event
			if kind == integrationaction.ActionKindRelease {
				cliEv = integrationclient.ReleaseFailed{}
			}
			_, _ = s.stepActionAndClient(state, tracker, attempt, action, kind, &obsCount, integrationaction.SendKnownFailure{}, cliEv, func(_ integrationaction.State) {
				call.Failed = true
			})
			_ = storeIntegrationOperation(journal, state)
		} else {
			_, _ = s.stepActionAndClient(state, tracker, attempt, action, kind, &obsCount, integrationaction.SendUncertain{}, nil, nil)
		}
		return value, err
	}
	var cliEv integrationclient.Event
	if kind == integrationaction.ActionKindPushing && projectIntegrationClientState(state, tracker).Attempt == integrationclient.AttemptPhaseClaimed {
		cliEv = integrationclient.EnterPushing{}
	}
	if _, ok := s.stepActionAndClient(state, tracker, attempt, action, kind, &obsCount, integrationaction.SendSucceeded{}, cliEv, func(_ integrationaction.State) {
		call.Result = &value
		if kind == integrationaction.ActionKindPushing && tracker != nil {
			tracker.serverPushing = true
		}
	}); !ok {
		return value, s.transportFailure("integration_recovery_required")
	}
	return value, storeIntegrationOperation(journal, state)
}

func integrationProcess(ctx context.Context) (process.ProcessFacts, string, error) {
	facts, err := process.ObserveProcess(ctx, os.Getpid())
	if err != nil {
		return facts, "", errors.Join(err, integrationFailure("remote.integration_process_required"))
	}
	boot, err := process.BootIdentity()
	if err != nil {
		return facts, "", err
	}
	return facts, boot, nil
}

func (s *Session) finishIntegration(ctx context.Context, dir string, journal *ActionJournal, state *integrationOperation, tracker *integrationClientTracker, value api.Integration, recovered bool) (api.Integration, error) {
	var ev integrationclient.Event = integrationclient.ConfirmOk{}
	if recovered {
		ev = integrationclient.RecoverIntegrated{}
	}
	if _, ok := s.stepIntegrationClient(state, tracker, ev, func() {
		state.Result = &value
	}); !ok {
		return value, s.transportFailure("integration_recovery_required")
	}
	if err := storeIntegrationOperation(journal, state); err != nil {
		return value, err
	}
	if err := s.dropAutoMerges(ctx, dir, journal, state); err != nil {
		return value, err
	}
	credential := Credential{ResourceKind: "integration", ServerURL: s.ServerURL, ClientID: s.Client.ClientID(), ProjectID: s.Info.ID, TaskID: value.ID, ExecutionID: value.Request.ExecutionID, Generation: value.Generation}
	if err := RemoveCredential(s.Home, credential); err != nil {
		return value, err
	}
	_, _ = s.stepIntegrationClient(state, tracker, integrationclient.CleanupDone{}, func() {
		if tracker != nil {
			tracker.cleaned = true
		}
	})
	return value, nil
}

func (s *Session) retireIntegration(ctx context.Context, dir string, journal *ActionJournal, state *integrationOperation, tracker *integrationClientTracker, attempt *integrationAttempt, current api.Integration, reason string) error {
	if err := RemoveCredential(s.Home, Credential{ResourceKind: "integration", ServerURL: s.ServerURL, ProjectID: s.Info.ID, TaskID: current.ID, ExecutionID: attempt.Request.ExecutionID, Generation: current.Generation}); err != nil {
		return err
	}
	keep := s.evalKeepMergeOnRetire(retireReasonFromString(reason))
	if !keep {
		if err := dropAutoMerge(ctx, dir, attempt.Request); err != nil {
			return err
		}
	}
	moved := reason == retireTargetMoved
	if _, ok := s.stepIntegrationClient(state, tracker, integrationclient.Retire{Carry: keep, Moved: moved}, func() {
		attempt.Retired, attempt.RetiredFor = true, reason
		if tracker != nil {
			tracker.passes++
			tracker.lastMoved = moved
			tracker.carriedCleared = false
			tracker.serverPushing = false
		}
	}); !ok {
		return s.transportFailure("integration_recovery_required")
	}
	return storeIntegrationOperation(journal, state)
}

func (s *Session) rotateIntegration(ctx context.Context, dir string, journal *ActionJournal, state *integrationOperation, tracker *integrationClientTracker, attempt *integrationAttempt, current api.Integration, proof client.Claim, reason string) error {
	if _, err := s.integrationActionCall(ctx, dir, journal, state, tracker, attempt, "release", proof); err != nil {
		return err
	}
	return s.retireIntegration(ctx, dir, journal, state, tracker, attempt, current, reason)
}

func (s *Session) publishIntegrationSource(ctx context.Context, dir string, journal *ActionJournal, state *integrationOperation, attempt *integrationAttempt, current api.Integration, proof client.Claim) error {
	ref := api.IntegrationSourceRef(s.Info.ID, attempt.Request.ExecutionID, attempt.Request.Commit)
	if current.SourceRef != ref {
		return integrationFailure("remote.integration_members_changed")
	}
	if _, err := s.Project.RenewIntegration(ctx, current.ID, proof); err != nil {
		return err
	}
	if err := s.transport().Verify(ctx, dir); err != nil {
		return err
	}
	exists, err := observeTransportRef(ctx, s.transport(), dir, ref, attempt.Request.Commit)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	attempt.SourceAttempts++
	if err := storeIntegrationOperation(journal, state); err != nil {
		return err
	}
	if _, err := s.Project.RenewIntegration(ctx, current.ID, proof); err != nil {
		return err
	}
	pushErr := s.transport().CreateRef(ctx, dir, ref, attempt.Request.Commit, true)
	exists, err = observeTransportRef(ctx, s.transport(), dir, ref, attempt.Request.Commit)
	if err != nil || !exists {
		return errors.Join(pushErr, err, s.transportFailure("integration_recovery_required"))
	}
	return nil
}

func (s *Session) fetchIntegrationSource(ctx context.Context, dir string, value api.Integration) error {
	ref := api.IntegrationSourceRef(s.Info.ID, value.Request.ExecutionID, value.Request.Commit)
	if value.SourceRef != ref {
		return integrationFailure("remote.integration_members_changed")
	}
	if err := s.transport().Verify(ctx, dir); err != nil {
		return err
	}
	exists, err := observeTransportRef(ctx, s.transport(), dir, ref, value.Request.Commit)
	if err != nil {
		return err
	}
	if !exists {
		return s.transportFailure("git_commit_unavailable")
	}
	return s.transport().FetchObject(ctx, dir, ref)
}

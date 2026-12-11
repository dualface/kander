package remote

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

// errTargetMoved reports that the target changed while a new attempt was being
// prepared. Integrate starts the attempt over from a fresh observation.
var errTargetMoved = errors.New("integration target moved during preparation")

// Reasons an attempt is retired. The journal keeps the reason of each one.
const (
	retireTargetMoved   = "target_moved"
	retireClaimEnded    = "claim_ended"
	retireIdentity      = "identity_changed"
	retireScope         = "scope_invalid"
	retireAutoMergeLost = "auto_merge_lost"
)

// prepareIntegration observes the target and decides how the reviewed commit
// reaches it. A generated merge records pending ownership in the per-operation
// sidecar before pinning its private ref; a failure (including cancellation
// after git wrote the ref and before ViaAutoMerge is set) deletes the ref by
// registered execution ID and removes sidecar ownership only once deletion is
// confirmed. A hard kill leaves an owned sidecar entry that restart cleans up.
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

// Integrate coordinates an explicit Git ref update through a private operation
// journal and the service's exclusive target lease. No local card is created.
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
		// A completion whose cleanup failed is finished again by the next call.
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
	// A completed execution remains readable even after a newer target lease or
	// a task handoff. This is receipt recovery, never renewed write authority.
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
			// Ownership is now durably in state.Attempts; clear the pre-journal sidecar entry.
			if err := s.unregisterPendingAutoMerge(journal, request.ExecutionID); err != nil {
				return api.Integration{}, err
			}
			// The carried merge is adopted or stale by now. The new attempt is in the
			// journal first, so a failed deletion leaves only refs a completion drops.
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
					// The service refuses the push intent when the target is no longer
					// the one this attempt observed; the attempt starts over.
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
					// The lease held the push back because the target moved in between;
					// nothing of this attempt reached the target.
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

// integrationMoved reports whether a refused action followed a move of the
// target: the refusal is a known one, and the target now differs from the one
// the attempt observed. Any other refusal keeps its own error.
func (s *Session) integrationMoved(ctx context.Context, dir string, attempt *integrationAttempt, refusal error) (bool, error) {
	// Lazy short-circuit before calling integrationTarget when the refusal is not a known failure.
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

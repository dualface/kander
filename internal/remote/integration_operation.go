package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/statemachine/integrationaction"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

// confirmObservations bounds how often a confirmation observes a target that
// keeps moving before it gives up.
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
	Schema            int                   `json:"schema"`
	Options           IntegrationOptions    `json:"options"`
	Actor             string                `json:"actor,omitempty"`
	PendingAutoMerges []string              `json:"pending_auto_merges,omitempty"`
	Attempts          []*integrationAttempt `json:"attempts"`
	Result            *api.Integration      `json:"result,omitempty"`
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
			// Fetch/ancestry checks may take longer than the ticket. Re-observe the
			// remote under a new service ticket after those immutable checks finish.
			// A target that moved in between but still holds the confirmed commit is
			// observed again; one that no longer holds it is an unresolved integration.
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
					// Short-circuit before re-observing service/remote: ConfirmObserve(!contains, ...)
					// classifies ObserveOutcomeRecoveryRequired without extra RPC/Git calls.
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
	if err := dropAutoMerges(ctx, dir, journal, state); err != nil {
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

// retireIntegration ends an attempt for good: its credential goes away, and so
// does the private ref of its generated merge unless the next attempt may adopt
// that merge. The journal keeps the reason.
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

// rotateIntegration releases the target lease of an attempt and retires it.
func (s *Session) rotateIntegration(ctx context.Context, dir string, journal *ActionJournal, state *integrationOperation, tracker *integrationClientTracker, attempt *integrationAttempt, current api.Integration, proof client.Claim, reason string) error {
	if _, err := s.integrationActionCall(ctx, dir, journal, state, tracker, attempt, "release", proof); err != nil {
		return err
	}
	return s.retireIntegration(ctx, dir, journal, state, tracker, attempt, current, reason)
}

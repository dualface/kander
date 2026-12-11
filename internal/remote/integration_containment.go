package remote

import (
	"context"
	"errors"
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/containment"
)

// integrationContainment decides how the reviewed commit reaches the observed
// target and records the decision in the request. Delivery tries, in order, a
// via commit when the caller gave one, the commit already in the target, a
// fast-forward, a replay of the review range, and a merge of the target with the
// reviewed commit that the client generates. Other purposes keep the plain
// contained or fast-forward decision.
func (s *Session) integrationContainment(ctx context.Context, dir string, journal *ActionJournal, state *integrationOperation, options IntegrationOptions, request *api.IntegrationRequest, carried *api.IntegrationRequest) (bool, error) {
	target := request.ExpectedTarget
	facts := containment.State{Deliver: options.Purpose == "deliver", Via: options.ViaCommit != ""}
	var replay *api.IntegrationReplay
	for {
		var err error
		switch containment.SelectRoute(facts, containment.Params{}) {
		case containment.RouteLegacy:
			request.AlreadyContained, err = s.integrationContains(ctx, dir, options.Commit, target)
			return false, err
		case containment.RouteCarrier:
			return s.viaContainment(ctx, dir, journal, state, options, request, carried)
		case containment.RouteCheckDirect:
			facts.Direct, err = ancestryAnswer(s.integrationContains(ctx, dir, options.Commit, target))
		case containment.RouteCheckForward:
			facts.Forward, err = ancestryAnswer(gitAncestor(ctx, dir, target, options.Commit))
		case containment.RouteCheckReplay:
			replay, err = s.reviewReplay(ctx, dir, request, target)
			facts.Replayed, err = ancestryAnswer(replay != nil, err)
		case containment.RouteContained:
			request.Containment, request.AlreadyContained = api.IntegrationContained, true
			return false, nil
		case containment.RouteForward:
			request.Containment = api.IntegrationFastForward
			return false, nil
		case containment.RouteReplay:
			request.Containment, request.AlreadyContained, request.Replay = api.IntegrationReplayed, true, replay
			return false, nil
		case containment.RouteMerge:
			return s.autoMerge(ctx, dir, journal, state, options, request, options.Commit, carried)
		default:
			return false, integrationFailure("remote.integration_input_required")
		}
		if err != nil {
			return false, err
		}
	}
}

func ancestryAnswer(found bool, err error) (containment.Answer, error) {
	if found {
		return containment.AnswerYes, err
	}
	return containment.AnswerNo, err
}

// viaContainment accepts a carrier commit only when the common remote has it
// and it descends from the reviewed commit. A carrier that descends from the
// observed target too is used as given. When the target moved past the carrier,
// the target itself carries it if it contains the carrier, and otherwise the
// target and the carrier are merged. Either way the request records the
// caller's carrier as the via source.
func (s *Session) viaContainment(ctx context.Context, dir string, journal *ActionJournal, state *integrationOperation, options IntegrationOptions, request *api.IntegrationRequest, carried *api.IntegrationRequest) (bool, error) {
	via, target := options.ViaCommit, request.ExpectedTarget
	if err := s.FetchCommit(ctx, dir, target); err != nil {
		return false, err
	}
	// The target was observed on the remote; any other carrier must be served by it.
	if via != target {
		if err := s.FetchCommit(ctx, dir, via); err != nil {
			return false, errors.Join(err, s.transportFailure("integration_via_unavailable"))
		}
		if err := s.transport().Serves(ctx, dir, via); err != nil {
			return false, errors.Join(err, s.transportFailure("integration_via_unavailable"))
		}
	}
	var facts containment.State
	for {
		var err error
		switch containment.CarrierRoute(facts, containment.Params{}) {
		case containment.RouteCheckDirect:
			facts.Direct, err = ancestryAnswer(gitAncestor(ctx, dir, options.Commit, via))
		case containment.RouteCheckForward:
			facts.Forward, err = ancestryAnswer(gitAncestor(ctx, dir, target, via))
		case containment.RouteCheckKept:
			facts.Kept, err = ancestryAnswer(gitAncestor(ctx, dir, via, target))
		case containment.RouteForward:
			request.Containment, request.ViaCommit, request.AlreadyContained = api.IntegrationVia, via, via == target
			return false, nil
		case containment.RouteContained:
			request.Containment, request.ViaCommit, request.AlreadyContained, request.ViaSource = api.IntegrationVia, target, true, via
			return false, nil
		case containment.RouteMerge:
			return s.autoMerge(ctx, dir, journal, state, options, request, via, carried)
		default:
			return false, integrationFailure("remote.integration_via_invalid")
		}
		if err != nil {
			return false, err
		}
	}
}

// reviewReplay finds the commits of the target that repeat the closed review
// range of the contributing members. Every contributor shares one range.
func (s *Session) reviewReplay(ctx context.Context, dir string, request *api.IntegrationRequest, target string) (*api.IntegrationReplay, error) {
	var base string
	for _, member := range request.Members {
		if member.DeliveryCommit == "" {
			continue
		}
		span, err := s.Project.DispatchRange(ctx, member.TaskID)
		if err != nil {
			return nil, err
		}
		if span.Descendant != request.Commit || base != "" && base != span.Ancestor {
			return nil, nil
		}
		base = span.Ancestor
	}
	if !api.CommitSHA(base) {
		return nil, nil
	}
	if err := s.FetchCommit(ctx, dir, base); err != nil {
		return nil, err
	}
	return s.findReplay(ctx, dir, base, request.Commit, target)
}

// integrationMemberEdges ties one contributing delivery to the integration and
// returns the edge to add, if any. A delivery that is an ancestor of the
// reviewed commit uses the edge to that commit; otherwise it must already be in
// the target the integration leaves. An edge that the request already carries
// serves the delivery, because the service counts exactly one such edge per
// delivery; the edge check proves it. Assembly and initialization keep the
// plain edge.
func (s *Session) integrationMemberEdges(ctx context.Context, dir string, request api.IntegrationRequest, delivery string) ([]api.IntegrationEdge, error) {
	toReviewed := api.IntegrationEdge{Ancestor: delivery, Descendant: request.Commit}
	if request.Purpose != "deliver" {
		return []api.IntegrationEdge{toReviewed}, nil
	}
	final := request.FinalCommit()
	toFinal := api.IntegrationEdge{Ancestor: delivery, Descendant: final}
	if slices.Contains(request.Edges, toReviewed) || slices.Contains(request.Edges, toFinal) {
		return nil, nil
	}
	reviewed, err := gitAncestor(ctx, dir, delivery, request.Commit)
	if err != nil || reviewed {
		return []api.IntegrationEdge{toReviewed}, err
	}
	if final == request.Commit {
		return nil, integrationFailure("remote.integration_delivery_not_contained")
	}
	if err := s.FetchCommit(ctx, dir, final); err != nil {
		return nil, err
	}
	kept, err := gitAncestor(ctx, dir, delivery, final)
	if err != nil {
		return nil, err
	}
	if !kept {
		return nil, integrationFailure("remote.integration_delivery_not_contained")
	}
	return []api.IntegrationEdge{toFinal}, nil
}

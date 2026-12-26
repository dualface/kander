package server

import (
	"reflect"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/workflow"
)

// integrationContainmentEdges checks that the containment fields of a request
// agree with each other and returns the ancestry edges that tie the request to
// its target. The service never runs Git: the client proves the edges, and the
// service only requires the exact set a containment kind needs.
func integrationContainmentEdges(input api.IntegrationRequest) ([]api.IntegrationEdge, error) {
	invalid := apiError(api.CodeInvalidRequest, "integration containment fields disagree")
	kind := input.EffectiveContainment()
	if !workflow.Allows(memberdelivery.ContainmentFields{
		Deliver: input.Purpose == "deliver", ExplicitKind: input.Containment != "", HasVia: input.ViaCommit != "",
		AutoMerge: input.ViaAutoMerge, HasSource: input.ViaSource != "", Replay: input.Replay != nil, Via: kind == api.IntegrationVia,
	}) {
		return nil, invalid
	}
	switch kind {
	case api.IntegrationFastForward, api.IntegrationContained:
		if !workflow.Allows(memberdelivery.DirectFields{ContainedKind: kind == api.IntegrationContained, Contained: input.AlreadyContained, HasVia: input.ViaCommit != "", Replay: input.Replay != nil}) {
			return nil, invalid
		}
		if kind == api.IntegrationContained && input.ExpectedTarget == "" {
			return nil, apiError(api.CodeEvidenceIncomplete, "contained-source reconciliation requires an existing target")
		}
	case api.IntegrationVia:
		if !workflow.Allows(memberdelivery.ViaFields{ValidCommit: api.CommitSHA(input.ViaCommit), Contained: input.AlreadyContained, AtTarget: input.ViaCommit == input.ExpectedTarget, Replay: input.Replay != nil, AutoMerge: input.ViaAutoMerge}) {
			return nil, invalid
		}
		if !workflow.Allows(memberdelivery.ViaSource{Present: input.ViaSource != "", ValidCommit: api.CommitSHA(input.ViaSource), SameVia: input.ViaSource == input.ViaCommit, AutoMerge: input.ViaAutoMerge, Contained: input.AlreadyContained}) {
			return nil, invalid
		}
	case api.IntegrationReplayed:
		r := input.Replay
		facts := memberdelivery.ReplayFields{Present: r != nil, Contained: input.AlreadyContained, HasVia: input.ViaCommit != ""}
		if r != nil {
			facts.SameTarget = r.ReviewTarget == input.Commit
			facts.ReviewBase, facts.ReviewTarget = api.CommitSHA(r.ReviewBase), api.CommitSHA(r.ReviewTarget)
			facts.ReplayBase, facts.ReplayTarget = api.CommitSHA(r.ReplayBase), api.CommitSHA(r.ReplayTarget)
		}
		if !workflow.Allows(facts) {
			return nil, invalid
		}
	default:
		return nil, invalid
	}
	return input.ContainmentEdges(), nil
}

// integrationEdgesMatch requires the request to carry exactly the containment
// edges plus one edge per contributing delivery: either the delivery is an
// ancestor of the reviewed commit, or it is an ancestor of the target after
// the integration. A delivery with both edges, or with neither, is refused. A
// containment edge that is also a delivery edge counts as the delivery's edge.
// A request without containment (an older client, or a purpose other than
// deliver) keeps the earlier rule: the edge to the reviewed commit, always.
func integrationEdgesMatch(input api.IntegrationRequest, containment []api.IntegrationEdge, deliveries []string) bool {
	given := map[api.IntegrationEdge]bool{}
	for _, edge := range input.Edges {
		given[edge] = true
	}
	required := append([]api.IntegrationEdge(nil), containment...)
	final := input.FinalCommit()
	for _, delivery := range deliveries {
		reviewEdge := api.IntegrationEdge{Ancestor: delivery, Descendant: input.Commit}
		finalEdge := api.IntegrationEdge{Ancestor: delivery, Descendant: final}
		facts := memberdelivery.ReviewEdge{ExplicitKind: input.Containment != "", Reviewed: given[reviewEdge], DifferentFinal: final != input.Commit, Final: given[finalEdge]}
		switch {
		case workflow.Allows(facts):
			required = append(required, reviewEdge)
		case workflow.Allows(memberdelivery.FinalEdge(facts)):
			required = append(required, finalEdge)
		default:
			return false
		}
	}
	return reflect.DeepEqual(normalizedIntegrationEdges(required), normalizedIntegrationEdges(input.Edges))
}

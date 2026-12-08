package api

import "github.com/dualface/kander/v2/internal/statemachine/containment"

var integrationKinds = map[string]containment.Kind{
	"": containment.KindLegacy, IntegrationFastForward: containment.KindForward,
	IntegrationContained: containment.KindContained, IntegrationVia: containment.KindVia,
	IntegrationReplayed: containment.KindReplayed,
}

var wireKinds = [containment.KindCount]string{
	containment.KindForward: IntegrationFastForward, containment.KindContained: IntegrationContained,
	containment.KindVia: IntegrationVia, containment.KindReplayed: IntegrationReplayed,
}

func (r IntegrationRequest) containmentFacts() containment.State {
	k, known := integrationKinds[r.Containment]
	if !known {
		k = containment.KindInvalid
	}
	return containment.State{Declared: k, Contained: r.AlreadyContained, Via: r.ViaCommit != "", HasReplay: r.Replay != nil, HasSource: r.ViaSource != ""}
}

// EffectiveContainment reads both current and legacy requests.
func (r IntegrationRequest) EffectiveContainment() string {
	kind := containment.EffectiveKind(r.containmentFacts(), containment.Params{})
	if kind == containment.KindInvalid {
		return r.Containment
	}
	return wireKinds[kind]
}

func (r IntegrationRequest) commitFor(role containment.Commit) string {
	switch role {
	case containment.CommitTarget:
		return r.ExpectedTarget
	case containment.CommitVia:
		return r.ViaCommit
	case containment.CommitReplay:
		return r.Replay.ReplayTarget
	default:
		return r.Commit
	}
}

// FinalCommit is the head the target branch holds or contains after completion.
func (r IntegrationRequest) FinalCommit() string {
	return r.commitFor(containment.FinalCommit(r.containmentFacts(), containment.Params{}))
}

// PushCommit is the object written to the target when a push is required.
func (r IntegrationRequest) PushCommit() string {
	return r.commitFor(containment.PushCommit(r.containmentFacts(), containment.Params{}))
}

// ConfirmAncestor is the object the observed target must contain for confirmation.
func (r IntegrationRequest) ConfirmAncestor() string {
	return r.commitFor(containment.ConfirmAncestor(r.containmentFacts(), containment.Params{}))
}

// ContainmentEdges materializes each required ancestry edge in wire order.
func (r IntegrationRequest) ContainmentEdges() []IntegrationEdge {
	selected := containment.Edges(r.containmentFacts(), containment.Params{})
	var edges []IntegrationEdge
	for edge := containment.Edge(0); edge < containment.EdgeCount; edge++ {
		if !selected.Has(edge) {
			continue
		}
		var value IntegrationEdge
		switch edge {
		case containment.EdgeBaseReviewed:
			value = IntegrationEdge{r.BaseCommit, r.Commit}
		case containment.EdgeReviewedTarget:
			value = IntegrationEdge{r.Commit, r.ExpectedTarget}
		case containment.EdgeTargetVia:
			value = IntegrationEdge{r.ExpectedTarget, r.ViaCommit}
		case containment.EdgeReviewedVia:
			value = IntegrationEdge{r.Commit, r.ViaCommit}
		case containment.EdgeSourceVia:
			value = IntegrationEdge{r.ViaSource, r.ViaCommit}
		case containment.EdgeReplayTarget:
			value = IntegrationEdge{r.Replay.ReplayTarget, r.ExpectedTarget}
		}
		edges = append(edges, value)
	}
	return edges
}

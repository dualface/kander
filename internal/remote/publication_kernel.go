package remote

import (
	"errors"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	checks "github.com/dualface/kander/v2/internal/statemachine/clientpublicationchecks"
	route "github.com/dualface/kander/v2/internal/statemachine/clientpublicationroute"
)

const publicationHistoryLimit = 256

func publicationConflict() error { return errors.New(config.Text("remote.review_material_conflict")) }

// One instance follows one authority lookup. Replaying an operation starts
// a new lookup against the saved material and the caller's current identity.
type publicationFlow struct{ state route.State }

func newPublicationFlow() publicationFlow {
	return publicationFlow{state: route.Initial(route.Params{})}
}

func (f *publicationFlow) advance(event route.Event) error {
	next, ok := route.Step(f.state, event, route.Params{})
	if !ok {
		return publicationConflict()
	}
	f.state = next
	return nil
}

func publicationDecision(event checks.Event) (checks.Result, error) {
	params := checks.Params{Limit: publicationHistoryLimit}
	state, ok := checks.Step(checks.Initial(params), event, params)
	if !ok {
		return checks.ResultDeny, publicationConflict()
	}
	return state.Result, nil
}

func publicationHolder(found bool, c Credential, member api.PublicationMember) (bool, error) {
	result, err := publicationDecision(checks.Holder{Found: found, Lost: c.Lost, SameGeneration: c.Generation == member.Generation})
	return result == checks.ResultAllow, err
}

func publicationApproval(publication api.Publication, member api.PublicationMember) (bool, error) {
	a, found := publication.Approvals[member.TaskID]
	result, err := publicationDecision(checks.Approval{Found: found, SameDigest: a.Digest == publication.Digest, SameRevision: a.Revision == member.Revision, SameGeneration: a.Generation == member.Generation})
	return result == checks.ResultAllow, err
}

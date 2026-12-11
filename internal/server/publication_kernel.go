package server

import (
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/reviewpublication"
)

// Joint review publication handshake decisions (prepare, repeated-ID replay and
// conflict, per-member confirmation with full-roster freshness, prepared binding
// and published replay, per-member validation, and atomic commit) are made by
// the generated kernel in internal/statemachine/reviewpublication
// (formal/KanderFormal/Machines/ReviewPublication.lean). This file projects a
// persisted api.Publication into per-member kernel states and maps kernel
// refusals while preserving HTTP status and api.Code* error priorities. See
// docs/formal-verification.md.

var publicationStatuses = map[string]reviewpublication.Status{
	"prepared":  reviewpublication.StatusPrepared,
	"published": reviewpublication.StatusPublished,
}

var publicationStatusNames = map[reviewpublication.Status]string{
	reviewpublication.StatusPrepared:  "prepared",
	reviewpublication.StatusPublished: "published",
}

// projectPublication projects pub as seen by memberTaskID into the kernel
// state. A nil pub projects to StatusNone. Any persisted Status string other
// than "prepared" or "published" projects to StatusOther and never StatusNone,
// so prepare cannot overwrite an unknown or corrupt record.
func projectPublication(pub *api.Publication, memberTaskID string) reviewpublication.State {
	if pub == nil {
		return reviewpublication.Initial(reviewpublication.Params{})
	}
	status, known := publicationStatuses[pub.Status]
	if !known {
		status = reviewpublication.StatusOther
	}
	_, approved := pub.Approvals[memberTaskID]
	return reviewpublication.State{Status: status, Approved: approved}
}

func publicationStatusName(status reviewpublication.Status) string {
	return publicationStatusNames[status]
}

func (p *project) stepPublication(st reviewpublication.State, ev reviewpublication.Event) (reviewpublication.State, bool) {
	next, ok := reviewpublication.Step(st, ev, reviewpublication.Params{})
	if p != nil && p.server != nil && p.server.publicationObserver != nil {
		p.server.publicationObserver(st, ev, next, ok)
	}
	return next, ok
}

func publicationIsPrepared(pub *api.Publication) bool {
	return reviewpublication.Prepared(projectPublication(pub, ""), reviewpublication.Params{})
}

func publicationIsPublished(pub *api.Publication) bool {
	return reviewpublication.Published(projectPublication(pub, ""), reviewpublication.Params{})
}

func publicationExists(pub *api.Publication) bool {
	return reviewpublication.Exists(projectPublication(pub, ""), reviewpublication.Params{})
}

func (p *project) decidePrepareRetry(existing api.Publication, sameMaterial bool) error {
	st := projectPublication(&existing, "")
	if _, ok := p.stepPublication(st, reviewpublication.PrepareRetry{SameMaterial: sameMaterial}); ok {
		return nil
	}
	if !publicationExists(&existing) {
		return apiError(api.CodeRevisionConflict, "publication is in an invalid status")
	}
	return apiError(api.CodeIdempotencyMismatch, "publication ID reused with different material")
}

// decidePrepareNew evaluates reviewpublication.Prepare on the initial state and
// maps a kernel refusal back to cause, preserving HTTP status and api.Code*
// priority without bypassing the kernel.
func (p *project) decidePrepareNew(ev reviewpublication.Prepare, cause error) (string, error) {
	st := projectPublication(nil, "")
	next, ok := p.stepPublication(st, ev)
	if !ok {
		if cause != nil {
			return "", cause
		}
		return "", apiError(api.CodeInvalidRequest, "publication prepare refused")
	}
	return publicationStatusName(next.Status), nil
}

func (p *project) decidePublicationBinding(value api.Publication, opMatch, digestMatch bool, tasks []string) error {
	st := projectPublication(&value, "")
	if publicationIsPublished(&value) {
		if _, ok := p.stepPublication(st, reviewpublication.ReplayPublished{OpMatch: opMatch, DigestMatch: digestMatch}); !ok {
			return apiError(api.CodeEvidenceIncomplete, "publication material differs from the confirmed operation")
		}
		return nil
	}
	membersMatch := false
	if len(value.Members) > 0 {
		members := make([]string, len(value.Members))
		for i, member := range value.Members {
			members[i] = member.TaskID
		}
		ids := slices.Clone(tasks)
		slices.Sort(ids)
		slices.Sort(members)
		membersMatch = slices.Equal(ids, members)
	}
	if _, ok := p.stepPublication(st, reviewpublication.BindPrepared{
		OpMatch:      opMatch,
		DigestMatch:  digestMatch,
		MembersMatch: membersMatch,
	}); !ok {
		switch {
		case !opMatch || !digestMatch:
			return apiError(api.CodeEvidenceIncomplete, "publication material differs from the confirmed operation")
		case !publicationIsPrepared(&value):
			return apiError(api.CodeRevisionConflict, "publication is no longer prepared")
		default:
			return apiError(api.CodeEvidenceIncomplete, "joint publication membership changed")
		}
	}
	return nil
}

// commitPublication steps reviewpublication.Commit across every member
// projection of pub. It refuses empty member lists, unapproved projections,
// unvalidated states, out-of-scope claimed writes, and empty results.
func (p *project) commitPublication(pub *api.Publication, allValidated, scopeOk, hasResult bool) (string, error) {
	if pub == nil || len(pub.Members) == 0 {
		if _, ok := p.stepPublication(projectPublication(pub, ""), reviewpublication.Commit{AllValidated: false, ScopeOk: scopeOk, HasResult: hasResult}); !ok {
			if pub != nil && !publicationIsPrepared(pub) {
				return "", apiError(api.CodeRevisionConflict, "publication is no longer prepared")
			}
			return "", apiError(api.CodeEvidenceIncomplete, "publication has no members")
		}
		return "", apiError(api.CodeEvidenceIncomplete, "publication has no members")
	}
	var nextStatus reviewpublication.Status
	ev := reviewpublication.Commit{AllValidated: allValidated, ScopeOk: scopeOk, HasResult: hasResult}
	for _, member := range pub.Members {
		st := projectPublication(pub, member.TaskID)
		next, ok := p.stepPublication(st, ev)
		if !ok {
			switch {
			case !publicationIsPrepared(pub):
				return "", apiError(api.CodeRevisionConflict, "publication is no longer prepared")
			case !scopeOk:
				return "", apiError(api.CodeEvidenceIncomplete, "producer writes a card outside the confirmed member set")
			case !hasResult:
				return "", apiError(api.CodeInternal, "review producer omitted its transaction result")
			default:
				return "", apiError(api.CodeEvidenceIncomplete, "publication still needs the current holder's confirmation for "+member.TaskID)
			}
		}
		nextStatus = next.Status
	}
	return publicationStatusName(nextStatus), nil
}

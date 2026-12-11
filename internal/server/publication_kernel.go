package server

import (
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/reviewpublication"
)

// Joint review publication handshake decisions (prepare, repeated-ID replay and
// conflict, per-member confirmation, prepared binding and published replay,
// per-member validation, and atomic commit) are made by the generated kernel in
// internal/statemachine/reviewpublication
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

func stepPublication(st reviewpublication.State, ev reviewpublication.Event) (reviewpublication.State, bool) {
	return reviewpublication.Step(st, ev, reviewpublication.Params{})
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
	if _, ok := stepPublication(st, reviewpublication.PrepareRetry{SameMaterial: sameMaterial}); ok {
		return nil
	}
	if !publicationExists(&existing) {
		return apiError(api.CodeRevisionConflict, "publication is in an invalid status")
	}
	return apiError(api.CodeIdempotencyMismatch, "publication ID reused with different material")
}

func (p *project) decidePrepareNew(valid, rosterOk, membersValid, membersRevMatch, membersStanding bool) (string, bool) {
	st := projectPublication(nil, "")
	next, ok := stepPublication(st, reviewpublication.Prepare{
		Valid:           valid,
		RosterOk:        rosterOk,
		MembersValid:    membersValid,
		MembersRevMatch: membersRevMatch,
		MembersStanding: membersStanding,
	})
	if !ok {
		return "", false
	}
	return publicationStatusName(next.Status), true
}

func (p *project) decidePublicationBinding(value api.Publication, opMatch, digestMatch bool, tasks []string) error {
	st := projectPublication(&value, "")
	if publicationIsPublished(&value) {
		if _, ok := stepPublication(st, reviewpublication.ReplayPublished{OpMatch: opMatch, DigestMatch: digestMatch}); !ok {
			return apiError(api.CodeEvidenceIncomplete, "publication material differs from the confirmed operation")
		}
		return nil
	}
	if !opMatch || !digestMatch {
		// Probe BindPrepared so operation and material digest mismatches take
		// precedence over status and membership checks, matching the API contract.
		stepPublication(st, reviewpublication.BindPrepared{OpMatch: opMatch, DigestMatch: digestMatch, MembersMatch: true})
		return apiError(api.CodeEvidenceIncomplete, "publication material differs from the confirmed operation")
	}
	if !publicationIsPrepared(&value) {
		stepPublication(st, reviewpublication.BindPrepared{OpMatch: true, DigestMatch: true, MembersMatch: true})
		return apiError(api.CodeRevisionConflict, "publication is no longer prepared")
	}
	members := make([]string, len(value.Members))
	for i, member := range value.Members {
		members[i] = member.TaskID
	}
	ids := slices.Clone(tasks)
	slices.Sort(ids)
	slices.Sort(members)
	membersMatch := len(value.Members) > 0 && slices.Equal(ids, members)
	if _, ok := stepPublication(st, reviewpublication.BindPrepared{OpMatch: true, DigestMatch: true, MembersMatch: membersMatch}); !ok {
		return apiError(api.CodeEvidenceIncomplete, "joint publication membership changed")
	}
	return nil
}

// commitPublication steps reviewpublication.Commit across every member
// projection of pub. It refuses empty member lists, unapproved projections,
// unvalidated states, out-of-scope claimed writes, and empty results.
func (p *project) commitPublication(pub *api.Publication, allValidated, scopeOk, hasResult bool) (string, error) {
	if pub == nil || len(pub.Members) == 0 {
		return "", apiError(api.CodeEvidenceIncomplete, "publication has no members")
	}
	var nextStatus reviewpublication.Status
	ev := reviewpublication.Commit{AllValidated: allValidated, ScopeOk: scopeOk, HasResult: hasResult}
	for _, member := range pub.Members {
		st := projectPublication(pub, member.TaskID)
		next, ok := stepPublication(st, ev)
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

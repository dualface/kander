package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/reviewpublication"
)

func publicationName(id string) string { return "publications/" + id + ".json" }

func payloadDigest(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	var normalized any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&normalized); err != nil {
		return "", err
	}
	raw, err = json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (p *project) readPublication(id string) (api.Publication, error) {
	if !api.ValidIdentity(id) {
		return api.Publication{}, apiError(api.CodeInvalidRequest, "invalid publication ID")
	}
	var value api.Publication
	found, err := readJSON(p.root, servicePath(filepath.FromSlash(publicationName(id))), &value)
	if err != nil {
		return value, err
	}
	if !found {
		return value, apiError(api.CodeNotFound, "joint publication does not exist")
	}
	return value, nil
}

func (p *project) publicationBinding(id, operation string, request any, tasks []string) (api.Publication, error) {
	value, err := p.readPublication(id)
	if err != nil {
		return value, err
	}
	digest, err := payloadDigest(request)
	if err != nil {
		return value, err
	}
	if err := p.decidePublicationBinding(value, value.Operation == operation, value.Digest == digest, tasks); err != nil {
		return value, err
	}
	return value, nil
}

func (p *project) validatePublication(tx *board.Transaction, value api.Publication) error {
	if len(value.Members) == 0 {
		if _, ok := p.stepPublication(projectPublication(&value, ""), reviewpublication.ValidateMember{RevMatch: true, Standing: true, ApprovalMatch: false}); !ok {
			if !publicationIsPrepared(&value) {
				return apiError(api.CodeRevisionConflict, "publication is no longer prepared")
			}
			return apiError(api.CodeEvidenceIncomplete, "publication has no members")
		}
		return apiError(api.CodeEvidenceIncomplete, "publication has no members")
	}
	for _, member := range value.Members {
		st := projectPublication(&value, member.TaskID)
		ev := reviewpublication.ValidateMember{RevMatch: true, Standing: true, ApprovalMatch: true}
		var cause error
		if !publicationIsPrepared(&value) {
			cause = apiError(api.CodeRevisionConflict, "publication is no longer prepared")
		} else {
			snap, err := tx.Expect(member.TaskID, "", member.Revision)
			if err != nil {
				ev.RevMatch = false
				cause = err
			} else {
				claim, found, err := p.readClaim(member.TaskID)
				if err != nil {
					return err
				}
				standing, err := p.standing(claim, found, member.Generation)
				if err != nil {
					return err
				}
				if !claimedState(snap.Entry.State) || !standing {
					ev.Standing = false
					cause = apiError(api.CodeLeaseInvalid, "publication member execution changed")
				} else {
					approval, approved := value.Approvals[member.TaskID]
					ev.ApprovalMatch = approved && approval.Digest == value.Digest && approval.Revision == member.Revision && approval.Generation == member.Generation && approval.ClientID == claim.ClientID && approval.ExecutionID == claim.ExecutionID
					if !ev.ApprovalMatch {
						cause = apiError(api.CodeEvidenceIncomplete, "publication still needs the current holder's confirmation for "+member.TaskID)
					}
				}
			}
		}
		if _, ok := p.stepPublication(st, ev); !ok {
			if cause != nil {
				return cause
			}
			return apiError(api.CodeEvidenceIncomplete, "publication still needs the current holder's confirmation for "+member.TaskID)
		}
	}
	return nil
}

func (s *Server) publicationRoutes(mux *routeTable) {
	const base = "/api/v1/projects/{project}/publications"
	s.projectRoute(mux, "GET "+base+"/{publication}", func(p *project, r *http.Request) outcome {
		value, err := p.readPublication(r.PathValue("publication"))
		if err == nil {
			value.CompactedRuns, value.CompactionErrors = p.compactedPublicationRuns(value)
		}
		return result(http.StatusOK, value, err)
	})
	s.publicationRosterRoute(mux, base)
	s.projectRoute(mux, "POST "+base, func(p *project, r *http.Request) outcome {
		var request api.PublicationPrepare
		if err := decode(r, &request); err != nil {
			return outcome{err: err}
		}
		if len(request.Members) > api.RosterPartLimit {
			return outcome{err: apiError(api.CodeInvalidRequest, "invalid publication identity or members")}
		}
		if err := p.lockBoard(); err != nil {
			return outcome{err: err}
		}
		defer p.unlockBoard()
		var rosterErr error
		rosterOk := true
		if request.Roster != nil {
			peer, _ := strconv.Atoi(r.Header.Get(api.HeaderProtocol))
			if peer < 8 || len(request.Members) != 0 {
				return outcome{err: apiError(api.CodeInvalidRequest, "invalid publication roster reference")}
			}
			request, rosterErr = p.readPublicationRoster(request, holderOf(r).clientID)
			rosterOk = rosterErr == nil
		}
		return p.preparePublication(request, rosterOk, rosterErr)
	})
	s.projectRoute(mux, "POST "+base+"/{publication}/confirm", func(p *project, r *http.Request) outcome {
		var request api.PublicationApproval
		if err := decode(r, &request); err != nil {
			return outcome{err: err}
		}
		if err := p.lockBoard(); err != nil {
			return outcome{err: err}
		}
		defer p.unlockBoard()
		value, err := p.readPublication(r.PathValue("publication"))
		if err != nil {
			return outcome{err: err}
		}
		st := projectPublication(&value, request.TaskID)
		digestMatch := request.Digest == value.Digest
		var member *api.PublicationMember
		for i := range value.Members {
			if value.Members[i].TaskID == request.TaskID {
				member = &value.Members[i]
				break
			}
		}
		memberMatch := member != nil && member.Revision == request.Revision && member.Generation == request.Generation
		if _, ok := p.stepPublication(st, reviewpublication.Confirm{
			DigestMatch:    digestMatch,
			MemberMatch:    memberMatch,
			RevMatch:       true,
			HolderOk:       true,
			GenMatch:       true,
			RosterRevMatch: true,
			RosterStanding: true,
			SameApproval:   true,
		}); !ok {
			if !publicationIsPrepared(&value) || !digestMatch {
				return outcome{err: apiError(api.CodeRevisionConflict, "publication material changed or was published")}
			}
			return outcome{err: apiError(api.CodeEvidenceIncomplete, "confirmation does not match the prepared version")}
		}
		lockIDs, seenLock := make([]string, 0, len(value.Members)), map[string]bool{}
		for _, m := range value.Members {
			if m.TaskID != "" && !seenLock[m.TaskID] {
				seenLock[m.TaskID] = true
				lockIDs = append(lockIDs, m.TaskID)
			}
		}
		err = p.boardTransaction(board.LockScope{Tasks: lockIDs, Groups: []string{serviceGroup}}, func(tx *board.Transaction) error {
			ev := reviewpublication.Confirm{
				DigestMatch:    digestMatch,
				MemberMatch:    memberMatch,
				RevMatch:       true,
				HolderOk:       true,
				GenMatch:       true,
				RosterRevMatch: true,
				RosterStanding: true,
				SameApproval:   true,
			}
			var cause error
			var claim claimRecord
			if snap, err := tx.Expect(request.TaskID, "", request.Revision); err != nil {
				ev.RevMatch = false
				cause = err
			} else if c, err := p.requireHolder(request.TaskID, holderOf(r)); err != nil {
				ev.HolderOk = false
				cause = err
			} else {
				claim = c
				if claim.Generation != request.Generation {
					ev.GenMatch = false
					cause = apiError(api.CodeLeaseInvalid, "confirmation execution changed")
				} else if !claimedState(snap.Entry.State) {
					ev.RosterStanding = false
					cause = apiError(api.CodeLeaseInvalid, "publication member execution changed")
				}
			}
			if cause == nil {
				for _, m := range value.Members {
					if m.TaskID == request.TaskID {
						continue
					}
					mSnap, err := tx.Expect(m.TaskID, "", m.Revision)
					if err != nil {
						ev.RosterRevMatch = false
						cause = err
						break
					}
					mc, found, err := p.readClaim(m.TaskID)
					if err != nil {
						return err
					}
					standing, err := p.standing(mc, found, m.Generation)
					if err != nil {
						return err
					}
					if !claimedState(mSnap.Entry.State) || !standing {
						ev.RosterStanding = false
						cause = apiError(api.CodeLeaseInvalid, "publication member execution changed")
						break
					}
				}
			}
			if cause == nil {
				old, exists := value.Approvals[request.TaskID]
				ev.SameApproval = exists && old.Revision == request.Revision && old.Generation == request.Generation && old.Digest == request.Digest && old.ClientID == claim.ClientID && old.ExecutionID == claim.ExecutionID
				if st.Approved && !ev.SameApproval {
					cause = apiError(api.CodeRevisionConflict, "publication member already confirmed with different approval")
				}
			}
			next, ok := p.stepPublication(st, ev)
			if !ok {
				if cause != nil {
					return cause
				}
				return apiError(api.CodeRevisionConflict, "publication confirmation refused")
			}
			if st.Approved && ev.SameApproval {
				return nil
			}
			if value.Approvals == nil {
				value.Approvals = map[string]api.PublicationApproval{}
			}
			request.ClientID, request.ExecutionID, request.ConfirmedAt = claim.ClientID, claim.ExecutionID, p.server.now()
			value.Approvals[request.TaskID] = request
			value.Status = publicationStatusName(next.Status)
			return stageJSON(tx, publicationName(value.ID), value)
		})
		return result(http.StatusOK, value, err)
	})
}

// compactedPublicationRuns lists the runs a material names that are compacted
// now, and the runs whose state cannot be verified with the reason. The
// material itself never changes, and a damaged receipt never hides it.
func (p *project) compactedPublicationRuns(value api.Publication) ([]string, map[string]string) {
	ids := map[string]bool{}
	if id, ok := strings.CutPrefix(value.Operation, "review-publish:"); ok {
		ids[id] = true
	}
	var material any
	// A material that is no JSON names no run beyond its operation.
	if json.Unmarshal(value.Payload, &material) == nil {
		publicationRunReferences(material, "", ids)
	}
	var compacted []string
	var failures map[string]string
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		if !board.ValidReviewID(id) {
			continue
		}
		ok, err := board.ReviewRunCompacted(p.board, id)
		if err != nil {
			if failures == nil {
				failures = map[string]string{}
			}
			failures[id] = err.Error()
			continue
		}
		if ok {
			compacted = append(compacted, id)
		}
	}
	return compacted, failures
}

// publicationRunReferences collects the review runs a material names at any
// depth, by the field names the review records use for them: run_id and
// previous_run_id (prepare input, assign, disposition, interpret, map-legacy,
// abandon, close roles and mechanical assessments, resolve-batch findings and
// runs), run_ids, the keys and replacements of superseded_runs, and the failed
// runs and their replacements of resolved_failures.
func publicationRunReferences(value any, parent string, ids map[string]bool) {
	add := func(v any) {
		if id, ok := v.(string); ok && id != "" {
			ids[id] = true
		}
	}
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			publicationRunReferences(item, parent, ids)
		}
	case map[string]any:
		for key, item := range v {
			switch {
			case key == "run_id" || key == "previous_run_id":
				add(item)
			case key == "run_ids":
				if list, ok := item.([]any); ok {
					for _, id := range list {
						add(id)
					}
				}
			case parent == "superseded_runs":
				add(key)
				if run, ok := item.(map[string]any); ok {
					add(run["replacement"])
				}
			case parent == "resolved_failures":
				add(key)
				add(item)
			}
			publicationRunReferences(item, key, ids)
		}
	}
}

// preparePublication revalidates all member versions under the project lock.
func (p *project) preparePublication(request api.PublicationPrepare, rosterOk bool, rosterErr error) outcome {
	pre := reviewpublication.Prepare{
		Valid:           true,
		RosterOk:        rosterOk,
		MembersValid:    true,
		MembersRevMatch: true,
		MembersStanding: true,
	}
	var preCause error
	if !rosterOk {
		preCause = rosterErr
	}
	var digest string
	var ids []string
	if pre.RosterOk {
		if !api.ValidIdentity(request.ID) || !strings.HasPrefix(request.Operation, "review-") || len(request.Members) == 0 || len(request.Payload) == 0 {
			pre.Valid = false
			preCause = apiError(api.CodeInvalidRequest, "invalid publication identity or members")
		} else {
			var err error
			digest, err = payloadDigest(request.Payload)
			if err != nil {
				pre.Valid = false
				preCause = apiError(api.CodeInvalidRequest, "invalid publication material")
			}
		}
	}
	if pre.RosterOk && pre.Valid {
		ids = make([]string, 0, len(request.Members))
		seen := make(map[string]bool, len(request.Members))
		for _, member := range request.Members {
			if !api.ValidIdentity(member.TaskID) || seen[member.TaskID] || member.Revision == 0 || member.Generation == 0 {
				pre.MembersValid = false
				preCause = apiError(api.CodeInvalidRequest, "invalid publication member version")
				break
			}
			seen[member.TaskID] = true
			ids = append(ids, member.TaskID)
		}
	}
	if _, err := p.decidePrepareNew(pre, preCause); err != nil {
		return outcome{err: err}
	}
	value := api.Publication{PublicationPrepare: request, Digest: digest, Approvals: map[string]api.PublicationApproval{}, CreatedAt: p.server.now()}
	err := p.boardTransaction(board.LockScope{Tasks: ids, Groups: []string{serviceGroup}}, func(tx *board.Transaction) error {
		existing, err := p.readPublication(request.ID)
		if err == nil {
			oldDigest, oldErr := payloadDigest(existing.PublicationPrepare)
			newDigest, newErr := payloadDigest(request)
			sameMaterial := oldErr == nil && newErr == nil && oldDigest == newDigest
			if err := p.decidePrepareRetry(existing, sameMaterial); err != nil {
				return err
			}
			value = existing
			return nil
		}
		if !api.IsCode(err, api.CodeNotFound) {
			return err
		}
		ev := reviewpublication.Prepare{
			Valid:           true,
			RosterOk:        true,
			MembersValid:    true,
			MembersRevMatch: true,
			MembersStanding: true,
		}
		var cause error
		for _, member := range request.Members {
			snapshot, err := tx.Expect(member.TaskID, "", member.Revision)
			if err != nil {
				ev.MembersRevMatch = false
				cause = err
				break
			}
			claim, found, err := p.readClaim(member.TaskID)
			if err != nil {
				return err
			}
			standing, err := p.standing(claim, found, member.Generation)
			if err != nil {
				return err
			}
			if !claimedState(snapshot.Entry.State) || !standing {
				ev.MembersStanding = false
				cause = apiError(api.CodeLeaseInvalid, "publication member is not the observed execution")
				break
			}
		}
		status, err := p.decidePrepareNew(ev, cause)
		if err != nil {
			return err
		}
		value.Status = status
		return stageJSON(tx, publicationName(request.ID), value)
	})
	return result(http.StatusOK, value, err)
}

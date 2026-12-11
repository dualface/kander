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
	if !publicationIsPrepared(&value) {
		stepPublication(projectPublication(&value, ""), reviewpublication.ValidateMember{RevMatch: true, Standing: true, ApprovalMatch: true})
		return apiError(api.CodeRevisionConflict, "publication is no longer prepared")
	}
	if len(value.Members) == 0 {
		return apiError(api.CodeEvidenceIncomplete, "publication has no members")
	}
	for _, member := range value.Members {
		st := projectPublication(&value, member.TaskID)
		if _, err := tx.Expect(member.TaskID, "", member.Revision); err != nil {
			stepPublication(st, reviewpublication.ValidateMember{RevMatch: false, Standing: true, ApprovalMatch: true})
			return err
		}
		claim, found, err := p.readClaim(member.TaskID)
		if err != nil {
			return err
		}
		standing, err := p.standing(claim, found, member.Generation)
		if err != nil {
			return err
		}
		if !standing {
			stepPublication(st, reviewpublication.ValidateMember{RevMatch: true, Standing: false, ApprovalMatch: true})
			return apiError(api.CodeLeaseInvalid, "publication member execution changed")
		}
		approval, approved := value.Approvals[member.TaskID]
		approvalMatch := approved && approval.Digest == value.Digest && approval.Revision == member.Revision && approval.Generation == member.Generation && approval.ClientID == claim.ClientID && approval.ExecutionID == claim.ExecutionID
		if _, ok := stepPublication(st, reviewpublication.ValidateMember{RevMatch: true, Standing: standing, ApprovalMatch: approvalMatch}); !ok {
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
		if _, ok := stepPublication(st, reviewpublication.Confirm{DigestMatch: digestMatch, MemberMatch: true, RevMatch: true, HolderOk: true, GenMatch: true, SameApproval: true}); !ok {
			return outcome{err: apiError(api.CodeRevisionConflict, "publication material changed or was published")}
		}
		var member *api.PublicationMember
		for i := range value.Members {
			if value.Members[i].TaskID == request.TaskID {
				member = &value.Members[i]
				break
			}
		}
		memberMatch := member != nil && member.Revision == request.Revision && member.Generation == request.Generation
		if _, ok := stepPublication(st, reviewpublication.Confirm{DigestMatch: true, MemberMatch: memberMatch, RevMatch: true, HolderOk: true, GenMatch: true, SameApproval: true}); !ok {
			return outcome{err: apiError(api.CodeEvidenceIncomplete, "confirmation does not match the prepared version")}
		}
		err = p.boardTransaction(board.LockScope{Tasks: []string{request.TaskID}, Groups: []string{serviceGroup}}, func(tx *board.Transaction) error {
			if _, err := tx.Expect(request.TaskID, "", request.Revision); err != nil {
				stepPublication(st, reviewpublication.Confirm{DigestMatch: true, MemberMatch: true, RevMatch: false, HolderOk: true, GenMatch: true, SameApproval: true})
				return err
			}
			claim, err := p.requireHolder(request.TaskID, holderOf(r))
			if err != nil {
				stepPublication(st, reviewpublication.Confirm{DigestMatch: true, MemberMatch: true, RevMatch: true, HolderOk: false, GenMatch: true, SameApproval: true})
				return err
			}
			genMatch := claim.Generation == request.Generation
			if !genMatch {
				stepPublication(st, reviewpublication.Confirm{DigestMatch: true, MemberMatch: true, RevMatch: true, HolderOk: true, GenMatch: false, SameApproval: true})
				return apiError(api.CodeLeaseInvalid, "confirmation execution changed")
			}
			old, exists := value.Approvals[request.TaskID]
			sameApproval := exists && old.Revision == request.Revision && old.Generation == request.Generation && old.Digest == request.Digest && old.ClientID == claim.ClientID && old.ExecutionID == claim.ExecutionID
			next, ok := stepPublication(st, reviewpublication.Confirm{
				DigestMatch:  digestMatch,
				MemberMatch:  memberMatch,
				RevMatch:     true,
				HolderOk:     true,
				GenMatch:     genMatch,
				SameApproval: sameApproval,
			})
			if !ok {
				return apiError(api.CodeRevisionConflict, "publication member already confirmed with different approval")
			}
			if st.Approved && sameApproval {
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
	if !rosterOk {
		p.decidePrepareNew(true, false, true, true, true)
		return outcome{err: rosterErr}
	}
	valid := api.ValidIdentity(request.ID) && strings.HasPrefix(request.Operation, "review-") && len(request.Members) > 0 && len(request.Payload) > 0
	if !valid {
		p.decidePrepareNew(false, true, true, true, true)
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid publication identity or members")}
	}
	digest, err := payloadDigest(request.Payload)
	if err != nil {
		p.decidePrepareNew(false, true, true, true, true)
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid publication material")}
	}
	ids, seen := []string{}, map[string]bool{}
	for _, member := range request.Members {
		if !api.ValidIdentity(member.TaskID) || seen[member.TaskID] || member.Revision == 0 || member.Generation == 0 {
			p.decidePrepareNew(true, true, false, true, true)
			return outcome{err: apiError(api.CodeInvalidRequest, "invalid publication member version")}
		}
		seen[member.TaskID] = true
		ids = append(ids, member.TaskID)
	}
	value := api.Publication{PublicationPrepare: request, Digest: digest, Approvals: map[string]api.PublicationApproval{}, CreatedAt: p.server.now()}
	err = p.boardTransaction(board.LockScope{Tasks: ids, Groups: []string{serviceGroup}}, func(tx *board.Transaction) error {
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
		for _, member := range request.Members {
			snapshot, err := tx.Expect(member.TaskID, "", member.Revision)
			if err != nil {
				p.decidePrepareNew(true, true, true, false, true)
				return err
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
				p.decidePrepareNew(true, true, true, true, false)
				return apiError(api.CodeLeaseInvalid, "publication member is not the observed execution")
			}
		}
		status, ok := p.decidePrepareNew(true, true, true, true, true)
		if !ok {
			return apiError(api.CodeInternal, "publication prepare refused")
		}
		value.Status = status
		return stageJSON(tx, publicationName(request.ID), value)
	})
	return result(http.StatusOK, value, err)
}

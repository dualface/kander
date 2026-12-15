package server

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
)

const (
	rosterKindPublication = "publication"
	rosterKindIntegration = "integration"
)

var (
	maxRosterParts        uint64 = 64
	maxRosterProjectDirs         = 256
	maxRosterProjectBytes int64  = 64 << 20

	rosterStepFunc = rosterassembly.Step
)

type integrationRosterHead struct {
	Group, Client, Actor, Execution string
	Generation, Count, Next         uint64
	LastMember                      string
}

func rosterAllows(event rosterassembly.Event) bool {
	_, ok := rosterStepFunc(rosterassembly.State{}, event, rosterassembly.Params{MaxCount: api.RosterPartLimit + 1})
	return ok
}

func checkRosterPartCount(count uint64) error {
	if !rosterAllows(rosterassembly.Quota{
		PartsInBound: count <= maxRosterParts,
		DirsInBound:  true,
		BytesInBound: true,
	}) {
		return apiError(api.CodeQuotaExceeded, "staged roster exceeds maximum part count")
	}
	return nil
}

func marshalRosterJSON(value any) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func (p *project) checkRosterProjectQuotaTx(r *board.ReadTx, kind, subjectKey string, count uint64, addedBytes, replacedBytes int64) error {
	usage, err := r.RosterQuotaUsage(kind, subjectKey)
	if err != nil {
		return err
	}
	nextDirs := int(usage.ProjectDirs)
	if !usage.TargetExists {
		nextDirs++
	}
	baseBytes := max(int64(0), usage.ProjectBytes-replacedBytes)
	bytesInBound := maxRosterProjectBytes >= 0 && addedBytes >= 0 &&
		addedBytes <= maxRosterProjectBytes &&
		baseBytes <= maxRosterProjectBytes-addedBytes
	if !rosterAllows(rosterassembly.Quota{
		PartsInBound: count <= maxRosterParts,
		DirsInBound:  nextDirs <= maxRosterProjectDirs,
		BytesInBound: bytesInBound,
	}) {
		return apiError(api.CodeQuotaExceeded, "project staged roster quota exceeded")
	}
	return nil
}

func validRosterDigest(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func rosterDirectory(target, digest, group string, h holder) (string, error) {
	hash, ok := strings.CutPrefix(target, "i-")
	if !ok || !validRosterDigest(hash) || !validRosterDigest(digest) || !board.ValidTaskGroup(group) || !api.ValidIdentity(h.clientID) || h.generation == 0 {
		return "", apiError(api.CodeInvalidRequest, "invalid integration roster subject")
	}
	return "integration-rosters/" + target + "/" + digest + "/" + group + "/" + tokenHash(h.clientID) + "/" + strconv.FormatUint(h.generation, 10), nil
}

func (p *project) storeIntegrationPart(target, digest string, part api.IntegrationRosterPart, h holder) error {
	subject, err := rosterDirectory(target, digest, part.GroupID, h)
	if err != nil {
		return err
	}
	if err := checkRosterPartCount(part.Count); err != nil {
		return err
	}
	size := rosterassembly.PartSize{Members: uint64(min(len(part.Members), api.RosterPartLimit+1)),
		Edges: uint64(min(len(part.Edges), api.RosterPartLimit+1))}
	if !rosterAllows(size) || part.Index >= part.Count || !api.ValidIdentity(part.ExecutionID) || !api.ValidIdentity(part.ActorExecutionID) {
		return apiError(api.CodeInvalidRequest, "invalid integration roster part")
	}
	if err := p.lockBoard(); err != nil {
		return err
	}
	defer p.unlockBoard()
	return p.writeTx(context.Background(), func(tx *board.Tx) error {
		actor, err := p.requireGroupTx(&tx.ReadTx, part.GroupID, h)
		if err != nil {
			return err
		}
		if actor.ExecutionID != part.ActorExecutionID {
			return apiError(api.CodeLeaseInvalid, "integration roster belongs to another coordinator execution")
		}
		var head integrationRosterHead
		var oldHeadBytes int64
		storedHead, found, err := tx.GetRosterPart(rosterKindIntegration, subject, board.RosterHeadPartIndex)
		if err != nil {
			return err
		}
		if found {
			oldHeadBytes = int64(len(storedHead.Payload))
			if err := json.Unmarshal(storedHead.Payload, &head); err != nil {
				return errors.Join(errors.New("control record "+subject+"/head.json is damaged"), err)
			}
		} else {
			head = integrationRosterHead{Group: part.GroupID, Client: h.clientID, Actor: actor.ExecutionID,
				Execution: part.ExecutionID, Generation: actor.Generation, Count: part.Count}
		}
		if !rosterAllows(rosterassembly.SameSubject{Group: head.Group == part.GroupID, Client: head.Client == h.clientID,
			Actor: head.Actor == actor.ExecutionID, Execution: head.Execution == part.ExecutionID,
			Generation: head.Generation == actor.Generation, Count: head.Count == part.Count}) {
			return apiError(api.CodeIdempotencyMismatch, "integration roster subject changed")
		}
		if part.Index < head.Next {
			storedPart, partFound, err := tx.GetRosterPart(rosterKindIntegration, subject, int(part.Index))
			if err != nil {
				return err
			}
			var old api.IntegrationRosterPart
			if partFound {
				if err := json.Unmarshal(storedPart.Payload, &old); err != nil {
					return errors.Join(errors.New("control record "+subject+"/parts/"+strconv.FormatUint(part.Index, 10)+".json is damaged"), err)
				}
			}
			if !rosterAllows(rosterassembly.Repeat{Stored: partFound, Identical: slices.Equal(old.Members, part.Members) && slices.Equal(old.Edges, part.Edges)}) {
				return apiError(api.CodeIdempotencyMismatch, "integration roster part changed")
			}
			return nil
		}
		last := head.LastMember
		ordered := true
		for _, member := range part.Members {
			if member.TaskID <= last {
				ordered = false
			}
			if err := validIntegrationMember(member); err != nil {
				return err
			}
			last = member.TaskID
		}
		if !rosterAllows(rosterassembly.Append{NextIndex: part.Index == head.Next, InRange: part.Index < head.Count, Ordered: ordered}) {
			return apiError(api.CodeInvalidRequest, "integration roster parts and their distinct members must be appended in order")
		}
		head.Next++
		head.LastMember = last
		partPayload, err := marshalRosterJSON(part)
		if err != nil {
			return err
		}
		headPayload, err := marshalRosterJSON(head)
		if err != nil {
			return err
		}
		if err := p.checkRosterProjectQuotaTx(&tx.ReadTx, rosterKindIntegration, subject, part.Count, int64(len(partPayload)+len(headPayload)), oldHeadBytes); err != nil {
			return err
		}
		if err := tx.PutRosterPart(rosterKindIntegration, subject, int(part.Index), partPayload); err != nil {
			return err
		}
		return tx.PutRosterPart(rosterKindIntegration, subject, board.RosterHeadPartIndex, headPayload)
	})
}

func (p *project) readIntegrationRoster(target, digest string, in api.IntegrationRequest, h holder) (api.IntegrationRequest, error) {
	subject, err := rosterDirectory(target, digest, in.GroupID, h)
	if err != nil {
		return in, err
	}
	if target != api.IntegrationID(in.TargetRef) || len(in.Members) != 0 || len(in.Edges) != 0 {
		return in, apiError(api.CodeInvalidRequest, "roster claim requires its bound target and no inline members or edges")
	}
	if err := p.lockBoard(); err != nil {
		return in, err
	}
	defer p.unlockBoard()
	err = p.readTx(context.Background(), func(r *board.ReadTx) error {
		storedHead, found, err := r.GetRosterPart(rosterKindIntegration, subject, board.RosterHeadPartIndex)
		if err != nil {
			return err
		}
		var head integrationRosterHead
		if found {
			if err := json.Unmarshal(storedHead.Payload, &head); err != nil {
				return errors.Join(errors.New("control record "+subject+"/head.json is damaged"), err)
			}
		}
		if !rosterAllows(rosterassembly.Ready{Stored: found, Nonempty: head.Count != 0, Complete: head.Next == head.Count}) {
			return apiError(api.CodeRosterIncomplete, "integration roster has missing parts")
		}
		for i := range head.Next {
			storedPart, partFound, err := r.GetRosterPart(rosterKindIntegration, subject, int(i))
			if err != nil {
				return err
			}
			var part api.IntegrationRosterPart
			if partFound {
				if err := json.Unmarshal(storedPart.Payload, &part); err != nil {
					return errors.Join(errors.New("control record "+subject+"/parts/"+strconv.FormatUint(i, 10)+".json is damaged"), err)
				}
			}
			same := partFound && part.GroupID == head.Group && part.ActorExecutionID == head.Actor && part.ExecutionID == head.Execution
			if !rosterAllows(rosterassembly.PartBinding{Index: part.Index == i, Count: part.Count == head.Count, Subject: same}) {
				return apiError(api.CodeEvidenceIncomplete, "integration roster part is missing or inconsistent")
			}
			in.Members = append(in.Members, part.Members...)
			in.Edges = append(in.Edges, part.Edges...)
		}
		actual, err := api.IntegrationRosterDigest(in)
		if err != nil {
			return err
		}
		subjectMatch := head.Client == h.clientID && head.Generation == h.generation && head.Group == in.GroupID &&
			head.Actor == in.ActorExecutionID && head.Execution == in.ExecutionID
		if !rosterAllows(rosterassembly.Claim{Digest: actual == digest, Subject: subjectMatch}) {
			return apiError(api.CodeEvidenceIncomplete, "integration roster does not bind this request")
		}
		return nil
	})
	return in, err
}

func (p *project) readIntegrationClaimReceipt(scope receiptScope, operation string) (receipt, bool, error) {
	rec, found, err := p.readReceipt(scope.receipt(operation).key())
	if err != nil || found {
		return rec, found, err
	}
	return p.readReceipt(legacyReceipt(scope.key).key())
}

func (p *project) replayIntegrationRosterInput(scope receiptScope, target, digest string, in api.IntegrationRequest, h holder) (api.IntegrationRequest, bool, error) {
	if _, err := rosterDirectory(target, digest, in.GroupID, h); err != nil {
		return in, false, nil
	}
	if target != api.IntegrationID(in.TargetRef) || len(in.Members) != 0 || len(in.Edges) != 0 || !api.ValidIdentity(scope.key) {
		return in, false, nil
	}
	if err := p.lockBoard(); err != nil {
		return in, false, err
	}
	defer p.unlockBoard()
	if p.info.Remote == "" {
		return in, false, nil
	}
	operation := "integration-claim:" + target
	rec, found, err := p.readIntegrationClaimReceipt(scope, operation)
	if err != nil || !found || rec.Status != receiptDone || rec.HTTP != http.StatusOK || rec.Key != scope.key || rec.Operation != operation {
		return in, false, err
	}
	var grant api.IntegrationGrant
	if err := json.Unmarshal(rec.Body, &grant); err != nil {
		return in, false, nil
	}
	reconstructed := in
	reconstructed.Members = grant.Integration.Request.Members
	reconstructed.Edges = grant.Integration.Request.Edges
	actual, err := api.IntegrationRosterDigest(reconstructed)
	if err != nil {
		return in, false, nil
	}
	subject := grant.Integration.ID == target &&
		grant.Integration.ClientID == h.clientID &&
		grant.Integration.AuthorityGeneration == h.generation &&
		grant.Integration.Request.GroupID == in.GroupID &&
		grant.Integration.Request.ActorExecutionID == in.ActorExecutionID &&
		grant.Integration.Request.ExecutionID == in.ExecutionID
	if !rosterAllows(rosterassembly.Claim{Digest: actual == digest, Subject: subject}) {
		return in, false, nil
	}
	if requestDigest(operation, reconstructed) != rec.Digest {
		return in, false, nil
	}
	return reconstructed, true, nil
}

func requireRosterProtocol(r *http.Request) error {
	peer, _ := strconv.Atoi(r.Header.Get(api.HeaderProtocol))
	if peer < 8 {
		return apiError(api.CodeProtocolIncompatible, "bounded rosters require protocol 8")
	}
	return nil
}

func (s *Server) integrationRosterRoutes(mux *routeTable, base string) {
	const suffix = "/rosters/{roster}"
	s.projectRoute(mux, "POST "+base+suffix+"/parts", func(p *project, r *http.Request) outcome {
		if err := requireRosterProtocol(r); err != nil {
			return outcome{err: err}
		}
		var part api.IntegrationRosterPart
		if err := decode(r, &part); err != nil {
			return outcome{err: err}
		}
		return result(http.StatusOK, struct{}{}, p.storeIntegrationPart(r.PathValue("integration"), r.PathValue("roster"), part, holderOf(r)))
	})
	s.projectRoute(mux, "POST "+base+suffix+"/claim", func(p *project, r *http.Request) outcome {
		if err := requireRosterProtocol(r); err != nil {
			return outcome{err: err}
		}
		var input api.IntegrationRequest
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		id, digest, h := r.PathValue("integration"), r.PathValue("roster"), holderOf(r)
		scope := scopeOf(r)
		reconstructed, replayed, err := p.replayIntegrationRosterInput(scope, id, digest, input, h)
		if err != nil {
			return outcome{err: err}
		}
		if replayed {
			return p.claimIntegration(scope, id, reconstructed, h)
		}
		input, err = p.readIntegrationRoster(id, digest, input, h)
		if err != nil {
			return outcome{err: err}
		}
		return p.claimIntegration(scope, id, input, h)
	})
}

package server

import (
	"net/http"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
)

func publicationRosterDir(id, client string, binding api.PublicationRosterBinding) (string, error) {
	if !api.ValidIdentity(id) || !api.ValidIdentity(client) || !validRosterDigest(binding.Digest) || binding.Count == 0 {
		return "", apiError(api.CodeInvalidRequest, "invalid publication roster subject")
	}
	return filepath.Join("publication-rosters", tokenHash(id), tokenHash(client), binding.Digest), nil
}

func (s *Server) publicationRosterRoute(mux *routeTable, base string) {
	s.projectRoute(mux, "POST "+base+"/{publication}/roster-parts", func(p *project, r *http.Request) outcome {
		var part api.PublicationRosterPart
		if err := decode(r, &part); err != nil {
			return outcome{err: err}
		}
		peer, _ := strconv.Atoi(r.Header.Get(api.HeaderProtocol))
		if peer < 8 {
			return outcome{err: apiError(api.CodeProtocolIncompatible, "publication roster parts require protocol 8")}
		}
		err := p.storePublicationPart(r.PathValue("publication"), holderOf(r).clientID, part)
		return result(http.StatusOK, struct{}{}, err)
	})
}

func (p *project) storePublicationPart(id, client string, part api.PublicationRosterPart) error {
	dir, err := publicationRosterDir(id, client, part.PublicationRosterBinding)
	if err != nil {
		return err
	}
	if err := checkRosterPartCount(part.Count); err != nil {
		return err
	}
	sizeOK := rosterAllows(rosterassembly.PartSize{Members: uint64(min(len(part.Members), api.RosterPartLimit+1))})
	if !rosterAllows(rosterassembly.PublicationPage{Size: sizeOK, InRange: part.Index < part.Count, Last: part.Index+1 == part.Count, Full: len(part.Members) == api.RosterPartLimit}) {
		return apiError(api.CodeInvalidRequest, "invalid publication roster part")
	}
	if err := p.lockBoard(); err != nil {
		return err
	}
	defer p.unlockBoard()
	path := rosterPartName(dir, part.Index)
	var old api.PublicationRosterPart
	found, err := readJSON(p.root, servicePath(path), &old)
	if err != nil {
		return err
	}
	if found {
		if !rosterAllows(rosterassembly.Repeat{Stored: found, Identical: old.PublicationRosterBinding == part.PublicationRosterBinding && old.Index == part.Index && slices.Equal(old.Members, part.Members)}) {
			return apiError(api.CodeIdempotencyMismatch, "publication roster part changed")
		}
		return nil
	}
	ids := make([]string, 0, len(part.Members))
	for _, m := range part.Members {
		if !api.ValidIdentity(m.TaskID) || m.Generation == 0 || m.Revision == 0 {
			return apiError(api.CodeInvalidRequest, "invalid publication member version")
		}
		ids = append(ids, m.TaskID)
	}
	partBytes, err := stagedJSONSize(part)
	if err != nil {
		return err
	}
	if err := p.checkRosterProjectQuota(dir, part.Count, partBytes, 0); err != nil {
		return err
	}
	return p.boardTransaction(board.LockScope{Tasks: ids, Groups: []string{serviceGroup}}, func(tx *board.Transaction) error {
		for _, m := range part.Members {
			if _, err := tx.Expect(m.TaskID, "", m.Revision); err != nil {
				return err
			}
			c, found, err := p.readClaim(m.TaskID)
			if err != nil {
				return err
			}
			standing, err := p.standing(c, found, m.Generation)
			if err != nil {
				return err
			}
			if !standing {
				return apiError(api.CodeLeaseInvalid, "publication member execution changed")
			}
		}
		return stageJSON(tx, path, part)
	})
}

func (p *project) readPublicationRoster(in api.PublicationPrepare, client string) (api.PublicationPrepare, error) {
	binding := *in.Roster
	dir, err := publicationRosterDir(in.ID, client, binding)
	if err != nil {
		return in, err
	}
	in.Roster = nil
	for i := range binding.Count {
		var part api.PublicationRosterPart
		found, err := readJSON(p.root, servicePath(rosterPartName(dir, i)), &part)
		if err != nil {
			return in, err
		}
		if !found {
			return in, apiError(api.CodeRosterIncomplete, "publication roster has missing parts")
		}
		if !rosterAllows(rosterassembly.PartBinding{Index: part.Index == i, Count: part.Count == binding.Count, Subject: part.Digest == binding.Digest}) {
			return in, apiError(api.CodeEvidenceIncomplete, "publication roster part does not bind this request")
		}
		in.Members = append(in.Members, part.Members...)
	}
	digest, err := api.PublicationRosterDigest(in)
	if err != nil {
		return in, err
	}
	if !rosterAllows(rosterassembly.Material{Digest: digest == binding.Digest}) {
		return in, apiError(api.CodeEvidenceIncomplete, "publication roster does not bind the requested operation and material")
	}
	return in, nil
}

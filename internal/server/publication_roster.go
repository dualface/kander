package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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
	return "publication-rosters/" + tokenHash(id) + "/" + tokenHash(client) + "/" + binding.Digest, nil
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
	subject, err := publicationRosterDir(id, client, part.PublicationRosterBinding)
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
	return p.writeTx(context.Background(), func(tx *board.Tx) error {
		stored, found, err := tx.GetRosterPart(rosterKindPublication, subject, int(part.Index))
		if err != nil {
			return err
		}
		if found {
			var old api.PublicationRosterPart
			if err := json.Unmarshal(stored.Payload, &old); err != nil {
				return errors.Join(errors.New("control record "+subject+"/parts/"+strconv.FormatUint(part.Index, 10)+".json is damaged"), err)
			}
			if !rosterAllows(rosterassembly.Repeat{Stored: found, Identical: old.PublicationRosterBinding == part.PublicationRosterBinding && old.Index == part.Index && slices.Equal(old.Members, part.Members)}) {
				return apiError(api.CodeIdempotencyMismatch, "publication roster part changed")
			}
			return nil
		}
		for _, m := range part.Members {
			if !api.ValidIdentity(m.TaskID) || m.Generation == 0 || m.Revision == 0 {
				return apiError(api.CodeInvalidRequest, "invalid publication member version")
			}
		}
		partPayload, err := marshalRosterJSON(part)
		if err != nil {
			return err
		}
		if err := p.checkRosterProjectQuotaTx(&tx.ReadTx, rosterKindPublication, subject, part.Count, int64(len(partPayload)), 0); err != nil {
			return err
		}
		for _, m := range part.Members {
			if _, err := tx.Expect(m.TaskID, "", m.Revision); err != nil {
				return err
			}
			c, found, err := p.readClaimTx(&tx.ReadTx, m.TaskID)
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
		return tx.PutRosterPart(rosterKindPublication, subject, int(part.Index), partPayload)
	})
}

func (p *project) readPublicationRoster(in api.PublicationPrepare, client string) (api.PublicationPrepare, error) {
	binding := *in.Roster
	subject, err := publicationRosterDir(in.ID, client, binding)
	if err != nil {
		return in, err
	}
	in.Roster = nil
	err = p.readTx(context.Background(), func(r *board.ReadTx) error {
		for i := range binding.Count {
			stored, found, err := r.GetRosterPart(rosterKindPublication, subject, int(i))
			if err != nil {
				return err
			}
			if !found {
				return apiError(api.CodeRosterIncomplete, "publication roster has missing parts")
			}
			var part api.PublicationRosterPart
			if err := json.Unmarshal(stored.Payload, &part); err != nil {
				return errors.Join(errors.New("control record "+subject+"/parts/"+strconv.FormatUint(i, 10)+".json is damaged"), err)
			}
			if !rosterAllows(rosterassembly.PartBinding{Index: part.Index == i, Count: part.Count == binding.Count, Subject: part.Digest == binding.Digest}) {
				return apiError(api.CodeEvidenceIncomplete, "publication roster part does not bind this request")
			}
			in.Members = append(in.Members, part.Members...)
		}
		digest, err := api.PublicationRosterDigest(in)
		if err != nil {
			return err
		}
		if !rosterAllows(rosterassembly.Material{Digest: digest == binding.Digest}) {
			return apiError(api.CodeEvidenceIncomplete, "publication roster does not bind the requested operation and material")
		}
		return nil
	})
	return in, err
}

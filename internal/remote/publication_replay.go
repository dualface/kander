package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/fs"
	checks "github.com/dualface/kander/v2/internal/statemachine/clientpublicationchecks"
)

// historyPath is the replay record of one operation and its logical material.
// replay is the operation name for every operation except aggregate, so
// existing records keep their names.
func (s *Session) historyPath(replay string, logical json.RawMessage) (string, error) {
	data, err := json.Marshal(struct {
		Operation string
		Material  json.RawMessage
	}{replay, logical})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	root, err := s.LocalDataRoot()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "review-operations")
	if err := fs.EnsurePrivateDirectory(s.Home, dir, true); err != nil {
		return "", err
	}
	return filepath.Join(dir, hex.EncodeToString(sum[:])+".json"), nil
}

// publicationHistory keys the replay record by replay and the replay identity
// of the material.
func (s *Session) publicationHistory(operation, replay string, raw json.RawMessage, add string) (ids []string, err error) {
	logical, err := replayIdentity(operation, raw)
	if err != nil {
		return nil, err
	}
	path, err := s.historyPath(replay, logical)
	if err != nil {
		return nil, err
	}
	return s.lockedPublicationHistory(path, add)
}

// Both key formats use the same lock and length bound. Reading legacy
// material releases that lock before any migration to the current key.
func (s *Session) lockedPublicationHistory(path, add string) ([]string, error) {
	file, err := fs.OpenLockFile(s.Home, path+".lock")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	lock, err := fs.LockExclusive(file)
	if err != nil {
		return nil, err
	}
	defer lock.Unlock()
	previous, found, err := fs.ReadRegularFileIfExists(s.Home, path)
	if err != nil {
		return nil, err
	}
	var ids []string
	valid := !found || json.Unmarshal(previous, &ids) == nil
	decision, err := publicationDecision(checks.History{
		Count: uint64(len(ids)), Locked: true, Valid: valid, Add: add != "", Present: slices.Contains(ids, add),
	})
	if err != nil {
		return nil, err
	}
	switch decision {
	case checks.ResultReuse:
		return ids, nil
	case checks.ResultAppend:
		ids = append(ids, add)
		data, err := json.Marshal(ids)
		if err != nil {
			return nil, err
		}
		if err := fs.WriteTextAtomic(s.Home, path, string(data), true); err != nil {
			return nil, err
		}
	default:
		return nil, publicationConflict()
	}
	return ids, nil
}

// legacyPrepareHistory reads the replay record an earlier client keyed by the
// whole prepare material, version included. recorded is the version the run
// was created with, which is the version that client wrote into the key.
func (s *Session) legacyPrepareHistory(replay string, raw json.RawMessage, recorded string) ([]string, error) {
	legacy, err := withVersion(raw, recorded)
	if err != nil {
		return nil, err
	}
	logical, err := verificationIdentity("review-prepare", legacy)
	if err != nil {
		return nil, err
	}
	path, err := s.historyPath(replay, logical)
	if err != nil {
		return nil, err
	}
	return s.lockedPublicationHistory(path, "")
}

// completedReviewPublication recognizes a prior successful operation before
// looking at versions changed by that very publication or by a later executor.
// It returns only an immutable receipt, with the publication it names; it
// grants no new write authority. A nil proof means there is none. recorded is
// the version a prepared run was created with, and lets a prepare find the
// record of a client that keyed it by version; it is empty for other calls.
func (s *Session) completedReviewPublication(ctx context.Context, operation, replay string, raw json.RawMessage, recorded string) (*client.Claim, api.Publication, error) {
	logical, err := replayIdentity(operation, raw)
	if err != nil {
		return nil, api.Publication{}, err
	}
	ids, err := s.publicationHistory(operation, replay, raw, "")
	if err != nil {
		return nil, api.Publication{}, err
	}
	proof, publication, err := s.publishedAmong(ctx, operation, ids, logical)
	if err != nil {
		return nil, api.Publication{}, err
	}
	lookup, err := publicationDecision(checks.Legacy{Hit: proof != nil, Prepare: operation == "review-prepare", Recorded: recorded != ""})
	if err != nil {
		return nil, api.Publication{}, err
	}
	if lookup != checks.ResultAllow {
		return proof, publication, nil
	}
	ids, err = s.legacyPrepareHistory(replay, raw, recorded)
	if err != nil {
		return nil, api.Publication{}, err
	}
	proof, publication, err = s.publishedAmong(ctx, operation, ids, logical)
	if err != nil || proof == nil {
		return nil, api.Publication{}, err
	}
	// Later retries find it under the current key without this lookup.
	if _, err := s.publicationHistory(operation, replay, raw, proof.PublicationID); err != nil {
		return nil, api.Publication{}, err
	}
	return proof, publication, nil
}

// publishedAmong returns the newest published publication of ids. Every
// recorded publication must carry the replay identity of logical.
func (s *Session) publishedAmong(ctx context.Context, operation string, ids []string, logical json.RawMessage) (*client.Claim, api.Publication, error) {
	for _, id := range slices.Backward(ids) {
		publication, err := s.Project.Publication(ctx, id)
		if api.IsCode(err, api.CodeNotFound) {
			continue
		}
		if err != nil {
			return nil, api.Publication{}, err
		}
		material, materialErr := replayIdentity(operation, publication.Payload)
		decision, err := publicationDecision(checks.Candidate{
			SameOperation: publication.Operation == operation, SameMaterial: materialErr == nil && bytes.Equal(material, logical), Published: publication.Status == "published",
		})
		if err != nil {
			return nil, api.Publication{}, err
		}
		switch decision {
		case checks.ResultSkip:
			continue
		case checks.ResultReplay:
			return &client.Claim{PublicationID: id, PublicationPayload: publication.Payload}, publication, nil
		default:
			return nil, api.Publication{}, publicationConflict()
		}
	}
	return nil, api.Publication{}, nil
}

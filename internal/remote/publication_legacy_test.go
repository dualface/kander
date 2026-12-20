package remote

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
	checks "github.com/dualface/kander/v2/internal/statemachine/clientpublicationchecks"
)

func publicationID(operation string, raw json.RawMessage, members []api.PublicationMember) (string, error) {
	identity, err := json.Marshal(struct {
		Operation string
		Payload   json.RawMessage
		Members   []api.PublicationMember
	}{operation, raw, members})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(identity)
	return "review-" + hex.EncodeToString(digest[:]), nil
}

func (s *Session) freezePublicationMaterial(operation string, raw json.RawMessage, members []api.PublicationMember) (json.RawMessage, error) {
	logical, err := verificationIdentity(operation, raw)
	if err != nil {
		return nil, err
	}
	identity, err := json.Marshal(struct {
		Operation string
		Payload   json.RawMessage
		Members   []api.PublicationMember
	}{operation, logical, members})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(identity)
	root, err := s.LocalDataRoot()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "review-material")
	if err := fs.EnsurePrivateDirectory(s.Home, dir, true); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
	var frozen json.RawMessage
	err = withExclusiveLock(s.Home, path+".lock", func() error {
		previous, found, err := fs.ReadRegularFileIfExists(s.Home, path)
		if err != nil {
			return err
		}
		same := false
		if found {
			old, err := verificationIdentity(operation, previous)
			same = err == nil && bytes.Equal(old, logical)
		}
		decision, err := publicationDecision(checks.Material{Locked: true, Found: found, Same: same})
		if err != nil {
			return err
		}
		switch decision {
		case checks.ResultReuse:
			frozen = json.RawMessage(previous)
			return nil
		case checks.ResultFreeze:
		default:
			return publicationConflict()
		}
		if err := fs.WriteTextAtomic(s.Home, path, string(raw), false); err != nil {
			return err
		}
		frozen = raw
		return nil
	})
	return frozen, err
}

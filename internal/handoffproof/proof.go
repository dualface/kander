package handoffproof

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
)

func PublicKeyPath(data, project, client string) string {
	id := sha256.Sum256([]byte(client))
	return filepath.Join(data, "handoff-hosts", project, hex.EncodeToString(id[:])+".pub")
}

type Subject struct {
	Project, Host, Task, Execution string
	Generation                     uint64
}

func (s Subject) message(operation, key string, payload any) ([]byte, error) {
	return json.Marshal(struct {
		Domain, Operation, Key string
		Subject                Subject
		Payload                any
	}{"kander.shared-worktree.v1", operation, key, s, payload})
}

func (s Subject) Sign(private ed25519.PrivateKey, operation, key string, payload any) string {
	message, err := s.message(operation, key, payload)
	if err != nil || len(private) != ed25519.PrivateKeySize {
		return ""
	}
	return hex.EncodeToString(ed25519.Sign(private, message))
}

func (s Subject) Verify(public ed25519.PublicKey, operation, key string, payload any, signature string) bool {
	message, err := s.message(operation, key, payload)
	if err != nil || len(public) != ed25519.PublicKeySize || len(signature) != 2*ed25519.SignatureSize {
		return false
	}
	raw, err := hex.DecodeString(signature)
	return err == nil && ed25519.Verify(public, message, raw)
}

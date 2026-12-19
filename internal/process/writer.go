package process

import (
	"crypto/ed25519"

	"github.com/dualface/kander/v2/internal/handoffproof"
)

type WriterReceipt struct {
	Subject  handoffproof.Subject `json:"subject"`
	Worktree string               `json:"worktree"`
	Attempt  string               `json:"attempt"`
	Tip      string               `json:"tip"`
	Proof    string               `json:"proof,omitempty"`
}

type WriterSink struct {
	Home, Path string
	Key        ed25519.PrivateKey
	Receipt    WriterReceipt
}

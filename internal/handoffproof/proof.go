package handoffproof

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

func Sign(secret, operation, worktree, to, commit string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("shared-worktree\x00" + operation + "\x00" + worktree + "\x00" + to + "\x00" + commit))
	return hex.EncodeToString(mac.Sum(nil))
}

package remote

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
)

// EnvDigestKeyName is the private file in the client home that holds the key of the
// environment digests of worker.json. Without the key a digest does not tell a value, so a
// worker.json someone shares does not let a reader try the values of a low-entropy variable.
const EnvDigestKeyName = "env-digest.key"

const envDigestKeySize = 32

// envDigestKeyLabel is the message whose digest identifies the key.
const envDigestKeyLabel = "kander-env-digest-key"

// LoadEnvDigestKey reads the digest key of home. With create, a missing key is created once,
// exclusively: when another process created it first, its key is read. An existing file is never
// replaced, also when it holds no valid key.
func LoadEnvDigestKey(home string, create bool) ([]byte, error) {
	path := filepath.Join(home, EnvDigestKeyName)
	key, exists, err := readEnvDigestKey(home, path)
	if err != nil || exists || !create {
		if err == nil && !exists {
			err = fmt.Errorf("%s: %w", EnvDigestKeyName, os.ErrNotExist)
		}
		return key, err
	}
	if err := ensureHome(home); err != nil {
		return nil, err
	}
	fresh := make([]byte, envDigestKeySize)
	if _, err := rand.Read(fresh); err != nil {
		return nil, err
	}
	err = fs.WriteTextAtomicPrivate(home, path, hex.EncodeToString(fresh)+"\n", false)
	if err == nil {
		return fresh, nil
	}
	if !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	key, _, err = readEnvDigestKey(home, path)
	return key, err
}

func readEnvDigestKey(home, path string) ([]byte, bool, error) {
	data, exists, err := fs.ReadRegularFileIfExists(home, path)
	if err != nil || !exists {
		return nil, exists, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(key) != envDigestKeySize {
		return nil, true, fmt.Errorf("%s holds no valid key", EnvDigestKeyName)
	}
	return key, true, nil
}

// EnvDigest is the digest of one NAME=value entry: the first 8 bytes of its HMAC-SHA256 under
// key, in hex.
func EnvDigest(key []byte, entry string) string {
	return truncatedHMAC(key, entry, 8)
}

// EnvDigestKeyID identifies key without revealing it: the first 4 bytes of the HMAC-SHA256 of a
// fixed label, in hex.
func EnvDigestKeyID(key []byte) string {
	return truncatedHMAC(key, envDigestKeyLabel, 4)
}

func truncatedHMAC(key []byte, message string, size int) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil)[:size])
}

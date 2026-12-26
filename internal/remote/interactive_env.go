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
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

const InteractiveEnvName = "interactive-env.json"

const interactiveEnvSchema = 1

const (
	InteractiveEnvDoctor  = "doctor"
	InteractiveEnvInstall = "install"
	InteractiveEnvTUI     = "tui"
)

type InteractiveEnv struct {
	Schema     int       `json:"schema"`
	RecordedAt time.Time `json:"recorded_at"`

	Command string `json:"command"`

	CwdIsHome bool `json:"cwd_is_home"`

	Env []string `json:"env"`
}

var interactiveTerminal = func() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

func UseInteractiveTerminalForTest(isTerminal func() bool) (restore func()) {
	old := interactiveTerminal
	interactiveTerminal = isTerminal
	return func() { interactiveTerminal = old }
}

var executionVariables = []string{process.EnvExecutionID, process.EnvCoordinatorExecutionID, process.EnvStartOrder}

func InteractiveEnvRecordable() bool {
	for _, name := range executionVariables {
		if _, set := os.LookupEnv(name); set {
			return false
		}
	}
	return interactiveTerminal()
}

func RecordInteractiveEnv(home, command string) (bool, error) {
	if !InteractiveEnvRecordable() {
		return false, nil
	}
	snapshot := InteractiveEnv{
		Schema:     interactiveEnvSchema,
		RecordedAt: time.Now().UTC(),
		Command:    command,
		CwdIsHome:  cwdIsHome(),
		Env:        process.FilterResolvedEnvironment(os.Environ(), runtime.GOOS == "windows"),
	}
	if err := ensureHome(home); err != nil {
		return false, err
	}
	if err := writePrivateJSONLine(home, InteractiveEnvPath(home), snapshot); err != nil {
		return false, err
	}
	return true, nil
}

func InteractiveEnvPath(home string) string {
	return filepath.Join(home, InteractiveEnvName)
}

func cwdIsHome() bool {
	cwd, err := os.Getwd()
	if err != nil {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	return samePath(cwd, home)
}

func ReadInteractiveEnv(home string) (snapshot InteractiveEnv, ok bool, err error) {
	snapshot, exists, err := readJSONIfExists[InteractiveEnv](home, InteractiveEnvPath(home))
	if err != nil {
		if isJSONDecodeError(err) {
			return InteractiveEnv{}, false, fmt.Errorf("%s: %w", InteractiveEnvName, err)
		}
		return InteractiveEnv{}, false, err
	}
	if !exists {
		return InteractiveEnv{}, false, nil
	}
	if err := snapshot.validate(); err != nil {
		return InteractiveEnv{}, false, fmt.Errorf("%s: %w", InteractiveEnvName, err)
	}
	return snapshot, true, nil
}

func (s InteractiveEnv) validate() error {
	if s.Schema != interactiveEnvSchema {
		return fmt.Errorf("unknown schema %d", s.Schema)
	}
	if !slices.Contains([]string{InteractiveEnvDoctor, InteractiveEnvInstall, InteractiveEnvTUI}, s.Command) {
		return errors.New("unknown command")
	}
	if s.RecordedAt.IsZero() {
		return errors.New("no recording time")
	}
	path := false
	for _, entry := range s.Env {
		name, _, found := strings.Cut(entry, "=")
		if !found || name == "" {
			return errors.New("an entry without a name")
		}
		path = path || name == "PATH" || (runtime.GOOS == "windows" && strings.EqualFold(name, "PATH"))
	}
	if !path {
		return errors.New("no PATH")
	}
	return nil
}

func InteractiveEnvTooOpen(home string) (os.FileMode, bool) {
	if runtime.GOOS == "windows" {
		return 0, false
	}
	info, err := os.Lstat(InteractiveEnvPath(home))
	if err != nil || !info.Mode().IsRegular() {
		return 0, false
	}
	return info.Mode().Perm(), info.Mode().Perm()&0o077 != 0
}

const EnvDigestKeyName = "env-digest.key"

const envDigestKeySize = 32

const envDigestKeyLabel = "kander-env-digest-key"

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

func EnvDigest(key []byte, entry string) string {
	return truncatedHMAC(key, entry, 8)
}

func EnvDigestKeyID(key []byte) string {
	return truncatedHMAC(key, envDigestKeyLabel, 4)
}

func truncatedHMAC(key []byte, message string, size int) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil)[:size])
}

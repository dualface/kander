package remote

import (
	"encoding/json"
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

// InteractiveEnvName is the file in the client home that holds the interactive snapshot: the
// environment of the terminal the user last ran kander doctor, kander install, or bare kander
// in, without the variables of the exclusion table. The worker uses it only when it cannot
// resolve the user environment. It holds the credentials of that environment, so it is private
// and never printed; only its variable names, time, and command are.
const InteractiveEnvName = "interactive-env.json"

// interactiveEnvSchema is the only schema of the snapshot file; a reader treats any other as no
// snapshot.
const interactiveEnvSchema = 1

// The commands that record the interactive snapshot.
const (
	InteractiveEnvDoctor  = "doctor"
	InteractiveEnvInstall = "install"
	InteractiveEnvTUI     = "tui"
)

// InteractiveEnv is the content of the snapshot file.
type InteractiveEnv struct {
	Schema     int       `json:"schema"`
	RecordedAt time.Time `json:"recorded_at"`
	// Command is the entry that recorded it: doctor, install, or tui.
	Command string `json:"command"`
	// CwdIsHome reports that the working directory was the user's home directory, where no
	// project environment is active.
	CwdIsHome bool `json:"cwd_is_home"`
	// Env lists the NAME=value entries; PATH is as the terminal had it.
	Env []string `json:"env"`
}

// interactiveTerminal reports whether stdin and stdout are both terminals.
var interactiveTerminal = func() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// UseInteractiveTerminalForTest replaces the terminal check of RecordInteractiveEnv until the
// returned function restores it.
func UseInteractiveTerminalForTest(isTerminal func() bool) (restore func()) {
	old := interactiveTerminal
	interactiveTerminal = isTerminal
	return func() { interactiveTerminal = old }
}

// executionVariables mark a process an agent session or a start order runs; its environment is
// that of the agent, which a sandbox may have narrowed, so it records no snapshot.
var executionVariables = []string{process.EnvExecutionID, process.EnvCoordinatorExecutionID, process.EnvStartOrder}

// InteractiveEnvRecordable reports whether this process may record the interactive snapshot:
// stdin and stdout are terminals and none of the execution variables is set.
func InteractiveEnvRecordable() bool {
	for _, name := range executionVariables {
		if _, set := os.LookupEnv(name); set {
			return false
		}
	}
	return interactiveTerminal()
}

// RecordInteractiveEnv writes the snapshot of this process's environment for command when the
// process may record one, and reports whether it wrote. The environment goes through the one
// exclusion filter of the worker's base environment; PATH stays as it is.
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
	data, err := json.Marshal(snapshot)
	if err != nil {
		return false, err
	}
	if err := ensureHome(home); err != nil {
		return false, err
	}
	if err := fs.WriteTextAtomicPrivate(home, InteractiveEnvPath(home), string(data)+"\n", true); err != nil {
		return false, err
	}
	return true, nil
}

// InteractiveEnvPath is the path of the snapshot file of home.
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
	cwd, home = filepath.Clean(cwd), filepath.Clean(home)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(cwd, home)
	}
	return cwd == home
}

// ReadInteractiveEnv reads the snapshot of home. ok is false when there is none that can be used:
// the file is missing, is a symlink or another non-regular file, or holds no valid snapshot of
// the known schema; err then says why for a file that exists. The mode of the file is not
// checked: every write makes it private.
func ReadInteractiveEnv(home string) (snapshot InteractiveEnv, ok bool, err error) {
	data, exists, err := fs.ReadRegularFileIfExists(home, InteractiveEnvPath(home))
	if err != nil || !exists {
		return InteractiveEnv{}, false, err
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return InteractiveEnv{}, false, fmt.Errorf("%s: %w", InteractiveEnvName, err)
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

// InteractiveEnvTooOpen reports whether the snapshot file of home exists with a mode wider than
// 0600, and that mode (POSIX only: Windows gives it a private DACL on every write).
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

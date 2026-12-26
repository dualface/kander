package servicectl

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
)

const (
	StartupProgressName = "startup-progress.json"

	StartupStepEvents   = "events"
	StartupStepProjects = "projects"
	StartupStepRecovery = "recovery"
	StartupStepReady    = "ready"
	StartupStepFailed   = "failed"

	MigrationPhaseScanning  = "scanning"
	MigrationPhaseWriting   = "writing"
	MigrationPhaseChecking  = "checking"
	MigrationPhaseFinishing = "finishing"
)

type StartupProgress struct {
	Schema           int                      `json:"schema"`
	PID              int                      `json:"pid"`
	Version          string                   `json:"version,omitempty"`
	StartedAt        string                   `json:"started_at"`
	UpdatedAt        string                   `json:"updated_at"`
	Step             string                   `json:"step"`
	ProjectIndex     int                      `json:"project_index,omitzero"`
	ProjectTotal     int                      `json:"project_total,omitzero"`
	Project          string                   `json:"project,omitempty"`
	ProjectStartedAt string                   `json:"project_started_at,omitempty"`
	StoreBytes       int64                    `json:"store_bytes,omitzero"`
	Migrated         []StartupMigratedProject `json:"migrated,omitempty"`
	Migration        *StartupMigration        `json:"migration,omitempty"`
}

type StartupMigratedProject struct {
	Project string `json:"project"`
	Cards   int    `json:"cards"`
	Files   int    `json:"files"`
	Seconds int64  `json:"seconds"`
}

type StartupMigration struct {
	Phase      string `json:"phase"`
	FilesDone  int64  `json:"files_done"`
	FilesTotal int64  `json:"files_total"`
	BytesDone  int64  `json:"bytes_done"`
	BytesTotal int64  `json:"bytes_total"`
}

func (p StartupProgress) IsFinal() bool {
	return p.Step == StartupStepReady || p.Step == StartupStepFailed
}

func (p StartupProgress) StartedTime() (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, p.StartedAt)
	return t, err == nil
}

func (p StartupProgress) ProjectStartedTime() (time.Time, bool) {
	if p.ProjectStartedAt == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, p.ProjectStartedAt)
	return t, err == nil
}

const maxStartupProgressBytes = 4 * 1024 * 1024

func ReadStartupProgress(dataDir string) (StartupProgress, bool, error) {
	path := filepath.Join(dataDir, StartupProgressName)
	file, err := fs.OpenSharedRegularFileIfExists(dataDir, path)
	if err != nil || file == nil {
		return StartupProgress{}, false, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxStartupProgressBytes+1))
	if err != nil {
		return StartupProgress{}, false, err
	}
	if len(data) > maxStartupProgressBytes {
		return StartupProgress{}, false, fmt.Errorf("startup progress file %s exceeds %d bytes", path, maxStartupProgressBytes)
	}
	var progress StartupProgress
	if err := json.Unmarshal(data, &progress); err != nil {
		return StartupProgress{}, false, err
	}
	if progress.Schema != 1 || progress.Step == "" {
		return StartupProgress{}, false, fmt.Errorf("invalid startup progress in %s", path)
	}
	if _, ok := progress.StartedTime(); !ok {
		return StartupProgress{}, false, fmt.Errorf("invalid started_at in %s", path)
	}
	return progress, true, nil
}

func DataLockHeld(dir string) (bool, error) {
	return LockHeld(dir, filepath.Join(dir, DataLockName))
}

func LockHeld(root, path string) (bool, error) {
	file, err := fs.OpenExistingLockFile(root, path)
	if err != nil || file == nil {
		return false, err
	}
	defer file.Close()
	lock, taken, err := fs.TryLockExclusive(file)
	if err != nil || !taken {
		return err == nil, err
	}
	return false, lock.Unlock()
}

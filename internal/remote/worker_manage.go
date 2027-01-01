package remote

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/version"
)

const WorkerRecordName = "worker.json"

const workerRecordSchema = 1

type WorkerRecord struct {
	Schema int `json:"schema"`

	Version string `json:"version"`
	PID     int    `json:"pid"`

	Executable string `json:"executable"`

	Handover bool `json:"handover"`

	Managed   bool      `json:"managed"`
	MSIXOwner string    `json:"msix_owner,omitempty"`
	StartedAt time.Time `json:"started_at"`

	EnvSource string `json:"env_source,omitempty"`

	EnvResolvedAt time.Time `json:"env_resolved_at,omitzero"`

	EnvAttemptedAt time.Time `json:"env_attempted_at,omitzero"`

	EnvError string `json:"env_error,omitempty"`

	EnvNames       []string          `json:"env_names,omitempty"`
	EnvDigest      map[string]string `json:"env_digest,omitempty"`
	EnvDigestKeyID string            `json:"env_digest_key_id,omitempty"`

	EnvPath        []string `json:"env_path,omitempty"`
	EnvPathPrimary int      `json:"env_path_primary,omitempty"`

	EnvSnapshotRecordedAt time.Time `json:"env_snapshot_recorded_at,omitzero"`
	EnvSnapshotCommand    string    `json:"env_snapshot_command,omitempty"`
}

type WorkerRecordState int

const (
	WorkerRecordMissing WorkerRecordState = iota

	WorkerRecordRecorded

	WorkerRecordUnknown
)

func WriteWorkerRecord(home string, r WorkerRecord) error {
	r.Schema = workerRecordSchema
	r.StartedAt = r.StartedAt.UTC()
	return writeJSONLine(home, filepath.Join(home, WorkerRecordName), r)
}

func RemoveWorkerRecord(home string) error {
	_, err := fs.RemoveRegularFileIfExists(home, filepath.Join(home, WorkerRecordName))
	return err
}

func ReadWorkerRecord(home string) (WorkerRecord, WorkerRecordState, error) {
	r, exists, err := readJSONIfExists[WorkerRecord](home, filepath.Join(home, WorkerRecordName))
	if err != nil {
		if isJSONDecodeError(err) {
			return WorkerRecord{}, WorkerRecordUnknown, nil
		}
		return WorkerRecord{}, WorkerRecordUnknown, err
	}
	if !exists {
		return WorkerRecord{}, WorkerRecordMissing, nil
	}
	if r.Schema != workerRecordSchema {
		return WorkerRecord{}, WorkerRecordUnknown, nil
	}
	return r, WorkerRecordRecorded, nil
}

const WorkerLockName = "worker.lock"

func probeWorkerLock(home string, create bool) (bool, error) {
	path := filepath.Join(home, WorkerLockName)
	var (
		file *os.File
		err  error
	)
	if create {
		file, err = fs.OpenLockFile(home, path)
	} else {
		file, err = fs.OpenExistingLockFile(home, path)
	}
	if err != nil || file == nil {
		return false, err
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	lock, err := fs.LockExclusiveContext(ctx, file)
	if err != nil {
		return true, nil
	}
	return false, lock.Unlock()
}

func WorkerHeld(home string) (bool, error) { return probeWorkerLock(home, true) }

type WorkerProcess struct {
	pid  int
	done chan struct{}
}

func (p *WorkerProcess) PID() int { return p.pid }

func (p *WorkerProcess) Exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func WorkerArguments() []string { return []string{"worker"} }

func workerCommand(home, executable string) *exec.Cmd {
	cmd := process.Command(executable, WorkerArguments()...)
	cmd.Env = process.DaemonEnvironment(EnvClientHome + "=" + home)
	cmd.Dir = home
	return cmd
}

func StartWorker(home, executable string, extraEnv ...string) (*WorkerProcess, error) {
	log, err := fs.OpenAppendFile(home, filepath.Join(home, "worker.log"))
	if err != nil {
		return nil, err
	}
	defer log.Close()
	cmd := workerCommand(home, executable)
	cmd.Env = append(cmd.Env, extraEnv...)
	cmd.Stdout, cmd.Stderr = log.File, log.File
	process.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &WorkerProcess{pid: cmd.Process.Pid, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

func detachedWorkerExecutable() (string, error) {
	if install.Packaged() {
		return os.Executable()
	}
	if brew, ok := install.FindBrewKander(); ok {
		return brew.Link, nil
	}
	if winget, ok := install.FindWingetKander(); ok {
		return winget.Exe, nil
	}
	return os.Executable()
}

func startWorkerFor(home string, start func(home, executable string) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, ok, err := svcinstall.ManagedForHome(ctx, svcinstall.KindWorker, home); err != nil {
		return err
	} else if ok {
		return svcinstall.Start(ctx, svcinstall.KindWorker)
	}
	executable, err := detachedWorkerExecutable()
	if err != nil {
		return err
	}
	return start(home, executable)
}

func EnsureWorker(home string) error {
	_, err := EnsureWorkerChecked(home)
	return err
}

func EnsureWorkerChecked(home string) (notice string, err error) {
	return ensureWorker(home, func(home, executable string) error {

		if !workerStartAllowed() {
			return nil
		}
		_, err := StartWorker(home, executable)
		return err
	})
}

func ensureWorker(home string, start func(home, executable string) error) (string, error) {
	held, err := WorkerHeld(home)
	if err != nil {
		return "", err
	}
	if !held {
		return "", startWorkerFor(home, start)
	}
	status := heldWorkerStatus(home)
	switch status.Finding(version.String()) {
	case WorkerFindingMismatch:
		self, _ := os.Executable()
		return status.MismatchText(version.String(), self), nil
	case WorkerFindingUnrecorded:
		return WorkerUnrecordedText(home), nil
	}
	return "", nil
}

const WorkerStopName = "worker.stop"

const workerStopSchema = 1

type workerStopRequest struct {
	Schema    int       `json:"schema"`
	CreatedAt time.Time `json:"created_at"`
}

func WriteWorkerStopRequest(home string, createdAt time.Time) error {
	return writeJSONLine(home, filepath.Join(home, WorkerStopName), workerStopRequest{Schema: workerStopSchema, CreatedAt: createdAt.UTC()})
}

func ReadWorkerStopRequest(home string) (createdAt time.Time, found bool, err error) {
	request, exists, err := readJSONIfExists[workerStopRequest](home, filepath.Join(home, WorkerStopName))
	if err != nil {
		if isJSONDecodeError(err) {
			return time.Time{}, true, nil
		}
		return time.Time{}, false, err
	}
	if !exists {
		return time.Time{}, false, nil
	}
	if request.Schema != workerStopSchema {
		return time.Time{}, true, nil
	}
	return request.CreatedAt, true, nil
}

func RemoveWorkerStopRequest(home string) error {
	_, err := fs.RemoveRegularFileIfExists(home, filepath.Join(home, WorkerStopName))
	return err
}

func WorkerLockHeld(home string) (bool, error) {
	return workerLockHeld(home)
}

var ErrWorkerStopTimeout = errors.New("the worker still holds worker.lock")

func StopWorker(ctx context.Context, home string, poll, timeout time.Duration) (stopped bool, err error) {
	held, err := workerLockHeld(home)
	if err != nil || !held {
		return false, err
	}
	if err := WriteWorkerStopRequest(home, time.Now()); err != nil {
		return false, err
	}
	wait, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		select {
		case <-wait.Done():
			return false, ErrWorkerStopTimeout
		case <-ticker.C:
		}
		held, err := workerLockHeld(home)
		if err != nil {
			return false, err
		}
		if !held {

			return true, RemoveWorkerStopRequest(home)
		}
	}
}

type WorkerRun int

const (
	WorkerNoHome WorkerRun = iota

	WorkerStopped

	WorkerRunning
)

type WorkerStatus struct {
	Run         WorkerRun
	Record      WorkerRecord
	RecordState WorkerRecordState
}

func InspectWorker(home string) (WorkerStatus, error) {
	if _, err := os.Stat(home); os.IsNotExist(err) {
		return WorkerStatus{Run: WorkerNoHome}, nil
	} else if err != nil {
		return WorkerStatus{}, err
	}
	held, err := workerLockHeld(home)
	if err != nil {
		return WorkerStatus{}, err
	}
	if !held {
		return WorkerStatus{Run: WorkerStopped}, nil
	}
	return heldWorkerStatus(home), nil
}

func workerLockHeld(home string) (bool, error) { return probeWorkerLock(home, false) }

func heldWorkerStatus(home string) WorkerStatus {
	record, state, _ := ReadWorkerRecord(home)
	return WorkerStatus{Run: WorkerRunning, Record: record, RecordState: state}
}

type WorkerFinding int

const (
	WorkerFindingNone WorkerFinding = iota

	WorkerFindingMismatch

	WorkerFindingUnrecorded

	WorkerFindingUnreadable
)

func (s WorkerStatus) Finding(selfVersion string) WorkerFinding {
	if s.Run != WorkerRunning {
		return WorkerFindingNone
	}
	switch s.RecordState {
	case WorkerRecordMissing:
		return WorkerFindingUnrecorded
	case WorkerRecordUnknown:
		return WorkerFindingUnreadable
	}
	if s.Record.Version == selfVersion {
		return WorkerFindingNone
	}
	return WorkerFindingMismatch
}

func (s WorkerStatus) MismatchText(selfVersion, selfExecutable string) string {
	if s.Record.Handover && samePath(s.Record.Executable, selfExecutable) {
		return config.Text("remote.worker_version_mismatch_handover",
			s.Record.Version, selfVersion, strconv.Itoa(s.Record.PID),
			cmp.Or(s.Record.Executable, "N/A"), cmp.Or(selfExecutable, "N/A"))
	}
	return config.Text("remote.worker_version_mismatch_restart",
		s.Record.Version, selfVersion, strconv.Itoa(s.Record.PID),
		cmp.Or(s.Record.Executable, "N/A"), cmp.Or(selfExecutable, "N/A"), config.Text("remote.worker_stop_consequence"))
}

func WorkerUnrecordedText(home string) string {
	return config.Text("remote.worker_version_unrecorded", home, config.Text("remote.worker_stop_consequence"))
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		if strings.EqualFold(a, b) {
			return true
		}
	} else if a == b {
		return true
	}
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}

const (
	WorkerEnvLoginShell   = "login_shell"
	WorkerEnvUserRegistry = "user_registry"
	WorkerEnvSnapshot     = "snapshot"
	WorkerEnvScanPath     = "scan_path"
	WorkerEnvInherited    = "inherited"
)

type WorkerEnvReport struct {
	Source      string
	ResolvedAt  time.Time
	AttemptedAt time.Time

	Resolving bool

	Line string

	Warning string
}

func ReportWorkerEnv(r WorkerRecord) (report WorkerEnvReport, ok bool) {
	if r.EnvSource == "" {
		return WorkerEnvReport{}, false
	}
	report = WorkerEnvReport{Source: r.EnvSource, ResolvedAt: r.EnvResolvedAt, AttemptedAt: r.EnvAttemptedAt}
	if r.EnvAttemptedAt.IsZero() {
		report.Resolving = true
		report.Line = config.Text("service.worker_env_resolving")
		return report, true
	}
	report.Line = config.Text("service.worker_env", r.EnvSource, envTime(r.EnvResolvedAt), envTime(r.EnvAttemptedAt))
	switch r.EnvSource {
	case WorkerEnvSnapshot:
		report.Warning = withEnvError(config.Text("service.worker_env_snapshot", envTime(r.EnvSnapshotRecordedAt), r.EnvSnapshotCommand), r.EnvError)
	case WorkerEnvScanPath:
		report.Warning = withEnvError(config.Text("service.worker_env_scan_path"), r.EnvError)
	case WorkerEnvInherited:
		report.Warning = withEnvError(config.Text("service.worker_env_inherited"), r.EnvError)
	default:
		if r.EnvError != "" {
			report.Warning = withEnvError(config.Text("service.worker_env_refresh_failed", envTime(r.EnvResolvedAt)), r.EnvError)
		}
	}
	return report, true
}

func envTime(t time.Time) string {
	if t.IsZero() {
		return config.Text("service.worker_env_never")
	}
	return t.Local().Format(time.RFC3339)
}

func withEnvError(text, envError string) string {
	if envError == "" {
		return text
	}
	return text + " " + config.Text("service.worker_env_error", envError)
}

func init() { install.RegisterUninstallBackground(InspectUninstallBackground) }

const workerStopPoll = 250 * time.Millisecond

var workerStopTimeout = 30 * time.Second

const serverProbeTimeout = 3 * time.Second

func InspectUninstallBackground(ctx context.Context) install.UninstallBackground {
	var found install.UninstallBackground
	dataDir, err := servicectl.DataDir("")
	if err != nil {
		found.Err = errors.Join(found.Err, err)
	} else {
		found.ServerDataDir = dataDir
	}
	servers, err := localServers(ctx, dataDir)
	found.Processes = append(found.Processes, servers...)
	found.Err = errors.Join(found.Err, err)
	home, err := Home()
	if err != nil {
		found.Err = errors.Join(found.Err, err)
		return found
	}
	found.ClientHome = home
	worker, running, err := localWorker(home)
	found.Err = errors.Join(found.Err, err)
	if running {
		found.Processes = append(found.Processes, worker)
	}
	leases, err := unreleasedLeases(home)
	found.Leases = leases
	found.Err = errors.Join(found.Err, err)
	return found
}

func localServers(ctx context.Context, dataDir string) ([]install.UninstallProcess, error) {
	targets := configuredServerURLs()
	if dataDir != "" {
		if recorded, err := servicectl.RecordedURL(dataDir); err == nil && recorded != "" {
			targets = append(targets, recorded)
		}
	}
	var servers []install.UninstallProcess
	var failed error
	seen := map[string]bool{}
	for _, target := range targets {
		if !servicectl.Local(target) || seen[target] {
			continue
		}
		seen[target] = true
		probe, cancel := context.WithTimeout(ctx, serverProbeTimeout)
		info, err := servicectl.Info(probe, target)
		cancel()
		if client.IsUnreachable(err) {
			continue
		}
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", target, err))
			continue
		}
		key := fmt.Sprintf("%d\x00%s", info.PID, filepath.Clean(info.DataDir))
		if seen[key] {
			continue
		}
		seen[key] = true
		server := install.UninstallProcess{Kind: install.UninstallServer, PID: info.PID, Where: target}
		if err := servicectl.CheckAdminToken(info.DataDir); err != nil {
			server.Reason = config.Text("install.uninstall_server_no_token", info.DataDir, err)
		} else {
			server.Stop = func(ctx context.Context) error {
				_, err := servicectl.Controller{}.Stop(ctx, target)
				return err
			}
		}
		servers = append(servers, server)
	}
	return servers, failed
}

func configuredServerURLs() []string {
	scope, err := config.LoadScope(true)
	if err != nil {
		return []string{config.DefaultServerURL}
	}
	urls := []string{config.ServerURL(scope)}
	path, err := config.OverlayPath("")
	if err != nil || path == "" {
		return urls
	}
	overlay, err := config.ReadOverlayFile(path)
	if err != nil || len(overlay) == 0 {
		return urls
	}
	if effective, err := config.MergeScopeAndOverlay(scope, overlay); err == nil {
		urls = append(urls, config.ServerURL(effective))
	}
	return urls
}

func localWorker(home string) (install.UninstallProcess, bool, error) {
	status, err := InspectWorker(home)
	if err != nil || status.Run != WorkerRunning {
		return install.UninstallProcess{}, false, err
	}
	worker := install.UninstallProcess{Kind: install.UninstallWorker, Where: home}
	if status.RecordState == WorkerRecordRecorded {
		worker.PID = status.Record.PID
	}
	worker.Stop = func(ctx context.Context) error {
		_, err := StopWorker(ctx, home, workerStopPoll, workerStopTimeout)
		if errors.Is(err, ErrWorkerStopTimeout) {
			return errors.New(config.Text("install.uninstall_worker_timeout", workerStopTimeout, filepath.Join(home, WorkerLockName)))
		}
		return err
	}
	return worker, true, nil
}

func unreleasedLeases(home string) ([]install.UninstallLease, error) {
	credentials, err := Credentials(home)
	if err != nil {
		return nil, err
	}
	var leases []install.UninstallLease
	for _, c := range credentials {
		if c.Lost {
			continue
		}
		leases = append(leases, install.UninstallLease{ProjectID: c.ProjectID, TaskID: c.TaskID, Kind: cmp.Or(c.ResourceKind, "task"), Generation: c.Generation, AgentPID: c.AgentPID})
	}
	return leases, nil
}

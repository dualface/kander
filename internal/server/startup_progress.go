package server

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/servicectl"
)

const (
	defaultStartupProgressInterval = 5 * time.Second
	defaultMigrationLogInterval    = 30 * time.Second
)

type startupProgressTracker struct {
	mu       sync.Mutex
	dataDir  string
	path     string
	log      *slog.Logger
	now      func() time.Time
	writeFn  func(dir, path, text string) error
	interval time.Duration

	state servicectl.StartupProgress

	stopCh  chan struct{}
	doneCh  chan struct{}
	stopped bool
}

func newStartupProgressTracker(s *Server) *startupProgressTracker {
	interval := s.startupProgressInterval
	if interval <= 0 {
		interval = defaultStartupProgressInterval
	}
	writeFn := s.startupProgressWrite
	if writeFn == nil {
		writeFn = func(dir, path, text string) error {
			return fs.WriteTextAtomicPrivate(dir, path, text, true)
		}
	}
	started := s.now().UTC().Format(time.RFC3339Nano)
	t := &startupProgressTracker{
		dataDir:  s.data,
		path:     filepath.Join(s.data, servicectl.StartupProgressName),
		log:      s.log,
		now:      s.now,
		writeFn:  writeFn,
		interval: interval,
		state: servicectl.StartupProgress{
			Schema:    1,
			PID:       os.Getpid(),
			Version:   s.version,
			StartedAt: started,
			UpdatedAt: started,
			Step:      servicectl.StartupStepEvents,
		},
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	t.flush()
	go t.run()
	return t
}

func (t *startupProgressTracker) run() {
	defer close(t.doneCh)
	ticker := time.NewTicker(t.interval)
	defer ticker.Stop()
	for {
		select {
		case <-t.stopCh:
			return
		case <-ticker.C:
			t.flush()
		}
	}
}

func (t *startupProgressTracker) snapshot() servicectl.StartupProgress {
	t.mu.Lock()
	defer t.mu.Unlock()
	snap := t.state
	snap.UpdatedAt = t.now().UTC().Format(time.RFC3339Nano)
	snap.Migrated = slices.Clone(t.state.Migrated)
	if t.state.Migration != nil {
		m := *t.state.Migration
		snap.Migration = &m
	}
	return snap
}

func (t *startupProgressTracker) flush() {
	if t == nil {
		return
	}
	snap := t.snapshot()
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.log.Warn("marshal startup progress failed", "path", t.path, "error", err)
		return
	}
	if err := t.writeFn(t.dataDir, t.path, string(append(data, '\n'))); err != nil {
		t.log.Warn("write startup progress failed", "path", t.path, "error", err)
	}
}

func (t *startupProgressTracker) setStep(step string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.state.Step = step
	if step != servicectl.StartupStepProjects {
		t.state.ProjectIndex = 0
		t.state.ProjectTotal = 0
		t.state.Project = ""
		t.state.ProjectStartedAt = ""
		t.state.StoreBytes = 0
		t.state.Migration = nil
	}
	t.mu.Unlock()
}

func (t *startupProgressTracker) beginProject(index, total int, name string, storeBytes int64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.state.Step = servicectl.StartupStepProjects
	t.state.ProjectIndex = index
	t.state.ProjectTotal = total
	t.state.Project = name
	t.state.ProjectStartedAt = t.now().UTC().Format(time.RFC3339Nano)
	t.state.StoreBytes = storeBytes
	t.state.Migration = nil
	t.mu.Unlock()
}

func (t *startupProgressTracker) setMigrationPhase(phase string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.state.Migration == nil {
		t.state.Migration = &servicectl.StartupMigration{}
	}
	t.state.Migration.Phase = phase
	t.mu.Unlock()
}

func (t *startupProgressTracker) setMigrationTotals(filesTotal, bytesTotal int64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.state.Migration == nil {
		t.state.Migration = &servicectl.StartupMigration{}
	}
	t.state.Migration.FilesTotal = filesTotal
	t.state.Migration.BytesTotal = bytesTotal
	t.mu.Unlock()
}

func (t *startupProgressTracker) addMigrationScanned(files, bytes int64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.state.Migration == nil {
		t.state.Migration = &servicectl.StartupMigration{}
	}
	t.state.Migration.FilesTotal += files
	t.state.Migration.BytesTotal += bytes
	t.mu.Unlock()
}

func (t *startupProgressTracker) addMigrationDone(files, bytes int64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.state.Migration == nil {
		t.state.Migration = &servicectl.StartupMigration{}
	}
	t.state.Migration.FilesDone += files
	t.state.Migration.BytesDone += bytes
	t.mu.Unlock()
}

func (t *startupProgressTracker) clearMigration() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.state.Migration = nil
	t.mu.Unlock()
}

func (t *startupProgressTracker) recordMigrated(project string, cards, files int, elapsed time.Duration) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.state.Migrated = append(t.state.Migrated, servicectl.StartupMigratedProject{
		Project: project,
		Cards:   cards,
		Files:   files,
		Seconds: int64(elapsed / time.Second),
	})
	t.state.Migration = nil
	t.mu.Unlock()
}

func (t *startupProgressTracker) finish(step string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		return
	}
	t.stopped = true
	close(t.stopCh)
	t.mu.Unlock()
	<-t.doneCh

	t.mu.Lock()
	t.state.Step = step
	t.state.ProjectIndex = 0
	t.state.ProjectTotal = 0
	t.state.Project = ""
	t.state.ProjectStartedAt = ""
	t.state.StoreBytes = 0
	t.state.Migration = nil
	t.mu.Unlock()
	t.flush()
}

type migrationProgress struct {
	mu          sync.Mutex
	tracker     *startupProgressTracker
	log         *slog.Logger
	projectID   string
	projectName string
	logInterval time.Duration
	phase       string
	filesDone   int64
	filesTotal  int64
	bytesDone   int64
	bytesTotal  int64
	stopCh      chan struct{}
	doneCh      chan struct{}
	stopped     bool
}

func newMigrationProgress(p *project) *migrationProgress {
	mp := &migrationProgress{
		tracker:     p.server.startupProgress,
		projectID:   p.info.ID,
		projectName: p.info.Name,
		phase:       servicectl.MigrationPhaseScanning,
	}
	if p.server.initialLoad {
		mp.log = p.server.log
		mp.logInterval = cmp.Or(p.server.migrationLogInterval, defaultMigrationLogInterval)
		mp.stopCh = make(chan struct{})
		mp.doneCh = make(chan struct{})
		go mp.runLog()
	}
	mp.tracker.setMigrationPhase(servicectl.MigrationPhaseScanning)
	return mp
}

func (mp *migrationProgress) runLog() {
	defer close(mp.doneCh)
	ticker := time.NewTicker(mp.logInterval)
	defer ticker.Stop()
	for {
		select {
		case <-mp.stopCh:
			return
		case <-ticker.C:
			mp.mu.Lock()
			phase, fd, ft, bd, bt := mp.phase, mp.filesDone, mp.filesTotal, mp.bytesDone, mp.bytesTotal
			mp.mu.Unlock()
			mp.log.Info("migrating legacy project progress", "project", mp.projectID, "name", mp.projectName, "phase", phase, "files_done", fd, "files_total", ft, "bytes_done", bd, "bytes_total", bt)
		}
	}
}

func (mp *migrationProgress) stop() {
	if mp == nil || mp.stopCh == nil {
		return
	}
	mp.mu.Lock()
	if mp.stopped {
		mp.mu.Unlock()
		return
	}
	mp.stopped = true
	close(mp.stopCh)
	mp.mu.Unlock()
	<-mp.doneCh
}

func (mp *migrationProgress) setPhase(phase string) {
	if mp == nil {
		return
	}
	mp.mu.Lock()
	mp.phase = phase
	mp.mu.Unlock()
	mp.tracker.setMigrationPhase(phase)
}

func (mp *migrationProgress) addScanned(files, bytes int64) {
	if mp == nil {
		return
	}
	mp.mu.Lock()
	mp.filesTotal += files
	mp.bytesTotal += bytes
	mp.mu.Unlock()
	mp.tracker.addMigrationScanned(files, bytes)
}

func (mp *migrationProgress) beginWriting(filesTotal, bytesTotal int64) {
	if mp == nil {
		return
	}
	mp.mu.Lock()
	mp.phase = servicectl.MigrationPhaseWriting
	mp.filesDone = 0
	mp.filesTotal = filesTotal
	mp.bytesDone = 0
	mp.bytesTotal = bytesTotal
	mp.mu.Unlock()
	mp.tracker.setMigrationPhase(servicectl.MigrationPhaseWriting)
	mp.tracker.setMigrationTotals(filesTotal, bytesTotal)
}

func (mp *migrationProgress) addDone(files, bytes int64) {
	if mp == nil {
		return
	}
	mp.mu.Lock()
	mp.filesDone += files
	mp.bytesDone += bytes
	mp.mu.Unlock()
	mp.tracker.addMigrationDone(files, bytes)
}

func (mp *migrationProgress) filesDoneCount() int {
	if mp == nil {
		return 0
	}
	mp.mu.Lock()
	defer mp.mu.Unlock()
	return int(mp.filesDone)
}

func (p *project) cleanupMigratedLegacyFiles(store *board.Store) {
	var state string
	if err := store.Read(context.Background(), func(r *board.ReadTx) error {
		var found bool
		var e error
		if state, found, e = r.GetMeta(v2BetaMigrationMetaKey); !found {
			state = ""
		}
		return e
	}); err != nil {
		p.log().Warn("read migration state for legacy cleanup failed", "error", err)
		return
	}
	if state != v2BetaMigrationDone {
		return
	}
	removeFn := p.server.legacyCleanupRemove
	if removeFn == nil {
		removeFn = fs.RemoveRegularFileIfExists
	}
	targets := []string{
		filepath.Join(p.root, "control", "events.jsonl"),
		filepath.Join(p.root, "index.sqlite"),
		filepath.Join(p.root, "index.sqlite-wal"),
		filepath.Join(p.root, "index.sqlite-shm"),
		filepath.Join(p.root, "index.sqlite-journal"),
	}
	for _, target := range targets {
		if _, err := removeFn(p.root, target); err != nil {
			p.log().Warn("remove legacy migrated file failed", "path", target, "error", err)
		}
	}
}

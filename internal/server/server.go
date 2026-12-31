package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/rulesource"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/statemachine/boardrecovery"
	"github.com/dualface/kander/v2/internal/statemachine/projectbinding"
	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
	"github.com/dualface/kander/v2/internal/statemachine/projectrename"
	"github.com/dualface/kander/v2/internal/statemachine/reviewpublication"
)

var projectIDFor = api.ProjectID

const (
	DefaultTTL           = api.DefaultTTL
	DefaultRenewInterval = api.DefaultRenewInterval

	DefaultEventMaxAge                  = 30 * 24 * time.Hour
	MinEventMaxAge                      = time.Hour
	DefaultEventMaxRows           int64 = 200_000
	MinEventMaxRows               int64 = 1000
	defaultEventRetentionInterval       = 15 * time.Minute
)

type Options struct {
	offlineImportProject    string
	maintenance             *maintenanceRequest
	openRetryDelay          func(attempt int, computed time.Duration) time.Duration
	openFault               func(*project) error
	openProjectWorkers      int
	beforeHookDispatcher    func(*Server)
	eventRetentionInterval  time.Duration
	DataDir                 string
	TTL                     time.Duration
	RenewInterval           time.Duration
	Logger                  *slog.Logger
	Hooks                   Hooks
	HooksPolicy             ServerHooksPolicy
	Remarks                 func(code, text string)
	Now                     func() time.Time
	Version                 string
	Ready                   func(listen string)
	ImportUploadLimits      *api.ImportUploadLimits
	EventMaxAge             time.Duration
	EventMaxRows            int64
	MinPinnedEventSeq       func() uint64
	RulesAutoUpdate         bool
	rulesCheckInterval      time.Duration
	rulesAfter              func(time.Duration) (<-chan time.Time, func())
	rulesListReleases       func(context.Context, string) (rulesource.ReleaseListResult, error)
	rulesDownloadAsset      func(context.Context, rulesource.Asset) ([]byte, error)
	rulesAutoUpdateConfig   func() bool
	rulesCheckDone          func()
	rulesWriteFault         func(string, []byte) error
	resetEventsFault        func(stage, name string) error
	migrationFault          func(stage string) error
	startupProgressInterval time.Duration
	startupProgressWrite    func(dir, path, text string) error
	migrationLogInterval    time.Duration
	beforeUnlock            func()
	legacyCleanupRemove     func(root, path string) (bool, error)
}

type Server struct {
	offlineImportProject    string
	initialLoad             bool
	startupProgressInterval time.Duration
	startupProgressWrite    func(dir, path, text string) error
	migrationLogInterval    time.Duration
	beforeUnlock            func()
	legacyCleanupRemove     func(root, path string) (bool, error)
	startupProgress         *startupProgressTracker
	openRetryDelay          func(attempt int, computed time.Duration) time.Duration
	openFault               func(*project) error
	openProjectWorkers      int
	openWorkers             sync.WaitGroup
	maintenance             *maintenanceRequest
	maintenanceChanged      int
	migrationFault          func(stage string) error
	importFault             func(string) error
	documentLockWait        func()
	importLockWait          time.Duration
	removeUploadStage       func(*fs.TempDir) error
	upload                  uploadLimits
	createFault             func(api.Task)
	registryFault           func() error
	registryReplacedFault   func() error
	registryReadFault       func() error
	publicationObserver     func(reviewpublication.State, reviewpublication.Event, reviewpublication.State, bool)
	policyObserver          func(projectpolicy.State, projectpolicy.Event, projectpolicy.State, bool)
	bindingObserver         func(projectbinding.State, projectbinding.Event, projectbinding.State, bool)
	renameObserver          func(projectrename.State, projectrename.Event, projectrename.State, bool)
	saltedIDFor             func(name string) (id, dir string, err error)
	publicationFault        func(stage string) error
	data                    string
	ttl                     time.Duration
	renew                   time.Duration
	log                     *slog.Logger
	remarks                 func(code, text string)
	clock                   func() time.Time
	version                 string
	hooks                   Hooks
	hooksPolicy             ServerHooksPolicy
	resolvedHooksDir        string
	eventHooks              *hooks.Dispatcher
	hookWorkers             sync.WaitGroup
	finalHookPinnedSeq      atomic.Uint64
	listen                  string
	startedAt               time.Time
	adminToken              string
	shutdown                context.Context
	shutdownCancel          context.CancelFunc
	secret                  []byte
	lock                    *fs.ExclusiveLock
	lockFile                *os.File
	ready                   atomic.Bool
	servingOnce             sync.Once
	servingWorkers          sync.WaitGroup
	closing                 atomic.Bool
	closeOnce               func() error
	uploadWorkers           sync.WaitGroup
	uploadSlots             chan struct{}
	gcBusy                  atomic.Bool
	gcWorkers               sync.WaitGroup
	gcReported              func()
	hosts                   hostBook
	rules                   rulesUpdateBook
	rulesUpdatesEnabled     bool
	rulesCheckInterval      time.Duration
	rulesAfter              func(time.Duration) (<-chan time.Time, func())
	rulesListReleases       func(context.Context, string) (rulesource.ReleaseListResult, error)
	rulesDownloadAsset      func(context.Context, rulesource.Asset) ([]byte, error)
	rulesAutoUpdateConfig   func() bool
	rulesCheckDone          func()
	rulesWriteFault         func(string, []byte) error
	rulesWorkers            sync.WaitGroup
	sweepWorkers            sync.WaitGroup
	events                  *eventHub
	eventWorkers            sync.WaitGroup
	eventMaxAge             time.Duration
	eventMaxRows            int64
	hostMinPinnedEventSeq   func() uint64
	minPinnedEventSeq       func() uint64
	eventRetentionInterval  time.Duration
	opened                  atomic.Bool
	controlStageHook        func(kind string)

	mu               sync.Mutex
	bindingRevisions map[string]uint64
	renameRevisions  map[string]uint64
	projects         map[string]*project
	byName           map[string]string
	unopened         map[string]*unopenedProject
	unopenedByName   map[string]string
}

func (s *Server) now() time.Time { return s.clock().UTC() }

var ErrDataDirInUse = errors.New("data directory lock is held")

func Open(o Options) (*Server, error) {
	return openWithRegistry(o, (*Server).loadSealedProjects)
}

func (s *Server) loadSealedProjects() (registry, error) {
	if err := s.requireRetiredRegistry(); err != nil {
		return registry{}, err
	}
	reg, sealed, err := readRegistryState(s.data)
	if err != nil {
		return registry{}, err
	}
	if !sealed {
		return registry{}, errors.New("missing sealed registry")
	}
	return reg, nil
}

func openWithRegistry(o Options, readProjects func(*Server) (registry, error)) (*Server, error) {
	if !filepath.IsAbs(o.DataDir) {
		return nil, errors.New("server data directory must be an absolute path")
	}
	shutdown, shutdownCancel := context.WithCancel(context.Background())
	opened := false
	defer func() {
		if !opened {
			shutdownCancel()
		}
	}()
	s := &Server{
		maintenance: o.maintenance, migrationFault: o.migrationFault, data: o.DataDir, ttl: o.TTL, renew: o.RenewInterval, log: o.Logger, clock: o.Now, version: o.Version, hooks: o.Hooks, hooksPolicy: o.HooksPolicy,
		projects: map[string]*project{}, byName: map[string]string{}, shutdown: shutdown, shutdownCancel: shutdownCancel, startedAt: time.Now().UTC(),
		openRetryDelay:          o.openRetryDelay,
		openFault:               o.openFault,
		openProjectWorkers:      o.openProjectWorkers,
		offlineImportProject:    o.offlineImportProject,
		startupProgressInterval: o.startupProgressInterval,
		startupProgressWrite:    o.startupProgressWrite,
		migrationLogInterval:    o.migrationLogInterval,
		beforeUnlock:            o.beforeUnlock,
		legacyCleanupRemove:     o.legacyCleanupRemove,
		unopened:                map[string]*unopenedProject{},
		unopenedByName:          map[string]string{},
		remarks:                 o.Remarks,
		uploadSlots:             make(chan struct{}, maxImportUploads),
		importLockWait:          ImportTimeout,
		removeUploadStage:       removeUploadStaging,
		rulesUpdatesEnabled:     o.RulesAutoUpdate,
		rulesCheckInterval:      cmp.Or(o.rulesCheckInterval, defaultRulesCheckInterval),
		rulesAfter:              o.rulesAfter,
		rulesListReleases:       o.rulesListReleases,
		rulesDownloadAsset:      o.rulesDownloadAsset,
		rulesAutoUpdateConfig:   o.rulesAutoUpdateConfig,
		rulesCheckDone:          o.rulesCheckDone,
		rulesWriteFault:         o.rulesWriteFault,
	}
	s.closeOnce = sync.OnceValue(s.close)
	upload := api.DefaultImportUploadLimits()
	if o.ImportUploadLimits != nil {
		upload = *o.ImportUploadLimits
	}
	var err error
	if s.upload, err = newUploadLimits(upload); err != nil {
		return nil, err
	}
	if s.ttl <= 0 {
		s.ttl = DefaultTTL
	}
	if s.renew <= 0 {
		s.renew = DefaultRenewInterval
	}
	if s.renew >= s.ttl {
		return nil, errors.New("renew interval must be shorter than the lease TTL")
	}
	if o.EventMaxAge < 0 || (o.EventMaxAge > 0 && o.EventMaxAge < MinEventMaxAge) {
		return nil, errors.New("event max age must be at least 1h")
	}
	if o.EventMaxRows < 0 || (o.EventMaxRows > 0 && o.EventMaxRows < MinEventMaxRows) {
		return nil, errors.New("event max rows must be at least 1000")
	}
	s.eventMaxAge = cmp.Or(o.EventMaxAge, DefaultEventMaxAge)
	s.eventMaxRows = cmp.Or(o.EventMaxRows, DefaultEventMaxRows)
	s.hostMinPinnedEventSeq = o.MinPinnedEventSeq
	s.minPinnedEventSeq = o.MinPinnedEventSeq
	s.eventRetentionInterval = cmp.Or(o.eventRetentionInterval, defaultEventRetentionInterval)
	if s.log == nil {
		s.log = slog.New(slog.NewJSONHandler(servicectl.Stderr, nil))
	}
	if s.clock == nil {
		s.clock = time.Now
	}
	if err := os.MkdirAll(s.data, 0o700); err != nil {
		return nil, err
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(s.data), s.data, false); err != nil {
		return nil, err
	}
	file, err := fs.OpenLockFile(s.data, filepath.Join(s.data, "server.lock"))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	lock, err := fs.LockExclusiveContext(ctx, file)
	cancel()
	if err != nil {
		file.Close()
		return nil, fmt.Errorf("server data directory %s is in use by another kander server: %w", s.data, ErrDataDirInUse)
	}
	s.lock, s.lockFile = lock, file
	reg, err := readProjects(s)
	if err != nil {
		return nil, errors.Join(err, s.Close())
	}
	if s.maintenance == nil && s.offlineImportProject == "" {
		s.startupProgress = newStartupProgressTracker(s)
	}
	failOpen := func(err error) (*Server, error) {
		if s.startupProgress != nil {
			s.startupProgress.finish(servicectl.StartupStepFailed)
		}
		_ = s.Close()
		return nil, err
	}
	if err := s.loadAdminToken(); err != nil {
		return failOpen(err)
	}
	if err := s.cleanupUploads(); err != nil {
		return failOpen(err)
	}
	if resetPending, err := fs.RegularFileExists(s.data, filepath.Join(s.data, eventResetStateFile)); err != nil {
		return failOpen(err)
	} else if resetPending {
		return failOpen(fmt.Errorf("unfinished event store reset (%s); run kander server maintain --reset-events --maintenance to resume", eventResetStateFile))
	}
	store, err := eventstore.Open(s.data, s.now)
	if err != nil {
		return failOpen(err)
	}
	s.events = newEventHub(store)
	if s.maintenance == nil && s.offlineImportProject == "" && s.hooksPolicy.Enabled {
		if err := s.initEventHooks(); err != nil {
			return failOpen(err)
		}
	}
	if s.maintenance == nil && s.offlineImportProject == "" {
		if err := s.saveEventRetentionPolicy(false); err != nil {
			return failOpen(err)
		}
	}
	if err := s.load(reg); err != nil {
		return failOpen(err)
	}
	if s.maintenance != nil {
		if _, err := s.projectByName(s.maintenance.Project); err != nil {
			_ = s.Close()
			return nil, err
		}
		s.log.Info("offline maintenance complete", "project_name", s.maintenance.Project, "changed_tasks", s.maintenanceChanged)
	} else {
		if s.startupProgress != nil {
			s.startupProgress.finish(servicectl.StartupStepReady)
		}
		s.ready.Store(true)
		s.sweepWorkers.Add(1)
		go s.runStartOrderSweeps()
		for _, p := range s.projects {
			info := p.info
			s.log.Info("project", "name", info.Name, "id", info.ID, "board", info.BoardPath)
		}
		s.log.Info("server ready", "data", s.data, "projects", len(s.projects)+len(s.unopened), "unavailable", len(s.unopened), "duration_ms", time.Since(s.startedAt).Milliseconds())
		if s.offlineImportProject == "" {
			if o.beforeHookDispatcher != nil {
				o.beforeHookDispatcher(s)
			}
			s.eventWorkers.Go(s.runEventRetention)
			if s.eventHooks != nil {
				s.hookWorkers.Go(s.runHookDispatcher)
			}
			if s.rulesUpdatesEnabled {
				s.rulesWorkers.Go(s.runRulesUpdates)
			}
			s.mu.Lock()
			for _, u := range s.unopened {
				s.openWorkers.Go(func() { s.reopenProject(u) })
			}
			s.mu.Unlock()
		}
	}
	opened = true
	s.opened.Store(true)
	return s, nil
}

func (s *Server) Close() error { return s.closeOnce() }

func (s *Server) close() error {
	s.mu.Lock()
	s.closing.Store(true)
	s.ready.Store(false)
	s.mu.Unlock()
	s.shutdownCancel()
	s.servingWorkers.Wait()
	s.openWorkers.Wait()
	s.mu.Lock()
	projects := make([]*project, 0, len(s.projects))
	for _, p := range s.projects {
		projects = append(projects, p)
	}
	s.mu.Unlock()
	s.uploadWorkers.Wait()
	s.gcWorkers.Wait()
	s.rulesWorkers.Wait()
	s.eventWorkers.Wait()
	s.hookWorkers.Wait()
	var err error
	if s.eventHooks != nil {
		drainCtx, cancel := context.WithTimeout(context.Background(), defaultHookShutdownTimeout)
		err = errors.Join(err, s.eventHooks.Shutdown(drainCtx))
		cancel()
		err = errors.Join(err, s.eventHooks.Store().Close())
	}
	s.sweepWorkers.Wait()
	for _, p := range projects {
		p.mu.Lock()
		if p.closeStoreHook != nil {
			p.closeStoreHook()
		}
		p.storeMu.Lock()
		if p.store != nil {
			err = errors.Join(err, p.store.Close())
			p.store = nil
		}
		p.storeMu.Unlock()
		p.mu.Unlock()
		p.releaseRemarks()
	}
	if s.events != nil {
		if s.opened.Load() && s.maintenance == nil && s.offlineImportProject == "" {
			err = errors.Join(err, s.saveEventRetentionPolicy(true))
		}
		err = errors.Join(err, s.events.close())
	}
	if s.lock != nil {
		if s.beforeUnlock != nil {
			s.beforeUnlock()
		}
		err = errors.Join(err, s.lock.Unlock())
		s.lock = nil
	}
	if s.lockFile != nil {
		err = errors.Join(err, s.lockFile.Close())
		s.lockFile = nil
	}
	return err
}

func (s *Server) saveEventRetentionPolicy(cleanShutdown bool) error {
	var pinned uint64
	if cleanShutdown && s.hostMinPinnedEventSeq != nil {
		pinned = s.hostMinPinnedEventSeq()
	}
	policy := eventRetentionPolicy{
		Schema:            1,
		MaxRows:           s.eventMaxRows,
		HasPinnedCallback: s.hostMinPinnedEventSeq != nil,
		PinnedSeq:         pinned,
		CleanShutdown:     cleanShutdown,
	}
	if s.hooksPolicy.Enabled {
		policy.HooksEnabled = true
		policy.HooksDir = s.resolvedHooksDir
		policy.HooksAllowExec = s.hooksPolicy.AllowExecHooks
		policy.HookPinMaxAgeNS = int64(s.hookPinMaxAge())
	}
	return writeEventRetentionPolicy(s.data, policy)
}

func closingError() *api.Error {
	return apiError(api.CodeNotReady, "server is shutting down")
}

type registry struct {
	Projects         []registryProject `json:"projects"`
	BindingRevisions map[string]uint64 `json:"binding_revisions,omitempty"`
	RenameRevisions  map[string]uint64 `json:"rename_revisions,omitempty"`
}

func (s *Server) load(reg registry) error {
	var secret struct {
		Secret string `json:"secret"`
	}
	found, err := readJSON(s.data, "secret.json", &secret)
	if err != nil {
		return err
	}
	if !found {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		secret.Secret = hex.EncodeToString(b)
		if err := writeJSON(s.data, "secret.json", secret); err != nil {
			return err
		}
	}
	if s.secret, err = hex.DecodeString(secret.Secret); err != nil || len(s.secret) < 32 {
		return errors.New("server secret is damaged")
	}
	if err := s.loadHosts(); err != nil {
		return err
	}
	s.loadRulesUpdates()
	s.bindingRevisions = reg.BindingRevisions
	if s.bindingRevisions == nil {
		s.bindingRevisions = map[string]uint64{}
	}
	s.renameRevisions = reg.RenameRevisions
	if s.renameRevisions == nil {
		s.renameRevisions = map[string]uint64{}
	}
	entries := reg.Projects
	projects := make([]api.Project, 0, len(entries))
	online := s.maintenance == nil && s.offlineImportProject == ""
	s.initialLoad = online
	defer func() { s.initialLoad = false }()
	if s.startupProgress != nil {
		s.startupProgress.setStep(servicectl.StartupStepProjects)
	}
	items := make([]projectLoadItem, len(entries))
	hasLegacy := false
	for i, rp := range entries {
		info := rp.apiProject()
		projects = append(projects, info)
		var storeBytes int64
		if st, statErr := os.Stat(projectBoardPathForDir(s.data, rp.Dir)); statErr == nil && st.Mode().IsRegular() {
			storeBytes = st.Size()
		}
		if online && !hasLegacy {
			root := projectRootForDir(s.data, rp.Dir)
			if ok, statErr := fs.DirectoryExists(root, filepath.Join(root, "board")); statErr == nil && ok {
				hasLegacy = true
			}
		}
		items[i] = projectLoadItem{regIndex: i, rp: rp, info: info, storeBytes: storeBytes}
	}
	workerLimit := s.openProjectWorkers
	if workerLimit <= 0 {
		workerLimit = max(1, min(runtime.GOMAXPROCS(0), 8))
	}
	workers := min(len(items), workerLimit)
	if online && !hasLegacy && workers > 1 {
		results := s.openProjectsParallel(items, workers)
		for i, item := range items {
			if err := s.recordOpenedProject(item.info, item.rp.Dir, results[i].project, results[i].err); err != nil {
				for j := i + 1; j < len(results); j++ {
					if results[j].project != nil {
						_ = results[j].project.discardOpen()
					}
				}
				return err
			}
		}
	} else {
		for i, item := range items {
			if s.startupProgress != nil {
				s.startupProgress.beginProject(i+1, len(items), item.info.Name, item.storeBytes)
			}
			if online {
				s.log.Info("opening project", "index", i+1, "total", len(items), "project", item.info.ID, "name", item.info.Name, "store_bytes", item.storeBytes)
			}
			p, err := s.openProject(item.info, item.rp.Dir, s.bindingRevisions[item.info.ID], s.renameRevisions[item.info.ID], true)
			if err := s.recordOpenedProject(item.info, item.rp.Dir, p, err); err != nil {
				return err
			}
		}
	}
	if s.startupProgress != nil {
		s.startupProgress.setStep(servicectl.StartupStepRecovery)
	}
	if online {
		enforceStartupLeaseBarrier(s, projects)
	}
	return nil
}

type projectLoadItem struct {
	regIndex   int
	rp         registryProject
	info       api.Project
	storeBytes int64
}

type projectOpenResult struct {
	project *project
	err     error
}

func (s *Server) openProjectsParallel(items []projectLoadItem, workers int) []projectOpenResult {
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		if c := cmp.Compare(items[b].storeBytes, items[a].storeBytes); c != 0 {
			return c
		}
		return cmp.Compare(items[a].regIndex, items[b].regIndex)
	})
	results := make([]projectOpenResult, len(items))
	var next atomic.Int64
	var started atomic.Int64
	var progMu sync.Mutex
	active := make(map[int]projectLoadItem, workers)
	doneCount := 0
	reportProgressLocked := func() {
		if s.startupProgress == nil || len(active) == 0 {
			return
		}
		var best projectLoadItem
		first := true
		for _, item := range active {
			if first || item.storeBytes > best.storeBytes || (item.storeBytes == best.storeBytes && item.regIndex < best.regIndex) {
				best = item
				first = false
			}
		}
		s.startupProgress.beginProject(min(doneCount+1, len(items)), len(items), best.info.Name, best.storeBytes)
	}
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				pos := int(next.Add(1) - 1)
				if pos >= len(order) {
					return
				}
				idx := order[pos]
				item := items[idx]
				seq := int(started.Add(1))
				progMu.Lock()
				active[idx] = item
				reportProgressLocked()
				progMu.Unlock()
				s.log.Info("opening project", "index", seq, "total", len(items), "project", item.info.ID, "name", item.info.Name, "store_bytes", item.storeBytes)
				p, err := s.openProject(item.info, item.rp.Dir, s.bindingRevisions[item.info.ID], s.renameRevisions[item.info.ID], true)
				results[idx] = projectOpenResult{project: p, err: err}
				progMu.Lock()
				delete(active, idx)
				doneCount++
				reportProgressLocked()
				progMu.Unlock()
			}
		})
	}
	wg.Wait()
	return results
}

func (s *Server) recordOpenedProject(info api.Project, dir string, p *project, openErr error) error {
	openState := boardrecovery.Initial(boardrecovery.Params{})
	if openErr != nil {
		if p != nil {
			_ = p.discardOpen()
		}
		offlineTarget := (s.maintenance != nil && s.maintenance.Project == info.Name) || s.offlineImportProject == info.Name
		next, ok := boardrecovery.Step(openState, boardrecovery.OpenFail{OfflineTarget: offlineTarget}, boardrecovery.Params{})
		if !ok || next.Phase != boardrecovery.ProjectPhaseUnopened {
			return openErr
		}
		u := &unopenedProject{info: info, dir: dir, err: openErr, since: s.now(), attempts: 1}
		s.unopened[info.ID] = u
		s.unopenedByName[info.Name] = info.ID
		s.logOpenFailure(u)
		return nil
	}
	params := boardrecovery.Params{}
	next, ok := boardrecovery.Step(openState, boardrecovery.OpenSucceed{}, params)
	if !ok || !boardrecovery.ServesRequests(next, params) {
		if p != nil {
			_ = p.discardOpen()
		}
		return fmt.Errorf("board recovery kernel refused opening project %s", info.Name)
	}
	s.projects[info.ID] = p
	s.byName[info.Name] = info.ID
	return nil
}

func readRegistry(data string) ([]api.Project, error) {
	reg, _, err := readRegistryState(data)
	if err != nil {
		return nil, err
	}
	out := make([]api.Project, 0, len(reg.Projects))
	for _, rp := range reg.Projects {
		out = append(out, rp.apiProject())
	}
	return out, nil
}

func projectRootForDir(data, dir string) string {
	return filepath.Join(data, "projects", dir)
}

func projectBoardPathForDir(data, dir string) string {
	return filepath.Join(projectRootForDir(data, dir), board.ProjectStoreFilename)
}

func projectRoot(data, name string) string {
	return projectRootForDir(data, api.ProjectDirName(name))
}

func projectBoardPath(data, name string) string {
	return projectBoardPathForDir(data, api.ProjectDirName(name))
}

func (s *Server) attach(info api.Project, dir string, persisted bool) error {
	p, err := s.openProject(info, dir, s.bindingRevisions[info.ID], s.renameRevisions[info.ID], persisted)
	if err != nil {
		return err
	}
	s.projects[info.ID] = p
	s.byName[info.Name] = info.ID
	return nil
}

func (s *Server) openProject(info api.Project, dir string, bindingRevision, renameRevision uint64, persisted bool) (*project, error) {
	if dir == "" {
		dir = api.ProjectDirName(info.Name)
	}
	root := projectRootForDir(s.data, dir)
	if err := ensureDir(s.data, filepath.Join("projects", dir)); err != nil {
		return nil, err
	}
	info.BoardPath = projectBoardPathForDir(s.data, dir)
	p := &project{server: s, info: info, dir: dir, root: root, dbPath: info.BoardPath, bindingRevision: bindingRevision, renameRevision: renameRevision, releaseRemarks: s.routeBoardRemarks(info.BoardPath), pinnedSlots: make(chan struct{}, pinnedReaderSlots)}
	p.setName(info.Name)
	p.committedBindingRev.Store(bindingRevision)
	p.committedRenameRev.Store(renameRevision)
	p.committedBound.Store(persisted && info.Remote != "")
	if persisted {
		p.registeredCreatedAt.Store(info.CreatedAt.UTC().UnixNano())
		p.registeredCommitted.Store(true)
	}
	if s.openFault != nil {
		if err := s.openFault(p); err != nil {
			if closeErr := p.discardOpen(); closeErr != nil {
				return nil, errors.Join(err, closeErr)
			}
			return nil, err
		}
	}
	if err := p.open(); err != nil {
		if closeErr := p.discardOpen(); closeErr != nil {
			return nil, errors.Join(err, closeErr)
		}
		return nil, err
	}
	return p, nil
}

func (p *project) discardOpen() error {
	p.releaseRemarks()
	if st := p.store; st != nil {
		p.store = nil
		return st.Close()
	}
	return nil
}

func (s *Server) routeBoardRemarks(root string) func() {
	if s.remarks == nil {
		return func() {}
	}
	return board.RouteRemarks(root, s.remarks)
}

func (s *Server) register(req api.RegisterProject, meta ...registerMeta) (api.Project, bool, error) {
	remoteValid := req.Remote == "" || api.SafeGitRemote(req.Remote)
	localValid := req.Local == "" || api.IsLocalRemote(req.Local)
	modeValid := req.Mode == "" || req.Mode == "local"
	modeLocal := req.Mode == "local"
	hasRemote := req.Remote != ""
	hasLocal := req.Local != ""
	nameValid := api.ValidProjectName(req.Name)
	baseEv := projectbinding.RegisterNew{
		NameValid:   nameValid,
		RemoteValid: remoteValid,
		LocalValid:  localValid,
		ModeValid:   modeValid,
		ModeLocal:   modeLocal,
		HasRemote:   hasRemote,
		HasLocal:    hasLocal,
	}
	if !remoteValid {
		_, err := s.decideRegisterNew(baseEv, req, apiError(api.CodeInvalidRequest, "Git remote must not contain credentials or query parameters"))
		return api.Project{}, false, err
	}
	if !localValid || !modeValid || (modeLocal && !hasLocal) {
		_, err := s.decideRegisterNew(baseEv, req, apiError(api.CodeInvalidRequest, "invalid local repository binding or mode"))
		return api.Project{}, false, err
	}
	if !nameValid {
		_, err := s.decideRegisterNew(baseEv, req, apiError(api.CodeInvalidRequest, "invalid project name: "+api.ProjectNameRule))
		return api.Project{}, false, err
	}
	if req.ProjectID != "" && !api.ValidProjectID(req.ProjectID) {
		return api.Project{}, false, apiError(api.CodeInvalidRequest, "invalid project_id")
	}
	for {
		s.mu.Lock()
		if s.closing.Load() {
			s.mu.Unlock()
			ev := baseEv
			ev.Closing = true
			_, err := s.decideRegisterNew(ev, req, closingError())
			return api.Project{}, false, err
		}
		if err := s.checkAuthorizedUploadTargetLocked(req.Name, meta); err != nil {
			s.mu.Unlock()
			return api.Project{}, false, err
		}
		if req.ProjectID != "" && s.byName[req.Name] != req.ProjectID && s.unopenedByName[req.Name] != req.ProjectID {
			s.mu.Unlock()
			return api.Project{}, false, apiError(api.CodeProjectMismatch, "project "+req.ProjectID+" is not named "+req.Name)
		}
		if id, ok := s.byName[req.Name]; ok {
			p := s.projects[id]
			s.mu.Unlock()
			info, created, err := s.bindRepository(p, req, meta...)
			if errors.Is(err, errRegisterTargetChanged) {
				continue
			}
			return info, created, err
		}
		break
	}
	defer s.mu.Unlock()
	if uid, ok := s.unopenedByName[req.Name]; ok {
		u := s.unopened[uid]
		ev := baseEv
		ev.Unopened = true
		_, err := s.decideRegisterNew(ev, req, unopenedProjectError(u))
		return api.Project{}, false, err
	}
	id, dir, err := s.allocateProjectIdentityLocked(req.Name)
	if err != nil {
		ev := baseEv
		ev.IdCollision = true
		_, err = s.decideRegisterNew(ev, req, err)
		return api.Project{}, false, err
	}
	if err := refuseOccupiedProjectDir(projectRootForDir(s.data, dir), req.Name); err != nil {
		ev := baseEv
		ev.DirOccupied = true
		_, err = s.decideRegisterNew(ev, req, err)
		return api.Project{}, false, err
	}
	binding, err := s.decideRegisterNew(baseEv, req, nil)
	if err != nil {
		return api.Project{}, false, err
	}
	info := api.Project{ID: id, Name: req.Name, Remote: binding, CreatedAt: s.now()}
	if err := s.attach(info, dir, false); err != nil {
		return api.Project{}, false, err
	}
	p := s.projects[info.ID]
	info = p.view()
	pendingKey, err := p.stageRegisterEvent(meta, info)
	if err != nil {
		err = errors.Join(err, p.discardOpen())
		delete(s.projects, info.ID)
		delete(s.byName, info.Name)
		return api.Project{}, false, err
	}
	if err := s.writeRegistry(); err != nil {
		p.discardPendingControlEvent(pendingKey)
		err = errors.Join(err, p.discardOpen())
		delete(s.projects, info.ID)
		delete(s.byName, info.Name)
		return api.Project{}, false, err
	}
	p.committedBound.Store(info.Remote != "")
	p.registeredCreatedAt.Store(info.CreatedAt.UTC().UnixNano())
	p.registeredCommitted.Store(true)
	p.drainPendingControlEvents(false)
	s.log.Info("project registered", "project", info.ID, "name", info.Name, "board", info.BoardPath)
	return info, true, nil
}

func (s *Server) projectDirTakenLocked(dir string) bool {
	target := strings.ToLower(dir)
	for _, p := range s.projects {
		if strings.ToLower(p.dir) == target {
			return true
		}
	}
	for _, u := range s.unopened {
		if strings.ToLower(u.dir) == target {
			return true
		}
	}
	return false
}

func (s *Server) projectIDTakenLocked(id string) bool {
	return s.projects[id] != nil || s.unopened[id] != nil
}

func defaultSaltedProjectIdentity(name string) (string, string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", "", err
	}
	h := sha256.New()
	_, _ = h.Write([]byte(name))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(salt)
	hash := hex.EncodeToString(h.Sum(nil)[:8])
	prefix := strings.ToLower(name)
	prefix = prefix[:min(len(prefix), 48)]
	return "p-" + hash, prefix + "-" + hash, nil
}

func (s *Server) allocateProjectIdentityLocked(name string) (string, string, error) {
	id, dir := projectIDFor(name), api.ProjectDirName(name)
	if !s.projectIDTakenLocked(id) && !s.projectDirTakenLocked(dir) {
		return id, dir, nil
	}
	gen := s.saltedIDFor
	if gen == nil {
		gen = defaultSaltedProjectIdentity
	}
	for range 16 {
		candID, candDir, err := gen(name)
		if err != nil {
			return "", "", err
		}
		if api.ValidProjectID(candID) && validProjectDirName(candDir) && !s.projectIDTakenLocked(candID) && !s.projectDirTakenLocked(candDir) {
			return candID, candDir, nil
		}
	}
	return "", "", apiError(api.CodeProjectMismatch, "project "+name+" collided with an existing project identity or directory")
}

func (s *Server) writeRegistry() error {
	if s.registryFault != nil {
		if err := s.registryFault(); err != nil {
			return err
		}
	}
	reg := registry{BindingRevisions: s.bindingRevisions, RenameRevisions: s.renameRevisions}
	for _, p := range s.projects {
		reg.Projects = append(reg.Projects, registryProjectFrom(p.info, p.dir))
	}
	for _, u := range s.unopened {
		reg.Projects = append(reg.Projects, registryProjectFrom(u.info, u.dir))
	}
	slices.SortFunc(reg.Projects, func(a, b registryProject) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	if err := writeRegistryState(s.data, reg, true); err != nil {
		return err
	}
	if s.registryReplacedFault != nil {
		return s.registryReplacedFault()
	}
	return nil
}

func refuseOccupiedProjectDir(root, name string) error {
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	dbPath := filepath.Join(root, board.ProjectStoreFilename)
	if exists, err := fs.RegularFileExists(root, dbPath); err != nil {
		return err
	} else if exists {
		var hasTasks bool
		err := board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
			var e error
			hasTasks, e = r.HasTasks()
			return e
		})
		if err != nil {
			return err
		}
		if hasTasks {
			return apiError(api.CodeProjectNotEmpty, "project directory "+root+" already holds tasks of an unregistered project; remove it before registering "+name)
		}
	}
	occupied, err := board.HasTaskEntries(filepath.Join(root, "board"))
	if err != nil {
		return err
	}
	if occupied {
		return apiError(api.CodeProjectNotEmpty, "project directory "+root+" already holds tasks of an unregistered project; remove it before registering "+name)
	}
	return nil
}

func (s *Server) projectInfos() []api.Project {
	s.mu.Lock()
	defer s.mu.Unlock()
	infos := make([]api.Project, 0, len(s.projects))
	for _, p := range s.projects {
		infos = append(infos, p.info)
	}
	for _, u := range s.unopened {
		infos = append(infos, u.info)
	}
	slices.SortFunc(infos, func(a, b api.Project) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return infos
}

func (s *Server) project(id string) (*project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[id]
	if !ok {
		if u := s.unopened[id]; u != nil {
			return nil, unopenedProjectError(u)
		}
		return nil, apiError(api.CodeNotFound, "project "+id+" does not exist")
	}
	return p, nil
}

func (s *Server) listProjects() []api.Project {
	s.mu.Lock()
	defer s.mu.Unlock()
	projects := make([]api.Project, 0, len(s.projects))
	for _, p := range s.projects {
		projects = append(projects, p.view())
	}
	slices.SortFunc(projects, func(a, b api.Project) int {
		if c := cmp.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return projects
}

func (s *Server) projectByName(name string) (api.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byName[name]
	if !ok {
		if uid, ok := s.unopenedByName[name]; ok {
			if u := s.unopened[uid]; u != nil {
				return api.Project{}, unopenedProjectError(u)
			}
		}
		return api.Project{}, apiError(api.CodeNotFound, "project "+name+" is not registered")
	}
	return s.projects[id].view(), nil
}

func (p *project) lockBoard() error {
	return p.lockBoardOnWait(nil)
}

func (p *project) lockBoardOnWait(onWait func()) error {
	if p.server.closing.Load() {
		return closingError()
	}
	if !p.mu.TryLock() {
		if onWait != nil {
			onWait()
		}
		p.mu.Lock()
	}
	if p.server.closing.Load() {
		p.mu.Unlock()
		return closingError()
	}
	return nil
}

func (p *project) unlockBoard() {
	if p.outboxPending && p.store != nil {
		p.drainOutbox()
	}
	p.mu.Unlock()
}

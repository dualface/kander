// Package server implements kander server: the single-instance board server of the
// distributed architecture. It owns every board below its data directory,
// decides task ownership with leases, and serves the /api/v1 contract of
// the public api package. It runs no Git, stores no code, and offers no generic
// file or command interface. See docs/distributed-server.md.
package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/statemachine/boardrecovery"
	"github.com/dualface/kander/v2/internal/statemachine/projectbinding"
	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
	"github.com/dualface/kander/v2/internal/statemachine/reviewpublication"
)

// projectIDFor derives project IDs; tests replace it to force a collision.
var projectIDFor = api.ProjectID

// Defaults of the lease protocol; the server decides time.
const (
	DefaultTTL           = api.DefaultTTL
	DefaultRenewInterval = api.DefaultRenewInterval

	DefaultEventMaxAge                  = 30 * 24 * time.Hour
	MinEventMaxAge                      = time.Hour
	DefaultEventMaxRows           int64 = 200_000
	MinEventMaxRows               int64 = 1000
	defaultEventRetentionInterval       = 15 * time.Minute
)

// Options configure one server instance.
type Options struct {
	offlineImportProject   string
	maintenance            *maintenanceRequest
	indexFault             func(*project, string) error
	indexRetryDelay        func(attempt int) time.Duration
	openRetryDelay         func(attempt int, computed time.Duration) time.Duration
	eventRetentionInterval time.Duration
	DataDir                string
	TTL                    time.Duration
	RenewInterval          time.Duration
	Logger                 *slog.Logger
	Hooks                  Hooks
	// Remarks receives board remarks for this instance when set.
	Remarks func(code, text string)
	// Now overrides the clock in tests.
	Now     func() time.Time
	Version string
	// Ready, when set, is called with the listen address once RunForeground can serve.
	Ready func(listen string)
	// ImportUploadLimits bound board uploads; nil uses
	// api.DefaultImportUploadLimits.
	ImportUploadLimits *api.ImportUploadLimits
	// EventMaxAge caps event retention age; zero uses DefaultEventMaxAge (30d).
	EventMaxAge time.Duration
	// EventMaxRows caps retained rows in events.sqlite; zero uses DefaultEventMaxRows (200,000).
	EventMaxRows int64
	// MinPinnedEventSeq, when set, protects events with seq >= returned value from pruning.
	MinPinnedEventSeq func() uint64
	// resetEventsFault injects deterministic mid-drain failures in ResetEvents tests.
	resetEventsFault func(stage, name string) error
}

// Server is one opened data directory. Open takes its exclusive lock; Close
// releases it.
type Server struct {
	offlineImportProject string
	openRetryDelay       func(attempt int, computed time.Duration) time.Duration
	openWorkers          sync.WaitGroup
	maintenance          *maintenanceRequest
	maintenanceChanged   int
	importFault          func(string) error
	documentLockWait     func()        // Reports a contended document PUT in tests.
	importLockWait       time.Duration // ImportTimeout; tests shorten it
	removeUploadStage    func(*fs.TempDir) error
	syncImportStage      func(root, dir string, files, dirs []string) error
	upload               uploadLimits
	createFault          func(api.Task)
	registryFault        func() error
	publicationObserver  func(reviewpublication.State, reviewpublication.Event, reviewpublication.State, bool)
	policyObserver       func(projectpolicy.State, projectpolicy.Event, projectpolicy.State, bool)
	bindingObserver      func(projectbinding.State, projectbinding.Event, projectbinding.State, bool)
	indexFault           func(*project, string) error
	publicationFault     func(stage string) error // Interrupts a board publication in tests.
	indexRetryDelay      func(attempt int) time.Duration
	data                 string
	ttl                  time.Duration
	renew                time.Duration
	log                  *slog.Logger
	remarks              func(code, text string)
	clock                func() time.Time
	version              string
	hooks                Hooks
	listen               string
	startedAt            time.Time
	adminToken           string
	shutdown             context.Context
	shutdownCancel       context.CancelFunc
	secret               []byte
	lock                 *fs.ExclusiveLock
	lockFile             *os.File
	ready                atomic.Bool
	servingOnce          sync.Once
	servingWorkers       sync.WaitGroup
	closing              atomic.Bool
	closeOnce            func() error
	indexWorkers         sync.WaitGroup
	uploadWorkers        sync.WaitGroup
	uploadSlots          chan struct{}
	// gcBusy admits one gc at a time; gcWorkers lets Close wait for it.
	gcBusy    atomic.Bool
	gcWorkers sync.WaitGroup
	// gcReported is a test hook: when set, the gc goroutine calls it after
	// it hands the report to the waiting request and before it exits.
	gcReported func()
	// hosts holds the hosts that sent heartbeats (hosts.go); sweepWorkers
	// lets Close wait for the start order sweeps (start_orders.go).
	hosts        hostBook
	sweepWorkers sync.WaitGroup
	// events is the server-level authoritative SQLite event hub.
	events                 *eventHub
	eventWorkers           sync.WaitGroup
	eventMaxAge            time.Duration
	eventMaxRows           int64
	minPinnedEventSeq      func() uint64
	eventRetentionInterval time.Duration
	opened                 atomic.Bool
	// controlStageHook is a test hook invoked after persisting a pending control
	// event intent and before committing the business state.
	controlStageHook func(kind string)

	mu               sync.Mutex
	bindingRevisions map[string]uint64
	projects         map[string]*project
	byName           map[string]string
	unopened         map[string]*unopenedProject
}

func (s *Server) now() time.Time { return s.clock().UTC() }

// ErrDataDirInUse reports that another process holds the data directory lock:
// a serving instance or another offline command.
var ErrDataDirInUse = errors.New("data directory lock is held")

// Open locks the data directory against a second instance, then recovers
// registered projects before reporting ready. A project that fails to open
// remains unavailable with not_ready while the server retries it in the background.
func Open(o Options) (*Server, error) {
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
		maintenance: o.maintenance, indexFault: o.indexFault, data: o.DataDir, ttl: o.TTL, renew: o.RenewInterval, log: o.Logger, clock: o.Now, version: o.Version, hooks: o.Hooks,
		projects: map[string]*project{}, byName: map[string]string{}, shutdown: shutdown, shutdownCancel: shutdownCancel, startedAt: time.Now().UTC(),
		indexRetryDelay:      o.indexRetryDelay,
		openRetryDelay:       o.openRetryDelay,
		offlineImportProject: o.offlineImportProject,
		unopened:             map[string]*unopenedProject{},
		remarks:              o.Remarks,
		uploadSlots:          make(chan struct{}, maxImportUploads),
		importLockWait:       ImportTimeout,
		removeUploadStage:    removeUploadStaging,
		syncImportStage:      fs.SyncTree,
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
	if err := s.loadAdminToken(); err != nil {
		s.Close()
		return nil, err
	}
	if err := s.cleanupUploads(); err != nil {
		s.Close()
		return nil, err
	}
	if resetPending, err := fs.RegularFileExists(s.data, filepath.Join(s.data, eventResetStateFile)); err != nil {
		s.Close()
		return nil, err
	} else if resetPending {
		s.Close()
		return nil, fmt.Errorf("unfinished event store reset (%s); run kander server maintain --reset-events --maintenance to resume", eventResetStateFile)
	}
	store, err := eventstore.Open(s.data, s.now)
	if err != nil {
		s.Close()
		return nil, err
	}
	s.events = newEventHub(store)
	if s.maintenance == nil && s.offlineImportProject == "" {
		if err := s.saveEventRetentionPolicy(false); err != nil {
			s.Close()
			return nil, err
		}
	}
	if err := s.load(); err != nil {
		s.Close()
		return nil, err
	}
	if s.maintenance != nil {
		if _, err := s.projectByName(s.maintenance.Project); err != nil {
			_ = s.Close()
			return nil, err
		}
		s.log.Info("offline maintenance complete", "project_name", s.maintenance.Project, "changed_tasks", s.maintenanceChanged)
	} else {
		s.ready.Store(true)
		s.sweepWorkers.Add(1)
		go s.runStartOrderSweeps()
		for _, p := range s.projects {
			info := p.info
			s.log.Info("project", "name", info.Name, "id", info.ID, "board", info.BoardPath)
		}
		s.log.Info("server ready", "data", s.data, "projects", len(s.projects)+len(s.unopened), "unavailable", len(s.unopened))
		if s.offlineImportProject == "" {
			s.eventWorkers.Go(s.runEventRetention)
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

// Close waits for operations holding a project lock and rejects later project
// operations with not_ready before releasing the data directory lock.
func (s *Server) Close() error { return s.closeOnce() }

func (s *Server) close() error {
	s.mu.Lock()
	s.closing.Store(true)
	s.ready.Store(false)
	s.mu.Unlock()
	s.shutdownCancel()
	// Wait for any in-flight serving-activation lease barrier before waiting
	// for openWorkers, closing indexes, or releasing server.lock.
	s.servingWorkers.Wait()
	// An opener either published before closing or discards its private project.
	s.openWorkers.Wait()
	// Registration holds mu through publication. Snapshot its projects, then
	// release mu before taking project locks because bindRepository takes them first.
	s.mu.Lock()
	projects := make([]*project, 0, len(s.projects))
	for _, p := range s.projects {
		projects = append(projects, p)
	}
	s.mu.Unlock()
	s.uploadWorkers.Wait()
	// A gc stops at its next batch once shutdown is cancelled above.
	s.gcWorkers.Wait()
	s.eventWorkers.Wait()
	s.sweepWorkers.Wait()
	var err error
	for _, p := range projects {
		p.mu.Lock()
		if p.index != nil {
			err = errors.Join(err, p.index.Close())
			p.index = nil
		}
		p.mu.Unlock()
	}
	// A publisher can start a worker only before this project-lock barrier.
	s.indexWorkers.Wait()
	for _, p := range projects {
		p.releaseRemarks()
	}
	if s.events != nil {
		if s.opened.Load() && s.maintenance == nil && s.offlineImportProject == "" {
			err = errors.Join(err, s.saveEventRetentionPolicy(true))
		}
		err = errors.Join(err, s.events.close())
	}
	if s.lock != nil {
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
	if cleanShutdown && s.minPinnedEventSeq != nil {
		pinned = s.minPinnedEventSeq()
	}
	return writeEventRetentionPolicy(s.data, eventRetentionPolicy{
		Schema:            1,
		MaxRows:           s.eventMaxRows,
		HasPinnedCallback: s.minPinnedEventSeq != nil,
		PinnedSeq:         pinned,
		CleanShutdown:     cleanShutdown,
	})
}

func closingError() *api.Error {
	return apiError(api.CodeNotReady, "server is shutting down")
}

type registry struct {
	Projects         []api.Project     `json:"projects"`
	BindingRevisions map[string]uint64 `json:"binding_revisions,omitempty"`
}

func (s *Server) load() error {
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
	var reg registry
	if _, err := readJSON(s.data, "projects.json", &reg); err != nil {
		return err
	}
	s.bindingRevisions = reg.BindingRevisions
	if s.bindingRevisions == nil {
		s.bindingRevisions = map[string]uint64{}
	}
	projects, err := readRegistry(s.data)
	if err != nil {
		return err
	}
	for _, info := range projects {
		openState := boardrecovery.Initial(boardrecovery.Params{})
		if err := s.attach(info, true); err != nil {
			offlineTarget := (s.maintenance != nil && s.maintenance.Project == info.Name) || s.offlineImportProject == info.Name
			next, ok := boardRecoveryStep(openState, boardrecovery.OpenFail{OfflineTarget: offlineTarget}, boardrecovery.Params{})
			if !ok || next.Phase != boardrecovery.ProjectPhaseUnopened {
				return err
			}
			u := &unopenedProject{info: info, err: err, since: s.now(), attempts: 1}
			s.unopened[info.ID] = u
			s.logOpenFailure(u)
		} else {
			params := boardrecovery.Params{}
			next, ok := boardRecoveryStep(openState, boardrecovery.OpenSucceed{}, params)
			if !ok || !boardrecovery.ServesRequests(next, params) || !next.IndexValid || !boardrecovery.LeasesReady(next, params) {
				return fmt.Errorf("board recovery kernel refused opening project %s", info.Name)
			}
		}
	}
	// Enforce the startup lease publication barrier across all opened projects
	// before Server.load returns and HTTP serving starts.
	if s.maintenance == nil && s.offlineImportProject == "" {
		enforceStartupLeaseBarrier(s, projects)
	}
	return nil
}

// readRegistry reads projects.json and refuses entries whose name breaks the
// project name rule or whose ID is not derived from the name. Such entries
// come from an older development build, whose data is not migrated.
func readRegistry(data string) ([]api.Project, error) {
	var reg registry
	if _, err := readJSON(data, "projects.json", &reg); err != nil {
		return nil, err
	}
	for i, info := range reg.Projects {
		if !api.ValidProjectName(info.Name) || info.ID != api.ProjectID(info.Name) {
			return nil, errors.New("server data directory " + data + " holds project " + info.ID + " (" + info.Name + ") from an older development build; remove the data directory and import the boards again")
		}
		reg.Projects[i].BoardPath = projectBoardPath(data, info.Name)
	}
	return reg.Projects, nil
}

// projectRoot is the directory of one project below the data directory.
func projectRoot(data, name string) string {
	return filepath.Join(data, "projects", api.ProjectDirName(name))
}

func projectBoardPath(data, name string) string {
	return filepath.Join(projectRoot(data, name), "board")
}

func (s *Server) attach(info api.Project, persisted bool) error {
	p, err := s.openProject(info, s.bindingRevisions[info.ID], persisted)
	if err != nil {
		return err
	}
	s.projects[info.ID] = p
	s.byName[info.Name] = info.ID
	return nil
}

// openProject owns an unpublished project until it succeeds. The caller reads
// bindingRevision under s.mu, or during the single-threaded initial load.
// persisted is true when info was read from projects.json and false during a
// brand-new registration before writeRegistry commits.
func (s *Server) openProject(info api.Project, bindingRevision uint64, persisted bool) (*project, error) {
	root := projectRoot(s.data, info.Name)
	if err := ensureDir(s.data, filepath.Join("projects", api.ProjectDirName(info.Name))); err != nil {
		return nil, err
	}
	info.BoardPath = filepath.Join(root, "board")
	p := &project{server: s, info: info, root: root, board: info.BoardPath, bindingRevision: bindingRevision, releaseRemarks: s.routeBoardRemarks(info.BoardPath)}
	p.committedBindingRev.Store(bindingRevision)
	p.committedBound.Store(persisted && info.Remote != "")
	if persisted {
		p.registeredCreatedAt.Store(info.CreatedAt.UTC().UnixNano())
		p.registeredCommitted.Store(true)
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
	if idx := p.index; idx != nil {
		p.index = nil
		return idx.Close()
	}
	return nil
}

func (s *Server) routeBoardRemarks(root string) func() {
	if s.remarks == nil {
		return func() {}
	}
	return board.RouteRemarks(root, s.remarks)
}

// register returns the project of name, creating it on first use. The remote
// of the first registration binds the name; a different remote is refused.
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
	s.mu.Lock()
	if s.closing.Load() {
		s.mu.Unlock()
		ev := baseEv
		ev.Closing = true
		_, err := s.decideRegisterNew(ev, req, closingError())
		return api.Project{}, false, err
	}
	if id, ok := s.byName[req.Name]; ok {
		p := s.projects[id]
		s.mu.Unlock()
		return s.bindRepository(p, req, meta...)
	}
	defer s.mu.Unlock()
	if u := s.unopened[api.ProjectID(req.Name)]; u != nil && u.info.Name == req.Name {
		ev := baseEv
		ev.Unopened = true
		_, err := s.decideRegisterNew(ev, req, unopenedError(u.info.Name))
		return api.Project{}, false, err
	}
	id := projectIDFor(req.Name)
	if other, ok := s.projects[id]; ok {
		ev := baseEv
		ev.IdCollision = true
		_, err := s.decideRegisterNew(ev, req, apiError(api.CodeProjectMismatch, "project "+req.Name+" derives ID "+id+", which project "+other.info.Name+" already uses"))
		return api.Project{}, false, err
	}
	if other := s.unopened[id]; other != nil {
		ev := baseEv
		ev.IdCollision = true
		_, err := s.decideRegisterNew(ev, req, apiError(api.CodeProjectMismatch, "project "+req.Name+" derives ID "+id+", which project "+other.info.Name+" already uses"))
		return api.Project{}, false, err
	}
	if err := refuseOccupiedProjectDir(s.data, req.Name); err != nil {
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
	if err := s.attach(info, false); err != nil {
		return api.Project{}, false, err
	}
	p := s.projects[info.ID]
	info = p.view()
	pendingRel, err := p.stageRegisterEvent(meta, info)
	if err != nil {
		err = errors.Join(err, p.index.Close())
		p.releaseRemarks()
		delete(s.projects, info.ID)
		delete(s.byName, info.Name)
		return api.Project{}, false, err
	}
	if err := s.writeRegistry(); err != nil {
		p.discardPendingControlEvent(pendingRel)
		err = errors.Join(err, p.index.Close())
		p.releaseRemarks()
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

// writeRegistry replaces projects.json with the registered projects. The
// caller holds s.mu.
func (s *Server) writeRegistry() error {
	if s.registryFault != nil {
		if err := s.registryFault(); err != nil {
			return err
		}
	}
	reg := registry{BindingRevisions: s.bindingRevisions}
	for _, p := range s.projects {
		stored := p.info
		stored.BoardPath = ""
		reg.Projects = append(reg.Projects, stored)
	}
	for _, u := range s.unopened {
		stored := u.info
		stored.BoardPath = ""
		reg.Projects = append(reg.Projects, stored)
	}
	slices.SortFunc(reg.Projects, func(a, b api.Project) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return writeJSON(s.data, "projects.json", reg)
}

// refuseOccupiedProjectDir lets a new registration reuse an existing project
// directory only while its board holds no task. Such a directory is left when
// a registration attached it but failed to write projects.json.
func refuseOccupiedProjectDir(data, name string) error {
	root := projectRoot(data, name)
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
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

// projectInfos lists the registered projects in creation order.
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
			return nil, unopenedError(u.info.Name)
		}
		return nil, apiError(api.CodeNotFound, "project "+id+" does not exist")
	}
	return p, nil
}

func (s *Server) projectByName(name string) (api.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byName[name]
	if !ok {
		if u := s.unopened[api.ProjectID(name)]; u != nil && u.info.Name == name {
			return api.Project{}, unopenedError(name)
		}
		return api.Project{}, apiError(api.CodeNotFound, "project "+name+" is not registered")
	}
	return s.projects[id].view(), nil
}

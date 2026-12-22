package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/servicectl"
)

const gcLivenessAge = 24 * time.Hour

var gcCompact func(context.Context, string, board.CompactionOptions) (board.CompactionReport, error)

var gcBeforeCommit func() error

var errGCProjectBusy = errors.New("another maintenance operation of this project is running; the project was skipped")

type gcOptions struct {
	project   string
	dryRun    bool
	olderThan time.Duration
	logKeep   int64
}

type gcTarget struct {
	id, name, root, db string
	store              *board.Store
	enter, lock        func() (unlock func(), err error)
}

func (p *project) tryLockBoard() error {
	if !p.mu.TryLock() {
		return apiError(api.CodeNotReady, "project "+p.currentName()+" was busy; its remaining receipts were skipped")
	}
	if p.server.closing.Load() {
		p.mu.Unlock()
		return closingError()
	}
	return nil
}

type gcRun struct {
	data, version     string
	now               func() time.Time
	targets           []gcTarget
	events            *eventHub
	eventMaxRows      int64
	minPinnedEventSeq func() uint64
	collectOutboxIDs  func(context.Context) ([]string, error)
}

func validGC(req api.ServerGCRequest, known func(string) bool) (gcOptions, error) {
	o := gcOptions{project: req.Project, dryRun: req.DryRun, logKeep: req.LogKeep}
	if req.Project != "" && !api.ValidProjectName(req.Project) {
		return o, apiError(api.CodeInvalidRequest, "invalid gc project name: "+api.ProjectNameRule)
	}
	if req.Project != "" && !known(req.Project) {
		return o, apiError(api.CodeNotFound, "project "+req.Project+" is not registered")
	}
	olderThan, err := time.ParseDuration(req.OlderThan)
	if err != nil || olderThan < command.MinRetention {
		return o, apiError(api.CodeInvalidRequest, "gc older_than must be a Go duration of at least 1h")
	}
	if req.LogKeep < command.MinLogKeep {
		return o, apiError(api.CodeInvalidRequest, "gc log_keep must be at least 1 MiB")
	}
	o.olderThan = olderThan
	return o, nil
}

func (s *Server) gcTargets(project string) []gcTarget {
	var targets []gcTarget
	for _, info := range s.projectInfos() {
		if project != "" && info.Name != project {
			continue
		}
		p, err := s.project(info.ID)
		if err != nil {
			continue
		}
		targets = append(targets, gcTarget{
			id: info.ID, name: info.Name, root: p.root, db: p.dbPath, store: p.store,
			enter: func() (func(), error) {
				if !p.maintenance.TryLock() {
					return nil, errGCProjectBusy
				}
				return p.maintenance.Unlock, nil
			},
			lock: func() (func(), error) {
				if err := p.tryLockBoard(); err != nil {
					return nil, err
				}
				return p.unlockBoard, nil
			},
		})
	}
	slices.SortFunc(targets, func(a, b gcTarget) int { return strings.Compare(a.name, b.name) })
	return targets
}

func (g gcRun) run(ctx context.Context, o gcOptions) api.ServerGCReport {
	report := api.ServerGCReport{DryRun: o.dryRun, Projects: []api.ServerGCProject{}}
	for _, target := range g.targets {
		if err := ctx.Err(); err != nil {
			report.Errors = append(report.Errors, "gc stopped before project "+target.name+": "+err.Error())
			break
		}
		project := api.ServerGCProject{ID: target.id, Name: target.name}
		if leave, err := target.enter(); err != nil {
			project.Errors = append(project.Errors, err.Error())
		} else {
			g.runProject(ctx, target, o, &project)
			leave()
		}
		report.Projects = append(report.Projects, project)
	}
	if o.project == "" && ctx.Err() == nil {
		trim, err := servicectl.TrimLog(g.data, o.logKeep, o.dryRun)
		report.Log = &api.ServerGCLog{Path: trim.Path, Size: trim.Size, Bytes: trim.Bytes, Recovered: trim.Recovered}
		if err != nil {
			report.Log.Kept = err.Error()
		}
		g.pruneEvents(ctx, o, &report)
	}
	return report
}

func (g gcRun) runProject(ctx context.Context, target gcTarget, o gcOptions, project *api.ServerGCProject) {
	if target.store != nil {
		unlock, err := target.lock()
		if err != nil {
			project.Errors = append(project.Errors, err.Error())
			return
		}
		defer unlock()
		g.runStore(ctx, target.store, o, project)
		return
	}
	if hasDB, err := fs.RegularFileExists(target.root, target.db); err != nil {
		project.Errors = append(project.Errors, err.Error())
		return
	} else if !hasDB {
		if hasLegacy, lerr := fs.DirectoryExists(target.root, filepath.Join(target.root, "board")); lerr != nil {
			project.Errors = append(project.Errors, lerr.Error())
		} else if hasLegacy {
			project.Errors = append(project.Errors, "project "+target.name+" uses the legacy v2-beta file layout; start the online server to migrate it automatically, or run `kander server maintain --project "+target.name+" --maintenance` first")
		}
		return
	}
	if o.dryRun {
		if err := board.WithReadOnlySnapshot(target.db, func(r *board.ReadTx) error {
			g.dryRunReadTx(ctx, target.db, r, o, project)
			return nil
		}); err != nil {
			project.Errors = append(project.Errors, err.Error())
		}
		return
	}
	store, err := board.OpenStore(target.db)
	if err != nil {
		project.Errors = append(project.Errors, err.Error())
		return
	}
	store.WithClock(g.now)
	defer func() {
		if cerr := store.Close(); cerr != nil {
			project.Errors = append(project.Errors, cerr.Error())
		}
	}()
	g.runStore(ctx, store, o, project)
}

func (g gcRun) compactStore(ctx context.Context, dbPath string, r *board.ReadTx, tx *board.Tx, compOpts board.CompactionOptions) (board.CompactionReport, error) {
	if gcCompact != nil {
		return gcCompact(ctx, dbPath, compOpts)
	}
	if tx != nil {
		return tx.CompactReviewRuns(compOpts)
	}
	return r.DryRunCompactReviewRuns(compOpts)
}

func (g gcRun) dryRunReadTx(ctx context.Context, dbPath string, r *board.ReadTx, o gcOptions, project *api.ServerGCProject) {
	compOpts := board.CompactionOptions{OlderThan: o.olderThan, Now: g.now(), DryRun: true, KanderVersion: g.version}
	compRes, compErr := g.compactStore(ctx, dbPath, r, nil, compOpts)
	applyCompactionReport(compRes, compErr, project)
	_ = g.runExpireReceipts(r, nil, o, project)
	_ = g.runExpireRosters(r, nil, o, project)
}

func (g gcRun) runStore(ctx context.Context, store *board.Store, o gcOptions, project *api.ServerGCProject) {
	if o.dryRun {
		if err := store.Read(ctx, func(r *board.ReadTx) error { g.dryRunReadTx(ctx, store.Path(), r, o, project); return nil }); err != nil {
			project.Errors = append(project.Errors, err.Error())
		}
		return
	}
	compOpts := board.CompactionOptions{OlderThan: o.olderThan, Now: g.now(), KanderVersion: g.version}
	staged := *project
	if err := store.Write(ctx, func(tx *board.Tx) error {
		compRes, compErr := g.compactStore(ctx, store.Path(), nil, tx, compOpts)
		applyCompactionReport(compRes, compErr, &staged)
		if compErr != nil {
			return errors.New("review run compaction: " + compErr.Error())
		}
		if err := ctx.Err(); err != nil {
			return errors.New("gc stopped: " + err.Error())
		}
		if err := g.runExpireReceipts(&tx.ReadTx, tx, o, &staged); err != nil {
			return err
		}
		if err := g.runExpireRosters(&tx.ReadTx, tx, o, &staged); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return errors.New("gc stopped: " + err.Error())
		}
		if gcBeforeCommit != nil {
			return gcBeforeCommit()
		}
		return nil
	}); err != nil {
		project.Errors = append(project.Errors, err.Error())
		return
	}
	*project = staged
	if err := store.Checkpoint(ctx); err != nil {
		project.Errors = append(project.Errors, "sqlite checkpoint: "+err.Error())
	}
}

func applyCompactionReport(result board.CompactionReport, err error, project *api.ServerGCProject) {
	project.Compaction.Runs, project.Compaction.Files, project.Compaction.Bytes = len(result.Runs), result.Files, result.Bytes
	for _, skipped := range result.Skipped {
		if board.CompactionSkippedProtectiveOnly(skipped.Conditions) {
			project.Compaction.Kept = append(project.Compaction.Kept, api.ServerGCKept{ID: skipped.RunID, Reason: skipped.Reason})
		}
	}
	project.Warnings = append(project.Warnings, result.Warnings...)
	if err != nil {
		project.Errors = append(project.Errors, "review run compaction: "+err.Error())
	}
}

type receiptBindingFacts struct {
	retained   map[string]bool
	r          *board.ReadTx
	view       *board.Board
	viewErr    error
	membership *board.Membership
}

func (f *receiptBindingFacts) boardView() (*board.Board, error) {
	if f.view == nil && f.viewErr == nil {
		if v, err := f.r.BoardView(); err != nil {
			f.viewErr = err
		} else {
			f.view = &v
			f.retained, f.viewErr = f.r.RetainedHandoffTasks()
		}
	}
	return f.view, f.viewErr
}

func (f *receiptBindingFacts) taskState(taskID string) (string, bool, error) {
	v, err := f.boardView()
	if err != nil {
		return "", false, err
	}
	id, err := board.NormalizeTaskID(taskID)
	if err != nil {
		return "", false, nil
	}
	if f.retained[id] {
		return "", false, nil
	}
	entry, ok := v.Entries[id]
	return entry.State, ok, nil
}

func (f *receiptBindingFacts) groupEnded(group string) (bool, error) {
	v, err := f.boardView()
	if err != nil {
		return false, err
	}
	if f.membership == nil {
		m := v.GroupMembership()
		f.membership = &m
	}
	members := f.membership.Groups[group]
	if len(members) == 0 || f.membership.ErrFor(group) != nil {
		return false, nil
	}
	for _, id := range members {
		if entry, ok := v.Entries[id]; !ok || (entry.State != "archived" && entry.State != "trash") {
			return false, nil
		}
	}
	return true, nil
}

func (g gcRun) runExpireReceipts(r *board.ReadTx, tx *board.Tx, o gcOptions, project *api.ServerGCProject) error {
	rows, err := r.ListReceipts()
	if err != nil {
		if tx != nil {
			return errors.New("idempotency receipts: " + err.Error())
		}
		project.Errors = append(project.Errors, "idempotency receipts: "+err.Error())
		return nil
	}
	facts, now := &receiptBindingFacts{r: r}, g.now()
	for _, row := range rows {
		id := strings.TrimSuffix(row.ReceiptKey, ".json")
		var rec receipt
		if err := json.Unmarshal(row.Payload, &rec); err != nil {
			project.Receipts.Kept = append(project.Receipts.Kept, api.ServerGCKept{ID: id, Reason: "damaged receipt: " + err.Error()})
			continue
		}
		due, err := receiptDueSQLite(rec, now, o.olderThan, facts)
		if err != nil {
			project.Receipts.Kept = append(project.Receipts.Kept, api.ServerGCKept{ID: id, Reason: err.Error()})
			continue
		}
		if !due {
			continue
		}
		if tx != nil {
			if _, err := tx.DeleteReceipt(row.ReceiptKey); err != nil {
				return errors.New("delete idempotency receipt " + id + ": " + err.Error())
			}
		}
		project.Receipts.Files++
		project.Receipts.Bytes += int64(len(row.Payload))
	}
	return nil
}

func livenessReceipt(operation string) bool {
	return strings.HasPrefix(operation, "observation:") || strings.HasPrefix(operation, "group-observation:")
}

type receiptBinding struct{ kind, id string }

var receiptOperations = map[string]string{
	"move": "task", "put": "task", "claim": "task", "takeover": "task", "reclaim": "task", "execution": "task",
	"dispatch": "task", "delivery": "task", "assign": "task", "confirm": "task", "request": "task",
	"answer": "task", "decision-human": "task", "decision-leader": "task", "decision-mode": "task",
}

func bindingOf(operation string) receiptBinding {
	prefix, rest, ok := strings.Cut(operation, ":")
	kind := receiptOperations[prefix]
	id, _, _ := strings.Cut(rest, ":")
	if !ok || kind == "" || id == "" {
		return receiptBinding{}
	}
	return receiptBinding{kind: kind, id: id}
}

var refusedOnceTerminal = map[string]bool{"claim": true, "takeover": true, "reclaim": true, "confirm": true}

const groupReleasePrefix = "group-release:"

func receiptDueSQLite(r receipt, now time.Time, olderThan time.Duration, facts *receiptBindingFacts) (bool, error) {
	if r.Status != receiptDone || r.CreatedAt.IsZero() {
		return false, nil
	}
	age := now.Sub(r.CreatedAt)
	if livenessReceipt(r.Operation) {
		return age >= gcLivenessAge, nil
	}
	if age < olderThan {
		return false, nil
	}
	if group, ok := strings.CutPrefix(r.Operation, groupReleasePrefix); ok {
		if group == "" || r.HTTP != http.StatusOK {
			return false, nil
		}
		return facts.groupEnded(group)
	}
	binding := bindingOf(r.Operation)
	if binding.kind != "task" {
		return false, nil
	}
	state, found, err := facts.taskState(binding.id)
	if err != nil || !found {
		return false, err
	}
	prefix, _, _ := strings.Cut(r.Operation, ":")
	if refusedOnceTerminal[prefix] {
		return state == "done" || state == "archived" || state == "trash", nil
	}
	return state == "archived", nil
}

type activeIntegrationBinding struct {
	active                                    bool
	target, digest, group, clientHash, genStr string
}

func (b activeIntegrationBinding) matches(s []string) bool {
	return b.active && len(s) == 5 && s[0] == b.target && s[1] == b.digest && s[2] == b.group && s[3] == b.clientHash && s[4] == b.genStr
}

func (g gcRun) runExpireRosters(r *board.ReadTx, tx *board.Tx, o gcOptions, project *api.ServerGCProject) error {
	parts, err := r.ListAllRosterParts()
	if err != nil {
		if tx != nil {
			return errors.New("staged rosters: " + err.Error())
		}
		project.Errors = append(project.Errors, "staged rosters: "+err.Error())
		return nil
	}
	if len(parts) == 0 {
		return nil
	}
	type subjectKey struct{ kind, subject string }
	type rosterGroup struct {
		key       subjectKey
		count     int
		latestMod time.Time
		hasMod    bool
		bytes     int64
	}
	grouped := map[subjectKey]*rosterGroup{}
	var order []subjectKey
	for _, part := range parts {
		k := subjectKey{part.Kind, part.SubjectKey}
		grp := grouped[k]
		if grp == nil {
			grp = &rosterGroup{key: k}
			grouped[k] = grp
			order = append(order, k)
		}
		grp.count++
		grp.bytes += int64(len(part.Payload))
		if t, err := time.Parse(time.RFC3339Nano, part.CreatedAt); err == nil && (!grp.hasMod || t.After(grp.latestMod)) {
			grp.latestMod, grp.hasMod = t, true
		}
	}
	activePubs, pubErr := loadActivePublicationHashesTx(r)
	if pubErr != nil {
		project.Errors = append(project.Errors, "staged rosters (publication-rosters): cannot verify active publications: "+pubErr.Error())
	}
	type intLookup struct {
		binding activeIntegrationBinding
		err     error
	}
	intCache := map[string]intLookup{}
	lookupIntegration := func(targetID string) (activeIntegrationBinding, error) {
		if cached, ok := intCache[targetID]; ok {
			return cached.binding, cached.err
		}
		b, err := loadIntegrationTargetBindingTx(r, targetID)
		intCache[targetID] = intLookup{b, err}
		return b, err
	}
	now := g.now()
	for _, k := range order {
		grp := grouped[k]
		if !grp.hasMod {
			project.Rosters.Kept = append(project.Rosters.Kept, api.ServerGCKept{ID: k.subject, Reason: "staged roster has invalid timestamp"})
			continue
		}
		active := false
		switch k.kind {
		case rosterKindPublication:
			if pubErr != nil {
				continue
			}
			tail, ok := strings.CutPrefix(k.subject, "publication-rosters/")
			segs := strings.Split(tail, "/")
			if !ok || len(segs) != 3 {
				project.Rosters.Kept = append(project.Rosters.Kept, api.ServerGCKept{ID: k.subject, Reason: "invalid publication roster subject"})
				continue
			}
			active = activePubs[segs[0]]
		case rosterKindIntegration:
			tail, ok := strings.CutPrefix(k.subject, "integration-rosters/")
			segs := strings.Split(tail, "/")
			if !ok || len(segs) != 5 {
				project.Rosters.Kept = append(project.Rosters.Kept, api.ServerGCKept{ID: k.subject, Reason: "invalid integration roster subject"})
				continue
			}
			binding, err := lookupIntegration(segs[0])
			if err != nil {
				project.Rosters.Kept = append(project.Rosters.Kept, api.ServerGCKept{ID: k.subject, Reason: "cannot verify integration state: " + err.Error()})
				continue
			}
			active = binding.matches(segs)
		default:
			project.Rosters.Kept = append(project.Rosters.Kept, api.ServerGCKept{ID: k.subject, Reason: "unknown roster kind " + k.kind})
			continue
		}
		if active || now.Before(grp.latestMod.Add(o.olderThan)) {
			continue
		}
		if tx != nil {
			if _, err := tx.DeleteRosterSubject(k.kind, k.subject); err != nil {
				return errors.New("delete staged roster " + k.subject + ": " + err.Error())
			}
		}
		project.Rosters.Rosters++
		project.Rosters.Files += grp.count
		project.Rosters.Bytes += grp.bytes
	}
	return nil
}

func loadActivePublicationHashesTx(r *board.ReadTx) (map[string]bool, error) {
	docs, err := r.ListGroupDocuments(serviceGroup, "publications/")
	if err != nil {
		return nil, err
	}
	active := map[string]bool{}
	for _, doc := range docs {
		if !strings.HasSuffix(doc, ".json") {
			return nil, errors.New("unexpected entry in publications: " + doc)
		}
		data, found, err := r.ReadGroupDocument(serviceGroup, doc)
		if err != nil || !found {
			return nil, err
		}
		var pub api.Publication
		if err := json.Unmarshal(data, &pub); err != nil {
			return nil, errors.Join(errors.New("damaged publication record "+doc), err)
		}
		name := strings.TrimPrefix(doc, "publications/")
		if pub.ID == "" || name != pub.ID+".json" {
			return nil, errors.New("publication record " + name + " has mismatched ID")
		}
		switch pub.Status {
		case "prepared":
			active[tokenHash(pub.ID)] = true
		case "published":
		default:
			return nil, errors.New("publication record " + name + " has unknown status " + strconv.Quote(pub.Status))
		}
	}
	return active, nil
}

func loadIntegrationTargetBindingTx(r *board.ReadTx, targetID string) (activeIntegrationBinding, error) {
	data, found, err := r.ReadGroupDocument(serviceGroup, integrationName(targetID))
	if err != nil || !found {
		return activeIntegrationBinding{}, err
	}
	var record integrationRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return activeIntegrationBinding{}, err
	}
	switch record.Value.Phase {
	case "reserved", "pushing":
		if record.Value.ID != targetID {
			return activeIntegrationBinding{}, errors.New("integration record target mismatch")
		}
		if record.Value.Request.GroupID == "" {
			return activeIntegrationBinding{}, nil
		}
		if !api.ValidIdentity(record.Value.ClientID) || record.Value.AuthorityGeneration == 0 {
			return activeIntegrationBinding{}, errors.New("active integration record missing holder binding")
		}
		digest, err := api.IntegrationRosterDigest(record.Value.Request)
		if err != nil {
			return activeIntegrationBinding{}, err
		}
		return activeIntegrationBinding{
			active: true, target: record.Value.ID, digest: digest, group: record.Value.Request.GroupID,
			clientHash: tokenHash(record.Value.ClientID), genStr: strconv.FormatUint(record.Value.AuthorityGeneration, 10),
		}, nil
	case "integrated", "released", "uncertain":
		return activeIntegrationBinding{}, nil
	default:
		return activeIntegrationBinding{}, errors.New("unknown integration phase " + strconv.Quote(record.Value.Phase))
	}
}

func (s *Server) gcRoute(r *http.Request) outcome {
	if !s.administrator(r) {
		return outcome{err: &api.Error{Code: api.CodeInvalidRequest, Message: "server gc refused", Status: http.StatusForbidden}}
	}
	var req api.ServerGCRequest
	if err := decode(r, &req); err != nil {
		return outcome{err: err}
	}
	o, err := validGC(req, func(name string) bool {
		_, err := s.projectByName(name)
		return err == nil || api.IsCode(err, api.CodeNotReady)
	})
	if err != nil {
		return outcome{err: err}
	}
	if req.Project != "" {
		if _, err := s.projectByName(req.Project); err != nil {
			return outcome{err: err}
		}
	}
	if !s.gcBusy.CompareAndSwap(false, true) {
		return outcome{err: apiError(api.CodeGCRunning, "another gc is running in this server")}
	}
	s.mu.Lock()
	if s.closing.Load() {
		s.mu.Unlock()
		s.gcBusy.Store(false)
		return outcome{err: closingError()}
	}
	s.gcWorkers.Add(1)
	s.mu.Unlock()
	done := make(chan api.ServerGCReport, 1)
	go func() {
		defer s.gcWorkers.Done()
		report := func() api.ServerGCReport {
			defer s.gcBusy.Store(false)
			run := gcRun{
				data: s.data, version: s.version, now: s.now, targets: s.gcTargets(o.project),
				events: s.events, eventMaxRows: s.eventMaxRows, minPinnedEventSeq: s.minPinnedEventSeq,
				collectOutboxIDs: s.collectPendingReplayOutboxIDs,
			}
			return run.run(s.shutdown, o)
		}()
		s.log.Info("gc finished", "dry_run", o.dryRun, "project_name", o.project, "incomplete", report.Incomplete())
		done <- report
		if s.gcReported != nil {
			s.gcReported()
		}
	}()
	select {
	case report := <-done:
		return outcome{status: http.StatusOK, body: report}
	case <-r.Context().Done():
		return outcome{err: errors.New("gc client went away; the gc continues in the server")}
	}
}

func noGCLock() (func(), error) { return func() {}, nil }

type OfflineGC struct {
	run gcRun
	*offlineLock
}

type offlineLock struct {
	lock *fs.ExclusiveLock
	file interface{ Close() error }
}

func lockOffline(dataDir string) (*offlineLock, error) {
	if !filepath.IsAbs(dataDir) {
		return nil, errors.New("server data directory must be an absolute path")
	}
	if exists, err := fs.DirectoryExists(filepath.Dir(dataDir), dataDir); err != nil {
		return nil, err
	} else if !exists {
		return nil, errors.New("server data directory " + dataDir + " does not exist")
	}
	file, err := fs.OpenLockFile(dataDir, filepath.Join(dataDir, servicectl.DataLockName))
	if err != nil {
		return nil, err
	}
	lock, held, err := fs.TryLockExclusive(file)
	if err != nil || !held {
		file.Close()
		return nil, cmp.Or(err, ErrDataDirInUse)
	}
	return &offlineLock{lock: lock, file: file}, nil
}

func OpenOfflineGC(dataDir, version string) (*OfflineGC, error) {
	guard, err := lockOffline(dataDir)
	if err != nil {
		return nil, err
	}
	reg, _, err := readRegistryState(dataDir)
	if err != nil {
		return nil, errors.Join(err, guard.Close())
	}
	var targets []gcTarget
	for _, info := range reg.Projects {
		targets = append(targets, gcTarget{id: info.ID, name: info.Name, root: projectRootForDir(dataDir, info.Dir), db: projectBoardPathForDir(dataDir, info.Dir), enter: noGCLock, lock: noGCLock})
	}
	slices.SortFunc(targets, func(a, b gcTarget) int { return strings.Compare(a.name, b.name) })
	return &OfflineGC{
		run:         gcRun{data: dataDir, version: version, now: func() time.Time { return time.Now().UTC() }, targets: targets, eventMaxRows: DefaultEventMaxRows},
		offlineLock: guard,
	}, nil
}

func (g *OfflineGC) Run(ctx context.Context, req api.ServerGCRequest) (api.ServerGCReport, error) {
	o, err := validGC(req, func(name string) bool {
		return slices.ContainsFunc(g.run.targets, func(t gcTarget) bool { return t.name == name })
	})
	if err != nil {
		return api.ServerGCReport{}, err
	}
	run := g.run
	if o.project != "" {
		run.targets = slices.DeleteFunc(slices.Clone(run.targets), func(t gcTarget) bool { return t.name != o.project })
	}
	return run.run(ctx, o), nil
}

func (g *offlineLock) Close() error { return errors.Join(g.lock.Unlock(), g.file.Close()) }

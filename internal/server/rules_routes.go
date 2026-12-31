package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

func (s *Server) rulesRoutes(mux *routeTable) {
	mux.HandleFunc("GET "+api.RulesOfferRoute, s.domain(s.rulesOfferRoute))
	mux.HandleFunc("GET "+api.RulesPackageRoute, s.domain(s.rulesPackageRoute))
	mux.HandleFunc("POST "+api.HostRulesRoute, s.domain(s.hostRulesRoute))
	mux.HandleFunc("GET "+api.RulesStatusRoute, s.domain(s.rulesStatusRoute))
}

func (s *Server) rulesOfferRoute(r *http.Request) outcome {
	q, err := parseQueryValues(r.URL.RawQuery)
	if err != nil {
		return outcome{err: err}
	}
	kanderVersion, err := singleQueryParam(q, "kander_version")
	if err != nil {
		return outcome{err: err}
	}
	if len(kanderVersion) > maxHostVersionSize || strings.ContainsAny(kanderVersion, "\r\n\x00") {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid kander_version")}
	}
	enabled := s.rulesAutoUpdateEnabled()
	if !enabled {
		return outcome{status: http.StatusOK, body: api.RulesOffer{Enabled: false, Status: api.RulesOfferNone}}
	}
	s.rules.mu.Lock()
	packages := make([]api.RulesPackageSummary, 0, len(s.rules.cached))
	for _, pkg := range s.rules.cached {
		packages = append(packages, pkg)
	}
	s.rules.mu.Unlock()
	return outcome{status: http.StatusOK, body: SelectRulesOffer(true, packages, kanderVersion)}
}

func (s *Server) rulesPackageRoute(r *http.Request) outcome {
	if !s.rulesAutoUpdateEnabled() {
		return outcome{err: apiError(api.CodeRulesPackageUnknown, "unknown rules package")}
	}
	requested := r.PathValue("package")
	if _, _, ok := rulespack.ParseAssetName(requested); !ok {
		return outcome{err: apiError(api.CodeRulesPackageUnknown, "unknown rules package")}
	}
	s.rules.mu.Lock()
	entry, found := s.rules.cached[requested]
	s.rules.mu.Unlock()
	if !found {
		return outcome{err: apiError(api.CodeRulesPackageUnknown, "unknown rules package")}
	}
	packagesDir := s.rulesPackagesDir()
	data, exists, readErr := fs.ReadRegularFileIfExists(packagesDir, filepath.Join(packagesDir, entry.Name))
	if readErr != nil || !exists || rulespack.SHA256Hex(data) != entry.SHA256 {
		s.rules.mu.Lock()
		if cur, still := s.rules.cached[entry.Name]; still && cur.SHA256 == entry.SHA256 {
			delete(s.rules.cached, entry.Name)
		}
		s.rules.mu.Unlock()
		return outcome{err: apiError(api.CodeRulesPackageUnknown, "unknown rules package")}
	}
	return outcome{stream: func(w http.ResponseWriter) int {
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return http.StatusOK
	}}
}

func validateHostRulesReport(req *api.HostRulesReport) *api.Error {
	if !api.ValidIdentity(req.ClientID) {
		return apiError(api.CodeInvalidRequest, "client_id must be a valid identity")
	}
	if !api.ValidHostName(req.Name) {
		return apiError(api.CodeInvalidRequest, "invalid host name")
	}
	if req.WorkerID != "" && !api.ValidIdentity(req.WorkerID) {
		return apiError(api.CodeInvalidRequest, "worker_id must be a valid identity")
	}
	if len(req.KanderVersion) > maxHostVersionSize || strings.ContainsAny(req.KanderVersion, "\r\n\x00") {
		return apiError(api.CodeInvalidRequest, "invalid kander_version")
	}
	if !api.ValidRulesResult(req.Result) {
		return apiError(api.CodeInvalidRequest, "invalid rules update result")
	}
	if req.Result == api.RulesResultFailed {
		if !api.ValidRulesFailureCode(req.Code) {
			return apiError(api.CodeInvalidRequest, "failed result requires a valid failure code")
		}
	} else if req.Code != "" {
		return apiError(api.CodeInvalidRequest, "code must be empty unless result is failed")
	}
	if len(req.Message) > maxHostRulesMessageBytes || !utf8.ValidString(req.Message) || strings.ContainsRune(req.Message, 0) {
		return apiError(api.CodeInvalidRequest, "invalid message")
	}
	var (
		pkgVer string
		pkgRev int
	)
	if req.Package != "" {
		var ok bool
		pkgVer, pkgRev, ok = rulespack.ParseAssetName(req.Package)
		if !ok {
			return apiError(api.CodeInvalidRequest, "invalid rules package name")
		}
	} else if req.Result == api.RulesResultInstalled {
		return apiError(api.CodeInvalidRequest, "installed result requires package name")
	}
	if req.Installed != nil {
		if rulespack.ValidateReleaseVersion(req.Installed.RulesVersion) != nil || req.Installed.Revision < 1 {
			return apiError(api.CodeInvalidRequest, "invalid installed rules version")
		}
		if req.Result == api.RulesResultInstalled && (req.Installed.RulesVersion != pkgVer || req.Installed.Revision != pkgRev) {
			return apiError(api.CodeInvalidRequest, "installed version does not match package name")
		}
	} else if req.Result == api.RulesResultInstalled {
		req.Installed = &api.RulesInstalledVersion{RulesVersion: pkgVer, Revision: pkgRev}
	}
	if len(req.ChangedFiles) > maxHostRulesChangedFiles {
		return apiError(api.CodeInvalidRequest, "too many changed_files")
	}
	for _, name := range req.ChangedFiles {
		if !validChangedFileName(name) {
			return apiError(api.CodeInvalidRequest, "invalid changed_files entry")
		}
	}
	return nil
}

func validChangedFileName(name string) bool {
	if name == "" || len(name) > maxChangedFileNameBytes || !utf8.ValidString(name) {
		return false
	}
	if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	for seg := range strings.SplitSeq(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func sameReportedPackage(prev api.HostRulesRecord, req api.HostRulesReport) bool {
	if prev.Package != "" && req.Package != "" {
		return prev.Package == req.Package
	}
	if prev.Installed != nil && req.Installed != nil {
		return prev.Installed.RulesVersion == req.Installed.RulesVersion && prev.Installed.Revision == req.Installed.Revision
	}
	return false
}

func (s *Server) hostRulesRoute(r *http.Request) outcome {
	var req api.HostRulesReport
	if err := decode(r, &req); err != nil {
		return outcome{err: err}
	}
	if err := validateHostRulesReport(&req); err != nil {
		return outcome{err: err}
	}

	now := s.now()
	host, hasHost := s.hostByClient(req.ClientID)

	var (
		record        api.HostRulesRecord
		emitNow       bool
		emitProjects  []api.HostProject
		emitHostName  string
		emitEventData pendingRulesEvent
	)

	s.rules.mu.Lock()
	if s.rules.state.Hosts == nil {
		s.rules.state = newEmptyRulesUpdatesState()
	}
	prev, hadPrev := s.rules.state.Hosts[req.ClientID]
	if hadPrev && prev.Result == api.RulesResultInstalled && req.Result == api.RulesResultCurrent && sameReportedPackage(prev, req) {
		record = prev
		record.Name = req.Name
		if req.WorkerID != "" {
			record.WorkerID = req.WorkerID
		}
		if req.KanderVersion != "" {
			record.KanderVersion = req.KanderVersion
		}
		record.UpdatedAt = now
	} else {
		var installedCopy *api.RulesInstalledVersion
		if req.Installed != nil {
			v := *req.Installed
			installedCopy = &v
		}
		record = api.HostRulesRecord{
			ClientID:      req.ClientID,
			Name:          req.Name,
			WorkerID:      req.WorkerID,
			KanderVersion: req.KanderVersion,
			Package:       req.Package,
			Result:        req.Result,
			Code:          req.Code,
			Message:       req.Message,
			Installed:     installedCopy,
			ChangedFiles:  slices.Clone(req.ChangedFiles),
			UpdatedAt:     now,
		}
	}
	s.rules.state.Hosts[req.ClientID] = record

	if req.Result == api.RulesResultInstalled && !s.isRulesEventEmittedLocked(req.ClientID, req.Package) {
		evData := pendingRulesEvent{
			ClientID:     req.ClientID,
			HostName:     req.Name,
			Package:      req.Package,
			RulesVersion: req.Installed.RulesVersion,
			Revision:     req.Installed.Revision,
			ChangedFiles: slices.Clone(req.ChangedFiles),
		}
		if s.rules.state.PendingEvents == nil {
			s.rules.state.PendingEvents = map[string]pendingRulesEvent{}
		}
		key := pendingRulesEventKey(req.ClientID, req.Package)
		if _, exists := s.rules.state.PendingEvents[key]; !exists {
			s.rules.state.PendingEvents[key] = evData
		}
		if hasHost && len(host.Projects) > 0 {
			emitNow = true
			emitProjects = slices.Clone(host.Projects)
			emitHostName = cmp.Or(host.Name, req.Name)
			emitEventData = s.rules.state.PendingEvents[key]
		}
	}
	if err := s.writeRulesUpdatesStateLocked(); err != nil {
		s.rules.mu.Unlock()
		return outcome{err: err}
	}
	s.rules.mu.Unlock()

	if emitNow {
		if err := s.emitRulesUpdatedEvents(r.Context(), emitHostName, emitEventData, emitProjects, now); err == nil {
			s.rules.mu.Lock()
			s.markRulesEventEmittedLocked(req.ClientID, req.Package)
			delete(s.rules.state.PendingEvents, pendingRulesEventKey(req.ClientID, req.Package))
			if writeErr := s.writeRulesUpdatesStateLocked(); writeErr != nil {
				s.log.Error("persist emitted rules event marker", "client", req.ClientID, "package", req.Package, "error", writeErr)
			}
			s.rules.mu.Unlock()
		}
	}
	return outcome{status: http.StatusOK, body: record}
}

func (s *Server) isRulesEventEmittedLocked(clientID, pkgName string) bool {
	return slices.Contains(s.rules.state.EmittedEvents[clientID], pkgName)
}

func (s *Server) markRulesEventEmittedLocked(clientID, pkgName string) {
	if s.rules.state.EmittedEvents == nil {
		s.rules.state.EmittedEvents = map[string][]string{}
	}
	if !slices.Contains(s.rules.state.EmittedEvents[clientID], pkgName) {
		s.rules.state.EmittedEvents[clientID] = sortedUnique(append(s.rules.state.EmittedEvents[clientID], pkgName))
	}
}

func (s *Server) flushPendingRulesEvents(ctx context.Context, hb api.HostHeartbeat) {
	if len(hb.Projects) == 0 || s.closing.Load() {
		return
	}
	s.rules.mu.Lock()
	var due []pendingRulesEvent
	for _, pending := range s.rules.state.PendingEvents {
		if pending.ClientID != hb.ClientID {
			continue
		}
		if s.isRulesEventEmittedLocked(pending.ClientID, pending.Package) {
			delete(s.rules.state.PendingEvents, pendingRulesEventKey(pending.ClientID, pending.Package))
			continue
		}
		due = append(due, pending)
	}
	s.rules.mu.Unlock()
	if len(due) == 0 {
		return
	}
	slices.SortFunc(due, func(a, b pendingRulesEvent) int {
		if c := rulespack.CompareVersions(a.RulesVersion, a.Revision, b.RulesVersion, b.Revision); c != 0 {
			return c
		}
		return strings.Compare(a.Package, b.Package)
	})
	now := s.now()
	var completed []string
	for _, item := range due {
		if err := s.emitRulesUpdatedEvents(ctx, cmp.Or(hb.Name, item.HostName), item, hb.Projects, now); err != nil {
			continue
		}
		completed = append(completed, item.Package)
	}
	if len(completed) == 0 {
		return
	}
	s.rules.mu.Lock()
	for _, pkgName := range completed {
		s.markRulesEventEmittedLocked(hb.ClientID, pkgName)
		delete(s.rules.state.PendingEvents, pendingRulesEventKey(hb.ClientID, pkgName))
	}
	if err := s.writeRulesUpdatesStateLocked(); err != nil {
		s.log.Error("persist flushed rules event markers", "client", hb.ClientID, "error", err)
	}
	s.rules.mu.Unlock()
}

func (s *Server) projectInfoByID(projectID, fallbackName string) api.Project {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.projects[projectID]; ok {
		return p.view()
	}
	if u, ok := s.unopened[projectID]; ok {
		return u.info
	}
	return api.Project{ID: projectID, Name: fallbackName}
}

func (s *Server) emitRulesUpdatedEvents(ctx context.Context, hostName string, item pendingRulesEvent, projects []api.HostProject, at time.Time) error {
	if s.events == nil || len(projects) == 0 {
		return nil
	}
	origin := eventOriginOf(ctx)
	actor := resolveEventActor(ctx, validClientID(item.ClientID))
	records := make([]eventstore.Record, 0, len(projects))
	for _, hp := range projects {
		info := s.projectInfoByID(hp.ProjectID, hp.Project)
		ev, err := newRulesUpdatedEvent(info, hostName, item.ClientID, item.Package, item.RulesVersion, item.Revision, item.ChangedFiles, origin, actor, at)
		if err != nil {
			s.log.Error("build rules updated event", "client", item.ClientID, "project", hp.ProjectID, "error", err)
			return err
		}
		records = append(records, eventstore.Record{
			OutboxID: fmt.Sprintf("rules-updated:%s:%s:%s", info.ID, item.ClientID, item.Package),
			Event:    ev,
		})
	}
	if _, err := s.events.appendBatch(context.Background(), records); err != nil {
		if !errors.Is(err, eventstore.ErrClosed) && !s.closing.Load() {
			s.log.Error("append rules updated events", "client", item.ClientID, "package", item.Package, "error", err)
		}
		return err
	}
	return nil
}

func newRulesUpdatedEvent(info api.Project, hostName, clientID, pkgName, rulesVersion string, revision int, changedFiles []string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventRulesChanged, api.EventTypeRulesUpdated, "rules", pkgName, origin, actor, at)
	files := slices.Clone(changedFiles)
	if files == nil {
		files = []string{}
	}
	payload := api.RulesUpdatedEventData{
		HostName:          hostName,
		ClientID:          clientID,
		Package:           pkgName,
		RulesVersion:      rulesVersion,
		Revision:          revision,
		ChangedFiles:      files,
		ChangedFilesTotal: len(files),
	}
	if data, err := marshalEventData(payload); err == nil {
		ev.Data = data
		return ev, nil
	}
	payload.ChangedFilesTruncated = true
	lo, hi := 0, len(files)
	var bestData json.RawMessage
	for lo <= hi {
		mid := lo + (hi-lo)/2
		payload.ChangedFiles = files[:mid]
		if payload.ChangedFiles == nil {
			payload.ChangedFiles = []string{}
		}
		if data, err := marshalEventData(payload); err == nil {
			bestData = data
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if bestData == nil {
		payload.ChangedFiles = []string{}
		data, err := marshalEventData(payload)
		if err != nil {
			return api.Event{}, err
		}
		bestData = data
	}
	ev.Data = bestData
	return ev, nil
}

func (s *Server) rulesStatusRoute(*http.Request) outcome {
	enabled := s.rulesAutoUpdateEnabled()
	s.rules.mu.Lock()
	lastCheck := s.rules.state.LastCheck
	lastError := s.rules.state.LastError
	packages := make([]api.RulesPackageSummary, 0, len(s.rules.cached))
	for _, pkg := range s.rules.cached {
		packages = append(packages, pkg)
	}
	reports := make(map[string]api.HostRulesRecord, len(s.rules.state.Hosts))
	for clientID, rec := range s.rules.state.Hosts {
		recCopy := rec
		if rec.Installed != nil {
			v := *rec.Installed
			recCopy.Installed = &v
		}
		recCopy.ChangedFiles = slices.Clone(rec.ChangedFiles)
		reports[clientID] = recCopy
	}
	s.rules.mu.Unlock()

	slices.SortFunc(packages, func(a, b api.RulesPackageSummary) int {
		if c := rulespack.CompareVersions(b.RulesVersion, b.Revision, a.RulesVersion, a.Revision); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})

	registered := s.hostList().Hosts
	seen := make(map[string]bool, len(registered))
	hosts := make([]api.RulesStatusHost, 0, len(registered)+len(reports))
	for _, h := range registered {
		seen[h.ClientID] = true
		item := api.RulesStatusHost{
			ClientID:      h.ClientID,
			Name:          h.Name,
			KanderVersion: h.Version,
			Online:        h.Online,
		}
		if rec, ok := reports[h.ClientID]; ok {
			recCopy := rec
			item.Report = &recCopy
		}
		hosts = append(hosts, item)
	}
	for clientID, rec := range reports {
		if seen[clientID] {
			continue
		}
		recCopy := rec
		hosts = append(hosts, api.RulesStatusHost{
			ClientID:      rec.ClientID,
			Name:          rec.Name,
			KanderVersion: rec.KanderVersion,
			Online:        false,
			Report:        &recCopy,
		})
	}
	slices.SortFunc(hosts, func(a, b api.RulesStatusHost) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ClientID, b.ClientID))
	})

	return outcome{status: http.StatusOK, body: api.RulesStatus{
		Enabled:   enabled,
		LastCheck: lastCheck,
		LastError: lastError,
		Packages:  packages,
		Hosts:     hosts,
	}}
}

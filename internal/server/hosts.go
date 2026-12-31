package server

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/statemachine/hostregistry"
)

const (
	hostsFile          = "hosts.json"
	maxHostProjects    = 256
	maxHostNames       = 64
	maxHostVersionSize = 128
	maxRecentWorkers   = 8
)

type hostRecord struct {
	api.HostHeartbeat
	LastHeartbeat time.Time            `json:"last_heartbeat"`
	ConflictAt    time.Time            `json:"conflict_at,omitzero"`
	RecentWorkers map[string]time.Time `json:"recent_workers,omitempty"`
}

type hostRegistry struct {
	Hosts []hostRecord `json:"hosts"`
}

type hostBook struct {
	mu         sync.Mutex
	hosts      map[string]hostRecord
	online     map[string]bool
	writeFault func() error
	sweepHook  func(string)
	wakeMu     sync.Mutex
	wake       chan struct{}
}

func (b *hostBook) changed() <-chan struct{} {
	b.wakeMu.Lock()
	defer b.wakeMu.Unlock()
	if b.wake == nil {
		b.wake = make(chan struct{})
	}
	return b.wake
}

func (b *hostBook) notify() {
	b.wakeMu.Lock()
	defer b.wakeMu.Unlock()
	if b.wake != nil {
		close(b.wake)
	}
	b.wake = make(chan struct{})
}

func (s *Server) loadHosts() error {
	var reg hostRegistry
	if _, err := readJSON(s.data, hostsFile, &reg); err != nil {
		return err
	}
	s.hosts.hosts, s.hosts.online = map[string]hostRecord{}, map[string]bool{}
	now := s.now()
	for _, h := range reg.Hosts {
		if api.ValidIdentity(h.ClientID) {
			s.hosts.hosts[h.ClientID] = h
			if now.Sub(h.LastHeartbeat) < api.HostOnlineWindow {
				s.hosts.online[h.ClientID] = true
			}
		}
	}
	return nil
}

func (s *Server) writeHostsLocked() error {
	if s.hosts.writeFault != nil {
		if err := s.hosts.writeFault(); err != nil {
			return err
		}
	}
	hosts := slices.Collect(maps.Values(s.hosts.hosts))
	slices.SortFunc(hosts, func(a, b hostRecord) int { return strings.Compare(a.Name, b.Name) })
	return writeJSON(s.data, hostsFile, hostRegistry{Hosts: hosts})
}

func hostView(h hostRecord, now time.Time) api.Host {
	online, conflictVisible := hostViewStatus(h, now)
	view := api.Host{
		ClientID: h.ClientID, Name: h.Name, WorkerID: h.WorkerID, Version: h.Version, Accepting: h.Accepting,
		OrderProtocol: h.OrderProtocol, Projects: h.Projects, LastHeartbeat: h.LastHeartbeat, Online: online,
	}
	if view.Projects == nil {
		view.Projects = []api.HostProject{}
	}
	if conflictVisible {
		view.Conflict = api.ConflictClientID
	}
	return view
}

func (s *Server) hostByName(name string) (hostRecord, bool) {
	s.hosts.mu.Lock()
	defer s.hosts.mu.Unlock()
	for _, h := range s.hosts.hosts {
		if h.Name == name {
			return h, true
		}
	}
	return hostRecord{}, false
}

func (s *Server) hostByClient(clientID string) (hostRecord, bool) {
	s.hosts.mu.Lock()
	defer s.hosts.mu.Unlock()
	h, ok := s.hosts.hosts[clientID]
	return h, ok
}

func (s *Server) hostList() api.HostList {
	s.hosts.mu.Lock()
	defer s.hosts.mu.Unlock()
	now := s.now()
	list := api.HostList{Hosts: make([]api.Host, 0, len(s.hosts.hosts))}
	for _, h := range s.hosts.hosts {
		list.Hosts = append(list.Hosts, hostView(h, now))
	}
	slices.SortFunc(list.Hosts, func(a, b api.Host) int { return strings.Compare(a.Name, b.Name) })
	return list
}

func validHeartbeat(hb *api.HostHeartbeat) error {
	if !api.ValidIdentity(hb.ClientID) || !api.ValidIdentity(hb.WorkerID) {
		return apiError(api.CodeInvalidRequest, "client_id and worker_id must be identities")
	}
	if !api.ValidHostName(hb.Name) {
		return apiError(api.CodeInvalidRequest, "invalid host name")
	}
	if hb.Version == "" || len(hb.Version) > maxHostVersionSize || strings.ContainsAny(hb.Version, "\r\n") {
		return apiError(api.CodeInvalidRequest, "invalid worker version")
	}
	if len(hb.Projects) > maxHostProjects {
		return apiError(api.CodeInvalidRequest, "too many projects in one heartbeat")
	}
	seen := map[string]bool{}
	seenIDs := map[string]bool{}
	for i, p := range hb.Projects {
		if !api.ValidProjectName(p.Project) || seen[p.Project] {
			return apiError(api.CodeInvalidRequest, "invalid or repeated project name")
		}
		seen[p.Project] = true
		if !api.ValidProjectID(p.ProjectID) || seenIDs[p.ProjectID] {
			return apiError(api.CodeInvalidRequest, "missing, invalid or repeated project_id")
		}
		seenIDs[p.ProjectID] = true
		if len(p.Agents) > maxHostNames || len(p.Launchers) > maxHostNames {
			return apiError(api.CodeInvalidRequest, "too many agents or launchers in one heartbeat")
		}
		for _, name := range append(slices.Clone(p.Agents), p.Launchers...) {
			if !api.ValidIdentity(name) {
				return apiError(api.CodeInvalidRequest, "invalid agent or launcher name")
			}
		}
		hb.Projects[i].Agents, hb.Projects[i].Launchers = sortedUnique(p.Agents), sortedUnique(p.Launchers)
	}
	return nil
}

func sortedUnique(values []string) []string {
	out := slices.Clone(values)
	slices.Sort(out)
	if out = slices.Compact(out); out == nil {
		return []string{}
	}
	return out
}

func (s *Server) recordHeartbeat(hb api.HostHeartbeat) (api.Host, error) {
	return s.recordHeartbeatContext(context.Background(), hb)
}

func (s *Server) recordHeartbeatContext(ctx context.Context, hb api.HostHeartbeat) (api.Host, error) {
	s.hosts.mu.Lock()
	host, err := s.commitHeartbeatLocked(ctx, hb)
	s.hosts.mu.Unlock()
	if err == nil {
		s.flushPendingRulesEvents(ctx, hb)
	}
	return host, err
}

func (s *Server) commitHeartbeatLocked(ctx context.Context, hb api.HostHeartbeat) (api.Host, error) {
	if s.hosts.hosts == nil {
		s.hosts.hosts = map[string]hostRecord{}
	}
	if s.hosts.online == nil {
		s.hosts.online = map[string]bool{}
	}
	var otherClientID string
	for _, other := range s.hosts.hosts {
		if other.Name == hb.Name && other.ClientID != hb.ClientID {
			otherClientID = other.ClientID
			break
		}
	}
	previous, found := s.hosts.hosts[hb.ClientID]
	state := projectHostRecord(previous, found)
	nameUsedByOther := otherClientID != ""
	var (
		now                                                  time.Time
		recent                                               map[string]time.Time
		sameWorker, inPrunedRecent, wasOnline, expiredBefore bool
		prunedCount                                          uint64
	)
	if !nameUsedByOther {
		now = s.now()
		wasTracked := found && s.hosts.online[hb.ClientID]
		expiredBefore = wasTracked && now.Sub(previous.LastHeartbeat) >= api.HostOnlineWindow
		wasOnline = wasTracked && !expiredBefore
		recent = recentWorkers(previous, found, now)
		_, inPrunedRecent = recent[hb.WorkerID]
		sameWorker = found && previous.WorkerID == hb.WorkerID
		prunedCount = min(uint64(len(recent)), uint64(maxRecentWorkers))
	}
	staged, ok := hostregistry.Step(state, hostregistry.BeginHeartbeat{
		NameUsedByOther: nameUsedByOther, SameWorker: sameWorker, InPrunedRecent: inPrunedRecent, PrunedCount: prunedCount,
	}, hostRegistryParams)
	if !ok {
		if nameUsedByOther {
			return api.Host{}, apiError(api.CodeHostNameConflict, "host name "+hb.Name+" is used by client "+otherClientID)
		}
		return api.Host{}, apiError(api.CodeInternal, "host heartbeat transition refused")
	}
	record := hostRecord{HostHeartbeat: hb, LastHeartbeat: now, ConflictAt: previous.ConflictAt}
	if hostregistry.IsConflictTriggered(staged, hostRegistryParams) {
		record.ConflictAt = now
		s.log.Warn("two workers use one client ID", "client", hb.ClientID, "worker", hb.WorkerID, "previous_worker", previous.WorkerID)
	}
	recent[hb.WorkerID] = now
	record.RecentWorkers = capRecentWorkers(recent, int(staged.RecentCount))
	s.hosts.hosts[hb.ClientID] = record
	if err := s.writeHostsLocked(); err != nil {
		rolled, _ := hostregistry.Step(staged, hostregistry.RollbackWrite{}, hostRegistryParams)
		if hostregistry.IsRegistered(rolled, hostRegistryParams) {
			s.hosts.hosts[hb.ClientID] = previous
		} else {
			delete(s.hosts.hosts, hb.ClientID)
		}
		return api.Host{}, err
	}
	if committed, ok := hostregistry.Step(staged, hostregistry.CommitWrite{}, hostRegistryParams); !ok || projectHostRecord(record, true) != committed {
		return api.Host{}, apiError(api.CodeInternal, "host heartbeat commit diverged from kernel")
	}
	s.hosts.online[hb.ClientID] = true
	if (!wasOnline || expiredBefore) && s.events != nil {
		var records []eventstore.Record
		if expiredBefore {
			if ev, err := newHostOfflineEvent(previous, "expired", previous.LastHeartbeat.Add(api.HostOnlineWindow)); err != nil {
				s.log.Error("build host offline event", "client", hb.ClientID, "error", err)
			} else {
				records = append(records, eventstore.Record{Event: ev})
			}
		}
		if ev, err := newHostOnlineEvent(hb, eventOriginOf(ctx), resolveEventActor(ctx, validClientID(hb.ClientID)), now); err != nil {
			s.log.Error("build host online event", "client", hb.ClientID, "error", err)
		} else {
			records = append(records, eventstore.Record{Event: ev})
		}
		if len(records) > 0 {
			if _, err := s.events.appendBatch(context.Background(), records); err != nil && !s.closing.Load() {
				s.log.Error("append host transition events", "client", hb.ClientID, "error", err)
			}
		}
	}
	return hostView(record, now), nil
}

func (s *Server) sweepOfflineHosts() {
	if s.events == nil || s.closing.Load() {
		return
	}
	s.hosts.mu.Lock()
	defer s.hosts.mu.Unlock()
	now := s.now()
	var expired []hostRecord
	for clientID := range s.hosts.online {
		rec, found := s.hosts.hosts[clientID]
		if !found || now.Sub(rec.LastHeartbeat) >= api.HostOnlineWindow {
			delete(s.hosts.online, clientID)
			if found {
				expired = append(expired, rec)
			}
		}
	}
	if len(expired) == 0 {
		return
	}
	if s.hosts.sweepHook != nil {
		s.hosts.sweepHook("before-append")
	}
	slices.SortFunc(expired, func(a, b hostRecord) int { return strings.Compare(a.ClientID, b.ClientID) })
	records := make([]eventstore.Record, 0, len(expired))
	for _, rec := range expired {
		if ev, err := newHostOfflineEvent(rec, "expired", now); err != nil {
			s.log.Error("build host offline event", "client", rec.ClientID, "error", err)
		} else {
			records = append(records, eventstore.Record{Event: ev})
		}
	}
	if len(records) > 0 {
		if _, err := s.events.appendBatch(context.Background(), records); err != nil && !s.closing.Load() {
			s.log.Error("append host offline events", "error", err)
		}
	}
}

func recentWorkers(previous hostRecord, found bool, now time.Time) map[string]time.Time {
	recent := make(map[string]time.Time, len(previous.RecentWorkers)+2)
	maps.Copy(recent, previous.RecentWorkers)
	if found {
		recent[previous.WorkerID] = previous.LastHeartbeat
	}
	maps.DeleteFunc(recent, func(_ string, at time.Time) bool { return !keepRecentWorker(now.Sub(at)) })
	return recent
}

func capRecentWorkers(recent map[string]time.Time, limit int) map[string]time.Time {
	for len(recent) > limit {
		var oldest string
		first := true
		for id, at := range recent {
			if first || evictWorkerBefore(at, id, recent[oldest], oldest) {
				oldest, first = id, false
			}
		}
		delete(recent, oldest)
	}
	return recent
}

func (s *Server) hostRoutes(mux *routeTable) {
	mux.HandleFunc("GET "+api.HostsRoute, s.domain(func(*http.Request) outcome {
		return outcome{status: http.StatusOK, body: s.hostList()}
	}))
	mux.HandleFunc("POST "+api.HostHeartbeatRoute, s.domain(func(r *http.Request) outcome {
		wait, err := eventWait(r)
		if err != nil {
			return outcome{err: err}
		}
		var hb api.HostHeartbeat
		if err := decode(r, &hb); err != nil {
			return outcome{err: err}
		}
		if err := validHeartbeat(&hb); err != nil {
			return outcome{err: err}
		}
		peer := peerProtocolOf(r)
		if peer < api.FinishProtocolVersion {
			hb.OrderProtocol = min(hb.OrderProtocol, api.ScheduleOrderProtocol)
		}
		host, err := s.recordHeartbeatContext(r.Context(), hb)
		if err != nil {
			return outcome{err: err}
		}
		ctx, cancel := context.WithTimeout(r.Context(), min(wait, api.HostHeartbeatMaxWait))
		defer cancel()
		defer context.AfterFunc(s.shutdown, cancel)()
		orders, checks, err := s.waitHostOrders(ctx, hb.ClientID, peer >= api.ScheduleProtocolVersion && hb.OrderProtocol >= api.ScheduleOrderProtocol && host.Conflict == "", hb.OrderProtocol >= api.FinishOrderProtocol)
		return result(http.StatusOK, api.HostHeartbeatResult{Host: host, Orders: orders, Checks: checks}, err)
	}))
}

func (s *Server) waitHostOrders(ctx context.Context, clientID string, scheduled, shared bool) ([]api.StartOrder, []api.StartCheck, error) {
	for {
		changed := s.hosts.changed()
		orders, checks, err := s.hostOrders(clientID, scheduled, shared)
		if err != nil {
			return nil, nil, err
		}
		if len(checks) > 0 || ctx.Err() != nil || slices.ContainsFunc(orders, func(o api.StartOrder) bool { return o.State == api.StartOrderPending }) {
			return orders, checks, nil
		}
		select {
		case <-ctx.Done():
			return s.hostOrders(clientID, scheduled, shared)
		case <-changed:
		}
	}
}

func (s *Server) hostOrders(clientID string, scheduled, shared bool) ([]api.StartOrder, []api.StartCheck, error) {
	s.mu.Lock()
	projects := slices.Collect(maps.Values(s.projects))
	s.mu.Unlock()
	orders := []api.StartOrder{}
	var checks []api.StartCheck
	for _, p := range projects {
		open, err := p.openOrdersOf(clientID, shared)
		if err != nil {
			return nil, nil, err
		}
		if scheduled {
			pending, err := p.readyChecks(clientID, shared)
			if err != nil {
				return nil, nil, err
			}
			checks = append(checks, pending...)
		}
		for _, o := range open {
			if scheduled || o.ScheduleAttempt == 0 {
				orders = append(orders, o)
			}
		}
	}
	slices.SortFunc(orders, func(a, b api.StartOrder) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return orders, checks, nil
}

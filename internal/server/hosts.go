package server

import (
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

// hostsFile is the server-level record of the hosts that sent heartbeats.
const hostsFile = "hosts.json"

// Bounds of one heartbeat; a resident worker reports far less.
const (
	maxHostProjects    = 256
	maxHostNames       = 64
	maxHostVersionSize = 128
)

// maxRecentWorkers bounds the recent worker IDs of one host, so a client that
// keeps changing its worker ID cannot grow hosts.json without end.
const maxRecentWorkers = 8

// hostRecord is one host as stored: its last heartbeat and the server time of
// that heartbeat. RecentWorkers holds the worker IDs of the client ID seen
// within the online window, with the server time of each one's last heartbeat;
// the conflict rule reads them. ConflictAt is the last time a worker ID that
// another worker ID had replaced sent a heartbeat again within the online
// window, that is the last time two workers of the client ID ran at once.
type hostRecord struct {
	api.HostHeartbeat
	LastHeartbeat time.Time            `json:"last_heartbeat"`
	ConflictAt    time.Time            `json:"conflict_at,omitzero"`
	RecentWorkers map[string]time.Time `json:"recent_workers,omitempty"`
}

type hostRegistry struct {
	Hosts []hostRecord `json:"hosts"`
}

// hostBook holds the hosts of the server and wakes the heartbeats that wait
// for a start order. mu guards hosts; it is never held across a project lock.
type hostBook struct {
	mu         sync.Mutex
	hosts      map[string]hostRecord
	online     map[string]bool
	writeFault func() error // Injects a writeHostsLocked failure in tests.
	sweepHook  func(string) // Synchronizes host transition interleavings in tests.
	// wake is closed and replaced when a start order changes, so every waiting
	// heartbeat looks for its orders again.
	wakeMu sync.Mutex
	wake   chan struct{}
}

func (b *hostBook) changed() <-chan struct{} {
	b.wakeMu.Lock()
	defer b.wakeMu.Unlock()
	if b.wake == nil {
		b.wake = make(chan struct{})
	}
	return b.wake
}

// notify wakes every waiting heartbeat.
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
	s.hosts.hosts = map[string]hostRecord{}
	s.hosts.online = map[string]bool{}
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

// writeHostsLocked replaces hosts.json; the caller holds s.hosts.mu.
func (s *Server) writeHostsLocked() error {
	if s.hosts.writeFault != nil {
		if err := s.hosts.writeFault(); err != nil {
			return err
		}
	}
	reg := hostRegistry{Hosts: make([]hostRecord, 0, len(s.hosts.hosts))}
	for _, h := range s.hosts.hosts {
		reg.Hosts = append(reg.Hosts, h)
	}
	slices.SortFunc(reg.Hosts, func(a, b hostRecord) int { return strings.Compare(a.Name, b.Name) })
	return writeJSON(s.data, hostsFile, reg)
}

// hostView renders a record with the online state and the conflict on the server clock.
func hostView(h hostRecord, now time.Time) api.Host {
	online, conflictVisible := hostViewStatus(h, now)
	view := api.Host{
		ClientID: h.ClientID, Name: h.Name, WorkerID: h.WorkerID, Version: h.Version, Accepting: h.Accepting,
		OrderProtocol: h.OrderProtocol, Projects: h.Projects, LastHeartbeat: h.LastHeartbeat,
		Online: online,
	}
	if view.Projects == nil {
		view.Projects = []api.HostProject{}
	}
	if conflictVisible {
		view.Conflict = api.ConflictClientID
	}
	return view
}

// hostByName returns the host that uses name.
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

// hostByClient returns the host of a client ID.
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
	for i, p := range hb.Projects {
		if !api.ValidProjectName(p.Project) || seen[p.Project] {
			return apiError(api.CodeInvalidRequest, "invalid or repeated project name")
		}
		seen[p.Project] = true
		if len(p.Agents) > maxHostNames || len(p.Launchers) > maxHostNames {
			return apiError(api.CodeInvalidRequest, "too many agents or launchers in one heartbeat")
		}
		for _, name := range append(slices.Clone(p.Agents), p.Launchers...) {
			if !api.ValidIdentity(name) {
				return apiError(api.CodeInvalidRequest, "invalid agent or launcher name")
			}
		}
		hb.Projects[i].Agents = sortedUnique(p.Agents)
		hb.Projects[i].Launchers = sortedUnique(p.Launchers)
	}
	return nil
}

func sortedUnique(values []string) []string {
	out := slices.Clone(values)
	slices.Sort(out)
	out = slices.Compact(out)
	if out == nil {
		out = []string{}
	}
	return out
}

// recordHeartbeat stores a heartbeat on the server clock. A host name another
// client ID uses is refused. A new worker ID replaces the previous one, as
// after a worker restart or upgrade; a worker ID that another worker ID
// replaced and that sends a heartbeat again within the online window marks the
// conflict, because two workers of the client ID then run at once.
func (s *Server) recordHeartbeat(hb api.HostHeartbeat) (api.Host, error) {
	return s.recordHeartbeatContext(context.Background(), hb)
}

func (s *Server) recordHeartbeatContext(ctx context.Context, hb api.HostHeartbeat) (api.Host, error) {
	s.hosts.mu.Lock()
	defer s.hosts.mu.Unlock()
	return s.commitHeartbeatLocked(ctx, hb)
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
		now                    time.Time
		recent                 map[string]time.Time
		sameWorker             bool
		inPrunedRecent         bool
		prunedCount            uint64
		wasOnline              bool
		expiredBeforeHeartbeat bool
	)
	if !nameUsedByOther {
		now = s.now()
		wasTrackedOnline := found && s.hosts.online[hb.ClientID]
		expiredBeforeHeartbeat = wasTrackedOnline && now.Sub(previous.LastHeartbeat) >= api.HostOnlineWindow
		wasOnline = wasTrackedOnline && !expiredBeforeHeartbeat
		recent = recentWorkers(previous, found, now)
		_, inPrunedRecent = recent[hb.WorkerID]
		sameWorker = found && previous.WorkerID == hb.WorkerID
		// Saturate only the pre-cap count input when re-injecting an evicted
		// same-tick current worker temporarily yields maxRecentWorkers+1 entries;
		// membership checks use the full recent map and post-write projection
		// stays untruncated.
		prunedCount = min(uint64(len(recent)), uint64(maxRecentWorkers))
	}
	staged, ok := hostregistry.Step(state, hostregistry.BeginHeartbeat{
		NameUsedByOther: nameUsedByOther,
		SameWorker:      sameWorker,
		InPrunedRecent:  inPrunedRecent,
		PrunedCount:     prunedCount,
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
	committed, ok := hostregistry.Step(staged, hostregistry.CommitWrite{}, hostRegistryParams)
	if !ok || projectHostRecord(record, true) != committed {
		return api.Host{}, apiError(api.CodeInternal, "host heartbeat commit diverged from kernel")
	}
	s.hosts.online[hb.ClientID] = true
	// Emit transitions while holding s.hosts.mu (strictly before leaf lock
	// s.events.mu) so sweepOfflineHosts and returning heartbeats serialize
	// their event order deterministically without inversion or missed offline.
	if (!wasOnline || expiredBeforeHeartbeat) && s.events != nil {
		var records []eventstore.Record
		if expiredBeforeHeartbeat {
			expiredAt := previous.LastHeartbeat.Add(api.HostOnlineWindow)
			if ev, evErr := newHostOfflineEvent(previous, "expired", expiredAt); evErr != nil {
				s.log.Error("build host offline event", "client", hb.ClientID, "error", evErr)
			} else {
				records = append(records, eventstore.Record{Event: ev})
			}
		}
		if ev, evErr := newHostOnlineEvent(hb, eventOriginOf(ctx), resolveEventActor(ctx, validClientID(hb.ClientID)), now); evErr != nil {
			s.log.Error("build host online event", "client", hb.ClientID, "error", evErr)
		} else {
			records = append(records, eventstore.Record{Event: ev})
		}
		if len(records) > 0 {
			if _, evErr := s.events.appendBatch(context.Background(), records); evErr != nil && !s.closing.Load() {
				s.log.Error("append host transition events", "client", hb.ClientID, "error", evErr)
			}
		}
	}
	return hostView(record, now), nil
}

// sweepOfflineHosts detects previously online hosts that have aged past
// api.HostOnlineWindow and emits host.offline events. Called from the existing
// sweepStartOrders loop with zero additional goroutines.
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
		ev, err := newHostOfflineEvent(rec, "expired", now)
		if err != nil {
			s.log.Error("build host offline event", "client", rec.ClientID, "error", err)
			continue
		}
		records = append(records, eventstore.Record{Event: ev})
	}
	if len(records) > 0 {
		if _, err := s.events.appendBatch(context.Background(), records); err != nil && !s.closing.Load() {
			s.log.Error("append host offline events", "error", err)
		}
	}
}

// recentWorkers returns a new map with the worker IDs of previous whose last
// heartbeat lies within the online window before now. It never changes
// previous.RecentWorkers: records are copied by value and share the map, so an
// in-place change would break the rollback of a failed write and race with the
// copies hostByName and hostByClient return. The previous worker ID is always
// included with the time of the last heartbeat, which also covers a record
// loaded from a hosts.json written before RecentWorkers existed.
func recentWorkers(previous hostRecord, found bool, now time.Time) map[string]time.Time {
	recent := make(map[string]time.Time, len(previous.RecentWorkers)+2)
	maps.Copy(recent, previous.RecentWorkers)
	if found {
		recent[previous.WorkerID] = previous.LastHeartbeat
	}
	maps.DeleteFunc(recent, func(_ string, at time.Time) bool {
		return !keepRecentWorker(now.Sub(at))
	})
	return recent
}

// capRecentWorkers drops the entries with the oldest last heartbeat until at
// most limit remain (driven by the hostregistry kernel's target RecentCount);
// of two entries with the same time the smaller worker ID goes first, so the
// result does not depend on map order.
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
		wait = min(wait, api.HostHeartbeatMaxWait)
		var hb api.HostHeartbeat
		if err := decode(r, &hb); err != nil {
			return outcome{err: err}
		}
		if err := validHeartbeat(&hb); err != nil {
			return outcome{err: err}
		}
		host, err := s.recordHeartbeatContext(r.Context(), hb)
		if err != nil {
			return outcome{err: err}
		}
		ctx, cancel := context.WithTimeout(r.Context(), wait)
		defer cancel()
		stop := context.AfterFunc(s.shutdown, cancel)
		defer stop()
		orders, err := s.waitHostOrders(ctx, hb.ClientID)
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: api.HostHeartbeatResult{Host: host, Orders: orders}}
	}))
}

// waitHostOrders returns the open orders of a host at once when one of them is
// pending; otherwise it waits until ctx ends or an order changes, and answers
// the open orders then.
func (s *Server) waitHostOrders(ctx context.Context, clientID string) ([]api.StartOrder, error) {
	for {
		changed := s.hosts.changed()
		orders, err := s.hostOrders(clientID)
		if err != nil {
			return nil, err
		}
		if ctx.Err() != nil || slices.ContainsFunc(orders, func(o api.StartOrder) bool { return o.State == api.StartOrderPending }) {
			return orders, nil
		}
		select {
		case <-ctx.Done():
			return s.hostOrders(clientID)
		case <-changed:
		}
	}
}

// hostOrders lists the open start orders that target a host, over every
// project, in creation order.
func (s *Server) hostOrders(clientID string) ([]api.StartOrder, error) {
	s.mu.Lock()
	projects := make([]*project, 0, len(s.projects))
	for _, p := range s.projects {
		projects = append(projects, p)
	}
	s.mu.Unlock()
	orders := []api.StartOrder{}
	for _, p := range projects {
		open, err := p.openOrdersOf(clientID)
		if err != nil {
			return nil, err
		}
		orders = append(orders, open...)
	}
	slices.SortFunc(orders, func(a, b api.StartOrder) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return orders, nil
}

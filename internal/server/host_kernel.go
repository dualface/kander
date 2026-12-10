package server

import (
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/hostregistry"
)

// The host registry decisions are made by the generated kernel in
// internal/statemachine/hostregistry (formal/KanderFormal/Machines/HostRegistry.lean).
// This file projects a stored host record into a kernel state and routes
// heartbeat staging, commit/rollback, online-window pruning, eviction ordering,
// and view rendering through the kernel. See docs/formal-verification.md.

var hostRegistryParams = hostregistry.Params{MaxRecent: maxRecentWorkers}

// projectHostRecord projects a stored host entry into the idle kernel state
// without clamping RecentWorkers length, so any persistence overflow above
// maxRecentWorkers diverges from the kernel state rather than being masked.
func projectHostRecord(h hostRecord, found bool) hostregistry.State {
	st := hostregistry.Initial(hostRegistryParams)
	if found {
		st.Found = true
		st.ConflictActive = !h.ConflictAt.IsZero()
		st.RecentCount = uint64(len(h.RecentWorkers))
	}
	return st
}

// hostViewStatus evaluates the observable online and conflict state of h on the
// server clock through the hostregistry kernel.
func hostViewStatus(h hostRecord, now time.Time) (online, conflictVisible bool) {
	conflictPresent := !h.ConflictAt.IsZero()
	conflictLtWindow := conflictPresent && now.Sub(h.ConflictAt) < api.HostOnlineWindow
	st, ok := hostregistry.Step(hostregistry.Initial(hostRegistryParams), hostregistry.ViewStatus{
		LastLtWindow:     now.Sub(h.LastHeartbeat) < api.HostOnlineWindow,
		ConflictPresent:  conflictPresent,
		ConflictLtWindow: conflictLtWindow,
	}, hostRegistryParams)
	if !ok {
		return false, false
	}
	return hostregistry.IsOnline(st, hostRegistryParams), hostregistry.IsConflictVisible(st, hostRegistryParams)
}

// keepRecentWorker reports whether a recent-worker entry at elapsed age stays
// within the strict online window.
func keepRecentWorker(elapsed time.Duration) bool {
	_, keep := hostregistry.Step(hostregistry.Initial(hostRegistryParams), hostregistry.PruneEntry{
		ElapsedLtWindow: elapsed < api.HostOnlineWindow,
	}, hostRegistryParams)
	return keep
}

// evictWorkerBefore reports whether candidate (atA, idA) is evicted before
// (atB, idB) under the kernel's deterministic total order.
func evictWorkerBefore(atA time.Time, idA string, atB time.Time, idB string) bool {
	var tc hostregistry.TimeOrder
	switch cmp := atA.Compare(atB); {
	case cmp < 0:
		tc = hostregistry.TimeOrderLt
	case cmp == 0:
		tc = hostregistry.TimeOrderEq
	default:
		tc = hostregistry.TimeOrderGt
	}
	_, before := hostregistry.Step(hostregistry.Initial(hostRegistryParams), hostregistry.EvictOrder{
		TimeCmp: tc,
		IdLt:    idA < idB,
	}, hostRegistryParams)
	return before
}

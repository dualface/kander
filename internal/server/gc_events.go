package server

import (
	"cmp"
	"context"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

func (g gcRun) pruneEvents(ctx context.Context, o gcOptions, report *api.ServerGCReport) {
	var pinned uint64
	if g.minPinnedEventSeq != nil {
		pinned = g.minPinnedEventSeq()
	}
	req := eventstore.PruneRequest{
		MaxAge:       o.olderThan,
		MaxRows:      cmp.Or(g.eventMaxRows, DefaultEventMaxRows),
		MinPinnedSeq: pinned,
		DryRun:       o.dryRun,
		Now:          g.now(),
	}
	var (
		res eventstore.PruneResult
		err error
	)
	switch {
	case g.events != nil:
		res, err = g.events.prune(ctx, req)
		if err == nil && !o.dryRun && res.Pruned > 0 {
			err = g.events.checkpoint(ctx)
		}
	case o.dryRun:
		// Offline dry-run must remain strictly read-only without creating or
		// modifying any file under DataDir.
		res, err = eventstore.PruneDryRun(ctx, g.data, req)
	default:
		res, err = pruneOfflineEvents(ctx, g.data, g.now, req)
	}
	ev := &api.ServerGCEvents{
		Pruned:        res.Pruned,
		PrunedThrough: res.PrunedThrough,
	}
	if err != nil {
		ev.Kept = append(ev.Kept, api.ServerGCKept{ID: "events.sqlite", Reason: err.Error()})
	}
	report.Events = ev
}

func pruneOfflineEvents(ctx context.Context, dataDir string, now func() time.Time, req eventstore.PruneRequest) (eventstore.PruneResult, error) {
	path := filepath.Join(dataDir, "events.sqlite")
	mainExists, err := fs.RegularFileExists(dataDir, path)
	if err != nil {
		return eventstore.PruneResult{}, err
	}
	if !mainExists {
		// Avoid creating an empty events.sqlite when neither the database nor
		// orphaned sidecars exist; orphaned sidecars still fail through Open.
		sidecarFound := false
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			found, checkErr := fs.RegularFileExists(dataDir, path+suffix)
			if checkErr != nil {
				return eventstore.PruneResult{}, checkErr
			}
			if found {
				sidecarFound = true
				break
			}
		}
		if !sidecarFound {
			return eventstore.PruneResult{}, nil
		}
	}
	store, err := eventstore.Open(dataDir, now)
	if err != nil {
		return eventstore.PruneResult{}, err
	}
	res, pruneErr := store.Prune(ctx, req)
	// Store.Close performs PRAGMA wal_checkpoint(TRUNCATE).
	closeErr := store.Close()
	if pruneErr != nil {
		return res, pruneErr
	}
	return res, closeErr
}

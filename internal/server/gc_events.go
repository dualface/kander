package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

const eventRetentionPolicyFile = "event-retention.json"

type eventRetentionPolicy struct {
	Schema            int    `json:"schema"`
	MaxRows           int64  `json:"max_rows"`
	HasPinnedCallback bool   `json:"has_pinned_callback,omitempty"`
	PinnedSeq         uint64 `json:"pinned_seq,omitzero"`
	CleanShutdown     bool   `json:"clean_shutdown"`
}

func writeEventRetentionPolicy(dataDir string, policy eventRetentionPolicy) error {
	policy.Schema = 1
	data, err := json.MarshalIndent(policy, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fs.WriteTextAtomicPrivate(dataDir, filepath.Join(dataDir, eventRetentionPolicyFile), string(data), true)
}

func loadOfflineEventRetention(dataDir string) (maxRows int64, pinnedSeq uint64, err error) {
	path := filepath.Join(dataDir, eventRetentionPolicyFile)
	data, found, err := fs.ReadRegularFileIfExists(dataDir, path)
	if err != nil {
		return 0, 0, fmt.Errorf("read %s: %w", eventRetentionPolicyFile, err)
	}
	if !found {
		return DefaultEventMaxRows, 0, nil
	}
	var policy eventRetentionPolicy
	if err := json.Unmarshal(data, &policy); err != nil {
		return 0, 0, fmt.Errorf("decode %s: %w", eventRetentionPolicyFile, err)
	}
	if policy.Schema != 1 {
		return 0, 0, fmt.Errorf("unsupported %s schema %d", eventRetentionPolicyFile, policy.Schema)
	}
	if policy.MaxRows < MinEventMaxRows {
		return 0, 0, fmt.Errorf("invalid %s max_rows %d", eventRetentionPolicyFile, policy.MaxRows)
	}
	if policy.HasPinnedCallback && !policy.CleanShutdown {
		return 0, 0, errors.New("runtime MinPinnedEventSeq protection cannot be resolved offline after unclean shutdown; start the server or run online gc")
	}
	return policy.MaxRows, policy.PinnedSeq, nil
}

// collectPendingReplayOutboxIDs inspects every registered project's unlinked
// disk replay sources (board outbox batches, pending control events, and
// unfinished import markers) read-only so retention/GC never deletes an event
// row whose deduplication credential is still needed on restart.
func collectPendingReplayOutboxIDs(dataDir string) ([]string, error) {
	projects, err := readRegistry(dataDir)
	if err != nil {
		return nil, fmt.Errorf("read project registry for outbox protection: %w", err)
	}
	var ids []string
	for _, info := range projects {
		root := projectRoot(dataDir, info.Name)
		exists, err := fs.DirectoryExists(dataDir, root)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		projIDs, err := collectProjectPendingOutboxIDs(root, info.ID)
		if err != nil {
			return nil, fmt.Errorf("project %s: %w", info.Name, err)
		}
		ids = append(ids, projIDs...)
	}
	return ids, nil
}

func listDirectoryIfExists(root, dir string) ([]fs.DirEntry, error) {
	entries, err := fs.ListDirectory(root, dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !errors.Is(err, fs.ErrUnsafe) {
			return nil, nil
		}
		return nil, err
	}
	return entries, nil
}

func collectProjectPendingOutboxIDs(root, projectID string) ([]string, error) {
	var ids []string

	// 1. Board transaction outbox files under serviceGroup/outbox/*.json.
	outboxDir := filepath.Join(root, servicePath("outbox"))
	if entries, err := listDirectoryIfExists(root, outboxDir); err != nil {
		return nil, err
	} else if len(entries) > 0 {
		var names []string
		for _, entry := range entries {
			if entry.Kind == fs.KindFile && strings.HasSuffix(entry.Name, ".json") {
				names = append(names, entry.Name)
			}
		}
		slices.Sort(names)
		for _, name := range names {
			var batch stagedOutboxBatch
			found, err := readJSON(root, servicePath("outbox", name), &batch)
			if err != nil {
				return nil, fmt.Errorf("read outbox %s: %w", name, err)
			}
			if !found {
				continue
			}
			opID := cmp.Or(batch.OpID, strings.TrimSuffix(name, ".json"))
			for i := range batch.Events {
				ids = append(ids, fmt.Sprintf("%s:%s:%d", projectID, opID, i))
			}
		}
	}

	// 2. Non-board pending control events under control/pending-control-events/*.json.
	ctrlDir := filepath.Join(root, pendingControlDirRel())
	if entries, err := listDirectoryIfExists(root, ctrlDir); err != nil {
		return nil, err
	} else if len(entries) > 0 {
		var names []string
		for _, entry := range entries {
			if entry.Kind == fs.KindFile && strings.HasSuffix(entry.Name, ".json") {
				names = append(names, entry.Name)
			}
		}
		slices.Sort(names)
		for _, name := range names {
			var ev pendingControlEvent
			found, err := readJSON(root, filepath.Join(pendingControlDirRel(), name), &ev)
			if err != nil {
				return nil, fmt.Errorf("read pending control event %s: %w", name, err)
			}
			if found && ev.OutboxID != "" {
				ids = append(ids, ev.OutboxID)
			}
		}
	}

	// 3. Unfinished import publication marker under control/import-pending.json.
	importPendingRel := filepath.Join("control", "import-pending.json")
	var importPending struct {
		Record struct {
			Snapshot string `json:"snapshot"`
		} `json:"record"`
	}
	if found, err := readJSON(root, importPendingRel, &importPending); err != nil {
		return nil, fmt.Errorf("read %s: %w", importPendingRel, err)
	} else if found && importPending.Record.Snapshot != "" {
		ids = append(ids, fmt.Sprintf("%s:import:%s", projectID, importPending.Record.Snapshot))
	}

	return ids, nil
}

func (g gcRun) pruneEvents(ctx context.Context, o gcOptions, report *api.ServerGCReport) {
	var (
		maxRows = cmp.Or(g.eventMaxRows, DefaultEventMaxRows)
		pinned  uint64
		err     error
	)
	now := g.now()
	if g.events == nil {
		maxRows, pinned, err = loadOfflineEventRetention(g.data)
		if err != nil {
			report.Events = &api.ServerGCEvents{
				Kept: []api.ServerGCKept{{ID: "events.sqlite", Reason: err.Error()}},
			}
			return
		}
	}
	protectedIDs, err := collectPendingReplayOutboxIDs(g.data)
	if err != nil {
		report.Events = &api.ServerGCEvents{
			Kept: []api.ServerGCKept{{ID: "events.sqlite", Reason: err.Error()}},
		}
		return
	}
	if g.events != nil && g.minPinnedEventSeq != nil {
		pinned = g.minPinnedEventSeq()
	}

	req := eventstore.PruneRequest{
		MaxAge:             o.olderThan,
		MaxRows:            maxRows,
		MinPinnedSeq:       pinned,
		ProtectedOutboxIDs: protectedIDs,
		DryRun:             o.dryRun,
		Now:                now,
	}
	var res eventstore.PruneResult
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

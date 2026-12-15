package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

const eventRetentionPolicyFile = "event-retention.json"

type eventRetentionPolicy struct {
	Schema            int    `json:"schema"`
	MaxRows           int64  `json:"max_rows"`
	HasPinnedCallback bool   `json:"has_pinned_callback,omitempty"`
	PinnedSeq         uint64 `json:"pinned_seq,omitzero"`
	CleanShutdown     bool   `json:"clean_shutdown"`
	HooksEnabled      bool   `json:"hooks_enabled,omitempty"`
	HooksDir          string `json:"hooks_dir,omitempty"`
	HooksAllowExec    bool   `json:"hooks_allow_exec,omitempty"`
	HookPinMaxAgeNS   int64  `json:"hook_pin_max_age_ns,omitempty"`
}

func writeEventRetentionPolicy(dataDir string, policy eventRetentionPolicy) error {
	policy.Schema = 1
	data, err := json.MarshalIndent(policy, "", "  ")
	if err != nil {
		return err
	}
	return fs.WriteTextAtomicPrivate(dataDir, filepath.Join(dataDir, eventRetentionPolicyFile), string(append(data, '\n')), true)
}

func loadOfflineEventRetention(ctx context.Context, dataDir string, now time.Time) (maxRows int64, pinnedSeq uint64, err error) {
	data, found, err := fs.ReadRegularFileIfExists(dataDir, filepath.Join(dataDir, eventRetentionPolicyFile))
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
	pinnedSeq = policy.PinnedSeq
	if policy.HooksEnabled {
		hookPin, err := resolveOfflineHookPinnedSeq(ctx, dataDir, policy, now)
		if err != nil {
			return 0, 0, fmt.Errorf("resolve offline hook pinned seq: %w", err)
		}
		if hookPin > 0 && (pinnedSeq == 0 || hookPin < pinnedSeq) {
			pinnedSeq = hookPin
		}
	}
	return policy.MaxRows, pinnedSeq, nil
}

func resolveOfflineHookPinnedSeq(ctx context.Context, dataDir string, policy eventRetentionPolicy, now time.Time) (uint64, error) {
	hooksRoot, hooksDir := dataDir, filepath.Join(dataDir, hooks.HooksDirName)
	if custom := strings.TrimSpace(policy.HooksDir); custom != "" {
		hooksDir = filepath.Clean(custom)
		hooksRoot = hooksDir
	}
	reg := hooks.NewRegistry(hooksRoot, hooksDir, hooks.LoadOptions{Role: hooks.HostRoleServer, AllowExecHooks: policy.HooksAllowExec})
	reg.Load()
	enabled := map[string]struct{}{}
	for _, def := range reg.Active() {
		if def.IsEnabled() {
			enabled[def.Name] = struct{}{}
		}
	}
	if len(enabled) == 0 {
		return 0, nil
	}
	epoch, hasEvents, err := eventstore.ReadEpochReadOnly(ctx, dataDir)
	if err != nil || !hasEvents || epoch == "" {
		return 0, err
	}
	snap, err := hooks.InspectReadOnly(ctx, filepath.Join(dataDir, hooks.DispatchDBName), hooks.InspectOptions{ServerKey: serverHookKey})
	if err != nil || !snap.Exists {
		return 0, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	pinMaxAge := hooks.DefaultPinMaxAge
	if policy.HookPinMaxAgeNS > 0 {
		pinMaxAge = time.Duration(policy.HookPinMaxAgeNS)
	}
	cutoffNS := now.UTC().Add(-pinMaxAge).UnixNano()
	var minSeq uint64
	var hasAny bool
	for _, cur := range snap.Cursors {
		if cur.ServerKey != serverHookKey || cur.Epoch != epoch || cur.UpdatedAt.UnixNano() < cutoffNS {
			continue
		}
		if _, ok := enabled[cur.HookName]; !ok {
			continue
		}
		if !hasAny || cur.LastSeq < minSeq {
			minSeq, hasAny = cur.LastSeq, true
		}
	}
	if !hasAny {
		return 0, nil
	}
	return max(minSeq, 1), nil
}

func collectPendingReplayOutboxIDs(dataDir string) ([]string, error) {
	projects, err := readRegistry(dataDir)
	if err != nil {
		return nil, fmt.Errorf("read project registry for outbox protection: %w", err)
	}
	var ids []string
	for _, info := range projects {
		root := projectRoot(dataDir, info.Name)
		if exists, err := fs.DirectoryExists(dataDir, root); err != nil {
			return nil, err
		} else if !exists {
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
	if err != nil && errors.Is(err, os.ErrNotExist) && !errors.Is(err, fs.ErrUnsafe) {
		return nil, nil
	}
	return entries, err
}

func collectProjectPendingOutboxIDs(root, projectID string) ([]string, error) {
	dbPath := filepath.Join(root, board.ProjectStoreFilename)
	if hasDB, err := fs.RegularFileExists(root, dbPath); err != nil || !hasDB {
		return nil, err
	}
	var ids []string
	err := board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
		rows, err := r.ListOutbox(0)
		if err != nil {
			return err
		}
		for _, row := range rows {
			var batch stagedOutboxBatch
			if err := json.Unmarshal(row.Payload, &batch); err != nil {
				return fmt.Errorf("read outbox %d: %w", row.Seq, err)
			}
			opID := cmp.Or(batch.OpID, row.OpID)
			for i := range batch.Events {
				ids = append(ids, outboxRecordID(projectID, opID, i, batch.ResetProject))
			}
		}
		ctrlRows, err := r.ListPendingControlEvents()
		if err != nil {
			return err
		}
		for _, row := range ctrlRows {
			var ev pendingControlEvent
			if err := json.Unmarshal(row.Payload, &ev); err != nil {
				return fmt.Errorf("read pending control event %s: %w", row.EventKey, err)
			}
			if ev.OutboxID != "" {
				ids = append(ids, ev.OutboxID)
			}
		}
		return nil
	})
	return ids, err
}

func (g gcRun) pruneEvents(ctx context.Context, o gcOptions, report *api.ServerGCReport) {
	maxRows, pinned, now := cmp.Or(g.eventMaxRows, DefaultEventMaxRows), uint64(0), g.now()
	var err error
	if g.events == nil {
		if maxRows, pinned, err = loadOfflineEventRetention(ctx, g.data, now); err != nil {
			report.Events = &api.ServerGCEvents{Kept: []api.ServerGCKept{{ID: "events.sqlite", Reason: err.Error()}}}
			return
		}
	}
	protectedIDs, err := collectPendingReplayOutboxIDs(g.data)
	if err != nil {
		report.Events = &api.ServerGCEvents{Kept: []api.ServerGCKept{{ID: "events.sqlite", Reason: err.Error()}}}
		return
	}
	if g.events != nil && g.minPinnedEventSeq != nil {
		pinned = g.minPinnedEventSeq()
	}
	req := eventstore.PruneRequest{MaxAge: o.olderThan, MaxRows: maxRows, MinPinnedSeq: pinned, ProtectedOutboxIDs: protectedIDs, DryRun: o.dryRun, Now: now}
	var res eventstore.PruneResult
	switch {
	case g.events != nil:
		res, err = g.events.prune(ctx, req)
		if err == nil && !o.dryRun && res.Pruned > 0 {
			err = g.events.checkpoint(ctx)
		}
	case o.dryRun:
		res, err = eventstore.PruneDryRun(ctx, g.data, req)
	default:
		res, err = pruneOfflineEvents(ctx, g.data, g.now, req)
	}
	ev := &api.ServerGCEvents{Pruned: res.Pruned, PrunedThrough: res.PrunedThrough}
	if err != nil {
		ev.Kept = append(ev.Kept, api.ServerGCKept{ID: "events.sqlite", Reason: err.Error()})
	}
	report.Events = ev
}

func pruneOfflineEvents(ctx context.Context, dataDir string, now func() time.Time, req eventstore.PruneRequest) (eventstore.PruneResult, error) {
	path := filepath.Join(dataDir, "events.sqlite")
	exists := false
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		found, err := fs.RegularFileExists(dataDir, path+suffix)
		if err != nil {
			return eventstore.PruneResult{}, err
		}
		if found {
			exists = true
			break
		}
	}
	if !exists {
		return eventstore.PruneResult{}, nil
	}
	store, err := eventstore.Open(dataDir, now)
	if err != nil {
		return eventstore.PruneResult{}, err
	}
	res, pruneErr := store.Prune(ctx, req)
	closeErr := store.Close()
	if pruneErr != nil {
		return res, pruneErr
	}
	return res, closeErr
}

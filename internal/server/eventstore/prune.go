package eventstore

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
)

// DefaultPruneBatchSize is the default number of rows deleted per SQLite
// transaction during Prune.
const DefaultPruneBatchSize = 1000

// PruneRequest configures retention pruning of old events.
// MaxAge == 0 disables age-based pruning; MaxRows == 0 disables row-count
// pruning. When MinPinnedSeq > 0, events with seq >= MinPinnedSeq are kept.
// ProtectedOutboxIDs names outbox_id values whose source files still reside on
// disk and have not yet been durably unlinked; any matching row and all rows
// with seq >= its seq are retained so replay deduplication remains intact.
type PruneRequest struct {
	MaxAge             time.Duration
	MaxRows            int64
	BatchSize          int
	MinPinnedSeq       uint64
	ProtectedOutboxIDs []string
	DryRun             bool
	Now                time.Time
}

// PruneResult summarizes rows pruned (or prunable in DryRun) and the resulting
// pruned_through_seq floor.
type PruneResult struct {
	Pruned        int64
	PrunedThrough uint64
}

// Prune deletes old events in bounded batches while atomically advancing
// event_meta.pruned_through_seq inside each batch transaction. In DryRun mode
// no rows or metadata are modified.
func (s *Store) Prune(ctx context.Context, req PruneRequest) (PruneResult, error) {
	if err := validatePruneRequest(req); err != nil {
		return PruneResult{}, err
	}
	now := req.Now
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}

	if req.DryRun {
		if s.closed.Load() {
			return PruneResult{}, ErrClosed
		}
		tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			if s.closed.Load() {
				return PruneResult{}, ErrClosed
			}
			return PruneResult{}, err
		}
		defer tx.Rollback()

		plan, err := computePrunePlan(ctx, tx, s.path, req, now)
		if err != nil {
			return PruneResult{}, err
		}
		return PruneResult{Pruned: plan.count, PrunedThrough: plan.projectedThrough}, nil
	}

	s.mu.Lock()
	if s.closed.Load() {
		s.mu.Unlock()
		return PruneResult{}, ErrClosed
	}
	plan, err := computePrunePlan(ctx, s.writer, s.path, req, now)
	s.mu.Unlock()
	if err != nil {
		return PruneResult{}, err
	}
	if plan.count == 0 || plan.maxSeq == 0 {
		return PruneResult{Pruned: 0, PrunedThrough: plan.currentThrough}, nil
	}

	batchSize := cmp.Or(req.BatchSize, DefaultPruneBatchSize)
	var totalPruned int64
	latestThrough := plan.currentThrough
	for {
		if err := ctx.Err(); err != nil {
			return PruneResult{Pruned: totalPruned, PrunedThrough: latestThrough}, err
		}
		deleted, through, done, err := s.pruneOneBatch(ctx, plan.maxSeq, batchSize)
		if err != nil {
			return PruneResult{Pruned: totalPruned, PrunedThrough: latestThrough}, err
		}
		totalPruned += deleted
		latestThrough = through
		if done {
			return PruneResult{Pruned: totalPruned, PrunedThrough: latestThrough}, nil
		}
	}
}

func (s *Store) pruneOneBatch(ctx context.Context, maxSeq uint64, batchSize int) (deleted int64, prunedThrough uint64, done bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return 0, 0, false, ErrClosed
	}

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, false, err
	}
	defer tx.Rollback()

	var batchMax int64
	if err := tx.QueryRowContext(
		ctx,
		"SELECT COALESCE(MAX(seq), 0) FROM (SELECT seq FROM events WHERE seq <= ? ORDER BY seq ASC LIMIT ?)",
		int64(maxSeq),
		batchSize,
	).Scan(&batchMax); err != nil {
		return 0, 0, false, err
	}
	if batchMax <= 0 {
		var current int64
		if err := tx.QueryRowContext(ctx, "SELECT pruned_through_seq FROM event_meta WHERE id = 1").Scan(&current); err != nil {
			return 0, 0, false, err
		}
		if current < 0 {
			return 0, 0, false, corruptError(s.path, fmt.Sprintf("negative pruned_through_seq %d", current))
		}
		return 0, uint64(current), true, nil
	}

	res, err := tx.ExecContext(ctx, "DELETE FROM events WHERE seq <= ?", batchMax)
	if err != nil {
		return 0, 0, false, err
	}
	deleted, err = res.RowsAffected()
	if err != nil {
		return 0, 0, false, err
	}
	if _, err := tx.ExecContext(
		ctx,
		"UPDATE event_meta SET pruned_through_seq = MAX(pruned_through_seq, ?) WHERE id = 1",
		batchMax,
	); err != nil {
		return 0, 0, false, err
	}

	var updated int64
	if err := tx.QueryRowContext(ctx, "SELECT pruned_through_seq FROM event_meta WHERE id = 1").Scan(&updated); err != nil {
		return 0, 0, false, err
	}
	if updated < 0 {
		return 0, 0, false, corruptError(s.path, fmt.Sprintf("negative pruned_through_seq %d", updated))
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, false, err
	}

	finished := deleted < int64(batchSize) || uint64(batchMax) >= maxSeq
	return deleted, uint64(updated), finished, nil
}

// PruneDryRun counts prunable events in <data-dir>/events.sqlite without
// creating, modifying, or checkpointing any file. When dataDir or
// events.sqlite does not exist, it returns a zero PruneResult and nil error.
func PruneDryRun(ctx context.Context, dataDir string, req PruneRequest) (PruneResult, error) {
	if err := validatePruneRequest(req); err != nil {
		return PruneResult{}, err
	}
	if strings.TrimSpace(dataDir) == "" {
		return PruneResult{}, errors.New("eventstore: data directory is required")
	}
	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		return PruneResult{}, err
	}
	dirExists, err := fs.DirectoryExists(absDir, absDir)
	if err != nil {
		return PruneResult{}, err
	}
	if !dirExists {
		return PruneResult{}, nil
	}

	path := filepath.Join(absDir, filename)
	files, err := inspectDatabaseFiles(absDir, path)
	if err != nil {
		return PruneResult{}, err
	}
	if !files.main {
		if files.anySidecar() {
			return PruneResult{}, corruptError(path, "database file is missing while SQLite sidecar files exist")
		}
		return PruneResult{}, nil
	}

	now := req.Now
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	var result PruneResult
	err = withReadOnlySnapshot(ctx, absDir, path, files, func(q queryRunner) error {
		if err := checkQuickCheck(ctx, q, path); err != nil {
			return err
		}
		if _, _, err := verifySchemaMeta(ctx, q, path); err != nil {
			return err
		}
		plan, err := computePrunePlan(ctx, q, path, req, now)
		if err != nil {
			return err
		}
		result = PruneResult{Pruned: plan.count, PrunedThrough: plan.projectedThrough}
		return nil
	})
	if err != nil {
		return PruneResult{}, err
	}
	return result, nil
}

func validatePruneRequest(req PruneRequest) error {
	if req.MaxAge < 0 {
		return fmt.Errorf("%w: max_age %v must be non-negative", ErrInvalidQuery, req.MaxAge)
	}
	if req.MaxRows < 0 {
		return fmt.Errorf("%w: max_rows %d must be non-negative", ErrInvalidQuery, req.MaxRows)
	}
	if req.BatchSize < 0 {
		return fmt.Errorf("%w: batch_size %d must be non-negative", ErrInvalidQuery, req.BatchSize)
	}
	return nil
}

type prunePlan struct {
	maxSeq           uint64
	count            int64
	currentThrough   uint64
	projectedThrough uint64
}

func computePrunePlan(ctx context.Context, q queryRower, path string, req PruneRequest, now time.Time) (prunePlan, error) {
	var currentThroughRaw int64
	if err := q.QueryRowContext(ctx, "SELECT pruned_through_seq FROM event_meta WHERE id = 1").Scan(&currentThroughRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) || isSQLiteCorruptError(err) {
			return prunePlan{}, corruptError(path, err.Error())
		}
		return prunePlan{}, err
	}
	if currentThroughRaw < 0 {
		return prunePlan{}, corruptError(path, fmt.Sprintf("negative pruned_through_seq %d", currentThroughRaw))
	}
	currentThrough := uint64(currentThroughRaw)

	var ageMaxSeq uint64
	if req.MaxAge > 0 {
		cutoffNS := now.UTC().Add(-req.MaxAge).UnixNano()
		// Limit age pruning to the contiguous prefix strictly before the first
		// still-in-retention event so out-of-order late events never cause an
		// in-retention event to be deleted or skipped by pruned_through_seq.
		// The unary '+' keeps SQLite scanning primary-key seq order and stopping
		// at the first non-expired row.
		var firstFresh int64
		err := q.QueryRowContext(
			ctx,
			"SELECT seq FROM events WHERE +at_ns >= ? ORDER BY seq ASC LIMIT 1",
			cutoffNS,
		).Scan(&firstFresh)
		if errors.Is(err, sql.ErrNoRows) {
			var maxExisting int64
			if err := q.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq), 0) FROM events").Scan(&maxExisting); err != nil {
				return prunePlan{}, err
			}
			if maxExisting > 0 {
				ageMaxSeq = uint64(maxExisting)
			}
		} else if err != nil {
			return prunePlan{}, err
		} else if firstFresh > 0 {
			var beforeFresh int64
			if err := q.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq), 0) FROM events WHERE seq < ?", firstFresh).Scan(&beforeFresh); err != nil {
				return prunePlan{}, err
			}
			if beforeFresh > 0 {
				ageMaxSeq = uint64(beforeFresh)
			}
		}
	}

	var rowMaxSeq uint64
	if req.MaxRows > 0 {
		var totalRows int64
		if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM events").Scan(&totalRows); err != nil {
			return prunePlan{}, err
		}
		if totalRows > req.MaxRows {
			excess := totalRows - req.MaxRows
			var raw int64
			var rowErr error
			if excess <= req.MaxRows {
				rowErr = q.QueryRowContext(ctx, "SELECT seq FROM events ORDER BY seq ASC LIMIT 1 OFFSET ?", excess-1).Scan(&raw)
			} else {
				rowErr = q.QueryRowContext(ctx, "SELECT seq FROM events ORDER BY seq DESC LIMIT 1 OFFSET ?", req.MaxRows).Scan(&raw)
			}
			if rowErr != nil && !errors.Is(rowErr, sql.ErrNoRows) {
				return prunePlan{}, rowErr
			}
			if rowErr == nil && raw > 0 {
				rowMaxSeq = uint64(raw)
			}
		}
	}

	ceiling := max(ageMaxSeq, rowMaxSeq)
	if ceiling == 0 {
		return prunePlan{currentThrough: currentThrough, projectedThrough: currentThrough}, nil
	}
	if req.MinPinnedSeq > 0 && ceiling >= req.MinPinnedSeq {
		ceiling = req.MinPinnedSeq - 1
	}
	if ceiling > 0 && len(req.ProtectedOutboxIDs) > 0 {
		protectedMin, err := minSeqForOutboxIDs(ctx, q, req.ProtectedOutboxIDs)
		if err != nil {
			return prunePlan{}, err
		}
		if protectedMin > 0 && ceiling >= protectedMin {
			ceiling = protectedMin - 1
		}
	}
	if ceiling == 0 {
		return prunePlan{currentThrough: currentThrough, projectedThrough: currentThrough}, nil
	}

	var count int64
	var highestRaw int64
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*), COALESCE(MAX(seq), 0) FROM events WHERE seq <= ?", int64(ceiling)).Scan(&count, &highestRaw); err != nil {
		return prunePlan{}, err
	}
	if count == 0 || highestRaw <= 0 {
		return prunePlan{currentThrough: currentThrough, projectedThrough: currentThrough}, nil
	}
	highest := uint64(highestRaw)
	return prunePlan{
		maxSeq:           highest,
		count:            count,
		currentThrough:   currentThrough,
		projectedThrough: max(currentThrough, highest),
	}, nil
}

// minSeqForOutboxIDs returns the smallest seq in events matching any non-empty
// outbox_id in ids (0 when none exist), querying in bounded chunks to stay well
// under SQLite's bind parameter limit.
func minSeqForOutboxIDs(ctx context.Context, q queryRower, ids []string) (uint64, error) {
	const chunkSize = 500
	var minSeq uint64
	batch := make([]any, 0, chunkSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		placeholders := strings.Repeat("?,", len(batch)-1) + "?"
		var raw int64
		if err := q.QueryRowContext(
			ctx,
			"SELECT COALESCE(MIN(seq), 0) FROM events WHERE outbox_id IN ("+placeholders+")",
			batch...,
		).Scan(&raw); err != nil {
			return err
		}
		if raw > 0 {
			u := uint64(raw)
			if minSeq == 0 || u < minSeq {
				minSeq = u
			}
		}
		batch = batch[:0]
		return nil
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		batch = append(batch, id)
		if len(batch) == chunkSize {
			if err := flush(); err != nil {
				return 0, err
			}
		}
	}
	if err := flush(); err != nil {
		return 0, err
	}
	return minSeq, nil
}

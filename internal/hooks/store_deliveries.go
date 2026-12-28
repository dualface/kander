package hooks

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
)

type IngestEntry struct {
	HookName    string
	Mode        string
	Event       api.Event
	MaxAttempts int
}

type ClaimDueOptions struct {
	Limit            int
	Now              time.Time
	AllowedHooks     map[string]int
	StrictOrderHooks map[string]bool

	HookModes map[string]string
}

type DeliveryFilter struct {
	ServerKey string
	HookName  string
	Status    string
	BeforeID  int64
	Limit     int
}

type RequeueRequest struct {
	ServerKey   string
	HookName    string
	DeliveryIDs []int64
	Dead        bool
}

type PruneOptions struct {
	Now              time.Time
	SucceededMaxAge  time.Duration
	SucceededMaxRows int64
	DeadMaxAge       time.Duration
	DeadMaxRows      int64
	BatchSize        int
}

type PruneResult struct {
	SucceededDeleted int64
	DeadDeleted      int64
}

func (s *Store) IngestBatch(ctx context.Context, serverKey, epoch string, cursorSeq map[string]uint64, entries []IngestEntry) (int, error) {
	serverKey = NormalizeServerKey(serverKey)
	if serverKey == "" {
		return 0, fmt.Errorf("%w: server_key is required", ErrInvalidQuery)
	}
	if len(cursorSeq) > 0 && strings.TrimSpace(epoch) == "" {
		return 0, fmt.Errorf("%w: epoch is required when advancing cursors", ErrInvalidQuery)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return 0, ErrStoreClosed
	}

	now := s.now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	nowNS := now.UnixNano()

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	inserted := 0
	for _, entry := range entries {
		if entry.HookName == "" {
			return 0, fmt.Errorf("%w: ingest entry hook_name is required", ErrInvalidQuery)
		}
		maxAttempts := entry.MaxAttempts
		if maxAttempts <= 0 {
			maxAttempts = DefaultExecMaxAttempts
		}
		eventID := entry.Event.EventID
		if eventID == "" {
			eventID = fmt.Sprintf("%s:%d", epoch, entry.Event.Seq)
		}
		payloadBytes, err := json.Marshal(entry.Event)
		if err != nil {
			return 0, fmt.Errorf("marshal event %q: %w", eventID, err)
		}
		res, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO deliveries (
				server_key, hook_name, mode, dedupe_key, event_id, seq, event_type, project_id,
				payload, status, attempts, max_attempts, next_attempt_at_ns,
				last_status_code, last_error, created_at_ns, updated_at_ns
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, 0, 0, '', ?, ?)`,
			serverKey, entry.HookName, entry.Mode, eventID, eventID, int64(entry.Event.Seq),
			entry.Event.Type, entry.Event.ProjectID, string(payloadBytes),
			DeliveryStatusPending, maxAttempts, nowNS, nowNS,
		)
		if err != nil {
			return 0, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		inserted += int(affected)
	}

	for _, hookName := range slices.Sorted(maps.Keys(cursorSeq)) {
		seq := cursorSeq[hookName]
		existing, found, err := queryCursor(ctx, tx, serverKey, hookName)
		if err != nil {
			return 0, err
		}
		if !found {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO hook_cursors (server_key, hook_name, epoch, last_seq, reset_count, last_reset_at, updated_at, updated_at_ns)
				 VALUES (?, ?, ?, ?, 0, '', ?, ?)`,
				serverKey, hookName, epoch, int64(seq), nowStr, nowNS,
			); err != nil {
				return 0, err
			}
			continue
		}
		if existing.Epoch == epoch {
			nextSeq := max(existing.LastSeq, seq)
			if _, err := tx.ExecContext(ctx,
				`UPDATE hook_cursors SET last_seq = ?, updated_at = ?, updated_at_ns = ?
				 WHERE server_key = ? AND hook_name = ?`,
				int64(nextSeq), nowStr, nowNS, serverKey, hookName,
			); err != nil {
				return 0, err
			}
		} else {
			if _, err := tx.ExecContext(ctx,
				`UPDATE hook_cursors
				 SET epoch = ?, last_seq = ?, reset_count = reset_count + 1, last_reset_at = ?, updated_at = ?, updated_at_ns = ?
				 WHERE server_key = ? AND hook_name = ?`,
				epoch, int64(seq), nowStr, nowStr, nowNS, serverKey, hookName,
			); err != nil {
				return 0, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return inserted, nil
}

type ReplayBatch struct {
	ServerKey string
	Events    []api.Event
}

func (s *Store) EnqueueReplay(ctx context.Context, serverKey, hookName, mode string, events []api.Event, maxAttempts int) ([]int64, error) {
	return s.EnqueueReplayBatch(ctx, hookName, mode, []ReplayBatch{{ServerKey: serverKey, Events: events}}, maxAttempts)
}

func (s *Store) EnqueueReplayBatch(ctx context.Context, hookName, mode string, batches []ReplayBatch, maxAttempts int) ([]int64, error) {
	if hookName == "" {
		return nil, fmt.Errorf("%w: hook_name is required", ErrInvalidQuery)
	}
	totalEvents := 0
	normalized := make([]ReplayBatch, 0, len(batches))
	for _, b := range batches {
		sk := NormalizeServerKey(b.ServerKey)
		if sk == "" {
			return nil, fmt.Errorf("%w: server_key is required", ErrInvalidQuery)
		}
		if len(b.Events) == 0 {
			continue
		}
		totalEvents += len(b.Events)
		normalized = append(normalized, ReplayBatch{ServerKey: sk, Events: b.Events})
	}
	if totalEvents == 0 {
		return nil, nil
	}
	if maxAttempts <= 0 {
		maxAttempts = DefaultExecMaxAttempts
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return nil, ErrStoreClosed
	}

	nowNS := s.now().UTC().UnixNano()
	if nowNS <= s.lastReplayNS {
		nowNS = s.lastReplayNS + 1
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	ids := make([]int64, 0, totalEvents)
	var lastUsedTS int64
	seqIdx := int64(0)
	for _, batch := range normalized {
		for _, ev := range batch.Events {
			eventID := ev.EventID
			if eventID == "" {
				eventID = fmt.Sprintf("seq:%d", ev.Seq)
			}
			ts := nowNS + seqIdx
			seqIdx++
			lastUsedTS = ts
			dedupeKey := fmt.Sprintf("replay:%d:%s", ts, eventID)
			payloadBytes, err := json.Marshal(ev)
			if err != nil {
				return nil, fmt.Errorf("marshal replay event %q: %w", eventID, err)
			}
			res, err := tx.ExecContext(ctx,
				`INSERT INTO deliveries (
					server_key, hook_name, mode, dedupe_key, event_id, seq, event_type, project_id,
					payload, status, attempts, max_attempts, next_attempt_at_ns,
					last_status_code, last_error, created_at_ns, updated_at_ns
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, 0, 0, '', ?, ?)`,
				batch.ServerKey, hookName, mode, dedupeKey, eventID, int64(ev.Seq),
				ev.Type, ev.ProjectID, string(payloadBytes),
				DeliveryStatusPending, maxAttempts, nowNS, nowNS,
			)
			if err != nil {
				return nil, err
			}
			id, err := res.LastInsertId()
			if err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if lastUsedTS > s.lastReplayNS {
		s.lastReplayNS = lastUsedTS
	}
	return ids, nil
}

func (s *Store) RecoverInterrupted(ctx context.Context) (deadCount int, retryCount int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return 0, 0, ErrStoreClosed
	}
	if err := s.ensureLegacyModeIndexLocked(ctx); err != nil {
		return 0, 0, err
	}

	nowNS := s.now().UTC().UnixNano()
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	resDead, err := tx.ExecContext(ctx,
		`UPDATE deliveries
		 SET status = ?, next_attempt_at_ns = 0, last_error = ?, updated_at_ns = ?
		 WHERE status = ? AND (attempts >= max_attempts OR max_attempts <= 1)`,
		DeliveryStatusDead, interruptedExitError, nowNS, DeliveryStatusRunning,
	)
	if err != nil {
		return 0, 0, err
	}
	nDead, err := resDead.RowsAffected()
	if err != nil {
		return 0, 0, err
	}

	resRetry, err := tx.ExecContext(ctx,
		`UPDATE deliveries
		 SET status = ?, next_attempt_at_ns = ?, last_error = ?, updated_at_ns = ?
		 WHERE status = ?`,
		DeliveryStatusRetryWait, nowNS, interruptedExitError, nowNS, DeliveryStatusRunning,
	)
	if err != nil {
		return 0, 0, err
	}
	nRetry, err := resRetry.RowsAffected()
	if err != nil {
		return 0, 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return int(nDead), int(nRetry), nil
}

func (s *Store) FailMismatchedModeDeliveries(ctx context.Context, activeModes map[string]string) (int, error) {
	if len(activeModes) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return 0, ErrStoreClosed
	}

	nowNS := s.now().UTC().UnixNano()
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var total int64
	for _, hookName := range slices.Sorted(maps.Keys(activeModes)) {
		activeMode := activeModes[hookName]
		if activeMode == "" {
			continue
		}
		res, err := tx.ExecContext(ctx,
			`UPDATE deliveries
			 SET status = ?, next_attempt_at_ns = 0,
			     last_error = 'hook mode changed from "' || mode || '" to "' || ? || '" since enqueue',
			     updated_at_ns = ?
			 WHERE hook_name = ? AND status IN (?, ?) AND mode != '' AND mode != ?`,
			DeliveryStatusDead, activeMode, nowNS,
			hookName, DeliveryStatusPending, DeliveryStatusRetryWait, activeMode,
		)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		total += n
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(total), nil
}

func (s *Store) ClaimDue(ctx context.Context, opts ClaimDueOptions) ([]Delivery, error) {
	claimed, _, err := s.claimDue(ctx, opts)
	return claimed, err
}

func (s *Store) claimDue(ctx context.Context, opts ClaimDueOptions) ([]Delivery, bool, error) {
	if opts.Limit <= 0 {
		return nil, false, nil
	}
	now := opts.Now
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}
	nowNS := now.UnixNano()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return nil, false, ErrStoreClosed
	}
	if err := s.ensureLegacyModeIndexLocked(ctx); err != nil {
		return nil, false, err
	}

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()

	pairRows, err := tx.QueryContext(ctx,
		`SELECT DISTINCT server_key, hook_name FROM deliveries
		 WHERE status IN (?, ?) AND next_attempt_at_ns <= ?
		 ORDER BY server_key ASC, hook_name ASC`,
		DeliveryStatusPending, DeliveryStatusRetryWait, nowNS,
	)
	if err != nil {
		return nil, false, err
	}
	var pairs []claimPairKey
	for pairRows.Next() {
		var p claimPairKey
		if err := pairRows.Scan(&p.serverKey, &p.hookName); err != nil {
			pairRows.Close()
			return nil, false, err
		}
		if opts.AllowedHooks != nil && opts.AllowedHooks[p.hookName] <= 0 {
			continue
		}
		pairs = append(pairs, p)
	}
	if err := pairRows.Err(); err != nil {
		pairRows.Close()
		return nil, false, err
	}
	pairRows.Close()
	if len(pairs) == 0 {
		return nil, false, nil
	}

	if s.hasClaimPair && len(pairs) > 1 {
		startIdx := 0
		for i, p := range pairs {
			if compareClaimPair(p, s.lastClaimPair) > 0 {
				startIdx = i
				break
			}
		}
		if startIdx > 0 {
			rotated := make([]claimPairKey, 0, len(pairs))
			rotated = append(rotated, pairs[startIdx:]...)
			rotated = append(rotated, pairs[:startIdx]...)
			pairs = rotated
		}
	}

	remainingPerHook := maps.Clone(opts.AllowedHooks)
	perPairCandidates := make([][]Delivery, len(pairs))
	sawModeMismatch := false
	for i, p := range pairs {
		expectedMode := opts.HookModes[p.hookName]
		if opts.StrictOrderHooks[p.hookName] {
			row, found, err := queryEarliestActiveDelivery(ctx, tx, p.serverKey, p.hookName)
			if err != nil {
				return nil, false, err
			}
			if found && row.Status != DeliveryStatusRunning && expectedMode != "" && row.Mode != "" && row.Mode != expectedMode {
				sawModeMismatch = true
				continue
			}
			if found && row.Status != DeliveryStatusRunning && (row.NextAttemptAt.IsZero() || !row.NextAttemptAt.After(now)) {
				perPairCandidates[i] = []Delivery{row}
			}
			continue
		}

		pairCap := opts.Limit
		if remainingPerHook != nil {
			pairCap = min(pairCap, remainingPerHook[p.hookName])
		}
		if pairCap <= 0 {
			continue
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT id, server_key, hook_name, mode, dedupe_key, event_id, seq, event_type, project_id,
			        payload, status, attempts, max_attempts, next_attempt_at_ns,
			        last_status_code, last_error, created_at_ns, updated_at_ns
			 FROM deliveries
			 WHERE server_key = ? AND hook_name = ? AND status IN (?, ?) AND next_attempt_at_ns <= ?
			   AND (? = '' OR mode = '' OR mode = ?)
			 ORDER BY next_attempt_at_ns ASC, seq ASC, id ASC
			 LIMIT ?`,
			p.serverKey, p.hookName, DeliveryStatusPending, DeliveryStatusRetryWait, nowNS, expectedMode, expectedMode, pairCap,
		)
		if err != nil {
			return nil, false, err
		}
		var list []Delivery
		for rows.Next() {
			d, err := scanDelivery(rows)
			if err != nil {
				rows.Close()
				return nil, false, err
			}
			list = append(list, d)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, false, err
		}
		rows.Close()
		if len(list) == 0 && expectedMode != "" {
			var hasMismatch int
			if err := tx.QueryRowContext(ctx,
				`SELECT 1 FROM deliveries
				 WHERE server_key = ? AND hook_name = ? AND status IN (?, ?) AND next_attempt_at_ns <= ?
				   AND mode != '' AND mode != ?
				 LIMIT 1`,
				p.serverKey, p.hookName, DeliveryStatusPending, DeliveryStatusRetryWait, nowNS, expectedMode,
			).Scan(&hasMismatch); err == nil {
				sawModeMismatch = true
			}
		}
		perPairCandidates[i] = list
	}

	selected := make([]Delivery, 0, min(opts.Limit, len(pairs)))
	offsets := make([]int, len(pairs))
	for len(selected) < opts.Limit {
		progressed := false
		for i, p := range pairs {
			if len(selected) >= opts.Limit {
				break
			}
			if offsets[i] >= len(perPairCandidates[i]) {
				continue
			}
			if remainingPerHook != nil && remainingPerHook[p.hookName] <= 0 {
				offsets[i] = len(perPairCandidates[i])
				continue
			}
			d := perPairCandidates[i][offsets[i]]
			offsets[i]++
			selected = append(selected, d)
			if remainingPerHook != nil {
				remainingPerHook[p.hookName]--
			}
			progressed = true
		}
		if !progressed {
			break
		}
	}
	if len(selected) == 0 {
		return nil, sawModeMismatch, nil
	}

	claimed := make([]Delivery, 0, len(selected))
	for _, d := range selected {
		expectedMode := opts.HookModes[d.HookName]
		res, err := tx.ExecContext(ctx,
			`UPDATE deliveries
			 SET status = ?, attempts = attempts + 1, updated_at_ns = ?
			 WHERE id = ? AND status IN (?, ?) AND (? = '' OR mode = '' OR mode = ?)`,
			DeliveryStatusRunning, nowNS, d.ID, DeliveryStatusPending, DeliveryStatusRetryWait, expectedMode, expectedMode,
		)
		if err != nil {
			return nil, sawModeMismatch, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return nil, sawModeMismatch, err
		}
		if affected == 1 {
			d.Status = DeliveryStatusRunning
			d.Attempts++
			d.UpdatedAt = now
			claimed = append(claimed, d)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, sawModeMismatch, err
	}
	if len(claimed) > 0 {
		last := claimed[len(claimed)-1]
		s.lastClaimPair = claimPairKey{serverKey: last.ServerKey, hookName: last.HookName}
		s.hasClaimPair = true
	}
	return claimed, sawModeMismatch, nil
}

func (s *Store) NextDueAt(ctx context.Context) (time.Time, bool, error) {
	if s.closed.Load() {
		return time.Time{}, false, ErrStoreClosed
	}
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if s.closed.Load() {
			return time.Time{}, false, ErrStoreClosed
		}
		return time.Time{}, false, err
	}
	defer tx.Rollback()

	var minNS sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT MIN(next_attempt_at_ns) FROM deliveries WHERE status = ? AND next_attempt_at_ns > 0`,
		DeliveryStatusRetryWait,
	).Scan(&minNS); err != nil {
		return time.Time{}, false, err
	}
	if !minNS.Valid {
		return time.Time{}, false, nil
	}
	return time.Unix(0, minNS.Int64).UTC(), true, nil
}

func (s *Store) MarkSucceeded(ctx context.Context, id int64, statusCode int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}
	if s.beforeMarkHook != nil {
		if err := s.beforeMarkHook(DeliveryStatusSucceeded, id); err != nil {
			return err
		}
	}
	nowNS := s.now().UTC().UnixNano()
	_, err := s.writer.ExecContext(ctx,
		`UPDATE deliveries
		 SET status = ?, next_attempt_at_ns = 0, last_status_code = ?, last_error = '', updated_at_ns = ?
		 WHERE id = ?`,
		DeliveryStatusSucceeded, statusCode, nowNS, id,
	)
	return err
}

func (s *Store) MarkRetry(ctx context.Context, id int64, nextAttemptAt time.Time, statusCode int, lastErr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}
	if s.beforeMarkHook != nil {
		if err := s.beforeMarkHook(DeliveryStatusRetryWait, id); err != nil {
			return err
		}
	}
	nowNS := s.now().UTC().UnixNano()
	nextNS := nextAttemptAt.UTC().UnixNano()
	_, err := s.writer.ExecContext(ctx,
		`UPDATE deliveries
		 SET status = ?, next_attempt_at_ns = ?, last_status_code = ?, last_error = ?, updated_at_ns = ?
		 WHERE id = ?`,
		DeliveryStatusRetryWait, nextNS, statusCode, truncateErrorText(lastErr, MaxErrorBodyBytes), nowNS, id,
	)
	return err
}

func (s *Store) MarkDead(ctx context.Context, id int64, statusCode int, lastErr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}
	if s.beforeMarkHook != nil {
		if err := s.beforeMarkHook(DeliveryStatusDead, id); err != nil {
			return err
		}
	}
	nowNS := s.now().UTC().UnixNano()
	_, err := s.writer.ExecContext(ctx,
		`UPDATE deliveries
		 SET status = ?, next_attempt_at_ns = 0, last_status_code = ?, last_error = ?, updated_at_ns = ?
		 WHERE id = ?`,
		DeliveryStatusDead, statusCode, truncateErrorText(lastErr, MaxErrorBodyBytes), nowNS, id,
	)
	return err
}

func (s *Store) ReleaseClaimed(ctx context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}
	if s.beforeMarkHook != nil {
		if err := s.beforeMarkHook(DeliveryStatusPending, id); err != nil {
			return err
		}
	}
	nowNS := s.now().UTC().UnixNano()
	_, err := s.writer.ExecContext(ctx,
		`UPDATE deliveries
		 SET status = CASE WHEN attempts <= 1 THEN ? ELSE ? END,
		     attempts = CASE WHEN attempts > 0 THEN attempts - 1 ELSE 0 END,
		     updated_at_ns = ?
		 WHERE id = ? AND status = ?`,
		DeliveryStatusPending, DeliveryStatusRetryWait, nowNS, id, DeliveryStatusRunning,
	)
	return err
}

func (s *Store) RequeueDeliveries(ctx context.Context, req RequeueRequest) ([]int64, error) {
	if len(req.DeliveryIDs) == 0 && !req.Dead {
		return nil, fmt.Errorf("%w: specify delivery_ids or dead=true", ErrInvalidQuery)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return nil, ErrStoreClosed
	}

	nowNS := s.now().UTC().UnixNano()
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var (
		where []string
		args  []any
	)
	if req.ServerKey != "" {
		where = append(where, "server_key = ?")
		args = append(args, NormalizeServerKey(req.ServerKey))
	}
	if req.HookName != "" {
		where = append(where, "hook_name = ?")
		args = append(args, req.HookName)
	}
	if len(req.DeliveryIDs) > 0 {
		ids := slices.Clone(req.DeliveryIDs)
		slices.Sort(ids)
		ids = slices.Compact(ids)
		placeholders := strings.Repeat("?,", len(ids)-1) + "?"
		where = append(where, "id IN ("+placeholders+")")
		for _, id := range ids {
			args = append(args, id)
		}
		if req.Dead {
			where = append(where, "status = ?")
			args = append(args, DeliveryStatusDead)
		} else {
			where = append(where, "status IN (?, ?)")
			args = append(args, DeliveryStatusDead, DeliveryStatusRetryWait)
		}
	} else {
		where = append(where, "status = ?")
		args = append(args, DeliveryStatusDead)
	}

	selectQuery := "SELECT id FROM deliveries WHERE " + strings.Join(where, " AND ") + " ORDER BY id ASC"
	rows, err := tx.QueryContext(ctx, selectQuery, args...)
	if err != nil {
		return nil, err
	}
	var matched []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		matched = append(matched, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(matched) == 0 {
		return []int64{}, nil
	}

	const chunkSize = 500
	for start := 0; start < len(matched); start += chunkSize {
		end := min(start+chunkSize, len(matched))
		chunk := matched[start:end]
		placeholders := strings.Repeat("?,", len(chunk)-1) + "?"
		uargs := make([]any, 0, len(chunk)+2)
		uargs = append(uargs, DeliveryStatusPending, nowNS)
		for _, id := range chunk {
			uargs = append(uargs, id)
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE deliveries SET status = ?, attempts = 0, next_attempt_at_ns = 0, updated_at_ns = ? WHERE id IN ("+placeholders+")",
			uargs...,
		); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return matched, nil
}

func queryEarliestActiveDelivery(ctx context.Context, q sqlQueryRunner, serverKey, hookName string) (Delivery, bool, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, server_key, hook_name, mode, dedupe_key, event_id, seq, event_type, project_id,
		        payload, status, attempts, max_attempts, next_attempt_at_ns,
		        last_status_code, last_error, created_at_ns, updated_at_ns
		 FROM deliveries
		 WHERE server_key = ? AND hook_name = ? AND status IN (?, ?, ?)
		 ORDER BY seq ASC, id ASC
		 LIMIT 1`,
		serverKey, hookName, DeliveryStatusPending, DeliveryStatusRunning, DeliveryStatusRetryWait,
	)
	if err != nil {
		return Delivery{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return Delivery{}, false, rows.Err()
	}
	d, err := scanDelivery(rows)
	if err != nil {
		return Delivery{}, false, err
	}
	return d, true, rows.Err()
}

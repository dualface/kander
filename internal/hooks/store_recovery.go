package hooks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const projectRecoveryCursorsDDL = `
CREATE TABLE IF NOT EXISTS project_recovery_cursors (
	server_key    TEXT    NOT NULL,
	project_id    TEXT    NOT NULL,
	epoch         TEXT    NOT NULL,
	last_seq      INTEGER NOT NULL,
	updated_at_ns INTEGER NOT NULL,
	PRIMARY KEY (server_key, project_id)
);
`

type ProjectRecoveryCursor struct {
	ServerKey string
	ProjectID string
	Epoch     string
	LastSeq   uint64
	UpdatedAt time.Time
}

func inspectTableColumns(ctx context.Context, q sqlQueryRunner, table string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cols := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &defaultVal, &pk); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return cols, nil
}

func ensureHookRecoveryExtensions(ctx context.Context, db *sql.DB) error {
	cols, err := inspectTableColumns(ctx, db, "hook_cursors")
	if err != nil {
		return err
	}
	var hasRecoveryTable int
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'project_recovery_cursors')`).Scan(&hasRecoveryTable); err != nil {
		return err
	}
	if cols["initial_seq"] && hasRecoveryTable != 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if !cols["initial_seq"] {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE hook_cursors ADD COLUMN initial_seq INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE hook_cursors SET initial_seq = last_seq"); err != nil {
			return err
		}
	}
	if hasRecoveryTable == 0 {
		if _, err := tx.ExecContext(ctx, projectRecoveryCursorsDDL); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func queryCursorsWithInitialSeq(ctx context.Context, q sqlQueryRunner, serverKey string, hasInitialSeq bool) ([]Cursor, error) {
	selectCols := "server_key, hook_name, epoch, last_seq, 0, reset_count, last_reset_at, updated_at, updated_at_ns"
	if hasInitialSeq {
		selectCols = "server_key, hook_name, epoch, last_seq, initial_seq, reset_count, last_reset_at, updated_at, updated_at_ns"
	}
	var (
		rows *sql.Rows
		err  error
	)
	if strings.TrimSpace(serverKey) != "" {
		rows, err = q.QueryContext(ctx,
			"SELECT "+selectCols+" FROM hook_cursors WHERE server_key = ? ORDER BY server_key ASC, hook_name ASC",
			NormalizeServerKey(serverKey),
		)
	} else {
		rows, err = q.QueryContext(ctx,
			"SELECT "+selectCols+" FROM hook_cursors ORDER BY server_key ASC, hook_name ASC",
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Cursor
	for rows.Next() {
		var c Cursor
		var lastSeq, initialSeq, resetCount, updatedNS int64
		var lastResetStr, updatedStr string
		if err := rows.Scan(&c.ServerKey, &c.HookName, &c.Epoch, &lastSeq, &initialSeq, &resetCount, &lastResetStr, &updatedStr, &updatedNS); err != nil {
			return nil, err
		}
		c.LastSeq = uint64(max(lastSeq, 0))
		c.InitialSeq = uint64(max(initialSeq, 0))
		c.ResetCount = uint64(max(resetCount, 0))
		if lastResetStr != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, lastResetStr); err == nil {
				c.LastResetAt = parsed.UTC()
			}
		}
		if updatedNS > 0 {
			c.UpdatedAt = time.Unix(0, updatedNS).UTC()
		} else if updatedStr != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, updatedStr); err == nil {
				c.UpdatedAt = parsed.UTC()
			}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) EnsureProjectRecoveryCursor(ctx context.Context, serverKey, projectID, epoch string, seq uint64) error {
	serverKey = NormalizeServerKey(serverKey)
	if serverKey == "" || strings.TrimSpace(projectID) == "" || strings.TrimSpace(epoch) == "" {
		return fmt.Errorf("%w: server_key, project_id, and epoch are required", ErrInvalidQuery)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}

	nowNS := s.now().UTC().UnixNano()
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var existingEpoch string
	err = tx.QueryRowContext(ctx,
		`SELECT epoch FROM project_recovery_cursors WHERE server_key = ? AND project_id = ?`,
		serverKey, projectID,
	).Scan(&existingEpoch)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && existingEpoch == epoch {
		return tx.Commit()
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO project_recovery_cursors (server_key, project_id, epoch, last_seq, updated_at_ns)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (server_key, project_id) DO UPDATE SET
		   epoch = excluded.epoch,
		   last_seq = excluded.last_seq,
		   updated_at_ns = excluded.updated_at_ns`,
		serverKey, projectID, epoch, int64(seq), nowNS,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AdvanceProjectRecoveryCursor(ctx context.Context, serverKey, projectID, epoch string, seq uint64) error {
	serverKey = NormalizeServerKey(serverKey)
	if serverKey == "" || strings.TrimSpace(projectID) == "" || strings.TrimSpace(epoch) == "" {
		return fmt.Errorf("%w: server_key, project_id, and epoch are required", ErrInvalidQuery)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}

	nowNS := s.now().UTC().UnixNano()
	_, err := s.writer.ExecContext(ctx,
		`UPDATE project_recovery_cursors
		 SET last_seq = MAX(last_seq, ?),
		     updated_at_ns = ?
		 WHERE server_key = ? AND project_id = ? AND epoch = ?`,
		int64(seq), nowNS, serverKey, projectID, epoch,
	)
	return err
}

func (s *Store) DeleteProjectRecoveryCursor(ctx context.Context, serverKey, projectID string) error {
	serverKey = NormalizeServerKey(serverKey)
	if serverKey == "" || strings.TrimSpace(projectID) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}
	_, err := s.writer.ExecContext(ctx,
		`DELETE FROM project_recovery_cursors WHERE server_key = ? AND project_id = ?`,
		serverKey, projectID,
	)
	return err
}

func (s *Store) ClearProjectRecoveryCursors(ctx context.Context, serverKey string) error {
	serverKey = NormalizeServerKey(serverKey)
	if serverKey == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}
	_, err := s.writer.ExecContext(ctx,
		`DELETE FROM project_recovery_cursors WHERE server_key = ?`,
		serverKey,
	)
	return err
}

func (s *Store) ListProjectRecoveryCursors(ctx context.Context, serverKey string) (map[string]ProjectRecoveryCursor, error) {
	if s.closed.Load() {
		return nil, ErrStoreClosed
	}
	serverKey = NormalizeServerKey(serverKey)
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if s.closed.Load() {
			return nil, ErrStoreClosed
		}
		return nil, err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx,
		`SELECT server_key, project_id, epoch, last_seq, updated_at_ns
		 FROM project_recovery_cursors
		 WHERE server_key = ?
		 ORDER BY project_id ASC`,
		serverKey,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]ProjectRecoveryCursor)
	for rows.Next() {
		var rc ProjectRecoveryCursor
		var lastSeq, updatedNS int64
		if err := rows.Scan(&rc.ServerKey, &rc.ProjectID, &rc.Epoch, &lastSeq, &updatedNS); err != nil {
			return nil, err
		}
		rc.LastSeq = uint64(max(lastSeq, 0))
		if updatedNS > 0 {
			rc.UpdatedAt = time.Unix(0, updatedNS).UTC()
		}
		out[rc.ProjectID] = rc
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

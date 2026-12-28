package board

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
)

const RosterHeadPartIndex = -1

type StoredClaim struct {
	TaskID, ClientID, ExecutionID, Owner, Status, ExpiresAt, RenewedAt, StartOrderID, UpdatedAt string
	Generation                                                                                  uint64
	Payload                                                                                     []byte
}

type StoredGroupClaim struct {
	GroupID, ClientID, ExecutionID, Owner, Status, ExpiresAt, RenewedAt, UpdatedAt string
	Generation                                                                     uint64
	Payload                                                                        []byte
}

type StoredStartOrder struct {
	OrderID, TaskID, TargetClientID, Status, ExpiresAt, UpdatedAt string
	Payload                                                       []byte
}

type StoredReceipt struct {
	ReceiptKey, IdempotencyKey, Operation, Digest, Status, CreatedAt string
	IsLive                                                           bool
	HTTPStatus                                                       int
	Body, Payload                                                    []byte
}

type StoredRosterPart struct {
	Kind, SubjectKey, CreatedAt string
	PartIndex                   int
	Payload                     []byte
}

type RosterQuotaUsage struct {
	SubjectParts, ProjectDirs, ReplacedBytes, ProjectBytes int64
	TargetExists, PartExists                               bool
}

type RosterQuotaDecision struct {
	PartsInBound, DirsInBound, BytesInBound, Allowed bool
	Usage                                            RosterQuotaUsage
}

type StoredPolicy struct {
	Epoch, ValuesJSON, UpdatedAt, UpdatedBy string
	Revision                                uint64
}

type StoredPolicyAudit struct {
	Seq                                    int64
	Attempt, Epoch, VoidAttempt, CreatedAt string
	Revision                               uint64
	Payload                                []byte
}

type StoredBindingAudit struct {
	Seq                             int64
	Attempt, VoidAttempt, CreatedAt string
	Revision                        uint64
	Payload                         []byte
}

type StoredRenameAudit struct {
	Seq                             int64
	Attempt, VoidAttempt, CreatedAt string
	Revision                        uint64
	Payload                         []byte
}

type StoredImportRecord struct {
	Snapshot, ImportedAt string
	Payload              []byte
}

type StoredOutboxEntry struct {
	Seq             int64
	OpID, CreatedAt string
	Payload         []byte
}

type StoredPendingControlEvent struct {
	Seq                 int64
	EventKey, CreatedAt string
	Payload             []byte
}

type rowScanner interface {
	Scan(dest ...any) error
}

func queryOne[T any](r *ReadTx, scan func(rowScanner) (T, error), query string, args ...any) (T, bool, error) {
	var zero T
	item, err := scan(r.q.QueryRowContext(r.ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return zero, false, nil
	}
	if err != nil {
		return zero, false, err
	}
	return item, true, nil
}

func queryRows[T any](r *ReadTx, scan func(rowScanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := r.q.QueryContext(r.ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (tx *Tx) execDeleted(query string, args ...any) (bool, error) {
	res, err := tx.exec.ExecContext(tx.ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (tx *Tx) execInsertID(query string, args ...any) (int64, error) {
	res, err := tx.exec.ExecContext(tx.ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (tx *Tx) timestampOrNow(ts string) string {
	if ts != "" {
		return ts
	}
	return tx.nowText()
}

func scanClaim(s rowScanner) (StoredClaim, error) {
	var out StoredClaim
	var genText string
	err := s.Scan(&out.TaskID, &out.ClientID, &out.ExecutionID, &out.Owner, &genText, &out.Status, &out.ExpiresAt, &out.RenewedAt, &out.StartOrderID, &out.Payload, &out.UpdatedAt)
	if err == nil {
		out.Generation, err = parseUint64(genText)
	}
	return out, err
}

type StoredClaimWithState struct {
	Claim     StoredClaim
	TaskState string
}

func scanClaimWithState(s rowScanner) (StoredClaimWithState, error) {
	var out StoredClaimWithState
	var genText string
	err := s.Scan(&out.Claim.TaskID, &out.Claim.ClientID, &out.Claim.ExecutionID, &out.Claim.Owner, &genText, &out.Claim.Status, &out.Claim.ExpiresAt, &out.Claim.RenewedAt, &out.Claim.StartOrderID, &out.Claim.Payload, &out.Claim.UpdatedAt, &out.TaskState)
	if err == nil {
		out.Claim.Generation, err = parseUint64(genText)
	}
	return out, err
}

func (r *ReadTx) GetClaim(taskID string) (StoredClaim, bool, error) {
	return queryOne(r, scanClaim, `SELECT task_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, start_order_id, payload, updated_at FROM claims WHERE task_id = ?`, taskID)
}

func (r *ReadTx) ListClaims() ([]StoredClaim, error) {
	return queryRows(r, scanClaim, `SELECT task_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, start_order_id, payload, updated_at FROM claims ORDER BY task_id`)
}

func (r *ReadTx) ListActiveClaims() ([]StoredClaim, error) {
	return queryRows(r, scanClaim, `SELECT task_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, start_order_id, payload, updated_at FROM claims WHERE status = 'active' ORDER BY task_id`)
}

func (r *ReadTx) ListClaimsWithStateForReconcile() ([]StoredClaimWithState, error) {
	return queryRows(r, scanClaimWithState, `SELECT c.task_id, c.client_id, c.execution_id, c.owner, c.generation, c.status, c.expires_at, c.renewed_at, c.start_order_id, c.payload, c.updated_at, t.state FROM claims c INNER JOIN tasks t ON t.task_id = c.task_id WHERE c.status NOT IN ('released', 'lost') ORDER BY c.task_id`)
}

func (tx *Tx) PutClaim(c StoredClaim) error {
	_, err := tx.exec.ExecContext(tx.ctx,
		`INSERT INTO claims (task_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, start_order_id, payload, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(task_id) DO UPDATE SET client_id = excluded.client_id, execution_id = excluded.execution_id, owner = excluded.owner, generation = excluded.generation, status = excluded.status, expires_at = excluded.expires_at, renewed_at = excluded.renewed_at, start_order_id = excluded.start_order_id, payload = excluded.payload, updated_at = excluded.updated_at`,
		c.TaskID, c.ClientID, c.ExecutionID, c.Owner, formatUint64(c.Generation), c.Status, c.ExpiresAt, c.RenewedAt, c.StartOrderID, c.Payload, tx.timestampOrNow(c.UpdatedAt))
	return err
}

func scanGroupClaim(s rowScanner) (StoredGroupClaim, error) {
	var out StoredGroupClaim
	var genText string
	err := s.Scan(&out.GroupID, &out.ClientID, &out.ExecutionID, &out.Owner, &genText, &out.Status, &out.ExpiresAt, &out.RenewedAt, &out.Payload, &out.UpdatedAt)
	if err == nil {
		out.Generation, err = parseUint64(genText)
	}
	return out, err
}

func (r *ReadTx) GetGroupClaim(groupID string) (StoredGroupClaim, bool, error) {
	return queryOne(r, scanGroupClaim, `SELECT group_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, payload, updated_at FROM group_claims WHERE group_id = ?`, groupID)
}

func (r *ReadTx) ListGroupClaims() ([]StoredGroupClaim, error) {
	return queryRows(r, scanGroupClaim, `SELECT group_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, payload, updated_at FROM group_claims ORDER BY group_id`)
}

func (tx *Tx) PutGroupClaim(c StoredGroupClaim) error {
	_, err := tx.exec.ExecContext(tx.ctx,
		`INSERT INTO group_claims (group_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, payload, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(group_id) DO UPDATE SET client_id = excluded.client_id, execution_id = excluded.execution_id, owner = excluded.owner, generation = excluded.generation, status = excluded.status, expires_at = excluded.expires_at, renewed_at = excluded.renewed_at, payload = excluded.payload, updated_at = excluded.updated_at`,
		c.GroupID, c.ClientID, c.ExecutionID, c.Owner, formatUint64(c.Generation), c.Status, c.ExpiresAt, c.RenewedAt, c.Payload, tx.timestampOrNow(c.UpdatedAt))
	return err
}

func scanStartOrder(s rowScanner) (StoredStartOrder, error) {
	var out StoredStartOrder
	err := s.Scan(&out.OrderID, &out.TaskID, &out.TargetClientID, &out.Status, &out.ExpiresAt, &out.Payload, &out.UpdatedAt)
	return out, err
}

func (r *ReadTx) GetStartOrder(orderID string) (StoredStartOrder, bool, error) {
	return queryOne(r, scanStartOrder, `SELECT order_id, task_id, target_client_id, status, expires_at, payload, updated_at FROM start_orders WHERE order_id = ?`, orderID)
}

func (r *ReadTx) ListStartOrders(statusFilter, targetClientID string) ([]StoredStartOrder, error) {
	var conds []string
	var args []any
	if statusFilter != "" {
		conds = append(conds, "status = ?")
		args = append(args, statusFilter)
	}
	if targetClientID != "" {
		conds = append(conds, "target_client_id = ?")
		args = append(args, targetClientID)
	}
	q := `SELECT order_id, task_id, target_client_id, status, expires_at, payload, updated_at FROM start_orders`
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	return queryRows(r, scanStartOrder, q+" ORDER BY order_id", args...)
}

func (tx *Tx) PutStartOrder(o StoredStartOrder) error {
	_, err := tx.exec.ExecContext(tx.ctx,
		`INSERT INTO start_orders (order_id, task_id, target_client_id, status, expires_at, payload, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(order_id) DO UPDATE SET task_id = excluded.task_id, target_client_id = excluded.target_client_id, status = excluded.status, expires_at = excluded.expires_at, payload = excluded.payload, updated_at = excluded.updated_at`,
		o.OrderID, o.TaskID, o.TargetClientID, o.Status, o.ExpiresAt, o.Payload, tx.timestampOrNow(o.UpdatedAt))
	return err
}

func scanReceipt(s rowScanner) (StoredReceipt, error) {
	var out StoredReceipt
	var liveInt int
	err := s.Scan(&out.ReceiptKey, &out.IdempotencyKey, &out.Operation, &out.Digest, &out.Status, &liveInt, &out.HTTPStatus, &out.Body, &out.Payload, &out.CreatedAt)
	out.IsLive = liveInt != 0
	return out, err
}

func (r *ReadTx) GetReceipt(receiptKey string) (StoredReceipt, bool, error) {
	return queryOne(r, scanReceipt, `SELECT receipt_key, idempotency_key, operation, digest, status, is_live, http_status, body, payload, created_at FROM receipts WHERE receipt_key = ?`, receiptKey)
}

func (r *ReadTx) ListReceipts() ([]StoredReceipt, error) {
	return queryRows(r, scanReceipt, `SELECT receipt_key, idempotency_key, operation, digest, status, is_live, http_status, body, payload, created_at FROM receipts ORDER BY receipt_key`)
}

func (tx *Tx) PutReceipt(rec StoredReceipt) error {
	liveInt := 0
	if rec.IsLive {
		liveInt = 1
	}
	body, payload := rec.Body, rec.Payload
	if body == nil {
		body = []byte{}
	}
	if payload == nil {
		payload = []byte{}
	}
	_, err := tx.exec.ExecContext(tx.ctx,
		`INSERT INTO receipts (receipt_key, idempotency_key, operation, digest, status, is_live, http_status, body, payload, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(receipt_key) DO UPDATE SET idempotency_key = excluded.idempotency_key, operation = excluded.operation, digest = excluded.digest, status = excluded.status, is_live = excluded.is_live, http_status = excluded.http_status, body = excluded.body, payload = excluded.payload, created_at = excluded.created_at`,
		rec.ReceiptKey, rec.IdempotencyKey, rec.Operation, rec.Digest, rec.Status, liveInt, rec.HTTPStatus, body, payload, tx.timestampOrNow(rec.CreatedAt))
	return err
}

func (tx *Tx) DeleteReceipt(receiptKey string) (bool, error) {
	return tx.execDeleted(`DELETE FROM receipts WHERE receipt_key = ?`, receiptKey)
}

func scanRosterPart(s rowScanner) (StoredRosterPart, error) {
	var out StoredRosterPart
	err := s.Scan(&out.Kind, &out.SubjectKey, &out.PartIndex, &out.Payload, &out.CreatedAt)
	return out, err
}

func (r *ReadTx) GetRosterPart(kind, subjectKey string, partIndex int) (StoredRosterPart, bool, error) {
	return queryOne(r, scanRosterPart, `SELECT kind, subject_key, part_index, payload, created_at FROM roster_parts WHERE kind = ? AND subject_key = ? AND part_index = ?`, kind, subjectKey, partIndex)
}

func (r *ReadTx) ListRosterParts(kind, subjectKey string) ([]StoredRosterPart, error) {
	return queryRows(r, scanRosterPart, `SELECT kind, subject_key, part_index, payload, created_at FROM roster_parts WHERE kind = ? AND subject_key = ? ORDER BY part_index`, kind, subjectKey)
}

func (r *ReadTx) ListAllRosterParts() ([]StoredRosterPart, error) {
	return queryRows(r, scanRosterPart, `SELECT kind, subject_key, part_index, payload, created_at FROM roster_parts ORDER BY kind, subject_key, part_index`)
}

func (tx *Tx) PutRosterPart(kind, subjectKey string, partIndex int, payload []byte) error {
	if kind == "" || subjectKey == "" || partIndex < RosterHeadPartIndex {
		return kanbanError("board.transaction_invalid", "roster part")
	}
	_, err := tx.exec.ExecContext(tx.ctx,
		`INSERT INTO roster_parts (kind, subject_key, part_index, payload, created_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT(kind, subject_key, part_index) DO UPDATE SET payload = excluded.payload, created_at = excluded.created_at`,
		kind, subjectKey, partIndex, payload, tx.nowText())
	return err
}

func (tx *Tx) DeleteRosterSubject(kind, subjectKey string) (int64, error) {
	res, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM roster_parts WHERE kind = ? AND subject_key = ?`, kind, subjectKey)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (r *ReadTx) RosterQuotaUsage(kind, subjectKey string) (RosterQuotaUsage, error) {
	return r.RosterWriteQuotaUsage(kind, subjectKey, RosterHeadPartIndex-1)
}

func (r *ReadTx) RosterWriteQuotaUsage(kind, subjectKey string, partIndex int) (RosterQuotaUsage, error) {
	var out RosterQuotaUsage
	if err := r.q.QueryRowContext(r.ctx, `SELECT COUNT(*) FROM roster_parts WHERE kind = ? AND subject_key = ? AND part_index >= 0`, kind, subjectKey).Scan(&out.SubjectParts); err != nil {
		return RosterQuotaUsage{}, err
	}
	var targetRows int
	if err := r.q.QueryRowContext(r.ctx, `SELECT EXISTS(SELECT 1 FROM roster_parts WHERE kind = ? AND subject_key = ?)`, kind, subjectKey).Scan(&targetRows); err != nil {
		return RosterQuotaUsage{}, err
	}
	out.TargetExists = targetRows != 0
	if partIndex >= RosterHeadPartIndex {
		var replacedBytes int64
		err := r.q.QueryRowContext(r.ctx, `SELECT LENGTH(payload) FROM roster_parts WHERE kind = ? AND subject_key = ? AND part_index = ?`, kind, subjectKey, partIndex).Scan(&replacedBytes)
		if err == nil {
			out.PartExists, out.ReplacedBytes = true, replacedBytes
		} else if !errors.Is(err, sql.ErrNoRows) {
			return RosterQuotaUsage{}, err
		}
	}
	if err := r.q.QueryRowContext(r.ctx, `SELECT COUNT(DISTINCT kind || ':' || subject_key), COALESCE(SUM(LENGTH(payload)), 0) FROM roster_parts`).Scan(&out.ProjectDirs, &out.ProjectBytes); err != nil {
		return RosterQuotaUsage{}, err
	}
	return out, nil
}

func (r *ReadTx) CheckRosterWriteQuota(kind, subjectKey string, partIndex int, declaredCount uint64, addedBytes int64, maxParts uint64, maxDirs int, maxBytes int64) (RosterQuotaDecision, error) {
	usage, err := r.RosterWriteQuotaUsage(kind, subjectKey, partIndex)
	if err != nil {
		return RosterQuotaDecision{}, err
	}
	nextParts := uint64(max(int64(0), usage.SubjectParts))
	if partIndex >= 0 && !usage.PartExists {
		nextParts++
	}
	nextDirs := usage.ProjectDirs
	if !usage.TargetExists {
		nextDirs++
	}
	baseBytes := max(int64(0), usage.ProjectBytes-usage.ReplacedBytes)
	partsInBound := max(nextParts, declaredCount) <= maxParts
	dirsInBound := maxDirs >= 0 && nextDirs <= int64(maxDirs)
	bytesInBound := maxBytes >= 0 && addedBytes >= 0 && addedBytes <= maxBytes && baseBytes <= maxBytes-addedBytes
	_, allowed := rosterassembly.Step(rosterassembly.State{}, rosterassembly.Quota{PartsInBound: partsInBound, DirsInBound: dirsInBound, BytesInBound: bytesInBound}, rosterassembly.Params{})
	return RosterQuotaDecision{PartsInBound: partsInBound, DirsInBound: dirsInBound, BytesInBound: bytesInBound, Allowed: allowed, Usage: usage}, nil
}

func (r *ReadTx) GetPolicy() (StoredPolicy, bool, error) {
	return queryOne(r, func(s rowScanner) (StoredPolicy, error) {
		var out StoredPolicy
		var revText string
		err := s.Scan(&out.Epoch, &revText, &out.ValuesJSON, &out.UpdatedAt, &out.UpdatedBy)
		if err == nil {
			out.Revision, err = parseUint64(revText)
		}
		return out, err
	}, `SELECT epoch, revision, values_json, updated_at, updated_by FROM project_policy WHERE id = 1`)
}

func (tx *Tx) PutPolicy(p StoredPolicy) error {
	_, err := tx.exec.ExecContext(tx.ctx,
		`INSERT INTO project_policy (id, epoch, revision, values_json, updated_at, updated_by) VALUES (1, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET epoch = excluded.epoch, revision = excluded.revision, values_json = excluded.values_json, updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		p.Epoch, formatUint64(p.Revision), p.ValuesJSON, p.UpdatedAt, p.UpdatedBy)
	return err
}

func (tx *Tx) AppendPolicyAudit(rec StoredPolicyAudit) (int64, error) {
	return tx.execInsertID(`INSERT INTO project_policy_audit (attempt, epoch, revision, void_attempt, payload, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		rec.Attempt, rec.Epoch, formatUint64(rec.Revision), rec.VoidAttempt, rec.Payload, tx.timestampOrNow(rec.CreatedAt))
}

func (r *ReadTx) ListPolicyAudit() ([]StoredPolicyAudit, error) {
	return queryRows(r, func(s rowScanner) (StoredPolicyAudit, error) {
		var item StoredPolicyAudit
		var revText string
		err := s.Scan(&item.Seq, &item.Attempt, &item.Epoch, &revText, &item.VoidAttempt, &item.Payload, &item.CreatedAt)
		if err == nil {
			item.Revision, err = parseUint64(revText)
		}
		return item, err
	}, `SELECT seq, attempt, epoch, revision, void_attempt, payload, created_at FROM project_policy_audit ORDER BY seq`)
}

func (tx *Tx) AppendBindingAudit(rec StoredBindingAudit) (int64, error) {
	return tx.execInsertID(`INSERT INTO binding_audit (attempt, revision, void_attempt, payload, created_at) VALUES (?, ?, ?, ?, ?)`,
		rec.Attempt, formatUint64(rec.Revision), rec.VoidAttempt, rec.Payload, tx.timestampOrNow(rec.CreatedAt))
}

func (r *ReadTx) ListBindingAudit() ([]StoredBindingAudit, error) {
	return queryRows(r, func(s rowScanner) (StoredBindingAudit, error) {
		var item StoredBindingAudit
		var revText string
		err := s.Scan(&item.Seq, &item.Attempt, &revText, &item.VoidAttempt, &item.Payload, &item.CreatedAt)
		if err == nil {
			item.Revision, err = parseUint64(revText)
		}
		return item, err
	}, `SELECT seq, attempt, revision, void_attempt, payload, created_at FROM binding_audit ORDER BY seq`)
}

func (tx *Tx) AppendRenameAudit(rec StoredRenameAudit) (int64, error) {
	return tx.execInsertID(`INSERT INTO rename_audit (attempt, revision, void_attempt, payload, created_at) VALUES (?, ?, ?, ?, ?)`,
		rec.Attempt, formatUint64(rec.Revision), rec.VoidAttempt, rec.Payload, tx.timestampOrNow(rec.CreatedAt))
}

func (r *ReadTx) ListRenameAudit() ([]StoredRenameAudit, error) {
	rows, err := queryRows(r, func(s rowScanner) (StoredRenameAudit, error) {
		var item StoredRenameAudit
		var revText string
		err := s.Scan(&item.Seq, &item.Attempt, &revText, &item.VoidAttempt, &item.Payload, &item.CreatedAt)
		if err == nil {
			item.Revision, err = parseUint64(revText)
		}
		return item, err
	}, `SELECT seq, attempt, revision, void_attempt, payload, created_at FROM rename_audit ORDER BY seq`)
	if err != nil && isMissingTableErr(err, "rename_audit") {
		return nil, nil
	}
	return rows, err
}

func isMissingTableErr(err error, table string) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table: "+strings.ToLower(table))
}

func scanImportRecord(s rowScanner) (StoredImportRecord, error) {
	var out StoredImportRecord
	err := s.Scan(&out.Snapshot, &out.Payload, &out.ImportedAt)
	return out, err
}

func (r *ReadTx) GetImportRecord(snapshot string) (StoredImportRecord, bool, error) {
	return queryOne(r, scanImportRecord, `SELECT snapshot, payload, imported_at FROM import_records WHERE snapshot = ?`, snapshot)
}

func (tx *Tx) PutImportRecord(rec StoredImportRecord) error {
	_, err := tx.exec.ExecContext(tx.ctx,
		`INSERT INTO import_records (snapshot, payload, imported_at) VALUES (?, ?, ?) ON CONFLICT(snapshot) DO UPDATE SET payload = excluded.payload, imported_at = excluded.imported_at`,
		rec.Snapshot, rec.Payload, tx.timestampOrNow(rec.ImportedAt))
	return err
}

func (r *ReadTx) ListImportRecords() ([]StoredImportRecord, error) {
	return queryRows(r, scanImportRecord, `SELECT snapshot, payload, imported_at FROM import_records ORDER BY imported_at, snapshot`)
}

func (tx *Tx) EnqueueOutbox(opID string, payload []byte) (int64, error) {
	if opID == "" {
		opID = tx.opID
	}
	return tx.execInsertID(`INSERT INTO event_outbox (op_id, payload, created_at) VALUES (?, ?, ?)`, opID, payload, tx.nowText())
}

func (r *ReadTx) ListOutbox(limit int) ([]StoredOutboxEntry, error) {
	q := `SELECT seq, op_id, payload, created_at FROM event_outbox ORDER BY seq`
	var args []any
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	return queryRows(r, func(s rowScanner) (StoredOutboxEntry, error) {
		var item StoredOutboxEntry
		err := s.Scan(&item.Seq, &item.OpID, &item.Payload, &item.CreatedAt)
		return item, err
	}, q, args...)
}

func (tx *Tx) DeleteOutbox(seqs []int64) error {
	for _, seq := range seqs {
		if _, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM event_outbox WHERE seq = ?`, seq); err != nil {
			return err
		}
	}
	return nil
}

func (tx *Tx) PutPendingControlEvent(eventKey string, payload []byte) (int64, error) {
	return tx.execInsertID(
		`INSERT INTO pending_control_events (event_key, payload, created_at) VALUES (?, ?, ?) ON CONFLICT(event_key) DO UPDATE SET payload = excluded.payload, created_at = excluded.created_at`,
		eventKey, payload, tx.nowText())
}

func (r *ReadTx) ListPendingControlEvents() ([]StoredPendingControlEvent, error) {
	return queryRows(r, func(s rowScanner) (StoredPendingControlEvent, error) {
		var item StoredPendingControlEvent
		err := s.Scan(&item.Seq, &item.EventKey, &item.Payload, &item.CreatedAt)
		return item, err
	}, `SELECT seq, event_key, payload, created_at FROM pending_control_events ORDER BY seq`)
}

func (tx *Tx) DeletePendingControlEvent(eventKey string) (bool, error) {
	return tx.execDeleted(`DELETE FROM pending_control_events WHERE event_key = ?`, eventKey)
}

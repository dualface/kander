package board

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
)

const RosterHeadPartIndex = -1

type StoredClaim struct {
	TaskID       string
	ClientID     string
	ExecutionID  string
	Owner        string
	Generation   uint64
	Status       string
	ExpiresAt    string
	RenewedAt    string
	StartOrderID string
	Payload      []byte
	UpdatedAt    string
}

type StoredGroupClaim struct {
	GroupID     string
	ClientID    string
	ExecutionID string
	Owner       string
	Generation  uint64
	Status      string
	ExpiresAt   string
	RenewedAt   string
	Payload     []byte
	UpdatedAt   string
}

type StoredStartOrder struct {
	OrderID        string
	TaskID         string
	TargetClientID string
	Status         string
	ExpiresAt      string
	Payload        []byte
	UpdatedAt      string
}

type StoredReceipt struct {
	ReceiptKey     string
	IdempotencyKey string
	Operation      string
	Digest         string
	Status         string
	IsLive         bool
	HTTPStatus     int
	Body           []byte
	Payload        []byte
	CreatedAt      string
}

type StoredRosterPart struct {
	Kind       string
	SubjectKey string
	PartIndex  int
	Payload    []byte
	CreatedAt  string
}

type RosterQuotaUsage struct {
	SubjectParts  int64
	ProjectDirs   int64
	TargetExists  bool
	PartExists    bool
	ReplacedBytes int64
	ProjectBytes  int64
}

type RosterQuotaDecision struct {
	PartsInBound bool
	DirsInBound  bool
	BytesInBound bool
	Allowed      bool
	Usage        RosterQuotaUsage
}

type RosterQuotaCounts struct {
	Parts        int64
	Dirs         int64
	Bytes        int64
	ProjectDirs  int64
	ProjectBytes int64
}

type StoredPolicy struct {
	Epoch      string
	Revision   uint64
	ValuesJSON string
	UpdatedAt  string
	UpdatedBy  string
}

type StoredPolicyAudit struct {
	Seq         int64
	Attempt     string
	Epoch       string
	Revision    uint64
	VoidAttempt string
	Payload     []byte
	CreatedAt   string
}

type StoredBindingAudit struct {
	Seq         int64
	Attempt     string
	Revision    uint64
	VoidAttempt string
	Payload     []byte
	CreatedAt   string
}

type StoredImportRecord struct {
	Snapshot   string
	Payload    []byte
	ImportedAt string
}

type StoredOutboxEntry struct {
	Seq       int64
	OpID      string
	Payload   []byte
	CreatedAt string
}

type StoredPendingControlEvent struct {
	Seq       int64
	EventKey  string
	Payload   []byte
	CreatedAt string
}

func (r *ReadTx) GetClaim(taskID string) (StoredClaim, bool, error) {
	var out StoredClaim
	var genText string
	err := r.q.QueryRowContext(
		r.ctx,
		`SELECT task_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, start_order_id, payload, updated_at
		 FROM claims WHERE task_id = ?`,
		taskID,
	).Scan(&out.TaskID, &out.ClientID, &out.ExecutionID, &out.Owner, &genText, &out.Status, &out.ExpiresAt, &out.RenewedAt, &out.StartOrderID, &out.Payload, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredClaim{}, false, nil
	}
	if err != nil {
		return StoredClaim{}, false, err
	}
	gen, err := parseUint64(genText)
	if err != nil {
		return StoredClaim{}, false, err
	}
	out.Generation = gen
	return out, true, nil
}

func (r *ReadTx) ListClaims() ([]StoredClaim, error) {
	rows, err := r.q.QueryContext(
		r.ctx,
		`SELECT task_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, start_order_id, payload, updated_at
		 FROM claims ORDER BY task_id`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredClaim
	for rows.Next() {
		var item StoredClaim
		var genText string
		if err := rows.Scan(&item.TaskID, &item.ClientID, &item.ExecutionID, &item.Owner, &genText, &item.Status, &item.ExpiresAt, &item.RenewedAt, &item.StartOrderID, &item.Payload, &item.UpdatedAt); err != nil {
			return nil, err
		}
		gen, err := parseUint64(genText)
		if err != nil {
			return nil, err
		}
		item.Generation = gen
		out = append(out, item)
	}
	return out, rows.Err()
}

func (tx *Tx) PutClaim(c StoredClaim) error {
	updatedAt := c.UpdatedAt
	if updatedAt == "" {
		updatedAt = tx.nowText()
	}
	_, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO claims (task_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, start_order_id, payload, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(task_id) DO UPDATE SET
			client_id = excluded.client_id,
			execution_id = excluded.execution_id,
			owner = excluded.owner,
			generation = excluded.generation,
			status = excluded.status,
			expires_at = excluded.expires_at,
			renewed_at = excluded.renewed_at,
			start_order_id = excluded.start_order_id,
			payload = excluded.payload,
			updated_at = excluded.updated_at`,
		c.TaskID, c.ClientID, c.ExecutionID, c.Owner, formatUint64(c.Generation), c.Status, c.ExpiresAt, c.RenewedAt, c.StartOrderID, c.Payload, updatedAt,
	)
	return err
}

func (tx *Tx) DeleteClaim(taskID string) (bool, error) {
	res, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM claims WHERE task_id = ?`, taskID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *ReadTx) GetGroupClaim(groupID string) (StoredGroupClaim, bool, error) {
	var out StoredGroupClaim
	var genText string
	err := r.q.QueryRowContext(
		r.ctx,
		`SELECT group_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, payload, updated_at
		 FROM group_claims WHERE group_id = ?`,
		groupID,
	).Scan(&out.GroupID, &out.ClientID, &out.ExecutionID, &out.Owner, &genText, &out.Status, &out.ExpiresAt, &out.RenewedAt, &out.Payload, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredGroupClaim{}, false, nil
	}
	if err != nil {
		return StoredGroupClaim{}, false, err
	}
	gen, err := parseUint64(genText)
	if err != nil {
		return StoredGroupClaim{}, false, err
	}
	out.Generation = gen
	return out, true, nil
}

func (r *ReadTx) ListGroupClaims() ([]StoredGroupClaim, error) {
	rows, err := r.q.QueryContext(
		r.ctx,
		`SELECT group_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, payload, updated_at
		 FROM group_claims ORDER BY group_id`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredGroupClaim
	for rows.Next() {
		var item StoredGroupClaim
		var genText string
		if err := rows.Scan(&item.GroupID, &item.ClientID, &item.ExecutionID, &item.Owner, &genText, &item.Status, &item.ExpiresAt, &item.RenewedAt, &item.Payload, &item.UpdatedAt); err != nil {
			return nil, err
		}
		gen, err := parseUint64(genText)
		if err != nil {
			return nil, err
		}
		item.Generation = gen
		out = append(out, item)
	}
	return out, rows.Err()
}

func (tx *Tx) PutGroupClaim(c StoredGroupClaim) error {
	updatedAt := c.UpdatedAt
	if updatedAt == "" {
		updatedAt = tx.nowText()
	}
	_, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO group_claims (group_id, client_id, execution_id, owner, generation, status, expires_at, renewed_at, payload, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(group_id) DO UPDATE SET
			client_id = excluded.client_id,
			execution_id = excluded.execution_id,
			owner = excluded.owner,
			generation = excluded.generation,
			status = excluded.status,
			expires_at = excluded.expires_at,
			renewed_at = excluded.renewed_at,
			payload = excluded.payload,
			updated_at = excluded.updated_at`,
		c.GroupID, c.ClientID, c.ExecutionID, c.Owner, formatUint64(c.Generation), c.Status, c.ExpiresAt, c.RenewedAt, c.Payload, updatedAt,
	)
	return err
}

func (tx *Tx) DeleteGroupClaim(groupID string) (bool, error) {
	res, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM group_claims WHERE group_id = ?`, groupID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *ReadTx) GetStartOrder(orderID string) (StoredStartOrder, bool, error) {
	var out StoredStartOrder
	err := r.q.QueryRowContext(
		r.ctx,
		`SELECT order_id, task_id, target_client_id, status, expires_at, payload, updated_at
		 FROM start_orders WHERE order_id = ?`,
		orderID,
	).Scan(&out.OrderID, &out.TaskID, &out.TargetClientID, &out.Status, &out.ExpiresAt, &out.Payload, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredStartOrder{}, false, nil
	}
	if err != nil {
		return StoredStartOrder{}, false, err
	}
	return out, true, nil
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
	q += " ORDER BY order_id"
	rows, err := r.q.QueryContext(r.ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredStartOrder
	for rows.Next() {
		var item StoredStartOrder
		if err := rows.Scan(&item.OrderID, &item.TaskID, &item.TargetClientID, &item.Status, &item.ExpiresAt, &item.Payload, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (tx *Tx) PutStartOrder(o StoredStartOrder) error {
	updatedAt := o.UpdatedAt
	if updatedAt == "" {
		updatedAt = tx.nowText()
	}
	_, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO start_orders (order_id, task_id, target_client_id, status, expires_at, payload, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(order_id) DO UPDATE SET
			task_id = excluded.task_id,
			target_client_id = excluded.target_client_id,
			status = excluded.status,
			expires_at = excluded.expires_at,
			payload = excluded.payload,
			updated_at = excluded.updated_at`,
		o.OrderID, o.TaskID, o.TargetClientID, o.Status, o.ExpiresAt, o.Payload, updatedAt,
	)
	return err
}

func (tx *Tx) DeleteStartOrder(orderID string) (bool, error) {
	res, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM start_orders WHERE order_id = ?`, orderID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *ReadTx) GetReceipt(receiptKey string) (StoredReceipt, bool, error) {
	var out StoredReceipt
	var liveInt int
	err := r.q.QueryRowContext(
		r.ctx,
		`SELECT receipt_key, idempotency_key, operation, digest, status, is_live, http_status, body, payload, created_at
		 FROM receipts WHERE receipt_key = ?`,
		receiptKey,
	).Scan(&out.ReceiptKey, &out.IdempotencyKey, &out.Operation, &out.Digest, &out.Status, &liveInt, &out.HTTPStatus, &out.Body, &out.Payload, &out.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredReceipt{}, false, nil
	}
	if err != nil {
		return StoredReceipt{}, false, err
	}
	out.IsLive = liveInt != 0
	return out, true, nil
}

func (r *ReadTx) ListReceipts() ([]StoredReceipt, error) {
	rows, err := r.q.QueryContext(
		r.ctx,
		`SELECT receipt_key, idempotency_key, operation, digest, status, is_live, http_status, body, payload, created_at
		 FROM receipts ORDER BY receipt_key`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredReceipt
	for rows.Next() {
		var item StoredReceipt
		var liveInt int
		if err := rows.Scan(&item.ReceiptKey, &item.IdempotencyKey, &item.Operation, &item.Digest, &item.Status, &liveInt, &item.HTTPStatus, &item.Body, &item.Payload, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.IsLive = liveInt != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

func (tx *Tx) PutReceipt(rec StoredReceipt) error {
	createdAt := rec.CreatedAt
	if createdAt == "" {
		createdAt = tx.nowText()
	}
	liveInt := 0
	if rec.IsLive {
		liveInt = 1
	}
	body := rec.Body
	if body == nil {
		body = []byte{}
	}
	payload := rec.Payload
	if payload == nil {
		payload = []byte{}
	}
	_, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO receipts (receipt_key, idempotency_key, operation, digest, status, is_live, http_status, body, payload, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(receipt_key) DO UPDATE SET
			idempotency_key = excluded.idempotency_key,
			operation = excluded.operation,
			digest = excluded.digest,
			status = excluded.status,
			is_live = excluded.is_live,
			http_status = excluded.http_status,
			body = excluded.body,
			payload = excluded.payload,
			created_at = excluded.created_at`,
		rec.ReceiptKey, rec.IdempotencyKey, rec.Operation, rec.Digest, rec.Status, liveInt, rec.HTTPStatus, body, payload, createdAt,
	)
	return err
}

func (tx *Tx) DeleteReceipt(receiptKey string) (bool, error) {
	res, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM receipts WHERE receipt_key = ?`, receiptKey)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (tx *Tx) PruneReceipts(before time.Time, status string, liveOnly *bool) (int64, error) {
	conds := []string{"created_at < ?"}
	args := []any{before.UTC().Format(time.RFC3339Nano)}
	if status != "" {
		conds = append(conds, "status = ?")
		args = append(args, status)
	}
	if liveOnly != nil {
		if *liveOnly {
			conds = append(conds, "is_live = 1")
		} else {
			conds = append(conds, "is_live = 0")
		}
	}
	res, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM receipts WHERE `+strings.Join(conds, " AND "), args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (r *ReadTx) GetRosterPart(kind, subjectKey string, partIndex int) (StoredRosterPart, bool, error) {
	var out StoredRosterPart
	err := r.q.QueryRowContext(
		r.ctx,
		`SELECT kind, subject_key, part_index, payload, created_at
		 FROM roster_parts WHERE kind = ? AND subject_key = ? AND part_index = ?`,
		kind, subjectKey, partIndex,
	).Scan(&out.Kind, &out.SubjectKey, &out.PartIndex, &out.Payload, &out.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredRosterPart{}, false, nil
	}
	if err != nil {
		return StoredRosterPart{}, false, err
	}
	return out, true, nil
}

func (r *ReadTx) ListRosterParts(kind, subjectKey string) ([]StoredRosterPart, error) {
	rows, err := r.q.QueryContext(
		r.ctx,
		`SELECT kind, subject_key, part_index, payload, created_at
		 FROM roster_parts WHERE kind = ? AND subject_key = ? ORDER BY part_index`,
		kind, subjectKey,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredRosterPart
	for rows.Next() {
		var item StoredRosterPart
		if err := rows.Scan(&item.Kind, &item.SubjectKey, &item.PartIndex, &item.Payload, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *ReadTx) ListAllRosterParts() ([]StoredRosterPart, error) {
	rows, err := r.q.QueryContext(
		r.ctx,
		`SELECT kind, subject_key, part_index, payload, created_at
		 FROM roster_parts ORDER BY kind, subject_key, part_index`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredRosterPart
	for rows.Next() {
		var item StoredRosterPart
		if err := rows.Scan(&item.Kind, &item.SubjectKey, &item.PartIndex, &item.Payload, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (tx *Tx) DeleteRosterPart(kind, subjectKey string, partIndex int) (bool, error) {
	res, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM roster_parts WHERE kind = ? AND subject_key = ? AND part_index = ?`, kind, subjectKey, partIndex)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (tx *Tx) PutRosterPart(kind, subjectKey string, partIndex int, payload []byte) error {
	if kind == "" || subjectKey == "" || partIndex < RosterHeadPartIndex {
		return kanbanError("board.transaction_invalid", "roster part")
	}
	_, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO roster_parts (kind, subject_key, part_index, payload, created_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(kind, subject_key, part_index) DO UPDATE SET
			payload = excluded.payload,
			created_at = excluded.created_at`,
		kind, subjectKey, partIndex, payload, tx.nowText(),
	)
	return err
}

func (tx *Tx) DeleteRosterSubject(kind, subjectKey string) (int64, error) {
	res, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM roster_parts WHERE kind = ? AND subject_key = ?`, kind, subjectKey)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (tx *Tx) PruneRosterPartsBefore(before time.Time) (int64, error) {
	res, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM roster_parts WHERE created_at < ?`, before.UTC().Format(time.RFC3339Nano))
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
	if err := r.q.QueryRowContext(
		r.ctx,
		`SELECT COUNT(*) FROM roster_parts WHERE kind = ? AND subject_key = ? AND part_index >= 0`,
		kind, subjectKey,
	).Scan(&out.SubjectParts); err != nil {
		return RosterQuotaUsage{}, err
	}
	var targetRows int
	if err := r.q.QueryRowContext(
		r.ctx,
		`SELECT EXISTS(SELECT 1 FROM roster_parts WHERE kind = ? AND subject_key = ?)`,
		kind, subjectKey,
	).Scan(&targetRows); err != nil {
		return RosterQuotaUsage{}, err
	}
	out.TargetExists = targetRows != 0
	if partIndex >= RosterHeadPartIndex {
		var replacedBytes int64
		err := r.q.QueryRowContext(
			r.ctx,
			`SELECT LENGTH(payload) FROM roster_parts WHERE kind = ? AND subject_key = ? AND part_index = ?`,
			kind, subjectKey, partIndex,
		).Scan(&replacedBytes)
		if err == nil {
			out.PartExists = true
			out.ReplacedBytes = replacedBytes
		} else if !errors.Is(err, sql.ErrNoRows) {
			return RosterQuotaUsage{}, err
		}
	}
	if err := r.q.QueryRowContext(
		r.ctx,
		`SELECT COUNT(DISTINCT kind || ':' || subject_key), COALESCE(SUM(LENGTH(payload)), 0) FROM roster_parts`,
	).Scan(&out.ProjectDirs, &out.ProjectBytes); err != nil {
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
	effectiveParts := max(nextParts, declaredCount)
	nextDirs := usage.ProjectDirs
	if !usage.TargetExists {
		nextDirs++
	}
	baseBytes := max(int64(0), usage.ProjectBytes-usage.ReplacedBytes)
	partsInBound := effectiveParts <= maxParts
	dirsInBound := maxDirs >= 0 && nextDirs <= int64(maxDirs)
	bytesInBound := maxBytes >= 0 && addedBytes >= 0 && addedBytes <= maxBytes && baseBytes <= maxBytes-addedBytes
	_, allowed := rosterassembly.Step(rosterassembly.State{}, rosterassembly.Quota{
		PartsInBound: partsInBound,
		DirsInBound:  dirsInBound,
		BytesInBound: bytesInBound,
	}, rosterassembly.Params{})
	return RosterQuotaDecision{
		PartsInBound: partsInBound,
		DirsInBound:  dirsInBound,
		BytesInBound: bytesInBound,
		Allowed:      allowed,
		Usage:        usage,
	}, nil
}

func (r *ReadTx) QuotaCounts(kind string) (RosterQuotaCounts, error) {
	var out RosterQuotaCounts
	if err := r.q.QueryRowContext(
		r.ctx,
		`SELECT COALESCE(SUM(CASE WHEN part_index >= 0 THEN 1 ELSE 0 END), 0), COUNT(DISTINCT subject_key), COALESCE(SUM(LENGTH(payload)), 0)
		 FROM roster_parts WHERE kind = ?`,
		kind,
	).Scan(&out.Parts, &out.Dirs, &out.Bytes); err != nil {
		return RosterQuotaCounts{}, err
	}
	if err := r.q.QueryRowContext(
		r.ctx,
		`SELECT COUNT(DISTINCT kind || ':' || subject_key), COALESCE(SUM(LENGTH(payload)), 0) FROM roster_parts`,
	).Scan(&out.ProjectDirs, &out.ProjectBytes); err != nil {
		return RosterQuotaCounts{}, err
	}
	return out, nil
}

func (r *ReadTx) GetPolicy() (StoredPolicy, bool, error) {
	var out StoredPolicy
	var revText string
	err := r.q.QueryRowContext(
		r.ctx,
		`SELECT epoch, revision, values_json, updated_at, updated_by FROM project_policy WHERE id = 1`,
	).Scan(&out.Epoch, &revText, &out.ValuesJSON, &out.UpdatedAt, &out.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredPolicy{}, false, nil
	}
	if err != nil {
		return StoredPolicy{}, false, err
	}
	rev, err := parseUint64(revText)
	if err != nil {
		return StoredPolicy{}, false, err
	}
	out.Revision = rev
	return out, true, nil
}

func (tx *Tx) PutPolicy(p StoredPolicy) error {
	_, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO project_policy (id, epoch, revision, values_json, updated_at, updated_by)
		 VALUES (1, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
			epoch = excluded.epoch,
			revision = excluded.revision,
			values_json = excluded.values_json,
			updated_at = excluded.updated_at,
			updated_by = excluded.updated_by`,
		p.Epoch, formatUint64(p.Revision), p.ValuesJSON, p.UpdatedAt, p.UpdatedBy,
	)
	return err
}

func (tx *Tx) AppendPolicyAudit(rec StoredPolicyAudit) (int64, error) {
	createdAt := rec.CreatedAt
	if createdAt == "" {
		createdAt = tx.nowText()
	}
	res, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO project_policy_audit (attempt, epoch, revision, void_attempt, payload, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		rec.Attempt, rec.Epoch, formatUint64(rec.Revision), rec.VoidAttempt, rec.Payload, createdAt,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (r *ReadTx) ListPolicyAudit() ([]StoredPolicyAudit, error) {
	rows, err := r.q.QueryContext(
		r.ctx,
		`SELECT seq, attempt, epoch, revision, void_attempt, payload, created_at FROM project_policy_audit ORDER BY seq`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredPolicyAudit
	for rows.Next() {
		var item StoredPolicyAudit
		var revText string
		if err := rows.Scan(&item.Seq, &item.Attempt, &item.Epoch, &revText, &item.VoidAttempt, &item.Payload, &item.CreatedAt); err != nil {
			return nil, err
		}
		rev, err := parseUint64(revText)
		if err != nil {
			return nil, err
		}
		item.Revision = rev
		out = append(out, item)
	}
	return out, rows.Err()
}

func (tx *Tx) AppendBindingAudit(rec StoredBindingAudit) (int64, error) {
	createdAt := rec.CreatedAt
	if createdAt == "" {
		createdAt = tx.nowText()
	}
	res, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO binding_audit (attempt, revision, void_attempt, payload, created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		rec.Attempt, formatUint64(rec.Revision), rec.VoidAttempt, rec.Payload, createdAt,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (r *ReadTx) ListBindingAudit() ([]StoredBindingAudit, error) {
	rows, err := r.q.QueryContext(
		r.ctx,
		`SELECT seq, attempt, revision, void_attempt, payload, created_at FROM binding_audit ORDER BY seq`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredBindingAudit
	for rows.Next() {
		var item StoredBindingAudit
		var revText string
		if err := rows.Scan(&item.Seq, &item.Attempt, &revText, &item.VoidAttempt, &item.Payload, &item.CreatedAt); err != nil {
			return nil, err
		}
		rev, err := parseUint64(revText)
		if err != nil {
			return nil, err
		}
		item.Revision = rev
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *ReadTx) GetImportRecord(snapshot string) (StoredImportRecord, bool, error) {
	var out StoredImportRecord
	err := r.q.QueryRowContext(
		r.ctx,
		`SELECT snapshot, payload, imported_at FROM import_records WHERE snapshot = ?`,
		snapshot,
	).Scan(&out.Snapshot, &out.Payload, &out.ImportedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredImportRecord{}, false, nil
	}
	if err != nil {
		return StoredImportRecord{}, false, err
	}
	return out, true, nil
}

func (tx *Tx) PutImportRecord(rec StoredImportRecord) error {
	importedAt := rec.ImportedAt
	if importedAt == "" {
		importedAt = tx.nowText()
	}
	_, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO import_records (snapshot, payload, imported_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(snapshot) DO UPDATE SET payload = excluded.payload, imported_at = excluded.imported_at`,
		rec.Snapshot, rec.Payload, importedAt,
	)
	return err
}

func (r *ReadTx) ListImportRecords() ([]StoredImportRecord, error) {
	rows, err := r.q.QueryContext(
		r.ctx,
		`SELECT snapshot, payload, imported_at FROM import_records ORDER BY imported_at, snapshot`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredImportRecord
	for rows.Next() {
		var item StoredImportRecord
		if err := rows.Scan(&item.Snapshot, &item.Payload, &item.ImportedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (tx *Tx) EnqueueOutbox(opID string, payload []byte) (int64, error) {
	if opID == "" {
		opID = tx.opID
	}
	res, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO event_outbox (op_id, payload, created_at) VALUES (?, ?, ?)`,
		opID, payload, tx.nowText(),
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (r *ReadTx) ListOutbox(limit int) ([]StoredOutboxEntry, error) {
	q := `SELECT seq, op_id, payload, created_at FROM event_outbox ORDER BY seq`
	var args []any
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := r.q.QueryContext(r.ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredOutboxEntry
	for rows.Next() {
		var item StoredOutboxEntry
		if err := rows.Scan(&item.Seq, &item.OpID, &item.Payload, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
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
	res, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO pending_control_events (event_key, payload, created_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(event_key) DO UPDATE SET payload = excluded.payload, created_at = excluded.created_at`,
		eventKey, payload, tx.nowText(),
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (r *ReadTx) ListPendingControlEvents() ([]StoredPendingControlEvent, error) {
	rows, err := r.q.QueryContext(
		r.ctx,
		`SELECT seq, event_key, payload, created_at FROM pending_control_events ORDER BY seq`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredPendingControlEvent
	for rows.Next() {
		var item StoredPendingControlEvent
		if err := rows.Scan(&item.Seq, &item.EventKey, &item.Payload, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (tx *Tx) DeletePendingControlEvent(eventKey string) (bool, error) {
	res, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM pending_control_events WHERE event_key = ?`, eventKey)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

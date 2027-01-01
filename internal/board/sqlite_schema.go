package board

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	ProjectStoreFilename      = "project.sqlite"
	projectStoreSchemaVersion = 1

	ServiceControlGroup   = "00000000-service-group"
	HandoffControlGroup   = "00000000-handoff-group"
	ReviewControlGroup    = reviewControlGroup
	PruneControlGroup     = pruneControlGroup
	DispatchControlGroup  = dispatchRegistry
	TaskStartControlGroup = taskStartGroup
	V1IssueResultsGroup   = "00000000-v1-issue-results"

	metaKeySchemaVersion      = "schema_version"
	metaKeyResidualActivation = "residual_activation"
)

var reservedGroupIDRe = regexp.MustCompile(`^00000000-[a-z0-9]+(?:-[a-z0-9]+)*$`)

const projectStoreSchemaDDL = `
CREATE TABLE project_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE tasks (task_id TEXT PRIMARY KEY, state TEXT NOT NULL, state_rank INTEGER NOT NULL, kind TEXT NOT NULL, revision TEXT NOT NULL, operation_id TEXT NOT NULL, contract_frozen INTEGER NOT NULL DEFAULT 0, title TEXT NOT NULL, type TEXT NOT NULL, difficulty TEXT NOT NULL DEFAULT '', risk TEXT NOT NULL DEFAULT '', scale TEXT NOT NULL DEFAULT '', task_group TEXT NOT NULL DEFAULT '', submitter TEXT NOT NULL DEFAULT '', request INTEGER NOT NULL DEFAULT 0, assignee TEXT NOT NULL DEFAULT '', decision_mode TEXT NOT NULL DEFAULT 'leader', owner TEXT NOT NULL DEFAULT '', session TEXT NOT NULL DEFAULT '', window TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL DEFAULT '', started_at TEXT NOT NULL DEFAULT '', completed_at TEXT NOT NULL DEFAULT '', display_time TEXT NOT NULL DEFAULT '', result TEXT NOT NULL DEFAULT '', claim_json TEXT NOT NULL DEFAULT 'null');
CREATE INDEX idx_tasks_order ON tasks(state_rank, display_time DESC, task_id DESC);
CREATE INDEX idx_tasks_state ON tasks(state);
CREATE INDEX idx_tasks_assignee ON tasks(assignee);
CREATE INDEX idx_tasks_decision_mode ON tasks(decision_mode);
CREATE INDEX idx_tasks_submitter ON tasks(submitter);
CREATE INDEX idx_tasks_group ON tasks(task_group);
CREATE VIRTUAL TABLE tasks_fts USING fts5(title, content='tasks', tokenize='trigram');
CREATE TRIGGER tasks_insert AFTER INSERT ON tasks BEGIN INSERT INTO tasks_fts(rowid, title) VALUES(new.rowid, new.title); END;
CREATE TRIGGER tasks_delete AFTER DELETE ON tasks BEGIN INSERT INTO tasks_fts(tasks_fts, rowid, title) VALUES('delete', old.rowid, old.title); END;
CREATE TRIGGER tasks_update AFTER UPDATE OF title ON tasks WHEN old.title <> new.title BEGIN INSERT INTO tasks_fts(tasks_fts, rowid, title) VALUES('delete', old.rowid, old.title); INSERT INTO tasks_fts(rowid, title) VALUES(new.rowid, new.title); END;
CREATE TABLE task_documents (task_id TEXT NOT NULL REFERENCES tasks(task_id) ON DELETE CASCADE, path TEXT NOT NULL, content BLOB NOT NULL, updated_at TEXT NOT NULL, PRIMARY KEY(task_id, path));
CREATE TABLE group_documents (group_id TEXT NOT NULL, path TEXT NOT NULL, content BLOB NOT NULL, updated_at TEXT NOT NULL, PRIMARY KEY(group_id, path));
CREATE TABLE claims (task_id TEXT PRIMARY KEY, client_id TEXT NOT NULL DEFAULT '', execution_id TEXT NOT NULL DEFAULT '', owner TEXT NOT NULL DEFAULT '', generation TEXT NOT NULL DEFAULT '0', status TEXT NOT NULL DEFAULT '', expires_at TEXT NOT NULL DEFAULT '', renewed_at TEXT NOT NULL DEFAULT '', start_order_id TEXT NOT NULL DEFAULT '', payload BLOB NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX idx_claims_status ON claims(status);
CREATE TABLE group_claims (group_id TEXT PRIMARY KEY, client_id TEXT NOT NULL DEFAULT '', execution_id TEXT NOT NULL DEFAULT '', owner TEXT NOT NULL DEFAULT '', generation TEXT NOT NULL DEFAULT '0', status TEXT NOT NULL DEFAULT '', expires_at TEXT NOT NULL DEFAULT '', renewed_at TEXT NOT NULL DEFAULT '', payload BLOB NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX idx_group_claims_status ON group_claims(status);
CREATE TABLE start_orders (order_id TEXT PRIMARY KEY, task_id TEXT NOT NULL DEFAULT '', target_client_id TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT '', expires_at TEXT NOT NULL DEFAULT '', payload BLOB NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX idx_start_orders_status ON start_orders(status);
CREATE INDEX idx_start_orders_target_status ON start_orders(target_client_id, status);
CREATE INDEX idx_start_orders_task ON start_orders(task_id);
CREATE TABLE receipts (receipt_key TEXT PRIMARY KEY, idempotency_key TEXT NOT NULL DEFAULT '', operation TEXT NOT NULL DEFAULT '', digest TEXT NOT NULL DEFAULT '', status TEXT NOT NULL, is_live INTEGER NOT NULL DEFAULT 0, http_status INTEGER NOT NULL DEFAULT 0, body BLOB NOT NULL, payload BLOB NOT NULL, created_at TEXT NOT NULL);
CREATE INDEX idx_receipts_status_live_created ON receipts(status, is_live, created_at);
CREATE TABLE roster_parts (kind TEXT NOT NULL, subject_key TEXT NOT NULL, part_index INTEGER NOT NULL, payload BLOB NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY(kind, subject_key, part_index));
CREATE TABLE project_policy (id INTEGER PRIMARY KEY CHECK (id = 1), epoch TEXT NOT NULL, revision TEXT NOT NULL, values_json TEXT NOT NULL, updated_at TEXT NOT NULL, updated_by TEXT NOT NULL);
CREATE TABLE project_policy_audit (seq INTEGER PRIMARY KEY AUTOINCREMENT, attempt TEXT NOT NULL DEFAULT '', epoch TEXT NOT NULL DEFAULT '', revision TEXT NOT NULL DEFAULT '0', void_attempt TEXT NOT NULL DEFAULT '', payload BLOB NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE binding_audit (seq INTEGER PRIMARY KEY AUTOINCREMENT, attempt TEXT NOT NULL DEFAULT '', revision TEXT NOT NULL DEFAULT '0', void_attempt TEXT NOT NULL DEFAULT '', payload BLOB NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE rename_audit (seq INTEGER PRIMARY KEY AUTOINCREMENT, attempt TEXT NOT NULL DEFAULT '', revision TEXT NOT NULL DEFAULT '0', void_attempt TEXT NOT NULL DEFAULT '', payload BLOB NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE import_records (snapshot TEXT PRIMARY KEY, payload BLOB NOT NULL, imported_at TEXT NOT NULL);
CREATE TABLE event_outbox (seq INTEGER PRIMARY KEY AUTOINCREMENT, op_id TEXT NOT NULL, payload BLOB NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE pending_control_events (seq INTEGER PRIMARY KEY AUTOINCREMENT, event_key TEXT NOT NULL UNIQUE, payload BLOB NOT NULL, created_at TEXT NOT NULL);
`

var requiredStoreTables = []string{
	"project_meta", "tasks", "tasks_fts", "task_documents", "group_documents",
	"claims", "group_claims", "start_orders", "receipts", "roster_parts",
	"project_policy", "project_policy_audit", "binding_audit", "import_records",
	"event_outbox", "pending_control_events",
}

const renameAuditTableDDL = `CREATE TABLE IF NOT EXISTS rename_audit (seq INTEGER PRIMARY KEY AUTOINCREMENT, attempt TEXT NOT NULL DEFAULT '', revision TEXT NOT NULL DEFAULT '0', void_attempt TEXT NOT NULL DEFAULT '', payload BLOB NOT NULL, created_at TEXT NOT NULL);`

const taskRowColumns = `task_id, state, state_rank, kind, revision, operation_id, contract_frozen, title, type, difficulty, risk, scale, task_group, submitter, request, assignee, decision_mode, owner, session, window, created_at, started_at, completed_at, display_time, result, claim_json`

const taskUpsertSQL = `INSERT INTO tasks (` + taskRowColumns + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(task_id) DO UPDATE SET state = excluded.state, state_rank = excluded.state_rank, kind = excluded.kind, revision = excluded.revision, operation_id = excluded.operation_id, contract_frozen = excluded.contract_frozen, title = excluded.title, type = excluded.type, difficulty = excluded.difficulty, risk = excluded.risk, scale = excluded.scale, task_group = excluded.task_group, submitter = excluded.submitter, request = excluded.request, assignee = excluded.assignee, decision_mode = excluded.decision_mode, owner = excluded.owner, session = excluded.session, window = excluded.window, created_at = excluded.created_at, started_at = excluded.started_at, completed_at = excluded.completed_at, display_time = excluded.display_time, result = excluded.result, claim_json = excluded.claim_json`

func initProjectStoreSchema(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, projectStoreSchemaDDL); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO project_meta (key, value) VALUES (?, ?)`, metaKeySchemaVersion, strconv.Itoa(projectStoreSchemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

func wrapCorruptErr(path string, err error) error {
	if isStoreSQLiteCorruptError(err) {
		return storeCorruptError(path, err.Error())
	}
	return err
}

func inspectProjectStoreSchema(ctx context.Context, q storeQueryRunner, path string) (bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		return false, wrapCorruptErr(path, err)
	}
	tables := make(map[string]bool, len(requiredStoreTables)+8)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return false, wrapCorruptErr(path, err)
		}
		tables[name] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, wrapCorruptErr(path, err)
	}
	rows.Close()
	if !tables["project_meta"] {
		return false, storeCorruptError(path, "project_meta table is missing")
	}
	var rawVersion string
	if err := q.QueryRowContext(ctx, `SELECT value FROM project_meta WHERE key = ?`, metaKeySchemaVersion).Scan(&rawVersion); errors.Is(err, sql.ErrNoRows) {
		return false, storeCorruptError(path, "project_meta schema_version row is missing")
	} else if err != nil {
		return false, wrapCorruptErr(path, err)
	}
	version, err := strconv.Atoi(strings.TrimSpace(rawVersion))
	if err != nil {
		return false, storeCorruptError(path, fmt.Sprintf("invalid schema_version %q", rawVersion))
	}
	if version != projectStoreSchemaVersion {
		return false, fmt.Errorf("%w: %s has schema_version %d (supported: %d)", ErrUnsupportedStoreSchema, path, version, projectStoreSchemaVersion)
	}
	for _, table := range requiredStoreTables {
		if !tables[table] {
			return false, storeCorruptError(path, fmt.Sprintf("required table %s is missing", table))
		}
	}
	return tables["rename_audit"], nil
}

func verifyProjectStoreSchema(ctx context.Context, q storeQueryRunner, path string) error {
	_, err := inspectProjectStoreSchema(ctx, q, path)
	return err
}

func stateRankCaseExpr() (string, []any) {
	var b strings.Builder
	args := make([]any, 0, len(States)*2)
	b.WriteString("CASE state")
	for i, state := range States {
		b.WriteString(" WHEN ? THEN ?")
		args = append(args, state, i)
	}
	b.WriteString(" ELSE state_rank END")
	return b.String(), args
}

func repairTaskStateRanks(ctx context.Context, db *sql.DB) error {
	if len(States) == 0 {
		return nil
	}
	caseExpr, args := stateRankCaseExpr()
	var needsRepair int
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE state_rank <> `+caseExpr+`)`, args...).Scan(&needsRepair); err != nil {
		return err
	}
	if needsRepair == 0 {
		return nil
	}
	updateArgs := make([]any, 0, len(args)*2)
	updateArgs = append(updateArgs, args...)
	updateArgs = append(updateArgs, args...)
	_, err := db.ExecContext(ctx, `UPDATE tasks SET state_rank = `+caseExpr+` WHERE state_rank <> `+caseExpr, updateArgs...)
	return err
}

func formatUint64(v uint64) string { return strconv.FormatUint(v, 10) }

func parseUint64(raw string) (uint64, error) {
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || strconv.FormatUint(v, 10) != raw {
		return 0, fmt.Errorf("invalid uint64 value %q", raw)
	}
	return v, nil
}

func validStoreDocumentPath(name string) error {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || filepath.IsAbs(name) || filepath.ToSlash(filepath.Clean(name)) != name {
		return kanbanError("board.transaction_invalid", name)
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == ".." || part == "." || part == "" || strings.HasPrefix(part, ".") || strings.TrimRight(part, " .") != part {
			return kanbanError("board.transaction_invalid", name)
		}
	}
	if strings.EqualFold(name, "spec.md") && name != "spec.md" {
		return kanbanError("board.transaction_invalid", name)
	}
	return nil
}

func validStoreImportDocumentPath(name string) error {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || filepath.IsAbs(name) || filepath.ToSlash(filepath.Clean(name)) != name {
		return kanbanError("board.transaction_invalid", name)
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == ".." || part == "." || part == "" || strings.TrimRight(part, " .") != part {
			return kanbanError("board.transaction_invalid", name)
		}
	}
	if strings.EqualFold(name, "spec.md") && name != "spec.md" {
		return kanbanError("board.transaction_invalid", name)
	}
	return nil
}

func validStoreGroupID(groupID string) error {
	if taskGroupRe.MatchString(groupID) || reservedGroupIDRe.MatchString(groupID) {
		return nil
	}
	return kanbanError("board.transaction_invalid", groupID)
}

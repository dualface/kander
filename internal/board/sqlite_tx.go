package board

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

type ReadTx struct {
	ctx context.Context
	q   storeQueryRunner
}

type Tx struct {
	ReadTx
	exec         storeExecRunner
	opID         string
	now          time.Time
	changedTasks map[string]bool
	contentTasks map[string]bool
}

func (tx *Tx) markTaskChanged(id string) {
	if id == "" {
		return
	}
	if tx.changedTasks == nil {
		tx.changedTasks = map[string]bool{}
	}
	tx.changedTasks[id] = true
}

func (tx *Tx) ChangedTaskIDs() []string { return sortedMapKeys(tx.changedTasks) }

func (tx *Tx) markTaskContentChanged(id string) {
	tx.markTaskChanged(id)
	if id == "" {
		return
	}
	if tx.contentTasks == nil {
		tx.contentTasks = map[string]bool{}
	}
	tx.contentTasks[id] = true
}
func (tx *Tx) OperationID() string { return tx.opID }
func (tx *Tx) Now() time.Time      { return tx.now }
func (tx *Tx) nowText() string     { return tx.now.UTC().Format(time.RFC3339Nano) }

type TaskPosition struct {
	StateRank    int
	Time, TaskID string
}

type TaskRow struct {
	Summary        TaskSummary
	Revision       uint64
	OperationID    string
	ContractFrozen bool
	StateRank      int
	ClaimJSON      string
}

func (r TaskRow) Position() TaskPosition {
	return TaskPosition{StateRank: r.StateRank, Time: r.Summary.Time, TaskID: r.Summary.TaskID}
}

type TaskListQuery struct {
	State, Assignee, Submitter, Search string
	DecisionMode                       DecisionMode
	Limit                              int
}

type TaskAccess struct {
	Submitter, Assignee, State string
	Request                    bool
	DecisionMode               DecisionMode
	Revision                   uint64
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

func scanString(s rowScanner) (string, error) {
	var out string
	return out, s.Scan(&out)
}

func scanBytes(s rowScanner) ([]byte, error) {
	var out []byte
	return out, s.Scan(&out)
}

func (r *ReadTx) queryExists(query string, args ...any) (bool, error) {
	var one int
	err := r.q.QueryRowContext(r.ctx, query, args...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (r *ReadTx) GetMeta(key string) (string, bool, error) {
	return queryOne(r, scanString, `SELECT value FROM project_meta WHERE key = ?`, key)
}

func (tx *Tx) SetMeta(key, value string) error {
	if strings.TrimSpace(key) == "" {
		return kanbanError("board.transaction_invalid", "meta key")
	}
	_, err := tx.exec.ExecContext(tx.ctx, `INSERT INTO project_meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func (r *ReadTx) GetResidualActivation() (ResidualActivation, bool, error) {
	raw, found, err := r.GetMeta(metaKeyResidualActivation)
	if err != nil || !found {
		return ResidualActivation{}, found, err
	}
	var a ResidualActivation
	if err := json.Unmarshal([]byte(raw), &a); err != nil || !a.Valid() {
		return ResidualActivation{}, true, kanbanError("board.residual_corrupt", metaKeyResidualActivation)
	}
	return a, true, nil
}

func (tx *Tx) EnsureResidualActivation() (ResidualActivation, error) {
	existing, found, err := tx.GetResidualActivation()
	if err != nil || found {
		return existing, err
	}
	a := NewResidualActivation()
	data, err := json.Marshal(a)
	if err != nil {
		return ResidualActivation{}, err
	}
	return a, tx.SetMeta(metaKeyResidualActivation, string(data))
}

func (r *ReadTx) HasTasks() (bool, error) {
	return r.queryExists(`SELECT 1 FROM tasks LIMIT 1`)
}

func (r *ReadTx) TaskExists(taskID string) (bool, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return false, err
	}
	return r.queryExists(`SELECT 1 FROM tasks WHERE task_id = ?`, id)
}

func (r *ReadTx) GetTaskRow(taskID string) (TaskRow, bool, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return TaskRow{}, false, err
	}
	return queryOne(r, scanTaskRow, `SELECT `+taskRowColumns+` FROM tasks WHERE task_id = ?`, id)
}

func (r *ReadTx) TaskAccess(taskID string) (TaskAccess, bool, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return TaskAccess{}, false, err
	}
	return queryOne(r, func(s rowScanner) (TaskAccess, error) {
		var out TaskAccess
		var reqInt int
		var mode, revText string
		if err := s.Scan(&out.Submitter, &reqInt, &out.Assignee, &mode, &out.State, &revText); err != nil {
			return TaskAccess{}, err
		}
		rev, err := parseUint64(revText)
		out.Request, out.DecisionMode, out.Revision = reqInt != 0, DecisionMode(mode), rev
		return out, err
	}, `SELECT submitter, request, assignee, decision_mode, state, revision FROM tasks WHERE task_id = ?`, id)
}

func (r *ReadTx) ListTasks(query TaskListQuery, after *TaskPosition) ([]TaskRow, bool, error) {
	var conditions []string
	var args []any
	for _, field := range []struct{ column, value string }{
		{"state", query.State}, {"assignee", query.Assignee}, {"submitter", query.Submitter},
		{"decision_mode", string(query.DecisionMode)},
	} {
		if field.value != "" {
			conditions = append(conditions, field.column+" = ?")
			args = append(args, field.value)
		}
	}
	if query.Search != "" {
		if utf8.RuneCountInString(query.Search) >= 3 {
			conditions = append(conditions, "rowid IN (SELECT rowid FROM tasks_fts WHERE tasks_fts MATCH ?)")
			args = append(args, `"`+strings.ReplaceAll(query.Search, `"`, `""`)+`"`)
		} else {
			conditions = append(conditions, `title LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLike(query.Search)+"%")
		}
	}
	if after != nil {
		conditions = append(conditions, "(state_rank > ? OR (state_rank = ? AND (display_time, task_id) < (?, ?)))")
		args = append(args, after.StateRank, after.StateRank, after.Time, after.TaskID)
	}
	statement := "SELECT " + taskRowColumns + " FROM tasks"
	if len(conditions) > 0 {
		statement += " WHERE " + strings.Join(conditions, " AND ")
	}
	statement += " ORDER BY state_rank, display_time DESC, task_id DESC"
	if query.Limit > 0 {
		statement += " LIMIT ?"
		args = append(args, query.Limit+1)
	}
	out, err := queryRows(r, scanTaskRow, statement, args...)
	if err != nil {
		return nil, false, err
	}
	if query.Limit > 0 && len(out) > query.Limit {
		return out[:query.Limit], true, nil
	}
	return out, false, nil
}

func (r *ReadTx) Snapshot(taskID string) (Snapshot, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Snapshot{}, err
	}
	row, found, err := r.GetTaskRow(id)
	if err != nil {
		return Snapshot{}, err
	}
	if !found {
		return Snapshot{}, kanbanError("board.task_does_not_exist", id)
	}
	raw, exists, err := r.ReadDocument(id, "spec.md")
	if err != nil {
		return Snapshot{}, err
	}
	if !exists {
		return Snapshot{}, kanbanError("board.task_does_not_exist", id)
	}
	if !utf8.Valid(raw) {
		return Snapshot{}, kanbanError("board.task_document_is_not_valid_utf_8", "spec.md")
	}
	text, legacy := normalizeLegacyCard(string(raw))
	entry := attachSize(Entry{
		TaskID: id, State: row.Summary.State, Path: row.Summary.State + "/" + id,
		Document: row.Summary.State + "/" + id + "/spec.md", Kind: row.Summary.Kind,
		Version: &Version{revision: row.Revision},
	}, text)
	record, err := r.storedRecordID(id)
	if err != nil {
		return Snapshot{}, err
	}
	entry.Version.record, entry.Version.pinned = record, true
	return Snapshot{Entry: entry, Revision: row.Revision, Text: text, OperationID: row.OperationID, legacy: legacy}, nil
}

func (r *ReadTx) Expect(taskID, state string, expected uint64) (Snapshot, error) {
	s, err := r.Snapshot(taskID)
	if err != nil {
		return Snapshot{}, err
	}
	if s.Revision != expected || (state != "" && state != s.Entry.State) {
		return Snapshot{}, staleTaskError(s.Entry.TaskID, expected, s.Revision, state, s.Entry.State)
	}
	return s, nil
}

func (r *ReadTx) ReadDocument(taskID, docPath string) ([]byte, bool, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return nil, false, err
	}
	if err := validStoreImportDocumentPath(docPath); err != nil {
		return nil, false, err
	}
	return queryOne(r, scanBytes, `SELECT content FROM task_documents WHERE task_id = ? AND path = ?`, id, docPath)
}

func (r *ReadTx) ListDocuments(taskID string) ([]string, error) {
	return r.ListDocumentsWithPrefix(taskID, "")
}

func prefixUpperBound(prefix string) (string, bool) {
	b := []byte(prefix)
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] < 0xff {
			b[i]++
			return string(b[:i+1]), true
		}
	}
	return "", false
}

func prefixClause(col, prefix string) (string, []any) {
	if upper, ok := prefixUpperBound(prefix); ok {
		return col + ` >= ? AND ` + col + ` < ?`, []any{prefix, upper}
	}
	return col + ` >= ?`, []any{prefix}
}

func (r *ReadTx) ListDocumentsWithPrefix(taskID, prefix string) ([]string, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return nil, err
	}
	if prefix == "" {
		return queryRows(r, scanString, `SELECT path FROM task_documents WHERE task_id = ? ORDER BY path`, id)
	}
	clause, pArgs := prefixClause("path", prefix)
	args := append([]any{id}, pArgs...)
	return queryRows(r, scanString, `SELECT path FROM task_documents WHERE task_id = ? AND `+clause+` ORDER BY path`, args...)
}

func (tx *Tx) PutTaskRaw(taskID, state string, revision uint64, opID string, contractFrozen bool, specText, claimJSON string) error {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return err
	}
	if _, ok := stateSet[state]; !ok {
		return kanbanError("board.unknown_state", state)
	}
	if !utf8.ValidString(specText) {
		return kanbanError("board.task_document_is_not_valid_utf_8", "spec.md")
	}
	if claimJSON == "" {
		claimJSON = "null"
	}
	if opID == "" {
		opID = tx.opID
	}
	normalized, _ := normalizeLegacyCard(specText)
	entry := Entry{TaskID: id, State: state, Path: state + "/" + id, Document: state + "/" + id + "/spec.md", Kind: "large"}
	summary := TaskSummaryOf(entry, normalized)
	rank := min(stateIndex(state), len(States)-1)
	frozenInt, reqInt := 0, 0
	if contractFrozen {
		frozenInt = 1
	}
	if summary.Request {
		reqInt = 1
	}
	if _, err := tx.exec.ExecContext(tx.ctx, taskUpsertSQL,
		id, state, rank, summary.Kind, formatUint64(revision), opID, frozenInt,
		summary.Title, summary.Type, summary.Difficulty, summary.Risk, summary.Scale, summary.TaskGroup,
		summary.Submitter, reqInt, summary.Assignee, string(summary.DecisionMode), summary.Owner, summary.Session,
		summary.Window, summary.CreatedAt, summary.StartedAt, summary.CompletedAt, summary.Time, summary.Result, claimJSON,
	); err != nil {
		return err
	}
	_, err = tx.exec.ExecContext(tx.ctx,
		`INSERT INTO task_documents (task_id, path, content, updated_at) VALUES (?, 'spec.md', ?, ?) ON CONFLICT(task_id, path) DO UPDATE SET content = excluded.content, updated_at = excluded.updated_at`,
		id, []byte(specText), tx.nowText())
	if err != nil {
		return err
	}
	if err := tx.syncHandoffEdgeIndex(id, normalized); err != nil {
		return err
	}
	tx.markTaskContentChanged(id)
	return nil
}

func (tx *Tx) PutDocument(taskID, docPath string, content []byte) error {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return err
	}
	if err := validStoreDocumentPath(docPath); err != nil {
		return err
	}
	row, found, err := tx.GetTaskRow(id)
	if err != nil {
		return err
	}
	if !found {
		return kanbanError("board.task_does_not_exist", id)
	}
	if row.Summary.State == "archived" {
		return kanbanError("board.archived_final", id)
	}
	if row.Revision == ^uint64(0) {
		return kanbanError("board.transaction_invalid", "revision overflow")
	}
	nextRev := row.Revision + 1
	if docPath == "spec.md" {
		if !utf8.Valid(content) {
			return kanbanError("board.task_document_is_not_valid_utf_8", docPath)
		}
		text := string(content)
		entry := Entry{TaskID: id, State: row.Summary.State, Path: row.Summary.State + "/" + id, Document: row.Summary.State + "/" + id + "/spec.md", Kind: "large"}
		if _, err := taskSize(entry, text); err != nil {
			return err
		}
		return tx.PutTaskRaw(id, row.Summary.State, nextRev, tx.opID, row.ContractFrozen, text, row.ClaimJSON)
	}
	if _, err := tx.exec.ExecContext(tx.ctx,
		`INSERT INTO task_documents (task_id, path, content, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(task_id, path) DO UPDATE SET content = excluded.content, updated_at = excluded.updated_at`,
		id, docPath, content, tx.nowText()); err != nil {
		return err
	}
	_, err = tx.exec.ExecContext(tx.ctx, `UPDATE tasks SET revision = ?, operation_id = ? WHERE task_id = ?`, formatUint64(nextRev), tx.opID, id)
	if err == nil {
		tx.markTaskContentChanged(id)
	}
	return err
}

func (tx *Tx) PutDocumentNoBump(taskID, docPath string, content []byte) error {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return err
	}
	if err := validStoreImportDocumentPath(docPath); err != nil {
		return err
	}
	if content == nil {
		content = []byte{}
	}
	_, err = tx.exec.ExecContext(tx.ctx,
		`INSERT INTO task_documents (task_id, path, content, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(task_id, path) DO UPDATE SET content = excluded.content, updated_at = excluded.updated_at`,
		id, docPath, content, tx.nowText())
	if err == nil {
		tx.markTaskContentChanged(id)
	}
	return err
}

func (tx *Tx) DeleteDocument(taskID, docPath string) (bool, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return false, err
	}
	if err := validStoreDocumentPath(docPath); err != nil {
		return false, err
	}
	if docPath == "spec.md" {
		return false, kanbanError("board.transaction_invalid", docPath)
	}
	return tx.execDeleted(`DELETE FROM task_documents WHERE task_id = ? AND path = ?`, id, docPath)
}

func (tx *Tx) deleteDocsWhere(table, where string, args ...any) (int, int64, error) {
	var count int
	var totalBytes int64
	if err := tx.q.QueryRowContext(tx.ctx, `SELECT COUNT(*), COALESCE(SUM(LENGTH(content)), 0) FROM `+table+` WHERE `+where, args...).Scan(&count, &totalBytes); err != nil {
		return 0, 0, err
	}
	if count == 0 {
		return 0, 0, nil
	}
	_, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM `+table+` WHERE `+where, args...)
	return count, totalBytes, err
}

func (tx *Tx) DeleteDocumentsWithPrefix(taskID, prefix string) (int, int64, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return 0, 0, err
	}
	if prefix == "" || strings.HasPrefix("spec.md", prefix) {
		return 0, 0, kanbanError("board.transaction_invalid", prefix)
	}
	clause, pArgs := prefixClause("path", prefix)
	args := append([]any{id}, pArgs...)
	return tx.deleteDocsWhere("task_documents", `task_id = ? AND `+clause, args...)
}

func (tx *Tx) SetTaskClaimJSON(taskID, claimJSON string) error {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return err
	}
	if claimJSON == "" {
		claimJSON = "null"
	}
	_, err = tx.exec.ExecContext(tx.ctx, `UPDATE tasks SET claim_json = ? WHERE task_id = ?`, claimJSON, id)
	if err == nil {
		tx.markTaskChanged(id)
	}
	return err
}

func (r *ReadTx) BoardView() (Board, error) {
	b := Board{
		Entries: map[string]Entry{}, Blocked: map[string]string{}, revisions: map[string]uint64{},
		documents: map[string]string{}, documentErrors: map[string]error{},
	}
	rows, err := r.q.QueryContext(r.ctx, `SELECT t.task_id, t.state, t.kind, t.revision, d.content FROM tasks t LEFT JOIN task_documents d ON d.task_id = t.task_id AND d.path = 'spec.md' ORDER BY t.task_id`)
	if err != nil {
		return Board{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, state, kind, revText string
		var content []byte
		if err := rows.Scan(&id, &state, &kind, &revText, &content); err != nil {
			return Board{}, err
		}
		rev, err := parseUint64(revText)
		if err != nil {
			return Board{}, err
		}
		entry := Entry{TaskID: id, State: state, Path: state + "/" + id, Document: state + "/" + id + "/spec.md", Kind: kind, Version: &Version{revision: rev}}
		if content == nil {
			b.documentErrors[id] = kanbanError("board.task_does_not_exist", id)
		} else if !utf8.Valid(content) {
			b.documentErrors[id] = kanbanError("board.task_document_is_not_valid_utf_8", "spec.md")
		} else {
			text, _ := normalizeLegacyCard(string(content))
			entry = attachSize(entry, text)
			b.documents[id] = text
		}
		b.revisions[id], b.Entries[id] = rev, entry
	}
	return b, rows.Err()
}

func (r *ReadTx) ReadGroupDocument(groupID, docPath string) ([]byte, bool, error) {
	if err := validStoreGroupID(groupID); err != nil {
		return nil, false, err
	}
	if err := validStoreImportDocumentPath(docPath); err != nil {
		return nil, false, err
	}
	return queryOne(r, scanBytes, `SELECT content FROM group_documents WHERE group_id = ? AND path = ?`, groupID, docPath)
}

func (tx *Tx) PutGroupDocument(groupID, docPath string, content []byte) error {
	if err := validStoreGroupID(groupID); err != nil {
		return err
	}
	if err := validStoreDocumentPath(docPath); err != nil {
		return err
	}
	if content == nil {
		content = []byte{}
	}
	_, err := tx.exec.ExecContext(tx.ctx,
		`INSERT INTO group_documents (group_id, path, content, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(group_id, path) DO UPDATE SET content = excluded.content, updated_at = excluded.updated_at`,
		groupID, docPath, content, tx.nowText())
	return err
}

func (tx *Tx) DeleteGroupDocument(groupID, docPath string) (bool, error) {
	if err := validStoreGroupID(groupID); err != nil {
		return false, err
	}
	if err := validStoreDocumentPath(docPath); err != nil {
		return false, err
	}
	return tx.execDeleted(`DELETE FROM group_documents WHERE group_id = ? AND path = ?`, groupID, docPath)
}

type StoredGroupDocument struct {
	Path    string
	Content []byte
}

func scanGroupDocument(s rowScanner) (StoredGroupDocument, error) {
	var out StoredGroupDocument
	err := s.Scan(&out.Path, &out.Content)
	return out, err
}

func (tx *Tx) DeleteGroupPrefix(groupID, prefix string) (int, int64, error) {
	if err := validStoreGroupID(groupID); err != nil {
		return 0, 0, err
	}
	if prefix == "" {
		return tx.deleteDocsWhere("group_documents", `group_id = ?`, groupID)
	}
	clause, pArgs := prefixClause("path", prefix)
	args := append([]any{groupID}, pArgs...)
	return tx.deleteDocsWhere("group_documents", `group_id = ? AND `+clause, args...)
}

func (r *ReadTx) ListGroupDocuments(groupID, prefix string) ([]string, error) {
	if err := validStoreGroupID(groupID); err != nil {
		return nil, err
	}
	if prefix == "" {
		return queryRows(r, scanString, `SELECT path FROM group_documents WHERE group_id = ? ORDER BY path`, groupID)
	}
	clause, pArgs := prefixClause("path", prefix)
	args := append([]any{groupID}, pArgs...)
	return queryRows(r, scanString, `SELECT path FROM group_documents WHERE group_id = ? AND `+clause+` ORDER BY path`, args...)
}

func (r *ReadTx) ListGroupDocumentContents(groupID, prefix, suffix string) ([]StoredGroupDocument, error) {
	if err := validStoreGroupID(groupID); err != nil {
		return nil, err
	}
	where := `group_id = ?`
	args := []any{groupID}
	if prefix != "" {
		clause, pArgs := prefixClause("path", prefix)
		where += ` AND ` + clause
		args = append(args, pArgs...)
	}
	if suffix != "" {
		n := utf8.RuneCountInString(suffix)
		where += ` AND LENGTH(path) >= ? AND SUBSTR(path, ?) = ?`
		args = append(args, n, -n, suffix)
	}
	return queryRows(r, scanGroupDocument, `SELECT path, content FROM group_documents WHERE `+where+` ORDER BY path`, args...)
}

func (r *ReadTx) HasGroupDocumentPrefix(groupID, prefix string) (bool, error) {
	if err := validStoreGroupID(groupID); err != nil {
		return false, err
	}
	where := `group_id = ?`
	args := []any{groupID}
	if prefix != "" {
		clause, pArgs := prefixClause("path", prefix)
		where += ` AND ` + clause
		args = append(args, pArgs...)
	}
	var exists int
	if err := r.q.QueryRowContext(r.ctx, `SELECT EXISTS(SELECT 1 FROM group_documents WHERE `+where+`)`, args...).Scan(&exists); err != nil {
		return false, err
	}
	return exists != 0, nil
}

func (r *ReadTx) ListGroupIDs() ([]string, error) {
	return queryRows(r, scanString, `SELECT DISTINCT group_id FROM group_documents ORDER BY group_id`)
}

func scanTaskRow(src rowScanner) (TaskRow, error) {
	var row TaskRow
	var revText, mode string
	var frozenInt, reqInt int
	err := src.Scan(
		&row.Summary.TaskID, &row.Summary.State, &row.StateRank, &row.Summary.Kind, &revText, &row.OperationID, &frozenInt,
		&row.Summary.Title, &row.Summary.Type, &row.Summary.Difficulty, &row.Summary.Risk, &row.Summary.Scale, &row.Summary.TaskGroup,
		&row.Summary.Submitter, &reqInt, &row.Summary.Assignee, &mode, &row.Summary.Owner, &row.Summary.Session,
		&row.Summary.Window, &row.Summary.CreatedAt, &row.Summary.StartedAt, &row.Summary.CompletedAt, &row.Summary.Time, &row.Summary.Result, &row.ClaimJSON,
	)
	if err != nil {
		return TaskRow{}, err
	}
	rev, err := parseUint64(revText)
	if err != nil {
		return TaskRow{}, err
	}
	row.Revision, row.ContractFrozen, row.Summary.Request, row.Summary.DecisionMode = rev, frozenInt != 0, reqInt != 0, DecisionMode(mode)
	return row, nil
}

func (s *Store) ReadSnapshot(ctx context.Context, taskID string) (Snapshot, error) {
	var snap Snapshot
	err := s.Read(ctx, func(r *ReadTx) error { var e error; snap, e = r.Snapshot(taskID); return e })
	return snap, err
}

func (s *Store) ListTasks(ctx context.Context, query TaskListQuery, after *TaskPosition) ([]TaskRow, bool, error) {
	var rows []TaskRow
	var more bool
	err := s.Read(ctx, func(r *ReadTx) error { var e error; rows, more, e = r.ListTasks(query, after); return e })
	return rows, more, err
}

func (s *Store) TaskAccess(ctx context.Context, taskID string) (TaskAccess, bool, error) {
	var access TaskAccess
	var found bool
	err := s.Read(ctx, func(r *ReadTx) error { var e error; access, found, e = r.TaskAccess(taskID); return e })
	return access, found, err
}

func (s *Store) EnsureResidualActivation(ctx context.Context) (ResidualActivation, error) {
	var out ResidualActivation
	err := s.Write(ctx, func(tx *Tx) error { var e error; out, e = tx.EnsureResidualActivation(); return e })
	return out, err
}

func (r *ReadTx) readGroupJSON(groupID, docPath string, out any) (bool, error) {
	data, found, err := r.ReadGroupDocument(groupID, docPath)
	if err != nil || !found {
		return found, err
	}
	return true, json.Unmarshal(data, out)
}

func (tx *Tx) putGroupJSON(groupID, docPath string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return tx.PutGroupDocument(groupID, docPath, append(data, '\n'))
}

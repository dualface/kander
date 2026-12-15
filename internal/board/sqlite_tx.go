package board

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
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

func (tx *Tx) ChangedTaskIDs() []string {
	return sortedMapKeys(tx.changedTasks)
}

func (tx *Tx) OperationID() string {
	return tx.opID
}

func (tx *Tx) Now() time.Time {
	return tx.now
}

func (tx *Tx) nowText() string {
	return tx.now.UTC().Format(time.RFC3339Nano)
}

type TaskPosition struct {
	StateRank int
	Time      string
	TaskID    string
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
	return TaskPosition{
		StateRank: r.StateRank,
		Time:      r.Summary.Time,
		TaskID:    r.Summary.TaskID,
	}
}

type TaskListQuery struct {
	State        string
	Assignee     string
	Submitter    string
	Group        string
	DecisionMode DecisionMode
	Search       string
	Limit        int
}

type TaskAccess struct {
	Submitter    string
	Request      bool
	Assignee     string
	DecisionMode DecisionMode
	State        string
	Revision     uint64
}

func (r *ReadTx) GetMeta(key string) (string, bool, error) {
	var val string
	err := r.q.QueryRowContext(r.ctx, `SELECT value FROM project_meta WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func (tx *Tx) SetMeta(key, value string) error {
	if strings.TrimSpace(key) == "" {
		return kanbanError("board.transaction_invalid", "meta key")
	}
	_, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO project_meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	return err
}

func (tx *Tx) DeleteMeta(key string) error {
	_, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM project_meta WHERE key = ?`, key)
	return err
}

func (r *ReadTx) GetResidualActivation() (ResidualActivation, bool, error) {
	raw, found, err := r.GetMeta(metaKeyResidualActivation)
	if err != nil || !found {
		return ResidualActivation{}, found, err
	}
	var a ResidualActivation
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return ResidualActivation{}, true, kanbanError("board.residual_corrupt", metaKeyResidualActivation)
	}
	if !a.Valid() {
		return ResidualActivation{}, true, kanbanError("board.residual_corrupt", metaKeyResidualActivation)
	}
	return a, true, nil
}

func (tx *Tx) EnsureResidualActivation() (ResidualActivation, error) {
	existing, found, err := tx.GetResidualActivation()
	if err != nil {
		return ResidualActivation{}, err
	}
	if found {
		return existing, nil
	}
	a := NewResidualActivation()
	data, err := json.Marshal(a)
	if err != nil {
		return ResidualActivation{}, err
	}
	if err := tx.SetMeta(metaKeyResidualActivation, string(data)); err != nil {
		return ResidualActivation{}, err
	}
	return a, nil
}

func (r *ReadTx) HasTasks() (bool, error) {
	var one int
	err := r.q.QueryRowContext(r.ctx, `SELECT 1 FROM tasks LIMIT 1`).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (r *ReadTx) TaskExists(taskID string) (bool, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return false, err
	}
	var one int
	err = r.q.QueryRowContext(r.ctx, `SELECT 1 FROM tasks WHERE task_id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (r *ReadTx) GetTaskRow(taskID string) (TaskRow, bool, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return TaskRow{}, false, err
	}
	row := r.q.QueryRowContext(r.ctx, `SELECT `+taskRowColumns+` FROM tasks WHERE task_id = ?`, id)
	out, err := scanTaskRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskRow{}, false, nil
	}
	if err != nil {
		return TaskRow{}, false, err
	}
	return out, true, nil
}

func (r *ReadTx) TaskAccess(taskID string) (TaskAccess, bool, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return TaskAccess{}, false, err
	}
	var out TaskAccess
	var reqInt int
	var mode string
	var revText string
	err = r.q.QueryRowContext(
		r.ctx,
		`SELECT submitter, request, assignee, decision_mode, state, revision FROM tasks WHERE task_id = ?`,
		id,
	).Scan(&out.Submitter, &reqInt, &out.Assignee, &mode, &out.State, &revText)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskAccess{}, false, nil
	}
	if err != nil {
		return TaskAccess{}, false, err
	}
	rev, err := parseUint64(revText)
	if err != nil {
		return TaskAccess{}, false, err
	}
	out.Request = reqInt != 0
	out.DecisionMode = DecisionMode(mode)
	out.Revision = rev
	return out, true, nil
}

func (r *ReadTx) ListTasks(query TaskListQuery, after *TaskPosition) ([]TaskRow, bool, error) {
	var conditions []string
	var args []any
	for _, field := range []struct{ column, value string }{
		{"state", query.State},
		{"assignee", query.Assignee},
		{"submitter", query.Submitter},
		{"task_group", query.Group},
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
			escaped := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(query.Search)
			args = append(args, "%"+escaped+"%")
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
	rows, err := r.q.QueryContext(r.ctx, statement, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []TaskRow
	for rows.Next() {
		item, err := scanTaskRow(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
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
	entry := Entry{
		TaskID:   id,
		State:    row.Summary.State,
		Path:     row.Summary.State + "/" + id,
		Document: row.Summary.State + "/" + id + "/spec.md",
		Kind:     row.Summary.Kind,
		Version:  &Version{revision: row.Revision, authorization: authFrom(text)},
	}
	entry = attachSize(entry, text)
	record, err := r.storedRecordID(id)
	if err != nil {
		return Snapshot{}, err
	}
	entry.Version.record, entry.Version.pinned = record, true
	return Snapshot{
		Entry:       entry,
		Revision:    row.Revision,
		Text:        text,
		OperationID: row.OperationID,
		legacy:      legacy,
	}, nil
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
	var content []byte
	err = r.q.QueryRowContext(
		r.ctx,
		`SELECT content FROM task_documents WHERE task_id = ? AND path = ?`,
		id, docPath,
	).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return content, true, nil
}

func (r *ReadTx) ListDocuments(taskID string) ([]string, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return nil, err
	}
	rows, err := r.q.QueryContext(
		r.ctx,
		`SELECT path FROM task_documents WHERE task_id = ? ORDER BY path`,
		id,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

func (r *ReadTx) ListDocumentsWithPrefix(taskID, prefix string) ([]string, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return nil, err
	}
	var rows *sql.Rows
	if prefix == "" {
		rows, err = r.q.QueryContext(r.ctx, `SELECT path FROM task_documents WHERE task_id = ? ORDER BY path`, id)
	} else {
		escaped := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(prefix)
		rows, err = r.q.QueryContext(
			r.ctx,
			`SELECT path FROM task_documents WHERE task_id = ? AND path LIKE ? ESCAPE '\' ORDER BY path`,
			id, escaped+"%",
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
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
	entry := Entry{
		TaskID:   id,
		State:    state,
		Path:     state + "/" + id,
		Document: state + "/" + id + "/spec.md",
		Kind:     "large",
	}
	summary := TaskSummaryOf(entry, normalized)
	rank := stateIndex(state)
	if rank >= len(States) {
		rank = len(States) - 1
	}
	frozenInt := 0
	if contractFrozen {
		frozenInt = 1
	}
	reqInt := 0
	if summary.Request {
		reqInt = 1
	}
	if _, err := tx.exec.ExecContext(
		tx.ctx,
		taskUpsertSQL,
		id,
		state,
		rank,
		summary.Kind,
		formatUint64(revision),
		opID,
		frozenInt,
		summary.Title,
		summary.Type,
		summary.Difficulty,
		summary.Risk,
		summary.Scale,
		summary.TaskGroup,
		summary.Submitter,
		reqInt,
		summary.Assignee,
		string(summary.DecisionMode),
		summary.Owner,
		summary.Session,
		summary.Window,
		summary.CreatedAt,
		summary.StartedAt,
		summary.CompletedAt,
		summary.Time,
		summary.Result,
		claimJSON,
	); err != nil {
		return err
	}
	_, err = tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO task_documents (task_id, path, content, updated_at) VALUES (?, 'spec.md', ?, ?)
		 ON CONFLICT(task_id, path) DO UPDATE SET content = excluded.content, updated_at = excluded.updated_at`,
		id, []byte(specText), tx.nowText(),
	)
	if err == nil {
		tx.markTaskChanged(id)
	}
	return err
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

	if _, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO task_documents (task_id, path, content, updated_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(task_id, path) DO UPDATE SET content = excluded.content, updated_at = excluded.updated_at`,
		id, docPath, content, tx.nowText(),
	); err != nil {
		return err
	}
	_, err = tx.exec.ExecContext(
		tx.ctx,
		`UPDATE tasks SET revision = ?, operation_id = ? WHERE task_id = ?`,
		formatUint64(nextRev), tx.opID, id,
	)
	if err == nil {
		tx.markTaskChanged(id)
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
	_, err = tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO task_documents (task_id, path, content, updated_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(task_id, path) DO UPDATE SET content = excluded.content, updated_at = excluded.updated_at`,
		id, docPath, content, tx.nowText(),
	)
	if err == nil {
		tx.markTaskChanged(id)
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
	res, err := tx.exec.ExecContext(
		tx.ctx,
		`DELETE FROM task_documents WHERE task_id = ? AND path = ?`,
		id, docPath,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (tx *Tx) DeleteDocumentsWithPrefix(taskID, prefix string) (int, int64, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return 0, 0, err
	}
	if prefix == "" || strings.HasPrefix("spec.md", prefix) {
		return 0, 0, kanbanError("board.transaction_invalid", prefix)
	}
	escaped := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(prefix)
	var count int
	var totalBytes int64
	if err := tx.q.QueryRowContext(
		tx.ctx,
		`SELECT COUNT(*), COALESCE(SUM(LENGTH(content)), 0) FROM task_documents WHERE task_id = ? AND path LIKE ? ESCAPE '\'`,
		id, escaped+"%",
	).Scan(&count, &totalBytes); err != nil {
		return 0, 0, err
	}
	if count == 0 {
		return 0, 0, nil
	}
	if _, err := tx.exec.ExecContext(
		tx.ctx,
		`DELETE FROM task_documents WHERE task_id = ? AND path LIKE ? ESCAPE '\'`,
		id, escaped+"%",
	); err != nil {
		return 0, 0, err
	}
	return count, totalBytes, nil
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
		Entries:        map[string]Entry{},
		Blocked:        map[string]string{},
		revisions:      map[string]uint64{},
		documents:      map[string]string{},
		documentErrors: map[string]error{},
	}
	rows, err := r.q.QueryContext(
		r.ctx,
		`SELECT t.task_id, t.state, t.kind, t.revision, d.content
		 FROM tasks t
		 LEFT JOIN task_documents d ON d.task_id = t.task_id AND d.path = 'spec.md'
		 ORDER BY t.task_id`,
	)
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
		entry := Entry{
			TaskID:   id,
			State:    state,
			Path:     state + "/" + id,
			Document: state + "/" + id + "/spec.md",
			Kind:     kind,
			Version:  &Version{revision: rev},
		}
		if content == nil {
			b.documentErrors[id] = kanbanError("board.task_does_not_exist", id)
		} else if !utf8.Valid(content) {
			b.documentErrors[id] = kanbanError("board.task_document_is_not_valid_utf_8", "spec.md")
		} else {
			text, _ := normalizeLegacyCard(string(content))
			entry = attachSize(entry, text)
			entry.Version.authorization = authFrom(text)
			b.documents[id] = text
		}
		b.revisions[id] = rev
		b.Entries[id] = entry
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
	var content []byte
	err := r.q.QueryRowContext(
		r.ctx,
		`SELECT content FROM group_documents WHERE group_id = ? AND path = ?`,
		groupID, docPath,
	).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return content, true, nil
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
	_, err := tx.exec.ExecContext(
		tx.ctx,
		`INSERT INTO group_documents (group_id, path, content, updated_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(group_id, path) DO UPDATE SET content = excluded.content, updated_at = excluded.updated_at`,
		groupID, docPath, content, tx.nowText(),
	)
	return err
}

func (tx *Tx) DeleteGroupDocument(groupID, docPath string) (bool, error) {
	if err := validStoreGroupID(groupID); err != nil {
		return false, err
	}
	if err := validStoreDocumentPath(docPath); err != nil {
		return false, err
	}
	res, err := tx.exec.ExecContext(
		tx.ctx,
		`DELETE FROM group_documents WHERE group_id = ? AND path = ?`,
		groupID, docPath,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (tx *Tx) DeleteGroupPrefix(groupID, prefix string) (int, int64, error) {
	if err := validStoreGroupID(groupID); err != nil {
		return 0, 0, err
	}
	var count int
	var totalBytes int64
	if prefix == "" {
		if err := tx.q.QueryRowContext(
			tx.ctx,
			`SELECT COUNT(*), COALESCE(SUM(LENGTH(content)), 0) FROM group_documents WHERE group_id = ?`,
			groupID,
		).Scan(&count, &totalBytes); err != nil {
			return 0, 0, err
		}
		if count == 0 {
			return 0, 0, nil
		}
		if _, err := tx.exec.ExecContext(tx.ctx, `DELETE FROM group_documents WHERE group_id = ?`, groupID); err != nil {
			return 0, 0, err
		}
		return count, totalBytes, nil
	}
	escaped := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(prefix)
	if err := tx.q.QueryRowContext(
		tx.ctx,
		`SELECT COUNT(*), COALESCE(SUM(LENGTH(content)), 0) FROM group_documents WHERE group_id = ? AND path LIKE ? ESCAPE '\'`,
		groupID, escaped+"%",
	).Scan(&count, &totalBytes); err != nil {
		return 0, 0, err
	}
	if count == 0 {
		return 0, 0, nil
	}
	if _, err := tx.exec.ExecContext(
		tx.ctx,
		`DELETE FROM group_documents WHERE group_id = ? AND path LIKE ? ESCAPE '\'`,
		groupID, escaped+"%",
	); err != nil {
		return 0, 0, err
	}
	return count, totalBytes, nil
}

func (r *ReadTx) ListGroupDocuments(groupID, prefix string) ([]string, error) {
	if err := validStoreGroupID(groupID); err != nil {
		return nil, err
	}
	var rows *sql.Rows
	var err error
	if prefix == "" {
		rows, err = r.q.QueryContext(
			r.ctx,
			`SELECT path FROM group_documents WHERE group_id = ? ORDER BY path`,
			groupID,
		)
	} else {
		escaped := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(prefix)
		rows, err = r.q.QueryContext(
			r.ctx,
			`SELECT path FROM group_documents WHERE group_id = ? AND path LIKE ? ESCAPE '\' ORDER BY path`,
			groupID, escaped+"%",
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

func (r *ReadTx) ListGroupIDs() ([]string, error) {
	rows, err := r.q.QueryContext(r.ctx, `SELECT DISTINCT group_id FROM group_documents ORDER BY group_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func scanTaskRow(src interface{ Scan(...any) error }) (TaskRow, error) {
	var row TaskRow
	var revText, mode string
	var frozenInt, reqInt int
	err := src.Scan(
		&row.Summary.TaskID,
		&row.Summary.State,
		&row.StateRank,
		&row.Summary.Kind,
		&revText,
		&row.OperationID,
		&frozenInt,
		&row.Summary.Title,
		&row.Summary.Type,
		&row.Summary.Difficulty,
		&row.Summary.Risk,
		&row.Summary.Scale,
		&row.Summary.TaskGroup,
		&row.Summary.Submitter,
		&reqInt,
		&row.Summary.Assignee,
		&mode,
		&row.Summary.Owner,
		&row.Summary.Session,
		&row.Summary.Window,
		&row.Summary.CreatedAt,
		&row.Summary.StartedAt,
		&row.Summary.CompletedAt,
		&row.Summary.Time,
		&row.Summary.Result,
		&row.ClaimJSON,
	)
	if err != nil {
		return TaskRow{}, err
	}
	rev, err := parseUint64(revText)
	if err != nil {
		return TaskRow{}, err
	}
	row.Revision = rev
	row.ContractFrozen = frozenInt != 0
	row.Summary.Request = reqInt != 0
	row.Summary.DecisionMode = DecisionMode(mode)
	return row, nil
}

func (s *Store) ReadSnapshot(ctx context.Context, taskID string) (Snapshot, error) {
	var snap Snapshot
	err := s.Read(ctx, func(r *ReadTx) error {
		var e error
		snap, e = r.Snapshot(taskID)
		return e
	})
	return snap, err
}

func (s *Store) ListTasks(ctx context.Context, query TaskListQuery, after *TaskPosition) ([]TaskRow, bool, error) {
	var rows []TaskRow
	var more bool
	err := s.Read(ctx, func(r *ReadTx) error {
		var e error
		rows, more, e = r.ListTasks(query, after)
		return e
	})
	return rows, more, err
}

func (s *Store) TaskAccess(ctx context.Context, taskID string) (TaskAccess, bool, error) {
	var access TaskAccess
	var found bool
	err := s.Read(ctx, func(r *ReadTx) error {
		var e error
		access, found, e = r.TaskAccess(taskID)
		return e
	})
	return access, found, err
}

func (s *Store) EnsureResidualActivation(ctx context.Context) (ResidualActivation, error) {
	var out ResidualActivation
	err := s.Write(ctx, func(tx *Tx) error {
		var e error
		out, e = tx.EnsureResidualActivation()
		return e
	})
	return out, err
}

func (r *ReadTx) readGroupJSON(groupID, docPath string, out any) (bool, error) {
	data, found, err := r.ReadGroupDocument(groupID, docPath)
	if err != nil || !found {
		return found, err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return true, err
	}
	return true, nil
}

func (tx *Tx) putGroupJSON(groupID, docPath string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return tx.PutGroupDocument(groupID, docPath, append(data, '\n'))
}

func (r *ReadTx) GroupMembers(groupID string) ([]string, error) {
	rows, err := r.q.QueryContext(r.ctx, `SELECT task_id FROM tasks WHERE task_group = ? ORDER BY task_id`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, rows.Err()
}

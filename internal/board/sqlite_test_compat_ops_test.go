package board

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

func PrepareDispatch(root string, in DispatchInput) (Dispatch, error) {
	return storeWrite(root, func(tx *Tx) (Dispatch, error) { return tx.PrepareDispatchFull(in) })
}
func ReadDispatch(root, task, id string) (Dispatch, error) {
	return storeRead(root, func(r *ReadTx) (Dispatch, error) { return r.ReadDispatchFull(task, id) })
}
func BeginDispatchAttempt(root, task, id string, expected uint64, cardRev ...uint64) (Dispatch, error) {
	return storeWrite(root, func(tx *Tx) (Dispatch, error) { return tx.BeginDispatchAttemptFull(task, id, expected, cardRev...) })
}
func EndDispatch(root, task, id string, expected uint64, state DispatchState, reason string, decisions ...string) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.EndDispatchFull(task, id, expected, state, reason, decisions...) })
}
func SettleDispatch(root, task, id string, expected uint64) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.SettleDispatchFull(task, id, expected) })
}
func AuthorizeDispatchWrapUp(root, task, id string, expected uint64, author, reason string, exit WrapUpExitEvidence) (Dispatch, error) {
	return storeWrite(root, func(tx *Tx) (Dispatch, error) {
		return tx.AuthorizeDispatchWrapUpFull(task, id, expected, author, reason, exit)
	})
}
func ReauthorizeDispatch(root, task, id string, expected uint64, stopped ...WrapUpExitEvidence) (Dispatch, error) {
	return storeWrite(root, func(tx *Tx) (Dispatch, error) { return tx.ReauthorizeDispatchFull(task, id, expected, stopped) })
}
func ValidateDispatchEvidence(root, task, id string) error {
	return testStoreRead(root, func(r *ReadTx) error { return r.ValidateDispatchEvidence(task, id) })
}
func DispatchReviewRange(root, task string) (ReviewGitEdge, error) {
	return storeRead(root, func(r *ReadTx) (ReviewGitEdge, error) { return r.DispatchReviewRange(task) })
}
func ClaimCoordinator(_ context.Context, root string, r CoordinatorClaim) (CoordinatorCheckpoint, error) {
	return storeWrite(root, func(tx *Tx) (CoordinatorCheckpoint, error) { return tx.ClaimCoordinatorFull(r) })
}
func ReconcileCoordinator(ctx context.Context, root string, r CoordinatorReconcile, verify func(context.Context, CoordinatorGitFacts) error) (CoordinatorCheckpoint, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ids := make([]string, 0, len(r.Members))
	for id := range r.Members {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	if len(ids) == 0 {
		return CoordinatorCheckpoint{}, coordinatorError("members required")
	}
	var checked []checkedGitFact
	var collect, compare func(context.Context, CoordinatorGitFacts) error
	if verify != nil {
		collect = func(_ context.Context, f CoordinatorGitFacts) error {
			checked = append(checked, checkedGitFact{facts: f})
			return nil
		}
		compare = func(_ context.Context, f CoordinatorGitFacts) error {
			for _, v := range checked {
				if reflect.DeepEqual(v.facts, f) {
					return v.err
				}
			}
			return errGitFactsChanged
		}
	}
	if err := testStoreRead(root, func(rd *ReadTx) error {
		return rd.runBoardReadTxMutable(func(tx *Transaction) error {
			_, _, e := reconcileCheckpoint(ctx, tx, r, ids, &coordinatorPass{group: r.GroupID, verify: collect})
			return e
		})
	}); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	for i := range checked {
		checked[i].err = verify(ctx, checked[i].facts)
		if err := ctx.Err(); err != nil {
			return CoordinatorCheckpoint{}, err
		}
	}
	out, err := storeWrite(root, func(tx *Tx) (CoordinatorCheckpoint, error) {
		var cp CoordinatorCheckpoint
		err := tx.runBoardTx(func(btx *Transaction) error {
			pass := &coordinatorPass{group: r.GroupID, verify: compare}
			var changed bool
			var e error
			if cp, changed, e = reconcileCheckpoint(ctx, btx, r, ids, pass); e != nil {
				return e
			}
			for _, ev := range pass.evidence {
				if e = putWrapUpEvidence(btx, r.GroupID, ev); e != nil {
					return e
				}
			}
			if !changed {
				return nil
			}
			return putCheckpoint(btx, &cp)
		})
		return cp, err
	})
	if err != nil {
		return out, err
	}
	if allBlocked(out) {
		return out, &CoordinatorBlockedError{Group: out.GroupID, Reason: out.Members[out.BlockedMembers()[0]].Blocked.Reason}
	}
	return out, nil
}
func RecoverCoordinator(_ context.Context, root string, r CoordinatorRecover, observed uint64) (CoordinatorCheckpoint, error) {
	return storeWrite(root, func(tx *Tx) (CoordinatorCheckpoint, error) { return tx.RecoverCoordinatorFull(r, observed) })
}
func RemoveCoordinatorMember(_ context.Context, root string, r CoordinatorRemoveMember) (CoordinatorCheckpoint, error) {
	return storeWrite(root, func(tx *Tx) (CoordinatorCheckpoint, error) { return tx.RemoveCoordinatorMemberFull(r) })
}
func ReadCoordinatorCheckpoint(root, group string) (CoordinatorCheckpoint, error) {
	return storeRead(root, func(r *ReadTx) (CoordinatorCheckpoint, error) {
		var out CoordinatorCheckpoint
		err := r.runBoardReadTx(func(tx *Transaction) error {
			c, exists, e := readCheckpoint(tx, group)
			if e != nil {
				return e
			}
			if !exists {
				return os.ErrNotExist
			}
			out = c
			return nil
		})
		return out, err
	})
}
func BeginTaskStart(entry Entry, root string, in TaskStartInput) (Entry, error) {
	return storeWrite(root, func(tx *Tx) (Entry, error) { out, _, err := tx.BeginTaskStartEntry(entry, in); return out, err })
}
func ConfirmTaskStart(root string, entry Entry) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.ConfirmTaskStartEntry(entry) })
}
func ConfirmTaskStartSession(root string, entry Entry, before, after string) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.ConfirmTaskStartSessionEntry(entry, before, after) })
}
func BeginTakeover(root string, entry Entry, in TakeoverInput) (ExecutionResult, error) {
	return storeWrite(root, func(tx *Tx) (ExecutionResult, error) {
		out, _, err := tx.BeginTakeoverEntry(entry, in)
		return out, err
	})
}
func UnresolveExecution(root string, entry Entry, window, reason string) (ExecutionResult, error) {
	return storeWrite(root, func(tx *Tx) (ExecutionResult, error) { return tx.UnresolveExecutionEntry(entry, window, reason) })
}
func AdoptExecution(root string, observed Snapshot, decision string) (ExecutionResult, error) {
	return storeWrite(root, func(tx *Tx) (ExecutionResult, error) { return tx.AdoptExecutionEntry(observed, decision) })
}
func RecordExecutionWindow(root string, entry Entry, window, resolved string) (ExecutionResult, error) {
	return storeWrite(root, func(tx *Tx) (ExecutionResult, error) { return tx.RecordExecutionWindowEntry(entry, window, resolved) })
}
func RecordExecutionSession(_ context.Context, root string, entry Entry, before, after string) (ExecutionResult, error) {
	return storeWrite(root, func(tx *Tx) (ExecutionResult, error) { return tx.RecordExecutionSessionEntry(entry, before, after) })
}
func ReadExecutionStanding(root string, entry Entry) (ExecutionStanding, error) {
	return storeRead(root, func(r *ReadTx) (ExecutionStanding, error) { return r.ReadExecutionStandingEntry(entry) })
}
func BindExecutionCursor(root string, entry Entry) (ExecutionRecord, error) {
	return storeRead(root, func(r *ReadTx) (ExecutionRecord, error) { return r.BindExecutionCursor(entry) })
}
func CurrentExecution(root, task string) (ExecutionRecord, bool, error) {
	var rec ExecutionRecord
	var ok bool
	err := testStoreRead(root, func(r *ReadTx) error { var e error; rec, ok, e = r.CurrentExecutionFull(task); return e })
	return rec, ok, err
}
func ListResiduals(root string, filter ResidualFilter) ([]ResidualView, error) {
	return storeRead(root, func(r *ReadTx) ([]ResidualView, error) { return r.ListResiduals(filter) })
}
func ReadResidual(root, itemID string) (ResidualDetail, error) {
	return storeRead(root, func(r *ReadTx) (ResidualDetail, error) { return r.ReadResidual(itemID) })
}
func GroupEvidenceSettled(_ context.Context, root, group string) (GroupEvidenceSettlement, error) {
	return storeRead(root, func(r *ReadTx) (GroupEvidenceSettlement, error) { return r.GroupEvidenceSettlement(group) })
}
func CompactReviewRuns(root string, opts CompactionOptions) CompactionReport {
	s, err := testStoreForRoot(root)
	if err != nil {
		return CompactionReport{Err: err}
	}
	rep, _ := s.CompactReviewRuns(context.Background(), opts)
	return rep
}
func transactionCard(t *testing.T, root, slug string, large bool) Snapshot {
	t.Helper()
	path, err := NewTask(root, "chore", slug, "测试事务", "zh-CN", large)
	testassert.NoErr(t, err)

	return mustReadSnapshot(t, root, strings.TrimSuffix(filepath.Base(path), ".md"))
}
func transactionSnapshot(t *testing.T, root, id string) Snapshot {
	t.Helper()
	return mustReadSnapshot(t, root, id)
}
func readyText(s Snapshot) string {
	text := s.Text
	for _, h := range readySections {
		body, _ := SectionBody(text, h)
		value := "已确定的任务范围"
		if h == SectionAcceptanceCriteria {
			value = "- [ ] 验证任务行为"
		}
		text = strings.Replace(text, body, value, 1)
	}
	return strings.Replace(text, "## DISCUSSION", "## DISCUSSION\n\nSELF_REVIEW: 通过\nCARD_REVIEW: 通过", 1)
}
func updateSnapshot(t *testing.T, root string, s Snapshot, text string) {
	t.Helper()
	testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}))
}
func parseBoardTestPath(path string) (root, kind, scope, state, rel string, ok bool) {
	cleaned := filepath.ToSlash(filepath.Clean(path))
	if idx := strings.Index(cleaned, "/.kander/groups/"); idx >= 0 {
		root = filepath.FromSlash(cleaned[:idx])
		if group, r, hasRel := strings.Cut(cleaned[idx+len("/.kander/groups/"):], "/"); hasRel && group != "" && r != "" {
			return root, "group", group, "", r, true
		}
	}
	for _, st := range States {
		if idx := strings.LastIndex(cleaned, "/"+st+"/"); idx >= 0 {
			if taskID, r, hasRel := strings.Cut(cleaned[idx+len(st)+2:], "/"); hasRel && taskIDRe.MatchString(taskID) && r != "" {
				return filepath.FromSlash(cleaned[:idx]), "task", taskID, st, r, true
			}
		}
		if rest, has := strings.CutPrefix(cleaned, st+"/"); has {
			if root = os.Getenv(EnvBoardDir); root != "" {
				if taskID, r, hasRel := strings.Cut(rest, "/"); hasRel && taskIDRe.MatchString(taskID) && r != "" {
					return root, "task", taskID, st, r, true
				}
			}
		}
	}
	return "", "", "", "", "", false
}
func boardReadJSON[T any](t testing.TB, path string) T {
	t.Helper()
	var out T
	testassert.NoErr(t, json.Unmarshal([]byte(boardReadPath(t, path)), &out), "decode %s", path)

	return out
}
func boardWriteJSON(t testing.TB, path string, value any) {
	t.Helper()
	b, err := json.MarshalIndent(value, "", "  ")
	testassert.NoErr(t, err)

	boardWritePath(t, path, string(b)+"\n")
}
func boardStatErr(path string) error {
	if _, _, _, _, _, ok := parseBoardTestPath(path); ok {
		_, err := boardReadPathBytes(path)
		return err
	}
	_, err := os.Stat(path)
	return err
}
func boardReadPathBytes(path string) ([]byte, error) {
	if root, kind, scope, state, rel, ok := parseBoardTestPath(path); ok {
		var data []byte
		var found bool
		err := testStoreRead(root, func(r *ReadTx) error {
			var e error
			if kind == "group" {
				data, found, e = r.ReadGroupDocument(scope, rel)
				return e
			}
			row, rowFound, e := r.GetTaskRow(scope)
			if e != nil || !rowFound || row.Summary.State != state {
				found = false
				return e
			}
			data, found, e = r.ReadDocument(scope, rel)
			return e
		})
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, os.ErrNotExist
		}
		return data, nil
	}
	return os.ReadFile(path)
}
func boardReadPath(t testing.TB, path string) string {
	t.Helper()
	b, err := boardReadPathBytes(path)
	testassert.NoErr(t, err, "read %s", path)

	return string(b)
}
func boardWritePathBytes(path string, data []byte) error {
	if root, kind, scope, state, rel, ok := parseBoardTestPath(path); ok {
		return testStoreWrite(root, func(tx *Tx) error {
			if kind == "group" {
				return tx.PutGroupDocument(scope, rel, data)
			}
			if rel == "spec.md" {
				exists, err := tx.TaskExists(scope)
				if err != nil {
					return err
				}
				if !exists {
					return tx.PutTaskRaw(scope, state, 1, "test-seed", state != "backlog", string(data), "null")
				}
			}
			return tx.PutDocumentNoBump(scope, rel, data)
		})
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
func boardWritePath(t testing.TB, path, content string) {
	t.Helper()
	testassert.NoErr(t, boardWritePathBytes(path, []byte(content)), "write %s", path)
}
func boardWriteFile(path string, data []byte, _ os.FileMode) error {
	return boardWritePathBytes(path, data)
}
func boardRemovePath(path string) error {
	if root, kind, scope, _, rel, ok := parseBoardTestPath(path); ok {
		return testStoreWrite(root, func(tx *Tx) error {
			if kind == "group" {
				_, err := tx.DeleteGroupDocument(scope, rel)
				return err
			}
			_, err := tx.DeleteDocument(scope, rel)
			return err
		})
	}
	return os.Remove(path)
}
func parseBoardTaskDirPath(path string) (root, state, taskID string, ok bool) {
	cleaned := filepath.ToSlash(filepath.Clean(path))
	for _, st := range States {
		if idx := strings.LastIndex(cleaned, "/"+st+"/"); idx >= 0 {
			rest := cleaned[idx+len(st)+2:]
			if !strings.Contains(rest, "/") && taskIDRe.MatchString(rest) {
				return filepath.FromSlash(cleaned[:idx]), st, rest, true
			}
		}
	}
	return "", "", "", false
}
func boardRenamePath(oldPath, newPath string) error {
	if r1, _, id1, ok1 := parseBoardTaskDirPath(oldPath); ok1 {
		if r2, st2, id2, ok2 := parseBoardTaskDirPath(newPath); ok2 && r1 == r2 && id1 == id2 {
			return testStoreWrite(r1, func(tx *Tx) error {
				row, found, err := tx.GetTaskRow(id1)
				if err != nil {
					return err
				}
				if !found {
					return os.ErrNotExist
				}
				spec, _, err := tx.ReadDocument(id1, "spec.md")
				if err != nil {
					return err
				}
				return tx.PutTaskRaw(id1, st2, row.Revision, row.OperationID, row.ContractFrozen || st2 != "backlog", string(spec), row.ClaimJSON)
			})
		}
	}
	data, err := boardReadPathBytes(oldPath)
	if err != nil {
		return err
	}
	if err := boardWritePathBytes(newPath, data); err != nil {
		return err
	}
	return boardRemovePath(oldPath)
}
func boardPathExists(path string) bool { _, err := boardReadPathBytes(path); return err == nil }
func boardPathOrPrefixExists(path string) bool {
	if root, kind, scope, _, rel, ok := parseBoardTestPath(path); ok {
		if boardPathExists(path) {
			return true
		}
		var has bool
		_ = testStoreRead(root, func(r *ReadTx) error {
			prefix := strings.TrimSuffix(rel, "/") + "/"
			var paths []string
			var err error
			if kind == "group" {
				paths, err = r.ListGroupDocuments(scope, prefix)
			} else {
				paths, err = r.ListDocumentsWithPrefix(scope, prefix)
			}
			has = err == nil && len(paths) > 0
			return nil
		})
		return has
	}
	_, err := os.Lstat(path)
	return err == nil
}
func ExportSnapshot(dbPath string, states []string, includeMeta bool) (BoardExportSnapshot, error) {
	return ExportSnapshotContext(context.Background(), dbPath, states, includeMeta)
}
func WriteExportSnapshot(targetDir string, snap BoardExportSnapshot) error {
	absDir, err := filepath.Abs(targetDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absDir, 0o700); err != nil {
		return err
	}
	if fs.IsReparsePoint(absDir) {
		return kanbanError("board.board_path_component_must_not_be_a_symlink_reparse", absDir)
	}
	for _, st := range States {
		if err := fs.EnsurePrivateDirectory(absDir, filepath.Join(absDir, st), true); err != nil {
			return err
		}
	}
	for _, list := range [][]ExportFile{snap.TaskFiles, snap.SharedFiles, snap.MetaFiles} {
		for _, f := range list {
			dst := filepath.Join(absDir, filepath.FromSlash(f.Path))
			if err := fs.EnsurePrivateDirectory(absDir, filepath.Dir(dst), true); err != nil {
				return err
			}
			if err := fs.WriteBytesAtomicInherited(absDir, dst, f.Content, true); err != nil {
				return err
			}
		}
	}
	manifestBytes, err := json.MarshalIndent(snap.Manifest, "", "  ")
	if err != nil {
		return err
	}
	return fs.WriteBytesAtomicInherited(absDir, filepath.Join(absDir, "export-manifest.json"), append(manifestBytes, '\n'), true)
}

package boardtest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/dualface/kander/v2/internal/board"
)

var (
	storeMu    sync.Mutex
	storeCache = map[string]*board.Store{}
	runLockMu  sync.Mutex
	runLocks   = map[string]*sync.Mutex{}
	lockedRuns = map[string]bool{}
)

func StoreForRoot(root string) (*board.Store, error) {
	key := filepath.Clean(root)
	storeMu.Lock()
	defer storeMu.Unlock()
	if s, ok := storeCache[key]; ok {
		return s, nil
	}
	if err := os.MkdirAll(key, 0o755); err != nil {
		return nil, err
	}
	s, err := board.OpenStore(filepath.Join(key, board.ProjectStoreFilename))
	if err != nil {
		return nil, err
	}
	storeCache[key] = s
	return s, nil
}

func CloseRoot(root string) {
	key := filepath.Clean(root)
	storeMu.Lock()
	s, ok := storeCache[key]
	delete(storeCache, key)
	storeMu.Unlock()
	if ok && s != nil {
		_ = s.Close()
	}
}

func Write(root string, fn func(*board.Tx) error) error {
	s, err := StoreForRoot(root)
	if err != nil {
		return err
	}
	return s.Write(context.Background(), fn)
}

func Read(root string, fn func(*board.ReadTx) error) error {
	s, err := StoreForRoot(root)
	if err != nil {
		return err
	}
	return s.Read(context.Background(), fn)
}

func InitStorage(root string) error {
	_, err := StoreForRoot(root)
	return err
}

func NewTask(root, kind, slug, title, language string, large bool) (string, error) {
	var id string
	err := Write(root, func(tx *board.Tx) error {
		s, err := tx.NewTask(board.NewTaskInput{Kind: kind, Slug: slug, Title: title, Language: language, Large: large})
		if err != nil {
			return err
		}
		id = s.Entry.TaskID
		return nil
	})
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "backlog", id), nil
}

func ReadSnapshot(root, id string) (board.Snapshot, error) {
	var out board.Snapshot
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.Snapshot(id); return e })
	return out, err
}

func ReadDocument(root, id, name string) (string, error) {
	var out string
	err := Read(root, func(r *board.ReadTx) error {
		data, ok, e := r.ReadDocument(id, name)
		if e != nil {
			return e
		}
		if !ok {
			return os.ErrNotExist
		}
		out = string(data)
		return nil
	})
	return out, err
}

func PutDocumentRaw(root, id, name string, data []byte) error {
	return Write(root, func(tx *board.Tx) error { return tx.PutDocumentNoBump(id, name, data) })
}

func PutTaskRaw(root, id, state, spec string) error {
	return Write(root, func(tx *board.Tx) error {
		return tx.PutTaskRaw(id, state, 1, "test-seed", state != "backlog", spec, "null")
	})
}

func DeleteTask(root, id string) error {
	db, err := sql.Open("sqlite", filepath.Join(root, board.ProjectStoreFilename))
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		return err
	}
	if _, err := db.Exec(`DELETE FROM task_documents WHERE task_id = ?`, id); err != nil {
		return err
	}
	_, err = db.Exec(`DELETE FROM tasks WHERE task_id = ?`, id)
	return err
}

func Scan(root string) (board.Board, error) {
	var out board.Board
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.BoardView(); return e })
	return out, err
}

func LoadBoard(root string) (board.Board, error) { return Scan(root) }

func BoardPayloadContext(ctx context.Context, root string) (board.BoardView, error) {
	var out board.BoardView
	err := Read(root, func(r *board.ReadTx) error {
		rows, _, err := r.ListTasks(board.TaskListQuery{}, nil)
		if err != nil {
			return err
		}
		tasks := make([]board.TaskSummary, 0, len(rows))
		for _, row := range rows {
			tasks = append(tasks, row.Summary)
		}
		out = board.BoardView{GeneratedAt: time.Now().UTC().Format(time.RFC3339), Root: root, Tasks: tasks}
		return nil
	})
	return out, err
}

func UpdateDocument(root, id string, o board.UpdateOptions) error {
	return Write(root, func(tx *board.Tx) error { return tx.UpdateDocumentFull(id, o) })
}

func RollbackDocument(root string, entry board.Entry, text, state, reason string) error {
	return Write(root, func(tx *board.Tx) error { return tx.RollbackDocumentEntry(entry, text, state, reason) })
}

func MoveEntry(entry board.Entry, root, target string) (board.Entry, error) {
	return MoveWithOptions(entry, root, target, board.MoveOptions{})
}

func MoveWithOptions(entry board.Entry, root, target string, options board.MoveOptions) (board.Entry, error) {
	var out board.Entry
	err := Write(root, func(tx *board.Tx) error { var e error; out, e = tx.MoveEntry(entry, target, options); return e })
	return out, err
}

func BeginTaskStart(entry board.Entry, root string, in board.TaskStartInput) (board.Entry, error) {
	var out board.Entry
	err := Write(root, func(tx *board.Tx) error { var e error; out, _, e = tx.BeginTaskStartEntry(entry, in); return e })
	return out, err
}

func ConfirmTaskStart(root string, entry board.Entry) error {
	return Write(root, func(tx *board.Tx) error { return tx.ConfirmTaskStartEntry(entry) })
}

func ConfirmTaskStartSession(root string, entry board.Entry, before, after string) error {
	return Write(root, func(tx *board.Tx) error { return tx.ConfirmTaskStartSessionEntry(entry, before, after) })
}

func RecordExecutionWindow(root string, entry board.Entry, window, resolved string) (board.ExecutionResult, error) {
	var out board.ExecutionResult
	err := Write(root, func(tx *board.Tx) error {
		var e error
		out, e = tx.RecordExecutionWindowEntry(entry, window, resolved)
		return e
	})
	return out, err
}

func CurrentExecution(root, task string) (board.ExecutionRecord, bool, error) {
	var rec board.ExecutionRecord
	var ok bool
	err := Read(root, func(r *board.ReadTx) error { var e error; rec, ok, e = r.CurrentExecutionFull(task); return e })
	return rec, ok, err
}

func LockReviewRun(root, id string) (func() error, error) {
	key := filepath.Clean(root) + "::" + id
	runLockMu.Lock()
	mu := runLocks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		runLocks[key] = mu
	}
	runLockMu.Unlock()
	mu.Lock()
	runLockMu.Lock()
	lockedRuns[key] = true
	runLockMu.Unlock()
	return func() error {
		runLockMu.Lock()
		delete(lockedRuns, key)
		runLockMu.Unlock()
		mu.Unlock()
		return nil
	}, nil
}

func ReviewStaging(root, id string) (string, error) {
	dir := filepath.Join(root, ".kander-staging", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for _, name := range []string{"output.raw", "stdout.log", "error.log"} {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				return "", err
			}
		}
	}
	return dir, nil
}

func LookupReviewRun(root, id string) (board.ReviewRun, bool, error) {
	var out board.ReviewRun
	var ok bool
	err := Read(root, func(r *board.ReadTx) error { var e error; out, ok, e = r.LookupReviewRun(id); return e })
	return out, ok, err
}

func ReadReviewRun(root, id string) (board.ReviewRun, error) {
	var out board.ReviewRun
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.ReadReviewRun(id); return e })
	return out, err
}

func ReadReviewBatch(root, id string) (board.ReviewBatch, error) {
	var out board.ReviewBatch
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.ReadReviewBatch(id); return e })
	return out, err
}

func ReadReviewPlan(root, id string) (board.ReviewPlan, error) {
	var out board.ReviewPlan
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.ReadReviewPlan(id); return e })
	return out, err
}

func ReadReviewBatchView(root, id string) (board.ReviewBatchView, error) {
	var out board.ReviewBatchView
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.ReadReviewBatchView(id); return e })
	return out, err
}

func CreateReviewPlan(root string, p board.ReviewPlan) error {
	return Write(root, func(tx *board.Tx) error { return tx.CreateReviewPlanFull(p, nil) })
}

func CreateHistoricalReviewPlan(root string, p board.ReviewPlan) error {
	return Write(root, func(tx *board.Tx) error { return tx.CreateHistoricalReviewPlan(p) })
}

func ExtendReviewPlan(root string, x board.ReviewPlanExtension) error {
	return Write(root, func(tx *board.Tx) error { return tx.ExtendReviewPlanFull(x, nil) })
}

func ReviewBatchResolutionEdges(root string, x board.ReviewPlanExtension) ([]board.ReviewGitEdge, error) {
	var out []board.ReviewGitEdge
	err := Read(root, func(r *board.ReadTx) error {
		facts, err := r.ReviewBatchResolutionFacts(x)
		if err != nil {
			return err
		}
		out = facts.Edges
		return nil
	})
	return out, err
}

func ResolveReviewBatch(root string, x board.ReviewPlanExtension, git board.ReviewResolutionGit) error {
	return Write(root, func(tx *board.Tx) error { return tx.ResolveReviewBatch(x, git) })
}

func PrepareReviewRun(root string, input board.ReviewInput, requirements map[string]string, advance *board.ReviewAdvance, originals map[string][]byte, version string) (board.ReviewRun, bool, error) {
	var out board.ReviewRun
	var fresh bool
	err := Write(root, func(tx *board.Tx) error {
		var e error
		out, fresh, e = tx.PrepareReviewRunFull(input, requirements, nil, advance, originals, version)
		return e
	})
	return out, fresh, err
}

func UpdateReviewRun(root string, run board.ReviewRun) error {
	return Write(root, func(tx *board.Tx) error { _, err := tx.UpdateReviewRunFull(run); return err })
}

func StoreReviewArtifact(root, id, name string, data []byte) error {
	return Write(root, func(tx *board.Tx) error { return tx.StoreReviewArtifactFull(id, name, data) })
}

func FinalizeReviewRun(root string, run board.ReviewRun, report []byte) (board.ReviewRun, error) {
	var out board.ReviewRun
	err := Write(root, func(tx *board.Tx) error {
		files := map[string][]byte{}
		if dir := filepath.Join(root, ".kander-staging", run.RunID); dir != "" {
			if entries, err := os.ReadDir(dir); err == nil {
				for _, e := range entries {
					if e.IsDir() {
						continue
					}
					if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil {
						files[e.Name()] = b
					}
				}
			}
		}
		var e error
		out, e = tx.FinalizeUploadedReview(run, report, files)
		return e
	})
	return out, err
}

func PublishReviewRun(root, id string) (board.ReviewRun, map[string]error, error) {
	var out board.ReviewRun
	err := Write(root, func(tx *board.Tx) error { var e error; out, e = tx.PublishReviewRunFull(id); return e })
	return out, map[string]error{}, err
}

func ReadReviewOriginal(root, id, name string) ([]byte, error) {
	var out []byte
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.ReadReviewOriginalFull(id, name); return e })
	return out, err
}

func ReadReviewInput(root, id, name string) ([]byte, error) {
	var out []byte
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.ReadReviewInputFull(id, name); return e })
	return out, err
}

func ReviewIncrementalContext(root, id string) ([]byte, error) {
	var out []byte
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.ReviewIncrementalContext(id); return e })
	return out, err
}

func ReviewRemainingMembers(root string, ids []string) ([]string, error) {
	var out []string
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.ReviewRemainingMembers(ids); return e })
	return out, err
}

func ReviewPublicationComplete(root, id string) error {
	return Read(root, func(r *board.ReadTx) error { return r.ReviewPublicationComplete(id) })
}

func ReviewNeedsInterpretation(root, id string) (bool, error) {
	var out bool
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.ReviewNeedsInterpretation(id); return e })
	return out, err
}

func ReviewRunCompacted(root, id string) (bool, error) {
	var out bool
	err := Read(root, func(r *board.ReadTx) error {
		_, ok, e := r.ReadGroupDocument("00000000-prune-control", "compactions/"+id+".json")
		out = ok
		return e
	})
	return out, err
}

func AssignReviewFindings(root string, a board.ReviewAssignment) error {
	return Write(root, func(tx *board.Tx) error { return tx.AssignReviewFindings(a) })
}

func SubmitReviewDisposition(root string, d board.ReviewDisposition, expected uint64) error {
	return Write(root, func(tx *board.Tx) error { return tx.SubmitReviewDispositionFull(d, expected) })
}

func PublishReviewDisposition(root, batchID string) (board.ReviewBatchView, error) {
	var out board.ReviewBatchView
	err := Write(root, func(tx *board.Tx) error { var e error; out, e = tx.PublishReviewDisposition(batchID); return e })
	return out, err
}

func MapLegacyReview(root string, m board.LegacyFindingMap) error {
	return Write(root, func(tx *board.Tx) error { return tx.MapLegacyReview(m) })
}

func InterpretReview(root string, m board.ReviewInterpretation) error {
	return Write(root, func(tx *board.Tx) error { return tx.InterpretReviewFull(m) })
}

func AdvanceReviewBatch(root string, x board.ReviewBatchAdvance) error {
	return Write(root, func(tx *board.Tx) error { return tx.AdvanceReviewBatchFull(x) })
}

func CloseReviewBatch(root string, req board.ReviewCloseRequest, ev board.ReviewGitEvidence) (board.ReviewClosure, error) {
	var out board.ReviewClosure
	err := Write(root, func(tx *board.Tx) error { var e error; out, e = tx.CloseReviewBatchFull(req, ev); return e })
	return out, err
}

func ReviewTaskProgress(root, id string) (board.ReviewProgress, error) {
	var out board.ReviewProgress
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.ReviewTaskProgress(id); return e })
	return out, err
}

func CheckReviewGate(root string, ids []string) []board.Problem {
	var out []board.Problem
	_ = Read(root, func(r *board.ReadTx) error {
		out = r.CheckReviewGate(ids)
		return nil
	})
	return out
}

func PrepareDispatch(root string, in board.DispatchInput) (board.Dispatch, error) {
	var out board.Dispatch
	err := Write(root, func(tx *board.Tx) error { var e error; out, e = tx.PrepareDispatchFull(in); return e })
	return out, err
}

func ReadDispatch(root, task, id string) (board.Dispatch, error) {
	var out board.Dispatch
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = r.ReadDispatchFull(task, id); return e })
	return out, err
}

func BeginDispatchAttempt(root, task, id string, expected uint64, cardRev ...uint64) (board.Dispatch, error) {
	var out board.Dispatch
	err := Write(root, func(tx *board.Tx) error {
		var e error
		out, e = tx.BeginDispatchAttemptFull(task, id, expected, cardRev...)
		return e
	})
	return out, err
}

func EndDispatch(root, task, id string, expected uint64, state board.DispatchState, reason string, decisions ...string) error {
	return Write(root, func(tx *board.Tx) error { return tx.EndDispatchFull(task, id, expected, state, reason, decisions...) })
}

func ReauthorizeDispatch(root, task, id string, expected uint64, stopped ...board.WrapUpExitEvidence) (board.Dispatch, error) {
	var out board.Dispatch
	err := Write(root, func(tx *board.Tx) error {
		var e error
		out, e = tx.ReauthorizeDispatchFull(task, id, expected, stopped)
		return e
	})
	return out, err
}

func ClaimCoordinator(_ context.Context, root string, r board.CoordinatorClaim) (board.CoordinatorCheckpoint, error) {
	var out board.CoordinatorCheckpoint
	err := Write(root, func(tx *board.Tx) error { var e error; out, e = tx.ClaimCoordinatorFull(r); return e })
	return out, err
}

func ReconcileCoordinator(_ context.Context, root string, r board.CoordinatorReconcile, verify func(context.Context, board.CoordinatorGitFacts) error) (board.CoordinatorCheckpoint, error) {
	var out board.CoordinatorCheckpoint
	var blockedErr error
	err := Write(root, func(tx *board.Tx) error {
		var e error
		out, e = tx.ReconcileCoordinatorFull(r, verify)
		var blocked *board.CoordinatorBlockedError
		if errors.As(e, &blocked) {
			blockedErr = e
			return nil
		}
		return e
	})
	if err != nil {
		return out, err
	}
	return out, blockedErr
}

func RecoverCoordinator(_ context.Context, root string, r board.CoordinatorRecover, observed uint64) (board.CoordinatorCheckpoint, error) {
	var out board.CoordinatorCheckpoint
	err := Write(root, func(tx *board.Tx) error { var e error; out, e = tx.RecoverCoordinatorFull(r, observed); return e })
	return out, err
}

func ReadCoordinatorCheckpoint(root, group string) (board.CoordinatorCheckpoint, error) {
	var out board.CoordinatorCheckpoint
	err := Read(root, func(r *board.ReadTx) error {
		c, found, err := r.LookupCoordinatorCheckpoint(group)
		if err != nil {
			return err
		}
		if !found {
			return os.ErrNotExist
		}
		out = c
		return nil
	})
	return out, err
}

func ReadCardFile(root string, entry board.Entry, name string) ([]byte, bool, error) {
	var data []byte
	var ok bool
	err := Read(root, func(r *board.ReadTx) error { var e error; data, ok, e = r.ReadDocument(entry.TaskID, name); return e })
	return data, ok, err
}

func ExportV1Dir(ctx context.Context, root, outDir string) error {
	s, err := StoreForRoot(root)
	if err != nil {
		return err
	}
	for _, st := range board.States {
		if err := os.MkdirAll(filepath.Join(outDir, st), 0o755); err != nil {
			return err
		}
	}
	return s.Read(ctx, func(r *board.ReadTx) error {
		rows, _, err := r.ListTasks(board.TaskListQuery{}, nil)
		if err != nil {
			return err
		}
		for _, row := range rows {
			id := row.Summary.TaskID
			docs, err := r.ListDocuments(id)
			if err != nil {
				return err
			}
			for _, doc := range docs {
				b, ok, err := r.ReadDocument(id, doc)
				if err != nil || !ok {
					if err != nil {
						return err
					}
					continue
				}
				dst := filepath.Join(outDir, row.Summary.State, id, filepath.FromSlash(doc))
				if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(dst, b, 0o600); err != nil {
					return err
				}
			}
		}
		for _, groupID := range []string{"00000000-review-archive-group", "00000000-prune-group", "00000000-start-group", "00000000-dispatch-group", "00000000-coordinator-group"} {
			names, err := r.ListGroupDocuments(groupID, "")
			if err != nil {
				return err
			}
			for _, name := range names {
				b, ok, err := r.ReadGroupDocument(groupID, name)
				if err != nil || !ok {
					if err != nil {
						return err
					}
					continue
				}
				dst := filepath.Join(outDir, ".kander", "groups", groupID, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
					return err
				}
				if err := os.WriteFile(dst, b, 0o600); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func ReadExecutionView(root, task string) (board.ExecutionView, error) {
	var out board.ExecutionView
	err := Read(root, func(r *board.ReadTx) error {
		rec, exists, err := r.CurrentExecutionFull(task)
		if err != nil {
			return err
		}
		out = board.ExecutionView{Exists: exists, Stored: exists, Record: rec}
		return nil
	})
	return out, err
}

func RecordExecutionProcess(root, task string, process board.ExecutionProcess) error {
	return Write(root, func(tx *board.Tx) error {
		rec, exists, err := tx.CurrentExecutionFull(task)
		if err != nil {
			return err
		}
		if !exists {
			return errors.New("missing execution record")
		}
		rec.Process = &process
		data, err := json.MarshalIndent(rec, "", "  ")
		if err != nil {
			return err
		}
		return tx.PutGroupDocument("00000000-start-group", task+"/current.json", append(data, '\n'))
	})
}

func SortedTaskIDs(root string) ([]string, error) {
	var ids []string
	err := Read(root, func(r *board.ReadTx) error {
		rows, _, err := r.ListTasks(board.TaskListQuery{}, nil)
		if err != nil {
			return err
		}
		for _, row := range rows {
			ids = append(ids, row.Summary.TaskID)
		}
		slices.Sort(ids)
		return nil
	})
	return ids, err
}

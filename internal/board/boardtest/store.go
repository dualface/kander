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
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
)

var (
	storeMu    sync.Mutex
	boundRoots = map[string]int{}
	storeCache = map[string]*board.Store{}
	rootLockMu sync.Mutex
	rootLocks  = map[string]*sync.Mutex{}
	runLockMu  sync.Mutex
	runLocks   = map[string]*sync.Mutex{}
	lockedRuns = map[string]bool{}
)

func lockRoot(root string) func() {
	key := filepath.Clean(root)
	rootLockMu.Lock()
	mu := rootLocks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		rootLocks[key] = mu
	}
	rootLockMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func BindCleanup(tb testing.TB, root string) {
	tb.Helper()
	key := filepath.Clean(root)
	storeMu.Lock()
	boundRoots[key]++
	storeMu.Unlock()
	tb.Cleanup(func() {
		unlock := lockRoot(key)
		defer unlock()
		storeMu.Lock()
		boundRoots[key]--
		var s *board.Store
		if boundRoots[key] <= 0 {
			delete(boundRoots, key)
			s = storeCache[key]
			delete(storeCache, key)
		}
		storeMu.Unlock()
		if s != nil {
			_ = s.Close()
		}
	})
}

func StoreForRoot(root string) (*board.Store, error) {
	key := filepath.Clean(root)
	if err := os.MkdirAll(key, 0o755); err != nil {
		return nil, err
	}
	return board.OpenStore(filepath.Join(key, board.ProjectStoreFilename))
}

func withRootStore(root string, fn func(*board.Store) error) error {
	key := filepath.Clean(root)
	unlock := lockRoot(key)
	defer unlock()
	storeMu.Lock()
	bound := boundRoots[key] > 0
	cached := storeCache[key]
	storeMu.Unlock()
	if cached != nil {
		return fn(cached)
	}
	s, err := StoreForRoot(key)
	if err != nil {
		return err
	}
	if bound {
		storeMu.Lock()
		if boundRoots[key] > 0 {
			storeCache[key] = s
			storeMu.Unlock()
			return fn(s)
		}
		storeMu.Unlock()
	}
	runErr := fn(s)
	closeErr := s.Close()
	if runErr != nil {
		return runErr
	}
	return closeErr
}

func Write(root string, fn func(*board.Tx) error) error {
	return withRootStore(root, func(s *board.Store) error {
		return s.Write(context.Background(), fn)
	})
}

func Read(root string, fn func(*board.ReadTx) error) error {
	return withRootStore(root, func(s *board.Store) error {
		return s.Read(context.Background(), fn)
	})
}

func readVal[T any](root string, fn func(*board.ReadTx) (T, error)) (T, error) {
	var out T
	err := Read(root, func(r *board.ReadTx) error { var e error; out, e = fn(r); return e })
	return out, err
}

func writeVal[T any](root string, fn func(*board.Tx) (T, error)) (T, error) {
	var out T
	err := Write(root, func(tx *board.Tx) error { var e error; out, e = fn(tx); return e })
	return out, err
}

func InitStorage(root string) error {
	return withRootStore(root, func(*board.Store) error { return nil })
}

func NewTask(root, kind, slug, title, language string, large bool) (string, error) {
	id, err := writeVal(root, func(tx *board.Tx) (string, error) {
		s, err := tx.NewTask(board.NewTaskInput{Kind: kind, Slug: slug, Title: title, Language: language, Large: large})
		return s.Entry.TaskID, err
	})
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "backlog", id), nil
}

func ReadSnapshot(root, id string) (board.Snapshot, error) {
	return readVal(root, func(r *board.ReadTx) (board.Snapshot, error) { return r.Snapshot(id) })
}

func ReadDocument(root, id, name string) (string, error) {
	return readVal(root, func(r *board.ReadTx) (string, error) {
		data, ok, err := r.ReadDocument(id, name)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", os.ErrNotExist
		}
		return string(data), nil
	})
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
	unlock := lockRoot(root)
	defer unlock()
	db, err := sql.Open("sqlite", filepath.Join(root, board.ProjectStoreFilename))
	if err != nil {
		return err
	}
	defer db.Close()
	for _, stmt := range []string{`PRAGMA foreign_keys = ON`, `DELETE FROM task_documents WHERE task_id = ?`, `DELETE FROM tasks WHERE task_id = ?`} {
		var execErr error
		if stmt[0] == 'P' {
			_, execErr = db.Exec(stmt)
		} else {
			_, execErr = db.Exec(stmt, id)
		}
		if execErr != nil {
			return execErr
		}
	}
	return nil
}

func Scan(root string) (board.Board, error) {
	return readVal(root, func(r *board.ReadTx) (board.Board, error) { return r.BoardView() })
}

func LoadBoard(root string) (board.Board, error) { return Scan(root) }

func BoardPayloadContext(_ context.Context, root string) (board.BoardView, error) {
	return readVal(root, func(r *board.ReadTx) (board.BoardView, error) {
		rows, _, err := r.ListTasks(board.TaskListQuery{}, nil)
		if err != nil {
			return board.BoardView{}, err
		}
		tasks := make([]board.TaskSummary, len(rows))
		for i, row := range rows {
			tasks[i] = row.Summary
		}
		return board.BoardView{GeneratedAt: time.Now().UTC().Format(time.RFC3339), Root: root, Tasks: tasks}, nil
	})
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
	return writeVal(root, func(tx *board.Tx) (board.Entry, error) { return tx.MoveEntry(entry, target, options) })
}

func BeginTaskStart(entry board.Entry, root string, in board.TaskStartInput) (board.Entry, error) {
	return writeVal(root, func(tx *board.Tx) (board.Entry, error) { e, _, err := tx.BeginTaskStartEntry(entry, in); return e, err })
}

func ConfirmTaskStart(root string, entry board.Entry) error {
	return Write(root, func(tx *board.Tx) error { return tx.ConfirmTaskStartEntry(entry) })
}

func ConfirmTaskStartSession(root string, entry board.Entry, before, after string) error {
	return Write(root, func(tx *board.Tx) error { return tx.ConfirmTaskStartSessionEntry(entry, before, after) })
}

func RecordExecutionWindow(root string, entry board.Entry, window, resolved string) (board.ExecutionResult, error) {
	return writeVal(root, func(tx *board.Tx) (board.ExecutionResult, error) {
		return tx.RecordExecutionWindowEntry(entry, window, resolved)
	})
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
	return readVal(root, func(r *board.ReadTx) (board.ReviewRun, error) { return r.ReadReviewRun(id) })
}

func ReadReviewBatch(root, id string) (board.ReviewBatch, error) {
	return readVal(root, func(r *board.ReadTx) (board.ReviewBatch, error) { return r.ReadReviewBatch(id) })
}

func ReadReviewPlan(root, id string) (board.ReviewPlan, error) {
	return readVal(root, func(r *board.ReadTx) (board.ReviewPlan, error) { return r.ReadReviewPlan(id) })
}

func ReadReviewBatchView(root, id string) (board.ReviewBatchView, error) {
	return readVal(root, func(r *board.ReadTx) (board.ReviewBatchView, error) { return r.ReadReviewBatchView(id) })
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
	return readVal(root, func(r *board.ReadTx) ([]board.ReviewGitEdge, error) {
		facts, err := r.ReviewBatchResolutionFacts(x)
		return facts.Edges, err
	})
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
	return writeVal(root, func(tx *board.Tx) (board.ReviewRun, error) {
		files := map[string][]byte{}
		if dir := filepath.Join(root, ".kander-staging", run.RunID); dir != "" {
			if entries, err := os.ReadDir(dir); err == nil {
				for _, e := range entries {
					if !e.IsDir() {
						if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil {
							files[e.Name()] = b
						}
					}
				}
			}
		}
		return tx.FinalizeUploadedReview(run, report, files)
	})
}

func PublishReviewRun(root, id string) (board.ReviewRun, map[string]error, error) {
	out, err := writeVal(root, func(tx *board.Tx) (board.ReviewRun, error) { return tx.PublishReviewRunFull(id) })
	return out, map[string]error{}, err
}

func ReadReviewOriginal(root, id, name string) ([]byte, error) {
	return readVal(root, func(r *board.ReadTx) ([]byte, error) { return r.ReadReviewOriginalFull(id, name) })
}

func ReadReviewInput(root, id, name string) ([]byte, error) {
	return readVal(root, func(r *board.ReadTx) ([]byte, error) { return r.ReadReviewInputFull(id, name) })
}

func ReviewIncrementalContext(root, id string) ([]byte, error) {
	return readVal(root, func(r *board.ReadTx) ([]byte, error) { return r.ReviewIncrementalContext(id) })
}

func ReviewRemainingMembers(root string, ids []string) ([]string, error) {
	return readVal(root, func(r *board.ReadTx) ([]string, error) { return r.ReviewRemainingMembers(ids) })
}

func ReviewPublicationComplete(root, id string) error {
	return Read(root, func(r *board.ReadTx) error { return r.ReviewPublicationComplete(id) })
}

func ReviewNeedsInterpretation(root, id string) (bool, error) {
	return readVal(root, func(r *board.ReadTx) (bool, error) { return r.ReviewNeedsInterpretation(id) })
}

func ReviewRunCompacted(root, id string) (bool, error) {
	return readVal(root, func(r *board.ReadTx) (bool, error) {
		_, ok, err := r.ReadGroupDocument("00000000-prune-control", "compactions/"+id+".json")
		return ok, err
	})
}

func AssignReviewFindings(root string, a board.ReviewAssignment) error {
	return Write(root, func(tx *board.Tx) error { return tx.AssignReviewFindings(a) })
}

func SubmitReviewDisposition(root string, d board.ReviewDisposition, expected uint64) error {
	return Write(root, func(tx *board.Tx) error { return tx.SubmitReviewDispositionFull(d, expected) })
}

func PublishReviewDisposition(root, batchID string) (board.ReviewBatchView, error) {
	return writeVal(root, func(tx *board.Tx) (board.ReviewBatchView, error) { return tx.PublishReviewDisposition(batchID) })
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
	return writeVal(root, func(tx *board.Tx) (board.ReviewClosure, error) { return tx.CloseReviewBatchFull(req, ev) })
}

func ReviewTaskProgress(root, id string) (board.ReviewProgress, error) {
	return readVal(root, func(r *board.ReadTx) (board.ReviewProgress, error) { return r.ReviewTaskProgress(id) })
}

func CheckReviewGate(root string, ids []string) []board.Problem {
	out, _ := readVal(root, func(r *board.ReadTx) ([]board.Problem, error) { return r.CheckReviewGate(ids), nil })
	return out
}

func PrepareDispatch(root string, in board.DispatchInput) (board.Dispatch, error) {
	return writeVal(root, func(tx *board.Tx) (board.Dispatch, error) { return tx.PrepareDispatchFull(in) })
}

func ReadDispatch(root, task, id string) (board.Dispatch, error) {
	return readVal(root, func(r *board.ReadTx) (board.Dispatch, error) { return r.ReadDispatchFull(task, id) })
}

func BeginDispatchAttempt(root, task, id string, expected uint64, cardRev ...uint64) (board.Dispatch, error) {
	return writeVal(root, func(tx *board.Tx) (board.Dispatch, error) {
		return tx.BeginDispatchAttemptFull(task, id, expected, cardRev...)
	})
}

func EndDispatch(root, task, id string, expected uint64, state board.DispatchState, reason string, decisions ...string) error {
	return Write(root, func(tx *board.Tx) error { return tx.EndDispatchFull(task, id, expected, state, reason, decisions...) })
}

func ReauthorizeDispatch(root, task, id string, expected uint64, stopped ...board.WrapUpExitEvidence) (board.Dispatch, error) {
	return writeVal(root, func(tx *board.Tx) (board.Dispatch, error) {
		return tx.ReauthorizeDispatchFull(task, id, expected, stopped)
	})
}

func ClaimCoordinator(_ context.Context, root string, r board.CoordinatorClaim) (board.CoordinatorCheckpoint, error) {
	return writeVal(root, func(tx *board.Tx) (board.CoordinatorCheckpoint, error) { return tx.ClaimCoordinatorFull(r) })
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
	return writeVal(root, func(tx *board.Tx) (board.CoordinatorCheckpoint, error) { return tx.RecoverCoordinatorFull(r, observed) })
}

func ReadCoordinatorCheckpoint(root, group string) (board.CoordinatorCheckpoint, error) {
	return readVal(root, func(r *board.ReadTx) (board.CoordinatorCheckpoint, error) {
		c, found, err := r.LookupCoordinatorCheckpoint(group)
		if err != nil {
			return board.CoordinatorCheckpoint{}, err
		}
		if !found {
			return board.CoordinatorCheckpoint{}, os.ErrNotExist
		}
		return c, nil
	})
}

func ReadCardFile(root string, entry board.Entry, name string) ([]byte, bool, error) {
	var data []byte
	var ok bool
	err := Read(root, func(r *board.ReadTx) error { var e error; data, ok, e = r.ReadDocument(entry.TaskID, name); return e })
	return data, ok, err
}

func ExportV1Dir(ctx context.Context, root, outDir string) error {
	for _, st := range board.States {
		if err := os.MkdirAll(filepath.Join(outDir, st), 0o755); err != nil {
			return err
		}
	}
	writeOut := func(dst string, dirMode os.FileMode, b []byte) error {
		if err := os.MkdirAll(filepath.Dir(dst), dirMode); err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	}
	return withRootStore(root, func(s *board.Store) error {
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
					if err != nil {
						return err
					}
					if ok {
						if err := writeOut(filepath.Join(outDir, row.Summary.State, id, filepath.FromSlash(doc)), 0o755, b); err != nil {
							return err
						}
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
					if err != nil {
						return err
					}
					if ok {
						if err := writeOut(filepath.Join(outDir, ".kander", "groups", groupID, filepath.FromSlash(name)), 0o700, b); err != nil {
							return err
						}
					}
				}
			}
			return nil
		})
	})
}

func ReadExecutionView(root, task string) (board.ExecutionView, error) {
	return readVal(root, func(r *board.ReadTx) (board.ExecutionView, error) {
		rec, exists, err := r.CurrentExecutionFull(task)
		return board.ExecutionView{Exists: exists, Stored: exists, Record: rec}, err
	})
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
	return readVal(root, func(r *board.ReadTx) ([]string, error) {
		rows, _, err := r.ListTasks(board.TaskListQuery{}, nil)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i] = row.Summary.TaskID
		}
		slices.Sort(ids)
		return ids, nil
	})
}

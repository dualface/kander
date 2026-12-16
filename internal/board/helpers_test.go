package board

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func openMemStore(t testing.TB, clock ...time.Time) *Store {
	t.Helper()
	store, err := OpenMemory()
	testassert.NoErr(t, err, "OpenMemory")

	if len(clock) > 0 {
		ts := clock[0]
		store.WithClock(func() time.Time { return ts })
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func mustStoreWrite(t testing.TB, s *Store, fn func(*Tx) error) {
	t.Helper()
	testassert.NoErr(t, s.Write(t.Context(), fn))
}

func mustStoreRead(t testing.TB, s *Store, fn func(*ReadTx) error) {
	t.Helper()
	testassert.NoErr(t, s.Read(t.Context(), fn))
}

func memBoard(t *testing.T) string {
	t.Helper()
	root := fmt.Sprintf("/mem-board/%d", memoryStoreSeq.Add(1))
	t.Cleanup(func() { closeTestStoreForRoot(root) })
	return root
}

func fixtureWrite(root string, entry Entry, text string) error {
	if entry.Version == nil {
		return kanbanError("board.transaction_conflict", entry.TaskID)
	}
	entry.Version.mu.Lock()
	defer entry.Version.mu.Unlock()
	err := WithTransaction(root, LockScope{Tasks: []string{entry.TaskID}}, func(tx *Transaction) error {
		s, err := tx.Expect(entry.TaskID, entry.State, entry.Version.revision)
		if err != nil {
			return err
		}
		if err = tx.requireExecution(s, entry.Version.authorization, false); err != nil {
			return err
		}
		if err = tx.requireFullExecution(s); err != nil {
			return err
		}
		if authFrom(text) != authFrom(s.Text) {
			return dispatchError(entry.TaskID)
		}
		return tx.Put(entry.TaskID, "spec.md", text)
	})
	if err == nil {
		entry.Version.revision++
	}
	return err
}

func reportCard(err error) int {
	if err != nil {
		fmt.Fprintf(os.Stderr, "kander: %s\n", err)
		return 1
	}
	return 0
}

func newCard(kind, slug, title string, large bool) int {
	return newCardIn(kind, slug, title, "", large)
}

func newCardIn(kind, slug, title, language string, large bool) int {
	root, err := BoardRoot()
	if err != nil {
		return reportCard(err)
	}
	if language == "" {
		cfg, err := config.Load(false)
		if err != nil {
			return reportCard(err)
		}
		language = cfg.AgentLanguage
	}
	if language, err = config.ValidateAgentLanguage(language); err != nil {
		return reportCard(err)
	}
	target, err := NewTask(root, kind, slug, title, language, large)
	if err == nil {
		fmt.Println(target)
	}
	return reportCard(err)
}

func moveCard(id, state string) int { return moveCardWith(id, state, MoveOptions{}) }

func moveCardWith(id, state string, options MoveOptions) int {
	root, err := BoardRoot()
	if err != nil {
		return reportCard(err)
	}
	loaded, err := LoadBoard(root)
	if err != nil {
		return reportCard(err)
	}
	entry, err := Locate(loaded, id)
	if err != nil {
		return reportCard(err)
	}
	moved, err := MoveWithOptions(entry, root, state, options)
	if err == nil {
		fmt.Println(moved.Path)
	}
	return reportCard(err)
}

func pickCard(id string) int { return moveCard(id, "todo") }

func checkBoardCmd(all bool, tasks ...string) int {
	root, err := BoardRoot()
	if err != nil {
		return reportCard(err)
	}
	code, stdout, stderr, err := CheckBoard(root, tasks, all)
	if err != nil {
		return reportCard(err)
	}
	for _, line := range stderr {
		fmt.Fprintln(os.Stderr, line)
	}
	os.Stdout.WriteString(stdout)
	return code
}

func loadBoardCmd() int {
	root, err := BoardRoot()
	if err != nil {
		return reportCard(err)
	}
	_, err = LoadBoard(root)
	return reportCard(err)
}

func endDispatchCmd(verb, task, id string, revision uint64, reason, decision string) int {
	root, err := BoardRoot()
	if err != nil {
		return reportCard(err)
	}
	state := DispatchFailed
	if verb == "cancel" {
		state = DispatchCancelled
	}
	var decisions []string
	if decision != "" {
		if strings.TrimSpace(decision) == "" {
			return reportCard(fmt.Errorf("blank decision"))
		}
		decisions = append(decisions, decision)
	}
	return reportCard(EndDispatch(root, task, id, revision, state, reason, decisions...))
}

func readCardDocumentForTest(root, id, name string) (Snapshot, string, error) {
	id, err := NormalizeTaskID(id)
	if err != nil {
		return Snapshot{}, "", err
	}
	var (
		s    Snapshot
		text string
	)
	err = WithTransaction(root, LockScope{Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		var e error
		if s, e = tx.Snapshot(id); e != nil {
			return e
		}
		if text, e = tx.Read(id, name); e != nil {
			if errors.Is(e, os.ErrNotExist) {
				return kanbanError("board.document_not_found", name)
			}
			return e
		}
		if !utf8.ValidString(text) {
			return kanbanError("board.task_document_is_not_valid_utf_8", name)
		}
		if name == "spec.md" {
			text, _ = normalizeLegacyCard(text)
		}
		return nil
	})
	if err != nil {
		return Snapshot{}, "", err
	}
	return s, text, nil
}

func mustCmd(t *testing.T, fn func() int, label ...string) (string, string) {
	t.Helper()
	code, out, errb := capture(t, fn)
	testassert.Eq(t, code, 0, "%s: stderr=%s out=%s", strings.Join(label, " "), errb, out)

	return out, errb
}

func mustFailCmd(t *testing.T, fn func() int, wantStderr ...string) (int, string, string) {
	t.Helper()
	code, out, errb := capture(t, fn)
	testassert.NotEq(t, code, 0, "expected command failure: out=%q stderr=%q", out, errb)

	for _, want := range wantStderr {
		testassert.Contains(t, errb, want, "stderr=%q", errb)
	}
	return code, out, errb
}

func mustNewCard(t *testing.T, kind, slug, title string, large bool) string {
	t.Helper()
	mustCmd(t, func() int { return newCard(kind, slug, title, large) }, "new", slug)
	return todayID(slug)
}

func requireBoardCode(t *testing.T, err error, code string, msg ...any) *Error {
	t.Helper()
	if len(msg) == 0 {
		msg = []any{"got error %v, want board error code %q", err, code}
	}
	e := testassert.ErrAs[*Error](t, err, msg...)
	testassert.Eq(t, e.Code, code, "got error %v (code %q), want code %q", err, e.Code, code)

	return e
}

func requireBlockedErr(t *testing.T, err error, want ...string) *CoordinatorBlockedError {
	t.Helper()
	b := testassert.ErrAs[*CoordinatorBlockedError](t, err)
	for _, part := range want {
		testassert.Contains(t, err.Error(), part)
	}
	return b
}

func requireNotExist(t *testing.T, path string, msg ...any) {
	t.Helper()
	testassert.ErrIs(t, boardStatErr(path), os.ErrNotExist, msg...)
}

func mustReadSnapshot(t *testing.T, root, id string) Snapshot {
	t.Helper()
	v, err := ReadSnapshot(root, id)
	return testassert.Must(t, v, err)
}
func mustReadPlan(t *testing.T, root, id string) ReviewPlan {
	t.Helper()
	v, err := ReadReviewPlan(root, id)
	return testassert.Must(t, v, err)
}
func mustReadBatch(t *testing.T, root, id string) ReviewBatch {
	t.Helper()
	v, err := ReadReviewBatch(root, id)
	return testassert.Must(t, v, err)
}
func mustReadBatchView(t *testing.T, root, id string) ReviewBatchView {
	t.Helper()
	v, err := ReadReviewBatchView(root, id)
	return testassert.Must(t, v, err)
}
func mustReadDispatch(t *testing.T, root, taskID, id string) Dispatch {
	t.Helper()
	v, err := ReadDispatch(root, taskID, id)
	return testassert.Must(t, v, err)
}
func mustReadCheckpoint(t *testing.T, root, groupID string) CoordinatorCheckpoint {
	t.Helper()
	v, err := ReadCoordinatorCheckpoint(root, groupID)
	return testassert.Must(t, v, err)
}
func mustReadRun(t *testing.T, root, runID string) ReviewRun {
	t.Helper()
	v, err := ReadReviewRun(root, runID)
	return testassert.Must(t, v, err)
}
func mustTaskProgress(t *testing.T, root, id string) ReviewProgress {
	t.Helper()
	v, err := ReviewTaskProgress(root, id)
	return testassert.Must(t, v, err)
}
func mustMoveEntry(t *testing.T, root string, entry Entry, state string) Entry {
	t.Helper()
	v, err := MoveEntry(entry, root, state)
	return testassert.Must(t, v, err)
}
func mustMove(t *testing.T, root string, entry Entry, state string, opts MoveOptions) Entry {
	t.Helper()
	v, err := MoveWithOptions(entry, root, state, opts)
	return testassert.Must(t, v, err)
}
func mustMoveID(t *testing.T, root, id, state string) Snapshot {
	t.Helper()
	mustMoveEntry(t, root, transactionSnapshot(t, root, id).Entry, state)
	return transactionSnapshot(t, root, id)
}
func mustPutSpec(t *testing.T, root, id, text string) {
	t.Helper()
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		return tx.Put(id, "spec.md", text)
	}))
}
func mustPutGroup(t *testing.T, root, group, name, text string) {
	t.Helper()
	testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{group}}, func(tx *Transaction) error {
		return tx.PutGroup(group, name, text)
	}))
}
func mustFinalizeRun(t *testing.T, root string, in ReviewInput, reqs map[string]string, adv *ReviewAdvance, report []byte) ReviewRun {
	t.Helper()
	run, _, err := PrepareReviewRun(root, in, reqs, adv, archiveOriginals(), "test")
	testassert.NoErr(t, err)

	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	run, err = FinalizeReviewRun(root, run, report)
	return testassert.Must(t, run, err)
}
func findingsWith(blocking []ReviewFinding, nonBlocking ...ReviewFinding) ReviewFindings {
	f := emptyFindings()
	if len(blocking) > 0 {
		f.Findings = blocking
	}
	if len(nonBlocking) > 0 {
		f.NonBlocking = nonBlocking
	}
	return f
}
func mustCloseNA(t *testing.T, root, batch string) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, batch, map[string]ReviewRoleConclusion{}, nil)))
}
func mustReconcile(t *testing.T, root string, r CoordinatorReconcile, verify func(context.Context, CoordinatorGitFacts) error) CoordinatorCheckpoint {
	t.Helper()
	v, err := ReconcileCoordinator(t.Context(), root, r, verify)
	return testassert.Must(t, v, err)
}
func mustClaim(t *testing.T, root string, claim CoordinatorClaim) CoordinatorCheckpoint {
	t.Helper()
	v, err := ClaimCoordinator(t.Context(), root, claim)
	return testassert.Must(t, v, err)
}
func seedGateBoard(t *testing.T, slug string, reqs map[string]string) (string, string, ReviewPlan) {
	t.Helper()
	root := memBoard(t)
	id := gateCard(t, root, slug)
	return root, id, gatePlan(t, root, []string{id}, reqs)
}
func seedGateCards(t *testing.T, reqs map[string]string, slugs ...string) (string, []string, ReviewPlan) {
	t.Helper()
	root := memBoard(t)
	ids := make([]string, len(slugs))
	for i, slug := range slugs {
		ids[i] = gateCard(t, root, slug)
	}
	return root, ids, gatePlan(t, root, ids, reqs)
}
func mustReauthorize(t *testing.T, root, taskID, id string, rev uint64, evidence ...WrapUpExitEvidence) Dispatch {
	t.Helper()
	v, err := ReauthorizeDispatch(root, taskID, id, rev, evidence...)
	return testassert.Must(t, v, err)
}
func mustPublishDisposition(t *testing.T, root, batch string) ReviewBatchView {
	t.Helper()
	v, err := PublishReviewDisposition(root, batch)
	return testassert.Must(t, v, err)
}

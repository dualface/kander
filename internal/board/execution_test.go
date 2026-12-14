package board

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func ledgerOf(t *testing.T, root, id string) executionLedger {
	t.Helper()
	var l executionLedger
	err := WithTransaction(root, LockScope{Groups: []string{taskStartGroup}, Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		s, e := tx.Snapshot(id)
		if e != nil {
			return e
		}
		l, e = readExecutionLedger(tx, s)
		return e
	})
	testassert.NoErr(t, err)
	return l
}

func chainKinds(l executionLedger) []string {
	kinds := []string{}
	for _, t := range l.chain {
		kinds = append(kinds, t.Kind)
	}
	return kinds
}

func startedCard(t *testing.T, root, slug string) Entry {
	t.Helper()
	s := coordinatorTodo(t, root, slug)
	moved, err := BeginTaskStart(s.Entry, root, TaskStartInput{Owner: "codex", Session: "codex"})
	testassert.NoErr(t, err)
	return moved
}

func bound(t *testing.T, root, id string) Snapshot {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)))
	return s
}

func TestLedgerRecordsEveryOwnershipChange(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "ledger-chain")
	id := moved.TaskID
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, moved, "tmux:s:w:p", "")))
	testassert.NoErr(t, ConfirmTaskStartSession(root, moved, "codex", "codex found"))
	s := bound(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionSession(context.Background(), root, s.Entry, "codex found", "codex repaired")))
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionProcess(root, s.Entry, ExecutionProcess{Launcher: "foreground", AgentPID: 7})))
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next", Window: "foreground", Decision: "user"})))
	testassert.NoErr(t, ConfirmTaskStart(root, s.Entry))
	review := transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(review.Entry, root, "review")))
	review = transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(review.Entry, root, "working", MoveOptions{Owner: "codex", Decision: "user"})))
	l := ledgerOf(t, root, id)
	want := []string{TransitionStart, TransitionWindowUpdate, TransitionConfirm, TransitionSessionRepair, TransitionProcessIdentity, TransitionHandoff, TransitionConfirm, TransitionReclaim}
	if !slices.Equal(chainKinds(l), want) {
		t.Fatalf("chain %v", chainKinds(l))
	}
	for i, link := range l.chain {
		testassert.Eq(t, link.Seq, uint64(i)+1, "seq %d at %d", link.Seq, i)
	}
	testassert.False(t, l.current.Kind != ExecutionReclaim || l.current.Status != ExecutionRunning, "current %+v", l.current)
	testassert.False(t, l.current.Session != "" || l.current.Window != "", "reclaim kept stale session/window in current record: %+v", l.current)
	after := transactionSnapshot(t, root, id)
	testassert.False(t, MetadataFrom(after.Text, FieldSession) != "" || MetadataFrom(after.Text, FieldWindow) != "", "reclaim kept stale SESSION/WINDOW in card header:\n%s", after.Text)
	last := l.chain[len(l.chain)-1]
	testassert.False(t, last.OldSession != "claude next" || last.OldWindow != "foreground" || last.NewSession != "" || last.NewWindow != "", "reclaim transition did not audit cleared SESSION/WINDOW: %+v", last)
	testassert.NoErr(t, l.assertCard(after))
	stored := filepath.Join(control(root, "groups", taskStartGroup, id), "transitions", "8.json")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(stored)))
}

func TestLedgerRecordsAreProducerOwned(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "ledger-owned")
	id := moved.TaskID
	testassert.NoErr(t, ConfirmTaskStart(root, moved))
	s := transactionSnapshot(t, root, id)
	l := ledgerOf(t, root, id)
	err := WithTransaction(root, LockScope{Groups: []string{taskStartGroup}, Tasks: []string{id}}, func(tx *Transaction) error {
		testassert.NotNil(t, putRecordOriginal(tx, *l.current, "pending"), "an original was overwritten")
		replay := l
		replay.chain = replay.chain[:1]
		testassert.NotNil(t, putTransition(tx, &replay, l.chain[1]), "a transition was overwritten")
		return nil
	})
	testassert.NoErr(t, err)
	// The ledger is outside every card, so update has no path that reaches it.
	for _, document := range []string{"../../.kander/groups/" + taskStartGroup + "/" + id + "/current.json", "transitions/1.json/../../x"} {
		testassert.Err(t, UpdateDocument(root, id, UpdateOptions{Document: document, Text: "{}", ExpectedRevision: s.Revision}), "update wrote %s", document)
	}
	for _, field := range []string{FieldOwner, FieldSession, FieldWindow} {
		text, _ := setMetadata(s.Text, field, "forged")
		testassert.Err(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}), "update changed %s", field)
	}
}

// The entrance reports an executor write even when its own write then catches the
// cursor up. Without the fact, the launcher's write would hide the executor's.
func TestEntranceWritesOnLatestSnapshotAndReportsAdvance(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "ledger-advance")
	id := moved.TaskID
	first, err := RecordExecutionWindow(root, moved, "first", "")
	testassert.False(t, err != nil || first.Advanced, "own write counted as advance: %+v %v", first, err)
	s := transactionSnapshot(t, root, id)
	updateSnapshot(t, root, s, s.Text+"\nexecutor record\n")
	second, err := RecordExecutionWindow(root, moved, "second", "")
	testassert.False(t, err != nil || !second.Advanced, "executor write hidden: %+v %v", second, err)
	third, err := RecordExecutionWindow(root, moved, "third", "")
	testassert.False(t, err != nil || third.Advanced || !moved.AdvancedPastCursor(), "advance fact: %+v %v", third, err)
	s = transactionSnapshot(t, root, id)
	testassert.False(t, !strings.Contains(s.Text, "executor record") || MetadataFrom(s.Text, FieldWindow) != "third", "entrance lost a write: %s", s.Text)
	testassert.Err(t, RollbackDocument(root, moved, s.Text, "todo"), "rollback erased executor work behind a current cursor")
}

func TestEntranceFencesRecordAndCycle(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "ledger-fence")
	id := moved.TaskID
	s := bound(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next", Decision: "user"})))
	testassert.ErrIs(t, testassert.ErrOf(RecordExecutionWindow(root, moved, "stale", "")), ErrExecutionSuperseded, "a handed-off launcher wrote WINDOW")
	testassert.ErrIs(t, ConfirmTaskStartSession(root, moved, "codex", "codex found"), ErrExecutionSuperseded, "a handed-off launcher confirmed")
}

func TestConfirmSessionIgnoresTheCardRevision(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "ledger-confirm")
	id := moved.TaskID
	s := transactionSnapshot(t, root, id)
	updateSnapshot(t, root, s, s.Text+"\nfast executor\n")
	s = transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "review")))
	testassert.NoErr(t, ConfirmTaskStartSession(root, moved, "codex", "codex found"))
	if got := ledgerOf(t, root, id).current; got.Status != ExecutionRunning || got.Session != "codex found" {
		t.Fatalf("record %+v", got)
	}
}

func TestProcessIdentityIsWrittenOnce(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "ledger-process")
	before := transactionSnapshot(t, root, moved.TaskID)
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionProcess(root, moved, ExecutionProcess{Launcher: "console", AgentPID: 9})))
	testassert.Err(t, testassert.ErrOf(RecordExecutionProcess(root, moved, ExecutionProcess{Launcher: "console", AgentPID: 10})), "process identity was rewritten")
	after := transactionSnapshot(t, root, moved.TaskID)
	testassert.Eq(t, after.Revision, before.Revision, "process identity touched the card")
	l := ledgerOf(t, root, moved.TaskID)
	testassert.False(t, l.current.Process == nil || l.current.Process.AgentPID != 9 || !slices.Contains(chainKinds(l), TransitionProcessIdentity), "record %+v", l.current)
	path := filepath.Join(control(root, "groups", taskStartGroup, moved.TaskID), l.current.ID, "process.json")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(path)))
}

func TestPlainMoveToWorkingHasACurrentRecord(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "plain-working")
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "working")))
	cur := ledgerOf(t, root, s.Entry.TaskID).current
	testassert.False(t, cur == nil || cur.Status != ExecutionRunning || cur.Kind != ExecutionClaim || cur.Owner != "", "record %+v", cur)
}

func TestTakeoverRollbackRestoresTheReplacedRecord(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "takeover-rollback")
	id := moved.TaskID
	testassert.NoErr(t, ConfirmTaskStart(root, moved))
	s := bound(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionProcess(root, s.Entry, ExecutionProcess{Launcher: "foreground", AgentPID: 7})))
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next"})))
	testassert.NoErr(t, RollbackDocument(root, s.Entry, s.Text, "working"))
	after := transactionSnapshot(t, root, id)
	cur := ledgerOf(t, root, id).current
	testassert.False(t, MetadataFrom(after.Text, FieldOwner) != "codex" || cur.Status != ExecutionRunning || cur.Kind != ExecutionStart || cur.Owner != "codex", "record %+v", cur)
	testassert.False(t, cur.Process == nil || cur.Process.AgentPID != 7, "the executor that stayed lost its identity: %+v", cur)
	testassert.NoErr(t, ledgerOf(t, root, id).assertCard(after))
}

// An old binary decodes the record strictly and rejects it; a newer schema fails
// closed the same way in this binary.
func TestUnknownRecordSchemasFailClosed(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "ledger-schema")
	id := moved.TaskID
	current := control(root, "groups", taskStartGroup, id, "current.json")
	data, err := os.ReadFile(current)
	testassert.NoErr(t, err)
	var oldReader struct {
		ID               string `json:"id"`
		TaskID           string `json:"task_id"`
		PreviousID       string `json:"previous_id,omitempty"`
		Cycle            string `json:"cycle"`
		Owner            string `json:"owner"`
		Session          string `json:"session"`
		Revision         uint64 `json:"revision"`
		Status           string `json:"status"`
		FinishedRevision uint64 `json:"finished_revision,omitempty"`
	}
	testassert.Err(t, DecodeReviewJSON(data, &oldReader), "the old start attempt shape accepted a schema 2 record")
	var record map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &record))
	record["schema"] = 3
	next, _ := json.Marshal(record)
	testassert.NoErr(t, os.WriteFile(current, next, 0o600))
	testassert.Err(t, testassert.ErrOf3(CurrentExecution(root, id)), "an unknown record schema was accepted")
}

// The transition entrances are the only writers of OWNER, SESSION and WINDOW. The
// packages that launch and notify may read those fields, never render them.
func TestLaunchPackagesDoNotSpellExecutionFields(t *testing.T) {
	forbidden := map[string]bool{"RenderField": true, "FieldLineRe": true, "WithResolvedRecord": true, "NewClaimMetadata": true}
	for _, dir := range []string{"launch", "notify"} {
		packages, err := parser.ParseDir(token.NewFileSet(), filepath.Join("..", dir), func(info os.FileInfo) bool { return !strings.HasSuffix(info.Name(), "_test.go") }, 0)
		testassert.NoErr(t, err)
		for _, pkg := range packages {
			for name, file := range pkg.Files {
				ast.Inspect(file, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok && forbidden[sel.Sel.Name] {
						t.Errorf("%s spells execution metadata through %s", name, sel.Sel.Name)
					}
					return true
				})
			}
		}
	}
}

func requireConflict(t *testing.T, err error) {
	t.Helper()
	var e *Error
	testassert.False(t, !errors.As(err, &e) || e.Code != "board.transaction_conflict", "err=%v", err)
}

// A snapshot read before a takeover belongs to the replaced execution. Binding it
// must fail: a caller holding it probed that execution, not the new one.
func TestBindRefusesARecordNewerThanTheSnapshot(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "stale-snapshot")
	id := moved.TaskID
	testassert.NoErr(t, ConfirmTaskStart(root, moved))
	stale := transactionSnapshot(t, root, id)
	s := bound(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next", Window: "tmux:new"})))
	if _, err := BindExecutionCursor(root, stale.Entry); err == nil {
		t.Fatal("a stale snapshot bound the successor record")
	} else {
		requireConflict(t, err)
	}
	testassert.Err(t, testassert.ErrOf(RecordExecutionWindow(root, stale.Entry, "tmux:old", "")), "the stale cursor rewrote the successor's WINDOW")
	testassert.Err(t, testassert.ErrOf(AdoptExecution(root, stale, "user")), "the stale cursor adopted the successor")
	testassert.Eq(t, MetadataFrom(transactionSnapshot(t, root, id).Text, FieldWindow), "tmux:new", "window")
}

// The first stored record of a legacy card replaces the synthesized one the same way.
func TestBindRefusesTheFirstRecordAfterALegacySnapshot(t *testing.T) {
	root := tempBoard(t)
	stale := legacyStartedCard(t, root, "legacy-stale")
	s := bound(t, root, stale.Entry.TaskID)
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next"})))
	testassert.Err(t, testassert.ErrOf(BindExecutionCursor(root, stale.Entry)), "a legacy snapshot bound the first stored record")
}

// A cursor's first write stores the legacy card's synthesized record. That is the
// same execution, so the cursor binds again after it; a successor stays refused.
func TestBindAcceptsTheRecordItsOwnWriteStored(t *testing.T) {
	root := tempBoard(t)
	s := legacyStartedCard(t, root, "legacy-own-write")
	id := s.Entry.TaskID
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)))
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, s.Entry, "tmux:drifted", "")))
	testassert.NoErr(t, RollbackDocument(root, s.Entry, s.Text, ""))
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)))
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, bound(t, root, id).Entry, TakeoverInput{Owner: "claude", Session: "claude next"})))
	testassert.Err(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)), "the cursor bound a successor of the record it stored")
}

// Confirmation keeps the record, so it never invalidates a snapshot of that record.
func TestBindAcceptsAConfirmedRecord(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "confirmed-snapshot")
	s := transactionSnapshot(t, root, moved.TaskID)
	testassert.NoErr(t, ConfirmTaskStart(root, moved))
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)))
}

func TestBindRefusesACursorThatPinnedNothing(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "scan-cursor")
	loaded, err := Scan(root)
	testassert.NoErr(t, err)
	entry, err := Locate(loaded, moved.TaskID)
	testassert.NoErr(t, err)
	testassert.Err(t, testassert.ErrOf(BindExecutionCursor(root, entry)), "a cursor that read no execution was bound")
}

// A dispatch that bound the card after the cursor was read owns the card. The
// cursor's empty authorization no longer matches.
func TestEmptyAuthorizationCannotWriteABoundCard(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "empty-authorization")
	id := moved.TaskID
	testassert.NoErr(t, ConfirmTaskStart(root, moved))
	s := bound(t, root, id)
	d := prepareTestDispatch(t, root, DispatchInput{ID: "later-round", TaskID: id, Kind: "sync", Message: "同步", Base: strings.Repeat("a", 40)})
	testassert.Err(t, testassert.ErrOf(RecordExecutionWindow(root, s.Entry, "tmux:old", "")), "an unauthorized cursor wrote WINDOW on a bound card")
	testassert.Err(t, testassert.ErrOf(RecordExecutionSession(t.Context(), root, s.Entry, "codex", "codex other")), "an unauthorized cursor wrote SESSION on a bound card")
	current := bound(t, root, id)
	testassert.Eq(t, current.Entry.Version.authorization, d.Authorization, "authorization %+v", current.Entry.Version.authorization)
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, current.Entry, "tmux:new", "")), "the matching authorization was refused:")
}

func TestPendingTakeoverDropsTheMirrorDispatchAndKeepsItsPosition(t *testing.T) {
	for _, status := range []string{ExecutionPending, ExecutionUnresolved} {
		t.Run(status, func(t *testing.T) {
			root := tempBoard(t)
			moved := startedCard(t, root, "waiting-mirror")
			id := moved.TaskID
			testassert.NoErr(t, ConfirmTaskStart(root, moved))
			c := coordinatorClaim(t, root, id)
			d := prepareTestDispatch(t, root, DispatchInput{ID: "held-round", TaskID: id, Kind: "sync", Message: "同步", Base: strings.Repeat("a", 40)})
			testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
			c = coordinatorReconcile(t, root, c)
			if c.Members[id].Dispatch == nil || c.Members[id].Dispatch.State != DispatchAccepted {
				t.Fatalf("mirror %+v", c.Members[id])
			}
			s := transactionSnapshot(t, root, id)
			read, err := ReadDispatch(root, id, d.Input.ID)
			testassert.NoErr(t, err)
			if read, err = ReauthorizeDispatch(root, id, d.Input.ID, read.Revision, modelStopped(s)); err != nil {
				t.Fatal(err)
			}
			s = bound(t, root, id)
			if _, err = BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next", Decision: "user"}); err != nil {
				t.Fatal(err)
			}
			if status == ExecutionUnresolved {
				if _, err = UnresolveExecution(root, s.Entry, "", "late failure"); err != nil {
					t.Fatal(err)
				}
			}
			c = coordinatorReconcile(t, root, c)
			if m := c.Members[id]; !m.AwaitingStart || m.Dispatch != nil || m.DispatchSeq != 0 {
				t.Fatalf("mirror %+v", m)
			}
			if status == ExecutionUnresolved {
				s = bound(t, root, id)
				testassert.NoErr(t, testassert.ErrOf(AdoptExecution(root, s, "user")))
			} else if err = ConfirmTaskStart(root, s.Entry); err != nil {
				t.Fatal(err)
			}
			c = coordinatorReconcile(t, root, c)
			if m := c.Members[id]; m.AwaitingStart || m.Dispatch == nil || m.Dispatch.Epoch != read.Authorization.Epoch {
				t.Fatalf("mirror %+v", m)
			}
		})
	}
}

const legacyAttemptID = "old-attempt"

// legacyRunningCard is a card 1.0.0 started: a succeeded schema 1 attempt and no
// transition.
func legacyRunningCard(t *testing.T, root, slug string) Snapshot {
	t.Helper()
	s := legacyStartedCard(t, root, slug)
	legacyAttempt(t, root, s, legacyAttemptID, "succeeded", s.Revision)
	return transactionSnapshot(t, root, s.Entry.TaskID)
}

// legacyTakenOverCard adds what a 1.0.0 takeover left: new OWNER, SESSION and
// WINDOW on the card, and the attempt as it was.
func legacyTakenOverCard(t *testing.T, root, slug string) Snapshot {
	t.Helper()
	s := legacyRunningCard(t, root, slug)
	testassert.NoErr(t, writeLegacyTakeover(root, s, "claude", "claude old-takeover", "tmux:old"))
	return transactionSnapshot(t, root, s.Entry.TaskID)
}

var legacyFixtures = []struct {
	name  string
	build func(*testing.T, string, string) Snapshot
}{
	{"started", legacyRunningCard},
	{"taken over", legacyTakenOverCard},
}

// legacyFirstWrites holds every caller of putCurrentRecord. s carries a bound cursor.
var legacyFirstWrites = []struct {
	name  string
	write func(t *testing.T, root string, s Snapshot) error
}{
	{"window", func(_ *testing.T, root string, s Snapshot) error {
		_, err := RecordExecutionWindow(root, s.Entry, "tmux:drifted", "")
		return err
	}},
	{"session", func(t *testing.T, root string, s Snapshot) error {
		_, err := RecordExecutionSession(t.Context(), root, s.Entry, MetadataFrom(s.Text, FieldSession), "repaired session")
		return err
	}},
	{"process", func(_ *testing.T, root string, s Snapshot) error {
		_, err := RecordExecutionProcess(root, s.Entry, ExecutionProcess{Launcher: "foreground", AgentPID: 7})
		return err
	}},
	{"window restore", func(_ *testing.T, root string, s Snapshot) error {
		text, err := setMetadata(s.Text, FieldWindow, "tmux:restored")
		if err != nil {
			return err
		}
		return RollbackDocument(root, s.Entry, text, "")
	}},
}

func legacyOriginals(t *testing.T, root, id string) map[string]string {
	t.Helper()
	originals := map[string]string{}
	for _, name := range []string{"pending.json", "result.json"} {
		originals[name] = testkit.ReadFile(t, filepath.Join(control(root, "groups", taskStartGroup, id), legacyAttemptID, name))
	}
	return originals
}

// requireRecordMatchesCard reads the current record and compares it with the card.
func requireRecordMatchesCard(t *testing.T, root, id string) ExecutionRecord {
	t.Helper()
	r, exists, err := CurrentExecution(root, id)
	testassert.False(t, err != nil || !exists, "current record: exists=%v %v", exists, err)
	owner, session, window := cardExecutionFacts(transactionSnapshot(t, root, id))
	testassert.False(t, r.Owner != owner || r.Session != session || r.Window != window, "record %+v, card %q %q %q", r, owner, session, window)
	return r
}

func TestFirstWriteKeepsALegacyCardWorking(t *testing.T) {
	for _, fixture := range legacyFixtures {
		for _, first := range legacyFirstWrites {
			t.Run(fixture.name+"/"+first.name, func(t *testing.T) {
				root := tempBoard(t)
				id := fixture.build(t, root, "legacy-first").Entry.TaskID
				originals := legacyOriginals(t, root, id)
				c := coordinatorClaim(t, root, id)
				testassert.NoErr(t, first.write(t, root, bound(t, root, id)))
				requireRecordMatchesCard(t, root, id)
				if c = coordinatorReconcile(t, root, c); c.Members[id].AwaitingStart {
					t.Fatalf("mirror %+v", c.Members[id])
				}
				testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, bound(t, root, id).Entry, "tmux:second", "")), "second write: ")
				requireRecordMatchesCard(t, root, id)
				prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), "first-write-dispatch"))
				testassert.DeepEq(t, legacyOriginals(t, root, id), originals, "the attempt originals changed")
			})
		}
	}
}

// The old takeover gets a record of its own, linked after the attempt it replaced.
func TestFirstWriteLinksAnOldTakeover(t *testing.T) {
	root := tempBoard(t)
	s := legacyTakenOverCard(t, root, "legacy-owner")
	id := s.Entry.TaskID
	if view := ledgerOf(t, root, id); view.current.ID == legacyAttemptID || view.current.PreviousID != legacyAttemptID || view.current.Owner != "claude" {
		t.Fatalf("view %+v", view.current)
	}
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, bound(t, root, id).Entry, "tmux:drifted", "")))
	l := ledgerOf(t, root, id)
	testassert.False(t, l.current.ID == legacyAttemptID || l.current.PreviousID != legacyAttemptID || l.current.Kind != ExecutionTakeover || l.current.Owner != "claude", "record %+v", l.current)
	if got := strings.Join(chainKinds(l), " "); got != "start confirm handoff window-update" {
		t.Fatalf("chain %s", got)
	}
	handoff := l.chain[l.synthesized]
	testassert.False(t, handoff.FromRecord != legacyAttemptID || handoff.ToRecord != l.current.ID || handoff.OldOwner != "codex" || handoff.NewOwner != "claude", "handoff %+v", handoff)
}

// A takeover on a card an old takeover changed is itself a first write.
func TestTakeoverAroundAFirstWrite(t *testing.T) {
	cases := map[string]bool{"before the first write": false, "after the first write": true}
	for name, written := range cases {
		for _, fixture := range legacyFixtures {
			t.Run(fixture.name+" "+name, func(t *testing.T) {
				root := tempBoard(t)
				id := fixture.build(t, root, "legacy-next").Entry.TaskID
				c := coordinatorClaim(t, root, id)
				if written {
					testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, bound(t, root, id).Entry, "tmux:drifted", "")))
				}
				s := bound(t, root, id)
				testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "grok", Session: "grok next"})))
				testassert.NoErr(t, ConfirmTaskStart(root, s.Entry))
				if r := requireRecordMatchesCard(t, root, id); r.Owner != "grok" {
					t.Fatalf("record %+v", r)
				}
				if c = coordinatorReconcile(t, root, c); c.Members[id].AwaitingStart {
					t.Fatalf("mirror %+v", c.Members[id])
				}
			})
		}
	}
}

// The stored links are numbered after the synthesized prefix, so a prefix that
// followed OWNER would break the chain at the next change of OWNER.
func TestSynthesizedPrefixIgnoresTheCardOwner(t *testing.T) {
	builds := map[string]func(*testing.T, string, string) Snapshot{"attempt": legacyRunningCard, "no attempt": legacyStartedCard}
	for name, build := range builds {
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			s := build(t, root, "legacy-prefix")
			id := s.Entry.TaskID
			testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, bound(t, root, id).Entry, "tmux:drifted", "")))
			before := ledgerOf(t, root, id)
			next := bound(t, root, id)
			testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, next.Entry, TakeoverInput{Owner: "grok", Session: "grok next"})))
			after := ledgerOf(t, root, id)
			if before.synthesized == 0 || after.synthesized != before.synthesized || !reflect.DeepEqual(after.chain[:after.synthesized], before.chain[:before.synthesized]) {
				t.Fatalf("prefix moved:\n%+v\n%+v", before.chain[:before.synthesized], after.chain[:after.synthesized])
			}
		})
	}
	t.Run("old takeover", func(t *testing.T) {
		root := tempBoard(t)
		s := legacyRunningCard(t, root, "legacy-old-owner")
		id := s.Entry.TaskID
		before := ledgerOf(t, root, id)
		testassert.NoErr(t, writeLegacyTakeover(root, s, "claude", "claude old-takeover", "tmux:old"))
		if after := ledgerOf(t, root, id); !reflect.DeepEqual(after.chain, before.chain) {
			t.Fatalf("prefix moved:\n%+v\n%+v", before.chain, after.chain)
		}
	})
}

// The first write adds no tolerance: a stored record that lost a fact stays damage.
func TestFirstWriteKeepsTheLedgerChecks(t *testing.T) {
	root := tempBoard(t)
	id := legacyRunningCard(t, root, "legacy-tamper").Entry.TaskID
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, bound(t, root, id).Entry, "tmux:drifted", "")))
	path := filepath.Join(control(root, "groups", taskStartGroup, id), "current.json")
	good, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	var record ExecutionRecord
	if err = DecodeReviewJSON(good, &record); err != nil {
		t.Fatal(err)
	}
	tamper := map[string]struct {
		change func(*ExecutionRecord)
		want   string
	}{
		"finished revision": {func(r *ExecutionRecord) { r.FinishedRevision = 0 }, "start result original"},
		"owner":             {func(r *ExecutionRecord) { r.Owner = "intruder" }, "start attempt original"},
	}
	for name, c := range tamper {
		t.Run(name, func(t *testing.T) {
			bad := record
			c.change(&bad)
			testassert.NoErr(t, os.WriteFile(path, []byte(reviewJSON(bad)), 0o600))
			if _, _, err := CurrentExecution(root, id); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want %q", err, c.want)
			}
		})
	}
}

func TestSetExecutionFieldInsertsBelowTheAnchor(t *testing.T) {
	updated, err := setExecutionField("- OWNER: claude\n- SESSION: claude abc\n- WINDOW: old\n", FieldWindow, FieldSession, "herdr:w1:t9:w1:p9")
	testassert.False(t, err != nil || !strings.Contains(updated, "- WINDOW: herdr:w1:t9:w1:p9\n"), "replace: %q %v", updated, err)
	inserted, err := setExecutionField("- OWNER: claude\n- SESSION: claude abc\n- STARTED_AT: 2026-09-04 12:00\n", FieldWindow, FieldSession, "foreground")
	testassert.False(t, err != nil || !strings.Contains(inserted, "- SESSION: claude abc\n- "+FieldWindow+": foreground\n"), "insert: %q %v", inserted, err)
}

// A legacy card is converted when it is read, so a start or a takeover renders
// the English names and keeps each field unique.
func TestStartAndTakeoverKeepFieldsUnique(t *testing.T) {
	legacy, _ := normalizeLegacyCard("# 旧卡\n\n- 创建时间: 2026-09-01 03:00\n- 负责人:\n- 会话:\n- 窗口:\n- 开始时间:\n- 完成时间:\n")

	started, err := renderStart(legacy, "claude", TaskStartInput{Session: "claude abc", Window: "herdr:t1:p1"})
	testassert.NoErr(t, err)
	for _, name := range []string{FieldOwner, FieldSession, FieldWindow, FieldStartedAt} {
		if count := len(FieldLineRe(name).FindAllString(started, -1)); count != 1 {
			t.Fatalf("%s appears %d times in %q", name, count, started)
		}
	}
	for _, want := range []string{
		"- " + FieldOwner + ": claude\n",
		"- " + FieldSession + ": claude abc\n",
		"- " + FieldWindow + ": herdr:t1:p1\n",
	} {
		testassert.Contains(t, started, want, "missing %q in %q", want, started)
	}

	takenOver, err := renderTakeover(legacy, TakeoverInput{Owner: "grok", Session: "grok xyz", Window: "tmux:s1:w1:p1"})
	testassert.NoErr(t, err)
	for _, name := range []string{FieldOwner, FieldSession, FieldWindow} {
		if count := len(FieldLineRe(name).FindAllString(takenOver, -1)); count != 1 {
			t.Fatalf("takeover %s appears %d times in %q", name, count, takenOver)
		}
	}

	// The start path also has to cope with a card that never had a session or
	// window field at all.
	old := "# Card\n\n- OWNER:\n- STARTED_AT:\n- FINISHED_AT:\n"
	filled, err := renderStart(old, "claude", TaskStartInput{Session: "claude abc", Window: "foreground"})
	testassert.NoErr(t, err)
	want := "- " + FieldOwner + ": claude\n- " + FieldSession + ": claude abc\n- " + FieldWindow + ": foreground\n"
	testassert.Contains(t, filled, want, "insert order: %q", filled)
}

func TestStartRetryCreatesNewClaimAndTakeoverPreservesIt(t *testing.T) {
	original := "# Card\n\n- OWNER:\n- SESSION:\n- WINDOW:\n- STARTED_AT:\n\n## GOAL\n\nFixture.\n"
	first, err := renderStart(original, "codex", TaskStartInput{Session: "codex", Window: "foreground"})
	testassert.NoErr(t, err)
	// A failed start restores this original body before the next launch renders it.
	second, err := renderStart(original, "codex", TaskStartInput{Session: "codex", Window: "foreground"})
	testassert.NoErr(t, err)
	firstClaim, _ := SectionBody(first, "LIFECYCLE_DECISION")
	secondClaim, _ := SectionBody(second, "LIFECYCLE_DECISION")
	testassert.False(t, firstClaim == "" || firstClaim == secondClaim, "retry reused claim identity")
	takeover, err := renderTakeover(second, TakeoverInput{Owner: "claude", Session: "claude next", Window: "foreground"})
	testassert.NoErr(t, err)
	takeoverClaim, _ := SectionBody(takeover, "LIFECYCLE_DECISION")
	testassert.False(t, takeoverClaim != secondClaim || MetadataFrom(takeover, FieldStartedAt) != MetadataFrom(second, FieldStartedAt), "takeover changed execution cycle")
}

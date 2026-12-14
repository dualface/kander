package board

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
	"github.com/dualface/kander/v2/internal/statemachine/executionledger"
	"github.com/dualface/kander/v2/internal/testassert"
)

// kernelView is the projection of one card into both kernels.
type kernelView struct {
	card   cardlifecycle.State
	ledger executionledger.State
}

func observeKernels(t *testing.T, root, id string) kernelView {
	t.Helper()
	v, _ := observeKernelsAt(t, root, id, nil)
	return v
}

// observeKernelsAt projects with the ledger bases of an operation, or with the
// bases the card fixes when base is nil, and returns the bases it used.
func observeKernelsAt(t *testing.T, root, id string, base *ledgerBase) (kernelView, ledgerBase) {
	t.Helper()
	var v kernelView
	var used ledgerBase
	err := WithTransaction(root, LockScope{Groups: []string{taskStartGroup, reviewControlGroup}, Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		s, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		if v.card, err = projectCard(tx, s); err != nil {
			return err
		}
		l, err := readExecutionLedger(tx, s)
		if err != nil {
			return err
		}
		k, err := projectLedgerAt(s, l, base)
		if err != nil {
			return err
		}
		v.ledger, used = k.state, k.base
		return nil
	})
	testassert.NoErr(t, err)
	return v, used
}

// lifecycleSteps are the kernel events of one entrance, in order, built from
// the projection before it runs.
type lifecycleSteps func(before kernelView) ([]cardlifecycle.Event, []executionledger.Event)

// lifecycleRefines runs fn and asserts that the projection after it, with the
// ledger bases fixed before it, equals the kernel steps from the projection
// before it. A refused entrance must fail, its first kernel event must be
// refused, and both projections must stay.
func lifecycleRefines(t *testing.T, root, id string, steps lifecycleSteps, accepted bool, fn func() error) {
	t.Helper()
	before, base := observeKernelsAt(t, root, id, nil)
	card, ledger := steps(before)
	err := fn()
	after, _ := observeKernelsAt(t, root, id, &base)
	if !accepted {
		testassert.Err(t, err, "refused entrance succeeded")
		testassert.Eq(t, after, before, "refused entrance changed the projection: %+v -> %+v", before, after)
		if len(card) > 0 {
			if _, ok := lifecycleStep(before.card, card[0]); ok {
				t.Fatalf("card kernel accepts %T on %+v", card[0], before.card)
			}
		}
		if len(ledger) > 0 {
			params, _ := ledgerParams(before.ledger)
			if _, ok := executionledger.Step(before.ledger, ledger[0], params); ok {
				t.Fatalf("ledger kernel accepts %T on %+v", ledger[0], before.ledger)
			}
		}
		return
	}
	testassert.NoErr(t, err)
	want := before
	for _, e := range card {
		var ok bool
		if want.card, ok = lifecycleStep(want.card, e); !ok {
			t.Fatalf("card kernel refuses %T on %+v", e, want.card)
		}
	}
	params, _ := ledgerParams(before.ledger)
	for _, e := range ledger {
		var ok bool
		if want.ledger, ok = executionledger.Step(want.ledger, e, params); !ok {
			t.Fatalf("ledger kernel refuses %T on %+v", e, want.ledger)
		}
	}
	testassert.Eq(t, after, want, "projection %+v, kernels %+v", after, want)
}

func cardOnly(e ...cardlifecycle.Event) lifecycleSteps {
	return func(kernelView) ([]cardlifecycle.Event, []executionledger.Event) { return e, nil }
}

// moveSteps is an ordinary move that records no execution.
func moveSteps(to cardlifecycle.Column, col executionledger.Col) lifecycleSteps {
	return func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return []cardlifecycle.Event{cardlifecycle.Move{To: to}}, []executionledger.Event{executionledger.Relocate{At: v.ledger.Rev, To: col}}
	}
}

// Ordinary moves, a manual claim, a reclaim, and their refusals refine both
// kernels: a move outside the table (theorem 1), a claim at a stale revision
// and a reclaim without a decision (theorem 5).
func TestLifecycleMovesRefineKernels(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "lifecycle-moves")
	id := s.Entry.TaskID
	move := func(state string, o MoveOptions) func() error {
		return func() error {
			_, err := MoveWithOptions(transactionSnapshot(t, root, id).Entry, root, state, o)
			return err
		}
	}
	lifecycleRefines(t, root, id, cardOnly(cardlifecycle.Move{To: cardlifecycle.ColumnReview}), false, move("review", MoveOptions{}))
	lifecycleRefines(t, root, id, moveSteps(cardlifecycle.ColumnBacklog, executionledger.ColTodo), true, move("backlog", MoveOptions{}))
	lifecycleRefines(t, root, id, moveSteps(cardlifecycle.ColumnTodo, executionledger.ColTodo), true, move("todo", MoveOptions{}))

	stale := transactionSnapshot(t, root, id).Revision - 1
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Claim{At: stale, Owner: true, Chain: true}}
	}, false, move("working", MoveOptions{Owner: "codex", ExpectedRevision: &stale}))
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return []cardlifecycle.Event{cardlifecycle.Move{To: cardlifecycle.ColumnWorking}},
			[]executionledger.Event{executionledger.Claim{At: v.ledger.Rev, Owner: true, Chain: true}}
	}, true, move("working", MoveOptions{Owner: "codex"}))
	lifecycleRefines(t, root, id, moveSteps(cardlifecycle.ColumnReview, executionledger.ColReview), true, move("review", MoveOptions{}))
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Reclaim{At: v.ledger.Rev, Proof: true}}
	}, false, move("working", MoveOptions{Owner: "claude"}))
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return []cardlifecycle.Event{cardlifecycle.Move{To: cardlifecycle.ColumnWorking}},
			[]executionledger.Event{executionledger.Reclaim{At: v.ledger.Rev, Decision: true, Proof: true}}
	}, true, move("working", MoveOptions{Owner: "claude", Decision: "user:reclaim"}))
	// A move into trash keeps the exclusion record; the archive cleanup (M14)
	// removes an archived card's records after its move commits.
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return []cardlifecycle.Event{cardlifecycle.Move{To: cardlifecycle.ColumnTrash, Member: true}},
			[]executionledger.Event{executionledger.Relocate{At: v.ledger.Rev, To: executionledger.ColClosed}}
	}, true, move("trash", MoveOptions{Result: "trashed", Reason: "superseded", Decision: "user:trash"}))
	if v := observeKernels(t, root, id); !v.card.Excluded {
		t.Fatal("trashing a group member records no exclusion")
	}
}

// Contract updates refine the card kernel: a frozen-field change without a
// decision is refused (theorem 6), one with a decision adds a record, and an
// acceptance tick passes in working.
func TestContractUpdatesRefineKernels(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "lifecycle-contract")
	id := s.Entry.TaskID
	update := func(text, decision string) func() error {
		return func() error {
			s := transactionSnapshot(t, root, id)
			return UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision, ContractDecision: decision})
		}
	}
	write := func(change cardlifecycle.Change, decision bool) lifecycleSteps {
		return func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
			return []cardlifecycle.Event{cardlifecycle.Update{Change: change, Decision: decision}}, []executionledger.Event{executionledger.Write{At: v.ledger.Rev}}
		}
	}
	goal := func() string {
		text := transactionSnapshot(t, root, id).Text
		body, _ := SectionBody(text, SectionGoal)
		return strings.Replace(text, body, body+"\nA changed goal.", 1)
	}
	lifecycleRefines(t, root, id, cardOnly(cardlifecycle.Update{Change: cardlifecycle.ChangeOther}), false, update(goal(), ""))
	lifecycleRefines(t, root, id, write(cardlifecycle.ChangeOther, true), true, update(goal(), "user:goal"))
	if v := observeKernels(t, root, id); v.card.Decisions != 1 {
		t.Fatalf("decision records: %d", v.card.Decisions)
	}
	lifecycleRefines(t, root, id, cardOnly(cardlifecycle.Update{Change: cardlifecycle.ChangeTicks}), false, update(strings.Replace(transactionSnapshot(t, root, id).Text, "- [ ] ", "- [x] ", 1), ""))
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(transactionSnapshot(t, root, id).Entry, root, "working", MoveOptions{Owner: "codex"})))
	lifecycleRefines(t, root, id, write(cardlifecycle.ChangeTicks, false), true, update(strings.Replace(transactionSnapshot(t, root, id).Text, "- [ ] ", "- [x] ", 1), ""))
	lifecycleRefines(t, root, id, write(cardlifecycle.ChangeNone, false), true, update(strings.Replace(transactionSnapshot(t, root, id).Text, "## IMPLEMENTATION\n\nfixture", "## IMPLEMENTATION\n\nfixture notes", 1), ""))
}

// A launcher start, its window, a session confirmation, a session repair, a
// process identity, a takeover, its rollback, and a stale fence refine the
// ledger kernel (theorem 5 for fenced writes).
func TestStartAndTakeoverRefineKernels(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "lifecycle-start")
	id := s.Entry.TaskID
	var moved Entry
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return []cardlifecycle.Event{cardlifecycle.Move{To: cardlifecycle.ColumnWorking}}, []executionledger.Event{executionledger.Start{At: v.ledger.Rev, Chain: true}}
	}, true, func() (err error) {
		moved, err = BeginTaskStart(s.Entry, root, TaskStartInput{Owner: "codex", Session: "codex"})
		return err
	})
	field := func(text bool) lifecycleSteps {
		return func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
			return nil, []executionledger.Event{executionledger.Field{Fence: v.ledger.Record, Text: text}}
		}
	}
	lifecycleRefines(t, root, id, field(true), true, func() error { _, err := RecordExecutionWindow(root, moved, "tmux:s:w:p", ""); return err })
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Confirm{Fence: v.ledger.Record, Match: true, Session: true}}
	}, true, func() error { return ConfirmTaskStartSession(root, moved, "codex", "codex found") })
	b := bound(t, root, id)
	lifecycleRefines(t, root, id, field(true), true, func() error {
		_, err := RecordExecutionSession(context.Background(), root, b.Entry, "codex found", "codex repaired")
		return err
	})
	lifecycleRefines(t, root, id, field(false), true, func() error {
		_, err := RecordExecutionProcess(root, b.Entry, ExecutionProcess{Launcher: "foreground", AgentPID: 7})
		return err
	})
	original := transactionSnapshot(t, root, id)
	taker := bound(t, root, id)
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Takeover{Fence: v.ledger.Record, Decision: true, Changes: true}}
	}, true, func() error {
		_, err := BeginTakeover(root, taker.Entry, TakeoverInput{Owner: "claude", Session: "claude next", Window: "foreground", Decision: "user"})
		return err
	})
	// The launcher of the replaced record writes with a stale fence.
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Field{Fence: v.ledger.Record - 1, Text: true}}
	}, false, func() error { _, err := RecordExecutionWindow(root, moved, "tmux:s:w:q", ""); return err })
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Rollback{Fence: v.ledger.Record, At: v.ledger.Rev, Launcher: true,
			RestoredKind: executionledger.KindStart, RestoredStatus: executionledger.StatusRunning}}
	}, true, func() error { return RollbackDocument(root, taker.Entry, original.Text, "") })
}

// A start rollback returns the card to todo (theorem 2); a second rollback of
// the same cursor is refused.
func TestStartRollbackRefinesKernels(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "lifecycle-rollback")
	id := s.Entry.TaskID
	moved, err := BeginTaskStart(s.Entry, root, TaskStartInput{Owner: "codex", Session: "codex"})
	testassert.NoErr(t, err)
	rollback := func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return []cardlifecycle.Event{cardlifecycle.Rollback{ToTodo: true, Owns: true}},
			[]executionledger.Event{executionledger.Rollback{Fence: v.ledger.Record, At: v.ledger.Rev, Launcher: true, ToTodo: true}}
	}
	lifecycleRefines(t, root, id, rollback, true, func() error { return RollbackDocument(root, moved, s.Text, "todo") })
	lifecycleRefines(t, root, id, rollback, false, func() error { return RollbackDocument(root, moved, s.Text, "todo") })
}

// An unresolved start and its adoption refine the ledger kernel; an unresolve
// from a cursor older than the record is refused (theorem 5).
func TestUnresolveAndAdoptRefineKernels(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "lifecycle-adopt")
	id := s.Entry.TaskID
	moved, err := BeginTaskStart(s.Entry, root, TaskStartInput{Owner: "codex", Session: "codex"})
	testassert.NoErr(t, err)
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Unresolve{Fence: v.ledger.Record, At: v.ledger.Rev, Launcher: true, Window: true}}
	}, true, func() error { _, err := UnresolveExecution(root, moved, "tmux:s:w:p", "late step failed"); return err })
	observed := bound(t, root, id)
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Adopt{Fence: v.ledger.Record, Decision: true, Identity: true}}
	}, true, func() error { _, err := AdoptExecution(root, observed, "user:adopt"); return err })
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Adopt{Fence: v.ledger.Record, Decision: true, Identity: true}}
	}, false, func() error { _, err := AdoptExecution(root, observed, "user:adopt"); return err })
}

// A window restore of a caller that owns no pending record refines the ledger
// kernel.
func TestWindowRestoreRefinesKernels(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "lifecycle-restore")
	id := s.Entry.TaskID
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "codex"})))
	current := bound(t, root, id)
	text, err := setExecutionField(current.Text, FieldWindow, FieldSession, "tmux:s:w:p")
	testassert.NoErr(t, err)
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Restore{At: v.ledger.Rev, Same: true, Changed: true}}
	}, true, func() error { return RollbackDocument(root, current.Entry, text, "") })
}

// A coordinator recovery reset refines both kernels (theorem 2).
func TestRecoverResetRefinesKernels(t *testing.T) {
	root := tempBoard(t)
	ids, c := blockedGroup(t, root)
	lifecycleRefines(t, root, ids[0], func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return []cardlifecycle.Event{cardlifecycle.Recover{Cas: true, Blocked: true, Unbound: true, Settled: true}},
			[]executionledger.Event{executionledger.Recover{At: v.ledger.Rev, Unbound: true, Cas: true}}
	}, true, func() error {
		_, err := RecoverCoordinator(context.Background(), root, recoverRequest(c, ids[0]), transactionRevision(t, root, ids[0]))
		return err
	})
}

// A dispatch accepted by a card already in working stays in its column and
// refines the card kernel (theorem 2); the same move without an authorization
// is outside the transition table and refused.
func TestDispatchSameColumnMoveRefinesKernels(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "lifecycle-dispatch")
	id := s.Entry.TaskID
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "working")))
	lifecycleRefines(t, root, id, cardOnly(cardlifecycle.Move{To: cardlifecycle.ColumnWorking}), false, func() error {
		_, err := MoveEntry(transactionSnapshot(t, root, id).Entry, root, "working")
		return err
	})
	d := prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), "sync-one"))
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return []cardlifecycle.Event{cardlifecycle.DispatchMove{Authorized: true}}, []executionledger.Event{executionledger.Write{At: v.ledger.Rev}}
	}, true, func() error { _, err := dispatchMove(t, root, d, "working"); return err })
}

// A plain start confirmation refines the ledger kernel; a retry is a replay.
func TestPlainConfirmRefinesKernels(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "lifecycle-confirm")
	id := s.Entry.TaskID
	moved, err := BeginTaskStart(s.Entry, root, TaskStartInput{Owner: "codex", Session: "codex"})
	testassert.NoErr(t, err)
	confirm := func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Confirm{Fence: v.ledger.Record, Match: true}}
	}
	lifecycleRefines(t, root, id, confirm, true, func() error { return ConfirmTaskStart(root, moved) })
	lifecycleRefines(t, root, id, confirm, true, func() error { return ConfirmTaskStart(root, moved) })
}

// The first write after an old takeover stores its handoff link; the
// projection already counts it, so the write refines the ledger kernel.
func TestLegacyTakeoverFirstWriteRefinesKernels(t *testing.T) {
	root := tempBoard(t)
	s := legacyTakenOverCard(t, root, "lifecycle-legacy")
	id := s.Entry.TaskID
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Field{Fence: v.ledger.Record, Text: true}}
	}, true, func() error {
		_, err := RecordExecutionWindow(root, bound(t, root, id).Entry, "tmux:drifted", "")
		return err
	})
}

// Revisions and counters beyond the kernel's uint32 parameters keep every
// decision: the exact revision is current, an older one is stale, and a cursor
// older than the record cannot unresolve it.
func TestLargeRevisionsKeepLedgerDecisions(t *testing.T) {
	const rev = uint64(1) << 40
	s := Snapshot{Entry: Entry{TaskID: "20261114-large-task", State: "working"}, Revision: rev, Text: "x"}
	cur := ExecutionRecord{ID: "big", Cycle: planCycle(s), Kind: ExecutionStart, Status: ExecutionPending, Revision: rev - 3}
	chain := make([]ExecutionTransition, 1<<10)
	for i := range chain {
		chain[i] = ExecutionTransition{FromRecord: "big", ToRecord: "big"}
	}
	k, err := projectLedger(s, executionLedger{task: s.Entry.TaskID, current: &cur, chain: chain})
	testassert.NoErr(t, err)
	fence := k.fence(executionLedger{current: &cur}, s, ExecutionFence{RecordID: "big", Cycle: cur.Cycle})
	for _, c := range []struct {
		e    executionledger.Event
		want bool
	}{
		{executionledger.Write{At: k.at(rev)}, true},
		{executionledger.Write{At: k.at(rev - 1)}, false},
		{executionledger.Write{At: k.at(rev - 1<<31)}, false},
		{executionledger.Unresolve{Fence: fence, At: k.at(rev - 2), Launcher: true}, true},
		{executionledger.Unresolve{Fence: fence, At: k.at(rev - 4), Launcher: true}, false},
		{executionledger.Unresolve{Fence: fence + 1, At: k.at(rev), Launcher: true}, false},
	} {
		if _, ok := executionledger.Step(k.state, c.e, k.params); ok != c.want {
			t.Fatalf("%+v on %+v: %v, want %v", c.e, k.state, ok, c.want)
		}
	}
}

// A fenced field write on a card whose revision is beyond the kernel's uint32
// parameters refines the ledger kernel with the operation's revision base.
func TestLargeRevisionFieldWriteRefinesKernels(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "lifecycle-large")
	id := s.Entry.TaskID
	moved, err := BeginTaskStart(s.Entry, root, TaskStartInput{Owner: "codex", Session: "codex"})
	testassert.NoErr(t, err)
	version, err := readVersion(root, id)
	testassert.NoErr(t, err)
	version.Revision = 1 << 40
	if err = writeJSON(root, control(root, "versions", id+".json"), version, true); err != nil {
		t.Fatal(err)
	}
	cursor := transactionSnapshot(t, root, id).Entry
	cursor.Version.fence = moved.Version.fence
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Field{Fence: v.ledger.Record, Text: true}}
	}, true, func() error { _, err := RecordExecutionWindow(root, cursor, "tmux:s:w:p", ""); return err })
	if got := transactionSnapshot(t, root, id).Revision; got != 1<<40+1 {
		t.Fatalf("revision %d", got)
	}
}

func reclaimMember(t *testing.T, root, id, decision string) error {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	_, err := MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "pi", Decision: decision})
	return err
}

// reviewedMember is a never-dispatched member the checkpoint saw in review.
func reviewedMember(t *testing.T, root, slug string) (string, CoordinatorCheckpoint) {
	t.Helper()
	s := coordinatorTodo(t, root, slug)
	id := s.Entry.TaskID
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "pi"})))
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, id))
	gatePlan(t, root, []string{id}, noReviewRequirements())
	moveMember(t, root, id, "review")
	return id, coordinatorReconcile(t, root, c)
}

func rebindPlan(t *testing.T, root, id string) {
	t.Helper()
	p, err := ReviewTaskProgress(root, id)
	testassert.NoErr(t, err)
	plan, err := ReadReviewPlan(root, p.PlanID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: plan.Revision, RebindCycles: p.RebindCycles, Author: "coordinator", Basis: "reclaim 后重绑"}))
}

func TestReclaimFromReviewRequiresDecision(t *testing.T) {
	root := tempBoard(t)
	id, _ := reviewedMember(t, root, "needs-decision")
	before := transactionSnapshot(t, root, id)
	for _, decision := range []string{"", " "} {
		testassert.Err(t, reclaimMember(t, root, id, decision), "reclaim accepted decision %q", decision)
	}
	after := transactionSnapshot(t, root, id)
	testassert.False(t, after.Revision != before.Revision || after.Entry.State != "review", "refused reclaim had a side effect")
}

func TestReclaimWritesDispatchlessHandoff(t *testing.T) {
	root := tempBoard(t)
	id, c := reviewedMember(t, root, "dispatchless")
	before := transactionSnapshot(t, root, id)
	testassert.NoErr(t, reclaimMember(t, root, id, "user-ref"))
	after := transactionSnapshot(t, root, id)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		chain, err := lifecycleHandoffs(tx, after, planCycle(before), nil)
		if err != nil {
			return err
		}
		want := lifecycleHandoff{Kind: "reclaim", OldCycle: planCycle(before), NewCycle: planCycle(after), Decision: "user-ref", Owner: "pi", CardRevision: before.Revision + 1}
		testassert.False(t, len(chain) != 1 || chain[0] != want, "handoff chain: %+v", chain)
		return nil
	}))
	rebindPlan(t, root, id)
	c = coordinatorReconcile(t, root, c)
	if got := c.Members[id]; got.Cycle != planCycle(after) || len(got.Handoffs) != 1 {
		t.Fatalf("checkpoint did not follow the reclaim: %+v", got)
	}
	// The group still wraps up after the reclaim.
	moveMember(t, root, id, "review")
	c = coordinatorReconcile(t, root, c)
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	d := prepareTestDispatch(t, root, coordinatorWrapInput(t, root, id, "wrap-reclaimed"))
	verify := func(context.Context, CoordinatorGitFacts) error { return nil }
	testassert.NoErr(t, testassert.ErrOf(ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), verify)))
	for _, state := range []string{"working", "done"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, state)))
	}
	c, err := ReadCoordinatorCheckpoint(root, coordinatorGroup)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), verify)))
}

func TestReclaimRejectsUnreleasedBinding(t *testing.T) {
	root := tempBoard(t)
	id, _ := reviewedMember(t, root, "still-bound")
	s := transactionSnapshot(t, root, id)
	d := prepareTestDispatch(t, root, dispatchInput(s, "completed-sync"))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "review")))
	before := transactionSnapshot(t, root, id)
	testassert.Err(t, reclaimMember(t, root, id, "user-ref"), "reclaim accepted while a completed dispatch is unreleased")
	if after := transactionSnapshot(t, root, id); after.Revision != before.Revision || after.Entry.State != "review" {
		t.Fatal("refused reclaim had a side effect")
	}
}

// A dispatch cycle ends with a release, so a later cycle without one may still
// hand off although the card holds an older completed dispatch.
func TestDispatchlessHandoffFollowsReleasedCycle(t *testing.T) {
	root := tempBoard(t)
	id, c := reviewedMember(t, root, "released-then-plain")
	s := transactionSnapshot(t, root, id)
	done := prepareTestDispatch(t, root, dispatchInput(s, "older-completed"))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, done, "working")))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, done, "review")))
	s = transactionSnapshot(t, root, id)
	cancelled := prepareTestDispatch(t, root, dispatchInput(s, "older-cancelled"))
	testassert.NoErr(t, EndDispatch(root, id, cancelled.Input.ID, cancelled.Revision, DispatchCancelled, "释放绑定"))
	testassert.NoErr(t, reclaimMember(t, root, id, "first-reclaim"))
	moveMember(t, root, id, "review")
	testassert.NoErr(t, reclaimMember(t, root, id, "second-reclaim"))
	rebindPlan(t, root, id)
	if got := coordinatorReconcile(t, root, c).Members[id]; len(got.Handoffs) != 2 {
		t.Fatalf("handoff chain: %+v", got.Handoffs)
	}
}

func TestLifecycleHandoffsRejectUnprovenDispatchlessRecords(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, root, id string)
		change  func(*lifecycleHandoff)
	}{
		{name: "blank decision", change: func(h *lifecycleHandoff) { h.Decision = " " }},
		{name: "revision not advancing", change: func(h *lifecycleHandoff) { h.CardRevision = 0 }},
		{name: "old cycle has a release", prepare: func(t *testing.T, root, id string) {
			s := transactionSnapshot(t, root, id)
			d := prepareTestDispatch(t, root, dispatchInput(s, "released"))
			testassert.NoErr(t, EndDispatch(root, id, d.Input.ID, d.Revision, DispatchCancelled, "释放绑定"))
		}},
		{name: "old cycle holds a completed dispatch", prepare: func(t *testing.T, root, id string) {
			s := transactionSnapshot(t, root, id)
			d := prepareTestDispatch(t, root, dispatchInput(s, "unreleased"))
			testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
			testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "review")))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			id, _ := reviewedMember(t, root, "forged")
			if tc.prepare != nil {
				tc.prepare(t, root, id)
			}
			s := transactionSnapshot(t, root, id)
			from := planCycle(s)
			text, err := NewClaimMetadata(s.Text)
			testassert.NoErr(t, err)
			to := planCycle(Snapshot{Entry: s.Entry, Text: text})
			h := lifecycleHandoff{Kind: "reclaim", OldCycle: from, NewCycle: to, Decision: "forged", Owner: "pi", CardRevision: s.Revision + 1}
			if tc.change != nil {
				tc.change(&h)
			}
			text = appendLifecycleRecord(text, "LIFECYCLE_DECISION", lifecycleJSON(h))
			testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error { return tx.Put(id, "spec.md", text) }))
			s = transactionSnapshot(t, root, id)
			testassert.Err(t, WithTransaction(root, LockScope{Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
				_, e := lifecycleHandoffs(tx, s, from, nil)
				return e
			}), "unproven dispatchless handoff accepted")
		})
	}
}

func startAttemptFixture(t *testing.T, root string, original Snapshot) Entry {
	t.Helper()
	moved, err := BeginTaskStart(original.Entry, root, TaskStartInput{Owner: "codex"})
	testassert.NoErr(t, err)
	return moved
}

func TestStartResultsFenceRetryAndPreserveTaskRevision(t *testing.T) {
	root := tempBoard(t)
	original := coordinatorTodo(t, root, "attempt-fence")
	first := startAttemptFixture(t, root, original)
	firstCycle := planCycle(transactionSnapshot(t, root, original.Entry.TaskID))
	// A coordinator first appearing during a launch cannot adopt metadata as
	// confirmation, even though it never observed the original todo snapshot.
	c := coordinatorClaim(t, root, original.Entry.TaskID)
	c = coordinatorReconcile(t, root, c)
	testassert.True(t, c.Members[original.Entry.TaskID].AwaitingStart, "mid-launch claim confirmed execution")
	testassert.NoErr(t, RollbackDocument(root, first, original.Text, "todo"))
	second := startAttemptFixture(t, root, transactionSnapshot(t, root, original.Entry.TaskID))
	testassert.NotEq(t, firstCycle, planCycle(transactionSnapshot(t, root, original.Entry.TaskID)), "rollback retry reused execution cycle")
	testassert.Err(t, ConfirmTaskStart(root, first), "stale launcher confirmed a same-minute retry")
	c = coordinatorReconcile(t, root, c)
	testassert.True(t, c.Members[original.Entry.TaskID].AwaitingStart, "retry confirmed without result")
	// A fast executor can write or move before launcher confirmation. Success
	// changes only result evidence, preserving the newer task and its revision.
	s := transactionSnapshot(t, root, original.Entry.TaskID)
	updateSnapshot(t, root, s, s.Text+"\n新作者工作记录。\n")
	s = transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "review")))
	before := transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.NoErr(t, ConfirmTaskStart(root, second))
	after := transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.False(t, after.Revision != before.Revision || after.Text != before.Text || after.Entry.State != "review", "success overwrote fast executor work")
	c = coordinatorReconcile(t, root, c)
	testassert.False(t, c.Members[original.Entry.TaskID].AwaitingStart, "successful result not consumed")
	testassert.NoErr(t, ConfirmTaskStart(root, second), "success replay failed")
	testassert.DeepEq(t, coordinatorReconcile(t, root, c), c, "success replay changed checkpoint")
	testassert.Err(t, RollbackDocument(root, second, original.Text, "todo"), "stale rollback erased executor work")
}

func TestConfirmTaskStartAcceptsBoundDiscoveredSession(t *testing.T) {
	root := tempBoard(t)
	original := coordinatorTodo(t, root, "discovered-session")
	moved, err := BeginTaskStart(original.Entry, root, TaskStartInput{Owner: "devin", Session: "devin"})
	testassert.NoErr(t, err)
	c := coordinatorClaim(t, root, original.Entry.TaskID)
	c = coordinatorReconcile(t, root, c)
	testassert.True(t, c.Members[original.Entry.TaskID].AwaitingStart, "pending start was treated as confirmed")
	testassert.Err(t, ConfirmTaskStartSession(root, moved, "codex", "devin exact-session"), "mismatched pending session was accepted")
	if got := MetadataFrom(transactionSnapshot(t, root, original.Entry.TaskID).Text, FieldSession); got != "devin" {
		t.Fatalf("failed confirmation changed session to %q", got)
	}
	testassert.NoErr(t, ConfirmTaskStartSession(root, moved, "devin", "devin exact-session"))
	testassert.Eq(t, MetadataFrom(transactionSnapshot(t, root, original.Entry.TaskID).Text, FieldSession), "devin exact-session", "confirmed session")
	c = coordinatorReconcile(t, root, c)
	testassert.False(t, c.Members[original.Entry.TaskID].AwaitingStart, "atomic session confirmation was not consumed")
}

func TestStartOriginalDamageStopsRecovery(t *testing.T) {
	for _, damage := range []string{"pending", "rollback", "success", "current", "unobserved-current", "adopted-rollback"} {
		t.Run(damage, func(t *testing.T) {
			root := tempBoard(t)
			original := coordinatorTodo(t, root, "damaged-start")
			c := coordinatorClaim(t, root, original.Entry.TaskID)
			first := startAttemptFixture(t, root, original)
			if damage != "unobserved-current" {
				c = coordinatorReconcile(t, root, c)
			}
			id := c.Members[original.Entry.TaskID].StartAttempt
			path := executionPath(original.Entry.TaskID, id, "pending")
			if damage == "rollback" || damage == "adopted-rollback" {
				testassert.NoErr(t, RollbackDocument(root, first, original.Text, "todo"))
				startAttemptFixture(t, root, transactionSnapshot(t, root, original.Entry.TaskID))
				path = executionPath(original.Entry.TaskID, id, "result")
				if damage == "adopted-rollback" {
					c = coordinatorReconcile(t, root, c)
				}
			}
			if damage == "success" {
				testassert.NoErr(t, ConfirmTaskStart(root, first))
				path = executionPath(original.Entry.TaskID, id, "result")
			}
			if damage == "current" || damage == "unobserved-current" {
				path = original.Entry.TaskID + "/current.json"
			}
			testassert.NoErr(t, os.Remove(control(root, "groups", taskStartGroup, path)))
			testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil)), "missing start original accepted")
			after, err := ReadCoordinatorCheckpoint(root, c.GroupID)
			testassert.NoErr(t, err)
			m := after.Members[original.Entry.TaskID]
			testassert.NotNil(t, m.Blocked, "damage left no reason")
			m.Blocked = nil
			if !reflect.DeepEqual(m, c.Members[original.Entry.TaskID]) {
				t.Fatal("damage moved the mirror", err)
			}
		})
	}
}

func TestConfirmedStartCannotBeRolledBackOrSilentlyReplaced(t *testing.T) {
	root := tempBoard(t)
	original := coordinatorTodo(t, root, "confirmed-start")
	moved := startAttemptFixture(t, root, original)
	testassert.NoErr(t, ConfirmTaskStart(root, moved))
	c := coordinatorClaim(t, root, original.Entry.TaskID)
	c = coordinatorReconcile(t, root, c)
	before := transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.Err(t, RollbackDocument(root, moved, original.Text, "todo"), "confirmed launcher rolled back")
	after := transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.False(t, after.Text != before.Text || after.Revision != before.Revision, "rejected rollback changed task")
	text, err := setMetadata(after.Text, FieldStartedAt, "2026-09-08 10:01")
	testassert.NoErr(t, err)
	testassert.NoErr(t, fixtureWrite(root, after.Entry, text))
	testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil)), "confirmed cycle silently replaced")
}

func TestStartRollbackProofRevokesPrematureCursorAndAllowsManualClaim(t *testing.T) {
	for _, observedRollback := range []bool{true, false} {
		t.Run(map[bool]string{true: "observed-rollback", false: "missed-rollback"}[observedRollback], func(t *testing.T) {
			root := tempBoard(t)
			original := coordinatorTodo(t, root, "premature")
			c := coordinatorClaim(t, root, original.Entry.TaskID)
			moved := startAttemptFixture(t, root, original)
			s := transactionSnapshot(t, root, original.Entry.TaskID)
			// Preserve a cursor shaped like the earlier metadata-only implementation.
			testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{c.GroupID}}, func(tx *Transaction) error {
				c.Members[original.Entry.TaskID] = CoordinatorMember{Revision: s.Revision, Cycle: planCycle(s), State: "working"}
				c.Revision++
				return putCheckpoint(tx, &c)
			}))
			testassert.NoErr(t, RollbackDocument(root, moved, original.Text, "todo"))
			if observedRollback {
				c = coordinatorReconcile(t, root, c)
				testassert.True(t, c.Members[original.Entry.TaskID].AwaitingStart, "exact rollback proof did not revoke temporary binding")
			}
			s = transactionSnapshot(t, root, original.Entry.TaskID)
			testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "codex"})))
			c = coordinatorReconcile(t, root, c)
			testassert.False(t, c.Members[original.Entry.TaskID].AwaitingStart, "explicit manual claim blocked")
			testassert.DeepEq(t, coordinatorReconcile(t, root, c), c, "manual claim did not remain stable")

		})
	}
}

func TestStartSuccessAndRollbackHaveOneWinner(t *testing.T) {
	root := tempBoard(t)
	original := coordinatorTodo(t, root, "result-race")
	c := coordinatorClaim(t, root, original.Entry.TaskID)
	moved := startAttemptFixture(t, root, original)
	independent := transactionSnapshot(t, root, original.Entry.TaskID)
	ready := make(chan struct{})
	results := make(chan error, 2)
	go func() { <-ready; results <- ConfirmTaskStart(root, moved) }()
	go func() { <-ready; results <- RollbackDocument(root, independent.Entry, original.Text, "todo") }()
	close(ready)
	winners := 0
	for range 2 {
		if <-results == nil {
			winners++
		}
	}
	testassert.Eq(t, winners, 1, "start result winners=%d", winners)
	c = coordinatorReconcile(t, root, c)
	s := transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.Eq(t, c.Members[original.Entry.TaskID].AwaitingStart, (s.Entry.State == "todo"), "result disagrees with committed task")
}

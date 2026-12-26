package board

import (
	"context"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
	"github.com/dualface/kander/v2/internal/statemachine/executionledger"
	"github.com/dualface/kander/v2/internal/testassert"
)

type kernelView struct {
	card   cardlifecycle.State
	ledger executionledger.State
}

func observeKernels(t *testing.T, root, id string) kernelView {
	t.Helper()
	v, _ := observeKernelsAt(t, root, id, nil)
	return v
}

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

type lifecycleSteps func(before kernelView) ([]cardlifecycle.Event, []executionledger.Event)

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

func moveSteps(to cardlifecycle.Column, col executionledger.Col) lifecycleSteps {
	return func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return []cardlifecycle.Event{cardlifecycle.Move{To: to}}, []executionledger.Event{executionledger.Relocate{At: v.ledger.Rev, To: col}}
	}
}

func TestLifecycleMovesRefineKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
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

	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return []cardlifecycle.Event{cardlifecycle.Move{To: cardlifecycle.ColumnTrash, Member: false}},
			[]executionledger.Event{executionledger.Relocate{At: v.ledger.Rev, To: executionledger.ColClosed}}
	}, true, move("trash", MoveOptions{Result: "trashed", Reason: "superseded", Decision: "user:trash"}))
	if v := observeKernels(t, root, id); v.card.Excluded {
		t.Fatal("trashing a group member records no exclusion")
	}
}

func TestContractUpdatesRefineKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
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

func TestStartAndTakeoverRefineKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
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

	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Field{Fence: v.ledger.Record - 1, Text: true}}
	}, false, func() error { _, err := RecordExecutionWindow(root, moved, "tmux:s:w:q", ""); return err })
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Rollback{Fence: v.ledger.Record, At: v.ledger.Rev, Launcher: true, RestoredKind: executionledger.KindStart, RestoredStatus: executionledger.StatusRunning}}
	}, true, func() error { return RollbackDocument(root, taker.Entry, original.Text, "") })
}

func TestStartRollbackRefinesKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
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

func TestUnresolveAndAdoptRefineKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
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

func TestWindowRestoreRefinesKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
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

func TestPlainConfirmRefinesKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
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

func TestLegacyTakeoverFirstWriteRefinesKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := legacyTakenOverCard(t, root, "lifecycle-legacy")
	id := s.Entry.TaskID
	lifecycleRefines(t, root, id, func(v kernelView) ([]cardlifecycle.Event, []executionledger.Event) {
		return nil, []executionledger.Event{executionledger.Field{Fence: v.ledger.Record, Text: true}}
	}, true, func() error {
		_, err := RecordExecutionWindow(root, bound(t, root, id).Entry, "tmux:drifted", "")
		return err
	})
}

func TestLargeRevisionsKeepLedgerDecisions(t *testing.T) {
	t.Parallel()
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

func TestLargeRevisionFieldWriteRefinesKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := coordinatorTodo(t, root, "lifecycle-large")
	id := s.Entry.TaskID
	moved, err := BeginTaskStart(s.Entry, root, TaskStartInput{Owner: "codex", Session: "codex"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, testStoreWrite(root, func(tx *Tx) error {
		row, _, err := tx.GetTaskRow(id)
		if err != nil {
			return err
		}
		spec, _, err := tx.ReadDocument(id, "spec.md")
		if err != nil {
			return err
		}
		return tx.PutTaskRaw(id, row.Summary.State, 1<<40, row.OperationID, row.ContractFrozen, string(spec), row.ClaimJSON)
	}))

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

func reviewedMember(t *testing.T, root, slug string) string {
	t.Helper()
	s := coordinatorTodo(t, root, slug)
	id := s.Entry.TaskID
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "pi"})))

	gatePlan(t, root, []string{id}, noReviewRequirements())
	moveMember(t, root, id, "review")
	return id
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
	t.Parallel()
	root := memBoard(t)
	id := reviewedMember(t, root, "needs-decision")
	before := transactionSnapshot(t, root, id)
	for _, decision := range []string{"", " "} {
		testassert.Err(t, reclaimMember(t, root, id, decision), "reclaim accepted decision %q", decision)
	}
	after := transactionSnapshot(t, root, id)
	testassert.False(t, after.Revision != before.Revision || after.Entry.State != "review", "refused reclaim had a side effect")
}

func TestReclaimWritesDispatchlessHandoff(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := reviewedMember(t, root, "dispatchless")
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
	moveMember(t, root, id, "review")
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))

}

func startAttemptFixture(t *testing.T, root string, original Snapshot) Entry {
	t.Helper()
	moved, err := BeginTaskStart(original.Entry, root, TaskStartInput{Owner: "codex"})
	testassert.NoErr(t, err)

	return moved
}

func TestStartResultsFenceRetryAndPreserveTaskRevision(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	original := coordinatorTodo(t, root, "attempt-fence")
	first := startAttemptFixture(t, root, original)
	firstCycle := planCycle(transactionSnapshot(t, root, original.Entry.TaskID))

	testassert.NoErr(t, RollbackDocument(root, first, original.Text, "todo"))

	second := startAttemptFixture(t, root, transactionSnapshot(t, root, original.Entry.TaskID))
	testassert.NotEq(t, firstCycle, planCycle(transactionSnapshot(t, root, original.Entry.TaskID)), "rollback retry reused execution cycle")
	testassert.Err(t, ConfirmTaskStart(root, first), "stale launcher confirmed a same-minute retry")

	s := transactionSnapshot(t, root, original.Entry.TaskID)
	updateSnapshot(t, root, s, s.Text+"\n新作者工作记录。\n")
	s = transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "review")))

	before := transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.NoErr(t, ConfirmTaskStart(root, second))

	after := transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.False(t, after.Revision != before.Revision || after.Text != before.Text || after.Entry.State != "review", "success overwrote fast executor work")

	testassert.NoErr(t, ConfirmTaskStart(root, second), "success replay failed")
	testassert.Err(t, RollbackDocument(root, second, original.Text, "todo"), "stale rollback erased executor work")
}

func TestConfirmTaskStartAcceptsBoundDiscoveredSession(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	original := coordinatorTodo(t, root, "discovered-session")
	moved, err := BeginTaskStart(original.Entry, root, TaskStartInput{Owner: "devin", Session: "devin"})
	testassert.NoErr(t, err)

	testassert.Err(t, ConfirmTaskStartSession(root, moved, "codex", "devin exact-session"), "mismatched pending session was accepted")

	if got := MetadataFrom(transactionSnapshot(t, root, original.Entry.TaskID).Text, FieldSession); got != "devin" {
		t.Fatalf("failed confirmation changed session to %q", got)
	}
	testassert.NoErr(t, ConfirmTaskStartSession(root, moved, "devin", "devin exact-session"))
	testassert.Eq(t, MetadataFrom(transactionSnapshot(t, root, original.Entry.TaskID).Text, FieldSession), "devin exact-session", "confirmed session")

}

func TestConfirmedStartCannotBeRolledBackOrSilentlyReplaced(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	original := coordinatorTodo(t, root, "confirmed-start")
	moved := startAttemptFixture(t, root, original)
	testassert.NoErr(t, ConfirmTaskStart(root, moved))

	before := transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.Err(t, RollbackDocument(root, moved, original.Text, "todo"), "confirmed launcher rolled back")

	after := transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.False(t, after.Text != before.Text || after.Revision != before.Revision, "rejected rollback changed task")

}

func TestStartRollbackProofRevokesPrematureCursorAndAllowsManualClaim(t *testing.T) {
	t.Parallel()
	for _, observedRollback := range []bool{true, false} {
		t.Run(map[bool]string{true: "observed-rollback", false: "missed-rollback"}[observedRollback], func(t *testing.T) {
			root := memBoard(t)
			original := coordinatorTodo(t, root, "premature")
			moved := startAttemptFixture(t, root, original)
			s := transactionSnapshot(t, root, original.Entry.TaskID)
			testassert.NoErr(t, RollbackDocument(root, moved, original.Text, "todo"))

			if observedRollback {
				testassert.Eq(t, transactionSnapshot(t, root, original.Entry.TaskID).Entry.State, "todo")
			}
			s = transactionSnapshot(t, root, original.Entry.TaskID)
			testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "codex"})))

		})
	}
}

func TestStartSuccessAndRollbackHaveOneWinner(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	original := coordinatorTodo(t, root, "result-race")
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

	s := transactionSnapshot(t, root, original.Entry.TaskID)
	testassert.True(t, s.Entry.State == "working" || s.Entry.State == "todo")
}

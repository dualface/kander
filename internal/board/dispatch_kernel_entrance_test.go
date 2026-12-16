package board

import (
	"strconv"
	"strings"
	"testing"
	"time"

	dispatchkernel "github.com/dualface/kander/v2/internal/statemachine/dispatch"
	"github.com/dualface/kander/v2/internal/testassert"
)

func projectDispatchAt(t *testing.T, root, id, record string, base *uint64) *dispatchView {
	t.Helper()
	var v *dispatchView
	err := WithTransaction(root, LockScope{Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		s, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		var d *Dispatch
		if record != "" {
			read, err := readDispatch(tx, id, record)
			if err != nil {
				return err
			}
			d = &read
		}
		v = projectDispatchBase(s, d, base)
		return nil
	})
	testassert.NoErr(t, err)

	return v
}

func dispatchRefines(t *testing.T, root, id, from, to string, origin uint64, event func(before *dispatchView) dispatchkernel.Event, accepted bool, fn func() error) {
	t.Helper()
	before := projectDispatchAt(t, root, id, from, nil)
	e := event(before)
	err := fn()
	after := projectDispatchAt(t, root, id, to, &before.base)
	if !accepted {
		testassert.Err(t, err, "refused %T succeeded", e)
		testassert.False(t, testassert.OkOf(before.next(e)), "kernel accepts %T on %+v", e, before.state)
		testassert.Eq(t, after.state, before.state, "refused %T changed the projection: %+v -> %+v", e, before.state, after.state)

		return
	}
	testassert.NoErr(t, err, "%T", e)

	want, ok := before.next(e)
	testassert.True(t, ok, "kernel refuses %T on %+v", e, before.state)

	after.state.Round += origin
	testassert.Eq(t, after.state, want, "%T: projection %+v, kernel %+v", e, after.state, want)
}

func rewriteDispatch(t *testing.T, root string, d Dispatch, mutate func(*Dispatch)) Dispatch {
	t.Helper()
	oldEpoch := d.Authorization.Epoch
	mutate(&d)
	err := WithTransaction(root, LockScope{Tasks: []string{d.Input.TaskID}}, func(tx *Transaction) error {
		s, err := tx.Snapshot(d.Input.TaskID)
		if err != nil {
			return err
		}
		for name, value := range map[string]any{"intent": d, "state": d} {
			if err := tx.Put(d.Input.TaskID, dispatchPath(d.Input.ID, name), reviewJSON(value)); err != nil {
				return err
			}
		}
		for name, receipt := range map[string]*DispatchReceipt{"accepted": d.Accepted, "completed": d.Completed} {
			if receipt != nil && d.Authorization.Epoch != oldEpoch {
				if err := tx.Put(d.Input.TaskID, dispatchPath(d.Input.ID, name+"-"+strconv.FormatUint(d.Authorization.Epoch, 10)), reviewJSON(receipt)); err != nil {
					return err
				}
			}
		}
		if d.Authorization.Epoch == oldEpoch || authFrom(s.Text).DispatchID != d.Input.ID {
			return nil
		}
		text, err := setMetadata(s.Text, "EXECUTION_EPOCH", strconv.FormatUint(d.Authorization.Epoch, 10))
		if err != nil {
			return err
		}
		return tx.Put(d.Input.TaskID, "spec.md", text)
	})
	testassert.NoErr(t, err)

	read, err := ReadDispatch(root, d.Input.TaskID, d.Input.ID)
	testassert.NoErr(t, err)

	return read
}

func expiredInput(s Snapshot, id string) DispatchInput {
	in := dispatchInput(s, id)
	in.CreatedAt = time.Now().UTC().Add(-10 * time.Minute)
	in.ConfirmBy = in.CreatedAt.Add(5 * time.Minute)
	return in
}

func prepareEvent(free, room bool, col dispatchkernel.Col) func(*dispatchView) dispatchkernel.Event {
	return func(*dispatchView) dispatchkernel.Event {
		return dispatchkernel.Prepare{Kind: dispatchkernel.KindSync, Col: col, Free: free, Room: room}
	}
}

func prepareFn(root string, in DispatchInput) func() error {
	return func() error { _, err := PrepareDispatch(root, in); return err }
}

func TestDispatchPrepareRefinesKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := dispatchCard(t, root, "kernel-prepare")
	id := s.Entry.TaskID
	one := dispatchInput(s, "one")
	dispatchRefines(t, root, id, "", "one", 0, prepareEvent(true, true, dispatchkernel.ColReview), true, prepareFn(root, one))
	retry := func(same bool) func(*dispatchView) dispatchkernel.Event {
		return func(*dispatchView) dispatchkernel.Event { return dispatchkernel.Retry{Same: same} }
	}
	dispatchRefines(t, root, id, "one", "one", 0, retry(true), true, prepareFn(root, one))
	changed := one
	changed.Message += "!"
	dispatchRefines(t, root, id, "one", "one", 0, retry(false), false, prepareFn(root, changed))

	dispatchRefines(t, root, id, "one", "one", 0, prepareEvent(true, true, dispatchkernel.ColReview), false, prepareFn(root, dispatchInput(s, "two")))
	d, err := ReadDispatch(root, id, "one")
	testassert.NoErr(t, err)

	for _, target := range []string{"working", "review"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, target)))
	}

	dispatchRefines(t, root, id, "one", "two", 1, prepareEvent(true, true, dispatchkernel.ColReview), true, prepareFn(root, dispatchInput(s, "two")))
	if got := projectDispatchAt(t, root, id, "two", nil).binding.Epoch; got != 2 {
		t.Fatalf("epoch of the next round %d", got)
	}

	idle := transactionCard(t, root, "kernel-prepare-idle", false)
	dispatchRefines(t, root, idle.Entry.TaskID, "", "", 0, prepareEvent(true, true, dispatchkernel.ColOther), false, prepareFn(root, dispatchInput(idle, "idle")))

	started := startedCard(t, root, "kernel-prepare-start")
	startedSnap := transactionSnapshot(t, root, started.TaskID)
	dispatchRefines(t, root, started.TaskID, "", "", 0, prepareEvent(false, true, dispatchkernel.ColWorking), false, prepareFn(root, dispatchInput(startedSnap, "start")))
}

func TestDispatchPrepareEpochRefinesKernel(t *testing.T) {
	t.Parallel()
	for _, epoch := range []uint64{1 << 31, 1 << 40, ^uint64(0) - 1, ^uint64(0)} {
		root := memBoard(t)
		s := dispatchCard(t, root, "kernel-epoch")
		id := s.Entry.TaskID
		d := prepareTestDispatch(t, root, dispatchInput(s, "one"))
		for _, target := range []string{"working", "review"} {
			testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, target)))
		}
		d, err := ReadDispatch(root, id, "one")
		testassert.NoErr(t, err)

		d = rewriteDispatch(t, root, d, func(d *Dispatch) { d.Authorization.Epoch = epoch })
		room := epoch != ^uint64(0)
		dispatchRefines(t, root, id, "one", map[bool]string{true: "two", false: "one"}[room], 1, prepareEvent(true, room, dispatchkernel.ColReview), room, prepareFn(root, dispatchInput(s, "two")))
	}
}

func attemptEvent(a ExecutionAuthorization, cas, before bool) func(*dispatchView) dispatchkernel.Event {
	return func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(a)
		return dispatchkernel.Attempt{AuthRound: round, AuthEpoch: epoch, Cas: cas, Cycle: true, Evidence: true, Before: before}
	}
}

func reauthorizeEvent(a ExecutionAuthorization, room, fresh, before bool) func(*dispatchView) dispatchkernel.Event {
	return func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(a)
		return dispatchkernel.Reauthorize{AuthRound: round, AuthEpoch: epoch, Cas: true, Room: room, Cycle: true, Fresh: fresh, Before: before}
	}
}

func TestDispatchAttemptAndReauthorizeRefineKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := dispatchCard(t, root, "kernel-attempt")
	id := s.Entry.TaskID
	text, _ := setMetadata(s.Text, FieldSession, "codex original-session")
	text, _ = setMetadata(text, FieldWindow, "herdr:t1:p1")
	text, _ = setMetadata(text, FieldOwner, "codex")
	testassert.NoErr(t, fixtureWrite(root, s.Entry, text))

	d := prepareTestDispatch(t, root, dispatchInput(s, "one"))
	attempt := func(expected uint64) func() error {
		return func() error { _, err := BeginDispatchAttempt(root, id, "one", expected); return err }
	}
	dispatchRefines(t, root, id, "one", "one", 0, attemptEvent(d.Authorization, false, true), false, attempt(d.Revision+1))
	dispatchRefines(t, root, id, "one", "one", 0, attemptEvent(d.Authorization, true, true), true, attempt(d.Revision))
	d, _ = ReadDispatch(root, id, "one")
	dispatchRefines(t, root, id, "one", "one", 0, attemptEvent(d.Authorization, true, true), true, attempt(d.Revision))
	d, _ = ReadDispatch(root, id, "one")

	reauthorize := func(stopped ...WrapUpExitEvidence) func() error {
		return func() error {
			cur, _ := ReadDispatch(root, id, "one")
			_, err := ReauthorizeDispatch(root, id, "one", cur.Revision, stopped...)
			return err
		}
	}
	dispatchRefines(t, root, id, "one", "one", 0, reauthorizeEvent(d.Authorization, true, false, true), true, reauthorize())
	d, _ = ReadDispatch(root, id, "one")
	testassert.False(t, d.Authorization.Epoch != 2 || d.State != DispatchPrepared, "reauthorized %+v", d)
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))

	dispatchRefines(t, root, id, "one", "one", 0, reauthorizeEvent(d.Authorization, true, false, true), false, reauthorize())
	exit := stoppedDispatchFixture(transactionSnapshot(t, root, id))
	d, _ = ReadDispatch(root, id, "one")
	alive := exit
	alive.Outcome = "alive"
	dispatchRefines(t, root, id, "one", "one", 0, reauthorizeEvent(d.Authorization, true, false, true), false, reauthorize(alive))
	if st := projectDispatchAt(t, root, id, "one", nil).state; !st.AcceptedReceipt || st.CompletedReceipt {
		t.Fatalf("accepted round holds receipts %+v", st)
	}
	dispatchRefines(t, root, id, "one", "one", 0, reauthorizeEvent(d.Authorization, true, true, true), true, reauthorize(exit))

	if st := projectDispatchAt(t, root, id, "one", nil).state; st.AcceptedReceipt || st.CompletedReceipt {
		t.Fatalf("reauthorized round keeps receipts %+v", st)
	}
	d, _ = ReadDispatch(root, id, "one")

	for _, target := range []string{"working", "review"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, target)))
	}
	d, _ = ReadDispatch(root, id, "one")
	dispatchRefines(t, root, id, "one", "one", 0, reauthorizeEvent(d.Authorization, true, true, true), false, reauthorize())
	dispatchRefines(t, root, id, "one", "one", 0, attemptEvent(d.Authorization, true, true), false, attempt(d.Revision))

	other := dispatchCard(t, root, "kernel-attempt-late")
	late := prepareTestDispatch(t, root, expiredInput(other, "late"))
	oid := other.Entry.TaskID
	dispatchRefines(t, root, oid, "late", "late", 0, attemptEvent(late.Authorization, true, false), false, func() error {
		_, err := BeginDispatchAttempt(root, oid, "late", late.Revision)
		return err
	})
	dispatchRefines(t, root, oid, "late", "late", 0, reauthorizeEvent(late.Authorization, true, false, false), false, func() error {
		_, err := ReauthorizeDispatch(root, oid, "late", late.Revision)
		return err
	})
	late = rewriteDispatch(t, root, late, func(d *Dispatch) { d.Authorization.Epoch = ^uint64(0); d.Input = prepareFresh(d.Input) })
	dispatchRefines(t, root, oid, "late", "late", 0, reauthorizeEvent(late.Authorization, false, false, true), false, func() error {
		_, err := ReauthorizeDispatch(root, oid, "late", late.Revision)
		return err
	})
}

func prepareFresh(in DispatchInput) DispatchInput {
	in.ConfirmBy = time.Now().UTC().Add(time.Hour)
	return in
}

func acceptEvent(a ExecutionAuthorization, rec, before bool) func(*dispatchView) dispatchkernel.Event {
	return func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(a)
		return dispatchkernel.Accept{AuthRound: round, AuthEpoch: epoch, Rec: rec, Cycle: true, Before: before}
	}
}

func completeEvent(a ExecutionAuthorization, toDone, same bool, col dispatchkernel.Col) func(*dispatchView) dispatchkernel.Event {
	return func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(a)
		return dispatchkernel.Complete{AuthRound: round, AuthEpoch: epoch, Rec: true, Cycle: true, ToDone: toDone, Commit: true, Evidence: true, Disp: true, Same: same, Col: col}
	}
}

func TestDispatchAcceptAndCompleteRefineKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := dispatchCard(t, root, "kernel-move")
	id := s.Entry.TaskID
	d := prepareTestDispatch(t, root, dispatchInput(s, "one"))
	move := func(a ExecutionAuthorization, target, commit string) func() error {
		return func() error {
			_, err := MoveWithOptions(transactionSnapshot(t, root, id).Entry, root, target, MoveOptions{Authorization: a, DeliveryCommit: commit})
			return err
		}
	}
	commit := strings.Repeat("b", 40)
	foreign := ExecutionAuthorization{DispatchID: d.Authorization.DispatchID, Epoch: d.Authorization.Epoch + 1}
	dispatchRefines(t, root, id, "one", "one", 0, acceptEvent(foreign, true, true), false, move(foreign, "working", ""))
	other := ExecutionAuthorization{DispatchID: "another", Epoch: 1}
	dispatchRefines(t, root, id, "one", "one", 0, acceptEvent(other, true, true), false, move(other, "working", ""))

	dispatchRefines(t, root, id, "one", "one", 0, completeEvent(d.Authorization, false, false, dispatchkernel.ColReview), false, move(d.Authorization, "review", commit))
	dispatchRefines(t, root, id, "one", "one", 0, acceptEvent(d.Authorization, true, true), true, move(d.Authorization, "working", ""))

	dispatchRefines(t, root, id, "one", "one", 0, acceptEvent(d.Authorization, true, true), true, move(d.Authorization, "working", ""))
	dispatchRefines(t, root, id, "one", "one", 0, completeEvent(foreign, false, false, dispatchkernel.ColWorking), false, move(foreign, "review", commit))

	dispatchRefines(t, root, id, "one", "one", 0, completeEvent(d.Authorization, true, false, dispatchkernel.ColWorking), false, move(d.Authorization, "done", commit))
	dispatchRefines(t, root, id, "one", "one", 0, completeEvent(d.Authorization, false, false, dispatchkernel.ColWorking), true, move(d.Authorization, "review", commit))

	dispatchRefines(t, root, id, "one", "one", 0, completeEvent(d.Authorization, false, true, dispatchkernel.ColReview), true, move(d.Authorization, "review", commit))
	dispatchRefines(t, root, id, "one", "one", 0, completeEvent(d.Authorization, false, false, dispatchkernel.ColReview), false, move(d.Authorization, "review", strings.Repeat("c", 40)))

	late := dispatchCard(t, root, "kernel-move-late")
	lid := late.Entry.TaskID
	l := prepareTestDispatch(t, root, expiredInput(late, "late"))
	dispatchRefines(t, root, lid, "late", "late", 0, acceptEvent(l.Authorization, true, false), false, func() error {
		_, err := MoveWithOptions(transactionSnapshot(t, root, lid).Entry, root, "working", MoveOptions{Authorization: l.Authorization})
		return err
	})
}

func endEvent(d Dispatch, cas, decided, toFailed bool) func(*dispatchView) dispatchkernel.Event {
	return func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(d.Authorization)
		return dispatchkernel.End{AuthRound: round, AuthEpoch: epoch, Cas: cas, Room: true, Cycle: true, Decided: decided, ToFailed: toFailed}
	}
}

func TestDispatchEndRefinesKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := dispatchCard(t, root, "kernel-end")
	id := s.Entry.TaskID
	d := prepareTestDispatch(t, root, dispatchInput(s, "one"))
	end := func(d Dispatch, expected uint64, state DispatchState, decisions ...string) func() error {
		return func() error { return EndDispatch(root, id, d.Input.ID, expected, state, "fixture", decisions...) }
	}
	dispatchRefines(t, root, id, "one", "one", 0, endEvent(d, false, false, true), false, end(d, d.Revision+1, DispatchFailed))
	dispatchRefines(t, root, id, "one", "one", 0, endEvent(d, true, false, true), true, end(d, d.Revision, DispatchFailed))

	released, _ := ReadDispatch(root, id, "one")
	dispatchRefines(t, root, id, "one", "one", 0, endEvent(released, true, true, true), false, end(released, released.Revision, DispatchFailed, "user"))
	dispatchRefines(t, root, id, "one", "two", 1, prepareEvent(true, true, dispatchkernel.ColReview), true, prepareFn(root, dispatchInput(s, "two")))

	two, _ := ReadDispatch(root, id, "two")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, two, "working")))

	two, _ = ReadDispatch(root, id, "two")
	dispatchRefines(t, root, id, "two", "two", 0, endEvent(two, true, false, false), false, end(two, two.Revision, DispatchCancelled))
	dispatchRefines(t, root, id, "two", "two", 0, endEvent(two, true, true, false), true, end(two, two.Revision, DispatchCancelled, "user"))

	third := dispatchCard(t, root, "kernel-end-legacy")
	tid := third.Entry.TaskID
	legacy := prepareTestDispatch(t, root, dispatchInput(third, "legacy"))
	legacy = rewriteDispatch(t, root, legacy, func(d *Dispatch) { d.State, d.Reason = DispatchFailed, "legacy" })
	endLegacy := func(state DispatchState, decisions ...string) func() error {
		return func() error { return EndDispatch(root, tid, "legacy", legacy.Revision, state, "fixture", decisions...) }
	}
	dispatchRefines(t, root, tid, "legacy", "legacy", 0, endEvent(legacy, true, true, false), false, endLegacy(DispatchCancelled, "user"))
	dispatchRefines(t, root, tid, "legacy", "legacy", 0, endEvent(legacy, true, false, true), false, endLegacy(DispatchFailed))
	dispatchRefines(t, root, tid, "legacy", "legacy", 0, endEvent(legacy, true, true, true), true, endLegacy(DispatchFailed, "user"))

	done := dispatchCard(t, root, "kernel-end-completed")
	did := done.Entry.TaskID
	c := prepareTestDispatch(t, root, dispatchInput(done, "completed"))
	for _, target := range []string{"working", "review"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, c, target)))
	}
	c, _ = ReadDispatch(root, did, "completed")
	dispatchRefines(t, root, did, "completed", "completed", 0, endEvent(c, true, true, true), false, func() error {
		return EndDispatch(root, did, "completed", c.Revision, DispatchFailed, "fixture", "user")
	})
}

func TestDispatchCycleRefinesKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := dispatchCard(t, root, "kernel-cycle")
	id := s.Entry.TaskID
	d := prepareTestDispatch(t, root, dispatchInput(s, "one"))
	d = rewriteDispatch(t, root, d, func(d *Dispatch) { d.Cycle = "stale-cycle" })
	cycle := func(f func(*dispatchView) dispatchkernel.Event) func(*dispatchView) dispatchkernel.Event {
		return func(v *dispatchView) dispatchkernel.Event { return f(v) }
	}
	dispatchRefines(t, root, id, "one", "one", 0, cycle(func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(d.Authorization)
		return dispatchkernel.Attempt{AuthRound: round, AuthEpoch: epoch, Cas: true, Evidence: true, Before: true}
	}), false, func() error { _, err := BeginDispatchAttempt(root, id, "one", d.Revision); return err })
	dispatchRefines(t, root, id, "one", "one", 0, cycle(func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(d.Authorization)
		return dispatchkernel.Reauthorize{AuthRound: round, AuthEpoch: epoch, Cas: true, Room: true, Before: true}
	}), false, func() error { _, err := ReauthorizeDispatch(root, id, "one", d.Revision); return err })
	dispatchRefines(t, root, id, "one", "one", 0, cycle(func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(d.Authorization)
		return dispatchkernel.Accept{AuthRound: round, AuthEpoch: epoch, Rec: true, Before: true}
	}), false, func() error {
		_, err := MoveWithOptions(transactionSnapshot(t, root, id).Entry, root, "working", MoveOptions{Authorization: d.Authorization})
		return err
	})
	dispatchRefines(t, root, id, "one", "one", 0, cycle(func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(d.Authorization)
		return dispatchkernel.End{AuthRound: round, AuthEpoch: epoch, Cas: true, Room: true, Decided: true, ToFailed: true}
	}), false, func() error { return EndDispatch(root, id, "one", d.Revision, DispatchFailed, "fixture", "user") })
	dispatchRefines(t, root, id, "one", "one", 0, cycle(func(*dispatchView) dispatchkernel.Event {
		return dispatchkernel.Cancel{Reasoned: true, AuthOk: true}
	}), false, func() error {
		_, err := MoveWithOptions(transactionSnapshot(t, root, id).Entry, root, "trash", MoveOptions{Result: "trashed", Reason: "fixture", Decision: "user"})
		return err
	})

	other := coordinatorCard(t, root, "kernel-cycle-accepted")
	oid := other.Entry.TaskID
	a := prepareTestDispatch(t, root, dispatchInput(other, "accepted"))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, a, "working")))

	a, _ = ReadDispatch(root, oid, "accepted")
	a = rewriteDispatch(t, root, a, func(d *Dispatch) { d.Cycle = "stale-cycle" })
	dispatchRefines(t, root, oid, "accepted", "accepted", 0, cycle(func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(a.Authorization)
		return dispatchkernel.Complete{AuthRound: round, AuthEpoch: epoch, Rec: true, Commit: true, Evidence: true, Disp: true, Col: dispatchkernel.ColWorking}
	}), false, func() error {
		_, err := MoveWithOptions(transactionSnapshot(t, root, oid).Entry, root, "review", MoveOptions{Authorization: a.Authorization, DeliveryCommit: strings.Repeat("b", 40)})
		return err
	})
	entry := transactionSnapshot(t, root, oid).Entry
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, entry)))

	dispatchRefines(t, root, oid, "accepted", "accepted", 0, cycle(func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(a.Authorization)
		return dispatchkernel.Retain{AuthRound: round, AuthEpoch: epoch, Decided: true, Rev: true, Rec: true}
	}), false, func() error {
		_, err := BeginTakeover(root, entry, TakeoverInput{Owner: "codex", Session: "next", Decision: "user", Dispatch: &DispatchTakeover{Authorization: a.Authorization, Revision: a.Revision, Mode: "retain"}})

		return err
	})
}

func TestDispatchTerminationRefinesKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := dispatchCard(t, root, "kernel-terminate")
	id := s.Entry.TaskID
	prepareTestDispatch(t, root, dispatchInput(s, "one"))
	trash := func(o MoveOptions) func() error {
		return func() error {
			_, err := MoveWithOptions(transactionSnapshot(t, root, id).Entry, root, "trash", o)
			return err
		}
	}
	cancel := func(reasoned bool) func(*dispatchView) dispatchkernel.Event {
		return func(*dispatchView) dispatchkernel.Event {
			return dispatchkernel.Cancel{Reasoned: reasoned, AuthOk: true, Cycle: true}
		}
	}
	dispatchRefines(t, root, id, "one", "one", 0, cancel(false), false, trash(MoveOptions{Result: "trashed", Reason: "fixture"}))
	dispatchRefines(t, root, id, "one", "one", 0, cancel(true), true, trash(MoveOptions{Result: "trashed", Reason: "fixture", Decision: "user"}))
	if got, _ := ReadDispatch(root, id, "one"); got.State != DispatchCancelled || got.Reason != "fixture" {
		t.Fatalf("cancelled %+v", got)
	}

	other := dispatchCard(t, root, "kernel-terminate-failed")
	oid := other.Entry.TaskID
	d := prepareTestDispatch(t, root, dispatchInput(other, "failed"))
	rewriteDispatch(t, root, d, func(d *Dispatch) { d.State, d.Reason = DispatchFailed, "legacy" })
	dispatchRefines(t, root, oid, "failed", "failed", 0, cancel(true), true, func() error {
		_, err := MoveWithOptions(transactionSnapshot(t, root, oid).Entry, root, "trash", MoveOptions{Result: "trashed", Reason: "fixture", Decision: "user"})
		return err
	})
}

func retainEvent(a ExecutionAuthorization, decided, rev bool) func(*dispatchView) dispatchkernel.Event {
	return func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(a)
		return dispatchkernel.Retain{AuthRound: round, AuthEpoch: epoch, Decided: decided, Rev: rev, Rec: true, Cycle: true}
	}
}

func TestDispatchRetainRefinesKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := coordinatorCard(t, root, "kernel-retain")
	id := s.Entry.TaskID
	d := prepareTestDispatch(t, root, dispatchInput(s, "one"))
	current := transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, current.Entry)))

	takeover := func(revision uint64, decision string) func() error {
		return func() error {
			_, err := BeginTakeover(root, current.Entry, TakeoverInput{Owner: "codex", Session: "next", Decision: decision, Dispatch: &DispatchTakeover{Authorization: d.Authorization, Revision: revision, Mode: "retain"}})

			return err
		}
	}
	dispatchRefines(t, root, id, "one", "one", 0, retainEvent(d.Authorization, true, false), false, takeover(d.Revision+1, "user"))
	dispatchRefines(t, root, id, "one", "one", 0, retainEvent(d.Authorization, true, true), true, takeover(d.Revision, "user"))

	done := coordinatorCard(t, root, "kernel-retain-completed")
	did := done.Entry.TaskID
	c := prepareTestDispatch(t, root, dispatchInput(done, "completed"))
	for _, target := range []string{"working", "review"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, c, target)))
	}
	c, _ = ReadDispatch(root, did, "completed")
	entry := transactionSnapshot(t, root, did).Entry
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, entry)))

	dispatchRefines(t, root, did, "completed", "completed", 0, retainEvent(c.Authorization, true, true), false, func() error {
		_, err := BeginTakeover(root, entry, TakeoverInput{Owner: "codex", Session: "next", Decision: "user", Dispatch: &DispatchTakeover{Authorization: c.Authorization, Revision: c.Revision, Mode: "retain"}})

		return err
	})
}

func execEvent(a ExecutionAuthorization, before, author bool) func(*dispatchView) dispatchkernel.Event {
	return func(v *dispatchView) dispatchkernel.Event {
		round, epoch := v.pair(a)
		return dispatchkernel.Exec{AuthRound: round, AuthEpoch: epoch, Rec: true, Before: before, Author: author}
	}
}

func TestDispatchExecutorWritesRefineKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := dispatchCard(t, root, "kernel-exec")
	id := s.Entry.TaskID
	write := func(a ExecutionAuthorization, name string) func() error {
		return func() error {
			cur := transactionSnapshot(t, root, id)
			return UpdateDocument(root, id, UpdateOptions{Document: name, Text: "note", ExpectedRevision: cur.Revision, Authorization: a})
		}
	}
	none := ExecutionAuthorization{}
	dispatchRefines(t, root, id, "", "", 0, execEvent(none, true, true), true, write(none, "one.md"))
	phantom := ExecutionAuthorization{DispatchID: "phantom", Epoch: 1}
	dispatchRefines(t, root, id, "", "", 0, execEvent(phantom, true, true), false, write(phantom, "two.md"))
	d := prepareTestDispatch(t, root, dispatchInput(s, "one"))

	dispatchRefines(t, root, id, "one", "one", 0, execEvent(none, true, true), false, write(none, "three.md"))
	foreign := ExecutionAuthorization{DispatchID: d.Authorization.DispatchID, Epoch: d.Authorization.Epoch + 1}
	dispatchRefines(t, root, id, "one", "one", 0, execEvent(foreign, true, true), false, write(foreign, "four.md"))
	dispatchRefines(t, root, id, "one", "one", 0, execEvent(d.Authorization, true, true), false, write(d.Authorization, "five.md"))

	read := func(a ExecutionAuthorization) func() error {
		return func() error { _, err := ReadExecutionSnapshot(root, id, a); return err }
	}
	dispatchRefines(t, root, id, "one", "one", 0, execEvent(d.Authorization, true, false), true, read(d.Authorization))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))

	dispatchRefines(t, root, id, "one", "one", 0, execEvent(d.Authorization, true, true), true, write(d.Authorization, "six.md"))

	late := dispatchCard(t, root, "kernel-exec-late")
	lid := late.Entry.TaskID
	l := prepareTestDispatch(t, root, expiredInput(late, "late"))
	dispatchRefines(t, root, lid, "late", "late", 0, execEvent(l.Authorization, false, false), false, func() error {
		_, err := ReadExecutionSnapshot(root, lid, l.Authorization)
		return err
	})

	for _, target := range []string{"review"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, target)))
	}
	dispatchRefines(t, root, id, "one", "one", 0, func(v *dispatchView) dispatchkernel.Event {
		return execEvent(d.Authorization, true, false)(v)
	}, false, read(d.Authorization))
}

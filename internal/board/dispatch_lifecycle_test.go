package board

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func endDispatchCommand(t *testing.T, d Dispatch, verb, decision string) {
	t.Helper()
	testassert.Eq(t, endDispatchCmd(verb, d.Input.TaskID, d.Input.ID, d.Revision, "executor stopped", decision), 0, "dispatch %s", verb)
}

func TestDispatchReleaseCommandsFenceOldAuthorization(t *testing.T) {
	for _, verb := range []string{"fail", "cancel"} {
		t.Run(verb, func(t *testing.T) {
			root := tempBoard(t)
			s := dispatchCard(t, root, "release")
			d := prepareTestDispatch(t, root, dispatchInput(s, "release-one"))
			testassert.NotEq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "claude", Decision: "user-reclaim"}), 0, "active grant reclaimed")
			before := transactionSnapshot(t, root, s.Entry.TaskID)
			testassert.NotEq(t, endDispatchCmd(verb, s.Entry.TaskID, d.Input.ID, 999, "reason", "decision"), 0, "stale termination accepted")
			testassert.NotEq(t, endDispatchCmd(verb, s.Entry.TaskID, d.Input.ID, 1, "reason", " "), 0, "empty explicit decision accepted")
			if got := transactionSnapshot(t, root, s.Entry.TaskID); got.Revision != before.Revision {
				t.Fatal("rejected command wrote card")
			}
			endDispatchCommand(t, d, verb, "user-stop")
			s = transactionSnapshot(t, root, s.Entry.TaskID)
			historical, err := ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
			testassert.NoErr(t, err)
			if authFrom(s.Text) != (ExecutionAuthorization{}) || s.Revision != before.Revision+1 || historical.Release == nil || historical.Release.Decision != "user-stop" || historical.Release.Termination.Decision != "user-stop" {
				t.Fatal("termination and release not atomic", historical)
			}
			for _, target := range []string{"working", "review", "done"} {
				o := MoveOptions{Authorization: d.Authorization, DeliveryCommit: strings.Repeat("b", 40), Disposition: &ArtifactReference{TaskID: s.Entry.TaskID, Path: "spec.md"}}
				if target == "working" {
					o.DeliveryCommit = ""
					o.Disposition = nil
				}
				if _, err := MoveWithOptions(s.Entry, root, target, o); err == nil {
					t.Fatal("old epoch moved", target)
				}
			}
			testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: s.Text + "\nold writer\n", ExpectedRevision: s.Revision, Authorization: d.Authorization}), "old epoch authored")
			stale := s.Entry
			stale.Version.authorization = d.Authorization
			testassert.Err(t, fixtureWrite(root, stale, strings.Replace(s.Text, "- WINDOW:", "- WINDOW: stale", 1)), "old epoch changed WINDOW")
			testassert.NotEq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "claude"}), 0, "released reclaim lacked decision")
			testassert.Eq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "claude", Decision: "user-reclaim"}), 0, "authorized reclaim failed")
			current := transactionSnapshot(t, root, s.Entry.TaskID)
			testassert.False(t, MetadataFrom(current.Text, FieldOwner) != "claude" || MetadataFrom(current.Text, FieldStartedAt) == "" || planCycle(current) == planCycle(s) || !strings.Contains(current.Text, `"decision_reference":"user-reclaim"`), "missing handoff")
			testassert.Err(t, UpdateDocument(root, current.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: current.Text + "\nold writer\n", ExpectedRevision: current.Revision, Authorization: d.Authorization}), "old epoch survived reclaim")
			testassert.NoErr(t, testassert.ErrOf(ReadDispatch(root, s.Entry.TaskID, d.Input.ID)), "history lost")
		})
	}
}

func TestLegacyTerminalReleasePreservesOriginalsAndRejectsNewBinding(t *testing.T) {
	for _, state := range []DispatchState{DispatchFailed, DispatchCancelled} {
		t.Run(string(state), func(t *testing.T) {
			root := tempBoard(t)
			s := dispatchCard(t, root, "legacy-release")
			d := prepareTestDispatch(t, root, dispatchInput(s, "legacy-one"))
			testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
			d, _ = ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
			// Reproduce a pre-upgrade state, whose terminal command retained the binding.
			d.State, d.Reason, d.Revision = state, "historical reason", d.Revision+1
			testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}}, func(tx *Transaction) error { return putDispatch(tx, d) }))
			s = transactionSnapshot(t, root, s.Entry.TaskID)
			original, err := os.ReadFile(filepath.Join(s.Entry.Path, dispatchPath(d.Input.ID, "intent")))
			testassert.NoErr(t, err)
			testassert.Err(t, EndDispatch(root, s.Entry.TaskID, d.Input.ID, d.Revision, state, "new reason"), "legacy release without decision")
			verb := "fail"
			if state == DispatchCancelled {
				verb = "cancel"
			}
			endDispatchCommand(t, d, verb, "legacy-release-decision")
			released, err := ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
			if err != nil || released.Reason != "historical reason" || released.Accepted == nil || !released.Release.Legacy {
				t.Fatal("legacy history replaced", err)
			}
			s = transactionSnapshot(t, root, s.Entry.TaskID)
			if _, err := os.Stat(filepath.Join(s.Entry.Path, dispatchPath(d.Input.ID, "termination"))); !os.IsNotExist(err) {
				t.Fatal("legacy termination fabricated", err)
			}
			after, err := os.ReadFile(filepath.Join(s.Entry.Path, dispatchPath(d.Input.ID, "intent")))
			if err != nil || string(original) != string(after) {
				t.Fatal("intent rewritten", err)
			}
			newer := prepareTestDispatch(t, root, dispatchInput(s, "newer"))
			testassert.Err(t, EndDispatch(root, s.Entry.TaskID, d.Input.ID, released.Revision, state, "reason", "another decision"), "old release removed newer binding")
			testassert.Eq(t, authFrom(transactionSnapshot(t, root, s.Entry.TaskID).Text), newer.Authorization, "new binding changed")
		})
	}
}

func TestDecisionOnlyAppliesToReclaim(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "ordinary-claim")
	testassert.NotEq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "codex", Decision: "unused"}), 0, "ordinary claim accepted decision")
	testassert.Eq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "codex"}), 0, "ordinary claim failed")
	first := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(first.Entry, root, "review")))
	testassert.NotEq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "codex"}), 0, "never-bound reclaim skipped decision")
	testassert.Eq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "codex", Decision: "reclaim"}), 0, "never-bound reclaim failed")
	second := transactionSnapshot(t, root, s.Entry.TaskID)
	// Equalize the display timestamp; the fresh claim component alone must differ.
	second.Text = strings.Replace(second.Text, MetadataFrom(second.Text, FieldStartedAt), MetadataFrom(first.Text, FieldStartedAt), 1)
	testassert.False(t, planCycle(first) == planCycle(second) || claimIdentity(first.Text) == claimIdentity(second.Text), "same-minute claim reused cycle")
	legacy := Snapshot{Entry: s.Entry, Text: "- STARTED_AT: 2026-01-01 00:00\n"}
	testassert.Eq(t, planCycle(legacy), ReviewDigest([]byte(s.Entry.TaskID+"\n2026-01-01 00:00")), "legacy cycle changed")
}

func TestCoordinatorAndReviewRecoverReleasedReclaim(t *testing.T) {
	for _, launch := range []string{"manual", "succeeded", "rolled-back"} {
		t.Run(launch, func(t *testing.T) {
			root := tempBoard(t)
			s := coordinatorTodo(t, root, "handoff")
			c := coordinatorClaim(t, root, s.Entry.TaskID)
			if launch != "manual" {
				entry := startAttemptFixture(t, root, s)
				if launch == "succeeded" {
					testassert.NoErr(t, ConfirmTaskStart(root, entry))
				} else {
					testassert.NoErr(t, RollbackDocument(root, entry, s.Text, "todo"))
					testassert.Eq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "codex"}), 0, "claim after rollback")
				}
			} else if moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "codex"}) != 0 {
				t.Fatal("manual claim failed")
			}
			c = coordinatorReconcile(t, root, c)
			s = transactionSnapshot(t, root, s.Entry.TaskID)
			p := gatePlan(t, root, []string{s.Entry.TaskID}, noReviewRequirements())
			s = transactionSnapshot(t, root, s.Entry.TaskID)
			testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "review")))
			s = transactionSnapshot(t, root, s.Entry.TaskID)
			d := prepareTestDispatch(t, root, dispatchInput(s, "handoff-dispatch"))
			c = coordinatorReconcile(t, root, c)
			original := c
			endDispatchCommand(t, d, "fail", "stop-decision")
			unbound := coordinatorReconcile(t, root, c)
			testassert.False(t, unbound.Members[s.Entry.TaskID].Dispatch != nil || len(unbound.Members[s.Entry.TaskID].ReleasedDispatches) != 1, "release not checkpointed")
			testassert.Eq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "claude", Decision: "reclaim-decision"}), 0, "reclaim failed")
			progress, err := ReviewTaskProgress(root, s.Entry.TaskID)
			if err != nil || progress.Status != "requirements-needed" || len(progress.RebindCycles) != 1 {
				t.Fatal(progress, err)
			}
			testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, RebindCycles: progress.RebindCycles, Author: "claude", Basis: "reclaim-decision"}))
			c = coordinatorReconcile(t, root, unbound)
			m := c.Members[s.Entry.TaskID]
			testassert.False(t, m.Cycle != progress.RebindCycles[s.Entry.TaskID] || len(m.Handoffs) != 1 || m.StartAttempt != original.Members[s.Entry.TaskID].StartAttempt, "cycle handoff not consumed")
			testassert.DeepEq(t, coordinatorReconcile(t, root, c), c, "handoff replay changed checkpoint")
			// Reconcile a previously observed bound member directly across both changes.
			old := original.Members[s.Entry.TaskID]
			err = WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}, Groups: []string{taskStartGroup, reviewControlGroup}}, func(tx *Transaction) error {
				next, e := reconcileCoordinatorMember(context.Background(), tx, &coordinatorPass{}, s.Entry.TaskID, old, CoordinatorObservation{Revision: transactionRevision(t, root, s.Entry.TaskID)})
				testassert.False(t, e == nil && (next.Dispatch != nil || next.Cycle != m.Cycle), "old bound cursor not recovered")
				return e
			})
			testassert.NoErr(t, err)
		})
	}
}

// Read the persisted revision without entering another board transaction.
func transactionRevision(t *testing.T, root, id string) uint64 {
	t.Helper()
	v, err := readVersion(root, id)
	testassert.NoErr(t, err)
	return v.Revision
}

func TestCoordinatorRejectsMissingReleaseAndHandoffEvidence(t *testing.T) {
	for _, damage := range []string{"termination", "release", "handoff", "unproven-unbind", "replay-release", "replay-handoff"} {
		t.Run(damage, func(t *testing.T) {
			root := tempBoard(t)
			s := coordinatorTodo(t, root, "missing-evidence")
			testassert.Eq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "codex"}), 0, "claim")
			s = transactionSnapshot(t, root, s.Entry.TaskID)
			testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "review")))
			s = transactionSnapshot(t, root, s.Entry.TaskID)
			d := prepareTestDispatch(t, root, dispatchInput(s, "evidence"))
			c := coordinatorClaim(t, root, s.Entry.TaskID)
			c = coordinatorReconcile(t, root, c)
			if damage == "unproven-unbind" {
				s = transactionSnapshot(t, root, s.Entry.TaskID)
				text, _ := setMetadata(s.Text, "DISPATCH_ID", "")
				text, _ = setMetadata(text, "EXECUTION_EPOCH", "")
				testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}}, func(tx *Transaction) error { return tx.Put(s.Entry.TaskID, "spec.md", text) }))
			} else {
				endDispatchCommand(t, d, "cancel", "decision")
				if damage == "replay-release" {
					c = coordinatorReconcile(t, root, c)
				}
				if damage == "handoff" || damage == "replay-handoff" {
					testassert.Eq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "claude", Decision: "reclaim"}), 0, "reclaim")
					if damage == "replay-handoff" {
						c = coordinatorReconcile(t, root, c)
					}
					s = transactionSnapshot(t, root, s.Entry.TaskID)
					lines := strings.Split(s.Text, "\n")
					var kept []string
					for _, line := range lines {
						if !strings.Contains(line, `"kind":"reclaim"`) {
							kept = append(kept, line)
						}
					}
					testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}}, func(tx *Transaction) error { return tx.Put(s.Entry.TaskID, "spec.md", strings.Join(kept, "\n")) }))
				} else {
					s = transactionSnapshot(t, root, s.Entry.TaskID)
					testassert.NoErr(t, os.Remove(filepath.Join(s.Entry.Path, dispatchPath(d.Input.ID, strings.TrimPrefix(damage, "replay-")))))
				}
			}
			if _, err := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil); err == nil {
				t.Fatal("missing evidence accepted", damage)
			}
			after, err := ReadCoordinatorCheckpoint(root, c.GroupID)
			testassert.NoErr(t, err)
			coordinatorOnlyBlocked(t, c, after)
		})
	}
}

func TestReleasedEpochCannotSubmitDisposition(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "released-author")
	gatePlan(t, root, []string{id}, archiveRequirements())
	input := archiveInput([]string{id}, "pm-release", "PMQA")
	input.FindingsSchema = 1
	finding := ReviewFinding{ID: "PM-1", Tier: "medium", Text: "fixture finding", Evidence: "fixture"}
	run := gateRun(t, root, input, ReviewFindings{Findings: []ReviewFinding{finding}, NonBlocking: []ReviewFinding{}})
	assignGate(t, root, run, map[string][]string{finding.ID: {id}})
	s := transactionSnapshot(t, root, id)
	d := prepareTestDispatch(t, root, dispatchInput(s, "author-round"))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	d, _ = ReadDispatch(root, id, d.Input.ID)
	endDispatchCommand(t, d, "fail", "stop")
	s = transactionSnapshot(t, root, id)
	record := ReviewDisposition{RecordID: "stale-author", RunID: run.RunID, FindingID: finding.ID, BatchID: run.BatchID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: finding.Text, Status: "confirmed", Basis: "stale epoch", Authorization: &d.Authorization}
	testassert.Err(t, SubmitReviewDisposition(root, record, s.Revision), "released epoch submitted disposition")
}

func TestTerminalReleaseRejectsWrongStateOrSupersededBinding(t *testing.T) {
	for _, kind := range []string{"mismatched-failed", "mismatched-cancelled", "completed", "superseded-failed", "superseded-cancelled"} {
		t.Run(kind, func(t *testing.T) {
			root := tempBoard(t)
			s := dispatchCard(t, root, "terminal-rejection")
			d := prepareTestDispatch(t, root, dispatchInput(s, "old-terminal"))
			verb := "fail"
			if kind == "completed" {
				testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
				testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "review")))
				d, _ = ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
			} else {
				// Reproduce an old terminal record that still owns the binding and has no release.
				d.State, d.Reason, d.Revision = DispatchFailed, "legacy", d.Revision+1
				if strings.HasSuffix(kind, "cancelled") {
					d.State = DispatchCancelled
					verb = "cancel"
				}
				testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}}, func(tx *Transaction) error { return putDispatch(tx, d) }))
				if strings.HasPrefix(kind, "mismatched") {
					if verb == "fail" {
						verb = "cancel"
					} else {
						verb = "fail"
					}
				}
			}
			if strings.HasPrefix(kind, "superseded") {
				s = transactionSnapshot(t, root, s.Entry.TaskID)
				prepareTestDispatch(t, root, dispatchInput(s, "new-active"))
			}
			before := transactionSnapshot(t, root, s.Entry.TaskID)
			testassert.NotEq(t, endDispatchCmd(verb, s.Entry.TaskID, d.Input.ID, d.Revision, "release", "user-decision"), 0, "invalid terminal release accepted")
			after := transactionSnapshot(t, root, s.Entry.TaskID)
			testassert.False(t, before.Text != after.Text || before.Revision != after.Revision, "rejection changed card or newer binding")
			unchanged, err := ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
			if err != nil || !reflect.DeepEqual(unchanged, d) {
				t.Fatal("rejection changed old terminal facts", err)
			}
		})
	}
}

func completedRound(t *testing.T, root, id, name string) Dispatch {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	d := prepareTestDispatch(t, root, dispatchInput(s, name))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "review")))
	read, err := ReadDispatch(root, id, name)
	testassert.NoErr(t, err)
	return read
}

func TestPrepareRecordsCycleAndPredecessor(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "round-chain")
	id := s.Entry.TaskID
	first := completedRound(t, root, id, "round-one")
	testassert.False(t, first.Cycle != planCycle(s) || first.PreviousID != "" || first.Schema != dispatchSchema, "first %+v", first)
	second := prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), "round-two"))
	testassert.Eq(t, second.PreviousID, first.Input.ID, "second %+v", second)
}

func TestDispatchTransitionsRefuseAnotherCycle(t *testing.T) {
	stale := func(t *testing.T, root, id string, d Dispatch) {
		t.Helper()
		path := filepath.Join(transactionSnapshot(t, root, id).Entry.Path, "dispatches", d.Input.ID)
		for _, name := range []string{"state.json", "intent.json"} {
			data, err := os.ReadFile(filepath.Join(path, name))
			testassert.NoErr(t, err)
			if err = os.WriteFile(filepath.Join(path, name), []byte(strings.ReplaceAll(string(data), d.Cycle, "earlier-cycle")), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	changed := func(t *testing.T, err error) {
		t.Helper()
		var e *Error
		testassert.False(t, !errors.As(err, &e) || e.Code != "board.dispatch_cycle_changed", "err=%v", err)
	}
	t.Run("accept", func(t *testing.T) {
		root := tempBoard(t)
		s := dispatchCard(t, root, "cycle-accept")
		d := prepareTestDispatch(t, root, dispatchInput(s, "stale-round"))
		stale(t, root, s.Entry.TaskID, d)
		_, err := dispatchMove(t, root, d, "working")
		changed(t, err)
	})
	t.Run("end", func(t *testing.T) {
		root := tempBoard(t)
		s := dispatchCard(t, root, "cycle-end")
		d := prepareTestDispatch(t, root, dispatchInput(s, "stale-round"))
		stale(t, root, s.Entry.TaskID, d)
		changed(t, EndDispatch(root, s.Entry.TaskID, d.Input.ID, d.Revision, DispatchCancelled, "stop"))
	})
	t.Run("settle", func(t *testing.T) {
		root := tempBoard(t)
		s := dispatchCard(t, root, "cycle-settle")
		d := completedRound(t, root, s.Entry.TaskID, "stale-round")
		stale(t, root, s.Entry.TaskID, d)
		changed(t, SettleDispatch(root, s.Entry.TaskID, d.Input.ID, d.Revision))
	})
}

func TestReleaseCycleEqualsDispatchCycle(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "release-cycle")
	d := prepareTestDispatch(t, root, dispatchInput(s, "released-round"))
	testassert.NoErr(t, EndDispatch(root, s.Entry.TaskID, d.Input.ID, d.Revision, DispatchCancelled, "stop"))
	read, err := ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
	testassert.False(t, err != nil || read.Release.Cycle != read.Cycle, "release %+v %v", read.Release, err)
}

// A dispatch in flight across the upgrade has no cycle and must not become a dead end.
func TestSchemaOneDispatchStaysUsable(t *testing.T) {
	downgrade := func(t *testing.T, root, id string, d Dispatch) {
		t.Helper()
		path := filepath.Join(transactionSnapshot(t, root, id).Entry.Path, "dispatches", d.Input.ID)
		for _, name := range []string{"state.json", "intent.json"} {
			data, err := os.ReadFile(filepath.Join(path, name))
			testassert.NoErr(t, err)
			text := strings.Replace(string(data), `"schema":2`, `"schema":1`, 1)
			text = strings.Replace(text, `"cycle":"`+d.Cycle+`",`, "", 1)
			if err = os.WriteFile(filepath.Join(path, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	root := tempBoard(t)
	s := dispatchCard(t, root, "legacy-round")
	id := s.Entry.TaskID
	d := prepareTestDispatch(t, root, dispatchInput(s, "legacy-accept"))
	downgrade(t, root, id, d)
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "review")))
	read, err := ReadDispatch(root, id, d.Input.ID)
	testassert.False(t, err != nil || read.Cycle != "", "read %+v %v", read, err)
	testassert.NoErr(t, SettleDispatch(root, id, d.Input.ID, read.Revision))
	next := prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), "legacy-end"))
	downgrade(t, root, id, next)
	testassert.NoErr(t, EndDispatch(root, id, next.Input.ID, next.Revision, DispatchCancelled, "stop"))
	third := prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), "after-legacy"))
	testassert.Eq(t, third.PreviousID, next.Input.ID, "third %+v", third)
}

func TestLegacyDispatchOrderIsNotGuessed(t *testing.T) {
	revision := func(id string, n uint64) Dispatch {
		return Dispatch{Schema: 1, Input: DispatchInput{ID: id}, Accepted: &DispatchReceipt{CardRevision: n}}
	}
	ordered, err := orderLegacyDispatches("task", []Dispatch{revision("second", 9), revision("first", 3)})
	testassert.False(t, err != nil || ordered[0].Input.ID != "first", "ordered %+v %v", ordered, err)
	testassert.Err(t, testassert.ErrOf(orderLegacyDispatches("task", []Dispatch{revision("a", 3), revision("b", 3)})), "equal receipts got an order")
	silent := Dispatch{Schema: 1, Input: DispatchInput{ID: "silent"}}
	other := silent
	other.Input.ID = "other"
	testassert.Err(t, testassert.ErrOf(orderLegacyDispatches("task", []Dispatch{silent, other})), "two rounds without receipts got an order")
}

func TestSettleEndsACompletedBinding(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "settle-binding")
	id := s.Entry.TaskID
	prepared := prepareTestDispatch(t, root, dispatchInput(s, "not-done"))
	testassert.Err(t, SettleDispatch(root, id, prepared.Input.ID, prepared.Revision), "settled a round that did not complete")
	testassert.NoErr(t, EndDispatch(root, id, prepared.Input.ID, prepared.Revision, DispatchCancelled, "stop"))
	d := completedRound(t, root, id, "settled-round")
	testassert.NoErr(t, SettleDispatch(root, id, d.Input.ID, d.Revision))
	after := transactionSnapshot(t, root, id)
	testassert.Eq(t, authFrom(after.Text), (ExecutionAuthorization{}), "settlement left the authorization")
	read, err := ReadDispatch(root, id, d.Input.ID)
	testassert.False(t, err != nil || read.State != DispatchCompleted || read.Settlement == nil || read.Completed.DeliveryCommit != d.Completed.DeliveryCommit, "read %+v %v", read, err)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(after.Entry.Path, "dispatches", d.Input.ID, "settlement.json"))))
	testassert.Err(t, SettleDispatch(root, id, d.Input.ID, read.Revision), "settled twice")
}

func TestArchiveAndTrashSettleACompletedBinding(t *testing.T) {
	for _, target := range []string{"archived", "trash"} {
		t.Run(target, func(t *testing.T) {
			root := tempBoard(t)
			s := dispatchCard(t, root, "terminal-settle")
			id := s.Entry.TaskID
			d := completedRound(t, root, id, "terminal-round")
			current := transactionSnapshot(t, root, id)
			result := map[string]string{"archived": "cancelled", "trash": "trashed"}[target]
			moved, err := MoveWithOptions(current.Entry, root, target, MoveOptions{Result: result, Reason: "stop", Decision: "user"})
			testassert.NoErr(t, err)
			text, err := ReadDocument(moved)
			testassert.False(t, err != nil || authFrom(text) != (ExecutionAuthorization{}), "binding kept: %v", err)
			testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(moved.Path, "dispatches", d.Input.ID, "settlement.json"))))
		})
	}
}

func TestReclaimFollowsASettlement(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "settled-reclaim")
	id := s.Entry.TaskID
	d := completedRound(t, root, id, "reclaim-round")
	testassert.NoErr(t, SettleDispatch(root, id, d.Input.ID, d.Revision))
	current := transactionSnapshot(t, root, id)
	testassert.Err(t, testassert.ErrOf(MoveWithOptions(current.Entry, root, "working", MoveOptions{Owner: "claude"})), "reclaim without a decision passed")
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(current.Entry, root, "working", MoveOptions{Owner: "claude", Decision: "user"})))
	if cur := ledgerOf(t, root, id).current; cur.Kind != ExecutionReclaim {
		t.Fatalf("record %+v", cur)
	}
}

func TestEndingAnAcceptedRoundNeedsADecision(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "accepted-end")
	id := s.Entry.TaskID
	d := prepareTestDispatch(t, root, dispatchInput(s, "accepted-round"))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	read, err := ReadDispatch(root, id, d.Input.ID)
	testassert.NoErr(t, err)
	var e *Error
	if err = EndDispatch(root, id, d.Input.ID, read.Revision, DispatchFailed, "stop"); !errors.As(err, &e) || e.Code != "board.dispatch_end_decision_required" {
		t.Fatalf("err=%v", err)
	}
	testassert.NoErr(t, EndDispatch(root, id, d.Input.ID, read.Revision, DispatchFailed, "stop", "user"))
}

// legacyRoundFile rewrites one schema 2 dispatch file the way the old binary wrote it.
func legacyRoundFile(t *testing.T, path string, change func(*Dispatch)) {
	t.Helper()
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	var d Dispatch
	testassert.NoErr(t, json.Unmarshal(data, &d))
	d.Schema, d.Cycle, d.PreviousID = 1, "", ""
	if change != nil {
		change(&d)
	}
	testassert.NoErr(t, os.WriteFile(path, []byte(reviewJSON(d)), 0o600))
}

func legacyRound(t *testing.T, root, id, name string, change func(*Dispatch)) {
	t.Helper()
	dir := filepath.Join(transactionSnapshot(t, root, id).Entry.Path, "dispatches", name)
	legacyRoundFile(t, filepath.Join(dir, "state.json"), change)
	legacyRoundFile(t, filepath.Join(dir, "intent.json"), nil)
}

// silentRound copies a prepared round into a cancelled schema 1 round with no
// receipt, which is what an old binary left when it replaced the round.
func silentRound(t *testing.T, root, id string, from Dispatch, name string, created time.Time) {
	t.Helper()
	base := filepath.Join(transactionSnapshot(t, root, id).Entry.Path, "dispatches")
	target := filepath.Join(base, name)
	testassert.NoErr(t, os.MkdirAll(target, 0o700))
	for _, file := range []string{"state.json", "intent.json"} {
		d := from
		d.Input.ID, d.Input.CreatedAt, d.Input.ConfirmBy = name, created, created.Add(time.Minute)
		d.Authorization.DispatchID = name
		if file == "state.json" {
			d.State = DispatchCancelled
		}
		testassert.NoErr(t, os.WriteFile(filepath.Join(target, file), []byte(reviewJSON(d)), 0o600))
	}
	legacyRound(t, root, id, name, func(d *Dispatch) { d.Accepted, d.Completed, d.Release, d.Settlement = nil, nil, nil, nil })
}

func datedRound(s Snapshot, name string, created time.Time) DispatchInput {
	in := dispatchInput(s, name)
	in.CreatedAt, in.ConfirmBy = created, time.Now().Add(time.Hour)
	return in
}

// roundNames lists the rounds of a card in the order the board reads them.
func roundNames(t *testing.T, root, id string) []string {
	t.Helper()
	var names []string
	err := WithTransaction(root, LockScope{Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		s, e := tx.Snapshot(id)
		if e != nil {
			return e
		}
		rounds, e := dispatchRounds(tx, s)
		for _, d := range rounds {
			names = append(names, d.Input.ID)
		}
		return e
	})
	testassert.NoErr(t, err)
	return names
}

// silentRoundsCard is a member with the real rounds first and last, a silent round
// for each name between them, and the last round bound. The checkpoint saw the first.
func silentRoundsCard(t *testing.T, root, slug string, silent ...string) (string, CoordinatorCheckpoint) {
	t.Helper()
	s := coordinatorCard(t, root, slug)
	id := s.Entry.TaskID
	c := coordinatorClaim(t, root, id)
	begin := time.Now().Add(-time.Hour).Truncate(time.Second).UTC()
	first := prepareTestDispatch(t, root, datedRound(s, "round-first", begin))
	legacyRound(t, root, id, first.Input.ID, nil)
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, first, "working")))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, first, "review")))
	read, err := ReadDispatch(root, id, first.Input.ID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, SettleDispatch(root, id, first.Input.ID, read.Revision))
	c = coordinatorReconcile(t, root, c)
	for i, name := range silent {
		silentRound(t, root, id, first, name, begin.Add(time.Duration(i+1)*time.Minute))
	}
	s = transactionSnapshot(t, root, id)
	last := prepareTestDispatch(t, root, datedRound(s, "round-last", begin.Add(time.Duration(len(silent)+1)*time.Minute)))
	legacyRound(t, root, id, last.Input.ID, nil)
	return id, c
}

func TestSilentRoundKeepsItsPlace(t *testing.T) {
	for name, silent := range map[string][]string{"one": {"silent-a"}, "several": {"silent-a", "silent-b", "silent-c"}} {
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			id, c := silentRoundsCard(t, root, "silent-place", silent...)
			want := slices.Concat([]string{"round-first"}, silent, []string{"round-last"})
			if got := roundNames(t, root, id); !slices.Equal(got, want) {
				t.Fatalf("rounds %v, want %v", got, want)
			}
			m := coordinatorReconcile(t, root, c).Members[id]
			testassert.False(t, m.Blocked != nil || m.Dispatch == nil || m.Dispatch.ID != "round-last", "mirror %+v", m)
		})
	}
}

func TestPrepareDispatchFollowsSilentRounds(t *testing.T) {
	root := tempBoard(t)
	id, _ := silentRoundsCard(t, root, "silent-prepare", "silent-a", "silent-b")
	last, err := ReadDispatch(root, id, "round-last")
	testassert.NoErr(t, err)
	testassert.NoErr(t, EndDispatch(root, id, last.Input.ID, last.Revision, DispatchCancelled, "next round"))
	next := prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), "round-next"))
	testassert.Eq(t, next.PreviousID, "round-last", "round %+v", next)
}

func TestOrderLegacyDispatchesPlacesRoundsWithoutReceipts(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 10, 1, 12, minute, 0, 0, time.UTC) }
	receipted := func(id string, revision uint64, created time.Time) Dispatch {
		return Dispatch{Schema: 1, Input: DispatchInput{ID: id, CreatedAt: created}, Accepted: &DispatchReceipt{CardRevision: revision}}
	}
	silent := func(id string, created time.Time) Dispatch {
		return Dispatch{Schema: 1, Input: DispatchInput{ID: id, CreatedAt: created}}
	}
	cases := []struct {
		name    string
		records []Dispatch
		want    string
	}{
		{"middle", []Dispatch{receipted("a", 3, at(1)), receipted("c", 9, at(3)), silent("b", at(2))}, "a b c"},
		{"first", []Dispatch{receipted("b", 3, at(2)), silent("a", at(1))}, "a b"},
		{"last", []Dispatch{silent("b", at(2)), receipted("a", 3, at(1))}, "a b"},
		{"several", []Dispatch{silent("c", at(3)), receipted("d", 9, at(4)), silent("b", at(2)), receipted("a", 3, at(1))}, "a b c d"},
		{"a release is a receipt", []Dispatch{{Schema: 1, Input: DispatchInput{ID: "a", CreatedAt: at(9)}, Release: &DispatchRelease{CardRevision: 3}}, receipted("b", 9, at(1))}, "a b"},
		{"equal times beside receipts only", []Dispatch{receipted("a", 3, at(1)), receipted("b", 9, at(1)), silent("c", at(2))}, "a b c"},
		{"missing time", []Dispatch{receipted("a", 3, at(1)), silent("b", time.Time{})}, ""},
		{"same time as the next round", []Dispatch{receipted("a", 3, at(1)), silent("b", at(2)), receipted("c", 9, at(2))}, ""},
		{"same time as the previous round", []Dispatch{receipted("a", 3, at(2)), silent("b", at(2)), receipted("c", 9, at(3))}, ""},
		{"same time as another silent round", []Dispatch{silent("a", at(1)), silent("b", at(1))}, ""},
		{"times disagree with the receipts", []Dispatch{receipted("a", 3, at(5)), receipted("c", 9, at(1)), silent("b", at(3))}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ordered, err := orderLegacyDispatches("task", c.records)
			if c.want == "" {
				testassert.ErrContains(t, err, "legacy dispatch order unknown", "ordered %+v", ordered)
				return
			}
			var got []string
			for _, d := range ordered {
				got = append(got, d.Input.ID)
			}
			testassert.False(t, err != nil || strings.Join(got, " ") != c.want, "ordered %v, want %s, err=%v", got, c.want, err)
		})
	}
}

func wrapUpGrantFixture(t *testing.T, expired bool) (string, Dispatch, WrapUpExitEvidence) {
	t.Helper()
	root := tempBoard(t)
	s := dispatchCard(t, root, "wrap-authority")
	text, _ := setMetadata(s.Text, FieldSession, "original-session")
	text, _ = setMetadata(text, FieldOwner, "codex")
	text, _ = setMetadata(text, FieldWindow, "herdr:t1:p1")
	testassert.NoErr(t, fixtureWrite(root, s.Entry, text))
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	in := dispatchInput(s, "wrap-authority")
	bindWrapUpFixture(t, root, &in)
	if expired {
		in.CreatedAt = time.Now().Add(-time.Hour)
		in.ConfirmBy = time.Now().Add(-time.Minute)
	}
	d := prepareTestDispatch(t, root, in)
	s = transactionSnapshot(t, root, in.TaskID)
	exit := WrapUpExitEvidence{Outcome: "stopped", CardRevision: s.Revision, Session: MetadataFrom(s.Text, FieldSession), Window: MetadataFrom(s.Text, FieldWindow), Owner: MetadataFrom(s.Text, FieldOwner), StartedAt: MetadataFrom(s.Text, FieldStartedAt), ObservedAt: time.Now().UTC()}
	return root, d, exit
}

func TestDispatchWrapUpRejectsInsufficientExitFacts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*WrapUpExitEvidence)
	}{
		{"no session", func(e *WrapUpExitEvidence) { e.Session = "" }},
		{"unknown delivery", func(e *WrapUpExitEvidence) { e.Outcome = "delivery-unknown" }},
		{"still alive", func(e *WrapUpExitEvidence) { e.Outcome = "alive" }},
		{"nonzero", func(e *WrapUpExitEvidence) { e.Outcome = "failed" }},
		{"timeout", func(e *WrapUpExitEvidence) { e.Outcome = "timed-out" }},
		{"lease expiry", func(e *WrapUpExitEvidence) { e.Outcome = "expired" }},
		{"reclaim without decision", func(e *WrapUpExitEvidence) { e.Outcome = "reclaimed" }},
		{"stale observation", func(e *WrapUpExitEvidence) { e.ObservedAt = time.Now().Add(-time.Minute) }},
		{"wrong revision", func(e *WrapUpExitEvidence) { e.CardRevision-- }},
		{"wrong session", func(e *WrapUpExitEvidence) { e.Session = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, d, exit := wrapUpGrantFixture(t, true)
			tc.change(&exit)
			testassert.Err(t, testassert.ErrOf(AuthorizeDispatchWrapUp(root, d.Input.TaskID, d.Input.ID, d.Revision, "coordinator", "原执行者退出", exit)), "insufficient fact authorized wrap-up")
			got, err := ReadDispatch(root, d.Input.TaskID, d.Input.ID)
			testassert.NoErr(t, err)
			testassert.False(t, got.Authorization != d.Authorization || got.WrapUpAuthority != nil, "failed grant changed epoch")
		})
	}
}

func TestDispatchWrapUpGrantFencesAndRestrictsWrites(t *testing.T) {
	root, d, exit := wrapUpGrantFixture(t, true)
	next, err := AuthorizeDispatchWrapUp(root, d.Input.TaskID, d.Input.ID, d.Revision, "coordinator", "原执行者退出，仅代收尾", exit)
	testassert.NoErr(t, err)
	testassert.False(t, next.Authorization.Epoch != d.Authorization.Epoch+1 || next.WrapUpAuthority.Author != "coordinator" || !next.Input.ConfirmBy.Equal(d.Input.ConfirmBy), "grant lost intent or provenance")
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, d, "working")), "old epoch accepted")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "working")))
	s := transactionSnapshot(t, root, d.Input.TaskID)
	testassert.Err(t, UpdateDocument(root, d.Input.TaskID, UpdateOptions{Document: "notes.md", Text: "code edits", ExpectedRevision: s.Revision, Authorization: next.Authorization}), "generic document write accepted")
	testassert.Err(t, UpdateDocument(root, d.Input.TaskID, UpdateOptions{Document: "spec.md", Text: strings.ReplaceAll(s.Text, "fixture", "rewritten conclusion"), ExpectedRevision: s.Revision, Authorization: next.Authorization}), "predecessor text overwritten")
	testassert.Err(t, fixtureWrite(root, s.Entry, s.Text+"\nnew runtime identity\n"), "managed runtime write accepted")
	testassert.Err(t, testassert.ErrOf(BeginDispatchAttempt(root, d.Input.TaskID, d.Input.ID, next.Revision)), "wrap-up-only grant delivered to agent")
	testassert.Err(t, testassert.ErrOf(ReauthorizeDispatch(root, d.Input.TaskID, d.Input.ID, next.Revision)), "wrap-up-only grant upgraded to full execution")
	testassert.Err(t, WithTransaction(root, LockScope{Tasks: []string{d.Input.TaskID}, ReadOnly: true}, func(tx *Transaction) error { return tx.requireFullExecution(s) }), "original-author conclusions allowed")
	record := strings.TrimRight(s.Text, "\n") + "\n\n## WRAP_UP_RECORDS\n\n作者：coordinator。已确认集成；只清理任务资源。\n"
	testassert.NoErr(t, UpdateDocument(root, d.Input.TaskID, UpdateOptions{Document: "spec.md", Text: record, ExpectedRevision: s.Revision, Authorization: next.Authorization}))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "done")))
	got, err := ReadDispatch(root, d.Input.TaskID, d.Input.ID)
	testassert.NoErr(t, err)
	testassert.False(t, got.State != DispatchCompleted || got.Completed.DeliveryCommit != d.Input.Base, got)
	s = transactionSnapshot(t, root, d.Input.TaskID)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(s.Entry.Path, d.Input.Evidence.WrapUp.Artifact.Path))), "move lost relative integration")
	testassert.Err(t, UpdateDocument(root, d.Input.TaskID, UpdateOptions{Document: "spec.md", Text: s.Text + "late", ExpectedRevision: s.Revision, Authorization: d.Authorization}), "old executor wrote using fresh revision")
}

func TestDispatchWrapUpUnknownReconcilesBeforeFencing(t *testing.T) {
	root, d, exit := wrapUpGrantFixture(t, false)
	unknown, err := BeginDispatchAttempt(root, d.Input.TaskID, d.Input.ID, d.Revision)
	testassert.NoErr(t, err)
	exit.CardRevision = transactionSnapshot(t, root, d.Input.TaskID).Revision
	testassert.Err(t, testassert.ErrOf(AuthorizeDispatchWrapUp(root, d.Input.TaskID, d.Input.ID, d.Revision, "coordinator", "旧读取", exit)), "stale dispatch revision granted")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, unknown, "working")))
	exit.CardRevision = transactionSnapshot(t, root, d.Input.TaskID).Revision
	testassert.Err(t, testassert.ErrOf(AuthorizeDispatchWrapUp(root, d.Input.TaskID, d.Input.ID, unknown.Revision, "coordinator", "忽略新接受回执", exit)), "concurrent receipt overwritten")
	current, err := ReadDispatch(root, d.Input.TaskID, d.Input.ID)
	testassert.NoErr(t, err)
	exit.Outcome = "reclaimed"
	exit.Decision = "此前用户已授权回收，进程已退出"
	exit.ObservedAt = time.Now().UTC()
	grant, err := AuthorizeDispatchWrapUp(root, d.Input.TaskID, d.Input.ID, current.Revision, "coordinator", "合法回收后代收尾", exit)
	testassert.NoErr(t, err)
	testassert.Eq(t, grant.Authorization.Epoch, current.Authorization.Epoch+1, "did not isolate accepted executor")
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, current, "done")), "isolated executor completed")
}

func TestDispatchWrapUpIntegrationCannotBeSubstituted(t *testing.T) {
	root, d, _ := wrapUpGrantFixture(t, false)
	s := transactionSnapshot(t, root, d.Input.TaskID)
	testassert.NoErr(t, os.WriteFile(filepath.Join(s.Entry.Path, d.Input.Evidence.WrapUp.Artifact.Path), []byte("{}\n"), 0600))
	testassert.Err(t, testassert.ErrOf(BeginDispatchAttempt(root, d.Input.TaskID, d.Input.ID, d.Revision)), "forged integration sent")
	testassert.Err(t, ValidateDispatchEvidence(root, d.Input.TaskID, d.Input.ID), "forged integration read as valid")
}

func TestDispatchWrapUpRecordAndCompletionKeepOriginalEvidence(t *testing.T) {
	root, d, exit := wrapUpGrantFixture(t, false)
	grant, err := AuthorizeDispatchWrapUp(root, d.Input.TaskID, d.Input.ID, d.Revision, "coordinator", "已退出，只收尾", exit)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, grant, "working")))
	s := transactionSnapshot(t, root, d.Input.TaskID)
	record := "wrap-up/" + d.Input.ID + "-2.md"
	options := UpdateOptions{Document: record, Text: "作者：coordinator。完成受授权清理。\n", ExpectedRevision: s.Revision, Authorization: grant.Authorization}
	testassert.NoErr(t, UpdateDocument(root, d.Input.TaskID, options))
	s = transactionSnapshot(t, root, d.Input.TaskID)
	options.ExpectedRevision = s.Revision
	testassert.NoErr(t, UpdateDocument(root, d.Input.TaskID, options), "identical record retry")
	s = transactionSnapshot(t, root, d.Input.TaskID)
	options.ExpectedRevision = s.Revision
	options.Text = "替换先前结论"
	testassert.Err(t, UpdateDocument(root, d.Input.TaskID, options), "on-behalf record overwritten")
	s = transactionSnapshot(t, root, d.Input.TaskID)
	report := UpdateOptions{Document: "report.md", Text: "报告\n", ExpectedRevision: s.Revision, Authorization: grant.Authorization}
	if err = UpdateDocument(root, d.Input.TaskID, report); err == nil || !strings.Contains(err.Error(), "kander dispatch fail") {
		t.Fatalf("wrap-up report hint: %v", err)
	}
	source := d.Input.Evidence.WrapUp.Git.SourceCommit
	integration := d.Input.Evidence.WrapUp.Artifact
	for _, tc := range []struct {
		name string
		o    MoveOptions
		want []string
	}{
		{"own final commit", MoveOptions{DeliveryCommit: strings.Repeat("c", 40)}, []string{"expected --delivery-commit " + source, `got "` + strings.Repeat("c", 40) + `"`, "intent.evidence.wrap_up.git.source_commit"}},
		{"integration as disposition", MoveOptions{DeliveryCommit: source, Disposition: &integration}, []string{"takes no --disposition", "--delivery-commit " + source}},
	} {
		tc.o.Result, tc.o.Authorization = "completed", grant.Authorization
		_, err = MoveWithOptions(s.Entry, root, "done", tc.o)
		var boardErr *Error
		testassert.False(t, !errors.As(err, &boardErr) || boardErr.Code != "board.dispatch_evidence_invalid", "%s: %v", tc.name, err)
		for _, part := range tc.want {
			testassert.Contains(t, boardErr.Message, part, "%s: message lacks %q: %s", tc.name, part, boardErr.Message)
		}
		if s = transactionSnapshot(t, root, d.Input.TaskID); s.Entry.State != "working" {
			t.Fatalf("%s: refused completion moved the card to %s", tc.name, s.Entry.State)
		}
	}
	testassert.NoErr(t, os.Remove(filepath.Join(s.Entry.Path, d.Input.Evidence.WrapUp.Artifact.Path)))
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, grant, "done")), "missing integration evidence completed")
	current, err := ReadDispatch(root, d.Input.TaskID, d.Input.ID)
	testassert.NoErr(t, err)
	testassert.False(t, current.State != DispatchAccepted || current.Completed != nil, "invalid completion persisted")
}

func TestDispatchWrapUpSnapshotUsesCurrentGrantDeadline(t *testing.T) {
	root, d, exit := wrapUpGrantFixture(t, true)
	grant, err := AuthorizeDispatchWrapUp(root, d.Input.TaskID, d.Input.ID, d.Revision, "coordinator", "确认退出", exit)
	testassert.NoErr(t, err)
	view, err := ScanDispatchesContext(context.Background(), root, []string{d.Input.TaskID})
	testassert.NoErr(t, err)
	fact, err := view.CurrentDispatch(d.Input.TaskID)
	testassert.NoErr(t, err)
	if fact.Epoch != grant.Authorization.Epoch || !fact.ConfirmBy.Equal(grant.WrapUpAuthority.ConfirmBy) || !fact.ConfirmBy.After(time.Now()) || !grant.Input.ConfirmBy.Equal(d.Input.ConfirmBy) {
		t.Fatal("snapshot used expired original deadline", fact)
	}
}

func TestWrapUpTargetRefAcceptsEitherMainline(t *testing.T) {
	for _, ref := range []string{"refs/heads/develop", "refs/remotes/origin/develop", "refs/heads/main", "refs/remotes/origin/main"} {
		testassert.True(t, mainlineTargetRef(ref), "rejected %s", ref)
	}
	for _, ref := range []string{"", "develop", "main", "refs/heads/task", "refs/heads/group/g", "refs/remotes/upstream/main", "refs/tags/main"} {
		testassert.False(t, mainlineTargetRef(ref), "accepted %s", ref)
	}
}

func TestWrapUpTargetFollowsEitherMainlineWithoutReceipt(t *testing.T) {
	for _, ref := range []string{"refs/heads/develop", "refs/remotes/origin/develop", "refs/heads/main", "refs/remotes/origin/main"} {
		testassert.True(t, validWrapUpTarget(DispatchIntegration{CWD: "/repo", TargetRef: ref}, ""), "local wrap-up rejected %s", ref)
	}
	testassert.False(t, validWrapUpTarget(DispatchIntegration{CWD: "/repo", TargetRef: "refs/heads/release"}, ""), "local wrap-up accepted a non-mainline target")
}

func TestWrapUpTargetWithReceiptKeepsServiceBinding(t *testing.T) {
	receipt := DispatchIntegration{
		CWD:                   "project:demo",
		TargetRef:             "refs/heads/main",
		IntegrationID:         "i-" + strings.Repeat("a", 64),
		IntegrationExecution:  "execution-1",
		IntegrationGeneration: 1,
	}
	testassert.True(t, validWrapUpTarget(receipt, ""), "portable wrap-up into main rejected")
	local := receipt
	local.CWD = "/repo"
	testassert.False(t, validWrapUpTarget(local, ""), "a receipt-bound wrap-up accepted a local CWD")
}

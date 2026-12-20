package board

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	modelExecutor = "codex"
	modelTaker    = "claude"
	modelTailOp   = "F.done"
	modelOwingOp  = "F.doneOwing"
)

type modelOp struct {
	name     string
	cli      string
	shared   bool
	abandons bool
	seedOnly bool
	narrows  []string
	guard    func(f *modelFacts, i int) bool
	apply    func(w *modelWorld, m *modelMember, f *modelFacts) error
}

var modelAfterAbandon = []string{modelTailOp, "T.archive", "T.trash", "R.withdraw"}

func modelInState(states ...string) func(*modelFacts, int) bool {
	return func(f *modelFacts, i int) bool {
		for _, state := range states {
			if f.cards[i].Entry.State == state {
				return true
			}
		}
		return false
	}
}

func modelLive(f *modelFacts, i int) bool {
	m := f.world.members[i]
	return m.executor || m.self
}

func modelLauncherFail(w *modelWorld, m *modelMember, cause string) error {
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	entry := w.launcherEntry(m, s)
	standing, err := ReadExecutionStanding(w.root, entry)
	if err != nil {
		return err
	}
	m.launcher = nil
	if standing.Superseded {
		return nil
	}
	if standing.Evidence {
		return modelUnresolve(w, m, entry, cause)
	}
	m.executor = false
	if err := RollbackDocument(w.root, entry, m.original, "todo"); err != nil {
		m.stranded = cause
	} else {
		m.stranded = ""
	}
	return nil
}

func modelUnresolve(w *modelWorld, m *modelMember, entry Entry, cause string) error {
	if _, err := UnresolveExecution(w.root, entry, "", cause); err != nil {
		m.stranded = cause
	}
	return nil
}

func (m *modelMember) adoptable() bool { return m.executor && !m.unproven }

func modelAdopt(w *modelWorld, m *modelMember) error {
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	if _, err = BindExecutionCursor(w.root, s.Entry); err != nil {
		return err
	}
	_, err = AdoptExecution(w.root, s, "model-decision")
	return err
}

func modelLifecycleOps() []modelOp {
	return []modelOp{
		{name: "L.begin", cli: "kander start <id>: claim and start metadata, before the agent runs",
			guard: func(f *modelFacts, i int) bool {
				return f.cards[i].Entry.State == "todo" && f.world.members[i].launcher == nil
			},
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				moved, err := BeginTaskStart(s.Entry, w.root, TaskStartInput{Owner: modelExecutor, Session: modelExecutor})
				if err != nil {
					return err
				}
				m.launcher = &modelCursor{state: moved.State, revision: moved.Version.revision, fence: moved.Version.fence}
				m.executor, m.unproven, m.self, m.original, m.stranded = true, false, false, s.Text, ""
				return nil
			}},
		{name: "L.confirm", cli: "kander start: ConfirmTaskStart after launch",
			guard: func(f *modelFacts, i int) bool { return f.world.members[i].launcher != nil },
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				entry := w.launcherEntry(m, s)
				m.launcher = nil
				if err := ConfirmTaskStart(w.root, entry); err != nil && !errors.Is(err, ErrExecutionSuperseded) {
					m.stranded = "confirm-binding"
				}
				return nil
			}},
		{name: "L.confirmSession", cli: "kander start: ConfirmTaskStartSession after discovery; failure closes the container and rolls back",
			guard: func(f *modelFacts, i int) bool { return f.world.members[i].launcher != nil },
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				err = ConfirmTaskStartSession(w.root, w.launcherEntry(m, s), modelExecutor, modelExecutor+" exact-session")
				if errors.Is(err, ErrExecutionSuperseded) {
					m.launcher = nil
					return nil
				}
				if err != nil {
					cause := "confirm-session"
					if authFrom(s.Text).DispatchID != "" {
						cause = "confirm-dispatch"
					}
					return modelLauncherFail(w, m, cause)
				}
				m.launcher = nil
				return nil
			}},
		{name: "L.fail", cli: "kander start: late launch failure; closes the container and rolls back",
			guard: func(f *modelFacts, i int) bool { return f.world.members[i].launcher != nil },
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				return modelLauncherFail(w, m, "rollback")
			}},
		{name: "L.closeFailed", cli: "kander start: late launch failure, and closing the container fails; no rollback (T-01)",
			guard: func(f *modelFacts, i int) bool { return f.world.members[i].launcher != nil },
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				entry := w.launcherEntry(m, s)
				m.launcher = nil
				return modelUnresolve(w, m, entry, "close-failed")
			}},
		{name: "H.adopt", cli: "kander resume <id> --adopt --decision <ref>: keeps a live executor",
			guard: func(f *modelFacts, i int) bool {
				return f.attempts[i].StartUnfinished() && f.world.members[i].adoptable()
			},
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error { return modelAdopt(w, m) }},
		{name: "H.handoff", cli: "kander resume <id> --agent <agent> --decision <ref>, on a start attempt that has not ended",
			guard: func(f *modelFacts, i int) bool {
				state := f.cards[i].Entry.State
				return f.attempts[i].StartUnfinished() && (state == "working" || state == "review")
			},
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error { return modelTakeover(w, m) }},
		{name: "X.write", cli: "executor: kander update <id> --document spec.md --expect-revision <rev>",
			guard: func(f *modelFacts, i int) bool { return modelLive(f, i) && f.cards[i].Entry.State == "working" },
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				return UpdateDocument(w.root, m.id, UpdateOptions{Document: "spec.md", Text: strings.TrimRight(s.Text, "\n") + "\n\n- progress\n", ExpectedRevision: s.Revision})
			}},
		{name: "X.done", cli: "kander move <id> done --result completed, with no dispatch",
			guard: func(f *modelFacts, i int) bool {
				return f.world.group && modelLive(f, i) && f.cards[i].Entry.State == "working" && f.bound[i] == nil && f.groupReadyToPlan(i)
			},
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error { return w.plainDone(m) }},
		{name: "X.review", cli: "executor: kander move <id> review",
			guard: func(f *modelFacts, i int) bool {
				return modelLive(f, i) && f.cards[i].Entry.State == "working" && f.bound[i] == nil
			},
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				_, err = MoveEntry(s.Entry, w.root, "review")
				return err
			}},
		{name: "X.exit", cli: "executor process stops",
			guard: func(f *modelFacts, i int) bool { return f.world.members[i].executor },
			apply: func(_ *modelWorld, m *modelMember, _ *modelFacts) error { m.executor = false; return nil }},
		{name: "X.probeLost", cli: "kander check <id> reads unknown for an executor that runs: the probe failed or the launcher recorded no process identity",
			guard: func(f *modelFacts, i int) bool {
				return f.attempts[i].StartUnfinished() && f.world.members[i].adoptable()
			},
			apply: func(_ *modelWorld, m *modelMember, _ *modelFacts) error { m.unproven = true; return nil }},
		{name: "H.takeover", cli: "kander resume --agent <agent> --message ... <id>",
			guard: modelInState("working"),
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error { return modelTakeover(w, m) }},
		{name: "H.claim", cli: "kander move <id> working --owner <agent>",
			guard: modelInState("todo"),
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				return modelClaim(w, m, MoveOptions{Owner: modelTaker})
			}},
		{name: "H.plainWorking", cli: "kander move <id> working",
			guard: modelInState("todo"),
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error { return modelClaim(w, m, MoveOptions{}) }},
		{name: "H.reclaim", cli: "kander move <id> working --owner <agent>, from review",
			guard: modelInState("review"),
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				return modelClaim(w, m, MoveOptions{Owner: modelTaker})
			}},
		{name: "H.reclaimDecision", cli: "kander move <id> working --owner <agent> --decision <ref>",
			guard: modelInState("review"),
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				return modelClaim(w, m, MoveOptions{Owner: modelTaker, Decision: "model-decision"})
			}},
		{name: "T.archive", cli: "kander move <id> archived --result ... --reason ... --decision ...", abandons: true, narrows: modelAfterAbandon,
			guard: modelInState("backlog", "todo", "working", "review", "done"),
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				result := "cancelled"
				if s.Entry.State == "done" {
					result = "completed"
				}
				_, err = MoveWithOptions(s.Entry, w.root, "archived", MoveOptions{Result: result, Reason: "model", Decision: "model-decision"})
				if err == nil {
					m.executor, m.self = false, false
				}
				return err
			}},
		{name: "T.trash", cli: "kander move <id> trash --result trashed --reason ... --decision ...", abandons: true, narrows: modelAfterAbandon,
			guard: modelInState("backlog", "todo", "working", "review", "done"),
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				_, err = MoveWithOptions(s.Entry, w.root, "trash", MoveOptions{Result: "trashed", Reason: "model", Decision: "model-decision"})
				if err == nil {
					m.executor, m.self = false, false
				}
				return err
			}},
		{name: modelTailOp, cli: "the completion tail of one card, ending in kander move <id> done",
			guard: func(f *modelFacts, i int) bool {
				return !modelTerminal(f.cards[i].Entry.State) || f.blocked(i)
			},
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error { return w.finishMember(m) }},
		{name: modelOwingOp, cli: "kander move <id> done --result completed, while the card owes a review",
			guard: func(f *modelFacts, i int) bool {
				return f.cards[i].Entry.State == "working" && f.bound[i] == nil && len(f.owed(i)) > 0 && f.review.planned() && f.world.stray == ""
			},
			apply: func(w *modelWorld, m *modelMember, f *modelFacts) error { return w.doneOwing(m, f.owed(f.index(m))) }},
		{name: "U.oldStrayRun", cli: "an old binary: kander review with a batch outside the plan", seedOnly: true, shared: true,
			guard: func(f *modelFacts, _ int) bool { _, closed := f.review.firstClosed(); return closed },
			apply: func(w *modelWorld, _ *modelMember, f *modelFacts) error {
				b, _ := f.review.firstClosed()
				return w.oldStrayRun(b)
			}},
		{name: "U.oldReclaim", cli: "an old binary: kander move <id> working --owner <agent> from review, with no handoff and no ledger link", seedOnly: true,
			guard: modelInState("review"),
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error { return w.oldReclaim(m) }},
		{name: "U.oldStart", cli: "kander start <id> of 1.0.0: a succeeded schema 1 attempt and no ledger link", seedOnly: true,
			guard: modelInState("todo"),
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error { return w.oldStart(m) }},
		{name: "U.oldTakeover", cli: "kander resume --agent <agent> of 1.0.0: new OWNER, SESSION and WINDOW on the card and no record of them", seedOnly: true,
			guard: modelLegacyRunning,
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				return modelInfra(writeLegacyTakeover(w.root, s, modelTaker, modelTaker+" old-takeover", "tmux:old"))
			}},
		{name: "X.firstWindow", cli: "kander notify <id>: a drifted pane, the first ledger write on a 1.0.0 card",
			guard: modelLegacyRunning,
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				return w.firstWrite(m, func(s Snapshot) error {
					_, err := RecordExecutionWindow(w.root, s.Entry, "tmux:drifted", "")
					return err
				})
			}},
		{name: "X.firstSession", cli: "kander resume <id>: a session repair, the first ledger write on a 1.0.0 card",
			guard: modelLegacyRunning,
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				return w.firstWrite(m, func(s Snapshot) error {
					_, err := RecordExecutionSession(context.Background(), w.root, s.Entry, MetadataFrom(s.Text, FieldSession), modelExecutor+" repaired-session")
					return err
				})
			}},
	}
}

func modelTakeover(w *modelWorld, m *modelMember) error {
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	if _, err = BindExecutionCursor(w.root, s.Entry); err != nil {
		return err
	}
	if _, err = BeginTakeover(w.root, s.Entry, TakeoverInput{Owner: modelTaker, Session: modelTaker + " takeover-session", Decision: "model-decision"}); err != nil {
		return err
	}
	if err = ConfirmTaskStart(w.root, s.Entry); err != nil {
		return err
	}
	m.executor, m.unproven, m.self = true, false, false
	return nil
}

func modelClaim(w *modelWorld, m *modelMember, o MoveOptions) error {
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	if _, err = MoveWithOptions(s.Entry, w.root, "working", o); err != nil {
		return err
	}
	m.self, m.executor = true, false
	return nil
}

func (f *modelFacts) index(m *modelMember) int {
	for i, member := range f.world.members {
		if member.id == m.id {
			return i
		}
	}
	return -1
}

func modelCommit(n int) string { return strings.Repeat(fmt.Sprintf("%x", 0xa+n), 40) }

func (r modelReviewFacts) fixTarget(task string) (modelBatchFacts, modelRunFacts, bool) {
	for _, b := range r.batches {
		if b.closed {
			continue
		}
		for _, run := range b.runs {
			for _, finding := range run.findings {
				if containsID(run.assigned[finding], task) && !run.recorded(finding, task) {
					return b, run, true
				}
			}
		}
	}
	return modelBatchFacts{}, modelRunFacts{}, false
}

func (w *modelWorld) plainDone(m *modelMember) error {
	if err := w.settleReview(m); err != nil {
		return err
	}
	if err := w.writeSummary(m); err != nil {
		return err
	}
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	_, err = MoveWithOptions(s.Entry, w.root, "done", MoveOptions{Result: "completed"})
	return err
}

func (w *modelWorld) writeSummary(m *modelMember) error {
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	text := strings.Replace(s.Text, "## SUMMARY\n\nfixture", "## SUMMARY\n\nDone.", 1)
	if text == s.Text {
		return nil
	}
	return UpdateDocument(w.root, m.id, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision})
}

func (w *modelWorld) memberAttempt(m *modelMember) (ExecutionRecord, error) {
	var rec ExecutionRecord
	err := testStoreRead(w.root, func(r *ReadTx) error {
		return r.runBoardReadTx(func(tx *Transaction) error {
			var e error
			rec, _, e = readExecutionRecord(tx, m.id)
			return e
		})
	})
	return rec, modelInfra(err)
}

func (w *modelWorld) memberLedger(s Snapshot) (executionLedger, error) {
	var l executionLedger
	err := testStoreRead(w.root, func(r *ReadTx) error {
		return r.runBoardReadTx(func(tx *Transaction) error {
			var e error
			l, e = readExecutionLedger(tx, s)
			return e
		})
	})
	return l, modelInfra(err)
}

func modelBatchIDs(batches []ReviewPlanBatch) []string {
	ids := make([]string, 0, len(batches))
	for _, b := range batches {
		ids = append(ids, b.BatchID)
	}
	return ids
}

func (w *modelWorld) doneOwing(m *modelMember, owed []string) error {
	p, err := ReviewTaskProgress(w.root, m.id)
	if err != nil {
		return err
	}
	if len(p.RebindCycles) > 0 {
		if err = w.rebind(m); err != nil {
			return err
		}
	}
	if err = w.writeSummary(m); err != nil {
		return err
	}
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	if _, err = MoveWithOptions(s.Entry, w.root, "done", MoveOptions{Result: "completed"}); err == nil || !strings.Contains(err.Error(), "unclosed review batches") {
		return err
	}
	for _, item := range owed {
		if !strings.Contains(err.Error(), item) {
			return modelViolation{fmt.Errorf("the gate does not name %s: %w", item, err)}
		}
	}
	return err
}

func (w *modelWorld) oldReclaim(m *modelMember) error {
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	l, err := w.memberLedger(s)
	if err != nil {
		return err
	}
	if err = writeOldReclaim(w.root, s, modelTaker); err != nil {
		return modelInfra(err)
	}
	m.self, m.executor = true, false
	m.oldReclaimed = l.synthesized == len(l.chain) && l.end() > 0
	return nil
}

func modelLegacyRunning(f *modelFacts, i int) bool {
	state, l := f.cards[i].Entry.State, f.ledgers[i]
	return (state == "working" || state == "review") && l.end() > 0 && l.synthesized == len(l.chain) && l.current.Status == ExecutionRunning
}

func (w *modelWorld) oldStart(m *modelMember) error {
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	text, err := moveMetadata(s.Text, "todo", "working", MoveOptions{Owner: modelExecutor})
	if err == nil {
		text, err = setMetadata(text, FieldSession, modelExecutor+" old-session")
	}
	if err != nil {
		return modelInfra(err)
	}
	if err = WithTransaction(w.root, LockScope{Tasks: []string{m.id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if e := tx.Put(m.id, "spec.md", text); e != nil {
			return e
		}
		return tx.Relocate(m.id, "working")
	}); err != nil {
		return modelInfra(err)
	}
	if s, err = w.snapshot(m); err != nil {
		return err
	}
	m.executor, m.self = true, false
	return modelInfra(writeLegacyAttempt(w.root, s, w.nextID("attempt"), "succeeded", s.Revision))
}

func (w *modelWorld) firstWrite(m *modelMember, write func(Snapshot) error) error {
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	if _, err = BindExecutionCursor(w.root, s.Entry); err != nil {
		return err
	}
	return write(s)
}

func (w *modelWorld) finishMember(m *modelMember) error {
	if err := w.settleStray(); err != nil {
		return err
	}

	for range 10 {
		s, err := w.snapshot(m)
		if err != nil {
			return err
		}
		if m.launcher != nil && !modelTerminal(s.Entry.State) {
			entry := w.launcherEntry(m, s)
			m.launcher = nil

			if err := ConfirmTaskStart(w.root, entry); err != nil && !errors.Is(err, ErrExecutionSuperseded) {
				m.stranded = "confirm-binding"
			}
			continue
		}
		if !modelTerminal(s.Entry.State) && m.launcher == nil {
			attempt, err := w.memberAttempt(m)
			if err != nil {
				return err
			}
			if attempt.StartUnfinished() {
				if m.adoptable() {
					err = modelAdopt(w, m)
				} else {
					err = modelTakeover(w, m)
				}
				if err != nil {
					return err
				}
				continue
			}
		}
		if s.Entry.State == "todo" {
			if err := modelClaim(w, m, MoveOptions{Owner: modelTaker}); err != nil {
				return err
			}
			continue
		}
		if s.Entry.State == "working" && !m.self && !m.executor {
			if err := modelTakeover(w, m); err != nil {
				return err
			}
			continue
		}
		if modelTerminal(s.Entry.State) {
			return nil
		}
		if s.Entry.State == "working" || s.Entry.State == "review" {
			return w.plainDone(m)
		}
	}
	return errors.New("completion tail did not converge")
}

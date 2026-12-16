package board

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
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

var modelAfterAbandon = []string{modelTailOp, "C.reconcile", "T.archive", "T.trash", "R.withdraw", "H.recover"}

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

func modelUnfinished(f *modelFacts, i int) bool {
	return f.world.members[i].launcher == nil && f.attempts[i].StartUnfinished()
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
				m.launcher = &modelCursor{state: moved.State, revision: moved.Version.revision, auth: moved.Version.authorization, fence: moved.Version.fence}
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
				return UpdateDocument(w.root, m.id, UpdateOptions{Document: "spec.md", Text: strings.TrimRight(s.Text, "\n") + "\n\n- progress\n", ExpectedRevision: s.Revision, Authorization: authFrom(s.Text)})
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
		{name: "H.takeoverBound", cli: "kander resume --agent <agent> --dispatch-id <id>: ReauthorizeDispatch, then the takeover metadata",
			guard: func(f *modelFacts, i int) bool {
				return f.cards[i].Entry.State == "working" && f.bound[i] != nil && !f.world.members[i].executor
			},
			apply: func(w *modelWorld, m *modelMember, f *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				d := f.bound[f.index(m)]
				if d.State == DispatchAccepted {
					_, err = ReauthorizeDispatch(w.root, m.id, d.Input.ID, d.Revision, modelStopped(s))
				} else {
					_, err = ReauthorizeDispatch(w.root, m.id, d.Input.ID, d.Revision)
				}
				if err != nil {
					return err
				}
				return modelTakeover(w, m)
			}},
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
		{name: "H.return", cli: "self-executed group: kander move <id> working",
			guard: func(f *modelFacts, i int) bool {
				return f.world.members[i].self && f.cards[i].Entry.State == "review" && f.bound[i] == nil
			},
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				_, err = MoveEntry(s.Entry, w.root, "working")
				return err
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
		{name: "U.regroup", cli: "kander update <id> --document spec.md --contract-decision-file <f>: rewrite TASK_GROUP; a checkpoint refuses it",
			guard: func(f *modelFacts, i int) bool {
				return f.world.group && !f.review.planned() && f.bound[i] == nil && f.cards[i].Entry.State != "archived"
			},
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				return modelRegroup(w, m, s)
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
		{name: "H.recover", cli: "kander coordinator recover <request.json>",
			guard: func(f *modelFacts, i int) bool { return f.review.planned() && modelRecoverable(f, i) },
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error { return w.recoverMember(m) }},
		{name: "H.recoverNoPlan", cli: "kander coordinator recover <request.json>: a member with no review plan",
			guard: func(f *modelFacts, i int) bool { return !f.review.planned() && modelRecoverable(f, i) },
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error { return w.recoverMember(m) }},
		{name: "C.reconcile", cli: "kander coordinator reconcile <observations.json>", shared: true,
			guard: func(f *modelFacts, _ int) bool { return f.ckpt != nil },
			apply: func(w *modelWorld, _ *modelMember, _ *modelFacts) error { return w.reconcile() }},
		{name: "C.gitRejected", cli: "kander coordinator reconcile, after the Git facts of a wrap-up stopped holding", shared: true,
			guard: func(f *modelFacts, _ int) bool {
				return f.ckpt != nil && slices.ContainsFunc(f.bound, func(d *Dispatch) bool { return d != nil && d.Input.Kind == "wrap-up" })
			},
			apply: func(w *modelWorld, _ *modelMember, _ *modelFacts) error {
				return w.reconcileWith(func(context.Context, CoordinatorGitFacts) error {
					return errors.New("integration left the target branch")
				})
			}},
		{name: "C.claim", cli: "kander coordinator claim <claim.json>: a new coordinator session fences the old one", shared: true,
			guard: func(f *modelFacts, _ int) bool { return f.ckpt != nil },
			apply: func(w *modelWorld, _ *modelMember, f *modelFacts) error {
				_, err := ClaimCoordinator(context.Background(), w.root, CoordinatorClaim{GroupID: coordinatorGroup, ExpectedRevision: f.ckpt.Revision, ExpectedEpoch: f.ckpt.Authority.Epoch, Owner: "coordinator", Token: w.nextID("session"), Basis: "model recovery", Members: checkpointIDs(*f.ckpt)})
				return err
			}},
	}
}

func modelRegroup(w *modelWorld, m *modelMember, s Snapshot) error {
	text, err := setMetadata(s.Text, FieldTaskGroup, "20261030-model-other-group")
	if err != nil {
		return modelInfra(err)
	}
	return UpdateDocument(w.root, m.id, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision, ContractDecision: "model group change", Authorization: authFrom(s.Text)})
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

func modelStopped(s Snapshot) WrapUpExitEvidence {
	return WrapUpExitEvidence{Outcome: "stopped", CardRevision: s.Revision, Session: MetadataFrom(s.Text, FieldSession), Window: MetadataFrom(s.Text, FieldWindow), Owner: MetadataFrom(s.Text, FieldOwner), StartedAt: MetadataFrom(s.Text, FieldStartedAt), ObservedAt: time.Now().UTC()}
}

func (f *modelFacts) index(m *modelMember) int {
	for i, member := range f.world.members {
		if member.id == m.id {
			return i
		}
	}
	return -1
}

func modelDispatchOps() []modelOp {
	prepare := func(name, cli string, build func(w *modelWorld, m *modelMember) (DispatchInput, error), guard func(*modelFacts, int) bool) modelOp {
		return modelOp{name: name, cli: cli,
			guard: func(f *modelFacts, i int) bool {
				if state := f.cards[i].Entry.State; state != "working" && state != "review" {
					return false
				}
				return (f.bound[i] == nil || coordinatorDispatchTerminal(f.bound[i].State)) && guard(f, i)
			},
			apply: func(w *modelWorld, m *modelMember, _ *modelFacts) error {
				in, err := build(w, m)
				if err != nil {
					return err
				}
				_, err = PrepareDispatch(w.root, in)
				return err
			}}
	}
	active := func(f *modelFacts, i int) bool {
		return f.bound[i] != nil && !coordinatorDispatchTerminal(f.bound[i].State)
	}
	end := func(state DispatchState) func(*modelWorld, *modelMember, *modelFacts) error {
		return func(w *modelWorld, m *modelMember, f *modelFacts) error {
			d := f.bound[f.index(m)]
			return EndDispatch(w.root, m.id, d.Input.ID, d.Revision, state, "model", "model-decision")
		}
	}
	return []modelOp{
		prepare("D.prepareSync", "kander dispatch prepare (sync)", func(w *modelWorld, m *modelMember) (DispatchInput, error) {
			return w.dispatchInput(m, "sync", modelCommit(1)), nil
		}, func(*modelFacts, int) bool { return true }),
		prepare("D.prepareFix", "kander dispatch prepare (fix)", (*modelWorld).fixInput, func(f *modelFacts, i int) bool {
			_, _, ok := f.review.fixTarget(f.world.members[i].id)
			return ok
		}),
		prepare("D.prepareWrapUp", "kander dispatch prepare (wrap-up)", (*modelWorld).wrapUpInput, func(f *modelFacts, i int) bool {
			return f.review.closedFor(f.world.members[i].id)
		}),
		{name: "D.accept", cli: "executor: kander move <id> working --dispatch-id <id> --execution-epoch <n>",
			guard: func(f *modelFacts, i int) bool {
				return active(f, i) && f.bound[i].State == DispatchPrepared
			},
			apply: func(w *modelWorld, m *modelMember, f *modelFacts) error {
				return w.acceptDispatch(m, f.bound[f.index(m)])
			}},
		{name: "D.complete", cli: "executor: kander move <id> review|done --dispatch-id <id> --execution-epoch <n> --delivery-commit <sha>",
			guard: func(f *modelFacts, i int) bool {
				return active(f, i) && f.bound[i].State == DispatchAccepted && modelLive(f, i)
			},
			apply: func(w *modelWorld, m *modelMember, f *modelFacts) error {
				return w.completeDispatch(m, f.bound[f.index(m)])
			}},
		{name: "D.fail", cli: "kander dispatch fail <id> <dispatch> <revision> <reason>", guard: active, apply: end(DispatchFailed)},
		{name: "D.cancel", cli: "kander dispatch cancel <id> <dispatch> <revision> <reason>", guard: active, apply: end(DispatchCancelled)},
		{name: "D.settle", cli: "kander dispatch settle <id> <dispatch> <revision>",
			guard: func(f *modelFacts, i int) bool {
				state := f.cards[i].Entry.State
				return f.bound[i] != nil && f.bound[i].State == DispatchCompleted && (state == "working" || state == "review")
			},
			apply: func(w *modelWorld, m *modelMember, f *modelFacts) error {
				d := f.bound[f.index(m)]
				return SettleDispatch(w.root, m.id, d.Input.ID, d.Revision)
			}},
		{name: "D.authorizeWrapUp", cli: "kander dispatch authorize-wrap-up <request.json>",
			guard: func(f *modelFacts, i int) bool {
				d := f.bound[i]
				return active(f, i) && d.Input.Kind == "wrap-up" && d.WrapUpAuthority == nil && !f.world.members[i].executor
			},
			apply: func(w *modelWorld, m *modelMember, f *modelFacts) error {
				s, err := w.snapshot(m)
				if err != nil {
					return err
				}
				d := f.bound[f.index(m)]
				if _, err = AuthorizeDispatchWrapUp(w.root, m.id, d.Input.ID, d.Revision, "coordinator", "executor stopped", modelStopped(s)); err != nil {
					return err
				}
				m.self = true
				return nil
			}},
	}
}

func modelCommit(n int) string { return strings.Repeat(fmt.Sprintf("%x", 0xa+n), 40) }

func (w *modelWorld) dispatchInput(m *modelMember, kind, base string) DispatchInput {
	created, confirm := modelDispatchWindow()
	return DispatchInput{ID: w.nextID("dispatch"), TaskID: m.id, Kind: kind, Message: "model dispatch", Base: base, CreatedAt: created, ConfirmBy: confirm}
}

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

func (r modelReviewFacts) closedFor(task string) bool {
	seen := false
	for _, b := range r.batches {
		if containsID(b.members, task) {
			if !b.closed {
				return false
			}
			seen = true
		}
	}
	return seen
}

func (w *modelWorld) fixInput(m *modelMember) (DispatchInput, error) {
	review, err := w.readReview()
	if err != nil {
		return DispatchInput{}, err
	}
	b, run, ok := review.fixTarget(m.id)
	if !ok {
		return DispatchInput{}, reviewError("no assigned finding")
	}
	in := w.dispatchInput(m, "fix", b.target)
	binding := &DispatchFixBinding{BatchID: b.id}
	for _, finding := range run.findings {
		if containsID(run.assigned[finding], m.id) {
			binding.Findings = append(binding.Findings, DispatchFindingReference{FindingRef: FindingRef{run.id, finding}, PreviousRunID: run.previous})
		}
	}
	for _, r := range run.records {
		if r.TaskID == m.id {
			binding.Authors = append(binding.Authors, DispatchAuthorReference{Finding: FindingRef{run.id, r.FindingID}, RecordID: r.RecordID, Author: r.Author, Artifact: ArtifactReference{m.id, dispositionPath(r)}})
		}
	}
	in.Evidence.Fix = binding
	return in, nil
}

func (w *modelWorld) wrapUpInput(m *modelMember) (DispatchInput, error) {
	reviewRange, err := DispatchReviewRange(w.root, m.id)
	if err != nil {
		return DispatchInput{}, err
	}
	in := w.dispatchInput(m, "wrap-up", reviewRange.Descendant)
	in.Evidence.WrapUp = &DispatchWrapUpBinding{Artifact: ArtifactReference{m.id, dispatchPath(in.ID, "integration")}, Git: DispatchIntegration{DispatchID: in.ID, TaskID: m.id, CWD: w.root, SourceCommit: in.Base, ReviewTarget: in.Base, ReviewBase: reviewRange.Ancestor, TargetCommit: in.Base, TargetRef: "refs/heads/develop", Author: "coordinator", Basis: "structural model; no Git verification claimed", VerifiedAt: time.Now().UTC()}}
	return in, nil
}

func (w *modelWorld) acceptDispatch(m *modelMember, d *Dispatch) error {
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	_, err = MoveWithOptions(s.Entry, w.root, "working", MoveOptions{Authorization: d.Authorization})
	return err
}

func (w *modelWorld) completeDispatch(m *modelMember, d *Dispatch) error {
	if d.Input.Kind == "wrap-up" {
		if err := w.writeSummary(m); err != nil {
			return err
		}
		s, err := w.snapshot(m)
		if err != nil {
			return err
		}
		_, err = MoveWithOptions(s.Entry, w.root, "done", MoveOptions{Authorization: d.Authorization, DeliveryCommit: d.Input.Base, Result: "completed"})
		return err
	}
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	_, err = MoveWithOptions(s.Entry, w.root, "review", MoveOptions{Authorization: d.Authorization, DeliveryCommit: w.nextCommit()})
	return err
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

func (w *modelWorld) nextRoundInput(m *modelMember) (DispatchInput, error) {
	review, err := w.readReview()
	if err != nil {
		return DispatchInput{}, err
	}
	if b, ok := review.openFor(m.id); ok {
		assignedAny := false
		for _, r := range b.runs {
			if r.assigned != nil {
				continue
			}
			if err := w.assign(r, b.id, m.id); err != nil {
				return DispatchInput{}, err
			}
			assignedAny = true
		}
		if assignedAny {
			if review, err = w.readReview(); err != nil {
				return DispatchInput{}, err
			}
		}
	}
	if _, _, owes := review.fixTarget(m.id); owes {
		return w.fixInput(m)
	}
	if err := w.settleReview(m); err != nil {
		return DispatchInput{}, err
	}
	return w.wrapUpInput(m)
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
	return UpdateDocument(w.root, m.id, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision, Authorization: authFrom(s.Text)})
}

func modelRecoverable(f *modelFacts, i int) bool {
	state := f.cards[i].Entry.State
	live := state == "working" || state == "review"
	return f.blocked(i) && (!live || f.bound[i] == nil && f.attempts[i].Status != ExecutionPending && !f.world.members[i].adoptable())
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

func (w *modelWorld) unblock(m *modelMember) error {
	if !w.group {
		return nil
	}
	ckpt, err := w.checkpoint()
	if err != nil || ckpt == nil || ckpt.Members[m.id].Blocked == nil {
		return err
	}
	if err = w.reconcile(); err != nil {
		return err
	}
	ckpt, err = w.checkpoint()
	if err != nil || ckpt == nil || ckpt.Members[m.id].Blocked == nil {
		return err
	}
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	if !modelTerminal(s.Entry.State) {
		if a := authFrom(s.Text); a.DispatchID != "" {
			d, err := ReadDispatch(w.root, m.id, a.DispatchID)
			if err != nil {
				return modelInfra(err)
			}
			if d.State == DispatchCompleted {
				err = SettleDispatch(w.root, m.id, d.Input.ID, d.Revision)
			} else {
				err = EndDispatch(w.root, m.id, d.Input.ID, d.Revision, DispatchCancelled, "model", "model-decision")
			}
			if err != nil {
				return err
			}
		}
		attempt, err := w.memberAttempt(m)
		if err != nil {
			return err
		}
		if attempt.Status == ExecutionPending {
			if err = modelTakeover(w, m); err != nil {
				return err
			}
		}
	}
	return w.recoverMember(m)
}

func (w *modelWorld) recoverMember(m *modelMember) error {
	c, err := w.checkpoint()
	if err != nil {
		return err
	}
	s, err := w.snapshot(m)
	if err != nil {
		return err
	}
	_, err = RecoverCoordinator(context.Background(), w.root, CoordinatorRecover{GroupID: c.GroupID, Member: m.id, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Decision: "model-decision", Reason: "model recovery"}, s.Revision)
	if err != nil {
		return err
	}
	if !modelTerminal(s.Entry.State) {
		m.launcher, m.executor, m.unproven, m.self, m.stranded = nil, false, false, false, ""
		return w.oweRecovery(m)
	}
	return nil
}

func (w *modelWorld) planOf(id string) (ReviewPlan, bool, error) {
	for _, name := range w.plans {
		p, err := ReadReviewPlan(w.root, name)
		if err != nil {
			continue
		}
		if containsID(p.TaskIDs, id) {
			return p, true, nil
		}
	}
	return ReviewPlan{}, false, nil
}

func modelBatchIDs(batches []ReviewPlanBatch) []string {
	ids := make([]string, 0, len(batches))
	for _, b := range batches {
		ids = append(ids, b.BatchID)
	}
	return ids
}

func (w *modelWorld) oweRecovery(m *modelMember) error {
	p, planned, err := w.planOf(m.id)
	if err != nil {
		return err
	}
	item := "recovery-review:" + m.id
	required := slices.ContainsFunc(p.Batches, func(b ReviewPlanBatch) bool {
		return slices.Contains(slices.Collect(maps.Values(b.Requirements)), "required")
	})
	earlier := slices.ContainsFunc(m.debts, func(d modelDebt) bool { return d.item == item })
	if planned && !required && !m.dropped && !earlier {
		return nil
	}
	m.debts = append(slices.DeleteFunc(m.debts, func(d modelDebt) bool { return d.item == item }), modelDebt{item, modelBatchIDs(p.Batches)})
	return nil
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
	if err := w.unblock(m); err != nil {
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
		var d *Dispatch
		if a := authFrom(s.Text); a.DispatchID != "" {
			read, err := ReadDispatch(w.root, m.id, a.DispatchID)
			if err != nil {
				return modelInfra(err)
			}
			d = &read
		}
		if modelTerminal(s.Entry.State) {
			return nil
		}
		switch {
		case d != nil && d.State == DispatchPrepared:
			err = w.acceptDispatch(m, d)
		case d != nil && d.State == DispatchAccepted:
			if d.Input.Kind == "wrap-up" {
				return w.completeDispatch(m, d)
			}
			if err = w.startGroupTodoSiblings(m); err == nil {
				if err = w.settleReview(m); err == nil {
					err = w.completeDispatch(m, d)
				}
			}
		case s.Entry.State == "working" && !w.group:
			return w.plainDone(m)
		case s.Entry.State == "working":
			_, err = MoveEntry(s.Entry, w.root, "review")
		case d == nil && m.self && !w.group:
			_, err = MoveEntry(s.Entry, w.root, "working")
		default:
			var in DispatchInput
			if err = w.startGroupTodoSiblings(m); err == nil {
				if in, err = w.nextRoundInput(m); err == nil {

					if err = w.reconcile(); err == nil {
						_, err = PrepareDispatch(w.root, in)
					}
				}
			}
		}
		if err != nil {
			return err
		}
	}
	return errors.New("completion tail did not converge")
}

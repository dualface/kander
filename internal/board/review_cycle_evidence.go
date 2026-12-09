package board

import "github.com/dualface/kander/v2/internal/statemachine/reviewcycle"

// reviewLedgerScope is the review scope of an operation that reads the execution
// ledger of a member.
func reviewLedgerScope(ids []string, readOnly bool) LockScope {
	scope := reviewScope(ids, readOnly)
	scope.Groups = append(scope.Groups, taskStartGroup)
	return scope
}

// memberCycles reads the cycle a new run binds for each of its members.
func memberCycles(tx *Transaction, ids []string) (map[string]string, error) {
	cycles := make(map[string]string, len(ids))
	for _, id := range ids {
		s, err := tx.Snapshot(id)
		if err != nil {
			return nil, err
		}
		cycles[id] = planCycle(s)
	}
	return cycles, nil
}

// cycleUnchanged reports a card that only ever had one execution cycle. The card and
// the from side of a link count too: a binary with no ledger left no link for a
// change of its time.
func cycleUnchanged(tx *Transaction, s Snapshot) (bool, error) {
	l, err := readExecutionLedger(tx, s)
	if err != nil {
		return false, err
	}
	empty := emptyCycle(s.Entry.TaskID)
	state := reviewcycle.Initial(reviewcycle.Params{})
	var anchor string
	observe := func(cycle string) bool {
		next, ok := reviewcycle.Step(state, reviewcycle.Observe{Empty: cycle == empty, Matches: cycle == anchor}, reviewcycle.Params{})
		if ok && next.Remember {
			anchor = cycle
		}
		state = next
		return ok
	}
	if !observe(planCycle(s)) {
		return false, nil
	}
	for _, link := range l.chain {
		if !observe(link.FromCycle) || !observe(link.ToCycle) {
			return false, nil
		}
	}
	return true, nil
}

// runCoversCycle reports a run that reviewed the current cycle of a member. A run
// from before the binding names no cycle, so it counts only while no other existed.
func runCoversCycle(tx *Transaction, run ReviewRun, id string) (bool, error) {
	s, err := tx.Snapshot(id)
	if err != nil {
		return false, err
	}
	recorded, listed := run.MemberCycles[id]
	facts := reviewcycle.Coverage{Bound: run.MemberCycles != nil, Listed: listed, Matches: recorded == planCycle(s)}
	if !facts.Bound {
		facts.Legacy, err = cycleUnchanged(tx, s)
		if err != nil {
			return false, err
		}
	}
	_, ok := reviewcycle.Step(reviewcycle.Initial(reviewcycle.Params{}), facts, reviewcycle.Params{})
	return ok, nil
}

// requireCurrentConclusions refuses a new closure on the evidence of another
// execution cycle. It runs at the close only: a closed batch stays valid after its
// member moved on. A chain may start in the old cycle, as long as its head reviewed
// the current one.
func requireCurrentConclusions(tx *Transaction, b ReviewBatch, r ReviewCloseRequest) error {
	for _, role := range reviewRequirementRoles(b.Requirements) {
		if b.Requirements[role] != "required" {
			continue
		}
		var run ReviewRun
		ok, err := readReviewJSON(tx, reviewRunName(r.Roles[role].RunID), &run)
		if err != nil {
			return err
		}
		if !ok {
			return reviewError("missing run")
		}
		for _, id := range b.TaskIDs {
			excluded, err := memberExcluded(tx, id)
			if err != nil {
				return err
			}
			if excluded {
				continue
			}
			current, err := runCoversCycle(tx, run, id)
			if err != nil {
				return err
			}
			if !current {
				return reviewError(t("board.review_stale_conclusion", run.RunID, role, id, b.BatchID))
			}
		}
	}
	return nil
}

// staleRunActions names each role and member of an open batch that has successful
// runs, none of them of the current cycle of the member.
func staleRunActions(tx *Transaction, b ReviewBatch, runs []ReviewRun) ([]ReviewNextAction, error) {
	var actions []ReviewNextAction
	for _, role := range reviewRequirementRoles(b.Requirements) {
		if b.Requirements[role] != "required" {
			continue
		}
		heads := reviewChainHeads(runs, role)
		if len(heads) == 0 {
			continue
		}
		for _, id := range b.TaskIDs {
			excluded, err := memberExcluded(tx, id)
			if err != nil {
				return nil, err
			}
			if excluded {
				continue
			}
			current := false
			for _, run := range runs {
				if run.Role != role || run.ExecutionStatus != "ok" {
					continue
				}
				if current, err = runCoversCycle(tx, run, id); current || err != nil {
					break
				}
			}
			if err != nil {
				return nil, err
			}
			if !current {
				actions = append(actions, ReviewNextAction{Action: "rerun-current-cycle", BatchID: b.BatchID, Role: role, RunIDs: heads, TaskID: id})
			}
		}
	}
	return actions, nil
}

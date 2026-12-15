package board

import (
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
	"github.com/dualface/kander/v2/internal/statemachine/reviewcycle"
	"github.com/dualface/kander/v2/internal/statemachine/reviewobligation"
)

func (r *ReadTx) cycleUnchangedTx(s Snapshot) (bool, error) {
	l, err := r.readExecutionLedgerTx(s)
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

func (r *ReadTx) runCoversCycleTx(run ReviewRun, id string) (bool, error) {
	s, err := r.Snapshot(id)
	if err != nil {
		return false, err
	}
	recorded, listed := run.MemberCycles[id]
	facts := reviewcycle.Coverage{
		Bound:   run.MemberCycles != nil,
		Listed:  listed,
		Matches: recorded == planCycle(s),
	}
	if !facts.Bound {
		facts.Legacy, err = r.cycleUnchangedTx(s)
		if err != nil {
			return false, err
		}
	}
	_, ok := reviewcycle.Step(reviewcycle.Initial(reviewcycle.Params{}), facts, reviewcycle.Params{})
	return ok, nil
}

func (r *ReadTx) requireCurrentConclusionsTx(b ReviewBatch, req ReviewCloseRequest) error {
	for _, role := range reviewRequirementRoles(b.Requirements) {
		if b.Requirements[role] != "required" {
			continue
		}
		conc, ok := req.Roles[role]
		if !ok || !ValidReviewID(conc.RunID) {
			return reviewError("missing required role conclusion: " + role)
		}
		run, err := r.ReadReviewRun(conc.RunID)
		if err != nil {
			return err
		}
		for _, id := range b.TaskIDs {
			excluded, err := r.memberExcludedTx(id)
			if err != nil {
				return err
			}
			if excluded {
				continue
			}
			current, err := r.runCoversCycleTx(run, id)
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

func (r *ReadTx) projectObligationTx(p ReviewPlan, planned bool, id string, bound uint32) (reviewobligation.State, error) {
	params := reviewobligation.Params{MaxBatch: bound}
	st := reviewobligation.Initial(params)
	s, err := r.Snapshot(id)
	if err != nil {
		return st, err
	}
	excluded, err := r.memberExcludedTx(id)
	if err != nil {
		return st, err
	}
	st.Done = !allowsPlanEvidence(planevidence.TakesObligations{
		Excluded: excluded,
		Working:  s.Entry.State == "working",
		Review:   s.Entry.State == "review",
	})
	if planned {
		if len(p.Batches) >= int(bound) {
			return st, errKernelState(id)
		}
		cycle := planCycle(s)
		st.Planned, st.Bound, st.Count = true, p.Cycles[id] == cycle, uint64(len(p.Batches))
		for i, b := range p.Batches {
			st.Has[i] = containsID(b.TaskIDs, id)
			if st.Req[i], err = batchRequiredSet(b); err != nil {
				return st, err
			}
			var c ReviewClosure
			closed, err := r.readGroupJSON(reviewControlGroup, closureName(b.BatchID), &c)
			if err != nil {
				return st, err
			}
			st.Closed[i] = closed
			if st.Cur[i], err = currentRoles(b, c, closed, id, cycle); err != nil {
				return st, err
			}
		}
		if from, ok := p.CycleBatchFrom[id]; ok {
			st.CycNeed, st.CycFrom = true, uint64(from)
		}
		for _, o := range p.DropObligations {
			if !containsID(o.TaskIDs, id) {
				continue
			}
			for _, role := range o.Roles {
				kr, err := kernelRole(role)
				if err != nil {
					return st, err
				}
				st.DropRec = st.DropRec.With(kr)
				st.DropFloor[kr] = max(st.DropFloor[kr], uint64(o.FromBatch))
			}
		}
		if st.DroppedRoles, err = kernelRoleSet(p.DroppedRoles[id]); err != nil {
			return st, err
		}
	}
	var o RecoveryReview
	exists, err := r.readGroupJSON(reviewControlGroup, recoveryReviewName(id), &o)
	if err != nil || !exists {
		return st, err
	}
	if !allowsPlanEvidence(planevidence.RecoveryRecord{
		Schema:  o.Schema == 1,
		Task:    o.TaskID == id,
		Planned: o.PlanID != "",
		Roles:   len(o.Roles) != 0,
	}) {
		return st, reviewError("invalid recovery review: " + id)
	}
	if st.RecRoles, err = kernelRoleSet(o.Roles); err != nil {
		return st, err
	}
	st.Rec, st.RecReleased = reviewobligation.RecoveryNoPlan, o.ReleaseDecision != ""
	if o.PlanID != "" {
		st.Rec = reviewobligation.RecoveryPlanned
		if o.PlanID == p.PlanID {
			st.RecFloor = uint64(o.FromBatch)
		}
	}
	return st, nil
}

func (r *ReadTx) loadMemberKernelTx(p ReviewPlan, planned bool, id string, bound uint32) (*memberKernel, error) {
	st, err := r.projectObligationTx(p, planned, id, bound)
	if err != nil {
		return nil, err
	}
	return &memberKernel{id: id, state: st, params: reviewobligation.Params{MaxBatch: bound}}, nil
}

func (tx *Tx) stageRecoveryReviewTx(id, recovery string) error {
	p, exists, err := tx.readTaskPlanTx(id)
	if err != nil {
		return err
	}
	k, err := tx.loadMemberKernelTx(p, exists, id, kernelBound(p))
	if err != nil {
		return err
	}
	keeps, err := queryKernel(k, reviewobligation.ResetKeepsRecord)
	if err != nil {
		return err
	}
	if !k.step(reviewobligation.Reset{}) {
		return reviewError("recovery of a member that left its review: " + id)
	}
	switch {
	case keeps:
		return nil
	case k.state.Rec == reviewobligation.RecoveryNoPlan:
		return tx.putGroupJSON(reviewControlGroup, recoveryReviewName(id), RecoveryReview{
			Schema:     1,
			TaskID:     id,
			RecoveryID: recovery,
			Roles:      []string{},
		})
	default:
		return tx.putGroupJSON(reviewControlGroup, recoveryReviewName(id), RecoveryReview{
			Schema:     1,
			TaskID:     id,
			PlanID:     p.PlanID,
			RecoveryID: recovery,
			FromBatch:  int(k.state.RecFloor),
			Roles:      roleNames(k.state.RecRoles),
		})
	}
}

func (r *ReadTx) recoveryReviewOwedTx(p ReviewPlan, id string) ([]string, bool, error) {
	k, err := r.loadMemberKernelTx(p, true, id, kernelBound(p))
	if err != nil {
		return nil, false, err
	}
	roles, err := queryKernel(k, reviewobligation.RecoveryMissing)
	if err != nil {
		return nil, false, err
	}
	owed, err := queryKernel(k, reviewobligation.RecoveryOwed)
	if err != nil {
		return nil, false, err
	}
	var missing []string
	if roles != 0 {
		missing = roleNames(roles)
	}
	return missing, owed, nil
}

func (r *ReadTx) memberObligationsOpenTx(historical bool, member string) (bool, error) {
	if historical {
		return false, nil
	}
	excluded, err := r.memberExcludedTx(member)
	if err != nil || excluded {
		return false, err
	}
	card, err := r.Snapshot(member)
	if err != nil {
		return false, err
	}
	return allowsPlanEvidence(planevidence.MemberOpen{Done: card.Entry.State == "done", Archived: card.Entry.State == "archived"}), nil
}

func (r *ReadTx) coveringRolesTx(b ReviewPlanBatch, c ReviewClosure, id string) (reviewobligation.RoleSet, error) {
	var set reviewobligation.RoleSet
	for role, requirement := range b.Requirements {
		if requirement != "required" {
			continue
		}
		runID := c.Request.Roles[role].RunID
		at := slices.IndexFunc(c.View.Runs, func(rv ReviewRunView) bool { return rv.Run.RunID == runID })
		if at < 0 {
			continue
		}
		covers, err := r.runCoversCycleTx(c.View.Runs[at].Run, id)
		if err != nil {
			return 0, err
		}
		if !covers {
			continue
		}
		kr, err := kernelRole(role)
		if err != nil {
			return 0, err
		}
		set = set.With(kr)
	}
	return set, nil
}

func (r *ReadTx) closeMemberKernelsTx(p ReviewPlan, at int, c ReviewClosure) error {
	for _, id := range p.TaskIDs {
		excluded, err := r.memberExcludedTx(id)
		if err != nil {
			return err
		}
		if excluded {
			continue
		}
		s, err := r.Snapshot(id)
		if err != nil {
			return err
		}
		k, err := r.loadMemberKernelTx(p, true, id, kernelBound(p))
		if err != nil {
			return err
		}
		current, err := currentRoles(p.Batches[at], c, true, id, planCycle(s))
		if err != nil {
			return err
		}
		covered, err := r.coveringRolesTx(p.Batches[at], c, id)
		if err != nil {
			return err
		}
		if !k.step(reviewobligation.Close{At: uint64(at), Current: current, Covered: covered}) {
			return errKernelState(id)
		}
	}
	return nil
}

func (tx *Tx) releaseRecoveryObligationTx(p ReviewPlan, rel ReviewObligationRelease, decision string) error {
	if strings.TrimSpace(decision) == "" || len(rel.TaskIDs) == 0 {
		return reviewError("release_obligation requires decision and task_ids")
	}
	for _, rawID := range rel.TaskIDs {
		id, err := NormalizeTaskID(rawID)
		if err != nil {
			return err
		}
		if !containsID(p.TaskIDs, id) {
			return reviewError("release_obligation member not in plan: " + id)
		}
		k, err := tx.loadMemberKernelTx(p, true, id, kernelBound(p))
		if err != nil {
			return err
		}
		if !k.step(reviewobligation.ReleaseRecovery{}) {
			return reviewError("release_obligation refused for " + id)
		}
		var rec RecoveryReview
		found, err := tx.readGroupJSON(reviewControlGroup, recoveryReviewName(id), &rec)
		if err != nil || !found {
			return firstError(err, reviewError("missing recovery review: "+id))
		}
		rec.ReleaseDecision = decision
		if err := tx.putGroupJSON(reviewControlGroup, recoveryReviewName(id), rec); err != nil {
			return err
		}
	}
	return nil
}

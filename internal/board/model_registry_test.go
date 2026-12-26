package board

import (
	"errors"
	"fmt"
	"slices"
)

type modelInvariant struct {
	id         string
	definition string
	check      func(before, after *modelFacts) error
}

var modelInvariants = []modelInvariant{
	{id: "I1", check: modelCheckI1, definition: "A card in working or review has exactly one current execution record, with status pending, running or unresolved."},
	{id: "I2", check: modelCheckI2, definition: "Each execution cycle change has one execution transition record that links the old cycle to the new cycle."},
	{id: "I3", check: modelCheckI3, definition: "Each OWNER, SESSION or WINDOW change has one execution transition record."},
	{id: "I6", check: modelCheckI6, definition: "Each review run of a plan member belongs to a batch of that plan. Successful runs of one role form one chain, or carry an explicit replacement record."},
	{id: "I7", definition: "Before a review batch advances, each assigned finding has an author disposition.", check: modelCheckI7},
	{id: "I8", check: modelCheckI8, definition: "A member that ends in archived or trash gets a member exclusion record in the same transaction, and later plan writes skip its copy. An excluded member's assigned findings may wait for withdrawal, but they need a withdrawn disposition before aggregation and closure. A done member is not excluded, and archiving it later does not exclude it, but plan writes skip the copies of every archived member."},
	{id: "I10", check: modelCheckI10, definition: "When a card enters done, each batch of its plan that names it is closed, each drop obligation on it is discharged by a later closed batch that requires the role, and its recovery obligation is discharged by actual reviews or, for a member reset with no plan under an all N/A plan, by a recorded decision."},
	{id: "I11", check: modelCheckI11, definition: "When a card enters done, it has no debt in the operation history: each reset and each dropped required batch has a later closed batch that names the card and requires a role. F.doneOwing tries the move while a debt is open, and a refusal of the review gate must name that debt."},
	{id: "I12", check: modelCheckI12, definition: "A card that 1.0.0 reclaimed with no handoff and no stored link stays on its chain: its current record has the cycle of the card. The world records the reclaim where it runs, so the check does not read the mark it proves."},
}

func modelCheckEach(before, after *modelFacts, check func(i int, old *modelMemberFacts, now modelMemberFacts) error) error {
	for i := range after.world.members {
		var old *modelMemberFacts
		if before != nil {
			member := before.member(i)
			old = &member
		}
		if err := check(i, old, after.member(i)); err != nil {
			return fmt.Errorf("%s: %w", after.world.members[i].label, err)
		}
	}
	return nil
}

func modelCheckI1(before, after *modelFacts) error {
	return modelCheckEach(before, after, func(_ int, _ *modelMemberFacts, m modelMemberFacts) error {
		if state := m.card.Entry.State; state != "working" && state != "review" {
			return nil
		}
		cur := m.ledger.current
		if cur == nil || cur.ExecutionTerminal() {
			return fmt.Errorf("card in %s has no current execution record: %+v", m.card.Entry.State, cur)
		}
		return nil
	})
}

func modelCheckI2(before, after *modelFacts) error {
	return modelCheckEach(before, after, func(_ int, old *modelMemberFacts, m modelMemberFacts) error {
		if old == nil || !m.chained() || planCycle(old.card) == planCycle(m.card) {
			return nil
		}
		if m.ledger.end() <= old.ledger.end() {
			return errors.New("the cycle changed with no transition")
		}
		if tail, _ := m.ledger.tail(); tail.ToCycle != planCycle(m.card) {
			return errors.New("the last transition does not reach the cycle of the card")
		}
		return nil
	})
}

func modelCheckI3(before, after *modelFacts) error {
	return modelCheckEach(before, after, func(_ int, old *modelMemberFacts, m modelMemberFacts) error {
		if old == nil || !m.chained() {
			return nil
		}
		was := [3]string{}
		was[0], was[1], was[2] = cardExecutionFacts(old.card)
		now := [3]string{}
		now[0], now[1], now[2] = cardExecutionFacts(m.card)
		if was != now && m.ledger.end() <= old.ledger.end() {
			return fmt.Errorf("execution fields changed from %v to %v with no transition", was, now)
		}

		if old.ledger.assertCard(old.card) != nil {
			return nil
		}
		return m.ledger.assertCard(m.card)
	})
}

func modelCheckI7(before, after *modelFacts) error {
	if before == nil {
		return nil
	}
	for _, b := range after.review.batches {
		old, ok := before.review.batch(b.id)
		if !ok || old.target == b.target {
			continue
		}
		for _, run := range old.runs {
			if open := run.undisposed(); len(open) > 0 {
				return fmt.Errorf("batch %s advanced from %s with undisposed findings %v", b.id, old.target, open)
			}
		}
	}
	return nil
}

func modelCheckI6(_, after *modelFacts) error {

	if len(after.review.foreign) > 0 && after.world.stray == "" {
		return fmt.Errorf("runs outside the plan: %v", after.review.foreign)
	}
	for _, b := range after.review.batches {
		if !b.closed {
			continue
		}
		for _, role := range b.required {
			head, ok := b.head(role)
			if !ok {
				return fmt.Errorf("closed batch %s has no %s run", b.id, role)
			}
			chain := b.chain(head)
			for _, r := range b.runs {
				if _, retired := b.superseded[r.id]; r.role == role && !chain[r.id] && !retired {
					return fmt.Errorf("run %s of closed batch %s is outside the chain with no record", r.id, b.id)
				}
			}
		}
	}
	return nil
}

func modelCheckI8(before, after *modelFacts) error {
	if before == nil {
		return nil
	}
	for i, m := range after.world.members {
		was, now := before.cards[i].Entry.State, after.cards[i].Entry.State
		if was != now && (now == "archived" || now == "trash") {
			member := was != "todo" && before.review.planned() || after.world.group
			wants := member && !(was == "done" && now == "archived")
			if !after.member(i).chained() {
				continue
			}
			if after.excluded[i] != wants {
				return fmt.Errorf("%s: move %s to %s: exclusion record %v, want %v", m.label, was, now, after.excluded[i], wants)
			}
		}

		if (before.excluded[i] || was == "archived") && after.copies[i] != "" && after.copies[i] != before.copies[i] {
			return fmt.Errorf("%s: a plan write reached a member that left", m.label)
		}
	}
	for _, b := range after.review.batches {
		old, ok := before.review.batch(b.id)
		if !b.closed || !ok || old.closed {
			continue
		}
		for _, r := range b.runs {
			if open := r.undisposed(); len(open) > 0 {
				return fmt.Errorf("batch %s closed with undisposed findings %v", b.id, open)
			}
		}
	}
	return nil
}

func modelCheckI10(before, after *modelFacts) error {
	if before == nil {
		return nil
	}
	return modelCheckEach(before, after, func(i int, old *modelMemberFacts, m modelMemberFacts) error {
		if old.card.Entry.State == "done" || m.card.Entry.State != "done" {
			return nil
		}
		return modelReviewPaid(after.world, m.card)
	})
}

func modelCheckI11(before, after *modelFacts) error {
	if before == nil {
		return nil
	}
	return modelCheckEach(before, after, func(i int, old *modelMemberFacts, m modelMemberFacts) error {
		if owed := after.owed(i); old.card.Entry.State != "done" && m.card.Entry.State == "done" && len(owed) > 0 {
			return fmt.Errorf("entered done owing %v", owed)
		}
		return nil
	})
}

func modelCheckI12(_, after *modelFacts) error {
	return modelCheckEach(nil, after, func(i int, _ *modelMemberFacts, m modelMemberFacts) error {
		if !after.world.members[i].oldReclaimed || !m.chained() || m.ledger.synthesized < len(m.ledger.chain) {
			return nil
		}
		if cur := m.ledger.current; cur == nil || cur.Cycle != planCycle(m.card) || cur.Kind != ExecutionReclaim {
			return fmt.Errorf("an old reclaim left the record %+v off the card", cur)
		}
		return nil
	})
}

func modelReviewPaid(w *modelWorld, s Snapshot) error {
	id := s.Entry.TaskID
	return WithTransaction(w.root, reviewScope(nil, true), func(tx *Transaction) error {
		p, exists, err := readTaskPlan(tx, id)
		if err != nil || !exists {
			return err
		}
		closures := map[string]ReviewClosure{}
		for _, b := range p.Batches {
			var c ReviewClosure
			closed, err := readReviewJSON(tx, closureName(b.BatchID), &c)
			if err != nil {
				return err
			}
			if closed {
				closures[b.BatchID] = c
			} else if containsID(b.TaskIDs, id) {
				return fmt.Errorf("entered done with open batch %s", b.BatchID)
			}
		}
		paid := func(from int, role, cycle string) bool {
			for _, b := range p.Batches[min(from, len(p.Batches)):] {
				c, closed := closures[b.BatchID]
				if closed && containsID(b.TaskIDs, id) && b.Requirements[role] == "required" && (cycle == "" || closedInCycle(c, role, id, cycle)) {
					return true
				}
			}
			return false
		}
		for _, o := range p.DropObligations {
			for _, role := range o.Roles {
				if containsID(o.TaskIDs, id) && !paid(o.FromBatch, role, "") {
					return fmt.Errorf("entered done owing %s of dropped batch %s", role, o.BatchID)
				}
			}
		}
		var o RecoveryReview
		ok, err := readReviewJSON(tx, recoveryReviewName(id), &o)
		if err != nil || !ok {
			return err
		}
		roles, cycle := o.Roles, ""
		if o.PlanID == "" {
			roles, cycle = slices.Concat(o.Roles, planRequiredRoles(p)), planCycle(s)
			if len(roles) == 0 && o.ReleaseDecision == "" {
				return fmt.Errorf("entered done with an unreleased recovery under an all N/A plan")
			}
		}
		for _, role := range roles {
			if !paid(o.FromBatch, role, cycle) {
				return fmt.Errorf("entered done owing %s of recovery %s", role, o.RecoveryID)
			}
		}
		return nil
	})
}

func modelCheckInvariants(before, after *modelFacts, op string) []string {
	var violations []string
	for _, inv := range modelInvariants {
		if inv.check == nil {
			continue
		}
		if err := inv.check(before, after); err != nil {
			violations = append(violations, fmt.Sprintf("%s after %s: %v", inv.id, op, err))
		}
	}
	return violations
}

type modelEvidenceClass string

const (
	modelReached  modelEvidenceClass = "model"
	modelDirected modelEvidenceClass = "directed"
	modelOutside  modelEvidenceClass = "outside"
)

type modelDeadEnd struct {
	id     string
	owner  string
	class  modelEvidenceClass
	proof  string
	covers func(modelDiagnosis) bool
}

var modelDeadEnds = []modelDeadEnd{}

func modelClassify(list []modelDeadEnd, d modelDiagnosis) string {
	for _, entry := range list {
		if entry.covers != nil && entry.covers(d) {
			return entry.id
		}
	}
	return ""
}

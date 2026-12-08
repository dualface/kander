package board

import (
	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

// retainReviewDependencies walks the references of kept records. Each record
// can become kept only once. Parents and children share ownership, while a
// predecessor or resolved batch is needed only by a reader that names it.
func retainReviewDependencies(p *prunePlan, runs map[string]ReviewRun, batches map[string]ReviewBatch, plans map[string]ReviewPlan) {
	const (
		run = iota
		batch
		plan
	)
	type record struct {
		kind int
		id   string
	}
	candidates := [...]map[string]bool{p.runs, p.batches, p.plans}
	edges := make(map[record][]record)
	link := func(from, to record, relation completionevidence.ReverseDependency) {
		if _, exists := candidates[to.kind][to.id]; !exists {
			return
		}
		edges[from] = append(edges[from], to)
		if workflow.CompletionAllows(relation) {
			edges[to] = append(edges[to], from)
		}
	}
	for id, r := range runs {
		from := record{run, id}
		link(from, record{batch, r.BatchID}, completionevidence.ReverseDependency{BatchMembership: true})
		link(from, record{run, r.PreviousRunID}, completionevidence.ReverseDependency{})
	}
	for id, b := range batches {
		from := record{batch, id}
		link(from, record{plan, b.PlanID}, completionevidence.ReverseDependency{PlanMembership: true})
		link(from, record{batch, b.PreviousBatchID}, completionevidence.ReverseDependency{})
	}
	for id, planRecord := range plans {
		for _, resolved := range planRecord.ResolvedBatches {
			link(record{plan, id}, record{batch, resolved.Request.BatchID}, completionevidence.ReverseDependency{})
		}
	}
	var kept []record
	for kind, records := range candidates {
		for id, candidate := range records {
			if !candidate {
				kept = append(kept, record{kind, id})
			}
		}
	}
	for i := 0; i < len(kept); i++ {
		from := kept[i]
		for _, to := range edges[from] {
			if workflow.CompletionAllows(completionevidence.RetainDependency{
				OwnerKept: !candidates[from.kind][from.id], Candidate: candidates[to.kind][to.id],
			}) {
				candidates[to.kind][to.id] = false
				kept = append(kept, to)
			}
		}
	}
}

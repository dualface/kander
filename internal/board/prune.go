package board

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/archivepruneguards"
	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/workflow"
)

const pruneControlGroup = "00000000-prune-group"

type PruneReport struct {
	Runs       []string
	Batches    []string
	Plans      []string
	Tasks      []string
	Dispatches []string
	Groups     []string
	Files      int
	Bytes      int64
	Warnings   []string
	Err        error
}

func (r PruneReport) Empty() bool {
	return r.Files == 0 && len(r.Runs)+len(r.Batches)+len(r.Plans)+len(r.Tasks)+len(r.Dispatches)+len(r.Groups) == 0
}

type pruneReceipt struct {
	Schema     int              `json:"schema"`
	TaskID     string           `json:"task_id"`
	Runs       []string         `json:"runs"`
	Batches    []string         `json:"batches"`
	Plans      []string         `json:"plans"`
	PrunedAt   string           `json:"pruned_at"`
	Withdrawal *ReviewExclusion `json:"withdrawal,omitempty"`
}

type pruneIntent struct {
	Schema int    `json:"schema"`
	TaskID string `json:"task_id"`
	At     string `json:"at"`
}

type prunePlan struct {
	runs, batches, plans, taskPlans, recoveries, exclusions, starts, dispatches, groups map[string]bool
	readRuns                                                                            map[string]bool
	runPrev                                                                             map[string]string
	receipts                                                                            map[string]*pruneReceipt
}

func pruneIntentName(id string) string  { return "pending/" + id + ".json" }
func pruneReceiptName(id string) string { return "receipts/" + id + ".json" }

func stageArchivePruneIntent(tx *Transaction, id string) error {
	b, err := json.MarshalIndent(pruneIntent{Schema: 1, TaskID: id, At: nowStamp()}, "", "  ")
	if err != nil {
		return err
	}
	return tx.PutGroup(pruneControlGroup, pruneIntentName(id), string(b)+"\n")
}

func receiptBindsWithdrawal(r pruneReceipt, operation string) bool {
	e := r.Withdrawal
	return workflow.Allows(memberdelivery.StoredWithdrawal{
		Operation: e.ExclusionID != "" && e.ExclusionID == operation,
		Named:     e.PlanID != "", NamedPlan: len(r.Plans) == 1 && r.Plans[0] == e.PlanID, NoPlan: len(r.Plans) == 0,
	})
}

func PruneArchived(root string) (PruneReport, error) {
	return PruneReport{}, kanbanError("board.transaction_invalid", root)
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

func dropFalse(m map[string]bool) {
	for k, v := range m {
		if !v {
			delete(m, k)
		}
	}
}

func archivePruneGroupAllowed(name string, checkpointEligible bool) bool {
	_, ok := archivepruneguards.Step(archivepruneguards.Initial(archivepruneguards.Params{}), archivepruneguards.GroupControlGate{
		ValidGroupName:     ValidTaskGroup(name),
		ReservedPrefix:     strings.HasPrefix(name, "00000000-"),
		CheckpointEligible: checkpointEligible,
	}, archivepruneguards.Params{})
	return ok
}

func archiveDecisionMatches(text string, e ReviewExclusion) bool {
	body, ok := SectionBody(text, "LIFECYCLE_DECISION")
	lines := strings.Split(strings.TrimSpace(body), "\n")
	var decision struct {
		Reason    string
		Reference string `json:"decision_reference"`
	}
	return ok && json.Unmarshal([]byte(lines[len(lines)-1]), &decision) == nil &&
		workflow.Allows(memberdelivery.ArchiveDecision{Reason: e.Reason != "", SameReason: e.Reason == decision.Reason, Reference: e.Decision != "", SameReference: e.Decision == decision.Reference})
}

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

func PruneSummary(r PruneReport) []string {
	var lines []string
	if r.Empty() {
		lines = append(lines, t("board.prune_nothing"))
	} else {
		none := func(ids []string) string {
			if len(ids) == 0 {
				return "-"
			}
			return strings.Join(ids, ", ")
		}
		lines = append(lines, t("board.prune_summary", itoa(r.Files), formatBytes(r.Bytes), none(r.Runs), none(r.Batches), none(r.Plans), none(r.Tasks), none(r.Dispatches), none(r.Groups)))
	}
	for _, w := range r.Warnings {
		lines = append(lines, t("board.prune_kept", w))
	}
	if r.Err != nil {
		lines = append(lines, t("board.prune_failed", r.Err.Error()))
	}
	return lines
}

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	value, suffix := float64(n), []string{"KiB", "MiB", "GiB", "TiB"}
	i := -1
	for value >= unit && i < len(suffix)-1 {
		value /= unit
		i++
	}
	return strconv.FormatFloat(value, 'f', 1, 64) + " " + suffix[i]
}

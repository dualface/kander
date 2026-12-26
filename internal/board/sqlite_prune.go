package board

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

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

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

func dropFalse(m map[string]bool) {
	maps.DeleteFunc(m, func(_ string, v bool) bool { return !v })
}

func archivePruneGroupAllowed(name string, checkpointEligible bool) bool {
	return ValidTaskGroup(name) && !strings.HasPrefix(name, "00000000-") && checkpointEligible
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

func loadGroupJSONByID[T any](tx *Tx, group, prefix, suffix string, noNestedSlash bool, idOf func(T) string) (map[string]T, error) {
	paths, err := tx.ListGroupDocuments(group, prefix)
	if err != nil {
		return nil, err
	}
	out := map[string]T{}
	for _, p := range paths {
		if !strings.HasSuffix(p, suffix) {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(p, prefix), suffix)
		if noNestedSlash && strings.Contains(name, "/") {
			continue
		}
		var v T
		if ok, err := tx.readGroupJSON(group, p, &v); err == nil && ok && idOf(v) == name {
			out[name] = v
		}
	}
	return out, nil
}

func (tx *Tx) PruneArchived() (PruneReport, error) {
	var report PruneReport
	rows, _, err := tx.ListTasks(TaskListQuery{}, nil)
	if err != nil {
		return report, err
	}
	taskState := make(map[string]string, len(rows))
	groupOf := map[string]string{}
	groupMembers := map[string][]string{}
	for _, row := range rows {
		id := row.Summary.TaskID
		taskState[id] = row.Summary.State
		if row.Summary.TaskGroup != "" {
			groupOf[id] = row.Summary.TaskGroup
			groupMembers[row.Summary.TaskGroup] = append(groupMembers[row.Summary.TaskGroup], id)
		}
	}
	settledGroups := make(map[string]bool, len(groupMembers))
	for g, members := range groupMembers {
		allEnded := !slices.ContainsFunc(members, func(id string) bool {
			col := taskState[id]
			return !workflow.CompletionAllows(completionevidence.PruneTerminal{Archive: col == "archived", Trash: col == "trash"})
		})
		settledGroups[g] = workflow.CompletionAllows(completionevidence.SettledGroup{Readable: true, Nonempty: len(members) != 0, AllEnded: allEnded})
	}
	held, err := tx.RetainedHandoffTasks()
	if err != nil {
		return report, err
	}
	settled := func(id string) bool {
		if held[id] || !taskIDRe.MatchString(id) {
			return false
		}
		g := groupOf[id]
		return workflow.CompletionAllows(completionevidence.SettledCard{Archive: taskState[id] == "archived", Readable: true, Grouped: g != "", Settled: settledGroups[g]})
	}
	allSettled := func(ids []string) bool {
		return workflow.CompletionAllows(completionevidence.AllOwners{Nonempty: len(ids) != 0, Settled: !slices.ContainsFunc(ids, func(id string) bool { return !settled(id) })})
	}

	plans, err := loadGroupJSONByID(tx, reviewControlGroup, "plans/", ".json", false, func(v ReviewPlan) string { return v.PlanID })
	if err != nil {
		return report, err
	}
	batches, err := loadGroupJSONByID(tx, reviewControlGroup, "batches/", ".json", false, func(v ReviewBatch) string { return v.BatchID })
	if err != nil {
		return report, err
	}
	runs, err := loadGroupJSONByID(tx, reviewControlGroup, "runs/", "/run.json", true, func(v ReviewRun) string { return v.RunID })
	if err != nil {
		return report, err
	}

	plan := &prunePlan{
		runs: map[string]bool{}, batches: map[string]bool{}, plans: map[string]bool{}, taskPlans: map[string]bool{},
		recoveries: map[string]bool{}, exclusions: map[string]bool{}, starts: map[string]bool{}, dispatches: map[string]bool{},
		groups: map[string]bool{}, receipts: map[string]*pruneReceipt{},
	}
	for id, p := range plans {
		plan.plans[id] = allSettled(p.TaskIDs)
	}
	for id, b := range batches {
		_, hasPlan := plans[b.PlanID]
		plan.batches[id] = workflow.CompletionAllows(completionevidence.PruneCandidate{Owners: allSettled(b.TaskIDs), Parent: hasPlan, ParentCandidate: plan.plans[b.PlanID]})
	}
	for id, r := range runs {
		_, hasBatch := batches[r.BatchID]
		plan.runs[id] = workflow.CompletionAllows(completionevidence.PruneCandidate{Owners: allSettled(r.TaskIDs), Parent: hasBatch, ParentCandidate: plan.batches[r.BatchID]})
	}
	retainReviewDependencies(plan, runs, batches, plans)
	dropFalse(plan.runs)
	dropFalse(plan.batches)
	dropFalse(plan.plans)

	pointed := map[string]bool{}
	if paths, err := tx.ListGroupDocuments(reviewControlGroup, "task-plans/"); err != nil {
		return report, err
	} else {
		for _, p := range paths {
			if !strings.HasSuffix(p, ".json") {
				continue
			}
			name := strings.TrimSuffix(strings.TrimPrefix(p, "task-plans/"), ".json")
			pointed[name] = true
			var ptr struct {
				PlanID string `json:"plan_id"`
			}
			if ok, err := tx.readGroupJSON(reviewControlGroup, p, &ptr); err == nil && ok {
				_, live := plans[ptr.PlanID]
				if workflow.CompletionAllows(completionevidence.PruneCandidate{Owners: settled(name), Parent: live, ParentCandidate: plan.plans[ptr.PlanID]}) {
					plan.taskPlans[name] = true
				}
			}
		}
	}
	if paths, err := tx.ListGroupDocuments(reviewControlGroup, "recovery-reviews/"); err != nil {
		return report, err
	} else {
		for _, p := range paths {
			if name, ok := strings.CutSuffix(strings.TrimPrefix(p, "recovery-reviews/"), ".json"); ok {
				if workflow.CompletionAllows(completionevidence.OrphanRecovery{Pointed: pointed[name], Settled: settled(name)}) {
					plan.recoveries[name] = true
				}
			}
		}
	}
	receiptFor := func(id string) *pruneReceipt {
		if plan.receipts[id] == nil {
			plan.receipts[id] = &pruneReceipt{Schema: 1, TaskID: id}
		}
		return plan.receipts[id]
	}
	if paths, err := tx.ListGroupDocuments(reviewControlGroup, "exclusions/"); err != nil {
		return report, err
	} else {
		for _, p := range paths {
			name, ok := strings.CutSuffix(strings.TrimPrefix(p, "exclusions/"), ".json")
			if !ok {
				continue
			}
			var ex ReviewExclusion
			if ok, err := tx.readGroupJSON(reviewControlGroup, p, &ex); err != nil || !ok || ex.TaskID != name {
				continue
			}
			_, live := plans[ex.PlanID]
			if workflow.CompletionAllows(completionevidence.PruneCandidate{Owners: settled(name), Parent: live, ParentCandidate: plan.plans[ex.PlanID]}) {
				if workflow.Allows(memberdelivery.RetainWithdrawal{Grouped: ex.TaskGroup != "", Archived: ex.State == "archived"}) {
					receiptFor(name).Withdrawal = &ex
				}
				plan.exclusions[name] = true
			}
		}
	}
	if paths, err := tx.ListGroupDocuments(dispatchRegistry, ""); err != nil {
		return report, err
	} else {
		for _, p := range paths {
			if !strings.HasSuffix(p, ".json") || strings.Contains(p, "/") {
				continue
			}
			var v struct {
				TaskID string `json:"task_id"`
			}
			if ok, err := tx.readGroupJSON(dispatchRegistry, p, &v); err == nil && ok && settled(v.TaskID) {
				plan.dispatches[strings.TrimSuffix(p, ".json")] = true
			}
		}
	}
	if paths, err := tx.ListGroupDocuments(taskStartGroup, ""); err != nil {
		return report, err
	} else {
		seenTasks := map[string]bool{}
		for _, p := range paths {
			if taskID, _, ok := strings.Cut(p, "/"); ok && !seenTasks[taskID] {
				seenTasks[taskID] = true
				if settled(taskID) {
					plan.starts[taskID] = true
				}
			}
		}
	}
	groupIDs, err := tx.ListGroupIDs()
	if err != nil {
		return report, err
	}
	for _, g := range groupIDs {
		if !archivePruneGroupAllowed(g, true) {
			continue
		}
		var cp struct {
			Members map[string]json.RawMessage `json:"members"`
		}
		if ok, err := tx.readGroupJSON(g, "checkpoint.json", &cp); err == nil && ok {
			eligible := workflow.CompletionAllows(completionevidence.CheckpointEligible{Owners: allSettled(slices.Collect(maps.Keys(cp.Members))), Members: settledGroups[g]})
			if archivePruneGroupAllowed(g, eligible) {
				plan.groups[g] = true
			}
		}
	}

	delDoc := func(taskID, doc string) error {
		deleted, err := tx.DeleteDocument(taskID, doc)
		if deleted {
			report.Files++
		}
		return err
	}
	delGroupDoc := func(group, doc string) error {
		deleted, err := tx.DeleteGroupDocument(group, doc)
		if deleted {
			report.Files++
		}
		return err
	}
	delPrefix := func(taskID, group, prefix string) error {
		var n int
		var b int64
		var err error
		if taskID != "" {
			n, b, err = tx.DeleteDocumentsWithPrefix(taskID, prefix)
		} else {
			n, b, err = tx.DeleteGroupPrefix(group, prefix)
		}
		report.Files += n
		report.Bytes += b
		return err
	}
	var errOp error
	do := func(err error) bool {
		if err != nil {
			errOp = err
			return false
		}
		return true
	}

	for _, runID := range sortedMapKeys(plan.runs) {
		for _, taskID := range runs[runID].TaskIDs {
			receiptFor(taskID).Runs = append(receiptFor(taskID).Runs, runID)
			if !do(delPrefix(taskID, "", "reviews/"+runID+"/")) {
				return report, errOp
			}
		}
		if !do(delPrefix("", reviewControlGroup, "runs/"+runID+"/")) {
			return report, errOp
		}
		_, _ = tx.DeleteGroupDocument(pruneControlGroup, compactionReceiptName(runID))
		report.Runs = append(report.Runs, runID)
	}
	for _, batchID := range sortedMapKeys(plan.batches) {
		for _, taskID := range batches[batchID].TaskIDs {
			receiptFor(taskID).Batches = append(receiptFor(taskID).Batches, batchID)
			if !do(delPrefix(taskID, "", "reviews/batches/"+batchID+"/")) {
				return report, errOp
			}
		}
		for _, doc := range []string{reviewBatchName(batchID), closureName(batchID), "dispositions/" + batchID + ".json"} {
			if !do(delGroupDoc(reviewControlGroup, doc)) {
				return report, errOp
			}
		}
		report.Batches = append(report.Batches, batchID)
	}
	for _, planID := range sortedMapKeys(plan.plans) {
		for _, taskID := range plans[planID].TaskIDs {
			receiptFor(taskID).Plans = append(receiptFor(taskID).Plans, planID)
		}
		if !do(delGroupDoc(reviewControlGroup, planName(planID))) || !do(delPrefix("", reviewControlGroup, "plan-history/"+planID+"/")) {
			return report, errOp
		}
		report.Plans = append(report.Plans, planID)
	}
	for _, taskID := range sortedMapKeys(plan.taskPlans) {
		if !do(delDoc(taskID, "reviews/plan.json")) {
			return report, errOp
		}
		for _, doc := range []string{taskPlanName(taskID), "tracked-cycles/" + taskID + ".json", "recovery-reviews/" + taskID + ".json"} {
			if !do(delGroupDoc(reviewControlGroup, doc)) {
				return report, errOp
			}
		}
	}
	for _, taskID := range sortedMapKeys(plan.recoveries) {
		if !do(delGroupDoc(reviewControlGroup, "recovery-reviews/"+taskID+".json")) {
			return report, errOp
		}
	}
	for _, taskID := range sortedMapKeys(plan.exclusions) {
		if !do(delGroupDoc(reviewControlGroup, "exclusions/"+taskID+".json")) {
			return report, errOp
		}
	}
	for _, dispatchID := range sortedMapKeys(plan.dispatches) {
		if !do(delGroupDoc(dispatchRegistry, dispatchID+".json")) {
			return report, errOp
		}
		report.Dispatches = append(report.Dispatches, dispatchID)
	}
	for _, taskID := range sortedMapKeys(plan.starts) {
		if !do(delPrefix("", taskStartGroup, taskID+"/")) {
			return report, errOp
		}
		report.Tasks = append(report.Tasks, taskID)
	}
	for _, g := range sortedMapKeys(plan.groups) {
		if !do(delPrefix("", g, "")) {
			return report, errOp
		}
		report.Groups = append(report.Groups, g)
	}
	for _, taskID := range sortedMapKeys(plan.receipts) {
		rec := plan.receipts[taskID]
		var existing pruneReceipt
		if ok, err := tx.readGroupJSON(pruneControlGroup, "receipts/"+taskID+".json", &existing); err == nil && ok {
			rec.Runs, rec.Batches, rec.Plans = append(existing.Runs, rec.Runs...), append(existing.Batches, rec.Batches...), append(existing.Plans, rec.Plans...)
			if rec.Withdrawal == nil {
				rec.Withdrawal = existing.Withdrawal
			}
		}
		rec.Runs, rec.Batches, rec.Plans = uniqueSortedIDs(rec.Runs), uniqueSortedIDs(rec.Batches), uniqueSortedIDs(rec.Plans)
		if !do(tx.putGroupJSON(pruneControlGroup, "receipts/"+taskID+".json", rec)) {
			return report, errOp
		}
	}
	pendingPaths, err := tx.ListGroupDocuments(pruneControlGroup, "pending/")
	if err != nil {
		return report, err
	}
	for _, p := range pendingPaths {
		var intent pruneIntent
		if ok, err := tx.readGroupJSON(pruneControlGroup, p, &intent); err != nil || !ok || intent.TaskID == "" || !settled(intent.TaskID) {
			continue
		}
		if _, err := tx.DeleteGroupDocument(pruneControlGroup, p); err != nil {
			return report, err
		}
		report.Tasks = append(report.Tasks, intent.TaskID)
	}
	report.Tasks = uniqueSortedIDs(report.Tasks)
	return report, nil
}

func (tx *Tx) RecoverArchivedWithdrawals() error {
	paths, err := tx.ListGroupDocuments(reviewControlGroup, "exclusions/")
	if err != nil || len(paths) == 0 {
		return err
	}
	for _, p := range paths {
		id, ok := strings.CutSuffix(strings.TrimPrefix(p, "exclusions/"), ".json")
		if !ok || !taskIDRe.MatchString(id) {
			continue
		}
		var receipt pruneReceipt
		if found, err := tx.readGroupJSON(pruneControlGroup, pruneReceiptName(id), &receipt); err != nil || !found || receipt.Withdrawal != nil || len(receipt.Plans) != 1 {
			continue
		}
		var ex ReviewExclusion
		if found, err := tx.readGroupJSON(reviewControlGroup, p, &ex); err != nil || !found || ex.Schema != 1 || ex.TaskID != id || ex.PlanID != receipt.Plans[0] {
			continue
		}
		if !workflow.Allows(memberdelivery.LegacyWithdrawal{Present: true, Receipt: true, SameOriginal: true}) ||
			!workflow.Allows(memberdelivery.RetainWithdrawal{Grouped: ex.TaskGroup != "", Archived: ex.State == "archived"}) {
			continue
		}
		s, err := tx.Snapshot(id)
		if err != nil || s.Entry.State != "archived" {
			continue
		}
		row, foundRow, err := tx.GetTaskRow(id)
		if err != nil || !foundRow || ex.ExclusionID == "" || ex.ExclusionID != row.OperationID {
			continue
		}
		if !archiveDecisionMatches(s.Text, ex) || !exclusionMatchesCard(s, ReviewPlan{PlanID: ex.PlanID}, ex) {
			continue
		}
		receipt.Schema, receipt.TaskID, receipt.Withdrawal = 1, id, &ex
		if !receiptBindsWithdrawal(receipt, row.OperationID) {
			continue
		}
		if err := tx.putGroupJSON(pruneControlGroup, pruneReceiptName(id), receipt); err != nil {
			return err
		}
		if _, err := tx.DeleteGroupDocument(reviewControlGroup, p); err != nil {
			return err
		}
	}
	return nil
}

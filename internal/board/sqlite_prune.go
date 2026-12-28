package board

import (
	"bytes"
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

type pendingPruneEntry struct {
	path   string
	taskID string
}

type prunePlan struct {
	runs, batches, plans, taskPlans, recoveries, exclusions, starts, dispatches, groups map[string]bool
	readRuns                                                                            map[string]bool
	runPrev                                                                             map[string]string
	receipts                                                                            map[string]*pruneReceipt
	pending                                                                             []pendingPruneEntry
	runRecords                                                                          map[string]ReviewRun
	batchRecords                                                                        map[string]ReviewBatch
	planRecords                                                                         map[string]ReviewPlan
}

func (p *prunePlan) empty() bool {
	return len(p.runs) == 0 && len(p.batches) == 0 && len(p.plans) == 0 &&
		len(p.taskPlans) == 0 && len(p.recoveries) == 0 && len(p.exclusions) == 0 &&
		len(p.starts) == 0 && len(p.dispatches) == 0 && len(p.groups) == 0 &&
		len(p.pending) == 0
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

func rawMayContainAnyID(raw []byte, needles [][]byte) bool {
	if bytes.Contains(raw, []byte(`\u`)) {
		return true
	}
	for _, needle := range needles {
		if bytes.Contains(raw, needle) {
			return true
		}
	}
	return false
}

func decodeGroupJSONByID[T any](docs []StoredGroupDocument, prefix, suffix string, noNestedSlash bool, idOf func(T) string) map[string]T {
	out := make(map[string]T, len(docs))
	for _, doc := range docs {
		if !strings.HasSuffix(doc.Path, suffix) {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(doc.Path, prefix), suffix)
		if noNestedSlash && strings.Contains(name, "/") {
			continue
		}
		var v T
		if json.Unmarshal(doc.Content, &v) == nil && idOf(v) == name {
			out[name] = v
		}
	}
	return out
}

type pruneTaskRow struct {
	taskID    string
	state     string
	taskGroup string
}

func scanPruneTaskRow(s rowScanner) (pruneTaskRow, error) {
	var out pruneTaskRow
	err := s.Scan(&out.taskID, &out.state, &out.taskGroup)
	return out, err
}

func (r *ReadTx) NeedsArchivePrune() (bool, error) {
	plan, err := r.buildArchivePrunePlan()
	if err != nil || plan == nil {
		return false, err
	}
	return !plan.empty(), nil
}

func (r *ReadTx) buildArchivePrunePlan() (*prunePlan, error) {
	var hasArchived int
	if err := r.q.QueryRowContext(r.ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE state = 'archived')`).Scan(&hasArchived); err != nil {
		return nil, err
	}
	if hasArchived == 0 {
		return nil, nil
	}
	rows, err := queryRows(r, scanPruneTaskRow, `SELECT task_id, state, task_group FROM tasks`)
	if err != nil {
		return nil, err
	}
	taskState := make(map[string]string, len(rows))
	groupOf := map[string]string{}
	groupMembers := map[string][]string{}
	var archivedIDs []string
	for _, row := range rows {
		id := row.taskID
		taskState[id] = row.state
		if row.state == "archived" {
			archivedIDs = append(archivedIDs, id)
		}
		if row.taskGroup != "" {
			groupOf[id] = row.taskGroup
			groupMembers[row.taskGroup] = append(groupMembers[row.taskGroup], id)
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
	candidateArchived := false
	for _, id := range archivedIDs {
		if !taskIDRe.MatchString(id) {
			continue
		}
		g := groupOf[id]
		if workflow.CompletionAllows(completionevidence.SettledCard{Archive: true, Readable: true, Grouped: g != "", Settled: settledGroups[g]}) {
			candidateArchived = true
			break
		}
	}
	if !candidateArchived {
		return nil, nil
	}
	held, err := r.RetainedHandoffTasks()
	if err != nil {
		return nil, err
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

	settledIDs := make([]string, 0, len(archivedIDs))
	needles := make([][]byte, 0, len(archivedIDs))
	for _, id := range archivedIDs {
		if settled(id) {
			settledIDs = append(settledIDs, id)
			needles = append(needles, []byte(id))
		}
	}
	if len(settledIDs) == 0 {
		return nil, nil
	}
	slices.Sort(settledIDs)

	plan := &prunePlan{
		runs: map[string]bool{}, batches: map[string]bool{}, plans: map[string]bool{}, taskPlans: map[string]bool{},
		recoveries: map[string]bool{}, exclusions: map[string]bool{}, starts: map[string]bool{}, dispatches: map[string]bool{},
		groups: map[string]bool{}, receipts: map[string]*pruneReceipt{},
	}

	type settledTaskPlanDoc struct {
		taskID string
		raw    []byte
	}
	type settledExclusionDoc struct {
		taskID string
		ex     ReviewExclusion
	}
	pointed := make(map[string]bool, len(settledIDs))
	var settledTaskPlans []settledTaskPlanDoc
	var settledExclusions []settledExclusionDoc
	for _, id := range settledIDs {
		if raw, ok, err := r.ReadGroupDocument(reviewControlGroup, "task-plans/"+id+".json"); err != nil {
			return nil, err
		} else if ok {
			pointed[id] = true
			settledTaskPlans = append(settledTaskPlans, settledTaskPlanDoc{taskID: id, raw: raw})
		}
		if raw, ok, err := r.ReadGroupDocument(reviewControlGroup, "exclusions/"+id+".json"); err != nil {
			return nil, err
		} else if ok {
			var ex ReviewExclusion
			if json.Unmarshal(raw, &ex) == nil && ex.TaskID == id {
				settledExclusions = append(settledExclusions, settledExclusionDoc{taskID: id, ex: ex})
			}
		}
	}

	planDocs, err := r.ListGroupDocumentContents(reviewControlGroup, "plans/", ".json")
	if err != nil {
		return nil, err
	}
	batchDocs, err := r.ListGroupDocumentContents(reviewControlGroup, "batches/", ".json")
	if err != nil {
		return nil, err
	}
	runDocs, err := r.ListGroupDocumentContents(reviewControlGroup, "runs/", "/run.json")
	if err != nil {
		return nil, err
	}

	needReviewDecode := len(settledTaskPlans) > 0 || len(settledExclusions) > 0
	if !needReviewDecode {
		for _, docs := range [][]StoredGroupDocument{planDocs, batchDocs, runDocs} {
			for _, doc := range docs {
				if rawMayContainAnyID(doc.Content, needles) {
					needReviewDecode = true
					break
				}
			}
			if needReviewDecode {
				break
			}
		}
	}

	var plans map[string]ReviewPlan
	var batches map[string]ReviewBatch
	var runs map[string]ReviewRun
	if needReviewDecode {
		plans = decodeGroupJSONByID(planDocs, "plans/", ".json", false, func(v ReviewPlan) string { return v.PlanID })
		batches = decodeGroupJSONByID(batchDocs, "batches/", ".json", false, func(v ReviewBatch) string { return v.BatchID })
		runs = decodeGroupJSONByID(runDocs, "runs/", "/run.json", true, func(v ReviewRun) string { return v.RunID })
		for id, p := range plans {
			plan.plans[id] = allSettled(p.TaskIDs)
		}
		for id, b := range batches {
			_, hasPlan := plans[b.PlanID]
			plan.batches[id] = workflow.CompletionAllows(completionevidence.PruneCandidate{Owners: allSettled(b.TaskIDs), Parent: hasPlan, ParentCandidate: plan.plans[b.PlanID]})
		}
		for id, runRec := range runs {
			_, hasBatch := batches[runRec.BatchID]
			plan.runs[id] = workflow.CompletionAllows(completionevidence.PruneCandidate{Owners: allSettled(runRec.TaskIDs), Parent: hasBatch, ParentCandidate: plan.batches[runRec.BatchID]})
		}
		retainReviewDependencies(plan, runs, batches, plans)
		dropFalse(plan.runs)
		dropFalse(plan.batches)
		dropFalse(plan.plans)
		plan.planRecords = plans
		plan.batchRecords = batches
		plan.runRecords = runs
	}

	receiptFor := func(id string) *pruneReceipt {
		if plan.receipts[id] == nil {
			plan.receipts[id] = &pruneReceipt{Schema: 1, TaskID: id}
		}
		return plan.receipts[id]
	}

	for _, item := range settledTaskPlans {
		var ptr struct {
			PlanID string `json:"plan_id"`
		}
		if json.Unmarshal(item.raw, &ptr) == nil {
			_, live := plans[ptr.PlanID]
			if workflow.CompletionAllows(completionevidence.PruneCandidate{Owners: true, Parent: live, ParentCandidate: plan.plans[ptr.PlanID]}) {
				plan.taskPlans[item.taskID] = true
			}
		}
	}
	for _, id := range settledIDs {
		if pointed[id] {
			continue
		}
		if _, ok, err := r.ReadGroupDocument(reviewControlGroup, "recovery-reviews/"+id+".json"); err != nil {
			return nil, err
		} else if ok && workflow.CompletionAllows(completionevidence.OrphanRecovery{Pointed: false, Settled: true}) {
			plan.recoveries[id] = true
		}
	}
	for _, item := range settledExclusions {
		ex := item.ex
		_, live := plans[ex.PlanID]
		if workflow.CompletionAllows(completionevidence.PruneCandidate{Owners: true, Parent: live, ParentCandidate: plan.plans[ex.PlanID]}) {
			if workflow.Allows(memberdelivery.RetainWithdrawal{Grouped: ex.TaskGroup != "", Archived: ex.State == "archived"}) {
				receiptFor(item.taskID).Withdrawal = &ex
			}
			plan.exclusions[item.taskID] = true
		}
	}

	if dispDocs, err := r.ListGroupDocumentContents(dispatchRegistry, "", ".json"); err != nil {
		return nil, err
	} else {
		for _, doc := range dispDocs {
			if strings.Contains(doc.Path, "/") || !rawMayContainAnyID(doc.Content, needles) {
				continue
			}
			var v struct {
				TaskID string `json:"task_id"`
			}
			if json.Unmarshal(doc.Content, &v) == nil && settled(v.TaskID) {
				plan.dispatches[strings.TrimSuffix(doc.Path, ".json")] = true
			}
		}
	}
	for _, id := range settledIDs {
		if ok, err := r.HasGroupDocumentPrefix(taskStartGroup, id+"/"); err != nil {
			return nil, err
		} else if ok {
			plan.starts[id] = true
		}
	}
	for g, isSettled := range settledGroups {
		if !isSettled || !archivePruneGroupAllowed(g, true) {
			continue
		}
		var cp struct {
			Members map[string]json.RawMessage `json:"members"`
		}
		if ok, err := r.readGroupJSON(g, "checkpoint.json", &cp); err == nil && ok {
			eligible := workflow.CompletionAllows(completionevidence.CheckpointEligible{Owners: allSettled(slices.Collect(maps.Keys(cp.Members))), Members: true})
			if archivePruneGroupAllowed(g, eligible) {
				plan.groups[g] = true
			}
		}
	}
	if pendingDocs, err := r.ListGroupDocumentContents(pruneControlGroup, "pending/", ""); err != nil {
		return nil, err
	} else {
		for _, doc := range pendingDocs {
			var intent pruneIntent
			if json.Unmarshal(doc.Content, &intent) != nil || intent.TaskID == "" || !settled(intent.TaskID) {
				continue
			}
			plan.pending = append(plan.pending, pendingPruneEntry{path: doc.Path, taskID: intent.TaskID})
		}
	}
	return plan, nil
}

func (tx *Tx) PruneArchived() (PruneReport, error) {
	var report PruneReport
	plan, err := tx.buildArchivePrunePlan()
	if err != nil || plan == nil || plan.empty() {
		return report, err
	}
	runs, batches, plans := plan.runRecords, plan.batchRecords, plan.planRecords
	receiptFor := func(id string) *pruneReceipt {
		if plan.receipts[id] == nil {
			plan.receipts[id] = &pruneReceipt{Schema: 1, TaskID: id}
		}
		return plan.receipts[id]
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
	for _, item := range plan.pending {
		if _, err := tx.DeleteGroupDocument(pruneControlGroup, item.path); err != nil {
			return report, err
		}
		report.Tasks = append(report.Tasks, item.taskID)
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

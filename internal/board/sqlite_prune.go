package board

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/workflow"
)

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
		settledGroups[g] = workflow.CompletionAllows(completionevidence.SettledGroup{
			Readable: true,
			Nonempty: len(members) != 0,
			AllEnded: allEnded,
		})
	}
	settled := func(id string) bool {
		if !taskIDRe.MatchString(id) {
			return false
		}
		g := groupOf[id]
		return workflow.CompletionAllows(completionevidence.SettledCard{
			Archive:  taskState[id] == "archived",
			Readable: true,
			Grouped:  g != "",
			Settled:  settledGroups[g],
		})
	}
	allSettled := func(ids []string) bool {
		return workflow.CompletionAllows(completionevidence.AllOwners{
			Nonempty: len(ids) != 0,
			Settled:  !slices.ContainsFunc(ids, func(id string) bool { return !settled(id) }),
		})
	}

	plans := map[string]ReviewPlan{}
	if paths, err := tx.ListGroupDocuments(reviewControlGroup, "plans/"); err != nil {
		return report, err
	} else {
		for _, p := range paths {
			if !strings.HasSuffix(p, ".json") {
				continue
			}
			name := strings.TrimSuffix(strings.TrimPrefix(p, "plans/"), ".json")
			var v ReviewPlan
			if ok, err := tx.readGroupJSON(reviewControlGroup, p, &v); err == nil && ok && v.PlanID == name {
				plans[name] = v
			}
		}
	}
	batches := map[string]ReviewBatch{}
	if paths, err := tx.ListGroupDocuments(reviewControlGroup, "batches/"); err != nil {
		return report, err
	} else {
		for _, p := range paths {
			if !strings.HasSuffix(p, ".json") {
				continue
			}
			name := strings.TrimSuffix(strings.TrimPrefix(p, "batches/"), ".json")
			var v ReviewBatch
			if ok, err := tx.readGroupJSON(reviewControlGroup, p, &v); err == nil && ok && v.BatchID == name {
				batches[name] = v
			}
		}
	}
	runs := map[string]ReviewRun{}
	if paths, err := tx.ListGroupDocuments(reviewControlGroup, "runs/"); err != nil {
		return report, err
	} else {
		for _, p := range paths {
			if !strings.HasSuffix(p, "/run.json") {
				continue
			}
			name := strings.TrimSuffix(strings.TrimPrefix(p, "runs/"), "/run.json")
			if strings.Contains(name, "/") {
				continue
			}
			var v ReviewRun
			if ok, err := tx.readGroupJSON(reviewControlGroup, p, &v); err == nil && ok && v.RunID == name {
				runs[name] = v
			}
		}
	}

	plan := &prunePlan{
		runs:       map[string]bool{},
		batches:    map[string]bool{},
		plans:      map[string]bool{},
		taskPlans:  map[string]bool{},
		recoveries: map[string]bool{},
		exclusions: map[string]bool{},
		starts:     map[string]bool{},
		dispatches: map[string]bool{},
		groups:     map[string]bool{},
		receipts:   map[string]*pruneReceipt{},
	}
	for id, p := range plans {
		plan.plans[id] = allSettled(p.TaskIDs)
	}
	for id, b := range batches {
		_, hasPlan := plans[b.PlanID]
		plan.batches[id] = workflow.CompletionAllows(completionevidence.PruneCandidate{
			Held:            false,
			Owners:          allSettled(b.TaskIDs),
			Parent:          hasPlan,
			ParentCandidate: plan.plans[b.PlanID],
		})
	}
	for id, r := range runs {
		_, hasBatch := batches[r.BatchID]
		plan.runs[id] = workflow.CompletionAllows(completionevidence.PruneCandidate{
			Held:            false,
			Owners:          allSettled(r.TaskIDs),
			Parent:          hasBatch,
			ParentCandidate: plan.batches[r.BatchID],
		})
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
			if ok, err := tx.readGroupJSON(reviewControlGroup, p, &ptr); err != nil || !ok {
				continue
			}
			_, live := plans[ptr.PlanID]
			if workflow.CompletionAllows(completionevidence.PruneCandidate{
				Held:            false,
				Owners:          settled(name),
				Parent:          live,
				ParentCandidate: plan.plans[ptr.PlanID],
			}) {
				plan.taskPlans[name] = true
			}
		}
	}
	if paths, err := tx.ListGroupDocuments(reviewControlGroup, "recovery-reviews/"); err != nil {
		return report, err
	} else {
		for _, p := range paths {
			if !strings.HasSuffix(p, ".json") {
				continue
			}
			name := strings.TrimSuffix(strings.TrimPrefix(p, "recovery-reviews/"), ".json")
			if workflow.CompletionAllows(completionevidence.OrphanRecovery{Pointed: pointed[name], Settled: settled(name)}) {
				plan.recoveries[name] = true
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
			if !strings.HasSuffix(p, ".json") {
				continue
			}
			name := strings.TrimSuffix(strings.TrimPrefix(p, "exclusions/"), ".json")
			var ex ReviewExclusion
			if ok, err := tx.readGroupJSON(reviewControlGroup, p, &ex); err != nil || !ok || ex.TaskID != name {
				continue
			}
			_, live := plans[ex.PlanID]
			if workflow.CompletionAllows(completionevidence.PruneCandidate{
				Held:            false,
				Owners:          settled(name),
				Parent:          live,
				ParentCandidate: plan.plans[ex.PlanID],
			}) {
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
			if ok, err := tx.readGroupJSON(dispatchRegistry, p, &v); err != nil || !ok {
				continue
			}
			if settled(v.TaskID) {
				plan.dispatches[strings.TrimSuffix(p, ".json")] = true
			}
		}
	}

	if paths, err := tx.ListGroupDocuments(taskStartGroup, ""); err != nil {
		return report, err
	} else {
		seenTasks := map[string]bool{}
		for _, p := range paths {
			taskID, _, ok := strings.Cut(p, "/")
			if !ok || seenTasks[taskID] {
				continue
			}
			seenTasks[taskID] = true
			if settled(taskID) {
				plan.starts[taskID] = true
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
		ok, err := tx.readGroupJSON(g, "checkpoint.json", &cp)
		if err != nil || !ok {
			continue
		}
		eligible := workflow.CompletionAllows(completionevidence.CheckpointEligible{
			Owners:  allSettled(slices.Collect(maps.Keys(cp.Members))),
			Members: settledGroups[g],
		})
		if archivePruneGroupAllowed(g, eligible) {
			plan.groups[g] = true
		}
	}

	for _, runID := range sortedMapKeys(plan.runs) {
		r := runs[runID]
		for _, taskID := range r.TaskIDs {
			receiptFor(taskID).Runs = append(receiptFor(taskID).Runs, runID)
			n, b, err := tx.DeleteDocumentsWithPrefix(taskID, "reviews/"+runID+"/")
			if err != nil {
				return report, err
			}
			report.Files += n
			report.Bytes += b
		}
		n, b, err := tx.DeleteGroupPrefix(reviewControlGroup, "runs/"+runID+"/")
		if err != nil {
			return report, err
		}
		report.Files += n
		report.Bytes += b
		_, _ = tx.DeleteGroupDocument(pruneControlGroup, compactionReceiptName(runID))
	}

	for _, batchID := range sortedMapKeys(plan.batches) {
		bRec := batches[batchID]
		for _, taskID := range bRec.TaskIDs {
			receiptFor(taskID).Batches = append(receiptFor(taskID).Batches, batchID)
			n, b, err := tx.DeleteDocumentsWithPrefix(taskID, "reviews/batches/"+batchID+"/")
			if err != nil {
				return report, err
			}
			report.Files += n
			report.Bytes += b
		}
		for _, doc := range []string{reviewBatchName(batchID), closureName(batchID), "dispositions/" + batchID + ".json"} {
			if deleted, err := tx.DeleteGroupDocument(reviewControlGroup, doc); err != nil {
				return report, err
			} else if deleted {
				report.Files++
			}
		}
	}

	for _, planID := range sortedMapKeys(plan.plans) {
		pRec := plans[planID]
		for _, taskID := range pRec.TaskIDs {
			receiptFor(taskID).Plans = append(receiptFor(taskID).Plans, planID)
		}
		if deleted, err := tx.DeleteGroupDocument(reviewControlGroup, planName(planID)); err != nil {
			return report, err
		} else if deleted {
			report.Files++
		}
		n, b, err := tx.DeleteGroupPrefix(reviewControlGroup, "plan-history/"+planID+"/")
		if err != nil {
			return report, err
		}
		report.Files += n
		report.Bytes += b
	}

	for _, taskID := range sortedMapKeys(plan.taskPlans) {
		if deleted, err := tx.DeleteDocument(taskID, "reviews/plan.json"); err != nil {
			return report, err
		} else if deleted {
			report.Files++
		}
		for _, doc := range []string{taskPlanName(taskID), "tracked-cycles/" + taskID + ".json", "recovery-reviews/" + taskID + ".json"} {
			if deleted, err := tx.DeleteGroupDocument(reviewControlGroup, doc); err != nil {
				return report, err
			} else if deleted {
				report.Files++
			}
		}
	}

	for _, taskID := range sortedMapKeys(plan.recoveries) {
		if deleted, err := tx.DeleteGroupDocument(reviewControlGroup, "recovery-reviews/"+taskID+".json"); err != nil {
			return report, err
		} else if deleted {
			report.Files++
		}
	}

	for _, taskID := range sortedMapKeys(plan.exclusions) {
		if deleted, err := tx.DeleteGroupDocument(reviewControlGroup, "exclusions/"+taskID+".json"); err != nil {
			return report, err
		} else if deleted {
			report.Files++
		}
	}

	for _, dispatchID := range sortedMapKeys(plan.dispatches) {
		if deleted, err := tx.DeleteGroupDocument(dispatchRegistry, dispatchID+".json"); err != nil {
			return report, err
		} else if deleted {
			report.Files++
		}
	}

	for _, taskID := range sortedMapKeys(plan.starts) {
		n, b, err := tx.DeleteGroupPrefix(taskStartGroup, taskID+"/")
		if err != nil {
			return report, err
		}
		report.Files += n
		report.Bytes += b
	}

	for _, g := range sortedMapKeys(plan.groups) {
		n, b, err := tx.DeleteGroupPrefix(g, "")
		if err != nil {
			return report, err
		}
		report.Files += n
		report.Bytes += b
	}

	for _, taskID := range sortedMapKeys(plan.receipts) {
		rec := plan.receipts[taskID]
		slices.Sort(rec.Runs)
		slices.Sort(rec.Batches)
		slices.Sort(rec.Plans)
		if err := tx.putGroupJSON(pruneControlGroup, "receipts/"+taskID+".json", rec); err != nil {
			return report, err
		}
	}

	pendingPaths, err := tx.ListGroupDocuments(pruneControlGroup, "pending/")
	if err != nil {
		return report, err
	}
	for _, p := range pendingPaths {
		var intent pruneIntent
		ok, err := tx.readGroupJSON(pruneControlGroup, p, &intent)
		if err != nil || !ok || intent.TaskID == "" {
			continue
		}
		if !settled(intent.TaskID) {
			continue
		}
		if _, err := tx.DeleteGroupDocument(pruneControlGroup, p); err != nil {
			return report, err
		}
		report.Tasks = append(report.Tasks, intent.TaskID)
	}
	slices.Sort(report.Tasks)
	return report, nil
}

func (tx *Tx) RecoverArchivedWithdrawals() error {
	paths, err := tx.ListGroupDocuments(reviewControlGroup, "exclusions/")
	if err != nil || len(paths) == 0 {
		return err
	}
	for _, p := range paths {
		if !strings.HasSuffix(p, ".json") {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(p, "exclusions/"), ".json")
		if !taskIDRe.MatchString(id) {
			continue
		}
		var receipt pruneReceipt
		foundReceipt, err := tx.readGroupJSON(pruneControlGroup, pruneReceiptName(id), &receipt)
		if err != nil || !foundReceipt || receipt.Withdrawal != nil || len(receipt.Plans) != 1 {
			continue
		}
		var ex ReviewExclusion
		foundEx, err := tx.readGroupJSON(reviewControlGroup, p, &ex)
		if err != nil || !foundEx || ex.Schema != 1 || ex.TaskID != id || ex.PlanID != receipt.Plans[0] {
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

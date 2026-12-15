package board

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

func (r *ReadTx) ReadReviewPlan(planID string) (ReviewPlan, error) {
	if !ValidReviewID(planID) {
		return ReviewPlan{}, reviewError("plan_id")
	}
	var p ReviewPlan
	found, err := r.readGroupJSON(reviewControlGroup, planName(planID), &p)
	if err != nil {
		return ReviewPlan{}, err
	}
	if !found {
		return ReviewPlan{}, reviewError("missing plan: " + planID)
	}
	return p, nil
}

func (r *ReadTx) readTaskPlanTx(taskID string) (ReviewPlan, bool, error) {
	var ptr struct {
		PlanID string `json:"plan_id"`
	}
	found, err := r.readGroupJSON(reviewControlGroup, taskPlanName(taskID), &ptr)
	if err != nil || !found || ptr.PlanID == "" {
		return ReviewPlan{}, false, err
	}
	p, err := r.ReadReviewPlan(ptr.PlanID)
	if err != nil {
		return ReviewPlan{}, true, err
	}
	return p, true, nil
}

func (r *ReadTx) LookupReviewBatch(batchID string) (ReviewBatch, bool, error) {
	if !ValidReviewID(batchID) {
		return ReviewBatch{}, false, reviewError("batch_id")
	}
	var b ReviewBatch
	found, err := r.readGroupJSON(reviewControlGroup, reviewBatchName(batchID), &b)
	return b, found, err
}

func (r *ReadTx) ReadReviewBatch(batchID string) (ReviewBatch, error) {
	b, found, err := r.LookupReviewBatch(batchID)
	if err != nil {
		return ReviewBatch{}, err
	}
	if !found {
		return ReviewBatch{}, reviewError("missing batch: " + batchID)
	}
	return b, nil
}

func (r *ReadTx) LookupReviewRun(runID string) (ReviewRun, bool, error) {
	if !ValidReviewID(runID) {
		return ReviewRun{}, false, reviewError("run_id")
	}
	var run ReviewRun
	found, err := r.readGroupJSON(reviewControlGroup, reviewRunName(runID), &run)
	return run, found, err
}

func (r *ReadTx) ReadReviewRun(runID string) (ReviewRun, error) {
	run, found, err := r.LookupReviewRun(runID)
	if err != nil {
		return ReviewRun{}, err
	}
	if !found {
		return ReviewRun{}, reviewError("missing run: " + runID)
	}
	return run, nil
}

func (r *ReadTx) ReadReviewInput(runID, name string) ([]byte, error) {
	if !ValidReviewID(runID) {
		return nil, reviewError("run_id")
	}
	data, found, err := r.ReadGroupDocument(reviewControlGroup, "runs/"+runID+"/inputs/"+name)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, reviewError("review input missing: " + name)
	}
	return data, nil
}

func (r *ReadTx) ReadReviewOriginal(runID, name string) ([]byte, error) {
	if !ValidReviewID(runID) {
		return nil, reviewError("run_id")
	}
	data, found, err := r.ReadGroupDocument(reviewControlGroup, "runs/"+runID+"/originals/"+name)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, reviewError("review original missing: " + name)
	}
	return data, nil
}

func (r *ReadTx) ReviewRunCompacted(runID string) (bool, error) {
	if !ValidReviewID(runID) {
		return false, reviewError("run_id")
	}
	run, found, err := r.LookupReviewRun(runID)
	if err != nil || !found {
		return false, err
	}
	_, ok, err := r.readCompactionReceiptTx(runID, run.TaskIDs)
	if err != nil {
		return false, err
	}
	return ok, nil
}

func (r *ReadTx) readCompactionReceiptTx(runID string, taskIDs []string) (compactionReceipt, bool, error) {
	var rec compactionReceipt
	found, err := r.readGroupJSON(pruneControlGroup, compactionReceiptName(runID), &rec)
	if err != nil || !found {
		return compactionReceipt{}, found, err
	}
	ids := slices.Clone(taskIDs)
	slices.Sort(ids)
	filesValid := true
	for _, f := range rec.Files {
		if !validCompactedFile(f) {
			filesValid = false
			break
		}
	}
	if !compactionValidateReceipt(rec.Schema == 1, rec.RunID == runID, slices.IsSorted(rec.TaskIDs) && len(rec.TaskIDs) > 0, slices.Equal(ids, rec.TaskIDs), filesValid) {
		return rec, true, invalidCompactionReceipt(runID)
	}
	return rec, true, nil
}

func (r *ReadTx) batchRunsTx(b ReviewBatch) ([]ReviewRun, error) {
	paths, err := r.ListGroupDocuments(reviewControlGroup, "runs/")
	if err != nil {
		return nil, err
	}
	var out []ReviewRun
	for _, p := range paths {
		if !strings.HasSuffix(p, "/run.json") {
			continue
		}
		var run ReviewRun
		found, err := r.readGroupJSON(reviewControlGroup, p, &run)
		if err != nil {
			return nil, err
		}
		if found && run.BatchID == b.BatchID {
			out = append(out, run)
		}
	}
	slices.SortFunc(out, func(a, b ReviewRun) int {
		return strings.Compare(a.RunID, b.RunID)
	})
	return out, nil
}

func (r *ReadTx) ReviewProgress(taskID string) (ReviewProgress, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return ReviewProgress{}, err
	}
	s, err := r.Snapshot(id)
	if err != nil {
		return ReviewProgress{}, err
	}
	plan, found, err := r.readTaskPlanTx(id)
	if err != nil {
		return ReviewProgress{}, err
	}
	if !found {
		return ReviewProgress{TaskID: id, Status: "no-plan"}, nil
	}
	prog := ReviewProgress{
		TaskID:      id,
		PlanID:      plan.PlanID,
		PlanMembers: slices.Clone(plan.TaskIDs),
		PlanSealed:  plan.Sealed,
	}
	var pending []string
	for _, pb := range plan.Batches {
		if !slices.Contains(pb.TaskIDs, id) {
			continue
		}
		prog.BatchID = pb.BatchID
		prog.BatchTarget = pb.TargetCommit
		prog.PlanTarget = pb.TargetCommit
		_, closed, err := r.ReadGroupDocument(reviewControlGroup, closureName(pb.BatchID))
		if err != nil {
			return ReviewProgress{}, err
		}
		if !closed {
			pending = append(pending, pb.BatchID)
		}
	}
	prog.Pending = pending
	if plan.Cycles[id] != "" && plan.Cycles[id] != planCycle(s) {
		prog.RebindCycles = map[string]string{id: planCycle(s)}
	}
	if len(pending) == 0 && plan.Sealed && len(prog.RebindCycles) == 0 {
		prog.Status = "complete"
	} else {
		prog.Status = "pending"
	}
	return prog, nil
}

func (tx *Tx) CreateReviewPlan(p ReviewPlan, attest BatchAttestations) (ReviewPlan, error) {
	p.Batches = slices.Clone(p.Batches)
	p.PolicyRevision = 0
	if p.Schema != 1 || !ValidReviewID(p.PlanID) || strings.TrimSpace(p.Author) == "" || strings.TrimSpace(p.Basis) == "" || p.CWD == "" || len(p.Batches) == 0 {
		return ReviewPlan{}, reviewError("review plan identity/provenance")
	}
	ids, err := normalizedReviewTasks(p.TaskIDs)
	if err != nil {
		return ReviewPlan{}, err
	}
	p.TaskIDs = ids
	if _, exists, err := tx.ReadGroupDocument(reviewControlGroup, planName(p.PlanID)); err != nil {
		return ReviewPlan{}, err
	} else if exists {
		return ReviewPlan{}, reviewError("review plan already exists: " + p.PlanID)
	}
	p.Cycles = map[string]string{}
	for _, id := range ids {
		s, err := tx.Snapshot(id)
		if err != nil {
			return ReviewPlan{}, err
		}
		if err := requireNotArchived(s); err != nil {
			return ReviewPlan{}, err
		}
		p.Cycles[id] = planCycle(s)
		if p.ReportLanguage == "" {
			p.ReportLanguage = MetadataFrom(s.Text, FieldLanguage)
		}
	}
	p.Revision = 1
	if p.RecordedAt == "" {
		p.RecordedAt = tx.now.UTC().Format(time.RFC3339)
	}
	for i := range p.Batches {
		pb := &p.Batches[i]
		if !ValidReviewID(pb.BatchID) {
			return ReviewPlan{}, reviewError("batch_id")
		}
		if err := validateRequirements(pb.Requirements); err != nil {
			return ReviewPlan{}, err
		}
		bTasks, err := normalizedReviewTasks(pb.TaskIDs)
		if err != nil {
			return ReviewPlan{}, err
		}
		pb.TaskIDs = bTasks
		batch := ReviewBatch{
			Schema:          1,
			PlanID:          p.PlanID,
			PreviousBatchID: pb.PreviousBatchID,
			BatchID:         pb.BatchID,
			TaskIDs:         bTasks,
			Base:            pb.Base,
			TargetCommit:    pb.TargetCommit,
			ReportLanguage:  p.ReportLanguage,
			Requirements:    pb.Requirements,
			Advances:        []ReviewAdvance{},
			Revision:        1,
			DeliveryStats:   pb.DeliveryStats,
		}
		attest.attest(&batch)
		pb.DeliveryStats = nil
		if err := tx.putGroupJSON(reviewControlGroup, reviewBatchName(batch.BatchID), batch); err != nil {
			return ReviewPlan{}, err
		}
	}
	if err := tx.putGroupJSON(reviewControlGroup, planName(p.PlanID), p); err != nil {
		return ReviewPlan{}, err
	}
	ptr := map[string]string{"plan_id": p.PlanID}
	for _, id := range ids {
		if err := tx.putGroupJSON(reviewControlGroup, taskPlanName(id), ptr); err != nil {
			return ReviewPlan{}, err
		}
		if err := tx.PutDocumentNoBump(id, "reviews/plans/"+p.PlanID+".json", []byte(reviewJSON(p))); err != nil {
			return ReviewPlan{}, err
		}
	}
	return p, nil
}

func (tx *Tx) ExtendReviewPlan(x ReviewPlanExtension, attest BatchAttestations) (ReviewPlan, error) {
	if !ValidReviewID(x.PlanID) || strings.TrimSpace(x.Author) == "" || strings.TrimSpace(x.Basis) == "" {
		return ReviewPlan{}, reviewError("plan extension provenance")
	}
	p, err := tx.ReadReviewPlan(x.PlanID)
	if err != nil {
		return ReviewPlan{}, err
	}
	if p.Revision != x.ExpectedRevision {
		return ReviewPlan{}, reviewError("review plan revision conflict")
	}
	if p.Sealed && x.Batch == nil && len(x.RebindCycles) == 0 && len(x.SyncTargets) == 0 && len(x.RetargetBatches) == 0 {
		return ReviewPlan{}, reviewError("review plan is sealed")
	}
	for id, cycle := range x.RebindCycles {
		p.Cycles[id] = cycle
	}
	for _, id := range x.AddMembers {
		normID, err := NormalizeTaskID(id)
		if err != nil {
			return ReviewPlan{}, err
		}
		if !slices.Contains(p.TaskIDs, normID) {
			s, err := tx.Snapshot(normID)
			if err != nil {
				return ReviewPlan{}, err
			}
			p.TaskIDs = append(p.TaskIDs, normID)
			p.Cycles[normID] = planCycle(s)
			if err := tx.putGroupJSON(reviewControlGroup, taskPlanName(normID), map[string]string{"plan_id": p.PlanID}); err != nil {
				return ReviewPlan{}, err
			}
		}
	}
	slices.Sort(p.TaskIDs)
	if x.Batch != nil {
		pb := *x.Batch
		if !ValidReviewID(pb.BatchID) {
			return ReviewPlan{}, reviewError("batch_id")
		}
		if err := validateRequirements(pb.Requirements); err != nil {
			return ReviewPlan{}, err
		}
		bTasks, err := normalizedReviewTasks(pb.TaskIDs)
		if err != nil {
			return ReviewPlan{}, err
		}
		pb.TaskIDs = bTasks
		batch := ReviewBatch{
			Schema:          1,
			PlanID:          p.PlanID,
			PreviousBatchID: pb.PreviousBatchID,
			BatchID:         pb.BatchID,
			TaskIDs:         bTasks,
			Base:            pb.Base,
			TargetCommit:    pb.TargetCommit,
			ReportLanguage:  p.ReportLanguage,
			Requirements:    pb.Requirements,
			Advances:        []ReviewAdvance{},
			Revision:        1,
			DeliveryStats:   pb.DeliveryStats,
		}
		attest.attest(&batch)
		pb.DeliveryStats = nil
		if err := tx.putGroupJSON(reviewControlGroup, reviewBatchName(batch.BatchID), batch); err != nil {
			return ReviewPlan{}, err
		}
		p.Batches = append(p.Batches, pb)
	}
	if x.Seal {
		p.Sealed = true
	}
	p.Revision++
	if err := tx.putGroupJSON(reviewControlGroup, planName(p.PlanID), p); err != nil {
		return ReviewPlan{}, err
	}
	if err := tx.putGroupJSON(reviewControlGroup, "plan-history/"+p.PlanID+"/"+padSeq(p.Revision)+".json", x); err != nil {
		return ReviewPlan{}, err
	}
	for _, id := range p.TaskIDs {
		if err := tx.PutDocumentNoBump(id, "reviews/plans/"+p.PlanID+".json", []byte(reviewJSON(p))); err != nil {
			return ReviewPlan{}, err
		}
	}
	return p, nil
}

func (tx *Tx) PrepareReviewRun(input ReviewInput, originals map[string][]byte, version string) (ReviewRun, bool, error) {
	if !ValidReviewID(input.RunID) || !ValidReviewID(input.BatchID) {
		return ReviewRun{}, false, reviewError("run_id or batch_id")
	}
	if existing, found, err := tx.LookupReviewRun(input.RunID); err != nil {
		return ReviewRun{}, false, err
	} else if found {
		return existing, false, nil
	}
	ids, err := normalizedReviewTasks(input.TaskIDs)
	if err != nil {
		return ReviewRun{}, false, err
	}
	input.TaskIDs = ids
	if input.InputHashes == nil {
		input.InputHashes = map[string]string{}
	}
	for _, name := range sortedMapKeys(originals) {
		data := originals[name]
		input.InputHashes[name] = ReviewDigest(data)
		if err := tx.PutGroupDocument(reviewControlGroup, "runs/"+input.RunID+"/inputs/"+name, data); err != nil {
			return ReviewRun{}, false, err
		}
	}
	memberCycles := map[string]string{}
	for _, id := range ids {
		s, err := tx.Snapshot(id)
		if err != nil {
			return ReviewRun{}, false, err
		}
		memberCycles[id] = planCycle(s)
	}
	run := ReviewRun{
		Schema:        1,
		ReviewInput:   input,
		KanderVersion: version,
		Phase:         "prepared",
		CreatedAt:     tx.now.UTC().Format(time.RFC3339Nano),
		Hashes:        map[string]string{},
		Published:     map[string]bool{},
		MemberCycles:  memberCycles,
	}
	if err := tx.putGroupJSON(reviewControlGroup, reviewRunName(run.RunID), run); err != nil {
		return ReviewRun{}, false, err
	}
	return run, true, nil
}

func (tx *Tx) UpdateReviewRun(run ReviewRun) error {
	if !ValidReviewID(run.RunID) {
		return reviewError("run_id")
	}
	return tx.putGroupJSON(reviewControlGroup, reviewRunName(run.RunID), run)
}

func (tx *Tx) StoreReviewArtifact(runID, name string, data []byte) error {
	if !ValidReviewID(runID) {
		return reviewError("run_id")
	}
	return tx.PutGroupDocument(reviewControlGroup, "runs/"+runID+"/staging/"+name, data)
}

func (tx *Tx) FinalizeReviewRun(run ReviewRun, report []byte, extras map[string][]byte) (ReviewRun, error) {
	if !ValidReviewID(run.RunID) {
		return ReviewRun{}, reviewError("run_id")
	}
	if run.Hashes == nil {
		run.Hashes = map[string]string{}
	}
	if run.Published == nil {
		run.Published = map[string]bool{}
	}
	if err := tx.PutGroupDocument(reviewControlGroup, "runs/"+run.RunID+"/originals/report.md", report); err != nil {
		return ReviewRun{}, err
	}
	run.Hashes["report.md"] = ReviewDigest(report)
	for _, name := range sortedMapKeys(extras) {
		data := extras[name]
		if err := tx.PutGroupDocument(reviewControlGroup, "runs/"+run.RunID+"/originals/"+name, data); err != nil {
			return ReviewRun{}, err
		}
		run.Hashes[name] = ReviewDigest(data)
	}
	run.Phase = "finalized"
	if run.FinishedAt == "" {
		run.FinishedAt = tx.now.UTC().Format(time.RFC3339Nano)
	}
	if err := tx.putGroupJSON(reviewControlGroup, reviewRunName(run.RunID), run); err != nil {
		return ReviewRun{}, err
	}
	return run, nil
}

func (tx *Tx) PublishReviewRun(runID string) (ReviewRun, error) {
	run, err := tx.ReadReviewRun(runID)
	if err != nil {
		return ReviewRun{}, err
	}
	report, err := tx.ReadReviewOriginal(runID, "report.md")
	if err != nil {
		return ReviewRun{}, err
	}
	if run.Published == nil {
		run.Published = map[string]bool{}
	}
	origPaths, err := tx.ListGroupDocuments(reviewControlGroup, "runs/"+runID+"/originals/")
	if err != nil {
		return ReviewRun{}, err
	}
	idx := ReviewIndex{
		RunID:           run.RunID,
		BatchID:         run.BatchID,
		Role:            run.Role,
		ExecutionStatus: run.ExecutionStatus,
		Base:            run.Base,
		Commit:          run.Commit,
		PreviousRunID:   run.PreviousRunID,
		Report:          "reviews/" + run.RunID + "/report.md",
	}
	idxLine, err := json.Marshal(idx)
	if err != nil {
		return ReviewRun{}, err
	}
	for _, id := range run.TaskIDs {
		s, err := tx.Snapshot(id)
		if err != nil {
			return ReviewRun{}, err
		}
		if s.Entry.State == "archived" {
			if !slices.Contains(run.SkippedMembers, id) {
				run.SkippedMembers = append(run.SkippedMembers, id)
			}
			continue
		}
		if err := tx.PutDocumentNoBump(id, "reviews/"+runID+"/report.md", report); err != nil {
			return ReviewRun{}, err
		}
		for _, p := range origPaths {
			name := strings.TrimPrefix(p, "runs/"+runID+"/originals/")
			if name == "report.md" {
				continue
			}
			data, ok, err := tx.ReadGroupDocument(reviewControlGroup, p)
			if err != nil || !ok {
				continue
			}
			if err := tx.PutDocumentNoBump(id, "reviews/"+runID+"/"+name, data); err != nil {
				return ReviewRun{}, err
			}
		}
		manifest := ReviewManifest{Schema: 1, Input: run.ReviewInput, Hashes: run.Hashes}
		if err := tx.PutDocumentNoBump(id, "reviews/"+runID+"/manifest.json", []byte(reviewJSON(manifest))); err != nil {
			return ReviewRun{}, err
		}
		updated := appendRecordSection(lfLineEndings(s.Text), "REVIEWS", string(idxLine))
		if err := tx.PutDocument(id, "spec.md", []byte(updated)); err != nil {
			return ReviewRun{}, err
		}
		run.Published[id] = true
	}
	if err := tx.putGroupJSON(reviewControlGroup, reviewRunName(run.RunID), run); err != nil {
		return ReviewRun{}, err
	}
	return run, nil
}

func (tx *Tx) SubmitReviewDisposition(d ReviewDisposition, expectedRevision uint64) error {
	if !ValidReviewID(d.RunID) || !ValidReviewID(d.BatchID) || !ValidReviewID(d.RecordID) {
		return reviewError("disposition identity")
	}
	id, err := NormalizeTaskID(d.TaskID)
	if err != nil {
		return err
	}
	s, err := tx.Expect(id, "", expectedRevision)
	if err != nil {
		return err
	}
	if err := requireNotArchived(s); err != nil {
		return err
	}
	var ledger dispositionLedger
	_, err = tx.readGroupJSON(reviewControlGroup, ledgerName(d.RunID), &ledger)
	if err != nil {
		return err
	}
	if d.RecordedAt == "" {
		d.RecordedAt = tx.now.UTC().Format(time.RFC3339)
	}
	d.SubmittedRevision = expectedRevision
	ledger.Records = append(ledger.Records, d)
	if err := tx.putGroupJSON(reviewControlGroup, ledgerName(d.RunID), ledger); err != nil {
		return err
	}
	return tx.PutDocument(id, dispositionPath(d), []byte(reviewJSON(d)))
}

func (tx *Tx) InterpretReview(m ReviewInterpretation) error {
	run, err := tx.ReadReviewRun(m.RunID)
	if err != nil {
		return err
	}
	report, err := tx.ReadReviewOriginal(m.RunID, "report.md")
	if err != nil {
		return err
	}
	if err := validateInterpretation(m, run, report); err != nil {
		return err
	}
	if m.RecordedAt == "" {
		m.RecordedAt = tx.now.UTC().Format(time.RFC3339)
	}
	if err := tx.putGroupJSON(reviewControlGroup, interpretationName(m.RunID), m); err != nil {
		return err
	}
	for _, id := range run.TaskIDs {
		if err := tx.PutDocumentNoBump(id, interpretationPath(m.RunID), []byte(reviewJSON(m))); err != nil {
			return err
		}
	}
	return nil
}

func (tx *Tx) AdvanceReviewBatch(x ReviewBatchAdvance) (ReviewBatch, error) {
	b, err := tx.ReadReviewBatch(x.BatchID)
	if err != nil {
		return ReviewBatch{}, err
	}
	if b.Revision != x.ExpectedRevision {
		return ReviewBatch{}, reviewError("review batch revision conflict")
	}
	if err := validateReviewAdvanceAttribution(x.Advance, b.TaskIDs); err != nil {
		return ReviewBatch{}, err
	}
	b.Advances = append(b.Advances, x.Advance)
	b.TargetCommit = x.Advance.Target
	b.Revision++
	if err := tx.putGroupJSON(reviewControlGroup, reviewBatchName(b.BatchID), b); err != nil {
		return ReviewBatch{}, err
	}
	return b, nil
}

func (tx *Tx) CloseReviewBatch(req ReviewCloseRequest, gitEvidence ReviewGitEvidence) (ReviewClosure, error) {
	b, err := tx.ReadReviewBatch(req.BatchID)
	if err != nil {
		return ReviewClosure{}, err
	}
	if b.Revision != req.ExpectedRevision {
		return ReviewClosure{}, reviewError("review batch revision conflict")
	}
	if _, exists, err := tx.ReadGroupDocument(reviewControlGroup, closureName(b.BatchID)); err != nil {
		return ReviewClosure{}, err
	} else if exists {
		return ReviewClosure{}, reviewError("review batch already closed: " + b.BatchID)
	}
	roleStatuses := map[string]string{}
	for role, val := range b.Requirements {
		if val == "required" {
			roleStatuses[role] = "pass"
		} else {
			roleStatuses[role] = "N/A"
		}
	}
	closure := ReviewClosure{
		Schema:       1,
		PlanID:       b.PlanID,
		BatchID:      b.BatchID,
		TargetCommit: b.TargetCommit,
		Request:      req,
		Git:          gitEvidence,
		RoleStatuses: roleStatuses,
		ClosedAt:     tx.now.UTC().Format(time.RFC3339),
	}
	if err := tx.putGroupJSON(reviewControlGroup, closureName(b.BatchID), closure); err != nil {
		return ReviewClosure{}, err
	}
	for _, id := range b.TaskIDs {
		if err := tx.PutDocumentNoBump(id, "reviews/batches/"+b.BatchID+"/closed.json", []byte(reviewJSON(closure))); err != nil {
			return ReviewClosure{}, err
		}
	}
	return closure, nil
}

func (tx *Tx) AbandonReviewRun(req ReviewAbandonRequest) (ReviewRun, error) {
	if !ValidReviewID(req.RunID) || strings.TrimSpace(req.Decision) == "" || strings.TrimSpace(req.Reason) == "" {
		return ReviewRun{}, reviewError("abandon identity")
	}
	run, err := tx.ReadReviewRun(req.RunID)
	if err != nil {
		return ReviewRun{}, err
	}
	if err := RequireReviewRunNotAbandoned(run); err != nil {
		return ReviewRun{}, err
	}
	run.Abandonment = &ReviewAbandonment{
		Decision:    req.Decision,
		Reason:      req.Reason,
		AbandonedAt: tx.now.UTC().Format(time.RFC3339Nano),
	}
	if err := tx.putGroupJSON(reviewControlGroup, reviewRunName(run.RunID), run); err != nil {
		return ReviewRun{}, err
	}
	return run, nil
}

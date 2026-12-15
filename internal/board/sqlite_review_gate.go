package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
	"github.com/dualface/kander/v2/internal/workflow"
)

func (r *ReadTx) AggregateReviewBatch(batchID string) (ReviewBatchView, error) {
	b, err := r.ReadReviewBatch(batchID)
	if err != nil {
		return ReviewBatchView{}, err
	}
	return r.aggregateReviewBatchTx(b)
}

func (r *ReadTx) aggregateReviewBatchTx(b ReviewBatch) (ReviewBatchView, error) {
	b.DeliveryStats = nil
	view := ReviewBatchView{Schema: 1, Batch: b, Runs: []ReviewRunView{}}
	runs, err := r.batchRunsTx(b)
	if err != nil {
		return view, err
	}
	f := reviewplan.Aggregate{Published: true, Lineage: true, Ledger: true}
	refusal := func() error {
		for _, run := range runs {
			if reviewRunAbandoned(run) {
				view.AbandonedRuns = append(view.AbandonedRuns, ReviewAbandonedRun{
					RunID:    run.RunID,
					Decision: run.Abandonment.Decision,
					Reason:   run.Abandonment.Reason,
				})
				continue
			}
			if err := r.verifyPublishedReviewTx(run); err != nil {
				f.Published, f.Lineage, f.Ledger = false, false, false
				return err
			}
			rv := ReviewRunView{Run: run, Records: []ReviewDisposition{}}
			if run.ExecutionStatus == "ok" {
				findings, err := r.runFindingsTx(run)
				if errors.Is(err, errInterpretationPending) {
					rv.FindingsStatus = "pending"
					view.Runs = append(view.Runs, rv)
					continue
				}
				if err == nil {
					err = r.validateFindingLineageTx(run, findings)
				}
				if err != nil {
					f.Lineage, f.Ledger = false, false
					return err
				}
				ledger, err := r.readDispositionLedgerTx(run, true)
				if err != nil {
					f.Ledger = false
					return err
				}
				if run.FindingsSchema == FindingsSchemaReceiver {
					rv.FindingsStatus = "ready"
					var interpretation ReviewInterpretation
					exists, err := r.readGroupJSON(reviewControlGroup, interpretationName(run.RunID), &interpretation)
					if err != nil {
						f.Ledger = false
						return err
					}
					if exists {
						rv.Interpretation = &interpretation
					}
				}
				rv.Findings = &findings
				rv.Assignment = &ledger.Assignment
				rv.Records = ledger.Records
				rv.Withdrawn = withdrawnRecords(ledger)
			}
			view.Runs = append(view.Runs, rv)
		}
		return nil
	}()
	if !batchViewKernel().step(f) {
		return view, firstError(refusal, reviewError("batch view refused"))
	}
	return view, nil
}

func (r *ReadTx) reviewCompactedLookupTx(run ReviewRun) (func(scope, name string) bool, error) {
	rec, found, err := r.readCompactionReceiptTx(run.RunID, run.TaskIDs)
	if err != nil {
		return nil, err
	}
	if !found {
		return func(string, string) bool { return false }, nil
	}
	set := make(map[string]bool, len(rec.Files))
	for _, f := range rec.Files {
		set[f.Location+"/"+f.Name] = true
	}
	return func(scope, name string) bool {
		return set[scope+"/"+name]
	}, nil
}

func (r *ReadTx) readReviewOriginalsTx(runID string) (map[string][]byte, error) {
	paths, err := r.ListGroupDocuments(reviewControlGroup, "runs/"+runID+"/originals/")
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(paths))
	for _, p := range paths {
		name := strings.TrimPrefix(p, "runs/"+runID+"/originals/")
		data, found, err := r.ReadGroupDocument(reviewControlGroup, p)
		if err != nil {
			return nil, err
		}
		if found {
			out[name] = data
		}
	}
	return out, nil
}

func (r *ReadTx) verifyCardReviewTx(id string, manifest ReviewManifest, sidecar []byte) error {
	prefix := "reviews/" + manifest.Input.RunID + "/"
	rawManifest, found, err := r.ReadDocument(id, prefix+"manifest.json")
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%s: %w", manifest.Input.RunID, reviewError("missing manifest"))
	}
	var actual ReviewManifest
	if json.Unmarshal(rawManifest, &actual) != nil || !reflect.DeepEqual(actual, manifest) {
		return fmt.Errorf("%s: %w", manifest.Input.RunID, reviewError("manifest conflict"))
	}
	rawSidecar, found, err := r.ReadDocument(id, prefix+"sidecar.json")
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%s: %w", manifest.Input.RunID, reviewError("missing sidecar"))
	}
	if string(rawSidecar) != string(sidecar) || ReviewDigest(rawSidecar) != manifest.SidecarHash {
		return fmt.Errorf("%s: %w", manifest.Input.RunID, reviewError("sidecar hash mismatch"))
	}
	compacted, err := r.reviewCompactedLookupTx(ReviewRun{ReviewInput: manifest.Input})
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(manifest.Hashes)) {
		hash := manifest.Hashes[name]
		data, ok, err := r.ReadDocument(id, prefix+name)
		if err != nil {
			return err
		}
		if !ok {
			if compacted(compactedCardPre+id, name) {
				continue
			}
			return fmt.Errorf("%s: %w", manifest.Input.RunID, reviewError("missing original: "+name))
		}
		if ReviewDigest(data) != hash {
			return fmt.Errorf("%s: %w", manifest.Input.RunID, reviewError(name+": hash mismatch"))
		}
	}
	s, err := r.Snapshot(id)
	if err != nil {
		return err
	}
	indexes, err := ParseReviewIndexes(s.Text)
	if err != nil {
		return err
	}
	var run ReviewRun
	if json.Unmarshal(sidecar, &run) != nil {
		return fmt.Errorf("%s: %w", manifest.Input.RunID, reviewError("sidecar schema"))
	}
	language := MetadataFrom(s.Text, FieldLanguage)
	if language != "" && language != run.ReportLanguage || TaskGroupFrom(s.Text) != run.TaskGroup {
		return fmt.Errorf("%s: %w", manifest.Input.RunID, reviewError("card language/group binding"))
	}
	want := reviewIndex(run)
	count := 0
	for _, idx := range indexes {
		if idx.RunID == run.RunID {
			count++
			if idx != want {
				return fmt.Errorf("%s: %w", manifest.Input.RunID, reviewError("review index mismatch"))
			}
		}
	}
	if count != 1 {
		return fmt.Errorf("%s: %w", manifest.Input.RunID, reviewError("review index missing or duplicated"))
	}
	return nil
}

func (r *ReadTx) verifyPublishedReviewTx(run ReviewRun) error {
	if !reviewRunFinal(run, true) || !allPublished(run) {
		return reviewError("incomplete review publication: " + run.RunID)
	}
	originals, err := r.readReviewOriginalsTx(run.RunID)
	if err != nil {
		return err
	}
	compacted, err := r.reviewCompactedLookupTx(run)
	if err != nil {
		return err
	}
	if err := verifyReviewHashes(originals, run.Hashes, func(name string) bool { return compacted(compactedOriginals, name) }); err != nil {
		return err
	}
	sidecar, ok, err := r.ReadGroupDocument(reviewControlGroup, "runs/"+run.RunID+"/sidecar.json")
	if err != nil {
		return err
	}
	if !ok {
		return reviewError("missing sidecar: " + run.RunID)
	}
	manifest := ReviewManifest{Schema: 1, Input: run.ReviewInput, SidecarHash: ReviewDigest(sidecar), Hashes: run.Hashes}
	for _, id := range run.TaskIDs {
		if slices.Contains(run.SkippedMembers, id) {
			continue
		}
		if err := r.verifyCardReviewTx(id, manifest, sidecar); err != nil {
			return err
		}
	}
	return nil
}

func (r *ReadTx) runFindingsTx(run ReviewRun) (ReviewFindings, error) {
	report, err := r.ReadReviewOriginal(run.RunID, "report.md")
	if err != nil {
		return ReviewFindings{}, err
	}
	switch run.FindingsSchema {
	case FindingsSchemaReceiver:
		var interp ReviewInterpretation
		found, err := r.readGroupJSON(reviewControlGroup, interpretationName(run.RunID), &interp)
		if err != nil {
			return ReviewFindings{}, err
		}
		if !found {
			return ReviewFindings{}, errInterpretationPending
		}
		if err := validateInterpretation(interp, run, report); err != nil {
			return ReviewFindings{}, err
		}
		return interp.Findings, nil
	default:
		f, err := ParseReviewFindings(report)
		if err != nil {
			var interp ReviewInterpretation
			found, iErr := r.readGroupJSON(reviewControlGroup, interpretationName(run.RunID), &interp)
			if iErr != nil {
				return ReviewFindings{}, iErr
			}
			if found {
				if err := validateInterpretation(interp, run, report); err != nil {
					return ReviewFindings{}, err
				}
				return interp.Findings, nil
			}
			return ReviewFindings{}, errInterpretationPending
		}
		return f, nil
	}
}

func (r *ReadTx) validateFindingLineageTx(run ReviewRun, f ReviewFindings) error {
	previousItems := map[string]bool{}
	if run.PreviousRunID != "" {
		previous, found, err := r.LookupReviewRun(run.PreviousRunID)
		if err != nil {
			return err
		}
		if !found {
			return reviewError("missing lineage run")
		}
		if previous.ExecutionStatus == "ok" {
			pf, err := r.runFindingsTx(previous)
			if err != nil {
				return err
			}
			for _, item := range pf.all() {
				previousItems[item.ID] = true
			}
		}
	}
	seen := map[string]bool{}
	for _, item := range f.all() {
		if item.Lineage == nil {
			if !allowsPlanEvidence(planevidence.NewFinding{PreviouslyReported: previousItems[item.ID]}) {
				return reviewError("reused finding ID requires explicit lineage")
			}
			continue
		}
		if !allowsPlanEvidence(planevidence.LineageIdentity{SameRun: item.Lineage.RunID == run.PreviousRunID, AlreadyUsed: seen[item.Lineage.key()]}) {
			return reviewError("finding lineage must reference unique immediate predecessor item")
		}
		seen[item.Lineage.key()] = true
		if !previousItems[item.Lineage.FindingID] {
			return reviewError("lineage item not in predecessor")
		}
	}
	return nil
}

func (r *ReadTx) readDispositionLedgerTx(run ReviewRun, requireAssigned bool) (dispositionLedger, error) {
	var ledger dispositionLedger
	found, err := r.readGroupJSON(reviewControlGroup, ledgerName(run.RunID), &ledger)
	if err != nil {
		return dispositionLedger{}, err
	}
	if !found {
		if requireAssigned {
			f, err := r.runFindingsTx(run)
			if err != nil {
				return dispositionLedger{}, err
			}
			if len(f.all()) > 0 {
				return dispositionLedger{}, reviewError("missing finding assignment: " + run.RunID)
			}
		}
		return dispositionLedger{Records: []ReviewDisposition{}}, nil
	}
	if ledger.Records == nil {
		ledger.Records = []ReviewDisposition{}
	}
	return ledger, nil
}

func (r *ReadTx) readMemberExclusionTx(id string) (ReviewExclusion, bool, error) {
	var e ReviewExclusion
	found, err := r.readGroupJSON(reviewControlGroup, "exclusions/"+id+".json", &e)
	if err != nil || !found {
		return ReviewExclusion{}, false, err
	}
	if e.TaskID != id {
		return ReviewExclusion{}, true, reviewError("invalid member exclusion")
	}
	return e, true, nil
}

func (r *ReadTx) memberExcludedTx(id string) (bool, error) {
	_, excluded, err := r.readMemberExclusionTx(id)
	return excluded, err
}

func (r *ReadTx) batchPlanTx(b ReviewBatch) (ReviewPlan, error) {
	if b.PlanID == "" {
		return ReviewPlan{}, reviewError("batch has no plan: " + b.BatchID)
	}
	p, err := r.ReadReviewPlan(b.PlanID)
	if err != nil {
		return ReviewPlan{}, err
	}
	if !slices.ContainsFunc(p.Batches, func(pb ReviewPlanBatch) bool { return pb.BatchID == b.BatchID }) {
		return ReviewPlan{}, reviewError("batch not in plan: " + b.BatchID)
	}
	return p, nil
}

func (r *ReadTx) reviewCopyTargetsTx(ids []string) ([]string, error) {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		excluded, err := r.memberExcludedTx(id)
		if err != nil {
			return nil, err
		}
		if excluded {
			continue
		}
		out = append(out, id)
	}
	return out, nil
}

func (r *ReadTx) verifyPlanCopiesTx(p ReviewPlan) error {
	want := reviewJSON(p)
	targets, err := r.reviewCopyTargetsTx(p.TaskIDs)
	if err != nil {
		return err
	}
	for _, id := range targets {
		raw, found, err := r.ReadDocument(id, "reviews/plan.json")
		if err != nil {
			return err
		}
		if !found || string(raw) != want {
			return reviewError("review plan copy mismatch: " + id)
		}
	}
	return nil
}

func (r *ReadTx) validatePreviousClosureTx(p ReviewPlan, b ReviewBatch) error {
	at := slices.IndexFunc(p.Batches, func(pb ReviewPlanBatch) bool { return pb.BatchID == b.BatchID })
	if at < 0 {
		return reviewError("batch not in plan: " + b.BatchID)
	}
	if at == 0 {
		if b.PreviousBatchID != "" {
			return reviewError("first batch cannot name previous_batch_id")
		}
		return nil
	}
	prevBatchID := p.Batches[at-1].BatchID
	if b.PreviousBatchID != prevBatchID {
		return reviewError("previous batch mismatch")
	}
	var c ReviewClosure
	closed, err := r.readGroupJSON(reviewControlGroup, closureName(prevBatchID), &c)
	if err != nil {
		return err
	}
	if !closed {
		return reviewError("previous batch not closed: " + prevBatchID)
	}
	if b.Base != c.TargetCommit {
		return reviewError("batch base does not match previous closure target")
	}
	return nil
}

func (r *ReadTx) projectPlanTx(p ReviewPlan, bound uint32) (*planKernel, error) {
	params := reviewplan.Params{MaxBatch: bound}
	st := reviewplan.Initial(params)
	if len(p.Batches) >= int(bound) {
		return nil, reviewError("review plan state out of range: " + p.PlanID)
	}
	st.Planned, st.Sealed, st.Count = true, p.Sealed, uint64(len(p.Batches))
	for i, pb := range p.Batches {
		_, closed, err := r.ReadGroupDocument(reviewControlGroup, closureName(pb.BatchID))
		if err != nil {
			return nil, err
		}
		b, found, err := r.LookupReviewBatch(pb.BatchID)
		if err != nil {
			return nil, err
		}
		touched := found && len(b.Advances) > 0
		if found && !touched {
			runs, err := r.batchRunsTx(b)
			if err != nil {
				return nil, err
			}
			touched = len(runs) > 0
		}
		st.Closed[i], st.Touched[i] = closed, touched
	}
	return &planKernel{state: st, params: params}, nil
}

func (r *ReadTx) requireCurrentConclusionsTx(b ReviewBatch, req ReviewCloseRequest) error {
	cycles := map[string]string{}
	for _, id := range b.TaskIDs {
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
		cycles[id] = planCycle(s)
	}
	for role, requirement := range b.Requirements {
		if requirement != "required" {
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
		for id, currentCycle := range cycles {
			if len(run.MemberCycles) > 0 && run.MemberCycles[id] != "" && run.MemberCycles[id] != currentCycle {
				return reviewError("conclusion run belongs to another execution cycle: " + run.RunID)
			}
		}
	}
	return nil
}

func (r *ReadTx) verifyClosureCopiesTx(c ReviewClosure) error {
	targets, err := r.reviewCopyTargetsTx(c.View.Batch.TaskIDs)
	if err != nil {
		return err
	}
	wantClosure, wantDisposition := reviewJSON(c), reviewJSON(c.View)
	for _, id := range targets {
		raw, found, err := r.ReadDocument(id, "reviews/batches/"+c.BatchID+"/closed.json")
		if err != nil {
			return err
		}
		if !found || string(raw) != wantClosure {
			return reviewError("partial or conflicting closure publication")
		}
		raw, found, err = r.ReadDocument(id, "reviews/batches/"+c.BatchID+"/disposition.json")
		if err != nil {
			return err
		}
		if !found || string(raw) != wantDisposition {
			return reviewError("disposition publication mismatch")
		}
	}
	return nil
}

func (r *ReadTx) memberReviewGateTx(s Snapshot, p ReviewPlan, planned, completion bool, e ReviewExclusion, excluded bool, readErr error) (memberdelivery.Gate, error) {
	var tracked bool
	if !planned {
		data, ok, err := r.ReadGroupDocument(reviewControlGroup, "tracked-cycles/"+s.Entry.TaskID+".json")
		if err != nil {
			return 0, err
		}
		tracked = ok
		if excluded && e.retiredPlan {
			var current ReviewPlan
			found, err := r.readGroupJSON(reviewControlGroup, planName(e.PlanID), &current)
			if err != nil {
				return 0, err
			}
			retired := retiredPlanInstance(current, found, s.Entry.TaskID, e.PlanID)
			if !retired {
				return 0, reviewError("live withdrawal plan lacks its task pointer: " + s.Entry.TaskID)
			}
			var marker struct {
				Cycle string `json:"cycle"`
			}
			if tracked && workflow.Allows(memberdelivery.RetiredMarker{
				Retired:       e.retiredPlan,
				MatchingCycle: json.Unmarshal(data, &marker) == nil && marker.Cycle == e.Cycle,
				Archived:      s.Entry.State == "archived",
				PlanAbsent:    retired,
			}) {
				tracked = false
			}
		}
	}
	entry, _ := memberdelivery.Step(memberdelivery.State{}, memberdelivery.ReviewEntry{
		Plan:       planned,
		Tracked:    tracked,
		Excluded:   excluded,
		Completion: completion,
		Done:       s.Entry.State == "done",
		Archived:   s.Entry.State == "archived",
	}, memberdelivery.Params{})
	if entry.Gate == memberdelivery.GateMissingTracked {
		return entry.Gate, reviewError("tracked execution plan missing")
	}
	if readErr != nil {
		return entry.Gate, readErr
	}
	if entry.Gate == memberdelivery.GateWithdrawn && (!exclusionMatchesCard(s, p, e) || e.compacted && !archiveDecisionMatches(s.Text, e)) {
		return entry.Gate, reviewError("member exclusion does not match the card: " + s.Entry.TaskID)
	}
	return entry.Gate, nil
}

func (r *ReadTx) checkUnplannedReviewRunsTx(p ReviewPlan) error {
	planned := map[string]bool{}
	for _, pb := range p.Batches {
		planned[pb.BatchID] = true
	}
	paths, err := r.ListGroupDocuments(reviewControlGroup, "runs/")
	if err != nil {
		return err
	}
	for _, path := range paths {
		if !strings.HasSuffix(path, "/run.json") {
			continue
		}
		var run ReviewRun
		found, err := r.readGroupJSON(reviewControlGroup, path, &run)
		if err != nil {
			return err
		}
		if !found || reviewRunAbandoned(run) {
			continue
		}
		for _, id := range p.TaskIDs {
			if allowsPlanEvidence(planevidence.UnplannedRun{
				Enforce:  true,
				Member:   containsID(run.TaskIDs, id),
				Planned:  planned[run.BatchID],
				Resolved: resolvedBatch(p, run.BatchID) != nil,
			}) {
				return reviewError("unplanned execution batch: " + run.BatchID)
			}
		}
	}
	return nil
}

func (r *ReadTx) ValidateTaskReview(taskID string, completion bool) (ReviewProgress, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return ReviewProgress{}, err
	}
	progress := ReviewProgress{TaskID: id}
	s, err := r.Snapshot(id)
	if err != nil {
		return progress, err
	}
	p, planned, err := r.readTaskPlanTx(id)
	if err != nil {
		return progress, err
	}
	progress.PlanID = p.PlanID
	progress.PlanMembers = slices.Clone(p.TaskIDs)
	progress.PlanSealed = p.Sealed
	exclusion, excluded, readErr := r.readMemberExclusionTx(id)
	gate, err := r.memberReviewGateTx(s, p, planned, completion, exclusion, excluded, readErr)
	if err != nil {
		return progress, err
	}
	switch gate {
	case memberdelivery.GateWithdrawn:
		progress.Status = "excluded"
		progress.Exclusion = &exclusion
		return progress, nil
	case memberdelivery.GateLegacy:
		progress.Status = "legacy-untracked"
		return progress, nil
	case memberdelivery.GateNeedsPlan, memberdelivery.GateMissingRequired:
		progress.Status = "requirements-needed"
		if gate == memberdelivery.GateMissingRequired {
			if s.Entry.State == "archived" && TaskGroupFrom(s.Text) != "" && MetadataFrom(s.Text, FieldResult) == "cancelled" {
				return progress, reviewError(t("board.review_archived_withdrawal_missing", id))
			}
			return progress, reviewError("review plan required for execution cycle")
		}
		return progress, nil
	}
	historical := HistoricalDelivery(s.Entry.State, s.Text)
	if err := r.checkUnplannedReviewRunsTx(p); err != nil {
		return progress, err
	}
	progress.ResolvedBatches = p.ResolvedBatches
	if err := r.verifyPlanCopiesTx(p); err != nil {
		return progress, err
	}
	for _, member := range p.TaskIDs {
		gone, err := r.memberExcludedTx(member)
		if err != nil {
			return progress, err
		}
		if gone {
			continue
		}
		card, err := r.Snapshot(member)
		if err != nil {
			return progress, err
		}
		if p.Cycles[member] != planCycle(card) {
			if progress.RebindCycles == nil {
				progress.RebindCycles = map[string]string{}
			}
			progress.RebindCycles[member] = planCycle(card)
		}
	}
	if len(progress.RebindCycles) > 0 {
		progress.Status = "requirements-needed"
		if allowsPlanEvidence(planevidence.NeedsCurrentCycle{Completion: completion, Historical: historical}) {
			return progress, reviewError("execution cycle changed; extend-plan with rebind_cycles retains all existing requirements and failures")
		}
		return progress, nil
	}
	if allowsPlanEvidence(planevidence.NeedsSeal{Sealed: p.Sealed, Historical: historical}) {
		progress.Pending = append(progress.Pending, "unsealed-plan")
	}
	assigned := false
	previous, previousID := "", ""
	for i, pb := range p.Batches {
		if containsID(pb.TaskIDs, id) {
			assigned = true
		}
		b, found, err := r.LookupReviewBatch(pb.BatchID)
		if err != nil {
			return progress, err
		}
		if !found {
			return progress, reviewError("planned batch missing")
		}
		if b.PolicyRevision != 0 || len(b.RequirementDecisions) > 0 {
			if progress.BatchPolicies == nil {
				progress.BatchPolicies = map[string]ReviewBatchPolicy{}
			}
			progress.BatchPolicies[b.BatchID] = ReviewBatchPolicy{
				PolicyRevision:       b.PolicyRevision,
				RequirementDecisions: b.RequirementDecisions,
			}
		}
		if pb.TargetCommit != b.TargetCommit {
			progress.PlanTarget = pb.TargetCommit
			progress.BatchTarget = b.TargetCommit
			progress.BatchID = b.BatchID
			progress.Status = "plan-target-mismatch"
			return progress, planBatchTargetMismatch(pb.TargetCommit, b.TargetCommit, b.BatchID)
		}
		if allowsPlanEvidence(planevidence.BrokenChain{
			First:        i == 0,
			SamePrevious: b.PreviousBatchID == previousID,
			HasTarget:    previous != "",
			SameBase:     b.Base == previous,
		}) {
			return progress, reviewError("closed batch chain mismatch")
		}
		previousID = pb.BatchID
		var c ReviewClosure
		closed, err := r.readGroupJSON(reviewControlGroup, closureName(b.BatchID), &c)
		if err != nil {
			return progress, err
		}
		if !closed {
			if allowsPlanEvidence(planevidence.IgnorePeerBatch{Historical: historical, Listed: containsID(b.TaskIDs, id)}) {
				previous = ""
				continue
			}
			progress.Pending = append(progress.Pending, b.BatchID)
			previous = ""
			continue
		}
		if !allowsPlanEvidence(planevidence.ClosedPredecessor{First: i == 0, HasTarget: previous != ""}) {
			return progress, reviewError("closed batch has unclosed predecessor")
		}
		if noGitReviewBatch(b.Base, b.TargetCommit, b.Requirements) != (strings.TrimSpace(c.Git.NotApplicable) != "") {
			return progress, reviewError("Git N/A evidence binding")
		}
		if err := verifyNoDeliveryEvidence(b, c.Git); err != nil {
			return progress, err
		}
		if !allowsPlanEvidence(planevidence.ClosureBinding{
			Schema: c.Schema == 1,
			Plan:   c.PlanID == p.PlanID,
			Batch:  c.BatchID == b.BatchID,
			Target: c.TargetCommit == b.TargetCommit,
			Head:   c.Git.Head == b.TargetCommit,
			Cwd:    SameReviewCWD(c.Git.CWD, p.CWD),
		}) {
			return progress, reviewError("closed target binding")
		}
		v, err := r.aggregateReviewBatchTx(b)
		if err != nil {
			return progress, err
		}
		if !reflect.DeepEqual(v, c.View) {
			return progress, reviewError("closure evidence changed")
		}
		edges, statuses, err := ReviewClosureEdges(v, c.Request)
		if err != nil {
			return progress, err
		}
		if err := verifyMechanicalEvidence(v, c.Request, c.Git); err != nil {
			return progress, err
		}
		if !reflect.DeepEqual(edges, c.Git.Edges) || !reflect.DeepEqual(statuses, c.RoleStatuses) {
			return progress, reviewError("closed conclusion mismatch")
		}
		if _, err := time.Parse(time.RFC3339Nano, c.ClosedAt); err != nil {
			return progress, reviewError("closed timestamp")
		}
		if _, err := time.Parse(time.RFC3339Nano, c.Git.VerifiedAt); err != nil {
			return progress, reviewError("Git timestamp")
		}
		if err := r.verifyClosureCopiesTx(c); err != nil {
			return progress, err
		}
		previous = b.TargetCommit
	}
	if !assigned {
		progress.Pending = append(progress.Pending, "unassigned-member")
	}
	progress.Status = "closed"
	if len(progress.Pending) > 0 {
		progress.Status = "pending"
		if allowsPlanEvidence(planevidence.RejectPending{Completion: completion, Historical: historical}) {
			return progress, reviewError(unclosedReviewError(progress.Pending))
		}
	}
	if completion && !historical {
		if _, err := r.checkMemberDoneObligationsTx(p, id); err != nil {
			return progress, err
		}
	}
	return progress, nil
}

func (r *ReadTx) checkMemberDoneObligationsTx(p ReviewPlan, id string) (bool, error) {
	if _, found, err := r.ReadGroupDocument(reviewControlGroup, "recovery-reviews/"+id+".json"); err != nil {
		return false, err
	} else if found {
		covered := false
		for _, pb := range p.Batches {
			if !containsID(pb.TaskIDs, id) {
				continue
			}
			var c ReviewClosure
			closed, err := r.readGroupJSON(reviewControlGroup, closureName(pb.BatchID), &c)
			if err != nil {
				return false, err
			}
			if closed {
				covered = true
			}
		}
		if !covered {
			return false, reviewError("recovery review obligation unmet: " + id)
		}
	}
	return true, nil
}

func (r *ReadTx) dispatchReviewRangeTx(taskID string) (ReviewGitEdge, error) {
	p, planned, err := r.readTaskPlanTx(taskID)
	if err != nil {
		return ReviewGitEdge{}, err
	}
	if !planned || !p.Sealed || len(p.Batches) == 0 {
		return ReviewGitEdge{}, dispatchEvidenceError("sealed review plan required")
	}
	if _, err := r.ValidateTaskReview(taskID, true); err != nil {
		return ReviewGitEdge{}, err
	}
	return ReviewGitEdge{
		Ancestor:   p.Batches[0].Base,
		Descendant: p.Batches[len(p.Batches)-1].TargetCommit,
	}, nil
}

package board

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/coordinatorevidence"
	dispatchkernel "github.com/dualface/kander/v2/internal/statemachine/dispatch"
	"github.com/dualface/kander/v2/internal/workflow"
)

func (r *ReadTx) readTransitionsTx(taskID string) ([]ExecutionTransition, error) {
	paths, err := r.ListGroupDocuments(taskStartGroup, taskID+"/transitions/")
	if err != nil {
		return nil, err
	}
	out := make([]ExecutionTransition, 0, len(paths))
	for _, p := range paths {
		if !strings.HasSuffix(p, ".json") {
			continue
		}
		var tr ExecutionTransition
		found, err := r.readGroupJSON(taskStartGroup, p, &tr)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, tr)
		}
	}
	slices.SortFunc(out, func(a, b ExecutionTransition) int {
		if a.Seq < b.Seq {
			return -1
		}
		if a.Seq > b.Seq {
			return 1
		}
		return 0
	})
	return out, nil
}

func (r *ReadTx) readExecutionLedgerTx(s Snapshot) (executionLedger, error) {
	task := s.Entry.TaskID
	l := executionLedger{task: task}
	current, exists, err := r.CurrentExecution(task)
	if err != nil {
		return l, err
	}
	stored, err := r.readTransitionsTx(task)
	if err != nil {
		return l, err
	}
	if exists {
		l.current = &current
	}
	if len(stored) > 0 && stored[0].Seq == 1 {
		l.chain = stored
		return l, verifyChain(l)
	}
	if len(stored) > 0 {
		l.chain = stored
		return l, verifyChain(l)
	}
	return l, nil
}

func (r *ReadTx) refuseBlockedWrapUpTx(in DispatchInput) error {
	if in.Evidence.WrapUp == nil {
		return nil
	}
	s, err := r.Snapshot(in.TaskID)
	if err != nil {
		return err
	}
	group := TaskGroupFrom(s.Text)
	if group == "" {
		return nil
	}
	c, exists, err := r.LookupCoordinatorCheckpoint(group)
	if err != nil || !exists {
		return err
	}
	if wrapUpBlocked(c) {
		return kanbanError("board.wrap_up_blocked_members", group, strings.Join(c.BlockedMembers(), ", "))
	}
	return nil
}

func (r *ReadTx) validateDispatchEvidenceTx(in DispatchInput, initial bool) error {
	if err := CheckDispatchEvidenceShape(in.Kind, in.Evidence); err != nil {
		return err
	}
	switch in.Kind {
	case "fix":
		return r.validateDispatchFixTx(in, initial, false)
	case "wrap-up":
		return r.validateDispatchWrapUpTx(in, !initial, false)
	}
	return nil
}

func (r *ReadTx) validateDispatchFixTx(in DispatchInput, initial, historical bool) error {
	binding := in.Evidence.Fix
	if binding == nil {
		return dispatchEvidenceError("fix binding required")
	}
	if !ValidReviewID(binding.BatchID) || len(binding.Findings) == 0 {
		return dispatchEvidenceError("fix binding requires valid batch_id and findings")
	}
	batch, found, err := r.LookupReviewBatch(binding.BatchID)
	if err != nil {
		return err
	}
	if !found || batch.BatchID != binding.BatchID {
		return dispatchEvidenceError("missing fix review batch: " + binding.BatchID)
	}
	if !containsID(batch.TaskIDs, in.TaskID) {
		return dispatchEvidenceError("task not in fix review batch: " + in.TaskID)
	}
	if !historical && in.Base != batch.TargetCommit {
		return dispatchEvidenceError("fix dispatch base does not match batch target")
	}
	runs, err := r.batchRunsTx(batch)
	if err != nil {
		return err
	}
	byID := make(map[string]ReviewRun, len(runs))
	hasSuccessor := map[string]bool{}
	for _, run := range runs {
		byID[run.RunID] = run
		if !reviewRunAbandoned(run) && run.PreviousRunID != "" {
			hasSuccessor[run.PreviousRunID] = true
		}
	}
	validTargets := map[string]bool{batch.TargetCommit: true}
	for _, adv := range batch.Advances {
		validTargets[adv.PreviousTarget] = true
		validTargets[adv.Target] = true
	}
	wantAuthors := map[string]DispatchAuthorReference{}
	seenFindings := map[string]bool{}
	stamped := make([]DispatchFindingReference, 0, len(binding.Findings))
	for _, ref := range binding.Findings {
		if !ValidReviewID(ref.RunID) || strings.TrimSpace(ref.FindingID) == "" {
			return dispatchEvidenceError("invalid finding reference")
		}
		key := ref.RunID + "/" + ref.FindingID
		if seenFindings[key] {
			return dispatchEvidenceError("duplicate finding reference: " + key)
		}
		seenFindings[key] = true
		run, ok := byID[ref.RunID]
		if !ok {
			return dispatchEvidenceError("unknown review run in fix evidence: " + ref.RunID)
		}
		if reviewRunAbandoned(run) {
			return dispatchEvidenceError("abandoned review run in fix evidence: " + ref.RunID)
		}
		if !historical && hasSuccessor[run.RunID] {
			return dispatchEvidenceError("superseded review run in fix evidence: " + ref.RunID)
		}
		if run.PreviousRunID != ref.PreviousRunID {
			return dispatchEvidenceError("previous_run_id mismatch for " + key)
		}
		if !containsID(run.TaskIDs, in.TaskID) {
			return dispatchEvidenceError("task not in review run: " + ref.RunID)
		}
		if !historical && !validTargets[run.Commit] {
			return dispatchEvidenceError("review run commit outside batch target chain: " + ref.RunID)
		}
		section, err := r.collectDispatchAuthorsTx(run, ref.FindingID, in.TaskID, wantAuthors, map[string]bool{})
		if err != nil {
			return err
		}
		if ref.Section != "" && ref.Section != section {
			return dispatchEvidenceError("finding section mismatch for " + key)
		}
		ref.Section = section
		stamped = append(stamped, ref)
	}
	gotAuthors := map[string]DispatchAuthorReference{}
	for _, a := range binding.Authors {
		k := a.Finding.RunID + "/" + a.Finding.FindingID + "/" + a.RecordID
		if _, dup := gotAuthors[k]; dup {
			return dispatchEvidenceError("duplicate author original in fix evidence: " + k)
		}
		gotAuthors[k] = a
	}
	for _, k := range slices.Sorted(maps.Keys(wantAuthors)) {
		got, ok := gotAuthors[k]
		if !ok || got != wantAuthors[k] {
			return dispatchEvidenceError("missing or mismatched author original in fix evidence: " + k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(gotAuthors)) {
		if _, ok := wantAuthors[k]; !ok {
			return dispatchEvidenceError("unexpected author original in fix evidence: " + k)
		}
	}
	if initial {
		binding.Findings = stamped
	}
	return nil
}

func (r *ReadTx) collectDispatchAuthorsTx(run ReviewRun, findingID, taskID string, refs map[string]DispatchAuthorReference, seen map[string]bool) (string, error) {
	key := run.RunID + "/" + findingID
	if seen[key] {
		return "", dispatchEvidenceError("finding lineage cycle: " + key)
	}
	seen[key] = true
	if err := r.verifyPublishedReviewTx(run); err != nil {
		return "", dispatchEvidenceError(err.Error())
	}
	findings, err := r.runFindingsTx(run)
	if err != nil {
		return "", dispatchEvidenceError(err.Error())
	}
	if err := r.validateFindingLineageTx(run, findings); err != nil {
		return "", dispatchEvidenceError(err.Error())
	}
	item, section, ok := findingSection(findings, findingID)
	if !ok {
		return "", dispatchEvidenceError("finding not found: " + key)
	}
	ledger, err := r.readDispositionLedgerTx(run, true)
	if err != nil {
		return "", dispatchEvidenceError(err.Error())
	}
	if assigned := ledger.Assignment.Items[findingID]; !containsID(assigned, taskID) {
		return "", dispatchEvidenceError("finding not assigned to task: " + key)
	}
	for _, record := range ledger.Records {
		if !workflow.CoordinatorAllows(coordinatorevidence.AuthorSubject{
			Task:    record.TaskID == taskID,
			Finding: record.FindingID == findingID,
		}) {
			continue
		}
		refs[key+"/"+record.RecordID] = DispatchAuthorReference{
			Finding:  FindingRef{RunID: run.RunID, FindingID: findingID},
			RecordID: record.RecordID,
			Author:   record.Author,
			Artifact: ArtifactReference{TaskID: taskID, Path: dispositionPath(record)},
		}
	}
	if item.Lineage != nil {
		prev, found, err := r.LookupReviewRun(item.Lineage.RunID)
		if err != nil {
			return "", err
		}
		if !found {
			return "", dispatchEvidenceError("missing lineage run: " + item.Lineage.RunID)
		}
		if !workflow.CoordinatorAllows(coordinatorevidence.FindingLineage{
			Batch:   prev.BatchID == run.BatchID,
			Role:    prev.Role == run.Role,
			Members: slices.Equal(prev.TaskIDs, run.TaskIDs),
		}) {
			return "", dispatchEvidenceError("foreign lineage run: " + item.Lineage.RunID)
		}
		if _, err := r.collectDispatchAuthorsTx(prev, item.Lineage.FindingID, taskID, refs, seen); err != nil {
			return "", err
		}
	}
	return section, nil
}

func (r *ReadTx) validateDispatchWrapUpTx(in DispatchInput, published, historical bool) error {
	w := in.Evidence.WrapUp
	if w == nil {
		return dispatchEvidenceError("wrap-up binding required")
	}
	g := w.Git
	card, err := r.Snapshot(in.TaskID)
	if err != nil {
		return err
	}
	target, err := IntegrationTargetOf(card.Text)
	if err != nil {
		return err
	}
	if !workflow.CompletionAllows(completionevidence.SourceRecord{
		Artifact:    w.Artifact == (ArtifactReference{TaskID: in.TaskID, Path: dispatchPath(in.ID, "integration")}),
		Dispatch:    g.DispatchID == in.ID,
		Task:        g.TaskID == in.TaskID,
		Location:    validDispatchLocation(g.CWD),
		Source:      g.SourceCommit == in.Base,
		Target:      dispatchCommitPattern.MatchString(g.TargetCommit),
		Destination: validWrapUpTarget(g, target),
	}) || !workflow.CompletionAllows(completionevidence.Attested{
		Author: strings.TrimSpace(g.Author) != "",
		Basis:  strings.TrimSpace(g.Basis) != "",
		Dated:  !g.VerifiedAt.IsZero(),
		Future: g.VerifiedAt.After(time.Now()),
	}) {
		return dispatchEvidenceError("integration binding")
	}
	var reviewRange ReviewGitEdge
	if historical {
		plan, planned, err := r.readTaskPlanTx(in.TaskID)
		if err != nil {
			return err
		}
		matches := slices.ContainsFunc(plan.Batches, func(b ReviewPlanBatch) bool { return b.TargetCommit == g.ReviewTarget })
		if !workflow.CompletionAllows(completionevidence.HistoricalTarget{Planned: planned, Matches: matches}) {
			return dispatchEvidenceError("historical review target missing from the plan")
		}
		reviewRange = ReviewGitEdge{Ancestor: plan.Batches[0].Base, Descendant: g.ReviewTarget}
	} else {
		if reviewRange, err = r.dispatchReviewRangeTx(in.TaskID); err != nil {
			return err
		}
	}
	if !workflow.CompletionAllows(completionevidence.ReviewRange{
		Target:      g.ReviewTarget == reviewRange.Descendant,
		Base:        g.ReviewBase == reviewRange.Ancestor,
		Rebased:     g.RebasedBase != "",
		Source:      g.SourceCommit == g.ReviewTarget,
		ValidRebase: dispatchCommitPattern.MatchString(g.RebasedBase),
	}) {
		return dispatchEvidenceError("integration does not bind final review target " + reviewRange.Descendant)
	}
	if published {
		raw, found, err := r.ReadDocument(in.TaskID, w.Artifact.Path)
		if err != nil {
			return err
		}
		if !found || string(raw) != reviewJSON(g) {
			return dispatchEvidenceError("integration original mismatch")
		}
	}
	return nil
}

func (tx *Tx) stageTakeoverDispatchTx(s Snapshot, context *DispatchTakeover, decision string) (string, bool, error) {
	if context == nil {
		return s.Text, false, nil
	}
	v := projectDispatch(s, nil)
	round, epoch := v.pair(context.Authorization)
	retain := func(rev, rec, cycle bool) dispatchkernel.Retain {
		return dispatchkernel.Retain{
			AuthRound: round,
			AuthEpoch: epoch,
			Decided:   strings.TrimSpace(decision) != "",
			Rev:       rev,
			Rec:       rec,
			Cycle:     cycle,
		}
	}
	open := v.state
	open.Phase = dispatchkernel.PhasePrepared
	if !v.allows(open, retain(true, true, true)) {
		return "", false, dispatchError(context.Authorization.DispatchID)
	}
	dispatch, err := tx.ReadDispatch(s.Entry.TaskID, context.Authorization.DispatchID)
	if err != nil {
		return "", false, err
	}
	if !v.allows(open, retain(dispatch.Revision == context.Revision, dispatch.Authorization == context.Authorization, true)) {
		return "", false, dispatchError(context.Authorization.DispatchID)
	}
	cycleErr := requireDispatchCycle(dispatch, s)
	if !v.allows(open, retain(true, true, cycleErr == nil)) {
		return "", false, cycleErr
	}
	switch context.Mode {
	case "retain":
		if _, ok := projectDispatch(s, &dispatch).next(retain(true, true, true)); !ok {
			return "", false, dispatchError(dispatch.Input.ID)
		}
		return s.Text, false, nil
	case "settle-completed":
		settle := dispatchkernel.TakeoverSettle{
			AuthRound: round,
			AuthEpoch: epoch,
			Decided:   strings.TrimSpace(decision) != "",
			Rev:       true,
			Rec:       true,
			Cycle:     true,
		}
		if _, ok := projectDispatch(s, &dispatch).next(settle); !ok {
			return "", false, dispatchError(dispatch.Input.ID)
		}
		dispatch.Settlement = &DispatchSettlement{
			Authorization: dispatch.Authorization,
			Cycle:         planCycle(s),
			CardRevision:  s.Revision,
			Decision:      decision,
			At:            tx.nowText(),
		}
		dispatch.Revision++
		settlementRaw, err := json.MarshalIndent(dispatch.Settlement, "", "  ")
		if err != nil {
			return "", false, err
		}
		if err := tx.PutDocumentNoBump(s.Entry.TaskID, dispatchPath(dispatch.Input.ID, "settlement"), append(settlementRaw, '\n')); err != nil {
			return "", false, err
		}
		if err := tx.putDispatchTx(dispatch); err != nil {
			return "", false, err
		}
		text, err := clearDispatchBinding(s.Text)
		return text, true, err
	default:
		return "", false, dispatchError(dispatch.Input.ID)
	}
}

func (tx *Tx) archiveDispatchEpochTx(d Dispatch) error {
	raw, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return tx.PutDocumentNoBump(d.Input.TaskID, dispatchPath(d.Input.ID, "execution-"+strconv.FormatUint(d.Authorization.Epoch, 10)), append(raw, '\n'))
}

package board

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func archiveSnapshot(t *testing.T, root string, s Snapshot) Snapshot {
	t.Helper()
	mustMove(t, root, s.Entry, "archived", MoveOptions{Result: "cancelled", Reason: "用户取消", Decision: "取消决定"})
	return transactionSnapshot(t, root, s.Entry.TaskID)
}

func requireArchivedFinal(t *testing.T, err error) {
	t.Helper()
	requireBoardCode(t, err, "board.archived_final")
}

func requireUnchanged(t *testing.T, root string, before Snapshot) {
	t.Helper()
	after := transactionSnapshot(t, root, before.Entry.TaskID)
	testassert.False(t, after.Revision != before.Revision || after.Text != before.Text || after.Entry.Path != before.Entry.Path || after.Entry.State != "archived", "archived card changed: %+v -> %+v", before.Entry, after.Entry)
}

func TestArchivedCardRejectsEveryMove(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := archiveSnapshot(t, root, transactionCard(t, root, "archived-moves", false))
	options := map[string]MoveOptions{"done": {Result: "completed"}, "archived": {Result: "duplicate", Reason: "重复", Decision: "重复决定", DuplicateOf: "20260101-other-task"}, "trash": {Result: "trashed", Reason: "删除", Decision: "删除决定"}}

	for _, target := range States {
		_, err := MoveWithOptions(s.Entry, root, target, options[target])
		requireArchivedFinal(t, err)
		requireUnchanged(t, root, s)
	}
	testassert.False(t, allowedMove("archived", "trash"), "archived still has an outgoing transition")
}

func TestArchivedCardRejectsDocumentUpdates(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := transactionCard(t, root, "archived-documents", true)
	testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "plan.md", Text: "计划\n", ExpectedRevision: s.Revision}))

	s = archiveSnapshot(t, root, transactionSnapshot(t, root, s.Entry.TaskID))
	for _, document := range []string{"spec.md", "plan.md", "report.md", "notes/extra.md"} {
		text := "改写\n"
		if document == "spec.md" {
			text = s.Text + "\n## NOTES\n\n后续说明\n"
		}
		err := UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: document, Text: text, ExpectedRevision: s.Revision})
		requireArchivedFinal(t, err)
		requireUnchanged(t, root, s)
	}
	testassert.Eq(t, boardReadPath(t, filepath.Join(root, s.Entry.Path, "plan.md")), "计划\n")

	for _, name := range []string{"report.md", "notes"} {
		requireNotExist(t, filepath.Join(root, s.Entry.Path, name), "%s created", name)
	}
}

func TestArchivedCardRejectsProducerStaging(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := archiveSnapshot(t, root, transactionCard(t, root, "archived-producers", true))
	id := s.Entry.TaskID
	scope := LockScope{Tasks: []string{id}, ExclusiveBoard: true}
	for name, stage := range map[string]func(*Transaction) error{
		"put":      func(tx *Transaction) error { return tx.Put(id, "reviews/run/report.md", "报告\n") },
		"bytes":    func(tx *Transaction) error { return tx.PutBytes(id, "dispatches/d/state.json", []byte("{}\n")) },
		"relocate": func(tx *Transaction) error { return tx.Relocate(id, "trash") },
	} {
		requireArchivedFinal(t, WithTransaction(root, scope, stage))
		requireUnchanged(t, root, s)
		if name == "put" {
			requireNotExist(t, filepath.Join(root, s.Entry.Path, "reviews"), "reviews created")
		}
	}
	requireArchivedFinal(t, fixtureWrite(root, s.Entry, strings.Replace(s.Text, "- WINDOW:", "- WINDOW: herdr:pane", 1)))
	requireUnchanged(t, root, s)
}

func TestArchivedCardRejectsReviewWrites(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	unpublished := archiveCard(t, root, "archived-publish")
	run := finalizedRun(t, root, archiveInput([]string{unpublished}, "archived-publish-run", "PMQA"))
	s := archiveSnapshot(t, root, transactionSnapshot(t, root, unpublished))
	_, failures, err := PublishReviewRun(root, run.RunID)
	testassert.False(t, err == nil && len(failures) == 0, "published to an archived card")

	requireUnchanged(t, root, s)

	root, ids, _ := seedGateCards(t, archiveRequirements(), "archived-receiver", "archived-peer")
	report := "Review complete.\n```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```No findings in either section.\n"
	interpreted := receiverRun(t, root, archiveInput(ids, "archived-receiver-run", "PMQA"), report)
	archived := archiveSnapshot(t, root, transactionSnapshot(t, root, ids[0]))
	peer := transactionSnapshot(t, root, ids[1])
	quote := ReviewReportQuote{StartLine: 3, EndLine: 4, Quote: "{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```No findings in either section."}
	testassert.NoErr(t, InterpretReview(root, zeroInterpretation(interpreted, quote)))

	requireUnchanged(t, root, archived)
	testassert.NoErr(t, boardStatErr(filepath.Join(root, peer.Entry.Path, filepath.FromSlash(interpretationPath(interpreted.RunID)))), "interpretation missed the live peer")
}

func TestArchivedCardRejectsDispositionsAndDispatch(t *testing.T) {
	t.Parallel()
	root, id, _ := seedGateBoard(t, "archived-disposition", archiveRequirements())
	finding := ReviewFinding{ID: "QA-1", Tier: "suggest", Text: "建议补充说明", Evidence: "spec.md:3"}
	run := gateRun(t, root, archiveInput([]string{id}, "archived-disposition-run", "PMQA"), findingsWith(nil, finding))
	s := archiveSnapshot(t, root, transactionSnapshot(t, root, id))
	d := ReviewDisposition{RecordID: "record-" + id, RunID: run.RunID, FindingID: finding.ID, BatchID: run.BatchID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: finding.Text, Status: "rejected", Basis: "原目标提交源代码与测试记录已逐项验证"}
	testassert.Err(t, SubmitReviewDisposition(root, d, s.Revision), "disposition written to an archived card")

	requireUnchanged(t, root, s)

	dispatched := archiveSnapshot(t, root, dispatchCard(t, root, "archived-dispatch"))
	testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, dispatchInput(dispatched, "archived-dispatch-one"))), "dispatch prepared for an archived card")

	requireUnchanged(t, root, dispatched)
}

func TestCoordinatorNeverWritesArchivedMember(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := coordinatorCard(t, root, "archived-member")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	s = archiveSnapshot(t, root, transactionSnapshot(t, root, s.Entry.TaskID))
	_, _ = ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, c), nil)
	requireUnchanged(t, root, s)
}

func pruneCard(t *testing.T, root, slug, group string) string {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	text := readyText(s)
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: prune", 1)
	err := WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if err := tx.Put(s.Entry.TaskID, "spec.md", text); err != nil {
			return err
		}
		return tx.Relocate(s.Entry.TaskID, "working")
	})
	testassert.NoErr(t, err)

	return s.Entry.TaskID
}

func pruneRun(t *testing.T, root, run, batch string, ids ...string) {
	t.Helper()
	input := archiveInput(ids, run, "PMQA")
	input.BatchID = batch
	publishRun(t, root, finalizedRun(t, root, input).RunID)
}

func archiveWithReport(t *testing.T, root, id string) PruneReport {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	var report PruneReport
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "archived", MoveOptions{Result: "cancelled", Reason: "用户取消", Decision: "取消决定", Pruned: &report})))

	return report
}

func reviewPath(root string, parts ...string) string {
	return control(root, append([]string{"groups", reviewControlGroup}, parts...)...)
}

func requireExists(t *testing.T, path string, want bool) {
	t.Helper()
	got := boardPathOrPrefixExists(path)
	testassert.Eq(t, got, want, "%s exists=%v", path, got)
}

func requirePrunedCheck(t *testing.T, root string, ids ...string) {
	t.Helper()
	requireNoReviewProblems(t, root, ids...)
	code, _, stderr, err := CheckBoard(root, nil, true)
	testassert.False(t, err != nil || code != 0, "check --all after prune: %d %v %v", code, stderr, err)
}

func pruneIntents(t *testing.T, root string) []string {
	t.Helper()
	var names []string
	testassert.NoErr(t, testStoreRead(root, func(r *ReadTx) error {
		paths, err := r.ListGroupDocuments(pruneControlGroup, "pending/")
		if err != nil {
			return err
		}
		for _, p := range paths {
			names = append(names, strings.TrimPrefix(p, "pending/"))
		}
		return nil
	}))

	return names
}

func TestArchivePrunesSingleCardEvidence(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := pruneCard(t, root, "prune-single", "")
	pruneRun(t, root, "prune-single-run", "prune-single-batch", id)
	input := DecisionInput{Question: "Archive this card?", Answer: "Yes", Options: []DecisionOption{}, RecordedBy: "tester", Channel: "cli"}
	var record DecisionRecord
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		var err error
		record, err = tx.RecordDecision(id, DecisionHuman, input, time.Now())
		return err
	}))

	card := transactionSnapshot(t, root, id)
	testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "report.md", Text: "报告\n", ExpectedRevision: card.Revision}))

	report := archiveWithReport(t, root, id)
	testassert.False(t, report.Err != nil || len(report.Warnings) > 0 || !slices.Equal(report.Runs, []string{"prune-single-run"}) || !slices.Equal(report.Batches, []string{"prune-single-batch"}) || report.Files == 0 || report.Bytes == 0, "report: %+v", report)

	s := transactionSnapshot(t, root, id)
	requireExists(t, filepath.Join(root, s.Entry.Path, "reviews"), false)
	requireExists(t, filepath.Join(root, s.Entry.Path, "report.md"), true)
	requireExists(t, filepath.Join(root, s.Entry.Path, decisionPath(record.ID)), true)
	records, err := Decisions(root, id)
	testassert.False(t, err != nil || len(records) != 1 || records[0].ID != record.ID, "archive removed the decision: %+v, %v", records, err)

	requireExists(t, reviewPath(root, "runs", "prune-single-run"), false)
	requireExists(t, reviewPath(root, "batches", "prune-single-batch.json"), false)
	indexes, err := ParseReviewIndexes(s.Text)
	testassert.False(t, err != nil || len(indexes) != 1, "REVIEWS index changed: %v %v", indexes, err)

	receipt, err := readPruneReceipt(root, id)
	testassert.False(t, err != nil || !slices.Equal(receipt.Runs, []string{"prune-single-run"}), "receipt: %+v %v", receipt, err)
	testassert.Len(t, pruneIntents(t, root), 0, "intents left")

	requirePrunedCheck(t, root, id)
}

func TestArchiveKeepsSharedEvidenceUntilEveryMemberIsArchived(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	a, b := pruneCard(t, root, "prune-shared-a", "20261002-prune-shared-group"), pruneCard(t, root, "prune-shared-b", "20261002-prune-shared-group")
	pruneRun(t, root, "prune-shared-run", "prune-shared-batch", a, b)
	report := archiveWithReport(t, root, a)
	testassert.False(t, report.Err != nil || !report.Empty(), "shared evidence removed early: %+v", report)

	requireExists(t, reviewPath(root, "runs", "prune-shared-run"), true)
	requireExists(t, filepath.Join(root, transactionSnapshot(t, root, a).Entry.Path, "reviews", "prune-shared-run"), true)
	requireNoReviewProblems(t, root, a, b)
	report = archiveWithReport(t, root, b)
	testassert.False(t, report.Err != nil || !slices.Equal(report.Runs, []string{"prune-shared-run"}), "report: %+v", report)

	for _, id := range []string{a, b} {
		requireExists(t, filepath.Join(root, transactionSnapshot(t, root, id).Entry.Path, "reviews"), false)
	}
	requireExists(t, reviewPath(root, "runs", "prune-shared-run"), false)
	requirePrunedCheck(t, root, a, b)
}

func writeControl(t *testing.T, path, text string) {
	t.Helper()
	boardWritePath(t, path, text)
}

func TestArchivePrunesStartDispatchAndGroupRecordsOnlyWhenGroupSettles(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	group := "20261002-prune-fixture-group"
	a, b := pruneCard(t, root, "prune-group-a", group), pruneCard(t, root, "prune-group-b", group)

	mustMove(t, root, transactionSnapshot(t, root, pruneCard(t, root, "prune-group-c", group)).Entry, "trash", MoveOptions{Result: "trashed", Reason: "删除", Decision: "删除决定"})
	start := control(root, "groups", taskStartGroup, a, "current.json")
	dispatch := control(root, "groups", dispatchRegistry, "0123456789abcdef0123456789abcdef.json")
	shared := control(root, "groups", dispatchRegistry, "fedcba9876543210fedcba9876543210.json")
	checkpoint := control(root, "groups", group, "checkpoint.json")
	writeControl(t, start, "{}\n")
	writeControl(t, dispatch, `{"task_id":"`+a+`"}`)
	writeControl(t, shared, `{"task_id":"`+b+`"}`)
	writeControl(t, checkpoint, `{"members":{"`+a+`":{},"`+b+`":{}}}`)
	report := archiveWithReport(t, root, a)
	testassert.False(t, report.Err != nil || !report.Empty(), "unsettled group pruned: %+v", report)

	for _, path := range []string{start, dispatch, shared, checkpoint} {
		requireExists(t, path, true)
	}
	report = archiveWithReport(t, root, b)
	dispatches := []string{"0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"}
	wantTasks := []string{a, b}
	slices.Sort(wantTasks)
	testassert.False(t, report.Err != nil || !slices.Equal(report.Tasks, wantTasks) || !slices.Equal(report.Dispatches, dispatches) || !slices.Equal(report.Groups, []string{group}), "report: %+v", report)

	for _, path := range []string{filepath.Dir(start), dispatch, shared, filepath.Dir(checkpoint)} {
		requireExists(t, path, false)
	}
}

func TestConcurrentArchivesPruneSharedEvidenceOnce(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	a, b := pruneCard(t, root, "prune-race-a", "20261002-prune-race-group"), pruneCard(t, root, "prune-race-b", "20261002-prune-race-group")
	pruneRun(t, root, "prune-race-run", "prune-race-batch", a, b)
	reports := make([]PruneReport, 2)
	var wg sync.WaitGroup
	for i, id := range []string{a, b} {
		wg.Go(func() { reports[i] = archiveWithReport(t, root, id) })
	}
	wg.Wait()
	removed := 0
	for _, r := range reports {
		testassert.NoErr(t, r.Err, r.Err)

		if slices.Contains(r.Runs, "prune-race-run") {
			removed++
		}
	}
	testassert.Eq(t, removed, 1, "shared run removed %d times: %+v", removed, reports)

	requireExists(t, reviewPath(root, "runs", "prune-race-run"), false)
	testassert.Len(t, pruneIntents(t, root), 0, "intents left")

	requirePrunedCheck(t, root, a, b)
}

func TestMoveReportsPruneSummary(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	id := pruneCard(t, root, "prune-cli", "")
	pruneRun(t, root, "prune-cli-run", "prune-cli-batch", id)
	var pruned PruneReport
	entry := transactionSnapshot(t, root, id).Entry
	moved, err := MoveWithOptions(entry, root, "archived", MoveOptions{Result: "cancelled", Reason: "取消", Decision: "取消决定", Pruned: &pruned})
	testassert.False(t, err != nil || moved.State != "archived", "move: %+v %v", moved, err)

	summary := strings.Join(PruneSummary(pruned), "\n")
	testassert.False(t, !strings.Contains(summary, "prune-cli-run") || !strings.Contains(summary, "prune-cli-batch") || !strings.Contains(summary, " B") && !strings.Contains(summary, "KiB"), "summary: %s", summary)
}

func TestFormatBytes(t *testing.T) {
	t.Parallel()
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1536: "1.5 KiB", 5 << 20: "5.0 MiB"} {
		testassert.Eq(t, formatBytes(n), want, "%d", n)
	}
}

func TestArchivePrunesPlanClosureAndTaskPlans(t *testing.T) {
	root := tempBoard(t)
	id := pruneCard(t, root, "prune-plan", "")
	p := gatePlan(t, root, []string{id}, archiveRequirements())
	run := gateRun(t, root, archiveInput([]string{id}, "prune-plan-run", "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))

	card := transactionSnapshot(t, root, id).Entry.Path
	controlled := []string{
		reviewPath(root, "plans", p.PlanID+".json"),
		reviewPath(root, "batches", "batch.json"),
		reviewPath(root, "closures", "batch.json"),
		reviewPath(root, "task-plans", id+".json"),
		filepath.Join(card, "reviews", "plan.json"),
		filepath.Join(card, "reviews", "batches", "batch"),
	}
	for _, path := range controlled {
		requireExists(t, path, true)
	}
	report := archiveWithReport(t, root, id)
	testassert.False(t, report.Err != nil || len(report.Warnings) > 0 || !slices.Equal(report.Plans, []string{p.PlanID}) || !slices.Equal(report.Batches, []string{"batch"}), "report: %+v", report)

	for _, path := range controlled {
		requireExists(t, path, false)
	}
	requirePrunedCheck(t, root, id)
}

func TestUnreadableCardKeepsGroupRecords(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	group := "20261002-prune-unreadable-group"
	a, b := pruneCard(t, root, "prune-unreadable-a", group), pruneCard(t, root, "prune-unreadable-b", group)
	checkpoint := control(root, "groups", group, "checkpoint.json")
	writeControl(t, checkpoint, `{"members":{"`+a+`":{}}}`)
	boardWritePath(t, filepath.Join(root, transactionSnapshot(t, root, b).Entry.Document), "# broken\n\xff\n")
	report := archiveWithReport(t, root, a)
	testassert.False(t, report.Err != nil || len(report.Groups) > 0, "report: %+v", report)

	requireExists(t, checkpoint, true)
}

func requireLinkUntouched(t *testing.T, backup, target string) {
	t.Helper()
	link, err := os.Readlink(backup)
	testassert.NoErr(t, err)
	testassert.Eq(t, link, target, "the symlink backup changed")
	testassert.Eq(t, boardReadPath(t, target), "outside\n")
}

func requireBackupGone(t *testing.T, backup string) {
	t.Helper()
	testassert.ErrIs(t, testassert.ErrOf(os.Lstat(backup)), os.ErrNotExist, "the orphan backup %s is still there", backup)
}

func TestPruneRetainsTransitiveReadersAndOnlyTheirDependencies(t *testing.T) {
	t.Parallel()
	runs := map[string]ReviewRun{
		"held":        {ReviewInput: ReviewInput{BatchID: "batch", PreviousRunID: "prior"}},
		"prior":       {ReviewInput: ReviewInput{BatchID: "absent"}},
		"sibling":     {ReviewInput: ReviewInput{BatchID: "same-plan"}},
		"independent": {ReviewInput: ReviewInput{PreviousRunID: "prior"}},
	}
	batches := map[string]ReviewBatch{"batch": {PlanID: "plan"}, "same-plan": {PlanID: "plan"}, "resolved": {PreviousBatchID: "old"}, "old": {}, "unrelated": {PreviousBatchID: "old"}}

	plans := map[string]ReviewPlan{"plan": {ResolvedBatches: []ReviewBatchResolution{{Request: ReviewBatchResolutionRequest{BatchID: "resolved"}}}}}

	for _, held := range []bool{true, false} {
		p := prunePlan{runs: map[string]bool{"held": !held, "prior": true, "sibling": true, "independent": true}, batches: map[string]bool{"batch": true, "same-plan": true, "resolved": true, "old": true, "unrelated": true}, plans: map[string]bool{"plan": true}}

		wantRuns := map[string]bool{"held": !held, "prior": !held, "sibling": !held, "independent": true}
		wantBatches := map[string]bool{"batch": !held, "same-plan": !held, "resolved": !held, "old": !held, "unrelated": true}
		for range 2 {
			retainReviewDependencies(&p, runs, batches, plans)
			testassert.False(t, !maps.Equal(p.runs, wantRuns) || !maps.Equal(p.batches, wantBatches) || !maps.Equal(p.plans, map[string]bool{"plan": !held}), "held=%v: runs %v, batches %v, plans %v", held, p.runs, p.batches, p.plans)
		}
	}
}

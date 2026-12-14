package board

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// archiveSnapshot terminates a card through the ordinary controlled move.
func archiveSnapshot(t *testing.T, root string, s Snapshot) Snapshot {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "archived", MoveOptions{Result: "cancelled", Reason: "用户取消", Decision: "取消决定"})))
	return transactionSnapshot(t, root, s.Entry.TaskID)
}

func requireArchivedFinal(t *testing.T, err error) {
	t.Helper()
	var ke *Error
	testassert.False(t, !errors.As(err, &ke) || ke.Code != "board.archived_final", "want board.archived_final, got %v", err)
}

// requireUnchanged proves a rejected write left no side effect on the card.
func requireUnchanged(t *testing.T, root string, before Snapshot) {
	t.Helper()
	after := transactionSnapshot(t, root, before.Entry.TaskID)
	testassert.False(t, after.Revision != before.Revision || after.Text != before.Text || after.Entry.Path != before.Entry.Path || after.Entry.State != "archived", "archived card changed: %+v -> %+v", before.Entry, after.Entry)
	pending, err := os.ReadDir(control(root, "operations", "pending"))
	testassert.False(t, err != nil || len(pending) != 0, "pending operations left: %v %v", pending, err)
}

func TestArchivedCardRejectsEveryMove(t *testing.T) {
	root := tempBoard(t)
	s := archiveSnapshot(t, root, transactionCard(t, root, "archived-moves", false))
	options := map[string]MoveOptions{
		"done":     {Result: "completed"},
		"archived": {Result: "duplicate", Reason: "重复", Decision: "重复决定", DuplicateOf: "20260101-other-task"},
		"trash":    {Result: "trashed", Reason: "删除", Decision: "删除决定"},
	}
	for _, target := range States {
		_, err := MoveWithOptions(s.Entry, root, target, options[target])
		requireArchivedFinal(t, err)
		requireUnchanged(t, root, s)
	}
	testassert.False(t, allowedMove("archived", "trash"), "archived still has an outgoing transition")
}

func TestArchivedCardRejectsDocumentUpdates(t *testing.T) {
	root := tempBoard(t)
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
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(s.Entry.Path, "plan.md")), "计划\n")
	for _, name := range []string{"report.md", "notes"} {
		if _, err := os.Stat(filepath.Join(s.Entry.Path, name)); !os.IsNotExist(err) {
			t.Fatalf("%s created: %v", name, err)
		}
	}
}

// Producers (review, disposition, dispatch, window and session write-back)
// all stage card files through these primitives.
func TestArchivedCardRejectsProducerStaging(t *testing.T) {
	root := tempBoard(t)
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
			if _, err := os.Stat(filepath.Join(s.Entry.Path, "reviews")); !os.IsNotExist(err) {
				t.Fatalf("reviews created: %v", err)
			}
		}
	}
	text := strings.Replace(s.Text, "- WINDOW:", "- WINDOW: herdr:pane", 1)
	requireArchivedFinal(t, fixtureWrite(root, s.Entry, text))
	requireUnchanged(t, root, s)
}

func TestArchivedCardRejectsReviewWrites(t *testing.T) {
	root := tempBoard(t)
	unpublished := archiveCard(t, root, "archived-publish")
	run := finalizedRun(t, root, archiveInput([]string{unpublished}, "archived-publish-run", "PMQA"))
	s := archiveSnapshot(t, root, transactionSnapshot(t, root, unpublished))
	if _, failures, err := PublishReviewRun(root, run.RunID); err == nil && len(failures) == 0 {
		t.Fatal("published to an archived card")
	}
	requireUnchanged(t, root, s)

	root = tempBoard(t)
	ids := []string{gateCard(t, root, "archived-receiver"), gateCard(t, root, "archived-peer")}
	gatePlan(t, root, ids, archiveRequirements())
	report := "Review complete.\n```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```No findings in either section.\n"
	interpreted := receiverRun(t, root, archiveInput(ids, "archived-receiver-run", "PMQA"), report)
	archived := archiveSnapshot(t, root, transactionSnapshot(t, root, ids[0]))
	peer := transactionSnapshot(t, root, ids[1])
	quote := ReviewReportQuote{StartLine: 3, EndLine: 4, Quote: "{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```No findings in either section."}
	testassert.NoErr(t, InterpretReview(root, zeroInterpretation(interpreted, quote)))
	requireUnchanged(t, root, archived)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(peer.Entry.Path, filepath.FromSlash(interpretationPath(interpreted.RunID))))), "interpretation missed the live peer")
}

func TestArchivedCardRejectsDispositionsAndDispatch(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "archived-disposition")
	gatePlan(t, root, []string{id}, archiveRequirements())
	finding := ReviewFinding{ID: "QA-1", Tier: "suggest", Text: "建议补充说明", Evidence: "spec.md:3"}
	run := gateRun(t, root, archiveInput([]string{id}, "archived-disposition-run", "PMQA"), ReviewFindings{Findings: []ReviewFinding{}, NonBlocking: []ReviewFinding{finding}})
	s := archiveSnapshot(t, root, transactionSnapshot(t, root, id))
	d := ReviewDisposition{RecordID: "record-" + id, RunID: run.RunID, FindingID: finding.ID, BatchID: run.BatchID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: finding.Text, Status: "rejected", Basis: "原目标提交源代码与测试记录已逐项验证"}
	testassert.Err(t, SubmitReviewDisposition(root, d, s.Revision), "disposition written to an archived card")
	requireUnchanged(t, root, s)

	dispatched := archiveSnapshot(t, root, dispatchCard(t, root, "archived-dispatch"))
	testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, dispatchInput(dispatched, "archived-dispatch-one"))), "dispatch prepared for an archived card")
	requireUnchanged(t, root, dispatched)
}

// The coordinator writes only its group checkpoint; observing an archived
// member must never stage a card write.
func TestCoordinatorNeverWritesArchivedMember(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "archived-member")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	s = archiveSnapshot(t, root, transactionSnapshot(t, root, s.Entry.TaskID))
	_, _ = ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil)
	requireUnchanged(t, root, s)
}

func TestInitRecoversInterruptedArchiveMove(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "archived-recovery", false)
	id := s.Entry.TaskID
	text, err := moveMetadata(s.Text, "backlog", "archived", MoveOptions{Result: "cancelled", Reason: "取消", Decision: "取消决定"})
	testassert.NoErr(t, err)
	stop := errors.New("interrupted")
	err = withTransactionCheckpoint(nil, root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(at string) error {
		if at == "prepared" {
			return stop
		}
		return nil
	}, func(tx *Transaction) error {
		if e := tx.Put(id, "spec.md", text); e != nil {
			return e
		}
		return tx.Relocate(id, "archived")
	})
	testassert.ErrIs(t, err, stop, "interruption")
	testassert.Err(t, testassert.ErrOf(ReadSnapshot(root, id)), "reader ignored the pending archive move")
	testassert.NoErr(t, RecoverTransactions(root))
	recovered := transactionSnapshot(t, root, id)
	if recovered.Entry.State != "archived" || MetadataFrom(recovered.Text, FieldResult) != "cancelled" {
		t.Fatalf("recovery result: %s %q", recovered.Entry.State, MetadataFrom(recovered.Text, FieldResult))
	}
	_, err = MoveWithOptions(recovered.Entry, root, "trash", MoveOptions{Result: "trashed", Reason: "删除", Decision: "删除决定"})
	requireArchivedFinal(t, err)
}

// pruneCard creates a working directory card, optionally in a task group.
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
	_, err := os.Lstat(path)
	testassert.False(t, want && err != nil || !want && !os.IsNotExist(err), "%s exists=%v: %v", path, !want, err)
}

func requirePrunedCheck(t *testing.T, root string, ids ...string) {
	t.Helper()
	if problems, err := CheckReviewEvidence(root, ids); err != nil || len(problems) > 0 {
		t.Fatalf("check after prune: %v %+v", err, problems)
	}
	if code, _, stderr, err := CheckBoard(root, nil, true); err != nil || code != 0 {
		t.Fatalf("check --all after prune: %d %v %v", code, stderr, err)
	}
}

func pruneIntents(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(control(root, "groups", pruneControlGroup, "pending"))
	if os.IsNotExist(err) {
		return nil
	}
	testassert.NoErr(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestArchivePrunesSingleCardEvidence(t *testing.T) {
	root := tempBoard(t)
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
	requireExists(t, filepath.Join(s.Entry.Path, "reviews"), false)
	requireExists(t, filepath.Join(s.Entry.Path, "report.md"), true)
	requireExists(t, filepath.Join(s.Entry.Path, decisionPath(record.ID)), true)
	if records, err := Decisions(root, id); err != nil || len(records) != 1 || records[0].ID != record.ID {
		t.Fatalf("archive removed the decision: %+v, %v", records, err)
	}
	requireExists(t, reviewPath(root, "runs", "prune-single-run"), false)
	requireExists(t, reviewPath(root, "batches", "prune-single-batch.json"), false)
	if indexes, err := ParseReviewIndexes(s.Text); err != nil || len(indexes) != 1 {
		t.Fatalf("REVIEWS index changed: %v %v", indexes, err)
	}
	receipt, err := readPruneReceipt(root, id)
	testassert.False(t, err != nil || !slices.Equal(receipt.Runs, []string{"prune-single-run"}), "receipt: %+v %v", receipt, err)
	if intents := pruneIntents(t, root); len(intents) != 0 {
		t.Fatalf("intents left: %v", intents)
	}
	requirePrunedCheck(t, root, id)
}

func TestArchiveKeepsSharedEvidenceUntilEveryMemberIsArchived(t *testing.T) {
	root := tempBoard(t)
	a, b := pruneCard(t, root, "prune-shared-a", "20261002-prune-shared-group"), pruneCard(t, root, "prune-shared-b", "20261002-prune-shared-group")
	pruneRun(t, root, "prune-shared-run", "prune-shared-batch", a, b)
	if report := archiveWithReport(t, root, a); report.Err != nil || !report.Empty() {
		t.Fatalf("shared evidence removed early: %+v", report)
	}
	requireExists(t, reviewPath(root, "runs", "prune-shared-run"), true)
	requireExists(t, filepath.Join(transactionSnapshot(t, root, a).Entry.Path, "reviews", "prune-shared-run"), true)
	if problems, err := CheckReviewEvidence(root, []string{a, b}); err != nil || len(problems) > 0 {
		t.Fatalf("live member evidence broken: %v %+v", err, problems)
	}
	report := archiveWithReport(t, root, b)
	testassert.False(t, report.Err != nil || !slices.Equal(report.Runs, []string{"prune-shared-run"}), "report: %+v", report)
	for _, id := range []string{a, b} {
		requireExists(t, filepath.Join(transactionSnapshot(t, root, id).Entry.Path, "reviews"), false)
	}
	requireExists(t, reviewPath(root, "runs", "prune-shared-run"), false)
	requirePrunedCheck(t, root, a, b)
}

// writeControl creates a synthetic control record the pruner must classify.
func writeControl(t *testing.T, path, text string) {
	t.Helper()
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o700))
	testassert.NoErr(t, os.WriteFile(path, []byte(text), 0o600))
}

func TestArchivePrunesStartDispatchAndGroupRecordsOnlyWhenGroupSettles(t *testing.T) {
	root := tempBoard(t)
	group := "20261002-prune-fixture-group"
	a, b := pruneCard(t, root, "prune-group-a", group), pruneCard(t, root, "prune-group-b", group)
	// A trashed member can never move again, so it does not hold the group open.
	dropped := transactionSnapshot(t, root, pruneCard(t, root, "prune-group-c", group))
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(dropped.Entry, root, "trash", MoveOptions{Result: "trashed", Reason: "删除", Decision: "删除决定"})))
	start := control(root, "groups", taskStartGroup, a, "current.json")
	dispatch := control(root, "groups", dispatchRegistry, "0123456789abcdef0123456789abcdef.json")
	shared := control(root, "groups", dispatchRegistry, "fedcba9876543210fedcba9876543210.json")
	checkpoint := control(root, "groups", group, "checkpoint.json")
	writeControl(t, start, "{}\n")
	writeControl(t, dispatch, `{"task_id":"`+a+`"}`)
	writeControl(t, shared, `{"task_id":"`+b+`"}`)
	writeControl(t, checkpoint, `{"members":{"`+a+`":{},"`+b+`":{}}}`)
	if report := archiveWithReport(t, root, a); report.Err != nil || !report.Empty() {
		t.Fatalf("unsettled group pruned: %+v", report)
	}
	for _, path := range []string{start, dispatch, shared, checkpoint} {
		requireExists(t, path, true)
	}
	report := archiveWithReport(t, root, b)
	dispatches := []string{"0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"}
	testassert.False(t, report.Err != nil || !slices.Equal(report.Tasks, []string{a}) || !slices.Equal(report.Dispatches, dispatches) || !slices.Equal(report.Groups, []string{group}), "report: %+v", report)
	for _, path := range []string{filepath.Dir(start), dispatch, shared, filepath.Dir(checkpoint)} {
		requireExists(t, path, false)
	}
}

func TestArchivePruneLeavesUnlistedAndUntrustedData(t *testing.T) {
	root := tempBoard(t)
	id := pruneCard(t, root, "prune-keep", "")
	pruneRun(t, root, "prune-keep-run", "prune-keep-batch", id)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	writeControl(t, outside, "keep")
	kept := []string{
		control(root, "versions", id+".json"),
		control(root, "issue-results", "v1", "state.json"),
		reviewPath(root, "unknown-kind", "x.json"),
		control(root, "groups", taskStartGroup, "not-a-task", "current.json"),
	}
	for _, path := range kept[1:] {
		writeControl(t, path, "{}\n")
	}
	evil := control(root, "groups", dispatchRegistry, "abcdefabcdefabcdefabcdefabcdefab.json")
	writeControl(t, evil, `{"task_id":"../../`+filepath.Base(filepath.Dir(outside))+`"}`)
	kept = append(kept, evil)
	forged := reviewPath(root, "runs", "forged-run", "run.json")
	writeControl(t, forged, `{"run_id":"forged-run","phase":"finalized","task_ids":["../escape"],"published":{"../escape":true}}`)
	kept = append(kept, forged)
	report := archiveWithReport(t, root, id)
	testassert.NoErr(t, report.Err, report.Err)
	for _, want := range []string{"../escape", "not-a-task", "../../"} {
		testassert.True(t, slices.ContainsFunc(report.Warnings, func(w string) bool { return strings.Contains(w, want) }), "no warning for %s: %v", want, report.Warnings)
	}
	for _, path := range append(kept, outside) {
		requireExists(t, path, true)
	}
	requireExists(t, reviewPath(root, "runs", "prune-keep-run"), false)
}

func TestArchivePruneRefusesLinksAndResumes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	root := tempBoard(t)
	id := pruneCard(t, root, "prune-link", "")
	pruneRun(t, root, "prune-link-run", "prune-link-batch", id)
	target := filepath.Join(t.TempDir(), "victim.txt")
	writeControl(t, target, "keep")
	link := reviewPath(root, "runs", "prune-link-run", "inputs", "link")
	testassert.NoErr(t, os.Symlink(target, link))
	s := transactionSnapshot(t, root, id)
	var report PruneReport
	moved, err := MoveWithOptions(s.Entry, root, "archived", MoveOptions{Result: "cancelled", Reason: "取消", Decision: "取消决定", Pruned: &report})
	testassert.False(t, err != nil || moved.State != "archived" || report.Err == nil, "cleanup failure must keep the archive: %v %+v", err, report)
	requireExists(t, target, true)
	requireExists(t, reviewPath(root, "runs", "prune-link-run", "run.json"), true)
	requireExists(t, reviewPath(root, "runs", "prune-link-run", "inputs"), true)
	if intents := pruneIntents(t, root); !slices.Equal(intents, []string{id + ".json"}) {
		t.Fatalf("intent not kept: %v", intents)
	}
	requirePrunedCheck(t, root, id)
	if err = os.Remove(link); err != nil {
		t.Fatal(err)
	}
	var pruned PruneReport
	if _, _, _, _, err := InitBoardWithOptions("", InitOptions{Pruned: &pruned}); err != nil {
		t.Fatalf("init: %v", err)
	} else if summary := strings.Join(PruneSummary(pruned), "\n"); !strings.Contains(summary, "prune-link-run") {
		t.Fatalf("init summary: %s", summary)
	}
	requireExists(t, reviewPath(root, "runs", "prune-link-run"), false)
	if intents := pruneIntents(t, root); len(intents) != 0 {
		t.Fatalf("intent left: %v", intents)
	}
	if pruned, err = PruneArchived(root); err != nil || !pruned.Empty() {
		t.Fatalf("second round: %+v %v", pruned, err)
	}
	requirePrunedCheck(t, root, id)
}

// Cards archived by an older binary carry no intent; init backfills them.
func TestInitBackfillsCardsArchivedBeforeUpgrade(t *testing.T) {
	root := tempBoard(t)
	id := pruneCard(t, root, "prune-backfill", "")
	pruneRun(t, root, "prune-backfill-run", "prune-backfill-batch", id)
	s := transactionSnapshot(t, root, id)
	text, err := moveMetadata(s.Text, "working", "archived", MoveOptions{Result: "cancelled", Reason: "取消", Decision: "取消决定"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if e := tx.Put(id, "spec.md", text); e != nil {
			return e
		}
		return tx.Relocate(id, "archived")
	}))
	requireExists(t, reviewPath(root, "runs", "prune-backfill-run"), true)
	var first, second PruneReport
	if _, _, _, _, err = InitBoardWithOptions("", InitOptions{Pruned: &first}); err != nil || first.Err != nil || !slices.Equal(first.Runs, []string{"prune-backfill-run"}) {
		t.Fatalf("backfill: %+v %v", first, err)
	}
	if _, _, _, _, err = InitBoardWithOptions("", InitOptions{Pruned: &second}); err != nil || !second.Empty() {
		t.Fatalf("second init: %+v %v", second, err)
	}
	requirePrunedCheck(t, root, id)
}

func TestConcurrentArchivesPruneSharedEvidenceOnce(t *testing.T) {
	root := tempBoard(t)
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
	if intents := pruneIntents(t, root); len(intents) != 0 {
		t.Fatalf("intents left: %v", intents)
	}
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

func TestArchivePrunesUnfinishedRunsUnlessAGateHoldsThem(t *testing.T) {
	root := tempBoard(t)
	id := pruneCard(t, root, "prune-unfinished", "")
	for _, run := range []string{"prune-unfinished-run", "prune-busy-run"} {
		input := archiveInput([]string{id}, run, "PMQA")
		input.BatchID = run + "-batch"
		testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRun(root, input, archiveRequirements(), nil, archiveOriginals(), "test")))
	}
	f, err := fs.OpenLockFile(root, control(root, "locks", "review-run-prune-busy-run.lock"))
	testassert.NoErr(t, err)
	lock, err := fs.LockExclusive(f)
	testassert.NoErr(t, err)
	report := archiveWithReport(t, root, id)
	testassert.False(t, report.Err != nil || !slices.Equal(report.Runs, []string{"prune-unfinished-run"}), "report: %+v", report)
	testassert.True(t, slices.ContainsFunc(report.Warnings, func(w string) bool { return strings.Contains(w, "prune-busy-run") }), "busy run not reported: %v", report.Warnings)
	requireExists(t, reviewPath(root, "runs", "prune-unfinished-run"), false)
	requireExists(t, reviewPath(root, "runs", "prune-busy-run"), true)
	requireExists(t, reviewPath(root, "batches", "prune-busy-run-batch.json"), true)
	if err = errors.Join(lock.Unlock(), f.Close()); err != nil {
		t.Fatal(err)
	}
	if next, err := PruneArchived(root); err != nil || !slices.Equal(next.Runs, []string{"prune-busy-run"}) {
		t.Fatalf("released run: %+v %v", next, err)
	}
	requirePrunedCheck(t, root, id)
}

func TestUnreadableCardKeepsGroupRecords(t *testing.T) {
	root := tempBoard(t)
	group := "20261002-prune-unreadable-group"
	a, b := pruneCard(t, root, "prune-unreadable-a", group), pruneCard(t, root, "prune-unreadable-b", group)
	checkpoint := control(root, "groups", group, "checkpoint.json")
	writeControl(t, checkpoint, `{"members":{"`+a+`":{}}}`)
	testassert.NoErr(t, os.WriteFile(transactionSnapshot(t, root, b).Entry.Document, []byte("# broken\n\xff\n"), 0o600))
	report := archiveWithReport(t, root, a)
	testassert.False(t, report.Err != nil || len(report.Groups) > 0, "report: %+v", report)
	requireExists(t, checkpoint, true)
	testassert.True(t, slices.ContainsFunc(report.Warnings, func(w string) bool { return strings.Contains(w, b) }), "unreadable card not reported: %v", report.Warnings)
}

func TestRemovePathRefusesUnsafeTreeBeforeDeleting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	requireRemovePathRefuses(t, func(dir string) error {
		return os.Symlink(filepath.Join(t.TempDir(), "victim"), filepath.Join(dir, "inputs", "link"))
	})
}

// requireRemovePathRefuses builds a run-like tree, adds an unsafe entry with
// addUnsafe, and requires removePath to refuse it without deleting anything.
// Listing order is filesystem-dependent and cannot be forced. Creating the
// unsafe entry first puts it last on tmpfs, which lists newest first, and 64
// siblings make it all but certain that a hashed listing also reaches a
// regular file before it, so an order-dependent removal fails this check.
func requireRemovePathRefuses(t *testing.T, addUnsafe func(dir string) error) {
	t.Helper()
	root := tempBoard(t)
	dir := reviewPath(root, "runs", "remove-unsafe")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(dir, "inputs"), 0o700))
	testassert.NoErr(t, addUnsafe(dir))
	var paths []string
	for i := range 64 {
		path := filepath.Join(dir, fmt.Sprintf("f%02d.json", i))
		writeControl(t, path, "{}\n")
		paths = append(paths, path)
	}
	nested := filepath.Join(dir, "inputs", "input.json")
	writeControl(t, nested, "{}\n")
	paths = append(paths, nested)
	files, bytes, err := removePath(root, dir, true)
	testassert.False(t, err == nil || files != 0 || bytes != 0, "unsafe tree must be refused untouched: %d %d %v", files, bytes, err)
	for _, path := range paths {
		requireExists(t, path, true)
	}
}

// linkBackup puts a symlink to a file outside the board in place of the
// backup of id and returns the backup path and the link target. A platform
// that cannot create the link skips the test.
func linkBackup(t *testing.T, root, id string) (backup, target string) {
	t.Helper()
	target = filepath.Join(t.TempDir(), "target.json")
	testassert.NoErr(t, os.WriteFile(target, []byte("outside\n"), 0o600))
	testassert.NoErr(t, ensurePruneDir(root, "compaction-backups"))
	backup = compactionBackupPath(root, id)
	// Windows needs SeCreateSymbolicLinkPrivilege or developer mode.
	if err := os.Symlink(target, backup); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	return backup, target
}

// orphanBackup writes the backup of a run that never existed: the state a
// round interrupted after it removed the run and before its backup leaves.
func orphanBackup(t *testing.T, root, id string) string {
	t.Helper()
	testassert.NoErr(t, ensurePruneDir(root, "compaction-backups"))
	backup := compactionBackupPath(root, id)
	testassert.NoErr(t, os.WriteFile(backup, []byte("{}\n"), 0o600))
	return backup
}

func requireLinkUntouched(t *testing.T, backup, target string) {
	t.Helper()
	if link, err := os.Readlink(backup); err != nil || link != target {
		t.Fatalf("the symlink backup changed: %q %v", link, err)
	}
	testassert.Eq(t, testkit.ReadFile(t, target), "outside\n")
}

func requireBackupGone(t *testing.T, backup string) {
	t.Helper()
	testassert.ErrIs(t, testassert.ErrOf(os.Lstat(backup)), os.ErrNotExist, "the orphan backup %s is still there", backup)
}

// An orphan backup beside a symlink backup of a run that still exists goes in
// the same round. Only the linked run stays, the link and its target are left
// alone, an unrelated batch still goes, and once the link is gone the next
// round removes the linked run as well.
func TestArchivePruneSettlesAnOrphanBesideASymlinkBackup(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	a := f.compactedRun(t, "backup-orphan-link-a")
	c := f.settledRun(t, "backup-orphan-link-c")
	f.archive(t)
	linked, target := linkBackup(t, f.root, a.RunID)
	orphan := orphanBackup(t, f.root, "backup-orphan-link-b-run")

	_, err := PruneArchived(f.root)
	requireBackupGone(t, orphan)
	requireRunPruned(t, f.root, a, false)
	requireReceipt(t, f.root, a)
	requireRunPruned(t, f.root, c, true)
	testassert.ErrContains(t, err, linked, "want the error of %s", linked)
	requireLinkUntouched(t, linked, target)
	testassert.NoErr(t, os.Remove(linked))
	testassert.NoErr(t, testassert.ErrOf(PruneArchived(f.root)), "prune after removing the link")
	requireRunPruned(t, f.root, a, true)
}

// An orphan backup beside a symlink backup of a run that never existed goes
// in the same round; the link is reported and left alone.
func TestArchivePruneSettlesAnOrphanBesideTheSymlinkBackupOfAGoneRun(t *testing.T) {
	root := tempBoard(t)
	linked, target := linkBackup(t, root, "backup-gone-link-a-run")
	orphan := orphanBackup(t, root, "backup-gone-link-b-run")

	_, err := PruneArchived(root)
	requireBackupGone(t, orphan)
	testassert.ErrContains(t, err, linked, "want the error of %s", linked)
	requireLinkUntouched(t, linked, target)
}

// A symlink backup keeps its run while runs/<run>/ is still there, even when
// its run.json is missing: the run is not known to be gone, so nothing it
// reads is removed.
func TestArchivePruneKeepsTheRunDirectoryOfASymlinkBackup(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	a := f.compactedRun(t, "backup-link-norun-a")
	f.archive(t)
	linked, target := linkBackup(t, f.root, a.RunID)
	testassert.NoErr(t, os.Remove(reviewPath(f.root, "runs", a.RunID, "run.json")))

	_, err := PruneArchived(f.root)
	testassert.ErrContains(t, err, linked, "want the error of %s", linked)
	requireExists(t, reviewPath(f.root, "runs", a.RunID), true)
	requireExists(t, reviewPath(f.root, "batches", a.BatchID+".json"), true)
	requireExists(t, reviewPath(f.root, "plans", "plan-"+a.RunID+".json"), true)
	requireLinkUntouched(t, linked, target)
}

// A link in compaction-backups/ under a name that is no backup is reported as
// well; the orphan backup beside it still goes and the link stays.
func TestArchivePruneReportsALinkThatIsNoBackup(t *testing.T) {
	root := tempBoard(t)
	orphan := orphanBackup(t, root, "backup-stray-link-b-run")
	target := filepath.Join(t.TempDir(), "target.json")
	testassert.NoErr(t, os.WriteFile(target, []byte("outside\n"), 0o600))
	stray := filepath.Join(filepath.Dir(orphan), "restore-link")
	// Windows needs SeCreateSymbolicLinkPrivilege or developer mode.
	if err := os.Symlink(target, stray); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	_, err := PruneArchived(root)
	requireBackupGone(t, orphan)
	testassert.ErrContains(t, err, stray, "want the error of %s", stray)
	requireLinkUntouched(t, stray, target)
}

func TestPruneRetainsTransitiveReadersAndOnlyTheirDependencies(t *testing.T) {
	runs := map[string]ReviewRun{
		"held":        {ReviewInput: ReviewInput{BatchID: "batch", PreviousRunID: "prior"}},
		"prior":       {ReviewInput: ReviewInput{BatchID: "absent"}},
		"sibling":     {ReviewInput: ReviewInput{BatchID: "same-plan"}},
		"independent": {ReviewInput: ReviewInput{PreviousRunID: "prior"}},
	}
	batches := map[string]ReviewBatch{
		"batch": {PlanID: "plan"}, "same-plan": {PlanID: "plan"},
		"resolved": {PreviousBatchID: "old"}, "old": {},
		"unrelated": {PreviousBatchID: "old"},
	}
	plans := map[string]ReviewPlan{
		"plan": {ResolvedBatches: []ReviewBatchResolution{{Request: ReviewBatchResolutionRequest{BatchID: "resolved"}}}},
	}
	for _, held := range []bool{true, false} {
		p := prunePlan{
			runs:    map[string]bool{"held": !held, "prior": true, "sibling": true, "independent": true},
			batches: map[string]bool{"batch": true, "same-plan": true, "resolved": true, "old": true, "unrelated": true},
			plans:   map[string]bool{"plan": true},
		}
		wantRuns := map[string]bool{"held": !held, "prior": !held, "sibling": !held, "independent": true}
		wantBatches := map[string]bool{"batch": !held, "same-plan": !held, "resolved": !held, "old": !held, "unrelated": true}
		for range 2 {
			retainReviewDependencies(&p, runs, batches, plans)
			testassert.False(t, !maps.Equal(p.runs, wantRuns) || !maps.Equal(p.batches, wantBatches) || !maps.Equal(p.plans, map[string]bool{"plan": !held}), "held=%v: runs %v, batches %v, plans %v", held, p.runs, p.batches, p.plans)
		}
	}
}

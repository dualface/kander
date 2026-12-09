package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
)

func archiveCard(t *testing.T, root, slug string) string {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	text := readyText(s)
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: 20260907-evidence-group", 1)
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: evidence", 1)
	err := WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if err := tx.Put(s.Entry.TaskID, "spec.md", text); err != nil {
			return err
		}
		return tx.Relocate(s.Entry.TaskID, "working")
	})
	if err != nil {
		t.Fatal(err)
	}
	return s.Entry.TaskID
}
func archiveInput(ids []string, run, role string) ReviewInput {
	return ReviewInput{RunID: run, BatchID: "batch", TaskIDs: ids, Role: role, Reviewer: "codex", Model: "model", Effort: "high", CWD: "/repo", Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), ReportLanguage: "en"}
}
func archiveRequirements() map[string]string {
	return map[string]string{"PMQA": "required", "Security": "N/A: project"}
}
func archiveOriginals() map[string][]byte {
	return map[string][]byte{"task-context.md": []byte("原任务\r\n"), "review-context.md": []byte("前轮原文\n")}
}
func finalizedRun(t *testing.T, root string, input ReviewInput) ReviewRun {
	t.Helper()
	run, fresh, err := PrepareReviewRun(root, input, archiveRequirements(), nil, archiveOriginals(), "test")
	if err != nil || !fresh {
		t.Fatalf("prepare %v %v", fresh, err)
	}
	run.LaunchStatus = "started"
	run.ExecutionStatus = "ok"
	run.ExitCode = 0
	run, err = FinalizeReviewRun(root, run, []byte("PASS\n"))
	if err != nil {
		t.Fatal(err)
	}
	return run
}
func publishRun(t *testing.T, root, id string) ReviewRun {
	t.Helper()
	run, failures, err := PublishReviewRun(root, id)
	if err != nil || len(failures) > 0 {
		t.Fatalf("publish %v %v", err, failures)
	}
	return run
}
func TestReviewPublishFollowsMoveAndPreservesConcurrentBody(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-move")
	run := finalizedRun(t, root, archiveInput([]string{id}, "pm-run", "PMQA"))
	s := transactionSnapshot(t, root, id)
	if _, err := MoveEntry(s.Entry, root, "review"); err != nil {
		t.Fatal(err)
	}
	s = transactionSnapshot(t, root, id)
	updateSnapshot(t, root, s, s.Text+"\n## NOTE\n\n执行端新记录\n")
	publishRun(t, root, run.RunID)
	s = transactionSnapshot(t, root, id)
	if !strings.Contains(s.Text, "执行端新记录") || s.Entry.State != "review" {
		t.Fatal(s.Text)
	}
	if _, err := os.Stat(filepath.Join(root, "working", id)); !os.IsNotExist(err) {
		t.Fatal("old card recreated")
	}
	if err := ReviewPublicationComplete(root, run.RunID); err != nil {
		t.Fatal(err)
	}
	problems, err := CheckReviewEvidence(root, []string{id})
	if err != nil || len(problems) > 0 {
		t.Fatalf("%v %v", problems, err)
	}
	indexes, err := ParseReviewIndexes(s.Text)
	if err != nil || len(indexes) != 1 {
		t.Fatalf("%v %v", indexes, err)
	}
}
func TestReviewRunIdentityAndFrozenLanguage(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-identity")
	input := archiveInput([]string{id, id}, "stable-run", "PMQA")
	run := finalizedRun(t, root, input)
	publishRun(t, root, run.RunID)
	if run.ReportLanguage != "zh-CN" {
		t.Fatal(run.ReportLanguage)
	}
	input.ReportLanguage = "ja"
	retry, fresh, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "changed-version")
	if err != nil || fresh || retry.ReportLanguage != "zh-CN" {
		t.Fatalf("%v %v %+v", fresh, err, retry)
	}
	input.Commit = strings.Repeat("c", 40)
	if _, _, err = PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test"); err == nil {
		t.Fatal("different target reused ID")
	}
	input.Commit = run.Commit
	changed := archiveOriginals()
	changed["task-context.md"] = []byte("changed")
	if _, _, err = PrepareReviewRun(root, input, nil, nil, changed, "test"); err == nil {
		t.Fatal("different bytes reused ID")
	}
	publishRun(t, root, run.RunID)
	s := transactionSnapshot(t, root, id)
	indexes, _ := ParseReviewIndexes(s.Text)
	if len(indexes) != 1 {
		t.Fatal(indexes)
	}
}
func TestReviewParallelRolesAndSameRunPublication(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-parallel")
	pm := finalizedRun(t, root, archiveInput([]string{id}, "pm", "PMQA"))
	qa := finalizedRun(t, root, archiveInput([]string{id}, "qa", "PMQA"))
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for _, runID := range []string{pm.RunID, qa.RunID, pm.RunID, qa.RunID} {
		wg.Add(1)
		go func(runID string) {
			defer wg.Done()
			_, failures, err := PublishReviewRun(root, runID)
			if err != nil {
				errs <- err
			}
			for _, e := range failures {
				errs <- e
			}
		}(runID)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	s := transactionSnapshot(t, root, id)
	indexes, err := ParseReviewIndexes(s.Text)
	if err != nil || len(indexes) != 2 {
		t.Fatalf("%v %v", indexes, err)
	}
}
func TestReviewPartialPublicationAndRetry(t *testing.T) {
	root := tempBoard(t)
	a := archiveCard(t, root, "archive-a")
	b := archiveCard(t, root, "archive-b")
	run := finalizedRun(t, root, archiveInput([]string{a, b}, "partial", "PMQA"))
	s := transactionSnapshot(t, root, b)
	if err := os.WriteFile(filepath.Join(s.Entry.Path, "reviews"), []byte("obstruction"), 0600); err != nil {
		t.Fatal(err)
	}
	result, failures, err := PublishReviewRun(root, run.RunID)
	if err != nil || len(failures) != 1 || !result.Published[a] || result.Published[b] {
		t.Fatalf("%+v %v %v", result, failures, err)
	}
	if err = ReviewPublicationComplete(root, run.RunID); err == nil {
		t.Fatal("partial accepted")
	}
	before := transactionSnapshot(t, root, a)
	if err = os.Remove(filepath.Join(s.Entry.Path, "reviews")); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(before.Entry.Path, "reviews", run.RunID, "manifest.json")
	original, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(manifest, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = PublishReviewRunAtomic(root, run.RunID); err == nil || !strings.Contains(err.Error(), "manifest conflict") {
		t.Fatalf("atomic retry with a damaged published copy: %v", err)
	}
	pending, err := ReadReviewRun(root, run.RunID)
	if err != nil || !pending.Published[a] || pending.Published[b] || transactionSnapshot(t, root, b).Revision != s.Revision {
		t.Fatalf("failed retry changed the publication: %+v, %v", pending.Published, err)
	}
	if err = os.WriteFile(manifest, original, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = PublishReviewRunAtomic(root, run.RunID); err != nil {
		t.Fatal(err)
	}
	after := transactionSnapshot(t, root, a)
	if before.Revision != after.Revision || before.Text != after.Text {
		t.Fatal("published card rewritten")
	}
	if err = ReviewPublicationComplete(root, run.RunID); err != nil {
		t.Fatal(err)
	}
}
func TestReviewBinaryOriginalsSurviveJournal(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-binary")
	input := archiveInput([]string{id}, "binary", "PMQA")
	run, _, err := PrepareReviewRun(root, input, archiveRequirements(), nil, archiveOriginals(), "test")
	if err != nil {
		t.Fatal(err)
	}
	stage, err := ReviewStaging(root, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte{0xff, 0xfe, 0, 1, '\n'}
	if err = fs.WriteTextAtomic(stage, filepath.Join(stage, "output.raw"), string(raw), true); err != nil {
		t.Fatal(err)
	}
	run.ExecutionStatus = "failed"
	run.FailureReason = "invalid output"
	run.ExitCode = 1
	run.LaunchStatus = "started"
	run, err = FinalizeReviewRun(root, run, nil)
	if err != nil {
		t.Fatal(err)
	}
	publishRun(t, root, run.RunID)
	s := transactionSnapshot(t, root, id)
	data, err := os.ReadFile(filepath.Join(s.Entry.Path, "reviews", run.RunID, "output.raw"))
	if err != nil || !reflect.DeepEqual(data, raw) {
		t.Fatalf("%v %v", data, err)
	}
	records, err := operationRecords(root)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, record := range records {
		for _, f := range record.Files {
			if strings.HasSuffix(filepath.ToSlash(f.Path), "originals/output.raw") && f.After == string(raw) {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("journal lost bytes")
	}
}
func TestReviewBatchCASAndExplicitPredecessor(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-lineage")
	original := archiveInput([]string{id}, "first", "PMQA")
	run := finalizedRun(t, root, original)
	publishRun(t, root, run.RunID)
	next := original
	next.RunID = "second"
	next.Commit = strings.Repeat("c", 40)
	next.ReviewedCommit = original.Commit
	next.PreviousRunID = run.RunID
	advance := &ReviewAdvance{PreviousTarget: original.Commit, Target: next.Commit, Reason: "member fix", Deliveries: map[string]string{next.Commit: id}}
	if _, _, err := PrepareReviewRun(root, next, nil, nil, archiveOriginals(), "test"); err == nil {
		t.Fatal("advance without CAS")
	}
	next.PreviousRunID = "missing"
	if _, _, err := PrepareReviewRun(root, next, nil, advance, archiveOriginals(), "test"); err == nil {
		t.Fatal("missing predecessor")
	}
	next.PreviousRunID = run.RunID
	fixed, _, err := PrepareReviewRun(root, next, nil, advance, archiveOriginals(), "test")
	if err != nil {
		t.Fatal(err)
	}
	fixed.ExecutionStatus = "ok"
	fixed.LaunchStatus = "started"
	fixed, err = FinalizeReviewRun(root, fixed, []byte("PASS"))
	if err != nil {
		t.Fatal(err)
	}
	publishRun(t, root, fixed.RunID)
	problems, err := CheckReviewEvidence(root, []string{id})
	if err != nil || len(problems) > 0 {
		t.Fatalf("%v %v", problems, err)
	}
	third := next
	third.RunID = "third"
	third.Commit = strings.Repeat("d", 40)
	if _, _, err := PrepareReviewRun(root, third, nil, advance, archiveOriginals(), "test"); err == nil {
		t.Fatal("stale CAS")
	}
	s := transactionSnapshot(t, root, id)
	if err := os.WriteFile(filepath.Join(s.Entry.Path, "reviews", run.RunID, "report.md"), []byte("tampered prior report"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ReviewPublicationComplete(root, fixed.RunID); err == nil {
		t.Fatal("tampered predecessor accepted")
	}
}

func TestEmptyForeignCommitsRetryPublishesInterruptedRun(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "empty-foreign-commits")
	first := finalizedRun(t, root, archiveInput([]string{id}, "first", "PMQA"))
	publishRun(t, root, first.RunID)

	input := first.ReviewInput
	input.RunID = "interrupted"
	input.Commit = strings.Repeat("c", 40)
	input.ReviewedCommit = first.Commit
	input.PreviousRunID = first.RunID
	advance := &ReviewAdvance{
		PreviousTarget: first.Commit,
		Target:         input.Commit,
		Reason:         "member fix",
		Deliveries:     map[string]string{input.Commit: id},
	}
	prepared, fresh, err := PrepareReviewRun(root, input, nil, advance, archiveOriginals(), "test")
	if err != nil || !fresh {
		t.Fatalf("prepare: fresh=%v err=%v", fresh, err)
	}
	advance.ForeignCommits = map[string]string{}
	changed := *advance
	changed.Reason = "different fix"
	if _, _, err := PrepareReviewRun(root, input, nil, &changed, archiveOriginals(), "test"); err == nil || !strings.Contains(err.Error(), "input conflict") {
		t.Fatalf("changed input accepted: %v", err)
	}
	retry, fresh, err := PrepareReviewRun(root, input, nil, advance, archiveOriginals(), "test")
	if err != nil || fresh || !reflect.DeepEqual(prepared.ReviewInput, retry.ReviewInput) {
		t.Fatalf("retry: fresh=%v err=%v", fresh, err)
	}
	retry.ExecutionStatus = "interrupted"
	retry.ExitCode = 2
	retry.FailureReason = "reviewer completion unconfirmed"
	retry, err = FinalizeReviewRun(root, retry, nil)
	if err != nil {
		t.Fatal(err)
	}
	publishRun(t, root, retry.RunID)
	if err := ReviewPublicationComplete(root, retry.RunID); err != nil {
		t.Fatal(err)
	}
	if problems, err := CheckReviewEvidence(root, []string{id}); err != nil || len(problems) != 0 {
		t.Fatalf("recovered run invalid: problems=%v err=%v", problems, err)
	}

	input.RunID = "new-review"
	next, fresh, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")
	if err != nil || !fresh {
		t.Fatalf("next run: fresh=%v err=%v", fresh, err)
	}
	next.LaunchStatus = "started"
	next.ExecutionStatus = "ok"
	next, err = FinalizeReviewRun(root, next, []byte("PASS\n"))
	if err != nil {
		t.Fatal(err)
	}
	publishRun(t, root, next.RunID)
	if err := ReviewPublicationComplete(root, next.RunID); err != nil {
		t.Fatal(err)
	}
}

func TestReviewAdvanceAttributionValidation(t *testing.T) {
	taskID := "20260907-archive-test-task"
	delivery := strings.Repeat("a", 40)
	foreign := strings.Repeat("b", 40)
	valid := ReviewAdvance{
		Deliveries:     map[string]string{delivery: taskID},
		ForeignCommits: map[string]string{foreign: "concurrent delivery outside this batch"},
	}
	if err := validateReviewAdvanceAttribution(valid, []string{taskID}); err != nil {
		t.Fatal(err)
	}
	valid.ForeignCommits[delivery] = "duplicate"
	if err := validateReviewAdvanceAttribution(valid, []string{taskID}); err == nil || !strings.Contains(err.Error(), "duplicate advance attribution") {
		t.Fatalf("duplicate attribution accepted: %v", err)
	}
	delete(valid.ForeignCommits, delivery)
	valid.ForeignCommits[foreign] = "\u0085\u00a0\u2003\u202f\u3000"
	if err := validateReviewAdvanceAttribution(valid, []string{taskID}); err == nil || !strings.Contains(err.Error(), "invalid foreign commit attribution") {
		t.Fatalf("empty foreign reason accepted: %v", err)
	}
}

func TestReviewCheckDetectsTamperingAndIncompleteIntent(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-check")
	input := archiveInput([]string{id}, "check-run", "PMQA")
	run, _, err := PrepareReviewRun(root, input, archiveRequirements(), nil, archiveOriginals(), "test")
	if err != nil {
		t.Fatal(err)
	}
	problems, err := CheckReviewEvidence(root, []string{id})
	if err != nil || len(problems) == 0 {
		t.Fatalf("%v %v", problems, err)
	}
	run.ExecutionStatus = "interrupted"
	run.ExitCode = 2
	run.FailureReason = "gate crashed"
	run, err = FinalizeReviewRun(root, run, nil)
	if err != nil {
		t.Fatal(err)
	}
	publishRun(t, root, run.RunID)
	s := transactionSnapshot(t, root, id)
	p := filepath.Join(s.Entry.Path, "reviews", run.RunID, "task-context.md")
	if err = os.WriteFile(p, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	problems, err = CheckReviewEvidence(root, []string{id})
	if err != nil || len(problems) == 0 {
		t.Fatalf("%v %v", problems, err)
	}
	if err = ReviewPublicationComplete(root, run.RunID); err == nil {
		t.Fatal("tampered archive accepted")
	}
}
func TestReviewIndexBeforeOtherSections(t *testing.T) {
	text := "# card\n\n## REVIEWS\n\n## SUMMARY\n\nretain\n"
	for _, id := range []string{"a", "b"} {
		b, _ := json.Marshal(ReviewIndex{RunID: id, BatchID: "batch", Role: "PMQA"})
		var err error
		text, err = appendReviewIndex(text, string(b))
		if err != nil {
			t.Fatal(err)
		}
	}
	indexes, err := ParseReviewIndexes(text)
	if err != nil || len(indexes) != 2 || !strings.Contains(text, "## SUMMARY\n\nretain") {
		t.Fatalf("%v %v %s", indexes, err, text)
	}
}

func TestReviewPublishRacesMoveAndControlledUpdate(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "race-move-update")
	finalizedRun(t, root, archiveInput([]string{id}, "race-pm", "PMQA"))
	finalizedRun(t, root, archiveInput([]string{id}, "race-qa", "PMQA"))
	start := make(chan struct{})
	errs := make(chan error, 4)
	var wg sync.WaitGroup
	for _, runID := range []string{"race-pm", "race-qa"} {
		wg.Add(1)
		go func(runID string) {
			defer wg.Done()
			<-start
			_, failed, err := PublishReviewRun(root, runID)
			if err != nil {
				errs <- err
			}
			for _, err := range failed {
				errs <- err
			}
		}(runID)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		var last error
		for attempt := 0; attempt < 10; attempt++ {
			s, err := ReadSnapshot(root, id)
			if err != nil {
				last = err
				continue
			}
			if s.Entry.State == "review" {
				return
			}
			_, last = MoveEntry(s.Entry, root, "review")
			if last == nil {
				return
			}
		}
		errs <- last
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		var last error
		for attempt := 0; attempt < 10; attempt++ {
			s, err := ReadSnapshot(root, id)
			if err != nil {
				last = err
				continue
			}
			last = UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: s.Text + "\n## LIVE_NOTE\n\nnew owner record\n", ExpectedRevision: s.Revision})
			if last == nil {
				return
			}
		}
		errs <- last
	}()
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	s := transactionSnapshot(t, root, id)
	indexes, err := ParseReviewIndexes(s.Text)
	if err != nil || len(indexes) != 2 || s.Entry.State != "review" || !strings.Contains(s.Text, "new owner record") {
		t.Fatalf("%+v %v %s", indexes, err, s.Text)
	}
	if _, err = os.Stat(filepath.Join(root, "working", id)); !os.IsNotExist(err) {
		t.Fatal("old root exists")
	}
}

func TestReviewRefusesChangedMembershipLanguageAndRequirements(t *testing.T) {
	root := tempBoard(t)
	a := archiveCard(t, root, "binding-a")
	b := archiveCard(t, root, "binding-b")
	original := archiveInput([]string{a, b}, "binding", "PMQA")
	run := finalizedRun(t, root, original)
	publishRun(t, root, run.RunID)
	changed := original
	changed.RunID = "wrong-members"
	changed.TaskIDs = []string{a}
	if _, _, err := PrepareReviewRun(root, changed, nil, nil, archiveOriginals(), "test"); err == nil {
		t.Fatal("changed batch membership")
	}
	changed = original
	changed.RunID = "wrong-requirements"
	requirements := archiveRequirements()
	requirements["Security"] = "N/A: changed"
	if _, _, err := PrepareReviewRun(root, changed, requirements, nil, archiveOriginals(), "test"); err == nil {
		t.Fatal("changed requirements")
	}
	s := transactionSnapshot(t, root, a)
	if err := WithTransaction(root, LockScope{Tasks: []string{a}}, func(tx *Transaction) error {
		return tx.Put(a, "spec.md", strings.Replace(s.Text, "- LANGUAGE: zh-CN", "- LANGUAGE: ja", 1))
	}); err != nil {
		t.Fatal(err)
	}
	changed = original
	changed.RunID = "wrong-language"
	if _, _, err := PrepareReviewRun(root, changed, nil, nil, archiveOriginals(), "test"); err == nil {
		t.Fatal("mixed language")
	}
	problems, err := CheckReviewEvidence(root, []string{a})
	if err != nil || len(problems) == 0 {
		t.Fatalf("%v %v", problems, err)
	}
}

func TestReviewRunLeaseSerializesIndependentCallers(t *testing.T) {
	root := tempBoard(t)
	unlock, err := LockReviewRun(root, "lease")
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan func() error, 1)
	failed := make(chan error, 1)
	go func() {
		release, err := LockReviewRun(root, "lease")
		if err != nil {
			failed <- err
			return
		}
		acquired <- release
	}()
	select {
	case release := <-acquired:
		_ = release()
		t.Fatal("lease did not block")
	case err := <-failed:
		t.Fatal(err)
	case <-time.After(20 * time.Millisecond):
	}
	if err = unlock(); err != nil {
		t.Fatal(err)
	}
	select {
	case release := <-acquired:
		if err = release(); err != nil {
			t.Fatal(err)
		}
	case err := <-failed:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("lease not released")
	}
}

func TestReviewBatchFreezesFallbackAcrossLaterRoles(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "missing-language")
	s := transactionSnapshot(t, root, id)
	if err := WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		return tx.Put(id, "spec.md", strings.Replace(s.Text, "- LANGUAGE: zh-CN\n", "", 1))
	}); err != nil {
		t.Fatal(err)
	}
	first := archiveInput([]string{id}, "fallback-pm", "PMQA")
	run := finalizedRun(t, root, first)
	publishRun(t, root, run.RunID)
	if run.ReportLanguage != "en" {
		t.Fatal(run.ReportLanguage)
	}
	next := archiveInput([]string{id}, "fallback-qa", "PMQA")
	next.ReportLanguage = "ja"
	run, _, err := PrepareReviewRun(root, next, nil, nil, archiveOriginals(), "test")
	if err != nil || run.ReportLanguage != "en" {
		t.Fatalf("%+v %v", run, err)
	}
}

func TestReviewProcessEvidenceIsOptional(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-process")
	finish := func(runID string, evidence string) ReviewRun {
		t.Helper()
		run, _, err := PrepareReviewRun(root, archiveInput([]string{id}, runID, "PMQA"), archiveRequirements(), nil, archiveOriginals(), "test")
		if err != nil {
			t.Fatal(err)
		}
		stage, err := ReviewStaging(root, runID)
		if err != nil {
			t.Fatal(err)
		}
		if evidence != "" {
			if err = fs.WriteTextAtomic(stage, filepath.Join(stage, ReviewProcessEvidence), evidence, false); err != nil {
				t.Fatal(err)
			}
		}
		run.ExecutionStatus = "failed"
		run.FailureReason = "left background child processes"
		run.ExitCode = 2
		run.LaunchStatus = "started"
		run, err = FinalizeReviewRun(root, run, nil)
		if err != nil {
			t.Fatal(err)
		}
		publishRun(t, root, runID)
		return run
	}
	without := finish("without-evidence", "")
	with := finish("with-evidence", "{\"schema\":1}\n")
	if _, ok := without.Hashes[ReviewProcessEvidence]; ok {
		t.Fatal("a run without evidence must not hash one")
	}
	if with.Hashes[ReviewProcessEvidence] == "" {
		t.Fatal("evidence must be hashed")
	}
	problems, err := CheckReviewEvidence(root, []string{id})
	if err != nil || len(problems) != 0 {
		t.Fatalf("%v %+v", err, problems)
	}
	s := transactionSnapshot(t, root, id)
	copyPath := filepath.Join(s.Entry.Path, "reviews", "with-evidence", ReviewProcessEvidence)
	if err = os.WriteFile(copyPath, []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	problems, err = CheckReviewEvidence(root, []string{id})
	if err != nil || len(problems) == 0 {
		t.Fatalf("tampered evidence passed: %v %+v", err, problems)
	}
}

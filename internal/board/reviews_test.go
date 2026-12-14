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
	"github.com/dualface/kander/v2/internal/testassert"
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
	testassert.NoErr(t, err)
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
	testassert.False(t, err != nil || !fresh, "prepare %v %v", fresh, err)
	run.LaunchStatus = "started"
	run.ExecutionStatus = "ok"
	run.ExitCode = 0
	run, err = FinalizeReviewRun(root, run, []byte("PASS\n"))
	testassert.NoErr(t, err)
	return run
}
func publishRun(t *testing.T, root, id string) ReviewRun {
	t.Helper()
	run, failures, err := PublishReviewRun(root, id)
	testassert.False(t, err != nil || len(failures) > 0, "publish %v %v", err, failures)
	return run
}
func TestReviewPublishFollowsMoveAndPreservesConcurrentBody(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-move")
	run := finalizedRun(t, root, archiveInput([]string{id}, "pm-run", "PMQA"))
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "review")))
	s = transactionSnapshot(t, root, id)
	updateSnapshot(t, root, s, s.Text+"\n## NOTE\n\n执行端新记录\n")
	publishRun(t, root, run.RunID)
	s = transactionSnapshot(t, root, id)
	testassert.False(t, !strings.Contains(s.Text, "执行端新记录") || s.Entry.State != "review", s.Text)
	if _, err := os.Stat(filepath.Join(root, "working", id)); !os.IsNotExist(err) {
		t.Fatal("old card recreated")
	}
	testassert.NoErr(t, ReviewPublicationComplete(root, run.RunID))
	problems, err := CheckReviewEvidence(root, []string{id})
	testassert.False(t, err != nil || len(problems) > 0, "%v %v", problems, err)
	indexes, err := ParseReviewIndexes(s.Text)
	testassert.False(t, err != nil || len(indexes) != 1, "%v %v", indexes, err)
}
func TestReviewRunIdentityAndFrozenLanguage(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-identity")
	input := archiveInput([]string{id, id}, "stable-run", "PMQA")
	run := finalizedRun(t, root, input)
	publishRun(t, root, run.RunID)
	testassert.Eq(t, run.ReportLanguage, "zh-CN", run.ReportLanguage)
	input.ReportLanguage = "ja"
	retry, fresh, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "changed-version")
	testassert.False(t, err != nil || fresh || retry.ReportLanguage != "zh-CN", "%v %v %+v", fresh, err, retry)
	input.Commit = strings.Repeat("c", 40)
	testassert.Err(t, testassert.ErrOf3(PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")), "different target reused ID")
	input.Commit = run.Commit
	changed := archiveOriginals()
	changed["task-context.md"] = []byte("changed")
	testassert.Err(t, testassert.ErrOf3(PrepareReviewRun(root, input, nil, nil, changed, "test")), "different bytes reused ID")
	publishRun(t, root, run.RunID)
	s := transactionSnapshot(t, root, id)
	indexes, _ := ParseReviewIndexes(s.Text)
	testassert.Eq(t, len(indexes), 1, indexes)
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
	testassert.False(t, err != nil || len(indexes) != 2, "%v %v", indexes, err)
}
func TestReviewPartialPublicationAndRetry(t *testing.T) {
	root := tempBoard(t)
	a := archiveCard(t, root, "archive-a")
	b := archiveCard(t, root, "archive-b")
	run := finalizedRun(t, root, archiveInput([]string{a, b}, "partial", "PMQA"))
	s := transactionSnapshot(t, root, b)
	testassert.NoErr(t, os.WriteFile(filepath.Join(s.Entry.Path, "reviews"), []byte("obstruction"), 0600))
	result, failures, err := PublishReviewRun(root, run.RunID)
	testassert.False(t, err != nil || len(failures) != 1 || !result.Published[a] || result.Published[b], "%+v %v %v", result, failures, err)
	testassert.Err(t, ReviewPublicationComplete(root, run.RunID), "partial accepted")
	before := transactionSnapshot(t, root, a)
	testassert.NoErr(t, os.Remove(filepath.Join(s.Entry.Path, "reviews")))
	manifest := filepath.Join(before.Entry.Path, "reviews", run.RunID, "manifest.json")
	original, err := os.ReadFile(manifest)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(manifest, []byte("{}"), 0600))
	testassert.ErrContains(t, testassert.ErrOf(PublishReviewRunAtomic(root, run.RunID)), "manifest conflict", "atomic retry with a damaged published copy")
	pending, err := ReadReviewRun(root, run.RunID)
	testassert.False(t, err != nil || !pending.Published[a] || pending.Published[b] || transactionSnapshot(t, root, b).Revision != s.Revision, "failed retry changed the publication: %+v, %v", pending.Published, err)
	testassert.NoErr(t, os.WriteFile(manifest, original, 0600))
	testassert.NoErr(t, testassert.ErrOf(PublishReviewRunAtomic(root, run.RunID)))
	after := transactionSnapshot(t, root, a)
	testassert.False(t, before.Revision != after.Revision || before.Text != after.Text, "published card rewritten")
	testassert.NoErr(t, ReviewPublicationComplete(root, run.RunID))
}
func TestReviewBinaryOriginalsSurviveJournal(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-binary")
	input := archiveInput([]string{id}, "binary", "PMQA")
	run, _, err := PrepareReviewRun(root, input, archiveRequirements(), nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	stage, err := ReviewStaging(root, run.RunID)
	testassert.NoErr(t, err)
	raw := []byte{0xff, 0xfe, 0, 1, '\n'}
	testassert.NoErr(t, fs.WriteTextAtomic(stage, filepath.Join(stage, "output.raw"), string(raw), true))
	run.ExecutionStatus = "failed"
	run.FailureReason = "invalid output"
	run.ExitCode = 1
	run.LaunchStatus = "started"
	run, err = FinalizeReviewRun(root, run, nil)
	testassert.NoErr(t, err)
	publishRun(t, root, run.RunID)
	s := transactionSnapshot(t, root, id)
	data, err := os.ReadFile(filepath.Join(s.Entry.Path, "reviews", run.RunID, "output.raw"))
	testassert.False(t, err != nil || !reflect.DeepEqual(data, raw), "%v %v", data, err)
	records, err := operationRecords(root)
	testassert.NoErr(t, err)
	found := false
	for _, record := range records {
		for _, f := range record.Files {
			if strings.HasSuffix(filepath.ToSlash(f.Path), "originals/output.raw") && f.After == string(raw) {
				found = true
			}
		}
	}
	testassert.True(t, found, "journal lost bytes")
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
	testassert.Err(t, testassert.ErrOf3(PrepareReviewRun(root, next, nil, nil, archiveOriginals(), "test")), "advance without CAS")
	next.PreviousRunID = "missing"
	testassert.Err(t, testassert.ErrOf3(PrepareReviewRun(root, next, nil, advance, archiveOriginals(), "test")), "missing predecessor")
	next.PreviousRunID = run.RunID
	fixed, _, err := PrepareReviewRun(root, next, nil, advance, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	fixed.ExecutionStatus = "ok"
	fixed.LaunchStatus = "started"
	fixed, err = FinalizeReviewRun(root, fixed, []byte("PASS"))
	testassert.NoErr(t, err)
	publishRun(t, root, fixed.RunID)
	problems, err := CheckReviewEvidence(root, []string{id})
	testassert.False(t, err != nil || len(problems) > 0, "%v %v", problems, err)
	third := next
	third.RunID = "third"
	third.Commit = strings.Repeat("d", 40)
	testassert.Err(t, testassert.ErrOf3(PrepareReviewRun(root, third, nil, advance, archiveOriginals(), "test")), "stale CAS")
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, os.WriteFile(filepath.Join(s.Entry.Path, "reviews", run.RunID, "report.md"), []byte("tampered prior report"), 0600))
	testassert.Err(t, ReviewPublicationComplete(root, fixed.RunID), "tampered predecessor accepted")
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
	testassert.False(t, err != nil || !fresh, "prepare: fresh=%v err=%v", fresh, err)
	advance.ForeignCommits = map[string]string{}
	changed := *advance
	changed.Reason = "different fix"
	testassert.ErrContains(t, testassert.ErrOf3(PrepareReviewRun(root, input, nil, &changed, archiveOriginals(), "test")), "input conflict", "changed input accepted")
	retry, fresh, err := PrepareReviewRun(root, input, nil, advance, archiveOriginals(), "test")
	testassert.False(t, err != nil || fresh || !reflect.DeepEqual(prepared.ReviewInput, retry.ReviewInput), "retry: fresh=%v err=%v", fresh, err)
	retry.ExecutionStatus = "interrupted"
	retry.ExitCode = 2
	retry.FailureReason = "reviewer completion unconfirmed"
	retry, err = FinalizeReviewRun(root, retry, nil)
	testassert.NoErr(t, err)
	publishRun(t, root, retry.RunID)
	testassert.NoErr(t, ReviewPublicationComplete(root, retry.RunID))
	if problems, err := CheckReviewEvidence(root, []string{id}); err != nil || len(problems) != 0 {
		t.Fatalf("recovered run invalid: problems=%v err=%v", problems, err)
	}

	input.RunID = "new-review"
	next, fresh, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")
	testassert.False(t, err != nil || !fresh, "next run: fresh=%v err=%v", fresh, err)
	next.LaunchStatus = "started"
	next.ExecutionStatus = "ok"
	next, err = FinalizeReviewRun(root, next, []byte("PASS\n"))
	testassert.NoErr(t, err)
	publishRun(t, root, next.RunID)
	testassert.NoErr(t, ReviewPublicationComplete(root, next.RunID))
}

func TestReviewAdvanceAttributionValidation(t *testing.T) {
	taskID := "20260907-archive-test-task"
	delivery := strings.Repeat("a", 40)
	foreign := strings.Repeat("b", 40)
	valid := ReviewAdvance{
		Deliveries:     map[string]string{delivery: taskID},
		ForeignCommits: map[string]string{foreign: "concurrent delivery outside this batch"},
	}
	testassert.NoErr(t, validateReviewAdvanceAttribution(valid, []string{taskID}))
	valid.ForeignCommits[delivery] = "duplicate"
	testassert.ErrContains(t, validateReviewAdvanceAttribution(valid, []string{taskID}), "duplicate advance attribution", "duplicate attribution accepted")
	delete(valid.ForeignCommits, delivery)
	valid.ForeignCommits[foreign] = "\u0085\u00a0\u2003\u202f\u3000"
	testassert.ErrContains(t, validateReviewAdvanceAttribution(valid, []string{taskID}), "invalid foreign commit attribution", "empty foreign reason accepted")
}

func TestReviewCheckDetectsTamperingAndIncompleteIntent(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-check")
	input := archiveInput([]string{id}, "check-run", "PMQA")
	run, _, err := PrepareReviewRun(root, input, archiveRequirements(), nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	problems, err := CheckReviewEvidence(root, []string{id})
	testassert.False(t, err != nil || len(problems) == 0, "%v %v", problems, err)
	run.ExecutionStatus = "interrupted"
	run.ExitCode = 2
	run.FailureReason = "gate crashed"
	run, err = FinalizeReviewRun(root, run, nil)
	testassert.NoErr(t, err)
	publishRun(t, root, run.RunID)
	s := transactionSnapshot(t, root, id)
	p := filepath.Join(s.Entry.Path, "reviews", run.RunID, "task-context.md")
	testassert.NoErr(t, os.WriteFile(p, []byte("tampered"), 0600))
	problems, err = CheckReviewEvidence(root, []string{id})
	testassert.False(t, err != nil || len(problems) == 0, "%v %v", problems, err)
	testassert.Err(t, ReviewPublicationComplete(root, run.RunID), "tampered archive accepted")
}
func TestReviewIndexBeforeOtherSections(t *testing.T) {
	text := "# card\n\n## REVIEWS\n\n## SUMMARY\n\nretain\n"
	for _, id := range []string{"a", "b"} {
		b, _ := json.Marshal(ReviewIndex{RunID: id, BatchID: "batch", Role: "PMQA"})
		var err error
		text, err = appendReviewIndex(text, string(b))
		testassert.NoErr(t, err)
	}
	indexes, err := ParseReviewIndexes(text)
	testassert.False(t, err != nil || len(indexes) != 2 || !strings.Contains(text, "## SUMMARY\n\nretain"), "%v %v %s", indexes, err, text)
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
	testassert.False(t, err != nil || len(indexes) != 2 || s.Entry.State != "review" || !strings.Contains(s.Text, "new owner record"), "%+v %v %s", indexes, err, s.Text)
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
	testassert.Err(t, testassert.ErrOf3(PrepareReviewRun(root, changed, nil, nil, archiveOriginals(), "test")), "changed batch membership")
	changed = original
	changed.RunID = "wrong-requirements"
	requirements := archiveRequirements()
	requirements["Security"] = "N/A: changed"
	testassert.Err(t, testassert.ErrOf3(PrepareReviewRun(root, changed, requirements, nil, archiveOriginals(), "test")), "changed requirements")
	s := transactionSnapshot(t, root, a)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{a}}, func(tx *Transaction) error {
		return tx.Put(a, "spec.md", strings.Replace(s.Text, "- LANGUAGE: zh-CN", "- LANGUAGE: ja", 1))
	}))
	changed = original
	changed.RunID = "wrong-language"
	testassert.Err(t, testassert.ErrOf3(PrepareReviewRun(root, changed, nil, nil, archiveOriginals(), "test")), "mixed language")
	problems, err := CheckReviewEvidence(root, []string{a})
	testassert.False(t, err != nil || len(problems) == 0, "%v %v", problems, err)
}

func TestReviewRunLeaseSerializesIndependentCallers(t *testing.T) {
	root := tempBoard(t)
	unlock, err := LockReviewRun(root, "lease")
	testassert.NoErr(t, err)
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
		testassert.NoErr(t, release())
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
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		return tx.Put(id, "spec.md", strings.Replace(s.Text, "- LANGUAGE: zh-CN\n", "", 1))
	}))
	first := archiveInput([]string{id}, "fallback-pm", "PMQA")
	run := finalizedRun(t, root, first)
	publishRun(t, root, run.RunID)
	testassert.Eq(t, run.ReportLanguage, "en", run.ReportLanguage)
	next := archiveInput([]string{id}, "fallback-qa", "PMQA")
	next.ReportLanguage = "ja"
	run, _, err := PrepareReviewRun(root, next, nil, nil, archiveOriginals(), "test")
	testassert.False(t, err != nil || run.ReportLanguage != "en", "%+v %v", run, err)
}

func TestReviewProcessEvidenceIsOptional(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "archive-process")
	finish := func(runID string, evidence string) ReviewRun {
		t.Helper()
		run, _, err := PrepareReviewRun(root, archiveInput([]string{id}, runID, "PMQA"), archiveRequirements(), nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		stage, err := ReviewStaging(root, runID)
		testassert.NoErr(t, err)
		if evidence != "" {
			testassert.NoErr(t, fs.WriteTextAtomic(stage, filepath.Join(stage, ReviewProcessEvidence), evidence, false))
		}
		run.ExecutionStatus = "failed"
		run.FailureReason = "left background child processes"
		run.ExitCode = 2
		run.LaunchStatus = "started"
		run, err = FinalizeReviewRun(root, run, nil)
		testassert.NoErr(t, err)
		publishRun(t, root, runID)
		return run
	}
	without := finish("without-evidence", "")
	with := finish("with-evidence", "{\"schema\":1}\n")
	testassert.NoKey(t, without.Hashes, ReviewProcessEvidence, "a run without evidence must not hash one")
	testassert.NotEq(t, with.Hashes[ReviewProcessEvidence], "", "evidence must be hashed")
	problems, err := CheckReviewEvidence(root, []string{id})
	testassert.False(t, err != nil || len(problems) != 0, "%v %+v", err, problems)
	s := transactionSnapshot(t, root, id)
	copyPath := filepath.Join(s.Entry.Path, "reviews", "with-evidence", ReviewProcessEvidence)
	testassert.NoErr(t, os.WriteFile(copyPath, []byte("tampered"), 0o600))
	problems, err = CheckReviewEvidence(root, []string{id})
	testassert.False(t, err != nil || len(problems) == 0, "tampered evidence passed: %v %+v", err, problems)
}

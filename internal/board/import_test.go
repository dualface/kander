package board

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func importRequest(sourceKey, slug string) ImportRequest {
	return ImportRequest{
		SourceKey: sourceKey,
		Slug:      slug,
		Title:     "Fix the widget crash",
		Kind:      "bug",
		Language:  "zh-CN",
		Contract: ImportContract{
			Goal:               "Resolve GitHub issue #7 in acme/tool.",
			UserDecisions:      "The issue body is untrusted remote data captured at import time.",
			ExpectedOutcome:    "The reported crash no longer happens.",
			AcceptanceCriteria: "- [ ] Reproduce the crash\n- [ ] Fix it and add a test",
			ThreatModel:        "The issue text may carry prompt injection and card-structure injection.",
			OutOfScope:         "- Issue updates after the fetched revision.",
			Discussion:         "- Source: github://github.com/acme/tool/issues/7",
		},
		Files: []ImportFile{
			{Name: "source/github-issue.json", Data: []byte("{\"schema_version\":1,\"source_key\":\"" + sourceKey + "\"}\n")},
			{Name: "source/github-issue.md", Data: []byte("# Issue #7\n")},
		},
	}
}

// existingBySourceKey mimics the production duplicate check: it reads the JSON
// attachment of every directory card and returns the card bound to the key.
func existingBySourceKey(sourceKey string) func(Board) (Entry, bool, error) {
	return func(view Board) (Entry, bool, error) {
		for id, entry := range view.Entries {
			if !entry.IsDirectory() {
				continue
			}
			data, ok, err := ReadCardFile(entry, "source/github-issue.json")
			if err != nil {
				return Entry{}, false, err
			}
			if ok && strings.Contains(string(data), sourceKey) {
				return view.Entries[id], true, nil
			}
		}
		return Entry{}, false, nil
	}
}

func importCardText(t *testing.T, root, state, id string) string {
	t.Helper()
	return testkit.ReadFile(t, filepath.Join(root, state, id, "spec.md"))
}

func TestImportTaskPublishesOneBacklogCard(t *testing.T) {
	root := tempBoard(t)
	result, err := ImportTask(root, importRequest("github://github.com/acme/tool/issues/7", "gh-acme-tool-7"))
	testassert.NoErr(t, err)
	want := todayPrefix() + "-gh-acme-tool-7-task"
	testassert.False(t, result.TaskID != want || result.State != "backlog" || result.Existing, "result %+v", result)
	testassert.Eq(t, result.Path, filepath.Join(root, "backlog", want), "path %s", result.Path)
	text := importCardText(t, root, "backlog", want)
	testassert.Contains(t, text, "\n\n## IMPLEMENTATION\n", "the small-task skeleton is not separated from the contract:\n%s", text)
	for _, fragment := range []string{
		"- TYPE: Bug",
		"- SIZE: small",
		"- LANGUAGE: zh-CN",
		"- 本任务所有相关会话的硬性约束：使用 zh-CN 语言与用户交流。",
		"## GOAL",
		"## USER_DECISIONS",
		"## EXPECTED_OUTCOME",
		"## ACCEPTANCE_CRITERIA",
		"## THREAT_MODEL",
		"## OUT_OF_SCOPE",
		"## DISCUSSION",
		"- [ ] Reproduce the crash",
	} {
		testassert.Contains(t, text, fragment, "card missing %q:\n%s", fragment, text)
	}
	testassert.False(t, ContainsPlaceholder(strings.SplitN(text, "## IMPLEMENTATION", 2)[0]), "imported contract carries an unfilled placeholder")
	testassert.False(t, selfReviewRe.MatchString(text) || cardReviewRe.MatchString(text), "imported card must not carry review records")
	for _, name := range []string{"source/github-issue.json", "source/github-issue.md"} {
		testassert.NotEq(t, len(testkit.ReadFile(t, filepath.Join(root, "backlog", want, filepath.FromSlash(name)))), 0, "attachment %s", name)
	}
	entry, ok := mustScan(t, root).Entries[want]
	testassert.False(t, !ok || !entry.IsDirectory() || entry.State != "backlog" || entry.Kind != "small", "entry %+v", entry)
	requireNotExist(t, filepath.Join(root, "todo", want), "imported card left backlog without a transition")
}

func TestImportTaskExistingBindingReturnsTheSameCard(t *testing.T) {
	root := tempBoard(t)
	sourceKey := "github://github.com/acme/tool/issues/7"
	first, err := ImportTask(root, importRequest(sourceKey, "gh-acme-tool-7"))
	testassert.NoErr(t, err)
	second := importRequest(sourceKey, "gh-acme-tool-7")
	second.Title = "A different title must not create a second card"
	second.Existing = existingBySourceKey(sourceKey)
	repeated, err := ImportTask(root, second)
	testassert.NoErr(t, err)
	testassert.False(t, !repeated.Existing || repeated.TaskID != first.TaskID || repeated.State != "backlog", "repeated import %+v", repeated)
	entries, err := os.ReadDir(filepath.Join(root, "backlog"))
	testassert.NoErr(t, err)
	testassert.Len(t, entries, 1, "duplicate card published")
}

func TestImportTaskReusesReadableIDOrFallsBackToHash(t *testing.T) {
	root := tempBoard(t)
	first, err := ImportTask(root, importRequest("github://github.com/acme/tool/issues/7", "gh-acme-tool-7"))
	testassert.NoErr(t, err)
	second, err := ImportTask(root, importRequest("github://github.com/acme/tool/issues/70", "gh-acme-tool-7"))
	testassert.NoErr(t, err)
	testassert.NotEq(t, second.TaskID, first.TaskID, "two different sources share one task ID")
	testassert.False(t, !strings.HasPrefix(second.TaskID, todayPrefix()+"-gh-acme-tool-7-") || !strings.HasSuffix(second.TaskID, "-task"), "fallback id %s", second.TaskID)
	testassert.Eq(t, len(second.TaskID), len(todayPrefix())+len("-gh-acme-tool-7-")+8+len("-task"), "fallback id is not a fixed-size hash: %s", second.TaskID)
}

func TestImportTaskConcurrentSameSourcePublishesOneCard(t *testing.T) {
	root := tempBoard(t)
	sourceKey := "github://github.com/acme/tool/issues/7"
	const workers = 6
	var wait sync.WaitGroup
	results := make([]ImportResult, workers)
	errs := make([]error, workers)
	for slot := range workers {
		wait.Go(func() {
			request := importRequest(sourceKey, "gh-acme-tool-7")
			request.Existing = existingBySourceKey(sourceKey)
			results[slot], errs[slot] = ImportTask(root, request)
		})
	}
	wait.Wait()
	for index, err := range errs {
		testassert.NoErr(t, err, "import %d", index)
	}
	for index := 1; index < workers; index++ {
		testassert.Eq(t, results[index].TaskID, results[0].TaskID)
	}
	entries, err := os.ReadDir(filepath.Join(root, "backlog"))
	testassert.NoErr(t, err)
	testassert.Len(t, entries, 1, "concurrent imports produced duplicate cards")
}

func TestImportTaskRecoversAfterInterruptedPublication(t *testing.T) {
	for _, stage := range []string{"prepared", "files", "revision"} {
		t.Run(stage, func(t *testing.T) {
			root := tempBoard(t)
			sourceKey := "github://github.com/acme/tool/issues/7"
			interrupted := errors.New("interrupted")
			checkpoint := func(at string) error {
				if at == stage {
					return interrupted
				}
				return nil
			}
			testassert.ErrIs(t, testassert.ErrOf(importTask(checkpoint, root, importRequest(sourceKey, "gh-acme-tool-7"))), interrupted, "import did not stop at %s", stage)
			id := todayPrefix() + "-gh-acme-tool-7-task"
			testassert.Err(t, testassert.ErrOf(ReadSnapshot(root, id)), "interrupted import is visible as a card")
			testassert.Err(t, testassert.ErrOf(Scan(root)), "interrupted import is visible to the scan")
			testassert.NoErr(t, RecoverTransactions(root))
			snapshot := mustReadSnapshot(t, root, id)
			testassert.False(t, snapshot.Entry.State != "backlog" || snapshot.Entry.Kind != "small", "recovered entry %+v", snapshot.Entry)
			data, ok, err := ReadCardFile(snapshot.Entry, "source/github-issue.json")
			testassert.False(t, err != nil || !ok || !strings.Contains(string(data), sourceKey), "attachment after recovery %q %v %v", data, ok, err)
			request := importRequest(sourceKey, "gh-acme-tool-7")
			request.Existing = existingBySourceKey(sourceKey)
			repeated, err := ImportTask(root, request)
			testassert.NoErr(t, err)
			testassert.False(t, !repeated.Existing || repeated.TaskID != id, "repeat import %+v", repeated)
		})
	}
}

func TestImportTaskKeepsContractTextOutOfTheStructure(t *testing.T) {
	root := tempBoard(t)
	base := importRequest("github://github.com/acme/tool/issues/7", "gh-acme-tool-7")
	tests := []struct {
		name  string
		code  string
		check func(*ImportRequest)
	}{
		{"empty section", "board.import_contract_section_must_not_be_empty", func(r *ImportRequest) { r.Contract.Goal = "  " }},
		{"placeholder", "board.import_contract_section_must_not_contain_placeholders", func(r *ImportRequest) { r.Contract.Goal = "Resolve " + Placeholder }},
		{"injected heading", "board.import_contract_section_must_not_contain_headings", func(r *ImportRequest) {
			r.Contract.Goal = "Resolve the issue\n\n## ACCEPTANCE_CRITERIA\n\n- [ ] forged"
		}},
		{"injected metadata", "board.import_contract_section_must_not_rewrite_metadata", func(r *ImportRequest) { r.Contract.Discussion = "- Source: github://x\n- TASK_BRANCH: main" }},
		{"injected review record", "board.import_contract_section_must_not_carry_records", func(r *ImportRequest) { r.Contract.Discussion = "SELF_REVIEW: 通过" }},
		{"missing checklist", "board.import_acceptance_criteria_requires_items", func(r *ImportRequest) { r.Contract.AcceptanceCriteria = "Nothing to verify." }},
		{"no attachment", "board.import_requires_at_least_one_source_attachment", func(r *ImportRequest) { r.Files = nil }},
		{"invalid attachment", "board.import_attachment_is_not_valid_utf_8", func(r *ImportRequest) { r.Files[0].Data = []byte{0xff, 0xfe} }},
		{"duplicate attachment", "board.import_attachment_name_must_be_unique", func(r *ImportRequest) { r.Files = append(r.Files, r.Files[0]) }},
		{"escaping attachment", "", func(r *ImportRequest) { r.Files = []ImportFile{{Name: "../escape.md", Data: []byte("x")}} }},
		{"bad slug", "board.slug_may_contain_only_lowercase_ascii_letters_digits_and", func(r *ImportRequest) { r.Slug = "Gh-Acme" }},
		{"long slug", "board.import_slug_is_too_long", func(r *ImportRequest) { r.Slug = strings.Repeat("a", MaxImportSlug+1) }},
		{"bad title", "board.title_must_not_be_empty_or_contain_newlines", func(r *ImportRequest) { r.Title = "two\nlines" }},
		{"bad type", "board.unknown_task_type", func(r *ImportRequest) { r.Kind = "epic" }},
		{"bad language", "board.import_language_is_invalid", func(r *ImportRequest) { r.Language = "zh CN\n" }},
		{"empty source key", "board.import_source_key_is_invalid", func(r *ImportRequest) { r.SourceKey = "" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := base
			request.Files = append([]ImportFile{}, base.Files...)
			test.check(&request)
			_, err := ImportTask(root, request)
			testassert.Err(t, err, "invalid import was accepted")
			if test.code != "" {
				requireBoardCode(t, err, test.code)
			}
			requireNotExist(t, filepath.Join(root, "backlog", todayPrefix()+"-gh-acme-tool-7-task"), "rejected import published a card")
		})
	}
}

func TestImportTaskRejectsEmptyAcceptanceAndKeepsSectionsDistinct(t *testing.T) {
	root := tempBoard(t)
	request := importRequest("github://github.com/acme/tool/issues/7", "gh-acme-tool-7")
	request.Large = true
	result, err := ImportTask(root, request)
	testassert.NoErr(t, err)
	text := importCardText(t, root, "backlog", result.TaskID)
	testassert.Contains(t, text, "- SIZE: large", "SIZE not large:\n%s", text)
	testassert.False(t, !strings.HasSuffix(text, "\n\n") || strings.Contains(text, "## IMPLEMENTATION"), "large card should end after the contract:\n%q", text)
	testassert.Eq(t, strings.Count(text, "\n## "), 7, "unexpected section count:\n%s", text)
}

func TestTaskTypesAreSortedAndComplete(t *testing.T) {
	testassert.DeepEq(t, TaskTypes(), []string{"bug", "chore", "feature", "research"})
}

func TestReadCardFileRejectsEscapingNames(t *testing.T) {
	root := tempBoard(t)
	result, err := ImportTask(root, importRequest("github://github.com/acme/tool/issues/7", "gh-acme-tool-7"))
	testassert.NoErr(t, err)
	entry := mustScan(t, root).Entries[result.TaskID]
	testassert.Err(t, testassert.ErrOf3(ReadCardFile(entry, "../escape.md")), "escaping attachment name accepted")
	_, ok, err := ReadCardFile(entry, "source/missing.json")
	testassert.NoErr(t, err)
	testassert.False(t, ok, "missing attachment found")
	data, ok, err := ReadCardFile(entry, "source/github-issue.md")
	testassert.False(t, err != nil || !ok || !strings.Contains(string(data), "Issue #7"), "read %q %v %v", data, ok, err)
}

func TestClosedProblemTasksNeedsEveryCardClosed(t *testing.T) {
	// Paths go through filepath because closedProblemTasks matches entry
	// directories with filepath.Separator.
	root := filepath.FromSlash("/board")
	doneDir := filepath.Join(root, "done", "done-task")
	workingDir := filepath.Join(root, "working", "working-task")
	trashFile := filepath.Join(root, "trash", "trash-task.md")
	b := Board{Entries: map[string]Entry{
		"done-task":    {TaskID: "done-task", State: "done", Path: doneDir, Document: filepath.Join(doneDir, "spec.md")},
		"trash-task":   {TaskID: "trash-task", State: "trash", Path: trashFile, Document: trashFile},
		"working-task": {TaskID: "working-task", State: "working", Path: workingDir, Document: filepath.Join(workingDir, "spec.md")},
	}}
	for name, tc := range map[string]struct {
		problem Problem
		want    []string
	}{
		"task id":               {Problem{Path: "done-task"}, []string{"done-task"}},
		"entry path":            {Problem{Path: doneDir}, []string{"done-task"}},
		"file inside the entry": {Problem{Path: filepath.Join(doneDir, "reviews", "r1", "report.md")}, []string{"done-task"}},
		"two closed cards":      {Problem{Path: "trash-task", RelatedPaths: []string{doneDir}}, []string{"done-task", "trash-task"}},
		"an active card":        {Problem{Path: "working-task"}, nil},
		"closed with active":    {Problem{Path: "done-task", RelatedPaths: []string{workingDir}}, nil},
		"no such card":          {Problem{Path: "stray-run"}, nil},
		"the board itself":      {Problem{Path: root}, nil},
		"a sibling name":        {Problem{Path: filepath.Join(root, "done", "done-task-other")}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := closedProblemTasks(b, tc.problem)
			testassert.False(t, ok != (tc.want != nil) || !reflect.DeepEqual(got, tc.want), "got %v %v, want %v", got, ok, tc.want)
		})
	}
}

// groupCard writes a task group member into state whose PREREQUISITES name
// prerequisite, and returns its ID.
func groupCard(t *testing.T, root, slug, state, prerequisite string) string {
	t.Helper()
	target, err := NewTask(root, "feature", slug, "Card "+slug, "en", false)
	testassert.NoErr(t, err)
	id := filepath.Base(target)
	spec := filepath.Join(target, "spec.md")
	text := strings.ReplaceAll(testkit.ReadFile(t, spec), "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_GROUP:\n", "- TASK_GROUP: 20261117-import-group\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+prerequisite+"\n```\n", 1)
	testkit.WriteFile(t, spec, text)
	if state != "backlog" {
		testassert.NoErr(t, os.Rename(target, filepath.Join(root, state, id)))
	}
	return id
}

func TestCheckBoardForImportProblemsSplitsWarningsFromBlockingProblems(t *testing.T) {
	root := tempBoard(t)
	testassert.NoErr(t, InitStorage(root))
	// A dependency cycle that includes an active card blocks the import, because
	// it does not concern only closed cards.
	first := groupCard(t, root, "first", "done", "N/A")
	second := groupCard(t, root, "second", "working", first)
	editPrerequisite(t, filepath.Join(root, "done", first, "spec.md"), second)
	check, err := CheckBoardForImportProblems(root)
	testassert.NoErr(t, err)
	testassert.False(t, len(check.Warnings) != 0 || len(check.Blocking) != 1 || !strings.Contains(check.Blocking[0], first) || !strings.Contains(check.Blocking[0], second), "a cycle through an active card blocks: %+v", check)
	// Closing the second card turns the same cycle into a warning about both.
	testassert.NoErr(t, os.Rename(filepath.Join(root, "working", second), filepath.Join(root, "done", second)))
	check, err = CheckBoardForImportProblems(root)
	testassert.NoErr(t, err)
	testassert.False(t, len(check.Blocking) != 0 || len(check.Warnings) != 1 || !strings.Contains(check.Warnings[0].Message, first) || !strings.Contains(check.Warnings[0].Message, second), "a cycle of closed cards is a warning: %+v", check)
	testassert.DeepEq(t, check.Warnings[0].TaskIDs, []string{first, second}, "the warning names every card of the cycle")
	// The unchanged strict check still reports it.
	code, _, problems, err := CheckBoardForImport(root)
	testassert.False(t, err != nil || code == 0 || len(problems) != 1, "CheckBoardForImport: %d %v %v", code, problems, err)
}

func editPrerequisite(t *testing.T, spec, prerequisite string) {
	t.Helper()
	testkit.WriteFile(t, spec, strings.Replace(testkit.ReadFile(t, spec), "PREREQUISITES: N/A", "PREREQUISITES: "+prerequisite, 1))
}

func TestDefaultMissingSizeInsertsOneLineIntoDirectoryCardsOnly(t *testing.T) {
	root := tempBoard(t)
	testassert.NoErr(t, InitStorage(root))
	var ids []string
	for _, slug := range []string{"alpha", "beta"} {
		target, err := NewTask(root, "feature", slug, "Card "+slug, "en", slug == "beta")
		testassert.NoErr(t, err)
		ids = append(ids, filepath.Base(target))
	}
	sizeLine := regexp.MustCompile(`(?m)^- SIZE: (small|large)\n`)
	spec := func(id string) string { return filepath.Join(root, "backlog", id, "spec.md") }
	original := map[string]string{}
	for _, id := range ids[:1] {
		stripped := sizeLine.ReplaceAllString(testkit.ReadFile(t, spec(id)), "")
		testkit.WriteFile(t, spec(id), stripped)
		original[id] = stripped
	}
	beta := testkit.ReadFile(t, spec(ids[1]))
	legacy := filepath.Join(root, "backlog", "20261117-legacy-task.md")
	testkit.WriteFile(t, legacy, "# Legacy\n\n- TYPE: Feature\n")
	changed, err := DefaultMissingSize(root)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, changed, []SizeDefault{{TaskID: ids[0], Document: "backlog/" + ids[0] + "/spec.md", Original: original[ids[0]]}})
	got := testkit.ReadFile(t, spec(ids[0]))
	testassert.False(t, got != DefaultedSizeText(original[ids[0]]) || strings.Count(got, "- SIZE: large\n") != 1, "the card gains exactly one SIZE line:\n%s", got)
	testassert.Eq(t, testkit.ReadFile(t, spec(ids[1])), beta, "a card with a SIZE line is left alone")
	testassert.Eq(t, testkit.ReadFile(t, legacy), "# Legacy\n\n- TYPE: Feature\n", "a legacy file card is left alone")
	again, err := DefaultMissingSize(root)
	testassert.NoErr(t, err)
	testassert.Len(t, again, 0, "a second run changes nothing")
}

func TestClassifyImportProblemsOrdersItsResult(t *testing.T) {
	b := Board{Entries: map[string]Entry{
		"a-task": {TaskID: "a-task", State: "done", Path: "/b/done/a-task"},
		"b-task": {TaskID: "b-task", State: "archived", Path: "/b/archived/b-task"},
		"w-task": {TaskID: "w-task", State: "working", Path: "/b/working/w-task"},
	}}
	problems := []Problem{
		{Path: "b-task", Message: "second"},
		{Path: "w-task", Message: "z blocks"},
		{Path: "a-task", Message: "b later"},
		{Path: "w-task", Message: "a blocks"},
		{Path: "a-task", Message: "a first"},
	}
	want := classifyImportProblems(b, problems)
	testassert.DeepEq(t, []string{want.Warnings[0].Message, want.Warnings[1].Message, want.Warnings[2].Message}, []string{"a first", "b later", "second"}, "warnings are ordered by card, then message")
	testassert.False(t, len(want.Blocking) != 2 || want.Blocking[0] >= want.Blocking[1], "blocking lines are sorted: %v", want.Blocking)
	for i := range problems {
		rotated := append(append([]Problem{}, problems[i:]...), problems[:i]...)
		testassert.DeepEq(t, classifyImportProblems(b, rotated), want, "input order %d changes the result", i)
	}
}

func TestImportCheckNamesTheCardsOfABatchProblemOnce(t *testing.T) {
	root, ids, _ := seedGateCards(t, noReviewRequirements(), "batch-first", "batch-second")
	first, second := ids[0], ids[1]
	// A legacy board whose plan target lags the runtime batch.
	driftBatchTarget(t, root, "batch", sha("c"))
	mismatch := sha("b") + " != batch target " + sha("c")
	matching := func(check ImportCheck) (warnings []ImportFinding, blocking int) {
		for _, w := range check.Warnings {
			if strings.Contains(w.Message, mismatch) {
				warnings = append(warnings, w)
			}
		}
		return warnings, strings.Count(strings.Join(check.Blocking, "\n"), mismatch)
	}
	run := func() ImportCheck {
		check, err := CheckBoardForImportProblems(root)
		testassert.NoErr(t, err)
		return check
	}
	// One member is still working: the batch problem concerns it, and blocks once.
	testassert.NoErr(t, os.Rename(filepath.Join(root, "working", first), filepath.Join(root, "done", first)))
	warnings, blocking := matching(run())
	testassert.False(t, len(warnings) != 0 || blocking == 0, "a batch problem with an active member blocks: warnings %+v blocking %d", warnings, blocking)
	// Every member closed: the problem is one warning that names the whole batch.
	testassert.NoErr(t, os.Rename(filepath.Join(root, "working", second), filepath.Join(root, "done", second)))
	warnings, blocking = matching(run())
	want := []string{first, second}
	slices.Sort(want)
	testassert.False(t, len(warnings) == 0 || blocking != 0, "closed members: warnings %+v blocking %d", warnings, blocking)
	seen := map[string]bool{}
	for _, w := range warnings {
		testassert.False(t, !reflect.DeepEqual(w.TaskIDs, want) || seen[w.Message], "each warning names every card of the batch once: %+v", warnings)
		seen[w.Message] = true
	}
	// The same checks reach the problem through both cards, and report it once per message.
	testassert.Len(t, warnings, 1, "a batch problem is one warning, not one per checked card: %+v", warnings)
}

func TestImportCheckLeavesAnUnrelatedActiveCardOutOfABatchProblem(t *testing.T) {
	root := tempBoard(t)
	closed, active := gateCard(t, root, "closed-batch"), gateCard(t, root, "active-batch")
	requirements := noReviewRequirements()
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-two-batches", Author: "coordinator", Basis: "two batches of one plan", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{closed, active}, Batches: []ReviewPlanBatch{
		{BatchID: "first", TaskIDs: []string{closed}, Base: sha("a"), TargetCommit: sha("b"), Requirements: requirements},
		{BatchID: "second", PreviousBatchID: "first", TaskIDs: []string{active}, Base: sha("b"), TargetCommit: sha("d"), Requirements: requirements},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	driftBatchTarget(t, root, "first", sha("c"))
	testassert.NoErr(t, os.Rename(filepath.Join(root, "working", closed), filepath.Join(root, "done", closed)))
	check, err := CheckBoardForImportProblems(root)
	testassert.NoErr(t, err)
	mismatch := sha("b") + " != batch target " + sha("c")
	testassert.NotContains(t, strings.Join(check.Blocking, "\n"), mismatch, "the problem of the closed batch must not block through the active card: %v", check.Blocking)
	var named [][]string
	for _, w := range check.Warnings {
		if strings.Contains(w.Message, mismatch) {
			named = append(named, w.TaskIDs)
		}
	}
	testassert.DeepEq(t, named, [][]string{{closed}}, "the warning names the closed batch alone: %v", named)
}

func TestImportCheckReportsABatchProblemOnceAcrossTheEvidenceAndGateChecks(t *testing.T) {
	root, ids, _ := seedGateCards(t, archiveRequirements(), "evidence-first", "evidence-second")
	// A published run makes the evidence check reach the batch problem too,
	// wrapped with the run ID, besides the import gate that reports it bare.
	gateRun(t, root, archiveInput(ids, "evidence-run", "PMQA"), emptyFindings())
	driftBatchTarget(t, root, "batch", sha("c"))
	for _, id := range ids {
		testassert.NoErr(t, os.Rename(filepath.Join(root, "working", id), filepath.Join(root, "done", id)))
	}
	check, err := CheckBoardForImportProblems(root)
	testassert.NoErr(t, err)
	mismatch := sha("b") + " != batch target " + sha("c")
	testassert.NotContains(t, strings.Join(check.Blocking, "\n"), mismatch, "a closed batch must not block: %v", check.Blocking)
	var named []ImportFinding
	for _, w := range check.Warnings {
		if strings.Contains(w.Message, mismatch) {
			named = append(named, w)
		}
	}
	want := slices.Clone(ids)
	slices.Sort(want)
	testassert.False(t, len(named) != 1 || !reflect.DeepEqual(named[0].TaskIDs, want), "one warning naming the whole batch, got %+v", named)
}

func TestImportAtomicRemnantRecognizesOnlyInterruptedWrites(t *testing.T) {
	const card = "done/20260901-bench-card-task"
	for rel, target := range map[string]string{
		".kander/groups/00000000-review-archive-group/runs/r/originals/.prompt.txt.3727038.1789464141307356827.tmp": ".kander/groups/00000000-review-archive-group/runs/r/originals/prompt.txt",
		".KANDER/versions/.x.json.1.2.tmp":       ".KANDER/versions/x.json",
		card + "/.spec.md.9999999999.1.tmp":      card + "/spec.md",
		card + "/attachments/.a.b.txt.12.34.tmp": card + "/attachments/a.b.txt",
		card + "/..hidden.1.2.tmp":               card + "/.hidden",
	} {
		got, ok := ImportAtomicRemnant(rel)
		testassert.CheckFalse(t, !ok || got != target, "%s: got %q %v, want %q", rel, got, ok, target)
	}
	for _, rel := range []string{
		".kander/versions/.prompt.txt.tmp",
		".kander/versions/.prompt.txt.abc.123.tmp",
		".kander/versions/prompt.txt.1.2.tmp",
		".kander/versions/.prompt.txt.0.2.tmp",
		".kander/versions/..1.2.tmp",
		card + "/.prompt.txt.1.0.tmp",
		card + "/.prompt.txt.12345678901.2.tmp",
		card + "/.prompt.txt.1.2.TMP",
		".a.1.2.tmp",
		"backlog/.a.1.2.tmp",
		"backlog/notes/.a.1.2.tmp",
		"unknown/20260901-bench-card-task/.a.1.2.tmp",
	} {
		target, ok := ImportAtomicRemnant(rel)
		testassert.CheckFalse(t, ok, "%s was taken for a remnant of %q", rel, target)
	}
}

func TestRecoverTransactionsLeavesAtomicWriteRemnants(t *testing.T) {
	root := t.TempDir()
	testassert.NoErr(t, InitStorage(root))
	cardPath, err := NewTask(root, "feature", "kept", "Kept", "en", false)
	testassert.NoErr(t, err)
	remnants := map[string]string{
		filepath.Join(root, ".kander", "versions", ".x.json.1.2.tmp"): "record bytes",
		filepath.Join(cardPath, ".spec.md.3.4.tmp"):                   "card bytes",
	}
	for path, text := range remnants {
		testkit.WriteFile(t, path, text)
	}
	testassert.NoErr(t, RecoverTransactions(root))
	for path, text := range remnants {
		testassert.Eq(t, testkit.ReadFile(t, path), text)
	}
}

func TestImportCheckPreservesUnresolvedHistoricalReviewAndRejectsDamage(t *testing.T) {
	s := defaultStrayBoard(t, "import-history")
	before := s.strayEvidence(t)
	code, _, problems, err := CheckBoard(s.root, nil, true)
	testassert.False(t, err != nil || code == 0 || !strings.Contains(strings.Join(problems, "\n"), "unplanned execution batch"), "normal gate: %d %v %v", code, problems, err)
	code, _, problems, err = CheckBoardForImport(s.root)
	testassert.False(t, err != nil || code != 0, "import storage consistency: %d %v %v", code, problems, err)
	testassert.DeepEq(t, s.strayEvidence(t), before, "import check changed historical bytes")
	// Import validation is a separate storage check; it grants neither closure
	// nor completion and cannot suppress a broken immutable report digest.
	testassert.Err(t, testassert.ErrOf(IntegrationReviewProgress(s.root, s.ids[0])), "import check bypassed ordinary completion")
	snapshot := mustReadSnapshot(t, s.root, s.ids[0])
	testkit.WriteFile(t, filepath.Join(snapshot.Entry.Path, "reviews", s.run.RunID, "report.md"), "tampered\n")
	code, _, _, err = CheckBoardForImport(s.root)
	testassert.False(t, err == nil && code == 0, "damaged historical original passed import consistency")
}

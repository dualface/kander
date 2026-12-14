package board

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestDeriveSize(t *testing.T) {
	cases := []struct {
		difficulty string
		scale      string
		wantSize   string
		wantOK     bool
	}{
		{"routine", "S", "small", true},
		{"routine", "M", "small", true},
		{"routine", "L", "large", true},
		{"standard", "S", "small", true},
		{"standard", "M", "small", true},
		{"standard", "L", "large", true},
		{"hard", "S", "large", true},
		{"hard", "M", "large", true},
		{"hard", "L", "large", true},
		{"frontier", "S", "large", true},
		{"frontier", "M", "large", true},
		{"frontier", "L", "large", true},
		// Partial evaluation
		{"hard", "", "large", true},
		{"frontier", "", "large", true},
		{"", "L", "large", true},
		{"routine", "", "", false},
		{"standard", "", "", false},
		{"", "S", "", false},
		{"", "M", "", false},
		{"", "", "", false},
	}
	for _, tc := range cases {
		got, ok := DeriveSize(tc.difficulty, tc.scale)
		testassert.CheckFalse(t, got != tc.wantSize || ok != tc.wantOK, "DeriveSize(%q, %q) = (%q, %v), want (%q, %v)", tc.difficulty, tc.scale, got, ok, tc.wantSize, tc.wantOK)
	}
}

func TestCardTextSize(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"small", "# T\n\n- SIZE: small\n", "small"},
		{"large", "# T\n\n- SIZE: large\n", "large"},
		{"missing SIZE", "# T\n\n- TYPE: Chore\n", "large"},
	} {
		got, err := CardTextSize(tc.text)
		testassert.NoErr(t, err, tc.name)
		testassert.Eq(t, got, tc.want, tc.name)
	}
	requireBoardCode(t, testassert.ErrOf(CardTextSize("# T\n\n- SIZE: medium\n")), "board.size_invalid", "invalid SIZE")
}

func TestAssessmentOfAndLegacyMapping(t *testing.T) {
	for _, tc := range []struct {
		name, size, text string
		want             Assessment
	}{
		{"legacy large", "large", "# T\n\n- SIZE: large\n", Assessment{Legacy: true, Difficulty: "hard", Risk: "high", Scale: "M"}},
		{"legacy small", "small", "# T\n\n- SIZE: small\n", Assessment{Legacy: true, Difficulty: "standard", Risk: "low", Scale: "S"}},
		{"new card", "large", "# T\n\n- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", Assessment{Present: true, Difficulty: "hard", Risk: "high", Scale: "M"}},
	} {
		got, err := AssessmentOf(tc.size, tc.text)
		testassert.NoErr(t, err, tc.name)
		testassert.Eq(t, got, tc.want, tc.name)
	}
	for name, text := range map[string]string{
		"partial lines":  "# T\n\n- SIZE: small\n- DIFFICULTY: routine\n",
		"duplicate line": "# T\n\n- SIZE: small\n- DIFFICULTY: routine\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n",
		"invalid value":  "# T\n\n- SIZE: small\n- DIFFICULTY: easy\n- RISK: low\n- SCALE: S\n",
	} {
		requireBoardCode(t, testassert.ErrOf(AssessmentOf("large", text)), "board.assessment_invalid", name)
	}
}

func TestRequiresCardReviewAndUsesReport(t *testing.T) {
	cases := []struct {
		name       string
		size       string
		text       string
		wantReview bool
		wantReport bool
	}{
		{"new routine/low/S", "small", "- SIZE: small\n- DIFFICULTY: routine\n- RISK: low\n- SCALE: S\n", false, false},
		{"new hard/high/M non-group", "large", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", false, true},
		{"new frontier", "large", "- SIZE: large\n- DIFFICULTY: frontier\n- RISK: low\n- SCALE: S\n", true, false},
		{"new scale L", "large", "- SIZE: large\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: L\n", true, true},
		{"new risk critical", "small", "- SIZE: small\n- DIFFICULTY: routine\n- RISK: critical\n- SCALE: S\n", true, false},
		{"new group member", "small", "- SIZE: small\n- DIFFICULTY: routine\n- RISK: low\n- SCALE: S\n- TASK_GROUP: 20261208-g-group\n", true, false},
		{"legacy large", "large", "- SIZE: large\n", true, true},
		{"legacy small", "small", "- SIZE: small\n", false, false},
		{"legacy small group", "small", "- SIZE: small\n- TASK_GROUP: 20261208-g-group\n", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testassert.CheckEq(t, RequiresCardReview(tc.size, tc.text), tc.wantReview, "RequiresCardReview")
			testassert.CheckEq(t, UsesReport(tc.size, tc.text), tc.wantReport, "UsesReport")
		})
	}
}

func TestAssessmentCreateAndImport(t *testing.T) {
	root := newTestBoard(t)
	createSnap := func(in NewTaskInput) Snapshot {
		t.Helper()
		p, err := NewTaskWithTransaction(root, in)
		testassert.NoErr(t, err)
		return mustReadSnapshot(t, root, filepath.Base(p))
	}

	// Empty assessment lines right after SIZE.
	s1 := createSnap(NewTaskInput{Kind: "chore", Slug: "empty-assess", Title: "Empty assess", Language: "en", Assessment: &Assessment{Present: true}})
	testassert.Contains(t, s1.Text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "missing assessment header lines:\n%s", s1.Text)
	testassert.False(t, !strings.Contains(s1.Text, "## IMPLEMENTATION") || !strings.Contains(s1.Text, "## SUMMARY"), "expected IMPLEMENTATION and SUMMARY for small default:\n%s", s1.Text)

	// --scale S with hard difficulty => derived SIZE large, but includes IMPLEMENTATION/SUMMARY.
	s2 := createSnap(NewTaskInput{Kind: "chore", Slug: "hard-s", Title: "Hard S", Language: "en", Assessment: &Assessment{Difficulty: "hard", Risk: "high", Scale: "S", Present: true}})
	testassert.Eq(t, MetadataFrom(s2.Text, FieldSize), "large")
	testassert.False(t, !strings.Contains(s2.Text, "## IMPLEMENTATION") || !strings.Contains(s2.Text, "## SUMMARY"), "SCALE S should include IMPLEMENTATION and SUMMARY")

	// --scale M with standard difficulty => derived SIZE small, omits IMPLEMENTATION/SUMMARY.
	s3 := createSnap(NewTaskInput{Kind: "chore", Slug: "std-m", Title: "Std M", Language: "en", Assessment: &Assessment{Difficulty: "standard", Risk: "medium", Scale: "M", Present: true}})
	testassert.Eq(t, MetadataFrom(s3.Text, FieldSize), "small")
	testassert.False(t, strings.Contains(s3.Text, "## IMPLEMENTATION") || strings.Contains(s3.Text, "## SUMMARY"), "SCALE M should omit IMPLEMENTATION and SUMMARY")

	// Undecided derived SIZE respects Large=true.
	s4 := createSnap(NewTaskInput{Kind: "chore", Slug: "undecided-large", Title: "Undecided large", Language: "en", Large: true, Assessment: &Assessment{Difficulty: "standard", Present: true}})
	testassert.Eq(t, MetadataFrom(s4.Text, FieldSize), "large", "undecided with Large=true")

	// Large=true conflicts with derived small.
	requireBoardCode(t, testassert.ErrOf(NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "conflict", Title: "Conflict", Language: "en", Large: true,
		Assessment: &Assessment{Difficulty: "standard", Scale: "S", Present: true},
	})), "board.size_conflicts_assessment")

	// Nil assessment writes legacy template without three lines.
	s5 := createSnap(NewTaskInput{Kind: "chore", Slug: "legacy-tpl", Title: "Legacy", Language: "en"})
	testassert.False(t, hasAnyAssessmentLine(s5.Text), "nil Assessment should render legacy template without assessment lines")

	// Import rejects assessment field lines inside section bodies.
	for _, field := range []string{FieldDifficulty, FieldRisk, FieldScale} {
		_, err := ImportTask(root, ImportRequest{
			SourceKey: "github://github.com/o/r/issues/99",
			Slug:      "bad-import-" + strings.ToLower(field),
			Title:     "Bad import",
			Kind:      "bug",
			Language:  "en",
			Contract: ImportContract{
				Goal:               "Goal\n- " + field + ": hard",
				UserDecisions:      "N/A",
				ExpectedOutcome:    "Outcome",
				AcceptanceCriteria: "- [ ] One",
				ThreatModel:        "N/A",
				OutOfScope:         "- None",
				Discussion:         "Note",
			},
			Files: []ImportFile{{Name: "source/a.txt", Data: []byte("ok")}},
		})
		testassert.Err(t, err, "expected import to reject %s line in section body", field)
	}
}

func TestAssessmentUpdateAndGates(t *testing.T) {
	root := newTestBoard(t)
	p, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "feature", Slug: "assess-flow", Title: "Assess flow", Language: "en",
		Assessment: &Assessment{Present: true},
	})
	testassert.NoErr(t, err)
	id := filepath.Base(p)
	snap := mustReadSnapshot(t, root, id)

	fillReady := func(text string) string {
		text = strings.Replace(text, "## GOAL\n\n- Hard requirement for every conversation related to this task: communicate with the user in \"en\".\n\n<FILL_IN>", "## GOAL\n\n- Hard requirement for every conversation related to this task: communicate with the user in \"en\".\n\nBuild feature", 1)
		text = strings.Replace(text, "## EXPECTED_OUTCOME\n\n<FILL_IN>", "## EXPECTED_OUTCOME\n\nWorks", 1)
		text = strings.Replace(text, "- [ ] <FILL_IN>", "- [ ] Criterion one", 1)
		text = strings.Replace(text, "## OUT_OF_SCOPE\n\n- <FILL_IN>", "## OUT_OF_SCOPE\n\n- None", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: PASS\n", 1)
		return text
	}

	// Updating with empty assessment still allowed in backlog, but moving to todo fails with board.assessment_required.
	testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: fillReady(snap.Text), ExpectedRevision: snap.Revision}))
	requireBoardCode(t, testassert.ErrOf(moveTaskForTest(root, id, "todo", MoveOptions{})), "board.assessment_required", "empty assessment todo gate")

	// Partial removal of assessment lines rejected.
	snap = mustReadSnapshot(t, root, id)
	removed := strings.Replace(snap.Text, "- RISK:\n", "", 1)
	requireBoardCode(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: removed, ExpectedRevision: snap.Revision}), "board.assessment_removed", "removed line")

	// Explicit conflicting SIZE rejected with hint.
	conflicting := strings.Replace(snap.Text, "- SIZE: small", "- SIZE: large", 1)
	conflicting = strings.Replace(conflicting, "- DIFFICULTY:", "- DIFFICULTY: standard", 1)
	conflicting = strings.Replace(conflicting, "- RISK:", "- RISK: low", 1)
	conflicting = strings.Replace(conflicting, "- SCALE:", "- SCALE: S", 1)
	requireBoardCode(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: conflicting, ExpectedRevision: snap.Revision}), "board.size_not_derived", "conflicting explicit SIZE")

	// Unchanged SIZE: small with DIFFICULTY: hard, RISK: high, SCALE: M => server derives SIZE: large.
	hardM := strings.Replace(snap.Text, "- DIFFICULTY:", "- DIFFICULTY: hard", 1)
	hardM = strings.Replace(hardM, "- RISK:", "- RISK: high", 1)
	hardM = strings.Replace(hardM, "- SCALE:", "- SCALE: M", 1)
	testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: hardM, ExpectedRevision: snap.Revision}))
	snap = mustReadSnapshot(t, root, id)
	testassert.Eq(t, MetadataFrom(snap.Text, FieldSize), "large", "derived SIZE")
	// hard/high/M non-group card enters todo WITHOUT CARD_REVIEW!
	testassert.NoErr(t, testassert.ErrOf(moveTaskForTest(root, id, "todo", MoveOptions{})), "hard/high/M non-group card should enter todo without CARD_REVIEW")

	// Frozen card: changing field without decision rejected.
	snap = mustReadSnapshot(t, root, id)
	raised := strings.Replace(snap.Text, "- DIFFICULTY: hard", "- DIFFICULTY: frontier", 1)
	requireBoardCode(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: raised, ExpectedRevision: snap.Revision}), "board.transaction_decision_required", "frozen raise without decision")

	// Frozen card: lowering field rejected EVEN WITH decision.
	lowered := strings.Replace(snap.Text, "- DIFFICULTY: hard", "- DIFFICULTY: standard", 1)
	requireBoardCode(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: lowered, ExpectedRevision: snap.Revision, ContractDecision: "user approved"}), "board.assessment_lowered", "frozen lower with decision")
	// Frozen card: raising field WITH decision accepted and recorded in CONTRACT_DECISIONS.
	testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: raised, ExpectedRevision: snap.Revision, ContractDecision: "user raised difficulty"}), "frozen raise with decision")
	snap = mustReadSnapshot(t, root, id)
	testassert.False(t, !strings.Contains(snap.Text, "CONTRACT_DECISIONS") || MetadataFrom(snap.Text, FieldDifficulty) != "frontier", "expected CONTRACT_DECISIONS and frontier:\n%s", snap.Text)
	// Done gate: SCALE: M requires report.md even if SUMMARY is filled.
	testassert.NoErr(t, testassert.ErrOf(moveTaskForTest(root, id, "working", MoveOptions{Owner: "codex"})))
	requireBoardCode(t, testassert.ErrOf(moveTaskForTest(root, id, "done", MoveOptions{Result: "completed"})), "board.complete_report_md_before_moving_a_large_task_to", "SCALE M done without report.md")
	snap = mustReadSnapshot(t, root, id)
	testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "report.md", Text: "# Report\n\nDone.\n", ExpectedRevision: snap.Revision}))
	snap = mustReadSnapshot(t, root, id)
	doneText, err := setMetadata(snap.Text, FieldResult, "completed")
	testassert.NoErr(t, err)
	testassert.NoErr(t, validateTarget(snap.Entry, "done", doneText), "SCALE M done document gate with report.md")

	// Done gate: SCALE: S with hard difficulty (derived SIZE: large) requires SUMMARY, not report.md.
	pS, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "hard-scale-s", Title: "Hard scale S", Language: "en",
		Assessment: &Assessment{Difficulty: "hard", Risk: "high", Scale: "S", Present: true},
	})
	testassert.NoErr(t, err)
	snapS := mustReadSnapshot(t, root, filepath.Base(pS))
	doneS, err := setMetadata(snapS.Text, FieldResult, "completed")
	testassert.NoErr(t, err)
	requireBoardCode(t, validateTarget(snapS.Entry, "done", doneS), "board.complete_the_summary_before_moving_a_small_task_to", "SCALE S done without SUMMARY")
	doneS = strings.Replace(doneS, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\nCompleted.", 1)
	testassert.NoErr(t, validateTarget(snapS.Entry, "done", doneS), "SCALE S done with SUMMARY (no report.md)")
}

func TestAssessmentLegacyFrozenAndUpgrade(t *testing.T) {
	root := newTestBoard(t)
	readyLegacy := func(slug, title string) (string, Snapshot) {
		t.Helper()
		p, err := NewTask(root, "chore", slug, title, "en", true)
		testassert.NoErr(t, err)
		id := filepath.Base(p)
		snap := mustReadSnapshot(t, root, id)
		body := strings.ReplaceAll(snap.Text, "<FILL_IN>", "Filled")
		body = strings.Replace(body, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: PASS\n- CARD_REVIEW: PASS\n", 1)
		testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: body, ExpectedRevision: snap.Revision}))
		testassert.NoErr(t, testassert.ErrOf(moveTaskForTest(root, id, "todo", MoveOptions{})))
		return id, mustReadSnapshot(t, root, id)
	}

	// Legacy-to-legacy SIZE large -> small with decision succeeds.
	id, snap := readyLegacy("legacy-lower", "Legacy lower")
	smaller := strings.Replace(snap.Text, "- SIZE: large", "- SIZE: small", 1)
	testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: smaller, ExpectedRevision: snap.Revision, ContractDecision: "user downsized legacy card"}), "legacy large->small should succeed")

	// Frozen legacy large card adding three lines below mapped hard/high/M is rejected.
	id2, snap2 := readyLegacy("legacy-add-low", "Legacy add low")
	addedLow := strings.Replace(snap2.Text, "- SIZE: large", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: medium\n- SCALE: M", 1)
	requireBoardCode(t, UpdateDocument(root, id2, UpdateOptions{Document: "spec.md", Text: addedLow, ExpectedRevision: snap2.Revision, ContractDecision: "user added fields"}), "board.assessment_lowered", "frozen legacy adding RISK medium")

	// Unfrozen backlog legacy card can add all three lines in one update.
	p3, err := NewTask(root, "chore", "legacy-backlog-add", "Legacy backlog add", "en", false)
	testassert.NoErr(t, err)
	id3 := filepath.Base(p3)
	snap3 := mustReadSnapshot(t, root, id3)
	added := strings.Replace(snap3.Text, "- SIZE: small", "- SIZE: small\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M", 1)
	testassert.NoErr(t, UpdateDocument(root, id3, UpdateOptions{Document: "spec.md", Text: added, ExpectedRevision: snap3.Revision}), "backlog legacy add 3 lines")
	testassert.Eq(t, MetadataFrom(mustReadSnapshot(t, root, id3).Text, FieldSize), "large", "backlog legacy upgraded to hard/M should derive SIZE: large")

	// Stored SIZE mismatch in todo gate (e.g. written by older server).
	p4, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "stale-size-todo", Title: "Stale size", Language: "en",
		Assessment: &Assessment{Difficulty: "hard", Risk: "high", Scale: "M", Present: true},
	})
	testassert.NoErr(t, err)
	id4 := filepath.Base(p4)
	snap4 := mustReadSnapshot(t, root, id4)
	body4 := strings.Replace(strings.ReplaceAll(snap4.Text, "<FILL_IN>", "Filled"), "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: PASS\n", 1)
	testassert.NoErr(t, UpdateDocument(root, id4, UpdateOptions{Document: "spec.md", Text: body4, ExpectedRevision: snap4.Revision}))
	// Simulate an older server having stored SIZE: small on disk.
	snap4 = mustReadSnapshot(t, root, id4)
	testkit.WriteFile(t, snap4.Entry.Document, strings.Replace(snap4.Text, "- SIZE: large", "- SIZE: small", 1))
	requireBoardCode(t, testassert.ErrOf(moveTaskForTest(root, id4, "todo", MoveOptions{})), "board.size_not_derived", "stale SIZE todo gate")
}

func newTestBoard(t *testing.T) string {
	t.Helper()
	root, _, _, err := InitBoard(t.TempDir())
	testassert.NoErr(t, err)
	return root
}

func moveTaskForTest(root, id, target string, opts MoveOptions) (Entry, error) {
	b, err := LoadBoard(root)
	if err != nil {
		return Entry{}, err
	}
	e, err := Locate(b, id)
	if err != nil {
		return Entry{}, err
	}
	return MoveWithOptions(e, root, target, opts)
}

func testTaskSummary(root, taskID string) (TaskSummary, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return TaskSummary{}, err
	}
	scanned, err := ScanTargets(root, []string{id})
	if err != nil {
		return TaskSummary{}, err
	}
	entry, err := Locate(scanned, id)
	if err != nil {
		return TaskSummary{}, err
	}
	text, err := scanned.Document(entry.TaskID)
	if err != nil {
		return TaskSummary{}, err
	}
	summary := TaskSummaryOf(entry, text)
	summary.Document = text
	return summary, nil
}

func TestBoardPayloadMatchesScanFieldsAndIgnoresInvalidWithoutWarning(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	testassert.Eq(t, newCard("feature", "web-payload", "中文看板", false), 0, "new code")
	taskID := todayID("web-payload")
	testkit.WriteFile(t, filepath.Join(root, "backlog", "notes.md"), "随手记")

	oldErr := os.Stderr
	r, w, err := os.Pipe()
	testassert.NoErr(t, err)
	os.Stderr = w
	payload, err := BoardPayloadContext(t.Context(), root)
	_ = w.Close()
	os.Stderr = oldErr
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	_ = r.Close()
	testassert.NoErr(t, err)
	testassert.Eq(t, buf.Len(), 0, "BoardPayloadContext wrote stderr: %s", buf.String())
	testassert.Len(t, payload.Tasks, 1, "tasks")
	task := payload.Tasks[0]
	testassert.False(t, task.TaskID != taskID || task.Title != "中文看板" || task.State != "backlog", "summary %+v", task)
	testassert.False(t, task.Kind != "small" || task.Type != "Feature" || task.Document != "", "kind/type/document %+v", task)
	testassert.False(t, task.Time == "" || task.Time == "-", "time %q", task.Time)

	_, _, stderr := capture(t, loadBoardCmd)
	testassert.Contains(t, stderr, "kander check", "LoadBoard should warn: %s", stderr)
}

func TestTaskSummaryTaskGroupLegacyAndCurrent(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := mustNewCard(t, "chore", "web-task-group", "分组", false)
	path := filepath.Join(root, "backlog", taskID, "spec.md")

	setMeta(t, path, "- TASK_GROUP:\n", "")
	payload, err := BoardPayloadContext(t.Context(), root)
	testassert.NoErr(t, err)
	testassert.Eq(t, payload.Tasks[0].TaskGroup, "", "missing group")

	legacy := "20260820-legacy-web-group"
	setMeta(t, path, "## DISCUSSION\n\n", "## DISCUSSION\n\nTASK_GROUP: "+legacy+"\nPREREQUISITES: N/A\n\n")
	detail, err := testTaskSummary(root, taskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, detail.TaskGroup, legacy, "legacy group")
	testassert.Contains(t, detail.Document, "# 分组", "document %s", detail.Document)

	current := "20260820-current-web-group"
	text := testkit.ReadFile(t, path)
	if !strings.Contains(text, "- TASK_GROUP:") {
		text = strings.Replace(text, "- OWNER:", "- TASK_GROUP: "+current+"\n- OWNER:", 1)
	} else {
		text = strings.Replace(text, "- TASK_GROUP:\n", "- TASK_GROUP: "+current+"\n", 1)
	}
	testkit.WriteFile(t, path, text)
	detail, err = testTaskSummary(root, taskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, detail.TaskGroup, current, "current group")
}

func TestTargetedScanAndBoardPayloadContextErrors(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	testassert.Eq(t, newCard("feature", "target-card", "目标卡", false), 0, "new target code")
	testassert.Eq(t, newCard("chore", "other-card", "无关卡", false), 0, "new other code")
	targetID := todayID("target-card")
	otherID := todayID("other-card")
	otherPath := filepath.Join(root, "backlog", otherID, "spec.md")
	testassert.NoErr(t, os.WriteFile(otherPath, []byte("not-utf8\xff\xfe"), 0o644))

	detail, err := testTaskSummary(root, targetID)
	testassert.NoErr(t, err)
	testassert.False(t, detail.TaskID != targetID || detail.Title != "目标卡" || !strings.Contains(detail.Document, "# 目标卡"), "detail %+v", detail)
	testassert.False(t, strings.Contains(detail.Document, "无关卡") || strings.Contains(detail.Document, "not-utf8"), "targeted payload included an unrelated body")

	scanned, err := ScanTargets(root, []string{targetID})
	testassert.NoErr(t, err)
	testassert.NoKey(t, scanned.Entries, otherID, "targeted scan retained an unrelated entry")
	testassert.Err(t, testassert.ErrOf(scanned.Document(otherID)), "unrelated document was captured")
	entry, err := Locate(scanned, targetID)
	testassert.NoErr(t, err)
	text, err := scanned.Document(targetID)
	testassert.NoErr(t, err)
	want := TaskSummaryOf(entry, text)
	testassert.False(t, detail.Title != want.Title || detail.Kind != want.Kind || detail.Type != want.Type || detail.State != want.State, "summary mismatch got %+v want %+v", detail, want)

	board, err := BoardPayloadContext(t.Context(), root)
	testassert.Err(t, err, "full payload should fail on invalid sibling UTF-8: %+v", board)
}

func TestTargetedScanKeepsDuplicateAndSizeChecks(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	testassert.Eq(t, newCard("feature", "dup-size", "大卡", true), 0, "new code")
	id := todayID("dup-size")
	detail, err := testTaskSummary(root, id)
	testassert.NoErr(t, err)
	testassert.False(t, detail.Kind != "large" || MetadataFrom(detail.Document, FieldLanguage) == "", "size/language %+v", detail)

	src := filepath.Join(root, "backlog", id, "spec.md")
	testkit.WriteFile(t, filepath.Join(root, "todo", id, "spec.md"), testkit.ReadFile(t, src))
	testassert.Err(t, testassert.ErrOf(testTaskSummary(root, id)), "duplicate id must fail targeted locate")
}

func TestTaskSummaryCarriesExecutionMetadata(t *testing.T) {
	text := "# t\n\n- SESSION: claude s1\n- WINDOW: herdr:w1:t1:w1:p1\n"
	summary := TaskSummaryOf(Entry{TaskID: "x", State: "working"}, text)
	testassert.False(t, summary.Session != "claude s1" || summary.Window != "herdr:w1:t1:w1:p1", "summary %+v", summary)
	empty := TaskSummaryOf(Entry{TaskID: "y", State: "backlog"}, "# t\n")
	testassert.False(t, empty.Session != "" || empty.Window != "", "summary %+v", empty)
}

const pinHeader = "# Card\n\n- TYPE: Chore\n- SIZE: small\n- OWNER:\n- RESULT:\n"

func TestParseCardPinsReadsOnlyTheHeader(t *testing.T) {
	text := pinHeader + "- EXEC_AGENT: my_agent\n- EXEC_MODEL: org_model.v2[1m]\n- EXEC_EFFORT: auto\n- REVIEW_SECURITY_AGENT: pi\n\n## GOAL\n\n- REVIEW_PMQA_AGENT: grok\n- EXEC_AGENT: codex\n"
	pins, err := ParseCardPins(text)
	testassert.NoErr(t, err)
	testassert.Eq(t, pins.Exec, (StagePin{Agent: "my_agent", Model: "org_model.v2[1m]"}), "exec=%+v", pins.Exec)
	testassert.False(t, pins.Review["PMQA"].Forced() || pins.Review["Security"] != (StagePin{Agent: "pi"}) || !pins.Any(), "review=%+v", pins.Review)
	body, err := ParseCardPins(pinHeader + "\n## GOAL\n\n- EXEC_AGENT: codex\n")
	testassert.False(t, err != nil || body.Any(), "body line took effect: %+v %v", body, err)
}

func TestParseCardPinsRejectsInvalidHeaders(t *testing.T) {
	for name, lines := range map[string]string{
		"duplicate":        "- EXEC_AGENT: claude\n- EXEC_AGENT: codex\n",
		"duplicate record": "- EXEC_AGENT: claude\n- EXEC_RESOLVED: a\n- EXEC_RESOLVED: b\n",
		"model only":       "- EXEC_MODEL: m1\n",
		"effort only":      "- REVIEW_PMQA_EFFORT: high\n",
		"agent pattern":    "- EXEC_AGENT: Claude\n",
		"option model":     "- EXEC_AGENT: claude\n- EXEC_MODEL: -x\n",
		"spaced effort":    "- EXEC_AGENT: claude\n- EXEC_EFFORT: very high\n",
		"non ascii":        "- EXEC_AGENT: claude\n- EXEC_MODEL: 模型\n",
	} {
		testassert.Err(t, testassert.ErrOf(ParseCardPins(pinHeader+lines+"\n## GOAL\n")), "%s: accepted", name)
	}
}

func TestResolvedRecordsKeepUnpinnedCardsUnchanged(t *testing.T) {
	plain := pinHeader + "\n## GOAL\n\n- EXEC_AGENT: codex\n"
	got, err := WithResolvedRecord(plain, FieldExecResolved, "agent=x(cli)")
	testassert.False(t, err != nil || got != plain, "unpinned card changed: %q %v", got, err)
	testassert.Eq(t, WithoutResolvedRecords(plain), plain, "stripping changed an unpinned card")

	pinned := pinHeader + "- EXEC_AGENT: claude\n\n## GOAL\n\n- EXEC_RESOLVED: body stays\n"
	written, err := WithResolvedRecord(pinned, FieldExecResolved, "agent=claude(forced)")
	testassert.NoErr(t, err)
	want := pinHeader + "- EXEC_AGENT: claude\n- EXEC_RESOLVED: agent=claude(forced)\n\n## GOAL\n\n- EXEC_RESOLVED: body stays\n"
	testassert.Eq(t, written, want, "insert=%q", written)
	rewritten, err := WithResolvedRecord(written, FieldExecResolved, "agent=claude(cli)")
	testassert.False(t, err != nil || strings.Count(rewritten, "- EXEC_RESOLVED: agent=") != 1 || !strings.Contains(rewritten, "agent=claude(cli)"), "replace=%q %v", rewritten, err)
	review, err := WithResolvedRecord(rewritten, ReviewResolvedField("Security"), "agent=pi(forced)")
	testassert.False(t, err != nil || !strings.Contains(review, "- REVIEW_SECURITY_RESOLVED: agent=pi(forced)\n"), "review record=%q %v", review, err)
	testassert.Eq(t, WithoutResolvedRecords(review), pinned, "strip")
}

func TestUpdateProtectsPinsAndRecords(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "pin-update", false)
	updateSnapshot(t, root, s, strings.Replace(readyText(s), "- RESULT:\n", "- RESULT:\n- EXEC_AGENT: claude\n", 1))
	todo := mustMoveEntry(t, root, transactionSnapshot(t, root, s.Entry.TaskID).Entry, "todo")
	s = transactionSnapshot(t, root, todo.TaskID)
	update := func(text, decision string) error {
		return UpdateDocument(root, todo.TaskID, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision, ContractDecision: decision})
	}

	testassert.Err(t, update(strings.Replace(s.Text, "- EXEC_AGENT: claude\n", "- EXEC_AGENT: codex\n", 1), ""), "a frozen pin changed without a contract decision")
	testassert.ErrContains(t, update(strings.Replace(s.Text, "- RESULT:\n", "- RESULT:\n- EXEC_RESOLVED: agent=claude(forced)\n", 1), ""), FieldExecResolved, "an update wrote a managed record")
	testassert.Err(t, update(strings.Replace(s.Text, "- EXEC_AGENT: claude\n", "- EXEC_AGENT: claude\n- EXEC_AGENT: claude\n", 1), "dup"), "a repeated pin line was accepted")
	// Pin-like lines in the body are ordinary text: no decision is needed.
	testassert.NoErr(t, update(strings.Replace(s.Text, "## DISCUSSION\n", "## DISCUSSION\n\n- EXEC_AGENT: grok\n- EXEC_RESOLVED: example\n", 1), ""))
	s = transactionSnapshot(t, root, todo.TaskID)
	testassert.NoErr(t, update(strings.Replace(s.Text, "- EXEC_AGENT: claude\n", "- EXEC_AGENT: codex\n", 1), "user approved codex"))
	testassert.Contains(t, transactionSnapshot(t, root, todo.TaskID).Text, `"EXEC_AGENT": "- EXEC_AGENT: codex"`, "decision record")
}

func TestValidateCardPinsRejectsAModelTheStartTemplateDropsIt(t *testing.T) {
	cfg := config.DefaultConfig()
	modelPin := func(agent string) CardPins { return CardPins{Exec: StagePin{Agent: agent, Model: "m1"}} }
	err := ValidateCardPins(cfg, modelPin("droid"))
	testassert.ErrContains(t, err, FieldExecModel)
	testassert.ErrContains(t, err, "droid")
	testassert.NoErr(t, ValidateCardPins(cfg, modelPin("claude")), "claude model pin")
}

func TestTodoGateAndCheckValidatePins(t *testing.T) {
	root := tempBoard(t)
	bad := transactionCard(t, root, "pin-gate", false)
	updateSnapshot(t, root, bad, strings.Replace(readyText(bad), "- RESULT:\n", "- RESULT:\n- EXEC_AGENT: cursor\n- EXEC_EFFORT: high\n", 1))
	bad = transactionSnapshot(t, root, bad.Entry.TaskID)
	testassert.ErrContains(t, testassert.ErrOf(MoveEntry(bad.Entry, root, "todo")), "EXEC_EFFORT", "todo gate")

	plain := transactionCard(t, root, "pin-plain", false)
	updateSnapshot(t, root, plain, readyText(plain))
	moved := mustMoveEntry(t, root, transactionSnapshot(t, root, plain.Entry.TaskID).Entry, "todo")
	code, _, stderr, err := CheckBoard(root, nil, false)
	testassert.False(t, err != nil || strings.Contains(strings.Join(stderr, "\n"), "pin-plain"), "unpinned card reported: code=%d %v %v", code, stderr, err)
	// A card edited outside the controlled path is still caught by check.
	text := strings.Replace(transactionSnapshot(t, root, moved.TaskID).Text, "- RESULT:\n", "- RESULT:\n- EXEC_MODEL: m1\n", 1)
	testkit.WriteFile(t, moved.Document, text)
	code, _, stderr, err = CheckBoard(root, nil, false)
	testassert.False(t, err != nil || code == 0 || !strings.Contains(strings.Join(stderr, "\n"), "EXEC_AGENT"), "check code=%d stderr=%v err=%v", code, stderr, err)
}

func TestHistoricalReviewRolesWriteTheFoldedRecord(t *testing.T) {
	pinned := pinHeader + "- REVIEW_PMQA_AGENT: grok\n\n## GOAL\n"
	for role, want := range map[string]string{"PM": "REVIEW_PMQA_RESOLVED", "QA": "REVIEW_PMQA_RESOLVED", "CSA": "REVIEW_SECURITY_RESOLVED", "Hacker": "REVIEW_SECURITY_RESOLVED"} {
		got, err := WithResolvedRecord(pinned, ReviewResolvedField(role), "agent=grok(forced)")
		testassert.False(t, err != nil || !strings.Contains(got, "- "+want+": agent=grok(forced)\n"), "%s: %q %v", role, got, err)
	}
	testassert.Err(t, testassert.ErrOf(WithResolvedRecord(pinned, "REVIEW_OTHER_RESOLVED", "x")), "an unknown record name was written")
}

// TestEmbeddedFilesUseLF keeps carriage returns out of the binary. A Windows
// checkout that converted line endings embedded CRLF files, and a new card
// got mixed line endings once a metadata write replaced a CRLF line with LF.
func TestEmbeddedFilesUseLF(t *testing.T) {
	count := 0
	err := fs.WalkDir(templateFS, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(templateFS, name)
		if err != nil {
			return err
		}
		count++
		testassert.CheckFalse(t, bytes.IndexByte(data, '\r') >= 0, "%s contains a carriage return", name)
		return nil
	})
	testassert.NoErr(t, err)
	testassert.NotEq(t, count, 0, "no embedded file found")
}

func TestUpdateRejectionsCarryRecoveryHint(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "update-hints", false)
	old := readyText(s)
	header := func(line string) string { return strings.Replace(old, "- RESULT:", "- RESULT:\n"+line, 1) }
	field := func(name, value string) string {
		return FieldLineRe(name).ReplaceAllString(old, "- "+name+": "+value)
	}
	section := func(name string) string { return strings.TrimRight(old, "\n") + "\n\n## " + name + "\n\nmisplaced\n" }
	cases := []struct {
		name, next, state, hint string
	}{
		{"OWNER", field(FieldOwner, "someone"), "backlog", "board.update_hint_owner"},
		{"STARTED_AT", field(FieldStartedAt, "2026-01-01 00:00"), "backlog", "board.update_hint_owner"},
		{"SESSION", field(FieldSession, "x"), "backlog", "board.update_hint_session"},
		{"WINDOW", field(FieldWindow, "x"), "backlog", "board.update_hint_session"},
		{"FINISHED_AT", field(FieldFinishedAt, "2026-01-01 00:00"), "backlog", "board.update_hint_result"},
		{"RESULT", field(FieldResult, "completed"), "backlog", "board.update_hint_result"},
		{"LANGUAGE", field(FieldLanguage, "ja"), "backlog", "board.update_hint_created"},
		{"CREATED_AT", field(FieldCreatedAt, "2020-01-01 00:00"), "backlog", "board.update_hint_created"},
		{"DISPATCH_ID", header("- DISPATCH_ID: x"), "backlog", "board.update_hint_dispatch_field"},
		{"EXECUTION_EPOCH", header("- EXECUTION_EPOCH: 1"), "backlog", "board.update_hint_dispatch_field"},
		{"REVISION", header("- REVISION: 9"), "backlog", "board.update_hint_internal"},
		{"OPERATION_ID", header("- OPERATION_ID: x"), "backlog", "board.update_hint_internal"},
		{"REVIEWS field", header("- REVIEWS: x"), "backlog", "board.update_hint_internal"},
		{"EXEC_RESOLVED", header("- " + FieldExecResolved + ": x"), "backlog", "board.update_hint_resolved"},
		{"REVIEWS section", section("REVIEWS"), "backlog", "board.update_hint_reviews_section"},
		{"DISPATCHES section", section("DISPATCHES"), "backlog", "board.update_hint_dispatches_section"},
		{"REVIEW_DISPOSITIONS section", section("REVIEW_DISPOSITIONS"), "backlog", "board.update_hint_dispositions_section"},
		{"CONTRACT_DECISIONS section", section("CONTRACT_DECISIONS"), "backlog", "board.update_hint_contract_decisions_section"},
		{"LIFECYCLE_DECISION section", section("LIFECYCLE_DECISION"), "backlog", "board.update_hint_lifecycle_section"},
		{"duplicate section", section(SectionGoal), "backlog", "board.update_hint_duplicate"},
		{"duplicate field", header("- SIZE: small"), "backlog", "board.update_hint_duplicate"},
		{"frozen contract", strings.Replace(old, "已确定的任务范围", "改写的目标", 1), "todo", "board.update_hint_frozen"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			testassert.NotEq(t, c.next, old, "fixture did not change the card")
			_, err := validSpecUpdate("20260101-hint-task", old, c.next, c.state, "")
			testassert.ErrContains(t, err, config.Text(c.hint), "missing %s", c.hint)
		})
	}
	err := UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "reviews/x.md", Text: "x", ExpectedRevision: s.Revision})
	testassert.ErrContains(t, err, config.Text("board.update_hint_managed_path"), "managed path hint missing")
}

func TestMoveDecisionErrorKeepsSharedText(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "move-text", false)
	_, err := MoveWithOptions(s.Entry, root, "archived", MoveOptions{Result: "cancelled"})
	testassert.False(t, err == nil || err.Error() != config.Text("board.transaction_decision_required"), "move error text changed: %v", err)
}

// lineEndingCard returns a working card whose body holds managed fields, the
// LIFECYCLE_DECISION section of its claim, and a multi-line CONTRACT_DECISIONS
// section.
func lineEndingCard(t *testing.T, root, slug string) Snapshot {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	updateSnapshot(t, root, s, readyText(s))
	todo := mustMoveEntry(t, root, transactionSnapshot(t, root, s.Entry.TaskID).Entry, "todo")
	working := mustMove(t, root, todo, "working", MoveOptions{Owner: "codex"})
	s = transactionSnapshot(t, root, working.TaskID)
	testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{
		Document:         "spec.md",
		Text:             strings.Replace(s.Text, "## GOAL\n\n已确定的任务范围", "## GOAL\n\n调整后的任务范围", 1),
		ExpectedRevision: s.Revision,
		ContractDecision: "用户同意调整目标",
	}))
	s = transactionSnapshot(t, root, working.TaskID)
	for _, section := range []string{"\n## LIFECYCLE_DECISION\n", "\n## CONTRACT_DECISIONS\n"} {
		testassert.Contains(t, s.Text, section, "fixture lacks %q:\n%s", section, s.Text)
	}
	return s
}

func crlf(text string) string { return strings.ReplaceAll(text, "\n", "\r\n") }

// writeCardBytes replaces the stored body the way a CRLF build or a Windows
// editor left it, and returns the snapshot of that body.
func writeCardBytes(t *testing.T, root string, s Snapshot, text string) Snapshot {
	t.Helper()
	testkit.WriteFile(t, s.Entry.Document, text)
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.Eq(t, s.Text, text, "the snapshot does not show the written body")
	return s
}

func storedCardBytes(t *testing.T, root, id string) string {
	t.Helper()
	return testkit.ReadFile(t, transactionSnapshot(t, root, id).Entry.Document)
}

func withSummary(text string) string {
	return strings.Replace(text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\n已实现。", 1)
}

func TestUpdateLineEndingPreservation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		slug      string
		cardCRLF  bool
		inputCRLF bool
	}{
		{"lf_on_crlf_card", "crlf-card", true, false},
		{"crlf_on_lf_card", "lf-card", false, true},
		{"lf_on_lf_card", "lf-lf-card", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			s := lineEndingCard(t, root, tc.slug)
			lf := withSummary(s.Text)
			if tc.cardCRLF {
				s = writeCardBytes(t, root, s, crlf(s.Text))
			}
			submitted, want := lf, lf
			if tc.inputCRLF {
				submitted = crlf(lf)
			}
			if tc.cardCRLF {
				want = crlf(lf)
			}
			testassert.NoErr(t, tryUpdate(root, s, submitted), tc.name)
			testassert.Eq(t, storedCardBytes(t, root, s.Entry.TaskID), want, "stored line endings")
		})
	}
}

func TestUpdateRejectsProtectedChangesWhateverTheLineEndings(t *testing.T) {
	changes := map[string]struct {
		edit func(string) string
		code string
	}{
		"managed field": {func(text string) string {
			return strings.Replace(text, "- OWNER: codex", "- OWNER: claude", 1)
		}, "board.transaction_managed"},
		"managed section": {func(text string) string {
			return strings.Replace(text, "用户同意调整目标", "用户同意其他目标", 1)
		}, "board.transaction_managed"},
		"frozen section": {func(text string) string {
			return strings.Replace(text, "调整后的任务范围", "未经决策的目标", 1)
		}, "board.transaction_decision_required"},
	}
	endings := map[string]func(string) string{"LF": func(text string) string { return text }, "CRLF": crlf}
	root := tempBoard(t)
	base := lineEndingCard(t, root, "protected-card")
	for cardName, card := range endings {
		s := writeCardBytes(t, root, base, card(base.Text))
		for submissionName, submission := range endings {
			for changeName, change := range changes {
				label := cardName + " card, " + submissionName + " submission, " + changeName
				next := change.edit(base.Text)
				testassert.NotEq(t, next, base.Text, "%s: fixture did not change the card", label)
				requireBoardCode(t, tryUpdate(root, s, submission(next)), change.code, label)
			}
		}
	}
}

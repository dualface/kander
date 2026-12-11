package board

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		if got != tc.wantSize || ok != tc.wantOK {
			t.Errorf("DeriveSize(%q, %q) = (%q, %v), want (%q, %v)", tc.difficulty, tc.scale, got, ok, tc.wantSize, tc.wantOK)
		}
	}
}

func TestCardTextSize(t *testing.T) {
	if got, err := CardTextSize("# T\n\n- SIZE: small\n"); err != nil || got != "small" {
		t.Fatalf("small: got (%q, %v)", got, err)
	}
	if got, err := CardTextSize("# T\n\n- SIZE: large\n"); err != nil || got != "large" {
		t.Fatalf("large: got (%q, %v)", got, err)
	}
	if got, err := CardTextSize("# T\n\n- TYPE: Chore\n"); err != nil || got != "large" {
		t.Fatalf("missing SIZE: got (%q, %v), want (large, nil)", got, err)
	}
	if _, err := CardTextSize("# T\n\n- SIZE: medium\n"); !hasBoardCode(err, "board.size_invalid") {
		t.Fatalf("invalid SIZE: got %v, want board.size_invalid", err)
	}
}

func TestAssessmentOfAndLegacyMapping(t *testing.T) {
	legacyLarge, err := AssessmentOf("large", "# T\n\n- SIZE: large\n")
	if err != nil {
		t.Fatal(err)
	}
	if !legacyLarge.Legacy || legacyLarge.Present || legacyLarge.Difficulty != "hard" || legacyLarge.Risk != "high" || legacyLarge.Scale != "M" {
		t.Fatalf("legacy large = %+v", legacyLarge)
	}

	legacySmall, err := AssessmentOf("small", "# T\n\n- SIZE: small\n")
	if err != nil {
		t.Fatal(err)
	}
	if !legacySmall.Legacy || legacySmall.Present || legacySmall.Difficulty != "standard" || legacySmall.Risk != "low" || legacySmall.Scale != "S" {
		t.Fatalf("legacy small = %+v", legacySmall)
	}

	newCard, err := AssessmentOf("large", "# T\n\n- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n")
	if err != nil {
		t.Fatal(err)
	}
	if newCard.Legacy || !newCard.Present || newCard.Difficulty != "hard" || newCard.Risk != "high" || newCard.Scale != "M" {
		t.Fatalf("new card = %+v", newCard)
	}

	// Partial lines rejected.
	if _, err := AssessmentOf("large", "# T\n\n- SIZE: small\n- DIFFICULTY: routine\n"); !hasBoardCode(err, "board.assessment_invalid") {
		t.Fatalf("partial lines: %v", err)
	}
	// Duplicate line rejected.
	if _, err := AssessmentOf("large", "# T\n\n- SIZE: small\n- DIFFICULTY: routine\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n"); !hasBoardCode(err, "board.assessment_invalid") {
		t.Fatalf("duplicate line: %v", err)
	}
	// Invalid value rejected.
	if _, err := AssessmentOf("large", "# T\n\n- SIZE: small\n- DIFFICULTY: easy\n- RISK: low\n- SCALE: S\n"); !hasBoardCode(err, "board.assessment_invalid") {
		t.Fatalf("invalid value: %v", err)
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
			if got := RequiresCardReview(tc.size, tc.text); got != tc.wantReview {
				t.Errorf("RequiresCardReview = %v, want %v", got, tc.wantReview)
			}
			if got := UsesReport(tc.size, tc.text); got != tc.wantReport {
				t.Errorf("UsesReport = %v, want %v", got, tc.wantReport)
			}
		})
	}
}

func TestAssessmentCreateAndImport(t *testing.T) {
	root := newTestBoard(t)

	// Empty assessment lines right after SIZE.
	p1, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "empty-assess", Title: "Empty assess", Language: "en",
		Assessment: &Assessment{Present: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	id1 := filepath.Base(p1)
	s1, err := ReadSnapshot(root, id1)
	if err != nil {
		t.Fatal(err)
	}
	wantHeader := "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n"
	if !strings.Contains(s1.Text, wantHeader) {
		t.Fatalf("missing assessment header lines:\n%s", s1.Text)
	}
	if !strings.Contains(s1.Text, "## IMPLEMENTATION") || !strings.Contains(s1.Text, "## SUMMARY") {
		t.Fatalf("expected IMPLEMENTATION and SUMMARY for small default:\n%s", s1.Text)
	}

	// --scale S with hard difficulty => derived SIZE large, but includes IMPLEMENTATION/SUMMARY.
	p2, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "hard-s", Title: "Hard S", Language: "en",
		Assessment: &Assessment{Difficulty: "hard", Risk: "high", Scale: "S", Present: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := ReadSnapshot(root, filepath.Base(p2))
	if err != nil {
		t.Fatal(err)
	}
	if MetadataFrom(s2.Text, FieldSize) != "large" {
		t.Fatalf("SIZE = %q, want large", MetadataFrom(s2.Text, FieldSize))
	}
	if !strings.Contains(s2.Text, "## IMPLEMENTATION") || !strings.Contains(s2.Text, "## SUMMARY") {
		t.Fatalf("SCALE S should include IMPLEMENTATION and SUMMARY")
	}

	// --scale M with standard difficulty => derived SIZE small, omits IMPLEMENTATION/SUMMARY.
	p3, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "std-m", Title: "Std M", Language: "en",
		Assessment: &Assessment{Difficulty: "standard", Risk: "medium", Scale: "M", Present: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	s3, err := ReadSnapshot(root, filepath.Base(p3))
	if err != nil {
		t.Fatal(err)
	}
	if MetadataFrom(s3.Text, FieldSize) != "small" {
		t.Fatalf("SIZE = %q, want small", MetadataFrom(s3.Text, FieldSize))
	}
	if strings.Contains(s3.Text, "## IMPLEMENTATION") || strings.Contains(s3.Text, "## SUMMARY") {
		t.Fatalf("SCALE M should omit IMPLEMENTATION and SUMMARY")
	}

	// Undecided derived SIZE respects Large=true.
	p4, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "undecided-large", Title: "Undecided large", Language: "en",
		Large:      true,
		Assessment: &Assessment{Difficulty: "standard", Present: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	s4, err := ReadSnapshot(root, filepath.Base(p4))
	if err != nil {
		t.Fatal(err)
	}
	if MetadataFrom(s4.Text, FieldSize) != "large" {
		t.Fatalf("undecided with Large=true: SIZE = %q, want large", MetadataFrom(s4.Text, FieldSize))
	}

	// Large=true conflicts with derived small.
	if _, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "conflict", Title: "Conflict", Language: "en",
		Large:      true,
		Assessment: &Assessment{Difficulty: "standard", Scale: "S", Present: true},
	}); !hasBoardCode(err, "board.size_conflicts_assessment") {
		t.Fatalf("expected board.size_conflicts_assessment, got %v", err)
	}

	// Nil assessment writes legacy template without three lines.
	p5, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "legacy-tpl", Title: "Legacy", Language: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	s5, err := ReadSnapshot(root, filepath.Base(p5))
	if err != nil {
		t.Fatal(err)
	}
	if hasAnyAssessmentLine(s5.Text) {
		t.Fatalf("nil Assessment should render legacy template without assessment lines")
	}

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
		if err == nil {
			t.Fatalf("expected import to reject %s line in section body", field)
		}
	}
}

func TestAssessmentUpdateAndGates(t *testing.T) {
	root := newTestBoard(t)
	p, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "feature", Slug: "assess-flow", Title: "Assess flow", Language: "en",
		Assessment: &Assessment{Present: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := filepath.Base(p)
	snap, err := ReadSnapshot(root, id)
	if err != nil {
		t.Fatal(err)
	}

	fillReady := func(text string) string {
		text = strings.Replace(text, "## GOAL\n\n- Hard requirement for every conversation related to this task: communicate with the user in \"en\".\n\n<FILL_IN>", "## GOAL\n\n- Hard requirement for every conversation related to this task: communicate with the user in \"en\".\n\nBuild feature", 1)
		text = strings.Replace(text, "## EXPECTED_OUTCOME\n\n<FILL_IN>", "## EXPECTED_OUTCOME\n\nWorks", 1)
		text = strings.Replace(text, "- [ ] <FILL_IN>", "- [ ] Criterion one", 1)
		text = strings.Replace(text, "## OUT_OF_SCOPE\n\n- <FILL_IN>", "## OUT_OF_SCOPE\n\n- None", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: PASS\n", 1)
		return text
	}

	// Updating with empty assessment still allowed in backlog, but moving to todo fails with board.assessment_required.
	body := fillReady(snap.Text)
	if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: body, ExpectedRevision: snap.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := moveTaskForTest(root, id, "todo", MoveOptions{}); !hasBoardCode(err, "board.assessment_required") {
		t.Fatalf("empty assessment todo gate: got %v, want board.assessment_required", err)
	}

	// Partial removal of assessment lines rejected.
	snap, _ = ReadSnapshot(root, id)
	removed := strings.Replace(snap.Text, "- RISK:\n", "", 1)
	if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: removed, ExpectedRevision: snap.Revision}); !hasBoardCode(err, "board.assessment_removed") {
		t.Fatalf("removed line: got %v, want board.assessment_removed", err)
	}

	// Explicit conflicting SIZE rejected with hint.
	conflicting := strings.Replace(snap.Text, "- SIZE: small", "- SIZE: large", 1)
	conflicting = strings.Replace(conflicting, "- DIFFICULTY:", "- DIFFICULTY: standard", 1)
	conflicting = strings.Replace(conflicting, "- RISK:", "- RISK: low", 1)
	conflicting = strings.Replace(conflicting, "- SCALE:", "- SCALE: S", 1)
	if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: conflicting, ExpectedRevision: snap.Revision}); !hasBoardCode(err, "board.size_not_derived") {
		t.Fatalf("conflicting explicit SIZE: got %v, want board.size_not_derived", err)
	}

	// Unchanged SIZE: small with DIFFICULTY: hard, RISK: high, SCALE: M => server derives SIZE: large.
	hardM := strings.Replace(snap.Text, "- DIFFICULTY:", "- DIFFICULTY: hard", 1)
	hardM = strings.Replace(hardM, "- RISK:", "- RISK: high", 1)
	hardM = strings.Replace(hardM, "- SCALE:", "- SCALE: M", 1)
	if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: hardM, ExpectedRevision: snap.Revision}); err != nil {
		t.Fatal(err)
	}
	snap, _ = ReadSnapshot(root, id)
	if MetadataFrom(snap.Text, FieldSize) != "large" {
		t.Fatalf("derived SIZE = %q, want large", MetadataFrom(snap.Text, FieldSize))
	}

	// hard/high/M non-group card enters todo WITHOUT CARD_REVIEW!
	if _, err := moveTaskForTest(root, id, "todo", MoveOptions{}); err != nil {
		t.Fatalf("hard/high/M non-group card should enter todo without CARD_REVIEW: %v", err)
	}

	// Frozen card: changing field without decision rejected.
	snap, _ = ReadSnapshot(root, id)
	raised := strings.Replace(snap.Text, "- DIFFICULTY: hard", "- DIFFICULTY: frontier", 1)
	if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: raised, ExpectedRevision: snap.Revision}); !hasBoardCode(err, "board.transaction_decision_required") {
		t.Fatalf("frozen raise without decision: got %v, want board.transaction_decision_required", err)
	}

	// Frozen card: lowering field rejected EVEN WITH decision.
	lowered := strings.Replace(snap.Text, "- DIFFICULTY: hard", "- DIFFICULTY: standard", 1)
	if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: lowered, ExpectedRevision: snap.Revision, ContractDecision: "user approved"}); !hasBoardCode(err, "board.assessment_lowered") {
		t.Fatalf("frozen lower with decision: got %v, want board.assessment_lowered", err)
	}

	// Frozen card: raising field WITH decision accepted and recorded in CONTRACT_DECISIONS.
	if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: raised, ExpectedRevision: snap.Revision, ContractDecision: "user raised difficulty"}); err != nil {
		t.Fatalf("frozen raise with decision: %v", err)
	}
	snap, _ = ReadSnapshot(root, id)
	if !strings.Contains(snap.Text, "CONTRACT_DECISIONS") || MetadataFrom(snap.Text, FieldDifficulty) != "frontier" {
		t.Fatalf("expected CONTRACT_DECISIONS and frontier:\n%s", snap.Text)
	}

	// Done gate: SCALE: M requires report.md even if SUMMARY is filled.
	if _, err := moveTaskForTest(root, id, "working", MoveOptions{Owner: "codex"}); err != nil {
		t.Fatal(err)
	}
	if _, err := moveTaskForTest(root, id, "done", MoveOptions{Result: "completed"}); !hasBoardCode(err, "board.complete_report_md_before_moving_a_large_task_to") {
		t.Fatalf("SCALE M done without report.md: got %v", err)
	}
	snap, _ = ReadSnapshot(root, id)
	if err := UpdateDocument(root, id, UpdateOptions{Document: "report.md", Text: "# Report\n\nDone.\n", ExpectedRevision: snap.Revision}); err != nil {
		t.Fatal(err)
	}
	snap, _ = ReadSnapshot(root, id)
	doneText, err := setMetadata(snap.Text, FieldResult, "completed")
	if err != nil {
		t.Fatal(err)
	}
	if err := validateTarget(snap.Entry, "done", doneText); err != nil {
		t.Fatalf("SCALE M done document gate with report.md: %v", err)
	}

	// Done gate: SCALE: S with hard difficulty (derived SIZE: large) requires SUMMARY, not report.md.
	pS, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "hard-scale-s", Title: "Hard scale S", Language: "en",
		Assessment: &Assessment{Difficulty: "hard", Risk: "high", Scale: "S", Present: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapS, _ := ReadSnapshot(root, filepath.Base(pS))
	doneS, _ := setMetadata(snapS.Text, FieldResult, "completed")
	if err := validateTarget(snapS.Entry, "done", doneS); !hasBoardCode(err, "board.complete_the_summary_before_moving_a_small_task_to") {
		t.Fatalf("SCALE S done without SUMMARY: got %v", err)
	}
	doneS = strings.Replace(doneS, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\nCompleted.", 1)
	if err := validateTarget(snapS.Entry, "done", doneS); err != nil {
		t.Fatalf("SCALE S done with SUMMARY (no report.md): %v", err)
	}
}

func TestAssessmentLegacyFrozenAndUpgrade(t *testing.T) {
	root := newTestBoard(t)
	// Legacy large card in backlog -> todo -> contract decision to lower SIZE to small is still allowed!
	p, err := NewTask(root, "chore", "legacy-lower", "Legacy lower", "en", true)
	if err != nil {
		t.Fatal(err)
	}
	id := filepath.Base(p)
	snap, _ := ReadSnapshot(root, id)
	body := strings.Replace(snap.Text, "<FILL_IN>", "Filled", -1)
	body = strings.Replace(body, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: PASS\n- CARD_REVIEW: PASS\n", 1)
	if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: body, ExpectedRevision: snap.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := moveTaskForTest(root, id, "todo", MoveOptions{}); err != nil {
		t.Fatal(err)
	}

	// Legacy-to-legacy SIZE large -> small with decision succeeds.
	snap, _ = ReadSnapshot(root, id)
	smaller := strings.Replace(snap.Text, "- SIZE: large", "- SIZE: small", 1)
	if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: smaller, ExpectedRevision: snap.Revision, ContractDecision: "user downsized legacy card"}); err != nil {
		t.Fatalf("legacy large->small should succeed: %v", err)
	}

	// Frozen legacy large card adding three lines below mapped hard/high/M is rejected.
	p2, err := NewTask(root, "chore", "legacy-add-low", "Legacy add low", "en", true)
	if err != nil {
		t.Fatal(err)
	}
	id2 := filepath.Base(p2)
	snap2, _ := ReadSnapshot(root, id2)
	body2 := strings.Replace(snap2.Text, "<FILL_IN>", "Filled", -1)
	body2 = strings.Replace(body2, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: PASS\n- CARD_REVIEW: PASS\n", 1)
	if err := UpdateDocument(root, id2, UpdateOptions{Document: "spec.md", Text: body2, ExpectedRevision: snap2.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := moveTaskForTest(root, id2, "todo", MoveOptions{}); err != nil {
		t.Fatal(err)
	}
	snap2, _ = ReadSnapshot(root, id2)
	addedLow := strings.Replace(snap2.Text, "- SIZE: large", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: medium\n- SCALE: M", 1)
	if err := UpdateDocument(root, id2, UpdateOptions{Document: "spec.md", Text: addedLow, ExpectedRevision: snap2.Revision, ContractDecision: "user added fields"}); !hasBoardCode(err, "board.assessment_lowered") {
		t.Fatalf("frozen legacy adding RISK medium (< mapped high): got %v, want board.assessment_lowered", err)
	}

	// Unfrozen backlog legacy card can add all three lines in one update.
	p3, err := NewTask(root, "chore", "legacy-backlog-add", "Legacy backlog add", "en", false)
	if err != nil {
		t.Fatal(err)
	}
	id3 := filepath.Base(p3)
	snap3, _ := ReadSnapshot(root, id3)
	added := strings.Replace(snap3.Text, "- SIZE: small", "- SIZE: small\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M", 1)
	if err := UpdateDocument(root, id3, UpdateOptions{Document: "spec.md", Text: added, ExpectedRevision: snap3.Revision}); err != nil {
		t.Fatalf("backlog legacy add 3 lines: %v", err)
	}
	snap3, _ = ReadSnapshot(root, id3)
	if MetadataFrom(snap3.Text, FieldSize) != "large" {
		t.Fatalf("backlog legacy upgraded to hard/M should derive SIZE: large, got %q", MetadataFrom(snap3.Text, FieldSize))
	}

	// Stored SIZE mismatch in todo gate (e.g. written by older server).
	p4, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "stale-size-todo", Title: "Stale size", Language: "en",
		Assessment: &Assessment{Difficulty: "hard", Risk: "high", Scale: "M", Present: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	id4 := filepath.Base(p4)
	snap4, _ := ReadSnapshot(root, id4)
	body4 := strings.Replace(snap4.Text, "<FILL_IN>", "Filled", -1)
	body4 = strings.Replace(body4, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: PASS\n", 1)
	if err := UpdateDocument(root, id4, UpdateOptions{Document: "spec.md", Text: body4, ExpectedRevision: snap4.Revision}); err != nil {
		t.Fatal(err)
	}
	// Simulate an older server having stored SIZE: small on disk.
	snap4, _ = ReadSnapshot(root, id4)
	stale := strings.Replace(snap4.Text, "- SIZE: large", "- SIZE: small", 1)
	if err := os.WriteFile(snap4.Entry.Document, []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := moveTaskForTest(root, id4, "todo", MoveOptions{}); !hasBoardCode(err, "board.size_not_derived") {
		t.Fatalf("stale SIZE todo gate: got %v, want board.size_not_derived", err)
	}
}

func newTestBoard(t *testing.T) string {
	t.Helper()
	root, _, _, err := InitBoard(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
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

func hasBoardCode(err error, code string) bool {
	var b *Error
	return errors.As(err, &b) && b.Code == code
}

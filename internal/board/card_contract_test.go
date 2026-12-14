package board

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/rules"
)

const tickCriteria = "- [ ] 第一条\n- [ ] 第二条\n  - [ ] 子条目"

// tickTodoCard returns a todo card whose acceptance criteria hold two
// top-level items and one indented item.
func tickTodoCard(t *testing.T, root, slug string) Snapshot {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	text := strings.Replace(readyText(s), "- [ ] 验证任务行为", tickCriteria, 1)
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: task/"+slug, 1)
	updateSnapshot(t, root, s, text)
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	todo, err := MoveEntry(s.Entry, root, "todo")
	testassert.NoErr(t, err)
	return transactionSnapshot(t, root, todo.TaskID)
}

func tickFirst(text string) string {
	return strings.Replace(text, "- [ ] 第一条", "- [x] 第一条", 1)
}

func tryUpdate(root string, s Snapshot, text string) error {
	return UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision})
}

func requireDecisionError(t *testing.T, err error, label string) {
	t.Helper()
	var ke *Error
	testassert.False(t, !errors.As(err, &ke) || ke.Code != "board.transaction_decision_required", "%s: want board.transaction_decision_required, got %v", label, err)
}

func TestAcceptanceTicksAllowedWhileWorking(t *testing.T) {
	root := tempBoard(t)
	s := tickTodoCard(t, root, "tick-working")
	working, err := MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "codex"})
	testassert.NoErr(t, err)
	s = transactionSnapshot(t, root, working.TaskID)
	testassert.NoErr(t, tryUpdate(root, s, tickFirst(s.Text)))
	s = transactionSnapshot(t, root, working.TaskID)
	testassert.False(t, !strings.Contains(s.Text, "- [x] 第一条") || strings.Contains(s.Text, "CONTRACT_DECISIONS"), "tick not published or recorded as a contract decision")
	testassert.NoErr(t, tryUpdate(root, s, strings.Replace(s.Text, "- [x] 第一条", "- [ ] 第一条", 1)), "untick rejected")
	s = transactionSnapshot(t, root, working.TaskID)
	rejected := map[string]string{
		"uppercase":   strings.Replace(s.Text, "- [ ] 第一条", "- [X] 第一条", 1),
		"indented":    strings.Replace(s.Text, "  - [ ] 子条目", "  - [x] 子条目", 1),
		"wording":     strings.Replace(tickFirst(s.Text), "第二条", "第二条已改", 1),
		"whitespace":  strings.Replace(tickFirst(s.Text), "第二条", "第二条 ", 1),
		"added item":  strings.Replace(tickFirst(s.Text), "- [ ] 第二条", "- [ ] 第二条\n- [ ] 第三条", 1),
		"other field": strings.Replace(tickFirst(s.Text), "## GOAL\n\n已确定的任务范围", "## GOAL\n\n新目标", 1),
	}
	for label, text := range rejected {
		testassert.NotEq(t, text, s.Text, "%s: fixture did not change the card", label)
		requireDecisionError(t, tryUpdate(root, s, text), label)
	}
}

func TestAcceptanceTicksAllowedInReview(t *testing.T) {
	root := tempBoard(t)
	s := tickTodoCard(t, root, "tick-review")
	working, err := MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "codex"})
	testassert.NoErr(t, err)
	review, err := MoveEntry(working, root, "review")
	testassert.NoErr(t, err)
	s = transactionSnapshot(t, root, review.TaskID)
	testassert.NoErr(t, tryUpdate(root, s, tickFirst(s.Text)))
	s = transactionSnapshot(t, root, review.TaskID)
	testassert.False(t, !strings.Contains(s.Text, "- [x] 第一条") || strings.Contains(s.Text, "CONTRACT_DECISIONS"), "tick not published or recorded as a contract decision")
}

func TestAcceptanceTicksFrozenOutsideExecution(t *testing.T) {
	root := tempBoard(t)
	s := tickTodoCard(t, root, "tick-todo")
	requireDecisionError(t, tryUpdate(root, s, tickFirst(s.Text)), "todo")

	backlog, err := MoveEntry(s.Entry, root, "backlog")
	testassert.NoErr(t, err)
	s = transactionSnapshot(t, root, backlog.TaskID)
	requireDecisionError(t, tryUpdate(root, s, tickFirst(s.Text)), "frozen backlog")

	todo, err := MoveEntry(s.Entry, root, "todo")
	testassert.NoErr(t, err)
	working, err := MoveWithOptions(todo, root, "working", MoveOptions{Owner: "codex"})
	testassert.NoErr(t, err)
	s = transactionSnapshot(t, root, working.TaskID)
	updateSnapshot(t, root, s, strings.Replace(s.Text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\n已实现。", 1))
	exemptReviewFixture(t, root, working.TaskID)
	s = transactionSnapshot(t, root, working.TaskID)
	done, err := MoveWithOptions(s.Entry, root, "done", MoveOptions{Result: "completed"})
	testassert.NoErr(t, err)
	s = transactionSnapshot(t, root, done.TaskID)
	requireDecisionError(t, tryUpdate(root, s, tickFirst(s.Text)), "done")
}

func TestPersonFieldValidation(t *testing.T) {
	for _, tc := range []struct {
		name, value, want string
		invalid           bool
	}{
		{name: "empty"},
		{name: "trim Unicode whitespace", value: "　林 美玲 ", want: "林 美玲"},
		{name: "byte limit", value: strings.Repeat("界", 85) + "x", want: strings.Repeat("界", 85) + "x"},
		{name: "too many bytes", value: strings.Repeat("界", 86), invalid: true},
		{name: "newline at edge", value: "Alice\n", invalid: true},
		{name: "tab at edge", value: "\tAlice", invalid: true},
		{name: "Unicode control", value: "Al\u0085ice", invalid: true},
		{name: "Unicode line separator", value: "Al\u2028ice", invalid: true},
		{name: "Unicode paragraph separator", value: "Alice\u2029", invalid: true},
		{name: "invalid UTF-8", value: "\xff", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := personField(FieldAssignee, tc.value)
			testassert.False(t, got != tc.want || (err != nil) != tc.invalid, "normalized value = %q, error = %v", got, err)
		})
	}
}

func TestAssignmentPreservesOtherBytes(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "assignment-crlf", false)
	before := strings.Replace(s.Text, "- ASSIGNEE:\n", "- ASSIGNEE:\r\n", 1)
	before += "\n- ASSIGNEE: body text, not metadata\n"
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}}, func(tx *Transaction) error {
		return tx.Put(s.Entry.TaskID, "spec.md", before)
	}))
	testassert.NoErr(t, Assign(root, s.Entry.TaskID, "Alice", nil, TransactionExtension{}))
	want := strings.Replace(before, "- ASSIGNEE:\r\n", "- ASSIGNEE: Alice\r\n", 1)
	testassert.Eq(t, transactionSnapshot(t, root, s.Entry.TaskID).Text, want, "assignment changed more than the header")
}

func readCard(t *testing.T, root, taskID string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "backlog", taskID, "spec.md"))
	testassert.NoErr(t, err)
	return string(data)
}

func TestNewCardRecordsConfiguredAgentLanguage(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)

	// No config file: operational commands fail instead of deriving a language.
	if code, _, stderr := capture(t, func() int { return newCard("chore", "lang-default", "默认语种", false) }); code == 0 {
		t.Fatalf("missing config must fail kander new, stderr=%s", stderr)
	}
	// Explicit config value wins, even before initialization completes.
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"schema_version":1,"welcome_complete":false,"kanban_agent":"codex","launcher":"tmux","language":"en","agent_language":"ja","reviewers":{"PM":"codex","CSA":"codex","Hacker":"codex","QA":"codex"}}`), 0o600))
	if code, _, stderr := capture(t, func() int { return newCard("chore", "lang-config", "配置语种", false) }); code != 0 {
		t.Fatalf("code=%d %s", code, stderr)
	}
	text := readCard(t, root, todayID("lang-config"))
	testassert.Contains(t, text, "## GOAL\n\n- "+config.LanguageConstraint("ja")+"\n", "missing card language requirement: %s", text)
	testassert.Eq(t, MetadataFrom(text, FieldLanguage), "ja", "configured language")
	testassert.Contains(t, text, "- TASK_GROUP:\n- LANGUAGE: ja\n- CREATED_AT: ", "LANGUAGE must sit between TASK_GROUP and CREATED_AT:\n%s", text)

	// --language overrides the config and is normalized.
	if code, _, stderr := capture(t, func() int { return newCardIn("chore", "lang-flag", "显式语种", " ko ", false) }); code != 0 {
		t.Fatalf("code=%d %s", code, stderr)
	}
	testassert.Eq(t, MetadataFrom(readCard(t, root, todayID("lang-flag")), FieldLanguage), "ko", "flag language")

	// An invalid explicit language is rejected and creates no card.
	for _, language := range []string{"a\nb", strings.Repeat("x", 65)} {
		if code, _, _ := capture(t, func() int { return newCardIn("chore", "lang-bad", "坏语种", language, false) }); code != 1 {
			t.Fatalf("expected %q to be rejected, got code=%d", language, code)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "backlog", todayID("lang-bad")+".md")); !os.IsNotExist(err) {
		t.Fatalf("rejected card must not exist: %v", err)
	}
	// An invalid config file is an error, not a silently guessed language.
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"language":"xx"}`), 0o600))
	if code, _, _ := capture(t, func() int { return newCard("chore", "lang-broken", "坏配置", false) }); code != 1 {
		t.Fatalf("invalid config must fail kander new as an ordinary error, got %d", code)
	}
}

func TestLargeCardRecordsAgentLanguage(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	writeCompleteConfig(t)
	if code, _, stderr := capture(t, func() int {
		return newCardIn("feature", "lang-large", "大卡语种", "de", true)
	}); code != 0 {
		t.Fatalf("code=%d %s", code, stderr)
	}
	data, err := os.ReadFile(filepath.Join(root, "backlog", todayID("lang-large"), "spec.md"))
	testassert.NoErr(t, err)
	testassert.Contains(t, string(data), "## GOAL\n\n- "+config.LanguageConstraint("de")+"\n", "missing large card language requirement: %s", data)
	testassert.Eq(t, MetadataFrom(string(data), FieldLanguage), "de", "large card language")
}

func TestMoveEntryRequiresConfirmationBeforeTodoGate(t *testing.T) {
	root := tempBoard(t)
	path, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "feature", Slug: "confirm", Title: "Request card", Description: "Original request",
	})
	testassert.NoErr(t, err)
	s := transactionSnapshot(t, root, filepath.Base(path))
	_, err = MoveEntry(s.Entry, root, "todo")
	var rejection *Error
	testassert.False(t, !errors.As(err, &rejection) || rejection.Code != "board.confirmation_required", "MoveEntry returned %v, want board.confirmation_required", err)
	after := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.False(t, after.Entry.State != s.Entry.State || after.Revision != s.Revision || after.Text != s.Text, "rejected move changed the card")
}

func fillSections(t *testing.T, path string) {
	t.Helper()
	text := testkit.ReadFile(t, path)
	for _, replacement := range []string{"实现目标", "产生可验证结果", "满足验收", "无额外范围"} {
		text = strings.Replace(text, "<FILL_IN>", replacement, 1)
	}
	testassert.NoErr(t, os.WriteFile(path, []byte(text), 0o644))
}

func appendDiscussion(t *testing.T, path, line string) {
	t.Helper()
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	text := strings.Replace(string(data), "## DISCUSSION\n", "## DISCUSSION\n\n"+line+"\n", 1)
	testassert.NoErr(t, os.WriteFile(path, []byte(text), 0o644))
}

func moveToTodo(t *testing.T, root, taskID string) error {
	t.Helper()
	loaded, err := LoadBoard(root)
	testassert.NoErr(t, err)
	entry, err := Locate(loaded, taskID)
	testassert.NoErr(t, err)
	_, err = MoveEntry(entry, root, "todo")
	return err
}

func TestTodoGateRequiresSelfReviewRecord(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := todayID("gate-self")
	capture(t, func() int { return newCard("chore", "gate-self", "自审门禁", false) })
	path := filepath.Join(root, "backlog", taskID, "spec.md")
	fillSections(t, path)
	// Complete contract but no self-review record: rejected.
	testassert.ErrContains(t, moveToTodo(t, root, taskID), "自审", "expected self-review gate")
	// Accepted once the self-review line is added.
	appendDiscussion(t, path, "SELF_REVIEW: 通过, 契约与用户目标一致")
	testassert.NoErr(t, moveToTodo(t, root, taskID))
}

func TestTodoGateRequiresCardReviewForGroupAndLarge(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)

	groupID := todayID("gate-group")
	capture(t, func() int { return newCard("chore", "gate-group", "组员卡门禁", false) })
	groupPath := filepath.Join(root, "backlog", groupID, "spec.md")
	fillSections(t, groupPath)
	setMeta(t, groupPath, "- TASK_GROUP:\n", "- TASK_GROUP: 20260906-demo-group\n")
	appendDiscussion(t, groupPath, "SELF_REVIEW: 通过")
	testassert.ErrContains(t, moveToTodo(t, root, groupID), MarkerCardReview, "group member card must require card review")
	appendDiscussion(t, groupPath, "CARD_REVIEW: 独立复核通过")
	testassert.NoErr(t, moveToTodo(t, root, groupID))

	largeID := todayID("gate-large")
	capture(t, func() int { return newCard("chore", "gate-large", "大卡门禁", true) })
	largeSpec := filepath.Join(root, "backlog", largeID, "spec.md")
	fillSections(t, largeSpec)
	appendDiscussion(t, largeSpec, "SELF_REVIEW: 通过")
	testassert.ErrContains(t, moveToTodo(t, root, largeID), MarkerCardReview, "large card must require card review")
	appendDiscussion(t, largeSpec, "- CARD_REVIEW: 独立复核通过")
	testassert.NoErr(t, moveToTodo(t, root, largeID))
}

func TestTodoGateRequiresAcceptanceCheckbox(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := todayID("gate-accept")
	capture(t, func() int { return newCard("chore", "gate-accept", "验收条目门禁", false) })
	path := filepath.Join(root, "backlog", taskID, "spec.md")
	fillSections(t, path)
	appendDiscussion(t, path, "SELF_REVIEW: 通过")
	// Rewrite the acceptance criteria as plain text with no checklist item.
	data, _ := os.ReadFile(path)
	text := strings.Replace(string(data), "- [ ] 满足验收", "尽量做好", 1)
	testassert.NoErr(t, os.WriteFile(path, []byte(text), 0o644))
	testassert.ErrContains(t, moveToTodo(t, root, taskID), "- [ ]", "expected acceptance checkbox gate")
}

func TestTodoGateIgnoresEmptyCRLFGroupMetadata(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := todayID("gate-crlf")
	capture(t, func() int { return newCard("chore", "gate-crlf", "CRLF 门禁", false) })
	path := filepath.Join(root, "backlog", taskID, "spec.md")
	fillSections(t, path)
	appendDiscussion(t, path, "SELF_REVIEW: 通过")
	// Card saved with CRLF: an empty task-group field must not be treated as a group member needing card review.
	data, _ := os.ReadFile(path)
	crlf := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n", "\r\n")
	testassert.NoErr(t, os.WriteFile(path, []byte(crlf), 0o644))
	testassert.NoErr(t, moveToTodo(t, root, taskID), "CRLF card with empty group demanded extra records")
}

func TestCheckFlagsContractDefectsForCommittedCards(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)

	// Backlog card with placeholders: not checked.
	capture(t, func() int { return newCard("chore", "draft-card", "草稿", false) })

	// Working card that still has a placeholder marker and no acceptance item: report each contract defect.
	badID := todayID("bad-working")
	bad := "# 缺陷卡\n\n- TYPE: Chore\n- TASK_GROUP:\n- CREATED_AT: 2026-09-06 03:00\n- OWNER:\n- SESSION:\n- WINDOW:\n- STARTED_AT:\n- FINISHED_AT:\n- TASK_BRANCH:\n- RESULT:\n\n" +
		"## GOAL\n\n<FILL_IN>\n\n## USER_DECISIONS\n\nN/A\n\n## EXPECTED_OUTCOME\n\n成果\n\n## ACCEPTANCE_CRITERIA\n\n尽量做好\n\n## THREAT_MODEL\n\nN/A\n\n## OUT_OF_SCOPE\n\n- 无\n\n## DISCUSSION\n\nSELF_REVIEW: 通过\n\n## IMPLEMENTATION\n\n\n## SUMMARY\n"
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "working", badID+".md"), []byte(bad), 0o644))
	code, out, errLines, err := CheckBoard(root, nil, false)
	testassert.NoErr(t, err)
	joined := strings.Join(errLines, "\n")
	testassert.False(t, code != 1 || !strings.Contains(joined, badID) || !strings.Contains(joined, SectionGoal) || !strings.Contains(joined, "- [ ]"), "code=%d out=%q err=%q", code, out, joined)
	testassert.NotContains(t, joined, "draft-card", "backlog draft must not be flagged: %s", joined)
}

func TestDecisionModeHeaderAndLegacyDefault(t *testing.T) {
	for _, text := range []string{
		renderContract("New card", "chore", "en", "Example", false, "small", nil),
		renderImportedContract(ImportRequest{Title: "Imported card", Kind: "chore", Language: "en"}, "small", true),
	} {
		testassert.Eq(t, MetadataFrom(text, FieldDecisionMode), string(DecisionModeLeader), "template mode")
	}
	text := "# Historic card\n\n- SIZE: small\n\n## DISCUSSION\n\n- DECISION_MODE: assignee\n"
	testassert.Eq(t, DecisionModeOf(text), DecisionModeLeader, "legacy mode")
	text = strings.Replace(text, "- SIZE: small", "- SIZE: small\n- DECISION_MODE: assignee", 1)
	testassert.Eq(t, DecisionModeOf(text), DecisionModeAssignee, "managed header mode")
}

func TestDecisionInputsBoundPayloadAndPreserveFreeText(t *testing.T) {
	base := DecisionInput{Question: "What is the target?", Options: []DecisionOption{}, Answer: "Free text answer", Channel: "cli"}
	testassert.NoErr(t, validateDecision(DecisionHuman, base))
	for _, tc := range []struct {
		name   string
		change func(*DecisionInput)
	}{
		{"question", func(in *DecisionInput) { in.Question = strings.Repeat("界", 1366) }},
		{"answer", func(in *DecisionInput) { in.Answer = strings.Repeat("a", 4097) }},
		{"missing options", func(in *DecisionInput) { in.Options = nil }},
		{"many options", func(in *DecisionInput) { in.Options = make([]DecisionOption, 33) }},
		{"duplicate option", func(in *DecisionInput) { in.Options = []DecisionOption{{"a", "One"}, {"a", "Two"}} }},
		{"long option key", func(in *DecisionInput) { in.Options = []DecisionOption{{strings.Repeat("a", 129), "Label"}} }},
		{"long option label", func(in *DecisionInput) { in.Options = []DecisionOption{{"a", strings.Repeat("a", 513)}} }},
		{"channel", func(in *DecisionInput) { in.Channel = "unknown" }},
		{"human grant", func(in *DecisionInput) { in.Authorization = &DecisionAuthorization{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := base
			tc.change(&input)
			testassert.Err(t, validateDecision(DecisionHuman, input), "accepted an invalid decision")
		})
	}
}

func TestNewTaskWithoutDescriptionKeepsTemplate(t *testing.T) {
	for _, tc := range []struct {
		name      string
		submitter string
		large     bool
	}{
		{name: "small", submitter: "Alice"},
		{name: "large", large: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			target, err := NewTaskWithTransaction(root, NewTaskInput{
				Kind: "feature", Slug: tc.name, Title: "An ordinary card", Language: "zh-CN",
				Submitter: tc.submitter, Large: tc.large,
			})
			testassert.NoErr(t, err)
			snapshot := transactionSnapshot(t, root, filepath.Base(target))
			// Captured from NewTaskWithTransaction at the delivery base.
			golden, err := os.ReadFile(filepath.Join("testdata", "request-record", tc.name+".json"))
			testassert.NoErr(t, err)
			var want string
			testassert.NoErr(t, json.Unmarshal(golden, &want))
			stamp := MetadataFrom(snapshot.Text, FieldCreatedAt)
			got := strings.Replace(snapshot.Text, "- CREATED_AT: "+stamp, "- CREATED_AT: 2026-11-26 12:00", 1)
			testassert.Eq(t, got, want, "ordinary spec changed: got %q, want %q", got, want)
			if _, found, err := ReadCardFile(snapshot.Entry, requestDocument); found || err != nil {
				t.Fatalf("ordinary card has a request record or read failed: %t, %v", found, err)
			}
		})
	}
}

func TestNewTaskRejectsInvalidUTF8Description(t *testing.T) {
	root := tempBoard(t)
	_, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "feature", Slug: "invalid", Title: "Invalid description", Language: "en", Description: "text\xff",
	})
	var boardErr *Error
	testassert.False(t, !errors.As(err, &boardErr) || boardErr.Code != "board.request_description_invalid", "creation error = %v", err)
	entries, err := os.ReadDir(filepath.Join(root, "backlog"))
	testassert.False(t, err != nil || len(entries) != 0, "invalid description changed backlog: %v, %v", entries, err)
}

func TestRequestCreationRecoversRecordAndSpecTogether(t *testing.T) {
	for _, point := range []string{"prepared", "files", "revision"} {
		t.Run(point, func(t *testing.T) {
			root := tempBoard(t)
			input := NewTaskInput{Kind: "feature", Slug: "interrupted", Title: "Interrupted creation", Language: "en", Description: "First line\r\nSecond line"}
			id := todayPrefix() + "-" + input.Slug + "-task"
			interrupted := errors.New("stop publication")
			err := withTransactionCheckpoint(t.Context(), root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(stage string) error {
				if stage == point {
					return interrupted
				}
				return nil
			}, func(tx *Transaction) error {
				_, err := newTask(tx, root, input)
				return err
			})
			testassert.ErrIs(t, err, interrupted, "expected interruption at %s", point)
			if point == "files" {
				// The attachment is durable before the marker can exist.
				card := filepath.Join(root, "backlog", id)
				data, err := os.ReadFile(filepath.Join(card, requestDocument))
				testassert.False(t, err != nil || string(data) != "First line\nSecond line", "record at checkpoint: %q, %v", data, err)
				testassert.ErrIs(t, testassert.ErrOf(os.Stat(filepath.Join(card, "spec.md"))), os.ErrNotExist, "spec exists before entry publication")
			}
			testassert.NoErr(t, RecoverTransactions(root))
			s, record, err := readCardDocumentForTest(root, id, requestDocument)
			testassert.False(t, err != nil || s.Entry.State != "backlog" || s.Revision != 1 || MetadataFrom(s.Text, FieldRequest) != requestDocument || record != "First line\nSecond line", "recovered revision=%d state=%q record=%q err=%v\nspec=%s", s.Revision, s.Entry.State, record, err, s.Text)
		})
	}
}

const reportTemplateHeading = "# Kanban Task Completion Report"

// reportText renders the completion report for a card in state with the given
// body and the configured rules.
func reportText(t *testing.T, state, body string) string {
	t.Helper()
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	var out strings.Builder
	_, _ = out.WriteString(CompletionReportSnapshot("20260101-report-task", state, body, "kanban/"+state+"/20260101-report-task", cfg, &out))
	return out.String()
}

const reportBody = "# 报告模板\n\n- TYPE: Feature\n- LANGUAGE: zh-CN\n- RESULT:\n"

func TestCompletionReportCarriesTemplateTaskAndLanguage(t *testing.T) {
	resetLang(t)
	tempBoard(t)
	got := reportText(t, "done", reportBody)
	for _, want := range []string{
		config.Text("board.report_template_reminder"),
		reportTemplateHeading,
		"- Task: [20260101-report-task - 报告模板](kanban/done/20260101-report-task)",
		"  - `[source or category][tier or status] <issue>; impact: <...>; reason: <...>`\n",
		"Final card state: done\n",
		`Write the report in "zh-CN".`,
	} {
		testassert.Contains(t, got, want, "report missing %q:\n%s", want, got)
	}
}

func TestCompletionReportFinalState(t *testing.T) {
	resetLang(t)
	tempBoard(t)
	archived := strings.Replace(reportBody, "- RESULT:\n", "- RESULT: cancelled\n", 1)
	testassert.Contains(t, reportText(t, "archived", archived), "Final card state: archived (cancelled)\n", "archived")
	testassert.Contains(t, reportText(t, "trash", reportBody), "Final card state: trash\n", "trash")
}

func TestCompletionReportOnlyForTerminalStatesWithReporting(t *testing.T) {
	resetLang(t)
	tempBoard(t)
	for _, state := range []string{"backlog", "todo", "working", "review"} {
		testassert.Eq(t, reportText(t, state, reportBody), "", "%s printed a report", state)
	}
	// Without a readable configuration there is no report.
	var out strings.Builder
	_, _ = out.WriteString(CompletionReportSnapshot("20260101-report-task", "done", reportBody, "kanban/done/20260101-report-task", nil, &out))
	if out.Len() != 0 {
		t.Fatalf("no configuration printed a report: %s", out.String())
	}
}

func TestCompletionReportUsesConfigLanguageWithoutCardLanguage(t *testing.T) {
	resetLang(t)
	tempBoard(t)
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	cfg.AgentLanguage = "ja"
	var out strings.Builder
	_, _ = out.WriteString(CompletionReportSnapshot("20260101-report-task", "done", strings.Replace(reportBody, "- LANGUAGE: zh-CN\n", "", 1), "kanban/done/20260101-report-task", cfg, &out))
	testassert.Contains(t, out.String(), `Write the report in "ja".`, "language fallback")
}

func TestCompletionReportTitleIsSingleLine(t *testing.T) {
	resetLang(t)
	tempBoard(t)
	body := strings.Replace(reportBody, "# 报告模板\n", "# 标题\x1b[31m\t红\r色\n", 1)
	testassert.Contains(t, reportText(t, "done", body), "- Task: [20260101-report-task - 标题 [31m 红 色](", "title not single line")
}

func TestReportTemplateMatchesReleasedRules(t *testing.T) {
	data, err := rules.File("KANDER-REPORTING-RULES.md")
	testassert.NoErr(t, err)
	block := regexp.MustCompile("(?s)```markdown\n(.*?)```").FindSubmatch(data)
	testassert.NotNil(t, block, "template block missing from KANDER-REPORTING-RULES.md")
	rendered, err := rules.File("templates/report/completion.md")
	testassert.NoErr(t, err)
	if got, want := templateLabels(string(rendered)), templateLabels(string(block[1])); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("template drift:\n got %v\nwant %v", got, want)
	}
}

func templateLabels(text string) []string {
	var labels []string
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, "# "):
			labels = append(labels, line)
		case strings.HasPrefix(line, "- "):
			label, _, _ := strings.Cut(line, ": ")
			labels = append(labels, label)
		}
	}
	return labels
}

func TestMoveResultPolicy(t *testing.T) {
	const target = "20260101-original-task"
	cases := []struct {
		name, to string
		options  MoveOptions
		refusal  *Error
	}{
		{"cancel", "archived", MoveOptions{Result: "cancelled", Reason: "reason", Decision: "decision"}, nil},
		{"duplicate", "archived", MoveOptions{Result: "duplicate", Reason: "reason", Decision: "decision", DuplicateOf: target}, nil},
		{"wontfix", "archived", MoveOptions{Result: "wontfix", Reason: "reason", Decision: "decision"}, nil},
		{"trash", "trash", MoveOptions{Result: "trashed", Reason: "reason", Decision: "decision"}, nil},
		{"owner before result", "archived", MoveOptions{Owner: "agent", Result: "unknown"}, kanbanError("board.transaction_invalid", "--owner")},
		{"result before decision", "archived", MoveOptions{Result: "unknown"}, kanbanError("board.transaction_invalid", "--result")},
		{"completed from backlog", "archived", MoveOptions{Result: "completed"}, kanbanError("board.transaction_invalid", "--result")},
		{"decision before duplicate target", "archived", MoveOptions{Result: "duplicate", Reason: "reason", Decision: " "}, kanbanError("board.transaction_decision_required")},
		{"missing duplicate target", "archived", MoveOptions{Result: "duplicate", Reason: "reason", Decision: "decision"}, kanbanError("board.invalid_task_id", "")},
		{"empty stored result", "archived", MoveOptions{Reason: "reason", Decision: "decision"}, kanbanError("board.before_moving_to_archived_set_a_valid_result", "cancelled, completed, duplicate, wontfix")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			before := transactionCard(t, root, "result", false)
			_, err := MoveWithOptions(before.Entry, root, tc.to, tc.options)
			after := transactionSnapshot(t, root, before.Entry.TaskID)
			if tc.refusal != nil {
				var got *Error
				testassert.False(t, !errors.As(err, &got) || *got != *tc.refusal, "move returned %v, want %v", err, tc.refusal)
				testassert.False(t, after.Entry.State != before.Entry.State || after.Revision != before.Revision || after.Text != before.Text, "refused move changed the card")
				return
			}
			if err != nil || after.Entry.State != tc.to || after.Revision != before.Revision+1 ||
				resultFrom(after.Text) != tc.options.Result || !strings.Contains(after.Text, `"decision_reference":"decision"`) {
				t.Fatalf("move returned %v, state %s, revision %d, result %q", err, after.Entry.State, after.Revision, resultFrom(after.Text))
			}
		})
	}
}

func TestMoveInheritsStoredResult(t *testing.T) {
	const id = "20260101-inherited-task"
	const duplicate = "20260101-original-task"
	for _, tc := range []struct {
		from, to, result, duplicateOf, wantError string
	}{
		{"done", "archived", "completed", "", ""},
		{"done", "archived", "wontfix", "", ""},
		{"backlog", "archived", "wontfix", "", ""},
		{"backlog", "archived", "completed", "", "board.transaction_invalid"},
		{"backlog", "archived", "unknown", "", "board.before_moving_to_archived_set_a_valid_result"},
		{"backlog", "trash", "unknown", "", "board.before_moving_to_trash_set_trashed"},
		{"backlog", "archived", "duplicate", duplicate, ""},
		{"backlog", "trash", "duplicate", "", "board.invalid_task_id"},
		{"backlog", "trash", "duplicate", duplicate, "board.before_moving_to_trash_set_trashed"},
	} {
		t.Run(tc.from+"-"+tc.to+"-"+tc.result+"-"+tc.duplicateOf, func(t *testing.T) {
			root := tempBoard(t)
			writeGroupCard(t, root, tc.from, id, "- RESULT: "+tc.result, "")
			before := transactionSnapshot(t, root, id)
			_, err := MoveWithOptions(before.Entry, root, tc.to, MoveOptions{
				Reason: "reason", Decision: "decision", DuplicateOf: tc.duplicateOf,
			})
			after := transactionSnapshot(t, root, id)
			if tc.wantError != "" {
				var got *Error
				testassert.False(t, !errors.As(err, &got) || got.Code != tc.wantError, "move returned %v, want %s", err, tc.wantError)
				testassert.False(t, after.Revision != before.Revision || after.Text != before.Text || after.Entry.State != tc.from, "refused move changed the card")
				return
			}
			if err != nil || resultFrom(after.Text) != tc.result || after.Entry.State != tc.to || after.Revision != before.Revision+1 {
				t.Fatalf("move returned %v, state %s, revision %d, result %q", err, after.Entry.State, after.Revision, resultFrom(after.Text))
			}
		})
	}
}

func TestOrdinaryMoveDecision(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "reclaim-options", false)
	for _, tc := range []struct {
		name, from, to string
		options        MoveOptions
		allowed        bool
	}{
		{"reclaim", "review", "working", MoveOptions{Decision: "resume", Owner: "executor"}, true},
		{"no owner", "review", "working", MoveOptions{Decision: "resume"}, false},
		{"first start", "todo", "working", MoveOptions{Decision: "resume", Owner: "executor"}, false},
		{"with reason", "review", "working", MoveOptions{Decision: "resume", Owner: "executor", Reason: " "}, false},
		{"with duplicate", "review", "working", MoveOptions{Decision: "resume", Owner: "executor", DuplicateOf: "other"}, false},
		{"ordinary move", "working", "review", MoveOptions{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, err := moveMetadata(s.Text, tc.from, tc.to, tc.options)
			if tc.allowed {
				if err != nil || MetadataFrom(text, FieldOwner) != tc.options.Owner {
					t.Fatalf("move metadata returned %v, owner %q", err, MetadataFrom(text, FieldOwner))
				}
				return
			}
			var got *Error
			testassert.False(t, !errors.As(err, &got) || *got != *kanbanError("board.transaction_invalid", "termination options"), "expected termination options refusal, got %v", err)
		})
	}
}

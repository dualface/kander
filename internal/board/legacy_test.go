package board

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// legacyDirCard has the structure of a card created before the schema rename:
// Chinese header names (SIZE has none), Chinese section titles, a Chinese review
// marker and a group line in the discussion section.
const legacyDirCard = `# check binding

- 类型: Bug
- SIZE: small
- 任务组:
- 创建时间: 2026-09-06 23:30
- 负责人: cursor
- 会话: cursor 5eba8c16
- 窗口: herdr:wX:tG:wX:p0
- 开始时间: 2026-09-06 23:28
- 完成时间: 2026-09-06 23:45
- 任务分支: check-binding
- 结果: completed

## 任务目标

目标正文

## 用户决策

N/A

## 预期成果

成果正文

## 验收条件

- [x] 条件一

## 威胁模型

N/A

## 不在本轮范围

- 无

## 讨论与决策

任务组: 20260906-legacy-group

自审: 通过

卡审: 通过

## 实施与验证

- 前置任务: 这一行在实施章节, 不是标记
- <填写> 保留给占位符检查

## 完成总结

总结正文
`

// writeLegacyDirCard creates a directory card and replaces its body with the
// given bytes, the way a card written by an old binary sits on disk.
func writeLegacyDirCard(t *testing.T, root, slug, text string) Snapshot {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	testassert.NoErr(t, os.WriteFile(s.Entry.Document, []byte(text), 0o644))
	return transactionSnapshot(t, root, s.Entry.TaskID)
}

func TestNormalizeLegacyCardRenamesOnlySchemaNames(t *testing.T) {
	got, legacy := normalizeLegacyCard(legacyDirCard)
	testassert.True(t, legacy, "legacy card not recognized")
	want := legacyDirCard
	for _, pair := range [][2]string{
		{"- 类型:", "- TYPE:"}, {"- 任务组:", "- TASK_GROUP:"}, {"- 创建时间:", "- CREATED_AT:"},
		{"- 负责人:", "- OWNER:"}, {"- 会话:", "- SESSION:"}, {"- 窗口:", "- WINDOW:"},
		{"- 开始时间:", "- STARTED_AT:"}, {"- 完成时间:", "- FINISHED_AT:"},
		{"- 任务分支:", "- TASK_BRANCH:"}, {"- 结果:", "- RESULT:"},
		{"## 任务目标", "## GOAL"}, {"## 用户决策", "## USER_DECISIONS"},
		{"## 预期成果", "## EXPECTED_OUTCOME"}, {"## 验收条件", "## ACCEPTANCE_CRITERIA"},
		{"## 威胁模型", "## THREAT_MODEL"}, {"## 不在本轮范围", "## OUT_OF_SCOPE"},
		{"## 讨论与决策", "## DISCUSSION"}, {"## 实施与验证", "## IMPLEMENTATION"},
		{"## 完成总结", "## SUMMARY"},
		{"\n任务组: 20260906", "\nTASK_GROUP: 20260906"}, {"\n自审: 通过", "\nSELF_REVIEW: 通过"}, {"\n卡审: 通过", "\nCARD_REVIEW: 通过"},
		{"<填写>", "<FILL_IN>"},
	} {
		if !strings.Contains(want, pair[0]) {
			t.Fatalf("fixture lacks %q", pair[0])
		}
		want = strings.Replace(want, pair[0], pair[1], 1)
	}
	testassert.Eq(t, got, want, "normalized card differs:\n%s\nwant:\n%s", got, want)
	testassert.Contains(t, // A marker outside the discussion section stays text.
		got, "- 前置任务: 这一行在实施章节", "marker outside DISCUSSION was renamed")
	again, legacyAgain := normalizeLegacyCard(got)
	testassert.False(t, legacyAgain || again != got, "normalization is not idempotent")
}

func TestLegacyCardIsJudgedByCreationTimeInTheHeader(t *testing.T) {
	for _, tc := range []struct {
		created string
		legacy  bool
	}{
		{"2026-09-06 23:59", true},
		{"2026-09-07 00:00", false},
		{"2026-10-01 10:00", false},
		{"not a time", false},
	} {
		text := strings.Replace(legacyDirCard, "2026-09-06 23:30", tc.created, 1)
		got, legacy := normalizeLegacyCard(text)
		testassert.False(t, legacy != tc.legacy || (!legacy && got != text), "created %q: legacy=%v", tc.created, legacy)
	}
	// Chinese header names without a creation time are not a legacy card.
	noTime := strings.Replace(legacyDirCard, "- 创建时间: 2026-09-06 23:30\n", "", 1)
	if got, legacy := normalizeLegacyCard(noTime); legacy || got != noTime {
		t.Fatal("card without creation time converted")
	}
	// A body line never makes a card legacy.
	body := "# t\n\n- TYPE: Bug\n- CREATED_AT: 2026-10-01 10:00\n\n## DISCUSSION\n\n- 创建时间: 2026-01-01 00:00\n"
	if got, legacy := normalizeLegacyCard(body); legacy || got != body {
		t.Fatal("body line made the card legacy")
	}
}

func TestLegacyCardIsReadWithEnglishNamesAndDiskStaysUntouched(t *testing.T) {
	root := tempBoard(t)
	before := writeLegacyDirCard(t, root, "legacy-read", legacyDirCard)
	s := transactionSnapshot(t, root, before.Entry.TaskID)
	testassert.False(t, strings.Contains(s.Text, "创建时间") || !strings.Contains(s.Text, "- CREATED_AT: 2026-09-06 23:30"), "snapshot not normalized:\n%s", s.Text)
	if got := MetadataFrom(s.Text, FieldResult); got != "completed" {
		t.Fatalf("result %q", got)
	}
	if got := TaskGroupFrom(s.Text); got != "20260906-legacy-group" {
		t.Fatalf("group %q", got)
	}
	testassert.NoErr(t, validateReviewRecords(s.Entry, s.Text), "self-review gate")
	testassert.True(t, testassert.OkOf(SectionBody(s.Text, SectionGoal)), "goal section not found")
	if code, _, _, err := CheckBoard(root, []string{s.Entry.TaskID}, false); err != nil || code != 0 {
		t.Fatalf("check code=%d err=%v", code, err)
	}

	// show --document spec.md prints what the snapshot holds.
	_, text, err := readCardDocumentForTest(root, s.Entry.TaskID, "spec.md")
	testassert.False(t, err != nil || text != s.Text, "document text differs from snapshot: %v", err)

	// Reading never writes: the bytes and the revision stay.
	disk, err := os.ReadFile(s.Entry.Document)
	testassert.False(t, err != nil || string(disk) != legacyDirCard, "disk changed by reading: %v", err)
	if after := transactionSnapshot(t, root, s.Entry.TaskID); after.Revision != s.Revision {
		t.Fatalf("revision %d -> %d", s.Revision, after.Revision)
	}
	raw, err := readDocument(s.Entry)
	testassert.False(t, err != nil || raw != legacyDirCard, "readDocument must return the disk bytes: %v", err)
}

func TestLegacyCardTextWriteStoresEnglishNames(t *testing.T) {
	root := tempBoard(t)
	s := writeLegacyDirCard(t, root, "legacy-write", strings.Replace(legacyDirCard, "- 结果: completed", "- 结果:", 1))
	edited := strings.Replace(s.Text, "TASK_GROUP: 20260906-legacy-group", "TASK_GROUP: 20260906-legacy-group\n\n新增讨论一行", 1)
	testassert.NotEq(t, edited, s.Text, "fixture did not change the card")
	testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: edited, ExpectedRevision: s.Revision}))
	disk, err := os.ReadFile(s.Entry.Document)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(disk), edited, "disk text differs from the update:\n%s", disk)
	for _, names := range []map[string]string{legacyFieldNames, legacySectionNames} {
		for name := range names {
			testassert.False(t, strings.Contains(string(disk), "- "+name+":") || strings.Contains(string(disk), "## "+name+"\n"), "legacy name %s still on disk", name)
		}
	}
	for _, marker := range []string{"\n自审:", "\n卡审:", "\n任务组:"} {
		testassert.NotContains(t, string(disk), marker, "legacy marker %q still on disk", marker)
	}
	testassert.NotContains(t, string(disk), legacyPlaceholder, "legacy placeholder still on disk")

	// A submission that still spells the legacy names is read the same way.
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	legacySubmission := strings.Replace(legacyDirCard, "- 结果: completed", "- 结果:", 1)
	testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: strings.Replace(legacySubmission, "自审: 通过", "自审: 通过\n再一行", 1), ExpectedRevision: s.Revision}), "legacy submission")
}

func TestLegacyCardMoveWithoutTextChangeLeavesDiskAlone(t *testing.T) {
	root := tempBoard(t)
	s := writeLegacyDirCard(t, root, "legacy-move", legacyDirCard)
	moved, err := MoveEntry(s.Entry, root, "todo")
	testassert.NoErr(t, err)
	disk, err := os.ReadFile(moved.Document)
	testassert.False(t, err != nil || string(disk) != legacyDirCard, "a move that changes no text rewrote the card: %v", err)
}

const bodyLines = "- 结果: 测试通过\n- RESULT: 测试通过\n- 负责人: 某人\n- OWNER: x\n- SESSION: x\n- WINDOW: x\n- STARTED_AT: x\n"

func TestBodyMetadataLinesAreOrdinaryText(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "body-lines", false)
	text := readyText(s)
	text = strings.Replace(text, "## DISCUSSION\n\n", "## DISCUSSION\n\n"+bodyLines, 1)
	text = strings.Replace(text, "## GOAL\n\n已确定的任务范围", "## GOAL\n\n已确定的任务范围 <填写>", 1)
	text += "\n## 任务目标\n\n自审: 通过\n"
	testassert.NotEq(t, text, readyText(s), "fixture did not change the card")
	// Accepted in backlog.
	updateSnapshot(t, root, s, text)
	s = transactionSnapshot(t, root, s.Entry.TaskID)

	if got := MetadataFrom(s.Text, FieldResult); got != "" {
		t.Fatalf("result %q", got)
	}
	if got := TaskSummaryOf(s.Entry, s.Text).Result; got != "" {
		t.Fatalf("summary result %q", got)
	}
	if body, _ := SectionBody(s.Text, SectionGoal); body != "已确定的任务范围 <填写>" {
		t.Fatalf("goal body %q", body)
	}
	if missing := incompleteReadySections(s.Text); len(missing) != 0 {
		t.Fatalf("legacy placeholder blocked the todo gate: %v", missing)
	}

	todo, err := MoveEntry(s.Entry, root, "todo")
	testassert.NoErr(t, err)
	working, err := MoveWithOptions(todo, root, "working", MoveOptions{Owner: "codex"})
	testassert.NoErr(t, err, "claim")
	s = transactionSnapshot(t, root, working.TaskID)
	if got := MetadataFrom(s.Text, FieldOwner); got != "codex" {
		t.Fatalf("owner %q", got)
	}
	testassert.Contains(t, s.Text, bodyLines, "body lines changed:\n%s", s.Text)
	// Accepted in working as well.
	updateSnapshot(t, root, s, strings.Replace(s.Text, bodyLines, bodyLines+"- 结果: 再一行\n", 1))
}

func TestSelfReviewGateIgnoresChineseMarkerOnNewCard(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "marker-gate", false)
	text := readyText(s)
	text = strings.Replace(text, "SELF_REVIEW: 通过\nCARD_REVIEW: 通过", "自审: 通过\n卡审: 通过", 1)
	testassert.Err(t, validateReviewRecords(Entry{Kind: "small"}, text), "Chinese marker satisfied the self-review gate")
}

func TestMetadataWritesTouchOnlyTheHeader(t *testing.T) {
	text := "# t\n\n- TYPE: Bug\n- SIZE: small\n- OWNER:\n- SESSION:\n- WINDOW: old\n- STARTED_AT:\n- FINISHED_AT:\n- RESULT:\n\n## DISCUSSION\n\n" + bodyLines + "- FINISHED_AT: x\n"
	check := func(name, got string, err error) {
		t.Helper()
		testassert.NoErr(t, err, "%s", name)
		testassert.False(t, !strings.HasSuffix(got, "\n## DISCUSSION\n\n"+bodyLines+"- FINISHED_AT: x\n") && !strings.Contains(got, "## DISCUSSION\n\n"+bodyLines+"- FINISHED_AT: x\n"), "%s changed the body:\n%s", name, got)
	}
	started, err := renderStart(text, "codex", TaskStartInput{Session: "codex s1", Window: "w1"})
	check("renderStart", started, err)
	for _, want := range []string{"- OWNER: codex\n", "- SESSION: codex s1\n", "- WINDOW: w1\n"} {
		testassert.Contains(t, CardHeader(started), want, "header lacks %q:\n%s", want, started)
	}
	taken, err := renderTakeover(started, TakeoverInput{Owner: "claude", Session: "claude s2", Window: "w2"})
	check("renderTakeover", taken, err)
	testassert.False(t, MetadataFrom(taken, FieldOwner) != "claude" || MetadataFrom(taken, FieldWindow) != "w2", "takeover header:\n%s", taken)
	set, err := setMetadata(text, FieldResult, "completed")
	check("setMetadata", set, err)
	testassert.Eq(t, MetadataFrom(set, FieldResult), "completed", "result not set:\n%s", set)
	completed, err := completionMetadata(started)
	check("completionMetadata", completed, err)
	testassert.NotEq(t, MetadataFrom(completed, FieldFinishedAt), "", "finished-at not set:\n%s", completed)
}

func TestHeaderRepeatedFieldIsStillRejected(t *testing.T) {
	text := "# t\n\n- TYPE: Bug\n- OWNER:\n- OWNER:\n\n## DISCUSSION\n"
	testassert.Err(t, testassert.ErrOf(setMetadata(text, FieldOwner, "x")), "duplicate header field accepted")
	if got := len(fieldLines(text+"- OWNER: body\n", FieldOwner)); got != 2 {
		t.Fatalf("header lines %d", got)
	}
}

// Start, WINDOW write-back, takeover and completion write only the header fields
// of a card whose body repeats the same field lines.
func TestExecutionWritesLeaveBodyFieldLinesAlone(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "body-execution", false)
	text := strings.ReplaceAll(readyText(s), "<FILL_IN>", "fixture")
	text = strings.Replace(text, "## DISCUSSION\n\n", "## DISCUSSION\n\n"+bodyLines+"- WINDOW: body-window\n- FINISHED_AT: body\n- TASK_BRANCH: body\n", 1)
	updateSnapshot(t, root, s, text)
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	body := bodyLines + "- WINDOW: body-window\n- FINISHED_AT: body\n- TASK_BRANCH: body\n"
	todo, err := MoveEntry(s.Entry, root, "todo")
	testassert.NoErr(t, err)
	moved, err := BeginTaskStart(todo, root, TaskStartInput{Owner: "codex", Session: "codex s1", Window: "w1"})
	testassert.NoErr(t, err, "start")
	check := func(step, owner, window string) {
		t.Helper()
		got := transactionSnapshot(t, root, moved.TaskID)
		testassert.Contains(t, got.Text, body, "%s changed the body lines:\n%s", step, got.Text)
		if MetadataFrom(got.Text, FieldOwner) != owner || MetadataFrom(got.Text, FieldWindow) != window {
			t.Fatalf("%s: owner %q window %q", step, MetadataFrom(got.Text, FieldOwner), MetadataFrom(got.Text, FieldWindow))
		}
	}
	check("start", "codex", "w1")
	testassert.NoErr(t, ConfirmTaskStart(root, moved))
	cursor := bound(t, root, moved.TaskID)
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, cursor.Entry, TakeoverInput{Owner: "claude", Session: "claude s2", Window: "w3"})), "takeover")
	check("takeover", "claude", "w3")
	cursor = bound(t, root, moved.TaskID)
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, cursor.Entry, "w4", "")), "window")
	check("window write-back", "claude", "w4")
}

// A move that changes no text leaves a legacy card in Chinese on disk, so the
// journal must record those bytes: recovery of a move interrupted after the
// rename compares them with the card at the target.
func TestInterruptedMoveOfLegacyCardRecovers(t *testing.T) {
	root := tempBoard(t)
	s := writeLegacyDirCard(t, root, "legacy-recovery", legacyDirCard)
	id := s.Entry.TaskID
	stop := errors.New("interrupted")
	err := withTransactionCheckpoint(nil, root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(at string) error {
		if at == "revision" {
			return stop
		}
		return nil
	}, func(tx *Transaction) error { return tx.Relocate(id, "todo") })
	testassert.ErrIs(t, err, stop, "interruption")
	testassert.NoErr(t, RecoverTransactions(root), "recovery")
	recovered := transactionSnapshot(t, root, id)
	testassert.Eq(t, recovered.Entry.State, "todo", "state %s", recovered.Entry.State)
	disk, err := os.ReadFile(recovered.Entry.Document)
	testassert.False(t, err != nil || string(disk) != legacyDirCard, "card bytes changed by recovery: %v", err)
}

// legacyCard is a complete card in the pre-rename Chinese schema, as cards
// created before the token rename still look on disk.
const legacyCard = `# 旧卡

- 类型: Chore
- 任务组:
- 创建时间: 2026-09-01 03:00
- 负责人:
- 会话:
- 窗口:
- 开始时间: 2026-09-01 04:00
- 完成时间:
- 任务分支: legacy-branch
- 结果:

## 任务目标

旧卡目标

## 用户决策

N/A

## 预期成果

旧卡成果

## 验收条件

- [ ] 旧卡条件

## 威胁模型

N/A

## 不在本轮范围

- 无

## 讨论与决策

自审: 通过

## 实施与验证

已完成

## 完成总结

旧卡总结
`

// mixedCard keeps the legacy spelling for the fields a running agent writes back
// and uses the canonical names everywhere else, which is what an old card looks
// like after one command has updated it.
func mixedCard() string {
	text := legacyCard
	for _, pair := range [][2]string{
		{"## 任务目标", "## " + SectionGoal},
		{"## 预期成果", "## " + SectionExpectedOutcome},
		{"## 验收条件", "## " + SectionAcceptanceCriteria},
		{"## 不在本轮范围", "## " + SectionOutOfScope},
		{"## 完成总结", "## " + SectionSummary},
		{"- 任务分支:", "- " + FieldTaskBranch + ":"},
		{"- 结果:", "- " + FieldResult + ":"},
	} {
		text = strings.Replace(text, pair[0], pair[1], 1)
	}
	return text
}

func writeCard(t *testing.T, root, state, taskID, text string) string {
	t.Helper()
	path := filepath.Join(root, state, taskID+".md")
	testassert.NoErr(t, os.WriteFile(path, []byte(text), 0o644))
	return path
}

// A new card carries only canonical tokens, whatever the output language is.
func TestNewCardUsesCanonicalTokensOnly(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	capture(t, func() int { return newCard("chore", "schema-tokens", "字段", false) })
	text := testkit.ReadFile(t, filepath.Join(root, "backlog", todayID("schema-tokens"), "spec.md"))

	for _, name := range []string{
		FieldType, FieldTaskGroup, FieldCreatedAt, FieldOwner, FieldSession, FieldWindow,
		FieldStartedAt, FieldFinishedAt, FieldTaskBranch, FieldResult,
	} {
		if count := strings.Count(text, "\n- "+name+":"); count != 1 {
			t.Fatalf("field %s appears %d times", name, count)
		}
	}
	for _, name := range []string{
		SectionGoal, SectionUserDecisions, SectionExpectedOutcome, SectionAcceptanceCriteria,
		SectionThreatModel, SectionOutOfScope, SectionDiscussion, SectionImplementation, SectionSummary,
	} {
		if count := strings.Count(text, "\n## "+name+"\n"); count != 1 {
			t.Fatalf("section %s appears %d times", name, count)
		}
	}
	testassert.Contains(t, text, Placeholder, "template lost its placeholder")
	for _, names := range []map[string]string{legacyFieldNames, legacySectionNames, legacyMarkerNames} {
		for legacy := range names {
			testassert.False(t, strings.Contains(text, "\n- "+legacy+":") || strings.Contains(text, "\n## "+legacy+"\n"), "new card still carries the legacy token %s", legacy)
		}
	}
}

// A legacy or mixed card is read with English names, so it keeps passing the
// gates it passed before the rename.
func TestGatesAcceptLegacyAndMixedCards(t *testing.T) {
	resetLang(t)
	for _, form := range []struct {
		name string
		text string
	}{
		{"legacy", legacyCard},
		{"mixed", mixedCard()},
	} {
		t.Run(form.name, func(t *testing.T) {
			root := tempBoard(t)
			taskID := todayID(form.name + "-card")
			path := writeCard(t, root, "working", taskID, form.text)

			if code, _, _, err := CheckBoard(root, []string{taskID}, false); err != nil || code != 0 {
				t.Fatalf("check code=%d err=%v", code, err)
			}
			text := NormalizeLegacyCard(form.text)
			if got := MetadataFrom(text, FieldTaskBranch); got != "legacy-branch" {
				t.Fatalf("task branch %q", got)
			}
			if got := MetadataFrom(text, FieldStartedAt); got != "2026-09-01 04:00" {
				t.Fatalf("started at %q", got)
			}
			testassert.True(t, testassert.OkOf(SectionBody(text, SectionDiscussion)), "discussion section not found")

			// The done gate reads RESULT and SUMMARY through the same aliases.
			if code, _, err := capture(t, func() int { return moveCard(taskID, "done") }); code == 0 {
				t.Fatalf("done must require a result: %s", err)
			}
			data, err := os.ReadFile(path)
			testassert.NoErr(t, err)
			updated := strings.Replace(string(data), "- 结果:", "- 结果: completed", 1)
			updated = strings.Replace(updated, "- "+FieldResult+":", "- "+FieldResult+": completed", 1)
			writeCard(t, root, "working", taskID, updated)
			testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{Maintenance: true})))
			exemptReviewFixture(t, root, taskID)
			if code, _, err := capture(t, func() int { return moveCard(taskID, "done") }); code != 0 {
				t.Fatalf("done: %s", err)
			}
			done, err := os.ReadFile(filepath.Join(root, "done", taskID, "spec.md"))
			testassert.NoErr(t, err)
			testassert.Eq(t, // The completion time is written in place, so the card gains exactly
				// one finished-at field in the canonical spelling.
				len(FieldLineRe(FieldFinishedAt).FindAllString(string(done), -1)), 1, "finished-at fields")
			testassert.Contains(t, string(done), "- "+FieldFinishedAt+": ", "completion time not written in canonical form: %s", done)
		})
	}
}

// A legacy card that still writes its group inside the discussion block is read
// through both the converted legacy marker and the canonical one.
func TestLegacyDiscussionMetadataStillParses(t *testing.T) {
	resetLang(t)
	for marker, group := range map[string]string{
		"任务组":          "20260820-legacy-group",
		FieldTaskGroup: "20260820-canonical-group",
	} {
		text := strings.Replace(
			legacyCard, "自审: 通过", marker+": "+group+"\n自审: 通过", 1,
		)
		if got := TaskGroupFrom(NormalizeLegacyCard(text)); got != group {
			t.Fatalf("marker %s: group %q", marker, got)
		}
	}
}

func TestCommittedViewReadsALegacyCardWithEnglishNames(t *testing.T) {
	root := tempBoard(t)
	card := writeLegacyDirCard(t, root, "legacy-view", legacyDirCard)
	id := card.Entry.TaskID
	err := WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		view, err := tx.ReadOnly().CommittedView()
		if err != nil {
			return err
		}
		text, err := view.Document(id)
		if err != nil {
			return err
		}
		if want, _ := normalizeLegacyCard(legacyDirCard); text != want {
			t.Fatalf("committed view differs from the normalized card:\n%s", text)
		}
		return nil
	})
	testassert.NoErr(t, err)
}

// A view sent by a server that does not convert legacy cards is converted when
// the client restores it, and a view that is already English is left alone.
func TestRestoreViewConvertsLegacyText(t *testing.T) {
	english, _ := normalizeLegacyCard(legacyDirCard)
	view := CapturedView{Location: "project:p", Cards: []CapturedCard{
		{TaskID: "20260906-old-task", State: "done", Kind: "large", Text: legacyDirCard, Revision: 1},
		{TaskID: "20260906-new-task", State: "done", Kind: "large", Text: english, Revision: 2},
	}}
	restored, err := RestoreView(view)
	testassert.NoErr(t, err)
	for _, id := range []string{"20260906-old-task", "20260906-new-task"} {
		text, err := restored.Document(id)
		testassert.False(t, err != nil || text != english, "%s: restored text differs: %v\n%s", id, err, text)
	}
	if got := MetadataFrom(english, FieldResult); got != "completed" {
		t.Fatalf("result %q", got)
	}
}

// The v1 import writes the staged copy, which the server compares with the
// source bytes, so the default SIZE line goes into the card as it is on disk.
func TestDefaultMissingSizeKeepsTheBytesOfALegacyCard(t *testing.T) {
	root := tempBoard(t)
	noSize := strings.Replace(legacyDirCard, "- SIZE: small\n", "", 1)
	card := writeLegacyDirCard(t, root, "legacy-size", noSize)
	changed, err := DefaultMissingSize(root)
	testassert.False(t, err != nil || len(changed) != 1 || changed[0].TaskID != card.Entry.TaskID, "defaulted %+v: %v", changed, err)
	disk, err := os.ReadFile(card.Entry.Document)
	testassert.NoErr(t, err)
	testassert.False(t, string(disk) != DefaultedSizeText(noSize) || len(disk) != len(noSize)+len("- SIZE: large\n") || !strings.Contains(string(disk), "- 类型: Bug\n"), "the card changed beyond the inserted SIZE line:\n%s", disk)
}

// An update that submits the card as it reads, or as it is on disk, changes no
// text, so the card keeps its Chinese bytes while the revision still advances.
func TestLegacyCardUpdateWithoutTextChangeKeepsDiskBytes(t *testing.T) {
	root := tempBoard(t)
	card := writeLegacyDirCard(t, root, "legacy-same", legacyDirCard)
	id := card.Entry.TaskID
	for name, submit := range map[string]func(Snapshot) string{
		"as shown":   func(s Snapshot) string { return s.Text },
		"as on disk": func(Snapshot) string { return legacyDirCard },
	} {
		before := transactionSnapshot(t, root, id)
		testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: submit(before), ExpectedRevision: before.Revision}), "%s", name)
		disk, err := os.ReadFile(card.Entry.Document)
		testassert.False(t, err != nil || string(disk) != legacyDirCard, "%s: an update that changes no text rewrote the card: %v", name, err)
		if after := transactionSnapshot(t, root, id); after.Revision <= before.Revision || after.Text != before.Text {
			t.Fatalf("%s: revision %d -> %d", name, before.Revision, after.Revision)
		}
	}
}

package board

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func resetLang(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "cn"})
}

func writeCompleteConfig(t *testing.T) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "cn"
	cfg.AgentLanguage = "zh-CN"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
}

func tempBoard(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, state := range States {
		testassert.NoErr(t, os.Mkdir(filepath.Join(root, state), 0o755))
	}
	t.Setenv(EnvBoardDir, root)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	writeCompleteConfig(t)
	rules := filepath.Join(t.TempDir(), "KANDER-KANBAN-RULES.md")
	testassert.NoErr(t, os.WriteFile(rules, []byte("# 全局文件看板规则\n"), 0o644))
	installPathsFn = func() (config.InstallPaths, error) {
		return config.InstallPaths{RulesDir: filepath.Dir(rules)}, nil
	}
	t.Cleanup(func() { installPathsFn = config.CurrentInstallPaths })
	return root
}

func capture(t *testing.T, fn func() int) (int, string, string) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	testassert.NoErr(t, err)
	errR, errW, err := os.Pipe()
	testassert.NoErr(t, err)
	os.Stdout, os.Stderr = outW, errW
	code := fn()
	_ = outW.Close()
	_ = errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	out, _ := io.ReadAll(outR)
	errb, _ := io.ReadAll(errR)
	_ = outR.Close()
	_ = errR.Close()
	return code, string(out), string(errb)
}

func makeReady(t *testing.T, path string) {
	t.Helper()
	text := testkit.ReadFile(t, path)
	for _, replacement := range []string{"实现目标", "产生可验证结果", "满足验收", "无额外范围"} {
		text = strings.Replace(text, "<FILL_IN>", replacement, 1)
	}
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: 通过\nCARD_REVIEW: 通过\n", 1)
	testassert.NoErr(t, os.WriteFile(path, []byte(text), 0o644))
}

func complete(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	text := strings.Replace(string(data), "- RESULT:\n", "- RESULT: completed\n", 1)
	text = strings.ReplaceAll(text, "<FILL_IN>", "验证通过")
	testassert.NoErr(t, os.WriteFile(path, []byte(text), 0o644))
	if filepath.Base(path) == "spec.md" {
		exemptReviewFixture(t, filepath.Dir(filepath.Dir(filepath.Dir(path))), filepath.Base(filepath.Dir(path)))
	}
}

func setMeta(t *testing.T, path, old, neu string) {
	t.Helper()
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, []byte(strings.Replace(string(data), old, neu, 1)), 0o644))
}

func todayID(slug string) string {
	return time.Now().Format("20060102") + "-" + slug + "-task"
}

func TestSmallAndLargeLifecycle(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	smallID := todayID("small-fix")
	if code, _, err := capture(t, func() int { return newCard("bug", "small-fix", "修复小问题", false) }); code != 0 {
		t.Fatalf("new small: %s", err)
	}
	small := filepath.Join(root, "backlog", smallID, "spec.md")
	if code, _, err := capture(t, func() int { return moveCard(smallID, "todo") }); code == 0 {
		t.Fatalf("expected todo reject: %s", err)
	}
	makeReady(t, small)
	if code, _, err := capture(t, func() int { return moveCard(smallID, "todo") }); code != 0 {
		t.Fatalf("todo: %s", err)
	}
	if code, _, err := capture(t, func() int { return moveCard(smallID, "working") }); code != 0 {
		t.Fatalf("working: %s", err)
	}
	small = filepath.Join(root, "working", smallID, "spec.md")
	complete(t, small)
	if code, _, err := capture(t, func() int { return moveCard(smallID, "done") }); code != 0 {
		t.Fatalf("done: %s", err)
	}

	largeID := todayID("large-feature")
	if code, _, err := capture(t, func() int { return newCard("feature", "large-feature", "大型功能", true) }); code != 0 {
		t.Fatalf("new large: %s", err)
	}
	spec := filepath.Join(root, "backlog", largeID, "spec.md")
	makeReady(t, spec)
	capture(t, func() int { return moveCard(largeID, "todo") })
	capture(t, func() int { return moveCard(largeID, "working") })
	spec = filepath.Join(root, "working", largeID, "spec.md")
	complete(t, spec)
	setMeta(t, spec, "- FINISHED_AT:\n", "")
	if code, _, _ := capture(t, func() int { return moveCard(largeID, "done") }); code == 0 {
		t.Fatal("expected missing report")
	}
	testassert.NoErr(t, os.WriteFile(filepath.Join(filepath.Dir(spec), "report.md"), []byte("# 完成报告\n\n验证通过.\n"), 0o644))
	if code, _, err := capture(t, func() int { return moveCard(largeID, "done") }); code != 0 {
		t.Fatalf("large done: %s", err)
	}

	completed, _ := os.ReadFile(filepath.Join(root, "done", smallID, "spec.md"))
	testassert.True(t, regexp.MustCompile(`(?m)^- FINISHED_AT: \d{4}-\d{2}-\d{2} \d{2}:\d{2}$`).Match(completed), "completion field: %s", completed)
	code, out, _ := capture(t, func() int { return checkBoardCmd(false) })
	testassert.False(t, code != 0 || out != "通过: 0 个任务\n", "check: code=%d out=%q", code, out)
	code, out, _ = capture(t, func() int { return checkBoardCmd(true) })
	testassert.False(t, code != 0 || out != "通过: 2 个任务\n", "check --all: code=%d out=%q", code, out)
}

func TestPickAndReviewTransitions(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := todayID("pick")
	capture(t, func() int { return newCard("chore", "pick", "挑选任务", false) })
	task := filepath.Join(root, "backlog", taskID, "spec.md")
	code, _, err := capture(t, func() int { return pickCard(taskID) })
	testassert.False(t, code == 0 || !strings.Contains(err, "任务未满足 todo 条件"), "pick unread: %s", err)
	makeReady(t, task)
	if code, _, err := capture(t, func() int { return pickCard(taskID) }); code != 0 {
		t.Fatalf("pick: %s", err)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "todo", taskID, "spec.md"))))
	code, _, err = capture(t, func() int { return pickCard(taskID) })
	testassert.False(t, code == 0 || !strings.Contains(err, "不允许迁移: todo -> todo"), "repick: %s", err)
	if code, _, err := capture(t, func() int { return moveCard(taskID, "backlog") }); code != 0 {
		t.Fatalf("todo to backlog: %s", err)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "backlog", taskID, "spec.md"))))
	if code, _, err := capture(t, func() int { return pickCard(taskID) }); code != 0 {
		t.Fatalf("repick after backlog: %s", err)
	}

	code, _, err = capture(t, func() int { return moveCard(taskID, "review") })
	testassert.False(t, code == 0 || !strings.Contains(err, "todo -> review"), "skip review: %s", err)
	capture(t, func() int { return moveCard(taskID, "working") })
	working := filepath.Join(root, "working", taskID, "spec.md")
	code, _, err = capture(t, func() int { return moveCard(taskID, "review") })
	testassert.False(t, code == 0 || !strings.Contains(err, "TASK_BRANCH"), "review branch: %s", err)
	setMeta(t, working, "- TASK_BRANCH:\n", "- TASK_BRANCH: review-flow\n")
	if code, _, err := capture(t, func() int { return moveCard(taskID, "review") }); code != 0 {
		t.Fatalf("to review: %s", err)
	}
	review := filepath.Join(root, "review", taskID, "spec.md")
	capture(t, func() int { return moveCard(taskID, "working") })
	capture(t, func() int { return moveCard(taskID, "review") })
	if code, _, _ := capture(t, func() int { return moveCard(taskID, "done") }); code == 0 {
		t.Fatal("done without complete")
	}
	complete(t, review)
	if code, _, err := capture(t, func() int { return moveCard(taskID, "done") }); code != 0 {
		t.Fatalf("review to done: %s", err)
	}
}

func TestCheckDependenciesAndScope(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	ids := map[string]string{}
	for _, slug := range []string{"dependency-source", "dependency-internal", "dependency-external", "dependency-group-first", "dependency-group-second"} {
		id := todayID(slug)
		ids[slug] = id
		capture(t, func() int { return newCard("chore", slug, "任务 "+slug, false) })
		path := filepath.Join(root, "backlog", id, "spec.md")
		makeReady(t, path)
		capture(t, func() int { return moveCard(id, "todo") })
	}
	todo := func(slug string) string { return filepath.Join(root, "todo", ids[slug], "spec.md") }
	setMeta(t, todo("dependency-source"), "- TASK_GROUP:\n", "- TASK_GROUP: 20260901-source-group\n")
	setMeta(t, todo("dependency-internal"), "- TASK_GROUP:\n", "- TASK_GROUP: 20260901-source-group\n")
	setMeta(t, todo("dependency-external"), "- TASK_GROUP:\n", "- TASK_GROUP: 20260901-external-group\n")
	setMeta(t, todo("dependency-group-first"), "- TASK_GROUP:\n", "- TASK_GROUP: 20260901-expanded-group\n")
	setMeta(t, todo("dependency-group-second"), "- TASK_GROUP:\n", "- TASK_GROUP: 20260901-expanded-group\n")
	prereq := ids["dependency-internal"] + ", " + ids["dependency-external"] + ", 20260901-expanded-group"
	setMeta(t, todo("dependency-source"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+prereq+"\n```\n\n")
	setMeta(t, todo("dependency-internal"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: N/A\n```\n\n")

	board, err := Scan(root)
	testassert.NoErr(t, err)
	deps, err := TaskDependenciesOf(board.Entries[ids["dependency-source"]], board, nil)
	testassert.NoErr(t, err)
	testassert.Eq(t, strings.Join(deps.InternalTasks, ","), ids["dependency-internal"], "internal %+v", deps)
	testassert.Eq(t, strings.Join(deps.ExternalTasks, ","), ids["dependency-external"], "external %+v", deps)
	testassert.Eq(t, strings.Join(deps.TaskGroups, ","), "20260901-expanded-group", "groups %+v", deps)
	wantExpanded := []string{ids["dependency-internal"], ids["dependency-external"], ids["dependency-group-first"], ids["dependency-group-second"]}
	testassert.Eq(t, strings.Join(deps.ExpandedTaskIDs, ","), strings.Join(wantExpanded, ","), "expanded %+v want %v", deps.ExpandedTaskIDs, wantExpanded)
	code, out, _ := capture(t, func() int { return checkBoardCmd(false) })
	testassert.False(t, code != 0 || out != "通过: 5 个任务\n", "check deps: %d %q", code, out)

	missingID := todayID("dependency-missing")
	capture(t, func() int { return newCard("chore", "dependency-missing", "任务 dependency-missing", false) })
	mp := filepath.Join(root, "backlog", missingID, "spec.md")
	makeReady(t, mp)
	capture(t, func() int { return moveCard(missingID, "todo") })
	setMeta(t, filepath.Join(root, "todo", missingID, "spec.md"), "- TASK_GROUP:\n", "- TASK_GROUP: 20260901-validation-group\n")
	setMeta(t, filepath.Join(root, "todo", missingID, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: 20260901-does-not-exist-task\n```\n\n")
	code, _, errb := capture(t, func() int { return checkBoardCmd(false, missingID) })
	testassert.False(t, code == 0 || !strings.Contains(errb, "20260901-does-not-exist-task"), "missing prereq: %s", errb)

	notes := filepath.Join(root, "backlog", "notes.md")
	_ = os.WriteFile(notes, []byte("随手记"), 0o644)
	code, _, errb = capture(t, func() int { return checkBoardCmd(false) })
	testassert.False(t, code == 0 || !strings.Contains(errb, "notes.md"), "invalid entry: %s", errb)
	cleanID := ids["dependency-internal"]
	code, out, errb = capture(t, func() int { return checkBoardCmd(false, cleanID) })
	testassert.False(t, code != 0 || out != "通过: 1 个任务\n" || errb != "", "targeted: code=%d out=%q err=%q", code, out, errb)

	_ = os.WriteFile(filepath.Join(root, "done", "notes.md"), []byte("旧笔记"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "archived", "notes.md"), []byte("归档笔记"), 0o644)
	empty := t.TempDir()
	for _, state := range States {
		_ = os.Mkdir(filepath.Join(empty, state), 0o755)
	}
	t.Setenv(EnvBoardDir, empty)
	code, out, errb = capture(t, func() int { return checkBoardCmd(false) })
	testassert.False(t, code != 0 || out != "通过: 0 个任务\n", "empty check %d %q %q", code, out, errb)
	_ = os.WriteFile(filepath.Join(empty, "done", "notes.md"), []byte("旧笔记"), 0o644)
	_ = os.WriteFile(filepath.Join(empty, "archived", "notes.md"), []byte("归档笔记"), 0o644)
	code, out, errb = capture(t, func() int { return checkBoardCmd(false) })
	testassert.False(t, code != 0 || out != "通过: 0 个任务\n" || errb != "", "skip done/archived: %d %q %q", code, out, errb)
	code, out, errb = capture(t, func() int { return checkBoardCmd(true) })
	testassert.False(t, code == 0 || !strings.Contains(out, "已检查: 0 个有效, 2 个无效"), "--all: %d %q %q", code, out, errb)
}

func TestInitLayoutAndArchive(t *testing.T) {
	resetLang(t)
	project := t.TempDir()
	t.Setenv(EnvBoardDir, "")
	rulesDir := filepath.Join(t.TempDir(), "rules")
	_ = os.MkdirAll(rulesDir, 0o755)
	_ = os.WriteFile(filepath.Join(rulesDir, "KANDER-KANBAN-RULES.md"), []byte("# 全局文件看板规则\n"), 0o644)
	installPathsFn = func() (config.InstallPaths, error) {
		return config.InstallPaths{RulesDir: rulesDir}, nil
	}
	t.Cleanup(func() { installPathsFn = config.CurrentInstallPaths })

	code, out, err := capture(t, func() int { return initBoardCmd(project) })
	testassert.Eq(t, code, 0, "init: %s", err)
	testassert.False(t, !strings.Contains(out, "已初始化:") || !strings.Contains(out, "规则:"), "init out %q", out)
	for _, state := range States {
		if st, e := os.Stat(filepath.Join(project, "kanban", state)); e != nil || !st.IsDir() {
			t.Fatalf("missing %s: %v", state, e)
		}
	}
	if code, _, err := capture(t, func() int { return initBoardCmd(project) }); code != 0 {
		t.Fatalf("init idempotent: %s", err)
	}

	gitProj := t.TempDir()
	cmd := exec.Command("git", "init", "-q", gitProj)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %s", err, out)
	}
	if code, _, err := capture(t, func() int { return initBoardCmd(gitProj) }); code != 0 {
		t.Fatalf("git init board: %s", err)
	}
	exclude, _ := os.ReadFile(filepath.Join(gitProj, ".git", "info", "exclude"))
	count := 0
	for _, line := range strings.Split(string(exclude), "\n") {
		if line == "/kanban/" {
			count++
		}
	}
	testassert.Eq(t, count, 1, "exclude %q", exclude)
	capture(t, func() int { return initBoardCmd(gitProj) })
	exclude, _ = os.ReadFile(filepath.Join(gitProj, ".git", "info", "exclude"))
	count = 0
	for _, line := range strings.Split(string(exclude), "\n") {
		if line == "/kanban/" {
			count++
		}
	}
	testassert.Eq(t, count, 1, "exclude twice %q", exclude)

	root := tempBoard(t)
	taskID := todayID("retired")
	capture(t, func() int { return newCard("research", "retired", "终止研究", false) })
	task := filepath.Join(root, "backlog", taskID, "spec.md")
	if code, _, _ := capture(t, func() int { return moveCard(taskID, "archived") }); code == 0 {
		t.Fatal("archive without result")
	}
	setMeta(t, task, "- RESULT:\n", "- RESULT: cancelled\n")
	if code, _, err := capture(t, func() int {
		return moveCardWith(taskID, "archived", MoveOptions{Reason: "cancelled by user", Decision: "test decision"})
	}); code != 0 {
		t.Fatalf("archive: %s", err)
	}
	code, _, errText := capture(t, func() int {
		return moveCardWith(taskID, "trash", MoveOptions{Result: "trashed", Reason: "deleted by user", Decision: "test decision"})
	})
	testassert.False(t, code == 0 || !strings.Contains(errText, "最终态"), "archived card left its final state: %d %s", code, errText)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "archived", taskID, "spec.md"))))
}

func TestLegacyReviewAutocreateAndReject(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := todayID("legacy-board")
	capture(t, func() int { return newCard("chore", "legacy-board", "任务 legacy-board", false) })
	makeReady(t, filepath.Join(root, "backlog", taskID, "spec.md"))
	capture(t, func() int { return moveCard(taskID, "todo") })
	testassert.NoErr(t, os.RemoveAll(filepath.Join(root, "review")))
	if code, out, err := capture(t, func() int { return loadBoardCmd() }); code != 0 {
		t.Fatalf("list recreate review: %s %s", err, out)
	}
	if st, err := os.Stat(filepath.Join(root, "review")); err != nil || !st.IsDir() {
		t.Fatal("review not recreated")
	}
	testassert.NoErr(t, os.RemoveAll(filepath.Join(root, "review")))
	testassert.NoErr(t, os.RemoveAll(filepath.Join(root, "archived")))
	code, _, errb := capture(t, func() int { return loadBoardCmd() })
	testassert.False(t, code == 0 || !strings.Contains(errb, "状态目录不存在"), "missing archived: %s", errb)
	if _, err := os.Stat(filepath.Join(root, "review")); !os.IsNotExist(err) {
		t.Fatal("must not create review when other states missing")
	}

	root = tempBoard(t)
	capture(t, func() int { return newCard("chore", "occupied-review", "任务 occupied-review", false) })
	makeReady(t, filepath.Join(root, "backlog", todayID("occupied-review"), "spec.md"))
	_ = os.RemoveAll(filepath.Join(root, "review"))
	_ = os.WriteFile(filepath.Join(root, "review"), []byte(""), 0o644)
	code, _, errb = capture(t, func() int { return loadBoardCmd() })
	testassert.False(t, code == 0 || !strings.Contains(errb, "状态路径不是目录"), "review file: %s", errb)
}

func TestDuplicateCycleAndSymlinkTargets(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := todayID("duplicate")
	capture(t, func() int { return newCard("chore", "duplicate", "重复检测", false) })
	if code, _, _ := capture(t, func() int { return moveCard(taskID, "working") }); code == 0 {
		t.Fatal("backlog to working")
	}
	_ = os.Mkdir(filepath.Join(root, "todo", taskID), 0o755)
	_ = os.WriteFile(filepath.Join(root, "todo", taskID, "spec.md"), []byte("# 重复\n"), 0o644)
	code, _, errb := capture(t, func() int { return checkBoardCmd(false) })
	testassert.False(t, code == 0 || !strings.Contains(errb, "重复任务 ID"), "dup: %s", errb)

	root = tempBoard(t)
	first := todayID("dependency-cycle-first")
	second := todayID("dependency-cycle-second")
	for _, slug := range []string{"dependency-cycle-first", "dependency-cycle-second"} {
		capture(t, func() int { return newCard("chore", slug, "任务 "+slug, false) })
		p := filepath.Join(root, "backlog", todayID(slug), "spec.md")
		makeReady(t, p)
		capture(t, func() int { return moveCard(todayID(slug), "todo") })
	}
	setMeta(t, filepath.Join(root, "todo", first, "spec.md"), "- TASK_GROUP:\n", "- TASK_GROUP: 20260901-cycle-first-group\n")
	setMeta(t, filepath.Join(root, "todo", second, "spec.md"), "- TASK_GROUP:\n", "- TASK_GROUP: 20260901-cycle-second-group\n")
	setMeta(t, filepath.Join(root, "todo", first, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+second+"\n```\n\n")
	setMeta(t, filepath.Join(root, "todo", second, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+first+"\n```\n\n")
	code, _, errb = capture(t, func() int { return checkBoardCmd(false, first) })
	testassert.False(t, code == 0 || !strings.Contains(errb, "依赖成环"), "cycle: %s", errb)

	if runtime.GOOS == "windows" {
		return
	}
	root = tempBoard(t)
	linkID := todayID("target-link")
	outside := filepath.Join(t.TempDir(), "outside-target.md")
	_ = os.WriteFile(outside, []byte("outside\n"), 0o644)
	testassert.NoErr(t, os.Symlink(outside, filepath.Join(root, "todo", linkID+".md")))
	code, _, errb = capture(t, func() int { return checkBoardCmd(false, linkID) })
	testassert.False(t, code == 0 || !strings.Contains(errb, "符号链接/重解析点"), "symlink: %s", errb)
	_ = os.Remove(filepath.Join(root, "todo", linkID+".md"))
	_ = os.Mkdir(filepath.Join(root, "todo", linkID), 0o755)
	code, _, errb = capture(t, func() int { return checkBoardCmd(false, linkID) })
	testassert.False(t, code == 0 || !strings.Contains(errb, "大任务缺少 spec.md"), "missing spec: %s", errb)
}

func TestDoneMetadataKeepsWorking(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := todayID("bad-done-metadata")
	capture(t, func() int { return newCard("chore", "bad-done-metadata", "任务 bad-done-metadata", false) })
	p := filepath.Join(root, "backlog", taskID, "spec.md")
	makeReady(t, p)
	capture(t, func() int { return moveCard(taskID, "todo") })
	capture(t, func() int { return moveCard(taskID, "working") })
	p = filepath.Join(root, "working", taskID, "spec.md")
	complete(t, p)
	data, _ := os.ReadFile(p)
	_ = os.WriteFile(p, bytes.Replace(data, []byte("- FINISHED_AT:\n"), []byte("- FINISHED_AT:\n- FINISHED_AT:\n"), 1), 0o644)
	code, _, err := capture(t, func() int { return moveCard(taskID, "done") })
	testassert.False(t, code == 0 || !strings.Contains(err, "缺少唯一元数据字段: FINISHED_AT"), "dup complete: %s", err)
	if _, e := os.Stat(p); e != nil {
		t.Fatal("should remain in working")
	}
}

func TestEnglishCheck(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	t.Setenv(config.EnvLang, "en")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	code, out, _ := capture(t, func() int { return checkBoardCmd(false) })
	testassert.False(t, code != 0 || out != "ok: 0 tasks\n", "en check: %d %q", code, out)
	_ = root
}

func TestBoardRootRejectsSymlinkKanbanWithoutWalkingPast(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink locate coverage")
	}
	resetLang(t)
	ancestor := t.TempDir()
	realBoard := filepath.Join(ancestor, "kanban")
	for _, state := range States {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(realBoard, state), 0o755))
	}
	project := filepath.Join(ancestor, "project")
	nested := filepath.Join(project, "src")
	testassert.NoErr(t, os.MkdirAll(nested, 0o755))
	outside := t.TempDir()
	testassert.NoErr(t, os.Symlink(outside, filepath.Join(project, "kanban")))
	rules := filepath.Join(t.TempDir(), "KANDER-KANBAN-RULES.md")
	testassert.NoErr(t, os.WriteFile(rules, []byte("# 全局文件看板规则\n"), 0o644))
	installPathsFn = func() (config.InstallPaths, error) {
		return config.InstallPaths{RulesDir: filepath.Dir(rules)}, nil
	}
	t.Cleanup(func() { installPathsFn = config.CurrentInstallPaths })
	t.Setenv(EnvBoardDir, "")
	t.Chdir(nested)

	code, _, errb := capture(t, func() int { return loadBoardCmd() })
	testassert.False(t, code == 0 || !strings.Contains(errb, "不得是符号链接/重解析点"), "expected fail-closed on symlink kanban, got code=%d err=%q", code, errb)
	testassert.NotContains(t, errb, realBoard, "walked past symlink onto ancestor board: %s", errb)
}

func TestInitBoardRejectsSymlinkAncestor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink initialization coverage")
	}
	resetLang(t)
	realParent := t.TempDir()
	linkParent := t.TempDir()
	linked := filepath.Join(linkParent, "linked")
	testassert.NoErr(t, os.Symlink(realParent, linked))
	t.Setenv(EnvBoardDir, filepath.Join(linked, "kanban"))
	rules := filepath.Join(t.TempDir(), "KANDER-KANBAN-RULES.md")
	testassert.NoErr(t, os.WriteFile(rules, []byte("# rules\n"), 0o600))
	installPathsFn = func() (config.InstallPaths, error) {
		return config.InstallPaths{RulesDir: filepath.Dir(rules)}, nil
	}
	t.Cleanup(func() { installPathsFn = config.CurrentInstallPaths })
	if _, _, _, err := InitBoard(""); err == nil {
		t.Fatal("symlink ancestor accepted")
	}
	if _, err := os.Stat(filepath.Join(realParent, "kanban")); !os.IsNotExist(err) {
		t.Fatal("initialization wrote through symlink ancestor")
	}
}

func TestCacheRootAndEnsureCacheDir(t *testing.T) {
	root := t.TempDir()
	if got, want := CacheRoot(root), filepath.Join(root, ".kander", "caches"); got != want {
		t.Fatalf("CacheRoot=%s want %s", got, want)
	}
	path, err := EnsureCacheDir(root, "triage", "alice-repo-7")
	testassert.NoErr(t, err, "EnsureCacheDir")
	want := filepath.Join(root, ".kander", "caches", "triage", "alice-repo-7")
	testassert.Eq(t, path, want, "path=%s want %s", path, want)
	info, err := os.Stat(path)
	testassert.False(t, err != nil || !info.IsDir(), "cache directory missing: %v", err)
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("cache directory mode=%o", info.Mode().Perm())
	}
}

func TestEnsureCacheDirRejectsEscapingParts(t *testing.T) {
	root := t.TempDir()
	for _, parts := range [][]string{
		{"..", "escape"},
		{"triage/../escape"},
		{"triage", ""},
		{"."},
		{"/absolute"},
		{`windows\escape`},
	} {
		testassert.Err(t, testassert.ErrOf(EnsureCacheDir(root, parts...)), "parts %q must be refused", parts)
	}
	testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, ".kander"))), "a refused call must not create the cache root")
}

// A targeted scan must classify a missing ID the same way a full scan does:
// a coded not-found error from Locate, with the problem still reported, while
// a damaged card keeps its uncoded blocked error.
func TestTargetedScanLocatesMissingAndDamagedTasks(tt *testing.T) {
	root := tempBoard(tt)
	missing, damaged := "20261128-missing-task", "20261128-damaged-task"
	testassert.NoErr(tt, os.Mkdir(filepath.Join(root, "todo", damaged), 0o755))

	for _, scanner := range []struct {
		name string
		scan func() (Board, error)
	}{
		{"targeted", func() (Board, error) { return scanTargets(root, []string{missing, damaged}) }},
		{"full", func() (Board, error) { return scan(root) }},
	} {
		b, err := scanner.scan()
		testassert.NoErr(tt, err, "%s", scanner.name)
		_, err = Locate(b, missing)
		var located *Error
		testassert.False(tt, !errors.As(err, &located) || located.Code != "board.task_does_not_exist" || located.Message != t("board.task_does_not_exist", missing), "%s: missing task error = %#v", scanner.name, err)
		damagedPath := filepath.Join(root, "todo", damaged)
		_, err = Locate(b, damaged)
		testassert.False(tt, !errors.As(err, &located) || located.Code != "" || located.Message != t("board.large_task_is_missing_spec_md", damagedPath), "%s: damaged task error = %#v", scanner.name, err)
	}

	b, err := scanTargets(root, []string{missing})
	testassert.NoErr(tt, err)
	want := Problem{Path: root, Message: t("board.task_does_not_exist", missing)}
	testassert.True(tt, slices.ContainsFunc(b.Problems, func(p Problem) bool { return p.Path == want.Path && p.Message == want.Message }), "targeted scan problems = %#v", b.Problems)
	if _, problems, err := collectBoardProblems(root, []string{missing}, false, false); err != nil || len(problems) != 1 || problems[0].Message != want.Message {
		tt.Fatalf("check problems = %#v, %v", problems, err)
	}
}

func TestMetadataFromReusesCompiledPatternWithoutChangingSemantics(t *testing.T) {
	text := "# Title\n\n- TYPE: Feature\n- SIZE: small\n- LANGUAGE: zh-CN\n- OWNER:\n- 类型: Bug\n"
	if got := MetadataFrom(text, FieldType); got != "Feature" {
		t.Fatalf("first TYPE %q", got)
	}
	if got := MetadataFrom(text, FieldType); got != "Feature" {
		t.Fatalf("cached TYPE %q", got)
	}
	if got := MetadataFrom(text, FieldSize); got != "small" {
		t.Fatalf("SIZE %q", got)
	}
	if got := MetadataFrom(text, FieldLanguage); got != "zh-CN" {
		t.Fatalf("LANGUAGE %q", got)
	}
	if got := MetadataFrom(text, FieldOwner); got != "" {
		t.Fatalf("empty OWNER %q", got)
	}

	legacy := "# 旧\n\n- 类型: Chore\n- SIZE: large\n"
	if got := MetadataFrom(legacy, FieldType); got != "" {
		t.Fatalf("Chinese TYPE of a card that is not converted %q", got)
	}

	wrapped := "- TYPE: one\nstill-type\n- SIZE: small\n"
	if got := MetadataFrom(wrapped, FieldType); got != "one" {
		t.Fatalf("cross-line TYPE %q", got)
	}
}

func TestRouteRemarksReleaseOwnRegistration(t *testing.T) {
	root := t.TempDir()
	var calls []string
	sink := func(name string) func(string, string) {
		return func(code, text string) {
			calls = append(calls, name)
			testassert.CheckFalse(t, code != "test-code" || text != "test text\n", "remark = %q, %q", code, text)
		}
	}
	old := Remark
	Remark = sink("fallback")
	t.Cleanup(func() { Remark = old })

	first := RouteRemarks(root+string(os.PathSeparator)+".", sink("first"))
	second := RouteRemarks(root, sink("second"))
	t.Cleanup(first)
	t.Cleanup(second)
	emit := func() { remark(root, "test-code", "test text\n") }
	emit()
	first()
	first()
	emit()
	second()
	emit()

	first = RouteRemarks(root, sink("first"))
	second = RouteRemarks(root, sink("second"))
	t.Cleanup(first)
	t.Cleanup(second)
	second()
	emit()
	first()
	emit()
	want := []string{"second", "second", "fallback", "first", "fallback"}
	testassert.True(t, slices.Equal(calls, want), "called %v, want %v", calls, want)
}

func TestRouteRemarksConcurrent(t *testing.T) {
	root := t.TempDir()
	var calls atomic.Int64
	sink := func(string, string) { calls.Add(1) }
	release := RouteRemarks(root, sink)
	t.Cleanup(release)
	const workers, rounds = 8, 50
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range rounds {
				remove := RouteRemarks(root, sink)
				remark(root, "code", "text")
				remove()
			}
		})
	}
	wg.Wait()
	if got, want := calls.Load(), int64(workers*rounds); got != want {
		t.Fatalf("delivered %d remarks, want %d", got, want)
	}
}

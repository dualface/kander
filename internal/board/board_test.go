package board

import (
	"io"
	"os"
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
	testkit.WriteFile(t, rules, "# 全局文件看板规则\n")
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
	testkit.WriteFile(t, path, text)
}

func complete(t *testing.T, path string) {
	t.Helper()
	text := strings.Replace(testkit.ReadFile(t, path), "- RESULT:\n", "- RESULT: completed\n", 1)
	text = strings.ReplaceAll(text, "<FILL_IN>", "验证通过")
	testkit.WriteFile(t, path, text)
	if filepath.Base(path) == "spec.md" {
		exemptReviewFixture(t, filepath.Dir(filepath.Dir(filepath.Dir(path))), filepath.Base(filepath.Dir(path)))
	}
}

func setMeta(t *testing.T, path, old, neu string) {
	t.Helper()
	testkit.WriteFile(t, path, strings.Replace(testkit.ReadFile(t, path), old, neu, 1))
}

func todayID(slug string) string {
	return time.Now().Format("20060102") + "-" + slug + "-task"
}

func TestSmallAndLargeLifecycle(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	smallID := mustNewCard(t, "bug", "small-fix", "修复小问题", false)
	small := filepath.Join(root, "backlog", smallID, "spec.md")
	mustFailCmd(t, func() int { return moveCard(smallID, "todo") })
	makeReady(t, small)
	mustCmd(t, func() int { return moveCard(smallID, "todo") }, "todo")
	mustCmd(t, func() int { return moveCard(smallID, "working") }, "working")
	small = filepath.Join(root, "working", smallID, "spec.md")
	complete(t, small)
	mustCmd(t, func() int { return moveCard(smallID, "done") }, "done")

	largeID := mustNewCard(t, "feature", "large-feature", "大型功能", true)
	spec := filepath.Join(root, "backlog", largeID, "spec.md")
	makeReady(t, spec)
	mustCmd(t, func() int { return moveCard(largeID, "todo") }, "large todo")
	mustCmd(t, func() int { return moveCard(largeID, "working") }, "large working")
	spec = filepath.Join(root, "working", largeID, "spec.md")
	complete(t, spec)
	setMeta(t, spec, "- FINISHED_AT:\n", "")
	mustFailCmd(t, func() int { return moveCard(largeID, "done") })
	testkit.WriteFile(t, filepath.Join(filepath.Dir(spec), "report.md"), "# 完成报告\n\n验证通过.\n")
	mustCmd(t, func() int { return moveCard(largeID, "done") }, "large done")

	completed := testkit.ReadFile(t, filepath.Join(root, "done", smallID, "spec.md"))
	testassert.True(t, regexp.MustCompile(`(?m)^- FINISHED_AT: \d{4}-\d{2}-\d{2} \d{2}:\d{2}$`).MatchString(completed), "completion field: %s", completed)
	out, _ := mustCmd(t, func() int { return checkBoardCmd(false) }, "check")
	testassert.Eq(t, out, "通过: 0 个任务\n")
	out, _ = mustCmd(t, func() int { return checkBoardCmd(true) }, "check --all")
	testassert.Eq(t, out, "通过: 2 个任务\n")
}

func TestPickAndReviewTransitions(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := mustNewCard(t, "chore", "pick", "挑选任务", false)
	task := filepath.Join(root, "backlog", taskID, "spec.md")
	mustFailCmd(t, func() int { return pickCard(taskID) }, "任务未满足 todo 条件")
	makeReady(t, task)
	mustCmd(t, func() int { return pickCard(taskID) }, "pick")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "todo", taskID, "spec.md"))))
	mustFailCmd(t, func() int { return pickCard(taskID) }, "不允许迁移: todo -> todo")
	mustCmd(t, func() int { return moveCard(taskID, "backlog") }, "todo to backlog")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "backlog", taskID, "spec.md"))))
	mustCmd(t, func() int { return pickCard(taskID) }, "repick after backlog")

	mustFailCmd(t, func() int { return moveCard(taskID, "review") }, "todo -> review")
	mustCmd(t, func() int { return moveCard(taskID, "working") }, "working")
	working := filepath.Join(root, "working", taskID, "spec.md")
	mustFailCmd(t, func() int { return moveCard(taskID, "review") }, "TASK_BRANCH")
	setMeta(t, working, "- TASK_BRANCH:\n", "- TASK_BRANCH: review-flow\n")
	mustCmd(t, func() int { return moveCard(taskID, "review") }, "to review")
	review := filepath.Join(root, "review", taskID, "spec.md")
	mustCmd(t, func() int { return moveCard(taskID, "working") }, "review to working")
	mustCmd(t, func() int { return moveCard(taskID, "review") }, "back to review")
	mustFailCmd(t, func() int { return moveCard(taskID, "done") })
	complete(t, review)
	mustCmd(t, func() int { return moveCard(taskID, "done") }, "review to done")
}

func TestCheckDependenciesAndScope(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	ids := map[string]string{}
	for _, slug := range []string{"dependency-source", "dependency-internal", "dependency-external", "dependency-group-first", "dependency-group-second"} {
		id := mustNewCard(t, "chore", slug, "任务 "+slug, false)
		ids[slug] = id
		makeReady(t, filepath.Join(root, "backlog", id, "spec.md"))
		mustCmd(t, func() int { return moveCard(id, "todo") }, "todo", slug)
	}
	todo := func(slug string) string { return filepath.Join(root, "todo", ids[slug], "spec.md") }
	for slug, group := range map[string]string{
		"dependency-source":       "20260901-source-group",
		"dependency-internal":     "20260901-source-group",
		"dependency-external":     "20260901-external-group",
		"dependency-group-first":  "20260901-expanded-group",
		"dependency-group-second": "20260901-expanded-group",
	} {
		setMeta(t, todo(slug), "- TASK_GROUP:\n", "- TASK_GROUP: "+group+"\n")
	}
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
	out, _ := mustCmd(t, func() int { return checkBoardCmd(false) }, "check deps")
	testassert.Eq(t, out, "通过: 5 个任务\n")

	missingID := mustNewCard(t, "chore", "dependency-missing", "任务 dependency-missing", false)
	makeReady(t, filepath.Join(root, "backlog", missingID, "spec.md"))
	mustCmd(t, func() int { return moveCard(missingID, "todo") }, "todo missing")
	setMeta(t, filepath.Join(root, "todo", missingID, "spec.md"), "- TASK_GROUP:\n", "- TASK_GROUP: 20260901-validation-group\n")
	setMeta(t, filepath.Join(root, "todo", missingID, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: 20260901-does-not-exist-task\n```\n\n")
	mustFailCmd(t, func() int { return checkBoardCmd(false, missingID) }, "20260901-does-not-exist-task")

	testkit.WriteFile(t, filepath.Join(root, "backlog", "notes.md"), "随手记")
	mustFailCmd(t, func() int { return checkBoardCmd(false) }, "notes.md")
	out, errb := mustCmd(t, func() int { return checkBoardCmd(false, ids["dependency-internal"]) }, "targeted")
	testassert.False(t, out != "通过: 1 个任务\n" || errb != "", "targeted: out=%q err=%q", out, errb)

	testkit.WriteFile(t, filepath.Join(root, "done", "notes.md"), "旧笔记")
	testkit.WriteFile(t, filepath.Join(root, "archived", "notes.md"), "归档笔记")
	empty := t.TempDir()
	for _, state := range States {
		testassert.NoErr(t, os.Mkdir(filepath.Join(empty, state), 0o755))
	}
	t.Setenv(EnvBoardDir, empty)
	out, _ = mustCmd(t, func() int { return checkBoardCmd(false) }, "empty check")
	testassert.Eq(t, out, "通过: 0 个任务\n")
	testkit.WriteFile(t, filepath.Join(empty, "done", "notes.md"), "旧笔记")
	testkit.WriteFile(t, filepath.Join(empty, "archived", "notes.md"), "归档笔记")
	out, errb = mustCmd(t, func() int { return checkBoardCmd(false) }, "skip done/archived")
	testassert.False(t, out != "通过: 0 个任务\n" || errb != "", "skip done/archived: out=%q err=%q", out, errb)
	_, out, _ = mustFailCmd(t, func() int { return checkBoardCmd(true) })
	testassert.Contains(t, out, "已检查: 0 个有效, 2 个无效")
}

func TestInitLayoutAndArchive(t *testing.T) {
	resetLang(t)
	project := t.TempDir()
	t.Setenv(EnvBoardDir, "")
	rulesDir := filepath.Join(t.TempDir(), "rules")
	testkit.WriteFile(t, filepath.Join(rulesDir, "KANDER-KANBAN-RULES.md"), "# 全局文件看板规则\n")
	installPathsFn = func() (config.InstallPaths, error) {
		return config.InstallPaths{RulesDir: rulesDir}, nil
	}
	t.Cleanup(func() { installPathsFn = config.CurrentInstallPaths })

	out, _ := mustCmd(t, func() int { return initBoardCmd(project) }, "init")
	testassert.False(t, !strings.Contains(out, "已初始化:") || !strings.Contains(out, "规则:"), "init out %q", out)
	for _, state := range States {
		requireDir(t, filepath.Join(project, "kanban", state), "missing %s", state)
	}
	mustCmd(t, func() int { return initBoardCmd(project) }, "init idempotent")

	gitProj := testkit.InitGitRepo(t)
	countExclude := func() int {
		n := 0
		for line := range strings.SplitSeq(testkit.ReadFile(t, filepath.Join(gitProj, ".git", "info", "exclude")), "\n") {
			if line == "/kanban/" {
				n++
			}
		}
		return n
	}
	mustCmd(t, func() int { return initBoardCmd(gitProj) }, "git init board")
	testassert.Eq(t, countExclude(), 1, "exclude once")
	mustCmd(t, func() int { return initBoardCmd(gitProj) }, "git init board twice")
	testassert.Eq(t, countExclude(), 1, "exclude twice")

	root := tempBoard(t)
	taskID := mustNewCard(t, "research", "retired", "终止研究", false)
	task := filepath.Join(root, "backlog", taskID, "spec.md")
	mustFailCmd(t, func() int { return moveCard(taskID, "archived") })
	setMeta(t, task, "- RESULT:\n", "- RESULT: cancelled\n")
	mustCmd(t, func() int {
		return moveCardWith(taskID, "archived", MoveOptions{Reason: "cancelled by user", Decision: "test decision"})
	}, "archive")
	mustFailCmd(t, func() int {
		return moveCardWith(taskID, "trash", MoveOptions{Result: "trashed", Reason: "deleted by user", Decision: "test decision"})
	}, "最终态")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "archived", taskID, "spec.md"))))
}

func TestLegacyReviewAutocreateAndReject(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := mustNewCard(t, "chore", "legacy-board", "任务 legacy-board", false)
	makeReady(t, filepath.Join(root, "backlog", taskID, "spec.md"))
	mustCmd(t, func() int { return moveCard(taskID, "todo") }, "todo")
	testassert.NoErr(t, os.RemoveAll(filepath.Join(root, "review")))
	mustCmd(t, loadBoardCmd, "list recreate review")
	requireDir(t, filepath.Join(root, "review"), "review not recreated")
	testassert.NoErr(t, os.RemoveAll(filepath.Join(root, "review")))
	testassert.NoErr(t, os.RemoveAll(filepath.Join(root, "archived")))
	mustFailCmd(t, loadBoardCmd, "状态目录不存在")
	requireNotExist(t, filepath.Join(root, "review"), "must not create review when other states missing")

	root = tempBoard(t)
	id := mustNewCard(t, "chore", "occupied-review", "任务 occupied-review", false)
	makeReady(t, filepath.Join(root, "backlog", id, "spec.md"))
	testassert.NoErr(t, os.RemoveAll(filepath.Join(root, "review")))
	testkit.WriteFile(t, filepath.Join(root, "review"), "")
	mustFailCmd(t, loadBoardCmd, "状态路径不是目录")
}

func TestDuplicateCycleAndSymlinkTargets(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := mustNewCard(t, "chore", "duplicate", "重复检测", false)
	mustFailCmd(t, func() int { return moveCard(taskID, "working") })
	testkit.WriteFile(t, filepath.Join(root, "todo", taskID, "spec.md"), "# 重复\n")
	mustFailCmd(t, func() int { return checkBoardCmd(false) }, "重复任务 ID")

	root = tempBoard(t)
	first := mustNewCard(t, "chore", "dependency-cycle-first", "任务 dependency-cycle-first", false)
	second := mustNewCard(t, "chore", "dependency-cycle-second", "任务 dependency-cycle-second", false)
	for _, id := range []string{first, second} {
		makeReady(t, filepath.Join(root, "backlog", id, "spec.md"))
		mustCmd(t, func() int { return moveCard(id, "todo") }, "todo", id)
	}
	setMeta(t, filepath.Join(root, "todo", first, "spec.md"), "- TASK_GROUP:\n", "- TASK_GROUP: 20260901-cycle-first-group\n")
	setMeta(t, filepath.Join(root, "todo", second, "spec.md"), "- TASK_GROUP:\n", "- TASK_GROUP: 20260901-cycle-second-group\n")
	setMeta(t, filepath.Join(root, "todo", first, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+second+"\n```\n\n")
	setMeta(t, filepath.Join(root, "todo", second, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+first+"\n```\n\n")
	mustFailCmd(t, func() int { return checkBoardCmd(false, first) }, "依赖成环")

	if runtime.GOOS == "windows" {
		return
	}
	root = tempBoard(t)
	linkID := todayID("target-link")
	outside := filepath.Join(t.TempDir(), "outside-target.md")
	testkit.WriteFile(t, outside, "outside\n")
	testassert.NoErr(t, os.Symlink(outside, filepath.Join(root, "todo", linkID+".md")))
	mustFailCmd(t, func() int { return checkBoardCmd(false, linkID) }, "符号链接/重解析点")
	testassert.NoErr(t, os.Remove(filepath.Join(root, "todo", linkID+".md")))
	testassert.NoErr(t, os.Mkdir(filepath.Join(root, "todo", linkID), 0o755))
	mustFailCmd(t, func() int { return checkBoardCmd(false, linkID) }, "大任务缺少 spec.md")
}

func TestDoneMetadataKeepsWorking(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	taskID := mustNewCard(t, "chore", "bad-done-metadata", "任务 bad-done-metadata", false)
	makeReady(t, filepath.Join(root, "backlog", taskID, "spec.md"))
	mustCmd(t, func() int { return moveCard(taskID, "todo") }, "todo")
	mustCmd(t, func() int { return moveCard(taskID, "working") }, "working")
	p := filepath.Join(root, "working", taskID, "spec.md")
	complete(t, p)
	setMeta(t, p, "- FINISHED_AT:\n", "- FINISHED_AT:\n- FINISHED_AT:\n")
	mustFailCmd(t, func() int { return moveCard(taskID, "done") }, "缺少唯一元数据字段: FINISHED_AT")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(p)), "should remain in working")
}

func TestEnglishCheck(t *testing.T) {
	resetLang(t)
	tempBoard(t)
	t.Setenv(config.EnvLang, "en")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	out, _ := mustCmd(t, func() int { return checkBoardCmd(false) }, "en check")
	testassert.Eq(t, out, "ok: 0 tasks\n")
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
	testassert.NoErr(t, os.Symlink(t.TempDir(), filepath.Join(project, "kanban")))
	rules := filepath.Join(t.TempDir(), "KANDER-KANBAN-RULES.md")
	testkit.WriteFile(t, rules, "# 全局文件看板规则\n")
	installPathsFn = func() (config.InstallPaths, error) {
		return config.InstallPaths{RulesDir: filepath.Dir(rules)}, nil
	}
	t.Cleanup(func() { installPathsFn = config.CurrentInstallPaths })
	t.Setenv(EnvBoardDir, "")
	t.Chdir(nested)

	_, _, errb := mustFailCmd(t, loadBoardCmd, "不得是符号链接/重解析点")
	testassert.NotContains(t, errb, realBoard, "walked past symlink onto ancestor board: %s", errb)
}

func TestInitBoardRejectsSymlinkAncestor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink initialization coverage")
	}
	resetLang(t)
	realParent := t.TempDir()
	linked := filepath.Join(t.TempDir(), "linked")
	testassert.NoErr(t, os.Symlink(realParent, linked))
	t.Setenv(EnvBoardDir, filepath.Join(linked, "kanban"))
	rules := filepath.Join(t.TempDir(), "KANDER-KANBAN-RULES.md")
	testkit.WriteFile(t, rules, "# rules\n")
	installPathsFn = func() (config.InstallPaths, error) {
		return config.InstallPaths{RulesDir: filepath.Dir(rules)}, nil
	}
	t.Cleanup(func() { installPathsFn = config.CurrentInstallPaths })
	_, _, _, err := InitBoard("")
	testassert.Err(t, err, "symlink ancestor accepted")
	requireNotExist(t, filepath.Join(realParent, "kanban"), "initialization wrote through symlink ancestor")
}

func TestCacheRootAndEnsureCacheDir(t *testing.T) {
	root := t.TempDir()
	testassert.Eq(t, CacheRoot(root), filepath.Join(root, ".kander", "caches"))
	path, err := EnsureCacheDir(root, "triage", "alice-repo-7")
	testassert.NoErr(t, err, "EnsureCacheDir")
	testassert.Eq(t, path, filepath.Join(root, ".kander", "caches", "triage", "alice-repo-7"))
	info, err := os.Stat(path)
	testassert.False(t, err != nil || !info.IsDir(), "cache directory missing: %v", err)
	if runtime.GOOS != "windows" {
		testassert.Eq(t, info.Mode().Perm(), os.FileMode(0o700), "cache directory mode")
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
		located := requireBoardCode(tt, testassert.ErrOf(Locate(b, missing)), "board.task_does_not_exist", scanner.name)
		testassert.Eq(tt, located.Message, t("board.task_does_not_exist", missing), scanner.name)
		damagedPath := filepath.Join(root, "todo", damaged)
		located = requireBoardCode(tt, testassert.ErrOf(Locate(b, damaged)), "", scanner.name)
		testassert.Eq(tt, located.Message, t("board.large_task_is_missing_spec_md", damagedPath), scanner.name)
	}

	b, err := scanTargets(root, []string{missing})
	testassert.NoErr(tt, err)
	want := Problem{Path: root, Message: t("board.task_does_not_exist", missing)}
	testassert.True(tt, slices.ContainsFunc(b.Problems, func(p Problem) bool { return p.Path == want.Path && p.Message == want.Message }), "targeted scan problems = %#v", b.Problems)
	_, problems, err := collectBoardProblems(root, []string{missing}, false, false)
	testassert.False(tt, err != nil || len(problems) != 1 || problems[0].Message != want.Message, "check problems = %#v, %v", problems, err)
}

func TestMetadataFromReusesCompiledPatternWithoutChangingSemantics(t *testing.T) {
	text := "# Title\n\n- TYPE: Feature\n- SIZE: small\n- LANGUAGE: zh-CN\n- OWNER:\n- 类型: Bug\n"
	testassert.Eq(t, MetadataFrom(text, FieldType), "Feature", "first TYPE")
	testassert.Eq(t, MetadataFrom(text, FieldType), "Feature", "cached TYPE")
	testassert.Eq(t, MetadataFrom(text, FieldSize), "small", "SIZE")
	testassert.Eq(t, MetadataFrom(text, FieldLanguage), "zh-CN", "LANGUAGE")
	testassert.Eq(t, MetadataFrom(text, FieldOwner), "", "empty OWNER")
	testassert.Eq(t, MetadataFrom("# 旧\n\n- 类型: Chore\n- SIZE: large\n", FieldType), "", "unconverted Chinese TYPE")
	testassert.Eq(t, MetadataFrom("- TYPE: one\nstill-type\n- SIZE: small\n", FieldType), "one", "cross-line TYPE")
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
	testassert.Eq(t, calls.Load(), int64(workers*rounds), "delivered remarks")
}

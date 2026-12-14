package review

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func initIsolatedGitRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "xdg"))
	return testkit.InitGitRepo(t)
}

func writeRepoFile(t *testing.T, repo, rel string, content []byte) {
	t.Helper()
	full := filepath.Join(repo, filepath.FromSlash(rel))
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(full), 0o755))
	testassert.NoErr(t, os.WriteFile(full, content, 0o644))
}

func commitAll(t *testing.T, repo, message string) string {
	t.Helper()
	gitRepo(t, repo, "add", "-A")
	gitRepo(t, repo, "commit", "-q", "-m", message)
	return gitRepo(t, repo, "rev-parse", "HEAD")
}

// R1: Measure Markdown, linguist-generated (set, true, unset, false, other),
// rename (counted once using new path), binary (0 lines), and counted-only lines;
// changed_files matches git diff --name-only -M.
func TestMeasureDeliveryStatsClassificationAndCounts(t *testing.T) {
	repo := initIsolatedGitRepo(t)
	writeRepoFile(t, repo, "keep.go", []byte("package p\nvar a = 1\n"))
	writeRepoFile(t, repo, "old_name.go", []byte("package p\nfunc f() int {\n\treturn 1\n}\n"))
	writeRepoFile(t, repo, "docs.md", []byte("# Base\n"))
	base := commitAll(t, repo, "base")

	attrs := strings.Join([]string{
		"gen_set.go linguist-generated",
		"gen_true.go linguist-generated=true",
		"not_gen_unset.go -linguist-generated",
		"not_gen_false.go linguist-generated=false",
		"not_gen_other.go linguist-generated=custom",
		"gen_md.md linguist-generated",
	}, "\n") + "\n"
	writeRepoFile(t, repo, ".gitattributes", []byte(attrs))
	writeRepoFile(t, repo, "docs.md", []byte("# Base\nupdated\n"))
	writeRepoFile(t, repo, "notes.markdown", []byte("not excluded\n"))
	writeRepoFile(t, repo, "gen_md.md", []byte("markdown takes precedence\n"))
	writeRepoFile(t, repo, "gen_set.go", []byte("package p\n// 1\n// 2\n"))
	writeRepoFile(t, repo, "gen_true.go", []byte("package p\n// 1\n"))
	writeRepoFile(t, repo, "not_gen_unset.go", []byte("package p\nvar u = 1\n"))
	writeRepoFile(t, repo, "not_gen_false.go", []byte("package p\nvar f = 1\n"))
	writeRepoFile(t, repo, "not_gen_other.go", []byte("package p\nvar o = 1\n"))
	writeRepoFile(t, repo, "keep.go", []byte("package p\nvar a = 2\nvar b = 3\n"))
	writeRepoFile(t, repo, "bin.dat", []byte{0x00, 0x01, 0x02, 0xff, 0x00})
	gitRepo(t, repo, "mv", "old_name.go", "new_name.go")
	writeRepoFile(t, repo, "new_name.go", []byte("package p\nfunc f() int {\n\treturn 2\n}\n"))
	target := commitAll(t, repo, "target")

	stats, err := measureDeliveryStats(t.Context(), repo, base, target)
	testassert.NoErr(t, err)
	nameOnlyOut := gitRepo(t, repo, "diff", "--name-only", "-M", base, target)
	nameOnlyCount := uint64(len(strings.Split(strings.TrimSpace(nameOnlyOut), "\n")))

	// Changed files (12):
	// Markdown (2): docs.md, gen_md.md
	// Generated non-md (2): gen_set.go, gen_true.go
	// Counted (8): .gitattributes (+6/-0), notes.markdown (+1/-0),
	//   not_gen_unset.go (+2/-0), not_gen_false.go (+2/-0), not_gen_other.go (+2/-0),
	//   keep.go (+2/-1), bin.dat (+0/-0), new_name.go (+1/-1)
	// Total counted lines: added = 6+1+2+2+2+2+0+1 = 16, deleted = 0+0+0+0+0+1+0+1 = 2.
	want := board.ReviewDeliveryStats{
		Schema:         1,
		Base:           base,
		Target:         target,
		ChangedFiles:   nameOnlyCount,
		MarkdownFiles:  2,
		GeneratedFiles: 2,
		CountedFiles:   8,
		AddedLines:     16,
		DeletedLines:   2,
	}
	testassert.Eq(t, nameOnlyCount, 12, "unexpected name-only count %d:\n%s", nameOnlyCount, nameOnlyOut)
	testassert.Eq(t, stats, want, "stats")
}

// R2: Attributes follow target's .gitattributes even when worktree/HEAD and
// global attributes differ; every check-attr invocation carries GIT_ATTR_NOSYSTEM=1.
func TestMeasureDeliveryStatsAttributesFollowTargetOnly(t *testing.T) {
	repo := initIsolatedGitRepo(t)
	globalAttrs := filepath.Join(t.TempDir(), "global-attributes")
	testkit.WriteFile(t, globalAttrs, "normal.go linguist-generated\n")
	xdgDir := filepath.Join(t.TempDir(), "xdg-config")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(xdgDir, "git"), 0o755))
	testkit.WriteFile(t, filepath.Join(xdgDir, "git", "attributes"), "normal.go linguist-generated\n")
	t.Setenv("XDG_CONFIG_HOME", xdgDir)
	gitRepo(t, repo, "config", "core.attributesFile", globalAttrs)

	writeRepoFile(t, repo, ".gitattributes", []byte("normal.go linguist-generated\n"))
	writeRepoFile(t, repo, "normal.go", []byte("package p\n"))
	base := commitAll(t, repo, "base")

	writeRepoFile(t, repo, ".gitattributes", []byte("target_gen.go linguist-generated\n"))
	writeRepoFile(t, repo, "normal.go", []byte("package p\nvar x = 1\n"))
	writeRepoFile(t, repo, "target_gen.go", []byte("package p\nvar g = 1\n"))
	target := commitAll(t, repo, "target")

	// Move HEAD back to base and also dirty worktree .gitattributes to disagree with target.
	gitRepo(t, repo, "checkout", "-q", base)
	writeRepoFile(t, repo, ".gitattributes", []byte("normal.go linguist-generated\ntarget_gen.go -linguist-generated\n"))

	var checkAttrCalls int
	oldExec := runDeliveryStatsGit
	t.Cleanup(func() { runDeliveryStatsGit = oldExec })
	runDeliveryStatsGit = func(ctx context.Context, cwd string, env []string, stdin []byte, args ...string) ([]byte, []byte, int, error) {
		if slices.Contains(args, "check-attr") {
			checkAttrCalls++
			testassert.CheckTrue(t, slices.Contains(env, "GIT_ATTR_NOSYSTEM=1"), "check-attr call missing GIT_ATTR_NOSYSTEM=1 in env")
		}
		return oldExec(ctx, cwd, env, stdin, args...)
	}

	stats, err := measureDeliveryStats(t.Context(), repo, base, target)
	testassert.NoErr(t, err)
	testassert.NotEq(t, checkAttrCalls, 0, "expected at least one check-attr call")
	testassert.
		// Changed: .gitattributes (counted), normal.go (counted), target_gen.go (generated).
		False(t, stats.ChangedFiles != 3 || stats.GeneratedFiles != 1 || stats.CountedFiles != 2, "stats = %+v, want changed=3 generated=1 counted=2", stats)
}

// R3: Fallback on exit 129 matches --source, cleans up its temp directory, and
// leaves repository index, worktree, HEAD, and refs untouched.
func TestMeasureDeliveryStatsCheckAttrFallbackMatchesSource(t *testing.T) {
	repo := initIsolatedGitRepo(t)
	writeRepoFile(t, repo, "a.go", []byte("package p\n"))
	base := commitAll(t, repo, "base")

	writeRepoFile(t, repo, ".gitattributes", []byte("gen.go linguist-generated\n"))
	writeRepoFile(t, repo, "gen.go", []byte("package p\n// gen\n"))
	writeRepoFile(t, repo, "a.go", []byte("package p\nvar a = 1\n"))
	target := commitAll(t, repo, "target")

	// Also add an unstaged change in the worktree to prove the fallback does not disturb it.
	writeRepoFile(t, repo, "a.go", []byte("package p\nvar a = 2 // dirty\n"))

	want, err := measureDeliveryStats(t.Context(), repo, base, target)
	testassert.NoErr(t, err)

	statusBefore := gitRepo(t, repo, "status", "--porcelain")
	headBefore := gitRepo(t, repo, "rev-parse", "HEAD")
	refsBefore := gitRepo(t, repo, "for-each-ref")
	indexPath := filepath.Join(repo, ".git", "index")
	indexBefore := []byte(testkit.ReadFile(t, indexPath))

	var fallbackIndexDir string
	fallbackUsed := false
	oldExec := runDeliveryStatsGit
	t.Cleanup(func() { runDeliveryStatsGit = oldExec })
	runDeliveryStatsGit = func(ctx context.Context, cwd string, env []string, stdin []byte, args ...string) ([]byte, []byte, int, error) {
		for _, a := range args {
			if strings.HasPrefix(a, "--source=") {
				return nil, []byte("error: unknown option `source'\n"), 129, nil
			}
		}
		for _, kv := range env {
			if val, ok := strings.CutPrefix(kv, "GIT_INDEX_FILE="); ok {
				fallbackIndexDir = filepath.Dir(val)
				fallbackUsed = true
			}
		}
		testassert.CheckFalse(t, slices.Contains(args, "check-attr") && !slices.Contains(env, "GIT_ATTR_NOSYSTEM=1"), "fallback check-attr missing GIT_ATTR_NOSYSTEM=1")
		return oldExec(ctx, cwd, env, stdin, args...)
	}

	got, err := measureDeliveryStats(t.Context(), repo, base, target)
	testassert.NoErr(t, err)
	testassert.True(t, fallbackUsed, "expected fallback path to run")
	testassert.Eq(t, got, want, "fallback stats")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(fallbackIndexDir))), "fallback temp dir %s not removed", fallbackIndexDir)
	testassert.Eq(t, gitRepo(t, repo, "status", "--porcelain"), statusBefore, "worktree status changed")
	testassert.Eq(t, gitRepo(t, repo, "rev-parse", "HEAD"), headBefore, "HEAD changed")
	testassert.Eq(t, gitRepo(t, repo, "for-each-ref"), refsBefore, "refs changed")
	indexAfter := []byte(testkit.ReadFile(t, indexPath))
	testassert.True(t, bytes.Equal(indexBefore, indexAfter), "repository index file changed during fallback")
}

// R5a: Unit-level failure modes of measureDeliveryStats.
func TestMeasureDeliveryStatsFailureModes(t *testing.T) {
	repo := initIsolatedGitRepo(t)
	writeRepoFile(t, repo, "a.go", []byte("package p\n"))
	base := commitAll(t, repo, "base")
	writeRepoFile(t, repo, "a.go", []byte("package p\nvar a = 1\n"))
	target := commitAll(t, repo, "target")
	missing := strings.Repeat("f", 40)

	t.Run("non-sha base or target", func(t *testing.T) {
		_, err := measureDeliveryStats(t.Context(), repo, "HEAD~1", target)
		testassert.False(t, err == nil || err.Error() == "", "expected error for non-SHA base, got %v", err)
		if _, err := measureDeliveryStats(t.Context(), repo, base, "N/A"); err == nil || err.Error() == "" {
			t.Fatalf("expected error for non-SHA target, got %v", err)
		}
	})

	t.Run("missing object", func(t *testing.T) {
		_, err := measureDeliveryStats(t.Context(), repo, missing, target)
		testassert.False(t, err == nil || err.Error() == "", "expected error for missing base object, got %v", err)
	})

	t.Run("git non-zero exit", func(t *testing.T) {
		oldExec := runDeliveryStatsGit
		t.Cleanup(func() { runDeliveryStatsGit = oldExec })
		runDeliveryStatsGit = func(context.Context, string, []string, []byte, ...string) ([]byte, []byte, int, error) {
			return nil, []byte("fatal: simulated diff failure\n"), 128, nil
		}
		testassert.ErrContains(t, testassert.ErrOf(measureDeliveryStats(t.Context(), repo, base, target)), "simulated diff failure")
	})

	t.Run("unparseable diff output", func(t *testing.T) {
		oldExec := runDeliveryStatsGit
		t.Cleanup(func() { runDeliveryStatsGit = oldExec })
		runDeliveryStatsGit = func(context.Context, string, []string, []byte, ...string) ([]byte, []byte, int, error) {
			return []byte("not-valid-numstat\x00"), nil, 0, nil
		}
		_, err := measureDeliveryStats(t.Context(), repo, base, target)
		testassert.False(t, err == nil || err.Error() == "", "expected parse error, got %v", err)
	})

	t.Run("unparseable check-attr output", func(t *testing.T) {
		oldExec := runDeliveryStatsGit
		t.Cleanup(func() { runDeliveryStatsGit = oldExec })
		runDeliveryStatsGit = func(ctx context.Context, cwd string, env []string, stdin []byte, args ...string) ([]byte, []byte, int, error) {
			if slices.Contains(args, "check-attr") {
				return []byte("wrong\x00"), nil, 0, nil
			}
			return oldExec(ctx, cwd, env, stdin, args...)
		}
		_, err := measureDeliveryStats(t.Context(), repo, base, target)
		testassert.False(t, err == nil || err.Error() == "", "expected check-attr parse error, got %v", err)
	})

	t.Run("output limit exceeded", func(t *testing.T) {
		oldLimit := deliveryStatsStdoutLimit
		t.Cleanup(func() { deliveryStatsStdoutLimit = oldLimit })
		deliveryStatsStdoutLimit = 8
		testassert.ErrIs(t, testassert.ErrOf(measureDeliveryStats(t.Context(), repo, base, target)), errDeliveryStatsOutputLimit, "expected output limit error from real limitedBuffer,")
	})

	t.Run("timeout", func(t *testing.T) {
		oldExec := runDeliveryStatsGit
		oldBudget := deliveryStatsBudget
		t.Cleanup(func() {
			runDeliveryStatsGit = oldExec
			deliveryStatsBudget = oldBudget
		})
		deliveryStatsBudget = 20 * time.Millisecond
		runDeliveryStatsGit = func(ctx context.Context, _ string, _ []string, _ []byte, _ ...string) ([]byte, []byte, int, error) {
			<-ctx.Done()
			return nil, nil, 0, errDeliveryStatsTimeout
		}
		ctx, cancel := context.WithTimeout(t.Context(), deliveryStatsBudget)
		defer cancel()
		testassert.ErrIs(t, testassert.ErrOf(measureDeliveryStats(ctx, repo, base, target)), errDeliveryStatsTimeout, "expected timeout error,")
	})
}

func setupLocalDeliveryStatsBoard(t *testing.T) (repo, root, cardID, base, c1, c2 string) {
	t.Helper()
	repo = initIsolatedGitRepo(t)
	setupLang(t, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(repo)
	root = filepath.Join(t.TempDir(), "kanban")
	t.Setenv("KANBAN_DIR", root)
	for _, state := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(root, state), 0o755))
	}
	cardID = "20261208-dstats-local-task"
	cardDir := filepath.Join(root, "working", cardID)
	testassert.NoErr(t, os.MkdirAll(cardDir, 0o755))
	spec := "# Delivery stats local test\n\n- TYPE: Feature\n- SIZE: small\n- LANGUAGE: en\n- STARTED_AT: 2026-12-08 10:00\n\n## GOAL\n\nTest\n\n## ACCEPTANCE_CRITERIA\n\n- [ ] ok\n"
	testkit.WriteFile(t, filepath.Join(cardDir, "spec.md"), spec)
	writeRepoFile(t, repo, "a.go", []byte("package p\n"))
	base = commitAll(t, repo, "base")
	writeRepoFile(t, repo, "a.go", []byte("package p\nvar a = 1\n"))
	writeRepoFile(t, repo, "readme.md", []byte("# hi\n"))
	c1 = commitAll(t, repo, "c1")
	writeRepoFile(t, repo, "b.go", []byte("package p\nvar b = 2\n"))
	c2 = commitAll(t, repo, "c2")
	return repo, root, cardID, base, c1, c2
}

// R4 & R7: Multi-batch plan and extend-plan measure cumulative ranges from the
// first batch base, replacing any delivery_stats present in the input file.
func TestLocalPlanAndExtendCumulativeAndInputReplaced(t *testing.T) {
	repo, root, cardID, base, c1, c2 := setupLocalDeliveryStatsBoard(t)
	reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}
	fake := board.ReviewDeliveryStats{Schema: 1, Base: base, Target: c1, ChangedFiles: 999, CountedFiles: 999}
	planFile := filepath.Join(t.TempDir(), "plan.json")
	// Include malformed delivery_stats (negative counted_files) in the input file
	// to prove CLI parsing strips it before strict decoding and replaces it with
	// the measured value.
	rawPlan := map[string]any{
		"schema": 1, "plan_id": "plan-cum", "author": "codex", "basis": "test", "cwd": repo, "report_language": "en",
		"task_ids": []string{cardID},
		"batches": []map[string]any{
			{
				"batch_id": "b1", "task_ids": []string{cardID}, "base": base, "target_commit": c1, "requirements": reqs,
				"delivery_stats": map[string]any{"schema": 1, "base": base, "target": c1, "counted_files": -1},
			},
			{
				"batch_id": "b2", "previous_batch_id": "b1", "task_ids": []string{cardID}, "base": c1, "target_commit": c2, "requirements": reqs,
				"delivery_stats": fake,
			},
		},
	}
	data := testkit.MarshalJSON(t, rawPlan)
	testassert.NoErr(t, os.WriteFile(planFile, data, 0o644))
	code, out, errText := captureRun(t, []string{"plan", repo, planFile})
	testassert.Eq(t, code, 0, "review plan failed (%d): stdout=%s stderr=%s", code, out, errText)
	b1, err := board.ReadReviewBatch(root, "b1")
	testassert.False(t, err != nil || b1.DeliveryStats == nil, "b1 = %+v err = %v", b1.DeliveryStats, err)
	testassert.
		// b1: base..c1 has a.go (counted) and readme.md (markdown) -> changed=2, md=1, counted=1 (replaced fake 999).
		False(t, b1.DeliveryStats.Base != base || b1.DeliveryStats.Target != c1 || b1.DeliveryStats.ChangedFiles != 2 || b1.DeliveryStats.MarkdownFiles != 1 || b1.DeliveryStats.CountedFiles != 1, "b1 stats = %+v", b1.DeliveryStats)
	b2, err := board.ReadReviewBatch(root, "b2")
	testassert.False(t, err != nil || b2.DeliveryStats == nil, "b2 = %+v err = %v", b2.DeliveryStats, err)
	testassert.
		// b2: cumulative base..c2 has a.go, b.go (counted=2), readme.md (md=1) -> changed=3.
		False(t, b2.DeliveryStats.Base != base || b2.DeliveryStats.Target != c2 || b2.DeliveryStats.ChangedFiles != 3 || b2.DeliveryStats.MarkdownFiles != 1 || b2.DeliveryStats.CountedFiles != 2, "b2 stats = %+v", b2.DeliveryStats)

	// Close b1 and b2, then extend with b3 on c3; verify base is still b1.Base.
	for _, tc := range []struct{ bid, sha string }{{"b1", c1}, {"b2", c2}} {
		gitRepo(t, repo, "checkout", "-q", tc.sha)
		view, err := board.ReadReviewBatchView(root, tc.bid)
		testassert.NoErr(t, err)
		closeFile := filepath.Join(t.TempDir(), "close-"+tc.bid+".json")
		closeReq := board.ReviewCloseRequest{
			BatchID: tc.bid, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "codex",
			Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{}, Opinions: []board.ReviewOpinion{},
		}
		cd, _ := json.Marshal(closeReq)
		testassert.NoErr(t, os.WriteFile(closeFile, cd, 0o644))
		code, out, errText = captureRun(t, []string{"close", repo, closeFile})
		testassert.Eq(t, code, 0, "close %s failed (%d): stdout=%s stderr=%s", tc.bid, code, out, errText)
	}

	writeRepoFile(t, repo, "c.go", []byte("package p\nvar c = 3\n"))
	c3 := commitAll(t, repo, "c3")
	extFile := filepath.Join(t.TempDir(), "extend.json")
	rawExt := map[string]any{
		"plan_id": "plan-cum", "expected_revision": 1, "author": "codex", "basis": "extend",
		"batch": map[string]any{
			"batch_id": "b3", "previous_batch_id": "b2", "task_ids": []string{cardID},
			"base": c2, "target_commit": c3, "requirements": reqs,
			"delivery_stats": map[string]any{"schema": 1, "counted_files": -1},
		},
	}
	ed, _ := json.Marshal(rawExt)
	testassert.NoErr(t, os.WriteFile(extFile, ed, 0o644))
	code, out, errText = captureRun(t, []string{"extend-plan", repo, extFile})
	testassert.Eq(t, code, 0, "extend-plan failed (%d): stdout=%s stderr=%s", code, out, errText)
	b3, err := board.ReadReviewBatch(root, "b3")
	testassert.False(t, err != nil || b3.DeliveryStats == nil, "b3 = %+v err = %v", b3.DeliveryStats, err)
	testassert.
		// b3: cumulative base..c3 has a.go, b.go, c.go (counted=3), readme.md (md=1) -> changed=4.
		False(t, b3.DeliveryStats.Base != base || b3.DeliveryStats.Target != c3 || b3.DeliveryStats.ChangedFiles != 4 || b3.DeliveryStats.CountedFiles != 3, "b3 stats = %+v", b3.DeliveryStats)
}

// R5b: Injected Git failure on plan and extend-plan still creates/extends the
// plan, leaves delivery_stats nil, and emits one review_delivery_stats notice
// per failed batch with batch ID and reason.
func TestLocalPlanAndExtendFailureEmitsNoticesAndSucceeds(t *testing.T) {
	repo, root, cardID, base, c1, c2 := setupLocalDeliveryStatsBoard(t)
	reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}

	oldExec := runDeliveryStatsGit
	t.Cleanup(func() { runDeliveryStatsGit = oldExec })
	runDeliveryStatsGit = func(context.Context, string, []string, []byte, ...string) ([]byte, []byte, int, error) {
		return nil, []byte("fatal: injected boom\n"), 128, nil
	}

	planFile := filepath.Join(t.TempDir(), "plan.json")
	planPayload := board.ReviewPlan{
		Schema: 1, PlanID: "plan-fail", Author: "codex", Basis: "test", CWD: repo, ReportLanguage: "en",
		TaskIDs: []string{cardID},
		Batches: []board.ReviewPlanBatch{
			{BatchID: "bf1", TaskIDs: []string{cardID}, Base: base, TargetCommit: c1, Requirements: reqs},
			{BatchID: "bf2", PreviousBatchID: "bf1", TaskIDs: []string{cardID}, Base: c1, TargetCommit: c2, Requirements: reqs},
		},
	}
	data, _ := json.Marshal(planPayload)
	testassert.NoErr(t, os.WriteFile(planFile, data, 0o644))
	code, out, errText := captureRun(t, []string{"--json", "plan", repo, planFile})
	testassert.Eq(t, code, 0, "review plan failed (%d): stdout=%s stderr=%s", code, out, errText)
	resp := testkit.UnmarshalJSON[struct {
		PlanID  string `json:"plan_id"`
		Notices []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"notices"`
	}](t, []byte(out))
	testassert.Eq(t, resp.PlanID, "plan-fail", "plan_id")
	testassert.Eq(t, len(resp.Notices), 2, "expected 2 notices,")
	for i, bid := range []string{"bf1", "bf2"} {
		if resp.Notices[i].Code != deliveryStatsNoticeCode || !strings.Contains(resp.Notices[i].Message, bid) || !strings.Contains(resp.Notices[i].Message, "injected boom") {
			t.Fatalf("notice[%d] = %+v, want code %s mentioning %s and reason", i, resp.Notices[i], deliveryStatsNoticeCode, bid)
		}
		b, err := board.ReadReviewBatch(root, bid)
		testassert.False(t, err != nil || b.DeliveryStats != nil, "batch %s delivery_stats = %+v err = %v", bid, b.DeliveryStats, err)
	}

	// Close bf1 and bf2, then test extend-plan failure emits one notice and succeeds.
	for _, tc := range []struct{ bid, sha string }{{"bf1", c1}, {"bf2", c2}} {
		gitRepo(t, repo, "checkout", "-q", tc.sha)
		view, err := board.ReadReviewBatchView(root, tc.bid)
		testassert.NoErr(t, err)
		closeFile := filepath.Join(t.TempDir(), "close-"+tc.bid+".json")
		closeReq := board.ReviewCloseRequest{
			BatchID: tc.bid, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "codex",
			Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{}, Opinions: []board.ReviewOpinion{},
		}
		cd, _ := json.Marshal(closeReq)
		testassert.NoErr(t, os.WriteFile(closeFile, cd, 0o644))
		code, out, errText = captureRun(t, []string{"close", repo, closeFile})
		testassert.Eq(t, code, 0, "close %s failed (%d): stdout=%s stderr=%s", tc.bid, code, out, errText)
	}
	writeRepoFile(t, repo, "c.go", []byte("package p\nvar c = 3\n"))
	c3 := commitAll(t, repo, "c3")
	extFile := filepath.Join(t.TempDir(), "extend-fail.json")
	extPayload := board.ReviewPlanExtension{
		PlanID: "plan-fail", ExpectedRevision: 1, Author: "codex", Basis: "extend fail",
		Batch: &board.ReviewPlanBatch{
			BatchID: "bf3", PreviousBatchID: "bf2", TaskIDs: []string{cardID},
			Base: c2, TargetCommit: c3, Requirements: reqs,
		},
	}
	ed, _ := json.Marshal(extPayload)
	testassert.NoErr(t, os.WriteFile(extFile, ed, 0o644))
	code, out, errText = captureRun(t, []string{"--json", "extend-plan", repo, extFile})
	testassert.Eq(t, code, 0, "extend-plan fail (%d): stdout=%s stderr=%s", code, out, errText)
	resp = struct {
		PlanID  string `json:"plan_id"`
		Notices []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"notices"`
	}{}
	testassert.NoErr(t, json.Unmarshal([]byte(out), &resp), "unmarshal extend stdout %q", out)
	testassert.False(t, resp.PlanID != "plan-fail" || len(resp.Notices) != 1 || resp.Notices[0].Code != deliveryStatsNoticeCode || !strings.Contains(resp.Notices[0].Message, "bf3") || !strings.Contains(resp.Notices[0].Message, "injected boom"), "unexpected extend-plan response: %+v", resp)
	bf3, err := board.ReadReviewBatch(root, "bf3")
	testassert.False(t, err != nil || bf3.DeliveryStats != nil, "bf3 delivery_stats = %+v err = %v", bf3.DeliveryStats, err)
}

// R6: Non-Git batches and extend-plan without batch never invoke the Git runner
// and emit no notices.
func TestLocalNonGitAndBatchlessExtendSkipMeasurement(t *testing.T) {
	repo, _, cardID, _, _, _ := setupLocalDeliveryStatsBoard(t)
	naReqs := map[string]string{"PMQA": "N/A: docs only", "Security": "N/A: docs only"}

	calls := 0
	oldExec := runDeliveryStatsGit
	t.Cleanup(func() { runDeliveryStatsGit = oldExec })
	runDeliveryStatsGit = func(ctx context.Context, cwd string, env []string, stdin []byte, args ...string) ([]byte, []byte, int, error) {
		calls++
		return oldExec(ctx, cwd, env, stdin, args...)
	}

	planFile := filepath.Join(t.TempDir(), "plan-na.json")
	planPayload := board.ReviewPlan{
		Schema: 1, PlanID: "plan-na", Author: "codex", Basis: "test", CWD: repo, ReportLanguage: "en",
		TaskIDs: []string{cardID},
		Batches: []board.ReviewPlanBatch{
			{BatchID: "b-na", TaskIDs: []string{cardID}, Base: "N/A", TargetCommit: "N/A", Requirements: naReqs},
		},
	}
	data, _ := json.Marshal(planPayload)
	testassert.NoErr(t, os.WriteFile(planFile, data, 0o644))
	code, out, errText := captureRun(t, []string{"--json", "plan", repo, planFile})
	testassert.Eq(t, code, 0, "plan N/A failed (%d): stdout=%s stderr=%s", code, out, errText)
	testassert.False(t, calls != 0 || strings.Contains(out, deliveryStatsNoticeCode) || strings.Contains(errText, deliveryStatsNoticeCode), "N/A plan called git %d times; out=%s err=%s", calls, out, errText)

	// Seal without batch must also skip measurement and emit no notice.
	extFile := filepath.Join(t.TempDir(), "seal.json")
	extPayload := board.ReviewPlanExtension{
		PlanID: "plan-na", ExpectedRevision: 1, Author: "codex", Basis: "seal", Seal: true,
	}
	ed, _ := json.Marshal(extPayload)
	testassert.NoErr(t, os.WriteFile(extFile, ed, 0o644))
	code, out, errText = captureRun(t, []string{"--json", "extend-plan", repo, extFile})
	testassert.Eq(t, code, 0, "extend-plan seal failed (%d): stdout=%s stderr=%s", code, out, errText)
	testassert.False(t, calls != 0 || strings.Contains(out, deliveryStatsNoticeCode) || strings.Contains(errText, deliveryStatsNoticeCode), "batchless extend-plan called git %d times; out=%s err=%s", calls, out, errText)

	// Duplicate keys in the input JSON (e.g. repeated "seal") must still be rejected.
	dupFile := filepath.Join(t.TempDir(), "dup-seal.json")
	dupJSON := `{"plan_id":"plan-na","expected_revision":2,"author":"codex","basis":"dup","seal":true,"seal":false}`
	testkit.WriteFile(t, dupFile, dupJSON)
	code, _, errText = captureRun(t, []string{"extend-plan", repo, dupFile})
	testassert.False(t, code == 0 || !strings.Contains(errText, "duplicate"), "expected duplicate-key rejection on extend-plan, got code=%d stderr=%s", code, errText)
}

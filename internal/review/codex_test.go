//go:build unix

package review

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestCodexReviewRejections(t *testing.T) {
	for _, tc := range []struct {
		name     string
		run      func(t *testing.T, h *reviewHarness) (int, string, string)
		wantCode int
		wantErr  []string
		noLaunch bool
	}{
		{name: "missing_args", run: func(t *testing.T, _ *reviewHarness) (int, string, string) { return captureRun(t, nil) }, wantCode: 2, wantErr: []string{"kander review [agent]"}},
		{name: "unsupported_agent", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			return captureRun(t, []string{"other", h.repo, h.base, h.head, "PMQA", "目标"})
		}, wantCode: 2, wantErr: []string{"unsupported reviewer agent"}},
		{name: "unsupported_role", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			return h.review("codex", "Architect", "目标")
		}, wantCode: 2, wantErr: []string{"unsupported role"}},
		{name: "relative_cwd", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			return captureRun(t, []string{"codex", "repo", h.base, h.head, "PMQA", "目标"})
		}, wantCode: 2, wantErr: []string{"CWD must be an absolute path"}},
		{name: "outside_git", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			outside := filepath.Join(h.root, "plain")
			testassert.NoErr(t, os.Mkdir(outside, 0o755))
			return captureRun(t, []string{"codex", outside, h.base, h.head, "PMQA", "目标"})
		}, wantCode: 2, wantErr: []string{"not inside a Git worktree"}},
		{name: "empty_goal", run: func(t *testing.T, h *reviewHarness) (int, string, string) { return h.review("codex", "PMQA", "") }, wantCode: 2, wantErr: []string{"task goal must not be empty"}},
		{name: "unreadable_spec", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			return h.review("codex", "PMQA", filepath.Join(h.root, "missing.md"))
		}, wantCode: 2, wantErr: []string{"spec path is not a readable file"}},
		{name: "abbreviated_sha", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			return captureRun(t, []string{"codex", h.repo, h.base[:8], h.head, "PMQA", "目标"})
		}, wantCode: 2, wantErr: []string{"must be a full commit SHA"}},
		{name: "base_not_ancestor", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			gitRepo(t, h.repo, "checkout", "-q", "-b", "side", h.base)
			sibling := commitFile(t, h.repo, "c.txt", "side\n", "旁支")
			gitRepo(t, h.repo, "checkout", "-q", "main")
			return captureRun(t, []string{"codex", h.repo, sibling, h.head, "PMQA", "目标"})
		}, wantCode: 2, wantErr: []string{"not an ancestor"}},
		{name: "head_mismatch", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			return captureRun(t, []string{"codex", h.repo, h.base, h.base, "PMQA", "目标"})
		}, wantCode: 2, wantErr: []string{"HEAD does not match commit"}},
		{name: "untracked_blocks", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			testkit.WriteFile(t, filepath.Join(h.repo, "scratch.txt"), "未提交\n")
			return h.defaultReview()
		}, wantCode: 2, wantErr: []string{"uncommitted or untracked changes"}},
		{name: "git_status_failure", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			t.Setenv("GIT_INDEX_FILE", h.fake)
			return h.defaultReview()
		}, wantCode: 2, wantErr: []string{"failed to inspect worktree status"}, noLaunch: true},
		{name: "missing_binary_127", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			t.Setenv("CODEX_REVIEW_BIN", filepath.Join(h.root, "absent"))
			return h.defaultReview()
		}, wantCode: 127, wantErr: []string{"Codex CLI is unavailable"}},
		{name: "codex_failure_propagated", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			t.Setenv("FAKE_CODEX_FAIL", "1")
			return h.defaultReview()
		}, wantCode: 3, wantErr: []string{"fake codex failure"}},
		{name: "worktree_tampering", run: func(t *testing.T, h *reviewHarness) (int, string, string) {
			t.Setenv("FAKE_CODEX_TAMPER", filepath.Join(h.repo, "injected.txt"))
			return h.defaultReview()
		}, wantCode: 2, wantErr: []string{"modified the target worktree"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCodexHarness(t)
			code, _, err := tc.run(t, h)
			testassert.Eq(t, code, tc.wantCode, "code=%d err=%q", code, err)
			for _, sub := range tc.wantErr {
				testassert.Contains(t, err, sub)
			}
			if tc.noLaunch {
				testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(h.argvLog))), "gate must not launch reviewer")
			}
		})
	}
}

func TestWorktreeInsideCodexHomeRejected(t *testing.T) {
	h := newCodexHarness(t)
	t.Setenv("CODEX_HOME", h.root)
	code, _, err := h.defaultReview()
	testassert.False(t, code != 2 || !strings.Contains(err, h.repo) || !strings.Contains(err, h.root) || !strings.Contains(err, "CODEX_HOME") || !strings.Contains(err, "neither is inside the worktree nor contains it"), "code=%d err=%q", code, err)
}

func TestWindowsStyleAbsoluteIsTaskGoalOnPOSIX(t *testing.T) {
	testkit.SkipOnWindows(t, "windows-style path is absolute on windows")
	h := newCodexHarness(t)
	goal := `C:\release`
	code, _, err := h.review("codex", "PMQA", goal)
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	prompt, _ := os.ReadFile(h.stdinLog)
	testassert.Contains(t, string(prompt), "Authoritative task goal: "+goal, "prompt")
}

func TestCleanReviewReturnsReport(t *testing.T) {
	h := newCodexHarness(t)
	t.Setenv("FAKE_CODEX_REPORT", "QA-1 没有发现问题")
	code, out, err := h.defaultReview()
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	testassert.Contains(t, out, "QA-1 没有发现问题", "out")
}

func TestCodexIsolationFlags(t *testing.T) {
	h := newCodexHarness(t)
	code, _, err := h.defaultReview()
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	argv := strings.Split(strings.TrimRight(readFile(t, h.argvLog), "\n"), "\n")
	testassert.Eq(t, argv[0], "exec", "argv0")
	assertArg(t, argv, "--sandbox", "read-only")
	testassert.True(t, contains(argv, "--ephemeral"), "missing --ephemeral")
	assertArg(t, argv, "--cd", h.repoReal)
	testassert.True(t, contains(argv, "--model"), "missing --model")
}

func TestModelConfigAndEnvOverride(t *testing.T) {
	h := newCodexHarness(t)
	payload, _ := json.Marshal(map[string]any{
		"schema_version": 1, "welcome_complete": true, "kanban_agent": "codex", "launcher": "tmux",
		"reviewers": map[string]string{"PM": "codex", "CSA": "codex", "Hacker": "codex", "QA": "codex"},
		"models":    map[string]any{"review": map[string]any{"codex": map[string]string{"model": "config-model", "effort": "medium"}}},
	})
	testassert.NoErr(t, os.WriteFile(os.Getenv("KANDER_CONFIG"), payload, 0o600))
	code, _, err := h.defaultReview()
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	argv := strings.Split(strings.TrimRight(readFile(t, h.argvLog), "\n"), "\n")
	assertArg(t, argv, "--model", "config-model")
	testassert.True(t, contains(argv, `model_reasoning_effort="medium"`), "argv=%v", argv)
	t.Setenv("CODEX_REVIEW_MODEL", "env-model")
	code, _, err = h.defaultReview()
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	argv = strings.Split(strings.TrimRight(readFile(t, h.argvLog), "\n"), "\n")
	assertArg(t, argv, "--model", "env-model")
}

func TestMalformedModelConfigFails(t *testing.T) {
	h := newCodexHarness(t)
	testassert.NoErr(t, os.WriteFile(os.Getenv("KANDER_CONFIG"), []byte("{invalid"), 0o600))
	code, _, err := h.defaultReview()
	testassert.NotEq(t, code, 0, "invalid config must fail review")
	testassert.Contains(t, err, "failed to read config", "code=%d err=%s", code, err)
}

func TestEmptyConfigModelOmitsFlag(t *testing.T) {
	h := newCodexHarness(t)
	payload, _ := json.Marshal(map[string]any{
		"schema_version": 1, "welcome_complete": true, "kanban_agent": "codex", "launcher": "tmux",
		"reviewers": map[string]string{"PM": "codex", "CSA": "codex", "Hacker": "codex", "QA": "codex"},
		"models":    map[string]any{"review": map[string]any{"codex": map[string]string{"model": ""}}},
	})
	testassert.NoErr(t, os.WriteFile(os.Getenv("KANDER_CONFIG"), payload, 0o600))
	code, _, err := h.defaultReview()
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	argv := strings.Split(strings.TrimRight(readFile(t, h.argvLog), "\n"), "\n")
	testassert.False(t, contains(argv, "--model"), "unexpected --model: %v", argv)
	testassert.True(t, contains(argv, `model_reasoning_effort="high"`), "argv=%v", argv)
}

func TestPromptCarriesRoleAndQARules(t *testing.T) {
	h := newCodexHarness(t)
	code, _, err := h.defaultReview()
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	prompt := readFile(t, h.stdinLog)
	normalized := strings.Join(strings.Fields(prompt), " ")
	for _, needle := range []string{
		"You are the PMQA review agent",
		"Authoritative task goal: 确认改动正确",
		h.base + ".." + h.head,
		"Tag each such item with [mechanical]",
		"Do not modify files",
		"existing module responsibilities, dependency directions",
		"Do not enumerate contrived combinations, extreme edge cases",
	} {
		testassert.False(t, !strings.Contains(normalized, needle) && !strings.Contains(prompt, needle), "missing %q", needle)
	}
}

func TestSpecFileAuthoritative(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := newCodexHarness(t)
	spec := filepath.Join(h.root, "spec.md")
	testkit.WriteFile(t, spec, "# 任务契约\n")
	resolved, _ := filepath.EvalSymlinks(spec)
	abs, _ := filepath.Abs(resolved)
	code, _, err := h.review("codex", "PMQA", spec)
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	prompt := readFile(t, h.stdinLog)
	testassert.Contains(t, prompt, "Authoritative spec file: "+abs, "prompt")
	testassert.Contains(t, prompt, "For each PM finding, cite the confirmed commitment", "missing PM plan acceptance rule")
}

func TestIncrementalReReview(t *testing.T) {
	h := newCodexHarness(t)
	fixed := commitFile(t, h.repo, "c.txt", "fix\n", "修复")
	code, _, err := captureRun(t, []string{
		"codex", h.repo, h.base, fixed, "PMQA", "确认改动正确",
		"Prior findings: PM-001 closed by c.txt", h.head,
	})
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	prompt := readFile(t, h.stdinLog)
	testassert.Contains(t, prompt, "incremental re-review")
	testassert.Contains(t, prompt, "fix range "+h.head+".."+fixed)
	testassert.Contains(t, prompt, "Prior findings: PM-001 closed by c.txt")
	testassert.NotContains(t, prompt, "Review the complete code state", "full review prompt leaked")
}

func TestEmptyReviewedKeepsFullReview(t *testing.T) {
	h := newCodexHarness(t)
	code, _, err := captureRun(t, []string{"codex", h.repo, h.base, h.head, "PMQA", "确认改动正确", "", ""})
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	prompt := readFile(t, h.stdinLog)
	testassert.Contains(t, prompt, "Review the complete code state")
	testassert.NotContains(t, prompt, "This is an incremental re-review by the same role")
	testassert.Contains(t, prompt, "Additional caller-supplied review context: None provided.")
}

func TestReviewedCommitMustSitBetween(t *testing.T) {
	h := newCodexHarness(t)
	fixed := commitFile(t, h.repo, "c.txt", "fix\n", "修复")
	gitRepo(t, h.repo, "checkout", "-q", "-b", "other", h.base)
	stray := commitFile(t, h.repo, "d.txt", "stray\n", "无关")
	gitRepo(t, h.repo, "checkout", "-q", "main")
	cases := []struct {
		reviewed, msg string
	}{
		{fixed, "must differ from base-commit and commit"},
		{h.base, "must differ from base-commit and commit"},
		{stray, "reviewed-commit is not an ancestor of commit"},
		{h.head[:12], "must be a full commit SHA"},
	}
	for _, tc := range cases {
		_ = os.Remove(h.argvLog)
		code, _, err := captureRun(t, []string{
			"codex", h.repo, h.base, fixed, "PMQA", "确认改动正确",
			"Prior findings: PM-001 open", tc.reviewed,
		})
		testassert.False(t, code != 2 || !strings.Contains(err, tc.msg), "reviewed=%s code=%d err=%q want %q", tc.reviewed, code, err, tc.msg)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(h.argvLog))), "must not launch")
	}
}

func TestIncrementalRequiresLedger(t *testing.T) {
	h := newCodexHarness(t)
	fixed := commitFile(t, h.repo, "c.txt", "fix\n", "修复")
	for _, ctx := range []string{"", "   ", "\n\t"} {
		_ = os.Remove(h.argvLog)
		code, _, err := captureRun(t, []string{"codex", h.repo, h.base, fixed, "PMQA", "确认改动正确", ctx, h.head})
		testassert.False(t, code != 2 || !strings.Contains(err, "requires the prior-finding ledger"), "ctx=%q code=%d err=%q", ctx, code, err)
	}
}

func TestIgnoredFilesDoesNotBlock(t *testing.T) {
	h := newCodexHarness(t)
	testkit.WriteFile(t, filepath.Join(h.repo, ".gitignore"), ".cache/\n")
	gitRepo(t, h.repo, "add", ".gitignore")
	gitRepo(t, h.repo, "commit", "-q", "-m", "ignore cache")
	h.head = gitRepo(t, h.repo, "rev-parse", "HEAD")
	testassert.NoErr(t, os.Mkdir(filepath.Join(h.repo, ".cache"), 0o755))
	testkit.WriteFile(t, filepath.Join(h.repo, ".cache", "note.md"), "cache\n")
	code, _, err := captureRun(t, []string{"codex", h.repo, h.base, h.head, "PMQA", "确认改动正确"})
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
}

func TestDefaultLocaleReportsEnglishUsage(t *testing.T) {
	h := newCodexHarness(t)
	t.Setenv("KANDER_LANG", "")
	t.Setenv("KANDER_LANG_CLI", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	config.BindConfigLanguage(nil)
	code, _, err := captureRun(t, nil)
	testassert.False(t, code != 2 || !strings.Contains(err, "kander review [agent]"), "code=%d err=%q", code, err)
	_ = h
}

// Usage text comes from the English command contract in every locale.
func TestUsageIsEnglishInEveryLocale(t *testing.T) {
	h := newCodexHarness(t)
	t.Setenv("KANDER_LANG", "")
	t.Setenv("KANDER_LANG_CLI", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "zh_CN.UTF-8")
	config.BindConfigLanguage(nil)
	code, _, err := captureRun(t, nil)
	testassert.False(t, code != 2 || !strings.Contains(err, "kander review [agent]"), "code=%d err=%q", code, err)
	_ = h
}

func TestTooManyArgsUsage(t *testing.T) {
	h := newCodexHarness(t)
	code, _, err := captureRun(t, []string{"codex", h.repo, h.base, h.head, "PMQA", "确认改动正确", "", h.base, "extra"})
	testassert.False(t, code != 2 || !strings.Contains(err, "[reviewed-commit]"), "code=%d err=%q", code, err)
}

func TestImplicitAgentFromConfig(t *testing.T) {
	h := newCodexHarness(t)
	payload, _ := json.Marshal(map[string]any{
		"schema_version": 1, "welcome_complete": true, "kanban_agent": "codex", "launcher": "tmux",
		"reviewers": map[string]string{"PM": "codex", "CSA": "codex", "Hacker": "codex", "QA": "codex"},
	})
	testassert.NoErr(t, os.WriteFile(os.Getenv("KANDER_CONFIG"), payload, 0o600))
	code, out, err := captureRun(t, []string{h.repo, h.base, h.head, "PMQA", "确认改动正确"})
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	testassert.Contains(t, out, "REPORT BODY", "out")
}

func TestWorktreeOverlappingTempDirectoryNamesBothPaths(t *testing.T) {
	for _, inside := range []bool{false, true} {
		t.Run(map[bool]string{false: "contains", true: "inside"}[inside], func(t *testing.T) {
			h := newCodexHarness(t)
			temp := h.root
			if inside {
				temp = filepath.Join(h.repo, "scratch")
				testassert.NoErr(t, os.Mkdir(temp, 0700))
			}
			t.Setenv("TMPDIR", temp)
			code, _, text := h.defaultReview()
			testassert.False(t, code != 2 || !strings.Contains(text, h.repo) || !strings.Contains(text, temp) || !strings.Contains(text, "TMPDIR (TMP and TEMP on Windows)") || !strings.Contains(text, "neither is inside the worktree nor contains it"), "code=%d output=%s", code, text)
		})
	}
}

// remoteCombinedHarness is the service harness for a combined review: both roles required and a
// reviewer that counts its launches. failSecurityPrepare refuses Security prepares while set.
func remoteCombinedHarness(t *testing.T, failSecurityPrepare *atomic.Bool) (*remote.Session, api.Task, []string, string) {
	t.Helper()
	h, session, task, requirements := remoteReviewHarness(t, func(w http.ResponseWriter, r *http.Request) bool {
		if failSecurityPrepare == nil || !failSecurityPrepare.Load() || !strings.HasSuffix(r.URL.Path, "/reviews/runtime/prepare") {
			return false
		}
		body, err := io.ReadAll(r.Body)
		testassert.CheckNoErr(t, err)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if strings.Contains(string(body), `"combined-security"`) {
			w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"not_ready","message":"injected prepare outage"}`))
			return true
		}
		return false
	})
	testassert.NoErr(t, os.WriteFile(requirements, []byte(`{"PMQA":"required","Security":"required"}`), 0600))
	launches := filepath.Join(h.root, "launches")
	original := h.fake + "-original"
	testassert.NoErr(t, os.Rename(h.fake, original))
	writeFake(t, h.fake, "#!/bin/sh\necho launch >> '"+launches+"'\nexec '"+original+"' \"$@\"\n")
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	args := []string{"codex", "--task", task.TaskID, "--run-id", "combined", "--batch-id", "combined-batch", "--requirements-file", requirements, h.repo, h.base, h.head, "PMQA+Security", "Frozen remote task"}
	return session, task, args, launches
}

func requireRemoteCombinedRuns(t *testing.T, session *remote.Session, task api.Task) {
	t.Helper()
	for _, item := range []struct{ id, role string }{{"combined-pmqa", "PMQA"}, {"combined-security", "Security"}} {
		raw, err := session.Project.ReviewResource(t.Context(), "runs", item.id)
		testassert.NoErr(t, err)
		run := testkit.UnmarshalJSON[board.ReviewRun](t, raw)
		testassert.False(t, run.Role != item.role || run.Phase != "finalized" || run.ExecutionStatus != "ok" || !run.Published[task.TaskID], "%s: %+v", item.id, run)
		original, err := session.Project.ReviewEvidence(t.Context(), item.id, "original", "report.md")
		testassert.NoErr(t, err)
		var report []byte
		if err := json.Unmarshal(original, &report); err != nil || !strings.HasPrefix(string(report), combinedRoleMarker(item.role)) {
			t.Fatalf("%s report %q: %v", item.id, report, err)
		}
	}
}

func TestRemoteCombinedReviewPublishesBothRuns(t *testing.T) {
	session, task, args, launches := remoteCombinedHarness(t, nil)
	if code, _, stderr := captureRun(t, args); code != 0 || launchCount(t, launches) != 1 {
		t.Fatalf("%d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	requireRemoteCombinedRuns(t, session, task)
	// The same run ID replays both runs and launches nothing.
	if code, _, stderr := captureRun(t, args); code != 0 || launchCount(t, launches) != 1 {
		t.Fatalf("replay: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	// Each run is bound to its own writer secret, so a single-role replay of either run, which
	// locks that run alone, still recovers it. Both roles share their settings in this fixture,
	// so each single-role invocation rebuilds the archived input.
	for _, item := range []struct{ id, role string }{{"combined-pmqa", "PMQA"}, {"combined-security", "Security"}} {
		single := append([]string(nil), args...)
		single[4], single[12] = item.id, item.role
		if code, _, stderr := captureRun(t, single); code != 0 || launchCount(t, launches) != 1 {
			t.Fatalf("%s single-role replay: %d launches=%d %s", item.id, code, launchCount(t, launches), stderr)
		}
	}
}

func TestRemoteCombinedReviewRecoversALonePreparedPMQARun(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	session, task, args, launches := remoteCombinedHarness(t, &fail)
	// The Security prepare fails after the PMQA run was prepared; no reviewer starts.
	if code, _, stderr := captureRun(t, args); code == 0 || launchCount(t, launches) != 0 {
		t.Fatalf("%d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	readRun := func(id string) board.ReviewRun {
		t.Helper()
		raw, err := session.Project.ReviewResource(t.Context(), "runs", id)
		testassert.NoErr(t, err)
		run := testkit.UnmarshalJSON[board.ReviewRun](t, raw)
		return run
	}
	if run := readRun("combined-pmqa"); run.Phase != "prepared" {
		t.Fatalf("PMQA run %+v", run)
	}
	// A retry recovers the lone run but cannot report a successful pair.
	fail.Store(false)
	code, _, stderr := captureRun(t, args)
	if code != 2 || launchCount(t, launches) != 0 || !strings.Contains(stderr, "combined review run combined-pmqa exists but combined-security does not") {
		t.Fatalf("retry: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	if run := readRun("combined-pmqa"); run.Phase != "finalized" || run.ExecutionStatus != "interrupted" || !run.Published[task.TaskID] {
		t.Fatalf("unsettled partial prepare: %+v", run)
	}
	if _, err := session.Project.ReviewResource(t.Context(), "runs", "combined-security"); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("recovery created a missing partner: %v", err)
	}
	// A single-role retry replays the interruption. A fresh pair runs once.
	single := append([]string(nil), args...)
	single[4], single[12] = "combined-pmqa", "PMQA"
	captureRun(t, single)
	if run := readRun("combined-pmqa"); run.Phase != "finalized" || run.ExecutionStatus != "interrupted" || launchCount(t, launches) != 0 {
		t.Fatalf("settled PMQA run %+v launches=%d", run, launchCount(t, launches))
	}
	again := append([]string(nil), args...)
	again[4] = "combined2"
	if code, _, stderr := captureRun(t, again); code != 0 || launchCount(t, launches) != 1 {
		t.Fatalf("new run ID: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	for _, id := range []string{"combined2-pmqa", "combined2-security"} {
		run := readRun(id)
		testassert.False(t, run.ExecutionStatus != "ok" || !run.Published[task.TaskID], "%s: %+v", id, run)
	}
}

// TestRemoteCombinedReviewWaitsForEveryConfirmationBeforeWriting binds a second card held by another
// client. Each prepare needs that holder's confirmation; no run is written until both are given,
// and the same run ID then launches once and publishes both runs.
func TestRemoteCombinedReviewWaitsForEveryConfirmationBeforeWriting(t *testing.T) {
	const group = "20261202-combined-holders-group"
	remoteHarnessGroup = group
	t.Cleanup(func() { remoteHarnessGroup = "" })
	session, task, args, launches := remoteCombinedHarness(t, nil)
	holder, second := addRemoteHolderCard(t, session, group)
	args = append(args[:3:3], append([]string{"--task", second.TaskID}, args[3:]...)...)
	// Until the reviewer launches, every attempt waits for one prepare confirmation and writes no
	// run; the publication of both runs then waits for the holder as for any joint review.
	if waits := confirmRemoteAttempts(t, session, holder, second.TaskID, args, launches, "combined-pmqa", "combined-security"); waits != 2 || launchCount(t, launches) != 1 {
		t.Fatalf("waits before launch=%d launches=%d", waits, launchCount(t, launches))
	}
	for _, id := range []string{"combined-pmqa", "combined-security"} {
		raw, err := session.Project.ReviewResource(t.Context(), "runs", id)
		testassert.NoErr(t, err)
		run := testkit.UnmarshalJSON[board.ReviewRun](t, raw)
		testassert.False(t, run.ExecutionStatus != "ok" || !run.Published[task.TaskID] || !run.Published[second.TaskID], "%s: %+v", id, run)
	}
}

// addRemoteHolderCard creates a second card of group, claimed by another client, and returns that
// client's session and the card.
func addRemoteHolderCard(t *testing.T, session *remote.Session, group string) (*remote.Session, api.Task) {
	t.Helper()
	return addRemoteHolderCardAs(t, session, group, "host-b", "remote-review-two", "review-execution-two")
}

// addRemoteHolderCardAs is addRemoteHolderCard for the client clientID, a card slug and an execution.
func addRemoteHolderCardAs(t *testing.T, session *remote.Session, group, clientID, slug, execution string) (*remote.Session, api.Task) {
	t.Helper()
	other, err := client.New(session.ServerURL, clientID)
	testassert.NoErr(t, err)
	holder := &remote.Session{Client: other, Project: other.Project(session.Info.ID), Info: session.Info, ServerURL: session.ServerURL, Home: t.TempDir()}
	second, err := holder.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Remote review " + slug, Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(second.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	second, err = holder.Project.PutDocument(t.Context(), "", second.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: second.Revision}, nil)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(holder.Project.Move(t.Context(), "", second.TaskID, api.Move{State: "todo"}, nil)))
	grant, err := holder.Project.Claim(t.Context(), "", second.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: other.ClientID(), ExecutionID: execution, Owner: "codex"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, holder.SaveCredential(remote.Credential{ServerURL: session.ServerURL, ClientID: other.ClientID(), ProjectID: session.Info.ID, TaskID: second.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}))
	return holder, second
}

// confirmRemoteAttempts runs args until it succeeds, confirming as holder every joint publication an
// attempt waits for. Before the reviewer launches, no attempt may leave a run of runIDs behind. It
// returns the number of waits before the launch.
func confirmRemoteAttempts(t *testing.T, session, holder *remote.Session, task string, args []string, launches string, runIDs ...string) int {
	t.Helper()
	runExists := func(id string) bool {
		t.Helper()
		_, err := session.Project.ReviewResource(t.Context(), "runs", id)
		testassert.False(t, err != nil && !api.IsCode(err, api.CodeNotFound), err)
		return err == nil
	}
	publication := regexp.MustCompile(`review-[0-9a-f]{64}`)
	beforeLaunch := 0
	for attempt := 0; attempt < 8; attempt++ {
		code, _, stderr := captureRun(t, args)
		if code == 0 {
			return beforeLaunch
		}
		if launchCount(t, launches) == 0 {
			for _, id := range runIDs {
				testassert.False(t, runExists(id), "attempt %d wrote %s before every confirmation: %d %s", attempt, id, code, stderr)
			}
			beforeLaunch++
		}
		ids := publication.FindAllString(stderr, -1)
		testassert.NotEq(t, len(ids), 0, "attempt %d: %d %s", attempt, code, stderr)
		for _, id := range ids {
			testassert.NoErr(t, testassert.ErrOf(holder.ConfirmReviewPublication(t.Context(), id, task)))
		}
	}
	t.Fatal("no attempt succeeded")
	return 0
}

// TestRemoteCombinedReviewAdvancesAPlannedBatchBeforeWriting moves the target of a planned batch whose
// second card is held by another client. The advance rewrites the plan copy of both cards; it runs
// before either run is written, so the confirmations of both prepares bind the advanced cards and
// the same run ID launches once, advances once, and publishes both runs.
func TestRemoteCombinedReviewAdvancesAPlannedBatchBeforeWriting(t *testing.T) {
	const group = "20261202-combined-advance-group"
	remoteHarnessGroup = group
	t.Cleanup(func() { remoteHarnessGroup = "" })
	session, task, args, launches := remoteCombinedHarness(t, nil)
	holder, second := addRemoteHolderCard(t, session, group)
	repo, base, head := args[9], args[10], args[11]
	ids := []string{task.TaskID, second.TaskID}
	plan := board.ReviewPlan{Schema: 1, PlanID: "combined-plan", Author: "coordinator", Basis: "combined advance", CWD: "project:" + session.Info.ID, ReportLanguage: "en", TaskIDs: ids,
		Batches: []board.ReviewPlanBatch{{BatchID: "combined-batch", TaskIDs: ids, Base: base, TargetCommit: head, Requirements: map[string]string{"PMQA": "required", "Security": "required"}}}}
	created := false
	for attempt := 0; attempt < 3 && !created; attempt++ {
		_, err := sendReviewPlan(t.Context(), session, plan)
		if err == nil {
			created = true
			break
		}
		id := regexp.MustCompile(`review-[0-9a-f]{64}`).FindString(err.Error())
		testassert.NotEq(t, id, "", err)
		testassert.NoErr(t, testassert.ErrOf(holder.ConfirmReviewPublication(t.Context(), id, second.TaskID)))
	}
	testassert.True(t, created, "plan not created")
	next := commitFile(t, repo, "fix.txt", "fix", "fix")
	// An explicit empty foreign_commits is a valid advance file that the wire form omits.
	advance := filepath.Join(t.TempDir(), "advance.json")
	testassert.NoErr(t, os.WriteFile(advance, []byte(`{"previous_target":"`+head+`","target":"`+next+`","reason":"retarget","deliveries":{"`+next+`":"`+task.TaskID+`"},"foreign_commits":{}}`), 0600))
	readBatch := func() board.ReviewBatch {
		t.Helper()
		var batch board.ReviewBatch
		testassert.NoErr(t, readRemoteResource(t.Context(), session, "batches", "combined-batch", &batch))
		return batch
	}
	// An invocation that leaves out a member is refused and never moves the batch target, also
	// once the other holder confirmed every publication it asked for.
	partial := []string{"codex", "--task", task.TaskID, "--run-id", "partial", "--batch-id", "combined-batch", "--advance-file", advance, repo, base, next, "PMQA+Security", "Frozen remote task"}
	publication := regexp.MustCompile(`review-[0-9a-f]{64}`)
	for attempt := 0; ; attempt++ {
		code, _, stderr := captureRun(t, partial)
		testassert.False(t, code == 0 || launchCount(t, launches) != 0 || attempt > 4, "partial: %d %s", code, stderr)
		ids := publication.FindAllString(stderr, -1)
		if len(ids) == 0 {
			break
		}
		for _, id := range ids {
			testassert.NoErr(t, testassert.ErrOf(holder.ConfirmReviewPublication(t.Context(), id, second.TaskID)))
		}
	}
	if batch := readBatch(); batch.TargetCommit != head || len(batch.Advances) != 0 {
		t.Fatalf("partial moved the batch: %+v", batch)
	}
	combined := []string{"codex", "--task", task.TaskID, "--task", second.TaskID, "--run-id", "combined", "--batch-id", "combined-batch", "--advance-file", advance, repo, base, next, "PMQA+Security", "Frozen remote task"}
	confirmRemoteAttempts(t, session, holder, second.TaskID, combined, launches, "combined-pmqa", "combined-security")
	testassert.Eq(t, launchCount(t, launches), 1, "launches=%d", launchCount(t, launches))
	for _, id := range []string{"combined-pmqa", "combined-security"} {
		var run board.ReviewRun
		testassert.NoErr(t, readRemoteResource(t.Context(), session, "runs", id, &run))
		testassert.False(t, run.ExecutionStatus != "ok" || run.Commit != next || !run.Published[task.TaskID] || !run.Published[second.TaskID], "%s: %+v", id, run)
	}
	if batch := readBatch(); batch.TargetCommit != next || len(batch.Advances) != 1 {
		t.Fatalf("batch %+v", batch)
	}
	// The same run ID replays both runs: no launch and no second advance.
	if code, _, stderr := captureRun(t, combined); code != 0 || launchCount(t, launches) != 1 {
		t.Fatalf("replay: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	if batch := readBatch(); len(batch.Advances) != 1 {
		t.Fatalf("batch after replay %+v", batch)
	}
}

// TestRemoteCombinedReplayKeepsTheRecordedAdvanceShape advances an unplanned batch with the PMQA
// prepare from a file with an explicit empty foreign_commits; a plan then adopts the batch. A
// replay of the same invocation sends the advance the PMQA run recorded and launches nothing, and a
// replay with a different advance file is refused.
func TestRemoteCombinedReplayKeepsTheRecordedAdvanceShape(t *testing.T) {
	session, task, args, launches := remoteCombinedHarness(t, nil)
	repo, base, head := args[9], args[10], args[11]
	// A first attempt fails on its markers; both failed runs settle the batch at the head.
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code == 0, "first attempt %d %s", code, stderr)
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	next := commitFile(t, repo, "fix.txt", "fix", "fix")
	dir := t.TempDir()
	advance := filepath.Join(dir, "advance.json")
	testassert.NoErr(t, os.WriteFile(advance, []byte(`{"previous_target":"`+head+`","target":"`+next+`","reason":"retarget","deliveries":{"`+next+`":"`+task.TaskID+`"},"foreign_commits":{}}`), 0600))
	retry := []string{"codex", "--task", task.TaskID, "--run-id", "retry", "--batch-id", "combined-batch", "--advance-file", advance, repo, base, next, "PMQA+Security", "Frozen remote task"}
	if code, _, stderr := captureRun(t, retry); code != 0 {
		t.Fatalf("advance %d %s", code, stderr)
	}
	launched := launchCount(t, launches)
	plan := board.ReviewPlan{Schema: 1, PlanID: "adopting-plan", Author: "coordinator", Basis: "adopt", CWD: "project:" + session.Info.ID, ReportLanguage: "en", TaskIDs: []string{task.TaskID},
		Batches: []board.ReviewPlanBatch{{BatchID: "combined-batch", TaskIDs: []string{task.TaskID}, Base: base, TargetCommit: next, Requirements: map[string]string{"PMQA": "required", "Security": "required"}}}}
	testassert.NoErr(t, testassert.ErrOf(sendReviewPlan(t.Context(), session, plan)))
	if code, _, stderr := captureRun(t, retry); code != 0 || launchCount(t, launches) != launched {
		t.Fatalf("replay after adoption: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	other := writeEvidenceTestJSON(t, dir, "other.json", board.ReviewAdvance{PreviousTarget: head, Target: next, Reason: "another reason", Deliveries: map[string]string{next: task.TaskID}})
	changed := append([]string(nil), retry...)
	changed[8] = other
	if code, _, stderr := captureRun(t, changed); code == 0 || launchCount(t, launches) != launched {
		t.Fatalf("replay with another advance: %d %s", code, stderr)
	}
}

// addThirdHolder adds a third card of group, held by a third client, to a combined harness.
func addThirdHolder(t *testing.T, session *remote.Session, group string) (*remote.Session, api.Task) {
	t.Helper()
	return addRemoteHolderCardAs(t, session, group, "host-c", "remote-review-three", "review-execution-three")
}

// createRemotePlan sends plan until it is created, confirming as each holder every joint
// publication a send waits for. holders maps each held task to its holder.
func createRemotePlan(t *testing.T, session *remote.Session, plan board.ReviewPlan, holders map[string]*remote.Session) {
	t.Helper()
	publication := regexp.MustCompile(`review-[0-9a-f]{64}`)
	for attempt := 0; attempt < 3; attempt++ {
		_, err := sendReviewPlan(t.Context(), session, plan)
		if err == nil {
			return
		}
		ids := publication.FindAllString(err.Error(), -1)
		testassert.NotEq(t, len(ids), 0, "attempt %d: %v", attempt, err)
		for _, id := range ids {
			for task, holder := range holders {
				testassert.NoErr(t, testassert.ErrOf(holder.ConfirmReviewPublication(t.Context(), id, task)))
			}
		}
	}
	t.Fatal("plan not created")
}

// TestRemoteReviewPlanOfThreeHoldersWithUnorderedMembers creates a plan whose batch lists the
// cards of three clients out of order. Once both other holders confirmed the joint publication,
// the same request creates the plan.
func TestRemoteReviewPlanOfThreeHoldersWithUnorderedMembers(t *testing.T) {
	const group = "20261202-three-holder-group"
	remoteHarnessGroup = group
	t.Cleanup(func() { remoteHarnessGroup = "" })
	session, task, args, _ := remoteCombinedHarness(t, nil)
	two, second := addRemoteHolderCard(t, session, group)
	three, third := addThirdHolder(t, session, group)
	base, head := args[10], args[11]
	ids := []string{task.TaskID, second.TaskID, third.TaskID}
	testassert.False(t, slices.IsSorted(ids), "fixture members are in order: %v", ids)
	plan := board.ReviewPlan{Schema: 1, PlanID: "three-plan", Author: "coordinator", Basis: "three holders", CWD: "project:" + session.Info.ID, ReportLanguage: "en", TaskIDs: ids,
		Batches: []board.ReviewPlanBatch{{BatchID: "three-batch", TaskIDs: ids, Base: base, TargetCommit: head, Requirements: map[string]string{"PMQA": "required", "Security": "required"}}}}
	createRemotePlan(t, session, plan, map[string]*remote.Session{second.TaskID: two, third.TaskID: three})
	var recorded board.ReviewBatch
	testassert.NoErr(t, readRemoteResource(t.Context(), session, "batches", "three-batch", &recorded))
	testassert.False(t, recorded.PlanID != "three-plan" || len(recorded.TaskIDs) != 3, "batch %+v", recorded)
}

// TestRemoteCombinedReviewAdvancesWithoutAnExcludedMember plans a batch of three cards held by
// three clients; the third card then leaves to trash/ with a member exclusion. A combined review
// with an advance file that names only the two remaining cards advances the batch once, launches
// once, and publishes both runs to both remaining cards.
func TestRemoteCombinedReviewAdvancesWithoutAnExcludedMember(t *testing.T) {
	const group = "20261202-excluded-advance-group"
	remoteHarnessGroup = group
	t.Cleanup(func() { remoteHarnessGroup = "" })
	session, task, args, launches := remoteCombinedHarness(t, nil)
	holder, second := addRemoteHolderCard(t, session, group)
	three, third := addThirdHolder(t, session, group)
	repo, base, head := args[9], args[10], args[11]
	ids := []string{task.TaskID, second.TaskID, third.TaskID}
	plan := board.ReviewPlan{Schema: 1, PlanID: "excluded-plan", Author: "coordinator", Basis: "excluded advance", CWD: "project:" + session.Info.ID, ReportLanguage: "en", TaskIDs: ids,
		Batches: []board.ReviewPlanBatch{{BatchID: "combined-batch", TaskIDs: ids, Base: base, TargetCommit: head, Requirements: map[string]string{"PMQA": "required", "Security": "required"}}}}
	createRemotePlan(t, session, plan, map[string]*remote.Session{second.TaskID: holder, third.TaskID: three})
	credential, found, err := three.Credential(third.TaskID)
	testassert.False(t, err != nil || !found, "third credential: %v %v", found, err)
	testassert.NoErr(t, testassert.ErrOf(three.Project.Move(t.Context(), "", third.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "left the group", Decision: "test fixture"}, credential.Claim())))
	next := commitFile(t, repo, "fix.txt", "fix", "fix")
	advance := filepath.Join(t.TempDir(), "advance.json")
	testassert.NoErr(t, os.WriteFile(advance, []byte(`{"previous_target":"`+head+`","target":"`+next+`","reason":"retarget","deliveries":{"`+next+`":"`+task.TaskID+`"}}`), 0600))
	combined := []string{"codex", "--task", task.TaskID, "--task", second.TaskID, "--run-id", "combined", "--batch-id", "combined-batch", "--advance-file", advance, repo, base, next, "PMQA+Security", "Frozen remote task"}
	confirmRemoteAttempts(t, session, holder, second.TaskID, combined, launches, "combined-pmqa", "combined-security")
	testassert.Eq(t, launchCount(t, launches), 1, "launches=%d", launchCount(t, launches))
	for _, id := range []string{"combined-pmqa", "combined-security"} {
		var run board.ReviewRun
		testassert.NoErr(t, readRemoteResource(t.Context(), session, "runs", id, &run))
		testassert.False(t, run.ExecutionStatus != "ok" || run.Commit != next || !run.Published[task.TaskID] || !run.Published[second.TaskID] || run.Published[third.TaskID], "%s: %+v", id, run)
	}
	var batch board.ReviewBatch
	testassert.NoErr(t, readRemoteResource(t.Context(), session, "batches", "combined-batch", &batch))
	testassert.False(t, batch.TargetCommit != next || len(batch.Advances) != 1, "batch %+v", batch)
}

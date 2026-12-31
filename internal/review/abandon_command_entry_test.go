//go:build unix

package review

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/reviewrun"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func abandonRequest(run string) board.ReviewAbandonRequest {
	return board.ReviewAbandonRequest{RunID: run, Decision: "user decision 2026-11-19", Reason: "the writer secret was lost"}
}

func TestAbandonRunsThroughTheCommandEntry(t *testing.T) {
	w := newRemoteWorld(t)
	store, err := newRemoteReviewStore(w.session)
	testassert.NoErr(t, err)
	unlock, err := store.Lock("stray-lost")
	testassert.NoErr(t, err)
	defer unlock()
	input := board.ReviewInput{RunID: "stray-lost", BatchID: "stray", TaskIDs: []string{w.task}, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", Base: w.h.base, Commit: w.h.head, ReportLanguage: "en"}
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}
	originals := map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}
	run, _, err := store.Prepare(input, requirements, nil, originals, "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	run, err = store.Finalize(run, []byte(emptyStructuredReview))
	testassert.NoErr(t, err)
	var result struct {
		RunID string `json:"run_id"`
	}
	out := commandOK(t, "abandon", w.h.repo, dispositionJSON(t, w.h, "abandon", abandonRequest(run.RunID)))
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.RunID != run.RunID {
		t.Fatalf("the command did not name the abandoned run: %q %v", out, err)
	}
	var stored board.ReviewRun
	if err := readRemoteResource(t.Context(), w.session, "runs", run.RunID, &stored); err != nil || stored.Abandonment == nil {
		t.Fatalf("the run is not abandoned: %+v %v", stored, err)
	}
}

func TestAbandonNeedsAConfiguredProject(t *testing.T) {
	h := newCodexHarness(t)
	t.Chdir(h.repo)
	code, _, stderr := captureRun(t, []string{"abandon", h.repo, dispositionJSON(t, h, "abandon", abandonRequest("stray-lost"))})
	testassert.False(t, code == 0 || stderr == "", "a local abandon was accepted: %d %q", code, stderr)
	want := remote.ErrNotConfigured.Error()
	testassert.True(t, strings.Contains(stderr, want), "the failure does not say %q: %q", want, stderr)
}

type recordingStore struct {
	reviewStore
	calls []string
}

func (s *recordingStore) Update(run board.ReviewRun) error {
	s.calls = append(s.calls, "update "+run.Phase+" "+run.LaunchStatus)
	return s.reviewStore.Update(run)
}

func (s *recordingStore) Finalize(run board.ReviewRun, report []byte) (board.ReviewRun, error) {
	s.calls = append(s.calls, "finalize "+run.LaunchStatus+" "+run.ExecutionStatus)
	return s.reviewStore.Finalize(run, report)
}

var archiveSequences = [][]string{
	{"update launching unknown", "update running started", "finalize started ok"},
	{"update launching unknown", "update running started", "finalize started failed"},
	{"update launching unknown", "finalize not_started not_started"},
	{"finalize not_started not_started"},
	{"finalize not_started interrupted"},
	{"update launching unknown", "finalize unknown interrupted"},
	{"update launching unknown", "update running started", "finalize started interrupted"},
}

func kernelEvent(call string) reviewrun.Event {
	words := strings.Fields(call)
	launch := map[string]reviewrun.Launch{"unknown": reviewrun.LaunchUnknown, "started": reviewrun.LaunchStarted,
		"not_started": reviewrun.LaunchNotStarted}
	if words[0] == "update" {
		phase := map[string]reviewrun.Phase{"launching": reviewrun.PhaseLaunching, "running": reviewrun.PhaseRunning}
		return reviewrun.Update{ToPhase: phase[words[1]], Launch: launch[words[2]], Exec: reviewrun.ExecIncomplete,
			ExitZero: true, SameInput: true}
	}
	exec := map[string]reviewrun.Exec{"ok": reviewrun.ExecOk, "failed": reviewrun.ExecFailed,
		"not_started": reviewrun.ExecNotStarted, "interrupted": reviewrun.ExecInterrupted}
	ok := words[2] == "ok"
	return reviewrun.Finalize{Launch: launch[words[1]], Exec: exec[words[2]], ExitZero: ok, ReportOk: true, Reason: !ok,
		Complete: true, SameInput: true}
}

func archiveDrive(t *testing.T, args []string, prefix []string, before func(*reviewContext, *recordingStore)) []string {
	t.Helper()
	options, remaining, err := parseArchiveOptions(args)
	testassert.NoErr(t, err)
	agent, rest, err := splitAgentArgs(remaining)
	testassert.NoErr(t, err)
	ctx, err := validateContextMode(agent, rest, false, "")
	testassert.NoErr(t, err)
	store := &recordingStore{reviewStore: localReviewStore{root: os.Getenv(board.EnvBoardDir)}, calls: slices.Clone(prefix)}
	fresh, err := archiveInvocation(&ctx, options, rest, store.Root(), board.FindingsSchemaReceiver, store)
	testassert.NoErr(t, err)
	if before != nil {
		before(&ctx, store)
	}
	if fresh {
		executeReview(ctx, make(chan os.Signal, 1))
	} else {
		ctx.archive.recover()
	}
	return store.calls
}

func stageCrash(t *testing.T, args []string, phases ...[2]string) []string {
	t.Helper()
	var calls []string
	archiveDrive(t, args, nil, func(ctx *reviewContext, store *recordingStore) {
		for _, p := range phases {
			testassert.NoErr(t, ctx.archive.phase(p[0], p[1]))
		}
		calls = slices.Clone(store.calls)

		ctx.archive = nil
	})
	return calls
}

func inProvedSet(calls []string) bool {
	for _, want := range archiveSequences {
		if slices.Equal(want, calls) {
			return true
		}
	}
	return false
}

func TestArchiveCallSequencesAreTheProvedSet(t *testing.T) {
	crashAt := func(phases ...[2]string) func(t *testing.T, h *reviewHarness, args []string) []string {
		return func(t *testing.T, h *reviewHarness, args []string) []string {
			prefix := stageCrash(t, args, phases...)
			return archiveDrive(t, args, prefix, nil)
		}
	}
	cases := []struct {
		name string
		run  func(t *testing.T, h *reviewHarness, args []string) []string
	}{
		{"ok", func(t *testing.T, h *reviewHarness, args []string) []string {
			t.Setenv("FAKE_CODEX_REPORT", "PASS\n"+emptyStructuredReview)
			return archiveDrive(t, args, nil, nil)
		}},
		{"failed", func(t *testing.T, h *reviewHarness, args []string) []string {
			t.Setenv("FAKE_CODEX_FAIL", "1")
			return archiveDrive(t, args, nil, nil)
		}},
		{"launch failure", func(t *testing.T, h *reviewHarness, args []string) []string {
			writeFake(t, h.fake, "#!/nonexistent/kander-test-interpreter\n")
			return archiveDrive(t, args, nil, nil)
		}},
		{"runtime directory failure", func(t *testing.T, h *reviewHarness, args []string) []string {
			return archiveDrive(t, args, nil, func(ctx *reviewContext, _ *recordingStore) {
				ctx.tempRoot = filepath.Join(h.root, "missing-temp-root")
			})
		}},
		{"replay of a prepared run", crashAt()},
		{"replay of a launching run", crashAt([2]string{"launching", "unknown"})},
		{"replay of a running run", crashAt([2]string{"launching", "unknown"}, [2]string{"running", "started"})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, _, args := archiveHarness(t)
			calls := c.run(t, h, args)
			testassert.True(t, inProvedSet(calls), "calls %q are not a proved sequence", calls)
		})
	}
}

func TestArchiveProvedSequencesAreAcceptedByTheKernel(t *testing.T) {
	prepared := func() reviewrun.State {
		st, ok := reviewrun.Step(reviewrun.Initial(reviewrun.Params{}), reviewrun.Create{Ids: true, Cards: true, Batch: true, Role: true}, reviewrun.Params{})
		testassert.True(t, ok, "the kernel refuses a new run")
		return st
	}
	replay := func(calls []string) bool {
		st := prepared()
		for _, call := range calls {
			var ok bool
			if st, ok = reviewrun.Step(st, kernelEvent(call), reviewrun.Params{}); !ok {
				return false
			}
		}
		return true
	}
	for _, seq := range archiveSequences {
		testassert.True(t, replay(seq), "the kernel refuses the proved sequence %q", seq)
	}
	after := append(slices.Clone(archiveSequences[0]), "update running started")
	testassert.False(t, replay(after), "the kernel accepts an update of a finalized run")
	testassert.False(t, inProvedSet([]string{"update running started", "finalize started ok"}), "a sequence that skips the launching update is in the proved set")
}

func TestSingleRoleUsesCombinedReviewerSettings(t *testing.T) {
	for _, role := range []string{"PMQA", "Security"} {
		t.Run(role, func(t *testing.T) {
			h, root, args := archiveHarness(t)
			t.Setenv("HOME", h.home)
			setIndependentCombinedSettings(t)
			cfg, err := config.LoadScope(false)
			testassert.NoErr(t, err)
			cfg.ReviewMode["small"] = config.ReviewModeCombined
			testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
			t.Setenv("CLAUDE_REVIEW_BIN", filepath.Join(h.root, "unused-claude"))
			t.Setenv("GROK_REVIEW_BIN", filepath.Join(h.root, "unused-grok"))
			if role == "PMQA" {
				ids := incrementalPlan(t, h, root)
				args = []string{"--task", ids[0], "--run-id", "stable", "--batch-id", "batch", "--card-context", h.repo, h.base, h.head, role}
			} else {
				testassert.NoErr(t, os.WriteFile(args[8], []byte(`{"PMQA":"N/A: project","Security":"required"}`), 0600))
				args = args[1:]
				args[len(args)-2] = role
				t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
			}
			if code, _, stderr := captureRun(t, args); code != 0 {
				t.Fatalf("review: %d %s", code, stderr)
			}
			run, err := boardtest.ReadReviewRun(root, "stable")
			testassert.NoErr(t, err)
			testassert.Eq(t, run.Role, role)
			testassert.Eq(t, run.Reviewer, "codex")
			testassert.Eq(t, run.Model, "small-combined")
			testassert.Eq(t, run.Effort, "medium")
			argv := readFile(t, h.argvLog)
			testassert.Contains(t, argv, "small-combined")
			testassert.Contains(t, argv, `model_reasoning_effort="medium"`)
		})
	}
}

func TestUnboundSingleRoleReviewerSelection(t *testing.T) {
	for _, tc := range []struct {
		name, mode, combinedAgent, wantModel string
		spec, explicit                       bool
	}{
		{"goal", "combined", "codex", "large-combined", false, false},
		{"spec", "combined", "codex", "small-combined", true, false},
		{"separate", "separate", "codex", "role-model", false, false},
		{"unset", "combined", "", "role-model", false, false},
		{"explicit", "combined", "claude", "agent-model", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCodexHarness(t)
			t.Setenv("HOME", h.home)
			cfg, err := config.LoadScope(false)
			testassert.NoErr(t, err)
			t.Setenv("CLAUDE_REVIEW_BIN", filepath.Join(h.root, "unused-claude"))
			cfg.Models.Review["codex"]["model"] = "agent-model"
			cfg.Models.ReviewRoles["PMQA"]["large_model"] = "role-model"
			cfg.CombinedReview = map[string]map[string]string{}
			for _, scale := range config.TaskScales {
				cfg.ReviewMode[scale] = tc.mode
				if tc.combinedAgent != "" {
					cfg.CombinedReview[scale] = map[string]string{"agent": tc.combinedAgent, "model": scale + "-combined"}
				}
			}
			testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
			t.Setenv("CODEX_REVIEW_MODEL", "")
			task := "Review the change"
			if tc.spec {
				task = filepath.Join(h.root, "spec.md")
				testassert.NoErr(t, os.WriteFile(task, []byte("# Task\n\n- TYPE: Bug\n- SIZE: small\n"), 0600))
			}
			args := []string{h.repo, h.base, h.head, "PMQA", task}
			if tc.explicit {
				args = append([]string{"codex"}, args...)
			}
			if code, _, stderr := captureRun(t, args); code != 0 {
				t.Fatalf("review: %d %s", code, stderr)
			}
			testassert.Contains(t, readFile(t, h.argvLog), tc.wantModel)
		})
	}
}

func TestRemoteCombinedReviewUsesBoundCardScaleAndIndependentSettings(t *testing.T) {
	session, _, args, launches := remoteCombinedHarness(t, nil)
	setIndependentCombinedSettings(t)

	if code, _, stderr := captureRun(t, args[1:]); code != 0 || launchCount(t, launches) != 1 {
		t.Fatalf("review: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	for _, id := range []string{"combined-pmqa", "combined-security"} {
		raw, err := session.Project.ReviewResource(t.Context(), "runs", id)
		testassert.NoErr(t, err)
		run := testkit.UnmarshalJSON[board.ReviewRun](t, raw)
		testassert.False(t, run.Reviewer != "codex" || run.Model != "small-combined" || run.Effort != "medium", "%s: %+v", id, run)
	}
	argv := readFile(t, os.Getenv("FAKE_CODEX_ARGV"))
	for _, want := range []string{"small-combined", `model_reasoning_effort="medium"`} {
		testassert.Contains(t, argv, want, "argument")
	}
	before, err := agentSettingsFor("claude", "PMQA", "small")
	testassert.NoErr(t, err)
	got := []string{before.model, before.effort}
	testassert.True(t, reflect.DeepEqual(got, []string{"separate-pmqa", "low"}), "single-role settings = %v", got)
}

func TestIndependentCombinedReviewRecoversLoneRunWithCombinedSettings(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	session, _, args, launches := remoteCombinedHarness(t, &fail)
	setIndependentCombinedSettings(t)
	if code, _, stderr := captureRun(t, args[1:]); code == 0 || launchCount(t, launches) != 0 {
		t.Fatalf("partial prepare: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	fail.Store(false)
	captureRun(t, args[1:])
	raw, err := session.Project.ReviewResource(t.Context(), "runs", "combined-pmqa")
	testassert.NoErr(t, err)
	run := testkit.UnmarshalJSON[board.ReviewRun](t, raw)
	if run.ExecutionStatus != "interrupted" || run.Model != "small-combined" || launchCount(t, launches) != 0 {
		t.Fatalf("recovered run = %+v, launches = %d", run, launchCount(t, launches))
	}
}

func setIndependentCombinedSettings(t *testing.T) {
	t.Helper()
	cfg, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	cfg.Reviewers["small"]["PMQA"], cfg.Reviewers["small"]["Security"] = "claude", "grok"
	cfg.Models.ReviewRoles["PMQA"]["small_model"] = "separate-pmqa"
	cfg.Models.ReviewRoles["PMQA"]["small_effort"] = "low"
	cfg.CombinedReview = map[string]map[string]string{
		"large": {"agent": "claude", "model": "large-combined"},
		"small": {"agent": "codex", "model": "small-combined", "effort": "medium"},
	}
	t.Setenv("CODEX_REVIEW_MODEL", "")
	t.Setenv("CODEX_REVIEW_REASONING_EFFORT", "")
	t.Setenv("CLAUDE_REVIEW_MODEL", "")
	t.Setenv("CLAUDE_REVIEW_REASONING_EFFORT", "")
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
}

func TestRetryOfACompactedRunIsRefusedWithoutAReviewer(t *testing.T) {
	for name, tasks := range map[string]func(board.ReviewRun) []string{
		"valid receipt":   func(run board.ReviewRun) []string { return run.TaskIDs },
		"invalid receipt": func(board.ReviewRun) []string { return []string{"20990101-other-task"} },
	} {
		t.Run(name, func(t *testing.T) { retryCompactedRun(t, tasks) })
	}
}

func retryCompactedRun(t *testing.T, tasks func(board.ReviewRun) []string) {
	h, root, args := archiveHarness(t)
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	if code, _, stderr := captureRun(t, args); code != 0 {
		t.Fatalf("first review: %d %s", code, stderr)
	}
	run, err := boardtest.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	receipt := testkit.MarshalJSON(t, map[string]any{"schema": 1, "run_id": run.RunID, "task_ids": tasks(run), "files": []map[string]any{{"location": "originals", "name": "evidence.txt", "bytes": 1}}, "compacted_at": "2026-11-27T00:00:00Z", "kander_version": "test"})
	testassert.NoErr(t, boardtest.Write(root, func(tx *board.Tx) error {
		if err := tx.PutGroupDocument("00000000-prune-group", "compactions/"+run.RunID+".json", receipt); err != nil {
			return err
		}
		_, err := tx.DeleteGroupDocument("00000000-review-archive-group", "runs/"+run.RunID+"/originals/evidence.txt")
		return err
	}))
	testassert.NoErr(t, os.Remove(h.argvLog))
	code, out, stderr := captureRun(t, args)
	want := config.Text("board.review_run_compacted", run.RunID)
	if !slices.Equal(tasks(run), run.TaskIDs) {
		want = "invalid compaction receipt"
	}
	testassert.False(t, code != 2 || out != "" || !strings.Contains(stderr, want), "retry: %d %q %s", code, out, stderr)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(h.argvLog))), "the retry started a reviewer")
}

func TestRemoteRetryOfACompactedRunIsRefusedWithoutAReviewer(t *testing.T) {
	for name, tasks := range map[string]func([]string) []string{
		"valid receipt":   func(ids []string) []string { return ids },
		"invalid receipt": func([]string) []string { return []string{"20990101-other-task"} },
	} {
		t.Run(name, func(t *testing.T) {
			h, session, task, requirements := remoteReviewHarness(t, nil)
			t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
			args := []string{"codex", "--task", task.TaskID, "--run-id", "remote-run", "--batch-id", "remote-batch", "--requirements-file", requirements, h.repo, h.base, h.head, "PMQA", "Frozen remote task"}
			if code, _, stderr := captureRun(t, args); code != 0 {
				t.Fatalf("first review: %d %s", code, stderr)
			}
			ids := []string{task.TaskID}
			writeServerReceipt(t, filepath.Join(h.root, "server"), "remote-run", tasks(ids))
			raw, err := session.Project.ReviewResource(t.Context(), "runs", "remote-run")
			testassert.NoErr(t, err, "the run resource failed")
			var state struct {
				RunID string `json:"run_id"`
			}
			err = json.Unmarshal(raw, &state)
			testassert.False(t, err != nil || state.RunID != "remote-run", "run resource: %s %v", raw, err)
			testassert.NoErr(t, os.Remove(h.argvLog))
			want := config.Text("board.review_run_compacted", "remote-run")
			if !slices.Equal(tasks(ids), ids) {
				want = "invalid compaction receipt"
			}
			code, out, stderr := captureRun(t, args)
			testassert.False(t, code != 2 || out != "" || !strings.Contains(stderr, want), "retry: %d %q %s", code, out, stderr)
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(h.argvLog))), "the retry started a reviewer")
		})
	}
}

func writeServerReceipt(t *testing.T, data, run string, tasks []string) {
	t.Helper()
	var dbPath string
	err := filepath.WalkDir(data, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != board.ProjectStoreFilename {
			return err
		}
		s, err := board.OpenStore(path)
		if err != nil {
			return err
		}
		defer s.Close()
		var ok bool
		if err := s.Read(t.Context(), func(r *board.ReadTx) error {
			_, ok, err = r.ReadGroupDocument("00000000-review-archive-group", "runs/"+run+"/run.json")
			return err
		}); err != nil {
			return err
		}
		if ok {
			dbPath = path
			return filepath.SkipAll
		}
		return nil
	})
	testassert.False(t, err != nil || dbPath == "", "no board holds %s: %v", run, err)
	receipt := testkit.MarshalJSON(t, map[string]any{"schema": 1, "run_id": run, "task_ids": tasks, "files": []map[string]any{}, "compacted_at": "2026-11-27T00:00:00Z", "kander_version": "test"})
	s, err := board.OpenStore(dbPath)
	testassert.NoErr(t, err)
	defer s.Close()
	testassert.NoErr(t, s.Write(t.Context(), func(tx *board.Tx) error {
		return tx.PutGroupDocument("00000000-prune-group", "compactions/"+run+".json", receipt)
	}))
}

const fakeDevin = `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_DEVIN_ARGV"
cat > "$FAKE_DEVIN_STDIN"
printf '%s\n' 'DEVIN REPORT BODY'
exit 0
`

func TestDevinReviewUsesArgvInstructionWithoutDevinHome(t *testing.T) {
	root := t.TempDir()
	h := &reviewHarness{t: t, root: root, repo: filepath.Join(root, "repo"), tmp: filepath.Join(root, "tmp"), home: filepath.Join(root, "home")}
	for _, p := range []string{h.repo, h.tmp, h.home} {
		testassert.NoErr(t, os.Mkdir(p, 0o755))
	}
	h.fake = filepath.Join(root, "fake-devin")
	h.argvLog = filepath.Join(root, "argv.log")
	h.stdinLog = filepath.Join(root, "stdin.log")
	writeFake(t, h.fake, fakeDevin)
	gitRepo(t, h.repo, "init", "-q", "-b", "main")
	h.base = commitFile(t, h.repo, "a.txt", "base\n", "base")
	h.head = commitFile(t, h.repo, "b.txt", "head\n", "change")
	t.Setenv("GIT_CEILING_DIRECTORIES", root)
	t.Setenv("TMPDIR", h.tmp)
	setupLang(t, filepath.Join(root, "kander-config.json"))

	t.Setenv("HOME", h.home)
	t.Setenv("DEVIN_REVIEW_BIN", h.fake)
	t.Setenv("DEVIN_REVIEW_CHECK_INTERVAL_SECONDS", "1")
	t.Setenv("DEVIN_REVIEW_MAX_RUNTIME_SECONDS", "30")
	t.Setenv("FAKE_DEVIN_ARGV", h.argvLog)
	t.Setenv("FAKE_DEVIN_STDIN", h.stdinLog)

	code, out, err := h.review("devin", "PMQA", "confirm the change")
	testassert.Eq(t, code, 0, "devin review without ~/.devin code=%d err=%s", code, err)
	testassert.Contains(t, out, "DEVIN REPORT BODY", "out=%q err=%q", out, err)
	argv := strings.Split(strings.TrimRight(readFile(t, h.argvLog), "\n"), "\n")
	for _, want := range []string{"--print", "--permission-mode", "dangerous", "--"} {
		testassert.True(t, contains(argv, want), "argv missing %q: %v", want, argv)
	}
	testassert.True(t, contains(argv, "--respect-workspace-trust"), "argv missing trust flag: %v", argv)
	testassert.Contains(t, strings.Join(argv, "\n"), "task file at ", "instruction not in argv")
	testassert.NotContains(t, readFile(t, h.stdinLog), "task file at ", "stdin should not carry the instruction,")
	instruction := ""
	for _, arg := range argv {
		if strings.Contains(arg, "task file at ") {
			instruction = arg
		}
	}
	testassert.True(t, strings.HasSuffix(instruction, "follow it exactly."), "argv instruction carries extra text: %q", instruction)
}

func TestReclaimRetainsPlanFailuresAndOriginalAuthorsThroughCLI(t *testing.T) {
	h, root, _ := archiveHarness(t)
	ids := []string{"20260907-archive-test-task"}

	for _, id := range ids {
		dir := filepath.Join(root, "working", id)
		testassert.NoErr(t, os.MkdirAll(dir, 0700))
		text := "# Reclaim review\n\n- TYPE: Chore\n- SIZE: small\n- LANGUAGE: zh-CN\n- TASK_BRANCH: task\n- OWNER: codex\n- STARTED_AT: 2026-01-01 00:00\n\n## GOAL\n\nReview recovery\n\n## SUMMARY\n\nFixture delivery verified.\n"
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "spec.md"), []byte(text), 0600))
		testassert.NoErr(t, boardtest.PutTaskRaw(root, id, "working", text))
	}
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: fixture"}
	p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "reclaim-cycle", Author: "owner", Basis: "preserve review obligations through reclaim", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: ids, Base: h.base, TargetCommit: h.head, Requirements: requirements}}}
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
	oldPlan, err := boardtest.ReadReviewPlan(root, p.PlanID)
	testassert.NoErr(t, err)
	args := []string{"codex", "--task", ids[0], "--batch-id", "batch", "--run-id", "bad", h.repo, h.base, h.head, "PMQA", "reclaim goal"}
	t.Setenv("FAKE_CODEX_FAIL", "1")
	if code, _, _ := captureRun(t, args); code == 0 {
		t.Fatal("failed process passed")
	}
	t.Setenv("FAKE_CODEX_FAIL", "")
	failed, err := boardtest.ReadReviewRun(root, "bad")
	testassert.NoErr(t, err)
	f := board.ReviewFinding{ID: "PM-01", Tier: "medium", Text: "Potential defect", Evidence: "base.txt:1"}
	data, _ := json.Marshal(board.ReviewFindings{Findings: []board.ReviewFinding{f}, NonBlocking: []board.ReviewFinding{}})
	t.Setenv("FAKE_CODEX_REPORT", "```kander-findings\n"+string(data)+"\n```")
	args[6] = "pm"
	commandOK(t, args...)
	commandOK(t, "assign", h.repo, dispositionJSON(t, h, "assign", board.ReviewAssignment{RunID: "pm", BatchID: "batch", Author: "owner", Basis: "finding concerns the delivery", Items: map[string][]string{f.ID: {ids[0]}}}))
	run, err := boardtest.ReadReviewRun(root, "pm")
	testassert.NoErr(t, err)
	d := board.ReviewDisposition{RecordID: "old-author", RunID: "pm", FindingID: f.ID, BatchID: "batch", TaskID: ids[0], Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "confirmed", Basis: "Original author investigation"}
	s, err := boardtest.ReadSnapshot(root, ids[0])
	testassert.NoErr(t, err)
	commandOK(t, "disposition", h.repo, dispositionJSON(t, h, "old-author", d), itoa(int(s.Revision)))
	originalText, err := boardtest.ReadDocument(root, ids[0], "reviews/pm/dispositions/old-author.json")
	testassert.NoErr(t, err)
	original := []byte(originalText)
	for _, id := range ids {
		testassert.Eq(t, moveCard(id, "review", board.MoveOptions{}), 0, "move review failed")
	}
	testassert.Eq(t, moveCard(ids[0], "working", board.MoveOptions{Owner: "claude", Decision: "user-reclaim"}), 0, "supported reclaim failed")
	var progress board.ReviewProgress
	for _, id := range ids {
		out := commandOK(t, "progress", h.repo, id)
		testassert.NoErr(t, json.Unmarshal([]byte(out), &progress))
		testassert.False(t, progress.Status != "requirements-needed" || len(progress.RebindCycles) != 1, "new cycle not recoverable: %+v", progress)
		testassert.NotEq(t, moveCard(id, "done", board.MoveOptions{Result: "completed"}), 0, "changed cycle completed before requirements rebind")
	}
	reset := p
	reset.PlanID = "discard-failures"
	reset.Batches = []board.ReviewPlanBatch{{BatchID: "empty", TaskIDs: ids, Base: h.base, TargetCommit: h.head, Requirements: map[string]string{"PMQA": "N/A: reset", "Security": "N/A: reset"}}}
	if code, _, _ := captureRun(t, []string{"plan", h.repo, dispositionJSON(t, h, "reset", reset)}); code == 0 {
		t.Fatal("new plan dropped unresolved earlier cycle")
	}
	x := board.ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: oldPlan.Revision, RebindCycles: progress.RebindCycles, Author: "owner", Basis: "Explicit owner handoff; carry every existing obligation"}
	commandOK(t, "extend-plan", h.repo, dispositionJSON(t, h, "rebind", x))
	afterPlan, err := boardtest.ReadReviewPlan(root, p.PlanID)
	testassert.False(t, err != nil || !reflect.DeepEqual(afterPlan.Batches, oldPlan.Batches) || !reflect.DeepEqual(afterPlan.TaskIDs, oldPlan.TaskIDs) || afterPlan.Revision != oldPlan.Revision+1, "rebind changed obligations: %+v %v", afterPlan, err)
	x.ExpectedRevision = afterPlan.Revision
	if code, _, _ := captureRun(t, []string{"extend-plan", h.repo, dispositionJSON(t, h, "same-cycle", x)}); code == 0 {
		t.Fatal("same cycle rebind accepted")
	}
	for _, id := range ids {
		s, err = boardtest.ReadSnapshot(root, id)
		testassert.False(t, err != nil || s.Entry.State != "working", "rebind moved member: %+v %v", s.Entry, err)
		testassert.Contains(t, commandOK(t, "progress", h.repo, id), `"status": "pending"`)
	}
	s, err = boardtest.ReadSnapshot(root, ids[0])
	testassert.NoErr(t, err)
	oldAttempt := d
	oldAttempt.RecordID = "old-owner-again"
	oldAttempt.PreviousRecordID = d.RecordID
	if code, _, _ := captureRun(t, []string{"disposition", h.repo, dispositionJSON(t, h, "old-attempt", oldAttempt), itoa(int(s.Revision))}); code == 0 {
		t.Fatal("former owner wrote after handoff")
	}
	d.RecordID, d.PreviousRecordID, d.Author, d.Status, d.Basis = "new-author", "old-author", "claude", "rejected", "Successor independently verifies source and disproves initial claim"
	commandOK(t, "disposition", h.repo, dispositionJSON(t, h, "new-author", d), itoa(int(s.Revision)))
	v, err := boardtest.ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "owner", Roles: map[string]board.ReviewRoleConclusion{"PMQA": {RunID: "pm", PassedAt: h.head, Basis: "author evidence independently verified"}}}
	if code, _, _ := captureRun(t, []string{"close", h.repo, dispositionJSON(t, h, "close", r)}); code == 0 {
		t.Fatal("rebind discarded old failed run")
	}
	r.ResolvedFailures = map[string]string{"bad": "pm"}
	code, _, stderr := captureRun(t, []string{"close", h.repo, dispositionJSON(t, h, "close", r)})
	testassert.False(t, code == 0 || !strings.Contains(stderr, ids[0]) || !strings.Contains(stderr, "PMQA"), "the run of the old cycle closed the batch: %d %s", code, stderr)
	clean, _ := json.Marshal(board.ReviewFindings{Findings: []board.ReviewFinding{}, NonBlocking: []board.ReviewFinding{}})
	t.Setenv("FAKE_CODEX_REPORT", "```kander-findings\n"+string(clean)+"\n```")
	args[6] = "pm-new-cycle"
	commandOK(t, args...)
	commandOK(t, "assign", h.repo, dispositionJSON(t, h, "assign-new", board.ReviewAssignment{RunID: "pm-new-cycle", BatchID: "batch", Author: "owner", Basis: "no findings", Items: map[string][]string{}}))
	v, err = boardtest.ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r.ViewHash = board.ReviewViewDigest(v)
	r.ExpectedRevision = v.Batch.Revision
	r.Roles["PMQA"] = board.ReviewRoleConclusion{RunID: "pm-new-cycle", PassedAt: h.head, Basis: "the new cycle reviewed the delivery"}
	r.ResolvedFailures = map[string]string{"bad": "pm-new-cycle"}
	r.SupersededRuns = map[string]board.ReviewSupersededRun{"pm": {Replacement: "pm-new-cycle", Basis: "parallel run of the old cycle"}}
	commandOK(t, "close", h.repo, dispositionJSON(t, h, "close", r))
	for _, id := range ids {
		testassert.Eq(t, moveCard(id, "done", board.MoveOptions{Result: "completed"}), 0, "card cannot finish recovered cycle")
	}
	s, err = boardtest.ReadSnapshot(root, ids[0])
	testassert.NoErr(t, err)
	saved, err := boardtest.ReadDocument(root, ids[0], "reviews/pm/dispositions/old-author.json")
	testassert.False(t, err != nil || saved != string(original), "handoff rewrote original author's conclusion")
	afterFailure, err := boardtest.ReadReviewRun(root, "bad")
	testassert.False(t, err != nil || !reflect.DeepEqual(afterFailure, failed), "handoff rewrote failed run")
	problems := boardtest.CheckReviewGate(root, ids)
	testassert.False(t, len(problems) != 0, problems)
}

func TestEvidenceRemoteFullAndIncremental(t *testing.T) {
	h, session, task, requirements := remoteReviewHarness(t, nil)
	t.Setenv("HOME", h.home)
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	const path = "generated.js"
	large := strings.Repeat("a", 4<<20)
	generated := func(marker string) string { return large + marker + large[:3<<20] + "\n" }
	h.base = commitFile(t, h.repo, path, generated("before"), "generated base")
	h.head = commitFile(t, h.repo, path, generated("reviewed"), "generate again")
	args := []string{"codex", "--task", task.TaskID, "--run-id", "first", "--batch-id", "remote-batch", "--requirements-file", requirements}
	code, _, stderr := captureRun(t, append(args, h.repo, h.base, h.head, "PMQA", "Frozen remote task"))
	testassert.False(t, code != 0, "initial remote review: %d %s", code, stderr)
	store, err := newRemoteReviewStore(session)
	testassert.NoErr(t, err)
	readOriginal := func(run, name string) string {
		t.Helper()
		raw, err := session.Project.ReviewEvidence(t.Context(), run, "original", name)
		testassert.NoErr(t, err)
		var data []byte
		if err := json.Unmarshal(raw, &data); err != nil || len(data) == 0 {
			t.Fatalf("%s/%s was not uploaded: %v", run, name, err)
		}
		return string(data)
	}
	checkReview := func(run string) {
		t.Helper()
		status, err := store.Run(run)
		testassert.False(t, err != nil || status.ExecutionStatus != "ok" || status.LaunchStatus != "started" || !status.Published[task.TaskID], "reviewer did not finish after accepting artifacts: %+v (%v)", status, err)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(h.argvLog)), "reviewer did not run")
		readOriginal(run, "prompt.txt")
		readOriginal(run, config.ReviewContractFilename)
		evidence := readOriginal(run, "evidence.txt")
		testassert.CheckFalse(t, len(evidence) >= 64<<10, "evidence is %d bytes, want less than 64 KiB", len(evidence))
		testassert.CheckFalse(t, !strings.Contains(evidence, "M\t"+path+"\n") || strings.Contains(evidence, strings.Repeat("a", 64)) || strings.Contains(evidence, "=== PATCH ===") || strings.Contains(evidence, "=== FIX RANGE PATCH ==="), "evidence must list the generated file without including its diff")
	}
	checkReview("first")

	assignment := board.ReviewAssignment{RunID: "first", BatchID: "remote-batch", Author: "tester",
		Basis: "empty structured report", Items: map[string][]string{}}
	assignmentFile := writeEvidenceTestJSON(t, h.root, "assignment.json", assignment)
	testassert.NoErr(t, testassert.ErrOf3(remoteEvidenceAction(t.Context(), session, h.repo, "assign", assignmentFile, nil)))

	target := commitFile(t, h.repo, path, generated("fixed"), "fix generated line")
	advance := board.ReviewAdvance{PreviousTarget: h.head, Target: target, Reason: "fix generated line",
		Deliveries: map[string]string{target: task.TaskID}}
	advanceFile := writeEvidenceTestJSON(t, h.root, "advance.json", advance)
	testassert.NoErr(t, os.Remove(h.argvLog))
	args = []string{"codex", "--task", task.TaskID, "--run-id", "incremental", "--batch-id", "remote-batch",
		"--previous-run-id", "first", "--advance-file", advanceFile,
		h.repo, h.base, target, "PMQA", "Frozen remote task"}
	if code, _, stderr := captureRun(t, args); code != 0 {
		t.Fatalf("incremental remote review: %d %s", code, stderr)
	}
	checkReview("incremental")
}

func TestEvidenceRemoteArtifactLimitMatchesHandler(t *testing.T) {
	_, session, task, _ := remoteReviewHarness(t, nil)
	store, err := newRemoteReviewStore(session)
	testassert.NoErr(t, err)
	unlock, err := store.Lock("byte-limit")
	testassert.NoErr(t, err)
	defer unlock()
	input := board.ReviewInput{RunID: "byte-limit", BatchID: "byte-limit-batch", TaskIDs: []string{task.TaskID},
		Role: "PMQA", Reviewer: "codex", Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), ReportLanguage: "en"}
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: test"}
	originals := map[string][]byte{"task-context.md": []byte("test"), "review-context.md": []byte{}}
	_, fresh, err := store.Prepare(input, requirements, nil, originals, "test")
	testassert.False(t, err != nil || !fresh, "prepare: fresh=%v %v", fresh, err)
	payload := api.ReviewArtifact{Name: "evidence.txt", Data: []byte{}, Digest: strings.Repeat("0", 64)}
	empty := testkit.MarshalJSON(t, payload)

	size := (artifactRequestLimit - len(empty)) / 4 * 3
	testassert.NoErr(t, store.Artifact(input.RunID, "evidence.txt", make([]byte, size)), "service did not accept evidence at the request limit")

	payload.Data = make([]byte, size+3)
	payload.Digest = board.ReviewDigest(payload.Data)
	body, err := json.Marshal(payload)
	testassert.False(t, err != nil || len(body) <= artifactRequestLimit || len(body) > artifactRequestLimit+4, "fixture is %d bytes, not just beyond the mirror: %v", len(body), err)

	_, err = session.Project.ReviewRuntime(t.Context(), client.NewKey(), input.RunID, "artifact",
		json.RawMessage(body), &client.Claim{ReviewWriter: store.writers[input.RunID]})
	testassert.False(t, !api.IsCode(err, api.CodeInvalidRequest) || !strings.Contains(err.Error(), "request body is too large"), "request beyond the mirror was not rejected at the body boundary: %v", err)
}

func TestEvidenceRemoteOversizeFailsBeforeReviewLaunch(t *testing.T) {
	var artifactRequests atomic.Int32
	h, session, task, requirements := remoteReviewHarness(t, func(_ http.ResponseWriter, req *http.Request) bool {
		if strings.HasSuffix(req.URL.Path, "/artifact") {
			artifactRequests.Add(1)
		}
		return false
	})
	size := artifactRequestLimit/4*3 + 1
	message := filepath.Join(h.root, "message.txt")
	testassert.NoErr(t, os.WriteFile(message, []byte(strings.Repeat("m", size)), 0o600))
	gitRepo(t, h.repo, "commit", "--allow-empty", "--cleanup=verbatim", "-q", "-F", message)
	h.head = gitRepo(t, h.repo, "rev-parse", "HEAD")
	args := []string{"codex", "--task", task.TaskID, "--run-id", "oversized", "--batch-id", "oversized-batch",
		"--requirements-file", requirements, h.repo, h.base, h.head, "PMQA", "Frozen remote task"}
	code, _, stderr := captureRun(t, args)
	if code != 2 || artifactRequests.Load() != 2 || !strings.Contains(stderr, "Largest content source: COMMITS") ||
		!strings.Contains(stderr, "Narrow the review range, then retry with a new run ID") || strings.Contains(stderr, "-diff") {
		t.Fatalf("preflight: exit %d, %d requests, %s", code, artifactRequests.Load(), stderr)
	}
	testassert.ErrIs(t, testassert.ErrOf(os.Stat(h.argvLog)), os.ErrNotExist, "reviewer ran despite failed preflight")
	store, err := newRemoteReviewStore(session)
	testassert.NoErr(t, err)
	run, err := store.Run("oversized")
	testassert.NoErr(t, err)
	rawBytes := len(expectedRangeEvidence(t, reviewContext{root: h.repo, base: h.base, commit: h.head}))
	empty := testkit.MarshalJSON(t, api.ReviewArtifact{Name: "evidence.txt", Data: []byte{}, Digest: strings.Repeat("0", 64)})
	want := config.Text("review.artifact_request_too_large", "evidence.txt", rawBytes,
		len(empty)+base64.StdEncoding.EncodedLen(rawBytes), artifactRequestLimit, fmt.Sprintf("COMMITS (%d bytes)",
			len(evidenceTestGit(t, h.repo, "log", "--no-ext-diff", "--no-textconv", "--format=fuller", "--no-patch", h.base+".."+h.head))))
	testassert.False(t, run.FailureReason != want || !strings.Contains(stderr, want) || run.ExecutionStatus != "not_started", "wrong final diagnostic (%s): %s (want %s)", run.ExecutionStatus, run.FailureReason, want)
}

func writeEvidenceTestJSON(t *testing.T, dir, name string, value any) string {
	t.Helper()
	data := testkit.MarshalJSON(t, value)
	path := filepath.Join(dir, name)
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
	return path
}

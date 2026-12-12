//go:build unix

package review

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

func TestRemoteCombinedReviewUsesBoundCardScaleAndIndependentSettings(t *testing.T) {
	session, _, args, launches := remoteCombinedHarness(t, nil)
	setIndependentCombinedSettings(t)
	// Omit the explicit Agent. The small card has no pins and the task
	// argument is prose, so the card is the sole source of its actual size.
	if code, _, stderr := captureRun(t, args[1:]); code != 0 || launchCount(t, launches) != 1 {
		t.Fatalf("review: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	for _, id := range []string{"combined-pmqa", "combined-security"} {
		raw, err := session.Project.ReviewResource(t.Context(), "runs", id)
		if err != nil {
			t.Fatal(err)
		}
		var run board.ReviewRun
		if err := json.Unmarshal(raw, &run); err != nil {
			t.Fatal(err)
		}
		if run.Reviewer != "codex" || run.Model != "small-combined" || run.Effort != "medium" {
			t.Fatalf("%s: %+v", id, run)
		}
	}
	argv := readFile(t, os.Getenv("FAKE_CODEX_ARGV"))
	for _, want := range []string{"small-combined", `model_reasoning_effort="medium"`} {
		if !strings.Contains(argv, want) {
			t.Fatalf("argument %q missing: %s", want, argv)
		}
	}
	before, err := agentSettingsFor("claude", "PMQA", "small")
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{before.model, before.effort}; !reflect.DeepEqual(got, []string{"separate-pmqa", "low"}) {
		t.Fatalf("single-role settings = %v", got)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	var run board.ReviewRun
	if err := json.Unmarshal(raw, &run); err != nil {
		t.Fatal(err)
	}
	if run.ExecutionStatus != "interrupted" || run.Model != "small-combined" || launchCount(t, launches) != 0 {
		t.Fatalf("recovered run = %+v, launches = %d", run, launchCount(t, launches))
	}
}

func setIndependentCombinedSettings(t *testing.T) {
	t.Helper()
	cfg, err := config.LoadScope(false)
	if err != nil {
		t.Fatal(err)
	}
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
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
}

package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReviewModeSchema(t *testing.T) {
	cfg, err := Validate(minimalPayload(nil))
	if err != nil || ReviewModeFor(cfg, "large") != ReviewModeSeparate || ReviewModeFor(cfg, "small") != ReviewModeSeparate {
		t.Fatalf("missing key: %v %v", cfg.ReviewMode, err)
	}
	cfg, err = Validate(minimalPayload(map[string]any{"review_mode": map[string]any{"small": "combined"}}))
	if err != nil || ReviewModeFor(cfg, "large") != ReviewModeSeparate || ReviewModeFor(cfg, "small") != ReviewModeCombined {
		t.Fatalf("small combined: %v %v", cfg.ReviewMode, err)
	}
	for _, value := range []any{"combined", map[string]any{"large": "merged"}, map[string]any{"small": true}} {
		if _, err := Validate(minimalPayload(map[string]any{"review_mode": value})); err == nil || !strings.Contains(err.Error(), "review_mode") {
			t.Fatalf("accepted %v: %v", value, err)
		}
	}
	// A scale this version does not know is ignored and reported, never refused.
	cfg, err = Validate(minimalPayload(map[string]any{"review_mode": map[string]any{"large": "combined", "huge": "combined"}}))
	if err != nil || ReviewModeFor(cfg, "large") != ReviewModeCombined {
		t.Fatalf("unknown scale: %v %v", cfg.ReviewMode, err)
	}
	if !slices.ContainsFunc(cfg.Ignored, func(item Ignored) bool { return item.PathString() == "review_mode.huge" }) {
		t.Fatalf("ignored=%v", cfg.Ignored)
	}
	if ReviewModeFor(nil, "large") != ReviewModeSeparate {
		t.Fatal("nil config is not separate")
	}
}

func TestRepairWritesReviewMode(t *testing.T) {
	for _, tc := range []struct{ file, large, small string }{
		{`{"language":"en"}`, ReviewModeSeparate, ReviewModeSeparate},
		{`{"language":"en","review_mode":{"large":"merged"}}`, ReviewModeSeparate, ReviewModeSeparate},
		{`{"language":"en","review_mode":{"large":"combined","small":"separate"}}`, ReviewModeCombined, ReviewModeSeparate},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		t.Setenv(EnvConfig, path)
		if err := os.WriteFile(path, []byte(tc.file), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Repair(nil); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), `"review_mode"`) {
			t.Fatalf("%s: saved %s %v", tc.file, data, err)
		}
		saved, err := Load(false)
		if err != nil || ReviewModeFor(saved, "large") != tc.large || ReviewModeFor(saved, "small") != tc.small {
			t.Fatalf("%s: saved %v %v", tc.file, saved.ReviewMode, err)
		}
	}
}

func TestReviewModeOverlayFormatAndPolicy(t *testing.T) {
	setupHome(t)
	scope := DefaultConfig()
	scope.WelcomeComplete = true
	merged, err := MergeScopeAndOverlay(scope, map[string]any{"review_mode": map[string]any{"large": "combined"}})
	if err != nil || ReviewModeFor(merged, "large") != ReviewModeCombined || ReviewModeFor(merged, "small") != ReviewModeSeparate || ReviewModeFor(scope, "large") != ReviewModeSeparate {
		t.Fatalf("overlay: %v %v", merged.ReviewMode, err)
	}
	lines, err := FormatConfigLines(merged, "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{Text("config.review_mode") + " " + Text("config.large") + ": combined", Text("config.review_mode") + " " + Text("config.small") + ": separate"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("format missing %q:\n%s", want, joined)
		}
	}
	if slices.Contains(PolicyKeys, "review_mode") {
		t.Fatal("review_mode is a project policy key")
	}
	if _, problems := parsePolicyValues([]byte(`{"git":{"branch_mode":"main-develop"},"review_stages":{"large":{"PMQA":"auto","Security":"auto"},"small":{"PMQA":"auto","Security":"auto"}},"agent_language":"en","issue":{"result_on_done":"auto"},"review_mode":{"large":"combined"}}`)); !slices.Contains(problems.Unknown, "review_mode") {
		t.Fatalf("policy accepted review_mode: %+v", problems)
	}
}

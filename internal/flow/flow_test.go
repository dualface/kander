package flow

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestBuildChartPerScale(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.KanbanAgents["frontier"], cfg.KanbanAgents["hard"] = "claude", "claude"
	cfg.KanbanAgents["standard"], cfg.KanbanAgents["routine"] = "codex", "codex"
	cfg.Models.Kanban["claude"] = map[string]string{
		"frontier_model": "frontier-model", "frontier_effort": "max",
		"hard_model": "hard-model", "hard_effort": "high",
		"model": "legacy-large",
	}
	cfg.Models.Kanban["codex"] = map[string]string{
		"standard_model": "standard-model", "standard_effort": "medium",
		"routine_model": "routine-model", "routine_effort": "low",
		"model": "legacy-small",
	}
	cfg.Reviewers["large"]["PMQA"], cfg.Reviewers["large"]["Security"] = "claude", "codex"
	cfg.Reviewers["small"]["PMQA"], cfg.Reviewers["small"]["Security"] = "claude", "codex"
	cfg.Models.ReviewRoles["PMQA"] = map[string]string{"large_model": "pm-large", "large_effort": "xhigh", "model": "pm-model"}
	cfg.Models.ReviewRoles["Security"] = map[string]string{}
	cfg.Models.Review["codex"] = map[string]string{"model": "qa-fallback", "effort": "low"}
	cfg.ReviewStages = map[string]map[string]string{
		"large": {"PMQA": "required", "Security": "skip"},
		"small": {"PMQA": "required", "Security": "skip"},
	}
	before := config.Clone(cfg)

	large := BuildChart(cfg, "large")
	if large.Scale != "large" {
		t.Fatalf("%+v", large)
	}
	wantLarge := []Node{
		{Tier: "frontier", Model: "frontier-model", Effort: "max"},
		{Tier: "hard", Model: "hard-model", Effort: "high"},
		{Tier: "standard", Model: "standard-model", Effort: "medium"},
		{Tier: "routine", Model: "routine-model", Effort: "low"},
	}
	if !reflect.DeepEqual(large.Executions, wantLarge) {
		t.Fatalf("large executions=%+v want %+v", large.Executions, wantLarge)
	}
	if len(large.Stages) != 2 || large.Stages[0].Name != StagePrimary || len(large.Stages[0].Nodes) != 1 ||
		large.Stages[1].Name != StageSecurity || len(large.Stages[1].Nodes) != 0 {
		t.Fatalf("large stages=%+v", large.Stages)
	}
	if large.Stages[0].Nodes[0] != (Node{Role: "PMQA", Mode: "required", Model: "pm-large", Effort: "xhigh"}) {
		t.Fatalf("PMQA=%+v", large.Stages[0].Nodes[0])
	}

	small := BuildChart(cfg, "small")
	wantSmall := []Node{
		{Tier: "standard", Model: "standard-model", Effort: "medium"},
		{Tier: "routine", Model: "routine-model", Effort: "low"},
	}
	if !reflect.DeepEqual(small.Executions, wantSmall) {
		t.Fatalf("small executions=%+v want %+v", small.Executions, wantSmall)
	}
	if small.Stages[0].Nodes[0].Model != "pm-model" {
		t.Fatalf("small PMQA falls back to shared model: %+v", small.Stages[0].Nodes[0])
	}

	if !reflect.DeepEqual(cfg, before) {
		t.Fatal("BuildChart mutated configuration")
	}
	charts := BuildCharts(cfg)
	if len(charts) != 2 || charts[0].Scale != "large" || charts[1].Scale != "small" {
		t.Fatalf("%+v", charts)
	}
}

func TestBuildChartReviewModes(t *testing.T) {
	same := func(modes map[string]string) map[string]map[string]string {
		return map[string]map[string]string{"large": modes, "small": modes}
	}
	for _, tc := range []struct {
		name  string
		modes map[string]map[string]string
		roles [2][]string
	}{
		{"all skipped", same(map[string]string{"PMQA": "skip", "Security": "skip"}), [2][]string{nil, nil}},
		{"both stages", same(map[string]string{"PMQA": "auto", "Security": "required"}), [2][]string{{"PMQA"}, {"Security"}}},
		{"self", same(map[string]string{"PMQA": "self", "Security": "self"}), [2][]string{{"PMQA"}, {"Security"}}},
		{"second only", same(map[string]string{"PMQA": "skip", "Security": "required"}), [2][]string{nil, {"Security"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.ReviewStages = tc.modes
			got := BuildChart(cfg, "large")
			if len(got.Stages) != 2 || got.Stages[0].Name != StagePrimary || got.Stages[1].Name != StageSecurity {
				t.Fatalf("stages=%+v", got.Stages)
			}
			for i, stage := range got.Stages {
				var roles []string
				for _, node := range stage.Nodes {
					roles = append(roles, node.Role)
				}
				if !reflect.DeepEqual(roles, tc.roles[i]) {
					t.Fatalf("stage %d roles=%v want %v", i, roles, tc.roles[i])
				}
			}
		})
	}
}

func TestBuildChartSelfReviewCarriesNoReviewerModel(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Models.ReviewRoles["PMQA"] = map[string]string{"large_model": "pm-large", "large_effort": "high"}
	cfg.ReviewStages["large"] = map[string]string{"PMQA": "self", "Security": "auto"}
	got := BuildChart(cfg, "large")
	if len(got.Stages[0].Nodes) != 1 || got.Stages[0].Nodes[0] != (Node{Role: "PMQA", Mode: "self"}) {
		t.Fatalf("self node=%+v", got.Stages[0].Nodes)
	}
	if len(got.Stages[1].Nodes) != 1 || got.Stages[1].Nodes[0].Mode != "auto" {
		t.Fatalf("security node=%+v", got.Stages[1].Nodes)
	}
}

func TestEmptyModelsRetainCLIDefaultSemantics(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Models.Kanban = map[string]map[string]string{}
	cfg.Models.Review = map[string]map[string]string{}
	cfg.Models.ReviewRoles = map[string]map[string]string{}
	cfg.ReviewStages["large"]["PMQA"] = "required"
	cfg.ReviewStages["large"]["Security"] = "skip"
	got := BuildChart(cfg, "large")
	if len(got.Executions) != 4 {
		t.Fatalf("executions=%+v", got.Executions)
	}
	for _, exec := range got.Executions {
		if exec.Model != "" || exec.Effort != "" {
			t.Fatalf("execution=%+v", exec)
		}
	}
	if len(got.Stages) != 2 || len(got.Stages[0].Nodes) != 1 || got.Stages[0].Nodes[0].Model != "" {
		t.Fatalf("review=%+v", got.Stages)
	}
}

func TestBuildChartCombinedReview(t *testing.T) {
	base := func() *config.Config {
		cfg := config.DefaultConfig()
		cfg.ReviewMode["large"] = config.ReviewModeCombined
		cfg.Reviewers["large"]["PMQA"], cfg.Reviewers["large"]["Security"] = "claude", "claude"
		cfg.ReviewStages["large"] = map[string]string{"PMQA": "required", "Security": "required"}
		cfg.Models.ReviewRoles["PMQA"] = map[string]string{"large_model": "pm-large"}
		cfg.Models.ReviewRoles["Security"] = map[string]string{"large_model": "sec-large"}
		return cfg
	}
	got := BuildChart(base(), "large")
	if len(got.Stages) != 1 || got.Stages[0].Name != StageCombined || len(got.Stages[0].Nodes) != 1 {
		t.Fatalf("stages=%+v", got.Stages)
	}
	if node := got.Stages[0].Nodes[0]; node.Role != CombinedRole || node.Mode != "required" || node.Model != "pm-large" {
		t.Fatalf("node=%+v", node)
	}
	independent := base()
	independent.Reviewers["large"]["Security"] = "grok"
	independent.CombinedReview = map[string]map[string]string{
		"large": {"agent": "codex", "model": "combined-model", "effort": "medium"},
	}
	stages := BuildChart(independent, "large").Stages
	want := Node{Role: CombinedRole, Mode: "required", Model: "combined-model", Effort: "medium"}
	if len(stages) != 1 || len(stages[0].Nodes) != 1 || stages[0].Nodes[0] != want {
		t.Fatalf("combined preview = %+v, want %+v", stages, want)
	}
	independent.ReviewStages["large"]["Security"] = "skip"
	single := BuildChart(independent, "large").Stages
	want.Role = "PMQA"
	if len(single) != 2 || len(single[0].Nodes) != 1 || single[0].Nodes[0] != want || len(single[1].Nodes) != 0 {
		t.Fatalf("single review preview = %+v, want %+v", single, want)
	}
	shareDir := t.TempDir()
	agentsDir := filepath.Join(shareDir, config.AgentDefinitionsDirName)
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatalf("mkdir agents dir: %v", err)
	}
	testkit.WriteConfig(t, filepath.Join(agentsDir, "revieweffort.json"), map[string]any{
		"schema_version": 2,
		"name":           "revieweffort",
		"display_name":   "Review Effort",
		"path":           "revieweffort-bin",
		"args": map[string]any{
			"start":  []string{"--model", "{model}"},
			"resume": []string{"--resume", "{session}"},
			"review": []string{"--review", "--model", "{model}", "--effort", "{effort}", "{instruction}"},
		},
		"session": map[string]any{"mode": "generated"},
		"review": map[string]any{
			"cwd":         "root",
			"output_name": "out.txt",
			"stdin":       "none",
			"output":      map[string]any{"source": "stdout", "parse": "raw"},
		},
	})
	prevAgentDirs := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Root: shareDir, Path: agentsDir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prevAgentDirs
		config.ReloadAgentDefinitions()
	})
	if config.AgentSupportsEffort("revieweffort") {
		t.Fatal("revieweffort must not report execution effort support")
	}
	reviewOnly := base()
	delete(reviewOnly.Models.Review, "revieweffort")
	reviewOnly.Reviewers["large"]["Security"] = "grok"
	reviewOnly.CombinedReview = map[string]map[string]string{
		"large": {"agent": "revieweffort", "model": "review-only-model", "effort": "high"},
	}
	reviewOnlyStages := BuildChart(reviewOnly, "large").Stages
	wantReviewOnly := Node{Role: CombinedRole, Mode: "required", Model: "review-only-model", Effort: "high"}
	if len(reviewOnlyStages) != 1 || len(reviewOnlyStages[0].Nodes) != 1 || reviewOnlyStages[0].Nodes[0] != wantReviewOnly {
		t.Fatalf("review-only effort combined preview = %+v, want %+v", reviewOnlyStages, wantReviewOnly)
	}
	auto := base()
	auto.ReviewStages["large"]["Security"] = "auto"
	if node := BuildChart(auto, "large").Stages[0].Nodes[0]; node.Mode != "auto" {
		t.Fatalf("auto node=%+v", node)
	}
	if small := BuildChart(base(), "small"); len(small.Stages) != 2 {
		t.Fatalf("small stages=%+v", small.Stages)
	}
	for name, change := range map[string]func(*config.Config){
		"separate":          func(cfg *config.Config) { cfg.ReviewMode["large"] = config.ReviewModeSeparate },
		"security skipped":  func(cfg *config.Config) { cfg.ReviewStages["large"]["Security"] = "skip" },
		"security self":     func(cfg *config.Config) { cfg.ReviewStages["large"]["Security"] = "self" },
		"pmqa self":         func(cfg *config.Config) { cfg.ReviewStages["large"]["PMQA"] = "self" },
		"pmqa skipped":      func(cfg *config.Config) { cfg.ReviewStages["large"]["PMQA"] = "skip" },
		"different reviews": func(cfg *config.Config) { cfg.Reviewers["large"]["Security"] = "codex" },
	} {
		cfg := base()
		change(cfg)
		if stages := BuildChart(cfg, "large").Stages; len(stages) != 2 || stages[0].Name != StagePrimary {
			t.Fatalf("%s: stages=%+v", name, stages)
		}
	}
}

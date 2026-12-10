package review

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

const (
	baselineBase     = "1111111111111111111111111111111111111111"
	baselineReviewed = "2222222222222222222222222222222222222222"
	baselineCommit   = "3333333333333333333333333333333333333333"
)

// contractVariants builds the contract inputs the baseline files cover: a full
// PMQA review, and an incremental Security review with a report language.
func contractVariants(t *testing.T, agent string) map[string]reviewContext {
	t.Helper()
	settings, err := agentSettingsFor(agent, "PMQA", "large")
	if err != nil {
		t.Fatal(err)
	}
	return map[string]reviewContext{
		"full-PMQA": {agent: agent, settings: settings, role: "PMQA", base: baselineBase, commit: baselineCommit},
		"incremental-Security-zh": {
			agent: agent, settings: settings, role: "Security", base: baselineBase, commit: baselineCommit,
			reviewed: baselineReviewed, reportLanguage: "zh-CN",
		},
	}
}

func isolateBuiltinConfig(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing.json"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
}

// writeUserConfig writes a scope configuration whose agents section is agents.
func writeUserConfig(t *testing.T, agents map[string]any) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["agents"] = agents
	if data, err = json.Marshal(doc); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// jsonObjectOf converts a definition part to the generic form a configuration file holds.
func jsonObjectOf(t *testing.T, value any) map[string]any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func installGlobalAgentDefs(t *testing.T, defs map[string]map[string]any) {
	t.Helper()
	dir := t.TempDir()
	for name, doc := range defs {
		doc["schema_version"] = 2
		doc["name"] = name
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Path: dir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
}

// clonedAgentDef clones a built-in agent definition as a JSON object for global override tests.
func clonedAgentDef(t *testing.T, agent string, mutate func(doc map[string]any)) map[string]any {
	t.Helper()
	doc := jsonObjectOf(t, config.AgentFor(agent))
	if mutate != nil {
		mutate(doc)
	}
	return doc
}

func TestBuiltinReviewContractsMatchBaseline(t *testing.T) {
	isolateBuiltinConfig(t)
	dir := filepath.Join("testdata", "review-contract")
	agents := config.ReviewAgentNames()
	files, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2*len(agents) {
		t.Fatalf("%d baseline files for %d built-in reviewers", len(files), len(agents))
	}
	for _, agent := range agents {
		for variant, ctx := range contractVariants(t, agent) {
			want, err := os.ReadFile(filepath.Join(dir, agent+"-"+variant+".md"))
			if err != nil {
				t.Fatal(err)
			}
			if got := mustBuildContract(t, ctx); got != string(want) {
				t.Errorf("%s %s: the review contract differs from the baseline", agent, variant)
			}
		}
	}
}

func TestGlobalReviewOverrideHonorsLastMessageReport(t *testing.T) {
	isolateBuiltinConfig(t)
	claudeOverride := clonedAgentDef(t, "claude", func(doc map[string]any) {
		rev := doc["review"].(map[string]any)
		rev["inspection"] = "Inspect read-only, as the user wrote."
	})
	codexOverride := clonedAgentDef(t, "codex", func(doc map[string]any) {
		rev := doc["review"].(map[string]any)
		rev["last_message_report"] = true
	})
	customNoContract := clonedAgentDef(t, "claude", func(doc map[string]any) {
		doc["path"] = "sh"
		rev := doc["review"].(map[string]any)
		rev["last_message_report"] = false
	})
	installGlobalAgentDefs(t, map[string]map[string]any{
		"claude":     claudeOverride,
		"codex":      codexOverride,
		"myreviewer": customNoContract,
	})
	marker := mustLastMessageContract(t)
	claudeCtx := contractVariants(t, "claude")["full-PMQA"]
	if !strings.Contains(claudeCtx.settings.inspectionRules, "as the user wrote") {
		t.Fatalf("the global review definition was not applied: %q", claudeCtx.settings.inspectionRules)
	}
	if !strings.Contains(mustBuildContract(t, claudeCtx), marker) {
		t.Fatal("overriding claude review dropped the output contract")
	}
	if !strings.Contains(mustBuildContract(t, contractVariants(t, "codex")["full-PMQA"]), marker) {
		t.Fatal("global last_message_report=true did not add the output contract to codex")
	}
	if config.ReviewLastMessageReport("myreviewer") {
		t.Fatal("myreviewer with last_message_report=false reported true")
	}
	if strings.Contains(mustBuildContract(t, contractVariants(t, "myreviewer")["full-PMQA"]), marker) {
		t.Fatal("myreviewer with last_message_report=false got the output contract")
	}
}

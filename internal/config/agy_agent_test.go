package config

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAgyIsAnExecutionAndReviewAgent(t *testing.T) {
	setupHome(t)
	if !contains(ExecutionAgents, "agy") || !HasReviewTemplate("agy") {
		t.Fatal("agy missing")
	}
	if ExecutionAgents[len(ExecutionAgents)-1] != "agy" {
		t.Fatalf("agy must be listed last: %v", ExecutionAgents)
	}
	if AgentExecutableName("agy") != "agy" || AgentDisplayName("agy") != "Antigravity CLI" {
		t.Fatal(AgentExecutableName("agy"), AgentDisplayName("agy"))
	}
	spec, ok := RulesSpec("agy")
	if !ok || spec.Global != ".gemini/AGENTS.md" || spec.Project != "AGENTS.md" || spec.Integration != "markdown-reference" {
		t.Fatalf("%+v %v", spec, ok)
	}
	d := AgentFor("agy")
	if d.ProcessName != "agy" || d.Session.Mode != "hook:agy-transcript" || d.Session.Discovery != nil {
		t.Fatalf("%+v session=%+v", d, d.Session)
	}
	if d.ExitCommand != "/exit" {
		t.Fatalf("exit_command=%v", d.ExitCommand)
	}
	if d.PromptDelivery == nil || d.PromptDelivery.Mode != "argv" {
		t.Fatalf("prompt_delivery=%+v", d.PromptDelivery)
	}
	if d.Review == nil || d.Review.HomePolicy != "optional" || d.Review.HomeEnv != "" || d.Review.Stdin != "none" || d.Review.OutputName != "output.json" || !d.Review.SnapshotSpec {
		t.Fatalf("review=%+v", d.Review)
	}
}

func TestAgyDefaultModelsAndEfforts(t *testing.T) {
	cfg := DefaultConfig()
	kanban := cfg.Models.Kanban["agy"]
	if kanban["hard_model"] != "gemini-4-neon" || kanban["frontier_model"] != "gemini-4-neon" ||
		kanban["standard_model"] != "gemini-4-neon" || kanban["routine_model"] != "gemini-4-neon" || kanban["model"] != "" ||
		kanban["hard_effort"] != "high" || kanban["frontier_effort"] != "high" ||
		kanban["standard_effort"] != "medium" || kanban["routine_effort"] != "medium" {
		t.Fatalf("kanban=%v", kanban)
	}
	for name, models := range map[string]map[string]string{"review": cfg.Models.Review["agy"], "chat": cfg.Models.Chat["agy"]} {
		if models["model"] != "gemini-4-neon" || models["effort"] != "high" {
			t.Fatalf("%s=%v", name, models)
		}
	}
}

func TestAgyConfigDirIsIgnoredAsMisplaced(t *testing.T) {
	got, err := agentHostEntries(map[string]any{"agy": map[string]any{"config_dir": filepath.Join(t.TempDir(), "agy")}})
	if err != nil {
		t.Fatalf("valid fixed config_dir should not block load: %v", err)
	}
	if got["agy"].ConfigDir != "" {
		t.Fatalf("fixed agy config_dir should be ignored: %+v", got["agy"])
	}
}

func TestAgyArgvExpansion(t *testing.T) {
	d := AgentFor("agy")
	wantSettings := map[string]any{"trustedWorkspaces": []any{"{cwd}"}}
	if !reflect.DeepEqual(d.SessionSettings, wantSettings) {
		t.Fatalf("session_settings=%#v, want %#v", d.SessionSettings, wantSettings)
	}
	const settingsFile = "/tmp/client/launch-settings/task-abc.json"
	if got := strings.Join(ExpandAgentArgs(d.Args.Start, AgentArgValues{Model: "m1", Effort: "high", SessionSettings: settingsFile}), " "); got != "--model m1 --effort high --dangerously-skip-permissions --settings "+settingsFile+" --prompt-interactive" {
		t.Fatalf("start with settings=%q", got)
	}
	if got := strings.Join(ExpandAgentArgs(d.Args.Resume, AgentArgValues{Model: "m1", Effort: "high", Session: "conv-1", SessionSettings: settingsFile}), " "); got != "--conversation conv-1 --model m1 --effort high --dangerously-skip-permissions --settings "+settingsFile+" --prompt-interactive" {
		t.Fatalf("resume with settings=%q", got)
	}
	// An empty settings path drops --settings together with its placeholder.
	if got := strings.Join(ExpandAgentArgs(d.Args.Start, AgentArgValues{Model: "m1", Effort: "high"}), " "); got != "--model m1 --effort high --dangerously-skip-permissions --prompt-interactive" {
		t.Fatalf("start=%q", got)
	}
	if got := strings.Join(ExpandAgentArgs(d.Args.Resume, AgentArgValues{Model: "m1", Effort: "high", Session: "conv-1"}), " "); got != "--conversation conv-1 --model m1 --effort high --dangerously-skip-permissions --prompt-interactive" {
		t.Fatalf("resume=%q", got)
	}
	// An empty model drops its flag, so agy keeps its own default model.
	if got := strings.Join(ExpandAgentArgs(d.Args.Start, AgentArgValues{Effort: "high", SessionSettings: settingsFile}), " "); got != "--effort high --dangerously-skip-permissions --settings "+settingsFile+" --prompt-interactive" {
		t.Fatalf("start without a model=%q", got)
	}
}

// Accepting {rules_dir} in args.review and refusing it in review.env are
// covered by TestReviewTemplateValidation; the prompt file templates are not.
func TestReviewPromptFilesRefuseTheRulesDirPlaceholder(t *testing.T) {
	if contains(ReviewPromptFilePlaceholders(), "rules_dir") {
		t.Fatal("rules_dir must not reach review.prompt_files")
	}
}

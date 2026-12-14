package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestAgyIsAnExecutionAndReviewAgent(t *testing.T) {
	setupHome(t)
	testassert.False(t, !contains(ExecutionAgents, "agy") || !HasReviewTemplate("agy"), "agy missing")
	testassert.Eq(t, ExecutionAgents[len(ExecutionAgents)-1], "agy", "agy must be listed last: %v", ExecutionAgents)
	if AgentExecutableName("agy") != "agy" || AgentDisplayName("agy") != "Antigravity CLI" {
		t.Fatal(AgentExecutableName("agy"), AgentDisplayName("agy"))
	}
	spec, ok := RulesSpec("agy")
	testassert.False(t, !ok || spec.Global != ".gemini/AGENTS.md" || spec.Project != "AGENTS.md" || spec.Integration != "markdown-reference", "%+v %v", spec, ok)
	d := AgentFor("agy")
	testassert.False(t, d.ProcessName != "agy" || d.Session.Mode != "hook:agy-transcript" || d.Session.Discovery != nil, "%+v session=%+v", d, d.Session)
	testassert.Eq(t, d.ExitCommand, "/exit", "exit_command=%v", d.ExitCommand)
	testassert.False(t, d.PromptDelivery == nil || d.PromptDelivery.Mode != "argv", "prompt_delivery=%+v", d.PromptDelivery)
	testassert.False(t, d.Review == nil || d.Review.HomePolicy != "optional" || d.Review.HomeEnv != "" || d.Review.Stdin != "none" || d.Review.OutputName != "output.json" || !d.Review.SnapshotSpec, "review=%+v", d.Review)
}

func TestAgyDefaultModelsAndEfforts(t *testing.T) {
	cfg := DefaultConfig()
	kanban := cfg.Models.Kanban["agy"]
	testassert.False(t, kanban["hard_model"] != "gemini-4-neon" || kanban["frontier_model"] != "gemini-4-neon" ||
		kanban["standard_model"] != "gemini-4-neon" || kanban["routine_model"] != "gemini-4-neon" || kanban["model"] != "" ||
		kanban["hard_effort"] != "high" || kanban["frontier_effort"] != "high" ||
		kanban["standard_effort"] != "medium" || kanban["routine_effort"] != "medium", "kanban=%v", kanban)
	for name, models := range map[string]map[string]string{"review": cfg.Models.Review["agy"], "chat": cfg.Models.Chat["agy"]} {
		testassert.False(t, models["model"] != "gemini-4-neon" || models["effort"] != "high", "%s=%v", name, models)
	}
}

func TestAgyConfigDirIsIgnoredAsMisplaced(t *testing.T) {
	got, err := agentHostEntries(map[string]any{"agy": map[string]any{"config_dir": filepath.Join(t.TempDir(), "agy")}})
	testassert.NoErr(t, err, "valid fixed config_dir should not block load")
	if got["agy"].ConfigDir != "" {
		t.Fatalf("fixed agy config_dir should be ignored: %+v", got["agy"])
	}
}

func TestAgyArgvExpansion(t *testing.T) {
	d := AgentFor("agy")
	wantSettings := map[string]any{"trustedWorkspaces": []any{"{cwd}"}}
	testassert.DeepEq(t, d.SessionSettings, wantSettings, "session_settings=%#v, want %#v", d.SessionSettings, wantSettings)
	const settingsFile = "/tmp/client/launch-settings/task-abc.json"
	testassert.Eq(t, strings.Join(ExpandAgentArgs(d.Args.Start, AgentArgValues{Model: "m1", Effort: "high", SessionSettings: settingsFile}), " "), "--model m1 --effort high --dangerously-skip-permissions --settings "+settingsFile+" --prompt-interactive", "start with settings")
	testassert.Eq(t, strings.Join(ExpandAgentArgs(d.Args.Resume, AgentArgValues{Model: "m1", Effort: "high", Session: "conv-1", SessionSettings: settingsFile}), " "), "--conversation conv-1 --model m1 --effort high --dangerously-skip-permissions --settings "+settingsFile+" --prompt-interactive", "resume with settings")
	testassert.Eq(t, // An empty settings path drops --settings together with its placeholder.
		strings.Join(ExpandAgentArgs(d.Args.Start, AgentArgValues{Model: "m1", Effort: "high"}), " "), "--model m1 --effort high --dangerously-skip-permissions --prompt-interactive", "start")
	testassert.Eq(t, strings.Join(ExpandAgentArgs(d.Args.Resume, AgentArgValues{Model: "m1", Effort: "high", Session: "conv-1"}), " "), "--conversation conv-1 --model m1 --effort high --dangerously-skip-permissions --prompt-interactive", "resume")
	testassert.Eq(t, // An empty model drops its flag, so agy keeps its own default model.
		strings.Join(ExpandAgentArgs(d.Args.Start, AgentArgValues{Effort: "high", SessionSettings: settingsFile}), " "), "--effort high --dangerously-skip-permissions --settings "+settingsFile+" --prompt-interactive", "start without a model")
}

// Accepting {rules_dir} in args.review and refusing it in review.env are
// covered by TestReviewTemplateValidation; the prompt file templates are not.
func TestReviewPromptFilesRefuseTheRulesDirPlaceholder(t *testing.T) {
	testassert.False(t, contains(ReviewPromptFilePlaceholders(), "rules_dir"), "rules_dir must not reach review.prompt_files")
}

func TestCodexTrustDialogHasRepositoryRootRemedy(t *testing.T) {
	definition := AgentFor("codex")
	for _, rule := range definition.RenameDelivery.Blocked {
		if rule.Match == "Trust this folder?" {
			testassert.False(t, !strings.Contains(rule.Remedy, "repository root") || !strings.Contains(rule.Remedy, "Trust and continue") || !strings.Contains(rule.Remedy, "codex"), "remedy=%s", rule.Remedy)
			return
		}
	}
	t.Fatal("trust dialog rule missing")
}

func TestDroidIsAnExecutionAndReviewAgent(t *testing.T) {
	setupHome(t)
	testassert.False(t, !contains(ExecutionAgents, "droid") || !HasReviewTemplate("droid"), "droid missing")
	if AgentExecutableName("droid") != "droid" || AgentDisplayName("droid") != "Droid" {
		t.Fatal(AgentExecutableName("droid"), AgentDisplayName("droid"))
	}
	spec, ok := RulesSpec("droid")
	testassert.False(t, !ok || spec.Global != ".factory/AGENTS.md" || spec.Project != "AGENTS.md" || spec.Integration != "markdown-reference", "%+v %v", spec, ok)
	d := AgentFor("droid")
	testassert.False(t, d.ProcessName != "droid" || d.Session.Mode != "hook:droid-sessions" || d.Session.Discovery != nil, "%+v session=%+v", d, d.Session)
	testassert.Eq(t, d.ExitCommand, "/quit", "exit_command=%v", d.ExitCommand)
	testassert.False(t, d.Review == nil || d.Review.HomePolicy != "optional" || d.Review.HomeEnv != "" || d.Review.Stdin != "none" || d.Review.OutputName != "output.json", "review=%+v", d.Review)
	out := d.Review.Output
	testassert.False(t, out == nil || out.Parse != "json_field:result" || len(out.Success) != 3, "output=%+v", out)
}

func TestDroidPaneDeliveryDeclaresReadyAndTrustBlock(t *testing.T) {
	delivery := AgentFor("droid").PromptDelivery
	testassert.False(t, delivery == nil || delivery.Mode != "pane" || delivery.Ready == nil, "delivery=%+v", delivery)
	testassert.False(t, delivery.Ready.Match != "? for help" || delivery.Ready.TimeoutMS <= 0, "ready=%+v", delivery.Ready)
	testassert.False(t, // Accepting the trust dialog resets the session to Auto (Off), so a trust
		// prompt must fail the launch instead of being answered in the pane.
		len(delivery.Blocked) != 1 || delivery.Blocked[0].Match != "Trust this folder?" || strings.TrimSpace(delivery.Blocked[0].Reason) == "", "blocked=%+v", delivery.Blocked)
}

func TestDroidArgvCarriesNoModelOrEffort(t *testing.T) {
	d := AgentFor("droid")
	if got := ExpandAgentArgs(d.Args.Start, AgentArgValues{Model: "ignored", Effort: "high"}); strings.Join(got, " ") != "--auto high" {
		t.Fatalf("start=%q", got)
	}
	if got := ExpandAgentArgs(d.Args.Resume, AgentArgValues{Model: "ignored", Effort: "high", Session: "1a2b"}); strings.Join(got, " ") != "--auto high --resume 1a2b" {
		t.Fatalf("resume=%q", got)
	}
	// Interactive droid has no model or effort flag, and review leaves effort to
	// the model's own default.
	for _, args := range [][]string{d.Args.Start, d.Args.Resume, d.Args.Review} {
		testassert.NotContains(t, strings.Join(args, " "), "{effort}", "effort leaked into argv: %v", args)
	}
	review := strings.Join(d.Args.Review, " ")
	for _, banned := range []string{"--auto", "--skip-permissions-unsafe", "--session-id", "--fork"} {
		testassert.NotContains(t, review, banned, "review args must stay read-only and fresh: %v", d.Args.Review)
	}
	if got := ExpandAgentArgs(d.Args.Review, AgentArgValues{}); strings.Contains(strings.Join(got, " "), "--model") {
		t.Fatalf("empty review model must drop --model: %q", got)
	}
}

func TestDroidDefaultModelsStayEmpty(t *testing.T) {
	cfg := DefaultConfig()
	kanban := cfg.Models.Kanban["droid"]
	testassert.False(t, kanban["large_model"] != "" || kanban["small_model"] != "", "kanban=%v", kanban)
	testassert.NoKey(t, kanban, "large_effort", "droid must not gain effort keys: %v", kanban)
	testassert.False(t, cfg.Models.Review["droid"]["model"] != "" || cfg.Models.Chat["droid"]["model"] != "", "models=%v", cfg.Models)
}

func TestKimiIsAnExecutionAndReviewAgent(t *testing.T) {
	setupHome(t)
	testassert.False(t, !contains(ExecutionAgents, "kimi") || !HasReviewTemplate("kimi"), "kimi missing")
	testassert.Eq(t, AgentExecutableName("kimi"), "kimi", AgentExecutableName("kimi"))
	spec, ok := RulesSpec("kimi")
	testassert.False(t, !ok || spec.Global != ".kimi-code/AGENTS.md" || spec.Project != "AGENTS.md" || spec.Integration != "markdown-reference", "%+v %v", spec, ok)
	d := AgentFor("kimi")
	testassert.False(t, d.ProcessName != "kimi" || d.PromptDelivery == nil || d.PromptDelivery.Mode != "pane", "%+v", d)
	testassert.False(t, d.Session.Mode != "discovered" || d.Session.Discovery == nil, "session=%+v", d.Session)
	disc := d.Session.Discovery
	testassert.False(t, strings.Join(disc.Command, " ") != "{path} session list --json --all" ||
		disc.Format != "json" || disc.IDField != "id" ||
		len(disc.Match) != 1 || disc.Match[0].Field != "workDir" || disc.Match[0].Equals != "{cwd}", "discovery=%+v", disc)
	testassert.Eq(t, d.ExitCommand, "/exit", "exit_command=%v", d.ExitCommand)
	testassert.False(t, len(d.Args.Review) == 0 || d.Review == nil, "review definition=%+v", d)
	testassert.False(t, d.Review.HomePolicy != "optional" || d.Review.HomeEnv != "KIMI_CODE_HOME" ||
		d.Review.Stdin != "none" || d.Review.OutputName != "output.jsonl", "review=%+v", d.Review)
	joined := strings.Join(d.Args.Review, " ")
	for _, want := range []string{"--prompt", "{instruction}", "--output-format stream-json", "--agent-file {prompt_file:kimi-reviewer}", "--add-dir {runtime}"} {
		testassert.Contains(t, joined, want, "review args missing %q: %v", want, d.Args.Review)
	}
	for _, banned := range []string{"--auto", "--yolo", "--continue"} {
		if strings.Contains(joined, banned) {
			// kimi --prompt refuses --auto and --yolo; it approves tool calls on its own.
			t.Fatalf("review args must not carry --auto, --yolo, or resume: %v", d.Args.Review)
		}
	}
	testassert.False(t, len(d.Review.PromptFiles) != 1 || d.Review.PromptFiles[0].Name != "kimi-reviewer" || d.Review.PromptFiles[0].Path != "kimi-reviewer.md", "prompt_files=%+v", d.Review.PromptFiles)
	template := d.Review.PromptFiles[0].Template
	for _, want := range []string{"tools: [Read, Grep, Glob, Bash]", "disallowedTools", "Write", "Edit", "Agent", "AgentSwarm"} {
		testassert.Contains(t, template, want, "reviewer agent file missing %q", want)
	}
	out := d.Review.Output
	testassert.False(t, out == nil || out.Format != "ndjson" || out.Parse != "json_field:content" || out.Join == nil || *out.Join != "\n", "output=%+v", out)
	testassert.False(t, len(out.Select) != 2 || out.Select[0].JSONField != "role" || string(out.Select[0].Equals) != `"assistant"` ||
		out.Select[1].JSONField != "tool_calls" || out.Select[1].Absent == nil || !*out.Select[1].Absent, "select=%+v", out.Select)
	testassert.False(t, len(out.Success) != 1 || out.Success[0].JSONField != "type" || string(out.Success[0].Equals) != `"session.resume_hint"`, "success=%+v", out.Success)
}

func TestKimiPaneDeliveryDeclaresReadyAndTrustBlock(t *testing.T) {
	d := AgentFor("kimi")
	delivery := d.PromptDelivery
	testassert.False(t, delivery == nil || delivery.Mode != "pane" || delivery.Ready == nil, "delivery=%+v", delivery)
	testassert.False(t, delivery.Ready.Match != "context:" || delivery.Ready.TimeoutMS <= 0, "ready=%+v", delivery.Ready)
	testassert.False(t, len(delivery.Blocked) != 1 || delivery.Blocked[0].Match != "Trust this folder?" || strings.TrimSpace(delivery.Blocked[0].Reason) == "", "blocked=%+v", delivery.Blocked)
}

func TestKimiStartArgvOmitsEmptyModelAndNeverCarriesEffort(t *testing.T) {
	d := AgentFor("kimi")
	if got := ExpandAgentArgs(d.Args.Start, AgentArgValues{Model: "k2"}); strings.Join(got, " ") != "--auto --model k2" {
		t.Fatalf("start=%q", got)
	}
	if got := ExpandAgentArgs(d.Args.Resume, AgentArgValues{Model: "k2", Session: "ses_1"}); strings.Join(got, " ") != "--auto --model k2 --session ses_1" {
		t.Fatalf("resume=%q", got)
	}
	if got := ExpandAgentArgs(d.Args.Start, AgentArgValues{}); strings.Join(got, " ") != "--auto" {
		t.Fatalf("empty start=%q", got)
	}
	// Kimi has no effort flag: the placeholder must never reach start or resume argv.
	for _, args := range [][]string{d.Args.Start, d.Args.Resume, d.Args.Review} {
		testassert.NotContains(t, strings.Join(args, " "), "{effort}", "effort leaked into argv: %v", args)
	}
}

func TestKimiDefaultModelsStayEmpty(t *testing.T) {
	cfg := DefaultConfig()
	kanban := cfg.Models.Kanban["kimi"]
	testassert.False(t, kanban["large_model"] != "" || kanban["small_model"] != "", "kanban=%v", kanban)
	testassert.NoKey(t, kanban, "large_effort", "kimi must not gain effort keys: %v", kanban)
	testassert.False(t, cfg.Models.Review["kimi"]["model"] != "" || cfg.Models.Chat["kimi"]["model"] != "", "models=%v", cfg.Models)
}

func TestOpenCodeIsAnExecutionAndReviewAgent(t *testing.T) {
	setupHome(t)
	testassert.False(t, !contains(ExecutionAgents, "opencode") || !HasReviewTemplate("opencode"), "opencode missing")
	testassert.Eq(t, AgentExecutableName("opencode"), "opencode", AgentExecutableName("opencode"))
	spec, ok := RulesSpec("opencode")
	testassert.False(t, !ok || spec.Global != ".config/opencode/AGENTS.md" || spec.Project != "AGENTS.md" || spec.Integration != "markdown-reference", "%+v %v", spec, ok)
	d := AgentFor("opencode")
	testassert.False(t, d.ProcessName != "opencode" || d.PromptDelivery.Mode != "argv", "%+v", d)
	testassert.False(t, d.Session.Mode != "discovered" || d.Session.Discovery == nil, "session=%+v", d.Session)
	disc := d.Session.Discovery
	testassert.False(t, len(disc.Command) == 0 || strings.Join(disc.Command, " ") != "{path} session list --format json" ||
		disc.Format != "json" || disc.IDField != "id" ||
		len(disc.Match) != 1 || disc.Match[0].Field != "directory" || disc.Match[0].Equals != "{cwd}", "discovery=%+v", disc)
	testassert.Eq(t, d.ExitCommand, "/exit", "exit_command=%v", d.ExitCommand)
	testassert.False(t, len(d.Args.Review) == 0 || d.Review == nil, "review definition=%+v", d)
	testassert.False(t, d.Review.HomePolicy != "optional" || d.Review.Stdin != "none" || d.Review.OutputName != "output.jsonl", "review=%+v", d.Review)
	joined := strings.Join(d.Args.Review, " ")
	for _, want := range []string{"run", "--pure", "--variant", "--format json", "{instruction}", "kander-findings"} {
		testassert.Contains(t, joined, want, "review args missing %q: %v", want, d.Args.Review)
	}
	testassert.False(t, strings.Contains(joined, "--permission-mode") || strings.Contains(joined, "--auto"), "review args must not auto-approve: %v", d.Args.Review)
	permission := d.Review.Env["OPENCODE_PERMISSION"]
	testassert.False(t, permission == "" || !strings.Contains(permission, `{{"*":"deny"`), "OPENCODE_PERMISSION=%q", permission)
	testassert.False(t, d.Review.Output == nil || d.Review.Output.Format != "ndjson" || d.Review.Output.Parse != "json_field:part.text", "output=%+v", d.Review.Output)
}

func TestOpenCodeStartArgvKeepsTopLevelFlags(t *testing.T) {
	d := AgentFor("opencode")
	if got := ExpandAgentArgs(d.Args.Start, AgentArgValues{Model: "provider/model", Effort: "high"}); strings.Join(got, " ") != "--model provider/model --auto --prompt" {
		t.Fatalf("start=%q", got)
	}
	if got := ExpandAgentArgs(d.Args.Resume, AgentArgValues{Model: "provider/model", Effort: "high", Session: "ses_1"}); strings.Join(got, " ") != "--model provider/model --session ses_1 --auto --prompt" {
		t.Fatalf("resume=%q", got)
	}
	if got := ExpandAgentArgs(d.Args.Start, AgentArgValues{}); strings.Join(got, " ") != "--auto --prompt" {
		t.Fatalf("empty start=%q", got)
	}
	// The TUI has no --variant: effort must never reach start or resume argv.
	for _, args := range [][]string{d.Args.Start, d.Args.Resume} {
		testassert.False(t, strings.Contains(strings.Join(args, " "), "{effort}") || strings.Contains(strings.Join(args, " "), "variant"), "effort leaked into interactive argv: %v", args)
	}
}

func TestOpenCodeDefaultModels(t *testing.T) {
	cfg := DefaultConfig()
	for _, section := range []map[string]string{cfg.Models.Kanban["opencode"], cfg.Models.Review["opencode"], cfg.Models.Chat["opencode"]} {
		testassert.False(t, section["model"] != "opencode-go/deepseek-v4.1-flash" &&
			section["hard_model"] != "opencode-go/deepseek-v4.1-flash", "missing default model: %v", section)
	}
	if cfg.Models.Kanban["opencode"]["hard_model"] != "opencode-go/deepseek-v4.1-flash" ||
		cfg.Models.Kanban["opencode"]["frontier_model"] != "opencode-go/deepseek-v4.1-flash" ||
		cfg.Models.Kanban["opencode"]["standard_model"] != "opencode-go/deepseek-v4.1-flash" ||
		cfg.Models.Kanban["opencode"]["routine_model"] != "opencode-go/deepseek-v4.1-flash" {
		t.Fatalf("kanban=%v", cfg.Models.Kanban["opencode"])
	}
	testassert.False(t, cfg.Models.Review["opencode"]["effort"] == "" || cfg.Models.Chat["opencode"]["effort"] == "", "effort keys missing: %v", cfg.Models)
}

func TestPiIsAnExecutionAndReviewAgent(t *testing.T) {
	setupHome(t)
	testassert.False(t, !contains(ExecutionAgents, "pi") || !HasReviewTemplate("pi"), "pi missing")
	testassert.Eq(t, AgentExecutableName("pi"), "pi", AgentExecutableName("pi"))
	spec, ok := RulesSpec("pi")
	testassert.False(t, !ok || spec.Global != ".pi/agent/AGENTS.md" || spec.Project != "AGENTS.md" || spec.Integration != "markdown-reference", "%+v %v", spec, ok)
	d := AgentFor("pi")
	testassert.False(t, d.ProcessName != "pi" || d.Session.Mode != "generated" || d.PromptDelivery.Mode != "argv", "%+v", d)
	testassert.Eq(t, d.ExitCommand, "/quit", "exit_command=%v", d.ExitCommand)
	testassert.False(t, len(d.Args.Review) == 0 || d.Review == nil, "review definition=%+v", d)
	testassert.Eq(t, d.Review.HomePolicy, "optional", "review home policy=%q", d.Review.HomePolicy)
	joined := strings.Join(d.Args.Review, " ")
	for _, want := range []string{"--print", "--no-session", "--append-system-prompt", "kander-findings"} {
		testassert.Contains(t, joined, want, "review args missing %q: %v", want, d.Args.Review)
	}
}

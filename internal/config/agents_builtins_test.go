package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func assertDiscovery(t *testing.T, disc *SessionDiscovery, cmd, matchField string) {
	t.Helper()
	testassert.NotNil(t, disc, "discovery nil")
	testassert.False(t, strings.Join(disc.Command, " ") != cmd || disc.Format != "json" || disc.IDField != "id" ||
		len(disc.Match) != 1 || disc.Match[0].Field != matchField || disc.Match[0].Equals != "{cwd}", "discovery=%+v", disc)
}

func TestBuiltinExecutionAndReviewAgents(t *testing.T) {
	cases := []struct {
		name, execName, displayName, globalRules, sessionMode, exitCmd, promptMode string
		homePolicy, homeEnv, stdin, outputName                                     string
		snapshotSpec, wantNilDiscovery, wantNonEmptyReviewArgs                     bool
		wantReviewArgs, bannedReviewArgs                                           []string
		extra                                                                      func(*testing.T, AgentDefinition)
	}{
		{
			name: "agy", execName: "agy", displayName: "Antigravity CLI", globalRules: ".gemini/AGENTS.md",
			sessionMode: "hook:agy-transcript", exitCmd: "/exit", promptMode: "argv",
			homePolicy: "optional", stdin: "none", outputName: "output.json", snapshotSpec: true, wantNilDiscovery: true,
			extra: func(t *testing.T, _ AgentDefinition) {
				testassert.Eq(t, ExecutionAgents[len(ExecutionAgents)-1], "agy", "agy must be listed last: %v", ExecutionAgents)
			},
		},
		{
			name: "droid", execName: "droid", displayName: "Droid", globalRules: ".factory/AGENTS.md",
			sessionMode: "hook:droid-sessions", exitCmd: "/quit",
			homePolicy: "optional", stdin: "none", outputName: "output.json", wantNilDiscovery: true,
			extra: func(t *testing.T, d AgentDefinition) {
				out := d.Review.Output
				testassert.False(t, out == nil || out.Parse != "json_field:result" || len(out.Success) != 3, "output=%+v", out)
			},
		},
		{
			name: "kimi", execName: "kimi", globalRules: ".kimi-code/AGENTS.md",
			sessionMode: "discovered", exitCmd: "/exit", promptMode: "pane",
			homePolicy: "optional", homeEnv: "KIMI_CODE_HOME", stdin: "none", outputName: "output.jsonl",
			wantNonEmptyReviewArgs: true,
			wantReviewArgs:         []string{"--prompt", "{instruction}", "--output-format stream-json", "--agent-file {prompt_file:kimi-reviewer}", "--add-dir {runtime}"},
			// kimi --prompt refuses --auto and --yolo; it approves tool calls on its own.
			bannedReviewArgs: []string{"--auto", "--yolo", "--continue"},
			extra: func(t *testing.T, d AgentDefinition) {
				assertDiscovery(t, d.Session.Discovery, "{path} session list --json --all", "workDir")
				testassert.Len(t, d.Review.PromptFiles, 1)
				pf := d.Review.PromptFiles[0]
				testassert.False(t, pf.Name != "kimi-reviewer" || pf.Path != "kimi-reviewer.md", "prompt_file=%+v", pf)
				for _, want := range []string{"tools: [Read, Grep, Glob, Bash]", "disallowedTools", "Write", "Edit", "Agent", "AgentSwarm"} {
					testassert.Contains(t, pf.Template, want)
				}
				out := d.Review.Output
				testassert.False(t, out == nil || out.Format != "ndjson" || out.Parse != "json_field:content" || out.Join == nil || *out.Join != "\n", "output=%+v", out)
				testassert.False(t, len(out.Select) != 2 || out.Select[0].JSONField != "role" || string(out.Select[0].Equals) != `"assistant"` ||
					out.Select[1].JSONField != "tool_calls" || out.Select[1].Absent == nil || !*out.Select[1].Absent, "select=%+v", out.Select)
				testassert.False(t, len(out.Success) != 1 || out.Success[0].JSONField != "type" || string(out.Success[0].Equals) != `"session.resume_hint"`, "success=%+v", out.Success)
			},
		},
		{
			name: "opencode", execName: "opencode", globalRules: ".config/opencode/AGENTS.md",
			sessionMode: "discovered", exitCmd: "/exit", promptMode: "argv",
			homePolicy: "optional", stdin: "none", outputName: "output.jsonl",
			wantNonEmptyReviewArgs: true,
			wantReviewArgs:         []string{"run", "--pure", "--variant", "--format json", "{instruction}", "kander-findings"},
			bannedReviewArgs:       []string{"--permission-mode", "--auto"},
			extra: func(t *testing.T, d AgentDefinition) {
				assertDiscovery(t, d.Session.Discovery, "{path} session list --format json", "directory")
				testassert.Contains(t, d.Review.Env["OPENCODE_PERMISSION"], `{{"*":"deny"`)
				testassert.False(t, d.Review.Output == nil || d.Review.Output.Format != "ndjson" || d.Review.Output.Parse != "json_field:part.text", "output=%+v", d.Review.Output)
			},
		},
		{
			name: "pi", execName: "pi", globalRules: ".pi/agent/AGENTS.md",
			sessionMode: "generated", exitCmd: "/quit", promptMode: "argv",
			homePolicy: "optional", wantNonEmptyReviewArgs: true,
			wantReviewArgs: []string{"--print", "--no-session", "--append-system-prompt", "kander-findings"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupHome(t)
			testassert.True(t, contains(ExecutionAgents, tc.name) && HasReviewTemplate(tc.name), "%s missing", tc.name)
			testassert.Eq(t, AgentExecutableName(tc.name), tc.execName)
			if tc.displayName != "" {
				testassert.Eq(t, AgentDisplayName(tc.name), tc.displayName)
			}
			spec, ok := RulesSpec(tc.name)
			testassert.False(t, !ok || spec.Global != tc.globalRules || spec.Project != "AGENTS.md" || spec.Integration != "markdown-reference", "%+v %v", spec, ok)
			d := AgentFor(tc.name)
			testassert.False(t, d.ProcessName != tc.name || d.Session.Mode != tc.sessionMode || (tc.wantNilDiscovery && d.Session.Discovery != nil), "%+v", d)
			testassert.Eq(t, d.ExitCommand, tc.exitCmd)
			if tc.promptMode != "" {
				testassert.False(t, d.PromptDelivery == nil || d.PromptDelivery.Mode != tc.promptMode, "delivery=%+v", d.PromptDelivery)
			}
			testassert.NotNil(t, d.Review)
			testassert.False(t, tc.wantNonEmptyReviewArgs && len(d.Args.Review) == 0, "review args empty")
			testassert.False(t, d.Review.HomePolicy != tc.homePolicy ||
				((tc.homeEnv != "" || tc.name == "agy" || tc.name == "droid") && d.Review.HomeEnv != tc.homeEnv) ||
				(tc.stdin != "" && d.Review.Stdin != tc.stdin) ||
				(tc.outputName != "" && d.Review.OutputName != tc.outputName) ||
				(tc.snapshotSpec && !d.Review.SnapshotSpec), "review=%+v", d.Review)
			joined := strings.Join(d.Args.Review, " ")
			for _, want := range tc.wantReviewArgs {
				testassert.Contains(t, joined, want)
			}
			for _, banned := range tc.bannedReviewArgs {
				testassert.NotContains(t, joined, banned)
			}
			if tc.extra != nil {
				tc.extra(t, d)
			}
		})
	}
}

func TestBuiltinPaneDeliveryReadyAndTrustBlock(t *testing.T) {
	// Accepting a trust dialog on droid resets the session to Auto (Off), so a trust
	// prompt must fail the launch instead of being answered in the pane.
	for _, tc := range []struct{ agent, readyMatch string }{{"droid", "? for help"}, {"kimi", "context:"}} {
		t.Run(tc.agent, func(t *testing.T) {
			delivery := AgentFor(tc.agent).PromptDelivery
			testassert.False(t, delivery == nil || delivery.Mode != "pane" || delivery.Ready == nil, "delivery=%+v", delivery)
			testassert.False(t, delivery.Ready.Match != tc.readyMatch || delivery.Ready.TimeoutMS <= 0, "ready=%+v", delivery.Ready)
			testassert.False(t, len(delivery.Blocked) != 1 || delivery.Blocked[0].Match != "Trust this folder?" || strings.TrimSpace(delivery.Blocked[0].Reason) == "", "blocked=%+v", delivery.Blocked)
		})
	}
}

func TestBuiltinAgentArgvExpansion(t *testing.T) {
	const settingsFile = "/tmp/client/launch-settings/task-abc.json"
	testassert.DeepEq(t, AgentFor("agy").SessionSettings, map[string]any{"trustedWorkspaces": []any{"{cwd}"}})
	for _, tc := range []struct {
		name, agent string
		resume      bool
		vals        AgentArgValues
		want        string
	}{
		{"agy start+settings", "agy", false, AgentArgValues{Model: "m1", Effort: "high", SessionSettings: settingsFile}, "--model m1 --effort high --dangerously-skip-permissions --settings " + settingsFile + " --prompt-interactive"},
		{"agy resume+settings", "agy", true, AgentArgValues{Model: "m1", Effort: "high", Session: "conv-1", SessionSettings: settingsFile}, "--conversation conv-1 --model m1 --effort high --dangerously-skip-permissions --settings " + settingsFile + " --prompt-interactive"},
		// An empty settings path drops --settings together with its placeholder; empty model drops --model.
		{"agy start", "agy", false, AgentArgValues{Model: "m1", Effort: "high"}, "--model m1 --effort high --dangerously-skip-permissions --prompt-interactive"},
		{"agy resume", "agy", true, AgentArgValues{Model: "m1", Effort: "high", Session: "conv-1"}, "--conversation conv-1 --model m1 --effort high --dangerously-skip-permissions --prompt-interactive"},
		{"agy start no model", "agy", false, AgentArgValues{Effort: "high", SessionSettings: settingsFile}, "--effort high --dangerously-skip-permissions --settings " + settingsFile + " --prompt-interactive"},
		{"droid start", "droid", false, AgentArgValues{Model: "ignored", Effort: "high"}, "--auto high"},
		{"droid resume", "droid", true, AgentArgValues{Model: "ignored", Effort: "high", Session: "1a2b"}, "--auto high --resume 1a2b"},
		{"kimi start", "kimi", false, AgentArgValues{Model: "k2"}, "--auto --model k2"},
		{"kimi resume", "kimi", true, AgentArgValues{Model: "k2", Session: "ses_1"}, "--auto --model k2 --session ses_1"},
		{"kimi empty", "kimi", false, AgentArgValues{}, "--auto"},
		{"opencode start", "opencode", false, AgentArgValues{Model: "provider/model", Effort: "high"}, "--model provider/model --auto --prompt"},
		{"opencode resume", "opencode", true, AgentArgValues{Model: "provider/model", Effort: "high", Session: "ses_1"}, "--model provider/model --session ses_1 --auto --prompt"},
		{"opencode empty", "opencode", false, AgentArgValues{}, "--auto --prompt"},
	} {
		d := AgentFor(tc.agent)
		tmpl := d.Args.Start
		if tc.resume {
			tmpl = d.Args.Resume
		}
		testassert.Eq(t, strings.Join(ExpandAgentArgs(tmpl, tc.vals), " "), tc.want, tc.name)
	}
	// Interactive droid/kimi have no effort flag; opencode TUI has no --variant.
	for _, agent := range []string{"droid", "kimi"} {
		d := AgentFor(agent)
		for _, args := range [][]string{d.Args.Start, d.Args.Resume, d.Args.Review} {
			testassert.NotContains(t, strings.Join(args, " "), "{effort}", "%s effort leaked", agent)
		}
	}
	droid := AgentFor("droid")
	for _, banned := range []string{"--auto", "--skip-permissions-unsafe", "--session-id", "--fork"} {
		testassert.NotContains(t, strings.Join(droid.Args.Review, " "), banned, "droid review must stay read-only and fresh")
	}
	testassert.NotContains(t, strings.Join(ExpandAgentArgs(droid.Args.Review, AgentArgValues{}), " "), "--model")
	oc := AgentFor("opencode")
	for _, args := range [][]string{oc.Args.Start, oc.Args.Resume} {
		joined := strings.Join(args, " ")
		testassert.False(t, strings.Contains(joined, "{effort}") || strings.Contains(joined, "variant"), "opencode effort leaked: %v", args)
	}
}

func TestBuiltinDefaultModels(t *testing.T) {
	cfg := DefaultConfig()
	agyK := cfg.Models.Kanban["agy"]
	testassert.False(t, agyK["hard_model"] != "gemini-4-neon" || agyK["frontier_model"] != "gemini-4-neon" ||
		agyK["standard_model"] != "gemini-4-neon" || agyK["routine_model"] != "gemini-4-neon" || agyK["model"] != "" ||
		agyK["hard_effort"] != "high" || agyK["frontier_effort"] != "high" || agyK["standard_effort"] != "medium" || agyK["routine_effort"] != "medium", "agy kanban=%v", agyK)
	for name, models := range map[string]map[string]string{"review": cfg.Models.Review["agy"], "chat": cfg.Models.Chat["agy"]} {
		testassert.False(t, models["model"] != "gemini-4-neon" || models["effort"] != "high", "agy %s=%v", name, models)
	}
	for _, agent := range []string{"droid", "kimi"} {
		k := cfg.Models.Kanban[agent]
		testassert.False(t, k["large_model"] != "" || k["small_model"] != "", "%s kanban=%v", agent, k)
		testassert.NoKey(t, k, "large_effort", "%s must not gain effort keys", agent)
		testassert.False(t, cfg.Models.Review[agent]["model"] != "" || cfg.Models.Chat[agent]["model"] != "", "%s models=%v", agent, cfg.Models)
	}
	ocK := cfg.Models.Kanban["opencode"]
	const ocModel = "opencode-go/deepseek-v4.1-flash"
	testassert.False(t, ocK["hard_model"] != ocModel || ocK["frontier_model"] != ocModel || ocK["standard_model"] != ocModel || ocK["routine_model"] != ocModel, "opencode kanban=%v", ocK)
	for _, sec := range []map[string]string{cfg.Models.Review["opencode"], cfg.Models.Chat["opencode"]} {
		testassert.False(t, sec["model"] != ocModel || sec["effort"] == "", "opencode=%v", sec)
	}
}

func TestAgyConfigDirIsIgnoredAsMisplaced(t *testing.T) {
	got, err := agentHostEntries(map[string]any{"agy": map[string]any{"config_dir": filepath.Join(t.TempDir(), "agy")}})
	testassert.NoErr(t, err, "valid fixed config_dir should not block load")
	testassert.Eq(t, got["agy"].ConfigDir, "", "fixed agy config_dir should be ignored")
}

// Accepting {rules_dir} in args.review and refusing it in review.env are
// covered by TestReviewTemplateValidation; the prompt file templates are not.
func TestReviewPromptFilesRefuseTheRulesDirPlaceholder(t *testing.T) {
	testassert.False(t, contains(ReviewPromptFilePlaceholders(), "rules_dir"), "rules_dir must not reach review.prompt_files")
}

func TestCodexTrustDialogHasRepositoryRootRemedy(t *testing.T) {
	for _, rule := range AgentFor("codex").RenameDelivery.Blocked {
		if rule.Match == "Trust this folder?" {
			for _, want := range []string{"repository root", "Trust and continue", "codex"} {
				testassert.Contains(t, rule.Remedy, want)
			}
			return
		}
	}
	t.Fatal("trust dialog rule missing")
}

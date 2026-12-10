package config

import "slices"

// builtinReviewWindowsReadGroups holds the Windows local groups granted
// read-only access to a built-in reviewer's private runtime directory.
// Keeping this table in Go prevents external agent JSON definitions from
// widening Windows review runtime ACLs.
var builtinReviewWindowsReadGroups = map[string][]string{
	"codex": {"CodexSandboxUsers"},
}

// builtinLegacyGlobalTarget records the immutable built-in global rules path
// and config home used by legacy v1 global cleanup. External overrides of a
// built-in agent definition never alter these paths.
type builtinLegacyGlobalTarget struct {
	GlobalRulesPath   string
	ConfigHomeDefault string
	ConfigHomeEnv     []AgentConfigEnv
	ConfigHomeFixed   bool
}

var builtinLegacyGlobalRules = map[string]builtinLegacyGlobalTarget{
	"codex": {
		GlobalRulesPath:   ".codex/AGENTS.md",
		ConfigHomeDefault: ".codex",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "CODEX_HOME"}},
	},
	"claude": {
		GlobalRulesPath:   ".claude/CLAUDE.md",
		ConfigHomeDefault: ".claude",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "CLAUDE_CONFIG_DIR"}},
	},
	"grok": {
		GlobalRulesPath:   ".grok/AGENTS.md",
		ConfigHomeDefault: ".grok",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "GROK_HOME"}},
	},
	"cursor": {
		GlobalRulesPath:   ".cursor/rules/kander.mdc",
		ConfigHomeDefault: ".cursor",
		ConfigHomeFixed:   true,
	},
	"pi": {
		GlobalRulesPath:   ".pi/agent/AGENTS.md",
		ConfigHomeDefault: ".pi/agent",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "PI_CODING_AGENT_DIR"}},
	},
	"devin": {
		GlobalRulesPath:   ".config/devin/AGENTS.md",
		ConfigHomeDefault: ".config/devin",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "XDG_CONFIG_HOME", Join: "devin", AbsoluteOnly: true}},
	},
	"opencode": {
		GlobalRulesPath:   ".config/opencode/AGENTS.md",
		ConfigHomeDefault: ".config/opencode",
		ConfigHomeEnv: []AgentConfigEnv{
			{Name: "OPENCODE_CONFIG_DIR"},
			{Name: "XDG_CONFIG_HOME", Join: "opencode", AbsoluteOnly: true},
		},
	},
	"kimi": {
		GlobalRulesPath:   ".kimi-code/AGENTS.md",
		ConfigHomeDefault: ".kimi-code",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "KIMI_CODE_HOME"}},
	},
	"droid": {
		GlobalRulesPath:   ".factory/AGENTS.md",
		ConfigHomeDefault: ".factory",
		ConfigHomeFixed:   true,
	},
	"agy": {
		GlobalRulesPath:   ".gemini/AGENTS.md",
		ConfigHomeDefault: ".gemini",
		ConfigHomeFixed:   true,
	},
}

// ReviewWindowsReadGroups returns the local groups granted read-only access to
// the review runtime of the named built-in agent on Windows.
func ReviewWindowsReadGroups(name string) []string {
	groups, ok := builtinReviewWindowsReadGroups[name]
	if !ok {
		return nil
	}
	return slices.Clone(groups)
}

func builtinLegacyTarget(name string) (builtinLegacyGlobalTarget, bool) {
	target, ok := builtinLegacyGlobalRules[name]
	return target, ok
}

func isBuiltinAgent(name string) bool {
	_, ok := embeddedAgents[name]
	return ok
}

func isBuiltinFixedConfigHome(name string) bool {
	target, ok := builtinLegacyGlobalRules[name]
	return ok && target.ConfigHomeFixed
}

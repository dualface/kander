package config

import "testing"

// Claude Code reads AGENTS.md when the project has no CLAUDE.md, so only the claude definition
// declares a project rules fallback.
func TestOnlyClaudeDeclaresAProjectRulesFallback(t *testing.T) {
	for _, agent := range ExecutionAgents {
		spec, ok := RulesSpec(agent)
		if !ok {
			t.Fatalf("%s: no rules spec", agent)
		}
		want := ""
		if agent == "claude" {
			want = "AGENTS.md"
		}
		if spec.ProjectFallback != want {
			t.Fatalf("%s: ProjectFallback = %q, want %q", agent, spec.ProjectFallback, want)
		}
	}
}

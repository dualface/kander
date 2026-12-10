package install

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

// An agent's project rules fallback is the file the agent reads when its own project rules
// file does not exist: Claude Code reads AGENTS.md when the project has no CLAUDE.md, and it
// reads only CLAUDE.md when that file exists. The fallback file belongs to the agents that read
// it natively (the native readers), so their pipeline writes it and their reference style
// judges it.

// ProjectRulesFallbackRelative returns the project rules fallback of one agent relative to the
// main worktree, with forward slashes, or "" when the agent declares none.
func ProjectRulesFallbackRelative(agent string) string {
	spec, ok := config.RulesSpec(agent)
	if !ok {
		return ""
	}
	return strings.TrimSpace(spec.ProjectFallback)
}

// fallbackNativeAgent returns the first agent whose own project rules file is rel and
// that declares no fallback itself.
func fallbackNativeAgent(rel string, cfg *config.Config) (string, bool) {
	for _, agent := range ProjectReferenceAgents(cfg) {
		if ProjectRulesRelative(agent) == rel && ProjectRulesFallbackRelative(agent) == "" {
			return agent, true
		}
	}
	return "", false
}

// agentFallback returns the fallback file of agent relative to the root and its native reader;
// ok is false when the agent declares no fallback or no agent reads that file natively.
func agentFallback(agent string, cfg *config.Config) (rel, native string, ok bool) {
	rel = ProjectRulesFallbackRelative(agent)
	if rel == "" {
		return "", "", false
	}
	native, ok = fallbackNativeAgent(rel, cfg)
	return rel, native, ok
}

// projectFallback describes an agent that reads its fallback file in the main worktree because
// its own project rules file does not exist there.
type projectFallback struct {
	agent    string
	declared string
	target   string
	native   string
}

// projectRulesFallback reports whether the agent reads its fallback file in the main worktree:
// its own project rules file does not exist (os.Lstat reports it missing; a dangling symlink
// exists), and it declares a fallback that another agent reads natively. Any other Lstat
// error is returned and the agent does not fall back.
func projectRulesFallback(agent string, project ProjectRules, cfg *config.Config) (projectFallback, bool, error) {
	declared := ProjectRulesTarget(agent, project.Root)
	rel, native, ok := agentFallback(agent, cfg)
	if declared == "" || !ok {
		return projectFallback{}, false, nil
	}
	if _, err := os.Lstat(declared); err == nil {
		return projectFallback{}, false, nil
	} else if !os.IsNotExist(err) {
		return projectFallback{}, false, err
	}
	target := filepath.Join(project.Root, filepath.FromSlash(rel))
	return projectFallback{agent: agent, declared: declared, target: target, native: native}, true, nil
}

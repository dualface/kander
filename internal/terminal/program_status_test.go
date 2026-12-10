package terminal

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestPaneFactsMatchAgent(t *testing.T) {
	resetLanguage(t)
	writeTestConfig(t)
	reported := func(app string) PaneFacts { return PaneFacts{ProgramStatus: true, AgentApp: app} }
	for name, tc := range map[string]struct {
		facts PaneFacts
		agent string
		want  AgentMatch
	}{
		"agent name match":         {PaneFacts{Agent: "claude"}, "claude", AgentMatches},
		"agent name differs":       {PaneFacts{Agent: "codex"}, "claude", AgentDiffers},
		"no agent":                 {PaneFacts{}, "claude", AgentDiffers},
		"declared app":             {reported("claude-code"), "claude", AgentMatches},
		"other app":                {reported("codex"), "claude", AgentDiffers},
		"agent that never reports": {reported("cursor"), "cursor", AgentDiffers},
		"not reported yet":         {reported(""), "claude", AgentUndecided},
		"unknown agent":            {reported("claude-code"), "missing-agent", AgentUndecided},
		"unknown agent unreported": {reported(""), "missing-agent", AgentUndecided},
		"agent without reports":    {reported(""), "cursor", AgentUnreported},
		"agy declared app":         {reported("antigravity"), "agy", AgentMatches},
		"agy other app":            {reported("claude-code"), "agy", AgentDiffers},
		"agy not reported yet":     {reported(""), "agy", AgentUndecided},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.facts.MatchAgent(tc.agent); got != tc.want {
				t.Fatalf("MatchAgent=%v, want %v", got, tc.want)
			}
		})
	}
}

// A custom agent declares its own app and is matched by it, not by name.
func TestPaneFactsMatchAgentCustomDeclaration(t *testing.T) {
	resetLanguage(t)
	writeTestConfig(t)
	dir := t.TempDir()
	defJSON := `{"schema_version":2,"name":"claude-work","path":"claude","args":{"start":["--session-id","{session}"],"resume":["--resume","{session}"]},"session":{"mode":"generated"},"program_status":{"reports":true,"app":"claude-work-app"}}`
	if err := os.WriteFile(filepath.Join(dir, "claude-work.json"), []byte(defJSON), 0o600); err != nil {
		t.Fatal(err)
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
	facts := PaneFacts{ProgramStatus: true, AgentApp: "claude-work-app"}
	if facts.MatchAgent("claude-work") != AgentMatches || facts.MatchAgent("claude") != AgentDiffers {
		t.Fatal("custom declaration not honored")
	}
}

func TestLabelName(t *testing.T) {
	shape := regexp.MustCompile(`^[a-z0-9-]{1,23}-[0-9a-f]{8}$`)
	for label, prefix := range map[string]string{
		"kb-Add herdr-core launcher backed by hc status": "kb-add-herdr-core-launc",
		"kb-修复 启动":              "kb",
		"中文":                    "kander",
		"chat-20261103-142500":  "chat-20261103-142500",
		"--Lead__and  spaces--": "lead-and-spaces",
	} {
		name := LabelName(label)
		if !shape.MatchString(name) || len(name) > 32 || name[:len(name)-9] != prefix {
			t.Fatalf("LabelName(%q)=%q, want prefix %q", label, name, prefix)
		}
	}
}

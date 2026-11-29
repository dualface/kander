package review

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

// The Code Mode switch belongs to Claude executor launches only: a Claude
// review with the switch on gets no CLAUDE_CODE_EXPERIMENTAL_CODE_MODE from
// Kander.
func TestClaudeReviewIgnoresTheCodeModeSwitch(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	defaults := config.DefaultConfig()
	config.SetExecutorCodeMode(defaults, true)
	if _, err := config.Save(defaults); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	t.Setenv("CLAUDE_CODE_EXPERIMENTAL_CODE_MODE", "")
	if err := os.Unsetenv("CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	if !config.ExecutorCodeMode(cfg) {
		t.Fatal("the switch did not load as on")
	}
	settings, err := agentSettingsFor("claude", "PMQA", "large")
	if err != nil {
		t.Fatal(err)
	}
	ctx := reviewContext{
		agent: "claude", settings: settings, root: "/work",
		program:     process.AgentProgram{Path: "/bin/reviewer"},
		instruction: mustInstruction(t, "Perform the PMQA review.", "/rt/prompt.txt"),
	}
	inv, _, err := reviewerArguments(ctx, "/rt", "/rt/out", "/rt/prompt.txt")
	if err != nil {
		t.Fatal(err)
	}
	if value, ok := inv.Env["CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"]; ok {
		t.Fatalf("review environment carries CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=%q", value)
	}
}

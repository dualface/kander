package review

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestUnknownReviewerAgentsFailOnUse(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Reviewers["large"]["PMQA"] = "newreviewer"
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = reviewerFromConfig("PMQA", "large")
	if err == nil || !strings.Contains(err.Error(), "newreviewer") {
		t.Fatalf("a role naming an unknown reviewer must fail on use and name it: %v", err)
	}
	_, _, err = splitAgentArgs([]string{"futureagent", filepath.Join(t.TempDir(), "review")})
	if err == nil || !strings.Contains(err.Error(), "futureagent") {
		t.Fatalf("an explicit unknown reviewer must name the agent: %v", err)
	}
}

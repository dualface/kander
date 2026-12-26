package agentcmd

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestCheckReturnsStructuredResult(t *testing.T) {
	shareDir := t.TempDir()
	agentsDir := filepath.Join(shareDir, config.AgentDefinitionsDirName)
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	isolateAgentDirs(t, shareDir)
	writeCustomAgentDef(t, agentsDir, "plain", `{
  "schema_version": 2,
  "name": "plain",
  "path": "definitely-missing-plain-binary",
  "args": {"start": ["--go"], "resume": ["--resume", "{session}"]},
  "session": {"mode": "generated"}
}`)
	config.ReloadAgentDefinitions()

	result, err := Check("plain", false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Agent != "plain" || result.Passed || len(result.Steps) != 3 || result.Error == "" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.Steps[0].Name != "definition" || result.Steps[0].Status != "pass" {
		t.Fatalf("definition step: %+v", result.Steps[0])
	}
	if result.Steps[1].Name != "executables" || result.Steps[1].Status != "fail" {
		t.Fatalf("executables step: %+v", result.Steps[1])
	}
	if len(result.Preview.Start) == 0 {
		t.Fatalf("no preview: %+v", result.Preview)
	}
}

func TestCheckRefusals(t *testing.T) {
	shareDir := t.TempDir()
	agentsDir := filepath.Join(shareDir, config.AgentDefinitionsDirName)
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	isolateAgentDirs(t, shareDir)

	_, err := Check("no-such-agent", false)
	var refusal *CheckRefusal
	if !errors.As(err, &refusal) || refusal.Code != CheckRefusalUnknownAgent {
		t.Fatalf("unknown agent: %v", err)
	}

	writeCustomAgentDef(t, agentsDir, "codex", `{"schema_version": 2, "name": "codex", "unknown": true}`)
	config.ReloadAgentDefinitions()
	_, err = Check("codex", false)
	if !errors.As(err, &refusal) || refusal.Code != CheckRefusalOverrideInvalid || refusal.Path == "" {
		t.Fatalf("invalid override: %v", err)
	}
}

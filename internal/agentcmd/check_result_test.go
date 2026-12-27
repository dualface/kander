package agentcmd

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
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

func TestCheckCodexTemplatesAndGlobalOverride(t *testing.T) {
	share := t.TempDir()
	isolateAgentDirs(t, share)
	result, err := Check("codex", false)
	if err != nil {
		t.Fatal(err)
	}
	preview := result.Preview
	for _, tc := range []struct {
		args       []string
		next, last string
	}{
		{preview.Start, "--model", "--dangerously-bypass-approvals-and-sandbox"},
		{preview.Resume, "resume", "00000000-0000-0000-0000-000000000000"},
		{preview.ReviewArgs, "exec", "-"},
	} {
		args := tc.args
		if len(args) < 3 || args[0] != "--no-daemon" || args[1] != tc.next || slices.Contains(args[1:], "--no-daemon") || args[len(args)-1] != tc.last {
			t.Fatalf("unexpected Codex preview: %q", args)
		}
	}
	writeCustomAgentDef(t, filepath.Join(share, config.AgentDefinitionsDirName), "codex", `{
 "schema_version": 2, "name": "codex", "path": "custom-codex",
 "args": {"start": ["--custom"]}, "session": {"mode": "none"}
 }`)
	config.ReloadAgentDefinitions()
	result, err = Check("codex", false)
	if err != nil {
		t.Fatal(err)
	}
	preview = result.Preview
	if !slices.Equal(preview.Start, []string{"--custom"}) || len(preview.Resume) != 0 || len(preview.ReviewArgs) != 0 {
		t.Fatalf("unexpected override preview: %+v", preview)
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

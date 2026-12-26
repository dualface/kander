package agentcmd

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

func isolateAgentDirs(t *testing.T, shareDir string) {
	t.Helper()
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{
			Source: config.AgentSourceGlobal,
			Root:   shareDir,
			Path:   filepath.Join(shareDir, config.AgentDefinitionsDirName),
		}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
}

func runAgentCmd(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	root := command.NewRoot()
	root.AddCommand(newCommand(&stdout, &stderr))

	origStdout := os.Stdout
	origStderr := os.Stderr
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	rErr, wErr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = wOut
	os.Stderr = wErr

	code := command.Execute(root, append([]string{"agent"}, args...))

	_ = wOut.Close()
	_ = wErr.Close()
	os.Stdout = origStdout
	os.Stderr = origStderr

	var capOut, capErr bytes.Buffer
	_, _ = capOut.ReadFrom(rOut)
	_, _ = capErr.ReadFrom(rErr)
	_ = rOut.Close()
	_ = rErr.Close()

	return code, stdout.String() + capOut.String(), stderr.String() + capErr.String()
}

func buildHelperBinary(t *testing.T, dir, name string) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "helper.go")
	code := `package main
import (
	"fmt"
	"os"
)
func main() {
	if len(os.Args) > 1 && os.Args[1] == "discover" {
		if os.Getenv("KANDER_DISCOVERY_PHASE") != "snapshot" {
			fmt.Fprintln(os.Stderr, "unexpected phase: "+os.Getenv("KANDER_DISCOVERY_PHASE"))
			os.Exit(2)
		}
		fmt.Println("[{\"id\":\"sess-1\"},{\"id\":\"sess-2\"}]")
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "fail" {
		fmt.Fprintln(os.Stderr, "boom")
		os.Exit(1)
	}
	fmt.Println("ok")
}
`
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	bin := filepath.Join(dir, name+ext)
	cmd := exec.Command("go", "build", "-o", bin, src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build helper binary: %v\n%s", err, out)
	}
	return bin
}

func writeCustomAgentDef(t *testing.T, agentsDir, name, raw string) string {
	t.Helper()
	if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(agentsDir, name+".json")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAgentListAndInvalidOverride(t *testing.T) {
	shareDir := t.TempDir()
	isolateAgentDirs(t, shareDir)

	code, out, _ := runAgentCmd(t, "list", "--json")
	if code != 0 {
		t.Fatalf("agent list --json exit=%d, want 0; out=%s", code, out)
	}
	var res struct {
		Definitions []definitionEntry `json:"definitions"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("unmarshal list json: %v\n%s", err, out)
	}
	if len(res.Definitions) == 0 {
		t.Fatal("expected embedded definitions in agent list")
	}

	// Add a malformed override for claude.
	agentsDir := filepath.Join(shareDir, "agents")
	writeCustomAgentDef(t, agentsDir, "claude", `{"schema_version": 2, "name": "claude"`)
	config.ReloadAgentDefinitions()

	code, out, _ = runAgentCmd(t, "list")
	if code != 1 {
		t.Fatalf("agent list with invalid override exit=%d, want 1; out=%s", code, out)
	}
	if !strings.Contains(out, "fail [global] claude") {
		t.Fatalf("expected invalid global claude in text output:\n%s", out)
	}

	code, out, _ = runAgentCmd(t, "list", "--json")
	if code != 1 {
		t.Fatalf("agent list --json with invalid override exit=%d, want 1; out=%s", code, out)
	}
	var badRes struct {
		Definitions []definitionEntry `json:"definitions"`
	}
	if err := json.Unmarshal([]byte(out), &badRes); err != nil {
		t.Fatalf("unmarshal bad list json: %v\n%s", err, out)
	}
	foundInvalidGlobal := false
	foundActiveEmbedded := false
	for _, d := range badRes.Definitions {
		if d.Source == "global" && d.Name == "claude" && d.Invalid && !d.Active && d.Status == "fail" {
			foundInvalidGlobal = true
		}
		if d.Source == "embedded" && d.Name == "claude" && !d.Invalid && d.Active && d.Status == "pass" {
			foundActiveEmbedded = true
		}
	}
	if !foundInvalidGlobal || !foundActiveEmbedded {
		t.Fatalf("expected invalid global + active embedded fallback: %+v", badRes.Definitions)
	}
}

func TestAgentShowAndBuiltin(t *testing.T) {
	shareDir := t.TempDir()
	agentsDir := filepath.Join(shareDir, "agents")
	isolateAgentDirs(t, shareDir)

	// Export built-in claude as raw Schema v2 JSON.
	code, out, _ := runAgentCmd(t, "show", "claude")
	if code != 0 {
		t.Fatalf("show claude exit=%d, want 0; out=%s", code, out)
	}
	var parsed config.AgentDefinition
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("show claude output is not valid JSON: %v\n%s", err, out)
	}
	if parsed.SchemaVersion != 2 || parsed.Name != "claude" {
		t.Fatalf("unexpected exported definition: %+v", parsed)
	}

	// Custom agent using {def_dir} keeps raw {def_dir} in show output.
	helperDir := filepath.Join(agentsDir, "myagent")
	if err := os.MkdirAll(helperDir, 0o700); err != nil {
		t.Fatal(err)
	}
	buildHelperBinary(t, helperDir, "bin")
	customJSON := `{
  "schema_version": 2,
  "name": "myagent",
  "display_name": "My Agent",
  "path": "{def_dir}/myagent/bin",
  "args": { "start": ["--model", "{model}"] },
  "session": { "mode": "none" }
}`
	writeCustomAgentDef(t, agentsDir, "myagent", customJSON)
	config.ReloadAgentDefinitions()

	code, out, _ = runAgentCmd(t, "show", "myagent")
	if code != 0 {
		t.Fatalf("show myagent exit=%d, want 0; out=%s", code, out)
	}
	if !strings.Contains(out, `"{def_dir}/myagent/bin"`) {
		t.Fatalf("show myagent should preserve {def_dir}:\n%s", out)
	}

	// Broken global override for claude: show fails without --builtin, succeeds with --builtin.
	writeCustomAgentDef(t, agentsDir, "claude", `{broken`)
	config.ReloadAgentDefinitions()

	code, _, stderr := runAgentCmd(t, "show", "claude")
	if code != 1 {
		t.Fatalf("show claude with broken override exit=%d, want 1", code)
	}
	if !strings.Contains(stderr, "claude") {
		t.Fatalf("expected claude in stderr: %s", stderr)
	}

	code, out, _ = runAgentCmd(t, "show", "--builtin", "claude", "--json")
	if code != 0 {
		t.Fatalf("show --builtin claude --json exit=%d, want 0; out=%s", code, out)
	}
	var showJSON showResult
	if err := json.Unmarshal([]byte(out), &showJSON); err != nil {
		t.Fatalf("unmarshal show json: %v\n%s", err, out)
	}
	if showJSON.Source != "embedded" || showJSON.Definition.Name != "claude" {
		t.Fatalf("unexpected show --builtin result: %+v", showJSON)
	}

	// Unknown builtin fails.
	code, _, _ = runAgentCmd(t, "show", "--builtin", "myagent")
	if code != 1 {
		t.Fatalf("show --builtin myagent exit=%d, want 1", code)
	}
}

func TestAgentCheckAndDiscoveryProbe(t *testing.T) {
	shareDir := t.TempDir()
	agentsDir := filepath.Join(shareDir, "agents")
	helperDir := filepath.Join(agentsDir, "probeagent")
	if err := os.MkdirAll(helperDir, 0o700); err != nil {
		t.Fatal(err)
	}
	buildHelperBinary(t, helperDir, "cli")
	isolateAgentDirs(t, shareDir)

	defJSON := `{
  "schema_version": 2,
  "name": "probeagent",
  "display_name": "Probe Agent",
  "path": "{def_dir}/probeagent/cli",
  "env": { "AGENT_HOME": "{def_dir}", "TASK": "{task_id}" },
  "args": {
    "start": ["--model", "{model}", "--prompt-file", "{prompt_file}"],
    "resume": ["--resume", "{session}"],
    "review": ["--review", "{prompt_file}", "{instruction}"]
  },
  "session": {
    "mode": "discovered",
    "discovery": {
      "command": ["{def_dir}/probeagent/cli", "discover"],
      "format": "json",
      "id_field": "id"
    }
  },
  "review": {
    "cwd": "root",
    "output_name": "out.txt",
    "inspection": "read-only",
    "stdin": "none",
    "output": { "source": "stdout", "parse": "raw" }
  }
}`
	writeCustomAgentDef(t, agentsDir, "probeagent", defJSON)
	config.ReloadAgentDefinitions()

	// Without --probe-discovery: 3 steps, all pass.
	code, out, errOut := runAgentCmd(t, "check", "probeagent", "--json")
	if code != 0 {
		t.Fatalf("check probeagent --json exit=%d, want 0; out=%s; err=%s", code, out, errOut)
	}
	var res checkResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("unmarshal check json: %v\n%s", err, out)
	}
	if !res.Passed || len(res.Steps) != 3 {
		t.Fatalf("unexpected check result: %+v", res)
	}
	if len(res.Preview.Start) == 0 || len(res.Preview.ReviewArgs) == 0 {
		t.Fatalf("expected populated preview: %+v", res.Preview)
	}

	// With --probe-discovery: 4th step runs snapshot and parses 2 sessions.
	code, out, errOut = runAgentCmd(t, "check", "--probe-discovery", "probeagent", "--json")
	if code != 0 {
		t.Fatalf("check --probe-discovery exit=%d, want 0; out=%s; err=%s", code, out, errOut)
	}
	var probeRes checkResult
	if err := json.Unmarshal([]byte(out), &probeRes); err != nil {
		t.Fatalf("unmarshal probe check json: %v\n%s", err, out)
	}
	if !probeRes.Passed || len(probeRes.Steps) != 4 || probeRes.Steps[3].Status != "pass" {
		t.Fatalf("expected discovery_probe pass: %+v", probeRes)
	}

	// Non-discovered mode skips discovery_probe.
	nonDiscJSON := `{
  "schema_version": 2,
  "name": "simpleagent",
  "path": "{def_dir}/probeagent/cli",
  "args": { "start": ["--model", "{model}"] },
  "session": { "mode": "none" }
}`
	writeCustomAgentDef(t, agentsDir, "simpleagent", nonDiscJSON)
	config.ReloadAgentDefinitions()

	code, out, errOut = runAgentCmd(t, "check", "--probe-discovery", "simpleagent", "--json")
	if code != 0 {
		t.Fatalf("check --probe-discovery simpleagent exit=%d, want 0; out=%s; err=%s", code, out, errOut)
	}
	var skipRes checkResult
	if err := json.Unmarshal([]byte(out), &skipRes); err != nil {
		t.Fatalf("unmarshal skip check json: %v\n%s", err, out)
	}
	if len(skipRes.Steps) != 4 || skipRes.Steps[3].Status != "skip" {
		t.Fatalf("expected discovery_probe skip: %+v", skipRes)
	}

	// Missing executable fails check with exit 1.
	missingExecJSON := `{
  "schema_version": 2,
  "name": "missingexec",
  "path": "definitely-nonexistent-kander-agent-bin-xyz",
  "args": { "start": ["--model", "{model}"] },
  "session": { "mode": "none" }
}`
	writeCustomAgentDef(t, agentsDir, "missingexec", missingExecJSON)
	config.ReloadAgentDefinitions()

	code, out, _ = runAgentCmd(t, "check", "missingexec", "--json")
	if code != 1 {
		t.Fatalf("check missingexec exit=%d, want 1; out=%s", code, out)
	}
	var missRes checkResult
	if err := json.Unmarshal([]byte(out), &missRes); err != nil {
		t.Fatalf("unmarshal missing exec json: %v\n%s", err, out)
	}
	if missRes.Passed {
		t.Fatalf("expected passed=false for missing executable: %+v", missRes)
	}
}

func TestAgentShowStrictRoundTripPreservesEmptyArgSlices(t *testing.T) {
	shareDir := t.TempDir()
	agentsDir := filepath.Join(shareDir, "agents")
	isolateAgentDirs(t, shareDir)

	// Explicit empty resume: [] and review: [] (with review.stdin=instruction so empty review argv is valid).
	srcJSON := `{
  "schema_version": 2,
  "name": "emptyargs",
  "path": "emptyargs",
  "args": {
    "start": ["--model", "{model}"],
    "resume": [],
    "review": []
  },
  "session": { "mode": "none" },
  "review": {
    "cwd": "root",
    "output_name": "out.txt",
    "inspection": "read-only",
    "stdin": "instruction",
    "output": { "source": "stdout", "parse": "raw" }
  }
}`
	writeCustomAgentDef(t, agentsDir, "emptyargs", srcJSON)
	config.ReloadAgentDefinitions()

	code, exported, errOut := runAgentCmd(t, "show", "emptyargs")
	if code != 0 {
		t.Fatalf("show emptyargs exit=%d, want 0; err=%s", code, errOut)
	}
	if !strings.Contains(exported, `"resume": []`) || !strings.Contains(exported, `"review": []`) {
		t.Fatalf("exported JSON dropped explicit empty slices:\n%s", exported)
	}

	// Re-import the exported JSON under a new global file and verify strict loading succeeds.
	reimported := strings.Replace(exported, `"name": "emptyargs"`, `"name": "emptyargs2"`, 1)
	writeCustomAgentDef(t, agentsDir, "emptyargs2", reimported)
	config.ReloadAgentDefinitions()

	for _, rep := range config.AgentDefinitionInventory() {
		if rep.Err != nil {
			t.Fatalf("re-imported definition failed strict load: %s: %v", rep.Path, rep.Err)
		}
	}
	def, ok := config.LookupAgent("emptyargs2")
	if !ok {
		t.Fatal("re-imported emptyargs2 not found in registry")
	}
	if def.Args.Resume == nil || len(def.Args.Resume) != 0 {
		t.Fatalf("re-imported resume slice=%#v, want non-nil empty slice", def.Args.Resume)
	}
	if def.Args.Review == nil || len(def.Args.Review) != 0 {
		t.Fatalf("re-imported review slice=%#v, want non-nil empty slice", def.Args.Review)
	}
}

func TestAgentCheckReviewEscapedBracesMatchProduction(t *testing.T) {
	shareDir := t.TempDir()
	agentsDir := filepath.Join(shareDir, "agents")
	helperDir := filepath.Join(agentsDir, "braceagent")
	if err := os.MkdirAll(helperDir, 0o700); err != nil {
		t.Fatal(err)
	}
	buildHelperBinary(t, helperDir, "cli")
	isolateAgentDirs(t, shareDir)

	defJSON := `{
  "schema_version": 2,
  "name": "braceagent",
  "path": "{def_dir}/braceagent/cli",
  "args": {
    "start": ["--model", "{model}"],
    "review": ["--json", "{{\"role\":\"review\",\"model\":\"{model}\"}}", "--prompt", "{prompt_file:sys}", "{instruction}"]
  },
  "session": { "mode": "none" },
  "review": {
    "cwd": "root",
    "output_name": "out.txt",
    "inspection": "read-only",
    "stdin": "none",
    "env": {
      "POLICY": "{{\"allow\":\"{root}\"}}"
    },
    "prompt_files": [
      {
        "name": "sys",
        "path": "sys.md",
        "template": "Role={role} literal={{\"ok\":true}}"
      }
    ],
    "output": { "source": "stdout", "parse": "raw" }
  }
}`
	writeCustomAgentDef(t, agentsDir, "braceagent", defJSON)
	config.ReloadAgentDefinitions()

	code, out, errOut := runAgentCmd(t, "check", "braceagent", "--json")
	if code != 0 {
		t.Fatalf("check braceagent --json exit=%d, want 0; out=%s; err=%s", code, out, errOut)
	}
	var res checkResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("unmarshal check json: %v\n%s", err, out)
	}
	if !res.Passed {
		t.Fatalf("expected passed=true: %+v", res)
	}
	wantArg := `{"role":"review","model":"example-model"}`
	if len(res.Preview.ReviewArgs) < 2 || res.Preview.ReviewArgs[1] != wantArg {
		t.Fatalf("review_args[1]=%q, want %q (full=%v)", res.Preview.ReviewArgs[1], wantArg, res.Preview.ReviewArgs)
	}
	if got := res.Preview.ReviewEnv["POLICY"]; !strings.HasPrefix(got, `{"allow":"`) || !strings.HasSuffix(got, `"}`) {
		t.Fatalf("review_env[POLICY]=%q, want unescaped single braces", got)
	}
	wantPF := `Role=PMQA literal={"ok":true}`
	if got := res.Preview.ReviewPromptFiles["sys"]; got != wantPF {
		t.Fatalf("review_prompt_files[sys]=%q, want %q", got, wantPF)
	}
}

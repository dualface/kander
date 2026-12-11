package launch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

func appendAgentDefDir(t *testing.T, dir string) {
	t.Helper()
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return append(slices.Clone(prev()), config.AgentDefinitionDir{Source: config.AgentSourceGlobal, Path: dir})
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
}

func disableBuiltinRename(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range config.EmbeddedAgentNames() {
		def := config.AgentFor(name)
		if def.RenameCommand == "" {
			continue
		}
		def.SchemaVersion = config.AgentSchemaVersion
		def.Name = name
		def.DefinitionDir = ""
		def.RenameCommand = ""
		data, err := json.Marshal(def)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	appendAgentDefDir(t, dir)
}

func installGlobalAgent(t *testing.T, name string, doc map[string]any) {
	t.Helper()
	dir := t.TempDir()
	doc["schema_version"] = 2
	doc["name"] = name
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	appendAgentDefDir(t, dir)
}

func installGlobalAgentDef(t *testing.T, name string, def config.AgentDefinition) {
	t.Helper()
	def.SchemaVersion = config.AgentSchemaVersion
	def.Name = name
	def.DefinitionDir = ""
	data, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	appendAgentDefDir(t, dir)
}

func TestBuiltinAgentArguments(t *testing.T) {
	session := AgentSession{Agent: "codex", Reference: "session-id"}
	for _, test := range []struct {
		agent         string
		start, resume []string
	}{
		{"codex", []string{"--model", "model", "--config", `model_reasoning_effort="high"`, "--dangerously-bypass-approvals-and-sandbox"}, []string{"resume", "--model", "model", "--config", `model_reasoning_effort="high"`, "--dangerously-bypass-approvals-and-sandbox", "session-id"}},
		{"claude", []string{"--model", "model", "--effort", "high", "--dangerously-skip-permissions", "--session-id", "session-id"}, []string{"--model", "model", "--effort", "high", "--dangerously-skip-permissions", "--resume", "session-id"}},
		{"grok", []string{"--model", "model", "--effort", "high", "--permission-mode", "bypassPermissions", "--session-id", "session-id"}, []string{"--model", "model", "--effort", "high", "--permission-mode", "bypassPermissions", "--resume", "session-id"}},
		{"cursor", []string{"--model", "model", "--trust", "--force", "--resume", "session-id"}, []string{"--model", "model", "--trust", "--force", "--resume", "session-id"}},
		{"devin", []string{"--model", "model", "--permission-mode", "dangerous", "--respect-workspace-trust", "false", "--"}, []string{"--model", "model", "--permission-mode", "dangerous", "--respect-workspace-trust", "false", "--resume", "session-id", "--"}},
		{"opencode", []string{"--model", "model", "--auto", "--prompt"}, []string{"--model", "model", "--session", "session-id", "--auto", "--prompt"}},
		{"kimi", []string{"--auto", "--model", "model"}, []string{"--auto", "--model", "model", "--session", "session-id"}},
		{"droid", []string{"--auto", "high"}, []string{"--auto", "high", "--resume", "session-id"}},
		{"agy", []string{"--model", "model", "--effort", "high", "--dangerously-skip-permissions", "--prompt-interactive"}, []string{"--conversation", "session-id", "--model", "model", "--effort", "high", "--dangerously-skip-permissions", "--prompt-interactive"}},
	} {
		t.Run(test.agent, func(t *testing.T) {
			session.Agent = test.agent
			for _, resume := range []bool{false, true} {
				want := test.start
				if resume {
					want = test.resume
				}
				got, err := agentArguments(test.agent, map[string]string{"standard_model": "model", "standard_effort": "high"}, "standard", session, resume)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("%q != %q: %v", got, want, err)
				}
			}
		})
	}
}

// The configuration accepts an agent whose program does not resolve, so the
// launch is the step that refuses it.
func TestRequireAgentProgramRefusesMissingExecutable(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-agent")
	installGlobalAgent(t, "custom", map[string]any{
		"path":    missing,
		"args":    map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
		"session": map[string]any{"mode": "generated"},
	})
	cfg := envConfig("custom", "tmux", nil)
	program, err := requireAgentProgram("custom", cfg)
	if program != nil || err == nil || err.Error() != config.Text("launch.agent_is_not_in_path", missing) {
		t.Fatalf("%+v %v", program, err)
	}
}

func TestAllocatedAgentSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake agents are POSIX shell scripts")
	}
	_, _, bin := setupBoard(t)
	allocator := filepath.Join(bin, "allocator")
	for _, test := range []struct {
		output, parse string
		exit          int
		bad           bool
		usePathToken  bool
	}{
		{"allocated-id", process.ParseRaw, 0, false, false},
		{"allocated-id", process.ParseRaw, 0, false, true},
		{`{"id":"json-id"}`, "json_field:id", 0, false, false},
		{`{"id":42}`, "json_field:id", 0, true, false},
		{"two\nlines", process.ParseRaw, 0, true, false},
		{"ok", process.ParseRaw, 1, true, false},
	} {
		script := "#!/bin/sh\nprintf '%s' '" + test.output + "'\nexit " + itoa(test.exit) + "\n"
		if err := os.WriteFile(allocator, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		cmd0 := allocator
		var prog *process.AgentProgram
		if test.usePathToken {
			cmd0 = "{path}"
			prog = &process.AgentProgram{Path: allocator}
		}
		id, err := allocateAgentSession(sessionLaunch{
			Program: prog,
			Definition: &config.AgentSessionDefinition{
				Mode: "allocated",
				Allocate: &config.SessionAllocate{
					Command: []string{cmd0, "literal $(no-shell)"},
					Output:  &process.OutputSpec{Source: process.SourceStdout, Parse: test.parse},
				},
			},
		})
		if (err != nil) != test.bad || (!test.bad && id == "") {
			t.Fatalf("id=%q err=%v", id, err)
		}
	}
}

func TestTemplateStartAppendsPromptAndUsesConfiguredProgram(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tmux fakes are POSIX")
	}
	root, _, bin := setupBoard(t)
	installGlobalAgent(t, "custom", map[string]any{
		"path":         filepath.Join(bin, "claude"),
		"process_name": "node",
		"args":         map[string]any{"start": []string{"--model", "{model}", "--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
		"session":      map[string]any{"mode": "generated"},
	})
	cfg := envConfig("custom", "tmux", nil)
	loadEffective = func() (*config.Config, error) { return cfg, nil }
	var got []string
	previous := newShellInvocation
	newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
		got = append([]string{p.Path}, args...)
		return previous(p, args, env)
	}
	t.Cleanup(func() { newShellInvocation = previous })
	id, _ := makeTodo(t, root, "custom-template")
	_, _, err := capture(t, func() error { return commandStart(root, "custom", "tmux", id) })
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != filepath.Join(bin, "claude") || got[1] != "--session-id" || !strings.Contains(got[len(got)-1], "UTF-8") {
		t.Fatalf("%q", got)
	}
}

func TestNoneSessionArgumentsDoNotReuseTerminalIdentity(t *testing.T) {
	installGlobalAgent(t, "noneagent", map[string]any{
		"path":    "noneagent",
		"args":    map[string]any{"start": []string{"--flag"}, "resume": []string{"--flag"}},
		"session": map[string]any{"mode": "none"},
	})
	cfg := config.DefaultConfig()
	args, err := agentArguments("noneagent", nil, "small", AgentSession{Agent: "noneagent", Reference: "terminal-marker"}, false, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range args {
		if arg == "--resume" || arg == "--session-id" || arg == "terminal-marker" {
			t.Fatalf("none passed session identity: %q", args)
		}
	}
}

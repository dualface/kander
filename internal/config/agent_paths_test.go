package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
)

func TestExpandDefDirPathValidation(t *testing.T) {
	defDir := t.TempDir()
	got, err := ExpandDefDirPath(defDir, "{def_dir}/scripts/wrap.sh")
	if err != nil {
		t.Fatalf("ExpandDefDirPath valid: %v", err)
	}
	want := filepath.Join(defDir, "scripts", "wrap.sh")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	bad := []struct {
		name   string
		defDir string
		raw    string
	}{
		{"empty-defdir", "", "{def_dir}/wrap.sh"},
		{"bare-defdir", defDir, "{def_dir}"},
		{"prefix-before-defdir", defDir, "foo/{def_dir}/wrap.sh"},
		{"backslash", defDir, `{def_dir}\wrap.cmd`},
		{"dotdot-escape", defDir, "{def_dir}/../outside.sh"},
		{"nested-escape", defDir, "{def_dir}/a/../../outside.sh"},
		{"dot-only", defDir, "{def_dir}/."},
		{"empty-rel", defDir, "{def_dir}/"},
		{"extra-brace", defDir, "{def_dir}/{path}"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ExpandDefDirPath(tc.defDir, tc.raw); err == nil {
				t.Fatalf("expected error for %q (defDir=%q)", tc.raw, tc.defDir)
			}
		})
	}
}

func TestDefDirRejectedInBuiltinAndAllowedInGlobal(t *testing.T) {
	defDir := t.TempDir()
	cases := []struct {
		name  string
		patch func(map[string]any)
	}{
		{"path", func(d map[string]any) { d["path"] = "{def_dir}/scripts/run.sh" }},
		{"args-start", func(d map[string]any) {
			d["args"] = map[string]any{"start": []string{"--cfg={def_dir}/cfg.json"}, "resume": []string{}}
		}},
		{"env", func(d map[string]any) {
			d["env"] = map[string]any{"PLUGIN_DIR": "{def_dir}"}
		}},
		{"allocate-cmd0", func(d map[string]any) {
			d["session"] = map[string]any{
				"mode":     "allocated",
				"allocate": map[string]any{"command": []string{"{def_dir}/alloc.sh", "--dir", "{def_dir}"}},
			}
		}},
		{"discovery-cmd0", func(d map[string]any) {
			d["session"] = map[string]any{
				"mode": "discovered",
				"discovery": map[string]any{
					"command": []string{"{def_dir}/discover.sh", "--phase", "{phase}", "--dir", "{def_dir}"},
					"format":  "lines",
				},
			}
		}},
		{"review-path-and-args", func(d map[string]any) {
			args := d["args"].(map[string]any)
			args["review"] = []string{"--cfg", "{def_dir}/review.json", "{instruction}"}
			d["review"] = map[string]any{
				"path":        "{def_dir}/review.sh",
				"cwd":         "root",
				"output_name": "out.txt",
				"stdin":       "none",
				"env":         map[string]any{"REV_DIR": "{def_dir}"},
				"output":      map[string]any{"source": "stdout", "parse": "raw"},
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := minimalExternalAgentDoc("demo")
			doc["models"] = nil
			tc.patch(doc)
			data, _ := json.Marshal(doc)
			// Built-in (defDir == "") must reject.
			if _, err := parseAgentDefinitionFileWithDir("demo.json", "demo", "", data); err == nil {
				t.Fatalf("built-in must reject {def_dir} in %s", tc.name)
			}
			// Global (defDir != "") must accept and preserve raw {def_dir}.
			def, err := parseAgentDefinitionFileWithDir("demo.json", "demo", defDir, data)
			if err != nil {
				t.Fatalf("global must accept {def_dir} in %s: %v", tc.name, err)
			}
			if def.DefinitionDir != defDir {
				t.Fatalf("DefinitionDir = %q, want %q", def.DefinitionDir, defDir)
			}
		})
	}
}

func TestResolveExecutableRejectsSymlinkAndDirectory(t *testing.T) {
	defDir := t.TempDir()
	outside := t.TempDir()

	// Create a real executable inside defDir.
	scriptName := "wrap.sh"
	if runtime.GOOS == "windows" {
		scriptName = "wrap.cmd"
	}
	realScript := filepath.Join(defDir, scriptName)
	if err := os.WriteFile(realScript, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	def := AgentDefinition{
		Name:          "demo",
		Path:          "{def_dir}/" + scriptName,
		DefinitionDir: defDir,
	}
	prog, err := ResolveAgentProgram(def)
	if err != nil || prog == nil || prog.Path != realScript {
		t.Fatalf("ResolveAgentProgram valid = %v, %v; want %q", prog, err, realScript)
	}
	// Original def.Path must remain unchanged.
	if def.Path != "{def_dir}/"+scriptName {
		t.Fatalf("def.Path mutated to %q", def.Path)
	}

	// Directory at target must fail with error.
	subDir := filepath.Join(defDir, "adir")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveExecutablePath(def, "{def_dir}/adir", nil); err == nil {
		t.Fatal("directory target must fail")
	}

	// Symlink inside defDir pointing outside must fail with error.
	outsideTarget := filepath.Join(outside, scriptName)
	if err := os.WriteFile(outsideTarget, []byte("#!/bin/sh\necho bad\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(defDir, "link-"+scriptName)
	if err := os.Symlink(outsideTarget, linkPath); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := ResolveExecutablePath(def, "{def_dir}/link-"+scriptName, nil); err == nil {
		t.Fatal("symlink target must fail")
	}

	// {path} resolves to agentBin when provided, or falls back to def.Path.
	overrideBin := &process.AgentProgram{Path: "/override/bin"}
	got, err := ResolveHelperProgram(def, "{path}", overrideBin)
	if err != nil || got != overrideBin {
		t.Fatalf("ResolveHelperProgram({path}, override) = %v, %v", got, err)
	}
	got, err = ResolveHelperProgram(def, "{path}", nil)
	if err != nil || got == nil || got.Path != realScript {
		t.Fatalf("ResolveHelperProgram({path}, nil) = %v, %v; want %q", got, err, realScript)
	}
}

func TestAgentEnvValidationAndExpansion(t *testing.T) {
	defDir := t.TempDir()
	for _, key := range []string{"KANDER_EXECUTION_ID", "kander_execution_id", "KANDER_COORDINATOR_EXECUTION_ID", "Kander_Coordinator_Execution_Id", "1BAD", "A-B"} {
		doc := minimalExternalAgentDoc("demo")
		doc["models"] = nil
		doc["env"] = map[string]any{key: "val"}
		data, _ := json.Marshal(doc)
		if _, err := parseAgentDefinitionFileWithDir("demo.json", "demo", defDir, data); err == nil {
			t.Fatalf("env key %q must be rejected", key)
		}
	}

	got := ExpandAgentEnv(map[string]string{
		"MODEL":       "{model}",
		"EFFORT":      "{effort}",
		"EMPTY_SESS":  "{session=}",
		"DROP_SESS":   "{session}",
		"BIN":         "{path}",
		"PLUGIN":      "{def_dir}/cfg",
		"CWD_TASK":    "{cwd}:{task_id}",
		"NO_RECURSE":  "{model}",
	}, AgentEnvValues{
		Model:  "{effort}",
		CWD:    "/repo",
		TaskID: "t-1",
		DefDir: "/share/agents",
		Path:   "/usr/bin/agent",
	})
	want := map[string]string{
		"MODEL":      "{effort}",
		"EMPTY_SESS": "",
		"BIN":        "/usr/bin/agent",
		"PLUGIN":     "/share/agents/cfg",
		"CWD_TASK":   "/repo:t-1",
		"NO_RECURSE": "{effort}",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExpandAgentEnv = %#v, want %#v", got, want)
	}
}

func TestPanePromptDeliveryRejectsPromptPlaceholders(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start []string
		res   []string
	}{
		{"start-prompt", []string{"--p", "{prompt}"}, []string{}},
		{"start-prompt-file", []string{"--pf", "{prompt_file}"}, []string{}},
		{"resume-prompt", []string{}, []string{"{prompt}"}},
		{"resume-prompt-file", []string{}, []string{"{prompt_file}"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := minimalExternalAgentDoc("demo")
			doc["models"] = nil
			doc["args"] = map[string]any{"start": tc.start, "resume": tc.res}
			doc["prompt_delivery"] = map[string]any{
				"mode":  "pane",
				"ready": map[string]any{"match": ">", "timeout_ms": 5000},
			}
			data, _ := json.Marshal(doc)
			if _, err := parseAgentDefinitionFile("demo.json", "demo", data); err == nil {
				t.Fatalf("pane mode must reject %s", tc.name)
			}
		})
	}
}

func TestAllocateTimeoutAndSourceValidation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		timeoutMS int
		source    string
		bad       bool
	}{
		{"default", 0, "stdout", false},
		{"min", 1000, "stdout", false},
		{"max", 120000, "stdout", false},
		{"too-low", 999, "stdout", true},
		{"too-high", 120001, "stdout", true},
		{"stderr-rejected", 5000, "stderr", true},
		{"file-rejected", 5000, "file", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := minimalExternalAgentDoc("demo")
			doc["models"] = nil
			doc["session"] = map[string]any{
				"mode": "allocated",
				"allocate": map[string]any{
					"command":    []string{"{path}", "create"},
					"timeout_ms": tc.timeoutMS,
					"output":     map[string]any{"source": tc.source, "parse": "last_line"},
				},
			}
			data, _ := json.Marshal(doc)
			_, err := parseAgentDefinitionFile("demo.json", "demo", data)
			if (err != nil) != tc.bad {
				t.Fatalf("err = %v, bad = %v", err, tc.bad)
			}
		})
	}
}

func TestExpandHelperArgsAndParseSessionList(t *testing.T) {
	got := ExpandHelperArgs(
		[]string{"--phase", "{phase}", "--prompt-file", "{prompt_file}", "--cwd", "{cwd}"},
		map[string]string{"phase": "snapshot", "prompt_file": "", "cwd": "/work"},
	)
	if !slices.Equal(got, []string{"--phase", "snapshot", "--cwd", "/work"}) {
		t.Fatalf("ExpandHelperArgs = %q", got)
	}

	disc := &SessionDiscovery{
		Format:  "jsonl",
		IDField: "id",
		Match:   []DiscoveryMatch{{Field: "task", Equals: "{task_id}"}},
	}
	ids, err := ParseSessionList(disc, "{\"id\":\"s1\",\"task\":\"t1\"}\n{\"id\":\"s2\",\"task\":\"t2\"}\n", "/work", "t1")
	if err != nil || !slices.Equal(ids, []string{"s1"}) {
		t.Fatalf("ParseSessionList = %q, %v", ids, err)
	}
	if !ValidSessionReference("chat_01:ab-cd.ef") || ValidSessionReference("bad id") {
		t.Fatal("ValidSessionReference mismatch")
	}
	if !strings.Contains(strings.Join(ReviewArgvPlaceholders(nil), ","), "def_dir") ||
		!strings.Contains(strings.Join(ReviewEnvPlaceholders(), ","), "def_dir") {
		t.Fatal("review placeholders missing def_dir")
	}
}

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestExpandDefDirPathValidation(t *testing.T) {
	defDir := t.TempDir()
	got, err := ExpandDefDirPath(defDir, "{def_dir}/scripts/wrap.sh")
	testassert.NoErr(t, err, "ExpandDefDirPath valid")
	want := filepath.Join(defDir, "scripts", "wrap.sh")
	testassert.Eq(t, got, want)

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
			testassert.Err(t, testassert.ErrOf(ExpandDefDirPath(tc.defDir, tc.raw)), "expected error for %q (defDir=%q)", tc.raw, tc.defDir)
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
			testassert.
				// Built-in (defDir == "") must reject.
				Err(t, testassert.ErrOf(parseAgentDefinitionFileWithDir("demo.json", "demo", "", data)), "built-in must reject {def_dir} in %s", tc.name)
			// Global (defDir != "") must accept and preserve raw {def_dir}.
			def, err := parseAgentDefinitionFileWithDir("demo.json", "demo", defDir, data)
			testassert.NoErr(t, err, "global must accept {def_dir} in %s", tc.name)
			testassert.Eq(t, def.DefinitionDir, defDir, "DefinitionDir = %q, want %q", def.DefinitionDir, defDir)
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
	testassert.NoErr(t, os.WriteFile(realScript, []byte("#!/bin/sh\necho ok\n"), 0o755))
	def := AgentDefinition{
		Name:          "demo",
		Path:          "{def_dir}/" + scriptName,
		DefinitionDir: defDir,
	}
	prog, err := ResolveAgentProgram(def)
	testassert.False(t, err != nil || prog == nil || prog.Path != realScript, "ResolveAgentProgram valid = %v, %v; want %q", prog, err, realScript)
	testassert.Eq(t, // Original def.Path must remain unchanged.
		def.Path, "{def_dir}/"+scriptName, "def.Path mutated to %q", def.Path)

	// Directory at target must fail with error.
	subDir := filepath.Join(defDir, "adir")
	testassert.NoErr(t, os.Mkdir(subDir, 0o755))
	testassert.Err(t, testassert.ErrOf(ResolveExecutablePath(def, "{def_dir}/adir", nil)), "directory target must fail")

	// Symlink inside defDir pointing outside must fail with error.
	outsideTarget := filepath.Join(outside, scriptName)
	testassert.NoErr(t, os.WriteFile(outsideTarget, []byte("#!/bin/sh\necho bad\n"), 0o755))
	linkPath := filepath.Join(defDir, "link-"+scriptName)
	if err := os.Symlink(outsideTarget, linkPath); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	testassert.Err(t, testassert.ErrOf(ResolveExecutablePath(def, "{def_dir}/link-"+scriptName, nil)), "symlink target must fail")

	// {path} resolves to agentBin when provided, or falls back to def.Path.
	overrideBin := &process.AgentProgram{Path: "/override/bin"}
	got, err := ResolveHelperProgram(def, "{path}", overrideBin)
	testassert.False(t, err != nil || got != overrideBin, "ResolveHelperProgram({path}, override) = %v, %v", got, err)
	got, err = ResolveHelperProgram(def, "{path}", nil)
	testassert.False(t, err != nil || got == nil || got.Path != realScript, "ResolveHelperProgram({path}, nil) = %v, %v; want %q", got, err, realScript)
}

func TestAgentEnvValidationAndExpansion(t *testing.T) {
	defDir := t.TempDir()
	for _, key := range []string{"KANDER_EXECUTION_ID", "kander_execution_id", "KANDER_COORDINATOR_EXECUTION_ID", "Kander_Coordinator_Execution_Id", "1BAD", "A-B"} {
		doc := minimalExternalAgentDoc("demo")
		doc["models"] = nil
		doc["env"] = map[string]any{key: "val"}
		data, _ := json.Marshal(doc)
		testassert.Err(t, testassert.ErrOf(parseAgentDefinitionFileWithDir("demo.json", "demo", defDir, data)), "env key %q must be rejected", key)
	}

	got := ExpandAgentEnv(map[string]string{
		"MODEL":      "{model}",
		"EFFORT":     "{effort}",
		"EMPTY_SESS": "{session=}",
		"DROP_SESS":  "{session}",
		"BIN":        "{path}",
		"PLUGIN":     "{def_dir}/cfg",
		"CWD_TASK":   "{cwd}:{task_id}",
		"NO_RECURSE": "{model}",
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
	testassert.DeepEq(t, got, want, "ExpandAgentEnv = %#v, want %#v", got, want)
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
			testassert.Err(t, testassert.ErrOf(parseAgentDefinitionFile("demo.json", "demo", data)), "pane mode must reject %s", tc.name)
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
			testassert.Eq(t, (err != nil), tc.bad, "err = %v, bad = %v", err, tc.bad)
		})
	}
}

func TestExpandHelperArgsAndParseSessionList(t *testing.T) {
	got := ExpandHelperArgs(
		[]string{"--phase", "{phase}", "--prompt-file", "{prompt_file}", "--cwd", "{cwd}"},
		map[string]string{"phase": "snapshot", "prompt_file": "", "cwd": "/work"},
	)
	testassert.True(t, slices.Equal(got, []string{"--phase", "snapshot", "--cwd", "/work"}), "ExpandHelperArgs = %q", got)

	disc := &SessionDiscovery{
		Format:  "jsonl",
		IDField: "id",
		Match:   []DiscoveryMatch{{Field: "task", Equals: "{task_id}"}},
	}
	ids, err := ParseSessionList(disc, "{\"id\":\"s1\",\"task\":\"t1\"}\n{\"id\":\"s2\",\"task\":\"t2\"}\n", "/work", "t1")
	testassert.False(t, err != nil || !slices.Equal(ids, []string{"s1"}), "ParseSessionList = %q, %v", ids, err)
	testassert.False(t, !ValidSessionReference("chat_01:ab-cd.ef") || ValidSessionReference("bad id"), "ValidSessionReference mismatch")
	testassert.False(t, !strings.Contains(strings.Join(ReviewArgvPlaceholders(nil), ","), "def_dir") ||
		!strings.Contains(strings.Join(ReviewEnvPlaceholders(), ","), "def_dir"), "review placeholders missing def_dir")
}

func TestAgentConfigDirValidation(t *testing.T) {
	for _, tt := range []struct {
		name, agent, value string
		ok                 bool
		want               string
	}{
		{"absolute", "codex", filepath.Join(t.TempDir(), "codex"), true, ""},
		{"tilde", "claude", "~", true, ""},
		{"tilde prefix", "pi", "~/.config/pi", true, ""},
		{"relative", "codex", "codex", false, ""},
		{"control", "codex", "/tmp/a\nb", false, ""},
		{"fixed directory", "cursor", filepath.Join(t.TempDir(), "cursor"), true, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fields := map[string]any{"config_dir": tt.value}
			got, err := agentHostEntries(map[string]any{tt.agent: fields})
			testassert.Eq(t, tt.ok, (err == nil), "err=%v want ok=%v", err, tt.ok)
			testassert.False(t, err != nil && !strings.Contains(err.Error(), tt.agent), "error does not name the agent: %v", err)
			if tt.agent == "cursor" && got["cursor"].ConfigDir != "" {
				t.Fatalf("fixed cursor config_dir should be ignored, got %+v", got["cursor"])
			}
		})
	}
}

func TestEmbeddedConfigHomeValidation(t *testing.T) {
	load := func(home map[string]any) error {
		def := map[string]any{
			"schema_version":  2,
			"name":            "demo",
			"path":            "demo",
			"process_name":    "demo",
			"args":            map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"-"}},
			"review":          map[string]any{"cwd": "root", "output_name": "output.txt", "inspection": "read-only", "output": map[string]any{"source": "stdout", "parse": "raw"}},
			"session":         map[string]any{"mode": "generated"},
			"display_name":    "Demo",
			"program_status":  map[string]any{"reports": false},
			"prompt_delivery": map[string]any{"mode": "argv"},
			"rules":           map[string]any{"project": "AGENTS.md", "integration": "markdown-reference"},
			"config_home":     home,
		}
		data, _ := json.Marshal(def)
		_, _, err := loadEmbeddedAgentsFrom(fstest.MapFS{
			"index.json": &fstest.MapFile{Data: []byte(`["demo"]`)},
			"demo.json":  &fstest.MapFile{Data: data},
		})
		return err
	}
	testassert.NoErr(t, load(map[string]any{"default": ".demo", "env": []any{map[string]any{"name": "DEMO_HOME"}}}), "valid declaration rejected")
	for _, tt := range []struct {
		name string
		home map[string]any
		want string
	}{
		{"absolute default", map[string]any{"default": "/demo"}, "config_home.default"},
		{"bad env name", map[string]any{"default": ".demo", "env": []any{map[string]any{"name": "demo-home"}}}, "config_home.env.name"},
		{"escaping join", map[string]any{"default": ".demo", "env": []any{map[string]any{"name": "XDG", "join": "../x"}}}, "config_home.env.join"},
		{"fixed with env", map[string]any{"default": ".demo", "fixed": true, "env": []any{map[string]any{"name": "DEMO_HOME"}}}, "config_home.fixed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := load(tt.home); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err=%v want %s", err, tt.want)
			}
		})
	}
}

func TestOverlayAgentFieldOwners(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	overlay := filepath.Join(work, OverlayFilename)
	data := `{"agents":{"pi":{"config_dir":"/tmp/pi"},"codex":{"path":"codex"},"claude":{"config_dir":"~/c"}}}`
	testassert.NoErr(t, os.WriteFile(overlay, []byte(data), 0o600))
	file, names, err := OverlayAgentFieldOwners("config_dir")
	testassert.NoErr(t, err)
	testassert.False(t, !sameFile(t, file, overlay) || !slices.Equal(names, []string{"claude", "pi"}), "file=%q names=%v", file, names)
}

func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

func TestOverlayConfigDirNeverMerged(t *testing.T) {
	scope := map[string]any{"agents": map[string]any{"codex": map[string]any{"config_dir": "/scope/codex"}}}
	overlay := map[string]any{"agents": map[string]any{
		"codex":  map[string]any{"config_dir": "relative"},
		"claude": map[string]any{"config_dir": "/overlay/claude"},
	}}
	merged, err := mergeOverlayRaw(scope, overlay)
	testassert.NoErr(t, err)
	agents := merged["agents"].(map[string]any)
	testassert.Eq(t, agents["codex"].(map[string]any)["config_dir"], "/scope/codex", "scope value lost")
	testassert.NoKey(t, agents, "claude", "overlay agent with only config_dir merged")
	testassert.HasKey(t, overlay["agents"].(map[string]any)["codex"].(map[string]any), "config_dir", "caller overlay modified")
}

func TestOverlayConfigDirOnlyAgentValidates(t *testing.T) {
	overlay := map[string]any{"agents": map[string]any{"myagent": map[string]any{"config_dir": "~/agent"}}}
	cfg, err := MergeScopeAndOverlay(DefaultConfig(), overlay)
	testassert.NoErr(t, err, "config_dir-only overlay agent failed validation")
	testassert.NoKey(t, cfg.Agents, "myagent", "empty overlay agent merged")
}

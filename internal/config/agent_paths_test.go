package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestExpandDefDirPathValidation(t *testing.T) {
	defDir := t.TempDir()
	got, err := ExpandDefDirPath(defDir, "{def_dir}/scripts/wrap.sh")
	testassert.NoErr(t, err, "ExpandDefDirPath valid")
	testassert.Eq(t, got, filepath.Join(defDir, "scripts", "wrap.sh"))

	for _, tc := range []struct{ name, defDir, raw string }{
		{"empty-defdir", "", "{def_dir}/wrap.sh"},
		{"bare-defdir", defDir, "{def_dir}"},
		{"prefix-before-defdir", defDir, "foo/{def_dir}/wrap.sh"},
		{"backslash", defDir, `{def_dir}\wrap.cmd`},
		{"dotdot-escape", defDir, "{def_dir}/../outside.sh"},
		{"nested-escape", defDir, "{def_dir}/a/../../outside.sh"},
		{"dot-only", defDir, "{def_dir}/."},
		{"empty-rel", defDir, "{def_dir}/"},
		{"extra-brace", defDir, "{def_dir}/{path}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testassert.Err(t, testassert.ErrOf(ExpandDefDirPath(tc.defDir, tc.raw)), "expected error for %q (defDir=%q)", tc.raw, tc.defDir)
		})
	}
}

func TestDefDirRejectedInBuiltinAndAllowedInGlobal(t *testing.T) {
	defDir := t.TempDir()
	for _, tc := range []struct {
		name  string
		patch func(map[string]any)
	}{
		{"path", func(d map[string]any) { d["path"] = "{def_dir}/scripts/run.sh" }},
		{"args-start", func(d map[string]any) {
			d["args"] = map[string]any{"start": []string{"--cfg={def_dir}/cfg.json"}, "resume": []string{}}
		}},
		{"env", func(d map[string]any) { d["env"] = map[string]any{"PLUGIN_DIR": "{def_dir}"} }},
		{"allocate-cmd0", func(d map[string]any) {
			d["session"] = map[string]any{"mode": "allocated", "allocate": map[string]any{"command": []string{"{def_dir}/alloc.sh", "--dir", "{def_dir}"}}}
		}},
		{"discovery-cmd0", func(d map[string]any) {
			d["session"] = map[string]any{"mode": "discovered", "discovery": map[string]any{"command": []string{"{def_dir}/discover.sh", "--phase", "{phase}", "--dir", "{def_dir}"}, "format": "lines"}}
		}},
		{"review-path-and-args", func(d map[string]any) {
			d["args"].(map[string]any)["review"] = []string{"--cfg", "{def_dir}/review.json", "{instruction}"}
			d["review"] = map[string]any{
				"path": "{def_dir}/review.sh", "cwd": "root", "output_name": "out.txt", "stdin": "none",
				"env": map[string]any{"REV_DIR": "{def_dir}"}, "output": map[string]any{"source": "stdout", "parse": "raw"},
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := minimalExternalAgentDoc("demo")
			doc["models"] = nil
			tc.patch(doc)
			data := testkit.MarshalJSON(t, doc)
			// Built-in (defDir == "") must reject.
			testassert.Err(t, testassert.ErrOf(parseAgentDefinitionFileWithDir("demo.json", "demo", "", data)), "built-in must reject {def_dir} in %s", tc.name)
			// Global (defDir != "") must accept and preserve raw {def_dir}.
			def, err := parseAgentDefinitionFileWithDir("demo.json", "demo", defDir, data)
			testassert.NoErr(t, err, "global must accept {def_dir} in %s", tc.name)
			testassert.Eq(t, def.DefinitionDir, defDir)
		})
	}
}

func TestResolveExecutableRejectsSymlinkAndDirectory(t *testing.T) {
	defDir, outside := t.TempDir(), t.TempDir()
	scriptName := "wrap.sh"
	if runtime.GOOS == "windows" {
		scriptName = "wrap.cmd"
	}
	realScript := testkit.WriteExecutable(t, defDir, scriptName, "#!/bin/sh\necho ok\n")
	def := AgentDefinition{Name: "demo", Path: "{def_dir}/" + scriptName, DefinitionDir: defDir}
	prog, err := ResolveAgentProgram(def)
	testassert.NoErr(t, err)
	testassert.NotNil(t, prog)
	testassert.Eq(t, prog.Path, realScript)
	// Original def.Path must remain unchanged.
	testassert.Eq(t, def.Path, "{def_dir}/"+scriptName)

	// Directory at target must fail with error.
	testassert.NoErr(t, os.Mkdir(filepath.Join(defDir, "adir"), 0o755))
	testassert.Err(t, testassert.ErrOf(ResolveExecutablePath(def, "{def_dir}/adir", nil)), "directory target must fail")

	// Symlink inside defDir pointing outside must fail with error.
	outsideTarget := testkit.WriteExecutable(t, outside, scriptName, "#!/bin/sh\necho bad\n")
	if err := os.Symlink(outsideTarget, filepath.Join(defDir, "link-"+scriptName)); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	testassert.Err(t, testassert.ErrOf(ResolveExecutablePath(def, "{def_dir}/link-"+scriptName, nil)), "symlink target must fail")

	// {path} resolves to agentBin when provided, or falls back to def.Path.
	overrideBin := &process.AgentProgram{Path: "/override/bin"}
	got, err := ResolveHelperProgram(def, "{path}", overrideBin)
	testassert.NoErr(t, err)
	testassert.Eq(t, got, overrideBin)
	got, err = ResolveHelperProgram(def, "{path}", nil)
	testassert.NoErr(t, err)
	testassert.NotNil(t, got)
	testassert.Eq(t, got.Path, realScript)
}

func TestAgentEnvValidationAndExpansion(t *testing.T) {
	defDir := t.TempDir()
	for _, key := range []string{"KANDER_EXECUTION_ID", "kander_execution_id", "KANDER_COORDINATOR_EXECUTION_ID", "Kander_Coordinator_Execution_Id", "1BAD", "A-B"} {
		doc := minimalExternalAgentDoc("demo")
		doc["models"] = nil
		doc["env"] = map[string]any{key: "val"}
		testassert.Err(t, testassert.ErrOf(parseAgentDefinitionFileWithDir("demo.json", "demo", defDir, testkit.MarshalJSON(t, doc))), "env key %q must be rejected", key)
	}

	got := ExpandAgentEnv(map[string]string{
		"MODEL": "{model}", "EFFORT": "{effort}", "EMPTY_SESS": "{session=}", "DROP_SESS": "{session}",
		"BIN": "{path}", "PLUGIN": "{def_dir}/cfg", "CWD_TASK": "{cwd}:{task_id}", "NO_RECURSE": "{model}",
	}, AgentEnvValues{Model: "{effort}", CWD: "/repo", TaskID: "t-1", DefDir: "/share/agents", Path: "/usr/bin/agent"})
	want := map[string]string{
		"MODEL": "{effort}", "EMPTY_SESS": "", "BIN": "/usr/bin/agent",
		"PLUGIN": "/share/agents/cfg", "CWD_TASK": "/repo:t-1", "NO_RECURSE": "{effort}",
	}
	testassert.DeepEq(t, got, want)
}

func TestPanePromptDeliveryRejectsPromptPlaceholders(t *testing.T) {
	for _, tc := range []struct {
		name       string
		start, res []string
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
			doc["prompt_delivery"] = map[string]any{"mode": "pane", "ready": map[string]any{"match": ">", "timeout_ms": 5000}}
			testassert.Err(t, testassert.ErrOf(parseAgentDoc(t, "demo", doc)), "pane mode must reject %s", tc.name)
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
		{"default", 0, "stdout", false}, {"min", 1000, "stdout", false}, {"max", 120000, "stdout", false},
		{"too-low", 999, "stdout", true}, {"too-high", 120001, "stdout", true},
		{"stderr-rejected", 5000, "stderr", true}, {"file-rejected", 5000, "file", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := minimalExternalAgentDoc("demo")
			doc["models"] = nil
			doc["session"] = map[string]any{
				"mode": "allocated",
				"allocate": map[string]any{
					"command": []string{"{path}", "create"}, "timeout_ms": tc.timeoutMS,
					"output": map[string]any{"source": tc.source, "parse": "last_line"},
				},
			}
			_, err := parseAgentDoc(t, "demo", doc)
			testassert.Eq(t, err != nil, tc.bad, "err = %v", err)
		})
	}
}

func TestExpandHelperArgsAndParseSessionList(t *testing.T) {
	got := ExpandHelperArgs(
		[]string{"--phase", "{phase}", "--prompt-file", "{prompt_file}", "--cwd", "{cwd}"},
		map[string]string{"phase": "snapshot", "prompt_file": "", "cwd": "/work"},
	)
	testassert.DeepEq(t, got, []string{"--phase", "snapshot", "--cwd", "/work"})

	disc := &SessionDiscovery{Format: "jsonl", IDField: "id", Match: []DiscoveryMatch{{Field: "task", Equals: "{task_id}"}}}
	ids, err := ParseSessionList(disc, "{\"id\":\"s1\",\"task\":\"t1\"}\n{\"id\":\"s2\",\"task\":\"t2\"}\n", "/work", "t1")
	testassert.NoErr(t, err)
	testassert.DeepEq(t, ids, []string{"s1"})
	testassert.True(t, ValidSessionReference("chat_01:ab-cd.ef"))
	testassert.False(t, ValidSessionReference("bad id"))
	testassert.Contains(t, strings.Join(ReviewArgvPlaceholders(nil), ","), "def_dir")
	testassert.Contains(t, strings.Join(ReviewEnvPlaceholders(), ","), "def_dir")
}

func TestAgentConfigDirValidation(t *testing.T) {
	for _, tt := range []struct {
		name, agent, value string
		ok                 bool
	}{
		{"absolute", "codex", filepath.Join(t.TempDir(), "codex"), true},
		{"tilde", "claude", "~", true},
		{"tilde prefix", "pi", "~/.config/pi", true},
		{"relative", "codex", "codex", false},
		{"control", "codex", "/tmp/a\nb", false},
		{"fixed directory", "cursor", filepath.Join(t.TempDir(), "cursor"), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := agentHostEntries(map[string]any{tt.agent: map[string]any{"config_dir": tt.value}})
			testassert.Eq(t, err == nil, tt.ok, "err=%v", err)
			if err != nil {
				testassert.ErrContains(t, err, tt.agent)
			}
			if tt.agent == "cursor" {
				testassert.Eq(t, got["cursor"].ConfigDir, "", "fixed cursor config_dir should be ignored")
			}
		})
	}
}

func TestEmbeddedConfigHomeValidation(t *testing.T) {
	load := func(home map[string]any) error {
		def := map[string]any{
			"schema_version": 2, "name": "demo", "path": "demo", "process_name": "demo", "display_name": "Demo",
			"args":            map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"-"}},
			"review":          map[string]any{"cwd": "root", "output_name": "output.txt", "inspection": "read-only", "output": map[string]any{"source": "stdout", "parse": "raw"}},
			"session":         map[string]any{"mode": "generated"},
			"program_status":  map[string]any{"reports": false},
			"prompt_delivery": map[string]any{"mode": "argv"},
			"rules":           map[string]any{"project": "AGENTS.md", "integration": "markdown-reference"},
			"config_home":     home,
		}
		_, err := loadEmbeddedDoc(t, "demo", def)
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
		t.Run(tt.name, func(t *testing.T) { testassert.ErrContains(t, load(tt.home), tt.want) })
	}
}

func TestOverlayAgentFieldOwners(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	overlay := filepath.Join(work, OverlayFilename)
	testkit.WriteConfig(t, overlay, `{"agents":{"pi":{"config_dir":"/tmp/pi"},"codex":{"path":"codex"},"claude":{"config_dir":"~/c"}}}`)
	file, names, err := OverlayAgentFieldOwners("config_dir")
	testassert.NoErr(t, err)
	testassert.True(t, sameFile(t, file, overlay), "file=%q", file)
	testassert.DeepEq(t, names, []string{"claude", "pi"})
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
	testassert.Eq(t, agents["codex"].(map[string]any)["config_dir"], any("/scope/codex"), "scope value lost")
	testassert.NoKey(t, agents, "claude", "overlay agent with only config_dir merged")
	testassert.HasKey(t, overlay["agents"].(map[string]any)["codex"].(map[string]any), "config_dir", "caller overlay modified")
}

func TestOverlayConfigDirOnlyAgentValidates(t *testing.T) {
	overlay := map[string]any{"agents": map[string]any{"myagent": map[string]any{"config_dir": "~/agent"}}}
	cfg, err := MergeScopeAndOverlay(DefaultConfig(), overlay)
	testassert.NoErr(t, err, "config_dir-only overlay agent failed validation")
	testassert.NoKey(t, cfg.Agents, "myagent", "empty overlay agent merged")
}

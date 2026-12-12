package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/terminal"
)

const agentPluginHelperSource = `package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "--version":
		fmt.Println("herdr 1.0")
	case "mux":
		runMux(os.Args[2:])
	case "cli":
		runCLI(os.Args[2:])
	case "discover":
		runDiscover(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown mode: %s\n", os.Args[1])
		os.Exit(2)
	}
}

func runMux(args []string) {
	state := os.Getenv("FAKEMUX_STATE")
	if len(args) == 0 {
		os.Exit(2)
	}
	appendFile(filepath.Join(state, "calls.log"), strings.Join(args, " ")+"\n")
	paneDir := func(p string) string { return filepath.Join(state, "panes", p) }

	switch args[0] {
	case "--version":
		fmt.Println("fakemux 1.0")
	case "new":
		countPath := filepath.Join(state, "count")
		raw, _ := os.ReadFile(countPath)
		n, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
		n++
		_ = os.WriteFile(countPath, []byte(strconv.Itoa(n)), 0o600)
		p := fmt.Sprintf("p%d", n)
		w := fmt.Sprintf("w%d", n)
		dir := paneDir(p)
		_ = os.MkdirAll(dir, 0o700)
		_ = os.WriteFile(filepath.Join(dir, "window"), []byte(w), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "command"), []byte("fakeagent"), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "dead"), []byte("0"), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "output"), nil, 0o600)
		if len(args) > 1 {
			_ = os.WriteFile(filepath.Join(dir, "cwd"), []byte(args[1]), 0o600)
		}
		fmt.Printf("%s\t%s\n", w, p)
	case "run":
		if len(args) < 3 {
			os.Exit(2)
		}
		dir := paneDir(args[1])
		if _, err := os.Stat(dir); err != nil {
			fmt.Fprintf(os.Stderr, "no such pane: %s\n", args[1])
			os.Exit(1)
		}
		_ = os.WriteFile(filepath.Join(dir, "launched"), []byte(args[2]), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "command"), []byte("fakeagent"), 0o600)
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			ps := "powershell.exe"
			if _, err := exec.LookPath(ps); err != nil {
				ps = "pwsh.exe"
			}
			cmd = exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command", args[2])
		} else {
			cmd = exec.Command("sh", "-c", args[2])
		}
		if cwdBytes, err := os.ReadFile(filepath.Join(dir, "cwd")); err == nil && strings.TrimSpace(string(cwdBytes)) != "" {
			cmd.Dir = strings.TrimSpace(string(cwdBytes))
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "fakeagent child failed: %v\n%s\n", err, string(out))
			os.Exit(1)
		}
	case "meta-set":
		dir := paneDir(args[1])
		_ = os.WriteFile(filepath.Join(dir, "marker"), []byte(args[2]), 0o600)
	case "meta-get":
		dir := paneDir(args[1])
		if _, err := os.Stat(dir); err != nil {
			fmt.Fprintf(os.Stderr, "no such pane: %s\n", args[1])
			os.Exit(1)
		}
		data, err := os.ReadFile(filepath.Join(dir, "marker"))
		if err != nil {
			os.Exit(4)
		}
		fmt.Print(string(data))
	case "facts":
		dir := paneDir(args[1])
		if _, err := os.Stat(dir); err != nil {
			fmt.Fprintf(os.Stderr, "no such pane: %s\n", args[1])
			os.Exit(1)
		}
		cmd, _ := os.ReadFile(filepath.Join(dir, "command"))
		dead, _ := os.ReadFile(filepath.Join(dir, "dead"))
		fmt.Printf("%s\t0\t%s\n", strings.TrimSpace(string(cmd)), strings.TrimSpace(string(dead)))
	case "read":
		data, _ := os.ReadFile(filepath.Join(paneDir(args[1]), "output"))
		fmt.Print(string(data))
	case "type":
		dir := paneDir(args[1])
		appendFile(filepath.Join(dir, "output"), args[2])
		if args[2] == "/exit" {
			_ = os.WriteFile(filepath.Join(dir, "dead"), []byte("1"), 0o600)
		}
	case "key":
		appendFile(filepath.Join(paneDir(args[1]), "output"), "\n")
	case "topology":
		dir := paneDir(args[1])
		if _, err := os.Stat(dir); err != nil {
			fmt.Fprintf(os.Stderr, "no such pane: %s\n", args[1])
			os.Exit(1)
		}
		w, _ := os.ReadFile(filepath.Join(dir, "window"))
		fmt.Printf("%s\t1\n", strings.TrimSpace(string(w)))
	case "exists":
		entries, _ := os.ReadDir(filepath.Join(state, "panes"))
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			w, _ := os.ReadFile(filepath.Join(state, "panes", e.Name(), "window"))
			if strings.TrimSpace(string(w)) == args[1] {
				os.Exit(0)
			}
		}
		fmt.Fprintf(os.Stderr, "no such window: %s\n", args[1])
		os.Exit(1)
	case "list":
		entries, _ := os.ReadDir(filepath.Join(state, "panes"))
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			dir := filepath.Join(state, "panes", e.Name())
			w, _ := os.ReadFile(filepath.Join(dir, "window"))
			cmd, _ := os.ReadFile(filepath.Join(dir, "command"))
			dead, _ := os.ReadFile(filepath.Join(dir, "dead"))
			marker, _ := os.ReadFile(filepath.Join(dir, "marker"))
			fmt.Printf("%s\t%s\t%s\t%s\t%s\n", e.Name(), strings.TrimSpace(string(w)), strings.TrimSpace(string(cmd)), strings.TrimSpace(string(dead)), strings.TrimSpace(string(marker)))
		}
	case "focus":
		appendFile(filepath.Join(state, "focus.log"), args[1]+" "+args[2]+"\n")
	case "close":
		entries, _ := os.ReadDir(filepath.Join(state, "panes"))
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			dir := filepath.Join(state, "panes", e.Name())
			w, _ := os.ReadFile(filepath.Join(dir, "window"))
			if strings.TrimSpace(string(w)) == args[1] {
				_ = os.RemoveAll(dir)
			}
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown mux cmd: %s\n", args[0])
		os.Exit(2)
	}
}

func runCLI(args []string) {
	if len(args) > 0 && args[0] == "--version" {
		fmt.Println("fakeagent 1.0.0")
		return
	}
	if len(args) > 0 && args[0] == "--review" {
		runtimeDir := ""
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "--runtime" {
				runtimeDir = args[i+1]
			}
		}
		if runtimeDir != "" {
			contract, err := os.ReadFile(filepath.Join(runtimeDir, "review-contract.md"))
			if err != nil {
				fmt.Fprintf(os.Stderr, "missing review-contract.md: %v\n", err)
				os.Exit(3)
			}
			if !strings.Contains(string(contract), "Output contract: your final message is the complete report.") {
				fmt.Fprintf(os.Stderr, "review-contract.md missing last-message-output contract:\n%s\n", string(contract))
				os.Exit(4)
			}
		}
		fmt.Println("Review complete.\n\n` + "```" + `kander-findings\n{\"status\":\"PASS\",\"findings\":[]}\n` + "```" + `")
		return
	}
	runState := os.Getenv("FAKEAGENT_RUN_STATE")
	if runState != "" {
		rec := map[string]any{
			"args": args,
			"env": map[string]string{
				"FAKEAGENT_MARKER":   os.Getenv("FAKEAGENT_MARKER"),
				"FAKEAGENT_TASK":     os.Getenv("FAKEAGENT_TASK"),
				"KANDER_AGENT":       os.Getenv("KANDER_AGENT"),
				"KANDER_AGENT_BIN":   os.Getenv("KANDER_AGENT_BIN"),
				"KANDER_LAUNCH_CWD":  os.Getenv("KANDER_LAUNCH_CWD"),
				"KANDER_LAUNCH_KIND": os.Getenv("KANDER_LAUNCH_KIND"),
				"KANDER_TASK_ID":     os.Getenv("KANDER_TASK_ID"),
				"KANDER_SESSION_ID":  os.Getenv("KANDER_SESSION_ID"),
			},
		}
		kind := "start"
		for i := 0; i < len(args)-1; i++ {
			switch args[i] {
			case "--prompt-file":
				pf := args[i+1]
				data, err := os.ReadFile(pf)
				if err != nil {
					fmt.Fprintf(os.Stderr, "failed reading prompt_file %s: %v\n", pf, err)
					os.Exit(7)
				}
				rec["prompt_file"] = pf
				rec["prompt_content"] = string(data)
			case "--resume":
				kind = "resume"
				rec["resume_id"] = args[i+1]
			}
		}
		payload, _ := json.Marshal(rec)
		_ = os.WriteFile(filepath.Join(runState, kind+"-record.json"), payload, 0o600)
	}
	fmt.Println("fakeagent ok")
}

func runDiscover(args []string) {
	state := os.Getenv("FAKEAGENT_DISCOVERY_STATE")
	phase := os.Getenv("KANDER_DISCOVERY_PHASE")
	promptFile := os.Getenv("KANDER_PROMPT_FILE")
	if state != "" {
		appendFile(filepath.Join(state, "discovery.log"), fmt.Sprintf("phase=%s prompt_file=%s kind=%s\n", phase, promptFile, os.Getenv("KANDER_LAUNCH_KIND")))
	}
	if phase == "snapshot" {
		fmt.Println("[]")
		return
	}
	if phase == "scan" {
		if promptFile == "" {
			fmt.Fprintln(os.Stderr, "missing KANDER_PROMPT_FILE in scan phase")
			os.Exit(5)
		}
		if _, err := os.Stat(promptFile); err != nil {
			fmt.Fprintf(os.Stderr, "KANDER_PROMPT_FILE does not exist: %v\n", err)
			os.Exit(6)
		}
		fmt.Println("[{\"id\":\"fake-sess-001\"}]")
		return
	}
	fmt.Println("[]")
}

func appendFile(path, content string) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(content)
}
`

func buildAgentPluginHelper(t *testing.T, outPath string) {
	t.Helper()
	srcDir := t.TempDir()
	srcPath := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcPath, []byte(agentPluginHelperSource), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", outPath, srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build helper binary: %v\n%s", err, out)
	}
}

func crossPlatformFakeMuxDefinition(helperBin string) string {
	quoted, _ := json.Marshal(helperBin)
	return fmt.Sprintf(`{
  "schema_version": 1,
  "name": "fakemux",
  "binary": %s,
  "version_args": ["mux", "--version"],
  "capabilities": {"container": true, "focus": true, "pane_metadata": true, "foreground_process": true},
  "address": [{"name": "container"}, {"name": "pane"}],
  "errors": {"gone": ["stderr:^no such (?:pane|window)"], "meta_missing": ["exit:4"]},
  "launchers": {
    "fakemux": {
      "requires": {"platform": "any", "binary": true, "inside_session": false},
      "started_lines": [{"message": "{head}\tlauncher=fakemux\twindow={container}"}]
    }
  },
  "ops": {
    "create_container": {
      "steps": [{
        "store": "new",
        "argv": ["mux", "new", "{cwd}", "{label}"],
        "output": {"source": "stdout", "parse": "regex:^(\\S+\\t\\S+)"},
        "fields": {"container": "regex:^(\\S+)\\t", "pane": "regex:\\t(\\S+)$"}
      }],
      "result": {"container": "{step.new.container}", "pane": "{step.new.pane}"}
    },
    "run_command": {"steps": [{"argv": ["mux", "run", "{pane}", "{command}"]}]},
    "set_session_marker": {"steps": [{"argv": ["mux", "meta-set", "{pane}", "{value}"]}]},
    "pane_facts": {
      "steps": [
        {
          "store": "facts",
          "argv": ["mux", "facts", "{pane}"],
          "fields": {"command": "regex:^([^\\t]+)\\t", "mode": "regex:^[^\\t]+\\t([01])\\t", "dead": "regex:\\t([01])\\r?\\n?$"},
          "expect": "!field_missing:step.facts.dead"
        },
        {"store": "marker", "argv": ["mux", "meta-get", "{pane}"], "on_error": "meta_missing"}
      ],
      "result": {"command": "{step.facts.command}", "in_mode": "{step.facts.mode}", "dead": "{step.facts.dead}", "session_marker": "{step.marker.text}"}
    },
    "read_output": {"steps": [{"store": "out", "argv": ["mux", "read", "{pane}"]}], "result": {"text": "{step.out.text}"}},
    "deliver_text": {"steps": [{"argv": ["mux", "type", "{pane}", "{text}"]}, {"argv": ["mux", "key", "{pane}", "Enter"]}]},
    "topology": {
      "steps": [{"store": "topo", "argv": ["mux", "topology", "{pane}"], "fields": {"window": "regex:^(\\S+)\\t", "count": "regex:\\t(\\d+)"}}],
      "result": {"container": "{step.topo.window}", "pane_count": "{step.topo.count}"}
    },
    "container_exists": {"steps": [{"argv": ["mux", "exists", "{container}"]}]},
    "reverse_lookup": {
      "steps": [{"store": "list", "argv": ["mux", "list"]}],
      "rows": {
        "from": "list",
        "fields": {"pane": "regex:^(\\S+)\\t", "window": "regex:^\\S+\\t(\\S+)\\t", "command": "regex:^(?:[^\\t]*\\t){2}([^\\t]+)\\t", "dead": "regex:^(?:[^\\t]*\\t){3}([01])\\t", "marker": "regex:\\t([^\\t\\r\\n]*)$"},
        "expect": [["!field_missing:row.pane", "!field_missing:row.window", "!field_missing:row.dead"]],
        "match": [["!field_missing:reference", "field:row.marker={reference}", "field:row.dead=0", "field:row.command={process_name}"]],
        "result": {"container": "{row.window}", "pane": "{row.pane}"}
      }
    },
    "focus": {"closed_when": "field:facts.dead=1", "steps": [{"argv": ["mux", "focus", "{container}", "{pane}"]}]},
    "close_container": {"steps": [{"when": "!field_missing:container", "argv": ["mux", "close", "{container}"]}]}
  }
}`, string(quoted))
}

func TestAgentPluginLifecycleEndToEnd(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	reviewTemp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, reviewTemp)
	}

	// Isolate the working directory in a temporary git repository with a bare origin.
	fixtureRepo := initGitRepoWithBareOrigin(t)
	t.Chdir(fixtureRepo)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)

	shareRoot := filepath.Join(home, ".local", "share", "kander")
	termDir := filepath.Join(shareRoot, terminal.DefinitionsDirName)
	agentsDir := filepath.Join(shareRoot, config.AgentDefinitionsDirName)
	helperDir := filepath.Join(agentsDir, "fakeagent")
	for _, d := range []string{termDir, helperDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	helperBin := filepath.Join(helperDir, "helper"+ext)
	buildAgentPluginHelper(t, helperBin)
	// Give Doctor a terminal tool on clean runners so it can report the
	// broken definition without asking to install a terminal.
	terminalBin := t.TempDir()
	versionTool, err := os.ReadFile(helperBin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(terminalBin, "herdr"+ext), versionTool, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", terminalBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Register cross-platform fakemux terminal definition.
	if err := os.WriteFile(filepath.Join(termDir, "fakemux.json"), []byte(crossPlatformFakeMuxDefinition(helperBin)), 0o600); err != nil {
		t.Fatal(err)
	}
	prevTermDirs := terminal.DefinitionDirs
	terminal.DefinitionDirs = func() []terminal.DefinitionDir {
		return []terminal.DefinitionDir{{Source: terminal.SourceGlobal, Root: shareRoot, Path: termDir}}
	}
	terminal.ReloadDefinitions()
	t.Cleanup(func() {
		terminal.DefinitionDirs = prevTermDirs
		terminal.ReloadDefinitions()
	})

	// Register external Schema v2 fakeagent definition.
	fakeAgentJSON := `{
  "schema_version": 2,
  "name": "fakeagent",
  "display_name": "Fake Agent",
  "path": "{def_dir}/fakeagent/helper",
  "process_name": "fakeagent",
  "env": {
    "FAKEAGENT_MARKER": "plugin-env-ok",
    "FAKEAGENT_TASK": "{task_id}"
  },
  "args": {
    "start": ["cli", "--model", "{model}", "--prompt-file", "{prompt_file}"],
    "resume": ["cli", "--resume", "{session}", "--model", "{model}"],
    "review": ["cli", "--review", "--runtime", "{runtime}", "--instruction", "{instruction}"]
  },
  "session": {
    "mode": "discovered",
    "discovery": {
      "command": ["{def_dir}/fakeagent/helper", "discover"],
      "format": "json",
      "id_field": "id"
    }
  },
  "prompt_delivery": { "mode": "argv" },
  "exit_command": "/exit",
  "review": {
    "last_message_report": true,
    "cwd": "root",
    "home_policy": "optional",
    "output_name": "output.txt",
    "inspection": "Use read-only inspection only.",
    "stdin": "none",
    "output": { "source": "stdout", "parse": "raw" }
  },
  "rules": {
    "project": "FAKEAGENT.md",
    "integration": "markdown-reference"
  },
  "models": {
    "supports_effort": true,
    "defaults": {
      "large_model": "fake-large",
      "small_model": "fake-small",
      "large_effort": "high",
      "small_effort": "medium",
      "review_model": "fake-review",
      "review_effort": "high"
    },
    "choices": [
      { "id": "fake-large" },
      { "id": "fake-small" },
      { "id": "fake-review" }
    ]
  }
}`
	if err := os.WriteFile(filepath.Join(agentsDir, "fakeagent.json"), []byte(fakeAgentJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	prevAgentDirs := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Root: shareRoot, Path: agentsDir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prevAgentDirs
		config.ReloadAgentDefinitions()
	})

	state := t.TempDir()
	if err := os.MkdirAll(filepath.Join(state, "panes"), 0o700); err != nil {
		t.Fatal(err)
	}
	discState := t.TempDir()
	runState := t.TempDir()
	t.Setenv("FAKEMUX_STATE", state)
	t.Setenv("FAKEAGENT_DISCOVERY_STATE", discState)
	t.Setenv("FAKEAGENT_RUN_STATE", runState)
	for _, name := range []string{"TMUX", "TMUX_PANE", "HERDR_ENV"} {
		t.Setenv(name, "")
	}

	// 1. CLI: agent list --json, show fakeagent, show --builtin claude, check --probe-discovery fakeagent --json.
	listRes := runKander(t, "agent", "list", "--json").require(t, "agent list --json")
	if !strings.Contains(listRes.stdout, `"name":"fakeagent"`) {
		t.Fatalf("agent list --json missing fakeagent: %s", listRes.stdout)
	}

	showFake := runKander(t, "agent", "show", "fakeagent").require(t, "agent show fakeagent")
	if !strings.Contains(showFake.stdout, `"{def_dir}/fakeagent/helper"`) {
		t.Fatalf("agent show fakeagent did not preserve {def_dir}: %s", showFake.stdout)
	}

	showBuiltin := runKander(t, "agent", "show", "--builtin", "claude").require(t, "agent show --builtin claude")
	if !strings.Contains(showBuiltin.stdout, `"name": "claude"`) {
		t.Fatalf("agent show --builtin claude unexpected output: %s", showBuiltin.stdout)
	}

	checkRes := runKander(t, "agent", "check", "--probe-discovery", "fakeagent", "--json").require(t, "agent check --probe-discovery fakeagent --json")
	var checkOut struct {
		Passed bool `json:"passed"`
		Steps  []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"steps"`
	}
	if err := json.Unmarshal([]byte(checkRes.stdout), &checkOut); err != nil {
		t.Fatalf("unmarshal check json: %v\n%s", err, checkRes.stdout)
	}
	if !checkOut.Passed || len(checkOut.Steps) != 4 || checkOut.Steps[3].Status != "pass" {
		t.Fatalf("unexpected check output: %+v", checkOut)
	}

	// 2. Broken claude.json override: doctor & agent list exit 1, show claude fails,
	//    show --builtin claude succeeds, built-in claude stays active, fakeagent unaffected.
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language, cfg.AgentLanguage = "en", "en"
	cfg.KanbanAgent = "fakeagent"
	cfg.ChatAgent = "fakeagent"
	cfg.KanbanAgents = map[string]string{"large": "fakeagent", "small": "fakeagent"}
	cfg.Reviewers = map[string]map[string]string{
		"large": {"PMQA": "fakeagent", "Security": "fakeagent"},
		"small": {"PMQA": "fakeagent", "Security": "fakeagent"},
	}
	cfg.Launcher = "fakemux"

	service := commandService(t, cfg)
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	brokenClaude := filepath.Join(agentsDir, "claude.json")
	if err := os.WriteFile(brokenClaude, []byte(`{broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	config.ReloadAgentDefinitions()

	if res := runKander(t, "agent", "list"); res.code != 1 {
		t.Fatalf("agent list with broken claude.json exit=%d, want 1", res.code)
	}
	if res := runKander(t, "agent", "show", "claude"); res.code != 1 {
		t.Fatalf("agent show claude with broken override exit=%d, want 1", res.code)
	}
	runKander(t, "agent", "show", "--builtin", "claude").require(t, "agent show --builtin claude with broken override")
	if !config.HasAgent("claude") || !config.HasAgent("fakeagent") {
		t.Fatal("expected built-in claude fallback and fakeagent to stay active")
	}
	docBroken := runKander(t, "doctor", "--json")
	if docBroken.code != 1 || !strings.Contains(docBroken.stdout, "claude.json") {
		t.Fatalf("doctor --json with broken claude.json exit=%d stdout=%s stderr=%s", docBroken.code, docBroken.stdout, docBroken.stderr)
	}
	if err := os.Remove(brokenClaude); err != nil {
		t.Fatal(err)
	}
	config.ReloadAgentDefinitions()
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	// 3. kander init writes FAKEAGENT.md when fakeagent is selected, and skips it otherwise.
	repoSelected := initGitRepoForAgentE2E(t)
	runKander(t, "init", "--server", service.ServerURL, "--project", "e2e-agent-selected", "--local", repoSelected).require(t, "init with fakeagent")
	if _, err := os.Stat(filepath.Join(repoSelected, "FAKEAGENT.md")); err != nil {
		t.Fatalf("expected FAKEAGENT.md when fakeagent is selected: %v", err)
	}

	cfgOther := config.DefaultConfig()
	cfgOther.WelcomeComplete = true
	cfgOther.Language, cfgOther.AgentLanguage = "en", "en"
	cfgOther.KanbanAgent = "codex"
	cfgOther.KanbanAgents = map[string]string{"large": "codex", "small": "codex"}
	cfgOther.Reviewers = map[string]map[string]string{
		"large": {"PMQA": "codex", "Security": "codex"},
		"small": {"PMQA": "codex", "Security": "codex"},
	}
	cfgOther.Launcher = "fakemux"
	if _, err := config.Save(cfgOther); err != nil {
		t.Fatal(err)
	}
	repoOther := initGitRepoForAgentE2E(t)
	runKander(t, "init", "--server", service.ServerURL, "--project", "e2e-agent-other", "--local", repoOther).require(t, "init without fakeagent")
	if _, err := os.Stat(filepath.Join(repoOther, "FAKEAGENT.md")); !os.IsNotExist(err) {
		t.Fatalf("did not expect FAKEAGENT.md when fakeagent is not selected: err=%v", err)
	}
	// Restore fakeagent config.
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	// 4. Full lifecycle: start -> resume -> review -> dismiss.
	// Commit FAKEAGENT.md in the bound fixture repo so start's rules check passes.
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	fakeRules, err := os.ReadFile(filepath.Join(repoSelected, "FAKEAGENT.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "FAKEAGENT.md"), fakeRules, 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, cwd, "add", "FAKEAGENT.md")
	runGit(t, cwd, "commit", "-m", "add fakeagent rules reference")
	runGit(t, cwd, "push", "origin", "HEAD")

	id := readyCard(t, "agent-plugin-lifecycle")
	runKander(t, "start", "--agent", "fakeagent", "--launcher", "fakemux", id).require(t, "start fakeagent")

	sessionField := cardField(t, id, board.FieldSession)
	if sessionField != "fakeagent fake-sess-001" {
		t.Fatalf("SESSION=%q, want %q", sessionField, "fakeagent fake-sess-001")
	}
	type childRunRecord struct {
		Args          []string          `json:"args"`
		Env           map[string]string `json:"env"`
		PromptFile    string            `json:"prompt_file"`
		PromptContent string            `json:"prompt_content"`
		ResumeID      string            `json:"resume_id"`
	}
	startRaw, err := os.ReadFile(filepath.Join(runState, "start-record.json"))
	if err != nil {
		t.Fatalf("fakeagent child did not execute on start: %v", err)
	}
	var startRec childRunRecord
	if err := json.Unmarshal(startRaw, &startRec); err != nil {
		t.Fatalf("unmarshal start-record.json: %v", err)
	}
	if startRec.Env["FAKEAGENT_MARKER"] != "plugin-env-ok" || startRec.Env["FAKEAGENT_TASK"] != id || startRec.Env["KANDER_AGENT"] != "fakeagent" || startRec.Env["KANDER_TASK_ID"] != id {
		t.Fatalf("child start env mismatch: %+v", startRec.Env)
	}
	if startRec.PromptFile == "" || !strings.Contains(startRec.PromptContent, id) {
		t.Fatalf("child start prompt_file=%q content missing task id %q: %q", startRec.PromptFile, id, startRec.PromptContent)
	}
	discLog, err := os.ReadFile(filepath.Join(discState, "discovery.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(discLog), "phase=snapshot") || !strings.Contains(string(discLog), "phase=scan prompt_file="+startRec.PromptFile) {
		t.Fatalf("discovery log missing snapshot->scan with exact prompt_file %s:\n%s", startRec.PromptFile, string(discLog))
	}

	// Simulate pane stop so resume opens a new pane with --resume fake-sess-001.
	if err := os.RemoveAll(filepath.Join(state, "panes", "p1")); err != nil {
		t.Fatal(err)
	}
	waitCommandFact(t, func() bool {
		task, err := service.Project.Show(t.Context(), id)
		return err == nil && task.Claim.Observation != nil && task.Claim.Observation.Status == "stopped"
	})
	runKander(t, "resume", "--launcher", "fakemux", "--timeout", "61", "--message", "continue work", id).require(t, "resume fakeagent")
	resumeRaw, err := os.ReadFile(filepath.Join(runState, "resume-record.json"))
	if err != nil {
		t.Fatalf("fakeagent child did not execute on resume: %v", err)
	}
	var resumeRec childRunRecord
	if err := json.Unmarshal(resumeRaw, &resumeRec); err != nil {
		t.Fatalf("unmarshal resume-record.json: %v", err)
	}
	if resumeRec.ResumeID != "fake-sess-001" || resumeRec.Env["FAKEAGENT_MARKER"] != "plugin-env-ok" || resumeRec.Env["KANDER_SESSION_ID"] != "fake-sess-001" {
		t.Fatalf("child resume record mismatch: %+v", resumeRec)
	}

	// Standalone review using fakeagent (verifies review-contract.md has last-message-output).
	reviewRepo := initGitRepoWithTwoCommits(t)
	baseSHA := gitRevParse(t, reviewRepo, "HEAD~1")
	headSHA := gitRevParse(t, reviewRepo, "HEAD")
	reviewRes := runKander(t, "review", "fakeagent", reviewRepo, baseSHA, headSHA, "PMQA", "Verify plugin review").require(t, "review fakeagent")
	if !strings.Contains(reviewRes.stdout, "kander-findings") {
		t.Fatalf("review output missing findings: %s", reviewRes.stdout)
	}

	// Dismiss closes pane p2 after sending /exit.
	runKander(t, "move", id, "archived", "--result", "cancelled", "--reason", "e2e done", "--decision", "e2e").require(t, "archive card")
	runKander(t, "dismiss", "--timeout", "61", id).require(t, "dismiss fakeagent")
	if _, err := os.Stat(filepath.Join(state, "panes", "p2")); !os.IsNotExist(err) {
		t.Fatal("dismiss did not close container p2")
	}
	calls, _ := os.ReadFile(filepath.Join(state, "calls.log"))
	if !strings.Contains(string(calls), "type p2 /exit") {
		t.Fatalf("dismiss did not send /exit to p2:\n%s", string(calls))
	}
}

func initGitRepoWithBareOrigin(t *testing.T) string {
	t.Helper()
	bare := t.TempDir()
	runGit(t, bare, "init", "--bare")
	dir := initGitRepoForAgentE2E(t)
	runGit(t, dir, "remote", "add", "origin", bare)
	runGit(t, dir, "push", "-u", "origin", "main")
	runGit(t, dir, "checkout", "-b", "develop")
	runGit(t, dir, "push", "-u", "origin", "develop")
	return dir
}

func initGitRepoForAgentE2E(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	runGit(t, dir, "config", "user.name", "Test User")
	runGit(t, dir, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "README.md")
	runGit(t, dir, "commit", "-m", "initial")
	return dir
}

func initGitRepoWithTwoCommits(t *testing.T) string {
	t.Helper()
	dir := initGitRepoForAgentE2E(t)
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("change\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "file.txt")
	runGit(t, dir, "commit", "-m", "second")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitRevParse(t *testing.T, dir, rev string) string {
	t.Helper()
	return runGit(t, dir, "rev-parse", rev)
}

package review

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/statemachine/clientreviewpair"
	"github.com/dualface/kander/v2/internal/statemachine/clientreviewruntime"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestBuiltinReviewDefinitionsMatchPrevious(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing.json"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	for _, key := range []string{
		"CODEX_HOME", "CLAUDE_CONFIG_DIR", "GROK_HOME", "CURSOR_CONFIG_DIR",
		"CODEX_REVIEW_BIN", "CLAUDE_REVIEW_BIN", "GROK_REVIEW_BIN", "CURSOR_REVIEW_BIN",
		"CODEX_REVIEW_MODEL", "CLAUDE_REVIEW_MODEL", "GROK_REVIEW_MODEL", "CURSOR_REVIEW_MODEL",
	} {
		t.Setenv(key, "")
	}
	type expect struct {
		cwd, output, inspection, homeEnv string
		helpers, snapshot                bool
		env                              []string
	}
	cases := map[string]expect{
		"codex": {
			cwd: "root", output: "output.txt", homeEnv: "CODEX_HOME",
			inspection: "Use only read-only filesystem and shell operations needed to inspect code.",
			env:        []string{"CODEX_HOME"},
		},
		"claude": {
			cwd: "runtime", output: "output.json", homeEnv: "CLAUDE_CONFIG_DIR", snapshot: true,
			inspection: "Use only read-only inspection: read, search, and shell commands that do not write. Never create, modify, or delete any file; the review gate fails if HEAD moves or the worktree is dirty.",
			// No env: the reviewer inherits the caller's CLAUDE_CONFIG_DIR, if any, so Claude keeps its default config files.
		},
		"cursor": {
			cwd: "runtime", output: "output.json", homeEnv: "CURSOR_CONFIG_DIR", helpers: true, snapshot: true,
			inspection: "Prefer read-only inspection. Do not modify the target worktree; the review gate fails if HEAD moves or the worktree is dirty.",
			env:        []string{"CURSOR_CONFIG_DIR", "CURSOR_DATA_DIR"},
		},
		"grok": {
			cwd: "root", output: "output.json", homeEnv: "GROK_HOME",
			inspection: "Use read_file, grep, list_dir, and shell commands that do not write, including read-only Git in the review worktree; never create, modify, or delete any file.",
			env:        []string{"GROK_HOME"},
		},
	}
	for agent, want := range cases {
		t.Run(agent, func(t *testing.T) {
			settings, err := agentSettingsFor(agent, "PMQA", "large")
			testassert.NoErr(t, err)
			testassert.False(t, settings.cwd != want.cwd || settings.outputName != want.output || settings.inspectionRules != want.inspection, "settings %+v", settings)
			testassert.False(t, settings.spawnsHelperProcesses != want.helpers || settings.snapshotSpec != want.snapshot, "flags helpers=%v snapshot=%v", settings.spawnsHelperProcesses, settings.snapshotSpec)
			testassert.False(t, settings.stdin != config.ReviewStdinInstruction || len(settings.promptFiles) != 0, "builtin stdin/prompt_files")
			testassert.NotEq(t, settings.homePolicy, "", "home policy")
			for _, key := range want.env {
				testassert.HasKey(t, settings.env, key, "missing env %s in %v", key, settings.env)
			}
			ctx := reviewContext{
				agent: agent, settings: settings, root: "/work",
				program:     process.AgentProgram{Path: "/bin/reviewer"},
				instruction: mustInstruction(t, "Perform the PM review.", "/rt/prompt.txt"),
			}
			inv, cwd, err := reviewerArguments(ctx, "/rt", "/rt/out", "/rt/prompt.txt")
			testassert.NoErr(t, err)
			testassert.False(t, want.cwd == "root" && cwd != "/work" || want.cwd == "runtime" && cwd != "/rt", "cwd %s", cwd)
			got := inv.Argv[1:]
			wantArgv := previousBuiltinArgv(t, agent, settings.model, settings.effort, "/work", "/rt", "/rt/out", "/rt/prompt.txt")
			testassert.DeepEq(t, got, wantArgv, "argv")
			for _, key := range want.env {
				testassert.NotEq(t, inv.Env[key], "", "env")
			}
			testassert.Eq(t, inv.Env["GIT_OPTIONAL_LOCKS"], "0", "GIT_OPTIONAL_LOCKS")
			if agent == "claude" {
				testassert.NoKey(t, settings.env, "CLAUDE_CONFIG_DIR", "claude review must not inject CLAUDE_CONFIG_DIR: %v", settings.env)
				testassert.Eq(t, inv.Env["CLAUDE_CONFIG_DIR"], "", "claude review env CLAUDE_CONFIG_DIR")
			}
			if agent == "cursor" {
				testassert.False(t, inv.Env["CURSOR_CONFIG_DIR"] != "/rt" || inv.Env["CURSOR_DATA_DIR"] != "/rt", "cursor env %v", inv.Env)
			}
		})
	}
}

func previousBuiltinArgv(t *testing.T, agent, model, effort, root, runtime, output, prompt string) []string {
	var modelArgs []string
	if model != "" {
		modelArgs = []string{"--model", model}
	}
	switch agent {
	case "codex":
		return append(append([]string{"exec", "--cd", root}, modelArgs...),
			"--sandbox", "read-only",
			"--ephemeral",
			"--config", `model_reasoning_effort="`+effort+`"`,
			"--config", `web_search="live"`,
			"--config", "allow_login_shell=false",
			"--output-last-message", output,
			"-",
		)
	case "claude":
		return append(append([]string{
			"--print", "--output-format", "json",
			"--permission-mode", "bypassPermissions",
			"--disallowedTools", "Edit,Write",
		}, modelArgs...), "--effort", effort,
			"--append-system-prompt", mustLastMessageContract(t))
	case "cursor":
		return append([]string{"--print", "--output-format", "json", "--trust", "--yolo", "--add-dir", root}, modelArgs...)
	case "grok":
		return append(append([]string{"--cwd", runtime}, modelArgs...),
			"--effort", effort,
			"--output-format", "json",
			"--permission-mode", "bypassPermissions",
			"--allow", "Read",
			"--allow", "Grep",
			"--tools", "read_file,grep,list_dir,run_terminal_cmd",
			"--disallowed-tools", "Agent,search_tool,use_tool,web_search,web_fetch,search_replace,todo_write,scheduler_create,scheduler_delete,scheduler_list,monitor,workflow,enter_plan_mode,exit_plan_mode,ask_user_question,image_gen,image_edit,image_to_video,reference_to_video,write",
			"--deny", "Edit",
			"--deny", "Write",
			"--deny", "MCPTool(*)",
			"--disable-web-search",
			"--no-memory",
			"--no-subagents",
			"--no-plan",
			"--verbatim",
			"--prompt-file", prompt,
		)
	default:
		return nil
	}
}

func TestParseReviewOutputSuccessBeforeExtract(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing.json"))
	t.Setenv(config.EnvLang, "en")
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	runtimeDir := t.TempDir()
	stdout := filepath.Join(runtimeDir, "stdout.log")
	testassert.NoErr(t, os.WriteFile(stdout, []byte("ignored\n"), 0o600))
	type row struct {
		agent string
		body  string
		ok    bool
	}
	rows := []row{
		{"codex", "report text\n", true},
		{"codex", "", false},
		{"grok", `{"stopReason":"end_turn","text":"ok"}`, true},
		{"grok", `{"stopReason":"error","text":"ok"}`, false},
		{"claude", `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`, true},
		{"claude", `{"type":"result","subtype":"error","is_error":true,"result":"ok"}`, false},
		{"cursor", `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`, true},
		{"cursor", `{"type":"result","subtype":"success","is_error":true,"result":"ok"}`, false},
		{"devin", "report text\n", true},
		{"devin", "", false},
		{"opencode", `{"type":"text","part":{"text":"ok"}}` + "\n" + `{"type":"step_finish","part":{"reason":"stop"}}` + "\n", true},
		{"opencode", `{"type":"text","part":{"text":"ok"}}` + "\n", false},
		{"opencode", `{"type":"step_finish","part":{"reason":"error"}}` + "\n", false},
		{"kimi", `{"role":"assistant","content":"ok"}` + "\n" + `{"role":"meta","type":"session.resume_hint","session_id":"s1"}` + "\n", true},
		{"kimi", `{"role":"assistant","tool_calls":[{"type":"function","id":"1"}]}` + "\n" + `{"role":"assistant","content":"ok"}` + "\n" + `{"role":"meta","type":"session.resume_hint"}` + "\n", true},
		{"kimi", `{"role":"assistant","content":"ok"}` + "\n", false},
		{"kimi", `{"role":"tool","tool_call_id":"1","content":"x"}` + "\n" + `{"role":"meta","type":"session.resume_hint"}` + "\n", false},
		{"droid", `{"type":"result","subtype":"success","is_error":false,"result":"ok","session_id":"s1"}`, true},
		{"droid", `{"type":"result","subtype":"failure","is_error":true,"result":"Exec ended early: insufficient permission to proceed."}`, false},
		{"agy", `{"status":"SUCCESS","response":"ok"}`, true},
		{"agy", `{"status":"ERROR","response":"ok"}`, false},
		{"agy", `{"status":"SUCCESS","response":""}`, false},
	}
	for _, item := range rows {
		t.Run(item.agent+"/"+item.body[:min(12, len(item.body))], func(t *testing.T) {
			settings, err := agentSettingsFor(item.agent, "PMQA", "large")
			testassert.NoErr(t, err)
			path := filepath.Join(runtimeDir, settings.outputName)
			testassert.NoErr(t, os.WriteFile(path, []byte(item.body), 0o600))
			ctx := reviewContext{agent: item.agent, settings: settings}
			err = parseReviewOutput(ctx, runtimeDir, path, stdout)
			testassert.False(t, item.ok && err != nil, err)
			testassert.False(t, !item.ok && err == nil, "expected failure")
			testassert.False(t, !item.ok && (!strings.Contains(err.Error(), settings.name) || !strings.Contains(err.Error(), "did not complete with review text")), err)
		})
	}
}

// Devin print mode never reads a prompt from stdin, so its definition is the
// one built-in that passes the instruction through argv after a literal "--".
func TestDevinReviewDefinitionUsesArgvInstruction(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing.json"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	settings, err := agentSettingsFor("devin", "PMQA", "large")
	testassert.NoErr(t, err)
	testassert.False(t, settings.stdin != config.ReviewStdinNone || settings.cwd != "root" || settings.outputName != "output.txt" || !settings.spawnsHelperProcesses || settings.snapshotSpec, "settings %+v", settings)
	ctx := reviewContext{
		agent: "devin", settings: settings, root: "/work",
		program:     process.AgentProgram{Path: "/bin/reviewer"},
		instruction: mustInstruction(t, "Perform the PM review.", "/rt/prompt.txt"),
	}
	inv, cwd, err := reviewerArguments(ctx, "/rt", "/rt/out", "/rt/prompt.txt")
	testassert.NoErr(t, err)
	testassert.Eq(t, cwd, "/work", "cwd")
	want := []string{"--print", "--respect-workspace-trust", "false", "--permission-mode", "dangerous"}
	if settings.model != "" {
		want = append(want, "--model", settings.model)
	}
	want = append(want, "--", ctx.instruction)
	last := inv.Argv[len(inv.Argv)-1]
	if !reflect.DeepEqual(inv.Argv[1:len(inv.Argv)-1], want) ||
		!strings.HasPrefix(last, "Output contract: your final message is the complete review report") {
		t.Fatalf("argv\n got %q\nwant %q + output contract", inv.Argv[1:], want)
	}
}

// OpenCode reviews run `opencode run` non-interactively: the instruction is an
// argv positional, stdin stays unused, and OPENCODE_PERMISSION denies everything
// except reading, searching, and bash, which the reviewer needs for read-only Git.
func TestOpenCodeReviewDefinitionUsesArgvInstruction(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing.json"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	settings, err := agentSettingsFor("opencode", "PMQA", "large")
	testassert.NoErr(t, err)
	testassert.False(t, settings.stdin != config.ReviewStdinNone || settings.cwd != "root" || settings.outputName != "output.jsonl" || !settings.spawnsHelperProcesses || settings.snapshotSpec, "settings %+v", settings)
	ctx := reviewContext{
		agent: "opencode", settings: settings, root: "/work",
		program:     process.AgentProgram{Path: "/bin/reviewer"},
		instruction: mustInstruction(t, "Perform the PM review.", "/rt/prompt.txt"),
	}
	inv, cwd, err := reviewerArguments(ctx, "/rt", "/rt/out", "/rt/prompt.txt")
	testassert.NoErr(t, err)
	testassert.Eq(t, cwd, "/work", "cwd")
	want := []string{"run", "--pure"}
	if settings.model != "" {
		want = append(want, "--model", settings.model)
	}
	want = append(want, "--variant", settings.effort, "--format", "json", ctx.instruction)
	last := inv.Argv[len(inv.Argv)-1]
	if !reflect.DeepEqual(inv.Argv[1:len(inv.Argv)-1], want) ||
		!strings.HasPrefix(last, "Output contract: your final message is the complete review report") {
		t.Fatalf("argv\n got %q\nwant %q + output contract", inv.Argv[1:], want)
	}
	var permission map[string]string
	if err := json.Unmarshal([]byte(inv.Env["OPENCODE_PERMISSION"]), &permission); err != nil {
		t.Fatalf("OPENCODE_PERMISSION=%q: %v", inv.Env["OPENCODE_PERMISSION"], err)
	}
	wantPermission := map[string]string{"*": "deny", "bash": "allow", "read": "allow", "glob": "allow", "grep": "allow", "list": "allow", "external_directory": "allow"}
	testassert.True(t, maps.Equal(permission, wantPermission), "OPENCODE_PERMISSION=%v, want %v", permission, wantPermission)
}

// Kimi reviews run `kimi --prompt ... --output-format stream-json` under an
// agent file rendered into the private runtime. Non-interactive --prompt already
// approves tool calls and refuses --auto/--yolo, so the run carries neither, and
// it never guesses a model.
func TestKimiReviewDefinitionUsesAgentFile(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing.json"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	settings, err := agentSettingsFor("kimi", "PMQA", "large")
	testassert.NoErr(t, err)
	testassert.False(t, settings.stdin != config.ReviewStdinNone || settings.cwd != "root" || settings.outputName != "output.jsonl" || !settings.spawnsHelperProcesses || !settings.snapshotSpec, "settings %+v", settings)
	testassert.False(t, settings.homePolicy != config.ReviewHomeOptional || len(settings.promptFiles) != 1, "settings %+v", settings)
	for _, want := range []string{"name: kander-reviewer", "tools: [Read, Grep, Glob, Bash]", "disallowedTools", "AgentSwarm"} {
		testassert.CheckContains(t, settings.promptFiles[0].Template, want, "Kimi's embedded review profile lacks")
	}
	assertKimiReviewerAllowsShell(t, settings.promptFiles[0].Template)
	ctx := reviewContext{
		agent: "kimi", settings: settings, root: "/work",
		program:         process.AgentProgram{Path: "/bin/reviewer"},
		instruction:     mustInstruction(t, "Perform the PM review.", "/rt/prompt.txt"),
		promptFilePaths: map[string]string{"kimi-reviewer": "/rt/kimi-reviewer.md"},
	}
	inv, cwd, err := reviewerArguments(ctx, "/rt", "/rt/out", "/rt/prompt.txt")
	testassert.NoErr(t, err)
	testassert.Eq(t, cwd, "/work", "cwd")
	var want []string
	want = append(want, "--prompt", ctx.instruction, "--output-format", "stream-json",
		"--agent-file", "/rt/kimi-reviewer.md", "--add-dir", "/rt")
	if settings.model != "" {
		want = append(want, "--model", settings.model)
	}
	testassert.True(t, reflect.DeepEqual(inv.Argv[1:], want), "argv\n got %q\nwant %q", inv.Argv[1:], want)
	for _, banned := range []string{"--auto", "--yolo", "--continue", "--session"} {
		for _, arg := range inv.Argv {
			testassert.NotEq(t, arg, banned, "review argv carries %s: %q", banned, inv.Argv)
		}
	}
}

// Droid reviews run `droid exec`, whose default autonomy is read-only: a write
// ends the run with is_error, so the run must never raise autonomy or skip
// permission checks.
func TestDroidReviewDefinitionStaysReadOnly(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing.json"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	settings, err := agentSettingsFor("droid", "PMQA", "large")
	testassert.NoErr(t, err)
	testassert.False(t, settings.stdin != config.ReviewStdinNone || settings.cwd != "root" || settings.outputName != "output.json" || !settings.spawnsHelperProcesses || !settings.snapshotSpec || settings.homePolicy != config.ReviewHomeOptional, "settings %+v", settings)
	ctx := reviewContext{
		agent: "droid", settings: settings, root: "/work",
		program:     process.AgentProgram{Path: "/bin/reviewer"},
		instruction: mustInstruction(t, "Perform the PM review.", "/rt/prompt.txt"),
	}
	inv, cwd, err := reviewerArguments(ctx, "/rt", "/rt/out", "/rt/prompt.txt")
	testassert.NoErr(t, err)
	testassert.Eq(t, cwd, "/work", "cwd")
	args := inv.Argv[1:]
	testassert.False(t, len(args) < 4 || !reflect.DeepEqual(args[:3], []string{"exec", "--output-format", "json"}) || args[len(args)-1] != ctx.instruction, "argv %q", args)
	for _, arg := range args {
		testassert.False(t, arg == "--auto" || arg == "--skip-permissions-unsafe" || arg == "--reasoning-effort" || arg == "--model", "review argv carries %s: %q", arg, args)
	}
	testassert.True(t, config.ReviewLastMessageReport("droid"), "droid exec reports its final message")
}

// Antigravity reviews run in plan mode with write, shell, MCP, and network tools
// denied by --settings. The installed rules directory is added to the workspace
// only when it exists.
func TestAgyReviewDefinitionStaysReadOnly(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing.json"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	settings, err := agentSettingsFor("agy", "PMQA", "large")
	testassert.NoErr(t, err)
	testassert.False(t, settings.stdin != config.ReviewStdinNone || settings.cwd != "root" || settings.outputName != "output.json" || !settings.spawnsHelperProcesses || !settings.snapshotSpec || settings.homePolicy != config.ReviewHomeOptional, "settings %+v", settings)
	rulesDir := t.TempDir()
	ctx := reviewContext{
		agent: "agy", settings: settings, root: "/work", rulesDir: rulesDir,
		program:     process.AgentProgram{Path: "/bin/reviewer"},
		instruction: mustInstruction(t, "Perform the PM review.", "/rt/prompt.txt"),
	}
	inv, cwd, err := reviewerArguments(ctx, "/rt", "/rt/out", "/rt/prompt.txt")
	testassert.NoErr(t, err)
	testassert.Eq(t, cwd, "/work", "cwd")
	args := inv.Argv[1:]
	testassert.False(t, slices.Contains(args, "--mode"), "review argv selects a mode that may refuse shell commands: %q", args)
	for _, pair := range [][]string{{"--add-dir", "/rt"}, {"--add-dir", rulesDir}, {"--output-format", "json"}} {
		testassert.True(t, containsPair(args, pair[0], pair[1]), "argv lacks %v: %q", pair, args)
	}
	last := args[len(args)-1]
	testassert.False(t, args[len(args)-2] != "--print" || !strings.HasPrefix(last, ctx.instruction+" "), "--print text must start with the instruction: %q", args)
	i := slices.Index(args, "--settings")
	testassert.False(t, i < 0, "argv lacks --settings: %q", args)
	var policy struct {
		Permissions struct {
			Allow []string `json:"allow"`
			Deny  []string `json:"deny"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(args[i+1]), &policy); err != nil {
		t.Fatalf("--settings is not JSON: %q: %v", args[i+1], err)
	}
	// Headless agy soft-denies a command it cannot get approval for, so the
	// review allows commands explicitly; writes stay denied (deny beats allow).
	want := []string{"command(*)"}
	testassert.True(t, slices.Equal(policy.Permissions.Allow, want), "allow rules %v, want %v", policy.Permissions.Allow, want)
	wantDeny := []string{"write_file(*)", "mcp(*)", "read_url(*)", "execute_url(*)"}
	testassert.True(t, slices.Equal(policy.Permissions.Deny, wantDeny), "deny rules %v, want %v", policy.Permissions.Deny, wantDeny)
	for _, banned := range []string{"--yolo", "--mode=edit", "--dangerously-skip-permissions"} {
		testassert.False(t, slices.Contains(args, banned), "review argv carries %s: %q", banned, args)
	}
}

func containsPair(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

func TestBuiltinReviewStdinMatchesPreviousInstruction(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing.json"))
	promptFile := "/rt/prompt.txt"
	want := mustInstruction(t, "Perform the QA review.", promptFile)
	testassert.Contains(t, want, "task file at "+promptFile, "instruction")
	for _, agent := range []string{"codex", "claude", "cursor", "grok", "pi"} {
		settings, err := agentSettingsFor(agent, "PMQA", "large")
		testassert.NoErr(t, err)
		testassert.False(t, settings.stdin != config.ReviewStdinInstruction || len(settings.promptFiles) != 0, "%s stdin=%q files=%v", agent, settings.stdin, settings.promptFiles)
		got := mustInstruction(t, "Perform the QA review.", promptFile)
		testassert.Eq(t, got, want, "%s instruction %q", agent, got)
	}
}

func TestReviewOutputParsingUsesProcessEntry(t *testing.T) {
	entries, err := os.ReadDir(".")
	testassert.NoErr(t, err)
	found := false
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data := []byte(testkit.ReadFile(t, name))
		text := string(data)
		if strings.Contains(text, "process.ParseReviewOutput") {
			found = true
		}
		testassert.False(t, name == "args.go" && (strings.Contains(text, "json.Unmarshal") || strings.Contains(text, "encoding/json")), "review package reimplemented output parsing")
		for _, banned := range []string{"stopReason", "json_field:result", `obj["result"]`, `obj["text"]`} {
			testassert.NotContains(t, text, banned, "%s still branches on %s", name, banned)
		}
	}
	testassert.True(t, found, "review parsing must use the review-subset entry")
}

// assertKimiReviewerAllowsShell checks that the kimi reviewer agent file lets the
// reviewer run Bash for read-only Git while it still forbids file changes.
func assertKimiReviewerAllowsShell(t *testing.T, template string) {
	t.Helper()
	for line := range strings.SplitSeq(template, "\n") {
		denied, ok := strings.CutPrefix(line, "disallowedTools:")
		testassert.CheckFalse(t, ok && strings.Contains(denied, "Bash"), "Kimi's review profile still disallows Bash: %s", line)
	}
	testassert.CheckNotContains(t, template, "Never run commands", "Kimi's review profile still forbids running commands")
	testassert.CheckContains(t, template, "Never create, modify, delete, move, or rename any file", "Kimi's review profile no longer forbids file changes")
}

func promptContractContext(agent string) reviewContext {
	return reviewContext{
		agent:          agent,
		role:           "PMQA",
		root:           "/worktree",
		base:           "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		commit:         "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		reviewContext:  emptyReviewContext,
		reportLanguage: "zh-CN",
		settings:       agentSettings{inspectionRules: "Prefer tests."},
	}
}

func TestLastMessageOutputContractText(t *testing.T) {
	for _, phrase := range []string{
		"final message is the complete report",
		"kander-findings",
		"Write that one message and stop",
		"Delete the task file before writing the final message",
		"do not send any follow-up",
	} {
		testassert.True(t, strings.Contains(mustLastMessageContract(t), phrase), "output contract missing %q: %q", phrase, mustLastMessageContract(t))
	}
}

func TestBuildPromptLastMessageOutputContract(t *testing.T) {
	evidence := "/runtime/evidence.txt"
	task := "Authoritative task goal: fix the report."
	codex := mustBuildPrompt(t, promptContractContext("codex"), evidence, task)
	contractFile := filepath.Join(filepath.Dir(evidence), config.ReviewContractFilename)
	testassert.False(t, !strings.Contains(codex, contractFile) || strings.Contains(codex, mustLastMessageContract(t)), "bootstrap must point at the contract without inlining it")
	codexContract := mustBuildContract(t, promptContractContext("codex"))
	testassert.NotContains(t, codexContract, mustLastMessageContract(t), "codex contract must not include last-message output contract")
	for _, agent := range []string{"claude", "cursor", "grok"} {
		ctx := promptContractContext(agent)
		testassert.Eq(t, mustBuildPrompt(t, ctx, evidence, task), codex, "%s bootstrap drifted from the shared prompt", agent)
		testassert.Contains(t, mustBuildContract(t, ctx), mustLastMessageContract(t), "%s contract is missing last-message output rules", agent)
	}
}

func TestBuildPromptLastMessageOutputContractIncremental(t *testing.T) {
	ctx := promptContractContext("codex")
	ctx.reviewed = "cccccccccccccccccccccccccccccccccccccccc"
	evidence := "/runtime/evidence.txt"
	task := "Authoritative task goal: fix the report."
	bootstrap := mustBuildPrompt(t, ctx, evidence, task)
	contract := mustBuildContract(t, ctx)
	testassert.False(t, strings.Contains(bootstrap, "incremental re-review") || !strings.Contains(contract, "incremental re-review"), "incremental rules must live only in the review contract")
	for _, agent := range []string{"claude", "cursor", "grok"} {
		agentCtx := promptContractContext(agent)
		agentCtx.reviewed = ctx.reviewed
		testassert.Eq(t, mustBuildPrompt(t, agentCtx, evidence, task), bootstrap, "%s incremental bootstrap drifted from the shared prompt", agent)
		testassert.Contains(t, mustBuildContract(t, agentCtx), mustLastMessageContract(t), "%s incremental contract is missing output rules", agent)
	}
}

func TestIncrementalQualityReviewGate(t *testing.T) {
	isolateBuiltinConfig(t)
	for _, role := range []string{"PMQA", "QA"} {
		ctx := promptContractContext("codex")
		ctx.role = role
		ctx.reviewed = baselineReviewed
		contract := mustBuildContract(t, ctx)
		for _, want := range []string{
			"Reuse the prior finding ID and lineage",
			"describe the behavior at " + ctx.reviewed,
			"cite the exact change in " + ctx.reviewed + ".." + ctx.commit,
			"show the reachable consequence at " + ctx.commit,
			"finish with an empty gate list",
			"Grade inaccurate documentation or comments, dead code, and redundant tests by their demonstrated impact",
		} {
			testassert.CheckContains(t, contract, want, "%s incremental contract is missing %q", role, want)
		}
		for _, obsolete := range []string{"Only a blocking defect introduced by the fix", "Always classify these as at least medium"} {
			testassert.CheckNotContains(t, contract, obsolete, "%s incremental contract retains %q", role, obsolete)
		}
	}
}

func TestReviewPromptResourcesRenderCompletely(t *testing.T) {
	for _, role := range []string{"PMQA", "Security", "PM", "QA", "CSA", "Hacker"} {
		for _, reviewed := range []string{"", "cccccccccccccccccccccccccccccccccccccccc"} {
			ctx := promptContractContext("claude")
			ctx.role = role
			ctx.reviewed = reviewed
			rendered := map[string]string{
				"bootstrap": mustBuildPrompt(t, ctx, "/runtime/evidence.txt", "Authoritative task goal: verify prompts."),
				"contract":  mustBuildContract(t, ctx),
			}
			for name, text := range rendered {
				testassert.False(t, strings.Contains(text, "{{") || strings.Contains(text, "}}"), "%s/%s left an unrendered template action:\n%s", role, name, text)
			}
		}
	}
}

func TestPMQAHasNoFileLineLimit(t *testing.T) {
	isolateBuiltinConfig(t)
	released := []byte(testkit.ReadFile(t, filepath.Join("..", "..", "rules", "KANDER-REVIEW-RULES.md")))
	for name, text := range map[string]string{
		"PMQA contract": mustBuildContract(t, promptContractContext("codex")),
		"review rules":  string(released),
	} {
		testassert.CheckNotContains(t, text, "1000 physical lines", "%s still imposes the removed file line limit", name)
	}
}

func TestReviewerArgumentsClaudeAppendsSystemPrompt(t *testing.T) {
	inv := mustReviewerArgs(t, "claude")
	assertArg(t, inv.Argv, "--append-system-prompt", mustLastMessageContract(t))
	assertArg(t, inv.Argv, "--permission-mode", "bypassPermissions")
	assertArg(t, inv.Argv, "--disallowedTools", "Edit,Write")
	testassert.True(t, slices.Contains(inv.Argv, "--print"), "claude argv lost --print: %v", inv.Argv)
}

func TestReviewerArgumentsNonClaudeOmitSystemPrompt(t *testing.T) {
	codex := mustReviewerArgs(t, "codex")
	testassert.False(t, slices.Contains(codex.Argv, "--append-system-prompt"), "codex argv unexpectedly has --append-system-prompt: %v", codex.Argv)
	testassert.True(t, slices.Contains(codex.Argv, "--output-last-message"), "codex argv lost --output-last-message: %v", codex.Argv)
	cursor := mustReviewerArgs(t, "cursor")
	testassert.False(t, slices.Contains(cursor.Argv, "--append-system-prompt"), "cursor argv unexpectedly has --append-system-prompt: %v", cursor.Argv)
	testassert.False(t, !slices.Contains(cursor.Argv, "--print") || !slices.Contains(cursor.Argv, "--trust"), "cursor argv lost isolation flags: %v", cursor.Argv)
	grok := mustReviewerArgs(t, "grok")
	testassert.False(t, slices.Contains(grok.Argv, "--append-system-prompt"), "grok argv unexpectedly has --append-system-prompt: %v", grok.Argv)
	testassert.True(t, slices.Contains(grok.Argv, "--prompt-file"), "grok argv lost --prompt-file: %v", grok.Argv)
}

func mustReviewerArgs(t *testing.T, agent string) process.ProcessInvocation {
	t.Helper()
	runtime := t.TempDir()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing.json"))
	settings, err := agentSettingsFor(agent, "PMQA", "large")
	testassert.NoErr(t, err)
	settings.effort = "high"
	settings.reviewHome = t.TempDir()
	settings.model = "test-model"
	ctx := reviewContext{
		agent:    agent,
		root:     t.TempDir(),
		program:  process.AgentProgram{Path: agent},
		settings: settings,
	}
	inv, _, err := reviewerArguments(ctx, runtime, runtime+"/output", runtime+"/prompt.txt")
	testassert.NoErr(t, err)
	return inv
}

func TestReviewWriterEpoch(t *testing.T) {
	s := &remoteReviewStore{root: t.TempDir()}
	const id = "writer-run"
	unlock, err := s.Lock(id)
	testassert.NoErr(t, err)
	secret := s.writers[id]
	testassert.True(t, validWriterSecret(secret), "missing private writer")
	for _, file := range []string{id + ".lock", filepath.Join(id, "runtime.lock")} {
		probe, err := fs.OpenExistingLockFile(s.root, filepath.Join(s.root, file))
		testassert.False(t, err != nil || probe == nil, "lock unavailable: %s %v", file, err)
		other, ok, err := fs.TryLockExclusive(probe)
		if ok {
			_ = other.Unlock()
		}
		_ = probe.Close()
		testassert.False(t, err != nil || ok, "not exclusive: %s %v", file, err)
	}
	testassert.NoErr(t, unlock())
	testassert.False(t, s.writers[id] != "" || s.runtimes[id] != nil, "writer survived unlock")
	testassert.Err(t, testassert.ErrOf(s.Staging(id)), "unlocked staging")
	testassert.Err(t, s.Artifact(id, "prompt.txt", nil), "upload without locks")
	second, err := s.Lock(id)
	testassert.NoErr(t, err)
	testassert.False(t, s.writers[id] != secret || unlock() == nil || s.writers[id] != secret, "stale unlock affected another epoch")
	testassert.NoErr(t, second())
	testassert.NoErr(t, os.WriteFile(filepath.Join(s.root, id, "writer-secret"), []byte(strings.Repeat("z", 64)), 0600))
	if release, err := s.Lock(id); err == nil {
		_ = release()
		t.Fatal("accepted a malformed writer secret")
	}
}

func TestPendingReviewCannotBeReplaced(t *testing.T) {
	const id = "pending"
	s := &remoteReviewStore{root: t.TempDir()}
	unlock, err := s.Lock(id)
	testassert.NoErr(t, err)
	defer unlock()
	testassert.Err(t, s.runtimes[id].step(clientreviewruntime.Admit{Existing: false, Pending: true}), "pending evidence admitted a new run")
	run := board.ReviewRun{ReviewInput: board.ReviewInput{RunID: id, Role: "PMQA"}, Phase: "prepared"}
	testassert.NoErr(t, s.prepared(run.ReviewInput, board.ReviewPreparation{Run: run, Fresh: true}))
	run.ExecutionStatus = "ok"
	testassert.NoErr(t, testassert.ErrOf(s.pendingRequest(run, []byte("frozen"))))
	original, err := os.ReadFile(s.pendingPath(id))
	testassert.NoErr(t, err)
	testassert.Err(t, testassert.ErrOf(s.pendingRequest(run, []byte("replacement"))), "pending report overwritten")
	data, err := os.ReadFile(s.pendingPath(id))
	testassert.False(t, err != nil || !bytes.Equal(original, data), "pending material changed")
	run.ExecutionStatus = "interrupted"
	req, err := s.pendingRequest(run, nil)
	testassert.False(t, err != nil || req.Run.ExecutionStatus != "ok" || string(req.Report) != "frozen", "wrong pending replay: %v %+v", err, req)
	req.Run.Role = "Security"
	changed := testkit.MarshalJSON(t, req)
	testassert.NoErr(t, os.WriteFile(s.pendingPath(id), changed, 0600))
	testassert.Err(t, testassert.ErrOf(s.pendingRequest(run, nil)), "replayed another identity")
	testassert.Err(t, s.runtimes[id].step(clientreviewruntime.Clean{Writer: true, Confirmed: true}), "cleaned unpublished run")
}

func TestCombinedPreparationMatrix(t *testing.T) {
	for _, exists := range [][2]bool{{}, {true, false}, {false, true}, {true, true}} {
		var r combinedRuntime
		testassert.NoErr(t, r.inspect(exists))
		testassert.Err(t, r.step(clientreviewpair.Launch{BothReady: true}), "premature launch for %v", exists)
		if exists == [2]bool{} {
			testassert.NoErr(t, r.step(clientreviewpair.AuthorizeFirst{Authorized: true}))
			testassert.Err(t, r.step(clientreviewpair.PrepareFirst{Fresh: true, Matching: true}), "prepared before second authorization")
		}
	}
}

func TestReviewNoWriterBypass(t *testing.T) {
	s := &remoteReviewStore{}
	run := board.ReviewRun{ReviewInput: board.ReviewInput{RunID: "no-lock"}}
	testassert.Err(t, testassert.ErrOf3(s.Prepare(run.ReviewInput, nil, nil, nil, "v")), "prepared without writer")
	testassert.Err(t, testassert.ErrOf(s.Finalize(run, nil)), "finalized without writer")
	testassert.Err(t, testassert.ErrOf3(s.Publish(run.RunID)), "published without writer")
	testassert.Err(t, s.Complete(run.RunID), "cleaned without writer")
}

func TestEvidenceSchemaPrintsEveryField(t *testing.T) {
	dir := t.TempDir()
	setupLang(t, filepath.Join(dir, "config.json"))
	t.Chdir(dir)
	for _, command := range schemaCommands {
		out := schemaOutput(t, command)
		testassert.True(t, strings.HasPrefix(out, "command: "+command+"\n"), "%s prefix: %q", command, out)
		testassert.NotContains(t, out, "review.schema.", "%s leaked a message id", command)
		testassert.False(t, !strings.Contains(out, "\nfield: ") || !strings.Contains(out, "\nrequired: ") || !strings.Contains(out, "\ndescription: "), "%s missing field table", command)
	}
	testassert.Contains(t, schemaOutput(t, "assign"), "field: items\nrequired: yes\n", "assign items")
	extend := schemaOutput(t, "extend-plan")
	for _, field := range []string{"decision", "release_obligation", "release_obligation.kind", "release_obligation.task_ids"} {
		testassert.Contains(t, extend, "field: "+field+"\n", "extend-plan is missing")
	}
	testassert.Contains(t, schemaOutput(t, "advance"), "field: advance.foreign_commits\nrequired: no\n", "foreign commits")
	testassert.Contains(t, schemaOutput(t, "disposition"), "values: confirmed | fixed | rejected | unverifiable | waived | deferred | withdrawn\n", "status values")
	testassert.Contains(t, schemaOutput(t, "close"), "field: roles.<key>.passed_at\nrequired: yes\n", "passed_at")
	testassert.Contains(t, schemaOutput(t, "close"), ":(literal)PATH", "diff hash command")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(dir, "kanban")))))
	code, out, _ := captureRun(t, []string{"plan", "--schema", dir})
	testassert.False(t, code == 0 || out != "", "extra argument: code %d stdout %q", code, out)
	code, out, _ = captureRun(t, []string{"map-legacy", "--schema"})
	testassert.False(t, code == 0 || strings.Contains(out, "command: map-legacy"), "map-legacy schema: code %d stdout %q", code, out)
}

func TestEvidenceSchemaUsesInterfaceLanguage(t *testing.T) {
	dir := t.TempDir()
	setupLang(t, filepath.Join(dir, "config.json"))
	t.Setenv(config.EnvLang, "cn")
	config.BindEffectiveLanguage()
	out := schemaOutput(t, "plan")
	testassert.False(t, !strings.Contains(out, "field: schema\n") || !strings.Contains(out, "新计划必须为 1"), "chinese description missing:\n%s", out)
}

func schemaOutput(t *testing.T, command string) string {
	t.Helper()
	code, out, errText := captureRun(t, []string{command, "--schema"})
	testassert.Eq(t, code, 0, "%s: %s", command, errText)
	return out
}

func TestCloseSchemaDescribesSupersededRunsInEveryLanguage(t *testing.T) {
	dir := t.TempDir()
	setupLang(t, filepath.Join(dir, "config.json"))
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Setenv(config.EnvLang, lang)
		config.BindEffectiveLanguage()
		out := schemaOutput(t, "close")
		for _, field := range []string{"superseded_runs", "superseded_runs.<key>.replacement", "superseded_runs.<key>.basis", "superseded_runs.<key>.decision"} {
			description := config.Text(schemaTextID("close", field))
			testassert.False(t, !strings.Contains(out, "field: "+field+"\n") || !strings.Contains(out, description) || strings.HasPrefix(description, "review.schema."), "%s: %s undocumented:\n%s", lang, field, out)
		}
	}
}

func TestDeliveryStatsSchemaInEveryLanguage(t *testing.T) {
	dir := t.TempDir()
	setupLang(t, filepath.Join(dir, "config.json"))
	subfields := []string{
		"", ".schema", ".base", ".target",
		".changed_files", ".markdown_files", ".generated_files",
		".counted_files", ".added_lines", ".deleted_lines",
	}
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Setenv(config.EnvLang, lang)
		config.BindEffectiveLanguage()
		for _, tc := range []struct {
			cmd    string
			prefix string
		}{
			{"plan", "batches[].delivery_stats"},
			{"extend-plan", "batch.delivery_stats"},
		} {
			out := schemaOutput(t, tc.cmd)
			for _, sub := range subfields {
				field := tc.prefix + sub
				description := config.Text(schemaTextID(tc.cmd, field))
				testassert.False(t, !strings.Contains(out, "field: "+field+"\n") || !strings.Contains(out, description) || strings.HasPrefix(description, "review.schema."), "%s %s: %s undocumented:\n%s", lang, tc.cmd, field, out)
			}
		}
	}
}

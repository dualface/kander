package launch

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal/direct"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func buildCrossPlatformHelper(t *testing.T, outDir, baseName, source string) string {
	t.Helper()
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "main.go")
	testassert.NoErr(t, os.WriteFile(srcFile, []byte(source), 0o600))
	binName := baseName
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	outPath := filepath.Join(outDir, binName)
	cmd := exec.Command("go", "build", "-o", outPath, srcFile)
	out, err := cmd.CombinedOutput()
	testassert.False(t, err != nil, "go build helper: %v\n%s", err, out)
	return outPath
}

const wrapperContractHelperSrc = `package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type report struct {
	CWD        string            ` + "`json:\"cwd\"`" + `
	Args       []string          ` + "`json:\"args\"`" + `
	Env        map[string]string ` + "`json:\"env\"`" + `
	PromptText string            ` + "`json:\"prompt_text,omitempty\"`" + `
}

func main() {
	cwd, _ := os.Getwd()
	keys := []string{
		"KANDER_AGENT", "KANDER_AGENT_BIN", "KANDER_LAUNCH_CWD",
		"KANDER_TASK_ID", "KANDER_LAUNCH_KIND", "KANDER_SESSION_ID",
		"KANDER_DISCOVERY_PHASE", "KANDER_LAUNCH_START", "KANDER_PROMPT_FILE",
	}
	env := make(map[string]string, len(keys))
	for _, k := range keys {
		env[k] = os.Getenv(k)
	}
	var promptText string
	if pf := env["KANDER_PROMPT_FILE"]; pf != "" {
		if data, err := os.ReadFile(pf); err == nil {
			promptText = string(data)
		}
	}
	rep := report{CWD: cwd, Args: os.Args[1:], Env: env, PromptText: promptText}
	if outPath := os.Getenv("TEST_REPORT_FILE"); outPath != "" {
		data, _ := json.Marshal(rep)
		_ = os.WriteFile(outPath, data, 0o600)
	}
	if logPath := os.Getenv("TEST_PHASE_LOG"); logPath != "" {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%s:%s\n", env["KANDER_LAUNCH_KIND"], env["KANDER_DISCOVERY_PHASE"])
			_ = f.Close()
		}
	}
	switch os.Getenv("TEST_HELPER_MODE") {
	case "allocate":
		if countPath := os.Getenv("TEST_ALLOC_COUNT_FILE"); countPath != "" {
			if f, err := os.OpenFile(countPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				fmt.Fprintln(f, "alloc")
				_ = f.Close()
			}
		}
		if enteredPath := os.Getenv("TEST_ALLOC_ENTERED_FILE"); enteredPath != "" {
			_ = os.WriteFile(enteredPath, []byte("entered\n"), 0o600)
		}
		if releasePath := os.Getenv("TEST_ALLOC_RELEASE_FILE"); releasePath != "" {
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(releasePath); err == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		if os.Getenv("TEST_ALLOC_FAIL") != "" {
			os.Exit(42)
		}
		fmt.Println("warning: telemetry disabled")
		fmt.Println("  chat-allocated-01  ")
		fmt.Println("")
	case "discover":
		if env["KANDER_DISCOVERY_PHASE"] == "snapshot" {
			fmt.Println("old-session-1")
		} else {
			fmt.Println("old-session-1")
			fmt.Println("new-session-2")
		}
	}
}
`

func TestWrapperAllocateAndCursorDeclarativeContract(t *testing.T) {
	defDir := t.TempDir()
	scriptsDir := filepath.Join(defDir, "scripts")
	testassert.NoErr(t, os.MkdirAll(scriptsDir, 0o755))
	helperBin := buildCrossPlatformHelper(t, scriptsDir, "alloc-helper", wrapperContractHelperSrc)
	relHelper := "scripts/" + filepath.Base(helperBin)

	workDir := t.TempDir()
	reportFile := filepath.Join(t.TempDir(), "alloc-report.json")
	t.Setenv("TEST_HELPER_MODE", "allocate")
	t.Setenv("TEST_REPORT_FILE", reportFile)

	def := config.AgentDefinition{
		Name:          "plug",
		Path:          "{def_dir}/" + relHelper,
		DefinitionDir: defDir,
		Session: config.AgentSessionDefinition{
			Mode: "allocated",
			Allocate: &config.SessionAllocate{
				Command: []string{
					"{def_dir}/" + relHelper,
					"--cwd", "{cwd}",
					"--task", "{task_id}",
					"--model", "{model}",
					"--effort", "{effort}",
					"--agent", "{agent}",
					"--dir", "{def_dir}",
				},
				Output: &process.OutputSpec{Source: process.SourceStdout, Parse: process.ParseLastLine},
			},
		},
	}

	id, err := allocateAgentSession(sessionLaunch{
		AgentName:  "plug",
		AgentDef:   def,
		TaskID:     "task-42",
		Kind:       launchKindOrchestrate,
		Model:      "m-large",
		Effort:     "high",
		CWD:        workDir,
		Program:    &process.AgentProgram{Path: helperBin},
		Definition: &def.Session,
	})
	testassert.NoErr(t, err, "allocateAgentSession")
	testassert.Eq(t, id, "chat-allocated-01", "id")

	got := testkit.ReadJSON[struct {
		CWD  string            `json:"cwd"`
		Args []string          `json:"args"`
		Env  map[string]string `json:"env"`
	}](t, reportFile)
	wantCWD, _ := filepath.EvalSymlinks(workDir)
	gotCWD, _ := filepath.EvalSymlinks(got.CWD)
	testassert.Eq(t, gotCWD, wantCWD, "helper cwd")
	wantArgs := []string{"--cwd", workDir, "--task", "task-42", "--model", "m-large", "--effort", "high", "--agent", "plug", "--dir", defDir}
	testassert.True(t, slices.Equal(got.Args, wantArgs), "helper args = %q, want %q", got.Args, wantArgs)
	testassert.False(t, got.Env[envKanderAgent] != "plug" || got.Env[envKanderAgentBin] != helperBin || got.Env[envKanderLaunchCWD] != workDir || got.Env[envKanderTaskID] != "task-42" || got.Env[envKanderLaunchKind] != launchKindOrchestrate, "helper env = %#v", got.Env)

	// Built-in cursor must now use declarative allocated + last_line without hook:cursor-create-chat.
	cursorDef := config.AgentFor("cursor")
	testassert.False(t, cursorDef.Session.Mode != "allocated" || cursorDef.Session.Allocate == nil || !slices.Equal(cursorDef.Session.Allocate.Command, []string{"{path}", "create-chat"}) || cursorDef.Session.Allocate.Output == nil || cursorDef.Session.Allocate.Output.Parse != process.ParseLastLine, "cursor session definition = %+v", cursorDef.Session)
	cursorSess, err := newAgentSessionWithContext(sessionLaunch{
		AgentName: "cursor",
		CWD:       workDir,
		TaskID:    "task-cursor",
		Program:   &process.AgentProgram{Path: helperBin},
	}, config.DefaultConfig())
	testassert.False(t, err != nil || cursorSess.Reference != "chat-allocated-01", "cursor allocation = %+v, %v", cursorSess, err)
}

func TestWrapperDiscoveryScriptContractAndPromptFileLifecycle(t *testing.T) {
	defDir := t.TempDir()
	scriptsDir := filepath.Join(defDir, "scripts")
	testassert.NoErr(t, os.MkdirAll(scriptsDir, 0o755))
	helperBin := buildCrossPlatformHelper(t, scriptsDir, "disc-helper", wrapperContractHelperSrc)
	relHelper := "scripts/" + filepath.Base(helperBin)

	workDir := t.TempDir()
	clientHome := filepath.Join(t.TempDir(), "client-home")
	reportFile := filepath.Join(t.TempDir(), "disc-report.json")
	t.Setenv("TEST_HELPER_MODE", "discover")
	t.Setenv("TEST_REPORT_FILE", reportFile)

	def := config.AgentDefinition{
		Name:          "discplug",
		Path:          "{def_dir}/" + relHelper,
		DefinitionDir: defDir,
		Session: config.AgentSessionDefinition{
			Mode: "discovered",
			Discovery: &config.SessionDiscovery{
				Command: []string{
					"{def_dir}/" + relHelper,
					"--phase", "{phase}",
					"--prompt-file", "{prompt_file}",
					"--dir", "{def_dir}",
				},
				Format:     "lines",
				TimeoutMS:  5000,
				IntervalMS: 50,
			},
		},
	}

	provider := discoveredSessionProvider{}
	l := sessionLaunch{
		AgentName:  "discplug",
		AgentDef:   def,
		TaskID:     "task-disc",
		Kind:       launchKindCard,
		Prompt:     "execute the task carefully",
		ClientHome: clientHome,
		CWD:        workDir,
		Start:      time.Date(2026, 12, 11, 1, 2, 3, 456000000, time.UTC),
		Program:    &process.AgentProgram{Path: helperBin},
		Definition: &def.Session,
	}

	// Snapshot phase: KANDER_DISCOVERY_PHASE=snapshot, empty launch_start & prompt_file, --prompt-file dropped.
	prev, err := provider.Snapshot(l)
	testassert.NoErr(t, err, "Snapshot")
	_, ok := prev["old-session-1"]
	testassert.False(t, !ok || len(prev) != 1, "Snapshot = %v", prev)
	raw := []byte(testkit.ReadFile(t, reportFile))
	snapRep := testkit.UnmarshalJSON[struct {
		Args []string          `json:"args"`
		Env  map[string]string `json:"env"`
	}](t, raw)
	testassert.True(t, slices.Equal(snapRep.Args, []string{"--phase", "snapshot", "--dir", defDir}), "snapshot args = %q", snapRep.Args)
	testassert.False(t, snapRep.Env[envKanderDiscoveryPhase] != "snapshot" || snapRep.Env[envKanderLaunchStart] != "" || snapRep.Env[envKanderPromptFile] != "", "snapshot env = %#v", snapRep.Env)

	// Scan phase: creates temp prompt file, passes RFC3339Nano launch_start, cleans up temp prompt file on exit.
	foundID, err := discoverLaunchSession(provider, l, prev)
	testassert.NoErr(t, err, "discoverLaunchSession")
	testassert.Eq(t, foundID, "new-session-2", "foundID")
	raw, err = os.ReadFile(reportFile)
	testassert.NoErr(t, err)
	scanRep := testkit.UnmarshalJSON[struct {
		Args       []string          `json:"args"`
		Env        map[string]string `json:"env"`
		PromptText string            `json:"prompt_text"`
	}](t, raw)
	pf := scanRep.Env[envKanderPromptFile]
	testassert.False(t, pf == "" || !strings.HasPrefix(pf, filepath.Join(clientHome, launchPromptsDirName)), "KANDER_PROMPT_FILE = %q", pf)
	testassert.Eq(t, scanRep.PromptText, l.Prompt, "prompt file content")
	testassert.False(t, scanRep.Env[envKanderDiscoveryPhase] != "scan" || scanRep.Env[envKanderLaunchStart] != l.Start.UTC().Format(time.RFC3339Nano), "scan env = %#v", scanRep.Env)
	testassert.True(t, slices.Equal(scanRep.Args, []string{"--phase", "scan", "--prompt-file", pf, "--dir", defDir}), "scan args = %q", scanRep.Args)
	testassert.
		// Owned temporary prompt file must be removed after discovery completes.
		True(t, os.IsNotExist(testassert.ErrOf(os.Stat(pf))), "discovery temp prompt file %q should be removed after scan", pf)

	// When PromptFile is already owned by launch, discovery must reuse and preserve it.
	sharedPF, err := writeLaunchPromptFile(l.Prompt, "shared", clientHome)
	testassert.NoErr(t, err)
	defer removeLaunchPromptFile(sharedPF)
	l.PromptFile = sharedPF
	testassert.NoErr(t, testassert.ErrOf(discoverLaunchSession(provider, l, prev)), "discoverLaunchSession shared")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(sharedPF)), "shared prompt file %q must not be removed by discovery", sharedPF)
}

func TestSingleLayerEnvPriorityAcrossLaunchers(t *testing.T) {
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })

	def := config.AgentDefinition{
		Name:          "plug",
		Path:          "/usr/bin/plug",
		DefinitionDir: "/share/agents",
		Env: map[string]string{
			"CUSTOM_VAR":        "{def_dir}/data",
			"KANDER_AGENT":      "spoofed-agent",
			"CLAUDE_CONFIG_DIR": "spoofed-config",
		},
	}
	prog := process.AgentProgram{Path: "/usr/bin/plug"}
	layer1 := agentLaunchEnvironment(def, prog, "/work", "task-1", launchKindCard, "sess-1", "m1", "high", "")
	layer2 := map[string]string{"CLAUDE_CONFIG_DIR": "/real/claude", remote.EnvExecutionID: "exec-123"}
	layer3 := map[string]string{remote.EnvExecutionID: "exec-final"}

	// Direct launcher
	directInv := process.ProcessInvocation{Argv: []string{"/usr/bin/plug"}}
	directInv = withInvocationEnvironment(LaunchPlan{Launcher: direct.Foreground}, directInv, layer1)
	directInv = withInvocationEnvironment(LaunchPlan{Launcher: direct.Foreground}, directInv, layer2)
	directInv = withInvocationEnvironment(LaunchPlan{Launcher: direct.Foreground}, directInv, layer3)
	testassert.False(t, directInv.Env["CUSTOM_VAR"] != "/share/agents/data" || directInv.Env[envKanderAgent] != "plug" || directInv.Env["CLAUDE_CONFIG_DIR"] != "/real/claude" || directInv.Env[remote.EnvExecutionID] != "exec-final", "direct env priority wrong: %#v", directInv.Env)

	// POSIX container: must emit exactly ONE env prefix with highest-priority values.
	runtimeWindows = func() bool { return false }
	posixInv := process.ProcessInvocation{Argv: []string{"/usr/bin/plug", "--flag"}}
	posixInv = withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, posixInv, layer1)
	posixInv = withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, posixInv, layer2)
	posixInv = withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, posixInv, layer3)
	line, err := paneCommand(posixInv)
	testassert.NoErr(t, err, "posix paneCommand")
	testassert.False(t, strings.Count(line, "env ") != 1 || !strings.HasPrefix(line, "env "), "POSIX pane command must have exactly one env layer: %q", line)
	for _, want := range []string{
		"CUSTOM_VAR=/share/agents/data",
		"KANDER_AGENT=plug",
		"CLAUDE_CONFIG_DIR=/real/claude",
		"KANDER_EXECUTION_ID=exec-final",
	} {
		testassert.Contains(t, line, want, "POSIX pane command missing")
	}
	testassert.False(t, strings.Contains(line, "spoofed-agent") || strings.Contains(line, "spoofed-config") || strings.Contains(line, "exec-123"), "POSIX pane command leaked overwritten value: %q", line)

	// Windows PowerShell container
	runtimeWindows = func() bool { return true }
	winInv := process.ProcessInvocation{Argv: []string{`C:\bin\plug.exe`, "--flag"}}
	winInv = withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, winInv, layer1)
	winInv = withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, winInv, layer2)
	winInv = withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, winInv, layer3)
	psLine, err := paneCommand(winInv)
	testassert.NoErr(t, err, "windows paneCommand")
	testassert.False(t, !strings.Contains(psLine, "$env:KANDER_AGENT='plug';") || !strings.Contains(psLine, "$env:KANDER_EXECUTION_ID='exec-final';") || strings.Contains(psLine, "spoofed-agent"), "windows pane command wrong: %q", psLine)
}

func TestPromptPlaceholdersRenameMovesPromptAndPruning(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client-home")
	installGlobalAgent(t, "pfagent", map[string]any{
		"path":    "pfagent",
		"args":    map[string]any{"start": []string{"--prompt-file", "{prompt_file}", "--task", "{task_id}"}, "resume": []string{"--prompt", "{prompt}"}},
		"session": map[string]any{"mode": "generated"},
	})
	cfg := config.DefaultConfig()

	// Normal argv mode with {prompt_file}: writes file, expands in place, attachPromptWithTemplate does not append again.
	prepared, err := prepareAgentArguments("pfagent", "", "", AgentSession{Agent: "pfagent", Reference: "s1"}, false, cfg, sessionSettingsSpec{
		LaunchDir:  "/work",
		Prefix:     "task-pf",
		ClientHome: home,
		TaskID:     "task-pf",
		Prompt:     "hello prompt file",
	})
	testassert.NoErr(t, err, "prepareAgentArguments")
	defer removeLaunchPromptFile(prepared.PromptFile)
	testassert.NotEq(t, prepared.PromptFile, "", "expected prompt file to be created")
	data, err := os.ReadFile(prepared.PromptFile)
	testassert.False(t, err != nil || string(data) != "hello prompt file", "prompt file = %q, %v", string(data), err)
	plan := LaunchPlan{PromptDelivery: config.PromptDelivery{Mode: "argv"}}
	finalArgs := attachPromptWithTemplate(&plan, prepared.Template, prepared.Args, "hello prompt file")
	wantArgs := []string{"--prompt-file", prepared.PromptFile, "--task", "task-pf"}
	testassert.True(t, slices.Equal(finalArgs, wantArgs), "finalArgs = %q, want %q", finalArgs, wantArgs)

	// renameMovesPrompt() == true: drops --prompt-file and creates no new file.
	beforeEntries, _ := os.ReadDir(filepath.Join(home, launchPromptsDirName))
	moved, err := prepareAgentArguments("pfagent", "", "", AgentSession{Agent: "pfagent", Reference: "s1"}, false, cfg, sessionSettingsSpec{
		LaunchDir:        "/work",
		Prefix:           "task-pf",
		ClientHome:       home,
		TaskID:           "task-pf",
		Prompt:           "hello prompt file",
		MovePromptToPane: true,
	})
	testassert.NoErr(t, err, "prepareAgentArguments MovePromptToPane")
	testassert.Eq(t, moved.PromptFile, "", "MovePromptToPane must not write prompt file,")
	testassert.True(t, slices.Equal(moved.Args, []string{"--task", "task-pf"}), "MovePromptToPane args = %q, want [--task task-pf]", moved.Args)
	afterEntries, _ := os.ReadDir(filepath.Join(home, launchPromptsDirName))
	testassert.Eq(t, len(afterEntries), len(beforeEntries), "MovePromptToPane wrote unexpected file to launch-prompts")

	// 24h pruning removes old .txt files and keeps recent ones.
	dir := filepath.Join(home, launchPromptsDirName)
	oldFile := filepath.Join(dir, "stale-00000000.txt")
	testassert.NoErr(t, os.WriteFile(oldFile, []byte("old"), 0o600))
	oldTime := time.Now().Add(-25 * time.Hour)
	testassert.NoErr(t, os.Chtimes(oldFile, oldTime, oldTime))
	pruneLaunchPromptsDir(dir, time.Now())
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(oldFile))), "stale prompt file %q should have been pruned", oldFile)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(prepared.PromptFile)), "fresh prompt file %q should remain", prepared.PromptFile)
}

func TestWindowsCaseInsensitiveEnvMergeContainerAndDirect(t *testing.T) {
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	runtimeWindows = func() bool { return true }

	def := config.AgentDefinition{
		Name:          "plug",
		Path:          `C:\bin\plug.exe`,
		DefinitionDir: `C:\share\agents`,
		Env: map[string]string{
			"Path":              `C:\plugin-low`,
			"kander_agent":      "spoofed-agent",
			"claude_config_dir": `C:\spoofed-claude`,
			"CUSTOM_ONLY":       "kept",
		},
	}
	prog := process.AgentProgram{Path: `C:\bin\plug.exe`}
	layer1 := agentLaunchEnvironment(def, prog, `C:\work`, "task-1", launchKindCard, "sess-1", "m1", "high", "")
	layer2 := map[string]string{
		"PATH":                `C:\start-order-high`,
		"CLAUDE_CONFIG_DIR":   `C:\real-claude`,
		remote.EnvExecutionID: "exec-1",
	}
	layer3 := map[string]string{remote.EnvExecutionID: "exec-final"}

	// Direct launch: inv.Env and envSlice must retain only the highest-priority casing.
	directInv := process.ProcessInvocation{Argv: []string{`C:\bin\plug.exe`}}
	directInv = withInvocationEnvironment(LaunchPlan{Launcher: direct.Foreground}, directInv, layer1)
	directInv = withInvocationEnvironment(LaunchPlan{Launcher: direct.Foreground}, directInv, layer2)
	directInv = withInvocationEnvironment(LaunchPlan{Launcher: direct.Foreground}, directInv, layer3)
	testassert.False(t, directInv.Env["PATH"] != `C:\start-order-high` || directInv.Env[envKanderAgent] != "plug" || directInv.Env["CLAUDE_CONFIG_DIR"] != `C:\real-claude` || directInv.Env[remote.EnvExecutionID] != "exec-final" || directInv.Env["CUSTOM_ONLY"] != "kept", "direct env = %#v", directInv.Env)
	for _, banned := range []string{"Path", "kander_agent", "claude_config_dir"} {
		testassert.NoKey(t, directInv.Env, banned, "lower-priority case variant %q survived in direct env: %#v", banned, directInv.Env)
	}
	serialized := strings.Join(envSlice(directInv.Env), "\n")
	testassert.False(t, strings.Contains(serialized, "plugin-low") || strings.Contains(serialized, "spoofed-"), "lower-priority value leaked into envSlice:\n%s", serialized)

	// Windows PowerShell container: paneCommand must emit only the winning key/value.
	winInv := process.ProcessInvocation{Argv: []string{`C:\bin\plug.exe`, "--flag"}}
	winInv = withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, winInv, layer1)
	winInv = withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, winInv, layer2)
	winInv = withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, winInv, layer3)
	psLine, err := paneCommand(winInv)
	testassert.NoErr(t, err, "windows paneCommand")
	for _, want := range []string{
		`$env:PATH='C:\start-order-high';`,
		`$env:KANDER_AGENT='plug';`,
		`$env:CLAUDE_CONFIG_DIR='C:\real-claude';`,
		`$env:KANDER_EXECUTION_ID='exec-final';`,
	} {
		testassert.Contains(t, psLine, want, "PowerShell command missing")
	}
	for _, unwanted := range []string{"$env:Path=", "$env:kander_agent=", "$env:claude_config_dir=", "plugin-low", "spoofed-"} {
		testassert.NotContains(t, psLine, unwanted, "PowerShell command leaked")
	}
}

func TestRemoteStartDeferredAllocateUsesGenerationWorktreeCWD(t *testing.T) {
	skipOnWindows(t)
	source, head := integrationGit(t)
	lifecycleGit(t, source, "branch", "v2", head)
	bare := filepath.Join(t.TempDir(), "common.git")
	lifecycleGit(t, source, "clone", "--bare", source, bare)
	_, session, task, _, _ := remoteLifecycleFixture(t, "deferred-alloc", bare)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))

	defDir := t.TempDir()
	scriptsDir := filepath.Join(defDir, "scripts")
	testassert.NoErr(t, os.MkdirAll(scriptsDir, 0o755))
	helperBin := buildCrossPlatformHelper(t, scriptsDir, "alloc-wt-helper", wrapperContractHelperSrc)
	relHelper := "scripts/" + filepath.Base(helperBin)

	agentDef := map[string]any{
		"schema_version": config.AgentSchemaVersion,
		"name":           "allocplug",
		"path":           "{def_dir}/" + relHelper,
		"args":           map[string]any{"start": []string{"--session", "{session}"}, "resume": []string{"--resume", "{session}"}},
		"session": map[string]any{
			"mode": "allocated",
			"allocate": map[string]any{
				"command": []string{"{def_dir}/" + relHelper, "alloc"},
				"output":  map[string]any{"source": "stdout", "parse": "last_line"},
			},
		},
	}
	rawDef := testkit.MarshalJSON(t, agentDef)
	testassert.NoErr(t, os.WriteFile(filepath.Join(defDir, "allocplug.json"), rawDef, 0o600))
	previousDirs := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Root: defDir, Path: defDir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = previousDirs
		config.ReloadAgentDefinitions()
	})

	reportFile := filepath.Join(t.TempDir(), "alloc-wt-report.json")
	t.Setenv("TEST_HELPER_MODE", "allocate")
	t.Setenv("TEST_REPORT_FILE", reportFile)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("allocplug", "tmux", task.TaskID)), "StartRemote")

	creds, err := remote.Credentials(session.Home)
	testassert.False(t, err != nil || len(creds) != 1, "credentials = %+v, err = %v", creds, err)
	worktree := creds[0].Worktree
	testassert.NotEq(t, worktree, "", "expected generation worktree to be created")

	got := testkit.ReadJSON[struct {
		CWD string            `json:"cwd"`
		Env map[string]string `json:"env"`
	}](t, reportFile)
	wantWT, _ := filepath.EvalSymlinks(worktree)
	gotWT, _ := filepath.EvalSymlinks(got.CWD)
	testassert.Eq(t, gotWT, wantWT, "allocate helper CWD")
	testassert.Eq(t, got.Env[envKanderLaunchCWD], worktree, "KANDER_LAUNCH_CWD")

	updated, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, board.MetadataFrom(updated.Text, board.FieldSession), "allocplug chat-allocated-01", "card SESSION")
	testassert.Eq(t, creds[0].Session, "allocplug chat-allocated-01", "credential Session")
}

func TestChatAndTriageInvokeDiscoveredSnapshotAndScanWithoutCardMarker(t *testing.T) {
	skipOnWindows(t)
	root, _, _ := setupBoard(t)

	defDir := t.TempDir()
	scriptsDir := filepath.Join(defDir, "scripts")
	testassert.NoErr(t, os.MkdirAll(scriptsDir, 0o755))
	helperBin := buildCrossPlatformHelper(t, scriptsDir, "chat-triage-disc", wrapperContractHelperSrc)
	relHelper := "scripts/" + filepath.Base(helperBin)

	agentDef := map[string]any{
		"schema_version": config.AgentSchemaVersion,
		"name":           "discwrap",
		"path":           "{def_dir}/" + relHelper,
		"args":           map[string]any{"start": []string{}, "resume": []string{"--resume", "{session}"}},
		"session": map[string]any{
			"mode": "discovered",
			"discovery": map[string]any{
				"command":     []string{"{def_dir}/" + relHelper, "--phase", "{phase}"},
				"format":      "lines",
				"timeout_ms":  5000,
				"interval_ms": 50,
			},
		},
	}
	rawDef := testkit.MarshalJSON(t, agentDef)
	testassert.NoErr(t, os.WriteFile(filepath.Join(defDir, "discwrap.json"), rawDef, 0o600))
	previousDirs := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Root: defDir, Path: defDir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = previousDirs
		config.ReloadAgentDefinitions()
	})

	cfg := envConfig("discwrap", "tmux", nil)
	cfg.ChatAgent = "discwrap"
	loadEffective = func() (*config.Config, error) { return cfg, nil }

	t.Setenv("TEST_HELPER_MODE", "discover")

	// 1. Chat launch must run snapshot then scan with KANDER_LAUNCH_KIND=chat and write no pane marker.
	chatLog := filepath.Join(t.TempDir(), "chat-phases.log")
	t.Setenv("TEST_PHASE_LOG", chatLog)
	testassert.NoErr(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "hello chat"})), "StartChat")
	chatPhases := []byte(testkit.ReadFile(t, chatLog))
	got := strings.Fields(string(chatPhases))
	testassert.True(t, slices.Equal(got, []string{"chat:snapshot", "chat:scan"}), "chat discovery phases = %q, want [chat:snapshot chat:scan]", got)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(root, "tmux.log.pane-setopt")))), "chat launch must not set card pane session marker")

	// 2. Triage launch must run snapshot then scan with KANDER_LAUNCH_KIND=triage and write no pane marker.
	triageLog := filepath.Join(t.TempDir(), "triage-phases.log")
	t.Setenv("TEST_PHASE_LOG", triageLog)
	req := triageRequest(t, root)
	req.Agent = "discwrap"
	req.Launcher = "tmux"
	testassert.NoErr(t, testassert.ErrOf(StartTriage(req)), "StartTriage")
	triagePhases := []byte(testkit.ReadFile(t, triageLog))
	if got := strings.Fields(string(triagePhases)); !slices.Equal(got, []string{"triage:snapshot", "triage:scan"}) {
		t.Fatalf("triage discovery phases = %q, want [triage:snapshot triage:scan]", got)
	}
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(root, "tmux.log.pane-setopt")))), "triage launch must not set card pane session marker")
}

func TestRemoteStartDeferredAllocateRecoveryAtBothInterruptPoints(t *testing.T) {
	skipOnWindows(t)
	for _, tc := range []struct {
		name            string
		failDuringAlloc bool
		wantAllocState  string
		wantSession     string
	}{
		{"during-allocate", true, remote.AllocationPending, "allocplug"},
		{"after-allocate-before-launch", false, remote.AllocationReady, "allocplug chat-allocated-01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var blockRollback atomic.Bool
			blockRollback.Store(true)
			previousMiddleware := remoteFixtureMiddleware
			remoteFixtureMiddleware = func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if blockRollback.Load() && req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/execution") {
						body, err := io.ReadAll(req.Body)
						if err == nil {
							req.Body = io.NopCloser(bytes.NewReader(body))
							var update api.ExecutionUpdate
							if json.Unmarshal(body, &update) == nil && update.Action == api.ExecutionRollback {
								http.Error(w, "simulated crash before rollback", http.StatusInternalServerError)
								return
							}
						}
					}
					next.ServeHTTP(w, req)
				})
			}
			t.Cleanup(func() { remoteFixtureMiddleware = previousMiddleware })

			source, head := integrationGit(t)
			lifecycleGit(t, source, "branch", "v2", head)
			bare := filepath.Join(t.TempDir(), "common.git")
			lifecycleGit(t, source, "clone", "--bare", source, bare)
			_, session, task, _, _ := remoteLifecycleFixture(t, "deferred-recover-"+tc.name, bare)

			defDir := t.TempDir()
			scriptsDir := filepath.Join(defDir, "scripts")
			testassert.NoErr(t, os.MkdirAll(scriptsDir, 0o755))
			helperBin := buildCrossPlatformHelper(t, scriptsDir, "alloc-rec-helper", wrapperContractHelperSrc)
			relHelper := "scripts/" + filepath.Base(helperBin)
			rawDef := testkit.MarshalJSON(t, map[string]any{"schema_version": config.AgentSchemaVersion, "name": "allocplug", "path": "{def_dir}/" + relHelper, "args": map[string]any{"start": []string{"--session", "{session}"}, "resume": []string{"--resume", "{session}"}}, "session": map[string]any{"mode": "allocated", "allocate": map[string]any{"command": []string{"{def_dir}/" + relHelper, "alloc"}, "output": map[string]any{"source": "stdout", "parse": "last_line"}}}})
			testassert.NoErr(t, os.WriteFile(filepath.Join(defDir, "allocplug.json"), rawDef, 0o600))
			previousDirs := config.AgentDefinitionDirs
			config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
				return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Root: defDir, Path: defDir}}
			}
			config.ReloadAgentDefinitions()
			t.Cleanup(func() {
				config.AgentDefinitionDirs = previousDirs
				config.ReloadAgentDefinitions()
			})

			allocCountFile := filepath.Join(t.TempDir(), "alloc-count.log")
			t.Setenv("TEST_HELPER_MODE", "allocate")
			t.Setenv("TEST_ALLOC_COUNT_FILE", allocCountFile)

			input := remoteLaunchInput{Agent: "allocplug", Launcher: "tmux", TaskID: task.TaskID}
			if tc.failDuringAlloc {
				t.Setenv("TEST_ALLOC_FAIL", "1")
				t.Setenv("TEST_ALLOC_ENTERED_FILE", "")
				t.Setenv("TEST_ALLOC_RELEASE_FILE", "")
				testassert.Err(t, testassert.ErrOf(StartRemote("allocplug", "tmux", task.TaskID)), "first StartRemote must fail when allocator fails and rollback is blocked")
			} else {
				stubLaunchSignals(t)
				li := installLaunchInterrupt()
				t.Cleanup(li.close)
				enteredFile := filepath.Join(t.TempDir(), "alloc-entered")
				releaseFile := filepath.Join(t.TempDir(), "alloc-release")
				t.Setenv("TEST_ALLOC_FAIL", "")
				t.Setenv("TEST_ALLOC_ENTERED_FILE", enteredFile)
				t.Setenv("TEST_ALLOC_RELEASE_FILE", releaseFile)

				waitDone := make(chan error, 1)
				go func() {
					deadline := time.Now().Add(10 * time.Second)
					for time.Now().Before(deadline) {
						if _, statErr := os.Stat(enteredFile); statErr == nil {
							// Arm interrupt while allocate is in flight so
							// journalDeferredAgentSession finishes and saves
							// AllocationReady, then the next checkpoint stops
							// before launchAgent sends any command.
							li.receive(os.Interrupt)
							waitDone <- os.WriteFile(releaseFile, []byte("go\n"), 0o600)
							return
						}
						time.Sleep(5 * time.Millisecond)
					}
					waitDone <- os.ErrDeadlineExceeded
				}()

				firstInput := input
				firstInput.Interrupt = li
				testassert.Err(t, testassert.ErrOf(launchRemote(firstInput)), "first launchRemote must fail when interrupted after allocate and rollback is blocked")
				testassert.NoErr(t, <-waitDone, "allocator handshake")
			}

			// Verify the production first-start path persisted claim-pending
			// with the expected deferred AllocationState and Session.
			receipt, found, err := session.PeekAction("task-launch", launchReceiptInput{task.TaskID, input})
			testassert.False(t, err != nil || !found, "PeekAction after first start: found=%v err=%v", found, err)
			testassert.Eq(t, receipt.Phase, "claim-pending", "receipt.Phase")
			testassert.Eq(t, receipt.AgentCommand, remote.AgentCommandPending, "receipt.AgentCommand")
			testassert.Eq(t, receipt.AllocationState, tc.wantAllocState, "receipt.AllocationState")
			testassert.Eq(t, receipt.Session, tc.wantSession, "receipt.Session")

			countAllocations := func() int {
				data := []byte(testkit.ReadFile(t, allocCountFile))
				lines := strings.Fields(string(data))
				return len(lines)
			}
			testassert.Eq(t, countAllocations(), 1, "allocator invocations after first start")

			// Allow rollback on retry and clear interrupt/fail env. Retrying
			// StartRemote must recover and roll back the claim to todo without
			// re-running the external allocator or leaving the card stuck.
			blockRollback.Store(false)
			t.Setenv("TEST_ALLOC_FAIL", "")
			t.Setenv("TEST_ALLOC_ENTERED_FILE", "")
			t.Setenv("TEST_ALLOC_RELEASE_FILE", "")

			_, err = StartRemote("allocplug", "tmux", task.TaskID)
			testassert.False(t, err == nil || !strings.HasPrefix(err.Error(), config.Text("remote.launch_no_executor_reconciled", "")), "StartRemote recovery err = %v, want launch_no_executor_reconciled", err)
			testassert.Eq(t, countAllocations(), 1, "allocator invocations after recovery")
			current, err := session.Project.Show(t.Context(), task.TaskID)
			testassert.NoErr(t, err)
			testassert.Eq(t, current.State, "todo", "card state after recovery")
			creds, err := remote.Credentials(session.Home)
			testassert.False(t, err != nil || len(creds) != 0, "credentials after rollback = %+v, err = %v", creds, err)
		})
	}
}

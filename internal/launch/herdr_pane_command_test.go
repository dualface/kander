package launch

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientadoption"
	receipt "github.com/dualface/kander/v2/internal/statemachine/clientlaunchreceipt"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const fakeHerdrLaunchSource = `package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

func main() {
	args := os.Args[1:]
	if len(args) >= 2 && args[0] == "tab" && args[1] == "create" {
		payload, _ := json.Marshal(map[string]any{
			"result": map[string]any{
				"tab":       map[string]any{"tab_id": "w1:t7"},
				"root_pane": map[string]any{"pane_id": "w1:p7"},
			},
		})
		fmt.Println(string(payload))
		return
	}
	if len(args) >= 2 && args[0] == "pane" && args[1] == "wait-output" {
		return
	}
	if len(args) >= 4 && args[0] == "pane" && args[1] == "run" {
		os.WriteFile(os.Getenv("FAKE_HERDR_RUN_LOG"), []byte(args[3]), 0o644)
		task := regexp.MustCompile("[0-9]{8}-[a-z0-9-]+-task").FindString(args[3])
		if task != "" {
			created := time.Now().UTC()
			root := filepath.Join(os.Getenv("CODEX_HOME"), "sessions", filepath.FromSlash(created.Format("2006/01/02")))
			os.MkdirAll(root, 0o700)
			header, _ := json.Marshal(map[string]any{"type":"session_meta","payload":map[string]any{"id":"fake-codex-session","cwd":os.Getenv("KANBAN_LAUNCH_CWD"),"timestamp":created.Format(time.RFC3339Nano)}})
			message, _ := json.Marshal(map[string]any{"type":"event_msg","payload":map[string]any{"type":"user_message","message":fmt.Sprintf("执行 Kanban 任务 %s; full instructions are in the UTF-8 task file at /tmp/task.md; read the complete file first and follow it exactly.",task)}})
			body := string(header)+"\n"+string(message)+"\n"
			os.WriteFile(filepath.Join(root, "rollout-"+task+".jsonl"), []byte(body), 0o600)
		}
		return
	}
	fmt.Fprintln(os.Stderr, "unexpected herdr args")
	os.Exit(1)
}
`

func buildFakeHerdrLauncher(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	testkit.WriteFile(t, source, fakeHerdrLaunchSource)
	name := "herdr"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary := filepath.Join(dir, name)
	build := exec.Command("go", "build", "-o", binary, source)
	build.Dir = dir
	out, err := build.CombinedOutput()
	testassert.False(t, err != nil, "build fake herdr: %v %s", err, out)
	return binary
}

func TestLaunchAgentSendsShellSpecificCommandToHerdr(t *testing.T) {
	resetLang(t)
	binary := buildFakeHerdrLauncher(t)
	log := filepath.Join(t.TempDir(), "run.txt")
	t.Setenv("FAKE_HERDR_RUN_LOG", log)
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })

	plan := LaunchPlan{Launcher: "herdr", Target: terminal.Target{Program: binary, Workspace: "w1"}}
	invocation := process.ProcessInvocation{
		Argv:     []string{`C:\tools\cmd.exe`, "/c", "%KDR_0%"},
		ShellEnv: map[string]string{"KDR_0": `"C:\tools\codex.cmd"`},
	}

	runtimeWindows = func() bool { return true }
	outcome, err := launchAgent(plan, filepath.Join(t.TempDir(), "kanban"), "tab-label", invocation, nil, nil, nil)
	testassert.NoErr(t, err)
	testassert.False(t, outcome.Container != "w1:t7" || outcome.Pane != "w1:p7", "outcome=%+v", outcome)
	got := readRunLog(t, log)
	want := `$env:KDR_0='"C:\tools\codex.cmd"'; & 'C:\tools\cmd.exe' '/c' '%KDR_0%'`
	testassert.Eq(t, got, want, "windows command")

	runtimeWindows = func() bool { return false }
	testassert.NoErr(t, testassert.ErrOf(launchAgent(plan, filepath.Join(t.TempDir(), "kanban"), "tab-label", invocation, nil, nil, nil)))
	wantPosix := posixJoin(append([]string{"env", `KDR_0="C:\tools\codex.cmd"`}, invocation.Argv...))
	testassert.Eq(t, readRunLog(t, log), wantPosix, "posix herdr command")
}

func readRunLog(t *testing.T, path string) string {
	t.Helper()
	data := []byte(testkit.ReadFile(t, path))
	return string(data)
}

func writeResolvableAgent(t *testing.T, dir, name string) {
	t.Helper()
	body := "#!/bin/sh\nexit 0\n"
	if runtime.GOOS == "windows" {
		name += ".cmd"
		body = "@echo off\r\n"
	}
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755))
}

func TestCommandStartUsesShellInvocationForHerdr(t *testing.T) {
	root, _, fakeBin := setupBoard(t)
	writeResolvableAgent(t, fakeBin, "codex")
	herdr := buildFakeHerdrLauncher(t)
	t.Setenv("FAKE_HERDR_RUN_LOG", filepath.Join(t.TempDir(), "run.txt"))
	t.Setenv("PATH", filepath.Dir(herdr)+string(os.PathListSeparator)+fakeBin)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")

	t.Cleanup(func() {
		newInvocation = process.NewProcessInvocation
		newShellInvocation = process.NewShellInvocation
	})
	var shell, direct int
	newShellInvocation = func(p process.AgentProgram, a []string, e map[string]string) (process.ProcessInvocation, error) {
		shell++
		return process.NewShellInvocation(p, a, e)
	}
	newInvocation = func(p process.AgentProgram, a []string, e map[string]string) (process.ProcessInvocation, error) {
		direct++
		return process.NewProcessInvocation(p, a, e)
	}

	taskID, _ := makeTodo(t, root, "shell-invocation")
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "", "herdr", taskID) })), "start")
	testassert.False(t, shell != 1 || direct != 0, "shell=%d direct=%d", shell, direct)
}

func TestOnlyLaunchInvocationCallsNewInvocation(t *testing.T) {
	files := token.NewFileSet()
	entries, err := os.ReadDir(".")
	testassert.NoErr(t, err)
	found := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(files, name, nil, 0)
		testassert.NoErr(t, err)
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				var name string
				switch fun := call.Fun.(type) {
				case *ast.Ident:
					name = fun.Name
				case *ast.SelectorExpr:

					if qualifier, ok := fun.X.(*ast.Ident); ok && qualifier.Name == "process" {
						name = fun.Sel.Name
					}
				}
				if name != "newInvocation" && name != "NewProcessInvocation" {
					return true
				}
				found++
				if fn.Name.Name != "launchInvocation" {
					t.Errorf("%s: %s 直接调用了 newInvocation, 应改用 launchInvocation",
						files.Position(call.Pos()), fn.Name.Name)
				}
				return true
			})
		}
	}
	testassert.NotEq(t, found, 0, "没有找到 newInvocation 的调用, 断言失效")
}

func TestTakeStartOrderRemovesTheVariable(t *testing.T) {
	t.Setenv(process.EnvStartOrder, "so-0123456789abcdef")
	testassert.Eq(t, takeStartOrder(), "so-0123456789abcdef", "order")
	value, ok := os.LookupEnv(process.EnvStartOrder)
	testassert.False(t, ok, "the order stayed in the environment: %q", value)
	t.Setenv(process.EnvStartOrder, "not an identity")
	testassert.Eq(t, takeStartOrder(), "", "a malformed order was taken")
	testassert.Eq(t, takeStartOrder(), "", "no order")
}

func TestAgentStartEnvironmentOfAnOrder(t *testing.T) {
	if runtimeWindows() {
		t.Skip("the POSIX pane command")
	}
	t.Setenv("PATH", "/scanned/bin")
	t.Setenv("CLAUDE_CONFIG_DIR", "/accounts/two")
	t.Setenv("CODEX_HOME", "/accounts/codex")
	plain := agentStartEnvironment("exec-1", "", "claude", codeModeNone)
	testassert.False(t, len(plain) != 2 || plain[remote.EnvExecutionID] != "exec-1", "a start without an order = %v", plain)
	values := agentStartEnvironment("exec-1", "so-0123456789abcdef", "claude", codeModeNone)
	testassert.False(t, values["PATH"] != "/scanned/bin" || values["CLAUDE_CONFIG_DIR"] != "/accounts/two" || values[remote.EnvExecutionID] != "exec-1", "order environment = %v", values)
	testassert.NoKey(t, values, "CODEX_HOME", "another agent's variable reached the agent: %v", values)
	inv := withInvocationEnvironment(LaunchPlan{Launcher: "tmux-session"}, process.ProcessInvocation{Argv: []string{"/bin/claude", "--prompt"}}, values)
	line, err := paneCommand(inv)
	testassert.NoErr(t, err)
	testassert.True(t, strings.HasPrefix(line, "env CLAUDE_CONFIG_DIR=/accounts/two KANDER_COORDINATOR_EXECUTION_ID= KANDER_EXECUTION_ID=exec-1 PATH=/scanned/bin /bin/claude"), "pane command = %s", line)
}

func refuseAdoptionStep(t *testing.T, target clientadoption.Event) {
	t.Helper()
	previous := stepAdoption
	rejected := false
	stepAdoption = func(s clientadoption.State, e clientadoption.Event, p clientadoption.Params) (clientadoption.State, bool) {
		if !rejected && reflect.TypeOf(e) == reflect.TypeOf(target) {
			rejected = true
			return s, false
		}
		return previous(s, e, p)
	}
	t.Cleanup(func() {
		stepAdoption = previous
		testassert.CheckTrue(t, rejected, "did not reach %T", target)
	})
}

func TestRemoteAdoptionKernelRefusalPreservesRepairPrefix(t *testing.T) {
	const reference = "retry-kernel"
	const repaired = "codex " + reference
	for _, tc := range []struct {
		event                      clientadoption.Event
		marker, server, credential string
	}{
		{clientadoption.PaneMarker{}, "", "codex", "codex"},
		{clientadoption.ServerSession{}, reference, "codex", "codex"},
		{clientadoption.LocalCredential{}, reference, repaired, "codex"},
		{clientadoption.Recheck{}, reference, repaired, repaired},
		{clientadoption.ServerAdopt{}, reference, repaired, repaired},
	} {
		t.Run(reflect.TypeOf(tc.event).Name(), func(t *testing.T) {
			f := setupPaneAdoption(t, "", "codex", false)
			f.rollout(t, reference)
			refuseAdoptionStep(t, tc.event)
			code, _, _ := runTestAdoption(f.task)
			testassert.False(t, code == 0, "adoption bypassed a refusal")
			f.assertMarker(t, tc.marker, tc.marker != "")
			state, credential := adoptionState(t, f.service, f.task)
			testassert.False(t, state.Record.Status != board.ExecutionUnresolved || state.Record.Session != tc.server || credential.Session != tc.credential, "unexpected repair prefix: status %s, server %q, credential %q", state.Record.Status, state.Record.Session, credential.Session)
			if tc.marker != "" {
				requireRetryAdoption(t, f, reference)
				return
			}
			if code, _, errOut := runTestAdoption(f.task); code != 0 {
				t.Fatalf("fresh retry failed: %s", errOut)
			}
			f.assertMarker(t, reference, true)
		})
	}
}

func TestLaunchReceiptRefusalLeavesJournalUntouched(t *testing.T) {
	s := &remote.Session{Home: t.TempDir(), ServerURL: "https://example.invalid", Info: api.Project{ID: "project"}}
	j, _, err := s.BeginAction("task-launch", "executor")
	testassert.NoErr(t, err)
	defer j.Close()
	checkRefusal := func(fn func() error) {
		t.Helper()
		before := j.Value
		raw := []byte(testkit.ReadFile(t, j.Path))
		testassert.Err(t, fn(), "expected kernel refusal")
		after, err := os.ReadFile(j.Path)
		testassert.False(t, err != nil || !reflect.DeepEqual(before, j.Value) || !bytes.Equal(raw, after), "refusal mutated journal in %s: %v", before.Phase, err)
	}
	step := func(event receipt.Event) {
		t.Helper()
		testassert.NoErr(t, saveLaunchTransition(j, event, true), "%T", event)
	}
	refuse := func(event receipt.Event) {
		t.Helper()
		checkRefusal(func() error { return saveLaunchTransition(j, event, true) })
	}
	refuse(receipt.MarkCommandSent{})
	claim := func() error {
		return freezeRemoteLaunch(j, "task", api.ClaimRequest{ExecutionID: j.Value.ExecutionID}, nil, false, "")
	}
	testassert.NoErr(t, claim())
	checkRefusal(claim)
	step(receipt.BeginDeferred{})
	refuse(receipt.BeginDeferred{})
	refuse(receipt.EnterLaunching{})
	step(receipt.ReadyDeferred{})
	refuse(receipt.BeginDeferred{})
	step(receipt.EnterLaunching{})
	refuse(receipt.EnterPromptAttempted{})
	refuse(receipt.Complete{})
	if stopped, err := restartLaunchDecision(j); err != nil || !stopped {
		t.Fatalf("pre-send restart: %v %v", stopped, err)
	}
	step(receipt.MarkCommandSent{})
	refuse(receipt.AutoFail{})
	refuse(receipt.MarkCommandSent{})
	if stopped, err := restartLaunchDecision(j); err != nil || stopped {
		t.Fatalf("post-send restart: %v %v", stopped, err)
	}
	step(receipt.EnterPromptAttempted{})
	refuse(receipt.EnterPromptAttempted{})
	step(receipt.Complete{})
	refuse(receipt.Unresolve{})
	refuse(receipt.Prepare{})
	checkRefusal(claim)
	testassert.NoErr(t, j.Close())
	testassert.Err(t, testassert.ErrOf(restartLaunchDecision(j)), "accepted a released journal handle")
}

func TestLaunchReceiptDecisionMatrix(t *testing.T) {
	for _, phase := range []string{"prepared", "allocating-session", "session-ready", "claim-pending", "launching", "prompt-attempted", "failed", "complete", "unresolved", "unknown"} {
		for _, command := range []string{"", remote.AgentCommandPending, remote.AgentCommandSent, "unknown"} {
			for _, window := range []string{"", "tmux:window"} {
				for _, allocation := range []string{"", remote.AllocationPending, remote.AllocationReady} {
					action := remote.LocalAction{Phase: phase, AgentCommand: command, Window: window, AllocationState: allocation}
					proof := action.LaunchStopProof()
					want := (phase == "claim-pending" || phase == "launching") && command == remote.AgentCommandPending && window == ""
					testassert.Eq(t, proof.Stopped, want, "%s/%s/%s/%s: %+v", phase, command, window, allocation, proof)
				}
			}
		}
	}
}

func TestLaunchReceiptLiveJudgment(t *testing.T) {
	for i := 0; i < 16; i++ {
		superseded, known, evidence, attempted := i&1 != 0, i&2 != 0, i&4 != 0, i&8 != 0
		want := verdictKeep
		if superseded {
			want = verdictSuperseded
		} else if known && !evidence && !attempted {
			want = verdictCleanup
		}
		got := judgeLaunchPlan(superseded, known, evidence, attempted)
		testassert.Eq(t, got, want, "judgment %04b: %v want %v", i, got, want)
		for _, unknown := range []bool{false, true} {
			for _, closeErr := range []string{"", "failed"} {
				failure := LaunchFailure{Verdict: got, DeliveryUnknown: unknown, CloseError: closeErr}
				testassert.Eq(t, liveLaunchCleanup(&failure), (want == verdictCleanup && !unknown && closeErr == ""), "unsafe settlement")
			}
		}
	}
}

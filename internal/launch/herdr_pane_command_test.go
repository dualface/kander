package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientadoption"
	receipt "github.com/dualface/kander/v2/internal/statemachine/clientlaunchreceipt"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// fakeHerdrLaunchSource answers only the three subcommands launchAgent uses and
// writes whatever `pane run` receives verbatim to FAKE_HERDR_RUN_LOG. It is
// compiled to a binary rather than written as a /bin/sh script so this path runs
// on Windows too.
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

// launchAgent must hand the exact line paneCommand rendered to herdr pane run.
// A Windows pane runs PowerShell, where POSIX-style quoting is printed back
// verbatim and the agent never starts.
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

// writeResolvableAgent writes a fake agent that this platform's ResolveAgentProgram can actually find.
func writeResolvableAgent(t *testing.T, dir, name string) {
	t.Helper()
	body := "#!/bin/sh\nexit 0\n"
	if runtime.GOOS == "windows" {
		name += ".cmd"
		body = "@echo off\r\n"
	}
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755))
}

// start through herdr must build the invocation in shell form: on Windows only
// cmd.exe variable references restore argv verbatim (%VAR% for the .cmd agent
// of this fixture), and handing argv straight to PowerShell loses embedded
// double quotes.
// This case watches whether the real call sites use launchInvocation, not
// launchInvocation itself.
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

// launchInvocation is the only place allowed to call newInvocation directly: the
// card launch points (start / resume / takeover) must route through
// it so the form follows the launcher, or a Windows herdr pane goes back to
// receiving native argv that PowerShell cannot reassemble.
// Watching that invariant with the AST is cheaper than writing one integration
// case per call site.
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
					// Bypassing the package variable and calling process.NewProcessInvocation directly breaks the invariant too.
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

// kander start takes the order of a worker's start out of its own environment
// before it starts anything, so no agent or terminal server inherits it.
func TestTakeStartOrderRemovesTheVariable(t *testing.T) {
	t.Setenv(process.EnvStartOrder, "so-0123456789abcdef")
	testassert.Eq(t, takeStartOrder(), "so-0123456789abcdef", "order")
	value, ok := os.LookupEnv(process.EnvStartOrder)
	testassert.False(t, ok, "the order stayed in the environment: %q", value)
	t.Setenv(process.EnvStartOrder, "not an identity")
	testassert.Eq(t, takeStartOrder(), "", "a malformed order was taken")
	testassert.Eq(t, takeStartOrder(), "", "no order")
}

// The start of an order passes the scanned PATH and the set config_home.env
// variables of its agent in the pane command: a terminal server that already
// runs would start the agent with its own environment. Another start passes
// only the execution identity.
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

func TestIntegrationOutputKeepsLogicalSourceAndAddsLocalSource(t *testing.T) {
	ref := "refs/heads/kander/project/integrations/execution/commit"
	value := api.Integration{SourceRef: ref}
	for _, local := range []bool{false, true} {
		binding := "https://example.invalid/repo.git"
		if local {
			binding = api.LocalRemote("host", strings.Repeat("a", 64))
		}
		session := &remote.Session{Info: api.Project{Remote: binding}}
		data := testkit.MarshalJSON(t, integrationResult(session, value))
		result := testkit.UnmarshalJSON[map[string]any](t, data)
		testassert.Eq[any](t, result["source_ref"], ref, "logical ref changed: %s", data)
		physical, found := result["local_source_ref"]
		testassert.False(t, found != local || local && physical != "refs/kander/evidence/project/integrations/execution/commit", "output: %s", data)
	}
}

func TestDistributedIntegrationPreflight(t *testing.T) {
	dir, _ := integrationGit(t)
	_, session, _, forbidden, _ := remoteLifecycleFixture(t, "preflight-neighbor")
	task := preflightTask(t, session)
	git := func(args ...string) string {
		t.Helper()
		return gitIn(t, dir, append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
	}
	commit := func(content, message string) string {
		t.Helper()
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "file"), []byte(content), 0o600))
		git("add", "file")
		git("commit", "-qm", message)
		return git("rev-parse", "HEAD")
	}
	text := "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\n"
	base := commit(text, "base")
	git("switch", "-qc", "group/topic")
	reviewed := commit(strings.Replace(text, "five", "FIVE", 1), "delivery")
	closeIntegrationReview(t, session.Info.BoardPath, task.TaskID, "en", dir, base, reviewed)
	task, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	git("switch", "-qc", "v2", base)
	upstream := commit(strings.Replace(text, "seven", "SEVEN", 1), "upstream")
	git("switch", "-qc", "candidate", "v2")
	git("merge", "--no-edit", "group/topic")
	candidate := git("rev-parse", "HEAD")

	g := board.DispatchIntegration{CWD: dir, SourceCommit: reviewed, TargetCommit: candidate, TargetRef: "refs/heads/v2"}
	input := board.DispatchInput{ID: "preflight-only", TaskID: task.TaskID, Kind: "check-integration", Evidence: board.DispatchEvidence{WrapUp: &board.DispatchWrapUpBinding{Git: g}}}
	file := filepath.Join(t.TempDir(), "preflight.json")
	run := func(request board.DispatchInput) (int, string, string) {
		t.Helper()
		raw := testkit.MarshalJSON(t, request)
		testassert.NoErr(t, os.WriteFile(file, raw, 0o600))
		return commandtest.Capture(func() int { return RunDispatchRemote([]string{"prepare", file, "--json"}) })
	}
	withGit := func(git board.DispatchIntegration) board.DispatchInput {
		request := input
		request.Evidence.WrapUp = &board.DispatchWrapUpBinding{Git: git}
		return request
	}
	foreignRef := g
	foreignRef.TargetRef = "refs/heads/develop"
	wrongBase := g
	wrongBase.ReviewBase = upstream
	wrongTarget := g
	wrongTarget.ReviewTarget = candidate
	stale := g
	stale.TargetCommit = reviewed
	for _, rejection := range []struct {
		name    string
		request board.DispatchInput
		want    string
	}{
		{"missing Git evidence", withGit(board.DispatchIntegration{}), "wrap_up.git"},
		{"wrong review base", withGit(wrongBase), config.Text("launch.integration_preflight_range")},
		{"wrong review target", withGit(wrongTarget), config.Text("launch.integration_preflight_range")},
		{"another branch", withGit(foreignRef), "target ref"},
		{"candidate misses current tip", withGit(stale), "git merge-base --is-ancestor " + upstream + " " + reviewed},
	} {
		t.Run(rejection.name, func(t *testing.T) {
			code, out, stderr := run(rejection.request)
			testassert.False(t, code != 1 || out != "" || !strings.Contains(stderr, rejection.want), "preflight: %d %q %q, want %q", code, out, stderr, rejection.want)
		})
	}

	git("switch", "-qc", "replayed", "group/topic")
	git("rebase", "v2")
	replayed := g
	replayed.SourceCommit = git("rev-parse", "HEAD")
	replayed.TargetCommit, replayed.RebasedBase = replayed.SourceCommit, upstream
	if code, out, stderr := run(withGit(replayed)); code != 1 || out != "" || stderr == "" {
		t.Fatalf("rebase that changed patch context: %d %q %q", code, out, stderr)
	}

	clientHome := filepath.Join(t.TempDir(), "readonly-client")
	t.Setenv(remote.EnvClientHome, clientHome)
	code, out, stderr := run(input)
	want, err := json.Marshal(map[string]string{"task_id": task.TaskID, "review_base": base, "review_target": reviewed, "source_commit": reviewed, "target_commit": candidate, "target_ref": g.TargetRef})
	testassert.False(t, code != 0 || out != string(want)+"\n" || stderr != "" || err != nil, "preflight: %d %q %q, want %s (%v)", code, out, stderr, want, err)
	testassert.Eq(t, git("rev-parse", "v2"), upstream, "preflight moved v2 to")
	for _, path := range []string{forbidden, clientHome} {
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(path))), "preflight touched %s", path)
	}
	current, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.Revision != task.Revision || current.State != task.State, "preflight changed the card: %+v, %v", current, err)
	if requests, err := session.Project.Requests(t.Context(), task.TaskID); err != nil || len(requests) != 0 {
		t.Fatalf("preflight left proposals: %+v, %v", requests, err)
	}
	if _, err := session.Project.Dispatch(t.Context(), task.TaskID, input.ID); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("preflight left a dispatch: %v", err)
	}

	g.ReviewBase, g.ReviewTarget = base, reviewed
	testassert.ErrContains(t, verifyIntegrationTarget(t.Context(), g, "v2"), "git merge-base --is-ancestor "+candidate+" "+upstream, "wrap-up before publication")
	git("update-ref", g.TargetRef, candidate, upstream)
	testassert.NoErr(t, verifyIntegrationTarget(t.Context(), g, "v2"), "wrap-up after publication")
}

func preflightTask(t *testing.T, session *remote.Session) api.Task {
	t.Helper()
	project := session.Project
	task, err := project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "preflight-target", Title: "Check integration before publication", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: candidate\n- INTEGRATION_TARGET: v2", 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	testassert.NoErr(t, testassert.ErrOf(project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)))
	testassert.NoErr(t, testassert.ErrOf(project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	grant, err := project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: session.PolicyRevision(), ClientID: session.Client.ClientID(), ExecutionID: "preflight-fixture", Owner: "codex"})
	testassert.NoErr(t, err)
	return grant.Task
}

// The local board path remains available for historical machine-path evidence.
// The v2 CLI's service receipt path is exercised by the distributed tests.
func TestWrapUpIntoNonMainlineTargetCompletesFromPrepareToReconcile(t *testing.T) {
	root, task, in, c := launchCoordinatorFixture(t)
	w := in.Evidence.WrapUp
	origin := t.TempDir()
	gitIn(t, origin, "init", "-q", "--bare")
	gitIn(t, w.Git.CWD, "remote", "add", "origin", origin)
	gitIn(t, w.Git.CWD, "push", "-q", "origin", in.Base+":refs/heads/v2")
	gitIn(t, w.Git.CWD, "fetch", "-q", "origin")

	w.Git.TargetRef = "refs/remotes/origin/v2"
	w.Git.DispatchID, w.Git.TaskID = in.ID, task
	w.Git.VerifiedAt = time.Now().UTC()
	w.Artifact = board.ArtifactReference{TaskID: task, Path: "dispatches/" + in.ID + "/integration.json"}
	testassert.ErrContains(t, testassert.ErrOf(board.PrepareDispatch(root, in)), "integration binding", "v2 evidence for a card without a target")

	s, err := board.ReadSnapshot(root, task)
	testassert.NoErr(t, err)
	text := strings.Replace(s.Text, "\n- RESULT:", "\n- INTEGRATION_TARGET: v2\n- RESULT:", 1)
	testassert.NoErr(t, board.UpdateDocument(root, task, board.UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision, ContractDecision: "Fixture targets v2"}))
	d, err := board.PrepareDispatch(root, in)
	testassert.NoErr(t, err)
	observedWrapUp := false
	verify := func(ctx context.Context, facts board.CoordinatorGitFacts) error {
		observedWrapUp = true
		testassert.False(t, facts.IntegrationTarget != "v2" || facts.Integration.TargetRef != w.Git.TargetRef, "unexpected Git facts: %+v", facts)
		return verifyWrapUpGit(ctx, "", facts)
	}
	request := func(d board.Dispatch) board.CoordinatorReconcile {
		t.Helper()
		s, err := board.ReadSnapshot(root, task)
		testassert.NoErr(t, err)
		o := board.CoordinatorObservation{Revision: s.Revision, DispatchID: d.Input.ID, Epoch: d.Authorization.Epoch, Base: d.Input.Base}
		if d.Completed != nil {
			o.DeliveryCommit = d.Completed.DeliveryCommit
		}
		return board.CoordinatorReconcile{GroupID: c.GroupID, ExpectedRevision: c.Revision, Authority: c.Authority, Members: map[string]board.CoordinatorObservation{task: o}}
	}
	c, err = board.ReconcileCoordinator(t.Context(), root, request(d), verify)
	testassert.False(t, err != nil || !observedWrapUp, "reconcile did not verify wrap-up: %v", err)
	s, err = board.ReadSnapshot(root, task)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(board.MoveWithOptions(s.Entry, root, "working", board.MoveOptions{Authorization: d.Authorization})))
	s, err = board.ReadSnapshot(root, task)
	testassert.NoErr(t, err)
	text = strings.ReplaceAll(s.Text, "<FILL_IN>", "测试完成")
	text = strings.Replace(text, "## SUMMARY\n", "## SUMMARY\n\n测试交付和收尾完成。\n", 1)
	testassert.NoErr(t, board.UpdateDocument(root, task, board.UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision, Authorization: d.Authorization}))
	s, err = board.ReadSnapshot(root, task)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(board.MoveWithOptions(s.Entry, root, "done", board.MoveOptions{Authorization: d.Authorization, Result: "completed", DeliveryCommit: in.Base})))
	witness := filepath.Join(root, ".kander", "groups", c.GroupID, "wrap-up-git", d.Input.ID+".json")
	if _, err := os.Stat(witness); err != nil {
		t.Fatal("move done wrote no Git evidence", err)
	}
	d, err = board.ReadDispatch(root, task, d.Input.ID)
	testassert.NoErr(t, err)
	next, err := board.ReconcileCoordinator(t.Context(), root, request(d), verify)
	testassert.False(t, err != nil || next.Members[task].Dispatch.PendingWrapUp, "completed wrap-up still pending: %v", err)
}

func TestFirstDeliveryRefusesTheTargetBranch(t *testing.T) {
	for _, tc := range []struct {
		name, target, branch string
		blocked              bool
	}{
		{"delivery from target", "v2", "v2", true},
		{"same branch without target field", "", "v2", false},
		{"delivery from member branch", "v2", "member", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, task, in, c := launchCoordinatorFixture(t)
			s, err := board.ReadSnapshot(root, task)
			testassert.NoErr(t, err)
			oldBranch := board.MetadataFrom(s.Text, board.FieldTaskBranch)
			text := strings.Replace(s.Text, "- TASK_BRANCH: "+oldBranch+"\n", "- TASK_BRANCH: "+tc.branch+"\n", 1)
			if tc.target != "" {
				text = strings.Replace(text, "\n- RESULT:", "\n- INTEGRATION_TARGET: "+tc.target+"\n- RESULT:", 1)
			}
			testassert.NoErr(t, board.UpdateDocument(root, task, board.UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision, ContractDecision: "Fixture declares its integration target"}))
			s, err = board.ReadSnapshot(root, task)
			testassert.NoErr(t, err)
			req := board.CoordinatorReconcile{
				GroupID: c.GroupID, ExpectedRevision: c.Revision, Authority: c.Authority,
				Members: map[string]board.CoordinatorObservation{task: {Revision: s.Revision, DeliveryCommit: in.Base}},
			}
			verified := false
			next, err := board.ReconcileCoordinator(t.Context(), root, req, func(_ context.Context, facts board.CoordinatorGitFacts) error {
				verified = true
				testassert.False(t, facts.Delivery == nil || facts.Delivery.Branch != tc.branch || facts.IntegrationTarget != tc.target, "unexpected first-delivery Git facts: %+v", facts)
				return nil
			})
			member := next.Members[task]
			if tc.blocked {
				testassert.False(t, member.Blocked == nil || verified || member.DeliveryCommit != "", "first delivery from the target was accepted: %+v, %v", member, err)
				return
			}
			testassert.False(t, err != nil || !verified || member.DeliveryCommit != in.Base, "first delivery was not accepted and verified: %+v, %v", member, err)
		})
	}
}

// Refuse the first occurrence only. The retry must reconstruct a safe
// starting point from the completed writes of the original attempt.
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

func frozenRecovery(t *testing.T, phase string, edit func(*coordinatorRecoveryCall)) (*remote.Session, *retryRecoveryService, board.CoordinatorRecover, remote.LocalAction) {
	t.Helper()
	service := &retryRecoveryService{}
	session := &remote.Session{Home: t.TempDir(), Project: service}
	request := board.CoordinatorRecover{GroupID: "test-group", Member: "test-task"}
	journal, _, err := session.BeginAction("coordinator-recover", request)
	testassert.NoErr(t, err)
	defer journal.Close()
	journal.Value.Phase = phase
	if edit != nil {
		call := coordinatorRecoveryCall{Schema: 1, Key: "original", Input: api.GroupRecover{Request: request}}
		edit(&call)
		journal.Value.Result, err = json.Marshal(call)
		testassert.NoErr(t, err)
	}
	testassert.NoErr(t, journal.Save())
	return session, service, request, journal.Value
}

func TestRemoteGroupRecoveryDamagedReceiptRefusesReplay(t *testing.T) {
	for _, tc := range []struct {
		name, phase string
		edit        func(*coordinatorRecoveryCall)
	}{
		{"missing frozen call", "pending", nil},
		{"missing result", "complete", func(*coordinatorRecoveryCall) {}},
		{"result before completion", "pending", func(c *coordinatorRecoveryCall) { c.Result = &board.CoordinatorCheckpoint{} }},
		{"foreign execution", "pending", func(c *coordinatorRecoveryCall) { c.Input.Lost = &api.RecoveryLease{ExecutionID: "other"} }},
		{"changed member", "failed", func(c *coordinatorRecoveryCall) { c.Input.Request.Member = "other" }},
		{"unexpected phase", "unresolved", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, service, request, before := frozenRecovery(t, tc.phase, tc.edit)
			testassert.Err(t, testassert.ErrOf(recoverRemoteCoordinatorMember(t.Context(), session, request)), "accepted damaged receipt")
			after, found, err := session.PeekAction("coordinator-recover", request)
			testassert.False(t, err != nil || !found || !reflect.DeepEqual(before, after) || len(service.keys) > 0, "replayed or overwrote damaged receipt: phase=%q keys=%v err=%v", after.Phase, service.keys, err)
		})
	}
}

func TestRemoteGroupRecoveryRefusalKeepsOriginalKey(t *testing.T) {
	for _, event := range []clientadoption.Event{clientadoption.Dispatch{}, clientadoption.Outcome{}} {
		t.Run(reflect.TypeOf(event).Name(), func(t *testing.T) {
			session, service, request, before := frozenRecovery(t, "pending", func(*coordinatorRecoveryCall) {})
			refuseAdoptionStep(t, event)
			testassert.Err(t, testassert.ErrOf(recoverRemoteCoordinatorMember(t.Context(), session, request)), "recovery bypassed refusal")
			after, found, err := session.PeekAction("coordinator-recover", request)
			var expected []string
			if _, sent := event.(clientadoption.Outcome); sent {
				expected = []string{"original"}
			}
			testassert.False(t, err != nil || !found || !reflect.DeepEqual(before, after) || !slices.Equal(service.keys, expected), "wrong refusal cut: phase=%q keys=%v err=%v", after.Phase, service.keys, err)
			for range 2 {
				testassert.NoErr(t, testassert.ErrOf(recoverRemoteCoordinatorMember(t.Context(), session, request)))
			}
			testassert.True(t, slices.Equal(service.keys, append(expected, "original")), "retry keys=%v", service.keys)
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

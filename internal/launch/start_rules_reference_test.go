package launch

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// A start base without the project reference of the executing agent is refused before the
// claim; once the reference is committed on the start branch, the same card starts. Claude
// reads AGENTS.md when the base has no CLAUDE.md, so the refusal names AGENTS.md once it lacks
// the reference too.
func TestRemoteStartRefusesABaseWithoutTheProjectReference(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	card := f.todo(t, "start-rules-reference", "- INTEGRATION_TARGET: develop")
	stripped := lifecycleGit(t, f.bare, "commit-tree", "-p", f.commits["develop"], "-m", "drop the project reference",
		treeReplacing(t, f.bare, f.commits["develop"], map[string]string{"CLAUDE.md": "", "AGENTS.md": "# Project rules\n"}))
	lifecycleGit(t, f.bare, "update-ref", "refs/heads/develop", stripped)
	t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
	_, err := StartRemote("claude", "tmux", card.TaskID)
	f.refused(t, card.TaskID, err, "AGENTS.md")
	var failure *command.Failure
	testassert.False(t, !errors.As(err, &failure) || failure.Code != CodeRulesReferenceMissing || !strings.Contains(err.Error(), "develop") || !strings.Contains(err.Error(), "kander init"), "refusal=%v", err)
	lifecycleGit(t, f.bare, "update-ref", "refs/heads/develop", f.commits["develop"])
	f.start(t, card.TaskID, f.commits["develop"])
}

// A start base without CLAUDE.md whose AGENTS.md references the entry starts Claude: Claude
// Code reads AGENTS.md when the project has no CLAUDE.md.
func TestRemoteStartAcceptsAGENTSmdWithoutCLAUDEmd(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	card := f.todo(t, "start-rules-fallback", "- INTEGRATION_TARGET: develop")
	noClaude := lifecycleGit(t, f.bare, "commit-tree", "-p", f.commits["develop"], "-m", "drop CLAUDE.md",
		emptyTreeWithout(t, f.bare, f.commits["develop"], "CLAUDE.md"))
	lifecycleGit(t, f.bare, "update-ref", "refs/heads/develop", noClaude)
	f.start(t, card.TaskID, noClaude)
}

// A start base with neither CLAUDE.md nor AGENTS.md is refused for Claude with the message
// that names both files as missing.
func TestRemoteStartRefusesABaseWithoutEitherRulesFile(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	card := f.todo(t, "start-rules-files-missing", "- INTEGRATION_TARGET: develop")
	bare := lifecycleGit(t, f.bare, "commit-tree", "-p", f.commits["develop"], "-m", "drop both rules files",
		treeReplacing(t, f.bare, f.commits["develop"], map[string]string{"CLAUDE.md": "", "AGENTS.md": ""}))
	lifecycleGit(t, f.bare, "update-ref", "refs/heads/develop", bare)
	t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
	_, err := StartRemote("claude", "tmux", card.TaskID)
	want := config.Text("projectrules.start_reference_files_missing", "CLAUDE.md", "develop", bare, "AGENTS.md")
	f.refused(t, card.TaskID, err, want)
	var failure *command.Failure
	testassert.False(t, !errors.As(err, &failure) || failure.Code != CodeRulesReferenceMissing, "refusal=%v", err)
}

// An AGENTS.override.md shadows AGENTS.md for Codex: a start base whose override lacks the
// reference is refused before the claim, naming the override, although AGENTS.md has it.
func TestRemoteStartRefusesAnOverrideWithoutTheProjectReference(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	card := f.todo(t, "start-rules-override", "- INTEGRATION_TARGET: develop")
	blob := lifecycleGitInput(t, f.bare, "# Local notes\n", "hash-object", "-w", "--stdin")
	listing := lifecycleGit(t, f.bare, "ls-tree", f.commits["develop"])
	tree := lifecycleGitInput(t, f.bare, listing+"\n100644 blob "+blob+"\tAGENTS.override.md\n", "mktree")
	shadowed := lifecycleGit(t, f.bare, "commit-tree", "-p", f.commits["develop"], "-m", "add an override", tree)
	lifecycleGit(t, f.bare, "update-ref", "refs/heads/develop", shadowed)
	t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
	_, err := StartRemote("codex", "tmux", card.TaskID)
	f.refused(t, card.TaskID, err, "AGENTS.override.md")
	var failure *command.Failure
	testassert.False(t, !errors.As(err, &failure) || failure.Code != CodeRulesReferenceMissing, "refusal=%v", err)
}

// Every built-in agent with a project rules file is checked even when a legacy config has
// install_rules: false, while a custom agent skips the check with a notice.
func TestRemoteStartChecksEveryBuiltinAgentAndSkipsCustomAgent(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	// Add an external wrapper agent without rules.project.
	installGlobalAgent(t, "custom-claude", map[string]any{
		"path":    "claude",
		"args":    map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
		"session": map[string]any{"mode": "generated"},
	})
	// Dropping AGENTS.md refuses every built-in agent whose project rules file is AGENTS.md.
	noAgents := lifecycleGit(t, f.bare, "commit-tree", "-p", f.commits["develop"], "-m", "drop AGENTS.md",
		emptyTreeWithout(t, f.bare, f.commits["develop"], "AGENTS.md"))
	lifecycleGit(t, f.bare, "update-ref", "refs/heads/develop", noAgents)
	for _, agent := range config.ExecutionAgents {
		rel, ok := install.ProjectRulesApplicable(agent)
		if !ok || rel != "AGENTS.md" {
			continue
		}
		card := f.todo(t, "start-rules-builtin-"+agent, "- INTEGRATION_TARGET: develop")
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
		_, err := StartRemote(agent, "tmux", card.TaskID)
		f.refused(t, card.TaskID, err, "AGENTS.md")
		var failure *command.Failure
		testassert.False(t, !errors.As(err, &failure) || failure.Code != CodeRulesReferenceMissing, "%s refusal=%v", agent, err)
	}
	// A custom agent has no built-in project rules file and skips the check with a notice.
	noClaude := lifecycleGit(t, f.bare, "commit-tree", "-p", f.commits["develop"], "-m", "drop CLAUDE.md",
		emptyTreeWithout(t, f.bare, f.commits["develop"], "CLAUDE.md"))
	lifecycleGit(t, f.bare, "update-ref", "refs/heads/develop", noClaude)
	customCard := f.todo(t, "start-rules-custom", "- INTEGRATION_TARGET: develop")
	_, _, stderr := commandtest.Capture(func() int {
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, customCard.TaskID))
		testassert.NoErr(t, testassert.ErrOf(StartRemote("custom-claude", "tmux", customCard.TaskID)), "custom agent start failed")
		return 0
	})
	testassert.Contains(t, stderr, config.Text("projectrules.start_check_skipped", "custom-claude", config.Text("projectrules.start_skip_no_rules_file")), "no skip notice")
}

// A CLAUDE.md that is a directory or a submodule exists, as kander init and doctor see it in
// the worktree: Claude does not fall back to the AGENTS.md that references the entry, and the
// start is refused naming CLAUDE.md.
func TestRemoteStartRefusesACLAUDEmdThatIsNotAFile(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	develop := f.commits["develop"]
	blob := lifecycleGitInput(t, f.bare, "# Notes\n", "hash-object", "-w", "--stdin")
	directory := lifecycleGitInput(t, f.bare, "100644 blob "+blob+"\tnotes.md\n", "mktree")
	for _, tt := range []struct {
		name  string
		entry string
	}{
		{"directory", "040000 tree " + directory},
		{"submodule", "160000 commit " + develop},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tree := treeWithEntry(t, f.bare, develop, tt.entry+"\tCLAUDE.md")
			commit := lifecycleGit(t, f.bare, "commit-tree", "-p", develop, "-m", "CLAUDE.md as a "+tt.name, tree)
			lifecycleGit(t, f.bare, "update-ref", "refs/heads/develop", commit)
			card := f.todo(t, "start-rules-claude-"+tt.name, "- INTEGRATION_TARGET: develop")
			t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
			_, err := StartRemote("claude", "tmux", card.TaskID)
			f.refused(t, card.TaskID, err, config.Text("projectrules.start_reference_missing", "CLAUDE.md", "develop", commit))
			var failure *command.Failure
			testassert.False(t, !errors.As(err, &failure) || failure.Code != CodeRulesReferenceMissing, "refusal=%v", err)
		})
	}
}

// treeWithEntry returns the tree of commit with the top-level entry of the same name replaced
// by entry, an ls-tree line.
func treeWithEntry(t *testing.T, repo, commit, entry string) string {
	t.Helper()
	_, name, _ := strings.Cut(entry, "\t")
	listing := lifecycleGit(t, repo, "ls-tree", commit)
	kept := []string{entry}
	for _, line := range strings.Split(listing, "\n") {
		if line != "" && !strings.HasSuffix(line, "\t"+name) {
			kept = append(kept, line)
		}
	}
	return lifecycleGitInput(t, repo, strings.Join(kept, "\n")+"\n", "mktree")
}

// lifecycleGitInput runs Git in dir with input on standard input.
func lifecycleGitInput(t *testing.T, dir, input string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Stdin = strings.NewReader(input)
	data, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "Git %v: %s: %v", args, data, err)
	return strings.TrimSpace(string(data))
}

// emptyTreeWithout returns the tree of commit without the top-level entry name.
func emptyTreeWithout(t *testing.T, repo, commit, name string) string {
	t.Helper()
	listing := lifecycleGit(t, repo, "ls-tree", commit)
	var kept []string
	for _, line := range strings.Split(listing, "\n") {
		if line != "" && !strings.HasSuffix(line, "\t"+name) {
			kept = append(kept, line)
		}
	}
	return lifecycleGitInput(t, repo, strings.Join(kept, "\n")+"\n", "mktree")
}

// treeReplacing returns the tree of commit with each top-level entry of files replaced by a
// blob holding its text, or removed when the text is empty.
func treeReplacing(t *testing.T, repo, commit string, files map[string]string) string {
	t.Helper()
	listing := lifecycleGit(t, repo, "ls-tree", commit)
	var kept []string
	for _, line := range strings.Split(listing, "\n") {
		if line == "" {
			continue
		}
		_, name, _ := strings.Cut(line, "\t")
		if _, replaced := files[name]; !replaced {
			kept = append(kept, line)
		}
	}
	for name, text := range files {
		if text == "" {
			continue
		}
		blob := lifecycleGitInput(t, repo, text, "hash-object", "-w", "--stdin")
		kept = append(kept, "100644 blob "+blob+"\t"+name)
	}
	input := ""
	if len(kept) > 0 {
		input = strings.Join(kept, "\n") + "\n"
	}
	return lifecycleGitInput(t, repo, input, "mktree")
}

func TestStartReferenceMessagesForLocalAndUnboundMainOnly(t *testing.T) {
	for _, mode := range []string{"local", "unbound", "origin"} {
		for _, absent := range []bool{false, true} {
			t.Run(mode+map[bool]string{false: "-reference", true: "-files"}[absent], func(t *testing.T) {
				langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
				f, _ := localLaunchFixture(t)
				config.ApplyLanguageArgument([]string{"--lang", "en"})
				base := f.commits["v2"]
				replacement := "# Project rules\n"
				if absent {
					replacement = ""
				}
				stripped := lifecycleGit(t, f.cwd, "commit-tree", "-p", base, "-m", "drop rules", treeReplacing(t, f.cwd, base, map[string]string{"CLAUDE.md": "", "AGENTS.md": replacement}))
				lifecycleGit(t, f.cwd, "branch", "main", stripped)
				cfg := config.DefaultConfig()
				cfg.Git.BranchMode = config.GitBranchModeMainOnly
				putTestPolicy(t, f.session, cfg)
				if mode == "unbound" {
					name := "unbound-start-rules"
					info, err := f.session.Client.Register(t.Context(), name, "")
					testassert.NoErr(t, err)
					f.cfg.Project.Name = name
					testassert.NoErr(t, testassert.ErrOf(config.Update(func(scope *config.Config) error { scope.Project.Name = name; return nil })))
					f.session = &remote.Session{Client: f.session.Client, Project: f.session.Client.Project(info.ID), Info: info, Home: f.session.Home, ServerURL: f.session.ServerURL}
					blocker := f.todo(t, "binding-blocker", "")
					_, err = f.session.Project.Claim(t.Context(), "", blocker.TaskID, api.ClaimRequest{ClientID: f.session.Client.ClientID(), ExecutionID: "busy-execution", Owner: "codex", BranchMode: config.GitBranchModeMainOnly})
					testassert.NoErr(t, err)
					putTestPolicy(t, f.session, cfg)
					f.session, err = remote.Open(t.Context(), f.cfg, f.cwd)
					testassert.NoErr(t, err)
					lifecycleGit(t, f.cwd, "checkout", "main")
				}
				if mode != "origin" {
					card := f.todo(t, "local-rules-main", "")
					_, err := StartRemote("claude", "tmux", card.TaskID)
					branch := "main"
					if mode == "unbound" {
						branch = "HEAD"
					}
					testassert.False(t, err == nil || !strings.Contains(err.Error(), branch) || strings.Contains(err.Error(), "push"), "%s: %v", mode, err)
					f.refused(t, card.TaskID, err, "kander init")
				} else {
					check := startReferenceCheck{cwd: f.cwd, agent: "claude", local: false}
					err := check.check(t.Context(), stripped, "main")
					testassert.False(t, err == nil || !strings.Contains(err.Error(), "main") || strings.Contains(err.Error(), "push") != (mode == "origin"), "%s: %v", mode, err)
				}
			})
		}
	}
}

// startupDirectoryCases are directories a container cannot start in. Each one
// returns the root whose parent is that directory.
var startupDirectoryCases = []struct {
	name string
	root func(t *testing.T) string
	// reason is the catalog ID of the refusal; empty means the platform's stat
	// error, whose text is not asserted.
	reason string
}{
	{"missing", func(t *testing.T) string {
		return filepath.Join(t.TempDir(), "absent", "kanban")
	}, ""},
	{"deleted", func(t *testing.T) string {
		dir := filepath.Join(t.TempDir(), "project")
		testassert.NoErr(t, os.Mkdir(dir, 0o700))
		testassert.NoErr(t, os.Remove(dir))
		return filepath.Join(dir, "kanban")
	}, ""},
	{"regular file", func(t *testing.T) string {
		file := filepath.Join(t.TempDir(), "project")
		testassert.NoErr(t, os.WriteFile(file, nil, 0o600))
		return filepath.Join(file, "kanban")
	}, "launch.startup_directory_is_not_a_directory"},
	{"line break", func(t *testing.T) string {
		dir := filepath.Join(t.TempDir(), "pro\nject")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Skipf("file system rejects a line break: %v", err)
		}
		return filepath.Join(dir, "kanban")
	}, "launch.agent_command_contains_a_control_character"},
}

func TestLaunchAgentRefusesAnUnusableStartupDirectoryBeforeTheContainer(t *testing.T) {
	resetLang(t)
	root, _, bin := setupBoard(t)
	log := filepath.Join(root, "tmux.log")
	tmux := filepath.Join(bin, "tmux")
	for _, launcher := range []string{"tmux", "tmux-session"} {
		for _, tc := range startupDirectoryCases {
			t.Run(launcher+"/"+tc.name, func(t *testing.T) {
				plan := LaunchPlan{Launcher: launcher, Target: terminal.Target{Program: tmux, Session: "test"}}
				invocation := process.ProcessInvocation{Argv: []string{"agent"}}
				root := tc.root(t)
				outcome, err := launchAgent(plan, root, "task", invocation, nil, nil, nil)
				want := launchError("launch.startup_directory_unusable", strconv.Quote(filepath.Dir(root)), "").Error()
				testassert.ErrContains(t, err, want)
				testassert.False(t, tc.reason != "" && !strings.Contains(err.Error(), launchError(tc.reason).Error()), "err=%v", err)
				testassert.False(t, outcome.Container != "" || outcome.Pane != "", "outcome=%+v", outcome)
				testassert.ErrIs(t, testassert.ErrOf(os.Stat(log)), os.ErrNotExist, "container created")
			})
		}
	}
}

func TestDirectLaunchersSkipTheStartupDirectoryCheck(t *testing.T) {
	resetLang(t)
	oldStart := startProcessFn
	t.Cleanup(func() { startProcessFn = oldStart })
	for _, launcher := range []string{"foreground", "console"} {
		t.Run(launcher, func(t *testing.T) {
			var gotCwd string
			startProcessFn = func(_ []string, _ map[string]string, cwd string, _ bool) (*startedProc, error) {
				gotCwd = cwd
				return nil, errors.New("spawn reached")
			}
			absent := filepath.Join(t.TempDir(), "absent")
			_, err := launchAgent(LaunchPlan{Launcher: launcher}, filepath.Join(absent, "kanban"), "task", process.ProcessInvocation{Argv: []string{"agent"}}, nil, nil, nil)
			testassert.False(t, err == nil || !strings.Contains(err.Error(), "spawn reached") || gotCwd != absent, "err=%v cwd=%q", err, gotCwd)
		})
	}
}

// paneEntryScript is package state because the registry keeps the first
// backend of a name for the whole process.
var paneEntryScript struct {
	directories []string
	facts       []terminal.PaneFacts
	factsErr    error
	polls       int
	blocked     bool
}

// scriptedPane replays one answer per poll and repeats the last.
type scriptedPane struct{ terminal.Backend }

func (scriptedPane) Name() string { return "pane-entry-test" }

// A registered backend stays for the test binary, so ParseWindow reaches it later.
func (scriptedPane) Capabilities() terminal.Capabilities { return terminal.Capabilities{} }

// For the same reason auto resolution reaches it later.
func (scriptedPane) AutoDetect(func(string) string) bool { return false }

func (scriptedPane) PaneDirectory(ctx context.Context, _ terminal.Conn, _ string) (string, error) {
	script := &paneEntryScript
	if script.blocked {
		<-ctx.Done()
		return "", ctx.Err()
	}
	script.polls++
	return script.directories[min(script.polls, len(script.directories))-1], nil
}

func (scriptedPane) PaneFacts(ctx context.Context, _ terminal.Conn, _ string) (terminal.PaneFacts, error) {
	script := &paneEntryScript
	if script.blocked {
		<-ctx.Done()
		return terminal.PaneFacts{}, ctx.Err()
	}
	return script.facts[min(script.polls, len(script.facts))-1], script.factsErr
}

func shortPaneEntryTimeout(t *testing.T, timeout time.Duration) {
	t.Helper()
	old := paneEntryTimeout
	paneEntryTimeout = timeout
	t.Cleanup(func() { paneEntryTimeout = old })
}

func TestWatchPaneEntry(t *testing.T) {
	resetLang(t)
	terminal.Register(scriptedPane{})
	shortPaneEntryTimeout(t, 300*time.Millisecond)
	dir := t.TempDir()
	other := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	shell := terminal.PaneFacts{Command: "sh", Dead: "0"}
	agent := terminal.PaneFacts{Command: "agent", Dead: "0"}
	for _, tc := range []struct {
		name        string
		directories []string
		facts       []terminal.PaneFacts
		factsErr    error
		want        paneEntry
		wantPolls   int
	}{
		{name: "entered", directories: []string{dir}, facts: []terminal.PaneFacts{shell}, want: paneEntered, wantPolls: 1},
		{name: "entered through a symbolic link", directories: []string{link}, facts: []terminal.PaneFacts{shell}, want: paneEntered, wantPolls: 1},
		{name: "shell reaches cd late", directories: []string{"", "/", dir}, facts: []terminal.PaneFacts{shell}, want: paneEntered, wantPolls: 3},
		{name: "agent seen elsewhere", directories: []string{other}, facts: []terminal.PaneFacts{agent}, want: paneEntered, wantPolls: 1},
		{name: "dead pane", directories: []string{""}, facts: []terminal.PaneFacts{shell, {Command: "sh", Dead: "1"}}, want: paneDead, wantPolls: 2},
		{name: "gone pane", directories: []string{""}, facts: []terminal.PaneFacts{shell, {Gone: true}}, want: paneGone, wantPolls: 2},
		{name: "open pane is not entry", directories: []string{other}, facts: []terminal.PaneFacts{shell}, want: paneUnconfirmed},
		{name: "probe errors stay unconfirmed", directories: []string{""}, facts: []terminal.PaneFacts{{}}, factsErr: errors.New("probe failed"), want: paneUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paneEntryScript.directories, paneEntryScript.facts, paneEntryScript.factsErr = tc.directories, tc.facts, tc.factsErr
			paneEntryScript.polls, paneEntryScript.blocked = 0, false
			got, _ := watchPaneEntry(LaunchPlan{Launcher: "pane-entry-test", processName: "agent"}, "%1", dir)
			testassert.False(t, got != tc.want || (tc.wantPolls != 0 && paneEntryScript.polls != tc.wantPolls), "entry=%d polls=%d", got, paneEntryScript.polls)
		})
	}
}

// One deadline covers the probes too: a hung terminal must not spend the probe
// budget of each poll in turn.
func TestWatchPaneEntryStaysWithinOneBudget(t *testing.T) {
	resetLang(t)
	terminal.Register(scriptedPane{})
	shortPaneEntryTimeout(t, 100*time.Millisecond)
	paneEntryScript.blocked = true
	t.Cleanup(func() { paneEntryScript.blocked = false })
	started := time.Now()
	got, _ := watchPaneEntry(LaunchPlan{Launcher: "pane-entry-test"}, "%1", t.TempDir())
	testassert.False(t, got != paneUnconfirmed, "entry=%d", got)
	elapsed := time.Since(started)
	testassert.False(t, elapsed > 2*time.Second, "watch took %s", elapsed)
}

// An unconfirmed pane may hold a running agent: a durable dispatch keeps it and
// stays unknown, and any other launch closes it like a failed start.
func TestUnconfirmedPaneKeepsADurableDelivery(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX terminal fakes")
	resetLang(t)
	root, _, bin := setupBoard(t)
	shortPaneEntryTimeout(t, 200*time.Millisecond)
	t.Setenv("KANBAN_TMUX_PANE_CWD", "/")
	t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", "sh")
	kill := filepath.Join(root, "tmux.log.kill")
	plan := LaunchPlan{Launcher: "tmux", processName: "agent", Target: terminal.Target{Program: filepath.Join(bin, "tmux"), Session: "test"}}
	invocation := process.ProcessInvocation{Argv: []string{"agent"}}
	projectRoot := filepath.Join(t.TempDir(), "kanban")

	_, err := launchAgent(plan, projectRoot, "task", invocation, nil, nil, nil, true)
	testassert.False(t, err == nil || !asLaunchFailure(err).DeliveryUnknown, "durable err=%v", err)
	testassert.ErrIs(t, testassert.ErrOf(os.Stat(kill)), os.ErrNotExist, "durable launch closed the window")

	_, err = launchAgent(plan, projectRoot, "task", invocation, nil, nil, nil)
	testassert.False(t, err == nil || asLaunchFailure(err).DeliveryUnknown, "err=%v", err)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(kill)), "window not closed")
}

func TestDeliveryUnknownOnlyAcceptsSupersededJudge(t *testing.T) {
	skipOnWindows(t)
	for _, tc := range []struct {
		name       string
		judge      func() launchVerdict
		superseded bool
	}{
		{name: "no-judge"},
		{name: "keep", judge: func() launchVerdict { return verdictKeep }},
		{name: "cleanup", judge: func() launchVerdict { return verdictCleanup }},
		{name: "superseded", judge: func() launchVerdict { return verdictSuperseded }, superseded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _, bin := setupBoard(t)
			shortPaneEntryTimeout(t, 200*time.Millisecond)
			t.Setenv("KANBAN_TMUX_PANE_CWD", "/")
			t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", "sh")
			calls := 0
			plan := LaunchPlan{Launcher: "tmux", processName: "agent", Target: terminal.Target{Program: filepath.Join(bin, "tmux"), Session: "test"}}
			if tc.judge != nil {
				plan.judge = func() launchVerdict { calls++; return tc.judge() }
			}
			_, err := launchAgent(plan, filepath.Join(t.TempDir(), "kanban"), "task", process.ProcessInvocation{Argv: []string{"agent"}}, nil, nil, nil, true)
			failure := asLaunchFailure(err)
			testassert.False(t, err == nil || failure.DeliveryUnknown == tc.superseded || (tc.superseded && failure.Verdict != verdictSuperseded), "failure=%+v err=%v", failure, err)
			testassert.False(t, tc.judge != nil && calls != 1, "judge calls=%d, want 1", calls)
			testassert.False(t, containerClosed(root), "delivery unknown closed the window")
		})
	}
}

type triageProvider struct {
	repository issue.Repository
	snapshot   issue.IssueSnapshot
}

func (p *triageProvider) ResolveRepository(context.Context, string, string) (issue.Repository, error) {
	return p.repository, nil
}

func (p *triageProvider) ListIssues(context.Context, issue.Repository, issue.IssueQuery) (issue.IssuePage, error) {
	return issue.IssuePage{}, nil
}

func (p *triageProvider) GetIssue(context.Context, issue.Repository, int, bool) (issue.IssueSnapshot, error) {
	return p.snapshot, nil
}

func triageRepository() issue.Repository {
	return issue.Repository{
		Host: "github.com", Owner: "dualface", Name: "kander",
		URL: "https://github.com/dualface/kander", Remote: "origin",
	}
}

// triageRequest prepares the real evidence layout the command layer writes and
// returns the request StartTriage consumes.
func triageRequest(t *testing.T, root string) issue.TriageLaunch {
	t.Helper()
	repository := triageRepository()
	at := func(hour int) time.Time { return time.Date(2026, 9, 11, hour, 0, 0, 0, time.UTC) }
	snapshot := issue.IssueSnapshot{
		Repository: repository,
		Number:     42,
		Title:      "Crash when importing an issue",
		Body:       "Steps to reproduce:\n\n1. run the import\n",
		State:      "open",
		Author:     "alice",
		Labels:     []string{"type/bug"},
		CreatedAt:  at(1),
		UpdatedAt:  at(2),
		FetchedAt:  at(3),
	}
	snapshot.CommentsLoaded = true
	snapshot.Comments = []issue.IssueComment{{Author: "carol", Body: "Confirmed on Linux.", CreatedAt: at(2)}}
	evidence, err := issue.PrepareTriage(context.Background(), &triageProvider{repository: repository, snapshot: snapshot}, root, repository, 42)
	testassert.NoErr(t, err)
	return issue.TriageLaunch{
		Root:         root,
		Repository:   repository,
		Number:       42,
		JSONPath:     evidence.JSONPath,
		MarkdownPath: evidence.MarkdownPath,
	}
}

func TestStartTriageLaunchesBackgroundSessionWithoutBoardWrites(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	request := triageRequest(t, root)
	request.Agent, request.Launcher = "claude", "tmux"

	oldCreate := createTaskFile
	var body, prefix, taskFile string
	createTaskFile = func(text, name string, trailer process.TaskFileTrailer) (string, error) {
		body, prefix = text, name
		path, err := oldCreate(text, name, trailer)
		taskFile = path
		return path, err
	}
	t.Cleanup(func() { createTaskFile = oldCreate })

	result, err := StartTriage(request)
	testassert.NoErr(t, err)
	testassert.False(t, result.Agent != "claude" || result.Launcher != "tmux", "result=%+v", result)
	testassert.False(t, result.Address == "" || !strings.Contains(result.Address, ":"), "address=%q", result.Address)
	testassert.NotEq(t, taskFile, "", "task file was not created")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(taskFile)), "task file handed to the agent must stay")
	testassert.True(t, strings.HasPrefix(prefix, "kander-issue-dualface-kander-42-triage-"), "prefix=%s", prefix)
	testassert.False(t, !strings.Contains(body, process.AgentPath(request.JSONPath)) || !strings.Contains(body, process.AgentPath(request.MarkdownPath)), "prompt is missing the evidence paths:\n%s", body)
	testassert.Contains(t, body, "KANDER-ISSUE-RULES.md", "prompt is missing the issue rules path")
	testassert.Contains(t, body, "kander issue import 42", "prompt is missing the import instruction")
	for _, secret := range []string{"Steps to reproduce", "Crash when importing an issue", "Confirmed on Linux", "alice", "carol"} {
		testassert.NotContains(t, body, secret, "prompt inlined remote text")
	}

	args := mustRead(t, filepath.Join(root, "tmux.log"))
	testassert.False(t, !strings.Contains(args, "new-window") || !strings.Contains(args, "issue-dualface-kander-42"), "tmux=%s", args)
	testassert.True(t, strings.Contains(lastCommand(t, root), "claude"), "command=%s", lastCommand(t, root))
	assertTaskLanguage(t, lastCommand(t, root), taskFile, configuredAgentLanguage(t))

	for _, state := range board.States {
		entries, err := os.ReadDir(filepath.Join(root, state))
		testassert.NoErr(t, err)
		testassert.Eq(t, len(entries), 0, "takeover wrote board state %s: %v", state, entries)
	}
}

func TestStartTriageFailureClosesTheContainerAndTaskFile(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	request := triageRequest(t, root)
	request.Agent, request.Launcher = "claude", "tmux"

	oldCreate := createTaskFile
	var taskFile string
	createTaskFile = func(text, name string, trailer process.TaskFileTrailer) (string, error) {
		path, err := oldCreate(text, name, trailer)
		taskFile = path
		return path, err
	}
	t.Cleanup(func() { createTaskFile = oldCreate })
	t.Setenv("KANBAN_TMUX_RESPAWN_FAIL", "1")
	testassert.Err(t, testassert.ErrOf(StartTriage(request)), "expected the launch to fail")
	kill, err := os.ReadFile(filepath.Join(root, "tmux.log.kill"))
	testassert.False(t, err != nil || !strings.Contains(string(kill), "kill-window"), "created window was not closed: %q %v", kill, err)
	testassert.NotEq(t, taskFile, "", "task file was not created")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(taskFile))), "failed launch left task file %s", taskFile)
}

func TestStartTriageRequiresEvidence(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	request := triageRequest(t, root)
	request.MarkdownPath = filepath.Join(filepath.Dir(request.JSONPath), "missing.md")
	testassert.ErrContains(t, testassert.ErrOf(StartTriage(request)), "证据")
	testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, "tmux.log"))), "missing evidence must not create a container")
}

func TestTriageWindowNameIsBounded(t *testing.T) {
	repository := triageRepository()
	testassert.Eq(t, triageWindowName(repository, 42), "issue-dualface-kander-42", "name")
	long := repository
	long.Owner = strings.Repeat("a", 80)
	long.Name = strings.Repeat("b", 80)
	name := triageWindowName(long, 1234567)
	testassert.False(t, len([]rune(name)) > 50, "name too long (%d runes): %s", len([]rune(name)), name)
	testassert.False(t, !strings.HasPrefix(name, "issue-") || !strings.HasSuffix(name, "-1234567"), "name lost its identity: %s", name)
}

func TestTriagePromptResolvesTheIssueRulesPathFromScope(t *testing.T) {
	setupBoard(t)
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	t.Setenv(config.EnvLangCLI, "")
	project := filepath.Join(t.TempDir(), "project")
	paths := config.InstallPaths{
		BinDir:   filepath.Join(t.TempDir(), "bin"),
		RulesDir: filepath.Join(t.TempDir(), "rules"),
	}
	request := issue.TriageLaunch{
		Root:         project,
		Repository:   triageRepository(),
		Number:       42,
		JSONPath:     filepath.Join(project, "cache", "issue.json"),
		MarkdownPath: filepath.Join(project, "cache", "issue.md"),
	}
	for _, lang := range []string{"cn", "en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			t.Setenv(config.EnvLang, lang)
			body, err := triageAgentPrompt(request, paths)
			testassert.NoErr(t, err)
			want := process.AgentPath(filepath.Join(paths.RulesDir, "KANDER-ISSUE-RULES.md"))
			testassert.Contains(t, body, want, "prompt is missing the scope-resolved issue rules path")
		})
	}
}

func TestTriagePromptImportsOnlyWithoutABoundCard(t *testing.T) {
	setupBoard(t)
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	t.Setenv(config.EnvLangCLI, "")
	paths := config.InstallPaths{
		BinDir:   filepath.Join(t.TempDir(), "bin"),
		RulesDir: filepath.Join(t.TempDir(), "rules"),
	}
	unbound := issue.TriageLaunch{
		Root:         t.TempDir(),
		Repository:   triageRepository(),
		Number:       42,
		JSONPath:     filepath.Join(t.TempDir(), "issue.json"),
		MarkdownPath: filepath.Join(t.TempDir(), "issue.md"),
	}
	bound := unbound
	bound.CardID = "20260911-bound-issue-task"
	for _, lang := range []string{"cn", "en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			t.Setenv(config.EnvLang, lang)
			body, err := triageAgentPrompt(unbound, paths)
			testassert.NoErr(t, err)
			testassert.Contains(t, body, "issue import 42", "unbound prompt is missing the import instruction")
			body, err = triageAgentPrompt(bound, paths)
			testassert.NoErr(t, err)
			testassert.NotContains(t, body, "issue import", "bound prompt still tells the agent to import")
			testassert.False(t, !strings.Contains(body, bound.CardID) || !strings.Contains(body, process.AgentPath(bound.JSONPath)), "bound prompt is missing the card or the evidence path:\n%s", body)
		})
	}
}

func TestPreviewTriageResolvesConfiguredDefaults(t *testing.T) {
	setupBoard(t)
	loadEffective = func() (*config.Config, error) { return envConfig("grok", "tmux", nil), nil }
	preview, err := PreviewTriage("", "")
	testassert.NoErr(t, err)
	testassert.False(t, preview.Agent != "grok" || preview.Launcher != "tmux", "preview=%+v", preview)
	preview, err = PreviewTriage("claude", "herdr")
	testassert.NoErr(t, err)
	testassert.False(t, preview.Agent != "claude" || preview.Launcher != "herdr", "override ignored: %+v", preview)
	testassert.Err(t, testassert.ErrOf(PreviewTriage("nope!", "")), "unknown agent must fail")
	testassert.Err(t, testassert.ErrOf(PreviewTriage("claude", "nope")), "unknown launcher must fail")
}

func TestResultSessionPromptAndLaunchCleanup(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fixture is POSIX")
	for _, fail := range []bool{false, true} {
		t.Run(itoaBool(fail), func(t *testing.T) {
			root, _, _ := setupBoard(t)
			request := triageRequest(t, root)
			data := []byte(testkit.ReadFile(t, request.JSONPath))
			record, err := issue.UnmarshalImportSnapshot(data)
			testassert.NoErr(t, err)
			id := "20260914-result-task"
			dir := filepath.Join(root, "done", id)
			testassert.NoErr(t, os.MkdirAll(filepath.Join(dir, "source"), 0700))
			testassert.NoErr(t, os.WriteFile(filepath.Join(dir, issue.SourceFileName), data, 0600))
			spec := "# Completed\n\n- SIZE: small\n- LANGUAGE: ja\n\n## SUMMARY\n\nResolved.\n"
			testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "spec.md"), []byte(spec), 0600))
			request.CardID = id
			request.ResultSync = true
			request.Agent = "claude"
			request.Launcher = "tmux"
			old := createTaskFile
			var taskFile, body string
			createTaskFile = func(text, prefix string, trailer process.TaskFileTrailer) (string, error) {
				body = text
				p, e := old(text, prefix, trailer)
				taskFile = p
				return p, e
			}
			t.Cleanup(func() {
				createTaskFile = old
				if taskFile != "" {
					_ = os.Remove(taskFile)
				}
			})
			if fail {
				t.Setenv("KANBAN_TMUX_RESPAWN_FAIL", "1")
			}
			_, err = StartTriage(request)
			testassert.False(t, fail && err == nil || !fail && err != nil, "launch err=%v", err)
			for _, want := range []string{"Reconcile the completed result", "NEVER authorizes closing", "--action apply", "KANDER-ISSUE-RULES.md", `"ja"`} {
				testassert.Contains(t, body, want, "missing")
			}
			testassert.False(t, strings.Contains(body, "issue import") || strings.Contains(body, record.Issue.Title), "intake or remote text leaked into result prompt")
			if fail {
				testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(taskFile))), "failed start retained task file")
			} else {
				assertTaskLanguage(t, lastCommand(t, root), taskFile, "ja")
			}
			after, _ := os.ReadFile(filepath.Join(dir, "spec.md"))
			testassert.Eq(t, string(after), spec, "completed card changed")
		})
	}
}
func itoaBool(value bool) string {
	if value {
		return "failure"
	}
	return "success"
}

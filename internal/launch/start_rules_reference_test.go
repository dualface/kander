package launch

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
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
	if !errors.As(err, &failure) || failure.Code != CodeRulesReferenceMissing || !strings.Contains(err.Error(), "develop") || !strings.Contains(err.Error(), "kander init") {
		t.Fatalf("refusal=%v", err)
	}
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
	if !errors.As(err, &failure) || failure.Code != CodeRulesReferenceMissing {
		t.Fatalf("refusal=%v", err)
	}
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
	if !errors.As(err, &failure) || failure.Code != CodeRulesReferenceMissing {
		t.Fatalf("refusal=%v", err)
	}
}

// Every built-in agent with a project rules file is checked even when a legacy config has
// install_rules: false, while a custom agent skips the check with a notice.
func TestRemoteStartChecksEveryBuiltinAgentAndSkipsCustomAgent(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	// Add a custom wrapper agent to the test fixture's effective configuration.
	if f.cfg.Agents == nil {
		f.cfg.Agents = map[string]config.AgentDefinition{}
	}
	f.cfg.Agents["custom-claude"] = config.AgentDefinition{Path: "claude", Dialect: "claude"}
	if _, err := config.Update(func(cfg *config.Config) error {
		if cfg.Agents == nil {
			cfg.Agents = map[string]config.AgentDefinition{}
		}
		cfg.Agents["custom-claude"] = config.AgentDefinition{Path: "claude", Dialect: "claude"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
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
		if !errors.As(err, &failure) || failure.Code != CodeRulesReferenceMissing {
			t.Fatalf("%s refusal=%v", agent, err)
		}
	}
	// A custom agent has no built-in project rules file and skips the check with a notice.
	noClaude := lifecycleGit(t, f.bare, "commit-tree", "-p", f.commits["develop"], "-m", "drop CLAUDE.md",
		emptyTreeWithout(t, f.bare, f.commits["develop"], "CLAUDE.md"))
	lifecycleGit(t, f.bare, "update-ref", "refs/heads/develop", noClaude)
	customCard := f.todo(t, "start-rules-custom", "- INTEGRATION_TARGET: develop")
	_, _, stderr := commandtest.Capture(func() int {
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, customCard.TaskID))
		if _, err := StartRemote("custom-claude", "tmux", customCard.TaskID); err != nil {
			t.Fatalf("custom agent start failed: %v", err)
		}
		return 0
	})
	if !strings.Contains(stderr, config.Text("projectrules.start_check_skipped", "custom-claude", config.Text("projectrules.start_skip_no_rules_file"))) {
		t.Fatalf("no skip notice: %q", stderr)
	}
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
			if !errors.As(err, &failure) || failure.Code != CodeRulesReferenceMissing {
				t.Fatalf("refusal=%v", err)
			}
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
	if err != nil {
		t.Fatalf("Git %v: %s: %v", args, data, err)
	}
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
					if err != nil {
						t.Fatal(err)
					}
					f.cfg.Project.Name = name
					if _, err := config.Update(func(scope *config.Config) error { scope.Project.Name = name; return nil }); err != nil {
						t.Fatal(err)
					}
					f.session = &remote.Session{Client: f.session.Client, Project: f.session.Client.Project(info.ID), Info: info, Home: f.session.Home, ServerURL: f.session.ServerURL}
					blocker := f.todo(t, "binding-blocker", "")
					_, err = f.session.Project.Claim(t.Context(), "", blocker.TaskID, api.ClaimRequest{ClientID: f.session.Client.ClientID(), ExecutionID: "busy-execution", Owner: "codex", BranchMode: config.GitBranchModeMainOnly})
					if err != nil {
						t.Fatal(err)
					}
					putTestPolicy(t, f.session, cfg)
					f.session, err = remote.Open(t.Context(), f.cfg, f.cwd)
					if err != nil {
						t.Fatal(err)
					}
					lifecycleGit(t, f.cwd, "checkout", "main")
				}
				if mode != "origin" {
					card := f.todo(t, "local-rules-main", "")
					_, err := StartRemote("claude", "tmux", card.TaskID)
					branch := "main"
					if mode == "unbound" {
						branch = "HEAD"
					}
					if err == nil || !strings.Contains(err.Error(), branch) || strings.Contains(err.Error(), "push") {
						t.Fatalf("%s: %v", mode, err)
					}
					f.refused(t, card.TaskID, err, "kander init")
				} else {
					check := startReferenceCheck{cwd: f.cwd, agent: "claude", local: false}
					err := check.check(t.Context(), stripped, "main")
					if err == nil || !strings.Contains(err.Error(), "main") || strings.Contains(err.Error(), "push") != (mode == "origin") {
						t.Fatalf("%s: %v", mode, err)
					}
				}
			})
		}
	}
}

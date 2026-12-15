package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/spf13/cobra"
)

// initRulesRepository is a Git checkout with an origin and one commit, in a temporary home.
func initRulesRepository(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "app")), testkit.WithInitialCommit())
	testkit.RunGit(t, repo, "remote", "add", "origin", "https://example.invalid/app.git")
	return repo
}

func writeFile(t *testing.T, path, text string) { t.Helper(); testkit.WriteFile(t, path, text) }
func readFile(t *testing.T, path string) string { t.Helper(); return testkit.ReadFile(t, path) }
func gitHead(t *testing.T, repo string) string  { t.Helper(); return testkit.RunGit(t, repo, "rev-parse", "HEAD") }

func TestInitWritesTheProjectReferences(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, func(cfg *config.Config) { cfg.Server.URL, cfg.Project.Name = "", "" })
	repo := initRulesRepository(t)
	t.Chdir(repo)
	writeFile(t, filepath.Join(repo, "CLAUDE.md"), "# Mine\n")
	head := gitHead(t, repo)

	code, out, errOut := runCommand(NewInitCommand, "--server", url, "--project", "golf")
	testassert.Eq(t, code, 0, "code=%d out=%q err=%q", code, out, errOut)
	for _, file := range []string{"CLAUDE.md", "AGENTS.md"} {
		testassert.Contains(t, out, config.Text("projectrules.init_written", filepath.Join(repo, file)))
	}
	testassert.Contains(t, errOut, config.Text("projectrules.init_commit_hint"), "no commit hint")
	testassert.Eq(t, readFile(t, filepath.Join(repo, "CLAUDE.md")), "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n", "CLAUDE.md")
	got := readFile(t, filepath.Join(repo, "AGENTS.md"))
	testassert.False(t, !strings.Contains(got, "`~/.agents/kander/KANDER-AGENTS.md`") || !strings.Contains(got, "does not exist, skip this section"), "AGENTS.md=%q", got)
	testassert.
		// init never commits.
		Eq(t, gitHead(t, repo), head, "init committed")

	code, out, errOut = runCommand(NewInitCommand)
	testassert.False(t, code != 0 || strings.Contains(errOut, config.Text("projectrules.init_commit_hint")) || !strings.Contains(out, config.Text("projectrules.init_present", filepath.Join(repo, "AGENTS.md"))), "second init: code=%d out=%q err=%q", code, out, errOut)
}

func TestInitReportsTheProjectReferencesWithJSON(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, nil)
	repo := initRulesRepository(t)
	t.Chdir(repo)
	code, out, errOut := runCommand(NewInitCommand, "--json")
	testassert.Eq(t, code, 0, "code=%d out=%q err=%q", code, out, errOut)
	var result struct {
		RulesFiles []string `json:"rules_files"`
		Notices    []struct {
			Code string `json:"code"`
		} `json:"notices"`
	}
	err := json.Unmarshal([]byte(out), &result)
	testassert.False(t, err != nil, "%v: %q", err, out)
	testassert.
		// Without CLAUDE.md, Claude reads AGENTS.md, so AGENTS.md is the only file written.
		False(t, len(result.RulesFiles) != 1 || filepath.Base(result.RulesFiles[0]) != "AGENTS.md", "rules_files=%v out=%s", result.RulesFiles, out)
	found := false
	for _, notice := range result.Notices {
		found = found || notice.Code == noticeRulesCommit
	}
	testassert.True(t, found, "notices=%+v", result.Notices)
}

func TestInitOutsideGitWritesOnlyTheBinding(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, func(cfg *config.Config) { cfg.Server.URL, cfg.Project.Name = "", "" })
	dir, err := os.Getwd()
	testassert.NoErr(t, err)
	code, out, errOut := runCommand(NewInitCommand, "--server", url, "--project", "golf")
	testassert.False(t, code != 0 || !strings.Contains(errOut, config.Text("projectrules.init_not_git", dir)), "code=%d out=%q err=%q", code, out, errOut)
	for _, file := range []string{"CLAUDE.md", "AGENTS.md"} {
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(filepath.Join(dir, file)))), "%s written outside Git", file)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(dir, config.OverlayFilename))), "binding not written")
}

func TestInitRefusesARulesFileOutsideTheWorktree(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, nil)
	repo := initRulesRepository(t)
	t.Chdir(repo)
	outside := filepath.Join(t.TempDir(), "dotfiles.md")
	writeFile(t, outside, "# dotfiles\n")
	if err := os.Symlink(outside, filepath.Join(repo, "AGENTS.md")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	code, out, errOut := runCommand(NewInitCommand)
	testassert.False(t, code != 0 || !strings.Contains(errOut, filepath.Join(repo, "AGENTS.md")), "code=%d out=%q err=%q", code, out, errOut)
	testassert.Eq(t, readFile(t, outside), "# dotfiles\n", "file outside the worktree changed")
	testassert.
		// Without CLAUDE.md, Claude reads AGENTS.md: CLAUDE.md is not created, and init says that
		// Claude is left without the Kander rules while AGENTS.md has no reference.
		True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(filepath.Join(repo, "CLAUDE.md")))), "CLAUDE.md created")
	testassert.Contains(t, errOut, config.Text("projectrules.init_fallback_unloaded", filepath.Join(repo, "CLAUDE.md"), filepath.Join(repo, "AGENTS.md")), "no fallback remark")
	loaded := config.Text("projectrules.init_fallback", filepath.Join(repo, "CLAUDE.md"), filepath.Join(repo, "AGENTS.md"))
	testassert.False(t, strings.Contains(out, loaded), "init says Claude loads the rules through an AGENTS.md without them: %q", out)
}

// A repository without CLAUDE.md gets AGENTS.md only: init says Claude reads AGENTS.md, and a
// second init lists AGENTS.md once.
func TestInitLetsClaudeReadAGENTSmdWithoutCLAUDEmd(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, nil)
	repo := initRulesRepository(t)
	t.Chdir(repo)
	claude, agents := filepath.Join(repo, "CLAUDE.md"), filepath.Join(repo, "AGENTS.md")
	fallback := config.Text("projectrules.init_fallback", claude, agents)
	code, out, errOut := runCommand(NewInitCommand)
	testassert.False(t, code != 0 || !strings.Contains(out, config.Text("projectrules.init_written", agents)) || !strings.Contains(out, fallback), "code=%d out=%q err=%q", code, out, errOut)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(claude))), "CLAUDE.md created")
	code, out, errOut = runCommand(NewInitCommand)
	present := config.Text("projectrules.init_present", agents)
	testassert.False(t, code != 0 || strings.Count(out, present) != 1 || !strings.Contains(out, fallback), "second init: code=%d out=%q err=%q", code, out, errOut)
}

func TestInitLoadsTheRulesOnceWhenCLAUDEMDImportsAGENTSMD(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, nil)
	repo := initRulesRepository(t)
	t.Chdir(repo)
	claude, agents := filepath.Join(repo, "CLAUDE.md"), filepath.Join(repo, "AGENTS.md")
	prose := "Read ~/.agents/kander/KANDER-AGENTS.md first.\n"
	writeFile(t, claude, "@AGENTS.md\n@~/.agents/kander/KANDER-AGENTS.md\n"+prose)
	duplicate := config.Text("projectrules.init_duplicate_left", claude, agents)

	code, out, errOut := runCommand(NewInitCommand)
	testassert.Eq(t, code, 0, "code=%d out=%q err=%q", code, out, errOut)
	for _, file := range []string{claude, agents} {
		testassert.Contains(t, out, config.Text("projectrules.init_written", file))
	}
	testassert.Contains(t, errOut, duplicate, "no duplicate remark")
	testassert.Eq(t, readFile(t, claude), "@AGENTS.md\n"+prose, "CLAUDE.md")

	code, out, errOut = runCommand(NewInitCommand)
	testassert.False(t, code != 0 || !strings.Contains(out, config.Text("projectrules.init_via", claude, agents)) || strings.Contains(out, config.Text("projectrules.init_present", claude)) || !strings.Contains(out, config.Text("projectrules.init_present", agents)) || strings.Contains(errOut, config.Text("projectrules.init_commit_hint")) || !strings.Contains(errOut, duplicate), "second init: code=%d out=%q err=%q", code, out, errOut)

	code, out, errOut = runCommand(NewInitCommand, "--json")
	var result struct {
		RulesFiles []string `json:"rules_files"`
	}
	testassert.False(t, code != 0 || json.Unmarshal([]byte(out), &result) != nil || len(result.RulesFiles) != 0, "json init: code=%d out=%q err=%q", code, out, errOut)
}

func TestInitKeepsTheCLAUDEMDReferenceWhenAGENTSMDHasNoActiveOne(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, nil)
	repo := initRulesRepository(t)
	t.Chdir(repo)
	claude, agents := filepath.Join(repo, "CLAUDE.md"), filepath.Join(repo, "AGENTS.md")
	writeFile(t, agents, "<!-- ~/.agents/kander/KANDER-AGENTS.md -->\n")
	writeFile(t, claude, "@AGENTS.md\n")

	code, out, errOut := runCommand(NewInitCommand)
	testassert.False(t, code != 0 || !strings.Contains(out, config.Text("projectrules.init_written", claude)) || !strings.Contains(errOut, config.Text("projectrules.init_import_inactive", claude, agents)), "code=%d out=%q err=%q", code, out, errOut)
	testassert.Eq(t, readFile(t, claude), "@AGENTS.md\n\n@~/.agents/kander/KANDER-AGENTS.md\n", "CLAUDE.md")
}

// initNotice is one entry of the notices of a kander init --json result.
type initNotice struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// runInitJSON runs kander init --json and returns its notices. The tests compare the notice
// codes with the literal values of the released contract, not with the constants of the code.
func runInitJSON(t *testing.T) []initNotice {
	t.Helper()
	code, out, errOut := runCommand(NewInitCommand, "--json")
	var result struct {
		Notices []initNotice `json:"notices"`
	}
	testassert.False(t, code != 0 || json.Unmarshal([]byte(out), &result) != nil, "json init: code=%d out=%q err=%q", code, out, errOut)
	return result.Notices
}

// requireNotice fails unless notices hold an entry with code and message.
func requireNotice(t *testing.T, notices []initNotice, code, message string) {
	t.Helper()
	for _, notice := range notices {
		if notice.Code == code && notice.Message == message {
			return
		}
	}
	t.Fatalf("no notice %s %q in %+v", code, message, notices)
}

// A failed write keeps project_rules_not_written, and the warning that Claude reads an
// AGENTS.md without a reference has its own code.
func TestInitJSONTellsAFailedWriteFromTheFallbackWarning(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, nil)
	repo := initRulesRepository(t)
	t.Chdir(repo)
	outside := filepath.Join(t.TempDir(), "dotfiles.md")
	writeFile(t, outside, "# dotfiles\n")
	if err := os.Symlink(outside, filepath.Join(repo, "AGENTS.md")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	claude, agents := filepath.Join(repo, "CLAUDE.md"), filepath.Join(repo, "AGENTS.md")
	notices := runInitJSON(t)
	requireNotice(t, notices, "project_rules_fallback_unloaded", config.Text("projectrules.init_fallback_unloaded", claude, agents))
	// The write error text depends on the platform; the message is init_failed with it.
	failure := strings.TrimSuffix(config.Text("projectrules.init_failed", agents, ""), " ")
	failed := 0
	for _, notice := range notices {
		if notice.Code == "project_rules_not_written" {
			failed++
			testassert.True(t, strings.HasPrefix(notice.Message, failure), "project_rules_not_written is not the write failure: %+v", notice)
		}
	}
	testassert.Eq(t, failed, 1, "want one write failure notice: %+v", notices)
}

func TestInitJSONReportsTheDuplicateWarningWithItsOwnCode(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, nil)
	repo := initRulesRepository(t)
	t.Chdir(repo)
	claude, agents := filepath.Join(repo, "CLAUDE.md"), filepath.Join(repo, "AGENTS.md")
	writeFile(t, claude, "@AGENTS.md\n@~/.agents/kander/KANDER-AGENTS.md\nRead ~/.agents/kander/KANDER-AGENTS.md first.\n")
	notices := runInitJSON(t)
	requireNotice(t, notices, "project_rules_duplicate_left", config.Text("projectrules.init_duplicate_left", claude, agents))
	for _, notice := range notices {
		testassert.NotEq(t, notice.Code, "project_rules_not_written", "warning reported as a failed write: %+v", notices)
	}
}

func TestInitJSONReportsTheInactiveReferenceWarningsWithTheirOwnCodes(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, nil)
	repo := initRulesRepository(t)
	t.Chdir(repo)
	claude, agents := filepath.Join(repo, "CLAUDE.md"), filepath.Join(repo, "AGENTS.md")
	writeFile(t, agents, "<!-- ~/.agents/kander/KANDER-AGENTS.md -->\n")
	writeFile(t, claude, "@AGENTS.md\n")
	notices := runInitJSON(t)
	requireNotice(t, notices, "project_rules_import_inactive", config.Text("projectrules.init_import_inactive", claude, agents))
	requireNotice(t, notices, "project_rules_reference_inactive", config.Text("menu.rules_reference_inactive", install.AgentLabelList([]string{"codex"}), agents))
	for _, notice := range notices {
		testassert.NotEq(t, notice.Code, "project_rules_not_written", "warning reported as a failed write: %+v", notices)
	}
}

// interactiveTerminalForTest makes this process a terminal without the execution variables of an
// agent session, which the session that runs the tests may have set.
func interactiveTerminalForTest(t *testing.T, terminal bool) {
	t.Helper()
	for _, name := range executionVariables {
		t.Setenv(name, "")
		testassert.NoErr(t, os.Unsetenv(name))
	}
	t.Cleanup(UseInteractiveTerminalForTest(func() bool { return terminal }))
}

func TestRecordInteractiveEnvConditions(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	interactiveTerminalForTest(t, false)
	if recorded, err := RecordInteractiveEnv(home, InteractiveEnvDoctor); recorded || err != nil {
		t.Fatalf("without a terminal: recorded=%v err=%v", recorded, err)
	}
	testassert.ErrIs(t, testassert.ErrOf(os.Stat(InteractiveEnvPath(home))), os.ErrNotExist, "a snapshot without a terminal")
	interactiveTerminalForTest(t, true)
	for _, name := range executionVariables {
		t.Run(name, func(t *testing.T) {
			// Set counts, also when empty.
			t.Setenv(name, "")
			recorded, err := RecordInteractiveEnv(home, InteractiveEnvTUI)
			testassert.False(t, recorded || err != nil, "with %s: recorded=%v err=%v", name, recorded, err)
		})
	}
	if recorded, err := RecordInteractiveEnv(home, InteractiveEnvInstall); !recorded || err != nil {
		t.Fatalf("in a terminal: recorded=%v err=%v", recorded, err)
	}
	snapshot, ok, err := ReadInteractiveEnv(home)
	testassert.False(t, !ok || err != nil || snapshot.Command != InteractiveEnvInstall || snapshot.RecordedAt.IsZero(), "snapshot %+v ok=%v err=%v", snapshot, ok, err)
}

// The snapshot drops the variables of the exclusion table through the one filter of the worker
// and keeps PATH exactly as the terminal has it.
func TestInteractiveEnvFiltersAndKeepsPath(t *testing.T) {
	home := t.TempDir()
	interactiveTerminalForTest(t, true)
	sep := string(os.PathListSeparator)
	path := strings.Join([]string{"relative", "", filepath.Join(home, "venv", "bin"), filepath.Join(home, "venv", "bin")}, sep)
	t.Setenv("PATH", path)
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")
	t.Setenv("DISPLAY", ":1")
	t.Setenv("INTERACTIVE_SNAPSHOT_PROBE", "kept")
	testassert.NoErr(t, testassert.ErrOf(RecordInteractiveEnv(home, InteractiveEnvDoctor)))
	snapshot, ok, err := ReadInteractiveEnv(home)
	testassert.False(t, !ok || err != nil, "ok=%v err=%v", ok, err)
	testassert.False(t, !slices.Contains(snapshot.Env, "PATH="+path) || !slices.Contains(snapshot.Env, "INTERACTIVE_SNAPSHOT_PROBE=kept"), "snapshot env %v", snapshot.Env)
	for _, entry := range snapshot.Env {
		name, _, _ := strings.Cut(entry, "=")
		testassert.False(t, process.ExcludedVariable(name, runtime.GOOS == "windows"), "an excluded variable in the snapshot: %s", name)
	}
	want := process.FilterResolvedEnvironment(os.Environ(), runtime.GOOS == "windows")
	testassert.True(t, slices.Equal(snapshot.Env, want), "the snapshot is not the filtered environment")
}

func TestInteractiveEnvFileIsPrivate(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX modes; the Windows DACL has its own test")
	home := t.TempDir()
	interactiveTerminalForTest(t, true)
	testassert.NoErr(t, testassert.ErrOf(RecordInteractiveEnv(home, InteractiveEnvDoctor)))
	path := InteractiveEnvPath(home)
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("new file mode %o", info.Mode().Perm())
	}
	testassert.False(t, testassert.OkOf(InteractiveEnvTooOpen(home)), "a 0600 file reported as too open")
	testassert.NoErr(t, os.Chmod(path, 0o644))
	mode, open := InteractiveEnvTooOpen(home)
	testassert.False(t, !open || mode != 0o644, "a 0644 file: mode %o open %v", mode, open)
	testassert.NoErr(t, testassert.ErrOf(RecordInteractiveEnv(home, InteractiveEnvDoctor)))
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("rewritten file mode %o", info.Mode().Perm())
	}
}

// A symlink at the snapshot path is refused on write and counts as no snapshot on read.
func TestInteractiveEnvRefusesSymlink(t *testing.T) {
	home := t.TempDir()
	interactiveTerminalForTest(t, true)
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	testassert.NoErr(t, testassert.ErrOf(RecordInteractiveEnv(t.TempDir(), InteractiveEnvDoctor)))
	testassert.NoErr(t, os.WriteFile(target, []byte(`{"schema":1,"recorded_at":"2026-11-30T07:00:00Z","command":"doctor","env":["PATH=/bin"]}`), 0o600))
	if err := os.Symlink(target, InteractiveEnvPath(home)); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	_, ok, _ := ReadInteractiveEnv(home)
	testassert.False(t, ok, "a symlinked snapshot was read")
	testassert.ErrIs(t, testassert.ErrOf(RecordInteractiveEnv(home, InteractiveEnvDoctor)), fs.ErrUnsafe, "write through a symlink")
}

// The digest key is created once and never replaced; a digest depends on the key.
func TestEnvDigestKey(t *testing.T) {
	home := t.TempDir()
	testassert.ErrIs(t, testassert.ErrOf(LoadEnvDigestKey(home, false)), os.ErrNotExist, "a missing key without create")
	key, err := LoadEnvDigestKey(home, true)
	testassert.False(t, err != nil || len(key) != 32, "key %x err %v", key, err)
	again, err := LoadEnvDigestKey(home, true)
	testassert.False(t, err != nil || string(again) != string(key), "a second load created another key")
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(filepath.Join(home, EnvDigestKeyName)); info.Mode().Perm() != 0o600 {
			t.Fatalf("key mode %o", info.Mode().Perm())
		}
	}
	other := make([]byte, 32)
	testassert.False(t, EnvDigest(key, "A=b") == EnvDigest(other, "A=b") || EnvDigestKeyID(key) == EnvDigestKeyID(other) || len(EnvDigest(key, "A=b")) != 16 || len(EnvDigestKeyID(key)) != 8, "digests do not depend on the key")
	// A file that holds no valid key is an error and stays as it is.
	path := filepath.Join(home, EnvDigestKeyName)
	testassert.NoErr(t, os.WriteFile(path, []byte("broken\n"), 0o600))
	testassert.Err(t, testassert.ErrOf(LoadEnvDigestKey(home, true)), "a broken key was accepted")
	data, _ := os.ReadFile(path)
	testassert.False(t, string(data) != "broken\n", "a broken key was replaced")
}

// Only doctor and install (the install steps) and bare kander (its startup check) record the
// snapshot; no other command calls the recorder.
func TestOnlyThreeEntriesRecordTheSnapshot(t *testing.T) {
	var callers []string
	root := filepath.Join("..", "..")
	testassert.NoErr(t, filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (entry.Name() == ".git" || entry.Name() == "worktrees" || entry.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), "RecordInteractiveEnv(") && !strings.HasSuffix(path, "interactive_env.go") {
			rel, _ := filepath.Rel(root, path)
			callers = append(callers, filepath.ToSlash(rel))
		}
		return nil
	}))
	slices.Sort(callers)
	want := []string{"internal/menu/doctor_env_diff.go", "internal/tui/cmd.go"}
	testassert.True(t, slices.Equal(callers, want), "callers %v, want %v", callers, want)
}

func diagnosticSession(t *testing.T) *Session {
	t.Helper()
	return &Session{Home: t.TempDir(), ServerURL: "http://localhost:7979", Info: api.Project{ID: "p-test", Name: "test"}}
}

func TestLaunchFailurePrivateBoundsAndRetention(t *testing.T) {
	s := diagnosticSession(t)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var first, last string
	for n := range 11 {
		record := LaunchFailureRecord{TaskID: "task", ExecutionID: string(rune('a' + n)), CreatedAt: at.Add(time.Duration(n) * time.Minute), Error: strings.Repeat("界", 2000), Screen: LaunchScreen{Text: strings.Repeat("界", 4000) + "END"}, Observations: LaunchObservations{LastObserveError: strings.Repeat("错", 1000)}}
		path, err := WriteLaunchFailure(s, record)
		testassert.NoErr(t, err)
		if n == 0 {
			first = path
		}
		last = path
	}
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(first))), "oldest survived")
	entries, err := os.ReadDir(filepath.Dir(last))
	testassert.False(t, err != nil || len(entries) != 10, "retention: %d %v", len(entries), err)
	data, err := os.ReadFile(last)
	testassert.False(t, err != nil || len(data) > launchFailureLimit, "file bound: %d %v", len(data), err)
	record := testkit.UnmarshalJSON[LaunchFailureRecord](t, data)
	testassert.False(t, record.Schema != 1 || !record.ErrorTruncated || !record.Screen.Truncated || len(record.Error) > 4096 || len(record.Screen.Text) > 8192 || len(record.Observations.LastObserveError) > 1024 || !strings.HasSuffix(record.Screen.Text, "END") || !utf8.ValidString(record.Error+record.Screen.Text+record.Observations.LastObserveError), "bounds: %+v", record)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(last)
		testassert.False(t, err != nil || info.Mode().Perm() != 0o600, "private mode: %v %v", info, err)
		testassert.NoErr(t, os.Chmod(last, 0o644))
		testassert.NoErr(t, testassert.ErrOf(WriteLaunchFailure(s, record)))
		info, _ = os.Stat(last)
		testassert.Eq(t, info.Mode().Perm(), 0o600, "replacement did not restore private mode")
	}
}

func TestLaunchFailureRetentionSkipsInvalidRecords(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	record := func(n int) LaunchFailureRecord {
		return LaunchFailureRecord{TaskID: "task", ExecutionID: fmt.Sprintf("valid-%02d", n), CreatedAt: at.Add(time.Duration(n) * time.Minute)}
	}
	foreign, err := encodeLaunchFailure(LaunchFailureRecord{TaskID: "other", ExecutionID: "foreign", CreatedAt: at})
	testassert.NoErr(t, err)
	for name, invalid := range map[string]map[string]string{
		"unparsable":   {"corrupt.json": "{"},
		"empty object": {"empty.json": "{}"},
		"several":      {"corrupt.json": "{", "empty.json": "{}", "foreign.json": string(foreign)},
	} {
		t.Run(name, func(t *testing.T) {
			s := diagnosticSession(t)
			first, err := WriteLaunchFailure(s, record(0))
			testassert.NoErr(t, err)
			dir := filepath.Dir(first)
			// Plant the eleventh valid record directly: the writer would prune it.
			for n := 1; n < 11; n++ {
				data, err := encodeLaunchFailure(record(n))
				testassert.NoErr(t, err)
				testassert.NoErr(t, os.WriteFile(filepath.Join(dir, record(n).ExecutionID+".json"), data, 0o600))
			}
			for file, content := range invalid {
				testassert.NoErr(t, os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600))
			}
			path, err := WriteLaunchFailure(s, record(11))
			testassert.False(t, path != filepath.Join(dir, "valid-11.json") || err == nil, "write: %q %v", path, err)
			want := []string{}
			for file, content := range invalid {
				want = append(want, file)
				testassert.Contains(t, err.Error(), file)
				data, err := os.ReadFile(filepath.Join(dir, file))
				testassert.False(t, err != nil || string(data) != content, "%s changed: %q %v", file, data, err)
			}
			for n := 2; n < 12; n++ {
				want = append(want, record(n).ExecutionID+".json")
			}
			entries, err := os.ReadDir(dir)
			testassert.NoErr(t, err)
			got := []string{}
			for _, entry := range entries {
				got = append(got, entry.Name())
			}
			slices.Sort(want)
			testassert.True(t, slices.Equal(got, want), "retained %v, want %v", got, want)
		})
	}
}

func TestLaunchFailureEncodedByteLimit(t *testing.T) {
	// Tabs and angle brackets expand during JSON encoding. Metadata and error
	// text deliberately fill the remaining budget to exercise both reductions.
	value := strings.Repeat("<", 1024)
	r := LaunchFailureRecord{TaskID: "task", ExecutionID: "execution", Verb: value, Agent: value, Launcher: value, Window: value, Outcome: value, Code: value, Phase: value, KanderVersion: value, Error: strings.Repeat("<", 4096), Screen: LaunchScreen{Text: strings.Repeat("<", 8192), Source: value, MissingReason: value}, Observations: LaunchObservations{LastObserveError: value, BlockedReason: value, RenameSend: LaunchRenameSend{Error: value}, LastFacts: LaunchPaneFacts{App: value, Status: value}}}
	testassert.
		// Valid producers use fixed small values for metadata; the aggregate limit
		// must still refuse oversized metadata after exhausting removable text.
		Err(t, testassert.ErrOf(encodeLaunchFailure(r)), "oversized fixed metadata accepted")
	r.Verb, r.Agent, r.Launcher, r.Window, r.Outcome, r.Code, r.Phase, r.KanderVersion = "start", "agent", "terminal", "window", "unresolved", "code", "prompt", "dev"
	data, err := encodeLaunchFailure(r)
	testassert.False(t, err != nil || len(data) > launchFailureLimit, "encoded bound: %d %v", len(data), err)
	got := testkit.UnmarshalJSON[LaunchFailureRecord](t, data)
	testassert.False(t, !got.ErrorTruncated || !got.Screen.Truncated, "reductions not marked: %+v", got)
}

func TestGCLaunchFailures(t *testing.T) {
	s := diagnosticSession(t)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	old, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "done", ExecutionID: "old", CreatedAt: at})
	testassert.NoErr(t, err)
	recent, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "done", ExecutionID: "recent", CreatedAt: at.Add(48 * time.Hour)})
	testassert.NoErr(t, err)
	active, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "working", ExecutionID: "old", CreatedAt: at})
	testassert.NoErr(t, err)
	invalid, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "damaged", ExecutionID: "invalid", CreatedAt: at})
	testassert.NoErr(t, err)
	corrupt, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "damaged", ExecutionID: "corrupt", CreatedAt: at})
	testassert.NoErr(t, err)
	testassert.NoErr(
		// Damage both records only after the writes: the writer reports invalid neighbors.
		t, os.WriteFile(corrupt, []byte("{"), 0o600))
	undated, err := encodeLaunchFailure(LaunchFailureRecord{TaskID: "damaged", ExecutionID: "invalid"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(invalid, undated, 0o600))
	empty, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "archived", ExecutionID: "only", CreatedAt: at})
	testassert.NoErr(t, err)
	root, err := s.LocalDataRoot()
	testassert.NoErr(t, err)
	r := gcRun{s: s, root: root, cutoff: at.Add(24 * time.Hour), tasks: map[string]api.TaskSummary{"done": {State: "done"}, "working": {State: "working"}, "damaged": {State: "done"}, "archived": {State: "archived"}}, report: &GCProject{}, opts: GCOptions{DryRun: true}}
	r.collectLaunchFailures()
	testassert.False(t, r.report.Journal.Count != 2 || len(r.report.Journal.Kept) != 2 || len(r.report.journalRemoved) != 2, "dry-run: %+v", r.report)
	for _, path := range []string{old, recent, active, invalid, corrupt, empty} {
		testassert.NoErr(t, testassert.ErrOf(os.Stat(path)))
	}
	for _, item := range r.report.Journal.Kept {
		testassert.True(t, strings.HasPrefix(item.ID, "launch-failures/damaged/"), "wrong kept id: %s", item.ID)
	}
	r.report = &GCProject{}
	r.opts.DryRun = false
	r.collectLaunchFailures()
	testassert.Eq(t, r.report.Journal.Count, 2, "run")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(old))), "old record survived")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Dir(empty)))), "empty card directory survived")
	for _, path := range []string{recent, active, invalid, corrupt} {
		testassert.NoErr(t, testassert.ErrOf(os.Stat(path)))
	}
}

func TestGCLaunchDiagnosticJSONIDs(t *testing.T) {
	const id = "launch-failures/task/execution.json"
	for _, dryRun := range []bool{false, true} {
		report := GCReport{DryRun: dryRun, Projects: []GCProject{{Journal: GCCategory{Count: 1, Bytes: 1, Kept: []GCEntry{{ID: "launch-failures/task/invalid.json", Reason: "invalid"}}}, journalRemoved: []string{id}}}}
		cmd := &cobra.Command{Use: "collect", RunE: func(*cobra.Command, []string) error { return command.Exit(gcClientOutput(os.Stdout, report)) }}
		code, out, stderr := commandtest.Capture(func() int { return commandtest.Run(cmd, "--json") })
		testassert.False(t, code != 1 || stderr != "", "GC output: %d %q %q", code, out, stderr)
		got := testkit.UnmarshalJSON[struct {
			Projects []struct {
				Journal GCCategory `json:"journal"`
			} `json:"projects"`
			Notices []command.Notice `json:"notices"`
		}](t, []byte(out))
		testassert.False(t, len(got.Projects) != 1 || got.Projects[0].Journal.Count != 1 || got.Projects[0].Journal.Kept[0].ID != "launch-failures/task/invalid.json" || len(got.Notices) != 1 || got.Notices[0].Code != "gc_journal" || !strings.Contains(got.Notices[0].Message, id), "GC entry IDs: %s", out)
	}
}

func TestMachineListObservesOnlyThisHostAndIgnoresRenewalTimestamps(t *testing.T) {
	c, err := client.New("http://example.invalid", "host-a")
	testassert.NoErr(t, err)
	s := &Session{Client: c, ServerURL: "http://example.invalid", Home: t.TempDir(), Info: api.Project{ID: "project-1", Name: "test"}}
	now := time.Now()
	list := api.TaskList{Tasks: []api.TaskSummary{
		{TaskID: "20261112-local-task", State: "working", Window: "tmux:$1:@1:%1", Session: "codex local", Claim: &api.ClaimView{ClientID: "host-a", ExecutionID: "local-execution", Generation: 1, Status: api.ClaimActive, RenewedAt: now, ExpiresAt: now.Add(time.Minute)}},
		{TaskID: "20261112-foreign-task", State: "working", Window: "tmux:$1:@1:%1", Session: "codex foreign", Claim: &api.ClaimView{ClientID: "host-b", Generation: 1, Status: api.ClaimActive}},
	}}
	credential := Credential{ServerURL: s.ServerURL, ClientID: c.ClientID(), ProjectID: s.Info.ID, TaskID: list.Tasks[0].TaskID, ExecutionID: "local-execution", Generation: 1, Token: "private-proof", Window: list.Tasks[0].Window, Session: list.Tasks[0].Session}
	testassert.NoErr(t, s.SaveCredential(credential))
	observe := func(_ context.Context, requests []board.AgentStatusRequest) []board.ListAgent {
		testassert.False(t, len(requests) != 1 || requests[0].TaskID != list.Tasks[0].TaskID, "foreign pane reached this host's observer: %+v", requests)
		return []board.ListAgent{{Status: "alive", RuntimeState: "working", Valid: true, ObservedAt: time.Now().Format(time.RFC3339Nano)}}
	}
	first, err := s.machineList(t.Context(), list, observe)
	testassert.NoErr(t, err)
	testassert.False(t, first.Tasks[1].Window != "" || first.Tasks[1].Session != "" || first.Tasks[1].Agent != nil, "foreign execution was exposed as a local terminal")
	list.Tasks[0].Claim.RenewedAt = now.Add(15 * time.Second)
	list.Tasks[0].Claim.ExpiresAt = now.Add(2 * time.Minute)
	second, err := s.machineList(t.Context(), list, observe)
	testassert.NoErr(t, err)
	testassert.Eq(t, first.ChangeToken, second.ChangeToken, "heartbeat or observation timestamp changed the content token")
	list.Tasks[1].Claim.Status = api.ClaimLost
	third, err := s.machineList(t.Context(), list, observe)
	testassert.NoErr(t, err)
	testassert.False(t, third.ChangeToken == second.ChangeToken || third.Tasks[1].Agent == nil || third.Tasks[1].Agent.Status != "unknown" || third.Tasks[1].Agent.Valid, "lost remote execution did not change the snapshot")
}

func TestMachineListUsesRemoteWorkerFactsWithoutInventingProcessExit(t *testing.T) {
	c, err := client.New("http://example.invalid", "host-a")
	testassert.NoErr(t, err)
	session := &Session{Client: c, Info: api.Project{ID: "project"}}
	now := time.Now().UTC()
	list := api.TaskList{ObservedAt: now, Tasks: []api.TaskSummary{{TaskID: "20261112-remote-observed-task", State: "working", Window: "tmux:$9:@9:%9", Session: "codex foreign", Claim: &api.ClaimView{ClientID: "host-b", Generation: 1, ExecutionID: "remote-execution", Status: api.ClaimActive, RenewedAt: now, ExpiresAt: now.Add(90 * time.Second), Observation: &api.AgentObservation{Status: "alive", RuntimeState: "working", ObservedAt: now}}}}}
	observe := func(context.Context, []board.AgentStatusRequest) []board.ListAgent {
		t.Fatal("foreign pane was probed locally")
		return nil
	}
	first, err := session.machineList(t.Context(), list, observe)
	testassert.NoErr(t, err)
	if agent := first.Tasks[0].Agent; agent == nil || agent.Status != "alive" || !agent.Valid || first.Tasks[0].Window != "" {
		t.Fatalf("worker observation lost or foreign address exposed: %+v", first.Tasks[0])
	}
	list.ObservedAt = now.Add(15 * time.Second)
	list.Tasks[0].Claim.RenewedAt = list.ObservedAt
	list.Tasks[0].Claim.ExpiresAt = list.ObservedAt.Add(90 * time.Second)
	list.Tasks[0].Claim.Observation.ObservedAt = list.ObservedAt
	second, err := session.machineList(t.Context(), list, observe)
	testassert.NoErr(t, err)
	testassert.Eq(t, first.ChangeToken, second.ChangeToken, "observation heartbeat changed content token")
	list.Tasks[0].Claim.Status = api.ClaimLost
	lost, err := session.machineList(t.Context(), list, observe)
	testassert.NoErr(t, err)
	if agent := lost.Tasks[0].Agent; agent.Status != "unknown" || agent.Valid {
		t.Fatal("lease loss invented a confirmed process exit")
	}
	list.Tasks[0].Claim.Observation.Status = "stopped"
	stopped, err := session.machineList(t.Context(), list, observe)
	testassert.NoErr(t, err)
	if agent := stopped.Tasks[0].Agent; agent.Status != "stopped" || !agent.Valid {
		t.Fatal("confirmed agent exit was discarded")
	}
}

type assessmentService struct {
	ProjectService
	list api.TaskList
	err  error
}

func (s assessmentService) List(context.Context, string) (api.TaskList, error) {
	return s.list, s.err
}

func TestAssessmentListCacheAndDetail(t *testing.T) {
	service := assessmentService{list: api.TaskList{Tasks: []api.TaskSummary{
		{TaskID: "new", Kind: "large", Difficulty: "hard", Risk: "high", Scale: "M"},
		{TaskID: "old", Kind: "large"},
	}}}
	s := &Session{Home: t.TempDir(), ServerURL: "http://example.invalid", Info: api.Project{ID: "mixed"}, Project: service}
	for _, stale := range []bool{false, true} {
		if stale {
			s.Project = assessmentService{err: &client.TransportError{Err: context.DeadlineExceeded}}
		}
		view, err := s.ListView(t.Context(), true)
		testassert.False(t, err != nil || view.Stale != stale || len(view.Tasks) != 2, "snapshot: %+v %v", view, err)
		for i, item := range service.list.Tasks {
			got := view.Tasks[i]
			testassert.False(t, got.Kind != item.Kind || got.Difficulty != item.Difficulty || got.Risk != item.Risk || got.Scale != item.Scale, "stale=%v: %+v", stale, got)
			text := "# Example\n\n- SIZE: large\n"
			if i == 0 {
				text += "- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n"
			}
			s.Project = sceneService{task: api.Task{TaskID: item.TaskID, Text: text}}
			detail, err := s.TaskView(t.Context(), item.TaskID)
			testassert.False(t, err != nil || detail.Kind != got.Kind || detail.Difficulty != got.Difficulty || detail.Risk != got.Risk || detail.Scale != got.Scale, "detail: %+v %v", detail, err)
		}
	}
}

func TestTaskViewLeavesPreSizeKindForList(t *testing.T) {
	s := Session{Project: sceneService{task: api.Task{TaskID: "old", Text: "# Old\n"}}}
	detail, err := s.TaskView(t.Context(), "old")
	testassert.False(t, err != nil || detail.Kind != "", "inferred storage form: %+v %v", detail, err)
}

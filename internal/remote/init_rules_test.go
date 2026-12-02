package remote

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
)

// initRulesRepository is a Git checkout with an origin and one commit, in a temporary home.
func initRulesRepository(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	repo := filepath.Join(t.TempDir(), "app")
	for _, args := range [][]string{
		{"init", "-q", repo},
		{"-C", repo, "remote", "add", "origin", "https://example.invalid/app.git"},
		{"-C", repo, "-c", "user.email=k@example.invalid", "-c", "user.name=K", "commit", "-q", "--allow-empty", "-m", "init"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return repo
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func gitHead(t *testing.T, repo string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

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
	if code != 0 {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	for _, file := range []string{"CLAUDE.md", "AGENTS.md"} {
		if !strings.Contains(out, config.Text("projectrules.init_written", filepath.Join(repo, file))) {
			t.Fatalf("%s not listed: %q", file, out)
		}
	}
	if !strings.Contains(errOut, config.Text("projectrules.init_commit_hint")) {
		t.Fatalf("no commit hint: %q", errOut)
	}
	if got := readFile(t, filepath.Join(repo, "CLAUDE.md")); got != "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n" {
		t.Fatalf("CLAUDE.md=%q", got)
	}
	if got := readFile(t, filepath.Join(repo, "AGENTS.md")); !strings.Contains(got, "`~/.agents/kander/KANDER-AGENTS.md`") || !strings.Contains(got, "does not exist, skip this section") {
		t.Fatalf("AGENTS.md=%q", got)
	}
	// init never commits.
	if gitHead(t, repo) != head {
		t.Fatal("init committed")
	}

	code, out, errOut = runCommand(NewInitCommand)
	if code != 0 || strings.Contains(errOut, config.Text("projectrules.init_commit_hint")) || !strings.Contains(out, config.Text("projectrules.init_present", filepath.Join(repo, "AGENTS.md"))) {
		t.Fatalf("second init: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestInitReportsTheProjectReferencesWithJSON(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, nil)
	repo := initRulesRepository(t)
	t.Chdir(repo)
	code, out, errOut := runCommand(NewInitCommand, "--json")
	if code != 0 {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	var result struct {
		RulesFiles []string `json:"rules_files"`
		Notices    []struct {
			Code string `json:"code"`
		} `json:"notices"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	// Without CLAUDE.md, Claude reads AGENTS.md, so AGENTS.md is the only file written.
	if len(result.RulesFiles) != 1 || filepath.Base(result.RulesFiles[0]) != "AGENTS.md" {
		t.Fatalf("rules_files=%v out=%s", result.RulesFiles, out)
	}
	found := false
	for _, notice := range result.Notices {
		found = found || notice.Code == noticeRulesCommit
	}
	if !found {
		t.Fatalf("notices=%+v", result.Notices)
	}
}

func TestInitOutsideGitWritesOnlyTheBinding(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, func(cfg *config.Config) { cfg.Server.URL, cfg.Project.Name = "", "" })
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCommand(NewInitCommand, "--server", url, "--project", "golf")
	if code != 0 || !strings.Contains(errOut, config.Text("projectrules.init_not_git", dir)) {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	for _, file := range []string{"CLAUDE.md", "AGENTS.md"} {
		if _, err := os.Lstat(filepath.Join(dir, file)); !os.IsNotExist(err) {
			t.Fatalf("%s written outside Git: %v", file, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, config.OverlayFilename)); err != nil {
		t.Fatalf("binding not written: %v", err)
	}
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
	if code != 0 || !strings.Contains(errOut, filepath.Join(repo, "AGENTS.md")) {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if got := readFile(t, outside); got != "# dotfiles\n" {
		t.Fatalf("file outside the worktree changed: %q", got)
	}
	// Without CLAUDE.md, Claude reads AGENTS.md: CLAUDE.md is not created, and init says that
	// Claude is left without the Kander rules while AGENTS.md has no reference.
	if _, err := os.Lstat(filepath.Join(repo, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatalf("CLAUDE.md created: %v", err)
	}
	if !strings.Contains(errOut, config.Text("projectrules.init_fallback_unloaded", filepath.Join(repo, "CLAUDE.md"), filepath.Join(repo, "AGENTS.md"))) {
		t.Fatalf("no fallback remark: %q", errOut)
	}
	if loaded := config.Text("projectrules.init_fallback", filepath.Join(repo, "CLAUDE.md"), filepath.Join(repo, "AGENTS.md")); strings.Contains(out, loaded) {
		t.Fatalf("init says Claude loads the rules through an AGENTS.md without them: %q", out)
	}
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
	if code != 0 || !strings.Contains(out, config.Text("projectrules.init_written", agents)) || !strings.Contains(out, fallback) {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if _, err := os.Lstat(claude); !os.IsNotExist(err) {
		t.Fatalf("CLAUDE.md created: %v", err)
	}
	code, out, errOut = runCommand(NewInitCommand)
	present := config.Text("projectrules.init_present", agents)
	if code != 0 || strings.Count(out, present) != 1 || !strings.Contains(out, fallback) {
		t.Fatalf("second init: code=%d out=%q err=%q", code, out, errOut)
	}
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
	if code != 0 {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	for _, file := range []string{claude, agents} {
		if !strings.Contains(out, config.Text("projectrules.init_written", file)) {
			t.Fatalf("%s not listed: %q", file, out)
		}
	}
	if !strings.Contains(errOut, duplicate) {
		t.Fatalf("no duplicate remark: %q", errOut)
	}
	if got := readFile(t, claude); got != "@AGENTS.md\n"+prose {
		t.Fatalf("CLAUDE.md=%q", got)
	}

	code, out, errOut = runCommand(NewInitCommand)
	if code != 0 || !strings.Contains(out, config.Text("projectrules.init_via", claude, agents)) ||
		strings.Contains(out, config.Text("projectrules.init_present", claude)) ||
		!strings.Contains(out, config.Text("projectrules.init_present", agents)) ||
		strings.Contains(errOut, config.Text("projectrules.init_commit_hint")) || !strings.Contains(errOut, duplicate) {
		t.Fatalf("second init: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runCommand(NewInitCommand, "--json")
	var result struct {
		RulesFiles []string `json:"rules_files"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &result) != nil || len(result.RulesFiles) != 0 {
		t.Fatalf("json init: code=%d out=%q err=%q", code, out, errOut)
	}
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
	if code != 0 || !strings.Contains(out, config.Text("projectrules.init_written", claude)) ||
		!strings.Contains(errOut, config.Text("projectrules.init_import_inactive", claude, agents)) {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if got := readFile(t, claude); got != "@AGENTS.md\n\n@~/.agents/kander/KANDER-AGENTS.md\n" {
		t.Fatalf("CLAUDE.md=%q", got)
	}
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
	if code != 0 || json.Unmarshal([]byte(out), &result) != nil {
		t.Fatalf("json init: code=%d out=%q err=%q", code, out, errOut)
	}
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
			if !strings.HasPrefix(notice.Message, failure) {
				t.Fatalf("project_rules_not_written is not the write failure: %+v", notice)
			}
		}
	}
	if failed != 1 {
		t.Fatalf("want one write failure notice: %+v", notices)
	}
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
		if notice.Code == "project_rules_not_written" {
			t.Fatalf("warning reported as a failed write: %+v", notices)
		}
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
		if notice.Code == "project_rules_not_written" {
			t.Fatalf("warning reported as a failed write: %+v", notices)
		}
	}
}

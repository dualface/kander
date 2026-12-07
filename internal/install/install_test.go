package install

import (
	"bytes"
	"errors"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/rules"
)

func setupInstallHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	if err := os.Mkdir(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(config.EnvLangCLI, "")
	_ = os.Unsetenv(config.EnvConfig)
	_ = os.Unsetenv(EnvSkipInstall)
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	isolateHostHomebrew(t)
	return home
}

// isolateHostHomebrew hides a Homebrew kander of the host from the test: every lookup goes
// through the findBrewKander hook, which by default searches the Homebrew prefixes and the host
// PATH, so the hook reports none for the duration of the test. The built-in prefix list and
// HOMEBREW_PREFIX are cleared as well, so a test that restores the real lookup for its own
// fixture (useBrewLookup) still never reads a host prefix. PATH itself stays, because tests still
// run git and other host tools from it.
func isolateHostHomebrew(t *testing.T) {
	t.Helper()
	oldFind, oldBuiltin := findBrewKander, builtinBrewPrefixes
	findBrewKander = func() (BrewKander, bool) { return BrewKander{}, false }
	builtinBrewPrefixes = nil
	t.Cleanup(func() { findBrewKander, builtinBrewPrefixes = oldFind, oldBuiltin })
	t.Setenv("HOMEBREW_PREFIX", "")
}

// useBrewLookup restores the real Homebrew lookup after isolateHostHomebrew, for a test whose
// fixture is the Homebrew kander.
func useBrewLookup(t *testing.T) {
	t.Helper()
	old := findBrewKander
	findBrewKander = searchBrewKander
	t.Cleanup(func() { findBrewKander = old })
}

func stubBinary(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), binaryName())
	script := []byte("#!/bin/sh\necho stub\n")
	if runtime.GOOS == "windows" {
		script = []byte("stub")
	}
	if err := os.WriteFile(path, script, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func initGitRepo(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, path, "init", "-q", path)
	runGit(t, path, "-C", path, "config", "user.email", "kander@example.com")
	runGit(t, path, "-C", path, "config", "user.name", "Kander Test")
	runGit(t, path, "-C", path, "commit", "--allow-empty", "-q", "-m", "init")
	return path
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func TestPerformGlobalInstall(t *testing.T) {
	home := setupInstallHome(t)
	src := stubBinary(t)
	result, err := performForTest(Request{CopyBinary: true, Source: src})
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(home, ".local", "bin", binaryName())
	if result.DestBinary != dest {
		t.Fatalf("dest=%s", result.DestBinary)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile(src)
	if !bytes.Equal(got, want) {
		t.Fatal("binary mismatch")
	}
	st, err := os.Stat(dest)
	if err != nil || (runtime.GOOS != "windows" && st.Mode()&0o111 == 0) {
		t.Fatalf("not executable: %v", err)
	}
	names := rules.Names()
	if len(names) < 14 {
		t.Fatalf("names=%v", names)
	}
	for _, name := range names {
		data, err := rules.File(name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(home, ".agents", "kander", filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("%s mismatch: %v", name, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(home, ".agents", "kander", "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("AGENTS.md entry must not be created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "share", "kander")); err != nil {
		t.Fatal(err)
	}
}

func TestPerformPreservesExistingAgentsEntry(t *testing.T) {
	home := setupInstallHome(t)
	agents := filepath.Join(home, ".agents", "kander", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(agents), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agents, []byte("local-rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(agents)
	if string(got) != "local-rules\n" {
		t.Fatalf("got %q", got)
	}
}

func TestPerformRemovesInstallerAgentsEntryCopy(t *testing.T) {
	home := setupInstallHome(t)
	agents := filepath.Join(home, ".agents", "kander", "AGENTS.md")
	official, err := rules.File("KANDER-AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	// The Windows hard-link fallback of earlier installers is indistinguishable from a copy.
	if err := os.MkdirAll(filepath.Dir(agents), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agents, official, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(agents); !os.IsNotExist(err) {
		t.Fatalf("official copy must be removed: %v", err)
	}
}

func TestPerformRemovesPreviousOfficialAgentsEntryCopy(t *testing.T) {
	home := setupInstallHome(t)
	stale := []byte("# Stale official KANDER-AGENTS.md from an older release\n")
	original := previousOfficialHashes["KANDER-AGENTS.md"]
	previousOfficialHashes["KANDER-AGENTS.md"] = append(append([]string{}, original...), fileHash(stale))
	t.Cleanup(func() { previousOfficialHashes["KANDER-AGENTS.md"] = original })
	agents := filepath.Join(home, ".agents", "kander", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(agents), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agents, stale, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(agents); !os.IsNotExist(err) {
		t.Fatalf("stale official copy must be removed: %v", err)
	}
}

func TestPerformRemovesInstallerAgentsEntrySymlink(t *testing.T) {
	home := setupInstallHome(t)
	agents := filepath.Join(home, ".agents", "kander", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(agents), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("KANDER-AGENTS.md", agents); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(agents); !os.IsNotExist(err) {
		t.Fatalf("installer symlink must be removed: %v", err)
	}
}

func TestPerformKeepsLegacyByDefault(t *testing.T) {
	home := setupInstallHome(t)
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"onevoke", "kanban"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("legacy\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Legacy) < 2 || result.LegacyRemoved {
		t.Fatalf("legacy=%v removed=%v", result.Legacy, result.LegacyRemoved)
	}
	for _, name := range []string{"onevoke", "kanban"} {
		got, _ := os.ReadFile(filepath.Join(bin, name))
		if string(got) != "legacy\n" {
			t.Fatalf("%s mutated", name)
		}
	}
}

func TestPerformRemovesLegacyAfterConfirm(t *testing.T) {
	home := setupInstallHome(t)
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "onevoke"), []byte("legacy\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t), DeleteLegacy: true})
	if err != nil {
		t.Fatal(err)
	}
	if !result.LegacyRemoved {
		t.Fatal("expected removal")
	}
	if _, err := os.Stat(filepath.Join(bin, "onevoke")); !os.IsNotExist(err) {
		t.Fatal("legacy remains")
	}
}

func TestPerformRejectsLegacyDirectory(t *testing.T) {
	home := setupInstallHome(t)
	if err := os.MkdirAll(filepath.Join(home, ".local", "bin", "onevoke"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	if err == nil || !strings.Contains(err.Error(), "onevoke") {
		t.Fatalf("err=%v", err)
	}
}

func TestRepairRulesRejectsDirectoryTarget(t *testing.T) {
	home := setupInstallHome(t)
	blocked := filepath.Join(home, ".agents", "kander", "KANDER-AGENTS.md")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	if err == nil || !strings.Contains(err.Error(), blocked) {
		t.Fatalf("err=%v", err)
	}
}

func TestPerformRejectsSourceSymlink(t *testing.T) {
	setupInstallHome(t)
	real := stubBinary(t)
	link := filepath.Join(t.TempDir(), "linked-"+binaryName())
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	_, err := performForTest(Request{CopyBinary: true, Source: link})
	if err == nil {
		t.Fatal("expected symlink reject")
	}
}

func TestPerformCleansGlobalInjectionAndWritesNoRulesFile(t *testing.T) {
	home := setupInstallHome(t)
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	writeIntegrateFile(t, claude, "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n")
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
		if err != nil {
			t.Fatal(err)
		}
		if result.LegacyCleanup.Err != nil || result.LegacyCleanup.Changed() != (i == 0) {
			t.Fatalf("run %d cleanup=%+v", i, result.LegacyCleanup)
		}
	}
	if got, _ := os.ReadFile(claude); string(got) != "# Mine\n" {
		t.Fatalf("CLAUDE.md=%q", got)
	}
	if _, err := os.Lstat(filepath.Join(home, ".codex", "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("install wrote a global rules file: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, ".cursor")); !os.IsNotExist(err) {
		t.Fatalf("install created a directory for an absent agent: %v", err)
	}
}

func TestPerformSkipsSelfCopy(t *testing.T) {
	home := setupInstallHome(t)
	src := stubBinary(t)
	if _, err := performForTest(Request{CopyBinary: true, Source: src}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(home, ".local", "bin", binaryName())
	result, err := performForTest(Request{CopyBinary: true, Source: dest})
	if err != nil {
		t.Fatal(err)
	}
	if result.Copied {
		t.Fatal("expected skip")
	}
}

func TestRepairRulesLeavesModifiedFile(t *testing.T) {
	home := setupInstallHome(t)
	if _, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)}); err != nil {
		t.Fatal(err)
	}
	edited := filepath.Join(home, ".agents", "kander", "KANDER-CODE-RULES.md")
	if err := os.WriteFile(edited, []byte("edited locally\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	report, err := InspectRules(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Modified) != 1 || report.Modified[0] != "KANDER-CODE-RULES.md" {
		t.Fatalf("modified=%v", report.Modified)
	}
	if err := os.Remove(filepath.Join(home, ".agents", "kander", "KANDER-AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	repair, err := RepairRules(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(repair.Rewritten) != 1 || repair.Rewritten[0] != "KANDER-AGENTS.md" {
		t.Fatalf("rewritten=%v", repair.Rewritten)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "kander", "KANDER-AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(edited)
	if string(got) != "edited locally\n" {
		t.Fatalf("overwrote modified file: %q", got)
	}
	// A second repair must be silent: nothing left to rewrite.
	again, err := RepairRules(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Rewritten) != 0 {
		t.Fatalf("second repair rewrote %v", again.Rewritten)
	}
}

func TestRepairRulesUpgradesUnstampedOfficial(t *testing.T) {
	home := setupInstallHome(t)
	if _, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)}); err != nil {
		t.Fatal(err)
	}
	agents := filepath.Join(home, ".agents", "kander")
	if err := os.Remove(filepath.Join(agents, stateFileName)); err != nil {
		t.Fatal(err)
	}
	legacy, err := os.ReadFile("testdata/legacy-KANDER-BASE-RULES.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agents, "KANDER-BASE-RULES.md"), legacy, 0o644); err != nil {
		t.Fatal(err)
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	report, err := InspectRules(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Outdated) != 1 || report.Outdated[0] != "KANDER-BASE-RULES.md" {
		t.Fatalf("outdated=%v modified=%v", report.Outdated, report.Modified)
	}
	repair, err := RepairRules(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(repair.Rewritten) != 1 || repair.Rewritten[0] != "KANDER-BASE-RULES.md" {
		t.Fatalf("rewritten=%v", repair.Rewritten)
	}
	want, err := rules.File("KANDER-BASE-RULES.md")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(agents, "KANDER-BASE-RULES.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("did not upgrade official unstamped rule")
	}
	state, err := loadRulesState(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Files) != len(rules.Names()) {
		t.Fatalf("stamp files=%d", len(state.Files))
	}
}

func TestRepairRulesBootstrapsStampWhenCurrent(t *testing.T) {
	home := setupInstallHome(t)
	if _, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, ".agents", "kander", stateFileName)); err != nil {
		t.Fatal(err)
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	report, err := InspectRules(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Missing)+len(report.Outdated)+len(report.Modified) != 0 {
		t.Fatalf("%+v", report)
	}
	repair, err := RepairRules(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(repair.Rewritten) != 0 {
		t.Fatalf("rewrote converged rules: %v", repair.Rewritten)
	}
	state, err := loadRulesState(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Files) != len(rules.Names()) {
		t.Fatalf("stamp files=%d", len(state.Files))
	}
}

func TestPerformDoesNotCreateConfig(t *testing.T) {
	setupInstallHome(t)
	if _, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)}); err != nil {
		t.Fatal(err)
	}
	exists, err := config.Exists()
	if err != nil || exists {
		t.Fatalf("exists=%v err=%v", exists, err)
	}
}

func TestGlobalSymlinkRuleIsNotFalseStamped(t *testing.T) {
	home := setupInstallHome(t)
	if _, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(home, ".agents", "kander", "KANDER-CODE-RULES.md")
	target := filepath.Join(home, "dotfiles", "KANDER-CODE-RULES.md")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("dotfiles copy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dest); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, dest); err != nil {
		t.Skip(err)
	}
	if _, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "dotfiles copy\n" {
		t.Fatalf("symlink target changed: %q %v", got, err)
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	report, err := InspectRules(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Outdated) != 0 {
		t.Fatalf("outdated=%v", report.Outdated)
	}
	found := false
	for _, name := range report.Modified {
		if name == "KANDER-CODE-RULES.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("modified=%v", report.Modified)
	}
}

func TestWriteBinaryBusyRenameAside(t *testing.T) {
	home := setupInstallHome(t)
	dest := filepath.Join(home, ".local", "bin", binaryName())
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	origAside, origBusy, origWrite := asideOnBusy, fileIsBusy, writeExec
	t.Cleanup(func() {
		asideOnBusy = origAside
		fileIsBusy = origBusy
		writeExec = origWrite
	})
	calls := 0
	asideOnBusy = func() bool { return true }
	fileIsBusy = func(error) bool { return true }
	writeExec = func(root, path string, data []byte, replace bool) error {
		calls++
		if calls == 1 {
			return errors.New("sharing violation")
		}
		return origWrite(root, path, data, replace)
	}
	if err := writeBinary(dest, []byte("new-bytes")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "new-bytes" {
		t.Fatalf("dest=%q err=%v", got, err)
	}
	aside, err := os.ReadFile(dest + ".old")
	if err != nil || string(aside) != "old" {
		t.Fatalf("aside=%q err=%v", aside, err)
	}
}

// A busy target renamed aside comes back to its path when writing the replacement fails, so
// the install never leaves the entry missing.
func TestWriteBinaryRestoresBusyOriginalAfterReplacementFailure(t *testing.T) {
	home := setupInstallHome(t)
	dest := filepath.Join(home, "kander")
	if err := os.WriteFile(dest, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	origAside, origBusy, origWrite := asideOnBusy, fileIsBusy, writeExec
	t.Cleanup(func() { asideOnBusy, fileIsBusy, writeExec = origAside, origBusy, origWrite })
	calls := 0
	asideOnBusy = func() bool { return true }
	fileIsBusy = func(error) bool { return true }
	writeExec = func(string, string, []byte, bool) error {
		calls++
		if calls == 1 {
			return errors.New("busy")
		}
		return errors.New("write failed")
	}
	if err := writeBinary(dest, []byte("new")); err == nil {
		t.Fatal("expected replacement failure")
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "old" {
		t.Fatalf("restored=%q err=%v", got, err)
	}
}

func TestHandoffStartsTheInstalledEntry(t *testing.T) {
	home := setupInstallHome(t)
	src := stubBinary(t)
	result, err := performForTest(Request{CopyBinary: true, Source: src})
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(home, ".local", "bin", binaryName())
	if result.DestBinary != dest {
		t.Fatalf("dest=%s", result.DestBinary)
	}

	var calls int
	var gotDest string
	var gotArgv, gotEnv []string
	handoff = func(path string, argv, env []string) error {
		calls++
		gotDest = path
		gotArgv = append([]string(nil), argv...)
		gotEnv = append([]string(nil), env...)
		return nil
	}
	t.Cleanup(func() { handoff = defaultHandoff })
	// The wizard marks the installer's own environment as a CLI language override.
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "ja")

	if err := Handoff(result.RunBinary, "cn"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || gotDest != dest {
		t.Fatalf("first handoff: calls=%d dest=%q", calls, gotDest)
	}
	assertHandoffInvocation(t, dest, "cn", gotArgv, gotEnv)

	// Re-install from the destination itself (same file); handoff must still run.
	same, err := performForTest(Request{CopyBinary: true, Source: dest})
	if err != nil {
		t.Fatal(err)
	}
	calls = 0
	gotArgv, gotEnv = nil, nil
	if err := Handoff(same.RunBinary, "en"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || gotDest != dest {
		t.Fatalf("same-file handoff: calls=%d dest=%q", calls, gotDest)
	}
	assertHandoffInvocation(t, dest, "en", gotArgv, gotEnv)
}

func TestWizardDefaultKeepsJapanese(t *testing.T) {
	setupInstallHome(t)
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv(config.EnvLang, "ja_JP.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	lang := config.ResolveLanguage()
	if lang != "ja" {
		t.Fatalf("ResolveLanguage=%q", lang)
	}
	if !supportedLanguage(lang) {
		t.Fatal("wizard must accept ja as a default language")
	}
}

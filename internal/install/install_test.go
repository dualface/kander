package install

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/rules"
)

func setupInstallHome(t *testing.T) string {
	t.Helper()
	home := testkit.IsolatedHome(t)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(config.EnvLangCLI, "")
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
	testassert.NoErr(t, os.WriteFile(path, script, 0o755))
	return path
}

func initGitRepo(t *testing.T, path string) string {
	t.Helper()
	return testkit.InitGitRepo(t, testkit.WithDir(path), testkit.WithInitialCommit())
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if len(args) >= 2 && args[0] == "-C" && args[1] == dir {
		args = args[2:]
	}
	testkit.RunGit(t, dir, args...)
}

func TestPerformGlobalInstall(t *testing.T) {
	home := setupInstallHome(t)
	src := stubBinary(t)
	result, err := performForTest(Request{CopyBinary: true, Source: src})
	testassert.NoErr(t, err)
	dest := filepath.Join(home, ".local", "bin", binaryName())
	testassert.Eq(t, result.DestBinary, dest, "dest=%s", result.DestBinary)
	got, err := os.ReadFile(dest)
	testassert.NoErr(t, err)
	want, _ := os.ReadFile(src)
	testassert.True(t, bytes.Equal(got, want), "binary mismatch")
	st, err := os.Stat(dest)
	testassert.False(t, err != nil || (runtime.GOOS != "windows" && st.Mode()&0o111 == 0), "not executable: %v", err)
	names := rules.Names()
	testassert.False(t, len(names) < 14, "names=%v", names)
	for _, name := range names {
		data, err := rules.File(name)
		testassert.NoErr(t, err)
		got, err := os.ReadFile(filepath.Join(home, ".agents", "kander", filepath.FromSlash(name)))
		testassert.False(t, err != nil || !bytes.Equal(got, data), "%s mismatch: %v", name, err)
	}
	if _, err := os.Lstat(filepath.Join(home, ".agents", "kander", "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("AGENTS.md entry must not be created: %v", err)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(home, ".local", "share", "kander"))))
}

func TestPerformPreservesExistingAgentsEntry(t *testing.T) {
	home := setupInstallHome(t)
	agents := filepath.Join(home, ".agents", "kander", "AGENTS.md")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(agents), 0o755))
	testassert.NoErr(t, os.WriteFile(agents, []byte("local-rules\n"), 0o644))
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})))
	got, _ := os.ReadFile(agents)
	testassert.Eq(t, string(got), "local-rules\n", "got %q", got)
}

func TestPerformRemovesInstallerAgentsEntryCopy(t *testing.T) {
	home := setupInstallHome(t)
	agents := filepath.Join(home, ".agents", "kander", "AGENTS.md")
	official, err := rules.File("KANDER-AGENTS.md")
	testassert.NoErr(t, err)
	testassert.NoErr(t, // The Windows hard-link fallback of earlier installers is indistinguishable from a copy.
		os.MkdirAll(filepath.Dir(agents), 0o755))
	testassert.NoErr(t, os.WriteFile(agents, official, 0o644))
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})))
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
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(agents), 0o755))
	testassert.NoErr(t, os.WriteFile(agents, stale, 0o644))
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})))
	if _, err := os.Lstat(agents); !os.IsNotExist(err) {
		t.Fatalf("stale official copy must be removed: %v", err)
	}
}

func TestPerformRemovesInstallerAgentsEntrySymlink(t *testing.T) {
	home := setupInstallHome(t)
	agents := filepath.Join(home, ".agents", "kander", "AGENTS.md")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(agents), 0o755))
	if err := os.Symlink("KANDER-AGENTS.md", agents); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})))
	if _, err := os.Lstat(agents); !os.IsNotExist(err) {
		t.Fatalf("installer symlink must be removed: %v", err)
	}
}

func TestPerformKeepsLegacyByDefault(t *testing.T) {
	home := setupInstallHome(t)
	bin := filepath.Join(home, ".local", "bin")
	testassert.NoErr(t, os.MkdirAll(bin, 0o755))
	for _, name := range []string{"onevoke", "kanban"} {
		testassert.NoErr(t, os.WriteFile(filepath.Join(bin, name), []byte("legacy\n"), 0o755))
	}
	result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.NoErr(t, err)
	testassert.False(t, len(result.Legacy) < 2 || result.LegacyRemoved, "legacy=%v removed=%v", result.Legacy, result.LegacyRemoved)
	for _, name := range []string{"onevoke", "kanban"} {
		got, _ := os.ReadFile(filepath.Join(bin, name))
		testassert.Eq(t, string(got), "legacy\n", "%s mutated", name)
	}
}

func TestPerformRemovesLegacyAfterConfirm(t *testing.T) {
	home := setupInstallHome(t)
	bin := filepath.Join(home, ".local", "bin")
	testassert.NoErr(t, os.MkdirAll(bin, 0o755))
	testassert.NoErr(t, os.WriteFile(filepath.Join(bin, "onevoke"), []byte("legacy\n"), 0o755))
	result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t), DeleteLegacy: true})
	testassert.NoErr(t, err)
	testassert.True(t, result.LegacyRemoved, "expected removal")
	if _, err := os.Stat(filepath.Join(bin, "onevoke")); !os.IsNotExist(err) {
		t.Fatal("legacy remains")
	}
}

func TestPerformRejectsLegacyDirectory(t *testing.T) {
	home := setupInstallHome(t)
	testassert.NoErr(t, os.MkdirAll(filepath.Join(home, ".local", "bin", "onevoke"), 0o755))
	_, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.ErrContains(t, err, "onevoke")
}

func TestRepairRulesRejectsDirectoryTarget(t *testing.T) {
	home := setupInstallHome(t)
	blocked := filepath.Join(home, ".agents", "kander", "KANDER-AGENTS.md")
	testassert.NoErr(t, os.MkdirAll(blocked, 0o755))
	_, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.ErrContains(t, err, blocked)
}

func TestPerformRejectsSourceSymlink(t *testing.T) {
	setupInstallHome(t)
	real := stubBinary(t)
	link := filepath.Join(t.TempDir(), "linked-"+binaryName())
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	_, err := performForTest(Request{CopyBinary: true, Source: link})
	testassert.Err(t, err, "expected symlink reject")
}

func TestPerformCleansGlobalInjectionAndWritesNoRulesFile(t *testing.T) {
	home := setupInstallHome(t)
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	writeIntegrateFile(t, claude, "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(home, ".codex"), 0o755))
	for i := 0; i < 2; i++ {
		result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
		testassert.NoErr(t, err)
		testassert.False(t, result.LegacyCleanup.Err != nil || result.LegacyCleanup.Changed() != (i == 0), "run %d cleanup=%+v", i, result.LegacyCleanup)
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
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: src})))
	dest := filepath.Join(home, ".local", "bin", binaryName())
	result, err := performForTest(Request{CopyBinary: true, Source: dest})
	testassert.NoErr(t, err)
	testassert.False(t, result.Copied, "expected skip")
}

func TestRepairRulesLeavesModifiedFile(t *testing.T) {
	home := setupInstallHome(t)
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})))
	edited := filepath.Join(home, ".agents", "kander", "KANDER-CODE-RULES.md")
	testassert.NoErr(t, os.WriteFile(edited, []byte("edited locally\n"), 0o644))
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	report, err := InspectRules(paths)
	testassert.NoErr(t, err)
	testassert.False(t, len(report.Modified) != 1 || report.Modified[0] != "KANDER-CODE-RULES.md", "modified=%v", report.Modified)
	testassert.NoErr(t, os.Remove(filepath.Join(home, ".agents", "kander", "KANDER-AGENTS.md")))
	repair, err := RepairRules(paths)
	testassert.NoErr(t, err)
	testassert.False(t, len(repair.Rewritten) != 1 || repair.Rewritten[0] != "KANDER-AGENTS.md", "rewritten=%v", repair.Rewritten)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(home, ".agents", "kander", "KANDER-AGENTS.md"))))
	got, _ := os.ReadFile(edited)
	testassert.Eq(t, string(got), "edited locally\n", "overwrote modified file: %q", got)
	// A second repair must be silent: nothing left to rewrite.
	again, err := RepairRules(paths)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(again.Rewritten), 0, "second repair rewrote %v", again.Rewritten)
}

func TestRepairRulesUpgradesUnstampedOfficial(t *testing.T) {
	home := setupInstallHome(t)
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})))
	agents := filepath.Join(home, ".agents", "kander")
	testassert.NoErr(t, os.Remove(filepath.Join(agents, stateFileName)))
	legacy, err := os.ReadFile("testdata/legacy-KANDER-BASE-RULES.md")
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(agents, "KANDER-BASE-RULES.md"), legacy, 0o644))
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	report, err := InspectRules(paths)
	testassert.NoErr(t, err)
	testassert.False(t, len(report.Outdated) != 1 || report.Outdated[0] != "KANDER-BASE-RULES.md", "outdated=%v modified=%v", report.Outdated, report.Modified)
	repair, err := RepairRules(paths)
	testassert.NoErr(t, err)
	testassert.False(t, len(repair.Rewritten) != 1 || repair.Rewritten[0] != "KANDER-BASE-RULES.md", "rewritten=%v", repair.Rewritten)
	want, err := rules.File("KANDER-BASE-RULES.md")
	testassert.NoErr(t, err)
	got, err := os.ReadFile(filepath.Join(agents, "KANDER-BASE-RULES.md"))
	testassert.NoErr(t, err)
	testassert.True(t, bytes.Equal(got, want), "did not upgrade official unstamped rule")
	state, err := loadRulesState(paths)
	testassert.NoErr(t, err)
	if len(state.Files) != len(rules.Names()) {
		t.Fatalf("stamp files=%d", len(state.Files))
	}
}

func TestRepairRulesBootstrapsStampWhenCurrent(t *testing.T) {
	home := setupInstallHome(t)
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})))
	testassert.NoErr(t, os.Remove(filepath.Join(home, ".agents", "kander", stateFileName)))
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	report, err := InspectRules(paths)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(report.Missing)+len(report.Outdated)+len(report.Modified), 0, "%+v", report)
	repair, err := RepairRules(paths)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(repair.Rewritten), 0, "rewrote converged rules: %v", repair.Rewritten)
	state, err := loadRulesState(paths)
	testassert.NoErr(t, err)
	if len(state.Files) != len(rules.Names()) {
		t.Fatalf("stamp files=%d", len(state.Files))
	}
}

func TestPerformDoesNotCreateConfig(t *testing.T) {
	setupInstallHome(t)
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})))
	exists, err := config.Exists()
	testassert.False(t, err != nil || exists, "exists=%v err=%v", exists, err)
}

func TestGlobalSymlinkRuleIsNotFalseStamped(t *testing.T) {
	home := setupInstallHome(t)
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})))
	dest := filepath.Join(home, ".agents", "kander", "KANDER-CODE-RULES.md")
	target := filepath.Join(home, "dotfiles", "KANDER-CODE-RULES.md")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(target), 0o755))
	testassert.NoErr(t, os.WriteFile(target, []byte("dotfiles copy\n"), 0o644))
	testassert.NoErr(t, os.Remove(dest))
	if err := os.Symlink(target, dest); err != nil {
		t.Skip(err)
	}
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})))
	got, err := os.ReadFile(dest)
	testassert.False(t, err != nil || string(got) != "dotfiles copy\n", "symlink target changed: %q %v", got, err)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	report, err := InspectRules(paths)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(report.Outdated), 0, "outdated=%v", report.Outdated)
	found := false
	for _, name := range report.Modified {
		if name == "KANDER-CODE-RULES.md" {
			found = true
		}
	}
	testassert.True(t, found, "modified=%v", report.Modified)
}

func TestWriteBinaryBusyRenameAside(t *testing.T) {
	home := setupInstallHome(t)
	dest := filepath.Join(home, ".local", "bin", binaryName())
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(dest), 0o755))
	testassert.NoErr(t, os.WriteFile(dest, []byte("old"), 0o755))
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
	testassert.NoErr(t, writeBinary(dest, []byte("new-bytes")))
	got, err := os.ReadFile(dest)
	testassert.False(t, err != nil || string(got) != "new-bytes", "dest=%q err=%v", got, err)
	aside, err := os.ReadFile(dest + ".old")
	testassert.False(t, err != nil || string(aside) != "old", "aside=%q err=%v", aside, err)
}

// A busy target renamed aside comes back to its path when writing the replacement fails, so
// the install never leaves the entry missing.
func TestWriteBinaryRestoresBusyOriginalAfterReplacementFailure(t *testing.T) {
	home := setupInstallHome(t)
	dest := filepath.Join(home, "kander")
	testassert.NoErr(t, os.WriteFile(dest, []byte("old"), 0o755))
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
	testassert.Err(t, writeBinary(dest, []byte("new")), "expected replacement failure")
	got, err := os.ReadFile(dest)
	testassert.False(t, err != nil || string(got) != "old", "restored=%q err=%v", got, err)
}

func TestHandoffStartsTheInstalledEntry(t *testing.T) {
	home := setupInstallHome(t)
	src := stubBinary(t)
	result, err := performForTest(Request{CopyBinary: true, Source: src})
	testassert.NoErr(t, err)
	dest := filepath.Join(home, ".local", "bin", binaryName())
	testassert.Eq(t, result.DestBinary, dest, "dest=%s", result.DestBinary)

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
	testassert.NoErr(t, Handoff(result.RunBinary, "cn"))
	testassert.False(t, calls != 1 || gotDest != dest, "first handoff: calls=%d dest=%q", calls, gotDest)
	assertHandoffInvocation(t, dest, "cn", gotArgv, gotEnv)

	// Re-install from the destination itself (same file); handoff must still run.
	same, err := performForTest(Request{CopyBinary: true, Source: dest})
	testassert.NoErr(t, err)
	calls = 0
	gotArgv, gotEnv = nil, nil
	testassert.NoErr(t, Handoff(same.RunBinary, "en"))
	testassert.False(t, calls != 1 || gotDest != dest, "same-file handoff: calls=%d dest=%q", calls, gotDest)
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
	testassert.Eq(t, lang, "ja", "ResolveLanguage=%q", lang)
	testassert.True(t, supportedLanguage(lang), "wizard must accept ja as a default language")
}

// testInstall is a binary installation plus the rules and the legacy cleanup that the install
// steps of internal/menu add after it.
type testInstall struct {
	Result
	LegacyCleanup LegacyCleanup
}

// performForTest is the fixture of the tests that need an installed rules root: Perform, then
// the rules repair and the legacy cleanup the install steps run.
func performForTest(req Request) (testInstall, error) {
	result, err := Perform(req)
	out := testInstall{Result: result}
	if err != nil {
		return out, err
	}
	if _, err := RepairRules(result.Paths); err != nil {
		return out, err
	}
	out.LegacyCleanup = CleanLegacy(result.Paths)
	return out, nil
}

func TestLooksLikeModule(t *testing.T) {
	tests := []struct {
		name      string
		firstLine string
		want      bool
	}{
		{name: "Kander v2", firstLine: "module github.com/dualface/kander/v2", want: true},
		{name: "unrelated module", firstLine: "module example.com/other", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(tt.firstLine+"\n\ngo 1.25.0\n"), 0o600))
			if got := looksLikeModule(dir); got != tt.want {
				t.Errorf("looksLikeModule with first line %q = %t, want %t", tt.firstLine, got, tt.want)
			}
		})
	}
}

func TestInstallIgnoresObsoleteServerSibling(t *testing.T) {
	setupInstallHome(t)
	source := stubBinary(t)
	obsolete := filepath.Join(filepath.Dir(source), componentBinaryName("kander-server"))
	testassert.
		// A directory at the obsolete name used to fail companion preflight.
		NoErr(t, os.Mkdir(obsolete, 0700))
	result, err := performForTest(Request{CopyBinary: true, Source: source})
	testassert.NoErr(t, err)
	if _, err := os.Lstat(filepath.Join(result.Paths.BinDir, componentBinaryName("kander-server"))); !os.IsNotExist(err) {
		t.Fatalf("installer copied obsolete component: %v", err)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(result.DestBinary)))
}

// RemoveStartupState removes only the startup version file of earlier releases; a missing file is
// not an error.
func TestRemoveStartupState(t *testing.T) {
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	state := filepath.Join(paths.RulesDir, startupStateFileName)
	other := filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")
	for _, path := range []string{state, other} {
		testassert.NoErr(t, os.WriteFile(path, []byte("{}"), 0o644))
	}
	testassert.NoErr(t, testassert.ErrOf(RemoveStartupState(paths)))
	if _, err := os.Lstat(state); !os.IsNotExist(err) {
		t.Fatalf("startup file stays: %v", err)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(other)), "another file was removed")
	testassert.NoErr(t, testassert.ErrOf(RemoveStartupState(paths)), "missing file")
}

func setRunningExecutable(t *testing.T, path string) {
	t.Helper()
	old := lookupExecutable
	lookupExecutable = func() (string, error) { return path, nil }
	t.Cleanup(func() { lookupExecutable = old })
}

// The running binary is the global entry when both resolve to one file: the copied entry, or a
// Cellar binary that the Homebrew bin link on PATH points at. Another binary is not, and a host
// without a global entry has none to be.
func TestRunningFromGlobalEntry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew links and executable bits are POSIX")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	isolateHostHomebrew(t)
	useBrewLookup(t)

	prefix := t.TempDir()
	cellarDir := filepath.Join(prefix, "Cellar", "kander", "2.0.0", "bin")
	testassert.NoErr(t, os.MkdirAll(cellarDir, 0o755))
	cellar := writeFakeKander(t, cellarDir)
	brewBin := filepath.Join(prefix, "bin")
	testassert.NoErr(t, os.MkdirAll(brewBin, 0o755))
	testassert.NoErr(t, os.Symlink(cellar, filepath.Join(brewBin, "kander")))
	t.Setenv("PATH", brewBin)
	setRunningExecutable(t, cellar)
	if global, err := RunningFromGlobalEntry(); err != nil || !global {
		t.Fatalf("Homebrew Cellar binary: %v %v", global, err)
	}

	dev := writeFakeKander(t, t.TempDir())
	setRunningExecutable(t, dev)
	if global, err := RunningFromGlobalEntry(); err != nil || global {
		t.Fatalf("development build: %v %v", global, err)
	}

	direct := filepath.Join(home, ".local", "bin")
	testassert.NoErr(t, os.MkdirAll(direct, 0o755))
	copied := writeFakeKander(t, direct)
	t.Setenv("PATH", direct)
	setRunningExecutable(t, copied)
	if global, err := RunningFromGlobalEntry(); err != nil || !global {
		t.Fatalf("copied entry: %v %v", global, err)
	}
	testassert.NoErr(t, os.Remove(copied))
	t.Setenv("PATH", "")
	setRunningExecutable(t, dev)
	if global, err := RunningFromGlobalEntry(); err != nil || global {
		t.Fatalf("no global entry: %v %v", global, err)
	}
}

func TestInstallDoesNotImportTUI(t *testing.T) {
	cmd := exec.Command("go", "list", "-f", "{{join .Deps \"\\n\"}}", ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for _, dep := range strings.Split(string(out), "\n") {
		testassert.False(t, strings.HasSuffix(dep, "/internal/tui"), "internal/install depends on internal/tui: %s", dep)
	}
}

func TestParseCopyAnswer(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"y", true},
		{"Y", true},
		{" yes ", true},
		{"YES", true},
		{"n", false},
		{"N", false},
		{"no", false},
		{"", false},
		{"maybe", false},
		{"yep", false},
	} {
		testassert.Eq(t, parseCopyAnswer(tc.in), tc.want, "parseCopyAnswer(%q)", tc.in)
	}
}

func TestRunCopyYesNoLineInput(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	previousIn, previousOut := copyPromptIn, copyPromptOut
	t.Cleanup(func() { copyPromptIn, copyPromptOut = previousIn, previousOut })
	check := pathCheck{Current: "/tmp/kander"}
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"y\n", true},
		{"yes\n", true},
		{"n\n", false},
		{"\n", false},
		{"", false},
		{"nope\n", false},
	} {
		var out strings.Builder
		copyPromptIn = strings.NewReader(tc.in)
		copyPromptOut = &out
		got, err := runCopyYesNo(check, "/home/user/.local/bin/kander")
		testassert.False(t, err != nil || got != tc.want, "in=%q got=%v err=%v", tc.in, got, err)
		text := out.String()
		testassert.False(t, !strings.Contains(text, config.Text("install.copy_question")) || !strings.Contains(text, config.Text("install.copy_yn")), "prompt missing question or y/n: %s", text)
	}
}

func TestRunCopyYesNoEOFIsDecline(t *testing.T) {
	previousIn, previousOut := copyPromptIn, copyPromptOut
	t.Cleanup(func() { copyPromptIn, copyPromptOut = previousIn, previousOut })
	copyPromptIn = strings.NewReader("")
	copyPromptOut = io.Discard
	got, err := runCopyYesNo(pathCheck{Current: "cur"}, "dest")
	testassert.False(t, err != nil || got, "got=%v err=%v", got, err)
}

// assertHandoffInvocation checks that the installed binary starts without a
// --lang override and with exactly one KANDER_LANG default for the wizard language.
func assertHandoffInvocation(t *testing.T, dest, lang string, argv, env []string) {
	t.Helper()
	testassert.True(t, slices.Equal(argv, []string{dest}), "handoff argv=%q want only %q", argv, dest)
	var langEntries []string
	for _, entry := range env {
		testassert.False(t, strings.HasPrefix(entry, config.EnvLangCLI+"="), "handoff env keeps %s: %v", config.EnvLangCLI, env)
		if strings.HasPrefix(entry, config.EnvLang+"=") {
			langEntries = append(langEntries, entry)
		}
	}
	if want := []string{config.EnvLang + "=" + lang}; !slices.Equal(langEntries, want) {
		t.Fatalf("handoff %s entries=%q want %q", config.EnvLang, langEntries, want)
	}
	testassert.True(t, slices.Contains(env, EnvPostInstall+"=1"), "missing %s in env: %v", EnvPostInstall, env)
}

// TestHandoffLanguageLetsConfigLanguageWin replays the handed-off process from
// the argv and environment launchInstalled passes, so a reintroduced --lang
// would pin the install language above the config language again.
func TestHandoffLanguageLetsConfigLanguageWin(t *testing.T) {
	setupInstallHome(t)
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		t.Setenv(name, "")
	}
	var gotArgv, gotEnv []string
	handoff = func(_ string, argv, env []string) error {
		gotArgv, gotEnv = argv, env
		return nil
	}
	t.Cleanup(func() { handoff = defaultHandoff })
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	testassert.NoErr(t, launchInstalled("kander", "ja"))

	for _, entry := range gotEnv {
		name, value, _ := strings.Cut(entry, "=")
		t.Setenv(name, value)
	}
	// Startup applies argv the same way cli.Run does.
	config.ApplyLanguageArgument(gotArgv)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	testassert.Eq(t, config.ResolveLanguage(), "ja", "without a config language ResolveLanguage")
	config.BindConfigLanguage(&config.Config{Language: "en"})
	testassert.Eq(t, config.ResolveLanguage(), "en", "with config language en ResolveLanguage")
}

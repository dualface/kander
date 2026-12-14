package install

import (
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
	script := "#!/bin/sh\necho stub\n"
	if runtime.GOOS == "windows" {
		script = "stub"
	}
	return testkit.WriteExecutable(t, t.TempDir(), binaryName(), script)
}

func initGitRepo(t *testing.T, path string) string {
	t.Helper()
	return testkit.InitGitRepo(t, testkit.WithDir(path), testkit.WithInitialCommit())
}

func mustPerform(t *testing.T, req Request) testInstall {
	t.Helper()
	res, err := performForTest(req)
	return testassert.Must(t, res, err)
}

func mustGlobalPaths(t *testing.T) config.InstallPaths {
	t.Helper()
	paths, err := config.GlobalInstallPaths()
	return testassert.Must(t, paths, err)
}

func mustEnsureRef(t *testing.T, agent string, project ProjectRules) IntegrationOutcome {
	t.Helper()
	out, err := EnsureProjectReference(agent, project)
	return testassert.Must(t, out, err)
}

func mustInspectRules(t *testing.T, paths config.InstallPaths) RulesReport {
	t.Helper()
	r, err := InspectRules(paths)
	return testassert.Must(t, r, err)
}

func mustRepairRules(t *testing.T, paths config.InstallPaths) RulesRepair {
	t.Helper()
	r, err := RepairRules(paths)
	return testassert.Must(t, r, err)
}

func mustReplaceModified(t *testing.T, paths config.InstallPaths, names ...string) ModifiedRulesResult {
	t.Helper()
	r, err := ReplaceModifiedRules(paths, names)
	return testassert.Must(t, r, err)
}

func mustRuleFile(t *testing.T, name string) string {
	t.Helper()
	data, err := rules.File(name)
	return string(testassert.Must(t, data, err))
}

func mustGlobalEntry(t *testing.T) string {
	t.Helper()
	entry, err := GlobalEntry()
	return testassert.Must(t, entry, err)
}

func mustRunningFromGlobalEntry(t *testing.T) bool {
	t.Helper()
	ok, err := RunningFromGlobalEntry()
	return testassert.Must(t, ok, err)
}

func mustInspectPiExtension(t *testing.T, paths config.InstallPaths) ExtensionOutcome {
	t.Helper()
	r, err := inspectPiExtension(paths)
	return testassert.Must(t, r, err)
}

func mustEvalSymlinks(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	return testassert.Must(t, resolved, err)
}

func assertNotExist(t *testing.T, path string, msg ...any) {
	t.Helper()
	if len(msg) == 0 {
		msg = []any{"%s should not exist", path}
	}
	testassert.ErrIs(t, testassert.ErrOf(os.Lstat(path)), os.ErrNotExist, msg...)
}

func assertDir(t *testing.T, path string, msg ...any) {
	t.Helper()
	info, err := os.Stat(path)
	testassert.NoErr(t, err, msg...)
	testassert.True(t, info.IsDir(), msg...)
}

func assertSymlink(t *testing.T, path string, msg ...any) {
	t.Helper()
	info, err := os.Lstat(path)
	testassert.NoErr(t, err, msg...)
	testassert.True(t, info.Mode()&os.ModeSymlink != 0, msg...)
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(link), 0o755))
	testassert.NoErr(t, os.Symlink(target, link))
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(link), 0o755))
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
}

func TestPerformGlobalInstall(t *testing.T) {
	home := setupInstallHome(t)
	src := stubBinary(t)
	result := mustPerform(t, Request{CopyBinary: true, Source: src})
	dest := filepath.Join(home, ".local", "bin", binaryName())
	testassert.Eq(t, result.DestBinary, dest, "dest=%s", result.DestBinary)
	testassert.Eq(t, testkit.ReadFile(t, dest), testkit.ReadFile(t, src), "binary mismatch")
	st, err := os.Stat(dest)
	testassert.NoErr(t, err)
	testassert.False(t, runtime.GOOS != "windows" && st.Mode()&0o111 == 0, "not executable")
	names := rules.Names()
	testassert.False(t, len(names) < 14, "names=%v", names)
	for _, name := range names {
		got := testkit.ReadFile(t, filepath.Join(home, ".agents", "kander", filepath.FromSlash(name)))
		testassert.Eq(t, got, mustRuleFile(t, name), "%s mismatch", name)
	}
	assertNotExist(t, filepath.Join(home, ".agents", "kander", "AGENTS.md"), "AGENTS.md entry must not be created")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(home, ".local", "share", "kander"))))
}

func TestPerformAgentsEntryHandling(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, agents string)
		want  string // non-empty means the file stays with this content; empty means removed
	}{
		{"preserves local", func(t *testing.T, agents string) { testkit.WriteFile(t, agents, "local-rules\n") }, "local-rules\n"},
		{"removes current official copy", func(t *testing.T, agents string) {
			// The Windows hard-link fallback of earlier installers is indistinguishable from a copy.
			testkit.WriteFile(t, agents, mustRuleFile(t, "KANDER-AGENTS.md"))
		}, ""},
		{"removes previous official copy", func(t *testing.T, agents string) {
			stale := "# Stale official KANDER-AGENTS.md from an older release\n"
			original := previousOfficialHashes["KANDER-AGENTS.md"]
			previousOfficialHashes["KANDER-AGENTS.md"] = append(slices.Clone(original), fileHash([]byte(stale)))
			t.Cleanup(func() { previousOfficialHashes["KANDER-AGENTS.md"] = original })
			testkit.WriteFile(t, agents, stale)
		}, ""},
		{"removes installer symlink", func(t *testing.T, agents string) { symlinkOrSkip(t, "KANDER-AGENTS.md", agents) }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := setupInstallHome(t)
			agents := filepath.Join(home, ".agents", "kander", "AGENTS.md")
			tc.setup(t, agents)
			mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
			if tc.want == "" {
				assertNotExist(t, agents, "agents entry must be removed")
				return
			}
			testassert.Eq(t, testkit.ReadFile(t, agents), tc.want)
		})
	}
}

func TestPerformLegacyBinaries(t *testing.T) {
	t.Run("keeps by default", func(t *testing.T) {
		home := setupInstallHome(t)
		bin := filepath.Join(home, ".local", "bin")
		testassert.NoErr(t, os.MkdirAll(bin, 0o755))
		for _, name := range []string{"onevoke", "kanban"} {
			testassert.NoErr(t, os.WriteFile(filepath.Join(bin, name), []byte("legacy\n"), 0o755))
		}
		result := mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
		testassert.False(t, len(result.Legacy) < 2 || result.LegacyRemoved, "legacy=%v removed=%v", result.Legacy, result.LegacyRemoved)
		for _, name := range []string{"onevoke", "kanban"} {
			testassert.Eq(t, testkit.ReadFile(t, filepath.Join(bin, name)), "legacy\n", "%s mutated", name)
		}
	})
	t.Run("removes after confirm", func(t *testing.T) {
		home := setupInstallHome(t)
		bin := filepath.Join(home, ".local", "bin")
		testassert.NoErr(t, os.MkdirAll(bin, 0o755))
		testassert.NoErr(t, os.WriteFile(filepath.Join(bin, "onevoke"), []byte("legacy\n"), 0o755))
		result := mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t), DeleteLegacy: true})
		testassert.True(t, result.LegacyRemoved, "expected removal")
		assertNotExist(t, filepath.Join(bin, "onevoke"), "legacy remains")
	})
	t.Run("rejects directory", func(t *testing.T) {
		home := setupInstallHome(t)
		testassert.NoErr(t, os.MkdirAll(filepath.Join(home, ".local", "bin", "onevoke"), 0o755))
		testassert.ErrContains(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})), "onevoke")
	})
}

func TestRepairRulesRejectsDirectoryTarget(t *testing.T) {
	home := setupInstallHome(t)
	blocked := filepath.Join(home, ".agents", "kander", "KANDER-AGENTS.md")
	testassert.NoErr(t, os.MkdirAll(blocked, 0o755))
	testassert.ErrContains(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})), blocked)
}

func TestPerformRejectsSourceSymlink(t *testing.T) {
	setupInstallHome(t)
	link := filepath.Join(t.TempDir(), "linked-"+binaryName())
	symlinkOrSkip(t, stubBinary(t), link)
	testassert.Err(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: link})), "expected symlink reject")
}

func TestPerformCleansGlobalInjectionAndWritesNoRulesFile(t *testing.T) {
	home := setupInstallHome(t)
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	testkit.WriteFile(t, claude, "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(home, ".codex"), 0o755))
	for i := range 2 {
		result := mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
		testassert.False(t, result.LegacyCleanup.Err != nil || result.LegacyCleanup.Changed() != (i == 0), "run %d cleanup=%+v", i, result.LegacyCleanup)
	}
	testassert.Eq(t, testkit.ReadFile(t, claude), "# Mine\n", "CLAUDE.md")
	assertNotExist(t, filepath.Join(home, ".codex", "AGENTS.md"), "install wrote a global rules file")
	assertNotExist(t, filepath.Join(home, ".cursor"), "install created a directory for an absent agent")
}

func TestPerformSkipsSelfCopy(t *testing.T) {
	home := setupInstallHome(t)
	mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
	result := mustPerform(t, Request{CopyBinary: true, Source: filepath.Join(home, ".local", "bin", binaryName())})
	testassert.False(t, result.Copied, "expected skip")
}

func TestRepairRulesLeavesModifiedFile(t *testing.T) {
	home := setupInstallHome(t)
	mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
	edited := filepath.Join(home, ".agents", "kander", "KANDER-CODE-RULES.md")
	testkit.WriteFile(t, edited, "edited locally\n")
	paths := mustGlobalPaths(t)
	testassert.DeepEq(t, mustInspectRules(t, paths).Modified, []string{"KANDER-CODE-RULES.md"})
	testassert.NoErr(t, os.Remove(filepath.Join(home, ".agents", "kander", "KANDER-AGENTS.md")))
	testassert.DeepEq(t, mustRepairRules(t, paths).Rewritten, []string{"KANDER-AGENTS.md"})
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(home, ".agents", "kander", "KANDER-AGENTS.md"))))
	testassert.Eq(t, testkit.ReadFile(t, edited), "edited locally\n", "overwrote modified file")
	// A second repair must be silent: nothing left to rewrite.
	testassert.Len(t, mustRepairRules(t, paths).Rewritten, 0, "second repair rewrote files")
}

func TestRepairRulesUpgradesUnstampedOfficial(t *testing.T) {
	home := setupInstallHome(t)
	mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
	agents := filepath.Join(home, ".agents", "kander")
	testassert.NoErr(t, os.Remove(filepath.Join(agents, stateFileName)))
	testkit.WriteFile(t, filepath.Join(agents, "KANDER-BASE-RULES.md"), testkit.ReadFile(t, "testdata/legacy-KANDER-BASE-RULES.md"))
	paths := mustGlobalPaths(t)
	report := mustInspectRules(t, paths)
	testassert.DeepEq(t, report.Outdated, []string{"KANDER-BASE-RULES.md"}, "modified=%v", report.Modified)
	testassert.DeepEq(t, mustRepairRules(t, paths).Rewritten, []string{"KANDER-BASE-RULES.md"})
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(agents, "KANDER-BASE-RULES.md")), mustRuleFile(t, "KANDER-BASE-RULES.md"), "did not upgrade official unstamped rule")
	state, err := loadRulesState(paths)
	testassert.NoErr(t, err)
	testassert.MapLen(t, state.Files, len(rules.Names()))
}

func TestRepairRulesBootstrapsStampWhenCurrent(t *testing.T) {
	home := setupInstallHome(t)
	mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.NoErr(t, os.Remove(filepath.Join(home, ".agents", "kander", stateFileName)))
	paths := mustGlobalPaths(t)
	report := mustInspectRules(t, paths)
	testassert.Eq(t, len(report.Missing)+len(report.Outdated)+len(report.Modified), 0, "%+v", report)
	testassert.Len(t, mustRepairRules(t, paths).Rewritten, 0, "rewrote converged rules")
	state, err := loadRulesState(paths)
	testassert.NoErr(t, err)
	testassert.MapLen(t, state.Files, len(rules.Names()))
}

func TestPerformDoesNotCreateConfig(t *testing.T) {
	setupInstallHome(t)
	mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
	exists, err := config.Exists()
	testassert.False(t, err != nil || exists, "exists=%v err=%v", exists, err)
}

func TestGlobalSymlinkRuleIsNotFalseStamped(t *testing.T) {
	home := setupInstallHome(t)
	mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
	dest := filepath.Join(home, ".agents", "kander", "KANDER-CODE-RULES.md")
	target := filepath.Join(home, "dotfiles", "KANDER-CODE-RULES.md")
	testkit.WriteFile(t, target, "dotfiles copy\n")
	testassert.NoErr(t, os.Remove(dest))
	symlinkOrSkip(t, target, dest)
	mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.Eq(t, testkit.ReadFile(t, dest), "dotfiles copy\n", "symlink target changed")
	report := mustInspectRules(t, mustGlobalPaths(t))
	testassert.Len(t, report.Outdated, 0)
	testassert.True(t, slices.Contains(report.Modified, "KANDER-CODE-RULES.md"), "modified=%v", report.Modified)
}

func TestWriteBinaryBusyRenameAside(t *testing.T) {
	// Also covers restoring the busy original when writing the replacement fails, so
	// the install never leaves the entry missing.
	for _, tc := range []struct {
		name     string
		failNext bool
	}{
		{"succeeds", false},
		{"restores original on replacement failure", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := setupInstallHome(t)
			dest := testkit.WriteExecutable(t, filepath.Join(home, ".local", "bin"), binaryName(), "old")
			origAside, origBusy, origWrite := asideOnBusy, fileIsBusy, writeExec
			t.Cleanup(func() { asideOnBusy, fileIsBusy, writeExec = origAside, origBusy, origWrite })
			calls := 0
			asideOnBusy = func() bool { return true }
			fileIsBusy = func(error) bool { return true }
			writeExec = func(root, path string, data []byte, replace bool) error {
				calls++
				if calls == 1 {
					return errors.New("sharing violation")
				}
				if tc.failNext {
					return errors.New("write failed")
				}
				return origWrite(root, path, data, replace)
			}
			err := writeBinary(dest, []byte("new-bytes"))
			if tc.failNext {
				testassert.Err(t, err, "expected replacement failure")
				testassert.Eq(t, testkit.ReadFile(t, dest), "old", "restored")
				return
			}
			testassert.NoErr(t, err)
			testassert.Eq(t, testkit.ReadFile(t, dest), "new-bytes")
			testassert.Eq(t, testkit.ReadFile(t, dest+".old"), "old")
		})
	}
}

func TestHandoffStartsTheInstalledEntry(t *testing.T) {
	home := setupInstallHome(t)
	result := mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
	dest := filepath.Join(home, ".local", "bin", binaryName())
	testassert.Eq(t, result.DestBinary, dest)

	var calls int
	var gotDest string
	var gotArgv, gotEnv []string
	handoff = func(path string, argv, env []string) error {
		calls++
		gotDest = path
		gotArgv = slices.Clone(argv)
		gotEnv = slices.Clone(env)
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
	same := mustPerform(t, Request{CopyBinary: true, Source: dest})
	calls, gotArgv, gotEnv = 0, nil, nil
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
	for _, tt := range []struct {
		name, firstLine string
		want            bool
	}{
		{"Kander v2", "module github.com/dualface/kander/v2", true},
		{"unrelated module", "module example.com/other", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			testkit.WriteFile(t, filepath.Join(dir, "go.mod"), tt.firstLine+"\n\ngo 1.25.0\n")
			testassert.CheckEq(t, looksLikeModule(dir), tt.want, "first line %q", tt.firstLine)
		})
	}
}

func TestInstallIgnoresObsoleteServerSibling(t *testing.T) {
	setupInstallHome(t)
	source := stubBinary(t)
	// A directory at the obsolete name used to fail companion preflight.
	testassert.NoErr(t, os.Mkdir(filepath.Join(filepath.Dir(source), componentBinaryName("kander-server")), 0o700))
	result := mustPerform(t, Request{CopyBinary: true, Source: source})
	assertNotExist(t, filepath.Join(result.Paths.BinDir, componentBinaryName("kander-server")), "installer copied obsolete component")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(result.DestBinary)))
}

// RemoveStartupState removes only the startup version file of earlier releases; a missing file is
// not an error.
func TestRemoveStartupState(t *testing.T) {
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	state := filepath.Join(paths.RulesDir, startupStateFileName)
	other := filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")
	for _, path := range []string{state, other} {
		testkit.WriteFile(t, path, "{}")
	}
	testassert.NoErr(t, testassert.ErrOf(RemoveStartupState(paths)))
	assertNotExist(t, state, "startup file stays")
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
	cellar := writeFakeKander(t, filepath.Join(prefix, "Cellar", "kander", "2.0.0", "bin"))
	brewBin := filepath.Join(prefix, "bin")
	mustSymlink(t, cellar, filepath.Join(brewBin, "kander"))
	t.Setenv("PATH", brewBin)
	setRunningExecutable(t, cellar)
	testassert.True(t, mustRunningFromGlobalEntry(t), "Homebrew Cellar binary")

	dev := writeFakeKander(t, t.TempDir())
	setRunningExecutable(t, dev)
	testassert.False(t, mustRunningFromGlobalEntry(t), "development build")

	direct := filepath.Join(home, ".local", "bin")
	copied := writeFakeKander(t, direct)
	t.Setenv("PATH", direct)
	setRunningExecutable(t, copied)
	testassert.True(t, mustRunningFromGlobalEntry(t), "copied entry")

	testassert.NoErr(t, os.Remove(copied))
	t.Setenv("PATH", "")
	setRunningExecutable(t, dev)
	testassert.False(t, mustRunningFromGlobalEntry(t), "no global entry")
}

func TestInstallDoesNotImportTUI(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", "{{join .Deps \"\\n\"}}", ".").CombinedOutput()
	testassert.NoErr(t, err, "go list:\n%s", out)
	for dep := range strings.SplitSeq(string(out), "\n") {
		testassert.False(t, strings.HasSuffix(dep, "/internal/tui"), "internal/install depends on internal/tui: %s", dep)
	}
}

func TestParseCopyAnswer(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"y", true}, {"Y", true}, {" yes ", true}, {"YES", true},
		{"n", false}, {"N", false}, {"no", false}, {"", false}, {"maybe", false}, {"yep", false},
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
		{"y\n", true}, {"yes\n", true}, {"n\n", false}, {"\n", false}, {"", false}, {"nope\n", false},
	} {
		var out strings.Builder
		copyPromptIn, copyPromptOut = strings.NewReader(tc.in), &out
		got, err := runCopyYesNo(check, "/home/user/.local/bin/kander")
		testassert.False(t, err != nil || got != tc.want, "in=%q got=%v err=%v", tc.in, got, err)
		text := out.String()
		testassert.False(t, !strings.Contains(text, config.Text("install.copy_question")) || !strings.Contains(text, config.Text("install.copy_yn")), "prompt missing question or y/n: %s", text)
	}
	// EOF with io.Discard declines cleanly.
	copyPromptIn, copyPromptOut = strings.NewReader(""), io.Discard
	got, err := runCopyYesNo(pathCheck{Current: "cur"}, "dest")
	testassert.False(t, err != nil || got, "EOF must decline: got=%v err=%v", got, err)
}

// assertHandoffInvocation checks that the installed binary starts without a
// --lang override and with exactly one KANDER_LANG default for the wizard language.
func assertHandoffInvocation(t *testing.T, dest, lang string, argv, env []string) {
	t.Helper()
	testassert.DeepEq(t, argv, []string{dest}, "handoff argv")
	var langEntries []string
	for _, entry := range env {
		testassert.False(t, strings.HasPrefix(entry, config.EnvLangCLI+"="), "handoff env keeps %s: %v", config.EnvLangCLI, env)
		if strings.HasPrefix(entry, config.EnvLang+"=") {
			langEntries = append(langEntries, entry)
		}
	}
	testassert.DeepEq(t, langEntries, []string{config.EnvLang + "=" + lang}, "handoff %s entries", config.EnvLang)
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

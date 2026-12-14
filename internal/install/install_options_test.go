package install

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/rules"
)

func mockCurrentBinary(t *testing.T, path string) {
	t.Helper()
	isolateHostHomebrew(t)
	previous := lookupExecutable
	lookupExecutable = func() (string, error) { return path, nil }
	t.Cleanup(func() { lookupExecutable = previous })
}

func TestGlobalInitializationDoesNotCopy(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "old-copy"}[existing], func(t *testing.T) {
			home := setupInstallHome(t)
			source := stubBinary(t)
			mockCurrentBinary(t, source)
			dest := filepath.Join(home, ".local", "bin", binaryName())
			if existing {
				testkit.WriteExecutable(t, filepath.Dir(dest), binaryName(), "old binary")
			}
			result := mustPerform(t, Request{})
			testassert.False(t, result.Copied || result.DestBinary != "" || !sameFile(result.RunBinary, source), "unexpected binary install: %+v", result)
			if existing {
				testassert.Eq(t, testkit.ReadFile(t, dest), "old binary", "old binary changed")
			} else {
				assertNotExist(t, filepath.Dir(dest), "created binary directory")
			}
			for _, name := range rules.Names() {
				testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(result.Paths.RulesDir, filepath.FromSlash(name)))))
			}
			previous := handoff
			calls := 0
			handoff = func(path string, argv, env []string) error {
				calls++
				testassert.True(t, sameFile(path, source), "handoff selected a stale copy: %s", path)
				assertHandoffInvocation(t, path, "en", argv, env)
				return nil
			}
			t.Cleanup(func() { handoff = previous })
			testassert.NoErr(t, Handoff(result.RunBinary, "en"))
			testassert.Eq(t, calls, 1, "handoff calls")
		})
	}
}

func TestStartupCopyIsOptionalAndBinaryOnly(t *testing.T) {
	for _, accept := range []bool{false, true} {
		t.Run(map[bool]string{false: "decline", true: "accept"}[accept], func(t *testing.T) {
			setupInstallHome(t)
			source := stubBinary(t)
			mockCurrentBinary(t, source)
			paths := mustGlobalPaths(t)
			testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
			before := testkit.ReadFile(t, paths.ConfigPath)
			dest := testkit.WriteExecutable(t, paths.BinDir, binaryName(), "old copy")
			t.Setenv("PATH", paths.BinDir)
			previousConfirm, previousHandoff := confirmCopy, handoff
			t.Cleanup(func() { confirmCopy, handoff = previousConfirm, previousHandoff })
			prompts, starts := 0, 0
			confirmCopy = func(check pathCheck, target string) (bool, error) {
				prompts++
				testassert.False(t, check.Matches || check.Found != dest || target != dest, "incorrect confirmation: %+v %s", check, target)
				return accept, nil
			}
			handoff = func(path string, argv, env []string) error {
				starts++
				testassert.Eq(t, path, dest, "handoff=%s", path)
				assertHandoffInvocation(t, path, config.ResolveLanguage(), argv, env)
				return nil
			}
			handled, code := copyForStartup(paths)
			testassert.False(t, handled != accept || code != 0, "handled=%v code=%d", handled, code)
			got := testkit.ReadFile(t, dest)
			if accept {
				testassert.Eq(t, got, testkit.ReadFile(t, source), "copied binary mismatch")
				testassert.Eq(t, starts, 1, "handoff starts")
			} else {
				testassert.Eq(t, got, "old copy", "declining changed the binary")
				testassert.Eq(t, starts, 0, "declining started handoff")
				copyForStartup(paths)
				testassert.Eq(t, prompts, 2, "declining persisted a skip")
			}
			testassert.Eq(t, testkit.ReadFile(t, paths.ConfigPath), before, "binary-only install rewrote config")
			assertNotExist(t, paths.RulesDir, "binary-only install wrote rules")
		})
	}
}

func TestStartupCopyFailureDoesNotHandoff(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "destination-directory", true: "cancel"}[cancel], func(t *testing.T) {
			setupInstallHome(t)
			mockCurrentBinary(t, stubBinary(t))
			t.Setenv("PATH", t.TempDir())
			paths := mustGlobalPaths(t)
			dest := filepath.Join(paths.BinDir, binaryName())
			testassert.NoErr(t, os.MkdirAll(dest, 0o755))
			previousConfirm, previousHandoff := confirmCopy, handoff
			t.Cleanup(func() { confirmCopy, handoff = previousConfirm, previousHandoff })
			confirmCopy = func(pathCheck, string) (bool, error) {
				if cancel {
					return false, errors.New("cancelled")
				}
				return true, nil
			}
			handoff = func(string, []string, []string) error { t.Fatal("handoff after failure"); return nil }
			handled, code := copyForStartup(paths)
			testassert.False(t, !handled || code != 1, "handled=%v code=%d", handled, code)
			assertDir(t, dest, "destination changed")
		})
	}
}

func TestGlobalNoCopyIgnoresBinaryDestinationDirectory(t *testing.T) {
	home := setupInstallHome(t)
	mockCurrentBinary(t, stubBinary(t))
	dest := filepath.Join(home, ".local", "bin", binaryName())
	testassert.NoErr(t, os.MkdirAll(dest, 0o755))
	mustPerform(t, Request{})
	assertDir(t, dest, "destination changed")
}

// codexOverrideSetup prepares a project and returns its AGENTS.md target together with the
// AGENTS.override.md sibling path.
func codexOverrideSetup(t *testing.T) (ProjectRules, string, string) {
	t.Helper()
	project, _ := projectFixture(t)
	return project, filepath.Join(project.Root, "AGENTS.md"), filepath.Join(project.Root, "AGENTS.override.md")
}

func TestEnsureProjectReferenceOverride(t *testing.T) {
	t.Run("writes existing override and is idempotent", func(t *testing.T) {
		project, target, override := codexOverrideSetup(t)
		testkit.WriteFile(t, target, "# Personal rules\n")
		testkit.WriteFile(t, override, "# Override rules\n")
		outcome := mustEnsureRef(t, "codex", project)
		testassert.False(t, outcome.Status != IntegrationUpdated || outcome.Target != target, "main outcome: %+v", outcome)
		testassert.NotNil(t, outcome.Override, "override outcome missing")
		testassert.False(t, outcome.Override.Target != override || outcome.Override.Status != IntegrationUpdated, "override outcome: %+v", outcome.Override)
		for _, file := range []string{target, override} {
			testassert.Contains(t, testkit.ReadFile(t, file), ProjectEntrySpelling, "%s lacks entry reference", file)
		}
		again := mustEnsureRef(t, "codex", project)
		testassert.Eq(t, again.Status, IntegrationPresent, "second run on main: %+v", again)
		testassert.False(t, again.Override == nil || again.Override.Status != IntegrationPresent, "second run on override: %+v", again.Override)
	})
	t.Run("never creates override", func(t *testing.T) {
		project, target, override := codexOverrideSetup(t)
		testkit.WriteFile(t, target, "# Personal rules\n")
		outcome := mustEnsureRef(t, "codex", project)
		testassert.Nil(t, outcome.Override, "absent override produced an outcome: %+v", outcome.Override)
		assertNotExist(t, override, "override was created")
	})
	t.Run("override without main file", func(t *testing.T) {
		project, _, override := codexOverrideSetup(t)
		testkit.WriteFile(t, override, "# Override rules\n")
		outcome := mustEnsureRef(t, "codex", project)
		testassert.Eq(t, outcome.Status, IntegrationCreated, "main outcome: %+v", outcome)
		testassert.False(t, outcome.Override == nil || outcome.Override.Status != IntegrationUpdated, "override outcome: %+v", outcome.Override)
		testassert.Contains(t, testkit.ReadFile(t, override), ProjectEntrySpelling, "override lacks entry reference")
	})
	t.Run("cleans override", func(t *testing.T) {
		project, target, override := codexOverrideSetup(t)
		entry := RulesEntry(project.Paths)
		testkit.WriteFile(t, target, referenceBlock("codex"))
		testkit.WriteFile(t, override, "# Override rules\n@/dead/KANDER-AGENTS.md\n@"+entry+"\n@"+entry+"\n")
		outcome := mustEnsureRef(t, "codex", project)
		testassert.Eq(t, outcome.Status, IntegrationPresent, "main outcome: %+v", outcome)
		testassert.NotNil(t, outcome.Override, "override outcome missing")
		testassert.False(t, outcome.Override.Status != IntegrationCleaned || outcome.Override.Removed != 2, "override outcome: %+v", outcome.Override)
		text := testkit.ReadFile(t, override)
		testassert.False(t, strings.Contains(text, "/dead/") || strings.Count(text, entry) != 1, "stale or duplicate references survived: %q", text)
	})
	t.Run("claude ignores override sibling", func(t *testing.T) {
		project, _, override := codexOverrideSetup(t)
		testkit.WriteFile(t, override, "# Override rules\n")
		outcome := mustEnsureRef(t, "claude", project)
		testassert.Nil(t, outcome.Override, "claude target produced an override outcome: %+v", outcome.Override)
		testassert.Eq(t, testkit.ReadFile(t, override), "# Override rules\n", "claude run touched the override")
		ok, _ := ProjectReferenceStatus("claude", project)
		testassert.True(t, ok, "claude integration must ignore the override sibling")
	})
	t.Run("pi updates project override", func(t *testing.T) {
		project, _, override := codexOverrideSetup(t)
		testkit.WriteFile(t, override, "# Override rules\n")
		outcome := mustEnsureRef(t, "pi", project)
		testassert.Eq(t, outcome.Status, IntegrationCreated, "main outcome: %+v", outcome)
		testassert.False(t, outcome.Override == nil || outcome.Override.Status != IntegrationUpdated, "override outcome: %+v", outcome.Override)
		testassert.Contains(t, testkit.ReadFile(t, override), ProjectEntrySpelling, "override lacks project reference")
	})
	t.Run("pi rejects escaping override symlink", func(t *testing.T) {
		if os.PathSeparator == '\\' {
			t.Skip("symlink creation needs privileges on Windows")
		}
		project, _, override := codexOverrideSetup(t)
		outside := filepath.Join(t.TempDir(), "outside.md")
		testkit.WriteFile(t, outside, "# foreign\n")
		mustSymlink(t, outside, override)
		testassert.Err(t, testassert.ErrOf(EnsureProjectReference("pi", project)), "an override symlink escaping the project must fail")
		testassert.Eq(t, testkit.ReadFile(t, outside), "# foreign\n", "the escaped file was rewritten")
	})
}

func TestProjectReferenceStatusRequiresBothFiles(t *testing.T) {
	project, target, override := codexOverrideSetup(t)
	testkit.WriteFile(t, target, referenceBlock("codex"))
	testkit.WriteFile(t, override, "# Override rules\n")

	ok, detail := ProjectReferenceStatus("codex", project)
	testassert.False(t, ok, "override without a reference must report not integrated")
	testassert.Contains(t, detail, override, "detail must name the override file")

	testkit.WriteFile(t, override, "# Override rules\n\n"+referenceBlock("codex"))
	ok, detail = ProjectReferenceStatus("codex", project)
	testassert.True(t, ok, "both files referencing must report integrated, got %q", detail)
	testassert.Eq(t, detail, override, "integrated detail must name the file the agent reads")
}

func TestPerformResolvesRunningBinaryLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows installation sources must not traverse reparse points")
	}
	for _, entry := range []string{"bin", "opt"} {
		t.Run(entry, func(t *testing.T) {
			setupInstallHome(t)
			prefix := t.TempDir()
			keg := filepath.Join(prefix, "Cellar", "kander", "0.6.0")
			const original = "running package binary\n"
			source := testkit.WriteExecutable(t, filepath.Join(keg, "bin"), binaryName(), original)
			links := map[string]string{
				filepath.Join(prefix, "bin", binaryName()): filepath.Join("..", "opt", "kander", "bin", binaryName()),
				filepath.Join(prefix, "opt", "kander"):     filepath.Join("..", "Cellar", "kander", "0.6.0"),
			}
			for link, target := range links {
				mustSymlink(t, target, link)
			}
			executable := filepath.Join(prefix, "bin", binaryName())
			if entry == "opt" {
				executable = filepath.Join(prefix, "opt", "kander", "bin", binaryName())
			}
			setRunningExecutable(t, executable)
			result := mustPerform(t, Request{CopyBinary: true})
			testassert.True(t, result.Copied, "package binary was not copied")
			for _, path := range []string{source, result.DestBinary} {
				testassert.Eq(t, testkit.ReadFile(t, path), original, "binary %s", path)
			}
			for link, target := range links {
				got, err := os.Readlink(link)
				testassert.Eq(t, testassert.Must(t, got, err), target, "package link %s changed", link)
			}
		})
	}
}

func TestPerformRejectsInvalidRunningBinaryLinks(t *testing.T) {
	for _, target := range []string{"missing", "loop", "directory"} {
		t.Run(target, func(t *testing.T) {
			home := setupInstallHome(t)
			dir := t.TempDir()
			link := filepath.Join(dir, "loop")
			testassert.NoErr(t, os.Mkdir(filepath.Join(dir, "directory"), 0o755))
			symlinkOrSkip(t, target, link)
			setRunningExecutable(t, link)
			testassert.Err(t, testassert.ErrOf(performForTest(Request{CopyBinary: true})), "invalid executable source was accepted")
			assertNotExist(t, filepath.Join(home, ".local"), "installation wrote output for an invalid source")
		})
	}
}

func globalExtensionPaths(t *testing.T, home string) config.InstallPaths {
	t.Helper()
	return config.InstallPaths{RulesDir: filepath.Join(home, ".agents", "kander")}
}

// withReleasedExtensionHash registers content's digest as a released pi extension hash for
// the duration of t so tests can exercise released-digest cleanup without shipping the
// retired TypeScript payload in the repository.
func withReleasedExtensionHash(t *testing.T, content []byte) {
	t.Helper()
	digest := fileHash(content)
	previousExtensionHashes = append(previousExtensionHashes, digest)
	t.Cleanup(func() {
		for i, v := range previousExtensionHashes {
			if v == digest {
				previousExtensionHashes = append(previousExtensionHashes[:i], previousExtensionHashes[i+1:]...)
				break
			}
		}
	})
}

func TestPreviousExtensionHashesIncludeV1AndV2(t *testing.T) {
	v1 := "c5c09cbbc002632ca2ebfde1f24e9601505c199d9462803446a431d7ba352222"
	v2 := "22ef440b91d7af4e064743bdf01576e7e47e6d9e9a4562936cd60c23d9054ff6"
	testassert.True(t, isPreviousExtensionVersion(v1), "missing v1 extension digest %s", v1)
	testassert.True(t, isPreviousExtensionVersion(v2), "missing v2 extension digest %s", v2)
}

func TestInspectPiExtensionClassifiesStates(t *testing.T) {
	home := setupInstallHome(t)
	paths := globalExtensionPaths(t, home)
	testassert.NoErr(t, os.MkdirAll(filepath.Join(home, ".pi", "agent"), 0o755))
	target := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
	report := mustInspectPiExtension(t, paths)
	testassert.False(t, report.Status != ExtensionMissing || report.Target != target, "missing: %+v", report)

	released := []byte("// kander-rules released fixture\n")
	withReleasedExtensionHash(t, released)
	testkit.WriteFile(t, target, string(released))
	testassert.Eq(t, mustInspectPiExtension(t, paths).Status, ExtensionReleased)

	testkit.WriteFile(t, target, "// user edit\n")
	testassert.Eq(t, mustInspectPiExtension(t, paths).Status, ExtensionModified)
}

func TestCleanLegacyPiExtension(t *testing.T) {
	t.Run("removes released extension and keeps extensions dir", func(t *testing.T) {
		home := setupInstallHome(t)
		paths := globalExtensionPaths(t, home)
		target := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
		released := []byte("// kander-rules released v2 fixture\n")
		withReleasedExtensionHash(t, released)
		testkit.WriteFile(t, target, string(released))
		res := CleanLegacy(paths)
		testassert.False(t, res.Err != nil || !slices.Contains(res.Removed, target), "cleanup=%+v", res)
		assertNotExist(t, target, "released extension kept")
		assertDir(t, filepath.Dir(target), "parent extensions/ directory must be kept")
	})
	t.Run("keeps modified extension", func(t *testing.T) {
		home := setupInstallHome(t)
		paths := globalExtensionPaths(t, home)
		target := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
		testkit.WriteFile(t, target, "// my custom pi extension\n")
		res := CleanLegacy(paths)
		testassert.False(t, res.Err != nil || len(res.Removed) != 0, "cleanup=%+v", res)
		testassert.False(t, len(res.Kept) != 1 || res.Kept[0].Path != target || res.Kept[0].Reason != config.Text("install.uninstall_extension_modified"), "kept=%+v", res.Kept)
		testassert.Eq(t, testkit.ReadFile(t, target), "// my custom pi extension\n", "modified extension altered")
	})
	t.Run("rejects reparse points", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks need privileges on Windows")
		}
		home := setupInstallHome(t)
		paths := globalExtensionPaths(t, home)
		target := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
		extDir := filepath.Dir(target)
		released := []byte("// kander-rules symlink fixture\n")
		withReleasedExtensionHash(t, released)

		// A symlinked extensions/ directory refuses cleanup and never deletes the target.
		realDir := filepath.Join(home, "elsewhere")
		realFile := filepath.Join(realDir, "kander-rules.ts")
		testkit.WriteFile(t, realFile, string(released))
		symlinkOrSkip(t, realDir, extDir)
		testassert.ErrContains(t, testassert.ErrOf(inspectPiExtension(paths)), extDir, "symlinked dir accepted")
		res := CleanLegacy(paths)
		testassert.False(t, len(res.Kept) == 0 || !strings.Contains(res.Kept[0].Reason, extDir), "symlinked dir not reported as kept: %+v", res)
		testassert.Eq(t, testkit.ReadFile(t, realFile), string(released), "deleted through symlinked extensions dir")

		// A symlinked target file refuses cleanup as well.
		testassert.NoErr(t, os.Remove(extDir))
		outside := filepath.Join(home, "outside.ts")
		testkit.WriteFile(t, outside, string(released))
		symlinkOrSkip(t, outside, target)
		testassert.Err(t, testassert.ErrOf(inspectPiExtension(paths)), "symlinked file accepted")
		_ = CleanLegacy(paths)
		testassert.Eq(t, testkit.ReadFile(t, outside), string(released), "deleted through symlinked file")
	})
}

func TestHostInstallPolicyMergesConcurrentOptions(t *testing.T) {
	RestoreHostInstallPolicyForTest(t)
	var wg sync.WaitGroup
	for _, policy := range []HostInstallPolicy{{NoServer: true}, {NoWorkerService: true}, {IgnoreHomebrewKander: true}, {}} {
		wg.Go(func() { SetHostInstallPolicy(policy) })
	}
	wg.Wait()
	got := CurrentHostInstallPolicy()
	testassert.True(t, got.NoServer && got.NoWorkerService && got.IgnoreHomebrewKander, "lost policy fields: %+v", got)
}

func TestHostIgnoreHomebrewAllowsCopyAndUninstall(t *testing.T) {
	setupInstallHome(t)
	RestoreHostInstallPolicyForTest(t)
	setRunningExecutable(t, stubBinary(t))
	t.Setenv("PATH", t.TempDir())
	t.Chdir(t.TempDir())
	t.Setenv(EnvSkipInstall, "")
	SetBrewKanderForTest(t, BrewKander{Link: "/brew/bin/kander", Resolved: "/brew/Cellar/kander/2.0.0/bin/kander"}, true)
	testassert.False(t, !homebrewInstalled() || offerCopy(), "Homebrew must suppress the standard copy")
	oldInteractive, oldConfirm, oldVersion := startupInteractive, confirmCopy, uninstallVersion
	startupInteractive = func() error { return nil }
	confirmed := 0
	confirmCopy = func(pathCheck, string) (bool, error) { confirmed++; return false, nil }
	uninstallVersion = func(string) (string, error) { return "kander 2.0.0", nil }
	t.Cleanup(func() { startupInteractive, confirmCopy, uninstallVersion = oldInteractive, oldConfirm, oldVersion })
	CheckStartupCopy()
	testassert.Eq(t, confirmed, 0, "Homebrew copy prompt was not suppressed")
	SetHostInstallPolicy(HostInstallPolicy{IgnoreHomebrewKander: true})
	testassert.False(t, homebrewInstalled() || !offerCopy() || brewEntry() != "", "host policy did not suppress all Homebrew entry selection")
	CheckStartupCopy()
	testassert.Eq(t, confirmed, 1, "copy prompt count=%d", confirmed)
	paths := mustGlobalPaths(t)
	entry := writeFakeKander(t, paths.BinDir)
	items := planBinaryRemoval(paths)
	testassert.False(t, len(items) != 1 || items[0].Path != filepath.Join(paths.BinDir, binaryName()) || items[0].Path != entry || items[0].Action != UninstallRemove, "uninstall plan=%+v", items)
	testassert.NotContains(t, items[0].Reason, "brew uninstall", "unexpected brew guidance: %+v", items)
}

func TestHostWizardSkipsServerAndListsOnlyEnabledServices(t *testing.T) {
	isolateLanguage(t)
	useLanguage(t, "en")
	SetWizardLanguageForTest(t, func(string) {})
	for _, tc := range []struct {
		name               string
		noServer, noWorker bool
		services           string
		pages              int
	}{
		{"both disabled", true, true, config.Text("setup.wizard_summary_none"), 3},
		{"only server disabled", true, false, "worker (systemd)", 3},
		{"only worker disabled", false, true, "server (systemd)", 5},
		{"standard", false, false, "server, worker (systemd)", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := WizardInput{Version: "dev", Language: "en", Manager: "systemd", NoServer: tc.noServer, NoWorkerService: tc.noWorker,
				TestServer: func(string) (ServerProbe, error) { t.Fatal("unexpected connection test"); return ServerProbe{}, nil }}
			ui := &recordingWizardUI{language: "en"}
			choice, err := RunWizard(ui, in)
			testassert.False(t, err != nil || len(ui.pages) != tc.pages, "wizard pages=%+v err=%v", ui.pages, err)
			summary := ui.pages[len(ui.pages)-1].body
			want := PadLabel(config.Text("setup.wizard_summary_services"), summaryLabelWidth) + tc.services
			testassert.Contains(t, summary, want, "missing service row %q:\n%s", want, summary)
			testassert.False(t, tc.noServer && (choice.Local || choice.URL != "" || choice.Listen != "" || strings.Contains(summary, "server")), "disabled server in choice=%+v summary=%s", choice, summary)
		})
	}
}

// stubPackaged makes the process look like a Microsoft Store install.
func stubPackaged(t *testing.T, value bool) {
	t.Helper()
	previous := packaged
	packaged = func() bool { return value }
	t.Cleanup(func() { packaged = previous })
}

func TestPackagedIsFalseForTestProcess(t *testing.T) {
	// go test binaries never carry MSIX package identity on any platform.
	testassert.False(t, Packaged(), "Packaged() = true on %s test process", runtime.GOOS)
}

func TestStoreInstallSkipsStartupCopy(t *testing.T) {
	previousInteractive := startupInteractive
	startupInteractive = func() error { return nil }
	t.Cleanup(func() { startupInteractive = previousInteractive })
	t.Setenv(EnvSkipInstall, "")
	previousLookup, previousConfirm := lookupExecutable, confirmCopy
	t.Cleanup(func() { lookupExecutable, confirmCopy = previousLookup, previousConfirm })
	var lookups int
	lookupExecutable = func() (string, error) {
		lookups++
		return "", errors.New("lookup stopped by test")
	}
	confirmCopy = func(pathCheck, string) (bool, error) {
		t.Fatal("store install asked to copy")
		return false, nil
	}

	// Control: without package identity the startup copy goes on to resolve
	// the running executable, so the zero count below comes from the gate.
	stubPackaged(t, false)
	CheckStartupCopy()
	testassert.NotEq(t, lookups, 0, "unpackaged startup copy never resolved the executable")

	lookups = 0
	stubPackaged(t, true)
	handled, code := CheckStartupCopy()
	testassert.False(t, handled || code != 0 || lookups != 0, "handled=%v code=%d lookups=%d", handled, code, lookups)
}

func TestStoreInstallGlobalDefaultsDoNotCopy(t *testing.T) {
	source := stubBinary(t)
	mockCurrentBinary(t, source)
	// A mismatched PATH copies for an ordinary install; see
	// TestGlobalInstallDefaultsCopyAndDeleteWithoutPrompt.
	t.Setenv("PATH", t.TempDir())
	stubPackaged(t, true)
	req := InstallRequest()
	testassert.False(t, req.CopyBinary || !req.DeleteLegacy, "copy=%v delete=%v", req.CopyBinary, req.DeleteLegacy)
}

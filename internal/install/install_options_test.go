package install

import (
	"bytes"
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
				testassert.NoErr(t, os.MkdirAll(filepath.Dir(dest), 0o755))
				testassert.NoErr(t, os.WriteFile(dest, []byte("old binary"), 0o755))
			}
			result, err := performForTest(Request{})
			testassert.NoErr(t, err)
			testassert.False(t, result.Copied || result.DestBinary != "" || !sameFile(result.RunBinary, source), "unexpected binary install: %+v", result)
			if existing {
				got, err := os.ReadFile(dest)
				testassert.False(t, err != nil || string(got) != "old binary", "old binary changed: %q %v", got, err)
			} else if _, err := os.Lstat(filepath.Dir(dest)); !os.IsNotExist(err) {
				t.Fatalf("created binary directory: %v", err)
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
			if err := Handoff(result.RunBinary, "en"); err != nil || calls != 1 {
				t.Fatalf("handoff err=%v calls=%d", err, calls)
			}
		})
	}
}

func TestStartupCopyIsOptionalAndBinaryOnly(t *testing.T) {
	for _, accept := range []bool{false, true} {
		t.Run(map[bool]string{false: "decline", true: "accept"}[accept], func(t *testing.T) {
			setupInstallHome(t)
			source := stubBinary(t)
			mockCurrentBinary(t, source)
			paths, err := config.GlobalInstallPaths()
			testassert.NoErr(t, err)
			testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
			before, err := os.ReadFile(paths.ConfigPath)
			testassert.NoErr(t, err)
			testassert.NoErr(t, os.MkdirAll(paths.BinDir, 0o755))
			dest := filepath.Join(paths.BinDir, binaryName())
			testassert.NoErr(t, os.WriteFile(dest, []byte("old copy"), 0o755))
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
			if handled, code := copyForStartup(paths); handled != accept || code != 0 {
				t.Fatalf("handled=%v code=%d", handled, code)
			}
			got, err := os.ReadFile(dest)
			testassert.NoErr(t, err)
			if accept {
				want, _ := os.ReadFile(source)
				testassert.False(t, !bytes.Equal(got, want) || starts != 1, "copy=%q starts=%d", got, starts)
			} else {
				testassert.False(t, string(got) != "old copy" || starts != 0, "declining changed the binary: %q", got)
				copyForStartup(paths)
				testassert.Eq(t, prompts, 2, "declining persisted a skip: prompts=%d", prompts)
			}
			after, err := os.ReadFile(paths.ConfigPath)
			testassert.False(t, err != nil || !bytes.Equal(before, after), "binary-only install rewrote config")
			if _, err := os.Lstat(paths.RulesDir); !os.IsNotExist(err) {
				t.Fatalf("binary-only install wrote rules: %v", err)
			}
		})
	}
}

func TestStartupCopyFailureDoesNotHandoff(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "destination-directory", true: "cancel"}[cancel], func(t *testing.T) {
			setupInstallHome(t)
			mockCurrentBinary(t, stubBinary(t))
			t.Setenv("PATH", t.TempDir())
			paths, err := config.GlobalInstallPaths()
			testassert.NoErr(t, err)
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
			if handled, code := copyForStartup(paths); !handled || code != 1 {
				t.Fatalf("handled=%v code=%d", handled, code)
			}
			info, err := os.Stat(dest)
			testassert.False(t, err != nil || !info.IsDir(), "destination changed: %v", err)
		})
	}
}

func TestGlobalNoCopyIgnoresBinaryDestinationDirectory(t *testing.T) {
	home := setupInstallHome(t)
	mockCurrentBinary(t, stubBinary(t))
	dest := filepath.Join(home, ".local", "bin", binaryName())
	testassert.NoErr(t, os.MkdirAll(dest, 0o755))
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{})))
	info, err := os.Stat(dest)
	testassert.False(t, err != nil || !info.IsDir(), "destination changed: %v", err)
}

// codexOverrideSetup prepares a project and returns its AGENTS.md target together with the
// AGENTS.override.md sibling path.
func codexOverrideSetup(t *testing.T) (ProjectRules, string, string) {
	t.Helper()
	project, _ := projectFixture(t)
	target := filepath.Join(project.Root, "AGENTS.md")
	override := filepath.Join(project.Root, "AGENTS.override.md")
	return project, target, override
}

func TestEnsureProjectReferenceWritesExistingOverride(t *testing.T) {
	project, target, override := codexOverrideSetup(t)
	writeIntegrateFile(t, target, "# Personal rules\n")
	writeIntegrateFile(t, override, "# Override rules\n")

	outcome, err := EnsureProjectReference("codex", project)
	testassert.NoErr(t, err)
	testassert.False(t, outcome.Status != IntegrationUpdated || outcome.Target != target, "main outcome: %+v", outcome)
	testassert.NotNil(t, outcome.Override, "override outcome missing")
	testassert.False(t, outcome.Override.Target != override || outcome.Override.Status != IntegrationUpdated, "override outcome: %+v", outcome.Override)
	spelling := ProjectEntrySpelling
	for _, file := range []string{target, override} {
		data, err := os.ReadFile(file)
		testassert.False(t, err != nil || !strings.Contains(string(data), spelling), "%s lacks the entry reference: %q err=%v", file, data, err)
	}

	again, err := EnsureProjectReference("codex", project)
	testassert.NoErr(t, err)
	testassert.Eq(t, again.Status, IntegrationPresent, "second run on main: %+v", again)
	testassert.False(t, again.Override == nil || again.Override.Status != IntegrationPresent, "second run on override: %+v", again.Override)
}

func TestEnsureProjectReferenceNeverCreatesOverride(t *testing.T) {
	project, target, override := codexOverrideSetup(t)
	writeIntegrateFile(t, target, "# Personal rules\n")

	outcome, err := EnsureProjectReference("codex", project)
	testassert.NoErr(t, err)
	testassert.Nil(t, outcome.Override, "absent override produced an outcome: %+v", outcome.Override)
	if _, err := os.Lstat(override); !os.IsNotExist(err) {
		t.Fatalf("override was created: %v", err)
	}
}

func TestEnsureProjectReferenceOverrideWithoutMainFile(t *testing.T) {
	project, _, override := codexOverrideSetup(t)
	writeIntegrateFile(t, override, "# Override rules\n")

	outcome, err := EnsureProjectReference("codex", project)
	testassert.NoErr(t, err)
	testassert.Eq(t, outcome.Status, IntegrationCreated, "main outcome: %+v", outcome)
	testassert.False(t, outcome.Override == nil || outcome.Override.Status != IntegrationUpdated, "override outcome: %+v", outcome.Override)
	data, _ := os.ReadFile(override)
	testassert.Contains(t, string(data), ProjectEntrySpelling, "override lacks the entry reference: %q", data)
}

func TestEnsureProjectReferenceCleansOverride(t *testing.T) {
	project, target, override := codexOverrideSetup(t)
	entry := RulesEntry(project.Paths)
	writeIntegrateFile(t, target, referenceBlock("codex"))
	writeIntegrateFile(t, override,
		"# Override rules\n"+
			"@/dead/KANDER-AGENTS.md\n"+
			"@"+entry+"\n"+
			"@"+entry+"\n")

	outcome, err := EnsureProjectReference("codex", project)
	testassert.NoErr(t, err)
	testassert.Eq(t, outcome.Status, IntegrationPresent, "main outcome: %+v", outcome)
	testassert.NotNil(t, outcome.Override, "override outcome missing")
	testassert.Eq(t, outcome.Override.Status, IntegrationCleaned, "override outcome: %+v", outcome.Override)
	testassert.Eq(t, outcome.Override.Removed, 2, "override removed %d, want 2 (invalid + duplicate)", outcome.Override.Removed)
	data, _ := os.ReadFile(override)
	text := string(data)
	testassert.False(t, strings.Contains(text, "/dead/") || strings.Count(text, entry) != 1, "stale or duplicate references survived: %q", text)
}

func TestProjectReferenceStatusRequiresBothFiles(t *testing.T) {
	project, target, override := codexOverrideSetup(t)
	writeIntegrateFile(t, target, referenceBlock("codex"))
	writeIntegrateFile(t, override, "# Override rules\n")

	ok, detail := ProjectReferenceStatus("codex", project)
	testassert.False(t, ok, "override without a reference must report not integrated")
	testassert.Contains(t, detail, override, "detail must name the override file, got %q", detail)

	writeIntegrateFile(t, override, "# Override rules\n\n"+referenceBlock("codex"))
	ok, detail = ProjectReferenceStatus("codex", project)
	testassert.True(t, ok, "both files referencing must report integrated, got %q", detail)
	testassert.Eq(t, detail, override, "integrated detail must name the file the agent reads, got %q", detail)
}

func TestClaudeTargetIgnoresOverrideSibling(t *testing.T) {
	project, _ := projectFixture(t)
	override := filepath.Join(project.Root, "AGENTS.override.md")
	writeIntegrateFile(t, override, "# Override rules\n")

	outcome, err := EnsureProjectReference("claude", project)
	testassert.NoErr(t, err)
	testassert.Nil(t, outcome.Override, "claude target produced an override outcome: %+v", outcome.Override)
	data, _ := os.ReadFile(override)
	testassert.Eq(t, string(data), "# Override rules\n", "claude run touched the override: %q", data)
	ok, _ := ProjectReferenceStatus("claude", project)
	testassert.True(t, ok, "claude integration must ignore the override sibling")
}

func TestEnsureProjectReferenceProjectOverride(t *testing.T) {
	project, _ := projectFixture(t)
	override := filepath.Join(project.Root, "AGENTS.override.md")
	writeIntegrateFile(t, override, "# Override rules\n")

	outcome, err := EnsureProjectReference("pi", project)
	testassert.NoErr(t, err)
	testassert.Eq(t, outcome.Status, IntegrationCreated, "main outcome: %+v", outcome)
	testassert.False(t, outcome.Override == nil || outcome.Override.Status != IntegrationUpdated, "override outcome: %+v", outcome.Override)
	data, _ := os.ReadFile(override)
	testassert.Contains(t, string(data), ProjectEntrySpelling, "override lacks the project reference: %q", data)
}

func TestEnsureProjectReferenceProjectOverrideSymlinkEscape(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("symlink creation needs privileges on Windows")
	}
	project, _ := projectFixture(t)
	override := filepath.Join(project.Root, "AGENTS.override.md")
	outside := filepath.Join(t.TempDir(), "outside.md")
	writeIntegrateFile(t, outside, "# foreign\n")
	testassert.NoErr(t, os.Symlink(outside, override))
	testassert.Err(t, testassert.ErrOf(EnsureProjectReference("pi", project)), "an override symlink escaping the project must fail")
	data, _ := os.ReadFile(outside)
	testassert.Eq(t, string(data), "# foreign\n", "the escaped file was rewritten: %q", data)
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
			for _, dir := range []string{filepath.Join(keg, "bin"), filepath.Join(prefix, "bin"), filepath.Join(prefix, "opt")} {
				testassert.NoErr(t, os.MkdirAll(dir, 0o755))
			}
			original := []byte("running package binary\n")
			source := filepath.Join(keg, "bin", binaryName())
			testassert.NoErr(t, os.WriteFile(source, original, 0o755))
			links := map[string]string{
				filepath.Join(prefix, "bin", binaryName()): filepath.Join("..", "opt", "kander", "bin", binaryName()),
				filepath.Join(prefix, "opt", "kander"):     filepath.Join("..", "Cellar", "kander", "0.6.0"),
			}
			for link, target := range links {
				testassert.NoErr(t, os.Symlink(target, link))
			}
			executable := filepath.Join(prefix, "bin", binaryName())
			if entry == "opt" {
				executable = filepath.Join(prefix, "opt", "kander", "bin", binaryName())
			}
			previous := lookupExecutable
			lookupExecutable = func() (string, error) { return executable, nil }
			t.Cleanup(func() { lookupExecutable = previous })
			result, err := performForTest(Request{CopyBinary: true})
			testassert.NoErr(t, err)
			testassert.True(t, result.Copied, "package binary was not copied")
			for _, path := range []string{source, result.DestBinary} {
				got, err := os.ReadFile(path)
				testassert.False(t, err != nil || string(got) != string(original), "binary %s: %q, %v", path, got, err)
			}
			for link, target := range links {
				got, err := os.Readlink(link)
				testassert.False(t, err != nil || got != target, "package link %s changed: %q, %v", link, got, err)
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
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			previous := lookupExecutable
			lookupExecutable = func() (string, error) { return link, nil }
			t.Cleanup(func() { lookupExecutable = previous })
			testassert.Err(t, testassert.ErrOf(performForTest(Request{CopyBinary: true})), "invalid executable source was accepted")
			if _, err := os.Lstat(filepath.Join(home, ".local")); !os.IsNotExist(err) {
				t.Fatalf("installation wrote output for an invalid source: %v", err)
			}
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
	report, err := inspectPiExtension(paths)
	testassert.False(t, err != nil || report.Status != ExtensionMissing || report.Target != target, "missing: %+v %v", report, err)

	released := []byte("// kander-rules released fixture\n")
	withReleasedExtensionHash(t, released)
	writeIntegrateFile(t, target, string(released))
	report, err = inspectPiExtension(paths)
	testassert.False(t, err != nil || report.Status != ExtensionReleased, "released: %+v %v", report, err)

	foreign := []byte("// user edit\n")
	writeIntegrateFile(t, target, string(foreign))
	report, err = inspectPiExtension(paths)
	testassert.False(t, err != nil || report.Status != ExtensionModified, "modified: %+v %v", report, err)
}

func TestCleanLegacyRemovesReleasedPiExtensionAndKeepsExtensionsDir(t *testing.T) {
	home := setupInstallHome(t)
	paths := globalExtensionPaths(t, home)
	target := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
	released := []byte("// kander-rules released v2 fixture\n")
	withReleasedExtensionHash(t, released)
	writeIntegrateFile(t, target, string(released))

	res := CleanLegacy(paths)
	testassert.False(t, res.Err != nil || !slices.Contains(res.Removed, target), "cleanup=%+v", res)
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("released extension kept: %v", err)
	}
	if info, err := os.Stat(filepath.Dir(target)); err != nil || !info.IsDir() {
		t.Fatalf("parent extensions/ directory must be kept: %v", err)
	}
}

func TestCleanLegacyKeepsModifiedPiExtension(t *testing.T) {
	home := setupInstallHome(t)
	paths := globalExtensionPaths(t, home)
	target := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
	writeIntegrateFile(t, target, "// my custom pi extension\n")

	res := CleanLegacy(paths)
	testassert.False(t, res.Err != nil || len(res.Removed) != 0, "cleanup=%+v", res)
	testassert.False(t, len(res.Kept) != 1 || res.Kept[0].Path != target || res.Kept[0].Reason != config.Text("install.uninstall_extension_modified"), "kept=%+v", res.Kept)
	testassert.Eq(t, readBytes(t, target), "// my custom pi extension\n", "modified extension altered")
}

func TestCleanLegacyRejectsPiExtensionReparsePoints(t *testing.T) {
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
	writeIntegrateFile(t, realFile, string(released))
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(extDir), 0o755))
	if err := os.Symlink(realDir, extDir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	testassert.ErrContains(t, testassert.ErrOf(inspectPiExtension(paths)), extDir, "symlinked dir accepted")
	res := CleanLegacy(paths)
	testassert.False(t, len(res.Kept) == 0 || !strings.Contains(res.Kept[0].Reason, extDir), "symlinked dir not reported as kept: %+v", res)
	testassert.Eq(t, readBytes(t, realFile), string(released), "deleted through symlinked extensions dir")
	testassert.NoErr(t, os.Remove(extDir))
	testassert.NoErr(t, // A symlinked target file refuses cleanup as well.
		os.MkdirAll(extDir, 0o755))
	outside := filepath.Join(home, "outside.ts")
	writeIntegrateFile(t, outside, string(released))
	if err := os.Symlink(outside, target); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	testassert.Err(t, testassert.ErrOf(inspectPiExtension(paths)), "symlinked file accepted")
	_ = CleanLegacy(paths)
	testassert.Eq(t, readBytes(t, outside), string(released), "deleted through symlinked file")
}

func TestHostInstallPolicyMergesConcurrentOptions(t *testing.T) {
	RestoreHostInstallPolicyForTest(t)
	var wg sync.WaitGroup
	for _, policy := range []HostInstallPolicy{{NoServer: true}, {NoWorkerService: true}, {IgnoreHomebrewKander: true}, {}} {
		wg.Go(func() { SetHostInstallPolicy(policy) })
	}
	wg.Wait()
	if got := CurrentHostInstallPolicy(); !got.NoServer || !got.NoWorkerService || !got.IgnoreHomebrewKander {
		t.Fatalf("lost policy fields: %+v", got)
	}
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
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.MkdirAll(paths.BinDir, 0o755))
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
	testassert.
		// go test binaries never carry MSIX package identity on any platform.
		False(t, Packaged(), "Packaged() = true on %s test process", runtime.GOOS)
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
	if handled, code := CheckStartupCopy(); handled || code != 0 || lookups != 0 {
		t.Fatalf("handled=%v code=%d lookups=%d", handled, code, lookups)
	}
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

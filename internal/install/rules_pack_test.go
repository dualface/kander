package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/dualface/kander/v2/rules"
)

func stubVersionForTest(t *testing.T, v string) {
	t.Helper()
	prev := version.Version
	version.Version = v
	t.Cleanup(func() { version.Version = prev })
}

func buildRulesPackage(t *testing.T, rulesVer string, rev int, minVer string, overrides map[string]string, omit ...string) *rulespack.Package {
	t.Helper()
	files := make(map[string][]byte, len(rules.Names())+len(overrides))
	for _, name := range rules.Names() {
		if slices.Contains(omit, name) {
			continue
		}
		data, err := rules.File(name)
		testassert.NoErr(t, err)
		files[name] = data
	}
	for name, body := range overrides {
		files[name] = []byte(body)
	}
	manifest := rulespack.Manifest{
		Schema:           rulespack.SchemaVersion,
		RulesVersion:     rulesVer,
		Revision:         rev,
		MinKanderVersion: minVer,
		CreatedAt:        "2026-12-31T12:00:00Z",
		BaseCommit:       "546ee573317e6fe345e68bd050ae6341caf993f8",
		SourceCommits:    []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		Changelog:        "- Test rules update.\n",
	}
	archive, sha, err := rulespack.Pack(manifest, files)
	testassert.NoErr(t, err)
	pkg, err := rulespack.Parse(archive, sha)
	testassert.NoErr(t, err)
	return pkg
}

func listBackups(t *testing.T, rulesDir string) []string {
	t.Helper()
	var backups []string
	err := filepath.WalkDir(rulesDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.Contains(d.Name(), ".backup-") {
			backups = append(backups, path)
		}
		return nil
	})
	testassert.NoErr(t, err)
	return backups
}

func recoverEmbeddedLikeDoctor(t *testing.T, paths config.InstallPaths) {
	t.Helper()
	extraVersionFiles := ReadVersionFileHashes(paths)
	_, err := RemoveRulesVersion(paths)
	testassert.NoErr(t, err)
	before, err := InspectRules(paths)
	testassert.NoErr(t, err)
	_, err = RepairEmbeddedRulesFromVersion(paths, extraVersionFiles)
	testassert.NoErr(t, err)
	if len(before.Modified) > 0 {
		res, err := ReplaceModifiedRules(paths, before.Modified)
		testassert.NoErr(t, err)
		testassert.Len(t, res.Failed, 0)
	}
}

func assertMatchesEmbedded(t *testing.T, paths config.InstallPaths, extraShouldBeGone ...string) {
	t.Helper()
	assertNotExist(t, RulesVersionPath(paths), "version file should be removed")
	for _, name := range rules.Names() {
		want, err := rules.File(name)
		testassert.NoErr(t, err)
		got := testkit.ReadFile(t, filepath.Join(paths.RulesDir, filepath.FromSlash(name)))
		testassert.Eq(t, got, string(want), "rule %s does not match embedded", name)
	}
	for _, extra := range extraShouldBeGone {
		assertNotExist(t, filepath.Join(paths.RulesDir, filepath.FromSlash(extra)), "extra rule %s should be removed", extra)
	}
	report, err := InspectRules(paths)
	testassert.NoErr(t, err)
	testassert.Len(t, report.Missing, 0)
	testassert.Len(t, report.Outdated, 0)
	testassert.Len(t, report.Modified, 0)
}

func TestSupportsOnlineRulesUpdate(t *testing.T) {
	t.Run("direct supported", func(t *testing.T) {
		stubVersionForTest(t, "2.1.0")
		RestoreHostInstallPolicyForTest(t)
		hostInstallPolicy.Store(nil)
		SetPackagedForTest(t, false)
		origDetect := upgradeDetectMethod
		upgradeDetectMethod = func() (InstallMethod, string) { return InstallMethodDirect, "" }
		t.Cleanup(func() { upgradeDetectMethod = origDetect })

		ok, reason := SupportsOnlineRulesUpdate()
		testassert.True(t, ok, "reason=%q", reason)
		testassert.Eq(t, reason, "")
	})

	t.Run("homebrew and winget supported", func(t *testing.T) {
		stubVersionForTest(t, "2.1.0")
		RestoreHostInstallPolicyForTest(t)
		hostInstallPolicy.Store(nil)
		SetPackagedForTest(t, false)
		origDetect := upgradeDetectMethod
		t.Cleanup(func() { upgradeDetectMethod = origDetect })
		for _, method := range []InstallMethod{InstallMethodHomebrew, InstallMethodWinget} {
			upgradeDetectMethod = func() (InstallMethod, string) { return method, "" }
			ok, reason := SupportsOnlineRulesUpdate()
			testassert.True(t, ok, "method=%s reason=%q", method, reason)
		}
	})

	t.Run("dev builds unsupported", func(t *testing.T) {
		RestoreHostInstallPolicyForTest(t)
		hostInstallPolicy.Store(nil)
		SetPackagedForTest(t, false)
		origDetect := upgradeDetectMethod
		upgradeDetectMethod = func() (InstallMethod, string) { return InstallMethodDirect, "" }
		t.Cleanup(func() { upgradeDetectMethod = origDetect })
		for _, v := range []string{"dev", "2.1.0-3-g1234abc", "2.1.0-dev+abc", "invalid"} {
			stubVersionForTest(t, v)
			ok, reason := SupportsOnlineRulesUpdate()
			testassert.False(t, ok, "version %q should be unsupported", v)
			testassert.NotEq(t, reason, "")
		}
	})

	t.Run("embedded host policy flags unsupported", func(t *testing.T) {
		stubVersionForTest(t, "2.1.0")
		SetPackagedForTest(t, false)
		origDetect := upgradeDetectMethod
		upgradeDetectMethod = func() (InstallMethod, string) { return InstallMethodDirect, "" }
		t.Cleanup(func() { upgradeDetectMethod = origDetect })
		for _, policy := range []HostInstallPolicy{
			{IgnoreHomebrewKander: true},
			{NoServer: true},
			{NoWorkerService: true},
		} {
			RestoreHostInstallPolicyForTest(t)
			hostInstallPolicy.Store(&policy)
			ok, reason := SupportsOnlineRulesUpdate()
			testassert.False(t, ok, "policy %+v should be unsupported", policy)
			testassert.NotEq(t, reason, "")
		}
		RestoreHostInstallPolicyForTest(t)
		hostInstallPolicy.Store(&HostInstallPolicy{})
		ok, _ := SupportsOnlineRulesUpdate()
		testassert.True(t, ok, "empty host policy should be supported")
	})

	t.Run("microsoft store unsupported", func(t *testing.T) {
		stubVersionForTest(t, "2.1.0")
		RestoreHostInstallPolicyForTest(t)
		hostInstallPolicy.Store(nil)
		origDetect := upgradeDetectMethod
		upgradeDetectMethod = func() (InstallMethod, string) { return InstallMethodStore, "" }
		t.Cleanup(func() { upgradeDetectMethod = origDetect })

		ok, reason := SupportsOnlineRulesUpdate()
		testassert.False(t, ok)
		testassert.NotEq(t, reason, "")
	})
}

func TestInstallRulesPackageSuccessBackupAndObsoleteCleanup(t *testing.T) {
	stubVersionForTest(t, "2.1.0")
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	_, err := RepairRules(paths)
	testassert.NoErr(t, err)

	modifiedName := "KANDER-CODE-RULES.md"
	testkit.WriteFile(t, filepath.Join(paths.RulesDir, modifiedName), "# my local code rules\n")

	pkg1 := buildRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
		"KANDER-AGENTS.md":        "# Package r1 entry\n",
		modifiedName:              "# Package r1 code rules\n",
		"snippets/pkg-only-r1.md": "# Only in r1\n",
		"snippets/pkg-edited.md":  "# Edited later by user\n",
	})

	res1, err := InstallRulesPackage(t.Context(), paths, pkg1)
	testassert.NoErr(t, err)
	testassert.Eq(t, res1.Version.DisplayVersion(), "2.1.0-r1")
	testassert.DeepEq(t, res1.Added, []string{"snippets/pkg-edited.md", "snippets/pkg-only-r1.md"})
	testassert.DeepEq(t, res1.Updated, []string{"KANDER-AGENTS.md", modifiedName})
	testassert.Len(t, res1.Removed, 0)
	testassert.Len(t, res1.BackedUp, 1)
	testassert.Eq(t, res1.BackedUp[0].Name, modifiedName)
	testassert.Eq(t, testkit.ReadFile(t, res1.BackedUp[0].Backup), "# my local code rules\n")

	src, err := ActiveRulesSource(paths)
	testassert.NoErr(t, err)
	testassert.Eq(t, src.Kind, RulesSourcePackage)
	testassert.Eq(t, src.Version.DisplayVersion(), "2.1.0-r1")

	testkit.WriteFile(t, filepath.Join(paths.RulesDir, "snippets", "pkg-edited.md"), "# User kept this\n")

	pkg2 := buildRulesPackage(t, "2.1.0", 2, "2.1.0", map[string]string{
		"KANDER-AGENTS.md":        "# Package r2 entry\n",
		"snippets/pkg-only-r2.md": "# Only in r2\n",
	})
	res2, err := InstallRulesPackage(t.Context(), paths, pkg2)
	testassert.NoErr(t, err)
	testassert.Eq(t, res2.Version.DisplayVersion(), "2.1.0-r2")
	testassert.DeepEq(t, res2.Added, []string{"snippets/pkg-only-r2.md"})
	testassert.DeepEq(t, res2.Removed, []string{"snippets/pkg-only-r1.md"})
	assertNotExist(t, filepath.Join(paths.RulesDir, "snippets", "pkg-only-r1.md"))
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(paths.RulesDir, "snippets", "pkg-edited.md")), "# User kept this\n")
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")), "# Package r2 entry\n")
}

func TestInstallRulesPackageRejectionsAndReinstallOnDrift(t *testing.T) {
	stubVersionForTest(t, "2.1.0")
	paths := config.InstallPaths{RulesDir: t.TempDir()}

	t.Run("not applicable", func(t *testing.T) {
		pkg := buildRulesPackage(t, "2.0.9", 1, "2.0.9", nil)
		_, err := InstallRulesPackage(t.Context(), paths, pkg)
		testassert.True(t, errors.Is(err, ErrRulesPackageNotApplicable), "got %v", err)
	})

	t.Run("missing embedded file", func(t *testing.T) {
		pkg := buildRulesPackage(t, "2.1.0", 1, "2.1.0", nil, "KANDER-AGENTS.md")
		_, err := InstallRulesPackage(t.Context(), paths, pkg)
		testassert.True(t, errors.Is(err, ErrRulesPackageMissingFiles), "got %v", err)
	})

	pkg2 := buildRulesPackage(t, "2.1.0", 2, "2.1.0", map[string]string{
		"KANDER-AGENTS.md": "# r2\n",
	})
	_, err := InstallRulesPackage(t.Context(), paths, pkg2)
	testassert.NoErr(t, err)

	t.Run("older than installed", func(t *testing.T) {
		pkg1 := buildRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
			"KANDER-AGENTS.md": "# r1\n",
		})
		_, err := InstallRulesPackage(t.Context(), paths, pkg1)
		testassert.True(t, errors.Is(err, ErrRulesPackageOlder), "got %v", err)
	})

	t.Run("same package intact rejected", func(t *testing.T) {
		_, err := InstallRulesPackage(t.Context(), paths, pkg2)
		testassert.True(t, errors.Is(err, ErrRulesPackageAlreadyCurrent), "got %v", err)
	})

	t.Run("same package with missing file allowed", func(t *testing.T) {
		testassert.NoErr(t, os.Remove(filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")))
		res, err := InstallRulesPackage(t.Context(), paths, pkg2)
		testassert.NoErr(t, err)
		testassert.DeepEq(t, res.Added, []string{"KANDER-AGENTS.md"})
	})

	t.Run("same package with modified file allowed", func(t *testing.T) {
		testkit.WriteFile(t, filepath.Join(paths.RulesDir, "KANDER-AGENTS.md"), "# tampered\n")
		res, err := InstallRulesPackage(t.Context(), paths, pkg2)
		testassert.NoErr(t, err)
		testassert.DeepEq(t, res.Updated, []string{"KANDER-AGENTS.md"})
		testassert.Len(t, res.BackedUp, 1)
		testassert.Eq(t, testkit.ReadFile(t, filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")), "# r2\n")
	})

	t.Run("state newer kander version rejected without writes", func(t *testing.T) {
		stubVersionForTest(t, "2.2.0")
		_, err := RepairRules(paths)
		testassert.NoErr(t, err)
		beforeState := testkit.ReadFile(t, RulesStatePath(paths))
		beforeEntry := testkit.ReadFile(t, filepath.Join(paths.RulesDir, "KANDER-AGENTS.md"))

		stubVersionForTest(t, "2.1.0")
		pkg3 := buildRulesPackage(t, "2.1.0", 3, "2.1.0", map[string]string{
			"KANDER-AGENTS.md": "# old worker r3\n",
		})
		_, err = InstallRulesPackage(t.Context(), paths, pkg3)
		testassert.True(t, errors.Is(err, ErrRulesStateNewerKander), "got %v", err)
		testassert.Eq(t, testkit.ReadFile(t, RulesStatePath(paths)), beforeState)
		testassert.Eq(t, testkit.ReadFile(t, filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")), beforeEntry)
	})
}

func TestInstallRulesPackageVersionSkewOldKanderOverwrite(t *testing.T) {
	stubVersionForTest(t, "2.1.0")
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	pkg := buildRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
		"KANDER-AGENTS.md":      "# package entry\n",
		"snippets/pkg-extra.md": "# extra\n",
	})
	_, err := InstallRulesPackage(t.Context(), paths, pkg)
	testassert.NoErr(t, err)

	oldFiles := map[string]string{}
	for _, name := range rules.Names() {
		body := []byte("# old kander " + name + "\n")
		testkit.WriteFile(t, filepath.Join(paths.RulesDir, filepath.FromSlash(name)), string(body))
		oldFiles[name] = fileHash(body)
	}
	legacyState, err := json.Marshal(map[string]any{"files": oldFiles})
	testassert.NoErr(t, err)
	testkit.WriteFile(t, RulesStatePath(paths), string(legacyState))

	src, err := ActiveRulesSource(paths)
	testassert.NoErr(t, err)
	testassert.Eq(t, src.Kind, RulesSourceEmbedded)

	recoverEmbeddedLikeDoctor(t, paths)
	assertMatchesEmbedded(t, paths, "snippets/pkg-extra.md")
	testassert.Len(t, listBackups(t, paths.RulesDir), 0)
}

func TestInstallRulesPackageInvalidVersionFileStates(t *testing.T) {
	stubVersionForTest(t, "2.1.0")
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	_, err := RepairRules(paths)
	testassert.NoErr(t, err)

	t.Run("invalid JSON", func(t *testing.T) {
		testkit.WriteFile(t, RulesVersionPath(paths), "{bad json")
		src, err := ActiveRulesSource(paths)
		testassert.NoErr(t, err)
		testassert.Eq(t, src.Kind, RulesSourceEmbedded)
	})

	t.Run("missing fields", func(t *testing.T) {
		testkit.WriteFile(t, RulesVersionPath(paths), `{"schema":1,"rules_version":"2.1.0","revision":1}`)
		src, err := ActiveRulesSource(paths)
		testassert.NoErr(t, err)
		testassert.Eq(t, src.Kind, RulesSourceEmbedded)
	})

	t.Run("hash mismatch with state file", func(t *testing.T) {
		state, err := loadRulesState(paths)
		testassert.NoErr(t, err)
		mismatched := maps.Clone(state.Files)
		mismatched["KANDER-AGENTS.md"] = strings.Repeat("a", 64)
		vf := rulespack.VersionFile{
			Schema:           rulespack.SchemaVersion,
			RulesVersion:     "2.1.0",
			Revision:         1,
			MinKanderVersion: "2.1.0",
			PackageSHA256:    strings.Repeat("b", 64),
			Files:            mismatched,
		}
		testassert.NoErr(t, saveRulesVersion(paths, vf))
		src, err := ActiveRulesSource(paths)
		testassert.NoErr(t, err)
		testassert.Eq(t, src.Kind, RulesSourceEmbedded)
	})
}

func TestInstallRulesPackageInterruptionAtEveryWritePoint(t *testing.T) {
	stubVersionForTest(t, "2.1.0")

	pkg1 := buildRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
		"KANDER-AGENTS.md":        "# r1 entry\n",
		"KANDER-CODE-RULES.md":    "# r1 code\n",
		"snippets/pkg-only-r1.md": "# r1 extra\n",
	})
	pkg2 := buildRulesPackage(t, "2.1.0", 2, "2.1.0", map[string]string{
		"KANDER-AGENTS.md":        "# r2 entry\n",
		"KANDER-GIT-RULES.md":     "# r2 git\n",
		"snippets/pkg-only-r2.md": "# r2 extra\n",
	})

	var steps []string
	probeDir := config.InstallPaths{RulesDir: t.TempDir()}
	_, err := InstallRulesPackage(t.Context(), probeDir, pkg1)
	testassert.NoErr(t, err)

	origAfter := rulesInstallAfterWriteHook
	rulesInstallAfterWriteHook = func(step, path string) error {
		steps = append(steps, step+":"+filepath.Base(path))
		return nil
	}
	_, err = InstallRulesPackage(t.Context(), probeDir, pkg2)
	rulesInstallAfterWriteHook = origAfter
	testassert.NoErr(t, err)
	testassert.True(t, len(steps) >= 5, "expected multiple write points, got %v", steps)

	errInterrupted := errors.New("simulated interruption")
	for cut := range len(steps) - 1 {
		t.Run(steps[cut], func(t *testing.T) {
			paths := config.InstallPaths{RulesDir: t.TempDir()}
			_, err := InstallRulesPackage(t.Context(), paths, pkg1)
			testassert.NoErr(t, err)

			count := 0
			rulesInstallAfterWriteHook = func(step, path string) error {
				idx := count
				count++
				if idx == cut {
					return errInterrupted
				}
				return nil
			}
			t.Cleanup(func() { rulesInstallAfterWriteHook = nil })

			_, err = InstallRulesPackage(t.Context(), paths, pkg2)
			rulesInstallAfterWriteHook = nil
			testassert.True(t, errors.Is(err, errInterrupted), "cut %d (%s): got %v", cut, steps[cut], err)

			recoverEmbeddedLikeDoctor(t, paths)
			assertMatchesEmbedded(t, paths, "snippets/pkg-only-r1.md", "snippets/pkg-only-r2.md")
			testassert.Len(t, listBackups(t, paths.RulesDir), 0, "interruption at %s must not create backups for Kander-written files", steps[cut])
		})
	}
}

func TestInstallRulesPackageIOFailureRecovery(t *testing.T) {
	stubVersionForTest(t, "2.1.0")
	pkg := buildRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
		"KANDER-AGENTS.md":      "# pkg entry\n",
		"snippets/pkg-extra.md": "# pkg extra\n",
	})

	var steps []string
	probePaths := config.InstallPaths{RulesDir: t.TempDir()}
	_, err := RepairRules(probePaths)
	testassert.NoErr(t, err)
	rulesInstallWriteHook = func(step, path string) error {
		steps = append(steps, step+":"+filepath.Base(path))
		return nil
	}
	_, err = InstallRulesPackage(t.Context(), probePaths, pkg)
	rulesInstallWriteHook = nil
	testassert.NoErr(t, err)
	testassert.True(t, len(steps) >= 4, "steps=%v", steps)

	errIO := errors.New("simulated io failure")
	for failAt := range len(steps) {
		t.Run(steps[failAt], func(t *testing.T) {
			paths := config.InstallPaths{RulesDir: t.TempDir()}
			_, err := RepairRules(paths)
			testassert.NoErr(t, err)

			count := 0
			rulesInstallWriteHook = func(step, path string) error {
				idx := count
				count++
				if idx == failAt {
					return errIO
				}
				return nil
			}
			t.Cleanup(func() { rulesInstallWriteHook = nil })

			_, err = InstallRulesPackage(t.Context(), paths, pkg)
			rulesInstallWriteHook = nil
			testassert.True(t, errors.Is(err, errIO), "failAt %d (%s): got %v", failAt, steps[failAt], err)

			recoverEmbeddedLikeDoctor(t, paths)
			assertMatchesEmbedded(t, paths, "snippets/pkg-extra.md")
			testassert.Len(t, listBackups(t, paths.RulesDir), 0)
		})
	}
}

func TestInstallRulesPackageConcurrencyBusyWithin5Seconds(t *testing.T) {
	testassert.Eq(t, rulesLockTimeout, 5*time.Second)

	stubVersionForTest(t, "2.1.0")
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	_, err := RepairRules(paths)
	testassert.NoErr(t, err)

	origTimeout := rulesLockTimeout
	rulesLockTimeout = 200 * time.Millisecond
	t.Cleanup(func() { rulesLockTimeout = origTimeout })

	unlock, err := LockRulesDir(t.Context(), paths)
	testassert.NoErr(t, err)
	defer unlock()

	pkg := buildRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
		"KANDER-AGENTS.md": "# should not write\n",
	})
	start := time.Now()
	_, err = InstallRulesPackage(t.Context(), paths, pkg)
	elapsed := time.Since(start)
	testassert.True(t, errors.Is(err, ErrRulesBusy), "got %v", err)
	testassert.True(t, elapsed < 5*time.Second, "busy wait took %v", elapsed)
	assertNotExist(t, RulesVersionPath(paths))
	wantEntry, err := rules.File("KANDER-AGENTS.md")
	testassert.NoErr(t, err)
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")), string(wantEntry))
}

func TestUninstallRemovesVersionLockAndUnmodifiedPackageOnlyFiles(t *testing.T) {
	stubVersionForTest(t, "2.1.0")
	home := setupInstallHome(t)
	paths := mustGlobalPaths(t)

	pkg := buildRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
		"KANDER-AGENTS.md":         "# pkg entry\n",
		"snippets/pkg-clean.md":    "# unmodified package file\n",
		"snippets/pkg-modified.md": "# modified package file\n",
	})
	_, err := InstallRulesPackage(t.Context(), paths, pkg)
	testassert.NoErr(t, err)

	modifiedPkgFile := filepath.Join(paths.RulesDir, "snippets", "pkg-modified.md")
	testkit.WriteFile(t, modifiedPkgFile, "# user edited package-only file\n")
	modifiedEmbedded := filepath.Join(paths.RulesDir, "KANDER-CODE-RULES.md")
	testkit.WriteFile(t, modifiedEmbedded, "# user edited embedded file\n")

	plan := PlanUninstall(t.Context(), paths)
	var out bytes.Buffer
	testassert.NoErr(t, ApplyUninstall(t.Context(), plan, &out), "%s", out.String())

	for _, gone := range []string{
		RulesVersionPath(paths),
		RulesLockPath(paths),
		RulesStatePath(paths),
		filepath.Join(paths.RulesDir, "snippets", "pkg-clean.md"),
		modifiedEmbedded,
	} {
		assertNotExist(t, gone, "%s should have been removed", gone)
	}
	testassert.Eq(t, testkit.ReadFile(t, modifiedPkgFile), "# user edited package-only file\n")
	_ = home
}

func TestKnownRuleRootFileNamesIncludesVersionLockAndRecordedFiles(t *testing.T) {
	dir := t.TempDir()
	vf := rulespack.VersionFile{
		Schema:           rulespack.SchemaVersion,
		RulesVersion:     "2.1.0",
		Revision:         1,
		MinKanderVersion: "2.1.0",
		PackageSHA256:    strings.Repeat("a", 64),
		Files: map[string]string{
			"snippets/from-version.md": strings.Repeat("b", 64),
		},
	}
	testassert.NoErr(t, saveRulesVersion(config.InstallPaths{RulesDir: dir}, vf))
	testassert.NoErr(t, saveRulesState(config.InstallPaths{RulesDir: dir}, rulesState{
		Files: map[string]string{
			"snippets/from-state.md": strings.Repeat("c", 64),
			"../escape.md":           strings.Repeat("d", 64),
		},
	}))

	names := knownRuleRootFileNames(dir)
	for _, want := range []string{
		rulespack.VersionFileName,
		rulesLockFileName,
		stateFileName,
		"snippets/from-version.md",
		"snippets/from-state.md",
	} {
		testassert.True(t, slices.Contains(names, want), "missing %q in %v", want, names)
	}
	testassert.False(t, slices.Contains(names, "../escape.md"), "traversal path must not be included")
}

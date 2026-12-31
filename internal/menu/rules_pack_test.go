package menu

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/rules"
)

func buildMenuRulesPackage(t *testing.T, rulesVer string, rev int, minVer string, overrides map[string]string) *rulespack.Package {
	t.Helper()
	files := make(map[string][]byte, len(rules.Names())+len(overrides))
	for _, name := range rules.Names() {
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
		SourceCommits:    []string{"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		Changelog:        "- Menu test package.\n",
	}
	archive, sha, err := rulespack.Pack(manifest, files)
	testassert.NoErr(t, err)
	pkg, err := rulespack.Parse(archive, sha)
	testassert.NoErr(t, err)
	return pkg
}

func stubMinimalDoctorEnv(t *testing.T, runningVersion string) setupEnv {
	t.Helper()
	env := newSetupEnv(t)
	stubRunningVersion(t, runningVersion)
	t.Setenv("PATH", t.TempDir())
	return env
}

func TestDoctorKeepsActiveRulesPackageAndDisplaysVersion(t *testing.T) {
	env := stubMinimalDoctorEnv(t, "2.1.0")
	pkg := buildMenuRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
		"KANDER-AGENTS.md":      "# Rules package 2.1.0-r1 entry\n",
		"snippets/pkg-extra.md": "# Extra rule in package\n",
	})
	_, err := install.InstallRulesPackage(t.Context(), env.paths, pkg)
	testassert.NoErr(t, err)

	outcome := runDoctor(doctorRun{
		Source:   SetupDoctor,
		Language: "en",
		Server:   ServerChoice{Mode: ServerModeNone},
	}, reportStyle{}, nil)

	testassert.Eq(t, outcome.Steps.RulesVersion, "2.1.0-r1")
	testassert.Eq(t, testkit.ReadFile(t, env.rule("KANDER-AGENTS.md")), "# Rules package 2.1.0-r1 entry\n")
	testassert.Eq(t, testkit.ReadFile(t, env.rule("snippets/pkg-extra.md")), "# Extra rule in package\n")
	for _, f := range outcome.Steps.Files {
		if f.group == fileGroupRules {
			testassert.Eq(t, f.Op, FileKeep, "doctor modified rule file %s", f.Path)
		}
	}
	report := reportText(outcome.Report)
	testassert.Contains(t, report, "2.1.0-r1", "doctor report must display active rules version:\n%s", report)
}

func TestDoctorReportsMissingAndModifiedPackageFilesWithoutEditingThem(t *testing.T) {
	env := stubMinimalDoctorEnv(t, "2.1.0")
	pkg := buildMenuRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
		"KANDER-AGENTS.md":      "# Package entry\n",
		"KANDER-CODE-RULES.md":  "# Package code rules\n",
		"snippets/pkg-extra.md": "# Package extra\n",
	})
	_, err := install.InstallRulesPackage(t.Context(), env.paths, pkg)
	testassert.NoErr(t, err)

	testassert.NoErr(t, os.Remove(env.rule("snippets/pkg-extra.md")))
	testkit.WriteFile(t, env.rule("KANDER-CODE-RULES.md"), "# Local edit\n")

	outcome := runDoctor(doctorRun{
		Source:   SetupDoctor,
		Language: "en",
		Server:   ServerChoice{Mode: ServerModeNone},
	}, reportStyle{}, nil)

	testassert.False(t, outcome.Healthy, "doctor should report unhealthy when package files drifted")
	assertNotExists(t, env.rule("snippets/pkg-extra.md"), "doctor must not recreate missing package file")
	testassert.Eq(t, testkit.ReadFile(t, env.rule("KANDER-CODE-RULES.md")), "# Local edit\n", "doctor must not overwrite modified package file")

	report := reportText(outcome.Report)
	testassert.Contains(t, report, "2.1.0-r1")
	testassert.Contains(t, report, "snippets/pkg-extra.md")
	testassert.Contains(t, report, "KANDER-CODE-RULES.md")
	testassert.Contains(t, report, "kander update")
}

func TestDoctorAndRefreshRestoreEmbeddedWhenPackageBecomesInapplicable(t *testing.T) {
	cases := []struct {
		name        string
		nextVersion string
		source      SetupSource
	}{
		{"doctor binary upgraded above rules_version", "2.2.0", SetupDoctor},
		{"refresh binary upgraded above rules_version", "2.2.0", SetupRefresh},
		{"doctor binary downgraded below min_kander_version", "2.0.8", SetupDoctor},
		{"refresh binary downgraded below min_kander_version", "2.0.8", SetupRefresh},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newSetupEnv(t)
			stubRunningVersion(t, "2.1.0")
			pkg := buildMenuRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
				"KANDER-AGENTS.md":      "# Package 2.1.0-r1 entry\n",
				"snippets/pkg-extra.md": "# Package only file\n",
			})
			_, err := install.InstallRulesPackage(t.Context(), env.paths, pkg)
			testassert.NoErr(t, err)

			stubRunningVersion(t, tc.nextVersion)
			res := RunInstallSteps(SetupOptions{Source: tc.source})
			testassert.Len(t, res.Failures, 0, "failures: %v", res.Failures)
			testassert.Eq(t, res.RulesVersion, "")

			assertNotExists(t, install.RulesVersionPath(env.paths))
			assertNotExists(t, env.rule("snippets/pkg-extra.md"))
			wantEntry, err := rules.File("KANDER-AGENTS.md")
			testassert.NoErr(t, err)
			testassert.Eq(t, testkit.ReadFile(t, env.rule("KANDER-AGENTS.md")), string(wantEntry))
		})
	}
}

func TestDoctorAndRefreshRecordKanderVersionAndBlockOlderInstall(t *testing.T) {
	for _, source := range []SetupSource{SetupDoctor, SetupRefresh} {
		t.Run(string(source), func(t *testing.T) {
			env := newSetupEnv(t)
			stubRunningVersion(t, "2.2.0")
			res := RunInstallSteps(SetupOptions{Source: source})
			testassert.Len(t, res.Failures, 0, "failures: %v", res.Failures)

			stateDoc := testkit.ReadJSON[map[string]any](t, install.RulesStatePath(env.paths))
			testassert.Eq(t, stateDoc["kander_version"], "2.2.0")

			stubRunningVersion(t, "2.1.0")
			pkg := buildMenuRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
				"KANDER-AGENTS.md": "# Stale worker package\n",
			})
			_, err := install.InstallRulesPackage(t.Context(), env.paths, pkg)
			testassert.True(t, errors.Is(err, install.ErrRulesStateNewerKander), "got %v", err)
			assertNotExists(t, install.RulesVersionPath(env.paths))
			wantEntry, err := rules.File("KANDER-AGENTS.md")
			testassert.NoErr(t, err)
			testassert.Eq(t, testkit.ReadFile(t, env.rule("KANDER-AGENTS.md")), string(wantEntry))
		})
	}
}

func TestDoctorInvalidatesVersionFileAfterLegacyKanderOverwrite(t *testing.T) {
	env := newSetupEnv(t)
	stubRunningVersion(t, "2.1.0")
	pkg := buildMenuRulesPackage(t, "2.1.0", 1, "2.1.0", map[string]string{
		"KANDER-AGENTS.md":      "# Package entry\n",
		"snippets/pkg-extra.md": "# Package extra\n",
	})
	_, err := install.InstallRulesPackage(t.Context(), env.paths, pkg)
	testassert.NoErr(t, err)

	oldFiles := map[string]string{}
	for _, name := range rules.Names() {
		body := []byte("# legacy kander " + name + "\n")
		testkit.WriteFile(t, env.rule(name), string(body))
		oldFiles[name] = rulespack.SHA256Hex(body)
	}
	legacyState, err := json.Marshal(map[string]any{"files": oldFiles})
	testassert.NoErr(t, err)
	testkit.WriteFile(t, install.RulesStatePath(env.paths), string(legacyState))

	res := RunInstallSteps(SetupOptions{Source: SetupDoctor})
	testassert.Len(t, res.Failures, 0, "failures: %v", res.Failures)
	testassert.Eq(t, res.RulesVersion, "")
	assertNotExists(t, install.RulesVersionPath(env.paths))
	assertNotExists(t, env.rule("snippets/pkg-extra.md"))
	wantEntry, err := rules.File("KANDER-AGENTS.md")
	testassert.NoErr(t, err)
	testassert.Eq(t, testkit.ReadFile(t, env.rule("KANDER-AGENTS.md")), string(wantEntry))
	for _, f := range res.Files {
		testassert.False(t, strings.Contains(f.Path, ".backup-"), "unexpected backup %s", f.Path)
	}
}

func TestDoctorAndRefreshRespectRulesLockBusyTimeout(t *testing.T) {
	env := newSetupEnv(t)
	stubRunningVersion(t, "2.1.0")
	testassert.Len(t, RunInstallSteps(SetupOptions{Source: SetupDoctor}).Failures, 0)
	testkit.WriteFile(t, env.rule("KANDER-AGENTS.md"), "# sentinel\n")

	unlock, err := install.LockRulesDir(t.Context(), env.paths)
	testassert.NoErr(t, err)
	defer unlock()

	start := time.Now()
	var res SetupResult
	res.syncRules(env.paths)
	elapsed := time.Since(start)

	testassert.True(t, len(res.Failures) > 0, "expected busy failure")
	testassert.True(t, slices.ContainsFunc(res.Failures, func(msg string) bool {
		return strings.Contains(msg, install.ErrRulesBusy.Error())
	}), "failures=%v", res.Failures)
	testassert.True(t, elapsed >= 4*time.Second && elapsed <= 8*time.Second, "unexpected busy wait %v", elapsed)
	testassert.Eq(t, testkit.ReadFile(t, env.rule("KANDER-AGENTS.md")), "# sentinel\n", "busy sync must not write files")
}

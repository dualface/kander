package menu

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const sampleV1Config = `{
  "schema_version": 1,
  "welcome_complete": true,
  "language": "en",
  "agent_language": "zh-CN",
  "launcher": "tmux",
  "install_rules": true,
  "kanban_agents": {
    "large": "claude",
    "small": "codex"
  },
  "reviewers": {
    "PM": "codex",
    "CSA": "codex",
    "Hacker": "codex",
    "QA": "codex"
  }
}
`

func TestVersionRefreshPreservesOriginalV1BackupAndSummaryForWizard(t *testing.T) {
	env := newRefreshEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	flowSeams(t)

	cfgPath, err := config.ConfigPath()
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, sampleV1Config)

	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone)
	testassert.NotEq(t, got.Steps.ConfigBackupPath, "", "version refresh must back up 1.x config.json before rewriting")

	refreshBackupBytes, err := os.ReadFile(got.Steps.ConfigBackupPath)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(refreshBackupBytes), sampleV1Config, "version refresh backup must match original 1.x config byte-for-byte")

	rec, err := remote.ReadHostRecord(env.client)
	testassert.NoErr(t, err)
	testassert.True(t, rec.V1MigrationPending, "version refresh on 1.x machine must record v1_migration_pending")
	testassert.Eq(t, rec.V1MigrationBackupPath, got.Steps.ConfigBackupPath, "host.json must store original 1.x backup path")
	testassert.NotNil(t, rec.V1MigrationSummary, "host.json must store pre-repair summary")
	testassert.True(t, slices.Contains(rec.V1MigrationSummary.LegacyExecutionTiers, "kanban_agents.large"))
	testassert.True(t, slices.Contains(rec.V1MigrationSummary.LegacyExecutionTiers, "kanban_agents.small"))
	testassert.True(t, slices.Contains(rec.V1MigrationSummary.RetiredKeys, "install_rules"))

	secondBackup := filepath.Join(filepath.Dir(cfgPath), "config.json.bak.second")
	testkit.WriteFile(t, secondBackup, `{"language":"en","kanban_agents":{"routine":"codex"}}`)
	installDoctor = func(run doctorRun, show func(ReportLine)) doctorOutcome {
		show(ReportLine{Level: LevelOK, Text: "repaired"})
		return doctorOutcome{
			Healthy: true,
			Steps: SetupResult{
				ConfigRepaired:   true,
				ConfigBackupPath: secondBackup,
			},
		}
	}

	oldGuide := PostV1InstallGuide
	var gotInput PostV1GuideInput
	PostV1InstallGuide = func(_ install.WizardUI, in PostV1GuideInput) PostV1GuideResult {
		gotInput = in
		return PostV1GuideResult{Ran: true, BoundCWD: false}
	}
	t.Cleanup(func() { PostV1InstallGuide = oldGuide })

	code, outcome := runInstallFlowOutcome(newScriptUI(t, "", "local", "", ""), false)
	testassert.Eq(t, code, 0)
	testassert.True(t, outcome.V1Guided, "bare kander after version refresh must enter PostV1InstallGuide")
	testassert.Eq(t, gotInput.BackupPath, got.Steps.ConfigBackupPath, "wizard step 1 must show original 1.x backup path, not second repair backup")
	shownBytes, err := os.ReadFile(gotInput.BackupPath)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(shownBytes), sampleV1Config, "shown backup file must match original 1.x config byte-for-byte")
	testassert.NotNil(t, gotInput.PreSummary)
	testassert.True(t, slices.Contains(gotInput.PreSummary.LegacyExecutionTiers, "kanban_agents.large"))
	testassert.True(t, slices.Contains(gotInput.PreSummary.RetiredKeys, "install_rules"))
}

func TestVersionRefreshInterruptionResumesSameBackupAndSummary(t *testing.T) {
	env := newRefreshEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	flowSeams(t)

	cfgPath, err := config.ConfigPath()
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, sampleV1Config)

	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone)
	origBackup := got.Steps.ConfigBackupPath
	testassert.NotEq(t, origBackup, "")

	checkBeforeInstall := CheckStartupInstall()
	testassert.True(t, checkBeforeInstall.Enter)
	testassert.True(t, checkBeforeInstall.V1MigrationPending)

	installDoctor = func(_ doctorRun, show func(ReportLine)) doctorOutcome {
		show(ReportLine{Level: LevelOK, Text: "installed"})
		testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
			r.InstalledVersion = "2.0.0"
			return nil
		}))
		return doctorOutcome{
			Healthy: true,
			Steps: SetupResult{
				ConfigRepaired:   true,
				ConfigBackupPath: filepath.Join(filepath.Dir(cfgPath), "config.json.bak.later"),
			},
		}
	}

	oldGuide := PostV1InstallGuide
	PostV1InstallGuide = func(_ install.WizardUI, _ PostV1GuideInput) PostV1GuideResult {
		return PostV1GuideResult{Ran: false}
	}
	t.Cleanup(func() { PostV1InstallGuide = oldGuide })

	code, _ := runInstallFlowOutcome(newScriptUI(t, "", "local", "", ""), false)
	testassert.Eq(t, code, 0)

	checkAfterInterrupt := CheckStartupInstall()
	testassert.True(t, checkAfterInterrupt.Enter, "next launch after interruption must still enter wizard")
	testassert.True(t, checkAfterInterrupt.V1MigrationPending)
	testassert.False(t, checkAfterInterrupt.StepsPending)

	var resumedInput PostV1GuideInput
	PostV1InstallGuide = func(_ install.WizardUI, in PostV1GuideInput) PostV1GuideResult {
		resumedInput = in
		return PostV1GuideResult{Ran: true, BoundCWD: false}
	}
	resumed := RunPendingV1Guide()
	testassert.True(t, resumed.V1Guided)
	testassert.Eq(t, resumedInput.BackupPath, origBackup, "resumed wizard must show the same original 1.x backup path")
	shownBytes, err := os.ReadFile(resumedInput.BackupPath)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(shownBytes), sampleV1Config)
	testassert.NotNil(t, resumedInput.PreSummary)
	testassert.True(t, slices.Contains(resumedInput.PreSummary.LegacyExecutionTiers, "kanban_agents.large"))
	testassert.True(t, slices.Contains(resumedInput.PreSummary.RetiredKeys, "install_rules"))
}

const (
	refreshCrashChildEnv = "KANDER_TEST_REFRESH_CRASH_BACKUP_FILE"
	refreshCrashExitCode = 42
)

func TestVersionRefreshInterruptionRightAfterConfigReplacePreservesOriginalBackup(t *testing.T) {
	if crashOut := os.Getenv(refreshCrashChildEnv); crashOut != "" {
		stubRunningVersion(t, "2.0.0")
		versionRefreshInjected.Store(true)
		oldGlobal := runningFromGlobalEntry
		runningFromGlobalEntry = func() (bool, error) { return true, nil }
		t.Cleanup(func() {
			versionRefreshInjected.Store(false)
			runningFromGlobalEntry = oldGlobal
		})
		stubDoctorAgentChoice(t, func(string, []choice, string) (string, error) {
			t.Fatal("the version refresh asked a question")
			return "", nil
		})
		quietWizardLanguage(t)
		stubServices(t, &fakeServices{})
		flowSeams(t)
		config.SetRepairAfterReplaceHookForTest(t, func(backupPath string) {
			if err := os.WriteFile(crashOut, []byte(backupPath), 0o600); err != nil {
				os.Exit(1)
			}
			os.Exit(refreshCrashExitCode)
		})
		RefreshForVersion()
		os.Exit(1)
	}

	env := newRefreshEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	flowSeams(t)

	cfgPath, err := config.ConfigPath()
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, sampleV1Config)

	exe, err := os.Executable()
	testassert.NoErr(t, err)
	crashOut := filepath.Join(t.TempDir(), "crashed-backup.txt")
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestVersionRefreshInterruptionRightAfterConfigReplacePreservesOriginalBackup$", "-test.count=1")
	cmd.Env = append(os.Environ(), refreshCrashChildEnv+"="+crashOut)
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	testassert.True(t, errors.As(err, &exitErr) && exitErr.ExitCode() == refreshCrashExitCode, "simulated crash must exit %d right after config.json replacement: err=%v output=%s", refreshCrashExitCode, err, string(out))
	crashedBackupBytes, err := os.ReadFile(crashOut)
	testassert.NoErr(t, err)
	crashedBackup := string(crashedBackupBytes)
	testassert.NotEq(t, crashedBackup, "", "backup must have been created before crash")

	rewrittenData, err := os.ReadFile(cfgPath)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(rewrittenData), `"install_rules"`, "config.json must already be replaced before crash")

	rec, err := remote.ReadHostRecord(env.client)
	testassert.NoErr(t, err)
	testassert.Eq(t, rec.Version, "", "crashed refresh must not have recorded version yet")
	testassert.True(t, rec.V1MigrationPending, "v1_migration_pending must already be persisted before config replacement")
	testassert.Eq(t, rec.V1MigrationBackupPath, crashedBackup, "original backup path must already be persisted before config replacement")

	laterBackup := filepath.Join(filepath.Dir(cfgPath), "config.json.bak.later")
	testkit.WriteFile(t, laterBackup, `{"language":"en","kanban_agents":{"routine":"codex"}}`)
	installDoctor = func(_ doctorRun, show func(ReportLine)) doctorOutcome {
		show(ReportLine{Level: LevelOK, Text: "installed"})
		return doctorOutcome{
			Healthy: true,
			Steps: SetupResult{
				ConfigRepaired:   true,
				ConfigBackupPath: laterBackup,
			},
		}
	}

	oldGuide := PostV1InstallGuide
	var gotInput PostV1GuideInput
	PostV1InstallGuide = func(_ install.WizardUI, in PostV1GuideInput) PostV1GuideResult {
		gotInput = in
		return PostV1GuideResult{Ran: true, BoundCWD: false}
	}
	t.Cleanup(func() { PostV1InstallGuide = oldGuide })

	check := CheckStartupInstall()
	testassert.True(t, check.Enter)
	testassert.True(t, check.V1MigrationPending)

	code, outcome := runInstallFlowOutcome(newScriptUI(t, "", "local", "", ""), false)
	testassert.Eq(t, code, 0)
	testassert.True(t, outcome.V1Guided)
	testassert.Eq(t, gotInput.BackupPath, crashedBackup, "bare kander must show original refresh backup, not later repair backup")
	backupBytes, err := os.ReadFile(gotInput.BackupPath)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(backupBytes), sampleV1Config)
	testassert.NotNil(t, gotInput.PreSummary)
	testassert.True(t, slices.Contains(gotInput.PreSummary.LegacyExecutionTiers, "kanban_agents.large"))
	testassert.True(t, slices.Contains(gotInput.PreSummary.LegacyExecutionTiers, "kanban_agents.small"))
	testassert.True(t, slices.Contains(gotInput.PreSummary.RetiredKeys, "install_rules"))
}

func TestVersionRefreshDoesNotRecordPendingForFreshOrGuidedHost(t *testing.T) {
	t.Run("fresh machine without v1 traces", func(t *testing.T) {
		env := newRefreshEnv(t)
		got := RefreshForVersion()
		testassert.Eq(t, got.Status, VersionRefreshDone)
		rec, err := remote.ReadHostRecord(env.client)
		testassert.NoErr(t, err)
		testassert.False(t, rec.V1MigrationPending)
		testassert.Eq(t, rec.V1MigrationBackupPath, "")
		testassert.Nil(t, rec.V1MigrationSummary)
	})

	t.Run("already guided host", func(t *testing.T) {
		env := newRefreshEnv(t)
		cfgPath, err := config.ConfigPath()
		testassert.NoErr(t, err)
		testkit.WriteFile(t, cfgPath, sampleV1Config)
		testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
			r.V1MigrationGuidedAt = "2026-12-23T00:00:00Z"
			return nil
		}))
		got := RefreshForVersion()
		testassert.Eq(t, got.Status, VersionRefreshDone)
		rec, err := remote.ReadHostRecord(env.client)
		testassert.NoErr(t, err)
		testassert.False(t, rec.V1MigrationPending)
		testassert.Eq(t, rec.V1MigrationBackupPath, "")
		testassert.Nil(t, rec.V1MigrationSummary)
	})

	t.Run("already installed v2 machine", func(t *testing.T) {
		env := newRefreshEnv(t)
		testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
			r.InstalledVersion = "2.0.0-beta.33"
			return nil
		}))
		got := RefreshForVersion()
		testassert.Eq(t, got.Status, VersionRefreshDone)
		rec, err := remote.ReadHostRecord(env.client)
		testassert.NoErr(t, err)
		testassert.False(t, rec.V1MigrationPending)
		testassert.Eq(t, rec.V1MigrationBackupPath, "")
		testassert.Nil(t, rec.V1MigrationSummary)
	})
}

func TestInstallFlowForwardsLocalServerListenToPostV1Guide(t *testing.T) {
	t.Run("local without service manager forwards chosen listen", func(t *testing.T) {
		newSetupEnv(t)
		quietWizardLanguage(t)
		stubServices(t, &fakeServices{})
		flowSeams(t)
		serviceManagerAvailable = func(context.Context) error { return errors.New("no systemd") }

		oldDetect, oldGuide := detectV1, PostV1InstallGuide
		detectV1 = func(string) install.V1Detection { return install.V1Detection{Detected: true, HasScopeConfig: true} }
		var gotInput PostV1GuideInput
		PostV1InstallGuide = func(_ install.WizardUI, in PostV1GuideInput) PostV1GuideResult {
			gotInput = in
			return PostV1GuideResult{Ran: true}
		}
		t.Cleanup(func() {
			detectV1 = oldDetect
			PostV1InstallGuide = oldGuide
		})

		code, outcome := runInstallFlowOutcome(newScriptUI(t, "", "local", "[::]:7878", ""), false)
		testassert.Eq(t, code, 0)
		testassert.True(t, outcome.V1Guided)
		testassert.Eq(t, gotInput.LocalServerListen, "[::]:7878")
	})

	t.Run("remote clears local server listen", func(t *testing.T) {
		newSetupEnv(t)
		quietWizardLanguage(t)
		stubServices(t, &fakeServices{})
		flowSeams(t)
		probeServer = func(string) (api.VersionInfo, error) {
			return api.VersionInfo{ServerVersion: "2.0.0", Protocol: api.ProtocolVersion}, nil
		}

		oldDetect, oldGuide := detectV1, PostV1InstallGuide
		detectV1 = func(string) install.V1Detection { return install.V1Detection{Detected: true, HasScopeConfig: true} }
		var gotInput PostV1GuideInput
		PostV1InstallGuide = func(_ install.WizardUI, in PostV1GuideInput) PostV1GuideResult {
			gotInput = in
			return PostV1GuideResult{Ran: true}
		}
		t.Cleanup(func() {
			detectV1 = oldDetect
			PostV1InstallGuide = oldGuide
		})

		code, outcome := runInstallFlowOutcome(newScriptUI(t, "", "remote", "http://192.0.2.10:7878", ""), false)
		testassert.Eq(t, code, 0)
		testassert.True(t, outcome.V1Guided)
		testassert.Eq(t, gotInput.LocalServerListen, "")
	})

	t.Run("HostInstallPolicy NoServer clears local server listen", func(t *testing.T) {
		newSetupEnv(t)
		quietWizardLanguage(t)
		stubServices(t, &fakeServices{})
		flowSeams(t)
		install.RestoreHostInstallPolicyForTest(t)
		install.SetHostInstallPolicy(install.HostInstallPolicy{NoServer: true})

		oldDetect, oldGuide := detectV1, PostV1InstallGuide
		detectV1 = func(string) install.V1Detection { return install.V1Detection{Detected: true, HasScopeConfig: true} }
		var gotInput PostV1GuideInput
		PostV1InstallGuide = func(_ install.WizardUI, in PostV1GuideInput) PostV1GuideResult {
			gotInput = in
			return PostV1GuideResult{Ran: true}
		}
		t.Cleanup(func() {
			detectV1 = oldDetect
			PostV1InstallGuide = oldGuide
		})

		code, outcome := runInstallFlowOutcome(newScriptUI(t, "", ""), false)
		testassert.Eq(t, code, 0)
		testassert.True(t, outcome.V1Guided)
		testassert.Eq(t, gotInput.LocalServerListen, "")
	})
}

package menu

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
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func stubKanderInventory(t *testing.T, binaries []install.PathKanderBinary) {
	t.Helper()
	stubKanderInventoryPtr(t, &binaries)
}

// stubKanderInventoryPtr makes the inventory re-read on every call, so a test
// can model the post-upgrade or post-removal PATH state.
func stubKanderInventoryPtr(t *testing.T, binaries *[]install.PathKanderBinary) {
	t.Helper()
	old := pathKanderBinaries
	pathKanderBinaries = func() []install.PathKanderBinary { return *binaries }
	t.Cleanup(func() { pathKanderBinaries = old })
}

func stubAskChoice(t *testing.T, answers []string) {
	t.Helper()
	old := askKanderChoice
	remaining := slices.Clone(answers)
	askKanderChoice = func(_ string, _ []choice, defaultValue string) (string, error) {
		if len(remaining) == 0 {
			return defaultValue, nil
		}
		next := remaining[0]
		remaining = remaining[1:]
		return next, nil
	}
	t.Cleanup(func() { askKanderChoice = old })
}

func stubRemoval(t *testing.T, removed *[]string, fail map[string]error) {
	t.Helper()
	old := removeKanderBinary
	removeKanderBinary = func(path string) error {
		if err := fail[path]; err != nil {
			return err
		}
		*removed = append(*removed, path)
		return nil
	}
	t.Cleanup(func() { removeKanderBinary = old })
}

func stubBrewUpgrade(t *testing.T, upgraded *[]string, err error) {
	t.Helper()
	old := runBrewUpgrade
	runBrewUpgrade = func(formula string) error {
		*upgraded = append(*upgraded, formula)
		return err
	}
	t.Cleanup(func() { runBrewUpgrade = old })
}

func reportText(lines []ReportLine) string {
	parts := make([]string, len(lines))
	for i, line := range lines {
		parts[i] = line.Text
	}
	return strings.Join(parts, "\n")
}

func TestReportPathKandersSingleIsQuiet(t *testing.T) {
	binaries := []install.PathKanderBinary{{Path: "/usr/local/bin/kander", Version: "1.0.0"}}
	stubKanderInventory(t, binaries)
	lines := CaptureReport(func() {
		testassert.True(t, reportPathKanders(true, binaries), "single binary must report healthy")
	})
	testassert.Len(t, lines, 0, "single binary printed output")
}

func TestReportPathKandersListsAndHintsNonInteractive(t *testing.T) {
	binaries := []install.PathKanderBinary{
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
		{Path: "/opt/homebrew/bin/kander", Version: "0.9.0", Brew: true},
	}
	stubKanderInventory(t, binaries)
	var healthy bool
	text := reportText(CaptureReport(func() { healthy = reportPathKanders(false, binaries) }))
	testassert.False(t, healthy, "duplicates must report unhealthy")
	for _, want := range []string{"/usr/local/bin/kander", "/opt/homebrew/bin/kander", "kander doctor"} {
		testassert.Contains(t, text, want, "report missing %q:\n%s", want, text)
	}
}

func TestReportPathKandersOffersBrewUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name        string
		runVersion  string
		binaries    []install.PathKanderBinary
		answers     []string
		wantFormula string
		wantText    []string
		forbidText  []string
	}{
		{
			name: "kander formula",
			binaries: []install.PathKanderBinary{
				{Path: "/opt/homebrew/bin/kander", Resolved: "/opt/homebrew/Cellar/kander/0.9.0/bin/kander", Version: "0.9.0", Brew: true},
				{Path: "/usr/local/bin/kander", Resolved: "/usr/local/bin/kander", Version: "1.0.0"},
			},
			answers:     []string{"upgrade", ""},
			wantFormula: install.BrewFormulaStable,
			wantText:    []string{"brew upgrade kander"},
		},
		{
			name: "kander-beta formula",
			binaries: []install.PathKanderBinary{
				{Path: "/opt/homebrew/bin/kander", Resolved: "/opt/homebrew/Cellar/kander-beta/2.0.0-beta.4/bin/kander", Version: "2.0.0-beta.4", Brew: true},
				{Path: "/usr/local/bin/kander", Resolved: "/usr/local/bin/kander", Version: "2.0.0-beta.5"},
			},
			answers:     []string{"upgrade", "/usr/local/bin/kander"},
			wantFormula: install.BrewFormulaBeta,
			wantText:    []string{"brew upgrade kander-beta", "brew uninstall kander-beta"},
		},
		{
			name:       "brew 1.x kander coexisting with running direct v2 prerelease still uses kander",
			runVersion: "2.0.0-beta.5",
			binaries: []install.PathKanderBinary{
				{Path: "/opt/homebrew/bin/kander", Resolved: "/opt/homebrew/Cellar/kander/1.6.3/bin/kander", Version: "1.6.3", Brew: true},
				{Path: "/usr/local/bin/kander", Resolved: "/usr/local/bin/kander", Version: "2.0.0-beta.5"},
			},
			answers:     []string{"upgrade", "/usr/local/bin/kander"},
			wantFormula: install.BrewFormulaStable,
			wantText:    []string{"brew upgrade kander", "brew uninstall kander"},
			forbidText:  []string{"kander-beta"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.runVersion != "" {
				stubRunningVersion(t, tc.runVersion)
			}
			stubKanderInventory(t, tc.binaries)
			var upgraded, removed []string
			stubBrewUpgrade(t, &upgraded, nil)
			stubAskChoice(t, tc.answers)
			stubRemoval(t, &removed, nil)
			text := reportText(CaptureReport(func() { reportPathKanders(true, tc.binaries) }))
			testassert.DeepEq(t, upgraded, []string{tc.wantFormula})
			for _, want := range tc.wantText {
				testassert.Contains(t, text, want)
			}
			for _, forbid := range tc.forbidText {
				testassert.NotContains(t, text, forbid)
			}
		})
	}
}

func TestReportPathKandersInteractiveChoices(t *testing.T) {
	outdatedBrew := []install.PathKanderBinary{
		{Path: "/opt/homebrew/bin/kander", Resolved: "/opt/homebrew/Cellar/kander/0.9.0/bin/kander", Version: "0.9.0", Brew: true},
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
	}
	for _, tc := range []struct {
		name        string
		binaries    []install.PathKanderBinary
		answers     []string
		brewErr     error
		wantHealthy bool
		wantUpgrade int
		wantRemoved []string
		wantText    string
	}{
		{
			name:        "skips brew upgrade",
			binaries:    outdatedBrew,
			answers:     []string{"skip", ""},
			wantHealthy: false,
		},
		{
			name:        "brew failure warns",
			binaries:    outdatedBrew,
			answers:     []string{"upgrade", ""},
			brewErr:     errors.New("brew missing"),
			wantHealthy: false,
			wantUpgrade: 1,
			wantText:    "brew upgrade failed",
		},
		{
			name: "keep one removes others",
			binaries: []install.PathKanderBinary{
				{Path: "/usr/local/bin/kander", Version: "1.0.0"},
				{Path: "/home/u/bin/kander", Version: "0.9.0"},
				{Path: "/opt/homebrew/bin/kander", Resolved: "/opt/homebrew/Cellar/kander/1.0.0/bin/kander", Version: "1.0.0", Brew: true},
			},
			answers:     []string{"/home/u/bin/kander"},
			wantHealthy: false,
			wantRemoved: []string{"/usr/local/bin/kander"},
			wantText:    "brew uninstall kander",
		},
		{
			name: "keep brew removes non-brew",
			binaries: []install.PathKanderBinary{
				{Path: "/opt/homebrew/bin/kander", Version: "1.0.0", Brew: true},
				{Path: "/usr/local/bin/kander", Version: "0.9.0"},
			},
			answers:     []string{"/opt/homebrew/bin/kander"},
			wantHealthy: false,
			wantRemoved: []string{"/usr/local/bin/kander"},
		},
		{
			name: "skip removes nothing",
			binaries: []install.PathKanderBinary{
				{Path: "/usr/local/bin/kander", Version: "1.0.0"},
				{Path: "/home/u/bin/kander", Version: "0.9.0"},
			},
			answers:     []string{""},
			wantHealthy: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inventory := slices.Clone(tc.binaries)
			stubKanderInventoryPtr(t, &inventory)
			var upgraded, removed []string
			stubBrewUpgrade(t, &upgraded, tc.brewErr)
			stubAskChoice(t, tc.answers)
			stubRemoval(t, &removed, nil)
			var healthy bool
			text := reportText(CaptureReport(func() { healthy = reportPathKanders(true, inventory) }))
			testassert.Eq(t, healthy, tc.wantHealthy)
			testassert.Len(t, upgraded, tc.wantUpgrade)
			testassert.True(t, slices.Equal(removed, tc.wantRemoved), "removed=%v want %v", removed, tc.wantRemoved)
			if tc.wantText != "" {
				testassert.Contains(t, text, tc.wantText)
			}
		})
	}
}

// A successful keep-one that leaves a single file flips the report healthy.
func TestReportPathKandersHealthyAfterCleanup(t *testing.T) {
	inventory := []install.PathKanderBinary{
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
		{Path: "/home/u/bin/kander", Version: "0.9.0"},
	}
	stubKanderInventoryPtr(t, &inventory)
	stubAskChoice(t, []string{"/home/u/bin/kander"})
	var removed []string
	old := removeKanderBinary
	removeKanderBinary = func(path string) error {
		removed = append(removed, path)
		inventory = []install.PathKanderBinary{{Path: "/home/u/bin/kander", Version: "0.9.0"}}
		return nil
	}
	t.Cleanup(func() { removeKanderBinary = old })
	var healthy bool
	CaptureReport(func() { healthy = reportPathKanders(true, inventory) })
	testassert.True(t, healthy, "cleanup leaving one binary must report healthy")
	testassert.DeepEq(t, removed, []string{"/usr/local/bin/kander"})
}

// A successful brew upgrade re-probes before the keep-one question.
func TestReportPathKandersReprobesAfterBrewUpgrade(t *testing.T) {
	before := []install.PathKanderBinary{
		{Path: "/opt/homebrew/bin/kander", Version: "0.9.0", Brew: true},
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
	}
	after := []install.PathKanderBinary{
		{Path: "/opt/homebrew/bin/kander", Version: "1.0.0", Brew: true},
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
	}
	inventory := before
	stubKanderInventoryPtr(t, &inventory)
	var brewRan bool
	oldUpgrade := runBrewUpgrade
	runBrewUpgrade = func(string) error { brewRan = true; inventory = after; return nil }
	t.Cleanup(func() { runBrewUpgrade = oldUpgrade })
	var seenChoices [][]choice
	oldAsk := askKanderChoice
	askKanderChoice = func(_ string, choices []choice, _ string) (string, error) {
		seenChoices = append(seenChoices, choices)
		if len(choices) > 2 {
			return choices[0].Value, nil
		}
		return "upgrade", nil
	}
	t.Cleanup(func() { askKanderChoice = oldAsk })
	var removed []string
	oldRemove := removeKanderBinary
	removeKanderBinary = func(path string) error { removed = append(removed, path); inventory = after[:1]; return nil }
	t.Cleanup(func() { removeKanderBinary = oldRemove })

	var healthy bool
	CaptureReport(func() { healthy = reportPathKanders(true, before) })
	testassert.True(t, brewRan)
	testassert.Len(t, seenChoices, 2)
	// The keep-one question must offer the post-upgrade inventory.
	var keepChoices []choice
	for _, c := range seenChoices {
		if len(c) > 2 {
			keepChoices = c
		}
	}
	testassert.Len(t, keepChoices, 3)
	testassert.Eq(t, keepChoices[0].Value, "/opt/homebrew/bin/kander")
	testassert.True(t, healthy, "keeping brew after upgrade leaves one binary -> healthy")
	testassert.DeepEq(t, removed, []string{"/usr/local/bin/kander"})
}

// refreshEnv isolates a version refresh: a temporary HOME, client home, and scope config, the
// running version set to 2.0.0, and the running binary taken as the global entry.
type refreshEnv struct {
	home, client string
	paths        config.InstallPaths
}

func newRefreshEnv(t *testing.T) refreshEnv {
	t.Helper()
	home, client, _ := isolatedMenuHome(t)
	t.Chdir(t.TempDir())
	stubRunningVersion(t, "2.0.0")
	versionRefreshInjected.Store(true)
	oldGlobal := runningFromGlobalEntry
	runningFromGlobalEntry = func() (bool, error) { return true, nil }
	stubDoctorAgentChoice(t, func(string, []choice, string) (string, error) {
		t.Fatal("the version refresh asked a question")
		return "", nil
	})
	t.Cleanup(func() {
		versionRefreshInjected.Store(false)
		runningFromGlobalEntry = oldGlobal
	})
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	return refreshEnv{home: home, client: client, paths: paths}
}

// newRefreshGitEnv sets up a POSIX version-refresh fixture with a registered Git repo, a
// recorded scan PATH, and a recorded CLAUDE_CONFIG_DIR distinct from this process's env.
func newRefreshGitEnv(t *testing.T, withClaude bool) (env refreshEnv, recorded, recordedPath, repo string, oldScan time.Time) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a POSIX script")
	}
	env = newRefreshEnv(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	recorded = t.TempDir()
	if withClaude {
		testkit.WriteExecutable(t, recorded, "claude", "#!/bin/sh\nexit 0\n")
	}
	recordedPath = recorded + string(os.PathListSeparator) + filepath.Dir(git)
	t.Setenv("PATH", filepath.Dir(git))
	t.Setenv("CLAUDE_CONFIG_DIR", "/process/claude")
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	saveConfig(t, cfg)
	repo = testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "app")))
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(env.client, "http://hosts:7878", "app", repo, time.Now())))
	oldScan = time.Now().Add(-time.Hour)
	testassert.NoErr(t, remote.StoreHostScan(env.client, remote.HostScan{
		ScannedAt: oldScan, Path: recordedPath,
		Projects: []remote.ProjectScan{{
			ServerURL: "http://hosts:7878", Project: "app",
			Agents:    []remote.AgentScan{{Name: "claude", Path: "/gone/claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/recorded/claude"}}},
			Launchers: []string{},
		}},
	}))
	return env, recorded, recordedPath, repo, oldScan
}

// registerUnscannedProject registers a project without a recorded scan, which the refresh leaves
// pending for doctor.
func (e refreshEnv) registerUnscannedProject(t *testing.T) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(e.client, "http://127.0.0.1:7878", "app", t.TempDir(), time.Now())))
}

func (e refreshEnv) recorded(t *testing.T) string {
	t.Helper()
	record, err := remote.ReadHostRecord(e.client)
	testassert.NoErr(t, err)
	return record.Version
}

func (e refreshEnv) entry() string {
	return filepath.Join(e.paths.RulesDir, "KANDER-AGENTS.md")
}

func refreshNoticeCodes(r VersionRefresh) []string {
	var codes []string
	for _, notice := range r.Notices() {
		codes = append(codes, notice.Code)
	}
	return codes
}

// A version host.json does not record refreshes once: the rules, the leader skill, the version,
// and the removal of the startup file earlier releases wrote. The next call finds it current.
func TestVersionRefreshRunsOnceAndRecordsTheVersion(t *testing.T) {
	env := newRefreshEnv(t)
	testassert.NoErr(t, os.MkdirAll(filepath.Join(env.home, ".claude"), 0o755))
	startup := filepath.Join(env.paths.RulesDir, "kander-startup-state.json")
	testkit.WriteFile(t, startup, `{"version":"1.9.0"}`)
	keep := filepath.Join(env.paths.RulesDir, "notes.txt")
	testkit.WriteFile(t, keep, "mine")

	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone)
	testassert.True(t, got.Ran())
	testassert.Len(t, got.Failures, 0)
	testassert.DeepEq(t, refreshNoticeCodes(got), []string{NoticeVersionRefreshed})
	testassert.Eq(t, env.recorded(t), "2.0.0")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(env.entry())), "rules entry")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(env.paths.RulesDir, "leader", "leader.md"))), "leader.md in rules root")
	assertNotExists(t, filepath.Join(env.home, ".claude", "skills"), "version refresh wrote into ~/.claude/skills")
	assertNotExists(t, startup, "the startup file stays")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(keep)), "another file of the rules directory was removed")
	testassert.NoErr(t, os.Remove(env.entry()))
	again := RefreshForVersion()
	testassert.Eq(t, again.Status, VersionRefreshCurrent)
	testassert.False(t, again.Ran())
	testassert.Len(t, again.Notices(), 0)
	assertNotExists(t, env.entry(), "a current version refreshed again")
}

// A failed step records nothing and reports the failure; the next call tries again.
func TestVersionRefreshFailureRecordsNothingAndRetries(t *testing.T) {
	env := newRefreshEnv(t)
	testkit.WriteFile(t, env.paths.RulesDir, "not a directory")
	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshFailed)
	testassert.True(t, got.Ran())
	testassert.NotEq(t, len(got.Failures), 0)
	testassert.DeepEq(t, refreshNoticeCodes(got), []string{NoticeVersionRefreshFailed})
	testassert.NotContains(t, got.Notices()[0].Text, "\n", "the summary is not one line")
	testassert.Eq(t, env.recorded(t), "")
	testassert.NoErr(t, os.Remove(env.paths.RulesDir))
	testassert.Eq(t, RefreshForVersion().Status, VersionRefreshDone)
	testassert.Eq(t, env.recorded(t), "2.0.0")
}

// A rule file changed locally is backed up and replaced without a question, and a pending item
// does not fail the refresh, which records the version and asks nothing.
func TestVersionRefreshPendingItemsAreNotFailures(t *testing.T) {
	env := newRefreshEnv(t)
	testassert.Eq(t, RefreshForVersion().Status, VersionRefreshDone)
	testkit.WriteFile(t, env.entry(), "my own rules\n")
	env.registerUnscannedProject(t)
	version.Version = "2.1.0"
	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone)
	testassert.Len(t, got.Failures, 0)
	testassert.Len(t, got.Pending, 1)
	testassert.NotEq(t, testkit.ReadFile(t, env.entry()), "my own rules\n", "the modified rule file was not replaced")
	testassert.Contains(t, got.Notices()[0].Text, got.Pending[0], "the summary leaves the pending item out")
	testassert.Eq(t, env.recorded(t), "2.1.0")
}

// The refresh writes no file of the Git checkout it runs in, even one bound to a project with an
// overlay and a registration on this host.
func TestVersionRefreshWritesNoGitRepository(t *testing.T) {
	env := newRefreshEnv(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	saveConfig(t, cfg)
	repo := testkit.InitGitRepo(t,
		testkit.WithDir(filepath.Join(t.TempDir(), "app")),
		testkit.WithFiles(map[string]string{config.OverlayFilename: `{"project":{"name":"app"}}`, "AGENTS.md": "# App\n"}),
		testkit.WithInitialCommit(),
	)
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(env.client, "http://hosts:7878", "app", repo, time.Now())))
	testassert.NoErr(t, remote.StoreHostScan(env.client, remote.HostScan{Path: os.Getenv("PATH"), Projects: []remote.ProjectScan{}}))
	t.Chdir(repo)
	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone)
	testassert.Len(t, got.Pending, 0)
	testassert.Eq(t, testkit.RunGit(t, repo, "status", "--porcelain", "--ignored"), "", "the refresh changed the checkout")
}

// The scan of the refresh resolves the agents with the PATH and the config_home.env values
// host.json recorded, not with this process's, and keeps both.
func TestVersionRefreshScansWithTheRecordedPath(t *testing.T) {
	env, recorded, recordedPath, _, oldScan := newRefreshGitEnv(t, true)
	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone)
	testassert.Len(t, got.Pending, 0)
	record, err := remote.ReadHostRecord(env.client)
	testassert.NoErr(t, err)
	testassert.Eq(t, record.Scan.Path, recordedPath)
	testassert.True(t, record.Scan.ScannedAt.After(oldScan))
	scan, _ := record.ScanOf("http://hosts:7878", "app")
	index := slices.IndexFunc(scan.Agents, func(a remote.AgentScan) bool { return a.Name == "claude" })
	testassert.True(t, index >= 0, "claude is missing: %+v", scan.Agents)
	testassert.Eq(t, scan.Agents[index].Path, filepath.Join(recorded, "claude"))
	testassert.Eq(t, scan.Agents[index].Env["CLAUDE_CONFIG_DIR"], "/recorded/claude")
}

// A registered project without a recorded PATH skips the scan and names kander doctor as pending;
// the refresh still completes.
func TestVersionRefreshWithoutRecordedPathSkipsTheScan(t *testing.T) {
	env := newRefreshEnv(t)
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(env.client, "http://hosts:7878", "app", t.TempDir(), time.Now())))
	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone)
	testassert.True(t, slices.Contains(got.Pending, config.Text("versionrefresh.scan_needs_doctor")), "refresh = %+v", got)
	record, err := remote.ReadHostRecord(env.client)
	testassert.NoErr(t, err)
	testassert.Nil(t, record.Scan)
}

// A binary that is not the global entry only names the mismatch: nothing is written.
func TestVersionRefreshOutsideTheGlobalEntryOnlyReports(t *testing.T) {
	env := newRefreshEnv(t)
	runningFromGlobalEntry = func() (bool, error) { return false, nil }
	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshNotGlobalEntry)
	testassert.False(t, got.Ran())
	notices := got.Notices()
	testassert.Len(t, notices, 1)
	testassert.Eq(t, notices[0].Code, NoticeVersionRefreshSkipped)
	testassert.NotContains(t, notices[0].Text, "\n")
	for _, path := range []string{env.paths.RulesDir, env.client} {
		assertNotExists(t, path, "%s was written", path)
	}
	runningFromGlobalEntry = func() (bool, error) { return false, errors.New("unreadable") }
	got = RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshCheckFailed)
	testassert.False(t, got.Ran())
	testassert.Eq(t, refreshNoticeCodes(got)[0], NoticeVersionRefreshFailed)
}

// A process that finds the lock taken neither waits nor refreshes; after the lock is free, one
// that finds the version already recorded under the lock does not refresh either.
func TestVersionRefreshSkipsWhenTheLockIsTaken(t *testing.T) {
	env := newRefreshEnv(t)
	release, taken, err := remote.TryVersionRefreshLock(env.client)
	testassert.NoErr(t, err)
	testassert.True(t, taken)
	done := make(chan VersionRefresh, 1)
	go func() { done <- RefreshForVersion() }()
	select {
	case got := <-done:
		testassert.Eq(t, got.Status, VersionRefreshBusy)
		testassert.Len(t, got.Notices(), 0)
	case <-time.After(30 * time.Second):
		t.Fatal("the refresh waited for the lock")
	}
	release()
	assertNotExists(t, env.paths.RulesDir, "a refresh without the lock wrote")
	testassert.Eq(t, env.recorded(t), "", "a refresh without the lock recorded the version")

	// The global entry check runs before the lock: a process that refreshed in between is seen
	// by the second read.
	runningFromGlobalEntry = func() (bool, error) {
		testassert.NoErr(t, remote.RecordHostVersion(env.client, "2.0.0"))
		return true, nil
	}
	testassert.Eq(t, RefreshForVersion().Status, VersionRefreshCurrent)
	assertNotExists(t, env.paths.RulesDir, "the second read under the lock did not stop the refresh")
}

// The refresh never reads the terminal and prints nothing itself: with a modified rule file and a
// project scan left to doctor, it returns with the scan pending, and a stdin that never answers
// does not hold it.
func TestVersionRefreshAsksNothing(t *testing.T) {
	env := newRefreshEnv(t)
	testassert.Eq(t, RefreshForVersion().Status, VersionRefreshDone)
	testkit.WriteFile(t, env.entry(), "changed\n")
	env.registerUnscannedProject(t)
	version.Version = "2.1.0"
	stdinR, stdinW, err := os.Pipe()
	testassert.NoErr(t, err)
	defer stdinW.Close()
	defer stdinR.Close()
	oldStdin := os.Stdin
	os.Stdin = stdinR
	defer func() { os.Stdin = oldStdin }()

	var got VersionRefresh
	finished := make(chan struct{})
	stdout, stderr := captureProcessOutput(t, func() {
		go func() { got = RefreshForVersion(); close(finished) }()
		select {
		case <-finished:
		case <-time.After(60 * time.Second):
			t.Fatal("the refresh waited for input")
		}
	})
	testassert.Eq(t, stdout, "")
	testassert.Eq(t, stderr, "")
	testassert.Eq(t, got.Status, VersionRefreshDone)
	testassert.NotEq(t, len(got.Pending), 0)
}

// captureProcessOutput runs f with os.Stdout and os.Stderr connected to pipes and returns what
// was written to them.
func captureProcessOutput(t *testing.T, f func()) (stdout, stderr string) {
	t.Helper()
	read := func(r *os.File, into *string, done chan<- struct{}) {
		data, _ := io.ReadAll(r)
		*into = string(data)
		close(done)
	}
	outR, outW, err := os.Pipe()
	testassert.NoErr(t, err)
	errR, errW, err := os.Pipe()
	testassert.NoErr(t, err)
	outDone, errDone := make(chan struct{}), make(chan struct{})
	go read(outR, &stdout, outDone)
	go read(errR, &stderr, errDone)
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	defer func() {
		os.Stdout, os.Stderr = oldOut, oldErr
		_ = outW.Close()
		_ = errW.Close()
		<-outDone
		<-errDone
		_ = outR.Close()
		_ = errR.Close()
	}()
	f()
	return stdout, stderr
}

// The refresh leaves what earlier releases wrote into agent directories to doctor: it removes
// no global reference, deletes no old marker, and reports no cleanup notice.
func TestVersionRefreshLeavesTheLegacyCleanupToDoctor(t *testing.T) {
	env := newRefreshEnv(t)
	marker := filepath.Join(env.paths.RulesDir, "kander-global-cleanup.json")
	testkit.WriteFile(t, marker, `{"version":2,"config_dirs":[]}`+"\n")
	claude := filepath.Join(env.home, ".claude", "CLAUDE.md")
	reference := "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n"
	testkit.WriteFile(t, claude, reference)
	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone)
	testassert.Eq(t, testkit.ReadFile(t, claude), reference)
	testassert.NoErr(t, testassert.ErrOf(os.Lstat(marker)), "refresh removed the old marker")
	testassert.DeepEq(t, refreshNoticeCodes(got), []string{NoticeVersionRefreshed})
}

// An agent that the recorded PATH does not resolve during one refresh, and a project whose
// configuration cannot be read during it, lose no config_home.env value: the snapshot stays in
// host.json, and the next refresh resolves the agent with its recorded value again.
func TestVersionRefreshKeepsTheEnvSnapshotWhileAnAgentIsUnavailable(t *testing.T) {
	env, recorded, recordedPath, repo, _ := newRefreshGitEnv(t, false)
	claudeOf := func() (remote.AgentScan, bool) {
		t.Helper()
		record, err := remote.ReadHostRecord(env.client)
		testassert.NoErr(t, err)
		testassert.Eq(t, record.Scan.Path, recordedPath)
		testassert.Eq(t, record.Scan.Env["CLAUDE_CONFIG_DIR"], "/recorded/claude")
		scan, _ := record.ScanOf("http://hosts:7878", "app")
		index := slices.IndexFunc(scan.Agents, func(a remote.AgentScan) bool { return a.Name == "claude" })
		if index < 0 {
			return remote.AgentScan{}, false
		}
		return scan.Agents[index], true
	}

	// claude is not on the recorded PATH: it leaves the agent list, its value stays.
	testassert.Eq(t, RefreshForVersion().Status, VersionRefreshDone)
	testassert.False(t, testassert.OkOf(claudeOf()), "an unresolvable agent is listed")

	// The project configuration cannot be read: nothing of it is scanned, the value stays.
	overlay := filepath.Join(repo, config.OverlayFilename)
	testkit.WriteFile(t, overlay, "{")
	version.Version = "2.1.0"
	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone)
	testassert.Len(t, got.Pending, 1)
	claudeOf()

	// Both recover: claude resolves again with its recorded value, not this process's.
	testassert.NoErr(t, os.Remove(overlay))
	testkit.WriteExecutable(t, recorded, "claude", "#!/bin/sh\nexit 0\n")
	version.Version = "2.2.0"
	got = RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone)
	testassert.Len(t, got.Pending, 0)
	agent, ok := claudeOf()
	testassert.True(t, ok)
	testassert.Eq(t, agent.Path, filepath.Join(recorded, "claude"))
	testassert.Eq(t, agent.Env["CLAUDE_CONFIG_DIR"], "/recorded/claude")
}

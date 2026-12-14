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
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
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
	remaining := append([]string{}, answers...)
	askKanderChoice = func(prompt string, choices []choice, defaultValue string) (string, error) {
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
	var parts []string
	for _, line := range lines {
		parts = append(parts, line.Text)
	}
	return strings.Join(parts, "\n")
}

func TestReportPathKandersSingleIsQuiet(t *testing.T) {
	binaries := []install.PathKanderBinary{{Path: "/usr/local/bin/kander", Version: "1.0.0"}}
	stubKanderInventory(t, binaries)
	lines := CaptureReport(func() {
		testassert.True(t, reportPathKanders(true, binaries), "single binary must report healthy")
	})
	testassert.Eq(t, len(lines), 0, "single binary printed %v, want silence", lines)
}

func TestReportPathKandersListsAndHintsNonInteractive(t *testing.T) {
	binaries := []install.PathKanderBinary{
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
		{Path: "/opt/homebrew/bin/kander", Version: "0.9.0", Brew: true},
	}
	stubKanderInventory(t, binaries)
	var healthy bool
	lines := CaptureReport(func() { healthy = reportPathKanders(false, binaries) })
	testassert.False(t, healthy, "duplicates must report unhealthy")
	text := reportText(lines)
	for _, want := range []string{"/usr/local/bin/kander", "/opt/homebrew/bin/kander", "kander doctor"} {
		testassert.Contains(t, text, want, "report missing %q:\n%s", want, text)
	}
}

func TestReportPathKandersOffersBrewUpgrade(t *testing.T) {
	t.Run("kander formula", func(t *testing.T) {
		binaries := []install.PathKanderBinary{
			{Path: "/opt/homebrew/bin/kander", Resolved: "/opt/homebrew/Cellar/kander/0.9.0/bin/kander", Version: "0.9.0", Brew: true},
			{Path: "/usr/local/bin/kander", Resolved: "/usr/local/bin/kander", Version: "1.0.0"},
		}
		stubKanderInventory(t, binaries)
		var upgraded []string
		stubBrewUpgrade(t, &upgraded, nil)
		stubAskChoice(t, []string{"upgrade", ""})
		var removed []string
		stubRemoval(t, &removed, nil)
		lines := CaptureReport(func() { reportPathKanders(true, binaries) })
		testassert.DeepEq(t, upgraded, []string{install.BrewFormulaStable}, "upgraded=%v, want [kander]", upgraded)
		if !strings.Contains(reportText(lines), "brew upgrade kander") {
			t.Fatalf("missing brew upgrade kander hint:\n%s", reportText(lines))
		}
	})

	t.Run("kander-beta formula", func(t *testing.T) {
		binaries := []install.PathKanderBinary{
			{Path: "/opt/homebrew/bin/kander", Resolved: "/opt/homebrew/Cellar/kander-beta/2.0.0-beta.4/bin/kander", Version: "2.0.0-beta.4", Brew: true},
			{Path: "/usr/local/bin/kander", Resolved: "/usr/local/bin/kander", Version: "2.0.0-beta.5"},
		}
		stubKanderInventory(t, binaries)
		var upgraded []string
		stubBrewUpgrade(t, &upgraded, nil)
		stubAskChoice(t, []string{"upgrade", "/usr/local/bin/kander"})
		var removed []string
		stubRemoval(t, &removed, nil)
		lines := CaptureReport(func() { reportPathKanders(true, binaries) })
		testassert.DeepEq(t, upgraded, []string{install.BrewFormulaBeta}, "upgraded=%v, want [kander-beta]", upgraded)
		text := reportText(lines)
		for _, want := range []string{"brew upgrade kander-beta", "brew uninstall kander-beta"} {
			testassert.Contains(t, text, want, "report lacks %q:\n%s", want, text)
		}
	})

	t.Run("brew 1.x kander coexisting with running direct v2 prerelease still uses kander", func(t *testing.T) {
		oldVersion := version.Version
		version.Version = "2.0.0-beta.5"
		t.Cleanup(func() { version.Version = oldVersion })
		binaries := []install.PathKanderBinary{
			{Path: "/opt/homebrew/bin/kander", Resolved: "/opt/homebrew/Cellar/kander/1.6.3/bin/kander", Version: "1.6.3", Brew: true},
			{Path: "/usr/local/bin/kander", Resolved: "/usr/local/bin/kander", Version: "2.0.0-beta.5"},
		}
		stubKanderInventory(t, binaries)
		var upgraded []string
		stubBrewUpgrade(t, &upgraded, nil)
		stubAskChoice(t, []string{"upgrade", "/usr/local/bin/kander"})
		var removed []string
		stubRemoval(t, &removed, nil)
		lines := CaptureReport(func() { reportPathKanders(true, binaries) })
		testassert.DeepEq(t, upgraded, []string{install.BrewFormulaStable}, "upgraded=%v, want [kander]", upgraded)
		text := reportText(lines)
		testassert.NotContains(t, text, "kander-beta", "unexpected kander-beta mention for Cellar/kander:\n%s", text)
		for _, want := range []string{"brew upgrade kander", "brew uninstall kander"} {
			testassert.Contains(t, text, want, "report lacks %q:\n%s", want, text)
		}
	})
}

func TestReportPathKandersSkipsBrewUpgrade(t *testing.T) {
	binaries := []install.PathKanderBinary{
		{Path: "/opt/homebrew/bin/kander", Resolved: "/opt/homebrew/Cellar/kander/0.9.0/bin/kander", Version: "0.9.0", Brew: true},
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
	}
	stubKanderInventory(t, binaries)
	var upgraded []string
	stubBrewUpgrade(t, &upgraded, nil)
	stubAskChoice(t, []string{"skip", ""})
	var removed []string
	stubRemoval(t, &removed, nil)
	CaptureReport(func() { reportPathKanders(true, binaries) })
	testassert.Eq(t, len(upgraded), 0, "skip answer must not run brew upgrade: %v", upgraded)
}

func TestReportPathKandersBrewFailureWarns(t *testing.T) {
	binaries := []install.PathKanderBinary{
		{Path: "/opt/homebrew/bin/kander", Resolved: "/opt/homebrew/Cellar/kander/0.9.0/bin/kander", Version: "0.9.0", Brew: true},
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
	}
	stubKanderInventory(t, binaries)
	var upgraded []string
	stubBrewUpgrade(t, &upgraded, errors.New("brew missing"))
	stubAskChoice(t, []string{"upgrade", ""})
	var removed []string
	stubRemoval(t, &removed, nil)
	var healthy bool
	lines := CaptureReport(func() { healthy = reportPathKanders(true, binaries) })
	testassert.False(t, healthy || len(upgraded) != 1, "failed brew upgrade: healthy=%v upgraded=%v", healthy, upgraded)
	if !strings.Contains(reportText(lines), "brew upgrade failed") {
		t.Fatalf("missing failure warning:\n%s", reportText(lines))
	}
}

func TestReportPathKandersKeepOneRemovesOthers(t *testing.T) {
	inventory := []install.PathKanderBinary{
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
		{Path: "/home/u/bin/kander", Version: "0.9.0"},
		{Path: "/opt/homebrew/bin/kander", Resolved: "/opt/homebrew/Cellar/kander/1.0.0/bin/kander", Version: "1.0.0", Brew: true},
	}
	stubKanderInventoryPtr(t, &inventory)
	var upgraded []string
	stubBrewUpgrade(t, &upgraded, nil)
	stubAskChoice(t, []string{"/home/u/bin/kander"})
	var removed []string
	stubRemoval(t, &removed, nil)
	var lines []ReportLine
	var healthy bool
	lines = CaptureReport(func() { healthy = reportPathKanders(true, inventory) })
	want := []string{"/usr/local/bin/kander"}
	testassert.DeepEq(t, removed, want, "removed %v, want %v", removed, want)
	testassert.Eq(t, len(upgraded), 0, "brew at latest must not trigger upgrade: %v", upgraded)
	if !strings.Contains(reportText(lines), "brew uninstall kander") {
		t.Fatalf("kept-nonbrew choice must hint brew uninstall kander:\n%s", reportText(lines))
	}
	testassert.False(t, healthy, "stale inventory still holding duplicates must report unhealthy")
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
	testassert.DeepEq(t, removed, []string{"/usr/local/bin/kander"}, "removed %v", removed)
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
	old := runBrewUpgrade
	runBrewUpgrade = func(string) error {
		brewRan = true
		inventory = after
		return nil
	}
	t.Cleanup(func() { runBrewUpgrade = old })
	var seenChoices [][]choice
	oldAsk := askKanderChoice
	askKanderChoice = func(prompt string, choices []choice, defaultValue string) (string, error) {
		seenChoices = append(seenChoices, choices)
		if len(choices) > 2 {
			return choices[0].Value, nil
		}
		return "upgrade", nil
	}
	t.Cleanup(func() { askKanderChoice = oldAsk })
	var removed []string
	oldRemove := removeKanderBinary
	removeKanderBinary = func(path string) error {
		removed = append(removed, path)
		inventory = after[:1]
		return nil
	}
	t.Cleanup(func() { removeKanderBinary = oldRemove })
	var healthy bool
	lines := CaptureReport(func() { healthy = reportPathKanders(true, before) })
	if !brewRan || len(seenChoices) != 2 {
		t.Fatalf("brew=%v prompts=%d", brewRan, len(seenChoices))
	}
	// The keep-one question must offer the post-upgrade inventory.
	var keepChoices []choice
	for _, c := range seenChoices {
		if len(c) > 2 {
			keepChoices = c
		}
	}
	testassert.False(t, len(keepChoices) != 3 || keepChoices[0].Value != "/opt/homebrew/bin/kander", "keep-one choices = %+v", keepChoices)
	_ = lines
	testassert.True(t, healthy, "keeping brew after upgrade leaves one binary -> healthy")
	testassert.DeepEq(t, removed, []string{"/usr/local/bin/kander"}, "removed %v", removed)
}

func TestReportPathKandersKeepBrewRemovesNonBrew(t *testing.T) {
	binaries := []install.PathKanderBinary{
		{Path: "/opt/homebrew/bin/kander", Version: "1.0.0", Brew: true},
		{Path: "/usr/local/bin/kander", Version: "0.9.0"},
	}
	stubKanderInventory(t, binaries)
	stubAskChoice(t, []string{"/opt/homebrew/bin/kander"})
	var removed []string
	stubRemoval(t, &removed, nil)
	CaptureReport(func() { reportPathKanders(true, binaries) })
	want := []string{"/usr/local/bin/kander"}
	testassert.DeepEq(t, removed, want, "removed %v, want %v", removed, want)
}

func TestReportPathKandersSkipRemovesNothing(t *testing.T) {
	binaries := []install.PathKanderBinary{
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
		{Path: "/home/u/bin/kander", Version: "0.9.0"},
	}
	stubKanderInventory(t, binaries)
	stubAskChoice(t, []string{""})
	var removed []string
	stubRemoval(t, &removed, nil)
	CaptureReport(func() { reportPathKanders(true, binaries) })
	testassert.Eq(t, len(removed), 0, "skip answer removed %v", removed)
}

// refreshEnv isolates a version refresh: a temporary HOME, client home, and scope config, the
// running version set to 2.0.0, and the running binary taken as the global entry.
type refreshEnv struct {
	home, client string
	paths        config.InstallPaths
}

func newRefreshEnv(t *testing.T) refreshEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	client := filepath.Join(t.TempDir(), "client")
	t.Setenv(remote.EnvClientHome, client)
	t.Setenv(config.EnvConfig, filepath.Join(home, ".config", "kander", "config.json"))
	t.Chdir(t.TempDir())
	oldVersion := version.Version
	version.Version = "2.0.0"
	versionRefreshInjected.Store(true)
	oldGlobal := runningFromGlobalEntry
	runningFromGlobalEntry = func() (bool, error) { return true, nil }
	oldAsk := askDoctorAgentChoice
	askDoctorAgentChoice = func(string, []choice, string) (string, error) {
		t.Fatal("the version refresh asked a question")
		return "", nil
	}
	t.Cleanup(func() {
		version.Version = oldVersion
		versionRefreshInjected.Store(false)
		runningFromGlobalEntry = oldGlobal
		askDoctorAgentChoice = oldAsk
	})
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	return refreshEnv{home: home, client: client, paths: paths}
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
	testassert.NoErr(t, os.MkdirAll(env.paths.RulesDir, 0o755))
	startup := filepath.Join(env.paths.RulesDir, "kander-startup-state.json")
	testassert.NoErr(t, os.WriteFile(startup, []byte(`{"version":"1.9.0"}`), 0o644))
	keep := filepath.Join(env.paths.RulesDir, "notes.txt")
	testassert.NoErr(t, os.WriteFile(keep, []byte("mine"), 0o644))

	got := RefreshForVersion()
	testassert.False(t, got.Status != VersionRefreshDone || !got.Ran() || len(got.Failures) > 0, "refresh = %+v", got)
	if codes := refreshNoticeCodes(got); len(codes) != 1 || codes[0] != NoticeVersionRefreshed {
		t.Fatalf("notices = %v", codes)
	}
	if env.recorded(t) != "2.0.0" {
		t.Fatalf("recorded %q", env.recorded(t))
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(env.entry())), "rules entry")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(env.paths.RulesDir, "leader", "leader.md"))), "leader.md in rules root")
	if _, err := os.Lstat(filepath.Join(env.home, ".claude", "skills")); !os.IsNotExist(err) {
		t.Fatalf("version refresh wrote into ~/.claude/skills: %v", err)
	}
	if _, err := os.Lstat(startup); !os.IsNotExist(err) {
		t.Fatalf("the startup file stays: %v", err)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(keep)), "another file of the rules directory was removed")
	testassert.NoErr(t, os.Remove(env.entry()))
	if again := RefreshForVersion(); again.Status != VersionRefreshCurrent || again.Ran() || len(again.Notices()) != 0 {
		t.Fatalf("second refresh = %+v", again)
	}
	if _, err := os.Stat(env.entry()); !os.IsNotExist(err) {
		t.Fatal("a current version refreshed again")
	}
}

// A failed step records nothing and reports the failure; the next call tries again.
func TestVersionRefreshFailureRecordsNothingAndRetries(t *testing.T) {
	env := newRefreshEnv(t)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(env.paths.RulesDir), 0o755))
	testassert.NoErr(t, os.WriteFile(env.paths.RulesDir, []byte("not a directory"), 0o644))
	got := RefreshForVersion()
	testassert.False(t, got.Status != VersionRefreshFailed || !got.Ran() || len(got.Failures) == 0, "refresh = %+v", got)
	if codes := refreshNoticeCodes(got); len(codes) != 1 || codes[0] != NoticeVersionRefreshFailed {
		t.Fatalf("notices = %v", codes)
	}
	testassert.NotContains(t, got.Notices()[0].Text, "\n", "the summary is not one line")
	if env.recorded(t) != "" {
		t.Fatalf("a failed refresh recorded %q", env.recorded(t))
	}
	testassert.NoErr(t, os.Remove(env.paths.RulesDir))
	if again := RefreshForVersion(); again.Status != VersionRefreshDone {
		t.Fatalf("retry = %+v", again)
	}
	if env.recorded(t) != "2.0.0" {
		t.Fatalf("recorded %q after the retry", env.recorded(t))
	}
}

// A rule file changed locally is backed up and replaced without a question, and a pending item
// does not fail the refresh, which records the version and asks nothing.
func TestVersionRefreshPendingItemsAreNotFailures(t *testing.T) {
	env := newRefreshEnv(t)
	if got := RefreshForVersion(); got.Status != VersionRefreshDone {
		t.Fatalf("first refresh = %+v", got)
	}
	testassert.NoErr(t, os.WriteFile(env.entry(), []byte("my own rules\n"), 0o644))
	env.registerUnscannedProject(t)
	version.Version = "2.1.0"
	got := RefreshForVersion()
	testassert.False(t, got.Status != VersionRefreshDone || len(got.Failures) > 0 || len(got.Pending) != 1, "refresh = %+v", got)
	if data, err := os.ReadFile(env.entry()); err != nil || string(data) == "my own rules\n" {
		t.Fatalf("the modified rule file was not replaced: %q %v", data, err)
	}
	testassert.Contains(t, got.Notices()[0].Text, got.Pending[0], "the summary leaves the pending item out")
	if env.recorded(t) != "2.1.0" {
		t.Fatalf("recorded %q", env.recorded(t))
	}
}

// The refresh writes no file of the Git checkout it runs in, even one bound to a project with an
// overlay and a registration on this host.
func TestVersionRefreshWritesNoGitRepository(t *testing.T) {
	env := newRefreshEnv(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	repo := filepath.Join(t.TempDir(), "app")
	if out, err := exec.Command(git, "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	overlay := `{"project":{"name":"app"}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(repo, config.OverlayFilename), []byte(overlay), 0o644))
	testassert.NoErr(t, os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("# App\n"), 0o644))
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "init"}} {
		if out, err := exec.Command(git, append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(env.client, "http://hosts:7878", "app", repo, time.Now())))
	testassert.NoErr(t, remote.StoreHostScan(env.client, remote.HostScan{Path: os.Getenv("PATH"), Projects: []remote.ProjectScan{}}))
	t.Chdir(repo)
	if got := RefreshForVersion(); got.Status != VersionRefreshDone || len(got.Pending) > 0 {
		t.Fatalf("refresh = %+v", got)
	}
	out, err := exec.Command(git, "-C", repo, "status", "--porcelain", "--ignored").CombinedOutput()
	testassert.False(t, err != nil || len(out) != 0, "the refresh changed the checkout: %v\n%s", err, out)
}

// The scan of the refresh resolves the agents with the PATH and the config_home.env values
// host.json recorded, not with this process's, and keeps both.
func TestVersionRefreshScansWithTheRecordedPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a POSIX script")
	}
	env := newRefreshEnv(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	recorded := t.TempDir()
	testassert.NoErr(t, os.WriteFile(filepath.Join(recorded, "claude"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	recordedPath := recorded + string(os.PathListSeparator) + filepath.Dir(git)
	t.Setenv("PATH", filepath.Dir(git))
	t.Setenv("CLAUDE_CONFIG_DIR", "/process/claude")
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	repo := filepath.Join(t.TempDir(), "app")
	if out, err := exec.Command(git, "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(env.client, "http://hosts:7878", "app", repo, time.Now())))
	old := remote.HostScan{ScannedAt: time.Now().Add(-time.Hour), Path: recordedPath, Projects: []remote.ProjectScan{{
		ServerURL: "http://hosts:7878", Project: "app",
		Agents:    []remote.AgentScan{{Name: "claude", Path: "/gone/claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/recorded/claude"}}},
		Launchers: []string{},
	}}}
	testassert.NoErr(t, remote.StoreHostScan(env.client, old))

	if got := RefreshForVersion(); got.Status != VersionRefreshDone || len(got.Pending) > 0 {
		t.Fatalf("refresh = %+v", got)
	}
	record, err := remote.ReadHostRecord(env.client)
	testassert.NoErr(t, err)
	testassert.False(t, record.Scan.Path != recordedPath || !record.Scan.ScannedAt.After(old.ScannedAt), "scan path %q at %v", record.Scan.Path, record.Scan.ScannedAt)
	scan, _ := record.ScanOf("http://hosts:7878", "app")
	index := slices.IndexFunc(scan.Agents, func(a remote.AgentScan) bool { return a.Name == "claude" })
	testassert.False(t, index < 0, "claude is missing: %+v", scan.Agents)
	agent := scan.Agents[index]
	testassert.False(t, agent.Path != filepath.Join(recorded, "claude") || agent.Env["CLAUDE_CONFIG_DIR"] != "/recorded/claude", "claude = %+v", agent)
}

// A registered project without a recorded PATH skips the scan and names kander doctor as pending;
// the refresh still completes.
func TestVersionRefreshWithoutRecordedPathSkipsTheScan(t *testing.T) {
	env := newRefreshEnv(t)
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(env.client, "http://hosts:7878", "app", t.TempDir(), time.Now())))
	got := RefreshForVersion()
	testassert.False(t, got.Status != VersionRefreshDone || !slices.Contains(got.Pending, config.Text("versionrefresh.scan_needs_doctor")), "refresh = %+v", got)
	record, err := remote.ReadHostRecord(env.client)
	testassert.False(t, err != nil || record.Scan != nil, "scan = %+v %v", record.Scan, err)
}

// A binary that is not the global entry only names the mismatch: nothing is written.
func TestVersionRefreshOutsideTheGlobalEntryOnlyReports(t *testing.T) {
	env := newRefreshEnv(t)
	runningFromGlobalEntry = func() (bool, error) { return false, nil }
	got := RefreshForVersion()
	testassert.False(t, got.Status != VersionRefreshNotGlobalEntry || got.Ran(), "refresh = %+v", got)
	notices := got.Notices()
	testassert.False(t, len(notices) != 1 || notices[0].Code != NoticeVersionRefreshSkipped || strings.Contains(notices[0].Text, "\n"), "notices = %+v", notices)
	for _, path := range []string{env.paths.RulesDir, env.client} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("%s was written: %v", path, err)
		}
	}
	runningFromGlobalEntry = func() (bool, error) { return false, errors.New("unreadable") }
	got = RefreshForVersion()
	testassert.False(t, got.Status != VersionRefreshCheckFailed || got.Ran() || refreshNoticeCodes(got)[0] != NoticeVersionRefreshFailed, "refresh with an unreadable entry = %+v", got)
}

// A process that finds the lock taken neither waits nor refreshes; after the lock is free, one
// that finds the version already recorded under the lock does not refresh either.
func TestVersionRefreshSkipsWhenTheLockIsTaken(t *testing.T) {
	env := newRefreshEnv(t)
	release, taken, err := remote.TryVersionRefreshLock(env.client)
	testassert.False(t, err != nil || !taken, "lock: %v %v", taken, err)
	done := make(chan VersionRefresh, 1)
	go func() { done <- RefreshForVersion() }()
	select {
	case got := <-done:
		testassert.False(t, got.Status != VersionRefreshBusy || len(got.Notices()) != 0, "refresh = %+v", got)
	case <-time.After(30 * time.Second):
		t.Fatal("the refresh waited for the lock")
	}
	release()
	if _, err := os.Lstat(env.paths.RulesDir); !os.IsNotExist(err) {
		t.Fatalf("a refresh without the lock wrote: %v", err)
	}
	testassert.Eq(t, env.recorded(t), "", "a refresh without the lock recorded the version")

	// The global entry check runs before the lock: a process that refreshed in between is seen
	// by the second read.
	runningFromGlobalEntry = func() (bool, error) {
		testassert.NoErr(t, remote.RecordHostVersion(env.client, "2.0.0"))
		return true, nil
	}
	if got := RefreshForVersion(); got.Status != VersionRefreshCurrent {
		t.Fatalf("refresh after another process = %+v", got)
	}
	if _, err := os.Lstat(env.paths.RulesDir); !os.IsNotExist(err) {
		t.Fatal("the second read under the lock did not stop the refresh")
	}
}

// The refresh never reads the terminal and prints nothing itself: with a modified rule file and a
// project scan left to doctor, it returns with the scan pending, and a stdin that never answers
// does not hold it.
func TestVersionRefreshAsksNothing(t *testing.T) {
	env := newRefreshEnv(t)
	if got := RefreshForVersion(); got.Status != VersionRefreshDone {
		t.Fatalf("first refresh = %+v", got)
	}
	testassert.NoErr(t, os.WriteFile(env.entry(), []byte("changed\n"), 0o644))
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
	testassert.False(t, stdout != "" || stderr != "", "the refresh printed: stdout=%q stderr=%q", stdout, stderr)
	testassert.False(t, got.Status != VersionRefreshDone || len(got.Pending) == 0, "refresh = %+v", got)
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
	testassert.NoErr(t, os.MkdirAll(env.paths.RulesDir, 0o755))
	marker := filepath.Join(env.paths.RulesDir, "kander-global-cleanup.json")
	testassert.NoErr(t, os.WriteFile(marker, []byte(`{"version":2,"config_dirs":[]}`+"\n"), 0o644))
	claude := filepath.Join(env.home, ".claude", "CLAUDE.md")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(claude), 0o755))
	reference := "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n"
	testassert.NoErr(t, os.WriteFile(claude, []byte(reference), 0o644))
	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone, "refresh = %+v", got)
	if data, _ := os.ReadFile(claude); string(data) != reference {
		t.Fatalf("CLAUDE.md = %q", data)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Lstat(marker)), "refresh removed the old marker")
	if codes := refreshNoticeCodes(got); !slices.Equal(codes, []string{NoticeVersionRefreshed}) {
		t.Fatalf("notices = %v", codes)
	}
}

// An agent that the recorded PATH does not resolve during one refresh, and a project whose
// configuration cannot be read during it, lose no config_home.env value: the snapshot stays in
// host.json, and the next refresh resolves the agent with its recorded value again.
func TestVersionRefreshKeepsTheEnvSnapshotWhileAnAgentIsUnavailable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a POSIX script")
	}
	env := newRefreshEnv(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	recorded := t.TempDir()
	recordedPath := recorded + string(os.PathListSeparator) + filepath.Dir(git)
	t.Setenv("PATH", filepath.Dir(git))
	t.Setenv("CLAUDE_CONFIG_DIR", "/process/claude")
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	repo := filepath.Join(t.TempDir(), "app")
	if out, err := exec.Command(git, "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(env.client, "http://hosts:7878", "app", repo, time.Now())))
	testassert.NoErr(t, // A record of the previous release: the values live only in the agent entries.
		remote.StoreHostScan(env.client, remote.HostScan{Path: recordedPath, Projects: []remote.ProjectScan{{
			ServerURL: "http://hosts:7878", Project: "app",
			Agents:    []remote.AgentScan{{Name: "claude", Path: "/gone/claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/recorded/claude"}}},
			Launchers: []string{},
		}}}))
	claudeOf := func() (remote.AgentScan, bool) {
		t.Helper()
		record, err := remote.ReadHostRecord(env.client)
		testassert.NoErr(t, err)
		testassert.False(t, record.Scan.Path != recordedPath || record.Scan.Env["CLAUDE_CONFIG_DIR"] != "/recorded/claude", "scan path %q env %v", record.Scan.Path, record.Scan.Env)
		scan, _ := record.ScanOf("http://hosts:7878", "app")
		index := slices.IndexFunc(scan.Agents, func(a remote.AgentScan) bool { return a.Name == "claude" })
		if index < 0 {
			return remote.AgentScan{}, false
		}
		return scan.Agents[index], true
	}

	// claude is not on the recorded PATH: it leaves the agent list, its value stays.
	if got := RefreshForVersion(); got.Status != VersionRefreshDone {
		t.Fatalf("refresh = %+v", got)
	}
	testassert.False(t, testassert.OkOf(claudeOf()), "an unresolvable agent is listed")

	// The project configuration cannot be read: nothing of it is scanned, the value stays.
	overlay := filepath.Join(repo, config.OverlayFilename)
	testassert.NoErr(t, os.WriteFile(overlay, []byte("{"), 0o644))
	version.Version = "2.1.0"
	if got := RefreshForVersion(); got.Status != VersionRefreshDone || len(got.Pending) != 1 {
		t.Fatalf("refresh with an unreadable configuration = %+v", got)
	}
	claudeOf()
	testassert.

		// Both recover: claude resolves again with its recorded value, not this process's.
		NoErr(t, os.Remove(overlay))
	testassert.NoErr(t, os.WriteFile(filepath.Join(recorded, "claude"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	version.Version = "2.2.0"
	if got := RefreshForVersion(); got.Status != VersionRefreshDone || len(got.Pending) > 0 {
		t.Fatalf("refresh after the recovery = %+v", got)
	}
	agent, ok := claudeOf()
	testassert.False(t, !ok || agent.Path != filepath.Join(recorded, "claude") || agent.Env["CLAUDE_CONFIG_DIR"] != "/recorded/claude", "claude = %+v %v", agent, ok)
}

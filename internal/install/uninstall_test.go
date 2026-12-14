package install

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

// jsonText encodes value as --json writes it (no HTML escaping), so a Windows path keeps its
// backslashes doubled in the expected text.
func jsonText(t *testing.T, value string) string {
	t.Helper()
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	testassert.NoErr(t, encoder.Encode(value))
	return strings.TrimSuffix(buf.String(), "\n")
}

// fakeBackground is the local server and worker a test pretends to run. Stopping one records
// its kind; a kind in fail fails.
type fakeBackground struct {
	home, dataDir string
	stopped       []string
	fail          map[string]error
	leases        []UninstallLease
}

func (f *fakeBackground) inspect(context.Context) UninstallBackground {
	stop := func(kind string) func(context.Context) error {
		return func(context.Context) error {
			f.stopped = append(f.stopped, kind)
			return f.fail[kind]
		}
	}
	return UninstallBackground{
		Processes: []UninstallProcess{
			{Kind: UninstallServer, PID: 101, Where: "http://127.0.0.1:7878", Stop: stop(UninstallServer)},
			{Kind: UninstallWorker, PID: 202, Where: f.home, Stop: stop(UninstallWorker)},
		},
		Leases:        f.leases,
		ClientHome:    f.home,
		ServerDataDir: f.dataDir,
	}
}

// uninstallFixture installs Kander into a test home, copies a kander binary into the global
// bin directory, and replaces the parts of uninstall that would reach real processes and
// binaries. writes collects every path the uninstall file layer changes.
type uninstallFixture struct {
	home    string
	paths   config.InstallPaths
	entry   string
	bg      *fakeBackground
	writes  []string
	version string
}

func newUninstallFixture(t *testing.T) *uninstallFixture {
	t.Helper()
	home := setupInstallHome(t)
	paths := installForUninstall(t, home)
	f := &uninstallFixture{home: home, paths: paths, version: "kander 2.0.0"}
	f.bg = &fakeBackground{home: filepath.Join(paths.ShareDir, "client"), dataDir: filepath.Join(home, ".local", "share", "kander-server")}
	f.entry = filepath.Join(paths.BinDir, binaryName())
	writeIntegrateFile(t, f.entry, "binary")
	// The preserved directories hold data uninstall must neither change nor delete.
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	writeIntegrateFile(t, filepath.Join(f.bg.home, "client-id"), "c-host\n")
	writeIntegrateFile(t, filepath.Join(f.bg.dataDir, "kanban", "board.json"), "{}\n")
	saved := []any{inspectUninstallBackground, uninstallVersion, findBrewKander, uninstallPackaged, uninstallWriteObserver, uninstallTerminal}
	inspectUninstallBackground = f.bg.inspect
	uninstallVersion = func(path string) (string, error) {
		testassert.CheckEq(t, path, f.entry, "probed %s, want the global entry", path)
		return f.version, nil
	}
	findBrewKander = func() (BrewKander, bool) { return BrewKander{}, false }
	uninstallPackaged = func() bool { return false }
	uninstallWriteObserver = func(path string) { f.writes = append(f.writes, path) }
	uninstallTerminal = func() bool { return false }
	t.Cleanup(func() {
		inspectUninstallBackground = saved[0].(func(context.Context) UninstallBackground)
		uninstallVersion = saved[1].(func(string) (string, error))
		findBrewKander = saved[2].(func() (BrewKander, bool))
		uninstallPackaged = saved[3].(func() bool)
		uninstallWriteObserver, _ = saved[4].(func(string))
		uninstallTerminal = saved[5].(func() bool)
	})
	return f
}

// preserved are the data directories of the fixture.
func (f *uninstallFixture) preserved() []string {
	return []string{filepath.Dir(f.paths.ConfigPath), f.paths.ShareDir, f.bg.dataDir}
}

func TestUninstallPlanListsEverything(t *testing.T) {
	f := newUninstallFixture(t)
	f.bg.leases = []UninstallLease{
		{ProjectID: "p-1", TaskID: "20261127-a-task", Kind: "task", Generation: 2, AgentPID: 909},
		{ProjectID: "p-1", TaskID: "20261127-g-group", Kind: "group", Generation: 1},
	}
	text := planText(PlanUninstall(context.Background(), f.paths))
	for _, want := range []string{
		config.Text("install.uninstall_plan_stop", config.Text("install.uninstall_process_server", "http://127.0.0.1:7878", "101")),
		config.Text("install.uninstall_plan_stop", config.Text("install.uninstall_process_worker", f.bg.home, "202")),
		config.Text("install.uninstall_plan_remove", f.entry),
		config.Text("install.uninstall_plan_remove", RulesEntry(f.paths)),
		config.Text("install.uninstall_plan_keep", filepath.Dir(f.paths.ConfigPath), config.Text("install.uninstall_keep_config")),
		config.Text("install.uninstall_plan_keep", f.paths.ShareDir, config.Text("install.uninstall_keep_share")),
		config.Text("install.uninstall_plan_keep", f.bg.dataDir, config.Text("install.uninstall_keep_server")),
		config.Text("install.uninstall_lease_agent", "p-1", "20261127-a-task", 2, "task", 909),
		config.Text("install.uninstall_lease", "p-1", "20261127-g-group", 1, "group"),
		config.Text("install.uninstall_lease_impact"),
		config.Text("install.uninstall_kept_repositories"),
	} {
		testassert.CheckContains(t, text, want, "plan lacks %q:\n%s", want, text)
	}
}

func TestUninstallStopsDeletesAndKeepsTheData(t *testing.T) {
	f := newUninstallFixture(t)
	f.bg.leases = []UninstallLease{{ProjectID: "p-1", TaskID: "20261127-a-task", Kind: "task", Generation: 2}}
	config0 := readBytes(t, f.paths.ConfigPath)
	code, stdout, _ := commandtest.Capture(func() int { return commandtest.Run(NewUninstallCommand(), "--yes") })
	testassert.Eq(t, code, 0, "code=%d\n%s", code, stdout)
	testassert.Eq(t, // Leases in use do not refuse the uninstall; both processes are stopped in plan order.
		strings.Join(f.bg.stopped, ","), "server,worker", "stopped=%v", f.bg.stopped)
	for _, gone := range []string{f.entry, f.paths.RulesDir} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Errorf("%s kept: %v", gone, err)
		}
	}
	testassert.Eq(t, readBytes(t, f.paths.ConfigPath), config0, "config.json changed")
	for _, path := range f.writes {
		for _, dir := range f.preserved() {
			testassert.CheckFalse(t, within(path, dir), "uninstall changed %s inside the preserved %s", path, dir)
		}
	}
	testassert.CheckEq(t, f.writes[len(f.writes)-1], f.entry, "the binary is not deleted last: %v", f.writes)
	testassert.CheckTrue(t, strings.HasSuffix(strings.TrimSpace(stdout), config.Text("install.uninstall_kept_repositories")), "output does not end with what stays:\n%s", stdout)
}

func TestUninstallGoesOnAfterAFailedStop(t *testing.T) {
	f := newUninstallFixture(t)
	f.bg.fail = map[string]error{UninstallServer: errors.New("server stuck")}
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(NewUninstallCommand(), "--yes") })
	testassert.Eq(t, code, 1, "code=%d", code)
	testassert.Eq(t, strings.Join(f.bg.stopped, ","), "server,worker", "stopped=%v", f.bg.stopped)
	if _, err := os.Lstat(f.entry); !os.IsNotExist(err) {
		t.Fatalf("the binary stayed after a failed stop: %v", err)
	}
	server := config.Text("install.uninstall_process_server", "http://127.0.0.1:7878", "101")
	testassert.False(t, !strings.Contains(stdout, config.Text("install.uninstall_stop_failed", server, "server stuck")) || !strings.Contains(stderr, "server stuck"), "failure not reported:\n%s\n%s", stdout, stderr)
}

func TestUninstallRefusesWithoutConfirmation(t *testing.T) {
	f := newUninstallFixture(t)
	code, _, stderr := commandtest.Capture(func() int { return commandtest.Run(NewUninstallCommand(), "--json") })
	testassert.False(t, code != 2 || !strings.Contains(stderr, "interactive_required"), "code=%d stderr=%s", code, stderr)
	testassert.Eq(t, commandtest.Run(NewUninstallCommand()), 2, "no terminal without --yes: code")
	testassert.False(t, len(f.bg.stopped) != 0 || len(f.writes) != 0, "a refused uninstall changed something: stopped=%v writes=%v", f.bg.stopped, f.writes)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(f.entry)))
}

func TestUninstallJSONResult(t *testing.T) {
	f := newUninstallFixture(t)
	f.bg.fail = map[string]error{UninstallWorker: errors.New("lock held")}
	f.bg.leases = []UninstallLease{{ProjectID: "p-1", TaskID: "20261127-a-task", Kind: "task", Generation: 2}}
	code, stdout, _ := commandtest.Capture(func() int { return commandtest.Run(NewUninstallCommand(), "--json", "--yes") })
	testassert.Eq(t, code, 1, "code=%d\n%s", code, stdout)
	var result struct {
		Items    []uninstallItem  `json:"items"`
		Leases   []UninstallLease `json:"leases"`
		Failures []string         `json:"failures"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	actions := map[string]int{}
	for _, item := range result.Items {
		actions[item.Action]++
		testassert.CheckFalse(t, item.Action == "stop" && (item.Process == "" || item.PID == 0 || item.Path != ""), "stop item=%+v", item)
		testassert.CheckFalse(t, item.Action != "stop" && item.Path == "", "item without a path: %+v", item)
	}
	for _, action := range []string{"stop", "remove", "edit", "keep"} {
		testassert.CheckNotEq(t, actions[action], 0, "no %s item: %+v", action, result.Items)
	}
	testassert.False(t, len(result.Leases) != 1 || len(result.Failures) != 1 || !strings.Contains(result.Failures[0], "lock held"), "leases=%+v failures=%v", result.Leases, result.Failures)
}

func TestUninstallBinaryOwnership(t *testing.T) {
	f := newUninstallFixture(t)
	reasons := func() map[string]UninstallItem {
		out := map[string]UninstallItem{}
		for _, item := range planBinaryRemoval(f.paths) {
			out[item.Path] = item
		}
		return out
	}

	f.version = "something else 1.0"
	if item := reasons()[f.entry]; item.Action != UninstallKeep || !strings.Contains(item.Reason, "something else 1.0") {
		t.Fatalf("not a kander binary: %+v", item)
	}

	f.version = "kander 2.0.0"
	uninstallPackaged = func() bool { return true }
	for path, item := range reasons() {
		testassert.False(t, item.Action != UninstallSkip || item.Reason != config.Text("install.uninstall_binary_msix"), "MSIX install: %s %+v", path, item)
	}
	uninstallPackaged = func() bool { return false }

	if runtime.GOOS == "windows" {
		return
	}
	// A Homebrew entry is a link into a Cellar; it stays and the plan names brew uninstall with its formula.
	cellar := filepath.Join(f.home, "homebrew", "Cellar", "kander", "2.0.0", "bin", "kander")
	writeIntegrateFile(t, cellar, "binary")
	testassert.NoErr(t, os.Remove(f.entry))
	testassert.NoErr(t, os.Symlink(cellar, f.entry))
	if item := reasons()[f.entry]; item.Action != UninstallSkip || item.Reason != config.Text("install.uninstall_binary_brew", BrewFormulaStable) {
		t.Fatalf("Homebrew link: %+v", item)
	}
	// A kander-beta Cellar link names kander-beta.
	betaCellar := filepath.Join(f.home, "homebrew", "Cellar", "kander-beta", "2.0.0-beta.5", "bin", "kander")
	writeIntegrateFile(t, betaCellar, "binary")
	testassert.NoErr(t, os.Remove(f.entry))
	testassert.NoErr(t, os.Symlink(betaCellar, f.entry))
	if item := reasons()[f.entry]; item.Action != UninstallSkip || item.Reason != config.Text("install.uninstall_binary_brew", BrewFormulaBeta) {
		t.Fatalf("Homebrew beta link: %+v", item)
	}
	// When a Homebrew 1.x kander on PATH coexists with a running direct v2 prerelease,
	// the formula comes from the Cellar path (kander), not from the running version.
	oldVersion, oldExe := version.Version, uninstallExecutable
	t.Cleanup(func() { version.Version, uninstallExecutable = oldVersion, oldExe })
	version.Version = "2.0.0-beta.5"
	directBin := filepath.Join(f.home, "direct", "kander")
	writeIntegrateFile(t, directBin, "binary")
	uninstallExecutable = func() (string, error) { return directBin, nil }
	brewStableCellar := filepath.Join(f.home, "homebrew", "Cellar", "kander", "1.6.3", "bin", "kander")
	writeIntegrateFile(t, brewStableCellar, "binary")
	testassert.NoErr(t, os.Chmod(brewStableCellar, 0o755))
	brewBinDir := filepath.Join(f.home, "homebrew", "bin")
	testassert.NoErr(t, os.MkdirAll(brewBinDir, 0o755))
	brewLink := filepath.Join(brewBinDir, "kander")
	testassert.NoErr(t, os.Symlink(brewStableCellar, brewLink))
	t.Setenv("PATH", brewBinDir)
	findBrewKander = searchBrewKander
	testassert.NoErr(t, os.Remove(f.entry))
	writeIntegrateFile(t, f.entry, "binary")
	f.version = "kander 2.0.0-beta.5"
	got := reasons()
	if item := got[brewLink]; item.Action != UninstallSkip || item.Reason != config.Text("install.uninstall_binary_brew", BrewFormulaStable) {
		t.Fatalf("coexisting brew 1.x kander with running v2 beta: %+v", item)
	}
	if item := got[f.entry]; item.Action != UninstallRemove {
		t.Fatalf("direct global entry: %+v", item)
	}
	findBrewKander = func() (BrewKander, bool) { return BrewKander{}, false }
	// Any other link is never followed.
	other := filepath.Join(f.home, "elsewhere", "kander")
	writeIntegrateFile(t, other, "binary")
	testassert.NoErr(t, os.Remove(f.entry))
	testassert.NoErr(t, os.Symlink(other, f.entry))
	if item := reasons()[f.entry]; item.Action != UninstallKeep {
		t.Fatalf("other link: %+v", item)
	}
	testassert.NoErr(t, ApplyUninstall(context.Background(), PlanUninstall(context.Background(), f.paths), &bytes.Buffer{}))
	testassert.False(t, readBytes(t, other) != "binary" || readBytes(t, cellar) != "binary", "deleted through a link")
}

func TestUninstallRenamesABusyBinaryAside(t *testing.T) {
	f := newUninstallFixture(t)
	savedBusy, savedAside, savedRemove, savedStart := fileIsBusy, asideOnBusy, removeEntry, startDeferredDelete
	t.Cleanup(func() {
		fileIsBusy, asideOnBusy, removeEntry, startDeferredDelete = savedBusy, savedAside, savedRemove, savedStart
	})
	busy := errors.New("in use")
	fileIsBusy = func(err error) bool { return errors.Is(err, busy) }
	asideOnBusy = func() bool { return true }
	removeEntry = func(root, path string) (bool, error) {
		if path == f.entry {
			return false, busy
		}
		return savedRemove(root, path)
	}
	var started []string
	startDeferredDelete = func(path string, pid int) error {
		testassert.CheckEq(t, pid, os.Getpid(), "helper waits for pid %d", pid)
		started = append(started, path)
		return nil
	}
	item := UninstallItem{Action: UninstallRemove, Path: f.entry}
	var out bytes.Buffer
	outcome, err := removeBinary(item, &out)
	testassert.NoErr(t, err)
	aside := f.entry + ".old"
	if _, err := os.Lstat(f.entry); !os.IsNotExist(err) {
		t.Fatalf("the entry name stays: %v", err)
	}
	if readBytes(t, aside) != "binary" || len(started) != 1 || started[0] != aside {
		t.Fatalf("aside=%q started=%v", readBytes(t, aside), started)
	}
	testassert.False(t, outcome == nil || outcome.Action != UninstallRemove || outcome.Path != aside, "outcome=%+v", outcome)
	if !strings.Contains(out.String(), config.Text("install.uninstall_binary_deferred", f.entry, aside)) {
		t.Fatalf("output=%s", out.String())
	}

	// Without the helper the leftover path is reported.
	writeIntegrateFile(t, f.entry, "binary")
	startDeferredDelete = func(string, int) error { return errHelper }
	out.Reset()
	outcome, err = removeBinary(item, &out)
	testassert.NoErr(t, err)
	if !strings.Contains(out.String(), aside) || !strings.Contains(out.String(), errHelper.Error()) {
		t.Fatalf("leftover not reported: %s", out.String())
	}
	testassert.False(t, outcome == nil || outcome.Action != UninstallKeep || outcome.Path != aside || !strings.Contains(outcome.Reason, errHelper.Error()), "outcome=%+v", outcome)
	testassert.NoErr(t, // The --json result carries the leftover with its reason.
		os.Remove(aside))
	writeIntegrateFile(t, f.entry, "binary")
	code, stdout, _ := commandtest.Capture(func() int { return commandtest.Run(NewUninstallCommand(), "--json", "--yes") })
	testassert.Eq(t, code, 0, "code=%d\n%s", code, stdout)
	var result struct {
		Items []uninstallItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	var left *uninstallItem
	for i, entry := range result.Items {
		if entry.Path == aside {
			left = &result.Items[i]
		}
	}
	testassert.False(t, left == nil || left.Action != "keep" || !strings.Contains(left.Reason, errHelper.Error()), "leftover missing from the JSON result: %+v", result.Items)
}

var errHelper = errors.New("powershell.exe not found")

func TestEncodePowerShell(t *testing.T) {
	script := "Remove-Item -LiteralPath 'C:\\Users\\o''neil\\kander.exe.old'"
	data, err := base64.StdEncoding.DecodeString(encodePowerShell(script))
	testassert.False(t, err != nil || len(data)%2 != 0, "data=%v err=%v", data, err)
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
	}
	if got := string(utf16.Decode(units)); got != script {
		t.Fatalf("decoded %q", got)
	}
}

// The managed services are listed and unregistered before the processes are stopped, so no
// service manager starts them again.
func TestUninstallUnregistersServicesFirst(t *testing.T) {
	f := newUninstallFixture(t)
	saved := inspectUninstallServices
	t.Cleanup(func() { inspectUninstallServices = saved })
	unit := filepath.Join(f.home, ".config", "systemd", "user", "kander-worker.service")
	inspectUninstallServices = func(context.Context) ([]UninstallService, error) {
		return []UninstallService{{Kind: UninstallWorker, Location: unit, Unregister: func(context.Context) error {
			f.bg.stopped = append(f.bg.stopped, "service")
			return nil
		}}}, nil
	}
	plan := PlanUninstall(context.Background(), f.paths)
	if text := planText(plan); !strings.Contains(text, config.Text("install.uninstall_plan_unregister", "worker", unit)) {
		t.Fatalf("plan lacks the service:\n%s", text)
	}
	code, stdout, _ := commandtest.Capture(func() int { return commandtest.Run(NewUninstallCommand(), "--yes", "--json") })
	testassert.Eq(t, code, 0, "code=%d\n%s", code, stdout)
	testassert.Eq(t, strings.Join(f.bg.stopped, ","), "service,server,worker", "order=%v", f.bg.stopped)
	testassert.Contains(t, stdout, `{"action":"unregister","path":`+jsonText(t, unit)+`,"service":"worker"}`, "the JSON result lacks the service:\n%s", stdout)
}

func TestRemoveRulesReferences(t *testing.T) {
	block := "## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry.\n"
	for _, tt := range []struct {
		name, text, want string
		removed          int
	}{
		{"appended block", "# Mine\n\n" + block, "# Mine\n", 1},
		{"claude import", "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n", "# Mine\n", 1},
		{"kander only", block, "", 1},
		{"block before heading", "a\n\n" + block + "\n# Next\nb\n", "a\n\n# Next\nb\n", 1},
		{"legacy and invalid", "# Mine\n\n@~/.agents/KANDER-AGENTS.md\n/gone/KANDER-AGENTS.md\n", "# Mine\n", 2},
		{"comment and prose stay", "<!-- @~/.agents/kander/KANDER-AGENTS.md -->\nSee ~/.agents/kander/KANDER-AGENTS.md for rules.\n", "", 0},
		{"no trailing newline", "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md", "# Mine", 1},
		{"comment on the command line", "@~/.agents/kander/KANDER-AGENTS.md <!-- user: run checks before committing -->\n", "<!-- user: run checks before committing -->\n", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, removed := RemoveRulesReferences(tt.text)
			want := tt.want
			if tt.removed == 0 {
				want = tt.text
			}
			testassert.False(t, got != want || removed != tt.removed, "got %q removed=%d, want %q removed=%d", got, removed, want, tt.removed)
		})
	}
}

// installForUninstall runs a global install over existing claude, codex, cursor, and pi
// config directories, then writes the global rules files an earlier release injected, and
// returns the install paths.
func installForUninstall(t *testing.T, home string) config.InstallPaths {
	t.Helper()
	for _, dir := range []string{".claude", ".codex", ".cursor", ".pi/agent"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(home, filepath.FromSlash(dir)), 0o755))
	}
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{Source: stubBinary(t)})))
	writeIntegrateFile(t, filepath.Join(home, ".claude", "CLAUDE.md"), globalBlock("claude"))
	writeIntegrateFile(t, filepath.Join(home, ".cursor", "rules", "kander.mdc"), alwaysApplyFrontmatter+globalBlock("cursor"))
	writeIntegrateFile(t, filepath.Join(home, ".pi", "agent", "AGENTS.md"), globalBlock("pi"))
	writeIntegrateFile(t, filepath.Join(home, ".codex", "AGENTS.md"), "# Personal codex rules\n\n"+globalBlock("codex"))
	writeIntegrateFile(t, filepath.Join(home, ".codex", "AGENTS.override.md"), "# Override\n\n"+globalBlock("codex"))
	released := []byte("// kander-rules uninstall fixture\n")
	withReleasedExtensionHash(t, released)
	writeIntegrateFile(t, filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts"), string(released))
	paths, _ := config.GlobalInstallPaths()
	seedLegacyLeaderSkill(t, filepath.Join(home, ".agents", "skills", leaderName), paths)
	return paths
}

func TestUninstallRemovesKanderWritesOnly(t *testing.T) {
	home := setupInstallHome(t)
	paths := installForUninstall(t, home)
	userFile := filepath.Join(paths.RulesDir, "notes.txt")
	writeIntegrateFile(t, userFile, "mine\n")
	piRules := filepath.Join(home, ".pi", "agent", "AGENTS.md")
	writeIntegrateFile(t, piRules, "# Pi\n\n"+readBytes(t, piRules))

	plan := PlanUninstall(context.Background(), paths)
	var out bytes.Buffer
	if err := ApplyUninstall(context.Background(), plan, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, gone := range []string{
		filepath.Join(home, ".claude", "CLAUDE.md"),
		filepath.Join(home, ".cursor", "rules", "kander.mdc"),
		filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts"),
		RulesEntry(paths),
		filepath.Join(paths.RulesDir, stateFileName),
		filepath.Join(paths.RulesDir, "snippets"),
	} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Errorf("%s still exists: %v", gone, err)
		}
	}
	for path, want := range map[string]string{
		filepath.Join(home, ".codex", "AGENTS.md"):          "# Personal codex rules\n",
		filepath.Join(home, ".codex", "AGENTS.override.md"): "# Override\n",
		piRules:  "# Pi\n",
		userFile: "mine\n",
	} {
		testassert.CheckEq(t, readBytes(t, path), want, "%s", path)
	}
	for _, kept := range []string{config.Text("install.uninstall_not_kander_file"), userFile} {
		if !strings.Contains(planText(plan), kept) {
			t.Errorf("plan does not report %q:\n%s", kept, planText(plan))
		}
	}
	testassert.

		// A later doctor repair restores the rules root but injects nothing.
		NoErr(t, testassert.ErrOf(RepairRules(paths)))
	if _, err := os.Lstat(filepath.Join(home, ".claude", "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatalf("doctor rewrote the claude reference: %v", err)
	}
}

func planText(plan UninstallPlan) string {
	var out bytes.Buffer
	printUninstallPlan(&out, plan)
	return out.String()
}

func TestUninstallKeepsModifiedExtensionAndEditsSymlinkedRules(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	home := setupInstallHome(t)
	paths := installForUninstall(t, home)
	ext := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
	writeIntegrateFile(t, ext, "// my edit\n")
	real := filepath.Join(home, "dotfiles", "CLAUDE.md")
	writeIntegrateFile(t, real, "# Dotfiles\n\n@~/.agents/kander/KANDER-AGENTS.md\n")
	link := filepath.Join(home, ".claude", "CLAUDE.md")
	testassert.NoErr(t, os.Remove(link))
	testassert.NoErr(t, os.Symlink(real, link))
	plan := PlanUninstall(context.Background(), paths)
	testassert.NoErr(t, ApplyUninstall(context.Background(), plan, &bytes.Buffer{}))
	testassert.Eq(t, readBytes(t, ext), "// my edit\n", "modified extension changed")
	testassert.Contains(t, planText(plan), config.Text("install.uninstall_extension_modified"), "modified extension not reported")
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlinked rules file removed: %v", err)
	}
	testassert.Eq(t, readBytes(t, real), "# Dotfiles\n", "symlinked rules file")
}

func TestUninstallRefusesSymlinkedRulesDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	elsewhere := filepath.Join(home, "elsewhere")
	writeIntegrateFile(t, filepath.Join(elsewhere, "KANDER-AGENTS.md"), "# victim\n")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(paths.RulesDir), 0o755))
	testassert.NoErr(t, os.Symlink(elsewhere, paths.RulesDir))
	plan := PlanUninstall(context.Background(), paths)
	testassert.NoErr(t, ApplyUninstall(context.Background(), plan, &bytes.Buffer{}))
	testassert.Eq(t, readBytes(t, filepath.Join(elsewhere, "KANDER-AGENTS.md")), "# victim\n", "deleted through the link")
	testassert.Contains(t, planText(plan), paths.RulesDir, "symlinked rules dir not reported")
}

func TestRunUninstallConfirmation(t *testing.T) {
	home := setupInstallHome(t)
	paths := installForUninstall(t, home)
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	terminal, in := false, ""
	uninstallTerminal = func() bool { return terminal }
	t.Cleanup(func() {
		uninstallTerminal = func() bool { return isTTY(os.Stdin) && isTTY(os.Stderr) }
		uninstallPromptIn, uninstallPromptOut = os.Stdin, os.Stderr
	})
	uninstallPromptOut = &bytes.Buffer{}
	run := func(args ...string) int {
		uninstallPromptIn = strings.NewReader(in)
		return commandtest.Run(NewUninstallCommand(), args...)
	}
	testassert.Eq(t, run(), 2, "no terminal without --yes: code")
	terminal, in = true, "n\n"
	testassert.Eq(t, run(), 1, "declined: code")
	in = "\n"
	testassert.Eq(t, run(), 1, "default answer: code")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(claude)), "declined uninstall changed files")
	in = "y\n"
	testassert.Eq(t, run(), 0, "confirmed: code")
	for _, gone := range []string{claude, paths.RulesDir} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s kept: %v", gone, err)
		}
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(paths.ShareDir)), "uninstall removed %s", paths.ShareDir)
	testassert.Eq(t, run("--force"), 2, "unknown option: code")
}

func TestUninstallEmptiesFileBehindSymlinkedDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	home := setupInstallHome(t)
	dotfiles := filepath.Join(home, "dotfiles", "codex")
	testassert.NoErr(t, os.MkdirAll(dotfiles, 0o755))
	testassert.NoErr(t, os.Symlink(dotfiles, filepath.Join(home, ".codex")))
	paths, _ := config.GlobalInstallPaths()
	real := filepath.Join(dotfiles, "AGENTS.md")
	writeIntegrateFile(t, real, globalBlock("codex"))
	plan := PlanUninstall(context.Background(), paths)
	testassert.NoErr(t, ApplyUninstall(context.Background(), plan, &bytes.Buffer{}))
	testassert.Eq(t, readBytes(t, real), "", "file behind the symlinked directory")
}

func TestCleanLegacyRemovesReferencesOnEveryRunAndTheOldMarker(t *testing.T) {
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	marker := filepath.Join(paths.RulesDir, globalCleanupFileName)
	writeIntegrateFile(t, marker, `{"version":2,"config_dirs":[]}`+"\n")
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	writeIntegrateFile(t, claude, "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n")

	first := CleanLegacy(paths)
	testassert.False(t, !first.Ran || first.Err != nil || !slices.Equal(first.Removed, []string{claude, marker}) || !first.GlobalRulesChanged, "first=%+v", first)
	testassert.Eq(t, readBytes(t, claude), "# Mine\n", "CLAUDE.md")
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatalf("old startup marker kept: %v", err)
	}
	// No marker skips the next run: a reference written afterwards is removed by the next doctor.
	writeIntegrateFile(t, claude, "@~/.agents/kander/KANDER-AGENTS.md\n")
	again := CleanLegacy(paths)
	testassert.False(t, !again.Ran || again.Err != nil || !slices.Equal(again.Removed, []string{claude}), "again=%+v", again)
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatalf("cleanup wrote a marker: %v", err)
	}
}

func TestCleanLegacySkipsWhileAnotherProcessHoldsTheLock(t *testing.T) {
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	writeIntegrateFile(t, claude, "@~/.agents/kander/KANDER-AGENTS.md\n")
	testassert.NoErr(t, fs.EnsureInheritedDirectoryPath(paths.RulesDir))
	lockPath := filepath.Join(paths.RulesDir, globalCleanupLockName)
	anchor, err := fileAnchor(lockPath)
	testassert.NoErr(t, err)
	file, err := fs.OpenLockFile(anchor, lockPath)
	testassert.NoErr(t, err)
	defer file.Close()
	lock, taken, err := fs.TryLockExclusive(file)
	testassert.False(t, err != nil || !taken, "lock taken=%v err=%v", taken, err)
	if result := CleanLegacy(paths); result.Ran || result.Err != nil {
		t.Fatalf("cleanup ran under another holder: %+v", result)
	}
	testassert.Contains(t, readBytes(t, claude), "KANDER-AGENTS.md", "file changed under another holder")
	testassert.NoErr(t, lock.Unlock())
	if result := CleanLegacy(paths); !result.Ran || len(result.Removed) != 1 {
		t.Fatalf("cleanup after release=%+v", result)
	}
}

func TestCleanLegacyFailureIsRetriedByTheNextRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	dir := filepath.Join(home, ".codex")
	writeIntegrateFile(t, filepath.Join(dir, "AGENTS.md"), "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n")
	testassert.NoErr(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if result := CleanLegacy(paths); !result.Ran || result.Err == nil {
		t.Fatalf("result=%+v", result)
	}
	testassert.NoErr(t, os.Chmod(dir, 0o755))
	if retry := CleanLegacy(paths); !retry.Ran || retry.Err != nil || len(retry.Removed) != 1 {
		t.Fatalf("retry=%+v", retry)
	}
}

// A global rules file that links to another account's file is edited in the real file; the
// link stays, and nothing is deleted through it.
func TestGlobalCleanupEditsTheRealFileOfALinkedRulesFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	real := filepath.Join(home, ".claude", "CLAUDE.md")
	writeIntegrateFile(t, real, "@~/.agents/kander/KANDER-AGENTS.md\n")
	account := filepath.Join(home, ".claude-account2")
	testassert.NoErr(t, os.MkdirAll(account, 0o755))
	link := filepath.Join(account, "CLAUDE.md")
	testassert.NoErr(t, os.Symlink(real, link))
	t.Setenv("CLAUDE_CONFIG_DIR", account)
	result := CleanLegacy(paths)
	testassert.False(t, result.Err != nil || len(result.Removed) != 1, "result=%+v", result)
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link removed: %v", err)
	}
	testassert.Eq(t, readBytes(t, real), "", "real file")
}

func TestGlobalCleanupKeepsUserContent(t *testing.T) {
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	codex := filepath.Join(home, ".codex", "AGENTS.md")
	body := "# Mine\n\nSee `~/.agents/kander/KANDER-AGENTS.md` for the workflow.\n\n<!-- @~/.agents/kander/KANDER-AGENTS.md -->\n"
	writeIntegrateFile(t, codex, body)
	if result := CleanLegacy(paths); result.Err != nil || result.Changed() {
		t.Fatalf("result=%+v", result)
	}
	testassert.Eq(t, readBytes(t, codex), body, "user content changed")
}

// A home with only the flat layout of earlier releases (~/.agents/KANDER-AGENTS.md, no
// ~/.agents/kander/) still has its global injection removed.
func TestCleanLegacyRunsForTheFlatLegacyLayout(t *testing.T) {
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	writeIntegrateFile(t, legacyRulesEntry(paths), "# Kander entry\n")
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	writeIntegrateFile(t, claude, "# Mine\n\n@~/.agents/KANDER-AGENTS.md\n")
	codex := filepath.Join(home, ".codex", "AGENTS.md")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(codex), 0o755))
	if runtime.GOOS != "windows" {
		testassert.NoErr(t, os.Symlink(legacyRulesEntry(paths), codex))
	}
	result := CleanLegacy(paths)
	testassert.False(t, !result.Ran || result.Err != nil || !slices.Contains(result.Removed, claude), "result=%+v", result)
	testassert.Eq(t, readBytes(t, claude), "# Mine\n", "CLAUDE.md")
	if runtime.GOOS != "windows" {
		if _, err := os.Lstat(codex); !os.IsNotExist(err) {
			t.Fatalf("link to the flat entry kept: %v", err)
		}
	}
}

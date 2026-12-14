package menu

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

// scriptUI answers the wizard from a script and records what it showed, in order.
type scriptUI struct {
	t       *testing.T
	answers []string
	shown   []string
	// defaults records the default of every Select and Input by title.
	defaults map[string]string
	bodies   map[string]string
	// options records the option values of every Select by title.
	options map[string][]string
}

func newScriptUI(t *testing.T, answers ...string) *scriptUI {
	return &scriptUI{t: t, answers: answers, defaults: map[string]string{}, bodies: map[string]string{}, options: map[string][]string{}}
}

func (u *scriptUI) next(title, value string) string {
	if len(u.answers) == 0 {
		u.t.Fatalf("the wizard asked %q after the script ended; shown=%v", title, u.shown)
	}
	answer := u.answers[0]
	u.answers = u.answers[1:]
	if answer == "" {
		return value
	}
	return answer
}

func (u *scriptUI) Note(title, body string) error {
	u.shown = append(u.shown, "note:"+title)
	u.bodies[title] = body
	return nil
}

func (u *scriptUI) Select(title, body string, options []install.WizardOption, value string) (string, error) {
	u.shown = append(u.shown, "select:"+title)
	u.defaults[title], u.bodies[title] = value, body
	for _, option := range options {
		u.options[title] = append(u.options[title], option.Value)
	}
	answer := u.next(title, value)
	if answer == "abort" {
		return "", install.ErrWizardCancelled
	}
	return answer, nil
}

func (u *scriptUI) Input(title, body, value string, validate func(string) error) (string, error) {
	u.shown = append(u.shown, "input:"+title)
	u.defaults[title] = value
	answer := u.next(title, value)
	if err := validate(answer); err != nil {
		u.t.Fatalf("the script answered %q to %q: %v", answer, title, err)
	}
	return answer, nil
}

// flowSeams replaces the copy, the doctor, the report, and the handoff of the install flow and
// records their order.
func flowSeams(t *testing.T) *[]string {
	t.Helper()
	order := &[]string{}
	saved := []any{installBinary, installRequest, installDoctor, installReport, installHandoff, installTools}
	installBinary = func(install.Request) (install.Result, error) {
		*order = append(*order, "copy")
		return install.Result{RunBinary: "/bin/kander"}, nil
	}
	installRequest = func() install.Request { return install.Request{} }
	installDoctor = func(run doctorRun, show func(ReportLine)) doctorOutcome {
		*order = append(*order, "steps")
		testassert.Eq(t, run.Source, SetupInstall, "source=%s", run.Source)
		// doctor shows its report while it runs, before it returns.
		show(ReportLine{Level: LevelOK, Text: "line"})
		*order = append(*order, "steps-end")
		return doctorOutcome{Healthy: true}
	}
	installReport = func(ReportLine) { *order = append(*order, "report") }
	installHandoff = func(string, string) error { *order = append(*order, "handoff"); return nil }
	installTools = func() TerminalTools { return TerminalTools{} }
	t.Cleanup(func() {
		installBinary = saved[0].(func(install.Request) (install.Result, error))
		installRequest = saved[1].(func() install.Request)
		installDoctor = saved[2].(func(doctorRun, func(ReportLine)) doctorOutcome)
		installReport = saved[3].(func(ReportLine))
		installHandoff = saved[4].(func(string, string) error)
		installTools = saved[5].(func() TerminalTools)
	})
	return order
}

// quietWizardLanguage keeps the process language while the wizard runs.
func quietWizardLanguage(t *testing.T) {
	t.Helper()
	install.SetWizardLanguageForTest(t, func(string) {})
}

// The language question comes before the notice, and the notice lists a worker the steps will
// restart.
func TestWizardLanguageComesFirstAndTheNoticeListsTheUpgrade(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	f := &fakeServices{worker: []processVersion{{Running: true, Version: "2.0.0-dev+8df9c3d", PID: 343061}}}
	stubServices(t, f)
	flowSeams(t)
	ui := newScriptUI(t, "", "remote", "http://lab5900:7878", "")
	runInstallFlow(ui, false)
	testassert.False(t, len(ui.shown) < 2 || ui.shown[0] != "select:"+config.Text("install.choose_language") || !strings.HasPrefix(ui.shown[1], "note:"), "shown=%v", ui.shown)
	body := ui.bodies[strings.TrimPrefix(ui.shown[1], "note:")]
	testassert.False(t, !strings.Contains(body, "2.0.0-dev+8df9c3d") || !strings.Contains(body, "343061"), "the notice misses the worker:\n%s", body)
}

// Cancelling on the confirmation page writes nothing into the home.
func TestWizardCancelWritesNothing(t *testing.T) {
	env := newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	order := flowSeams(t)
	before := snapshotTree(t, env.home)
	ui := newScriptUI(t, "", "local", "", "cancel")
	code, confirmed := runInstallFlow(ui, false)
	if confirmed || code == 0 || len(*order) != 0 {
		t.Fatalf("code=%d confirmed=%v order=%v", code, confirmed, *order)
	}
	if after := snapshotTree(t, env.home); !slices.Equal(before, after) {
		t.Fatalf("the home changed:\nbefore=%v\nafter=%v", before, after)
	}
	if _, err := os.Lstat(env.client); !os.IsNotExist(err) {
		t.Fatalf("the client home was created: %v", err)
	}
}

func snapshotTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, path+" "+info.ModTime().String()+" "+info.Mode().String())
		return nil
	})
	testassert.NoErr(t, err)
	return out
}

// An unreachable server shows the reason and offers another try; the wizard never reaches the
// confirmation page with it.
func TestWizardRefusesAnUnreachableServer(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	probeServer = checkServer
	flowSeams(t)
	unreachable := httptest.NewServer(http.NotFoundHandler())
	address := unreachable.URL
	unreachable.Close()
	ui := newScriptUI(t, "", "remote", address, "cancel")
	testassert.False(t, testassert.OkOf(runInstallFlow(ui, false)), "confirmed an unreachable server")
	title := config.Text("setup.wizard_test_failed")
	testassert.False(t, !slices.Contains(ui.shown, "select:"+title) || ui.bodies[title] == "", "no failure page: shown=%v", ui.shown)
	testassert.False(t, slices.Contains(ui.shown, "select:"+config.Text("setup.wizard_confirm")), "reached the confirmation: %v", ui.shown)
}

// A reachable server leads to the confirmation page.
func TestWizardConfirmsAReachableServer(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	probeServer = checkServer
	order := flowSeams(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0-beta.4"})
	}))
	t.Cleanup(server.Close)
	ui := newScriptUI(t, "", "remote", server.URL, "")
	testassert.True(t, testassert.OkOf(runInstallFlow(ui, false)), "not confirmed: shown=%v", ui.shown)
	if !slices.Contains(ui.shown, "select:"+config.Text("setup.wizard_confirm")) || len(*order) == 0 {
		t.Fatalf("shown=%v order=%v", ui.shown, *order)
	}
}

// The listen scope question offers 127.0.0.1:7878 and [::]:7878 with this host as the default,
// also when a server service without a worker service listens elsewhere, and warns against public
// servers; the accepted default is the listen address the steps get.
func TestWizardListenScope(t *testing.T) {
	for _, tc := range []struct {
		name    string
		defined bool
	}{{"server definition without a worker", true}, {"no definition", false}} {
		t.Run(tc.name, func(t *testing.T) {
			newSetupEnv(t)
			quietWizardLanguage(t)
			f := &fakeServices{}
			stubServices(t, f)
			lookupService = func(_ context.Context, kind svcinstall.Kind) (svcinstall.Installed, bool, error) {
				if tc.defined && kind == svcinstall.KindServer {
					return svcinstall.Installed{Kind: kind, Managed: true, Spec: svcinstall.Spec{Kind: kind, Args: []string{"server", "start", "--listen", "[::]:7979"}}}, true, nil
				}
				return svcinstall.Installed{}, false, nil
			}
			flowSeams(t)
			var listen string
			installDoctor = func(run doctorRun, _ func(ReportLine)) doctorOutcome {
				listen = run.Server.Listen
				return doctorOutcome{Healthy: true}
			}
			ui := newScriptUI(t, "", "local", "", "")
			testassert.True(t, testassert.OkOf(runInstallFlow(ui, false)), "not confirmed: %v", ui.shown)
			title := config.Text("setup.wizard_listen_scope")
			testassert.Eq(t, ui.defaults[title], "127.0.0.1:7878", "listen default")
			if got := ui.options[title]; !slices.Equal(got, []string{"127.0.0.1:7878", "[::]:7878"}) {
				t.Fatalf("listen options=%v", got)
			}
			if ui.bodies[title] != config.Text("setup.wizard_listen_lan_warning") {
				t.Fatalf("listen scope body=%q", ui.bodies[title])
			}
			testassert.Eq(t, listen, "127.0.0.1:7878", "steps listen=%q", listen)
		})
	}
}

// Choosing every interface listens on [::] and repeats the warning on the confirmation page.
func TestWizardLANListenWarnsOnTheConfirmation(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	flowSeams(t)
	ui := newScriptUI(t, "", "local", "[::]:7878", "cancel")
	runInstallFlow(ui, false)
	confirm := ui.bodies[config.Text("setup.wizard_confirm")]
	testassert.False(t, !strings.Contains(confirm, "[::]:7878") || !strings.Contains(confirm, config.Text("setup.wizard_listen_lan_warning")), "confirmation:\n%s", confirm)
	if loopback := newScriptUI(t, "", "local", "127.0.0.1:7878", "cancel"); true {
		runInstallFlow(loopback, false)
		testassert.NotContains(t, loopback.bodies[config.Text("setup.wizard_confirm")], config.Text("setup.wizard_listen_lan_warning"), "a loopback listen shows the warning")
	}
}

// writeServerURL records server.url in the scope config.json of the setup env.
func writeServerURL(t *testing.T, url string) {
	t.Helper()
	path := os.Getenv(config.EnvConfig)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
	body, err := json.Marshal(defaultPayload(map[string]any{"server": map[string]any{"url": url}}))
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, body, 0o644))
}

// The services of this host decide whether the wizard asks for the server mode.
func TestWizardServerPlanFollowsTheServicesOfThisHost(t *testing.T) {
	mode := "select:" + config.Text("setup.wizard_server_mode")
	scope := "select:" + config.Text("setup.wizard_listen_scope")
	address := "input:" + config.Text("setup.wizard_server_url")
	for _, tc := range []struct {
		name           string
		worker, server bool
		serverURL      string
		answers        []string
		asked          []string
		notAsked       []string
		services       string
	}{
		{"worker and server", true, true, "", []string{"", ""}, nil, []string{mode, scope, address}, "server, worker"},
		{"worker and server, local url", true, true, "http://127.0.0.1:7878", []string{"", ""}, nil, []string{mode, scope, address}, "server, worker"},
		{"worker and another server", true, false, "http://192.0.2.10:7878", []string{"", ""}, nil, []string{mode, scope, address}, "worker"},
		{"both services but server.url names another host", true, true, "http://192.0.2.10:7878", []string{"", ""}, nil, []string{mode, scope, address}, "worker"},
		{"worker without a server url", true, false, "", []string{"", "local", "", ""}, []string{mode, scope}, nil, "server, worker"},
		{"no service", false, false, "http://192.0.2.10:7878", []string{"", "", "", ""}, []string{mode, address}, []string{scope}, "worker"},
		{"server without a worker", false, true, "", []string{"", "", "", ""}, []string{mode, scope}, nil, "server, worker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newSetupEnv(t)
			quietWizardLanguage(t)
			if tc.serverURL != "" {
				writeServerURL(t, tc.serverURL)
			}
			stubServices(t, &fakeServices{defined: map[svcinstall.Kind]bool{svcinstall.KindWorker: tc.worker, svcinstall.KindServer: tc.server}})
			order := flowSeams(t)
			ui := newScriptUI(t, tc.answers...)
			testassert.True(t, testassert.OkOf(runInstallFlow(ui, false)), "not confirmed: shown=%v", ui.shown)
			for _, q := range tc.asked {
				testassert.True(t, slices.Contains(ui.shown, q), "did not ask %s: shown=%v", q, ui.shown)
			}
			for _, q := range tc.notAsked {
				testassert.False(t, slices.Contains(ui.shown, q), "asked %s: shown=%v", q, ui.shown)
			}
			testassert.True(t, slices.Contains(ui.shown, "select:"+config.Text("install.choose_language")), "no language question: %v", ui.shown)
			// A defined service makes the wizard upgrade an earlier install.
			title := config.Text("setup.wizard_confirm")
			if tc.worker || tc.server {
				title = config.Text("setup.wizard_confirm_upgrade")
			}
			confirm := ui.bodies[title]
			if row := install.PadLabel(config.Text("setup.wizard_summary_services"), 10) + tc.services + " ("; !strings.Contains(confirm, row) {
				t.Fatalf("services want %q:\n%s", tc.services, confirm)
			}
			testassert.NotEq(t, len(*order), 0, "the steps did not run")
		})
	}
}

// When the configured server of a host with a worker service fails its test, the wizard offers
// another try with an editable address.
func TestWizardRetriesAFailingConfiguredServer(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	writeServerURL(t, "http://192.0.2.10:7878")
	stubServices(t, &fakeServices{defined: map[svcinstall.Kind]bool{svcinstall.KindWorker: true}})
	calls := 0
	probeServer = func(url string) (api.VersionInfo, error) {
		calls++
		if calls == 1 {
			return api.VersionInfo{}, errors.New("connection refused")
		}
		return api.VersionInfo{Protocol: api.ProtocolVersion, ServerVersion: "2.0.0-beta.4"}, nil
	}
	flowSeams(t)
	ui := newScriptUI(t, "", "retry", "http://192.0.2.11:7878", "")
	testassert.True(t, testassert.OkOf(runInstallFlow(ui, false)), "not confirmed: shown=%v", ui.shown)
	want := []string{"select:" + config.Text("setup.wizard_test_failed"), "input:" + config.Text("setup.wizard_server_url")}
	if i := slices.Index(ui.shown, want[0]); i < 0 || i+1 >= len(ui.shown) || ui.shown[i+1] != want[1] {
		t.Fatalf("shown=%v", ui.shown)
	}
	testassert.False(t, slices.Contains(ui.shown, "select:"+config.Text("setup.wizard_server_mode")), "asked the server mode: %v", ui.shown)
	testassert.Contains(t, ui.bodies[config.Text("setup.wizard_confirm_upgrade")], "192.0.2.11", "confirmation")
}

// After the confirmation the flow copies, runs the steps, which print the report while they
// run, and hands off, in that order.
func TestInstallFlowOrder(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	order := flowSeams(t)
	ui := newScriptUI(t, "", "local", "", "")
	if code, confirmed := runInstallFlow(ui, true); code != 0 || !confirmed {
		t.Fatalf("code=%d confirmed=%v", code, confirmed)
	}
	if !slices.Equal(*order, []string{"copy", "steps", "report", "steps-end", "handoff"}) {
		t.Fatalf("order=%v", *order)
	}
}

// The wizard upgrades when host.json records an install, a Kander service is defined, or a
// local process runs an older version; otherwise it installs.
func TestWizardInputUpgradeFollowsAnEarlierInstall(t *testing.T) {
	for _, tc := range []struct {
		name      string
		recorded  bool
		services  *fakeServices
		upgrading bool
	}{
		{"nothing", false, &fakeServices{}, false},
		{"recorded install", true, &fakeServices{}, true},
		{"worker service", false, &fakeServices{defined: map[svcinstall.Kind]bool{svcinstall.KindWorker: true}}, true},
		{"server service", false, &fakeServices{defined: map[svcinstall.Kind]bool{svcinstall.KindServer: true}}, true},
		{"older worker", false, &fakeServices{worker: []processVersion{{Running: true, Version: "2.0.0-beta.3", PID: 7}}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newSetupEnv(t)
			stubServices(t, tc.services)
			if tc.recorded {
				testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
					r.InstalledVersion = "2.0.0-beta.3"
					return nil
				}))
			}
			testassert.Eq(t, wizardInput().Upgrade, tc.upgrading, "Upgrade")
		})
	}
}

func writeRulesFile(t *testing.T, path, contents string) {
	t.Helper()
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
	testassert.NoErr(t, os.WriteFile(path, []byte(contents), 0o644))
}

func hasWarning(lines []ReportLine) bool {
	for _, line := range lines {
		if line.Level == LevelWarning {
			return true
		}
	}
	return false
}

// TestGlobalOperationsNeverWriteOutsideAllowedDirectories verifies the global write boundary:
// after pre-creating ~/.claude/, ~/.codex/, and ~/.pi/agent/ in an isolated HOME, running
// install.Perform, doctor repair, version refresh, legacy cleanup, and Options Finish/Save
// creates or modifies paths only under ~/.agents/kander/, ~/.config/kander/,
// ~/.local/share/kander/, or ~/.local/bin/.
func TestGlobalOperationsNeverWriteOutsideAllowedDirectories(t *testing.T) {
	isolateOverlay(t)
	home := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv(config.EnvConfig, filepath.Join(home, ".config", "kander", "config.json"))
	t.Setenv(remote.EnvClientHome, filepath.Join(home, ".local", "share", "kander", "client"))
	installtest.IsolateAgentConfigEnv(t)
	t.Chdir(t.TempDir())

	preCreated := []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".codex"),
		filepath.Join(home, ".pi", "agent"),
	}
	for _, dir := range preCreated {
		testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	}
	testassert.

		// 1. install.Perform
		NoErr(t, testassert.ErrOf(install.Perform(install.Request{})), "install.Perform")

	// 2. doctor (with repair)
	collectDoctorReport(TerminalTools{})

	// 3. version refresh
	oldVersion := version.Version
	version.Version = "2.99.0"
	versionRefreshInjected.Store(true)
	oldGlobal := runningFromGlobalEntry
	runningFromGlobalEntry = func() (bool, error) { return true, nil }
	t.Cleanup(func() {
		version.Version = oldVersion
		versionRefreshInjected.Store(false)
		runningFromGlobalEntry = oldGlobal
	})
	if res := RefreshForVersion(); res.Status != VersionRefreshDone {
		t.Fatalf("RefreshForVersion = %+v", res)
	}

	// 4. shared legacy cleanup
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	if res := install.CleanLegacy(paths); res.Err != nil {
		t.Fatalf("CleanLegacy: %v", res.Err)
	}

	// 5. Options session Finish + SaveAllDirty
	cfg, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	session.SetTUIField("theme", "dark")
	testassert.NoErr(t, testassert.ErrOf(session.Finish()), "session.Finish")
	testassert.NoErr(t, testassert.ErrOf(session.SaveAllDirty()), "session.SaveAllDirty")

	// Walk the entire temporary HOME and assert every path is either a pre-created agent dir
	// (still completely empty) or inside the four allowed Kander directories (and their ancestors).
	allowedRoots := []string{
		filepath.Join(home, ".agents", "kander"),
		filepath.Join(home, ".config", "kander"),
		filepath.Join(home, ".local", "share", "kander"),
		filepath.Join(home, ".local", "bin"),
	}
	allowedExact := map[string]bool{
		home:                                   true,
		filepath.Join(home, ".agents"):         true,
		filepath.Join(home, ".config"):         true,
		filepath.Join(home, ".local"):          true,
		filepath.Join(home, ".local", "share"): true,
		filepath.Join(home, ".claude"):         true,
		filepath.Join(home, ".codex"):          true,
		filepath.Join(home, ".pi"):             true,
		filepath.Join(home, ".pi", "agent"):    true,
	}
	isAllowed := func(p string) bool {
		if allowedExact[p] {
			return true
		}
		for _, root := range allowedRoots {
			if p == root || strings.HasPrefix(p, root+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
	testassert.NoErr(t, filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		testassert.CheckTrue(t, isAllowed(p), "unexpected path written outside allowed Kander directories: %s", p)
		return nil
	}))
	for _, dir := range preCreated {
		entries, err := os.ReadDir(dir)
		testassert.NoErr(t, err)
		testassert.Eq(t, len(entries), 0, "agent directory %s is not empty: %v", dir, entries)
	}
}

// hideHostHomebrew keeps the Homebrew and WinGet kander of the host away from every test of this
// package, in doctor and in the global entry; a test of the warning replaces runningOtherBinary for
// itself.
func hideHostHomebrew() {
	install.HideBrewKanderForTests()
	install.HideWingetKanderForTests()
}

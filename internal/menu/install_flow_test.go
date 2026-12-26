package menu

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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
	"github.com/dualface/kander/v2/internal/testkit"
)

type scriptUI struct {
	t        *testing.T
	answers  []string
	shown    []string
	defaults map[string]string
	bodies   map[string]string
	options  map[string][]string
}

func newScriptUI(t *testing.T, answers ...string) *scriptUI {
	return &scriptUI{t: t, answers: answers, defaults: map[string]string{}, bodies: map[string]string{}, options: map[string][]string{}}
}

func (u *scriptUI) next(title, value string) string {
	testassert.NotEq(u.t, len(u.answers), 0, "the wizard asked %q after the script ended; shown=%v", title, u.shown)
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

func (u *scriptUI) MultiSelect(title, body string, options []install.WizardOption, defaults []string) ([]string, error) {
	u.shown = append(u.shown, "multiselect:"+title)
	u.bodies[title] = body
	for _, option := range options {
		u.options[title] = append(u.options[title], option.Value)
	}
	return slices.Clone(defaults), nil
}

func (u *scriptUI) Input(title, body, value string, validate func(string) error) (string, error) {
	u.shown = append(u.shown, "input:"+title)
	u.defaults[title] = value
	answer := u.next(title, value)
	testassert.NoErr(u.t, validate(answer), "the script answered %q to %q", answer, title)
	return answer, nil
}

func flowSeams(t *testing.T) *[]string {
	t.Helper()
	order := &[]string{}
	oldBin, oldReq, oldDoc := installBinary, installRequest, installDoctor
	oldRep, oldHand, oldTools := installReport, installHandoff, installTools
	installBinary = func(install.Request) (install.Result, error) {
		*order = append(*order, "copy")
		return install.Result{RunBinary: "/bin/kander"}, nil
	}
	installRequest = func() install.Request { return install.Request{} }
	installDoctor = func(run doctorRun, show func(ReportLine)) doctorOutcome {
		*order = append(*order, "steps")
		testassert.Eq(t, run.Source, SetupInstall, "source")
		show(ReportLine{Level: LevelOK, Text: "line"})
		*order = append(*order, "steps-end")
		return doctorOutcome{Healthy: true}
	}
	installReport = func(ReportLine) { *order = append(*order, "report") }
	installHandoff = func(string, string) error { *order = append(*order, "handoff"); return nil }
	installTools = func() TerminalTools { return TerminalTools{} }
	t.Cleanup(func() {
		installBinary, installRequest, installDoctor = oldBin, oldReq, oldDoc
		installReport, installHandoff, installTools = oldRep, oldHand, oldTools
	})
	return order
}

func quietWizardLanguage(t *testing.T) {
	t.Helper()
	install.SetWizardLanguageForTest(t, func(string) {})
}

func TestWizardLanguageComesFirstAndTheNoticeListsTheUpgrade(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{worker: []processVersion{{Running: true, Version: "2.0.0-dev+8df9c3d", PID: 343061}}})
	flowSeams(t)
	ui := newScriptUI(t, "", "remote", "http://lab5900:7878", "")
	runInstallFlow(ui, false)
	testassert.True(t, len(ui.shown) >= 2 && ui.shown[0] == "select:"+config.Text("install.choose_language") && strings.HasPrefix(ui.shown[1], "note:"), "shown=%v", ui.shown)
	body := ui.bodies[strings.TrimPrefix(ui.shown[1], "note:")]
	testassert.Contains(t, body, "2.0.0-dev+8df9c3d")
	testassert.Contains(t, body, "343061")
}

func TestWizardCancelWritesNothing(t *testing.T) {
	env := newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	order := flowSeams(t)
	before := snapshotTree(t, env.home)
	code, confirmed := runInstallFlow(newScriptUI(t, "", "local", "", "cancel"), false)
	testassert.False(t, confirmed)
	testassert.NotEq(t, code, 0)
	testassert.Len(t, *order, 0)
	testassert.True(t, slices.Equal(before, snapshotTree(t, env.home)), "the home changed")
	assertNotExists(t, env.client, "the client home was created")
}

func TestInstallFlowOutcomeStderr(t *testing.T) {
	upgradeServices := map[svcinstall.Kind]bool{
		svcinstall.KindWorker: true,
		svcinstall.KindServer: true,
	}
	for _, tc := range []struct {
		name          string
		defined       map[svcinstall.Kind]bool
		answers       []string
		wantCode      int
		wantConfirmed bool
		wantStderr    string
		forbidStderr  string
	}{
		{
			name:          "install cancelled",
			answers:       []string{"", "local", "", "cancel"},
			wantCode:      1,
			wantConfirmed: false,
			wantStderr:    "setup.install_cancelled",
			forbidStderr:  "setup.upgrade_cancelled",
		},
		{
			name:          "upgrade cancelled",
			defined:       upgradeServices,
			answers:       []string{"", "cancel"},
			wantCode:      1,
			wantConfirmed: false,
			wantStderr:    "setup.upgrade_cancelled",
			forbidStderr:  "setup.install_cancelled",
		},
		{
			name:          "install completed",
			answers:       []string{"", "local", "", ""},
			wantCode:      0,
			wantConfirmed: true,
			wantStderr:    "install.installed",
			forbidStderr:  "install.upgraded",
		},
		{
			name:          "upgrade completed",
			defined:       upgradeServices,
			answers:       []string{"", ""},
			wantCode:      0,
			wantConfirmed: true,
			wantStderr:    "install.upgraded",
			forbidStderr:  "install.installed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newSetupEnv(t)
			quietWizardLanguage(t)
			stubServices(t, &fakeServices{defined: tc.defined})
			order := flowSeams(t)
			var code int
			var confirmed bool
			_, stderr := captureProcessOutput(t, func() {
				code, confirmed = runInstallFlow(newScriptUI(t, tc.answers...), false)
			})
			testassert.Eq(t, code, tc.wantCode, "exit code")
			testassert.Eq(t, confirmed, tc.wantConfirmed, "confirmed")
			if tc.wantConfirmed {
				testassert.NotEq(t, len(*order), 0, "order empty")
			} else {
				testassert.Len(t, *order, 0)
			}
			testassert.Contains(t, stderr, config.Text(tc.wantStderr))
			testassert.NotContains(t, stderr, config.Text(tc.forbidStderr))
		})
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
	testassert.True(t, slices.Contains(ui.shown, "select:"+title) && ui.bodies[title] != "", "no failure page: shown=%v", ui.shown)
	testassert.False(t, slices.Contains(ui.shown, "select:"+config.Text("setup.wizard_confirm")), "reached the confirmation: %v", ui.shown)
}

func TestWizardConfirmsAReachableServer(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	probeServer = checkServer
	order := flowSeams(t)
	server := testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0-beta.4"})
	}))
	ui := newScriptUI(t, "", "remote", server.URL, "")
	testassert.True(t, testassert.OkOf(runInstallFlow(ui, false)), "not confirmed: shown=%v", ui.shown)
	testassert.True(t, slices.Contains(ui.shown, "select:"+config.Text("setup.wizard_confirm")), "shown=%v", ui.shown)
	testassert.NotEq(t, len(*order), 0, "order empty")
}

func TestWizardListenScope(t *testing.T) {
	for _, tc := range []struct {
		name    string
		defined bool
	}{{"server definition without a worker", true}, {"no definition", false}} {
		t.Run(tc.name, func(t *testing.T) {
			newSetupEnv(t)
			quietWizardLanguage(t)
			stubServices(t, &fakeServices{})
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
			testassert.True(t, slices.Equal(ui.options[title], []string{"127.0.0.1:7878", "[::]:7878"}), "listen options=%v", ui.options[title])
			testassert.Eq(t, ui.bodies[title], config.Text("setup.wizard_listen_lan_warning"))
			testassert.Eq(t, listen, "127.0.0.1:7878", "steps listen")
		})
	}
}

func TestWizardLANListenWarnsOnTheConfirmation(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	flowSeams(t)
	ui := newScriptUI(t, "", "local", "[::]:7878", "cancel")
	runInstallFlow(ui, false)
	confirm := ui.bodies[config.Text("setup.wizard_confirm")]
	testassert.Contains(t, confirm, "[::]:7878")
	testassert.Contains(t, confirm, config.Text("setup.wizard_listen_lan_warning"))

	loopback := newScriptUI(t, "", "local", "127.0.0.1:7878", "cancel")
	runInstallFlow(loopback, false)
	testassert.NotContains(t, loopback.bodies[config.Text("setup.wizard_confirm")], config.Text("setup.wizard_listen_lan_warning"), "a loopback listen shows the warning")
}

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
				writeScopeConfig(t, map[string]any{"server": map[string]any{"url": tc.serverURL}})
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
			title := config.Text("setup.wizard_confirm")
			if tc.worker || tc.server {
				title = config.Text("setup.wizard_confirm_upgrade")
			}
			row := install.PadLabel(config.Text("setup.wizard_summary_services"), 10) + tc.services + " ("
			testassert.Contains(t, ui.bodies[title], row)
			testassert.NotEq(t, len(*order), 0, "the steps did not run")
		})
	}
}

func TestWizardRetriesAFailingConfiguredServer(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	writeScopeConfig(t, map[string]any{"server": map[string]any{"url": "http://192.0.2.10:7878"}})
	stubServices(t, &fakeServices{defined: map[svcinstall.Kind]bool{svcinstall.KindWorker: true}})
	calls := 0
	probeServer = func(string) (api.VersionInfo, error) {
		calls++
		if calls == 1 {
			return api.VersionInfo{}, errors.New("connection refused")
		}
		return api.VersionInfo{Protocol: api.ProtocolVersion, ServerVersion: "2.0.0-beta.4"}, nil
	}
	flowSeams(t)
	ui := newScriptUI(t, "", "retry", "http://192.0.2.11:7878", "")
	testassert.True(t, testassert.OkOf(runInstallFlow(ui, false)), "not confirmed: shown=%v", ui.shown)
	i := slices.Index(ui.shown, "select:"+config.Text("setup.wizard_test_failed"))
	testassert.True(t, i >= 0 && i+1 < len(ui.shown) && ui.shown[i+1] == "input:"+config.Text("setup.wizard_server_url"), "shown=%v", ui.shown)
	testassert.False(t, slices.Contains(ui.shown, "select:"+config.Text("setup.wizard_server_mode")), "asked the server mode: %v", ui.shown)
	testassert.Contains(t, ui.bodies[config.Text("setup.wizard_confirm_upgrade")], "192.0.2.11", "confirmation")
}

func TestInstallFlowOrder(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	order := flowSeams(t)
	code, confirmed := runInstallFlow(newScriptUI(t, "", "local", "", ""), true)
	testassert.Eq(t, code, 0)
	testassert.True(t, confirmed)
	testassert.True(t, slices.Equal(*order, []string{"copy", "steps", "report", "steps-end", "handoff"}), "order=%v", *order)
}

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

func hasWarning(lines []ReportLine) bool {
	return slices.ContainsFunc(lines, func(l ReportLine) bool { return l.Level == LevelWarning })
}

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
	testassert.NoErr(t, testassert.ErrOf(install.Perform(install.Request{})), "install.Perform")

	collectDoctorReport(TerminalTools{})

	stubRunningVersion(t, "2.99.0")
	versionRefreshInjected.Store(true)
	oldGlobal := runningFromGlobalEntry
	runningFromGlobalEntry = func() (bool, error) { return true, nil }
	t.Cleanup(func() {
		versionRefreshInjected.Store(false)
		runningFromGlobalEntry = oldGlobal
	})
	testassert.Eq(t, RefreshForVersion().Status, VersionRefreshDone)

	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	testassert.NoErr(t, install.CleanLegacy(paths).Err, "CleanLegacy")

	session := mustSession(t, mustLoadScope(t, false))
	session.SetTUIField("theme", "dark")
	testassert.NoErr(t, testassert.ErrOf(session.Finish()), "session.Finish")
	testassert.NoErr(t, testassert.ErrOf(session.SaveAllDirty()), "session.SaveAllDirty")

	allowedRoots := []string{
		filepath.Join(home, ".agents", "kander"),
		filepath.Join(home, ".config", "kander"),
		filepath.Join(home, ".local", "share", "kander"),
		filepath.Join(home, ".local", "bin"),
	}
	allowedExact := map[string]bool{
		home: true, filepath.Join(home, ".agents"): true, filepath.Join(home, ".config"): true,
		filepath.Join(home, ".local"): true, filepath.Join(home, ".local", "share"): true,
		filepath.Join(home, ".claude"): true, filepath.Join(home, ".codex"): true,
		filepath.Join(home, ".pi"): true, filepath.Join(home, ".pi", "agent"): true,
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
	testassert.NoErr(t, filepath.WalkDir(home, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		testassert.CheckTrue(t, isAllowed(p), "unexpected path written outside allowed Kander directories: %s", p)
		return nil
	}))
	for _, dir := range preCreated {
		entries, err := os.ReadDir(dir)
		testassert.NoErr(t, err)
		testassert.Len(t, entries, 0, "agent directory %s is not empty", dir)
	}
}

func hideHostHomebrew() {
	install.HideBrewKanderForTests()
	install.HideWingetKanderForTests()
}

func TestInstallFlowChainsPostV1GuideOnce(t *testing.T) {
	env := newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	order := flowSeams(t)

	cfgPath, err := config.ConfigPath()
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, `{"language":"en","install_rules":true,"kanban_agents":{"large":"claude"}}`+"\n")

	oldDetect, oldGuide := detectV1, PostV1InstallGuide
	detectV1 = func(string) install.V1Detection {
		return install.V1Detection{Detected: true, HasScopeConfig: true}
	}
	guideCalls := 0
	var gotInput PostV1GuideInput
	PostV1InstallGuide = func(_ install.WizardUI, in PostV1GuideInput) PostV1GuideResult {
		guideCalls++
		gotInput = in
		*order = append(*order, "v1-guide")
		return PostV1GuideResult{Ran: true, BoundCWD: false, Imported: []string{"/tmp/demo-v1"}}
	}
	t.Cleanup(func() {
		detectV1 = oldDetect
		PostV1InstallGuide = oldGuide
	})

	var code int
	var outcome StartupInstallOutcome
	_, stderr := captureProcessOutput(t, func() {
		code, outcome = runInstallFlowOutcome(newScriptUI(t, "", "local", "", ""), true)
	})
	testassert.Eq(t, code, 0)
	testassert.True(t, outcome.Confirmed)
	testassert.True(t, outcome.V1Guided)
	testassert.False(t, outcome.BoundCWD)
	testassert.Eq(t, guideCalls, 1)
	testassert.NotNil(t, gotInput.PreSummary)
	testassert.True(t, slices.Contains(gotInput.PreSummary.RetiredKeys, "install_rules"))
	testassert.True(t, slices.Equal(*order, []string{"copy", "steps", "report", "steps-end", "v1-guide"}), "unbound handoff must skip installHandoff: %v", *order)
	testassert.Contains(t, stderr, "/tmp/demo-v1")

	testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
		r.V1MigrationGuidedAt = "2026-12-23T00:00:00Z"
		return nil
	}))
	*order = nil
	code, outcome = runInstallFlowOutcome(newScriptUI(t, "", "local", "", ""), false)
	testassert.Eq(t, code, 0)
	testassert.False(t, outcome.V1Guided)
	testassert.Eq(t, guideCalls, 1, "already-guided host must not repeat PostV1InstallGuide")
}

func TestInstallFlowCancelOnBoundCWDStillHandsOff(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	order := flowSeams(t)
	installDoctor = func(run doctorRun, show func(ReportLine)) doctorOutcome {
		*order = append(*order, "steps")
		show(ReportLine{Level: LevelOK, Text: "line"})
		*order = append(*order, "steps-end")
		return doctorOutcome{
			Healthy: true,
			Steps: SetupResult{
				ConfigRepaired:   true,
				ConfigBackupPath: "/tmp/config.json.bak.1",
			},
		}
	}

	oldDetect, oldGuide := detectV1, PostV1InstallGuide
	detectV1 = func(string) install.V1Detection {
		return install.V1Detection{Detected: true, HasScopeConfig: true}
	}
	var gotInput PostV1GuideInput
	PostV1InstallGuide = func(_ install.WizardUI, in PostV1GuideInput) PostV1GuideResult {
		gotInput = in
		*order = append(*order, "v1-guide")
		return PostV1GuideResult{Ran: true, Cancelled: true, BoundCWD: true}
	}
	t.Cleanup(func() {
		detectV1 = oldDetect
		PostV1InstallGuide = oldGuide
	})

	code, outcome := runInstallFlowOutcome(newScriptUI(t, "", "local", "", ""), true)
	testassert.Eq(t, code, 0)
	testassert.True(t, outcome.V1Guided)
	testassert.True(t, outcome.Cancelled)
	testassert.True(t, outcome.BoundCWD)
	testassert.True(t, gotInput.ConfigRepaired)
	testassert.Eq(t, gotInput.BackupPath, "/tmp/config.json.bak.1")
	testassert.True(t, slices.Equal(*order, []string{"copy", "steps", "report", "steps-end", "v1-guide", "handoff"}), "bound cwd after cancel must still handoff: %v", *order)
}

func TestV1UpgradeFlowDoctorNeverExecutesLegacyProjectBinaryOrMutatesLegacyConfig(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("POSIX shell sentinel script")
	}
	for _, handoff := range []bool{false, true} {
		t.Run(map[bool]string{false: "bare-startup", true: "kander-install"}[handoff], func(t *testing.T) {
			env := newSetupEnv(t)
			quietWizardLanguage(t)
			stubServices(t, &fakeServices{})

			repo := filepath.Join(env.home, "legacy-repo")
			testassert.NoErr(t, os.MkdirAll(repo, 0o755))
			initGitRepoForMenuTest(t, repo)
			sentinel := filepath.Join(t.TempDir(), "invoked")
			binPath := filepath.Join(repo, ".kander", "bin", "kander")
			testkit.WriteFile(t, binPath, "#!/bin/sh\necho ran >> "+sentinel+"\n")
			testassert.NoErr(t, os.Chmod(binPath, 0o755))
			origCfg := `{"launcher":"tmux"}`
			cfgFile := filepath.Join(repo, ".kander", "config.json")
			testkit.WriteFile(t, cfgFile, origCfg)
			testkit.WriteFile(t, filepath.Join(repo, "kanban", "todo", "20260101-demo", "spec.md"), "# Demo\n")
			t.Chdir(repo)

			oldBin, oldReq, oldRep, oldHand, oldTools, oldGuide := installBinary, installRequest, installReport, installHandoff, installTools, PostV1InstallGuide
			installBinary = func(install.Request) (install.Result, error) {
				return install.Result{RunBinary: "/bin/kander"}, nil
			}
			installRequest = func() install.Request { return install.Request{} }
			installReport = func(ReportLine) {}
			installHandoff = func(string, string) error { return nil }
			installTools = func() TerminalTools { return TerminalTools{} }
			PostV1InstallGuide = func(_ install.WizardUI, _ PostV1GuideInput) PostV1GuideResult {
				return PostV1GuideResult{Ran: true, BoundCWD: false}
			}
			t.Cleanup(func() {
				installBinary, installRequest, installReport = oldBin, oldReq, oldRep
				installHandoff, installTools, PostV1InstallGuide = oldHand, oldTools, oldGuide
			})

			code, outcome := runInstallFlowOutcome(newScriptUI(t, "", "local", "", ""), handoff)
			testassert.Eq(t, code, 0)
			testassert.True(t, outcome.V1Guided)
			_, statErr := os.Stat(sentinel)
			testassert.True(t, os.IsNotExist(statErr), "doctor must not execute .kander/bin/kander during v1 first-run upgrade")
			testassert.Eq(t, testkit.ReadFile(t, cfgFile), origCfg, ".kander/config.json must stay intact until user chooses cleanup in migrate wizard")
		})
	}
}

func initGitRepoForMenuTest(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "init", dir)
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "git init: %s", string(out))
}

func TestV1UpgradePersistsPendingFlagBeforeGuideAndClearsWhenGuided(t *testing.T) {
	env := newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	flowSeams(t)

	oldDetect, oldGuide := detectV1, PostV1InstallGuide
	detectV1 = func(string) install.V1Detection {
		return install.V1Detection{Detected: true, HasScopeConfig: true}
	}
	pendingDuringGuide := false
	PostV1InstallGuide = func(_ install.WizardUI, _ PostV1GuideInput) PostV1GuideResult {
		rec, err := remote.ReadHostRecord(env.client)
		testassert.NoErr(t, err)
		pendingDuringGuide = rec.V1MigrationPending
		return PostV1GuideResult{Ran: true, BoundCWD: false}
	}
	t.Cleanup(func() {
		detectV1 = oldDetect
		PostV1InstallGuide = oldGuide
	})

	code, _ := runInstallFlowOutcome(newScriptUI(t, "", "local", "", ""), false)
	testassert.Eq(t, code, 0)
	testassert.True(t, pendingDuringGuide, "v1_migration_pending must be persisted in host.json before entering PostV1InstallGuide")
	testassert.True(t, v1MigrationPending(env.client), "unmarked host must stay pending so interrupted terminals resume migration")

	resumed := false
	PostV1InstallGuide = func(_ install.WizardUI, _ PostV1GuideInput) PostV1GuideResult {
		resumed = true
		testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
			r.V1MigrationPending = false
			r.V1MigrationGuidedAt = "2026-12-23T12:00:00Z"
			return nil
		}))
		return PostV1GuideResult{Ran: true, Cancelled: true, BoundCWD: false}
	}
	outcome := RunPendingV1Guide()
	testassert.True(t, resumed)
	testassert.True(t, outcome.V1Guided)
	testassert.False(t, v1MigrationPending(env.client), "completed/cancelled guide must clear v1_migration_pending")
}

func TestReRunningInstallFlowResumesPendingV1GuideOnce(t *testing.T) {
	env := newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	flowSeams(t)

	testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
		r.InstalledVersion = "2.0.0"
		r.V1MigrationPending = true
		return nil
	}))

	oldDetect, oldGuide := detectV1, PostV1InstallGuide
	detectV1 = func(string) install.V1Detection { return install.V1Detection{} }
	calls := 0
	PostV1InstallGuide = func(_ install.WizardUI, _ PostV1GuideInput) PostV1GuideResult {
		calls++
		testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
			r.V1MigrationPending = false
			r.V1MigrationGuidedAt = "2026-12-23T12:30:00Z"
			return nil
		}))
		return PostV1GuideResult{Ran: true, BoundCWD: false}
	}
	t.Cleanup(func() {
		detectV1 = oldDetect
		PostV1InstallGuide = oldGuide
	})

	code, outcome := runInstallFlowOutcome(newScriptUI(t, "", "local", "", ""), false)
	testassert.Eq(t, code, 0)
	testassert.True(t, outcome.V1Guided, "re-running kander install while v1_migration_pending is true must resume guide")
	testassert.Eq(t, calls, 1)
	testassert.False(t, v1MigrationPending(env.client))

	code, outcome = runInstallFlowOutcome(newScriptUI(t, "", "local", "", ""), false)
	testassert.Eq(t, code, 0)
	testassert.False(t, outcome.V1Guided, "second run after guidance must not repeat guide")
	testassert.Eq(t, calls, 1)
}

func TestPendingV1GuideRestoresPreRepairSummaryAndBackupPathAfterCrash(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	flowSeams(t)

	cfgPath, err := config.ConfigPath()
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, `{"language":"en","install_rules":true,"kanban_agents":{"large":"claude"}}`+"\n")

	installDoctor = func(_ doctorRun, show func(ReportLine)) doctorOutcome {
		show(ReportLine{Level: LevelOK, Text: "line"})
		testkit.WriteFile(t, cfgPath, `{"language":"en"}`+"\n")
		return doctorOutcome{
			Healthy: true,
			Steps: SetupResult{
				ConfigRepaired:   true,
				ConfigBackupPath: "/tmp/real-config.json.bak.20261223",
			},
		}
	}

	oldDetect, oldGuide := detectV1, PostV1InstallGuide
	detectV1 = func(string) install.V1Detection {
		return install.V1Detection{Detected: true, HasScopeConfig: true}
	}
	PostV1InstallGuide = func(_ install.WizardUI, _ PostV1GuideInput) PostV1GuideResult {
		return PostV1GuideResult{Ran: false}
	}
	t.Cleanup(func() {
		detectV1 = oldDetect
		PostV1InstallGuide = oldGuide
	})

	code, _ := runInstallFlowOutcome(newScriptUI(t, "", "local", "", ""), false)
	testassert.Eq(t, code, 0)

	var resumedInput PostV1GuideInput
	PostV1InstallGuide = func(_ install.WizardUI, in PostV1GuideInput) PostV1GuideResult {
		resumedInput = in
		return PostV1GuideResult{Ran: true, BoundCWD: false}
	}
	outcome := RunPendingV1Guide()
	testassert.True(t, outcome.V1Guided)
	testassert.NotNil(t, resumedInput.PreSummary, "resumed pending guide must restore pre-repair V1ConfigSummary")
	testassert.True(t, slices.Contains(resumedInput.PreSummary.RetiredKeys, "install_rules"))
	testassert.True(t, slices.Contains(resumedInput.PreSummary.LegacyExecutionTiers, "kanban_agents.large"))
	testassert.Eq(t, resumedInput.BackupPath, "/tmp/real-config.json.bak.20261223", "resumed pending guide must restore actual backup path")
}

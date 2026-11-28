package menu

import (
	"context"
	"encoding/json"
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
	"github.com/dualface/kander/v2/internal/svcinstall"
)

// scriptUI answers the wizard from a script and records what it showed, in order.
type scriptUI struct {
	t       *testing.T
	answers []string
	shown   []string
	// defaults records the default of every Select and Input by title.
	defaults map[string]string
	bodies   map[string]string
}

func newScriptUI(t *testing.T, answers ...string) *scriptUI {
	return &scriptUI{t: t, answers: answers, defaults: map[string]string{}, bodies: map[string]string{}}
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
	installDoctor = func(run doctorRun) doctorOutcome {
		*order = append(*order, "steps")
		if run.Source != SetupInstall {
			t.Fatalf("source=%s", run.Source)
		}
		return doctorOutcome{Healthy: true}
	}
	installReport = func([]ReportLine) { *order = append(*order, "report") }
	installHandoff = func(string, string) error { *order = append(*order, "handoff"); return nil }
	installTools = func() TerminalTools { return TerminalTools{} }
	t.Cleanup(func() {
		installBinary = saved[0].(func(install.Request) (install.Result, error))
		installRequest = saved[1].(func() install.Request)
		installDoctor = saved[2].(func(doctorRun) doctorOutcome)
		installReport = saved[3].(func([]ReportLine))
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

func writeScopeConfig(t *testing.T, payload map[string]any) {
	t.Helper()
	path := os.Getenv(config.EnvConfig)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(defaultPayload(payload))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// The notice comes before the language question, and it lists a worker the steps will restart.
func TestWizardNoticeComesFirstAndListsTheUpgrade(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	f := &fakeServices{worker: []processVersion{{Running: true, Version: "2.0.0-dev+8df9c3d", PID: 343061}}}
	stubServices(t, f)
	flowSeams(t)
	ui := newScriptUI(t, "", "remote", "http://lab5900:7878", "")
	runInstallFlow(ui, false)
	if len(ui.shown) < 2 || !strings.HasPrefix(ui.shown[0], "note:") || ui.shown[1] != "select:"+config.Text("install.choose_language") {
		t.Fatalf("shown=%v", ui.shown)
	}
	body := ui.bodies[strings.TrimPrefix(ui.shown[0], "note:")]
	if !strings.Contains(body, "2.0.0-dev+8df9c3d") || !strings.Contains(body, "343061") {
		t.Fatalf("the notice misses the worker:\n%s", body)
	}
}

func TestWizardLanguageDefaultsToTheConfiguredLanguage(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	writeScopeConfig(t, map[string]any{"language": "ja"})
	stubServices(t, &fakeServices{})
	flowSeams(t)
	ui := newScriptUI(t, "", "abort")
	runInstallFlow(ui, false)
	if got := ui.defaults[config.Text("install.choose_language")]; got != "ja" {
		t.Fatalf("language default=%q", got)
	}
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
	if err != nil {
		t.Fatal(err)
	}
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
	if _, confirmed := runInstallFlow(ui, false); confirmed {
		t.Fatal("confirmed an unreachable server")
	}
	title := config.Text("setup.wizard_test_failed")
	if !slices.Contains(ui.shown, "select:"+title) || ui.bodies[title] == "" {
		t.Fatalf("no failure page: shown=%v", ui.shown)
	}
	if slices.Contains(ui.shown, "select:"+config.Text("setup.wizard_confirm")) {
		t.Fatalf("reached the confirmation: %v", ui.shown)
	}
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
	if _, confirmed := runInstallFlow(ui, false); !confirmed {
		t.Fatalf("not confirmed: shown=%v", ui.shown)
	}
	if !slices.Contains(ui.shown, "select:"+config.Text("setup.wizard_confirm")) || len(*order) == 0 {
		t.Fatalf("shown=%v order=%v", ui.shown, *order)
	}
}

func TestWizardListenDefault(t *testing.T) {
	for _, tc := range []struct {
		name    string
		defined bool
		want    string
	}{{"existing definition", true, "[::]:7979"}, {"no definition", false, "127.0.0.1:7878"}} {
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
			ui := newScriptUI(t, "", "local", "", "cancel")
			runInstallFlow(ui, false)
			if got := ui.defaults[config.Text("setup.wizard_listen")]; got != tc.want {
				t.Fatalf("listen default=%q", got)
			}
		})
	}
}

// After the confirmation the flow copies, runs the steps, prints the report, and hands off, in
// that order.
func TestInstallFlowOrder(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	stubServices(t, &fakeServices{})
	order := flowSeams(t)
	ui := newScriptUI(t, "", "local", "", "")
	if code, confirmed := runInstallFlow(ui, true); code != 0 || !confirmed {
		t.Fatalf("code=%d confirmed=%v", code, confirmed)
	}
	if !slices.Equal(*order, []string{"copy", "steps", "report", "handoff"}) {
		t.Fatalf("order=%v", *order)
	}
}

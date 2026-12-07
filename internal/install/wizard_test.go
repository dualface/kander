package install

import (
	"errors"
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// recordingWizardUI answers the wizard from fixed values and records each page it was shown, with
// the interface language the page was rendered in.
type recordingWizardUI struct {
	language string // answer of the language page
	cancelAt string // title of the page whose call fails with ErrWizardCancelled
	pages    []wizardPage
}

type wizardPage struct {
	kind, title, body string
	labels            []string
}

func (u *recordingWizardUI) Note(title, body string) error {
	u.pages = append(u.pages, wizardPage{kind: "note", title: title, body: body})
	if title == u.cancelAt {
		return ErrWizardCancelled
	}
	return nil
}

func (u *recordingWizardUI) Select(title, body string, options []WizardOption, value string) (string, error) {
	page := wizardPage{kind: "select", title: title, body: body}
	for _, option := range options {
		page.labels = append(page.labels, option.Label)
	}
	u.pages = append(u.pages, page)
	if title == u.cancelAt {
		return "", ErrWizardCancelled
	}
	if len(u.pages) == 1 {
		return u.language, nil
	}
	return value, nil
}

func (u *recordingWizardUI) Input(title, body, value string, _ func(string) error) (string, error) {
	u.pages = append(u.pages, wizardPage{kind: "input", title: title, body: body})
	return value, nil
}

// upgradeBothInput is a host that runs both Kander services, so the wizard asks no server
// question and the pages are the language, the notice, and the confirmation.
func upgradeBothInput() WizardInput {
	return WizardInput{Version: "2.0.0-test", Language: "cn", WorkerService: true, ServerService: true,
		Manager: "systemd", Upgrades: []ProcessUpgrade{{Name: "worker", Version: "2.0.0-beta.5", PID: 4242}}}
}

// isolateLanguage restores the interface language of the process after t: t.Setenv puts both
// language variables back, and the cleanup drops the --lang override the test applied.
func isolateLanguage(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLang, os.Getenv(config.EnvLang))
	t.Setenv(config.EnvLangCLI, os.Getenv(config.EnvLangCLI))
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
}

func useLanguage(t *testing.T, lang string) {
	t.Helper()
	config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
}

// The wizard asks for the language first and shows the notice in the chosen language, whatever
// language the process started in.
func TestRunWizardShowsTheNoticeInTheChosenLanguage(t *testing.T) {
	isolateLanguage(t)
	for _, tc := range []struct{ start, chosen string }{{"en", "cn"}, {"cn", "en"}} {
		useLanguage(t, tc.start)
		in := upgradeBothInput()
		ui := &recordingWizardUI{language: tc.chosen}
		choice, err := RunWizard(ui, in)
		if err != nil {
			t.Fatalf("start %s, chosen %s: %v", tc.start, tc.chosen, err)
		}
		if choice.Language != tc.chosen {
			t.Fatalf("chosen %s: choice language %q", tc.chosen, choice.Language)
		}
		if len(ui.pages) < 2 || ui.pages[0].kind != "select" || ui.pages[1].kind != "note" {
			t.Fatalf("chosen %s: want the language page, then the notice; got %+v", tc.chosen, ui.pages)
		}
		useLanguage(t, tc.chosen)
		if want := config.Text("setup.wizard_title", in.Version); ui.pages[1].title != want {
			t.Fatalf("chosen %s: notice title %q, want %q", tc.chosen, ui.pages[1].title, want)
		}
		if want := wizardNotice(in); ui.pages[1].body != want {
			t.Fatalf("chosen %s: notice body %q, want %q", tc.chosen, ui.pages[1].body, want)
		}
		useLanguage(t, tc.start)
		if want := config.Text("install.choose_language"); ui.pages[0].title != want {
			t.Fatalf("start %s: language page title %q, want %q in the start language", tc.start, ui.pages[0].title, want)
		}
	}
}

// Leaving the language page ends the wizard before the notice; leaving the notice ends it
// before the confirmation.
func TestRunWizardCancelBeforeTheNotice(t *testing.T) {
	isolateLanguage(t)
	useLanguage(t, "en")
	ui := &recordingWizardUI{language: "en", cancelAt: config.Text("install.choose_language")}
	if _, err := RunWizard(ui, upgradeBothInput()); !errors.Is(err, ErrWizardCancelled) {
		t.Fatalf("cancelled language page: err %v", err)
	}
	if len(ui.pages) != 1 {
		t.Fatalf("cancelled language page: the wizard went on to %+v", ui.pages[1:])
	}

	in := upgradeBothInput()
	ui = &recordingWizardUI{language: "en", cancelAt: config.Text("setup.wizard_title", in.Version)}
	if _, err := RunWizard(ui, in); !errors.Is(err, ErrWizardCancelled) {
		t.Fatalf("cancelled notice: err %v", err)
	}
	if len(ui.pages) != 2 || ui.pages[1].kind != "note" {
		t.Fatalf("cancelled notice: pages %+v", ui.pages)
	}
}

// An upgrade of an earlier install names the title, the confirmation page, its confirm option,
// and the cancel option of a failed connection test as an upgrade; a first install keeps the
// installation texts.
func TestRunWizardSpeaksOfAnUpgrade(t *testing.T) {
	isolateLanguage(t)
	useLanguage(t, "en")
	for _, upgrade := range []bool{false, true} {
		key := func(installKey, upgradeKey string) string {
			if upgrade {
				return upgradeKey
			}
			return installKey
		}
		in := upgradeBothInput()
		in.Upgrade = upgrade
		ui := &recordingWizardUI{language: "en"}
		if _, err := RunWizard(ui, in); err != nil {
			t.Fatalf("upgrade %v: %v", upgrade, err)
		}
		if want := config.Text(key("setup.wizard_title", "setup.wizard_title_upgrade"), in.Version); ui.pages[1].title != want {
			t.Fatalf("upgrade %v: title %q, want %q", upgrade, ui.pages[1].title, want)
		}
		confirm := ui.pages[len(ui.pages)-1]
		if want := config.Text(key("setup.wizard_confirm", "setup.wizard_confirm_upgrade")); confirm.title != want {
			t.Fatalf("upgrade %v: confirmation title %q, want %q", upgrade, confirm.title, want)
		}
		if want := config.Text(key("setup.wizard_install", "setup.wizard_upgrade")); len(confirm.labels) == 0 || confirm.labels[0] != want {
			t.Fatalf("upgrade %v: confirmation options %q, want %q first", upgrade, confirm.labels, want)
		}

		failing := WizardInput{Version: "2.0.0-test", Language: "en", WorkerService: true, RemoteDefault: true,
			ServerURL: "http://192.0.2.10:7878", Upgrade: upgrade,
			TestServer: func(string) (ServerProbe, error) { return ServerProbe{}, errors.New("connection refused") }}
		failed := config.Text("setup.wizard_test_failed")
		ui = &recordingWizardUI{language: "en", cancelAt: failed}
		if _, err := RunWizard(ui, failing); !errors.Is(err, ErrWizardCancelled) {
			t.Fatalf("upgrade %v: failed test: err %v", upgrade, err)
		}
		page := ui.pages[len(ui.pages)-1]
		if want := config.Text(key("setup.wizard_cancel_install", "setup.wizard_cancel_upgrade")); page.title != failed || len(page.labels) != 2 || page.labels[1] != want {
			t.Fatalf("upgrade %v: failed test page %+v, want cancel option %q", upgrade, page, want)
		}
	}
}

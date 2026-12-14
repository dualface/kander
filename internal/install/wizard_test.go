package install

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/mattn/go-runewidth"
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
		testassert.NoErr(t, err, "start %s, chosen %s", tc.start, tc.chosen)
		testassert.Eq(t, choice.Language, tc.chosen, "chosen %s", tc.chosen)
		testassert.False(t, len(ui.pages) < 2 || ui.pages[0].kind != "select" || ui.pages[1].kind != "note", "chosen %s: want the language page, then the notice; got %+v", tc.chosen, ui.pages)
		useLanguage(t, tc.chosen)
		testassert.Eq(t, ui.pages[1].title, config.Text("setup.wizard_title", in.Version), "chosen %s notice title", tc.chosen)
		testassert.Eq(t, ui.pages[1].body, wizardNotice(in), "chosen %s notice body", tc.chosen)
		useLanguage(t, tc.start)
		testassert.Eq(t, ui.pages[0].title, config.Text("install.choose_language"), "start %s language page title", tc.start)
	}
}

// Leaving the language page ends the wizard before the notice; leaving the notice ends it
// before the confirmation.
func TestRunWizardCancelBeforeTheNotice(t *testing.T) {
	isolateLanguage(t)
	useLanguage(t, "en")
	ui := &recordingWizardUI{language: "en", cancelAt: config.Text("install.choose_language")}
	testassert.ErrIs(t, testassert.ErrOf(RunWizard(ui, upgradeBothInput())), ErrWizardCancelled, "cancelled language page")
	testassert.Len(t, ui.pages, 1, "cancelled language page")

	in := upgradeBothInput()
	ui = &recordingWizardUI{language: "en", cancelAt: config.Text("setup.wizard_title", in.Version)}
	testassert.ErrIs(t, testassert.ErrOf(RunWizard(ui, in)), ErrWizardCancelled, "cancelled notice")
	testassert.False(t, len(ui.pages) != 2 || ui.pages[1].kind != "note", "cancelled notice: pages %+v", ui.pages)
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
		testassert.NoErr(t, testassert.ErrOf(RunWizard(ui, in)), "upgrade %v", upgrade)
		testassert.Eq(t, ui.pages[1].title, config.Text(key("setup.wizard_title", "setup.wizard_title_upgrade"), in.Version), "upgrade %v title", upgrade)
		confirm := ui.pages[len(ui.pages)-1]
		testassert.Eq(t, confirm.title, config.Text(key("setup.wizard_confirm", "setup.wizard_confirm_upgrade")), "upgrade %v confirm title", upgrade)
		testassert.False(t, len(confirm.labels) == 0 || confirm.labels[0] != config.Text(key("setup.wizard_install", "setup.wizard_upgrade")), "upgrade %v confirm options %q", upgrade, confirm.labels)

		failing := WizardInput{Version: "2.0.0-test", Language: "en", WorkerService: true, RemoteDefault: true,
			ServerURL: "http://192.0.2.10:7878", Upgrade: upgrade,
			TestServer: func(string) (ServerProbe, error) { return ServerProbe{}, errors.New("connection refused") }}
		failed := config.Text("setup.wizard_test_failed")
		ui = &recordingWizardUI{language: "en", cancelAt: failed}
		testassert.ErrIs(t, testassert.ErrOf(RunWizard(ui, failing)), ErrWizardCancelled, "upgrade %v failed test", upgrade)
		page := ui.pages[len(ui.pages)-1]
		wantCancel := config.Text(key("setup.wizard_cancel_install", "setup.wizard_cancel_upgrade"))
		testassert.False(t, page.title != failed || len(page.labels) != 2 || page.labels[1] != wantCancel, "upgrade %v failed test page %+v, want cancel %q", upgrade, page, wantCancel)
	}
}

// Every continuation line of the confirmation summary starts at the value column of the line it
// continues, in every interface language, and the every-interface warning shows only for a
// listen address that other hosts can reach.
func TestConfirmSummaryAlignsContinuationLines(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument(nil)
	in := WizardInput{Manager: "systemd", Upgrades: []ProcessUpgrade{
		{Name: "server", Version: "2.0.0-beta.4", PID: 400923},
		{Name: "worker", Version: "2.0.0-beta.4", PID: 398255},
	}}
	for _, lang := range []string{"en", "zh-CN", "ja"} {
		config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
		for _, listen := range []string{"127.0.0.1:7878", "[::]:7878"} {
			summary := confirmSummary(in, WizardChoice{Language: lang, Local: true, Listen: listen})
			valueColumn, continued := -1, 0
			for line := range strings.SplitSeq(summary, "\n") {
				indent := len(line) - len(strings.TrimLeft(line, " "))
				if indent == 0 {
					label, _, _ := strings.Cut(line, "  ")
					valueColumn = runewidth.StringWidth(PadLabel(label, summaryLabelWidth))
					continue
				}
				continued++
				testassert.Eq(t, indent, valueColumn, "%s %s: continuation at column %d, value column %d:\n%s", lang, listen, indent, valueColumn, summary)
			}
			testassert.NotEq(t, continued, 0, "%s: no continuation line:\n%s", lang, summary)
			warned := strings.Contains(summary, config.Text("setup.wizard_listen_lan_warning"))
			testassert.Eq(t, warned, ListensOnEveryInterface(listen), "%s %s: warning shown=%v:\n%s", lang, listen, warned, summary)
		}
	}
}

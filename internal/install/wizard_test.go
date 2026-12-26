package install

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/mattn/go-runewidth"
)

type recordingWizardUI struct {
	language string
	cancelAt string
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

func (u *recordingWizardUI) MultiSelect(title, body string, options []WizardOption, defaults []string) ([]string, error) {
	page := wizardPage{kind: "multiselect", title: title, body: body}
	for _, option := range options {
		page.labels = append(page.labels, option.Label)
	}
	u.pages = append(u.pages, page)
	if title == u.cancelAt {
		return nil, ErrWizardCancelled
	}
	return slices.Clone(defaults), nil
}

func (u *recordingWizardUI) Input(title, body, value string, _ func(string) error) (string, error) {
	u.pages = append(u.pages, wizardPage{kind: "input", title: title, body: body})
	return value, nil
}

func upgradeBothInput() WizardInput {
	return WizardInput{Version: "2.0.0-test", Language: "cn", WorkerService: true, ServerService: true,
		Manager: "systemd", Upgrades: []ProcessUpgrade{{Name: "worker", Version: "2.0.0-beta.5", PID: 4242}}}
}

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

func TestRunWizardShowsTheNoticeInTheChosenLanguage(t *testing.T) {
	isolateLanguage(t)
	for _, tc := range []struct{ start, chosen string }{{"en", "cn"}, {"cn", "en"}, {"en", "tw"}, {"tw", "en"}, {"en", "ko"}, {"ko", "en"}} {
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

func TestRunWizardSpeaksOfAnUpgrade(t *testing.T) {
	isolateLanguage(t)
	useLanguage(t, "en")
	for _, tc := range []struct {
		name      string
		upgrade   bool
		v1Upgrade bool
		wantUp    bool
	}{
		{"fresh", false, false, false},
		{"v2-upgrade", true, false, true},
		{"v1-upgrade", false, true, true},
	} {
		key := func(installKey, upgradeKey string) string {
			if tc.wantUp {
				return upgradeKey
			}
			return installKey
		}
		in := upgradeBothInput()
		in.Upgrade = tc.upgrade
		in.V1Upgrade = tc.v1Upgrade
		ui := &recordingWizardUI{language: "en"}
		testassert.NoErr(t, testassert.ErrOf(RunWizard(ui, in)), "%s", tc.name)
		testassert.Eq(t, ui.pages[1].title, config.Text(key("setup.wizard_title", "setup.wizard_title_upgrade"), in.Version), "%s title", tc.name)
		confirm := ui.pages[len(ui.pages)-1]
		testassert.Eq(t, confirm.title, config.Text(key("setup.wizard_confirm", "setup.wizard_confirm_upgrade")), "%s confirm title", tc.name)
		testassert.False(t, len(confirm.labels) == 0 || confirm.labels[0] != config.Text(key("setup.wizard_install", "setup.wizard_upgrade")), "%s confirm options %q", tc.name, confirm.labels)

		failing := WizardInput{Version: "2.0.0-test", Language: "en", WorkerService: true, RemoteDefault: true,
			ServerURL: "http://192.0.2.10:7878", Upgrade: tc.upgrade, V1Upgrade: tc.v1Upgrade,
			TestServer: func(string) (ServerProbe, error) { return ServerProbe{}, errors.New("connection refused") }}
		failed := config.Text("setup.wizard_test_failed")
		ui = &recordingWizardUI{language: "en", cancelAt: failed}
		testassert.ErrIs(t, testassert.ErrOf(RunWizard(ui, failing)), ErrWizardCancelled, "%s failed test", tc.name)
		page := ui.pages[len(ui.pages)-1]
		wantCancel := config.Text(key("setup.wizard_cancel_install", "setup.wizard_cancel_upgrade"))
		testassert.False(t, page.title != failed || len(page.labels) != 2 || page.labels[1] != wantCancel, "%s failed test page %+v, want cancel %q", tc.name, page, wantCancel)
	}
}

func TestConfirmSummaryAlignsContinuationLines(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument(nil)
	in := WizardInput{Manager: "systemd", Upgrades: []ProcessUpgrade{
		{Name: "server", Version: "2.0.0-beta.4", PID: 400923},
		{Name: "worker", Version: "2.0.0-beta.4", PID: 398255},
	}}
	for _, lang := range config.Languages {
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

func TestLanguageOptionsMatchConfigLanguages(t *testing.T) {
	isolateLanguage(t)
	useLanguage(t, "en")
	opts := languageOptions("tw")
	testassert.Len(t, opts, len(config.Languages))
	wantValues := []string{"cn", "tw", "en", "ja", "ko"}
	wantLabels := []string{
		"简体中文",
		"繁體中文" + config.Text("setup.wizard_language_current"),
		"English",
		"日本語",
		"한국어",
	}
	for i := range wantValues {
		testassert.Eq(t, opts[i].Value, wantValues[i], "value[%d]", i)
		testassert.Eq(t, opts[i].Label, wantLabels[i], "label[%d]", i)
	}
}

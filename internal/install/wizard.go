package install

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/huh"
	"github.com/mattn/go-runewidth"

	"github.com/dualface/kander/v2/internal/config"
)

func isTTY(file *os.File) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func RequireInteractive() error {
	if isTTY(os.Stdin) && isTTY(os.Stdout) {
		return nil
	}
	return fmt.Errorf("%s", config.Text("install.requires_terminal"))
}

var applyWizardLanguage = func(lang string) {
	config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
}

func SetWizardLanguageForTest(t testing.TB, apply func(string)) {
	t.Helper()
	previous := applyWizardLanguage
	applyWizardLanguage = apply
	t.Cleanup(func() { applyWizardLanguage = previous })
}

func supportedLanguage(lang string) bool { return slices.Contains(config.Languages, lang) }

var ErrWizardCancelled = errors.New("install wizard cancelled")

type WizardOption struct {
	Label string
	Value string
}

type WizardUI interface {
	Note(title, body string) error
	Select(title, body string, options []WizardOption, value string) (string, error)
	MultiSelect(title, body string, options []WizardOption, defaults []string) ([]string, error)
	Input(title, body, value string, validate func(string) error) (string, error)
}

type TerminalWizardUI struct{}

func runForm(field huh.Field) error {
	err := huh.NewForm(huh.NewGroup(field)).Run()
	if errors.Is(err, huh.ErrUserAborted) {
		return ErrWizardCancelled
	}
	return err
}

var noteDescriptionReplacer = strings.NewReplacer(
	`\`, `\\`,
	`_`, `\_`,
	`*`, `\*`,
	"`", "\\`",
)

var runWizardForm = runForm

func newNoteField(title, body string) *huh.Note {
	return huh.NewNote().Title(title).Description(noteDescriptionReplacer.Replace(body)).Next(true)
}

func (TerminalWizardUI) Note(title, body string) error {
	return runWizardForm(newNoteField(title, body))
}

func (TerminalWizardUI) Select(title, body string, options []WizardOption, value string) (string, error) {
	items := make([]huh.Option[string], 0, len(options))
	for _, option := range options {
		items = append(items, huh.NewOption(option.Label, option.Value))
	}
	field := huh.NewSelect[string]().Title(title).Options(items...).Value(&value)
	if body != "" {
		field = field.Description(body)
	}
	err := runForm(field)
	return value, err
}

func (TerminalWizardUI) MultiSelect(title, body string, options []WizardOption, defaults []string) ([]string, error) {
	items := make([]huh.Option[string], 0, len(options))
	for _, option := range options {
		items = append(items, huh.NewOption(option.Label, option.Value))
	}
	selected := slices.Clone(defaults)
	field := huh.NewMultiSelect[string]().Title(title).Options(items...).Value(&selected)
	if body != "" {
		field = field.Description(body)
	}
	err := runForm(field)
	return selected, err
}

func (TerminalWizardUI) Input(title, body, value string, validate func(string) error) (string, error) {
	field := huh.NewInput().Title(title).Value(&value).Validate(validate)
	if body != "" {
		field = field.Description(body)
	}
	err := runForm(field)
	return value, err
}

type ProcessUpgrade struct {
	Name    string
	Version string
	PID     int
}

type ServerProbe struct {
	Version  string
	Protocol int
}

const DefaultListen = "127.0.0.1:7878"

type WizardInput struct {
	NoServer                     bool
	NoWorkerService              bool
	Version                      string
	Language                     string
	ServerURL                    string
	RemoteDefault                bool
	WorkerService, ServerService bool
	Listen                       string
	Manager                      string
	Upgrades                     []ProcessUpgrade
	TestServer                   func(serverURL string) (ServerProbe, error)
	Upgrade                      bool
	V1Upgrade                    bool
}

func (in WizardInput) isUpgrade() bool { return in.Upgrade || in.V1Upgrade }

func (in WizardInput) text(key, upgradeKey string, args ...any) string {
	if in.isUpgrade() {
		key = upgradeKey
	}
	return config.Text(key, args...)
}

type WizardChoice struct {
	Language string
	Local    bool
	Listen   string
	URL      string
	Server   ServerProbe
}

const (
	serverModeLocal  = "local"
	serverModeRemote = "remote"
)

func RunWizard(ui WizardUI, in WizardInput) (WizardChoice, error) {
	var choice WizardChoice
	lang := in.Language
	if !supportedLanguage(lang) {
		lang = "en"
	}
	lang, err := ui.Select(config.Text("install.choose_language"), "", languageOptions(lang), lang)
	if err != nil {
		return choice, err
	}
	applyWizardLanguage(lang)
	choice.Language = lang
	if err := ui.Note(in.text("setup.wizard_title", "setup.wizard_title_upgrade", in.Version), wizardNotice(in)); err != nil {
		return choice, err
	}
	if !in.NoServer {
		if err := chooseServer(ui, in, &choice); err != nil {
			return choice, err
		}
	}
	confirm, err := ui.Select(in.text("setup.wizard_confirm", "setup.wizard_confirm_upgrade"), confirmSummary(in, choice), []WizardOption{
		{Label: in.text("setup.wizard_install", "setup.wizard_upgrade"), Value: "install"},
		{Label: config.Text("setup.wizard_cancel"), Value: "cancel"},
	}, "install")
	if err != nil {
		return choice, err
	}
	if confirm != "install" {
		return choice, ErrWizardCancelled
	}
	return choice, nil
}

const (
	planUpgradeWorker = "upgrade-worker"
	planUpgradeBoth   = "upgrade-both"
	planAsk           = "ask"
)

func serverPlan(in WizardInput) string {
	switch {
	case in.WorkerService && in.RemoteDefault:
		return planUpgradeWorker
	case in.WorkerService && in.ServerService:
		return planUpgradeBoth
	}
	return planAsk
}

func chooseServer(ui WizardUI, in WizardInput, choice *WizardChoice) error {
	switch serverPlan(in) {
	case planUpgradeWorker:
		return testConfiguredServer(ui, in, choice)
	case planUpgradeBoth:
		choice.Local, choice.Listen = true, cmp.Or(in.Listen, DefaultListen)
		return nil
	}
	mode := serverModeLocal
	if in.RemoteDefault {
		mode = serverModeRemote
	}
	mode, err := ui.Select(config.Text("setup.wizard_server_mode"), "", []WizardOption{
		{Label: config.Text("setup.wizard_server_local"), Value: serverModeLocal},
		{Label: config.Text("setup.wizard_server_remote"), Value: serverModeRemote},
	}, mode)
	if err != nil {
		return err
	}
	if mode != serverModeLocal {
		return askServer(ui, in, choice)
	}
	choice.Local = true
	choice.Listen, err = askListenScope(ui)
	return err
}

const (
	listenLoopback       = DefaultListen
	listenEveryInterface = "[::]:7878"
)

func askListenScope(ui WizardUI) (string, error) {
	return ui.Select(config.Text("setup.wizard_listen_scope"), config.Text("setup.wizard_listen_lan_warning"), []WizardOption{
		{Label: config.Text("setup.wizard_listen_loopback", listenLoopback), Value: listenLoopback},
		{Label: config.Text("setup.wizard_listen_lan", listenEveryInterface), Value: listenEveryInterface},
	}, listenLoopback)
}

func ListensOnEveryInterface(listen string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return false
	}
	if host == "" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsUnspecified()
}

func tryServer(ui WizardUI, in WizardInput, address string, choice *WizardChoice) (bool, error) {
	address = strings.TrimRight(strings.TrimSpace(address), "/")
	probe, testErr := in.TestServer(address)
	if testErr == nil {
		choice.URL, choice.Server = address, probe
		return true, nil
	}
	return false, offerRetry(ui, in, testErr)
}

func testConfiguredServer(ui WizardUI, in WizardInput, choice *WizardChoice) error {
	if ok, err := tryServer(ui, in, in.ServerURL, choice); ok || err != nil {
		return err
	}
	return askServer(ui, in, choice)
}

func askServer(ui WizardUI, in WizardInput, choice *WizardChoice) error {
	address := in.ServerURL
	for {
		var err error
		if address, err = ui.Input(config.Text("setup.wizard_server_url"), "", address, validServerURL); err != nil {
			return err
		}
		if ok, err := tryServer(ui, in, address, choice); ok || err != nil {
			return err
		}
	}
}

func offerRetry(ui WizardUI, in WizardInput, testErr error) error {
	next, err := ui.Select(config.Text("setup.wizard_test_failed"), config.Text("setup.wizard_test_reason", testErr.Error()), []WizardOption{
		{Label: config.Text("setup.wizard_retry"), Value: "retry"},
		{Label: in.text("setup.wizard_cancel_install", "setup.wizard_cancel_upgrade"), Value: "cancel"},
	}, "retry")
	if err != nil {
		return err
	}
	if next != "retry" {
		return ErrWizardCancelled
	}
	return nil
}

func languageOptions(configured string) []WizardOption {
	options := []WizardOption{
		{Label: config.Text("install.language_cn"), Value: "cn"},
		{Label: config.Text("install.language_en"), Value: "en"},
		{Label: config.Text("install.language_ja"), Value: "ja"},
	}
	for i := range options {
		if options[i].Value == configured {
			options[i].Label += config.Text("setup.wizard_language_current")
		}
	}
	return options
}

func languageLabel(lang string) string {
	for _, option := range languageOptions("") {
		if option.Value == lang {
			return option.Label
		}
	}
	return lang
}

func wizardNotice(in WizardInput) string {
	lines := []string{config.Text("setup.wizard_notice")}
	if in.V1Upgrade {
		lines = append(lines, "", config.Text("setup.wizard_notice_v1_upgrade"))
	}
	if len(in.Upgrades) > 0 {
		lines = append(lines, "", config.Text("setup.wizard_upgrades"))
		for _, up := range in.Upgrades {
			lines = append(lines, "  "+processLine(up))
		}
	}
	return strings.Join(lines, "\n")
}

func processLine(up ProcessUpgrade) string {
	pid := config.Text("setup.pid_unknown")
	if up.PID > 0 {
		pid = "pid " + strconv.Itoa(up.PID)
	}
	return fmt.Sprintf("%-8s %s (%s)", up.Name, up.Version, pid)
}

func confirmSummary(in WizardInput, choice WizardChoice) string {
	var server string
	var kinds []string
	if !in.NoServer && choice.Local {
		server = config.Text("setup.wizard_summary_local", choice.Listen)
		kinds = append(kinds, "server")
	} else if !in.NoServer {
		server = config.Text("setup.wizard_summary_remote", choice.URL, choice.Server.Version, choice.Server.Protocol)
	}
	if !in.NoWorkerService {
		kinds = append(kinds, "worker")
	}
	services := strings.Join(kinds, ", ")
	if Packaged() {
		services = config.Text("setup.msix_services")
	} else if len(kinds) == 0 {
		services = config.Text("setup.wizard_summary_none")
	} else if in.Manager != "" {
		services += " (" + in.Manager + ")"
	} else {
		services = config.Text("setup.wizard_summary_no_manager")
	}
	rows := [][2]string{
		{config.Text("setup.wizard_summary_language"), languageLabel(choice.Language)},
	}
	if !in.NoServer {
		rows = append(rows, [2]string{"server", server})
	}
	if !in.NoServer && choice.Local && ListensOnEveryInterface(choice.Listen) {
		rows = append(rows, [2]string{"", config.Text("setup.wizard_listen_lan_warning")})
	}
	rows = append(rows, [2]string{config.Text("setup.wizard_summary_services"), services})
	if len(in.Upgrades) > 0 {
		var names []string
		for _, up := range in.Upgrades {
			names = append(names, processLine(up))
		}
		rows = append(rows, [2]string{config.Text("setup.wizard_summary_restart"), strings.Join(names, "\n")})
	}
	var out []string
	for _, row := range rows {
		label := PadLabel(row[0], summaryLabelWidth)
		indent := strings.Repeat(" ", runewidth.StringWidth(label))
		out = append(out, label+strings.ReplaceAll(row[1], "\n", "\n"+indent))
	}
	return strings.Join(out, "\n")
}

const summaryLabelWidth = 10

func PadLabel(label string, width int) string {
	w := runewidth.StringWidth(label)
	if w >= width {
		return label + "  "
	}
	return label + strings.Repeat(" ", width-w)
}

func validServerURL(value string) error {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New(config.Text("setup.wizard_server_url_invalid"))
	}
	return nil
}

func LocalServerURL(listen string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return config.DefaultServerURL
	}
	ip := net.ParseIP(host)
	if strings.EqualFold(host, "localhost") || ip == nil || !ip.IsLoopback() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

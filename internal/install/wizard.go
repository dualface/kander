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

// RequireInteractive refuses an install without a terminal on stdin and stdout.
func RequireInteractive() error {
	if isTTY(os.Stdin) && isTTY(os.Stdout) {
		return nil
	}
	return fmt.Errorf("%s", config.Text("install.requires_terminal"))
}

// applyWizardLanguage switches the interface language once the person picked one, so the
// rest of the wizard speaks it. Tests replace it to keep the process language unchanged.
var applyWizardLanguage = func(lang string) {
	config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
}

// SetWizardLanguageForTest replaces how the wizard switches the interface language for the rest
// of t, so a test of another package keeps the process language.
func SetWizardLanguageForTest(t testing.TB, apply func(string)) {
	t.Helper()
	previous := applyWizardLanguage
	applyWizardLanguage = apply
	t.Cleanup(func() { applyWizardLanguage = previous })
}

func supportedLanguage(lang string) bool { return slices.Contains(config.Languages, lang) }

// ErrWizardCancelled is the answer of a wizard the person left: an abort key, or the cancel
// choice of a failed connection test or of the confirmation page. Nothing was written.
var ErrWizardCancelled = errors.New("install wizard cancelled")

// WizardOption is one choice of a wizard question.
type WizardOption struct {
	Label string
	Value string
}

// WizardUI is the input surface of the install wizard. The terminal implementation uses Huh;
// tests script it. Every method returns ErrWizardCancelled when the person aborts.
type WizardUI interface {
	// Note shows a page of text the person acknowledges.
	Note(title, body string) error
	// Select asks for one of options and returns its value; value is the default.
	Select(title, body string, options []WizardOption, value string) (string, error)
	// Input asks for a line of text; value is the default and validate checks the answer.
	Input(title, body, value string, validate func(string) error) (string, error)
}

// TerminalWizardUI asks the wizard questions with Huh forms on the terminal.
type TerminalWizardUI struct{}

func runForm(field huh.Field) error {
	err := huh.NewForm(huh.NewGroup(field)).Run()
	if errors.Is(err, huh.ErrUserAborted) {
		return ErrWizardCancelled
	}
	return err
}

// Note shows title and body until the person continues.
func (TerminalWizardUI) Note(title, body string) error {
	return runForm(huh.NewNote().Title(title).Description(body).Next(true))
}

// Select asks for one of options.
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

// Input asks for a line of text.
func (TerminalWizardUI) Input(title, body, value string, validate func(string) error) (string, error) {
	field := huh.NewInput().Title(title).Value(&value).Validate(validate)
	if body != "" {
		field = field.Description(body)
	}
	err := runForm(field)
	return value, err
}

// ProcessUpgrade names a running server or worker that the install steps will replace.
type ProcessUpgrade struct {
	Name    string
	Version string
	PID     int
}

// ServerProbe is what the connection test of a server address learned.
type ServerProbe struct {
	Version  string
	Protocol int
}

// DefaultListen is the listen address of a new local server.
const DefaultListen = "127.0.0.1:7878"

// WizardInput is what the wizard shows and offers as defaults.
type WizardInput struct {
	// NoServer skips server questions, connection tests and the server summary.
	NoServer bool
	// NoWorkerService omits the worker service from the confirmation summary.
	NoWorkerService bool
	// Version is the version of the running kander.
	Version string
	// Language is the configured interface language, the default of the language question.
	Language string
	// ServerURL is the configured server.url, the default address of a remote server.
	ServerURL string
	// RemoteDefault makes "connect to another server" the default server mode: server.url names
	// another host.
	RemoteDefault bool
	// WorkerService and ServerService report a Kander-managed worker and server service on this
	// host; with them the wizard does not ask for the server mode (see serverPlan).
	WorkerService, ServerService bool
	// Listen is the listen address of the existing server service, or DefaultListen.
	Listen string
	// Manager names the service manager of this host, empty when none is usable.
	Manager string
	// Upgrades lists the processes the install steps will upgrade and restart.
	Upgrades []ProcessUpgrade
	// TestServer sends the version request to a server address and checks the protocol.
	TestServer func(serverURL string) (ServerProbe, error)
	// Upgrade makes the wizard speak of an upgrade instead of an installation: the caller found
	// an earlier install on this host.
	Upgrade bool
}

// text is the wizard text of key, or of upgradeKey when the wizard upgrades an earlier install.
func (in WizardInput) text(key, upgradeKey string, args ...any) string {
	if in.Upgrade {
		key = upgradeKey
	}
	return config.Text(key, args...)
}

// WizardChoice is what the person confirmed.
type WizardChoice struct {
	Language string
	// Local selects a server on this host listening at Listen; otherwise URL names the server
	// the connection test reached, which answered Server.
	Local  bool
	Listen string
	URL    string
	Server ServerProbe
}

// Server mode values of the wizard.
const (
	serverModeLocal  = "local"
	serverModeRemote = "remote"
)

// RunWizard asks the install questions in order: the language, the notice, the server mode and
// the listen scope or server address (tested at once) when serverPlan asks for them, and the
// confirmation. The language comes first so the notice and every later page speak the chosen
// language. It writes nothing; a cancelled wizard returns ErrWizardCancelled.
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

// Server plans of the wizard, decided by serverPlan.
const (
	// planUpgradeWorker: a worker service runs here and server.url names another host. The wizard
	// tests that server and installs only the worker; a local server service stays as it is.
	planUpgradeWorker = "upgrade-worker"
	// planUpgradeBoth: worker and server services run here and server.url names no other host.
	// The wizard keeps the server's listen address and upgrades both.
	planUpgradeBoth = "upgrade-both"
	// planAsk: anything else; the wizard asks for the server mode.
	planAsk = "ask"
)

// serverPlan decides whether the wizard asks for the server mode. It asks only when this host
// runs neither a worker service that already names another server nor both services.
func serverPlan(in WizardInput) string {
	switch {
	case in.WorkerService && in.RemoteDefault:
		return planUpgradeWorker
	case in.WorkerService && in.ServerService:
		return planUpgradeBoth
	}
	return planAsk
}

// chooseServer fills the server part of choice by serverPlan.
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

// Listen addresses of the listen scope question of a new local server.
const (
	listenLoopback       = DefaultListen
	listenEveryInterface = "[::]:7878"
)

// askListenScope asks whether a new local server listens on this host only, the default, or on
// every interface, with the warning against public servers.
func askListenScope(ui WizardUI) (string, error) {
	return ui.Select(config.Text("setup.wizard_listen_scope"), config.Text("setup.wizard_listen_lan_warning"), []WizardOption{
		{Label: config.Text("setup.wizard_listen_loopback", listenLoopback), Value: listenLoopback},
		{Label: config.Text("setup.wizard_listen_lan", listenEveryInterface), Value: listenEveryInterface},
	}, listenLoopback)
}

// ListensOnEveryInterface reports a listen address whose host is unspecified ("", 0.0.0.0, ::),
// which other hosts on the network can reach.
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

// tryServer tests address against in.TestServer; on success it records the server on choice
// and returns (true, nil). On failure it prompts for retry and returns (false, err).
func tryServer(ui WizardUI, in WizardInput, address string, choice *WizardChoice) (bool, error) {
	address = strings.TrimRight(strings.TrimSpace(address), "/")
	probe, testErr := in.TestServer(address)
	if testErr == nil {
		choice.URL, choice.Server = address, probe
		return true, nil
	}
	return false, offerRetry(ui, in, testErr)
}

// testConfiguredServer tests the configured server address first; only a failed test asks for
// another try, which may edit the address.
func testConfiguredServer(ui WizardUI, in WizardInput, choice *WizardChoice) error {
	if ok, err := tryServer(ui, in, in.ServerURL, choice); ok || err != nil {
		return err
	}
	return askServer(ui, in, choice)
}

// askServer asks for the address of another server until the connection test passes or the
// person cancels.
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

// offerRetry shows why the connection test failed and returns nil when the person tries again.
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

// languageLabel is the display name of lang.
func languageLabel(lang string) string {
	for _, option := range languageOptions("") {
		if option.Value == lang {
			return option.Label
		}
	}
	return lang
}

// wizardNotice is the page after the language: what Kander changes on this host, and the
// processes the install steps will restart.
func wizardNotice(in WizardInput) string {
	lines := []string{config.Text("setup.wizard_notice")}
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

// confirmSummary lists what the confirmation installs: language, server, services, restarts.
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
	if len(kinds) == 0 {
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
		// Continuation lines start at the value column of the first line.
		indent := strings.Repeat(" ", runewidth.StringWidth(label))
		out = append(out, label+strings.ReplaceAll(row[1], "\n", "\n"+indent))
	}
	return strings.Join(out, "\n")
}

// summaryLabelWidth is the label column of the confirmation summary.
const summaryLabelWidth = 10

// PadLabel pads label with spaces to width display columns; a wide character counts two.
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

// LocalServerURL is the server.url of a local server listening at listen: the listen host when
// it is a specific loopback address, otherwise 127.0.0.1, with the listen port.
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

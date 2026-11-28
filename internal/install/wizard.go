package install

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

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

func supportedLanguage(lang string) bool {
	for _, item := range config.Languages {
		if item == lang {
			return true
		}
	}
	return false
}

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
	// Version is the version of the running kander.
	Version string
	// Language is the configured interface language, the default of the language question.
	Language string
	// ServerURL is the configured server.url, the default address of a remote server.
	ServerURL string
	// RemoteDefault makes "connect to another server" the default server mode.
	RemoteDefault bool
	// Listen is the default listen address of a local server.
	Listen string
	// Manager names the service manager of this host, empty when none is usable.
	Manager string
	// Upgrades lists the processes the install steps will upgrade and restart.
	Upgrades []ProcessUpgrade
	// TestServer sends the version request to a server address and checks the protocol.
	TestServer func(serverURL string) (ServerProbe, error)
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

// RunWizard asks the install questions in order: the notice, the language, the server mode,
// the listen or server address (tested at once), and the confirmation. It writes nothing; a
// cancelled wizard returns ErrWizardCancelled.
func RunWizard(ui WizardUI, in WizardInput) (WizardChoice, error) {
	var choice WizardChoice
	if err := ui.Note(config.Text("setup.wizard_title", in.Version), wizardNotice(in)); err != nil {
		return choice, err
	}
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
	mode := serverModeLocal
	if in.RemoteDefault {
		mode = serverModeRemote
	}
	mode, err = ui.Select(config.Text("setup.wizard_server_mode"), "", []WizardOption{
		{Label: config.Text("setup.wizard_server_local"), Value: serverModeLocal},
		{Label: config.Text("setup.wizard_server_remote"), Value: serverModeRemote},
	}, mode)
	if err != nil {
		return choice, err
	}
	if mode == serverModeLocal {
		choice.Local = true
		listen := in.Listen
		if listen == "" {
			listen = DefaultListen
		}
		choice.Listen, err = ui.Input(config.Text("setup.wizard_listen"), config.Text("setup.wizard_listen_hint"), listen, validListen)
		if err != nil {
			return choice, err
		}
	} else if err := askServer(ui, in, &choice); err != nil {
		return choice, err
	}
	confirm, err := ui.Select(config.Text("setup.wizard_confirm"), confirmSummary(in, choice), []WizardOption{
		{Label: config.Text("setup.wizard_install"), Value: "install"},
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

// askServer asks for the address of another server until the connection test passes or the
// person cancels.
func askServer(ui WizardUI, in WizardInput, choice *WizardChoice) error {
	address := in.ServerURL
	for {
		var err error
		address, err = ui.Input(config.Text("setup.wizard_server_url"), "", address, validServerURL)
		if err != nil {
			return err
		}
		address = strings.TrimRight(strings.TrimSpace(address), "/")
		probe, testErr := in.TestServer(address)
		if testErr == nil {
			choice.URL, choice.Server = address, probe
			return nil
		}
		next, err := ui.Select(config.Text("setup.wizard_test_failed"), config.Text("setup.wizard_test_reason", testErr.Error()), []WizardOption{
			{Label: config.Text("setup.wizard_retry"), Value: "retry"},
			{Label: config.Text("setup.wizard_cancel_install"), Value: "cancel"},
		}, "retry")
		if err != nil {
			return err
		}
		if next != "retry" {
			return ErrWizardCancelled
		}
	}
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

// wizardNotice is the first page: what Kander changes on this host, and the processes the
// install steps will restart.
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
	var server, services string
	if choice.Local {
		server = config.Text("setup.wizard_summary_local", choice.Listen)
		services = "server, worker"
	} else {
		server = config.Text("setup.wizard_summary_remote", choice.URL, choice.Server.Version, choice.Server.Protocol)
		services = "worker"
	}
	if in.Manager != "" {
		services += " (" + in.Manager + ")"
	} else {
		services = config.Text("setup.wizard_summary_no_manager")
	}
	rows := [][2]string{
		{config.Text("setup.wizard_summary_language"), languageLabel(choice.Language)},
		{"server", server},
		{config.Text("setup.wizard_summary_services"), services},
	}
	if len(in.Upgrades) > 0 {
		var names []string
		for _, up := range in.Upgrades {
			names = append(names, processLine(up))
		}
		rows = append(rows, [2]string{config.Text("setup.wizard_summary_restart"), strings.Join(names, "\n            ")})
	}
	var out []string
	for _, row := range rows {
		out = append(out, PadLabel(row[0], 10)+row[1])
	}
	return strings.Join(out, "\n")
}

// PadLabel pads label with spaces to width display columns; a wide character counts two.
func PadLabel(label string, width int) string {
	w := runewidth.StringWidth(label)
	if w >= width {
		return label + "  "
	}
	return label + strings.Repeat(" ", width-w)
}

func validListen(value string) error {
	_, port, err := net.SplitHostPort(strings.TrimSpace(value))
	if n, convErr := strconv.Atoi(port); err != nil || convErr != nil || n <= 0 || n > 65535 {
		return errors.New(config.Text("setup.wizard_listen_invalid"))
	}
	return nil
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
	switch {
	case strings.EqualFold(host, "localhost"):
		host = "127.0.0.1"
	case ip == nil || !ip.IsLoopback():
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

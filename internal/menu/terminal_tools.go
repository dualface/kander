package menu

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
)

type TerminalTool struct {
	Path    string
	OffPath string
	Error   string
}

func (t TerminalTool) Available() bool { return t.Path != "" && t.Error == "" }

func (t TerminalTool) Installed() bool { return t.Available() || t.OffPath != "" }

type TerminalTools struct {
	Herdr     TerminalTool
	Tmux      TerminalTool
	Luvus     TerminalTool
	HerdrCore TerminalTool

	HerdrCoreDown string

	HerdrCoreUnknown string
}

func (t TerminalTools) NeedsHerdrInstall() bool {
	return !t.Herdr.Installed() && !t.Tmux.Available() && !t.Luvus.Available() && !t.HerdrCore.Available()
}

func herdrDefaultBinaries(windows bool) []string {
	if windows {
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			return nil
		}
		return []string{filepath.Join(local, "Programs", "Herdr", "bin", builtin.HerdrExecutable+".exe")}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{filepath.Join(home, ".local", "bin", builtin.HerdrExecutable)}
}

func defaultToolBinary(name string) string {
	if name != builtin.HerdrExecutable {
		return ""
	}
	for _, candidate := range herdrDefaultBinaries(isWindowsOS()) {
		if fileExists(candidate) {
			return candidate
		}
	}
	return ""
}

func probeTerminalTool(backend terminal.Backend) TerminalTool {
	name := backend.Executable()
	result := TerminalTool{Path: lookPath(name)}
	if result.Path == "" {
		result.OffPath = defaultToolBinary(name)
		return result
	}
	args := backend.VersionArgs()
	out, err := terminal.VersionOutput(result.Path, args)
	if err != nil {
		result.Error = strings.Join(args, " ") + ": " + err.Error()
	} else if strings.TrimSpace(out) == "" {
		result.Error = config.Text("menu.empty_version_output")
	}
	return result
}

func CheckTerminalTools() TerminalTools {
	tools := TerminalTools{Herdr: probeTerminalTool(herdrBackend())}
	if !isWindowsOS() {
		tools.Tmux = probeTerminalTool(tmuxBackend())
		tools.Luvus = probeTerminalTool(luvusBackend())
	}
	if !herdrCoreUnsupported() {
		tools.HerdrCore = probeTerminalTool(herdrCoreBackend())
	}
	if tools.HerdrCore.Available() {
		if isWindowsOS() {
			tools.HerdrCoreDown, tools.HerdrCoreUnknown = probeHerdrCoreStatus(tools.HerdrCore.Path)
		} else {
			tools.HerdrCoreDown = probeHerdrCoreServer(systemHerdrCoreSocketEnv())
		}
	}
	return tools
}

func herdrCoreBackend() terminal.Backend {
	backend, _ := terminal.Lookup(builtin.HerdrCore)
	return backend
}

func herdrBackend() terminal.Backend {
	backend, _ := terminal.Lookup(builtin.Herdr)
	return backend
}

func tmuxBackend() terminal.Backend {
	backend, _ := terminal.Lookup(builtin.Tmux)
	return backend
}

func luvusBackend() terminal.Backend {
	backend, _ := terminal.Lookup(builtin.Luvus)
	return backend
}

func HerdrInstallPrompt() string {
	if isWindowsOS() {
		return config.Text("menu.herdr_is_not_available_we_recommend_herdr")
	}
	return config.Text("menu.neither_herdr_nor_tmux_is_available_we_recommend_herdr")
}

func HerdrInstallCommand() string {
	if isWindowsOS() {
		return `powershell -ExecutionPolicy Bypass -c "irm https://herdr.dev/install.ps1 | iex"`
	}
	return "curl -fsSL https://herdr.dev/install.sh | sh"
}

func (s *Session) InstallHerdr() ([]ReportLine, bool) {
	installed := false
	lines := CaptureReport(func() {
		hint(config.Text("menu.about_to_run") + HerdrInstallCommand())
		if err := runHerdrInstaller(); err != nil {
			warning(config.Text("menu.herdr_installation_failed_continuing") + err.Error())
			return
		}
		installed = true
		success(config.Text("menu.herdr_installer_completed"))

		if probed := probeTerminalTool(herdrBackend()); !probed.Available() {
			if probed.OffPath != "" {
				hint(config.Text("menu.herdr_installed_at_reopen_terminal", probed.OffPath))
			} else {
				hint(config.Text("menu.herdr_is_still_unavailable_to_this_process_check_path"))
			}
		}
	})
	return lines, installed
}

func runHerdrInstaller() error {
	if isWindowsOS() {
		cmd := exec.Command("powershell", "-ExecutionPolicy", "Bypass", "-c", "irm https://herdr.dev/install.ps1 | iex")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}

	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	defer writer.Close()
	shell := exec.Command("sh")
	shell.Stdin, shell.Stdout, shell.Stderr = reader, os.Stdout, os.Stderr
	if err := shell.Start(); err != nil {
		return err
	}
	reader.Close()
	curl := exec.Command("curl", "-fsSL", "https://herdr.dev/install.sh")
	curl.Stdout, curl.Stderr = writer, os.Stderr
	downloadErr := curl.Run()
	writer.Close()
	shellErr := shell.Wait()
	if downloadErr != nil {
		return fmt.Errorf("curl: %w", downloadErr)
	}
	return shellErr
}

func offerHerdrInstall(tools TerminalTools) TerminalTools {
	if !tools.NeedsHerdrInstall() || !stdinStderrTTY() {
		return tools
	}
	hint(HerdrInstallCommand())
	selected, err := askChoice(HerdrInstallPrompt(), []choice{
		{Value: "install", Label: config.Text("menu.install_herdr")},
		{Value: "skip", Label: config.Text("menu.skip_and_continue_checking")},
	}, "skip")
	if err != nil || selected != "install" {
		return tools
	}
	session := &Session{}
	lines, _ := session.InstallHerdr()
	FlushReport(lines)
	return CheckTerminalTools()
}

func reportTerminalTools(tools TerminalTools) {
	report := func(name string, tool TerminalTool) {
		switch {
		case tool.Available():
			success(name + ": " + tool.Path)
		case tool.Path != "":
			warning(name + ": " + tool.Error)
		case tool.OffPath != "":
			warning(config.Text("menu.installed_but_not_in_path", name, tool.OffPath))
		default:
			hint(config.Text("menu.not_installed", name))
		}
	}
	report(builtin.HerdrExecutable, tools.Herdr)
	if !isWindowsOS() {
		report(builtin.TmuxExecutable, tools.Tmux)
	}

	if tools.Luvus.Path != "" {
		report(builtin.LuvusExecutable, tools.Luvus)
	}
	if herdrCoreUnsupported() {
		hint(herdrCoreUnsupportedText())
	} else {
		report(builtin.HerdrCoreExecutable, tools.HerdrCore)
	}
	if tools.HerdrCore.Available() {
		switch {
		case tools.HerdrCoreUnknown != "":
			hint(tools.HerdrCoreUnknown)
		case tools.HerdrCoreDown != "":
			hint(config.Text("herdr_core.doctor_not_running", tools.HerdrCoreDown))
		default:
			success(config.Text("herdr_core.doctor_running"))
		}
	}
	if tools.NeedsHerdrInstall() {
		if isWindowsOS() {
			suggest(config.Text("menu.herdr_is_not_available_we_recommend_installing"), HerdrInstallCommand())
		} else {
			suggest(config.Text("menu.neither_herdr_nor_tmux_is_available_we_recommend_installing"), HerdrInstallCommand())
		}
	}
}

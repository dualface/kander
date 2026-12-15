package menu

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
	"github.com/dualface/kander/v2/internal/terminal/direct"
)

var windowsOS = runtime.GOOS == "windows"

func isWindowsOS() bool {
	return windowsOS
}

func choicesWithCurrent(choices []Choice, current string) []Choice {
	for _, item := range choices {
		if item.Value == current {
			return choices
		}
	}
	unavailable := config.Text("menu.currently_unavailable")
	label := agentLabels()[current]
	if label == "" {
		// An agent this version does not know has no label; show its name as written.
		label = current
	}
	return append([]Choice{{Value: current, Label: label + " (" + unavailable + ")"}}, choices...)
}

func languageChoices() []Choice {
	out := make([]Choice, 0, len(config.Languages))
	for _, code := range config.Languages {
		out = append(out, Choice{Value: code, Label: config.FormatLanguageSummary(code)})
	}
	return out
}

// agentLanguageFixedChoices is the options-panel list for agent_language: each
// stored code with the catalog ID of its label.
var agentLanguageFixedChoices = []struct{ value, labelID string }{
	{"en", "menu.agent_language_choice.en"},
	{"zh-CN", "menu.agent_language_choice.zh_cn"},
	{"zh-TW", "menu.agent_language_choice.zh_tw"},
	{"ja", "menu.agent_language_choice.ja"},
	{"ko", "menu.agent_language_choice.ko"},
	{"es", "menu.agent_language_choice.es"},
	{"fr", "menu.agent_language_choice.fr"},
	{"de", "menu.agent_language_choice.de"},
}

// agentLanguageChoices returns the fixed list with labels in the current interface
// language, appending the current stored value when it is outside the list so
// hand-edited codes are not silently replaced; that value is labeled by its code.
func agentLanguageChoices(current string) []Choice {
	out := make([]Choice, 0, len(agentLanguageFixedChoices)+1)
	for _, item := range agentLanguageFixedChoices {
		out = append(out, Choice{Value: item.value, Label: config.Text(item.labelID)})
	}
	current = strings.TrimSpace(current)
	if current == "" {
		return out
	}
	for _, item := range out {
		if item.Value == current {
			return out
		}
	}
	return append(out, Choice{Value: current, Label: current})
}

func installTmux() bool {
	managers := []struct {
		name string
		argv []string
	}{
		{"brew", []string{"brew", "install", builtin.TmuxExecutable}},
		{"apt-get", []string{"apt-get", "install", "-y", builtin.TmuxExecutable}},
		{"dnf", []string{"dnf", "install", "-y", builtin.TmuxExecutable}},
		{"pacman", []string{"pacman", "-S", "--needed", "--noconfirm", builtin.TmuxExecutable}},
		{"apk", []string{"apk", "add", builtin.TmuxExecutable}},
	}
	var selected []string
	for _, manager := range managers {
		if lookPath(manager.name) != "" {
			selected = manager.argv
			break
		}
	}
	if selected == nil {
		warning(config.Text("menu.no_supported_package_manager_was_found_install_tmux_manually"))
		return false
	}
	if selected[0] != "brew" && os.Geteuid() > 0 {
		sudo := lookPath("sudo")
		if sudo == "" {
			warning(config.Text("menu.installing_tmux_requires_administrator_privileges", strings.Join(selected, " ")))
			return false
		}
		selected = append([]string{sudo}, selected...)
	}
	hint(config.Text("menu.about_to_run_2", strings.Join(selected, " ")))
	cmd := exec.Command(selected[0], selected[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil || lookPath(builtin.TmuxExecutable) == "" {
		warning(config.Text("menu.tmux_installation_failed_or_tmux_is_still_not_in"))
		return false
	}
	success(config.Text("menu.tmux_is_installed"))
	return true
}

func autoLauncherChoice() Choice {
	return Choice{
		Value: "auto",
		Label: config.Text("menu.choose_herdr_or_tmux_from_the_current_environment"),
	}
}

func tmuxLauncherChoices() []Choice {
	return []Choice{
		{Value: builtin.Tmux, Label: config.Text("menu.new_window_in_the_current_tmux_session")},
		{Value: builtin.TmuxSession, Label: config.Text("menu.new_window_in_a_per_project_tmux_session")},
	}
}

func optionalLauncherChoice(cfg *config.Config, executable, value, labelKey string) []Choice {
	installed := lookPath(executable) != ""
	if !installed && cfg.Launcher != value {
		return nil
	}
	label := config.Text(labelKey)
	if !installed {
		label += config.Text("menu.not_currently_installed")
	}
	return []Choice{{Value: value, Label: label}}
}

func herdrLauncherChoices(cfg *config.Config) []Choice {
	return optionalLauncherChoice(cfg, builtin.HerdrExecutable, builtin.Herdr, "menu.new_tab_in_the_current_herdr_workspace")
}

// luvusLauncherChoices offers luvus once installed, or keeps a configured
// luvus visible with the not-installed note.
func luvusLauncherChoices(cfg *config.Config) []Choice {
	return optionalLauncherChoice(cfg, builtin.LuvusExecutable, builtin.Luvus, "luvus.menu_choice")
}

// windowsLauncherChoices leaves out tmux and luvus: native Windows has neither.
// herdr has a native Windows build, so it is offered once installed.
func windowsLauncherChoices(cfg *config.Config) []Choice {
	choices := []Choice{{Value: direct.Console, Label: config.Text("menu.separate_windows_console")}}
	choices = append(choices, herdrLauncherChoices(cfg)...)
	choices = append(choices, herdrCoreLauncherChoices(cfg)...)
	choices = append(choices, definitionLauncherChoices()...)
	return append(choices, Choice{
		Value: direct.Foreground, Label: config.Text("menu.foreground_in_this_terminal"),
	})
}

func mergeModelSection(dst, src map[string]map[string]string) {
	for name, entry := range src {
		if dst[name] == nil {
			dst[name] = map[string]string{}
		}
		maps.Copy(dst[name], entry)
	}
}

func copyModels(src config.Models) config.Models {
	out := config.DefaultModels()
	mergeModelSection(out.Kanban, src.Kanban)
	mergeModelSection(out.Review, src.Review)
	// Keep Chat sparse: DefaultModels pre-creates every built-in Chat entry,
	// which would hide a later EnsureChatEntry fallback to that agent's
	// effective kanban large values.
	out.Chat = map[string]map[string]string{}
	mergeModelSection(out.Chat, src.Chat)
	mergeModelSection(out.ReviewRoles, src.ReviewRoles)
	return out
}

func (s *Session) setWorkflowEnum(mode string, allowed []string, key string, path []string, current string, apply func(*config.Config)) error {
	if !slices.Contains(allowed, mode) {
		return fmt.Errorf("%s", config.Text("config.must_be_one_of", key, strings.Join(allowed, ", ")))
	}
	if current == mode || s.policyEdit(apply) {
		return nil
	}
	if s.EditingOverlay() {
		return s.applyOverlayEdit(func(candidate map[string]any) {
			config.OverlaySet(candidate, mode, path...)
		})
	}
	apply(s.Config)
	s.ScopeDirty = true
	s.syncScopeRaw(path, mode)
	return nil
}

// SetIssueResultOnDone shares the completion handoff choice between both
// configuration UIs, with one validation and copy boundary.
func (s *Session) SetIssueResultOnDone(mode string) error {
	return s.setWorkflowEnum(mode, config.IssueResultModes, "issue.result_on_done",
		[]string{"issue", "result_on_done"}, s.Config.Issue.ResultOnDone,
		func(cfg *config.Config) { cfg.Issue.ResultOnDone = mode })
}

// SetGitBranchMode shares the branch mode choice between both configuration
// UIs, with one validation and copy boundary.
func (s *Session) SetGitBranchMode(mode string) error {
	return s.setWorkflowEnum(mode, config.GitBranchModes, "git.branch_mode",
		[]string{"git", "branch_mode"}, s.Config.Git.BranchMode,
		func(cfg *config.Config) { cfg.Git.BranchMode = mode })
}

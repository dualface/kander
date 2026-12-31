package menu

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
	"github.com/dualface/kander/v2/internal/terminal/direct"
)

type doctorRun struct {
	Source SetupSource

	Language string
	Server   ServerChoice

	Interactive bool

	ExpandKept bool
	Tools      TerminalTools
	Binaries   []install.PathKanderBinary

	ReadOnly                 bool
	DeferLegacyProjectRepair bool
	QuietProgress            bool
	OnConfigBackup           func(backupPath string)
}

type doctorOutcome struct {
	Healthy bool
	Steps   SetupResult

	Checks []ReportLine
	Report []ReportLine
}

func directDoctorRun(tools TerminalTools, binaries []install.PathKanderBinary, interactive bool) doctorRun {
	return doctorRun{Source: SetupDoctor, Language: config.ResolveScopeLanguage(), Server: ConfiguredServer(),
		Interactive: interactive, Tools: tools, Binaries: binaries}
}

func runDoctor(run doctorRun, style reportStyle, show func(ReportLine)) doctorOutcome {
	var outcome doctorOutcome
	out := func(line ReportLine) {
		outcome.Report = append(outcome.Report, line)
		if show != nil {
			show(line)
		}
	}
	other, isOther := runningOtherBinary()
	var otherLines []ReportLine
	if isOther {
		run.ReadOnly = true
		otherLines = CaptureReport(func() {
			defer setSection("")
			setSection(sectionEnvironment)
			warning(otherBinaryWarning(other))
		})
	}
	guard := CaptureReport(func() { outcome.Healthy = reportOutdatedRunningKander(run.Binaries) })
	if !outcome.Healthy {
		outcome.Checks = append(slices.Clone(otherLines), guard...)
		for _, line := range append(plainReport(otherLines), guard...) {
			out(line)
		}
		return outcome
	}
	cfgPath, _ := config.ConfigPath()
	view := doctorView{Source: run.Source, Language: run.Language, ConfigPath: cfgPath, ExpandKept: run.ExpandKept}

	if home, err := remote.Home(); err == nil && (!run.ReadOnly || clientIdentityExists(home)) {
		view.HostName, _ = remote.HostName(home)
	}
	printer := newDoctorPrinter(view, style, out)
	printer.header()
	for _, line := range otherLines {
		printer.add(line)
	}
	var init bool
	var initProjects []string
	checks := FollowReport(func() {
		defer setSection("")
		outcome.Healthy, init, initProjects = doctorChecks(run, &outcome.Steps)
	}, printer.add, printer.enter)
	outcome.Checks = append(otherLines, checks...)
	if isOther {
		outcome.Healthy = false
	}
	printer.finish(outcome.Steps.Files, init || run.Source == SetupInstall, initProjects)
	return outcome
}

func printReportLine(line ReportLine) {
	text := line.Text
	switch line.Level {
	case LevelOK:
		text = color("32", text)
	case LevelWarning:
		text = color("33", text)
	case LevelError:
		text = color("31", text)
	case LevelNote:
		text = color("1", text)
	}
	os.Stderr.WriteString(text + "\n")
}

func doctorChecks(run doctorRun, steps *SetupResult) (healthy bool, init bool, initProjects []string) {
	tools := run.Tools
	interactive := run.Interactive && !run.ReadOnly
	setSection(sectionEnvironment)
	if interactive {
		tools = offerHerdrInstall(tools)
	}
	healthy = true
	paths, err := currentPaths()
	if err != nil {
		failure(err.Error())
		return false, false, nil
	}
	agentConfig, agentConfigErr := config.Load(false)
	agents := findAgents(agentConfig)
	reportAdjust := func() bool { return true }
	if run.ReadOnly {
		enterSection(sectionServices)
		if install.Packaged() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			statuses := inspectServices(ctx, svcinstall.Kinds)
			cancel()
			healthy = reportPackagedServices(statuses) && healthy
		} else {
			healthy = reportBackgroundWorker() && healthy
		}
	} else {
		var adjust func(*config.Config)
		adjust, reportAdjust = doctorConfigAdjust(agents, tools, interactive)
		servicesReported, servicesHealthy := false, true
		reportServices := func(outcomes []ServiceOutcome) {
			servicesReported = true
			enterSection(sectionServices)
			servicesHealthy = reportServiceOutcomes(outcomes)
		}
		*steps = RunInstallSteps(SetupOptions{Language: run.Language, Server: run.Server, Source: run.Source,
			Interactive: interactive, AdjustConfig: adjust, OnConfigBackup: run.OnConfigBackup, ReportServices: reportServices, QuietProgress: run.QuietProgress})
		if !servicesReported {

			reportServices(steps.Services)
		}
		healthy = servicesHealthy && healthy
		setSection(sectionFiles)
		for i, item := range steps.Failures {
			healthy = false
			if !slices.Contains(steps.reportedFailures, i) {
				failure(item)
			}
		}
	}
	enterSection(sectionHost)
	if steps.HostUnhealthy && !slices.Contains(steps.Failures, config.Text("setup.host_unhealthy")) {
		healthy = false
		warning(config.Text("setup.host_unhealthy"))
	}
	if !reportLegacyProjectInstall(!run.ReadOnly && !run.DeferLegacyProjectRepair) {
		healthy = false
	}

	loaded, loadErr := config.Load(false)
	if loadErr == nil {
		if loaded.WelcomeComplete && !reportProjectReferences(paths, loaded) {
			healthy = false
			init = true
		}
		agentConfig = loaded
		agents = findAgents(agentConfig)
	}
	enterSection(sectionEnvironment)
	if !reportAdjust() {
		healthy = false
	}
	if loadErr != nil {
		if agentConfigErr == nil {
			warning(loadErr.Error())
		}
		healthy = false
	}
	success(config.Text("menu.install_mode_global"))
	if !reportRulesPackage(paths, run.ReadOnly, steps) {
		healthy = false
	}
	for name, path := range findCommands() {
		if path != "" {
			success(name + "  " + path)
		} else {
			healthy = false
			warning(commandMissingMessage(name))
		}
	}
	if !reportPathKanders(interactive, run.Binaries) {
		healthy = false
	}
	reportInteractiveSnapshot()
	reportTerminalTools(tools)
	if tools.Herdr.Error != "" || tools.Tmux.Error != "" || tools.Luvus.Error != "" {
		healthy = false
	}
	if !reportTerminalDefinitions() {
		healthy = false
	}
	if !reportAgentDefinitions() {
		healthy = false
	}
	if !reportHookDefinitions() {
		healthy = false
	}
	if message := remote.GitVersionWarning(); message != "" {
		warning(message)
	}
	reportGitHubCLI()
	healthy = reportLauncherHints(tools) && healthy
	reportOverlayScopeOnlyFields()
	if loadErr != nil {
		warning(loadErr.Error())
		enterSection(sectionAgents)
		reportAgentTable(agentConfig, agents)
		return false, false, nil
	}
	reportIgnoredConfig(loaded)
	reportPolicyOverrides(loaded)
	cfgPath, _ := config.ConfigPath()
	if loaded.WelcomeComplete {
		success(config.Text("setup.config_label") + "  " + tildePath(cfgPath))
	} else {
		hint(config.Text("menu.config_incomplete", cfgPath))
		maybeHintLegacyOnevoke()
	}
	healthy = validateConfiguredResources(loaded, agents, tools) && healthy
	enterSection(sectionAgents)
	healthy = reportAgentTable(agentConfig, agents) && healthy
	healthy = reportConfiguredAgentHelpers(agentConfig) && healthy
	initProjects = projectsMissingReferences(paths)
	init = init || len(initProjects) > 0 || steps.Cleanup.GlobalRulesChanged
	return healthy, init, initProjects
}

func reportRulesPackage(paths config.InstallPaths, readOnly bool, steps *SetupResult) bool {
	rulesVersion := ""
	var pkgReport install.RulesReport
	if !readOnly && steps != nil && steps.RulesVersion != "" {
		rulesVersion = steps.RulesVersion
		pkgReport = steps.PackageRulesReport
	} else {
		source, err := install.ActiveRulesSource(paths)
		if err != nil || source.Kind != install.RulesSourcePackage || source.Version == nil {
			return true
		}
		rulesVersion = source.Version.DisplayVersion()
		pkgReport, err = install.InspectPackageRules(paths, *source.Version)
		if err != nil {
			warning(err.Error())
			return false
		}
	}
	success(config.Text("doctor.rules_package_version", rulesVersion))
	healthy := true
	if len(pkgReport.Missing) > 0 {
		healthy = false
		warning(config.Text("doctor.rules_package_missing", rulesVersion, strings.Join(pkgReport.Missing, ", ")))
	}
	if len(pkgReport.Modified) > 0 {
		healthy = false
		warning(config.Text("doctor.rules_package_modified", rulesVersion, strings.Join(pkgReport.Modified, ", ")))
	}
	return healthy
}

func reportLauncherHints(tools TerminalTools) bool {
	var configuredLauncher string
	if loaded, loadErr := config.Load(false); loadErr == nil {
		if effective, effErr := config.Effective(loaded); effErr == nil {
			configuredLauncher = effective.Launcher
		}
	}
	if isWindowsOS() {
		success(config.Text("menu.windows_console_launcher_available"))
	} else if tools.Tmux.Available() {
		if os.Getenv("TMUX") == "" && configuredLauncher != builtin.TmuxSession && configuredLauncher != "auto" && configuredLauncher != builtin.Herdr && configuredLauncher != builtin.Luvus && configuredLauncher != builtin.HerdrCore {
			suggest(config.Text("menu.tmux_installed_but_not_in_a_session_start_one"), builtin.TmuxSessionHint)
		}
	} else {
		hint(config.Text(
			"menu.tmux_unavailable_welcome_can_select_foreground_mode",
		))
	}

	if tools.Herdr.Available() {
		if os.Getenv("HERDR_ENV") != "1" && configuredLauncher == builtin.Herdr {
			hint(config.Text(
				"menu.herdr_installed_but_not_currently_in_herdr_the_herdr",
			))
		}
	} else if configuredLauncher == builtin.Herdr {
		hint(config.Text(
			"menu.herdr_unavailable_welcome_can_select_another_launcher",
		))
	}
	return true
}

func reportAgentTable(agentConfig *config.Config, agents map[string]agentState) bool {
	healthy := true
	labels := agentLabels()
	anyExec, anyReview := false, false
	for _, name := range config.AgentNames() {
		state := agents[name]
		if labels[name] == "" {
			labels[name] = name
		}
		exec, review := agentUsable(state), reviewerUsable(state)
		anyExec = anyExec || exec
		anyReview = anyReview || review
		switch {
		case exec:
			success(labels[name] + "  " + state.Version + agentCapabilities(review))
		case state.Path != "":
			healthy = false
			warning(config.Text("menu.found_at_but_version_failed_it_is_unavailable_and", labels[name], state.Path))
		default:
			hint(labels[name] + "  " + config.Text("setup.agents_not_installed"))
		}
	}
	note(config.Text("menu.authentication_not_verified"))
	if !anyExec {
		healthy = false
		warning(config.Text("menu.no_executable_agent_found_kanban_cannot_start_tasks"))
	}
	if !anyReview {
		healthy = false
		warning(config.Text("menu.no_reviewer_found_reviews_cannot_run"))
	}
	return healthy
}

func agentCapabilities(review bool) string {
	text := config.Text("menu.execution")
	if review {
		text += config.Text("setup.list_separator") + config.Text("menu.review")
	}
	return noteText(text)
}

func reportIgnoredConfig(cfg *config.Config) {
	var ignored []string
	var unusable []string
	legacyAgentsSeen := map[string]struct{}{}
	for _, item := range cfg.Ignored {

		if item.Kind == config.IgnoredMisplacedField {
			unusable = append(unusable, config.IgnoredNotice(item))
			continue
		}
		if item.Kind == config.IgnoredLegacyAgentField && item.Source == "" && len(item.Path) >= 2 && item.Path[0] == "agents" {
			legacyAgentsSeen[item.Path[1]] = struct{}{}
		}
		ignored = append(ignored, config.IgnoredNotice(item))
	}
	if len(ignored) > 0 {
		hint(config.Text("menu.doctor_ignored_heading"))
		for _, notice := range ignored {
			hint(notice)
		}
	}
	if len(legacyAgentsSeen) > 0 {
		names := slices.Sorted(maps.Keys(legacyAgentsSeen))
		hint(config.Text("menu.doctor_legacy_agent_migrate_hint", strings.Join(names, ", ")))
	}
	for _, notice := range unusable {
		warning(notice)
	}
	for _, notice := range config.UnknownAgentRefNotices(cfg) {
		warning(notice)
	}
}

func reportPolicyOverrides(cfg *config.Config) {
	if len(cfg.Policy.Overrides) == 0 {
		return
	}
	hint(config.Text("policy.doctor_heading", cfg.Policy.Revision))
	for _, override := range cfg.Policy.Overrides {
		hint(config.PolicyOverrideText(override))

		if command.JSON() {
			command.Notify(config.NoticePolicyOverride, config.PolicyOverrideText(override))
		}
	}
}

func reportOverlayScopeOnlyFields() {
	messages := map[string]string{"config_dir": "menu.overlay_config_dir_ignored", "executor_code_mode": "menu.overlay_executor_code_mode_ignored"}
	for _, field := range config.ScopeOnlyAgentFields {
		file, names, err := config.OverlayAgentFieldOwners(field)
		if err != nil {

			return
		}
		for _, name := range names {
			warning(config.Text(messages[field], name, file))
		}
	}
}

func maybeHintLegacyOnevoke() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	legacy := filepath.Join(home, ".config", "onevoke", "config.json")
	if fileExists(legacy) {
		hint(config.Text(
			"menu.found_a_legacy_onevoke_config_at_copy_it_by", legacy,
		))
	}
}

func validateConfiguredResources(cfg *config.Config, agents map[string]agentState, tools TerminalTools) bool {
	healthy := true
	effective, err := config.Effective(cfg)
	if err != nil {
		warning(err.Error())
		return false
	}
	for _, selected := range config.ExecutionAgentsInUse(effective) {

		if config.HasAgent(selected) && !agentUsable(agents[selected]) {
			healthy = false
			warning(config.Text(
				"menu.configured_execution_agent_is_unavailable_install_it_then_run", selected,
			))
		}
	}
	if ok, msg := reviewGatePresent(); !ok {
		healthy = false
		warning(msg)
	}
	seenReviewers := map[string]struct{}{}
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			reviewer := config.ReviewerFor(effective, scale, role)
			key := role + "\x00" + reviewer
			if _, ok := seenReviewers[key]; ok {
				continue
			}
			seenReviewers[key] = struct{}{}
			if config.HasAgent(reviewer) && !reviewerUsable(agents[reviewer]) {
				healthy = false
				warning(config.Text(
					"menu.configured_reviewer_is_unavailable_install_it_then_run_kander", role, reviewer,
				))
			}
		}
	}
	launcher := effective.Launcher
	switch launcher {
	case builtin.Tmux, builtin.TmuxSession:
		if isWindowsOS() {
			healthy = false
			warning(config.Text(
				"menu.the_configured_launcher_is_but_native_windows_does_not", launcher,
			))
		} else if !tools.Tmux.Available() {
			healthy = false
			warning(config.Text(
				"menu.the_configured_launcher_is_but_tmux_is_not_in", launcher,
			))
		} else if !cfg.WelcomeComplete {
			break
		} else if launcher == builtin.TmuxSession {
			hint(config.Text(
				"menu.launcher_tmux_session_creates_or_reuses_a_per_project",
			))
		} else if os.Getenv("TMUX") == "" {
			hint(config.Text(
				"menu.launcher_tmux_requires_entering_the_tmux_session_shown_above",
			))
		}
	case direct.Console:
		if !isWindowsOS() {
			healthy = false
			warning(config.Text(
				"menu.the_configured_launcher_is_console_but_it_is_available",
			))
		} else if cfg.WelcomeComplete {
			hint(config.Text(
				"menu.launcher_console_starts_the_agent_in_a_separate_windows",
			))
		}
	case builtin.Herdr:
		if !tools.Herdr.Available() {
			healthy = false
			warning(config.Text(
				"menu.the_configured_launcher_is_herdr_but_herdr_is_not",
			))
		} else if !cfg.WelcomeComplete {
			break
		} else if os.Getenv("HERDR_ENV") != "1" {
			hint(config.Text(
				"menu.launcher_herdr_requires_running_inside_herdr_herdr_env_1",
			))
		} else if strings.TrimSpace(os.Getenv("HERDR_WORKSPACE_ID")) == "" {
			healthy = false
			warning(config.Text(
				"menu.the_configured_launcher_is_herdr_but_herdr_workspace_id",
			))
		} else {
			hint(config.Text(
				"menu.launcher_herdr_creates_a_tab_in_the_current_workspace",
			))
		}
	case builtin.Luvus:
		if isWindowsOS() {
			healthy = false
			warning(config.Text(
				"menu.the_configured_launcher_is_but_native_windows_does_not", launcher,
			))
		} else if !tools.Luvus.Available() {
			healthy = false
			warning(config.Text("luvus.doctor_not_in_path"))
		} else if !cfg.WelcomeComplete {
			break
		} else if os.Getenv("LUVUS_ENV") != "1" {
			hint(config.Text("luvus.doctor_not_inside"))
		} else if strings.TrimSpace(os.Getenv("LUVUS_PANE_ID")) == "" {
			healthy = false
			warning(config.Text("luvus.doctor_pane_id_missing"))
		} else {
			hint(config.Text("luvus.doctor_ready"))
		}
	case builtin.HerdrCore:
		healthy = validateHerdrCoreLauncher(effective, tools) && healthy
	case "auto":
		if !tools.Tmux.Available() && !tools.Herdr.Available() && !tools.Luvus.Available() && !tools.HerdrCore.Available() {
			healthy = false
			if tools.Herdr.OffPath != "" {

				warning(config.Text("menu.herdr_installed_at_reopen_terminal", tools.Herdr.OffPath))
			} else {

				key := "menu.the_configured_launcher_is_auto_but_neither_herdr_nor"
				if isWindowsOS() {
					key = "menu.the_configured_launcher_is_auto_but_herdr_is_not_available"
					if herdrCoreUnsupported() {
						key = "menu.the_configured_launcher_is_auto_but_only_herdr_can_run"
					}
				}
				warning(config.Text(key))
			}
		} else {
			key := "menu.launcher_auto_chooses_at_start_a_herdr_tab_if"
			if isWindowsOS() {
				key = "menu.launcher_auto_chooses_at_start_on_windows"
				if herdrCoreUnsupported() {
					key = "menu.launcher_auto_chooses_at_start_on_windows_only_herdr"
				}
			}
			hint(config.Text(key))
		}
	default:
		if !checkDefinitionLauncher(launcher) {
			healthy = false
		}
	case direct.Foreground:
		if cfg.WelcomeComplete {
			launcherHint := builtin.Tmux
			if isWindowsOS() {
				launcherHint = config.Text("menu.console")
			}
			hint(config.Text(
				"menu.launcher_foreground_requires_an_interactive_terminal_stdin_stdout_stderr", launcherHint,
			))
		}
	}
	return healthy
}

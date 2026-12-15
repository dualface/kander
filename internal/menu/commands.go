package menu

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

func prepareLanguage() {
	config.BindEffectiveLanguage()
}

// configBoardTimeout bounds the board path lookup of the human-readable
// kander config output, including the client's transport retries.
const configBoardTimeout = 3 * time.Second

// configClientID identifies the lookup; kander config never reads or creates
// the client home's client-id, and the server does not check it on this route.
const configClientID = "config-readonly"

// serverProjectDetails reads the board path and repository binding in one GET.
// A failed lookup is reported as unavailable and writes nothing.
func serverProjectDetails(cfg *config.Config) (string, string) {
	if cfg == nil || cfg.Project.Name == "" {
		return "", "unbound"
	}
	c, err := client.New(config.ServerURL(cfg), configClientID)
	if err != nil {
		return "", "unavailable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), configBoardTimeout)
	defer cancel()
	info, err := c.ProjectByName(ctx, cfg.Project.Name)
	if err != nil {
		return "", "unavailable"
	}
	kind := "unbound"
	if api.IsLocalRemote(info.Remote) {
		kind = "local"
	} else if info.Remote != "" {
		kind = "origin"
	}
	return info.BoardPath, kind
}

func printConfig(cfg *config.Config, language string) error {
	path, kind := serverProjectDetails(cfg)
	lines, err := config.FormatConfigLinesFor(cfg, path, language, kind)
	if err != nil {
		return err
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}

// NewDoctorCommand builds kander doctor.
func NewDoctorCommand() *cobra.Command {
	var files bool
	cmd := &cobra.Command{
		Use:  "doctor",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error { return command.Exit(doctor(files)) },
	}
	cmd.Flags().BoolVar(&files, "files", false, "")
	return cmd
}

// NewConfigCommand builds kander config.
func NewConfigCommand() *cobra.Command {
	return &cobra.Command{
		Use:  "config",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error { return command.Exit(runConfig()) },
	}
}

// Doctor implements kander doctor without flags.
func Doctor() int {
	return doctor(false)
}

// DoctorReport runs doctor for the TUI options panel: the install steps with the configured
// language and server and the checks, never a question, laid out in the doctor sections. show
// receives each laid-out line while doctor runs, on the goroutine that called DoctorReport. The
// result matches the exit code of kander doctor: true means the environment is healthy.
func DoctorReport(tools TerminalTools, show func(ReportLine)) bool {
	return runDoctor(directDoctorRun(tools, pathKanderBinaries(), false), reportStyle{Symbols: true}, show).Healthy
}

// doctor implements kander doctor: the install steps with the configured language and server,
// then the checks, without a confirmation. expand lists every unchanged file.
func doctor(expand bool) int {
	prepareLanguage()
	if command.JSON() {
		return doctorJSON(expand)
	}
	// runDoctor runs the version guard first, so an older binary stops before the herdr
	// install prompt and every repair.
	run := directDoctorRun(CheckTerminalTools(), pathKanderBinaries(), stdinStderrTTY())
	run.ExpandKept = expand
	outcome := runDoctor(run, terminalStyle(), printReportLine)
	if outcome.Healthy {
		return 0
	}
	return 1
}

func runConfig() int {
	// One read of the layers gives the loaded configuration, the one shown and the saved
	// language: what the notices report stays out of the output, so the output is the one of the
	// same layers without it.
	layered, err := config.LoadWithDisplay(false)
	if err != nil {
		return command.Fail(err)
	}
	cfg, shown := layered.Loaded, layered.Display
	notifyForwardCompat(cfg)
	notifyPolicy(cfg)
	if command.JSON() {
		for _, warning := range config.AgentWarnings() {
			command.Notify("agent_warning", warning)
		}
		return command.Result(configResult{Config: shown, Agents: displayAgents(shown), ProjectPolicy: cfg.Policy.Status()})
	}
	if err := printConfig(shown, layered.Language); err != nil {
		return command.Fail(err)
	}
	return 0
}

// configResult is the object of kander config --json: the configuration with the project_policy
// object beside its keys.
type configResult struct {
	*config.Config
	// Agents shadows the agents section of the configuration so that
	// agents.claude.executor_code_mode shows its value, false included; the file
	// leaves a false value out.
	Agents        map[string]any      `json:"agents,omitempty"`
	ProjectPolicy config.PolicyStatus `json:"project_policy"`
}

// claudeDisplay is the claude entry of kander config --json: the host settings
// with executor_code_mode always present.
type claudeDisplay struct {
	config.AgentHostSettings
	ExecutorCodeMode bool `json:"executor_code_mode"`
}

// displayAgents is the agents section kander config --json shows: every entry of
// cfg, and a claude entry with its executor_code_mode while claude is available.
func displayAgents(cfg *config.Config) map[string]any {
	out := make(map[string]any, len(cfg.Agents)+1)
	for name, settings := range cfg.Agents {
		out[name] = settings
	}
	if config.HasAgent(config.CodeModeAgent) {
		out[config.CodeModeAgent] = claudeDisplay{AgentHostSettings: cfg.Agents[config.CodeModeAgent], ExecutorCodeMode: config.ExecutorCodeMode(cfg)}
	}
	return out
}

// notifyPolicy reports the remarks about the project policy of the configuration: where its
// values could not come from, the keys of the cached policy this version ignores, and each file
// value the policy replaces. Like the other remarks they go to stderr, or into notices with --json.
func notifyPolicy(cfg *config.Config) {
	for _, notice := range cfg.Policy.Notices {
		command.Notify(notice.Code, notice.Message)
	}
}

// notifyForwardCompat reports what this version ignored in the configuration and the roles that
// name an agent it cannot use. Each item is one notice: unusable agents and unknown agent
// references carry agent_unusable, every other ignored item config_ignored. Without --json the
// notices go to stderr, with --json into the notices field, so stdout stays what the settings
// alone produce.
func notifyForwardCompat(cfg *config.Config) {
	if cfg == nil {
		return
	}
	for _, item := range cfg.Ignored {
		command.Notify("config_ignored", config.IgnoredNotice(item))
	}
	for _, notice := range config.UnknownAgentRefNotices(cfg) {
		command.Notify("agent_unusable", notice)
	}
}

// doctorLine is one report line of the result of kander doctor.
type doctorLine struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

// doctorJSON is doctor with --json: the same checks and repairs, never a prompt, with the report
// lines in the result. A run that an interactive doctor would have asked something in (a
// repair that needs a confirmation) is refused as an interactive form before any repair. An
// unhealthy installation is the result with healthy false and exit status 1.
func doctorJSON(expand bool) int {
	tools := CheckTerminalTools()
	binaries := pathKanderBinaries()
	// The version guard comes first: a running binary older than one on PATH stops doctor with
	// its own diagnostic, which the person needs more than a refusal to repair. Another binary
	// beside a Homebrew kander repairs nothing, so it has nothing to ask either.
	if _, other := runningOtherBinary(); !other && !runningKanderIsOutdated(binaries) {
		if reasons := confirmationsOf(tools, binaries); len(reasons) > 0 {
			return command.FailStatus(2, refuseDoctorConfirmations(reasons))
		}
	}
	run := directDoctorRun(tools, binaries, false)
	run.ExpandKept = expand
	outcome := runDoctor(run, reportStyle{}, nil)
	lines := make([]doctorLine, 0, len(outcome.Checks))
	for _, line := range outcome.Checks {
		// Each line of a block message is its own record, one fact or suggestion each.
		for _, text := range strings.Split(line.Text, "\n") {
			if text = strings.TrimSpace(strings.TrimPrefix(text, commandMark)); text != "" {
				lines = append(lines, doctorLine{Level: line.Level, Message: text})
			}
		}
	}
	files := outcome.Steps.Files
	if files == nil {
		files = []FileRecord{}
	}
	status := 0
	if !outcome.Healthy {
		status = 1
	}
	return command.ResultStatus(struct {
		Healthy bool         `json:"healthy"`
		Lines   []doctorLine `json:"lines"`
		Files   []FileRecord `json:"files"`
	}{outcome.Healthy, lines, files}, status)
}

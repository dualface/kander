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
	"github.com/dualface/kander/v2/internal/remote"
)

func prepareLanguage() {
	config.BindEffectiveLanguage()
}

const configBoardTimeout = 3 * time.Second

const configClientID = "config-readonly"

func serverProjectDetails(cfg *config.Config) config.ServerProject {
	if cfg == nil || config.EffectiveProjectID(cfg) == "" {
		return config.ServerProject{Binding: remote.ReadableBinding("")}
	}
	info, err := lookupProject(config.ServerURL(cfg), cfg.Project.ID, cfg.Project.Name)
	if err != nil {
		return config.ServerProject{}
	}
	return config.ServerProject{ID: info.ID, Name: info.Name, BoardPath: info.BoardPath, Binding: remote.ReadableBinding(info.Remote)}
}

func lookupProject(serverURL, id, name string) (api.Project, error) {
	c, err := client.New(serverURL, configClientID)
	if err != nil {
		return api.Project{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), configBoardTimeout)
	defer cancel()
	if id != "" {
		return c.Project(id).Info(ctx)
	}
	return c.ProjectByName(ctx, name)
}

func printConfig(cfg *config.Config, language string) error {
	lines, err := config.FormatConfigLinesFor(cfg, serverProjectDetails(cfg), language)
	if err != nil {
		return err
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}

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

func NewConfigCommand() *cobra.Command {
	return &cobra.Command{
		Use:  "config",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error { return command.Exit(runConfig()) },
	}
}

func Doctor() int {
	return doctor(false)
}

func DoctorReport(tools TerminalTools, show func(ReportLine)) bool {
	run := directDoctorRun(tools, pathKanderBinaries(), false)
	run.QuietProgress = true
	return runDoctor(run, reportStyle{Symbols: true}, show).Healthy
}

func doctor(expand bool) int {
	prepareLanguage()
	if command.JSON() {
		return doctorJSON(expand)
	}

	run := directDoctorRun(CheckTerminalTools(), pathKanderBinaries(), stdinStderrTTY())
	run.ExpandKept = expand
	outcome := runDoctor(run, terminalStyle(), printReportLine)
	if outcome.Healthy {
		return 0
	}
	return 1
}

func runConfig() int {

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

type configResult struct {
	*config.Config

	Agents        map[string]any      `json:"agents,omitempty"`
	ProjectPolicy config.PolicyStatus `json:"project_policy"`
}

type claudeDisplay struct {
	config.AgentHostSettings
	ExecutorCodeMode bool `json:"executor_code_mode"`
}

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

func notifyPolicy(cfg *config.Config) {
	for _, notice := range cfg.Policy.Notices {
		command.Notify(notice.Code, notice.Message)
	}
}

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

type doctorLine struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

func doctorJSON(expand bool) int {
	tools := CheckTerminalTools()
	binaries := pathKanderBinaries()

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

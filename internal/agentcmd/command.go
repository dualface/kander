// Package agentcmd implements the kander agent command group (list, show, check,
// migrate) without depending on internal/launch or internal/review.
package agentcmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

// NewCommand builds kander agent, whose list, show, check, and migrate
// subcommands never require or create a board.
func NewCommand() *cobra.Command { return newCommand(os.Stdout, os.Stderr) }

func newCommand(out, diagnostics io.Writer) *cobra.Command {
	listCmd := &cobra.Command{
		Use:  "list",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error {
			if command.JSON() {
				return command.Exit(listJSON())
			}
			return command.Exit(listText(out))
		},
	}

	var showBuiltin bool
	showCmd := &cobra.Command{
		Use:  "show <name>",
		Args: command.Args(1, 1),
		RunE: func(_ *cobra.Command, args []string) error {
			return runShow(args[0], showBuiltin, out, diagnostics)
		},
	}
	showCmd.Flags().BoolVar(&showBuiltin, "builtin", false, "")

	var probeDiscovery bool
	checkCmd := &cobra.Command{
		Use:  "check <name>",
		Args: command.Args(1, 1),
		RunE: func(_ *cobra.Command, args []string) error {
			return runCheck(args[0], probeDiscovery, out, diagnostics)
		},
	}
	checkCmd.Flags().BoolVar(&probeDiscovery, "probe-discovery", false, "")

	var (
		migrateDryRun      bool
		migrateYes         bool
		migrateCleanConfig bool
	)
	migrateCmd := &cobra.Command{
		Use:  "migrate [<name>]",
		Args: command.Args(0, 1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := ""
			hasName := len(args) == 1
			if hasName {
				name = args[0]
			}
			return runMigrate(migrateOptions{
				name:        name,
				hasName:     hasName,
				dryRun:      migrateDryRun,
				yes:         migrateYes,
				cleanConfig: migrateCleanConfig,
			}, out, diagnostics)
		},
	}
	migrateCmd.Flags().BoolVar(&migrateDryRun, "dry-run", false, "")
	migrateCmd.Flags().BoolVar(&migrateYes, "yes", false, "")
	migrateCmd.Flags().BoolVar(&migrateCleanConfig, "clean-config", false, "")

	return command.Group("agent", listCmd, showCmd, checkCmd, migrateCmd)
}

func fail(diagnostics io.Writer, err error) error {
	if command.JSON() {
		return command.Exit(command.Fail(err))
	}
	fmt.Fprintln(diagnostics, err)
	return command.Exit(1)
}

type agentCapabilities struct {
	Execution     bool   `json:"execution"`
	Review        bool   `json:"review"`
	SessionMode   string `json:"session_mode"`
	ProgramStatus bool   `json:"program_status"`
	RulesProject  string `json:"rules_project,omitempty"`
}

type definitionEntry struct {
	Status       string             `json:"status"`
	Source       string             `json:"source"`
	Name         string             `json:"name"`
	DisplayName  string             `json:"display_name,omitempty"`
	Path         string             `json:"path,omitempty"`
	Capabilities *agentCapabilities `json:"capabilities,omitempty"`
	Detail       string             `json:"detail"`
	Active       bool               `json:"active"`
	Invalid      bool               `json:"invalid"`
}

func buildDefinitionEntries() ([]definitionEntry, int) {
	reports := config.AgentDefinitionInventory()
	entries := make([]definitionEntry, 0, len(reports))
	code := 0
	for _, report := range reports {
		entry := definitionEntry{
			Source:      report.Source,
			Name:        report.Name,
			DisplayName: report.DisplayName,
			Path:        report.Path,
			Active:      report.Active,
			Invalid:     report.Err != nil,
		}
		switch {
		case report.Err != nil:
			entry.Status = "fail"
			entry.Detail = config.Text("agent.definition_invalid", report.Err.Error())
			code = 1
		case !report.Active:
			entry.Status = "skip"
			entry.Detail = config.Text("agent.definition_overridden", report.Path, report.Name)
			if def, ok := definitionForReport(report); ok {
				caps := extractCapabilities(def)
				entry.Capabilities = &caps
			}
		default:
			entry.Status = "pass"
			if def, ok := definitionForReport(report); ok {
				caps := extractCapabilities(def)
				entry.Capabilities = &caps
				summary := capabilitySummary(caps)
				if report.Source == config.AgentSourceGlobal && config.IsBuiltinAgent(report.Name) {
					entry.Detail = config.Text("agent.definition_loaded_override", report.Path, summary, report.Name)
				} else {
					entry.Detail = config.Text("agent.definition_loaded", report.Path, summary)
				}
			} else {
				entry.Detail = config.Text("agent.definition_loaded", report.Path, report.Name)
			}
		}
		entries = append(entries, entry)
	}
	return entries, code
}

func definitionForReport(report config.AgentDefinitionReport) (config.AgentDefinition, bool) {
	if report.Source == config.AgentSourceEmbedded {
		def, _, ok := config.LookupBuiltinAgent(report.Name)
		return def, ok
	}
	if report.Active {
		def, _, _, ok := config.LookupAgentEntry(report.Name)
		return def, ok
	}
	return config.AgentDefinition{}, false
}

func extractCapabilities(def config.AgentDefinition) agentCapabilities {
	caps := agentCapabilities{
		Execution:     len(def.Args.Start) > 0,
		Review:        def.Args.Review != nil && def.Review != nil,
		SessionMode:   def.Session.Mode,
		ProgramStatus: def.ProgramStatus != nil && def.ProgramStatus.Reports,
	}
	if def.Rules != nil {
		caps.RulesProject = def.Rules.Project
	}
	return caps
}

func capabilitySummary(caps agentCapabilities) string {
	parts := make([]string, 0, 4)
	if caps.Execution {
		parts = append(parts, "exec")
	}
	if caps.Review {
		parts = append(parts, "review")
	}
	if caps.SessionMode != "" {
		parts = append(parts, "session="+caps.SessionMode)
	}
	if caps.ProgramStatus {
		parts = append(parts, "status")
	}
	return strings.Join(parts, ", ")
}

func listText(out io.Writer) int {
	entries, code := buildDefinitionEntries()
	for _, entry := range entries {
		if _, err := fmt.Fprintln(out, config.Text("agent.list_entry", entry.Status, entry.Source, entry.Name, entry.Detail)); err != nil {
			return 1
		}
	}
	return code
}

func listJSON() int {
	entries, code := buildDefinitionEntries()
	return command.ResultStatus(struct {
		Definitions []definitionEntry `json:"definitions"`
	}{entries}, code)
}

func invalidGlobalForName(name string) (config.AgentDefinitionReport, bool) {
	for _, report := range config.AgentDefinitionInventory() {
		if report.Err != nil && report.Source != config.AgentSourceEmbedded && report.Name == name {
			return report, true
		}
	}
	return config.AgentDefinitionReport{}, false
}

type showResult struct {
	Source             string                 `json:"source"`
	Path               string                 `json:"path"`
	ResolvedExecutable string                 `json:"resolved_executable"`
	Definition         config.AgentDefinition `json:"definition"`
}

func runShow(name string, builtin bool, out, diagnostics io.Writer) error {
	var (
		def     config.AgentDefinition
		source  string
		defPath string
		ok      bool
	)
	if builtin {
		def, defPath, ok = config.LookupBuiltinAgent(name)
		if !ok {
			return fail(diagnostics, fmt.Errorf("%s", config.Text("agent.unknown_builtin", name)))
		}
		source = config.AgentSourceEmbedded
	} else {
		if bad, found := invalidGlobalForName(name); found {
			return fail(diagnostics, fmt.Errorf("%s", config.Text("agent.override_invalid", name, bad.Path, bad.Err.Error())))
		}
		def, source, defPath, ok = config.LookupAgentEntry(name)
		if !ok {
			return fail(diagnostics, fmt.Errorf("%s", config.Text("agent.unknown", name)))
		}
	}

	if command.JSON() {
		resolvedExec := ""
		if prog, err := config.ResolveAgentProgram(def); err == nil && prog != nil {
			resolvedExec = prog.Path
		}
		return command.Exit(command.Result(showResult{
			Source:             source,
			Path:               defPath,
			ResolvedExecutable: resolvedExec,
			Definition:         def,
		}))
	}

	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(def); err != nil {
		return fail(diagnostics, err)
	}
	return nil
}

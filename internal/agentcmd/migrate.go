package agentcmd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

type migrateOptions struct {
	name        string
	hasName     bool
	dryRun      bool
	yes         bool
	cleanConfig bool
}

var (
	migrateTerminal = func() bool {
		return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
	}
	migratePromptIn  io.Reader = os.Stdin
	migratePromptOut io.Writer = os.Stderr
)

type migrateSummary struct {
	Total     int `json:"total"`
	Migrate   int `json:"migrate"`
	CleanOnly int `json:"clean_only"`
	Conflict  int `json:"conflict"`
	Error     int `json:"error"`
	Written   int `json:"written"`
	Cleaned   int `json:"cleaned"`
}

type migrateJSONResult struct {
	DryRun             bool                              `json:"dry_run"`
	CleanConfig        bool                              `json:"clean_config"`
	ConfigPath         string                            `json:"config_path"`
	TargetDir          string                            `json:"target_dir"`
	BackupPath         string                            `json:"backup_path,omitempty"`
	ConfigCleaned      bool                              `json:"config_cleaned,omitzero"`
	SkippedCleanAgents []string                          `json:"skipped_clean_agents,omitempty"`
	Items              []config.LegacyAgentMigrationItem `json:"items"`
	Summary            migrateSummary                    `json:"summary"`
}

func summarizeMigrateItems(items []config.LegacyAgentMigrationItem) migrateSummary {
	summary := migrateSummary{Total: len(items)}
	for _, item := range items {
		switch item.Status {
		case config.AgentMigrationStatusMigrate:
			summary.Migrate++
		case config.AgentMigrationStatusCleanOnly:
			summary.CleanOnly++
		case config.AgentMigrationStatusConflict:
			summary.Conflict++
		case config.AgentMigrationStatusError:
			summary.Error++
		}
		if item.Written {
			summary.Written++
		}
		if item.Cleaned {
			summary.Cleaned++
		}
	}
	return summary
}

func runMigrate(opts migrateOptions, out, diagnostics io.Writer) error {
	// Enforce the non-interactive / JSON confirmation gate at entry so behavior
	// stays predictable even when no legacy entries exist.
	if !opts.yes && !opts.dryRun {
		if command.JSON() {
			return command.Exit(command.FailStatus(2, command.Interactive(config.Text("agent.migrate_requires_yes"))))
		}
		if !migrateTerminal() {
			fmt.Fprintln(diagnostics, config.Text("agent.migrate_requires_yes"))
			return command.Exit(2)
		}
	}

	plan, err := config.PlanLegacyAgentMigration(opts.name, opts.hasName, opts.cleanConfig)
	if err != nil {
		return fail(diagnostics, err)
	}

	if len(plan.Items) == 0 {
		if opts.hasName {
			return fail(diagnostics, fmt.Errorf("%s", config.Text("agent.migrate_name_not_found", opts.name)))
		}
		if command.JSON() {
			return command.Exit(command.Result(migrateJSONResult{
				DryRun:      opts.dryRun,
				CleanConfig: opts.cleanConfig,
				ConfigPath:  plan.ConfigPath,
				TargetDir:   plan.TargetDir,
				Items:       []config.LegacyAgentMigrationItem{},
				Summary:     migrateSummary{},
			}))
		}
		fmt.Fprintln(out, config.Text("agent.migrate_none"))
		return nil
	}

	if opts.dryRun {
		code := 0
		if plan.HasFailures() {
			code = 1
		}
		if command.JSON() {
			return command.Exit(command.ResultStatus(migrateJSONResult{
				DryRun:      true,
				CleanConfig: opts.cleanConfig,
				ConfigPath:  plan.ConfigPath,
				TargetDir:   plan.TargetDir,
				Items:       plan.Items,
				Summary:     summarizeMigrateItems(plan.Items),
			}, code))
		}
		printMigratePlanText(out, plan, opts.cleanConfig, true)
		return command.Exit(code)
	}

	if !command.JSON() {
		printMigratePlanText(out, plan, opts.cleanConfig, false)
	}

	if !plan.HasActionable(opts.cleanConfig) {
		code := 0
		if plan.HasFailures() {
			code = 1
		}
		if command.JSON() {
			return command.Exit(command.ResultStatus(migrateJSONResult{
				DryRun:      false,
				CleanConfig: opts.cleanConfig,
				ConfigPath:  plan.ConfigPath,
				TargetDir:   plan.TargetDir,
				Items:       plan.Items,
				Summary:     summarizeMigrateItems(plan.Items),
			}, code))
		}
		if code == 0 && !opts.cleanConfig {
			fmt.Fprintln(out, config.Text("agent.migrate_clean_only_hint"))
		}
		return command.Exit(code)
	}

	if !opts.yes {
		confirmed, err := askMigrateConfirm()
		if err != nil {
			return fail(diagnostics, err)
		}
		if !confirmed {
			fmt.Fprintln(diagnostics, config.Text("agent.migrate_cancelled"))
			return command.Exit(1)
		}
	}

	res, err := config.ApplyLegacyAgentMigration(plan, opts.cleanConfig)
	if err != nil {
		return fail(diagnostics, err)
	}

	code := 0
	if res.HasFailures() {
		code = 1
	}
	if command.JSON() {
		return command.Exit(command.ResultStatus(migrateJSONResult{
			DryRun:             false,
			CleanConfig:        opts.cleanConfig,
			ConfigPath:         res.ConfigPath,
			TargetDir:          res.TargetDir,
			BackupPath:         res.BackupPath,
			ConfigCleaned:      res.ConfigCleaned,
			SkippedCleanAgents: res.SkippedCleanAgents,
			Items:              res.Items,
			Summary:            summarizeMigrateItems(res.Items),
		}, code))
	}
	printMigrateResultText(out, res, opts.cleanConfig)
	return command.Exit(code)
}

func askMigrateConfirm() (bool, error) {
	if _, err := fmt.Fprint(migratePromptOut, config.Text("agent.migrate_confirm_prompt")+" "); err != nil {
		return false, err
	}
	reader := bufio.NewReader(migratePromptIn)
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

func printMigratePlanText(out io.Writer, plan config.LegacyAgentMigrationPlan, cleanConfig, dryRun bool) {
	if dryRun {
		fmt.Fprintln(out, config.Text("agent.migrate_dry_run_heading", plan.ConfigPath, plan.TargetDir))
	} else {
		fmt.Fprintln(out, config.Text("agent.migrate_plan_heading", plan.ConfigPath, plan.TargetDir))
	}
	for _, item := range plan.Items {
		printMigrateItemText(out, item, cleanConfig, false)
	}
}

func printMigrateResultText(out io.Writer, res config.LegacyAgentMigrationResult, cleanConfig bool) {
	summary := summarizeMigrateItems(res.Items)
	fmt.Fprintln(out, config.Text("agent.migrate_result_summary", summary.Written, summary.CleanOnly, summary.Conflict, summary.Error))
	for _, item := range res.Items {
		printMigrateItemText(out, item, cleanConfig, true)
	}
	if res.ConfigCleaned {
		fmt.Fprintln(out, config.Text("agent.migrate_config_cleaned", res.ConfigPath, res.BackupPath))
	} else if !cleanConfig && (summary.Written > 0 || summary.CleanOnly > 0) {
		fmt.Fprintln(out, config.Text("agent.migrate_keep_config_hint"))
	}
}

func printMigrateItemText(out io.Writer, item config.LegacyAgentMigrationItem, cleanConfig, applied bool) {
	detail := item.Reason
	switch {
	case applied && item.Written:
		detail = config.Text("agent.migrate_written", item.TargetPath)
	case !applied && item.Status == config.AgentMigrationStatusMigrate:
		if item.BaseBuiltin != "" {
			detail = config.Text("agent.migrate_plan_target_base", item.TargetPath, item.BaseBuiltin)
		} else {
			detail = config.Text("agent.migrate_plan_target", item.TargetPath)
		}
	}
	fmt.Fprintln(out, config.Text("agent.migrate_item_line", item.Status, item.Name, detail))
	if !applied {
		var meta []string
		if item.TargetPath != "" && item.Status != config.AgentMigrationStatusMigrate {
			meta = append(meta, config.Text("agent.migrate_meta_target", item.TargetPath))
		}
		if item.BaseBuiltin != "" {
			meta = append(meta, config.Text("agent.migrate_meta_base", item.BaseBuiltin))
		}
		if item.Valid {
			meta = append(meta, config.Text("agent.migrate_meta_valid_pass"))
		} else {
			meta = append(meta, config.Text("agent.migrate_meta_valid_fail"))
		}
		fmt.Fprintln(out, "  "+strings.Join(meta, "; "))
	}
	if item.Warning != "" {
		fmt.Fprintln(out, "  "+item.Warning)
	}
	if cleanConfig {
		if applied && item.Cleaned {
			fmt.Fprintln(out, "  "+config.Text("agent.migrate_cleaned_keys", strings.Join(item.LegacyKeys, ", ")))
		} else if applied && item.CleanSkippedReason != "" {
			fmt.Fprintln(out, "  "+item.CleanSkippedReason)
		} else if !applied && len(item.CleanKeys) > 0 {
			fmt.Fprintln(out, "  "+config.Text("agent.migrate_will_clean_keys", strings.Join(item.CleanKeys, ", ")))
		}
	}
}

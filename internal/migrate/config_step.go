package migrate

import (
	"fmt"
	"io"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
)

func runConfigStep(ui install.WizardUI, preSummary *config.V1ConfigSummary, repaired bool, backupPath string, out io.Writer) error {
	var summary config.V1ConfigSummary
	if preSummary != nil {
		summary = *preSummary
	} else if inspected, err := config.InspectV1ConfigMigration(); err == nil {
		summary = inspected
	}
	if err := ui.Note(config.Text("migrate.step_config_title"), formatConfigSummary(summary, repaired, backupPath)); err != nil {
		return err
	}
	plan, err := config.PlanLegacyAgentMigration("", false, true)
	if err != nil || len(plan.Items) == 0 {
		return nil
	}
	var lines []string
	for _, item := range plan.Items {
		lines = append(lines, config.Text("migrate.agents_item_line", item.Name, item.Status))
	}
	choice, err := ui.Select(
		config.Text("migrate.agents_found_title"),
		config.Text("migrate.agents_found_body", strings.Join(lines, "\n")),
		[]install.WizardOption{
			{Label: config.Text("migrate.agents_choice_clean"), Value: "clean"},
			{Label: config.Text("migrate.agents_choice_keep"), Value: "keep"},
			{Label: config.Text("migrate.agents_choice_skip"), Value: "skip"},
		},
		"clean",
	)
	if err != nil {
		return err
	}
	if choice == "skip" {
		return nil
	}
	cleanConfig := choice == "clean"
	if !cleanConfig {
		plan, err = config.PlanLegacyAgentMigration("", false, false)
		if err != nil {
			fmt.Fprintln(out, config.Text("migrate.agents_migrate_failed", err.Error()))
			return nil
		}
	}
	result, err := config.ApplyLegacyAgentMigration(plan, cleanConfig)
	if err != nil {
		fmt.Fprintln(out, config.Text("migrate.agents_migrate_failed", err.Error()))
		return nil
	}
	switch {
	case result.HasFailures():
		fmt.Fprintln(out, config.Text("migrate.agents_migrated_partial"))
	case result.BackupPath != "":
		fmt.Fprintln(out, config.Text("migrate.agents_migrated_ok", result.TargetDir, result.BackupPath))
	default:
		fmt.Fprintln(out, config.Text("migrate.agents_migrated_files_only", result.TargetDir))
	}
	return nil
}

func formatConfigSummary(summary config.V1ConfigSummary, repaired bool, backupPath string) string {
	var parts []string
	if !summary.Exists {
		parts = append(parts, config.Text("migrate.config_no_file"))
	} else {
		parts = append(parts, config.Text("migrate.config_summary_header", summary.Path))
		if len(summary.PreservedKeys) > 0 {
			parts = append(parts, "  - "+config.Text("migrate.config_preserved", strings.Join(summary.PreservedKeys, ", ")))
		}
		if len(summary.LegacyExecutionTiers) > 0 {
			key := "migrate.config_tiers_pending"
			if repaired {
				key = "migrate.config_tiers_folded"
			}
			parts = append(parts, "  - "+config.Text(key, strings.Join(summary.LegacyExecutionTiers, ", ")))
		}
		if len(summary.RetiredKeys) > 0 {
			key := "migrate.config_retired_pending"
			if repaired {
				key = "migrate.config_retired_dropped"
			}
			parts = append(parts, "  - "+config.Text(key, strings.Join(summary.RetiredKeys, ", ")))
		}
		switch {
		case backupPath != "":
			parts = append(parts, "  - "+config.Text("migrate.config_backup_created", backupPath))
		case repaired:
			parts = append(parts, "  - "+config.Text("migrate.config_backup_not_needed"))
		case len(summary.LegacyExecutionTiers) > 0 || len(summary.RetiredKeys) > 0:
			parts = append(parts, "  - "+config.Text("migrate.config_not_modified"))
		}
	}
	parts = append(parts, "", config.Text("migrate.config_policy_note"))
	return strings.Join(parts, "\n")
}

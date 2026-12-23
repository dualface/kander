package config

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/i18n"
)

const LegacyGroupConversionGuideRelPath = "snippets/legacy-group-conversion.md"

func LegacyGroupConversionGuidePath() string {
	if paths, err := CurrentInstallPaths(); err == nil && paths.RulesDir != "" {
		return filepath.Join(paths.RulesDir, filepath.FromSlash(LegacyGroupConversionGuideRelPath))
	}
	return LegacyGroupConversionGuideRelPath
}

func formatLegacyGroupIDs(groupIDs []string) string {
	cleaned := make([]string, 0, len(groupIDs))
	for _, g := range groupIDs {
		if trimmed := strings.TrimSpace(g); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	slices.Sort(cleaned)
	cleaned = slices.Compact(cleaned)
	if len(cleaned) == 0 {
		return "(legacy-task-group)"
	}
	return strings.Join(cleaned, ", ")
}

func legacyGroupText(lang, key string, args ...any) string {
	if strings.TrimSpace(lang) != "" {
		return i18n.Text(lang, key, args...)
	}
	return Text(key, args...)
}

func LegacyGroupConversionPrompt(lang, projectName string, groupIDs []string) string {
	project := strings.TrimSpace(projectName)
	if project == "" {
		project = "(current project)"
	}
	return legacyGroupText(lang, "legacy_group.convert_prompt", project, formatLegacyGroupIDs(groupIDs), LegacyGroupConversionGuidePath())
}

func LegacyGroupImportNotice(lang, projectName string, groupIDs []string) string {
	return legacyGroupText(lang, "legacy_group.import_notice", LegacyGroupConversionPrompt(lang, projectName, groupIDs))
}

func LegacyGroupPrereqUnfinishedError(lang, taskID, projectName, groupID string, unfinishedMembers []string) string {
	members := slices.Clone(unfinishedMembers)
	slices.Sort(members)
	members = slices.Compact(members)
	return legacyGroupText(
		lang,
		"legacy_group.prereq_unfinished",
		taskID,
		groupID,
		strings.Join(members, ", "),
		LegacyGroupConversionPrompt(lang, projectName, []string{groupID}),
	)
}

package menu

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/version"
)

// goldenDoctorView is the fixed input of the doctor report golden file: every kind of check line
// in every section, in the order the checks produce them, and every kind of file record.
func goldenDoctorView(t *testing.T) reportInput {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	rules := paths.RulesDir
	return reportInput{
		doctorView: doctorView{Source: SetupInstall, HostName: "lab", Language: "en"},
		Files: []FileRecord{
			{Op: FileUpdate, Path: filepath.Join(rules, "KANDER-LOADING-RULES.md"), group: fileGroupRules},
			{Op: FileCreate, Path: filepath.Join(rules, "KANDER-LOADING-RULES.md.backup-20261129-001530"), Note: "backup", group: fileGroupRules},
			{Op: FileKeep, Path: filepath.Join(rules, "KANDER-AGENTS.md"), group: fileGroupRules},
			{Op: FileKeep, Path: filepath.Join(rules, "snippets", "README.md"), group: fileGroupRules},
			{Op: FileDelete, Path: filepath.Join(home, ".codex", "AGENTS.md"), group: fileGroupLegacy},
			{Op: FileUpdate, Path: filepath.Join(home, ".config", "kander", "config.json"), group: fileGroupConfig},
			{Op: FileUpdate, Path: filepath.Join(home, ".local", "share", "kander", "client", "host.json"), Note: "version", group: fileGroupState},
		},
		Lines: []ReportLine{
			{Level: LevelInfo, Text: "file step note", Section: sectionFiles},
			{Level: LevelOK, Text: "worker    2.0.0  pid 42", Section: sectionServices},
			{Level: LevelWarning, Text: "server restart failed\nsystemctl said no", Section: sectionServices},
			{Level: LevelOK, Text: "registered lab", Section: sectionHost},
			{Level: LevelAction, Text: "Commit the rules files\n" + commandRow("git add AGENTS.md"), Section: sectionHost},
			{Level: LevelInfo, Text: "herdr install hint", Section: ""},
			{Level: LevelOK, Text: "global install", Section: sectionEnvironment},
			{Level: LevelWarning, Text: "tmux is not in PATH\nInstall tmux.", Section: sectionEnvironment},
			{Level: LevelError, Text: "the scan failed", Section: sectionEnvironment},
			{Level: LevelNote, Text: "Agent  Version\nsecond row", Section: sectionAgents},
			{Level: LevelOK, Text: "Claude  2.1.326\n(execute, review)", Section: sectionAgents},
			{Level: LevelError, Text: "rules write failed", Section: sectionFiles},
		},
		Init:         true,
		InitProjects: []string{filepath.Join(home, "works", "demo")},
	}
}

// goldenText is the report as text with the running version replaced, so the golden file does
// not depend on the build.
func goldenText(lines []ReportLine) string {
	var out []string
	for _, line := range lines {
		out = append(out, line.Level+"|"+strings.ReplaceAll(line.Text, version.String(), "<version>"))
	}
	return strings.Join(out, "\n") + "\n"
}

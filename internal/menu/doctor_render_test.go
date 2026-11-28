package menu

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install/installtest"
)

// fixedDoctorView is a report input with a line in every section and every kind of file record.
func fixedDoctorView(t *testing.T) doctorView {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	rules := paths.RulesDir
	return doctorView{
		Source:   SetupDoctor,
		Language: "en",
		Files: []FileRecord{
			{Op: FileUpdate, Path: filepath.Join(rules, "KANDER-LOADING-RULES.md"), group: fileGroupRules},
			{Op: FileCreate, Path: filepath.Join(rules, "KANDER-LOADING-RULES.md.backup-20261129-001530"), Note: "backup", group: fileGroupRules},
			{Op: FileKeep, Path: filepath.Join(rules, "KANDER-AGENTS.md"), group: fileGroupRules},
			{Op: FileKeep, Path: filepath.Join(rules, "KANDER-BASE-RULES.md"), group: fileGroupRules},
			{Op: FileKeep, Path: filepath.Join(rules, "snippets", "README.md"), group: fileGroupRules},
			{Op: FileDelete, Path: filepath.Join(home, ".codex", "AGENTS.md"), group: fileGroupLegacy},
		},
		Lines: []ReportLine{
			{Level: LevelOK, Text: "worker    running", Section: sectionServices},
			{Level: LevelInfo, Text: "project policy unset", Section: sectionHost},
			{Level: LevelWarning, Text: "tmux is not in PATH\nInstall tmux.", Section: sectionEnvironment},
			{Level: LevelError, Text: "the scan failed", Section: sectionEnvironment},
			{Level: LevelOK, Text: "Claude    2.1.326", Section: sectionAgents},
		},
	}
}

func renderedText(lines []ReportLine) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, line.Text)
	}
	return out
}

func indexOfPrefix(lines []string, prefix string) int {
	return slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, prefix) })
}

func TestDoctorReportSectionsComeInOrder(t *testing.T) {
	lines := renderedText(renderDoctor(fixedDoctorView(t), reportStyle{}))
	last := -1
	for _, key := range []string{"setup.section_files", "setup.section_services", "setup.section_host", "setup.section_environment", "setup.section_agents", "setup.section_result"} {
		at := indexOfPrefix(lines, config.Text(key))
		if at <= last {
			t.Fatalf("%s at %d after %d:\n%s", key, at, last, strings.Join(lines, "\n"))
		}
		last = at
	}
}

var fileLinePattern = regexp.MustCompile(`^    [+\-~=] \S`)

func TestDoctorReportListsOneFilePerLineWithAnOperationPrefix(t *testing.T) {
	lines := renderedText(renderDoctor(fixedDoctorView(t), reportStyle{}))
	start := indexOfPrefix(lines, config.Text("setup.section_files"))
	end := indexOfPrefix(lines, config.Text("setup.section_services"))
	count := 0
	for _, line := range lines[start+1 : end] {
		if strings.HasPrefix(line, "    ") {
			count++
			if !fileLinePattern.MatchString(line) {
				t.Fatalf("file line %q", line)
			}
		}
	}
	// update, backup, delete, and the two folded directories of unchanged files.
	if count != 5 {
		t.Fatalf("%d file lines:\n%s", count, strings.Join(lines[start:end], "\n"))
	}
}

func TestDoctorReportFoldsUnchangedFilesByDirectory(t *testing.T) {
	view := fixedDoctorView(t)
	lines := strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n")
	if !strings.Contains(lines, config.Text("setup.files_kept_count", 2)) || !strings.Contains(lines, config.Text("setup.files_kept_count", 1)) {
		t.Fatalf("no folded lines:\n%s", lines)
	}
	if strings.Contains(lines, "= KANDER-AGENTS.md") {
		t.Fatalf("an unchanged file was listed:\n%s", lines)
	}
	view.ExpandKept = true
	expanded := strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n")
	for _, name := range []string{"= KANDER-AGENTS.md", "= KANDER-BASE-RULES.md", "= snippets/README.md"} {
		if !strings.Contains(expanded, name) {
			t.Fatalf("--files misses %q:\n%s", name, expanded)
		}
	}
}

// Without color (NO_COLOR or not a terminal) the status prefixes are bracketed ASCII.
func TestDoctorReportPlainPrefixes(t *testing.T) {
	view := fixedDoctorView(t)
	t.Setenv("NO_COLOR", "1")
	text := strings.Join(renderedText(renderDoctor(view, terminalStyle())), "\n")
	for _, prefix := range []string{"[OK] worker", "[!]  tmux", "[x]  the scan", "[-]  project policy"} {
		if !strings.Contains(text, prefix) {
			t.Fatalf("missing %q:\n%s", prefix, text)
		}
	}
	for _, symbol := range []string{"✓", "✗"} {
		if strings.Contains(text, symbol) {
			t.Fatalf("plain report holds %q:\n%s", symbol, text)
		}
	}
}

func TestDoctorReportInitExample(t *testing.T) {
	view := fixedDoctorView(t)
	text := strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n")
	if strings.Contains(text, "kander init") {
		t.Fatalf("a direct doctor without missing references suggests kander init:\n%s", text)
	}
	view.Source, view.Init = SetupInstall, true
	text = strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n")
	result := text[strings.Index(text, config.Text("setup.section_result")):]
	if !strings.Contains(result, "&& kander init") {
		t.Fatalf("the install result misses the kander init example:\n%s", text)
	}
	if !strings.Contains(text, config.Text("setup.header_from_install")) {
		t.Fatalf("the install header is missing:\n%s", text)
	}
}

// The full message of a warning goes to the result, numbered; its section keeps the first line.
func TestDoctorReportNumbersTheProblemsInTheResult(t *testing.T) {
	lines := renderedText(renderDoctor(fixedDoctorView(t), reportStyle{}))
	result := indexOfPrefix(lines, config.Text("setup.section_result"))
	tail := strings.Join(lines[result:], "\n")
	if !strings.Contains(lines[result], config.Text("setup.result_counts", 2, 0)) {
		t.Fatalf("result head %q", lines[result])
	}
	if !strings.Contains(tail, "1. [!]  tmux is not in PATH") || !strings.Contains(tail, "Install tmux.") || !strings.Contains(tail, "2. [x]  the scan failed") {
		t.Fatalf("result:\n%s", tail)
	}
	if section := strings.Join(lines[:result], "\n"); strings.Contains(section, "Install tmux.") {
		t.Fatalf("the section repeats the whole message:\n%s", section)
	}
}

// doctor --json keeps healthy and lines and adds files, each with op, path, and note.
func TestDoctorJSONFilesCarryOpPathAndNote(t *testing.T) {
	data, err := json.Marshal(FileRecord{Op: FileCreate, Path: "/x", Note: "n", group: fileGroupRules})
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"note", "op", "path"}) {
		t.Fatalf("keys=%v", keys)
	}
}

// The terminal tool install suggestion is a numbered tip of the result, with its command on its
// own line, not a line of the environment section.
func TestDoctorReportCountsTheHerdrInstallSuggestion(t *testing.T) {
	view := fixedDoctorView(t)
	view.Lines = CaptureReport(func() {
		setSection(sectionEnvironment)
		defer setSection("")
		reportTerminalTools(TerminalTools{})
	})
	lines := renderedText(renderDoctor(view, reportStyle{}))
	result := indexOfPrefix(lines, config.Text("setup.section_result"))
	if !strings.Contains(lines[result], config.Text("setup.result_counts", 0, 1)) {
		t.Fatalf("result head %q", lines[result])
	}
	own := slices.ContainsFunc(lines[result:], func(line string) bool {
		return strings.TrimSpace(line) == HerdrInstallCommand() && strings.HasPrefix(line, "       ")
	})
	if !own {
		t.Fatalf("the command is not on its own line:\n%s", strings.Join(lines[result:], "\n"))
	}
	if strings.Contains(strings.Join(lines[:result], "\n"), HerdrInstallCommand()) {
		t.Fatalf("the environment section holds the command:\n%s", strings.Join(lines, "\n"))
	}
}

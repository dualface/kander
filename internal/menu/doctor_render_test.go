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

// resultStart is the index of the line after the separator before the result.
func resultStart(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(lines[i], "──") {
			return i + 1
		}
	}
	return -1
}

func TestDoctorReportSectionsComeInOrder(t *testing.T) {
	lines := renderedText(renderDoctor(fixedDoctorView(t), reportStyle{}))
	last := -1
	for _, key := range []string{"setup.section_files", "setup.section_services", "setup.section_host", "setup.section_environment", "setup.section_agents"} {
		at := indexOfPrefix(lines, config.Text(key))
		if at <= last {
			t.Fatalf("%s at %d after %d:\n%s", key, at, last, strings.Join(lines, "\n"))
		}
		last = at
	}
	if result := resultStart(lines); result <= last {
		t.Fatalf("result at %d after %d:\n%s", result, last, strings.Join(lines, "\n"))
	}
}

// A file line is the operation word padded to one width, then the path, then the note in
// parentheses; no column is padded after the path.
var fileLinePattern = regexp.MustCompile(`^    (create  |delete  |update  |keep    )\S+( \(.+\))?$`)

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
	if strings.Contains(lines, "keep    KANDER-AGENTS.md") {
		t.Fatalf("an unchanged file was listed:\n%s", lines)
	}
	view.ExpandKept = true
	expanded := strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n")
	for _, name := range []string{"keep    KANDER-AGENTS.md", "keep    KANDER-BASE-RULES.md", "keep    snippets/README.md"} {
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
	result := text[strings.LastIndex(text, "──"):]
	if !strings.Contains(result, config.Text("setup.result_label_tip")+config.Text("setup.init_action")) || !strings.Contains(result, "\n  cd <") {
		t.Fatalf("the install result misses the kander init example:\n%s", text)
	}
	if !strings.Contains(text, config.Text("setup.header_from_install")) {
		t.Fatalf("the install header is missing:\n%s", text)
	}
}

// The full message of a warning goes to the result as a brew doctor paragraph: the note once,
// one paragraph per problem that starts with its label, a blank line between paragraphs, and the
// conclusion last. Its section keeps the first line.
func TestDoctorReportWritesTheProblemsAsParagraphs(t *testing.T) {
	lines := renderedText(renderDoctor(fixedDoctorView(t), reportStyle{}))
	result := resultStart(lines)
	tail := strings.Join(lines[result:], "\n")
	want := strings.Join([]string{
		config.Text("setup.result_preamble"),
		"",
		config.Text("setup.result_label_warning") + "tmux is not in PATH",
		"Install tmux.",
		"",
		config.Text("setup.result_label_error") + "the scan failed",
		"",
		config.Text("setup.result_summary", 2, 0, 1, 1, 1),
	}, "\n")
	if tail != want {
		t.Fatalf("result:\n%s\nwant:\n%s", tail, want)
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

// The terminal tool install suggestion is a tip paragraph of the result, with its command on its
// own indented line, not a line of the environment section.
func TestDoctorReportCountsTheHerdrInstallSuggestion(t *testing.T) {
	view := fixedDoctorView(t)
	view.Lines = CaptureReport(func() {
		setSection(sectionEnvironment)
		defer setSection("")
		reportTerminalTools(TerminalTools{})
	})
	lines := renderedText(renderDoctor(view, reportStyle{}))
	result := resultStart(lines)
	if last := lines[len(lines)-1]; last != config.Text("setup.result_summary", 0, 1, 1, 1, 1) {
		t.Fatalf("conclusion %q", last)
	}
	own := slices.Contains(lines[result:], "  "+HerdrInstallCommand())
	if !own {
		t.Fatalf("the command is not on its own line:\n%s", strings.Join(lines[result:], "\n"))
	}
	if strings.Contains(strings.Join(lines[:result], "\n"), HerdrInstallCommand()) {
		t.Fatalf("the environment section holds the command:\n%s", strings.Join(lines, "\n"))
	}
}

// Without any problem or tip the result is the conclusion alone.
func TestDoctorReportWithoutProblemsEndsReady(t *testing.T) {
	view := fixedDoctorView(t)
	view.Lines = []ReportLine{{Level: LevelOK, Text: "worker  running", Section: sectionServices}}
	lines := renderedText(renderDoctor(view, reportStyle{}))
	if tail := lines[resultStart(lines):]; !slices.Equal(tail, []string{config.Text("setup.result_ready", 1, 1, 1)}) {
		t.Fatalf("result=%q", tail)
	}
}

// An agent line is the name, the version, and the capabilities in parentheses, whatever the
// length of the version, and a missing agent is its name and "not installed".
func TestAgentLinesAreNotPaddedIntoColumns(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(nil))
	cfg, err := config.LoadScope(true)
	if err != nil {
		t.Fatal(err)
	}
	long := "devin 3000.15.14 (cfa79668e1a5)"
	lines := CaptureReport(func() {
		reportAgentTable(cfg, map[string]agentState{
			"codex": {Path: "/bin/codex", Version: long, Execution: true, Review: true},
		})
	})
	var codex, missing string
	for _, line := range lines {
		if strings.HasPrefix(line.Text, "Codex") {
			codex = line.Text
		}
		if strings.HasPrefix(line.Text, "Claude") {
			missing = line.Text
		}
	}
	execReview := config.Text("menu.execution") + config.Text("setup.list_separator") + config.Text("menu.review")
	if want := "Codex  " + long + config.Text("setup.note_paren", execReview); codex != want {
		t.Fatalf("codex line %q want %q", codex, want)
	}
	if want := "Claude  " + config.Text("setup.agents_not_installed"); missing != want {
		t.Fatalf("missing agent line %q want %q", missing, want)
	}
}

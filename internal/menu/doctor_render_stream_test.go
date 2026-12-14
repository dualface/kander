package menu

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

// fixedDoctorView is a report input with a line in every section and every kind of file record.
func fixedDoctorView(t *testing.T) reportInput {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	rules := paths.RulesDir
	return reportInput{
		doctorView: doctorView{Source: SetupDoctor, Language: "en"},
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

// The file changes follow the agents: they are complete only once every install step ran.
func TestDoctorReportSectionsComeInOrder(t *testing.T) {
	lines := renderedText(renderDoctor(fixedDoctorView(t), reportStyle{}))
	last := -1
	for _, key := range []string{"setup.section_services", "setup.section_host", "setup.section_environment", "setup.section_agents", "setup.section_files"} {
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
	end := resultStart(lines) - 1
	count := 0
	for _, line := range lines[start+1 : end] {
		if strings.HasPrefix(line, "    ") {
			count++
			testassert.True(t, fileLinePattern.MatchString(line), "file line %q", line)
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
	testassert.False(t, !strings.Contains(lines, config.Text("setup.files_kept_count", 2)) || !strings.Contains(lines, config.Text("setup.files_kept_count", 1)), "no folded lines:\n%s", lines)
	testassert.NotContains(t, lines, "keep    KANDER-AGENTS.md", "an unchanged file was listed:\n%s", lines)
	view.ExpandKept = true
	expanded := strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n")
	for _, name := range []string{"keep    KANDER-AGENTS.md", "keep    KANDER-BASE-RULES.md", "keep    snippets/README.md"} {
		testassert.Contains(t, expanded, name, "--files misses %q:\n%s", name, expanded)
	}
}

// Without color (NO_COLOR or not a terminal) the status prefixes are bracketed ASCII.
func TestDoctorReportPlainPrefixes(t *testing.T) {
	view := fixedDoctorView(t)
	t.Setenv("NO_COLOR", "1")
	text := strings.Join(renderedText(renderDoctor(view, terminalStyle())), "\n")
	for _, prefix := range []string{"[OK] worker", "[!]  tmux", "[x]  the scan", "[-]  project policy"} {
		testassert.Contains(t, text, prefix, "missing %q:\n%s", prefix, text)
	}
	for _, symbol := range []string{"✓", "✗"} {
		testassert.NotContains(t, text, symbol, "plain report holds %q:\n%s", symbol, text)
	}
}

func TestDoctorReportInitExample(t *testing.T) {
	view := fixedDoctorView(t)
	text := strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n")
	testassert.NotContains(t, text, "kander init", "a direct doctor without missing references suggests kander init:\n%s", text)
	view.Source, view.Init = SetupInstall, true
	text = strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n")
	result := text[strings.LastIndex(text, "──"):]
	testassert.False(t, !strings.Contains(result, config.Text("setup.result_label_tip")+config.Text("setup.init_action")) || !strings.Contains(result, "\n  cd <"), "the install result misses the kander init example:\n%s", text)
	testassert.Contains(t, text, config.Text("setup.header_from_install"), "the install header is missing:\n%s", text)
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
	testassert.Eq(t, tail, want, "result:\n%s\nwant:\n%s", tail, want)
	if section := strings.Join(lines[:result], "\n"); strings.Contains(section, "Install tmux.") {
		t.Fatalf("the section repeats the whole message:\n%s", section)
	}
}

// doctor --json keeps healthy and lines and adds files, each with op, path, and note.
func TestDoctorJSONFilesCarryOpPathAndNote(t *testing.T) {
	data, err := json.Marshal(FileRecord{Op: FileCreate, Path: "/x", Note: "n", group: fileGroupRules})
	testassert.NoErr(t, err)
	var object map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &object))
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	testassert.True(t, slices.Equal(keys, []string{"note", "op", "path"}), "keys=%v", keys)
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
	cfg := config.DefaultConfig()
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

// reportInput is a whole doctor report at once: the header facts, the file records, and every
// check line with its section.
type reportInput struct {
	doctorView
	Files []FileRecord
	Lines []ReportLine
	// Init adds the kander init example to the result.
	Init bool
	// InitProjects are the registered projects whose rules files lack the reference.
	InitProjects []string
}

// renderDoctor lays a whole report out through the doctor printer, entering the sections in
// report order with the lines of each, the way doctorChecks produces them.
func renderDoctor(in reportInput, style reportStyle) []ReportLine {
	var out []ReportLine
	printer := newDoctorPrinter(in.doctorView, style, func(line ReportLine) { out = append(out, line) })
	printer.header()
	for _, section := range append(slices.Clone(doctorSections), sectionFiles) {
		if section != sectionFiles {
			printer.enter(section)
		}
		for _, line := range in.Lines {
			if sectionOf(line) == section {
				printer.add(line)
			}
		}
	}
	printer.finish(in.Files, in.Init, in.InitProjects)
	return out
}

// collectDoctorReport runs the doctor of the TUI options panel and returns every line it showed.
func collectDoctorReport(tools TerminalTools) ([]ReportLine, bool) {
	var lines []ReportLine
	healthy := DoctorReport(tools, func(line ReportLine) { lines = append(lines, line) })
	return lines, healthy
}

// useEnglish selects English with --lang for one test. t.Setenv restores KANDER_LANG and
// KANDER_LANG_CLI afterwards: ApplyLanguageArgument(nil) clears only the override and the
// marker, and would leave KANDER_LANG set to en for the tests that run later.
func useEnglish(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLang, os.Getenv(config.EnvLang))
	t.Setenv(config.EnvLangCLI, os.Getenv(config.EnvLangCLI))
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
}

// moveFileChanges takes the golden report of the base commit, where the file changes came
// right after the header, and moves that block to just before the result separator: the only
// difference the streamed report may have.
func moveFileChanges(t *testing.T, base []string) []string {
	t.Helper()
	title := slices.Index(base, "note|File changes")
	testassert.False(t, title < 1 || base[title-1] != "info|", "no file changes block in the golden report")
	end := title + 1
	for end < len(base) && !(base[end] == "info|" && strings.HasPrefix(base[end+1], "note|")) {
		end++
	}
	block := slices.Clone(base[title-1 : end])
	rest := slices.Concat(base[:title-1], base[end:])
	separator := -1
	for i, line := range rest {
		if strings.HasPrefix(line, "info|──") {
			separator = i
		}
	}
	// The separator before the result has a blank line before it.
	return slices.Concat(rest[:separator-1], block, rest[separator-1:])
}

// The streamed report equals the one-shot report of the base commit, but for the file changes,
// which now come after the agents.
func TestDoctorReportMatchesTheBaseGoldenWithTheFilesLast(t *testing.T) {
	// Other tests of the package change the working directory; the golden file sits beside this
	// source file.
	_, source, _, _ := runtime.Caller(0)
	data, err := os.ReadFile(filepath.Join(filepath.Dir(source), "testdata", "doctor_report_base.golden"))
	testassert.NoErr(t, err)
	want := moveFileChanges(t, strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"))
	got := strings.Split(strings.TrimSuffix(goldenText(renderDoctor(goldenDoctorView(t), reportStyle{})), "\n"), "\n")
	// The report shows home paths with the platform separator (~\.agents\kander\ on Windows);
	// the golden file holds them with /, and no other line of it has a backslash.
	if filepath.Separator != '/' {
		for i, line := range got {
			got[i] = strings.ReplaceAll(line, string(filepath.Separator), "/")
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("report differs from the golden one:\ngot:\n%s\n\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// recordReport collects the lines a doctor printer shows.
type recordReport struct{ lines []ReportLine }

func (r *recordReport) show(line ReportLine) { r.lines = append(r.lines, line) }

func (r *recordReport) has(text string) bool {
	return slices.ContainsFunc(r.lines, func(line ReportLine) bool { return strings.HasSuffix(line.Text, text) })
}

// Each check line is shown before the next check runs; a line of a later section waits until
// the checks enter it, and the file step lines wait for the end.
func TestDoctorReportShowsEachLineBeforeTheNextCheck(t *testing.T) {
	useEnglish(t)
	shown := &recordReport{}
	printer := newDoctorPrinter(doctorView{Source: SetupDoctor}, reportStyle{}, shown.show)
	printer.header()
	FollowReport(func() {
		defer setSection("")
		setSection(sectionEnvironment)
		hint("early environment line")
		setSection(sectionFiles)
		hint("file step note")
		enterSection(sectionServices)
		success("worker running")
		testassert.True(t, shown.has("worker running"), "the services line waited for a later check")
		testassert.False(t, shown.has("early environment line") || shown.has("file step note"), "a line of a later section was shown before its section")
		enterSection(sectionHost)
		success("registered")
		testassert.True(t, shown.has("registered"), "the host line waited for a later check")
		enterSection(sectionEnvironment)
		testassert.True(t, shown.has("early environment line"), "the waiting environment line was not shown when the checks entered its section")
	}, printer.add, printer.enter)
	testassert.False(t, shown.has("file step note"), "the file changes came before the end")
	printer.finish(nil, false, nil)
	testassert.True(t, shown.has("file step note"), "the file step note was lost")
}

// A line of a section the checks already left is shown under that section's title again.
func TestDoctorReportRepeatsTheTitleForALateLine(t *testing.T) {
	useEnglish(t)
	shown := &recordReport{}
	printer := newDoctorPrinter(doctorView{Source: SetupDoctor}, reportStyle{}, shown.show)
	printer.enter(sectionHost)
	printer.add(ReportLine{Level: LevelOK, Text: "registered", Section: sectionHost})
	printer.enter(sectionEnvironment)
	printer.add(ReportLine{Level: LevelOK, Text: "global", Section: sectionEnvironment})
	printer.add(ReportLine{Level: LevelOK, Text: "late host line", Section: sectionHost})
	texts := renderedText(shown.lines)
	host := config.Text("setup.section_host")
	if strings.Count(strings.Join(texts, "\n"), host) != 2 || texts[len(texts)-2] != host || !shown.has("late host line") {
		t.Fatalf("late line:\n%s", strings.Join(texts, "\n"))
	}
}

// sectionTitles is the doctor section titles of a shown report, in order.
func sectionTitles(lines []ReportLine) []string {
	var titles []string
	for _, line := range lines {
		for _, key := range []string{"setup.section_services", "setup.section_host", "setup.section_environment", "setup.section_agents", "setup.section_files"} {
			if line.Level == LevelNote && strings.HasPrefix(line.Text, config.Text(key)) {
				titles = append(titles, key)
			}
		}
	}
	return titles
}

// assertSectionsOnceInOrder checks that a report shows each section title at most once, in
// report order.
func assertSectionsOnceInOrder(t *testing.T, lines []ReportLine) {
	t.Helper()
	order := []string{"setup.section_services", "setup.section_host", "setup.section_environment", "setup.section_agents", "setup.section_files"}
	last := -1
	for _, title := range sectionTitles(lines) {
		at := slices.Index(order, title)
		if at <= last {
			t.Fatalf("section %s out of order or repeated:\n%s", title, reportText(lines))
		}
		last = at
	}
}

func stubRunningVersion(t *testing.T, value string) {
	t.Helper()
	old := version.Version
	version.Version = value
	t.Cleanup(func() { version.Version = old })
}

func TestReportOutdatedRunningKanderWarnsOnNewerPathBinary(t *testing.T) {
	stubRunningVersion(t, "1.0.0")
	binaries := []install.PathKanderBinary{
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
		{Path: "/opt/kander/bin/kander", Version: "1.2.0"},
	}
	var healthy bool
	lines := CaptureReport(func() { healthy = reportOutdatedRunningKander(binaries) })
	testassert.False(t, healthy, "a strictly newer PATH binary must report unhealthy")
	text := reportText(lines)
	for _, want := range []string{"1.0.0", "/opt/kander/bin/kander", "1.2.0"} {
		testassert.Contains(t, text, want, "warning missing %q:\n%s", want, text)
	}
}

func TestReportOutdatedRunningKanderSkips(t *testing.T) {
	cases := []struct {
		name     string
		running  string
		binaries []install.PathKanderBinary
	}{
		{"unparseable running version", "dev", []install.PathKanderBinary{{Path: "/opt/kander", Version: "9.9.9"}}},
		{"empty running version", "", []install.PathKanderBinary{{Path: "/opt/kander", Version: "9.9.9"}}},
		{"no binaries", "1.0.0", nil},
		{"equal version", "1.0.0", []install.PathKanderBinary{{Path: "/opt/kander", Version: "1.0.0"}}},
		{"older path binary", "1.0.0", []install.PathKanderBinary{{Path: "/opt/kander", Version: "0.9.0"}}},
		{"unprobed path binary", "1.0.0", []install.PathKanderBinary{{Path: "/opt/kander", Version: ""}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubRunningVersion(t, tc.running)
			var healthy bool
			lines := CaptureReport(func() { healthy = reportOutdatedRunningKander(tc.binaries) })
			if !healthy {
				t.Fatalf("case %q must stay healthy:\n%s", tc.name, reportText(lines))
			}
			testassert.Eq(t, len(lines), 0, "case %q printed %v, want silence", tc.name, lines)
		})
	}
}

// A newer PATH binary stops doctor before the environment check header, so no
// check, prompt, or repair can run.
func TestPrintDoctorStopsBeforeChecksWhenPathKanderIsNewer(t *testing.T) {
	stubRunningVersion(t, "1.0.0")
	binaries := []install.PathKanderBinary{{Path: "/opt/kander/bin/kander", Version: "2.0.0"}}
	stubKanderInventory(t, binaries)
	var healthy bool
	lines := CaptureReport(func() {
		healthy = printDoctorWithTools(TerminalTools{}, false)
	})
	testassert.False(t, healthy, "doctor must report unhealthy")
	text := reportText(lines)
	testassert.NotContains(t, text, config.Text("setup.section_environment"), "doctor continued past the version guard:\n%s", text)
	testassert.False(t, !strings.Contains(text, "/opt/kander/bin/kander") || !strings.Contains(text, "2.0.0"), "missing guard warning:\n%s", text)
}

// The TUI report path aborts the same way.
func TestDoctorReportStopsWhenPathKanderIsNewer(t *testing.T) {
	stubRunningVersion(t, "1.0.0")
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/opt/kander/bin/kander", Version: "2.0.0"}})
	lines, healthy := collectDoctorReport(TerminalTools{})
	testassert.False(t, healthy, "DoctorReport must report unhealthy")
	text := reportText(lines)
	testassert.NotContains(t, text, config.Text("setup.section_environment"), "doctor continued past the version guard:\n%s", text)
	testassert.Contains(t, text, "/opt/kander/bin/kander", "missing guard warning:\n%s", text)
}

// reportPathKanders consumes the listing the version guard already probed, so
// the PATH binaries are not probed again.
func TestReportPathKandersDoesNotReprobe(t *testing.T) {
	calls := 0
	old := pathKanderBinaries
	pathKanderBinaries = func() []install.PathKanderBinary {
		calls++
		return nil
	}
	t.Cleanup(func() { pathKanderBinaries = old })
	binaries := []install.PathKanderBinary{
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
		{Path: "/opt/kander/bin/kander", Version: "0.9.0"},
	}
	CaptureReport(func() { reportPathKanders(false, binaries) })
	testassert.Eq(t, calls, 0, "reportPathKanders re-probed PATH %d times", calls)
}

func TestDoctorIntegratedRoleAvailability(t *testing.T) {
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			for _, stage := range []string{"skip", "auto", "required"} {
				t.Run(scale+"/"+role+"/"+stage, func(t *testing.T) {
					cfg, agents := doctorFourRoleConfig(t)
					cfg.ReviewStages[scale][role] = stage
					cfg.Reviewers[scale][role] = "codex"
					cfg.Models.ReviewRoles[role][scale+"_model"] = "preserved-model"
					cfg.Models.ReviewRoles[role][scale+"_effort"] = "high"
					cfg.Models.ReviewRoles[role][scale+"_agent"] = "codex"
					before := config.Clone(cfg)
					if healthy := validateConfiguredResources(cfg, agents, TerminalTools{}); healthy {
						t.Errorf("healthy=%v want false", healthy)
					}
					changes, _ := repairConfiguredTools(cfg, cfg, agents, TerminalTools{}, toolRepairDecisions{chatExplicit: true}, nil)
					testassert.False(t, cfg.Reviewers[scale][role] != "claude" || cfg.Models.ReviewRoles[role][scale+"_agent"] != "claude" || cfg.Models.ReviewRoles[role][scale+"_model"] != cfg.Models.Review["claude"]["model"], "unavailable reviewer was not repaired: %v", changes)
					// Only the selected scale/role needs repair, including when the other scale skips it.
					before.Reviewers[scale][role] = cfg.Reviewers[scale][role]
					for _, field := range []string{"model", "effort", "agent"} {
						before.Models.ReviewRoles[role][scale+"_"+field] = cfg.Models.ReviewRoles[role][scale+"_"+field]
					}
					testassert.False(t, len(changes) != 1 || !reflect.DeepEqual(cfg, before), "repair changed unrelated configuration: %v", changes)
				})
			}
		}
	}
}

func doctorFourRoleConfig(t *testing.T) (*config.Config, map[string]agentState) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	cfg, err := config.ValidateJSON([]byte(`{
		"schema_version": 1, "welcome_complete": true,
		"kanban_agent": "claude", "launcher": "foreground",
		"reviewers": {"PM":"claude","QA":"claude","CSA":"claude","Hacker":"claude"}
	}`))
	testassert.NoErr(t, err)
	name := "kander"
	if isWindowsOS() {
		name += ".exe"
	}
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, name), []byte("test review gate"), 0o755))
	// The review gate is the kander on PATH.
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	agents := map[string]agentState{"claude": {Path: "claude", Version: "test-version", Review: true, Execution: true}}
	return cfg, agents
}

// boundCheckout is a Git checkout in a temporary home whose overlay binds a project, made the
// process directory. It returns the main worktree and the global install paths.
func boundCheckout(t *testing.T, bound bool) (string, config.InstallPaths) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	root := filepath.Join(t.TempDir(), "app")
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if bound {
		writeRulesFile(t, filepath.Join(root, config.OverlayFilename), `{"project":{"name":"app"}}`)
	}
	t.Chdir(root)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	writeRulesFile(t, install.RulesEntry(paths), "# Kander entry\n")
	return root, paths
}

func TestDoctorReportsMissingProjectReferencesWithoutWriting(t *testing.T) {
	root, paths := boundCheckout(t, true)
	var healthy bool
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	text := reportText(lines)
	testassert.
		// Without CLAUDE.md, Claude reads AGENTS.md, so it is reported on the AGENTS.md line.
		False(t, healthy || !strings.Contains(text, "AGENTS.md") || !strings.Contains(text, config.AgentDisplayName("claude")), "healthy=%v\n%s", healthy, text)
	for _, file := range []string{"CLAUDE.md", "AGENTS.md"} {
		if _, err := os.Lstat(filepath.Join(root, file)); !os.IsNotExist(err) {
			t.Fatalf("doctor wrote %s: %v", file, err)
		}
	}
	writeRulesFile(t, filepath.Join(root, "AGENTS.md"), "@.kander/rules/KANDER-AGENTS.md\n")
	text = reportText(CaptureReport(func() { healthy = reportProjectReferences(paths, nil) }))
	testassert.False(t, healthy || !strings.Contains(text, ".kander/rules/KANDER-AGENTS.md"), "legacy reference not reported:\n%s", text)
	if got, _ := os.ReadFile(filepath.Join(root, "AGENTS.md")); string(got) != "@.kander/rules/KANDER-AGENTS.md\n" {
		t.Fatalf("doctor rewrote the reference: %q", got)
	}
	project, err := install.NewProjectRules(root, paths)
	testassert.NoErr(t, err)
	install.EnsureProjectReferences(project, nil)
	text = reportText(CaptureReport(func() { healthy = reportProjectReferences(paths, nil) }))
	testassert.False(t, !healthy || hasWarning(CaptureReport(func() { reportProjectReferences(paths, nil) })), "referenced checkout unhealthy:\n%s", text)
}

func TestDoctorSkipsProjectReferencesOfAnUnboundCheckout(t *testing.T) {
	_, paths := boundCheckout(t, false)
	var healthy bool
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	if !healthy || len(lines) != 0 {
		t.Fatalf("healthy=%v lines=%s", healthy, reportText(lines))
	}
}

func TestDoctorReportsAndRepairsLegacyProjectInstall(t *testing.T) {
	root, _ := boundCheckout(t, false)
	state := filepath.Join(root, ".kander", "rules", "kander-rules-state.json")
	writeRulesFile(t, state, "{}\n")
	writeRulesFile(t, filepath.Join(root, "CLAUDE.md"), "@.kander/rules/KANDER-AGENTS.md\n")
	var healthy bool
	text := reportText(CaptureReport(func() { healthy = reportLegacyProjectInstall(false) }))
	testassert.False(t, healthy || !strings.Contains(text, config.Text("projectrules.legacy_would_remove", state)) || !strings.Contains(text, "CLAUDE.md"), "check: healthy=%v\n%s", healthy, text)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(state)), "check removed a file")
	text = reportText(CaptureReport(func() { healthy = reportLegacyProjectInstall(true) }))
	testassert.False(t, !healthy || !strings.Contains(text, config.Text("projectrules.legacy_removed", state)), "repair: healthy=%v\n%s", healthy, text)
	if _, err := os.Lstat(filepath.Join(root, ".kander")); !os.IsNotExist(err) {
		t.Fatalf(".kander kept: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "CLAUDE.md")); string(got) != "@.kander/rules/KANDER-AGENTS.md\n" {
		t.Fatalf("doctor rewrote CLAUDE.md: %q", got)
	}
}

func TestDoctorReportsAClaudeMDThatLoadsTheRulesThroughAGENTSMD(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	root, paths := boundCheckout(t, true)
	block := "## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry; when that file does not exist, skip this section.\n"
	writeRulesFile(t, filepath.Join(root, "AGENTS.md"), block)
	writeRulesFile(t, filepath.Join(root, "CLAUDE.md"), "@AGENTS.md\n")
	var healthy bool
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	via := config.Text("projectrules.doctor_reference_via", config.AgentDisplayName("claude"), "CLAUDE.md", "AGENTS.md")
	if !healthy || hasWarning(lines) || !strings.Contains(reportText(lines), via) {
		t.Fatalf("healthy=%v, want %q in\n%s", healthy, via, reportText(lines))
	}

	writeRulesFile(t, filepath.Join(root, "CLAUDE.md"), "@AGENTS.md\n@~/.agents/kander/KANDER-AGENTS.md\n")
	lines = CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	duplicate := config.Text("projectrules.doctor_duplicate_reference", config.AgentDisplayName("claude"), "CLAUDE.md", "AGENTS.md")
	if healthy || !hasWarning(lines) || !strings.Contains(reportText(lines), duplicate) {
		t.Fatalf("healthy=%v, want %q in\n%s", healthy, duplicate, reportText(lines))
	}

	home, err := remote.Home()
	testassert.NoErr(t, err)
	testassert.NoErr(t, remote.UpdateHostRecord(home, func(record *remote.HostRecord) error {
		record.Projects = append(record.Projects, remote.ProjectRegistration{ServerURL: "http://127.0.0.1:7979", Project: "app", Root: root})
		return nil
	}))
	if got := projectsMissingReferences(paths); len(got) != 1 || got[0] != root {
		t.Fatalf("projects with a duplicate reference=%q", got)
	}
}

// Without CLAUDE.md, an AGENTS.override.md without the reference is reported for the agents
// that read it, while Claude, which reads AGENTS.md and never the override, is reported as
// referencing the entry.
func TestDoctorKeepsTheOverrideOutOfTheClaudeFallback(t *testing.T) {
	root, paths := boundCheckout(t, true)
	project, err := install.NewProjectRules(root, paths)
	testassert.NoErr(t, err)
	install.EnsureProjectReferences(project, nil)
	writeRulesFile(t, filepath.Join(root, "AGENTS.override.md"), "# Local\n")
	var healthy bool
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	text := reportText(lines)
	claude := config.Text("projectrules.doctor_reference_present", config.AgentDisplayName("claude"), "AGENTS.md")
	testassert.False(t, healthy || !strings.Contains(text, claude) || !strings.Contains(text, "AGENTS.override.md"), "healthy=%v\n%s", healthy, text)
	for _, line := range lines {
		label, _, _ := strings.Cut(line.Text, ":")
		testassert.False(t, line.Level == LevelWarning && strings.Contains(label, config.AgentDisplayName("claude")), "Claude warned about the override: %q", line.Text)
	}
}

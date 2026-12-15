package menu

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

// fixedDoctorView is a report input with a line in every section and every kind of file record.
func fixedDoctorView(t *testing.T) reportInput {
	t.Helper()
	home, _, _ := isolatedMenuHome(t)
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
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = line.Text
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
		testassert.True(t, at > last, "%s at %d after %d:\n%s", key, at, last, strings.Join(lines, "\n"))
		last = at
	}
	testassert.True(t, resultStart(lines) > last, "result after %d:\n%s", last, strings.Join(lines, "\n"))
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
	testassert.Eq(t, count, 5, "file lines:\n%s", strings.Join(lines[start:end], "\n"))
}

func TestDoctorReportFoldsUnchangedFilesByDirectory(t *testing.T) {
	view := fixedDoctorView(t)
	lines := strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n")
	testassert.Contains(t, lines, config.Text("setup.files_kept_count", 2))
	testassert.Contains(t, lines, config.Text("setup.files_kept_count", 1))
	testassert.NotContains(t, lines, "keep    KANDER-AGENTS.md")
	view.ExpandKept = true
	expanded := strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n")
	for _, name := range []string{"keep    KANDER-AGENTS.md", "keep    KANDER-BASE-RULES.md", "keep    snippets/README.md"} {
		testassert.Contains(t, expanded, name)
	}
}

// Without color (NO_COLOR or not a terminal) the status prefixes are bracketed ASCII.
func TestDoctorReportPlainPrefixes(t *testing.T) {
	view := fixedDoctorView(t)
	t.Setenv("NO_COLOR", "1")
	text := strings.Join(renderedText(renderDoctor(view, terminalStyle())), "\n")
	for _, prefix := range []string{"[OK] worker", "[!]  tmux", "[x]  the scan", "[-]  project policy"} {
		testassert.Contains(t, text, prefix)
	}
	for _, symbol := range []string{"✓", "✗"} {
		testassert.NotContains(t, text, symbol)
	}
}

func TestDoctorReportInitExample(t *testing.T) {
	view := fixedDoctorView(t)
	testassert.NotContains(t, strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n"), "kander init")
	view.Source, view.Init = SetupInstall, true
	text := strings.Join(renderedText(renderDoctor(view, reportStyle{})), "\n")
	result := text[strings.LastIndex(text, "──"):]
	testassert.Contains(t, result, config.Text("setup.result_label_tip")+config.Text("setup.init_action"))
	testassert.Contains(t, result, "\n  cd <")
	testassert.Contains(t, text, config.Text("setup.header_from_install"))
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
	testassert.Eq(t, tail, want)
	testassert.NotContains(t, strings.Join(lines[:result], "\n"), "Install tmux.", "the section repeats the whole message")
}

// doctor --json keeps healthy and lines and adds files, each with op, path, and note.
func TestDoctorJSONFilesCarryOpPathAndNote(t *testing.T) {
	var object map[string]any
	testassert.NoErr(t, json.Unmarshal(testkit.MarshalJSON(t, FileRecord{Op: FileCreate, Path: "/x", Note: "n", group: fileGroupRules}), &object))
	testassert.True(t, slices.Equal(slices.Sorted(maps.Keys(object)), []string{"note", "op", "path"}))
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
	testassert.Eq(t, lines[len(lines)-1], config.Text("setup.result_summary", 0, 1, 1, 1, 1))
	testassert.True(t, slices.Contains(lines[result:], "  "+HerdrInstallCommand()), "command not on its own line:\n%s", strings.Join(lines[result:], "\n"))
	testassert.NotContains(t, strings.Join(lines[:result], "\n"), HerdrInstallCommand())
}

// Without any problem or tip the result is the conclusion alone.
func TestDoctorReportWithoutProblemsEndsReady(t *testing.T) {
	view := fixedDoctorView(t)
	view.Lines = []ReportLine{{Level: LevelOK, Text: "worker  running", Section: sectionServices}}
	lines := renderedText(renderDoctor(view, reportStyle{}))
	testassert.True(t, slices.Equal(lines[resultStart(lines):], []string{config.Text("setup.result_ready", 1, 1, 1)}))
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
	testassert.Eq(t, codex, "Codex  "+long+config.Text("setup.note_paren", execReview))
	testassert.Eq(t, missing, "Claude  "+config.Text("setup.agents_not_installed"))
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
	testassert.True(t, title >= 1 && base[title-1] == "info|", "no file changes block in the golden report")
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
	data := testkit.ReadFile(t, filepath.Join(filepath.Dir(source), "testdata", "doctor_report_base.golden"))
	want := moveFileChanges(t, strings.Split(strings.TrimSuffix(data, "\n"), "\n"))
	got := strings.Split(strings.TrimSuffix(goldenText(renderDoctor(goldenDoctorView(t), reportStyle{})), "\n"), "\n")
	// The report shows home paths with the platform separator (~\.agents\kander\ on Windows);
	// the golden file holds them with /, and no other line of it has a backslash.
	if filepath.Separator != '/' {
		for i, line := range got {
			got[i] = strings.ReplaceAll(line, string(filepath.Separator), "/")
		}
	}
	testassert.True(t, slices.Equal(got, want), "report differs from golden:\ngot:\n%s\n\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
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
	testassert.Eq(t, strings.Count(strings.Join(texts, "\n"), host), 2)
	testassert.Eq(t, texts[len(texts)-2], host)
	testassert.True(t, shown.has("late host line"))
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
		testassert.True(t, at > last, "section %s out of order or repeated:\n%s", title, reportText(lines))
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
	text := reportText(CaptureReport(func() { healthy = reportOutdatedRunningKander(binaries) }))
	testassert.False(t, healthy, "a strictly newer PATH binary must report unhealthy")
	for _, want := range []string{"1.0.0", "/opt/kander/bin/kander", "1.2.0"} {
		testassert.Contains(t, text, want)
	}
}

func TestReportOutdatedRunningKanderSkips(t *testing.T) {
	for _, tc := range []struct {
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubRunningVersion(t, tc.running)
			var healthy bool
			lines := CaptureReport(func() { healthy = reportOutdatedRunningKander(tc.binaries) })
			testassert.True(t, healthy, "case %q must stay healthy:\n%s", tc.name, reportText(lines))
			testassert.Len(t, lines, 0)
		})
	}
}

// A newer PATH binary stops doctor before the environment check header, so no
// check, prompt, or repair can run (both direct doctor and the TUI report path).
func TestDoctorStopsWhenPathKanderIsNewer(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func() ([]ReportLine, bool)
	}{
		{"printDoctorWithTools", func() ([]ReportLine, bool) {
			var healthy bool
			lines := CaptureReport(func() { healthy = printDoctorWithTools(TerminalTools{}, false) })
			return lines, healthy
		}},
		{"collectDoctorReport", func() ([]ReportLine, bool) { return collectDoctorReport(TerminalTools{}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubRunningVersion(t, "1.0.0")
			stubKanderInventory(t, []install.PathKanderBinary{{Path: "/opt/kander/bin/kander", Version: "2.0.0"}})
			lines, healthy := tc.run()
			testassert.False(t, healthy)
			text := reportText(lines)
			testassert.NotContains(t, text, config.Text("setup.section_environment"))
			testassert.Contains(t, text, "/opt/kander/bin/kander")
			testassert.Contains(t, text, "2.0.0")
		})
	}
}

// reportPathKanders consumes the listing the version guard already probed, so
// the PATH binaries are not probed again.
func TestReportPathKandersDoesNotReprobe(t *testing.T) {
	calls := 0
	old := pathKanderBinaries
	pathKanderBinaries = func() []install.PathKanderBinary { calls++; return nil }
	t.Cleanup(func() { pathKanderBinaries = old })
	binaries := []install.PathKanderBinary{
		{Path: "/usr/local/bin/kander", Version: "1.0.0"},
		{Path: "/opt/kander/bin/kander", Version: "0.9.0"},
	}
	CaptureReport(func() { reportPathKanders(false, binaries) })
	testassert.Eq(t, calls, 0, "reportPathKanders re-probed PATH")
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
					testassert.CheckFalse(t, validateConfiguredResources(cfg, agents, TerminalTools{}))
					changes, _ := repairConfiguredTools(cfg, cfg, agents, TerminalTools{}, toolRepairDecisions{chatExplicit: true}, nil)
					testassert.Eq(t, cfg.Reviewers[scale][role], "claude")
					testassert.Eq(t, cfg.Models.ReviewRoles[role][scale+"_agent"], "claude")
					testassert.Eq(t, cfg.Models.ReviewRoles[role][scale+"_model"], cfg.Models.Review["claude"]["model"])
					// Only the selected scale/role needs repair, including when the other scale skips it.
					before.Reviewers[scale][role] = cfg.Reviewers[scale][role]
					for _, field := range []string{"model", "effort", "agent"} {
						before.Models.ReviewRoles[role][scale+"_"+field] = cfg.Models.ReviewRoles[role][scale+"_"+field]
					}
					testassert.Len(t, changes, 1)
					testassert.True(t, reflect.DeepEqual(cfg, before), "repair changed unrelated configuration: %v", changes)
				})
			}
		}
	}
}

func doctorFourRoleConfig(t *testing.T) (*config.Config, map[string]agentState) {
	t.Helper()
	root := testkit.IsolatedHome(t)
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
	testkit.WriteExecutable(t, root, name, "test review gate")
	// The review gate is the kander on PATH.
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	return cfg, map[string]agentState{"claude": {Path: "claude", Version: "test-version", Review: true, Execution: true}}
}

// boundCheckout is a Git checkout in a temporary home whose overlay binds a project, made the
// process directory. It returns the main worktree and the global install paths.
func boundCheckout(t *testing.T, bound bool) (string, config.InstallPaths) {
	t.Helper()
	isolatedMenuHome(t)
	root := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "app")))
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if bound {
		testkit.WriteFile(t, filepath.Join(root, config.OverlayFilename), `{"project":{"name":"app"}}`)
	}
	t.Chdir(root)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	testkit.WriteFile(t, install.RulesEntry(paths), "# Kander entry\n")
	return root, paths
}

func TestDoctorReportsMissingProjectReferencesWithoutWriting(t *testing.T) {
	root, paths := boundCheckout(t, true)
	var healthy bool
	text := reportText(CaptureReport(func() { healthy = reportProjectReferences(paths, nil) }))
	// Without CLAUDE.md, Claude reads AGENTS.md, so it is reported on the AGENTS.md line.
	testassert.False(t, healthy)
	testassert.Contains(t, text, "AGENTS.md")
	testassert.Contains(t, text, config.AgentDisplayName("claude"))
	for _, file := range []string{"CLAUDE.md", "AGENTS.md"} {
		assertNotExists(t, filepath.Join(root, file), "doctor wrote %s", file)
	}
	testkit.WriteFile(t, filepath.Join(root, "AGENTS.md"), "@.kander/rules/KANDER-AGENTS.md\n")
	text = reportText(CaptureReport(func() { healthy = reportProjectReferences(paths, nil) }))
	testassert.False(t, healthy)
	testassert.Contains(t, text, ".kander/rules/KANDER-AGENTS.md")
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(root, "AGENTS.md")), "@.kander/rules/KANDER-AGENTS.md\n")

	project, err := install.NewProjectRules(root, paths)
	testassert.NoErr(t, err)
	install.EnsureProjectReferences(project, nil)
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	testassert.True(t, healthy, "referenced checkout unhealthy:\n%s", reportText(lines))
	testassert.False(t, hasWarning(lines))
}

func TestDoctorSkipsProjectReferencesOfAnUnboundCheckout(t *testing.T) {
	_, paths := boundCheckout(t, false)
	var healthy bool
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	testassert.True(t, healthy)
	testassert.Len(t, lines, 0)
}

func TestDoctorReportsAndRepairsLegacyProjectInstall(t *testing.T) {
	root, _ := boundCheckout(t, false)
	state := filepath.Join(root, ".kander", "rules", "kander-rules-state.json")
	testkit.WriteFile(t, state, "{}\n")
	testkit.WriteFile(t, filepath.Join(root, "CLAUDE.md"), "@.kander/rules/KANDER-AGENTS.md\n")
	var healthy bool
	text := reportText(CaptureReport(func() { healthy = reportLegacyProjectInstall(false) }))
	testassert.False(t, healthy)
	testassert.Contains(t, text, config.Text("projectrules.legacy_would_remove", state))
	testassert.Contains(t, text, "CLAUDE.md")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(state)), "check removed a file")

	text = reportText(CaptureReport(func() { healthy = reportLegacyProjectInstall(true) }))
	testassert.True(t, healthy)
	testassert.Contains(t, text, config.Text("projectrules.legacy_removed", state))
	assertNotExists(t, filepath.Join(root, ".kander"), ".kander kept")
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(root, "CLAUDE.md")), "@.kander/rules/KANDER-AGENTS.md\n")
}

func TestDoctorReportsAClaudeMDThatLoadsTheRulesThroughAGENTSMD(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	root, paths := boundCheckout(t, true)
	block := "## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry; when that file does not exist, skip this section.\n"
	testkit.WriteFile(t, filepath.Join(root, "AGENTS.md"), block)
	testkit.WriteFile(t, filepath.Join(root, "CLAUDE.md"), "@AGENTS.md\n")
	var healthy bool
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	via := config.Text("projectrules.doctor_reference_via", config.AgentDisplayName("claude"), "CLAUDE.md", "AGENTS.md")
	testassert.True(t, healthy && !hasWarning(lines))
	testassert.Contains(t, reportText(lines), via)

	testkit.WriteFile(t, filepath.Join(root, "CLAUDE.md"), "@AGENTS.md\n@~/.agents/kander/KANDER-AGENTS.md\n")
	lines = CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	duplicate := config.Text("projectrules.doctor_duplicate_reference", config.AgentDisplayName("claude"), "CLAUDE.md", "AGENTS.md")
	testassert.False(t, healthy)
	testassert.True(t, hasWarning(lines))
	testassert.Contains(t, reportText(lines), duplicate)

	home, err := remote.Home()
	testassert.NoErr(t, err)
	testassert.NoErr(t, remote.UpdateHostRecord(home, func(record *remote.HostRecord) error {
		record.Projects = append(record.Projects, remote.ProjectRegistration{ServerURL: "http://127.0.0.1:7979", Project: "app", Root: root})
		return nil
	}))
	testassert.DeepEq(t, projectsMissingReferences(paths), []string{root})
}

// Without CLAUDE.md, an AGENTS.override.md without the reference is reported for the agents
// that read it, while Claude, which reads AGENTS.md and never the override, is reported as
// referencing the entry.
func TestDoctorKeepsTheOverrideOutOfTheClaudeFallback(t *testing.T) {
	root, paths := boundCheckout(t, true)
	project, err := install.NewProjectRules(root, paths)
	testassert.NoErr(t, err)
	install.EnsureProjectReferences(project, nil)
	testkit.WriteFile(t, filepath.Join(root, "AGENTS.override.md"), "# Local\n")
	var healthy bool
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	text := reportText(lines)
	testassert.False(t, healthy)
	testassert.Contains(t, text, config.Text("projectrules.doctor_reference_present", config.AgentDisplayName("claude"), "AGENTS.md"))
	testassert.Contains(t, text, "AGENTS.override.md")
	for _, line := range lines {
		label, _, _ := strings.Cut(line.Text, ":")
		testassert.False(t, line.Level == LevelWarning && strings.Contains(label, config.AgentDisplayName("claude")), "Claude warned about the override: %q", line.Text)
	}
}

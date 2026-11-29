package menu

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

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
	if title < 1 || base[title-1] != "info|" {
		t.Fatalf("no file changes block in the golden report")
	}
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
	if err != nil {
		t.Fatal(err)
	}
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
		if !shown.has("worker running") {
			t.Fatal("the services line waited for a later check")
		}
		if shown.has("early environment line") || shown.has("file step note") {
			t.Fatal("a line of a later section was shown before its section")
		}
		enterSection(sectionHost)
		success("registered")
		if !shown.has("registered") {
			t.Fatal("the host line waited for a later check")
		}
		enterSection(sectionEnvironment)
		if !shown.has("early environment line") {
			t.Fatal("the waiting environment line was not shown when the checks entered its section")
		}
	}, printer.add, printer.enter)
	if shown.has("file step note") {
		t.Fatal("the file changes came before the end")
	}
	printer.finish(nil, false, nil)
	if !shown.has("file step note") {
		t.Fatal("the file step note was lost")
	}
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

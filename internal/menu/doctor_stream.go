package menu

import (
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/version"
)

// doctorPrinter lays the doctor report out while the checks run: the header first, each
// section's lines as they come, then the file changes and the result once every step finished.
// A line of a section the checks have not entered yet waits until they do, so the sections keep
// their order; a line of a section already left is shown under its title again rather than lost.
type doctorPrinter struct {
	view  doctorView
	style reportStyle
	out   func(ReportLine)
	// current is the index in doctorSections of the section the checks are in, -1 before the
	// first one; titled is the section whose title was shown last.
	current int
	titled  string
	pending map[string][]ReportLine
	// fileNotes and fileProblems are the lines of the file steps; results gathers the problems
	// and tips of the result in the order of the sections.
	fileNotes, fileProblems, results []ReportLine
}

func newDoctorPrinter(view doctorView, style reportStyle, out func(ReportLine)) *doctorPrinter {
	return &doctorPrinter{view: view, style: style, out: out, current: -1, pending: map[string][]ReportLine{}}
}

func (p *doctorPrinter) emit(level, text string) {
	p.out(ReportLine{Level: level, Text: text})
}

// header shows the version, host, and language, and names kander install when it runs doctor.
func (p *doctorPrinter) header() {
	header := "kander doctor  " + version.String()
	if p.view.HostName != "" {
		header += "  ·  " + config.Text("setup.header_host", p.view.HostName)
	}
	if p.view.Language != "" {
		header += "  ·  " + config.Text("setup.header_language", languageName(p.view.Language))
	}
	p.emit(LevelNote, header)
	if p.view.Source == SetupInstall {
		p.emit(LevelInfo, config.Text("setup.header_from_install"))
	}
	p.emit(LevelInfo, strings.Repeat("─", reportWidth))
}

// sectionOf is the doctor section of a check line: a line outside any section belongs to the
// environment.
func sectionOf(line ReportLine) string {
	if line.Section == "" {
		return sectionEnvironment
	}
	return line.Section
}

// add takes one check line.
func (p *doctorPrinter) add(line ReportLine) {
	section := sectionOf(line)
	if section == sectionFiles {
		switch line.Level {
		case LevelInfo, LevelOK:
			p.fileNotes = append(p.fileNotes, line)
		case LevelNote:
		default:
			p.fileProblems = append(p.fileProblems, line)
		}
		return
	}
	at := slices.Index(doctorSections, section)
	if at > p.current {
		p.pending[section] = append(p.pending[section], line)
		return
	}
	p.show(section, line)
}

// enter moves to section: the lines of every section up to it that waited are shown.
func (p *doctorPrinter) enter(section string) {
	at := slices.Index(doctorSections, section)
	for p.current < at {
		p.current++
		next := doctorSections[p.current]
		for _, line := range p.pending[next] {
			p.show(next, line)
		}
		delete(p.pending, next)
	}
}

// show lays one line out in its section. A tip goes only to the result; a problem shows its
// first line in the section and its whole text in the result.
func (p *doctorPrinter) show(section string, line ReportLine) {
	switch line.Level {
	case LevelAction:
		p.results = append(p.results, line)
		return
	case LevelWarning, LevelError:
		p.results = append(p.results, line)
	}
	if p.titled != section {
		p.titled = section
		title := sectionTitle(section)
		if section == sectionServices {
			source := config.Text("setup.services_from_install")
			if p.view.Source != SetupInstall {
				source = config.Text("setup.services_from_config", tildePath(p.view.ConfigPath))
			}
			title += noteText(source)
		}
		p.emit(LevelInfo, "")
		p.emit(LevelNote, title)
	}
	text := line.Text
	if line.Level == LevelWarning || line.Level == LevelError {
		text, _, _ = strings.Cut(text, "\n")
	}
	if line.Level == LevelNote {
		// A note (a table header, a remark under a table) aligns with the text after the status
		// prefixes.
		pad := strings.Repeat(" ", runewidth.StringWidth(p.style.prefix(LevelOK)))
		for _, row := range strings.Split(text, "\n") {
			p.emit(LevelNote, "  "+pad+row)
		}
		return
	}
	prefix := p.style.prefix(line.Level)
	for i, row := range strings.Split(text, "\n") {
		if i == 0 {
			p.emit(line.Level, "  "+prefix+row)
		} else {
			p.emit(LevelInfo, "  "+strings.Repeat(" ", runewidth.StringWidth(prefix))+row)
		}
	}
}

// finish shows what still waits, the file changes, and the result. init adds the kander init
// suggestion for projects.
func (p *doctorPrinter) finish(files []FileRecord, init bool, projects []string) {
	p.enter(doctorSections[len(doctorSections)-1])
	fileLines := renderFiles(files, p.view.ExpandKept)
	if len(fileLines) > 0 || len(p.fileNotes) > 0 {
		p.emit(LevelInfo, "")
		p.emit(LevelNote, config.Text("setup.section_files"))
		for _, line := range fileLines {
			p.emit(LevelInfo, line)
		}
		for _, line := range p.fileNotes {
			p.emit(line.Level, "  "+p.style.prefix(line.Level)+line.Text)
		}
	}
	results := append(slices.Clone(p.results), p.fileProblems...)
	if init {
		results = append(results, initAction(projects))
	}
	p.emit(LevelInfo, "")
	p.emit(LevelInfo, strings.Repeat("─", reportWidth))
	for _, line := range renderResult(files, results) {
		p.out(line)
	}
}

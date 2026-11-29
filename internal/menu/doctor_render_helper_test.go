package menu

import "slices"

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

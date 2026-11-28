package menu

// DoctorReport runs doctor for the TUI options panel: the install steps with the configured
// language and server and the checks, never a question, laid out in the doctor sections. The
// second return value matches the exit code of kander doctor: true means the environment is
// healthy.
func DoctorReport(tools TerminalTools) ([]ReportLine, bool) {
	outcome := runDoctor(directDoctorRun(tools, pathKanderBinaries(), false), reportStyle{Symbols: true})
	return outcome.Report, outcome.Healthy
}

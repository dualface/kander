package menu

// DoctorReport runs doctor for the TUI options panel: the install steps with the configured
// language and server and the checks, never a question, laid out in the doctor sections. show
// receives each laid-out line while doctor runs, on the goroutine that called DoctorReport. The
// result matches the exit code of kander doctor: true means the environment is healthy.
func DoctorReport(tools TerminalTools, show func(ReportLine)) bool {
	return runDoctor(directDoctorRun(tools, pathKanderBinaries(), false), reportStyle{Symbols: true}, show).Healthy
}

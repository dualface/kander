package menu

import (
	"os"
	"strings"
)

// Severity of a report line. The TUI panel colors lines by severity, the line-based fallback prefixes them by severity.
const (
	LevelInfo    = "info"
	LevelOK      = "ok"
	LevelWarning = "warn"
	LevelNote    = "note"
	// LevelError is a failed step or check.
	LevelError = "error"
	// LevelAction is a suggestion of the doctor result section: a text and a command.
	LevelAction = "action"
)

// ReportLine is one output line of doctor and the options panel. Section names the doctor
// section the line belongs to; lines outside doctor have none.
type ReportLine struct {
	Level   string
	Text    string
	Section string `json:"-"`
}

// reportSection is the doctor section the next report lines belong to.
var reportSection string

// setSection makes the following report lines belong to section.
func setSection(section string) {
	reportSection = section
}

// enterSection makes the following report lines belong to section and tells a following
// capture (FollowReport) that the checks of section start, so a streamed doctor report can
// open it.
func enterSection(section string) {
	setSection(section)
	if reportSink != nil && reportSink.enter != nil {
		reportSink.enter(section)
	}
}

// reportCapture collects report lines; follow, when set, also receives each line as it is
// emitted, and enter each section the checks enter.
type reportCapture struct {
	lines  []ReportLine
	follow func(ReportLine)
	enter  func(section string)
}

// While reportSink is non-nil, every report line is collected instead of written to stderr.
var reportSink *reportCapture

// CaptureReport collects the report lines produced during fn without writing to stderr. It nests:
// the lines of a nested capture reach an outer one, and its follower, only when flushed.
func CaptureReport(fn func()) []ReportLine {
	return FollowReport(fn, nil, nil)
}

// FollowReport is CaptureReport that also hands each line to follow as it is emitted and each
// entered section to enter; either may be nil.
func FollowReport(fn func(), follow func(ReportLine), enter func(section string)) []ReportLine {
	capture := &reportCapture{lines: []ReportLine{}, follow: follow, enter: enter}
	previous := reportSink
	reportSink = capture
	defer func() { reportSink = previous }()
	fn()
	return capture.lines
}

// FlushReport writes collected report lines back to stderr at their original severity.
func FlushReport(lines []ReportLine) {
	for _, line := range lines {
		emit(line.Level, line.Text)
	}
}

func emit(level, text string) {
	if reportSink != nil {
		line := ReportLine{Level: level, Text: text, Section: reportSection}
		reportSink.lines = append(reportSink.lines, line)
		if reportSink.follow != nil {
			reportSink.follow(line)
		}
		return
	}
	switch level {
	case LevelError:
		os.Stderr.WriteString(color("1;31", "[x] "+text) + "\n")
	case LevelAction:
		os.Stderr.WriteString("[-] " + strings.ReplaceAll(text, "\n"+commandMark, "\n    ") + "\n")
	case LevelWarning:
		os.Stderr.WriteString(color("1;31", "[!] "+text) + "\n")
	case LevelOK:
		os.Stderr.WriteString(color("1;32", "[OK] "+text) + "\n")
	case LevelNote:
		os.Stderr.WriteString(color("1;33", text) + "\n")
	default:
		os.Stderr.WriteString(text + "\n")
	}
}

func useColor() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	return isTerminal(os.Stderr)
}

func color(code, text string) string {
	if !useColor() {
		return text
	}
	return "\033[" + code + "m" + text + "\033[0m"
}

func warning(text string) {
	emit(LevelWarning, text)
}

func success(text string) {
	emit(LevelOK, text)
}

func hint(text string) {
	emit(LevelInfo, text)
}

func failure(text string) {
	emit(LevelError, text)
}

// suggest adds an item to the doctor result section: what to do, and the command, when there is
// one, on its own line.
func suggest(text, command string) {
	if command != "" {
		text += "\n" + commandRow(command)
	}
	emit(LevelAction, text)
}

func note(text string) {
	emit(LevelNote, text)
}

func announceChoice(prompt, label string) {
	os.Stderr.WriteString("\n" + color("1;36", prompt) + "\n")
	os.Stderr.WriteString("  → " + label + "\n")
}

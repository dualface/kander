package menu

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
)

// runningOtherBinary reports another binary running beside a Homebrew kander; tests replace it.
var runningOtherBinary = install.RunningOtherBinary

// otherBinaryWarning is the doctor warning of another binary: the title, which the environment
// section keeps, then the facts and the suggestions the result lists, each command a row of its
// own.
func otherBinaryWarning(other install.OtherBinary) string {
	rows := []string{config.Text("install.brew_other_title")}
	rows = append(rows, other.Facts()...)
	rows = append(rows, config.Text("install.brew_steps_skipped"))
	for _, suggestion := range other.DoctorSuggestions() {
		rows = append(rows, suggestion.Label, commandRow(suggestion.Command))
	}
	return strings.Join(rows, "\n")
}

// plainReport lays block lines out for a report that is printed as it is, without the doctor
// sections: the rows after the first are indented, a command once more.
func plainReport(lines []ReportLine) []ReportLine {
	var out []ReportLine
	for _, line := range lines {
		for i, row := range strings.Split(line.Text, "\n") {
			switch {
			case i == 0:
				out = append(out, ReportLine{Level: line.Level, Text: row, Section: line.Section})
			case strings.HasPrefix(row, commandMark):
				out = append(out, ReportLine{Level: LevelInfo, Text: "    " + strings.TrimPrefix(row, commandMark)})
			default:
				out = append(out, ReportLine{Level: LevelInfo, Text: "  " + row})
			}
		}
	}
	return out
}

// clientIdentityExists reports a client identity file in home, so naming the host creates none.
func clientIdentityExists(home string) bool {
	info, err := os.Lstat(filepath.Join(home, "client-id"))
	return err == nil && info.Mode().IsRegular()
}

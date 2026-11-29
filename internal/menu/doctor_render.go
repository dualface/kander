package menu

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

// The doctor report is shown while the checks run (doctorPrinter): a header, the sections in
// fixed order, each line as its check produces it, then the file changes once every install
// step finished, then the result in the style of brew doctor. Sections list one item per line,
// fields separated by spaces and never padded into columns. Check lines state their conclusion
// in their section; what needs action follows in the result as one paragraph per problem or
// tip, and the last line is the conclusion.

// Doctor sections in report order; the file changes, from the install steps, follow them.
const (
	sectionFiles       = "files"
	sectionServices    = "services"
	sectionHost        = "host"
	sectionEnvironment = "environment"
	sectionAgents      = "agents"
)

var doctorSections = []string{sectionServices, sectionHost, sectionEnvironment, sectionAgents}

// reportWidth is the width of the separator lines.
const reportWidth = 72

// doctorView is everything the report shows.
type doctorView struct {
	Source SetupSource
	// HostName and Language describe this host in the header.
	HostName, Language string
	// ConfigPath is where a direct doctor run took the server from.
	ConfigPath string
	// ExpandKept lists every unchanged file instead of one line per directory.
	ExpandKept bool
}

// reportStyle selects the status prefixes: symbols for a color terminal and the TUI, bracketed
// ASCII without color.
type reportStyle struct {
	Symbols bool
}

// terminalStyle is the style of stderr: symbols only with color.
func terminalStyle() reportStyle {
	return reportStyle{Symbols: useColor()}
}

func (s reportStyle) prefix(level string) string {
	if s.Symbols {
		switch level {
		case LevelOK:
			return "✓ "
		case LevelWarning:
			return "! "
		case LevelError:
			return "✗ "
		case LevelInfo, LevelAction:
			return "· "
		}
		return ""
	}
	// Padded to one width, so the text after the prefixes lines up.
	switch level {
	case LevelOK:
		return "[OK] "
	case LevelWarning:
		return "[!]  "
	case LevelError:
		return "[x]  "
	case LevelInfo, LevelAction:
		return "[-]  "
	}
	return ""
}

// renderResult is the result in the style of brew doctor: a note once before the first
// paragraph, one paragraph per problem or tip that starts with its level label, with commands
// indented on their own lines, and the conclusion as the last line.
func renderResult(files []FileRecord, items []ReportLine) []ReportLine {
	var out []ReportLine
	problems, tips := 0, 0
	for _, item := range items {
		if item.Level == LevelAction {
			tips++
		} else {
			problems++
		}
	}
	if len(items) > 0 {
		out = append(out, ReportLine{Level: LevelNote, Text: config.Text("setup.result_preamble")})
	}
	for _, item := range items {
		out = append(out, ReportLine{Level: LevelInfo})
		for j, row := range strings.Split(item.Text, "\n") {
			switch {
			case j == 0:
				out = append(out, ReportLine{Level: item.Level, Text: resultLabel(item.Level) + row})
			case strings.HasPrefix(row, commandMark):
				out = append(out, ReportLine{Level: LevelInfo, Text: "  " + strings.TrimPrefix(row, commandMark)})
			default:
				out = append(out, ReportLine{Level: LevelInfo, Text: row})
			}
		}
	}
	counts := map[FileOp]int{}
	for _, f := range files {
		counts[f.Op]++
	}
	created, deleted, updated := counts[FileCreate], counts[FileDelete], counts[FileUpdate]
	level, conclusion := LevelOK, config.Text("setup.result_ready", created, deleted, updated)
	if len(items) > 0 {
		conclusion = config.Text("setup.result_summary", problems, tips, created, deleted, updated)
		if problems > 0 {
			level = LevelWarning
		}
	}
	if len(items) > 0 {
		out = append(out, ReportLine{Level: LevelInfo})
	}
	out = append(out, ReportLine{Level: level, Text: conclusion})
	return out
}

// resultLabel starts a result paragraph: the error, warning, or tip label of level.
func resultLabel(level string) string {
	switch level {
	case LevelError:
		return config.Text("setup.result_label_error")
	case LevelAction:
		return config.Text("setup.result_label_tip")
	}
	return config.Text("setup.result_label_warning")
}

// initAction is the kander init suggestion of the result.
func initAction(projects []string) ReportLine {
	lines := []string{config.Text("setup.init_action")}
	if len(projects) == 0 {
		lines = append(lines, commandRow("cd <"+config.Text("setup.init_project_path")+"> && kander init"))
	}
	for _, project := range projects {
		lines = append(lines, commandRow("cd "+tildePath(project)+" && kander init"))
	}
	lines = append(lines, config.Text("setup.init_commit"))
	return ReportLine{Level: LevelAction, Text: strings.Join(lines, "\n")}
}

// commandMark starts a row of a suggestion that is a command to run.
const commandMark = "\t"

func commandRow(command string) string {
	return commandMark + command
}

// renderFiles lists the file records by group; unchanged files fold into one line per
// directory unless expand is set.
func renderFiles(files []FileRecord, expand bool) []string {
	var out []string
	for _, group := range []string{fileGroupRules, fileGroupLegacy, fileGroupConfig, fileGroupServices, fileGroupState} {
		var records []FileRecord
		for _, f := range files {
			if f.group == group {
				records = append(records, f)
			}
		}
		if len(records) == 0 {
			continue
		}
		title := fileGroupTitle(group)
		base := ""
		if group == fileGroupRules {
			if paths, err := config.GlobalInstallPaths(); err == nil {
				base = paths.RulesDir
				title += "  " + tildePath(base) + string(filepath.Separator)
			}
		}
		out = append(out, "  "+title)
		kept := map[string]int{}
		var keptDirs []string
		for _, f := range records {
			if f.Op == FileKeep && !expand {
				dir := filepath.Dir(f.Path)
				if kept[dir] == 0 {
					keptDirs = append(keptDirs, dir)
				}
				kept[dir]++
				continue
			}
			out = append(out, fileLine(f, base))
		}
		slices.Sort(keptDirs)
		for _, dir := range keptDirs {
			out = append(out, "    "+opWord(FileKeep)+tildePath(dir)+string(filepath.Separator)+noteText(config.Text("setup.files_kept_count", kept[dir])))
		}
	}
	return out
}

func fileLine(f FileRecord, base string) string {
	path := tildePath(f.Path)
	if base != "" {
		if rel, err := filepath.Rel(base, f.Path); err == nil && !strings.HasPrefix(rel, "..") {
			path = filepath.ToSlash(rel)
		}
	}
	return "    " + opWord(f.Op) + path + noteText(f.Note)
}

// opWord is the operation of a file record, padded to the longest operation word so the paths of
// one list start together whatever the interface language.
func opWord(op FileOp) string {
	const width = len("create") + 2
	return string(op) + strings.Repeat(" ", width-len(op))
}

// noteText is a note in parentheses after an item, "" without a note.
func noteText(note string) string {
	if note == "" {
		return ""
	}
	return config.Text("setup.note_paren", note)
}

// tildePath writes the home directory of path as ~.
func tildePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || path == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if strings.HasPrefix(path, home+string(filepath.Separator)) {
		return "~" + path[len(home):]
	}
	return path
}

// sectionTitle is the heading of a doctor section.
func sectionTitle(section string) string {
	switch section {
	case sectionServices:
		return config.Text("setup.section_services")
	case sectionHost:
		return config.Text("setup.section_host")
	case sectionAgents:
		return config.Text("setup.section_agents")
	}
	return config.Text("setup.section_environment")
}

// fileGroupTitle is the heading of a group of file records.
func fileGroupTitle(group string) string {
	switch group {
	case fileGroupRules:
		return config.Text("setup.files_rules")
	case fileGroupLegacy:
		return config.Text("setup.files_legacy")
	case fileGroupConfig:
		return config.Text("setup.files_config")
	case fileGroupServices:
		return config.Text("setup.files_services")
	}
	return config.Text("setup.files_state")
}

// languageName is the display name of an interface language.
func languageName(lang string) string {
	switch lang {
	case "cn":
		return config.Text("install.language_cn")
	case "ja":
		return config.Text("install.language_ja")
	}
	return config.Text("install.language_en")
}

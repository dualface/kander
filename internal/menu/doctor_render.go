package menu

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/version"
)

// The doctor report is rendered after every step and check ran: a header, the sections in fixed
// order, then the result in the style of brew doctor. Sections list one item per line, fields
// separated by spaces and never padded into columns. Check lines state their conclusion in their
// section; what needs action follows as one paragraph per problem or tip, and the last line is
// the conclusion.

// Doctor sections in report order. The file changes come from the install steps.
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
	Files      []FileRecord
	// ExpandKept lists every unchanged file instead of one line per directory.
	ExpandKept bool
	Lines      []ReportLine
	// Init adds the kander init example to the result.
	Init bool
	// InitProjects are the registered projects whose rules files lack the reference.
	InitProjects []string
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

// renderDoctor lays the report out as lines; each keeps the level of its status for coloring.
func renderDoctor(view doctorView, style reportStyle) []ReportLine {
	var out []ReportLine
	add := func(level, text string) { out = append(out, ReportLine{Level: level, Text: text}) }
	header := "kander doctor  " + version.String()
	if view.HostName != "" {
		header += "  ·  " + config.Text("setup.header_host", view.HostName)
	}
	if view.Language != "" {
		header += "  ·  " + config.Text("setup.header_language", languageName(view.Language))
	}
	add(LevelNote, header)
	if view.Source == SetupInstall {
		add(LevelInfo, config.Text("setup.header_from_install"))
	}
	add(LevelInfo, strings.Repeat("─", reportWidth))
	fileLines := renderFiles(view.Files, view.ExpandKept)
	var fileNotes []ReportLine
	for _, line := range view.Lines {
		if line.Section == sectionFiles && (line.Level == LevelInfo || line.Level == LevelOK) {
			fileNotes = append(fileNotes, line)
		}
	}
	if len(fileLines) > 0 || len(fileNotes) > 0 {
		add(LevelInfo, "")
		add(LevelNote, config.Text("setup.section_files"))
		for _, line := range fileLines {
			add(LevelInfo, line)
		}
		for _, line := range fileNotes {
			add(line.Level, "  "+style.prefix(line.Level)+line.Text)
		}
	}
	var results []ReportLine
	for _, section := range doctorSections {
		var body []ReportLine
		for _, line := range view.Lines {
			if line.Section != section && !(section == sectionEnvironment && line.Section == "") {
				continue
			}
			switch line.Level {
			case LevelAction:
				results = append(results, line)
				continue
			case LevelWarning, LevelError:
				results = append(results, line)
			}
			body = append(body, line)
		}
		if len(body) == 0 {
			continue
		}
		add(LevelInfo, "")
		title := sectionTitle(section)
		if section == sectionServices {
			source := config.Text("setup.services_from_install")
			if view.Source != SetupInstall {
				source = config.Text("setup.services_from_config", tildePath(view.ConfigPath))
			}
			title += noteText(source)
		}
		add(LevelNote, title)
		for _, line := range body {
			text := line.Text
			if line.Level == LevelWarning || line.Level == LevelError {
				// The result lists the whole message; the section keeps its conclusion.
				text, _, _ = strings.Cut(text, "\n")
			}
			if line.Level == LevelNote {
				// A note (a table header, a remark under a table) aligns with the text after the
				// status prefixes.
				pad := strings.Repeat(" ", runewidth.StringWidth(style.prefix(LevelOK)))
				for _, row := range strings.Split(text, "\n") {
					add(LevelNote, "  "+pad+row)
				}
				continue
			}
			prefix := style.prefix(line.Level)
			for i, row := range strings.Split(text, "\n") {
				if i == 0 {
					add(line.Level, "  "+prefix+row)
				} else {
					add(LevelInfo, "  "+strings.Repeat(" ", runewidth.StringWidth(prefix))+row)
				}
			}
		}
	}
	for _, line := range view.Lines {
		if line.Section == sectionFiles && line.Level != LevelInfo && line.Level != LevelOK && line.Level != LevelNote {
			results = append(results, line)
		}
	}
	if view.Init {
		results = append(results, initAction(view.InitProjects))
	}
	add(LevelInfo, "")
	add(LevelInfo, strings.Repeat("─", reportWidth))
	out = append(out, renderResult(view.Files, results)...)
	return out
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

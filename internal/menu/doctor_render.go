package menu

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/version"
)

// The doctor report is rendered after every step and check ran: a header, the sections in fixed
// order, then the result. Check lines state their conclusion in their section; what needs action
// and the commands to run are numbered in the result.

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
		add(LevelNote, sideBySide(config.Text("setup.section_files"), config.Text("setup.files_legend")))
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
			title = sideBySide(title, source)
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
	out = append(out, renderResult(view.Files, results, style)...)
	return out
}

// renderResult is the result section: the counts, then the numbered items.
func renderResult(files []FileRecord, items []ReportLine, style reportStyle) []ReportLine {
	var out []ReportLine
	problems, tips := 0, 0
	for _, item := range items {
		if item.Level == LevelAction {
			tips++
		} else {
			problems++
		}
	}
	counts := map[FileOp]int{}
	for _, f := range files {
		counts[f.Op]++
	}
	fileText := fmt.Sprintf("%s +%d -%d ~%d", config.Text("setup.result_files"), counts[FileCreate], counts[FileDelete], counts[FileUpdate])
	var head string
	switch {
	case problems == 0 && tips == 0:
		head = config.Text("setup.result_all_good") + " · " + fileText
	default:
		head = config.Text("setup.result_counts", problems, tips) + " · " + fileText
	}
	level := LevelOK
	if problems > 0 {
		level = LevelWarning
	}
	out = append(out, ReportLine{Level: level, Text: config.Text("setup.section_result") + "  " + head})
	for i, item := range items {
		out = append(out, ReportLine{Level: LevelInfo})
		number := fmt.Sprintf("  %d. ", i+1)
		prefix := style.prefix(item.Level)
		indent := strings.Repeat(" ", runewidth.StringWidth(number)+runewidth.StringWidth(prefix))
		rows := strings.Split(item.Text, "\n")
		for j, row := range rows {
			switch {
			case j == 0:
				out = append(out, ReportLine{Level: item.Level, Text: number + prefix + row})
			case strings.HasPrefix(row, commandMark):
				// A command, indented once more so it reads as one.
				out = append(out, ReportLine{Level: LevelInfo, Text: indent + "  " + strings.TrimPrefix(row, commandMark)})
			default:
				out = append(out, ReportLine{Level: LevelInfo, Text: indent + row})
			}
		}
	}
	return out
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
				title = padRight(title, 10) + tildePath(base) + string(filepath.Separator)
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
			out = append(out, noteLine("    = "+tildePath(dir)+string(filepath.Separator), config.Text("setup.files_kept_count", kept[dir])))
		}
	}
	return out
}

func fileLine(f FileRecord, base string) string {
	symbol := map[FileOp]string{FileCreate: "+", FileDelete: "-", FileUpdate: "~", FileKeep: "="}[f.Op]
	path := tildePath(f.Path)
	if base != "" {
		if rel, err := filepath.Rel(base, f.Path); err == nil && !strings.HasPrefix(rel, "..") {
			path = filepath.ToSlash(rel)
		}
	}
	return noteLine("    "+symbol+" "+path, f.Note)
}

// noteLine puts note in a column after text.
func noteLine(text, note string) string {
	if note == "" {
		return text
	}
	return padRight(text, 56) + note
}

// sideBySide puts right at the right edge of the report after left.
func sideBySide(left, right string) string {
	gap := reportWidth - runewidth.StringWidth(left) - runewidth.StringWidth(right)
	if gap < 2 {
		gap = 2
	}
	return left + strings.Repeat(" ", gap) + right
}

// padRight pads text with spaces to width display columns, keeping two spaces after a longer one.
func padRight(text string, width int) string {
	w := runewidth.StringWidth(text)
	if w >= width {
		return text + "  "
	}
	return text + strings.Repeat(" ", width-w)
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

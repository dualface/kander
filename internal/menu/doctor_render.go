package menu

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

const (
	sectionFiles       = "files"
	sectionServices    = "services"
	sectionHost        = "host"
	sectionEnvironment = "environment"
	sectionAgents      = "agents"
)

var doctorSections = []string{sectionServices, sectionHost, sectionEnvironment, sectionAgents}

const reportWidth = 72

type doctorView struct {
	Source             SetupSource
	HostName, Language string
	ConfigPath         string
	ExpandKept         bool
}

type reportStyle struct {
	Symbols bool
}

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

func resultLabel(level string) string {
	switch level {
	case LevelError:
		return config.Text("setup.result_label_error")
	case LevelAction:
		return config.Text("setup.result_label_tip")
	}
	return config.Text("setup.result_label_warning")
}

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

const commandMark = "\t"

func commandRow(command string) string {
	return commandMark + command
}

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

func opWord(op FileOp) string {
	const width = len("create") + 2
	return string(op) + strings.Repeat(" ", width-len(op))
}

func noteText(note string) string {
	if note == "" {
		return ""
	}
	return config.Text("setup.note_paren", note)
}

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

func languageName(lang string) string {
	if slices.Contains(config.Languages, lang) {
		return config.Text("install.language_" + lang)
	}
	return config.Text("install.language_en")
}

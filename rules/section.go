package rules

import (
	"fmt"
	"regexp"
	"strings"
)

const boldHeadingLevel = 7

var sectionHeading = regexp.MustCompile(`^(?:(#{2,6})\s+(.+?)|\*\*(.+?)\*\*)\s*$`)

func Section(rulesDir, name, title string) (string, Source, error) {
	data, source, err := Installed(rulesDir, name)
	if err != nil {
		return "", "", err
	}
	text, err := SectionText(string(data), title)
	if err != nil {
		return "", "", fmt.Errorf("rules: %s: %w", name, err)
	}
	return text, source, nil
}

func SectionText(text, title string) (string, error) {
	var section strings.Builder
	level, fenced := 0, false
	for line := range strings.Lines(text) {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
		}
		if !fenced {
			lineLevel, lineTitle := headingOf(line)
			if level > 0 && lineLevel > 0 && lineLevel <= level {
				break
			}
			if level == 0 && lineLevel > 0 && lineTitle == title {
				level = lineLevel
			}
		}
		if level > 0 {
			section.WriteString(line)
		}
	}
	if level == 0 {
		return "", fmt.Errorf("no section %q", title)
	}
	return strings.TrimRight(section.String(), "\r\n") + "\n", nil
}

func headingOf(line string) (int, string) {
	match := sectionHeading.FindStringSubmatch(line)
	switch {
	case match == nil:
		return 0, ""
	case match[1] != "":
		return len(match[1]), match[2]
	default:
		return boldHeadingLevel, match[3]
	}
}

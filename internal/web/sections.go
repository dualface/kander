package web

import "strings"

type TaskSection struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	HTML  string `json:"html"`
}

type AcceptanceProgress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

var knownSectionKeys = map[string]bool{
	"GOAL":                true,
	"EXPECTED_OUTCOME":    true,
	"ACCEPTANCE_CRITERIA": true,
	"USER_DECISIONS":      true,
	"SUMMARY":             true,
	"THREAT_MODEL":        true,
	"OUT_OF_SCOPE":        true,
	"DISCUSSION":          true,
	"IMPLEMENTATION":      true,
	"REVIEWS":             true,
	"DECISIONS":           true,
	"CONTRACT_DECISIONS":  true,
	"CONFIRMATIONS":       true,
}

func parseFence(line string) (byte, int, string, bool) {
	spaces := 0
	for spaces < len(line) && spaces < 3 && line[spaces] == ' ' {
		spaces++
	}
	rest := line[spaces:]
	if len(rest) < 3 || (rest[0] != '`' && rest[0] != '~') {
		return 0, 0, "", false
	}
	ch := rest[0]
	count := 0
	for count < len(rest) && rest[count] == ch {
		count++
	}
	if count < 3 {
		return 0, 0, "", false
	}
	return ch, count, rest[count:], true
}

func updateFence(line string, fenceChar *byte, fenceLen *int) {
	ch, count, rest, ok := parseFence(line)
	if !ok {
		return
	}
	if *fenceChar == 0 {
		if ch == '`' && strings.ContainsRune(rest, '`') {
			return
		}
		*fenceChar = ch
		*fenceLen = count
		return
	}
	if ch == *fenceChar && count >= *fenceLen && strings.TrimSpace(rest) == "" {
		*fenceChar = 0
		*fenceLen = 0
	}
}

func parseTaskSections(text string) ([]TaskSection, AcceptanceProgress) {
	sections := []TaskSection{}
	var acceptance AcceptanceProgress
	var (
		hasSection bool
		title      string
		key        string
		bodyLines  []string
		fenceChar  byte
		fenceLen   int
	)
	flush := func() {
		if !hasSection {
			return
		}
		body := trimBlankEdgeLines(bodyLines)
		sections = append(sections, TaskSection{
			Key:   key,
			Title: title,
			HTML:  RenderMarkdown(body),
		})
		if key == "ACCEPTANCE_CRITERIA" {
			acceptance = countAcceptanceItems(bodyLines)
		}
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if fenceChar == 0 {
			if after, ok := strings.CutPrefix(line, "## "); ok {
				flush()
				hasSection = true
				title = strings.TrimSpace(after)
				if knownSectionKeys[title] {
					key = title
				} else {
					key = ""
				}
				bodyLines = nil
				continue
			}
			if strings.HasPrefix(line, "# ") {
				continue
			}
		}
		updateFence(line, &fenceChar, &fenceLen)
		if hasSection {
			bodyLines = append(bodyLines, line)
		}
	}
	flush()
	return sections, acceptance
}

func trimBlankEdgeLines(lines []string) string {
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	end := len(lines)
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return strings.Join(lines[start:end], "\n")
}

func countAcceptanceItems(lines []string) AcceptanceProgress {
	var progress AcceptanceProgress
	var (
		fenceChar byte
		fenceLen  int
	)
	for _, line := range lines {
		if fenceChar == 0 {
			switch {
			case strings.HasPrefix(line, "- [ ] "):
				progress.Total++
			case strings.HasPrefix(line, "- [x] "):
				progress.Done++
				progress.Total++
			}
		}
		updateFence(line, &fenceChar, &fenceLen)
	}
	return progress
}

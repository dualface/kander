package install

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var rulesEntryTokenRE = regexp.MustCompile(`[A-Za-z0-9._\-/\\~:]*KANDER-AGENTS\.md`)

func CleanRulesReferences(text, entry, baseDir string) (string, int) {
	spellings := entrySpellings(entry, baseDir)
	validKept := false
	keep := func(token string) bool {
		if !referenceResolves(token, spellings, entry, baseDir) || validKept {
			return false
		}
		validKept = true
		return true
	}
	return filterRulesReferences(text, keep, false)
}

func RemoveRulesReferences(text string) (string, int) {
	return filterRulesReferences(text, func(string) bool { return false }, true)
}

func filterRulesReferences(text string, keep func(token string) bool, pruneBlocks bool) (string, int) {
	trailingNewline := pruneBlocks && strings.HasSuffix(text, "\n")
	body := text
	if trailingNewline {
		body = strings.TrimSuffix(text, "\n")
	}
	lines := strings.Split(body, "\n")
	live, comments, _ := scanMarkdownLines(body)
	drop := make([]bool, len(lines))
	removed := 0
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(live[i])
		if trimmed == "" {
			continue
		}
		if trimmed == rulesReferenceBlockHeading {
			end := i + 1
			for end < len(lines) && !strings.HasPrefix(strings.TrimSpace(live[end]), "#") {
				end++
			}
			tokenLines, kept, other := 0, 0, 0
			for j := i + 1; j < end; j++ {
				if token, ok := firstEntryToken(live[j]); ok {
					tokenLines++
					if keep(token) {
						kept++
					} else {
						drop[j] = true
						removed++
					}
				} else if strings.TrimSpace(lines[j]) != "" {
					other++
				}
			}
			if tokenLines > 0 && kept == 0 {
				drop[i] = true
				if pruneBlocks && other == 0 {
					for j := i + 1; j < end; j++ {
						drop[j] = true
					}
				}
			}
			i = end - 1
			continue
		}
		if token, ok := loadCommandToken(trimmed); ok && !keep(token) {
			drop[i] = true
			removed++
		}
	}
	if removed == 0 {
		return text, 0
	}
	if pruneBlocks {
		for i := 1; i < len(lines); i++ {
			if !drop[i] || drop[i-1] || strings.TrimSpace(lines[i-1]) != "" {
				continue
			}
			j := i
			for j < len(lines) && drop[j] {
				j++
			}
			if j == len(lines) || strings.TrimSpace(lines[j]) == "" {
				drop[i-1] = true
			}
		}
	}
	if !pruneBlocks {
		var out strings.Builder
		for i, line := range lines {
			if drop[i] {
				continue
			}
			out.WriteString(line)
			if i < len(lines)-1 {
				out.WriteByte('\n')
			}
		}
		return out.String(), removed
	}
	keptLines := make([]string, 0, len(lines))
	for i, line := range lines {
		switch {
		case !drop[i]:
			keptLines = append(keptLines, line)
		case comments[i] != "":
			keptLines = append(keptLines, comments[i])
		}
	}
	out := strings.Join(keptLines, "\n")
	if trailingNewline && len(keptLines) > 0 {
		out += "\n"
	}
	return out, removed
}

func firstEntryToken(live string) (string, bool) {
	token := rulesEntryTokenRE.FindString(live)
	return token, isEntryPathToken(token)
}

func isEntryPathToken(s string) bool {
	if s == "" || !strings.HasSuffix(s, "KANDER-AGENTS.md") {
		return false
	}
	if !strings.ContainsAny(s, "/\\~") {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isPathChar(s[i]) {
			return false
		}
	}
	return true
}

func isPathChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.IndexByte("._-/\\~:", c) >= 0
}

func referenceResolves(ref string, spellings map[string]struct{}, entry, baseDir string) bool {
	if _, ok := spellings[ref]; ok {
		return true
	}
	if _, ok := spellings[filepath.ToSlash(ref)]; ok {
		return true
	}
	expanded := ref
	if strings.HasPrefix(ref, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			expanded = home + ref[1:]
		}
	}
	if !filepath.IsAbs(expanded) {
		expanded = filepath.Join(baseDir, expanded)
	}
	return sameResolvedFile(expanded, entry)
}

func filterFencedLines(lines []string) (live []string, fenced []bool) {
	live = make([]string, len(lines))
	fenced = make([]bool, len(lines))
	var fence byte
	inFence := false
	fenceLen := 0
	for i, active := range lines {
		stripped := strings.TrimLeft(active, " \t")
		if !inFence {
			if strings.HasPrefix(stripped, "```") || strings.HasPrefix(stripped, "~~~") {
				fence = stripped[0]
				inFence, fenced[i] = true, true
				fenceLen = len(stripped) - len(strings.TrimLeft(stripped, string(fence)))
				continue
			}
			live[i] = active
			continue
		}
		fenced[i] = true
		if len(stripped) >= fenceLen && stripped[0] == fence && len(stripped)-len(strings.TrimLeft(stripped, string(fence))) >= fenceLen {
			inFence, fenceLen = false, 0
		}
	}
	return live, fenced
}

func scanMarkdownLines(text string) (live, comments []string, fenced []bool) {
	dead := htmlCommentMask(text)
	lines := strings.Split(text, "\n")
	active := make([]string, len(lines))
	comments = make([]string, len(lines))
	pos := 0
	for i, line := range lines {
		var lb, cb strings.Builder
		for j := 0; j < len(line); j++ {
			if pos+j < len(dead) && dead[pos+j] {
				cb.WriteByte(line[j])
			} else {
				lb.WriteByte(line[j])
			}
		}
		pos += len(line) + 1
		comments[i] = strings.TrimSpace(cb.String())
		active[i] = lb.String()
	}
	live, fenced = filterFencedLines(active)
	return live, comments, fenced
}

func stripHTMLComments(text string) string {
	dead := htmlCommentMask(text)
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if !dead[i] {
			b.WriteByte(text[i])
		}
	}
	return b.String()
}

func liveLines(text string) []string {
	live, _, _ := scanMarkdownLines(text)
	return live
}

func stripCommentsAndFences(text string) string {
	lines := strings.Split(stripHTMLComments(text), "\n")
	live, fenced := filterFencedLines(lines)
	kept := make([]string, 0, len(live))
	for i, line := range live {
		if !fenced[i] {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func htmlCommentMask(text string) []bool {
	dead := make([]bool, len(text))
	for i := 0; i < len(text); {
		rel := strings.Index(text[i:], "<!--")
		if rel < 0 {
			break
		}
		start := i + rel
		end := strings.Index(text[start+4:], "-->")
		if end < 0 {
			for j := start; j < len(text); j++ {
				dead[j] = true
			}
			break
		}
		stop := start + 4 + end + 3
		for j := start; j < stop; j++ {
			dead[j] = true
		}
		i = stop
	}
	return dead
}

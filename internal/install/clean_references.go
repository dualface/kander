package install

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// rulesEntryTokenRE extracts a path token ending in KANDER-AGENTS.md. The character class is
// the same set isPathChar accepts, so a token never swallows surrounding prose.
var rulesEntryTokenRE = regexp.MustCompile(`[A-Za-z0-9._\-/\\~:]*KANDER-AGENTS\.md`)

// CleanRulesReferences removes invalid and duplicate Kander rules load commands from text and
// returns the result with the number of dropped lines. A load command is invalid when its path
// does not resolve to entry, such as the retired .kander/rules/KANDER-AGENTS.md of a project
// install. Load commands are only the forms Kander writes or equivalents: a whole-line
// `@<path>` claude-import, a `## Kander Rules Entry` block, and a whole-line bare path, each
// naming a KANDER-AGENTS.md path. Lines inside HTML comments and code fences, and prose
// mentioning the path among other words, are never touched.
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

// RemoveRulesReferences removes every Kander rules load command from text, whatever entry it
// names, and returns the result with the number of dropped load commands. It recognizes the
// same forms as CleanRulesReferences and also drops the `## Kander Rules Entry` heading and the
// blank lines of a block that held nothing else, plus the blank line Kander put before an
// appended block. Lines inside HTML comments and code fences stay, and comment text sharing a
// line with a load command is kept on that line.
func RemoveRulesReferences(text string) (string, int) {
	return filterRulesReferences(text, func(string) bool { return false }, true)
}

// filterRulesReferences scans text with scanMarkdownLines and drops every Kander load command
// rejected by keep. When pruneBlocks is true, empty block lines and separator blank lines are
// pruned and inline HTML comments sharing a dropped line are preserved.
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
			// The heading is part of the load-command block: once every load line in it is
			// gone, the leftover heading only announces an empty section.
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
		// An appended block was separated from the content above by one blank line; drop it when
		// the removed lines ran to the end of the file or up to another blank line.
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
	keptLines := make([]string, 0, len(lines))
	for i, line := range lines {
		switch {
		case !drop[i]:
			keptLines = append(keptLines, line)
		case pruneBlocks && comments[i] != "":
			// The load command shares its line with comment text the user wrote; only the
			// command goes.
			keptLines = append(keptLines, comments[i])
		}
	}
	out := strings.Join(keptLines, "\n")
	if trailingNewline && len(keptLines) > 0 {
		out += "\n"
	}
	return out, removed
}

// firstEntryToken extracts the first KANDER-AGENTS.md path token from a line's live text;
// it must carry a path separator or ~ so a bare filename mention never counts.
func firstEntryToken(live string) (string, bool) {
	token := rulesEntryTokenRE.FindString(live)
	return token, isEntryPathToken(token)
}

// isEntryPathToken reports whether s is a path reference to a KANDER-AGENTS.md file: the
// whole string is path characters, ends with the entry name, and names a location rather
// than the bare filename.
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
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("._-/\\~:", c) >= 0
}

// referenceResolves reports whether ref names the current rules entry, by exact accepted
// spelling or by resolving it on disk relative to the rules file directory.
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
	return sameResolved(expanded, entry)
}

// scanMarkdownLines scans text in one pass over HTML comments and fenced code blocks.
// live holds per-line active text with comment spans removed and fenced lines blanked out
// (1:1 indexed with lines); comments holds per-line trimmed HTML comment text; fenced marks
// every fence opening, body, and closing line so stripCommentsAndFences can omit them without
// fabricating blank-line paragraph breaks.
func scanMarkdownLines(text string) (live, comments []string, fenced []bool) {
	dead := htmlCommentMask(text)
	lines := strings.Split(text, "\n")
	live = make([]string, len(lines))
	comments = make([]string, len(lines))
	fenced = make([]bool, len(lines))
	var fence byte
	inFence := false
	fenceLen := 0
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
		active := lb.String()
		stripped := strings.TrimLeft(active, " \t")
		if !inFence {
			opened := false
			for _, marker := range []string{"```", "~~~"} {
				if strings.HasPrefix(stripped, marker) {
					fence = marker[0]
					inFence = true
					fenceLen = len(stripped) - len(strings.TrimLeft(stripped, string(fence)))
					opened = true
					break
				}
			}
			if opened {
				fenced[i] = true
				continue
			}
			live[i] = active
			continue
		}
		fenced[i] = true
		if len(stripped) >= 3 && stripped[0] == fence && stripped[1] == fence && stripped[2] == fence {
			closing := len(stripped) - len(strings.TrimLeft(stripped, string(fence)))
			if closing >= fenceLen {
				inFence = false
				fenceLen = 0
			}
		}
	}
	return live, comments, fenced
}

// liveLines returns the per-line text with HTML comment spans and code-fence contents
// blanked out, preserving 1:1 line indexing.
func liveLines(text string) []string {
	live, _, _ := scanMarkdownLines(text)
	return live
}

// stripCommentsAndFences removes HTML comments and omits fenced code block lines without
// introducing empty lines that would alter paragraph boundaries in candidateContext.
func stripCommentsAndFences(text string) string {
	live, _, fenced := scanMarkdownLines(text)
	kept := make([]string, 0, len(live))
	for i, line := range live {
		if !fenced[i] {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// htmlCommentMask marks every byte of text that lies inside an HTML comment, an unclosed
// comment running to the end.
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

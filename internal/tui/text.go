package tui

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

func runeDisplayWidth(r rune) int {
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Mc, r) {
		return 0
	}
	if w := runewidth.RuneWidth(r); w >= 0 {
		return w
	}
	return 1
}

func displayWidth(text string) int {
	width := 0
	for _, r := range text {
		width += runeDisplayWidth(r)
	}
	return width
}

func printableText(text string) string {
	var b strings.Builder
	for _, r := range text {
		if r != '\n' && (unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r)) {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func clipText(text string, width int) string {
	if width <= 0 {
		return ""
	}
	normalized := printableText(strings.ReplaceAll(strings.ReplaceAll(text, "\t", "    "), "\n", " "))
	if displayWidth(normalized) <= width {
		return normalized
	}
	suffix := "..."
	if width < 4 {
		suffix = strings.Repeat(".", width)
	}
	available, used := width-displayWidth(suffix), 0
	var b strings.Builder
	for _, r := range normalized {
		w := runeDisplayWidth(r)
		if used+w > available {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String() + suffix
}

func clipPath(path string, width int) string {
	if width <= 0 {
		return ""
	}
	if displayWidth(path) <= width {
		return path
	}
	const prefix = "..."
	if width <= len(prefix) {
		return clipText(path, width)
	}
	available, runes, used := width-len(prefix), []rune(path), 0
	start := len(runes)
	for start > 0 {
		w := runeDisplayWidth(runes[start-1])
		if used+w > available {
			break
		}
		start--
		used += w
	}
	return prefix + string(runes[start:])
}

func homePath(path string) string {
	if path == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	clean, home := filepath.Clean(path), filepath.Clean(home)
	if clean == home {
		return "~"
	}
	if rel, err := filepath.Rel(home, clean); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		return "~/" + filepath.ToSlash(rel)
	}
	return path
}

func wrapText(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	var result []string
	for source := range strings.SplitSeq(printableText(strings.ReplaceAll(text, "\t", "    ")), "\n") {
		if source == "" {
			result = append(result, "")
			continue
		}
		var current strings.Builder
		currentWidth := 0
		for _, r := range source {
			w := runeDisplayWidth(r)
			if current.Len() > 0 && currentWidth+w > width {
				result = append(result, current.String())
				current.Reset()
				currentWidth = 0
			}
			current.WriteRune(r)
			currentWidth += w
		}
		result = append(result, current.String())
	}
	if len(result) == 0 {
		return []string{""}
	}
	return result
}

func hasDigitPrefix(value string, n int) bool {
	if len(value) <= n+1 || value[n] != '-' {
		return false
	}
	for i := range n {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

func compactTime(value string) string {
	if hasDigitPrefix(value, 4) {
		return value[5:]
	}
	return value
}

func compactGroup(value string) string {
	if hasDigitPrefix(value, 8) {
		return value[9:]
	}
	return value
}

func taskMatches(task Task, keyword string) bool {
	needle := strings.ToLower(strings.TrimSpace(keyword))
	if needle == "" {
		return true
	}
	return strings.Contains(strings.ToLower(strings.Join([]string{task.Title, task.TaskID, task.TaskGroup, task.Type, task.Owner, task.State}, " ")), needle)
}

func lineMatchIndexes(lines []string, keyword string) []int {
	needle := strings.ToLower(strings.TrimSpace(keyword))
	if needle == "" {
		return nil
	}
	var out []int
	for i, line := range lines {
		if strings.Contains(strings.ToLower(line), needle) {
			out = append(out, i)
		}
	}
	return out
}

func matchSpans(text, keyword string) [][2]int {
	needle := strings.ToLower(strings.TrimSpace(keyword))
	if needle == "" {
		return nil
	}
	folded := strings.ToLower(text)
	if len(folded) != len(text) {
		if strings.Contains(folded, needle) {
			return [][2]int{{0, len(text)}}
		}
		return nil
	}
	var spans [][2]int
	for start := 0; ; {
		index := strings.Index(folded[start:], needle)
		if index < 0 {
			return spans
		}
		index += start
		spans = append(spans, [2]int{index, index + len(needle)})
		start = index + len(needle)
	}
}

func displayColumnToCharIndex(text string, displayCol int) int {
	if displayCol <= 0 {
		return 0
	}
	used, index := 0, 0
	for _, r := range text {
		w := runeDisplayWidth(r)
		if used+w > displayCol {
			break
		}
		used += w
		index++
	}
	return index
}

func sliceRunes(text string, start, end int) string {
	runes := []rune(text)
	start, end = min(max(start, 0), len(runes)), min(max(end, 0), len(runes))
	if start > end {
		return ""
	}
	return string(runes[start:end])
}

func runeCount(text string) int { return utf8.RuneCountInString(text) }

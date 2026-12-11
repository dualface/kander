package launch

import (
	"regexp"
	"strings"
	"unicode"
)

// screenBorder is one vertical border character that a terminal UI draws at
// the start or end of a row inside a box, such as a startup dialog.
const screenBorder = `[│┃║╎╏┆┇┊┋]`

// screenBreak matches one soft wrap: optional trailing blanks and border of
// a row, the line break, and optional border and indentation of the next row.
const screenBreak = `[^\S\n]*` + screenBorder + `?[^\S\n]*\n[^\S\n]*` + screenBorder + `?[^\S\n]*`

var screenBreakPattern = regexp.MustCompile(screenBreak)

// wrapTolerantPattern returns a regular expression that matches literal as
// a terminal shows it in a narrow pane. Unwrapped text still matches only
// the exact literal. A blank run of the literal may instead be one soft
// wrap, and any two adjacent nonblank characters may be split by one soft
// wrap: a long word wraps in the middle. Text between the characters of the
// literal never matches, so other screen content cannot complete it.
func wrapTolerantPattern(literal string) string {
	var pattern strings.Builder
	var blank strings.Builder
	previous := false
	flushBlank := func() {
		pattern.WriteString(`(?:` + regexp.QuoteMeta(blank.String()) + `|` + screenBreak + `)`)
		blank.Reset()
	}
	for _, r := range literal {
		if unicode.IsSpace(r) {
			blank.WriteRune(r)
			continue
		}
		switch {
		case blank.Len() > 0:
			flushBlank()
		case previous:
			pattern.WriteString(`(?:` + screenBreak + `)?`)
		}
		pattern.WriteString(regexp.QuoteMeta(string(r)))
		previous = true
	}
	if blank.Len() > 0 {
		flushBlank()
	}
	return pattern.String()
}

// screenText removes soft wraps and blanks from matched screen text, so the
// same text matched at another pane width compares equal.
func screenText(matched string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, screenBreakPattern.ReplaceAllString(matched, ""))
}

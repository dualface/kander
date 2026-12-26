package issue

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// sanitizeMaxLength bounds every diagnostic that reaches the user.
const sanitizeMaxLength = 300

var (
	ansiPattern = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")
	// Token shapes recognized for defense in depth; credentials must never
	// reach a diagnostic even when a tool meant to mask them does not.
	tokenPatterns = []*regexp.Regexp{
		regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{16,}`),
		regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
		regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{12,}`),
		regexp.MustCompile(`(?i)(token|password|passwd|secret|authorization)(\s*[:=]\s*)\S+`),
	}
)

// truncationMarker ends a diagnostic that was cut short.
const truncationMarker = "..."

// Sanitize turns arbitrary tool output into one bounded diagnostic line: it
// drops ANSI escapes and control characters, collapses whitespace, redacts
// token-shaped strings, and truncates the result. The bound covers the text
// before the truncation marker.
func Sanitize(text string) string {
	line := sanitizeLine(text)
	if len(line) <= sanitizeMaxLength {
		return line
	}
	return prefixUTF8(line, sanitizeMaxLength) + truncationMarker
}

// SanitizeWithin cleans text like Sanitize and keeps the whole result,
// truncation marker included, within limit bytes. limit must leave room for
// a space and the marker.
func SanitizeWithin(text string, limit int) string {
	line := sanitizeLine(text)
	if len(line) <= limit {
		return line
	}
	room := limit - len(truncationMarker)
	bounded := prefixUTF8(line, room) + truncationMarker
	if redact(bounded) != bounded {
		// The marker completed a token shape, so the next pass over this
		// result would redact the marker away with it: set it apart.
		bounded = prefixUTF8(line, room-1) + " " + truncationMarker
	}
	return bounded
}

func sanitizeLine(text string) string {
	cleaned := ansiPattern.ReplaceAllString(text, "")
	var builder strings.Builder
	for _, char := range cleaned {
		switch {
		case char == '\n' || char == '\r' || char == '\t':
			builder.WriteByte(' ')
		case unicode.IsPrint(char):
			builder.WriteRune(char)
		}
	}
	return redact(strings.Join(strings.Fields(builder.String()), " "))
}

// prefixUTF8 keeps at most limit bytes of a longer valid UTF-8 string without
// splitting a character.
func prefixUTF8(text string, limit int) string {
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// redact replaces token-shaped substrings with a placeholder.
func redact(text string) string {
	redacted := text
	for _, pattern := range tokenPatterns {
		redacted = pattern.ReplaceAllString(redacted, "[REDACTED]")
	}
	return redacted
}

// RedactText removes terminal controls and token-shaped secrets while keeping
// line feeds and tabs for private diagnostics.
func RedactText(text string) string { return redact(SanitizeRemoteText(text)) }

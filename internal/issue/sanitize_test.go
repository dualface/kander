package issue

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeStripsTerminalControlSequences(t *testing.T) {
	input := "\x1b[31mremote\x1b[0m failed\r\nsecond line\ttabbed"
	got := Sanitize(input)
	if strings.ContainsAny(got, "\x1b\r\n\t") {
		t.Fatalf("control characters survived sanitizing: %q", got)
	}
	if got != "remote failed second line tabbed" {
		t.Fatalf("got %q", got)
	}
}

func TestSanitizeRedactsTokens(t *testing.T) {
	tests := []string{
		"authentication failed for gho_abcdefghijklmnopqrstuvwxyz012345",
		"github_pat_11ABCDEFG0abcdefghijklmnopqrstuvwxyz012345",
		"Authorization: Bearer abcdefghijklmnopqrstuvwxyz",
		"Token: gho_abcdefghijklmnopqrstuvwxyz012345",
	}
	for _, input := range tests {
		got := Sanitize(input)
		if !strings.Contains(got, "[REDACTED]") {
			t.Fatalf("token not redacted: %q -> %q", input, got)
		}
		if strings.Contains(got, "gho_abcdefghijklmnopqrstuvwxyz012345") || strings.Contains(got, "abcdefghijklmnopqrstuvwxyz") {
			t.Fatalf("token survived: %q -> %q", input, got)
		}
	}
}

func TestSanitizeBoundsLength(t *testing.T) {
	got := Sanitize(strings.Repeat("x", 1000))
	if len(got) != sanitizeMaxLength+len("...") {
		t.Fatalf("length=%d want %d", len(got), sanitizeMaxLength+len("..."))
	}
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("missing truncation marker: %q", got)
	}
}

func TestSanitizeTruncatesOnRuneBoundary(t *testing.T) {
	got := Sanitize("a" + strings.Repeat("界", 200))
	body, marked := strings.CutSuffix(got, "...")
	if !utf8.ValidString(got) || !marked || len(body) > sanitizeMaxLength {
		t.Fatalf("truncated: %d bytes %q", len(got), got)
	}
}

func TestSanitizeWithinKeepsMarkerInsideLimit(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"\x1b[31mshort\x1b[0m\nline", "short line"},
		{"abcdefghij", "abcdefghij"},
		{"abcdefghijk", "abcdefg..."},
		{"ab界界界界", "ab界..."},
	} {
		if got := SanitizeWithin(tc.text, 10); got != tc.want {
			t.Fatalf("SanitizeWithin(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestSanitizeWithinMarkerSurvivesAnotherPass(t *testing.T) {
	// "bearer example123..." would be long enough to redact, marker and all.
	got := SanitizeWithin("bearer example123 and more", 20)
	if got != "bearer example12 ..." || SanitizeWithin(got, 20) != got {
		t.Fatalf("got %q, second pass %q", got, SanitizeWithin(got, 20))
	}
}

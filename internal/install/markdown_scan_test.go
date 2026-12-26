package install

import (
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestStripCommentsAndFencesJoinsAcrossMultilineHTMLComment(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "KANDER-AGENTS.md")
	baseDir := t.TempDir()
	text := "Do not <!--\nignored comment\n-->use " + entry + "\n"
	got := stripCommentsAndFences(text)
	testassert.Eq(t, got, "Do not use "+entry+"\n", "multiline comment merged")
	testassert.False(t, entryReferencePresent(text, entry, baseDir), "negated phrase across multiline HTML comment must not count as active reference")

	claudeText := "Do not <!--\nignored comment\n-->use this:\n@" + entry + "\n"
	testassert.False(t, (claudeImport{}).Present(claudeText, entry, baseDir), "claude import negated across multiline HTML comment must not count as active")

	lines := liveLines(text)
	testassert.Eq(t, len(lines), 4, "liveLines preserves physical line indexing")
	testassert.Eq(t, lines[0], "Do not ", "line 0 keeps pre-comment text")
	testassert.Eq(t, lines[1], "", "line 1 inside comment is blanked")
	testassert.Eq(t, lines[2], "use "+entry, "line 2 keeps post-comment text")
}

func TestCleanRulesReferencesPreservesPrecedingNewlineAtEOFWithoutTrailingNewline(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "KANDER-AGENTS.md")
	baseDir := t.TempDir()
	text := "keep this line\n@.kander/rules/KANDER-AGENTS.md"
	cleaned, removed := CleanRulesReferences(text, entry, baseDir)
	testassert.Eq(t, removed, 1, "removed count")
	testassert.Eq(t, cleaned, "keep this line\n", "preceding line terminator preserved")

	withNewline := "keep this line\n@.kander/rules/KANDER-AGENTS.md\n"
	cleaned2, removed2 := CleanRulesReferences(withNewline, entry, baseDir)
	testassert.Eq(t, removed2, 1, "removed count with trailing newline")
	testassert.Eq(t, cleaned2, "keep this line\n", "trailing newline preserved")
}

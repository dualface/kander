package rules

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSectionText(t *testing.T) {
	text := "# T\n\n## A\n\none\n\n```sh\n## B\n```\n\n### Sub\n\ntwo\n\n**Bold**\n\nthree\n\n**Other**\n\nfour\n\n## B\n\nfive\n"
	for title, want := range map[string]string{
		"A":     "## A\n\none\n\n```sh\n## B\n```\n\n### Sub\n\ntwo\n\n**Bold**\n\nthree\n\n**Other**\n\nfour\n",
		"Sub":   "### Sub\n\ntwo\n\n**Bold**\n\nthree\n\n**Other**\n\nfour\n",
		"Bold":  "**Bold**\n\nthree\n",
		"Other": "**Other**\n\nfour\n",
		"B":     "## B\n\nfive\n",
	} {
		if got, err := SectionText(text, title); err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", title, got, err, want)
		}
	}
	if _, err := SectionText(text, "Missing"); err == nil {
		t.Error("a missing section must be an error")
	}
}

func TestSectionPrefersTheInstalledCopy(t *testing.T) {
	dir := t.TempDir()
	const name, title = "KANDER-REVIEW-RULES.md", "Review Stages"
	embedded, source, err := Section(dir, name, title)
	if err != nil || source != SourceEmbedded || embedded == "" {
		t.Fatalf("embedded section = %q, %s, %v", embedded, source, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("# R\n\n## Review Stages\n\nlocal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	installed, source, err := Section(dir, name, title)
	if err != nil || source != SourceInstalled || installed != "## Review Stages\n\nlocal\n" {
		t.Fatalf("installed section = %q, %s, %v", installed, source, err)
	}
}

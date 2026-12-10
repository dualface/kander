package install

import (
	"os"
	"path/filepath"
	"testing"
)

// A CLAUDE.md directory exists for os.Lstat, so Claude does not fall back to AGENTS.md; the
// commit tree check of kander start judges the same layout the same way.
func TestProjectRulesFallbackKeepsAClaudeMdDirectory(t *testing.T) {
	project, _ := projectFixture(t)
	if err := os.Mkdir(filepath.Join(project.Root, "CLAUDE.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, falls, err := projectRulesFallback("claude", project, nil); err != nil || falls {
		t.Fatalf("falls=%v err=%v, want no fallback", falls, err)
	}
	if err := os.Remove(filepath.Join(project.Root, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if _, falls, err := projectRulesFallback("claude", project, nil); err != nil || !falls {
		t.Fatalf("falls=%v err=%v, want the fallback without CLAUDE.md", falls, err)
	}
}

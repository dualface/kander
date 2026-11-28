//go:build unix

package menu

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Doctor repair must name every rule file it rewrote from the embedded copy, and stay
// silent once the installed set converges. The config pins language=en so the asserted
// text does not depend on the environment locale.
func TestDoctorReportsRewrittenRuleFiles(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	// The first doctor run installs the embedded rules and reports every write.
	code, _, out := h.run("doctor")
	if code != 0 {
		t.Fatalf("doctor=%d %s", code, out)
	}
	if !strings.Contains(out, "rewrote rule file from the embedded copy: KANDER-AGENTS.md") {
		t.Fatalf("missing rewrite report: %s", out)
	}
	// A converged install reports nothing and rewrites nothing.
	code, _, out = h.run("doctor")
	if code != 0 {
		t.Fatalf("doctor=%d %s", code, out)
	}
	if strings.Contains(out, "embedded copy") {
		t.Fatalf("unexpected rewrite report on converged rules: %s", out)
	}
	// A deleted rule file is restored and reported by name.
	removed := filepath.Join(h.home, ".agents", "kander", "KANDER-CODE-RULES.md")
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	code, _, out = h.run("doctor")
	if code != 0 {
		t.Fatalf("doctor=%d %s", code, out)
	}
	if !strings.Contains(out, "rewrote rule file from the embedded copy: KANDER-CODE-RULES.md") {
		t.Fatalf("missing rewrite report for restored file: %s", out)
	}
	if strings.Contains(out, "rule file is missing") {
		t.Fatalf("restored file still reported missing: %s", out)
	}
}

// Doctor repair extracts and restores leader documents inside ~/.agents/kander/leader/
// and never writes into ~/.agents/skills/ or ~/.claude/skills/.
func TestDoctorRestoresLeaderDocsInRulesRootAndNeverWritesAgentSkillDirs(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	if err := os.MkdirAll(filepath.Join(h.home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, out := h.run("doctor"); code != 0 {
		t.Fatalf("doctor=%d %s", code, out)
	}
	leader := filepath.Join(h.home, ".agents", "kander", "leader", "leader.md")
	handover := filepath.Join(h.home, ".agents", "kander", "leader", "references", "handover.md")
	for _, file := range []string{leader, handover} {
		if _, err := os.Stat(file); err != nil {
			t.Fatalf("doctor did not extract %s: %v", file, err)
		}
	}
	for _, forbidden := range []string{
		filepath.Join(h.home, ".agents", "skills"),
		filepath.Join(h.home, ".claude", "skills"),
	} {
		if _, err := os.Lstat(forbidden); !os.IsNotExist(err) {
			t.Fatalf("doctor created retired skill dir %s: %v", forbidden, err)
		}
	}
	want, err := os.ReadFile(handover)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(handover); err != nil {
		t.Fatal(err)
	}
	if code, _, out := h.run("doctor"); code != 0 {
		t.Fatalf("doctor=%d %s", code, out)
	}
	if got, err := os.ReadFile(handover); err != nil || string(got) != string(want) {
		t.Fatalf("doctor did not restore %s: %v", handover, err)
	}
}

func TestDoctorNeverWritesThroughLinkedClaudeSkills(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	linked := filepath.Join(h.home, ".claude", "skills")
	if err := os.MkdirAll(filepath.Dir(linked), 0o755); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := os.Symlink(target, linked); err != nil {
		t.Fatal(err)
	}
	code, _, out := h.run("doctor")
	if code != 0 {
		t.Fatalf("doctor=%d: %s", code, out)
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatalf("doctor wrote through the linked parent: %v, %v", entries, err)
	}
}

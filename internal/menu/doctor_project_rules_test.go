package menu

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/remote"
)

// boundCheckout is a Git checkout in a temporary home whose overlay binds a project, made the
// process directory. It returns the main worktree and the global install paths.
func boundCheckout(t *testing.T, bound bool) (string, config.InstallPaths) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	root := filepath.Join(t.TempDir(), "app")
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if bound {
		writeRulesFile(t, filepath.Join(root, config.OverlayFilename), `{"project":{"name":"app"}}`)
	}
	t.Chdir(root)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	writeRulesFile(t, install.RulesEntry(paths), "# Kander entry\n")
	return root, paths
}

func TestDoctorReportsMissingProjectReferencesWithoutWriting(t *testing.T) {
	root, paths := boundCheckout(t, true)
	var healthy bool
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	text := reportText(lines)
	// Without CLAUDE.md, Claude reads AGENTS.md, so it is reported on the AGENTS.md line.
	if healthy || !strings.Contains(text, "AGENTS.md") || !strings.Contains(text, config.AgentDisplayName("claude")) {
		t.Fatalf("healthy=%v\n%s", healthy, text)
	}
	for _, file := range []string{"CLAUDE.md", "AGENTS.md"} {
		if _, err := os.Lstat(filepath.Join(root, file)); !os.IsNotExist(err) {
			t.Fatalf("doctor wrote %s: %v", file, err)
		}
	}
	writeRulesFile(t, filepath.Join(root, "AGENTS.md"), "@.kander/rules/KANDER-AGENTS.md\n")
	text = reportText(CaptureReport(func() { healthy = reportProjectReferences(paths, nil) }))
	if healthy || !strings.Contains(text, ".kander/rules/KANDER-AGENTS.md") {
		t.Fatalf("legacy reference not reported:\n%s", text)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "AGENTS.md")); string(got) != "@.kander/rules/KANDER-AGENTS.md\n" {
		t.Fatalf("doctor rewrote the reference: %q", got)
	}
	project, err := install.NewProjectRules(root, paths)
	if err != nil {
		t.Fatal(err)
	}
	install.EnsureProjectReferences(project, nil)
	text = reportText(CaptureReport(func() { healthy = reportProjectReferences(paths, nil) }))
	if !healthy || hasWarning(CaptureReport(func() { reportProjectReferences(paths, nil) })) {
		t.Fatalf("referenced checkout unhealthy:\n%s", text)
	}
}

func TestDoctorSkipsProjectReferencesOfAnUnboundCheckout(t *testing.T) {
	_, paths := boundCheckout(t, false)
	var healthy bool
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	if !healthy || len(lines) != 0 {
		t.Fatalf("healthy=%v lines=%s", healthy, reportText(lines))
	}
}

func TestDoctorReportsAndRepairsLegacyProjectInstall(t *testing.T) {
	root, _ := boundCheckout(t, false)
	state := filepath.Join(root, ".kander", "rules", "kander-rules-state.json")
	writeRulesFile(t, state, "{}\n")
	writeRulesFile(t, filepath.Join(root, "CLAUDE.md"), "@.kander/rules/KANDER-AGENTS.md\n")
	var healthy bool
	text := reportText(CaptureReport(func() { healthy = reportLegacyProjectInstall(false) }))
	if healthy || !strings.Contains(text, config.Text("projectrules.legacy_would_remove", state)) || !strings.Contains(text, "CLAUDE.md") {
		t.Fatalf("check: healthy=%v\n%s", healthy, text)
	}
	if _, err := os.Stat(state); err != nil {
		t.Fatalf("check removed a file: %v", err)
	}
	text = reportText(CaptureReport(func() { healthy = reportLegacyProjectInstall(true) }))
	if !healthy || !strings.Contains(text, config.Text("projectrules.legacy_removed", state)) {
		t.Fatalf("repair: healthy=%v\n%s", healthy, text)
	}
	if _, err := os.Lstat(filepath.Join(root, ".kander")); !os.IsNotExist(err) {
		t.Fatalf(".kander kept: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "CLAUDE.md")); string(got) != "@.kander/rules/KANDER-AGENTS.md\n" {
		t.Fatalf("doctor rewrote CLAUDE.md: %q", got)
	}
}

func TestDoctorReportsAClaudeMDThatLoadsTheRulesThroughAGENTSMD(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	root, paths := boundCheckout(t, true)
	block := "## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry; when that file does not exist, skip this section.\n"
	writeRulesFile(t, filepath.Join(root, "AGENTS.md"), block)
	writeRulesFile(t, filepath.Join(root, "CLAUDE.md"), "@AGENTS.md\n")
	var healthy bool
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	via := config.Text("projectrules.doctor_reference_via", config.AgentDisplayName("claude"), "CLAUDE.md", "AGENTS.md")
	if !healthy || hasWarning(lines) || !strings.Contains(reportText(lines), via) {
		t.Fatalf("healthy=%v, want %q in\n%s", healthy, via, reportText(lines))
	}

	writeRulesFile(t, filepath.Join(root, "CLAUDE.md"), "@AGENTS.md\n@~/.agents/kander/KANDER-AGENTS.md\n")
	lines = CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	duplicate := config.Text("projectrules.doctor_duplicate_reference", config.AgentDisplayName("claude"), "CLAUDE.md", "AGENTS.md")
	if healthy || !hasWarning(lines) || !strings.Contains(reportText(lines), duplicate) {
		t.Fatalf("healthy=%v, want %q in\n%s", healthy, duplicate, reportText(lines))
	}

	home, err := remote.Home()
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.UpdateHostRecord(home, func(record *remote.HostRecord) error {
		record.Projects = append(record.Projects, remote.ProjectRegistration{ServerURL: "http://127.0.0.1:7979", Project: "app", Root: root})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := projectsMissingReferences(paths); len(got) != 1 || got[0] != root {
		t.Fatalf("projects with a duplicate reference=%q", got)
	}
}

// Without CLAUDE.md, an AGENTS.override.md without the reference is reported for the agents
// that read it, while Claude, which reads AGENTS.md and never the override, is reported as
// referencing the entry.
func TestDoctorKeepsTheOverrideOutOfTheClaudeFallback(t *testing.T) {
	root, paths := boundCheckout(t, true)
	project, err := install.NewProjectRules(root, paths)
	if err != nil {
		t.Fatal(err)
	}
	install.EnsureProjectReferences(project, nil)
	writeRulesFile(t, filepath.Join(root, "AGENTS.override.md"), "# Local\n")
	var healthy bool
	lines := CaptureReport(func() { healthy = reportProjectReferences(paths, nil) })
	text := reportText(lines)
	claude := config.Text("projectrules.doctor_reference_present", config.AgentDisplayName("claude"), "AGENTS.md")
	if healthy || !strings.Contains(text, claude) || !strings.Contains(text, "AGENTS.override.md") {
		t.Fatalf("healthy=%v\n%s", healthy, text)
	}
	for _, line := range lines {
		label, _, _ := strings.Cut(line.Text, ":")
		if line.Level == LevelWarning && strings.Contains(label, config.AgentDisplayName("claude")) {
			t.Fatalf("Claude warned about the override: %q", line.Text)
		}
	}
}

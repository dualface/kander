//go:build unix

package menu

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// doctorInRepo runs a direct doctor from a fresh Git checkout, optionally with a project
// overlay that does not load, and returns what it showed while it ran.
func doctorInRepo(t *testing.T, overlay string) (doctorOutcome, []ReportLine) {
	t.Helper()
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	repo := filepath.Join(h.root, "repo")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if overlay != "" {
		if err := os.WriteFile(filepath.Join(repo, ".kander-config.json"), []byte(overlay), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(repo)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
	shown := &recordReport{}
	outcome := runDoctor(directDoctorRun(TerminalTools{}, pathKanderBinaries(), false), reportStyle{}, shown.show)
	if !slices.Equal(shown.lines, outcome.Report) {
		t.Fatalf("the shown lines differ from the report")
	}
	return outcome, shown.lines
}

// A whole doctor run shows every section title at most once, in report order.
func TestDoctorRunShowsEachSectionOnce(t *testing.T) {
	_, shown := doctorInRepo(t, "")
	assertSectionsOnceInOrder(t, shown)
	for _, key := range []string{"setup.section_services", "setup.section_environment", "setup.section_agents", "setup.section_files"} {
		if !slices.Contains(sectionTitles(shown), key) {
			t.Fatalf("no %s:\n%s", key, reportText(shown))
		}
	}
}

// When the configuration does not load after the install steps, doctor still shows the
// environment and the agents once each, warns twice as before, and skips the checks that
// need the configuration.
func TestDoctorRunWithAConfigurationThatDoesNotLoad(t *testing.T) {
	outcome, shown := doctorInRepo(t, "{broken")
	if outcome.Healthy {
		t.Fatal("doctor is healthy with a configuration that does not load")
	}
	assertSectionsOnceInOrder(t, shown)
	if !slices.Contains(sectionTitles(shown), "setup.section_agents") {
		t.Fatalf("the agents are missing:\n%s", reportText(shown))
	}
	warnings := 0
	for _, line := range outcome.Checks {
		if line.Level == LevelWarning && strings.Contains(line.Text, ".kander-config.json") {
			warnings++
		}
		if strings.HasPrefix(line.Text, config.Text("setup.config_label")) {
			t.Fatalf("doctor checked the configuration file it could not load: %q", line.Text)
		}
	}
	if warnings != 2 {
		t.Fatalf("%d load warnings:\n%s", warnings, reportText(outcome.Checks))
	}
}

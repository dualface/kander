//go:build unix

package menu

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
)

func runDoctorJSON(t *testing.T) (int, string, string) {
	t.Helper()
	preserveBoundLanguage(t)
	return commandtest.Capture(func() int { return commandtest.Run(NewDoctorCommand(), "--json") })
}

// modifiedRulesFixture installs the embedded rules into the temp home through one doctor run,
// then rewrites one file so the next inspection reports it modified.
func modifiedRulesFixture(t *testing.T, h *harness) (paths config.InstallPaths, file string) {
	t.Helper()
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	CaptureReport(func() { printDoctorWithTools(TerminalTools{}, false) })
	paths, err := config.CurrentInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(paths.RulesDir, "KANDER-CODE-RULES.md")
	if err := os.WriteFile(file, []byte("edited locally\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return paths, file
}

func ruleBackups(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var backups []string
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".backup-") {
			backups = append(backups, entry.Name())
		}
	}
	return backups
}

// A locally modified rule file is no longer something doctor --json refuses over: the real
// confirmation check gives the same answer with and without it, and the run backs the file up and
// replaces it. Only the probed terminal tools are fixed (tmux available) and the PATH inventory
// holds one kander, so no other question applies.
func TestDoctorJSONBacksUpAModifiedRuleFileWithoutRefusing(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/usr/local/bin/kander", Version: "dev"}})
	tools := TerminalTools{Tmux: TerminalTool{Path: "/usr/bin/tmux"}}
	CaptureReport(func() { printDoctorWithTools(tools, false) })
	paths, err := config.CurrentInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	clean := doctorConfirmations(tools, pathKanderBinaries())
	file := filepath.Join(paths.RulesDir, "KANDER-CODE-RULES.md")
	if err := os.WriteFile(file, []byte("edited locally\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	modified := doctorConfirmations(tools, pathKanderBinaries())
	if !slices.Equal(clean, modified) {
		t.Fatalf("a modified rule file changes the confirmations: %v -> %v", clean, modified)
	}
	if len(modified) != 0 {
		t.Fatalf("the fixture still has questions: %v", modified)
	}
	old := confirmationsOf
	confirmationsOf = func(_ TerminalTools, binaries []install.PathKanderBinary) []string {
		return doctorConfirmations(tools, binaries)
	}
	t.Cleanup(func() { confirmationsOf = old })
	code, stdout, stderr := runDoctorJSON(t)
	if code == 2 || strings.Contains(stderr, command.CodeInteractive) {
		t.Fatalf("doctor --json refused: code=%d stderr=%q", code, stderr)
	}
	backups := ruleBackups(t, paths.RulesDir)
	if len(backups) != 1 {
		t.Fatalf("backups=%v", backups)
	}
	if data, err := os.ReadFile(filepath.Join(paths.RulesDir, backups[0])); err != nil || string(data) != "edited locally\n" {
		t.Fatalf("backup=%q %v", data, err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) == "edited locally\n" {
		t.Fatalf("the modified rule file was not replaced: %q %v", data, err)
	}
	var result struct {
		Files []FileRecord `json:"files"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range result.Files {
		found = found || (f.Op == FileCreate && strings.HasSuffix(f.Path, backups[0]))
	}
	if !found {
		t.Fatalf("files misses the backup: %+v", result.Files)
	}
}

// With nothing to ask, doctor --json still repairs and reports as before.
func TestDoctorJSONRunsWhenNothingNeedsAConfirmation(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	old := confirmationsOf
	confirmationsOf = func(TerminalTools, []install.PathKanderBinary) []string { return nil }
	t.Cleanup(func() { confirmationsOf = old })
	code, stdout, stderr := runDoctorJSON(t)
	if (code != 0 && code != 1) || stderr != "" || !strings.Contains(stdout, `"lines"`) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

// Two kander executables of one version on PATH make an interactive doctor ask which to keep, so
// doctor --json refuses before it repairs.
func TestDoctorJSONRefusesBeforeAnyRepairWhenPathHoldsTwoCopies(t *testing.T) {
	h := newHarness(t)
	paths, _ := modifiedRulesFixture(t, h)
	missing := filepath.Join(paths.RulesDir, "KANDER-GIT-RULES.md")
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	stubRunningVersion(t, "1.0.0")
	binaries := []install.PathKanderBinary{{Path: "/usr/local/bin/kander", Version: "1.0.0"}, {Path: "/opt/kander/bin/kander", Version: "1.0.0"}}
	stubKanderInventory(t, binaries)
	// The machine's agents and tools are left out: only the PATH question decides here.
	old := confirmationsOf
	confirmationsOf = func(_ TerminalTools, found []install.PathKanderBinary) []string {
		if pathCleanupOffered(found) {
			return []string{"path"}
		}
		return nil
	}
	t.Cleanup(func() { confirmationsOf = old })
	code, stdout, stderr := runDoctorJSON(t)
	if code != 2 || stdout != "" || !strings.Contains(stderr, command.CodeInteractive) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("a repair ran before the refusal: %v", err)
	}
	confirmationsOf = old
	reasons := doctorConfirmations(TerminalTools{}, binaries)
	want := config.Text("menu.doctor_confirm_path_cleanup", 2)
	found := false
	for _, reason := range reasons {
		found = found || reason == want
	}
	if !found {
		t.Fatalf("the precheck misses the PATH cleanup question: %v", reasons)
	}
}

// A running binary older than one on PATH gets the version diagnostic before any step: a modified
// rule file stays as it is.
func TestDoctorJSONReportsTheVersionGuardBeforeAskingAnything(t *testing.T) {
	h := newHarness(t)
	_, file := modifiedRulesFixture(t, h)
	stubRunningVersion(t, "1.0.0")
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/opt/kander/bin/kander", Version: "2.0.0"}})
	code, stdout, stderr := runDoctorJSON(t)
	if code != 1 || stderr != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	var result struct {
		Healthy bool `json:"healthy"`
		Lines   []struct {
			Message string `json:"message"`
		} `json:"lines"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || result.Healthy {
		t.Fatalf("stdout=%q %v", stdout, err)
	}
	text := ""
	for _, line := range result.Lines {
		text += line.Message + "\n"
	}
	if !strings.Contains(text, "/opt/kander/bin/kander") || !strings.Contains(text, "2.0.0") {
		t.Fatalf("the version diagnostic is missing: %s", text)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "edited locally\n" {
		t.Fatalf("the modified file changed: %q %v", data, err)
	}
}

// The questions about the PATH executables are decided by one set of conditions: for every
// inventory, the interactive report asks exactly when the doctor --json precheck says it would.
func TestDoctorPathQuestionsMatchTheJSONPrecheck(t *testing.T) {
	inventories := map[string][]install.PathKanderBinary{
		"one":                  {{Path: "/a/kander", Version: "1.0.0"}},
		"two plain":            {{Path: "/a/kander", Version: "1.0.0"}, {Path: "/b/kander", Version: "1.0.0"}},
		"brew only":            {{Path: "/a/kander", Version: "1.0.0", Brew: true}, {Path: "/b/kander", Version: "1.0.0", Brew: true}},
		"outdated brew":        {{Path: "/a/kander", Version: "1.0.0", Brew: true}, {Path: "/b/kander", Version: "2.0.0"}},
		"plain and brew equal": {{Path: "/a/kander", Version: "1.0.0", Brew: true}, {Path: "/b/kander", Version: "1.0.0"}},
	}
	for name, binaries := range inventories {
		asked := false
		old := askKanderChoice
		askKanderChoice = func(string, []choice, string) (string, error) {
			asked = true
			return "", nil
		}
		CaptureReport(func() { reportPathKanders(true, binaries) })
		askKanderChoice = old
		if want := brewKanderOutdated(binaries) || pathCleanupOffered(binaries); asked != want {
			t.Fatalf("%s: the interactive report asked=%v, the precheck says %v", name, asked, want)
		}
	}
}

// An interactive doctor backs up and replaces a modified rule file without asking about it.
func TestInteractiveDoctorReplacesAModifiedRuleWithoutAsking(t *testing.T) {
	h := newHarness(t)
	paths, file := modifiedRulesFixture(t, h)
	oldAgent, oldKander := askDoctorAgentChoice, askKanderChoice
	ask := func(prompt string, _ []choice, def string) (string, error) {
		if strings.Contains(prompt, "KANDER-") || strings.Contains(strings.ToLower(prompt), "rule") {
			t.Fatalf("doctor asked about the rules: %q", prompt)
		}
		return def, nil
	}
	askDoctorAgentChoice, askKanderChoice = ask, ask
	t.Cleanup(func() { askDoctorAgentChoice, askKanderChoice = oldAgent, oldKander })
	CaptureReport(func() { printDoctorWithTools(TerminalTools{}, true) })
	if backups := ruleBackups(t, paths.RulesDir); len(backups) != 1 {
		t.Fatalf("backups=%v", backups)
	}
	if data, _ := os.ReadFile(file); string(data) == "edited locally\n" {
		t.Fatal("the modified rule file was not replaced")
	}
}

// The doctor report of the TUI options panel is laid out in the doctor sections.
func TestDoctorReportOfTheOptionsPanelHasTheSections(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	lines, _ := collectDoctorReport(TerminalTools{})
	text := reportText(lines)
	if resultStart(strings.Split(text, "\n")) < 0 {
		t.Fatalf("no result:\n%s", text)
	}
	for _, key := range []string{"setup.section_files", "setup.section_environment", "setup.section_agents"} {
		if !strings.Contains(text, config.Text(key)) {
			t.Fatalf("missing %s:\n%s", key, text)
		}
	}
}

// doctor --json carries the environment comparison as lines only: the result keeps its fields.
// A doctor in a terminal records the interactive snapshot after its steps.
func TestDoctorJSONComparisonIsLinesOnly(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	client := filepath.Join(t.TempDir(), "client")
	t.Setenv("KANDER_CLIENT_HOME", client)
	interactiveTerminal(t)
	old := confirmationsOf
	confirmationsOf = func(TerminalTools, []install.PathKanderBinary) []string { return nil }
	t.Cleanup(func() { confirmationsOf = old })
	_, stdout, _ := runDoctorJSON(t)
	var result map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}
	keys := slices.Sorted(maps.Keys(result))
	if !slices.Equal(keys, []string{"files", "healthy", "lines"}) {
		t.Fatalf("result fields %v", keys)
	}
	if !strings.Contains(string(result["lines"]), "environment comparison") {
		t.Fatalf("no comparison line: %s", result["lines"])
	}
	if _, err := os.Stat(filepath.Join(client, "interactive-env.json")); err != nil {
		t.Fatalf("doctor in a terminal recorded no snapshot: %v", err)
	}
}

// A doctor that only reads (another binary beside a Homebrew kander) records no snapshot.
func TestReadOnlyDoctorRecordsNoSnapshot(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	client := filepath.Join(t.TempDir(), "client")
	t.Setenv("KANDER_CLIENT_HOME", client)
	interactiveTerminal(t)
	var steps SetupResult
	CaptureReport(func() { doctorChecks(doctorRun{Source: SetupDoctor, ReadOnly: true}, &steps) })
	if _, err := os.Stat(filepath.Join(client, "interactive-env.json")); !os.IsNotExist(err) {
		t.Fatalf("a read-only doctor recorded a snapshot: %v", err)
	}
}

//go:build unix

package menu

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
)

// stubOtherBinary makes the running binary another binary beside a Homebrew kander of formula.
func stubOtherBinary(t *testing.T, formula string) install.OtherBinary {
	t.Helper()
	other := install.OtherBinary{
		Running: "/home/u/.local/bin/kander", Version: "2.0.0-beta.4", BrewOnPath: true,
		Brew: install.BrewKander{Link: "/home/linuxbrew/.linuxbrew/bin/kander", Formula: formula, Version: "2.0.0-beta.4",
			Resolved: "/home/linuxbrew/.linuxbrew/Cellar/" + formula + "/2.0.0-beta.4/bin/kander"},
	}
	old := runningOtherBinary
	runningOtherBinary = func() (install.OtherBinary, bool) { return other, true }
	t.Cleanup(func() { runningOtherBinary = old })
	return other
}

func lineIndex(lines []ReportLine, match func(string) bool) int {
	return slices.IndexFunc(lines, func(line ReportLine) bool { return match(line.Text) })
}

// Another binary only reads: no install step, no repair, no question; the environment section
// keeps the title and the result lists the facts and the commands.
func TestDoctorWithAnotherBinaryOnlyReads(t *testing.T) {
	env := newSetupEnv(t)
	// No agent CLI runs, so nothing but doctor could write into the home.
	t.Setenv("PATH", t.TempDir())
	stubOtherBinary(t, install.BrewFormulaBeta)
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/home/u/.local/bin/kander", Version: "2.0.0-beta.4"}})
	oldAsk := askKanderChoice
	askKanderChoice = func(prompt string, _ []choice, defaultValue string) (string, error) {
		t.Errorf("doctor asked %q", prompt)
		return defaultValue, nil
	}
	t.Cleanup(func() { askKanderChoice = oldAsk })
	before := snapshotTree(t, env.home)
	outcome := runDoctor(directDoctorRun(TerminalTools{}, pathKanderBinaries(), true), reportStyle{}, nil)
	if after := snapshotTree(t, env.home); !slices.Equal(before, after) {
		t.Fatalf("doctor wrote into the home:\nbefore=%v\nafter=%v", before, after)
	}
	// Naming the host in the header creates no client identity either.
	if _, err := os.Lstat(env.client); !os.IsNotExist(err) {
		t.Fatalf("doctor created the client home: %v", err)
	}
	if outcome.Healthy || len(outcome.Steps.Files) != 0 || len(outcome.Steps.Services) != 0 {
		t.Fatalf("healthy=%v steps=%+v", outcome.Healthy, outcome.Steps)
	}
	// The read-only report keeps the section order too: each title at most once.
	assertSectionsOnceInOrder(t, outcome.Report)
	title := config.Text("install.brew_other_title")
	section := lineIndex(outcome.Report, func(text string) bool { return text == "  [!]  "+title })
	result := lineIndex(outcome.Report, func(text string) bool { return text == config.Text("setup.result_preamble") })
	item := lineIndex(outcome.Report, func(text string) bool {
		return strings.HasPrefix(text, config.Text("setup.result_label_warning")+title)
	})
	if section < 0 || result < section || item < result {
		t.Fatalf("section=%d result=%d item=%d:\n%s", section, result, item, reportText(outcome.Report))
	}
	text := reportText(outcome.Report[item:])
	for _, want := range []string{"/home/u/.local/bin/kander (2.0.0-beta.4)", "/home/linuxbrew/.linuxbrew/bin/kander (kander-beta 2.0.0-beta.4)",
		config.Text("install.brew_steps_skipped"), "/home/linuxbrew/.linuxbrew/bin/kander doctor", "brew update && brew upgrade kander-beta"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the result lacks %q:\n%s", want, text)
		}
	}
}

// The warning comes before the version guard, which keeps its diagnostic and still stops doctor.
func TestDoctorWarnsAnotherBinaryBeforeTheVersionGuard(t *testing.T) {
	newSetupEnv(t)
	stubOtherBinary(t, install.BrewFormulaBeta)
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/home/linuxbrew/.linuxbrew/bin/kander", Version: "2.0.0-beta.9", Brew: true}})
	outcome := runDoctor(directDoctorRun(TerminalTools{}, pathKanderBinaries(), false), reportStyle{}, nil)
	guard := config.Text("menu.running_kander_is_older_than_path_binary_doctor_stopped", "2.0.0-beta.4", "/home/linuxbrew/.linuxbrew/bin/kander", "2.0.0-beta.9")
	if outcome.Healthy || len(outcome.Checks) != 2 || !strings.HasPrefix(outcome.Checks[0].Text, config.Text("install.brew_other_title")) ||
		outcome.Checks[1].Text != guard {
		t.Fatalf("checks: %+v", outcome.Checks)
	}
	if outcome.Report[0].Text != config.Text("install.brew_other_title") || outcome.Report[len(outcome.Report)-1].Text != guard {
		t.Fatalf("report:\n%s", reportText(outcome.Report))
	}
}

// doctor --json carries the warning in its lines, one fact or command each, and asks nothing.
func TestDoctorJSONCarriesTheOtherBinaryWarning(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	stubOtherBinary(t, install.BrewFormulaStable)
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/home/u/.local/bin/kander", Version: "2.0.0-beta.4"}})
	code, stdout, stderr := runDoctorJSON(t)
	var result struct {
		Lines []doctorLine `json:"lines"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || code != 1 {
		t.Fatalf("code=%d err=%v\nstdout=%s\nstderr=%s", code, err, stdout, stderr)
	}
	var messages []string
	for _, line := range result.Lines {
		if line.Level == LevelWarning {
			messages = append(messages, line.Message)
		}
	}
	for _, want := range []string{config.Text("install.brew_other_title"), "brew update && brew upgrade kander", "/home/linuxbrew/.linuxbrew/bin/kander doctor"} {
		if !slices.Contains(messages, want) {
			t.Fatalf("lines lack %q: %q", want, messages)
		}
	}
}

// kander install run by another binary writes nothing and exits non-zero with the brew command.
func TestInstallWithAnotherBinaryStops(t *testing.T) {
	preserveBoundLanguage(t)
	env := newSetupEnv(t)
	stubOtherBinary(t, install.BrewFormulaBeta)
	order := flowSeams(t)
	before := snapshotTree(t, env.home)
	code, _, stderr := commandtest.Capture(RunInstall)
	if code == 0 || len(*order) != 0 {
		t.Fatalf("code=%d order=%v", code, *order)
	}
	if after := snapshotTree(t, env.home); !slices.Equal(before, after) {
		t.Fatalf("install wrote into the home:\nbefore=%v\nafter=%v", before, after)
	}
	for _, want := range []string{config.Text("install.brew_install_stopped"), "brew update && brew upgrade kander-beta", "/home/linuxbrew/.linuxbrew/bin/kander install"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr lacks %q:\n%s", want, stderr)
		}
	}
}

// Reading the language for the refusal leaves an empty project overlay and takes no lock.
func TestInstallWithAnotherBinaryKeepsAnEmptyOverlay(t *testing.T) {
	preserveBoundLanguage(t)
	env := newSetupEnv(t)
	writeScopeConfig(t, map[string]any{"language": "en"})
	project := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", project).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	t.Chdir(project)
	overlay := filepath.Join(project, config.OverlayFilename)
	if err := os.WriteFile(overlay, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stubOtherBinary(t, install.BrewFormulaBeta)
	flowSeams(t)
	// The refusal turns the switch on for the process; the test turns it off again afterwards.
	reset := config.KeepEmptyOverlay()
	reset()
	t.Cleanup(reset)
	before := snapshotTree(t, env.home)
	code, _, _ := commandtest.Capture(RunInstall)
	if code == 0 {
		t.Fatal("install did not stop")
	}
	if _, err := os.Stat(overlay); err != nil {
		t.Fatalf("the empty overlay was removed: %v", err)
	}
	if after := snapshotTree(t, env.home); !slices.Equal(before, after) {
		t.Fatalf("install wrote into the home:\nbefore=%v\nafter=%v", before, after)
	}
}

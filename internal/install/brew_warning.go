package install

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/mattn/go-runewidth"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/version"
)

// OtherBinary is a running kander that is not the Homebrew kander of this host. Such a binary is
// not the global entry: it warns, writes no install step, and never replaces itself.
type OtherBinary struct {
	// Running is the running executable and Version its version.
	Running, Version string
	Brew             BrewKander
	// BrewOnPath reports that the directory of the Homebrew link is on PATH.
	BrewOnPath bool
	// InSourceTree reports a development build inside a kander source tree.
	InSourceTree bool
}

// BrewSuggestion is one numbered suggestion: what to do, and the command that does it.
type BrewSuggestion struct {
	Label, Command string
}

// RunningOtherBinary reports whether a Homebrew kander is installed and the running binary is
// another file. Launching through the Homebrew link or its Cellar path counts as the Homebrew
// kander. A Microsoft Store install never counts.
func RunningOtherBinary() (OtherBinary, bool) {
	if Packaged() {
		return OtherBinary{}, false
	}
	brew, ok := lookupBrewKander()
	if !ok {
		return OtherBinary{}, false
	}
	running, err := lookupExecutable()
	if err != nil || sameResolvedFile(running, brew.Resolved) {
		return OtherBinary{}, false
	}
	return OtherBinary{
		Running:      running,
		Version:      version.String(),
		Brew:         brew,
		BrewOnPath:   dirOnPath(filepath.Dir(brew.Link), os.Getenv("PATH")),
		InSourceTree: inSourceTree(),
	}, true
}

// homebrewInstalled reports a Homebrew kander on this host: the installer then never copies a
// binary, because the Homebrew kander is the global entry.
func homebrewInstalled() bool {
	_, ok := lookupBrewKander()
	return ok
}

// dirOnPath reports whether dir is one of the directories of pathList.
func dirOnPath(dir, pathList string) bool {
	want, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for _, entry := range filepath.SplitList(pathList) {
		if entry == "" {
			continue
		}
		if info, err := os.Stat(entry); err == nil && os.SameFile(info, want) {
			return true
		}
	}
	return false
}

// BrewUpgradeCommand is the command that upgrades the Homebrew kander of formula.
func BrewUpgradeCommand(formula string) string {
	return "brew update && brew upgrade " + formula
}

// Facts are the label-value rows of the warning: the running binary and the Homebrew kander,
// each path with its version, the labels padded to one width.
func (o OtherBinary) Facts() []string {
	labels := []string{config.Text("install.brew_label_running"), config.Text("install.brew_label_homebrew")}
	values := []string{
		o.Running + " (" + o.Version + ")",
		o.Brew.Link + " (" + o.Brew.Formula + " " + o.Brew.Version + ")",
	}
	width := max(runewidth.StringWidth(labels[0]), runewidth.StringWidth(labels[1])) + 2
	rows := make([]string, len(labels))
	for i, label := range labels {
		rows[i] = label + strings.Repeat(" ", width-runewidth.StringWidth(label)) + values[i]
	}
	return rows
}

// pathSuggestion adds the Homebrew bin directory to PATH; nil while it is on PATH already.
// Homebrew exists only on POSIX systems, so the brew path is joined with "/" on every GOOS.
func (o OtherBinary) pathSuggestion() []BrewSuggestion {
	if o.BrewOnPath {
		return nil
	}
	brew := path.Join(path.Dir(o.Brew.Link), "brew")
	return []BrewSuggestion{{Label: config.Text("install.brew_suggest_path"), Command: `eval "$(` + brew + ` shellenv)"`}}
}

func (o OtherBinary) upgradeSuggestion() BrewSuggestion {
	return BrewSuggestion{Label: config.Text("install.brew_suggest_upgrade"), Command: BrewUpgradeCommand(o.Brew.Formula)}
}

// DoctorSuggestions are the suggestions of the doctor result: run doctor with the Homebrew
// kander and upgrade it with brew.
func (o OtherBinary) DoctorSuggestions() []BrewSuggestion {
	return append(o.pathSuggestion(),
		BrewSuggestion{Label: config.Text("install.brew_suggest_doctor"), Command: o.Brew.Link + " doctor"},
		o.upgradeSuggestion())
}

// StartupWarning is the warning bare kander prints before the board opens.
func (o OtherBinary) StartupWarning() string {
	suggestions := append(o.pathSuggestion(),
		BrewSuggestion{Label: config.Text("install.brew_suggest_run"), Command: o.Brew.Link},
		o.upgradeSuggestion(),
		BrewSuggestion{Label: config.Text("install.brew_suggest_remove"), Command: o.Running})
	return o.block(config.Text("install.brew_other_title"), config.Text("install.brew_services_use"), suggestions)
}

// InstallRefusal is the message of kander install run by another binary: nothing was written.
func (o OtherBinary) InstallRefusal() string {
	suggestions := append(o.pathSuggestion(),
		o.upgradeSuggestion(),
		BrewSuggestion{Label: config.Text("install.brew_suggest_install"), Command: o.Brew.Link + " install"})
	return o.block(config.Text("install.brew_install_stopped"), config.Text("install.brew_nothing_written"), suggestions)
}

// block lays a warning out: the title, the facts, one remark, and the numbered suggestions, each
// command on its own indented row so it can be copied whole; paragraphs are separated by a blank
// line.
func (o OtherBinary) block(title, remark string, suggestions []BrewSuggestion) string {
	var b strings.Builder
	b.WriteString("! " + title + "\n\n")
	for _, row := range o.Facts() {
		b.WriteString("  " + row + "\n")
	}
	b.WriteString("\n  " + remark + "\n\n")
	b.WriteString("  " + config.Text("install.brew_suggestions") + "\n")
	for i, s := range suggestions {
		fmt.Fprintf(&b, "    %d. %s\n         %s\n", i+1, s.Label, s.Command)
	}
	return b.String()
}

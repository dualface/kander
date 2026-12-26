package install

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/version"
)

type BrewKander struct {
	Link     string
	Resolved string
	Formula  string
	Version  string
}

var builtinBrewPrefixes = []string{"/opt/homebrew", "/usr/local", "/home/linuxbrew/.linuxbrew"}

var brewAppDir = filepath.Join("Kander.app", "Contents", "MacOS")

var hostBrewSearch = "yes"

var brewPrefixes = defaultBrewPrefixes

var findBrewKander = searchBrewKander

func defaultBrewPrefixes() []string {
	var prefixes []string
	if prefix := os.Getenv("HOMEBREW_PREFIX"); prefix != "" {
		prefixes = append(prefixes, prefix)
	}
	if hostBrewSearch != "" {
		prefixes = append(prefixes, builtinBrewPrefixes...)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		prefixes = append(prefixes, filepath.Join(home, ".linuxbrew"))
	}
	return prefixes
}

func FindBrewKander() (BrewKander, bool) {
	return lookupBrewKander()
}

func lookupBrewKander() (BrewKander, bool) {
	if CurrentHostInstallPolicy().IgnoreHomebrewKander {
		return BrewKander{}, false
	}
	return findBrewKander()
}

func searchBrewKander() (BrewKander, bool) {
	if runtime.GOOS == "windows" {
		return BrewKander{}, false
	}
	var seen []string
	for _, prefix := range brewPrefixes() {
		if prefix == "" || !filepath.IsAbs(prefix) {
			continue
		}
		prefix = filepath.Clean(prefix)
		if slices.Contains(seen, prefix) {
			continue
		}
		seen = append(seen, prefix)
		if found, ok := brewKanderAt(prefix); ok {
			return found, true
		}
	}
	var candidates []string
	if hostBrewSearch != "" {
		if first, err := firstPathBinary(os.Getenv("PATH"), pathNames()); err == nil && first != "" {
			candidates = append(candidates, first)
		}
	}
	if running, err := lookupExecutable(); err == nil {
		candidates = append(candidates, running)
	}
	for _, candidate := range candidates {
		if found, ok := brewKanderOf(candidate); ok {
			return found, true
		}
	}
	return BrewKander{}, false
}

func brewKanderAt(prefix string) (BrewKander, bool) {
	resolvedPrefix, err := filepath.EvalSymlinks(prefix)
	if err != nil {
		return BrewKander{}, false
	}
	link := filepath.Join(prefix, "bin", binaryName())
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return BrewKander{}, false
	}
	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		return BrewKander{}, false
	}
	cellarPrefix, formula, version, ok := cellarKander(resolved)
	if !ok || cellarPrefix != resolvedPrefix || !executableFile(resolved) {
		return BrewKander{}, false
	}
	return BrewKander{Link: link, Resolved: resolved, Formula: formula, Version: version}, true
}

func brewKanderOf(path string) (BrewKander, bool) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return BrewKander{}, false
	}
	prefix, formula, version, ok := cellarKander(resolved)
	if !ok || !executableFile(resolved) {
		return BrewKander{}, false
	}
	if found, ok := brewKanderAt(prefix); ok && sameResolvedFile(found.Resolved, resolved) {
		return found, true
	}
	return BrewKander{Link: path, Resolved: resolved, Formula: formula, Version: version}, true
}

func cellarKander(resolved string) (prefix, formula, version string, ok bool) {
	if filepath.Base(resolved) != binaryName() {
		return "", "", "", false
	}
	versionDir, inKeg := kegOf(filepath.Dir(resolved))
	formulaDir := filepath.Dir(versionDir)
	cellar := filepath.Dir(formulaDir)
	formula = filepath.Base(formulaDir)
	if !inKeg || filepath.Base(cellar) != "Cellar" ||
		(formula != BrewFormulaStable && formula != BrewFormulaBeta) {
		return "", "", "", false
	}
	version = filepath.Base(versionDir)
	if version == "" || version == "." || version == string(filepath.Separator) {
		return "", "", "", false
	}
	return filepath.Dir(cellar), formula, version, true
}

func kegOf(dir string) (keg string, ok bool) {
	for _, layout := range []string{"bin", brewAppDir} {
		if rest, found := strings.CutSuffix(dir, string(filepath.Separator)+layout); found {
			return rest, true
		}
	}
	return "", false
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0
}

func HideBrewKanderForTests() {
	findBrewKander = func() (BrewKander, bool) { return BrewKander{}, false }
}

func SetBrewKanderForTest(t testing.TB, found BrewKander, ok bool) {
	t.Helper()
	previous := findBrewKander
	findBrewKander = func() (BrewKander, bool) { return found, ok }
	t.Cleanup(func() { findBrewKander = previous })
}

func brewEntry() string {
	if found, ok := lookupBrewKander(); ok {
		return found.Link
	}
	return ""
}

type OtherBinary struct {
	Running, Version string
	Brew             BrewKander
	BrewOnPath       bool
	InSourceTree     bool
}

type BrewSuggestion struct {
	Label, Command string
}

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

func homebrewInstalled() bool {
	_, ok := lookupBrewKander()
	return ok
}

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

func BrewUpgradeCommand(formula string) string {
	return "brew update && brew upgrade " + formula
}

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

func (o OtherBinary) DoctorSuggestions() []BrewSuggestion {
	return append(o.pathSuggestion(),
		BrewSuggestion{Label: config.Text("install.brew_suggest_doctor"), Command: o.Brew.Link + " doctor"},
		o.upgradeSuggestion())
}

func (o OtherBinary) StartupWarning() string {
	suggestions := append(o.pathSuggestion(),
		BrewSuggestion{Label: config.Text("install.brew_suggest_run"), Command: o.Brew.Link},
		o.upgradeSuggestion(),
		BrewSuggestion{Label: config.Text("install.brew_suggest_remove"), Command: o.Running})
	return o.block(config.Text("install.brew_other_title"), config.Text("install.brew_services_use"), suggestions)
}

func (o OtherBinary) InstallRefusal() string {
	suggestions := append(o.pathSuggestion(),
		o.upgradeSuggestion(),
		BrewSuggestion{Label: config.Text("install.brew_suggest_install"), Command: o.Brew.Link + " install"})
	return o.block(config.Text("install.brew_install_stopped"), config.Text("install.brew_nothing_written"), suggestions)
}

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

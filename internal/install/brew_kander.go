package install

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// BrewKander is a kander that Homebrew installed: the link in a Homebrew bin directory and the
// Cellar binary it resolves to.
type BrewKander struct {
	// Link is <prefix>/bin/kander, the entry users and services run; it survives an upgrade.
	Link string
	// Resolved is <prefix>/Cellar/<formula>/<version>/bin/kander.
	Resolved string
	// Formula is BrewFormulaStable or BrewFormulaBeta.
	Formula string
	// Version is the name of the Cellar version directory; the binary is never run.
	Version string
}

// builtinBrewPrefixes are the default Homebrew prefixes of macOS and Linux; tests clear them.
var builtinBrewPrefixes = []string{"/opt/homebrew", "/usr/local", "/home/linuxbrew/.linuxbrew"}

// hostBrewSearch enables the search of the built-in prefixes and of PATH. A test that builds the
// kander binary clears it with -ldflags "-X ...install.hostBrewSearch=": the binary then finds a
// Homebrew kander only through HOMEBREW_PREFIX, ~/.linuxbrew, and its own path, which the test
// controls, and the Homebrew kander of the host stays hidden.
var hostBrewSearch = "yes"

// brewPrefixes lists the Homebrew prefixes in search order; tests replace it.
var brewPrefixes = defaultBrewPrefixes

// findBrewKander is the underlying lookup; tests replace it. Callers use lookupBrewKander.
var findBrewKander = searchBrewKander

// defaultBrewPrefixes is $HOMEBREW_PREFIX when set, the built-in prefixes, then ~/.linuxbrew.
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

// FindBrewKander reports the Homebrew kander of this host, whatever PATH holds. It only reads
// file metadata and links: it never runs a binary it finds, nor brew. Windows has no Homebrew.
func FindBrewKander() (BrewKander, bool) {
	return lookupBrewKander()
}

// lookupBrewKander applies the host policy before invoking the replaceable lookup.
func lookupBrewKander() (BrewKander, bool) {
	if CurrentHostInstallPolicy().IgnoreHomebrewKander {
		return BrewKander{}, false
	}
	return findBrewKander()
}

// searchBrewKander checks the Homebrew prefixes in order, then the first kander on PATH and the
// running binary, which may come from a prefix outside the list.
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

// brewKanderAt reports the kander of one Homebrew prefix: <prefix>/bin/kander must be a link
// that resolves to an executable regular file in the Cellar of the same prefix. The prefix
// itself may pass through links (macOS /var is /private/var).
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

// brewKanderOf reports path as a Homebrew kander when it resolves into a Cellar. The link of
// that prefix is preferred when it names the same binary, so a Cellar path does not leak into a
// service definition.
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

// cellarKander splits <prefix>/Cellar/<formula>/<version>/bin/kander; only the kander formulas
// count.
func cellarKander(resolved string) (prefix, formula, version string, ok bool) {
	if filepath.Base(resolved) != binaryName() {
		return "", "", "", false
	}
	bin := filepath.Dir(resolved)
	versionDir := filepath.Dir(bin)
	formulaDir := filepath.Dir(versionDir)
	cellar := filepath.Dir(formulaDir)
	formula = filepath.Base(formulaDir)
	if filepath.Base(bin) != "bin" || filepath.Base(cellar) != "Cellar" ||
		(formula != BrewFormulaStable && formula != BrewFormulaBeta) {
		return "", "", "", false
	}
	version = filepath.Base(versionDir)
	if version == "" || version == "." || version == string(filepath.Separator) {
		return "", "", "", false
	}
	return filepath.Dir(cellar), formula, version, true
}

// executableFile reports a regular file with an execute bit.
func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0
}

// HideBrewKanderForTests makes this process find no Homebrew kander. The TestMain of a package
// whose tests reach the lookup calls it, so no test there sees the Homebrew kander of the host.
func HideBrewKanderForTests() {
	findBrewKander = func() (BrewKander, bool) { return BrewKander{}, false }
}

// SetBrewKanderForTest makes the lookup report found for the rest of t.
func SetBrewKanderForTest(t testing.TB, found BrewKander, ok bool) {
	t.Helper()
	previous := findBrewKander
	findBrewKander = func() (BrewKander, bool) { return found, ok }
	t.Cleanup(func() { findBrewKander = previous })
}

// brewEntry returns the link of the Homebrew kander, or "" without one.
func brewEntry() string {
	if found, ok := lookupBrewKander(); ok {
		return found.Link
	}
	return ""
}

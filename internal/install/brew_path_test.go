package install

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

// brewFixture lays a Homebrew prefix out in a temporary directory: the Cellar binary of formula
// and version, and the relative bin link Homebrew writes. It returns the prefix and the link.
func brewFixture(t *testing.T, formula, version string) (prefix, link string) {
	t.Helper()
	prefix = t.TempDir()
	cellarDir := filepath.Join(prefix, "Cellar", formula, version, "bin")
	testassert.NoErr(t, os.MkdirAll(cellarDir, 0o755))
	writeFakeKander(t, cellarDir)
	bin := filepath.Join(prefix, "bin")
	testassert.NoErr(t, os.MkdirAll(bin, 0o755))
	link = filepath.Join(bin, binaryName())
	testassert.NoErr(t, os.Symlink(filepath.Join("..", "Cellar", formula, version, "bin", binaryName()), link))
	return prefix, link
}

// brewLookupHost isolates the test from the host and restores the real lookup with no built-in
// prefix, an empty PATH, and another binary running, so only the fixture can be found.
func brewLookupHost(t *testing.T) (running string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		testassert.False(t, testassert.OkOf(searchBrewKander()), "Windows has no Homebrew kander")
		t.Skip("Homebrew links are POSIX")
	}
	isolateHostHomebrew(t)
	useBrewLookup(t)
	t.Setenv("PATH", t.TempDir())
	running = writeFakeKander(t, t.TempDir())
	setRunningExecutable(t, running)
	return running
}

func TestFindBrewKanderOffPath(t *testing.T) {
	brewLookupHost(t)
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	found, ok := FindBrewKander()
	testassert.False(t, !ok || found.Link != link || found.Formula != BrewFormulaBeta || found.Version != "2.0.0-beta.4", "found=%+v ok=%v, want %s", found, ok, link)
	testassert.True(t, sameResolvedFile(found.Resolved, link), "resolved %s is not the target of %s", found.Resolved, link)

	prefix, link = brewFixture(t, BrewFormulaStable, "2.0.0")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	if found, ok := FindBrewKander(); !ok || found.Link != link || found.Formula != BrewFormulaStable || found.Version != "2.0.0" {
		t.Fatalf("stable formula: %+v %v", found, ok)
	}
}

func TestFindBrewKanderRejectsOtherFiles(t *testing.T) {
	brewLookupHost(t)
	for name, layout := range map[string]func(prefix, bin string){
		"regular file": func(prefix, bin string) { writeFakeKander(t, bin) },
		"link outside the Cellar": func(prefix, bin string) {
			testassert.NoErr(t, os.Symlink(writeFakeKander(t, t.TempDir()), filepath.Join(bin, binaryName())))
		},
		"another formula": func(prefix, bin string) {
			dir := filepath.Join(prefix, "Cellar", "kander-dev", "1.0.0", "bin")
			testassert.NoErr(t, os.MkdirAll(dir, 0o755))
			testassert.NoErr(t, os.Symlink(writeFakeKander(t, dir), filepath.Join(bin, binaryName())))
		},
		"the Cellar of another prefix": func(prefix, bin string) {
			_, other := brewFixture(t, BrewFormulaStable, "2.0.0")
			target, err := filepath.EvalSymlinks(other)
			testassert.NoErr(t, err)
			testassert.NoErr(t, os.Symlink(target, filepath.Join(bin, binaryName())))
		},
	} {
		t.Run(name, func(t *testing.T) {
			prefix := t.TempDir()
			bin := filepath.Join(prefix, "bin")
			testassert.NoErr(t, os.MkdirAll(bin, 0o755))
			layout(prefix, bin)
			t.Setenv("HOMEBREW_PREFIX", prefix)
			if found, ok := FindBrewKander(); ok {
				t.Fatalf("found %+v", found)
			}
		})
	}
}

// The lookup reads metadata and links only: no probe of a found binary and no brew command runs.
func TestFindBrewKanderRunsNothing(t *testing.T) {
	brewLookupHost(t)
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	t.Setenv("PATH", filepath.Dir(link))
	saved := []any{pathKanderVersion, uninstallVersion}
	t.Cleanup(func() {
		pathKanderVersion = saved[0].(func(string) string)
		uninstallVersion = saved[1].(func(string) (string, error))
	})
	ran := func(what string) { t.Errorf("the lookup ran %s", what) }
	pathKanderVersion = func(string) string { ran("kander version"); return "" }
	uninstallVersion = func(string) (string, error) { ran("kander version"); return "", nil }
	testassert.True(t, testassert.OkOf(FindBrewKander()), "fixture not found")
	testassert.True(t, testassert.OkOf(RunningOtherBinary()), "the running binary is another binary")
}

func TestFindBrewKanderPrefixOrder(t *testing.T) {
	brewLookupHost(t)
	first, firstLink := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	builtin, builtinLink := brewFixture(t, BrewFormulaStable, "2.0.0")
	builtinBrewPrefixes = []string{builtin}
	if found, ok := FindBrewKander(); !ok || found.Link != builtinLink {
		t.Fatalf("built-in prefix: %+v %v", found, ok)
	}
	t.Setenv("HOMEBREW_PREFIX", first)
	if found, ok := FindBrewKander(); !ok || found.Link != firstLink {
		t.Fatalf("HOMEBREW_PREFIX comes first: %+v %v", found, ok)
	}
}

// A prefix reached through a link (macOS /var is /private/var) still matches its Cellar.
func TestFindBrewKanderPrefixThroughLink(t *testing.T) {
	brewLookupHost(t)
	prefix, _ := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	alias := filepath.Join(t.TempDir(), "prefix")
	testassert.NoErr(t, os.Symlink(prefix, alias))
	t.Setenv("HOMEBREW_PREFIX", alias)
	want := filepath.Join(alias, "bin", binaryName())
	if found, ok := FindBrewKander(); !ok || found.Link != want {
		t.Fatalf("found=%+v ok=%v, want %s", found, ok, want)
	}
}

func TestGlobalEntryPrefersHomebrew(t *testing.T) {
	brewLookupHost(t)
	home := setupInstallHome(t)
	useBrewLookup(t)
	direct := filepath.Join(home, ".local", "bin")
	testassert.NoErr(t, os.MkdirAll(direct, 0o755))
	copied := writeFakeKander(t, direct)
	t.Setenv("PATH", direct)
	if entry, err := GlobalEntry(); err != nil || entry != copied {
		t.Fatalf("without Homebrew: %s %v", entry, err)
	}
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	if entry, err := GlobalEntry(); err != nil || entry != link {
		t.Fatalf("Homebrew behind the copied entry on PATH: %s %v, want %s", entry, err, link)
	}
	setRunningExecutable(t, copied)
	if global, err := RunningFromGlobalEntry(); err != nil || global {
		t.Fatalf("the copied entry beside a Homebrew kander: %v %v", global, err)
	}
}

// Uninstall finds a Homebrew kander off PATH and leaves it to brew.
func TestUninstallPlanSkipsHomebrewOffPath(t *testing.T) {
	brewLookupHost(t)
	home := setupInstallHome(t)
	useBrewLookup(t)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	t.Setenv("PATH", filepath.Join(home, "empty"))
	var skipped *UninstallItem
	for _, item := range planBinaryRemoval(paths) {
		if item.Path == link {
			skipped = &item
		}
	}
	if skipped == nil || skipped.Action != UninstallSkip || skipped.Reason != config.Text("install.uninstall_binary_brew", BrewFormulaBeta) {
		t.Fatalf("plan: %+v", planBinaryRemoval(paths))
	}
}

// A Homebrew kander is the global entry: the startup never offers a copy and install never
// copies, also when another kander comes first on PATH or none is on PATH.
func TestHomebrewHostNeverCopies(t *testing.T) {
	brewLookupHost(t)
	setupInstallHome(t)
	useBrewLookup(t)
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	cellar, err := filepath.EvalSymlinks(link)
	testassert.NoErr(t, err)
	oldConfirm, oldInteractive := confirmCopy, startupInteractive
	t.Cleanup(func() { confirmCopy, startupInteractive = oldConfirm, oldInteractive })
	confirmCopy = func(pathCheck, string) (bool, error) {
		t.Error("the copy was offered")
		return false, nil
	}
	startupInteractive = func() error { return nil }
	other := t.TempDir()
	writeFakeKander(t, other)
	for _, running := range []string{link, cellar} {
		for name, path := range map[string]string{"another kander first": other, "no kander": t.TempDir()} {
			setRunningExecutable(t, running)
			t.Setenv("PATH", path)
			if handled, code := CheckStartupCopy(); handled || code != 0 {
				t.Fatalf("%s via %s: handled=%v code=%d", name, running, handled, code)
			}
			testassert.False(t, InstallRequest().CopyBinary, "%s via %s: install copies", name, running)
		}
	}
}

// Launching through the Homebrew link or its Cellar path is the Homebrew kander; any other file
// is another binary.
func TestRunningOtherBinary(t *testing.T) {
	running := brewLookupHost(t)
	testassert.False(t, testassert.OkOf(RunningOtherBinary()), "another binary without a Homebrew kander")
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	other, ok := RunningOtherBinary()
	testassert.False(t, !ok || other.Running != running || other.Brew.Link != link || other.Version != version.String() || other.BrewOnPath || other.InSourceTree, "other=%+v ok=%v", other, ok)
	cellar, err := filepath.EvalSymlinks(link)
	testassert.NoErr(t, err)
	for _, path := range []string{link, cellar} {
		setRunningExecutable(t, path)
		if other, ok := RunningOtherBinary(); ok {
			t.Fatalf("running %s: %+v", path, other)
		}
	}
	setRunningExecutable(t, running)
	t.Setenv("PATH", filepath.Dir(link))
	if other, ok := RunningOtherBinary(); !ok || !other.BrewOnPath {
		t.Fatalf("Homebrew on PATH: %+v %v", other, ok)
	}
}

func TestOtherBinaryWarningText(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	config.ApplyLanguageArgument(nil)
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
	other := OtherBinary{
		Running: "/home/u/.local/bin/kander", Version: "2.0.0-dev",
		Brew: BrewKander{Link: "/home/linuxbrew/.linuxbrew/bin/kander", Formula: BrewFormulaBeta, Version: "2.0.0-beta.4"},
	}
	facts := strings.Join(other.Facts(), "\n")
	for _, want := range []string{"/home/u/.local/bin/kander (2.0.0-dev)", "/home/linuxbrew/.linuxbrew/bin/kander (kander-beta 2.0.0-beta.4)"} {
		testassert.Contains(t, facts, want, "facts lack %q:\n%s", want, facts)
	}
	shellenv := `eval "$(/home/linuxbrew/.linuxbrew/bin/brew shellenv)"`
	texts := map[string]string{"startup": other.StartupWarning(), "install": other.InstallRefusal()}
	for name, text := range texts {
		for _, want := range []string{facts[:strings.Index(facts, "\n")], "brew update && brew upgrade kander-beta", shellenv} {
			testassert.Contains(t, text, want, "%s lacks %q:\n%s", name, want, text)
		}
		for _, line := range strings.Split(text, "\n") {
			testassert.False(t, len(line) > 80, "%s line over 80 columns: %q", name, line)
		}
	}
	if !strings.Contains(texts["startup"], "\n         /home/u/.local/bin/kander\n") {
		t.Fatalf("the startup warning does not offer to delete the other binary:\n%s", texts["startup"])
	}
	if !strings.Contains(texts["install"], "/home/linuxbrew/.linuxbrew/bin/kander install") {
		t.Fatalf("the install refusal does not name the Homebrew install:\n%s", texts["install"])
	}

	other.BrewOnPath = true
	other.Brew.Formula = BrewFormulaStable
	for name, text := range map[string]string{"startup": other.StartupWarning(), "install": other.InstallRefusal()} {
		testassert.False(t, strings.Contains(text, "shellenv") || !strings.Contains(text, "brew update && brew upgrade kander\n"), "%s with Homebrew on PATH:\n%s", name, text)
	}
}

func TestPathUsesFirstExecutableIdentity(t *testing.T) {
	for _, kind := range []string{"direct", "symlink", "hardlink", "missing", "shadowed", "non-executable", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			source := stubBinary(t)
			first, second := t.TempDir(), filepath.Dir(source)
			entry := filepath.Join(first, binaryName())
			match := false
			switch kind {
			case "direct":
				first = second
				match = true
			case "symlink", "hardlink":
				link := os.Symlink
				if kind == "hardlink" {
					link = os.Link
				}
				if err := link(source, entry); err != nil {
					t.Skipf("link unavailable: %v", err)
				}
				match = true
			case "shadowed", "non-executable":
				mode := os.FileMode(0o755)
				if kind == "non-executable" {
					if runtime.GOOS == "windows" {
						t.Skip("Windows uses PATHEXT rather than executable mode bits")
					}
					mode, match = 0o644, true
				}
				testassert.NoErr(t, os.WriteFile(entry, []byte("other binary"), mode))
			case "missing":
				second = t.TempDir()
			case "unknown":
				source = filepath.Join(t.TempDir(), "missing")
			}
			t.Setenv("PATH", first+string(os.PathListSeparator)+second)
			check := inspectPath(source)
			testassert.Eq(t, check.Matches, match, "check=%+v", check)
			testassert.False(t, kind == "shadowed" && check.Found != entry, "looked past the first match: %+v", check)
			testassert.False(t, kind == "unknown" && check.Err == nil || kind == "missing" && check.Found != "", "check=%+v", check)
		})
	}
}

func TestMatchingPathDoesNotPrompt(t *testing.T) {
	source := stubBinary(t)
	mockCurrentBinary(t, source)
	t.Setenv("PATH", filepath.Dir(source))
	testassert.False(t, offerCopy(), "matching PATH still requested a copy")
}

func TestOfferCopyAutoWhenPathMismatches(t *testing.T) {
	source := stubBinary(t)
	mockCurrentBinary(t, source)
	t.Setenv("PATH", t.TempDir())
	testassert.True(t, offerCopy(), "mismatched PATH skipped the copy")
}

func TestGlobalInstallDefaultsCopyAndDeleteWithoutPrompt(t *testing.T) {
	source := stubBinary(t)
	mockCurrentBinary(t, source)
	t.Setenv("PATH", t.TempDir())
	req := InstallRequest()
	testassert.False(t, !req.CopyBinary || !req.DeleteLegacy, "copy=%v delete=%v", req.CopyBinary, req.DeleteLegacy)

	t.Setenv("PATH", filepath.Dir(source))
	req = InstallRequest()
	testassert.False(t, req.CopyBinary || !req.DeleteLegacy, "matched path still copied or skipped legacy delete: copy=%v delete=%v", req.CopyBinary, req.DeleteLegacy)
}

func TestCopyForStartupMatchingPathDoesNotPrompt(t *testing.T) {
	source := stubBinary(t)
	mockCurrentBinary(t, source)
	t.Setenv("PATH", filepath.Dir(source))
	previous := confirmCopy
	confirmCopy = func(pathCheck, string) (bool, error) {
		t.Fatal("unexpected copy prompt")
		return false, nil
	}
	t.Cleanup(func() { confirmCopy = previous })
	handled, code := copyForStartup(config.InstallPaths{BinDir: t.TempDir()})
	testassert.False(t, handled || code != 0, "handled=%v code=%d", handled, code)
}

func TestPathConfirmationExplainsReplacementAndUnknown(t *testing.T) {
	setupInstallHome(t)
	check := inspectPath(filepath.Join(t.TempDir(), "missing"))
	dest := filepath.Join(t.TempDir(), binaryName())
	description := copyDescription(check, dest)
	testassert.False(t, !strings.Contains(description, check.Current) || !strings.Contains(description, dest) || !strings.Contains(description, check.Err.Error()), "missing paths or diagnostic: %s", description)
}

func TestWindowsPathDoesNotSearchImplicitWorkingDirectory(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows command lookup")
	}
	source := stubBinary(t)
	t.Chdir(filepath.Dir(source))
	t.Setenv("PATH", t.TempDir())
	if check := inspectPath(source); check.Found != "" || check.Matches {
		t.Fatalf("implicit current directory counted as PATH: %+v", check)
	}
	t.Setenv("PATHEXT", ".CMD;.EXE")
	t.Setenv("PATH", filepath.Dir(source))
	shim := filepath.Join(filepath.Dir(source), "kander.cmd")
	testassert.NoErr(t, os.WriteFile(shim, []byte("@echo shim"), 0o644))
	if check := inspectPath(source); check.Found != shim || check.Matches {
		t.Fatalf("PATHEXT priority ignored: %+v", check)
	}
}

func writeFakeKander(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, binaryName())
	testassert.NoErr(t, os.WriteFile(path, []byte("fake"), 0o755))
	return path
}

func TestPathKanderBinariesListsInPathOrder(t *testing.T) {
	old := pathKanderVersion
	pathKanderVersion = func(path string) string { return "1.0.0" }
	t.Cleanup(func() { pathKanderVersion = old })
	if runtime.GOOS == "windows" {
		t.Setenv("PATHEXT", ".EXE")
	}
	first := t.TempDir()
	second := t.TempDir()
	firstBin := writeFakeKander(t, first)
	secondBin := writeFakeKander(t, second)
	t.Setenv("PATH", first+string(os.PathListSeparator)+second)

	binaries := PathKanderBinaries()
	if len(binaries) != 2 {
		t.Fatalf("got %d binaries, want 2: %+v", len(binaries), binaries)
	}
	if binaries[0].Path != firstBin || binaries[1].Path != secondBin {
		t.Fatalf("order = %q, %q; want %q, %q", binaries[0].Path, binaries[1].Path, firstBin, secondBin)
	}
	for _, bin := range binaries {
		testassert.False(t, bin.Version != "1.0.0" || bin.Brew, "binary %+v want version 1.0.0 non-brew", bin)
	}
}

func TestPathKanderBinariesDeduplicatesSameFile(t *testing.T) {
	old := pathKanderVersion
	pathKanderVersion = func(string) string { return "1.0.0" }
	t.Cleanup(func() { pathKanderVersion = old })
	if runtime.GOOS == "windows" {
		t.Setenv("PATHEXT", ".EXE")
	}
	dir := t.TempDir()
	writeFakeKander(t, dir)
	// The same directory twice must not yield two entries.
	t.Setenv("PATH", dir+string(os.PathListSeparator)+dir)
	if binaries := PathKanderBinaries(); len(binaries) != 1 {
		t.Fatalf("got %d binaries, want 1", len(binaries))
	}
	// A symlinked alias to the same file counts once too.
	alias := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, binaryName()), filepath.Join(alias, binaryName())); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+alias)
	if binaries := PathKanderBinaries(); len(binaries) != 1 {
		t.Fatalf("symlinked duplicate gave %d binaries, want 1", len(binaries))
	}
}

func TestPathKanderBinariesFlagsHomebrew(t *testing.T) {
	old := pathKanderVersion
	pathKanderVersion = func(string) string { return "1.0.0" }
	t.Cleanup(func() { pathKanderVersion = old })
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew is not supported on Windows")
	}
	cellar := filepath.Join(t.TempDir(), "Cellar", "kander", "1.0.0", "bin")
	testassert.NoErr(t, os.MkdirAll(cellar, 0o755))
	writeFakeKander(t, cellar)
	binDir := t.TempDir()
	if err := os.Symlink(filepath.Join(cellar, "kander"), filepath.Join(binDir, "kander")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	t.Setenv("PATH", binDir)
	binaries := PathKanderBinaries()
	testassert.False(t, len(binaries) != 1 || !binaries[0].Brew, "got %+v, want one brew-managed binary", binaries)
}

func TestPathKanderBinariesSkipsNonExecutable(t *testing.T) {
	old := pathKanderVersion
	pathKanderVersion = func(string) string { return "1.0.0" }
	t.Cleanup(func() { pathKanderVersion = old })
	if runtime.GOOS == "windows" {
		t.Skip("exec-bit filtering does not apply on Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "kander")
	testassert.NoErr(t, os.WriteFile(path, []byte("fake"), 0o644))
	t.Setenv("PATH", dir)
	if binaries := PathKanderBinaries(); len(binaries) != 0 {
		t.Fatalf("non-executable file gave %+v, want none", binaries)
	}
}

func TestRemoveKanderBinary(t *testing.T) {
	dir := t.TempDir()
	path := writeFakeKander(t, dir)
	testassert.NoErr(t, RemoveKanderBinary(path), "RemoveKanderBinary")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file still exists after removal: %v", err)
	}
	testassert.Err(t, RemoveKanderBinary(path), "removing a missing file must report an error")
}

// PathKanderExecutables searches the PATH it is given, not the process PATH, and executes no
// candidate.
func TestPathKanderExecutablesSearchesTheGivenPathWithoutProbing(t *testing.T) {
	old := pathKanderVersion
	pathKanderVersion = func(string) string { t.Fatal("a candidate was executed"); return "" }
	t.Cleanup(func() { pathKanderVersion = old })
	if runtime.GOOS == "windows" {
		t.Setenv("PATHEXT", ".EXE")
	}
	first, second := t.TempDir(), t.TempDir()
	writeFakeKander(t, first)
	writeFakeKander(t, second)
	t.Setenv("PATH", t.TempDir())
	binaries := PathKanderExecutables(first + string(os.PathListSeparator) + second)
	testassert.False(t, len(binaries) != 2 || binaries[0].Version != "" || binaries[1].Version != "", "binaries = %+v", binaries)
}

func TestBrewFormulaName(t *testing.T) {
	for _, tc := range []struct {
		resolved string
		want     string
	}{
		{"/opt/homebrew/Cellar/kander-beta/2.0.0-beta.4/bin/kander", BrewFormulaBeta},
		{"/home/linuxbrew/.linuxbrew/Cellar/kander-beta/2.0.0-beta.5/bin/kander", BrewFormulaBeta},
		{"/opt/homebrew/Cellar/kander/1.6.3/bin/kander", BrewFormulaStable},
		{"/usr/local/Cellar/kander/2.0.0/bin/kander", BrewFormulaStable},
		{"/opt/homebrew/Cellar/kander-custom/2.0.0/bin/kander", BrewFormulaStable},
		{"/opt/homebrew/Cellar/kander-beta", BrewFormulaStable},
		{"/usr/local/bin/kander", BrewFormulaStable},
		{"", BrewFormulaStable},
	} {
		testassert.CheckEq(t, BrewFormulaName(tc.resolved), tc.want, "BrewFormulaName(%q)", tc.resolved)
	}
}

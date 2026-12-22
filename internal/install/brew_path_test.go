package install

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func brewFixture(t *testing.T, formula, version string) (prefix, link string) {
	t.Helper()
	prefix = t.TempDir()
	writeFakeKander(t, filepath.Join(prefix, "Cellar", formula, version, "bin"))
	link = filepath.Join(prefix, "bin", binaryName())
	mustSymlink(t, filepath.Join("..", "Cellar", formula, version, "bin", binaryName()), link)
	return prefix, link
}

func brewAppFixture(t *testing.T, formula, version string) (prefix, link string) {
	t.Helper()
	prefix = t.TempDir()
	keg := filepath.Join(prefix, "Cellar", formula, version)
	writeFakeKander(t, filepath.Join(keg, "Kander.app", "Contents", "MacOS"))
	mustSymlink(t, filepath.Join("..", "Kander.app", "Contents", "MacOS", binaryName()), filepath.Join(keg, "bin", binaryName()))
	link = filepath.Join(prefix, "bin", binaryName())
	mustSymlink(t, filepath.Join("..", "Cellar", formula, version, "bin", binaryName()), link)
	return prefix, link
}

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
	found, ok = FindBrewKander()
	testassert.False(t, !ok || found.Link != link || found.Formula != BrewFormulaStable || found.Version != "2.0.0", "stable formula: %+v %v", found, ok)
}

func TestFindBrewKanderInAppBundle(t *testing.T) {
	brewLookupHost(t)
	prefix, link := brewAppFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	resolved := mustEvalSymlinks(t, link)
	testassert.True(t, strings.HasSuffix(filepath.ToSlash(resolved), "/2.0.0-beta.4/Kander.app/Contents/MacOS/kander"), "resolved %s", resolved)
	want := BrewKander{Link: link, Resolved: resolved, Formula: BrewFormulaBeta, Version: "2.0.0-beta.4"}

	setRunningExecutable(t, resolved)
	found, ok := FindBrewKander()
	testassert.True(t, ok, "the running binary of the app bundle is not a Homebrew kander")
	testassert.True(t, sameResolvedFile(found.Link, link), "link %s", found.Link)

	t.Setenv("HOMEBREW_PREFIX", prefix)
	found, ok = FindBrewKander()
	testassert.True(t, ok, "not found")
	testassert.Eq(t, found, want)
	testassert.True(t, mustRunningFromGlobalEntry(t), "the app bundle binary runs from the global entry")
	testassert.False(t, testassert.OkOf(RunningOtherBinary()), "the app bundle binary is another binary")
	entry, err := GlobalEntry()
	testassert.NoErr(t, err)
	testassert.Eq(t, entry, link)
}

func TestFindBrewKanderRejectsOtherFiles(t *testing.T) {
	brewLookupHost(t)
	for name, layout := range map[string]func(prefix, bin string){
		"regular file": func(prefix, bin string) { writeFakeKander(t, bin) },
		"link outside the Cellar": func(prefix, bin string) {
			mustSymlink(t, writeFakeKander(t, t.TempDir()), filepath.Join(bin, binaryName()))
		},
		"another formula": func(prefix, bin string) {
			dir := filepath.Join(prefix, "Cellar", "kander-dev", "1.0.0", "bin")
			mustSymlink(t, writeFakeKander(t, dir), filepath.Join(bin, binaryName()))
		},
		"another app bundle": func(prefix, bin string) {
			dir := filepath.Join(prefix, "Cellar", "kander", "2.0.0", "Other.app", "Contents", "MacOS")
			mustSymlink(t, writeFakeKander(t, dir), filepath.Join(bin, binaryName()))
		},
		"the Cellar of another prefix": func(prefix, bin string) {
			_, other := brewFixture(t, BrewFormulaStable, "2.0.0")
			mustSymlink(t, mustEvalSymlinks(t, other), filepath.Join(bin, binaryName()))
		},
	} {
		t.Run(name, func(t *testing.T) {
			prefix := t.TempDir()
			bin := filepath.Join(prefix, "bin")
			testassert.NoErr(t, os.MkdirAll(bin, 0o755))
			layout(prefix, bin)
			t.Setenv("HOMEBREW_PREFIX", prefix)
			testassert.False(t, testassert.OkOf(FindBrewKander()), "unexpected Homebrew match")
		})
	}
}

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
	found, ok := FindBrewKander()
	testassert.False(t, !ok || found.Link != builtinLink, "built-in prefix: %+v %v", found, ok)
	t.Setenv("HOMEBREW_PREFIX", first)
	found, ok = FindBrewKander()
	testassert.False(t, !ok || found.Link != firstLink, "HOMEBREW_PREFIX comes first: %+v %v", found, ok)
}

func TestFindBrewKanderPrefixThroughLink(t *testing.T) {
	brewLookupHost(t)
	prefix, _ := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	alias := filepath.Join(t.TempDir(), "prefix")
	mustSymlink(t, prefix, alias)
	t.Setenv("HOMEBREW_PREFIX", alias)
	want := filepath.Join(alias, "bin", binaryName())
	found, ok := FindBrewKander()
	testassert.False(t, !ok || found.Link != want, "found=%+v ok=%v, want %s", found, ok, want)
}

func TestGlobalEntryPrefersHomebrew(t *testing.T) {
	brewLookupHost(t)
	home := setupInstallHome(t)
	useBrewLookup(t)
	direct := filepath.Join(home, ".local", "bin")
	copied := writeFakeKander(t, direct)
	t.Setenv("PATH", direct)
	testassert.Eq(t, mustGlobalEntry(t), copied, "without Homebrew")
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	testassert.Eq(t, mustGlobalEntry(t), link, "Homebrew behind the copied entry on PATH")
	setRunningExecutable(t, copied)
	testassert.False(t, mustRunningFromGlobalEntry(t), "copied entry beside a Homebrew kander")
}

func TestUninstallPlanSkipsHomebrewOffPath(t *testing.T) {
	brewLookupHost(t)
	home := setupInstallHome(t)
	useBrewLookup(t)
	paths := mustGlobalPaths(t)
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	t.Setenv("PATH", filepath.Join(home, "empty"))
	items := planBinaryRemoval(paths)
	idx := slices.IndexFunc(items, func(item UninstallItem) bool { return item.Path == link })
	testassert.NotEq(t, idx, -1, "plan: %+v", items)
	testassert.False(t, items[idx].Action != UninstallSkip || items[idx].Reason != config.Text("install.uninstall_binary_brew", BrewFormulaBeta), "plan: %+v", items)
}

func TestHomebrewHostNeverCopies(t *testing.T) {
	brewLookupHost(t)
	setupInstallHome(t)
	useBrewLookup(t)
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	cellar := mustEvalSymlinks(t, link)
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
			handled, code := CheckStartupCopy()
			testassert.False(t, handled || code != 0, "%s via %s: handled=%v code=%d", name, running, handled, code)
			testassert.False(t, InstallRequest().CopyBinary, "%s via %s: install copies", name, running)
		}
	}
}

func TestRunningOtherBinary(t *testing.T) {
	running := brewLookupHost(t)
	testassert.False(t, testassert.OkOf(RunningOtherBinary()), "another binary without a Homebrew kander")
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	other, ok := RunningOtherBinary()
	testassert.False(t, !ok || other.Running != running || other.Brew.Link != link || other.Version != version.String() || other.BrewOnPath || other.InSourceTree, "other=%+v ok=%v", other, ok)
	for _, path := range []string{link, mustEvalSymlinks(t, link)} {
		setRunningExecutable(t, path)
		testassert.False(t, testassert.OkOf(RunningOtherBinary()), "running %s", path)
	}
	setRunningExecutable(t, running)
	t.Setenv("PATH", filepath.Dir(link))
	other, ok = RunningOtherBinary()
	testassert.False(t, !ok || !other.BrewOnPath, "Homebrew on PATH: %+v %v", other, ok)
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
	firstFact, _, _ := strings.Cut(facts, "\n")
	texts := map[string]string{"startup": other.StartupWarning(), "install": other.InstallRefusal()}
	for name, text := range texts {
		for _, want := range []string{firstFact, "brew update && brew upgrade kander-beta", shellenv} {
			testassert.Contains(t, text, want, "%s lacks %q:\n%s", name, want, text)
		}
		for line := range strings.SplitSeq(text, "\n") {
			testassert.False(t, len(line) > 80, "%s line over 80 columns: %q", name, line)
		}
	}
	testassert.Contains(t, texts["startup"], "\n         /home/u/.local/bin/kander\n", "startup warning must offer to delete the other binary")
	testassert.Contains(t, texts["install"], "/home/linuxbrew/.linuxbrew/bin/kander install", "install refusal must name the Homebrew install")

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

func TestOfferCopyByPathMatch(t *testing.T) {
	source := stubBinary(t)
	mockCurrentBinary(t, source)
	for _, tc := range []struct {
		name, path string
		want       bool
	}{
		{"matching PATH does not prompt", filepath.Dir(source), false},
		{"mismatched PATH requests copy", t.TempDir(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", tc.path)
			testassert.Eq(t, offerCopy(), tc.want)
		})
	}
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
	check := inspectPath(source)
	testassert.False(t, check.Found != "" || check.Matches, "implicit current directory counted as PATH: %+v", check)
	t.Setenv("PATHEXT", ".CMD;.EXE")
	t.Setenv("PATH", filepath.Dir(source))
	shim := filepath.Join(filepath.Dir(source), "kander.cmd")
	testkit.WriteFile(t, shim, "@echo shim")
	check = inspectPath(source)
	testassert.False(t, check.Found != shim || check.Matches, "PATHEXT priority ignored: %+v", check)
}

func writeFakeKander(t *testing.T, dir string) string {
	t.Helper()
	return testkit.WriteExecutable(t, dir, binaryName(), "fake")
}

func stubPathKanderVersion(t *testing.T, fn func(string) string) {
	t.Helper()
	old := pathKanderVersion
	pathKanderVersion = fn
	t.Cleanup(func() { pathKanderVersion = old })
}

func TestPathKanderBinaries(t *testing.T) {
	stubPathKanderVersion(t, func(string) string { return "1.0.0" })
	if runtime.GOOS == "windows" {
		t.Setenv("PATHEXT", ".EXE")
	}
	t.Run("lists in PATH order", func(t *testing.T) {
		first, second := t.TempDir(), t.TempDir()
		firstBin, secondBin := writeFakeKander(t, first), writeFakeKander(t, second)
		t.Setenv("PATH", first+string(os.PathListSeparator)+second)
		binaries := PathKanderBinaries()
		testassert.Len(t, binaries, 2)
		testassert.False(t, binaries[0].Path != firstBin || binaries[1].Path != secondBin, "order = %q, %q; want %q, %q", binaries[0].Path, binaries[1].Path, firstBin, secondBin)
		for _, bin := range binaries {
			testassert.False(t, bin.Version != "1.0.0" || bin.Brew, "binary %+v want version 1.0.0 non-brew", bin)
		}
	})
	t.Run("deduplicates same file", func(t *testing.T) {
		dir := t.TempDir()
		writeFakeKander(t, dir)
		t.Setenv("PATH", dir+string(os.PathListSeparator)+dir)
		testassert.Len(t, PathKanderBinaries(), 1)
		alias := t.TempDir()
		symlinkOrSkip(t, filepath.Join(dir, binaryName()), filepath.Join(alias, binaryName()))
		t.Setenv("PATH", dir+string(os.PathListSeparator)+alias)
		testassert.Len(t, PathKanderBinaries(), 1)
	})
	t.Run("flags Homebrew", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Homebrew is not supported on Windows")
		}
		cellar := filepath.Join(t.TempDir(), "Cellar", "kander", "1.0.0", "bin")
		writeFakeKander(t, cellar)
		binDir := t.TempDir()
		symlinkOrSkip(t, filepath.Join(cellar, "kander"), filepath.Join(binDir, "kander"))
		t.Setenv("PATH", binDir)
		binaries := PathKanderBinaries()
		testassert.False(t, len(binaries) != 1 || !binaries[0].Brew, "got %+v, want one brew-managed binary", binaries)
	})
	t.Run("skips non-executable", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("exec-bit filtering does not apply on Windows")
		}
		dir := t.TempDir()
		testkit.WriteFile(t, filepath.Join(dir, "kander"), "fake")
		t.Setenv("PATH", dir)
		testassert.Len(t, PathKanderBinaries(), 0)
	})
}

func TestRemoveKanderBinary(t *testing.T) {
	path := writeFakeKander(t, t.TempDir())
	testassert.NoErr(t, RemoveKanderBinary(path), "RemoveKanderBinary")
	assertNotExist(t, path, "file still exists after removal")
	testassert.Err(t, RemoveKanderBinary(path), "removing a missing file must report an error")
}

func TestPathKanderExecutablesSearchesTheGivenPathWithoutProbing(t *testing.T) {
	stubPathKanderVersion(t, func(string) string { t.Fatal("a candidate was executed"); return "" })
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
		{"/opt/homebrew/Cellar/kander-beta/2.0.0-beta.5/Kander.app/Contents/MacOS/kander", BrewFormulaBeta},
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

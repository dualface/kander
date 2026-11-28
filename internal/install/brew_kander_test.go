package install

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// brewFixture lays a Homebrew prefix out in a temporary directory: the Cellar binary of formula
// and version, and the relative bin link Homebrew writes. It returns the prefix and the link.
func brewFixture(t *testing.T, formula, version string) (prefix, link string) {
	t.Helper()
	prefix = t.TempDir()
	cellarDir := filepath.Join(prefix, "Cellar", formula, version, "bin")
	if err := os.MkdirAll(cellarDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFakeKander(t, cellarDir)
	bin := filepath.Join(prefix, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	link = filepath.Join(bin, binaryName())
	if err := os.Symlink(filepath.Join("..", "Cellar", formula, version, "bin", binaryName()), link); err != nil {
		t.Fatal(err)
	}
	return prefix, link
}

// brewLookupHost isolates the test from the host and restores the real lookup with no built-in
// prefix, an empty PATH, and another binary running, so only the fixture can be found.
func brewLookupHost(t *testing.T) (running string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if _, ok := searchBrewKander(); ok {
			t.Fatal("Windows has no Homebrew kander")
		}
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
	if !ok || found.Link != link || found.Formula != BrewFormulaBeta || found.Version != "2.0.0-beta.4" {
		t.Fatalf("found=%+v ok=%v, want %s", found, ok, link)
	}
	if !sameResolvedFile(found.Resolved, link) {
		t.Fatalf("resolved %s is not the target of %s", found.Resolved, link)
	}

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
			if err := os.Symlink(writeFakeKander(t, t.TempDir()), filepath.Join(bin, binaryName())); err != nil {
				t.Fatal(err)
			}
		},
		"another formula": func(prefix, bin string) {
			dir := filepath.Join(prefix, "Cellar", "kander-dev", "1.0.0", "bin")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(writeFakeKander(t, dir), filepath.Join(bin, binaryName())); err != nil {
				t.Fatal(err)
			}
		},
		"the Cellar of another prefix": func(prefix, bin string) {
			_, other := brewFixture(t, BrewFormulaStable, "2.0.0")
			target, err := filepath.EvalSymlinks(other)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(bin, binaryName())); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			prefix := t.TempDir()
			bin := filepath.Join(prefix, "bin")
			if err := os.MkdirAll(bin, 0o755); err != nil {
				t.Fatal(err)
			}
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
	saved := []any{pathKanderVersion, uninstallVersion, runBrew, probeBinary, updateLookPath}
	t.Cleanup(func() {
		pathKanderVersion = saved[0].(func(string) string)
		uninstallVersion = saved[1].(func(string) (string, error))
		runBrew = saved[2].(func(context.Context, string, io.Writer, ...string) error)
		probeBinary = saved[3].(func(context.Context, string) (string, error))
		updateLookPath = saved[4].(func(string) (string, error))
	})
	ran := func(what string) { t.Errorf("the lookup ran %s", what) }
	pathKanderVersion = func(string) string { ran("kander version"); return "" }
	uninstallVersion = func(string) (string, error) { ran("kander version"); return "", nil }
	runBrew = func(context.Context, string, io.Writer, ...string) error { ran("brew"); return nil }
	probeBinary = func(context.Context, string) (string, error) { ran("the binary"); return "", nil }
	updateLookPath = func(name string) (string, error) { ran("a lookup of " + name); return "", nil }
	if _, ok := FindBrewKander(); !ok {
		t.Fatal("fixture not found")
	}
	if _, ok := RunningOtherBinary(); !ok {
		t.Fatal("the running binary is another binary")
	}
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
	if err := os.Symlink(prefix, alias); err != nil {
		t.Fatal(err)
	}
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
	if err := os.MkdirAll(direct, 0o755); err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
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
			if InstallRequest().CopyBinary {
				t.Fatalf("%s via %s: install copies", name, running)
			}
		}
	}
}

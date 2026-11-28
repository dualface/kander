package install

import (
	"errors"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/version"
)

// Launching through the Homebrew link or its Cellar path is the Homebrew kander; any other file
// is another binary.
func TestRunningOtherBinary(t *testing.T) {
	running := brewLookupHost(t)
	if _, ok := RunningOtherBinary(); ok {
		t.Fatal("another binary without a Homebrew kander")
	}
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	other, ok := RunningOtherBinary()
	if !ok || other.Running != running || other.Brew.Link != link || other.Version != version.String() || other.BrewOnPath || other.InSourceTree {
		t.Fatalf("other=%+v ok=%v", other, ok)
	}
	cellar, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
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
		if !strings.Contains(facts, want) {
			t.Fatalf("facts lack %q:\n%s", want, facts)
		}
	}
	shellenv := `eval "$(/home/linuxbrew/.linuxbrew/bin/brew shellenv)"`
	texts := map[string]string{"startup": other.StartupWarning(), "install": other.InstallRefusal()}
	for name, text := range texts {
		for _, want := range []string{facts[:strings.Index(facts, "\n")], "brew update && brew upgrade kander-beta", shellenv} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s lacks %q:\n%s", name, want, text)
			}
		}
		for _, line := range strings.Split(text, "\n") {
			if len(line) > 80 {
				t.Fatalf("%s line over 80 columns: %q", name, line)
			}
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
		if strings.Contains(text, "shellenv") || !strings.Contains(text, "brew update && brew upgrade kander\n") {
			t.Fatalf("%s with Homebrew on PATH:\n%s", name, text)
		}
	}
}

// Another binary beside a Homebrew kander announces the release of that kander with the brew
// command and never replaces itself.
func TestUpdateBesideHomebrewUsesBrew(t *testing.T) {
	asset, ok := updateAssetName(runtime.GOOS, runtime.GOARCH)
	if !ok || runtime.GOOS == "windows" {
		t.Skip("no release asset or no Homebrew")
	}
	direct := writeFakeKander(t, t.TempDir())
	requests := stubUpdateCheck(t, "2.0.0-beta.5", direct, releaseList("v2.0.0-beta.6 pre", "v2.0.0-beta.5 pre"))
	useBrewLookup(t)
	t.Setenv("PATH", t.TempDir())
	prefix, _ := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4_1")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	info, err := CheckUpdate(t.Context())
	if err != nil || info == nil || info.UpgradeWithBrew != BrewFormulaBeta || info.Brew || info.Current != "2.0.0-beta.4" || info.Version != "2.0.0-beta.6" || *requests != 1 {
		t.Fatalf("info=%+v err=%v requests=%d", info, err, *requests)
	}
	calls := stubBrew(t, "", "2.0.0-beta.6", nil)
	oldDownload := updateDownloadHTTPClient
	t.Cleanup(func() { updateDownloadHTTPClient = oldDownload })
	updateDownloadHTTPClient = &http.Client{Transport: updateRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Error("downloaded a release")
		return nil, errors.New("must not download")
	})}
	_, err = ApplyUpdate(t.Context(), UpdateInfo{Current: "2.0.0-beta.5", Version: "2.0.0-beta.6", AssetName: asset})
	if err == nil || !strings.Contains(err.Error(), "brew update && brew upgrade kander-beta") || len(*calls) != 0 {
		t.Fatalf("apply: err=%v brew=%v", err, *calls)
	}
}

package install

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/internal/version"
)

type updateRoundTrip func(*http.Request) (*http.Response, error)

func (f updateRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func setupLocalUpdateServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *time.Time) {
	t.Helper()
	setupInstallHome(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	origURL := updateReleasesURL
	origAllowed := updateAllowedHost
	origClient := updateCheckHTTPClient
	origNow := updateNow
	origVersion := version.Version
	origExe := updateExecutable
	t.Cleanup(func() {
		updateReleasesURL = origURL
		updateAllowedHost = origAllowed
		updateCheckHTTPClient = origClient
		updateNow = origNow
		version.Version = origVersion
		updateExecutable = origExe
	})

	updateReleasesURL = server.URL + "/releases?per_page=100"
	updateAllowedHost = func(*url.URL) bool { return true }
	updateCheckHTTPClient = newUpdateHTTPClient(2 * time.Second)
	updateNow = func() time.Time { return now }
	return server, &now
}

func TestAllowedUpdateHost(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"https://api.github.com/repos/dualface/kander/releases?per_page=100", true},
		{"https://github.com/dualface/kander", true},
		{"https://objects.githubusercontent.com/file", true},
		{"https://release-assets.githubusercontent.com/file", true},
		{"http://api.github.com/repos/dualface/kander/releases", false},
		{"https://evil.example/releases", false},
		{"", false},
	} {
		var parsed *url.URL
		if tc.raw != "" {
			var err error
			parsed, err = url.Parse(tc.raw)
			if err != nil {
				t.Fatal(err)
			}
		}
		if got := allowedUpdateHost(parsed); got != tc.want {
			t.Errorf("allowedUpdateHost(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestCheckUpdateSelectsHighestStableAndIgnoresLatestOrder(t *testing.T) {
	var userAgent, accept string
	requests := 0
	_, _ = setupLocalUpdateServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		userAgent = r.Header.Get("User-Agent")
		accept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"tag_name":"v1.6.8","draft":false,"prerelease":false},
			{"tag_name":"v2.1.0-rc.1","draft":false,"prerelease":true},
			{"tag_name":"v2.2.0","draft":true,"prerelease":false},
			{"tag_name":"v2.0.1-beta.2","draft":false,"prerelease":false},
			{"tag_name":"v2.0.0","draft":false,"prerelease":false},
			{"tag_name":"v1.6.7","draft":false,"prerelease":false}
		]`))
	})
	version.Version = "1.6.7"

	info, err := CheckUpdate(t.Context())
	if err != nil {
		t.Fatalf("CheckUpdate: %v", err)
	}
	if info == nil || info.Current != "1.6.7" || info.Version != "2.0.0" {
		t.Fatalf("info=%+v", info)
	}
	if requests != 1 || userAgent != "kander/1.6.7" || accept != "application/vnd.github+json" {
		t.Fatalf("requests=%d ua=%q accept=%q", requests, userAgent, accept)
	}
	if info.Command == "" || len(info.NoteKeys) == 0 {
		t.Fatalf("empty instructions in info=%+v", info)
	}
}

func TestCheckUpdateCache24hAndUpgradeRecompare(t *testing.T) {
	requests := 0
	payload := `[{"tag_name":"v2.0.0","draft":false,"prerelease":false}]`
	_, now := setupLocalUpdateServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	})
	version.Version = "1.6.7"

	info, err := CheckUpdate(t.Context())
	if err != nil || info == nil || info.Version != "2.0.0" || requests != 1 {
		t.Fatalf("first check: info=%+v err=%v requests=%d", info, err, requests)
	}

	*now = now.Add(23*time.Hour + 59*time.Minute)
	info, err = CheckUpdate(t.Context())
	if err != nil || info == nil || info.Version != "2.0.0" || requests != 1 {
		t.Fatalf("cached check: info=%+v err=%v requests=%d", info, err, requests)
	}

	version.Version = "2.0.0"
	info, err = CheckUpdate(t.Context())
	if err != nil || info != nil || requests != 1 {
		t.Fatalf("upgraded cached check: info=%+v err=%v requests=%d", info, err, requests)
	}

	version.Version = "1.6.7"
	*now = now.Add(2 * time.Minute)
	payload = `[{"tag_name":"v2.0.1","draft":false,"prerelease":false}]`
	info, err = CheckUpdate(t.Context())
	if err != nil || info == nil || info.Version != "2.0.1" || requests != 2 {
		t.Fatalf("expired cache check: info=%+v err=%v requests=%d", info, err, requests)
	}
}

func TestCheckUpdateNoTargetCachesResult(t *testing.T) {
	requests := 0
	_, now := setupLocalUpdateServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"tag_name":"v2.0.0-rc.4","draft":false,"prerelease":true},
			{"tag_name":"v1.6.7","draft":false,"prerelease":false}
		]`))
	})
	version.Version = "1.6.7"

	info, err := CheckUpdate(t.Context())
	if err != nil || info != nil || requests != 1 {
		t.Fatalf("first: info=%+v err=%v requests=%d", info, err, requests)
	}
	*now = now.Add(time.Hour)
	info, err = CheckUpdate(t.Context())
	if err != nil || info != nil || requests != 1 {
		t.Fatalf("second: info=%+v err=%v requests=%d", info, err, requests)
	}
}

func TestCheckUpdateSkipsDevCommitsAheadAndStore(t *testing.T) {
	requests := 0
	_, _ = setupLocalUpdateServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(`[{"tag_name":"v2.0.0","draft":false,"prerelease":false}]`))
	})
	for _, ver := range []string{"dev", "", "1.6.6-3-gabcdef0", "v1.6.6-1-g1234567", "2.0.0-rc.1"} {
		version.Version = ver
		info, err := CheckUpdate(t.Context())
		if err != nil || info != nil || requests != 0 {
			t.Fatalf("version=%q: info=%+v err=%v requests=%d", ver, info, err, requests)
		}
	}
	stubPackaged(t, true)
	version.Version = "1.6.7"
	if err := writeUpdateCache(updateCacheRecord{CheckedAt: updateNow().UTC(), LatestVersion: "2.0.0"}); err != nil {
		t.Fatal(err)
	}
	info, err := CheckUpdate(t.Context())
	if err != nil || info != nil || requests != 0 {
		t.Fatalf("store install: info=%+v err=%v requests=%d", info, err, requests)
	}
}

func TestCheckUpdateIOFailureDoesNotUpdateCacheAndRetries(t *testing.T) {
	failMode := "status"
	requests := 0
	_, _ = setupLocalUpdateServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		switch failMode {
		case "status":
			w.WriteHeader(http.StatusInternalServerError)
		case "json":
			_, _ = w.Write([]byte(`{not-an-array`))
		case "null":
			_, _ = w.Write([]byte(`null`))
		case "ok":
			_, _ = w.Write([]byte(`[{"tag_name":"v2.0.0","draft":false,"prerelease":false}]`))
		}
	})
	version.Version = "1.6.7"
	cachePath, err := updateCachePath()
	if err != nil {
		t.Fatal(err)
	}

	for _, mode := range []string{"status", "json", "null"} {
		failMode = mode
		info, err := CheckUpdate(t.Context())
		if err == nil || info != nil {
			t.Fatalf("mode=%s: info=%+v err=%v", mode, info, err)
		}
		if _, statErr := os.Stat(cachePath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("mode=%s wrote cache: %v", mode, statErr)
		}
	}

	failMode = "ok"
	info, err := CheckUpdate(t.Context())
	if err != nil || info == nil || info.Version != "2.0.0" || requests != 4 {
		t.Fatalf("retry: info=%+v err=%v requests=%d", info, err, requests)
	}
}

func TestCheckUpdateTimeoutDoesNotUpdateCache(t *testing.T) {
	_, _ = setupLocalUpdateServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	version.Version = "1.6.7"
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	info, err := CheckUpdate(ctx)
	if err == nil || info != nil {
		t.Fatalf("timeout: info=%+v err=%v", info, err)
	}
	cachePath, err := updateCachePath()
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(cachePath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("timeout wrote cache: %v", statErr)
	}
}

func TestCheckUpdateInvalidCacheTreatedAsMissing(t *testing.T) {
	requests := 0
	_, _ = setupLocalUpdateServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(`[{"tag_name":"v2.0.0","draft":false,"prerelease":false}]`))
	})
	version.Version = "1.6.7"
	cachePath, err := updateCachePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{
		`{corrupt`,
		`{"latest_version":"2.0.0"}`,
		`{"checked_at":"2026-12-25T11:00:00Z","latest_version":"2.0.0-rc.1"}`,
		`{"checked_at":"2026-12-25T11:00:00Z","latest_version":"not-a-version"}`,
	} {
		before := requests
		if err := os.WriteFile(cachePath, []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		info, err := CheckUpdate(t.Context())
		if err != nil || info == nil || info.Version != "2.0.0" || requests != before+1 {
			t.Fatalf("bad=%q: info=%+v err=%v requests=%d before=%d", bad, info, err, requests, before)
		}
		data, err := os.ReadFile(cachePath)
		if err != nil {
			t.Fatal(err)
		}
		var saved updateCacheRecord
		if err := json.Unmarshal(data, &saved); err != nil || saved.LatestVersion != "2.0.0" {
			t.Fatalf("cache not repaired: %s err=%v", data, err)
		}
	}
}

func TestCheckUpdateRejectsUntrustedRedirect(t *testing.T) {
	setupInstallHome(t)
	origURL, origClient, origVersion := updateReleasesURL, updateCheckHTTPClient, version.Version
	t.Cleanup(func() {
		updateReleasesURL, updateCheckHTTPClient, version.Version = origURL, origClient, origVersion
	})
	version.Version = "1.6.7"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/releases", http.StatusFound)
	}))
	t.Cleanup(server.Close)
	updateReleasesURL = server.URL
	updateCheckHTTPClient = newUpdateHTTPClient(2 * time.Second)
	if info, err := CheckUpdate(t.Context()); err == nil || info != nil {
		t.Fatalf("untrusted redirect succeeded: info=%+v err=%v", info, err)
	}
}

func TestUpgradeInstructionsTable(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			cmd, notes, ok := UpgradeInstructions(goos, goarch, InstallMethodHomebrew, "/opt/homebrew/Cellar/kander/1.6.7/bin/kander", "2.0.0")
			if !ok {
				t.Fatalf("homebrew %s/%s not ok", goos, goarch)
			}
			wantBrew := "brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander && hash -r"
			if cmd != wantBrew {
				t.Fatalf("homebrew %s/%s cmd=%q want %q", goos, goarch, cmd, wantBrew)
			}
			wantNotes := []string{UpdateNoteExitFirst, UpdateNoteDataKept, UpdateNoteImportV2}
			if !slices.Equal(notes, wantNotes) {
				t.Fatalf("homebrew notes=%v want %v", notes, wantNotes)
			}

			cmd1, notes1, ok := UpgradeInstructions(goos, goarch, InstallMethodHomebrew, "/opt/homebrew/Cellar/kander/1.6.7/bin/kander", "1.6.8")
			if !ok || cmd1 != wantBrew {
				t.Fatalf("homebrew 1.6.8: ok=%v cmd=%q", ok, cmd1)
			}
			if slices.Contains(notes1, UpdateNoteImportV2) {
				t.Fatalf("1.6.8 should not carry 2.x import note: %v", notes1)
			}

			execPath := `/Users/alice/my dir/bob's "bin"/kander`
			cmd, notes, ok = UpgradeInstructions(goos, goarch, InstallMethodDirect, execPath, "2.0.0")
			if !ok {
				t.Fatalf("direct %s/%s not ok", goos, goarch)
			}
			wantDirect := `brew update && brew trust dualface/tap && kander uninstall --yes && rm -- '/Users/alice/my dir/bob'\''s "bin"/kander' && hash -r && brew install dualface/tap/kander`
			if cmd != wantDirect {
				t.Fatalf("direct %s/%s cmd=%q want %q", goos, goarch, cmd, wantDirect)
			}
			wantDirectNotes := []string{UpdateNoteExitFirst, UpdateNoteDataKept, UpdateNoteImportV2, UpdateNotePreferBrew, UpdateNoteManualDoc}
			if !slices.Equal(notes, wantDirectNotes) {
				t.Fatalf("direct notes=%v want %v", notes, wantDirectNotes)
			}
		}
	}

	for _, goarch := range []string{"amd64", "arm64"} {
		cmd, notes, ok := UpgradeInstructions("windows", goarch, InstallMethodDirect, `C:\Users\alice\.local\bin\kander.exe`, "2.0.0")
		if !ok {
			t.Fatalf("windows/%s not ok", goarch)
		}
		for i := range len(cmd) {
			if cmd[i] > 127 {
				t.Fatalf("windows/%s command contains non-ASCII byte %x", goarch, cmd[i])
			}
		}
		for _, want := range []string{
			"kander-windows-" + goarch + ".zip",
			"https://github.com/dualface/kander/releases/download/v2.0.0",
			"checksums.txt",
			"Get-FileHash",
			"SHA256",
			"Expand-Archive",
			"kander.exe",
			"install",
			"$env:TEMP",
			"Tls12",
		} {
			if !strings.Contains(cmd, want) {
				t.Fatalf("windows/%s command missing %q:\n%s", goarch, want, cmd)
			}
		}
		lower := strings.ToLower(cmd)
		for _, forbidden := range []string{"winget", "msstore", "microsoft store"} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("windows/%s command mentions forbidden %q", goarch, forbidden)
			}
		}
		wantWinNotes := []string{UpdateNoteExitFirst, UpdateNoteDataKept, UpdateNoteImportV2}
		if !slices.Equal(notes, wantWinNotes) {
			t.Fatalf("windows notes=%v want %v", notes, wantWinNotes)
		}
	}

	for _, tc := range []struct {
		goos, goarch string
		method       InstallMethod
		execPath     string
		target       string
	}{
		{"freebsd", "amd64", InstallMethodDirect, "/bin/kander", "2.0.0"},
		{"linux", "386", InstallMethodDirect, "/bin/kander", "2.0.0"},
		{"linux", "amd64", InstallMethodDirect, "", "2.0.0"},
		{"windows", "amd64", InstallMethodHomebrew, `C:\kander.exe`, "2.0.0"},
		{"linux", "amd64", InstallMethodDirect, "/bin/kander", "2.0.0-rc.1"},
	} {
		if _, _, ok := UpgradeInstructions(tc.goos, tc.goarch, tc.method, tc.execPath, tc.target); ok {
			t.Fatalf("expected not ok for %+v", tc)
		}
	}
}

func TestPosixRemoveCommandDeletesOnlyTargetWithSpacesAndQuotes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	dir := filepath.Join(t.TempDir(), `dir with spaces 'single' "double" $HOME`)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "kander")
	keep := filepath.Join(dir, "keep-me")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("stay"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd, _, ok := UpgradeInstructions("linux", "amd64", InstallMethodDirect, target, "2.0.0")
	if !ok {
		t.Fatal("expected instructions")
	}
	parts := strings.Split(cmd, " && ")
	if len(parts) != 6 {
		t.Fatalf("unexpected command parts: %#v", parts)
	}
	rmLine := parts[3]
	out, err := exec.Command("sh", "-c", rmLine).CombinedOutput()
	if err != nil {
		t.Fatalf("sh -c %q failed: %v (%s)", rmLine, err, out)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target still exists: %v", err)
	}
	if data, err := os.ReadFile(keep); err != nil || string(data) != "stay" {
		t.Fatalf("sibling file damaged: data=%q err=%v", data, err)
	}
}

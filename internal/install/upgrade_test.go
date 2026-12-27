package install

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/version"
)

func TestSelectUpgradeTarget(t *testing.T) {
	cases := []struct {
		name             string
		current          string
		latestStable     string
		latestPrerelease string
		wantTarget       string
		wantPrerelease   bool
	}{
		{
			name:             "stable_updates_to_newer_stable",
			current:          "2.0.0",
			latestStable:     "2.0.1",
			latestPrerelease: "2.1.0-alpha.1",
			wantTarget:       "2.0.1",
			wantPrerelease:   false,
		},
		{
			name:             "stable_ignores_newer_prerelease",
			current:          "2.0.0",
			latestStable:     "2.0.0",
			latestPrerelease: "2.1.0-rc.1",
			wantTarget:       "",
			wantPrerelease:   false,
		},
		{
			name:             "prerelease_prefers_newer_stable_over_newer_prerelease",
			current:          "2.0.0-rc.4",
			latestStable:     "2.0.0",
			latestPrerelease: "2.1.0-alpha.1",
			wantTarget:       "2.0.0",
			wantPrerelease:   false,
		},
		{
			name:             "prerelease_updates_to_newer_prerelease_when_no_newer_stable",
			current:          "2.0.0-rc.4",
			latestStable:     "1.6.6",
			latestPrerelease: "2.0.0-rc.5",
			wantTarget:       "2.0.0-rc.5",
			wantPrerelease:   true,
		},
		{
			name:             "alpha_to_beta_to_rc",
			current:          "2.0.0-alpha.1",
			latestStable:     "1.6.6",
			latestPrerelease: "2.0.0-beta.2",
			wantTarget:       "2.0.0-beta.2",
			wantPrerelease:   true,
		},
		{
			name:             "prerelease_up_to_date",
			current:          "2.0.0-rc.4",
			latestStable:     "1.6.6",
			latestPrerelease: "2.0.0-rc.4",
			wantTarget:       "",
			wantPrerelease:   false,
		},
		{
			name:             "dev_excluded",
			current:          "dev",
			latestStable:     "2.0.0",
			latestPrerelease: "2.0.0-rc.5",
			wantTarget:       "",
		},
		{
			name:             "dev_suffix_excluded",
			current:          "2.0.0-dev+abc",
			latestStable:     "2.0.1",
			latestPrerelease: "2.1.0-alpha.1",
			wantTarget:       "",
		},
		{
			name:             "commits_ahead_stable_excluded",
			current:          "2.0.0-5-g1234abc",
			latestStable:     "2.0.1",
			latestPrerelease: "2.1.0-alpha.1",
			wantTarget:       "",
		},
		{
			name:             "commits_ahead_prerelease_excluded",
			current:          "2.0.0-rc.4-3-g1234abc",
			latestStable:     "2.0.0",
			latestPrerelease: "2.0.0-rc.5",
			wantTarget:       "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, pre := SelectUpgradeTarget(tc.current, tc.latestStable, tc.latestPrerelease)
			if got != tc.wantTarget || pre != tc.wantPrerelease {
				t.Fatalf("SelectUpgradeTarget(%q, %q, %q) = (%q, %v), want (%q, %v)",
					tc.current, tc.latestStable, tc.latestPrerelease, got, pre, tc.wantTarget, tc.wantPrerelease)
			}
		})
	}
}

func TestSelectUpgradeTargetForInstall(t *testing.T) {
	cases := []struct {
		name             string
		method           InstallMethod
		formula          string
		current          string
		latestStable     string
		latestPrerelease string
		wantTarget       string
		wantPrerelease   bool
	}{
		{"beta_both_behind_stable_203", InstallMethodHomebrew, BrewFormulaBeta, "2.0.2", "2.0.3", "2.0.0-rc.6", "2.0.3", false},
		{"beta_on_stable_advances_to_next_beta", InstallMethodHomebrew, BrewFormulaBeta, "2.0.3", "2.0.3", "2.1.0-beta.1", "2.1.0-beta.1", true},
		{"beta_on_stable_next_series_beta_beats_old_patch", InstallMethodHomebrew, BrewFormulaBeta, "2.0.3", "2.0.4", "2.1.0-beta.1", "2.1.0-beta.1", true},
		{"beta_never_downgrades_to_old_patch", InstallMethodHomebrew, BrewFormulaBeta, "2.1.0-beta.1", "2.0.4", "2.1.0-beta.1", "", false},
		{"beta_advances_beta1_to_beta2", InstallMethodHomebrew, BrewFormulaBeta, "2.1.0-beta.1", "2.0.4", "2.1.0-beta.2", "2.1.0-beta.2", true},
		{"beta_advances_beta2_to_beta10", InstallMethodHomebrew, BrewFormulaBeta, "2.1.0-beta.2", "2.0.4", "2.1.0-beta.10", "2.1.0-beta.10", true},
		{"beta_advances_beta10_to_rc1", InstallMethodHomebrew, BrewFormulaBeta, "2.1.0-beta.10", "2.0.4", "2.1.0-rc.1", "2.1.0-rc.1", true},
		{"beta_same_base_stable_beats_rc", InstallMethodHomebrew, BrewFormulaBeta, "2.1.0-rc.1", "2.1.0", "2.1.0-rc.2", "2.1.0", false},
		{"beta_rc_to_same_base_stable", InstallMethodHomebrew, BrewFormulaBeta, "2.1.0-rc.1", "2.1.0", "2.1.0-rc.1", "2.1.0", false},
		{"beta_next_series_beta_beats_older_stable", InstallMethodHomebrew, BrewFormulaBeta, "2.0.0-rc.4", "2.0.0", "2.1.0-beta.1", "2.1.0-beta.1", true},
		{"beta_on_210_ignores_older_candidates", InstallMethodHomebrew, BrewFormulaBeta, "2.1.0", "2.0.4", "2.1.0-rc.1", "", false},
		{"beta_on_210_advances_to_220_beta1", InstallMethodHomebrew, BrewFormulaBeta, "2.1.0", "2.1.0", "2.2.0-beta.1", "2.2.0-beta.1", true},
		{"beta_dev_excluded", InstallMethodHomebrew, BrewFormulaBeta, "2.0.3-2-g1234abc", "2.0.4", "2.1.0-beta.1", "", false},
		{"stable_advances_to_203", InstallMethodHomebrew, BrewFormulaStable, "2.0.2", "2.0.3", "2.0.0-rc.6", "2.0.3", false},
		{"stable_ignores_210_beta1", InstallMethodHomebrew, BrewFormulaStable, "2.0.3", "2.0.3", "2.1.0-beta.1", "", false},
		{"stable_advances_to_204_ignoring_beta", InstallMethodHomebrew, BrewFormulaStable, "2.0.3", "2.0.4", "2.1.0-beta.1", "2.0.4", false},
		{"stable_advances_to_210", InstallMethodHomebrew, BrewFormulaStable, "2.0.4", "2.1.0", "2.1.0-rc.1", "2.1.0", false},
		{"stable_ignores_older_stable_and_newer_beta", InstallMethodHomebrew, BrewFormulaStable, "2.1.0", "2.0.4", "2.2.0-beta.1", "", false},
		{"stable_skew_prerelease_binary_ignores_prerelease", InstallMethodHomebrew, BrewFormulaStable, "2.0.0-rc.4", "1.6.6", "2.0.0-rc.5", "", false},
		{"stable_skew_prerelease_binary_takes_stable_only", InstallMethodHomebrew, BrewFormulaStable, "2.0.0-rc.4", "2.0.0", "2.1.0-beta.1", "2.0.0", false},
		{"direct_stable_ignores_beta", InstallMethodDirect, "", "2.0.3", "2.0.3", "2.1.0-beta.1", "", false},
		{"direct_prerelease_prefers_stable_over_higher_beta", InstallMethodDirect, "", "2.0.0-rc.4", "2.0.0", "2.1.0-beta.1", "2.0.0", false},
		{"direct_prerelease_takes_newer_prerelease", InstallMethodDirect, "", "2.0.0-rc.4", "1.6.6", "2.0.0-rc.5", "2.0.0-rc.5", true},
		{"brew_unknown_formula_falls_back_to_default", InstallMethodHomebrew, "", "2.0.3", "2.0.3", "2.1.0-beta.1", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, pre := SelectUpgradeTargetForInstall(tc.method, tc.formula, tc.current, tc.latestStable, tc.latestPrerelease)
			if got != tc.wantTarget || pre != tc.wantPrerelease {
				t.Fatalf("SelectUpgradeTargetForInstall(%q, %q, %q, %q, %q) = (%q, %v), want (%q, %v)",
					tc.method, tc.formula, tc.current, tc.latestStable, tc.latestPrerelease, got, pre, tc.wantTarget, tc.wantPrerelease)
			}
		})
	}
}

func TestParseUpgradeReleases(t *testing.T) {
	body := `[
		{"tag_name": "v2.0.0-rc.5", "draft": true, "prerelease": true},
		{"tag_name": "v2.0.0", "draft": true, "prerelease": false},
		{"tag_name": "v2.0.0-rc.4", "draft": false, "prerelease": true},
		{"tag_name": "v2.0.0-beta.33", "draft": false, "prerelease": true},
		{"tag_name": "v1.6.6", "draft": false, "prerelease": false},
		{"tag_name": "2.9.9", "draft": false, "prerelease": false},
		{"tag_name": "v2.5.0-rc.1", "draft": false, "prerelease": false}
	]`
	stable, pre, err := parseUpgradeReleases([]byte(body))
	if err != nil {
		t.Fatalf("parseUpgradeReleases error: %v", err)
	}
	if stable != "1.6.6" || pre != "2.0.0-rc.4" {
		t.Fatalf("got (%q, %q), want (1.6.6, 2.0.0-rc.4)", stable, pre)
	}

	for _, bad := range []string{
		`null`,
		`{}`,
		`not-json`,
		`[{"tag_name": "v2.0.0", "draft": false}]`,
		`[{"tag_name": "", "draft": false, "prerelease": false}]`,
	} {
		if _, _, err := parseUpgradeReleases([]byte(bad)); err == nil {
			t.Errorf("expected error for %s", bad)
		}
	}
}

func setupUpgradeCheckTest(t *testing.T, handler http.HandlerFunc) (clientHome string, nowPtr *time.Time) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	home := filepath.Join(t.TempDir(), "client")
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	origURL := upgradeReleaseListURL
	origClient := upgradeHTTPClient
	origAllowed := upgradeHostAllowed
	origHome := upgradeClientHome
	origNow := upgradeNow
	origDetect := upgradeDetectMethod
	origGOOS := upgradeGOOS
	origGOARCH := upgradeGOARCH
	origVersion := version.Version
	origPackaged := packaged

	upgradeReleaseListURL = srv.URL
	upgradeHTTPClient = srv.Client()
	upgradeHostAllowed = func(*url.URL) bool { return true }
	upgradeClientHome = func() (string, error) { return home, nil }
	upgradeNow = func() time.Time { return now }
	upgradeDetectMethod = func() (InstallMethod, string) { return InstallMethodHomebrew, BrewFormulaBeta }
	upgradeGOOS = func() string { return "linux" }
	upgradeGOARCH = func() string { return "amd64" }
	version.Version = "2.0.0-rc.3"
	packaged = func() bool { return false }

	t.Cleanup(func() {
		upgradeReleaseListURL = origURL
		upgradeHTTPClient = origClient
		upgradeHostAllowed = origAllowed
		upgradeClientHome = origHome
		upgradeNow = origNow
		upgradeDetectMethod = origDetect
		upgradeGOOS = origGOOS
		upgradeGOARCH = origGOARCH
		version.Version = origVersion
		packaged = origPackaged
	})

	return home, &now
}

func TestCheckUpgradeReminderSkips(t *testing.T) {
	var hits atomic.Int32
	_, _ = setupUpgradeCheckTest(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[{"tag_name":"v2.0.0","draft":false,"prerelease":false}]`))
	})

	t.Run("dev_and_commits_ahead", func(t *testing.T) {
		for _, v := range []string{"dev", "2.0.0-5-gabc123", "2.0.0-rc.4-2-gabc123"} {
			version.Version = v
			rem, err := CheckUpgradeReminder(t.Context())
			if err != nil || rem != nil {
				t.Fatalf("version %s: got (%v, %v), want (nil, nil)", v, rem, err)
			}
		}
		if hits.Load() != 0 {
			t.Fatalf("expected 0 requests, got %d", hits.Load())
		}
	})

	t.Run("store_install", func(t *testing.T) {
		version.Version = "2.0.0-rc.3"
		upgradeDetectMethod = func() (InstallMethod, string) { return InstallMethodStore, "" }
		rem, err := CheckUpgradeReminder(t.Context())
		if err != nil || rem != nil || hits.Load() != 0 {
			t.Fatalf("store: got (%v, %v, hits=%d), want (nil, nil, 0)", rem, err, hits.Load())
		}
	})

	t.Run("winget_install", func(t *testing.T) {
		version.Version = "2.0.0-rc.3"
		upgradeDetectMethod = func() (InstallMethod, string) { return InstallMethodWinget, "" }
		rem, err := CheckUpgradeReminder(t.Context())
		if err != nil || rem != nil || hits.Load() != 0 {
			t.Fatalf("winget: got (%v, %v, hits=%d), want (nil, nil, 0)", rem, err, hits.Load())
		}
	})

	t.Run("host_install_policy", func(t *testing.T) {
		version.Version = "2.0.0-rc.3"
		upgradeDetectMethod = func() (InstallMethod, string) { return InstallMethodHomebrew, BrewFormulaBeta }
		for _, pol := range []HostInstallPolicy{
			{IgnoreHomebrewKander: true},
			{NoServer: true},
			{NoWorkerService: true},
		} {
			RestoreHostInstallPolicyForTest(t)
			hostInstallPolicy.Store(&pol)
			rem, err := CheckUpgradeReminder(t.Context())
			if err != nil || rem != nil || hits.Load() != 0 {
				t.Fatalf("policy %+v: got (%v, %v, hits=%d), want (nil, nil, 0)", pol, rem, err, hits.Load())
			}
		}
	})
}

func TestCheckUpgradeReminderCacheAndRecompare(t *testing.T) {
	var hits atomic.Int32
	var gotUA string
	home, nowPtr := setupUpgradeCheckTest(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[
			{"tag_name":"v2.0.0-rc.4","draft":false,"prerelease":true},
			{"tag_name":"v1.6.6","draft":false,"prerelease":false}
		]`))
	})

	rem, err := CheckUpgradeReminder(t.Context())
	if err != nil || rem == nil {
		t.Fatalf("first check got (%v, %v), want reminder", rem, err)
	}
	if rem.Target != "2.0.0-rc.4" || !rem.TargetPrerelease {
		t.Fatalf("unexpected target: %+v", rem)
	}
	if gotUA != "kander/2.0.0-rc.3" {
		t.Fatalf("User-Agent = %q, want kander/2.0.0-rc.3", gotUA)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1", hits.Load())
	}
	if _, err := os.Stat(upgradeCachePath(home)); err != nil {
		t.Fatalf("cache file missing: %v", err)
	}

	*nowPtr = nowPtr.Add(12 * time.Hour)
	rem2, err := CheckUpgradeReminder(t.Context())
	if err != nil || rem2 == nil || rem2.Target != "2.0.0-rc.4" {
		t.Fatalf("cached check got (%v, %v)", rem2, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected cached check to skip HTTP, hits = %d", hits.Load())
	}

	version.Version = "2.0.0-rc.4"
	rem3, err := CheckUpgradeReminder(t.Context())
	if err != nil || rem3 != nil {
		t.Fatalf("upgraded check got (%v, %v), want (nil, nil)", rem3, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected re-compare from cache, hits = %d", hits.Load())
	}

	*nowPtr = nowPtr.Add(13 * time.Hour)
	version.Version = "2.0.0-rc.3"
	rem4, err := CheckUpgradeReminder(t.Context())
	if err != nil || rem4 == nil || hits.Load() != 2 {
		t.Fatalf("expired cache check got (%v, %v, hits=%d), want hits=2", rem4, err, hits.Load())
	}
}

func TestCheckUpgradeReminderHomebrewChannelMatrix(t *testing.T) {
	var body atomic.Value
	var hits atomic.Int32
	body.Store(`[
		{"tag_name":"v2.0.3","draft":false,"prerelease":false},
		{"tag_name":"v2.0.0-rc.6","draft":false,"prerelease":true}
	]`)
	_, nowPtr := setupUpgradeCheckTest(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body.Load().(string)))
	})

	const (
		wantStableCmd = "brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander && hash -r"
		wantBetaCmd   = "brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander-beta && hash -r"
	)

	assertCheck := func(t *testing.T, method InstallMethod, formula, cur, wantTarget string, wantPre bool, wantCmd string) {
		t.Helper()
		upgradeDetectMethod = func() (InstallMethod, string) { return method, formula }
		version.Version = cur
		rem, err := CheckUpgradeReminder(t.Context())
		if err != nil {
			t.Fatalf("CheckUpgradeReminder error: %v", err)
		}
		if wantTarget == "" {
			if rem != nil {
				t.Fatalf("got reminder %+v, want nil", rem)
			}
			return
		}
		if rem == nil {
			t.Fatalf("got nil reminder, want target %s", wantTarget)
		}
		if rem.Target != wantTarget || rem.TargetPrerelease != wantPre || rem.Formula != formula || rem.Command != wantCmd {
			t.Fatalf("got %+v, want target=%s pre=%v formula=%s cmd=%q", rem, wantTarget, wantPre, formula, wantCmd)
		}
	}

	assertCheck(t, InstallMethodHomebrew, BrewFormulaBeta, "2.0.2", "2.0.3", false, wantBetaCmd)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaStable, "2.0.2", "2.0.3", false, wantStableCmd)
	if hits.Load() != 1 {
		t.Fatalf("expected second check to use cache, hits=%d", hits.Load())
	}

	*nowPtr = nowPtr.Add(25 * time.Hour)
	body.Store(`[
		{"tag_name":"v2.0.3","draft":false,"prerelease":false},
		{"tag_name":"v2.1.0-beta.1","draft":false,"prerelease":true}
	]`)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaBeta, "2.0.3", "2.1.0-beta.1", true, wantBetaCmd)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaBeta, "2.0.3", "2.1.0-beta.1", true, wantBetaCmd)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaStable, "2.0.3", "", false, "")
	assertCheck(t, InstallMethodDirect, "", "2.0.3", "", false, "")
	if hits.Load() != 2 {
		t.Fatalf("expected cache reuse across channel re-compares, hits=%d", hits.Load())
	}

	*nowPtr = nowPtr.Add(25 * time.Hour)
	body.Store(`[
		{"tag_name":"v2.0.4","draft":false,"prerelease":false},
		{"tag_name":"v2.1.0-beta.1","draft":false,"prerelease":true}
	]`)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaStable, "2.0.3", "2.0.4", false, wantStableCmd)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaBeta, "2.1.0-beta.1", "", false, "")
	assertCheck(t, InstallMethodHomebrew, BrewFormulaBeta, "2.0.3", "2.1.0-beta.1", true, wantBetaCmd)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaStable, "2.0.0-rc.4", "2.0.4", false, wantStableCmd)

	*nowPtr = nowPtr.Add(25 * time.Hour)
	body.Store(`[
		{"tag_name":"v2.0.4","draft":false,"prerelease":false},
		{"tag_name":"v2.1.0-beta.2","draft":false,"prerelease":true},
		{"tag_name":"v2.1.0-beta.10","draft":false,"prerelease":true},
		{"tag_name":"v2.1.0-rc.1","draft":false,"prerelease":true}
	]`)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaBeta, "2.1.0-beta.1", "2.1.0-rc.1", true, wantBetaCmd)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaBeta, "2.1.0-beta.2", "2.1.0-rc.1", true, wantBetaCmd)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaBeta, "2.1.0-beta.10", "2.1.0-rc.1", true, wantBetaCmd)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaStable, "2.0.4", "", false, "")

	*nowPtr = nowPtr.Add(25 * time.Hour)
	body.Store(`[
		{"tag_name":"v2.1.0","draft":false,"prerelease":false},
		{"tag_name":"v2.1.0-rc.1","draft":false,"prerelease":true},
		{"tag_name":"v2.0.4","draft":false,"prerelease":false}
	]`)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaBeta, "2.1.0-rc.1", "2.1.0", false, wantBetaCmd)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaStable, "2.0.4", "2.1.0", false, wantStableCmd)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaBeta, "2.1.0", "", false, "")
	assertCheck(t, InstallMethodHomebrew, BrewFormulaStable, "2.1.0", "", false, "")

	*nowPtr = nowPtr.Add(25 * time.Hour)
	body.Store(`[
		{"tag_name":"v1.6.6","draft":false,"prerelease":false},
		{"tag_name":"v2.0.0-rc.5","draft":false,"prerelease":true}
	]`)
	assertCheck(t, InstallMethodHomebrew, BrewFormulaStable, "2.0.0-rc.4", "", false, "")
}

func TestCheckUpgradeReminderIOFailureAndInvalidCache(t *testing.T) {
	var mode atomic.Int32
	var hits atomic.Int32
	home, _ := setupUpgradeCheckTest(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch mode.Load() {
		case 0:
			w.WriteHeader(http.StatusInternalServerError)
		case 1:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{broken json`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"tag_name":"v2.0.0","draft":false,"prerelease":false}]`))
		}
	})

	if rem, err := CheckUpgradeReminder(t.Context()); err == nil || rem != nil {
		t.Fatalf("HTTP 500: got (%v, %v), want (nil, err)", rem, err)
	}
	if _, err := os.Stat(upgradeCachePath(home)); !os.IsNotExist(err) {
		t.Fatalf("cache must not be written on HTTP failure")
	}

	mode.Store(1)
	if rem, err := CheckUpgradeReminder(t.Context()); err == nil || rem != nil {
		t.Fatalf("bad JSON: got (%v, %v), want (nil, err)", rem, err)
	}
	if _, err := os.Stat(upgradeCachePath(home)); !os.IsNotExist(err) {
		t.Fatalf("cache must not be written on decode failure")
	}

	expiredCtx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if rem, err := CheckUpgradeReminder(expiredCtx); err == nil || rem != nil {
		t.Fatalf("timeout: got (%v, %v), want (nil, err)", rem, err)
	}
	if _, err := os.Stat(upgradeCachePath(home)); !os.IsNotExist(err) {
		t.Fatalf("cache must not be written on timeout")
	}

	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(upgradeCachePath(home), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	mode.Store(2)
	rem, err := CheckUpgradeReminder(t.Context())
	if err != nil || rem == nil || rem.Target != "2.0.0" {
		t.Fatalf("invalid cache recovery got (%v, %v), want target 2.0.0", rem, err)
	}
	if hits.Load() != 3 {
		t.Fatalf("hits = %d, want 3", hits.Load())
	}
	data, err := os.ReadFile(upgradeCachePath(home))
	if err != nil {
		t.Fatal(err)
	}
	var saved upgradeCheckCache
	if err := json.Unmarshal(data, &saved); err != nil || saved.LatestStable != "2.0.0" {
		t.Fatalf("expected valid cache rewrite, got %s (%v)", string(data), err)
	}
}

func TestIsAllowedUpgradeHost(t *testing.T) {
	allowed := []string{
		"https://api.github.com/repos/dualface/kander/releases?per_page=100",
		"https://github.com/dualface/kander",
		"https://objects.githubusercontent.com/foo",
	}
	for _, raw := range allowed {
		u, _ := url.Parse(raw)
		if !isAllowedUpgradeHost(u) {
			t.Errorf("expected allowed: %s", raw)
		}
	}
	denied := []string{
		"http://api.github.com/repos/dualface/kander/releases",
		"https://evil.example.com/releases",
		"file:///etc/passwd",
	}
	for _, raw := range denied {
		u, _ := url.Parse(raw)
		if isAllowedUpgradeHost(u) {
			t.Errorf("expected denied: %s", raw)
		}
	}

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example.com/releases", http.StatusFound)
	}))
	defer redirectSrv.Close()
	client := newUpgradeHTTPClient(time.Second)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, redirectSrv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := client.Do(req); err == nil {
		resp.Body.Close()
		t.Fatalf("expected untrusted redirect to fail")
	}
}

func TestDetectInstallMethod(t *testing.T) {
	origPackaged := packaged
	origExe := lookupExecutable
	t.Cleanup(func() {
		packaged = origPackaged
		lookupExecutable = origExe
	})

	packaged = func() bool { return true }
	if m, f := DetectInstallMethod(); m != InstallMethodStore || f != "" {
		t.Fatalf("store: got (%q, %q)", m, f)
	}

	packaged = func() bool { return false }
	tmp := t.TempDir()

	if runtime.GOOS != "windows" {
		for _, tc := range []struct {
			formula string
			ver     string
		}{
			{BrewFormulaBeta, "2.0.0-rc.4"},
			{BrewFormulaBeta, "2.0.3"},
			{BrewFormulaStable, "2.0.3"},
		} {
			cellarBin := filepath.Join(tmp, "homebrew", "Cellar", tc.formula, tc.ver, "Kander.app", "Contents", "MacOS", binaryName())
			if err := os.MkdirAll(filepath.Dir(cellarBin), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cellarBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			lookupExecutable = func() (string, error) { return cellarBin, nil }
			if m, f := DetectInstallMethod(); m != InstallMethodHomebrew || f != tc.formula {
				t.Fatalf("homebrew %s %s: got (%q, %q)", tc.formula, tc.ver, m, f)
			}
		}
	}

	wgRoot := filepath.Join(tmp, "WinGet", "Packages")
	wgExe := filepath.Join(wgRoot, "Dualface.Kander_abc", binaryName())
	if err := os.MkdirAll(filepath.Dir(wgExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wgExe, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	SetWingetPackageRootsForTest(t, wgRoot)
	lookupExecutable = func() (string, error) { return wgExe, nil }
	if m, f := DetectInstallMethod(); m != InstallMethodWinget || f != "" {
		t.Fatalf("winget: got (%q, %q)", m, f)
	}

	directExe := filepath.Join(tmp, "bin", binaryName())
	if err := os.MkdirAll(filepath.Dir(directExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(directExe, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	lookupExecutable = func() (string, error) { return directExe, nil }
	if m, f := DetectInstallMethod(); m != InstallMethodDirect || f != "" {
		t.Fatalf("direct: got (%q, %q)", m, f)
	}
}

func TestBuildUpgradeReminderAllRows(t *testing.T) {
	cases := []struct {
		name             string
		goos, goarch     string
		method           InstallMethod
		installedFormula string
		current, target  string
		targetPrerelease bool
		wantCommand      string
		wantContains     []string
		wantNoteKeys     []string
	}{
		{
			name:             "brew_same_stable",
			goos:             "darwin",
			goarch:           "arm64",
			method:           InstallMethodHomebrew,
			installedFormula: BrewFormulaStable,
			current:          "2.0.0",
			target:           "2.0.1",
			targetPrerelease: false,
			wantCommand:      "brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander && hash -r",
			wantNoteKeys:     []string{"upgrade.note_exit_first", "upgrade.note_data_preserved"},
		},
		{
			name:             "brew_same_beta",
			goos:             "linux",
			goarch:           "amd64",
			method:           InstallMethodHomebrew,
			installedFormula: BrewFormulaBeta,
			current:          "2.0.0-rc.4",
			target:           "2.0.0-rc.5",
			targetPrerelease: true,
			wantCommand:      "brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander-beta && hash -r",
			wantNoteKeys:     []string{"upgrade.note_exit_first", "upgrade.note_data_preserved"},
		},
		{
			name:             "brew_beta_stable_target",
			goos:             "darwin",
			goarch:           "arm64",
			method:           InstallMethodHomebrew,
			installedFormula: BrewFormulaBeta,
			current:          "2.0.0-rc.4",
			target:           "2.0.0",
			targetPrerelease: false,
			wantCommand:      "brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander-beta && hash -r",
			wantNoteKeys:     []string{"upgrade.note_exit_first", "upgrade.note_data_preserved"},
		},
		{
			name:             "brew_beta_from_stable_to_prerelease",
			goos:             "linux",
			goarch:           "amd64",
			method:           InstallMethodHomebrew,
			installedFormula: BrewFormulaBeta,
			current:          "2.0.3",
			target:           "2.1.0-beta.1",
			targetPrerelease: true,
			wantCommand:      "brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander-beta && hash -r",
			wantNoteKeys:     []string{"upgrade.note_exit_first", "upgrade.note_data_preserved"},
		},
		{
			name:             "direct_linux_prerelease",
			goos:             "linux",
			goarch:           "amd64",
			method:           InstallMethodDirect,
			current:          "2.0.0-rc.4",
			target:           "2.0.0-rc.5",
			targetPrerelease: true,
			wantCommand:      "brew update && brew trust dualface/tap && kander uninstall --yes && hash -r && brew install dualface/tap/kander-beta",
			wantNoteKeys:     []string{"upgrade.note_exit_first", "upgrade.note_data_preserved", "upgrade.note_recommend_brew", "upgrade.note_manual_docs"},
		},
		{
			name:             "direct_darwin_stable",
			goos:             "darwin",
			goarch:           "arm64",
			method:           InstallMethodDirect,
			current:          "2.0.0",
			target:           "2.0.1",
			targetPrerelease: false,
			wantCommand:      "brew update && brew trust dualface/tap && kander uninstall --yes && hash -r && brew install dualface/tap/kander",
			wantNoteKeys:     []string{"upgrade.note_exit_first", "upgrade.note_data_preserved", "upgrade.note_recommend_brew", "upgrade.note_manual_docs"},
		},
		{
			name:             "direct_windows_amd64",
			goos:             "windows",
			goarch:           "amd64",
			method:           InstallMethodDirect,
			current:          "2.0.0-rc.4",
			target:           "2.0.0",
			targetPrerelease: false,
			wantContains:     []string{"$env:TEMP", "kander-windows-amd64.zip", "checksums.txt", "Get-FileHash -Algorithm SHA256", "throw", "Expand-Archive", "kander.exe", "install"},
			wantNoteKeys:     []string{"upgrade.note_exit_first", "upgrade.note_data_preserved", "upgrade.note_windows_powershell"},
		},
		{
			name:             "direct_windows_arm64",
			goos:             "windows",
			goarch:           "arm64",
			method:           InstallMethodDirect,
			current:          "2.0.0-rc.4",
			target:           "2.0.0-rc.5",
			targetPrerelease: true,
			wantContains:     []string{"kander-windows-arm64.zip", "v2.0.0-rc.5", "checksums.txt", "SHA256", "kander.exe"},
			wantNoteKeys:     []string{"upgrade.note_exit_first", "upgrade.note_data_preserved", "upgrade.note_windows_powershell"},
		},
	}

	forbidden := []string{"winget", "microsoft store", "msstore"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rem, ok := BuildUpgradeReminder(tc.goos, tc.goarch, tc.method, tc.installedFormula, tc.current, tc.target, tc.targetPrerelease)
			if !ok || rem == nil {
				t.Fatalf("expected reminder for %s", tc.name)
			}
			if tc.wantCommand != "" && rem.Command != tc.wantCommand {
				t.Errorf("command = %q, want %q", rem.Command, tc.wantCommand)
			}
			for _, sub := range tc.wantContains {
				if !strings.Contains(rem.Command, sub) {
					t.Errorf("command %q missing %q", rem.Command, sub)
				}
			}
			if tc.goos == "windows" {
				for _, r := range rem.Command {
					if r > 127 {
						t.Errorf("windows command contains non-ASCII rune %q", r)
					}
				}
			}
			if len(rem.Notes) != len(tc.wantNoteKeys) {
				t.Fatalf("notes len = %d, want %d", len(rem.Notes), len(tc.wantNoteKeys))
			}
			lowerCmd := strings.ToLower(rem.Command)
			for _, bad := range forbidden {
				if strings.Contains(lowerCmd, bad) {
					t.Errorf("command mentions forbidden %q: %s", bad, rem.Command)
				}
			}
			if tc.method == InstallMethodHomebrew {
				wantFormula := tc.installedFormula
				if wantFormula == "" {
					wantFormula = BrewFormulaStable
				}
				if rem.Formula != wantFormula || rem.TargetPrerelease != tc.targetPrerelease {
					t.Errorf("formula=%q targetPrerelease=%v, want (%q, %v)", rem.Formula, rem.TargetPrerelease, wantFormula, tc.targetPrerelease)
				}
				if strings.Contains(rem.Command, "uninstall") {
					t.Errorf("homebrew upgrade command must not uninstall: %q", rem.Command)
				}
			}
			for i, note := range rem.Notes {
				if note.Key != tc.wantNoteKeys[i] {
					t.Errorf("note[%d] = %q, want %q", i, note.Key, tc.wantNoteKeys[i])
				}
				for _, lang := range []string{"en", "cn", "tw", "ja", "ko"} {
					rendered := i18n.Text(lang, note.Key, note.Args...)
					if rendered == note.Key || rendered == "" {
						t.Errorf("untranslated note %s in %s", note.Key, lang)
					}
					lowerRendered := strings.ToLower(rendered)
					for _, bad := range forbidden {
						if strings.Contains(lowerRendered, bad) {
							t.Errorf("note %s in %s mentions forbidden %q: %s", note.Key, lang, bad, rendered)
						}
					}
				}
			}
		})
	}

	if rem, ok := BuildUpgradeReminder("linux", "amd64", InstallMethodHomebrew, "kander-other", "2.0.0", "2.0.1", false); ok || rem != nil {
		t.Fatalf("unknown homebrew formula should fail")
	}
	if rem, ok := BuildUpgradeReminder("linux", "amd64", InstallMethodHomebrew, BrewFormulaStable, "2.0.0-rc.4", "2.0.0-rc.5", true); ok || rem != nil {
		t.Fatalf("stable homebrew formula must reject prerelease target")
	}
	if rem, ok := BuildUpgradeReminder("windows", "386", InstallMethodDirect, "", "2.0.0", "2.0.1", false); ok || rem != nil {
		t.Fatalf("unsupported windows arch should fail")
	}
	if rem, ok := BuildUpgradeReminder("windows", "amd64", InstallMethodStore, "", "2.0.0", "2.0.1", false); ok || rem != nil {
		t.Fatalf("store install should fail")
	}
	if rem, ok := BuildUpgradeReminder("windows", "amd64", InstallMethodWinget, "", "2.0.0", "2.0.1", false); ok || rem != nil {
		t.Fatalf("winget install should fail")
	}
}

func TestDirectUpgradeCommandStopsOnBrewFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	rem, ok := BuildUpgradeReminder("linux", "amd64", InstallMethodDirect, "", "2.0.0-rc.4", "2.0.0-rc.5", true)
	if !ok || rem == nil {
		t.Fatalf("expected direct linux reminder")
	}

	cases := []struct {
		name     string
		hasBrew  bool
		failStep string
		wantErr  bool
		wantLog  string
	}{
		{
			name:    "missing_brew",
			hasBrew: false,
			wantErr: true,
			wantLog: "",
		},
		{
			name:     "brew_update_fails",
			hasBrew:  true,
			failStep: "update",
			wantErr:  true,
			wantLog:  "brew update\n",
		},
		{
			name:     "brew_trust_fails",
			hasBrew:  true,
			failStep: "trust",
			wantErr:  true,
			wantLog:  "brew update\nbrew trust dualface/tap\n",
		},
		{
			name:    "all_succeed",
			hasBrew: true,
			wantErr: false,
			wantLog: "brew update\nbrew trust dualface/tap\nkander uninstall --yes\nbrew install dualface/tap/kander-beta\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			binDir := filepath.Join(dir, "bin")
			if err := os.MkdirAll(binDir, 0o755); err != nil {
				t.Fatal(err)
			}
			logFile := filepath.Join(dir, "calls.log")
			kanderScript := "#!/bin/sh\nprintf 'kander %s\\n' \"$*\" >> \"$CALL_LOG\"\n"
			if err := os.WriteFile(filepath.Join(binDir, "kander"), []byte(kanderScript), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.hasBrew {
				brewScript := "#!/bin/sh\nprintf 'brew %s\\n' \"$*\" >> \"$CALL_LOG\"\nif [ \"$1\" = \"$FAIL_STEP\" ]; then exit 1; fi\n"
				if err := os.WriteFile(filepath.Join(binDir, "brew"), []byte(brewScript), 0o755); err != nil {
					t.Fatal(err)
				}
			}

			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", rem.Command)
			cmd.Env = []string{
				"PATH=" + binDir,
				"CALL_LOG=" + logFile,
				"FAIL_STEP=" + tc.failStep,
			}
			err := cmd.Run()
			if tc.wantErr && err == nil {
				t.Fatalf("expected command to fail")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected command to succeed, got %v", err)
			}
			gotBytes, readErr := os.ReadFile(logFile)
			if readErr != nil && !os.IsNotExist(readErr) {
				t.Fatal(readErr)
			}
			if string(gotBytes) != tc.wantLog {
				t.Fatalf("calls log = %q, want %q", string(gotBytes), tc.wantLog)
			}
		})
	}
}

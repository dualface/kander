package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/rulesource"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/dualface/kander/v2/rules"
)

func buildTestRulesArchive(t *testing.T, rulesVer string, rev int, minKanderVer string, extraContent string) ([]byte, string, string) {
	t.Helper()
	files := map[string][]byte{}
	hashes := map[string]string{}
	for _, name := range rules.Names() {
		data, err := rules.File(name)
		testassert.NoErr(t, err)
		if name == "KANDER-AGENTS.md" && extraContent != "" {
			data = append(append([]byte(nil), data...), []byte("\n"+extraContent+"\n")...)
		}
		files[name] = data
		hashes[name] = rulespack.SHA256Hex(data)
	}
	archive, sum, err := rulespack.Pack(rulespack.Manifest{
		Schema:           rulespack.SchemaVersion,
		RulesVersion:     rulesVer,
		Revision:         rev,
		MinKanderVersion: minKanderVer,
		CreatedAt:        "2026-12-31T12:00:00Z",
		BaseCommit:       strings.Repeat("1", 40),
		SourceCommits:    []string{strings.Repeat("2", 40)},
		Changelog:        "- test update",
		Files:            hashes,
	}, files)
	testassert.NoErr(t, err)
	assetName, err := rulespack.AssetName(rulesVer, rev)
	testassert.NoErr(t, err)
	return archive, sum, assetName
}

func rulesReleaseServer(t *testing.T, releasesJSON func(baseURL string) string, assets map[string][]byte) *rulesource.Client {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(releasesJSON(srv.URL)))
			return
		}
		if data, ok := assets[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return &rulesource.Client{
		ReleaseListURL: srv.URL + "/releases",
		ListClient:     srv.Client(),
		DownloadClient: srv.Client(),
		HostAllowed:    func(*url.URL) bool { return true },
	}
}

func TestUpdateRulesOnUpToDateAndManualAndStore(t *testing.T) {
	t.Run("direct up_to_date installs rules package and populates JSON", func(t *testing.T) {
		u, _ := directFixture(t, "linux", "amd64")
		version.Version = "2.0.1"
		archive, digest, assetName := buildTestRulesArchive(t, "2.0.1", 1, "2.0.1", "updated line")
		u.rulesClient = rulesReleaseServer(t, func(base string) string {
			return fmt.Sprintf(`[{"tag_name":"v2.0.1","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%s"}]}]`,
				assetName, base+"/"+assetName, len(archive), digest)
		}, map[string][]byte{"/" + assetName: archive})

		r, err := u.run(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, r.Status, "up_to_date")
		testassert.True(t, r.Rules != nil, "expected rules result")
		testassert.Eq(t, r.Rules.Status, "updated")
		testassert.Eq(t, r.Rules.Previous, "2.0.1")
		testassert.Eq(t, r.Rules.Current, "2.0.1-r1")
		testassert.True(t, r.Rules.ChangedFiles > 0, "expected changed files > 0")

		raw, err := json.Marshal(r)
		testassert.NoErr(t, err)
		var decoded map[string]any
		testassert.NoErr(t, json.Unmarshal(raw, &decoded))
		testassert.Eq(t, decoded["status"], "up_to_date")
		rulesObj, ok := decoded["rules"].(map[string]any)
		testassert.True(t, ok, "expected rules object in JSON")
		testassert.Eq(t, rulesObj["status"], "updated")
		testassert.Eq(t, rulesObj["previous"], "2.0.1")
		testassert.Eq(t, rulesObj["current"], "2.0.1-r1")

		r2, err := u.run(t.Context())
		testassert.NoErr(t, err)
		testassert.True(t, r2.Rules != nil, "expected rules result on second run")
		testassert.Eq(t, r2.Rules.Status, "up_to_date")
		testassert.Eq(t, r2.Rules.ChangedFiles, 0)
	})

	t.Run("direct updated skips rules package", func(t *testing.T) {
		u, _ := directFixture(t, "linux", "amd64")
		called := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			called = true
			http.Error(w, "should not be called", http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		u.rulesClient = &rulesource.Client{
			ReleaseListURL: srv.URL,
			ListClient:     srv.Client(),
			DownloadClient: srv.Client(),
			HostAllowed:    func(*url.URL) bool { return true },
		}
		r, err := u.run(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, r.Status, "updated")
		testassert.True(t, r.Rules == nil, "updated binary must not process rules")
		testassert.False(t, called, "rules server must not be called when binary updated")
	})

	t.Run("winget manual installs rules package", func(t *testing.T) {
		setupInstallHome(t)
		old := version.Version
		version.Version = "2.0.8"
		t.Cleanup(func() { version.Version = old })
		root, exe := wingetFixture(t, WingetPackageStable)
		SetWingetPackageRootsForTest(t, root)
		mockCurrentBinary(t, exe)

		archive, digest, assetName := buildTestRulesArchive(t, "2.0.8", 1, "2.0.8", "winget rule update")
		u := updater{
			rulesClient: rulesReleaseServer(t, func(base string) string {
				return fmt.Sprintf(`[{"tag_name":"v2.0.8","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%s"}]}]`,
					assetName, base+"/"+assetName, len(archive), digest)
			}, map[string][]byte{"/" + assetName: archive}),
		}
		r, err := u.run(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, r.Status, "manual")
		testassert.True(t, r.Rules != nil, "winget manual must update rules")
		testassert.Eq(t, r.Rules.Status, "updated")
		testassert.Eq(t, r.Rules.Current, "2.0.8-r1")
	})

	t.Run("store skips when unsupported and processes when supported", func(t *testing.T) {
		setupInstallHome(t)
		old := version.Version
		version.Version = "2.0.8"
		t.Cleanup(func() { version.Version = old })
		SetPackagedForTest(t, true)

		u := updater{store: func() error { return nil }}
		r, err := u.run(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, r.Status, "store_opened")
		testassert.True(t, r.Rules == nil, "store must skip rules when unsupported")

		archive, digest, assetName := buildTestRulesArchive(t, "2.0.8", 1, "2.0.8", "store supported")
		u.supportsRules = func() (bool, string) { return true, "" }
		u.rulesClient = rulesReleaseServer(t, func(base string) string {
			return fmt.Sprintf(`[{"tag_name":"v2.0.8","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%s"}]}]`,
				assetName, base+"/"+assetName, len(archive), digest)
		}, map[string][]byte{"/" + assetName: archive})
		r2, err := u.run(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, r2.Status, "store_opened")
		testassert.True(t, r2.Rules != nil, "store must process rules when SupportsOnlineRulesUpdate returns true")
		testassert.Eq(t, r2.Rules.Status, "updated")
	})
}

func TestUpdateRulesRepairAndFailures(t *testing.T) {
	t.Run("reinstalls current package when file missing or modified and backs up modified file", func(t *testing.T) {
		u, _ := directFixture(t, "linux", "amd64")
		version.Version = "2.0.1"
		archive, digest, assetName := buildTestRulesArchive(t, "2.0.1", 1, "2.0.1", "v1 content")
		u.rulesClient = rulesReleaseServer(t, func(base string) string {
			return fmt.Sprintf(`[{"tag_name":"v2.0.1","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%s"}]}]`,
				assetName, base+"/"+assetName, len(archive), digest)
		}, map[string][]byte{"/" + assetName: archive})

		r, err := u.run(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, r.Rules.Status, "updated")

		paths, err := config.GlobalInstallPaths()
		testassert.NoErr(t, err)
		targetFile := filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")
		testkit.WriteFile(t, targetFile, "user local edit\n")

		rRepair, err := u.run(t.Context())
		testassert.NoErr(t, err)
		testassert.True(t, rRepair.Rules != nil, "expected repair result")
		testassert.Eq(t, rRepair.Rules.Status, "updated")
		testassert.Eq(t, rRepair.Rules.BackedUp, 1)
		testassert.True(t, strings.Contains(testkit.ReadFile(t, targetFile), "v1 content"), "expected restored file")

		matches, err := filepath.Glob(filepath.Join(paths.RulesDir, "KANDER-AGENTS.md.backup-*"))
		testassert.NoErr(t, err)
		testassert.Len(t, matches, 1)
		testassert.Eq(t, testkit.ReadFile(t, matches[0]), "user local edit\n")

		testassert.NoErr(t, os.Remove(targetFile))
		rMissing, err := u.run(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, rMissing.Rules.Status, "updated")
		testassert.True(t, strings.Contains(testkit.ReadFile(t, targetFile), "v1 content"), "expected missing file restored")
	})

	t.Run("digest mismatch fails and leaves existing rules unchanged", func(t *testing.T) {
		u, _ := directFixture(t, "linux", "amd64")
		version.Version = "2.0.1"
		paths, err := config.GlobalInstallPaths()
		testassert.NoErr(t, err)
		sentinel := filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")
		testkit.WriteFile(t, sentinel, "existing rules\n")

		archive, _, assetName := buildTestRulesArchive(t, "2.0.1", 1, "2.0.1", "new content")
		badDigest := strings.Repeat("f", 64)
		u.rulesClient = rulesReleaseServer(t, func(base string) string {
			return fmt.Sprintf(`[{"tag_name":"v2.0.1","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%s"}]}]`,
				assetName, base+"/"+assetName, len(archive), badDigest)
		}, map[string][]byte{"/" + assetName: archive})

		_, err = u.run(t.Context())
		testassert.Err(t, err)
		testassert.Eq(t, testkit.ReadFile(t, sentinel), "existing rules\n")
	})

	t.Run("unsupported install skips rules and preserves output", func(t *testing.T) {
		u, _ := directFixture(t, "linux", "amd64")
		version.Version = "2.0.1"
		u.supportsRules = func() (bool, string) { return false, "unsupported" }
		r, err := u.run(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, r.Status, "up_to_date")
		testassert.True(t, r.Rules == nil, "unsupported install must skip rules")
	})

	t.Run("io-failure when GitHub unavailable preserves direct binary upgrade failure", func(t *testing.T) {
		u, path := directFixture(t, "linux", "amd64")
		setupUpgradeCheckTest(t, func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		})
		version.Version = "2.0.0"
		_, err := u.run(t.Context())
		testassert.Err(t, err)
		testassert.Eq(t, testkit.ReadFile(t, path), "2.0.0")
	})

	t.Run("io-failure on rules fetch preserves winget and homebrew binary output and JSON fields", func(t *testing.T) {
		setupInstallHome(t)
		config.BindConfigLanguage(&config.Config{Language: "en"})
		t.Cleanup(func() { config.BindConfigLanguage(nil) })

		srv503 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv503.Close)
		failClient := &rulesource.Client{
			ReleaseListURL: srv503.URL,
			ListClient:     srv503.Client(),
			DownloadClient: srv503.Client(),
			HostAllowed:    func(*url.URL) bool { return true },
		}

		runWithUpdater := func(u updater, args ...string) (int, string, string) {
			cmd := &cobra.Command{
				Use: "update",
				RunE: func(c *cobra.Command, _ []string) error {
					res, err := u.run(c.Context())
					return finishUpdate(res, err, os.Stdout)
				},
			}
			return commandtest.Capture(func() int { return commandtest.Run(cmd, args...) })
		}

		old := version.Version
		version.Version = "2.0.8"
		t.Cleanup(func() { version.Version = old })

		root, exe := wingetFixture(t, WingetPackageStable)
		SetWingetPackageRootsForTest(t, root)
		mockCurrentBinary(t, exe)
		wingetU := updater{rulesClient: failClient}

		code, stdout, stderr := runWithUpdater(wingetU)
		testassert.NotEq(t, code, 0)
		wantCmd := "winget upgrade --id " + WingetPackageStable + " --exact"
		testassert.True(t, strings.Contains(stdout, wantCmd), "winget stdout missing command: %q", stdout)
		testassert.True(t, strings.Contains(stderr, "HTTP 503"), "winget stderr missing 503 reason: %q", stderr)

		codeJSON, stdoutJSON, _ := runWithUpdater(wingetU, "--json")
		testassert.NotEq(t, codeJSON, 0)
		var decoded map[string]any
		testassert.NoErr(t, json.Unmarshal([]byte(stdoutJSON), &decoded))
		testassert.Eq(t, fmt.Sprint(decoded["method"]), string(InstallMethodWinget))
		testassert.Eq(t, fmt.Sprint(decoded["status"]), "manual")
		testassert.Eq(t, fmt.Sprint(decoded["command"]), wantCmd)
		rulesObj, ok := decoded["rules"].(map[string]any)
		testassert.True(t, ok, "expected rules object in failed JSON: %s", stdoutJSON)
		testassert.Eq(t, fmt.Sprint(rulesObj["status"]), "failed")
		testassert.True(t, strings.Contains(fmt.Sprint(rulesObj["message"]), "HTTP 503"), "rules.message missing 503: %v", rulesObj["message"])

		prefix := t.TempDir()
		mockCurrentBinary(t, writeFakeKander(t, filepath.Join(prefix, "Cellar", BrewFormulaStable, "2.0.8", "bin")))
		brewU := updater{
			brew:        func(context.Context, string, ...string) error { return nil },
			probe:       func(string) string { return "2.0.8" },
			rulesClient: failClient,
		}
		codeBrew, stdoutBrew, stderrBrew := runWithUpdater(brewU)
		testassert.NotEq(t, codeBrew, 0)
		testassert.True(t, strings.Contains(stdoutBrew, "Kander 2.0.8 is up to date"), "brew stdout missing up_to_date message: %q", stdoutBrew)
		testassert.True(t, strings.Contains(stderrBrew, "HTTP 503"), "brew stderr missing 503 reason: %q", stderrBrew)
	})
}

func buildRawRulesArchive(t *testing.T, manifestJSON []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	gw.Header.ModTime = time.Time{}
	gw.Header.OS = 255
	tw := tar.NewWriter(gw)
	hdr := &tar.Header{
		Typeflag: tar.TypeReg,
		Name:     rulespack.ManifestEntryName,
		Size:     int64(len(manifestJSON)),
		Mode:     0o644,
		ModTime:  time.Unix(0, 0).UTC(),
	}
	testassert.NoErr(t, tw.WriteHeader(hdr))
	_, err := tw.Write(manifestJSON)
	testassert.NoErr(t, err)
	testassert.NoErr(t, tw.Close())
	testassert.NoErr(t, gw.Close())
	data := buf.Bytes()
	return data, rulespack.SHA256Hex(data)
}

func TestUpdateRulesHigherVersionFailuresAndRepairMissing(t *testing.T) {
	runUpdateCLI := func(u updater, args ...string) (int, string, string) {
		cmd := &cobra.Command{
			Use: "update",
			RunE: func(c *cobra.Command, _ []string) error {
				res, err := u.run(c.Context())
				return finishUpdate(res, err, os.Stdout)
			},
		}
		return commandtest.Capture(func() int { return commandtest.Run(cmd, args...) })
	}

	t.Run("higher version download or parse failure continues to install applicable package", func(t *testing.T) {
		for _, mode := range []string{"download_error", "parse_error"} {
			t.Run(mode, func(t *testing.T) {
				u, _ := directFixture(t, "linux", "amd64")
				version.Version = "2.0.1"
				appArchive, appDigest, appName := buildTestRulesArchive(t, "2.0.1", 1, "2.0.1", "applicable content")
				higherName, err := rulespack.AssetName("2.2.0", 1)
				testassert.NoErr(t, err)

				higherAssets := map[string][]byte{"/" + appName: appArchive}
				higherDigest := strings.Repeat("a", 64)
				higherSize := 128
				if mode == "parse_error" {
					badData := []byte("not-a-valid-gzip-archive")
					higherAssets["/"+higherName] = badData
					higherDigest = rulespack.SHA256Hex(badData)
					higherSize = len(badData)
				}

				u.rulesClient = rulesReleaseServer(t, func(base string) string {
					return fmt.Sprintf(`[
						{"tag_name":"v2.2.0","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%s"}]},
						{"tag_name":"v2.0.1","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%s"}]}
					]`, higherName, base+"/"+higherName, higherSize, higherDigest, appName, base+"/"+appName, len(appArchive), appDigest)
				}, higherAssets)

				code, stdout, stderr := runUpdateCLI(u)
				testassert.Eq(t, code, 0, "stdout=%q stderr=%q", stdout, stderr)
				testassert.Contains(t, stdout, "2.0.1-r1")
			})
		}
	})

	t.Run("higher version download failure with no applicable package returns error", func(t *testing.T) {
		u, _ := directFixture(t, "linux", "amd64")
		version.Version = "2.0.1"
		higherName, err := rulespack.AssetName("2.2.0", 1)
		testassert.NoErr(t, err)
		u.rulesClient = rulesReleaseServer(t, func(base string) string {
			return fmt.Sprintf(`[{"tag_name":"v2.2.0","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":128,"digest":"sha256:%s"}]}]`,
				higherName, base+"/"+higherName, strings.Repeat("b", 64))
		}, map[string][]byte{})

		code, stdout, stderr := runUpdateCLI(u)
		testassert.NotEq(t, code, 0, "stdout=%q stderr=%q", stdout, stderr)
		testassert.Contains(t, stderr, "HTTP 404")
	})

	t.Run("higher version unsupported schema is skipped as inapplicable", func(t *testing.T) {
		u, _ := directFixture(t, "linux", "amd64")
		version.Version = "2.0.1"
		higherName, err := rulespack.AssetName("2.2.0", 1)
		testassert.NoErr(t, err)
		futureManifest := []byte(`{"schema":2,"rules_version":"2.2.0","revision":1,"min_kander_version":"2.2.0","created_at":"2026-12-31T12:00:00Z","files":["future-shape"]}`)
		futureArchive, futureDigest := buildRawRulesArchive(t, futureManifest)

		u.rulesClient = rulesReleaseServer(t, func(base string) string {
			return fmt.Sprintf(`[{"tag_name":"v2.2.0","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%s"}]}]`,
				higherName, base+"/"+higherName, len(futureArchive), futureDigest)
		}, map[string][]byte{"/" + higherName: futureArchive})

		r, err := u.run(t.Context())
		testassert.NoErr(t, err)
		testassert.True(t, r.Rules != nil, "expected rules result")
		testassert.Eq(t, r.Rules.Status, "up_to_date")
		code, stdout, stderr := runUpdateCLI(u)
		testassert.Eq(t, code, 0, "stdout=%q stderr=%q", stdout, stderr)
	})

	t.Run("equal version download or parse failure still errors and leaves rules unchanged", func(t *testing.T) {
		for _, mode := range []string{"download_error", "unsupported_schema"} {
			t.Run(mode, func(t *testing.T) {
				u, _ := directFixture(t, "linux", "amd64")
				version.Version = "2.0.1"
				paths, err := config.GlobalInstallPaths()
				testassert.NoErr(t, err)
				sentinel := filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")
				testkit.WriteFile(t, sentinel, "existing rules\n")

				eqName, err := rulespack.AssetName("2.0.1", 1)
				testassert.NoErr(t, err)
				assets := map[string][]byte{}
				digest := strings.Repeat("c", 64)
				size := 128
				if mode == "unsupported_schema" {
					futureManifest := []byte(`{"schema":2,"rules_version":"2.0.1","revision":1,"min_kander_version":"2.0.1","created_at":"2026-12-31T12:00:00Z","files":{}}`)
					archive, sum := buildRawRulesArchive(t, futureManifest)
					assets["/"+eqName] = archive
					digest = sum
					size = len(archive)
				}

				u.rulesClient = rulesReleaseServer(t, func(base string) string {
					return fmt.Sprintf(`[{"tag_name":"v2.0.1","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%s"}]}]`,
						eqName, base+"/"+eqName, size, digest)
				}, assets)

				code, _, _ := runUpdateCLI(u)
				testassert.NotEq(t, code, 0)
				testassert.Eq(t, testkit.ReadFile(t, sentinel), "existing rules\n")
			})
		}
	})

	t.Run("missing or modified file when installed package absent from releases errors instead of up_to_date", func(t *testing.T) {
		for _, mode := range []string{"missing", "modified"} {
			t.Run(mode, func(t *testing.T) {
				u, _ := directFixture(t, "linux", "amd64")
				config.BindConfigLanguage(&config.Config{Language: "en"})
				t.Cleanup(func() { config.BindConfigLanguage(nil) })
				version.Version = "2.0.1"
				archive, digest, assetName := buildTestRulesArchive(t, "2.0.1", 1, "2.0.1", "v1 content")
				u.rulesClient = rulesReleaseServer(t, func(base string) string {
					return fmt.Sprintf(`[{"tag_name":"v2.0.1","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%s"}]}]`,
						assetName, base+"/"+assetName, len(archive), digest)
				}, map[string][]byte{"/" + assetName: archive})

				r, err := u.run(t.Context())
				testassert.NoErr(t, err)
				testassert.Eq(t, r.Rules.Status, "updated")

				paths, err := config.GlobalInstallPaths()
				testassert.NoErr(t, err)
				targetFile := filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")
				if mode == "missing" {
					testassert.NoErr(t, os.Remove(targetFile))
				} else {
					testkit.WriteFile(t, targetFile, "tampered\n")
				}

				u.rulesClient = rulesReleaseServer(t, func(string) string { return `[]` }, map[string][]byte{})
				code, stdout, stderr := runUpdateCLI(u)
				testassert.NotEq(t, code, 0, "stdout=%q stderr=%q", stdout, stderr)
				testassert.Contains(t, stderr, "2.0.1-r1")
				testassert.NotContains(t, stdout, "up to date\nRules 2.0.1-r1 are up to date")
				testassert.NotContains(t, stdout, "Rules 2.0.1-r1 are up to date")
			})
		}
	})

	t.Run("higher version download failure takes precedence over repair missing", func(t *testing.T) {
		for _, tc := range []struct {
			name         string
			installedVer string
		}{
			{name: "installed_higher_version_present_in_releases", installedVer: "2.2.0"},
			{name: "installed_equal_version_absent_from_releases", installedVer: "2.0.1"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				u, _ := directFixture(t, "linux", "amd64")
				config.BindConfigLanguage(&config.Config{Language: "en"})
				t.Cleanup(func() { config.BindConfigLanguage(nil) })
				version.Version = "2.0.1"

				archive, digest, assetName := buildTestRulesArchive(t, tc.installedVer, 1, "2.0.1", "installed content")
				u.rulesClient = rulesReleaseServer(t, func(base string) string {
					return fmt.Sprintf(`[{"tag_name":"v%s","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%s"}]}]`,
						tc.installedVer, assetName, base+"/"+assetName, len(archive), digest)
				}, map[string][]byte{"/" + assetName: archive})
				r, err := u.run(t.Context())
				testassert.NoErr(t, err)
				testassert.Eq(t, r.Rules.Status, "updated")

				paths, err := config.GlobalInstallPaths()
				testassert.NoErr(t, err)
				testassert.NoErr(t, os.Remove(filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")))

				higherName, err := rulespack.AssetName("2.2.0", 1)
				testassert.NoErr(t, err)
				u.rulesClient = rulesReleaseServer(t, func(base string) string {
					return fmt.Sprintf(`[{"tag_name":"v2.2.0","draft":false,"prerelease":false,"assets":[{"name":%q,"browser_download_url":%q,"size":128,"digest":"sha256:%s"}]}]`,
						higherName, base+"/"+higherName, strings.Repeat("d", 64))
				}, map[string][]byte{})

				code, stdout, stderr := runUpdateCLI(u)
				testassert.NotEq(t, code, 0, "stdout=%q stderr=%q", stdout, stderr)
				testassert.Contains(t, stderr, "HTTP 404")
				if tc.installedVer == "2.2.0" {
					testassert.NotContains(t, stderr, "was not found in releases")
				}
			})
		}
	})
}

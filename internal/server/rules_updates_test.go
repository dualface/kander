package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/rulesource"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
)

func buildTestRulesArchive(t *testing.T, rulesVersion string, rev int, minKander, changelog string, files map[string][]byte) (string, []byte, string) {
	t.Helper()
	if len(files) == 0 {
		files = map[string][]byte{"KANDER-AGENTS.md": []byte("# Rules " + rulesVersion + "\n")}
	}
	name, err := rulespack.AssetName(rulesVersion, rev)
	testassert.NoErr(t, err)
	archive, digest, err := rulespack.Pack(rulespack.Manifest{
		Schema:           rulespack.SchemaVersion,
		RulesVersion:     rulesVersion,
		Revision:         rev,
		MinKanderVersion: minKander,
		CreatedAt:        "2026-12-31T18:00:00Z",
		BaseCommit:       "087d1bc9cc6d36e846d82ede39007a9a80e45149",
		SourceCommits:    []string{"087d1bc9cc6d36e846d82ede39007a9a80e45149"},
		Changelog:        changelog,
	}, files)
	testassert.NoErr(t, err)
	return name, archive, digest
}

func doRulesHTTP(t *testing.T, handler http.Handler, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		testassert.NoErr(t, err)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, reader)
	req.Header.Set(api.HeaderProtocol, fmt.Sprintf("%d", api.ProtocolVersion))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestSelectRulesOffer(t *testing.T) {
	t.Parallel()
	pkgs := []api.RulesPackageSummary{
		{Name: "kander-rules-2.0.8-r1.tar.gz", RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", SHA256: strings.Repeat("a", 64), Changelog: "2.0.8 r1"},
		{Name: "kander-rules-2.0.8-r2.tar.gz", RulesVersion: "2.0.8", Revision: 2, MinKanderVersion: "2.0.8", SHA256: strings.Repeat("b", 64), Changelog: "2.0.8 r2"},
		{Name: "kander-rules-2.1.0-rc.1-r1.tar.gz", RulesVersion: "2.1.0-rc.1", Revision: 1, MinKanderVersion: "2.1.0-rc.1", SHA256: strings.Repeat("c", 64), Changelog: "rc1"},
		{Name: "kander-rules-2.2.0-r1.tar.gz", RulesVersion: "2.2.0", Revision: 1, MinKanderVersion: "2.2.0", SHA256: strings.Repeat("d", 64), Changelog: "2.2.0 r1"},
	}

	t.Run("disabled returns enabled false and none", func(t *testing.T) {
		got := SelectRulesOffer(false, pkgs, "2.0.8")
		testassert.False(t, got.Enabled)
		testassert.Eq(t, got.Status, api.RulesOfferNone)
		testassert.Nil(t, got.Package)
	})

	t.Run("dev version returns none", func(t *testing.T) {
		for _, dev := range []string{"dev", "2.0.8-dev", "2.0.8-3-gabcdef1", ""} {
			got := SelectRulesOffer(true, pkgs, dev)
			testassert.True(t, got.Enabled)
			testassert.Eq(t, got.Status, api.RulesOfferNone)
			testassert.Nil(t, got.Package)
		}
	})

	t.Run("returns newest applicable package", func(t *testing.T) {
		got := SelectRulesOffer(true, pkgs, "2.0.8")
		testassert.True(t, got.Enabled)
		testassert.Eq(t, got.Status, api.RulesOfferAvailable)
		testassert.NotNil(t, got.Package)
		testassert.Eq(t, got.Package.Name, "kander-rules-2.0.8-r2.tar.gz")
	})

	t.Run("returns newest kander_too_old when none applicable", func(t *testing.T) {
		got := SelectRulesOffer(true, pkgs, "2.0.5")
		testassert.Eq(t, got.Status, api.RulesOfferKanderTooOld)
		testassert.NotNil(t, got.Package)
		testassert.Eq(t, got.Package.Name, "kander-rules-2.2.0-r1.tar.gz")
	})

	t.Run("stable request excludes prerelease packages from kander_too_old", func(t *testing.T) {
		preOnly := []api.RulesPackageSummary{
			{Name: "kander-rules-2.1.0-rc.1-r1.tar.gz", RulesVersion: "2.1.0-rc.1", Revision: 1, MinKanderVersion: "2.1.0-rc.1", SHA256: strings.Repeat("c", 64)},
		}
		gotStable := SelectRulesOffer(true, preOnly, "2.0.8")
		testassert.Eq(t, gotStable.Status, api.RulesOfferNone)
		testassert.Nil(t, gotStable.Package)

		gotPre := SelectRulesOffer(true, preOnly, "2.0.8-rc.1")
		testassert.Eq(t, gotPre.Status, api.RulesOfferKanderTooOld)
		testassert.NotNil(t, gotPre.Package)
		testassert.Eq(t, gotPre.Package.Name, "kander-rules-2.1.0-rc.1-r1.tar.gz")
	})

	t.Run("newer running version than all packages returns none", func(t *testing.T) {
		got := SelectRulesOffer(true, pkgs, "3.0.0")
		testassert.Eq(t, got.Status, api.RulesOfferNone)
		testassert.Nil(t, got.Package)
	})
}

func TestRulesUpdatesScheduleIntervalAndHourlyCheck(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	nowMu := sync.Mutex{}
	current := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)

	var (
		mu        sync.Mutex
		intervals []time.Duration
		triggers  []chan time.Time
		checks    int
	)
	checkDoneCh := make(chan struct{}, 8)
	timerCreated := make(chan struct{}, 8)

	name1, arch1, sum1 := buildTestRulesArchive(t, "2.1.0", 1, "2.1.0", "first release", nil)

	s, err := Open(Options{
		DataDir:         dir,
		Version:         "2.1.0",
		Now:             func() time.Time { nowMu.Lock(); defer nowMu.Unlock(); return current },
		RulesAutoUpdate: true,
		rulesAutoUpdateConfig: func() bool {
			return true
		},
		rulesAfter: func(d time.Duration) (<-chan time.Time, func()) {
			ch := make(chan time.Time, 1)
			mu.Lock()
			intervals = append(intervals, d)
			triggers = append(triggers, ch)
			mu.Unlock()
			timerCreated <- struct{}{}
			return ch, func() {}
		},
		rulesListReleases: func(_ context.Context, etag string) (rulesource.ReleaseListResult, error) {
			mu.Lock()
			checks++
			n := checks
			mu.Unlock()
			if n > 1 && etag == `"e1"` {
				return rulesource.ReleaseListResult{NotModified: true, ETag: `"e1"`}, nil
			}
			return rulesource.ReleaseListResult{
				ETag: `"e1"`,
				Assets: []rulesource.Asset{{
					Name: name1, RulesVersion: "2.1.0", Revision: 1,
					DownloadURL: "https://github.com/dualface/kander/releases/download/v2.1.0/" + name1,
					Size:        int64(len(arch1)), SHA256: sum1,
				}},
			}, nil
		},
		rulesDownloadAsset: func(_ context.Context, asset rulesource.Asset) ([]byte, error) {
			testassert.Eq(t, asset.Name, name1)
			return arch1, nil
		},
		rulesCheckDone: func() {
			checkDoneCh <- struct{}{}
		},
	})
	testassert.NoErr(t, err)
	defer s.Close()

	select {
	case <-checkDoneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("initial startup check did not run")
	}
	select {
	case <-timerCreated:
	case <-time.After(5 * time.Second):
		t.Fatal("hourly timer was not scheduled")
	}

	mu.Lock()
	testassert.Eq(t, checks, 1)
	testassert.Len(t, intervals, 1)
	testassert.Eq(t, intervals[0], time.Hour)
	firstTrigger := triggers[0]
	mu.Unlock()

	nowMu.Lock()
	current = current.Add(time.Hour)
	nextTime := current
	nowMu.Unlock()
	firstTrigger <- nextTime

	select {
	case <-checkDoneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("second hourly check did not run")
	}
	select {
	case <-timerCreated:
	case <-time.After(5 * time.Second):
		t.Fatal("second hourly timer was not scheduled")
	}

	mu.Lock()
	testassert.Eq(t, checks, 2)
	testassert.Len(t, intervals, 2)
	testassert.Eq(t, intervals[1], time.Hour)
	mu.Unlock()
}

func TestRulesUpdatesSelectionMinVersionMaxRevisionCap32AndDigestValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	archives := map[string][]byte{}
	var assets []rulesource.Asset

	nOld, aOld, sOld := buildTestRulesArchive(t, "2.0.5", 1, "2.0.5", "old", nil)
	archives[nOld] = aOld
	assets = append(assets, rulesource.Asset{Name: nOld, RulesVersion: "2.0.5", Revision: 1, DownloadURL: "https://github.com/" + nOld, Size: int64(len(aOld)), SHA256: sOld})

	nR1, aR1, sR1 := buildTestRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", nil)
	nR2, aR2, sR2 := buildTestRulesArchive(t, "2.0.8", 2, "2.0.8", "r2", nil)
	archives[nR1], archives[nR2] = aR1, aR2
	assets = append(assets,
		rulesource.Asset{Name: nR1, RulesVersion: "2.0.8", Revision: 1, DownloadURL: "https://github.com/" + nR1, Size: int64(len(aR1)), SHA256: sR1},
		rulesource.Asset{Name: nR2, RulesVersion: "2.0.8", Revision: 2, DownloadURL: "https://github.com/" + nR2, Size: int64(len(aR2)), SHA256: sR2},
	)

	for i := 1; i <= 35; i++ {
		ver := fmt.Sprintf("2.%d.0", i)
		name, arch, sum := buildTestRulesArchive(t, ver, 1, ver, "ver "+ver, nil)
		archives[name] = arch
		assets = append(assets, rulesource.Asset{Name: name, RulesVersion: ver, Revision: 1, DownloadURL: "https://github.com/" + name, Size: int64(len(arch)), SHA256: sum})
	}

	var (
		dlMu       sync.Mutex
		downloaded []string
	)
	doneCh := make(chan struct{}, 4)
	s, err := Open(Options{
		DataDir:               dir,
		Version:               "2.1.0",
		RulesAutoUpdate:       false,
		rulesAutoUpdateConfig: func() bool { return true },
		rulesListReleases: func(_ context.Context, _ string) (rulesource.ReleaseListResult, error) {
			return rulesource.ReleaseListResult{ETag: `"e-cap"`, Assets: assets}, nil
		},
		rulesDownloadAsset: func(_ context.Context, asset rulesource.Asset) ([]byte, error) {
			dlMu.Lock()
			downloaded = append(downloaded, asset.Name)
			dlMu.Unlock()
			return archives[asset.Name], nil
		},
		rulesCheckDone: func() { doneCh <- struct{}{} },
	})
	testassert.NoErr(t, err)
	defer s.Close()

	_, err = s.recordHeartbeat(api.HostHeartbeat{
		ClientID: "c-host-a", Name: "host-a", WorkerID: "w-1", Version: "2.0.8", Accepting: true, OrderProtocol: api.StartOrderProtocol,
	})
	testassert.NoErr(t, err)
	_, err = s.recordHeartbeat(api.HostHeartbeat{
		ClientID: "c-host-dev", Name: "host-dev", WorkerID: "w-2", Version: "2.0.0-dev", Accepting: true, OrderProtocol: api.StartOrderProtocol,
	})
	testassert.NoErr(t, err)

	s.rulesUpdatesEnabled = true
	s.checkRulesUpdatesOnce(t.Context())
	<-doneCh

	dlMu.Lock()
	testassert.Len(t, downloaded, maxCachedRulesPackages)
	for _, name := range downloaded {
		testassert.NotEq(t, name, nOld, "package below min host version must not be downloaded")
		testassert.NotEq(t, name, nR1, "superseded revision must not be downloaded")
		testassert.NotEq(t, name, nR2, "36th lowest version should be dropped by top-32 cap")
	}
	dlMu.Unlock()

	rec := doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesStatusRoute, nil)
	testassert.Eq(t, rec.Code, http.StatusOK)
	var status api.RulesStatus
	testassert.NoErr(t, json.Unmarshal(rec.Body.Bytes(), &status))
	testassert.Len(t, status.Packages, 32)
	testassert.Eq(t, status.Packages[0].RulesVersion, "2.35.0")
	testassert.Eq(t, status.Packages[31].RulesVersion, "2.4.0")

	t.Run("picks highest revision per version and skips already cached", func(t *testing.T) {
		subDir := t.TempDir()
		var subDL []string
		sub, err := Open(Options{
			DataDir:               subDir,
			Version:               "2.0.8",
			RulesAutoUpdate:       false,
			rulesAutoUpdateConfig: func() bool { return true },
			rulesListReleases: func(_ context.Context, _ string) (rulesource.ReleaseListResult, error) {
				return rulesource.ReleaseListResult{
					ETag: `"e-rev"`,
					Assets: []rulesource.Asset{
						{Name: nOld, RulesVersion: "2.0.5", Revision: 1, DownloadURL: "https://github.com/" + nOld, Size: int64(len(aOld)), SHA256: sOld},
						{Name: nR1, RulesVersion: "2.0.8", Revision: 1, DownloadURL: "https://github.com/" + nR1, Size: int64(len(aR1)), SHA256: sR1},
						{Name: nR2, RulesVersion: "2.0.8", Revision: 2, DownloadURL: "https://github.com/" + nR2, Size: int64(len(aR2)), SHA256: sR2},
					},
				}, nil
			},
			rulesDownloadAsset: func(_ context.Context, asset rulesource.Asset) ([]byte, error) {
				subDL = append(subDL, asset.Name)
				return archives[asset.Name], nil
			},
		})
		testassert.NoErr(t, err)
		defer sub.Close()
		sub.rulesUpdatesEnabled = true
		sub.checkRulesUpdatesOnce(t.Context())
		testassert.Eq(t, len(subDL), 1)
		testassert.Eq(t, subDL[0], nR2)
		sub.checkRulesUpdatesOnce(t.Context())
		testassert.Eq(t, len(subDL), 1, "already cached package must not be re-downloaded")
	})
}

func TestRulesUpdatesRejectsMissingDigestBadDigestAndReverifiesOnRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	nValid, aValid, sValid := buildTestRulesArchive(t, "2.1.0", 1, "2.1.0", "valid pkg", nil)
	nNoDigest, _, _ := buildTestRulesArchive(t, "2.2.0", 1, "2.2.0", "no digest", nil)
	nBadDigest, aBadDigest, _ := buildTestRulesArchive(t, "2.3.0", 1, "2.3.0", "bad digest", nil)
	nBadArchive := "kander-rules-2.4.0-r1.tar.gz"
	aBadArchive := []byte("not-a-valid-tar-gz")
	sBadArchive := rulespack.SHA256Hex(aBadArchive)
	wrongDigest := strings.Repeat("f", 64)

	openSrv := func(listFn func(context.Context, string) (rulesource.ReleaseListResult, error), dlFn func(context.Context, rulesource.Asset) ([]byte, error)) *Server {
		s, err := Open(Options{
			DataDir:               dir,
			Version:               "2.1.0",
			RulesAutoUpdate:       false,
			rulesAutoUpdateConfig: func() bool { return true },
			rulesListReleases:     listFn,
			rulesDownloadAsset:    dlFn,
		})
		testassert.NoErr(t, err)
		return s
	}

	s := openSrv(
		func(_ context.Context, _ string) (rulesource.ReleaseListResult, error) {
			return rulesource.ReleaseListResult{
				ETag: `"e-val"`,
				Assets: []rulesource.Asset{
					{Name: nValid, RulesVersion: "2.1.0", Revision: 1, DownloadURL: "https://github.com/" + nValid, Size: int64(len(aValid)), SHA256: sValid},
					{Name: nNoDigest, RulesVersion: "2.2.0", Revision: 1, DownloadURL: "https://github.com/" + nNoDigest, Size: 100, SHA256: ""},
					{Name: nBadDigest, RulesVersion: "2.3.0", Revision: 1, DownloadURL: "https://github.com/" + nBadDigest, Size: int64(len(aBadDigest)), SHA256: wrongDigest},
					{Name: nBadArchive, RulesVersion: "2.4.0", Revision: 1, DownloadURL: "https://github.com/" + nBadArchive, Size: int64(len(aBadArchive)), SHA256: sBadArchive},
				},
			}, nil
		},
		func(_ context.Context, asset rulesource.Asset) ([]byte, error) {
			switch asset.Name {
			case nValid:
				return aValid, nil
			case nBadArchive:
				return aBadArchive, nil
			default:
				return aBadDigest, nil
			}
		},
	)
	s.rulesUpdatesEnabled = true
	s.checkRulesUpdatesOnce(t.Context())

	rec := doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesStatusRoute, nil)
	testassert.Eq(t, rec.Code, http.StatusOK)
	var status api.RulesStatus
	testassert.NoErr(t, json.Unmarshal(rec.Body.Bytes(), &status))
	testassert.Len(t, status.Packages, 1)
	testassert.Eq(t, status.Packages[0].Name, nValid)
	testassert.NotEq(t, status.LastError, "")

	for _, bad := range []string{nNoDigest, nBadDigest, nBadArchive, "../secret.json", "kander-rules-2.9.9-r1.tar.gz"} {
		r := doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesPackagesRoute+"/"+url.PathEscape(bad), nil)
		testassert.Eq(t, r.Code, http.StatusNotFound)
		var apiErr api.Error
		testassert.NoErr(t, json.Unmarshal(r.Body.Bytes(), &apiErr))
		testassert.Eq(t, apiErr.Code, api.CodeRulesPackageUnknown)
	}

	rPkg := doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesPackagesRoute+"/"+nValid, nil)
	testassert.Eq(t, rPkg.Code, http.StatusOK)
	testassert.Eq(t, rPkg.Header().Get("Content-Type"), "application/gzip")
	testassert.Eq(t, rulespack.SHA256Hex(rPkg.Body.Bytes()), sValid)
	testassert.NoErr(t, s.Close())

	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, rulesPackagesDirName, nValid), []byte("corrupted-bytes"), 0o600))
	s2 := openSrv(nil, nil)
	defer s2.Close()
	s2.rulesUpdatesEnabled = true
	rAfterTamper := doRulesHTTP(t, s2.Handler(), http.MethodGet, api.RulesOfferRoute+"?kander_version=2.1.0", nil)
	testassert.Eq(t, rAfterTamper.Code, http.StatusOK)
	var offer api.RulesOffer
	testassert.NoErr(t, json.Unmarshal(rAfterTamper.Body.Bytes(), &offer))
	testassert.Eq(t, offer.Status, api.RulesOfferNone)
	testassert.Nil(t, offer.Package)
}

func TestRulesUpdatesIOFailure304RetryAndInterruption(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	n1, a1, s1 := buildTestRulesArchive(t, "2.1.0", 1, "2.1.0", "first", nil)
	n2, a2, s2 := buildTestRulesArchive(t, "2.2.0", 1, "2.2.0", "second", nil)

	var (
		listCall atomic.Int32
		failN2   atomic.Bool
	)
	failN2.Store(true)

	s, err := Open(Options{
		DataDir:               dir,
		Version:               "2.1.0",
		RulesAutoUpdate:       false,
		rulesAutoUpdateConfig: func() bool { return true },
		rulesListReleases: func(_ context.Context, etag string) (rulesource.ReleaseListResult, error) {
			switch listCall.Add(1) {
			case 1:
				return rulesource.ReleaseListResult{
					ETag: `"etag-1"`,
					Assets: []rulesource.Asset{
						{Name: n1, RulesVersion: "2.1.0", Revision: 1, DownloadURL: "https://github.com/" + n1, Size: int64(len(a1)), SHA256: s1},
						{Name: n2, RulesVersion: "2.2.0", Revision: 1, DownloadURL: "https://github.com/" + n2, Size: int64(len(a2)), SHA256: s2},
					},
				}, nil
			case 2:
				return rulesource.ReleaseListResult{}, errors.New("github timeout")
			default:
				testassert.Eq(t, etag, `"etag-1"`)
				return rulesource.ReleaseListResult{NotModified: true, ETag: `"etag-1"`}, nil
			}
		},
		rulesDownloadAsset: func(_ context.Context, asset rulesource.Asset) ([]byte, error) {
			if asset.Name == n1 {
				return a1, nil
			}
			if failN2.Load() {
				return nil, errors.New("transient asset download failure")
			}
			return a2, nil
		},
	})
	testassert.NoErr(t, err)
	s.rulesUpdatesEnabled = true

	s.checkRulesUpdatesOnce(t.Context())
	var st1 api.RulesStatus
	testassert.NoErr(t, json.Unmarshal(doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesStatusRoute, nil).Body.Bytes(), &st1))
	testassert.Len(t, st1.Packages, 1)
	testassert.Eq(t, st1.Packages[0].Name, n1)
	testassert.Contains(t, st1.LastError, "transient asset download failure")

	s.checkRulesUpdatesOnce(t.Context())
	var st2 api.RulesStatus
	testassert.NoErr(t, json.Unmarshal(doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesStatusRoute, nil).Body.Bytes(), &st2))
	testassert.Len(t, st2.Packages, 1)
	testassert.Eq(t, st2.Packages[0].Name, n1)
	testassert.Contains(t, st2.LastError, "github timeout")

	failN2.Store(false)
	s.checkRulesUpdatesOnce(t.Context())
	var st3 api.RulesStatus
	testassert.NoErr(t, json.Unmarshal(doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesStatusRoute, nil).Body.Bytes(), &st3))
	testassert.Len(t, st3.Packages, 2)
	testassert.Eq(t, st3.LastError, "")
	testassert.NoErr(t, s.Close())

	n3, a3, s3 := buildTestRulesArchive(t, "2.3.0", 1, "2.3.0", "interrupted", nil)
	sInterrupted, err := Open(Options{
		DataDir:               dir,
		Version:               "2.1.0",
		RulesAutoUpdate:       false,
		rulesAutoUpdateConfig: func() bool { return true },
		rulesListReleases: func(_ context.Context, _ string) (rulesource.ReleaseListResult, error) {
			return rulesource.ReleaseListResult{
				ETag: `"etag-2"`,
				Assets: []rulesource.Asset{
					{Name: n1, RulesVersion: "2.1.0", Revision: 1, DownloadURL: "https://github.com/" + n1, Size: int64(len(a1)), SHA256: s1},
					{Name: n3, RulesVersion: "2.3.0", Revision: 1, DownloadURL: "https://github.com/" + n3, Size: int64(len(a3)), SHA256: s3},
				},
			}, nil
		},
		rulesDownloadAsset: func(_ context.Context, asset rulesource.Asset) ([]byte, error) {
			return a3, nil
		},
		rulesWriteFault: func(name string, raw []byte) error {
			testassert.Eq(t, name, n3)
			partial := filepath.Join(dir, rulesPackagesDirName, "."+name+".partial.tmp")
			_ = os.WriteFile(partial, raw[:len(raw)/2], 0o600)
			return context.Canceled
		},
	})
	testassert.NoErr(t, err)
	sInterrupted.rulesUpdatesEnabled = true
	sInterrupted.checkRulesUpdatesOnce(t.Context())
	testassert.NoErr(t, sInterrupted.Close())

	sRestarted, err := Open(Options{
		DataDir:               dir,
		Version:               "2.1.0",
		RulesAutoUpdate:       false,
		rulesAutoUpdateConfig: func() bool { return true },
	})
	testassert.NoErr(t, err)
	defer sRestarted.Close()
	sRestarted.rulesUpdatesEnabled = true

	r3 := doRulesHTTP(t, sRestarted.Handler(), http.MethodGet, api.RulesPackagesRoute+"/"+n3, nil)
	testassert.Eq(t, r3.Code, http.StatusNotFound)
	r1 := doRulesHTTP(t, sRestarted.Handler(), http.MethodGet, api.RulesPackagesRoute+"/"+n1, nil)
	testassert.Eq(t, r1.Code, http.StatusOK)
	entries, err := os.ReadDir(filepath.Join(dir, rulesPackagesDirName))
	testassert.NoErr(t, err)
	for _, ent := range entries {
		testassert.False(t, strings.HasSuffix(ent.Name(), ".tmp"), "leftover temp file %s must be cleaned on restart", ent.Name())
	}
}

func TestRulesHostReportEventsBackfillTruncationPersistenceAndSwitch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var switchOn atomic.Bool
	switchOn.Store(true)

	n1, a1, s1 := buildTestRulesArchive(t, "2.1.0", 1, "2.1.0", "changelog body", nil)
	var listCalls atomic.Int32

	openSrv := func() *Server {
		s, err := Open(Options{
			DataDir:               dir,
			Version:               "2.1.0",
			RulesAutoUpdate:       false,
			rulesAutoUpdateConfig: func() bool { return switchOn.Load() },
			rulesListReleases: func(_ context.Context, _ string) (rulesource.ReleaseListResult, error) {
				listCalls.Add(1)
				return rulesource.ReleaseListResult{
					ETag: `"e-live"`,
					Assets: []rulesource.Asset{{
						Name: n1, RulesVersion: "2.1.0", Revision: 1,
						DownloadURL: "https://github.com/" + n1, Size: int64(len(a1)), SHA256: s1,
					}},
				}, nil
			},
			rulesDownloadAsset: func(_ context.Context, _ rulesource.Asset) ([]byte, error) {
				return a1, nil
			},
		})
		testassert.NoErr(t, err)
		return s
	}

	s := openSrv()
	s.rulesUpdatesEnabled = true
	s.checkRulesUpdatesOnce(t.Context())
	testassert.Eq(t, listCalls.Load(), int32(1))

	p1, _, err := s.register(api.RegisterProject{Name: "alpha"})
	testassert.NoErr(t, err)
	p2, _, err := s.register(api.RegisterProject{Name: "beta"})
	testassert.NoErr(t, err)

	recBadResult := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostRulesRoute, api.HostRulesReport{
		ClientID: "c-1", Name: "host-1", Result: "bogus",
	})
	testassert.Eq(t, recBadResult.Code, http.StatusBadRequest)

	recFailedNoCode := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostRulesRoute, api.HostRulesReport{
		ClientID: "c-1", Name: "host-1", Result: api.RulesResultFailed,
	})
	testassert.Eq(t, recFailedNoCode.Code, http.StatusBadRequest)

	recNonFailedWithCode := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostRulesRoute, api.HostRulesReport{
		ClientID: "c-1", Name: "host-1", Result: api.RulesResultCurrent, Code: api.RulesCodeDownloadFailed,
	})
	testassert.Eq(t, recNonFailedWithCode.Code, http.StatusBadRequest)

	recBadPkg := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostRulesRoute, api.HostRulesReport{
		ClientID: "c-1", Name: "host-1", Package: "../evil.tar.gz", Result: api.RulesResultInstalled,
	})
	testassert.Eq(t, recBadPkg.Code, http.StatusBadRequest)

	manyFiles := make([]string, 0, 800)
	for i := range 800 {
		manyFiles = append(manyFiles, fmt.Sprintf("snippets/generated-rule-file-number-%04d-with-long-name.md", i))
	}
	uncachedPkg := "kander-rules-2.9.0-r3.tar.gz"
	recEarly := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostRulesRoute, api.HostRulesReport{
		ClientID:      "c-early",
		Name:          "host-early",
		WorkerID:      "w-early",
		KanderVersion: "2.9.0",
		Package:       uncachedPkg,
		Result:        api.RulesResultInstalled,
		Installed:     &api.RulesInstalledVersion{RulesVersion: "2.9.0", Revision: 3},
		ChangedFiles:  manyFiles,
	})
	testassert.Eq(t, recEarly.Code, http.StatusOK)

	recCurrentSame := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostRulesRoute, api.HostRulesReport{
		ClientID:      "c-early",
		Name:          "host-early",
		WorkerID:      "w-early",
		KanderVersion: "2.9.0",
		Package:       uncachedPkg,
		Result:        api.RulesResultCurrent,
		Installed:     &api.RulesInstalledVersion{RulesVersion: "2.9.0", Revision: 3},
	})
	testassert.Eq(t, recCurrentSame.Code, http.StatusOK)
	var preserved api.HostRulesRecord
	testassert.NoErr(t, json.Unmarshal(recCurrentSame.Body.Bytes(), &preserved))
	testassert.Eq(t, preserved.Result, api.RulesResultInstalled)

	_, err = s.recordHeartbeat(api.HostHeartbeat{
		ClientID: "c-silent", Name: "host-silent", WorkerID: "w-silent", Version: "2.1.0", Accepting: true, OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{{Project: p1.Name, ProjectID: p1.ID}},
	})
	testassert.NoErr(t, err)

	hbRec := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostHeartbeatRoute, api.HostHeartbeat{
		ClientID: "c-early", Name: "host-early", WorkerID: "w-early", Version: "2.9.0", Accepting: true, OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{
			{Project: p1.Name, ProjectID: p1.ID},
			{Project: p2.Name, ProjectID: p2.ID},
		},
	})
	testassert.Eq(t, hbRec.Code, http.StatusOK)

	for _, proj := range []api.Project{p1, p2} {
		evRec := doRulesHTTP(t, s.Handler(), http.MethodGet, "/api/v1/projects/"+proj.ID+"/events/history?types=rules.updated", nil)
		testassert.Eq(t, evRec.Code, http.StatusOK)
		var page api.EventHistoryPage
		testassert.NoErr(t, json.Unmarshal(evRec.Body.Bytes(), &page))
		testassert.Len(t, page.Events, 1)
		ev := page.Events[0]
		testassert.Eq(t, ev.Type, api.EventTypeRulesUpdated)
		testassert.True(t, len(ev.Data) <= api.MaxEventDataBytes, "event data exceeded MaxEventDataBytes: %d", len(ev.Data))
		var data api.RulesUpdatedEventData
		testassert.NoErr(t, json.Unmarshal(ev.Data, &data))
		testassert.Eq(t, data.HostName, "host-early")
		testassert.Eq(t, data.RulesVersion, "2.9.0")
		testassert.Eq(t, data.Revision, 3)
		testassert.Eq(t, data.ChangedFilesTotal, 800)
		testassert.True(t, data.ChangedFilesTruncated)
		testassert.True(t, len(data.ChangedFiles) > 0 && len(data.ChangedFiles) < 800)
	}

	recDup := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostRulesRoute, api.HostRulesReport{
		ClientID: "c-early", Name: "host-early", WorkerID: "w-early", KanderVersion: "2.9.0",
		Package: uncachedPkg, Result: api.RulesResultInstalled,
		Installed: &api.RulesInstalledVersion{RulesVersion: "2.9.0", Revision: 3},
	})
	testassert.Eq(t, recDup.Code, http.StatusOK)
	evAfterDup := doRulesHTTP(t, s.Handler(), http.MethodGet, "/api/v1/projects/"+p1.ID+"/events/history?types=rules.updated", nil)
	var dupPage api.EventHistoryPage
	testassert.NoErr(t, json.Unmarshal(evAfterDup.Body.Bytes(), &dupPage))
	testassert.Len(t, dupPage.Events, 1)

	switchOn.Store(false)
	s.checkRulesUpdatesOnce(t.Context())
	testassert.Eq(t, listCalls.Load(), int32(1), "disabled switch must not perform checks")
	offRec := doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesOfferRoute+"?kander_version=2.1.0", nil)
	testassert.Eq(t, offRec.Code, http.StatusOK)
	var offOffer api.RulesOffer
	testassert.NoErr(t, json.Unmarshal(offRec.Body.Bytes(), &offOffer))
	testassert.False(t, offOffer.Enabled)
	testassert.Eq(t, offOffer.Status, api.RulesOfferNone)
	testassert.Nil(t, offOffer.Package)

	testassert.NoErr(t, s.Close())

	switchOn.Store(true)
	s2 := openSrv()
	defer s2.Close()
	s2.rulesUpdatesEnabled = true
	stRec := doRulesHTTP(t, s2.Handler(), http.MethodGet, api.RulesStatusRoute, nil)
	testassert.Eq(t, stRec.Code, http.StatusOK)
	var status api.RulesStatus
	testassert.NoErr(t, json.Unmarshal(stRec.Body.Bytes(), &status))
	testassert.True(t, status.Enabled)
	testassert.Len(t, status.Packages, 1)
	testassert.Eq(t, status.Packages[0].Changelog, "changelog body")
	testassert.Len(t, status.Hosts, 2)
	byClient := map[string]api.RulesStatusHost{}
	for _, h := range status.Hosts {
		byClient[h.ClientID] = h
	}
	testassert.NotNil(t, byClient["c-early"].Report)
	testassert.Eq(t, byClient["c-early"].Report.Result, api.RulesResultInstalled)
	testassert.Eq(t, byClient["c-early"].Report.Package, uncachedPkg)
	testassert.Nil(t, byClient["c-silent"].Report)
	testassert.Eq(t, byClient["c-silent"].KanderVersion, "2.1.0")
}

func TestRulesUpdatesEndToEndWithFakeReleaseServer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	name, archive, digest := buildTestRulesArchive(t, "2.1.0", 1, "2.1.0", "- Updated leader patrol", map[string][]byte{
		"KANDER-AGENTS.md": []byte("# Rules\n"),
		"leader/leader.md": []byte("# Leader\n"),
	})

	var baseURL string
	fakeGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			w.Header().Set("ETag", `"e2e-1"`)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"tag_name":"v2.1.0","draft":false,"prerelease":false,"assets":[{"name":"` + name + `","browser_download_url":"` + baseURL + `/assets/` + name + `","size":` + fmt.Sprintf("%d", len(archive)) + `,"digest":"sha256:` + digest + `"}]}]`))
		case "/assets/" + name:
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeGH.Close()
	baseURL = fakeGH.URL

	allowFake := func(u *url.URL) bool { return u != nil && u.Host == strings.TrimPrefix(fakeGH.URL, "http://") }
	srcClient := &rulesource.Client{
		ReleaseListURL: fakeGH.URL + "/releases",
		ListClient:     rulesource.NewHTTPClient(rulesource.DefaultListTimeout, allowFake),
		DownloadClient: rulesource.NewHTTPClient(rulesource.DefaultDownloadTimeout, allowFake),
		HostAllowed:    allowFake,
	}

	s, err := Open(Options{
		DataDir:               dir,
		Version:               "2.1.0",
		RulesAutoUpdate:       false,
		rulesAutoUpdateConfig: func() bool { return true },
		rulesListReleases:     srcClient.FetchReleases,
		rulesDownloadAsset:    srcClient.DownloadAsset,
	})
	testassert.NoErr(t, err)
	defer s.Close()
	s.rulesUpdatesEnabled = true

	proj, _, err := s.register(api.RegisterProject{Name: "demo"})
	testassert.NoErr(t, err)
	_, err = s.recordHeartbeat(api.HostHeartbeat{
		ClientID: "c-worker-1", Name: "worker-1", WorkerID: "w-1", Version: "2.1.0", Accepting: true, OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{{Project: proj.Name, ProjectID: proj.ID}},
	})
	testassert.NoErr(t, err)

	s.checkRulesUpdatesOnce(t.Context())

	offerRec := doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesOfferRoute+"?kander_version=2.1.0", nil)
	testassert.Eq(t, offerRec.Code, http.StatusOK)
	var offer api.RulesOffer
	testassert.NoErr(t, json.Unmarshal(offerRec.Body.Bytes(), &offer))
	testassert.True(t, offer.Enabled)
	testassert.Eq(t, offer.Status, api.RulesOfferAvailable)
	testassert.NotNil(t, offer.Package)
	testassert.Eq(t, offer.Package.Name, name)
	testassert.Eq(t, offer.Package.SHA256, digest)

	dlRec := doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesPackagesRoute+"/"+offer.Package.Name, nil)
	testassert.Eq(t, dlRec.Code, http.StatusOK)
	parsed, err := rulespack.Parse(dlRec.Body.Bytes(), offer.Package.SHA256)
	testassert.NoErr(t, err)
	testassert.Eq(t, parsed.Manifest.RulesVersion, "2.1.0")
	testassert.Eq(t, parsed.Manifest.Revision, 1)

	repRec := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostRulesRoute, api.HostRulesReport{
		ClientID:      "c-worker-1",
		Name:          "worker-1",
		WorkerID:      "w-1",
		KanderVersion: "2.1.0",
		Package:       offer.Package.Name,
		Result:        api.RulesResultInstalled,
		Installed:     &api.RulesInstalledVersion{RulesVersion: "2.1.0", Revision: 1},
		ChangedFiles:  []string{"leader/leader.md"},
	})
	testassert.Eq(t, repRec.Code, http.StatusOK)

	evRec := doRulesHTTP(t, s.Handler(), http.MethodGet, "/api/v1/projects/"+proj.ID+"/events/history?types=rules.*", nil)
	testassert.Eq(t, evRec.Code, http.StatusOK)
	var hist api.EventHistoryPage
	testassert.NoErr(t, json.Unmarshal(evRec.Body.Bytes(), &hist))
	testassert.Len(t, hist.Events, 1)
	testassert.Eq(t, hist.Events[0].Type, api.EventTypeRulesUpdated)
}

func TestRulesUpdatesVersionSkewOldHeartbeatAndProtocol19(t *testing.T) {
	t.Parallel()
	s, err := Open(Options{DataDir: t.TempDir(), Version: "2.1.0"})
	testassert.NoErr(t, err)
	defer s.Close()

	verRec := doRulesHTTP(t, s.Handler(), http.MethodGet, "/api/v1/version", nil)
	testassert.Eq(t, verRec.Code, http.StatusOK)
	var ver api.VersionInfo
	testassert.NoErr(t, json.Unmarshal(verRec.Body.Bytes(), &ver))
	testassert.Eq(t, ver.Protocol, 19)
	testassert.Eq(t, ver.MinProtocol, 19)

	legacyHeartbeat := `{"client_id":"c-legacy-1","name":"legacy-host","worker_id":"w-legacy-1","version":"2.0.8","accepting":true,"order_protocol":5,"projects":[]}`
	req := httptest.NewRequest(http.MethodPost, api.HostHeartbeatRoute, strings.NewReader(legacyHeartbeat))
	req.Header.Set(api.HeaderProtocol, "19")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	testassert.Eq(t, rec.Code, http.StatusOK)

	var out api.HostHeartbeatResult
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	testassert.NoErr(t, dec.Decode(&out))
	testassert.Eq(t, out.Host.ClientID, "c-legacy-1")
	testassert.Eq(t, out.Host.Version, "2.0.8")
	testassert.True(t, out.Host.Online)
}

func TestRulesUpdatesLiveGlobalConfigFileToggle(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, cfgPath)

	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.RulesAutoUpdate = true
	_, err := config.Save(cfg)
	testassert.NoErr(t, err)

	name, archive, digest := buildTestRulesArchive(t, "2.1.0", 1, "2.1.0", "live toggle", nil)
	var checks atomic.Int32

	s, err := Open(Options{
		DataDir:         t.TempDir(),
		Version:         "2.1.0",
		RulesAutoUpdate: false,
		rulesListReleases: func(_ context.Context, _ string) (rulesource.ReleaseListResult, error) {
			checks.Add(1)
			return rulesource.ReleaseListResult{
				ETag: `"e-toggle"`,
				Assets: []rulesource.Asset{{
					Name: name, RulesVersion: "2.1.0", Revision: 1,
					DownloadURL: "https://github.com/" + name, Size: int64(len(archive)), SHA256: digest,
				}},
			}, nil
		},
		rulesDownloadAsset: func(_ context.Context, _ rulesource.Asset) ([]byte, error) {
			return archive, nil
		},
	})
	testassert.NoErr(t, err)
	defer s.Close()
	s.rulesUpdatesEnabled = true

	s.checkRulesUpdatesOnce(t.Context())
	testassert.Eq(t, checks.Load(), int32(1))

	offerOn := doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesOfferRoute+"?kander_version=2.1.0", nil)
	var offer api.RulesOffer
	testassert.NoErr(t, json.Unmarshal(offerOn.Body.Bytes(), &offer))
	testassert.True(t, offer.Enabled)
	testassert.Eq(t, offer.Status, api.RulesOfferAvailable)

	cfg.RulesAutoUpdate = false
	_, err = config.Save(cfg)
	testassert.NoErr(t, err)

	s.checkRulesUpdatesOnce(t.Context())
	testassert.Eq(t, checks.Load(), int32(1), "toggling global config to false must stop checks without restart")

	offerOff := doRulesHTTP(t, s.Handler(), http.MethodGet, api.RulesOfferRoute+"?kander_version=2.1.0", nil)
	var off api.RulesOffer
	testassert.NoErr(t, json.Unmarshal(offerOff.Body.Bytes(), &off))
	testassert.False(t, off.Enabled)
	testassert.Eq(t, off.Status, api.RulesOfferNone)
	testassert.Nil(t, off.Package)
}

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/dualface/kander/v2/rules"
)

func stubWorkerVersion(t *testing.T, v string) {
	t.Helper()
	prev := version.Version
	version.Version = v
	t.Cleanup(func() { version.Version = prev })
}

func buildWorkerRulesArchive(t *testing.T, rulesVer string, rev int, minKander, changelog string, overrides map[string]string, omit ...string) (string, []byte, string) {
	t.Helper()
	files := make(map[string][]byte, len(rules.Names())+len(overrides))
	for _, name := range rules.Names() {
		if slices.Contains(omit, name) {
			continue
		}
		data, err := rules.File(name)
		testassert.NoErr(t, err)
		files[name] = data
	}
	for name, body := range overrides {
		files[name] = []byte(body)
	}
	name, err := rulespack.AssetName(rulesVer, rev)
	testassert.NoErr(t, err)
	archive, sum, err := rulespack.Pack(rulespack.Manifest{
		Schema:           rulespack.SchemaVersion,
		RulesVersion:     rulesVer,
		Revision:         rev,
		MinKanderVersion: minKander,
		CreatedAt:        "2026-12-31T18:00:00Z",
		BaseCommit:       "546ee573317e6fe345e68bd050ae6341caf993f8",
		SourceCommits:    []string{"546ee573317e6fe345e68bd050ae6341caf993f8"},
		Changelog:        changelog,
	}, files)
	testassert.NoErr(t, err)
	return name, archive, sum
}

func seedEmbeddedRulesDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "rules")
	_, err := install.RepairRules(config.InstallPaths{RulesDir: dir})
	testassert.NoErr(t, err)
	return dir
}

type fakeRulesServer struct {
	mu            sync.Mutex
	requests      []string
	reports       []api.HostRulesReport
	offer         api.RulesOffer
	offerStatus   int
	offerErrCode  string
	pkgData       map[string][]byte
	pkgStatus     int
	reportStatus  int
	reportFails   int
	heartbeatFail bool
	versionFail   bool
	downloadDelay time.Duration
	createdNotes  []api.NewCollabRequest
	taskStates    map[string]string
	rejectTasks   map[string]bool
}

func newFakeRulesServer(t *testing.T) (*fakeRulesServer, *httptest.Server) {
	t.Helper()
	f := &fakeRulesServer{
		offer:       api.RulesOffer{Enabled: true, Status: api.RulesOfferNone},
		pkgData:     map[string][]byte{},
		taskStates:  map[string]string{},
		rejectTasks: map[string]bool{},
	}
	hs := httptest.NewServer(http.HandlerFunc(f.serveHTTP))
	t.Cleanup(hs.Close)
	return f, hs
}

func (f *fakeRulesServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	versionFail := f.versionFail
	heartbeatFail := f.heartbeatFail
	offerStatus := f.offerStatus
	offerErrCode := f.offerErrCode
	offer := f.offer
	pkgStatus := f.pkgStatus
	downloadDelay := f.downloadDelay
	reportStatus := f.reportStatus
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
		if versionFail {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotReady, Message: "unavailable"})
			return
		}
		_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.8"})
	case r.Method == http.MethodGet && r.URL.Path == api.RulesOfferRoute:
		if offerStatus != 0 {
			w.WriteHeader(offerStatus)
			code := offerErrCode
			if code == "" {
				code = api.CodeInternal
			}
			_ = json.NewEncoder(w).Encode(api.Error{Code: code, Message: "offer error"})
			return
		}
		_ = json.NewEncoder(w).Encode(offer)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, api.RulesPackagesRoute+"/"):
		if downloadDelay > 0 {
			select {
			case <-time.After(downloadDelay):
			case <-r.Context().Done():
				return
			}
		}
		if pkgStatus != 0 {
			w.WriteHeader(pkgStatus)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeRulesPackageUnknown, Message: "download failed"})
			return
		}
		name := strings.TrimPrefix(r.URL.Path, api.RulesPackagesRoute+"/")
		f.mu.Lock()
		data, ok := f.pkgData[name]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeRulesPackageUnknown, Message: "not found"})
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(data)
	case r.Method == http.MethodPost && r.URL.Path == api.HostRulesRoute:
		var rep api.HostRulesReport
		_ = json.NewDecoder(r.Body).Decode(&rep)
		f.mu.Lock()
		shouldFail := f.reportFails > 0 || reportStatus >= 300
		if f.reportFails > 0 {
			f.reportFails--
		}
		f.mu.Unlock()
		if shouldFail {
			status := reportStatus
			if status < 300 {
				status = http.StatusInternalServerError
			}
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "report failed"})
			return
		}
		f.mu.Lock()
		f.reports = append(f.reports, rep)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(api.HostRulesRecord{
			ClientID:      rep.ClientID,
			Name:          rep.Name,
			WorkerID:      rep.WorkerID,
			KanderVersion: rep.KanderVersion,
			Package:       rep.Package,
			Result:        rep.Result,
			Code:          rep.Code,
			Message:       rep.Message,
			Installed:     rep.Installed,
			ChangedFiles:  rep.ChangedFiles,
		})
	case r.Method == http.MethodPost && r.URL.Path == api.HostHeartbeatRoute:
		if heartbeatFail {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotReady, Message: "heartbeat down"})
			return
		}
		_ = json.NewEncoder(w).Encode(api.HostHeartbeatResult{})
	case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/tasks/") && !strings.HasSuffix(r.URL.Path, "/requests"):
		parts := strings.Split(r.URL.Path, "/")
		taskID := parts[len(parts)-1]
		f.mu.Lock()
		state := f.taskStates[taskID]
		f.mu.Unlock()
		if state == "" {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: "task not found"})
			return
		}
		_ = json.NewEncoder(w).Encode(api.Task{TaskID: taskID, State: state})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/requests"):
		parts := strings.Split(r.URL.Path, "/")
		taskID := parts[len(parts)-2]
		var req api.NewCollabRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		reject := f.rejectTasks[taskID]
		if !reject {
			f.createdNotes = append(f.createdNotes, req)
		}
		f.mu.Unlock()
		if reject {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeTakenOver, Message: "stale generation"})
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(api.CollabRequest{ID: "req-1", TaskID: taskID, Kind: req.Kind, Message: req.Message, TargetGeneration: req.TargetGeneration})
	default:
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeRouteNotFound, Message: "route not found"})
	}
}

func (f *fakeRulesServer) getRequests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *fakeRulesServer) clearRequests() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = nil
}

func (f *fakeRulesServer) getReports() []api.HostRulesReport {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reports)
}

func (f *fakeRulesServer) getNotes() []api.NewCollabRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.createdNotes)
}

func newTestRulesHost(t *testing.T, home, rulesDir string, extra func(*Options)) *hostAgent {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	opts := Options{
		Home:                home,
		RulesDir:            rulesDir,
		Logger:              logger,
		Version:             version.String,
		HeartbeatWait:       0,
		rulesSupportsUpdate: func() (bool, string) { return true, "" },
	}
	if extra != nil {
		extra(&opts)
	}
	return &hostAgent{
		o:        opts,
		env:      &environment{state: environmentState{source: envSourceInherited}},
		workerID: "w-rules-test",
		log:      logger,
		rules:    newRulesUpdater(opts, "w-rules-test", logger),
		queue:    make(chan queuedOrder, 16),
		known:    map[string]string{},
		outcomes: map[string]*orderOutcome{},
	}
}

func TestRulesUpdateOrderOnConnectReconnectAndNoOpUnchanged(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "secret changelog", map[string]string{
		"KANDER-CODE-RULES.md": "# Updated code rules v1\n",
	})

	srv, hs := newFakeRulesServer(t)
	srv.pkgData[pkgName] = archive
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum, Changelog: "secret changelog"},
	}

	agent := newTestRulesHost(t, home, rulesDir, nil)
	var unsupported bool
	_, _, err := agent.beatWithRules(t.Context(), hs.URL, &unsupported)
	testassert.NoErr(t, err)

	wantOrder := []string{
		"GET /api/v1/version",
		"GET " + api.RulesOfferRoute,
		"GET " + api.RulesPackagesRoute + "/" + pkgName,
		"POST " + api.HostRulesRoute,
		"POST " + api.HostHeartbeatRoute,
	}
	testassert.DeepEq(t, srv.getRequests(), wantOrder)

	reports := srv.getReports()
	testassert.Len(t, reports, 1)
	testassert.Eq(t, reports[0].Result, api.RulesResultInstalled)
	testassert.Eq(t, reports[0].Package, pkgName)
	testassert.NotNil(t, reports[0].Installed)
	testassert.Eq(t, reports[0].Installed.RulesVersion, "2.0.8")
	testassert.Eq(t, reports[0].Installed.Revision, 1)
	testassert.DeepEq(t, reports[0].ChangedFiles, []string{"KANDER-CODE-RULES.md"})

	gotContent := testkit.ReadFile(t, filepath.Join(rulesDir, "KANDER-CODE-RULES.md"))
	testassert.Eq(t, gotContent, "# Updated code rules v1\n")

	beforeStat, err := os.Stat(filepath.Join(rulesDir, "KANDER-CODE-RULES.md"))
	testassert.NoErr(t, err)

	srv.clearRequests()
	_, _, err = agent.beatWithRules(t.Context(), hs.URL, &unsupported)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, srv.getRequests(), []string{
		"GET /api/v1/version",
		"GET " + api.RulesOfferRoute,
		"POST " + api.HostHeartbeatRoute,
	})
	testassert.Len(t, srv.getReports(), 1)

	afterStat, err := os.Stat(filepath.Join(rulesDir, "KANDER-CODE-RULES.md"))
	testassert.NoErr(t, err)
	testassert.Eq(t, afterStat.ModTime(), beforeStat.ModTime())

	srv.mu.Lock()
	srv.heartbeatFail = true
	srv.mu.Unlock()
	_, _, err = agent.beatWithRules(t.Context(), hs.URL, &unsupported)
	testassert.Err(t, err)

	pkg2Name, archive2, sum2 := buildWorkerRulesArchive(t, "2.0.8", 2, "2.0.8", "second", map[string]string{
		"KANDER-CODE-RULES.md": "# Updated code rules v2\n",
	})
	srv.mu.Lock()
	srv.heartbeatFail = false
	srv.pkgData[pkg2Name] = archive2
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkg2Name, RulesVersion: "2.0.8", Revision: 2, MinKanderVersion: "2.0.8", Size: int64(len(archive2)), SHA256: sum2},
	}
	srv.requests = nil
	srv.mu.Unlock()

	_, _, err = agent.beatWithRules(t.Context(), hs.URL, &unsupported)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, srv.getRequests(), []string{
		"GET /api/v1/version",
		"GET " + api.RulesOfferRoute,
		"GET " + api.RulesPackagesRoute + "/" + pkg2Name,
		"POST " + api.HostRulesRoute,
		"POST " + api.HostHeartbeatRoute,
	})
	testassert.Len(t, srv.getReports(), 2)
	testassert.Eq(t, srv.getReports()[1].Package, pkg2Name)
}

func TestRulesUpdateMultiServerSerialNoDowngradeAndSharedChangedFiles(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)

	pkg1Name, archive1, sum1 := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1\n",
	})
	pkg2Name, archive2, sum2 := buildWorkerRulesArchive(t, "2.0.8", 2, "2.0.8", "r2", map[string]string{
		"KANDER-CODE-RULES.md": "# r2\n",
		"KANDER-GIT-RULES.md":  "# git r2\n",
	})

	srvA, hsA := newFakeRulesServer(t)
	srvA.pkgData[pkg2Name] = archive2
	srvA.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkg2Name, RulesVersion: "2.0.8", Revision: 2, MinKanderVersion: "2.0.8", Size: int64(len(archive2)), SHA256: sum2},
	}

	srvB, hsB := newFakeRulesServer(t)
	srvB.pkgData[pkg1Name] = archive1
	srvB.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkg1Name, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive1)), SHA256: sum1},
	}

	srvC, hsC := newFakeRulesServer(t)
	srvC.offer = api.RulesOffer{Enabled: true, Status: api.RulesOfferNone}

	var inFlight atomic.Int32
	var maxConcurrent atomic.Int32
	agent := newTestRulesHost(t, home, rulesDir, func(o *Options) {
		o.rulesInstallPackage = func(ctx context.Context, paths config.InstallPaths, pkg *rulespack.Package) (install.RulesPackageInstallResult, error) {
			cur := inFlight.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(30 * time.Millisecond)
			defer inFlight.Add(-1)
			return install.InstallRulesPackage(ctx, paths, pkg)
		}
	})

	var wg sync.WaitGroup
	wg.Go(func() {
		_, _, err := agent.beat(t.Context(), hsA.URL)
		testassert.NoErr(t, err)
	})
	wg.Go(func() {
		_, _, err := agent.beat(t.Context(), hsB.URL)
		testassert.NoErr(t, err)
	})
	wg.Wait()

	_, _, err := agent.beat(t.Context(), hsA.URL)
	testassert.NoErr(t, err)
	_, _, err = agent.beat(t.Context(), hsB.URL)
	testassert.NoErr(t, err)
	_, _, err = agent.beat(t.Context(), hsC.URL)
	testassert.NoErr(t, err)

	testassert.Eq(t, maxConcurrent.Load(), int32(1))

	active, err := install.ActiveRulesSource(config.InstallPaths{RulesDir: rulesDir})
	testassert.NoErr(t, err)
	testassert.Eq(t, active.Kind, install.RulesSourcePackage)
	testassert.Eq(t, active.Version.RulesVersion, "2.0.8")
	testassert.Eq(t, active.Version.Revision, 2)

	wantChanged := []string{"KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md"}
	for label, s := range map[string]*fakeRulesServer{"A": srvA, "B": srvB, "C": srvC} {
		reports := s.getReports()
		var installed []api.HostRulesReport
		for _, r := range reports {
			if r.Result == api.RulesResultInstalled && r.Package == pkg2Name {
				installed = append(installed, r)
			}
		}
		testassert.Len(t, installed, 1, "server %s reports: %+v", label, reports)
		testassert.DeepEq(t, installed[0].ChangedFiles, wantChanged, "server %s changed files", label)
	}
}

func TestRulesUpdateOfferOutcomesCurrentTooOldNoneAndOfferFailure(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)

	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 2, "2.0.8", "manual", map[string]string{
		"KANDER-CODE-RULES.md": "# manual r2\n",
	})
	pkg, err := rulespack.Parse(archive, sum)
	testassert.NoErr(t, err)
	_, err = install.InstallRulesPackage(t.Context(), config.InstallPaths{RulesDir: rulesDir}, pkg)
	testassert.NoErr(t, err)

	srv, hs := newFakeRulesServer(t)
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 2, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
	}

	agent := newTestRulesHost(t, home, rulesDir, nil)
	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	reports := srv.getReports()
	testassert.Len(t, reports, 1)
	testassert.Eq(t, reports[0].Result, api.RulesResultCurrent)
	testassert.NotNil(t, reports[0].Installed)
	testassert.Eq(t, reports[0].Installed.Revision, 2)

	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Len(t, srv.getReports(), 1)

	srv.mu.Lock()
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferKanderTooOld,
		Package: &api.RulesPackageSummary{Name: "kander-rules-2.2.0-r1.tar.gz", RulesVersion: "2.2.0", Revision: 1, MinKanderVersion: "2.2.0", SHA256: strings.Repeat("a", 64)},
	}
	srv.mu.Unlock()
	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Len(t, srv.getReports(), 2)
	testassert.Eq(t, srv.getReports()[1].Result, api.RulesResultKanderTooOld)

	srv.mu.Lock()
	srv.offer = api.RulesOffer{Enabled: true, Status: api.RulesOfferNone}
	srv.mu.Unlock()
	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Len(t, srv.getReports(), 2)

	srv.mu.Lock()
	srv.offerStatus = http.StatusInternalServerError
	srv.mu.Unlock()
	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Len(t, srv.getReports(), 2)
}

func TestRulesUpdateFailuresBackoffAndManifestApplicability(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)
	origCodeRules := testkit.ReadFile(t, filepath.Join(rulesDir, "KANDER-CODE-RULES.md"))

	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1\n",
	})

	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	getNow := func() time.Time { nowMu.Lock(); defer nowMu.Unlock(); return now }
	advance := func(d time.Duration) { nowMu.Lock(); now = now.Add(d); nowMu.Unlock() }

	srv, hs := newFakeRulesServer(t)
	srv.pkgStatus = http.StatusInternalServerError
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
	}

	agent := newTestRulesHost(t, home, rulesDir, func(o *Options) {
		o.Now = getNow
	})

	countDownloads := func() int {
		n := 0
		for _, r := range srv.getRequests() {
			if strings.HasPrefix(r, "GET "+api.RulesPackagesRoute+"/") {
				n++
			}
		}
		return n
	}

	_, _, err := agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Eq(t, countDownloads(), 1)
	testassert.Len(t, srv.getReports(), 1)
	testassert.Eq(t, srv.getReports()[0].Result, api.RulesResultFailed)
	testassert.Eq(t, srv.getReports()[0].Code, api.RulesCodeDownloadFailed)

	expectedDelays := []time.Duration{
		time.Minute,
		2 * time.Minute,
		4 * time.Minute,
		8 * time.Minute,
		16 * time.Minute,
		32 * time.Minute,
		time.Hour,
		time.Hour,
	}
	downloads := 1
	for _, delay := range expectedDelays {
		advance(delay - time.Second)
		_, _, err = agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		testassert.Eq(t, countDownloads(), downloads, "retried before backoff %v", delay)

		advance(time.Second)
		_, _, err = agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		downloads++
		testassert.Eq(t, countDownloads(), downloads, "did not retry at backoff %v", delay)
	}

	srv.mu.Lock()
	srv.pkgStatus = 0
	srv.pkgData[pkgName] = []byte("corrupted-bytes")
	srv.mu.Unlock()
	advance(time.Hour)
	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(rulesDir, "KANDER-CODE-RULES.md")), origCodeRules)

	inappName, inappArchive, inappSum := buildWorkerRulesArchive(t, "2.1.0", 1, "2.1.0", "inapplicable manifest", map[string]string{
		"KANDER-CODE-RULES.md": "# bad\n",
	})
	srv.mu.Lock()
	srv.pkgData[inappName] = inappArchive
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: inappName, RulesVersion: "2.1.0", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(inappArchive)), SHA256: inappSum},
	}
	srv.requests = nil
	srv.mu.Unlock()

	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	lastReport := srv.getReports()[len(srv.getReports())-1]
	testassert.Eq(t, lastReport.Result, api.RulesResultFailed)
	testassert.Eq(t, lastReport.Code, api.RulesCodePackageInvalid)
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(rulesDir, "KANDER-CODE-RULES.md")), origCodeRules)

	advance(24 * time.Hour)
	srv.clearRequests()
	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Eq(t, countDownloads(), 0, "package_invalid must not retry while offer and version are unchanged")

	stubWorkerVersion(t, "2.1.0")
	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Eq(t, countDownloads(), 1, "package_invalid must retry after running version changes")

	stubWorkerVersion(t, "2.0.8")
	rulesDirWrite := seedEmbeddedRulesDir(t)
	pkgWriteName, pkgWriteArch, pkgWriteSum := buildWorkerRulesArchive(t, "2.0.8", 4, "2.0.8", "write fail", map[string]string{
		"KANDER-CODE-RULES.md": "# r4\n",
	})
	srv.mu.Lock()
	srv.pkgData[pkgWriteName] = pkgWriteArch
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgWriteName, RulesVersion: "2.0.8", Revision: 4, MinKanderVersion: "2.0.8", Size: int64(len(pkgWriteArch)), SHA256: pkgWriteSum},
	}
	srv.mu.Unlock()
	agentWriteFail := newTestRulesHost(t, home, rulesDirWrite, func(o *Options) {
		o.Now = getNow
		o.rulesInstallPackage = func(context.Context, config.InstallPaths, *rulespack.Package) (install.RulesPackageInstallResult, error) {
			return install.RulesPackageInstallResult{}, install.ErrRulesBusy
		}
	})
	_, _, err = agentWriteFail.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	lastReport = srv.getReports()[len(srv.getReports())-1]
	testassert.Eq(t, lastReport.Result, api.RulesResultFailed)
	testassert.Eq(t, lastReport.Code, api.RulesCodeWriteFailed)
}

func TestRulesUpdateReportRetryAndDedup(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1\n",
	})

	srv, hs := newFakeRulesServer(t)
	srv.pkgData[pkgName] = archive
	srv.reportFails = 1
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
	}

	agent := newTestRulesHost(t, home, rulesDir, nil)
	_, _, err := agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Len(t, srv.getReports(), 0)

	srv.clearRequests()
	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, srv.getRequests(), []string{
		"GET /api/v1/version",
		"GET " + api.RulesOfferRoute,
		"POST " + api.HostRulesRoute,
		"POST " + api.HostHeartbeatRoute,
	})
	testassert.Len(t, srv.getReports(), 1)
	testassert.Eq(t, srv.getReports()[0].Result, api.RulesResultInstalled)

	srv.clearRequests()
	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, srv.getRequests(), []string{
		"GET /api/v1/version",
		"GET " + api.RulesOfferRoute,
		"POST " + api.HostHeartbeatRoute,
	})
	testassert.Len(t, srv.getReports(), 1)
}

func TestRulesUpdateTimingBudgetWriteCompletionAndRenewalsUnaffected(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1\n",
	})

	srv, hs := newFakeRulesServer(t)
	srv.pkgData[pkgName] = archive
	srv.downloadDelay = 400 * time.Millisecond
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
	}

	agent := newTestRulesHost(t, home, rulesDir, func(o *Options) {
		o.RulesUpdateBudget = 160 * time.Millisecond
	})
	started := time.Now()
	_, _, err := agent.beat(t.Context(), hs.URL)
	elapsed := time.Since(started)
	testassert.NoErr(t, err)
	testassert.True(t, elapsed < 350*time.Millisecond, "budget exceeded: %v", elapsed)
	reports := srv.getReports()
	testassert.Len(t, reports, 1)
	testassert.Eq(t, reports[0].Result, api.RulesResultFailed)
	testassert.Eq(t, reports[0].Code, api.RulesCodeDownloadFailed)

	srv.mu.Lock()
	srv.downloadDelay = 0
	srv.reports = nil
	srv.mu.Unlock()
	agentSlowWrite := newTestRulesHost(t, home, rulesDir, func(o *Options) {
		o.RulesUpdateBudget = 120 * time.Millisecond
		o.rulesInstallPackage = func(ctx context.Context, paths config.InstallPaths, pkg *rulespack.Package) (install.RulesPackageInstallResult, error) {
			time.Sleep(180 * time.Millisecond)
			return install.InstallRulesPackage(context.Background(), paths, pkg)
		}
	})
	_, _, err = agentSlowWrite.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	active, err := install.ActiveRulesSource(config.InstallPaths{RulesDir: rulesDir})
	testassert.NoErr(t, err)
	testassert.Eq(t, active.Kind, install.RulesSourcePackage)

	var renewCount atomic.Int32
	renewSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/renew") {
			renewCount.Add(1)
			_ = json.NewEncoder(w).Encode(api.Renewal{Claim: api.ClaimView{Generation: 1, Status: api.ClaimActive, RenewedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Minute)}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer renewSrv.Close()

	renewHome := filepath.Join(t.TempDir(), "renew-home")
	testassert.NoErr(t, os.MkdirAll(renewHome, 0o700))
	cred := remote.Credential{
		ServerURL:     renewSrv.URL,
		ClientID:      "c-renew",
		ProjectID:     "p-1",
		TaskID:        "20261231-demo-task",
		ExecutionID:   "ex-1",
		Generation:    1,
		Token:         "tok",
		RenewInterval: api.DurationOf(50 * time.Millisecond),
		TTL:           api.DurationOf(time.Minute),
		RenewedAt:     time.Now().Add(-time.Second),
	}
	testassert.NoErr(t, remote.WriteCredential(renewHome, cred))

	w := newLoop(Options{
		Home:   renewHome,
		Tick:   20 * time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:    time.Now,
	})
	renewCtx, cancelRenew := context.WithCancel(t.Context())
	defer cancelRenew()
	w.startRenewals(renewCtx)
	defer w.stopRenewals()

	srv.mu.Lock()
	srv.downloadDelay = 250 * time.Millisecond
	srv.mu.Unlock()
	slowAgent := newTestRulesHost(t, renewHome, seedEmbeddedRulesDir(t), func(o *Options) {
		o.RulesUpdateBudget = 400 * time.Millisecond
	})
	_, _, err = slowAgent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.True(t, renewCount.Load() >= 3, "expected renewals during slow rules download, got %d", renewCount.Load())
}

func TestRulesUpdateInterruptionRecovery(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1 code\n",
		"KANDER-GIT-RULES.md":  "# r1 git\n",
	})

	srv, hs := newFakeRulesServer(t)
	srv.pkgData[pkgName] = archive
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
	}

	agent1 := newTestRulesHost(t, home, rulesDir, func(o *Options) {
		o.rulesInstallPackage = func(_ context.Context, paths config.InstallPaths, pkg *rulespack.Package) (install.RulesPackageInstallResult, error) {
			testkit.WriteFile(t, filepath.Join(paths.RulesDir, "KANDER-CODE-RULES.md"), string(pkg.Files["KANDER-CODE-RULES.md"]))
			return install.RulesPackageInstallResult{}, errors.New("simulated mid-install stop")
		}
	})
	_, _, err := agent1.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)

	agent2 := newTestRulesHost(t, home, rulesDir, nil)
	_, _, err = agent2.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	active, err := install.ActiveRulesSource(config.InstallPaths{RulesDir: rulesDir})
	testassert.NoErr(t, err)
	testassert.Eq(t, active.Kind, install.RulesSourcePackage)
	lastReport := srv.getReports()[len(srv.getReports())-1]
	testassert.Eq(t, lastReport.Result, api.RulesResultInstalled)
	testassert.DeepEq(t, lastReport.ChangedFiles, []string{"KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md"})

	home2 := filepath.Join(t.TempDir(), "client2")
	testassert.NoErr(t, os.MkdirAll(home2, 0o700))
	rulesDir2 := seedEmbeddedRulesDir(t)
	srv2, hs2 := newFakeRulesServer(t)
	srv2.pkgData[pkgName] = archive
	srv2.reportFails = 1
	srv2.taskStates["20261231-active-task"] = "working"
	srv2.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
	}
	testassert.NoErr(t, remote.WriteCredential(home2, remote.Credential{
		ServerURL:   hs2.URL,
		ClientID:    "c-host",
		ProjectID:   "p-1",
		TaskID:      "20261231-active-task",
		ExecutionID: "ex-1",
		Generation:  1,
		Token:       "tok",
		Window:      "herdr-core:t1p1",
		Session:     "agyc s-1",
	}))

	agentBeforeStop := newTestRulesHost(t, home2, rulesDir2, nil)
	_, _, err = agentBeforeStop.beat(t.Context(), hs2.URL)
	testassert.NoErr(t, err)
	testassert.Len(t, srv2.getReports(), 0)
	testassert.Len(t, srv2.getNotes(), 0)

	srv2.clearRequests()
	agentRestarted := newTestRulesHost(t, home2, rulesDir2, nil)
	_, _, err = agentRestarted.beat(t.Context(), hs2.URL)
	testassert.NoErr(t, err)
	agentRestarted.rules.notifyPending(t.Context())

	for _, req := range srv2.getRequests() {
		testassert.False(t, strings.HasPrefix(req, "GET "+api.RulesPackagesRoute+"/"), "restarted worker re-downloaded package: %v", srv2.getRequests())
	}
	testassert.Len(t, srv2.getReports(), 1)
	testassert.Eq(t, srv2.getReports()[0].Result, api.RulesResultInstalled)
	testassert.Len(t, srv2.getNotes(), 1)
}

func TestRulesUpdateVersionSkewRouteNotFoundAndReconnect(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)

	srv, hs := newFakeRulesServer(t)
	srv.offerStatus = http.StatusNotFound
	srv.offerErrCode = api.CodeRouteNotFound

	agent := newTestRulesHost(t, home, rulesDir, nil)
	var unsupported bool
	_, _, err := agent.beatWithRules(t.Context(), hs.URL, &unsupported)
	testassert.NoErr(t, err)
	testassert.True(t, unsupported)

	srv.clearRequests()
	_, _, err = agent.beatWithRules(t.Context(), hs.URL, &unsupported)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, srv.getRequests(), []string{
		"GET /api/v1/version",
		"POST " + api.HostHeartbeatRoute,
	})

	srv.mu.Lock()
	srv.heartbeatFail = true
	srv.mu.Unlock()
	_, _, err = agent.beatWithRules(t.Context(), hs.URL, &unsupported)
	testassert.Err(t, err)
	unsupported = false

	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1\n",
	})
	srv.mu.Lock()
	srv.heartbeatFail = false
	srv.offerStatus = 0
	srv.offerErrCode = ""
	srv.pkgData[pkgName] = archive
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
	}
	srv.requests = nil
	srv.mu.Unlock()

	_, _, err = agent.beatWithRules(t.Context(), hs.URL, &unsupported)
	testassert.NoErr(t, err)
	testassert.False(t, unsupported)
	testassert.Len(t, srv.getReports(), 1)
	testassert.Eq(t, srv.getReports()[0].Result, api.RulesResultInstalled)
}

func TestRulesUpdateNotificationsFilteringDedupRejectionAndTruncation(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	testassert.NoErr(t, os.MkdirAll(home, 0o700))
	rulesDir := seedEmbeddedRulesDir(t)

	const secretChangelog = "UNTRUSTED_SERVER_CHANGELOG_DO_NOT_FORWARD"
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", secretChangelog, map[string]string{
		"KANDER-CODE-RULES.md": "# updated\n",
		"leader/README.md":     "# leader only\n",
		"templates/note.md":    "# template only\n",
	})

	srv, hs := newFakeRulesServer(t)
	srv.pkgData[pkgName] = archive
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum, Changelog: secretChangelog},
	}
	srv.taskStates["20261231-working-task"] = "working"
	srv.taskStates["20261231-review-task"] = "review"
	srv.taskStates["20261231-done-task"] = "done"
	srv.taskStates["20261231-missing-route-task"] = "working"
	srv.taskStates["20261231-rejected-task"] = "working"
	srv.rejectTasks["20261231-rejected-task"] = true

	writeCred := func(task, kind, win, sess string, lost bool) {
		testassert.NoErr(t, remote.WriteCredential(home, remote.Credential{
			ServerURL:    hs.URL,
			ClientID:     "c-host",
			ProjectID:    "p-1",
			ResourceKind: kind,
			TaskID:       task,
			ExecutionID:  "ex-" + task,
			Generation:   1,
			Token:        "tok",
			Window:       win,
			Session:      sess,
			Lost:         lost,
		}))
	}
	writeCred("20261231-working-task", "", "herdr-core:t1p1", "agyc s1", false)
	writeCred("20261231-review-task", "", "herdr-core:t1p2", "agyc s2", false)
	writeCred("20261231-done-task", "", "herdr-core:t1p3", "agyc s3", false)
	writeCred("20261231-missing-route-task", "", "", "agyc s4", false)
	writeCred("20261231-rejected-task", "", "herdr-core:t1p5", "agyc s5", false)
	writeCred("20261231-integration-task", "integration", "herdr-core:t1p6", "agyc s6", false)

	agent := newTestRulesHost(t, home, rulesDir, nil)
	_, _, err := agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	agent.rules.notifyPending(t.Context())

	notes := srv.getNotes()
	testassert.Len(t, notes, 2)
	for _, n := range notes {
		testassert.Eq(t, n.Kind, api.RequestNote)
		testassert.True(t, strings.Contains(n.Message, "2.0.8-r1"), "missing version: %s", n.Message)
		testassert.True(t, strings.Contains(n.Message, "KANDER-CODE-RULES.md"), "missing changed file: %s", n.Message)
		testassert.False(t, strings.Contains(n.Message, "leader/"), "must filter leader/: %s", n.Message)
		testassert.False(t, strings.Contains(n.Message, "templates/"), "must filter templates/: %s", n.Message)
		testassert.False(t, strings.Contains(n.Message, secretChangelog), "must not forward changelog: %s", n.Message)
		testassert.True(t, strings.Contains(n.Message, "already read"), "missing selective re-read instruction: %s", n.Message)
	}

	agentRestarted := newTestRulesHost(t, home, rulesDir, nil)
	agentRestarted.rules.notifyPending(t.Context())
	testassert.Len(t, srv.getNotes(), 2, "must not duplicate notification after restart")

	homeLeader := filepath.Join(t.TempDir(), "client-leader")
	testassert.NoErr(t, os.MkdirAll(homeLeader, 0o700))
	rulesDirLeader := seedEmbeddedRulesDir(t)
	leaderPkg, leaderArch, leaderSum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "leader", map[string]string{
		"leader/KANDER-LEADER.md": "# leader change\n",
		"templates/foo.md":        "# template change\n",
	})
	srvLeader, hsLeader := newFakeRulesServer(t)
	srvLeader.pkgData[leaderPkg] = leaderArch
	srvLeader.taskStates["20261231-working-task"] = "working"
	srvLeader.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: leaderPkg, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(leaderArch)), SHA256: leaderSum},
	}
	testassert.NoErr(t, remote.WriteCredential(homeLeader, remote.Credential{
		ServerURL:   hsLeader.URL,
		ClientID:    "c-host",
		ProjectID:   "p-1",
		TaskID:      "20261231-working-task",
		ExecutionID: "ex-1",
		Generation:  1,
		Token:       "tok",
		Window:      "herdr-core:t1p1",
		Session:     "agyc s1",
	}))
	agentLeader := newTestRulesHost(t, homeLeader, rulesDirLeader, nil)
	_, _, err = agentLeader.beat(t.Context(), hsLeader.URL)
	testassert.NoErr(t, err)
	agentLeader.rules.notifyPending(t.Context())
	testassert.Len(t, srvLeader.getNotes(), 0)

	var many []string
	for i := range 55 {
		many = append(many, fmt.Sprintf("file-%02d.md", i))
	}
	msg := formatRulesNotifyMessage("2.0.8-r1", many)
	testassert.True(t, strings.Contains(msg, "- file-49.md\n"), msg)
	testassert.False(t, strings.Contains(msg, "- file-50.md\n"), msg)
	testassert.True(t, strings.Contains(msg, "... and 5 more files"), msg)
}

func TestRulesUpdateUnsupportedInstallsDevAndStore(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1\n",
	})
	srv, hs := newFakeRulesServer(t)
	srv.pkgData[pkgName] = archive
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
	}

	stubWorkerVersion(t, "2.0.8-3-gabcdef1")
	devAgent := newTestRulesHost(t, home, rulesDir, func(o *Options) {
		o.rulesSupportsUpdate = install.SupportsOnlineRulesUpdate
	})
	_, _, err := devAgent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, srv.getRequests(), []string{
		"GET /api/v1/version",
		"POST " + api.HostHeartbeatRoute,
	})
	testassert.Len(t, srv.getReports(), 0)

	stubWorkerVersion(t, "2.0.8")
	srv.clearRequests()
	storeAgent := newTestRulesHost(t, home, rulesDir, func(o *Options) {
		o.rulesSupportsUpdate = func() (bool, string) {
			return false, "Microsoft Store installations update rules through the Store"
		}
	})
	_, _, err = storeAgent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, srv.getRequests(), []string{
		"GET /api/v1/version",
		"GET " + api.RulesOfferRoute,
		"POST " + api.HostRulesRoute,
		"POST " + api.HostHeartbeatRoute,
	})
	reports := srv.getReports()
	testassert.Len(t, reports, 1)
	testassert.Eq(t, reports[0].Result, api.RulesResultUnsupportedInstall)
	testassert.Eq(t, reports[0].Code, "")
	testassert.Eq(t, reports[0].Package, pkgName)

	srv.clearRequests()
	_, _, err = storeAgent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Len(t, srv.getReports(), 1)
}

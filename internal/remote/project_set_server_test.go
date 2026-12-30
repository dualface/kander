package remote_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type recordedSetServerRequest struct {
	Method  string
	Path    string
	Headers http.Header
}

type setServerFixture struct {
	t      *testing.T
	home   string
	cfgDir string
	srv    *server.Server
	hsA    *httptest.Server
	hsB    *httptest.Server
	clA    *client.Client
	clB    *client.Client

	mu       sync.Mutex
	requests []recordedSetServerRequest
}

func newSetServerFixture(t *testing.T) *setServerFixture {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	config.ForgetServerPolicies()
	t.Cleanup(config.ForgetServerPolicies)

	srv, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	f := &setServerFixture{t: t, srv: srv}
	wrap := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.requests = append(f.requests, recordedSetServerRequest{Method: r.Method, Path: r.URL.Path, Headers: r.Header.Clone()})
			f.mu.Unlock()
			next.ServeHTTP(w, r)
		})
	}
	f.hsA = httptest.NewServer(wrap(srv.Handler()))
	f.hsB = httptest.NewServer(wrap(srv.Handler()))
	t.Cleanup(func() {
		f.hsA.Close()
		f.hsB.Close()
		_ = srv.Close()
	})

	root := t.TempDir()
	f.home = filepath.Join(root, "client")
	f.cfgDir = root
	t.Setenv(remote.EnvClientHome, f.home)
	t.Setenv(config.EnvConfig, filepath.Join(root, "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete, cfg.Language = true, "en"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	f.clA, err = client.New(f.hsA.URL, "c-test-fixture-a")
	testassert.NoErr(t, err)
	f.clB, err = client.New(f.hsB.URL, "c-test-fixture-b")
	testassert.NoErr(t, err)
	return f
}

func (f *setServerFixture) resetRequests() {
	f.mu.Lock()
	f.requests = nil
	f.mu.Unlock()
}

func (f *setServerFixture) recordedRequests() []recordedSetServerRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedSetServerRequest, len(f.requests))
	copy(out, f.requests)
	return out
}

func (f *setServerFixture) bindOriginRepo(name, origin string) (string, api.Project) {
	f.t.Helper()
	repo := testkit.InitGitRepo(f.t, testkit.WithDir(filepath.Join(f.t.TempDir(), name)), testkit.WithInitialCommit())
	testkit.RunGit(f.t, repo, "remote", "add", "origin", origin)
	info, err := f.clA.Register(f.t.Context(), name, origin)
	testassert.NoErr(f.t, err)
	overlay := filepath.Join(repo, config.OverlayFilename)
	testkit.WriteFile(f.t, overlay, `{"server":{"url":"`+f.hsA.URL+`"},"project":{"name":"`+name+`","id":"`+info.ID+`"},"future_key":"keep-me"}`)
	mainRoot := remote.ProjectDir(repo)
	testassert.NoErr(f.t, testassert.ErrOf(remote.RegisterProject(f.home, f.hsA.URL, info.ID, name, mainRoot, time.Now().UTC())))
	f.t.Chdir(repo)
	return mainRoot, info
}

func (f *setServerFixture) bindLocalRepo(name string) (string, api.Project) {
	f.t.Helper()
	repo := testkit.InitGitRepo(f.t, testkit.WithDir(filepath.Join(f.t.TempDir(), name)), testkit.WithInitialCommit())
	mainRoot := remote.ProjectDir(repo)
	binding, err := remote.ResolveRepositoryBinding(f.t.Context(), f.home, mainRoot, false)
	testassert.NoErr(f.t, err)
	testassert.True(f.t, api.IsLocalRemote(binding.Local), "local binding required: %+v", binding)
	info, err := f.clA.RegisterBinding(f.t.Context(), api.RegisterProject{Name: name, Local: binding.Local, Mode: "local"})
	testassert.NoErr(f.t, err)
	overlay := filepath.Join(repo, config.OverlayFilename)
	testkit.WriteFile(f.t, overlay, `{"server":{"url":"`+f.hsA.URL+`"},"project":{"name":"`+name+`","id":"`+info.ID+`"}}`)
	testassert.NoErr(f.t, testassert.ErrOf(remote.RegisterProject(f.home, f.hsA.URL, info.ID, name, mainRoot, time.Now().UTC())))
	f.t.Chdir(repo)
	return mainRoot, info
}

func TestProjectSetServerURLValidationAndNoLeak(t *testing.T) {
	f := newSetServerFixture(t)
	repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
	overlayPath := filepath.Join(repo, config.OverlayFilename)
	beforeOverlay := testkit.ReadFile(t, overlayPath)

	badCases := []struct {
		args   []string
		secret string
	}{
		{[]string{"set-server", "https://user:supersecret@example.com:7878", "--yes", "--json"}, "supersecret"},
		{[]string{"set-server", "http://@127.0.0.1:7878", "--yes", "--json"}, "@127.0.0.1"},
		{[]string{"set-server", "http://127.0.0.1:7878/api?token=secretquery", "--yes", "--json"}, "secretquery"},
		{[]string{"set-server", "http://127.0.0.1:7878?", "--yes", "--json"}, "7878?"},
		{[]string{"set-server", "http://127.0.0.1:7878#secretfrag", "--yes", "--json"}, "secretfrag"},
		{[]string{"set-server", "ftp://127.0.0.1:7878", "--yes", "--json"}, "ftp://"},
		{[]string{"set-server", "http://127.0.0.1:99999", "--yes", "--json"}, "99999"},
		{[]string{"set-server", f.hsB.URL, "--expect-created-at", "not-a-secret-time", "--yes", "--json"}, "not-a-secret-time"},
		{[]string{"set-server"}, ""},
	}
	for _, tc := range badCases {
		code, out, errOut := runProject(tc.args...)
		testassert.Eq(t, code, 2, "%v: out=%s err=%s", tc.args, out, errOut)
		if tc.secret != "" {
			testassert.False(t, strings.Contains(out+errOut, tc.secret), "leaked %q in output: %s %s", tc.secret, out, errOut)
		}
		testassert.Eq(t, testkit.ReadFile(t, overlayPath), beforeOverlay)
	}

	linked := filepath.Join(t.TempDir(), "linked-wt")
	testkit.RunGit(t, repo, "worktree", "add", "-b", "linked-branch", linked)
	t.Chdir(linked)
	code, _, errOut := runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectChangeRefused)
	testassert.Contains(t, errOut, repo)

	nonGit := t.TempDir()
	testkit.WriteFile(t, filepath.Join(nonGit, config.OverlayFilename), `{"server":{"url":"`+f.hsA.URL+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
	t.Chdir(nonGit)
	code, _, errOut = runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectChangeRefused)

	t.Chdir(repo)
	testkit.WriteFile(t, overlayPath, `{"server":{"url":"`+f.hsA.URL+`"},"project":{"name":"golf"}}`)
	code, _, errOut = runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectIDRequired)
}

func TestProjectSetServerOnlineDualEndpointOriginAndLocalModes(t *testing.T) {
	f := newSetServerFixture(t)
	const origin = "https://example.invalid/golf.git"
	repo, info := f.bindOriginRepo("golf", origin)
	otherRepo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "other-proj")), testkit.WithInitialCommit())
	otherDirSameProj := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "other-checkout")), testkit.WithInitialCommit())

	pv := config.PolicyValuesOf(config.DefaultConfig())
	pv.Git.BranchMode = config.GitBranchModeMainOnly
	pv.AgentLanguage = "zh-CN"
	pv.Issue.ResultOnDone = config.IssueResultAsk
	vals, err := json.Marshal(pv)
	testassert.NoErr(t, err)
	pol, err := f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(f.home, f.hsA.URL, info.ID, remote.PolicySnapshot(pol))))

	testassert.NoErr(t, remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		r.Projects = append(r.Projects,
			remote.ProjectRegistration{ServerURL: f.hsA.URL, ProjectID: api.ProjectID("other"), Project: "other", Root: remote.ProjectDir(otherRepo), RegisteredAt: time.Now().UTC()},
		)
		r.Scan = &remote.HostScan{
			ScannedAt: time.Now().UTC(),
			Projects: []remote.ProjectScan{
				{ServerURL: f.hsA.URL, ProjectID: info.ID, Project: "golf", Launchers: []string{"tmux"}},
				{ServerURL: f.hsA.URL, ProjectID: api.ProjectID("other"), Project: "other", Launchers: []string{"tmux"}},
			},
		}
		r.V1Imports = []remote.V1ImportRecord{
			{BoardPath: filepath.Join(repo, "kanban"), Status: remote.V1ImportStatusImported, ServerURL: f.hsA.URL, ProjectID: info.ID, Project: "golf"},
			{BoardPath: filepath.Join(otherDirSameProj, "kanban"), Status: remote.V1ImportStatusImported, ServerURL: f.hsA.URL, ProjectID: info.ID, Project: "golf"},
		}
		return nil
	}))
	globalBefore := testkit.ReadFile(t, filepath.Join(f.cfgDir, "config.json"))
	oldPolicyBefore := testkit.ReadFile(t, config.PolicyCachePath(f.home, f.hsA.URL, info.ID))

	f.resetRequests()
	code, out, errOut := runProject("set-server", f.hsB.URL+"/", "--yes", "--json")
	testassert.Eq(t, code, 0, "out=%s err=%s", out, errOut)

	for _, req := range f.recordedRequests() {
		testassert.Eq(t, req.Method, http.MethodGet, "must only issue read-only GETs: %+v", req)
		testassert.Eq(t, req.Headers.Get(api.HeaderClaimToken), "", "must never send claim tokens")
		testassert.Eq(t, req.Headers.Get(api.HeaderAdminToken), "", "must never send admin tokens")
	}

	res := testkit.UnmarshalJSON[remote.SetServerTestResult](t, []byte(out))
	testassert.Eq(t, res.ProjectID, info.ID)
	testassert.Eq(t, res.OldServerURL, f.hsA.URL)
	testassert.Eq(t, res.NewServerURL, f.hsB.URL)
	testassert.Eq(t, res.Unchanged, false)
	testassert.Eq(t, res.OldServerStatus, "readable")
	testassert.Eq(t, res.ContinuityProof, "created_at+policy_epoch")
	testassert.Eq(t, res.PolicySynced, true)
	testassert.Eq(t, res.HostUpdated, true)
	testassert.Eq(t, res.OverlayUpdated, true)

	overlayRaw, err := config.ReadOverlayFile(filepath.Join(repo, config.OverlayFilename))
	testassert.NoErr(t, err)
	testassert.Eq(t, overlayRaw["future_key"], any("keep-me"))
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(f.cfgDir, "config.json")), globalBefore)
	testassert.Eq(t, testkit.ReadFile(t, config.PolicyCachePath(f.home, f.hsA.URL, info.ID)), oldPolicyBefore)

	gotOrigin, err := remote.ResolveGitRemote(t.Context(), repo)
	testassert.NoErr(t, err)
	testassert.Eq(t, gotOrigin, origin)

	config.ForgetServerPolicies()
	loaded, err := config.Load(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, config.ServerURL(loaded), f.hsB.URL)
	testassert.Eq(t, loaded.Project.ID, info.ID)
	testassert.Eq(t, loaded.Policy.Source, config.PolicySourceServerCache)
	testassert.Eq(t, loaded.Policy.Epoch, pol.Epoch)
	testassert.Eq(t, loaded.Git.BranchMode, config.GitBranchModeMainOnly)

	rec, err := remote.ReadHostRecord(f.home)
	testassert.NoErr(t, err)
	_, oldRegFound := rec.Registration(f.hsA.URL, info.ID)
	testassert.False(t, oldRegFound)
	newReg, newRegFound := rec.Registration(f.hsB.URL, info.ID)
	testassert.True(t, newRegFound)
	testassert.Eq(t, newReg.Root, repo)
	_, otherFound := rec.Registration(f.hsA.URL, api.ProjectID("other"))
	testassert.True(t, otherFound)
	_, oldScanFound := rec.ScanOf(f.hsA.URL, info.ID)
	testassert.False(t, oldScanFound)
	_, newScanFound := rec.ScanOf(f.hsB.URL, info.ID)
	testassert.True(t, newScanFound)
	_, otherScanFound := rec.ScanOf(f.hsA.URL, api.ProjectID("other"))
	testassert.True(t, otherScanFound)

	impOwn, ok := rec.V1ImportOf(filepath.Join(repo, "kanban"))
	testassert.True(t, ok && impOwn.ServerURL == f.hsB.URL, "%+v", impOwn)
	impOther, ok := rec.V1ImportOf(filepath.Join(otherDirSameProj, "kanban"))
	testassert.True(t, ok && impOther.ServerURL == f.hsA.URL, "%+v", impOther)

	testassert.NoErr(t, remote.CheckRegistration(t.Context(), f.clB, newReg, f.home))

	code, out, errOut = runProject("set-server", f.hsB.URL, "--json")
	testassert.Eq(t, code, 0, "idempotent rerun without --yes must succeed: %s %s", out, errOut)
	res = testkit.UnmarshalJSON[remote.SetServerTestResult](t, []byte(out))
	testassert.Eq(t, res.Unchanged, true)
	testassert.Eq(t, res.OldServerStatus, "same_server")

	localRepo, localInfo := f.bindLocalRepo("chess")
	code, out, errOut = runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 0, "local binding switch failed: %s %s", out, errOut)
	localRes := testkit.UnmarshalJSON[remote.SetServerTestResult](t, []byte(out))
	testassert.Eq(t, localRes.ProjectID, localInfo.ID)
	testassert.Eq(t, localRes.NewServerURL, f.hsB.URL)
	rec, err = remote.ReadHostRecord(f.home)
	testassert.NoErr(t, err)
	localReg, ok := rec.Registration(f.hsB.URL, localInfo.ID)
	testassert.True(t, ok && localReg.Root == localRepo)
	testassert.NoErr(t, remote.CheckRegistration(t.Context(), f.clB, localReg, f.home))
}

func TestProjectSetServerRejectsIndependentSameNameServerAndTargetFaults(t *testing.T) {
	f := newSetServerFixture(t)
	const origin = "https://example.invalid/golf.git"
	repo, info := f.bindOriginRepo("golf", origin)
	overlayPath := filepath.Join(repo, config.OverlayFilename)
	beforeOverlay := testkit.ReadFile(t, overlayPath)

	srvOther, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	hsOther := httptest.NewServer(srvOther.Handler())
	t.Cleanup(func() { hsOther.Close(); _ = srvOther.Close() })
	clOther, err := client.New(hsOther.URL, "c-other-server")
	testassert.NoErr(t, err)
	otherInfo, err := clOther.Register(t.Context(), "golf", origin)
	testassert.NoErr(t, err)
	testassert.Eq(t, otherInfo.ID, info.ID)

	code, _, errOut := runProject("set-server", hsOther.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectEvidenceConflict)
	testassert.Eq(t, testkit.ReadFile(t, overlayPath), beforeOverlay)

	srvMissing, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	hsMissing := httptest.NewServer(srvMissing.Handler())
	t.Cleanup(func() { hsMissing.Close(); _ = srvMissing.Close() })
	code, _, errOut = runProject("set-server", hsMissing.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, api.CodeNotFound)

	hsForbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "access denied"})
	}))
	t.Cleanup(hsForbidden.Close)
	code, _, errOut = runProject("set-server", hsForbidden.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, api.CodeForbidden)

	hsOldProto := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 1, MinProtocol: 1, ServerVersion: "1.0.0"})
	}))
	t.Cleanup(hsOldProto.Close)
	code, _, errOut = runProject("set-server", hsOldProto.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, api.CodeProtocolIncompatible)

	hsClosed := httptest.NewServer(http.NotFoundHandler())
	closedURL := hsClosed.URL
	hsClosed.Close()
	code, _, errOut = runProject("set-server", closedURL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeUnreachable)

	testkit.RunGit(t, repo, "remote", "set-url", "origin", "https://example.invalid/different.git")
	code, _, errOut = runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, api.CodeProjectMismatch)
	testassert.Eq(t, testkit.ReadFile(t, overlayPath), beforeOverlay)
}

func TestProjectSetServerOfflineContinuityAndOldServerRefusal(t *testing.T) {
	f := newSetServerFixture(t)
	const origin = "https://example.invalid/golf.git"
	repo, info := f.bindOriginRepo("golf", origin)
	vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
	testassert.NoErr(t, err)
	pol, err := f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
	testassert.NoErr(t, err)

	f.hsA.Close()

	code, _, errOut := runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectEvidenceMissing)
	testassert.Contains(t, errOut, "--expect-created-at")

	cachePath := config.PolicyCachePath(f.home, f.hsA.URL, info.ID)
	testkit.WriteFile(t, cachePath, "{broken-json")
	code, _, errOut = runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectEvidenceMissing)

	code, out, errOut := runProject("set-server", f.hsB.URL, "--expect-created-at", info.CreatedAt.UTC().Format(time.RFC3339Nano), "--yes", "--json")
	testassert.Eq(t, code, 0, "offline with matching created_at must succeed: %s %s", out, errOut)
	res := testkit.UnmarshalJSON[remote.SetServerTestResult](t, []byte(out))
	testassert.Eq(t, res.OldServerStatus, "offline")
	testassert.Eq(t, res.ContinuityProof, "created_at")

	testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+f.hsA.URL+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
	testassert.NoErr(t, remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{{ServerURL: f.hsA.URL, ProjectID: info.ID, Project: "golf", Root: repo, RegisteredAt: time.Now().UTC()}}
		return nil
	}))
	testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(f.home, f.hsA.URL, info.ID, remote.PolicySnapshot(pol))))

	wrongTime := info.CreatedAt.Add(time.Minute).UTC().Format(time.RFC3339Nano)
	code, _, errOut = runProject("set-server", f.hsB.URL, "--expect-created-at", wrongTime, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectEvidenceConflict)

	code, out, errOut = runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 0, "offline with valid matching policy epoch must succeed: %s %s", out, errOut)
	res = testkit.UnmarshalJSON[remote.SetServerTestResult](t, []byte(out))
	testassert.Eq(t, res.OldServerStatus, "offline")
	testassert.Eq(t, res.ContinuityProof, "policy_epoch")

	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"not_found", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
				return
			}
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: "missing"})
		}},
		{"forbidden", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
				return
			}
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "forbidden"})
		}},
		{"protocol_skew", func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 1, MinProtocol: 1, ServerVersion: "1.0.0"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldRefusing := httptest.NewServer(tc.handler)
			t.Cleanup(oldRefusing.Close)
			testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+oldRefusing.URL+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
			testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(f.home, oldRefusing.URL, info.ID, remote.PolicySnapshot(pol))))
			code, _, errOut := runProject("set-server", f.hsB.URL, "--expect-created-at", info.CreatedAt.UTC().Format(time.RFC3339Nano), "--yes", "--json")
			testassert.Eq(t, code, 1, errOut)
			testassert.Contains(t, errOut, remote.CodeProjectOldServerRefused)
		})
	}
}

func TestProjectSetServerBlockersAndRegistrationConflict(t *testing.T) {
	f := newSetServerFixture(t)
	repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
	foreignDir := t.TempDir()

	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(f.home, f.hsB.URL, info.ID, "golf", foreignDir, time.Now().UTC())))
	code, _, errOut := runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectRegistrationConflict)
	testassert.Contains(t, errOut, foreignDir)

	testassert.NoErr(t, remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		r.Projects = nil
		return nil
	}))

	oldCred := remote.Credential{
		ServerURL: f.hsA.URL, ClientID: "c-test", ProjectID: info.ID,
		TaskID: "20261230-demo-task", ExecutionID: "x-active-1", Generation: 1, Token: "tok-old",
	}
	testassert.NoErr(t, remote.WriteCredential(f.home, oldCred))
	code, _, errOut = runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectLocalBusy)
	testassert.Contains(t, errOut, "x-active-1")
	testassert.NoErr(t, remote.RemoveCredential(f.home, oldCred))

	targetInt := remote.Credential{
		ResourceKind: "integration", ServerURL: f.hsB.URL, ClientID: "c-test", ProjectID: info.ID,
		TaskID: "20261230-int-task", ExecutionID: "x-int-1", Generation: 1, Token: "tok-int",
	}
	testassert.NoErr(t, remote.WriteCredential(f.home, targetInt))
	code, _, errOut = runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectLocalBusy)
	testassert.Contains(t, errOut, "x-int-1")
	testassert.NoErr(t, remote.RemoveCredential(f.home, targetInt))

	handoffPath := filepath.Join(f.home, "projects", remote.ProjectNamespaceForTest(f.hsA.URL, info.ID), "scheduled-handoffs", "x-handoff-1.json")
	testkit.WriteFile(t, handoffPath, `{}`)
	code, _, errOut = runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectLocalBusy)
	testassert.Contains(t, errOut, "x-handoff-1")
	testassert.NoErr(t, os.Remove(handoffPath))

	finishPath := filepath.Join(f.home, "projects", remote.ProjectNamespaceForTest(f.hsB.URL, info.ID), "scheduled-finishes", "x-finish-1.json")
	testkit.WriteFile(t, finishPath, `{}`)
	code, _, errOut = runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectLocalBusy)
	testassert.Contains(t, errOut, "x-finish-1")
	testassert.NoErr(t, os.Remove(finishPath))

	oldPrivateFile := filepath.Join(f.home, "projects", remote.ProjectNamespaceForTest(f.hsA.URL, info.ID), "keep.txt")
	testkit.WriteFile(t, oldPrivateFile, "keep")
	retainedPath := filepath.Join(f.home, "retained-executions", remote.ProjectNamespaceForTest(f.hsA.URL, info.ID), "20261230-demo-task", "x-active-1.json")
	_, err := os.Stat(retainedPath)
	testassert.NoErr(t, err)

	code, out, errOut := runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 0, "switch after clearing blockers and missing registration should succeed: %s %s", out, errOut)
	_, err = os.Stat(oldPrivateFile)
	testassert.NoErr(t, err)
	_, err = os.Stat(retainedPath)
	testassert.NoErr(t, err)
	newCredDir := filepath.Join(f.home, "executions", remote.ProjectNamespaceForTest(f.hsB.URL, info.ID), "20261230-demo-task")
	_, err = os.Stat(newCredDir)
	testassert.True(t, os.IsNotExist(err), "old credentials must not be copied to new server namespace")
	rec, err := remote.ReadHostRecord(f.home)
	testassert.NoErr(t, err)
	reg, ok := rec.Registration(f.hsB.URL, info.ID)
	testassert.True(t, ok && reg.Root == repo)
}

func TestProjectSetServerConfirmationCancellationDriftAndPartialRetry(t *testing.T) {
	f := newSetServerFixture(t)
	repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
	vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
	testassert.NoErr(t, err)
	_, err = f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
	testassert.NoErr(t, err)

	overlayPath := filepath.Join(repo, config.OverlayFilename)
	beforeOverlay := testkit.ReadFile(t, overlayPath)
	hostPath := filepath.Join(f.home, remote.HostRecordName)
	beforeHost := testkit.ReadFile(t, hostPath)

	code, _, errOut := runProject("set-server", f.hsB.URL, "--json")
	testassert.Eq(t, code, 2, errOut)
	testassert.Contains(t, errOut, command.CodeInteractive)
	testassert.Eq(t, testkit.ReadFile(t, overlayPath), beforeOverlay)

	restorePrompt := remote.SetPolicyPromptForTest(func() bool { return true }, strings.NewReader("n\n"))
	t.Cleanup(restorePrompt)
	code, _, errOut = runProject("set-server", f.hsB.URL)
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, f.hsA.URL)
	testassert.Contains(t, errOut, f.hsB.URL)
	testassert.Contains(t, errOut, info.ID)
	testassert.Eq(t, testkit.ReadFile(t, overlayPath), beforeOverlay)
	testassert.Eq(t, testkit.ReadFile(t, hostPath), beforeHost)
	testassert.Eq(t, config.ReadPolicyCache(f.home, f.hsB.URL, info.ID).Status, config.PolicyCacheMissing)

	_, err = remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: f.hsB.URL, Yes: true}, remote.SetServerTestHooks{
		AfterConfirm: func() error {
			testkit.WriteFile(t, overlayPath, `{"server":{"url":"`+f.hsA.URL+`"},"project":{"name":"golf","id":"`+info.ID+`"},"language":"ja"}`)
			return nil
		},
	})
	driftCode, _ := command.Describe(err)
	testassert.Eq(t, driftCode, remote.CodeProjectChangeDrifted, "%v", err)
	testassert.Contains(t, testkit.ReadFile(t, overlayPath), `"language":"ja"`)

	testkit.WriteFile(t, overlayPath, beforeOverlay)
	_, err = remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: f.hsB.URL, Yes: true}, remote.SetServerTestHooks{
		AfterConfirm: func() error {
			return remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
				r.Projects = append(r.Projects, remote.ProjectRegistration{ServerURL: f.hsA.URL, ProjectID: info.ID, Project: "golf", Root: filepath.Join(t.TempDir(), "concurrent"), RegisteredAt: time.Now().UTC()})
				return nil
			})
		},
	})
	driftCode, _ = command.Describe(err)
	testassert.Eq(t, driftCode, remote.CodeProjectChangeDrifted, "%v", err)

	otherCheckout := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "sibling-checkout")), testkit.WithInitialCommit())
	otherRoot := remote.ProjectDir(otherCheckout)
	testassert.NoErr(t, remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{
			{ServerURL: f.hsA.URL, ProjectID: info.ID, Project: "golf", Root: repo, RegisteredAt: time.Now().UTC()},
			{ServerURL: f.hsA.URL, ProjectID: info.ID, Project: "golf", Root: otherRoot, RegisteredAt: time.Now().UTC()},
		}
		return nil
	}))

	_, err = remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: f.hsB.URL, Yes: true}, remote.SetServerTestHooks{
		WritePolicyCache: func(context.Context, string, string, string, config.PolicySnapshot) error {
			return errors.New("policy cache disk full")
		},
	})
	failCode, failMsg := command.Describe(err)
	testassert.Eq(t, failCode, remote.CodeProjectLocalSyncFailed, "%v", err)
	testassert.Contains(t, failMsg, "policy_cache")
	testassert.Eq(t, testkit.ReadFile(t, overlayPath), beforeOverlay)

	_, err = remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: f.hsB.URL, Yes: true}, remote.SetServerTestHooks{
		WriteHostRecord: func(string, func(*remote.HostRecord) error) error {
			return errors.New("disk full on host.json")
		},
	})
	failCode, failMsg = command.Describe(err)
	testassert.Eq(t, failCode, remote.CodeProjectLocalSyncFailed, "%v", err)
	testassert.Contains(t, failMsg, "policy_cache")
	testassert.Contains(t, failMsg, "host_registration")
	testassert.Contains(t, failMsg, "project_overlay")
	testassert.Eq(t, testkit.ReadFile(t, overlayPath), beforeOverlay)

	_, err = remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: f.hsB.URL, Yes: true}, remote.SetServerTestHooks{
		WriteOverlay: func(string, map[string]any, map[string]any) (string, error) {
			return "", errors.New("overlay write interrupted")
		},
	})
	failCode, failMsg = command.Describe(err)
	testassert.Eq(t, failCode, remote.CodeProjectLocalSyncFailed, "%v", err)
	testassert.Contains(t, failMsg, "host_registration")
	testassert.Contains(t, failMsg, "project_overlay")

	res, err := remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: f.hsB.URL, Yes: true}, remote.SetServerTestHooks{})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.OverlayUpdated, true)
	testassert.Eq(t, res.HostUpdated, false)

	rec, err := remote.ReadHostRecord(f.home)
	testassert.NoErr(t, err)
	oldOtherReg, ok := rec.Registration(f.hsA.URL, info.ID)
	testassert.True(t, ok && oldOtherReg.Root == otherRoot, "must not delete other directory's registration on old server: %+v", rec.Projects)
	newOwnReg, ok := rec.Registration(f.hsB.URL, info.ID)
	testassert.True(t, ok && newOwnReg.Root == repo)

	testassert.NoErr(t, remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{
			{ServerURL: f.hsA.URL, ProjectID: info.ID, Project: "golf", Root: repo, RegisteredAt: time.Now().UTC()},
			{ServerURL: f.hsA.URL, ProjectID: info.ID, Project: "golf", Root: otherRoot, RegisteredAt: time.Now().UTC()},
		}
		return nil
	}))
	res, err = remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: f.hsB.URL, Yes: true}, remote.SetServerTestHooks{})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.HostUpdated, true)
	testassert.Eq(t, res.OverlayUpdated, false)
	rec, err = remote.ReadHostRecord(f.home)
	testassert.NoErr(t, err)
	oldOtherReg, ok = rec.Registration(f.hsA.URL, info.ID)
	testassert.True(t, ok && oldOtherReg.Root == otherRoot)
	newOwnReg, ok = rec.Registration(f.hsB.URL, info.ID)
	testassert.True(t, ok && newOwnReg.Root == repo)

	testassert.NoErr(t, remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{
			{ServerURL: f.hsB.URL, ProjectID: info.ID, Project: "golf", Root: repo, RegisteredAt: time.Now().UTC()},
		}
		return nil
	}))
	_, err = remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: f.hsA.URL, Yes: true}, remote.SetServerTestHooks{
		AfterConfirm: func() error {
			_, rerr := f.clB.Project(info.ID).Rename(t.Context(), client.NewKey(), api.ProjectRename{ExpectedName: "golf", NewName: "tennis"})
			return rerr
		},
	})
	driftCode, _ = command.Describe(err)
	testassert.Eq(t, driftCode, remote.CodeProjectChangeDrifted, "%v", err)
}

func TestProjectSetServerHelpAndLocales(t *testing.T) {
	code, out, errOut := runProject("--help")
	testassert.Eq(t, code, 0, errOut)
	testassert.Contains(t, out, "set-server")
	testassert.Contains(t, out, "--expect-created-at")

	code, out, errOut = runProject("--help", "--json")
	testassert.Eq(t, code, 0, errOut)
	testassert.Contains(t, out, "set-server")
	testassert.Contains(t, out, "--expect-created-at")

	for _, lang := range []string{"en", "cn", "tw", "ja", "ko"} {
		offlineMsg := i18n.Text(lang, "project.set_server_evidence_missing_offline", "http://old:7878", i18n.Text(lang, "project.set_server_cache_missing"))
		testassert.Contains(t, offlineMsg, "--expect-created-at", lang)
		testassert.Contains(t, offlineMsg, "kander project show --json", lang)
		doneMsg := i18n.Text(lang, "project.set_server_done", "golf", api.ProjectID("golf"), "http://old:7878", "http://new:7878")
		testassert.Contains(t, doneMsg, "http://new:7878", lang)
	}
}

func TestProjectSetServerCancelledContextWritesNothing(t *testing.T) {
	f := newSetServerFixture(t)
	repo, _ := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
	overlayPath := filepath.Join(repo, config.OverlayFilename)
	beforeOverlay := testkit.ReadFile(t, overlayPath)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := remote.ExecuteProjectSetServerForTest(ctx, remote.SetServerTestOptions{NewServerURL: f.hsB.URL, Yes: true}, remote.SetServerTestHooks{})
	testassert.True(t, err != nil)
	testassert.Eq(t, testkit.ReadFile(t, overlayPath), beforeOverlay)
}

func TestProjectSetServerHangingOldServerTimeoutAndRecheckUnreachable(t *testing.T) {
	restoreTimeout := remote.SetOldProbeTimeoutForTest(150 * time.Millisecond)
	t.Cleanup(restoreTimeout)

	f := newSetServerFixture(t)
	const origin = "https://example.invalid/golf.git"
	repo, info := f.bindOriginRepo("golf", origin)
	vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
	testassert.NoErr(t, err)
	pol, err := f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
	testassert.NoErr(t, err)

	hanging := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(hanging.Close)

	overlayPath := filepath.Join(repo, config.OverlayFilename)
	testkit.WriteFile(t, overlayPath, `{"server":{"url":"`+hanging.URL+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
	testassert.NoErr(t, remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{{ServerURL: hanging.URL, ProjectID: info.ID, Project: "golf", Root: repo, RegisteredAt: time.Now().UTC()}}
		return nil
	}))
	testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(f.home, hanging.URL, info.ID, remote.PolicySnapshot(pol))))

	code, out, errOut := runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 0, "hanging old server with matching policy epoch must switch: %s %s", out, errOut)
	res := testkit.UnmarshalJSON[remote.SetServerTestResult](t, []byte(out))
	testassert.Eq(t, res.OldServerStatus, "offline")
	testassert.Eq(t, res.ContinuityProof, "policy_epoch")
	loaded, err := config.Load(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, config.ServerURL(loaded), f.hsB.URL)

	testkit.WriteFile(t, overlayPath, `{"server":{"url":"`+hanging.URL+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
	testassert.NoErr(t, remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{{ServerURL: hanging.URL, ProjectID: info.ID, Project: "golf", Root: repo, RegisteredAt: time.Now().UTC()}}
		return nil
	}))
	testassert.NoErr(t, os.Remove(config.PolicyCachePath(f.home, hanging.URL, info.ID)))

	code, out, errOut = runProject("set-server", f.hsB.URL, "--expect-created-at", info.CreatedAt.UTC().Format(time.RFC3339Nano), "--yes", "--json")
	testassert.Eq(t, code, 0, "hanging old server with matching created_at must switch: %s %s", out, errOut)
	res = testkit.UnmarshalJSON[remote.SetServerTestResult](t, []byte(out))
	testassert.Eq(t, res.OldServerStatus, "offline")
	testassert.Eq(t, res.ContinuityProof, "created_at")

	testkit.WriteFile(t, overlayPath, `{"server":{"url":"`+hanging.URL+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
	hsTemp := httptest.NewServer(f.srv.Handler())
	t.Cleanup(hsTemp.Close)
	_, err = remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{
		NewServerURL:    hsTemp.URL,
		ExpectCreatedAt: &info.CreatedAt,
		Yes:             true,
	}, remote.SetServerTestHooks{
		AfterConfirm: func() error {
			hsTemp.Close()
			return nil
		},
	})
	recheckCode, _ := command.Describe(err)
	testassert.Eq(t, recheckCode, remote.CodeUnreachable, "unreachable target during recheck must not report drift: %v", err)
}

func TestProjectSetServerIdempotentWithActiveExecution(t *testing.T) {
	f := newSetServerFixture(t)
	repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
	vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
	testassert.NoErr(t, err)
	_, err = f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
	testassert.NoErr(t, err)

	code, out, errOut := runProject("set-server", f.hsB.URL, "--yes", "--json")
	testassert.Eq(t, code, 0, "%s %s", out, errOut)

	overlayPath := filepath.Join(repo, config.OverlayFilename)
	hostPath := filepath.Join(f.home, remote.HostRecordName)
	beforeOverlay := testkit.ReadFile(t, overlayPath)
	beforeHost := testkit.ReadFile(t, hostPath)

	activeCred := remote.Credential{
		ServerURL: f.hsB.URL, ClientID: "c-test", ProjectID: info.ID,
		TaskID: "20261230-active-task", ExecutionID: "x-running-1", Generation: 1, Token: "tok-active",
	}
	testassert.NoErr(t, remote.WriteCredential(f.home, activeCred))

	code, out, errOut = runProject("set-server", f.hsB.URL, "--json")
	testassert.Eq(t, code, 0, "idempotent set-server with active execution must succeed: %s %s", out, errOut)
	res := testkit.UnmarshalJSON[remote.SetServerTestResult](t, []byte(out))
	testassert.Eq(t, res.Unchanged, true)
	testassert.Eq(t, res.OverlayUpdated, false)
	testassert.Eq(t, res.HostUpdated, false)
	testassert.Eq(t, res.PolicySynced, false)
	testassert.Eq(t, testkit.ReadFile(t, overlayPath), beforeOverlay)
	testassert.Eq(t, testkit.ReadFile(t, hostPath), beforeHost)
}

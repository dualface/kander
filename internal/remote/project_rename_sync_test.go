package remote_test

import (
	"context"
	"encoding/json"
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
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type renameSyncJSONResult struct {
	ProjectID    string           `json:"project_id"`
	OldName      string           `json:"old_name"`
	NewName      string           `json:"new_name"`
	ServerURL    string           `json:"server_url"`
	Unchanged    bool             `json:"unchanged"`
	LocalSynced  bool             `json:"local_synced"`
	UpdatedFiles []string         `json:"updated_files"`
	SkippedDirs  []string         `json:"skipped_directories"`
	Notices      []command.Notice `json:"notices"`
}

type recordedHTTPRequest struct {
	Method string
	Path   string
}

type syncTestHarness struct {
	t   *testing.T
	srv *server.Server
	url string

	mu         sync.Mutex
	requests   []recordedHTTPRequest
	beforeGet  func(call int, r *http.Request)
	projectGet atomic.Int32
}

func newSyncTestHarness(t *testing.T) *syncTestHarness {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	srv, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	h := &syncTestHarness{t: t, srv: srv}
	handler := srv.Handler()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.requests = append(h.requests, recordedHTTPRequest{Method: r.Method, Path: r.URL.Path})
		hook := h.beforeGet
		h.mu.Unlock()
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/projects/p-") && strings.Count(r.URL.Path, "/") == 4 {
			call := int(h.projectGet.Add(1))
			if hook != nil {
				hook(call, r)
			}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { hs.Close(); srv.Close() })
	h.url = hs.URL
	return h
}

func (h *syncTestHarness) resetRequests() {
	h.mu.Lock()
	h.requests = nil
	h.mu.Unlock()
	h.projectGet.Store(0)
}

func (h *syncTestHarness) snapshotRequests() []recordedHTTPRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.requests)
}

func (h *syncTestHarness) setBeforeProjectGet(fn func(call int, r *http.Request)) {
	h.mu.Lock()
	h.beforeGet = fn
	h.mu.Unlock()
}

type syncTestHost struct {
	t          *testing.T
	home       string
	configPath string
}

func newSyncTestHost(t *testing.T) *syncTestHost {
	t.Helper()
	root := t.TempDir()
	host := &syncTestHost{
		t:          t,
		home:       filepath.Join(root, "client"),
		configPath: filepath.Join(root, "config.json"),
	}
	host.activate()
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	return host
}

func (h *syncTestHost) activate() {
	h.t.Helper()
	h.t.Setenv(remote.EnvClientHome, h.home)
	h.t.Setenv(config.EnvConfig, h.configPath)
}

func (h *syncTestHost) initCheckout(serverURL, project, origin string) string {
	h.t.Helper()
	h.activate()
	repo := testkit.InitGitRepo(h.t, testkit.WithDir(filepath.Join(h.t.TempDir(), "repo")), testkit.WithInitialCommit())
	if origin != "" {
		testkit.RunGit(h.t, repo, "remote", "add", "origin", origin)
	}
	h.t.Chdir(repo)
	code, out, errOut := commandtest.Capture(func() int {
		return commandtest.Run(remote.NewInitCommand(), "--server", serverURL, "--project", project)
	})
	testassert.Eq(h.t, code, 0, "init: %s %s", out, errOut)
	return repo
}

func (h *syncTestHost) runProject(repo string, args ...string) (int, string, string) {
	h.t.Helper()
	h.activate()
	if repo != "" {
		h.t.Chdir(repo)
	}
	return commandtest.Capture(func() int {
		return commandtest.Run(remote.NewProjectCommand(server.ListProjectsOffline), args...)
	})
}

func (h *syncTestHost) loadConfig(repo string) *config.Config {
	h.t.Helper()
	h.activate()
	cfg, err := config.LoadFor(repo)
	testassert.NoErr(h.t, err)
	return cfg
}

func (h *syncTestHost) record() remote.HostRecord {
	h.t.Helper()
	rec, err := remote.ReadHostRecord(h.home)
	testassert.NoErr(h.t, err)
	return rec
}

func TestProjectRenameSyncDualClientMultipleRenamesAndReusedOldName(t *testing.T) {
	h := newSyncTestHarness(t)
	hostA := newSyncTestHost(t)
	hostB := newSyncTestHost(t)

	const origin = "https://example.invalid/shared-app.git"
	repoA := hostA.initCheckout(h.url, "golf", origin)
	repoB := hostB.initCheckout(h.url, "golf", origin)
	otherRepoB := hostB.initCheckout(h.url, "chess", "https://example.invalid/other.git")

	origID := hostA.loadConfig(repoA).Project.ID
	testassert.Eq(t, origID, api.ProjectID("golf"))
	testassert.Eq(t, hostB.loadConfig(repoB).Project.ID, origID)

	hostA.activate()
	sessA, err := remote.OpenWith(t.Context(), hostA.loadConfig(repoA), repoA, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)
	boardPathBefore := sessA.Info.BoardPath
	vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
	testassert.NoErr(t, err)
	pol, err := sessA.Project.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{
		ExpectedRevision: 0,
		Values:           vals,
		Submitter:        "tester",
	})
	testassert.NoErr(t, err)
	created, err := sessA.Project.NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type:     "feature",
		Slug:     "sync-card",
		Title:    "Keep task across renames",
		Language: "en",
	})
	testassert.NoErr(t, err)
	taskID := created.TaskID

	overlayB := filepath.Join(repoB, config.OverlayFilename)
	testkit.WriteFile(t, overlayB, `{"server":{"url":"`+h.url+`"},"project":{"name":"golf","id":"`+origID+`","extra_key":"keep"},"language":"ja"}`)
	testassert.NoErr(t, remote.UpdateHostRecord(hostB.home, func(r *remote.HostRecord) error {
		r.V1Imports = append(r.V1Imports, remote.V1ImportRecord{
			BoardPath:  filepath.Join(repoB, "kanban"),
			Status:     remote.V1ImportStatusImported,
			ServerURL:  h.url,
			ProjectID:  origID,
			Project:    "golf",
			RecordedAt: time.Now().UTC(),
		})
		r.Scan = &remote.HostScan{
			ScannedAt: time.Now().UTC(),
			Projects: []remote.ProjectScan{
				{ServerURL: h.url, ProjectID: origID, Project: "golf"},
				{ServerURL: h.url, ProjectID: api.ProjectID("chess"), Project: "chess"},
			},
		}
		return nil
	}))

	code, out, errOut := hostA.runProject(repoA, "rename", "tennis", "--yes", "--json")
	testassert.Eq(t, code, 0, "%s %s", out, errOut)
	testassert.Contains(t, out, "kander project rename --sync")

	code, out, errOut = hostA.runProject(repoA, "rename", "squash", "--yes", "--json")
	testassert.Eq(t, code, 0, "%s %s", out, errOut)
	testassert.Eq(t, hostA.loadConfig(repoA).Project, config.Project{Name: "squash", ID: origID})
	testassert.Eq(t, hostA.record().Projects[0].Project, "squash")

	adminClient, err := client.New(h.url, "c-reuse-client")
	testassert.NoErr(t, err)
	reusedInfo, err := adminClient.Register(t.Context(), "golf", "https://example.invalid/new-golf.git")
	testassert.NoErr(t, err)
	testassert.NotEq(t, reusedInfo.ID, origID)

	hostB.activate()
	_, err = remote.OpenWith(t.Context(), hostB.loadConfig(repoB), repoB, remote.OpenOptions{SkipWorkerStart: true})
	testassert.True(t, api.IsCode(err, api.CodeProjectMismatch), "err=%v", err)
	testassert.Contains(t, err.Error(), "squash")
	testassert.Contains(t, err.Error(), "kander project rename --sync")

	h.resetRequests()
	code, out, errOut = hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
	testassert.Eq(t, code, 0, "%s %s", out, errOut)

	reqs := h.snapshotRequests()
	testassert.True(t, len(reqs) >= 2, "expected version and project lookups, got %+v", reqs)
	for _, req := range reqs {
		testassert.Eq(t, req.Method, http.MethodGet, "sync must never write to server: %+v", reqs)
		testassert.True(t, req.Path == "/api/v1/version" || req.Path == "/api/v1/projects/"+origID, "unexpected request path: %+v", req)
	}

	res := testkit.UnmarshalJSON[renameSyncJSONResult](t, []byte(out))
	testassert.Eq(t, res.ProjectID, origID)
	testassert.Eq(t, res.OldName, "golf")
	testassert.Eq(t, res.NewName, "squash")
	testassert.Eq(t, res.ServerURL, h.url)
	testassert.False(t, res.Unchanged)
	testassert.True(t, res.LocalSynced)
	testassert.Len(t, res.UpdatedFiles, 2)

	testassert.Eq(t, hostB.loadConfig(repoB).Project, config.Project{Name: "squash", ID: origID})
	rawOverlayB := testkit.ReadFile(t, overlayB)
	testassert.Contains(t, rawOverlayB, `"extra_key": "keep"`)
	testassert.Contains(t, rawOverlayB, `"language": "ja"`)

	gotOriginB, err := remote.ResolveGitRemote(t.Context(), repoB)
	testassert.NoErr(t, err)
	testassert.Eq(t, gotOriginB, origin)

	recB := hostB.record()
	regOrig, ok := recB.Registration(h.url, origID)
	testassert.True(t, ok)
	testassert.Eq(t, regOrig.Project, "squash")
	regChess, ok := recB.Registration(h.url, api.ProjectID("chess"))
	testassert.True(t, ok)
	testassert.Eq(t, regChess.Project, "chess")
	testassert.Eq(t, hostB.loadConfig(otherRepoB).Project.Name, "chess")
	testassert.Eq(t, recB.V1Imports[0].Project, "squash")
	scanOrig, ok := recB.ScanOf(h.url, origID)
	testassert.True(t, ok)
	testassert.Eq(t, scanOrig.Project, "squash")
	scanChess, ok := recB.ScanOf(h.url, api.ProjectID("chess"))
	testassert.True(t, ok)
	testassert.Eq(t, scanChess.Project, "chess")

	hostB.activate()
	sessB, err := remote.OpenWith(t.Context(), hostB.loadConfig(repoB), repoB, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)
	testassert.Eq(t, sessB.Info.ID, origID)
	testassert.Eq(t, sessB.Info.Name, "squash")
	testassert.Eq(t, sessB.Info.BoardPath, boardPathBefore)
	testassert.True(t, sessB.Info.Policy != nil && sessB.Info.Policy.Epoch == pol.Epoch)
	tasks, err := sessB.Project.List(t.Context(), "")
	testassert.NoErr(t, err)
	testassert.Len(t, tasks.Tasks, 1)
	testassert.Eq(t, tasks.Tasks[0].TaskID, taskID)

	overlayBytesBefore := testkit.ReadFile(t, overlayB)
	hostBytesBefore := testkit.ReadFile(t, filepath.Join(hostB.home, remote.HostRecordName))
	h.resetRequests()
	code, out, errOut = hostB.runProject(repoB, "rename", "--sync", "--json")
	testassert.Eq(t, code, 0, "%s %s", out, errOut)
	res2 := testkit.UnmarshalJSON[renameSyncJSONResult](t, []byte(out))
	testassert.True(t, res2.Unchanged)
	testassert.False(t, res2.LocalSynced)
	testassert.Len(t, res2.UpdatedFiles, 0)
	testassert.Eq(t, testkit.ReadFile(t, overlayB), overlayBytesBefore)
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(hostB.home, remote.HostRecordName)), hostBytesBefore)
	for _, req := range h.snapshotRequests() {
		testassert.Eq(t, req.Method, http.MethodGet)
	}
}

func TestProjectRenameSyncRegistrationLagAndUnavailableDir(t *testing.T) {
	h := newSyncTestHarness(t)
	hostA := newSyncTestHost(t)
	hostB := newSyncTestHost(t)

	const origin = "https://example.invalid/app.git"
	repoA := hostA.initCheckout(h.url, "golf", origin)
	repoB := hostB.initCheckout(h.url, "golf", origin)
	origID := hostA.loadConfig(repoA).Project.ID

	code, _, errOut := hostA.runProject(repoA, "rename", "tennis", "--yes", "--json")
	testassert.Eq(t, code, 0, errOut)

	overlayB := filepath.Join(repoB, config.OverlayFilename)
	testkit.WriteFile(t, overlayB, `{"server":{"url":"`+h.url+`"},"project":{"name":"tennis","id":"`+origID+`"}}`)

	code, _, errOut = hostB.runProject(repoB, "rename", "--sync", "--json")
	testassert.Eq(t, code, 2, errOut)
	testassert.Contains(t, errOut, "interactive_required")

	code, out, errOut := hostB.runProject(repoB, "rename", "--sync", "--yes")
	testassert.Eq(t, code, 0, "%s %s", out, errOut)
	testassert.Contains(t, out, "Synced local project records for tennis")
	reg, ok := hostB.record().Registration(h.url, origID)
	testassert.True(t, ok)
	testassert.Eq(t, reg.Project, "tennis")

	missingDir := filepath.Join(t.TempDir(), "gone-checkout")
	testkit.WriteFile(t, overlayB, `{"server":{"url":"`+h.url+`"},"project":{"name":"golf","id":"`+origID+`"}}`)
	testassert.NoErr(t, remote.UpdateHostRecord(hostB.home, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{
			{ServerURL: h.url, ProjectID: origID, Project: "golf", Root: missingDir, RegisteredAt: time.Now().UTC()},
		}
		return nil
	}))
	code, out, errOut = hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
	testassert.Eq(t, code, 0, "%s %s", out, errOut)
	testassert.Contains(t, out, "project_rename_directory_skipped")
	res := testkit.UnmarshalJSON[renameSyncJSONResult](t, []byte(out))
	testassert.False(t, res.Unchanged)
	testassert.True(t, res.LocalSynced)
	testassert.DeepEq(t, res.SkippedDirs, []string{missingDir})
	testassert.Eq(t, hostB.loadConfig(repoB).Project.Name, "tennis")
	reg, ok = hostB.record().Registration(h.url, origID)
	testassert.True(t, ok)
	testassert.Eq(t, reg.Project, "tennis")

	noIDRepo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "noid")), testkit.WithInitialCommit())
	noIDOverlay := filepath.Join(noIDRepo, config.OverlayFilename)
	noIDBefore := `{"server":{"url":"` + h.url + `"},"project":{"name":"golf"}}`
	testkit.WriteFile(t, noIDOverlay, noIDBefore)
	testkit.WriteFile(t, overlayB, `{"server":{"url":"`+h.url+`"},"project":{"name":"golf","id":"`+origID+`"}}`)
	testassert.NoErr(t, remote.UpdateHostRecord(hostB.home, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{
			{ServerURL: h.url, ProjectID: origID, Project: "golf", Root: noIDRepo, RegisteredAt: time.Now().UTC()},
		}
		return nil
	}))
	code, _, errOut = hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
	testassert.Eq(t, code, 0, errOut)
	testassert.Eq(t, testkit.ReadFile(t, noIDOverlay), noIDBefore, "sync must not touch registered checkout without matching persisted project.id")
}

func TestProjectRenameSyncUsageAndIdentityRefusals(t *testing.T) {
	h := newSyncTestHarness(t)
	host := newSyncTestHost(t)
	repo := host.initCheckout(h.url, "golf", "https://example.invalid/app.git")
	overlay := filepath.Join(repo, config.OverlayFilename)
	before := testkit.ReadFile(t, overlay)

	h.resetRequests()
	for _, args := range [][]string{
		{"rename", "--sync", "tennis"},
		{"rename", "--sync", "--project", "golf"},
		{"rename", "--sync", "--server", h.url},
		{"rename", "--sync", "--project", "golf", "--server", h.url, "tennis"},
	} {
		code, _, _ := host.runProject(repo, args...)
		testassert.Eq(t, code, 2, "args=%v", args)
	}
	testassert.Len(t, h.snapshotRequests(), 0)
	testassert.Eq(t, testkit.ReadFile(t, overlay), before)

	unboundDir := t.TempDir()
	code, _, errOut := host.runProject(unboundDir, "rename", "--sync", "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, "not_configured")
	testassert.Len(t, h.snapshotRequests(), 0)

	freshHome := filepath.Join(t.TempDir(), "fresh-home")
	t.Setenv(remote.EnvClientHome, freshHome)
	testkit.WriteFile(t, overlay, `{"server":{"url":"`+h.url+`"},"project":{"name":"golf"}}`)
	code, _, errOut = commandtest.Capture(func() int {
		t.Chdir(repo)
		return commandtest.Run(remote.NewProjectCommand(server.ListProjectsOffline), "rename", "--sync", "--yes", "--json")
	})
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectIDRequired)
	testassert.Contains(t, errOut, "project.id")
	testassert.Len(t, h.snapshotRequests(), 0)
	_, statErr := os.Stat(freshHome)
	testassert.True(t, os.IsNotExist(statErr), "missing ID refusal must not create client home")

	testkit.WriteFile(t, overlay, `{"server":{"url":"`+h.url+`"},"project":{"name":"golf","id":"not-a-valid-id"}}`)
	code, _, errOut = host.runProject(repo, "rename", "--sync", "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Len(t, h.snapshotRequests(), 0)

	missingID := "p-00000000000000ff"
	testkit.WriteFile(t, overlay, `{"server":{"url":"`+h.url+`"},"project":{"name":"golf","id":"`+missingID+`"}}`)
	h.resetRequests()
	code, _, errOut = host.runProject(repo, "rename", "--sync", "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, api.CodeNotFound)
	testassert.Contains(t, errOut, missingID)
	for _, req := range h.snapshotRequests() {
		testassert.True(t, req.Path == "/api/v1/version" || req.Path == "/api/v1/projects/"+missingID, "must never fall back to name lookup: %+v", req)
	}

	testkit.WriteFile(t, overlay, `{"server":{"url":"http://127.0.0.1:1"},"project":{"name":"golf","id":"`+api.ProjectID("golf")+`"}}`)
	unreachableBefore := testkit.ReadFile(t, overlay)
	code, _, errOut = host.runProject(repo, "rename", "--sync", "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeUnreachable)
	testassert.Eq(t, testkit.ReadFile(t, overlay), unreachableBefore)

	oldProto := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 18, MinProtocol: 18, ServerVersion: "2.0.0-old"})
		default:
			t.Errorf("protocol-incompatible server should not receive %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(oldProto.Close)
	testkit.WriteFile(t, overlay, `{"server":{"url":"`+oldProto.URL+`"},"project":{"name":"golf","id":"`+api.ProjectID("golf")+`"}}`)
	skewBefore := testkit.ReadFile(t, overlay)
	code, _, errOut = host.runProject(repo, "rename", "--sync", "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, api.CodeProtocolIncompatible)
	testassert.Eq(t, testkit.ReadFile(t, overlay), skewBefore)
}

func TestProjectRenameSyncConfirmationAndCancellation(t *testing.T) {
	h := newSyncTestHarness(t)
	hostA := newSyncTestHost(t)
	hostB := newSyncTestHost(t)

	repoA := hostA.initCheckout(h.url, "golf", "https://example.invalid/app.git")
	repoB := hostB.initCheckout(h.url, "golf", "https://example.invalid/app.git")
	origID := hostA.loadConfig(repoA).Project.ID

	code, _, errOut := hostA.runProject(repoA, "rename", "tennis", "--yes", "--json")
	testassert.Eq(t, code, 0, errOut)

	overlayB := filepath.Join(repoB, config.OverlayFilename)
	beforeOverlay := testkit.ReadFile(t, overlayB)
	beforeHost := testkit.ReadFile(t, filepath.Join(hostB.home, remote.HostRecordName))

	code, _, errOut = hostB.runProject(repoB, "rename", "--sync")
	testassert.Eq(t, code, 2, errOut)
	testassert.Contains(t, errOut, "--yes")
	testassert.Eq(t, testkit.ReadFile(t, overlayB), beforeOverlay)

	t.Run("terminal decline", func(t *testing.T) {
		remote.SetPromptAndContextForTest(t, true, strings.NewReader("n\n"), nil)
		code, _, errOut := hostB.runProject(repoB, "rename", "--sync")
		testassert.Eq(t, code, 1, errOut)
		for _, want := range []string{"golf", "tennis", origID, overlayB} {
			testassert.Contains(t, errOut, want)
		}
		testassert.Eq(t, testkit.ReadFile(t, overlayB), beforeOverlay)
		testassert.Eq(t, testkit.ReadFile(t, filepath.Join(hostB.home, remote.HostRecordName)), beforeHost)
	})

	t.Run("context cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		remote.SetPromptAndContextForTest(t, true, strings.NewReader("y\n"), func() (context.Context, context.CancelFunc) {
			return ctx, func() {}
		})
		code, _, errOut := hostB.runProject(repoB, "rename", "--sync")
		testassert.Eq(t, code, 1, errOut)
		testassert.Eq(t, testkit.ReadFile(t, overlayB), beforeOverlay)
		testassert.Eq(t, testkit.ReadFile(t, filepath.Join(hostB.home, remote.HostRecordName)), beforeHost)
	})

	t.Run("terminal accept", func(t *testing.T) {
		remote.SetPromptAndContextForTest(t, true, strings.NewReader("y\n"), nil)
		code, out, errOut := hostB.runProject(repoB, "rename", "--sync")
		testassert.Eq(t, code, 0, "%s %s", out, errOut)
		for _, want := range []string{"golf", "tennis", origID, overlayB} {
			testassert.Contains(t, errOut, want)
		}
		testassert.Contains(t, out, "Synced local project name golf -> tennis")
		testassert.Eq(t, hostB.loadConfig(repoB).Project, config.Project{Name: "tennis", ID: origID})
	})
}

func TestProjectRenameSyncConcurrentModification(t *testing.T) {
	t.Run("server renamed before write", func(t *testing.T) {
		h := newSyncTestHarness(t)
		hostA := newSyncTestHost(t)
		hostB := newSyncTestHost(t)

		repoA := hostA.initCheckout(h.url, "golf", "https://example.invalid/app.git")
		repoB := hostB.initCheckout(h.url, "golf", "https://example.invalid/app.git")
		origID := hostA.loadConfig(repoA).Project.ID

		code, _, errOut := hostA.runProject(repoA, "rename", "tennis", "--yes", "--json")
		testassert.Eq(t, code, 0, errOut)

		overlayB := filepath.Join(repoB, config.OverlayFilename)
		beforeOverlay := testkit.ReadFile(t, overlayB)
		beforeHost := testkit.ReadFile(t, filepath.Join(hostB.home, remote.HostRecordName))

		admin, err := client.New(h.url, "c-concurrent-server")
		testassert.NoErr(t, err)
		h.resetRequests()
		h.setBeforeProjectGet(func(call int, _ *http.Request) {
			if call == 2 {
				_, _ = admin.Project(origID).Rename(t.Context(), client.NewKey(), api.ProjectRename{
					ExpectedName: "tennis",
					NewName:      "squash",
				})
			}
		})

		code, _, errOut = hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, remote.CodeProjectChangeDrifted)
		testassert.Contains(t, errOut, "squash")
		testassert.Contains(t, errOut, "kander project rename --sync")
		testassert.Eq(t, testkit.ReadFile(t, overlayB), beforeOverlay)
		testassert.Eq(t, testkit.ReadFile(t, filepath.Join(hostB.home, remote.HostRecordName)), beforeHost)
	})

	t.Run("local overlay modified before write", func(t *testing.T) {
		h := newSyncTestHarness(t)
		hostA := newSyncTestHost(t)
		hostB := newSyncTestHost(t)

		repoA := hostA.initCheckout(h.url, "golf", "https://example.invalid/app.git")
		repoB := hostB.initCheckout(h.url, "golf", "https://example.invalid/app.git")
		origID := hostA.loadConfig(repoA).Project.ID

		code, _, errOut := hostA.runProject(repoA, "rename", "tennis", "--yes", "--json")
		testassert.Eq(t, code, 0, errOut)

		overlayB := filepath.Join(repoB, config.OverlayFilename)
		concurrentEdit := `{"server":{"url":"` + h.url + `"},"project":{"name":"golf","id":"` + origID + `"},"language":"ko"}`
		h.resetRequests()
		h.setBeforeProjectGet(func(call int, _ *http.Request) {
			if call == 2 {
				testkit.WriteFile(t, overlayB, concurrentEdit)
			}
		})

		code, _, errOut = hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, remote.CodeProjectChangeDrifted)
		testassert.Contains(t, errOut, "kander project rename --sync")
		testassert.Eq(t, testkit.ReadFile(t, overlayB), concurrentEdit)
	})

	t.Run("host record modified before write", func(t *testing.T) {
		h := newSyncTestHarness(t)
		hostA := newSyncTestHost(t)
		hostB := newSyncTestHost(t)

		repoA := hostA.initCheckout(h.url, "golf", "https://example.invalid/app.git")
		repoB := hostB.initCheckout(h.url, "golf", "https://example.invalid/app.git")
		origID := hostA.loadConfig(repoA).Project.ID

		code, _, errOut := hostA.runProject(repoA, "rename", "tennis", "--yes", "--json")
		testassert.Eq(t, code, 0, errOut)

		overlayB := filepath.Join(repoB, config.OverlayFilename)
		beforeOverlay := testkit.ReadFile(t, overlayB)
		h.resetRequests()
		h.setBeforeProjectGet(func(call int, _ *http.Request) {
			if call == 2 {
				_, _ = remote.UpdateProjectName(hostB.home, h.url, origID, "tennis")
			}
		})

		code, _, errOut = hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, remote.CodeProjectChangeDrifted)
		testassert.Eq(t, testkit.ReadFile(t, overlayB), beforeOverlay)
	})
}

func TestProjectRenameSyncPartialFailureAndInterruptionRecovery(t *testing.T) {
	h := newSyncTestHarness(t)
	hostA := newSyncTestHost(t)
	hostB := newSyncTestHost(t)

	repoA := hostA.initCheckout(h.url, "golf", "https://example.invalid/app.git")
	repoB := hostB.initCheckout(h.url, "golf", "https://example.invalid/app.git")
	origID := hostA.loadConfig(repoA).Project.ID

	code, _, errOut := hostA.runProject(repoA, "rename", "tennis", "--yes", "--json")
	testassert.Eq(t, code, 0, errOut)

	overlayB := filepath.Join(repoB, config.OverlayFilename)
	hostPath := filepath.Join(hostB.home, remote.HostRecordName)
	lockPath := hostPath + ".lock"
	testassert.NoErr(t, os.RemoveAll(lockPath))
	testassert.NoErr(t, os.Mkdir(lockPath, 0o700))

	code, _, errOut = hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeProjectLocalSyncFailed)
	testassert.Contains(t, errOut, overlayB)
	testassert.Contains(t, errOut, hostPath)
	testassert.Contains(t, errOut, "kander project rename --sync")
	testassert.Eq(t, hostB.loadConfig(repoB).Project, config.Project{Name: "tennis", ID: origID})
	reg, ok := hostB.record().Registration(h.url, origID)
	testassert.True(t, ok)
	testassert.Eq(t, reg.Project, "golf")

	testassert.NoErr(t, os.Remove(lockPath))
	code, out, errOut := hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
	testassert.Eq(t, code, 0, "%s %s", out, errOut)
	res := testkit.UnmarshalJSON[renameSyncJSONResult](t, []byte(out))
	testassert.False(t, res.Unchanged)
	testassert.True(t, res.LocalSynced)
	testassert.DeepEq(t, res.UpdatedFiles, []string{hostPath})
	reg, ok = hostB.record().Registration(h.url, origID)
	testassert.True(t, ok)
	testassert.Eq(t, reg.Project, "tennis")

	code, out, errOut = hostB.runProject(repoB, "rename", "--sync", "--json")
	testassert.Eq(t, code, 0, "%s %s", out, errOut)
	resAgain := testkit.UnmarshalJSON[renameSyncJSONResult](t, []byte(out))
	testassert.True(t, resAgain.Unchanged)
	testassert.False(t, resAgain.LocalSynced)

	testkit.WriteFile(t, overlayB, `{"server":{"url":"`+h.url+`"},"project":{"name":"golf","id":"`+origID+`"}}`)
	code, out, errOut = hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
	testassert.Eq(t, code, 0, "%s %s", out, errOut)
	resReverse := testkit.UnmarshalJSON[renameSyncJSONResult](t, []byte(out))
	testassert.False(t, resReverse.Unchanged)
	testassert.True(t, resReverse.LocalSynced)
	testassert.DeepEq(t, resReverse.UpdatedFiles, []string{overlayB})
	testassert.Eq(t, hostB.loadConfig(repoB).Project.Name, "tennis")
}

func TestCheckRegistrationRenamedGuidanceWithAndWithoutID(t *testing.T) {
	h := newSyncTestHarness(t)
	host := newSyncTestHost(t)
	const origin = "https://example.invalid/app.git"
	repo := host.initCheckout(h.url, "golf", origin)
	origID := host.loadConfig(repo).Project.ID

	admin, err := client.New(h.url, "c-reg-check")
	testassert.NoErr(t, err)
	_, err = admin.Project(origID).Rename(t.Context(), client.NewKey(), api.ProjectRename{
		ExpectedName: "golf",
		NewName:      "tennis",
	})
	testassert.NoErr(t, err)

	reg := remote.ProjectRegistration{ServerURL: h.url, ProjectID: origID, Project: "golf", Root: repo}
	err = remote.CheckRegistration(t.Context(), admin, reg, host.home)
	testassert.ErrContains(t, err, "kander project rename --sync")

	overlay := filepath.Join(repo, config.OverlayFilename)
	testkit.WriteFile(t, overlay, `{"server":{"url":"`+h.url+`"},"project":{"name":"golf"}}`)
	err = remote.CheckRegistration(t.Context(), admin, reg, host.home)
	testassert.ErrContains(t, err, "kander init --project tennis")
}

func TestProjectRenameSyncOldNameAndUpdatedFilesMatrix(t *testing.T) {
	h := newSyncTestHarness(t)
	hostA := newSyncTestHost(t)
	hostB := newSyncTestHost(t)

	const origin = "https://example.invalid/matrix-app.git"
	repoA := hostA.initCheckout(h.url, "golf", origin)
	repoB := hostB.initCheckout(h.url, "golf", origin)
	origID := hostA.loadConfig(repoA).Project.ID

	code, _, errOut := hostA.runProject(repoA, "rename", "tennis", "--yes", "--json")
	testassert.Eq(t, code, 0, errOut)

	overlayB := filepath.Join(repoB, config.OverlayFilename)
	hostPathB := filepath.Join(hostB.home, remote.HostRecordName)

	hasNotice := func(notices []command.Notice, code string) bool {
		return slices.ContainsFunc(notices, func(n command.Notice) bool { return n.Code == code })
	}

	t.Run("only host registration stale JSON and text", func(t *testing.T) {
		testkit.WriteFile(t, overlayB, `{"server":{"url":"`+h.url+`"},"project":{"name":"tennis","id":"`+origID+`"}}`)
		testassert.NoErr(t, remote.UpdateHostRecord(hostB.home, func(r *remote.HostRecord) error {
			r.Projects = []remote.ProjectRegistration{
				{ServerURL: h.url, ProjectID: origID, Project: "golf", Root: repoB, RegisteredAt: time.Now().UTC()},
			}
			return nil
		}))

		code, out, errOut := hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
		testassert.Eq(t, code, 0, "%s %s", out, errOut)
		res := testkit.UnmarshalJSON[renameSyncJSONResult](t, []byte(out))
		testassert.Eq(t, res.OldName, "golf")
		testassert.Eq(t, res.NewName, "tennis")
		testassert.False(t, res.Unchanged)
		testassert.True(t, res.LocalSynced)
		testassert.DeepEq(t, res.UpdatedFiles, []string{hostPathB})
		testassert.False(t, hasNotice(res.Notices, "project_rename_followup"), "notices=%+v", res.Notices)
		previewFound := slices.ContainsFunc(res.Notices, func(n command.Notice) bool {
			return n.Code == "project_rename" && strings.Contains(n.Message, "golf -> tennis")
		})
		testassert.True(t, previewFound, "expected preview old name golf -> tennis, notices=%+v", res.Notices)

		testassert.NoErr(t, remote.UpdateHostRecord(hostB.home, func(r *remote.HostRecord) error {
			r.Projects = []remote.ProjectRegistration{
				{ServerURL: h.url, ProjectID: origID, Project: "golf", Root: repoB, RegisteredAt: time.Now().UTC()},
			}
			return nil
		}))
		code, out, errOut = hostB.runProject(repoB, "rename", "--sync", "--yes")
		testassert.Eq(t, code, 0, "%s %s", out, errOut)
		testassert.Contains(t, errOut, "golf -> tennis")
		testassert.Contains(t, out, "Synced local project records for tennis")
		testassert.NotContains(t, out, "Renamed ")
		testassert.NotContains(t, errOut, "Other checkouts and hosts still use the old name")
	})

	t.Run("another registered checkout overlay stale", func(t *testing.T) {
		otherCheckout := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "other-checkout")), testkit.WithInitialCommit())
		otherOverlay := filepath.Join(otherCheckout, config.OverlayFilename)
		testkit.WriteFile(t, otherOverlay, `{"server":{"url":"`+h.url+`"},"project":{"name":"golf","id":"`+origID+`"}}`)
		testkit.WriteFile(t, overlayB, `{"server":{"url":"`+h.url+`"},"project":{"name":"tennis","id":"`+origID+`"}}`)
		testassert.NoErr(t, remote.UpdateHostRecord(hostB.home, func(r *remote.HostRecord) error {
			r.Projects = []remote.ProjectRegistration{
				{ServerURL: h.url, ProjectID: origID, Project: "tennis", Root: otherCheckout, RegisteredAt: time.Now().UTC()},
			}
			return nil
		}))

		code, out, errOut := hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
		testassert.Eq(t, code, 0, "%s %s", out, errOut)
		res := testkit.UnmarshalJSON[renameSyncJSONResult](t, []byte(out))
		testassert.Eq(t, res.OldName, "golf")
		testassert.Eq(t, res.NewName, "tennis")
		testassert.False(t, res.Unchanged)
		testassert.True(t, res.LocalSynced)
		testassert.DeepEq(t, res.UpdatedFiles, []string{otherOverlay})
		testassert.False(t, hasNotice(res.Notices, "project_rename_followup"), "notices=%+v", res.Notices)
		testassert.Eq(t, hostB.loadConfig(otherCheckout).Project.Name, "tennis")
	})

	t.Run("current checkout overlay stale and already aligned", func(t *testing.T) {
		testkit.WriteFile(t, overlayB, `{"server":{"url":"`+h.url+`"},"project":{"name":"golf","id":"`+origID+`"}}`)
		testassert.NoErr(t, remote.UpdateHostRecord(hostB.home, func(r *remote.HostRecord) error {
			r.Projects = []remote.ProjectRegistration{
				{ServerURL: h.url, ProjectID: origID, Project: "tennis", Root: repoB, RegisteredAt: time.Now().UTC()},
			}
			return nil
		}))

		code, out, errOut := hostB.runProject(repoB, "rename", "--sync", "--yes", "--json")
		testassert.Eq(t, code, 0, "%s %s", out, errOut)
		res := testkit.UnmarshalJSON[renameSyncJSONResult](t, []byte(out))
		testassert.Eq(t, res.OldName, "golf")
		testassert.Eq(t, res.NewName, "tennis")
		testassert.False(t, res.Unchanged)
		testassert.True(t, res.LocalSynced)
		testassert.DeepEq(t, res.UpdatedFiles, []string{overlayB})
		testassert.True(t, hasNotice(res.Notices, "project_rename_followup"), "notices=%+v", res.Notices)

		code, out, errOut = hostB.runProject(repoB, "rename", "--sync", "--json")
		testassert.Eq(t, code, 0, "%s %s", out, errOut)
		resAligned := testkit.UnmarshalJSON[renameSyncJSONResult](t, []byte(out))
		testassert.Eq(t, resAligned.OldName, "tennis")
		testassert.Eq(t, resAligned.NewName, "tennis")
		testassert.True(t, resAligned.Unchanged)
		testassert.False(t, resAligned.LocalSynced)
		testassert.Len(t, resAligned.UpdatedFiles, 0)
		testassert.NotContains(t, out, `"updated_files"`)
	})
}

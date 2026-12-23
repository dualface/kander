package remote_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type projectIDFixture struct {
	t      *testing.T
	url    string
	home   string
	client *client.Client

	mu          sync.Mutex
	denied      []string
	renamed     func()
	interrupted bool
}

func (f *projectIDFixture) setDenied(patterns ...string) {
	f.mu.Lock()
	f.denied = slices.Clone(patterns)
	f.mu.Unlock()
}

func (f *projectIDFixture) isDenied(pattern string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.denied, pattern)
}

func (f *projectIDFixture) setRenamed(fn func()) {
	f.mu.Lock()
	f.renamed = fn
	f.mu.Unlock()
}

func (f *projectIDFixture) onRenamed() func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.renamed
}

func (f *projectIDFixture) setInterrupted(v bool) {
	f.mu.Lock()
	f.interrupted = v
	f.mu.Unlock()
}

func (f *projectIDFixture) isInterrupted() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.interrupted
}

func newProjectIDFixture(t *testing.T) *projectIDFixture {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	f := &projectIDFixture{t: t}
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Hooks: server.Hooks{Authorize: func(_ context.Context, r server.Request) error {
		if f.isDenied(r.Pattern) {
			return errors.New("denied")
		}
		return nil
	}}})
	testassert.NoErr(t, err)
	handler := srv.Handler()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if renamed := f.onRenamed(); renamed != nil && strings.HasSuffix(r.URL.Path, "/rename") {
			renamed()
		}
		if f.isInterrupted() && strings.HasSuffix(r.URL.Path, "/rename") {
			handler.ServeHTTP(httptest.NewRecorder(), r)
			f.setDenied("POST /api/v1/projects/{project}/rename")
			panic(http.ErrAbortHandler)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { hs.Close(); srv.Close() })
	root := t.TempDir()
	home := filepath.Join(root, "client")
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(root, "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete, cfg.Language = true, "en"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	cl, err := client.New(hs.URL, "c-rename-client")
	testassert.NoErr(t, err)
	f.url, f.home, f.client = hs.URL, home, cl
	return f
}

func (f *projectIDFixture) init(args ...string) (int, string) {
	f.t.Helper()
	code, out, errOut := commandtest.Capture(func() int { return commandtest.Run(remote.NewInitCommand(), args...) })
	return code, out + errOut
}

func (f *projectIDFixture) bind(name string) string {
	f.t.Helper()
	repo := testkit.InitGitRepo(f.t, testkit.WithDir(filepath.Join(f.t.TempDir(), "app")), testkit.WithInitialCommit())
	testkit.RunGit(f.t, repo, "remote", "add", "origin", "https://example.invalid/app.git")
	f.t.Chdir(repo)
	code, out := f.init("--server", f.url, "--project", name)
	testassert.Eq(f.t, code, 0, "init: %s", out)
	return repo
}

func (f *projectIDFixture) config(repo string) *config.Config {
	f.t.Helper()
	cfg, err := config.LoadFor(repo)
	testassert.NoErr(f.t, err)
	return cfg
}

func (f *projectIDFixture) rename(id, from, to string) {
	f.t.Helper()
	testassert.NoErr(f.t, testassert.ErrOf(f.client.Project(id).Rename(f.t.Context(), client.NewKey(), api.ProjectRename{ExpectedName: from, NewName: to})))
}

func (f *projectIDFixture) names() []string {
	f.t.Helper()
	list, err := f.client.Projects(f.t.Context())
	testassert.NoErr(f.t, err)
	var names []string
	for _, p := range list.Projects {
		names = append(names, p.Name)
	}
	return names
}

func TestRenamedProjectIsRefusedInsteadOfRecreated(t *testing.T) {
	f := newProjectIDFixture(t)
	repo := f.bind("golf")
	cfg := f.config(repo)
	id := api.ProjectID("golf")
	testassert.Eq(t, cfg.Project.ID, id)
	f.rename(id, "golf", "tennis")

	opens := map[string]func() error{
		"open":      func() error { return testassert.ErrOf(remote.Open(t.Context(), f.config(repo), repo)) },
		"read only": func() error { return testassert.ErrOf(remote.OpenReadOnly(t.Context(), f.config(repo), repo)) },
		"lookup": func() error {
			_, _, err := remote.LookupHost(t.Context(), f.config(repo))
			return err
		},
	}
	for name, open := range opens {
		err := open()
		testassert.True(t, api.IsCode(err, api.CodeProjectMismatch), "%s: %v", name, err)
		testassert.Contains(t, err.Error(), "kander init --project tennis", name)
	}
	code, gcOut, gcErr := commandtest.Capture(func() int { return commandtest.Run(remote.NewGCCommand(nil), "--dry-run") })
	testassert.Eq(t, code, 1, gcOut)
	testassert.Contains(t, gcErr, "kander init --project tennis")
	code, out := f.init()
	testassert.Eq(t, code, 1, out)
	testassert.Contains(t, out, "kander init --project tennis")
	testassert.DeepEq(t, f.names(), []string{"tennis"}, "a project was registered under the old name")

	code, out = f.init("--project", "tennis")
	testassert.Eq(t, code, 0, out)
	cfg = f.config(repo)
	testassert.Eq(t, cfg.Project, config.Project{Name: "tennis", ID: id})
	record, err := remote.ReadHostRecord(f.home)
	testassert.NoErr(t, err)
	testassert.Len(t, record.Projects, 1)
	testassert.Eq(t, record.Projects[0].Project, "tennis")
	testassert.Eq(t, record.Projects[0].ProjectID, id)
	testassert.Eq(t, record.Projects[0].Root, remote.ProjectDir(repo))
	testassert.NoErr(t, testassert.ErrOf(remote.Open(t.Context(), cfg, repo)))
}

func TestReusedNameKeepsPolicyCachesApart(t *testing.T) {
	f := newProjectIDFixture(t)
	f.bind("golf")
	oldID := api.ProjectID("golf")
	f.rename(oldID, "golf", "tennis")
	oldCache := config.PolicyCachePath(f.home, f.url, oldID)
	testassert.NoErr(t, os.RemoveAll(oldCache))

	repo := f.bind("golf")
	cfg := f.config(repo)
	testassert.True(t, api.ValidProjectID(cfg.Project.ID) && cfg.Project.ID != oldID, "reused name got ID %s", cfg.Project.ID)
	legacy := *cfg
	legacy.Project.ID = ""
	session, err := remote.Open(t.Context(), &legacy, repo)
	testassert.NoErr(t, err)
	testassert.Eq(t, session.Info.ID, cfg.Project.ID)
	testassert.NotEq(t, config.ReadPolicyCache(f.home, f.url, cfg.Project.ID).Status, config.PolicyCacheMissing)
	_, statErr := os.Stat(oldCache)
	testassert.True(t, os.IsNotExist(statErr), "the policy cache of the renamed project was written: %v", statErr)

	record, err := remote.ReadHostRecord(f.home)
	testassert.NoErr(t, err)
	testassert.Len(t, record.Projects, 2)
}

func TestInitBackfillsAndReplacesTheProjectID(t *testing.T) {
	f := newProjectIDFixture(t)
	repo := f.bind("golf")
	overlay := filepath.Join(repo, config.OverlayFilename)
	testkit.WriteFile(t, overlay, `{"server":{"url":"`+f.url+`"},"project":{"name":"golf","later":1}}`)
	code, out := f.init()
	testassert.Eq(t, code, 0, out)
	testassert.Eq(t, f.config(repo).Project.ID, api.ProjectID("golf"))
	testassert.Contains(t, testkit.ReadFile(t, overlay), `"later"`, "an unknown key was dropped")
	before := testkit.ReadFile(t, overlay)
	code, out = f.init()
	testassert.Eq(t, code, 0, out)
	testassert.Eq(t, testkit.ReadFile(t, overlay), before)

	code, out = f.init("--project", "chess")
	testassert.Eq(t, code, 0, out)
	testassert.Eq(t, f.config(repo).Project, config.Project{Name: "chess", ID: api.ProjectID("chess")})

	other := newProjectIDFixtureServer(t)
	code, out = f.init("--server", other)
	testassert.Eq(t, code, 0, out)
	testassert.Eq(t, config.ServerURL(f.config(repo)), other)
}

func newProjectIDFixtureServer(t *testing.T) string {
	t.Helper()
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { hs.Close(); srv.Close() })
	return hs.URL
}

func TestMissingProjectIDIsOnlyReplacedByInit(t *testing.T) {
	f := newProjectIDFixture(t)
	repo := f.bind("golf")
	overlay := filepath.Join(repo, config.OverlayFilename)
	testkit.WriteFile(t, overlay, `{"server":{"url":"`+f.url+`"},"project":{"name":"chess","id":"p-00000000000000ff"}}`)
	_, err := remote.Open(t.Context(), f.config(repo), repo)
	testassert.True(t, api.IsCode(err, api.CodeNotFound), "%v", err)
	testassert.Contains(t, err.Error(), "p-00000000000000ff")
	testassert.DeepEq(t, f.names(), []string{"golf"})
	code, out := f.init()
	testassert.Eq(t, code, 0, out)
	testassert.Eq(t, f.config(repo).Project.ID, api.ProjectID("chess"))
}

func TestOpenOnlyNeedsTheRegistrationRoute(t *testing.T) {
	f := newProjectIDFixture(t)
	repo := f.bind("golf")
	id := f.config(repo).Project.ID
	f.setDenied("GET /api/v1/projects", "GET /api/v1/projects/{project}")
	for _, configured := range []string{id, ""} {
		cfg := f.config(repo)
		cfg.Project.ID = configured
		session, err := remote.OpenWith(t.Context(), cfg, repo, remote.OpenOptions{SkipWorkerStart: true})
		testassert.NoErr(t, err, "id %q", configured)
		testassert.Eq(t, session.Info.ID, id)
	}
	f.rename(id, "golf", "tennis")
	_, err := remote.OpenWith(t.Context(), f.config(repo), repo, remote.OpenOptions{SkipWorkerStart: true})
	testassert.True(t, api.IsCode(err, api.CodeProjectMismatch), "err=%v", err)
	f.setDenied()
	testassert.Eq(t, len(f.names()), 1)
}

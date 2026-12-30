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
	"slices"
	"strings"
	"sync"
	"testing"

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

type originSyncJSON struct {
	Directory string `json:"directory"`
	OldOrigin string `json:"old_origin"`
	Origin    string `json:"origin"`
	Updated   bool   `json:"updated"`
	Unchanged bool   `json:"unchanged"`
}

type rebindOriginFixture struct {
	t      *testing.T
	url    string
	home   string
	client *client.Client

	mu            sync.Mutex
	requests      []string
	denied        []string
	onBinding     func()
	dropBinding   bool
	bindingError  *api.Error
	postBindGet   func(w http.ResponseWriter, r *http.Request) bool
	bindingCalled bool
}

func newRebindOriginFixture(t *testing.T) *rebindOriginFixture {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	for _, key := range []string{remote.EnvExecutionID, remote.EnvCoordinatorExecutionID} {
		previous, found := os.LookupEnv(key)
		_ = os.Unsetenv(key)
		t.Cleanup(func() {
			if found {
				_ = os.Setenv(key, previous)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
	t.Cleanup(remote.SetRebindTestPrompt(func() bool { return false }, nil))

	f := &rebindOriginFixture{t: t}
	srv, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Hooks: server.Hooks{
			Authorize: func(_ context.Context, r server.Request) error {
				if f.isDenied(r.Pattern) {
					return errors.New("denied by test")
				}
				return nil
			},
		},
	})
	testassert.NoErr(t, err)
	handler := srv.Handler()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.record(r.Method + " " + r.URL.Path)
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/projects/p-") {
			if hook := f.getPostBindGet(); hook != nil && hook(w, r) {
				return
			}
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/binding") {
			if apiErr := f.getBindingError(); apiErr != nil {
				w.Header().Set("Content-Type", "application/json")
				status := apiErr.Status
				if status == 0 {
					status = http.StatusConflict
				}
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(apiErr)
				return
			}
			if f.shouldDropBinding() {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, r)
				panic(http.ErrAbortHandler)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			if rec.Code >= 200 && rec.Code < 300 {
				f.markBindingCalled(true)
			}
			if hook := f.getOnBinding(); hook != nil {
				hook()
			}
			for k, vals := range rec.Header() {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { hs.Close(); _ = srv.Close() })

	root := t.TempDir()
	home := filepath.Join(root, "client")
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(root, "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete, cfg.Language, cfg.Git.BranchMode = true, "en", config.GitBranchModeMainOnly
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	cl, err := client.New(hs.URL, "c-001122334455-fixture")
	testassert.NoErr(t, err)
	f.url, f.home, f.client = hs.URL, home, cl
	return f
}

func (f *rebindOriginFixture) record(entry string) {
	f.mu.Lock()
	f.requests = append(f.requests, entry)
	f.mu.Unlock()
}

func (f *rebindOriginFixture) resetRequests() {
	f.mu.Lock()
	f.requests = nil
	f.mu.Unlock()
}

func (f *rebindOriginFixture) snapshotRequests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *rebindOriginFixture) setDenied(patterns ...string) {
	f.mu.Lock()
	f.denied = slices.Clone(patterns)
	f.mu.Unlock()
}

func (f *rebindOriginFixture) isDenied(pattern string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.denied, pattern)
}

func (f *rebindOriginFixture) setOnBinding(fn func()) {
	f.mu.Lock()
	f.onBinding = fn
	f.mu.Unlock()
}

func (f *rebindOriginFixture) getOnBinding() func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.onBinding
}

func (f *rebindOriginFixture) setDropBinding(v bool) {
	f.mu.Lock()
	f.dropBinding = v
	f.mu.Unlock()
}

func (f *rebindOriginFixture) shouldDropBinding() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dropBinding
}

func (f *rebindOriginFixture) setBindingError(e *api.Error) {
	f.mu.Lock()
	f.bindingError = e
	f.mu.Unlock()
}

func (f *rebindOriginFixture) getBindingError() *api.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bindingError
}

func (f *rebindOriginFixture) setPostBindGet(fn func(w http.ResponseWriter, r *http.Request) bool) {
	f.mu.Lock()
	f.postBindGet = fn
	f.bindingCalled = false
	f.mu.Unlock()
}

func (f *rebindOriginFixture) markBindingCalled(v bool) {
	f.mu.Lock()
	f.bindingCalled = v
	f.mu.Unlock()
}

func (f *rebindOriginFixture) getPostBindGet() func(w http.ResponseWriter, r *http.Request) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.bindingCalled {
		return nil
	}
	return f.postBindGet
}

func (f *rebindOriginFixture) newBare(name string) string {
	f.t.Helper()
	dir := filepath.Join(f.t.TempDir(), name+".git")
	testkit.InitGitRepo(f.t, testkit.WithDir(dir), testkit.WithBare())
	return dir
}

func (f *rebindOriginFixture) newCheckout(origin, projectName string) string {
	f.t.Helper()
	repo := filepath.Join(f.t.TempDir(), "checkout-"+projectName)
	testkit.InitGitRepo(f.t, testkit.WithDir(repo), testkit.WithBranch("main"), testkit.WithInitialCommit("initial"))
	testkit.RunGit(f.t, repo, "remote", "add", "origin", origin)
	testkit.RunGit(f.t, repo, "push", "-u", "origin", "main")
	testkit.RunGit(f.t, repo, "remote", "add", "upstream", "https://upstream.invalid/keep.git")
	return repo
}

func (f *rebindOriginFixture) newUnpushedCheckout(origin, projectName string) string {
	f.t.Helper()
	repo := filepath.Join(f.t.TempDir(), "checkout-"+projectName)
	testkit.InitGitRepo(f.t, testkit.WithDir(repo), testkit.WithBranch("main"), testkit.WithInitialCommit("initial"))
	testkit.RunGit(f.t, repo, "remote", "add", "origin", origin)
	return repo
}

func (f *rebindOriginFixture) bindCheckout(repo, projectName string) api.Project {
	f.t.Helper()
	code, out, errOut := commandtest.Capture(func() int {
		return commandtest.Run(remote.NewInitCommand(), "--server", f.url, "--project", projectName, repo)
	})
	testassert.Eq(f.t, code, 0, "init %s: %s %s", repo, out, errOut)
	cfg, err := config.LoadFor(repo)
	testassert.NoErr(f.t, err)
	info, err := f.client.Project(cfg.Project.ID).Info(f.t.Context())
	testassert.NoErr(f.t, err)
	return info
}

func runRebindCmd(args ...string) (int, string, string) {
	return commandtest.Capture(func() int {
		return commandtest.Run(remote.NewProjectCommand(nil), append([]string{"rebind"}, args...)...)
	})
}

func gitOriginURLs(t *testing.T, dir string) (fetch, push string, allLocal []string) {
	t.Helper()
	fetch = strings.TrimSpace(testkit.RunGit(t, dir, "remote", "get-url", "--all", "origin"))
	push = strings.TrimSpace(testkit.RunGit(t, dir, "remote", "get-url", "--push", "--all", "origin"))
	raw := strings.TrimSpace(testkit.RunGit(t, dir, "config", "--local", "--get-all", "remote.origin.url"))
	if raw != "" {
		allLocal = strings.Split(raw, "\n")
	}
	return fetch, push, allLocal
}

type hookReader struct {
	text string
	hook func()
	done bool
}

func (r *hookReader) Read(p []byte) (int, error) {
	if r.hook != nil && !r.done {
		r.done = true
		r.hook()
	}
	if len(r.text) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.text)
	r.text = r.text[n:]
	return n, nil
}

func TestRebindUpdateOriginTwoCheckoutsAndOtherHostSync(t *testing.T) {
	f := newRebindOriginFixture(t)
	bareOld := f.newBare("old")
	bareNew := f.newBare("new")

	checkoutA := f.newCheckout(bareOld, "golf")
	testkit.RunGit(t, checkoutA, "push", bareNew, "main")
	testkit.WriteFile(t, filepath.Join(checkoutA, "ahead.txt"), "old remote ahead\n")
	testkit.RunGit(t, checkoutA, "add", "ahead.txt")
	testkit.RunGit(t, checkoutA, "commit", "-m", "ahead on old origin")
	testkit.RunGit(t, checkoutA, "push", "origin", "main")
	aheadTip := strings.TrimSpace(testkit.RunGit(t, checkoutA, "rev-parse", "HEAD"))

	checkoutB := filepath.Join(t.TempDir(), "host-b-checkout")
	testkit.RunGit(t, t.TempDir(), "clone", "-q", bareOld, checkoutB)
	testkit.RunGit(t, checkoutB, "remote", "add", "upstream", "https://upstream.invalid/host-b.git")

	info := f.bindCheckout(checkoutA, "golf")
	f.bindCheckout(checkoutB, "golf")

	t.Chdir(checkoutA)
	f.resetRequests()
	code, out, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", "--json")
	testassert.Eq(t, code, 0, "combined rebind: %s %s", out, errOut)

	env := testkit.UnmarshalJSON[struct {
		ProjectID     string           `json:"project_id"`
		OldRemote     string           `json:"old_remote"`
		Remote        string           `json:"remote"`
		Unchanged     bool             `json:"unchanged"`
		ServerChanged *bool            `json:"server_changed"`
		OriginChanged *bool            `json:"origin_changed"`
		OriginSync    *originSyncJSON  `json:"origin_sync"`
		Notices       []command.Notice `json:"notices"`
	}](t, []byte(out))
	testassert.Eq(t, env.ProjectID, info.ID)
	testassert.Eq(t, env.OldRemote, bareOld)
	testassert.Eq(t, env.Remote, bareNew)
	testassert.False(t, env.Unchanged)
	testassert.True(t, env.ServerChanged != nil && *env.ServerChanged)
	testassert.True(t, env.OriginChanged != nil && *env.OriginChanged)
	testassert.True(t, env.OriginSync != nil && env.OriginSync.Updated && !env.OriginSync.Unchanged)
	testassert.Eq(t, env.OriginSync.OldOrigin, bareOld)
	testassert.Eq(t, env.OriginSync.Origin, bareNew)

	var noticeCodes []string
	for _, n := range env.Notices {
		noticeCodes = append(noticeCodes, n.Code)
	}
	testassert.True(t, slices.Contains(noticeCodes, "binding_sync_missing"), "notices=%v", noticeCodes)
	testassert.True(t, slices.Contains(noticeCodes, "binding_origin_followup"), "notices=%v", noticeCodes)

	fetchA, pushA, allA := gitOriginURLs(t, checkoutA)
	testassert.Eq(t, fetchA, bareNew)
	testassert.Eq(t, pushA, bareNew)
	testassert.DeepEq(t, allA, []string{bareNew})
	testassert.Eq(t, strings.TrimSpace(testkit.RunGit(t, checkoutA, "remote", "get-url", "upstream")), "https://upstream.invalid/keep.git")
	testassert.Eq(t, strings.TrimSpace(testkit.RunGit(t, checkoutA, "config", "--local", "branch.main.remote")), "origin")
	testassert.NotEq(t, strings.TrimSpace(testkit.RunGit(t, bareNew, "rev-parse", "refs/heads/main")), aheadTip, "rebind must not push commits")

	f.resetRequests()
	code, out, errOut = runRebindCmd("--remote", bareNew, "--update-origin", "--json")
	testassert.Eq(t, code, 0, "idempotent repeat: %s %s", out, errOut)
	testassert.Contains(t, out, `"unchanged":true`)
	testassert.Contains(t, out, `"server_changed":false`)
	testassert.Contains(t, out, `"origin_changed":false`)
	for _, req := range f.snapshotRequests() {
		testassert.False(t, strings.HasPrefix(req, "POST "), "idempotent repeat sent write: %s", req)
	}

	hostBHome := filepath.Join(t.TempDir(), "host-b-client")
	t.Setenv(remote.EnvClientHome, hostBHome)
	t.Chdir(checkoutB)
	f.resetRequests()
	f.setDenied("POST /api/v1/projects/{project}/binding", "POST /api/v1/projects")
	code, out, errOut = runRebindCmd("--update-origin", "--yes", "--json")
	testassert.Eq(t, code, 0, "other host sync: %s %s", out, errOut)
	testassert.Contains(t, out, `"unchanged":false`)
	testassert.Contains(t, out, `"server_changed":false`)
	testassert.Contains(t, out, `"origin_changed":true`)
	testassert.Contains(t, out, `"updated":true`)
	for _, req := range f.snapshotRequests() {
		testassert.False(t, strings.HasPrefix(req, "POST "), "pure local sync sent write: %s", req)
	}
	fetchB, pushB, allB := gitOriginURLs(t, checkoutB)
	testassert.Eq(t, fetchB, bareNew)
	testassert.Eq(t, pushB, bareNew)
	testassert.DeepEq(t, allB, []string{bareNew})
	testassert.Eq(t, strings.TrimSpace(testkit.RunGit(t, checkoutB, "remote", "get-url", "upstream")), "https://upstream.invalid/host-b.git")

	gotServer, err := f.client.Project(info.ID).Info(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, gotServer.Remote, bareNew, "pure local sync must not write old origin back to server")

	_, statErr := os.Stat(hostBHome)
	testassert.True(t, os.IsNotExist(statErr), "pure local sync without explicit path created client home")

	code, out, errOut = runRebindCmd("--update-origin")
	testassert.Eq(t, code, 0, "text unchanged: %s %s", out, errOut)
	testassert.Contains(t, out, "already aligned")
	f.setDenied()

	bareThird := f.newBare("third")
	testkit.RunGit(t, checkoutA, "remote", "set-url", "origin", bareThird)
	t.Chdir(checkoutA)
	code, out, errOut = runRebindCmd("--remote", bareThird, "--update-origin", "--yes", "--json")
	testassert.Eq(t, code, 0, "server-only change: %s %s", out, errOut)
	testassert.Contains(t, out, `"unchanged":false`)
	testassert.Contains(t, out, `"server_changed":true`)
	testassert.Contains(t, out, `"origin_changed":false`)
	testassert.Contains(t, out, `"updated":false`)
	testassert.Contains(t, out, `"unchanged":true`)
}

func TestRebindUpdateOriginCombinedFromLocalWorktreeAndExplicitPath(t *testing.T) {
	f := newRebindOriginFixture(t)
	bareOld := f.newBare("old")
	bareNew := f.newBare("new")
	repo := f.newCheckout(bareOld, "golf")

	code, out, errOut := commandtest.Capture(func() int {
		return commandtest.Run(remote.NewInitCommand(), "--server", f.url, "--project", "golf", "--local", repo)
	})
	testassert.Eq(t, code, 0, "local init: %s %s", out, errOut)

	t.Chdir(repo)
	code, _, errOut = runRebindCmd("--update-origin", "--yes")
	testassert.Eq(t, code, 1, "pure sync on local-bound project must fail")
	testassert.Contains(t, errOut, "local repository")
	fetch, _, _ := gitOriginURLs(t, repo)
	testassert.Eq(t, fetch, bareOld)

	wt := filepath.Join(t.TempDir(), "linked-wt")
	testkit.RunGit(t, repo, "worktree", "add", "-q", "-b", "feat", wt)
	t.Chdir(wt)
	restorePrompt := remote.SetRebindTestPrompt(func() bool { return true }, strings.NewReader("y\n"))
	code, out, errOut = runRebindCmd("--remote", bareNew, "--update-origin")
	restorePrompt()
	testassert.Eq(t, code, 0, "local-to-remote from worktree: %s %s", out, errOut)
	testassert.Contains(t, errOut, "all worktrees of this repository")
	testassert.Contains(t, errOut, "Server binding:")
	testassert.Contains(t, errOut, "Local Git origin:")
	testassert.Contains(t, out, "Local Git origin in")

	fetchMain, pushMain, _ := gitOriginURLs(t, repo)
	fetchWT, pushWT, _ := gitOriginURLs(t, wt)
	testassert.Eq(t, fetchMain, bareNew)
	testassert.Eq(t, pushMain, bareNew)
	testassert.Eq(t, fetchWT, bareNew)
	testassert.Eq(t, pushWT, bareNew)

	outside := t.TempDir()
	t.Chdir(outside)
	testassert.NoErr(t, remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		r.Projects = nil
		return nil
	}))
	code, _, errOut = runRebindCmd("--update-origin", "--json", repo)
	testassert.Eq(t, code, 2, "unchanged explicit path with new registration requires --yes: %s", errOut)
	testassert.Contains(t, errOut, command.CodeInteractive)

	code, out, errOut = runRebindCmd("--update-origin", "--yes", "--json", repo)
	testassert.Eq(t, code, 0, "explicit path registration: %s %s", out, errOut)
	testassert.Contains(t, out, `"registration"`)
	record, err := remote.ReadHostRecord(f.home)
	testassert.NoErr(t, err)
	reg, ok := record.Registration(f.url, api.ProjectID("golf"))
	testassert.True(t, ok && remote.SameFilePathTest(reg.Root, repo), "reg=%+v ok=%v", reg, ok)

	subdir := filepath.Join(repo, "nested", "dir")
	testassert.NoErr(t, os.MkdirAll(subdir, 0o700))
	t.Chdir(subdir)
	code, out, errOut = runRebindCmd("--update-origin", "--json")
	testassert.Eq(t, code, 0, "nested subdir: %s %s", out, errOut)
	testassert.Contains(t, out, `"unchanged":true`)
}

func TestRebindUpdateOriginFlagsCheckoutAndPreflightRefusals(t *testing.T) {
	f := newRebindOriginFixture(t)
	bareOld := f.newBare("old")
	bareNew := f.newBare("new")
	repo := f.newCheckout(bareOld, "golf")
	info := f.bindCheckout(repo, "golf")
	t.Chdir(repo)

	for _, args := range [][]string{
		{"--update-origin", "--local", "--yes"},
		{"--update-origin", "--project", "golf", "--yes"},
		{"--update-origin", "--server", f.url, "--yes"},
		{"--remote", "https://alice:secretpass@example.invalid/r.git", "--update-origin", "--yes"},
		{"--remote", "https://ghp_secrettoken@example.invalid/r.git", "--update-origin", "--yes"},
		{"--remote", "https://example.invalid/r.git?token=secretquery", "--update-origin", "--yes"},
		{"--remote", "https://example.invalid/r.git#secretfrag", "--update-origin", "--yes"},
		{"--remote", "-evil-flag", "--update-origin", "--yes"},
		{"--remote", "ext::sh -c secretcmd", "--update-origin", "--yes"},
		{"--remote", "https://example.invalid/r.git\x1b[31msecret", "--update-origin", "--yes"},
		{"--remote", "https://example.invalid/r\tsecret.git", "--update-origin", "--yes"},
		{"--remote", api.LocalRemote("c-1", strings.Repeat("a", 64)), "--update-origin", "--yes"},
	} {
		code, out, errOut := runRebindCmd(args...)
		testassert.Eq(t, code, 2, "%v: out=%s err=%s", args, out, errOut)
		combined := out + errOut
		for _, secret := range []string{"secretpass", "ghp_secrettoken", "secretquery", "secretfrag", "secretcmd", "\x1b"} {
			testassert.NotContains(t, combined, secret, "leaked secret for %v", args)
		}
	}

	nonGit := t.TempDir()
	testkit.WriteFile(t, filepath.Join(nonGit, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
	code, _, errOut := runRebindCmd("--update-origin", "--yes", nonGit)
	testassert.Eq(t, code, 1, "non-git: %s", errOut)

	code, _, errOut = runRebindCmd("--update-origin", "--yes", bareOld)
	testassert.Eq(t, code, 1, "bare repo: %s", errOut)

	legacyRepo := f.newUnpushedCheckout(bareOld, "legacy")
	testkit.WriteFile(t, filepath.Join(legacyRepo, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"golf"}}`)
	code, _, errOut = runRebindCmd("--update-origin", "--yes", "--json", legacyRepo)
	testassert.Eq(t, code, 1, "missing project.id: %s", errOut)
	testassert.Contains(t, errOut, remote.CodeProjectIDRequired)

	t.Run("missing origin", func(t *testing.T) {
		r := f.newUnpushedCheckout(bareOld, "no-origin")
		testkit.WriteFile(t, filepath.Join(r, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
		testkit.RunGit(t, r, "remote", "remove", "origin")
		code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", r)
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, "no local remote.origin.url")
	})

	t.Run("multiple origin urls", func(t *testing.T) {
		r := f.newUnpushedCheckout(bareOld, "multi")
		testkit.WriteFile(t, filepath.Join(r, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
		testkit.RunGit(t, r, "remote", "set-url", "--add", "origin", "https://second.invalid/repo.git")
		code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", r)
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, "multiple remote.origin.url")
	})

	t.Run("separate pushurl", func(t *testing.T) {
		r := f.newUnpushedCheckout(bareOld, "pushurl")
		testkit.WriteFile(t, filepath.Join(r, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
		testkit.RunGit(t, r, "remote", "set-url", "--push", "origin", "https://push.invalid/repo.git")
		code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", r)
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, "pushurl")
	})

	t.Run("included config file", func(t *testing.T) {
		r := f.newUnpushedCheckout(bareOld, "included")
		testkit.WriteFile(t, filepath.Join(r, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
		testkit.RunGit(t, r, "config", "--local", "--unset-all", "remote.origin.url")
		inc := filepath.Join(t.TempDir(), "extra.gitconfig")
		testkit.WriteFile(t, inc, "[remote \"origin\"]\n\turl = "+bareOld+"\n")
		testkit.RunGit(t, r, "config", "--local", "include.path", inc)
		code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", r)
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, "local Git config file")
	})

	t.Run("global scope origin", func(t *testing.T) {
		r := f.newUnpushedCheckout(bareOld, "global-origin")
		testkit.WriteFile(t, filepath.Join(r, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
		testkit.RunGit(t, r, "config", "--local", "--unset-all", "remote.origin.url")
		globalCfg := filepath.Join(t.TempDir(), "global-origin.gitconfig")
		testkit.WriteFile(t, globalCfg, "[remote \"origin\"]\n\turl = "+bareOld+"\n")
		t.Setenv("GIT_CONFIG_GLOBAL", globalCfg)
		code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", r)
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, "local Git config file")
	})

	t.Run("worktree scope origin", func(t *testing.T) {
		r := f.newUnpushedCheckout(bareOld, "wt-scope")
		testkit.WriteFile(t, filepath.Join(r, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
		testkit.RunGit(t, r, "config", "--local", "extensions.worktreeConfig", "true")
		testkit.RunGit(t, r, "config", "--local", "--unset-all", "remote.origin.url")
		testkit.RunGit(t, r, "config", "--worktree", "remote.origin.url", bareOld)
		code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", r)
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, "local Git config file")
	})

	t.Run("insteadOf and pushInsteadOf rewrites", func(t *testing.T) {
		r := f.newUnpushedCheckout(bareOld, "rewrite")
		testkit.WriteFile(t, filepath.Join(r, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
		target := "https://new-target.invalid/org/repo.git"
		testkit.RunGit(t, r, "config", "--local", "url.ssh://git@rewritten.invalid/.insteadOf", "https://new-target.invalid/")
		code, _, errOut := runRebindCmd("--remote", target, "--update-origin", "--yes", r)
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, "insteadOf")

		testkit.RunGit(t, r, "config", "--local", "--unset-all", "url.ssh://git@rewritten.invalid/.insteadOf")
		testkit.RunGit(t, r, "config", "--local", "url.ssh://git@push-only.invalid/.pushInsteadOf", "https://new-target.invalid/")
		code, _, errOut = runRebindCmd("--remote", target, "--update-origin", "--yes", r)
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, "pushInsteadOf")

		testkit.RunGit(t, r, "config", "--local", "--unset-all", "url.ssh://git@push-only.invalid/.pushInsteadOf")
		testkit.RunGit(t, r, "config", "--local", "url.ssh://git@unrelated.invalid/.insteadOf", "https://unrelated.invalid/")
		testassert.NoErr(t, remote.InspectOriginForUpdateTest(t.Context(), r, target), "unrelated insteadOf must not block")
	})

	t.Run("unsafe local origin and username redaction", func(t *testing.T) {
		r := f.newUnpushedCheckout(bareOld, "secret-origin")
		testkit.WriteFile(t, filepath.Join(r, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
		testkit.RunGit(t, r, "remote", "set-url", "origin", "https://bob:supersecretpass@example.invalid/old.git")
		code, out, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", "--json", r)
		testassert.Eq(t, code, 1, out+errOut)
		testassert.NotContains(t, out+errOut, "supersecretpass")

		testkit.RunGit(t, r, "remote", "set-url", "origin", "https://ghp_localusertoken@example.invalid/old.git")
		_, err := f.client.Project(info.ID).Rebind(t.Context(), client.NewKey(), api.ProjectBindingUpdate{ExpectedRemote: bareOld, Remote: "https://example.invalid/new.git"})
		testassert.NoErr(t, err)
		code, out, errOut = runRebindCmd("--update-origin", "--yes", "--json", r)
		testassert.Eq(t, code, 0, out+errOut)
		testassert.NotContains(t, out+errOut, "ghp_localusertoken")
		testassert.Contains(t, out, `"old_origin":"https://example.invalid/old.git"`)
		testassert.Contains(t, out, `"origin":"https://example.invalid/new.git"`)
		fetch, _, _ := gitOriginURLs(t, r)
		testassert.Eq(t, fetch, "https://example.invalid/new.git")

		testkit.RunGit(t, r, "remote", "set-url", "origin", "https://ghp_keepusertoken@example.invalid/new.git")
		code, out, errOut = runRebindCmd("--update-origin", "--json", r)
		testassert.Eq(t, code, 0, out+errOut)
		testassert.Contains(t, out, `"unchanged":true`)
		testassert.NotContains(t, out+errOut, "ghp_keepusertoken")
		fetch, _, _ = gitOriginURLs(t, r)
		testassert.Eq(t, fetch, "https://ghp_keepusertoken@example.invalid/new.git")
	})

	t.Run("silently renamed project refused", func(t *testing.T) {
		r := f.newUnpushedCheckout(bareOld, "renamed-check")
		testkit.WriteFile(t, filepath.Join(r, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"golf","id":"`+info.ID+`"}}`)
		_, err := f.client.Project(info.ID).Rename(t.Context(), client.NewKey(), api.ProjectRename{ExpectedName: "golf", NewName: "tennis"})
		testassert.NoErr(t, err)
		code, _, errOut := runRebindCmd("--update-origin", "--yes", "--json", r)
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, api.CodeProjectMismatch)
	})
}

func TestRebindUpdateOriginConfirmationAndInterruption(t *testing.T) {
	f := newRebindOriginFixture(t)
	bareOld := f.newBare("old")
	bareNew := f.newBare("new")
	repo := f.newCheckout(bareOld, "golf")
	info := f.bindCheckout(repo, "golf")
	t.Chdir(repo)

	freshHome := filepath.Join(t.TempDir(), "absent-home")
	t.Setenv(remote.EnvClientHome, freshHome)

	code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--json")
	testassert.Eq(t, code, 2, errOut)
	testassert.Contains(t, errOut, command.CodeInteractive)
	_, statErr := os.Stat(freshHome)
	testassert.True(t, os.IsNotExist(statErr))
	got, err := f.client.Project(info.ID).Info(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, got.Remote, bareOld)
	fetch, _, _ := gitOriginURLs(t, repo)
	testassert.Eq(t, fetch, bareOld)

	for _, answer := range []string{"n\n", "\n"} {
		restore := remote.SetRebindTestPrompt(func() bool { return true }, strings.NewReader(answer))
		code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin")
		restore()
		testassert.Eq(t, code, 1, "answer %q: %s", answer, errOut)
		testassert.Contains(t, errOut, "Selected Git directory:")
		testassert.Contains(t, errOut, "all worktrees of this repository")
		testassert.Contains(t, errOut, "Server binding:")
		testassert.Contains(t, errOut, "Local Git origin:")
		got, err := f.client.Project(info.ID).Info(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, got.Remote, bareOld)
		fetch, _, _ := gitOriginURLs(t, repo)
		testassert.Eq(t, fetch, bareOld)
	}

	cancelCtx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	confirmRead := false
	f.resetRequests()
	restoreCtx := remote.SetRebindTestContext(func() (context.Context, context.CancelFunc) { return cancelCtx, func() {} })
	restorePrompt := remote.SetRebindTestPrompt(func() bool { return true }, &hookReader{
		text: "y\n",
		hook: func() {
			confirmRead = true
			cancel()
		},
	})
	code, _, _ = runRebindCmd("--remote", bareNew, "--update-origin")
	restorePrompt()
	restoreCtx()
	testassert.True(t, confirmRead, "confirmation answer read must have occurred before cancellation")
	testassert.Eq(t, code, 1)
	for _, req := range f.snapshotRequests() {
		testassert.False(t, strings.HasPrefix(req, "POST "), "cancelled confirmation must not write to server: %s", req)
	}
	got, err = f.client.Project(info.ID).Info(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, got.Remote, bareOld)
	fetch, push, all := gitOriginURLs(t, repo)
	testassert.Eq(t, fetch, bareOld)
	testassert.Eq(t, push, bareOld)
	testassert.DeepEq(t, all, []string{bareOld})

	_, err = f.client.Project(info.ID).Rebind(t.Context(), client.NewKey(), api.ProjectBindingUpdate{ExpectedRemote: bareOld, Remote: bareNew})
	testassert.NoErr(t, err)
	f.setDenied("POST /api/v1/projects/{project}/binding")
	code, _, errOut = runRebindCmd("--remote", bareNew, "--update-origin", "--json")
	testassert.Eq(t, code, 2, "rerun with pending local change still needs --yes: %s", errOut)
	testassert.Contains(t, errOut, command.CodeInteractive)

	code, out, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", "--json")
	testassert.Eq(t, code, 0, "rerun completes local only: %s %s", out, errOut)
	testassert.Contains(t, out, `"server_changed":false`)
	testassert.Contains(t, out, `"origin_changed":true`)
	fetch, _, _ = gitOriginURLs(t, repo)
	testassert.Eq(t, fetch, bareNew)
}

func TestRebindUpdateOriginServerRefusalProtocolSkewAndLostResponse(t *testing.T) {
	t.Run("binding_busy and revision_conflict leave git untouched", func(t *testing.T) {
		f := newRebindOriginFixture(t)
		bareOld := f.newBare("old")
		bareNew := f.newBare("new")
		repo := f.newCheckout(bareOld, "golf")
		f.bindCheckout(repo, "golf")
		t.Chdir(repo)

		for _, apiCode := range []string{api.CodeBindingBusy, api.CodeRevisionConflict} {
			f.setBindingError(&api.Error{Status: http.StatusConflict, Code: apiCode, Message: "blocked"})
			code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", "--json")
			testassert.Eq(t, code, 1, "%s: %s", apiCode, errOut)
			testassert.Contains(t, errOut, apiCode)
			fetch, _, _ := gitOriginURLs(t, repo)
			testassert.Eq(t, fetch, bareOld)
		}
		f.setBindingError(nil)
	})

	t.Run("protocol skew leaves git untouched", func(t *testing.T) {
		f := newRebindOriginFixture(t)
		bareOld := f.newBare("old")
		bareNew := f.newBare("new")
		repo := f.newCheckout(bareOld, "golf")
		skew := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.MinProtocolVersion - 1, MinProtocol: 1, ServerVersion: "1.9.0"})
		}))
		t.Cleanup(skew.Close)
		testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+skew.URL+`"},"project":{"name":"golf","id":"`+api.ProjectID("golf")+`"}}`)
		t.Chdir(repo)

		code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", "--json")
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, api.CodeProtocolIncompatible)
		fetch, _, _ := gitOriginURLs(t, repo)
		testassert.Eq(t, fetch, bareOld)
	})

	t.Run("lost server response does not modify git and rerun converges", func(t *testing.T) {
		f := newRebindOriginFixture(t)
		bareOld := f.newBare("old")
		bareNew := f.newBare("new")
		repo := f.newCheckout(bareOld, "golf")
		info := f.bindCheckout(repo, "golf")
		t.Chdir(repo)

		f.setDropBinding(true)
		code, out, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", "--json")
		f.setDropBinding(false)
		testassert.Eq(t, code, 1, "lost response: %s %s", out, errOut)
		testassert.Contains(t, errOut, "local Git origin was not modified")
		fetch, _, _ := gitOriginURLs(t, repo)
		testassert.Eq(t, fetch, bareOld, "git must not change on uncertain server response")

		got, err := f.client.Project(info.ID).Info(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, got.Remote, bareNew)

		f.setDenied("POST /api/v1/projects/{project}/binding")
		code, out, errOut = runRebindCmd("--remote", bareNew, "--update-origin", "--yes", "--json")
		testassert.Eq(t, code, 0, "rerun after lost response: %s %s", out, errOut)
		testassert.Contains(t, out, `"server_changed":false`)
		testassert.Contains(t, out, `"origin_changed":true`)
		fetch, _, _ = gitOriginURLs(t, repo)
		testassert.Eq(t, fetch, bareNew)
	})
}

func TestRebindUpdateOriginConcurrencyDriftAndConfigLockPartialFailure(t *testing.T) {
	t.Run("pure local sync detects server, overlay, and origin drift", func(t *testing.T) {
		for _, kind := range []string{"server", "overlay", "origin"} {
			t.Run(kind, func(t *testing.T) {
				f := newRebindOriginFixture(t)
				bareOld := f.newBare("old")
				bareNew := f.newBare("new")
				bareOther := f.newBare("other")
				repo := f.newCheckout(bareOld, "golf")
				info := f.bindCheckout(repo, "golf")
				_, err := f.client.Project(info.ID).Rebind(t.Context(), client.NewKey(), api.ProjectBindingUpdate{ExpectedRemote: bareOld, Remote: bareNew})
				testassert.NoErr(t, err)
				t.Chdir(repo)

				restore := remote.SetRebindTestPrompt(
					func() bool { return true },
					&hookReader{
						text: "y\n",
						hook: func() {
							switch kind {
							case "server":
								_, _ = f.client.Project(info.ID).Rebind(t.Context(), client.NewKey(), api.ProjectBindingUpdate{ExpectedRemote: bareNew, Remote: bareOther})
							case "overlay":
								testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+f.url+`"},"project":{"name":"other","id":"`+api.ProjectID("other")+`"}}`)
							case "origin":
								testkit.RunGit(t, repo, "remote", "set-url", "origin", bareOther)
							}
						},
					},
				)
				code, _, errOut := runRebindCmd("--update-origin")
				restore()
				testassert.Eq(t, code, 1, "drift %s: %s", kind, errOut)
				testassert.Contains(t, errOut, "external changes were preserved")
				fetch, _, all := gitOriginURLs(t, repo)
				if kind == "origin" {
					testassert.Eq(t, fetch, bareOther)
					testassert.DeepEq(t, all, []string{bareOther})
				} else {
					testassert.Eq(t, fetch, bareOld)
					testassert.DeepEq(t, all, []string{bareOld})
				}
			})
		}
	})

	t.Run("combined mode preserves external origin edited after server commit", func(t *testing.T) {
		f := newRebindOriginFixture(t)
		bareOld := f.newBare("old")
		bareNew := f.newBare("new")
		bareOther := f.newBare("other")
		repo := f.newCheckout(bareOld, "golf")
		info := f.bindCheckout(repo, "golf")
		t.Chdir(repo)

		f.setOnBinding(func() {
			testkit.RunGit(t, repo, "remote", "set-url", "origin", bareOther)
		})
		code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", "--json")
		f.setOnBinding(nil)
		testassert.Eq(t, code, 1, errOut)
		testassert.Contains(t, errOut, remote.CodeProjectChangeDrifted)
		testassert.Contains(t, errOut, "already bound project golf")
		fetch, _, all := gitOriginURLs(t, repo)
		testassert.Eq(t, fetch, bareOther)
		testassert.DeepEq(t, all, []string{bareOther})
		got, err := f.client.Project(info.ID).Info(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, got.Remote, bareNew)
	})

	t.Run("config.lock conflict reports partial success and recovery succeeds", func(t *testing.T) {
		f := newRebindOriginFixture(t)
		bareOld := f.newBare("old")
		bareNew := f.newBare("new")
		repo := f.newCheckout(bareOld, "golf")
		info := f.bindCheckout(repo, "golf")
		t.Chdir(repo)

		lockPath := filepath.Join(repo, ".git", "config.lock")
		f.setOnBinding(func() {
			testkit.WriteFile(t, lockPath, "held")
		})
		code, out, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", "--json")
		f.setOnBinding(nil)
		testassert.Eq(t, code, 1, "lock conflict: %s %s", out, errOut)
		testassert.Eq(t, out, "")
		testassert.Contains(t, errOut, remote.CodeProjectLocalSyncFailed)
		testassert.Contains(t, errOut, "already bound project golf")
		testassert.Contains(t, errOut, "kander project rebind --update-origin")

		got, err := f.client.Project(info.ID).Info(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, got.Remote, bareNew, "server binding must not be reversed")
		fetch, _, all := gitOriginURLs(t, repo)
		testassert.Eq(t, fetch, bareOld)
		testassert.DeepEq(t, all, []string{bareOld})

		testassert.NoErr(t, os.Remove(lockPath))
		f.setDenied("POST /api/v1/projects/{project}/binding")
		code, out, errOut = runRebindCmd("--update-origin", "--yes", "--json")
		testassert.Eq(t, code, 0, "recovery: %s %s", out, errOut)
		testassert.Contains(t, out, `"server_changed":false`)
		testassert.Contains(t, out, `"origin_changed":true`)
		fetch, push, all := gitOriginURLs(t, repo)
		testassert.Eq(t, fetch, bareNew)
		testassert.Eq(t, push, bareNew)
		testassert.DeepEq(t, all, []string{bareNew})
	})
}

func TestRebindWithoutUpdateOriginRemainsCompatible(t *testing.T) {
	f := newRebindOriginFixture(t)
	bareOld := f.newBare("old")
	bareNew := f.newBare("new")
	repo := f.newCheckout(bareOld, "golf")
	f.bindCheckout(repo, "golf")
	t.Chdir(repo)

	code, out, errOut := runRebindCmd("--remote", bareNew, "--yes", "--json")
	testassert.Eq(t, code, 0, out+errOut)
	testassert.Contains(t, out, `"remote":"`+strings.ReplaceAll(bareNew, `\`, `\\`)+`"`)
	testassert.NotContains(t, out, `"server_changed"`)
	testassert.NotContains(t, out, `"origin_changed"`)
	testassert.NotContains(t, out, `"origin_sync"`)
	fetch, _, _ := gitOriginURLs(t, repo)
	testassert.Eq(t, fetch, bareOld, "rebind without --update-origin must never change Git config")
}

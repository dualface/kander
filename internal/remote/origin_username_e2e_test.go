package remote_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type httpGitFixture struct {
	server     *httptest.Server
	reposRoot  string
	mu         sync.Mutex
	paths      []string
	users      []string
	force401   atomic.Bool
	requireFor map[string]struct{ user, pass string }
}

func newHTTPGitFixture(t *testing.T, requireFor map[string]struct{ user, pass string }) *httpGitFixture {
	t.Helper()
	execPathOut, err := exec.CommandContext(t.Context(), "git", "--exec-path").Output()
	testassert.NoErr(t, err)
	backendName := "git-http-backend"
	if runtime.GOOS == "windows" {
		backendName += ".exe"
	}
	backendPath := filepath.Join(strings.TrimSpace(string(execPathOut)), backendName)
	if _, err := os.Stat(backendPath); err != nil {
		t.Skipf("git-http-backend not available at %s: %v", backendPath, err)
	}

	reposRoot := t.TempDir()
	f := &httpGitFixture{
		reposRoot:  reposRoot,
		requireFor: requireFor,
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.force401.Load() {
			w.Header().Set("WWW-Authenticate", `Basic realm="kander-test"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		user, pass, ok := r.BasicAuth()
		for prefix, creds := range f.requireFor {
			if strings.HasPrefix(r.URL.Path, prefix) {
				if !ok || user != creds.user || pass != creds.pass {
					w.Header().Set("WWW-Authenticate", `Basic realm="kander-test"`)
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				f.mu.Lock()
				f.users = append(f.users, user)
				f.mu.Unlock()
				break
			}
		}
		f.mu.Lock()
		f.paths = append(f.paths, r.URL.Path)
		f.mu.Unlock()
		remoteUser := user
		if remoteUser == "" {
			remoteUser = "anonymous"
		}
		h := &cgi.Handler{
			Path: backendPath,
			Env: []string{
				"GIT_PROJECT_ROOT=" + reposRoot,
				"GIT_HTTP_EXPORT_ALL=1",
				"REMOTE_USER=" + remoteUser,
			},
			InheritEnv: []string{"PATH", "HOME", "TMPDIR", "TEMP", "TMP", "SYSTEMROOT", "WINDIR"},
			Stderr:     io.Discard,
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(f.server.Close)
	return f
}

func runGitEnv(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "LC_ALL=C", "LC_MESSAGES=C")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func (f *httpGitFixture) initBareRepo(t *testing.T, name string) string {
	t.Helper()
	bare := filepath.Join(f.reposRoot, name)
	testkit.InitGitRepo(t, testkit.WithDir(bare), testkit.WithBare())
	runGitEnv(t, bare, "config", "http.receivepack", "true")
	return bare
}

func (f *httpGitFixture) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = nil
	f.users = nil
}

func (f *httpGitFixture) snapshot() (paths []string, users []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...), append([]string(nil), f.users...)
}

func setupTestCredStore(t *testing.T, serverURL, secretUser, secretPass string) {
	t.Helper()
	parsed, err := url.Parse(serverURL)
	testassert.NoErr(t, err)
	credFile := filepath.Join(t.TempDir(), "git-credentials")
	credContent := "http://wronguser:wrongpass@" + parsed.Host + "\n" +
		"http://" + secretUser + ":" + secretPass + "@" + parsed.Host + "\n"
	testassert.NoErr(t, os.WriteFile(credFile, []byte(credContent), 0o600))
	globalCfg := filepath.Join(t.TempDir(), "gitconfig")
	testassert.NoErr(t, os.WriteFile(globalCfg, []byte("[credential]\n\thelper = store --file="+filepath.ToSlash(credFile)+"\n"), 0o600))
	t.Setenv("GIT_CONFIG_GLOBAL", globalCfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func addUsernameToURL(t *testing.T, rawURL, username string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	testassert.NoErr(t, err)
	u.User = url.User(username)
	return u.String()
}

func TestUsernameOriginTwoCheckoutsAndServerRejection(t *testing.T) {
	const secretUser = "ghp_exampletoken"
	const plainRemote = "https://example.invalid/demo.git"
	const userRemote = "https://" + secretUser + "@example.invalid/demo.git"

	localInitIsolation(t)
	var logBuf bytes.Buffer
	srv, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(&logBuf, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })

	var reqMu sync.Mutex
	var requests []string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Error(readErr)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		reqMu.Lock()
		requests = append(requests, r.Method+" "+r.URL.String()+" "+string(body))
		reqMu.Unlock()
		srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)

	directClient, err := client.New(hs.URL, "c-001122334455-direct")
	testassert.NoErr(t, err)
	_, err = directClient.RegisterBinding(t.Context(), api.RegisterProject{Name: "reject-raw", Remote: "https://alice@example.invalid/demo.git"})
	testassert.True(t, api.IsCode(err, api.CodeInvalidRequest), "server must reject username HTTPS remote: %v", err)

	localInitClient(t, hs.URL, nil)
	cfg := originConfig(t)

	checkoutWithUser := localInitRepository(t)
	localInitGit(t, "-C", checkoutWithUser, "remote", "set-url", "origin", userRemote)
	checkoutPlain := localInitRepository(t)
	localInitGit(t, "-C", checkoutPlain, "remote", "set-url", "origin", plainRemote)

	s1, err := remote.OpenWith(t.Context(), cfg, checkoutWithUser, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)
	testassert.Eq(t, s1.Info.Remote, plainRemote)

	s2, err := remote.OpenWith(t.Context(), cfg, checkoutPlain, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)
	testassert.Eq(t, s2.Info.ID, s1.Info.ID)
	testassert.Eq(t, s2.Info.Remote, plainRemote)

	ro1, err := remote.OpenReadOnly(t.Context(), cfg, checkoutWithUser)
	testassert.NoErr(t, err)
	testassert.Eq(t, ro1.Info.Remote, plainRemote)

	testkit.WriteFile(t, filepath.Join(checkoutWithUser, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"golf","id":"`+s1.Info.ID+`"}}`)
	home, err := remote.Home()
	testassert.NoErr(t, err)
	reg := remote.ProjectRegistration{ServerURL: hs.URL, ProjectID: s1.Info.ID, Project: "golf", Root: checkoutWithUser, RegisteredAt: time.Now()}
	testassert.NoErr(t, remote.CheckRegistration(t.Context(), s1.Client, reg, home))

	testassert.Eq(t, strings.TrimSpace(testkit.RunGit(t, checkoutWithUser, "remote", "get-url", "origin")), userRemote)

	reqMu.Lock()
	allReqs := strings.Join(requests, "\n")
	reqMu.Unlock()
	testassert.NotContains(t, allReqs, secretUser)
	testassert.NotContains(t, logBuf.String(), secretUser)
}

func TestUsernameOriginRebindEndToEnd(t *testing.T) {
	const secretUser = "ghp_exampletoken"
	const secretPass = "testpass"

	gitHTTP := newHTTPGitFixture(t, map[string]struct{ user, pass string }{
		"/repo-y.git": {user: secretUser, pass: secretPass},
	})
	gitHTTP.initBareRepo(t, "repo-x.git")
	gitHTTP.initBareRepo(t, "repo-y.git")
	setupTestCredStore(t, gitHTTP.server.URL, secretUser, secretPass)

	urlX := gitHTTP.server.URL + "/repo-x.git"
	urlYNormalized := gitHTTP.server.URL + "/repo-y.git"
	urlYUser := addUsernameToURL(t, urlYNormalized, secretUser)

	work := filepath.Join(t.TempDir(), "work")
	testkit.InitGitRepo(t, testkit.WithDir(work), testkit.WithBranch("main"), testkit.WithInitialCommit("initial"))
	runGitEnv(t, work, "remote", "add", "origin", urlX)
	runGitEnv(t, work, "push", "-u", "origin", "main")

	testkit.WriteFile(t, filepath.Join(work, "y.txt"), "repo y commit\n")
	runGitEnv(t, work, "add", "y.txt")
	runGitEnv(t, work, "commit", "-m", "commit for y")
	runGitEnv(t, work, "remote", "set-url", "origin", urlYUser)
	runGitEnv(t, work, "push", "origin", "main")

	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))

	var logBuf bytes.Buffer
	srv, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(&logBuf, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })

	var reqMu sync.Mutex
	var reqBodies []string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Error(readErr)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		reqMu.Lock()
		reqBodies = append(reqBodies, r.Method+" "+r.URL.String()+" "+string(body))
		reqMu.Unlock()
		srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)

	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = hs.URL
	cfg.Project.Name = "rebind-demo"
	cfg.Git.BranchMode = config.GitBranchModeMainOnly
	_, err = config.Save(cfg)
	testassert.NoErr(t, err)

	setupClient, err := client.New(hs.URL, "c-aabbccddeeff-setup")
	testassert.NoErr(t, err)
	info, err := setupClient.RegisterBinding(t.Context(), api.RegisterProject{Name: "rebind-demo", Remote: urlX})
	testassert.NoErr(t, err)
	testkit.WriteFile(t, filepath.Join(work, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"rebind-demo","id":"`+info.ID+`"}}`)

	gitHTTP.reset()
	t.Chdir(work)
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(remote.NewProjectCommand(nil), "rebind", "--yes", "--json")
	})
	testassert.Eq(t, code, 0, "rebind failed: out=%s err=%s", stdout, stderr)

	var out struct {
		OldRemote string `json:"old_remote"`
		Remote    string `json:"remote"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &out))
	testassert.Eq(t, out.OldRemote, urlX)
	testassert.Eq(t, out.Remote, urlYNormalized)
	testassert.NotContains(t, stdout+stderr, secretUser)
	testassert.NotContains(t, stderr, "binding_sync_unchecked")

	paths, users := gitHTTP.snapshot()
	hasX, hasY := false, false
	for _, p := range paths {
		if strings.HasPrefix(p, "/repo-x.git/") {
			hasX = true
		}
		if strings.HasPrefix(p, "/repo-y.git/") {
			hasY = true
		}
	}
	testassert.True(t, hasX, "rebind did not inspect old repo X: %v", paths)
	testassert.True(t, hasY, "rebind did not inspect new repo Y: %v", paths)
	testassert.True(t, len(users) > 0 && users[0] == secretUser, "rebind did not authenticate with repo Y username: %v", users)

	reqMu.Lock()
	allReqs := strings.Join(reqBodies, "\n")
	reqMu.Unlock()
	testassert.NotContains(t, allReqs, secretUser)
	testassert.NotContains(t, logBuf.String(), secretUser)
}

func TestUsernameOriginHTTPRemoteOperationsAnd401(t *testing.T) {
	const secretUser = "ghp_exampletoken"
	const secretPass = "testpass"

	gitHTTP := newHTTPGitFixture(t, map[string]struct{ user, pass string }{
		"/demo.git": {user: secretUser, pass: secretPass},
	})
	gitHTTP.initBareRepo(t, "demo.git")
	setupTestCredStore(t, gitHTTP.server.URL, secretUser, secretPass)

	urlNormalized := gitHTTP.server.URL + "/demo.git"
	urlUser := addUsernameToURL(t, urlNormalized, secretUser)

	work := filepath.Join(t.TempDir(), "work")
	testkit.InitGitRepo(t, testkit.WithDir(work), testkit.WithBranch("main"), testkit.WithInitialCommit("initial"))
	runGitEnv(t, work, "remote", "add", "origin", urlUser)
	runGitEnv(t, work, "push", "-u", "origin", "main")

	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))

	var logBuf bytes.Buffer
	srv, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(&logBuf, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })

	var reqMu sync.Mutex
	var reqBodies []string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Error(readErr)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		reqMu.Lock()
		reqBodies = append(reqBodies, r.Method+" "+r.URL.String()+" "+string(body))
		reqMu.Unlock()
		srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)

	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = hs.URL
	cfg.Project.Name = "http-demo"
	cfg.Git.BranchMode = config.GitBranchModeMainOnly
	_, err = config.Save(cfg)
	testassert.NoErr(t, err)

	session, err := remote.OpenWith(t.Context(), cfg, work, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)
	testassert.Eq(t, session.Info.Remote, urlNormalized)
	testassert.Eq(t, strings.TrimSpace(testkit.RunGit(t, work, "remote", "get-url", "origin")), urlUser)

	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{
		Type:     "feature",
		Slug:     "http-e2e",
		Title:    "HTTP username origin e2e",
		Language: "en",
	})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	task, err = session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{
		Path:             "spec.md",
		Text:             text,
		ExpectedRevision: task.Revision,
	}, nil)
	testassert.NoErr(t, err)
	task, err = session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	grant, err := session.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{
		BranchMode:     cfg.Git.BranchMode,
		PolicyRevision: session.PolicyRevision(),
		ClientID:       session.Client.ClientID(),
		ExecutionID:    "x-http-e2e",
		Owner:          "codex",
	})
	testassert.NoErr(t, err)
	cred := remote.Credential{
		ServerURL:     session.ServerURL,
		ClientID:      session.Client.ClientID(),
		ProjectID:     session.Info.ID,
		TaskID:        task.TaskID,
		ExecutionID:   grant.Claim.ExecutionID,
		Generation:    grant.Claim.Generation,
		Token:         grant.Token,
		RenewedAt:     grant.Claim.RenewedAt,
		TTL:           grant.TTL,
		RenewInterval: grant.RenewInterval,
		Worktree:      work,
	}
	testassert.NoErr(t, session.SaveCredential(cred))

	testkit.WriteFile(t, filepath.Join(work, "change.txt"), "hello\n")
	runGitEnv(t, work, "add", "change.txt")
	runGitEnv(t, work, "commit", "-m", "delivery commit")
	commit := runGitEnv(t, work, "rev-parse", "HEAD")

	ev, err := session.PublishCommit(t.Context(), work, task.TaskID, commit, cred)
	testassert.NoErr(t, err)
	testassert.Eq(t, ev.Remote, urlNormalized)

	gitHTTP.force401.Store(true)
	_, pubErr := session.PublishCommit(t.Context(), work, task.TaskID, commit, cred)
	testassert.Err(t, pubErr)
	testassert.NotContains(t, pubErr.Error(), secretUser)
	gitHTTP.force401.Store(false)

	testassert.Eq(t, strings.TrimSpace(testkit.RunGit(t, work, "remote", "get-url", "origin")), urlUser)

	reqMu.Lock()
	allReqs := strings.Join(reqBodies, "\n")
	reqMu.Unlock()
	testassert.NotContains(t, allReqs, secretUser)
	testassert.NotContains(t, logBuf.String(), secretUser)
}

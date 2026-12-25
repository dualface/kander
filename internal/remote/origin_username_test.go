package remote

import (
	"context"
	"errors"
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

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestNormalizeGitRemoteTable(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		want      string
		wantSafe  bool
		sameAsRaw bool
	}{
		{
			name:     "https_username",
			raw:      "https://alice@github.com/example/demo.git",
			want:     "https://github.com/example/demo.git",
			wantSafe: true,
		},
		{
			name:     "https_token_username_with_port",
			raw:      "https://ghp_exampletoken@github.com:8443/example/demo.git",
			want:     "https://github.com:8443/example/demo.git",
			wantSafe: true,
		},
		{
			name:     "http_username_with_port_and_encoded_path",
			raw:      "http://alice@127.0.0.1:8080/org/my%20repo.git",
			want:     "http://127.0.0.1:8080/org/my%20repo.git",
			wantSafe: true,
		},
		{
			name:     "https_encoded_at_in_username",
			raw:      "https://alice%40corp.com@github.com/example/demo.git",
			want:     "https://github.com/example/demo.git",
			wantSafe: true,
		},
		{
			name:      "https_double_colon_ipv6_rejected",
			raw:       "https://alice@[::1]:8443/example/demo.git",
			want:      "https://alice@[::1]:8443/example/demo.git",
			wantSafe:  false,
			sameAsRaw: true,
		},
		{
			name:     "https_at_in_path",
			raw:      "https://alice@github.com/team@ops/demo.git",
			want:     "https://github.com/team@ops/demo.git",
			wantSafe: true,
		},
		{
			name:      "https_without_username",
			raw:       "https://github.com/example/demo.git",
			want:      "https://github.com/example/demo.git",
			wantSafe:  true,
			sameAsRaw: true,
		},
		{
			name:      "ssh_url_unchanged",
			raw:       "ssh://git@github.com/example/demo.git",
			want:      "ssh://git@github.com/example/demo.git",
			wantSafe:  true,
			sameAsRaw: true,
		},
		{
			name:      "scp_style_unchanged",
			raw:       "git@github.com:example/demo.git",
			want:      "git@github.com:example/demo.git",
			wantSafe:  true,
			sameAsRaw: true,
		},
		{
			name:      "https_password_rejected",
			raw:       "https://alice:secret@github.com/example/demo.git",
			want:      "https://alice:secret@github.com/example/demo.git",
			wantSafe:  false,
			sameAsRaw: true,
		},
		{
			name:      "https_empty_password_rejected",
			raw:       "https://alice:@github.com/example/demo.git",
			want:      "https://alice:@github.com/example/demo.git",
			wantSafe:  false,
			sameAsRaw: true,
		},
		{
			name:      "https_empty_username_rejected",
			raw:       "https://@github.com/example/demo.git",
			want:      "https://@github.com/example/demo.git",
			wantSafe:  false,
			sameAsRaw: true,
		},
		{
			name:      "https_double_at_authority_rejected",
			raw:       "https://alice@evil.com@github.com/example/demo.git",
			want:      "https://alice@evil.com@github.com/example/demo.git",
			wantSafe:  false,
			sameAsRaw: true,
		},
		{
			name:      "git_scheme_username_rejected",
			raw:       "git://alice@example.invalid/x.git",
			want:      "git://alice@example.invalid/x.git",
			wantSafe:  false,
			sameAsRaw: true,
		},
		{
			name:      "file_scheme_username_rejected",
			raw:       "file://alice@example.invalid/x.git",
			want:      "file://alice@example.invalid/x.git",
			wantSafe:  false,
			sameAsRaw: true,
		},
		{
			name:      "https_username_with_query_rejected",
			raw:       "https://alice@github.com/example/demo.git?token=1",
			want:      "https://alice@github.com/example/demo.git?token=1",
			wantSafe:  false,
			sameAsRaw: true,
		},
		{
			name:      "https_username_with_fragment_rejected",
			raw:       "https://alice@github.com/example/demo.git#frag",
			want:      "https://alice@github.com/example/demo.git#frag",
			wantSafe:  false,
			sameAsRaw: true,
		},
		{
			name:      "multiline_urls_rejected",
			raw:       "https://alice@github.com/example/demo.git\nhttps://github.com/example/other.git",
			want:      "https://alice@github.com/example/demo.git\nhttps://github.com/example/other.git",
			wantSafe:  false,
			sameAsRaw: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeGitRemote(tc.raw)
			testassert.Eq(t, got, tc.want)
			testassert.Eq(t, api.SafeGitRemote(got), tc.wantSafe)
			if tc.sameAsRaw {
				testassert.Eq(t, got, tc.raw)
			}
		})
	}

	testassert.False(t, api.SafeGitRemote("https://alice@github.com/example/demo.git"))
	testassert.False(t, api.SafeGitRemote("http://alice@127.0.0.1:8080/example/demo.git"))
}

func TestVerifiedAndSinglePushRemoteUsername(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "absent"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	const plainRemote = "https://example.invalid/demo.git"
	const userRemote = "https://ghp_exampletoken@example.invalid/demo.git"

	repo := initRulesRepository(t)
	bindingGit(t, "-C", repo, "remote", "set-url", "origin", userRemote)

	resolved, err := ResolveGitRemote(t.Context(), repo)
	testassert.NoErr(t, err)
	testassert.Eq(t, resolved, plainRemote)

	testassert.NoErr(t, verifiedRemote(t.Context(), repo, plainRemote))
	testassert.NoErr(t, singlePushRemote(t.Context(), repo, plainRemote))

	bindingGit(t, "-C", repo, "remote", "set-url", "--push", "origin", plainRemote)
	testassert.Err(t, verifiedRemote(t.Context(), repo, plainRemote), "fetch and push URLs differing by username must be rejected")

	bindingGit(t, "-C", repo, "remote", "set-url", "--push", "origin", "https://other@example.invalid/demo.git")
	testassert.Err(t, verifiedRemote(t.Context(), repo, plainRemote), "fetch and push URLs with different usernames must be rejected")

	bindingGit(t, "-C", repo, "remote", "set-url", "--push", "origin", userRemote)
	bindingGit(t, "-C", repo, "remote", "set-url", "--add", "origin", "https://example.invalid/second.git")
	testassert.Err(t, verifiedRemote(t.Context(), repo, plainRemote), "multiple origin URLs must be rejected")
}

func TestReadRefAndScratchServesUsernameOrigin(t *testing.T) {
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

	const secretUser = "ghp_exampletoken"
	const secretPass = "testpass"

	reposRoot := t.TempDir()
	for _, name := range []string{"repo-x.git", "repo-y.git"} {
		bare := filepath.Join(reposRoot, name)
		testkit.InitGitRepo(t, testkit.WithDir(bare), testkit.WithBare())
		bindingGit(t, "-C", bare, "config", "http.receivepack", "true")
	}

	var mu sync.Mutex
	var paths []string
	var users []string
	var force401 atomic.Bool
	gitHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if force401.Load() {
			w.Header().Set("WWW-Authenticate", `Basic realm="kander-test"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		user, pass, ok := r.BasicAuth()
		if strings.HasPrefix(r.URL.Path, "/repo-y.git") {
			if !ok || user != secretUser || pass != secretPass {
				w.Header().Set("WWW-Authenticate", `Basic realm="kander-test"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			mu.Lock()
			users = append(users, user)
			mu.Unlock()
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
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
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(gitHTTP.Close)

	parsed, err := url.Parse(gitHTTP.URL)
	testassert.NoErr(t, err)
	credFile := filepath.Join(t.TempDir(), "git-credentials")
	credContent := "http://wronguser:wrongpass@" + parsed.Host + "\n" +
		"http://" + secretUser + ":" + secretPass + "@" + parsed.Host + "\n"
	testassert.NoErr(t, os.WriteFile(credFile, []byte(credContent), 0o600))
	globalCfg := filepath.Join(t.TempDir(), "gitconfig")
	testassert.NoErr(t, os.WriteFile(globalCfg, []byte("[credential]\n\thelper = store --file="+filepath.ToSlash(credFile)+"\n"), 0o600))
	t.Setenv("GIT_CONFIG_GLOBAL", globalCfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	urlX := gitHTTP.URL + "/repo-x.git"
	urlYNormalized := gitHTTP.URL + "/repo-y.git"
	parsedY, err := url.Parse(urlYNormalized)
	testassert.NoErr(t, err)
	parsedY.User = url.User(secretUser)
	urlYUser := parsedY.String()

	work := filepath.Join(t.TempDir(), "work")
	testkit.InitGitRepo(t, testkit.WithDir(work), testkit.WithBranch("main"), testkit.WithInitialCommit("initial"))
	commitX := strings.TrimSpace(testkit.RunGit(t, work, "rev-parse", "HEAD"))
	bindingGit(t, "-C", work, "remote", "add", "origin", urlX)
	bindingGit(t, "-C", work, "push", "-u", "origin", "main")

	testkit.WriteFile(t, filepath.Join(work, "y.txt"), "repo y commit\n")
	bindingGit(t, "-C", work, "add", "y.txt")
	bindingGit(t, "-C", work, "commit", "-m", "commit for y")
	commitY := strings.TrimSpace(testkit.RunGit(t, work, "rev-parse", "HEAD"))
	bindingGit(t, "-C", work, "remote", "set-url", "origin", urlYUser)
	bindingGit(t, "-C", work, "push", "origin", "main")

	mu.Lock()
	paths = nil
	users = nil
	mu.Unlock()

	gotY, err := (originTransport{expected: urlYNormalized, git: gitCommand}).ReadRef(t.Context(), work, "refs/heads/main")
	testassert.NoErr(t, err)
	testassert.Eq(t, gotY, commitY)

	gotX, err := (originTransport{expected: urlX, git: gitCommand}).ReadRef(t.Context(), work, "refs/heads/main")
	testassert.NoErr(t, err)
	testassert.Eq(t, gotX, commitX)

	mu.Lock()
	gotPaths := append([]string(nil), paths...)
	gotUsers := append([]string(nil), users...)
	mu.Unlock()
	hasX := false
	hasY := false
	for _, p := range gotPaths {
		if strings.HasPrefix(p, "/repo-x.git/") {
			hasX = true
		}
		if strings.HasPrefix(p, "/repo-y.git/") {
			hasY = true
		}
	}
	testassert.True(t, hasX, "ReadRef did not contact repo-x: %v", gotPaths)
	testassert.True(t, hasY, "ReadRef did not contact repo-y: %v", gotPaths)
	testassert.True(t, len(gotUsers) > 0 && gotUsers[0] == secretUser, "ReadRef did not authenticate with origin username: %v", gotUsers)

	testassert.NoErr(t, scratchServes(t.Context(), work, urlYNormalized, commitY))

	evidenceRef := api.DeliveryRef("p-test", "20261225-test-task", 1, commitY)
	tr := originTransport{expected: urlYNormalized, git: gitCommand}
	testassert.NoErr(t, tr.CreateRef(t.Context(), work, evidenceRef, commitY, false))

	force401.Store(true)
	_, readErr := tr.ReadRef(t.Context(), work, evidenceRef)
	testassert.Err(t, readErr)
	testassert.NotContains(t, readErr.Error(), secretUser)

	servesErr := scratchServes(t.Context(), work, urlYNormalized, commitY)
	testassert.Err(t, servesErr)
	testassert.NotContains(t, servesErr.Error(), secretUser)

	delErr := tr.DeleteRefs(t.Context(), work, []string{evidenceRef})
	testassert.Err(t, delErr)
	testassert.NotContains(t, delErr.Error(), secretUser)
	force401.Store(false)
	testassert.NoErr(t, os.WriteFile(credFile, []byte(credContent), 0o600))

	testassert.NoErr(t, tr.VerifyDeletion(t.Context(), work))
	testassert.NoErr(t, tr.DeleteRefs(t.Context(), work, []string{evidenceRef}))
	_, missingErr := tr.ReadRef(t.Context(), work, evidenceRef)
	testassert.True(t, missingErr != nil && !errors.Is(missingErr, context.DeadlineExceeded))
	testassert.Eq(t, strings.TrimSpace(testkit.RunGit(t, work, "remote", "get-url", "origin")), urlYUser)
}

package remote_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/version"
)

type originCase struct {
	name    string
	urls    []string
	rewrite bool
}

func unsafeOriginCases() []originCase {
	return []originCase{
		{name: "password", urls: []string{"https://kander-secret-user:kander-secret-token@example.invalid/x.git"}},
		{name: "username", urls: []string{"https://kander-secret-token@example.invalid/x.git"}},
		{name: "query", urls: []string{"https://example.invalid/x.git?token=kander-secret-token"}},
		{name: "multiple", urls: []string{"https://example.invalid/x.git", "https://example.invalid/y.git"}},
		{name: "insteadOf", urls: []string{"https://example.invalid/x.git"}, rewrite: true},
	}
}
func (tc originCase) apply(t *testing.T, repo string) {
	t.Helper()
	localInitGit(t, "-C", repo, "config", "--replace-all", "remote.origin.url", tc.urls[0])
	for _, url := range tc.urls[1:] {
		localInitGit(t, "-C", repo, "config", "--add", "remote.origin.url", url)
	}
	if tc.rewrite {
		localInitGit(t, "-C", repo, "config", "url.https://kander-secret-user:kander-secret-token@example.invalid/.insteadOf", "https://example.invalid/")
	}
}
func (tc originCase) assertPrivate(t *testing.T, text string) {
	t.Helper()
	urls := tc.urls
	if tc.rewrite {
		urls = []string{"https://kander-secret-user:kander-secret-token@example.invalid/x.git"}
	}
	for _, value := range append(append([]string{}, urls...), "kander-secret-user", "kander-secret-token") {
		if strings.Contains(text, value) {
			t.Fatalf("origin leaked: %q", value)
		}
	}
}

type originRequests struct {
	mu            sync.Mutex
	lines         []string
	registrations int
}

func originService(t *testing.T) (string, *originRequests) {
	t.Helper()
	service, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	requests := &originRequests{}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		requests.mu.Lock()
		requests.lines = append(requests.lines, r.Method+" "+r.URL.String()+" "+string(body))
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects" {
			requests.registrations++
		}
		requests.mu.Unlock()
		service.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)
	return hs.URL, requests
}
func (r *originRequests) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = nil
	r.registrations = 0
}
func (r *originRequests) snapshot() (string, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.lines, "\n"), r.registrations
}

func originConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestUnsafeOriginLocalSessionsAndInit(t *testing.T) {
	for _, tc := range unsafeOriginCases() {
		t.Run(tc.name, func(t *testing.T) {
			localInitIsolation(t)
			url, requests := originService(t)
			pc := localInitClient(t, url, nil)
			repo := localInitRepository(t)
			localInitGit(t, "-C", repo, "remote", "remove", "origin")
			t.Chdir(repo)
			code, out, errOut := localInitCommand(remote.NewInitCommand, "--json")
			if code != 0 {
				t.Fatalf("setup: %d %s %s", code, out, errOut)
			}
			binding, err := remote.ResolveRepositoryBinding(t.Context(), pc.home, repo, true)
			if err != nil {
				t.Fatal(err)
			}
			tc.apply(t, repo)
			requests.reset()
			cfg := originConfig(t)
			session, err := remote.Open(t.Context(), cfg, repo)
			if err != nil || session.Info.Remote != binding.Local {
				t.Fatalf("open: %+v %v", session, err)
			}
			if _, err := remote.OpenReadOnly(t.Context(), cfg, repo); err != nil {
				t.Fatalf("read-only: %v", err)
			}
			for _, args := range [][]string{{"--json"}, {"--local"}} {
				code, out, errOut = localInitCommand(remote.NewInitCommand, args...)
				if code != 0 {
					t.Fatalf("init %v: %d %s %s", args, code, out, errOut)
				}
				if args[0] == "--json" {
					var result struct {
						Binding string `json:"binding"`
					}
					if err := json.Unmarshal([]byte(out), &result); err != nil || result.Binding != "local" {
						t.Fatalf("result %s: %v", out, err)
					}
				}
				tc.assertPrivate(t, out+errOut)
			}
			text, _ := requests.snapshot()
			tc.assertPrivate(t, text)
		})
	}
}

func TestUnsafeOriginRefusesOtherBindings(t *testing.T) {
	for _, kind := range []string{"origin", "missing", "unbound", "other-local"} {
		for _, tc := range unsafeOriginCases() {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				localInitIsolation(t)
				url, requests := originService(t)
				localInitClient(t, url, nil)
				repo := localInitRepository(t)
				t.Chdir(repo)
				c, err := client.New(url, "setup")
				if err != nil {
					t.Fatal(err)
				}
				if kind != "missing" {
					req := api.RegisterProject{Name: "golf"}
					if kind == "origin" {
						req.Remote = "https://example.invalid/original.git"
					}
					if kind == "other-local" {
						req.Local = api.LocalRemote("other", strings.Repeat("a", 64))
					}
					if _, err := c.RegisterBinding(t.Context(), req); err != nil {
						t.Fatal(err)
					}
				}
				tc.apply(t, repo)
				requests.reset()
				cfg := originConfig(t)
				_, err = remote.Open(t.Context(), cfg, repo)
				if kind == "other-local" {
					if !api.IsCode(err, api.CodeProjectMismatch) || !strings.Contains(err.Error(), "kander init --rebind --local") {
						t.Fatalf("mismatch: %v", err)
					}
					return
				}
				if !errors.Is(err, remote.ErrUnsafeOrigin) {
					t.Fatalf("open: %v", err)
				}
				if kind == "origin" {
					if err.Error() != config.Text("remote.git_unsafe_origin") {
						t.Fatal(err)
					}
					if _, err := remote.OpenReadOnly(t.Context(), cfg, repo); !errors.Is(err, remote.ErrUnsafeOrigin) {
						t.Fatalf("read-only origin: %v", err)
					}
				} else if !strings.Contains(err.Error(), "kander init --local") {
					t.Fatalf("missing hint: %v", err)
				}
				code, out, errOut := localInitCommand(remote.NewInitCommand)
				if code != 1 {
					t.Fatalf("init: %d %s %s", code, out, errOut)
				}
				tc.assertPrivate(t, out+errOut)
				text, posts := requests.snapshot()
				tc.assertPrivate(t, text)
				if posts != 0 {
					t.Fatalf("refused origin sent %d registrations", posts)
				}
				info, err := c.ProjectByName(t.Context(), "golf")
				if kind == "missing" {
					if !api.IsCode(err, api.CodeNotFound) {
						t.Fatalf("created project: %+v %v", info, err)
					}
					requests.reset()
					code, out, errOut = localInitCommand(remote.NewInitCommand, "--local")
					if code != 0 {
						t.Fatalf("explicit: %d %s %s", code, out, errOut)
					}
					tc.assertPrivate(t, out+errOut)
					text, _ = requests.snapshot()
					tc.assertPrivate(t, text)
					info, err = c.ProjectByName(t.Context(), "golf")
					home, homeErr := remote.Home()
					if homeErr != nil {
						t.Fatal(homeErr)
					}
					binding, bindingErr := remote.ResolveRepositoryBinding(t.Context(), home, repo, true)
					if err != nil || info.Remote != binding.Local || !errors.Is(bindingErr, remote.ErrUnsafeOrigin) {
						t.Fatalf("explicit binding %+v %+v: %v %v", info, binding, err, bindingErr)
					}
				} else if kind == "unbound" && (err != nil || info.Remote != "") {
					t.Fatalf("bound project: %+v %v", info, err)
				}
			})
		}
	}
}

func TestUnsafeOriginInitLocalizedHint(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			localInitIsolation(t)
			localInitClient(t, localInitService(t), func(cfg *config.Config) { cfg.Language = lang })
			repo := localInitRepository(t)
			unsafeOriginCases()[0].apply(t, repo)
			t.Chdir(repo)
			code, out, errOut := localInitCommand(remote.NewInitCommand)
			if code != 1 || !strings.Contains(out+errOut, "kander init --local") {
				t.Fatalf("hint: %d %s %s", code, out, errOut)
			}
		})
	}
}

func TestUnsafeOriginRegistrationResponseRechecked(t *testing.T) {
	for _, next := range []string{"https://example.invalid/changed.git", ""} {
		t.Run(next, func(t *testing.T) {
			localInitIsolation(t)
			hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/version" {
					_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 6, MinProtocol: 5, ServerVersion: version.String()})
					return
				}
				info := api.Project{ID: api.ProjectID("golf"), Name: "golf", Remote: api.LocalRemote("host", strings.Repeat("a", 64))}
				if r.Method == http.MethodPost {
					info.Remote = next
				}
				_ = json.NewEncoder(w).Encode(info)
			}))
			defer hs.Close()
			localInitClient(t, hs.URL, nil)
			repo := localInitRepository(t)
			unsafeOriginCases()[0].apply(t, repo)
			if _, err := remote.Open(t.Context(), originConfig(t), repo); !errors.Is(err, remote.ErrUnsafeOrigin) {
				t.Fatalf("changed binding accepted: %v", err)
			}
		})
	}
}

func TestLocalSessionsSSHOrigin(t *testing.T) {
	for _, origin := range []string{"ssh://git@example.invalid/x.git", "git@example.invalid:x.git"} {
		for _, local := range []bool{false, true} {
			t.Run(origin+map[bool]string{false: "/origin", true: "/local"}[local], func(t *testing.T) {
				localInitIsolation(t)
				url := localInitService(t)
				pc := localInitClient(t, url, nil)
				repo := localInitRepository(t)
				localInitGit(t, "-C", repo, "remote", "set-url", "origin", origin)
				req := api.RegisterProject{Name: "golf", Remote: origin}
				if local {
					binding, err := remote.ResolveRepositoryBinding(t.Context(), pc.home, repo, false)
					if err != nil {
						t.Fatal(err)
					}
					req.Local, req.Mode = binding.Local, "local"
				}
				c, _ := client.New(url, "setup")
				if _, err := c.RegisterBinding(t.Context(), req); err != nil {
					t.Fatal(err)
				}
				if _, err := remote.Open(t.Context(), originConfig(t), repo); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

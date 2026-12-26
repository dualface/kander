package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/spf13/cobra"
)

func forgetSetup(t *testing.T) string {
	t.Helper()
	bound := config.BoundConfigLanguage()
	t.Cleanup(func() {
		if bound == "" {
			config.BindConfigLanguage(nil)
			return
		}
		config.BindConfigLanguage(&config.Config{Language: bound})
	})
	isolatePolicyCommands(t)
	c := newPolicyClient(t, "http://configured.invalid:7979", func(c *config.Config) { c.Project.Name = "" })
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	return c.home
}
func forgetWrite(t *testing.T, path string, v any) {
	t.Helper()
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0700))
	data := testkit.MarshalJSON(t, v)
	testassert.NoErr(t, os.WriteFile(path, data, 0600))
}
func forgetCredential(t *testing.T, home, server, id string, edit func(*Credential)) Credential {
	t.Helper()
	testassert.NoErr(t, ensureHome(home))
	c := Credential{ServerURL: server, ProjectID: "p-forget", ClientID: "c-test", TaskID: "task-" + id, ExecutionID: "x-" + id, Generation: 1, Token: "secret", Worktree: "/preserved/worktree", Branch: "task/" + id, BaseCommit: strings.Repeat("a", 40)}
	if edit != nil {
		edit(&c)
	}
	if c.ResourceKind == "group" {
		testassert.Err(t, WriteCredential(home, c))
		forgetWrite(t, filepath.Join(credentialDir(home, server, c.ProjectID, c.TaskID), c.ExecutionID+".json"), c)
	} else {
		testassert.NoErr(t, WriteCredential(home, c))
	}
	return c
}
func forgetSnapshot(t *testing.T, home string) map[string]string {
	t.Helper()
	files := map[string]string{}
	testassert.NoErr(t, filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(home, path)
			files[rel] = "link:" + target
			return nil
		}
		if d.IsDir() || strings.HasSuffix(path, ".lock") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(home, path)
		files[rel] = string(data)
		return nil
	}))
	return files
}
func forgetOpts() forgetOptions {
	return forgetOptions{terminal: func() bool { return false }, probe: probeForgetServer, timeout: 200 * time.Millisecond}
}
func runForget(t *testing.T, o forgetOptions, args ...string) (int, string, string) {
	t.Helper()
	return runCommand(func() *cobra.Command { return commandGroupForget(o) }, args...)
}
func commandGroupForget(o forgetOptions) *cobra.Command {
	c := NewHostCommand()
	for _, sub := range c.Commands() {
		if sub.Name() == "forget" {
			c.RemoveCommand(sub)
		}
	}
	c.AddCommand(hostForgetCommand(o))
	return c
}
func closedForgetURL(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	address := l.Addr().String()
	l.Close()
	return "http://" + address
}

func TestHostForgetUsageAndInteractiveBeforeReadingHome(t *testing.T) {
	home := forgetSetup(t)
	testassert.NoErr(t, os.WriteFile(home, []byte("sentinel"), 0600))
	for _, args := range [][]string{{"forget"}, {"forget", "http://target", "extra"}, {"forget", "file:///tmp/a", "--yes"}, {"forget", "http://", "--yes"}, {"forget", "http://target", "--bogus"}, {"forget", "http://target", "--json"}, {"forget", "http://target"}} {
		code, _, errOut := runForget(t, forgetOpts(), args...)
		testassert.Eq(t, code, 2, "%v: %d %s", args, code, errOut)
		testassert.False(t, strings.Contains(strings.Join(args, " "), "--json") && !strings.Contains(errOut, "interactive_required"), errOut)
	}
	data, _ := os.ReadFile(home)
	testassert.Eq(t, string(data), "sentinel", "validation changed home")
}
func TestHostForgetConfiguredURLSources(t *testing.T) {
	for _, source := range []string{"scope", "overlay", "default"} {
		t.Run(source, func(t *testing.T) {
			home := forgetSetup(t)
			target := "HTTP://127.0.0.1:17881/"
			cfg, err := config.Load(false)
			testassert.NoErr(t, err)
			switch source {
			case "scope":
				cfg.Server.URL = "http://127.0.0.1:17881"
			case "overlay":
				forgetWrite(t, filepath.Join(mustGetwd(t), config.OverlayFilename), map[string]any{"server": map[string]string{"url": "http://127.0.0.1:17881/"}})
			case "default":
				cfg.Server.URL = ""
				target = config.DefaultServerURL
			}
			testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
			before := forgetSnapshot(t, home)
			code, out, stderr := runForget(t, forgetOpts(), "forget", target, "--yes", "--json")
			testassert.False(t, code != 1 || out != "" || !strings.Contains(stderr, "server_configured"), "%d %s %s", code, out, stderr)
			testassert.DeepEq(t, before, forgetSnapshot(t, home), "changed home")
		})
	}
}
func mustGetwd(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	testassert.NoErr(t, err)
	return dir
}

func TestHostForgetProbeAndNoPlanOnRefusal(t *testing.T) {
	for _, status := range []int{200, 404} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			home := forgetSetup(t)
			var calls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				testassert.CheckFalse(t, r.Header.Get(api.HeaderClientID) != forgetProbeClientID || r.Header.Get("Authorization") != "" || r.URL.Path != "/api/v1/version", "unsafe probe", r.Header, r.URL)
				w.WriteHeader(status)
				io.WriteString(w, "{}")
			}))
			defer server.Close()
			forgetCredential(t, home, server.URL, "active", nil)
			before := forgetSnapshot(t, home)
			code, out, stderr := runForget(t, forgetOpts(), "forget", server.URL, "--dry-run", "--json")
			if code != 1 || out != "" || !strings.Contains(stderr, "server_reachable") || calls.Load() != 1 {
				t.Fatalf("%d %s %s calls=%d", code, out, stderr, calls.Load())
			}
			testassert.DeepEq(t, before, forgetSnapshot(t, home), "refusal changed records")
		})
	}
	t.Run("connected without answer", func(t *testing.T) {
		home := forgetSetup(t)
		l, err := net.Listen("tcp", "127.0.0.1:0")
		testassert.NoErr(t, err)
		defer l.Close()
		done := make(chan struct{})
		defer close(done)
		accepted := make(chan struct{})
		go func() {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			close(accepted)
			<-done
		}()
		target := "http://" + l.Addr().String()
		forgetCredential(t, home, target, "connected", nil)
		before := forgetSnapshot(t, home)
		opts := forgetOpts()
		opts.timeout = 50 * time.Millisecond
		code, out, errOut := runForget(t, opts, "forget", target, "--yes", "--json")
		testassert.False(t, code != 1 || out != "" || !strings.Contains(errOut, "server_reachable") || !reflect.DeepEqual(before, forgetSnapshot(t, home)), "connected refusal: %d %s %s", code, out, errOut)
		testassert.Contains(t, errOut, "connected")
		select {
		case <-accepted:
		default:
			t.Fatal("no accept")
		}
	})
	t.Run("TLS", func(t *testing.T) {
		home := forgetSetup(t)
		s := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		defer s.Close()
		forgetCredential(t, home, s.URL, "tls", nil)
		before := forgetSnapshot(t, home)
		code, out, errOut := runForget(t, forgetOpts(), "forget", s.URL, "--dry-run", "--json")
		testassert.False(t, code != 1 || out != "" || !strings.Contains(errOut, "server_reachable") || !strings.Contains(errOut, "connected") || !reflect.DeepEqual(before, forgetSnapshot(t, home)), "TLS refusal: %d %s %s", code, out, errOut)
	})
	t.Run("closed", func(t *testing.T) {
		p := probeForgetServer(t.Context(), closedForgetURL(t), time.Second)
		testassert.False(t, p.Result != "not_connected", "%+v", p)
	})
	t.Run("custom proxy", func(t *testing.T) {
		proxy, _ := url.Parse("http://127.0.0.1:1")
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = http.ProxyURL(proxy)
		client.SetDefaultTransport(transport)
		defer client.SetDefaultTransport(nil)
		p := probeForgetServer(t.Context(), closedForgetURL(t), time.Second)
		testassert.False(t, p.Result != "refused", "%+v", p)
	})
}

func TestHostForgetAllowNonKander(t *testing.T) {
	t.Run("non-kander HTTP responses classify as non_kander and require --allow-non-kander", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			status int
			body   string
		}{
			{"401 unauthorized json", http.StatusUnauthorized, `{"error":"unauthorized"}`},
			{"404 html", http.StatusNotFound, `<html><body>Not Found</body></html>`},
			{"200 empty json", http.StatusOK, `{}`},
			{"200 html", http.StatusOK, `<html><body>hello</body></html>`},
			{"201 version-shaped json", http.StatusCreated, `{"protocol":19,"min_protocol":19,"server_version":"test"}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				home := forgetSetup(t)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
				}))
				defer srv.Close()

				p := probeForgetServer(t.Context(), srv.URL, time.Second)
				testassert.Eq(t, p.Result, "non_kander")

				forgetCredential(t, home, srv.URL, "nk", nil)
				before := forgetSnapshot(t, home)

				code, out, errOut := runForget(t, forgetOpts(), "forget", srv.URL, "--dry-run", "--json")
				testassert.Eq(t, code, 1, "default run must refuse non_kander: out=%s err=%s", out, errOut)
				testassert.Eq(t, out, "")
				testassert.Contains(t, errOut, "server_reachable")
				testassert.Contains(t, errOut, "--allow-non-kander")
				testassert.DeepEq(t, before, forgetSnapshot(t, home), "refusal changed records")

				code, out, errOut = runForget(t, forgetOpts(), "forget", srv.URL, "--allow-non-kander", "--dry-run", "--json")
				testassert.Eq(t, code, 0, "dry-run with --allow-non-kander failed: out=%s err=%s", out, errOut)
				testassert.Contains(t, out, `"result":"non_kander"`)
				testassert.DeepEq(t, before, forgetSnapshot(t, home), "dry-run changed records")

				code, out, errOut = runForget(t, forgetOpts(), "forget", srv.URL, "--allow-non-kander", "--yes", "--json")
				testassert.Eq(t, code, 0, "--yes with --allow-non-kander failed: out=%s err=%s", out, errOut)
				testassert.Contains(t, out, `"removed":1`)
			})
		}
	})

	t.Run("real Kander server responses stay reachable and are refused even with --allow-non-kander", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			status int
			body   string
		}{
			{"200 valid VersionInfo", http.StatusOK, `{"protocol":19,"min_protocol":19,"server_version":"2.0.0-beta.32"}`},
			{"200 structured Kander error", http.StatusOK, `{"code":"forbidden","message":"denied"}`},
			{"403 structured Kander error", http.StatusForbidden, `{"code":"forbidden","message":"denied"}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				home := forgetSetup(t)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
				}))
				defer srv.Close()

				p := probeForgetServer(t.Context(), srv.URL, time.Second)
				testassert.Eq(t, p.Result, "reachable")

				forgetCredential(t, home, srv.URL, "real", nil)
				before := forgetSnapshot(t, home)
				code, out, errOut := runForget(t, forgetOpts(), "forget", srv.URL, "--allow-non-kander", "--yes", "--json")
				testassert.Eq(t, code, 1, "real Kander server must be refused even with --allow-non-kander: out=%s err=%s", out, errOut)
				testassert.Eq(t, out, "")
				testassert.Contains(t, errOut, "server_reachable")
				testassert.DeepEq(t, before, forgetSnapshot(t, home), "refusal changed records")
			})
		}
	})

	t.Run("configured, proxy, connected, and refused stay blocked even with --allow-non-kander", func(t *testing.T) {
		t.Run("configured server", func(t *testing.T) {
			home := forgetSetup(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
			}))
			defer srv.Close()
			cfg := config.DefaultConfig()
			cfg.Server.URL = srv.URL
			_, err := config.Save(cfg)
			testassert.NoErr(t, err)
			forgetCredential(t, home, srv.URL, "cfg", nil)
			code, _, errOut := runForget(t, forgetOpts(), "forget", srv.URL, "--allow-non-kander", "--yes", "--json")
			testassert.Eq(t, code, 1)
			testassert.Contains(t, errOut, "server_configured")
		})

		t.Run("proxy configured", func(t *testing.T) {
			home := forgetSetup(t)
			target := closedForgetURL(t)
			forgetCredential(t, home, target, "proxy", nil)
			proxy, _ := url.Parse("http://127.0.0.1:1")
			transport := http.DefaultTransport.(*http.Transport).Clone()
			transport.Proxy = http.ProxyURL(proxy)
			client.SetDefaultTransport(transport)
			defer client.SetDefaultTransport(nil)
			code, _, errOut := runForget(t, forgetOpts(), "forget", target, "--allow-non-kander", "--yes", "--json")
			testassert.Eq(t, code, 1)
			testassert.Contains(t, errOut, "server_reachable")
		})

		t.Run("connected without HTTP answer", func(t *testing.T) {
			home := forgetSetup(t)
			l, err := net.Listen("tcp", "127.0.0.1:0")
			testassert.NoErr(t, err)
			defer l.Close()
			done := make(chan struct{})
			defer close(done)
			go func() {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				<-done
			}()
			target := "http://" + l.Addr().String()
			forgetCredential(t, home, target, "conn", nil)
			opts := forgetOpts()
			opts.timeout = 50 * time.Millisecond
			code, _, errOut := runForget(t, opts, "forget", target, "--allow-non-kander", "--yes", "--json")
			testassert.Eq(t, code, 1)
			testassert.Contains(t, errOut, "server_reachable")
			testassert.Contains(t, errOut, "connected")
		})
	})

	t.Run("interactive second probe switching from non_kander to reachable, truncated body, or refused aborts without deleting", func(t *testing.T) {
		for _, secondResult := range []string{"reachable", "truncated", "refused", "cancel"} {
			t.Run(secondResult, func(t *testing.T) {
				home := forgetSetup(t)
				var mode atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch mode.Load() {
					case 1:
						w.Header().Set("Content-Type", "application/json")
						_, _ = io.WriteString(w, `{"protocol":19,"min_protocol":19,"server_version":"2.0.0-beta.32"}`)
						return
					case 2:
						hijacker, ok := w.(http.Hijacker)
						if !ok {
							t.Error("hijack unsupported")
							return
						}
						conn, rw, err := hijacker.Hijack()
						if err != nil {
							return
						}
						_, _ = rw.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 40\r\nConnection: close\r\n\r\n{\"proto")
						_ = rw.Flush()
						_ = conn.Close()
						return
					}
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
				}))
				defer srv.Close()
				forgetCredential(t, home, srv.URL, "second", nil)
				before := forgetSnapshot(t, home)

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				o := forgetOpts()
				o.terminal = func() bool { return true }
				var probes atomic.Int32
				var secondProbe ForgetProbe
				o.probe = func(pctx context.Context, target string, d time.Duration) ForgetProbe {
					n := probes.Add(1)
					if n == 2 && secondResult == "refused" {
						secondProbe = ForgetProbe{Result: "refused", Error: "temporary dns error"}
						return secondProbe
					}
					if n == 2 && secondResult == "cancel" {
						cancel()
						secondProbe = ForgetProbe{Result: "non_kander"}
						return secondProbe
					}
					res := probeForgetServer(pctx, target, d)
					if n == 2 {
						secondProbe = res
					}
					return res
				}
				o.confirm = func(context.Context) (bool, error) {
					switch secondResult {
					case "reachable":
						mode.Store(1)
					case "truncated":
						mode.Store(2)
					}
					return true, nil
				}

				code, _, _ := runForgetContext(t, ctx, o, "forget", srv.URL, "--allow-non-kander")
				testassert.Eq(t, code, 1)
				testassert.Eq(t, probes.Load(), int32(2))
				if secondResult == "truncated" {
					testassert.Eq(t, secondProbe.Result, "refused")
				}
				testassert.DeepEq(t, before, forgetSnapshot(t, home), "aborted second probe changed records")
			})
		}
	})

	t.Run("probe clears URL query parameters and refuses oversized error bodies", func(t *testing.T) {
		t.Run("strips URL query before probing version", func(t *testing.T) {
			home := forgetSetup(t)
			var seenQuery string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seenQuery = r.URL.RawQuery
				if r.URL.RawQuery != "" {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"protocol":19,"min_protocol":19,"server_version":"2.0.0-beta.32"}`)
			}))
			defer srv.Close()
			target := srv.URL + "?view=summary"
			p := probeForgetServer(t.Context(), target, time.Second)
			testassert.Eq(t, seenQuery, "")
			testassert.Eq(t, p.Result, "reachable")

			forgetCredential(t, home, target, "query", nil)
			before := forgetSnapshot(t, home)
			code, out, errOut := runForget(t, forgetOpts(), "forget", target, "--allow-non-kander", "--yes", "--json")
			testassert.Eq(t, code, 1, "out=%s err=%s", out, errOut)
			testassert.Eq(t, out, "")
			testassert.Contains(t, errOut, "server_reachable")
			testassert.DeepEq(t, before, forgetSnapshot(t, home), "refusal changed records")
		})

		t.Run("refuses oversized probe response body", func(t *testing.T) {
			home := forgetSetup(t)
			oversized := `{"code":"forbidden","message":"` + strings.Repeat("a", 1<<20) + `"}`
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, oversized)
			}))
			defer srv.Close()
			p := probeForgetServer(t.Context(), srv.URL, time.Second)
			testassert.Eq(t, p.Result, "refused")

			forgetCredential(t, home, srv.URL, "huge", nil)
			before := forgetSnapshot(t, home)
			code, out, errOut := runForget(t, forgetOpts(), "forget", srv.URL, "--allow-non-kander", "--yes", "--json")
			testassert.Eq(t, code, 1, "out=%s err=%s", out, errOut)
			testassert.Eq(t, out, "")
			testassert.Contains(t, errOut, "server_reachable")
			testassert.DeepEq(t, before, forgetSnapshot(t, home), "refusal changed records")
		})
	})
}
func TestHostForgetProbeClassification(t *testing.T) {
	for _, tc := range []struct {
		name  string
		trace forgetTrace
		err   error
		want  string
	}{
		{"NXDOMAIN", forgetTrace{dnsError: &net.DNSError{IsNotFound: true}}, errors.New("dns"), "not_connected"},
		{"temporary DNS", forgetTrace{}, &net.DNSError{IsTemporary: true}, "refused"},
		{"DNS timeout", forgetTrace{}, &net.DNSError{IsTimeout: true}, "refused"},
		{"DNS deadline", forgetTrace{}, context.DeadlineExceeded, "refused"},
		{"refused", forgetTrace{started: true}, &net.OpError{Err: forgetRefusalError()}, "not_connected"},
		{"no route", forgetTrace{started: true}, forgetRouteError(), "not_connected"},
		{"dial timeout", forgetTrace{started: true, resolved: true}, context.DeadlineExceeded, "not_connected"},
		{"TLS error", forgetTrace{connected: true}, errors.New("TLS"), "connected"},
		{"one connected", forgetTrace{started: true, connected: true, dialErrors: []error{forgetRefusalError()}}, context.DeadlineExceeded, "connected"},
		{"unknown peer failure", forgetTrace{started: true, resolved: true, dialErrors: []error{errors.New("unknown")}}, forgetRefusalError(), "refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testassert.Eq(t, classifyForgetProbe(tc.trace, tc.err), tc.want)
		})
	}
}

func TestHostForgetSecondProbeCancellationAndYes(t *testing.T) {
	for _, mode := range []string{"recover", "cancel", "yes"} {
		t.Run(mode, func(t *testing.T) {
			home := forgetSetup(t)
			target := closedForgetURL(t)
			forgetCredential(t, home, target, "one", nil)
			before := forgetSnapshot(t, home)
			o := forgetOpts()
			o.terminal = func() bool { return true }
			var probes int
			o.probe = func(ctx context.Context, url string, d time.Duration) ForgetProbe {
				probes++
				return probeForgetServer(ctx, url, d)
			}
			o.confirm = func(context.Context) (bool, error) {
				if mode == "cancel" {
					return false, nil
				}
				l, err := net.Listen("tcp", strings.TrimPrefix(target, "http://"))
				testassert.NoErr(t, err)
				server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) }))
				server.Listener.Close()
				server.Listener = l
				server.Start()
				t.Cleanup(server.Close)
				return true, nil
			}
			args := []string{"forget", target}
			if mode == "yes" {
				args = append(args, "--yes")
			}
			code, _, _ := runForget(t, o, args...)
			if mode == "yes" {
				testassert.False(t, code != 0 || probes != 1, "code %d probes %d", code, probes)
			} else {
				testassert.False(t, code != 1 || probes != map[string]int{"recover": 2, "cancel": 1}[mode], "code %d probes %d", code, probes)
				testassert.DeepEq(t, before, forgetSnapshot(t, home), "changed before confirmation/probe")
			}
		})
	}
}

func runForgetContext(t *testing.T, ctx context.Context, o forgetOptions, args ...string) (int, string, string) {
	t.Helper()
	return runCommand(func() *cobra.Command {
		c := commandGroupForget(o)
		for _, sub := range c.Commands() {
			if sub.Name() == "forget" {
				sub.SetContext(ctx)
			}
		}
		return c
	}, args...)
}

func TestHostForgetProbeCancelledIsNotReachable(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel int
		json   bool
		result string
	}{
		{"first text not connected", 1, false, "not_connected"},
		{"first text connected", 1, false, "connected"},
		{"first json refused", 1, true, "refused"},
		{"first json not connected", 1, true, "not_connected"},
		{"second text not connected", 2, false, "not_connected"},
		{"second text connected", 2, false, "connected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := forgetSetup(t)
			target := closedForgetURL(t)
			forgetCredential(t, home, target, "one", nil)
			before := forgetSnapshot(t, home)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			o := forgetOpts()
			var probes int
			o.probe = func(context.Context, string, time.Duration) ForgetProbe {
				probes++
				if probes == tc.cancel {
					cancel()
					return ForgetProbe{Result: tc.result}
				}
				return ForgetProbe{Result: "not_connected"}
			}
			args := []string{"forget", target}
			if tc.json {
				args = append(args, "--yes", "--json")
			} else {
				o.terminal = func() bool { return true }
				o.confirm = func(context.Context) (bool, error) { return true, nil }
			}
			code, out, errOut := runForgetContext(t, ctx, o, args...)
			testassert.False(t, code != 1 || probes != tc.cancel, "code %d probes %d: %s", code, probes, errOut)
			testassert.DeepEq(t, before, forgetSnapshot(t, home), "cancellation changed records")
			if tc.json {
				var failure struct{ Error struct{ Code string } }
				err := json.Unmarshal([]byte(strings.TrimSpace(errOut)), &failure)
				testassert.False(t, err != nil || failure.Error.Code != "cancelled" || out != "", "stdout %q stderr %q", out, errOut)
				return
			}
			testassert.False(t, !strings.Contains(errOut, config.Text("host.forget_cancelled")) || strings.Contains(errOut, "server_reachable") || strings.Contains(errOut, config.Text("host.forget_reachable", target, tc.result, "")), "stderr %q", errOut)
		})
	}
}

func TestHostForgetDamagedAndGeneralFailures(t *testing.T) {
	for _, kind := range []string{"host", "schema", "root", "config", "record"} {
		t.Run(kind, func(t *testing.T) {
			home := forgetSetup(t)
			target := closedForgetURL(t)
			c := forgetCredential(t, home, target, "good", nil)
			path := filepath.Join(home, HostRecordName)
			switch kind {
			case "host":
				os.WriteFile(path, []byte("{"), 0600)
			case "schema":
				forgetWrite(t, path, map[string]any{"schema": 2})
			case "root":
				t.Setenv(EnvClientHome, filepath.Join(home, "not-a-directory"))
				os.WriteFile(filepath.Join(home, "not-a-directory"), []byte("x"), 0600)
			case "config":
				os.WriteFile(os.Getenv(config.EnvConfig), []byte("{"), 0600)
			case "record":
				os.WriteFile(filepath.Join(credentialDir(home, c.ServerURL, c.ProjectID, c.TaskID), "broken.json"), []byte("{"), 0600)
			}
			before := forgetSnapshot(t, home)
			code, out, stderr := runForget(t, forgetOpts(), "forget", target, "--dry-run", "--json")
			testassert.Eq(t, code, 1, "%d %s %s", code, out, stderr)
			if kind == "record" {
				var p ServerForgetPlan
				err := json.Unmarshal([]byte(out), &p)
				testassert.False(t, err != nil || len(p.Kept) != 1 || p.Kept[0].NextStep == "", "%s %v", out, err)
			} else if out != "" {
				t.Fatal(out)
			}
			testassert.DeepEq(t, before, forgetSnapshot(t, home), "failure changed records")
		})
	}
}

func TestHostForgetOpaqueTransport(t *testing.T) {
	client.SetDefaultTransport(forgetRoundTrip(func(*http.Request) (*http.Response, error) { return nil, forgetRefusalError() }))
	defer client.SetDefaultTransport(nil)
	p := probeForgetServer(t.Context(), "http://127.0.0.1:1", time.Second)
	testassert.False(t, p.Result != "refused", "%+v", p)
}

type forgetRoundTrip func(*http.Request) (*http.Response, error)

func (f forgetRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHostForgetHelp(t *testing.T) {
	forgetSetup(t)
	for _, args := range [][]string{{"--help"}, {"--help", "--json"}} {
		code, out, errOut := runCommand(NewHostCommand, args...)
		testassert.False(t, code != 0 || !strings.Contains(out, "forget <server-url>"), "%d %s %s", code, out, errOut)
	}
}

func forgetRefusalError() error {
	if runtime.GOOS == "windows" {
		return syscall.Errno(10061)
	}
	return syscall.ECONNREFUSED
}
func forgetRouteError() error {
	if runtime.GOOS == "windows" {
		return syscall.Errno(10051)
	}
	return syscall.ENETUNREACH
}

func TestHostForgetDryRunLeavesEmptyOverlays(t *testing.T) {
	home := forgetSetup(t)
	target := closedForgetURL(t)
	root := t.TempDir()
	current := filepath.Join(mustGetwd(t), config.OverlayFilename)
	registered := filepath.Join(root, config.OverlayFilename)
	for _, path := range []string{current, registered} {
		testassert.NoErr(t, os.WriteFile(path, []byte("{}\n"), 0600))
	}
	testassert.NoErr(t, testassert.ErrOf(RegisterProject(home, target, api.ProjectID("golf"), "golf", root, time.Now())))
	code, out, errOut := runForget(t, forgetOpts(), "forget", target, "--dry-run", "--json")
	testassert.Eq(t, code, 0, "%d %s %s", code, out, errOut)
	for _, path := range []string{current, registered} {
		data, err := os.ReadFile(path)
		testassert.False(t, err != nil || string(data) != "{}\n", "empty overlay changed: %s %q %v", path, data, err)
	}
}

func TestHostForgetProbeDropsURLAuthentication(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testassert.CheckFalse(t, r.Header.Get("Authorization") != "" || r.Header.Get(api.HeaderClientID) != forgetProbeClientID, "probe sent authentication", r.Header)
		w.WriteHeader(404)
	}))
	defer s.Close()
	target, err := url.Parse(s.URL)
	testassert.NoErr(t, err)
	target.User = url.UserPassword("test-user", "test-secret")
	p := probeForgetServer(t.Context(), target.String(), time.Second)
	testassert.False(t, p.Result != "non_kander", "%+v", p)
}

type partialAnswerErrReader struct {
	data string
	err  error
	done bool
}

func (r *partialAnswerErrReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, r.err
	}
	r.done = true
	n := copy(p, r.data)
	return n, r.err
}

func TestHostForgetConfirmPartialAnswerReadErrorDoesNotDelete(t *testing.T) {
	readErr := errors.New("stdin broken")
	for _, tc := range []struct {
		name    string
		data    string
		err     error
		wantYes bool
		wantErr error
	}{
		{"partial y with non-EOF error", "y", readErr, false, readErr},
		{"partial yes with unexpected EOF", "yes", io.ErrUnexpectedEOF, false, io.ErrUnexpectedEOF},
		{"partial y with EOF", "y", io.EOF, true, nil},
		{"empty with EOF", "", io.EOF, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			yes, err := askYesNo(t.Context(), &partialAnswerErrReader{data: tc.data, err: tc.err}, io.Discard, "confirm? ", false)
			testassert.Eq(t, yes, tc.wantYes)
			if tc.wantErr == nil {
				testassert.NoErr(t, err)
			} else {
				testassert.ErrIs(t, err, tc.wantErr)
			}
		})
	}
	for _, partial := range []string{"y", "yes"} {
		t.Run("host forget rejects partial "+partial+" on read error", func(t *testing.T) {
			home := forgetSetup(t)
			target := closedForgetURL(t)
			forgetCredential(t, home, target, "keep", nil)
			before := forgetSnapshot(t, home)
			o := forgetOpts()
			o.terminal = func() bool { return true }
			var probes int
			o.probe = func(ctx context.Context, url string, d time.Duration) ForgetProbe {
				probes++
				return probeForgetServer(ctx, url, d)
			}
			o.confirm = func(ctx context.Context) (bool, error) {
				return askYesNo(ctx, &partialAnswerErrReader{data: partial, err: readErr}, io.Discard, config.Text("host.forget_question"), false)
			}
			code, _, errOut := runForget(t, o, "forget", target)
			testassert.Eq(t, code, 1, "stderr %q", errOut)
			testassert.Eq(t, probes, 1, "second probe must not run after confirm read error")
			testassert.Contains(t, errOut, readErr.Error())
			testassert.DeepEq(t, before, forgetSnapshot(t, home), "read error during confirm must not delete local state")
		})
	}
}

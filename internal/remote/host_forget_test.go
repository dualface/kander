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

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
)

func forgetSetup(t *testing.T) string {
	t.Helper()
	// host forget binds the configuration language for the whole process.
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
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
func forgetCredential(t *testing.T, home, server, id string, edit func(*Credential)) Credential {
	t.Helper()
	if err := ensureHome(home); err != nil {
		t.Fatal(err)
	}
	c := Credential{ServerURL: server, ProjectID: "p-forget", ClientID: "c-test", TaskID: "task-" + id, ExecutionID: "x-" + id, Generation: 1, Token: "secret", Worktree: "/preserved/worktree", Branch: "task/" + id, BaseCommit: strings.Repeat("a", 40)}
	if edit != nil {
		edit(&c)
	}
	if err := WriteCredential(home, c); err != nil {
		t.Fatal(err)
	}
	return c
}
func forgetSnapshot(t *testing.T, home string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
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
	})
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	l.Close()
	return "http://" + address
}

func TestHostForgetUsageAndInteractiveBeforeReadingHome(t *testing.T) {
	home := forgetSetup(t)
	// A file where a directory should be would fail planning if validation reached it.
	if err := os.WriteFile(home, []byte("sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"forget"}, {"forget", "http://target", "extra"}, {"forget", "file:///tmp/a", "--yes"}, {"forget", "http://", "--yes"}, {"forget", "http://target", "--bogus"}, {"forget", "http://target", "--json"}, {"forget", "http://target"}} {
		code, _, errOut := runForget(t, forgetOpts(), args...)
		if code != 2 {
			t.Fatalf("%v: %d %s", args, code, errOut)
		}
		if strings.Contains(strings.Join(args, " "), "--json") && !strings.Contains(errOut, "interactive_required") {
			t.Fatal(errOut)
		}
	}
	data, _ := os.ReadFile(home)
	if string(data) != "sentinel" {
		t.Fatal("validation changed home")
	}
}
func TestHostForgetConfiguredURLSources(t *testing.T) {
	for _, source := range []string{"scope", "overlay", "default"} {
		t.Run(source, func(t *testing.T) {
			home := forgetSetup(t)
			target := "HTTP://127.0.0.1:17881/"
			cfg, err := config.Load(false)
			if err != nil {
				t.Fatal(err)
			}
			switch source {
			case "scope":
				cfg.Server.URL = "http://127.0.0.1:17881"
			case "overlay":
				forgetWrite(t, filepath.Join(mustGetwd(t), config.OverlayFilename), map[string]any{"server": map[string]string{"url": "http://127.0.0.1:17881/"}})
			case "default":
				cfg.Server.URL = ""
				target = config.DefaultServerURL
			}
			if _, err := config.Save(cfg); err != nil {
				t.Fatal(err)
			}
			before := forgetSnapshot(t, home)
			code, out, stderr := runForget(t, forgetOpts(), "forget", target, "--yes", "--json")
			if code != 1 || out != "" || !strings.Contains(stderr, "server_configured") {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
			if !reflect.DeepEqual(before, forgetSnapshot(t, home)) {
				t.Fatal("changed home")
			}
		})
	}
}
func mustGetwd(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestHostForgetProbeAndNoPlanOnRefusal(t *testing.T) {
	for _, status := range []int{200, 404} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			home := forgetSetup(t)
			var calls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Header.Get(api.HeaderClientID) != forgetProbeClientID || r.Header.Get("Authorization") != "" || r.URL.Path != "/api/v1/version" {
					t.Error("unsafe probe", r.Header, r.URL)
				}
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
			if !reflect.DeepEqual(before, forgetSnapshot(t, home)) {
				t.Fatal("refusal changed records")
			}
		})
	}
	t.Run("connected without answer", func(t *testing.T) {
		home := forgetSetup(t)
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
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
		if code != 1 || out != "" || !strings.Contains(errOut, "server_reachable") || !reflect.DeepEqual(before, forgetSnapshot(t, home)) {
			t.Fatalf("connected refusal: %d %s %s", code, out, errOut)
		}
		if !strings.Contains(errOut, "connected") {
			t.Fatal(errOut)
		}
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
		if code != 1 || out != "" || !strings.Contains(errOut, "server_reachable") || !strings.Contains(errOut, "connected") || !reflect.DeepEqual(before, forgetSnapshot(t, home)) {
			t.Fatalf("TLS refusal: %d %s %s", code, out, errOut)
		}
	})
	t.Run("closed", func(t *testing.T) {
		if p := probeForgetServer(t.Context(), closedForgetURL(t), time.Second); p.Result != "not_connected" {
			t.Fatalf("%+v", p)
		}
	})
	t.Run("custom proxy", func(t *testing.T) {
		proxy, _ := url.Parse("http://127.0.0.1:1")
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = http.ProxyURL(proxy)
		client.SetDefaultTransport(transport)
		defer client.SetDefaultTransport(nil)
		if p := probeForgetServer(t.Context(), closedForgetURL(t), time.Second); p.Result != "refused" {
			t.Fatalf("%+v", p)
		}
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
			if got := classifyForgetProbe(tc.trace, tc.err); got != tc.want {
				t.Fatalf("%s want %s", got, tc.want)
			}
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
				if err != nil {
					t.Fatal(err)
				}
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
				if code != 0 || probes != 1 {
					t.Fatalf("code %d probes %d", code, probes)
				}
			} else {
				if code != 1 || probes != map[string]int{"recover": 2, "cancel": 1}[mode] {
					t.Fatalf("code %d probes %d", code, probes)
				}
				if !reflect.DeepEqual(before, forgetSnapshot(t, home)) {
					t.Fatal("changed before confirmation/probe")
				}
			}
		})
	}
}

// runForgetContext runs the forget command under ctx, the parent context the command reports
// a cancellation for.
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
		cancel int // the probe call that ends the parent context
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
			if code != 1 || probes != tc.cancel {
				t.Fatalf("code %d probes %d: %s", code, probes, errOut)
			}
			if !reflect.DeepEqual(before, forgetSnapshot(t, home)) {
				t.Fatal("cancellation changed records")
			}
			if tc.json {
				var failure struct{ Error struct{ Code string } }
				if err := json.Unmarshal([]byte(strings.TrimSpace(errOut)), &failure); err != nil || failure.Error.Code != "cancelled" || out != "" {
					t.Fatalf("stdout %q stderr %q", out, errOut)
				}
				return
			}
			// The command binds the configuration language while it runs, so the expected text is
			// resolved only after the run, the same way as the reachable text below.
			if !strings.Contains(errOut, config.Text("host.forget_cancelled")) || strings.Contains(errOut, "server_reachable") || strings.Contains(errOut, config.Text("host.forget_reachable", target, tc.result, "")) {
				t.Fatalf("stderr %q", errOut)
			}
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
			if code != 1 {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
			if kind == "record" {
				var p ServerForgetPlan
				if err := json.Unmarshal([]byte(out), &p); err != nil || len(p.Kept) != 1 || p.Kept[0].NextStep == "" {
					t.Fatalf("%s %v", out, err)
				}
			} else if out != "" {
				t.Fatal(out)
			}
			if !reflect.DeepEqual(before, forgetSnapshot(t, home)) {
				t.Fatal("failure changed records")
			}
		})
	}
}

// An opaque custom transport cannot provide direct-connection evidence and fails closed.
func TestHostForgetOpaqueTransport(t *testing.T) {
	client.SetDefaultTransport(forgetRoundTrip(func(*http.Request) (*http.Response, error) { return nil, forgetRefusalError() }))
	defer client.SetDefaultTransport(nil)
	if p := probeForgetServer(t.Context(), "http://127.0.0.1:1", time.Second); p.Result != "refused" {
		t.Fatalf("%+v", p)
	}
}

type forgetRoundTrip func(*http.Request) (*http.Response, error)

func (f forgetRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHostForgetHelp(t *testing.T) {
	forgetSetup(t)
	for _, args := range [][]string{{"--help"}, {"--help", "--json"}} {
		code, out, errOut := runCommand(NewHostCommand, args...)
		if code != 0 || !strings.Contains(out, "forget <server-url>") {
			t.Fatalf("%d %s %s", code, out, errOut)
		}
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
		if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := RegisterProject(home, target, "golf", root, time.Now()); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runForget(t, forgetOpts(), "forget", target, "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	for _, path := range []string{current, registered} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "{}\n" {
			t.Fatalf("empty overlay changed: %s %q %v", path, data, err)
		}
	}
}

func TestHostForgetProbeDropsURLAuthentication(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get(api.HeaderClientID) != forgetProbeClientID {
			t.Error("probe sent authentication", r.Header)
		}
		w.WriteHeader(404)
	}))
	defer s.Close()
	target, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	target.User = url.UserPassword("test-user", "test-secret")
	if p := probeForgetServer(t.Context(), target.String(), time.Second); p.Result != "reachable" {
		t.Fatalf("%+v", p)
	}
}

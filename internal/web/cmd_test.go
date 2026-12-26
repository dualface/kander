package web

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

func runTree(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	t.Chdir(t.TempDir())
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(remote.EnvClientHome, t.TempDir())
	return commandtest.Capture(func() int {
		return cli.Execute(cli.NewRoot(), append([]string{"kander"}, args...))
	})
}

func TestWebCommandRefusesBadArgumentsBeforeTheProjectGate(t *testing.T) {
	cases := [][]string{
		{"web", "--json"},
		{"--json", "web"},
		{"web", "--listen", "0.0.0.0"},
		{"web", "--listen", "bad_host:80"},
		{"web", "--listen", "[fe80::1%eth0]:80"},
		{"web", "--allow-host", "host:80"},
		{"web", "--allow-host", ""},
		{"web", "--allow-host=ok.example", "--allow-host=bad_host"},
		{"web", "--listen", "8080"},
		{"web", "--listen", "localhost"},
		{"web", "--listen=127.0.0.1:0", "--listen=127.0.0.1:1", "extra"},
		{"web", "extra"},
		{"web", "--unknown"},
		{"web", "--no-open=maybe"},
	}
	for _, args := range cases {
		code, stdout, stderr := runTree(t, args...)
		if code != 2 {
			t.Errorf("kander %s: exit = %d, want 2 (stdout %q, stderr %q)", strings.Join(args, " "), code, stdout, stderr)
		}
		if stdout != "" {
			t.Errorf("kander %s: wrote stdout %q", strings.Join(args, " "), stdout)
		}
	}
}

func TestWebCommandJSONRefusalIsTheUsageErrorObject(t *testing.T) {
	code, stdout, stderr := runTree(t, "--json", "web")
	if code != 2 || stdout != "" || !strings.Contains(stderr, `"code":"usage"`) {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
}

func TestWebCommandRequiresProjectBinding(t *testing.T) {
	code, stdout, stderr := runTree(t, "web", "--no-open")
	if code != 1 || stdout != "" || stderr == "" {
		t.Fatalf("unbound exit = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
}

func TestWebCommandAcceptsNonLoopbackAddressesUpToTheProjectGate(t *testing.T) {
	for _, args := range [][]string{
		{"web", "--listen", "0.0.0.0:8080"},
		{"web", "--listen", "[::]:8080"},
		{"web", "--listen", ":8080"},
		{"web", "--listen", "192.168.1.5:80"},
		{"web", "--listen", "example.com:80"},
		{"web", "--listen", "0.0.0.0:0", "--allow-host", "box.example.ts.net", "--allow-host", "10.0.0.5"},
	} {
		code, stdout, stderr := runTree(t, args...)
		if code != 1 || stdout != "" || stderr == "" {
			t.Errorf("kander %s: exit = %d, want the unbound refusal 1 (stdout %q, stderr %q)", strings.Join(args, " "), code, stdout, stderr)
		}
	}
}

type reportedAddrListener struct {
	net.Listener
	addr net.Addr
}

func (l reportedAddrListener) Addr() net.Addr { return l.addr }

func useEnglishOutput(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLang, "")
	t.Setenv(config.EnvLangCLI, "")
	config.ApplyLanguageArgument([]string{"--lang", "en"})
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
}

func TestServeOnNonLoopbackAddressWarnsAndDoesNotOpenTheBrowser(t *testing.T) {
	useEnglishOutput(t)
	prev := interfaceAddrs
	interfaceAddrs = func() ([]net.Addr, error) {
		return []net.Addr{
			&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
			&net.IPNet{IP: net.ParseIP("192.168.1.10"), Mask: net.CIDRMask(24, 32)},
			&net.IPNet{IP: net.ParseIP("fe80::1"), Mask: net.CIDRMask(64, 128)},
			&net.IPNet{IP: net.ParseIP("2001:db8::5"), Mask: net.CIDRMask(64, 128)},
		}, nil
	}
	t.Cleanup(func() { interfaceAddrs = prev })
	inner, err := newLoopbackListener()
	if err != nil {
		t.Fatal(err)
	}
	port := netip.MustParseAddrPort(inner.Addr().String()).Port()
	listener := reportedAddrListener{Listener: inner, addr: &net.TCPAddr{IP: net.IPv4zero, Port: int(port)}}
	ctx, cancel := context.WithCancel(context.Background())
	var out, errOut lockedBuffer
	opened := make(chan string, 1)
	done := make(chan int, 1)
	go func() {
		done <- serve(ctx, listener, []string{"box.example.ts.net"}, newFakeBackend(), "en", &out, &errOut, func(target string, _ func(error)) error { opened <- target; return nil })
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(errOut.String(), "not a loopback address") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	var urls []string
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "http://") {
			urls = append(urls, line)
		}
	}
	portText := strconv.Itoa(int(port))
	want := []string{"192.168.1.10:" + portText, "127.0.0.1:" + portText, "box.example.ts.net:" + portText}
	if len(urls) != len(want) {
		cancel()
		<-done
		t.Fatalf("urls = %v, want hosts %v (stdout %q)", urls, want, out.String())
	}
	for i, host := range want {
		if !strings.HasPrefix(urls[i], "http://"+host+"/?token=") {
			t.Errorf("url %d = %q, want host %s", i, urls[i], host)
		}
	}
	for _, text := range []string{"0.0.0.0:" + portText, "public server", "Tailscale network", "plain HTTP"} {
		if !strings.Contains(errOut.String(), text) {
			t.Errorf("stderr %q does not mention %q", errOut.String(), text)
		}
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, _ := http.NewRequest(http.MethodGet, "http://"+inner.Addr().String()+strings.TrimPrefix(urls[0], "http://"+want[0]), nil)
	request.Host = want[0]
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusSeeOther {
		t.Errorf("LAN host handshake status = %d", response.StatusCode)
	}
	request, _ = http.NewRequest(http.MethodGet, "http://"+inner.Addr().String()+"/", nil)
	request.Host = "evil.example:" + portText
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Errorf("rebinding host status = %d, want 403", response.StatusCode)
	}
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("serve exit = %d", code)
	}
	select {
	case target := <-opened:
		t.Fatalf("browser opened %q for a non-loopback listener", target)
	default:
	}
}

func TestLaunchHostsOfIPv6UnspecifiedAddressIncludeBothFamilies(t *testing.T) {
	prev := interfaceAddrs
	interfaceAddrs = func() ([]net.Addr, error) {
		return []net.Addr{
			&net.IPNet{IP: net.ParseIP("::1"), Mask: net.CIDRMask(128, 128)},
			&net.IPNet{IP: net.ParseIP("10.0.0.2"), Mask: net.CIDRMask(8, 32)},
			&net.IPNet{IP: net.ParseIP("2001:db8::5"), Mask: net.CIDRMask(64, 128)},
			&net.IPNet{IP: net.ParseIP("169.254.1.1"), Mask: net.CIDRMask(16, 32)},
			&net.IPNet{IP: net.ParseIP("fe80::2"), Mask: net.CIDRMask(64, 128)},
		}, nil
	}
	t.Cleanup(func() { interfaceAddrs = prev })
	got := launchHosts(netip.MustParseAddrPort("[::]:7000"), nil)
	want := []string{"10.0.0.2:7000", "[2001:db8::5]:7000", "169.254.1.1:7000", "[::1]:7000"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("launchHosts = %v, want %v", got, want)
	}
	interfaceAddrs = func() ([]net.Addr, error) { return nil, os.ErrPermission }
	if got := launchHosts(netip.MustParseAddrPort("0.0.0.0:7000"), nil); strings.Join(got, ",") != "127.0.0.1:7000" {
		t.Fatalf("fallback launchHosts = %v", got)
	}
	if got := launchHosts(netip.MustParseAddrPort("192.168.1.10:7000"), []string{"myhost", "192.168.1.10"}); strings.Join(got, ",") != "192.168.1.10:7000,myhost:7000" {
		t.Fatalf("specific launchHosts = %v", got)
	}
}

func TestWebCommandIsRegisteredWithProjectGateAndStreaming(t *testing.T) {
	c := NewCommand()
	if !command.ProjectRequired(c) {
		t.Fatal("web does not require a project binding")
	}
	for _, name := range []string{"listen", "no-open"} {
		if c.Flags().Lookup(name) == nil {
			t.Errorf("flag --%s is missing", name)
		}
	}
	if c.Flags().Lookup("listen").DefValue != defaultListen {
		t.Fatalf("default listen = %q", c.Flags().Lookup("listen").DefValue)
	}
	if !cli.NewRoot().HasSubCommands() {
		t.Fatal("empty tree")
	}
	found := false
	for _, sub := range cli.NewRoot().Commands() {
		found = found || sub.Name() == "web"
	}
	if !found {
		t.Fatal("web is not in the command tree")
	}
}

func TestServeRunsOneSessionAndStopsOnCancel(t *testing.T) {
	backend := newFakeBackend()
	listener, err := newLoopbackListener()
	if err != nil {
		t.Fatal(err)
	}
	reader, writer := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opened := make(chan string, 1)
	done := make(chan int, 1)
	go func() {
		done <- serve(ctx, listener, nil, backend, "en", writer, io.Discard, func(target string, _ func(error)) error { opened <- target; return nil })
		writer.Close()
	}()
	lines := bufio.NewScanner(reader)
	var launchURL string
	for lines.Scan() {
		if strings.HasPrefix(lines.Text(), "http://") {
			launchURL = lines.Text()
			break
		}
	}
	if launchURL == "" {
		t.Fatal("no launch URL printed")
	}
	go io.Copy(io.Discard, reader)
	if got := <-opened; got != launchURL {
		t.Fatalf("browser opened %q, printed %q", got, launchURL)
	}
	bound := netip.MustParseAddrPort(listener.Addr().String())
	if !bound.Addr().IsLoopback() || !strings.HasPrefix(launchURL, "http://"+listener.Addr().String()+"/?token=") {
		t.Fatalf("launch URL %q does not name the loopback listener %s", launchURL, listener.Addr())
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Get(launchURL)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("handshake status = %d", response.StatusCode)
	}
	meta, err := client.Get("http://" + listener.Addr().String() + "/api/meta")
	if err != nil {
		t.Fatal(err)
	}
	meta.Body.Close()
	if meta.StatusCode != http.StatusOK {
		t.Fatalf("meta status = %d", meta.StatusCode)
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("serve exit = %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop after cancellation")
	}
	if _, err := client.Get("http://" + listener.Addr().String() + "/api/meta"); err == nil {
		t.Fatal("the listener still answers after shutdown")
	}
}

type lockedBuffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *lockedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(data)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

func TestServeReportsOpenFailureWithoutFailing(t *testing.T) {
	listener, err := newLoopbackListener()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var errOut lockedBuffer
	done := make(chan int, 1)
	go func() {
		done <- serve(ctx, listener, nil, newFakeBackend(), "en", io.Discard, &errOut, func(string, func(error)) error { return os.ErrNotExist })
	}()
	deadline := time.Now().Add(5 * time.Second)
	for errOut.String() == "" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if code := <-done; code != 0 || !strings.Contains(errOut.String(), os.ErrNotExist.Error()) {
		t.Fatalf("exit = %d, stderr = %q", code, errOut.String())
	}
}

func TestHelperOpenBrowserFail(t *testing.T) {
	if os.Getenv("KANDER_WEB_HELPER_FAIL") != "1" {
		return
	}
	os.Exit(3)
}

func TestServeReportsAsyncOpenFailureWithoutFailing(t *testing.T) {
	prev := browserCommand
	browserCommand = func(string) (*exec.Cmd, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperOpenBrowserFail$")
		cmd.Env = append(os.Environ(), "KANDER_WEB_HELPER_FAIL=1")
		return cmd, nil
	}
	t.Cleanup(func() { browserCommand = prev })

	listener, err := newLoopbackListener()
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	var errOut lockedBuffer
	done := make(chan int, 1)
	go func() {
		done <- serve(ctx, listener, nil, newFakeBackend(), "en", io.Discard, &errOut, openBrowser)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(errOut.String(), "exit status 3") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(errOut.String(), "exit status 3") {
		cancel()
		<-done
		t.Fatalf("stderr = %q, want async exit status 3 warning", errOut.String())
	}
	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		cancel()
		<-done
		t.Fatalf("server stopped after browser open failure: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		cancel()
		<-done
		t.Fatalf("server status = %d, want 401", resp.StatusCode)
	}
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, errOut.String())
	}
}

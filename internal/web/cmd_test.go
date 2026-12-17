package web

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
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
		{"web", "--listen", "0.0.0.0:8080"},
		{"web", "--listen", "[::]:8080"},
		{"web", "--listen", "192.168.1.5:80"},
		{"web", "--listen", "example.com:80"},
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
		done <- serve(ctx, listener, backend, "en", writer, io.Discard, func(target string, _ func(error)) error { opened <- target; return nil })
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
		done <- serve(ctx, listener, newFakeBackend(), "en", io.Discard, &errOut, func(string, func(error)) error { return os.ErrNotExist })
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
		done <- serve(ctx, listener, newFakeBackend(), "en", io.Discard, &errOut, openBrowser)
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

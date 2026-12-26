//go:build linux

package tui

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

func TestWhatsNewAfterImportDismissAndManualOpenOnPTY(t *testing.T) {
	bin := buildKander(t)
	home, env := isolatedHome(t)
	writeCompleteConfig(t, env)

	store, err := server.Open(server.Options{Version: version.String(), DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = store.Close() })
	httpServer := httptest.NewServer(store.Handler())
	t.Cleanup(httpServer.Close)

	cfgPath := configPathFromEnv(t, env)
	editJSONFile(t, cfgPath, func(raw map[string]any) {
		raw["server"] = map[string]string{"url": httpServer.URL}
	})
	clientHome := filepath.Join(home, ".local", "share", "kander", "client")
	testassert.NoErr(t, remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.InstalledVersion = "2.0.0"
		return nil
	}))

	projectDir := filepath.Join(t.TempDir(), "pty-whatsnew-demo")
	createV1PTYBoard(t, filepath.Join(projectDir, "kanban"), "20261225-whatsnew-pty-card-task", "WhatsNew PTY Card")

	var ptyEnv []string
	for _, kv := range env {
		if strings.HasPrefix(kv, board.EnvBoardDir+"=") {
			continue
		}
		ptyEnv = append(ptyEnv, kv)
	}

	first := startPTYAt(t, projectDir, bin, ptyEnv, "--lang", "en")
	first.mustWaitForPlain("Unimported 1.x board found", 12*time.Second, "import confirm dialog did not open")
	first.send("y")
	first.mustWaitForPlain("1.x board imported", 15*time.Second, "import completion dialog did not appear")
	first.send("\r")
	first.mustWaitForPlain("What's new in Kander 2.0", 10*time.Second, "What's new dialog did not open after closing import completion")
	first.mustWaitForPlain("x don't show again", 5*time.Second, "dismiss hint missing from What's new dialog")
	first.send("x")
	waitWhatsNewDismissed(t, clientHome)
	first.mustWaitForPlain("Task Board · pty-whatsnew-demo", 10*time.Second, "board did not appear after dismissing What's new")
	first.mustWaitForPlain("WhatsNew PTY Card", 10*time.Second, "imported card not visible on board")
	first.send("q")
	testassert.NoErr(t, first.waitExit(8*time.Second))

	rec, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	testassert.Eq(t, rec.WhatsNewDismissed, whatsNewVersion)

	second := startPTYAt(t, projectDir, bin, ptyEnv, "--lang", "en")
	second.mustWaitForPlain("Task Board · pty-whatsnew-demo", 12*time.Second, "reopened board did not show project")
	second.mustWaitForPlain("WhatsNew PTY Card", 10*time.Second, "reopened board did not show card")
	time.Sleep(500 * time.Millisecond)
	testassert.NotContains(t, second.text(), "What's new in Kander 2.0", "dismissed What's new must not auto-open on reopen")

	second.send("w")
	second.mustWaitForPlain("What's new in Kander 2.0", 8*time.Second, "pressing w must open What's new even after dismiss")
	second.send("\x1b")
	time.Sleep(200 * time.Millisecond)
	second.send("q")
	testassert.NoErr(t, second.waitExit(8*time.Second))
}

func buildKanderWithVersion(t *testing.T, targetPath, ver string) string {
	t.Helper()
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(targetPath), 0o755))
	ldflags := installtest.HideHostHomebrewLDFlags + " -X github.com/dualface/kander/v2/internal/version.Version=" + ver
	build := exec.Command("go", "build", "-ldflags", ldflags, "-o", targetPath, "./cmd/kander")
	build.Dir = moduleRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return targetPath
}

func TestWhatsNewAfterPre2UpgradeDismissOnPTY(t *testing.T) {
	home, env := isolatedHome(t)
	writeCompleteConfig(t, env)
	bin := buildKanderWithVersion(t, filepath.Join(home, ".local", "bin", "kander"), "2.0.0-rc.6")

	store, err := server.Open(server.Options{Version: "2.0.0-rc.6", DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = store.Close() })
	httpServer := httptest.NewServer(store.Handler())
	t.Cleanup(httpServer.Close)

	conn, err := client.New(httpServer.URL, "pty-prerelease-test")
	testassert.NoErr(t, err)
	_, err = conn.Register(t.Context(), "pty-prerelease-upgrade", "")
	testassert.NoErr(t, err)

	cfgPath := configPathFromEnv(t, env)
	editJSONFile(t, cfgPath, func(raw map[string]any) {
		raw["server"] = map[string]string{"url": httpServer.URL}
		raw["project"] = map[string]string{"name": "pty-prerelease-upgrade"}
	})
	clientHome := filepath.Join(home, ".local", "share", "kander", "client")
	testassert.NoErr(t, remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.Version = "2.0.0-rc.5"
		r.InstalledVersion = "2.0.0-rc.6"
		return nil
	}))

	refresh := exec.Command(bin, "config", "--json", "--brief")
	refresh.Env = env
	if out, err := refresh.CombinedOutput(); err != nil {
		t.Fatalf("config refresh: %v\n%s", err, out)
	}
	rec, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	testassert.Eq(t, rec.Version, "2.0.0-rc.6")
	testassert.Eq(t, rec.UpgradedFrom, "2.0.0-rc.5")

	projectDir := filepath.Join(t.TempDir(), "pty-prerelease-upgrade")
	testassert.NoErr(t, os.MkdirAll(projectDir, 0o755))

	var ptyEnv []string
	for _, kv := range env {
		if strings.HasPrefix(kv, board.EnvBoardDir+"=") {
			continue
		}
		ptyEnv = append(ptyEnv, kv)
	}
	ptyEnv = append(ptyEnv, "KANDER_CLIENT_HOME="+clientHome)

	first := startPTYAt(t, projectDir, bin, ptyEnv, "--lang", "en")
	first.mustWaitForPlain("What's new in Kander 2.0", 12*time.Second, "What's new dialog did not auto-open after rc.5 -> rc.6 upgrade")
	first.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	first.send("q")
	testassert.NoErr(t, first.waitExit(8*time.Second))

	second := startPTYAt(t, projectDir, bin, ptyEnv, "--lang", "en")
	second.mustWaitForPlain("What's new in Kander 2.0", 12*time.Second, "What's new dialog must still auto-open after Esc close")
	second.send("x")
	waitWhatsNewDismissed(t, clientHome)
	second.send("q")
	testassert.NoErr(t, second.waitExit(8*time.Second))

	rec, err = remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	testassert.Eq(t, rec.WhatsNewDismissed, whatsNewVersion)

	third := startPTYAt(t, projectDir, bin, ptyEnv, "--lang", "en")
	third.mustWaitForPlain("Task Board", 12*time.Second, "reopened board did not render")
	time.Sleep(500 * time.Millisecond)
	testassert.NotContains(t, third.text(), "What's new in Kander 2.0", "dismissed What's new must not auto-open on reopen")
	third.send("q")
	testassert.NoErr(t, third.waitExit(8*time.Second))
}

func waitWhatsNewDismissed(t *testing.T, clientHome string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var lastVal string
	var lastErr error
	for {
		rec, err := remote.ReadHostRecord(clientHome)
		if err == nil && rec.WhatsNewDismissed == whatsNewVersion {
			return
		}
		lastVal = rec.WhatsNewDismissed
		lastErr = err
		if time.Now().After(deadline) {
			if lastErr != nil {
				t.Fatalf("timed out waiting for whats_new_dismissed=%q: last error: %v", whatsNewVersion, lastErr)
			}
			t.Fatalf("timed out waiting for whats_new_dismissed=%q: got %q", whatsNewVersion, lastVal)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

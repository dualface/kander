//go:build linux

package tui

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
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

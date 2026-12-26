//go:build linux

package tui

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func TestImportPromptOpenAndSkipOnPTY(t *testing.T) {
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

	projectDir := filepath.Join(t.TempDir(), "legacy-demo")
	createV1PTYBoard(t, filepath.Join(projectDir, "kanban"), "20261225-smoke-card-task", "Smoke V1 Card")

	var ptyEnv []string
	for _, kv := range env {
		if strings.HasPrefix(kv, board.EnvBoardDir+"=") {
			continue
		}
		ptyEnv = append(ptyEnv, kv)
	}

	session := startPTYAt(t, projectDir, bin, ptyEnv, "--lang", "en")
	session.mustWaitForPlain("Unimported 1.x board found", 12*time.Second, "import confirm dialog did not open")
	session.mustWaitForPlain("legacy-demo", 5*time.Second, "project name missing from import confirm dialog")
	session.mustWaitForPlain("y: import", 5*time.Second, "import key hint missing")
	testassert.NotContains(t, session.text(), "Welcome to Kander", "welcome overlay must be suppressed")

	session.send("n")
	testassert.NoErr(t, session.waitExit(8*time.Second))
	out := session.text()
	testassert.Contains(t, out, "kander migrate --from")
	testassert.Contains(t, out, projectDir)
	testassert.NotContains(t, out, "panic:")
}

func TestImportPromptAcceptAndReopenOnPTY(t *testing.T) {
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

	projectDir := filepath.Join(t.TempDir(), "pty-accept-demo")
	createV1PTYBoard(t, filepath.Join(projectDir, "kanban"), "20261225-imported-pty-card-task", "Imported PTY Card")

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
	first.mustWaitForPlain("Imported 1 task(s)", 5*time.Second, "imported count missing")
	first.send("\r")
	first.mustWaitForPlain("What's new in Kander 2.0", 10*time.Second, "What's new dialog did not open after import completion")
	first.send("x")
	waitWhatsNewDismissed(t, clientHome)
	first.mustWaitForPlain("Task Board · pty-accept-demo", 10*time.Second, "header did not update to imported project name")
	first.mustWaitForPlain("Imported PTY Card", 10*time.Second, "imported card not visible on board")
	first.send("q")
	testassert.NoErr(t, first.waitExit(8*time.Second))

	cfgData := testkit.ReadJSON[config.Config](t, filepath.Join(projectDir, config.OverlayFilename))
	testassert.Eq(t, cfgData.Project.Name, "pty-accept-demo")

	second := startPTYAt(t, projectDir, bin, ptyEnv, "--lang", "en")
	second.mustWaitForPlain("Task Board · pty-accept-demo", 12*time.Second, "reopened board did not show project")
	second.mustWaitForPlain("Imported PTY Card", 10*time.Second, "reopened board did not show card")
	time.Sleep(500 * time.Millisecond)
	testassert.NotContains(t, second.text(), "Unimported 1.x board found", "reopening already-imported project must not prompt again")
	second.send("q")
	testassert.NoErr(t, second.waitExit(8*time.Second))
}

func createV1PTYBoard(t *testing.T, kanbanDir, taskID, title string) {
	t.Helper()
	for _, state := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(kanbanDir, state), 0o755))
	}
	cardDir := filepath.Join(kanbanDir, "backlog", taskID)
	testassert.NoErr(t, os.MkdirAll(cardDir, 0o755))
	spec := "# " + title + "\n\n- TYPE: Feature\n- SIZE: small\n- LANGUAGE: en\n- CREATED_AT: 2026-12-25 10:00\n\n## GOAL\n\nSmoke test card.\n"
	testassert.NoErr(t, os.WriteFile(filepath.Join(cardDir, "spec.md"), []byte(spec), 0o644))
}

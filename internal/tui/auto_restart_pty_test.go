//go:build linux

package tui

import (
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestAutoRestartInPlaceOnPTY(t *testing.T) {
	home, baseEnv := isolatedHome(t)
	writeCompleteConfigTheme(t, baseEnv, "auto")

	binDir := filepath.Join(home, ".local", "bin")
	globalBin := filepath.Join(binDir, "kander")
	stagingDir := t.TempDir()
	oldBin := buildKanderWithVersion(t, filepath.Join(stagingDir, "kander-2.1.0"), "2.1.0")
	newBin := buildKanderWithVersion(t, filepath.Join(stagingDir, "kander-2.1.1"), "2.1.1")

	testassert.NoErr(t, os.MkdirAll(binDir, 0o755))
	oldBytes, err := os.ReadFile(oldBin)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(globalBin, oldBytes, 0o755))
	oldStat, err := os.Stat(globalBin)
	testassert.NoErr(t, err)

	store, err := server.Open(server.Options{Version: "2.1.0", DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = store.Close() })
	httpServer := httptest.NewServer(store.Handler())
	t.Cleanup(httpServer.Close)

	conn, err := client.New(httpServer.URL, "pty-auto-restart")
	testassert.NoErr(t, err)
	projInfo, err := conn.Register(t.Context(), "pty-auto-restart", "")
	testassert.NoErr(t, err)
	proj := conn.Project(projInfo.ID)

	firstTask, err := proj.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "first-card", Title: "Alpha First Card", Language: "en"})
	testassert.NoErr(t, err)
	_, err = proj.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "second-card", Title: "Beta Second Card", Language: "en"})
	testassert.NoErr(t, err)

	cfgPath := configPathFromEnv(t, baseEnv)
	editJSONFile(t, cfgPath, func(raw map[string]any) {
		raw["server"] = map[string]string{"url": httpServer.URL}
		raw["project"] = map[string]string{"name": "pty-auto-restart"}
	})

	clientHome := filepath.Join(home, ".local", "share", "kander", "client")
	testassert.NoErr(t, remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.Version = "2.1.0"
		r.InstalledVersion = "2.1.0"
		r.WhatsNewDismissed = whatsNewVersion
		return nil
	}))

	projectDir := filepath.Join(t.TempDir(), "pty-auto-restart")
	testassert.NoErr(t, os.MkdirAll(projectDir, 0o755))

	cleanEnv := childEnvWithoutKander(t, baseEnv)
	ptyEnv := make([]string, 0, len(cleanEnv)+2)
	for _, item := range cleanEnv {
		if strings.HasPrefix(item, board.EnvBoardDir+"=") {
			continue
		}
		if pathVal, ok := strings.CutPrefix(item, "PATH="); ok {
			ptyEnv = append(ptyEnv, "PATH="+binDir+string(os.PathListSeparator)+pathVal)
			continue
		}
		ptyEnv = append(ptyEnv, item)
	}
	ptyEnv = append(ptyEnv, "KANDER_CLIENT_HOME="+clientHome, "COLORTERM=truecolor")

	session := startPTYAtReply(t, projectDir, globalBin, ptyEnv, "\x1b]11;rgb:0000/0000/0000\x1b\\", "--lang", "en")
	origPID := session.cmd.Process.Pid
	session.mustWaitForPlain("Alpha First Card", 12*time.Second, "board did not render first card")
	session.mustWaitForPlain("Beta Second Card", 12*time.Second, "board did not render second card")

	session.send("j")
	time.Sleep(150 * time.Millisecond)
	session.send("c")
	session.mustWaitForPlain("Ctrl+S", 8*time.Second, "chat box did not open")
	const draftText = "preserve-restart-draft-42"
	session.send(draftText)
	session.mustWaitForPlain(draftText, 5*time.Second, "draft text did not appear in chat box")
	session.send("\x1b")
	time.Sleep(200 * time.Millisecond)

	newBytes, err := os.ReadFile(newBin)
	testassert.NoErr(t, err)
	tmpNew := filepath.Join(binDir, ".kander.new.tmp")
	testassert.NoErr(t, os.WriteFile(tmpNew, newBytes, 0o755))
	testassert.NoErr(t, os.Rename(tmpNew, globalBin))
	newStat, err := os.Stat(globalBin)
	testassert.NoErr(t, err)
	testassert.False(t, os.SameFile(oldStat, newStat), "replacement binary must be a new inode")

	lockFile, err := fs.OpenLockFile(clientHome, filepath.Join(clientHome, remote.WorkerLockName))
	testassert.NoErr(t, err)
	lock, err := fs.LockExclusive(lockFile)
	testassert.NoErr(t, err)
	t.Cleanup(func() {
		_ = lock.Unlock()
		_ = lockFile.Close()
	})
	testassert.NoErr(t, remote.WriteWorkerRecord(clientHome, remote.WorkerRecord{
		Version:    "2.1.1",
		PID:        os.Getpid(),
		Executable: globalBin,
		StartedAt:  time.Now().UTC(),
	}))

	beforeRestart := session.size()
	session.mustWaitFrom(beforeRestart, "Restarted to v2.1.1", true, 15*time.Second, "TUI did not auto-restart in place to v2.1.1")

	select {
	case err := <-session.done:
		t.Fatalf("PTY process exited unexpectedly instead of execing in place: %v", err)
	default:
	}
	testassert.Eq(t, session.cmd.Process.Pid, origPID, "auto-restart must keep the same PID")

	exeTarget, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", origPID))
	testassert.NoErr(t, err)
	procStat, err := os.Stat(exeTarget)
	testassert.NoErr(t, err)
	testassert.True(t, os.SameFile(procStat, newStat), "running process exe must now be the new binary")

	restartOut := ansi.Strip(session.textFrom(beforeRestart))
	testassert.NotContains(t, restartOut, "11;rgb:", "OSC 11 response leaked across restart")
	testassert.NotContains(t, restartOut, "rgb:0000", "OSC 11 rgb payload leaked across restart")

	entries, err := os.ReadDir(restartStateDir(clientHome))
	if err == nil {
		testassert.Eq(t, len(entries), 0, "restart state file must be deleted after consumption")
	}

	afterRestart := session.size()
	session.send("\r")
	session.mustWaitFrom(afterRestart, firstTask.TaskID, true, 8*time.Second, "selected non-first card was not preserved across restart")
	session.send("\x1b")
	time.Sleep(200 * time.Millisecond)

	beforeChat := session.size()
	session.send("c")
	session.mustWaitFrom(beforeChat, draftText, true, 8*time.Second, "chatDraft was not preserved across restart")

	session.send("\x1b")
	time.Sleep(200 * time.Millisecond)
	session.send("q")
	testassert.NoErr(t, session.waitExit(8*time.Second), "restarted TUI did not exit cleanly")
	_ = testkit.ReadFile(t, filepath.Join(clientHome, remote.WorkerRecordName))
}

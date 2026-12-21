package remote

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestAuthTerminalContextRoundTripPermissionsAndValidation(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)

	input := AuthTerminalContext{
		AuthID:    "sa-1234567890abcdef",
		Launcher:  "herdr-core",
		Env:       map[string]string{"HC_TERMINAL_ID": "t7", "HC_SOCKET": "/tmp/hc.sock"},
		Space:     "sp_main-1",
		CreatedAt: now,
	}
	testassert.NoErr(t, SaveAuthTerminalContext(home, input))

	path := filepath.Join(home, authTerminalsDir, input.AuthID+".json")
	info, err := os.Stat(path)
	testassert.NoErr(t, err)
	if runtime.GOOS != "windows" {
		testassert.Eq(t, info.Mode().Perm(), os.FileMode(0o600), "file mode=%o", info.Mode().Perm())
		dirInfo, err := os.Stat(filepath.Dir(path))
		testassert.NoErr(t, err)
		testassert.Eq(t, dirInfo.Mode().Perm(), os.FileMode(0o700), "dir mode=%o", dirInfo.Mode().Perm())
	}

	loaded, ok := LoadAuthTerminalContext(home, input.AuthID)
	testassert.True(t, ok)
	testassert.Eq(t, loaded.Schema, authTerminalSchema)
	testassert.Eq(t, loaded.AuthID, input.AuthID)
	testassert.Eq(t, loaded.Launcher, input.Launcher)
	testassert.DeepEq(t, loaded.Env, input.Env)
	testassert.Eq(t, loaded.Space, input.Space)
	testassert.True(t, loaded.CreatedAt.Equal(now))

	testassert.NoErr(t, DeleteAuthTerminalContext(home, input.AuthID))
	_, ok = LoadAuthTerminalContext(home, input.AuthID)
	testassert.False(t, ok)
	testassert.NoErr(t, DeleteAuthTerminalContext(home, input.AuthID))

	badSaves := []AuthTerminalContext{
		{AuthID: "../escape", Launcher: "tmux"},
		{AuthID: "", Launcher: "tmux"},
		{AuthID: "sa-bad1", Launcher: "BAD_NAME"},
		{AuthID: "sa-bad2", Launcher: "tmux", Space: "bad space"},
		{AuthID: "sa-bad3", Launcher: "tmux", Env: map[string]string{"BAD-KEY": "1"}},
		{AuthID: "sa-bad4", Launcher: "tmux", Env: map[string]string{"TMUX": "bad\x00val"}},
		{AuthID: "sa-bad5", Launcher: "tmux", Env: map[string]string{"TMUX": strings.Repeat("x", maxAuthTerminalBytes)}},
	}
	for _, tc := range badSaves {
		testassert.Err(t, SaveAuthTerminalContext(home, tc))
	}
}

func TestLoadAuthTerminalContextRejectsUnsafeAndCorruptFiles(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, authTerminalsDir)
	testassert.NoErr(t, os.MkdirAll(dir, 0o700))

	_, ok := LoadAuthTerminalContext(home, "sa-missing")
	testassert.False(t, ok)

	_, ok = LoadAuthTerminalContext(home, "../escape")
	testassert.False(t, ok)

	corruptCases := map[string]string{
		"sa-malformed":  "{not-json",
		"sa-trailing":   `{"schema":1,"auth_id":"sa-trailing","launcher":"tmux","created_at":"2026-12-22T00:00:00Z"} extra`,
		"sa-unknownfld": `{"schema":1,"auth_id":"sa-unknownfld","launcher":"tmux","extra":1,"created_at":"2026-12-22T00:00:00Z"}`,
		"sa-badschema":  `{"schema":9,"auth_id":"sa-badschema","launcher":"tmux","created_at":"2026-12-22T00:00:00Z"}`,
		"sa-mismatch":   `{"schema":1,"auth_id":"sa-other","launcher":"tmux","created_at":"2026-12-22T00:00:00Z"}`,
		"sa-badspace":   `{"schema":1,"auth_id":"sa-badspace","launcher":"herdr-core","space":"bad space","created_at":"2026-12-22T00:00:00Z"}`,
		"sa-oversized":  `{"schema":1,"auth_id":"sa-oversized","launcher":"tmux","env":{"TMUX":"` + strings.Repeat("a", maxAuthTerminalBytes) + `"},"created_at":"2026-12-22T00:00:00Z"}`,
	}
	for id, body := range corruptCases {
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, id+".json"), []byte(body), 0o600))
		_, ok := LoadAuthTerminalContext(home, id)
		testassert.False(t, ok, "expected %s to be rejected", id)
	}

	if runtime.GOOS != "windows" {
		target := filepath.Join(t.TempDir(), "target.json")
		testassert.NoErr(t, os.WriteFile(target, []byte(`{"schema":1,"auth_id":"sa-symlink","launcher":"tmux","created_at":"2026-12-22T00:00:00Z"}`), 0o600))
		testassert.NoErr(t, os.Symlink(target, filepath.Join(dir, "sa-symlink.json")))
		_, ok := LoadAuthTerminalContext(home, "sa-symlink")
		testassert.False(t, ok, "symlink must be rejected")

		if os.Geteuid() != 0 {
			unreadable := filepath.Join(dir, "sa-unreadable.json")
			testassert.NoErr(t, os.WriteFile(unreadable, []byte(`{"schema":1,"auth_id":"sa-unreadable","launcher":"tmux","created_at":"2026-12-22T00:00:00Z"}`), 0o000))
			t.Cleanup(func() { _ = os.Chmod(unreadable, 0o600) })
			_, ok := LoadAuthTerminalContext(home, "sa-unreadable")
			testassert.False(t, ok, "unreadable file must be safely ignored")
		}
	}
}

func TestPruneAndGCAuthTerminalContexts(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	testassert.NoErr(t, PruneAuthTerminalContexts(home, now, 7*24*time.Hour))

	oldCtx := AuthTerminalContext{
		AuthID:    "sa-old1",
		Launcher:  "tmux",
		Env:       map[string]string{"TMUX": "/tmp/t,1,0", "TMUX_PANE": "%1"},
		CreatedAt: now.Add(-10 * 24 * time.Hour),
	}
	freshCtx := AuthTerminalContext{
		AuthID:    "sa-fresh1",
		Launcher:  "herdr-core",
		Env:       map[string]string{"HC_TERMINAL_ID": "t1"},
		CreatedAt: now.Add(-2 * 24 * time.Hour),
	}
	testassert.NoErr(t, SaveAuthTerminalContext(home, oldCtx))
	testassert.NoErr(t, SaveAuthTerminalContext(home, freshCtx))

	var dry GCCategory
	collectAuthTerminals(home, now, 7*24*time.Hour, true, &dry, nil)
	testassert.Eq(t, dry.Count, 1)
	testassert.True(t, dry.Bytes > 0)
	_, ok := LoadAuthTerminalContext(home, oldCtx.AuthID)
	testassert.True(t, ok, "dry run must not delete")

	var applied GCCategory
	collectAuthTerminals(home, now, 7*24*time.Hour, false, &applied, nil)
	testassert.Eq(t, applied.Count, 1)
	testassert.Eq(t, applied.Bytes, dry.Bytes)
	_, ok = LoadAuthTerminalContext(home, oldCtx.AuthID)
	testassert.False(t, ok, "expired entry must be deleted")
	_, ok = LoadAuthTerminalContext(home, freshCtx.AuthID)
	testassert.True(t, ok, "fresh entry must be kept")

	testassert.NoErr(t, SaveAuthTerminalContext(home, oldCtx))
	testassert.NoErr(t, PruneAuthTerminalContexts(home, now, 7*24*time.Hour))
	_, ok = LoadAuthTerminalContext(home, oldCtx.AuthID)
	testassert.False(t, ok)
	_, ok = LoadAuthTerminalContext(home, freshCtx.AuthID)
	testassert.True(t, ok)
}

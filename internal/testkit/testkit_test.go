package testkit_test

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestIsolatedHomeSetsAndClearsEnv(t *testing.T) {
	t.Setenv("KANDER_CONFIG", "/ambient/config.json")
	t.Setenv("KANDER_EXECUTION_ID", "exec-ambient")
	t.Setenv("KANDER_COORDINATOR_EXECUTION_ID", "coord-ambient")
	t.Setenv("KANDER_START_ORDER", "order-ambient")

	var home string
	t.Run("isolated", func(t *testing.T) {
		home = testkit.IsolatedHome(t)
		testassert.Eq(t, os.Getenv("HOME"), home)
		testassert.Eq(t, os.Getenv("USERPROFILE"), home)
		testassert.Eq(t, os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))
		testassert.Eq(t, os.Getenv("XDG_DATA_HOME"), filepath.Join(home, ".local", "share"))
		testassert.Eq(t, os.Getenv("XDG_STATE_HOME"), filepath.Join(home, ".local", "state"))
		testassert.Eq(t, os.Getenv("XDG_CACHE_HOME"), filepath.Join(home, ".cache"))
		testassert.Eq(t, os.Getenv("KANDER_CLIENT_HOME"), filepath.Join(home, ".local", "share", "kander", "client"))
		testassert.Eq(t, os.Getenv("APPDATA"), filepath.Join(home, "AppData", "Roaming"))
		testassert.Eq(t, os.Getenv("LOCALAPPDATA"), filepath.Join(home, "AppData", "Local"))
		for _, cleared := range []string{
			"KANDER_CONFIG",
			"KANDER_EXECUTION_ID",
			"KANDER_COORDINATOR_EXECUTION_ID",
			"KANDER_START_ORDER",
		} {
			_, ok := os.LookupEnv(cleared)
			testassert.False(t, ok, "%s should be unset", cleared)
		}
	})

	testassert.Eq(t, os.Getenv("KANDER_CONFIG"), "/ambient/config.json")
	testassert.Eq(t, os.Getenv("KANDER_EXECUTION_ID"), "exec-ambient")
	testassert.Eq(t, os.Getenv("KANDER_COORDINATOR_EXECUTION_ID"), "coord-ambient")
	testassert.Eq(t, os.Getenv("KANDER_START_ORDER"), "order-ambient")
}

func TestFileAndConfigHelpers(t *testing.T) {
	root := t.TempDir()

	filePath := filepath.Join(root, "sub", "note.txt")
	testkit.WriteFile(t, filePath, "hello")
	testassert.Eq(t, testkit.ReadFile(t, filePath), "hello")

	jsonPath := filepath.Join(root, "sub", "data.json")
	testkit.WriteJSON(t, jsonPath, map[string]int{"count": 3})
	parsed := testkit.ReadJSON[map[string]int](t, jsonPath)
	testassert.Eq(t, parsed["count"], 3)
	testassert.Contains(t, string(testkit.MarshalJSON(t, parsed)), `"count":3`)

	cfgPath := filepath.Join(root, "cfg", "config.json")
	testkit.WriteConfig(t, cfgPath, map[string]any{"language": "en"}, testkit.SetConfigEnv())
	testassert.Eq(t, os.Getenv("KANDER_CONFIG"), cfgPath)
	testassert.Contains(t, testkit.ReadFile(t, cfgPath), `"language": "en"`)

	rawPath := filepath.Join(root, "cfg", "raw.json")
	testkit.WriteConfig(t, rawPath, `{"raw":true}`)
	testassert.Eq(t, testkit.ReadFile(t, rawPath), `{"raw":true}`)
}

func TestWriteExecutable(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\necho ok\n"
	if runtime.GOOS == "windows" {
		script = "@echo ok\r\n"
	}
	exe := testkit.WriteExecutable(t, dir, "hello", script)
	out, err := exec.CommandContext(t.Context(), exe).CombinedOutput()
	testassert.NoErr(t, err)
	testassert.Contains(t, string(out), "ok")
}

func TestInitGitRepoAndRunGit(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		repo := testkit.InitGitRepo(t)
		testassert.Eq(t, testkit.RunGit(t, repo, "symbolic-ref", "--short", "HEAD"), "main")
	})

	t.Run("initial_commit_custom_branch", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "custom")
		repo := testkit.InitGitRepo(t, testkit.WithDir(dir), testkit.WithBranch("feature/demo"), testkit.WithInitialCommit())
		testassert.Eq(t, repo, dir)
		testassert.Eq(t, testkit.RunGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD"), "feature/demo")
		testassert.Eq(t, testkit.RunGit(t, repo, "log", "-1", "--pretty=%s"), "init")
	})

	t.Run("files_and_commit", func(t *testing.T) {
		repo := testkit.InitGitRepo(t,
			testkit.WithBranch("v2"),
			testkit.WithFiles(map[string]string{"dir/a.txt": "alpha\n"}),
			testkit.WithInitialCommit("seed files"),
		)
		testassert.Eq(t, testkit.RunGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD"), "v2")
		testassert.Eq(t, testkit.RunGit(t, repo, "log", "-1", "--pretty=%s"), "seed files")
		testassert.Eq(t, testkit.ReadFile(t, filepath.Join(repo, "dir", "a.txt")), "alpha\n")
	})

	t.Run("bare", func(t *testing.T) {
		repo := testkit.InitGitRepo(t, testkit.WithBare(), testkit.WithBranch("v2"))
		testassert.Eq(t, testkit.RunGit(t, repo, "rev-parse", "--is-bare-repository"), "true")
		testassert.Eq(t, testkit.RunGit(t, repo, "symbolic-ref", "--short", "HEAD"), "v2")
	})
}

func TestNewJSONServer(t *testing.T) {
	srv := testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	testassert.NoErr(t, err)
	resp, err := srv.Client().Do(req)
	testassert.NoErr(t, err)
	defer resp.Body.Close()

	testassert.Eq(t, resp.StatusCode, http.StatusOK)
	testassert.Eq(t, resp.Header.Get("Content-Type"), "application/json")
	body, err := io.ReadAll(resp.Body)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(body), `{"ok":true}`)
	got := testkit.UnmarshalJSON[map[string]bool](t, body)
	testassert.True(t, got["ok"])
	if runtime.GOOS != "windows" {
		testkit.SkipOnWindows(t, "posix only")
	}
}

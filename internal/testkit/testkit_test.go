package testkit_test

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

func TestGitEnvStripsHostConfigAndDates(t *testing.T) {
	base := []string{
		"KEEP_VAR=keep-val",
		"GIT_DIR=/tmp/dir",
		"GIT_WORK_TREE=/tmp/wt",
		"GIT_COMMON_DIR=/tmp/common",
		"GIT_INDEX_FILE=/tmp/index",
		"GIT_OBJECT_DIRECTORY=/tmp/obj",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=/tmp/alt",
		"GIT_NAMESPACE=ns",
		"GIT_TEMPLATE_DIR=/tmp/tpl",
		"GIT_CONFIG=/tmp/external.gitconfig",
		"GIT_CONFIG_GLOBAL=/tmp/global.gitconfig",
		"GIT_CONFIG_SYSTEM=/tmp/system.gitconfig",
		"GIT_CONFIG_NOSYSTEM=0",
		"GIT_CONFIG_PARAMETERS='user.name=Bad'",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=commit.gpgsign",
		"GIT_CONFIG_VALUE_0=true",
		"GIT_AUTHOR_NAME=Host Author",
		"GIT_AUTHOR_EMAIL=host@example.invalid",
		"GIT_AUTHOR_DATE=2001-02-03T04:05:06Z",
		"GIT_AUTHOR_IDENT=Host Author <host@example.invalid>",
		"GIT_COMMITTER_NAME=Host Committer",
		"GIT_COMMITTER_EMAIL=host@example.invalid",
		"GIT_COMMITTER_DATE=2002-03-04T05:06:07Z",
		"GIT_COMMITTER_IDENT=Host Committer <host@example.invalid>",
		"GIT_TERMINAL_PROMPT=1",
	}

	got := testkit.GitEnv(base)
	envMap := make(map[string]string, len(got))
	for _, kv := range got {
		k, v, ok := strings.Cut(kv, "=")
		testassert.True(t, ok, "malformed env entry %q", kv)
		testassert.NoKey(t, envMap, k, "duplicate env key %q", k)
		envMap[k] = v
	}

	testassert.Eq(t, envMap["KEEP_VAR"], "keep-val")
	for _, stripped := range []string{
		"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_NAMESPACE", "GIT_TEMPLATE_DIR",
		"GIT_CONFIG", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_PARAMETERS",
		"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0",
		"GIT_AUTHOR_DATE", "GIT_AUTHOR_IDENT",
		"GIT_COMMITTER_DATE", "GIT_COMMITTER_IDENT",
	} {
		testassert.NoKey(t, envMap, stripped)
	}
	testassert.Eq(t, envMap["GIT_CONFIG_GLOBAL"], os.DevNull)
	testassert.Eq(t, envMap["GIT_CONFIG_NOSYSTEM"], "1")
	testassert.Eq(t, envMap["GIT_TERMINAL_PROMPT"], "0")
	testassert.Eq(t, envMap["GIT_AUTHOR_NAME"], "Kander Test")
	testassert.Eq(t, envMap["GIT_AUTHOR_EMAIL"], "kander@example.com")
	testassert.Eq(t, envMap["GIT_COMMITTER_NAME"], "Kander Test")
	testassert.Eq(t, envMap["GIT_COMMITTER_EMAIL"], "kander@example.com")
}

func TestInitGitRepoAndRunGitIsolateExternalConfigAndDates(t *testing.T) {
	extCfg := filepath.Join(t.TempDir(), "external.gitconfig")
	testkit.WriteFile(t, extCfg, "[user]\n\tname = Host Original\n\temail = host@example.invalid\n[commit]\n\tgpgsign = true\n")
	beforeBytes, err := os.ReadFile(extCfg)
	testassert.NoErr(t, err)

	t.Setenv("GIT_CONFIG", extCfg)
	t.Setenv("GIT_AUTHOR_DATE", "2001-02-03T04:05:06Z")
	t.Setenv("GIT_COMMITTER_DATE", "2002-03-04T05:06:07Z")

	repo := testkit.InitGitRepo(t,
		testkit.WithFiles(map[string]string{"a.txt": "alpha\n"}),
		testkit.WithInitialCommit("seeded"),
	)
	testkit.RunGit(t, repo, "config", "core.autocrlf", "false")
	testkit.RunGit(t, repo, "commit", "--allow-empty", "-q", "-m", "follow-up")

	afterBytes, err := os.ReadFile(extCfg)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, afterBytes, beforeBytes, "external GIT_CONFIG bytes must remain unchanged")
	testassert.Eq(t, testkit.RunGit(t, repo, "config", "--file", filepath.Join(repo, ".git", "config"), "--get", "core.autocrlf"), "false")

	logOut := testkit.RunGit(t, repo, "log", "--format=%at|%ct|%aI|%cI")
	lines := strings.Split(logOut, "\n")
	testassert.Len(t, lines, 2)
	for _, line := range lines {
		testassert.NotContains(t, line, "981173106", "commit inherited GIT_AUTHOR_DATE")
		testassert.NotContains(t, line, "1015218367", "commit inherited GIT_COMMITTER_DATE")
		testassert.NotContains(t, line, "2001-02-03", "commit author ISO date leaked")
		testassert.NotContains(t, line, "2002-03-04", "commit committer ISO date leaked")
	}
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
}

func TestSkipOnWindows(t *testing.T) {
	continued := false
	t.Run("current_platform", func(t *testing.T) {
		testkit.SkipOnWindows(t, "posix only")
		if runtime.GOOS == "windows" {
			t.Fatal("SkipOnWindows must stop execution on Windows")
		}
		continued = true
	})
	if runtime.GOOS == "windows" {
		testassert.False(t, continued, "execution must stop at SkipOnWindows on Windows")
	} else {
		testassert.True(t, continued, "execution must continue past SkipOnWindows on non-Windows")
	}
}

func TestDirSnapshotMaterialize(t *testing.T) {
	src := t.TempDir()
	testkit.WriteFile(t, filepath.Join(src, ".git", "config"), "url = /old/bare.git\n")
	testkit.WriteFile(t, filepath.Join(src, "work.txt"), "hello\n")
	snap, err := testkit.SnapshotDir(src)
	testassert.NoErr(t, err)
	dst := filepath.Join(t.TempDir(), "copy")
	snap.Materialize(t, dst, "/old/bare.git", "/new/bare.git")
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(dst, "work.txt")), "hello\n")
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(dst, ".git", "config")), "url = /new/bare.git\n")
}

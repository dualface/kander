package remote

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/testassert"
)

type gitEnvCaptureConfig struct {
	OutPath  string `json:"out_path"`
	Stdout   string `json:"stdout"`
	ExitCode int    `json:"exit_code"`
}

type gitEnvCaptureResult struct {
	Args []string `json:"args"`
	Env  []string `json:"env"`
}

const gitEnvCaptureConfigName = "git-env-capture.json"

func maybeRunGitEnvCapture() {
	self, err := os.Executable()
	if err != nil {
		return
	}
	base := strings.TrimSuffix(filepath.Base(self), ".exe")
	if !strings.EqualFold(base, "git") {
		return
	}
	cfgBytes, err := os.ReadFile(filepath.Join(filepath.Dir(self), gitEnvCaptureConfigName))
	if err != nil {
		return
	}
	var cfg gitEnvCaptureConfig
	if err := json.Unmarshal(cfgBytes, &cfg); err != nil {
		os.Exit(126)
	}
	payload, err := json.Marshal(gitEnvCaptureResult{
		Args: os.Args[1:],
		Env:  os.Environ(),
	})
	if err != nil {
		os.Exit(126)
	}
	if err := os.WriteFile(cfg.OutPath, payload, 0o600); err != nil {
		os.Exit(126)
	}
	if cfg.Stdout != "" {
		_, _ = os.Stdout.WriteString(cfg.Stdout)
	}
	os.Exit(cfg.ExitCode)
}

func setupGitEnvSpy(t *testing.T) (spyDir string, configure func(stdout string) string) {
	t.Helper()
	spyDir = t.TempDir()
	self, err := os.Executable()
	testassert.NoErr(t, err)
	binName := "git"
	if runtime.GOOS == "windows" {
		binName = "git.exe"
	}
	data, err := os.ReadFile(self)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(spyDir, binName), data, 0o700))

	t.Setenv("KANDER_TEST_BASE_MARKER", "from-os-env")
	t.Setenv("PATH", spyDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	base := make([]string, 0, len(os.Environ())+8)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(key) {
		case "KANDER_TEST_BASE_MARKER",
			"GIT_TERMINAL_PROMPT",
			"GCM_INTERACTIVE",
			"GCM_GUI_PROMPT",
			"GIT_ASKPASS",
			"SSH_ASKPASS",
			"SSH_ASKPASS_REQUIRE":
			continue
		}
		base = append(base, kv)
	}
	base = append(base,
		"KANDER_TEST_BASE_MARKER=from-process-env",
		"git_terminal_prompt=1",
		"Gcm_Interactive=always",
		"gcm_gui_prompt=true",
		"Git_AskPass=/fake/git-askpass",
		"ssh_askpass=/fake/ssh-askpass",
		"Ssh_AskPass_Require=force",
	)
	process.SetBaseEnvironment(base)
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })

	seq := 0
	configure = func(stdout string) string {
		seq++
		outPath := filepath.Join(spyDir, "capture-"+string(rune('a'+seq))+".json")
		raw, err := json.Marshal(gitEnvCaptureConfig{OutPath: outPath, Stdout: stdout, ExitCode: 0})
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.WriteFile(filepath.Join(spyDir, gitEnvCaptureConfigName), raw, 0o600))
		return outPath
	}
	return spyDir, configure
}

func assertCapturedNonInteractiveGit(t *testing.T, outPath string, extraWant ...string) {
	t.Helper()
	raw, err := os.ReadFile(outPath)
	testassert.NoErr(t, err)
	var got gitEnvCaptureResult
	testassert.NoErr(t, json.Unmarshal(raw, &got))

	seen := make(map[string]string, len(got.Env))
	for _, kv := range got.Env {
		key, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(key)
		switch upper {
		case "KANDER_TEST_BASE_MARKER",
			"GIT_TERMINAL_PROMPT",
			"GCM_INTERACTIVE",
			"GCM_GUI_PROMPT",
			"GIT_ASKPASS",
			"SSH_ASKPASS",
			"SSH_ASKPASS_REQUIRE":
			if prev, exists := seen[upper]; exists {
				t.Fatalf("duplicate env key %s: %q and %q", upper, prev, kv)
			}
			seen[upper] = kv
		}
	}

	required := []string{
		"KANDER_TEST_BASE_MARKER=from-process-env",
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=never",
		"GCM_GUI_PROMPT=false",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
		"SSH_ASKPASS_REQUIRE=never",
	}
	required = append(required, extraWant...)
	for _, want := range required {
		if !slices.Contains(got.Env, want) {
			t.Fatalf("missing %q in child env (args=%v)", want, got.Args)
		}
	}
	for _, forbidden := range []string{
		"KANDER_TEST_BASE_MARKER=from-os-env",
		"git_terminal_prompt=1",
		"Gcm_Interactive=always",
		"gcm_gui_prompt=true",
		"Git_AskPass=/fake/git-askpass",
		"ssh_askpass=/fake/ssh-askpass",
		"Ssh_AskPass_Require=force",
	} {
		if slices.Contains(got.Env, forbidden) {
			t.Fatalf("forbidden entry %q leaked into child env", forbidden)
		}
	}

	for i := 0; i < len(got.Args); i++ {
		if got.Args[i] == "-c" && i+1 < len(got.Args) {
			if runtime.GOOS == "windows" && got.Args[i+1] == "core.longpaths=true" {
				i++
				continue
			}
			t.Fatalf("unexpected git -c override in args: %v", got.Args)
		}
	}
}

func TestGitCallSitesUseNonInteractiveProcessEnv(t *testing.T) {
	_, configure := setupGitEnvSpy(t)
	dir := t.TempDir()
	shaA := strings.Repeat("a", 40)
	shaB := strings.Repeat("b", 40)

	t.Run("gitCommandEnv", func(t *testing.T) {
		out := configure("ok\n")
		got, err := gitCommandEnv(t.Context(), dir, []string{"KANDER_EXTRA=1"}, "status")
		testassert.NoErr(t, err)
		testassert.Eq(t, got, "ok")
		assertCapturedNonInteractiveGit(t, out, "KANDER_EXTRA=1")
	})

	t.Run("continuationGit", func(t *testing.T) {
		out := configure("diff\n")
		got, err := continuationGit(t.Context(), dir, "diff")
		testassert.NoErr(t, err)
		testassert.Eq(t, got, "diff\n")
		assertCapturedNonInteractiveGit(t, out)
	})

	t.Run("gitIgnores", func(t *testing.T) {
		out := configure("")
		ignored, err := gitIgnores(t.Context(), dir, "worktrees/test")
		testassert.NoErr(t, err)
		testassert.True(t, ignored)
		assertCapturedNonInteractiveGit(t, out)
	})

	t.Run("gitAncestorEnv", func(t *testing.T) {
		out := configure("")
		ok, err := gitAncestorEnv(t.Context(), dir, []string{"KANDER_EXTRA=2"}, shaA, shaB)
		testassert.NoErr(t, err)
		testassert.True(t, ok)
		assertCapturedNonInteractiveGit(t, out, "KANDER_EXTRA=2")
	})

	t.Run("commitPatch", func(t *testing.T) {
		out := configure("patch-body\n")
		got, err := commitPatch(t.Context(), dir, shaA)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, "patch-body\n")
		assertCapturedNonInteractiveGit(t, out)
	})

	t.Run("gitStatus", func(t *testing.T) {
		out := configure("clean\n")
		res, err := gitStatus(t.Context(), dir, "status")
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Code, 0)
		assertCapturedNonInteractiveGit(t, out)
	})

	t.Run("runGitRaw", func(t *testing.T) {
		out := configure("raw\n")
		res, err := runGitRaw(t.Context(), dir, "status")
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Code, 0)
		assertCapturedNonInteractiveGit(t, out, "LC_MESSAGES=C")
	})

	t.Run("gitProcess", func(t *testing.T) {
		out := configure("proc\n")
		raw, err := gitProcess(t.Context(), "status").Output()
		testassert.NoErr(t, err)
		testassert.Eq(t, string(raw), "proc\n")
		assertCapturedNonInteractiveGit(t, out)
	})

	t.Run("GitSubmitter", func(t *testing.T) {
		out := configure("Test User\x00")
		name := GitSubmitter(t.Context())
		testassert.Eq(t, name, "Test User")
		assertCapturedNonInteractiveGit(t, out)
	})
}

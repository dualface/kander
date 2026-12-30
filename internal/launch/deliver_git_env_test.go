package launch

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

type deliverGitEnvCaptureConfig struct {
	OutPath  string `json:"out_path"`
	Stdout   string `json:"stdout"`
	ExitCode int    `json:"exit_code"`
}

type deliverGitEnvCaptureResult struct {
	Args []string `json:"args"`
	Env  []string `json:"env"`
}

const deliverGitEnvCaptureConfigName = "deliver-git-env-capture.json"

func maybeRunDeliverGitEnvCapture() {
	self, err := os.Executable()
	if err != nil {
		return
	}
	base := strings.TrimSuffix(filepath.Base(self), ".exe")
	if !strings.EqualFold(base, "git") {
		return
	}
	cfgBytes, err := os.ReadFile(filepath.Join(filepath.Dir(self), deliverGitEnvCaptureConfigName))
	if err != nil {
		return
	}
	var cfg deliverGitEnvCaptureConfig
	if err := json.Unmarshal(cfgBytes, &cfg); err != nil {
		os.Exit(126)
	}
	payload, err := json.Marshal(deliverGitEnvCaptureResult{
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

func TestDeliverGitCaptureUsesProcessNonInteractiveDeterministicEnv(t *testing.T) {
	spyDir := t.TempDir()
	self, err := os.Executable()
	testassert.NoErr(t, err)
	binName := "git"
	if runtime.GOOS == "windows" {
		binName = "git.exe"
	}
	data, err := os.ReadFile(self)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(spyDir, binName), data, 0o700))

	outPath := filepath.Join(spyDir, "capture.json")
	cfgRaw, err := json.Marshal(deliverGitEnvCaptureConfig{OutPath: outPath, Stdout: "ok\n", ExitCode: 0})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(spyDir, deliverGitEnvCaptureConfigName), cfgRaw, 0o600))

	t.Setenv("KANDER_TEST_BASE_MARKER", "from-os-env")
	t.Setenv("PATH", spyDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	base := make([]string, 0, len(os.Environ())+10)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(key) {
		case "KANDER_TEST_BASE_MARKER",
			"GIT_TERMINAL_PROMPT",
			"GCM_INTERACTIVE",
			"GCM_GUI_PROMPT",
			"GIT_ASKPASS",
			"SSH_ASKPASS",
			"SSH_ASKPASS_REQUIRE",
			"GIT_OPTIONAL_LOCKS",
			"GIT_NO_LAZY_FETCH",
			"LC_ALL",
			"LANG",
			"LC_MESSAGES",
			"LANGUAGE":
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
		"git_optional_locks=1",
		"git_no_lazy_fetch=0",
		"lc_all=zh_CN.UTF-8",
		"lang=zh_CN.UTF-8",
		"lc_messages=zh_CN.UTF-8",
		"Language=zh_CN",
	)
	process.SetBaseEnvironment(base)
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })

	res, err := deliverGitCapture(t.Context(), t.TempDir(), "status")
	testassert.NoErr(t, err)
	testassert.Eq(t, res.Code, 0)
	testassert.Eq(t, res.Stdout, "ok\n")

	raw, err := os.ReadFile(outPath)
	testassert.NoErr(t, err)
	var got deliverGitEnvCaptureResult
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
			"SSH_ASKPASS_REQUIRE",
			"GIT_OPTIONAL_LOCKS",
			"GIT_NO_LAZY_FETCH",
			"LC_ALL",
			"LANG",
			"LC_MESSAGES",
			"LANGUAGE":
			if prev, exists := seen[upper]; exists {
				t.Fatalf("duplicate env key %s: %q and %q", upper, prev, kv)
			}
			seen[upper] = kv
		}
	}

	for _, want := range []string{
		"KANDER_TEST_BASE_MARKER=from-process-env",
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=never",
		"GCM_GUI_PROMPT=false",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
		"SSH_ASKPASS_REQUIRE=never",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_NO_LAZY_FETCH=1",
		"LC_ALL=C",
		"LANG=C",
		"LC_MESSAGES=C",
		"LANGUAGE=",
	} {
		if !slices.Contains(got.Env, want) {
			t.Fatalf("missing %q in child env", want)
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

package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestMain(m *testing.M) {
	langtest.Clear()
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	tmpHome, err := os.MkdirTemp("", "kander-server-test-home-*")
	if err != nil {
		panic(err)
	}
	for _, entry := range [][2]string{
		{"HOME", tmpHome},
		{"USERPROFILE", tmpHome},
		{"XDG_CONFIG_HOME", filepath.Join(tmpHome, ".config")},
		{"XDG_DATA_HOME", filepath.Join(tmpHome, ".local", "share")},
		{config.EnvConfig, filepath.Join(tmpHome, ".config", "kander", "config.json")},
	} {
		if err := os.Setenv(entry[0], entry[1]); err != nil {
			_ = os.RemoveAll(tmpHome)
			panic(err)
		}
	}
	if err := os.Unsetenv("KANDER_CLIENT_HOME"); err != nil {
		_ = os.RemoveAll(tmpHome)
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(tmpHome)
	os.Exit(code)
}

func TestMainIsolatesHostConfigAndLanguage(t *testing.T) {
	const (
		childMarker = "KANDER_SERVER_TEST_ISOLATION_CHILD"
		hostCfgEnv  = "KANDER_SERVER_TEST_HOST_CONFIG"
	)
	if os.Getenv(childMarker) == "1" {
		t.Cleanup(func() { config.BindConfigLanguage(nil) })
		config.BindEffectiveLanguage()
		cfgPath, err := config.ConfigPath()
		testassert.NoErr(t, err)
		testassert.NotEq(t, cfgPath, os.Getenv(hostCfgEnv), "TestMain did not isolate config path")
		testassert.Eq(t, config.BoundConfigLanguage(), "", "TestMain leaked host config language")
		testassert.Eq(t, config.ResolveLanguage(), "en", "TestMain did not start in English")
		return
	}
	hostHome := t.TempDir()
	hostCfg := filepath.Join(hostHome, ".config", "kander", "config.json")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(hostCfg), 0o700))
	testassert.NoErr(t, os.WriteFile(hostCfg, []byte(`{"schema_version":1,"welcome_complete":true,"language":"cn"}`), 0o600))

	cmd := exec.Command(os.Args[0], "-test.run=^TestMainIsolatesHostConfigAndLanguage$", "-test.count=1")
	cmd.Env = append(os.Environ(),
		childMarker+"=1",
		hostCfgEnv+"="+hostCfg,
		"HOME="+hostHome,
		"USERPROFILE="+hostHome,
		config.EnvConfig+"="+hostCfg,
		config.EnvLang+"=cn",
		config.EnvLangCLI+"=1",
	)
	out, err := cmd.CombinedOutput()
	testassert.False(t, err != nil, "child test failed: %v\n%s", err, out)
}

package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/menu"
)

func TestAgentSubcommandsBindLanguageWithoutVersionRefresh(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	t.Cleanup(func() { config.ApplyLanguageArgument(nil); config.BindConfigLanguage(nil) })

	t.Chdir(t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfgPath := filepath.Join(home, "config.json")
	t.Setenv(config.EnvConfig, cfgPath)
	t.Setenv(config.EnvLang, "")
	t.Setenv(config.EnvLangCLI, "")

	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "ja"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	prevRefresh := refreshForVersion
	called := 0
	refreshForVersion = func() menu.VersionRefresh {
		called++
		return menu.VersionRefresh{}
	}
	t.Cleanup(func() { refreshForVersion = prevRefresh })

	cases := [][]string{
		{"kander", "agent", "list", "--json"},
		{"kander", "agent", "show", "claude", "--json"},
		{"kander", "agent", "check", "claude", "--json"},
	}
	for _, args := range cases {
		config.ApplyLanguageArgument(nil)
		config.BindConfigLanguage(nil)
		before := called
		_, _, _ = commandtest.Capture(func() int { return Run(args) })
		if called != before {
			t.Fatalf("%v triggered refreshForVersion (%d times)", args, called-before)
		}
		if got := config.BoundConfigLanguage(); got != "ja" {
			t.Fatalf("%v did not bind configured language: got %q, want %q", args, got, "ja")
		}
	}
	// Verify no rules directory was created by version refresh.
	if _, err := os.Stat(filepath.Join(home, ".agents", "kander")); !os.IsNotExist(err) {
		t.Fatalf("unexpected rules directory created during read-only agent commands: err=%v", err)
	}
}

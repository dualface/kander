package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/menu"
)

func TestHookSkipsVersionRefreshAndBindsLanguage(t *testing.T) {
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

	root := &cobra.Command{Use: "kander"}
	hookGroup := &cobra.Command{Use: "hook"}
	root.AddCommand(hookGroup)
	for _, sub := range []string{"list", "show", "check", "deliveries"} {
		leaf := &cobra.Command{
			Use: sub,
			RunE: func(c *cobra.Command, _ []string) error {
				startupMaintenance(c)
				return nil
			},
		}
		hookGroup.AddCommand(leaf)
		if !skipsVersionRefresh(leaf) {
			t.Fatalf("skipsVersionRefresh(hook %s) = false, want true", sub)
		}
	}

	for _, sub := range []string{"list", "show", "check", "deliveries"} {
		config.ApplyLanguageArgument(nil)
		config.BindConfigLanguage(nil)
		before := called
		root.SetArgs([]string{"hook", sub})
		_, _, _ = commandtest.Capture(func() int {
			if err := root.Execute(); err != nil {
				return 1
			}
			return 0
		})
		if called != before {
			t.Fatalf("hook %s triggered refreshForVersion (%d times)", sub, called-before)
		}
		if got := config.BoundConfigLanguage(); got != "ja" {
			t.Fatalf("hook %s did not bind configured language: got %q, want %q", sub, got, "ja")
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "kander")); !os.IsNotExist(err) {
		t.Fatalf("unexpected rules directory created during read-only hook commands: err=%v", err)
	}
}

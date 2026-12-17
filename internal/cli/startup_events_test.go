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

func TestEventsSkipsVersionRefreshAndBindsLanguage(t *testing.T) {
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
	eventsGroup := &cobra.Command{Use: "events"}
	root.AddCommand(eventsGroup)
	for _, sub := range []string{"list", "tail"} {
		leaf := &cobra.Command{
			Use: sub,
			RunE: func(c *cobra.Command, _ []string) error {
				startupMaintenance(c)
				return nil
			},
		}
		eventsGroup.AddCommand(leaf)
		if !skipsVersionRefresh(leaf) {
			t.Fatalf("skipsVersionRefresh(events %s) = false, want true", sub)
		}
	}

	for _, sub := range []string{"list", "tail"} {
		config.ApplyLanguageArgument(nil)
		config.BindConfigLanguage(nil)
		before := called
		root.SetArgs([]string{"events", sub})
		_, _, _ = commandtest.Capture(func() int {
			if err := root.Execute(); err != nil {
				return 1
			}
			return 0
		})
		if called != before {
			t.Fatalf("events %s triggered refreshForVersion (%d times)", sub, called-before)
		}
		if got := config.BoundConfigLanguage(); got != "ja" {
			t.Fatalf("events %s did not bind configured language: got %q, want %q", sub, got, "ja")
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "kander")); !os.IsNotExist(err) {
		t.Fatalf("unexpected rules directory created during read-only events commands: err=%v", err)
	}
}

func TestEventsStartupPreservesEmptyOverlay(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	t.Cleanup(func() { config.ApplyLanguageArgument(nil); config.BindConfigLanguage(nil) })

	workDir := t.TempDir()
	t.Chdir(workDir)
	overlayPath := filepath.Join(workDir, config.OverlayFilename)
	const wantContent = "{}\n"
	if err := os.WriteFile(overlayPath, []byte(wantContent), 0o600); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	t.Setenv(config.EnvLang, "")
	t.Setenv(config.EnvLangCLI, "")

	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	root := &cobra.Command{Use: "kander"}
	eventsGroup := &cobra.Command{Use: "events"}
	root.AddCommand(eventsGroup)
	leaf := &cobra.Command{
		Use: "list",
		RunE: func(c *cobra.Command, _ []string) error {
			startupMaintenance(c)
			_, _ = config.Load(false)
			return nil
		},
	}
	eventsGroup.AddCommand(leaf)
	preserveEmptyOverlayForReadOnlyCommands(root)

	root.SetArgs([]string{"events", "list"})
	code, _, _ := commandtest.Capture(func() int {
		if err := root.Execute(); err != nil {
			return 1
		}
		return 0
	})
	if code != 0 {
		t.Fatalf("code=%d, want 0", code)
	}
	got, err := os.ReadFile(overlayPath)
	if err != nil {
		t.Fatalf("empty overlay removed during events startup: %v", err)
	}
	if string(got) != wantContent {
		t.Fatalf("overlay content=%q, want %q", string(got), wantContent)
	}
}

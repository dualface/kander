package langtest_test

import (
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
)

func TestPreserveSelectionRestoresTheOverride(t *testing.T) {
	for _, tc := range []struct {
		name     string
		override string
		marked   bool
	}{
		{name: "no override"},
		{name: "marker without override", marked: true},
		{name: "override", override: "ja"},
		{name: "override and marker", override: "ja", marked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			langtest.Preserve(t)
			t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
			config.ApplyLanguageArgument([]string{"--lang", tc.override})
			t.Setenv(config.EnvLang, "cn")
			t.Setenv(config.EnvLangCLI, "1")
			if !tc.marked {
				if err := os.Unsetenv(config.EnvLangCLI); err != nil {
					t.Fatal(err)
				}
			}
			before := selectionState(t)
			t.Run("select", func(t *testing.T) {
				langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
				if got := selectionState(t); got != before {
					t.Fatalf("after PreserveSelection: %+v, want %+v", got, before)
				}
				config.ApplyLanguageArgument([]string{"--lang", "en"})
			})
			if got := selectionState(t); got != before {
				t.Fatalf("after the subtest: %+v, want %+v", got, before)
			}
			if before.override != tc.override {
				t.Fatalf("override=%q, want %q", before.override, tc.override)
			}
		})
	}
}

type selection struct {
	language, marker string
	marked           bool
	override         string
}

// selectionState reads both variables and, with the marker hidden, the override alone.
func selectionState(t *testing.T) selection {
	t.Helper()
	state := selection{language: os.Getenv(config.EnvLang)}
	state.marker, state.marked = os.LookupEnv(config.EnvLangCLI)
	if err := os.Unsetenv(config.EnvLangCLI); err != nil {
		t.Fatal(err)
	}
	state.override = config.CLILanguage()
	if state.marked {
		if err := os.Setenv(config.EnvLangCLI, state.marker); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

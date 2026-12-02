package main

import (
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// A command run in this process with --lang leaves no language behind for the next test.
func TestRunCLIRestoresTheSelectedLanguage(t *testing.T) {
	t.Setenv(config.EnvLang, "ja")
	t.Setenv(config.EnvLangCLI, "")
	if err := os.Unsetenv(config.EnvLangCLI); err != nil {
		t.Fatal(err)
	}
	config.ApplyLanguageArgument(nil)
	before := languageEnvironment()
	t.Run("select", func(t *testing.T) {
		runCLI(t, "--lang", "cn", "version").require(t, "version")
		if got := config.CLILanguage(); got != "cn" {
			t.Fatalf("selected language=%q", got)
		}
	})
	if after := languageEnvironment(); after != before {
		t.Fatalf("language environment=%q, want %q", after, before)
	}
	if got := config.CLILanguage(); got != "" {
		t.Fatalf("language override=%q", got)
	}
}

func languageEnvironment() [2]string {
	var state [2]string
	for i, name := range []string{config.EnvLang, config.EnvLangCLI} {
		value, set := os.LookupEnv(name)
		if set {
			state[i] = "=" + value
		}
	}
	return state
}

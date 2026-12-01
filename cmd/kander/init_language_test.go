package main

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestInitUsesConfiguredLanguageBeforePolicyNotice(t *testing.T) {
	for _, language := range []string{"", "en"} {
		t.Run(language, func(t *testing.T) {
			fixture := fakeMuxFixture(t)
			cfg := fixture.cfg
			cfg.Language, cfg.WelcomeComplete = "cn", true
			if _, err := config.Save(cfg); err != nil {
				t.Fatal(err)
			}
			t.Setenv(config.EnvLang, "en")
			t.Setenv(config.EnvLangCLI, "")
			t.Setenv("LC_ALL", "en_US.UTF-8")
			t.Setenv("LC_MESSAGES", "")
			t.Setenv("LANG", "")
			config.ApplyLanguageArgument(nil)
			config.BindConfigLanguage(nil)
			args := []string{"init"}
			if language != "" {
				args = append(args, "--lang", language)
			}
			result := runCLI(t, args...).require(t, "init language")
			if language == "" {
				if !strings.Contains(result.stdout, "仓库绑定") || !strings.Contains(result.stderr, "项目还没有项目策略") {
					t.Fatalf("output=%s %s", result.stdout, result.stderr)
				}
			} else if !strings.Contains(result.stdout, "Repository binding") || !strings.Contains(result.stderr, "The project has no project policy") {
				t.Fatalf("output=%s %s", result.stdout, result.stderr)
			}
		})
	}
}

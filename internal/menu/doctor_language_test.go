package menu

import (
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestLanguageNameUsesConfigLanguages(t *testing.T) {
	t.Setenv(config.EnvLangCLI, "")
	config.ApplyLanguageArgument(nil)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	config.BindConfigLanguage(&config.Config{Language: "en"})

	want := map[string]string{
		"cn":      "简体中文",
		"tw":      "繁體中文",
		"en":      "English",
		"ja":      "日本語",
		"ko":      "한국어",
		"unknown": "English",
	}
	for code, expected := range want {
		testassert.Eq(t, languageName(code), expected, "lang=%s", code)
	}
}

package config

import (
	"io"
	"os"
	"strings"
	"sync"

	"github.com/spf13/pflag"

	"github.com/dualface/kander/v2/internal/i18n"
)

var (
	langMu              sync.Mutex
	cliLanguageOverride string
	configLanguage      string
)

func ApplyLanguageArgument(arguments []string) {
	langMu.Lock()
	defer langMu.Unlock()
	_ = os.Unsetenv(EnvLangCLI)
	cliLanguageOverride = ""
	var flags pflag.FlagSet
	flags.Init("lang", pflag.ContinueOnError)
	flags.SetInterspersed(true)
	flags.SetOutput(io.Discard)
	flags.ParseErrorsAllowlist.UnknownFlags = true

	flags.BoolP("help", "h", false, "")
	value := flags.String("lang", "", "")
	_ = flags.Parse(arguments)
	if contains(Languages, *value) {
		cliLanguageOverride = *value
		_ = os.Setenv(EnvLang, *value)
		_ = os.Setenv(EnvLangCLI, "1")
	}
}

func BindConfigLanguage(cfg *Config) {
	langMu.Lock()
	defer langMu.Unlock()
	if cfg == nil || !contains(Languages, cfg.Language) {
		configLanguage = ""
		return
	}
	configLanguage = cfg.Language
}

func BoundConfigLanguage() string {
	langMu.Lock()
	defer langMu.Unlock()
	return configLanguage
}

func CLILanguage() string {
	langMu.Lock()
	cli := cliLanguageOverride
	langMu.Unlock()
	if contains(Languages, cli) {
		return cli
	}
	if os.Getenv(EnvLangCLI) != "" {
		if lang := os.Getenv(EnvLang); contains(Languages, lang) {
			return lang
		}
	}
	return ""
}

func ExplicitConfigLanguage(raw map[string]any) string {
	return explicitConfigLanguage(raw)
}

func explicitConfigLanguage(raw map[string]any) string {
	welcome, _ := raw["welcome_complete"].(bool)
	if !welcome {
		return ""
	}
	if _, exists := raw["language"]; !exists {
		return ""
	}
	language, _ := raw["language"].(string)
	if contains(Languages, language) {
		return language
	}
	return ""
}

func explicitConfigLanguageTree(tree *jsonTree) string {
	if tree == nil || tree.kind != '{' {
		return ""
	}
	welcomeNode, ok := tree.get("welcome_complete")
	if !ok {
		return ""
	}
	welcome, _ := welcomeNode.scalar.(bool)
	if !welcome {
		return ""
	}
	language, ok := tree.stringAt("language")
	if ok && contains(Languages, language) {
		return language
	}
	return ""
}

func configuredScopeTree() *jsonTree {
	path, err := ConfigPath()
	if err != nil {
		return nil
	}
	data, err := readConfigBytes(path)
	if err != nil || data == nil {
		return nil
	}
	tree, err := parseJSONTree(data)
	if err != nil || tree.kind != '{' {
		return nil
	}
	if _, err := Validate(tree.objectMap()); err != nil {
		return nil
	}
	return tree
}

func ConfiguredScopeLanguage() string {
	return explicitConfigLanguageTree(configuredScopeTree())
}

func ConfiguredLanguage() string {
	layers, err := readLayers("", false)
	if err != nil {
		return ""
	}
	_, merged, err := layers.effective()
	if err != nil {
		return ""
	}
	return explicitConfigLanguageTree(merged)
}

func effectiveLocale() string {
	for _, name := range []string{EnvLang, "LC_ALL", "LC_MESSAGES", "LANG"} {
		if value := os.Getenv(name); value != "" {
			return value
		}
	}
	return ""
}

func localeLanguage() string {
	locale := strings.ToLower(effectiveLocale())
	if strings.HasPrefix(locale, "cn") || strings.HasPrefix(locale, "zh") {
		return "cn"
	}
	if strings.HasPrefix(locale, "ja") {
		return "ja"
	}
	return "en"
}

func ResolveScopeLanguage() string {
	if lang := CLILanguage(); lang != "" {
		return lang
	}
	return localeLanguage()
}

func ResolveLanguage() string {
	if lang := CLILanguage(); lang != "" {
		return lang
	}
	langMu.Lock()
	bound := configLanguage
	langMu.Unlock()
	if contains(Languages, bound) {
		return bound
	}
	return localeLanguage()
}

func BindEffectiveLanguage() {
	bindLanguage(ConfiguredLanguage())
}

func bindLanguage(language string) {
	if language == "" {
		BindConfigLanguage(nil)
		return
	}
	BindConfigLanguage(&Config{Language: language})
}

func LanguageIsChinese() bool {
	return ResolveLanguage() == "cn"
}

func Text(id string, args ...any) string {
	return i18n.Text(ResolveLanguage(), id, args...)
}

func LanguageConstraint(value string) string {
	language, err := ValidateAgentLanguage(value)
	if err != nil {
		return ""
	}
	locale := "en"
	primary, _, _ := strings.Cut(strings.ToLower(strings.ReplaceAll(language, "_", "-")), "-")
	switch primary {
	case "zh":
		locale = "cn"
	case "ja":
		locale = "ja"
	}
	return i18n.Text(locale, "agent_language.task_constraint", language)
}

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

// ApplyLanguageArgument reads --lang from argv with pflag and sets KANDER_LANG / KANDER_LANG_CLI.
// Every other argument is ignored: the command tree reports their errors itself.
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
	// Declared only so that --help does not stop the scan before a --lang that follows it.
	flags.BoolP("help", "h", false, "")
	value := flags.String("lang", "", "")
	_ = flags.Parse(arguments)
	if contains(Languages, *value) {
		cliLanguageOverride = *value
		_ = os.Setenv(EnvLang, *value)
		_ = os.Setenv(EnvLangCLI, "1")
	}
}

// BindConfigLanguage binds the language of a validated config to the in-process accessor.
func BindConfigLanguage(cfg *Config) {
	langMu.Lock()
	defer langMu.Unlock()
	if cfg == nil || !contains(Languages, cfg.Language) {
		configLanguage = ""
		return
	}
	configLanguage = cfg.Language
}

// BoundConfigLanguage returns the config language bound by BindConfigLanguage, or empty when none is bound.
// It ignores --lang and the environment, so a caller can restore exactly the binding it replaced.
func BoundConfigLanguage() string {
	langMu.Lock()
	defer langMu.Unlock()
	return configLanguage
}

// CLILanguage returns the language selected by --lang / KANDER_LANG_CLI, or empty when none was set.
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

// ExplicitConfigLanguage returns the language explicitly present on a decoded
// welcomed config object, or empty when the key is missing or initialization is incomplete.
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

func configuredScopeObject() map[string]any {
	path, err := ConfigPath()
	if err != nil {
		return nil
	}
	data, err := readConfigBytes(path)
	if err != nil || data == nil {
		return nil
	}
	raw, err := decodeJSON(data)
	if err != nil {
		return nil
	}
	obj, ok := asObject(raw)
	if !ok {
		return nil
	}
	if _, err := Validate(obj); err != nil {
		return nil
	}
	return obj
}

// ConfiguredScopeLanguage returns the language explicitly saved in the
// unmerged scope config.json. An empty result means the key is missing or
// the file is not a valid welcomed config; write paths must not fall back
// to ResolveLanguage(), which can still see a bound overlay language.
func ConfiguredScopeLanguage() string {
	obj := configuredScopeObject()
	if obj == nil {
		return ""
	}
	return explicitConfigLanguage(obj)
}

// ConfiguredLanguage returns the language explicitly saved in a valid
// config.json after applying the project overlay, otherwise an empty string.
func ConfiguredLanguage() string {
	layers, err := readLayers("", false)
	if err != nil {
		return ""
	}
	_, merged, err := layers.effective()
	if err != nil {
		return ""
	}
	return explicitConfigLanguage(merged)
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

// ResolveScopeLanguage resolves --lang / KANDER_LANG_CLI then the
// environment locale. It ignores the in-process bound config language so
// write paths cannot copy an overlay-only language into the scope file.
func ResolveScopeLanguage() string {
	if lang := CLILanguage(); lang != "" {
		return lang
	}
	return localeLanguage()
}

// ResolveLanguage resolves in order: --lang (KANDER_LANG_CLI) > config > environment; the default is en.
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

// BindEffectiveLanguage binds the language from the on-disk config, clearing it when invalid.
func BindEffectiveLanguage() {
	bindLanguage(ConfiguredLanguage())
}

// bindLanguage binds a language already read from the layers, clearing the binding when it is
// empty.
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

// Text resolves a catalog message using the existing CLI/config/environment precedence.
func Text(id string, args ...any) string {
	return i18n.Text(ResolveLanguage(), id, args...)
}

// LanguageConstraint renders the persistent communication requirement from the
// card language, independently of the CLI locale. Other languages use English
// wording while retaining the exact requested language value.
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

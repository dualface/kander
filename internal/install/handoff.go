package install

import (
	"os"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

const EnvPostInstall = "KANDER_POST_INSTALL"

var handoff = defaultHandoff

func handoffEnviron(base []string, lang string) []string {
	dropped := []string{EnvPostInstall + "=", config.EnvLangCLI + "=", config.EnvLang + "="}
	out := make([]string, 0, len(base)+2)
	for _, e := range base {
		if slices.ContainsFunc(dropped, func(p string) bool { return strings.HasPrefix(e, p) }) {
			continue
		}
		out = append(out, e)
	}
	return append(out, config.EnvLang+"="+lang, EnvPostInstall+"=1")
}

func Handoff(dest, lang string) error {
	return launchInstalled(dest, lang)
}

func launchInstalled(dest, lang string) error {
	return handoff(dest, []string{dest}, handoffEnviron(os.Environ(), lang))
}

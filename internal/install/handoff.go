package install

import (
	"os"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

const (
	EnvPostInstall = "KANDER_POST_INSTALL"
	EnvPostCopy    = "KANDER_POST_COPY"
)

var handoff = defaultHandoff

func handoffEnviron(base []string, lang string) []string {
	return handoffEnvironWithFlag(base, lang, EnvPostInstall)
}

func handoffEnvironWithFlag(base []string, lang, flagEnv string) []string {
	dropped := []string{EnvPostInstall + "=", EnvPostCopy + "=", config.EnvLangCLI + "=", config.EnvLang + "="}
	out := make([]string, 0, len(base)+2)
	for _, e := range base {
		if slices.ContainsFunc(dropped, func(p string) bool { return strings.HasPrefix(e, p) }) {
			continue
		}
		out = append(out, e)
	}
	return append(out, config.EnvLang+"="+lang, flagEnv+"=1")
}

func HandoffProcess(dest string, argv, env []string) error {
	if len(argv) == 0 {
		argv = []string{dest}
	}
	if env == nil {
		env = os.Environ()
	}
	return handoff(dest, argv, env)
}

func Handoff(dest, lang string) error {
	return launchInstalled(dest, lang)
}

func launchInstalled(dest, lang string) error {
	return HandoffProcess(dest, []string{dest}, handoffEnviron(os.Environ(), lang))
}

func launchCopied(dest, lang string) error {
	return HandoffProcess(dest, []string{dest}, handoffEnvironWithFlag(os.Environ(), lang, EnvPostCopy))
}

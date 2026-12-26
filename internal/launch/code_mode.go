package launch

import (
	"context"
	"regexp"
	"strconv"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

// envClaudeCodeMode is the variable Claude Code reads to turn its Code Mode on
// ("1") or off ("0").
const envClaudeCodeMode = "CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"

// The Code Mode injection intents of one execution. The intent says what Kander
// passes, not whether the session runs in Code Mode: another source that sets
// the variable to 0 still wins, and Claude Code falls back to its normal mode
// when the model or account does not support it.
const (
	// codeModeOn injects CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1.
	codeModeOn = "on"
	// codeModeOff injects CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=0.
	codeModeOff = "off"
	// codeModeNone leaves the variable alone.
	codeModeNone = "none"
)

// codeModeMinimum is the first Claude Code release with Code Mode.
var codeModeMinimum = [3]int{2, 1, 323}

// codeModeVersionTimeout bounds the --version probe of one launch.
const codeModeVersionTimeout = 5 * time.Second

// agentVersionFn probes an agent program's version; tests replace it.
var agentVersionFn = probe.AgentVersion

var semverPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// launchCodeMode returns the Code Mode injection intent of this launch and
// freezes it in the journal value, which the next journal save persists with
// the session. A replay of the launch finds the frozen intent and neither reads
// the host switch nor probes the version again. The intent stays out of the
// receipt key.
func launchCodeMode(journal *remote.ActionJournal, native bool, previous *remote.Credential, agent string, program *process.AgentProgram, cfg *config.Config, warn func(string)) string {
	if frozen := journal.Value.CodeMode; frozen != "" {
		return frozen
	}
	intent := decideCodeMode(native, previous, agent, program, cfg, warn)
	journal.Value.CodeMode = intent
	return intent
}

// decideCodeMode applies the rules of one launch. Only the built-in claude
// executor takes part; a custom agent, a dialect: claude wrapper included, does
// not. A native resume reuses the intent its previous generation recorded,
// without reading the switch or probing the version: a session started in Code
// Mode resumes only in Code Mode, and one started without it never needs it.
// A start or a takeover reads the switch of this host; when it is on, the
// resolved program must be Claude Code 2.1.323 or later, and a version that is
// older or cannot be determined turns the intent off with a warning.
func decideCodeMode(native bool, previous *remote.Credential, agent string, program *process.AgentProgram, cfg *config.Config, warn func(string)) string {
	if agent != config.CodeModeAgent {
		return codeModeNone
	}
	if native {
		if previous != nil && (previous.CodeMode == codeModeOn || previous.CodeMode == codeModeOff) {
			return previous.CodeMode
		}
		return codeModeNone
	}
	if !config.ExecutorCodeMode(cfg) {
		return codeModeOff
	}
	ctx, cancel := context.WithTimeout(context.Background(), codeModeVersionTimeout)
	defer cancel()
	version, err := agentVersionFn(ctx, *program)
	if err != nil {
		warn(t("launch.code_mode_version_unknown", program.Path, err.Error()))
		return codeModeOff
	}
	parsed, ok := parseSemver(version)
	if !ok {
		warn(t("launch.code_mode_version_unknown", program.Path, version))
		return codeModeOff
	}
	if versionBefore(parsed, codeModeMinimum) {
		warn(t("launch.code_mode_version_old", program.Path, version))
		return codeModeOff
	}
	return codeModeOn
}

// parseSemver reads the first major.minor.patch triple of a version line.
func parseSemver(text string) ([3]int, bool) {
	match := semverPattern.FindStringSubmatch(text)
	if match == nil {
		return [3]int{}, false
	}
	var out [3]int
	for i := range out {
		n, err := strconv.Atoi(match[i+1])
		if err != nil {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

func versionBefore(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// addCodeModeEnvironment adds the variable an intent injects to values.
func addCodeModeEnvironment(values map[string]string, intent string) {
	switch intent {
	case codeModeOn:
		values[envClaudeCodeMode] = "1"
	case codeModeOff:
		values[envClaudeCodeMode] = "0"
	}
}

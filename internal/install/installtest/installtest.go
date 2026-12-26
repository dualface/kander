// Package installtest isolates tests from the caller's agent environment.
package installtest

import (
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// AgentConfigEnvNames lists every environment variable that relocates the
// global config directory of a built-in agent, sorted and without duplicates.
func AgentConfigEnvNames() []string {
	var names []string
	for _, agent := range config.EmbeddedAgentNames() {
		spec, _ := config.RulesSpec(agent)
		for _, env := range spec.LegacyConfigEnv {
			names = append(names, env.Name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// HideHostHomebrewLDFlags is the -ldflags value of a test that builds the kander binary: the
// binary then searches neither the built-in Homebrew prefixes nor PATH for a Homebrew kander, so
// the one of the host stays hidden from it. The test also keeps HOMEBREW_PREFIX out of the
// environment of the binary and gives it its own HOME.
const HideHostHomebrewLDFlags = "-X github.com/dualface/kander/v2/internal/install.hostBrewSearch="

// IsolateAgentConfigEnv clears those variables for the test, so a sandboxed
// HOME is not bypassed by a value inherited from the developer's shell.
func IsolateAgentConfigEnv(t testing.TB) {
	t.Helper()
	for _, name := range AgentConfigEnvNames() {
		t.Setenv(name, "")
	}
}

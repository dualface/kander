package launch

import (
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

func useEffectiveConfig(t *testing.T, cfg *config.Config, err error) {
	t.Helper()
	previous := loadEffective
	loadEffective = func() (*config.Config, error) { return cfg, err }
	t.Cleanup(func() { loadEffective = previous })
}

// Adoption can write a missing session marker when the card names the session
// or when the agent's sessions can be found again, which only the Codex
// rollout provider offers.
func TestMarkerRepairableByProviderCapability(t *testing.T) {
	useEffectiveConfig(t, config.DefaultConfig(), nil)
	for _, test := range []struct {
		session string
		want    bool
	}{
		{"codex", true},
		{"claude", false},
		{"devin", false},
		{"droid", false},
		{"agy", false},
		{"cursor", false},
		{"opencode", false},
		{"claude 7b2c2e93-6f7e-4e5b-8c50-1f1f4f2a9d11", true},
		{"ghost", false},
		{"", false},
		{"codex bad id", false},
	} {
		if got := markerRepairable(test.session); got != test.want {
			t.Errorf("markerRepairable(%q)=%v, want %v", test.session, got, test.want)
		}
	}
}

func TestSessionProviderLookupRefusesUnknownAgent(t *testing.T) {
	cfg := config.DefaultConfig()
	if _, err := sessionProviderOf(cfg, "codex"); err != nil {
		t.Fatalf("usable agent: %v", err)
	}
	_, err := sessionProviderOf(cfg, "missing-agent")
	if want := config.UnavailableAgentError("missing-agent").Error(); err == nil || err.Error() != want {
		t.Fatalf("err=%v, want %q", err, want)
	}
}

// Only an allocated session has an allocator to resolve; every other provider
// passes the check, and a missing allocator is the same plain refusal as before.
func TestRequireSessionAllocatorByProvider(t *testing.T) {
	cfg := config.DefaultConfig()
	for _, agent := range []string{"claude", "devin", "codex"} {
		provider, err := sessionProviderOf(cfg, agent)
		if err != nil {
			t.Fatal(err)
		}
		def := config.AgentFor(agent)
		if err := requireSessionAllocator(provider, sessionLaunch{Definition: &def.Session}); err != nil {
			t.Errorf("%s: %v", agent, err)
		}
	}
	cursorProvider, err := sessionProviderOf(cfg, "cursor")
	if err != nil {
		t.Fatal(err)
	}
	cursorDef := config.AgentFor("cursor")
	if err := requireSessionAllocator(cursorProvider, sessionLaunch{
		AgentName:  "cursor",
		AgentDef:   cursorDef,
		Program:    &process.AgentProgram{Path: "/bin/cursor-agent"},
		Definition: &cursorDef.Session,
	}); err != nil {
		t.Errorf("cursor with resolved program: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "allocator")
	definition := &config.AgentSessionDefinition{
		Mode: "allocated",
		Allocate: &config.SessionAllocate{
			Command: []string{missing},
			Output:  &process.OutputSpec{Source: process.SourceStdout, Parse: process.ParseRaw},
		},
	}
	provider, err := sessionProviderFor(nil, "custom", definition)
	if err != nil {
		t.Fatal(err)
	}
	err = requireSessionAllocator(provider, sessionLaunch{Definition: definition})
	if want := launchError("launch.agent_is_not_in_path", missing).Error(); err == nil || err.Error() != want {
		t.Fatalf("err=%v, want %q", err, want)
	}
}

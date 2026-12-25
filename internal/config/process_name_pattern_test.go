package config

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestBuiltinClaudeProcessNamePattern(t *testing.T) {
	claude, ok := LookupAgent("claude")
	testassert.True(t, ok, "builtin claude missing")
	testassert.Eq(t, claude.ProcessName, "claude")
	testassert.Eq(t, claude.ProcessNamePattern, `[0-9]+\.[0-9]+\.[0-9]+`)

	for _, match := range []string{"claude", "2.1.358", "0.0.1", "12.34.567"} {
		testassert.True(t, claude.MatchesProcessName(match), "expected match for %q", match)
	}
	for _, reject := range []string{"2.1", "v2.1.358", "zsh", "node", "2.1.358 x", "2.1.358\n", "", "1.2.3.4"} {
		testassert.False(t, claude.MatchesProcessName(reject), "expected rejection for %q", reject)
	}

	for _, name := range EmbeddedAgentNames() {
		if name == "claude" {
			continue
		}
		def, _, ok := LookupBuiltinAgent(name)
		testassert.True(t, ok, "builtin %s missing", name)
		testassert.Eq(t, def.ProcessNamePattern, "", "non-claude builtin %s should not declare process_name_pattern", name)
	}
}

func TestProcessNamePatternValidationAndAnchoring(t *testing.T) {
	t.Run("full string anchoring without user anchors", func(t *testing.T) {
		doc := minimalExternalAgentDoc("demo")
		doc["process_name"] = "demo"
		doc["process_name_pattern"] = `foo|bar`
		def, err := parseAgentDoc(t, "demo", doc)
		testassert.NoErr(t, err)
		testassert.True(t, def.MatchesProcessName("demo"))
		testassert.True(t, def.MatchesProcessName("foo"))
		testassert.True(t, def.MatchesProcessName("bar"))
		testassert.False(t, def.MatchesProcessName("foobar"))
		testassert.False(t, def.MatchesProcessName("xfoo"))
		testassert.False(t, def.MatchesProcessName("barx"))
		testassert.False(t, def.MatchesProcessName(""))
	})

	t.Run("multiline flag stays anchored to full string", func(t *testing.T) {
		doc := minimalExternalAgentDoc("demo")
		doc["process_name"] = "demo"
		doc["process_name_pattern"] = `(?m)^[0-9]+\.[0-9]+\.[0-9]+$`
		def, err := parseAgentDoc(t, "demo", doc)
		testassert.NoErr(t, err)
		testassert.True(t, def.MatchesProcessName("2.1.358"))
		testassert.False(t, def.MatchesProcessName("2.1.358\nzsh"))
	})

	t.Run("invalid patterns fail load and report process_name_pattern", func(t *testing.T) {
		for _, bad := range []string{"[unclosed", ")(?:", "   ", "bad\npat", "bad\x00pat"} {
			doc := minimalExternalAgentDoc("demo")
			doc["process_name_pattern"] = bad
			_, err := parseAgentDoc(t, "demo", doc)
			testassert.Err(t, err, "bad=%q", bad)
			testassert.Contains(t, err.Error(), "process_name_pattern", "bad=%q", bad)

			raw, mErr := json.Marshal(doc)
			testassert.NoErr(t, mErr)
			_, issues := ValidateAgentDefinitionFile("demo", "", raw)
			testassert.Len(t, issues, 1, "bad=%q issues=%+v", bad, issues)
			testassert.Eq(t, issues[0].Field, "process_name_pattern", "bad=%q issues=%+v", bad, issues)
		}
	})

	t.Run("version-skew definition without process_name_pattern keeps exact matching", func(t *testing.T) {
		_, dir := withTempAgentDir(t)
		doc := minimalExternalAgentDoc("legacy-claude")
		doc["process_name"] = "claude"
		writeAgentJSON(t, dir, "legacy-claude", doc)

		def, ok := LookupAgent("legacy-claude")
		testassert.True(t, ok)
		testassert.Eq(t, def.ProcessNamePattern, "")
		testassert.True(t, def.MatchesProcessName("claude"))
		testassert.False(t, def.MatchesProcessName("2.1.358"))
		testassert.False(t, def.MatchesProcessName(""))
	})

	t.Run("legacy migration inheriting claude dialect keeps process_name_pattern", func(t *testing.T) {
		setupHome(t)
		withTempAgentDir(t)
		doc := scopeDocument(t)
		doc["agents"] = map[string]any{
			"claude-work": map[string]any{"dialect": "claude", "path": filepath.Join(t.TempDir(), "claude-work")},
		}
		writeScope(t, doc)
		plan, err := PlanLegacyAgentMigration("", false, false)
		testassert.NoErr(t, err)
		res, err := ApplyLegacyAgentMigration(plan, false)
		testassert.NoErr(t, err)
		testassert.False(t, res.HasFailures(), "res=%+v", res)

		migrated, ok := LookupAgent("claude-work")
		testassert.True(t, ok)
		testassert.Eq(t, migrated.ProcessName, "claude")
		testassert.Eq(t, migrated.ProcessNamePattern, `[0-9]+\.[0-9]+\.[0-9]+`)
		testassert.True(t, migrated.MatchesProcessName("2.1.358"))
	})
}

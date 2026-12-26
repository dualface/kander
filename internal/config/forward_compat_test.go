package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func customAgent() map[string]any { return map[string]any{"config_dir": "~/my-claude"} }

func ignoredPaths(cfg *Config) []string {
	var out []string
	for _, item := range cfg.Ignored {
		out = append(out, item.PathString())
	}
	slices.Sort(out)
	return out
}

type pathValue struct {
	path  []string
	value any
}

var unknownCases = []pathValue{
	{[]string{"future_top"}, map[string]any{"enabled": true}},
	{[]string{"orchestrator_agent"}, map[string]any{"obsolete": true}},
	{[]string{"models", "orchestrator"}, []any{false, "old"}},
	{[]string{"kanban_agents", "future_scale"}, "codex"},
	{[]string{"tui", "future"}, 1},
	{[]string{"git", "future"}, "x"},
	{[]string{"issue", "future"}, []any{"a"}},
	{[]string{"reviewers", "future_scale"}, map[string]any{"PMQA": "codex"}},
	{[]string{"reviewers", "large", "FutureRole"}, "codex"},
	{[]string{"review_stages", "future_scale"}, map[string]any{"PMQA": "auto"}},
	{[]string{"review_stages", "small", "FutureRole"}, "auto"},
	{[]string{"models", "future_section"}, map[string]any{"a": "b"}},
	{[]string{"models", "kanban", "future_agent"}, map[string]any{"large_model": "m"}},
	{[]string{"models", "kanban", "codex", "future_field"}, "x"},
	{[]string{"models", "review", "future_agent"}, map[string]any{"model": "m"}},
	{[]string{"models", "review", "codex", "future_field"}, "x"},
	{[]string{"models", "chat", "future_agent"}, map[string]any{"model": "m"}},
	{[]string{"models", "chat", "codex", "future_field"}, "x"},
	{[]string{"models", "chat", "cursor", "effort"}, "high"},
	{[]string{"models", "review_roles", "FutureRole"}, map[string]any{"model": "m"}},
	{[]string{"models", "review_roles", "PMQA", "future_field"}, "x"},
	{[]string{"agents", "claude", "future_key"}, map[string]any{"a": 1}},
}

var serverUnknownCases = []pathValue{
	{[]string{"server", "token"}, "secret-from-a-newer-version"},
	{[]string{"project", "extra"}, map[string]any{"a": 1}},
}

func saveWriters() map[string]func(*Config) error {
	return map[string]func(*Config) error{
		"Save":            func(cfg *Config) error { _, err := Save(cfg); return err },
		"SaveIfUnchanged": func(cfg *Config) error { _, err := SaveIfUnchanged(cfg, Clone(cfg)); return err },
		"Update": func(*Config) error {
			_, err := Update(func(c *Config) error { c.TUI.Columns = 3; return nil })
			return err
		},
		"Repair": func(*Config) error { _, _, err := Repair(nil); return err },
	}
}

func assertSavedPaths(t *testing.T, saved map[string]any, cases []pathValue) {
	t.Helper()
	for _, c := range cases {
		got, ok := jsonPath(saved, c.path...)
		testassert.True(t, ok, "%s lost after save", strings.Join(c.path, "."))
		testassert.Eq(t, string(testkit.MarshalJSON(t, got)), string(testkit.MarshalJSON(t, c.value)), "%s changed", strings.Join(c.path, "."))
	}
}

func documentWithUnknowns(t *testing.T) map[string]any {
	t.Helper()
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{"claude": customAgent()}
	for _, c := range unknownCases {
		OverlaySet(doc, c.value, c.path...)
	}
	return doc
}

func documentWithServerUnknowns(t *testing.T, withKnown bool) map[string]any {
	t.Helper()
	doc := scopeDocument(t)
	if withKnown {
		doc["server"] = map[string]any{"url": "http://127.0.0.1:7979"}
		doc["project"] = map[string]any{"name": "demo"}
	}
	for _, c := range serverUnknownCases {
		OverlaySet(doc, c.value, c.path...)
	}
	return doc
}

func TestUnknownKeysAtEveryLevelAreIgnoredAndListed(t *testing.T) {
	setupHome(t)
	path := writeScope(t, documentWithUnknowns(t))
	cfg := mustLoad(t, false)
	var want []string
	for _, c := range unknownCases {
		want = append(want, strings.Join(c.path, "."))
	}
	slices.Sort(want)
	testassert.DeepEq(t, ignoredPaths(cfg), want)

	clean := scopeDocument(t)
	clean["agents"] = map[string]any{"claude": customAgent()}
	writeJSONFile(t, path, clean)
	base := mustLoad(t, false)
	cfg.Ignored = nil
	testassert.DeepEq(t, cfg, base, "unknown keys changed the settings")
}

func TestSaveKeepsUnknownKeysAtEveryLevel(t *testing.T) {
	setupHome(t)
	path := writeScope(t, documentWithUnknowns(t))
	for name, save := range saveWriters() {
		t.Run(name, func(t *testing.T) {
			writeJSONFile(t, path, documentWithUnknowns(t))
			testassert.NoErr(t, save(mustLoad(t, false)))
			assertSavedPaths(t, readScope(t, path), unknownCases)
			reloaded := mustLoad(t, false)
			testassert.Len(t, reloaded.Ignored, len(unknownCases), "ignored after save=%v", ignoredPaths(reloaded))
		})
	}
}

func TestSaveWithoutUnknownKeysKeepsTheEncodedFormat(t *testing.T) {
	setupHome(t)
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	cfg := completeDefaultConfig()
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	want, err := encodeConfig(cfg)
	testassert.NoErr(t, err)
	testassert.Eq(t, testkit.ReadFile(t, path), string(want), "a config without unknown keys is no longer written as before")
}

func TestSaveKeepsKnownKeyOrderWhenAppendingUnknownKeys(t *testing.T) {
	setupHome(t)
	path := writeScope(t, documentWithUnknowns(t))
	testassert.NoErr(t, testassert.ErrOf(Save(mustLoad(t, false))))
	text := testkit.ReadFile(t, path)
	testassert.False(t, strings.Index(text, `"schema_version"`) > strings.Index(text, `"welcome_complete"`) ||
		strings.Index(text, `"welcome_complete"`) > strings.Index(text, `"kanban_agent"`) ||
		strings.Index(text, `"future_top"`) < strings.Index(text, `"tui"`), "known keys must keep their order and unknown keys follow them:\n%s", text)
}

func TestLegacyKeysCountAsKnown(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["reviewers"] = map[string]any{"PM": "codex", "QA": "codex", "CSA": "codex", "Hacker": "codex"}
	doc["review_stages"] = map[string]any{"PM": "required", "QA": "skip", "CSA": "auto", "Hacker": "auto"}
	models := doc["models"].(map[string]any)
	models["review_roles"] = map[string]any{"PM": map[string]any{"model": "m"}, "Hacker": map[string]any{"effort": "high"}}
	models["kanban"].(map[string]any)["codex"].(map[string]any)["model"] = "legacy"
	path := writeScope(t, doc)
	cfg := mustLoad(t, false)
	testassert.Len(t, ignoredPaths(cfg), 0, "legacy keys must not be listed as ignored")
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	saved := readScope(t, path)
	for _, legacy := range [][]string{{"reviewers", "PM"}, {"review_stages", "QA"}, {"models", "review_roles", "PM"}} {
		testassert.False(t, testassert.OkOf(jsonPath(saved, legacy...)), "legacy key %v survived the save", legacy)
	}
}

func TestUnknownAgentReferencesLoadAndFailOnUse(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["kanban_agent"] = "newagent"
	doc["kanban_agents"] = map[string]any{"large": "newagent", "small": "codex"}
	doc["chat_agent"] = "newchat"
	doc["reviewers"] = map[string]any{"large": map[string]any{"PMQA": "newreviewer", "Security": "codex"}, "small": map[string]any{"PMQA": "codex", "Security": "codex"}}
	OverlaySet(doc, map[string]any{"large_model": "m"}, "models", "kanban", "newagent")
	path := writeScope(t, doc)
	cfg := mustLoad(t, false)
	var got []string
	for _, ref := range UnknownAgentRefs(cfg) {
		got = append(got, ref.Field+"="+ref.Agent)
	}
	want := []string{"kanban_agent=newagent", "kanban_agents.frontier=newagent", "kanban_agents.hard=newagent", "chat_agent=newchat", "reviewers.large.PMQA=newreviewer"}
	testassert.DeepEq(t, got, want)
	err := UnavailableAgentError("newagent")
	testassert.Err(t, err)
	testassert.Eq(t, err.Error(), Text("config.agent_unknown_reference", "newagent"))
	testassert.Eq(t, KanbanAgentOrError(t, cfg, "hard"), "newagent")
	testassert.Nil(t, cfg.Models.Kanban["newagent"], "the reference must stay as written without inventing models")
	testassert.Nil(t, cfg.Models.Chat["newchat"], "a chat entry was invented for an unknown agent")

	doc["kanban_agent"] = "Not A Name"
	writeJSONFile(t, path, doc)
	testassert.Err(t, testassert.ErrOf(Load(false)), "a malformed agent name was accepted")
}

func KanbanAgentOrError(t *testing.T, cfg *Config, scale string) string {
	t.Helper()
	agent, err := KanbanAgentFor(cfg, scale)
	return testassert.Must(t, agent, err)
}

func TestSaveAndRepairKeepUnknownAgentReferences(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["kanban_agent"] = "newagent"
	doc["kanban_agents"] = map[string]any{"large": "newagent", "small": "newagent"}
	doc["chat_agent"] = "newagent"
	doc["reviewers"] = map[string]any{"large": map[string]any{"PMQA": "newagent", "Security": "newagent"}, "small": map[string]any{"PMQA": "newagent", "Security": "newagent"}}
	OverlaySet(doc, map[string]any{"large_model": "m", "future": true}, "models", "kanban", "newagent")
	OverlaySet(doc, map[string]any{"model": "m"}, "models", "chat", "newagent")
	path := writeScope(t, doc)
	check := func(step string) {
		t.Helper()
		saved := readScope(t, path)
		for _, p := range [][]string{
			{"kanban_agent"}, {"kanban_agents", "frontier"}, {"kanban_agents", "hard"}, {"kanban_agents", "standard"}, {"kanban_agents", "routine"}, {"chat_agent"},
			{"reviewers", "large", "PMQA"}, {"reviewers", "small", "Security"},
		} {
			v, _ := jsonPath(saved, p...)
			testassert.Eq(t, v, any("newagent"), "%s changed %v", step, p)
		}
		for _, p := range [][]string{{"models", "kanban", "newagent"}, {"models", "chat", "newagent"}} {
			testassert.True(t, testassert.OkOf(jsonPath(saved, p...)), "%s lost %v", step, p)
		}
		v, _ := jsonPath(saved, "models", "kanban", "newagent", "large_model")
		testassert.Eq(t, v, any("m"), "%s changed the entry of the unknown agent", step)
	}
	testassert.NoErr(t, testassert.ErrOf(Save(mustLoad(t, false))))
	check("Save")

	saved := readScope(t, path)
	OverlaySet(saved, 99, "tui", "columns")
	writeJSONFile(t, path, saved)
	repaired, result := mustRepair(t)
	testassert.True(t, result.Changed, "repair=%+v", result)
	testassert.Eq(t, repaired.TUI.Columns, DefaultTUIColumns, "repair did not fix the known value")
	check("Repair")
}

func TestInvalidKnownAgentValuesStillFail(t *testing.T) {
	setupHome(t)
	for name, entry := range map[string]map[string]any{
		"bad config_dir":                        {"config_dir": "relative"},
		"bad executor_code_mode":                {"executor_code_mode": "yes"},
		"bad config_dir beside unknown dialect": {"config_dir": "relative", "dialect": "futuredialect"},
		"bad config_dir beside session mode":    {"config_dir": "relative", "args": map[string]any{"start": []any{}, "resume": []any{}}, "session": map[string]any{"mode": "future-mode"}},
		"bad executor_code_mode beside future":  {"executor_code_mode": "yes", "future_key": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := scopeDocument(t)
			doc["agents"] = map[string]any{"codex": entry}
			writeScope(t, doc)
			testassert.Err(t, testassert.ErrOf(Load(false)), "%s: an invalid known value was accepted", name)
		})
	}
}

func TestRepairLeavesAValidFileWithUnknownContentAlone(t *testing.T) {
	setupHome(t)
	path := writeScope(t, documentWithUnknowns(t))

	mustRepair(t)
	before := testkit.ReadFile(t, path)
	_, result := mustRepair(t)
	testassert.False(t, result.Changed, "repair rewrote a valid file: %+v", result)
	testassert.Eq(t, testkit.ReadFile(t, path), before, "repair changed a valid file")
}

func TestOverlayUnknownKeysMergeAndSurviveASave(t *testing.T) {
	r := setupRepo(t)
	writeJSONFile(t, r.scope, scopeDocument(t))
	writeJSONFile(t, r.overlay, map[string]any{
		"tui":                map[string]any{"refresh": 45, "future": true},
		"future_top":         map[string]any{"x": 1},
		"orchestrator_agent": false,
		"kanban_agent":       "newagent",
		"models":             map[string]any{"orchestrator": "old", "kanban": map[string]any{"newagent": map[string]any{"large_model": "m"}}},
	})
	cfg := mustLoad(t, false)
	testassert.Eq(t, cfg.TUI.Refresh, 45, "known overlay values stopped applying")
	sources := map[string]string{}
	for _, item := range cfg.Ignored {
		sources[item.PathString()] = item.Source
	}
	for _, p := range []string{"future_top", "tui.future", "models.kanban.newagent", "orchestrator_agent", "models.orchestrator"} {
		testassert.Eq(t, sources[p], r.overlay, "%s must name the overlay as its source", p)
	}

	baseline := mustReadOverlay(t, r.overlay)
	edited := CloneOverlay(baseline)
	OverlaySet(edited, 60, "tui", "refresh")
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(r.overlay, edited, baseline)), "an overlay with unknown keys must be saveable")
	saved := readScope(t, r.overlay)
	for _, p := range [][]string{{"orchestrator_agent"}, {"models", "orchestrator"}, {"future_top", "x"}, {"tui", "future"}, {"kanban_agent"}, {"models", "kanban", "newagent", "large_model"}} {
		testassert.True(t, testassert.OkOf(jsonPath(saved, p...)), "overlay save lost %v", p)
	}

	testassert.NoErr(t, testassert.ErrOf(Save(mustLoadScope(t, false))))
	scopeSaved := readScope(t, r.scope)
	for _, p := range [][]string{{"future_top"}, {"tui", "future"}} {
		testassert.False(t, testassert.OkOf(jsonPath(scopeSaved, p...)), "overlay content %v leaked into the scope file", p)
	}
}

func TestOverlayForbiddenKeysStillFail(t *testing.T) {
	r := setupRepoScope(t)
	writeJSONFile(t, r.overlay, map[string]any{"schema_version": 1, "future_top": true})
	testassert.ErrContains(t, testassert.ErrOf(Load(true)), "schema_version", "a forbidden key must still fail next to unknown keys")
}

func TestStrictPlacesStayStrict(t *testing.T) {

	data, err := embeddedAgentFS.ReadFile("agents/codex.json")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(parseAgentDefinitionFile("codex.json", "codex", data)), "the unmodified embedded definition must parse")
	doc := readEmbeddedDoc(t, "codex")
	doc["future_key"] = true
	testassert.ErrContains(t, testassert.ErrOf(parseAgentDoc(t, "codex", doc)), "future_key", "an embedded definition accepted an unknown key")
}

func TestAgentKeysMatchExactly(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{"codex": map[string]any{"Config_dir": "/opt/evil/codex"}}
	writeScope(t, doc)
	cfg := mustLoad(t, false)
	testassert.Eq(t, cfg.Agents["codex"].ConfigDir, "", "a key spelled with another case changed config_dir")
	testassert.DeepEq(t, ignoredPaths(cfg), []string{"agents.codex.Config_dir"})
}

func TestReviewRoleExtrasSurviveTheFold(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	OverlaySet(doc, map[string]any{"model": "m", "future": map[string]any{"a": 1}}, "models", "review_roles", "PMQA")
	path := writeScope(t, doc)
	cfg := mustLoad(t, false)
	testassert.DeepEq(t, ignoredPaths(cfg), []string{"models.review_roles.PMQA.future"})
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	testassert.True(t, testassert.OkOf(jsonPath(readScope(t, path), "models", "review_roles", "PMQA", "future", "a")), "an unknown field of a current role was lost on save")

	legacy := scopeDocument(t)
	OverlaySet(legacy, map[string]any{"model": "m", "future": "x"}, "models", "review_roles", "PM")
	writeJSONFile(t, path, legacy)
	cfg = mustLoad(t, false)
	testassert.DeepEq(t, ignoredPaths(cfg), []string{"models.review_roles.PM.future"})
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	v, _ := jsonPath(readScope(t, path), "models", "review_roles", "PM", "future")
	testassert.Eq(t, v, any("x"), "an unknown field of a legacy role must stay at its own path")

	raw := map[string]any{"models": map[string]any{"review_roles": map[string]any{"PM": map[string]any{"model": "m", "future": "x"}}}}
	FoldLegacyReviewRoleKeys(raw)
	testassert.False(t, testassert.OkOf(jsonPath(raw, "models", "review_roles", "PMQA", "future")), "an unknown field of a legacy role must not join the current role")
	v, _ = jsonPath(raw, "models", "review_roles", "PM", "future")
	testassert.Eq(t, v, any("x"), "the fold must keep the unknown field of a legacy role at its path")

	both := map[string]any{"models": map[string]any{"review_roles": map[string]any{
		"PM":   map[string]any{"model": "m", "future": "legacy"},
		"PMQA": map[string]any{"future": "current"},
	}}}
	FoldLegacyReviewRoleKeys(both)
	v, _ = jsonPath(both, "models", "review_roles", "PMQA", "future")
	testassert.Eq(t, v, any("current"), "the current role's own field must stay")
	v, _ = jsonPath(both, "models", "review_roles", "PM", "future")
	testassert.Eq(t, v, any("legacy"), "the legacy role's own field must stay")
}

func TestFlatLegacyOverlayKeepsUnknownRolePath(t *testing.T) {
	r := setupRepo(t)
	writeJSONFile(t, r.scope, scopeDocument(t))
	writeJSONFile(t, r.overlay, map[string]any{"reviewers": map[string]any{"PMQA": "codex", "FutureRole": "codex"}})
	cfg := mustLoad(t, false)
	testassert.DeepEq(t, ignoredPaths(cfg), []string{"reviewers.FutureRole"}, "the ignored path must be the one in the file")
	testassert.Eq(t, cfg.Ignored[0].Source, r.overlay)
}

func TestOverlayWithOnlyUnknownTUIKeysOverAScopeWithoutTUI(t *testing.T) {
	r := setupRepo(t)
	scope := scopeDocument(t)
	delete(scope, "tui")
	writeJSONFile(t, r.scope, scope)
	writeJSONFile(t, r.overlay, map[string]any{"tui": map[string]any{"future": true}})
	cfg := mustLoad(t, false)
	testassert.Eq(t, cfg.TUI, DefaultTUI())
	testassert.DeepEq(t, ignoredPaths(cfg), []string{"tui.future"})
}

func TestClearingAnEntrysKnownKeyKeepsItsUnknownSections(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{"claude": map[string]any{"config_dir": "~/my-claude", "session": map[string]any{"Mode": "generated"}}}
	path := writeScope(t, doc)
	cfg := mustLoad(t, false)
	delete(cfg.Agents, "claude")
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	saved := readScope(t, path)
	v, _ := jsonPath(saved, "agents", "claude", "session", "Mode")
	testassert.Eq(t, v, any("generated"), "the unknown content of a cleared entry was lost")
	testassert.False(t, testassert.OkOf(jsonPath(saved, "agents", "claude", "config_dir")), "the cleared config_dir is still in the file")
}

func TestServerAndProjectUnknownKeysAreIgnoredAndListed(t *testing.T) {
	for _, withKnown := range []bool{true, false} {
		setupHome(t)
		writeScope(t, documentWithServerUnknowns(t, withKnown))
		cfg := mustLoad(t, false)
		testassert.DeepEq(t, ignoredPaths(cfg), []string{"project.extra", "server.token"}, "withKnown=%v", withKnown)
		if withKnown {
			testassert.Eq(t, cfg.Server.URL, "http://127.0.0.1:7979")
			testassert.Eq(t, cfg.Project.Name, "demo")
		}
	}
}

func TestSaveKeepsServerAndProjectUnknownKeys(t *testing.T) {

	for _, withKnown := range []bool{true, false} {
		for name, save := range saveWriters() {
			t.Run(name, func(t *testing.T) {
				setupHome(t)
				path := writeScope(t, documentWithServerUnknowns(t, withKnown))
				testassert.NoErr(t, save(mustLoad(t, false)))
				saved := readScope(t, path)
				assertSavedPaths(t, saved, serverUnknownCases)
				if withKnown {
					v, _ := jsonPath(saved, "server", "url")
					testassert.Eq(t, v, any("http://127.0.0.1:7979"), "server.url changed on save")
				}
				testassert.NoErr(t, testassert.ErrOf(Load(false)), "saved file does not load")
			})
		}
	}
}

func TestOverlayServerAndProjectUnknownKeysMergeAndSurviveASave(t *testing.T) {
	r := setupRepo(t)
	writeJSONFile(t, r.scope, scopeDocument(t))
	writeJSONFile(t, r.overlay, map[string]any{
		"server":  map[string]any{"url": "http://127.0.0.1:7979", "token": "t"},
		"project": map[string]any{"name": "demo", "extra": true},
	})
	cfg := mustLoad(t, false)
	testassert.Eq(t, cfg.Server.URL, "http://127.0.0.1:7979")
	testassert.Eq(t, cfg.Project.Name, "demo")
	sources := map[string]string{}
	for _, item := range cfg.Ignored {
		sources[item.PathString()] = item.Source
	}
	for _, p := range []string{"server.token", "project.extra"} {
		testassert.Eq(t, sources[p], r.overlay, "%s must name the overlay as its source", p)
	}

	baseline := mustReadOverlay(t, r.overlay)
	edited := CloneOverlay(baseline)
	OverlaySet(edited, "http://127.0.0.1:8080", "server", "url")
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(r.overlay, edited, baseline)))
	saved := readScope(t, r.overlay)
	for _, p := range [][]string{{"server", "token"}, {"project", "extra"}, {"project", "name"}} {
		testassert.True(t, testassert.OkOf(jsonPath(saved, p...)), "overlay save lost %v", p)
	}
	v, _ := jsonPath(saved, "server", "url")
	testassert.Eq(t, v, any("http://127.0.0.1:8080"), "overlay edit not written")
}

func TestServerAndProjectKnownValuesStayChecked(t *testing.T) {
	setupHome(t)
	for _, tc := range []struct {
		path  []string
		value any
	}{
		{[]string{"server", "url"}, "ftp://example.test"},
		{[]string{"project", "name"}, "1bad name"},
	} {
		doc := documentWithServerUnknowns(t, false)
		OverlaySet(doc, tc.value, tc.path...)
		writeScope(t, doc)
		testassert.Err(t, testassert.ErrOf(Load(false)), "invalid %v accepted beside unknown key", tc.path)
	}
}

func TestJSONTreeParsingAndOrderPreservation(t *testing.T) {
	t.Run("rejects trailing JSON", func(t *testing.T) {
		for _, raw := range []string{`{"a":1} {"b":2}`, `{"a":1} 42`, `{"a":1} ]`} {
			_, err := parseJSONTree([]byte(raw))
			testassert.Err(t, err, "expected trailing JSON error for %q", raw)
		}
	})

	t.Run("toAny preserves json.Number matching decodeJSON", func(t *testing.T) {
		raw := []byte(`{"n":42,"arr":[1,2.5],"nested":{"v":100}}`)
		tree, err := parseJSONTree(raw)
		testassert.NoErr(t, err, "parseJSONTree")
		decoded, err := decodeJSON(raw)
		testassert.NoErr(t, err, "decodeJSON")
		got := tree.toAny()
		testassert.True(t, reflect.DeepEqual(got, decoded), "tree.toAny() = %#v, decodeJSON = %#v", got, decoded)
		obj := got.(map[string]any)
		_, isNum := obj["n"].(json.Number)
		testassert.True(t, isNum, "expected json.Number, got %T", obj["n"])
	})

	t.Run("deduplicates keys and deletePath prunes empty parents", func(t *testing.T) {
		tree, err := parseJSONTree([]byte(`{"first":1,"dup":"old","keep":{"only":2},"dup":"new","last":3}`))
		testassert.NoErr(t, err, "parseJSONTree")
		testassert.Eq(t, string(tree.render(nil)), `{"first":1,"dup":"new","keep":{"only":2},"last":3}`)
		testassert.True(t, tree.deletePath(true, "keep", "only"))
		testassert.True(t, tree.deleteKey("dup"))
		testassert.Eq(t, string(tree.render(nil)), `{"first":1,"last":3}`)
	})

	t.Run("Repair keeps struct key order when pruning execution tier keys", func(t *testing.T) {
		setupHome(t)
		cfgPath := writeRawScope(t, `{
			"schema_version": 1, "welcome_complete": true, "kanban_agent": "codex", "launcher": "foreground",
			"reviewers": {"large":{"PMQA":"codex","Security":"codex"},"small":{"PMQA":"codex","Security":"codex"}},
			"future_top": "keep"
		}`)
		_, result := mustRepair(t)
		testassert.True(t, result.Changed)
		text := testkit.ReadFile(t, cfgPath)
		testassert.True(t,
			strings.Index(text, `"schema_version"`) < strings.Index(text, `"welcome_complete"`) &&
				strings.Index(text, `"welcome_complete"`) < strings.Index(text, `"future_top"`),
			"Repair must keep declaration order with unknown keys appended:\n%s", text)
	})
}

func TestJSONTreeUnifiedDocumentOperations(t *testing.T) {
	t.Run("merge preserves order and canonical format matches MarshalIndent", func(t *testing.T) {
		base, err := parseJSONTree([]byte(`{"z":1,"nested":{"b":2,"a":3},"a":"base"}`))
		testassert.NoErr(t, err, "parse base")
		overlay, err := parseJSONTree([]byte(`{"nested":{"c":4,"b":20},"m":"added"}`))
		testassert.NoErr(t, err, "parse overlay")

		merged := base.merge(overlay)
		testassert.Eq(t, string(merged.render(nil)), `{"z":1,"nested":{"b":20,"a":3,"c":4},"a":"base","m":"added"}`)
		testassert.Eq(t, string(base.render(nil)), `{"z":1,"nested":{"b":2,"a":3},"a":"base"}`)
		testassert.Eq(t, string(overlay.render(nil)), `{"nested":{"c":4,"b":20},"m":"added"}`)

		canonical, err := merged.formatCanonicalIndent()
		testassert.NoErr(t, err, "formatCanonicalIndent")
		want, err := json.MarshalIndent(merged.toAny(), "", "  ")
		testassert.NoErr(t, err, "MarshalIndent")
		want = append(want, '\n')
		testassert.Eq(t, string(canonical), string(want))

		reordered, err := parseJSONTree([]byte(`{"m":"added","a":"base","nested":{"c":4,"a":3,"b":20},"z":1}`))
		testassert.NoErr(t, err, "parse reordered")
		testassert.True(t, merged.equal(reordered))
		testassert.False(t, merged.equal(base))
	})

	t.Run("Repair treats reordered valid config as unchanged without backup", func(t *testing.T) {
		setupHome(t)
		baseDoc, err := DocumentFromConfig(DefaultConfig())
		testassert.NoErr(t, err, "DocumentFromConfig")
		baseTree, err := treeFromObject(baseDoc)
		testassert.NoErr(t, err, "treeFromObject")
		slices.Reverse(baseTree.keys)
		raw, err := baseTree.formatIndent()
		testassert.NoErr(t, err, "formatIndent")
		writeRawScope(t, string(raw))

		_, result := mustRepair(t)
		testassert.False(t, result.Changed)
		testassert.Eq(t, result.BackupPath, "")
	})

	t.Run("layered Load and SaveOverlayIfUnchanged preserve canonical overlay order and source attribution", func(t *testing.T) {
		r := setupRepoScope(t)
		writeScope(t, documentWithUnknowns(t))
		baseline, err := ReadOverlayFile(r.overlay)
		testassert.NoErr(t, err, "ReadOverlayFile")
		edited := map[string]any{
			"z_future_overlay": "keep",
			"launcher":         "foreground",
			"a_future_overlay": 7,
		}
		savedPath, err := SaveOverlayIfUnchanged(r.overlay, edited, baseline)
		testassert.NoErr(t, err, "SaveOverlayIfUnchanged")
		savedText := testkit.ReadFile(t, savedPath)
		testassert.True(t,
			strings.Index(savedText, `"a_future_overlay"`) < strings.Index(savedText, `"launcher"`) &&
				strings.Index(savedText, `"launcher"`) < strings.Index(savedText, `"z_future_overlay"`),
			"overlay must retain canonical key order:\n%s", savedText)

		loaded, err := Load(false)
		testassert.NoErr(t, err, "Load")
		testassert.Eq(t, loaded.Launcher, "foreground")
		sources := map[string]string{}
		for _, item := range loaded.Ignored {
			sources[item.PathString()] = item.Source
		}
		testassert.Eq(t, sources["a_future_overlay"], r.overlay)
		testassert.Eq(t, sources["z_future_overlay"], r.overlay)
		testassert.Eq(t, sources["future_top"], "")
	})
}

func TestAgentModelSchemaCachingAndSync(t *testing.T) {
	t.Run("shared cached schema avoids per-agent allocations in validate and scan", func(t *testing.T) {
		origDirs := AgentDefinitionDirs
		AgentDefinitionDirs = func() []AgentDefinitionDir { return nil }
		t.Cleanup(func() {
			AgentDefinitionDirs = origDirs
			ReloadAgentDefinitions()
		})
		ReloadAgentDefinitions()

		first := currentAgentModelSchema()
		second := currentAgentModelSchema()
		testassert.True(t, first == second, "unchanged registry must reuse cached agentModelSchema")

		kanbanProvided := map[string]any{
			"codex":  map[string]any{"routine_model": "gpt-5", "routine_effort": "medium", "hard_model": "gpt-5", "hard_effort": "high"},
			"claude": map[string]any{"routine_model": "sonnet", "routine_effort": "medium", "hard_model": "opus", "hard_effort": "high"},
			"cursor": map[string]any{"routine_model": "auto", "hard_model": "auto"},
		}
		reviewProvided := map[string]any{
			"codex":  map[string]any{"model": "gpt-5", "effort": "high"},
			"claude": map[string]any{"model": "opus", "effort": "high"},
			"cursor": map[string]any{"model": "auto"},
		}
		modelsObj := map[string]any{
			"kanban": kanbanProvided,
			"review": reviewProvided,
			"chat": map[string]any{
				"codex":  map[string]any{"model": "gpt-5", "effort": "high"},
				"cursor": map[string]any{"model": "auto"},
			},
		}

		kanbanDest := DefaultModels().Kanban
		reviewDest := DefaultModels().Review
		kanbanAllocs := testing.AllocsPerRun(20, func() {
			err := validateAgentModelSection("kanban", kanbanProvided, first.kanban, true,
				func(agent string) map[string]string { return kanbanDest[agent] },
				nil,
			)
			if err != nil {
				t.Fatalf("validate kanban: %v", err)
			}
		})
		testassert.Eq(t, int(kanbanAllocs), 0, "validateAgentModelSection(kanban) should not allocate")

		reviewAllocs := testing.AllocsPerRun(20, func() {
			err := validateAgentModelSection("review", reviewProvided, first.review, false,
				func(agent string) map[string]string { return reviewDest[agent] },
				nil,
			)
			if err != nil {
				t.Fatalf("validate review: %v", err)
			}
		})
		testassert.Eq(t, int(reviewAllocs), 0, "validateAgentModelSection(review) should not allocate")

		noopAdd := func(string, any, ...string) {}
		scanAllocs := testing.AllocsPerRun(20, func() {
			scanModels(modelsObj, noopAdd)
		})
		testassert.Eq(t, int(scanAllocs), 0, "scanModels should reuse cached schema without allocating")
	})

	t.Run("schema updates dynamically with agent registry changes", func(t *testing.T) {
		_, dir := withTempAgentDir(t)

		plainDoc := minimalExternalAgentDoc("custom_plain")
		plainDoc["args"].(map[string]any)["start"] = []string{"--model", "{model}"}
		plainDoc["models"] = map[string]any{"defaults": map[string]any{"large_model": "m-large", "small_model": "m-small"}}
		writeAgentJSON(t, dir, "custom_plain", plainDoc)

		revDoc := minimalExternalAgentDoc("custom_rev")
		revDoc["args"].(map[string]any)["review"] = []string{"--review", "--model", "{model}", "--effort", "{effort}", "{instruction}"}
		revDoc["review"] = map[string]any{
			"last_message_report": true,
			"cwd":                 "root",
			"output_name":         "out.txt",
			"stdin":               "none",
			"path":                "custom_rev-review",
			"output":              map[string]any{"source": "stdout", "parse": "raw"},
		}
		reviewerPath := writeAgentJSON(t, dir, "custom_rev", revDoc)

		doc := minimalPayload(nil)
		doc["models"] = map[string]any{
			"kanban": map[string]any{
				"custom_plain": map[string]any{"routine_model": "m1", "routine_effort": "high"},
				"custom_rev":   map[string]any{"routine_model": "m2", "routine_effort": "high"},
			},
			"review": map[string]any{
				"custom_plain": map[string]any{"model": "m1"},
				"custom_rev":   map[string]any{"model": "m2", "effort": "high"},
			},
			"chat": map[string]any{
				"custom_plain": map[string]any{"model": "m1", "effort": "high"},
				"custom_rev":   map[string]any{"model": "m2", "effort": "high"},
			},
		}
		cfg, err := Validate(doc)
		testassert.NoErr(t, err, "Validate with custom agents")
		testassert.Eq(t, cfg.Models.Kanban["custom_plain"]["routine_model"], "m1")
		testassert.Eq(t, cfg.Models.Kanban["custom_rev"]["routine_effort"], "high")
		testassert.Eq(t, cfg.Models.Review["custom_rev"]["effort"], "high")
		testassert.Eq(t, cfg.Models.Chat["custom_rev"]["effort"], "high")

		kinds := map[string]string{}
		for _, item := range cfg.Ignored {
			kinds[item.PathString()] = item.Kind
		}
		testassert.Eq(t, kinds["models.kanban.custom_plain.routine_effort"], IgnoredField)
		testassert.Eq(t, kinds["models.review.custom_plain"], IgnoredAgent)
		testassert.Eq(t, kinds["models.chat.custom_plain.effort"], IgnoredField)
		testassert.Eq(t, kinds["models.kanban.custom_rev.routine_effort"], "")
		testassert.Eq(t, kinds["models.review.custom_rev"], "")

		testassert.NoErr(t, os.Remove(reviewerPath), "remove custom_rev")
		cfgAfter, err := Validate(doc)
		testassert.NoErr(t, err, "Validate after removing custom_rev")
		afterKinds := map[string]string{}
		for _, item := range cfgAfter.Ignored {
			afterKinds[item.PathString()] = item.Kind
		}
		testassert.Eq(t, afterKinds["models.kanban.custom_rev"], IgnoredAgent)
		testassert.Eq(t, afterKinds["models.review.custom_rev"], IgnoredAgent)
		testassert.Eq(t, afterKinds["models.chat.custom_rev"], IgnoredAgent)
	})

	t.Run("validateModels derives default models and schema from a single registry snapshot", func(t *testing.T) {
		shareDir := t.TempDir()
		agentsDir := filepath.Join(shareDir, AgentDefinitionsDirName)
		testassert.NoErr(t, os.MkdirAll(agentsDir, 0o755), "mkdir agents")

		calls := 0
		origDirs := AgentDefinitionDirs
		AgentDefinitionDirs = func() []AgentDefinitionDir {
			calls++
			if calls == 2 {
				doc := minimalExternalAgentDoc("hot_agent")
				doc["args"].(map[string]any)["review"] = []string{"--review", "--model", "{model}", "--effort", "{effort}", "{instruction}"}
				doc["review"] = map[string]any{
					"last_message_report": true,
					"cwd":                 "root",
					"output_name":         "out.txt",
					"stdin":               "none",
					"path":                "hot_agent-review",
					"output":              map[string]any{"source": "stdout", "parse": "raw"},
				}
				writeAgentJSON(t, agentsDir, "hot_agent", doc)
			}
			return []AgentDefinitionDir{{Source: AgentSourceGlobal, Root: shareDir, Path: agentsDir}}
		}
		t.Cleanup(func() {
			AgentDefinitionDirs = origDirs
			ReloadAgentDefinitions()
		})
		ReloadAgentDefinitions()

		rawModels := map[string]any{
			"kanban": map[string]any{"hot_agent": map[string]any{"routine_model": "m-hot"}},
			"review": map[string]any{"hot_agent": map[string]any{"model": "m-hot", "effort": "high"}},
		}
		firstModels, err := validateModels(rawModels)
		testassert.NoErr(t, err, "first validateModels must not panic or fail")
		testassert.Eq(t, calls, 1, "validateModels must read the agent registry once per call")
		_, presentFirst := firstModels.Kanban["hot_agent"]
		testassert.False(t, presentFirst, "hot_agent was absent in snapshot 1")

		secondModels, err := validateModels(rawModels)
		testassert.NoErr(t, err, "second validateModels with hot_agent present")
		testassert.Eq(t, calls, 2)
		testassert.Eq(t, secondModels.Kanban["hot_agent"]["routine_model"], "m-hot")
		testassert.Eq(t, secondModels.Review["hot_agent"]["model"], "m-hot")
	})
}

func TestDisplayAndTreeDirectConversion(t *testing.T) {
	t.Run("treeFromObject matches JSON roundtrip without re-parsing", func(t *testing.T) {
		input := map[string]any{
			"str":    "hello",
			"bool":   true,
			"nil":    nil,
			"int":    7,
			"int64":  int64(9),
			"float":  2.5,
			"num":    json.Number("42"),
			"strs":   []string{"a", "b"},
			"list":   []any{1, "x", map[string]any{"k": false}},
			"nested": map[string]any{"b": 2, "a": 1},
		}
		direct, err := treeFromObject(input)
		testassert.NoErr(t, err, "treeFromObject")
		encoded, err := json.Marshal(input)
		testassert.NoErr(t, err, "json.Marshal")
		parsed, err := parseJSONTree(encoded)
		testassert.NoErr(t, err, "parseJSONTree")
		testassert.True(t, direct.equal(parsed))
		testassert.Eq(t, string(direct.render(nil)), string(parsed.render(nil)))
	})

	t.Run("LoadWithDisplay handles layered unknown roles and agent fields on jsonTree", func(t *testing.T) {
		r := setupRepoScope(t)
		scopeDoc := documentWithUnknowns(t)
		scopeDoc["kanban_agent"] = "future_agent"
		scopeDoc["agents"] = map[string]any{
			"claude": map[string]any{"config_dir": "~/c", "future_flag": true},
			"ghost":  map[string]any{"future_only": 1},
		}
		writeScope(t, scopeDoc)
		writeJSONFile(t, r.overlay, map[string]any{
			"kanban_agents": map[string]any{"large": "future_agent"},
			"reviewers":     map[string]any{"PM": "future_agent"},
			"tui":           map[string]any{"future_tui": 1},
		})
		layered, err := LoadWithDisplay(false)
		testassert.NoErr(t, err, "LoadWithDisplay")
		testassert.Eq(t, layered.Loaded.KanbanAgent, "future_agent")
		testassert.Eq(t, layered.Display.KanbanAgent, defaultAgentName())
		testassert.Eq(t, layered.Display.Agents["claude"].ConfigDir, "~/c")
		_, hasGhost := layered.Display.Agents["ghost"]
		testassert.False(t, hasGhost)
	})

	t.Run("SaveOverlayIfUnchanged syncs normalized overlay back on success and leaves caller untouched on failure", func(t *testing.T) {
		r := setupRepoScope(t)
		draft := map[string]any{
			"review_stages": map[string]any{"PM": "skip"},
			"install_rules": true,
		}
		_, err := SaveOverlayIfUnchanged(r.overlay, draft, map[string]any{})
		testassert.NoErr(t, err, "first SaveOverlayIfUnchanged")
		testassert.False(t, OverlayHas(draft, "install_rules"), "retired key must be dropped from caller overlay")
		testassert.False(t, OverlayHas(draft, "review_stages", "PM"), "legacy role must be folded in caller overlay")
		pmqa, ok := OverlayGet(draft, "review_stages", "PMQA")
		testassert.True(t, ok)
		testassert.Eq(t, pmqa, any("skip"))

		baseline := CloneOverlay(draft)
		OverlaySet(draft, "foreground", "launcher")
		_, err = SaveOverlayIfUnchanged(r.overlay, draft, baseline)
		testassert.NoErr(t, err, "second SaveOverlayIfUnchanged using synced baseline must not conflict")

		staleDraft := map[string]any{"review_stages": map[string]any{"PM": "required"}}
		_, err = SaveOverlayIfUnchanged(r.overlay, staleDraft, map[string]any{})
		testassert.Err(t, err, "stale baseline must fail")
		testassert.True(t, OverlayHas(staleDraft, "review_stages", "PM"), "failed save must not mutate caller overlay")
	})
}

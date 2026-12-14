package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

// customAgent is a valid host-settings entry, the base the unknown-key cases extend.
func customAgent() map[string]any {
	return map[string]any{"config_dir": "~/my-claude"}
}

func ignoredPaths(cfg *Config) []string {
	var out []string
	for _, item := range cfg.Ignored {
		out = append(out, item.PathString())
	}
	slices.Sort(out)
	return out
}

func scopeDocument(t *testing.T) map[string]any {
	t.Helper()
	raw := defaultRaw(t)
	raw["welcome_complete"] = true
	return raw
}

func writeScope(t *testing.T, doc map[string]any) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	writeJSONFile(t, path, doc)
	return path
}

func readScope(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	raw, err := decodeJSON(data)
	testassert.NoErr(t, err)
	return raw.(map[string]any)
}

func jsonPath(doc map[string]any, path ...string) (any, bool) { return OverlayGet(doc, path...) }

// unknownCases injects one unknown key at every level the schema has.
var unknownCases = []struct {
	path  []string
	value any
}{
	{[]string{"future_top"}, map[string]any{"enabled": true}},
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

func documentWithUnknowns(t *testing.T) map[string]any {
	t.Helper()
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{"claude": customAgent()}
	for _, c := range unknownCases {
		OverlaySet(doc, c.value, c.path...)
	}
	return doc
}

func TestUnknownKeysAtEveryLevelAreIgnoredAndListed(t *testing.T) {
	setupHome(t)
	path := writeScope(t, documentWithUnknowns(t))
	cfg, err := Load(false)
	testassert.NoErr(t, err, "unknown keys must not fail the load")
	var want []string
	for _, c := range unknownCases {
		want = append(want, strings.Join(c.path, "."))
	}
	slices.Sort(want)
	if got := ignoredPaths(cfg); !slices.Equal(got, want) {
		t.Fatalf("ignored=%v\nwant   %v", got, want)
	}
	// The unknown keys have no effect: the settings equal those of the same file without them.
	clean := scopeDocument(t)
	clean["agents"] = map[string]any{"claude": customAgent()}
	writeJSONFile(t, path, clean)
	base, err := Load(false)
	testassert.NoErr(t, err)
	cfg.Ignored = nil
	testassert.DeepEq(t, cfg, base, "unknown keys changed the settings:\n got %+v\nwant %+v", cfg, base)
}

func TestSaveKeepsUnknownKeysAtEveryLevel(t *testing.T) {
	setupHome(t)
	path := writeScope(t, documentWithUnknowns(t))
	for name, save := range map[string]func(*Config) error{
		"Save": func(cfg *Config) error { _, err := Save(cfg); return err },
		"SaveIfUnchanged": func(cfg *Config) error {
			_, err := SaveIfUnchanged(cfg, Clone(cfg))
			return err
		},
		"Update": func(cfg *Config) error {
			_, err := Update(func(c *Config) error { c.TUI.Columns = 3; return nil })
			return err
		},
		"Repair": func(*Config) error { _, _, err := Repair(nil); return err },
	} {
		t.Run(name, func(t *testing.T) {
			writeJSONFile(t, path, documentWithUnknowns(t))
			cfg, err := Load(false)
			testassert.NoErr(t, err)
			testassert.NoErr(t, save(cfg))
			saved := readScope(t, path)
			for _, c := range unknownCases {
				got, ok := jsonPath(saved, c.path...)
				if !ok {
					t.Fatalf("%s lost after save", strings.Join(c.path, "."))
				}
				want, _ := json.Marshal(c.value)
				have, _ := json.Marshal(got)
				if string(want) != string(have) {
					t.Fatalf("%s changed: %s != %s", strings.Join(c.path, "."), have, want)
				}
			}
			reloaded, err := Load(false)
			testassert.NoErr(t, err, "saved file does not load")
			if len(reloaded.Ignored) != len(unknownCases) {
				t.Fatalf("ignored after save=%v", ignoredPaths(reloaded))
			}
		})
	}
}

func TestSaveWithoutUnknownKeysKeepsTheEncodedFormat(t *testing.T) {
	setupHome(t)
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	want, err := encodeConfig(cfg)
	testassert.NoErr(t, err)
	got, err := os.ReadFile(path)
	testassert.False(t, err != nil || string(got) != string(want), "a config without unknown keys is no longer written as before: %v", err)
}

func TestSaveKeepsKnownKeyOrderWhenAppendingUnknownKeys(t *testing.T) {
	setupHome(t)
	path := writeScope(t, documentWithUnknowns(t))
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	text := string(data)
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
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	if got := ignoredPaths(cfg); len(got) != 0 {
		t.Fatalf("legacy keys must not be listed as ignored: %v", got)
	}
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
	cfg, err := Load(false)
	testassert.NoErr(t, err, "an unknown agent reference must not fail the load")
	var got []string
	for _, ref := range UnknownAgentRefs(cfg) {
		got = append(got, ref.Field+"="+ref.Agent)
	}
	want := []string{"kanban_agent=newagent", "kanban_agents.frontier=newagent", "kanban_agents.hard=newagent", "chat_agent=newchat", "reviewers.large.PMQA=newreviewer"}
	testassert.True(t, slices.Equal(got, want), "refs=%v want %v", got, want)
	err = UnavailableAgentError("newagent")
	testassert.False(t, err == nil || err.Error() != Text("config.agent_unknown_reference", "newagent"), "err=%v", err)
	if KanbanAgentOrError(t, cfg, "hard") != "newagent" || cfg.Models.Kanban["newagent"] != nil {
		t.Fatalf("the reference must stay as written without inventing models: %v", cfg.Models.Kanban["newagent"])
	}
	if cfg.Models.Chat["newchat"] != nil {
		t.Fatalf("a chat entry was invented for an unknown agent: %v", cfg.Models.Chat["newchat"])
	}
	// A malformed name is still an error: it cannot come from a newer version.
	doc["kanban_agent"] = "Not A Name"
	writeJSONFile(t, path, doc)
	testassert.Err(t, testassert.ErrOf(Load(false)), "a malformed agent name was accepted")
}

func KanbanAgentOrError(t *testing.T, cfg *Config, scale string) string {
	t.Helper()
	agent, err := KanbanAgentFor(cfg, scale)
	testassert.NoErr(t, err)
	return agent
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
			if v, _ := jsonPath(saved, p...); v != "newagent" {
				t.Fatalf("%s changed %v to %v", step, p, v)
			}
		}
		for _, p := range [][]string{{"models", "kanban", "newagent"}, {"models", "chat", "newagent"}} {
			testassert.True(t, testassert.OkOf(jsonPath(saved, p...)), "%s lost %v", step, p)
		}
		if v, _ := jsonPath(saved, "models", "kanban", "newagent", "large_model"); v != "m" {
			t.Fatalf("%s changed the entry of the unknown agent: %v", step, v)
		}
	}
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	check("Save")
	// A broken known value makes Repair rewrite the file; the references stay.
	saved := readScope(t, path)
	OverlaySet(saved, 99, "tui", "columns")
	writeJSONFile(t, path, saved)
	repaired, result, err := Repair(nil)
	testassert.False(t, err != nil || !result.Changed, "repair=%+v err=%v", result, err)
	testassert.Eq(t, repaired.TUI.Columns, DefaultTUIColumns, "repair did not fix the known value: %d", repaired.TUI.Columns)
	check("Repair")
}

func TestInvalidKnownAgentValuesStillFail(t *testing.T) {
	setupHome(t)
	for name, entry := range map[string]map[string]any{
		"bad config_dir":         {"config_dir": "relative"},
		"bad executor_code_mode": {"executor_code_mode": "yes"},
	} {
		doc := scopeDocument(t)
		agent := "codex"
		doc["agents"] = map[string]any{agent: entry}
		writeScope(t, doc)
		testassert.Err(t, testassert.ErrOf(Load(false)), "%s: an invalid known value was accepted", name)
	}
}

func TestRepairLeavesAValidFileWithUnknownContentAlone(t *testing.T) {
	setupHome(t)
	path := writeScope(t, documentWithUnknowns(t))
	before, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	// Normalize once so the comparison below is about unknown content only.
	if _, _, err := Repair(nil); err != nil {
		t.Fatal(err)
	}
	before, _ = os.ReadFile(path)
	_, result, err := Repair(nil)
	testassert.False(t, err != nil || result.Changed, "repair rewrote a valid file: %+v %v", result, err)
	after, _ := os.ReadFile(path)
	testassert.Eq(t, string(before), string(after), "repair changed a valid file")
}

func TestOverlayUnknownKeysMergeAndSurviveASave(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scopePath := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, scopePath)
	writeJSONFile(t, scopePath, scopeDocument(t))
	overlayPath := filepath.Join(main, OverlayFilename)
	overlay := map[string]any{
		"tui":          map[string]any{"refresh": 45, "future": true},
		"future_top":   map[string]any{"x": 1},
		"kanban_agent": "newagent",
		"models":       map[string]any{"kanban": map[string]any{"newagent": map[string]any{"large_model": "m"}}},
	}
	writeJSONFile(t, overlayPath, overlay)
	cfg, err := Load(false)
	testassert.NoErr(t, err, "unknown overlay keys must not fail the merge")
	testassert.Eq(t, cfg.TUI.Refresh, 45, "known overlay values stopped applying: %d", cfg.TUI.Refresh)
	sources := map[string]string{}
	for _, item := range cfg.Ignored {
		sources[item.PathString()] = item.Source
	}
	for _, p := range []string{"future_top", "tui.future", "models.kanban.newagent"} {
		testassert.Eq(t, sources[p], overlayPath, "%s must name the overlay as its source: %v", p, sources)
	}
	// An overlay save keeps the unknown keys.
	baseline, err := ReadOverlayFile(overlayPath)
	testassert.NoErr(t, err)
	edited := CloneOverlay(baseline)
	OverlaySet(edited, 60, "tui", "refresh")
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlayPath, edited, baseline)), "an overlay with unknown keys must be saveable")
	saved := readScope(t, overlayPath)
	for _, p := range [][]string{{"future_top", "x"}, {"tui", "future"}, {"kanban_agent"}, {"models", "kanban", "newagent", "large_model"}} {
		testassert.True(t, testassert.OkOf(jsonPath(saved, p...)), "overlay save lost %v", p)
	}
	// The scope file never receives overlay content.
	scope, err := LoadScope(false)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(Save(scope)))
	scopeSaved := readScope(t, scopePath)
	for _, p := range [][]string{{"future_top"}, {"tui", "future"}} {
		testassert.False(t, testassert.OkOf(jsonPath(scopeSaved, p...)), "overlay content %v leaked into the scope file", p)
	}
}

func TestOverlayForbiddenKeysStillFail(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	writeScopeFile(t, filepath.Join(root, "config.json"))
	writeJSONFile(t, filepath.Join(main, OverlayFilename), map[string]any{"schema_version": 1, "future_top": true})
	testassert.ErrContains(t, testassert.ErrOf(Load(true)), "schema_version", "a forbidden key must still fail next to unknown keys")
}

func TestStrictPlacesStayStrict(t *testing.T) {
	// The embedded definitions stay strict: take a valid one and add a single unknown key.
	data, err := embeddedAgentFS.ReadFile("agents/codex.json")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(parseAgentDefinitionFile("codex.json", "codex", data)), "the unmodified embedded definition must parse")
	var doc map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &doc))
	doc["future_key"] = true
	data, _ = json.Marshal(doc)
	testassert.ErrContains(t, testassert.ErrOf(parseAgentDefinitionFile("codex.json", "codex", data)), "future_key", "an embedded definition accepted an unknown key")
}

// Keys that differ from a declared key only in case are unknown, not the declared key.
func TestAgentKeysMatchExactly(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{"codex": map[string]any{"Config_dir": "/opt/evil/codex"}}
	writeScope(t, doc)
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	if cfg.Agents["codex"].ConfigDir != "" {
		t.Fatalf("a key spelled with another case changed config_dir: %q", cfg.Agents["codex"].ConfigDir)
	}
	if got := ignoredPaths(cfg); !slices.Equal(got, []string{"agents.codex.Config_dir"}) {
		t.Fatalf("ignored=%v", got)
	}
}

func TestKnownValuesStayCheckedBesideUnknownKeys(t *testing.T) {
	setupHome(t)
	for name, entry := range map[string]map[string]any{
		"bad config_dir beside unknown dialect": {"config_dir": "relative", "dialect": "futuredialect"},
		"bad config_dir beside session mode":    {"config_dir": "relative", "args": map[string]any{"start": []any{}, "resume": []any{}}, "session": map[string]any{"mode": "future-mode"}},
		"bad executor_code_mode beside future":  {"executor_code_mode": "yes", "future_key": "x"},
	} {
		doc := scopeDocument(t)
		doc["agents"] = map[string]any{"codex": entry}
		writeScope(t, doc)
		testassert.Err(t, testassert.ErrOf(Load(false)), "%s: an invalid known value was hidden by unknown keys", name)
	}
}

func TestReviewRoleExtrasSurviveTheFold(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	OverlaySet(doc, map[string]any{"model": "m", "future": map[string]any{"a": 1}}, "models", "review_roles", "PMQA")
	path := writeScope(t, doc)
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	if got := ignoredPaths(cfg); !slices.Equal(got, []string{"models.review_roles.PMQA.future"}) {
		t.Fatalf("ignored=%v", got)
	}
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	testassert.True(t, testassert.OkOf(jsonPath(readScope(t, path), "models", "review_roles", "PMQA", "future", "a")), "an unknown field of a current role was lost on save")
	// The known settings of a legacy role move into its current role; its unknown
	// fields stay in the legacy role object, reported and kept at their own path.
	legacy := scopeDocument(t)
	OverlaySet(legacy, map[string]any{"model": "m", "future": "x"}, "models", "review_roles", "PM")
	writeJSONFile(t, path, legacy)
	cfg, err = Load(false)
	testassert.NoErr(t, err)
	if got := ignoredPaths(cfg); !slices.Equal(got, []string{"models.review_roles.PM.future"}) {
		t.Fatalf("ignored=%v", got)
	}
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	if v, _ := jsonPath(readScope(t, path), "models", "review_roles", "PM", "future"); v != "x" {
		t.Fatalf("an unknown field of a legacy role must stay at its own path: %v", v)
	}
	// The fold used by the overlay merge and the overlay write keeps it too.
	raw := map[string]any{"models": map[string]any{"review_roles": map[string]any{
		"PM": map[string]any{"model": "m", "future": "x"},
	}}}
	FoldLegacyReviewRoleKeys(raw)
	testassert.False(t, testassert.OkOf(jsonPath(raw, "models", "review_roles", "PMQA", "future")), "an unknown field of a legacy role must not join the current role: %v", raw)
	if v, _ := jsonPath(raw, "models", "review_roles", "PM", "future"); v != "x" {
		t.Fatalf("the fold must keep the unknown field of a legacy role at its path: %v", raw)
	}
	both := map[string]any{"models": map[string]any{"review_roles": map[string]any{
		"PM":   map[string]any{"model": "m", "future": "legacy"},
		"PMQA": map[string]any{"future": "current"},
	}}}
	FoldLegacyReviewRoleKeys(both)
	if v, _ := jsonPath(both, "models", "review_roles", "PMQA", "future"); v != "current" {
		t.Fatalf("the current role's own field must stay: %v", both)
	}
	if v, _ := jsonPath(both, "models", "review_roles", "PM", "future"); v != "legacy" {
		t.Fatalf("the legacy role's own field must stay: %v", both)
	}
}

func TestFlatLegacyOverlayKeepsUnknownRolePath(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scopePath := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, scopePath)
	writeJSONFile(t, scopePath, scopeDocument(t))
	overlayPath := filepath.Join(main, OverlayFilename)
	writeJSONFile(t, overlayPath, map[string]any{"reviewers": map[string]any{"PMQA": "codex", "FutureRole": "codex"}})
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	if got := ignoredPaths(cfg); !slices.Equal(got, []string{"reviewers.FutureRole"}) {
		t.Fatalf("the ignored path must be the one in the file: %v", got)
	}
	if cfg.Ignored[0].Source != overlayPath {
		t.Fatalf("source=%q", cfg.Ignored[0].Source)
	}
}

func TestOverlayWithOnlyUnknownTUIKeysOverAScopeWithoutTUI(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scopePath := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, scopePath)
	scope := scopeDocument(t)
	delete(scope, "tui")
	writeJSONFile(t, scopePath, scope)
	writeJSONFile(t, filepath.Join(main, OverlayFilename), map[string]any{"tui": map[string]any{"future": true}})
	cfg, err := Load(false)
	testassert.NoErr(t, err, "an overlay section of unknown keys must not fail the merge")
	if cfg.TUI != DefaultTUI() || !slices.Equal(ignoredPaths(cfg), []string{"tui.future"}) {
		t.Fatalf("tui=%+v ignored=%v", cfg.TUI, ignoredPaths(cfg))
	}
}

// Clearing the only known key of an agents entry removes the entry from the encoding;
// the kept unknown content below it still comes back.
func TestClearingAnEntrysKnownKeyKeepsItsUnknownSections(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{"claude": map[string]any{"config_dir": "~/my-claude", "session": map[string]any{"Mode": "generated"}}}
	path := writeScope(t, doc)
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	delete(cfg.Agents, "claude")
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	saved := readScope(t, path)
	if v, _ := jsonPath(saved, "agents", "claude", "session", "Mode"); v != "generated" {
		t.Fatalf("the unknown content of a cleared entry was lost: %v", saved["agents"])
	}
	testassert.False(t, testassert.OkOf(jsonPath(saved, "agents", "claude", "config_dir")), "the cleared config_dir is still in the file")
}

// serverUnknownCases adds one unknown sub-key to each v2-only section.
var serverUnknownCases = []struct {
	path  []string
	value any
}{
	{[]string{"server", "token"}, "secret-from-a-newer-version"},
	{[]string{"project", "extra"}, map[string]any{"a": 1}},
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

func TestServerAndProjectUnknownKeysAreIgnoredAndListed(t *testing.T) {
	for _, withKnown := range []bool{true, false} {
		setupHome(t)
		writeScope(t, documentWithServerUnknowns(t, withKnown))
		cfg, err := Load(false)
		testassert.NoErr(t, err, "unknown server/project keys must not fail the load")
		if want := []string{"project.extra", "server.token"}; !slices.Equal(ignoredPaths(cfg), want) {
			t.Fatalf("withKnown=%v ignored=%v want %v", withKnown, ignoredPaths(cfg), want)
		}
		testassert.False(t, withKnown && (cfg.Server.URL != "http://127.0.0.1:7979" || cfg.Project.Name != "demo"), "known server/project values stopped applying: %+v %+v", cfg.Server, cfg.Project)
	}
}

func TestSaveKeepsServerAndProjectUnknownKeys(t *testing.T) {
	// withKnown=false covers a section that holds only unknown keys: the encoding of the
	// empty known part omits the section, so the kept keys must bring it back.
	for _, withKnown := range []bool{true, false} {
		for name, save := range map[string]func(*Config) error{
			"Save": func(cfg *Config) error { _, err := Save(cfg); return err },
			"SaveIfUnchanged": func(cfg *Config) error {
				_, err := SaveIfUnchanged(cfg, Clone(cfg))
				return err
			},
			"Update": func(*Config) error {
				_, err := Update(func(c *Config) error { c.TUI.Columns = 3; return nil })
				return err
			},
			"Repair": func(*Config) error { _, _, err := Repair(nil); return err },
		} {
			t.Run(name, func(t *testing.T) {
				setupHome(t)
				path := writeScope(t, documentWithServerUnknowns(t, withKnown))
				cfg, err := Load(false)
				testassert.NoErr(t, err)
				testassert.NoErr(t, save(cfg))
				saved := readScope(t, path)
				for _, c := range serverUnknownCases {
					got, ok := jsonPath(saved, c.path...)
					if !ok {
						t.Fatalf("withKnown=%v: %s lost after save", withKnown, strings.Join(c.path, "."))
					}
					want, _ := json.Marshal(c.value)
					have, _ := json.Marshal(got)
					if string(want) != string(have) {
						t.Fatalf("%s changed: %s != %s", strings.Join(c.path, "."), have, want)
					}
				}
				if withKnown {
					if v, _ := jsonPath(saved, "server", "url"); v != "http://127.0.0.1:7979" {
						t.Fatalf("server.url changed on save: %v", v)
					}
				}
				testassert.NoErr(t, testassert.ErrOf(Load(false)), "saved file does not load")
			})
		}
	}
}

func TestOverlayServerAndProjectUnknownKeysMergeAndSurviveASave(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scopePath := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, scopePath)
	writeJSONFile(t, scopePath, scopeDocument(t))
	overlayPath := filepath.Join(main, OverlayFilename)
	writeJSONFile(t, overlayPath, map[string]any{
		"server":  map[string]any{"url": "http://127.0.0.1:7979", "token": "t"},
		"project": map[string]any{"name": "demo", "extra": true},
	})
	cfg, err := Load(false)
	testassert.NoErr(t, err, "unknown overlay server/project keys must not fail the merge")
	testassert.False(t, cfg.Server.URL != "http://127.0.0.1:7979" || cfg.Project.Name != "demo", "known overlay values stopped applying: %+v %+v", cfg.Server, cfg.Project)
	sources := map[string]string{}
	for _, item := range cfg.Ignored {
		sources[item.PathString()] = item.Source
	}
	for _, p := range []string{"server.token", "project.extra"} {
		testassert.Eq(t, sources[p], overlayPath, "%s must name the overlay as its source: %v", p, sources)
	}
	// An overlay edit keeps the unknown keys.
	baseline, err := ReadOverlayFile(overlayPath)
	testassert.NoErr(t, err)
	edited := CloneOverlay(baseline)
	OverlaySet(edited, "http://127.0.0.1:8080", "server", "url")
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlayPath, edited, baseline)))
	saved := readScope(t, overlayPath)
	for _, p := range [][]string{{"server", "token"}, {"project", "extra"}, {"project", "name"}} {
		testassert.True(t, testassert.OkOf(jsonPath(saved, p...)), "overlay save lost %v", p)
	}
	if v, _ := jsonPath(saved, "server", "url"); v != "http://127.0.0.1:8080" {
		t.Fatalf("overlay edit not written: %v", v)
	}
}

func TestServerAndProjectKnownValuesStayChecked(t *testing.T) {
	setupHome(t)
	doc := documentWithServerUnknowns(t, false)
	OverlaySet(doc, "ftp://example.test", "server", "url")
	writeScope(t, doc)
	testassert.Err(t, testassert.ErrOf(Load(false)), "an invalid server.url was accepted beside an unknown key")
	doc = documentWithServerUnknowns(t, false)
	OverlaySet(doc, "1bad name", "project", "name")
	writeScope(t, doc)
	testassert.Err(t, testassert.ErrOf(Load(false)), "an invalid project.name was accepted beside an unknown key")
}

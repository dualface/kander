package config

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/dualface/kander/v2/rules"
)

func TestLegacyInstallRulesLoadCleanlyForBuiltinCustomAndInvalidTypes(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["install_rules"] = "not-a-bool"
	doc["agents"] = map[string]any{
		"codex": map[string]any{"install_rules": false},
		"pi":    map[string]any{"install_rules": 123, "config_dir": "~/my-pi"},
	}
	path := writeScope(t, doc)

	cfg := mustLoad(t, false)
	testassert.Len(t, cfg.Ignored, 0, "legacy install_rules must not produce config_ignored notices")
	testassert.Eq(t, cfg.Agents["pi"].ConfigDir, "~/my-pi", "pi config_dir lost")
	testassert.NoKey(t, cfg.Agents, "codex", "built-in agent entry holding only legacy install_rules stayed")
	testassert.NotContains(t, string(testkit.MarshalJSON(t, cfg)), "install_rules", "config JSON emitted install_rules")

	display, err := LoadWithDisplay(false)
	testassert.NoErr(t, err)
	testassert.Len(t, display.Loaded.Ignored, 0, "loaded ignored")
	testassert.Len(t, display.Display.Ignored, 0, "display ignored")
	testassert.NotContains(t, string(testkit.MarshalJSON(t, display.Display)), "install_rules", "display JSON emitted install_rules")
	testassert.NotContains(t, mustFormatLines(t, display.Display), "install_rules", "FormatConfigLines mentioned install_rules")

	doc["launcher"] = "invalid-launcher"
	writeJSONFile(t, path, doc)
	_, res := mustRepair(t)
	testassert.True(t, res.Changed, "Repair changed")
	testassert.NotContains(t, testkit.ReadFile(t, path), "install_rules", "Repair kept install_rules in config.json")
	testassert.Eq(t, mustLoad(t, false).Agents["pi"].ConfigDir, "~/my-pi", "Repair damaged surviving agents")
}

func TestRetiredKeysDroppedOnSaveAndOverlaySave(t *testing.T) {
	cases := []struct {
		name            string
		patchScope      func(map[string]any)
		overlay         map[string]any
		absentSubstring string
		scopeContains   string
	}{
		{
			name: "install_rules",
			patchScope: func(doc map[string]any) {
				doc["install_rules"] = false
				doc["agents"] = map[string]any{
					"codex": map[string]any{"install_rules": false},
					"pi":    map[string]any{"config_dir": "~/my-pi", "install_rules": false},
				}
			},
			overlay: map[string]any{
				"install_rules": false,
				"launcher":      "tmux",
				"agents": map[string]any{
					"codex": map[string]any{"install_rules": false},
					"pi":    map[string]any{"install_rules": "bad"},
				},
			},
			absentSubstring: "install_rules",
		},
		{
			name: "rules",
			patchScope: func(doc map[string]any) {
				doc["rules"] = map[string]any{"git": false, "task_groups": false}
				doc["launcher"] = "tmux"
			},
			overlay:         map[string]any{"rules": "bad", "launcher": "tmux"},
			absentSubstring: `"rules"`,
			scopeContains:   `"tmux"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := setupRepo(t)
			scopeDoc := scopeDocument(t)
			tc.patchScope(scopeDoc)
			writeJSONFile(t, r.scope, scopeDoc)
			writeJSONFile(t, r.overlay, tc.overlay)

			testassert.Len(t, mustLoad(t, false).Ignored, 0, "loaded ignored")

			testassert.NoErr(t, testassert.ErrOf(Save(mustLoadScope(t, false))))
			savedScope := testkit.ReadFile(t, r.scope)
			testassert.NotContains(t, savedScope, tc.absentSubstring, "Save kept %s in config.json", tc.name)
			if tc.scopeContains != "" {
				testassert.Contains(t, savedScope, tc.scopeContains, "Save lost expected value")
			}

			rawOverlay := mustReadOverlay(t, r.overlay)
			updatedOverlay := cloneMap(rawOverlay)
			updatedOverlay["launcher"] = "foreground"
			testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(r.overlay, updatedOverlay, rawOverlay)))
			savedOverlay := testkit.ReadFile(t, r.overlay)
			testassert.NotContains(t, savedOverlay, tc.absentSubstring, "SaveOverlayIfUnchanged kept %s in overlay", tc.name)
			testassert.Contains(t, savedOverlay, `"foreground"`, "SaveOverlayIfUnchanged lost overlay edit")
		})
	}
}

func TestUpdateAtCreatesMissingConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "kander", "config.json")
	testassert.NoErr(t, testassert.ErrOf(UpdateAt(file, func(cfg *Config) error {
		cfg.Launcher = "tmux"
		return nil
	})))
	cfg, err := loadValidated(file, false)
	testassert.NoErr(t, err)
	testassert.Eq(t, cfg.Launcher, "tmux")
	testassert.False(t, cfg.WelcomeComplete)
}

func TestOnlyClaudeDeclaresAProjectRulesFallback(t *testing.T) {
	for _, agent := range ExecutionAgents {
		spec, ok := RulesSpec(agent)
		testassert.True(t, ok, "%s: no rules spec", agent)
		want := ""
		if agent == "claude" {
			want = "AGENTS.md"
		}
		testassert.Eq(t, spec.ProjectFallback, want, "%s ProjectFallback", agent)
	}
}

func TestReadRulesFileWarnsOnlyOnFallback(t *testing.T) {
	paths := InstallPaths{RulesDir: t.TempDir()}
	var warn bytes.Buffer
	data, err := ReadRulesFile(paths, "snippets/README.md", &warn)
	testassert.NoErr(t, err)
	want, _ := rules.File("snippets/README.md")
	testassert.Eq(t, string(data), string(want), "fallback must return the embedded copy")
	testassert.Contains(t, warn.String(), "kander doctor", "fallback hint missing")
	testassert.Contains(t, warn.String(), "snippets/README.md", "fallback path missing")

	testkit.WriteFile(t, filepath.Join(paths.RulesDir, "snippets", "README.md"), "installed\n")
	warn.Reset()
	data, err = ReadRulesFile(paths, "snippets/README.md", &warn)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "installed\n")
	testassert.Eq(t, warn.Len(), 0, "warn=%q", warn.String())
}

func TestRenderRulesTemplateFailsWhole(t *testing.T) {
	paths := InstallPaths{RulesDir: t.TempDir()}
	testkit.WriteFile(t, filepath.Join(paths.RulesDir, "templates", "probe.md"), "{{.A}}-{{.B}}")
	var warn bytes.Buffer
	out, err := RenderRulesTemplate(paths, "templates/probe.md", map[string]string{"A": "1", "B": "2"}, &warn)
	testassert.NoErr(t, err)
	testassert.Eq(t, out, "1-2")
	testassert.Eq(t, warn.Len(), 0, "warn=%q", warn.String())
	testassert.Err(t, testassert.ErrOf(RenderRulesTemplate(paths, "templates/probe.md", map[string]string{"A": "1"}, &warn)), "missing key must fail")
	out, err = RenderRulesTemplate(paths, "templates/prompt/waiting.md", map[string]string{}, &warn)
	testassert.NoErr(t, err)
	testassert.NotEq(t, out, "", "embedded template fallback empty")
	testassert.Contains(t, warn.String(), "kander doctor", "embedded template fallback warning")
}

var retiredRulesValues = map[string]any{
	"switches": map[string]any{"git": false, "task_groups": true, "review": false},
	"unknown":  map[string]any{"future_module": true, "code": "yes"},
	"string":   "off",
	"number":   7,
}

func TestRetiredRulesKeyLoadsCleanlyWithAnyValue(t *testing.T) {
	for name, value := range retiredRulesValues {
		t.Run(name, func(t *testing.T) {
			setupHome(t)
			doc := scopeDocument(t)
			doc["rules"] = value
			path := writeScope(t, doc)

			cfg := mustLoad(t, false)
			testassert.Len(t, cfg.Ignored, 0, "retired rules key must not produce ignored notices")
			testassert.NotContains(t, string(testkit.MarshalJSON(t, cfg)), `"rules"`, "config JSON emitted rules")

			display, err := LoadWithDisplay(false)
			testassert.NoErr(t, err)
			testassert.Len(t, display.Loaded.Ignored, 0)
			testassert.Len(t, display.Display.Ignored, 0)
			text := mustFormatLines(t, display.Display)
			testassert.NotContains(t, text, Text("tui.workflow"), "FormatConfigLines still shows rule modules")
			testassert.NotContains(t, text, "task_groups", "FormatConfigLines still shows rule modules")

			doc["launcher"] = "invalid-launcher"
			writeJSONFile(t, path, doc)
			_, res := mustRepair(t)
			testassert.True(t, res.Changed)
			testassert.NotContains(t, testkit.ReadFile(t, path), `"rules"`, "Repair kept rules in config.json")
		})
	}
}

func TestRulesAutoUpdateConfigOverlayAndRepair(t *testing.T) {
	r := setupRepo(t)
	scopeDoc := scopeDocument(t)
	writeJSONFile(t, r.scope, scopeDoc)

	cfg := mustLoad(t, false)
	testassert.True(t, cfg.RulesAutoUpdate, "default rules_auto_update must be true")
	testassert.True(t, RulesAutoUpdateEnabled(), "RulesAutoUpdateEnabled default")

	scopeDoc["rules_auto_update"] = false
	writeJSONFile(t, r.scope, scopeDoc)
	cfg = mustLoad(t, false)
	testassert.False(t, cfg.RulesAutoUpdate, "global rules_auto_update=false")
	testassert.False(t, RulesAutoUpdateEnabled(), "RulesAutoUpdateEnabled false")

	writeJSONFile(t, r.overlay, map[string]any{"rules_auto_update": true, "launcher": "tmux"})
	merged := mustLoad(t, false)
	testassert.False(t, merged.RulesAutoUpdate, "project overlay rules_auto_update must be ignored")
	testassert.Len(t, merged.Ignored, 0, "overlay rules_auto_update must not produce ignored notice")
	testassert.Eq(t, merged.Launcher, "tmux")

	writeJSONFile(t, r.overlay, map[string]any{"rules_auto_update": "not-a-bool", "launcher": "tmux"})
	merged = mustLoad(t, false)
	testassert.False(t, merged.RulesAutoUpdate, "invalid-type overlay rules_auto_update must be ignored without error")

	scopeDoc["launcher"] = "invalid-launcher"
	writeJSONFile(t, r.scope, scopeDoc)
	repaired, res := mustRepair(t)
	testassert.True(t, res.Changed)
	testassert.False(t, repaired.RulesAutoUpdate, "Repair must preserve rules_auto_update=false")
	testassert.False(t, mustLoadScope(t, false).RulesAutoUpdate, "persisted Repair config must preserve rules_auto_update=false")

	testassert.NoErr(t, testassert.ErrOf(Save(repaired)))
	testassert.False(t, mustLoadScope(t, false).RulesAutoUpdate, "Save must preserve rules_auto_update=false")

	badScope := scopeDocument(t)
	badScope["rules_auto_update"] = "invalid"
	writeJSONFile(t, r.scope, badScope)
	testassert.Err(t, testassert.ErrOf(LoadScope(false)), "non-bool global rules_auto_update must fail validation")
}

func TestRulesEmbeddedFallbackHintWithActivePackage(t *testing.T) {
	prevVersion := version.Version
	version.Version = "2.1.0"
	t.Cleanup(func() { version.Version = prevVersion })

	writeActivePkg := func(t *testing.T, rulesDir string, files map[string]string) {
		t.Helper()
		vf := rulespack.VersionFile{
			Schema:           rulespack.SchemaVersion,
			RulesVersion:     "2.1.0",
			Revision:         1,
			MinKanderVersion: "2.1.0",
			PackageSHA256:    strings.Repeat("a", 64),
			Files:            files,
		}
		vfBytes, err := json.Marshal(vf)
		testassert.NoErr(t, err)
		stateBytes, err := json.Marshal(map[string]any{
			"kander_version": "2.1.0",
			"files":          vf.Files,
		})
		testassert.NoErr(t, err)
		testkit.WriteFile(t, filepath.Join(rulesDir, rulespack.VersionFileName), string(vfBytes))
		testkit.WriteFile(t, filepath.Join(rulesDir, rulespack.StateFileName), string(stateBytes))
	}

	dummyHash := strings.Repeat("b", 64)
	for _, lang := range Languages {
		t.Run("lang_"+lang, func(t *testing.T) {
			BindConfigLanguage(&Config{Language: lang})
			t.Cleanup(func() { BindConfigLanguage(nil) })

			paths := InstallPaths{RulesDir: t.TempDir()}
			writeActivePkg(t, paths.RulesDir, map[string]string{
				"templates/prompt/waiting.md": dummyHash,
				"templates/review/tiers.md":   dummyHash,
			})

			var warn bytes.Buffer
			_, err := RenderRulesTemplate(paths, "templates/prompt/waiting.md", map[string]string{}, &warn)
			testassert.NoErr(t, err)
			testassert.Contains(t, warn.String(), "kander update", "lang=%s warn=%q", lang, warn.String())
			testassert.NotContains(t, warn.String(), "kander doctor", "lang=%s warn=%q", lang, warn.String())

			warn.Reset()
			_, err = RenderRulesTemplateSet(paths, "templates/review", "tiers.md", map[string]any{}, &warn)
			testassert.NoErr(t, err)
			testassert.Contains(t, warn.String(), "kander update", "lang=%s set warn=%q", lang, warn.String())
			testassert.NotContains(t, warn.String(), "kander doctor", "lang=%s set warn=%q", lang, warn.String())

			warn.Reset()
			_, err = ReadRulesFile(paths, "snippets/README.md", &warn)
			testassert.NoErr(t, err)
			testassert.Contains(t, warn.String(), "kander doctor", "unlisted file must suggest doctor: lang=%s warn=%q", lang, warn.String())
		})
	}
}

package config

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestSessionSettingsValidationUserConfig(t *testing.T) {
	base, err := json.Marshal(DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		key  string
		def  map[string]any
		bad  bool
	}{
		{
			name: "valid nested cwd and literal keys",
			key:  "helper",
			def: map[string]any{
				"args":    map[string]any{"start": []string{"--settings", "{session_settings}"}, "resume": []string{}},
				"session": map[string]any{"mode": "none"},
				"session_settings": map[string]any{
					"trustedWorkspaces": []any{"{cwd}"},
					"nested":            map[string]any{"dir": "prefix-{cwd}-suffix", "enabled": true, "count": 2, "nil": nil},
					"{cwd}":             "literal-key-not-checked",
					"{other}":           "{cwd}",
					"lone{key":          "ok",
				},
			},
			bad: false,
		},
		{
			name: "empty object accepted",
			key:  "helper",
			def: map[string]any{
				"args":             map[string]any{"start": []string{"--settings", "{session_settings}"}, "resume": []string{}},
				"session":          map[string]any{"mode": "none"},
				"session_settings": map[string]any{},
			},
			bad: false,
		},
		{
			name: "null rejected",
			key:  "agy",
			def:  map[string]any{"session_settings": nil},
			bad:  true,
		},
		{
			name: "array rejected",
			key:  "agy",
			def:  map[string]any{"session_settings": []any{"{cwd}"}},
			bad:  true,
		},
		{
			name: "string rejected",
			key:  "agy",
			def:  map[string]any{"session_settings": "{cwd}"},
			bad:  true,
		},
		{
			name: "unknown placeholder rejected",
			key:  "agy",
			def:  map[string]any{"session_settings": map[string]any{"dir": "{model}"}},
			bad:  true,
		},
		{
			name: "nested unknown placeholder rejected",
			key:  "agy",
			def:  map[string]any{"session_settings": map[string]any{"nested": map[string]any{"items": []any{"{cwd}", "{foo}"}}}},
			bad:  true,
		},
		{
			name: "lone open brace rejected",
			key:  "agy",
			def:  map[string]any{"session_settings": map[string]any{"dir": "a{b"}},
			bad:  true,
		},
		{
			name: "lone close brace rejected",
			key:  "agy",
			def:  map[string]any{"session_settings": map[string]any{"dir": "a}b"}},
			bad:  true,
		},
		{
			name: "double braces rejected",
			key:  "agy",
			def:  map[string]any{"session_settings": map[string]any{"dir": "{{cwd}}"}},
			bad:  true,
		},
		{
			name: "start placeholder without session_settings rejected on custom agent",
			key:  "helper",
			def: map[string]any{
				"args":    map[string]any{"start": []string{"--settings", "{session_settings}"}, "resume": []string{}},
				"session": map[string]any{"mode": "none"},
			},
			bad: true,
		},
		{
			name: "resume placeholder without session_settings rejected on custom agent",
			key:  "helper",
			def: map[string]any{
				"args":    map[string]any{"start": []string{}, "resume": []string{"--settings", "{session_settings}"}},
				"session": map[string]any{"mode": "generated"},
			},
			bad: true,
		},
		{
			name: "placeholder without session_settings rejected on claude overlay",
			key:  "claude",
			def: map[string]any{
				"args": map[string]any{"start": []string{"--settings", "{session_settings}"}, "resume": []string{}},
			},
			bad: true,
		},
		{
			name: "agy switched to claude dialect rejects placeholder without session_settings",
			key:  "agy",
			def: map[string]any{
				"dialect": "claude",
				"args":    map[string]any{"start": []string{"--settings", "{session_settings}"}, "resume": []string{}},
			},
			bad: true,
		},
		{
			name: "agy args overlay inherits embedded session_settings",
			key:  "agy",
			def: map[string]any{
				"args": map[string]any{
					"start":  []string{"--settings", "{session_settings}", "--prompt-interactive"},
					"resume": []string{"--conversation", "{session}", "--settings", "{session_settings}", "--prompt-interactive"},
				},
			},
			bad: false,
		},
		{
			name: "agy session_settings overlay replaces embedded session_settings",
			key:  "agy",
			def: map[string]any{
				"session_settings": map[string]any{"trustedWorkspaces": []any{"{cwd}"}, "extra": "yes"},
			},
			bad: false,
		},
		{
			name: "custom dialect agy inherits session_settings",
			key:  "my-agy",
			def: map[string]any{
				"path":    "my-agy",
				"dialect": "agy",
			},
			bad: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var root map[string]any
			if err := json.Unmarshal(base, &root); err != nil {
				t.Fatal(err)
			}
			root["agents"] = map[string]any{tc.key: tc.def}
			data, err := json.Marshal(root)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := ValidateJSON(data)
			if (err != nil) != tc.bad {
				t.Fatalf("cfg=%+v err=%v, want bad=%t", cfg, err, tc.bad)
			}
			if !tc.bad && len(cfg.Ignored) != 0 {
				t.Fatalf("unexpected ignored items: %+v", cfg.Ignored)
			}
		})
	}
}

func TestSessionSettingsValidationEmbedded(t *testing.T) {
	raw, err := embeddedAgentFS.ReadFile("agents/agy.json")
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]any{}
	if err := json.Unmarshal(raw, &base); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(m map[string]any)
		want   string
	}{
		{
			name:   "null session_settings",
			mutate: func(m map[string]any) { m["session_settings"] = nil },
			want:   "session_settings",
		},
		{
			name:   "array session_settings",
			mutate: func(m map[string]any) { m["session_settings"] = []any{"{cwd}"} },
			want:   "session_settings",
		},
		{
			name:   "unknown placeholder in session_settings",
			mutate: func(m map[string]any) { m["session_settings"] = map[string]any{"x": "{model}"} },
			want:   "session_settings",
		},
		{
			name:   "lone brace in session_settings",
			mutate: func(m map[string]any) { m["session_settings"] = map[string]any{"x": []any{"{cwd", "}"}} },
			want:   "session_settings",
		},
		{
			name:   "placeholder in args without session_settings",
			mutate: func(m map[string]any) { delete(m, "session_settings") },
			want:   "args",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := cloneRawObjectDeep(base)
			tc.mutate(doc)
			data, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			_, err = parseEmbeddedAgentFile("agy.json", data)
			if err == nil || !strings.Contains(err.Error(), "agy.json") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want error naming agy.json and %q", err, tc.want)
			}
		})
	}
	// Literal keys with braces are accepted by embedded validation.
	doc := cloneRawObjectDeep(base)
	doc["session_settings"] = map[string]any{"{cwd}": "{cwd}", "plain": []any{"{cwd}"}}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseEmbeddedAgentFile("agy.json", data)
	if err != nil {
		t.Fatalf("literal keys rejected: %v", err)
	}
	if parsed.SessionSettings["{cwd}"] != "{cwd}" {
		t.Fatalf("session_settings=%#v", parsed.SessionSettings)
	}
}

func TestSessionSettingsOverlayMergeAndInheritance(t *testing.T) {
	setupHome(t)
	scope := scopeDocument(t)
	writeScope(t, scope)

	// User overlay overriding only agents.agy.args inherits embedded session_settings.
	dir := t.TempDir()
	writeJSONFile(t, filepath.Join(dir, OverlayFilename), map[string]any{
		"agents": map[string]any{
			"agy": map[string]any{
				"args": map[string]any{
					"start":  []string{"--model", "{model}", "--settings", "{session_settings}", "--prompt-interactive"},
					"resume": []string{"--conversation", "{session}", "--settings", "{session_settings}", "--prompt-interactive"},
				},
			},
		},
	})
	cfg, err := LoadFor(dir)
	if err != nil {
		t.Fatalf("overlay changing only agy args failed: %v", err)
	}
	d := AgentFor(cfg, "agy")
	if !reflect.DeepEqual(d.SessionSettings, map[string]any{"trustedWorkspaces": []any{"{cwd}"}}) {
		t.Fatalf("inherited session_settings=%#v", d.SessionSettings)
	}

	// User overlay overriding only agents.agy.session_settings replaces embedded content.
	dir2 := t.TempDir()
	writeJSONFile(t, filepath.Join(dir2, OverlayFilename), map[string]any{
		"agents": map[string]any{
			"agy": map[string]any{
				"session_settings": map[string]any{
					"trustedWorkspaces": []any{"{cwd}"},
					"customFlag":        true,
				},
			},
		},
	})
	cfg2, err := LoadFor(dir2)
	if err != nil {
		t.Fatalf("overlay changing only agy session_settings failed: %v", err)
	}
	d2 := AgentFor(cfg2, "agy")
	rendered, err := RenderSessionSettings(d2.SessionSettings, "/work/tree")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(rendered, &decoded); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"trustedWorkspaces": []any{"/work/tree"}, "customFlag": true}
	if !reflect.DeepEqual(decoded, want) {
		t.Fatalf("decoded=%#v, want %#v", decoded, want)
	}

	// Project overlay using {session_settings} on an agent without session_settings fails Load.
	dir3 := t.TempDir()
	writeJSONFile(t, filepath.Join(dir3, OverlayFilename), map[string]any{
		"agents": map[string]any{
			"claude": map[string]any{
				"args": map[string]any{
					"start":  []string{"--settings", "{session_settings}"},
					"resume": []string{"--resume", "{session}"},
				},
			},
		},
	})
	if _, err := LoadFor(dir3); err == nil {
		t.Fatal("overlay referencing {session_settings} without session_settings must fail Load")
	}

	// Custom agent inheriting dialect "agy" inherits both args and session_settings.
	dir4 := t.TempDir()
	writeJSONFile(t, filepath.Join(dir4, OverlayFilename), map[string]any{
		"agents": map[string]any{
			"my-agy": map[string]any{"path": "my-agy", "dialect": "agy"},
		},
	})
	cfg4, err := LoadFor(dir4)
	if err != nil {
		t.Fatalf("dialect agy failed: %v", err)
	}
	d4 := AgentFor(cfg4, "my-agy")
	if !reflect.DeepEqual(d4.SessionSettings, map[string]any{"trustedWorkspaces": []any{"{cwd}"}}) {
		t.Fatalf("dialect agy session_settings=%#v", d4.SessionSettings)
	}
	if !TemplateUsesSessionSettings(d4.Args.Start) || !TemplateUsesSessionSettings(d4.Args.Resume) {
		t.Fatalf("dialect agy args=%+v", d4.Args)
	}
}

func TestRenderSessionSettingsEscapesSpecialCharactersAndKeepsKeysLiteral(t *testing.T) {
	trickyDir := `/tmp/work "quoted" \ {braces} {cwd} with spaces`
	settings := map[string]any{
		"trustedWorkspaces": []any{"{cwd}"},
		"{cwd}":             "{cwd}",
		"nested": map[string]any{
			"path":   "dir={cwd}",
			"count":  json.Number("42"),
			"active": true,
		},
	}
	raw, err := RenderSessionSettings(settings, trickyDir)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("rendered JSON invalid: %v\nraw=%s", err, raw)
	}
	workspaces, ok := decoded["trustedWorkspaces"].([]any)
	if !ok || len(workspaces) != 1 || workspaces[0] != trickyDir {
		t.Fatalf("trustedWorkspaces=%#v, want [%q]", decoded["trustedWorkspaces"], trickyDir)
	}
	// Object keys are never expanded.
	if decoded["{cwd}"] != trickyDir {
		t.Fatalf("key {cwd} = %#v, want %q", decoded["{cwd}"], trickyDir)
	}
	if _, expanded := decoded[trickyDir]; expanded {
		t.Fatalf("object key was expanded unexpectedly: %#v", decoded)
	}
	nested, ok := decoded["nested"].(map[string]any)
	if !ok || nested["path"] != "dir="+trickyDir || nested["count"] != float64(42) || nested["active"] != true {
		t.Fatalf("nested=%#v", decoded["nested"])
	}
}

func TestExpandAgentArgsSessionSettings(t *testing.T) {
	const path = "/home/user/.local/share/kander/client/launch-settings/task-1.json"
	for _, tc := range []struct {
		name     string
		template []string
		settings string
		want     []string
	}{
		{
			name:     "substituted standalone flag",
			template: []string{"--model", "{model}", "--settings", "{session_settings}", "--prompt-interactive"},
			settings: path,
			want:     []string{"--model", "m1", "--settings", path, "--prompt-interactive"},
		},
		{
			name:     "empty drops standalone flag",
			template: []string{"--model", "{model}", "--settings", "{session_settings}", "--prompt-interactive"},
			settings: "",
			want:     []string{"--model", "m1", "--prompt-interactive"},
		},
		{
			name:     "empty inline flag dropped alone",
			template: []string{"--settings={session_settings}", "--prompt-interactive"},
			settings: "",
			want:     []string{"--prompt-interactive"},
		},
		{
			name:     "empty after non-flag keeps literal",
			template: []string{"--flag", "literal", "{session_settings}"},
			settings: "",
			want:     []string{"--flag", "literal"},
		},
		{
			name:     "single pass does not expand placeholders inside path",
			template: []string{"--settings", "{session_settings}", "--model", "{model}"},
			settings: "/tmp/{model}/settings.json",
			want:     []string{"--settings", "/tmp/{model}/settings.json", "--model", "m1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ExpandAgentArgs(tc.template, "m1", "high", "s1", tc.settings)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got=%q, want %q", got, tc.want)
			}
		})
	}
}

func TestSessionSettingsRoundTripAndDeepClone(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		"agy": map[string]any{
			"session_settings": map[string]any{},
		},
	}
	path := writeScope(t, doc)
	cfg, err := Load(false)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Agents["agy"].SessionSettings == nil || len(cfg.Agents["agy"].SessionSettings) != 0 {
		t.Fatalf("expected non-nil empty session_settings, got %#v", cfg.Agents["agy"].SessionSettings)
	}
	// Saving preserves an explicit empty session_settings object.
	if _, err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	saved := readScope(t, path)
	rawSettings, ok := jsonPath(saved, "agents", "agy", "session_settings")
	if !ok {
		t.Fatalf("explicit empty session_settings was lost on Save: %#v", saved)
	}
	if obj, ok := rawSettings.(map[string]any); !ok || len(obj) != 0 {
		t.Fatalf("saved session_settings=%#v, want empty object", rawSettings)
	}

	// Clone deep-copies nested session_settings values.
	cfg.Agents["agy"] = AgentDefinition{SessionSettings: map[string]any{"trustedWorkspaces": []any{"{cwd}"}}}
	cloned := Clone(cfg)
	cloned.Agents["agy"].SessionSettings["trustedWorkspaces"].([]any)[0] = "changed"
	if cfg.Agents["agy"].SessionSettings["trustedWorkspaces"].([]any)[0] != "{cwd}" {
		t.Fatal("Clone shared session_settings slice")
	}
}

func TestSessionSettingsOverlayCompletesGlobalTemplate(t *testing.T) {
	setupHome(t)
	scope := scopeDocument(t)
	scope["agents"] = map[string]any{
		"wrapper": map[string]any{
			"path":    "wrapper-bin",
			"dialect": "claude",
			"args": map[string]any{
				"start":  []string{"--settings", "{session_settings}", "--model", "{model}"},
				"resume": []string{"--resume", "{session}", "--settings", "{session_settings}"},
			},
		},
	}
	writeScope(t, scope)

	// Standalone global read remains strict and rejects the incomplete template.
	if _, err := LoadScope(false); err == nil {
		t.Fatal("LoadScope must reject global template missing session_settings")
	}
	noOverlayDir := t.TempDir()
	if _, err := LoadFor(noOverlayDir); err == nil {
		t.Fatal("LoadFor without project overlay must reject template missing session_settings")
	}

	// Project overlay without session_settings for wrapper still fails after merge.
	unrelatedDir := t.TempDir()
	writeJSONFile(t, filepath.Join(unrelatedDir, OverlayFilename), map[string]any{
		"project": map[string]any{"name": "demo"},
	})
	if _, err := LoadFor(unrelatedDir); err == nil {
		t.Fatal("LoadFor with overlay not supplying session_settings must fail")
	}

	// Project overlay supplying session_settings completes the merged definition.
	completedDir := t.TempDir()
	writeJSONFile(t, filepath.Join(completedDir, OverlayFilename), map[string]any{
		"agents": map[string]any{
			"wrapper": map[string]any{
				"session_settings": map[string]any{
					"trustedWorkspaces": []any{"{cwd}"},
				},
			},
		},
	})
	cfg, err := LoadFor(completedDir)
	if err != nil {
		t.Fatalf("LoadFor with overlay supplying session_settings failed: %v", err)
	}
	d := AgentFor(cfg, "wrapper")
	want := map[string]any{"trustedWorkspaces": []any{"{cwd}"}}
	if !reflect.DeepEqual(d.SessionSettings, want) {
		t.Fatalf("resolved session_settings=%#v, want %#v", d.SessionSettings, want)
	}

	// LoadWithDisplay, LoadOptionsLayers, and ConfiguredLanguage in that project directory must also succeed.
	t.Chdir(completedDir)
	layered, err := LoadWithDisplay(false)
	if err != nil {
		t.Fatalf("LoadWithDisplay with overlay supplying session_settings failed: %v", err)
	}
	if !reflect.DeepEqual(AgentFor(layered.Loaded, "wrapper").SessionSettings, want) {
		t.Fatalf("LoadWithDisplay session_settings=%#v, want %#v", AgentFor(layered.Loaded, "wrapper").SessionSettings, want)
	}
	scopeCfg, _, optOverlayPath, optOverlayRaw, err := LoadOptionsLayers()
	if err != nil {
		t.Fatalf("LoadOptionsLayers with overlay supplying session_settings failed: %v", err)
	}
	if scopeCfg == nil || optOverlayPath == "" || optOverlayRaw == nil {
		t.Fatalf("LoadOptionsLayers returned incomplete layers: scope=%v path=%q overlay=%v", scopeCfg != nil, optOverlayPath, optOverlayRaw != nil)
	}
	if gotLang := ConfiguredLanguage(); gotLang != "en" {
		t.Fatalf("ConfiguredLanguage()=%q, want en", gotLang)
	}

	// Project-level init/merge path (LoadScopeDocument + MergeOverlayOnRaw) succeeds when
	// the overlay supplies session_settings and still rejects overlays that omit it.
	scopeDoc, err := LoadScopeDocument(false)
	if err != nil {
		t.Fatalf("LoadScopeDocument failed for global template completed by overlay: %v", err)
	}
	if _, err := MergeOverlayOnRaw(scopeDoc, map[string]any{"project": map[string]any{"name": "demo"}}); err == nil {
		t.Fatal("MergeOverlayOnRaw without session_settings must fail")
	}
	completedOverlay := map[string]any{
		"project": map[string]any{"name": "demo"},
		"agents": map[string]any{
			"wrapper": map[string]any{
				"session_settings": map[string]any{
					"trustedWorkspaces": []any{"{cwd}"},
				},
			},
		},
	}
	merged, err := MergeOverlayOnRaw(scopeDoc, completedOverlay)
	if err != nil {
		t.Fatalf("MergeOverlayOnRaw with overlay supplying session_settings failed: %v", err)
	}
	if !reflect.DeepEqual(AgentFor(merged, "wrapper").SessionSettings, want) {
		t.Fatalf("MergeOverlayOnRaw session_settings=%#v, want %#v", AgentFor(merged, "wrapper").SessionSettings, want)
	}

	// Project-level overlay save (SaveOverlayIfUnchanged) accepts saving an overlay that
	// supplies session_settings and rejects saving one that omits it.
	saveDir := t.TempDir()
	savePath := filepath.Join(saveDir, OverlayFilename)
	if _, err := SaveOverlayIfUnchanged(savePath, map[string]any{"project": map[string]any{"name": "demo"}}, map[string]any{}); err == nil {
		t.Fatal("SaveOverlayIfUnchanged without session_settings must fail")
	}
	if _, err := SaveOverlayIfUnchanged(savePath, completedOverlay, map[string]any{}); err != nil {
		t.Fatalf("SaveOverlayIfUnchanged with overlay supplying session_settings failed: %v", err)
	}
	savedCfg, err := LoadFor(saveDir)
	if err != nil {
		t.Fatalf("LoadFor after SaveOverlayIfUnchanged failed: %v", err)
	}
	if !reflect.DeepEqual(AgentFor(savedCfg, "wrapper").SessionSettings, want) {
		t.Fatalf("saved overlay session_settings=%#v, want %#v", AgentFor(savedCfg, "wrapper").SessionSettings, want)
	}
}

func TestSessionSettingsOverlayReplacesGlobalAtomically(t *testing.T) {
	setupHome(t)
	scope := scopeDocument(t)
	scope["agents"] = map[string]any{
		"agy": map[string]any{
			"session_settings": map[string]any{
				"trustedWorkspaces": []any{"{cwd}"},
				"globalOnly":        "keep-out",
			},
		},
	}
	writeScope(t, scope)

	// Explicit empty object {} in project overlay clears global keys and does not fall back to embedded agy.
	emptyDir := t.TempDir()
	writeJSONFile(t, filepath.Join(emptyDir, OverlayFilename), map[string]any{
		"agents": map[string]any{
			"agy": map[string]any{
				"session_settings": map[string]any{},
			},
		},
	})
	emptyCfg, err := LoadFor(emptyDir)
	if err != nil {
		t.Fatalf("LoadFor with empty overlay session_settings failed: %v", err)
	}
	emptyResolved := AgentFor(emptyCfg, "agy")
	if emptyResolved.SessionSettings == nil || len(emptyResolved.SessionSettings) != 0 {
		t.Fatalf("empty overlay session_settings=%#v, want non-nil empty map", emptyResolved.SessionSettings)
	}

	// Disjoint keys in project overlay replace global keys instead of merging them.
	disjointDir := t.TempDir()
	writeJSONFile(t, filepath.Join(disjointDir, OverlayFilename), map[string]any{
		"agents": map[string]any{
			"agy": map[string]any{
				"session_settings": map[string]any{
					"projectOnly": "{cwd}",
				},
			},
		},
	})
	disjointCfg, err := LoadFor(disjointDir)
	if err != nil {
		t.Fatalf("LoadFor with disjoint overlay session_settings failed: %v", err)
	}
	disjointResolved := AgentFor(disjointCfg, "agy")
	wantDisjoint := map[string]any{"projectOnly": "{cwd}"}
	if !reflect.DeepEqual(disjointResolved.SessionSettings, wantDisjoint) {
		t.Fatalf("disjoint overlay session_settings=%#v, want %#v", disjointResolved.SessionSettings, wantDisjoint)
	}

	// Overlay that omits session_settings keeps global session_settings.
	argsOnlyDir := t.TempDir()
	writeJSONFile(t, filepath.Join(argsOnlyDir, OverlayFilename), map[string]any{
		"agents": map[string]any{
			"agy": map[string]any{
				"args": map[string]any{
					"start":  []string{"--settings", "{session_settings}", "--prompt-interactive"},
					"resume": []string{"--conversation", "{session}", "--settings", "{session_settings}", "--prompt-interactive"},
				},
			},
		},
	})
	argsOnlyCfg, err := LoadFor(argsOnlyDir)
	if err != nil {
		t.Fatalf("LoadFor with args-only overlay failed: %v", err)
	}
	wantGlobal := map[string]any{
		"trustedWorkspaces": []any{"{cwd}"},
		"globalOnly":        "keep-out",
	}
	if !reflect.DeepEqual(AgentFor(argsOnlyCfg, "agy").SessionSettings, wantGlobal) {
		t.Fatalf("args-only overlay session_settings=%#v, want %#v", AgentFor(argsOnlyCfg, "agy").SessionSettings, wantGlobal)
	}
}

package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestServiceBindingSurvivesBeforeWelcome(t *testing.T) {
	cfg := DefaultConfig()
	cfg.WelcomeComplete = false
	cfg.Project.Name = "before-welcome"
	effective, err := Effective(cfg)
	testassert.False(t, err != nil || effective.Project.Name != cfg.Project.Name || effective.Server.URL != "" || ServerURL(effective) != DefaultServerURL, "effective=%+v err=%v", effective, err)
	cfg.Server.URL = "http://127.0.0.1:1"
	effective, err = Effective(cfg)
	testassert.False(t, err != nil || ServerURL(effective) != cfg.Server.URL, "explicit binding=%+v %v", effective, err)
}

func stubLocalHost(t *testing.T) {
	t.Helper()
	savedName, savedAddrs, savedLookup := localHostname, interfaceAddrs, lookupHost
	localHostname = func() (string, error) { return "center5900", nil }
	interfaceAddrs = func() ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("192.168.7.20"), Mask: net.CIDRMask(24, 32)}}, nil
	}
	lookupHost = func(host string) ([]string, error) {
		switch host {
		case "self.example":
			return []string{"192.168.7.20"}, nil
		case "lab5900":
			return []string{"192.168.7.31"}, nil
		}
		return nil, errors.New("no such host")
	}
	t.Cleanup(func() { localHostname, interfaceAddrs, lookupHost = savedName, savedAddrs, savedLookup })
}

func TestServerOnThisHostAcceptsLocalAddresses(t *testing.T) {
	stubLocalHost(t)
	for _, raw := range []string{
		"http://127.0.0.1:7878", "http://[::1]:7878", "http://localhost:7878",
		"http://center5900:7878", "http://192.168.7.20:7878", "https://self.example",
	} {
		testassert.CheckTrue(t, ServerOnThisHost(raw), "ServerOnThisHost(%q) = false, want true", raw)
	}
}

func TestServerOnThisHostRejectsRemoteAddresses(t *testing.T) {
	stubLocalHost(t)
	for _, raw := range []string{"http://lab5900:7878", "http://192.168.7.31:7878", "http://unknown.example", "not a url"} {
		testassert.CheckFalse(t, ServerOnThisHost(raw), "ServerOnThisHost(%q) = true, want false", raw)
	}
}

func TestReadServerURLSourcesNamesEachLayer(t *testing.T) {
	cases := []struct {
		name               string
		scopeURL, overlay  string
		writeOverlay       bool
		wantScope, wantOvl string
	}{
		{name: "project only", overlay: "http://lab5900:7878", writeOverlay: true, wantOvl: "http://lab5900:7878"},
		{name: "global only", scopeURL: "http://lab5900:7979", wantScope: "http://lab5900:7979"},
		{name: "both differ", scopeURL: "http://lab5900:7979", overlay: "http://lab5900:7878", writeOverlay: true, wantScope: "http://lab5900:7979", wantOvl: "http://lab5900:7878"},
		{name: "neither"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupHome(t)
			root := t.TempDir()
			main := initGitRepo(t, filepath.Join(root, "repo"))
			scope := filepath.Join(root, "config.json")
			t.Setenv(EnvConfig, scope)
			extra := map[string]any{}
			if tc.scopeURL != "" {
				extra["server"] = map[string]any{"url": tc.scopeURL}
			}
			writeJSONFile(t, scope, minimalPayload(extra))
			overlayPath := filepath.Join(main, OverlayFilename)
			if tc.writeOverlay {
				writeJSONFile(t, overlayPath, map[string]any{"server": map[string]any{"url": tc.overlay}})
			}
			got, err := ReadServerURLSources(main)
			testassert.NoErr(t, err)
			wantPath := ""
			if tc.writeOverlay {
				wantPath = overlayPath
			}
			testassert.False(t, got.ScopePath != scope || got.ScopeURL != tc.wantScope || got.OverlayPath != wantPath || got.OverlayURL != tc.wantOvl, "sources=%+v", got)
		})
	}
}

func TestReadServerURLSourcesOverlayWithoutServer(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	scope := filepath.Join(root, "missing", "config.json")
	t.Setenv(EnvConfig, scope)
	overlayPath := filepath.Join(main, OverlayFilename)
	writeJSONFile(t, overlayPath, map[string]any{"project": map[string]any{"name": "demo"}})
	got, err := ReadServerURLSources(main)
	testassert.NoErr(t, err)
	if _, statErr := os.Stat(scope); !os.IsNotExist(statErr) {
		t.Fatalf("read created the scope file: %v", statErr)
	}
	testassert.False(t, got.ScopePath != scope || got.ScopeURL != "" || got.OverlayPath != overlayPath || got.OverlayURL != "", "sources=%+v", got)
}

func TestWithServerURLSourcesRendersEachCase(t *testing.T) {
	const message, effective = "cannot reach kander server: boom", "http://lab5900:7878"
	cases := []struct {
		name                string
		scope, overlay      any // nil: no file or no overlay; "": file without server.url
		scopeIsDirectory    bool
		wantOrigin          string
		wantProject, global string
	}{
		{name: "project only", scope: "", overlay: "http://lab5900:7878", wantOrigin: "from the project config", wantProject: "http://lab5900:7878", global: "not set"},
		{name: "global only", scope: "http://lab5900:7979", wantOrigin: "from the global config", global: "http://lab5900:7979"},
		{name: "both differ", scope: "http://lab5900:7979", overlay: "http://lab5900:7878", wantOrigin: "from the project config", wantProject: "http://lab5900:7878", global: "http://lab5900:7979"},
		{name: "neither", scope: "", wantOrigin: "not configured, the default", global: "not set"},
		{name: "overlay without server", overlay: "", wantOrigin: "not configured, the default", wantProject: "not set", global: "not set"},
		{name: "unreadable", scopeIsDirectory: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupHome(t)
			t.Setenv(EnvLangCLI, "1")
			t.Setenv(EnvLang, "en")
			root := t.TempDir()
			main := initGitRepo(t, filepath.Join(root, "repo"))
			scope := filepath.Join(root, "config.json")
			t.Setenv(EnvConfig, scope)
			switch {
			case tc.scopeIsDirectory:
				testassert.NoErr(t, os.Mkdir(scope, 0o700))
			case tc.scope != nil:
				extra := map[string]any{}
				if url := tc.scope.(string); url != "" {
					extra["server"] = map[string]any{"url": url}
				}
				writeJSONFile(t, scope, minimalPayload(extra))
			}
			overlayPath := filepath.Join(main, OverlayFilename)
			if tc.overlay != nil {
				doc := map[string]any{"project": map[string]any{"name": "demo"}}
				if url := tc.overlay.(string); url != "" {
					doc["server"] = map[string]any{"url": url}
				}
				writeJSONFile(t, overlayPath, doc)
			}
			got := WithServerURLSources(message, effective, main)
			var want string
			if tc.scopeIsDirectory {
				_, err := ReadServerURLSources(main)
				testassert.Err(t, err, "a directory read as the scope file")
				want = message + "\nserver.url in force: " + effective + " (its source could not be read: " + err.Error() + ")"
			} else {
				project := "  project config: none"
				if tc.overlay != nil {
					project = "  project config " + overlayPath + ": " + tc.wantProject
				}
				want = message + "\nserver.url in force: " + effective + " (" + tc.wantOrigin + ")\n" + project + "\n  global config " + scope + ": " + tc.global
			}
			testassert.Eq(t, got, want, "got:\n%s\nwant:\n%s", got, want)
		})
	}
}

const (
	bindingURL     = "http://127.0.0.1:7979"
	bindingProject = "demo"
)

// bindingDocument is a valid, welcome-complete scope document that needs no repair.
func bindingDocument(t *testing.T) map[string]any {
	t.Helper()
	doc := scopeDocument(t)
	doc["server"] = map[string]any{"url": bindingURL}
	doc["project"] = map[string]any{"name": bindingProject}
	return doc
}

func assertBinding(t *testing.T, doc map[string]any, wantURL, wantProject string) {
	t.Helper()
	url, urlOK := jsonPath(doc, "server", "url")
	testassert.False(t, wantURL == "" && urlOK || wantURL != "" && url != wantURL, "server.url=%v (present=%v), want %q", url, urlOK, wantURL)
	name, nameOK := jsonPath(doc, "project", "name")
	testassert.False(t, wantProject == "" && nameOK || wantProject != "" && name != wantProject, "project.name=%v (present=%v), want %q", name, nameOK, wantProject)
}

func TestRepairKeepsValidBindingWithoutRewriting(t *testing.T) {
	setupHome(t)
	path := writeScope(t, bindingDocument(t))
	before, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	cfg, result, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.False(t, result.Changed || result.BackupPath != "", "a valid file must not be rewritten: %+v", result)
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("file bytes changed: %v", err)
	}
	testassert.False(t, cfg.Server.URL != bindingURL || cfg.Project.Name != bindingProject, "returned config lost the binding: %+v %+v", cfg.Server, cfg.Project)
}

func TestRepairKeepsBindingWhenAnotherValueNeedsRepair(t *testing.T) {
	setupHome(t)
	doc := bindingDocument(t)
	OverlaySet(doc, 999, "tui", "columns")
	path := writeScope(t, doc)
	cfg, result, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.False(t, !result.Changed || result.BackupPath == "", "the invalid column count must be repaired with a backup: %+v", result)
	testassert.False(t, cfg.Server.URL != bindingURL || cfg.Project.Name != bindingProject, "returned config lost the binding: %+v %+v", cfg.Server, cfg.Project)
	assertBinding(t, readScope(t, path), bindingURL, bindingProject)
	loaded, err := Load(false)
	testassert.NoErr(t, err)
	testassert.False(t, loaded.Server.URL != bindingURL || loaded.Project.Name != bindingProject, "loaded config lost the binding: %+v %+v", loaded.Server, loaded.Project)
}

func TestRepairDropsOnlyTheInvalidBindingValue(t *testing.T) {
	cases := []struct {
		name                 string
		url, project         string
		wantURL, wantProject string
	}{
		{"invalid project name", bindingURL, "1bad", bindingURL, ""},
		{"invalid server url", "ftp://example.invalid", bindingProject, "", bindingProject},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setupHome(t)
			doc := scopeDocument(t)
			doc["server"] = map[string]any{"url": c.url}
			doc["project"] = map[string]any{"name": c.project}
			path := writeScope(t, doc)
			cfg, result, err := Repair(nil)
			testassert.NoErr(t, err)
			testassert.True(t, result.Changed, "the invalid value must be repaired: %+v", result)
			testassert.False(t, cfg.Server.URL != c.wantURL || cfg.Project.Name != c.wantProject, "returned config: %+v %+v", cfg.Server, cfg.Project)
			assertBinding(t, readScope(t, path), c.wantURL, c.wantProject)
			testassert.NoErr(t, testassert.ErrOf(Load(false)), "repaired file does not load")
		})
	}
}

// omittedSectionSamples gives one valid, non-zero value for every top-level Config
// field whose JSON tag omits a zero value. A new such field fails the guard test
// below until it gets a sample here.
var omittedSectionSamples = map[string]any{
	"server":          map[string]any{"url": bindingURL},
	"project":         map[string]any{"name": bindingProject},
	"host":            map[string]any{"name": "build-host"},
	"combined_review": map[string]any{"small": map[string]any{"agent": "codex", "model": "combined"}},
}

// TestRepairKeepsEveryOmittableSection guards the encoded-defaults recovery of
// repairValues: a section that the default encoding omits is never restored by it
// unless Repair handles that section explicitly.
func TestRepairKeepsEveryOmittableSection(t *testing.T) {
	typ := reflect.TypeOf(Config{})
	checked := 0
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		// jsonName falls back to the Go field name, as encoding/json does for a tag like ",omitzero".
		name, ok := jsonName(field)
		_, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !ok || (!strings.Contains(options, "omitzero") && !strings.Contains(options, "omitempty")) {
			continue
		}
		// agents has its own recovery path in repairValues and its own tests.
		if name == "agents" {
			continue
		}
		sample, ok := omittedSectionSamples[name]
		testassert.True(t, ok, "Config.%s is omitted when empty: add a valid sample to omittedSectionSamples and keep Repair restoring it", field.Name)
		checked++
		t.Run(name, func(t *testing.T) {
			setupHome(t)
			doc := scopeDocument(t)
			doc[name] = sample
			path := writeScope(t, doc)
			if _, _, err := Repair(nil); err != nil {
				t.Fatal(err)
			}
			got, ok := jsonPath(readScope(t, path), name)
			testassert.False(t, !ok || !reflect.DeepEqual(got, sample), "%s=%v after Repair, want %v", name, got, sample)
		})
	}
	testassert.NotEq(t, checked, 0, "no omittable section found: the reflection rule no longer matches the Config tags")
}

func TestRepairPreservesValidSettingsAndBacksUpOriginal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	original := []byte(`{
		"schema_version": 999, "welcome_complete": true, "kanban_agent": "claude",
		"launcher": "foreground", "language": "en", "retired_feature": true,
		"reviewers": {"PM":"claude","QA":"bad"},
		"tui": {"columns":999,"theme":"dark","refresh":15},
		"models": {"kanban":{"claude":{"large_model":"my-model","small_effort":42}},
		"review":{"codex":{"model":"custom-review","effort":"high"}}}
	}`)
	testassert.NoErr(t, os.WriteFile(path, original, 0o644))
	cfg, result, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.False(t, !result.Changed || result.Created || result.BackupPath == "", "result=%+v", result)
	testassert.False(t, cfg.Language != "en" || cfg.KanbanAgent != "claude" || cfg.KanbanAgents["standard"] != "claude" || cfg.Reviewers["large"]["PMQA"] != "claude", "valid selections lost: %+v", cfg)
	testassert.False(t, cfg.TUI.Theme != "dark" || cfg.TUI.Refresh != 15 || cfg.TUI.Columns != DefaultTUIColumns || cfg.Models.Kanban["claude"]["hard_model"] != "my-model" || cfg.Models.Kanban["claude"]["frontier_model"] != "my-model" || cfg.Models.Review["codex"]["model"] != "custom-review", "valid nested settings lost: %+v", cfg)
	backup, err := os.ReadFile(result.BackupPath)
	testassert.False(t, err != nil || !bytes.Equal(backup, original), "original backup mismatch: %v", err)
	testassert.NoErr(t, testassert.ErrOf(Load(false)))
	_, second, err := Repair(nil)
	testassert.False(t, err != nil || second.Changed || second.BackupPath != "", "second repair must not rewrite: %+v, %v", second, err)
}

func TestRepairDoesNotOverwriteUnreadableConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	testassert.NoErr(t, os.Mkdir(path, 0o755))
	if _, _, err := Repair(nil); err == nil {
		t.Fatal("non-file path must fail without replacement")
	}
	info, err := os.Stat(path)
	testassert.False(t, err != nil || !info.IsDir(), "original directory changed: %v", err)
}

func TestRepairHonorsCLILanguage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	t.Setenv(EnvLang, "cn")
	t.Setenv(EnvLangCLI, "1")
	ApplyLanguageArgument([]string{"kander", "--lang", "cn"})
	cfg, result, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.False(t, !result.Created || cfg.Language != "cn", "language=%q created=%v", cfg.Language, result.Created)
	ApplyLanguageArgument(nil)
	t.Setenv(EnvLangCLI, "")
	t.Setenv(EnvLang, "")
	path2 := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path2)
	cfg, result, err = Repair(nil)
	testassert.NoErr(t, err)
	testassert.False(t, !result.Created || cfg.Language != "en", "default language=%q created=%v", cfg.Language, result.Created)
}

func TestSetLanguageIfPresent(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")
	testassert.NoErr(t, SetLanguageIfPresent(missing, "cn"))
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("created missing config: %v", err)
	}
	path := filepath.Join(dir, "config.json")
	t.Setenv(EnvConfig, path)
	cfg := DefaultConfig()
	cfg.Language = "en"
	cfg.WelcomeComplete = true
	cfg.KanbanAgent = "claude"
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	testassert.NoErr(t, SetLanguageIfPresent(path, "cn"))
	loaded, err := Load(false)
	testassert.NoErr(t, err)
	testassert.False(t, loaded.Language != "cn" || loaded.KanbanAgent != "claude" || !loaded.WelcomeComplete, "%+v", loaded)
	testassert.Err(t, SetLanguageIfPresent(path, "nope"), "invalid language")
}

func TestRepairFillsMissingReviewStageScaleFromTheOther(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	original := []byte(`{
		"schema_version": 1, "welcome_complete": true, "kanban_agent": "codex",
		"launcher": "foreground",
		"reviewers": {"PM":"codex","CSA":"codex","Hacker":"codex","QA":"codex"},
		"review_stages": {"large": {"PM":"required","CSA":"skip","Hacker":"skip","QA":"auto"}}
	}`)
	testassert.NoErr(t, os.WriteFile(path, original, 0o644))
	cfg, result, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.True(t, result.Changed, "missing small scale must be rewritten")
	testassert.False(t, cfg.ReviewStages["large"]["PMQA"] != "required" || cfg.ReviewStages["small"]["PMQA"] != "required", "missing scale not copied: %+v", cfg.ReviewStages)
	if cfg.ReviewStages["small"]["Security"] != "skip" {
		t.Fatalf("copied scale incomplete: %+v", cfg.ReviewStages["small"])
	}

	emptyPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, emptyPath)
	testassert.NoErr(t, os.WriteFile(emptyPath, []byte(`{
		"schema_version": 1, "welcome_complete": true, "kanban_agent": "codex",
		"launcher": "foreground",
		"reviewers": {"PM":"codex","CSA":"codex","Hacker":"codex","QA":"codex"}
	}`), 0o644))
	cfg, _, err = Repair(nil)
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		for _, role := range ReviewRoles {
			if cfg.ReviewStages[scale][role] != "auto" {
				t.Fatalf("both missing must default %s.%s=%s", scale, role, cfg.ReviewStages[scale][role])
			}
		}
	}
}

func TestRepairWritesWhenOnlyOneReviewStageScaleIsMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	complete := DefaultConfig()
	complete.WelcomeComplete = true
	complete.ReviewStages["large"]["PMQA"] = "required"
	complete.ReviewStages["small"]["PMQA"] = "required"
	testassert.NoErr(t, testassert.ErrOf(Save(complete)))
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	raw, err := decodeJSON(data)
	testassert.NoErr(t, err)
	obj, ok := asObject(raw)
	testassert.True(t, ok, raw)
	stages, ok := asObject(obj["review_stages"])
	testassert.True(t, ok, obj["review_stages"])
	delete(stages, "small")
	trimmed, err := json.MarshalIndent(obj, "", "  ")
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, append(trimmed, '\n'), 0o644))
	repaired, result, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.True(t, result.Changed, "a normalized config missing only small must be rewritten")
	if repaired.ReviewStages["small"]["PMQA"] != "required" {
		t.Fatalf("in-memory small=%v", repaired.ReviewStages["small"])
	}
	onDisk, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	loaded, err := ValidateJSON(onDisk)
	testassert.NoErr(t, err)
	if loaded.ReviewStages["small"]["PMQA"] != "required" {
		t.Fatalf("disk small=%v", loaded.ReviewStages["small"])
	}
}

func TestNonZeroAgentsFiltersEmptyHostSettings(t *testing.T) {
	tests := []struct {
		name string
		in   map[string]AgentHostSettings
		want map[string]AgentHostSettings
	}{
		{name: "nil map", in: nil, want: map[string]AgentHostSettings{}},
		{name: "empty map", in: map[string]AgentHostSettings{}, want: map[string]AgentHostSettings{}},
		{
			name: "only zero entries",
			in:   map[string]AgentHostSettings{"a": {}, "b": {}},
			want: map[string]AgentHostSettings{},
		},
		{
			name: "mixed zero and non-zero entries",
			in: map[string]AgentHostSettings{
				"empty":  {},
				"claude": {ExecutorCodeMode: true},
				"policy": {ConfigDir: "~/codex"},
			},
			want: map[string]AgentHostSettings{
				"claude": {ExecutorCodeMode: true},
				"policy": {ConfigDir: "~/codex"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var before map[string]AgentHostSettings
			if tt.in != nil {
				before = make(map[string]AgentHostSettings, len(tt.in))
				for k, v := range tt.in {
					before[k] = v
				}
			}
			got := nonZeroAgents(tt.in)
			testassert.DeepEq(t, got, tt.want, "nonZeroAgents() = %#v, want %#v", got, tt.want)
			testassert.DeepEq(t, tt.in, before, "input was modified: %#v, want %#v", tt.in, before)
			if tt.in != nil {
				got["new"] = AgentHostSettings{ConfigDir: "/x"}
				testassert.NoKey(t, tt.in, "new", "result aliases the input map")
			}
		})
	}
}

func TestLoadSaveKeepsUnknownTopLevelFields(t *testing.T) {
	root := setupHome(t)
	path := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, path)
	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	data, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	var payload map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &payload))
	payload["retired_feature"] = map[string]any{"enabled": true}
	data, err = json.Marshal(payload)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
	loaded, err := Load(false)
	testassert.NoErr(t, err)
	testassert.False(t, !loaded.WelcomeComplete || loaded.Language != "en", "existing settings changed: %+v", loaded)
	testassert.NoErr(t, testassert.ErrOf(Save(loaded)))
	data, err = os.ReadFile(path)
	testassert.NoErr(t, err)
	var saved map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &saved))
	if got, exists := saved["retired_feature"].(map[string]any); !exists || got["enabled"] != true {
		t.Fatalf("unknown field was not written back unchanged: %v", saved["retired_feature"])
	}
	testassert.False(t, saved["welcome_complete"] != true || saved["language"] != "en", "saved settings changed: %v", saved)
}

package config

import (
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestServiceBindingSurvivesBeforeWelcome(t *testing.T) {
	cfg := DefaultConfig()
	cfg.WelcomeComplete = false
	cfg.Project.Name = "before-welcome"
	effective, err := Effective(cfg)
	testassert.NoErr(t, err)
	testassert.Eq(t, effective.Project.Name, cfg.Project.Name)
	testassert.Eq(t, effective.Server.URL, "")
	testassert.Eq(t, ServerURL(effective), DefaultServerURL)

	cfg.Server.URL = "http://127.0.0.1:1"
	effective, err = Effective(cfg)
	testassert.NoErr(t, err)
	testassert.Eq(t, ServerURL(effective), cfg.Server.URL)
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

func TestServerOnThisHost(t *testing.T) {
	stubLocalHost(t)
	for _, raw := range []string{
		"http://127.0.0.1:7878", "http://[::1]:7878", "http://localhost:7878",
		"http://center5900:7878", "http://192.168.7.20:7878", "https://self.example",
	} {
		testassert.CheckTrue(t, ServerOnThisHost(raw), "ServerOnThisHost(%q) = false, want true", raw)
	}
	for _, raw := range []string{"http://lab5900:7878", "http://192.168.7.31:7878", "http://unknown.example", "not a url"} {
		testassert.CheckFalse(t, ServerOnThisHost(raw), "ServerOnThisHost(%q) = true, want false", raw)
	}
}

func TestReadServerURLSources(t *testing.T) {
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
			r := setupRepo(t)
			extra := map[string]any{}
			if tc.scopeURL != "" {
				extra["server"] = map[string]any{"url": tc.scopeURL}
			}
			writeJSONFile(t, r.scope, minimalPayload(extra))
			wantPath := ""
			if tc.writeOverlay {
				writeJSONFile(t, r.overlay, map[string]any{"server": map[string]any{"url": tc.overlay}})
				wantPath = r.overlay
			}
			got, err := ReadServerURLSources(r.main)
			testassert.NoErr(t, err)
			testassert.Eq(t, got.ScopePath, r.scope)
			testassert.Eq(t, got.ScopeURL, tc.wantScope)
			testassert.Eq(t, got.OverlayPath, wantPath)
			testassert.Eq(t, got.OverlayURL, tc.wantOvl)
		})
	}
	t.Run("overlay without server leaves missing scope uncreated", func(t *testing.T) {
		r := setupRepo(t)
		scope := filepath.Join(r.root, "missing", "config.json")
		t.Setenv(EnvConfig, scope)
		writeJSONFile(t, r.overlay, map[string]any{"project": map[string]any{"name": "demo"}})
		got, err := ReadServerURLSources(r.main)
		testassert.NoErr(t, err)
		assertNotExist(t, scope, "read created the scope file")
		testassert.Eq(t, got.ScopePath, scope)
		testassert.Eq(t, got.ScopeURL, "")
		testassert.Eq(t, got.OverlayPath, r.overlay)
		testassert.Eq(t, got.OverlayURL, "")
	})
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
			r := setupRepo(t)
			t.Setenv(EnvLangCLI, "1")
			t.Setenv(EnvLang, "en")
			switch {
			case tc.scopeIsDirectory:
				testassert.NoErr(t, os.Mkdir(r.scope, 0o700))
			case tc.scope != nil:
				extra := map[string]any{}
				if url := tc.scope.(string); url != "" {
					extra["server"] = map[string]any{"url": url}
				}
				writeJSONFile(t, r.scope, minimalPayload(extra))
			}
			if tc.overlay != nil {
				doc := map[string]any{"project": map[string]any{"name": "demo"}}
				if url := tc.overlay.(string); url != "" {
					doc["server"] = map[string]any{"url": url}
				}
				writeJSONFile(t, r.overlay, doc)
			}
			got := WithServerURLSources(message, effective, r.main)
			var want string
			if tc.scopeIsDirectory {
				_, err := ReadServerURLSources(r.main)
				testassert.Err(t, err, "a directory read as the scope file")
				want = message + "\nserver.url in force: " + effective + " (its source could not be read: " + err.Error() + ")"
			} else {
				project := "  project config: none"
				if tc.overlay != nil {
					project = "  project config " + r.overlay + ": " + tc.wantProject
				}
				want = message + "\nserver.url in force: " + effective + " (" + tc.wantOrigin + ")\n" + project + "\n  global config " + r.scope + ": " + tc.global
			}
			testassert.Eq(t, got, want)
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

func TestRepairBinding(t *testing.T) {
	t.Run("keeps valid binding without rewriting", func(t *testing.T) {
		setupHome(t)
		path := writeScope(t, bindingDocument(t))
		before := testkit.ReadFile(t, path)
		cfg, result := mustRepair(t)
		testassert.False(t, result.Changed || result.BackupPath != "", "a valid file must not be rewritten: %+v", result)
		testassert.Eq(t, testkit.ReadFile(t, path), before, "file bytes changed")
		testassert.Eq(t, cfg.Server.URL, bindingURL)
		testassert.Eq(t, cfg.Project.Name, bindingProject)
	})
	t.Run("keeps binding when another value needs repair", func(t *testing.T) {
		setupHome(t)
		doc := bindingDocument(t)
		OverlaySet(doc, 999, "tui", "columns")
		path := writeScope(t, doc)
		cfg, result := mustRepair(t)
		testassert.True(t, result.Changed && result.BackupPath != "", "invalid column count must be repaired with a backup: %+v", result)
		testassert.Eq(t, cfg.Server.URL, bindingURL)
		testassert.Eq(t, cfg.Project.Name, bindingProject)
		assertBinding(t, readScope(t, path), bindingURL, bindingProject)
		loaded := mustLoad(t, false)
		testassert.Eq(t, loaded.Server.URL, bindingURL)
		testassert.Eq(t, loaded.Project.Name, bindingProject)
	})
	for _, c := range []struct {
		name                 string
		url, project         string
		wantURL, wantProject string
	}{
		{"drops invalid project name", bindingURL, "1bad", bindingURL, ""},
		{"drops invalid server url", "ftp://example.invalid", bindingProject, "", bindingProject},
	} {
		t.Run(c.name, func(t *testing.T) {
			setupHome(t)
			doc := scopeDocument(t)
			doc["server"] = map[string]any{"url": c.url}
			doc["project"] = map[string]any{"name": c.project}
			path := writeScope(t, doc)
			cfg, result := mustRepair(t)
			testassert.True(t, result.Changed, "the invalid value must be repaired: %+v", result)
			testassert.Eq(t, cfg.Server.URL, c.wantURL)
			testassert.Eq(t, cfg.Project.Name, c.wantProject)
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
	typ := reflect.TypeFor[Config]()
	checked := 0
	for i := range typ.NumField() {
		field := typ.Field(i)
		// jsonName falls back to the Go field name, as encoding/json does for a tag like ",omitzero".
		name, ok := jsonName(field)
		_, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !ok || (!strings.Contains(options, "omitzero") && !strings.Contains(options, "omitempty")) || name == "agents" {
			// agents has its own recovery path in repairValues and its own tests.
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
			mustRepair(t)
			got, ok := jsonPath(readScope(t, path), name)
			testassert.True(t, ok, "%s missing after Repair", name)
			testassert.DeepEq(t, got, sample, "%s after Repair", name)
		})
	}
	testassert.NotEq(t, checked, 0, "no omittable section found: the reflection rule no longer matches the Config tags")
}

func TestRepairPreservesValidSettingsAndBacksUpOriginal(t *testing.T) {
	original := `{
		"schema_version": 999, "welcome_complete": true, "kanban_agent": "claude",
		"launcher": "foreground", "language": "en", "retired_feature": true,
		"reviewers": {"PM":"claude","QA":"bad"},
		"tui": {"columns":999,"theme":"dark","refresh":15},
		"models": {"kanban":{"claude":{"large_model":"my-model","small_effort":42}},
		"review":{"codex":{"model":"custom-review","effort":"high"}}}
	}`
	writeRawScope(t, original)
	cfg, result := mustRepair(t)
	testassert.True(t, result.Changed && !result.Created && result.BackupPath != "", "result=%+v", result)
	testassert.Eq(t, cfg.Language, "en")
	testassert.Eq(t, cfg.KanbanAgent, "claude")
	testassert.Eq(t, cfg.KanbanAgents["standard"], "claude")
	testassert.Eq(t, cfg.Reviewers["large"]["PMQA"], "claude")
	testassert.Eq(t, cfg.TUI.Theme, "dark")
	testassert.Eq(t, cfg.TUI.Refresh, 15)
	testassert.Eq(t, cfg.TUI.Columns, DefaultTUIColumns)
	testassert.Eq(t, cfg.Models.Kanban["claude"]["hard_model"], "my-model")
	testassert.Eq(t, cfg.Models.Kanban["claude"]["frontier_model"], "my-model")
	testassert.Eq(t, cfg.Models.Review["codex"]["model"], "custom-review")
	testassert.Eq(t, testkit.ReadFile(t, result.BackupPath), original, "original backup mismatch")
	testassert.NoErr(t, testassert.ErrOf(Load(false)))
	_, second := mustRepair(t)
	testassert.False(t, second.Changed || second.BackupPath != "", "second repair must not rewrite: %+v", second)
}

func TestRepairDoesNotOverwriteUnreadableConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	testassert.NoErr(t, os.Mkdir(path, 0o755))
	testassert.Err(t, testassert.ErrOf3(Repair(nil)), "non-file path must fail without replacement")
	info, err := os.Stat(path)
	testassert.NoErr(t, err)
	testassert.True(t, info.IsDir(), "original directory changed")
}

func TestRepairHonorsCLILanguage(t *testing.T) {
	t.Setenv(EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(EnvLang, "cn")
	t.Setenv(EnvLangCLI, "1")
	ApplyLanguageArgument([]string{"kander", "--lang", "cn"})
	cfg, result := mustRepair(t)
	testassert.True(t, result.Created)
	testassert.Eq(t, cfg.Language, "cn")

	ApplyLanguageArgument(nil)
	t.Setenv(EnvLangCLI, "")
	t.Setenv(EnvLang, "")
	t.Setenv(EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg, result = mustRepair(t)
	testassert.True(t, result.Created)
	testassert.Eq(t, cfg.Language, "en")
}

func TestSetLanguageIfPresent(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")
	testassert.NoErr(t, SetLanguageIfPresent(missing, "cn"))
	assertNotExist(t, missing, "created missing config")

	path := filepath.Join(dir, "config.json")
	t.Setenv(EnvConfig, path)
	cfg := completeDefaultConfig()
	cfg.Language = "en"
	cfg.KanbanAgent = "claude"
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	testassert.NoErr(t, SetLanguageIfPresent(path, "cn"))
	loaded := mustLoad(t, false)
	testassert.Eq(t, loaded.Language, "cn")
	testassert.Eq(t, loaded.KanbanAgent, "claude")
	testassert.True(t, loaded.WelcomeComplete)
	testassert.Err(t, SetLanguageIfPresent(path, "nope"), "invalid language")
}

func TestRepairReviewStageScales(t *testing.T) {
	t.Run("fills missing scale from the other and defaults when both missing", func(t *testing.T) {
		writeRawScope(t, `{
			"schema_version": 1, "welcome_complete": true, "kanban_agent": "codex", "launcher": "foreground",
			"reviewers": {"PM":"codex","CSA":"codex","Hacker":"codex","QA":"codex"},
			"review_stages": {"large": {"PM":"required","CSA":"skip","Hacker":"skip","QA":"auto"}}
		}`)
		cfg, result := mustRepair(t)
		testassert.True(t, result.Changed, "missing small scale must be rewritten")
		testassert.Eq(t, cfg.ReviewStages["large"]["PMQA"], "required")
		testassert.Eq(t, cfg.ReviewStages["small"]["PMQA"], "required")
		testassert.Eq(t, cfg.ReviewStages["small"]["Security"], "skip")

		writeRawScope(t, `{
			"schema_version": 1, "welcome_complete": true, "kanban_agent": "codex", "launcher": "foreground",
			"reviewers": {"PM":"codex","CSA":"codex","Hacker":"codex","QA":"codex"}
		}`)
		cfg, _ = mustRepair(t)
		for _, scale := range TaskScales {
			for _, role := range ReviewRoles {
				testassert.Eq(t, cfg.ReviewStages[scale][role], "auto", "both missing %s.%s", scale, role)
			}
		}
	})
	t.Run("writes when only one scale is missing", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		t.Setenv(EnvConfig, path)
		complete := completeDefaultConfig()
		complete.ReviewStages["large"]["PMQA"] = "required"
		complete.ReviewStages["small"]["PMQA"] = "required"
		testassert.NoErr(t, testassert.ErrOf(Save(complete)))
		obj := readScope(t, path)
		stages, ok := asObject(obj["review_stages"])
		testassert.True(t, ok, obj["review_stages"])
		delete(stages, "small")
		testkit.WriteConfig(t, path, obj)
		repaired, result := mustRepair(t)
		testassert.True(t, result.Changed, "a normalized config missing only small must be rewritten")
		testassert.Eq(t, repaired.ReviewStages["small"]["PMQA"], "required", "in-memory small")
		loaded := mustValidateJSON(t, []byte(testkit.ReadFile(t, path)))
		testassert.Eq(t, loaded.ReviewStages["small"]["PMQA"], "required", "disk small")
	})
}

func TestNonZeroAgentsFiltersEmptyHostSettings(t *testing.T) {
	tests := []struct {
		name string
		in   map[string]AgentHostSettings
		want map[string]AgentHostSettings
	}{
		{name: "nil map", in: nil, want: map[string]AgentHostSettings{}},
		{name: "empty map", in: map[string]AgentHostSettings{}, want: map[string]AgentHostSettings{}},
		{name: "only zero entries", in: map[string]AgentHostSettings{"a": {}, "b": {}}, want: map[string]AgentHostSettings{}},
		{
			name: "mixed zero and non-zero entries",
			in:   map[string]AgentHostSettings{"empty": {}, "claude": {ExecutorCodeMode: true}, "policy": {ConfigDir: "~/codex"}},
			want: map[string]AgentHostSettings{"claude": {ExecutorCodeMode: true}, "policy": {ConfigDir: "~/codex"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := maps.Clone(tt.in)
			got := nonZeroAgents(tt.in)
			testassert.DeepEq(t, got, tt.want)
			testassert.DeepEq(t, tt.in, before, "input was modified")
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
	payload := scopeDocument(t)
	payload["language"] = "en"
	payload["retired_feature"] = map[string]any{"enabled": true}
	testkit.WriteConfig(t, path, payload, testkit.SetConfigEnv())

	loaded := mustLoad(t, false)
	testassert.True(t, loaded.WelcomeComplete)
	testassert.Eq(t, loaded.Language, "en")
	testassert.NoErr(t, testassert.ErrOf(Save(loaded)))

	saved := testkit.ReadJSON[map[string]any](t, path)
	got, exists := saved["retired_feature"].(map[string]any)
	testassert.True(t, exists && got["enabled"] == true, "unknown field was not written back unchanged: %v", saved["retired_feature"])
	testassert.Eq(t, saved["welcome_complete"], any(true))
	testassert.Eq(t, saved["language"], any("en"))
}

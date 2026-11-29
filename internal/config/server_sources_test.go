package config

import (
	"os"
	"path/filepath"
	"testing"
)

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
			if err != nil {
				t.Fatal(err)
			}
			wantPath := ""
			if tc.writeOverlay {
				wantPath = overlayPath
			}
			if got.ScopePath != scope || got.ScopeURL != tc.wantScope || got.OverlayPath != wantPath || got.OverlayURL != tc.wantOvl {
				t.Fatalf("sources=%+v", got)
			}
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
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(scope); !os.IsNotExist(statErr) {
		t.Fatalf("read created the scope file: %v", statErr)
	}
	if got.ScopePath != scope || got.ScopeURL != "" || got.OverlayPath != overlayPath || got.OverlayURL != "" {
		t.Fatalf("sources=%+v", got)
	}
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
				if err := os.Mkdir(scope, 0o700); err != nil {
					t.Fatal(err)
				}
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
				if err == nil {
					t.Fatal("a directory read as the scope file")
				}
				want = message + "\nserver.url in force: " + effective + " (its source could not be read: " + err.Error() + ")"
			} else {
				project := "  project config: none"
				if tc.overlay != nil {
					project = "  project config " + overlayPath + ": " + tc.wantProject
				}
				want = message + "\nserver.url in force: " + effective + " (" + tc.wantOrigin + ")\n" + project + "\n  global config " + scope + ": " + tc.global
			}
			if got != want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

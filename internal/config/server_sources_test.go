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

package config

import (
	"path/filepath"
	"testing"
)

// The files are read once and the saved language comes from that read: the layers that save a
// language bind it, the ones that save none leave the binding empty.
func TestLoadWithDisplayBindsTheSavedLanguage(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["language"] = "ja"
	writeScope(t, doc)
	project := t.TempDir()
	t.Chdir(project)
	writeJSONFile(t, filepath.Join(project, OverlayFilename), map[string]any{"language": "cn"})
	layered, err := LoadWithDisplay(false)
	if err != nil {
		t.Fatal(err)
	}
	if layered.Language != "cn" || BoundConfigLanguage() != "cn" {
		t.Fatalf("language=%q bound=%q, want the overlay's cn", layered.Language, BoundConfigLanguage())
	}
}

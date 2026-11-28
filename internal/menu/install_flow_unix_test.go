//go:build unix

package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func writeScopeConfig(t *testing.T, payload map[string]any) {
	t.Helper()
	path := os.Getenv(config.EnvConfig)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(defaultPayload(payload))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWizardLanguageDefaultsToTheConfiguredLanguage(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	writeScopeConfig(t, map[string]any{"language": "ja"})
	stubServices(t, &fakeServices{})
	flowSeams(t)
	ui := newScriptUI(t, "", "abort")
	runInstallFlow(ui, false)
	if got := ui.defaults[config.Text("install.choose_language")]; got != "ja" {
		t.Fatalf("language default=%q", got)
	}
}

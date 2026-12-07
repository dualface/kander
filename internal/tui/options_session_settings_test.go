package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
)

func TestLoadOptionsSessionAcceptsOverlayCompletedSessionSettings(t *testing.T) {
	home := t.TempDir()
	cfgPath := filepath.Join(home, "config.json")
	t.Setenv(config.EnvConfig, cfgPath)
	t.Setenv("KANDER_TEST_ISOLATE_OVERLAY", "0")

	base := config.DefaultConfig()
	base.WelcomeComplete = true
	base.Language = "en"
	rawBytes, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var scope map[string]any
	if err := json.Unmarshal(rawBytes, &scope); err != nil {
		t.Fatal(err)
	}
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
	encoded, err := json.MarshalIndent(scope, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, append(encoded, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	// Missing overlay session_settings still fails loadOptionsSession.
	incompleteDir := t.TempDir()
	writeTempOverlay(t, incompleteDir, map[string]any{
		"project": map[string]any{"name": "demo"},
	})
	t.Chdir(incompleteDir)
	if res := loadOptionsSession(); res.err == nil {
		t.Fatal("loadOptionsSession must fail when overlay does not supply session_settings")
	}

	// Project overlay supplying session_settings lets Options load and save project edits,
	// while saving the incomplete global scope file remains strictly rejected.
	completedDir := t.TempDir()
	overlay := map[string]any{
		"project": map[string]any{"name": "demo"},
		"agents": map[string]any{
			"wrapper": map[string]any{
				"session_settings": map[string]any{
					"trustedWorkspaces": []any{"{cwd}"},
				},
			},
		},
	}
	writeTempOverlay(t, completedDir, overlay)
	t.Chdir(completedDir)

	prevNew := newOptionsSession
	newOptionsSession = func(existing *config.Config, _ bool) (*menu.Session, error) {
		session, err := menu.NewSessionForTest(existing)
		if err != nil {
			return nil, err
		}
		loc := config.OverlayLocation{
			ProjectRoot: completedDir,
			Path:        filepath.Join(completedDir, config.OverlayFilename),
			Exists:      true,
		}
		return session, session.AttachOverlay(loc, overlay)
	}
	t.Cleanup(func() { newOptionsSession = prevNew })

	res := loadOptionsSession()
	if res.err != nil {
		t.Fatalf("loadOptionsSession failed with overlay supplying session_settings: %v", res.err)
	}
	if res.session == nil || res.overlayPath == "" {
		t.Fatalf("unexpected result: session=%v overlayPath=%q", res.session != nil, res.overlayPath)
	}
	if err := res.session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatalf("SetTarget(TargetOverlay) failed: %v", err)
	}
	want := map[string]any{"trustedWorkspaces": []any{"{cwd}"}}
	if got := config.AgentFor(res.session.Config, "wrapper").SessionSettings; !reflect.DeepEqual(got, want) {
		t.Fatalf("Project tab session_settings=%#v, want %#v", got, want)
	}
	if _, err := res.session.Save(); err != nil {
		t.Fatalf("saving project overlay in Options failed: %v", err)
	}
	if err := res.session.SetTarget(config.TargetScope); err != nil {
		t.Fatalf("SetTarget(TargetScope) failed: %v", err)
	}
	if _, err := res.session.Save(); err == nil {
		t.Fatal("saving incomplete global config.json must stay strictly rejected")
	}
}

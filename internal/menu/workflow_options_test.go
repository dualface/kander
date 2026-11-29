package menu

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// Saving the options of a config that still holds the retired rules key drops
// the key and keeps the edit, the other values, and unknown content.
func TestOptionsSaveDropsTheRetiredRulesKey(t *testing.T) {
	isolateOverlay(t)
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	base := config.DefaultConfig()
	base.WelcomeComplete = true
	base.Language = "en"
	base.Launcher = "tmux"
	data, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["rules"] = map[string]any{"git": false, "task_groups": false, "review": false}
	doc["future_section"] = map[string]any{"enabled": true}
	writeDoc(t, path, doc)
	cfg, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	session, err := NewSessionForTest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.SetGitBranchMode("main-only"); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	saved := readDoc(t, path)
	if _, ok := saved["rules"]; ok {
		t.Fatalf("the retired rules key survived the save: %v", saved["rules"])
	}
	if got, _ := config.OverlayGet(saved, "git", "branch_mode"); got != "main-only" {
		t.Fatalf("the branch mode edit was lost: %v", got)
	}
	if saved["launcher"] != "tmux" {
		t.Fatalf("the launcher was lost: %v", saved["launcher"])
	}
	if got, _ := config.OverlayGet(saved, "future_section", "enabled"); got != true {
		t.Fatalf("the unknown section was lost: %v", saved["future_section"])
	}
}

func TestSessionPreservesReviewRoleModels(t *testing.T) {
	isolateOverlay(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Models.ReviewRoles["PMQA"] = map[string]string{"model": "role-model", "effort": "xhigh"}
	session, err := NewSessionForTest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := session.Config.Models.ReviewRoles["PMQA"]; got["model"] != "role-model" || got["effort"] != "xhigh" {
		t.Fatalf("role model lost while opening session: %+v", got)
	}
	session.Config.Models.ReviewRoles["PMQA"]["model"] = "changed"
	if cfg.Models.ReviewRoles["PMQA"]["model"] != "role-model" {
		t.Fatal("session shares review role model map with source config")
	}
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Models.ReviewRoles["PMQA"]["model"] != "changed" || loaded.Models.ReviewRoles["PMQA"]["effort"] != "xhigh" {
		t.Fatalf("role model lost while saving session: %+v", loaded.Models.ReviewRoles["PMQA"])
	}
}

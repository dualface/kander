package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRepairKeepSharedKanbanModels(t *testing.T) {
	defaults := DefaultModels().Kanban["agy"]
	for _, tier := range ExecutionTiers {
		key := tier + "_model"
		if defaults[key] == "" {
			t.Fatalf("expected non-empty default %s for agy", key)
		}
	}

	t.Run("invalid_shared_model_preserves_tier_defaults", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		t.Setenv("KANDER_CONFIG", cfgPath)
		raw := `{
  "schema_version": 1,
  "models": {
    "kanban": {
      "agy": {
        "model": "bad\nmodel"
      }
    }
  }
}`
		testassert.NoErr(t, os.WriteFile(cfgPath, []byte(raw), 0o600))

		cfg, res := mustRepair(t)
		testassert.CheckTrue(t, res.Changed, "expected repair to rewrite invalid config")
		got := cfg.Models.Kanban["agy"]
		testassert.Eq(t, got["model"], "")
		for _, tier := range ExecutionTiers {
			key := tier + "_model"
			testassert.Eq(t, got[key], defaults[key])
		}
	})

	t.Run("valid_shared_model_clears_unspecified_tiers", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		t.Setenv("KANDER_CONFIG", cfgPath)
		raw := `{
  "schema_version": 1,
  "models": {
    "kanban": {
      "agy": {
        "model": "custom-shared"
      }
    }
  }
}`
		testassert.NoErr(t, os.WriteFile(cfgPath, []byte(raw), 0o600))

		cfg, _ := mustRepair(t)
		got := cfg.Models.Kanban["agy"]
		testassert.Eq(t, got["model"], "custom-shared")
		for _, tier := range ExecutionTiers {
			key := tier + "_model"
			testassert.Eq(t, got[key], "")
		}
	})

	t.Run("valid_shared_model_keeps_valid_tier_override_and_clears_invalid_tier", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		t.Setenv("KANDER_CONFIG", cfgPath)
		raw := `{
  "schema_version": 1,
  "models": {
    "kanban": {
      "agy": {
        "model": "custom-shared",
        "hard_model": "custom-hard",
        "frontier_model": "custom-frontier",
        "standard_model": "bad\nstandard"
      }
    }
  }
}`
		testassert.NoErr(t, os.WriteFile(cfgPath, []byte(raw), 0o600))

		cfg, _ := mustRepair(t)
		got := cfg.Models.Kanban["agy"]
		testassert.Eq(t, got["model"], "custom-shared")
		testassert.Eq(t, got["hard_model"], "custom-hard")
		testassert.Eq(t, got["frontier_model"], "custom-frontier")
		testassert.Eq(t, got["standard_model"], "")
		testassert.Eq(t, got["routine_model"], "")
	})
}

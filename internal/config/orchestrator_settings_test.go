package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestOrchestratorSettingsAndMigration(t *testing.T) {
	t.Run("defaults match hard and stay independent on mutation and clone", func(t *testing.T) {
		setupHome(t)
		cfg := DefaultConfig()
		testassert.Eq(t, cfg.OrchestratorAgent, cfg.KanbanAgents["hard"])
		for _, agent := range ExecutionAgents {
			entry := cfg.Models.Orchestrator[agent]
			testassert.NotNil(t, entry, "missing orchestrator defaults for %s", agent)
			testassert.Eq(t, entry["model"], KanbanModelFor(cfg.Models.Kanban[agent], "hard"), "%s model", agent)
			if AgentSupportsEffort(agent) {
				testassert.Eq(t, entry["effort"], KanbanEffortFor(cfg.Models.Kanban[agent], "hard"), "%s effort", agent)
			} else {
				testassert.NoKey(t, entry, "effort", "%s orchestrator must not store effort", agent)
			}
		}

		cfg.Models.Kanban["codex"]["hard_model"] = "mutated-hard"
		cfg.Models.Chat["codex"]["model"] = "mutated-chat"
		testassert.NotEq(t, cfg.Models.Orchestrator["codex"]["model"], "mutated-hard")
		testassert.NotEq(t, cfg.Models.Orchestrator["codex"]["model"], "mutated-chat")

		cloned := Clone(cfg)
		cloned.OrchestratorAgent = "claude"
		cloned.Models.Orchestrator["claude"]["model"] = "cloned-orch"
		testassert.NotEq(t, cfg.OrchestratorAgent, "claude")
		testassert.NotEq(t, cfg.Models.Orchestrator["claude"]["model"], "cloned-orch")

		again := mustValidateJSON(t, testkit.MarshalJSON(t, cfg))
		testassert.Eq(t, again.OrchestratorAgent, cfg.OrchestratorAgent)
		agent, model, effort := ResolveOrchestrator(again)
		wantAgent, wantModel, wantEffort := ResolveOrchestrator(cfg)
		testassert.Eq(t, agent, wantAgent)
		testassert.Eq(t, model, wantModel)
		testassert.Eq(t, effort, wantEffort)
	})

	t.Run("rejects invalid orchestrator values and keeps unknown agent refs", func(t *testing.T) {
		setupHome(t)
		for _, tc := range []struct {
			models   any
			fragment string
		}{
			{map[string]any{"orchestrator": map[string]any{"codex": map[string]any{"model": 1}}}, "models.orchestrator.codex.model"},
			{map[string]any{"orchestrator": map[string]any{"codex": map[string]any{"model": "a\nb"}}}, "models.orchestrator.codex.model"},
			{map[string]any{"orchestrator": map[string]any{"codex": map[string]any{"effort": "hi\x00gh"}}}, "models.orchestrator.codex.effort"},
		} {
			testassert.ErrContains(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"models": tc.models}))), tc.fragment)
		}

		cfg := mustValidate(t, minimalPayload(map[string]any{
			"orchestrator_agent": "futureorch",
			"models": map[string]any{
				"orchestrator": map[string]any{
					"futureorch": map[string]any{"model": "future-m"},
					"codex":      map[string]any{"model": "codex-orch", "future_field": true},
				},
			},
		}))
		testassert.Eq(t, cfg.OrchestratorAgent, "futureorch")
		var refFields []string
		for _, ref := range UnknownAgentRefs(cfg) {
			refFields = append(refFields, ref.Field+"="+ref.Agent)
		}
		testassert.True(t, strings.Contains(strings.Join(refFields, ","), "orchestrator_agent=futureorch"), "refs=%v", refFields)
		var ignoredPaths []string
		for _, item := range cfg.Ignored {
			ignoredPaths = append(ignoredPaths, item.PathString()+"="+item.Kind)
		}
		joined := strings.Join(ignoredPaths, ",")
		testassert.Contains(t, joined, "models.orchestrator.futureorch="+IgnoredAgent)
		testassert.Contains(t, joined, "models.orchestrator.codex.future_field="+IgnoredField)
	})

	t.Run("repair copies legacy large shared model and effortless agent once and stays independent", func(t *testing.T) {
		path := writeRawScope(t, `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "claude",
			"kanban_agents": {"large": "claude", "small": "codex"},
			"chat_agent": "grok",
			"launcher": "foreground",
			"reviewers": {"PMQA": "codex", "Security": "codex"},
			"future_top": "keep-me",
			"models": {
				"kanban": {
					"claude": {"large_model": "claude-legacy-hard", "large_effort": "max", "small_model": "claude-small"},
					"codex": {"model": "codex-shared-model", "large_effort": "low"},
					"cursor": {"large_model": "cursor-hard-model"}
				}
			}
		}`)
		cfg, res := mustRepair(t)
		testassert.True(t, res.Changed)
		testassert.NotEq(t, res.BackupPath, "")
		testassert.Eq(t, cfg.OrchestratorAgent, "claude")
		testassert.Eq(t, cfg.Models.Orchestrator["claude"]["model"], "claude-legacy-hard")
		testassert.Eq(t, cfg.Models.Orchestrator["claude"]["effort"], "max")
		testassert.Eq(t, cfg.Models.Orchestrator["codex"]["model"], "codex-shared-model")
		testassert.Eq(t, cfg.Models.Orchestrator["codex"]["effort"], "low")
		testassert.Eq(t, cfg.Models.Orchestrator["cursor"]["model"], "cursor-hard-model")
		testassert.NoKey(t, cfg.Models.Orchestrator["cursor"], "effort")
		testassert.Eq(t, cfg.ChatAgent, "grok")

		savedRaw := readScope(t, path)
		testassert.Eq[any](t, savedRaw["future_top"], "keep-me")
		testassert.Eq[any](t, savedRaw["orchestrator_agent"], "claude")

		_, second := mustRepair(t)
		testassert.False(t, second.Changed, "second repair must be a no-op")

		cfg.KanbanAgents["hard"] = "grok"
		cfg.Models.Kanban["claude"]["hard_model"] = "changed-hard-model"
		cfg.Models.Kanban["claude"]["hard_effort"] = "low"
		cfg.Models.Kanban["codex"]["hard_model"] = "changed-codex-hard"
		testassert.NoErr(t, testassert.ErrOf(Save(cfg)))

		reloaded := mustLoadScope(t, false)
		testassert.Eq(t, reloaded.OrchestratorAgent, "claude")
		testassert.Eq(t, reloaded.Models.Orchestrator["claude"]["model"], "claude-legacy-hard")
		testassert.Eq(t, reloaded.Models.Orchestrator["claude"]["effort"], "max")
		testassert.Eq(t, reloaded.Models.Orchestrator["codex"]["model"], "codex-shared-model")

		reloaded.OrchestratorAgent = "codex"
		reloaded.Models.Orchestrator["codex"]["model"] = "orch-only-model"
		reloaded.Models.Orchestrator["codex"]["effort"] = "high"
		testassert.NoErr(t, testassert.ErrOf(Save(reloaded)))

		afterOrchEdit := mustLoadScope(t, false)
		testassert.Eq(t, afterOrchEdit.KanbanAgents["hard"], "grok")
		testassert.Eq(t, afterOrchEdit.Models.Kanban["claude"]["hard_model"], "changed-hard-model")
		testassert.Eq(t, afterOrchEdit.Models.Kanban["codex"]["hard_model"], "changed-codex-hard")
		testassert.Eq(t, afterOrchEdit.ChatAgent, "grok")
		testassert.Eq(t, afterOrchEdit.OrchestratorAgent, "codex")
		testassert.Eq(t, afterOrchEdit.Models.Orchestrator["codex"]["model"], "orch-only-model")
	})

	t.Run("repair preserves explicit empty orchestrator values and fills missing entries", func(t *testing.T) {
		writeRawScope(t, `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "codex",
			"kanban_agents": {"hard": "codex", "standard": "codex", "routine": "codex", "frontier": "codex"},
			"orchestrator_agent": "claude",
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
			"models": {
				"kanban": {
					"claude": {"hard_model": "claude-hard", "hard_effort": "high"},
					"codex": {"hard_model": "codex-hard", "hard_effort": "medium"}
				},
				"orchestrator": {
					"claude": {"model": "", "effort": ""}
				}
			}
		}`)
		cfg, _ := mustRepair(t)
		testassert.Eq(t, cfg.OrchestratorAgent, "claude")
		testassert.Eq(t, cfg.Models.Orchestrator["claude"]["model"], "")
		testassert.Eq(t, cfg.Models.Orchestrator["claude"]["effort"], "")
		testassert.Eq(t, cfg.Models.Orchestrator["codex"]["model"], "codex-hard")
		testassert.Eq(t, cfg.Models.Orchestrator["codex"]["effort"], "medium")

		_, second := mustRepair(t)
		testassert.False(t, second.Changed)
	})

	t.Run("repair copies effective built-in hard effort when sparse hard entry omits hard_effort", func(t *testing.T) {
		path := writeRawScope(t, `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "codex",
			"kanban_agents": {"hard": "codex", "standard": "codex", "routine": "codex", "frontier": "codex"},
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
			"models": {
				"kanban": {
					"codex": {"hard_model": "custom-codex"},
					"claude": {"hard_model": "custom-claude", "hard_effort": ""}
				}
			}
		}`)
		cfg, res := mustRepair(t)
		testassert.True(t, res.Changed)
		testassert.Eq(t, cfg.Models.Orchestrator["codex"]["model"], "custom-codex")
		testassert.Eq(t, cfg.Models.Orchestrator["codex"]["effort"], DefaultModels().Kanban["codex"]["hard_effort"])
		testassert.Eq(t, cfg.Models.Orchestrator["claude"]["model"], "custom-claude")
		testassert.Eq(t, cfg.Models.Orchestrator["claude"]["effort"], "")

		savedRaw := readScope(t, path)
		effortVal, ok := OverlayGet(savedRaw, "models", "orchestrator", "codex", "effort")
		testassert.True(t, ok)
		testassert.Eq[any](t, effortVal, DefaultModels().Kanban["codex"]["hard_effort"])
		claudeEffort, ok := OverlayGet(savedRaw, "models", "orchestrator", "claude", "effort")
		testassert.True(t, ok)
		testassert.Eq[any](t, claudeEffort, "")
	})

	t.Run("LoadWithDisplay fills effective orchestrator effort for sparse entries and keeps explicit empty", func(t *testing.T) {
		writeRawScope(t, `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "codex",
			"kanban_agents": {"hard": "codex", "standard": "codex", "routine": "codex", "frontier": "codex"},
			"orchestrator_agent": "codex",
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
			"models": {
				"orchestrator": {
					"codex": {"model": "custom-codex"},
					"claude": {"model": "", "effort": ""}
				}
			}
		}`)
		layered, err := LoadWithDisplay(false)
		testassert.NoErr(t, err)
		testassert.Eq(t, layered.Display.Models.Orchestrator["codex"]["model"], "custom-codex")
		testassert.Eq(t, layered.Display.Models.Orchestrator["codex"]["effort"], DefaultModels().Orchestrator["codex"]["effort"])
		testassert.Eq(t, layered.Display.Models.Orchestrator["claude"]["model"], "")
		testassert.Eq(t, layered.Display.Models.Orchestrator["claude"]["effort"], "")
	})

	t.Run("format lines and agents in use include orchestrator", func(t *testing.T) {
		setupHome(t)
		cfg := completeDefaultConfig()
		for _, tier := range ExecutionTiers {
			cfg.KanbanAgents[tier] = "codex"
		}
		cfg.ChatAgent = "claude"
		cfg.OrchestratorAgent = "grok"
		cfg.Models.Orchestrator["grok"] = map[string]string{"model": "grok-orch", "effort": "high"}
		testassert.DeepEq(t, KanbanAgentsInUse(cfg), []string{"codex"})
		testassert.DeepEq(t, ExecutionAgentsInUse(cfg), []string{"codex", "claude", "grok"})
		joined := mustFormatLines(t, cfg)
		testassert.Contains(t, joined, Text("config.orchestrator_agent")+": grok")
		testassert.Contains(t, joined, Text("config.orchestrator_model")+": grok-orch (high)")
	})
}

func TestProjectOverlayOrchestratorMigration(t *testing.T) {
	t.Run("upgrade global first then open old project preserves hard overrides without polluting global or peers", func(t *testing.T) {
		base := t.TempDir()
		scopePath := filepath.Join(base, "config.json")
		t.Setenv(EnvConfig, scopePath)

		oldGlobal := `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "codex",
			"kanban_agents": {"frontier": "codex", "hard": "codex", "standard": "codex", "routine": "codex"},
			"chat_agent": "codex",
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
			"models": {
				"kanban": {
					"codex": {"hard_model": "global-codex-hard", "hard_effort": "high"},
					"claude": {"hard_model": "global-claude-hard", "hard_effort": "medium"}
				}
			}
		}`
		testkit.WriteFile(t, scopePath, oldGlobal)

		projA := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(base, "proj-a")), testkit.WithInitialCommit())
		overlayA := filepath.Join(projA, OverlayFilename)
		origA := `{
  "future_proj_key": "keep-a",
  "kanban_agents": {
    "hard": "claude"
  },
  "models": {
    "kanban": {
      "claude": {
        "hard_model": "proj-a-claude",
        "hard_effort": "max"
      }
    }
  }
}
`
		testkit.WriteFile(t, overlayA, origA)

		projB := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(base, "proj-b")), testkit.WithInitialCommit())
		overlayB := filepath.Join(projB, OverlayFilename)
		origB := "{\n  \"launcher\": \"foreground\"\n}\n"
		testkit.WriteFile(t, overlayB, origB)

		t.Chdir(projB)
		globalCfg, res := mustRepair(t)
		testassert.True(t, res.Changed)
		testassert.Eq(t, globalCfg.OrchestratorAgent, "codex")
		testassert.Eq(t, globalCfg.Models.Orchestrator["codex"]["model"], "global-codex-hard")
		testassert.Eq(t, globalCfg.Models.Orchestrator["claude"]["model"], "global-claude-hard")

		resB, err := MigrateProjectOverlay(projB)
		testassert.NoErr(t, err)
		testassert.False(t, resB.Changed)
		testassert.Eq(t, testkit.ReadFile(t, overlayB), origB)

		t.Chdir(projA)
		readOnlyCfg := mustLoad(t, false)
		testassert.Eq(t, readOnlyCfg.OrchestratorAgent, "claude")
		testassert.Eq(t, readOnlyCfg.Models.Orchestrator["claude"]["model"], "proj-a-claude")
		testassert.Eq(t, readOnlyCfg.Models.Orchestrator["claude"]["effort"], "max")
		testassert.Eq(t, testkit.ReadFile(t, overlayA), origA, "read-only Load must not rewrite project overlay")

		resA, err := MigrateProjectOverlay(projA)
		testassert.NoErr(t, err)
		testassert.True(t, resA.Changed)
		testassert.NotEq(t, resA.BackupPath, "")

		rawA := readScope(t, overlayA)
		testassert.Eq[any](t, rawA["orchestrator_agent"], "claude")
		testassert.Eq[any](t, rawA["future_proj_key"], "keep-a")
		mVal, ok := OverlayGet(rawA, "models", "orchestrator", "claude", "model")
		testassert.True(t, ok)
		testassert.Eq[any](t, mVal, "proj-a-claude")
		eVal, ok := OverlayGet(rawA, "models", "orchestrator", "claude", "effort")
		testassert.True(t, ok)
		testassert.Eq[any](t, eVal, "max")

		scopeAfter := mustLoadScope(t, false)
		testassert.Eq(t, scopeAfter.OrchestratorAgent, "codex")
		testassert.Eq(t, scopeAfter.Models.Orchestrator["claude"]["model"], "global-claude-hard")
		testassert.Eq(t, testkit.ReadFile(t, overlayB), origB)

		resA2, err := MigrateProjectOverlay(projA)
		testassert.NoErr(t, err)
		testassert.False(t, resA2.Changed)

		baseline := CloneOverlay(rawA)
		edited := CloneOverlay(rawA)
		OverlaySet(edited, "grok", "kanban_agents", "hard")
		OverlaySet(edited, "new-hard-model", "models", "kanban", "claude", "hard_model")
		testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlayA, edited, baseline)))

		afterHardEdit := mustLoad(t, false)
		testassert.Eq(t, afterHardEdit.KanbanAgents["hard"], "grok")
		testassert.Eq(t, afterHardEdit.OrchestratorAgent, "claude")
		testassert.Eq(t, afterHardEdit.Models.Orchestrator["claude"]["model"], "proj-a-claude")

		baseline = CloneOverlay(edited)
		restored := CloneOverlay(edited)
		OverlayDelete(restored, "orchestrator_agent")
		OverlayDelete(restored, "models", "orchestrator")
		testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlayA, restored, baseline)))

		afterRestore := mustLoad(t, false)
		testassert.Eq(t, afterRestore.KanbanAgents["hard"], "grok")
		testassert.Eq(t, afterRestore.OrchestratorAgent, "codex")
		testassert.Eq(t, afterRestore.Models.Orchestrator["codex"]["model"], "global-codex-hard")
	})

	t.Run("SaveOverlayIfUnchanged migrates unmigrated legacy overlay when saving binding fields from another cwd", func(t *testing.T) {
		base := t.TempDir()
		scopePath := filepath.Join(base, "config.json")
		t.Setenv(EnvConfig, scopePath)
		testkit.WriteFile(t, scopePath, `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "codex",
			"kanban_agents": {"frontier": "codex", "hard": "codex", "standard": "codex", "routine": "codex"},
			"chat_agent": "codex",
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
			"models": {
				"kanban": {
					"codex": {"hard_model": "global-codex-hard", "hard_effort": "high"},
					"claude": {"hard_model": "global-claude-hard", "hard_effort": "medium"}
				}
			}
		}`)

		projA := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(base, "proj-a")), testkit.WithInitialCommit())
		overlayA := filepath.Join(projA, OverlayFilename)
		testkit.WriteFile(t, overlayA, `{
  "kanban_agents": {
    "hard": "claude"
  },
  "models": {
    "kanban": {
      "claude": {
        "hard_model": "proj-a-claude",
        "hard_effort": "max"
      }
    }
  }
}
`)
		projB := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(base, "proj-b")), testkit.WithInitialCommit())
		t.Chdir(projB)
		_, res := mustRepair(t)
		testassert.True(t, res.Changed)

		baseline, err := ReadOverlayFile(overlayA)
		testassert.NoErr(t, err)
		edited := CloneOverlay(baseline)
		OverlaySet(edited, "demo", "project", "name")
		OverlaySet(edited, "http://127.0.0.1:7979", "server", "url")
		testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlayA, edited, baseline)))

		rawA := readScope(t, overlayA)
		testassert.Eq[any](t, rawA["orchestrator_agent"], "claude")
		mVal, ok := OverlayGet(rawA, "models", "orchestrator", "claude", "model")
		testassert.True(t, ok)
		testassert.Eq[any](t, mVal, "proj-a-claude")
		eVal, ok := OverlayGet(rawA, "models", "orchestrator", "claude", "effort")
		testassert.True(t, ok)
		testassert.Eq[any](t, eVal, "max")
		pVal, ok := OverlayGet(rawA, "project", "name")
		testassert.True(t, ok)
		testassert.Eq[any](t, pVal, "demo")

		syncedAgent, ok := OverlayGet(edited, "orchestrator_agent")
		testassert.True(t, ok)
		testassert.Eq[any](t, syncedAgent, "claude")

		restored := CloneOverlay(edited)
		OverlayDelete(restored, "orchestrator_agent")
		OverlayDelete(restored, "models", "orchestrator")
		testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlayA, restored, edited)))

		t.Chdir(projA)
		afterRestore := mustLoad(t, false)
		testassert.Eq(t, afterRestore.KanbanAgents["hard"], "claude")
		testassert.Eq(t, afterRestore.OrchestratorAgent, "codex")
		testassert.Eq(t, afterRestore.Models.Orchestrator["codex"]["model"], "global-codex-hard")
	})

	t.Run("fresh host SaveOverlayIfUnchanged migrates legacy large overlay when saving binding fields from another cwd", func(t *testing.T) {
		base := t.TempDir()
		scopePath := filepath.Join(base, "config.json")
		t.Setenv(EnvConfig, scopePath)
		scope := completeDefaultConfig()
		scope.OrchestratorAgent = "codex"
		scope.Models.Orchestrator["codex"] = map[string]string{"model": "global-codex-orch", "effort": "high"}
		scope.Models.Orchestrator["claude"] = map[string]string{"model": "global-claude-orch", "effort": "medium"}
		testassert.NoErr(t, testassert.ErrOf(Save(scope)))

		projA := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(base, "proj-large")), testkit.WithInitialCommit())
		overlayA := filepath.Join(projA, OverlayFilename)
		testkit.WriteFile(t, overlayA, `{
  "kanban_agents": {
    "large": "claude"
  },
  "models": {
    "kanban": {
      "claude": {
        "large_model": "proj-legacy-claude",
        "large_effort": "max"
      }
    }
  }
}
`)
		projB := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(base, "proj-other")), testkit.WithInitialCommit())
		t.Chdir(projB)

		baseline, err := ReadOverlayFile(overlayA)
		testassert.NoErr(t, err)
		edited := CloneOverlay(baseline)
		OverlaySet(edited, "demo", "project", "name")
		OverlaySet(edited, "http://127.0.0.1:7979", "server", "url")
		testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlayA, edited, baseline)))

		rawA := readScope(t, overlayA)
		testassert.Eq[any](t, rawA["orchestrator_agent"], "claude")
		mVal, ok := OverlayGet(rawA, "models", "orchestrator", "claude", "model")
		testassert.True(t, ok)
		testassert.Eq[any](t, mVal, "proj-legacy-claude")
		eVal, ok := OverlayGet(rawA, "models", "orchestrator", "claude", "effort")
		testassert.True(t, ok)
		testassert.Eq[any](t, eVal, "max")

		t.Chdir(projA)
		loaded := mustLoad(t, false)
		testassert.Eq(t, loaded.OrchestratorAgent, "claude")
		testassert.Eq(t, loaded.Models.Orchestrator["claude"]["model"], "proj-legacy-claude")
		testassert.Eq(t, loaded.Models.Orchestrator["claude"]["effort"], "max")
	})

	t.Run("empty project hard_model falls back to global shared model during migration", func(t *testing.T) {
		base := t.TempDir()
		scopePath := filepath.Join(base, "config.json")
		t.Setenv(EnvConfig, scopePath)
		testkit.WriteFile(t, scopePath, `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "codex",
			"kanban_agents": {"frontier": "codex", "hard": "codex", "standard": "codex", "routine": "codex"},
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
			"models": {
				"kanban": {
					"codex": {"model": "global-shared", "hard_model": "global-hard", "hard_effort": "high"}
				}
			}
		}`)

		proj := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(base, "proj-shared-fallback")), testkit.WithInitialCommit())
		overlayPath := filepath.Join(proj, OverlayFilename)
		testkit.WriteFile(t, overlayPath, `{
  "models": {
    "kanban": {
      "codex": {
        "hard_model": ""
      }
    }
  }
}
`)
		t.Chdir(proj)
		_, res := mustRepair(t)
		testassert.True(t, res.Changed)

		preview := mustLoad(t, false)
		_, previewModel, previewEffort := ResolveOrchestrator(preview)
		testassert.Eq(t, previewModel, "global-shared")
		testassert.Eq(t, previewEffort, "high")

		mig, err := MigrateProjectOverlay(proj)
		testassert.NoErr(t, err)
		testassert.True(t, mig.Changed)

		raw := readScope(t, overlayPath)
		mVal, ok := OverlayGet(raw, "models", "orchestrator", "codex", "model")
		testassert.True(t, ok)
		testassert.Eq[any](t, mVal, "global-shared")

		reloaded := mustLoad(t, false)
		_, model, effort := ResolveOrchestrator(reloaded)
		testassert.Eq(t, model, "global-shared")
		testassert.Eq(t, effort, "high")
	})

	t.Run("sparse global upgrade snapshot preserves field absence for kanban_agent and shared model overlays", func(t *testing.T) {
		base := t.TempDir()
		scopePath := filepath.Join(base, "config.json")
		t.Setenv(EnvConfig, scopePath)
		testkit.WriteFile(t, scopePath, `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "codex",
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}}
		}`)

		proj := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(base, "proj-sparse-global")), testkit.WithInitialCommit())
		overlayPath := filepath.Join(proj, OverlayFilename)
		testkit.WriteFile(t, overlayPath, `{
  "kanban_agent": "claude",
  "models": {
    "kanban": {
      "claude": {
        "model": "opus"
      }
    }
  }
}
`)
		t.Chdir(proj)
		preUpgrade := mustLoad(t, false)
		testassert.Eq(t, preUpgrade.KanbanAgents["hard"], "claude")
		testassert.Eq(t, KanbanModelFor(preUpgrade.Models.Kanban["claude"], "hard"), "opus")

		_, res := mustRepair(t)
		testassert.True(t, res.Changed)

		preview := mustLoad(t, false)
		agent, model, _ := ResolveOrchestrator(preview)
		testassert.Eq(t, agent, "claude")
		testassert.Eq(t, model, "opus")

		mig, err := MigrateProjectOverlay(proj)
		testassert.NoErr(t, err)
		testassert.True(t, mig.Changed)

		raw := readScope(t, overlayPath)
		testassert.Eq[any](t, raw["orchestrator_agent"], "claude")
		mVal, ok := OverlayGet(raw, "models", "orchestrator", "claude", "model")
		testassert.True(t, ok)
		testassert.Eq[any](t, mVal, "opus")

		reloaded := mustLoad(t, false)
		agent, model, _ = ResolveOrchestrator(reloaded)
		testassert.Eq(t, agent, "claude")
		testassert.Eq(t, model, "opus")
	})

	t.Run("uninstalled global kanban_agent in upgrade snapshot still migrates project hard model", func(t *testing.T) {
		base := t.TempDir()
		scopePath := filepath.Join(base, "config.json")
		t.Setenv(EnvConfig, scopePath)
		testkit.WriteFile(t, scopePath, `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "custom-agent",
			"kanban_agents": {"hard": "codex", "standard": "custom-agent"},
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
			"models": {
				"kanban": {
					"codex": {"hard_model": "global-codex-hard", "hard_effort": "high"}
				}
			}
		}`)

		proj := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(base, "proj-uninstalled-global-agent")), testkit.WithInitialCommit())
		overlayPath := filepath.Join(proj, OverlayFilename)
		testkit.WriteFile(t, overlayPath, `{
  "models": {
    "kanban": {
      "codex": {
        "hard_model": "proj-codex-hard"
      }
    }
  }
}
`)
		t.Chdir(proj)
		_, res := mustRepair(t)
		testassert.True(t, res.Changed)

		preview := mustLoad(t, false)
		agent, model, effort := ResolveOrchestrator(preview)
		testassert.Eq(t, agent, "codex")
		testassert.Eq(t, model, "proj-codex-hard")
		testassert.Eq(t, effort, "high")

		mig, err := MigrateProjectOverlay(proj)
		testassert.NoErr(t, err)
		testassert.True(t, mig.Changed)

		raw := readScope(t, overlayPath)
		mVal, ok := OverlayGet(raw, "models", "orchestrator", "codex", "model")
		testassert.True(t, ok)
		testassert.Eq[any](t, mVal, "proj-codex-hard")

		reloaded := mustLoad(t, false)
		agent, model, effort = ResolveOrchestrator(reloaded)
		testassert.Eq(t, agent, "codex")
		testassert.Eq(t, model, "proj-codex-hard")
		testassert.Eq(t, effort, "high")
	})

	t.Run("post-upgrade hard edit on new project does not re-derive orchestrator", func(t *testing.T) {
		r := setupRepoScope(t)
		scope := completeDefaultConfig()
		scope.OrchestratorAgent = "codex"
		scope.Models.Orchestrator["codex"] = map[string]string{"model": "global-orch", "effort": "high"}
		testassert.NoErr(t, testassert.ErrOf(Save(scope)))

		overlay := map[string]any{
			"kanban_agents": map[string]any{"hard": "claude"},
			"models":        map[string]any{"kanban": map[string]any{"claude": map[string]any{"hard_model": "proj-hard-only"}}},
		}
		testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(r.overlay, overlay, map[string]any{})))

		res, err := MigrateProjectOverlay(r.main)
		testassert.NoErr(t, err)
		testassert.False(t, res.Changed)

		cfg := mustLoad(t, false)
		testassert.Eq(t, cfg.KanbanAgents["hard"], "claude")
		testassert.Eq(t, cfg.OrchestratorAgent, "codex")
		testassert.Eq(t, cfg.Models.Orchestrator["codex"]["model"], "global-orch")
	})

	t.Run("unconfigured new custom agent uses its own defaults", func(t *testing.T) {
		setupHome(t)
		dir := filepath.Join(t.TempDir(), "agents")
		testassert.NoErr(t, os.MkdirAll(dir, 0o755))
		def := `{
			"schema_version": 2,
			"name": "customorch",
			"path": "customorch-bin",
			"args": {"start": ["--model", "{model}", "{prompt}"], "resume": ["{session}"]},
			"session": {"mode": "generated"}
		}`
		testkit.WriteFile(t, filepath.Join(dir, "customorch.json"), def)
		prevDirs := AgentDefinitionDirs
		AgentDefinitionDirs = func() []AgentDefinitionDir {
			return []AgentDefinitionDir{{Source: AgentSourceGlobal, Root: filepath.Dir(dir), Path: dir}}
		}
		t.Cleanup(func() {
			AgentDefinitionDirs = prevDirs
			ReloadAgentDefinitions()
		})
		ReloadAgentDefinitions()

		cfg := completeDefaultConfig()
		cfg.OrchestratorAgent = "claude"
		cfg.Models.Orchestrator["claude"] = map[string]string{"model": "claude-orch", "effort": "high"}
		delete(cfg.Models.Orchestrator, "customorch")
		cfg.Models.Kanban["customorch"] = map[string]string{"hard_model": "custom-hard"}

		m, e := OrchestratorModelFor(cfg, "customorch")
		testassert.Eq(t, m, "")
		testassert.Eq(t, e, "")

		var doc map[string]any
		testassert.NoErr(t, json.Unmarshal(testkit.MarshalJSON(t, cfg), &doc))
		testassert.Eq[any](t, doc["orchestrator_agent"], "claude")
	})
}

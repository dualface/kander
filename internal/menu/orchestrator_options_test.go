package menu

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestOrchestratorOptionsSessionAndOverlay(t *testing.T) {
	t.Run("global switch edits saves and restores previous agent memory", func(t *testing.T) {
		s, path := sessionWith(t, config.TargetScope, func(cfg *config.Config) {
			cfg.KanbanAgents["hard"] = "codex"
			cfg.ChatAgent = "codex"
			cfg.OrchestratorAgent = "codex"
			cfg.Models.Kanban["codex"]["hard_model"] = "codex-hard"
			cfg.Models.Chat["codex"]["model"] = "codex-chat"
			cfg.Models.Orchestrator["codex"] = map[string]string{"model": "codex-orch", "effort": "high"}
			cfg.Models.Orchestrator["claude"] = map[string]string{"model": "claude-orch", "effort": "medium"}
		}, nil)

		fields := s.OrchestratorModelFieldsFor()
		testassert.Len(t, fields, 2)
		testassert.Eq(t, fields[0].Value(), "codex-orch")
		testassert.Eq(t, fields[1].Value(), "high")

		fields[0].Set("codex-orch-edited")
		s.NoteModelOverride(fields[0], "codex-orch-edited")

		s.SetOrchestratorAgent("claude")
		testassert.Eq(t, s.Config.OrchestratorAgent, "claude")
		claudeFields := s.OrchestratorModelFieldsFor()
		testassert.Len(t, claudeFields, 2)
		testassert.Eq(t, claudeFields[0].Value(), "claude-orch")
		testassert.Eq(t, claudeFields[1].Value(), "medium")

		s.SetOrchestratorAgent("cursor")
		cursorFields := s.OrchestratorModelFieldsFor()
		testassert.Len(t, cursorFields, 1)

		s.SetOrchestratorAgent("codex")
		backFields := s.OrchestratorModelFieldsFor()
		testassert.Eq(t, backFields[0].Value(), "codex-orch-edited")
		testassert.Eq(t, backFields[1].Value(), "high")

		saved := savedConfig(t, s, path)
		testassert.Eq(t, saved.OrchestratorAgent, "codex")
		testassert.Eq(t, saved.Models.Orchestrator["codex"]["model"], "codex-orch-edited")
		testassert.Eq(t, saved.Models.Kanban["codex"]["hard_model"], "codex-hard")
		testassert.Eq(t, saved.Models.Chat["codex"]["model"], "codex-chat")
	})

	t.Run("switching orchestrator agent preserves persisted explicit empty model and effort", func(t *testing.T) {
		s, path := sessionWith(t, config.TargetScope, func(cfg *config.Config) {
			cfg.KanbanAgents["hard"] = "codex"
			cfg.OrchestratorAgent = "codex"
			cfg.Models.Orchestrator["codex"] = map[string]string{"model": "codex-orch", "effort": "high"}
			cfg.Models.Orchestrator["claude"] = map[string]string{"model": "", "effort": ""}
		}, nil)

		s.SetOrchestratorAgent("claude")
		fields := s.OrchestratorModelFieldsFor()
		testassert.Len(t, fields, 2)
		testassert.Eq(t, fields[0].Value(), "")
		testassert.Eq(t, fields[1].Value(), "")

		saved := savedConfig(t, s, path)
		testassert.Eq(t, saved.OrchestratorAgent, "claude")
		testassert.Eq(t, saved.Models.Orchestrator["claude"]["model"], "")
		testassert.Eq(t, saved.Models.Orchestrator["claude"]["effort"], "")
	})

	t.Run("project overlay edit pins orchestrator agent and section restore returns to global", func(t *testing.T) {
		s, path := projectSession(t, func(cfg *config.Config) {
			cfg.KanbanAgents["hard"] = "codex"
			cfg.OrchestratorAgent = "codex"
			cfg.Models.Orchestrator["codex"] = map[string]string{"model": "global-orch", "effort": "high"}
			cfg.Models.Orchestrator["claude"] = map[string]string{"model": "global-claude-orch", "effort": "medium"}
		}, `{"kanban_agents":{"hard":"grok"}}`)

		fields := s.OrchestratorModelFieldsFor()
		testassert.False(t, s.FieldOverridden("orchestrator_agent"))
		fields[0].Set("proj-codex-orch")
		s.NoteModelOverride(fields[0], "proj-codex-orch")
		testassert.True(t, s.FieldOverridden("orchestrator_agent"))
		testassert.True(t, s.FieldOverridden("models", "orchestrator", "codex", "model"))

		s.SetOrchestratorAgent("claude")
		claudeFields := s.OrchestratorModelFieldsFor()
		claudeFields[0].Set("proj-claude-orch")
		s.NoteModelOverride(claudeFields[0], "proj-claude-orch")
		claudeFields[1].Set("max")
		s.NoteModelOverride(claudeFields[1], "max")

		afterSave := savedOverlay(t, s, path)
		assertOverlayEq(t, afterSave, "claude", "orchestrator_agent")
		assertOverlayEq(t, afterSave, "proj-claude-orch", "models", "orchestrator", "claude", "model")
		assertOverlayEq(t, afterSave, "max", "models", "orchestrator", "claude", "effort")

		testassert.NoErr(t, s.RestoreInherit("orchestrator_agent"))
		testassert.NoErr(t, s.RestoreInherit("models", "orchestrator"))
		afterPartialRestore := savedOverlay(t, s, path)
		testassert.False(t, config.OverlayHas(afterPartialRestore, "orchestrator_agent"))
		testassert.False(t, config.OverlayHas(afterPartialRestore, "models", "orchestrator"))
		assertOverlayEq(t, afterPartialRestore, "grok", "kanban_agents", "hard")

		loaded, err := config.LoadFor(filepath.Dir(path))
		testassert.NoErr(t, err)
		testassert.Eq(t, loaded.KanbanAgents["hard"], "grok")
		testassert.Eq(t, loaded.OrchestratorAgent, "codex")
		testassert.Eq(t, loaded.Models.Orchestrator["codex"]["model"], "global-orch")

		s.SetOrchestratorAgent("claude")
		testassert.NoErr(t, s.RestoreSection("execution"))
		testassert.False(t, config.OverlayHas(s.overlayRaw, "orchestrator_agent"))
		testassert.False(t, config.OverlayHas(s.overlayRaw, "models", "orchestrator"))
	})

	t.Run("configuredAgentNames includes orchestrator-only agent", func(t *testing.T) {
		cfg := config.DefaultConfig()
		cfg.OrchestratorAgent = "grok"
		names := configuredAgentNames(cfg)
		testassert.True(t, slices.Contains(names, "grok"), "names=%v", names)
	})

	t.Run("version refresh migrates old global config and registered old project overlay", func(t *testing.T) {
		env := newRefreshEnv(t)
		oldScope := `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "codex",
			"kanban_agents": {"hard": "codex", "standard": "codex", "routine": "codex", "frontier": "codex"},
			"chat_agent": "codex",
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
			"models": {
				"kanban": {
					"codex": {"hard_model": "global-hard-m", "hard_effort": "high"},
					"claude": {"hard_model": "global-claude-m", "hard_effort": "medium"}
				}
			}
		}`
		testkit.WriteFile(t, env.paths.ConfigPath, oldScope)

		repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "registered-proj")), testkit.WithInitialCommit())
		overlayPath := filepath.Join(repo, config.OverlayFilename)
		testkit.WriteFile(t, overlayPath, `{
			"kanban_agents": {"hard": "claude"},
			"models": {"kanban": {"claude": {"hard_model": "proj-hard-m", "hard_effort": "max"}}}
		}`)
		testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
			r.Version = "v2.0.0-beta.22"
			r.Projects = append(r.Projects, remote.ProjectRegistration{ServerURL: "http://127.0.0.1:7979", Project: "demo", Root: repo})
			return nil
		}))

		got := RefreshForVersion()
		testassert.Eq(t, got.Status, VersionRefreshDone)

		scopeCfg, err := config.LoadScope(false)
		testassert.NoErr(t, err)
		testassert.Eq(t, scopeCfg.OrchestratorAgent, "codex")
		testassert.Eq(t, scopeCfg.Models.Orchestrator["codex"]["model"], "global-hard-m")
		testassert.Eq(t, scopeCfg.Models.Orchestrator["codex"]["effort"], "high")

		overlayRaw, err := config.ReadOverlayFile(overlayPath)
		testassert.NoErr(t, err)
		assertOverlayEq(t, overlayRaw, "claude", "orchestrator_agent")
		assertOverlayEq(t, overlayRaw, "proj-hard-m", "models", "orchestrator", "claude", "model")
		assertOverlayEq(t, overlayRaw, "max", "models", "orchestrator", "claude", "effort")
	})

	t.Run("suspended overlay migration keeps registered project overlay untouched during version refresh", func(t *testing.T) {
		env := newRefreshEnv(t)
		oldScope := `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "codex",
			"kanban_agents": {"hard": "codex", "standard": "codex", "routine": "codex", "frontier": "codex"},
			"chat_agent": "codex",
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
			"models": {
				"kanban": {
					"codex": {"hard_model": "global-hard-m", "hard_effort": "high"},
					"claude": {"hard_model": "global-claude-m", "hard_effort": "medium"}
				}
			}
		}`
		testkit.WriteFile(t, env.paths.ConfigPath, oldScope)

		repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "readonly-proj")), testkit.WithInitialCommit())
		overlayPath := filepath.Join(repo, config.OverlayFilename)
		origOverlay := "{\n  \"kanban_agents\": {\"hard\": \"claude\"},\n  \"models\": {\"kanban\": {\"claude\": {\"hard_model\": \"proj-hard-m\", \"hard_effort\": \"max\"}}}\n}\n"
		testkit.WriteFile(t, overlayPath, origOverlay)
		testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
			r.Version = "v2.0.0-beta.22"
			r.Projects = append(r.Projects, remote.ProjectRegistration{ServerURL: "http://127.0.0.1:7979", Project: "demo", Root: repo})
			return nil
		}))

		restore := config.SuspendProjectOverlayMigration()
		got := RefreshForVersion()
		restore()
		testassert.Eq(t, got.Status, VersionRefreshDone)

		scopeCfg, err := config.LoadScope(false)
		testassert.NoErr(t, err)
		testassert.Eq(t, scopeCfg.OrchestratorAgent, "codex")
		testassert.Eq(t, scopeCfg.Models.Orchestrator["codex"]["model"], "global-hard-m")
		testassert.Eq(t, testkit.ReadFile(t, overlayPath), origOverlay)
		matches, err := filepath.Glob(overlayPath + ".*")
		testassert.NoErr(t, err)
		testassert.Len(t, matches, 0)

		loaded, err := config.LoadFor(repo)
		testassert.NoErr(t, err)
		testassert.Eq(t, loaded.OrchestratorAgent, "claude")
		testassert.Eq(t, loaded.Models.Orchestrator["claude"]["model"], "proj-hard-m")
		testassert.Eq(t, loaded.Models.Orchestrator["claude"]["effort"], "max")
	})

	t.Run("deferred project migration after read-only refresh ignores later global hard model edits", func(t *testing.T) {
		env := newRefreshEnv(t)
		oldScope := `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "codex",
			"kanban_agents": {"hard": "codex", "standard": "codex", "routine": "codex", "frontier": "codex"},
			"chat_agent": "codex",
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
			"models": {
				"kanban": {
					"codex": {"hard_model": "model-A", "hard_effort": "medium"},
					"claude": {"hard_model": "claude-A", "hard_effort": "medium"}
				}
			}
		}`
		testkit.WriteFile(t, env.paths.ConfigPath, oldScope)

		repoEffort := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "effort-only-proj")), testkit.WithInitialCommit())
		overlayEffort := filepath.Join(repoEffort, config.OverlayFilename)
		testkit.WriteFile(t, overlayEffort, `{
  "models": {
    "kanban": {
      "codex": {
        "hard_effort": "high"
      }
    }
  }
}
`)
		repoAgent := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "agent-only-proj")), testkit.WithInitialCommit())
		overlayAgent := filepath.Join(repoAgent, config.OverlayFilename)
		testkit.WriteFile(t, overlayAgent, `{
  "kanban_agents": {
    "hard": "claude"
  }
}
`)
		testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
			r.Version = "v2.0.0-beta.22"
			r.Projects = append(r.Projects,
				remote.ProjectRegistration{ServerURL: "http://127.0.0.1:7979", Project: "effort-only", Root: repoEffort},
				remote.ProjectRegistration{ServerURL: "http://127.0.0.1:7979", Project: "agent-only", Root: repoAgent},
			)
			return nil
		}))

		restore := config.SuspendProjectOverlayMigration()
		got := RefreshForVersion()
		restore()
		testassert.Eq(t, got.Status, VersionRefreshDone)

		globalCfg, err := config.LoadScope(false)
		testassert.NoErr(t, err)
		globalCfg.Models.Kanban["codex"]["hard_model"] = "model-B"
		globalCfg.Models.Kanban["claude"]["hard_model"] = "claude-B"
		testassert.NoErr(t, testassert.ErrOf(config.Save(globalCfg)))

		resEffort, err := config.MigrateProjectOverlay(repoEffort)
		testassert.NoErr(t, err)
		testassert.True(t, resEffort.Changed)
		rawEffort, err := config.ReadOverlayFile(overlayEffort)
		testassert.NoErr(t, err)
		testassert.False(t, config.OverlayHas(rawEffort, "models", "orchestrator", "codex", "model"))
		assertOverlayEq(t, rawEffort, "high", "models", "orchestrator", "codex", "effort")

		loadedEffort, err := config.LoadFor(repoEffort)
		testassert.NoErr(t, err)
		agent, model, effort := config.ResolveOrchestrator(loadedEffort)
		testassert.Eq(t, agent, "codex")
		testassert.Eq(t, model, "model-A")
		testassert.Eq(t, effort, "high")

		resAgent, err := config.MigrateProjectOverlay(repoAgent)
		testassert.NoErr(t, err)
		testassert.True(t, resAgent.Changed)
		rawAgent, err := config.ReadOverlayFile(overlayAgent)
		testassert.NoErr(t, err)
		assertOverlayEq(t, rawAgent, "claude", "orchestrator_agent")
		testassert.False(t, config.OverlayHas(rawAgent, "models", "orchestrator"))

		loadedAgent, err := config.LoadFor(repoAgent)
		testassert.NoErr(t, err)
		agent, model, effort = config.ResolveOrchestrator(loadedAgent)
		testassert.Eq(t, agent, "claude")
		testassert.Eq(t, model, "claude-A")
		testassert.Eq(t, effort, "medium")
	})

	t.Run("deferred shared-model project migration preserves project shared model after later global hard_model edit", func(t *testing.T) {
		env := newRefreshEnv(t)
		oldScope := `{
			"schema_version": 1,
			"welcome_complete": true,
			"kanban_agent": "codex",
			"kanban_agents": {"hard": "codex", "standard": "codex", "routine": "codex", "frontier": "codex"},
			"chat_agent": "codex",
			"launcher": "foreground",
			"reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
			"models": {
				"kanban": {
					"codex": {"model": "global-A", "hard_model": "", "hard_effort": "high"}
				}
			}
		}`
		testkit.WriteFile(t, env.paths.ConfigPath, oldScope)

		repoShared := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "shared-model-proj")), testkit.WithInitialCommit())
		overlayShared := filepath.Join(repoShared, config.OverlayFilename)
		testkit.WriteFile(t, overlayShared, `{
  "models": {
    "kanban": {
      "codex": {
        "model": "project-A"
      }
    }
  }
}
`)
		testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
			r.Version = "v2.0.0-beta.22"
			r.Projects = append(r.Projects, remote.ProjectRegistration{ServerURL: "http://127.0.0.1:7979", Project: "shared-only", Root: repoShared})
			return nil
		}))

		restore := config.SuspendProjectOverlayMigration()
		got := RefreshForVersion()
		restore()
		testassert.Eq(t, got.Status, VersionRefreshDone)

		globalCfg, err := config.LoadScope(false)
		testassert.NoErr(t, err)
		globalCfg.Models.Kanban["codex"]["hard_model"] = "global-B"
		testassert.NoErr(t, testassert.ErrOf(config.Save(globalCfg)))

		res, err := config.MigrateProjectOverlay(repoShared)
		testassert.NoErr(t, err)
		testassert.True(t, res.Changed)

		rawShared, err := config.ReadOverlayFile(overlayShared)
		testassert.NoErr(t, err)
		assertOverlayEq(t, rawShared, "project-A", "models", "orchestrator", "codex", "model")

		loadedShared, err := config.LoadFor(repoShared)
		testassert.NoErr(t, err)
		agent, model, effort := config.ResolveOrchestrator(loadedShared)
		testassert.Eq(t, agent, "codex")
		testassert.Eq(t, model, "project-A")
		testassert.Eq(t, effort, "high")
	})
}

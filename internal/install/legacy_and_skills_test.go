package install

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/rules"
)

// legacyRuleNames returns the top-level rule files. Earlier releases shipped only these; the
// templates/ and snippets/ directories never existed at the flat legacy location.
func legacyRuleNames() []string {
	var names []string
	for _, name := range rules.Names() {
		if !strings.Contains(name, "/") {
			names = append(names, name)
		}
	}
	return names
}

// writeLegacyRules places the official rule files at the flat ~/.agents root earlier
// releases used, together with the installer state file.
func writeLegacyRules(t *testing.T, home string) string {
	t.Helper()
	legacy := filepath.Join(home, ".agents")
	for _, name := range legacyRuleNames() {
		testkit.WriteFile(t, filepath.Join(legacy, name), mustRuleFile(t, name))
	}
	testkit.WriteFile(t, filepath.Join(legacy, stateFileName), "{\"files\":{}}\n")
	return legacy
}

func TestPerformLegacyRulesMigration(t *testing.T) {
	t.Run("moves official rules", func(t *testing.T) {
		home := setupInstallHome(t)
		legacy := writeLegacyRules(t, home)
		result := mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
		testassert.Len(t, result.LegacyCleanup.LegacyRules.Kept, 0)
		testassert.Len(t, result.LegacyCleanup.LegacyRules.Removed, len(legacyRuleNames())+1)
		for _, name := range append(legacyRuleNames(), stateFileName) {
			assertNotExist(t, filepath.Join(legacy, name), "%s still at the previous location", name)
			testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(legacy, "kander", name))), "%s missing at the current location", name)
		}
	})
	t.Run("removes edited rule", func(t *testing.T) {
		home := setupInstallHome(t)
		legacy := writeLegacyRules(t, home)
		edited := filepath.Join(legacy, "KANDER-CODE-RULES.md")
		testkit.WriteFile(t, edited, "# local policy\n")
		result := mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
		testassert.Len(t, result.LegacyCleanup.LegacyRules.Kept, 0)
		assertNotExist(t, edited, "edited legacy rule kept")
	})
	t.Run("removes symlink only", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation needs privileges on Windows")
		}
		home := setupInstallHome(t)
		legacy := writeLegacyRules(t, home)
		real := filepath.Join(t.TempDir(), "mine.md")
		testkit.WriteFile(t, real, "# mine\n")
		link := filepath.Join(legacy, "KANDER-GIT-RULES.md")
		testassert.NoErr(t, os.Remove(link))
		mustSymlink(t, real, link)
		result := mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
		testassert.Len(t, result.LegacyCleanup.LegacyRules.Kept, 0)
		assertNotExist(t, link, "symlink kept")
		testassert.Eq(t, testkit.ReadFile(t, real), "# mine\n", "link target touched")
	})
	t.Run("is idempotent", func(t *testing.T) {
		home := setupInstallHome(t)
		writeLegacyRules(t, home)
		mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
		result := mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
		testassert.False(t, len(result.LegacyCleanup.LegacyRules.Removed) != 0 || len(result.LegacyCleanup.LegacyRules.Kept) != 0 || result.LegacyCleanup.Changed(), "second install migrated again: %+v", result)
	})
	t.Run("keeps directory at rule name", func(t *testing.T) {
		home := setupInstallHome(t)
		legacy := writeLegacyRules(t, home)
		dir := filepath.Join(legacy, "KANDER-GIT-RULES.md")
		testassert.NoErr(t, os.Remove(dir))
		testassert.NoErr(t, os.Mkdir(dir, 0o755))
		result := mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
		testassert.DeepEq(t, result.LegacyCleanup.LegacyRules.Kept, []string{dir})
		assertDir(t, dir, "directory removed")
	})
}

// Install never rewrites a global rules file to the current entry any more: every Kander load
// command goes, whichever entry it names, and a link to the previous entry goes as a link.
func TestPerformLegacyGlobalReferences(t *testing.T) {
	t.Run("removes reference blocks", func(t *testing.T) {
		home := setupInstallHome(t)
		writeLegacyRules(t, home)
		claude := filepath.Join(home, ".claude", "CLAUDE.md")
		testkit.WriteFile(t, claude, "# Personal\n\n@~/.agents/KANDER-AGENTS.md\n\n@~/.agents/kander/KANDER-AGENTS.md\n")
		agents := filepath.Join(home, ".codex", "AGENTS.md")
		block := "## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry.\n"
		testkit.WriteFile(t, agents, "# Mine\n\n"+block)
		result := mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
		testassert.False(t, result.LegacyCleanup.Err != nil || len(result.LegacyCleanup.Removed) < 2, "cleanup=%+v", result.LegacyCleanup)
		testassert.Eq(t, testkit.ReadFile(t, claude), "# Personal\n", "CLAUDE.md")
		testassert.Eq(t, testkit.ReadFile(t, agents), "# Mine\n", "AGENTS.md")
	})
	t.Run("removes entry symlinks", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation needs privileges on Windows")
		}
		home := setupInstallHome(t)
		legacy := writeLegacyRules(t, home)
		relocated := t.TempDir()
		links := []string{filepath.Join(home, ".codex", "AGENTS.md"), filepath.Join(relocated, "CLAUDE.md")}
		for _, link := range links {
			mustSymlink(t, filepath.Join(legacy, "KANDER-AGENTS.md"), link)
		}
		t.Setenv("CLAUDE_CONFIG_DIR", relocated)
		result := mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
		testassert.False(t, result.LegacyCleanup.Err != nil || len(result.LegacyCleanup.Removed) < 2, "cleanup=%+v", result.LegacyCleanup)
		for _, link := range links {
			assertNotExist(t, link, "%s kept", link)
		}
	})
}

func TestLegacyMigrationWaitsForResolvableTargets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	home := setupInstallHome(t)
	legacy := writeLegacyRules(t, home)
	entry := filepath.Join(legacy, "KANDER-AGENTS.md")
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	mustSymlink(t, entry, claude)
	paths := globalExtensionPaths(t, home)
	paths.ConfigPath = filepath.Join(t.TempDir(), "config.json")
	writeScopeConfig(t, paths.ConfigPath, "codex", "relative")
	testassert.Len(t, migrateLegacyRules(paths).Removed, 0, "migrated with an unresolvable target")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(claude)), "rules link dangling")
	writeScopeConfig(t, paths.ConfigPath, "codex", t.TempDir())
	result := CleanLegacy(paths)
	testassert.False(t, result.Err != nil || len(result.Removed) == 0, "cleanup=%+v", result)
	assertNotExist(t, claude, "link kept")
	assertNotExist(t, entry, "flat legacy entry kept after cleanup")
}

// legacyProjectFixture builds the main worktree a project install of an earlier release left:
// the binary, the rules with their state file, the project-level skill and extension, the
// exclude line, a terminal definition, and the project configuration.
func legacyProjectFixture(t *testing.T, binary string) string {
	t.Helper()
	setupInstallHome(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	root := initGitRepo(t, filepath.Join(t.TempDir(), "app"))
	install := filepath.Join(root, ".kander")
	testkit.WriteExecutable(t, filepath.Join(install, "bin"), binaryName(), binary)
	for _, name := range rules.Names() {
		testkit.WriteFile(t, filepath.Join(install, "rules", filepath.FromSlash(name)), mustRuleFile(t, name))
	}
	testkit.WriteFile(t, filepath.Join(install, "rules", stateFileName), "{}\n")
	testkit.WriteFile(t, filepath.Join(install, "rules", "notes.md"), "mine\n")
	testkit.WriteFile(t, filepath.Join(install, "share", "terminals", "zellij.json"), "{}\n")
	cfg := config.DefaultConfig()
	cfg.KanbanAgent = "codex"
	cfg.TUI.Theme = "dark"
	testkit.WriteJSON(t, filepath.Join(install, "config.json"), cfg)
	testkit.WriteFile(t, filepath.Join(root, ".git", "info", "exclude"), "# local\n/.kander/\n*.log\n")
	extension := []byte("// kander-rules project legacy fixture\n")
	withReleasedExtensionHash(t, extension)
	testkit.WriteFile(t, filepath.Join(root, ".pi", "extensions", "kander-rules.ts"), string(extension))
	skill := filepath.Join(root, ".agents", "skills", leaderName)
	seedLegacyLeaderSkill(t, skill, config.InstallPaths{RulesDir: filepath.Join(install, "rules")})
	return root
}

func kanderScript() string {
	return "#!/bin/sh\necho 'kander 1.9.0'\n"
}

func TestLegacyProjectInstallCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake binary is a shell script")
	}
	root := legacyProjectFixture(t, kanderScript())
	overlay := filepath.Join(root, config.OverlayFilename)
	testkit.WriteFile(t, overlay, `{"tui":{"theme":"light"}}`)
	plan := InspectLegacyProjectInstall(root)
	testassert.False(t, !plan.Found() || plan.Config == nil, "plan=%+v", plan)
	testassert.False(t, !slices.Contains(plan.Config.Migrate, "kanban_agent") || !slices.Equal(plan.Config.Conflicts, []string{"tui"}) || len(plan.Config.Retained) != 0, "config plan=%+v", plan.Config)
	result, err := RepairLegacyProjectInstall(plan)
	testassert.NoErr(t, err)
	install := filepath.Join(root, ".kander")
	for _, gone := range []string{
		filepath.Join(install, "bin"),
		filepath.Join(install, "rules", "KANDER-AGENTS.md"),
		filepath.Join(install, "rules", stateFileName),
		filepath.Join(install, "rules", "snippets"),
		filepath.Join(root, ".pi"),
		filepath.Join(root, ".agents"),
	} {
		assertNotExist(t, gone, "%s kept", gone)
	}
	for path, want := range map[string]string{
		filepath.Join(install, "rules", "notes.md"):                 "mine\n",
		filepath.Join(install, "share", "terminals", "zellij.json"): "{}\n",
		filepath.Join(root, ".git", "info", "exclude"):              "# local\n*.log\n",
	} {
		testassert.CheckEq(t, testkit.ReadFile(t, path), want, "%s", path)
	}
	migrated, err := config.ReadOverlayFile(overlay)
	testassert.NoErr(t, err)
	testassert.False(t, migrated["kanban_agent"] != "codex" || migrated["tui"].(map[string]any)["theme"] != "light", "overlay=%v", migrated)
	for _, key := range []string{"schema_version", "welcome_complete", "install_rules"} {
		testassert.NoKey(t, migrated, key, "overlay took %s", key)
	}
	// The conflict keeps the file for the user to decide.
	testassert.False(t, result.ConfigRemoved, "config with a conflict removed")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(install, "config.json"))))
}

func TestLegacyProjectConfigRemovedWhenFullyMigrated(t *testing.T) {
	root := legacyProjectFixture(t, "not a program\n")
	result, err := RepairLegacyProjectInstall(InspectLegacyProjectInstall(root))
	testassert.NoErr(t, err)
	testassert.False(t, !result.ConfigRemoved || len(result.Migrated) == 0, "result=%+v", result)
	// A binary that does not report itself as kander stays.
	binary := filepath.Join(root, ".kander", "bin", binaryName())
	testassert.NoErr(t, testassert.ErrOf(os.Stat(binary)), "unconfirmed binary removed")
	testassert.False(t, len(result.Kept) != 1 || result.Kept[0].Path != binary, "kept=%+v", result.Kept)
}

func TestLegacyProjectConfigRetainsScopeOnlySettings(t *testing.T) {
	root := legacyProjectFixture(t, "x")
	path := filepath.Join(root, ".kander", "config.json")
	raw := testkit.ReadJSON[map[string]any](t, path)
	raw["install_rules"] = false
	raw["agents"] = map[string]any{"codex": map[string]any{"config_dir": "/elsewhere", "path": "codex-wrapper"}}
	testkit.WriteJSON(t, path, raw)
	plan := InspectLegacyProjectInstall(root)
	testassert.DeepEq(t, plan.Config.Retained, []string{"agents.codex.config_dir"})
	testassert.NoErr(t, testassert.ErrOf(RepairLegacyProjectInstall(plan)))
	testassert.NoErr(t, testassert.ErrOf(os.Stat(path)), "config with retained settings removed")
	overlay, err := config.ReadOverlayFile(filepath.Join(root, config.OverlayFilename))
	testassert.NoErr(t, err)
	agents := overlay["agents"].(map[string]any)["codex"].(map[string]any)
	testassert.False(t, agents["path"] != "codex-wrapper" || agents["config_dir"] != nil, "agents=%v", agents)
}

// The retired rules key is neither migrated nor a conflict, also when the
// project overlay still holds one.
func TestLegacyProjectConfigSkipsTheRetiredRulesKey(t *testing.T) {
	root := legacyProjectFixture(t, "not a program\n")
	path := filepath.Join(root, ".kander", "config.json")
	raw := testkit.ReadJSON[map[string]any](t, path)
	raw["rules"] = map[string]any{"git": false, "task_groups": false}
	testkit.WriteJSON(t, path, raw)
	overlay := filepath.Join(root, config.OverlayFilename)
	testkit.WriteFile(t, overlay, `{"rules":{"review":false}}`)
	plan := InspectLegacyProjectInstall(root)
	testassert.False(t, slices.Contains(plan.Config.Migrate, "rules") || slices.Contains(plan.Config.Conflicts, "rules"), "migrate=%v conflicts=%v", plan.Config.Migrate, plan.Config.Conflicts)
	result, err := RepairLegacyProjectInstall(plan)
	testassert.NoErr(t, err)
	testassert.True(t, result.ConfigRemoved, "a config whose only extra key is rules was kept: %+v", result)
	migrated, err := config.ReadOverlayFile(overlay)
	testassert.NoErr(t, err)
	testassert.NoKey(t, migrated, "rules", "overlay keeps rules: %v", migrated)
}

func TestLegacyProjectKeepsModifiedSkillAndExtension(t *testing.T) {
	root := legacyProjectFixture(t, "x")
	extension := filepath.Join(root, ".pi", "extensions", "kander-rules.ts")
	testkit.WriteFile(t, extension, "// mine\n")
	skill := filepath.Join(root, ".agents", "skills", leaderName, "SKILL.md")
	testkit.WriteFile(t, skill, "my leader\n")
	plan := InspectLegacyProjectInstall(root)
	testassert.NoErr(t, testassert.ErrOf(RepairLegacyProjectInstall(plan)))
	testassert.Eq(t, testkit.ReadFile(t, extension), "// mine\n", "extension")
	testassert.Eq(t, testkit.ReadFile(t, skill), "my leader\n", "skill")
	var reasons []string
	for _, item := range plan.Items {
		if item.Action == UninstallKeep {
			reasons = append(reasons, item.Path)
		}
	}
	testassert.False(t, !slices.Contains(reasons, extension) || !slices.ContainsFunc(reasons, func(path string) bool { return strings.HasPrefix(path, filepath.Dir(skill)) }), "kept=%v", reasons)
}

func TestLegacyProjectNeverFollowsTheKanderLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	setupInstallHome(t)
	root := initGitRepo(t, filepath.Join(t.TempDir(), "app"))
	outside := t.TempDir()
	testkit.WriteFile(t, filepath.Join(outside, "rules", stateFileName), "{}\n")
	mustSymlink(t, outside, filepath.Join(root, ".kander"))
	plan := InspectLegacyProjectInstall(root)
	testassert.NoErr(t, testassert.ErrOf(RepairLegacyProjectInstall(plan)))
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(outside, "rules", stateFileName))), "removed through the link")
	testassert.False(t, len(plan.Items) != 1 || plan.Items[0].Action != UninstallKeep, "items=%+v", plan.Items)
}

func TestLegacyProjectNothingToDo(t *testing.T) {
	setupInstallHome(t)
	root := initGitRepo(t, filepath.Join(t.TempDir(), "app"))
	testassert.False(t, InspectLegacyProjectInstall(root).Found(), "unexpected legacy plan")
}

func TestClassifyMDCFrontmatter(t *testing.T) {
	for _, tt := range []struct {
		text string
		want mdcFrontmatter
	}{
		{"", mdcNoFrontmatter},
		{"# rules\n", mdcNoFrontmatter},
		{"---\nalwaysApply: true\n---\nbody\n", mdcAlwaysApply},
		{"---\r\ndescription: x\r\nalwaysApply: true\r\n---\r\n", mdcAlwaysApply},
		{"---\nalwaysApply: false\n---\n", mdcOtherFrontmatter},
		{"---\nglobs: '*.go'\n---\n", mdcOtherFrontmatter},
		{"---\nalwaysApply: true\nnever closed\n", mdcOtherFrontmatter},
	} {
		testassert.CheckEq(t, classifyMDCFrontmatter(tt.text), tt.want, "classify(%q)", tt.text)
	}
}

func cursorRuleSetup(t *testing.T) (string, string) {
	t.Helper()
	home := setupInstallHome(t)
	testassert.NoErr(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	return home, filepath.Join(home, ".cursor", "rules", "kander.mdc")
}

// The cleanup deletes a kander.mdc that holds only what Kander wrote, and keeps one the user
// changed, without its Kander load command.
func TestCursorRuleCleanup(t *testing.T) {
	block := "## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry.\n"
	for _, tt := range []struct {
		name, text, want string
		removed          bool
	}{
		{"unmodified", alwaysApplyFrontmatter + block, "", true},
		{"modified", alwaysApplyFrontmatter + "# my notes\n\n" + block, alwaysApplyFrontmatter + "# my notes\n", false},
		{"user frontmatter", "---\nalwaysApply: false\n---\n\n" + block, "---\nalwaysApply: false\n---\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home, target := cursorRuleSetup(t)
			paths := globalIntegrationPaths(t, home)
			testkit.WriteFile(t, target, tt.text)
			result := CleanLegacy(paths)
			testassert.False(t, result.Err != nil || len(result.Removed) != 1, "cleanup=%+v", result)
			if tt.removed {
				assertNotExist(t, target, "unmodified rule kept")
				testassert.Len(t, result.Kept, 0)
				return
			}
			testassert.Eq(t, testkit.ReadFile(t, target), tt.want)
			testassert.False(t, len(result.Kept) != 1 || result.Kept[0].Reason != config.Text("install.global_rules_file_modified_kept"), "kept=%+v", result.Kept)
		})
	}
}

func TestCursorRuleSymlinkIsNeverFollowed(t *testing.T) {
	home, target := cursorRuleSetup(t)
	paths := globalIntegrationPaths(t, home)
	linked := filepath.Join(t.TempDir(), "rules.md")
	entry := RulesEntry(paths)
	testkit.WriteFile(t, linked, entry+"\n")
	symlinkOrSkip(t, linked, target)
	result := CleanLegacy(paths)
	testassert.False(t, result.Err != nil || len(result.Removed) != 0 || len(result.Kept) != 1 || !strings.Contains(result.Kept[0].Reason, target), "cleanup=%+v", result)
	testassert.Eq(t, testkit.ReadFile(t, linked), entry+"\n", "link target changed")
}

// seedLegacyLeaderSkill writes a receipt-verified kander-leader skill directory matching what
// earlier releases installed, so cleanup and uninstall tests can exercise removal and safety checks.
func seedLegacyLeaderSkill(t *testing.T, dir string, paths config.InstallPaths) {
	t.Helper()
	files := map[string]string{
		"SKILL.md":                  "# kander-leader\n",
		"references/handover.md":    "# handover\n",
		"references/deployment.md":  "# deployment\n",
		"references/server-mode.md": "# server-mode\n",
	}
	digests := make(map[string]string, len(files))
	for name, content := range files {
		testkit.WriteFile(t, filepath.Join(dir, filepath.FromSlash(name)), content)
		digests[name] = fileHash([]byte(content))
	}
	dest := dir
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dest = resolved
	}
	testkit.WriteJSON(t, filepath.Join(dir, leaderReceipt), skillReceipt{Target: dest, Scope: paths.RulesDir, Files: digests})
}

func TestPerformExtractsLeaderDocsAndCleansLegacySkills(t *testing.T) {
	home := setupInstallHome(t)
	paths := mustGlobalPaths(t)
	shared := filepath.Join(home, ".agents", "skills", leaderName)
	claude := filepath.Join(home, ".claude", "skills", leaderName)
	seedLegacyLeaderSkill(t, shared, paths)
	seedLegacyLeaderSkill(t, claude, paths)

	result := mustPerform(t, Request{Source: stubBinary(t)})
	testassert.NoErr(t, result.LegacyCleanup.Err, "legacy cleanup")
	// Leader docs live inside ~/.agents/kander/leader/.
	for _, rel := range []string{
		"leader/leader.md",
		"leader/references/handover.md",
		"leader/references/deployment.md",
		"leader/references/server-mode.md",
	} {
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(result.Paths.RulesDir, filepath.FromSlash(rel)))), "missing extracted leader doc %s", rel)
	}
	// Managed legacy kander-leader directories and files were deleted, while parent skills/ dirs stay.
	for _, gone := range []string{shared, claude} {
		assertNotExist(t, gone, "legacy skill dir kept: %s", gone)
		assertDir(t, filepath.Dir(gone), "parent skills/ dir must stay: %s", filepath.Dir(gone))
	}
}

func TestCleanLegacyLeaderSkills(t *testing.T) {
	t.Run("keeps modified and unmanaged", func(t *testing.T) {
		home := setupInstallHome(t)
		paths := mustGlobalPaths(t)
		shared := filepath.Join(home, ".agents", "skills", leaderName)
		claude := filepath.Join(home, ".claude", "skills", leaderName)
		seedLegacyLeaderSkill(t, shared, paths)
		testkit.WriteFile(t, filepath.Join(shared, "SKILL.md"), "my custom leader\n")
		testkit.WriteFile(t, filepath.Join(claude, "SKILL.md"), "user owned without receipt\n")

		res := CleanLegacy(paths)
		testassert.False(t, res.Err != nil || len(res.Removed) != 0, "cleanup=%+v", res)
		testassert.Eq(t, testkit.ReadFile(t, filepath.Join(shared, "SKILL.md")), "my custom leader\n", "modified skill altered")
		testassert.NotEq(t, testkit.ReadFile(t, filepath.Join(shared, "references", "handover.md")), "", "modified skill references removed")
		testassert.True(t, slices.ContainsFunc(res.Kept, func(k UninstallItem) bool {
			return k.Path == shared && k.Reason == config.Text("install.leader_skill_modified")
		}), "modified skill not reported as kept: %+v", res.Kept)
		testassert.Eq(t, testkit.ReadFile(t, filepath.Join(claude, "SKILL.md")), "user owned without receipt\n", "unmanaged skill altered")
	})
	t.Run("preserves manual directory and claude link", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("directory symlinks require privileges")
		}
		home := setupInstallHome(t)
		paths := mustGlobalPaths(t)
		entry := filepath.Join(home, ".agents", "skills", leaderName, "SKILL.md")
		testkit.WriteFile(t, entry, "my own")
		link := filepath.Join(home, ".claude", "skills", leaderName)
		mustSymlink(t, filepath.Join("..", "..", ".agents", "skills", leaderName), link)
		testassert.NoErr(t, CleanLegacy(paths).Err)
		testassert.NoErr(t, ApplyUninstall(t.Context(), PlanUninstall(t.Context(), paths), io.Discard))
		testassert.NoErr(t, testassert.ErrOf(os.Readlink(link)), "unmanaged link changed")
		testassert.Eq(t, testkit.ReadFile(t, entry), "my own", "unmanaged skill changed")
	})
	t.Run("keeps extra files", func(t *testing.T) {
		home := setupInstallHome(t)
		paths := mustGlobalPaths(t)
		dir := filepath.Join(home, ".agents", "skills", leaderName)
		seedLegacyLeaderSkill(t, dir, paths)
		extra := filepath.Join(dir, "references", "personal.md")
		testkit.WriteFile(t, extra, "personal notes")
		testassert.NoErr(t, CleanLegacy(paths).Err)
		testassert.Eq(t, testkit.ReadFile(t, extra), "personal notes", "cleanup changed extra file")
		for _, name := range append([]string{leaderReceipt}, leaderFiles...) {
			assertNotExist(t, filepath.Join(dir, filepath.FromSlash(name)), "managed file %s remains", name)
		}
	})
	t.Run("shared agent config root", func(t *testing.T) {
		home := setupInstallHome(t)
		paths := mustGlobalPaths(t)
		root := filepath.Join(home, ".agents")
		t.Setenv("CLAUDE_CONFIG_DIR", root)
		dir := filepath.Join(root, "skills", leaderName)
		seedLegacyLeaderSkill(t, dir, paths)
		testassert.NoErr(t, CleanLegacy(paths).Err)
		assertNotExist(t, dir, "shared skill remains")
		assertDir(t, filepath.Join(root, "skills"), "parent skills/ dir removed")
	})
	t.Run("preserves copied receipt", func(t *testing.T) {
		home := setupInstallHome(t)
		paths := mustGlobalPaths(t)
		src := filepath.Join(home, ".agents", "skills", leaderName)
		dst := filepath.Join(home, ".claude", "skills", leaderName)
		seedLegacyLeaderSkill(t, src, paths)
		testassert.NoErr(t, os.CopyFS(dst, os.DirFS(src)))
		testassert.NoErr(t, CleanLegacy(paths).Err)
		assertNotExist(t, src, "original managed skill remains")
		testassert.NotEq(t, testkit.ReadFile(t, filepath.Join(dst, "SKILL.md")), "", "user's copied skill removed")
		testassert.NotEq(t, testkit.ReadFile(t, filepath.Join(dst, leaderReceipt)), "", "user's copied receipt removed")
	})
	t.Run("skips linked parent", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("directory symlinks require privileges")
		}
		home := setupInstallHome(t)
		paths := mustGlobalPaths(t)
		dotfiles := t.TempDir()
		seedLegacyLeaderSkill(t, filepath.Join(dotfiles, leaderName), paths)
		mustSymlink(t, dotfiles, filepath.Join(home, ".claude", "skills"))
		testassert.NoErr(t, CleanLegacy(paths).Err)
		testassert.Eq(t, testkit.ReadFile(t, filepath.Join(dotfiles, leaderName, "SKILL.md")), "# kander-leader\n", "deleted through linked parent")
	})
}

func TestLeaderUninstallRechecksPreview(t *testing.T) {
	home := setupInstallHome(t)
	paths := mustGlobalPaths(t)
	dir := filepath.Join(home, ".agents", "skills", leaderName)
	seedLegacyLeaderSkill(t, dir, paths)
	plan := PlanUninstall(t.Context(), paths)
	testkit.WriteFile(t, filepath.Join(dir, "SKILL.md"), "changed at confirmation")
	testassert.Err(t, ApplyUninstall(t.Context(), plan, io.Discard), "expected stale preview error")
	testassert.NotEq(t, testkit.ReadFile(t, filepath.Join(dir, "references", "deployment.md")), "", "removed reference before checking for edits")
}

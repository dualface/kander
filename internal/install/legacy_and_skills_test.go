package install

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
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
	testassert.NoErr(t, os.MkdirAll(legacy, 0o755))
	for _, name := range legacyRuleNames() {
		data, err := rules.File(name)
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.WriteFile(filepath.Join(legacy, name), data, 0o644))
	}
	testassert.NoErr(t, os.WriteFile(filepath.Join(legacy, stateFileName), []byte("{\"files\":{}}\n"), 0o644))
	return legacy
}

func TestPerformMovesOfficialLegacyRules(t *testing.T) {
	home := setupInstallHome(t)
	legacy := writeLegacyRules(t, home)
	result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.NoErr(t, err)
	testassert.Eq(t, len(result.LegacyCleanup.LegacyRules.Kept), 0, "kept=%v", result.LegacyCleanup.LegacyRules.Kept)
	testassert.Eq(t, len(result.LegacyCleanup.LegacyRules.Removed), len(legacyRuleNames())+1, "removed=%v", result.LegacyCleanup.LegacyRules.Removed)
	for _, name := range append(legacyRuleNames(), stateFileName) {
		if _, err := os.Lstat(filepath.Join(legacy, name)); !os.IsNotExist(err) {
			t.Fatalf("%s still at the previous location: %v", name, err)
		}
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(legacy, "kander", name))), "%s missing at the current location", name)
	}
}

func TestPerformRemovesEditedLegacyRule(t *testing.T) {
	home := setupInstallHome(t)
	legacy := writeLegacyRules(t, home)
	edited := filepath.Join(legacy, "KANDER-CODE-RULES.md")
	testassert.NoErr(t, os.WriteFile(edited, []byte("# local policy\n"), 0o644))
	result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.NoErr(t, err)
	testassert.Eq(t, len(result.LegacyCleanup.LegacyRules.Kept), 0, "kept=%v", result.LegacyCleanup.LegacyRules.Kept)
	if _, err := os.Lstat(edited); !os.IsNotExist(err) {
		t.Fatalf("edited legacy rule kept: %v", err)
	}
}

func TestPerformRemovesLegacyRuleSymlinkOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	home := setupInstallHome(t)
	legacy := writeLegacyRules(t, home)
	real := filepath.Join(t.TempDir(), "mine.md")
	testassert.NoErr(t, os.WriteFile(real, []byte("# mine\n"), 0o644))
	link := filepath.Join(legacy, "KANDER-GIT-RULES.md")
	testassert.NoErr(t, os.Remove(link))
	testassert.NoErr(t, os.Symlink(real, link))
	result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.NoErr(t, err)
	testassert.Eq(t, len(result.LegacyCleanup.LegacyRules.Kept), 0, "kept=%v", result.LegacyCleanup.LegacyRules.Kept)
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("symlink kept: %v", err)
	}
	if got, err := os.ReadFile(real); err != nil || string(got) != "# mine\n" {
		t.Fatalf("link target touched: %q %v", got, err)
	}
}

// Install never rewrites a global rules file to the current entry any more: every Kander load
// command goes, whichever entry it names, and a link to the previous entry goes as a link.
func TestPerformRemovesLegacyGlobalReferences(t *testing.T) {
	home := setupInstallHome(t)
	writeLegacyRules(t, home)
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	writeIntegrateFile(t, claude, "# Personal\n\n@~/.agents/KANDER-AGENTS.md\n\n@~/.agents/kander/KANDER-AGENTS.md\n")
	agents := filepath.Join(home, ".codex", "AGENTS.md")
	block := "## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry.\n"
	writeIntegrateFile(t, agents, "# Mine\n\n"+block)
	result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.NoErr(t, err)
	testassert.False(t, result.LegacyCleanup.Err != nil || len(result.LegacyCleanup.Removed) < 2, "cleanup=%+v", result.LegacyCleanup)
	if got, _ := os.ReadFile(claude); string(got) != "# Personal\n" {
		t.Fatalf("CLAUDE.md=%q", got)
	}
	if got, _ := os.ReadFile(agents); string(got) != "# Mine\n" {
		t.Fatalf("AGENTS.md=%q", got)
	}
}

func TestPerformRemovesLegacyEntrySymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	home := setupInstallHome(t)
	legacy := writeLegacyRules(t, home)
	relocated := t.TempDir()
	for _, link := range []string{filepath.Join(home, ".codex", "AGENTS.md"), filepath.Join(relocated, "CLAUDE.md")} {
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(link), 0o755))
		testassert.NoErr(t, os.Symlink(filepath.Join(legacy, "KANDER-AGENTS.md"), link))
	}
	t.Setenv("CLAUDE_CONFIG_DIR", relocated)
	result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.NoErr(t, err)
	testassert.False(t, result.LegacyCleanup.Err != nil || len(result.LegacyCleanup.Removed) < 2, "cleanup=%+v", result.LegacyCleanup)
	for _, link := range []string{filepath.Join(home, ".codex", "AGENTS.md"), filepath.Join(relocated, "CLAUDE.md")} {
		if _, err := os.Lstat(link); !os.IsNotExist(err) {
			t.Fatalf("%s kept: %v", link, err)
		}
	}
}

func TestPerformLegacyMigrationIsIdempotent(t *testing.T) {
	home := setupInstallHome(t)
	writeLegacyRules(t, home)
	testassert.NoErr(t, testassert.ErrOf(performForTest(Request{CopyBinary: true, Source: stubBinary(t)})))
	result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.NoErr(t, err)
	testassert.False(t, len(result.LegacyCleanup.LegacyRules.Removed) != 0 || len(result.LegacyCleanup.LegacyRules.Kept) != 0 || result.LegacyCleanup.Changed(), "second install migrated again: %+v", result)
}

func TestPerformKeepsDirectoryAtLegacyRuleName(t *testing.T) {
	home := setupInstallHome(t)
	legacy := writeLegacyRules(t, home)
	dir := filepath.Join(legacy, "KANDER-GIT-RULES.md")
	testassert.NoErr(t, os.Remove(dir))
	testassert.NoErr(t, os.Mkdir(dir, 0o755))
	result, err := performForTest(Request{CopyBinary: true, Source: stubBinary(t)})
	testassert.NoErr(t, err)
	testassert.False(t, len(result.LegacyCleanup.LegacyRules.Kept) != 1 || result.LegacyCleanup.LegacyRules.Kept[0] != dir, "kept=%+v", result.LegacyCleanup.LegacyRules.Kept)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("directory removed: %v", err)
	}
}

func TestLegacyMigrationWaitsForResolvableTargets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	home := setupInstallHome(t)
	legacy := writeLegacyRules(t, home)
	entry := filepath.Join(legacy, "KANDER-AGENTS.md")
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(claude), 0o755))
	testassert.NoErr(t, os.Symlink(entry, claude))
	paths := globalExtensionPaths(t, home)
	paths.ConfigPath = filepath.Join(t.TempDir(), "config.json")
	writeScopeConfig(t, paths.ConfigPath, "codex", "relative")
	if out := migrateLegacyRules(paths); len(out.Removed) != 0 {
		t.Fatalf("migrated with an unresolvable target: %+v", out)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(claude)), "rules link dangling")
	writeScopeConfig(t, paths.ConfigPath, "codex", t.TempDir())
	if result := CleanLegacy(paths); result.Err != nil || len(result.Removed) == 0 {
		t.Fatalf("cleanup=%+v", result)
	}
	if _, err := os.Lstat(claude); !os.IsNotExist(err) {
		t.Fatalf("link kept: %v", err)
	}
	if _, err := os.Lstat(entry); !os.IsNotExist(err) {
		t.Fatalf("flat legacy entry kept after cleanup: %v", err)
	}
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
	writeIntegrateFile(t, filepath.Join(install, "bin", binaryName()), binary)
	testassert.NoErr(t, os.Chmod(filepath.Join(install, "bin", binaryName()), 0o755))
	for _, name := range rules.Names() {
		data, err := rules.File(name)
		testassert.NoErr(t, err)
		writeIntegrateFile(t, filepath.Join(install, "rules", filepath.FromSlash(name)), string(data))
	}
	writeIntegrateFile(t, filepath.Join(install, "rules", stateFileName), "{}\n")
	writeIntegrateFile(t, filepath.Join(install, "rules", "notes.md"), "mine\n")
	writeIntegrateFile(t, filepath.Join(install, "share", "terminals", "zellij.json"), "{}\n")
	cfg := config.DefaultConfig()
	cfg.KanbanAgent = "codex"
	cfg.TUI.Theme = "dark"
	data, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	writeIntegrateFile(t, filepath.Join(install, "config.json"), string(data))
	exclude := filepath.Join(root, ".git", "info", "exclude")
	writeIntegrateFile(t, exclude, "# local\n/.kander/\n*.log\n")
	extension := []byte("// kander-rules project legacy fixture\n")
	withReleasedExtensionHash(t, extension)
	writeIntegrateFile(t, filepath.Join(root, ".pi", "extensions", "kander-rules.ts"), string(extension))
	skill := filepath.Join(root, ".agents", "skills", leaderName)
	legacyScope := config.InstallPaths{RulesDir: filepath.Join(install, "rules")}
	seedLegacyLeaderSkill(t, skill, legacyScope)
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
	writeIntegrateFile(t, overlay, `{"tui":{"theme":"light"}}`)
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
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Errorf("%s kept: %v", gone, err)
		}
	}
	for path, want := range map[string]string{
		filepath.Join(install, "rules", "notes.md"):                 "mine\n",
		filepath.Join(install, "share", "terminals", "zellij.json"): "{}\n",
		filepath.Join(root, ".git", "info", "exclude"):              "# local\n*.log\n",
	} {
		testassert.CheckEq(t, readBytes(t, path), want, "%s", path)
	}
	migrated, err := config.ReadOverlayFile(overlay)
	testassert.NoErr(t, err)
	testassert.False(t, migrated["kanban_agent"] != "codex" || migrated["tui"].(map[string]any)["theme"] != "light", "overlay=%v", migrated)
	for _, key := range []string{"schema_version", "welcome_complete", "install_rules"} {
		testassert.NoKey(t, migrated, key, "overlay took %s", key)
	}
	testassert.
		// The conflict keeps the file for the user to decide.
		False(t, result.ConfigRemoved, "config with a conflict removed")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(install, "config.json"))))
}

func TestLegacyProjectConfigRemovedWhenFullyMigrated(t *testing.T) {
	root := legacyProjectFixture(t, "not a program\n")
	plan := InspectLegacyProjectInstall(root)
	result, err := RepairLegacyProjectInstall(plan)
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
	var raw map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(readBytes(t, path)), &raw))
	raw["install_rules"] = false
	raw["agents"] = map[string]any{"codex": map[string]any{"config_dir": "/elsewhere", "path": "codex-wrapper"}}
	data, _ := json.Marshal(raw)
	writeIntegrateFile(t, path, string(data))
	plan := InspectLegacyProjectInstall(root)
	testassert.True(t, slices.Equal(plan.Config.Retained, []string{"agents.codex.config_dir"}), "retained=%v", plan.Config.Retained)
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
	var raw map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(readBytes(t, path)), &raw))
	raw["rules"] = map[string]any{"git": false, "task_groups": false}
	data, _ := json.Marshal(raw)
	writeIntegrateFile(t, path, string(data))
	overlay := filepath.Join(root, config.OverlayFilename)
	writeIntegrateFile(t, overlay, `{"rules":{"review":false}}`)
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
	writeIntegrateFile(t, extension, "// mine\n")
	skill := filepath.Join(root, ".agents", "skills", leaderName, "SKILL.md")
	writeIntegrateFile(t, skill, "my leader\n")
	plan := InspectLegacyProjectInstall(root)
	testassert.NoErr(t, testassert.ErrOf(RepairLegacyProjectInstall(plan)))
	testassert.Eq(t, readBytes(t, extension), "// mine\n", "extension")
	testassert.Eq(t, readBytes(t, skill), "my leader\n", "skill")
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
	writeIntegrateFile(t, filepath.Join(outside, "rules", stateFileName), "{}\n")
	testassert.NoErr(t, os.Symlink(outside, filepath.Join(root, ".kander")))
	plan := InspectLegacyProjectInstall(root)
	testassert.NoErr(t, testassert.ErrOf(RepairLegacyProjectInstall(plan)))
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(outside, "rules", stateFileName))), "removed through the link")
	testassert.False(t, len(plan.Items) != 1 || plan.Items[0].Action != UninstallKeep, "items=%+v", plan.Items)
}

func TestLegacyProjectNothingToDo(t *testing.T) {
	setupInstallHome(t)
	root := initGitRepo(t, filepath.Join(t.TempDir(), "app"))
	if plan := InspectLegacyProjectInstall(root); plan.Found() {
		t.Fatalf("plan=%+v", plan)
	}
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
			writeIntegrateFile(t, target, tt.text)
			result := CleanLegacy(paths)
			testassert.False(t, result.Err != nil || len(result.Removed) != 1, "cleanup=%+v", result)
			if tt.removed {
				if _, err := os.Lstat(target); !os.IsNotExist(err) || len(result.Kept) != 0 {
					t.Fatalf("unmodified rule kept: %v %+v", err, result.Kept)
				}
				return
			}
			if got, _ := os.ReadFile(target); string(got) != tt.want {
				t.Fatalf("rule=%q want %q", got, tt.want)
			}
			testassert.False(t, len(result.Kept) != 1 || result.Kept[0].Reason != config.Text("install.global_rules_file_modified_kept"), "kept=%+v", result.Kept)
		})
	}
}

func TestCursorRuleSymlinkIsNeverFollowed(t *testing.T) {
	home, target := cursorRuleSetup(t)
	paths := globalIntegrationPaths(t, home)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(target), 0o755))
	linked := filepath.Join(t.TempDir(), "rules.md")
	entry := RulesEntry(paths)
	writeIntegrateFile(t, linked, entry+"\n")
	if err := os.Symlink(linked, target); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	result := CleanLegacy(paths)
	testassert.False(t, result.Err != nil || len(result.Removed) != 0 || len(result.Kept) != 1 || !strings.Contains(result.Kept[0].Reason, target), "cleanup=%+v", result)
	if data, _ := os.ReadFile(linked); string(data) != entry+"\n" {
		t.Fatalf("link target changed: %q", data)
	}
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
		writeIntegrateFile(t, filepath.Join(dir, filepath.FromSlash(name)), content)
		digests[name] = fileHash([]byte(content))
	}
	dest := dir
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dest = resolved
	}
	receipt := skillReceipt{
		Target: dest,
		Scope:  paths.RulesDir,
		Files:  digests,
	}
	data, err := json.Marshal(receipt)
	testassert.NoErr(t, err)
	writeIntegrateFile(t, filepath.Join(dir, leaderReceipt), string(data))
}

func TestPerformExtractsLeaderDocsAndCleansLegacySkills(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	shared := filepath.Join(home, ".agents", "skills", leaderName)
	claude := filepath.Join(home, ".claude", "skills", leaderName)
	seedLegacyLeaderSkill(t, shared, paths)
	seedLegacyLeaderSkill(t, claude, paths)

	result, err := performForTest(Request{Source: stubBinary(t)})
	testassert.NoErr(t, err)
	testassert.NoErr(t, result.LegacyCleanup.Err, "legacy cleanup err: %v", result.LegacyCleanup.Err)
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
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("legacy skill dir kept: %s (%v)", gone, err)
		}
		if info, err := os.Stat(filepath.Dir(gone)); err != nil || !info.IsDir() {
			t.Fatalf("parent skills/ dir must stay: %s (%v)", filepath.Dir(gone), err)
		}
	}
}

func TestCleanLegacyKeepsModifiedAndUnmanagedLeaderSkills(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	shared := filepath.Join(home, ".agents", "skills", leaderName)
	claude := filepath.Join(home, ".claude", "skills", leaderName)
	seedLegacyLeaderSkill(t, shared, paths)
	writeIntegrateFile(t, filepath.Join(shared, "SKILL.md"), "my custom leader\n")
	writeIntegrateFile(t, filepath.Join(claude, "SKILL.md"), "user owned without receipt\n")

	res := CleanLegacy(paths)
	testassert.False(t, res.Err != nil || len(res.Removed) != 0, "cleanup=%+v", res)
	testassert.Eq(t, readBytes(t, filepath.Join(shared, "SKILL.md")), "my custom leader\n", "modified skill altered")
	testassert.NotEq(t, readBytes(t, filepath.Join(shared, "references", "handover.md")), "", "modified skill references removed")
	testassert.True(t, slices.ContainsFunc(res.Kept, func(k UninstallItem) bool {
		return k.Path == shared && k.Reason == config.Text("install.leader_skill_modified")
	}), "modified skill not reported as kept: %+v", res.Kept)
	testassert.Eq(t, readBytes(t, filepath.Join(claude, "SKILL.md")), "user owned without receipt\n", "unmanaged skill altered")
}

func TestLeaderSkillPreservesManualDirectoryAndClaudeLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory symlinks require privileges")
	}
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	shared := filepath.Join(home, ".agents", "skills", leaderName)
	entry := filepath.Join(shared, "SKILL.md")
	writeIntegrateFile(t, entry, "my own")
	link := filepath.Join(home, ".claude", "skills", leaderName)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(link), 0o755))
	testassert.NoErr(t, os.Symlink(filepath.Join("..", "..", ".agents", "skills", leaderName), link))
	if res := CleanLegacy(paths); res.Err != nil {
		t.Fatalf("cleanup=%+v", res)
	}
	testassert.NoErr(t, ApplyUninstall(context.Background(), PlanUninstall(context.Background(), paths), io.Discard))
	if _, err := os.Readlink(link); err != nil || readBytes(t, entry) != "my own" {
		t.Fatalf("unmanaged skill or link changed: %v", err)
	}
}

func TestLeaderUninstallRechecksPreview(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	dir := filepath.Join(home, ".agents", "skills", leaderName)
	seedLegacyLeaderSkill(t, dir, paths)
	plan := PlanUninstall(context.Background(), paths)
	writeIntegrateFile(t, filepath.Join(dir, "SKILL.md"), "changed at confirmation")
	testassert.Err(t, ApplyUninstall(context.Background(), plan, io.Discard), "expected stale preview error")
	testassert.NotEq(t, readBytes(t, filepath.Join(dir, "references", "deployment.md")), "", "removed reference before checking for edits")
}

func TestLeaderCleanupKeepsExtraFiles(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	dir := filepath.Join(home, ".agents", "skills", leaderName)
	seedLegacyLeaderSkill(t, dir, paths)
	extra := filepath.Join(dir, "references", "personal.md")
	writeIntegrateFile(t, extra, "personal notes")
	if res := CleanLegacy(paths); res.Err != nil {
		t.Fatalf("cleanup=%+v", res)
	}
	testassert.Eq(t, readBytes(t, extra), "personal notes", "cleanup changed extra file")
	for _, name := range append([]string{leaderReceipt}, leaderFiles...) {
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Fatalf("managed file %s remains: %v", name, err)
		}
	}
}

func TestLeaderCleanupSharedAgentConfigRoot(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	root := filepath.Join(home, ".agents")
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	dir := filepath.Join(root, "skills", leaderName)
	seedLegacyLeaderSkill(t, dir, paths)
	if res := CleanLegacy(paths); res.Err != nil {
		t.Fatalf("cleanup=%+v", res)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("shared skill remains: %v", err)
	}
	if info, err := os.Stat(filepath.Join(root, "skills")); err != nil || !info.IsDir() {
		t.Fatalf("parent skills/ dir removed: %v", err)
	}
}

func TestLeaderCleanupPreservesCopiedReceipt(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	src := filepath.Join(home, ".agents", "skills", leaderName)
	dst := filepath.Join(home, ".claude", "skills", leaderName)
	seedLegacyLeaderSkill(t, src, paths)
	testassert.NoErr(t, os.CopyFS(dst, os.DirFS(src)))
	if res := CleanLegacy(paths); res.Err != nil {
		t.Fatalf("cleanup=%+v", res)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("original managed skill remains: %v", err)
	}
	testassert.False(t, readBytes(t, filepath.Join(dst, "SKILL.md")) == "" || readBytes(t, filepath.Join(dst, leaderReceipt)) == "", "user's copied skill or receipt removed")
}

func TestLeaderCleanupSkipsLinkedParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory symlinks require privileges")
	}
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	dotfiles := t.TempDir()
	seedLegacyLeaderSkill(t, filepath.Join(dotfiles, leaderName), paths)
	root := filepath.Join(home, ".claude")
	testassert.NoErr(t, os.Mkdir(root, 0o755))
	testassert.NoErr(t, os.Symlink(dotfiles, filepath.Join(root, "skills")))
	if res := CleanLegacy(paths); res.Err != nil {
		t.Fatalf("cleanup=%+v", res)
	}
	testassert.Eq(t, readBytes(t, filepath.Join(dotfiles, leaderName, "SKILL.md")), "# kander-leader\n", "deleted through linked parent")
}

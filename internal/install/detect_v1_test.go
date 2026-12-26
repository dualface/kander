package install

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/testassert"
)

func isolateV1Home(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv(config.EnvClientHome, "")
	t.Setenv(config.EnvConfig, "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("GROK_HOME", "")
	t.Setenv("KIMI_CODE_HOME", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	return home
}

func initV1TestGitRepo(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "init", dir)
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "git init: %s", string(out))
}

func validConfigJSONWithClaudeDir(t *testing.T, claudeDir string) []byte {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Agents = map[string]config.AgentHostSettings{
		"claude": {ConfigDir: claudeDir},
	}
	data, err := json.Marshal(cfg)
	testassert.NoErr(t, err, "marshal valid config")
	return data
}

func TestDetectV1InstallationCleanAndV2Suppression(t *testing.T) {
	isolateV1Home(t)
	cwd := t.TempDir()

	clean := DetectV1Installation(cwd)
	testassert.False(t, clean.Detected, "clean host must not detect v1")

	cfgPath, err := config.ConfigPath()
	testassert.NoErr(t, err, "config path")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755), "mkdir config")
	testassert.NoErr(t, os.WriteFile(cfgPath, []byte(`{"language":"en"}`), 0o600), "write config")

	detected := DetectV1Installation(cwd)
	testassert.True(t, detected.Detected, "scope config triggers v1 detection when neither host record nor service exists")
	testassert.True(t, detected.HasScopeConfig, "has scope config")

	clientHome, err := config.ClientHome()
	testassert.NoErr(t, err, "client home")
	testassert.NoErr(t, os.MkdirAll(clientHome, 0o700), "mkdir client home")
	hostPath := filepath.Join(clientHome, "host.json")
	testassert.NoErr(t, os.WriteFile(hostPath, []byte(`{"schema":1,"installed_version":"2.0.0","projects":[]}`), 0o600), "write host.json")

	suppressedByHost := DetectV1Installation(cwd)
	testassert.False(t, suppressedByHost.Detected, "v2 installed_version must suppress v1 detection")

	testassert.NoErr(t, os.Remove(hostPath), "remove host.json")
	testassert.True(t, DetectV1Installation(cwd).Detected, "detected again after removing host.json")

	unitDir := filepath.Join(t.TempDir(), "systemd-user")
	svcinstall.UseForTest(t, svcinstall.TestPlatform{
		GOOS: "linux",
		Dir:  unitDir,
		Run:  func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
	})
	unitPath := svcinstall.Location(svcinstall.KindWorker)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(unitPath), 0o755), "mkdir systemd user dir")
	unit := fmt.Sprintf("# kander-service: {\"schema\":1,\"kind\":\"worker\",\"client_home\":%q}\n[Unit]\nDescription=Kander worker\n", clientHome)
	testassert.NoErr(t, os.WriteFile(unitPath, []byte(unit), 0o600), "write managed worker unit")

	suppressedByService := DetectV1Installation(cwd)
	testassert.False(t, suppressedByService.Detected, "managed v2 worker service must suppress v1 detection")

	otherHome := filepath.Join(t.TempDir(), "custom-client-home")
	otherUnit := fmt.Sprintf("# kander-service: {\"schema\":1,\"kind\":\"worker\",\"client_home\":%q}\n[Unit]\nDescription=Kander worker\n", otherHome)
	testassert.NoErr(t, os.WriteFile(unitPath, []byte(otherUnit), 0o600), "write managed worker unit for custom client home")
	testassert.False(t, DetectV1Installation(cwd).Detected, "managed v2 worker with custom client_home must also suppress v1 detection")

	testassert.NoErr(t, os.Remove(unitPath), "remove worker unit")
	testassert.True(t, DetectV1Installation(cwd).Detected, "detected again after removing worker unit")

	testassert.NoErr(t, os.WriteFile(cfgPath, []byte(`{"server":{"url":"http://127.0.0.1:7878"}}`), 0o600), "write v2-shaped config")
	v2CfgOnly := DetectV1Installation(cwd)
	testassert.False(t, v2CfgOnly.HasScopeConfig, "v2-shaped config.json with server section must not count as v1 scope config")
	testassert.False(t, v2CfgOnly.Detected, "v2-shaped config.json alone must not detect v1")
}

func TestDetectV1InstallationFlatRulesAndGlobalInjection(t *testing.T) {
	home := isolateV1Home(t)
	cwd := t.TempDir()

	agentsDir := filepath.Join(home, ".agents")
	testassert.NoErr(t, os.MkdirAll(agentsDir, 0o755), "mkdir .agents")
	testassert.NoErr(t, os.WriteFile(filepath.Join(agentsDir, "KANDER-AGENTS.md"), []byte("v1"), 0o600), "write flat rule")

	det := DetectV1Installation(cwd)
	testassert.True(t, det.Detected, "flat rule detected")
	testassert.True(t, det.HasLegacyFlatRules, "has legacy flat rules")

	testassert.NoErr(t, os.Remove(filepath.Join(agentsDir, "KANDER-AGENTS.md")), "remove flat rule")
	claudeDir := filepath.Join(home, ".claude")
	testassert.NoErr(t, os.MkdirAll(claudeDir, 0o755), "mkdir .claude")
	testassert.NoErr(t, os.WriteFile(filepath.Join(claudeDir, "CLAUDE.md"), []byte("@~/.agents/kander/KANDER-AGENTS.md\n"), 0o600), "write legacy claude injection")

	det = DetectV1Installation(cwd)
	testassert.True(t, det.Detected, "global injection detected")
	testassert.True(t, det.HasLegacyGlobalInjections, "has legacy global injections")
}

func TestDetectV1InstallationProjectArtifactsAndSymlinkSafety(t *testing.T) {
	isolateV1Home(t)
	repo := t.TempDir()
	initV1TestGitRepo(t, repo)

	boardDir := filepath.Join(repo, "kanban")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(boardDir, "todo"), 0o755), "mkdir kanban/todo")
	testassert.True(t, IsV1BoardDir(boardDir), "valid v1 board dir")

	det := DetectV1Installation(repo)
	testassert.True(t, det.Detected, "v1 board detected")
	testassert.Eq(t, det.CWDV1BoardDir, boardDir, "cwd v1 board dir")

	testassert.NoErr(t, os.WriteFile(filepath.Join(repo, config.OverlayFilename), []byte(`{"project":{"name":"demo"}}`), 0o600), "bind overlay")
	detBound := DetectV1Installation(repo)
	testassert.Eq(t, detBound.CWDV1BoardDir, "", "bound project must not report unbound v1 board")
	testassert.False(t, detBound.Detected, "bound project without other v1 traces")

	testassert.NoErr(t, os.MkdirAll(filepath.Join(repo, ".kander", "rules"), 0o755), "mkdir .kander/rules")
	testassert.NoErr(t, os.WriteFile(filepath.Join(repo, ".kander", "rules", "KANDER-AGENTS.md"), []byte("v1"), 0o600), "write legacy .kander rule")
	detLegacyProj := DetectV1Installation(repo)
	testassert.True(t, detLegacyProj.HasLegacyProjectInstall, "legacy .kander detected")
	testassert.True(t, detLegacyProj.Detected, "legacy project triggers detection")
}

func TestDetectV1InstallationSeparateGitDirExcludeWithoutSpawningGit(t *testing.T) {
	isolateV1Home(t)
	base := t.TempDir()
	metaDir := filepath.Join(base, "metadata")
	repo := filepath.Join(base, "repo")
	cmd := exec.Command("git", "init", "--separate-git-dir", metaDir, repo)
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "git init --separate-git-dir: %s", string(out))

	excludePath := filepath.Join(metaDir, "info", "exclude")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(excludePath), 0o755), "mkdir info")
	testassert.NoErr(t, os.WriteFile(excludePath, []byte("/.kander/\n"), 0o600), "write exclude")

	if runtime.GOOS != "windows" {
		gitStubDir := t.TempDir()
		gitMarker := filepath.Join(t.TempDir(), "git-invoked")
		stubScript := fmt.Sprintf("#!/bin/sh\necho called > %q\nexit 1\n", gitMarker)
		testassert.NoErr(t, os.WriteFile(filepath.Join(gitStubDir, "git"), []byte(stubScript), 0o755), "write git stub")
		t.Setenv("PATH", gitStubDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Cleanup(func() {
			_, statErr := os.Stat(gitMarker)
			testassert.True(t, os.IsNotExist(statErr), "git subprocess must not be invoked")
		})
	}

	det := DetectV1Installation(repo)
	testassert.True(t, det.HasLegacyProjectInstall, "separate-git-dir info/exclude must detect legacy project install")
	testassert.True(t, det.Detected, "separate-git-dir info/exclude must trigger v1 detection")
}

func TestDetectV1InstallationLinkedWorktreeMainKanderDir(t *testing.T) {
	isolateV1Home(t)
	base := t.TempDir()
	mainRepo := filepath.Join(base, "main")
	linkedWT := filepath.Join(base, "linked")
	initV1TestGitRepo(t, mainRepo)

	commitCmd := exec.Command("git", "-C", mainRepo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "init")
	out, err := commitCmd.CombinedOutput()
	testassert.NoErr(t, err, "git commit: %s", string(out))

	wtCmd := exec.Command("git", "-C", mainRepo, "worktree", "add", "-b", "linked-wt", linkedWT)
	out, err = wtCmd.CombinedOutput()
	testassert.NoErr(t, err, "git worktree add: %s", string(out))

	testassert.NoErr(t, os.MkdirAll(filepath.Join(mainRepo, ".kander", "rules"), 0o755), "mkdir main .kander/rules")
	testassert.NoErr(t, os.WriteFile(filepath.Join(mainRepo, ".kander", "rules", "KANDER-AGENTS.md"), []byte("v1"), 0o600), "write main legacy rule")

	det := DetectV1Installation(linkedWT)
	testassert.True(t, det.HasLegacyProjectInstall, "linked worktree must detect legacy .kander in main worktree")
	testassert.True(t, det.Detected, "linked worktree must trigger v1 detection when main worktree has .kander")

	wtGitDir := filepath.Join(mainRepo, ".git", "worktrees", "linked")
	commonFile := filepath.Join(wtGitDir, "commondir")
	testassert.NoErr(t, os.WriteFile(commonFile, []byte(filepath.ToSlash(filepath.Join(mainRepo, ".git"))+"\n"), 0o600), "write forward-slash absolute commondir")
	testassert.NoErr(t, os.WriteFile(filepath.Join(linkedWT, ".git"), []byte("gitdir: "+filepath.ToSlash(wtGitDir)+"\n"), 0o600), "write forward-slash absolute gitdir")

	detForward := DetectV1Installation(linkedWT)
	testassert.True(t, detForward.HasLegacyProjectInstall, "linked worktree with forward-slash gitdir and commondir must detect legacy .kander in main worktree")
	testassert.True(t, detForward.Detected, "linked worktree with forward-slash gitdir and commondir must trigger v1 detection")
}

func TestDetectV1InstallationRejectsAncestorAndRootSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires unix permissions")
	}

	t.Run("config parent symlink", func(t *testing.T) {
		isolateV1Home(t)
		realDir := t.TempDir()
		customClaude := t.TempDir()
		testassert.NoErr(t, os.WriteFile(filepath.Join(customClaude, "CLAUDE.md"), []byte("@~/.agents/kander/KANDER-AGENTS.md\n"), 0o600), "write claude rules")
		testassert.NoErr(t, os.WriteFile(filepath.Join(realDir, "config.json"), validConfigJSONWithClaudeDir(t, customClaude), 0o600), "write real config")
		linkDir := filepath.Join(t.TempDir(), "linked-cfg-dir")
		testassert.NoErr(t, os.Symlink(realDir, linkDir), "symlink config parent")
		t.Setenv(config.EnvConfig, filepath.Join(linkDir, "config.json"))

		det := DetectV1Installation(t.TempDir())
		testassert.False(t, det.Detected, "symlinked config parent must not detect v1 or read config_dir")
		testassert.False(t, det.HasScopeConfig, "symlinked config parent must not count as scope config")
		testassert.False(t, det.HasLegacyGlobalInjections, "symlinked config must not redirect global injection lookup")
	})

	t.Run("config dotdot after symlink", func(t *testing.T) {
		isolateV1Home(t)
		base := t.TempDir()
		scopeDir := filepath.Join(base, "scope")
		otherSubdir := filepath.Join(base, "other", "subdir")
		customClaude := t.TempDir()
		testassert.NoErr(t, os.MkdirAll(scopeDir, 0o755), "mkdir scope")
		testassert.NoErr(t, os.MkdirAll(otherSubdir, 0o755), "mkdir other/subdir")
		testassert.NoErr(t, os.WriteFile(filepath.Join(customClaude, "CLAUDE.md"), []byte("@~/.agents/kander/KANDER-AGENTS.md\n"), 0o600), "write claude rules")
		testassert.NoErr(t, os.WriteFile(filepath.Join(base, "other", "config.json"), validConfigJSONWithClaudeDir(t, customClaude), 0o600), "write other/config.json")
		testassert.NoErr(t, os.Symlink(otherSubdir, filepath.Join(scopeDir, "link")), "symlink scope/link")
		t.Setenv(config.EnvConfig, scopeDir+string(os.PathSeparator)+"link"+string(os.PathSeparator)+".."+string(os.PathSeparator)+"config.json")

		det := DetectV1Installation(t.TempDir())
		testassert.False(t, det.HasLegacyGlobalInjections, "dotdot after symlink must not redirect global injection lookup")
		testassert.False(t, det.Detected, "dotdot after symlink must not detect v1")
	})

	t.Run("cwd symlink to repo with kanban", func(t *testing.T) {
		isolateV1Home(t)
		realRepo := t.TempDir()
		initV1TestGitRepo(t, realRepo)
		testassert.NoErr(t, os.MkdirAll(filepath.Join(realRepo, "kanban", "todo"), 0o755), "mkdir kanban/todo")
		linkCWD := filepath.Join(t.TempDir(), "linked-repo")
		testassert.NoErr(t, os.Symlink(realRepo, linkCWD), "symlink cwd")

		testassert.False(t, IsV1BoardDir(filepath.Join(linkCWD, "kanban")), "ancestor symlink board must be rejected")
		det := DetectV1Installation(linkCWD)
		testassert.False(t, det.Detected, "symlinked cwd must not detect v1")
	})

	t.Run("global agent config dir symlink", func(t *testing.T) {
		home := isolateV1Home(t)
		realClaude := t.TempDir()
		testassert.NoErr(t, os.WriteFile(filepath.Join(realClaude, "CLAUDE.md"), []byte("@~/.agents/kander/KANDER-AGENTS.md\n"), 0o600), "write real claude rules")
		testassert.NoErr(t, os.Symlink(realClaude, filepath.Join(home, ".claude")), "symlink .claude")

		det := DetectV1Installation(t.TempDir())
		testassert.False(t, det.Detected, "symlinked ~/.claude must not detect v1")
		testassert.False(t, det.HasLegacyGlobalInjections, "symlinked ~/.claude must not report global injection")
	})

	t.Run("chained symlink to rules entry", func(t *testing.T) {
		home := isolateV1Home(t)
		rulesDir := filepath.Join(home, ".agents", "kander")
		testassert.NoErr(t, os.MkdirAll(rulesDir, 0o755), "mkdir rules dir")
		entry := filepath.Join(rulesDir, "KANDER-AGENTS.md")
		testassert.NoErr(t, os.WriteFile(entry, []byte("# entry\n"), 0o600), "write entry")
		midLink := filepath.Join(t.TempDir(), "mid-link")
		testassert.NoErr(t, os.Symlink(entry, midLink), "create intermediate symlink")
		claudeDir := filepath.Join(home, ".claude")
		testassert.NoErr(t, os.MkdirAll(claudeDir, 0o755), "mkdir .claude")
		testassert.NoErr(t, os.Symlink(midLink, filepath.Join(claudeDir, "CLAUDE.md")), "create chained symlink")

		det := DetectV1Installation(t.TempDir())
		testassert.False(t, det.Detected, "two-hop symlink must not detect v1")
		testassert.False(t, det.HasLegacyGlobalInjections, "two-hop symlink must not resolve target identity")
	})

	t.Run("symlinked dot git directory", func(t *testing.T) {
		isolateV1Home(t)
		repo := t.TempDir()
		initV1TestGitRepo(t, repo)
		excludePath := filepath.Join(repo, ".git", "info", "exclude")
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(excludePath), 0o755), "mkdir git info")
		testassert.NoErr(t, os.WriteFile(excludePath, []byte("/.kander/\n"), 0o600), "write exclude")
		externalGit := filepath.Join(t.TempDir(), "external.git")
		testassert.NoErr(t, os.Rename(filepath.Join(repo, ".git"), externalGit), "move .git outside repo")
		testassert.NoErr(t, os.Symlink(externalGit, filepath.Join(repo, ".git")), "symlink .git")

		gitStubDir := t.TempDir()
		gitMarker := filepath.Join(t.TempDir(), "git-invoked")
		stubScript := fmt.Sprintf("#!/bin/sh\necho called > %q\nexit 1\n", gitMarker)
		testassert.NoErr(t, os.WriteFile(filepath.Join(gitStubDir, "git"), []byte(stubScript), 0o755), "write git stub")
		t.Setenv("PATH", gitStubDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		det := DetectV1Installation(repo)
		testassert.False(t, det.HasLegacyProjectInstall, "symlinked .git must skip git metadata inspection")
		testassert.False(t, det.Detected, "symlinked .git must not detect v1")
		_, statErr := os.Stat(gitMarker)
		testassert.True(t, os.IsNotExist(statErr), "git subprocess must not be invoked when detecting v1")
	})

	t.Run("symlinked dot git config does not spawn git or read external config", func(t *testing.T) {
		isolateV1Home(t)
		repo := t.TempDir()
		initV1TestGitRepo(t, repo)
		externalCfg := filepath.Join(t.TempDir(), "external-git-config")
		gitCfgPath := filepath.Join(repo, ".git", "config")
		testassert.NoErr(t, os.Rename(gitCfgPath, externalCfg), "move .git/config outside repo")
		testassert.NoErr(t, os.Symlink(externalCfg, gitCfgPath), "symlink .git/config")

		gitStubDir := t.TempDir()
		gitMarker := filepath.Join(t.TempDir(), "git-invoked")
		stubScript := fmt.Sprintf("#!/bin/sh\necho called > %q\nexit 1\n", gitMarker)
		testassert.NoErr(t, os.WriteFile(filepath.Join(gitStubDir, "git"), []byte(stubScript), 0o755), "write git stub")
		t.Setenv("PATH", gitStubDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		det := DetectV1Installation(repo)
		testassert.False(t, det.HasLegacyProjectInstall, "symlinked .git/config must not produce legacy project detection")
		testassert.False(t, det.Detected, "symlinked .git/config must not detect v1")
		_, statErr := os.Stat(gitMarker)
		testassert.True(t, os.IsNotExist(statErr), "git subprocess must not be invoked or read external .git/config")
	})

	t.Run("symlinked git info exclude", func(t *testing.T) {
		isolateV1Home(t)
		repo := t.TempDir()
		initV1TestGitRepo(t, repo)
		outside := filepath.Join(t.TempDir(), "outside-exclude")
		testassert.NoErr(t, os.WriteFile(outside, []byte("/.kander/\n"), 0o600), "write external exclude")
		excludePath := filepath.Join(repo, ".git", "info", "exclude")
		_ = os.Remove(excludePath)
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(excludePath), 0o755), "mkdir git info")
		testassert.NoErr(t, os.Symlink(outside, excludePath), "symlink git info exclude")

		det := DetectV1Installation(repo)
		testassert.False(t, det.HasLegacyProjectInstall, "symlinked .git/info/exclude must be rejected")
		testassert.False(t, det.Detected, "symlinked .git/info/exclude must not detect v1")
	})

	t.Run("symlinked xdg config home service unit", func(t *testing.T) {
		isolateV1Home(t)
		cfgDir := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.json")
		testassert.NoErr(t, os.WriteFile(cfgPath, []byte(`{"language":"en"}`), 0o600), "write valid config")
		t.Setenv(config.EnvConfig, cfgPath)

		realXDG := t.TempDir()
		unitDir := filepath.Join(realXDG, "systemd", "user")
		testassert.NoErr(t, os.MkdirAll(unitDir, 0o755), "mkdir real systemd user dir")
		unit := "# kander-service: {\"schema\":1,\"kind\":\"worker\"}\n[Unit]\nDescription=Kander worker\n"
		testassert.NoErr(t, os.WriteFile(filepath.Join(unitDir, "kander-worker.service"), []byte(unit), 0o600), "write real unit")

		linkXDG := filepath.Join(t.TempDir(), "xdg-link")
		testassert.NoErr(t, os.Symlink(realXDG, linkXDG), "symlink xdg config home")
		t.Setenv("XDG_CONFIG_HOME", linkXDG)
		svcinstall.UseForTest(t, svcinstall.TestPlatform{
			GOOS: "linux",
			Dir:  filepath.Join(linkXDG, "systemd", "user"),
			Run:  func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
		})

		det := DetectV1Installation(t.TempDir())
		testassert.True(t, det.HasScopeConfig, "valid scope config must be detected")
		testassert.True(t, det.Detected, "symlinked XDG_CONFIG_HOME service unit must not suppress v1 detection")
	})
}

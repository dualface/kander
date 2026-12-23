package install

import (
	"context"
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

func TestDetectV1InstallationRejectsAncestorAndRootSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires unix permissions")
	}

	t.Run("config parent symlink", func(t *testing.T) {
		isolateV1Home(t)
		realDir := t.TempDir()
		customClaude := t.TempDir()
		testassert.NoErr(t, os.WriteFile(filepath.Join(customClaude, "CLAUDE.md"), []byte("@~/.agents/kander/KANDER-AGENTS.md\n"), 0o600), "write claude rules")
		cfgJSON := fmt.Sprintf(`{"language":"en","agents":{"claude":{"config_dir":%q}}}`, customClaude)
		testassert.NoErr(t, os.WriteFile(filepath.Join(realDir, "config.json"), []byte(cfgJSON), 0o600), "write real config")
		linkDir := filepath.Join(t.TempDir(), "linked-cfg-dir")
		testassert.NoErr(t, os.Symlink(realDir, linkDir), "symlink config parent")
		t.Setenv(config.EnvConfig, filepath.Join(linkDir, "config.json"))

		det := DetectV1Installation(t.TempDir())
		testassert.False(t, det.Detected, "symlinked config parent must not detect v1 or read config_dir")
		testassert.False(t, det.HasScopeConfig, "symlinked config parent must not count as scope config")
		testassert.False(t, det.HasLegacyGlobalInjections, "symlinked config must not redirect global injection lookup")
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
}

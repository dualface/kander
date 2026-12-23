package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func isolateV1Home(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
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

	clean := DetectV1Installation(cwd, false)
	testassert.False(t, clean.Detected, "clean host must not detect v1")

	cfgPath, err := config.ConfigPath()
	testassert.NoErr(t, err, "config path")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755), "mkdir config")
	testassert.NoErr(t, os.WriteFile(cfgPath, []byte(`{"language":"en"}`), 0o600), "write config")

	detected := DetectV1Installation(cwd, false)
	testassert.True(t, detected.Detected, "scope config triggers v1 detection")
	testassert.True(t, detected.HasScopeConfig, "has scope config")

	suppressed := DetectV1Installation(cwd, true)
	testassert.False(t, suppressed.Detected, "v2 install suppresses v1 detection")
}

func TestDetectV1InstallationFlatRulesAndGlobalInjection(t *testing.T) {
	home := isolateV1Home(t)
	cwd := t.TempDir()

	agentsDir := filepath.Join(home, ".agents")
	testassert.NoErr(t, os.MkdirAll(agentsDir, 0o755), "mkdir .agents")
	testassert.NoErr(t, os.WriteFile(filepath.Join(agentsDir, "KANDER-AGENTS.md"), []byte("v1"), 0o600), "write flat rule")

	det := DetectV1Installation(cwd, false)
	testassert.True(t, det.Detected, "flat rule detected")
	testassert.True(t, det.HasLegacyFlatRules, "has legacy flat rules")

	testassert.NoErr(t, os.Remove(filepath.Join(agentsDir, "KANDER-AGENTS.md")), "remove flat rule")
	claudeDir := filepath.Join(home, ".claude")
	testassert.NoErr(t, os.MkdirAll(claudeDir, 0o755), "mkdir .claude")
	testassert.NoErr(t, os.WriteFile(filepath.Join(claudeDir, "CLAUDE.md"), []byte("@~/.agents/kander/KANDER-AGENTS.md\n"), 0o600), "write legacy claude injection")

	det = DetectV1Installation(cwd, false)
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

	det := DetectV1Installation(repo, false)
	testassert.True(t, det.Detected, "v1 board detected")
	testassert.Eq(t, det.CWDV1BoardDir, boardDir, "cwd v1 board dir")

	testassert.NoErr(t, os.WriteFile(filepath.Join(repo, config.OverlayFilename), []byte(`{"project":{"name":"demo"}}`), 0o600), "bind overlay")
	detBound := DetectV1Installation(repo, false)
	testassert.Eq(t, detBound.CWDV1BoardDir, "", "bound project must not report unbound v1 board")
	testassert.False(t, detBound.Detected, "bound project without other v1 traces")

	testassert.NoErr(t, os.MkdirAll(filepath.Join(repo, ".kander", "rules"), 0o755), "mkdir .kander/rules")
	testassert.NoErr(t, os.WriteFile(filepath.Join(repo, ".kander", "rules", "KANDER-AGENTS.md"), []byte("v1"), 0o600), "write legacy .kander rule")
	detLegacyProj := DetectV1Installation(repo, false)
	testassert.True(t, detLegacyProj.HasLegacyProjectInstall, "legacy .kander detected")
	testassert.True(t, detLegacyProj.Detected, "legacy project triggers detection")

	if runtime.GOOS != "windows" {
		linkRepo := t.TempDir()
		targetBoard := filepath.Join(t.TempDir(), "real-kanban")
		testassert.NoErr(t, os.MkdirAll(filepath.Join(targetBoard, "backlog"), 0o755), "mkdir target")
		testassert.NoErr(t, os.Symlink(targetBoard, filepath.Join(linkRepo, "kanban")), "symlink kanban")
		testassert.False(t, IsV1BoardDir(filepath.Join(linkRepo, "kanban")), "symlink kanban must be rejected")
		detLink := DetectV1Installation(linkRepo, false)
		testassert.False(t, detLink.Detected, "symlink kanban must not trigger detection")
	}
}

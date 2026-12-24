package testkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestBuildGitTemplatesIsolatesExternalConfigAndDates(t *testing.T) {
	cfgDir := t.TempDir()
	extContent := "[user]\n\tname = Host Original\n\temail = host-original@example.invalid\n[commit]\n\tgpgsign = true\n"
	extCfg := filepath.Join(cfgDir, "external.gitconfig")
	extGlobal := filepath.Join(cfgDir, "global.gitconfig")
	extSystem := filepath.Join(cfgDir, "system.gitconfig")
	for _, p := range []string{extCfg, extGlobal, extSystem} {
		WriteFile(t, p, extContent)
	}
	readBytes := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		testassert.NoErr(t, err, "read %s", path)
		return b
	}
	beforeCfg := readBytes(extCfg)
	beforeGlobal := readBytes(extGlobal)
	beforeSystem := readBytes(extSystem)

	const (
		sentinelAuthorDate    = "2001-02-03T04:05:06Z"
		sentinelAuthorUnix    = "981173106"
		sentinelCommitterDate = "2002-03-04T05:06:07Z"
		sentinelCommitterUnix = "1015218367"
	)
	t.Setenv("GIT_CONFIG", extCfg)
	t.Setenv("GIT_CONFIG_GLOBAL", extGlobal)
	t.Setenv("GIT_CONFIG_SYSTEM", extSystem)
	t.Setenv("GIT_CONFIG_PARAMETERS", "'user.name=Ambient Param' 'commit.gpgsign=true'")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "commit.gpgsign")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	t.Setenv("GIT_AUTHOR_NAME", "Host Author")
	t.Setenv("GIT_AUTHOR_EMAIL", "host-author@example.invalid")
	t.Setenv("GIT_AUTHOR_DATE", sentinelAuthorDate)
	t.Setenv("GIT_COMMITTER_NAME", "Host Committer")
	t.Setenv("GIT_COMMITTER_EMAIL", "host-committer@example.invalid")
	t.Setenv("GIT_COMMITTER_DATE", sentinelCommitterDate)

	tpls, err := buildGitTemplates()
	testassert.NoErr(t, err, "build git templates")

	testassert.DeepEq(t, readBytes(extCfg), beforeCfg, "external GIT_CONFIG bytes must remain unchanged")
	testassert.DeepEq(t, readBytes(extGlobal), beforeGlobal, "external GIT_CONFIG_GLOBAL bytes must remain unchanged")
	testassert.DeepEq(t, readBytes(extSystem), beforeSystem, "external GIT_CONFIG_SYSTEM bytes must remain unchanged")

	repo := t.TempDir()
	materialize(t, filepath.Join(repo, ".git"), tpls.committed)
	repoCfg := filepath.Join(repo, ".git", "config")
	testassert.Eq(t, RunGit(t, repo, "config", "--file", repoCfg, "--get", "user.name"), "Kander Test")
	testassert.Eq(t, RunGit(t, repo, "config", "--file", repoCfg, "--get", "user.email"), "kander@example.com")
	testassert.Eq(t, RunGit(t, repo, "config", "--file", repoCfg, "--get", "commit.gpgsign"), "false")
	testassert.Eq(t, RunGit(t, repo, "config", "--file", repoCfg, "--get", "gc.auto"), "0")
	testassert.Eq(t, RunGit(t, repo, "config", "--file", repoCfg, "--get", "maintenance.auto"), "false")

	meta := strings.Split(RunGit(t, repo, "log", "-1", "--format=%an|%ae|%cn|%ce|%at|%ct|%aI|%cI"), "|")
	testassert.Len(t, meta, 8)
	testassert.Eq(t, meta[0], "Kander Test")
	testassert.Eq(t, meta[1], "kander@example.com")
	testassert.Eq(t, meta[2], "Kander Test")
	testassert.Eq(t, meta[3], "kander@example.com")
	testassert.NotEq(t, meta[4], sentinelAuthorUnix, "template commit inherited GIT_AUTHOR_DATE")
	testassert.NotEq(t, meta[5], sentinelCommitterUnix, "template commit inherited GIT_COMMITTER_DATE")
	testassert.NotContains(t, meta[6], "2001-02-03", "template commit author ISO date leaked")
	testassert.NotContains(t, meta[7], "2002-03-04", "template commit committer ISO date leaked")

	testassert.DeepEq(t, readBytes(extCfg), beforeCfg, "external GIT_CONFIG bytes must remain unchanged after RunGit")
}

func TestDirSnapshotMaterializeRewritesEscapedBackslashes(t *testing.T) {
	src := t.TempDir()
	oldBare := `C:\Users\dualf\AppData\Local\Temp\kander-gc-tpl-123\origin.git`
	newBare := `C:\Users\dualf\AppData\Local\Temp\kg456\origin.git`
	WriteFile(t, filepath.Join(src, ".git", "config"), "[remote \"origin\"]\n\turl = C:\\\\Users\\\\dualf\\\\AppData\\\\Local\\\\Temp\\\\kander-gc-tpl-123\\\\origin.git\n")
	snap, err := SnapshotDir(src)
	testassert.NoErr(t, err)
	dst := t.TempDir()
	snap.Materialize(t, dst, oldBare, newBare)
	got := ReadFile(t, filepath.Join(dst, ".git", "config"))
	testassert.Contains(t, got, `url = C:\\Users\\dualf\\AppData\\Local\\Temp\\kg456\\origin.git`)
	testassert.NotContains(t, got, "kander-gc-tpl-123")
}

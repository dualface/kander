package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
)

func initMiniRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.invalid/mini\n\ngo 1.25.0\n")
	writeFile(t, filepath.Join(dir, "rules", "embed.go"), `package rules

import "embed"

//go:embed *.md snippets/commands/[a-z]*.md snippets/commands/INDEX.md
var content embed.FS
`)
	writeFile(t, filepath.Join(dir, "rules", "KANDER-AGENTS.md"), "# Agents v1\n")
	writeFile(t, filepath.Join(dir, "rules", "snippets", "commands", "INDEX.md"), "# Index v1\n")
	writeFile(t, filepath.Join(dir, "rules", "snippets", "commands", "show.md"), "# Show v1\n")
	writeFile(t, filepath.Join(dir, "rules", "snippets", "commands", "README.md"), "# Unembedded README\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "initial")
	baseSHA := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	return dir, baseSHA
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
	testassert.NoErr(t, os.WriteFile(path, []byte(content), 0o600))
}

func captureBaseEmbed(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("go", "list", "-json", "./rules")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, out)
	}
	p := filepath.Join(t.TempDir(), "base-embed.json")
	writeFile(t, p, string(out))
	return p
}

func TestBuildAndVerify(t *testing.T) {
	dir, baseSHA := initMiniRepo(t)
	baseEmbed := captureBaseEmbed(t, dir)

	writeFile(t, filepath.Join(dir, "rules", "KANDER-AGENTS.md"), "# Agents v2\n")
	writeFile(t, filepath.Join(dir, "rules", "snippets", "commands", "next.md"), "# Next\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "update rules")
	srcSHA := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	notes := filepath.Join(t.TempDir(), "notes.md")
	writeFile(t, notes, "- Updated agent rules\n")
	srcFile := filepath.Join(t.TempDir(), "commits.txt")
	writeFile(t, srcFile, srcSHA+"\n")
	outDir := t.TempDir()

	var stdout, stderr bytes.Buffer
	err := run([]string{
		"build",
		"-worktree", dir,
		"-base-embed", baseEmbed,
		"-rules-version", "2.1.0",
		"-revision", "1",
		"-base-commit", baseSHA,
		"-source-commits", srcFile,
		"-notes", notes,
		"-out-dir", outDir,
	}, &stdout, &stderr)
	testassert.NoErr(t, err)

	var res buildOutput
	testassert.NoErr(t, json.Unmarshal(stdout.Bytes(), &res))
	testassert.Eq(t, res.AssetName, "kander-rules-2.1.0-r1.tar.gz")
	testassert.Eq(t, res.FileCount, 4)

	archiveBytes, err := os.ReadFile(res.Path)
	testassert.NoErr(t, err)
	pkg, err := rulespack.Parse(archiveBytes, res.SHA256)
	testassert.NoErr(t, err)
	testassert.Eq(t, pkg.Manifest.RulesVersion, "2.1.0")
	testassert.Eq(t, pkg.Manifest.MinKanderVersion, "2.1.0")
	testassert.Eq(t, pkg.Manifest.Revision, 1)
	testassert.Eq(t, pkg.Manifest.BaseCommit, baseSHA)
	testassert.DeepEq(t, pkg.Manifest.SourceCommits, []string{srcSHA})
	testassert.Eq(t, pkg.Manifest.Changelog, "- Updated agent rules")
	_, hasUnembedded := pkg.Files["snippets/commands/README.md"]
	testassert.False(t, hasUnembedded)
	testassert.Eq(t, string(pkg.Files["KANDER-AGENTS.md"]), "# Agents v2\n")
	testassert.Eq(t, string(pkg.Files["snippets/commands/next.md"]), "# Next\n")

	stdout.Reset()
	stderr.Reset()
	err = run([]string{
		"verify",
		"-archive", res.Path,
		"-sha256", "sha256:" + res.SHA256,
		"-rules-version", "2.1.0",
		"-revision", "1",
		"-base-commit", baseSHA,
		"-compare-worktree", dir,
		"-compare-base-embed", baseEmbed,
		"-print-manifest",
	}, &stdout, &stderr)
	testassert.NoErr(t, err)
	testassert.Contains(t, stdout.String(), srcSHA)

	writeFile(t, filepath.Join(dir, "rules", "KANDER-AGENTS.md"), "# Agents v3\n")
	stdout.Reset()
	stderr.Reset()
	err = run([]string{
		"verify",
		"-archive", res.Path,
		"-sha256", res.SHA256,
		"-compare-worktree", dir,
	}, &stdout, &stderr)
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "KANDER-AGENTS.md")
}

func TestBuildRejectsMissingBaseFileAndEmptyNotes(t *testing.T) {
	dir, baseSHA := initMiniRepo(t)
	baseEmbed := captureBaseEmbed(t, dir)
	emptyNotes := filepath.Join(t.TempDir(), "empty.md")
	writeFile(t, emptyNotes, "   \n\t\n")

	var stdout, stderr bytes.Buffer
	err := run([]string{
		"build",
		"-worktree", dir,
		"-base-embed", baseEmbed,
		"-rules-version", "2.1.0",
		"-revision", "1",
		"-base-commit", baseSHA,
		"-notes", emptyNotes,
		"-out-dir", t.TempDir(),
	}, &stdout, &stderr)
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "empty")

	notes := filepath.Join(t.TempDir(), "notes.md")
	writeFile(t, notes, "valid notes\n")
	testassert.NoErr(t, os.Remove(filepath.Join(dir, "rules", "snippets", "commands", "INDEX.md")))
	writeFile(t, filepath.Join(dir, "rules", "embed.go"), `package rules

import "embed"

//go:embed *.md
var content embed.FS
`)
	err = run([]string{
		"build",
		"-worktree", dir,
		"-base-embed", baseEmbed,
		"-rules-version", "2.1.0",
		"-revision", "1",
		"-base-commit", baseSHA,
		"-notes", notes,
		"-out-dir", t.TempDir(),
	}, &stdout, &stderr)
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "snippets/commands/INDEX.md")
}

func TestInspectRelease(t *testing.T) {
	digest1 := "sha256:" + strings.Repeat("a", 64)
	digest2 := "sha256:" + strings.Repeat("b", 64)

	t.Run("no prior assets or tags yields revision 1", func(t *testing.T) {
		relFile := filepath.Join(t.TempDir(), "rel.json")
		writeFile(t, relFile, `{"isDraft":false,"assets":[{"name":"checksums.txt","digest":"`+digest1+`"}]}`)
		var stdout, stderr bytes.Buffer
		err := run([]string{"inspect-release", "-tag", "v2.1.0", "-release-json", relFile}, &stdout, &stderr)
		testassert.NoErr(t, err)
		testassert.Contains(t, stdout.String(), "mode=publish\n")
		testassert.Contains(t, stdout.String(), "next_revision=1\n")
	})

	t.Run("max across assets and tags plus one", func(t *testing.T) {
		relFile := filepath.Join(t.TempDir(), "rel.json")
		writeFile(t, relFile, `{"isDraft":false,"assets":[{"name":"kander-rules-2.1.0-r2.tar.gz","digest":"`+digest1+`"}]}`)
		remoteTags := filepath.Join(t.TempDir(), "remote.txt")
		writeFile(t, remoteTags, "1111111111111111111111111111111111111111\trefs/tags/rules-v2.1.0-r2\n2222222222222222222222222222222222222222\trefs/tags/rules-v2.1.0-r4\n")
		var stdout, stderr bytes.Buffer
		err := run([]string{"inspect-release", "-tag", "v2.1.0", "-release-json", relFile, "-remote-tags", remoteTags}, &stdout, &stderr)
		testassert.NoErr(t, err)
		testassert.Contains(t, stdout.String(), "mode=publish\n")
		testassert.Contains(t, stdout.String(), "next_revision=5\n")
	})

	t.Run("untagged asset triggers recovery", func(t *testing.T) {
		relFile := filepath.Join(t.TempDir(), "rel.json")
		writeFile(t, relFile, `{"isDraft":false,"assets":[{"name":"kander-rules-2.1.0-r1.tar.gz","digest":"`+digest1+`"},{"name":"kander-rules-2.1.0-r2.tar.gz","digest":"`+digest2+`"}]}`)
		remoteTags := filepath.Join(t.TempDir(), "remote.txt")
		writeFile(t, remoteTags, "1111111111111111111111111111111111111111\trefs/tags/rules-v2.1.0-r1\n")
		var stdout, stderr bytes.Buffer
		err := run([]string{"inspect-release", "-tag", "v2.1.0", "-release-json", relFile, "-remote-tags", remoteTags}, &stdout, &stderr)
		testassert.NoErr(t, err)
		testassert.Contains(t, stdout.String(), "mode=recover\n")
		testassert.Contains(t, stdout.String(), "recover_revision=2\n")
		testassert.Contains(t, stdout.String(), "recover_asset=kander-rules-2.1.0-r2.tar.gz\n")
		testassert.Contains(t, stdout.String(), "recover_sha256="+strings.Repeat("b", 64)+"\n")
	})

	t.Run("rejects draft release and dev tag", func(t *testing.T) {
		relFile := filepath.Join(t.TempDir(), "rel.json")
		writeFile(t, relFile, `{"isDraft":true,"assets":[]}`)
		var stdout, stderr bytes.Buffer
		err := run([]string{"inspect-release", "-tag", "v2.1.0", "-release-json", relFile}, &stdout, &stderr)
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "draft")

		writeFile(t, relFile, `{"isDraft":false,"assets":[]}`)
		err = run([]string{"inspect-release", "-tag", "v2.1.0-1-gabcdef0", "-release-json", relFile}, &stdout, &stderr)
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "development")
	})

	t.Run("asset lookup returns digest", func(t *testing.T) {
		relFile := filepath.Join(t.TempDir(), "rel.json")
		writeFile(t, relFile, `{"isDraft":false,"assets":[{"name":"kander-rules-2.1.0-r1.tar.gz","digest":"`+digest1+`"}]}`)
		var stdout, stderr bytes.Buffer
		err := run([]string{"inspect-release", "-tag", "v2.1.0", "-release-json", relFile, "-asset", "kander-rules-2.1.0-r1.tar.gz"}, &stdout, &stderr)
		testassert.NoErr(t, err)
		testassert.Eq(t, strings.TrimSpace(stdout.String()), strings.Repeat("a", 64))
	})
}

func TestSelectCommitsAndCheckDiff(t *testing.T) {
	dir, baseSHA := initMiniRepo(t)

	writeFile(t, filepath.Join(dir, "rules", "KANDER-AGENTS.md"), "# Agents pure 1\n")
	writeFile(t, filepath.Join(dir, "docs", "note.md"), "# Docs\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "pure markdown touching rules and docs")
	c1 := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	writeFile(t, filepath.Join(dir, "rules", "KANDER-AGENTS.md"), "# Agents mixed\n")
	writeFile(t, filepath.Join(dir, "main.go"), "package main\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "mixed code and rules")
	c2 := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	writeFile(t, filepath.Join(dir, "docs", "only-docs.md"), "# Only docs\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "docs only")

	writeFile(t, filepath.Join(dir, "rules", "snippets", "commands", "INDEX.md"), "# Index pure 2\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "pure rules 2")
	c4 := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	selFile := filepath.Join(t.TempDir(), "sel.txt")
	skipFile := filepath.Join(t.TempDir(), "skip.txt")
	var stdout, stderr bytes.Buffer
	err := run([]string{
		"select-commits",
		"-repo", dir,
		"-base", baseSHA,
		"-head", "HEAD",
		"-selected-out", selFile,
		"-skipped-out", skipFile,
	}, &stdout, &stderr)
	testassert.NoErr(t, err)

	selected, err := readLineList(selFile)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, selected, []string{c1, c4})

	skipped, err := readLineList(skipFile)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, skipped, []string{c2})

	err = run([]string{"check-diff", "-worktree", dir, "-base", baseSHA}, &stdout, &stderr)
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "main.go")
	testassert.Contains(t, err.Error(), "docs/note.md")
}

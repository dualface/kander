package scripts

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
)

var (
	rulespackBinOnce sync.Once
	rulespackBinDir  string
	rulespackBinPath string
	rulespackBinErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if rulespackBinDir != "" {
		_ = os.RemoveAll(rulespackBinDir)
	}
	os.Exit(code)
}

func buildRulespackBin(t *testing.T) string {
	t.Helper()
	rulespackBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "kander-rulespack-testbin-*")
		if err != nil {
			rulespackBinErr = err
			return
		}
		rulespackBinDir = dir
		bin := filepath.Join(dir, "rulespack")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		cmd := exec.Command("go", "build", "-o", bin, "./rulespack")
		out, err := cmd.CombinedOutput()
		if err != nil {
			rulespackBinErr = fmt.Errorf("build scripts/rulespack: %w: %s", err, out)
			return
		}
		rulespackBinPath = bin
	})
	if rulespackBinErr != nil {
		t.Fatal(rulespackBinErr)
	}
	return rulespackBinPath
}

type rulesReleaseRig struct {
	root      string
	work      string
	origin    string
	tmpdir    string
	state     string
	log       string
	notes     string
	callerEnv []string
}

const fakeRulesGH = `#!/usr/bin/env bash
set -euo pipefail
state="$FAKE_STATE"
printf '%s\n' "$*" >>"$FAKE_LOG"
call="$1 ${2-}"
if [ "${FAKE_GH_FAIL-}" = "$call" ]; then
	printf 'simulated gh failure for %s\n' "$call" >&2
	exit 1
fi

option() {
	local want="$1"
	shift
	while [ $# -gt 0 ]; do
		if [ "$1" = "$want" ]; then
			printf '%s' "$2"
			return
		fi
		shift
	done
}

sha_file() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum <"$1" | awk '{print $1}'
	else
		shasum -a 256 <"$1" | awk '{print $1}'
	fi
}

case "$call" in
"auth status")
	exit 0
	;;
"release view")
	tag="$3"
	rel_file="$state/releases/$tag.state"
	[ -f "$rel_file" ] || { printf 'release not found\n' >&2; exit 1; }
	rel_state="$(cat "$rel_file")"
	is_draft=false
	if [ "$rel_state" = draft ]; then is_draft=true; fi
	assets_dir="$state/assets/$tag"
	printf '{"isDraft":%s,"assets":[' "$is_draft"
	first=1
	if [ -d "$assets_dir" ]; then
		for f in "$assets_dir"/*; do
			[ -e "$f" ] || continue
			name="$(basename "$f")"
			digest="sha256:$(sha_file "$f")"
			if [ -f "$state/digest-override/$name" ]; then
				digest="$(cat "$state/digest-override/$name")"
			fi
			if [ "$first" -eq 0 ]; then printf ','; fi
			first=0
			printf '{"name":"%s","digest":"%s"}' "$name" "$digest"
		done
	fi
	printf ']}\n'
	;;
"release upload")
	tag="$3"
	rel_file="$state/releases/$tag.state"
	[ -f "$rel_file" ] || exit 1
	assets_dir="$state/assets/$tag"
	mkdir -p "$assets_dir"
	shift 3
	while [ $# -gt 0 ]; do
		case "$1" in
		--repo) shift 2 ;;
		*)
			base="$(basename "$1")"
			[ ! -e "$assets_dir/$base" ] || { printf 'asset already exists\n' >&2; exit 1; }
			cp "$1" "$assets_dir/$base"
			if [ -n "${FAKE_CORRUPT_UPLOAD-}" ] && [ "$FAKE_CORRUPT_UPLOAD" = "$base" ]; then
				printf 'corrupted' >>"$assets_dir/$base"
			fi
			shift
			;;
		esac
	done
	;;
"release download")
	tag="$3"
	dir="$(option --dir "$@")"
	pattern="$(option --pattern "$@")"
	src="$state/assets/$tag/$pattern"
	[ -f "$src" ] || { printf 'asset not found\n' >&2; exit 1; }
	cp "$src" "$dir/$pattern"
	if [ -n "${FAKE_CORRUPT_DOWNLOAD-}" ] && [ "$FAKE_CORRUPT_DOWNLOAD" = "$pattern" ]; then
		printf 'corrupted' >>"$dir/$pattern"
	fi
	;;
*)
	printf 'unsupported fake gh call: %s\n' "$*" >&2
	exit 1
	;;
esac
`

func newRulesReleaseRig(t *testing.T, withRulespackPkg bool) *rulesReleaseRig {
	t.Helper()
	requireReleaseTools(t)
	bin := buildRulespackBin(t)
	root := t.TempDir()
	rig := &rulesReleaseRig{
		root:   root,
		work:   filepath.Join(root, "work"),
		origin: filepath.Join(root, "origin.git"),
		tmpdir: filepath.Join(root, "tmp"),
		state:  filepath.Join(root, "state"),
		log:    filepath.Join(root, "gh.log"),
		notes:  filepath.Join(root, "notes.md"),
	}
	fakebin := filepath.Join(root, "fakebin")
	for _, dir := range []string{rig.tmpdir, fakebin, filepath.Join(rig.state, "releases"), filepath.Join(rig.state, "assets"), filepath.Join(rig.state, "digest-override")} {
		testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	}
	ghPath := filepath.Join(fakebin, "gh")
	testassert.NoErr(t, os.WriteFile(ghPath, []byte(fakeRulesGH), 0o755))
	writeTestFile(t, rig.log, "")
	writeTestFile(t, rig.notes, "- Update workflow rules for leader patrol and checks.\n")

	rig.callerEnv = []string{
		"PATH=" + fakebin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + filepath.Join(root, "caller-home"),
		"TMPDIR=" + rig.tmpdir,
		"FAKE_LOG=" + rig.log,
		"FAKE_STATE=" + rig.state,
		"KANDER_RULESPACK_BIN=" + bin,
		"GH_TOKEN=super-secret-gh-token-value",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid",
	}

	rig.git(t, root, "init", "-q", "--bare", rig.origin)
	rig.git(t, root, "-C", rig.origin, "symbolic-ref", "HEAD", "refs/heads/main")
	rig.git(t, root, "clone", "-q", rig.origin, rig.work)
	rig.git(t, rig.work, "checkout", "-q", "-b", "main")

	rig.writeRepoFile(t, "go.mod", "module example.invalid/kander-rules-rig\n\ngo 1.25.0\n")
	if withRulespackPkg {
		rig.writeRepoFile(t, "internal/rulespack/placeholder.go", "package rulespack\n")
	}
	rig.writeRepoFile(t, "rules/embed.go", `package rules

import "embed"

//go:embed *.md snippets/commands/[a-z]*.md snippets/commands/INDEX.md
var content embed.FS

func ReadAgents() ([]byte, error) {
	return content.ReadFile("KANDER-AGENTS.md")
}
`)
	rig.writeRepoFile(t, "rules/rules_test.go", `package rules

import (
	"strings"
	"testing"
)

func TestAgentsNonEmpty(t *testing.T) {
	data, err := ReadAgents()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "REQUIRED_MARKER") {
		t.Fatalf("missing REQUIRED_MARKER")
	}
}
`)
	rig.writeRepoFile(t, "rules/KANDER-AGENTS.md", "# Kander Agents\nREQUIRED_MARKER\nline-a\nline-b\nline-c\nline-d\n")
	rig.writeRepoFile(t, "rules/snippets/commands/INDEX.md", "# Command Index\n")
	rig.writeRepoFile(t, "rules/snippets/commands/show.md", "# show\n")
	rig.writeRepoFile(t, "rules/snippets/commands/README.md", "# Unembedded README\n")
	rig.writeRepoFile(t, "docs/guide.md", "# Guide\n")
	rig.writeRepoFile(t, "main.go", "package main\n\nfunc main() {}\n")

	rig.git(t, rig.work, "add", ".")
	rig.git(t, rig.work, "commit", "-q", "-m", "release v2.1.0")
	rig.git(t, rig.work, "tag", "-a", "v2.1.0", "-m", "kander 2.1.0")
	rig.git(t, rig.work, "push", "-q", "origin", "main", "v2.1.0")
	rig.setReleaseState(t, "v2.1.0", "published")
	return rig
}

func (r *rulesReleaseRig) writeRepoFile(t *testing.T, rel, content string) {
	t.Helper()
	full := filepath.Join(r.work, filepath.FromSlash(rel))
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(full), 0o755))
	writeTestFile(t, full, content)
}

func (r *rulesReleaseRig) commitAndPush(t *testing.T, msg string) string {
	t.Helper()
	r.git(t, r.work, "add", "-A")
	r.git(t, r.work, "commit", "-q", "-m", msg)
	r.git(t, r.work, "push", "-q", "origin", "main")
	return strings.TrimSpace(r.git(t, r.work, "rev-parse", "HEAD"))
}

func (r *rulesReleaseRig) setReleaseState(t *testing.T, tag, state string) {
	t.Helper()
	writeTestFile(t, filepath.Join(r.state, "releases", tag+".state"), state)
}

func (r *rulesReleaseRig) git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = r.callerEnv
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func (r *rulesReleaseRig) run(t *testing.T, extraEnv []string, args ...string) (int, string, string) {
	t.Helper()
	scriptPath, err := filepath.Abs("release-rules.sh")
	testassert.NoErr(t, err)
	cmd := exec.Command("bash", append([]string{scriptPath}, args...)...)
	cmd.Dir = r.work
	cmd.Env = append(append([]string{}, r.callerEnv...), extraEnv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("run release-rules.sh: %v", err)
	}
	testassert.NotContains(t, stdout.String(), "super-secret-gh-token-value")
	testassert.NotContains(t, stderr.String(), "super-secret-gh-token-value")
	return cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

func (r *rulesReleaseRig) ghCalls(t *testing.T, prefix string) []string {
	t.Helper()
	var out []string
	for line := range strings.Lines(readTestFile(t, r.log)) {
		if strings.HasPrefix(line, prefix) {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

func (r *rulesReleaseRig) requireCleanWorktreesAndTmp(t *testing.T) {
	t.Helper()
	wtOut := r.git(t, r.work, "worktree", "list", "--porcelain")
	testassert.Eq(t, strings.Count(wtOut, "worktree "), 1, "leftover worktrees: %s", wtOut)
	entries, err := os.ReadDir(r.tmpdir)
	testassert.NoErr(t, err)
	for _, e := range entries {
		t.Errorf("leftover entry in TMPDIR: %s", e.Name())
	}
}

func TestReleaseRulesDryRunAndSelection(t *testing.T) {
	rig := newRulesReleaseRig(t, true)
	baseSHA := strings.TrimSpace(rig.git(t, rig.work, "rev-parse", "v2.1.0^{commit}"))

	rig.writeRepoFile(t, "rules/KANDER-AGENTS.md", "# Kander Agents\nREQUIRED_MARKER\nline-a-updated\nline-b\nline-c\nline-d\n")
	rig.writeRepoFile(t, "docs/guide.md", "# Guide updated\n")
	c1 := rig.commitAndPush(t, "docs(rules): update agents and docs")

	rig.writeRepoFile(t, "rules/snippets/commands/show.md", "# show mixed\n")
	rig.writeRepoFile(t, "main.go", "package main\n\nfunc main() { _ = 1 }\n")
	c2 := rig.commitAndPush(t, "feat: mixed code and rules")

	rig.writeRepoFile(t, "main.go", "package main\n\nfunc main() { _ = 2 }\n")
	rig.commitAndPush(t, "chore: pure code commit")

	rig.writeRepoFile(t, "rules/snippets/commands/next.md", "# next command\n")
	rig.writeRepoFile(t, "rules/snippets/commands/README.md", "# Updated unembedded README\n")
	c4 := rig.commitAndPush(t, "docs(rules): add next command and readme")

	outArchive := filepath.Join(t.TempDir(), "dryrun.tar.gz")
	code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--dry-run", "--output", outArchive)
	testassert.Eq(t, code, 0, "%s", stderr)
	testassert.Contains(t, stderr, "kander-rules-2.1.0-r1.tar.gz")
	testassert.Contains(t, stderr, c1[:8])
	testassert.Contains(t, stderr, c4[:8])
	testassert.Contains(t, stderr, c2[:8])
	testassert.Len(t, rig.ghCalls(t, "release upload"), 0)
	testassert.NotContains(t, rig.git(t, rig.work, "tag", "--list"), "rules-v2.1.0")
	rig.requireCleanWorktreesAndTmp(t)

	archiveBytes, err := os.ReadFile(outArchive)
	testassert.NoErr(t, err)
	sum := fmt.Sprintf("%x", sha256.Sum256(archiveBytes))
	pkg, err := rulespack.Parse(archiveBytes, sum)
	testassert.NoErr(t, err)
	testassert.Eq(t, pkg.Manifest.RulesVersion, "2.1.0")
	testassert.Eq(t, pkg.Manifest.MinKanderVersion, "2.1.0")
	testassert.Eq(t, pkg.Manifest.Revision, 1)
	testassert.Eq(t, pkg.Manifest.BaseCommit, baseSHA)
	testassert.DeepEq(t, pkg.Manifest.SourceCommits, []string{c1, c4})
	testassert.Eq(t, pkg.Manifest.Changelog, "- Update workflow rules for leader patrol and checks.")
	testassert.Eq(t, string(pkg.Files["snippets/commands/show.md"]), "# show\n")
	testassert.Eq(t, string(pkg.Files["snippets/commands/next.md"]), "# next command\n")
	_, hasUnembedded := pkg.Files["snippets/commands/README.md"]
	testassert.False(t, hasUnembedded)
}

func TestReleaseRulesConflictStops(t *testing.T) {
	rig := newRulesReleaseRig(t, true)

	rig.writeRepoFile(t, "rules/KANDER-AGENTS.md", "# Kander Agents\nREQUIRED_MARKER\nline-a\nline-b-from-code-commit\nline-c\nline-d\n")
	rig.writeRepoFile(t, "main.go", "package main\n\nfunc main() { _ = 1 }\n")
	rig.commitAndPush(t, "feat: code plus rules edit")

	rig.writeRepoFile(t, "rules/KANDER-AGENTS.md", "# Kander Agents\nREQUIRED_MARKER\nline-a\nline-b-from-code-commit-refined\nline-c\nline-d\n")
	conflictCommit := rig.commitAndPush(t, "docs(rules): depend on skipped commit")

	outArchive := filepath.Join(t.TempDir(), "should-not-exist.tar.gz")
	code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--dry-run", "--output", outArchive)
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, stderr, conflictCommit)
	testassert.Contains(t, stderr, "rules/KANDER-AGENTS.md")
	_, statErr := os.Stat(outArchive)
	testassert.True(t, errors.Is(statErr, os.ErrNotExist), "no archive should be produced")
	rig.requireCleanWorktreesAndTmp(t)
}

func TestReleaseRulesRejectsMissingBaseFileAndNonRulesMdDiff(t *testing.T) {
	t.Run("missing base embedded file", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		testassert.NoErr(t, os.Remove(filepath.Join(rig.work, "rules", "snippets", "commands", "show.md")))
		rig.commitAndPush(t, "docs(rules): delete show command rule")

		code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--dry-run", "--skip-tests")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "snippets/commands/show.md")
		rig.requireCleanWorktreesAndTmp(t)
	})

	t.Run("non-.md file under rules rejected by diff check", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		rig.writeRepoFile(t, "rules/extra.markdown", "# extra\n")
		rig.commitAndPush(t, "docs(rules): add .markdown file")

		code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--dry-run", "--skip-tests")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "rules/extra.markdown")
		rig.requireCleanWorktreesAndTmp(t)
	})
}

func TestReleaseRulesTestsAndSkipTestsGuard(t *testing.T) {
	rig := newRulesReleaseRig(t, true)
	rig.writeRepoFile(t, "rules/KANDER-AGENTS.md", "# broken agents without marker\n")
	rig.commitAndPush(t, "docs(rules): drop required marker")

	code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--skip-tests", "--yes")
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, stderr, "--skip-tests can only be used with --dry-run")

	code, _, stderr = rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--dry-run")
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, stderr, "go test -timeout 30m ./... failed")

	code, _, stderr = rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--dry-run", "--skip-tests")
	testassert.Eq(t, code, 0, "%s", stderr)
	testassert.Contains(t, stderr, "skipping go vet and go test")
	rig.requireCleanWorktreesAndTmp(t)
}

func TestReleaseRulesPreflightRejections(t *testing.T) {
	t.Run("missing or empty notes", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		code, _, stderr := rig.run(t, nil, "v2.1.0", "--dry-run")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "--notes is required")

		emptyNotes := filepath.Join(t.TempDir(), "empty.md")
		writeTestFile(t, emptyNotes, " \n\t\n")
		code, _, stderr = rig.run(t, nil, "v2.1.0", "--notes", emptyNotes, "--dry-run")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "empty")
	})

	t.Run("release missing or draft", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		testassert.NoErr(t, os.Remove(filepath.Join(rig.state, "releases", "v2.1.0.state")))
		code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--yes")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "does not exist")

		rig.setReleaseState(t, "v2.1.0", "draft")
		code, _, stderr = rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--yes")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "draft")
	})

	t.Run("tag without internal/rulespack rejected on publish but allowed on dry-run", func(t *testing.T) {
		rig := newRulesReleaseRig(t, false)
		code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--yes")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "internal/rulespack")

		code, _, stderr = rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--dry-run", "--skip-tests")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "real publishing would be rejected")
	})

	t.Run("dev tag rejected", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		code, _, stderr := rig.run(t, nil, "v2.1.0-1-gabcdef0", "--notes", rig.notes, "--dry-run")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "development")
	})

	t.Run("non-interactive without --yes rejected", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "interactive terminal")
		testassert.Len(t, rig.ghCalls(t, "release upload"), 0)
	})
}

func TestReleaseRulesInteractiveTTYConfirmation(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available for PTY test")
	}
	rig := newRulesReleaseRig(t, true)
	rig.writeRepoFile(t, "rules/KANDER-AGENTS.md", "# Kander Agents\nREQUIRED_MARKER\ntty-change\nline-b\nline-c\nline-d\n")
	rig.commitAndPush(t, "docs(rules): tty test change")

	scriptPath, err := filepath.Abs("release-rules.sh")
	testassert.NoErr(t, err)

	runPTY := func(reply string) (int, string) {
		py := `
import os, pty, select, subprocess, sys
master, slave = pty.openpty()
proc = subprocess.Popen(sys.argv[2:], stdin=slave, stdout=slave, stderr=slave, close_fds=True)
os.close(slave)
buf = bytearray()
sent = False
while True:
    r, _, _ = select.select([master], [], [], 0.2)
    if master in r:
        try:
            chunk = os.read(master, 4096)
        except OSError:
            break
        if not chunk:
            break
        buf.extend(chunk)
        if not sent and b"[y/N]" in buf:
            os.write(master, (sys.argv[1] + "\n").encode())
            sent = True
    elif proc.poll() is not None:
        break
os.close(master)
sys.stdout.buffer.write(buf)
sys.exit(proc.wait())
`
		cmd := exec.Command("python3", "-c", py, reply, "bash", scriptPath, "v2.1.0", "--notes", rig.notes)
		cmd.Dir = rig.work
		cmd.Env = rig.callerEnv
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if err != nil && !errors.As(err, &exitErr) {
			t.Fatalf("pty run: %v", err)
		}
		return cmd.ProcessState.ExitCode(), string(out)
	}

	code, out := runPTY("n")
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, out, "aborted by user")
	testassert.Len(t, rig.ghCalls(t, "release upload"), 0)

	code, out = runPTY("y")
	testassert.Eq(t, code, 0, "%s", out)
	testassert.Contains(t, out, "published kander-rules-2.1.0-r1.tar.gz")
	testassert.Contains(t, rig.git(t, rig.work, "ls-remote", "--tags", "origin"), "refs/tags/rules-v2.1.0-r1")
	rig.requireCleanWorktreesAndTmp(t)
}

func TestReleaseRulesPublishVerifyAndRevisionIncrement(t *testing.T) {
	rig := newRulesReleaseRig(t, true)
	rig.writeRepoFile(t, "rules/KANDER-AGENTS.md", "# Kander Agents\nREQUIRED_MARKER\nupdated-r1\nline-b\nline-c\nline-d\n")
	c1 := rig.commitAndPush(t, "docs(rules): update for r1")

	code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--yes")
	testassert.Eq(t, code, 0, "%s", stderr)
	testassert.Contains(t, stderr, "published kander-rules-2.1.0-r1.tar.gz")
	testassert.Len(t, rig.ghCalls(t, "release upload"), 1)
	testassert.Len(t, rig.ghCalls(t, "release download"), 1)

	uploaded := filepath.Join(rig.state, "assets", "v2.1.0", "kander-rules-2.1.0-r1.tar.gz")
	uploadedSHA := fileSHA(t, uploaded)
	tagBody := rig.git(t, rig.work, "-C", rig.origin, "for-each-ref", "--format=%(contents)", "refs/tags/rules-v2.1.0-r1")
	testassert.Contains(t, tagBody, c1)
	testassert.Contains(t, tagBody, "package_sha256: "+uploadedSHA)

	rig.git(t, rig.work, "tag", "-a", "rules-v2.1.0-r3", "-m", "manual higher tag", "v2.1.0")
	rig.git(t, rig.work, "push", "-q", "origin", "rules-v2.1.0-r3")
	code, _, stderr = rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--yes")
	testassert.Eq(t, code, 0, "%s", stderr)
	testassert.Contains(t, stderr, "published kander-rules-2.1.0-r4.tar.gz")
	testassert.Contains(t, rig.git(t, rig.work, "ls-remote", "--tags", "origin"), "refs/tags/rules-v2.1.0-r4")
	rig.requireCleanWorktreesAndTmp(t)
}

func TestReleaseRulesCorruptedDownloadOrDigestStopsBeforeTag(t *testing.T) {
	t.Run("corrupted re-downloaded bytes rejected", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		code, _, stderr := rig.run(t, []string{"FAKE_CORRUPT_DOWNLOAD=kander-rules-2.1.0-r1.tar.gz"}, "v2.1.0", "--notes", rig.notes, "--yes")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "differs from local archive")
		testassert.NotContains(t, rig.git(t, rig.work, "ls-remote", "--tags", "origin"), "rules-v2.1.0-r1")
		rig.requireCleanWorktreesAndTmp(t)
	})

	t.Run("mismatched API digest rejected", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		writeTestFile(t, filepath.Join(rig.state, "digest-override", "kander-rules-2.1.0-r1.tar.gz"), "sha256:"+strings.Repeat("0", 64))
		code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--yes")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "API digest")
		testassert.NotContains(t, rig.git(t, rig.work, "ls-remote", "--tags", "origin"), "rules-v2.1.0-r1")
		rig.requireCleanWorktreesAndTmp(t)
	})
}

func TestReleaseRulesInterruptionRecovery(t *testing.T) {
	t.Run("matching untagged asset pushes tag without new revision", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		rig.writeRepoFile(t, "rules/KANDER-AGENTS.md", "# Kander Agents\nREQUIRED_MARKER\nrecover-r1\nline-b\nline-c\nline-d\n")
		c1 := rig.commitAndPush(t, "docs(rules): r1 change")

		hookPath := filepath.Join(rig.origin, "hooks", "pre-receive")
		testassert.NoErr(t, os.WriteFile(hookPath, []byte("#!/usr/bin/env bash\nexit 1\n"), 0o755))

		code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--yes")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "pushing tag rules-v2.1.0-r1 failed")
		testassert.Contains(t, stderr, "Rerun:")
		testassert.NotContains(t, rig.git(t, rig.work, "ls-remote", "--tags", "origin"), "rules-v2.1.0-r1")
		testassert.NoErr(t, os.Remove(hookPath))

		rig.writeRepoFile(t, "rules/KANDER-AGENTS.md", "# Kander Agents\nREQUIRED_MARKER\nlater-main-change\nline-b\nline-c\nline-d\n")
		rig.commitAndPush(t, "docs(rules): later commit after interruption")

		uploadsBefore := len(rig.ghCalls(t, "release upload"))
		code, _, stderr = rig.run(t, nil, "v2.1.0", "--notes", rig.notes)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "recovered and pushed tag rules-v2.1.0-r1")
		testassert.Len(t, rig.ghCalls(t, "release upload"), uploadsBefore)
		testassert.Contains(t, rig.git(t, rig.work, "ls-remote", "--tags", "origin"), "refs/tags/rules-v2.1.0-r1")
		testassert.NotContains(t, rig.git(t, rig.work, "ls-remote", "--tags", "origin"), "rules-v2.1.0-r2")
		tagBody := rig.git(t, rig.work, "-C", rig.origin, "for-each-ref", "--format=%(contents)", "refs/tags/rules-v2.1.0-r1")
		testassert.Contains(t, tagBody, c1)
		rig.requireCleanWorktreesAndTmp(t)
	})

	t.Run("tampered untagged asset stops without pushing tag", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		baseSHA := strings.TrimSpace(rig.git(t, rig.work, "rev-parse", "v2.1.0^{commit}"))
		tampered, _, err := rulespack.Pack(rulespack.Manifest{
			Schema:           1,
			RulesVersion:     "2.1.0",
			Revision:         1,
			MinKanderVersion: "2.1.0",
			CreatedAt:        "2026-12-31T00:00:00Z",
			BaseCommit:       baseSHA,
			SourceCommits:    []string{},
			Changelog:        "tampered",
		}, map[string][]byte{
			"KANDER-AGENTS.md":           []byte("# TAMPERED CONTENT\n"),
			"snippets/commands/INDEX.md": []byte("# Command Index\n"),
			"snippets/commands/show.md":  []byte("# show\n"),
		})
		testassert.NoErr(t, err)
		assetDir := filepath.Join(rig.state, "assets", "v2.1.0")
		testassert.NoErr(t, os.MkdirAll(assetDir, 0o755))
		testassert.NoErr(t, os.WriteFile(filepath.Join(assetDir, "kander-rules-2.1.0-r1.tar.gz"), tampered, 0o600))

		code, _, stderr := rig.run(t, nil, "v2.1.0", "--notes", rig.notes, "--yes")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "KANDER-AGENTS.md")
		testassert.NotContains(t, rig.git(t, rig.work, "ls-remote", "--tags", "origin"), "rules-v2.1.0")
		rig.requireCleanWorktreesAndTmp(t)
	})
}

func TestReleaseRulesIOFailures(t *testing.T) {
	t.Run("upload failure", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		code, _, stderr := rig.run(t, []string{"FAKE_GH_FAIL=release upload"}, "v2.1.0", "--notes", rig.notes, "--yes")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "upload of kander-rules-2.1.0-r1.tar.gz")
		testassert.Contains(t, stderr, "rerun:")
		testassert.NotContains(t, rig.git(t, rig.work, "ls-remote", "--tags", "origin"), "rules-v2.1.0")
	})

	t.Run("download failure", func(t *testing.T) {
		rig := newRulesReleaseRig(t, true)
		code, _, stderr := rig.run(t, []string{"FAKE_GH_FAIL=release download"}, "v2.1.0", "--notes", rig.notes, "--yes")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "re-downloading it failed")
		testassert.Contains(t, stderr, "Rerun:")
		testassert.NotContains(t, rig.git(t, rig.work, "ls-remote", "--tags", "origin"), "rules-v2.1.0")
	})
}

func TestReleaseAncestorCheckForRulesTags(t *testing.T) {
	requireReleaseTools(t)

	t.Run("rejects when rules tag source_commit is not ancestor", func(t *testing.T) {
		t.Parallel()
		rig := newGateRig(t)
		mainHead := rig.head(t)
		rig.git(t, rig.work, "checkout", "-q", "-b", "side-rules")
		writeTestFile(t, filepath.Join(rig.work, "rule-fix.md"), "fix\n")
		rig.git(t, rig.work, "add", "rule-fix.md")
		rig.git(t, rig.work, "commit", "-q", "-m", "unmerged rules fix")
		orphanSHA := rig.head(t)
		rig.git(t, rig.work, "checkout", "-q", "main")
		tagMsg := fmt.Sprintf("kander rules 1.9.0-r1\n\nsource_commits:\n- %s\n", orphanSHA)
		rig.git(t, rig.work, "tag", "-a", "rules-v1.9.0-r1", "-m", tagMsg, mainHead)
		rig.git(t, rig.work, "push", "-q", "origin", "rules-v1.9.0-r1")

		for _, extraArgs := range [][]string{{gateVersion}, {"--no-test", gateVersion}} {
			code, stderr := rig.release(t, nil, extraArgs...)
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, "rules-v1.9.0-r1")
			testassert.Contains(t, stderr, orphanSHA)
			testassert.Contains(t, stderr, "no tag was created")
			testassert.NotContains(t, rig.originTags(t), "refs/tags/"+gateVersion)
		}
		rig.requireNoLeftovers(t)
	})

	t.Run("passes when all rules tag source_commits are ancestors", func(t *testing.T) {
		t.Parallel()
		rig := newGateRig(t)
		mainHead := rig.head(t)
		tagMsg := fmt.Sprintf("kander rules 1.9.0-r1\n\nsource_commits:\n- %s\n", mainHead)
		rig.git(t, rig.work, "tag", "-a", "rules-v1.9.0-r1", "-m", tagMsg, mainHead)
		rig.git(t, rig.work, "push", "-q", "origin", "rules-v1.9.0-r1")

		code, stderr := rig.release(t, nil, gateVersion)
		testassert.Eq(t, code, 0, "%s", stderr)
		rig.requireSignedRelease(t)
		rig.requireNoLeftovers(t)
	})
}

func TestMakeAndWindowsBuildIgnoreRulesTags(t *testing.T) {
	makefilePath, err := filepath.Abs(filepath.Join("..", "Makefile"))
	testassert.NoErr(t, err)
	makefileText := readTestFile(t, makefilePath)
	testassert.Contains(t, makefileText, "git describe --tags --match 'v*'")
	testassert.Contains(t, makefileText, "git describe --tags --match 'v*' --always")

	winCmdPath, err := filepath.Abs(filepath.Join("..", "make-windows.cmd"))
	testassert.NoErr(t, err)
	winCmdText := readTestFile(t, winCmdPath)
	testassert.Contains(t, winCmdText, `git describe --tags --match "v*" >nul 2>nul`)
	testassert.Contains(t, winCmdText, `git describe --tags --match "v*" --always 2^>nul`)
	testassert.NotContains(t, winCmdText, "--match 'v*'")

	runGitCmd := func(dir string, args ...string) (int, string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid",
		)
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if err != nil && !errors.As(err, &exitErr) {
			t.Fatalf("git %s: %v", strings.Join(args, " "), err)
		}
		return cmd.ProcessState.ExitCode(), strings.TrimSpace(string(out))
	}

	makeVersion := func(dir string) string {
		if _, err := exec.LookPath("make"); err != nil {
			t.Skip("make not available")
		}
		wrapper := filepath.Join(t.TempDir(), "probe.mk")
		writeTestFile(t, wrapper, fmt.Sprintf("include %s\nprint-version:\n\t@printf '%%s' \"$(VERSION)\"\n", makefilePath))
		cmd := exec.Command("make", "-s", "-f", wrapper, "print-version")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("make print-version: %v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}

	t.Run("prefers v* tag over rules-* tag on HEAD", func(t *testing.T) {
		dir := t.TempDir()
		code, out := runGitCmd(dir, "init", "-q", "-b", "main")
		testassert.Eq(t, code, 0, "%s", out)
		writeTestFile(t, filepath.Join(dir, "a.txt"), "1\n")
		code, out = runGitCmd(dir, "add", ".")
		testassert.Eq(t, code, 0, "%s", out)
		code, out = runGitCmd(dir, "commit", "-q", "-m", "v2.0.8")
		testassert.Eq(t, code, 0, "%s", out)
		code, out = runGitCmd(dir, "tag", "-a", "v2.0.8", "-m", "kander 2.0.8")
		testassert.Eq(t, code, 0, "%s", out)

		writeTestFile(t, filepath.Join(dir, "a.txt"), "2\n")
		code, out = runGitCmd(dir, "add", ".")
		testassert.Eq(t, code, 0, "%s", out)
		code, out = runGitCmd(dir, "commit", "-q", "-m", "rules r1")
		testassert.Eq(t, code, 0, "%s", out)
		code, out = runGitCmd(dir, "tag", "-a", "rules-v2.0.8-r1", "-m", "rules r1")
		testassert.Eq(t, code, 0, "%s", out)

		code, described := runGitCmd(dir, "describe", "--tags", "--match", "v*", "--always")
		testassert.Eq(t, code, 0, "%s", described)
		testassert.True(t, strings.HasPrefix(described, "v2.0.8-1-g"), "got %q", described)
		testassert.NotContains(t, described, "rules-")

		if runtime.GOOS != "windows" {
			got := makeVersion(dir)
			testassert.Eq(t, got, described)
		}
	})

	t.Run("falls back to dev when only rules-* tag exists", func(t *testing.T) {
		dir := t.TempDir()
		code, out := runGitCmd(dir, "init", "-q", "-b", "main")
		testassert.Eq(t, code, 0, "%s", out)
		writeTestFile(t, filepath.Join(dir, "a.txt"), "1\n")
		code, out = runGitCmd(dir, "add", ".")
		testassert.Eq(t, code, 0, "%s", out)
		code, out = runGitCmd(dir, "commit", "-q", "-m", "rules only")
		testassert.Eq(t, code, 0, "%s", out)
		code, out = runGitCmd(dir, "tag", "-a", "rules-v2.0.8-r1", "-m", "rules r1")
		testassert.Eq(t, code, 0, "%s", out)

		code, _ = runGitCmd(dir, "describe", "--tags", "--match", "v*")
		testassert.NotEq(t, code, 0)

		if runtime.GOOS != "windows" {
			testassert.Eq(t, makeVersion(dir), "dev")
		}
	})
}

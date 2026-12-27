package scripts

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func runReleaseOutput(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	script, err := filepath.Abs("release.sh")
	if err != nil {
		t.Fatalf("resolve release.sh: %v", err)
	}
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, stdout.String(), stderr.String()
	case errors.As(err, &exitErr):
		return exitErr.ExitCode(), stdout.String(), stderr.String()
	default:
		t.Fatalf("run release.sh: %v", err)
		return 0, "", ""
	}
}

func runRelease(t *testing.T, dir string, args ...string) (int, string) {
	t.Helper()
	code, _, stderr := runReleaseOutput(t, dir, args...)
	return code, stderr
}

func newWorkTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return dir
}

func expectedFormula(className, version string, withConflicts bool) string {
	bare := strings.TrimPrefix(version, "v")
	conflictLine := ""
	if withConflicts {
		conflictLine = "  conflicts_with \"kander\", because: \"both install a kander executable\"\n"
	}
	return fmt.Sprintf(`class %s < Formula
  desc "Kanban orchestration for multiple AI agents"
  homepage "https://github.com/dualface/kander"
  version "%s"
  license "MIT"
%s
  on_macos do
    on_arm do
      url "https://github.com/dualface/kander/releases/download/%s/kander-darwin-arm64.tar.gz"
      sha256 "1111111111111111111111111111111111111111111111111111111111111111"
    end
    on_intel do
      url "https://github.com/dualface/kander/releases/download/%s/kander-darwin-amd64.tar.gz"
      sha256 "2222222222222222222222222222222222222222222222222222222222222222"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/dualface/kander/releases/download/%s/kander-linux-arm64.tar.gz"
      sha256 "3333333333333333333333333333333333333333333333333333333333333333"
    end
    on_intel do
      url "https://github.com/dualface/kander/releases/download/%s/kander-linux-amd64.tar.gz"
      sha256 "4444444444444444444444444444444444444444444444444444444444444444"
    end
  end

  def install
    if OS.mac?
      prefix.install "Kander.app"
      bin.install_symlink prefix/"Kander.app/Contents/MacOS/kander"
    else
      bin.install "kander"
    end
  end

  test do
    assert_equal "kander %s", shell_output("#{bin}/kander version").strip
  end
end
`, className, bare, conflictLine, version, version, version, version, bare)
}

func TestReleaseSkipTapExitStatus(t *testing.T) {
	requireReleaseTools(t)

	t.Run("success exits 0", func(t *testing.T) {
		dir := newWorkTree(t)
		checksums := filepath.Join(t.TempDir(), "checksums.txt")
		testassert.NoErr(t, os.WriteFile(checksums, nil, 0o600))
		code, stderr := runRelease(t, dir, "--skip-tap", "--checksums", checksums, "v2.0.0")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "skipping the Homebrew tap update")
	})

	t.Run("missing checksums file fails", func(t *testing.T) {
		dir := newWorkTree(t)
		missing := filepath.Join(t.TempDir(), "missing.txt")
		code, stderr := runRelease(t, dir, "--skip-tap", "--checksums", missing, "v2.0.0")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "no such checksums file")
	})
}

const sampleChecksums = "1111111111111111111111111111111111111111111111111111111111111111  kander-darwin-arm64.tar.gz\n" +
	"2222222222222222222222222222222222222222222222222222222222222222  kander-darwin-amd64.tar.gz\n" +
	"3333333333333333333333333333333333333333333333333333333333333333  kander-linux-arm64.tar.gz\n" +
	"4444444444444444444444444444444444444444444444444444444444444444  kander-linux-amd64.tar.gz\n"

func TestReleaseDryRunFormula(t *testing.T) {
	requireReleaseTools(t)

	checksums := filepath.Join(t.TempDir(), "checksums.txt")
	testassert.NoErr(t, os.WriteFile(checksums, []byte(sampleChecksums), 0o600))

	t.Run("stable release renders both formulas byte-for-byte", func(t *testing.T) {
		dir := newWorkTree(t)
		code, stdout, stderr := runReleaseOutput(t, dir, "--checksums", checksums, "v2.0.0")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "Formula/kander.rb: render 2.0.0")
		testassert.Contains(t, stderr, "Formula/kander-beta.rb: render 2.0.0")
		want := "----- Formula/kander.rb -----\n" +
			expectedFormula("Kander", "v2.0.0", false) +
			"\n----- Formula/kander-beta.rb -----\n" +
			expectedFormula("KanderBeta", "v2.0.0", true)
		testassert.Eq(t, stdout, want)
	})

	t.Run("prerelease skips stable and renders Formula/kander-beta.rb", func(t *testing.T) {
		dir := newWorkTree(t)
		code, stdout, stderr := runReleaseOutput(t, dir, "--checksums", checksums, "v2.0.0-beta.4")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "Formula/kander.rb: skipped: prerelease only updates Formula/kander-beta.rb")
		testassert.Contains(t, stderr, "Formula/kander-beta.rb: render 2.0.0-beta.4")
		testassert.NotContains(t, stderr, retiredPrereleaseNote)
		want := "----- Formula/kander-beta.rb -----\n" + expectedFormula("KanderBeta", "v2.0.0-beta.4", true)
		testassert.Eq(t, stdout, want)
	})

	t.Run("offline tap-dir skips leading beta and leaves directory untouched", func(t *testing.T) {
		dir := newWorkTree(t)
		tapDir := filepath.Join(t.TempDir(), "tap")
		testassert.NoErr(t, os.MkdirAll(filepath.Join(tapDir, "Formula"), 0o755))
		stableBefore := "class Kander < Formula\n  version \"2.0.3\"\nend\n"
		betaBefore := "class KanderBeta < Formula\n  version \"2.1.0-beta.1\"\nend\n"
		writeTestFile(t, filepath.Join(tapDir, "Formula", "kander.rb"), stableBefore)
		writeTestFile(t, filepath.Join(tapDir, "Formula", "kander-beta.rb"), betaBefore)

		code, stdout, stderr := runReleaseOutput(t, dir, "--checksums", checksums, "--tap-dir", tapDir, "v2.0.4")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "Formula/kander.rb: update 2.0.3 -> 2.0.4")
		testassert.Contains(t, stderr, "Formula/kander-beta.rb: skipped: existing version 2.1.0-beta.1 is ahead of 2.0.4")
		want := "----- Formula/kander.rb -----\n" + expectedFormula("Kander", "v2.0.4", false)
		testassert.Eq(t, stdout, want)
		testassert.Eq(t, readTestFile(t, filepath.Join(tapDir, "Formula", "kander.rb")), stableBefore)
		testassert.Eq(t, readTestFile(t, filepath.Join(tapDir, "Formula", "kander-beta.rb")), betaBefore)
	})

	t.Run("offline tap-dir skips both when older tag is replayed", func(t *testing.T) {
		dir := newWorkTree(t)
		tapDir := filepath.Join(t.TempDir(), "tap")
		testassert.NoErr(t, os.MkdirAll(filepath.Join(tapDir, "Formula"), 0o755))
		writeTestFile(t, filepath.Join(tapDir, "Formula", "kander.rb"), "class Kander < Formula\n  version \"2.1.0\"\nend\n")
		writeTestFile(t, filepath.Join(tapDir, "Formula", "kander-beta.rb"), "class KanderBeta < Formula\n  version \"2.1.0\"\nend\n")

		code, stdout, stderr := runReleaseOutput(t, dir, "--checksums", checksums, "--tap-dir", tapDir, "v2.0.3")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "Formula/kander.rb: skipped: existing version 2.1.0 is ahead of 2.0.3")
		testassert.Contains(t, stderr, "Formula/kander-beta.rb: skipped: existing version 2.1.0 is ahead of 2.0.3")
		testassert.Eq(t, stdout, "")
	})

	t.Run("tap-dir requires dry-run", func(t *testing.T) {
		dir := newWorkTree(t)
		code, stderr := runRelease(t, dir, "--tap-dir", t.TempDir(), "v2.0.0")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "--tap-dir needs --dry-run")
	})
}

func TestReleaseGate(t *testing.T) {
	requireReleaseTools(t)

	for _, tc := range []struct {
		name string
		runs string
		run  string
	}{
		{name: "a successful run on the commit tags", runs: gatePassed, run: "101"},
		{name: "a success after a failure on the commit tags", runs: "100\t@HEAD@\tcompleted\tfailure\n102\t@HEAD@\tcompleted\tsuccess", run: "102"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newGateRig(t)
			code, stderr := rig.release(t, []string{"FAKE_GATE_RUNS=" + tc.runs}, gateVersion)
			testassert.Eq(t, code, 0, "%s", stderr)
			calls := rig.gateCalls(t)
			want := "--repo dualface/kander --workflow release-gate.yml --commit " + rig.head(t)
			if len(calls) != 1 || !strings.Contains(calls[0], want) {
				t.Errorf("gh run list calls = %q, want one with %q", calls, want)
			}
			testassert.Contains(t, stderr, "release gate passed: https://github.com/dualface/kander/actions/runs/"+tc.run+"\n")
			testassert.Eq(t, rig.localTags(t), gateVersion)
			testassert.Contains(t, rig.originTags(t), "refs/tags/"+gateVersion)
			rig.requireNoLeftovers(t)
		})
	}

	for _, tc := range []struct {
		name   string
		env    []string
		notice string
	}{
		{name: "no run", env: []string{"FAKE_GATE_RUNS="}, notice: "no successful release-gate.yml run on"},
		{name: "a failed run", env: []string{"FAKE_GATE_RUNS=101\t@HEAD@\tcompleted\tfailure"}, notice: "no successful release-gate.yml run on"},
		{name: "a cancelled run", env: []string{"FAKE_GATE_RUNS=101\t@HEAD@\tcompleted\tcancelled"}, notice: "no successful release-gate.yml run on"},
		{name: "an unfinished run", env: []string{"FAKE_GATE_RUNS=101\t@HEAD@\tin_progress\t"}, notice: "no successful release-gate.yml run on"},
		{name: "a success on another commit", env: []string{"FAKE_GATE_RUNS=101\t0123456789abcdef0123456789abcdef01234567\tcompleted\tsuccess"}, notice: "no successful release-gate.yml run on"},
		{name: "a failed query", env: []string{"FAKE_GH_FAIL=run list"}, notice: "could not query the release gate runs of"},
	} {
		t.Run(tc.name+" stops before the tag", func(t *testing.T) {
			rig := newGateRig(t)
			code, stderr := rig.release(t, tc.env, gateVersion)
			testassert.NotEq(t, code, 0)
			for _, want := range []string{tc.notice, "no tag was created", "gh workflow run release-gate.yml --repo dualface/kander --ref main"} {
				testassert.Contains(t, stderr, want)
			}
			testassert.Eq(t, rig.localTags(t), "")
			testassert.Eq(t, rig.originTags(t), "")
			rig.requireNoLeftovers(t)
		})
	}

	t.Run("no-test skips the check and still tags", func(t *testing.T) {
		rig := newGateRig(t)
		code, stderr := rig.release(t, []string{"FAKE_GATE_RUNS="}, "--no-test", gateVersion)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Len(t, rig.gateCalls(t), 0)
		testassert.Contains(t, stderr, "skipping the release gate check (--no-test)")
		testassert.Eq(t, rig.localTags(t), gateVersion)
		rig.requireNoLeftovers(t)
	})
}

func TestReleaseVersionChannels(t *testing.T) {
	requireReleaseTools(t)

	t.Run("versions outside 2.x are rejected", func(t *testing.T) {
		rig := newGateRig(t)
		for _, bad := range []string{"v1.6.4", "v3.0.0", "v2.0.0-dev", "v2.0.0-beta", "v2.0.0-beta.01", "v2.0.0-preview.1", "2.0.0", "v2.0.0-beta.1\n", "v2.0.0\nv2.0.0"} {
			code, stderr := rig.run(t, nil, bad)
			if code == 0 || !strings.Contains(stderr, "version must look like v2.0.0 or v2.0.0-beta.1") {
				t.Errorf("%s: exit code = %d; stderr:\n%s", bad, code, stderr)
			}
		}
		testassert.Eq(t, rig.originTags(t), "")
	})

	for _, tc := range []struct {
		name    string
		branch  string
		version string
	}{
		{"stable on v2 rejected", "v2", gateVersion},
		{"prerelease on v2 rejected", "v2", gatePrerelease},
		{"prerelease on develop rejected", "develop", gatePrerelease},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newGateRigOn(t, tc.branch, tc.version)
			code, stderr := rig.run(t, nil, "--no-test", tc.version)
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, "releases are cut from main, current branch is "+tc.branch)
			testassert.Eq(t, rig.originTags(t), "")
		})
	}

	for _, tc := range []struct {
		name    string
		version string
	}{
		{"stable changelog error points at main", gateVersion},
		{"prerelease changelog error points at main", gatePrerelease},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newGateRigOn(t, "main", "v2.0.0-beta.0")
			code, stderr := rig.run(t, nil, "--no-test", tc.version)
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, "commit it on main, and push main")
			testassert.NotContains(t, stderr, "develop")
			testassert.NotContains(t, stderr, "on v2")
		})
	}

	t.Run("prerelease on main with --skip-tap tags and skips the tap", func(t *testing.T) {
		rig := newGateRigOn(t, "main", gatePrerelease)
		beforeTap := rig.tapHead(t)
		code, stderr := rig.run(t, nil, "--skip-tap", gatePrerelease)
		testassert.Eq(t, code, 0, "%s", stderr)
		calls := rig.gateCalls(t)
		if len(calls) != 1 || !strings.Contains(calls[0], "--commit "+rig.head(t)) {
			t.Errorf("gh run list calls = %q, want one for the commit to tag", calls)
		}
		testassert.Contains(t, stderr, tapSkippedFlagNotice)
		testassert.NotContains(t, stderr, retiredPrereleaseNote)
		testassert.NotContains(t, stderr, tapChecksumsStep)
		testassert.Eq(t, rig.localTags(t), gatePrerelease)
		testassert.Contains(t, rig.originTags(t), "refs/tags/"+gatePrerelease)
		testassert.Eq(t, rig.tapHead(t), beforeTap)
		rig.requireNoLeftovers(t)
	})

	t.Run("prerelease on main tags and creates missing Formula/kander-beta.rb", func(t *testing.T) {
		rig := newGateRigOn(t, "main", gatePrerelease)
		if _, ok := rig.tapFile(t, "Formula/kander-beta.rb"); ok {
			t.Fatal("fixture tap must start without Formula/kander-beta.rb")
		}
		code, stderr := rig.run(t, nil, gatePrerelease)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.NotContains(t, stderr, retiredPrereleaseNote)
		for _, want := range []string{
			"pushed kander-beta 2.0.0-beta.1 to dualface/homebrew-tap",
			"Formula/kander-beta.rb",
			"brew install dualface/tap/kander-beta",
		} {
			testassert.Contains(t, stderr, want)
		}
		testassert.Eq(t, rig.tapSubject(t), "kander-beta 2.0.0-beta.1")
		beta, ok := rig.tapFile(t, "Formula/kander-beta.rb")
		testassert.True(t, ok, "Formula/kander-beta.rb was not committed to tap")
		for _, want := range []string{
			"class KanderBeta < Formula",
			`version "2.0.0-beta.1"`,
			`conflicts_with "kander", because: "both install a kander executable"`,
			`prefix.install "Kander.app"`,
			`bin.install_symlink prefix/"Kander.app/Contents/MacOS/kander"`,
		} {
			testassert.Contains(t, beta, want)
		}
		stable, ok := rig.tapFile(t, "Formula/kander.rb")
		testassert.True(t, ok)
		testassert.Eq(t, stable, initialStableFormula)
		testassert.Contains(t, rig.originTags(t), "refs/tags/"+gatePrerelease)
		rig.requireNoLeftovers(t)
	})

	t.Run("stable on main updates both kander and missing kander-beta in one commit", func(t *testing.T) {
		rig := newGateRigOn(t, "main", gateVersion)
		testassert.Eq(t, rig.tapCommitCount(t), "1")
		code, stderr := rig.run(t, nil, gateVersion)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Eq(t, rig.tapSubject(t), "kander, kander-beta 2.0.0")
		testassert.Eq(t, rig.tapCommitCount(t), "2")
		testassert.Contains(t, stderr, "pushed kander, kander-beta 2.0.0 to dualface/homebrew-tap")

		stable, ok := rig.tapFile(t, "Formula/kander.rb")
		testassert.True(t, ok)
		beta, ok := rig.tapFile(t, "Formula/kander-beta.rb")
		testassert.True(t, ok)
		testassert.Contains(t, stable, "class Kander < Formula")
		testassert.NotContains(t, stable, "conflicts_with")
		testassert.Contains(t, beta, "class KanderBeta < Formula")
		testassert.Contains(t, beta, `conflicts_with "kander", because: "both install a kander executable"`)
		for _, body := range []string{stable, beta} {
			testassert.Contains(t, body, `version "2.0.0"`)
			testassert.Contains(t, body, `prefix.install "Kander.app"`)
			testassert.Contains(t, body, `bin.install_symlink prefix/"Kander.app/Contents/MacOS/kander"`)
			for _, target := range []string{"darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64"} {
				name := "kander-" + target + ".tar.gz"
				testassert.Contains(t, body, `url "https://github.com/dualface/kander/releases/download/v2.0.0/`+name+`"`)
				testassert.Contains(t, body, `sha256 "`+fileSHA(t, filepath.Join(rig.state, "assets", name))+`"`)
			}
		}
		rig.requireNoLeftovers(t)
	})
}

func TestReleaseDualChannelVersionMatrix(t *testing.T) {
	requireReleaseTools(t)

	rig := newGateRig(t)
	rig.publishUnsigned(t)
	rig.tapCommitFiles(t, map[string]string{
		"Formula/kander.rb": "class Kander < Formula\n  version \"2.0.2\"\nend\n",
	}, "kander 2.0.2")

	sync := func(tag string) (string, string, string) {
		t.Helper()
		code, stderr := rig.run(t, nil, "--skip-tag", tag)
		testassert.Eq(t, code, 0, "%s: %s", tag, stderr)
		stable, ok := rig.tapFile(t, "Formula/kander.rb")
		testassert.True(t, ok, "missing Formula/kander.rb after %s", tag)
		beta, ok := rig.tapFile(t, "Formula/kander-beta.rb")
		testassert.True(t, ok, "missing Formula/kander-beta.rb after %s", tag)
		return stderr, stable, beta
	}

	stderr, stable, beta := sync("v2.0.3")
	testassert.Eq(t, rig.tapSubject(t), "kander, kander-beta 2.0.3")
	testassert.Contains(t, stderr, "Formula/kander.rb: update 2.0.2 -> 2.0.3")
	testassert.Contains(t, stderr, "Formula/kander-beta.rb: create 2.0.3")
	testassert.Contains(t, stable, `version "2.0.3"`)
	testassert.Contains(t, beta, `version "2.0.3"`)
	testassert.Contains(t, beta, `conflicts_with "kander"`)

	stderr, stable, beta = sync("v2.1.0-beta.1")
	testassert.Eq(t, rig.tapSubject(t), "kander-beta 2.1.0-beta.1")
	testassert.Contains(t, stderr, "Formula/kander.rb: skipped: prerelease only updates Formula/kander-beta.rb")
	testassert.Contains(t, stderr, "Formula/kander-beta.rb: update 2.0.3 -> 2.1.0-beta.1")
	testassert.Contains(t, stable, `version "2.0.3"`)
	testassert.Contains(t, beta, `version "2.1.0-beta.1"`)

	betaBefore204 := beta
	stderr, stable, beta = sync("v2.0.4")
	testassert.Eq(t, rig.tapSubject(t), "kander 2.0.4")
	testassert.Contains(t, stderr, "Formula/kander.rb: update 2.0.3 -> 2.0.4")
	testassert.Contains(t, stderr, "Formula/kander-beta.rb: skipped: existing version 2.1.0-beta.1 is ahead of 2.0.4")
	testassert.Contains(t, stable, `version "2.0.4"`)
	testassert.Eq(t, beta, betaBefore204)

	stableAt204 := stable
	for _, nextBeta := range []struct{ tag, prev string }{
		{"v2.1.0-beta.2", "2.1.0-beta.1"},
		{"v2.1.0-beta.10", "2.1.0-beta.2"},
		{"v2.1.0-rc.1", "2.1.0-beta.10"},
	} {
		stderr, stable, beta = sync(nextBeta.tag)
		bare := strings.TrimPrefix(nextBeta.tag, "v")
		testassert.Eq(t, rig.tapSubject(t), "kander-beta "+bare)
		testassert.Contains(t, stderr, "Formula/kander-beta.rb: update "+nextBeta.prev+" -> "+bare)
		testassert.Eq(t, stable, stableAt204)
		testassert.Contains(t, beta, `version "`+bare+`"`)
	}

	stderr, stable, beta = sync("v2.1.0")
	testassert.Eq(t, rig.tapSubject(t), "kander, kander-beta 2.1.0")
	testassert.Contains(t, stderr, "Formula/kander.rb: update 2.0.4 -> 2.1.0")
	testassert.Contains(t, stderr, "Formula/kander-beta.rb: update 2.1.0-rc.1 -> 2.1.0")
	testassert.Contains(t, stable, `version "2.1.0"`)
	testassert.Contains(t, beta, `version "2.1.0"`)

	headAt210 := rig.tapHead(t)
	for _, replay := range []struct {
		tag     string
		wantLog string
	}{
		{"v2.1.0", "Formula/kander.rb: skipped: already matches 2.1.0"},
		{"v2.0.3", "Formula/kander.rb: skipped: existing version 2.1.0 is ahead of 2.0.3"},
		{"v2.1.0-rc.1", "Formula/kander-beta.rb: skipped: existing version 2.1.0 is ahead of 2.1.0-rc.1"},
		{"v2.1.0-beta.10", "Formula/kander-beta.rb: skipped: existing version 2.1.0 is ahead of 2.1.0-beta.10"},
	} {
		stderr, _, _ = sync(replay.tag)
		testassert.Contains(t, stderr, replay.wantLog)
		testassert.Contains(t, stderr, "no Homebrew formula changes needed")
		testassert.Eq(t, rig.tapHead(t), headAt210, "tap HEAD moved on replay of %s", replay.tag)
	}

	stderr, stable, beta = sync("v2.2.0-alpha.1")
	testassert.Eq(t, rig.tapSubject(t), "kander-beta 2.2.0-alpha.1")
	testassert.Contains(t, stderr, "Formula/kander-beta.rb: update 2.1.0 -> 2.2.0-alpha.1")
	testassert.Contains(t, stable, `version "2.1.0"`)
	testassert.Contains(t, beta, `version "2.2.0-alpha.1"`)
	rig.requireNoLeftovers(t)
}

func TestReleaseTapConcurrency(t *testing.T) {
	requireReleaseTools(t)

	realGit, err := exec.LookPath("git")
	testassert.NoErr(t, err)

	makeRaceGitBin := func(t *testing.T, raceMarker, raceScript string) string {
		t.Helper()
		binDir := t.TempDir()
		wrapper := fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
real_git=%q
if [ -f %q ]; then
	for arg in "$@"; do
		if [ "$arg" = push ]; then
			rm -f %q
			%s
			break
		fi
	done
fi
exec "$real_git" "$@"
`, realGit, raceMarker, raceMarker, raceScript)
		wrapperPath := filepath.Join(binDir, "git")
		testassert.NoErr(t, os.WriteFile(wrapperPath, []byte(wrapper), 0o755))
		return binDir
	}

	t.Run("remote tap advances ahead before push; conflict fails without downgrade and rerun skips safely", func(t *testing.T) {
		rig := newGateRig(t)
		rig.publishUnsigned(t)
		rig.tapCommitFiles(t, map[string]string{
			"Formula/kander.rb":      "class Kander < Formula\n  version \"2.0.3\"\nend\n",
			"Formula/kander-beta.rb": "class KanderBeta < Formula\n  version \"2.0.3\"\nend\n",
		}, "kander, kander-beta 2.0.3")

		raceDir := filepath.Join(t.TempDir(), "race-clone")
		rig.git(t, rig.work, "clone", "-q", rig.tap, raceDir)
		marker := filepath.Join(t.TempDir(), "arm-race")
		writeTestFile(t, marker, "1\n")
		raceScript := fmt.Sprintf(`
cat >%q/Formula/kander.rb <<'EOF'
class Kander < Formula
  version "2.1.0"
end
EOF
cat >%q/Formula/kander-beta.rb <<'EOF'
class KanderBeta < Formula
  version "2.1.0"
end
EOF
"$real_git" -C %q add Formula/kander.rb Formula/kander-beta.rb
"$real_git" -C %q commit -q -m "kander, kander-beta 2.1.0"
"$real_git" -C %q push -q origin HEAD:main
`, raceDir, raceDir, raceDir, raceDir, raceDir)
		raceBin := makeRaceGitBin(t, marker, raceScript)
		raceEnv := []string{"PATH=" + raceBin + string(os.PathListSeparator) + strings.TrimPrefix(rig.callerEnv[0], "PATH=")}

		code, stderr := rig.run(t, raceEnv, "--skip-tag", "v2.0.4")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "remote tap may have advanced concurrently")
		testassert.Contains(t, stderr, "scripts/release.sh --skip-tag v2.0.4")

		headAfterRace := rig.tapHead(t)
		testassert.Eq(t, rig.tapSubject(t), "kander, kander-beta 2.1.0")
		stable, _ := rig.tapFile(t, "Formula/kander.rb")
		beta, _ := rig.tapFile(t, "Formula/kander-beta.rb")
		testassert.Contains(t, stable, `version "2.1.0"`)
		testassert.Contains(t, beta, `version "2.1.0"`)

		code, stderr = rig.run(t, nil, "--skip-tag", "v2.0.4")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "no Homebrew formula changes needed")
		testassert.Eq(t, rig.tapHead(t), headAfterRace)
		rig.requireNoLeftovers(t)
	})

	t.Run("remote tap advances beta channel before push; rerun advances only stable", func(t *testing.T) {
		rig := newGateRig(t)
		rig.publishUnsigned(t)
		rig.tapCommitFiles(t, map[string]string{
			"Formula/kander.rb":      "class Kander < Formula\n  version \"2.0.3\"\nend\n",
			"Formula/kander-beta.rb": "class KanderBeta < Formula\n  version \"2.0.3\"\nend\n",
		}, "kander, kander-beta 2.0.3")

		raceDir := filepath.Join(t.TempDir(), "race-clone")
		rig.git(t, rig.work, "clone", "-q", rig.tap, raceDir)
		marker := filepath.Join(t.TempDir(), "arm-race")
		writeTestFile(t, marker, "1\n")
		raceScript := fmt.Sprintf(`
cat >%q/Formula/kander-beta.rb <<'EOF'
class KanderBeta < Formula
  version "2.1.0-beta.1"
end
EOF
"$real_git" -C %q add Formula/kander-beta.rb
"$real_git" -C %q commit -q -m "kander-beta 2.1.0-beta.1"
"$real_git" -C %q push -q origin HEAD:main
`, raceDir, raceDir, raceDir, raceDir)
		raceBin := makeRaceGitBin(t, marker, raceScript)
		raceEnv := []string{"PATH=" + raceBin + string(os.PathListSeparator) + strings.TrimPrefix(rig.callerEnv[0], "PATH=")}

		code, stderr := rig.run(t, raceEnv, "--skip-tag", "v2.0.4")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "remote tap may have advanced concurrently")
		testassert.Eq(t, rig.tapSubject(t), "kander-beta 2.1.0-beta.1")

		code, stderr = rig.run(t, nil, "--skip-tag", "v2.0.4")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Eq(t, rig.tapSubject(t), "kander 2.0.4")
		stable, _ := rig.tapFile(t, "Formula/kander.rb")
		beta, _ := rig.tapFile(t, "Formula/kander-beta.rb")
		testassert.Contains(t, stable, `version "2.0.4"`)
		testassert.Contains(t, beta, `version "2.1.0-beta.1"`)
		rig.requireNoLeftovers(t)
	})
}

func TestReleaseTapFailureAndInvalidState(t *testing.T) {
	requireReleaseTools(t)

	for _, tc := range []struct {
		name    string
		content string
		want    string
	}{
		{"missing version line", "class KanderBeta < Formula\nend\n", "missing version line"},
		{"multiple version lines", "class KanderBeta < Formula\n  version \"2.0.0\"\n  version \"2.0.1\"\nend\n", "multiple version lines"},
		{"dynamic version expression", "class KanderBeta < Formula\n  version File.read(\"VERSION\")\nend\n", "unrecognized version line"},
		{"invalid semver missing patch", "class KanderBeta < Formula\n  version \"2.0\"\nend\n", "invalid semver version"},
		{"invalid semver v prefix", "class KanderBeta < Formula\n  version \"v2.0.0\"\nend\n", "invalid semver version"},
		{"invalid semver leading zero", "class KanderBeta < Formula\n  version \"2.0.0-beta.01\"\nend\n", "invalid semver version"},
		{"invalid semver backslash escape", "class KanderBeta < Formula\n  version \"2.0.\\060\"\nend\n", "invalid semver version"},
	} {
		t.Run("malformed beta blocks partial push: "+tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newGateRig(t)
			rig.publishUnsigned(t)
			headBefore := rig.tapCommitFiles(t, map[string]string{
				"Formula/kander.rb":      "class Kander < Formula\n  version \"2.0.2\"\nend\n",
				"Formula/kander-beta.rb": tc.content,
			}, "seed malformed beta")

			code, stderr := rig.run(t, nil, "--skip-tag", "v2.0.3")
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, "Formula/kander-beta.rb")
			testassert.Contains(t, stderr, tc.want)
			testassert.Eq(t, rig.tapHead(t), headBefore)
			stable, _ := rig.tapFile(t, "Formula/kander.rb")
			testassert.Contains(t, stable, `version "2.0.2"`)
			rig.requireNoLeftovers(t)
		})
	}

	t.Run("formula content is never shell-executed", func(t *testing.T) {
		rig := newGateRig(t)
		rig.publishUnsigned(t)
		pwned := filepath.Join(t.TempDir(), "pwned")
		headBefore := rig.tapCommitFiles(t, map[string]string{
			"Formula/kander.rb":      "class Kander < Formula\n  version \"2.0.2\"\nend\n",
			"Formula/kander-beta.rb": fmt.Sprintf("class KanderBeta < Formula\n  version \"$(touch %s)\"\nend\n", pwned),
		}, "seed command substitution")

		code, stderr := rig.run(t, nil, "--skip-tag", "v2.0.3")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "invalid semver version")
		testassert.Eq(t, rig.tapHead(t), headBefore)
		_, statErr := os.Stat(pwned)
		testassert.True(t, errors.Is(statErr, os.ErrNotExist), "formula version string was executed")
		rig.requireNoLeftovers(t)
	})

	t.Run("checksums download failure leaves tap untouched", func(t *testing.T) {
		rig := newGateRig(t)
		rig.publishUnsigned(t)
		headBefore := rig.tapHead(t)

		code, stderr := rig.run(t, []string{"FAKE_GH_FAIL=release download"}, "--skip-tag", "v2.0.3")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "could not download checksums.txt")
		testassert.Eq(t, rig.tapHead(t), headBefore)
		rig.requireNoLeftovers(t)
	})

	t.Run("missing target checksum leaves tap untouched", func(t *testing.T) {
		rig := newGateRig(t)
		rig.publishUnsigned(t)
		headBefore := rig.tapHead(t)
		writeTestFile(t, filepath.Join(rig.state, "assets", "checksums.txt"),
			"1111111111111111111111111111111111111111111111111111111111111111  kander-darwin-arm64.tar.gz\n")

		code, stderr := rig.run(t, nil, "--skip-tag", "v2.0.3")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "expected exactly one checksum for kander-darwin-amd64.tar.gz")
		testassert.Eq(t, rig.tapHead(t), headBefore)
		rig.requireNoLeftovers(t)
	})
}

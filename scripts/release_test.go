package scripts

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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

func TestReleaseSkipTapExitStatus(t *testing.T) {
	requireReleaseTools(t)

	t.Run("success exits 0", func(t *testing.T) {
		dir := newWorkTree(t)
		checksums := filepath.Join(t.TempDir(), "checksums.txt")
		if err := os.WriteFile(checksums, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		code, stderr := runRelease(t, dir, "--skip-tap", "--checksums", checksums, "v2.0.0")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.Contains(stderr, "skipping the Homebrew tap update") {
			t.Fatalf("stderr lacks the skip-tap notice:\n%s", stderr)
		}
	})

	t.Run("missing checksums file fails", func(t *testing.T) {
		dir := newWorkTree(t)
		missing := filepath.Join(t.TempDir(), "missing.txt")
		code, stderr := runRelease(t, dir, "--skip-tap", "--checksums", missing, "v2.0.0")
		if code == 0 {
			t.Fatalf("exit code = 0, want nonzero; stderr:\n%s", stderr)
		}
		if !strings.Contains(stderr, "no such checksums file") {
			t.Fatalf("stderr lacks the missing-file error:\n%s", stderr)
		}
	})
}

const sampleChecksums = "1111111111111111111111111111111111111111111111111111111111111111  kander-darwin-arm64.tar.gz\n" +
	"2222222222222222222222222222222222222222222222222222222222222222  kander-darwin-amd64.tar.gz\n" +
	"3333333333333333333333333333333333333333333333333333333333333333  kander-linux-arm64.tar.gz\n" +
	"4444444444444444444444444444444444444444444444444444444444444444  kander-linux-amd64.tar.gz\n"

func TestReleaseDryRunFormula(t *testing.T) {
	requireReleaseTools(t)

	checksums := filepath.Join(t.TempDir(), "checksums.txt")
	if err := os.WriteFile(checksums, []byte(sampleChecksums), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("stable release renders Formula/kander.rb byte-for-byte", func(t *testing.T) {
		dir := newWorkTree(t)
		code, stdout, stderr := runReleaseOutput(t, dir, "--checksums", checksums, "v2.0.0")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.Contains(stderr, "Formula/kander.rb") {
			t.Errorf("stderr does not name Formula/kander.rb:\n%s", stderr)
		}
		want := `class Kander < Formula
  desc "Kanban orchestration for multiple AI agents"
  homepage "https://github.com/dualface/kander"
  version "2.0.0"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/dualface/kander/releases/download/v2.0.0/kander-darwin-arm64.tar.gz"
      sha256 "1111111111111111111111111111111111111111111111111111111111111111"
    end
    on_intel do
      url "https://github.com/dualface/kander/releases/download/v2.0.0/kander-darwin-amd64.tar.gz"
      sha256 "2222222222222222222222222222222222222222222222222222222222222222"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/dualface/kander/releases/download/v2.0.0/kander-linux-arm64.tar.gz"
      sha256 "3333333333333333333333333333333333333333333333333333333333333333"
    end
    on_intel do
      url "https://github.com/dualface/kander/releases/download/v2.0.0/kander-linux-amd64.tar.gz"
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
    assert_equal "kander 2.0.0", shell_output("#{bin}/kander version").strip
  end
end
`
		if stdout != want {
			t.Fatalf("stable formula mismatch:\ngot:\n%s\nwant:\n%s", stdout, want)
		}
	})

	t.Run("prerelease renders Formula/kander-beta.rb with conflicts_with", func(t *testing.T) {
		dir := newWorkTree(t)
		code, stdout, stderr := runReleaseOutput(t, dir, "--checksums", checksums, "v2.0.0-beta.4")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.Contains(stderr, "Formula/kander-beta.rb") {
			t.Errorf("stderr does not name Formula/kander-beta.rb:\n%s", stderr)
		}
		if strings.Contains(stderr, "prereleases never reach the tap") {
			t.Errorf("stderr still prints retired prerelease skip notice:\n%s", stderr)
		}
		want := `class KanderBeta < Formula
  desc "Kanban orchestration for multiple AI agents"
  homepage "https://github.com/dualface/kander"
  version "2.0.0-beta.4"
  license "MIT"
  conflicts_with "kander", because: "both install a kander executable"

  on_macos do
    on_arm do
      url "https://github.com/dualface/kander/releases/download/v2.0.0-beta.4/kander-darwin-arm64.tar.gz"
      sha256 "1111111111111111111111111111111111111111111111111111111111111111"
    end
    on_intel do
      url "https://github.com/dualface/kander/releases/download/v2.0.0-beta.4/kander-darwin-amd64.tar.gz"
      sha256 "2222222222222222222222222222222222222222222222222222222222222222"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/dualface/kander/releases/download/v2.0.0-beta.4/kander-linux-arm64.tar.gz"
      sha256 "3333333333333333333333333333333333333333333333333333333333333333"
    end
    on_intel do
      url "https://github.com/dualface/kander/releases/download/v2.0.0-beta.4/kander-linux-amd64.tar.gz"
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
    assert_equal "kander 2.0.0-beta.4", shell_output("#{bin}/kander version").strip
  end
end
`
		if stdout != want {
			t.Fatalf("prerelease formula mismatch:\ngot:\n%s\nwant:\n%s", stdout, want)
		}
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
			if code != 0 {
				t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
			}
			calls := rig.gateCalls(t)
			want := "--repo dualface/kander --workflow release-gate.yml --commit " + rig.head(t)
			if len(calls) != 1 || !strings.Contains(calls[0], want) {
				t.Errorf("gh run list calls = %q, want one with %q", calls, want)
			}
			if !strings.Contains(stderr, "release gate passed: https://github.com/dualface/kander/actions/runs/"+tc.run+"\n") {
				t.Errorf("stderr does not name run %s:\n%s", tc.run, stderr)
			}
			if got := rig.localTags(t); got != gateVersion {
				t.Errorf("local tags = %q, want %q", got, gateVersion)
			}
			if !strings.Contains(rig.originTags(t), "refs/tags/"+gateVersion) {
				t.Errorf("origin lacks tag %s", gateVersion)
			}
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
			if code == 0 {
				t.Fatalf("exit code = 0, want nonzero; stderr:\n%s", stderr)
			}
			for _, want := range []string{tc.notice, "no tag was created", "gh workflow run release-gate.yml --repo dualface/kander --ref main"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr lacks %q:\n%s", want, stderr)
				}
			}
			if got := rig.localTags(t); got != "" {
				t.Errorf("local tags = %q, want none", got)
			}
			if got := rig.originTags(t); got != "" {
				t.Errorf("origin tags = %q, want none", got)
			}
			rig.requireNoLeftovers(t)
		})
	}

	t.Run("no-test skips the check and still tags", func(t *testing.T) {
		rig := newGateRig(t)
		code, stderr := rig.release(t, []string{"FAKE_GATE_RUNS="}, "--no-test", gateVersion)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if calls := rig.gateCalls(t); len(calls) != 0 {
			t.Errorf("gh run list ran %d times with --no-test, want none: %q", len(calls), calls)
		}
		if !strings.Contains(stderr, "skipping the release gate check (--no-test)") {
			t.Errorf("stderr lacks the skip notice:\n%s", stderr)
		}
		if got := rig.localTags(t); got != gateVersion {
			t.Errorf("local tags = %q, want %q", got, gateVersion)
		}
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
		if got := rig.originTags(t); got != "" {
			t.Errorf("origin tags = %q, want none", got)
		}
	})

	t.Run("prerelease outside the v2 branch is rejected", func(t *testing.T) {
		rig := newGateRigOn(t, "main", gatePrerelease)
		code, stderr := rig.run(t, nil, "--no-test", gatePrerelease)
		if code == 0 || !strings.Contains(stderr, "releases are cut from v2, current branch is main") {
			t.Fatalf("exit code = %d; stderr:\n%s", code, stderr)
		}
		if got := rig.originTags(t); got != "" {
			t.Errorf("origin tags = %q, want none", got)
		}
	})

	t.Run("prerelease changelog error points at the v2 branch", func(t *testing.T) {
		rig := newGateRigOn(t, prereleaseBranch, "v2.0.0-beta.0")
		code, stderr := rig.run(t, nil, "--no-test", gatePrerelease)
		if code == 0 || !strings.Contains(stderr, "commit it on v2, and push v2") || strings.Contains(stderr, "develop") {
			t.Fatalf("exit code = %d; stderr:\n%s", code, stderr)
		}
	})

	t.Run("prerelease on v2 with --skip-tap tags and skips the tap", func(t *testing.T) {
		rig := newGateRigOn(t, prereleaseBranch, gatePrerelease)
		beforeTap := rig.tapHead(t)
		code, stderr := rig.run(t, nil, "--skip-tap", gatePrerelease)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if calls := rig.gateCalls(t); len(calls) != 1 || !strings.Contains(calls[0], "--commit "+rig.head(t)) {
			t.Errorf("gh run list calls = %q, want one for the commit to tag", calls)
		}
		if !strings.Contains(stderr, tapSkippedFlagNotice) || strings.Contains(stderr, retiredPrereleaseNote) || strings.Contains(stderr, tapChecksumsStep) {
			t.Errorf("unexpected tap handling; stderr:\n%s", stderr)
		}
		if got := rig.localTags(t); got != gatePrerelease {
			t.Errorf("local tags = %q, want %q", got, gatePrerelease)
		}
		if !strings.Contains(rig.originTags(t), "refs/tags/"+gatePrerelease) {
			t.Errorf("origin lacks tag %s", gatePrerelease)
		}
		if got := rig.tapHead(t); got != beforeTap {
			t.Errorf("tap HEAD moved with --skip-tap: %s -> %s", beforeTap, got)
		}
		rig.requireNoLeftovers(t)
	})

	t.Run("prerelease on v2 tags and creates missing Formula/kander-beta.rb", func(t *testing.T) {
		rig := newGateRigOn(t, prereleaseBranch, gatePrerelease)
		if _, ok := rig.tapFile(t, "Formula/kander-beta.rb"); ok {
			t.Fatal("fixture tap must start without Formula/kander-beta.rb")
		}
		code, stderr := rig.run(t, nil, gatePrerelease)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if strings.Contains(stderr, retiredPrereleaseNote) {
			t.Errorf("stderr still prints retired prerelease notice:\n%s", stderr)
		}
		for _, want := range []string{
			"pushed formula for 2.0.0-beta.1 to dualface/homebrew-tap",
			"Formula/kander-beta.rb",
			"brew install dualface/tap/kander-beta",
		} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr lacks %q:\n%s", want, stderr)
			}
		}
		if got := rig.tapSubject(t); got != "kander-beta 2.0.0-beta.1" {
			t.Errorf("tap commit subject = %q, want %q", got, "kander-beta 2.0.0-beta.1")
		}
		beta, ok := rig.tapFile(t, "Formula/kander-beta.rb")
		if !ok {
			t.Fatal("Formula/kander-beta.rb was not committed to tap")
		}
		for _, want := range []string{
			"class KanderBeta < Formula",
			`version "2.0.0-beta.1"`,
			`conflicts_with "kander"`,
		} {
			if !strings.Contains(beta, want) {
				t.Errorf("Formula/kander-beta.rb lacks %q:\n%s", want, beta)
			}
		}
		stable, ok := rig.tapFile(t, "Formula/kander.rb")
		if !ok || stable != initialStableFormula {
			t.Errorf("Formula/kander.rb changed during prerelease sync:\n%s", stable)
		}
		if !strings.Contains(rig.originTags(t), "refs/tags/"+gatePrerelease) {
			t.Errorf("origin lacks tag %s", gatePrerelease)
		}
		rig.requireNoLeftovers(t)
	})

	t.Run("skip-tag prerelease creates new formula, skips unchanged, and keeps channels isolated", func(t *testing.T) {
		rig := newGateRigOn(t, prereleaseBranch, "v2.0.0-beta.4")
		rig.publishUnsigned(t)
		code, stderr := rig.run(t, nil, "--skip-tag", "v2.0.0-beta.4")
		if code != 0 {
			t.Fatalf("first sync exit code = %d; stderr:\n%s", code, stderr)
		}
		if !strings.Contains(stderr, "pushed formula for 2.0.0-beta.4 to dualface/homebrew-tap") {
			t.Fatalf("first sync did not push:\n%s", stderr)
		}
		if got := rig.originTags(t); got != "" {
			t.Errorf("origin tags = %q, want none with --skip-tag", got)
		}
		firstHead := rig.tapHead(t)

		code, stderr = rig.run(t, nil, "--skip-tag", "v2.0.0-beta.4")
		if code != 0 {
			t.Fatalf("idempotent sync exit code = %d; stderr:\n%s", code, stderr)
		}
		if !strings.Contains(stderr, "formula already matches v2.0.0-beta.4; nothing to push") || strings.Contains(stderr, "pushed formula") {
			t.Fatalf("idempotent sync stderr:\n%s", stderr)
		}
		if got := rig.tapHead(t); got != firstHead {
			t.Errorf("tap HEAD changed on identical formula: %s -> %s", firstHead, got)
		}

		betaBefore, _ := rig.tapFile(t, "Formula/kander-beta.rb")
		code, stderr = rig.run(t, nil, "--skip-tag", gateVersion)
		if code != 0 {
			t.Fatalf("stable sync exit code = %d; stderr:\n%s", code, stderr)
		}
		if got := rig.tapSubject(t); got != "kander 2.0.0" {
			t.Errorf("stable tap commit subject = %q, want %q", got, "kander 2.0.0")
		}
		stable, ok := rig.tapFile(t, "Formula/kander.rb")
		if !ok || !strings.Contains(stable, "class Kander < Formula") || !strings.Contains(stable, `version "2.0.0"`) || strings.Contains(stable, "conflicts_with") {
			t.Errorf("unexpected Formula/kander.rb:\n%s", stable)
		}
		betaAfter, ok := rig.tapFile(t, "Formula/kander-beta.rb")
		if !ok || betaAfter != betaBefore {
			t.Errorf("Formula/kander-beta.rb changed during stable sync:\n%s", betaAfter)
		}
		rig.requireNoLeftovers(t)
	})
}

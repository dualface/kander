package scripts

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

const (
	gateVersion           = "v2.0.0"
	gatePrerelease        = "v2.0.0-beta.1"
	retiredPrereleaseNote = "prereleases never reach the tap"
	tapSkippedFlagNotice  = "skipping the Homebrew tap update (--skip-tap)"
	tapChecksumsStep      = "reading checksums.txt"
	initialStableFormula  = "class Kander < Formula\n  version \"1.6.3\"\nend\n"
	changelogTemplate     = "# Changelog\n\n## %s — 2026-01-01\n\n- first\n"
	gatePassed            = "101\t@HEAD@\tcompleted\tsuccess"
	buildPassed           = "500\t@HEAD@\t@TAG@\tcompleted\tsuccess\n"
	signHost              = "signer@mac"
)

var releasePackages = []string{
	"kander-darwin-amd64.tar.gz",
	"kander-darwin-arm64.tar.gz",
	"kander-linux-amd64.tar.gz",
	"kander-linux-arm64.tar.gz",
	"kander-windows-amd64.zip",
	"kander-windows-arm64.zip",
}

type gateRig struct {
	work      string
	origin    string
	tap       string
	tmpdir    string
	state     string
	log       string
	callerEnv []string
}

func requireReleaseTools(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the release scripts are maintainer bash scripts; not run on Windows")
	}
	for _, tool := range []string{"bash", "git", "awk", "sed", "tar", "gzip", "shasum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("the release scripts need %s, which is not on PATH", tool)
		}
	}
}

func newGateRig(t *testing.T) *gateRig {
	t.Helper()
	return newGateRigOn(t, "main", gateVersion)
}

func newGateRigOn(t *testing.T, branch, changelogVersion string) *gateRig {
	t.Helper()
	root := t.TempDir()
	rig := &gateRig{
		work:   filepath.Join(root, "work"),
		origin: filepath.Join(root, "origin.git"),
		tap:    filepath.Join(root, "tap.git"),
		tmpdir: filepath.Join(root, "tmp"),
		state:  filepath.Join(root, "state"),
		log:    filepath.Join(root, "calls.log"),
	}
	for _, dir := range []string{rig.tmpdir, filepath.Join(rig.state, "artifact"), filepath.Join(rig.state, "assets")} {
		testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	}
	writeTestFile(t, rig.log, "")
	writeTestFile(t, filepath.Join(rig.state, "build"), buildPassed)
	writeTestFile(t, filepath.Join(rig.state, "expired"), "false\n")
	writePackages(t, filepath.Join(rig.state, "artifact"), releasePackages)

	fakebin, err := filepath.Abs(filepath.Join("testdata", "fakebin"))
	testassert.NoErr(t, err)
	gitConfig := filepath.Join(root, "gitconfig")
	writeTestFile(t, gitConfig, fmt.Sprintf("[url %q]\n\tinsteadOf = https://github.com/dualface/homebrew-tap.git\n", "file://"+filepath.ToSlash(rig.tap)))

	rig.callerEnv = []string{
		"PATH=" + fakebin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + filepath.Join(root, "caller-home"),
		"XDG_CONFIG_HOME=" + filepath.Join(root, "caller-config"),
		"KANDER_CONFIG=" + filepath.Join(root, "caller-config.json"),
		"KANDER_SIGN_HOST=" + signHost,
		"KANDER_NOTARY_PROFILE=test-profile",
		"TMPDIR=" + rig.tmpdir,
		"FAKE_LOG=" + rig.log,
		"FAKE_STATE=" + rig.state,
		"FAKE_GATE_RUNS=" + gatePassed,
		"GIT_CONFIG_GLOBAL=" + gitConfig,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid",
	}

	rig.git(t, root, "init", "-q", "--bare", rig.origin)
	rig.git(t, root, "-C", rig.origin, "symbolic-ref", "HEAD", "refs/heads/"+branch)
	rig.git(t, root, "clone", "-q", rig.origin, rig.work)
	rig.git(t, rig.work, "checkout", "-q", "-b", branch)
	writeTestFile(t, filepath.Join(rig.work, "CHANGELOG.md"), fmt.Sprintf(changelogTemplate, changelogVersion))
	rig.git(t, rig.work, "add", "CHANGELOG.md")
	rig.git(t, rig.work, "commit", "-q", "-m", "changelog")
	rig.git(t, rig.work, "push", "-q", "origin", branch)

	tapWork := filepath.Join(root, "tap-seed")
	rig.git(t, root, "init", "-q", "--bare", rig.tap)
	rig.git(t, root, "-C", rig.tap, "symbolic-ref", "HEAD", "refs/heads/main")
	rig.git(t, root, "clone", "-q", rig.tap, tapWork)
	rig.git(t, tapWork, "checkout", "-q", "-b", "main")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(tapWork, "Formula"), 0o755))
	writeTestFile(t, filepath.Join(tapWork, "Formula", "kander.rb"), initialStableFormula)
	rig.git(t, tapWork, "add", "Formula/kander.rb")
	rig.git(t, tapWork, "commit", "-q", "-m", "kander 1.6.3")
	rig.git(t, tapWork, "push", "-q", "origin", "main")
	return rig
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	testassert.NoErr(t, os.WriteFile(path, []byte(content), 0o600))
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	return string(data)
}

func fileSHA(t *testing.T, path string) string {
	t.Helper()
	return fmt.Sprintf("%x", sha256.Sum256([]byte(readTestFile(t, path))))
}

func writePackages(t *testing.T, dir string, names []string) {
	t.Helper()
	var sums strings.Builder
	for _, name := range names {
		path := filepath.Join(dir, name)
		if strings.HasSuffix(name, ".tar.gz") {
			var archive bytes.Buffer
			zipped := gzip.NewWriter(&archive)
			tarball := tar.NewWriter(zipped)
			content := "binary of " + name + "\n"
			testassert.NoErr(t, tarball.WriteHeader(&tar.Header{Name: "kander", Mode: 0o755, Size: int64(len(content))}))
			_, err := io.WriteString(tarball, content)
			testassert.NoErr(t, errors.Join(err, tarball.Close(), zipped.Close()))
			writeTestFile(t, path, archive.String())
		} else {
			writeTestFile(t, path, "zip of "+name)
		}
		fmt.Fprintf(&sums, "%s  %s\n", fileSHA(t, path), name)
	}
	writeTestFile(t, filepath.Join(dir, "checksums.txt"), sums.String())
}

func archiveFiles(t *testing.T, path string) map[string]string {
	t.Helper()
	file, err := os.Open(path)
	testassert.NoErr(t, err)
	defer file.Close()
	zipped, err := gzip.NewReader(file)
	testassert.NoErr(t, err)
	files := map[string]string{}
	for tarball := tar.NewReader(zipped); ; {
		header, err := tarball.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		testassert.NoErr(t, err)
		if header.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(tarball)
		testassert.NoErr(t, err)
		files[header.Name] = string(data)
	}
}

func (r *gateRig) script(t *testing.T, extra []string, name string, args ...string) (int, string) {
	t.Helper()
	path, err := filepath.Abs(name)
	testassert.NoErr(t, err)
	cmd := exec.Command("bash", append([]string{path}, args...)...)
	cmd.Dir = r.work
	cmd.Env = append(append([]string{}, r.callerEnv...), extra...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("run %s: %v", name, err)
	}
	return cmd.ProcessState.ExitCode(), stderr.String()
}

func (r *gateRig) run(t *testing.T, extra []string, args ...string) (int, string) {
	t.Helper()
	return r.script(t, extra, "release.sh", args...)
}

func (r *gateRig) release(t *testing.T, extra []string, args ...string) (int, string) {
	t.Helper()
	return r.run(t, extra, append([]string{"--skip-tap"}, args...)...)
}

func (r *gateRig) calls(t *testing.T, prefix string) []string {
	t.Helper()
	var calls []string
	for line := range strings.Lines(readTestFile(t, r.log)) {
		if strings.HasPrefix(line, prefix) {
			calls = append(calls, strings.TrimSpace(line))
		}
	}
	return calls
}

func (r *gateRig) gateCalls(t *testing.T) []string {
	t.Helper()
	return r.calls(t, "run list --repo dualface/kander --workflow release-gate.yml")
}

func (r *gateRig) pushTag(t *testing.T, tag string) {
	t.Helper()
	r.git(t, r.work, "tag", "-a", tag, "-m", "kander")
	r.git(t, r.work, "push", "-q", "origin", tag)
}

func (r *gateRig) publishUnsigned(t *testing.T) {
	t.Helper()
	writePackages(t, filepath.Join(r.state, "assets"), releasePackages)
	writeTestFile(t, filepath.Join(r.state, "release"), "published\n")
}

func (r *gateRig) releaseState(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(r.state, "release"))
	if errors.Is(err, os.ErrNotExist) {
		return "none"
	}
	testassert.NoErr(t, err)
	return strings.TrimSpace(string(data))
}

func (r *gateRig) requireSignedRelease(t *testing.T) {
	t.Helper()
	testassert.Eq(t, r.releaseState(t), "published", "release state")
	assets := filepath.Join(r.state, "assets")
	entries, err := os.ReadDir(assets)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(entries), len(releasePackages)+1, "attachments")
	var sums strings.Builder
	for _, name := range releasePackages {
		fmt.Fprintf(&sums, "%s  %s\n", fileSHA(t, filepath.Join(assets, name)), name)
		if !strings.Contains(name, "darwin") {
			testassert.Eq(t, fileSHA(t, filepath.Join(assets, name)), fileSHA(t, filepath.Join(r.state, "artifact", name)), "%s", name)
			continue
		}
		requireSignedArchive(t, filepath.Join(assets, name), "io.github.dualface.kander", "2.0.0")
	}
	testassert.Eq(t, readTestFile(t, filepath.Join(assets, "checksums.txt")), sums.String(), "checksums.txt")
}

func requireSignedArchive(t *testing.T, path, identifier, version string) {
	t.Helper()
	files := archiveFiles(t, path)
	testassert.Eq(t, len(files), 4, "files in %s", path)
	testassert.Eq(t, files["Kander.app/Contents/CodeResources"], "ticket\n", "stapled ticket")
	want := "binary of " + filepath.Base(path) + "\n\nsigned:" + identifier + "\n"
	testassert.Eq(t, files["kander"], want, "kander")
	testassert.Eq(t, files["Kander.app/Contents/MacOS/kander"], want, "Kander.app")
	for _, entry := range []string{identifier, version} {
		testassert.True(t, strings.Contains(files["Kander.app/Contents/Info.plist"], "<string>"+entry+"</string>"), "Info.plist lacks %s", entry)
	}
}

func (r *gateRig) git(t *testing.T, dir string, args ...string) string {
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

func (r *gateRig) head(t *testing.T) string {
	return strings.TrimSpace(r.git(t, r.work, "rev-parse", "HEAD"))
}

func (r *gateRig) localTags(t *testing.T) string {
	return strings.TrimSpace(r.git(t, r.work, "tag", "--list"))
}

func (r *gateRig) originTags(t *testing.T) string {
	return strings.TrimSpace(r.git(t, r.work, "ls-remote", "--tags", r.origin))
}

func (r *gateRig) tapHead(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(r.git(t, r.work, "-C", r.tap, "rev-parse", "refs/heads/main"))
}

func (r *gateRig) tapSubject(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(r.git(t, r.work, "-C", r.tap, "log", "-1", "--format=%s", "refs/heads/main"))
}

func (r *gateRig) tapFile(t *testing.T, relPath string) (string, bool) {
	t.Helper()
	cmd := exec.Command("git", "-C", r.tap, "show", "refs/heads/main:"+relPath)
	cmd.Dir = r.work
	cmd.Env = r.callerEnv
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return string(out), true
}

func (r *gateRig) tapCommitCount(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(r.git(t, r.work, "-C", r.tap, "rev-list", "--count", "refs/heads/main"))
}

func (r *gateRig) tapCommitFiles(t *testing.T, files map[string]string, message string) string {
	t.Helper()
	cloneDir := filepath.Join(t.TempDir(), "tap-edit")
	r.git(t, r.work, "clone", "-q", r.tap, cloneDir)
	for rel, content := range files {
		full := filepath.Join(cloneDir, filepath.FromSlash(rel))
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(full), 0o755))
		writeTestFile(t, full, content)
		r.git(t, cloneDir, "add", "--", rel)
	}
	r.git(t, cloneDir, "commit", "-q", "-m", message)
	r.git(t, cloneDir, "push", "-q", "origin", "HEAD:main")
	return r.tapHead(t)
}

func (r *gateRig) requireNoLeftovers(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(r.tmpdir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		t.Errorf("release.sh left %s in TMPDIR", entry.Name())
	}
}

package scripts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

const (
	wingetBeta       = "Dualface.Kander.Beta"
	wingetStable     = "Dualface.Kander"
	wingetStablePath = "manifests/d/Dualface/Kander/"
	wingetBetaPath   = "manifests/d/Dualface/Kander/Beta/"
	wingetFork       = "dualface/winget-pkgs"
	wingetUpstream   = "microsoft/winget-pkgs"
	wingetTrailer    = "\n ###### Microsoft Reviewers: [Open in CodeFlow](https://example.invalid)"
	betaBranch       = wingetBeta + "-2.0.0-beta.29"
	stableBranch     = wingetStable + "-2.0.0"
	betaURL          = "https://github.com/microsoft/winget-pkgs/pull/512786"
	stableURL        = "https://github.com/microsoft/winget-pkgs/pull/512785"
	createdURL       = "https://github.com/microsoft/winget-pkgs/pull/900"
	secondCreatedURL = "https://github.com/microsoft/winget-pkgs/pull/901"
)

type wingetRepository struct {
	NameWithOwner string `json:"nameWithOwner"`
}

type wingetPath struct {
	Path string `json:"path"`
}

type wingetFiles struct {
	TotalCount int          `json:"totalCount"`
	Nodes      []wingetPath `json:"nodes"`
}

type wingetPR struct {
	Number         int              `json:"number"`
	URL            string           `json:"url"`
	State          string           `json:"state"`
	Title          string           `json:"title"`
	Body           string           `json:"body"`
	HeadRefName    string           `json:"headRefName"`
	HeadRefOid     string           `json:"headRefOid"`
	HeadRepository wingetRepository `json:"headRepository"`
	BaseRepository wingetRepository `json:"baseRepository"`
	Files          wingetFiles      `json:"files"`
}

type wingetRig struct {
	gateRig
	upstream  string
	fork      string
	checksums string
}

func wingetDir(packageID string) string {
	if packageID == wingetBeta {
		return wingetBetaPath
	}
	return wingetStablePath
}

func wingetPull(number int, branch string, paths ...string) wingetPR {
	pr := wingetPR{
		Number: number, URL: fmt.Sprintf("https://github.com/microsoft/winget-pkgs/pull/%d", number), State: "open",
		HeadRefName: branch, HeadRepository: wingetRepository{wingetFork}, BaseRepository: wingetRepository{wingetUpstream},
	}
	pr.setPaths(paths)
	return pr
}

func (p *wingetPR) setPaths(paths []string) {
	p.Files = wingetFiles{TotalCount: len(paths), Nodes: []wingetPath{}}
	for _, path := range paths {
		p.Files.Nodes = append(p.Files.Nodes, wingetPath{path})
	}
}

func wingetBody(version string) string {
	return "This PR adds portable WinGet manifests for kander " + version + ".\n\n" +
		"- Installers: GitHub Release `kander-windows-amd64.zip` (x64) and `kander-windows-arm64.zip` (arm64)\n" +
		"- Each zip holds a single self-contained `kander.exe`, exposed as the `kander` command\n\n" +
		"Checksums: https://github.com/dualface/kander/releases/download/v" + version + "/checksums.txt"
}

func newWingetRig(t *testing.T) *wingetRig {
	t.Helper()
	requireReleaseTools(t)
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("scripts/sync-winget.sh needs jq, which is not on PATH")
	}
	root := t.TempDir()
	rig := &wingetRig{
		gateRig: gateRig{
			work:   filepath.Join(root, "work"),
			tmpdir: filepath.Join(root, "tmp"),
			state:  filepath.Join(root, "state"),
			log:    filepath.Join(root, "calls.log"),
		},
		upstream:  filepath.Join(root, "upstream.git"),
		fork:      filepath.Join(root, "fork.git"),
		checksums: filepath.Join(root, "checksums.txt"),
	}
	for _, dir := range []string{rig.work, rig.tmpdir, rig.state} {
		testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	}
	writeTestFile(t, rig.log, "")
	rig.setChecksum(t, "0")
	fakebin, err := filepath.Abs(filepath.Join("testdata", "wingetbin"))
	testassert.NoErr(t, err)
	gitConfig := filepath.Join(root, "gitconfig")
	writeTestFile(t, gitConfig, "[uploadpack]\n\tallowFilter = true\n\tallowAnySHA1InWant = true\n")
	rig.callerEnv = []string{
		"PATH=" + fakebin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + filepath.Join(root, "home"),
		"TMPDIR=" + rig.tmpdir,
		"FAKE_LOG=" + rig.log,
		"FAKE_STATE=" + rig.state,
		"FAKE_FORK=" + rig.fork,
		"FAKE_UPSTREAM=" + rig.upstream,
		"GIT_CONFIG_GLOBAL=" + gitConfig,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid",
	}
	rig.git(t, root, "init", "-q", rig.work)
	rig.git(t, root, "init", "-q", "--bare", rig.upstream)
	rig.git(t, root, "-C", rig.upstream, "symbolic-ref", "HEAD", "refs/heads/master")
	rig.commit(t, rig.upstream, "", "master", "README.md")
	rig.git(t, root, "clone", "-q", "--bare", rig.upstream, rig.fork)
	rig.store(t)
	return rig
}

func (r *wingetRig) setChecksum(t *testing.T, digit string) {
	t.Helper()
	sum := strings.Repeat(digit, 64)
	writeTestFile(t, r.checksums, sum+"  kander-windows-amd64.zip\n"+sum+"  kander-windows-arm64.zip\n")
}

func (r *wingetRig) commit(t *testing.T, repo, base, branch string, paths ...string) {
	t.Helper()
	dir := t.TempDir()
	r.git(t, dir, "init", "-q")
	if base != "" {
		r.git(t, dir, "fetch", "-q", repo, base)
		r.git(t, dir, "checkout", "-q", "FETCH_HEAD")
	}
	for _, path := range paths {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(dir, filepath.Dir(path)), 0o755))
		writeTestFile(t, filepath.Join(dir, path), "old "+path+"\n")
	}
	r.git(t, dir, "add", ".")
	r.git(t, dir, "commit", "-q", "-m", "seed "+branch)
	r.git(t, dir, "push", "-q", "--force", repo, "HEAD:refs/heads/"+branch)
}

func (r *wingetRig) store(t *testing.T, prs ...wingetPR) {
	t.Helper()
	data, err := json.Marshal(append([]wingetPR{}, prs...))
	testassert.NoErr(t, err)
	writeTestFile(t, filepath.Join(r.state, "prs.json"), string(data))
}

func (r *wingetRig) pulls(t *testing.T) []wingetPR {
	t.Helper()
	var prs []wingetPR
	testassert.NoErr(t, json.Unmarshal([]byte(readTestFile(t, filepath.Join(r.state, "prs.json"))), &prs))
	return prs
}

func (r *wingetRig) pullByBranch(t *testing.T, branch string) wingetPR {
	t.Helper()
	prs := r.pulls(t)
	idx := slices.IndexFunc(prs, func(pr wingetPR) bool { return pr.HeadRefName == branch })
	testassert.NotEq(t, idx, -1, "missing pull request for branch %s", branch)
	return prs[idx]
}

func (r *wingetRig) refresh(t *testing.T) {
	t.Helper()
	prs := r.pulls(t)
	for i := range prs {
		prs[i].HeadRefOid = r.ref(t, prs[i].HeadRefName)
		base := strings.TrimSpace(r.git(t, r.fork, "merge-base", "master", prs[i].HeadRefOid))
		prs[i].setPaths(strings.Fields(r.git(t, r.fork, "diff", "--name-only", "--no-renames", base, prs[i].HeadRefOid)))
	}
	r.store(t, prs...)
}

func (r *wingetRig) ref(t *testing.T, branch string) string {
	t.Helper()
	return strings.TrimSpace(r.git(t, r.fork, "for-each-ref", "--format=%(objectname)", "refs/heads/"+branch))
}

func (r *wingetRig) sync(t *testing.T, version string, extra ...string) (int, string) {
	t.Helper()
	code, stderr := r.script(t, extra, "sync-winget.sh", "--checksums", r.checksums, "--release-date", "2026-01-01", "v"+version)
	r.requireNoLeftovers(t)
	return code, stderr
}

func (r *wingetRig) dryRun(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	path, err := filepath.Abs("sync-winget.sh")
	testassert.NoErr(t, err)
	fullArgs := append([]string{path, "--dry-run", "--checksums", r.checksums, "--release-date", "2026-01-01"}, args...)
	cmd := exec.Command("bash", fullArgs...)
	cmd.Dir = r.work
	cmd.Env = append(append([]string{}, r.callerEnv...), "FAKE_GH_FAIL=auth status")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("run sync-winget.sh --dry-run: %v", err)
	}
	r.requireNoLeftovers(t)
	return cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

func (r *wingetRig) hook(t *testing.T, call, script string) {
	t.Helper()
	writeTestFile(t, filepath.Join(r.state, "after-"+call), "set -e\n"+script+"\n")
}

func (r *wingetRig) seedOpenPR(t *testing.T, number int, packageID, branch, version string) wingetPR {
	t.Helper()
	dir := wingetDir(packageID) + version + "/"
	var paths []string
	for _, suffix := range []string{".yaml", ".installer.yaml", ".locale.en-US.yaml"} {
		paths = append(paths, dir+packageID+suffix)
	}
	r.commit(t, r.fork, "master", branch, paths...)
	pr := wingetPull(number, branch)
	pr.Title = "New package: " + packageID + " version " + version
	pr.Body = wingetBody(version) + wingetTrailer
	return pr
}

func (r *wingetRig) oldBetaPR(t *testing.T) {
	t.Helper()
	r.store(t, r.seedOpenPR(t, 512786, wingetBeta, betaBranch, "2.0.0-beta.29"))
	r.refresh(t)
}

func (r *wingetRig) requireBranch(t *testing.T, packageID, branch, version string) {
	t.Helper()
	dir := wingetDir(packageID) + version + "/"
	var want []string
	for _, suffix := range []string{".installer.yaml", ".locale.en-US.yaml", ".yaml"} {
		want = append(want, "A\t"+dir+packageID+suffix)
	}
	upstream := strings.TrimSpace(r.git(t, r.upstream, "rev-parse", "master"))
	testassert.Eq(t, strings.TrimSpace(r.git(t, r.fork, "rev-parse", branch+"^")), upstream, "parent of %s", branch)
	testassert.DeepEq(t, strings.Split(strings.TrimSpace(r.git(t, r.fork, "diff", "--name-status", upstream, branch)), "\n"), want)
	testassert.Contains(t, r.git(t, r.fork, "show", branch+":"+dir+packageID+".yaml"), "PackageVersion: "+version+"\n")
	locale := r.git(t, r.fork, "show", branch+":"+dir+packageID+".locale.en-US.yaml")
	if strings.Contains(version, "-") {
		testassert.Contains(t, locale, "ReleaseNotes: Prerelease build of Kander 2.x. Stable releases are published as Dualface.Kander.\n")
	} else {
		testassert.NotContains(t, locale, "Prerelease")
	}
}

func (r *wingetRig) requirePull(t *testing.T, branch, kind, packageID, version string) {
	t.Helper()
	pr := r.pullByBranch(t, branch)
	testassert.Eq(t, pr.Title, kind+": "+packageID+" version "+version)
	testassert.True(t, strings.HasPrefix(pr.Body, wingetBody(version)), "body: %s", pr.Body)
}

func (r *wingetRig) requireOnlyPull(t *testing.T, branch, kind, packageID, version string) {
	t.Helper()
	testassert.Len(t, r.pulls(t), 1)
	r.requirePull(t, branch, kind, packageID, version)
}

func (r *wingetRig) requireUntouched(t *testing.T, version string, wants ...string) {
	t.Helper()
	refs, prs := r.git(t, r.fork, "show-ref"), readTestFile(t, filepath.Join(r.state, "prs.json"))
	code, stderr := r.sync(t, version)
	testassert.NotEq(t, code, 0)
	for _, want := range wants {
		testassert.Contains(t, stderr, want)
	}
	testassert.Eq(t, r.git(t, r.fork, "show-ref"), refs, "fork refs")
	testassert.Eq(t, readTestFile(t, filepath.Join(r.state, "prs.json")), prs, "pull requests")
	r.requireNoWriteCalls(t)
}

func (r *wingetRig) requireNoWriteCalls(t *testing.T) {
	t.Helper()
	for _, prefix := range []string{"repo sync", "repo fork", "pr create", "api --method"} {
		testassert.Len(t, r.calls(t, prefix), 0, "%s calls", prefix)
	}
}

func TestWingetUpdatesTheOpenPullRequest(t *testing.T) {
	t.Parallel()
	rig := newWingetRig(t)
	rig.oldBetaPR(t)
	rig.commit(t, rig.upstream, "master", "master", "manifests/d/Dualface/Ullage/1.0.0/x.yaml")
	code, stderr := rig.sync(t, "2.0.0-beta.33")
	testassert.Eq(t, code, 0, "%s", stderr)
	testassert.Contains(t, stderr, "pull:      "+betaURL)
	rig.requireBranch(t, wingetBeta, betaBranch, "2.0.0-beta.33")
	rig.requireOnlyPull(t, betaBranch, "New package", wingetBeta, "2.0.0-beta.33")
	testassert.Eq(t, rig.ref(t, wingetBeta+"-2.0.0-beta.33"), "")

	rig.commit(t, rig.upstream, "master", "master", wingetBetaPath+"2.0.0-beta.1/x.yaml")
	rig.refresh(t)
	code, stderr = rig.sync(t, "2.0.0-beta.34")
	testassert.Eq(t, code, 0, "%s", stderr)
	rig.requireBranch(t, wingetBeta, betaBranch, "2.0.0-beta.34")
	rig.requireOnlyPull(t, betaBranch, "New version", wingetBeta, "2.0.0-beta.34")
	testassert.Len(t, rig.calls(t, "pr create"), 0)
}

func TestWingetCreatesAPullRequest(t *testing.T) {
	for _, tc := range []struct{ name, version, upstream, kind string }{
		{"new prerelease package", "2.0.0-beta.33", "", "New package"},
		{"known prerelease package", "2.0.0-beta.33", wingetBetaPath + "2.0.0-beta.1/x.yaml", "New version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newWingetRig(t)
			if tc.upstream != "" {
				rig.commit(t, rig.upstream, "master", "master", tc.upstream)
			}
			code, stderr := rig.sync(t, tc.version)
			testassert.Eq(t, code, 0, "%s", stderr)
			testassert.Contains(t, stderr, "pull:      "+createdURL)
			branch := wingetBeta + "-" + tc.version
			rig.requireBranch(t, wingetBeta, branch, tc.version)
			rig.requireOnlyPull(t, branch, tc.kind, wingetBeta, tc.version)
		})
	}
	t.Run("stable submits both channels and reuses assets", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.setChecksum(t, "c")
		rig.commit(t, rig.upstream, "master", "master", wingetBetaPath+"2.0.0-beta.1/x.yaml")
		code, stderr := rig.sync(t, "2.0.0")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "pull:      "+createdURL)
		testassert.Contains(t, stderr, "pull:      "+secondCreatedURL)
		testassert.Len(t, rig.pulls(t), 2)
		rig.requireBranch(t, wingetStable, wingetStable+"-2.0.0", "2.0.0")
		rig.requireBranch(t, wingetBeta, wingetBeta+"-2.0.0", "2.0.0")
		rig.requirePull(t, wingetStable+"-2.0.0", "New package", wingetStable, "2.0.0")
		rig.requirePull(t, wingetBeta+"-2.0.0", "New version", wingetBeta, "2.0.0")
		wantSHA := strings.Repeat("C", 64)
		for _, pkg := range []string{wingetStable, wingetBeta} {
			installer := rig.git(t, rig.fork, "show", pkg+"-2.0.0:"+wingetDir(pkg)+"2.0.0/"+pkg+".installer.yaml")
			testassert.Contains(t, installer, "https://github.com/dualface/kander/releases/download/v2.0.0/kander-windows-amd64.zip")
			testassert.Contains(t, installer, "https://github.com/dualface/kander/releases/download/v2.0.0/kander-windows-arm64.zip")
			testassert.Contains(t, installer, "InstallerSha256: "+wantSHA)
			testassert.Contains(t, installer, "PortableCommandAlias: kander")
		}
	})
}

func TestWingetBetaTransitionsAcrossReleaseKinds(t *testing.T) {
	t.Parallel()
	rig := newWingetRig(t)
	rig.oldBetaPR(t)

	code, stderr := rig.sync(t, "2.0.3")
	testassert.Eq(t, code, 0, "%s", stderr)
	testassert.Len(t, rig.pulls(t), 2)
	stableBr := wingetStable + "-2.0.3"
	rig.requireBranch(t, wingetStable, stableBr, "2.0.3")
	rig.requireBranch(t, wingetBeta, betaBranch, "2.0.3")
	rig.requirePull(t, stableBr, "New package", wingetStable, "2.0.3")
	rig.requirePull(t, betaBranch, "New package", wingetBeta, "2.0.3")
	rig.refresh(t)

	stableHead := rig.ref(t, stableBr)
	code, stderr = rig.sync(t, "2.1.0-beta.1")
	testassert.Eq(t, code, 0, "%s", stderr)
	testassert.Eq(t, rig.ref(t, stableBr), stableHead)
	rig.requireBranch(t, wingetBeta, betaBranch, "2.1.0-beta.1")
	rig.requirePull(t, betaBranch, "New package", wingetBeta, "2.1.0-beta.1")
	rig.refresh(t)

	betaHead := rig.ref(t, betaBranch)
	code, stderr = rig.sync(t, "2.0.4")
	testassert.Eq(t, code, 0, "%s", stderr)
	testassert.Contains(t, stderr, "already submits 2.1.0-beta.1, which is newer than 2.0.4")
	rig.requireBranch(t, wingetStable, stableBr, "2.0.4")
	rig.requirePull(t, stableBr, "New package", wingetStable, "2.0.4")
	testassert.Eq(t, rig.ref(t, betaBranch), betaHead)
	rig.requirePull(t, betaBranch, "New package", wingetBeta, "2.1.0-beta.1")
	rig.refresh(t)

	stableHead = rig.ref(t, stableBr)
	for _, pre := range []string{"2.1.0-beta.2", "2.1.0-beta.10", "2.1.0-rc.1"} {
		code, stderr = rig.sync(t, pre)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Eq(t, rig.ref(t, stableBr), stableHead)
		rig.requireBranch(t, wingetBeta, betaBranch, pre)
		rig.requirePull(t, betaBranch, "New package", wingetBeta, pre)
		rig.refresh(t)
	}

	code, stderr = rig.sync(t, "2.1.0")
	testassert.Eq(t, code, 0, "%s", stderr)
	rig.requireBranch(t, wingetStable, stableBr, "2.1.0")
	rig.requireBranch(t, wingetBeta, betaBranch, "2.1.0")
	rig.requirePull(t, stableBr, "New package", wingetStable, "2.1.0")
	rig.requirePull(t, betaBranch, "New package", wingetBeta, "2.1.0")
	rig.refresh(t)

	stableHead, betaHead = rig.ref(t, stableBr), rig.ref(t, betaBranch)
	for _, old := range []string{"2.0.4", "2.1.0-rc.1"} {
		code, stderr = rig.sync(t, old)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Eq(t, rig.ref(t, stableBr), stableHead)
		testassert.Eq(t, rig.ref(t, betaBranch), betaHead)
	}
}

func TestWingetVersionSkewMatrix(t *testing.T) {
	t.Run("newer beta in upstream only", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.commit(t, rig.upstream, "master", "master",
			wingetStablePath+"2.0.3/x.yaml",
			wingetBetaPath+"2.1.0-beta.1/x.yaml",
		)
		code, stderr := rig.sync(t, "2.0.4")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "already has newer version 2.1.0-beta.1 than 2.0.4")
		rig.requireBranch(t, wingetStable, wingetStable+"-2.0.4", "2.0.4")
		rig.requireOnlyPull(t, wingetStable+"-2.0.4", "New version", wingetStable, "2.0.4")
		testassert.Eq(t, rig.ref(t, wingetBeta+"-2.0.4"), "")
	})
	t.Run("newer beta in open PR only", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.commit(t, rig.upstream, "master", "master",
			wingetStablePath+"2.0.3/x.yaml",
			wingetBetaPath+"2.0.3/x.yaml",
		)
		rig.store(t, rig.seedOpenPR(t, 512786, wingetBeta, wingetBeta+"-2.1.0-beta.1", "2.1.0-beta.1"))
		rig.refresh(t)
		betaHead := rig.ref(t, wingetBeta+"-2.1.0-beta.1")
		code, stderr := rig.sync(t, "2.0.4")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "already submits 2.1.0-beta.1, which is newer than 2.0.4")
		rig.requireBranch(t, wingetStable, wingetStable+"-2.0.4", "2.0.4")
		rig.requirePull(t, wingetStable+"-2.0.4", "New version", wingetStable, "2.0.4")
		testassert.Eq(t, rig.ref(t, wingetBeta+"-2.1.0-beta.1"), betaHead)
		rig.requirePull(t, wingetBeta+"-2.1.0-beta.1", "New package", wingetBeta, "2.1.0-beta.1")
	})
	t.Run("newer beta in upstream overrides stale older beta PR", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.commit(t, rig.upstream, "master", "master",
			wingetStablePath+"2.0.3/x.yaml",
			wingetBetaPath+"2.1.0-beta.1/x.yaml",
		)
		rig.store(t, rig.seedOpenPR(t, 512786, wingetBeta, betaBranch, "2.0.3"))
		rig.refresh(t)
		betaHead := rig.ref(t, betaBranch)
		code, stderr := rig.sync(t, "2.0.4")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "already has newer version 2.1.0-beta.1 than 2.0.4")
		rig.requireBranch(t, wingetStable, wingetStable+"-2.0.4", "2.0.4")
		testassert.Eq(t, rig.ref(t, betaBranch), betaHead)
		rig.requirePull(t, betaBranch, "New package", wingetBeta, "2.0.3")
	})
	for _, tc := range []struct {
		name, open, version string
		both                bool
	}{
		{"beta 10 vs 9", "2.0.0-beta.10", "2.0.0-beta.9", false},
		{"beta vs alpha", "2.0.0-beta.1", "2.0.0-alpha.2", false},
		{"rc vs beta", "2.0.0-rc.1", "2.0.0-beta.2", false},
		{"beta 34 vs 33", "2.0.0-beta.34", "2.0.0-beta.33", false},
		{"stable vs rc on beta", "2.1.0", "2.1.0-rc.1", false},
		{"both channels ahead", "2.10.0", "2.9.0", true},
	} {
		t.Run("skips older "+tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newWingetRig(t)
			var prs []wingetPR
			if tc.both {
				prs = append(prs, wingetPull(1, wingetStable+"-1.0.0", wingetStablePath+tc.open+"/x.yaml"))
				prs = append(prs, wingetPull(2, wingetBeta+"-1.0.0", wingetBetaPath+tc.open+"/x.yaml"))
			} else {
				prs = append(prs, wingetPull(1, wingetBeta+"-1.0.0", wingetBetaPath+tc.open+"/x.yaml"))
			}
			rig.store(t, prs...)
			refs, before := rig.git(t, rig.fork, "show-ref"), readTestFile(t, filepath.Join(rig.state, "prs.json"))
			code, stderr := rig.sync(t, tc.version)
			testassert.Eq(t, code, 0, "%s", stderr)
			testassert.Contains(t, stderr, "already submits "+tc.open+", which is newer than "+tc.version)
			testassert.Eq(t, rig.git(t, rig.fork, "show-ref"), refs)
			testassert.Eq(t, readTestFile(t, filepath.Join(rig.state, "prs.json")), before)
			rig.requireNoWriteCalls(t)
		})
	}
}

func TestWingetSkipsAVersionThatUpstreamHolds(t *testing.T) {
	t.Parallel()
	rig := newWingetRig(t)
	branch := wingetBeta + "-2.0.0-beta.33"
	code, stderr := rig.sync(t, "2.0.0-beta.33")
	testassert.Eq(t, code, 0, "%s", stderr)
	rig.git(t, rig.fork, "push", "-q", rig.upstream, branch+":master")
	rig.git(t, rig.fork, "branch", "-q", "-D", branch)
	rig.store(t)
	code, stderr = rig.sync(t, "2.0.0-beta.33")
	testassert.Eq(t, code, 0, "%s", stderr)
	testassert.Contains(t, stderr, "microsoft/winget-pkgs already holds these manifests of Dualface.Kander.Beta 2.0.0-beta.33")
	testassert.Eq(t, rig.ref(t, branch), "")
	testassert.Len(t, rig.pulls(t), 0)
}

func TestWingetSelectsOnlyItsOwnPullRequest(t *testing.T) {
	stablePath := wingetStablePath + "2.0.0/x.yaml"
	betaPath := wingetBetaPath + "2.0.0-beta.29/x.yaml"
	for _, tc := range []struct {
		version string
		updated []int
	}{
		{"2.0.1", []int{1, 2}},
		{"2.0.0-beta.33", []int{2}},
	} {
		t.Run(tc.version, func(t *testing.T) {
			t.Parallel()
			rig := newWingetRig(t)
			rig.commit(t, rig.fork, "master", stableBranch, stablePath)
			rig.commit(t, rig.fork, "master", betaBranch, betaPath)
			rig.commit(t, rig.fork, "master", "Dualface.Ullage-1.0.0", "manifests/d/Dualface/Ullage/1.0.0/x.yaml")
			rig.commit(t, rig.fork, "master", wingetBeta+"-fix", betaPath)
			rig.store(t,
				wingetPull(1, stableBranch),
				wingetPull(2, betaBranch),
				wingetPull(3, "Dualface.Ullage-1.0.0"),
				wingetPull(4, wingetBeta+"-fix"),
				wingetPull(5, stableBranch),
				wingetPull(6, betaBranch),
				wingetPull(7, stableBranch),
				wingetPull(8, betaBranch),
			)
			rig.refresh(t)
			prs := rig.pulls(t)
			prs[4].HeadRepository.NameWithOwner = "someone/winget-pkgs"
			prs[5].HeadRepository.NameWithOwner = "someone/winget-pkgs"
			prs[6].BaseRepository.NameWithOwner = wingetFork
			prs[7].BaseRepository.NameWithOwner = wingetFork
			rig.store(t, prs...)
			code, stderr := rig.sync(t, tc.version)
			testassert.Eq(t, code, 0, "%s", stderr)
			for _, num := range tc.updated {
				pkg := wingetBeta
				if num == 1 {
					pkg = wingetStable
				}
				rig.requireBranch(t, pkg, prs[num-1].HeadRefName, tc.version)
			}
			for _, pr := range rig.pulls(t) {
				testassert.Eq(t, strings.HasSuffix(pr.Title, " version "+tc.version), slices.Contains(tc.updated, pr.Number), "pull request %d: %s", pr.Number, pr.Title)
			}
		})
	}
}

func TestWingetRefusesSeveralPullRequests(t *testing.T) {
	t.Run("prerelease with two beta PRs", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.store(t,
			wingetPull(1, betaBranch, wingetBetaPath+"2.0.0-beta.29/x.yaml"),
			wingetPull(2, wingetBeta+"-2.0.0-beta.30", wingetBetaPath+"2.0.0-beta.30/x.yaml"),
		)
		rig.requireUntouched(t, "2.0.0-beta.33", "winget-pkgs/pull/1\n", "winget-pkgs/pull/2\n", "more than one open pull request", wingetBeta)
	})
	t.Run("stable stops before writes when beta has two PRs", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.store(t,
			wingetPull(1, betaBranch, wingetBetaPath+"2.0.0-beta.29/x.yaml"),
			wingetPull(2, wingetBeta+"-2.0.0-beta.30", wingetBetaPath+"2.0.0-beta.30/x.yaml"),
		)
		rig.requireUntouched(t, "2.0.4", "more than one open pull request", wingetBeta)
	})
}

func TestWingetAcceptsAHigherStage(t *testing.T) {
	for _, tc := range []struct{ open, version string }{
		{"2.0.0-beta.9", "2.0.0-beta.10"},
		{"2.0.0-alpha.2", "2.0.0-beta.1"},
		{"2.0.0-beta.2", "2.0.0-rc.1"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			t.Parallel()
			rig := newWingetRig(t)
			rig.commit(t, rig.fork, "master", betaBranch, wingetBetaPath+tc.open+"/x.yaml")
			rig.store(t, wingetPull(1, betaBranch))
			rig.refresh(t)
			code, stderr := rig.sync(t, tc.version)
			testassert.Eq(t, code, 0, "%s", stderr)
			rig.requireBranch(t, wingetBeta, betaBranch, tc.version)
		})
	}
}

func TestWingetRerunsTheSameVersion(t *testing.T) {
	version := "2.0.0-beta.33"
	start := func(t *testing.T) (*wingetRig, string) {
		t.Helper()
		rig := newWingetRig(t)
		rig.oldBetaPR(t)
		code, stderr := rig.sync(t, version)
		testassert.Eq(t, code, 0, "%s", stderr)
		rig.refresh(t)
		return rig, rig.ref(t, betaBranch)
	}
	t.Run("nothing to change", func(t *testing.T) {
		t.Parallel()
		rig, head := start(t)
		prs := rig.pulls(t)
		prs[0].Body = strings.ReplaceAll(prs[0].Body, "\n", "\r\n") + wingetTrailer
		rig.store(t, prs...)
		patches := len(rig.calls(t, "api --method"))
		code, stderr := rig.sync(t, version)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Eq(t, rig.ref(t, betaBranch), head)
		testassert.Len(t, rig.calls(t, "api --method"), patches)
		testassert.True(t, strings.HasSuffix(rig.pulls(t)[0].Body, wingetTrailer), "the added text is gone")
	})
	for name, change := range map[string]func(*wingetPR){
		"old title": func(pr *wingetPR) { pr.Title = "New package: " + wingetBeta + " version 2.0.0-beta.3" },
		"old body":  func(pr *wingetPR) { pr.Body = wingetBody("2.0.0-beta.3") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rig, head := start(t)
			prs := rig.pulls(t)
			change(&prs[0])
			rig.store(t, prs...)
			code, stderr := rig.sync(t, version)
			testassert.Eq(t, code, 0, "%s", stderr)
			testassert.Eq(t, rig.ref(t, betaBranch), head)
			rig.requireOnlyPull(t, betaBranch, "New package", wingetBeta, version)
		})
	}
	t.Run("different manifests", func(t *testing.T) {
		t.Parallel()
		rig, head := start(t)
		rig.setChecksum(t, "A")
		code, stderr := rig.sync(t, version)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.NotEq(t, rig.ref(t, betaBranch), head)
		rig.requireBranch(t, wingetBeta, betaBranch, version)
		manifest := rig.git(t, rig.fork, "show", betaBranch+":"+wingetBetaPath+version+"/"+wingetBeta+".installer.yaml")
		testassert.Contains(t, manifest, strings.Repeat("A", 64))
	})
}

func TestWingetContinuesAfterAnInterruption(t *testing.T) {
	version := "2.0.0-beta.33"
	t.Run("before the title changes", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.oldBetaPR(t)
		code, stderr := rig.sync(t, version, "FAKE_GH_FAIL=api --method")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, wingetBeta)
		testassert.NotContains(t, stderr, "==> done")
		rig.requireBranch(t, wingetBeta, betaBranch, version)
		rig.refresh(t)
		code, stderr = rig.sync(t, version)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "pull:      "+betaURL)
		rig.requireBranch(t, wingetBeta, betaBranch, version)
		rig.requireOnlyPull(t, betaBranch, "New package", wingetBeta, version)
	})
	t.Run("before the pull request exists", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		branch := wingetBeta + "-" + version
		code, stderr := rig.sync(t, version, "FAKE_GH_FAIL=pr create")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, wingetBeta)
		testassert.NotContains(t, stderr, "==> done")
		pushed := rig.ref(t, branch)
		testassert.NotEq(t, pushed, "")
		rig.setChecksum(t, "B")
		code, stderr = rig.sync(t, version)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.NotEq(t, rig.ref(t, branch), pushed)
		rig.requireBranch(t, wingetBeta, branch, version)
		rig.requireOnlyPull(t, branch, "New package", wingetBeta, version)
	})
	t.Run("stable succeeds then beta creation fails and rerun completes", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		code, stderr := rig.sync(t, "2.0.4", "FAKE_GH_FAIL=pr create", "FAKE_GH_FAIL_MATCH="+wingetBeta)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "["+wingetBeta+"]")
		testassert.NotContains(t, stderr, "==> done")
		testassert.Len(t, rig.pulls(t), 1)
		rig.requireBranch(t, wingetStable, wingetStable+"-2.0.4", "2.0.4")
		rig.refresh(t)
		stableHead := rig.ref(t, wingetStable+"-2.0.4")
		createsBefore := len(rig.calls(t, "pr create"))
		patchesBefore := len(rig.calls(t, "api --method"))

		code, stderr = rig.sync(t, "2.0.4")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "==> done")
		testassert.Len(t, rig.pulls(t), 2)
		testassert.Eq(t, rig.ref(t, wingetStable+"-2.0.4"), stableHead)
		testassert.Len(t, rig.calls(t, "pr create"), createsBefore+1)
		testassert.Len(t, rig.calls(t, "api --method"), patchesBefore)
		rig.requireBranch(t, wingetBeta, wingetBeta+"-2.0.4", "2.0.4")
		rig.requirePull(t, wingetStable+"-2.0.4", "New package", wingetStable, "2.0.4")
		rig.requirePull(t, wingetBeta+"-2.0.4", "New package", wingetBeta, "2.0.4")
	})
	t.Run("stable succeeds then beta patch fails and rerun completes", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.store(t,
			rig.seedOpenPR(t, 512785, wingetStable, stableBranch, "2.0.0"),
			rig.seedOpenPR(t, 512786, wingetBeta, betaBranch, "2.0.0-beta.29"),
		)
		rig.refresh(t)
		code, stderr := rig.sync(t, "2.0.4", "FAKE_GH_FAIL=api --method", "FAKE_GH_FAIL_MATCH=pulls/512786")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "["+wingetBeta+"]")
		testassert.NotContains(t, stderr, "==> done")
		rig.refresh(t)
		stableHead, betaHead := rig.ref(t, stableBranch), rig.ref(t, betaBranch)
		code, stderr = rig.sync(t, "2.0.4")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "pull:      "+stableURL)
		testassert.Contains(t, stderr, "pull:      "+betaURL)
		testassert.Eq(t, rig.ref(t, stableBranch), stableHead)
		testassert.Eq(t, rig.ref(t, betaBranch), betaHead)
		rig.requirePull(t, stableBranch, "New package", wingetStable, "2.0.4")
		rig.requirePull(t, betaBranch, "New package", wingetBeta, "2.0.4")
	})
}

func TestWingetReportsFailedSteps(t *testing.T) {
	queryCall := "api graphql"
	for _, tc := range []struct {
		name, fail string
		open       bool
	}{
		{"query", queryCall, true},
		{"query without a pull request", queryCall, false},
		{"fork sync", "repo sync", true},
		{"clone", "repo clone", true},
		{"push of an update", "", true},
		{"push of a new branch", "", false},
		{"creation", "pr create", false},
		{"title and body", "api --method", true},
		{"state after the update", "api repos/microsoft/winget-pkgs/pulls/512786", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newWingetRig(t)
			if tc.open {
				rig.oldBetaPR(t)
			}
			if tc.fail == "" {
				hook := filepath.Join(rig.fork, "hooks", "pre-receive")
				testassert.NoErr(t, os.MkdirAll(filepath.Dir(hook), 0o755))
				testassert.NoErr(t, os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755))
			}
			refs, prs := rig.git(t, rig.fork, "show-ref"), rig.pulls(t)
			code, stderr := rig.sync(t, "2.0.0-beta.33", "FAKE_GH_FAIL="+tc.fail)
			testassert.NotEq(t, code, 0)
			testassert.NotContains(t, stderr, "==> done")
			if tc.fail == queryCall {
				rig.requireNoWriteCalls(t)
			}
			if slices.Contains([]string{queryCall, "repo sync", "repo clone", ""}, tc.fail) {
				testassert.Eq(t, rig.git(t, rig.fork, "show-ref"), refs, "fork refs")
				testassert.DeepEq(t, rig.pulls(t), prs)
			}
		})
	}
	t.Run("answer without pull requests", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		writeTestFile(t, filepath.Join(rig.state, "prs.json"), "")
		rig.requireUntouched(t, "2.0.0-beta.33", "could not read the open pull requests")
	})
}

func TestWingetKeepsConcurrentChanges(t *testing.T) {
	t.Run("branch pushed after the query", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.oldBetaPR(t)
		rig.commit(t, rig.fork, betaBranch, "other", wingetBetaPath+"2.0.0-beta.29/other.yaml")
		other, before := rig.ref(t, "other"), rig.pulls(t)
		rig.hook(t, "api-graphql", `git -C "$FAKE_FORK" update-ref "refs/heads/`+betaBranch+`" `+other)
		code, stderr := rig.sync(t, "2.0.0-beta.33")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "["+wingetBeta+"] could not push to dualface/winget-pkgs")
		testassert.Eq(t, rig.ref(t, betaBranch), other)
		testassert.DeepEq(t, rig.pulls(t), before)
	})
	t.Run("pull request closed during the update", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.oldBetaPR(t)
		rig.hook(t, "api---method", `jq 'map(.state = "closed")' "$FAKE_STATE/prs.json" >"$FAKE_STATE/closed"
mv "$FAKE_STATE/closed" "$FAKE_STATE/prs.json"`)
		code, stderr := rig.sync(t, "2.0.0-beta.33")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, betaURL+" is no longer open; run this again")
		testassert.NotContains(t, stderr, "==> done")
	})
}

func TestWingetRefusesUnexpectedFiles(t *testing.T) {
	version := wingetBetaPath + "2.0.0-beta.29/"
	var many []string
	for i := range 21 {
		many = append(many, fmt.Sprintf("%s%d.yaml", version, i))
	}
	for name, paths := range map[string][]string{
		"no files":         nil,
		"two versions":     {version + "x.yaml", wingetBetaPath + "2.0.0-beta.30/x.yaml"},
		"other package":    {version + "x.yaml", "manifests/d/Dualface/Ullage/1.0.0/x.yaml"},
		"only the package": {wingetStablePath + "2.0.0/x.yaml"},
		"no version":       {wingetBetaPath + "x.yaml"},
		"nested directory": {version + "sub/x.yaml"},
		"unknown stage":    {wingetBetaPath + "2.1.0-preview.1/x.yaml"},
		"too many files":   many,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rig := newWingetRig(t)
			pr := wingetPull(512786, betaBranch, paths...)
			pr.Files.Nodes = pr.Files.Nodes[:min(len(paths), 20)]
			rig.store(t, pr)
			rig.requireUntouched(t, "2.0.0-beta.33", betaURL, "exactly one version directory")
		})
	}
	for name, path := range map[string]string{
		"stable package with beta subdir files": version + "x.yaml",
		"stable package with prerelease dir":    wingetStablePath + "2.0.0-beta.1/x.yaml",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rig := newWingetRig(t)
			rig.store(t, wingetPull(512786, stableBranch, path))
			rig.requireUntouched(t, "2.0.1", betaURL, "exactly one version directory")
		})
	}
}

func TestWingetRefusesUnknownUpstreamVersions(t *testing.T) {
	for _, tc := range []struct{ name, version, badPath, pkg string }{
		{"stable prerelease directory", "2.0.1", wingetStablePath + "2.0.0-beta.1/x.yaml", wingetStable},
		{"beta unknown stage", "2.0.1", wingetBetaPath + "2.1.0-preview.1/x.yaml", wingetBeta},
		{"nested beta inside beta", "2.0.1-beta.1", wingetBetaPath + "Beta/x.yaml", wingetBeta},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newWingetRig(t)
			rig.commit(t, rig.upstream, "master", "master", tc.badPath)
			code, stderr := rig.sync(t, tc.version)
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, "["+tc.pkg+"] unexpected version directory")
			testassert.NotContains(t, stderr, "==> done")
			testassert.Len(t, rig.pulls(t), 0)
			testassert.Len(t, rig.calls(t, "pr create"), 0)
		})
	}
}

func TestWingetDryRunDualChannel(t *testing.T) {
	t.Run("stable prints both channels without prerelease notes", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.setChecksum(t, "a")
		code, stdout, stderr := rig.dryRun(t, "v2.1.0")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Len(t, rig.calls(t, ""), 0)
		for _, want := range []string{
			"package: Dualface.Kander\npath: manifests/d/Dualface/Kander/2.1.0\naction: submit\n",
			"package: Dualface.Kander.Beta\npath: manifests/d/Dualface/Kander/Beta/2.1.0\naction: submit\n",
			"PackageIdentifier: Dualface.Kander\nPackageVersion: 2.1.0\n",
			"PackageIdentifier: Dualface.Kander.Beta\nPackageVersion: 2.1.0\n",
			"InstallerSha256: " + strings.Repeat("A", 64),
		} {
			testassert.Contains(t, stdout, want)
		}
		testassert.NotContains(t, stdout, "Prerelease")
	})
	t.Run("existing tree skips newer beta and submits stable", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		tree := t.TempDir()
		for _, dir := range []string{
			filepath.Join(tree, wingetStablePath, "2.0.3"),
			filepath.Join(tree, wingetBetaPath, "2.1.0-beta.1"),
		} {
			testassert.NoErr(t, os.MkdirAll(dir, 0o755))
		}
		code, stdout, stderr := rig.dryRun(t, "--existing-tree", tree, "v2.0.4")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stdout, "package: Dualface.Kander\npath: manifests/d/Dualface/Kander/2.0.4\npr_kind: New version\naction: submit\n")
		testassert.Contains(t, stdout, "package: Dualface.Kander.Beta\npath: manifests/d/Dualface/Kander/Beta/2.0.4\npr_kind: New version\naction: skip\nskip_reason: ")
		testassert.Contains(t, stdout, "already has newer version 2.1.0-beta.1 than 2.0.4")
		testassert.NotContains(t, stdout, "----- Dualface.Kander.Beta.yaml -----")
	})
	t.Run("existing tree skips identical manifests", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		code, stderr := rig.sync(t, "2.0.0-beta.33")
		testassert.Eq(t, code, 0, "%s", stderr)
		tree := t.TempDir()
		dest := filepath.Join(tree, wingetBetaPath, "2.0.0-beta.33")
		testassert.NoErr(t, os.MkdirAll(dest, 0o755))
		for _, suffix := range []string{".yaml", ".installer.yaml", ".locale.en-US.yaml"} {
			name := wingetBeta + suffix
			content := rig.git(t, rig.fork, "show", wingetBeta+"-2.0.0-beta.33:"+wingetBetaPath+"2.0.0-beta.33/"+name)
			writeTestFile(t, filepath.Join(dest, name), content)
		}
		code, stdout, stderr := rig.dryRun(t, "--existing-tree", tree, "v2.0.0-beta.33")
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stdout, "action: skip\nskip_reason: ")
		testassert.Contains(t, stdout, "already holds these manifests of Dualface.Kander.Beta 2.0.0-beta.33")
	})
	t.Run("existing tree rejects unknown version", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		tree := t.TempDir()
		testassert.NoErr(t, os.MkdirAll(filepath.Join(tree, wingetBetaPath, "2.1.0-dev.1"), 0o755))
		code, _, stderr := rig.dryRun(t, "--existing-tree", tree, "v2.1.0-beta.1")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "["+wingetBeta+"] unexpected version directory")
	})
}

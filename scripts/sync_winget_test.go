package scripts

import (
	"encoding/json"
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
	wingetBeta     = "Dualface.Kander.Beta"
	wingetStable   = "Dualface.Kander"
	wingetBetaPath = "manifests/d/Dualface/Kander/Beta/"
	wingetFork     = "dualface/winget-pkgs"
	wingetUpstream = "microsoft/winget-pkgs"
	wingetTrailer  = "\n ###### Microsoft Reviewers: [Open in CodeFlow](https://example.invalid)"
	betaBranch     = wingetBeta + "-2.0.0-beta.29"
	betaURL        = "https://github.com/microsoft/winget-pkgs/pull/512786"
	createdURL     = "https://github.com/microsoft/winget-pkgs/pull/900"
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

func (r *wingetRig) hook(t *testing.T, call, script string) {
	t.Helper()
	writeTestFile(t, filepath.Join(r.state, "after-"+call), "set -e\n"+script+"\n")
}

func (r *wingetRig) oldBetaPR(t *testing.T) {
	t.Helper()
	var paths []string
	for _, suffix := range []string{".yaml", ".installer.yaml", ".locale.en-US.yaml"} {
		paths = append(paths, wingetBetaPath+"2.0.0-beta.29/"+wingetBeta+suffix)
	}
	r.commit(t, r.fork, "master", betaBranch, paths...)
	pr := wingetPull(512786, betaBranch)
	pr.Title = "New package: " + wingetBeta + " version 2.0.0-beta.29"
	pr.Body = wingetBody("2.0.0-beta.29") + wingetTrailer
	r.store(t, pr)
	r.refresh(t)
}

func (r *wingetRig) requireBranch(t *testing.T, branch, version string) {
	t.Helper()
	packageID, dir := wingetStable, "manifests/d/Dualface/Kander/"+version+"/"
	if strings.Contains(version, "-") {
		packageID, dir = wingetBeta, wingetBetaPath+version+"/"
	}
	var want []string
	for _, suffix := range []string{".installer.yaml", ".locale.en-US.yaml", ".yaml"} {
		want = append(want, "A\t"+dir+packageID+suffix)
	}
	upstream := strings.TrimSpace(r.git(t, r.upstream, "rev-parse", "master"))
	testassert.Eq(t, strings.TrimSpace(r.git(t, r.fork, "rev-parse", branch+"^")), upstream, "parent of %s", branch)
	testassert.DeepEq(t, strings.Split(strings.TrimSpace(r.git(t, r.fork, "diff", "--name-status", upstream, branch)), "\n"), want)
	testassert.Contains(t, r.git(t, r.fork, "show", branch+":"+dir+packageID+".yaml"), "PackageVersion: "+version+"\n")
}

func (r *wingetRig) requireOnlyPull(t *testing.T, branch, kind, packageID, version string) {
	t.Helper()
	prs := r.pulls(t)
	testassert.Len(t, prs, 1)
	testassert.Eq(t, prs[0].HeadRefName, branch)
	testassert.Eq(t, prs[0].Title, kind+": "+packageID+" version "+version)
	testassert.True(t, strings.HasPrefix(prs[0].Body, wingetBody(version)), "body: %s", prs[0].Body)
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
	rig.requireBranch(t, betaBranch, "2.0.0-beta.33")
	rig.requireOnlyPull(t, betaBranch, "New package", wingetBeta, "2.0.0-beta.33")
	testassert.Eq(t, rig.ref(t, wingetBeta+"-2.0.0-beta.33"), "")

	rig.commit(t, rig.upstream, "master", "master", wingetBetaPath+"2.0.0-beta.1/x.yaml")
	rig.refresh(t)
	code, stderr = rig.sync(t, "2.0.0-beta.34")
	testassert.Eq(t, code, 0, "%s", stderr)
	rig.requireBranch(t, betaBranch, "2.0.0-beta.34")
	rig.requireOnlyPull(t, betaBranch, "New version", wingetBeta, "2.0.0-beta.34")
	testassert.Len(t, rig.calls(t, "pr create"), 0)
}

func TestWingetCreatesAPullRequest(t *testing.T) {
	for _, tc := range []struct{ name, version, packageID, upstream, kind string }{
		{"new prerelease package", "2.0.0-beta.33", wingetBeta, "", "New package"},
		{"known prerelease package", "2.0.0-beta.33", wingetBeta, wingetBetaPath + "2.0.0-beta.1/x.yaml", "New version"},
		{"new stable package", "2.0.0", wingetStable, wingetBetaPath + "2.0.0-beta.1/x.yaml", "New package"},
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
			branch := tc.packageID + "-" + tc.version
			rig.requireBranch(t, branch, tc.version)
			rig.requireOnlyPull(t, branch, tc.kind, tc.packageID, tc.version)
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
	stablePath := "manifests/d/Dualface/Kander/2.0.0/x.yaml"
	betaPath := wingetBetaPath + "2.0.0-beta.29/x.yaml"
	for _, tc := range []struct {
		version string
		number  int
	}{{"2.0.1", 1}, {"2.0.0-beta.33", 2}} {
		t.Run(tc.version, func(t *testing.T) {
			t.Parallel()
			rig := newWingetRig(t)
			rig.commit(t, rig.fork, "master", wingetStable+"-2.0.0", stablePath)
			rig.commit(t, rig.fork, "master", betaBranch, betaPath)
			rig.commit(t, rig.fork, "master", "Dualface.Ullage-1.0.0", "manifests/d/Dualface/Ullage/1.0.0/x.yaml")
			rig.commit(t, rig.fork, "master", wingetBeta+"-fix", betaPath)
			rig.store(t,
				wingetPull(1, wingetStable+"-2.0.0"),
				wingetPull(2, betaBranch),
				wingetPull(3, "Dualface.Ullage-1.0.0"),
				wingetPull(4, wingetBeta+"-fix"),
				wingetPull(5, wingetStable+"-2.0.0"),
				wingetPull(6, betaBranch),
				wingetPull(7, wingetStable+"-2.0.0"),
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
			rig.requireBranch(t, prs[tc.number-1].HeadRefName, tc.version)
			for i, pr := range rig.pulls(t) {
				testassert.Eq(t, strings.HasSuffix(pr.Title, " version "+tc.version), i == tc.number-1, "pull request %d: %s", pr.Number, pr.Title)
			}
		})
	}
}

func TestWingetRefusesSeveralPullRequests(t *testing.T) {
	t.Parallel()
	rig := newWingetRig(t)
	rig.store(t,
		wingetPull(1, betaBranch, wingetBetaPath+"2.0.0-beta.29/x.yaml"),
		wingetPull(2, wingetBeta+"-2.0.0-beta.30", wingetBetaPath+"2.0.0-beta.30/x.yaml"),
	)
	rig.requireUntouched(t, "2.0.0-beta.33", "winget-pkgs/pull/1\n", "winget-pkgs/pull/2\n", "more than one open pull request")
}

func TestWingetRefusesAnOlderVersion(t *testing.T) {
	for _, tc := range []struct{ open, version string }{
		{"2.0.0-beta.10", "2.0.0-beta.9"},
		{"2.0.0-beta.1", "2.0.0-alpha.2"},
		{"2.0.0-rc.1", "2.0.0-beta.2"},
		{"2.0.0-beta.34", "2.0.0-beta.33"},
		{"2.10.0", "2.9.0"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			t.Parallel()
			rig := newWingetRig(t)
			packageID, dir := wingetStable, "manifests/d/Dualface/Kander/"
			if strings.Contains(tc.version, "-") {
				packageID, dir = wingetBeta, wingetBetaPath
			}
			pr := wingetPull(1, packageID+"-1.0.0", dir+tc.open+"/x.yaml")
			pr.Title = "New package: " + packageID + " version " + tc.version
			rig.store(t, pr)
			rig.requireUntouched(t, tc.version, "already submits "+tc.open+", which is newer than "+tc.version)
		})
	}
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
			rig.requireBranch(t, betaBranch, tc.version)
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
		rig.requireBranch(t, betaBranch, version)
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
		testassert.NotContains(t, stderr, "==> done")
		rig.requireBranch(t, betaBranch, version)
		rig.refresh(t)
		code, stderr = rig.sync(t, version)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "pull:      "+betaURL)
		rig.requireBranch(t, betaBranch, version)
		rig.requireOnlyPull(t, betaBranch, "New package", wingetBeta, version)
	})
	t.Run("before the pull request exists", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		branch := wingetBeta + "-" + version
		code, stderr := rig.sync(t, version, "FAKE_GH_FAIL=pr create")
		testassert.NotEq(t, code, 0)
		testassert.NotContains(t, stderr, "==> done")
		pushed := rig.ref(t, branch)
		testassert.NotEq(t, pushed, "")
		rig.setChecksum(t, "B")
		code, stderr = rig.sync(t, version)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.NotEq(t, rig.ref(t, branch), pushed)
		rig.requireBranch(t, branch, version)
		rig.requireOnlyPull(t, branch, "New package", wingetBeta, version)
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
		testassert.Contains(t, stderr, "could not push to dualface/winget-pkgs")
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
		"only the package": {"manifests/d/Dualface/Kander/2.0.0/x.yaml"},
		"no version":       {wingetBetaPath + "x.yaml"},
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
	t.Run("stable package with prerelease files", func(t *testing.T) {
		t.Parallel()
		rig := newWingetRig(t)
		rig.store(t, wingetPull(512786, wingetStable+"-2.0.0", version+"x.yaml"))
		rig.requireUntouched(t, "2.0.1", betaURL, "exactly one version directory")
	})
}

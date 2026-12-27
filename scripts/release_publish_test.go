package scripts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func resumeCommand(options string) string {
	return "KANDER_SIGN_HOST=" + signHost + " scripts/release.sh --resume " + options
}

func (r *gateRig) replaceAfterSleep(t *testing.T, name, content string) {
	t.Helper()
	dir := filepath.Join(r.state, "after-sleep")
	testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	writeTestFile(t, filepath.Join(dir, name), content)
}

func (r *gateRig) requireNoReleaseWrites(t *testing.T) {
	t.Helper()
	for _, prefix := range []string{"codesign", "xcrun", "ssh", "scp", "release create", "release upload", "release edit", "api --method"} {
		testassert.Len(t, r.calls(t, prefix), 0, "%s calls", prefix)
	}
}

func TestReleasePublishesSignedPackages(t *testing.T) {
	requireReleaseTools(t)
	for _, tc := range []struct {
		name, version, create, edit string
	}{
		{"stable", gateVersion, "--draft --verify-tag --title kander 2.0.0 --generate-notes", "--draft=false --verify-tag --prerelease=false --latest"},
		{"prerelease", gatePrerelease, "--draft --verify-tag --title kander 2.0.0-beta.1 --generate-notes --prerelease", "--draft=false --verify-tag --prerelease --latest=false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newGateRigOn(t, "main", tc.version)
			code, stderr := rig.run(t, nil, tc.version)
			testassert.Eq(t, code, 0, "%s", stderr)
			rig.requireSignedRelease(t)
			testassert.NotContains(t, stderr, "PRIVATE-TOOL-DIAGNOSTIC")
			testassert.Len(t, rig.calls(t, "xcrun notarytool history"), 1)
			testassert.Len(t, rig.calls(t, "xcrun notarytool submit"), 2)
			testassert.Len(t, rig.calls(t, "xcrun stapler validate"), 2)
			testassert.Len(t, rig.calls(t, "codesign --verify --strict --check-notarization"), 2)
			formulas := []string{"Formula/kander.rb", "Formula/kander-beta.rb"}
			if tc.version == gatePrerelease {
				formulas = []string{"Formula/kander-beta.rb"}
			}
			for _, formula := range formulas {
				body, ok := rig.tapFile(t, formula)
				testassert.True(t, ok, "missing %s", formula)
				for _, arch := range []string{"arm64", "amd64"} {
					name := "kander-darwin-" + arch + ".tar.gz"
					testassert.Contains(t, body, `sha256 "`+fileSHA(t, filepath.Join(rig.state, "assets", name))+`"`)
				}
			}
			for _, arch := range []string{"arm64", "amd64"} {
				testassert.Contains(t, stderr, arch+" Accepted id=12345678-1234-1234-abcd-123456789abc kander-sha256=")
			}
			testassert.DeepEq(t, rig.calls(t, "release create"), []string{"release create " + tc.version + " --repo dualface/kander " + tc.create})
			testassert.DeepEq(t, rig.calls(t, "release edit"), []string{"release edit " + tc.version + " --repo dualface/kander " + tc.edit})
			testassert.Len(t, rig.calls(t, "release upload"), 1)
			testassert.Contains(t, strings.Join(rig.calls(t, "run list --repo dualface/kander --workflow release.yml"), "\n"), "--commit "+rig.head(t))
			testassert.NotContains(t, stderr, "--resume")
			rig.requireNoLeftovers(t)
		})
	}
}

func TestReleaseNeedsTheSigningHostBeforeTheTag(t *testing.T) {
	requireReleaseTools(t)
	for _, tc := range []struct{ name, env, want string }{
		{"no profile", "KANDER_NOTARY_PROFILE=", "KANDER_NOTARY_PROFILE is not set"},
		{"no notarytool", "FAKE_NOTARY=missing-notarytool", "missing Xcode tool: notarytool"},
		{"no stapler", "FAKE_NOTARY=missing-stapler", "missing Xcode tool: stapler"},
		{"unusable profile", "FAKE_NOTARY=bad-profile", "notarytool history failed"},
		{"no host", "KANDER_SIGN_HOST=", "KANDER_SIGN_HOST is not set"},
		{"unreachable host", "FAKE_SSH_FAIL=1", "Connection refused"},
		{"no desktop login", "FAKE_OSASCRIPT_FAIL=1", "nobody is logged in"},
		{"no identity", "FAKE_CODESIGN_PROBE=no-identity", "no identity found"},
		{"wrong identity", "FAKE_CODESIGN_PROBE=wrong-authority", "is not signed with a Developer ID Application certificate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newGateRig(t)
			code, stderr := rig.release(t, []string{tc.env}, gateVersion)
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, tc.want)
			testassert.Contains(t, stderr, "no tag was created")
			testassert.NotContains(t, stderr, "PRIVATE-TOOL-DIAGNOSTIC")
			testassert.Len(t, rig.calls(t, "xcrun notarytool submit"), 0)
			testassert.Eq(t, rig.localTags(t)+rig.originTags(t), "", "tags")
			testassert.Eq(t, rig.releaseState(t), "none", "release")
			rig.requireNoLeftovers(t)
		})
	}
}

func TestReleaseResumesAfterFailure(t *testing.T) {
	requireReleaseTools(t)
	hashFailure := "FAKE_SHA_CONTENT=zip of kander-windows-amd64.zip\nFAKE_SHA_FAIL="
	for _, tc := range []struct{ name, env, want, state string }{
		{"hash for checksums.txt", hashFailure + "3", "could not hash kander-windows-amd64.zip", "none"},
		{"hashes of the uploaded package", hashFailure + "4 5", "could not hash kander-windows-amd64.zip from the draft release", "draft"},
		{"signature check", "FAKE_CODESIGN=invalid", "the macOS packages are not signed", "none"},
		{"interrupted notarization", "FAKE_NOTARY=interrupted", "amd64: notarytool submit failed", "none"},
		{"draft creation", "FAKE_GH_FAIL=release create", "could not create the draft release", "none"},
		{"upload", "FAKE_GH_FAIL=release upload", "could not upload the packages", "draft"},
		{"partial upload", "FAKE_UPLOAD_LIMIT=3", "could not upload the packages", "draft"},
		{"uploaded package check", "FAKE_CORRUPT_UPLOAD=kander-linux-amd64.tar.gz", "kander-linux-amd64.tar.gz in the draft release v2.0.0 differs", "draft"},
		{"publishing", "FAKE_GH_FAIL=release edit", "could not publish v2.0.0", "draft"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newGateRig(t)
			code, stderr := rig.release(t, strings.Split(tc.env, "\n"), gateVersion)
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, tc.want)
			testassert.Contains(t, stderr, "is tagged but not published")
			if tc.name != "publishing" {
				testassert.Len(t, rig.calls(t, "release edit"), 0)
			}
			testassert.Contains(t, stderr, resumeCommand("--skip-tap v2.0.0\n"))
			testassert.Eq(t, rig.releaseState(t), tc.state, "release after the failure")
			writeTestFile(t, filepath.Join(rig.state, "assets", "stray.txt"), "left over")
			if tc.state == "none" {
				testassert.NoErr(t, os.Remove(filepath.Join(rig.state, "assets", "stray.txt")))
			}

			code, stderr = rig.release(t, nil, "--resume", gateVersion)
			testassert.Eq(t, code, 0, "%s", stderr)
			rig.requireSignedRelease(t)
			testassert.Len(t, rig.calls(t, "run download 500"), 4, "artifact downloads")
			if tc.name == "interrupted notarization" {
				testassert.Len(t, rig.calls(t, "xcrun notarytool submit"), 4)
			}
			rig.requireNoLeftovers(t)
		})
	}
}

func TestReleaseConfirmsWhetherItWasPublished(t *testing.T) {
	requireReleaseTools(t)
	for _, tc := range []struct{ name, env, unreadable string }{
		{"lost response", "FAKE_LOST_PUBLISH=1", ""},
		{"state unreadable once", "", "1\n"},
		{"lost response and state unreadable once", "FAKE_LOST_PUBLISH=1", "1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newGateRig(t)
			writeTestFile(t, filepath.Join(rig.state, "unreadable"), tc.unreadable)
			code, stderr := rig.release(t, []string{tc.env}, gateVersion)
			testassert.Eq(t, code, 0, "%s", stderr)
			testassert.NotContains(t, stderr, "--resume")
			rig.requireSignedRelease(t)
		})
	}
	t.Run("state stays unreadable", func(t *testing.T) {
		t.Parallel()
		rig := newGateRig(t)
		writeTestFile(t, filepath.Join(rig.state, "unreadable"), strings.Repeat("1\n", 5))
		code, stderr := rig.release(t, []string{"FAKE_LOST_PUBLISH=1"}, gateVersion)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "could not confirm whether v2.0.0 was published")
		testassert.Contains(t, stderr, "gh release view v2.0.0 --repo dualface/kander --json isDraft")
		testassert.NotContains(t, stderr, "is tagged but not published")
		testassert.Contains(t, stderr, resumeCommand("--skip-tap v2.0.0\n"))
		uploads := len(rig.calls(t, "release upload"))
		code, stderr = rig.release(t, nil, "--resume", gateVersion)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "already published")
		testassert.Len(t, rig.calls(t, "release upload"), uploads)
		rig.requireSignedRelease(t)
	})
}

func TestReleaseResumeStopsWithoutUsableBuild(t *testing.T) {
	requireReleaseTools(t)
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, rig *gateRig)
		want  string
	}{
		{"expired artifact", func(t *testing.T, rig *gateRig) {
			writeTestFile(t, filepath.Join(rig.state, "expired"), "true\n")
		}, "has expired or is missing"},
		{"missing artifact", func(t *testing.T, rig *gateRig) {
			writeTestFile(t, filepath.Join(rig.state, "expired"), "")
		}, "has expired or is missing"},
		{"failed build", func(t *testing.T, rig *gateRig) {
			writeTestFile(t, filepath.Join(rig.state, "build"), "500\t@HEAD@\t@TAG@\tcompleted\tfailure\n")
		}, "the build of v2.0.0 ended with failure"},
		{"changed package", func(t *testing.T, rig *gateRig) {
			writeTestFile(t, filepath.Join(rig.state, "artifact", "kander-windows-arm64.zip"), "changed")
		}, "kander-windows-arm64.zip does not match checksums.txt"},
		{"missing package", func(t *testing.T, rig *gateRig) {
			testassert.NoErr(t, os.Remove(filepath.Join(rig.state, "artifact", "kander-linux-arm64.tar.gz")))
		}, "kander-linux-arm64.tar.gz is missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newGateRig(t)
			rig.pushTag(t, gateVersion)
			writePackages(t, filepath.Join(rig.state, "assets"), releasePackages)
			writeTestFile(t, filepath.Join(rig.state, "release"), "draft\n")
			tc.setup(t, rig)
			code, stderr := rig.release(t, nil, "--resume", gateVersion)
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, tc.want)
			testassert.Contains(t, stderr, resumeCommand("--skip-tap v2.0.0"))
			testassert.Eq(t, rig.releaseState(t), "draft")
			rig.requireNoReleaseWrites(t)
			rig.requireNoLeftovers(t)
		})
	}
}

func TestReleaseWaitsForTheBuildOfTheTaggedCommit(t *testing.T) {
	requireReleaseTools(t)
	rig := newGateRig(t)
	writeTestFile(t, filepath.Join(rig.state, "build"), strings.Join([]string{
		"501\t0123456789abcdef0123456789abcdef01234567\t@TAG@\tcompleted\tsuccess",
		"502\t@HEAD@\tv2.0.0-rc.1\tcompleted\tsuccess",
		"500\t@HEAD@\t@TAG@\tin_progress\t",
	}, "\n")+"\n")
	rig.replaceAfterSleep(t, "build", buildPassed)
	code, stderr := rig.release(t, nil, gateVersion)
	testassert.Eq(t, code, 0, "%s", stderr)
	testassert.Contains(t, stderr, "still building")
	testassert.Len(t, rig.calls(t, "run download"), 2)
	testassert.Len(t, rig.calls(t, "run download 500"), 2)
	rig.requireSignedRelease(t)
}

func TestReleaseResumeOnlyChecksAPublishedRelease(t *testing.T) {
	requireReleaseTools(t)
	t.Run("matching packages", func(t *testing.T) {
		t.Parallel()
		rig := newGateRig(t)
		rig.publishUnsigned(t)
		writeTestFile(t, filepath.Join(rig.state, "assets", "kander_2.0.0.0.msixbundle"), "bundle")
		tapBefore := rig.tapHead(t)
		code, stderr := rig.run(t, nil, "--resume", gateVersion)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "already published and its packages match checksums.txt")
		testassert.Eq(t, rig.tapHead(t), tapBefore)
		rig.requireNoReleaseWrites(t)
		rig.requireNoLeftovers(t)
	})
	t.Run("different package", func(t *testing.T) {
		t.Parallel()
		rig := newGateRig(t)
		rig.publishUnsigned(t)
		writeTestFile(t, filepath.Join(rig.state, "assets", "kander-darwin-arm64.tar.gz"), "changed")
		code, stderr := rig.run(t, nil, "--resume", gateVersion)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "kander-darwin-arm64.tar.gz does not match checksums.txt")
		testassert.NotContains(t, stderr, "is tagged but not published")
		rig.requireNoReleaseWrites(t)
	})
}

func TestReleaseResumeRejectsOtherModes(t *testing.T) {
	requireReleaseTools(t)
	rig := newGateRig(t)
	for _, option := range []string{"--skip-tag", "--dry-run"} {
		code, stderr := rig.run(t, nil, "--resume", option, gateVersion)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "--resume cannot be combined with")
	}
}

func TestDraftIsNotAPublishedRelease(t *testing.T) {
	requireReleaseTools(t)
	draftRig := func(t *testing.T) *gateRig {
		rig := newGateRig(t)
		rig.publishUnsigned(t)
		writeTestFile(t, filepath.Join(rig.state, "release"), "draft\n")
		return rig
	}
	t.Run("release.sh --skip-tag waits", func(t *testing.T) {
		t.Parallel()
		rig := draftRig(t)
		rig.replaceAfterSleep(t, "release", "published\n")
		code, stderr := rig.run(t, nil, "--skip-tag", gateVersion)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "not published yet")
		testassert.Eq(t, rig.tapSubject(t), "kander, kander-beta 2.0.0")
		rig.requireNoReleaseWrites(t)
	})
	t.Run("sync-winget.sh waits", func(t *testing.T) {
		t.Parallel()
		rig := draftRig(t)
		rig.replaceAfterSleep(t, "release", "published\n")
		code, stderr := rig.script(t, nil, "sync-winget.sh", "--dry-run", gateVersion)
		testassert.Eq(t, code, 0, "%s", stderr)
		testassert.Contains(t, stderr, "not published yet")
	})
	t.Run("sync-winget.sh --skip-wait refuses", func(t *testing.T) {
		t.Parallel()
		rig := draftRig(t)
		code, stderr := rig.script(t, nil, "sync-winget.sh", "--skip-wait", "--dry-run", gateVersion)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "release v2.0.0 is a draft")
	})
}

func TestReleaseNotaryFailureStopsBeforeUpload(t *testing.T) {
	requireReleaseTools(t)
	for _, tc := range []struct{ mode, arch, want string }{
		{"rejected", "arm64", "status missing or not Accepted"},
		{"pending", "amd64", "status missing or not Accepted"},
		{"missing-status", "amd64", "status missing or not Accepted"},
		{"missing-id", "amd64", "missing submission ID"},
		{"bad-id", "amd64", "missing submission ID"},
		{"malformed", "amd64", "invalid notarytool JSON"},
		{"multiple", "amd64", "invalid notarytool JSON"},
		{"request", "amd64", "submit failed"},
		{"failed-with-json", "arm64", "submit failed"},
		{"timeout", "amd64", "timed out (exit 124)"},
		{"staple", "amd64", "stapler staple failed"},
		{"validate", "amd64", "stapler validate failed after extraction"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			rig := newGateRig(t)
			rig.pushTag(t, gateVersion)
			writeTestFile(t, filepath.Join(rig.state, "release"), "draft\n")
			writeTestFile(t, filepath.Join(rig.state, "assets", "old"), "original")
			code, stderr := rig.release(t, []string{"FAKE_NOTARY=" + tc.mode, "FAKE_FAIL_ARCH=" + tc.arch}, "--resume", gateVersion)
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, tc.arch+": ")
			testassert.Contains(t, stderr, tc.want)
			testassert.NotContains(t, stderr, "PRIVATE-TOOL-DIAGNOSTIC")
			testassert.Eq(t, rig.releaseState(t), "draft")
			for _, prefix := range []string{"release create", "release upload", "release edit", "api --method"} {
				testassert.Len(t, rig.calls(t, prefix), 0, "%s calls", prefix)
			}
			rig.requireRemoteDirsRemoved(t)
			rig.requireNoLeftovers(t)
		})
	}
}

func TestReleaseDryRunSkipsNotarization(t *testing.T) {
	requireReleaseTools(t)
	rig := newGateRig(t)
	rig.publishUnsigned(t)
	tap := rig.tapHead(t)
	code, stderr := rig.run(t, []string{"KANDER_NOTARY_PROFILE="}, "--dry-run", gateVersion)
	testassert.Eq(t, code, 0, "%s", stderr)
	testassert.Eq(t, rig.tapHead(t), tap)
	testassert.Eq(t, rig.localTags(t)+rig.originTags(t), "")
	rig.requireNoReleaseWrites(t)
}

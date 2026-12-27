package scripts

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

const signTestIdentifier = "io.github.dualface.kander.signtest"

var remoteDirPattern = regexp.MustCompile(`/tmp/kander-sign\.[A-Za-z0-9]+`)

func (r *gateRig) signDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(r.work, "packages")
	testassert.NoErr(t, os.Mkdir(dir, 0o755))
	writePackages(t, dir, []string{"kander-darwin-amd64.tar.gz", "kander-darwin-arm64.tar.gz"})
	return dir
}

func (r *gateRig) requireRemoteDirsRemoved(t *testing.T) {
	t.Helper()
	for _, call := range r.calls(t, "scp") {
		dir := remoteDirPattern.FindString(call)
		testassert.NotEq(t, dir, "", "%s", call)
		_, err := os.Lstat(dir)
		testassert.True(t, errors.Is(err, os.ErrNotExist), "%s still exists", dir)
	}
}

func TestSignMacOSReplacesBothArchives(t *testing.T) {
	requireReleaseTools(t)
	rig := newGateRig(t)
	dir := rig.signDir(t)
	code, stderr := rig.script(t, nil, "sign-macos.sh", "--version", "2.0.0-beta.1", "--identifier", signTestIdentifier, dir)
	testassert.Eq(t, code, 0, "%s", stderr)
	for _, name := range []string{"kander-darwin-amd64.tar.gz", "kander-darwin-arm64.tar.gz"} {
		requireSignedArchive(t, filepath.Join(dir, name), signTestIdentifier, "2.0.0-beta.1")
	}
	entries, err := os.ReadDir(dir)
	testassert.NoErr(t, err)
	testassert.Len(t, entries, 3)
	testassert.True(t, len(rig.calls(t, "scp")) > 0, "nothing was copied")
	rig.requireRemoteDirsRemoved(t)
	rig.requireNoLeftovers(t)
}

func TestSignMacOSFailureKeepsTheArchives(t *testing.T) {
	requireReleaseTools(t)
	for _, tc := range []struct{ name, env, want string }{
		{"unreachable host", "FAKE_SSH_FAIL=1", "Connection refused"},
		{"no identity", "FAKE_CODESIGN=no-identity", "codesign failed for"},
		{"invalid signature", "FAKE_CODESIGN=invalid", "is not valid"},
		{"wrong team", "FAKE_CODESIGN=wrong-team", "is not signed by team 73D5UVY728"},
		{"wrong identifier", "FAKE_CODESIGN=wrong-identifier", "is not io.github.dualface.kander"},
		{"wrong certificate", "FAKE_CODESIGN=wrong-authority", "Developer ID Application certificate"},
		{"missing Hardened Runtime", "FAKE_CODESIGN=no-runtime", "lacks Hardened Runtime"},
		{"damaged transfer", "FAKE_TRANSFER_CHANGE=1", "amd64.tar.gz changed on the way"},
		{"online check", "FAKE_CODESIGN=offline", "online notarization check failed"},
		{"changed binary", "FAKE_NOTARY=changed", "differs from the notarized input"},
		{"no secure timestamp", "FAKE_CODESIGN=no-timestamp", "has no secure timestamp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newGateRig(t)
			rig.pushTag(t, gateVersion)
			dir := rig.signDir(t)
			before := fileSHA(t, filepath.Join(dir, "kander-darwin-amd64.tar.gz")) + fileSHA(t, filepath.Join(dir, "kander-darwin-arm64.tar.gz"))
			code, stderr := rig.script(t, []string{tc.env}, "sign-macos.sh", "--version", "2.0.0", dir)
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, tc.want)
			after := fileSHA(t, filepath.Join(dir, "kander-darwin-amd64.tar.gz")) + fileSHA(t, filepath.Join(dir, "kander-darwin-arm64.tar.gz"))
			testassert.Eq(t, after, before, "archives")
			rig.requireRemoteDirsRemoved(t)
			rig.requireNoLeftovers(t)
		})
	}
}

func TestSignMacOSKeepsTheReleaseIdentifierForTheTaggedBuild(t *testing.T) {
	requireReleaseTools(t)
	for _, tc := range []struct {
		name, want string
		tag, local bool
	}{
		{"no tag", "tag v2.0.0 does not exist on origin", false, false},
		{"local build", "kander-darwin-arm64.tar.gz is not the archive built for v2.0.0", true, true},
		{"tagged build", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newGateRig(t)
			if tc.tag {
				rig.pushTag(t, gateVersion)
			}
			dir := rig.signDir(t)
			if tc.local {
				writePackages(t, filepath.Join(rig.state, "artifact"), releasePackages[2:])
				artifact := filepath.Join(rig.state, "artifact")
				for _, name := range releasePackages[:2] {
					writeTestFile(t, filepath.Join(artifact, name), "built by the workflow: "+name)
					sums := readTestFile(t, filepath.Join(artifact, "checksums.txt"))
					writeTestFile(t, filepath.Join(artifact, "checksums.txt"), sums+fileSHA(t, filepath.Join(artifact, name))+"  "+name+"\n")
				}
			}
			code, stderr := rig.script(t, nil, "sign-macos.sh", "--version", "2.0.0", dir)
			rig.requireNoLeftovers(t)
			if tc.want == "" {
				testassert.Eq(t, code, 0, "%s", stderr)
				requireSignedArchive(t, filepath.Join(dir, "kander-darwin-arm64.tar.gz"), "io.github.dualface.kander", "2.0.0")
				return
			}
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, tc.want)
			testassert.Len(t, append(rig.calls(t, "ssh"), rig.calls(t, "scp")...), 0)
		})
	}
}

func TestSignMacOSRejectsInputBeforeUsingTheHost(t *testing.T) {
	requireReleaseTools(t)
	for _, tc := range []struct{ name, env, want string }{
		{"no host", "KANDER_SIGN_HOST=", "KANDER_SIGN_HOST is not set"},
		{"option as host", "KANDER_SIGN_HOST=-oProxyCommand=x", "KANDER_SIGN_HOST must look like"},
		{"command in host", "KANDER_SIGN_HOST=mac;true", "KANDER_SIGN_HOST must look like"},
		{"command in identity", "KANDER_SIGN_IDENTITY=x$(true)", "KANDER_SIGN_IDENTITY contains unsupported characters"},
		{"invalid profile", "KANDER_NOTARY_PROFILE=-p", "KANDER_NOTARY_PROFILE contains unsupported characters"},
		{"changed archive", "", "kander-darwin-arm64.tar.gz does not match checksums.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newGateRig(t)
			dir := rig.signDir(t)
			if tc.env == "" {
				writeTestFile(t, filepath.Join(dir, "kander-darwin-arm64.tar.gz"), "changed")
			}
			code, stderr := rig.script(t, []string{tc.env}, "sign-macos.sh", "--version", "2.0.0", dir)
			testassert.NotEq(t, code, 0)
			testassert.Contains(t, stderr, tc.want)
			testassert.Len(t, append(rig.calls(t, "ssh"), rig.calls(t, "scp")...), 0)
		})
	}
}

func TestSignMacOSRefusesASessionWithoutDesktopLogin(t *testing.T) {
	requireReleaseTools(t)
	rig := newGateRig(t)
	writeTestFile(t, filepath.Join(rig.state, "tmux-session"), "")
	code, stderr := rig.script(t, nil, "sign-macos.sh", "--check")
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, stderr, "was not created from the desktop login")
	testassert.Len(t, rig.calls(t, "codesign"), 0)
}

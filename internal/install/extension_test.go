package install

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func globalExtensionPaths(t *testing.T, home string) config.InstallPaths {
	t.Helper()
	return config.InstallPaths{RulesDir: filepath.Join(home, ".agents", "kander")}
}

// withReleasedExtensionHash registers content's digest as a released pi extension hash for
// the duration of t so tests can exercise released-digest cleanup without shipping the
// retired TypeScript payload in the repository.
func withReleasedExtensionHash(t *testing.T, content []byte) {
	t.Helper()
	digest := fileHash(content)
	previousExtensionHashes = append(previousExtensionHashes, digest)
	t.Cleanup(func() {
		for i, v := range previousExtensionHashes {
			if v == digest {
				previousExtensionHashes = append(previousExtensionHashes[:i], previousExtensionHashes[i+1:]...)
				break
			}
		}
	})
}

func TestPreviousExtensionHashesIncludeV1AndV2(t *testing.T) {
	v1 := "c5c09cbbc002632ca2ebfde1f24e9601505c199d9462803446a431d7ba352222"
	v2 := "22ef440b91d7af4e064743bdf01576e7e47e6d9e9a4562936cd60c23d9054ff6"
	if !isPreviousExtensionVersion(v1) {
		t.Fatalf("missing v1 extension digest %s", v1)
	}
	if !isPreviousExtensionVersion(v2) {
		t.Fatalf("missing v2 extension digest %s", v2)
	}
}

func TestInspectPiExtensionClassifiesStates(t *testing.T) {
	home := setupInstallHome(t)
	paths := globalExtensionPaths(t, home)
	if err := os.MkdirAll(filepath.Join(home, ".pi", "agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
	report, err := inspectPiExtension(paths)
	if err != nil || report.Status != ExtensionMissing || report.Target != target {
		t.Fatalf("missing: %+v %v", report, err)
	}

	released := []byte("// kander-rules released fixture\n")
	withReleasedExtensionHash(t, released)
	writeIntegrateFile(t, target, string(released))
	report, err = inspectPiExtension(paths)
	if err != nil || report.Status != ExtensionReleased {
		t.Fatalf("released: %+v %v", report, err)
	}

	foreign := []byte("// user edit\n")
	writeIntegrateFile(t, target, string(foreign))
	report, err = inspectPiExtension(paths)
	if err != nil || report.Status != ExtensionModified {
		t.Fatalf("modified: %+v %v", report, err)
	}
}

func TestCleanLegacyRemovesReleasedPiExtensionAndKeepsExtensionsDir(t *testing.T) {
	home := setupInstallHome(t)
	paths := globalExtensionPaths(t, home)
	target := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
	released := []byte("// kander-rules released v2 fixture\n")
	withReleasedExtensionHash(t, released)
	writeIntegrateFile(t, target, string(released))

	res := CleanLegacy(paths, true)
	if res.Err != nil || !slices.Contains(res.Removed, target) {
		t.Fatalf("cleanup=%+v", res)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("released extension kept: %v", err)
	}
	if info, err := os.Stat(filepath.Dir(target)); err != nil || !info.IsDir() {
		t.Fatalf("parent extensions/ directory must be kept: %v", err)
	}
}

func TestCleanLegacyKeepsModifiedPiExtension(t *testing.T) {
	home := setupInstallHome(t)
	paths := globalExtensionPaths(t, home)
	target := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
	writeIntegrateFile(t, target, "// my custom pi extension\n")

	res := CleanLegacy(paths, true)
	if res.Err != nil || len(res.Removed) != 0 {
		t.Fatalf("cleanup=%+v", res)
	}
	if len(res.Kept) != 1 || res.Kept[0].Path != target || res.Kept[0].Reason != config.Text("install.uninstall_extension_modified") {
		t.Fatalf("kept=%+v", res.Kept)
	}
	if got := readBytes(t, target); got != "// my custom pi extension\n" {
		t.Fatalf("modified extension altered: %q", got)
	}
}

func TestCleanLegacyRejectsPiExtensionReparsePoints(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	home := setupInstallHome(t)
	paths := globalExtensionPaths(t, home)
	target := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
	extDir := filepath.Dir(target)
	released := []byte("// kander-rules symlink fixture\n")
	withReleasedExtensionHash(t, released)

	// A symlinked extensions/ directory refuses cleanup and never deletes the target.
	realDir := filepath.Join(home, "elsewhere")
	realFile := filepath.Join(realDir, "kander-rules.ts")
	writeIntegrateFile(t, realFile, string(released))
	if err := os.MkdirAll(filepath.Dir(extDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, extDir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := inspectPiExtension(paths); err == nil || !strings.Contains(err.Error(), extDir) {
		t.Fatalf("symlinked dir accepted: %v", err)
	}
	res := CleanLegacy(paths, true)
	if len(res.Kept) == 0 || !strings.Contains(res.Kept[0].Reason, extDir) {
		t.Fatalf("symlinked dir not reported as kept: %+v", res)
	}
	if got := readBytes(t, realFile); got != string(released) {
		t.Fatalf("deleted through symlinked extensions dir: %q", got)
	}
	if err := os.Remove(extDir); err != nil {
		t.Fatal(err)
	}

	// A symlinked target file refuses cleanup as well.
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(home, "outside.ts")
	writeIntegrateFile(t, outside, string(released))
	if err := os.Symlink(outside, target); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := inspectPiExtension(paths); err == nil {
		t.Fatal("symlinked file accepted")
	}
	_ = CleanLegacy(paths, true)
	if got := readBytes(t, outside); got != string(released) {
		t.Fatalf("deleted through symlinked file: %q", got)
	}
}

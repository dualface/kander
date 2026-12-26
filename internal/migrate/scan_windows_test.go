package migrate

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRawPathSafeWindowsForwardSlashAndJunction(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	subDir := filepath.Join(realDir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", subDir, err)
	}

	if !rawPathSafe(subDir) {
		t.Fatalf("rawPathSafe(%q) = false, want true", subDir)
	}
	slashDir := filepath.ToSlash(subDir)
	if !rawPathSafe(slashDir) {
		t.Fatalf("rawPathSafe(%q) = false, want true", slashDir)
	}

	outside := t.TempDir()
	outsideSub := filepath.Join(outside, "nested")
	if err := os.MkdirAll(outsideSub, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outsideSub, err)
	}

	junction := filepath.Join(base, "link")
	if out, err := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", junction, outside).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(junction) })

	if rawPathSafe(junction) {
		t.Fatalf("rawPathSafe(%q) = true, want false", junction)
	}
	if rawPathSafe(filepath.ToSlash(junction)) {
		t.Fatalf("rawPathSafe(%q) = true, want false", filepath.ToSlash(junction))
	}
	throughJunction := filepath.Join(junction, "nested")
	if rawPathSafe(throughJunction) {
		t.Fatalf("rawPathSafe(%q) = true, want false", throughJunction)
	}
	if rawPathSafe(filepath.ToSlash(throughJunction)) {
		t.Fatalf("rawPathSafe(%q) = true, want false", filepath.ToSlash(throughJunction))
	}
}

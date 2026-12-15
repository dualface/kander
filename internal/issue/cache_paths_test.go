package issue

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestCacheRootAndEnsureCacheDir(t *testing.T) {
	root := t.TempDir()
	testassert.Eq(t, CacheRoot(root), filepath.Join(root, ".kander", "caches"))
	path, err := EnsureCacheDir(root, "triage", "alice-repo-7")
	testassert.NoErr(t, err, "EnsureCacheDir")
	testassert.Eq(t, path, filepath.Join(root, ".kander", "caches", "triage", "alice-repo-7"))
	info, err := os.Stat(path)
	testassert.False(t, err != nil || !info.IsDir(), "cache directory missing: %v", err)
	if runtime.GOOS != "windows" {
		testassert.Eq(t, info.Mode().Perm(), os.FileMode(0o700), "cache directory mode")
	}
}

func TestEnsureCacheDirRejectsEscapingParts(t *testing.T) {
	root := t.TempDir()
	for _, parts := range [][]string{
		{"..", "escape"},
		{"triage/../escape"},
		{"triage", ""},
		{"."},
		{"/absolute"},
		{`windows\escape`},
	} {
		testassert.Err(t, testassert.ErrOf(EnsureCacheDir(root, parts...)), "parts %q must be refused", parts)
	}
	testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, ".kander"))), "a refused call must not create the cache root")
}

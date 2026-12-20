package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRemovalRegistryBoundary(t *testing.T) {
	dir := FastTempDir(t)
	s, err := Open(Options{DataDir: dir})
	testassert.NoErr(t, err)
	testassert.NoErr(t, s.Close())
	_, sealed, err := readRegistryState(dir)
	testassert.NoErr(t, err)
	testassert.True(t, sealed)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "projects.json"), []byte(`{"projects":[]}`), 0600))
	if old, err := Open(Options{DataDir: dir}); err == nil {
		old.Close()
		t.Fatal("opened unsealed registry")
	}
	report, err := runRetirement(t.Context(), dir, true, true)
	testassert.NoErr(t, err)
	testassert.True(t, report.Sealed)
	testassert.NoErr(t, os.Remove(filepath.Join(dir, "projects.json")))
	if old, err := Open(Options{DataDir: dir}); err == nil {
		old.Close()
		t.Fatal("reinitialized existing server without a registry")
	}
}

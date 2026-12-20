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
	upgraded, err := Open(Options{DataDir: dir})
	testassert.NoErr(t, err)
	testassert.NoErr(t, upgraded.Close())
	_, sealed, err = readRegistryState(dir)
	testassert.NoErr(t, err)
	testassert.True(t, sealed)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "projects.json"), []byte(`{"projects":[],"unknown":1}`), 0600))
	if old, err := Open(Options{DataDir: dir}); err == nil {
		old.Close()
		t.Fatal("sealed an unreadable registry")
	}
	report, err := runRetirement(t.Context(), dir, false, false)
	testassert.Err(t, err)
	testassert.False(t, report.Sealed)
	testassert.NoErr(t, writeRegistryState(dir, registry{}, true))
	testassert.NoErr(t, os.Remove(filepath.Join(dir, "projects.json")))
	if old, err := Open(Options{DataDir: dir}); err == nil {
		old.Close()
		t.Fatal("reinitialized existing server without a registry")
	}
}

func TestAutoSealWaitsForReadableProjects(t *testing.T) {
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	prepareTodo(t, h.URL)
	h.Close()
	testassert.NoErr(t, s.Close())
	reg, sealed, err := readRegistryState(dir)
	testassert.NoErr(t, err)
	testassert.True(t, sealed && len(reg.Projects) == 1)
	testassert.NoErr(t, writeRegistryState(dir, reg, false))
	store := projectBoardPath(dir, reg.Projects[0].Name)
	testassert.NoErr(t, os.Rename(store, store+".moved"))
	if opened, err := Open(Options{DataDir: dir}); err == nil {
		opened.Close()
		t.Fatal("opened a registry with an unreadable project")
	}
	_, sealed, err = readRegistryState(dir)
	testassert.NoErr(t, err)
	testassert.False(t, sealed)
	testassert.NoErr(t, os.Rename(store+".moved", store))
	opened, err := Open(Options{DataDir: dir})
	testassert.NoErr(t, err)
	testassert.NoErr(t, opened.Close())
	_, sealed, err = readRegistryState(dir)
	testassert.NoErr(t, err)
	testassert.True(t, sealed)
}

//go:build !windows

package board

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestBoardRootOverrideAfterCWDDeletion(t *testing.T) {
	boardDir := t.TempDir()
	gone := filepath.Join(t.TempDir(), "gone")
	testassert.NoErr(t, os.MkdirAll(gone, 0o755))

	orig, err := os.Getwd()
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.Chdir(gone))

	t.Cleanup(func() { _ = os.Chdir(orig) })
	testassert.NoErr(t, os.Remove(gone))

	t.Setenv(EnvBoardDir, boardDir)
	got, err := BoardRoot()
	testassert.NoErr(t, err)
	testassert.Eq(t, got, boardDir)
}

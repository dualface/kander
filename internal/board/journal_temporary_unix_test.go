//go:build !windows

package board

import (
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

func holdJournalTemporary(t *testing.T, root string) func() {
	t.Helper()
	path := control(root, "operations", ".publication.tmp")
	handle, err := fs.OpenLockFile(root, path)
	testassert.NoErr(t, err)
	return func() {
		testassert.CheckNoErr(t, handle.Close())
		testassert.CheckNoErr(t, testassert.ErrOf(fs.RemoveRegularFileIfExists(root, path)))
	}
}

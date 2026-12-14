package board

import (
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"golang.org/x/sys/windows"
)

func holdJournalTemporary(t *testing.T, root string) func() {
	t.Helper()
	path := control(root, "operations", ".publication.tmp")
	name, err := windows.UTF16PtrFromString(path)
	testassert.NoErr(t, err)
	// Match the DELETE access retained by the atomic publisher's temporary
	// handle. An uncoordinated ListDirectory leaf open rejects this sharing.
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	testassert.NoErr(t, err)
	return func() {
		testassert.CheckNoErr(t, windows.CloseHandle(handle))
		testassert.CheckNoErr(t, testassert.ErrOf(fs.RemoveRegularFileIfExists(root, path)))
	}
}

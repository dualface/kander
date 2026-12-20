//go:build windows

package remote

import (
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"golang.org/x/sys/windows"
)

func holdLikeCredentialScan(t *testing.T, path string) (release func()) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	testassert.NoErr(t, err)
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	testassert.NoErr(t, err)
	var once sync.Once
	release = func() { once.Do(func() { windows.CloseHandle(handle) }) }
	t.Cleanup(release)
	return release
}

func TestWindowsCredentialRemovalWaitsForAScanningReader(t *testing.T) {
	session, credential, record := sharingFixture(t)
	waits := releaseAfterFirstWait(t, 100*time.Millisecond, holdLikeCredentialScan(t, record))
	testassert.NoErr(t, RemoveCredential(session.Home, credential))
	exists, err := fs.RegularFileExists(session.Home, record)
	testassert.False(t, err != nil || exists, "record exists=%v err=%v", exists, err)
	testassert.NotEq(t, waits(), 0, "the removal never met the sharing violation")
}

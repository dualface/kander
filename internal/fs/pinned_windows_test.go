//go:build windows

package fs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"golang.org/x/sys/windows"
)

func TestPinnedDirWindowsProtectedPrivateDACLInsideSharedParent(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "shared-parent")
	testassert.NoErr(t, os.Mkdir(shared, 0o755))

	wideSD, err := windows.SecurityDescriptorFromString("D:(A;OICI;FA;;;WD)")
	testassert.NoErr(t, err)
	wideDACL, _, err := wideSD.DACL()
	testassert.NoErr(t, err)
	testassert.NoErr(t, windows.SetNamedSecurityInfo(
		shared,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION,
		nil,
		nil,
		wideDACL,
		nil,
	))

	parent := openPinnedTestDir(t, shared)
	defer func() { _ = parent.Close() }()

	sub, err := parent.CreatePrivateSubdir("exported")
	testassert.NoErr(t, err)
	defer func() { _ = sub.Close() }()

	testassert.NoErr(t, sub.WritePrivateFileExclusive("secret.md", []byte("private card\n")))

	user := currentUserSID(t)
	expected, err := windows.SecurityDescriptorFromString("D:(A;;FA;;;" + user + ")")
	testassert.NoErr(t, err)
	fullControl := ";" + strings.TrimPrefix(expected.String(), "D:(A;;")

	for _, p := range []string{sub.Path(), filepath.Join(sub.Path(), "secret.md")} {
		sddl := daclString(t, p)
		testassert.True(t, strings.HasPrefix(sddl, "D:P"), "%s: DACL must be protected: %s", p, sddl)
		testassert.Contains(t, sddl, fullControl, "%s: user full control missing: %s", p, sddl)
		testassert.False(t, strings.Contains(sddl, ";;;WD)"), "%s: Everyone ACE must not be inherited: %s", p, sddl)
	}
}

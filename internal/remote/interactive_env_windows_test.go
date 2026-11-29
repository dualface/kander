//go:build windows

package remote

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// The snapshot file and the digest key get the protected DACL of the current user only.
func TestInteractiveEnvFilesHaveAPrivateDACL(t *testing.T) {
	home := t.TempDir()
	interactiveTerminalForTest(t, true)
	if _, err := RecordInteractiveEnv(home, InteractiveEnvDoctor); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadEnvDigestKey(home, true); err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid := user.User.Sid.String()
	for _, path := range []string{InteractiveEnvPath(home), home + `\` + EnvDigestKeyName} {
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		sddl := sd.String()
		if !strings.HasPrefix(sddl, "D:P") || strings.Count(sddl, "(") != 1 || !strings.Contains(sddl, ";;;"+sid+")") {
			t.Fatalf("%s: DACL %s", path, sddl)
		}
	}
}

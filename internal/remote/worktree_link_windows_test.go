//go:build windows

package remote_test

import (
	"os"
	"os/exec"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

// makeDirectoryLink makes link a junction to the directory target, the
// reparse point a user without the symlink privilege can create.
func makeDirectoryLink(t *testing.T, link, target string) {
	t.Helper()
	out, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, target).CombinedOutput()
	testassert.False(t, err != nil, "mklink /J: %v: %s", err, out)
	t.Cleanup(func() { _ = os.Remove(link) })
}

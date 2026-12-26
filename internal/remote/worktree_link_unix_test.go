//go:build !windows

package remote_test

import (
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

// makeDirectoryLink makes link a symbolic link to the directory target.
func makeDirectoryLink(t *testing.T, link, target string) {
	t.Helper()
	testassert.NoErr(t, os.Symlink(target, link))
}

//go:build !windows

package remote_test

import (
	"os"
	"testing"
)

// makeDirectoryLink makes link a symbolic link to the directory target.
func makeDirectoryLink(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

//go:build !windows

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/testassert"
)

// gitMainWorktree finds git through the base environment and runs it with that environment,
// without the Git override variables.
func TestMainWorktreeGitUsesTheBaseEnvironment(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "record")
	script := "#!/bin/sh\nprintf '%s|%s' \"$ANDROID_HOME\" \"$GIT_DIR\" > " + record + "\necho 'worktree /main/checkout'\n"
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755))
	process.SetBaseEnvironment([]string{"PATH=" + dir, "ANDROID_HOME=/x", "GIT_DIR=/elsewhere"})
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
	main, err := gitMainWorktree(dir)
	testassert.False(t, err != nil || main != "/main/checkout", "main worktree %q, %v", main, err)
	data, err := os.ReadFile(record)
	testassert.False(t, err != nil || strings.TrimSpace(string(data)) != "/x|", "the fake git ran with %q, %v", data, err)
}

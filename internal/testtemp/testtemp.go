// Package testtemp gives a test binary a private temporary directory.
package testtemp

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	dirPrefix = "ktmp-"
	markerEnv = "TESTTEMP_DIR"
)

// Runner is the part of *testing.M that Run uses.
type Runner interface{ Run() int }

// Run runs the tests of the binary and returns the exit code for os.Exit.
func Run(m Runner) int {
	if runtime.GOOS == "windows" {
		return m.Run()
	}
	if marker := os.Getenv(markerEnv); marker != "" {
		rel, err := filepath.Rel(marker, os.Getenv("TMPDIR"))
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			// The parent test binary owns this directory, even if this child exits early.
			return m.Run()
		}
	}

	// Keep paths short and resolve macOS's /tmp symlink for no-follow checks.
	base, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		fmt.Fprintf(os.Stderr, "testtemp: %v\n", err)
		return 1
	}
	dir, err := os.MkdirTemp(base, dirPrefix)
	if err != nil {
		fmt.Fprintf(os.Stderr, "testtemp: %v\n", err)
		return 1
	}
	for _, name := range []string{"TMPDIR", markerEnv} {
		if err := os.Setenv(name, dir); err != nil {
			removeDir(dir)
			fmt.Fprintf(os.Stderr, "testtemp: %v\n", err)
			return 1
		}
	}
	code := m.Run()
	removeDir(dir)
	return code
}

func removeDir(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintf(os.Stderr, "testtemp: remove %s: %v\n", dir, err)
	}
}

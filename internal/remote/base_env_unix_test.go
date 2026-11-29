//go:build !windows

package remote

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
)

// fakeGitOnBasePath puts a git that answers every command with stdout on the PATH of the base
// environment only, and records the ANDROID_HOME it ran with.
func fakeGitOnBasePath(t *testing.T, stdout string) (record string) {
	t.Helper()
	dir := t.TempDir()
	record = filepath.Join(dir, "record")
	script := "#!/bin/sh\nprintf '%s' \"$ANDROID_HOME\" > " + record + "\nprintf '%s\\n' '" + stdout + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	process.SetBaseEnvironment([]string{"PATH=" + dir, "ANDROID_HOME=/x"})
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
	return record
}

func requireRecorded(t *testing.T, record string) {
	t.Helper()
	data, err := os.ReadFile(record)
	if err != nil || strings.TrimSpace(string(data)) != "/x" {
		t.Fatalf("the fake git ran with ANDROID_HOME %q, %v", data, err)
	}
}

// The git of the registration check is found through the base environment and runs with it.
func TestRegistrationGitUsesTheBaseEnvironment(t *testing.T) {
	dir := t.TempDir()
	record := fakeGitOnBasePath(t, "true")
	if !gitCheckout(dir) {
		t.Fatal("the fake git did not answer the checkout check")
	}
	requireRecorded(t, record)

	record = fakeGitOnBasePath(t, "https://example.com/team/repo.git")
	if origin, err := ResolveGitRemote(context.Background(), dir); err != nil || origin != "https://example.com/team/repo.git" {
		t.Fatalf("origin %q, %v", origin, err)
	}
	requireRecorded(t, record)

	record = fakeGitOnBasePath(t, "worktree /main/checkout")
	if got := ProjectDir(dir); got != "/main/checkout" {
		t.Fatalf("ProjectDir = %q", got)
	}
	requireRecorded(t, record)
}

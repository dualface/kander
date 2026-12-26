//go:build unix

package probe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
)

func versionScript(t *testing.T, body string) process.AgentProgram {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return process.AgentProgram{Path: path}
}

func TestAgentVersionReadsTheFirstLine(t *testing.T) {
	got, err := AgentVersion(t.Context(), versionScript(t, `[ "$1" = --version ] || exit 9; echo "2.1.323 (Claude Code)"; echo extra`))
	if err != nil || got != "2.1.323 (Claude Code)" {
		t.Fatalf("version=%q err=%v", got, err)
	}
}

func TestAgentVersionFailures(t *testing.T) {
	for name, body := range map[string]string{"exit": "echo 2.1.400; exit 3", "empty": "exit 0"} {
		t.Run(name, func(t *testing.T) {
			program := versionScript(t, body)
			if got, err := AgentVersion(t.Context(), program); err == nil || !strings.Contains(err.Error(), program.Path) {
				t.Fatalf("version=%q err=%v", got, err)
			}
		})
	}
}

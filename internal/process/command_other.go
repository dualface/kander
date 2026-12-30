//go:build !windows

package process

import (
	"context"
	"os/exec"
)

func Command(name string, args ...string) *exec.Cmd {
	return exec.Command(name, args...)
}

func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}

func CommandNoConsole(name string, args ...string) *exec.Cmd {
	return exec.Command(name, args...)
}

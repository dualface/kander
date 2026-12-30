package process

import (
	"context"
	"os"
	"slices"
	"testing"
)

func TestCommandAndCommandContext(t *testing.T) {
	cmd := Command("example-tool", "--flag", "value")
	if !slices.Equal(cmd.Args, []string{"example-tool", "--flag", "value"}) {
		t.Fatalf("Command args = %v", cmd.Args)
	}

	noConsoleCmd := CommandNoConsole("example-tool", "--flag", "value")
	if !slices.Equal(noConsoleCmd.Args, []string{"example-tool", "--flag", "value"}) {
		t.Fatalf("CommandNoConsole args = %v", noConsoleCmd.Args)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctxCmd := CommandContext(ctx, exe, "-test.list=^$")
	if !slices.Equal(ctxCmd.Args, []string{exe, "-test.list=^$"}) {
		t.Fatalf("CommandContext args = %v", ctxCmd.Args)
	}
	if err := ctxCmd.Run(); err == nil {
		t.Fatal("expected canceled CommandContext to fail")
	}
}

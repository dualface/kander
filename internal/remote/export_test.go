package remote

import (
	"context"
	"io"
	"testing"
)

func SetPromptAndContextForTest(
	t *testing.T,
	terminal bool,
	in io.Reader,
	ctxFn func() (context.Context, context.CancelFunc),
) {
	t.Helper()
	origTerm, origIn, origCtx := policyTerminal, policyPromptIn, commandContext
	t.Cleanup(func() {
		policyTerminal, policyPromptIn, commandContext = origTerm, origIn, origCtx
	})
	policyTerminal = func() bool { return terminal }
	if in != nil {
		policyPromptIn = in
	}
	if ctxFn != nil {
		commandContext = ctxFn
	}
}

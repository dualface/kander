package remote

import (
	"context"
	"io"
)

func SetRebindTestPrompt(terminal func() bool, in io.Reader) func() {
	origTerm, origIn := policyTerminal, policyPromptIn
	if terminal != nil {
		policyTerminal = terminal
	}
	if in != nil {
		policyPromptIn = in
	}
	return func() {
		policyTerminal, policyPromptIn = origTerm, origIn
	}
}

func SetRebindTestContext(fn func() (context.Context, context.CancelFunc)) func() {
	orig := commandContext
	commandContext = fn
	return func() {
		commandContext = orig
	}
}

func InspectOriginForUpdateTest(ctx context.Context, dir, target string) error {
	_, err := inspectOriginForUpdate(ctx, dir, target)
	return err
}

func SameFilePathTest(a, b string) bool {
	return sameFilePath(a, b)
}

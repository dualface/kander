package remote

import (
	"context"
	"io"
	"time"

	"github.com/dualface/kander/v2/internal/config"
)

type SetServerTestHooks struct {
	AfterConfirm     func() error
	WritePolicyCache func(ctx context.Context, home, serverURL, projectID string, snapshot config.PolicySnapshot) error
	WriteHostRecord  func(home string, change func(*HostRecord) error) error
	WriteOverlay     func(path string, overlay, baseline map[string]any) (string, error)
}

type SetServerTestOptions struct {
	NewServerURL    string
	ExpectCreatedAt *time.Time
	Yes             bool
}

type SetServerTestResult = setServerResult

func ExecuteProjectSetServerForTest(ctx context.Context, opts SetServerTestOptions, hooks SetServerTestHooks) (SetServerTestResult, error) {
	return executeProjectSetServer(ctx, setServerOptions{
		newServerURL:    opts.NewServerURL,
		expectCreatedAt: opts.ExpectCreatedAt,
		yes:             opts.Yes,
	}, setServerHooks{
		afterConfirm:     hooks.AfterConfirm,
		writePolicyCache: hooks.WritePolicyCache,
		writeHostRecord:  hooks.WriteHostRecord,
		writeOverlay:     hooks.WriteOverlay,
	})
}

func SetPolicyPromptForTest(isTerminal func() bool, in io.Reader) func() {
	origTerm, origIn := policyTerminal, policyPromptIn
	policyTerminal, policyPromptIn = isTerminal, in
	return func() {
		policyTerminal, policyPromptIn = origTerm, origIn
	}
}

func ProjectNamespaceForTest(serverURL, projectID string) string {
	return projectNamespace(serverURL, projectID)
}

func SetOldProbeTimeoutForTest(d time.Duration) func() {
	prev := crossServerOldProbeTimeout
	crossServerOldProbeTimeout = d
	return func() {
		crossServerOldProbeTimeout = prev
	}
}

func SetServerPhaseTimeoutsForTest(probeTimeout, writeTimeout time.Duration) func() {
	prevProbe, prevWrite := setServerProbeTimeout, setServerWriteTimeout
	setServerProbeTimeout, setServerWriteTimeout = probeTimeout, writeTimeout
	return func() {
		setServerProbeTimeout, setServerWriteTimeout = prevProbe, prevWrite
	}
}

func SetServerSignalContextForTest(fn func() (context.Context, context.CancelFunc)) func() {
	prev := setServerSignalContext
	setServerSignalContext = fn
	return func() {
		setServerSignalContext = prev
	}
}

func WrapStderrForTest(onWrite func([]byte)) func() {
	prev := stderr
	stderr = stderrObserverWriter{next: prev, onWrite: onWrite}
	return func() {
		stderr = prev
	}
}

type stderrObserverWriter struct {
	next    io.Writer
	onWrite func([]byte)
}

func (w stderrObserverWriter) Write(p []byte) (int, error) {
	n, err := w.next.Write(p)
	if n > 0 && w.onWrite != nil {
		w.onWrite(p[:n])
	}
	return n, err
}

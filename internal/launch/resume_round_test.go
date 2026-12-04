package launch

import (
	"strings"
	"testing"
)

// The recovery command is rendered without a terminal launch, including on Windows.
func TestResumeRoundRecoveryKeepsMessageFileOnEveryPlatform(t *testing.T) {
	for _, tc := range []struct {
		name         string
		windows      bool
		file, quoted string
	}{
		{"POSIX", false, "/tmp/a file's message.txt", `'/tmp/a file'"'"'s message.txt'`},
		{"Windows", true, `C:\a file's dir\message.txt`, `'C:\a file''s dir\message.txt'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := runtimeWindows
			runtimeWindows = func() bool { return tc.windows }
			t.Cleanup(func() { runtimeWindows = saved })
			unresolved := &UnresolvedError{TaskID: "round-task", Command: "kander", resumeRound: &resumeRoundFailure{
				RequestID: "request-id", Options: DispatchOptions{Kind: "sync"}, MessageFile: tc.file, Timeout: 600,
			}}
			want := "kander notify round-task --kind sync --message-file " + tc.quoted + " --timeout 600"
			steps := unresolved.NextSteps()
			if !strings.Contains(strings.Join(steps, "\n"), want) {
				t.Fatalf("recovery command lost its message file: %q, want %s", steps, want)
			}
			if got := unresolvedFailure(unresolved).Error(); !strings.Contains(got, want) {
				t.Fatalf("JSON error lost its message file: %s", got)
			}
		})
	}
}

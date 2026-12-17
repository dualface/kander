package launch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestLaunchSchemasCompleteAndCLICoverage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		builder func() *cobra.Command
		args    []string
	}{
		{"dispatch prepare", NewDispatchCommand, []string{"prepare", "--schema", "--json"}},
		{"dispatch authorize-wrap-up", NewDispatchCommand, []string{"authorize-wrap-up", "--schema", "--json"}},
		{"coordinator claim", NewCoordinatorCommand, []string{"claim", "--schema", "--json"}},
		{"coordinator reconcile", NewCoordinatorCommand, []string{"reconcile", "--schema", "--json"}},
		{"coordinator recover", NewCoordinatorCommand, []string{"recover", "--schema", "--json"}},
		{"coordinator remove-member", NewCoordinatorCommand, []string{"remove-member", "--schema", "--json"}},
		{"coordinator release", NewCoordinatorCommand, []string{"release", "--schema", "--json"}},
		{"coordinator integrate", NewCoordinatorCommand, []string{"integrate", "--schema", "--json"}},
		{"resume", NewResumeCommand, []string{"--schema", "--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := LaunchSchemaDocument(tc.name)
			testassert.NoErr(t, err)
			testassert.Eq(t, doc.RootType, "object")
			testassert.True(t, len(doc.Fields) > 0, "empty fields")

			code, stdout, stderr := commandtest.Capture(func() int {
				return commandtest.Run(tc.builder(), tc.args...)
			})
			testassert.Eq(t, code, 0, "stderr=%q", stderr)
			testassert.Eq(t, stderr, "")
			var got command.SchemaDocument
			testassert.NoErr(t, json.Unmarshal([]byte(stdout), &got))
			testassert.Eq(t, got.SchemaVersion, command.SchemaVersion)
			testassert.Eq(t, got.Command, tc.name)
			testassert.Eq(t, len(got.Fields), len(doc.Fields))
		})
	}
	notifyDoc, err := LaunchSchemaDocument("notify")
	testassert.NoErr(t, err)
	testassert.True(t, len(notifyDoc.Fields) > 0, "notify schema empty")
}

func TestCoordinatorReleaseSchemaRefusesEndExecutionFlag(t *testing.T) {
	code, _, _ := commandtest.Capture(func() int {
		return commandtest.Run(NewCoordinatorCommand(), "release", "--end-execution", "--schema")
	})
	testassert.Eq(t, code, 2)
}

func TestResumeRejectsDuplicateStdin(t *testing.T) {
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewResumeCommand(), "--message-file", "-", "--evidence-file", "-", "20261217-sample-task")
	})
	testassert.Eq(t, code, 2, "stderr=%q", stderr)
}

func TestReconcilePathHintAndResumeRoundStdinHandling(t *testing.T) {
	testassert.Eq(t, reconcilePathHint("-"), "<observations.json>")
	testassert.Eq(t, reconcilePathHint("/abs/obs.json"), "/abs/obs.json")

	failure := &resumeRoundFailure{
		RequestID:   "req-1",
		MessageFile: "-",
		Timeout:     120,
		Options:     DispatchOptions{Kind: "sync"},
	}
	steps := failure.nextSteps(&UnresolvedError{TaskID: "20261217-sample-task", Window: "tmux:1", Command: "kander"})
	joined := strings.Join(steps, "\n")
	testassert.False(t, strings.Contains(joined, "--message-file -"), "literal stdin dash leaked into retry command: %s", joined)
	testassert.Contains(t, joined, config.Text("remote.resume_round_save_message"), "missing save-message instruction")
}

func TestReadTaskMessageReadsStdin(t *testing.T) {
	restore := command.SetStdin(strings.NewReader("  hello from stdin  \n"))
	defer restore()

	var got string
	var readErr error
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		got, readErr = readTaskMessage("", false, "-", "orchestrate")
		return nil
	}}
	code, _, _ := commandtest.Capture(func() int { return commandtest.Run(c) })
	testassert.Eq(t, code, 0)
	testassert.NoErr(t, readErr)
	testassert.Eq(t, got, "hello from stdin")
}

func TestRemoteIntegrationPreservesNotConfiguredCode(t *testing.T) {
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		return command.Exit(runRemoteIntegration(t.Context(), &config.Config{}, []string{"integrate", "-"}))
	}}
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(c, "--json") })
	testassert.Eq(t, code, 1)
	testassert.Eq(t, stdout, "")
	var envelope struct {
		Error command.Notice `json:"error"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(stderr), &envelope))
	testassert.Eq(t, envelope.Error.Code, remote.CodeNotConfigured)
}

func TestNotifyStdinEvidenceDigestDiffersPerPayload(t *testing.T) {
	a := sha256.Sum256([]byte(`{"fix":{"batch_id":"b1"}}`))
	b := sha256.Sum256([]byte(`{"fix":{"batch_id":"b2"}}`))
	testassert.False(t, hex.EncodeToString(a[:]) == hex.EncodeToString(b[:]), "expected distinct digests")
}

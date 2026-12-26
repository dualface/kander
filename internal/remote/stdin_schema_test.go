package remote

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRemoteSchemasCompleteAndWorkWithoutBinding(t *testing.T) {
	for _, tc := range []struct {
		name     string
		builder  func() *cobra.Command
		args     []string
		rootType string
	}{
		{"decision record", NewDecisionCommand, []string{"record", "--schema", "--json"}, "object"},
		{"residual record", NewResidualCommand, []string{"record", "--schema", "--json"}, "object"},
		{"residual triage", NewResidualCommand, []string{"triage", "--schema", "--json"}, "array"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := RemoteSchemaDocument(tc.name)
			testassert.NoErr(t, err)
			testassert.Eq(t, doc.RootType, tc.rootType)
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
			testassert.Eq(t, got.RootType, tc.rootType)
			testassert.Eq(t, len(got.Fields), len(doc.Fields))

			code, _, _ = commandtest.Capture(func() int {
				return commandtest.Run(tc.builder(), append(tc.args[:2], "extra-arg")...)
			})
			testassert.Eq(t, code, 2)
		})
	}
}

func TestUpdateRejectsDuplicateStdinInPreRunE(t *testing.T) {
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewUpdateCommand(), "20261217-sample-task", "--document", "spec.md", "--file", "-", "--contract-decision-file", "-", "--expect-revision", "1")
	})
	testassert.Eq(t, code, 2, "stderr=%q", stderr)
}

func TestReadDescriptionAndUpdateAndStrictJSONFromStdin(t *testing.T) {
	restore := command.SetStdin(strings.NewReader("request description from stdin\n"))
	defer restore()

	var desc string
	var readErr error
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		desc, readErr = readDescriptionFile("-")
		return nil
	}}
	code, _, _ := commandtest.Capture(func() int { return commandtest.Run(c) })
	testassert.Eq(t, code, 0)
	testassert.NoErr(t, readErr)
	testassert.Eq(t, desc, "request description from stdin\n")

	restoreBig := command.SetStdin(bytes.NewReader(bytes.Repeat([]byte("x"), int(command.MaxDescriptionInputBytes)+1)))
	defer restoreBig()
	c2 := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		_, readErr = readDescriptionFile("-")
		return nil
	}}
	commandtest.Capture(func() int { return commandtest.Run(c2) })
	testassert.True(t, readErr != nil, "expected error for oversized stdin description")

	restoreJSON := command.SetStdin(strings.NewReader(`{"question":"q","options":[],"answer":"a","channel":"cli"}`))
	defer restoreJSON()
	c3 := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		input, err := readDecisionInput("-")
		readErr = err
		if err == nil {
			testassert.Eq(t, input.Question, "q")
			testassert.Eq(t, input.Answer, "a")
		}
		return nil
	}}
	commandtest.Capture(func() int { return commandtest.Run(c3) })
	testassert.NoErr(t, readErr)
}

func TestServerInteractiveSuppressedWhenStdinConsumed(t *testing.T) {
	oldTerm := serverTerminal
	serverTerminal = func() bool { return true }
	defer func() { serverTerminal = oldTerm }()
	oldSuspended := serverQuestionsSuspended.Swap(false)
	defer serverQuestionsSuspended.Store(oldSuspended)
	for _, key := range []string{EnvExecutionID, EnvCoordinatorExecutionID} {
		old, existed := os.LookupEnv(key)
		testassert.NoErr(t, os.Unsetenv(key))
		defer func() {
			if existed {
				_ = os.Setenv(key, old)
			} else {
				_ = os.Unsetenv(key)
			}
		}()
	}

	restore := command.SetStdin(strings.NewReader("data"))
	defer restore()

	var before, after bool
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		before = serverInteractive()
		_, err := command.ReadInput("-", command.MaxJSONInputBytes)
		after = serverInteractive()
		return err
	}}
	code, _, stderr := commandtest.Capture(func() int { return commandtest.Run(c) })
	testassert.Eq(t, code, 0, "stderr=%q", stderr)
	testassert.True(t, before, "expected interactive before consuming stdin")
	testassert.False(t, after, "expected non-interactive after consuming stdin")
}

func TestPolicyInitJSONReportsInteractiveRequired(t *testing.T) {
	isolatePolicyCommands(t)
	code, stdout, errOut := runCommand(newPolicyCommand, "init", "--json")
	testassert.Eq(t, code, 2)
	testassert.Eq(t, stdout, "")
	var envelope struct {
		Error command.Notice `json:"error"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(errOut), &envelope))
	testassert.Eq(t, envelope.Error.Code, command.CodeInteractive)
}

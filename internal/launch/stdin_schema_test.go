package launch

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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

type losingRequestsTransport struct {
	next     http.RoundTripper
	lose     *atomic.Bool
	creating *atomic.Int32
}

func (l losingRequestsTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	isRequests := strings.HasSuffix(r.URL.Path, "/requests")
	if isRequests && r.Method == http.MethodPost {
		l.creating.Add(1)
	}
	if isRequests && l.lose.Load() {
		if r.Method == http.MethodPost {
			resp, err := l.next.RoundTrip(r)
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}
		body := `{"code":"internal","message":"injected lost response"}`
		header := make(http.Header)
		header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		header.Set("Content-Type", "application/json")
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Status:     "500 Internal Server Error",
			Header:     header,
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	}
	return l.next.RoundTrip(r)
}

func TestNotifyStdinEvidenceRecoveryKeySeparationAndRetry(t *testing.T) {
	f := newRequestKindFixture(t, "notify-stdin-recovery")
	var lose atomic.Bool
	var creating atomic.Int32
	saved := http.DefaultTransport
	http.DefaultTransport = losingRequestsTransport{next: saved, lose: &lose, creating: &creating}
	t.Cleanup(func() { http.DefaultTransport = saved })

	payloadA, err := os.ReadFile(f.evidence)
	testassert.NoErr(t, err)
	payloadB := testkit.MarshalJSON(t, board.DispatchEvidence{
		Fix: &board.DispatchFixBinding{
			BatchID: f.reviewed.BatchID,
			Findings: []board.DispatchFindingReference{{
				FindingRef: board.FindingRef{RunID: f.reviewed.RunID, FindingID: f.reviewed.FindingID},
				Section:    "FINDINGS",
			}},
		},
	})
	testassert.False(t, bytes.Equal(payloadA, payloadB), "expected distinct stdin payloads")

	runNotify := func(payload []byte) (api.CollabRequest, error) {
		t.Helper()
		restore := command.SetStdin(bytes.NewReader(payload))
		defer restore()
		var got api.CollabRequest
		var callErr error
		c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
			got, callErr = NotifyRemote(f.task, "Fix stdin finding", "", "", true, 120, DispatchOptions{
				Kind:         "fix",
				Base:         f.reviewed.Commit,
				EvidenceFile: "-",
			})
			return nil
		}}
		code, _, stderr := commandtest.Capture(func() int { return commandtest.Run(c) })
		testassert.Eq(t, code, 0, "stderr=%q", stderr)
		return got, callErr
	}

	lose.Store(true)
	_, err = runNotify(payloadA)
	testassert.Err(t, err, "lost response must fail so the pending receipt stays open for recovery")
	lose.Store(false)

	committed := f.requests(t)
	testassert.Eq(t, len(committed), 1)
	testassert.Eq(t, creating.Load(), int32(1))

	reqB, err := runNotify(payloadB)
	testassert.NoErr(t, err)
	testassert.NotEq(t, reqB.ID, committed[0].ID, "distinct stdin payload must not collide with payloadA's pending recovery key")
	testassert.Eq(t, creating.Load(), int32(2))

	reqA, err := runNotify(payloadA)
	testassert.NoErr(t, err)
	testassert.Eq(t, reqA.ID, committed[0].ID, "retrying payloadA must recover its pending committed request")
	testassert.Eq(t, creating.Load(), int32(2), "recovery of payloadA must not POST again")
}

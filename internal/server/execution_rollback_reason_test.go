package server_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
)

func TestExecutionRollbackReasonIsOptionalSanitizedAndBounded(t *testing.T) {

	cut := " bearer example123"
	prefix := "launch.example (prompt): "
	bounded := issue.SanitizeWithin(prefix+strings.Repeat("x", 297-len(prefix)-len(cut))+cut+" rejected", 300)
	for _, reason := range []string{"", "launch.pane_ready_timeout (rename-complete): timed out", "\x1b[31mtoken=abcdef123456\x1b[0m\x00 " + strings.Repeat("界", 150), strings.Repeat("x", 400), bounded} {
		t.Run(reason[:min(len(reason), 20)], func(t *testing.T) {
			f := newFixture(t)
			p := f.project("host")
			card := todoTask(t, p, "rollback-reason")
			info, err := p.Info(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			grant, err := p.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host", ExecutionID: "launch", Owner: "codex", Start: &api.StartInput{Session: "codex pending", Window: "tmux:$1:@1:%1"}})
			if err != nil {
				t.Fatal(err)
			}
			proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
			if _, err := p.Execution(t.Context(), "rollback", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionRollback, Reason: reason}, proof); err != nil {
				t.Fatal(err)
			}
			var record board.ExecutionRecord
			var found bool
			err = board.WithReadOnlySnapshot(info.BoardPath, func(r *board.ReadTx) error {
				var e error
				record, found, e = r.CurrentExecutionFull(card.TaskID)
				return e
			})
			if err != nil || !found || record.Status != board.ExecutionRolledBack {
				t.Fatalf("rolled record: %+v %t %v", record, found, err)
			}
			if len(record.Failure) > 300 || !utf8.ValidString(record.Failure) || strings.ContainsAny(record.Failure, "\x1b\x00") || strings.Contains(record.Failure, "abcdef123456") {
				t.Fatalf("unsafe failure: %q", record.Failure)
			}
			if len(reason) > 300 && !strings.HasSuffix(record.Failure, "...") {
				t.Fatalf("lost truncation marker: %q", record.Failure)
			}
			if reason == "" && record.Failure != "" {
				t.Fatalf("old client: %q", record.Failure)
			}
			if strings.HasPrefix(reason, "launch.") && record.Failure != reason {
				t.Fatalf("lost reason: %q", record.Failure)
			}
		})
	}
}

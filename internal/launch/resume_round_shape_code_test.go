package launch

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

// The round precheck refuses a shape mismatch with the JSON code notify gives for the same
// input and keeps the resume text; the earlier checks keep their own codes.
func TestResumeRoundShapeRefusalUsesTheDispatchEvidenceCode(t *testing.T) {
	writeEvidence := func(t *testing.T, data string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "evidence.json")
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, tc := range []struct {
		name    string
		options func(*testing.T) DispatchOptions
		key     string
	}{
		{"default-fix", func(*testing.T) DispatchOptions { return DispatchOptions{} }, "remote.resume_round_default_fix"},
		{"wrap-up", func(*testing.T) DispatchOptions { return DispatchOptions{Kind: "wrap-up"} }, "remote.resume_round_shape_wrap-up"},
		{"sync-fix", func(t *testing.T) DispatchOptions {
			return DispatchOptions{Kind: "sync", EvidenceFile: writeEvidence(t, `{"fix":{"batch_id":"x"}}`)}
		}, "remote.resume_round_shape_sync"},
		{"fix-wrap", func(t *testing.T) DispatchOptions {
			return DispatchOptions{Kind: "fix", EvidenceFile: writeEvidence(t, `{"wrap_up":{}}`)}
		}, "remote.resume_round_shape_fix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkResumeRound(tc.options(t), "message", "", 120)
			var boardErr *board.Error
			if !errors.As(err, &boardErr) {
				t.Fatalf("error %T %v is not a board error", err, err)
			}
			want := config.Text(tc.key)
			if want == tc.key {
				t.Fatalf("catalog has no text for %s", tc.key)
			}
			if code, message := command.Describe(err); code != "board.dispatch_evidence_invalid" || message != want {
				t.Fatalf("describe = %q %q, want board.dispatch_evidence_invalid %q", code, message, want)
			}
		})
	}
	if code, _ := command.Describe(checkResumeRound(DispatchOptions{Kind: "sync"}, "message", "", 90000)); code != command.CodeFailed {
		t.Fatalf("timeout bound code %q, want %s", code, command.CodeFailed)
	}
}

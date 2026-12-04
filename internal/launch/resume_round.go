package launch

import (
	"cmp"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

// checkResumeRound checks command input only, before a handoff or pending receipt.
// Replays keep their frozen proposal and do not pass through this check.
func checkResumeRound(options DispatchOptions, message, messageFile string, timeout float64) error {
	if timeout > 86400 {
		return launchError("remote.request_timeout_bound")
	}
	if !utf8.ValidString(message) {
		return launchError("board.task_document_is_not_valid_utf_8", messageFile)
	}
	if err := remote.CheckRequestMessage(message); err != nil {
		return err
	}
	evidence, err := readDispatchEvidence(options.EvidenceFile)
	if err != nil {
		return err
	}
	kind := cmp.Or(options.Kind, "fix")
	if err := board.CheckDispatchEvidenceShape(kind, evidence); err != nil {
		key := "remote.resume_round_shape_" + kind
		if options.Kind == "" {
			key = "remote.resume_round_default_fix"
		}
		// The board error gives the JSON code notify gives for the same input; the message
		// stays the resume text, so the plain output does not change.
		return &board.Error{Code: "board.dispatch_evidence_invalid", Message: t(key)}
	}
	return nil
}

// resumeRoundFailure records the inputs needed to recover a round whose launch
// ended, but whose proposal was not confirmed queued for the successor.
type resumeRoundFailure struct {
	RequestID   string
	Options     DispatchOptions
	MessageFile string
	Timeout     float64
	ClaimMoved  bool
}

func (e *UnresolvedError) nextStepsHeader() string {
	if e.resumeRound != nil {
		return "remote.resume_round_next_steps"
	}
	if e.adoptBlocked() {
		return "launch.unresolved_unmarked_next_steps"
	}
	return "launch.unresolved_next_steps"
}

func (r *resumeRoundFailure) nextSteps(e *UnresolvedError) []string {
	if r.ClaimMoved {
		return []string{t("remote.resume_round_claim_moved"),
			fmt.Sprintf("%s show %s", e.Command, e.TaskID),
			fmt.Sprintf("%s check %s", e.Command, e.TaskID)}
	}
	args := []string{e.Command, "notify", e.TaskID, "--kind", cmp.Or(r.Options.Kind, "fix")}
	if r.Options.Base != "" {
		args = append(args, "--base", r.Options.Base)
	}
	if r.Options.EvidenceFile != "" {
		args = append(args, "--evidence-file", t("remote.resume_round_evidence_file"))
	}
	messageFile := t("remote.resume_round_message_file")
	if r.MessageFile != "" {
		messageFile = posixQuote(r.MessageFile)
		if runtimeWindows() {
			messageFile = terminal.PowerShellQuote(r.MessageFile)
		}
	}
	args = append(args, "--message-file", messageFile)
	if r.Timeout != 120 {
		args = append(args, "--timeout", fmt.Sprint(r.Timeout))
	}
	steps := []string{t("remote.resume_round_waiting", e.Window, r.RequestID),
		fmt.Sprintf("%s request show %s %s", e.Command, e.TaskID, r.RequestID),
		t("remote.resume_round_inspect"), t("remote.resume_round_resend"), strings.Join(args, " ")}
	if r.MessageFile == "" {
		steps = append(steps, t("remote.resume_round_save_message"))
	}
	return steps
}

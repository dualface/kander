package review

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

// jsonRun holds what one review run reports with --json: the reviewer's report, the messages
// userError collects, and the runs published to the archive. runReview resets it.
var jsonRun struct {
	report   bytes.Buffer
	messages []string
	// runs are the runs of the archive in the order they were first recorded: one, or the PMQA and
	// Security runs of a combined review.
	runs []board.ReviewRun
	// published holds the IDs of the runs whose evidence reached every card. A run that was only
	// prepared (recordRun) is a diagnostic of a failure, never a result.
	published map[string]bool
	// combined is set for a combined review, whose result lists its runs.
	combined bool
}

func resetJSONRun() {
	jsonRun.report.Reset()
	jsonRun.messages, jsonRun.runs, jsonRun.published, jsonRun.combined = nil, nil, nil, false
}

// reportStream is where the report of a review goes: stdout, or with --json the report field
// of the result object.
func reportStream() io.Writer {
	if command.JSON() {
		return &jsonRun.report
	}
	return os.Stdout
}

// remarkStream is where the remarks of a review run go: stderr, or with --json notices.
func remarkStream() io.Writer {
	if command.JSON() {
		return command.NoticeWriter("review_output")
	}
	return os.Stderr
}

// recordRun keeps a run of the archive for the result object, or for the diagnostic of a
// failure before the evidence was published. A later record of the same run replaces it.
func recordRun(run board.ReviewRun) {
	for i := range jsonRun.runs {
		if jsonRun.runs[i].RunID == run.RunID {
			jsonRun.runs[i] = run
			return
		}
	}
	jsonRun.runs = append(jsonRun.runs, run)
}

// markPublished records that the evidence of run reached every card.
func markPublished(runID string) {
	if jsonRun.published == nil {
		jsonRun.published = map[string]bool{}
	}
	jsonRun.published[runID] = true
}

// allPublished reports whether the review recorded runs and published each of them.
func allPublished() bool {
	for _, run := range jsonRun.runs {
		if !jsonRun.published[run.RunID] {
			return false
		}
	}
	return len(jsonRun.runs) > 0
}

// reviewResult is the result object of kander review. The run fields appear when the review
// was bound to cards with --task: the fields of the single run, or Runs for a combined review.
type reviewResult struct {
	ExitCode        int              `json:"exit_code"`
	RunID           string           `json:"run_id,omitempty"`
	BatchID         string           `json:"batch_id,omitempty"`
	ExecutionStatus string           `json:"execution_status,omitempty"`
	FailureReason   string           `json:"failure_reason,omitempty"`
	TaskIDs         []string         `json:"task_ids,omitempty"`
	Runs            []reviewRunState `json:"runs,omitempty"`
	Report          string           `json:"report"`
}

// reviewRunState is one run of a combined review in the result object.
type reviewRunState struct {
	Role            string `json:"role"`
	RunID           string `json:"run_id"`
	ExecutionStatus string `json:"execution_status"`
	FailureReason   string `json:"failure_reason"`
}

// reviewExit ends a review with its exit status. With --json a review that published a run, or
// that succeeded, is the result object with that status; any other failure is the error object
// with the messages the run reported.
func reviewExit(code int) int {
	if !command.JSON() {
		return code
	}
	if code != 0 && !allPublished() {
		messages := jsonRun.messages
		for _, run := range jsonRun.runs {
			if jsonRun.published[run.RunID] {
				continue
			}
			messages = append(messages[:len(messages):len(messages)], config.Text("review.json_prepared_not_published", run.RunID, run.BatchID))
		}
		return command.FailStatus(code, command.Coded("review_failed", errors.New(strings.Join(messages, "\n"))))
	}
	result := reviewResult{ExitCode: code, Report: jsonRun.report.String()}
	if len(jsonRun.runs) > 0 {
		run := jsonRun.runs[0]
		result.BatchID, result.TaskIDs = run.BatchID, run.TaskIDs
		if jsonRun.combined {
			for _, run := range jsonRun.runs {
				result.Runs = append(result.Runs, reviewRunState{Role: run.Role, RunID: run.RunID, ExecutionStatus: run.ExecutionStatus, FailureReason: run.FailureReason})
			}
		} else {
			result.RunID, result.ExecutionStatus, result.FailureReason = run.RunID, run.ExecutionStatus, run.FailureReason
		}
	}
	for _, message := range jsonRun.messages {
		command.Notify("review_error", message)
	}
	return command.ResultStatus(result, code)
}

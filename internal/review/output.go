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

var jsonRun struct {
	report    bytes.Buffer
	messages  []string
	runs      []board.ReviewRun
	published map[string]bool
	combined  bool
}

func resetJSONRun() {
	jsonRun.report.Reset()
	jsonRun.messages, jsonRun.runs, jsonRun.published, jsonRun.combined = nil, nil, nil, false
}

func reportStream() io.Writer {
	if command.JSON() {
		return &jsonRun.report
	}
	return os.Stdout
}

func remarkStream() io.Writer {
	if command.JSON() {
		return command.NoticeWriter("review_output")
	}
	return os.Stderr
}

func recordRun(run board.ReviewRun) {
	for i := range jsonRun.runs {
		if jsonRun.runs[i].RunID == run.RunID {
			jsonRun.runs[i] = run
			return
		}
	}
	jsonRun.runs = append(jsonRun.runs, run)
}

func markPublished(runID string) {
	if jsonRun.published == nil {
		jsonRun.published = map[string]bool{}
	}
	jsonRun.published[runID] = true
}

func allPublished() bool {
	for _, run := range jsonRun.runs {
		if !jsonRun.published[run.RunID] {
			return false
		}
	}
	return len(jsonRun.runs) > 0
}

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

type reviewRunState struct {
	Role            string `json:"role"`
	RunID           string `json:"run_id"`
	ExecutionStatus string `json:"execution_status"`
	FailureReason   string `json:"failure_reason"`
}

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

package api

import "github.com/dualface/kander/v2/internal/board"

type (
	ResidualSource      = board.ResidualSource
	ResidualItem        = board.ResidualItem
	ResidualTriage      = board.ResidualTriage
	ResidualInput       = board.ResidualInput
	ResidualTriageInput = board.ResidualTriageInput
	ResidualView        = board.ResidualView
	ResidualDetail      = board.ResidualDetail
)

const (
	ResidualAuthorAgent  = board.ResidualAuthorAgent
	ResidualAuthorHuman  = board.ResidualAuthorHuman
	ResidualAuthorLeader = board.ResidualAuthorLeader
)

type ResidualRecord struct {
	None       bool            `json:"none,omitempty"`
	Items      []ResidualInput `json:"items,omitempty"`
	RecordedBy string          `json:"recorded_by,omitempty"`
}

type ResidualRecordResult struct {
	TaskID string         `json:"task_id"`
	Items  []ResidualItem `json:"items"`
}

type ResidualList struct {
	Items []ResidualView `json:"items"`
}

type ResidualTriageRequest struct {
	Records    []ResidualTriageInput `json:"records"`
	Decision   string                `json:"decision,omitempty"`
	RecordedBy string                `json:"recorded_by,omitempty"`
}

type ResidualAcceptRequest struct {
	Categories []string `json:"categories,omitempty"`
	Task       string   `json:"task,omitempty"`
	Decision   string   `json:"decision,omitempty"`
	RecordedBy string   `json:"recorded_by,omitempty"`
}

type ResidualTriageResult struct {
	Records []ResidualTriage `json:"records"`
}

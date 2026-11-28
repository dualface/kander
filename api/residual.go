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

// Triage author kinds; each has its own write route so a host can authorize
// them separately.
const (
	ResidualAuthorAgent  = board.ResidualAuthorAgent
	ResidualAuthorHuman  = board.ResidualAuthorHuman
	ResidualAuthorLeader = board.ResidualAuthorLeader
)

// ResidualRecord is PUT /api/v1/projects/{project}/tasks/{task}/residuals: the
// completion record of a card. None records an explicit empty list.
type ResidualRecord struct {
	None          bool                         `json:"none,omitempty"`
	Items         []ResidualInput              `json:"items,omitempty"`
	RecordedBy    string                       `json:"recorded_by,omitempty"`
	Authorization board.ExecutionAuthorization `json:"authorization,omitzero"`
}

// ResidualRecordResult lists the card's items that no later record replaced.
type ResidualRecordResult struct {
	TaskID string         `json:"task_id"`
	Items  []ResidualItem `json:"items"`
}

// ResidualList is GET /api/v1/projects/{project}/residuals.
type ResidualList struct {
	Items []ResidualView `json:"items"`
}

// ResidualTriageRequest is POST /api/v1/projects/{project}/residuals/triage/{kind}.
// Decision is the decision reference a leader record needs.
type ResidualTriageRequest struct {
	Records    []ResidualTriageInput `json:"records"`
	Decision   string                `json:"decision,omitempty"`
	RecordedBy string                `json:"recorded_by,omitempty"`
}

// ResidualAcceptRequest is POST /api/v1/projects/{project}/residuals/accept/{kind}.
type ResidualAcceptRequest struct {
	Categories []string `json:"categories,omitempty"`
	Task       string   `json:"task,omitempty"`
	Decision   string   `json:"decision,omitempty"`
	RecordedBy string   `json:"recorded_by,omitempty"`
}

// ResidualTriageResult lists the triage records a write appended.
type ResidualTriageResult struct {
	Records []ResidualTriage `json:"records"`
}

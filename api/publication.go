package api

import (
	"encoding/json"
	"time"
)

type PublicationMember struct {
	TaskID     string `json:"task_id"`
	Revision   uint64 `json:"revision"`
	Generation uint64 `json:"generation"`
}

const HeaderCoordinatorBasis = "Kander-Coordinator-Basis"

type PublicationPrepare struct {
	ID        string                    `json:"id"`
	Operation string                    `json:"operation"`
	Payload   json.RawMessage           `json:"payload"`
	Members   []PublicationMember       `json:"members"`
	Roster    *PublicationRosterBinding `json:"roster,omitempty"`
}

type PublicationApproval struct {
	TaskID      string    `json:"task_id"`
	Digest      string    `json:"digest"`
	Revision    uint64    `json:"revision"`
	Generation  uint64    `json:"generation"`
	ClientID    string    `json:"client_id"`
	ExecutionID string    `json:"execution_id"`
	ConfirmedAt time.Time `json:"confirmed_at"`
}

type Publication struct {
	PublicationPrepare
	Digest      string                         `json:"digest"`
	Status      string                         `json:"status"`
	Approvals   map[string]PublicationApproval `json:"approvals"`
	CreatedAt   time.Time                      `json:"created_at"`
	PublishedAt time.Time                      `json:"published_at,omitzero"`
	Result      json.RawMessage                `json:"result,omitempty"`

	CompactedRuns []string `json:"compacted_runs,omitempty"`

	CompactionErrors map[string]string `json:"compaction_errors,omitempty"`
}

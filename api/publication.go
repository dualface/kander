package api

import (
	"encoding/json"
	"time"
)

// PublicationMember binds a joint operation to one exact task version and
// claim generation. Approval never follows a takeover to the next execution.
type PublicationMember struct {
	TaskID     string `json:"task_id"`
	Revision   uint64 `json:"revision"`
	Generation uint64 `json:"generation"`
}

// HeaderCoordinatorBasis carries the CoordinatorBasis of a review write that a
// group coordinator makes with its group lease token.
const HeaderCoordinatorBasis = "Kander-Coordinator-Basis"

// CoordinatorBasis is the version of every live member a group coordinator
// declares when it writes review evidence without the holders' confirmation.
// The server writes only while each card still has that revision and execution.
type CoordinatorBasis []PublicationMember

// PublicationPrepare saves immutable material before any holder confirms it.
type PublicationPrepare struct {
	ID        string                    `json:"id"`
	Operation string                    `json:"operation"`
	Payload   json.RawMessage           `json:"payload"`
	Members   []PublicationMember       `json:"members"`
	Roster    *PublicationRosterBinding `json:"roster,omitempty"`
}

// PublicationApproval is a holder's confirmation of the material and version.
type PublicationApproval struct {
	TaskID      string    `json:"task_id"`
	Digest      string    `json:"digest"`
	Revision    uint64    `json:"revision"`
	Generation  uint64    `json:"generation"`
	ClientID    string    `json:"client_id"`
	ExecutionID string    `json:"execution_id"`
	ConfirmedAt time.Time `json:"confirmed_at"`
}

// Publication is a recoverable joint-publication barrier. Result is written in
// the same redo record as the published domain evidence.
type Publication struct {
	PublicationPrepare
	Digest      string                         `json:"digest"`
	Status      string                         `json:"status"`
	Approvals   map[string]PublicationApproval `json:"approvals"`
	CreatedAt   time.Time                      `json:"created_at"`
	PublishedAt time.Time                      `json:"published_at,omitzero"`
	Result      json.RawMessage                `json:"result,omitempty"`
	// CompactedRuns lists, in a GET response only, the review runs the
	// material names that a compaction has since removed large evidence from.
	// It is never stored and is no part of the confirmed material.
	CompactedRuns []string `json:"compacted_runs,omitempty"`
	// CompactionErrors maps, in a GET response only, each run the material
	// names whose compaction state cannot be verified to the reason; such a run
	// is in neither list as compacted, and the material is still returned.
	CompactionErrors map[string]string `json:"compaction_errors,omitempty"`
}

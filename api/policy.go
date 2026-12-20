package api

import (
	"encoding/json"
	"time"
)

const CodePolicyRevisionConflict = "policy_revision_conflict"

type ProjectPolicy struct {
	Epoch     string          `json:"epoch,omitempty"`
	Revision  uint64          `json:"revision"`
	Values    json.RawMessage `json:"values,omitempty"`
	UpdatedAt time.Time       `json:"updated_at,omitzero"`
	UpdatedBy string          `json:"updated_by,omitempty"`
}

type PolicyWrite struct {
	ExpectedRevision uint64          `json:"expected_revision"`
	Values           json.RawMessage `json:"values"`
	Submitter        string          `json:"submitter,omitempty"`
}

func (p ProjectPolicy) MarshalJSON() ([]byte, error) {
	type plain ProjectPolicy
	if p.Revision == 0 {
		return json.Marshal(plain(p))
	}
	return json.Marshal(struct {
		plain
		UpdatedBy string `json:"updated_by"`
	}{plain(p), p.UpdatedBy})
}

const CodePolicyRevisionStale = "policy_revision_stale"

const CodePolicyRequirementUnmet = "policy_requirement_unmet"

const (
	BranchSnapshotTask = "task"
)

type BranchSnapshot struct {
	BranchMode     string `json:"branch_mode"`
	PolicyRevision uint64 `json:"policy_revision"`
	Scope          string `json:"scope"`
}

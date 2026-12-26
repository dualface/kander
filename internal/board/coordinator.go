package board

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

type CoordinatorAuthority struct {
	Owner string `json:"owner"`
	Token string `json:"token"`
	Epoch uint64 `json:"epoch"`
}

type CoordinatorCheckpoint struct {
	ContentHash     string                       `json:"content_hash"`
	Schema          int                          `json:"schema"`
	GroupID         string                       `json:"group_id"`
	Revision        uint64                       `json:"revision"`
	Authority       CoordinatorAuthority         `json:"authority"`
	ClaimHash       string                       `json:"claim_hash"`
	LastRequestHash string                       `json:"last_request_hash,omitempty"`
	Basis           string                       `json:"basis"`
	MemberVersion   string                       `json:"member_version"`
	Members         map[string]CoordinatorMember `json:"members"`
	Recoveries      []CoordinatorRecovery        `json:"recoveries,omitempty"`
	Removals        []CoordinatorRemoval         `json:"removals,omitempty"`
}

type CoordinatorMember struct {
	ReleasedDispatches []ArtifactReference  `json:"released_dispatches,omitempty"`
	Handoffs           []lifecycleHandoff   `json:"handoffs,omitempty"`
	Revision           uint64               `json:"revision"`
	Cycle              string               `json:"cycle"`
	AwaitingStart      bool                 `json:"awaiting_start,omitempty"`
	StartAttempt       string               `json:"start_attempt,omitempty"`
	State              string               `json:"state"`
	TransitionSeq      uint64               `json:"transition_seq,omitzero"`
	DispatchSeq        uint64               `json:"dispatch_seq,omitzero"`
	DeliveryCommit     string               `json:"delivery_commit,omitempty"`
	Dispatch           *CoordinatorDispatch `json:"dispatch,omitempty"`
	Review             *CoordinatorReview   `json:"review,omitempty"`

	Blocked *CoordinatorBlock `json:"blocked,omitempty"`

	Confirmed *CoordinatorConfirmation `json:"confirmed,omitempty"`

	UnrecordedReclaims []CoordinatorUnrecordedReclaim `json:"unrecorded_reclaims,omitempty"`
}

type CoordinatorUnrecordedReclaim struct {
	FromCycle string `json:"from_cycle"`
	ToCycle   string `json:"to_cycle"`
	Record    string `json:"record"`
}

type CoordinatorBlock struct {
	Reason string `json:"reason"`
}

type CoordinatorDispatch struct {
	ID                  string             `json:"dispatch_id"`
	Epoch               uint64             `json:"epoch"`
	Base                string             `json:"base"`
	Kind                string             `json:"kind"`
	Revision            uint64             `json:"revision"`
	State               DispatchState      `json:"state"`
	PendingConfirmation bool               `json:"pending_confirmation"`
	PendingDelivery     bool               `json:"pending_delivery"`
	PendingWrapUp       bool               `json:"pending_wrap_up"`
	Intent              ArtifactReference  `json:"intent"`
	Integration         *ArtifactReference `json:"integration,omitempty"`
	WrapUpAuthority     *ArtifactReference `json:"wrap_up_authority,omitempty"`
}

type CoordinatorReview struct {
	PlanID  string              `json:"plan_id"`
	Status  string              `json:"status"`
	Batches []string            `json:"batch_ids"`
	Runs    []ArtifactReference `json:"runs"`
}

const checkpointSchema = 4

func recordConflict(detail string) error { return kanbanError("board.record_conflict", detail) }
func coordinatorHash(v any) string       { b, _ := json.Marshal(v); return messageHash(string(b)) }

func missingHandoffError() error { return kanbanError("board.execution_missing_handoff") }

func checkpointIDs(c CoordinatorCheckpoint) []string {
	ids := make([]string, 0, len(c.Members))
	for id := range c.Members {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func readCheckpoint(tx *Transaction, group string) (c CoordinatorCheckpoint, exists bool, err error) {
	b, exists, err := tx.ReadGroup(group, "checkpoint.json")
	if err != nil || !exists {
		return c, exists, err
	}
	if err = DecodeReviewJSON(b, &c); err != nil {
		return c, true, err
	}
	if c.Schema < 1 || c.Schema > checkpointSchema || c.GroupID != group || c.Revision == 0 || c.Authority.Epoch == 0 || strings.TrimSpace(c.Authority.Owner) == "" || !validDispatchID(c.Authority.Token) || c.ClaimHash == "" || c.Basis == "" || len(c.Members) == 0 || c.MemberVersion != coordinatorHash(checkpointIDs(c)) {
		return c, true, recordConflict("checkpoint identity or membership")
	}
	if _, err = orderedIDs(checkpointIDs(c), false); err != nil {
		return c, true, err
	}
	copy := c
	copy.ContentHash = ""
	if c.ContentHash != coordinatorHash(copy) {
		return c, true, recordConflict("checkpoint content digest")
	}
	history, ok, e := tx.ReadGroup(group, "checkpoints/"+strconv.FormatUint(c.Revision, 10)+".json")
	if e != nil {
		return c, true, e
	}
	if !ok || string(history) != reviewJSON(c) {
		return c, true, recordConflict("checkpoint history binding")
	}
	return c, true, nil
}

func orderedIDs(values []string, group bool) ([]string, error) {
	values = slices.Clone(values)
	slices.Sort(values)
	result := values[:0]
	for _, id := range values {
		valid := taskIDRe.MatchString(id)
		if group {
			valid = taskGroupRe.MatchString(id)
		}
		if !valid {
			return nil, kanbanError("board.transaction_invalid", id)
		}
		if len(result) == 0 || result[len(result)-1] != id {
			result = append(result, id)
		}
	}
	return result, nil
}

type CoordinatorRecovery struct {
	Schema             int    `json:"schema"`
	RecoveryID         string `json:"recovery_id"`
	GroupID            string `json:"group_id"`
	TaskID             string `json:"task_id"`
	Mode               string `json:"mode"`
	CheckpointRevision uint64 `json:"checkpoint_revision"`
	CoordinatorEpoch   uint64 `json:"coordinator_epoch"`
	Decision           string `json:"decision_reference"`
	Reason             string `json:"reason"`
	BlockedReason      string `json:"blocked_reason"`
	FromState          string `json:"from_state"`
	FromCycle          string `json:"from_cycle"`
	ToCycle            string `json:"to_cycle"`
	TransitionSeq      uint64 `json:"transition_seq,omitzero"`
	RecordedAt         string `json:"recorded_at"`
}

type CoordinatorConfirmation struct {
	RecoveryID string `json:"recovery_id"`
	Cycle      string `json:"cycle"`
}

type CoordinatorRemoval struct {
	Schema             int    `json:"schema"`
	RemovalID          string `json:"removal_id"`
	GroupID            string `json:"group_id"`
	TaskID             string `json:"task_id"`
	CheckpointRevision uint64 `json:"checkpoint_revision"`
	CoordinatorEpoch   uint64 `json:"coordinator_epoch"`
	Decision           string `json:"decision_reference"`
	Reason             string `json:"reason"`
	FromTaskGroup      string `json:"from_task_group"`
	RecordedAt         string `json:"recorded_at"`
}

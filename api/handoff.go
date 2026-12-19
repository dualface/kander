package api

import (
	"time"

	"github.com/dualface/kander/v2/internal/board"
)

const (
	HeaderHandoffStopWriteToken = "Kander-Handoff-Stop-Write-Token"

	StartModeManual      = "manual"
	StartModeAutoAdvance = "auto_advance"

	DefaultStopWriteTTL = 5 * time.Minute
	MaxStopWriteTTL     = 30 * time.Minute
)

const (
	CodeHandoffInvalid        = "handoff_invalid"
	CodeHandoffConflict       = "handoff_conflict"
	CodeStopWriteRequired     = "stop_write_required"
	CodeStopWriteExpired      = "stop_write_expired"
	CodeAuthorizationRequired = "authorization_required"
	CodeAuthorizationRevoked  = "authorization_revoked"
	CodeContractDrift         = "contract_drift"
)

const (
	EventHandoffChanged            = "handoff_changed"
	EventStartAuthorizationChanged = "start_authorization_changed"
)

type HandoffClaimCheck struct {
	FromTaskID     string `json:"from_task_id"`
	FromGeneration uint64 `json:"from_generation"`
	HandoffCommit  string `json:"handoff_commit"`
	WorktreeID     string `json:"worktree_id"`
	ConfirmationID string `json:"confirmation_id"`
}

type WorktreeRebuild struct {
	PreviousClientID string `json:"previous_client_id"`
	Decision         string `json:"decision"`
	Isolation        string `json:"isolation"`
}

type HandoffStage = board.HandoffStage

type HandoffCommitRequest struct {
	StopWriteProof   string       `json:"-"`
	Stage            HandoffStage `json:"stage,omitzero"`
	ToTaskID         string       `json:"to_task_id"`
	HeadBaseCommit   string       `json:"head_base_commit"`
	HandoffCommit    string       `json:"handoff_commit"`
	WorktreeID       string       `json:"worktree_id"`
	HostClientID     string       `json:"host_client_id,omitempty"`
	ExpectedRevision uint64       `json:"expected_revision,omitzero"`
}

type HandoffCommitResult struct {
	Task           Task                        `json:"task"`
	Record         board.HandoffRecord         `json:"record"`
	Intent         *board.SuccessorStartIntent `json:"intent,omitempty"`
	StopWriteToken string                      `json:"stop_write_token,omitempty"`
	Replayed       bool                        `json:"replayed,omitzero"`
}

type HandoffStopWriteRequest struct {
	FromGeneration uint64   `json:"from_generation"`
	ToTaskID       string   `json:"to_task_id"`
	WorktreeID     string   `json:"worktree_id"`
	HandoffCommit  string   `json:"handoff_commit"`
	ConfirmationID string   `json:"confirmation_id,omitempty"`
	TTL            Duration `json:"ttl_ms,omitzero"`
}

type HandoffStopWriteResult struct {
	Record       board.HandoffRecord                `json:"record"`
	Confirmation board.HandoffStopWriteConfirmation `json:"confirmation"`
	Replayed     bool                               `json:"replayed,omitzero"`
}

type HandoffBindingFact = board.HandoffBindingFact

type TaskHandoffView struct {
	RetryAttempt    string                      `json:"retry_attempt,omitempty"`
	Flow            *TaskFlow                   `json:"flow,omitempty"`
	DependencyError string                      `json:"dependency_error,omitempty"`
	Finish          *HandoffFinish              `json:"finish,omitempty"`
	Dependencies    []string                    `json:"dependencies,omitempty"`
	Repository      *HandoffBindingFact         `json:"repository,omitempty"`
	Review          *board.HandoffReview        `json:"review,omitempty"`
	Completion      *board.HandoffCompletion    `json:"completion,omitempty"`
	Outcome         string                      `json:"outcome,omitempty"`
	TaskID          string                      `json:"task_id"`
	State           string                      `json:"state"`
	Role            board.HandoffRole           `json:"role"`
	HeadTaskID      string                      `json:"head_task_id,omitempty"`
	TailTaskID      string                      `json:"tail_task_id,omitempty"`
	IncomingTaskID  string                      `json:"incoming_task_id,omitempty"`
	OutgoingTaskID  string                      `json:"outgoing_task_id,omitempty"`
	Members         []string                    `json:"members,omitempty"`
	Freeze          *board.HandoffChainFreeze   `json:"freeze,omitempty"`
	Record          *board.HandoffRecord        `json:"record,omitempty"`
	IncomingRecord  *board.HandoffRecord        `json:"incoming_record,omitempty"`
	Authorizations  []board.StartAuthorization  `json:"authorizations,omitempty"`
	Intent          *board.SuccessorStartIntent `json:"intent,omitempty"`
}

type NewStartAuthorization struct {
	ExpectedRepository *HandoffBindingFact           `json:"expected_repository,omitempty"`
	Schedule           bool                          `json:"schedule,omitzero"`
	PolicyEpoch        string                        `json:"policy_epoch,omitempty"`
	Scope              string                        `json:"scope"`
	Source             string                        `json:"source"`
	DecisionRef        string                        `json:"decision_ref"`
	GrantedBy          string                        `json:"granted_by,omitempty"`
	TargetHost         string                        `json:"target_host,omitempty"`
	TargetClientID     string                        `json:"target_client_id,omitempty"`
	Agent              string                        `json:"agent,omitempty"`
	Launcher           string                        `json:"launcher,omitempty"`
	PolicyRevision     uint64                        `json:"policy_revision,omitzero"`
	Cards              []board.AuthorizedCardBinding `json:"cards"`
}

type RevokeStartAuthorization struct {
	Reason    string `json:"reason"`
	RevokedBy string `json:"revoked_by,omitempty"`
}

type StartAuthorizationList struct {
	Authorizations []board.StartAuthorization `json:"authorizations"`
}

type EnsureHandoffIntentRequest struct {
	FromTaskID      string `json:"from_task_id"`
	ToTaskID        string `json:"to_task_id"`
	AuthorizationID string `json:"authorization_id"`
}

type EnsureHandoffIntentResult struct {
	Intent   board.SuccessorStartIntent `json:"intent"`
	Replayed bool                       `json:"replayed,omitzero"`
}

type HandoffIntentList struct {
	Intents []board.SuccessorStartIntent `json:"intents"`
}

type TaskFlow = board.TaskFlow
type HandoffFinish = board.HandoffFinish
type HandoffDismissal = board.HandoffDismissal

type HandoffFinishRequest struct {
	ExecutionID      string             `json:"execution_id"`
	Generation       uint64             `json:"generation"`
	Completion       string             `json:"completion"`
	ExpectedRevision uint64             `json:"expected_revision"`
	State            string             `json:"state"`
	Reason           string             `json:"reason,omitempty"`
	Dismissals       []HandoffDismissal `json:"dismissals"`
	Worktree         string             `json:"worktree"`
	Branch           string             `json:"branch"`
	Evidence         string             `json:"evidence"`
	Proof            string             `json:"proof,omitempty"`
}

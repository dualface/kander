package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/board"
)

const (
	ProtocolVersion             = 16
	RetirementProtocolVersion   = 16
	FinishProtocolVersion       = 15
	ScheduleProtocolVersion     = 14
	MinProtocolVersion          = 5
	AssessmentProtocolVersion   = 10
	EventProtocolVersion        = 11
	PrerequisiteProtocolVersion = 12
	HandoffProtocolVersion      = 13
)

const (
	HeaderOrchestration  = "Kander-Orchestration"
	HeaderProtocol       = "Kander-Protocol"
	HeaderIdempotencyKey = "Idempotency-Key"
	HeaderClaimToken     = "Kander-Claim-Token"
	HeaderClaimGen       = "Kander-Claim-Generation"
	HeaderClaims         = "Kander-Claims"
	HeaderPublication    = "Kander-Publication"
	HeaderClientID       = "Kander-Client-Id"
	HeaderOperationID    = "Kander-Operation-Id"
	HeaderEventSource    = "Kander-Event-Source"
	HeaderEventHop       = "Kander-Event-Hop"
)

const (
	CodeInvalidRequest           = "invalid_request"
	CodeForbidden                = "forbidden"
	CodeAttributionRequired      = "attribution_required"
	CodeNotFound                 = "not_found"
	CodeRouteNotFound            = "route_not_found"
	CodeMethodNotAllowed         = "method_not_allowed"
	CodeRevisionConflict         = "revision_conflict"
	CodeHeldByOther              = "held_by_other"
	CodeLeaseInvalid             = "lease_invalid"
	CodeLeaseActive              = "lease_active"
	CodeTakenOver                = "taken_over"
	CodeClaimRequired            = "claim_required"
	CodeRosterObservationExpired = "roster_observation_expired"
	CodeRosterIncomplete         = "roster_incomplete"
	CodeQuotaExceeded            = "quota_exceeded"
	CodeEvidenceIncomplete       = "evidence_incomplete"
	CodeProtocolIncompatible     = "protocol_incompatible"
	CodeIdempotencyMismatch      = "idempotency_mismatch"
	CodeProjectMismatch          = "project_mismatch"
	CodeBindingBusy              = "binding_busy"
	CodeProjectNotEmpty          = "project_not_empty"
	CodeBoardRejected            = "board_rejected"
	CodeNotReady                 = "not_ready"
	CodeIndexRebuilding          = "index_rebuilding"
	CodeDecisionReserved         = "decision_reserved"
	CodeConfirmationRequired     = "confirmation_required"
	CodeReviewCompacted          = "review_compacted"
	CodeGCRunning                = "gc_running"
	CodeImportCanceled           = "import_canceled"
	CodeEventHopLimit            = "event_hop_limit"
	CodeInternal                 = "internal"
)

type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	BoardCode string `json:"board_code,omitempty"`
	Status    int    `json:"-"`
}

func (e *Error) Error() string {
	if e.BoardCode != "" {
		return fmt.Sprintf("%s (%s): %s", e.Code, e.BoardCode, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

type VersionInfo struct {
	Protocol      int    `json:"protocol"`
	MinProtocol   int    `json:"min_protocol"`
	ServerVersion string `json:"server_version"`
}

type Health struct {
	Status string `json:"status"`
	Ready  bool   `json:"ready"`
	Detail string `json:"detail,omitempty"`
}

type Project struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Remote    string         `json:"remote,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	BoardPath string         `json:"board_path,omitempty"`
	Policy    *ProjectPolicy `json:"policy,omitempty"`
}

type ProjectList struct {
	Projects []Project `json:"projects"`
}

type RegisterProject struct {
	Name   string `json:"name"`
	Remote string `json:"remote,omitempty"`
	Local  string `json:"local,omitempty"`
	Mode   string `json:"mode,omitempty"`
}

type ClaimView struct {
	Observation    *AgentObservation `json:"observation,omitempty"`
	ClientID       string            `json:"client_id"`
	ExecutionID    string            `json:"execution_id"`
	Owner          string            `json:"owner"`
	Generation     uint64            `json:"generation"`
	Status         string            `json:"status"`
	ExpiresAt      time.Time         `json:"expires_at"`
	RenewedAt      time.Time         `json:"renewed_at"`
	BranchSnapshot *BranchSnapshot   `json:"branch_snapshot,omitempty"`
}

const (
	ClaimActive   = "active"
	ClaimLapsed   = "lapsed"
	ClaimLost     = "lost"
	ClaimReleased = "released"
)

func ClaimStands(status string) bool { return status == ClaimActive || status == ClaimLapsed }

type MoveReceipt struct {
	Dispatch *board.Dispatch `json:"dispatch,omitempty"`
	Replayed bool            `json:"replayed"`
}

type Task struct {
	HandoffReport     string            `json:"handoff_report,omitempty"`
	Flow              *TaskFlow         `json:"flow,omitempty"`
	HandoffBase       string            `json:"handoff_base,omitempty"`
	HandoffReviewSize string            `json:"handoff_review_size,omitempty"`
	HandoffOutcome    string            `json:"handoff_outcome,omitempty"`
	SharedWorktreeID  string            `json:"shared_worktree_id,omitempty"`
	MoveReceipt       *MoveReceipt      `json:"move_receipt,omitempty"`
	Delivery          *DeliveryEvidence `json:"delivery,omitempty"`
	ObservedAt        time.Time         `json:"observed_at"`
	TaskID            string            `json:"task_id"`
	State             string            `json:"state"`
	Revision          uint64            `json:"revision"`
	OperationID       string            `json:"operation_id,omitempty"`
	Text              string            `json:"text"`
	Claim             *ClaimView        `json:"claim,omitempty"`
}

type TaskSummary struct {
	Flow           *TaskFlow    `json:"flow,omitempty"`
	HandoffOutcome string       `json:"handoff_outcome,omitempty"`
	Revision       uint64       `json:"revision"`
	TaskID         string       `json:"task_id"`
	Title          string       `json:"title"`
	State          string       `json:"state"`
	Kind           string       `json:"kind"`
	Difficulty     string       `json:"difficulty,omitempty"`
	Risk           string       `json:"risk,omitempty"`
	Scale          string       `json:"scale,omitempty"`
	Type           string       `json:"type"`
	TaskGroup      string       `json:"task_group"`
	HandoffTo      string       `json:"handoff_to,omitempty"`
	Owner          string       `json:"owner"`
	Submitter      string       `json:"submitter"`
	Request        bool         `json:"request"`
	Assignee       string       `json:"assignee"`
	DecisionMode   DecisionMode `json:"decision_mode"`
	CreatedAt      string       `json:"created_at"`
	StartedAt      string       `json:"started_at"`
	CompletedAt    string       `json:"completed_at"`
	Time           string       `json:"time"`
	Result         string       `json:"result"`
	Claim          *ClaimView   `json:"claim,omitempty"`
	Session        string       `json:"session,omitempty"`
	Window         string       `json:"window,omitempty"`
}

type TaskList struct {
	ObservedAt time.Time     `json:"observed_at"`
	Tasks      []TaskSummary `json:"tasks"`
	Cursor     string        `json:"cursor"`
	Warnings   []string      `json:"warnings,omitempty"`
	NextCursor string        `json:"next_cursor,omitempty"`
}

type TaskListOptions struct {
	State, Assignee, Submitter, Group, Search, Cursor string
	DecisionMode                                      DecisionMode
	Limit                                             int
}

const MaxTaskListLimit = 1000

type TaskAccess struct {
	Submitter    string       `json:"submitter"`
	Request      bool         `json:"request"`
	Assignee     string       `json:"assignee"`
	DecisionMode DecisionMode `json:"decision_mode"`
	State        string       `json:"state"`
	Revision     uint64       `json:"revision"`
}

type NewTask struct {
	Type        string `json:"type"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Language    string `json:"language"`
	Large       bool   `json:"large,omitzero"`
	Difficulty  string `json:"difficulty,omitempty"`
	Risk        string `json:"risk,omitempty"`
	Scale       string `json:"scale,omitempty"`
	Submitter   string `json:"submitter,omitempty"`
	Description string `json:"description,omitempty"`
}

type Assign struct {
	Assignee         string  `json:"assignee"`
	ExpectedRevision *uint64 `json:"expected_revision,omitempty"`
}

type Document struct {
	Authorization    board.ExecutionAuthorization `json:"authorization,omitzero"`
	Path             string                       `json:"path"`
	Text             string                       `json:"text"`
	SHA256           string                       `json:"sha256"`
	ExpectedRevision uint64                       `json:"expected_revision"`
	ContractDecision string                       `json:"contract_decision,omitempty"`
}

type Move struct {
	Handoff          *board.HandoffConfirmation   `json:"handoff,omitempty"`
	Authorization    board.ExecutionAuthorization `json:"authorization,omitzero"`
	DeliveryCommit   string                       `json:"delivery_commit,omitempty"`
	Disposition      *board.ArtifactReference     `json:"disposition,omitempty"`
	State            string                       `json:"state"`
	Result           string                       `json:"result,omitempty"`
	Reason           string                       `json:"reason,omitempty"`
	Decision         string                       `json:"decision,omitempty"`
	DuplicateOf      string                       `json:"duplicate_of,omitempty"`
	ExpectedRevision *uint64                      `json:"expected_revision,omitempty"`
}

type Confirm struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ConfirmedBy      string `json:"confirmed_by,omitempty"`
}

type PrerequisiteAttestation struct {
	TaskRevision uint64   `json:"task_revision"`
	TargetBranch string   `json:"target_branch"`
	BaseCommit   string   `json:"base_commit,omitempty"`
	VerifiedIDs  []string `json:"verified_ids"`
}

type ClaimRequest struct {
	SharedHostProof    string                   `json:"shared_host_proof,omitempty"`
	SharedWorktreeID   string                   `json:"shared_worktree_id,omitempty"`
	Rebuild            *WorktreeRebuild         `json:"rebuild,omitempty"`
	ExpectedRevision   uint64                   `json:"expected_revision,omitzero"`
	ObservationTicket  string                   `json:"observation_ticket,omitempty"`
	PreviousPresence   *AgentObservation        `json:"previous_presence,omitempty"`
	Dispatch           *board.DispatchTakeover  `json:"dispatch,omitempty"`
	ClientID           string                   `json:"client_id"`
	ExecutionID        string                   `json:"execution_id"`
	Owner              string                   `json:"owner"`
	Decision           string                   `json:"decision,omitempty"`
	ExpectedGeneration uint64                   `json:"expected_generation,omitzero"`
	Start              *StartInput              `json:"start,omitempty"`
	PolicyRevision     uint64                   `json:"policy_revision,omitzero"`
	BranchMode         string                   `json:"branch_mode,omitempty"`
	StartOrderID       string                   `json:"start_order_id,omitempty"`
	Launcher           string                   `json:"launcher,omitempty"`
	PrerequisiteCheck  *PrerequisiteAttestation `json:"prerequisite_check,omitempty"`
	StartMode          string                   `json:"start_mode,omitempty"`
	AuthorizationID    string                   `json:"authorization_id,omitempty"`
	IntentDedupeKey    string                   `json:"intent_dedupe_key,omitempty"`
	HandoffCheck       *HandoffClaimCheck       `json:"handoff_check,omitempty"`
}

type StartInput struct {
	Session      string `json:"session,omitempty"`
	Window       string `json:"window,omitempty"`
	ExecResolved string `json:"exec_resolved,omitempty"`
}

const (
	ExecutionWindow    = "window"
	ExecutionSession   = "session"
	ExecutionConfirm   = "confirm"
	ExecutionRollback  = "rollback"
	ExecutionUnresolve = "unresolve"
	ExecutionAdopt     = "adopt"
	ExecutionWorkspace = "workspace"
	ExecutionRelease   = "release"
)

type ExecutionState struct {
	ObservationTicket string                  `json:"observation_ticket"`
	Task              Task                    `json:"task"`
	Record            board.ExecutionRecord   `json:"record"`
	Standing          board.ExecutionStanding `json:"standing"`
}

type ExecutionUpdate struct {
	Branch            string            `json:"branch,omitempty"`
	ObservationTicket string            `json:"observation_ticket,omitempty"`
	Reason            string            `json:"reason,omitempty"`
	Decision          string            `json:"decision,omitempty"`
	ExpectedRevision  uint64            `json:"expected_revision,omitzero"`
	Presence          *AgentObservation `json:"presence,omitempty"`
	Action            string            `json:"action"`
	Window            string            `json:"window,omitempty"`
	SessionBefore     string            `json:"session_before,omitempty"`
	SessionAfter      string            `json:"session_after,omitempty"`
	ExecResolved      string            `json:"exec_resolved,omitempty"`
}

type ClaimGrant struct {
	Claim         ClaimView `json:"claim"`
	Token         string    `json:"token"`
	Task          Task      `json:"task"`
	RenewInterval Duration  `json:"renew_interval"`
	TTL           Duration  `json:"ttl"`
}

type Renewal struct {
	Claim          ClaimView `json:"claim"`
	PolicyEpoch    string    `json:"policy_epoch,omitempty"`
	PolicyRevision uint64    `json:"policy_revision,omitzero"`
}

type Handoff struct {
	At             time.Time `json:"at"`
	FromGeneration uint64    `json:"from_generation"`
	ToGeneration   uint64    `json:"to_generation"`
	FromClient     string    `json:"from_client"`
	ToClient       string    `json:"to_client"`
	Owner          string    `json:"owner"`
	Decision       string    `json:"decision"`
}

const (
	RequestFix    = "fix"
	RequestSync   = "sync"
	RequestWrapUp = "wrap-up"
	RequestReview = "review"
	RequestStop   = "stop"
	RequestNote   = "note"

	MaxRequestMessage = 64 << 10

	RequestOpen       = "open"
	RequestAccepted   = "accepted"
	RequestDone       = "done"
	RequestRejected   = "rejected"
	RequestSuperseded = "superseded"
)

type CollabRequest struct {
	AcceptWithin     Duration             `json:"accept_within_ms,omitzero"`
	Dispatch         *board.DispatchInput `json:"dispatch,omitempty"`
	CardRevision     uint64               `json:"card_revision,omitzero"`
	Revision         uint64               `json:"revision"`
	ID               string               `json:"id"`
	TaskID           string               `json:"task_id"`
	Kind             string               `json:"kind"`
	Message          string               `json:"message"`
	FromClient       string               `json:"from_client"`
	TargetGeneration uint64               `json:"target_generation"`
	Status           string               `json:"status"`
	Note             string               `json:"note,omitempty"`
	CreatedAt        time.Time            `json:"created_at"`
	UpdatedAt        time.Time            `json:"updated_at"`
}

func DispatchRequestKind(dispatchKind string) (string, error) {
	switch dispatchKind {
	case RequestFix, RequestSync, RequestWrapUp:
		return dispatchKind, nil
	}
	return "", &Error{Code: CodeInvalidRequest, Message: fmt.Sprintf("dispatch kind %q is not fix, sync or wrap-up", dispatchKind)}
}

type NewCollabRequest struct {
	AcceptWithin     Duration             `json:"accept_within_ms,omitzero"`
	Dispatch         *board.DispatchInput `json:"dispatch,omitempty"`
	CardRevision     uint64               `json:"card_revision,omitzero"`
	Kind             string               `json:"kind"`
	Message          string               `json:"message"`
	FromClient       string               `json:"from_client"`
	TargetGeneration uint64               `json:"target_generation"`
}

type CollabAnswer struct {
	ExpectedRevision uint64 `json:"expected_revision,omitzero"`
	Status           string `json:"status"`
	Note             string `json:"note,omitempty"`
}

const (
	MaxEventHop              = 16
	MaxEventDataBytes        = 16 * 1024
	MaxEventMemberIDs        = 64
	DefaultEventLimit        = 256
	DefaultEventHistoryLimit = 100
	MaxEventLimit            = 1000
	MaxEventTypeFilters      = 64
	MaxEventProjectFilters   = 64
)

const (
	EventGroupChanged         = "group_changed"
	EventTaskChanged          = "task_changed"
	EventClaimChanged         = "claim_changed"
	EventRequest              = "request_changed"
	EventProjectPolicyChanged = "project_policy_changed"
	EventStartOrderChanged    = "start_order_changed"
	EventProjectChanged       = "project_changed"
	EventHostChanged          = "host_changed"
)

type Event struct {
	GroupID     string          `json:"group_id,omitempty"`
	Seq         uint64          `json:"seq"`
	Kind        string          `json:"kind"`
	TaskID      string          `json:"task_id,omitempty"`
	State       string          `json:"state,omitempty"`
	Revision    uint64          `json:"revision,omitzero"`
	Generation  uint64          `json:"generation,omitzero"`
	RequestID   string          `json:"request_id,omitempty"`
	OrderID     string          `json:"order_id,omitempty"`
	At          time.Time       `json:"at"`
	EventID     string          `json:"event_id,omitempty"`
	Type        string          `json:"type,omitempty"`
	ProjectID   string          `json:"project_id,omitempty"`
	ProjectName string          `json:"project_name,omitempty"`
	SubjectKind string          `json:"subject_kind,omitempty"`
	SubjectID   string          `json:"subject_id,omitempty"`
	PrevState   string          `json:"prev_state,omitempty"`
	Actor       string          `json:"actor,omitempty"`
	Source      string          `json:"source,omitempty"`
	Hop         int             `json:"hop,omitzero"`
	Data        json.RawMessage `json:"data,omitempty"`
}

type EventPage struct {
	Cursor         string  `json:"cursor"`
	Reset          bool    `json:"reset,omitzero"`
	HasMore        bool    `json:"has_more,omitzero"`
	Events         []Event `json:"events"`
	PolicyEpoch    string  `json:"policy_epoch,omitempty"`
	PolicyRevision uint64  `json:"policy_revision,omitzero"`
}

type Duration int64

func (d Duration) Std() time.Duration { return time.Duration(d) * time.Millisecond }

func DurationOf(d time.Duration) Duration { return Duration(d / time.Millisecond) }

var (
	projectNameRe = regexp.MustCompile(ProjectNamePattern)
	identityRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
)

const ProjectNamePattern = `^[A-Za-z][A-Za-z0-9_-]{0,127}$`

const ProjectNameRule = "a project name starts with an ASCII letter and contains only ASCII letters, digits, '_' and '-', at most 128 characters"

func ValidProjectName(name string) bool { return projectNameRe.MatchString(name) }

const projectDirPrefixLimit = 48

func projectHash(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:8])
}

func ProjectID(name string) string { return "p-" + projectHash(name) }

func ProjectDirName(name string) string {
	prefix := strings.ToLower(name)
	return prefix[:min(len(prefix), projectDirPrefixLimit)] + "-" + projectHash(name)
}

func ValidIdentity(value string) bool { return identityRe.MatchString(value) }

type IssueImport struct {
	Snapshot   json.RawMessage `json:"snapshot"`
	Type       string          `json:"type,omitempty"`
	Language   string          `json:"language"`
	Large      bool            `json:"large,omitzero"`
	Difficulty string          `json:"difficulty,omitempty"`
	Risk       string          `json:"risk,omitempty"`
	Scale      string          `json:"scale,omitempty"`
	Submitter  string          `json:"submitter,omitempty"`
}

type ClaimProof struct {
	Token      string `json:"token"`
	Generation uint64 `json:"generation"`
}

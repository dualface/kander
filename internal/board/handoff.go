package board

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/handoffcontract"
)

type HandoffRole string

const (
	HandoffRoleStandalone HandoffRole = "standalone"
	HandoffRoleHead       HandoffRole = "head"
	HandoffRoleMiddle     HandoffRole = "middle"
	HandoffRoleTail       HandoffRole = "tail"
)

const (
	AuthorizationScopeSingleCard = "single_card"
	AuthorizationScopeChain      = "handoff_chain"
	AuthorizationScopeTaskSet    = "task_set"

	AuthorizationSourceUser   = "user"
	AuthorizationSourceLeader = "leader"

	AuthorizationStatusActive   = "active"
	AuthorizationStatusRevoked  = "revoked"
	AuthorizationStatusConsumed = "consumed"

	IntentPending   = "pending"
	IntentOrdered   = "ordered"
	IntentClaimed   = "claimed"
	IntentCancelled = "cancelled"
	IntentBlocked   = "blocked"
)

type HandoffBindingFact struct {
	ProjectID       string `json:"project_id"`
	Remote          string `json:"remote,omitempty"`
	Mode            string `json:"mode,omitempty"`
	BindingRevision uint64 `json:"binding_revision,omitzero"`
}

type HandoffChainFreeze struct {
	StartedAt          time.Time          `json:"started_at,omitzero"`
	ContractDigest     string             `json:"contract_digest,omitempty"`
	ThreatDigest       string             `json:"threat_digest,omitempty"`
	ReviewSize         string             `json:"review_size,omitempty"`
	WorktreeGeneration uint64             `json:"worktree_generation,omitzero"`
	WorktreeClientID   string             `json:"worktree_client_id,omitempty"`
	SchemaVersion      int                `json:"schema_version"`
	TaskID             string             `json:"task_id"`
	Role               HandoffRole        `json:"role"`
	HeadTaskID         string             `json:"head_task_id"`
	TailTaskID         string             `json:"tail_task_id"`
	IncomingTaskID     string             `json:"incoming_task_id,omitempty"`
	OutgoingTaskID     string             `json:"outgoing_task_id,omitempty"`
	ChainMembers       []string           `json:"chain_members"`
	IntegrationTarget  string             `json:"integration_target"`
	BranchMode         string             `json:"branch_mode,omitempty"`
	Binding            HandoffBindingFact `json:"binding"`
	HeadBaseCommit     string             `json:"head_base_commit,omitempty"`
	WorktreeID         string             `json:"worktree_id,omitempty"`
	FrozenAt           time.Time          `json:"frozen_at"`
	FrozenByExecution  string             `json:"frozen_by_execution"`
}

type HandoffStopWriteConfirmation struct {
	ConfirmationID string    `json:"confirmation_id"`
	HostClientID   string    `json:"host_client_id"`
	WorktreeID     string    `json:"worktree_id"`
	HandoffCommit  string    `json:"handoff_commit"`
	FromGeneration uint64    `json:"from_generation"`
	ConfirmedAt    time.Time `json:"confirmed_at"`
	ExpiresAt      time.Time `json:"expires_at"`
}

type HandoffStage struct {
	Acceptance  string `json:"acceptance"`
	KnownIssues string `json:"known_issues"`
	Interfaces  string `json:"interfaces"`
}

func (s HandoffStage) Valid() bool {
	for _, text := range []string{s.Acceptance, s.KnownIssues, s.Interfaces} {
		if strings.TrimSpace(text) == "" || len(text) > 16384 || strings.ContainsRune(text, 0) {
			return false
		}
	}
	return true
}

type HandoffRecord struct {
	Stage           HandoffStage                  `json:"stage,omitzero"`
	SchemaVersion   int                           `json:"schema_version"`
	ProjectID       string                        `json:"project_id"`
	FromTaskID      string                        `json:"from_task_id"`
	ToTaskID        string                        `json:"to_task_id"`
	HeadTaskID      string                        `json:"head_task_id"`
	TailTaskID      string                        `json:"tail_task_id"`
	FromExecutionID string                        `json:"from_execution_id"`
	FromGeneration  uint64                        `json:"from_generation"`
	HostClientID    string                        `json:"host_client_id"`
	HeadBaseCommit  string                        `json:"head_base_commit"`
	HandoffCommit   string                        `json:"handoff_commit"`
	WorktreeID      string                        `json:"worktree_id"`
	RecordedAt      time.Time                     `json:"recorded_at"`
	StopWrite       *HandoffStopWriteConfirmation `json:"stop_write,omitempty"`
}

func (r HandoffRecord) SameCore(other HandoffRecord) bool {
	return r.Stage == other.Stage && r.ProjectID == other.ProjectID &&
		r.FromTaskID == other.FromTaskID &&
		r.ToTaskID == other.ToTaskID &&
		r.FromExecutionID == other.FromExecutionID &&
		r.FromGeneration == other.FromGeneration &&
		r.HostClientID == other.HostClientID &&
		r.HeadBaseCommit == other.HeadBaseCommit &&
		r.HandoffCommit == other.HandoffCommit &&
		r.WorktreeID == other.WorktreeID
}

type AuthorizedCardBinding struct {
	ExpectedRevision  uint64      `json:"expected_revision,omitzero"`
	Prerequisites     []string    `json:"prerequisites,omitempty"`
	TaskID            string      `json:"task_id"`
	ContractDigest    string      `json:"contract_digest"`
	IntegrationTarget string      `json:"integration_target"`
	Role              HandoffRole `json:"role,omitempty"`
	IncomingTaskID    string      `json:"incoming_task_id,omitempty"`
	OutgoingTaskID    string      `json:"outgoing_task_id,omitempty"`
}

type StartAuthorization struct {
	Schedule       map[string]ScheduledStart `json:"schedule,omitempty"`
	Repository     *HandoffBindingFact       `json:"repository,omitempty"`
	SchemaVersion  int                       `json:"schema_version"`
	ID             string                    `json:"id"`
	ProjectID      string                    `json:"project_id"`
	Scope          string                    `json:"scope"`
	Source         string                    `json:"source"`
	DecisionRef    string                    `json:"decision_ref"`
	GrantedBy      string                    `json:"granted_by"`
	TargetHost     string                    `json:"target_host,omitempty"`
	TargetClientID string                    `json:"target_client_id,omitempty"`
	Agent          string                    `json:"agent,omitempty"`
	Launcher       string                    `json:"launcher,omitempty"`
	PolicyEpoch    string                    `json:"policy_epoch,omitempty"`
	PolicyRevision uint64                    `json:"policy_revision,omitzero"`
	Cards          []AuthorizedCardBinding   `json:"cards"`
	Status         string                    `json:"status"`
	RevokedReason  string                    `json:"revoked_reason,omitempty"`
	RevokedBy      string                    `json:"revoked_by,omitempty"`
	CreatedAt      time.Time                 `json:"created_at"`
	UpdatedAt      time.Time                 `json:"updated_at"`
	RevokedAt      *time.Time                `json:"revoked_at,omitempty"`
}

func (a StartAuthorization) BindingFor(taskID string) (AuthorizedCardBinding, bool) {
	for _, c := range a.Cards {
		if c.TaskID == taskID {
			return c, true
		}
	}
	return AuthorizedCardBinding{}, false
}

type SuccessorStartIntent struct {
	SchemaVersion     int       `json:"schema_version"`
	DedupeKey         string    `json:"dedupe_key"`
	ProjectID         string    `json:"project_id"`
	FromTaskID        string    `json:"from_task_id"`
	FromGeneration    uint64    `json:"from_generation"`
	ToTaskID          string    `json:"to_task_id"`
	AuthorizationID   string    `json:"authorization_id"`
	ContractDigest    string    `json:"contract_digest"`
	IntegrationTarget string    `json:"integration_target"`
	HeadBaseCommit    string    `json:"head_base_commit"`
	HandoffCommit     string    `json:"handoff_commit"`
	WorktreeID        string    `json:"worktree_id"`
	HostClientID      string    `json:"host_client_id"`
	Status            string    `json:"status"`
	StartOrderID      string    `json:"start_order_id,omitempty"`
	ClaimGeneration   uint64    `json:"claim_generation,omitzero"`
	BlockReason       string    `json:"block_reason,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

func HandoffIntentDedupeKey(projectID, fromTaskID string, fromGeneration uint64, toTaskID string) string {
	sum := sha256.Sum256([]byte(projectID + "\x00" + fromTaskID + "\x00" + strconv.FormatUint(fromGeneration, 10) + "\x00" + toTaskID))
	return "hi-" + hex.EncodeToString(sum[:8])
}

var contractAcceptanceTickRe = regexp.MustCompile(`(?m)^- \[[xX]\] `)

func ContractDigest(text string) string {
	fields := frozenContract(text)
	if ac, ok := fields[SectionAcceptanceCriteria]; ok {
		fields[SectionAcceptanceCriteria] = contractAcceptanceTickRe.ReplaceAllString(ac, "- [ ] ")
	}
	raw, _ := json.Marshal(fields)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func DeriveHandoffRole(hasIncoming, hasOutgoing bool) HandoffRole {
	switch {
	case !hasIncoming && !hasOutgoing:
		return HandoffRoleStandalone
	case !hasIncoming && hasOutgoing:
		return HandoffRoleHead
	case hasIncoming && hasOutgoing:
		return HandoffRoleMiddle
	default:
		return HandoffRoleTail
	}
}

func (tx *Tx) syncHandoffEdgeIndex(taskID, specText string) error {
	next := HandoffToFrom(specText)
	if next != "" && !taskIDRe.MatchString(next) {
		next = ""
	}
	outPath := "outgoing/" + taskID
	prevBytes, found, err := tx.ReadGroupDocument(HandoffControlGroup, outPath)
	if err != nil {
		return err
	}
	prev := ""
	if found {
		prev = strings.TrimSpace(string(prevBytes))
	}
	if prev == next {
		return nil
	}
	if prev != "" {
		if _, err := tx.DeleteGroupDocument(HandoffControlGroup, "incoming/"+prev+"/"+taskID); err != nil {
			return err
		}
	}
	if next == "" {
		if found {
			if _, err := tx.DeleteGroupDocument(HandoffControlGroup, outPath); err != nil {
				return err
			}
		}
		return nil
	}
	if err := tx.PutGroupDocument(HandoffControlGroup, outPath, []byte(next)); err != nil {
		return err
	}
	return tx.PutGroupDocument(HandoffControlGroup, "incoming/"+next+"/"+taskID, []byte("1"))
}

func (r *ReadTx) OutgoingHandoff(taskID string) (string, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return "", err
	}
	raw, found, err := r.ReadGroupDocument(HandoffControlGroup, "outgoing/"+id)
	if err != nil {
		return "", err
	}
	if found {
		return strings.TrimSpace(string(raw)), nil
	}
	if doc, ok, docErr := r.ReadDocument(id, "spec.md"); docErr == nil && ok {
		return HandoffToFrom(string(doc)), nil
	}
	return "", nil
}

func (r *ReadTx) IncomingHandoffs(taskID string) ([]string, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return nil, err
	}
	prefix := "incoming/" + id + "/"
	paths, err := r.ListGroupDocuments(HandoffControlGroup, prefix)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		src := strings.TrimPrefix(p, prefix)
		if taskIDRe.MatchString(src) {
			out = append(out, src)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (r *ReadTx) AllHandoffEdges() (map[string]string, map[string][]string, error) {
	paths, err := r.ListGroupDocuments(HandoffControlGroup, "outgoing/")
	if err != nil {
		return nil, nil, err
	}
	outgoing := make(map[string]string, len(paths))
	incoming := make(map[string][]string, len(paths))
	for _, p := range paths {
		src := strings.TrimPrefix(p, "outgoing/")
		raw, found, err := r.ReadGroupDocument(HandoffControlGroup, p)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			continue
		}
		dst := strings.TrimSpace(string(raw))
		if dst == "" {
			continue
		}
		outgoing[src] = dst
		incoming[dst] = append(incoming[dst], src)
	}
	for dst := range incoming {
		slices.Sort(incoming[dst])
	}
	return outgoing, incoming, nil
}

func (r *ReadTx) HandoffRoleOf(taskID string) (HandoffRole, []string, string, error) {
	in, err := r.IncomingHandoffs(taskID)
	if err != nil {
		return HandoffRoleStandalone, nil, "", err
	}
	out, err := r.OutgoingHandoff(taskID)
	if err != nil {
		return HandoffRoleStandalone, nil, "", err
	}
	return DeriveHandoffRole(len(in) > 0, out != ""), in, out, nil
}

func (r *ReadTx) GetHandoffFreeze(taskID string) (HandoffChainFreeze, bool, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return HandoffChainFreeze{}, false, err
	}
	var out HandoffChainFreeze
	found, err := r.readGroupJSON(HandoffControlGroup, "freezes/"+id+".json", &out)
	return out, found, err
}

func (tx *Tx) PutHandoffFreeze(f HandoffChainFreeze) error {
	if f.SchemaVersion == 0 {
		f.SchemaVersion = 1
	}
	return tx.putGroupJSON(HandoffControlGroup, "freezes/"+f.TaskID+".json", f)
}

func (r *ReadTx) ListHandoffFreezes() ([]HandoffChainFreeze, error) {
	paths, err := r.ListGroupDocuments(HandoffControlGroup, "freezes/")
	if err != nil {
		return nil, err
	}
	out := make([]HandoffChainFreeze, 0, len(paths))
	for _, p := range paths {
		var f HandoffChainFreeze
		found, err := r.readGroupJSON(HandoffControlGroup, p, &f)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, f)
		}
	}
	return out, nil
}

func (r *ReadTx) GetHandoffRecord(fromTaskID string) (HandoffRecord, bool, error) {
	id, err := NormalizeTaskID(fromTaskID)
	if err != nil {
		return HandoffRecord{}, false, err
	}
	var out HandoffRecord
	found, err := r.readGroupJSON(HandoffControlGroup, "records/"+id+".json", &out)
	return out, found, err
}

func (tx *Tx) PutHandoffRecord(rec HandoffRecord) error {
	if rec.SchemaVersion == 0 {
		rec.SchemaVersion = 1
	}
	return tx.putGroupJSON(HandoffControlGroup, "records/"+rec.FromTaskID+".json", rec)
}

func (r *ReadTx) ListHandoffRecords() ([]HandoffRecord, error) {
	paths, err := r.ListGroupDocuments(HandoffControlGroup, "records/")
	if err != nil {
		return nil, err
	}
	out := make([]HandoffRecord, 0, len(paths))
	for _, p := range paths {
		var rec HandoffRecord
		found, err := r.readGroupJSON(HandoffControlGroup, p, &rec)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (r *ReadTx) GetStartAuthorization(authID string) (StartAuthorization, bool, error) {
	if !validDispatchID(authID) {
		return StartAuthorization{}, false, kanbanError("board.transaction_invalid", authID)
	}
	var out StartAuthorization
	found, err := r.readGroupJSON(HandoffControlGroup, "authorizations/"+authID+".json", &out)
	return out, found, err
}

func (tx *Tx) PutStartAuthorization(auth StartAuthorization) error {
	if auth.SchemaVersion == 0 {
		auth.SchemaVersion = 1
	}
	return tx.putGroupJSON(HandoffControlGroup, "authorizations/"+auth.ID+".json", auth)
}

func (r *ReadTx) ListStartAuthorizations() ([]StartAuthorization, error) {
	paths, err := r.ListGroupDocuments(HandoffControlGroup, "authorizations/")
	if err != nil {
		return nil, err
	}
	out := make([]StartAuthorization, 0, len(paths))
	for _, p := range paths {
		var auth StartAuthorization
		found, err := r.readGroupJSON(HandoffControlGroup, p, &auth)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, auth)
		}
	}
	return out, nil
}

func (r *ReadTx) ActiveAuthorizationsForTask(taskID string) ([]StartAuthorization, error) {
	all, err := r.ListStartAuthorizations()
	if err != nil {
		return nil, err
	}
	var matched []StartAuthorization
	for _, auth := range all {
		if auth.Status != AuthorizationStatusActive {
			continue
		}
		if _, ok := auth.BindingFor(taskID); ok {
			matched = append(matched, auth)
		}
	}
	return matched, nil
}

func (r *ReadTx) GetSuccessorStartIntent(dedupeKey string) (SuccessorStartIntent, bool, error) {
	if !validDispatchID(dedupeKey) {
		return SuccessorStartIntent{}, false, kanbanError("board.transaction_invalid", dedupeKey)
	}
	var out SuccessorStartIntent
	found, err := r.readGroupJSON(HandoffControlGroup, "intents/"+dedupeKey+".json", &out)
	return out, found, err
}

func (tx *Tx) PutSuccessorStartIntent(intent SuccessorStartIntent) error {
	if intent.SchemaVersion == 0 {
		intent.SchemaVersion = 1
	}
	return tx.putGroupJSON(HandoffControlGroup, "intents/"+intent.DedupeKey+".json", intent)
}

func (r *ReadTx) ListSuccessorStartIntents() ([]SuccessorStartIntent, error) {
	paths, err := r.ListGroupDocuments(HandoffControlGroup, "intents/")
	if err != nil {
		return nil, err
	}
	out := make([]SuccessorStartIntent, 0, len(paths))
	for _, p := range paths {
		var intent SuccessorStartIntent
		found, err := r.readGroupJSON(HandoffControlGroup, p, &intent)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, intent)
		}
	}
	return out, nil
}

func (r *ReadTx) IsHandoffParticipant(taskID string) (bool, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return false, err
	}
	row, found, err := r.GetTaskRow(id)
	if err != nil {
		return false, err
	}
	if found && row.Summary.State == "handed_off" {
		return true, nil
	}
	out, err := r.OutgoingHandoff(id)
	if err != nil {
		return false, err
	}
	if out != "" {
		return true, nil
	}
	in, err := r.IncomingHandoffs(id)
	if err != nil {
		return false, err
	}
	if len(in) > 0 {
		return true, nil
	}
	if _, frozen, err := r.GetHandoffFreeze(id); err != nil {
		return false, err
	} else if frozen {
		return true, nil
	}
	if _, rec, err := r.GetHandoffRecord(id); err != nil {
		return false, err
	} else if rec {
		return true, nil
	}
	return false, nil
}

func HandoffKernelPhase(state string) handoffcontract.Phase {
	switch state {
	case "backlog":
		return handoffcontract.PhaseDraft
	case "todo":
		return handoffcontract.PhaseTodo
	case "working", "review":
		return handoffcontract.PhaseWorking
	case "handed_off":
		return handoffcontract.PhaseHandedOff
	case "done":
		return handoffcontract.PhaseDone
	default:
		return handoffcontract.PhaseTerminated
	}
}

func HandoffKernelAuthStatus(status string) handoffcontract.AuthStatus {
	switch status {
	case AuthorizationStatusActive:
		return handoffcontract.AuthStatusActive
	case AuthorizationStatusRevoked:
		return handoffcontract.AuthStatusRevoked
	default:
		return handoffcontract.AuthStatusNone
	}
}

func HandoffKernelIntentState(status string) handoffcontract.IntentState {
	switch status {
	case IntentPending:
		return handoffcontract.IntentStatePending
	case IntentOrdered:
		return handoffcontract.IntentStateOrdered
	case IntentClaimed:
		return handoffcontract.IntentStateClaimed
	case IntentCancelled:
		return handoffcontract.IntentStateCancelled
	case IntentBlocked:
		return handoffcontract.IntentStateBlocked
	default:
		return handoffcontract.IntentStateNone
	}
}

func StepHandoffContract(s handoffcontract.State, ev handoffcontract.Event) (handoffcontract.State, bool) {
	maxGen := max(s.PredGen, max(s.HandoffGen, s.SuccGen)) + 2
	return handoffcontract.Step(s, ev, handoffcontract.Params{MaxGen: uint32(maxGen)})
}

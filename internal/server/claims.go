package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
)

type claimRecord struct {
	Observation      *api.AgentObservation `json:"observation,omitempty"`
	TaskID           string                `json:"task_id"`
	ClientID         string                `json:"client_id"`
	ExecutionID      string                `json:"execution_id"`
	Owner            string                `json:"owner"`
	Generation       uint64                `json:"generation"`
	TokenHash        string                `json:"token_hash"`
	Status           string                `json:"status"`
	ExpiresAt        time.Time             `json:"expires_at"`
	RenewedAt        time.Time             `json:"renewed_at"`
	Handoffs         []api.Handoff         `json:"handoffs,omitempty"`
	OriginalText     string                `json:"original_text,omitempty"`
	LaunchRecordID   string                `json:"launch_record_id,omitempty"`
	LaunchRevision   uint64                `json:"launch_revision,omitzero"`
	ExecutorEvidence bool                  `json:"executor_evidence,omitzero"`
	BranchSnapshot   *api.BranchSnapshot   `json:"branch_snapshot,omitempty"`
	StartOrderID     string                `json:"start_order_id,omitempty"`
}

const claimPending = "pending"

type holder struct {
	publication string
	members     map[string]api.ClaimProof
	invalid     error
	token       string
	generation  uint64
	clientID    string
	basis       *coordinatorBasis
}

func (s *Server) token(project, task, execution string, generation uint64) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(project + "\x00" + task + "\x00" + execution + "\x00" + strconv.FormatUint(generation, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) stopWriteToken(project, task, execution string, generation uint64, hostClientID string) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte("handoff-stop-write\x00" + project + "\x00" + task + "\x00" + execution + "\x00" + strconv.FormatUint(generation, 10) + "\x00" + hostClientID))
	return hex.EncodeToString(mac.Sum(nil))
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (r claimRecord) view(now time.Time) *api.ClaimView {
	return visibleClaim(r.storedView(), now)
}

func (r claimRecord) storedView() api.ClaimView {
	return api.ClaimView{
		Observation: r.Observation, ClientID: r.ClientID, ExecutionID: r.ExecutionID, Owner: r.Owner,
		Generation: r.Generation, Status: r.Status, ExpiresAt: r.ExpiresAt, RenewedAt: r.RenewedAt,
		BranchSnapshot: r.BranchSnapshot,
	}
}

func visibleClaim(view api.ClaimView, now time.Time) *api.ClaimView {
	if s, ok := claimStatuses[view.Status]; ok {
		view.Status = claimStatusNames[serverclaim.Shown(serverclaim.State{Status: s, Live: now.Before(view.ExpiresAt)}, serverclaim.Params{})]
	}
	return &view
}

func claimedState(state string) bool { return state == "working" || state == "review" }

func (p *project) requireHolder(task string, h holder) (claimRecord, error) {
	r, _, err := p.holderDecision(task, h, true, writeEvent(false))
	return r, err
}

func (p *project) requireHolderTx(rd *board.ReadTx, task string, h holder) (claimRecord, error) {
	r, _, err := p.holderDecisionTx(rd, task, h, true, writeEvent(false))
	return r, err
}

package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientrequestreceipt"
)

// DispatchProposal identifies a prepare intent before an optional ID and
// evidence defaults are filled in. Unlike notes, a retry after output failure
// must recover the original generated ID.
type DispatchProposal board.DispatchInput

type requestCall struct {
	Schema    int                  `json:"schema"`
	ServerURL string               `json:"server_url"`
	ProjectID string               `json:"project_id"`
	ClientID  string               `json:"client_id"`
	TaskID    string               `json:"task_id"`
	Key       string               `json:"key"`
	Input     api.NewCollabRequest `json:"input"`
	Phase     string               `json:"phase"`
	Result    *api.CollabRequest   `json:"result,omitempty"`
	UpdatedAt time.Time            `json:"updated_at"`

	ProposalDigest string `json:"proposal_digest,omitempty"`
}

// RecoverRequest reconciles an earlier uncertain call before a command derives
// a new generation, baseline or dispatch ID. It never substitutes fresh inputs.
func (s *Session) RecoverRequest(ctx context.Context, logical any) (api.CollabRequest, bool, error) {
	return s.requestCall(ctx, logical, nil)
}

// SendRequest persists the operation key and immutable input before transport.
// A completed call permits a later intentional message; an uncertain one must
// reconcile its original key and subject first, including after process restart.
func (s *Session) SendRequest(ctx context.Context, key, task string, input api.NewCollabRequest, logical any) (api.CollabRequest, error) {
	input.FromClient = s.Client.ClientID()
	if key == "" {
		key = client.NewKey()
	}
	call := &requestCall{Schema: 1, ServerURL: s.ServerURL, ProjectID: s.Info.ID, ClientID: s.Client.ClientID(), TaskID: task, Key: key, Input: input, Phase: "pending"}
	value, _, err := s.requestCall(ctx, logical, call)
	return value, err
}

func (s *Session) requestCall(ctx context.Context, logical any, fresh *requestCall) (value api.CollabRequest, found bool, err error) {
	identity, err := json.Marshal(logical)
	if err != nil {
		return value, false, err
	}
	sum := sha256.Sum256(identity)
	proposal, preparing := logical.(DispatchProposal)
	var digest string
	if preparing {
		digest = hex.EncodeToString(sum[:])
		if proposal.ID != "" {
			// Serialize corrections under the original ID. The digest still
			// distinguishes changed evidence from a retry of a pending call.
			sum = sha256.Sum256([]byte("dispatch-proposal\x00" + proposal.TaskID + "\x00" + proposal.ID))
		}
		if fresh != nil {
			fresh.ProposalDigest = digest
		}
	}
	root, err := s.LocalDataRoot()
	if err != nil {
		return value, false, err
	}
	dir := filepath.Join(root, "request-calls")
	if err := fs.EnsurePrivateDirectory(s.Home, dir, true); err != nil {
		return value, false, err
	}
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
	file, err := fs.OpenLockFile(s.Home, path+".lock")
	if err != nil {
		return value, false, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	lock, err := fs.LockExclusive(file)
	if err != nil {
		return value, false, err
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	data, exists, err := fs.ReadRegularFileIfExists(s.Home, path)
	if err != nil {
		return value, false, err
	}
	var stored requestCall
	if exists {
		if err := json.Unmarshal(data, &stored); err != nil {
			return value, false, errors.New(config.Text("remote.request_receipt_damaged", path))
		}
		if stored.Schema != 1 || stored.Phase != "pending" && stored.Phase != "complete" && stored.Phase != "failed" || stored.ServerURL != s.ServerURL || stored.ProjectID != s.Info.ID || stored.ClientID != s.Client.ClientID() || !api.ValidIdentity(stored.TaskID) || stored.Key == "" {
			return value, false, errors.New(config.Text("remote.request_receipt_damaged", path))
		}
	}
	if preparing && exists {
		switch stored.Phase {
		case "pending":
			if stored.ProposalDigest != digest {
				return value, false, &api.Error{Code: api.CodeIdempotencyMismatch, Message: config.Text("remote.dispatch_proposal_changed")}
			}
		case "complete":
			// An explicit ID is also checked by the command against the
			// current server proposal. An implicit ID exists only here.
			if proposal.ID == "" {
				known, present, _, err := s.inspectRequestCall(ctx, stored, "")
				if err == nil && !present {
					err = errors.New(config.Text("remote.request_recovery_mismatch"))
				}
				return known, true, err
			}
		case "failed":
			if fresh != nil && proposal.ID != "" {
				// The service retained the refusal under the first key. A
				// corrected attempt must remain replayable under its own key.
				next := requestInputDigest(fresh.TaskID, fresh.Input)
				if next == requestInputDigest(stored.TaskID, stored.Input) {
					fresh.Key = stored.Key
				} else {
					sum := sha256.Sum256([]byte(fresh.Key + "\x00" + next))
					fresh.Key = "dispatch-proposal-" + hex.EncodeToString(sum[:])
				}
			}
		}
	}
	rcState := projectReceiptState(exists, stored)
	if fresh == nil {
		var ok bool
		rcState, ok = stepClientRequestReceipt(rcState, clientrequestreceipt.BeginRecover{})
		if !ok {
			return value, false, nil
		}
		fresh = &stored
	} else {
		newKey, newInput := uint64(1), uint64(1)
		if exists {
			if fresh.Key != stored.Key {
				newKey = 2
			}
			if requestInputDigest(fresh.TaskID, fresh.Input) != requestInputDigest(stored.TaskID, stored.Input) {
				newInput = 2
			}
		}
		var ok bool
		rcState, ok = stepClientRequestReceipt(rcState, clientrequestreceipt.BeginSend{NewKey: newKey, NewInput: newInput})
		if !ok {
			return value, false, nil
		}
		if exists && rcState.Call == clientrequestreceipt.CallStepInspecting && rcState.KeySlot == 1 && rcState.InputSlot == 1 {
			fresh = &stored
		} else {
			fresh.Phase = receiptPhaseString(rcState.Phase)
		}
	}
	found = true
	store := func() error {
		fresh.UpdatedAt = time.Now().UTC()
		data, err := json.Marshal(fresh)
		if err != nil {
			return err
		}
		return fs.WriteTextAtomic(s.Home, path, string(data), true)
	}
	if rcState.Call == clientrequestreceipt.CallStepInspecting {
		known, present, mismatch, readErr := s.inspectRequestCall(ctx, *fresh, "")
		if readErr != nil {
			if mismatch {
				rcState.ServerCommitted = true
				rcState, _ = stepClientRequestReceipt(rcState, clientrequestreceipt.InspectHit{FactsMatch: false})
			} else {
				rcState, _ = stepClientRequestReceipt(rcState, clientrequestreceipt.SendTransient{})
			}
			return value, true, fmt.Errorf("%s: %w", config.Text("remote.request_pending", path, api.CollaborationRequestID(fresh.Key)), readErr)
		}
		if present {
			rcState.ServerCommitted = true
			var ok bool
			rcState, ok = stepClientRequestReceipt(rcState, clientrequestreceipt.InspectHit{FactsMatch: true})
			if !ok {
				return value, true, errors.New(config.Text("remote.request_recovery_mismatch"))
			}
			fresh.Phase, fresh.Result = receiptPhaseString(rcState.Phase), &known
			return known, true, store()
		}
		var ok bool
		rcState, ok = stepClientRequestReceipt(rcState, clientrequestreceipt.InspectMiss{})
		if !ok {
			return value, true, errors.New(config.Text("remote.request_recovery_mismatch"))
		}
		fresh.Phase = receiptPhaseString(rcState.Phase)
	}
	if err := store(); err != nil {
		return value, true, err
	}
	value, sendErr := s.Project.CreateRequest(ctx, fresh.Key, fresh.TaskID, fresh.Input)
	sendErr = RequestCreateError(fresh.Input.Kind, sendErr)
	if sendErr == nil && !requestFactsMatch(*fresh, value) {
		stepClientRequestReceipt(rcState, clientrequestreceipt.SendOk{FactsMatch: false})
		return value, true, errors.New(config.Text("remote.request_recovery_mismatch"))
	}
	// Inspect central facts even after a response was lost. A typed dispatch may
	// also have a canonical request from an earlier identical operation key.
	known, present, mismatch, readErr := s.inspectRequestCall(ctx, *fresh, value.ID)
	if mismatch {
		// A conflicting authoritative record must never settle the pending receipt.
		stepClientRequestReceipt(rcState, clientrequestreceipt.SendOk{FactsMatch: false})
		return api.CollabRequest{}, true, readErr
	}
	if present {
		value, sendErr = known, nil
	}

	if sendErr != nil {
		if requestFailureKnown(sendErr) {
			if next, ok := stepClientRequestReceipt(rcState, clientrequestreceipt.SendKnownFail{}); ok {
				rcState = next
				fresh.Phase = receiptPhaseString(rcState.Phase)
			}
			if saveErr := store(); saveErr != nil {
				return value, true, errors.Join(sendErr, saveErr)
			}
		} else if next, ok := stepClientRequestReceipt(rcState, clientrequestreceipt.SendTransient{}); ok {
			rcState = next
			fresh.Phase = receiptPhaseString(rcState.Phase)
		}
		if fresh.Phase == receiptPhaseString(clientrequestreceipt.ReceiptPhasePending) {
			return value, true, fmt.Errorf("%s: %w", config.Text("remote.request_pending", path, api.CollaborationRequestID(fresh.Key)), sendErr)
		}
		return value, true, sendErr
	}
	if next, ok := stepClientRequestReceipt(rcState, clientrequestreceipt.SendOk{FactsMatch: true}); ok {
		rcState = next
		fresh.Phase, fresh.Result = receiptPhaseString(rcState.Phase), &value
	}
	return value, true, store()
}

func (s *Session) inspectRequestCall(ctx context.Context, call requestCall, preferred string) (api.CollabRequest, bool, bool, error) {
	requests, err := s.Project.Requests(ctx, call.TaskID)
	if err != nil {
		return api.CollabRequest{}, false, false, err
	}
	for _, candidate := range requests {
		exact := candidate.ID == api.CollaborationRequestID(call.Key) || preferred != "" && candidate.ID == preferred
		idMatch := exact || call.Input.Dispatch != nil && candidate.Dispatch != nil && candidate.Dispatch.ID == call.Input.Dispatch.ID
		if !idMatch {
			continue
		}
		if requestFactsMatch(call, candidate) {
			return candidate, true, false, nil
		}
		if exact {
			return candidate, false, true, errors.New(config.Text("remote.request_recovery_mismatch"))
		}
	}
	return api.CollabRequest{}, false, false, nil
}

func requestFactsMatch(call requestCall, value api.CollabRequest) bool {
	in := call.Input
	if value.TaskID != call.TaskID || value.FromClient != call.ClientID || value.TargetGeneration != in.TargetGeneration || value.CardRevision != in.CardRevision || value.Kind != in.Kind || value.Message != in.Message || value.AcceptWithin != in.AcceptWithin {
		return false
	}
	if in.Dispatch == nil {
		return value.Dispatch == nil
	}
	if value.Dispatch == nil {
		return false
	}
	stored := *value.Dispatch
	if in.AcceptWithin != 0 {
		stored.CreatedAt, stored.ConfirmBy = time.Time{}, time.Time{}
	}
	left, _ := json.Marshal(stored)
	right, _ := json.Marshal(in.Dispatch)
	return string(left) == string(right)
}

func requestFailureKnown(err error) bool {
	return RequestFailureKnown(err)
}

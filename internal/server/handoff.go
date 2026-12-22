package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/handoffcontract"
)

type handoffStopWriteProof struct {
	TaskID         string `json:"task_id"`
	FromGeneration uint64 `json:"from_generation"`
	HostClientID   string `json:"host_client_id"`
	ExecutionID    string `json:"execution_id"`
	TokenHash      string `json:"token_hash"`
}

func stopWriteProofPath(taskID string) string {
	return "handoff-stop-write-proof/" + taskID + ".json"
}

func (p *project) withStopWriteToken(out outcome) outcome {
	if out.err != nil || out.status != http.StatusOK {
		return out
	}
	var res api.HandoffCommitResult
	raw, ok := out.body.(json.RawMessage)
	if !ok {
		data, err := json.Marshal(out.body)
		if err != nil {
			return outcome{err: err}
		}
		raw = data
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return outcome{err: err}
	}
	if res.Task.SharedWorktreeID == "" && res.Record.FromTaskID != "" && res.Record.FromExecutionID != "" && res.Record.FromGeneration != 0 && res.Record.HostClientID != "" {
		res.StopWriteToken = p.server.stopWriteToken(p.info.ID, res.Record.FromTaskID, res.Record.FromExecutionID, res.Record.FromGeneration, res.Record.HostClientID)
	}
	return outcome{status: out.status, body: res}
}

func (s *Server) handoffRoutes(mux *routeTable) {
	const task = "/api/v1/projects/{project}/tasks/{task}"
	s.projectRoute(mux, "POST "+task+"/handoff/finish", func(p *project, r *http.Request) outcome {
		var req api.HandoffFinishRequest
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.finishHandoff(scopeOf(r), r.PathValue("task"), req)
	})
	s.projectRoute(mux, "GET "+task+"/handoff", func(p *project, r *http.Request) outcome {
		if err := requireHandoffProtocolHeader(r); err != nil {
			return outcome{err: err}
		}
		view, err := p.taskHandoffView(r.Context(), r.PathValue("task"))
		return result(http.StatusOK, view, err)
	})
	s.projectRoute(mux, "POST "+task+"/handoff", func(p *project, r *http.Request) outcome {
		if err := requireHandoffProtocolHeader(r); err != nil {
			return outcome{err: err}
		}
		var req api.HandoffCommitRequest
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		req.StopWriteProof = r.Header.Get(api.HeaderHandoffStopWriteToken)
		return p.commitHandoff(scopeOf(r), r.PathValue("task"), req, holderOf(r))
	})
	s.projectRoute(mux, "POST "+task+"/handoff/stop-write", func(p *project, r *http.Request) outcome {
		if err := requireHandoffProtocolHeader(r); err != nil {
			return outcome{err: err}
		}
		var req api.HandoffStopWriteRequest
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.confirmHandoffStopWrite(scopeOf(r), r.PathValue("task"), req, r.Header.Get(api.HeaderClientID), holderOf(r), r.Header.Get(api.HeaderHandoffStopWriteToken))
	})
	s.projectRoute(mux, "GET /api/v1/projects/{project}/start-authorizations", func(p *project, r *http.Request) outcome {
		if err := requireHandoffProtocolHeader(r); err != nil {
			return outcome{err: err}
		}
		q, err := parseQueryValues(r.URL.RawQuery)
		if err != nil {
			return outcome{err: err}
		}
		taskFilter, err := singleQueryParam(q, "task")
		if err != nil {
			return outcome{err: err}
		}
		statusFilter, err := singleQueryParam(q, "status")
		if err != nil {
			return outcome{err: err}
		}
		list, listErr := p.listStartAuthorizations(r.Context(), taskFilter, statusFilter)
		return result(http.StatusOK, list, listErr)
	})
	s.projectRoute(mux, "POST /api/v1/projects/{project}/start-authorizations", func(p *project, r *http.Request) outcome {
		if err := requireHandoffProtocolHeader(r); err != nil {
			return outcome{err: err}
		}
		var req api.NewStartAuthorization
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		if req.Schedule {
			if err := s.authorizeSchedule(r, req); err != nil {
				return outcome{err: err}
			}
		}
		actor, err := attribution(r, req.GrantedBy)
		if err != nil {
			return outcome{err: err}
		}
		return p.createStartAuthorization(scopeOf(r), req, actor)
	})
	s.projectRoute(mux, "POST /api/v1/projects/{project}/start-authorizations/{authorization}/check-failure", func(p *project, r *http.Request) outcome {
		var req api.StartCheckFailure
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.reportCheckFailure(scopeOf(r), r.PathValue("authorization"), req)
	})
	s.projectRoute(mux, "POST /api/v1/projects/{project}/start-authorizations/{authorization}/revoke", func(p *project, r *http.Request) outcome {
		if err := requireHandoffProtocolHeader(r); err != nil {
			return outcome{err: err}
		}
		var req api.RevokeStartAuthorization
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		actor, err := attribution(r, req.RevokedBy)
		if err != nil {
			return outcome{err: err}
		}
		return p.revokeStartAuthorization(scopeOf(r), r.PathValue("authorization"), req, actor)
	})
	s.projectRoute(mux, "GET /api/v1/projects/{project}/handoff-intents", func(p *project, r *http.Request) outcome {
		if err := requireHandoffProtocolHeader(r); err != nil {
			return outcome{err: err}
		}
		q, err := parseQueryValues(r.URL.RawQuery)
		if err != nil {
			return outcome{err: err}
		}
		taskFilter, err := singleQueryParam(q, "task")
		if err != nil {
			return outcome{err: err}
		}
		statusFilter, err := singleQueryParam(q, "status")
		if err != nil {
			return outcome{err: err}
		}
		list, listErr := p.listHandoffIntents(r.Context(), taskFilter, statusFilter)
		return result(http.StatusOK, list, listErr)
	})
	s.projectRoute(mux, "POST /api/v1/projects/{project}/handoff-intents", func(p *project, r *http.Request) outcome {
		if err := requireHandoffProtocolHeader(r); err != nil {
			return outcome{err: err}
		}
		var req api.EnsureHandoffIntentRequest
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.ensureHandoffIntent(scopeOf(r), req, r.Header.Get(api.HeaderClientID))
	})
}

func peerProtocolOf(r *http.Request) int {
	peer, _ := strconv.Atoi(r.Header.Get(api.HeaderProtocol))
	return peer
}

func requireHandoffProtocolHeader(r *http.Request) error {
	if peerProtocolOf(r) < api.HandoffProtocolVersion {
		return apiError(api.CodeProtocolIncompatible, "handoff operations require protocol "+strconv.Itoa(api.HandoffProtocolVersion))
	}
	return nil
}

func requireFlowPeer(f *api.TaskFlow) error {
	if f != nil && f.Role != board.HandoffRoleStandalone {
		return apiError(api.CodeProtocolIncompatible, "shared worktree views require protocol "+strconv.Itoa(api.FinishProtocolVersion))
	}
	return nil
}

func (p *project) requireHandoffPeerForTask(r *http.Request) error {
	peer := peerProtocolOf(r)
	if peer >= api.FinishProtocolVersion || r.PathValue("task") == "" {
		return nil
	}
	id, err := board.NormalizeTaskID(r.PathValue("task"))
	if err != nil {
		return nil
	}
	return p.readTx(r.Context(), func(rd *board.ReadTx) error {
		return p.requireHandoffPeerTx(rd, id, peer)
	})
}

func (p *project) requireHandoffPeerForSpec(r *http.Request, doc api.Document) error {
	if peerProtocolOf(r) >= api.FinishProtocolVersion {
		return nil
	}
	if doc.Path == "spec.md" && board.HandoffToFrom(doc.Text) != "" {
		return apiError(api.CodeProtocolIncompatible, "writing HANDOFF_TO requires protocol "+strconv.Itoa(api.FinishProtocolVersion))
	}
	return nil
}

func (p *project) handoffBindingFact() board.HandoffBindingFact {
	p.server.mu.Lock()
	info := p.info
	rev := p.bindingRevision
	p.server.mu.Unlock()
	mode := ""
	if info.Remote != "" {
		if api.IsLocalRemote(info.Remote) {
			mode = "local"
		} else {
			mode = "origin"
		}
	}
	return board.HandoffBindingFact{
		ProjectID:       info.ID,
		Remote:          info.Remote,
		Mode:            mode,
		BindingRevision: rev,
	}
}

func (p *project) taskHandoffView(ctx context.Context, taskID string) (api.TaskHandoffView, error) {
	id, err := board.NormalizeTaskID(taskID)
	if err != nil {
		return api.TaskHandoffView{}, err
	}
	var out api.TaskHandoffView
	err = p.readTx(ctx, func(r *board.ReadTx) error {
		snap, err := r.Snapshot(id)
		if err != nil {
			return err
		}
		role, incoming, outgoing, err := r.HandoffRoleOf(id)
		if err != nil {
			return err
		}
		binding := p.handoffBindingFact()
		out = api.TaskHandoffView{
			Repository:     &binding,
			TaskID:         id,
			State:          snap.Entry.State,
			Role:           role,
			OutgoingTaskID: outgoing,
		}
		if len(incoming) == 1 {
			out.IncomingTaskID = incoming[0]
		}
		if freeze, frozen, err := r.GetHandoffFreeze(id); err != nil {
			return err
		} else if frozen {
			cp := freeze
			out.Freeze = &cp
			out.Role = freeze.Role
			out.HeadTaskID = freeze.HeadTaskID
			out.TailTaskID = freeze.TailTaskID
			out.IncomingTaskID = freeze.IncomingTaskID
			out.OutgoingTaskID = freeze.OutgoingTaskID
			out.Members = slices.Clone(freeze.ChainMembers)
			out.Finish, err = r.HandoffFinish(freeze.TailTaskID)
			if err != nil {
				return err
			}
			out.Outcome, out.Completion, err = r.HandoffOutcome(freeze)
			if err != nil {
				return err
			}
			if freeze.Role == board.HandoffRoleTail && freeze.WorktreeGeneration != 0 && claimedState(snap.Entry.State) {
				review, err := r.CumulativeReview(freeze)
				if err != nil {
					return err
				}
				out.Review = &review
			}
		} else if defaultTarget, dtErr := p.projectDefaultTargetBranch(nil); dtErr == nil {
			if chain, cErr := board.InspectHandoffChain(r, id, binding, defaultTarget); cErr == nil {
				out.Role = chain.Role
				out.HeadTaskID = chain.HeadTaskID
				out.TailTaskID = chain.TailTaskID
				out.IncomingTaskID = chain.IncomingTaskID
				out.OutgoingTaskID = chain.OutgoingTaskID
				out.Members = slices.Clone(chain.Members)
			}
		}
		if rec, found, err := r.GetHandoffRecord(id); err != nil {
			return err
		} else if found {
			cp := rec
			out.Record = &cp
		}
		if out.IncomingTaskID != "" {
			if rec, found, err := r.GetHandoffRecord(out.IncomingTaskID); err != nil {
				return err
			} else if found {
				cp := rec
				out.IncomingRecord = &cp
				key := board.HandoffIntentDedupeKey(p.info.ID, rec.FromTaskID, rec.FromGeneration, id)
				if intent, ok, err := r.GetSuccessorStartIntent(key); err != nil {
					return err
				} else if ok {
					cpIntent := intent
					out.Intent = &cpIntent
				}
			}
		}
		if snap.Entry.State == "backlog" || snap.Entry.State == "todo" {
			if deps, e := r.ScheduleDependencies(id); e == nil {
				out.Dependencies = deps
			} else {
				out.DependencyError = e.Error()
			}
		}
		auths, err := r.ActiveAuthorizationsForTask(id)
		if err != nil {
			return err
		}
		out.Authorizations = auths
		flows, err := readFlows(r)
		if err != nil {
			return err
		}
		out.Flow = flows[id]
		return nil
	})
	return out, err
}

func newHandoffID(prefix string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "-" + hex.EncodeToString(b), nil
}

func (p *project) commitHandoff(scope receiptScope, taskID string, req api.HandoffCommitRequest, h holder) outcome {
	id, err := board.NormalizeTaskID(taskID)
	if err != nil {
		return outcome{err: err}
	}
	toID, err := board.NormalizeTaskID(req.ToTaskID)
	if err != nil {
		return outcome{err: err}
	}
	if !api.CommitSHA(req.HeadBaseCommit) || !api.CommitSHA(req.HandoffCommit) {
		return outcome{err: apiError(api.CodeInvalidRequest, "head_base_commit and handoff_commit must be full 40-character commit SHAs")}
	}
	if !api.ValidIdentity(req.WorktreeID) {
		return outcome{err: apiError(api.CodeInvalidRequest, "worktree_id must be a valid identity")}
	}
	hostClientID := strings.TrimSpace(req.HostClientID)
	if hostClientID == "" {
		hostClientID = h.clientID
	}
	if !api.ValidIdentity(hostClientID) {
		return outcome{err: apiError(api.CodeInvalidRequest, "host_client_id must be a valid identity")}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	shouldRefresh := false
	defer p.refreshSchedulesIf(&shouldRefresh)
	defer p.unlockBoard()
	if _, err := p.verifySharedProof(id, h.clientID, h.generation, "commit", scope.key, req, req.StopWriteProof); err != nil {
		return outcome{err: err}
	}
	run := func() outcome {
		var res api.HandoffCommitResult
		var orders orderChanges
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			snap, err := tx.Snapshot(id)
			if err != nil {
				return err
			}
			now := p.server.now()
			if existing, found, err := tx.GetHandoffRecord(id); err != nil {
				return err
			} else if found {
				claim, claimFound, err := p.readClaimTx(&tx.ReadTx, id)
				if err != nil {
					return err
				}
				if !claimFound || h.token == "" || tokenHash(h.token) != claim.TokenHash || h.generation != existing.FromGeneration {
					return apiError(api.CodeHandoffConflict, "handoff already recorded for "+id+" at generation "+strconv.FormatUint(existing.FromGeneration, 10))
				}
				candidate := board.HandoffRecord{
					Stage:           req.Stage,
					ProjectID:       p.info.ID,
					FromTaskID:      id,
					ToTaskID:        toID,
					FromExecutionID: existing.FromExecutionID,
					FromGeneration:  h.generation,
					HostClientID:    hostClientID,
					HeadBaseCommit:  req.HeadBaseCommit,
					HandoffCommit:   req.HandoffCommit,
					WorktreeID:      req.WorktreeID,
				}
				if !existing.SameCore(candidate) {
					return apiError(api.CodeHandoffConflict, "conflicting handoff request for "+id)
				}
				taskView, err := p.taskFromTx(&tx.ReadTx, id, nil)
				if err != nil {
					return err
				}
				var intentPtr *board.SuccessorStartIntent
				key := board.HandoffIntentDedupeKey(p.info.ID, id, existing.FromGeneration, existing.ToTaskID)
				if intent, ok, err := tx.GetSuccessorStartIntent(key); err == nil && ok {
					cp := intent
					intentPtr = &cp
				}
				res = api.HandoffCommitResult{Task: taskView, Record: existing, Intent: intentPtr, Replayed: true}
				return p.stageOperationReceiptTx(tx, scope, "handoff:"+id, req, res)
			}

			if snap.Entry.State != "working" {
				return apiError(api.CodeHandoffInvalid, "task "+id+" is in "+snap.Entry.State+", not working")
			}
			if req.ExpectedRevision != 0 && req.ExpectedRevision != snap.Revision {
				return apiError(api.CodeRevisionConflict, "handoff input names an earlier card revision")
			}
			claim, err := p.requireHolderTx(&tx.ReadTx, id, h)
			if err != nil {
				return err
			}
			if hostClientID != claim.ClientID {
				return apiError(api.CodeHeldByOther, "handoff host_client_id must match the claim client")
			}
			defaultTarget, err := p.projectDefaultTargetBranch(claim.BranchSnapshot)
			if err != nil {
				return err
			}
			binding := p.handoffBindingFact()
			chain, err := board.InspectHandoffChain(&tx.ReadTx, id, binding, defaultTarget)
			if err != nil {
				return err
			}
			if chain.Role != board.HandoffRoleHead && chain.Role != board.HandoffRoleMiddle {
				return apiError(api.CodeHandoffInvalid, "task "+id+" has no outgoing handoff successor")
			}
			if chain.OutgoingTaskID != toID {
				return apiError(api.CodeHandoffConflict, "handoff target "+toID+" does not match HANDOFF_TO "+chain.OutgoingTaskID)
			}
			succSnap, err := tx.Snapshot(toID)
			if err != nil {
				return err
			}
			if succSnap.Entry.State != "todo" {
				return apiError(api.CodeHandoffInvalid, "successor "+toID+" is in "+succSnap.Entry.State+", expected todo")
			}
			if !chain.Frozen || chain.Freeze == nil {
				return apiError(api.CodeHandoffInvalid, "handoff requires a chain frozen when head was claimed")
			}
			if err := p.checkSharedStage(&tx.ReadTx, snap, *chain.Freeze, claim, req); err != nil {
				return err
			}
			wtMatch := true
			baseMatch := true
			if chain.Freeze.WorktreeID != "" && chain.Freeze.WorktreeID != req.WorktreeID {
				wtMatch = false
			}
			if chain.Freeze.HeadBaseCommit != "" && chain.Freeze.HeadBaseCommit != req.HeadBaseCommit {
				baseMatch = false
			}
			if latest, lErr := p.latestDeliveryTx(&tx.ReadTx, chain.HeadTaskID); lErr != nil {
				return lErr
			} else if latest != nil && latest.Purpose == "baseline" && latest.Commit != req.HeadBaseCommit {
				baseMatch = false
			}
			auth, authContractMatch, err := p.matchingAuthorizationForSuccessorTx(&tx.ReadTx, succSnap, chain.IntegrationTarget)
			if err != nil {
				return err
			}
			ks := handoffcontract.State{
				PredPhase:         board.HandoffKernelPhase(snap.Entry.State),
				SuccPhase:         board.HandoffKernelPhase(succSnap.Entry.State),
				Frozen:            true,
				PredGen:           claim.Generation,
				PredHeld:          true,
				HandoffRecorded:   false,
				AuthStatus:        handoffcontract.AuthStatusNone,
				AuthContractMatch: authContractMatch,
				IntentState:       handoffcontract.IntentStateNone,
				ChainBroken:       false,
			}
			if auth != nil {
				ks.AuthStatus = board.HandoffKernelAuthStatus(auth.Status)
			}
			if _, ok := board.StepHandoffContract(ks, handoffcontract.CommitHandoff{
				G:           claim.Generation,
				WtMatch:     wtMatch,
				TargetMatch: chain.OutgoingTaskID == toID,
				BaseMatch:   baseMatch,
			}); !ok {
				if !wtMatch || !baseMatch {
					return apiError(api.CodeHandoffConflict, "handoff worktree_id or head_base_commit conflicts with frozen chain")
				}
				return apiError(api.CodeHandoffInvalid, "handoff contract refused transition for "+id)
			}

			if err := tx.UpdateChainFreezeWorktree(chain.Members, req.HeadBaseCommit, req.WorktreeID); err != nil {
				return err
			}
			if orders, err = p.supersedeOrdersTx(&tx.ReadTx, claim, "a handoff to "+toID); err != nil {
				return err
			}
			claim.Status = api.ClaimReleased
			if _, err := tx.MoveEntry(snap.Entry, "handed_off", board.MoveOptions{HandoffTransition: true}); err != nil {
				return err
			}
			rec := board.HandoffRecord{
				Stage:           req.Stage,
				SchemaVersion:   1,
				ProjectID:       p.info.ID,
				FromTaskID:      id,
				ToTaskID:        toID,
				HeadTaskID:      chain.HeadTaskID,
				TailTaskID:      chain.TailTaskID,
				FromExecutionID: claim.ExecutionID,
				FromGeneration:  claim.Generation,
				HostClientID:    hostClientID,
				HeadBaseCommit:  req.HeadBaseCommit,
				HandoffCommit:   req.HandoffCommit,
				WorktreeID:      req.WorktreeID,
				RecordedAt:      now,
			}
			if err := tx.PutHandoffRecord(rec); err != nil {
				return err
			}
			if chain.Freeze.WorktreeGeneration == 0 {
				swToken := p.server.stopWriteToken(p.info.ID, id, claim.ExecutionID, claim.Generation, hostClientID)
				if err := p.putServiceJSON(tx, stopWriteProofPath(id), handoffStopWriteProof{
					TaskID:         id,
					FromGeneration: claim.Generation,
					HostClientID:   hostClientID,
					ExecutionID:    claim.ExecutionID,
					TokenHash:      tokenHash(swToken),
				}); err != nil {
					return err
				}
			}

			var createdIntent *board.SuccessorStartIntent
			if auth != nil && authContractMatch {
				intent, _, err := p.ensureIntentTx(tx, rec, succSnap, *auth, chain.IntegrationTarget, now)
				if err != nil {
					return err
				}
				cp := intent
				createdIntent = &cp
			}

			actor := scope.eventActor(claim.Owner)
			var outbox outboxCollector
			if err := p.writeClaimTx(tx, claim); err != nil {
				return err
			}
			if err := orders.stage(tx); err != nil {
				return err
			}
			if orderEvents, err := orders.events(p.info, scope.origin, actor, now); err != nil {
				return err
			} else {
				outbox.add(orderEvents...)
			}
			taskView, err := p.taskFromTx(&tx.ReadTx, id, nil)
			if err != nil {
				return err
			}
			if err := p.stageHandoffOutbox(tx, &outbox, taskView, rec, createdIntent, scope, actor, now); err != nil {
				return err
			}
			res = api.HandoffCommitResult{Task: taskView, Record: rec, Intent: createdIntent}
			return p.stageOperationReceiptTx(tx, scope, "handoff:"+id, req, res)
		})
		if err != nil {
			return outcome{err: err}
		}
		p.orderPublished(orders)
		shouldRefresh = true
		return outcome{status: http.StatusOK, body: res}
	}
	return p.withStopWriteToken(p.idempotent(scope, "handoff:"+id, req, run, func() (outcome, bool) { return outcome{}, false }))
}

func (p *project) confirmHandoffStopWrite(scope receiptScope, taskID string, req api.HandoffStopWriteRequest, clientID string, h holder, swToken string) outcome {
	id, err := board.NormalizeTaskID(taskID)
	if err != nil {
		return outcome{err: err}
	}
	toID, err := board.NormalizeTaskID(req.ToTaskID)
	if err != nil {
		return outcome{err: err}
	}
	if !api.ValidIdentity(clientID) || !api.ValidIdentity(req.WorktreeID) || !api.CommitSHA(req.HandoffCommit) || req.FromGeneration == 0 {
		return outcome{err: apiError(api.CodeInvalidRequest, "stop-write confirmation requires valid client_id, worktree_id, handoff_commit, and from_generation")}
	}
	if req.ConfirmationID != "" && !api.ValidIdentity(req.ConfirmationID) {
		return outcome{err: apiError(api.CodeInvalidRequest, "confirmation_id must be a valid identity")}
	}
	ttl := api.DefaultStopWriteTTL
	if req.TTL != 0 {
		ttl = req.TTL.Std()
		if ttl <= 0 || ttl > api.MaxStopWriteTTL {
			return outcome{err: apiError(api.CodeInvalidRequest, "ttl_ms must be positive and at most 30m")}
		}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	shared, err := p.verifySharedProof(id, clientID, req.FromGeneration, "confirm", scope.key, req, swToken)
	if err != nil {
		return outcome{err: err}
	}
	run := func() outcome {
		var res api.HandoffStopWriteResult
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			snap, err := tx.Snapshot(id)
			if err != nil {
				return err
			}
			if snap.Entry.State != "handed_off" {
				return apiError(api.CodeHandoffInvalid, "stop-write confirmation requires "+id+" to be in handed_off state")
			}
			rec, found, err := tx.GetHandoffRecord(id)
			if err != nil {
				return err
			}
			if !found {
				return apiError(api.CodeHandoffInvalid, "no handoff record exists for "+id)
			}
			claim, claimFound, err := p.readClaimTx(&tx.ReadTx, id)
			if err != nil {
				return err
			}
			var proof handoffStopWriteProof
			proofFound, err := p.readServiceJSON(&tx.ReadTx, stopWriteProofPath(id), &proof)
			if err != nil {
				return err
			}
			proofMatch := proofFound &&
				swToken != "" &&
				tokenHash(swToken) == proof.TokenHash &&
				proof.FromGeneration == rec.FromGeneration &&
				proof.HostClientID == rec.HostClientID &&
				clientID == rec.HostClientID
			claimMatch := claimFound &&
				h.token != "" &&
				tokenHash(h.token) == claim.TokenHash &&
				h.generation == rec.FromGeneration &&
				claim.ClientID == rec.HostClientID &&
				clientID == rec.HostClientID
			originHost := shared && clientID == rec.HostClientID && claimFound && claim.ExecutionID == rec.FromExecutionID || !shared && (proofMatch || claimMatch)
			payloadMatch := toID == rec.ToTaskID &&
				req.FromGeneration == rec.FromGeneration &&
				req.WorktreeID == rec.WorktreeID &&
				req.HandoffCommit == rec.HandoffCommit
			defaultTarget, err := p.projectDefaultTargetBranch(nil)
			if err != nil {
				return err
			}
			if _, err := board.InspectHandoffChain(&tx.ReadTx, id, p.handoffBindingFact(), defaultTarget); err != nil {
				return err
			}
			ks := handoffcontract.State{
				PredPhase:       board.HandoffKernelPhase(snap.Entry.State),
				HandoffRecorded: true,
				ChainBroken:     false,
			}
			if _, ok := board.StepHandoffContract(ks, handoffcontract.ConfirmStopWrite{
				OriginHost:   originHost,
				PayloadMatch: payloadMatch,
			}); !ok {
				if !originHost {
					return apiError(api.CodeForbidden, "only origin host "+rec.HostClientID+" may confirm stop-write for "+id)
				}
				return apiError(api.CodeHandoffConflict, "stop-write confirmation fields conflict with handoff record for "+id)
			}
			now := p.server.now()
			if rec.StopWrite != nil && req.ConfirmationID != "" && rec.StopWrite.ConfirmationID == req.ConfirmationID && now.Before(rec.StopWrite.ExpiresAt) {
				res = api.HandoffStopWriteResult{Record: rec, Confirmation: *rec.StopWrite, Replayed: true}
				return p.stageOperationReceiptTx(tx, scope, "handoff-stop-write:"+id, req, res)
			}
			confID := req.ConfirmationID
			if confID == "" {
				confID, err = newHandoffID("sw")
				if err != nil {
					return err
				}
			}
			conf := board.HandoffStopWriteConfirmation{
				ConfirmationID: confID,
				HostClientID:   clientID,
				WorktreeID:     rec.WorktreeID,
				HandoffCommit:  rec.HandoffCommit,
				FromGeneration: rec.FromGeneration,
				ConfirmedAt:    now,
				ExpiresAt:      now.Add(ttl),
			}
			rec.StopWrite = &conf
			if err := tx.PutHandoffRecord(rec); err != nil {
				return err
			}
			ev, err := newHandoffStopWriteEvent(p.info, rec, conf, scope.origin, scope.eventActor(clientID), now)
			if err != nil {
				return err
			}
			if err := p.stageOutboxBatch(tx, []api.Event{ev}); err != nil {
				return err
			}
			res = api.HandoffStopWriteResult{Record: rec, Confirmation: conf}
			return p.stageOperationReceiptTx(tx, scope, "handoff-stop-write:"+id, req, res)
		})
		return result(http.StatusOK, res, err)
	}
	return p.idempotent(scope, "handoff-stop-write:"+id, req, run, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) stageHandoffOutbox(tx *board.Tx, outbox *outboxCollector, taskView api.Task, rec board.HandoffRecord, intent *board.SuccessorStartIntent, scope receiptScope, actor string, now time.Time) error {
	moveEv := baseEvent(p.info, api.EventTaskChanged, api.EventTypeTaskMoved, "task", taskView.TaskID, scope.origin, actor, now)
	moveEv.TaskID, moveEv.PrevState, moveEv.State, moveEv.Revision = taskView.TaskID, "working", "handed_off", taskView.Revision
	if ev, err := buildEvent(moveEv, struct {
		ToTaskID string `json:"to_task_id"`
	}{rec.ToTaskID}); err != nil {
		return err
	} else {
		outbox.add(ev)
	}
	relEv := baseEvent(p.info, api.EventClaimChanged, api.EventTypeClaimReleased, "claim", taskView.TaskID, scope.origin, actor, now)
	relEv.TaskID, relEv.Generation, relEv.State = taskView.TaskID, rec.FromGeneration, api.ClaimReleased
	if ev, err := buildEvent(relEv, struct {
		Reason string `json:"reason"`
	}{"handed_off"}); err != nil {
		return err
	} else {
		outbox.add(ev)
	}
	hoEv := baseEvent(p.info, api.EventHandoffChanged, api.EventTypeHandoffRecorded, "handoff", rec.FromTaskID, scope.origin, actor, now)
	hoEv.TaskID, hoEv.Generation, hoEv.State = rec.FromTaskID, rec.FromGeneration, "handed_off"
	if ev, err := buildEvent(hoEv, struct {
		ToTaskID       string `json:"to_task_id"`
		HeadBaseCommit string `json:"head_base_commit"`
		HandoffCommit  string `json:"handoff_commit"`
		WorktreeID     string `json:"worktree_id"`
		HostClientID   string `json:"host_client_id"`
	}{rec.ToTaskID, rec.HeadBaseCommit, rec.HandoffCommit, rec.WorktreeID, rec.HostClientID}); err != nil {
		return err
	} else {
		outbox.add(ev)
	}
	if intent != nil {
		if ev, err := newHandoffIntentEvent(p.info, *intent, scope.origin, actor, now); err != nil {
			return err
		} else {
			outbox.add(ev)
		}
	}
	return p.stageOutboxBatch(tx, outbox.events)
}

func newHandoffStopWriteEvent(info api.Project, rec board.HandoffRecord, conf board.HandoffStopWriteConfirmation, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventHandoffChanged, api.EventTypeHandoffStopWriteConfirmed, "handoff", rec.FromTaskID, origin, actor, at)
	ev.TaskID, ev.Generation, ev.State = rec.FromTaskID, rec.FromGeneration, "handed_off"
	return buildEvent(ev, struct {
		ToTaskID       string `json:"to_task_id"`
		ConfirmationID string `json:"confirmation_id"`
		WorktreeID     string `json:"worktree_id"`
		HostClientID   string `json:"host_client_id"`
	}{rec.ToTaskID, conf.ConfirmationID, conf.WorktreeID, conf.HostClientID})
}

func newStartAuthorizationEvent(info api.Project, eventType string, auth board.StartAuthorization, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventStartAuthorizationChanged, eventType, "start_authorization", auth.ID, origin, actor, at)
	ev.State = auth.Status
	return buildEvent(ev, struct {
		Scope       string `json:"scope"`
		Source      string `json:"source"`
		DecisionRef string `json:"decision_ref"`
		CardCount   int    `json:"card_count"`
	}{auth.Scope, auth.Source, auth.DecisionRef, len(auth.Cards)})
}

func newHandoffIntentEvent(info api.Project, intent board.SuccessorStartIntent, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventHandoffChanged, api.EventTypeHandoffIntentChanged, "handoff_intent", intent.DedupeKey, origin, actor, at)
	ev.TaskID, ev.State, ev.OrderID = intent.ToTaskID, intent.Status, intent.StartOrderID
	return buildEvent(ev, struct {
		FromTaskID      string `json:"from_task_id"`
		FromGeneration  uint64 `json:"from_generation"`
		AuthorizationID string `json:"authorization_id"`
		WorktreeID      string `json:"worktree_id"`
		BlockReason     string `json:"block_reason,omitempty"`
	}{intent.FromTaskID, intent.FromGeneration, intent.AuthorizationID, intent.WorktreeID, intent.BlockReason})
}

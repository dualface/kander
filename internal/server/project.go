package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
)

type project struct {
	scheduleState                                   atomic.Uint64
	pinnedSlots                                     chan struct{}
	mu                                              sync.Mutex
	maintenance                                     sync.Mutex
	server                                          *Server
	info                                            api.Project
	dir                                             string
	nameValue                                       atomic.Pointer[string]
	root                                            string
	dbPath                                          string
	storeMu                                         sync.RWMutex
	store                                           *board.Store
	outboxPending                                   bool
	outboxSeq, controlEventSeq, committedBindingRev atomic.Uint64
	committedRenameRev                              atomic.Uint64
	registeredCreatedAt                             atomic.Int64
	committedBound, registeredCommitted             atomic.Bool
	starts                                          map[string]startCursor
	releaseRemarks                                  func()
	residualActivation                              string
	receiptReadFault                                func(string) error
	startupLeaseFloor                               time.Time
	policy                                          atomic.Pointer[api.ProjectPolicy]
	bindingBroken                                   bool
	bindingRevision                                 uint64
	renameBroken                                    bool
	renameRevision                                  uint64
	bindingFaultHook, policyFaultHook               func(string)
	renameFaultHook                                 func(string)
	readTxHook                                      func(context.Context)
	closeStoreHook                                  func()
	openOrders                                      map[string]api.StartOrder
}

func (p *project) setName(name string) {
	p.nameValue.Store(&name)
}

func (p *project) currentName() string {
	if ptr := p.nameValue.Load(); ptr != nil {
		return *ptr
	}
	return p.info.Name
}

func (p *project) log() *slog.Logger { return p.server.log.With("project", p.info.ID) }

func (p *project) open() error {
	if err := ensureDir(p.root, "control"); err != nil {
		return err
	}
	legacyBoardDir := filepath.Join(p.root, "board")
	backupDir := filepath.Join(p.root, "board.v2-legacy")
	hasDB, err := fs.RegularFileExists(p.root, p.dbPath)
	if err != nil {
		return err
	}
	hasLegacyBoard, err := fs.DirectoryExists(p.root, legacyBoardDir)
	if err != nil {
		return err
	}
	if !hasDB && hasLegacyBoard {
		if req := p.server.maintenance; req != nil && req.Project == p.info.Name {
			changed, err := p.migrateV2BetaBoard(req.Acknowledged)
			if err != nil {
				return err
			}
			p.server.maintenanceChanged = changed
		} else if p.server.initialLoad {
			if _, err := p.migrateV2BetaBoard(true); err != nil {
				return wrapAutoMigrationError(p.info.Name, err)
			}
		} else if p.server.maintenance != nil || p.server.offlineImportProject != "" {
			return legacyV2BetaError(p.info.Name)
		} else {
			return autoMigrationFailedError(p.info.Name)
		}
	} else if hasDB && hasLegacyBoard {
		pendingBackup, err := p.hasPendingV2BetaBackup()
		if err != nil {
			return err
		}
		if pendingBackup {
			if req := p.server.maintenance; req != nil && req.Project == p.info.Name {
				if err := p.finishV2BetaBackup(req.Acknowledged); err != nil {
					return err
				}
			} else if p.server.initialLoad {
				if err := p.finishV2BetaBackup(true); err != nil {
					return wrapAutoMigrationError(p.info.Name, err)
				}
			} else if p.server.maintenance != nil || p.server.offlineImportProject != "" {
				return legacyV2BetaError(p.info.Name)
			} else {
				return autoMigrationFailedError(p.info.Name)
			}
		}
	}
	store, err := board.OpenStore(p.dbPath)
	if err != nil {
		return err
	}
	store.WithClock(p.server.now)
	p.storeMu.Lock()
	p.store = store
	p.storeMu.Unlock()
	hasBackup := false
	if hasDB && !hasLegacyBoard {
		var backupErr error
		hasBackup, backupErr = fs.DirectoryExists(p.root, backupDir)
		if backupErr != nil {
			return backupErr
		}
	}
	snap, err := p.readOpenSnapshot(hasBackup || p.server.initialLoad, p.server.maintenance == nil)
	if err != nil {
		return err
	}
	migrationState := snap.migrationState
	if hasBackup && migrationState == v2BetaMigrationPendingBackup {
		if req := p.server.maintenance; req != nil && req.Project == p.info.Name {
			if !req.Acknowledged {
				return legacyV2BetaError(p.info.Name)
			}
			if err := p.finalizeV2BetaMeta(store); err != nil {
				return err
			}
			migrationState = v2BetaMigrationDone
		} else if p.server.initialLoad {
			if err := p.finalizeV2BetaMeta(store); err != nil {
				return wrapAutoMigrationError(p.info.Name, err)
			}
			migrationState = v2BetaMigrationDone
		} else if p.server.maintenance != nil || p.server.offlineImportProject != "" {
			return legacyV2BetaError(p.info.Name)
		} else {
			return autoMigrationFailedError(p.info.Name)
		}
	}
	if p.server.initialLoad {
		p.cleanupMigratedLegacyFilesWithState(migrationState)
	}
	if p.server.maintenance == nil {
		if snap.hasExclusions {
			if err := p.writeTx(context.Background(), func(tx *board.Tx) error { return tx.RecoverArchivedWithdrawals() }); err != nil {
				return err
			}
		}
		if err := p.openBindingAuditRows(snap.bindingAuditRows); err != nil {
			return err
		}
		if err := p.openRenameAuditRows(snap.renameAuditRows); err != nil {
			return err
		}
		if err := p.openPolicyFromSnapshot(snap.policy, snap.policyFound, snap.policyAuditRows); err != nil {
			return err
		}
		if err := p.openResidualActivationFromRaw(snap.residualRaw, snap.residualFound); err != nil {
			return err
		}
	}
	p.initOutboxAndDrainFromSnapshot(snap.pendingControlRows, snap.outboxRows)
	p.starts = map[string]startCursor{}
	if err := p.reconcileClaimsFromSnapshot(snap.claimsForReconcile, snap.pendingClaimOwners, snap.needsPrune, snap.hasExclusions); err != nil {
		return err
	}
	return boundaryRefreshStartupLeases(p)
}

type projectOpenSnapshot struct {
	migrationState     string
	hasExclusions      bool
	bindingAuditRows   []board.StoredBindingAudit
	renameAuditRows    []board.StoredRenameAudit
	policy             board.StoredPolicy
	policyFound        bool
	policyAuditRows    []board.StoredPolicyAudit
	residualRaw        string
	residualFound      bool
	pendingControlRows []board.StoredPendingControlEvent
	outboxRows         []board.StoredOutboxEntry
	claimsForReconcile []board.StoredClaimWithState
	pendingClaimOwners map[string]string
	needsPrune         bool
}

func (p *project) readOpenSnapshot(readMigrationMeta, online bool) (projectOpenSnapshot, error) {
	var snap projectOpenSnapshot
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var err error
		if readMigrationMeta {
			if state, found, e := r.GetMeta(v2BetaMigrationMetaKey); e != nil {
				return e
			} else if found {
				snap.migrationState = state
			}
		}
		if online {
			if snap.hasExclusions, err = r.HasGroupDocumentPrefix(board.ReviewControlGroup, "exclusions/"); err != nil {
				return err
			}
			if snap.bindingAuditRows, err = r.ListBindingAudit(); err != nil {
				return err
			}
			if snap.renameAuditRows, err = r.ListRenameAudit(); err != nil {
				return err
			}
			if snap.policy, snap.policyFound, err = r.GetPolicy(); err != nil {
				return err
			}
			if snap.policyAuditRows, err = r.ListPolicyAudit(); err != nil {
				return err
			}
			if snap.residualRaw, snap.residualFound, err = r.GetMeta("residual_activation"); err != nil {
				return err
			}
		}
		if snap.pendingControlRows, err = r.ListPendingControlEvents(); err != nil {
			return err
		}
		if snap.outboxRows, err = r.ListOutbox(0); err != nil {
			return err
		}
		if snap.claimsForReconcile, err = r.ListClaimsWithStateForReconcile(); err != nil {
			return err
		}
		for _, item := range snap.claimsForReconcile {
			if item.Claim.Status == claimPending && claimedState(item.TaskState) {
				if cardSnap, snapErr := r.Snapshot(item.Claim.TaskID); snapErr == nil {
					if snap.pendingClaimOwners == nil {
						snap.pendingClaimOwners = map[string]string{}
					}
					snap.pendingClaimOwners[item.Claim.TaskID] = board.MetadataFrom(cardSnap.Text, board.FieldOwner)
				}
			}
		}
		if online && !snap.hasExclusions {
			if snap.needsPrune, err = r.NeedsArchivePrune(); err != nil {
				return err
			}
		}
		return nil
	})
	return snap, err
}

func (p *project) evalClaimReconcile(item board.StoredClaimWithState, ownerFor func(taskID string) (string, bool)) (claimRecord, bool, error) {
	r, err := claimRecordFromStored(item.Claim)
	if err != nil {
		return claimRecord{}, false, err
	}
	k, err := p.projectClaim(r, true, claimedState(item.TaskState))
	if err != nil {
		return claimRecord{}, false, err
	}
	before := k.state.Status
	owner := false
	if r.Status == claimPending && claimedState(item.TaskState) {
		if cardOwner, ok := ownerFor(item.Claim.TaskID); ok {
			owner = cardOwner == r.Owner
		}
	}
	if !k.step(serverclaim.Reconcile{Owner: owner}) {
		return claimRecord{}, false, apiError(api.CodeLeaseInvalid, "claim reconciliation refused for task "+item.Claim.TaskID)
	}
	changed := k.state.Status != before
	switch k.state.Status {
	case serverclaim.StatusActive:
		if changed {
			r.Status, r.RenewedAt, r.ExpiresAt = api.ClaimActive, p.server.now(), p.server.now().Add(p.server.ttl)
		}
	case serverclaim.StatusReleased:
		r.Status = api.ClaimReleased
	}
	return r, changed, nil
}

func (p *project) reconcileClaimsFromSnapshot(claims []board.StoredClaimWithState, pendingOwners map[string]string, needsPrune, recheckPrune bool) error {
	anyClaimChanged := false
	for _, item := range claims {
		_, changed, err := p.evalClaimReconcile(item, func(taskID string) (string, bool) {
			owner, ok := pendingOwners[taskID]
			return owner, ok
		})
		if err != nil {
			return err
		}
		if changed {
			anyClaimChanged = true
		}
	}
	if recheckPrune && p.server.maintenance == nil {
		if err := p.readTx(context.Background(), func(r *board.ReadTx) error {
			var e error
			needsPrune, e = r.NeedsArchivePrune()
			return e
		}); err != nil {
			return err
		}
	}
	if !anyClaimChanged && !needsPrune {
		return nil
	}
	return p.writeTx(context.Background(), func(tx *board.Tx) error {
		if anyClaimChanged {
			freshClaims, err := tx.ListClaimsWithStateForReconcile()
			if err != nil {
				return err
			}
			for _, item := range freshClaims {
				r, changed, err := p.evalClaimReconcile(item, func(taskID string) (string, bool) {
					cardSnap, snapErr := tx.Snapshot(taskID)
					if snapErr != nil {
						return "", false
					}
					return board.MetadataFrom(cardSnap.Text, board.FieldOwner), true
				})
				if err != nil {
					return err
				}
				if changed {
					p.log().Info("claim reconciled", "task", item.Claim.TaskID, "generation", r.Generation, "status", r.Status)
					if err := p.writeClaimTx(tx, r); err != nil {
						return err
					}
				}
			}
		}
		if p.server.maintenance == nil && needsPrune {
			if _, err := tx.PruneArchived(); err != nil {
				return err
			}
		}
		return nil
	})
}

func (p *project) document(id, path string) (api.Document, error) {
	var out api.Document
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		s, err := r.Snapshot(id)
		if err != nil {
			return err
		}
		if path == "spec.md" {
			out = api.Document{Path: path, Text: s.Text, SHA256: digest(s.Text), ExpectedRevision: s.Revision}
			return nil
		}
		data, ok, err := r.ReadDocument(s.Entry.TaskID, path)
		if err != nil {
			return err
		}
		if !ok {
			return apiError(api.CodeNotFound, "document "+path+" does not exist")
		}
		out = api.Document{Path: path, Text: string(data), SHA256: digest(string(data)), ExpectedRevision: s.Revision}
		return nil
	})
	return out, err
}

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func (p *project) newTask(scope receiptScope, req api.NewTask, submitter string, peerProtocol int) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	var assessment *board.Assessment
	if peerProtocol >= api.AssessmentProtocolVersion {
		assessment = &board.Assessment{Difficulty: req.Difficulty, Risk: req.Risk, Scale: req.Scale, Present: true}
	} else if req.Difficulty != "" || req.Risk != "" || req.Scale != "" {
		return outcome{err: apiError(api.CodeProtocolIncompatible, "assessment fields require protocol "+strconv.Itoa(api.AssessmentProtocolVersion))}
	}
	run := func() outcome {
		var created api.Task
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			snapshot, err := tx.NewTask(board.NewTaskInput{
				Kind: req.Type, Slug: req.Slug, Title: req.Title, Language: req.Language, Large: req.Large, Submitter: submitter, Description: req.Description, Assessment: assessment,
			})
			if err != nil {
				return err
			}
			now := p.server.now()
			created = api.Task{ObservedAt: now, TaskID: snapshot.Entry.TaskID, State: snapshot.Entry.State, Revision: snapshot.Revision, OperationID: snapshot.OperationID, Text: snapshot.Text}
			if err := p.stageNewTaskEvent(tx, snapshot, scope, submitter, now); err != nil {
				return err
			}
			return p.stageOperationReceiptStatusTx(tx, scope, "new", req, http.StatusCreated, created)
		})
		if err != nil {
			return outcome{err: err}
		}
		if p.server.createFault != nil {
			p.server.createFault(created)
		}
		return outcome{status: http.StatusCreated, body: created}
	}
	return p.idempotent(scope, "new", req, run, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) putDocument(scope receiptScope, id string, doc api.Document, h holder) outcome {
	id, err := board.NormalizeTaskID(id)
	if err != nil {
		return outcome{err: err}
	}
	if err := p.lockBoardOnWait(p.server.documentLockWait); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	if !checkPutDocumentHTTPGuard(true, doc.SHA256 == digest(doc.Text)) {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, "document digest does not match the received bytes")}
	}
	run := func() outcome {
		var updated api.Task
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			s, err := tx.Snapshot(id)
			if err != nil {
				return err
			}
			var generation uint64
			var holderOwner string
			converting := doc.Path == "spec.md" && board.ConvertsRetiredSpec(s.Entry.TaskID, s.Text, doc.Text)
			if claimedState(s.Entry.State) {
				unclaimed, err := p.allowsUnclaimedConversionTx(&tx.ReadTx, s.Entry.TaskID, h, converting)
				if err != nil {
					return err
				}
				if !unclaimed {
					r, err := p.requireHolderTx(&tx.ReadTx, s.Entry.TaskID, h)
					if err != nil {
						return err
					}
					generation, holderOwner = r.Generation, r.Owner
				}
			}
			if err := p.mutationGuardTx(tx, s.Entry.TaskID, h, false, converting); err != nil {
				return err
			}
			if err := checkSharedDocument(&tx.ReadTx, s, doc); err != nil {
				return err
			}
			if err := tx.UpdateDocumentFull(s.Entry.TaskID, board.UpdateOptions{
				Document: doc.Path, Text: doc.Text, ExpectedRevision: doc.ExpectedRevision, ContractDecision: doc.ContractDecision,
			}); err != nil {
				return err
			}
			updated, err = p.commitTaskWrite(tx, scope, "put:"+id+":"+doc.Path, doc, s.Entry.TaskID, nil, false, func(tx *board.Tx, task *api.Task) error {
				return p.stagePutDocEvent(tx, task, generation, doc, scope, holderOwner, h.clientID)
			})
			return err
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: updated}
	}
	applied := func() (outcome, bool) {
		current, err := p.document(id, doc.Path)
		if err != nil || current.ExpectedRevision <= doc.ExpectedRevision {
			return outcome{}, false
		}
		if current.SHA256 != doc.SHA256 {
			if doc.Path != "spec.md" {
				return outcome{}, false
			}
			derived := board.DeriveSpecSize(doc.Text, current.Text)
			if digest(derived) != current.SHA256 {
				return outcome{}, false
			}
		}
		t, err := p.show(id)
		return outcome{status: http.StatusOK, body: t}, err == nil
	}
	return p.idempotent(scope, "put:"+id+":"+doc.Path, doc, run, applied)
}

func (p *project) move(scope receiptScope, id string, req api.Move, h holder) outcome {
	id, err := board.NormalizeTaskID(id)
	if err != nil {
		return outcome{err: err}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	shouldRefresh := false
	defer p.refreshSchedulesIf(&shouldRefresh)
	defer p.unlockBoard()
	run := func() outcome {
		var updated api.Task
		var orders orderChanges
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			snap, err := tx.Snapshot(id)
			if err != nil {
				return err
			}
			entry := snap.Entry
			from := entry.State
			if req.State == "working" && from != "review" {
				return apiError(api.CodeClaimRequired, "a move into working is a claim")
			}
			var claim claimRecord
			claimed := false
			if claimedState(from) {
				terminate := req.State == "archived" || req.State == "trash"
				event := writeEvent(false)
				if !claimedState(req.State) {
					event = leaveEvent(terminate)
				}
				r, found, err := p.holderDecisionTx(&tx.ReadTx, entry.TaskID, h, true, event)
				if err != nil {
					return err
				}
				claim, claimed = r, found
			}
			var nextClaim *claimRecord
			if claimed && !claimedState(req.State) {
				if orders, err = p.supersedeOrdersTx(&tx.ReadTx, claim, "a move to "+req.State); err != nil {
					return err
				}
				claim.Status = api.ClaimReleased
				nextClaim = &claim
			}
			{
				if err := p.mutationGuardTx(tx, id, h, req.State == "archived" || req.State == "trash"); err != nil {
					return err
				}
				if err := p.guardDeliveryMove(tx, snap, claim, req, h); err != nil {
					return err
				}
			}
			replayed := false
			if _, err := tx.MoveEntry(entry, req.State, board.MoveOptions{
				Replayed: &replayed, ServiceCompletion: true, ResidualActivation: p.residualActivation,
				Result: req.Result, Reason: req.Reason, Decision: req.Decision, DuplicateOf: req.DuplicateOf, ExpectedRevision: req.ExpectedRevision, Disposition: req.Disposition,
			}); err != nil {
				return err
			}
			moveActor := scope.eventActor(claim.Owner)
			var outbox outboxCollector
			updated, err = p.commitTaskWrite(tx, scope, "move:"+id, req, id, nextClaim, false, func(tx *board.Tx, task *api.Task) error {
				task.MoveReceipt = &api.MoveReceipt{Replayed: replayed}
				if !replayed {
					if err := p.cancelHandoffIntentsOnTerminalTx(tx, id, req.State, scope.origin, moveActor, &outbox, &orders, p.server.now()); err != nil {
						return err
					}
					return p.collectMoveEvents(&outbox, task, from, req, claimed, claim, scope, moveActor)
				}
				return nil
			}, p.moveOutboxDecorator(&outbox, orders, scope, moveActor))
			return err
		})
		if err != nil {
			return outcome{err: err}
		}
		p.orderPublished(orders)
		shouldRefresh = true
		return outcome{status: http.StatusOK, body: updated}
	}
	applied := func() (outcome, bool) {
		t, err := p.show(id)
		if err != nil || t.State != req.State || req.ExpectedRevision == nil || t.Revision <= *req.ExpectedRevision {
			return outcome{}, false
		}
		if req.State == "todo" && !allowMoveAppliedToTodo(t, true) {
			return outcome{}, false
		}
		return outcome{status: http.StatusOK, body: t}, true
	}
	return p.idempotent(scope, "move:"+id, req, run, applied)
}

func (p *project) grant(r claimRecord) (api.ClaimGrant, error) {
	t, err := p.show(r.TaskID)
	if err != nil {
		return api.ClaimGrant{}, err
	}
	return api.ClaimGrant{
		Claim: *p.claimView(r, t.Text), Token: p.server.token(p.info.ID, r.TaskID, r.ExecutionID, r.Generation), Task: t,
		RenewInterval: api.DurationOf(p.server.renew), TTL: api.DurationOf(p.server.ttl),
	}, nil
}

func (p *project) withToken(out outcome) outcome {
	if out.err != nil || out.status != http.StatusOK {
		return out
	}
	var g api.ClaimGrant
	raw, ok := out.body.(json.RawMessage)
	if !ok {
		data, err := json.Marshal(out.body)
		if err != nil {
			return outcome{err: err}
		}
		raw = data
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		return outcome{err: err}
	}
	g.Token = p.server.token(p.info.ID, g.Task.TaskID, g.Claim.ExecutionID, g.Claim.Generation)
	return outcome{status: out.status, body: g}
}

func validClaimRequest(req api.ClaimRequest) error {
	if !api.ValidIdentity(req.ClientID) || !api.ValidIdentity(req.ExecutionID) || !api.ValidIdentity(req.Owner) {
		return apiError(api.CodeInvalidRequest, "client_id, execution_id and owner must be identities")
	}
	return nil
}

func (p *project) claim(scope receiptScope, id string, req api.ClaimRequest) outcome {
	id, err := board.NormalizeTaskID(id)
	if err != nil {
		return outcome{err: err}
	}
	if err := p.validateClaimHost(scope, id, req); err != nil {
		return outcome{err: err}
	}
	revision, branchMode := req.PolicyRevision, req.BranchMode
	req.PolicyRevision, req.BranchMode = 0, ""
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	check := func() error { return p.checkSnapshotClaim(p.taskClaimCreatesSnapshot(id), revision, branchMode) }
	run := func() outcome {
		var r claimRecord
		var moved board.Entry
		var orders orderChanges
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			snap, err := tx.Snapshot(id)
			if err != nil {
				return err
			}
			entry := snap.Entry
			previous, found, err := p.readClaimableTx(&tx.ReadTx, snap)
			if err != nil {
				return err
			}
			k, err := p.projectClaim(previous, found, claimedState(entry.State))
			if err != nil {
				return err
			}
			fresh := !(found && (previous.ExecutionID == req.ExecutionID || previous.Generation == ^uint64(0)))
			if !k.step(serverclaim.Claim{Fresh: fresh}) {
				if claimedState(entry.State) {
					return apiError(api.CodeHeldByOther, "task "+entry.TaskID+" is already claimed")
				}
				return apiError(api.CodeLeaseInvalid, "a new claim requires a fresh execution identity and generation")
			}
			r = claimRecord{TaskID: entry.TaskID, ClientID: req.ClientID, ExecutionID: req.ExecutionID, Owner: req.Owner, Generation: 1, Status: claimPending}
			if found {
				r.Generation, r.Handoffs, r.BranchSnapshot = previous.Generation+1, previous.Handoffs, previous.BranchSnapshot
			} else {
				if r.BranchSnapshot, err = p.newBranchSnapshot(api.BranchSnapshotTask, branchMode); err != nil {
					return err
				}
			}
			r.TokenHash = tokenHash(p.server.token(p.info.ID, r.TaskID, r.ExecutionID, r.Generation))
			if req.Start != nil {
				r.OriginalText = snap.Text
			}
			orders, err = p.claimOrdersTx(&tx.ReadTx, entry.TaskID, req, r.Generation)
			if err != nil {
				return err
			}
			r.StartOrderID = req.StartOrderID
			now := p.server.now()
			r.Status, r.RenewedAt, r.ExpiresAt = api.ClaimActive, now, now.Add(p.server.ttl)
			if req.ExpectedRevision != 0 && req.ExpectedRevision != snap.Revision {
				return apiError(api.CodeRevisionConflict, "start input names an earlier card version")
			}
			if snap.Entry.State != "todo" {
				return apiError(api.CodeRevisionConflict, "task is no longer todo")
			}
			if err := p.checkAndStageClaimHandoffTx(tx, snap, &r, req, orders, scope, now); err != nil {
				return err
			}
			if req.Start != nil {
				moved, _, err = tx.BeginTaskStartEntry(entry, board.TaskStartInput{Owner: req.Owner, Session: req.Start.Session, Window: req.Start.Window, ExecResolved: req.Start.ExecResolved})
			} else {
				moved, err = tx.MoveEntry(entry, "working", board.MoveOptions{Owner: req.Owner})
			}
			if err != nil {
				return err
			}
			claimActor := scope.eventActor(r.Owner)
			var outbox outboxCollector
			_, err = p.commitTaskWrite(tx, scope, "claim:"+id, req, r.TaskID, &r, true, p.orderDecorator(orders, &outbox, scope.origin, claimActor), func(tx *board.Tx, task *api.Task) error {
				return p.stageClaimOutbox(tx, task, r, req.Start, scope, claimActor, now, &outbox)
			})
			return err
		})
		if err != nil {
			return outcome{err: err}
		}
		if req.Start != nil {
			p.starts[r.TaskID] = startCursor{entry: moved, generation: r.Generation}
		}
		p.orderPublished(orders)
		return p.activate(r)
	}
	applied := func() (outcome, bool) {
		r, found, err := p.readClaim(id)
		if err != nil || !found || r.ExecutionID != req.ExecutionID || r.Status == api.ClaimReleased {
			return outcome{}, false
		}
		t, err := p.show(id)
		if err != nil || !claimedState(t.State) {
			return outcome{}, false
		}
		return p.activate(r), true
	}
	return p.withToken(p.idempotentChecked(scope, "claim:"+id, req, check, run, applied))
}

func (p *project) readClaimableTx(r *board.ReadTx, snap board.Snapshot) (claimRecord, bool, error) {
	if err := board.CheckLegacyGroupCard(snap.Entry.TaskID, snap.Text); err != nil {
		return claimRecord{}, false, apiError(api.CodeBoardRejected, err.Error())
	}
	return p.readClaimTx(r, snap.Entry.TaskID)
}

func (p *project) activate(r claimRecord) outcome {
	if r.Status == claimPending {
		now := p.server.now()
		r.Status, r.RenewedAt, r.ExpiresAt = api.ClaimActive, now, now.Add(p.server.ttl)
		if err := p.writeClaim(r); err != nil {
			return outcome{err: err}
		}
		p.log().Info("claim granted", "task", r.TaskID, "generation", r.Generation, "client", r.ClientID)
		p.emitLegacyActivatedClaim(r, now)
	}
	g, err := p.grant(r)
	if err != nil {
		return outcome{err: err}
	}
	g.Token = ""
	return outcome{status: http.StatusOK, body: g}
}

func (p *project) renew(id string, h holder) (api.Renewal, error) {
	if err := p.lockBoard(); err != nil {
		return api.Renewal{}, err
	}
	defer p.unlockBoard()
	id, err := board.NormalizeTaskID(id)
	if err != nil {
		return api.Renewal{}, err
	}
	var r claimRecord
	err = p.writeTx(context.Background(), func(tx *board.Tx) error {
		var err error
		r, _, err = p.holderDecisionTx(&tx.ReadTx, id, h, true, renewEvent)
		if err != nil {
			return err
		}
		now := p.server.now()
		r.RenewedAt, r.ExpiresAt = now, now.Add(p.server.ttl)
		return p.writeClaimTx(tx, r)
	})
	if err != nil {
		return api.Renewal{}, err
	}
	return p.policyRenewal(api.Renewal{Claim: *r.view(p.server.now())}), nil
}

func (p *project) takeover(scope receiptScope, id string, req api.ClaimRequest, h holder) outcome {
	id, err := board.NormalizeTaskID(id)
	if err != nil {
		return outcome{err: err}
	}
	if err := validClaimRequest(req); err != nil {
		return outcome{err: err}
	}
	if strings.TrimSpace(req.Decision) == "" {
		return outcome{err: apiError(api.CodeInvalidRequest, "a takeover needs a decision reference")}
	}
	if req.StartOrderID != "" {
		return outcome{err: apiError(api.CodeInvalidRequest, "a takeover never runs for a start order")}
	}
	if err := validReportedBranchMode(req.BranchMode); err != nil {
		return outcome{err: err}
	}
	req.PolicyRevision, req.BranchMode = 0, ""
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	run := func() outcome {
		var r claimRecord
		var previous claimRecord
		var entry board.Entry
		var orders orderChanges
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			t, err := p.taskFromTx(&tx.ReadTx, id, nil)
			if err != nil {
				return err
			}
			if !claimedState(t.State) {
				return apiError(api.CodeClaimRequired, "task "+t.TaskID+" is not claimed; claim it instead")
			}
			if req.ExpectedRevision == 0 || req.ExpectedRevision != t.Revision {
				return apiError(api.CodeRevisionConflict, "takeover requires the inspected card revision")
			}
			var found bool
			previous, found, err = p.readClaimTx(&tx.ReadTx, t.TaskID)
			if err != nil {
				return err
			}
			now := p.server.now()
			k, err := p.projectClaim(previous, found, true)
			if err != nil {
				return err
			}
			var refusal error
			restart := false
			ownedRestart := serverclaim.Valid(k.state, k.params)
			if ownedRestart {
				ht, herr := h.forTask(t.TaskID)
				hg, htg := k.headers(previous, found, ht)
				evidence := req.ClientID == previous.ClientID && req.ExpectedRevision == t.Revision && req.PreviousPresence != nil && req.PreviousPresence.Status == "stopped" && p.validObservationTicket(t.TaskID, req.ExpectedRevision, previous.Generation, req.ObservationTicket)
				restart = h.token != "" && h.clientID == previous.ClientID && evidence
				switch {
				case h.token == "":
					refusal = apiError(api.CodeLeaseActive, "the lease of task "+t.TaskID+" is still active")
				case h.clientID != previous.ClientID:
					refusal = apiError(api.CodeHeldByOther, "only the current client may restart its stopped executor")
				case herr != nil:
					refusal = herr
				case hg != k.state.Gen || htg != k.state.Gen:
					refusal = p.holderError(t.TaskID, previous, found, ht)
				case !evidence:
					refusal = apiError(api.CodeEvidenceIncomplete, "an owned restart requires a fresh stopped observation, version and private holder proof")
				}
			}
			if refusal == nil && previous.Generation != req.ExpectedGeneration {
				refusal = apiError(api.CodeLeaseInvalid, "the observed generation is not current")
			}
			fresh := !(previous.Generation == ^uint64(0) || previous.ExecutionID != "" && previous.ExecutionID == req.ExecutionID)
			if refusal == nil && !fresh {
				refusal = apiError(api.CodeLeaseInvalid, "takeover requires a fresh execution identity and generation")
			}
			expected := k.state.Gen
			if req.ExpectedGeneration != previous.Generation {
				expected = k.state.Gen + 1
			}
			ht, _ := h.forTask(t.TaskID)
			hg, htg := k.headers(previous, found, ht)
			if !k.step(serverclaim.Takeover{Expected: expected, Fresh: fresh, Restart: restart, G: hg, Tg: htg}) {
				if refusal == nil {
					refusal = apiError(api.CodeLeaseInvalid, "the observed generation is not current")
				}
				return refusal
			}
			if err := p.checkHandoffRecoveryTx(&tx.ReadTx, t.TaskID, previous, found, req.ClientID, scope.peerProtocol, now); err != nil {
				return err
			}
			r = claimRecord{
				TaskID: t.TaskID, ClientID: req.ClientID, ExecutionID: req.ExecutionID, Owner: req.Owner,
				Generation: previous.Generation + 1, Status: api.ClaimActive, RenewedAt: now, ExpiresAt: now.Add(p.server.ttl),
				BranchSnapshot: previous.BranchSnapshot,
				Handoffs: append(slices.Clone(previous.Handoffs), api.Handoff{
					At: now, FromGeneration: previous.Generation, ToGeneration: previous.Generation + 1,
					FromClient: previous.ClientID, ToClient: req.ClientID, Owner: req.Owner, Decision: req.Decision,
				}),
			}
			r.TokenHash = tokenHash(p.server.token(p.info.ID, r.TaskID, r.ExecutionID, r.Generation))
			snapshot, err := tx.Snapshot(t.TaskID)
			if err != nil {
				return err
			}
			if _, err := tx.BindExecutionCursor(snapshot.Entry); err != nil {
				return err
			}
			if err := board.CheckLegacyGroupCard(snapshot.Entry.TaskID, snapshot.Text); err != nil {
				return apiError(api.CodeBoardRejected, err.Error())
			}
			orders, err = p.supersedeOrdersTx(&tx.ReadTx, previous, "a takeover")
			if err != nil {
				return err
			}
			if _, err := tx.Expect(r.TaskID, snapshot.Entry.State, snapshot.Revision); err != nil {
				return err
			}
			if ownedRestart {
				if _, err := p.requireHolderTx(&tx.ReadTx, r.TaskID, h); err != nil {
					return err
				}
				if !p.validObservationTicket(r.TaskID, req.ExpectedRevision, previous.Generation, req.ObservationTicket) {
					return apiError(api.CodeEvidenceIncomplete, "owned restart observation expired before commit")
				}
			}
			takeoverActor := scope.eventActor(r.Owner)
			var outbox outboxCollector
			if err := p.recordSupersededRequests(r.Generation, scope.origin, takeoverActor, &outbox)(p.stageSupersedeRequests(tx, r.TaskID, r.Generation)); err != nil {
				return err
			}
			in := board.TakeoverInput{Owner: req.Owner, Decision: req.Decision}
			if req.Start != nil {
				in.Session, in.Window, in.ExecResolved = req.Start.Session, req.Start.Window, req.Start.ExecResolved
			}
			if _, _, err := tx.BeginTakeoverEntry(snapshot.Entry, in); err != nil {
				return err
			}
			entry = snapshot.Entry
			_, err = p.commitTaskWrite(tx, scope, "takeover:"+id, req, r.TaskID, &r, true, p.orderDecorator(orders, &outbox, scope.origin, takeoverActor), func(tx *board.Tx, task *api.Task) error {
				return p.stageTakeoverOutbox(tx, task, previous, r, scope, takeoverActor, now, &outbox)
			})
			return err
		})
		if err != nil {
			return outcome{err: err}
		}
		p.orderPublished(orders)
		p.starts[r.TaskID] = startCursor{entry: entry, generation: r.Generation}
		p.log().Info("claim taken over", "task", r.TaskID, "from_generation", previous.Generation, "generation", r.Generation, "client", r.ClientID)
		g, err := p.grant(r)
		if err != nil {
			return outcome{err: err}
		}
		g.Token = ""
		return outcome{status: http.StatusOK, body: g}
	}
	applied := func() (outcome, bool) {
		r, found, err := p.readClaim(id)
		if err != nil || !found || r.ExecutionID != req.ExecutionID || r.Generation != req.ExpectedGeneration+1 {
			return outcome{}, false
		}
		g, err := p.grant(r)
		if err != nil {
			return outcome{}, false
		}
		g.Token = ""
		return outcome{status: http.StatusOK, body: g}, true
	}
	return p.withToken(p.idempotentChecked(scope, "takeover:"+id, req, nil, run, applied))
}

func (p *project) reclaim(scope receiptScope, id string, req api.ClaimRequest) outcome {
	normalized, err := board.NormalizeTaskID(id)
	if err != nil {
		return outcome{err: err}
	}
	id = normalized
	if err := validClaimRequest(req); err != nil {
		return outcome{err: err}
	}
	if strings.TrimSpace(req.Decision) == "" {
		return outcome{err: apiError(api.CodeInvalidRequest, "a reclaim needs a decision reference")}
	}
	if req.Start != nil {
		return outcome{err: apiError(api.CodeInvalidRequest, "a reclaim never carries start input")}
	}
	if req.StartOrderID != "" {
		return outcome{err: apiError(api.CodeInvalidRequest, "a reclaim never runs for a start order")}
	}
	if req.PreviousPresence != nil || req.ObservationTicket != "" {
		return outcome{err: apiError(api.CodeInvalidRequest, "a reclaim never performs an owned restart")}
	}
	if err := validReportedBranchMode(req.BranchMode); err != nil {
		return outcome{err: err}
	}
	req.PolicyRevision, req.BranchMode = 0, ""
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	run := func() outcome {
		var r claimRecord
		var previous claimRecord
		var orders orderChanges
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			t, err := p.taskFromTx(&tx.ReadTx, id, nil)
			if err != nil {
				return err
			}
			if t.State == "working" {
				return apiError(api.CodeInvalidRequest, "task "+t.TaskID+" is in working; reclaim applies only to review cards. Use kander resume "+t.TaskID+" --agent <agent> --decision <reference> instead")
			}
			if !claimedState(t.State) {
				return apiError(api.CodeClaimRequired, "task "+t.TaskID+" is not in review; reclaim applies only to review cards (claim a todo card without --decision)")
			}
			if req.ExpectedRevision == 0 || req.ExpectedRevision != t.Revision {
				return apiError(api.CodeRevisionConflict, "reclaim requires the inspected card revision")
			}
			var found bool
			previous, found, err = p.readClaimTx(&tx.ReadTx, t.TaskID)
			if err != nil {
				return err
			}
			now := p.server.now()
			k, err := p.projectClaim(previous, found, true)
			if err != nil {
				return err
			}
			var refusal error
			if serverclaim.Valid(k.state, k.params) {
				refusal = apiError(api.CodeLeaseActive, "the lease of task "+t.TaskID+" is still active")
			}
			if refusal == nil && previous.Generation != req.ExpectedGeneration {
				refusal = apiError(api.CodeLeaseInvalid, "the observed generation is not current")
			}
			fresh := !(previous.Generation == ^uint64(0) || previous.ExecutionID != "" && previous.ExecutionID == req.ExecutionID)
			if refusal == nil && !fresh {
				refusal = apiError(api.CodeLeaseInvalid, "reclaim requires a fresh execution identity and generation")
			}
			expected := k.state.Gen
			if req.ExpectedGeneration != previous.Generation {
				expected = k.state.Gen + 1
			}
			other := k.state.Gen + 1
			if !k.step(serverclaim.Takeover{Expected: expected, Fresh: fresh, Restart: false, G: other, Tg: other}) {
				if refusal == nil {
					refusal = apiError(api.CodeLeaseInvalid, "the observed generation is not current")
				}
				return refusal
			}
			if err := p.checkHandoffRecoveryTx(&tx.ReadTx, t.TaskID, previous, found, req.ClientID, scope.peerProtocol, now); err != nil {
				return err
			}
			r = claimRecord{
				TaskID: t.TaskID, ClientID: req.ClientID, ExecutionID: req.ExecutionID, Owner: req.Owner,
				Generation: previous.Generation + 1, Status: api.ClaimActive, RenewedAt: now, ExpiresAt: now.Add(p.server.ttl),
				BranchSnapshot: previous.BranchSnapshot,
				Handoffs: append(slices.Clone(previous.Handoffs), api.Handoff{
					At: now, FromGeneration: previous.Generation, ToGeneration: previous.Generation + 1,
					FromClient: previous.ClientID, ToClient: req.ClientID, Owner: req.Owner, Decision: req.Decision,
				}),
			}
			r.TokenHash = tokenHash(p.server.token(p.info.ID, r.TaskID, r.ExecutionID, r.Generation))
			orders, err = p.supersedeOrdersTx(&tx.ReadTx, previous, "a reclaim")
			if err != nil {
				return err
			}
			snapshot, err := tx.Expect(r.TaskID, "review", t.Revision)
			if err != nil {
				return err
			}
			if _, err := tx.MoveEntry(snapshot.Entry, "working", board.MoveOptions{
				Owner:    req.Owner,
				Decision: req.Decision,
			}); err != nil {
				return err
			}
			reclaimActor := scope.eventActor(r.Owner)
			var outbox outboxCollector
			_, err = p.commitTaskWrite(tx, scope, "reclaim:"+id, req, r.TaskID, &r, true, p.orderDecorator(orders, &outbox, scope.origin, reclaimActor), func(tx *board.Tx, task *api.Task) error {
				return p.stageReclaimOutbox(tx, task, previous, r, req.Decision, scope, reclaimActor, now, &outbox)
			})
			return err
		})
		if err != nil {
			return outcome{err: err}
		}
		delete(p.starts, r.TaskID)
		p.orderPublished(orders)
		p.log().Info("claim reclaimed", "task", r.TaskID, "from_generation", previous.Generation, "generation", r.Generation, "client", r.ClientID)
		g, err := p.grant(r)
		if err != nil {
			return outcome{err: err}
		}
		g.Token = ""
		return outcome{status: http.StatusOK, body: g}
	}
	return p.withToken(p.idempotentChecked(scope, "reclaim:"+id, req, nil, run, func() (outcome, bool) { return outcome{}, false }))
}

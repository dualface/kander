package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/server/taskindex"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
)

// project is one registered project: its board below the data directory and
// the control records the server keeps beside it. mu serializes every write,
// so ownership checks, board transactions, receipts, and events of one
// project never interleave.
type project struct {
	mu sync.Mutex
	// maintenance excludes the operations that replace the board directory
	// (an import) from those that work on it for long outside mu (a gc). It
	// does not move with the board directory. Take it before mu.
	maintenance                                     sync.Mutex
	server                                          *Server
	info                                            api.Project
	root                                            string
	board                                           string
	outboxPending                                   bool
	outboxSeq, controlEventSeq, committedBindingRev atomic.Uint64
	registeredCreatedAt                             atomic.Int64
	committedBound, registeredCommitted             atomic.Bool
	starts                                          map[string]startCursor
	releaseRemarks                                  func()
	// residualActivation is the activation time of the residual ledger
	// (control/residual-activation.json), passed to every move into done.
	residualActivation string
	// receiptReadFault injects a post-operation receipt read failure in tests.
	receiptReadFault func(string) error
	// importBroken is guarded by mu. It is set when a board import failed
	// after its publication intent and in-process recovery failed too.
	importBroken bool
	// importLockedAt and importCrashed are guarded by mu and set only by a
	// board import while it holds mu; unlockBoard reads and clears them to
	// pause the lease clock for that span (pauseImportLeases).
	importLockedAt time.Time
	importCrashed  bool
	// Index state is protected by mu, except the fail-closed read gate.
	index           *taskindex.Store
	indexDirty      map[string]struct{}
	indexFull       bool
	indexWake       chan struct{} // Non-nil while a rebuild worker owns retries.
	indexRebuilding atomic.Bool
	// recoverySettle records replay progress not yet followed by claim settlement. Guarded by mu.
	recoverySettle bool
	// recoveryLeasePending is guarded by mu until recovery lease refresh passes.
	recoveryLeasePending bool
	// startupLeaseFloor is the earliest expiry guaranteed by startupLeases.
	startupLeaseFloor time.Time
	// policy is the current project policy (see policy.go). Writes replace it
	// under mu after the file is written; reads load it without a lock.
	policy atomic.Pointer[api.ProjectPolicy]
	// policyBroken is guarded by mu. It is set when a policy write could
	// neither take effect nor void its audit line; policy writes then wait
	// for the startup recovery of a restart.
	policyBroken bool
	// Binding audit failures stop further changes until startup recovery.
	bindingBroken bool
	// bindingRevision is the registry cursor captured before this open attempt.
	bindingRevision uint64
	// bindingFaultHook interrupts a binding write at a named stage in tests.
	bindingFaultHook func(string)
	// policyFaultHook interrupts a policy write at a named stage in tests.
	policyFaultHook func(stage string)
	// policyAppendFault fails an audit append after its line was written, as a
	// failed sync would, in tests.
	policyAppendFault func() error
	// openOrders caches the start orders that are not finished, by ID; it is
	// guarded by mu and rebuilt from the stored orders when nil (start_orders.go).
	openOrders map[string]api.StartOrder
}

func (p *project) log() *slog.Logger { return p.server.log.With("project", p.info.ID) }

// open prepares the board, finishes interrupted board transactions, and
// settles claims an interrupted operation left behind.
func (p *project) open() error {
	if err := ensureDir(p.root, "control"); err != nil {
		return err
	}
	// Offline maintenance leaves policy and binding audit recovery to startup.
	if p.server.maintenance == nil {
		if err := p.openBindingAudit(); err != nil {
			return err
		}
		if err := p.openPolicy(); err != nil {
			return err
		}
	}
	if err := p.recoverImport(); err != nil {
		return err
	}
	if err := board.InitStorage(p.board); err != nil {
		return err
	}
	if request := p.server.maintenance; request != nil && request.Project == p.info.Name {
		count, err := board.MigrateCards(p.board, board.InitOptions{Maintenance: request.Acknowledged})
		if err != nil {
			return err
		}
		p.server.maintenanceChanged = count
	} else if err := board.RecoverTransactions(p.board); err != nil {
		return err
	}
	// The residual ledger starts at the first open with this version: cards
	// started from then on need a completion record before done.
	if p.server.maintenance == nil {
		if err := p.openResidualActivation(); err != nil {
			return err
		}
	}
	p.initOutboxAndDrain()
	p.starts = map[string]startCursor{}
	if err := p.reconcileClaims(); err != nil {
		return err
	}
	if err := p.reconcileIndex(); err != nil {
		return err
	}
	return boundaryRefreshStartupLeases(p)
}

// reconcileClaims derives every claim from the committed card state: a
// pending claim whose move committed becomes active, one whose move did not
// is released, and a claim of a card that left working/review is released.
// It then extends the active leases past the server's downtime
// (startupLeases).
func (p *project) reconcileClaims() error {
	if err := ensureDir(p.root, servicePath("claims")); err != nil {
		return err
	}
	view, err := board.LoadBoard(p.board)
	if err != nil {
		return err
	}
	for id := range view.Entries {
		r, found, err := p.readClaim(id)
		if err != nil || !found {
			if err != nil {
				return err
			}
			continue
		}
		state := view.Entries[id].State
		k, err := p.projectClaim(r, true, claimedState(state))
		if err != nil {
			return err
		}
		before := k.state.Status
		owner := r.Status == claimPending && claimedState(state) && p.ownerMatches(view.Entries[id], r)
		if !k.step(serverclaim.Reconcile{Owner: owner}) {
			return apiError(api.CodeLeaseInvalid, "claim reconciliation refused for task "+id)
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
		if changed {
			p.log().Info("claim reconciled", "task", id, "generation", r.Generation, "status", r.Status)
			if err := p.writeClaim(r); err != nil {
				return err
			}
		}
	}
	return p.startupLeases()
}

func (p *project) ownerMatches(entry board.Entry, r claimRecord) bool {
	text, err := board.ReadDocument(entry)
	return err == nil && board.MetadataFrom(text, board.FieldOwner) == r.Owner
}

func (p *project) show(id string) (api.Task, error) {
	s, err := board.ReadSnapshot(p.board, id)
	if err != nil {
		return api.Task{}, err
	}
	t := api.Task{ObservedAt: p.server.now(), TaskID: s.Entry.TaskID, State: s.Entry.State, Revision: s.Revision, OperationID: s.OperationID, Text: s.Text}
	t.Delivery, err = p.latestDelivery(s.Entry.TaskID)
	if err != nil {
		return api.Task{}, err
	}
	r, found, err := p.readClaim(s.Entry.TaskID)
	if err != nil {
		return api.Task{}, err
	}
	if found && r.Status != claimPending {
		t.Claim = p.claimView(r, s.Text)
	}
	return t, nil
}

func (p *project) document(id, path string) (api.Document, error) {
	s, err := board.ReadSnapshot(p.board, id)
	if err != nil {
		return api.Document{}, err
	}
	if path == "spec.md" {
		return api.Document{Path: path, Text: s.Text, SHA256: digest(s.Text), ExpectedRevision: s.Revision}, nil
	}
	data, ok, err := board.ReadCardFile(s.Entry, path)
	if err != nil {
		return api.Document{}, err
	}
	if !ok {
		return api.Document{}, apiError(api.CodeNotFound, "document "+path+" does not exist")
	}
	return api.Document{Path: path, Text: string(data), SHA256: digest(string(data)), ExpectedRevision: s.Revision}, nil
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
		extension := board.TransactionExtension{Groups: []string{serviceGroup}, Published: p.indexPublication, Checkpoint: p.server.publicationFault, After: func(tx *board.Transaction) error {
			snapshot, ok := tx.OperationResult().(board.Snapshot)
			if !ok {
				return apiError(api.CodeInternal, "creation did not stage its initial snapshot")
			}
			now := p.server.now()
			created = api.Task{ObservedAt: now, TaskID: snapshot.Entry.TaskID, State: snapshot.Entry.State, Revision: snapshot.Revision, OperationID: snapshot.OperationID, Text: snapshot.Text}
			if err := p.stageNewTaskEvent(tx, snapshot, scope, submitter, now); err != nil {
				return err
			}
			return p.stageOperationReceiptStatus(tx, scope, "new", req, http.StatusCreated, created)
		}}
		_, err := board.NewTaskWithTransaction(p.board, board.NewTaskInput{
			Kind: req.Type, Slug: req.Slug, Title: req.Title, Language: req.Language, Large: req.Large, Submitter: submitter, Description: req.Description, Assessment: assessment,
		}, extension)
		if err != nil {
			return outcome{err: err}
		}
		if p.server.createFault != nil {
			p.server.createFault(created)
		}
		return outcome{status: http.StatusCreated, body: created}
	}
	// Recovery restores a committed creation receipt before the service is
	// ready. A pending current-schema intent has not committed a creation;
	// mutable titles, dates and card states are never operation identities.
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
		s, err := board.ReadSnapshot(p.board, id)
		if err != nil {
			return outcome{err: err}
		}
		var generation uint64
		var holderOwner string
		if claimedState(s.Entry.State) {
			r, err := p.requireHolder(s.Entry.TaskID, h)
			if err != nil {
				return outcome{err: err}
			}
			generation, holderOwner = r.Generation, r.Owner
		}
		prevGroup := board.TaskGroupFrom(s.Text)
		err = board.UpdateDocument(p.board, s.Entry.TaskID, board.UpdateOptions{
			Document: doc.Path, Text: doc.Text, ExpectedRevision: doc.ExpectedRevision, ContractDecision: doc.ContractDecision, Authorization: doc.Authorization,
			Transaction: p.taskTransaction(scope, "put:"+id+":"+doc.Path, doc, id, p.mutationGuard(id, h, false), nil, false, func(tx *board.Transaction, task *api.Task) error {
				return p.stagePutDocEvent(tx, task, prevGroup, generation, doc, scope, holderOwner, h.clientID)
			}),
		})
		if err != nil {
			return outcome{err: err}
		}
		t, err := p.show(s.Entry.TaskID)
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: t}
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
	defer p.unlockBoard()
	run := func() outcome {
		view, err := board.LoadBoard(p.board)
		if err != nil {
			return outcome{err: err}
		}
		entry, err := board.Locate(view, id)
		if err != nil {
			return outcome{err: err}
		}
		from := entry.State
		if req.State == "working" && from != "review" && !(from == "working" && req.Authorization.DispatchID != "") {
			return outcome{err: apiError(api.CodeClaimRequired, "a move into working is a claim")}
		}
		var claim claimRecord
		claimed := false
		if claimedState(from) {
			terminate := req.State == "archived" || req.State == "trash"
			// A user-authorized termination may end a task whose lease was
			// lost; a live lease of another execution still refuses it.
			event := writeEvent(false)
			if !claimedState(req.State) {
				event = leaveEvent(terminate)
			}
			r, found, err := p.holderDecision(entry.TaskID, h, true, event)
			if err != nil {
				return outcome{err: err}
			}
			claim, claimed = r, found
		}
		var nextClaim *claimRecord
		var orders orderChanges
		if claimed && !claimedState(req.State) {
			// The order of a start that never confirmed ends with its claim.
			if orders, err = p.supersedeOrders(claim, "a move to "+req.State); err != nil {
				return outcome{err: err}
			}
			claim.Status = api.ClaimReleased
			nextClaim = &claim
		}
		validate := p.mutationGuard(id, h, req.State == "archived" || req.State == "trash")
		// An exact completed dispatch replay is a read-only receipt. The board
		// producer still validates the entire authorization and completion payload;
		// it cannot turn this exception into a new mutation of a released task.
		if from == "done" && req.State == "done" && req.Authorization.DispatchID != "" {
			validate = func(tx *board.Transaction) error {
				snapshot, err := tx.Snapshot(id)
				if err != nil {
					return err
				}
				if snapshot.Entry.State != "done" {
					return apiError(api.CodeRevisionConflict, "completed dispatch moved")
				}
				return nil
			}
		}
		if from == "review" && req.State == "working" && req.Authorization.DispatchID == "" {
			ownership := validate
			validate = func(tx *board.Transaction) error {
				if err := ownership(tx); err != nil {
					return err
				}
				return p.refuseBareMoveOfProposal(tx, entry.TaskID, claim)
			}
		}
		if p.info.Remote != "" && from == "working" && req.State == "review" {
			ownership := validate
			validate = func(tx *board.Transaction) error {
				if err := ownership(tx); err != nil {
					return err
				}
				return p.deliveryGuard(entry.TaskID, req.DeliveryCommit, h)(tx)
			}
		}
		if p.info.Remote != "" && req.State == "done" && from != "done" {
			ownership := validate
			validate = func(tx *board.Transaction) error {
				if err := ownership(tx); err != nil {
					return err
				}
				_, err := p.completionIntegration(tx, entry.TaskID, h.generation)
				return err
			}
		}
		businessCommit := req.DeliveryCommit
		if req.Authorization.DispatchID == "" {
			businessCommit = ""
		}
		replayed := false
		moveActor := scope.eventActor(claim.Owner)
		var outbox outboxCollector
		_, err = board.MoveWithOptions(entry, p.board, req.State, board.MoveOptions{
			Transaction: p.taskTransaction(scope, "move:"+id, req, id, validate, nextClaim, false, func(tx *board.Transaction, task *api.Task) error {
				task.MoveReceipt = &api.MoveReceipt{Replayed: replayed}
				var stagedDispatch *board.Dispatch
				if req.Authorization.DispatchID != "" {
					d, err := tx.StagedDispatch(id, req.Authorization.DispatchID)
					if err != nil {
						return err
					}
					task.MoveReceipt.Dispatch = &d
					stagedDispatch = &d
					if req.State == "done" {
						if err := p.stageCompletedProposal(tx, id, d); err != nil {
							return err
						}
					}
				}
				if !replayed {
					return p.collectMoveEvents(&outbox, task, from, req, claimed, claim, stagedDispatch, scope, moveActor)
				}
				return nil
			}, p.moveOutboxDecorator(&outbox, orders, scope, moveActor)),
			Replayed: &replayed, ServiceCompletion: true, ResidualActivation: p.residualActivation,
			Result: req.Result, Reason: req.Reason, Decision: req.Decision, DuplicateOf: req.DuplicateOf, ExpectedRevision: req.ExpectedRevision, Authorization: req.Authorization, DeliveryCommit: businessCommit, Disposition: req.Disposition,
		})
		if err != nil {
			return outcome{err: err}
		}
		p.orderPublished(orders)
		t, err := p.show(entry.TaskID)
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: t}
	}
	applied := func() (outcome, bool) {
		t, err := p.show(id)
		if err != nil || t.State != req.State || req.ExpectedRevision == nil || t.Revision <= *req.ExpectedRevision {
			return outcome{}, false
		}
		// Only confirmation can admit a request card. Its result cannot
		// prove that a different move committed.
		if req.State == "todo" && !allowMoveAppliedToTodo(t, true) {
			return outcome{}, false
		}
		return outcome{status: http.StatusOK, body: t}, true
	}
	return p.idempotent(scope, "move:"+id, req, run, applied)
}

// grant renders a claim answer; the token is derived, never stored.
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

// withToken restores the token a stored receipt omits.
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

// claim atomically moves a todo task into working and grants a new lease.
func (p *project) claim(scope receiptScope, id string, req api.ClaimRequest) outcome {
	id, err := board.NormalizeTaskID(id)
	if err != nil {
		return outcome{err: err}
	}
	if err := validClaimRequest(req); err != nil {
		return outcome{err: err}
	}
	// The policy context is checked, never part of the claim identity: a
	// resend of the same key after a policy refresh is the same claim.
	revision, branchMode := req.PolicyRevision, req.BranchMode
	req.PolicyRevision, req.BranchMode = 0, ""
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	check := func() error { return p.checkClaimAdmission(id, revision, branchMode) }
	run := func() outcome {
		view, err := board.LoadBoard(p.board)
		if err != nil {
			return outcome{err: err}
		}
		entry, err := board.Locate(view, id)
		if err != nil {
			return outcome{err: err}
		}
		previous, found, err := p.readClaim(entry.TaskID)
		if err != nil {
			return outcome{err: err}
		}
		k, err := p.projectClaim(previous, found, claimedState(entry.State))
		if err != nil {
			return outcome{err: err}
		}
		fresh := !(found && (previous.ExecutionID == req.ExecutionID || previous.Generation == ^uint64(0)))
		if !k.step(serverclaim.Claim{Fresh: fresh}) {
			if claimedState(entry.State) {
				return outcome{err: apiError(api.CodeHeldByOther, "task "+entry.TaskID+" is already claimed")}
			}
			return outcome{err: apiError(api.CodeLeaseInvalid, "a new claim requires a fresh execution identity and generation")}
		}

		r := claimRecord{TaskID: entry.TaskID, ClientID: req.ClientID, ExecutionID: req.ExecutionID, Owner: req.Owner, Generation: 1, Status: claimPending}
		if found {
			r.Generation, r.Handoffs, r.BranchSnapshot = previous.Generation+1, previous.Handoffs, previous.BranchSnapshot
		} else {
			// The first claim of a card outside a task group fixes its branch
			// model; a member delivers under the snapshot of its group.
			text, err := view.Document(entry.TaskID)
			if err != nil {
				return outcome{err: err}
			}
			if board.TaskGroupFrom(text) == "" {
				if r.BranchSnapshot, err = p.newBranchSnapshot(api.BranchSnapshotTask, branchMode); err != nil {
					return outcome{err: err}
				}
			}
		}
		r.TokenHash = tokenHash(p.server.token(p.info.ID, r.TaskID, r.ExecutionID, r.Generation))
		if req.Start != nil {
			if r.OriginalText, err = view.Document(entry.TaskID); err != nil {
				return outcome{err: err}
			}
		}
		// The start order the claim names binds this generation, and every
		// other open order of the card ends: the card is taken.
		orders, err := p.claimOrders(entry.TaskID, req, r.Generation)
		if err != nil {
			return outcome{err: err}
		}
		r.StartOrderID = req.StartOrderID
		now := p.server.now()
		r.Status, r.RenewedAt, r.ExpiresAt = api.ClaimActive, now, now.Add(p.server.ttl)
		claimActor := scope.eventActor(r.Owner)
		var outbox outboxCollector
		extension := p.taskTransaction(scope, "claim:"+id, req, r.TaskID, func(tx *board.Transaction) error {
			snapshot, err := tx.Snapshot(r.TaskID)
			if err == nil && req.ExpectedRevision != 0 && req.ExpectedRevision != snapshot.Revision {
				return apiError(api.CodeRevisionConflict, "start input names an earlier card version")
			}
			if err == nil && snapshot.Entry.State != "todo" {
				return apiError(api.CodeRevisionConflict, "task is no longer todo")
			}
			return err
		}, &r, true, p.orderDecorator(orders, &outbox, scope.origin, claimActor), func(tx *board.Transaction, task *api.Task) error {
			return p.stageClaimOutbox(tx, task, r, req.Start, scope, claimActor, now, &outbox)
		})

		var moved board.Entry
		if req.Start != nil {
			moved, err = board.BeginTaskStartWithTransaction(entry, p.board, board.TaskStartInput{Owner: req.Owner, Session: req.Start.Session, Window: req.Start.Window, ExecResolved: req.Start.ExecResolved}, extension)
		} else {
			moved, err = board.MoveWithOptions(entry, p.board, "working", board.MoveOptions{Owner: req.Owner, Transaction: extension})
		}
		if err == nil && req.Start != nil {
			p.starts[entry.TaskID] = startCursor{entry: moved, generation: r.Generation}
		}
		if err != nil {
			return outcome{err: err}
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

// renew extends the live lease of h. It writes no card and no receipt; a
// repeated renewal is naturally idempotent.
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
	err = p.boardTransaction(board.LockScope{Groups: []string{serviceGroup}}, func(tx *board.Transaction) error {
		var err error
		r, _, err = p.holderDecision(id, h, true, renewEvent)
		if err != nil {
			return err
		}
		now := p.server.now()
		r.RenewedAt, r.ExpiresAt = now, now.Add(p.server.ttl)
		return stageJSON(tx, "claims/"+id+".json", r)
	})
	if err != nil {
		return api.Renewal{}, err
	}
	return p.policyRenewal(api.Renewal{Claim: *r.view(p.server.now())}), nil
}

// takeover hands a lost claim to a new execution with the next generation.
// Only an expired lease, or a claimed card without any claim record (a
// migrated board), can be taken over. A live lease is never preempted: its
// own holder may restart a freshly confirmed stopped executor on the same host.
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
	// A takeover keeps the branch snapshot the card has and creates none, so
	// it depends on no policy: the policy context is only validated.
	if err := validReportedBranchMode(req.BranchMode); err != nil {
		return outcome{err: err}
	}
	req.PolicyRevision, req.BranchMode = 0, ""
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	run := func() outcome {
		t, err := p.show(id)
		if err != nil {
			return outcome{err: err}
		}
		if !claimedState(t.State) {
			return outcome{err: apiError(api.CodeClaimRequired, "task "+t.TaskID+" is not claimed; claim it instead")}
		}
		if req.ExpectedRevision == 0 || req.ExpectedRevision != t.Revision {
			return outcome{err: apiError(api.CodeRevisionConflict, "takeover requires the inspected card revision")}
		}
		previous, found, err := p.readClaim(t.TaskID)
		if err != nil {
			return outcome{err: err}
		}
		now := p.server.now()
		k, err := p.projectClaim(previous, found, true)
		if err != nil {
			return outcome{err: err}
		}
		// A valid lease is preempted by nobody; only its holder restarts its
		// own stopped executor. The refusal is the first check that fails, in
		// the order the server has always checked.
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
		// The observed generation maps like a header: the record's, or another.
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
			return outcome{err: refusal}
		}

		r := claimRecord{
			TaskID: t.TaskID, ClientID: req.ClientID, ExecutionID: req.ExecutionID, Owner: req.Owner,
			Generation: previous.Generation + 1, Status: api.ClaimActive, RenewedAt: now, ExpiresAt: now.Add(p.server.ttl),
			BranchSnapshot: previous.BranchSnapshot,
			Handoffs: append(previous.Handoffs, api.Handoff{
				At: now, FromGeneration: previous.Generation, ToGeneration: previous.Generation + 1,
				FromClient: previous.ClientID, ToClient: req.ClientID, Owner: req.Owner, Decision: req.Decision,
			}),
		}
		r.TokenHash = tokenHash(p.server.token(p.info.ID, r.TaskID, r.ExecutionID, r.Generation))
		// The card's execution ledger hands off in the same project lock: the
		// new owner, session, and window replace the old execution's, and the
		// new executor reports and confirms its start through .../execution.
		snapshot, err := board.ReadSnapshot(p.board, t.TaskID)
		if err != nil {
			return outcome{err: err}
		}
		if _, err := board.BindExecutionCursor(p.board, snapshot.Entry); err != nil {
			return outcome{err: err}
		}
		if board.MetadataFrom(snapshot.Text, "DISPATCH_ID") != "" && req.Dispatch == nil {
			return outcome{err: apiError(api.CodeEvidenceIncomplete, "takeover of a bound task needs the exact inspected dispatch context")}
		}
		orders, err := p.supersedeOrders(previous, "a takeover")
		if err != nil {
			return outcome{err: err}
		}
		in := board.TakeoverInput{Owner: req.Owner, Decision: req.Decision, Dispatch: req.Dispatch}
		if req.Start != nil {
			in.Session, in.Window, in.ExecResolved = req.Start.Session, req.Start.Window, req.Start.ExecResolved
		}
		takeoverActor := scope.eventActor(r.Owner)
		var outbox outboxCollector
		if _, err := board.BeginTakeoverWithTransaction(p.board, snapshot.Entry, in, p.taskTransaction(scope, "takeover:"+id, req, r.TaskID, func(tx *board.Transaction) error {
			_, err := tx.Expect(r.TaskID, snapshot.Entry.State, snapshot.Revision)
			if err != nil {
				return err
			}
			if ownedRestart {
				if _, err := p.requireHolder(r.TaskID, h); err != nil {
					return err
				}
				if !p.validObservationTicket(r.TaskID, req.ExpectedRevision, previous.Generation, req.ObservationTicket) {
					return apiError(api.CodeEvidenceIncomplete, "owned restart observation expired before commit")
				}
			}
			return nil
		}, &r, true, p.orderDecorator(orders, &outbox, scope.origin, takeoverActor), func(tx *board.Transaction, task *api.Task) error {
			return p.stageTakeoverOutbox(tx, task, previous, r, scope, takeoverActor, now, &outbox)
		}), board.TransactionExtension{Before: func(tx *board.Transaction) error {
			return p.recordSupersededRequests(r.Generation, scope.origin, takeoverActor, &outbox)(p.stageSupersedeRequests(tx, r.TaskID, r.Generation))
		}}); err != nil {
			return outcome{err: err}
		}
		p.orderPublished(orders)
		p.starts[r.TaskID] = startCursor{entry: snapshot.Entry, generation: r.Generation}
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
	return p.withToken(p.idempotentChecked(scope, "takeover:"+id, req, p.requireRecoveryLeasesReady, run, applied))
}

// reclaim atomically moves an unbound review card back into working for a new
// execution after its previous lease ended, advancing the review cycle,
// recording the protected LIFECYCLE_DECISION handoff, and clearing stale
// SESSION and WINDOW header fields.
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
	if req.Dispatch != nil {
		return outcome{err: apiError(api.CodeInvalidRequest, "a reclaim never takes dispatch takeover input; end or settle the dispatch binding first")}
	}
	if req.PreviousPresence != nil || req.ObservationTicket != "" {
		return outcome{err: apiError(api.CodeInvalidRequest, "a reclaim never performs an owned restart")}
	}
	// A reclaim keeps the branch snapshot the card already has and creates none,
	// so it depends on no policy: the policy context is only validated.
	if err := validReportedBranchMode(req.BranchMode); err != nil {
		return outcome{err: err}
	}
	req.PolicyRevision, req.BranchMode = 0, ""
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	run := func() outcome {
		t, err := p.show(id)
		if err != nil {
			return outcome{err: err}
		}
		// Check the source column before the lease so a working card does not
		// report lease_active and mislead the caller into releasing before
		// learning that working cards use resume --agent instead.
		if t.State == "working" {
			return outcome{err: apiError(api.CodeInvalidRequest, "task "+t.TaskID+" is in working; reclaim applies only to review cards. Use kander resume "+t.TaskID+" --agent <agent> --decision <reference> instead")}
		}
		if !claimedState(t.State) {
			return outcome{err: apiError(api.CodeClaimRequired, "task "+t.TaskID+" is not in review; reclaim applies only to review cards (claim a todo card without --decision)")}
		}
		if req.ExpectedRevision == 0 || req.ExpectedRevision != t.Revision {
			return outcome{err: apiError(api.CodeRevisionConflict, "reclaim requires the inspected card revision")}
		}
		previous, found, err := p.readClaim(t.TaskID)
		if err != nil {
			return outcome{err: err}
		}
		now := p.server.now()
		k, err := p.projectClaim(previous, found, true)
		if err != nil {
			return outcome{err: err}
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
			return outcome{err: refusal}
		}

		r := claimRecord{
			TaskID: t.TaskID, ClientID: req.ClientID, ExecutionID: req.ExecutionID, Owner: req.Owner,
			Generation: previous.Generation + 1, Status: api.ClaimActive, RenewedAt: now, ExpiresAt: now.Add(p.server.ttl),
			BranchSnapshot: previous.BranchSnapshot,
			Handoffs: append(slices.Clone(previous.Handoffs), api.Handoff{
				At: now, FromGeneration: previous.Generation, ToGeneration: previous.Generation + 1,
				FromClient: previous.ClientID, ToClient: req.ClientID, Owner: req.Owner, Decision: req.Decision,
			}),
		}
		r.TokenHash = tokenHash(p.server.token(p.info.ID, r.TaskID, r.ExecutionID, r.Generation))
		orders, err := p.supersedeOrders(previous, "a reclaim")
		if err != nil {
			return outcome{err: err}
		}
		snapshot, err := board.ReadSnapshot(p.board, t.TaskID)
		if err != nil {
			return outcome{err: err}
		}
		reclaimActor := scope.eventActor(r.Owner)
		var outbox outboxCollector
		if _, err := board.MoveWithOptions(snapshot.Entry, p.board, "working", board.MoveOptions{
			Owner:    req.Owner,
			Decision: req.Decision,
			Transaction: p.taskTransaction(scope, "reclaim:"+id, req, r.TaskID, func(tx *board.Transaction) error {
				_, err := tx.Expect(r.TaskID, "review", snapshot.Revision)
				return err
			}, &r, true, p.orderDecorator(orders, &outbox, scope.origin, reclaimActor), func(tx *board.Transaction, task *api.Task) error {
				return p.stageReclaimOutbox(tx, task, previous, r, req.Decision, scope, reclaimActor, now, &outbox)
			}),
		}); err != nil {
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
	// The completed receipt is staged in the same board transaction as the
	// reclaim move and claim record, so a pending receipt has no mutation to
	// infer from a later claim record (such as an intervening /takeover).
	return p.withToken(p.idempotentChecked(scope, "reclaim:"+id, req, p.requireRecoveryLeasesReady, run, func() (outcome, bool) { return outcome{}, false }))
}

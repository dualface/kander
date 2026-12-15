package board

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
	"github.com/dualface/kander/v2/internal/statemachine/coordinatorevidence"
	"github.com/dualface/kander/v2/internal/statemachine/executionledger"
	"github.com/dualface/kander/v2/internal/statemachine/wrapupwitness"
	"github.com/dualface/kander/v2/internal/workflow"
)

func (r *ReadTx) LookupCoordinatorCheckpoint(groupID string) (CoordinatorCheckpoint, bool, error) {
	if !ValidTaskGroup(groupID) {
		return CoordinatorCheckpoint{}, false, coordinatorError("group_id")
	}
	var c CoordinatorCheckpoint
	found, err := r.readGroupJSON(groupID, "checkpoint.json", &c)
	if err != nil || !found {
		return CoordinatorCheckpoint{}, found, err
	}
	if c.GroupID != groupID {
		return CoordinatorCheckpoint{}, true, coordinatorError("checkpoint group mismatch")
	}
	return c, true, nil
}

func (r *ReadTx) ListCoordinatorCheckpoints() ([]CoordinatorCheckpoint, error) {
	groups, err := r.ListGroupIDs()
	if err != nil {
		return nil, err
	}
	var out []CoordinatorCheckpoint
	for _, g := range groups {
		if !ValidTaskGroup(g) {
			continue
		}
		c, found, err := r.LookupCoordinatorCheckpoint(g)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, c)
		}
	}
	return out, nil
}

func (tx *Tx) putCheckpointTx(c CoordinatorCheckpoint) error {
	c.Schema = checkpointSchema
	c.ContentHash = ""
	c.ContentHash = coordinatorHash(c)
	if err := tx.putGroupJSON(c.GroupID, "checkpoint.json", c); err != nil {
		return err
	}
	return tx.putGroupJSON(c.GroupID, "checkpoints/"+padSeq(c.Revision)+".json", c)
}

func (tx *Tx) ClaimCoordinator(req CoordinatorClaim) (CoordinatorCheckpoint, error) {
	if !ValidTaskGroup(req.GroupID) || strings.TrimSpace(req.Owner) == "" || strings.TrimSpace(req.Token) == "" || strings.TrimSpace(req.Basis) == "" {
		return CoordinatorCheckpoint{}, coordinatorError("claim identity")
	}
	members, err := tx.GroupMembers(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if len(members) == 0 {
		return CoordinatorCheckpoint{}, coordinatorError("empty group")
	}
	reqMembers := slices.Clone(req.Members)
	slices.Sort(reqMembers)
	reqMembers = slices.Compact(reqMembers)
	membershipOK := len(reqMembers) == 0 || slices.Equal(reqMembers, members)

	existing, found, err := tx.LookupCoordinatorCheckpoint(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	claimHash := coordinatorHash(req)
	gk := newGroupKernel(existing, found, len(members))
	same := found && existing.ClaimHash == claimHash
	tokenSame := found && existing.Authority.Token == req.Token
	nextState, ok := gk.step(gk.claim(req, same, tokenSame, len(members) > 0, membershipOK))
	if !ok {
		return CoordinatorCheckpoint{}, coordinatorError("claim conflict")
	}
	if same && found && gk.revOut(nextState.Rev) == existing.Revision && gk.epochOut(nextState.Epoch) == existing.Authority.Epoch {
		return existing, nil
	}

	next := existing
	if !found {
		next = CoordinatorCheckpoint{
			Schema:  checkpointSchema,
			GroupID: req.GroupID,
			Members: map[string]CoordinatorMember{},
		}
	}
	if next.Members == nil {
		next.Members = map[string]CoordinatorMember{}
	}
	for _, id := range members {
		s, err := tx.Snapshot(id)
		if err != nil {
			return CoordinatorCheckpoint{}, err
		}
		m := next.Members[id]
		m.Revision = s.Revision
		m.Cycle = planCycle(s)
		m.State = s.Entry.State
		next.Members[id] = m
	}
	next.Revision = gk.revOut(nextState.Rev)
	next.Authority = CoordinatorAuthority{
		Owner: req.Owner,
		Token: req.Token,
		Epoch: gk.epochOut(nextState.Epoch),
	}
	next.ClaimHash = claimHash
	next.Basis = req.Basis
	next.MemberVersion = coordinatorHash(members)
	if err := tx.putCheckpointTx(next); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	return next, nil
}

func (tx *Tx) ReconcileCoordinator(ctx context.Context, req CoordinatorReconcile, verify func(context.Context, CoordinatorGitFacts) error) (CoordinatorCheckpoint, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !ValidTaskGroup(req.GroupID) {
		return CoordinatorCheckpoint{}, coordinatorError("group_id")
	}
	c, found, err := tx.LookupCoordinatorCheckpoint(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	members, err := tx.GroupMembers(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	gk := newGroupKernel(c, found, len(c.Members))
	if !found || gk.refuseAuthority(c, req) {
		return CoordinatorCheckpoint{}, authorityRefusal(c, found, req)
	}
	if gk.refuseRevision(c, req) {
		return CoordinatorCheckpoint{}, checkpointRevisionRefusal(c, req)
	}
	reqHash := coordinatorHash(req)
	if c.LastRequestHash == reqHash && req.ExpectedRevision+1 == c.Revision {
		return c, nil
	}
	if !slices.Equal(members, checkpointIDs(c)) {
		return CoordinatorCheckpoint{}, coordinatorError("unknown or missing member")
	}
	nextMembers := make(map[string]CoordinatorMember, len(members))
	blocked := 0
	var witnessRecords []WrapUpGitEvidence
	for _, id := range members {
		if err := ctx.Err(); err != nil {
			return CoordinatorCheckpoint{}, err
		}
		obs, hasObs := req.Members[id]
		if !hasObs {
			return CoordinatorCheckpoint{}, coordinatorError("missing observation for member: " + id)
		}
		m, evidence, e := tx.reconcileCoordinatorMemberTx(ctx, req.GroupID, id, c.Members[id], obs, verify)
		if e != nil {
			if coordinatorRequestFailure(e) {
				gk.refuseRequest(c, req)
				return CoordinatorCheckpoint{}, e
			}
			m = c.Members[id]
			if newMirrorKernel(m).block().Blocked {
				m.Blocked = &CoordinatorBlock{Reason: keepBlockReason(c.Members[id].Blocked, blockReasonFor(e, req.Authority.Token), id)}
			}
		} else if evidence != nil {
			witnessRecords = append(witnessRecords, *evidence)
		}
		if m.Blocked != nil {
			blocked++
		}
		nextMembers[id] = m
	}
	changed := !reflect.DeepEqual(c.Members, nextMembers)
	nextState, ok := gk.step(gk.reconcile(c, req, reconcileFacts{
		membersOk:    len(members) > 0,
		membership:   true,
		recoveries:   true,
		changed:      changed,
		blockedAfter: blocked,
	}))
	if !ok {
		return CoordinatorCheckpoint{}, coordinatorError("checkpoint revision overflow")
	}
	if !changed && len(witnessRecords) == 0 {
		return c, nil
	}
	for _, ev := range witnessRecords {
		if err := tx.putGroupJSON(req.GroupID, wrapUpEvidenceName(ev.DispatchID), ev); err != nil {
			return CoordinatorCheckpoint{}, err
		}
	}
	next := c
	next.Members = nextMembers
	next.Revision = gk.revOut(nextState.Rev)
	next.LastRequestHash = reqHash
	next.MemberVersion = coordinatorHash(members)
	if err := tx.putCheckpointTx(next); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	return next, nil
}

func (tx *Tx) reconcileCoordinatorMemberTx(ctx context.Context, groupID, id string, old CoordinatorMember, o CoordinatorObservation, verify func(context.Context, CoordinatorGitFacts) error) (CoordinatorMember, *WrapUpGitEvidence, error) {
	s, err := tx.Expect(id, "", o.Revision)
	if err != nil {
		return CoordinatorMember{}, nil, err
	}
	k := newMirrorKernel(old)
	if k.refuseRevision(s.Revision) {
		return CoordinatorMember{}, nil, coordinatorError(memberRevisionPrefix(id) + t("board.refusal_member_revision", s.Revision, old.Revision))
	}
	if _, ok := k.acceptConfirmed(s, old); ok {
		m := old
		m.Revision = s.Revision
		m.State = s.Entry.State
		m.Blocked = nil
		return m, nil, nil
	}
	if workflow.CoordinatorAllows(coordinatorevidence.TerminalExit{Archive: s.Entry.State == "archived", Trash: s.Entry.State == "trash"}) {
		hasRounds := false
		m, err := tx.walkTerminalMemberTx(s, old, o, &hasRounds)
		if err != nil {
			return CoordinatorMember{}, nil, err
		}
		if _, ok := k.acceptTerminal(s, old, m, hasRounds); !ok {
			return CoordinatorMember{}, nil, coordinatorError("member mirror refused: " + id)
		}
		return m, nil, nil
	}
	m, evidence, err := tx.walkCoordinatorMemberTx(ctx, groupID, s, old, o, verify)
	if err != nil {
		return CoordinatorMember{}, nil, err
	}
	if _, ok := k.accept(s, old, m); !ok {
		return CoordinatorMember{}, nil, coordinatorError("member mirror refused: " + id)
	}
	return m, evidence, nil
}

func (tx *Tx) walkTerminalMemberTx(s Snapshot, old CoordinatorMember, o CoordinatorObservation, hasRounds *bool) (CoordinatorMember, error) {
	id := s.Entry.TaskID
	if MetadataFrom(s.Text, FieldResult) == "" {
		return CoordinatorMember{}, coordinatorError("terminal member has no result: " + id)
	}
	if authFrom(s.Text) != (ExecutionAuthorization{DispatchID: o.DispatchID, Epoch: o.Epoch}) {
		return CoordinatorMember{}, roundRefusal("wrong dispatch round: ", s, o, false)
	}
	if o.DeliveryCommit != "" && o.DeliveryCommit != old.DeliveryCommit {
		return CoordinatorMember{}, coordinatorError("delivery has no completed receipt: " + id)
	}
	m := old
	m.State = s.Entry.State
	m.Revision = s.Revision
	m.AwaitingStart = false
	m.Blocked = nil
	if s.Entry.State == "archived" {
		if _, found, err := tx.ReadGroupDocument(pruneControlGroup, "receipts/"+id+".json"); err != nil {
			return CoordinatorMember{}, err
		} else if found {
			return m, nil
		}
	}
	l, err := tx.readExecutionLedgerTx(s)
	if err != nil {
		return CoordinatorMember{}, err
	}
	m.Cycle = planCycle(s)
	m.StartAttempt = l.startAttempt()
	m.TransitionSeq = l.end()
	m.UnrecordedReclaims = mirrorUnrecorded(l)
	if m.Cycle != old.Cycle {
		m.DeliveryCommit = ""
	}
	rounds, err := tx.dispatchRoundsTx(id)
	if err != nil || len(rounds) == 0 {
		return m, err
	}
	*hasRounds = true
	last := rounds[len(rounds)-1]
	m.Dispatch = mirrorDispatch(id, last)
	m.DispatchSeq = uint64(len(rounds))
	if workflow.CoordinatorAllows(coordinatorevidence.LastReceipt{
		Completed: last.Completed != nil,
		Legacy:    last.Cycle == "",
		SameCycle: last.Cycle == m.Cycle,
	}) {
		m.DeliveryCommit = last.Completed.DeliveryCommit
	}
	return m, nil
}

func (tx *Tx) walkCoordinatorMemberTx(ctx context.Context, groupID string, s Snapshot, old CoordinatorMember, o CoordinatorObservation, verify func(context.Context, CoordinatorGitFacts) error) (CoordinatorMember, *WrapUpGitEvidence, error) {
	id := s.Entry.TaskID
	l, err := tx.readExecutionLedgerTx(s)
	if err != nil {
		return CoordinatorMember{}, nil, err
	}
	cycle := planCycle(s)
	awaiting := s.Entry.State == "backlog" || s.Entry.State == "todo"
	m := CoordinatorMember{
		Revision:           s.Revision,
		State:              s.Entry.State,
		Cycle:              cycle,
		AwaitingStart:      awaiting,
		StartAttempt:       l.startAttempt(),
		DeliveryCommit:     old.DeliveryCommit,
		TransitionSeq:      l.end(),
		DispatchSeq:        old.DispatchSeq,
		ReleasedDispatches: append([]ArtifactReference(nil), old.ReleasedDispatches...),
		Handoffs:           append([]lifecycleHandoff(nil), old.Handoffs...),
	}
	if workflow.CoordinatorAllows(coordinatorevidence.ForgetDelivery{
		Changed:     cycle != old.Cycle,
		Awaiting:    awaiting,
		OldAwaiting: old.AwaitingStart,
		OldEmpty:    old.Cycle == emptyCycle(id),
	}) {
		m.DeliveryCommit = ""
	}
	unconfirmed := l.current != nil && !l.current.ExecutionTerminal() && l.current.Status != ExecutionRunning
	if !workflow.CoordinatorAllows(coordinatorevidence.ObserveDelivery{Unconfirmed: unconfirmed, Delivered: o.DeliveryCommit != ""}) {
		return CoordinatorMember{}, nil, coordinatorError("unconfirmed start cannot establish delivery")
	}
	p, err := tx.ValidateTaskReview(id, false)
	if err != nil {
		return CoordinatorMember{}, nil, err
	}
	if p.PlanID != "" {
		plan, _, err := tx.readTaskPlanTx(id)
		if err != nil {
			return CoordinatorMember{}, nil, err
		}
		m.Review = &CoordinatorReview{PlanID: p.PlanID, Status: p.Status, Batches: []string{}, Runs: []ArtifactReference{}}
		for _, batch := range plan.Batches {
			if !containsID(batch.TaskIDs, id) {
				continue
			}
			m.Review.Batches = append(m.Review.Batches, batch.BatchID)
			actual, found, err := tx.LookupReviewBatch(batch.BatchID)
			if err != nil {
				return CoordinatorMember{}, nil, err
			}
			if !found {
				continue
			}
			runs, err := tx.batchRunsTx(actual)
			if err != nil {
				return CoordinatorMember{}, nil, err
			}
			for _, run := range runs {
				if !workflow.CoordinatorAllows(coordinatorevidence.PublishedReview{Complete: reviewRunComplete(run), Abandoned: reviewRunAbandoned(run)}) {
					continue
				}
				if err := tx.verifyPublishedReviewTx(run); err != nil {
					return CoordinatorMember{}, nil, err
				}
				m.Review.Runs = append(m.Review.Runs, ArtifactReference{TaskID: id, Path: reviewIndex(run).Report})
			}
		}
	}
	if unconfirmed {
		return m, nil, nil
	}
	rounds, err := tx.dispatchRoundsTx(id)
	if err != nil {
		return CoordinatorMember{}, nil, err
	}
	a := authFrom(s.Text)
	applicableReceipt, err := tx.coordinatorAdvanceRoundsTx(s, &m, old, rounds, a.DispatchID)
	if err != nil {
		return CoordinatorMember{}, nil, err
	}
	if a == (ExecutionAuthorization{}) {
		if !workflow.CoordinatorAllows(coordinatorevidence.UnboundObservation{
			Dispatch: o.DispatchID != "",
			Epoch:    o.Epoch != 0,
			Base:     o.Base != "",
		}) {
			return CoordinatorMember{}, nil, roundRefusal("unbound member cannot acknowledge a dispatch: ", s, o, true)
		}
		if o.DeliveryCommit != "" {
			if applicableReceipt != "" && applicableReceipt != o.DeliveryCommit {
				return CoordinatorMember{}, nil, coordinatorError("completion delivery mismatch: " + id)
			}
			branch := MetadataFrom(s.Text, FieldTaskBranch)
			if !workflow.CoordinatorAllows(coordinatorevidence.FirstDelivery{
				Review:   s.Entry.State == "review",
				Branch:   branch != "",
				Commit:   dispatchCommitPattern.MatchString(o.DeliveryCommit),
				Verifier: verify != nil,
			}) {
				return CoordinatorMember{}, nil, coordinatorError("first delivery requires review state, task branch and Git verification")
			}
			target, err := IntegrationTargetOf(s.Text)
			if err != nil {
				return CoordinatorMember{}, nil, err
			}
			if branch == target {
				return CoordinatorMember{}, nil, coordinatorError("task branch is the integration target")
			}
			if err := verify(ctx, CoordinatorGitFacts{
				IntegrationTarget: target,
				Delivery:          &CoordinatorDelivery{TaskID: id, Branch: branch, Commit: o.DeliveryCommit},
			}); err != nil {
				return CoordinatorMember{}, nil, err
			}
			m.DeliveryCommit = o.DeliveryCommit
		}
		return m, nil, nil
	}
	if a != (ExecutionAuthorization{DispatchID: o.DispatchID, Epoch: o.Epoch}) {
		return CoordinatorMember{}, nil, roundRefusal("wrong dispatch round: ", s, o, false)
	}
	d, err := tx.ReadDispatch(id, a.DispatchID)
	if err != nil {
		return CoordinatorMember{}, nil, err
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.DispatchBinding{
		Authorization: d.Authorization == a,
		Base:          d.Input.Base == o.Base,
	}) {
		return CoordinatorMember{}, nil, dispatchBaseRefusal(s, d, o)
	}
	if d.Input.Kind == "fix" && d.State == DispatchCompleted {
		if err := tx.validateDispatchFixTx(d.Input, false, true); err != nil {
			return CoordinatorMember{}, nil, err
		}
	} else if d.Input.Kind == "wrap-up" && d.State == DispatchCompleted {
		if d.Input.Evidence.WrapUp == nil {
			return CoordinatorMember{}, nil, dispatchEvidenceError("wrap-up binding required")
		}
		if err := tx.validateDispatchWrapUpTx(d.Input, true, true); err != nil {
			return CoordinatorMember{}, nil, err
		}
	} else if err := tx.validateDispatchEvidenceTx(d.Input, false); err != nil {
		return CoordinatorMember{}, nil, err
	}
	m.Dispatch = mirrorDispatch(id, d)
	if d.Completed != nil {
		if !workflow.CoordinatorAllows(coordinatorevidence.CompletionRecord{
			Commit: d.Completed.DeliveryCommit == o.DeliveryCommit,
			Valid:  dispatchCommitPattern.MatchString(o.DeliveryCommit),
			Review: d.Completed.State == "review",
			Done:   d.Completed.State == "done",
		}) {
			return CoordinatorMember{}, nil, coordinatorError("completion delivery mismatch: " + id)
		}
		m.DeliveryCommit = d.Completed.DeliveryCommit
	} else if o.DeliveryCommit != "" {
		return CoordinatorMember{}, nil, coordinatorError("delivery has no completed receipt: " + id)
	}
	var witness *WrapUpGitEvidence
	if d.Input.Evidence.WrapUp != nil {
		completed := d.State == DispatchCompleted
		if !workflow.CoordinatorAllows(coordinatorevidence.WrapUpResult{
			Completed: completed,
			Done:      s.Entry.State == "done",
			Archive:   s.Entry.State == "archived",
			Result:    MetadataFrom(s.Text, FieldResult) == "completed",
		}) {
			return CoordinatorMember{}, nil, coordinatorError("wrap-up completion state: " + id)
		}
		var stored WrapUpGitEvidence
		recorded, err := tx.readGroupJSON(groupID, wrapUpEvidenceName(d.Input.ID), &stored)
		valid := err == nil && (!recorded || (stored.TaskID == id && stored.DispatchID == d.Input.ID && stored.Epoch == d.Authorization.Epoch && reflect.DeepEqual(stored.Integration, d.Input.Evidence.WrapUp.Git)))
		wk := newWitnessKernel(recorded)
		if _, ok := wk.step(wrapupwitness.Reconcile{Completed: completed, Valid: valid}); !ok {
			if !valid {
				return CoordinatorMember{}, nil, firstError(err, coordinatorError("wrap-up evidence invalid: "+id))
			}
			if verify == nil {
				return CoordinatorMember{}, nil, coordinatorError("Git-aware reconciliation required")
			}
			target, err := IntegrationTargetOf(s.Text)
			if err != nil {
				return CoordinatorMember{}, nil, err
			}
			if err := verify(ctx, CoordinatorGitFacts{
				Integration:       d.Input.Evidence.WrapUp.Git,
				IntegrationTarget: target,
			}); err != nil {
				return CoordinatorMember{}, nil, err
			}
		}
		if nextW, _ := wk.step(wrapupwitness.Reconcile{Completed: completed, Valid: valid, Verified: true}); nextW.Written && !recorded {
			ev := newWrapUpEvidence(d, wrapUpVerifiedByReconcile)
			witness = &ev
		}
	}
	return m, witness, ctx.Err()
}

func (tx *Tx) coordinatorAdvanceRoundsTx(s Snapshot, m *CoordinatorMember, old CoordinatorMember, rounds []Dispatch, bound string) (string, error) {
	id := s.Entry.TaskID
	position := int(old.DispatchSeq)
	if old.Dispatch != nil {
		at := slices.IndexFunc(rounds, func(d Dispatch) bool { return d.Input.ID == old.Dispatch.ID })
		if at < 0 {
			return "", coordinatorError("unbound member lacks dispatch termination and release originals")
		}
		if d := rounds[at]; !workflow.CoordinatorAllows(coordinatorevidence.RoundOriginal{
			Base: d.Input.Base == old.Dispatch.Base,
			Kind: d.Input.Kind == old.Dispatch.Kind,
		}) {
			return "", coordinatorError("released dispatch facts changed")
		}
		if err := tx.coordinatorDispatchAdvanceTx(id, *old.Dispatch, rounds[at]); err != nil {
			return "", err
		}
		position = at
	}
	if position > len(rounds) {
		return "", coordinatorError("dispatch chain regressed: " + id)
	}
	for i := position; i < len(rounds); i++ {
		d := rounds[i]
		if d.Input.ID == bound {
			if i != len(rounds)-1 {
				return "", coordinatorError("unfinished previous dispatch: " + id)
			}
			break
		}
		switch {
		case d.Release != nil:
			if err := tx.verifyCardReleaseTx(s, *d.Release); err != nil {
				return "", err
			}
			m.ReleasedDispatches = appendReference(m.ReleasedDispatches, ArtifactReference{TaskID: id, Path: dispatchPath(d.Input.ID, "release")})
		case d.Settlement != nil:
			if err := tx.validateDispatchSettlementTx(d); err != nil || d.Settlement.CardRevision > s.Revision {
				return "", coordinatorError("settled dispatch facts changed")
			}
			m.ReleasedDispatches = appendReference(m.ReleasedDispatches, ArtifactReference{TaskID: id, Path: dispatchPath(d.Input.ID, "settlement")})
		case workflow.CoordinatorAllows(coordinatorevidence.MaySkipRound{Successor: i+1 < len(rounds), Terminal: coordinatorDispatchTerminal(d.State)}):
		default:
			return "", coordinatorError("unbound member lacks dispatch termination and release originals")
		}
		if d.Completed != nil {
			if !workflow.CoordinatorAllows(coordinatorevidence.CompletionRecord{
				Commit: true,
				Valid:  dispatchCommitPattern.MatchString(d.Completed.DeliveryCommit),
				Review: d.Completed.State == "review",
				Done:   d.Completed.State == "done",
			}) {
				return "", coordinatorError("completion delivery mismatch: " + id)
			}
			if workflow.CoordinatorAllows(coordinatorevidence.CurrentReceipt{Completed: true, SameCycle: d.Cycle == m.Cycle}) {
				m.DeliveryCommit = d.Completed.DeliveryCommit
			}
		}
	}
	applicableReceipt := ""
	for _, d := range rounds {
		if d.Input.ID == bound {
			break
		}
		if workflow.CoordinatorAllows(coordinatorevidence.CurrentReceipt{Completed: d.Completed != nil, SameCycle: d.Cycle == m.Cycle}) {
			if !workflow.CoordinatorAllows(coordinatorevidence.CompletionRecord{
				Commit: true,
				Valid:  dispatchCommitPattern.MatchString(d.Completed.DeliveryCommit),
				Review: d.Completed.State == "review",
				Done:   d.Completed.State == "done",
			}) {
				return "", coordinatorError("completion delivery mismatch: " + id)
			}
			applicableReceipt = d.Completed.DeliveryCommit
		}
	}
	m.DispatchSeq = uint64(len(rounds))
	if bound != "" {
		m.DispatchSeq--
	}
	return applicableReceipt, nil
}

func (tx *Tx) coordinatorDispatchAdvanceTx(id string, old CoordinatorDispatch, d Dispatch) error {
	if old.ID != d.Input.ID {
		previous, err := tx.ReadDispatch(id, old.ID)
		if err != nil {
			return err
		}
		if !workflow.CoordinatorAllows(coordinatorevidence.PreviousRound{
			Epoch:    previous.Authorization.Epoch >= old.Epoch,
			Terminal: coordinatorDispatchTerminal(previous.State),
		}) {
			return coordinatorError("unfinished previous dispatch: " + id)
		}
		return nil
	}
	if old.Epoch == d.Authorization.Epoch {
		if !workflow.CoordinatorAllows(coordinatorevidence.SameRound{
			Monotone:  d.Revision >= old.Revision,
			Terminal:  coordinatorDispatchTerminal(old.State),
			SameState: d.State == old.State,
		}) {
			return coordinatorError("dispatch facts regressed: " + id)
		}
		return nil
	}
	if old.Epoch > d.Authorization.Epoch {
		return coordinatorError("old execution epoch: " + id)
	}
	raw, found, err := tx.ReadDocument(id, dispatchPath(d.Input.ID, "execution-"+strconv.FormatUint(old.Epoch, 10)))
	if err != nil {
		return err
	}
	var previous Dispatch
	if !found || json.Unmarshal(raw, &previous) != nil || previous.Authorization != (ExecutionAuthorization{DispatchID: old.ID, Epoch: old.Epoch}) || !reflect.DeepEqual(previous.Input, d.Input) {
		return coordinatorError("missing fenced execution original: " + id)
	}
	return nil
}

func (tx *Tx) RecoverCoordinator(req CoordinatorRecover, observed uint64) (CoordinatorCheckpoint, error) {
	if !ValidTaskGroup(req.GroupID) || strings.TrimSpace(req.Decision) == "" || strings.TrimSpace(req.Reason) == "" {
		return CoordinatorCheckpoint{}, coordinatorError("recovery input")
	}
	memberID, err := NormalizeTaskID(req.Member)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	c, found, err := tx.LookupCoordinatorCheckpoint(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if !found {
		return CoordinatorCheckpoint{}, coordinatorError("checkpoint missing")
	}
	gk := newGroupKernel(c, true, len(c.Members))
	if _, ok := gk.probe().step(gk.recoverEvent(req, c, true, true, true, true)); !ok {
		return CoordinatorCheckpoint{}, recoverCASError(c, req)
	}
	old, known := c.Members[memberID]
	if !known {
		return CoordinatorCheckpoint{}, coordinatorError("unknown or missing member")
	}
	mk := newMirrorKernel(old)
	if mk.refuseBlocked() {
		return CoordinatorCheckpoint{}, kanbanError("board.recover_not_blocked", memberID)
	}
	s, err := tx.Expect(memberID, "", observed)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	recID, err := operationID()
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	rec := CoordinatorRecovery{
		Schema:             recoverySchema,
		RecoveryID:         recID,
		GroupID:            req.GroupID,
		TaskID:             memberID,
		CheckpointRevision: c.Revision,
		CoordinatorEpoch:   c.Authority.Epoch,
		Decision:           req.Decision,
		Reason:             req.Reason,
		BlockedReason:      old.Blocked.Reason,
		FromState:          s.Entry.State,
		FromCycle:          planCycle(s),
		RecordedAt:         tx.nowText(),
	}
	var m CoordinatorMember
	mode, _ := coordinatorevidence.Step(coordinatorevidence.State{}, coordinatorevidence.RecoverMode{
		Active:   workflow.CoordinatorAllows(coordinatorevidence.CanReset{Working: s.Entry.State == "working", Review: s.Entry.State == "review"}),
		Finished: workflow.CoordinatorAllows(coordinatorevidence.CanConfirm{Done: s.Entry.State == "done", Archive: s.Entry.State == "archived", Trash: s.Entry.State == "trash"}),
	}, coordinatorevidence.Params{})
	switch mode.Recovery {
	case coordinatorevidence.RecoveryReset:
		rec.Mode = RecoverReset
		m, err = tx.stageRecoverResetTx(s, req, &rec)
		if err != nil {
			return CoordinatorCheckpoint{}, err
		}
		if _, ok := mk.recoverReset(s, m, true); !ok {
			return CoordinatorCheckpoint{}, kanbanError("board.recover_state", memberID, s.Entry.State)
		}
	case coordinatorevidence.RecoveryConfirm:
		rec.Mode = RecoverConfirm
		m, err = tx.confirmedMirrorTx(mk, s, old, &rec)
		if err != nil {
			return CoordinatorCheckpoint{}, err
		}
	default:
		return CoordinatorCheckpoint{}, kanbanError("board.recover_state", memberID, s.Entry.State)
	}
	nextState, ok := gk.step(gk.recoverEvent(req, c, true, true, true, true))
	if !ok {
		return CoordinatorCheckpoint{}, recoverCASError(c, req)
	}
	c.Members[memberID] = m
	c.Recoveries = append(c.Recoveries, rec)
	c.Revision = gk.revOut(nextState.Rev)
	c.Schema = checkpointSchema
	c.LastRequestHash = ""
	if err := tx.putGroupJSON(req.GroupID, recoveryName(rec.RecoveryID), rec); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if err := tx.putCheckpointTx(c); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	return c, nil
}

func (tx *Tx) stageRecoverResetTx(s Snapshot, req CoordinatorRecover, record *CoordinatorRecovery) (CoordinatorMember, error) {
	id := s.Entry.TaskID
	unbound := authFrom(s.Text) == (ExecutionAuthorization{})
	var refusal error
	if !unbound {
		refusal = kanbanError("board.recover_dispatch_bound", id, MetadataFrom(s.Text, "DISPATCH_ID"))
	}
	l, err := tx.readExecutionLedgerTx(s)
	if err != nil {
		return CoordinatorMember{}, err
	}
	settled := l.current == nil || l.current.Status != ExecutionPending
	if !settled {
		refusal = firstError(refusal, kanbanError("board.recover_start_pending", id))
	}
	col, knownCol := columnState(s.Entry.State)
	if !knownCol {
		return CoordinatorMember{}, kanbanError("board.recover_state", id, s.Entry.State)
	}
	if _, ok := lifecycleStep(col, cardlifecycle.Recover{Cas: true, Blocked: true, Unbound: unbound, Settled: settled}); !ok {
		return CoordinatorMember{}, firstError(refusal, kanbanError("board.recover_state", id, s.Entry.State))
	}
	k, err := projectLedger(s, l)
	if err != nil {
		return CoordinatorMember{}, err
	}
	if !k.step(executionledger.Recover{At: k.at(s.Revision), Unbound: unbound, Cas: true}) {
		return CoordinatorMember{}, firstError(refusal, kanbanError("board.recover_state", id, s.Entry.State))
	}
	rounds, err := tx.ListDispatches(id)
	if err != nil {
		return CoordinatorMember{}, err
	}
	text, err := setMetadata(s.Text, FieldStartedAt, tx.now.UTC().Format("2006-01-02 15:04"))
	if err != nil {
		return CoordinatorMember{}, err
	}
	text, err = NewClaimMetadata(text)
	if err != nil {
		return CoordinatorMember{}, err
	}
	if err := validateTarget(s.Entry, "working", text); err != nil {
		return CoordinatorMember{}, err
	}
	nextSnap := Snapshot{Entry: s.Entry, Text: text}
	owner, session, window := cardExecutionFacts(nextSnap)
	revision := s.Revision + 1
	exec := ExecutionRecord{
		Schema:   executionSchema,
		ID:       record.RecoveryID,
		TaskID:   id,
		Cycle:    planCycle(nextSnap),
		Kind:     ExecutionRecover,
		Status:   ExecutionRunning,
		Owner:    owner,
		Session:  session,
		Window:   window,
		Revision: revision,
	}
	tr := transitionFrom(TransitionRecover, s, l.current).onChain(l)
	tr.TaskID = id
	tr.ToRecord = exec.ID
	tr.Decision = req.Decision
	if cur := l.current; cur != nil {
		exec.PreviousID = cur.ID
		tr.FromStatus = cur.Status
		if !cur.ExecutionTerminal() {
			retired := *cur
			retired.Schema = executionSchema
			retired.Status = ExecutionHandedOff
			retired.FinishedRevision = revision
			if err := tx.putRetiredExecutionRecordTx(retired); err != nil {
				return CoordinatorMember{}, err
			}
		}
	}
	row, found, err := tx.GetTaskRow(id)
	if err != nil || !found {
		return CoordinatorMember{}, firstError(err, kanbanError("board.task_does_not_exist", id))
	}
	if err := tx.PutTaskRaw(id, "working", revision, tx.opID, row.ContractFrozen, text, row.ClaimJSON); err != nil {
		return CoordinatorMember{}, err
	}
	if err := tx.putExecutionRecordTx(exec); err != nil {
		return CoordinatorMember{}, err
	}
	if err := tx.appendExecutionTransitionTx(tr.withCard(s, text, revision)); err != nil {
		return CoordinatorMember{}, err
	}
	if err := tx.stageRecoveryReviewTx(id, exec.ID); err != nil {
		return CoordinatorMember{}, err
	}
	lAfter, err := tx.readExecutionLedgerTx(Snapshot{Entry: Entry{TaskID: id, State: "working"}, Revision: revision, Text: text})
	if err != nil {
		return CoordinatorMember{}, err
	}
	record.ToCycle = exec.Cycle
	record.TransitionSeq = lAfter.end()
	return CoordinatorMember{
		Revision:      revision,
		State:         "working",
		Cycle:         exec.Cycle,
		StartAttempt:  lAfter.startAttempt(),
		TransitionSeq: lAfter.end(),
		DispatchSeq:   uint64(len(rounds)),
	}, nil
}

func (tx *Tx) confirmedMirrorTx(k *mirrorKernel, s Snapshot, old CoordinatorMember, record *CoordinatorRecovery) (CoordinatorMember, error) {
	m := old
	record.ToCycle = planCycle(s)
	m.State = s.Entry.State
	m.Revision = s.Revision
	m.Cycle = record.ToCycle
	m.AwaitingStart = false
	m.Blocked = nil
	m.Confirmed = &CoordinatorConfirmation{RecoveryID: record.RecoveryID, Cycle: record.ToCycle}
	var tseqRead, dseqRead bool
	if l, err := tx.readExecutionLedgerTx(s); err == nil {
		m.TransitionSeq = l.end()
		m.StartAttempt = l.startAttempt()
		tseqRead = true
		record.TransitionSeq = l.end()
	}
	if rounds, err := tx.ListDispatches(s.Entry.TaskID); err == nil {
		m.DispatchSeq = uint64(len(rounds))
		dseqRead = true
	}
	if _, ok := k.recoverConfirm(s, m, tseqRead, dseqRead); !ok {
		return CoordinatorMember{}, kanbanError("board.recover_state", s.Entry.TaskID, s.Entry.State)
	}
	return m, nil
}

func (tx *Tx) RemoveCoordinatorMember(req CoordinatorRemoveMember) (CoordinatorCheckpoint, error) {
	if !ValidTaskGroup(req.GroupID) || strings.TrimSpace(req.Decision) == "" || strings.TrimSpace(req.Reason) == "" {
		return CoordinatorCheckpoint{}, coordinatorError("remove member input")
	}
	memberID, err := NormalizeTaskID(req.Member)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	c, found, err := tx.LookupCoordinatorCheckpoint(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if !found {
		return CoordinatorCheckpoint{}, coordinatorError("checkpoint missing")
	}
	if c.Revision != req.ExpectedRevision || c.Authority.Epoch != req.ExpectedEpoch {
		return CoordinatorCheckpoint{}, coordinatorError("checkpoint revision or epoch conflict")
	}
	if _, ok := c.Members[memberID]; !ok {
		return CoordinatorCheckpoint{}, coordinatorError("member not in checkpoint")
	}
	s, err := tx.Snapshot(memberID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if s.Entry.State != "backlog" && s.Entry.State != "todo" {
		return CoordinatorCheckpoint{}, coordinatorError("cannot remove started member")
	}
	if _, hasClaim, err := tx.GetClaim(memberID); err != nil {
		return CoordinatorCheckpoint{}, err
	} else if hasClaim {
		return CoordinatorCheckpoint{}, coordinatorError("cannot remove member with claim record")
	}
	remID, err := operationID()
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	updated, err := setMetadata(s.Text, FieldTaskGroup, "")
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if err := tx.PutDocument(memberID, "spec.md", []byte(updated)); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	rem := CoordinatorRemoval{
		Schema:             1,
		RemovalID:          remID,
		GroupID:            req.GroupID,
		TaskID:             memberID,
		CheckpointRevision: c.Revision,
		CoordinatorEpoch:   c.Authority.Epoch,
		Decision:           req.Decision,
		Reason:             req.Reason,
		FromTaskGroup:      req.GroupID,
		RecordedAt:         tx.nowText(),
	}
	delete(c.Members, memberID)
	c.Removals = append(c.Removals, rem)
	c.Revision++
	members, err := tx.GroupMembers(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	c.MemberVersion = coordinatorHash(members)
	if err := tx.putGroupJSON(req.GroupID, removalName(remID), rem); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if err := tx.putCheckpointTx(c); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	return c, nil
}

func (r *ReadTx) GroupEvidenceSettled(groupID string) (bool, error) {
	if !ValidTaskGroup(groupID) {
		return false, nil
	}
	members, err := r.GroupMembers(groupID)
	if err != nil || len(members) == 0 {
		return false, err
	}
	var doneIDs []string
	for _, id := range members {
		row, found, err := r.GetTaskRow(id)
		if err != nil || !found {
			return false, err
		}
		if row.Summary.State != "done" && row.Summary.State != "archived" && row.Summary.State != "trash" {
			return false, nil
		}
		if row.Summary.State == "done" {
			doneIDs = append(doneIDs, id)
		}
	}
	_, hasCheckpoint, err := r.LookupCoordinatorCheckpoint(groupID)
	if err != nil {
		return false, err
	}
	if !hasCheckpoint {
		return true, nil
	}
	for _, id := range doneIDs {
		dispatches, err := r.ListDispatches(id)
		if err != nil {
			return false, err
		}
		for _, d := range dispatches {
			if d.Input.Kind == "wrap-up" && d.State == DispatchCompleted {
				_, exists, err := r.ReadGroupDocument(groupID, "wrap-up-git/"+d.Input.ID+".json")
				if err != nil {
					return false, err
				}
				if !exists {
					return false, nil
				}
			}
		}
	}
	return true, nil
}

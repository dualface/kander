package board

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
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

type CoordinatorClaim struct {
	GroupID          string   `json:"group_id"`
	ExpectedRevision uint64   `json:"expected_revision"`
	ExpectedEpoch    uint64   `json:"expected_epoch"`
	Owner            string   `json:"owner"`
	Token            string   `json:"token"`
	Basis            string   `json:"basis"`
	Members          []string `json:"members"`
}

type CoordinatorObservation struct {
	Revision       uint64 `json:"revision"`
	DispatchID     string `json:"dispatch_id,omitempty"`
	Epoch          uint64 `json:"epoch,omitempty"`
	Base           string `json:"base,omitempty"`
	DeliveryCommit string `json:"delivery_commit,omitempty"`
}

type CoordinatorReconcile struct {
	CWD              string                            `json:"cwd,omitempty"`
	GroupID          string                            `json:"group_id"`
	ExpectedRevision uint64                            `json:"expected_revision"`
	Authority        CoordinatorAuthority              `json:"authority"`
	Members          map[string]CoordinatorObservation `json:"members"`
}

type CoordinatorGitFacts struct {
	Integration DispatchIntegration
	Closures    []ReviewClosure
	Delivery    *CoordinatorDelivery

	IntegrationTarget string `json:",omitempty"`
}

type CoordinatorDelivery struct {
	TaskID string
	Branch string
	Commit string
}

const checkpointSchema = 4

func coordinatorError(detail string) error { return kanbanError("board.coordinator_conflict", detail) }
func coordinatorHash(v any) string         { b, _ := json.Marshal(v); return messageHash(string(b)) }

func missingHandoffError() error { return kanbanError("board.coordinator_missing_handoff") }

func blockReason(err error) string {
	var e *Error
	if errors.As(err, &e) && e.Code == "board.coordinator_missing_handoff" {
		return e.Message + " " + t("board.coordinator_missing_handoff_next_step")
	}
	return err.Error()
}

func memberRevisionPrefix(id string) string {
	return "member revision or execution cycle changed: " + id + ": "
}

func keepBlockReason(old *CoordinatorBlock, fresh, id string) string {
	prefix := memberRevisionPrefix(id)
	if old != nil && strings.Contains(old.Reason, prefix) && strings.Contains(fresh, prefix) {
		return old.Reason
	}
	return fresh
}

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
		return c, true, coordinatorError("checkpoint identity or membership")
	}
	if _, err = orderedIDs(checkpointIDs(c), false); err != nil {
		return c, true, err
	}
	copy := c
	copy.ContentHash = ""
	if c.ContentHash != coordinatorHash(copy) {
		return c, true, coordinatorError("checkpoint content digest")
	}
	history, ok, e := tx.ReadGroup(group, "checkpoints/"+strconv.FormatUint(c.Revision, 10)+".json")
	if e != nil {
		return c, true, e
	}
	if !ok || string(history) != reviewJSON(c) {
		return c, true, coordinatorError("checkpoint history binding")
	}
	return c, true, nil
}

func putCheckpoint(tx *Transaction, c *CoordinatorCheckpoint) error {
	c.ContentHash = ""
	c.ContentHash = coordinatorHash(*c)
	name := "checkpoints/" + strconv.FormatUint(c.Revision, 10) + ".json"
	if _, exists, err := tx.ReadGroup(c.GroupID, name); err != nil {
		return err
	} else if exists {
		return coordinatorError("checkpoint history already exists")
	}
	if err := tx.PutGroup(c.GroupID, name, reviewJSON(c)); err != nil {
		return err
	}
	return tx.PutGroup(c.GroupID, "checkpoint.json", reviewJSON(c))
}

func ReadCoordinatorCheckpoint(root, group string) (c CoordinatorCheckpoint, err error) {
	return ReadCoordinatorCheckpointContext(context.Background(), root, group)
}

func ReadCoordinatorCheckpointContext(ctx context.Context, root, group string) (c CoordinatorCheckpoint, err error) {
	err = WithTransactionContext(ctx, root, LockScope{Groups: []string{group}, ReadOnly: true}, func(tx *Transaction) error {
		var exists bool
		c, exists, err = readCheckpoint(tx, group)
		if err == nil && !exists {
			return coordinatorError("checkpoint missing")
		}
		return err
	})
	return
}

func ReadBlockedMembers(ctx context.Context, root, group string, into map[string]string) error {
	return WithTransactionContext(ctx, root, LockScope{Groups: []string{group}, ReadOnly: true}, func(tx *Transaction) error {
		c, exists, err := readCheckpoint(tx, group)
		if err != nil || !exists {
			return err
		}
		for _, id := range c.BlockedMembers() {
			into[id] = c.Members[id].Blocked.Reason
		}
		return nil
	})
}

func ClaimCoordinatorWithTransaction(ctx context.Context, root string, r CoordinatorClaim, extensions ...TransactionExtension) (c CoordinatorCheckpoint, err error) {
	return claimCoordinatorWithRunner(ctx, fileTxRunner(root), r, extensions...)
}

func claimCoordinatorWithRunner(ctx context.Context, runFn txRunner, r CoordinatorClaim, extensions ...TransactionExtension) (c CoordinatorCheckpoint, err error) {
	ids, err := orderedIDs(r.Members, false)
	if err != nil {
		return c, err
	}
	if len(ids) == 0 || len(ids) != len(r.Members) || strings.TrimSpace(r.Owner) == "" || !validDispatchID(r.Token) || strings.TrimSpace(r.Basis) == "" {
		return c, coordinatorError("claim identity, basis or members")
	}
	r.Members = ids
	err = runFn(ctx, LockScope{Groups: []string{r.GroupID, taskStartGroup}, Tasks: ids, ExclusiveBoard: true}, func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(c) }()
		if err := ctx.Err(); err != nil {
			return err
		}
		var exists bool
		c, exists, err = readCheckpoint(tx, r.GroupID)
		if err != nil {
			return err
		}
		same := exists && c.ClaimHash == coordinatorHash(r)
		g := newGroupKernel(c, exists, len(ids))
		next, ok := g.step(g.claim(r, same, exists && c.Authority.Token == r.Token, true, true))
		if !ok {
			return claimRefusal(c, exists, r)
		}
		if same {
			return nil
		}
		if exists && !slices.Equal(checkpointIDs(c), ids) {
			return coordinatorError("claim cannot change membership")
		}
		if err := coordinatorMembership(tx, r.GroupID, ids); err != nil {
			return err
		}
		if !exists {
			c = CoordinatorCheckpoint{Schema: checkpointSchema, GroupID: r.GroupID, MemberVersion: coordinatorHash(ids), Members: map[string]CoordinatorMember{}}
		}
		for _, id := range ids {
			if _, ok := c.Members[id]; ok {
				continue
			}
			s, e := tx.Snapshot(id)
			if e != nil {
				return e
			}
			l, e := readExecutionLedger(tx, s)
			if e != nil {
				return e
			}
			m := CoordinatorMember{Revision: s.Revision, Cycle: planCycle(s), State: s.Entry.State, AwaitingStart: MetadataFrom(s.Text, FieldStartedAt) == "" && (s.Entry.State == "todo" || s.Entry.State == "backlog"), StartAttempt: l.startAttempt(), TransitionSeq: l.end()}
			if cur := l.current; cur != nil && (cur.Status == ExecutionPending || cur.Status == ExecutionUnresolved) {
				m.Cycle, m.AwaitingStart = emptyCycle(id), true
			}
			c.Members[id] = m
		}
		c.Revision = g.revOut(next.Rev)
		c.Authority = CoordinatorAuthority{Owner: r.Owner, Token: r.Token, Epoch: g.epochOut(next.Epoch)}
		c.ClaimHash, c.LastRequestHash, c.Basis = coordinatorHash(r), "", r.Basis
		return putCheckpoint(tx, &c)
	}, extensions...)
	return
}

func coordinatorMembership(tx *Transaction, group string, ids []string) error {
	b, err := tx.scanBoard()
	if err != nil {
		return err
	}
	if len(b.Problems) != 0 {
		return coordinatorError("board membership integrity")
	}
	actual := []string{}
	for id, entry := range b.Entries {
		text, e := tx.readScannedCardText(b, id, entry)
		if e != nil {
			return e
		}
		if TaskGroupFrom(text) == group {
			actual = append(actual, id)
		}
	}
	slices.Sort(actual)
	if !slices.Equal(actual, ids) {
		return coordinatorError("group membership changed; reconcile the explicit member set")
	}
	return nil
}

var errGitFactsChanged = coordinatorError("Git facts changed after verification")

type checkedGitFact struct {
	facts CoordinatorGitFacts
	err   error
}

type coordinatorPass struct {
	group    string
	verify   func(context.Context, CoordinatorGitFacts) error
	evidence []WrapUpGitEvidence
}

func ReconcileCoordinatorWithTransaction(ctx context.Context, root string, r CoordinatorReconcile, verify func(context.Context, CoordinatorGitFacts) error, extensions ...TransactionExtension) (c CoordinatorCheckpoint, err error) {
	return reconcileCoordinatorWithRunner(ctx, fileTxRunner(root), r, verify, extensions...)
}

func reconcileCoordinatorWithRunner(ctx context.Context, runFn txRunner, r CoordinatorReconcile, verify func(context.Context, CoordinatorGitFacts) error, extensions ...TransactionExtension) (c CoordinatorCheckpoint, err error) {
	ids := make([]string, 0, len(r.Members))
	for id := range r.Members {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	if len(ids) == 0 {
		return c, coordinatorError("members required")
	}
	scope := LockScope{Groups: []string{r.GroupID, reviewControlGroup, dispatchRegistry, taskStartGroup}, Tasks: ids, ExclusiveBoard: true}
	var checked []checkedGitFact
	var collect, compare func(context.Context, CoordinatorGitFacts) error
	if verify != nil {
		collect = func(_ context.Context, f CoordinatorGitFacts) error {
			checked = append(checked, checkedGitFact{facts: f})
			return nil
		}
		compare = func(_ context.Context, f CoordinatorGitFacts) error {
			for _, v := range checked {
				if reflect.DeepEqual(v.facts, f) {
					return v.err
				}
			}
			return errGitFactsChanged
		}
	}
	readOnly := scope
	readOnly.ExclusiveBoard, readOnly.ReadOnly, readOnly.validateMutable = false, true, true
	err = runFn(ctx, readOnly, func(tx *Transaction) error {
		_, _, e := reconcileCheckpoint(ctx, tx, r, ids, &coordinatorPass{group: r.GroupID, verify: collect})
		return e
	})
	if err != nil {
		return c, err
	}
	for i := range checked {
		checked[i].err = verify(ctx, checked[i].facts)
		if err = ctx.Err(); err != nil {
			return c, err
		}
	}
	err = runFn(ctx, scope, func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(c) }()
		pass := &coordinatorPass{group: r.GroupID, verify: compare}
		var changed bool
		c, changed, err = reconcileCheckpoint(ctx, tx, r, ids, pass)
		if err != nil {
			return err
		}
		for _, e := range pass.evidence {
			if err = putWrapUpEvidence(tx, r.GroupID, e); err != nil {
				return err
			}
		}
		if !changed {
			return nil
		}
		return putCheckpoint(tx, &c)
	}, extensions...)
	if err != nil {
		return c, err
	}
	if allBlocked(c) {
		return c, &CoordinatorBlockedError{Group: c.GroupID, Reason: c.Members[c.BlockedMembers()[0]].Blocked.Reason}
	}
	return c, nil
}

func (c CoordinatorCheckpoint) BlockedMembers() []string {
	blocked := []string{}
	for _, id := range checkpointIDs(c) {
		if c.Members[id].Blocked != nil {
			blocked = append(blocked, id)
		}
	}
	return blocked
}

type CoordinatorBlockedError struct {
	Group  string
	Reason string
}

func (e *CoordinatorBlockedError) Error() string {
	first, _, more := strings.Cut(e.Reason, "\n")
	text := t("board.coordinator_all_blocked", e.Group, first)
	if more {
		text += " " + t("board.coordinator_blocked_more", e.Group)
	}
	return text
}

func coordinatorRequestFailure(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errGitFactsChanged) {
		return true
	}
	var e *Error
	return errors.As(err, &e) && (e.Code == "board.transaction_conflict" || e.Code == "board.transaction_pending")
}

func reconcileCheckpoint(ctx context.Context, tx *Transaction, r CoordinatorReconcile, ids []string, pass *coordinatorPass) (c CoordinatorCheckpoint, changed bool, err error) {
	c, exists, err := readCheckpoint(tx, r.GroupID)
	if err != nil {
		return c, false, err
	}
	g := newGroupKernel(c, exists, len(c.Members))
	if g.refuseAuthority(c, r) {
		return c, false, authorityRefusal(c, exists, r)
	}

	if g.refuseRevision(c, r) {
		return c, false, checkpointRevisionRefusal(c, r)
	}
	if !slices.Equal(ids, checkpointIDs(c)) {
		return c, false, coordinatorError("unknown or missing member")
	}
	if err := coordinatorMembership(tx, r.GroupID, ids); err != nil {
		return c, false, err
	}
	if err := verifyCoordinatorRecoveries(tx, c); err != nil {
		return c, false, err
	}
	if err := verifyCoordinatorRemovals(tx, c); err != nil {
		return c, false, err
	}
	members := map[string]CoordinatorMember{}
	blocked := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return c, false, err
		}
		m, e := reconcileCoordinatorMember(ctx, tx, pass, id, c.Members[id], r.Members[id])
		if e != nil {
			if coordinatorRequestFailure(e) {
				g.refuseRequest(c, r)
				return c, false, e
			}
			m = c.Members[id]
			if newMirrorKernel(m).block().Blocked {
				m.Blocked = &CoordinatorBlock{Reason: keepBlockReason(c.Members[id].Blocked, blockReasonFor(e, r.Authority.Token), id)}
			}
		}
		if m.Blocked != nil {
			blocked++
		}
		members[id] = m
	}
	changed = !reflect.DeepEqual(c.Members, members)
	next, ok := g.step(g.reconcile(c, r, reconcileFacts{membersOk: true, membership: true, recoveries: true, changed: changed, blockedAfter: blocked}))
	if !ok {
		return c, false, coordinatorError("checkpoint revision overflow")
	}
	if !changed {
		return c, false, nil
	}
	c.Revision = g.revOut(next.Rev)
	c.Schema, c.Members, c.LastRequestHash = checkpointSchema, members, coordinatorHash(r)
	return c, true, nil
}

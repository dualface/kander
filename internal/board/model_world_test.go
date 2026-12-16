package board

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/reviewobligation"
	"github.com/dualface/kander/v2/internal/testassert"
)

type modelInfraError struct{ err error }

func (e modelInfraError) Error() string { return "model infrastructure: " + e.err.Error() }
func (e modelInfraError) Unwrap() error { return e.err }

func modelInfra(err error) error {
	if err == nil {
		return nil
	}
	var infra modelInfraError
	if errors.As(err, &infra) {
		return err
	}
	return modelInfraError{err}
}

type modelViolation struct{ err error }

func (e modelViolation) Error() string { return e.err.Error() }
func (e modelViolation) Unwrap() error { return e.err }

type modelCursor struct {
	state    string
	revision uint64
	auth     ExecutionAuthorization
	fence    ExecutionFence
}

type modelMember struct {
	id       string
	label    string
	launcher *modelCursor
	original string
	executor bool
	unproven bool
	self     bool
	stranded string
	debts    []modelDebt
	dropped  bool

	oldReclaimed bool
}

type modelDebt struct {
	item   string
	before []string
}

type modelWorld struct {
	root    string
	snap    []byte
	group   bool
	members []*modelMember
	plans   []string
	stray   string
	drops   int
	seq     int
	trace   []string
}

func (w *modelWorld) freeze() error {
	if w.snap != nil {
		closeTestStoreForRoot(w.root)
		return nil
	}
	s, err := testStoreForRoot(w.root)
	if err != nil {
		return modelInfra(err)
	}
	snap, err := snapshotModelStore(s)
	if err != nil {
		return modelInfra(err)
	}
	w.snap = snap
	closeTestStoreForRoot(w.root)
	return nil
}

func (w *modelWorld) clone(root string) (*modelWorld, error) {
	snap := w.snap
	if snap == nil {
		s, err := testStoreForRoot(w.root)
		if err != nil {
			return nil, modelInfra(err)
		}
		snap, err = snapshotModelStore(s)
		if err != nil {
			return nil, modelInfra(err)
		}
	}
	clonedStore, err := restoreModelStore(snap)
	if err != nil {
		return nil, modelInfra(err)
	}
	registerTestStore(root, clonedStore)
	c := *w
	c.root = root
	c.snap = nil
	c.members = make([]*modelMember, len(w.members))
	for i, m := range w.members {
		copied := *m
		if m.launcher != nil {
			cursor := *m.launcher
			copied.launcher = &cursor
		}
		copied.debts = slices.Clone(m.debts)
		c.members[i] = &copied
	}
	c.plans = slices.Clone(w.plans)
	c.trace = slices.Clone(w.trace)
	return &c, nil
}

func (w *modelWorld) snapshot(m *modelMember) (Snapshot, error) {
	s, err := ReadSnapshot(w.root, m.id)
	return s, modelInfra(err)
}

func (w *modelWorld) launcherEntry(m *modelMember, s Snapshot) Entry {
	e := s.Entry
	e.State = m.launcher.state
	e.Path = m.launcher.state + "/" + s.Entry.TaskID
	e.Document = e.Path + "/spec.md"
	e.Version = &Version{revision: m.launcher.revision, authorization: m.launcher.auth, fence: m.launcher.fence}
	return e
}

func (w *modelWorld) nextID(prefix string) string {
	w.seq++
	return fmt.Sprintf("model-%s-%d", prefix, w.seq)
}

func (w *modelWorld) nextCommit() string {
	w.seq++
	return fmt.Sprintf("%040x", 0xc0+w.seq)
}

type modelFacts struct {
	world    *modelWorld
	cards    []Snapshot
	attempts []ExecutionRecord
	ledgers  []executionLedger
	rounds   [][]Dispatch
	bound    []*Dispatch
	ckpt     *CoordinatorCheckpoint
	review   modelReviewFacts
	rebind   []bool
	excluded []bool
	copies   []string
}

type modelMemberFacts struct {
	card   Snapshot
	ledger executionLedger
	rounds []Dispatch
}

func (f *modelFacts) member(i int) modelMemberFacts {
	return modelMemberFacts{f.cards[i], f.ledgers[i], f.rounds[i]}
}

func (m modelMemberFacts) chained() bool {
	return m.card.Entry.State != "archived" || m.ledger.synthesized < len(m.ledger.chain)
}

type modelBatchFacts struct {
	id         string
	plan       string
	sealed     bool
	closed     bool
	base       string
	target     string
	advances   int
	required   []string
	members    []string
	live       []string
	runs       []modelRunFacts
	superseded map[string]ReviewSupersededRun
}

type modelRunFacts struct {
	id       string
	role     string
	commit   string
	previous string
	report   string
	current  bool
	findings []string
	assigned map[string][]string
	records  []ReviewDisposition
}

type modelReviewFacts struct {
	batches       []modelBatchFacts
	cycleOwed     []string
	reviewOwed    []string
	dropOwed      []string
	unassigned    []string
	recoveries    int
	foreign       []string
	resolved      int
	cycleMismatch bool
}

func (f *modelFacts) owed(i int) []string {
	m := f.world.members[i]
	var owed []string
	for _, d := range m.debts {
		paid := slices.ContainsFunc(f.review.batches, func(b modelBatchFacts) bool {
			return b.closed && len(b.required) > 0 && containsID(b.members, m.id) && !slices.Contains(d.before, b.id)
		})
		if !paid && !slices.Contains(owed, d.item) {
			owed = append(owed, d.item)
		}
	}
	return owed
}

func (f *modelFacts) debtKey(i int) string {
	m := f.world.members[i]
	parts := []string{fmt.Sprintf("dropped=%v unpaid=%d", m.dropped, len(f.owed(i)))}
	for _, d := range m.debts {
		parts = append(parts, fmt.Sprintf("%s@%d", strings.SplitN(d.item, ":", 2)[0], len(d.before)))
	}
	return strings.Join(parts, " ")
}

func (r modelRunFacts) recorded(finding, task string) bool {
	return slices.ContainsFunc(r.records, func(d ReviewDisposition) bool { return d.FindingID == finding && d.TaskID == task })
}

func (r modelRunFacts) undisposed() []string {
	var open []string
	for _, finding := range r.findings {
		for _, task := range r.assigned[finding] {
			if !r.recorded(finding, task) {
				open = append(open, task+"/"+finding)
			}
		}
	}
	return open
}

func (b modelBatchFacts) head(role string) (modelRunFacts, bool) {
	var found modelRunFacts
	ok := false
	for _, r := range b.runs {
		if r.role != role {
			continue
		}
		if !slices.ContainsFunc(b.runs, func(o modelRunFacts) bool { return o.previous == r.id }) {
			found, ok = r, true
		}
	}
	return found, ok
}

func (w *modelWorld) readReview() (facts modelReviewFacts, err error) {
	err = WithTransaction(w.root, reviewLedgerScope(w.memberIDs(), true), func(tx *Transaction) error {
		snaps := make(map[string]Snapshot, len(w.members))
		exclMap := make(map[string]bool, len(w.members))
		for _, m := range w.members {
			if s, e := tx.Snapshot(m.id); e == nil {
				snaps[m.id] = s
			}
			if gone, e := memberExcluded(tx, m.id); e == nil {
				exclMap[m.id] = gone
			}
		}
		var e error
		facts, e = w.readReviewTx(tx, snaps, exclMap)
		return e
	})
	return facts, modelInfra(err)
}

func (w *modelWorld) readReviewTx(tx *Transaction, snaps map[string]Snapshot, exclMap map[string]bool) (facts modelReviewFacts, err error) {
	isExcluded := func(id string) (bool, error) {
		if exclMap != nil {
			if gone, ok := exclMap[id]; ok {
				return gone, nil
			}
		}
		return memberExcluded(tx, id)
	}
	names := []string{}
	plansMap := make(map[string]ReviewPlan, len(w.plans))
	for _, id := range w.memberIDs() {
		var o RecoveryReview
		ok, e := readReviewJSON(tx, recoveryReviewName(id), &o)
		if e != nil {
			return facts, e
		}
		if ok && o.PlanID == "" {
			facts.recoveries++
		}
	}
	for _, id := range w.plans {
		var p ReviewPlan
		ok, e := readReviewJSON(tx, planName(id), &p)
		if e != nil {
			return facts, e
		}
		if !ok {
			continue
		}
		plansMap[p.PlanID] = p
		for _, b := range p.Batches {
			names = append(names, b.BatchID)
		}
		bound := kernelBound(p)
		kernels := make(map[string]*memberKernel, len(p.TaskIDs))
		for _, member := range p.TaskIDs {
			gone, e := isExcluded(member)
			if e != nil {
				return facts, e
			}
			if gone {
				continue
			}
			if s, ok := snaps[member]; !ok || p.Cycles[member] != planCycle(s) {
				facts.cycleMismatch = true
			}
			if !slices.ContainsFunc(p.Batches, func(b ReviewPlanBatch) bool { return containsID(b.TaskIDs, member) }) {
				facts.unassigned = append(facts.unassigned, member)
			}
			k, e := loadMemberKernel(tx, p, true, member, bound)
			if e != nil {
				return facts, e
			}
			kernels[member] = k
			missing, e := queryKernel(k, reviewobligation.CycleMissing)
			if e != nil {
				return facts, e
			}
			if missing {
				facts.cycleOwed = append(facts.cycleOwed, member)
			}
			owed, e := queryKernel(k, reviewobligation.RecoveryOwed)
			if e != nil {
				return facts, e
			}
			if owed {
				facts.reviewOwed = append(facts.reviewOwed, member)
			}
		}
		for _, o := range p.DropObligations {
			for _, member := range o.TaskIDs {
				gone, e := isExcluded(member)
				if e != nil {
					return facts, e
				}
				if gone {
					continue
				}
				k := kernels[member]
				if k == nil {
					if k, e = loadMemberKernel(tx, p, true, member, bound); e != nil {
						return facts, e
					}
					kernels[member] = k
				}
				roles, e := k.obligationOwed(o, true)
				if e != nil {
					return facts, e
				}
				for _, role := range o.Roles {
					r, e := kernelRole(role)
					if e != nil {
						return facts, e
					}
					if roles.Has(r) && !slices.Contains(facts.dropOwed, member) {
						facts.dropOwed = append(facts.dropOwed, member)
					}
				}
			}
		}
		if e := checkUnplannedReviewRuns(tx, p); e != nil {
			facts.foreign = append(facts.foreign, e.Error())
		}
		facts.resolved += len(p.ResolvedBatches)
	}
	for _, id := range names {
		batch, ok, e := modelReadBatch(tx, id, snaps, exclMap, plansMap)
		if e != nil {
			return facts, e
		}
		if ok {
			facts.batches = append(facts.batches, batch)
		}
	}
	return facts, nil
}

func modelReadBatch(tx *Transaction, id string, snaps map[string]Snapshot, exclMap map[string]bool, plansMap map[string]ReviewPlan) (facts modelBatchFacts, exists bool, err error) {
	var b ReviewBatch
	if exists, err = readReviewJSON(tx, reviewBatchName(id), &b); err != nil || !exists {
		return
	}
	facts = modelBatchFacts{id: id, plan: b.PlanID, base: b.Base, target: b.TargetCommit, advances: len(b.Advances), members: b.TaskIDs}
	for _, member := range b.TaskIDs {
		var gone bool
		if exclMap != nil {
			if cached, ok := exclMap[member]; ok {
				gone = cached
			} else {
				gone, err = memberExcluded(tx, member)
			}
		} else {
			gone, err = memberExcluded(tx, member)
		}
		if err != nil {
			return facts, true, err
		}
		if !gone {
			facts.live = append(facts.live, member)
		}
	}
	for _, role := range slices.Sorted(maps.Keys(b.Requirements)) {
		if b.Requirements[role] == "required" {
			facts.required = append(facts.required, role)
		}
	}
	var closure ReviewClosure
	if facts.closed, err = readReviewJSON(tx, closureName(id), &closure); err != nil {
		return
	}
	facts.superseded = closure.Request.SupersededRuns
	if b.PlanID != "" {
		if p, ok := plansMap[b.PlanID]; ok {
			facts.sealed = p.Sealed
		} else {
			var p ReviewPlan
			if _, err = readReviewJSON(tx, planName(b.PlanID), &p); err != nil {
				return
			}
			facts.sealed = p.Sealed
		}
	}
	runs, err := batchRuns(tx, b)
	if err != nil {
		return
	}
	slices.SortFunc(runs, func(x, y ReviewRun) int { return strings.Compare(x.CreatedAt+x.RunID, y.CreatedAt+y.RunID) })
	for _, run := range runs {
		r := modelRunFacts{id: run.RunID, role: run.Role, commit: run.Commit, previous: run.PreviousRunID, report: run.Hashes["report.md"], current: true}
		for _, member := range facts.live {
			var covers bool
			var e error
			if run.MemberCycles != nil && snaps != nil {
				if s, ok := snaps[member]; ok {
					recorded, listed := run.MemberCycles[member]
					covers = listed && recorded == planCycle(s)
				} else {
					covers, e = runCoversCycle(tx, run, member)
				}
			} else {
				covers, e = runCoversCycle(tx, run, member)
			}
			if e != nil {
				return facts, true, e
			}
			r.current = r.current && covers
		}
		findings, e := runFindings(tx, run)
		if e != nil {
			return facts, true, e
		}
		for _, item := range findings.all() {
			r.findings = append(r.findings, item.ID)
		}
		var ledger dispositionLedger
		ok, e := readReviewJSON(tx, ledgerName(run.RunID), &ledger)
		if e != nil {
			return facts, true, e
		}
		if ok {
			r.assigned, r.records = ledger.Assignment.Items, ledger.Records
		}
		facts.runs = append(facts.runs, r)
	}
	return facts, true, nil
}

func (w *modelWorld) read() (*modelFacts, error) {
	f := &modelFacts{world: w}
	err := testStoreRead(w.root, func(r *ReadTx) error {
		return r.runBoardReadTx(func(tx *Transaction) error {
			snaps := make(map[string]Snapshot, len(w.members))
			exclMap := make(map[string]bool, len(w.members))
			for _, m := range w.members {
				s, err := tx.Snapshot(m.id)
				if err != nil {
					return err
				}
				snaps[m.id] = s
				f.cards = append(f.cards, s)
				attempt, _, err := readExecutionRecord(tx, m.id)
				if err != nil {
					return err
				}
				ledger, err := readExecutionLedger(tx, s)
				if err != nil {
					return err
				}
				rounds, err := dispatchRounds(tx, s)
				if err != nil {
					return err
				}
				excluded, err := memberExcluded(tx, m.id)
				if err != nil {
					return err
				}
				exclMap[m.id] = excluded
				copied, err := tx.Read(m.id, "reviews/plan.json")
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				f.excluded = append(f.excluded, excluded)
				f.copies = append(f.copies, copied)
				f.attempts = append(f.attempts, attempt)
				f.ledgers = append(f.ledgers, ledger)
				f.rounds = append(f.rounds, rounds)
				var bound *Dispatch
				if a := authFrom(s.Text); a.DispatchID != "" {
					d, err := r.ReadDispatchFull(m.id, a.DispatchID)
					if err != nil {
						return err
					}
					bound = &d
				}
				f.bound = append(f.bound, bound)
			}
			if w.group {
				c, exists, err := readCheckpoint(tx, coordinatorGroup)
				if err != nil {
					return err
				}
				if exists {
					f.ckpt = &c
				}
			}
			var err error
			f.review, err = w.readReviewTx(tx, snaps, exclMap)
			if err != nil {
				return err
			}
			f.rebind = make([]bool, len(w.members))
			if f.review.cycleMismatch {
				for i, m := range w.members {
					if modelTerminal(f.cards[i].Entry.State) {
						continue
					}
					p, err := validateTaskReview(tx, m.id, false)
					if err != nil {
						var be *Error
						if errors.As(err, &be) {
							continue
						}
						return err
					}
					f.rebind[i] = len(p.RebindCycles) > 0
				}
			}
			return nil
		})
	})
	return f, modelInfra(err)
}

func (w *modelWorld) checkpoint() (*CoordinatorCheckpoint, error) {
	if !w.group {
		return nil, nil
	}
	var c CoordinatorCheckpoint
	exists := false
	err := WithTransaction(w.root, LockScope{Groups: []string{coordinatorGroup}, ReadOnly: true}, func(tx *Transaction) error {
		var e error
		c, exists, e = readCheckpoint(tx, coordinatorGroup)
		return e
	})
	if err != nil {
		return nil, modelInfra(err)
	}
	if !exists {
		return nil, nil
	}
	return &c, nil
}

func modelTerminal(state string) bool {
	return state == "done" || state == "archived" || state == "trash"
}

func (f *modelFacts) blocked(i int) bool {
	return f.ckpt != nil && f.ckpt.Members[f.world.members[i].id].Blocked != nil
}

func (f *modelFacts) evidence(i int) bool {
	return f.attempts[i].ID != "" && f.cards[i].Revision > f.attempts[i].Revision
}

func (f *modelFacts) memberKey(i int) string {
	m, s := f.world.members[i], f.cards[i]
	attempt := "none"
	if f.attempts[i].ID != "" {
		attempt = f.attempts[i].Status
	}
	bound := "none"
	if d := f.bound[i]; d != nil {
		bound = d.Input.Kind + "/" + string(d.State)
		if d.WrapUpAuthority != nil {
			bound += "/grant"
		}
	}
	releases, _ := cardReleases(s)
	mirror := "-"
	if f.ckpt != nil {
		c := f.ckpt.Members[m.id]
		mirror = fmt.Sprintf("match=%v awaiting=%v dispatch=%s delivery=%v handoffs=%d blocked=%v confirmed=%v", c.Cycle == planCycle(s), c.AwaitingStart, modelMirrorDispatch(c, f.bound[i], releases), c.DeliveryCommit != "", len(c.Handoffs), c.Blocked != nil, c.Confirmed != nil)
	}
	settled := slices.ContainsFunc(f.rounds[i], func(d Dispatch) bool { return d.Settlement != nil })
	return fmt.Sprintf("col=%s excluded=%v attempt=%s stored=%v evidence=%v owner=%s session=%q launcher=%v executor=%v unproven=%v self=%v old-reclaim=%v stranded=%s bound=%s releases=%v settled=%v handoffs=%d mirror[%s] group=%s debts[%s]",
		s.Entry.State, f.excluded[i], attempt, f.ledgers[i].synthesized < len(f.ledgers[i].chain), f.evidence(i), MetadataFrom(s.Text, FieldOwner), MetadataFrom(s.Text, FieldSession),
		m.launcher != nil, m.executor, m.executor && m.unproven, m.self, m.oldReclaimed, m.stranded, bound, len(releases) > 0, settled,
		strings.Count(modelSection(s.Text, "LIFECYCLE_DECISION"), `"kind":"reclaim"`), mirror, modelGroupClass(TaskGroupFrom(s.Text)), f.debtKey(i))
}

func modelMirrorDispatch(c CoordinatorMember, bound *Dispatch, releases []DispatchRelease) string {
	switch {
	case c.Dispatch == nil:
		return "none"
	case bound != nil && bound.Input.ID == c.Dispatch.ID:
		return "current/" + string(c.Dispatch.State)
	case slices.ContainsFunc(releases, func(r DispatchRelease) bool { return r.Termination.Authorization.DispatchID == c.Dispatch.ID }):
		return "released"
	}
	return "stale/" + string(c.Dispatch.State)
}

func modelSection(text, name string) string { b, _ := SectionBody(text, name); return b }

func modelGroupClass(group string) string {
	switch group {
	case "":
		return "none"
	case coordinatorGroup:
		return "same"
	}
	return "other"
}

func (f *modelFacts) reviewKey() string {
	var parts []string
	for _, b := range f.review.batches {
		state := "open"
		if b.closed {
			state = "closed"
		}
		runs := []string{}
		for _, r := range b.runs {
			runs = append(runs, fmt.Sprintf("%s:f%d:a%v:u%d:p%v:at-target%v:current%v", r.role, len(r.findings), r.assigned != nil, len(r.undisposed()), r.previous != "", r.commit == b.target, r.current))
		}
		parts = append(parts, fmt.Sprintf("%s/%s/sealed=%v/adv=%d/%s", b.id, state, b.sealed, b.advances, strings.Join(runs, ",")))
	}
	parts = append(parts, fmt.Sprintf("cycle-owed=%d review-owed=%d drop-owed=%d unassigned=%d recoveries=%d foreign=%d resolved=%d", len(f.review.cycleOwed), len(f.review.reviewOwed), len(f.review.dropOwed), len(f.review.unassigned), f.review.recoveries, len(f.review.foreign), f.review.resolved))
	return strings.Join(parts, ";")
}

func (f *modelFacts) key() string {
	parts := []string{}
	for i, m := range f.world.members {
		parts = append(parts, m.label+"{"+f.memberKey(i)+"}")
	}
	parts = append(parts, "review{"+f.reviewKey()+"}")
	return strings.Join(parts, " ")
}

func (f *modelFacts) rebindNeeded(i int) bool {
	return i < len(f.rebind) && f.rebind[i]
}

func (w *modelWorld) reconcile() error {
	return w.reconcileWith(func(context.Context, CoordinatorGitFacts) error { return nil })
}

func (w *modelWorld) reconcileAll() error {
	if err := w.reconcile(); err != nil {
		return err
	}
	c, err := w.checkpoint()
	if err != nil || c == nil {
		return err
	}
	if blocked := c.BlockedMembers(); len(blocked) > 0 {
		return errors.New("blocked: " + c.Members[blocked[0]].Blocked.Reason)
	}
	return nil
}

func (w *modelWorld) reconcileWith(verify func(context.Context, CoordinatorGitFacts) error) error {
	checkpoint, err := w.checkpoint()
	if err != nil || checkpoint == nil {
		return err
	}
	c := *checkpoint
	r := CoordinatorReconcile{GroupID: c.GroupID, ExpectedRevision: c.Revision, Authority: c.Authority, Members: map[string]CoordinatorObservation{}}
	for _, id := range checkpointIDs(c) {
		s, err := ReadSnapshot(w.root, id)
		if err != nil {
			return modelInfra(err)
		}
		o := CoordinatorObservation{Revision: s.Revision}
		if a := authFrom(s.Text); a.DispatchID != "" {
			d, err := ReadDispatch(w.root, id, a.DispatchID)
			if err != nil {
				return modelInfra(err)
			}
			o.DispatchID, o.Epoch, o.Base = a.DispatchID, a.Epoch, d.Input.Base
			if d.Completed != nil {
				o.DeliveryCommit = d.Completed.DeliveryCommit
			}
		}
		r.Members[id] = o
	}
	_, err = ReconcileCoordinator(context.Background(), w.root, r, verify)
	var blocked *CoordinatorBlockedError
	if errors.As(err, &blocked) {
		return nil
	}
	return err
}

func modelSummary(err error) string {
	if err == nil {
		return "ok"
	}
	text := err.Error()
	if len(text) > 160 {
		text = text[:160]
	}
	return text
}

func modelTodoCard(t *testing.T, root, slug, group string) Snapshot {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	text, err := setMetadata(strings.ReplaceAll(readyText(s), "<FILL_IN>", "fixture"), FieldTaskGroup, group)
	testassert.NoErr(t, err)

	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: model-test", 1)
	updateSnapshot(t, root, s, text)
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "todo")))

	return transactionSnapshot(t, root, s.Entry.TaskID)
}

func modelInitial(t *testing.T, group bool, count int) *modelWorld {
	t.Helper()
	root := memBoard(t)
	w := &modelWorld{root: root, group: group}
	name := ""
	if group {
		name = coordinatorGroup
	}
	ids := []string{}
	for i := range count {
		label := string(rune('A' + i))
		s := modelTodoCard(t, root, "model-"+strings.ToLower(label), name)
		w.members = append(w.members, &modelMember{id: s.Entry.TaskID, label: label})
		ids = append(ids, s.Entry.TaskID)
	}
	if group {
		coordinatorClaim(t, root, ids...)
		testassert.NoErr(t, w.reconcile())
	}
	return w
}

func modelDispatchWindow() (time.Time, time.Time) {
	now := time.Now().UTC()
	return now, now.Add(24 * time.Hour)
}

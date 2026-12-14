package board

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

// writeLegacyAttempt writes a schema 1 start attempt the way the old binary did.
func writeLegacyAttempt(root string, s Snapshot, id, status string, finished uint64) error {
	cycle, owner, session := planCycle(s), MetadataFrom(s.Text, FieldOwner), MetadataFrom(s.Text, FieldSession)
	type attempt struct {
		ID               string `json:"id"`
		TaskID           string `json:"task_id"`
		PreviousID       string `json:"previous_id,omitempty"`
		Cycle            string `json:"cycle"`
		Owner            string `json:"owner"`
		Session          string `json:"session"`
		Revision         uint64 `json:"revision"`
		Status           string `json:"status"`
		FinishedRevision uint64 `json:"finished_revision,omitempty"`
	}
	dir := control(root, "groups", taskStartGroup, s.Entry.TaskID)
	if err := os.MkdirAll(filepath.Join(dir, id), 0o700); err != nil {
		return err
	}
	pending := attempt{ID: id, TaskID: s.Entry.TaskID, Cycle: cycle, Owner: owner, Session: session, Revision: s.Revision, Status: "pending"}
	result := pending
	result.Status, result.FinishedRevision = status, finished
	files := []struct {
		path  string
		value attempt
	}{{filepath.Join(dir, id, "pending.json"), pending}, {filepath.Join(dir, "current.json"), result}}
	if status != "pending" {
		files = append(files, struct {
			path  string
			value attempt
		}{filepath.Join(dir, id, "result.json"), result})
	}
	for _, file := range files {
		if err := os.WriteFile(file.path, []byte(reviewJSON(file.value)), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func legacyAttempt(t *testing.T, root string, s Snapshot, id, status string, finished uint64) {
	t.Helper()
	testassert.NoErr(t, writeLegacyAttempt(root, s, id, status, finished))
}

// writeLegacyTakeover writes what a takeover of the old binary left: new facts on
// the card, no record of them, and the start attempt as it was.
func writeLegacyTakeover(root string, s Snapshot, owner, session, window string) error {
	text, err := setMetadata(s.Text, FieldOwner, owner)
	if err == nil {
		text, err = setMetadata(text, FieldSession, session)
	}
	if err == nil {
		text, err = setMetadata(text, FieldWindow, window)
	}
	if err != nil {
		return err
	}
	return WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}}, func(tx *Transaction) error {
		return tx.Put(s.Entry.TaskID, "spec.md", text)
	})
}

// fixtureClaim gives a card the metadata an old binary's start left, with no ledger.
func legacyStartedCard(t *testing.T, root, slug string) Snapshot {
	t.Helper()
	s := coordinatorTodo(t, root, slug)
	text, err := moveMetadata(s.Text, "todo", "working", MoveOptions{Owner: "codex"})
	if err == nil {
		text, err = setMetadata(text, FieldSession, "codex old")
	}
	testassert.NoErr(t, err)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if e := tx.Put(s.Entry.TaskID, "spec.md", text); e != nil {
			return e
		}
		return tx.Relocate(s.Entry.TaskID, "working")
	}))
	return transactionSnapshot(t, root, s.Entry.TaskID)
}

func TestLegacyCardReadsThroughASynthesizedChain(t *testing.T) {
	root := tempBoard(t)
	s := legacyStartedCard(t, root, "legacy-running")
	id := s.Entry.TaskID
	legacyAttempt(t, root, s, "old-attempt", "succeeded", s.Revision)
	before, err := os.ReadFile(s.Entry.Document)
	testassert.NoErr(t, err)
	l := ledgerOf(t, root, id)
	testassert.False(t, l.synthesized == 0 || l.synthesized != len(l.chain) || l.current.Status != ExecutionRunning || l.current.Kind != ExecutionStart || l.current.Session != "codex old", "view %+v %+v", l, l.current)
	c := coordinatorClaim(t, root, id)
	if c = coordinatorReconcile(t, root, c); c.Members[id].AwaitingStart || c.Members[id].Cycle != planCycle(s) {
		t.Fatalf("mirror %+v", c.Members[id])
	}
	after, err := os.ReadFile(s.Entry.Document)
	if err != nil || string(after) != string(before) {
		t.Fatal("reading a legacy card changed its bytes", err)
	}
	if _, err = os.Stat(filepath.Join(control(root, "groups", taskStartGroup, id), "transitions")); !os.IsNotExist(err) {
		t.Fatal("the synthesized chain was written back", err)
	}
}

func TestLegacyManualClaimReadsAsSelfClaimed(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "legacy-claim")
	text, err := moveMetadata(s.Text, "todo", "working", MoveOptions{Owner: "codex"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if e := tx.Put(s.Entry.TaskID, "spec.md", text); e != nil {
			return e
		}
		return tx.Relocate(s.Entry.TaskID, "working")
	}))
	if cur := ledgerOf(t, root, s.Entry.TaskID).current; cur == nil || !cur.SelfClaimed() || cur.Status != ExecutionRunning {
		t.Fatalf("record %+v", cur)
	}
}

// The first write on a legacy card turns its synthesized record into a stored one.
func TestFirstWriteStoresASynthesizedRecord(t *testing.T) {
	root := tempBoard(t)
	s := legacyStartedCard(t, root, "legacy-first-write")
	id := s.Entry.TaskID
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)))
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, s.Entry, "foreground", "")))
	l := ledgerOf(t, root, id)
	if l.current == nil || l.current.Window != "foreground" || l.chain[len(l.chain)-1].Kind != TransitionWindowUpdate || l.chain[len(l.chain)-1].Seq != uint64(l.synthesized)+1 {
		t.Fatalf("view %+v %v", l.current, chainKinds(l))
	}
	testassert.NoErr(t, l.assertCard(transactionSnapshot(t, root, id)))
}

// A legacy card stuck in pending opens to a takeover, and the first stored link
// continues the synthesized prefix.
func TestLegacyPendingAcceptsATakeover(t *testing.T) {
	root := tempBoard(t)
	s := legacyStartedCard(t, root, "legacy-pending")
	id := s.Entry.TaskID
	legacyAttempt(t, root, s, "stuck-attempt", "pending", 0)
	s = transactionSnapshot(t, root, id)
	c := coordinatorClaim(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)))
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next", Decision: "user"})))
	testassert.NoErr(t, ConfirmTaskStart(root, s.Entry))
	l := ledgerOf(t, root, id)
	if l.synthesized == 0 || len(l.chain) != l.synthesized+2 || l.chain[l.synthesized].Kind != TransitionHandoff {
		t.Fatalf("chain %v at %d", chainKinds(l), l.synthesized)
	}
	if c = coordinatorReconcile(t, root, c); c.Members[id].AwaitingStart {
		t.Fatalf("mirror %+v", c.Members[id])
	}
}

// A schema 1 checkpoint has no chain position, so its facts select one, and the
// first published reconcile upgrades it.
func TestSchemaOneCheckpointFindsItsPositionByFacts(t *testing.T) {
	root := tempBoard(t)
	s := legacyStartedCard(t, root, "legacy-mirror")
	id := s.Entry.TaskID
	legacyAttempt(t, root, s, "old-attempt", "succeeded", s.Revision)
	c := coordinatorClaim(t, root, id)
	testassert.NotEq(t, c.Members[id].TransitionSeq, 0, "claim recorded no position")
	old := c
	m := old.Members[id]
	m.TransitionSeq, m.DispatchSeq = 0, 0
	old.Members = map[string]CoordinatorMember{id: m}
	old.Schema = 1
	old.Revision++
	testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{old.GroupID}}, func(tx *Transaction) error {
		return putCheckpoint(tx, &old)
	}))
	loaded, err := ReadCoordinatorCheckpoint(root, old.GroupID)
	if err != nil || loaded.Schema != 1 {
		t.Fatal("a schema 1 checkpoint stopped loading", err)
	}
	next := coordinatorReconcile(t, root, loaded)
	testassert.False(t, next.Schema != checkpointSchema || next.Members[id].TransitionSeq == 0, "checkpoint %+v", next)
	// A cycle nothing on the chain reaches fails with the existing refusal.
	m = next.Members[id]
	m.TransitionSeq, m.Cycle = 0, ReviewDigest([]byte("unknown"))
	testassert.Err(t, testassert.ErrOf(coordinatorChainPosition(ledgerOf(t, root, id), m)), "an unmatched mirror found a position")
}

// writeOldReclaim writes what kander move <id> working --owner <agent> of 1.0.0 left
// on a review card no release preceded: the old move metadata (which kept SESSION and
// WINDOW), no handoff, no ledger link.
func writeOldReclaim(root string, s Snapshot, owner string) error {
	text, err := setMetadata(s.Text, FieldOwner, owner)
	if err != nil {
		return err
	}
	text, err = setMetadata(text, FieldStartedAt, nowStamp())
	if err != nil {
		return err
	}
	text, err = NewClaimMetadata(text)
	if err != nil {
		return err
	}
	return WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if e := tx.Put(s.Entry.TaskID, "spec.md", text); e != nil {
			return e
		}
		return tx.Relocate(s.Entry.TaskID, "working")
	})
}

// legacyReviewCard is a card 1.0.0 started that its executor moved to review.
func legacyReviewCard(t *testing.T, root, slug string) Snapshot {
	t.Helper()
	id := legacyRunningCard(t, root, slug).Entry.TaskID
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		return tx.Relocate(id, "review")
	}))
	return transactionSnapshot(t, root, id)
}

func oldReclaim(t *testing.T, root string, s Snapshot, owner string) Snapshot {
	t.Helper()
	testassert.NoErr(t, writeOldReclaim(root, s, owner))
	return transactionSnapshot(t, root, s.Entry.TaskID)
}

// oldReclaimOwners holds both forms: --owner names a new agent, or the same one.
var oldReclaimOwners = map[string]string{"owner changes": "claude", "owner stays": "codex"}

func forOldReclaimOwners(t *testing.T, run func(t *testing.T, owner string)) {
	for name, owner := range oldReclaimOwners {
		t.Run(name, func(t *testing.T) { run(t, owner) })
	}
}

func TestOldReclaimFixtureHasTheShapeOfTheOldBinary(t *testing.T) {
	root := tempBoard(t)
	before := legacyReviewCard(t, root, "old-shape")
	after := oldReclaim(t, root, before, "claude")
	testassert.False(t, after.Entry.State != "working" || MetadataFrom(after.Text, FieldOwner) != "claude" || MetadataFrom(after.Text, FieldStartedAt) == "", "card %s\n%s", after.Entry.State, after.Text)
	testassert.False(t, MetadataFrom(after.Text, FieldSession) != MetadataFrom(before.Text, FieldSession) || MetadataFrom(after.Text, FieldWindow) != MetadataFrom(before.Text, FieldWindow), "the reclaim changed SESSION or WINDOW")
	if got, want := claimLines(after.Text), claimLines(before.Text)+1; got != want {
		t.Fatalf("claim lines %d, want %d", got, want)
	}
	testassert.NotContains(t, modelSection(after.Text, "LIFECYCLE_DECISION"), `"kind":"reclaim"`, "the old binary wrote no handoff here")
	testassert.NotEq(t, planCycle(after), planCycle(before), "the reclaim kept the cycle")
}

func TestOldReclaimReadsAsAReclaimOfTheCardCycle(t *testing.T) {
	forOldReclaimOwners(t, func(t *testing.T, owner string) {
		root := tempBoard(t)
		s := oldReclaim(t, root, legacyReviewCard(t, root, "old-read"), owner)
		id := s.Entry.TaskID
		before, err := os.ReadFile(s.Entry.Document)
		testassert.NoErr(t, err)
		r := requireRecordMatchesCard(t, root, id)
		testassert.False(t, r.Cycle != planCycle(s) || r.Kind != ExecutionReclaim || !r.SelfClaimed() || r.Status != ExecutionRunning || r.PreviousID != legacyAttemptID || r.Session != "codex old", "record %+v", r)
		l := ledgerOf(t, root, id)
		if got := strings.Join(chainKinds(l), " "); got != "start confirm reclaim" || l.synthesized != len(l.chain) {
			t.Fatalf("chain %s at %d", got, l.synthesized)
		}
		if tail, _ := l.tail(); !tail.Unrecorded || tail.ToRecord != r.ID || tail.ToCycle != planCycle(s) {
			t.Fatalf("link %+v", tail)
		}
		testassert.NoErr(t, l.assertCard(s))
		after, err := os.ReadFile(s.Entry.Document)
		if err != nil || string(after) != string(before) {
			t.Fatal("reading the card changed its bytes", err)
		}
		if _, err = os.Stat(filepath.Join(control(root, "groups", taskStartGroup, id), "transitions")); !os.IsNotExist(err) {
			t.Fatal("the synthesized chain was written back", err)
		}
	})
}

func TestOldReclaimPassesReconcileWithItsMark(t *testing.T) {
	forOldReclaimOwners(t, func(t *testing.T, owner string) {
		root := tempBoard(t)
		before := legacyReviewCard(t, root, "old-reconcile")
		id := before.Entry.TaskID
		c := coordinatorReconcile(t, root, coordinatorClaim(t, root, id))
		after := oldReclaim(t, root, before, owner)
		m := coordinatorReconcile(t, root, c).Members[id]
		want := []CoordinatorUnrecordedReclaim{{FromCycle: planCycle(before), ToCycle: planCycle(after), Record: ledgerOf(t, root, id).current.ID}}
		testassert.False(t, m.Blocked != nil || m.Cycle != planCycle(after) || len(m.Handoffs) != 0 || !reflect.DeepEqual(m.UnrecordedReclaims, want), "mirror %+v", m)
		stored, err := ReadCoordinatorCheckpoint(root, coordinatorGroup)
		if err != nil || !reflect.DeepEqual(stored.Members[id].UnrecordedReclaims, want) {
			t.Fatalf("checkpoint %+v %v", stored.Members[id], err)
		}
		// A claim after the reclaim sees the mark as well.
		other, err := ClaimCoordinator(t.Context(), root, CoordinatorClaim{GroupID: coordinatorGroup, Owner: "next", Token: "session-next", ExpectedRevision: stored.Revision, ExpectedEpoch: stored.Authority.Epoch, Basis: "takeover", Members: []string{id}})
		testassert.NoErr(t, err)
		if got := coordinatorReconcile(t, root, other).Members[id]; !reflect.DeepEqual(got.UnrecordedReclaims, want) {
			t.Fatalf("mirror %+v", got)
		}
	})
}

// A schema 1 checkpoint has no chain position: the old cycle selects one.
func TestOldReclaimPassesASchemaOneCheckpoint(t *testing.T) {
	root := tempBoard(t)
	s := legacyReviewCard(t, root, "old-schema-one")
	id := s.Entry.TaskID
	c := coordinatorClaim(t, root, id)
	testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{c.GroupID}}, func(tx *Transaction) error {
		m := c.Members[id]
		m.TransitionSeq, m.DispatchSeq = 0, 0
		c.Members, c.Schema = map[string]CoordinatorMember{id: m}, 1
		c.Revision++
		return putCheckpoint(tx, &c)
	}))
	after := oldReclaim(t, root, s, "claude")
	if m := coordinatorReconcile(t, root, c).Members[id]; m.Blocked != nil || m.Cycle != planCycle(after) || len(m.UnrecordedReclaims) != 1 {
		t.Fatalf("mirror %+v", m)
	}
}

func TestOldReclaimKeepsWorkingAfterTheFirstWrite(t *testing.T) {
	for _, first := range legacyFirstWrites {
		t.Run(first.name, func(t *testing.T) {
			forOldReclaimOwners(t, func(t *testing.T, owner string) {
				root := tempBoard(t)
				s := legacyReviewCard(t, root, "old-first")
				id := s.Entry.TaskID
				c := coordinatorClaim(t, root, id)
				oldReclaim(t, root, s, owner)
				originals := legacyOriginals(t, root, id)
				testassert.NoErr(t, first.write(t, root, bound(t, root, id)))
				r := requireRecordMatchesCard(t, root, id)
				testassert.Eq(t, r.Kind, ExecutionReclaim, "record %+v", r)
				l := ledgerOf(t, root, id)
				if l.synthesized != 3 || len(l.chain) != 4 || !l.chain[2].Unrecorded {
					t.Fatalf("chain %v at %d", chainKinds(l), l.synthesized)
				}
				c = coordinatorReconcile(t, root, c)
				if m := c.Members[id]; m.Blocked != nil || m.Cycle != r.Cycle || len(m.UnrecordedReclaims) != 1 {
					t.Fatalf("mirror %+v", m)
				}
				next := bound(t, root, id)
				testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, next.Entry, TakeoverInput{Owner: "grok", Session: "grok next", Decision: "user"})))
				testassert.NoErr(t, ConfirmTaskStart(root, next.Entry))
				if r = requireRecordMatchesCard(t, root, id); r.Owner != "grok" || r.Kind != ExecutionTakeover {
					t.Fatalf("record %+v", r)
				}
				if m := coordinatorReconcile(t, root, c).Members[id]; m.Blocked != nil {
					t.Fatalf("mirror %+v", m)
				}
				testassert.DeepEq(t, legacyOriginals(t, root, id), originals, "the attempt originals changed")
			})
		})
	}
}

// The takeover is the first write here, so it stores the first link after the prefix.
func TestOldReclaimTakesATakeoverAsItsFirstWrite(t *testing.T) {
	forOldReclaimOwners(t, func(t *testing.T, owner string) {
		root := tempBoard(t)
		s := legacyReviewCard(t, root, "old-takeover")
		id := s.Entry.TaskID
		c := coordinatorClaim(t, root, id)
		reclaimed := oldReclaim(t, root, s, owner)
		next := bound(t, root, id)
		testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, next.Entry, TakeoverInput{Owner: "grok", Session: "grok next", Decision: "user"})))
		testassert.NoErr(t, ConfirmTaskStart(root, next.Entry))
		l := ledgerOf(t, root, id)
		if got := strings.Join(chainKinds(l), " "); got != "start confirm reclaim handoff confirm" {
			t.Fatalf("chain %s", got)
		}
		if l.chain[l.synthesized].FromCycle != planCycle(reclaimed) || !l.chain[2].Unrecorded {
			t.Fatalf("handoff %+v", l.chain[l.synthesized])
		}
		if m := coordinatorReconcile(t, root, c).Members[id]; m.Blocked != nil || m.Cycle != planCycle(reclaimed) {
			t.Fatalf("mirror %+v", m)
		}
	})
}

// dispatchlessHandoff appends a reclaim record that binds no release, with its claim.
func dispatchlessHandoff(t *testing.T, root string, s Snapshot) Snapshot {
	t.Helper()
	text, err := NewClaimMetadata(s.Text)
	testassert.NoErr(t, err)
	h := lifecycleHandoff{Kind: "reclaim", OldCycle: planCycle(s), NewCycle: planCycle(Snapshot{Entry: s.Entry, Text: text}), Decision: "user", Owner: "pi", CardRevision: s.Revision + 1}
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}}, func(tx *Transaction) error {
		return tx.Put(s.Entry.TaskID, "spec.md", appendLifecycleRecord(text, "LIFECYCLE_DECISION", lifecycleJSON(h)))
	}))
	return transactionSnapshot(t, root, s.Entry.TaskID)
}

// A silent reclaim can sit on either side of a recorded one. The mirror crosses it
// in both orders, also on the replay of the handoffs it kept.
func TestOldReclaimBesideARecordedHandoff(t *testing.T) {
	toReview := func(t *testing.T, root string, s Snapshot) Snapshot {
		t.Helper()
		testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}, ExclusiveBoard: true}, func(tx *Transaction) error {
			return tx.Relocate(s.Entry.TaskID, "review")
		}))
		return transactionSnapshot(t, root, s.Entry.TaskID)
	}
	t.Run("silent first", func(t *testing.T) {
		root := tempBoard(t)
		s := legacyReviewCard(t, root, "silent-first")
		id := s.Entry.TaskID
		c := coordinatorClaim(t, root, id)
		dispatchlessHandoff(t, root, oldReclaim(t, root, s, "claude"))
		if got := strings.Join(chainKinds(ledgerOf(t, root, id)), " "); got != "start confirm reclaim reclaim" {
			t.Fatalf("chain %s", got)
		}
		c = coordinatorReconcile(t, root, c)
		if m := c.Members[id]; m.Blocked != nil || len(m.Handoffs) != 1 || len(m.UnrecordedReclaims) != 1 {
			t.Fatalf("mirror %+v", m)
		}
		if m := coordinatorReconcile(t, root, c).Members[id]; m.Blocked != nil {
			t.Fatalf("replay %+v", m)
		}
	})
	t.Run("silent last", func(t *testing.T) {
		root := tempBoard(t)
		s := legacyReviewCard(t, root, "silent-last")
		id := s.Entry.TaskID
		c := coordinatorClaim(t, root, id)
		s = dispatchlessHandoff(t, root, s)
		c = coordinatorReconcile(t, root, c)
		if m := c.Members[id]; m.Blocked != nil || len(m.Handoffs) != 1 || len(m.UnrecordedReclaims) != 0 {
			t.Fatalf("mirror %+v", m)
		}
		oldReclaim(t, root, toReview(t, root, s), "claude")
		c = coordinatorReconcile(t, root, c)
		if m := c.Members[id]; m.Blocked != nil || len(m.Handoffs) != 1 || len(m.UnrecordedReclaims) != 1 {
			t.Fatalf("mirror %+v", m)
		}
		if m := coordinatorReconcile(t, root, c).Members[id]; m.Blocked != nil {
			t.Fatalf("replay %+v", m)
		}
	})
}

// A link after the prefix proves nothing by itself: a stored cycle change needs a
// handoff, also on a legacy card.
func TestStoredCycleChangeStillNeedsAHandoff(t *testing.T) {
	root := tempBoard(t)
	s := legacyReviewCard(t, root, "stored-reclaim")
	id := s.Entry.TaskID
	c := coordinatorClaim(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "pi", Decision: "user"})))
	moved := transactionSnapshot(t, root, id)
	var lines []string
	for line := range strings.SplitSeq(moved.Text, "\n") {
		if !strings.Contains(line, `"kind":"reclaim"`) {
			lines = append(lines, line)
		}
	}
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		return tx.Put(id, "spec.md", strings.Join(lines, "\n"))
	}))
	l := ledgerOf(t, root, id)
	if len(l.unrecordedReclaims()) != 0 || l.chain[l.synthesized].Kind != TransitionReclaim {
		t.Fatalf("chain %v at %d", chainKinds(l), l.synthesized)
	}
	var blocked *CoordinatorBlockedError
	if _, err := ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, c), nil); !errors.As(err, &blocked) || !strings.Contains(err.Error(), "without lifecycle handoff") {
		t.Fatalf("err=%v", err)
	}
}

func TestOnlyThePrefixCanHoldAMark(t *testing.T) {
	l := executionLedger{chain: []ExecutionTransition{{Kind: TransitionReclaim, Unrecorded: true}, {Kind: TransitionReclaim, Unrecorded: true}}, synthesized: 1}
	if got := l.unrecordedReclaims(); len(got) != 1 {
		t.Fatalf("marks %+v", got)
	}
	data, err := json.Marshal(ExecutionTransition{Unrecorded: true})
	testassert.False(t, err != nil || strings.Contains(string(data), "nrecorded"), "the mark reached a stored link: %s %v", data, err)
}

// A cycle that changed with no second claim line is no reclaim: the card stays off
// its chain, and the mirror stays refused.
func TestCycleChangeWithoutAClaimStaysRefused(t *testing.T) {
	root := tempBoard(t)
	s := legacyReviewCard(t, root, "forged-start")
	id := s.Entry.TaskID
	c := coordinatorClaim(t, root, id)
	text, err := setMetadata(s.Text, FieldStartedAt, "2030-01-01 00:00")
	testassert.NoErr(t, err)
	testassert.NoErr(t, fixtureWrite(root, s.Entry, text))
	testassert.Eq(t, len(ledgerOf(t, root, id).unrecordedReclaims()), 0, "a forged time read as a reclaim")
	var blocked *CoordinatorBlockedError
	if _, err = ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, c), nil); !errors.As(err, &blocked) || !strings.Contains(err.Error(), "without lifecycle handoff") {
		t.Fatalf("err=%v", err)
	}
}

// The binding check stays as strict as it was: a stored record of another cycle
// fails, whichever way the card left that cycle.
func TestStartBindingStillRefusesAStoredRecordOfAnotherCycle(t *testing.T) {
	builds := map[string]func(*testing.T, string) string{
		"ledger card": func(t *testing.T, root string) string {
			moved := startedCard(t, root, "stored-ledger")
			testassert.NoErr(t, ConfirmTaskStart(root, moved))
			return moved.TaskID
		},
		"legacy card after its first write": func(t *testing.T, root string) string {
			id := legacyRunningCard(t, root, "stored-legacy").Entry.TaskID
			testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, bound(t, root, id).Entry, "tmux:drifted", "")))
			return id
		},
	}
	for name, build := range builds {
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			id := build(t, root)
			staleReclaim(t, root, id)
			s := transactionSnapshot(t, root, id)
			testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)))
			testassert.ErrContains(t, testassert.ErrOf(RecordExecutionWindow(root, s.Entry, "tmux:next", "")), "start success binding")
			testassert.False(t, slices.ContainsFunc(ledgerOf(t, root, id).chain, func(l ExecutionTransition) bool { return l.Unrecorded }), "a cycle change after a stored link got a mark")
		})
	}
}

func cursorRecord(t *testing.T, root, id string) ExecutionRecord {
	t.Helper()
	r, ok, err := CurrentExecution(root, id)
	testassert.False(t, err != nil || !ok, "record %+v %v %v", r, ok, err)
	return r
}

func TestStandingIgnoresTheLaunchersOwnWrites(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "own-writes")
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, moved, "tmux:a:b:c", "")))
	standing, err := ReadExecutionStanding(root, moved)
	testassert.False(t, err != nil || standing != (ExecutionStanding{}), "standing %+v err=%v", standing, err)
}

// A successful entrance moves the cursor to the latest revision. The executor's
// earlier write must stay evidence after that.
func TestStandingKeepsEvidenceAcrossAnEntrance(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "kept-evidence")
	s := transactionSnapshot(t, root, moved.TaskID)
	updateSnapshot(t, root, s, s.Text+"\nexecutor record\n")
	standing, err := ReadExecutionStanding(root, moved)
	testassert.False(t, err != nil || !standing.Evidence, "before the write: %+v err=%v", standing, err)
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, moved, "tmux:a:b:c", "")))
	if standing, err = ReadExecutionStanding(root, moved); err != nil || !standing.Evidence {
		t.Fatalf("after the write: %+v err=%v", standing, err)
	}
}

func TestStandingSeesAColumnChange(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "column-evidence")
	s := transactionSnapshot(t, root, moved.TaskID)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "review")))
	standing, err := ReadExecutionStanding(root, moved)
	testassert.False(t, err != nil || !standing.Evidence, "standing %+v err=%v", standing, err)
}

func TestUnresolveKeepsCycleAndRecordsTheAddress(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "unresolve")
	id := moved.TaskID
	before := transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(UnresolveExecution(root, moved, "tmux:a:b:c", "late failure")))
	after := transactionSnapshot(t, root, id)
	r := cursorRecord(t, root, id)
	testassert.False(t, r.Status != ExecutionUnresolved || r.Failure != "late failure" || r.Window != "tmux:a:b:c" || r.Cycle != planCycle(before), "record %+v", r)
	testassert.False(t, planCycle(after) != planCycle(before) || MetadataFrom(after.Text, FieldWindow) != "tmux:a:b:c" || after.Entry.State != "working", "card %s", after.Text)
	l := ledgerOf(t, root, id)
	if tail, _ := l.tail(); tail.Kind != TransitionUnresolve || tail.FromStatus != ExecutionPending || tail.ToCycle != tail.FromCycle {
		t.Fatalf("tail %+v", tail)
	}
	testassert.NoErr(t, l.assertCard(after))
}

func TestUnresolveAcceptsOnlyTheLauncher(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "unresolve-writer")
	id := moved.TaskID
	stranger := bound(t, root, id)
	testassert.Err(t, testassert.ErrOf(UnresolveExecution(root, stranger.Entry, "", "forged")), "a writer that is not the launcher wrote unresolved")
	stale := moved
	version := &Version{revision: moved.Version.revision - 1, fence: moved.Version.fence}
	stale.Version = version
	testassert.Err(t, testassert.ErrOf(UnresolveExecution(root, stale, "", "stale")), "a cursor behind the attempt wrote unresolved")
	testassert.Err(t, testassert.ErrOf(UnresolveExecution(root, moved, "", " ")), "unresolved without a reason")
	testassert.NoErr(t, ConfirmTaskStart(root, moved))
	testassert.Err(t, testassert.ErrOf(UnresolveExecution(root, moved, "", "too late")), "a running record became unresolved")
}

// A card that already left the two columns keeps its text; the record ends anyway.
func TestUnresolveLeavesAFinishedCardUnchanged(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "unresolve-finished")
	id := moved.TaskID
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "trash", MoveOptions{Result: "trashed", Reason: "gone", Decision: "user"})))
	before := transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(UnresolveExecution(root, moved, "tmux:a:b:c", "late failure")))
	if after := transactionSnapshot(t, root, id); after.Revision != before.Revision {
		t.Fatalf("card changed: %s", after.Text)
	}
}

func TestAdoptEndsAnUnfinishedStart(t *testing.T) {
	for _, status := range []string{ExecutionPending, ExecutionUnresolved} {
		t.Run(status, func(t *testing.T) {
			root := tempBoard(t)
			moved := startedCard(t, root, "adopt")
			id := moved.TaskID
			if status == ExecutionUnresolved {
				testassert.NoErr(t, testassert.ErrOf(UnresolveExecution(root, moved, "", "late failure")))
			}
			before := transactionSnapshot(t, root, id)
			testassert.NoErr(t, testassert.ErrOf(AdoptExecution(root, bound(t, root, id), "user")))
			r := cursorRecord(t, root, id)
			testassert.False(t, r.Status != ExecutionRunning || r.Failure != "", "record %+v", r)
			if after := transactionSnapshot(t, root, id); after.Revision != before.Revision {
				t.Fatal("adoption changed the card")
			}
			tail, _ := ledgerOf(t, root, id).tail()
			testassert.False(t, tail.Kind != TransitionAdopt || tail.Decision != "user" || tail.FromStatus != status || tail.ToRecord != r.ID || tail.CardRevision != before.Revision, "tail %+v", tail)
		})
	}
}

func TestAdoptRefuses(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "adopt-refused")
	id := moved.TaskID
	var e *Error
	if _, err := AdoptExecution(root, bound(t, root, id), " "); !errors.As(err, &e) || e.Code != "board.adopt_decision_required" {
		t.Fatalf("err=%v", err)
	}
	testassert.NoErr(t, ConfirmTaskStart(root, moved))
	if _, err := AdoptExecution(root, bound(t, root, id), "user"); !errors.As(err, &e) || e.Code != "board.adopt_needs_unfinished_start" {
		t.Fatalf("running: %v", err)
	}
}

// A cursor bound before a handoff cannot adopt what the handoff replaced.
func TestAdoptIsFencedToTheObservedRecord(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "adopt-fenced")
	id := moved.TaskID
	observed := bound(t, root, id)
	taker := bound(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, taker.Entry, TakeoverInput{Owner: "claude", Session: "claude next", Decision: "user"})))
	testassert.Err(t, testassert.ErrOf(AdoptExecution(root, observed, "user")), "a stale observation adopted the new attempt")
}

func TestTakeoverOfAnUnfinishedStartNeedsADecision(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "takeover-decision")
	id := moved.TaskID
	testassert.NoErr(t, testassert.ErrOf(UnresolveExecution(root, moved, "", "late failure")))
	s := bound(t, root, id)
	var e *Error
	if _, err := BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next"}); !errors.As(err, &e) || e.Code != "board.takeover_decision_required" {
		t.Fatalf("err=%v", err)
	}
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next", Decision: "user"})))
	tail, _ := ledgerOf(t, root, id).tail()
	testassert.False(t, tail.Kind != TransitionHandoff || tail.FromStatus != ExecutionUnresolved || tail.Decision != "user", "tail %+v", tail)
	testassert.NoErr(t, // The new attempt ran, so a takeover of it needs no decision.
		ConfirmTaskStart(root, s.Entry))
	next := bound(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, next.Entry, TakeoverInput{Owner: "codex", Session: "codex again"})))
}

// A failed takeover restores the unresolved record it replaced, with its reason.
func TestRollbackRestoresTheUnresolvedRecord(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "restore-unresolved")
	id := moved.TaskID
	testassert.NoErr(t, testassert.ErrOf(UnresolveExecution(root, moved, "", "late failure")))
	s := bound(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next", Decision: "user"})))
	testassert.NoErr(t, RollbackDocument(root, s.Entry, s.Text, "working"))
	if r := cursorRecord(t, root, id); r.Status != ExecutionUnresolved || r.Failure != "late failure" || r.Kind != ExecutionStart {
		t.Fatalf("record %+v", r)
	}
}

func TestSupersededLauncherStepsAside(t *testing.T) {
	overtake := map[string]func(t *testing.T, root, id string){
		"handoff": func(t *testing.T, root, id string) {
			s := bound(t, root, id)
			testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next", Decision: "user"})))
		},
		"adoption": func(t *testing.T, root, id string) {
			testassert.NoErr(t, testassert.ErrOf(AdoptExecution(root, bound(t, root, id), "user")))
		},
		"reclaim": func(t *testing.T, root, id string) {
			s := transactionSnapshot(t, root, id)
			moved, err := MoveEntry(s.Entry, root, "review")
			testassert.NoErr(t, err)
			s = transactionSnapshot(t, root, moved.TaskID)
			testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "claude", Decision: "user"})))
		},
	}
	for name, run := range overtake {
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			moved := startedCard(t, root, "superseded")
			id := moved.TaskID
			run(t, root, id)
			before := cursorRecord(t, root, id)
			standing, err := ReadExecutionStanding(root, moved)
			testassert.False(t, err != nil || !standing.Superseded, "standing %+v err=%v", standing, err)
			testassert.ErrIs(t, ConfirmTaskStart(root, moved), ErrExecutionSuperseded, "confirm")
			testassert.ErrIs(t, testassert.ErrOf(UnresolveExecution(root, moved, "", "late failure")), ErrExecutionSuperseded, "unresolve")
			if after := cursorRecord(t, root, id); after.ID != before.ID || after.Status != before.Status {
				t.Fatalf("record changed: %+v", after)
			}
		})
	}
}

func TestDispatchWaitsForAnUnfinishedStart(t *testing.T) {
	for _, status := range []string{ExecutionPending, ExecutionUnresolved} {
		t.Run(status, func(t *testing.T) {
			root := tempBoard(t)
			moved := startedCard(t, root, "dispatch-unfinished")
			id := moved.TaskID
			if status == ExecutionUnresolved {
				testassert.NoErr(t, testassert.ErrOf(UnresolveExecution(root, moved, "", "late failure")))
			}
			in := dispatchInput(transactionSnapshot(t, root, id), "dispatch-unfinished")
			var e *Error
			if _, err := PrepareDispatch(root, in); !errors.As(err, &e) || e.Code != "board.dispatch_start_unfinished" {
				t.Fatalf("err=%v", err)
			}
			testassert.NoErr(t, testassert.ErrOf(AdoptExecution(root, bound(t, root, id), "user")))
			prepareTestDispatch(t, root, in)
		})
	}
}

// A schema 1 start stuck in pending opens to an adoption. The first stored link
// continues the synthesized prefix.
func TestLegacyPendingAcceptsAnAdoption(t *testing.T) {
	root := tempBoard(t)
	s := legacyStartedCard(t, root, "legacy-adopt")
	id := s.Entry.TaskID
	legacyAttempt(t, root, s, "stuck-attempt", "pending", 0)
	s = transactionSnapshot(t, root, id)
	c := coordinatorClaim(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)))
	testassert.NoErr(t, testassert.ErrOf(AdoptExecution(root, s, "user")))
	if r := cursorRecord(t, root, id); r.Status != ExecutionRunning {
		t.Fatalf("record %+v", r)
	}
	if c = coordinatorReconcile(t, root, c); c.Members[id].AwaitingStart {
		t.Fatalf("mirror %+v", c.Members[id])
	}
}

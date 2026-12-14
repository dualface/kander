package board

import (
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/reviewdisposition"
	"github.com/dualface/kander/v2/internal/statemachine/reviewfindings"
	"github.com/dualface/kander/v2/internal/testassert"
)

// pairStateOf is the kernel state of one finding and card as the ledger and the
// closure record hold them.
func pairStateOf(t *testing.T, root, runID, findingID, taskID string) reviewdisposition.State {
	t.Helper()
	run, err := ReadReviewRun(root, runID)
	testassert.NoErr(t, err)
	var st reviewdisposition.State
	err = WithTransaction(root, reviewScope(run.TaskIDs, true), func(tx *Transaction) error {
		var ledger dispositionLedger
		exists, err := readReviewJSON(tx, ledgerName(runID), &ledger)
		if err != nil {
			return err
		}
		if st.Closed, err = reviewBatchClosed(tx, run); err != nil {
			return err
		}
		if !exists {
			return nil
		}
		st.Assigned = containsID(ledger.Assignment.Items[findingID], taskID)
		for _, d := range ledger.Records {
			st.Chain = st.Chain || d.FindingID == findingID && d.TaskID == taskID
		}
		return nil
	})
	testassert.NoErr(t, err)
	return st
}

// ledgerRecords is the number of records the ledger of the run holds.
func ledgerRecords(t *testing.T, root, runID string) int {
	t.Helper()
	run, err := ReadReviewRun(root, runID)
	testassert.NoErr(t, err)
	var n int
	err = WithTransaction(root, reviewScope(run.TaskIDs, true), func(tx *Transaction) error {
		var ledger dispositionLedger
		if _, err := readReviewJSON(tx, ledgerName(runID), &ledger); err != nil {
			return err
		}
		n = len(ledger.Records)
		return nil
	})
	testassert.NoErr(t, err)
	return n
}

// The invariant of formal/KanderFormal/Proofs/ReviewDisposition.lean: a pair has
// records only when it is assigned.
func pairInvariant(t *testing.T, st reviewdisposition.State) {
	t.Helper()
	testassert.False(t, st.Chain && !st.Assigned, "a record without an assignment: %+v", st)
}

// submitFacts is the kernel event of an author record with every fact holding but
// the ones the caller changes.
func submitFacts(status reviewdisposition.Status, gate, security bool, dup reviewdisposition.Dup, ref reviewdisposition.Ref) reviewdisposition.Submit {
	return reviewdisposition.Submit{Status: status, Dup: dup, Ref: ref, Gate: gate, Security: security, Expect: true, Exec: true, Full: true,
		Current: true, Ledger: true, Available: true, Shape: true, AuthorOk: true, FieldsOk: true, Bound: true, EvidenceOk: true, WaiverOk: true}
}

func withdrawFacts(dup reviewdisposition.Dup, ref reviewdisposition.Ref) reviewdisposition.Withdraw {
	return reviewdisposition.Withdraw{Dup: dup, Ref: ref, Expect: true, Declared: true, Excluded: true, Named: true, Ledger: true,
		Available: true, Shape: true, AuthorOk: true, FieldsOk: true, Bound: true, EvidenceOk: true, WaiverOk: true}
}

// refinePair runs action, which must succeed, and asserts that the pair projects to
// the kernel step of its projection from before.
func refinePair(t *testing.T, root, runID, finding, task string, event reviewdisposition.Event, action func() error) {
	t.Helper()
	before := pairStateOf(t, root, runID, finding, task)
	pairInvariant(t, before)
	testassert.NoErr(t, action())
	want, ok := stepPair(before, event)
	testassert.True(t, ok, "the kernel refuses %+v on %+v", event, before)
	after := pairStateOf(t, root, runID, finding, task)
	pairInvariant(t, after)
	testassert.Eq(t, after, want, "projection after %+v, kernel step %+v", after, want)
}

// refusePair runs action, which must fail with a message that contains want, and
// asserts that the kernel refuses the event, the pair is unchanged, and the ledger
// holds the same number of records.
func refusePair(t *testing.T, root, runID, finding, task string, event reviewdisposition.Event, want string, action func() error) {
	t.Helper()
	before, records := pairStateOf(t, root, runID, finding, task), ledgerRecords(t, root, runID)
	err := action()
	testassert.ErrContains(t, err, want, "want an error with %q", want)
	if next, ok := stepPair(before, event); ok || next != before {
		t.Fatalf("the kernel accepts %+v on %+v", event, before)
	}
	if after := pairStateOf(t, root, runID, finding, task); after != before || ledgerRecords(t, root, runID) != records {
		t.Fatalf("a refused entrance changed the pair: %+v -> %+v", before, after)
	}
}

type recordFixture struct {
	root    string
	run     ReviewRun
	a, b, c string
	gate    ReviewFinding
	nonGate ReviewFinding
}

// recordOf is an author record of the fixture's run by card id.
func (f recordFixture) recordOf(record, id string, finding ReviewFinding, status string) ReviewDisposition {
	return ReviewDisposition{RecordID: record, RunID: f.run.RunID, FindingID: finding.ID, BatchID: f.run.BatchID, TaskID: id, Author: "codex",
		ReportHash: f.run.Hashes["report.md"], Original: finding.Text, Status: status, Basis: "verified against the original commit and tests"}
}

func (f recordFixture) submit(t *testing.T, d ReviewDisposition) error {
	t.Helper()
	return SubmitReviewDisposition(f.root, d, transactionSnapshot(t, f.root, d.TaskID).Revision)
}

// newRecordFixture is a run with a gate finding (shared by cards a, b, and c) and a
// finding below the gate (card a) whose assignment is not written yet.
func newRecordFixture(t *testing.T, role string) recordFixture {
	t.Helper()
	root := tempBoard(t)
	f := recordFixture{root: root, a: gateCard(t, root, "record-a"), b: gateCard(t, root, "record-b"), c: gateCard(t, root, "record-c")}
	f.gate = ReviewFinding{ID: "PM-01", Tier: "medium", Text: "gate finding", Evidence: "x.go:1"}
	f.nonGate = ReviewFinding{ID: "PM-02", Tier: "suggest", Text: "suggestion", Evidence: "x.go:2"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f.gate}
	findings.NonBlocking = []ReviewFinding{f.nonGate}
	ids := []string{f.a, f.b, f.c}
	requirements := archiveRequirements()
	if role == "Security" {
		requirements = noReviewRequirements()
		requirements["Security"] = "required"
	}
	gatePlan(t, root, ids, requirements)
	f.run = gateRun(t, root, archiveInput(ids, "records", role), findings)
	return f
}

func (f recordFixture) assign(t *testing.T) {
	t.Helper()
	assignGate(t, f.root, f.run, map[string][]string{f.gate.ID: {f.a, f.b, f.c}, f.nonGate.ID: {f.a}})
}

// The author records of a pair refine the disposition kernel: a run without an
// assignment and a card that was not assigned the finding take no record
// (theorems 3 and 5); the status rules of the tier and the waiver role refuse
// (theorem 5); a record names the last record of its chain, an identical record is
// replayed without change, and a different record with a stored identifier
// conflicts (theorem 6).
func TestAuthorRecordsRefineDispositionKernel(t *testing.T) {
	f := newRecordFixture(t, "PMQA")
	one := f.recordOf("one", f.a, f.gate, "rejected")
	noLedger := submitFacts(reviewdisposition.StatusRejected, true, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty)
	noLedger.Ledger = false
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.a, noLedger, "assignment required", func() error { return f.submit(t, one) })
	f.assign(t)
	unassigned := f.recordOf("elsewhere", f.b, f.nonGate, "rejected")
	refusePair(t, f.root, f.run.RunID, f.nonGate.ID, f.b, submitFacts(reviewdisposition.StatusRejected, false, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty),
		"not assigned finding", func() error { return f.submit(t, unassigned) })
	for name, c := range map[string]struct {
		record  ReviewDisposition
		finding ReviewFinding
		event   reviewdisposition.Submit
		want    string
	}{
		"gate deferred": {f.recordOf("deferred", f.a, f.gate, "deferred"), f.gate,
			submitFacts(reviewdisposition.StatusDeferred, true, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty), "must-fix cannot be deferred"},
		"non-gate confirmed": {f.recordOf("confirmed", f.a, f.nonGate, "confirmed"), f.nonGate,
			submitFacts(reviewdisposition.StatusConfirmed, false, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty), "non-blocking status"},
		"non-gate waived": {f.recordOf("waived", f.a, f.nonGate, "waived"), f.nonGate,
			submitFacts(reviewdisposition.StatusWaived, false, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty), "non-blocking status"},
		"status outside the set": {f.recordOf("delegated", f.a, f.gate, "delegated"), f.gate,
			submitFacts(reviewdisposition.StatusOther, true, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty), "disposition status"},
	} {
		t.Run(name, func(t *testing.T) {
			refusePair(t, f.root, f.run.RunID, c.finding.ID, f.a, c.event, c.want, func() error { return f.submit(t, c.record) })
		})
	}
	waiver := f.recordOf("waiver", f.a, f.gate, "waived")
	waiver.Waiver = &ReviewWaiver{Policy: "accepted-risk", Decision: "user decision"}
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.a, submitFacts(reviewdisposition.StatusWaived, true, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty),
		"waiver only for applicable security role", func() error { return f.submit(t, waiver) })
	// Theorem 6: the chain of the pair.
	first := submitFacts(reviewdisposition.StatusRejected, true, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty)
	refinePair(t, f.root, f.run.RunID, f.gate.ID, f.a, first, func() error { return f.submit(t, one) })
	replay := first
	replay.Dup = reviewdisposition.DupSame
	refinePair(t, f.root, f.run.RunID, f.gate.ID, f.a, replay, func() error { return f.submit(t, one) })
	changed := one
	changed.Basis = "a different basis than the stored record"
	conflict := first
	conflict.Dup = reviewdisposition.DupConflict
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.a, conflict, "immutable author record", func() error { return f.submit(t, changed) })
	two := f.recordOf("two", f.a, f.gate, "rejected")
	two.PreviousRecordID = "one"
	second := submitFacts(reviewdisposition.StatusRejected, true, false, reviewdisposition.DupNone, reviewdisposition.RefLast)
	refinePair(t, f.root, f.run.RunID, f.gate.ID, f.a, second, func() error { return f.submit(t, two) })
	stale := f.recordOf("three", f.a, f.gate, "rejected")
	stale.PreviousRecordID = "one"
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.a, submitFacts(reviewdisposition.StatusRejected, true, false, reviewdisposition.DupNone, reviewdisposition.RefOther),
		"predecessor CAS conflict", func() error { return f.submit(t, stale) })
	noPredecessor := f.recordOf("four", f.a, f.gate, "rejected")
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.a, submitFacts(reviewdisposition.StatusRejected, true, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty),
		"predecessor CAS conflict", func() error { return f.submit(t, noPredecessor) })
	wrongFirst := f.recordOf("five", f.b, f.gate, "rejected")
	wrongFirst.PreviousRecordID = "one"
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.b, submitFacts(reviewdisposition.StatusRejected, true, false, reviewdisposition.DupNone, reviewdisposition.RefOther),
		"predecessor CAS conflict", func() error { return f.submit(t, wrongFirst) })
	other := f.recordOf("other", f.b, f.gate, "rejected")
	refinePair(t, f.root, f.run.RunID, f.gate.ID, f.b, first, func() error { return f.submit(t, other) })
	// A record below the gate may be deferred, and a gate record may be fixed.
	deferred := f.recordOf("below", f.a, f.nonGate, "deferred")
	refinePair(t, f.root, f.run.RunID, f.nonGate.ID, f.a, submitFacts(reviewdisposition.StatusDeferred, false, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty),
		func() error { return f.submit(t, deferred) })
}

// A security role may waive a gate finding (theorem 5).
func TestSecurityRoleWaiverRefinesDispositionKernel(t *testing.T) {
	f := newRecordFixture(t, "Security")
	f.assign(t)
	waiver := f.recordOf("waiver", f.a, f.gate, "waived")
	waiver.Waiver = &ReviewWaiver{Policy: "accepted-risk", Decision: "user decision"}
	event := submitFacts(reviewdisposition.StatusWaived, true, true, reviewdisposition.DupNone, reviewdisposition.RefEmpty)
	refinePair(t, f.root, f.run.RunID, f.gate.ID, f.a, event, func() error { return f.submit(t, waiver) })
}

// The withdrawal of a finding needs the exclusion of its member (theorem 7), is
// replayed without change, and goes through the same chain as author records.
func TestWithdrawalRefinesDispositionKernel(t *testing.T) {
	f := newRecordFixture(t, "PMQA")
	f.assign(t)
	withdrawn := func(record string) ReviewDisposition {
		d := f.recordOf(record, f.c, f.gate, "withdrawn")
		d.Author = "coordinator"
		return d
	}
	live := withdrawn("withdrawn")
	live.Withdrawal = &ReviewWithdrawal{ExclusionID: "any", Decision: "decision-2"}
	notExcluded := withdrawFacts(reviewdisposition.DupNone, reviewdisposition.RefEmpty)
	notExcluded.Excluded = false
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.c, notExcluded, "excluded member", func() error { return f.submit(t, live) })
	// The status withdrawn is never an author record.
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.c, submitFacts(reviewdisposition.StatusWithdrawn, true, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty),
		"excluded member", func() error { return f.submit(t, live) })
	deadEndExit(t, f.root, f.c, "trash")
	exclusion, ok := deadEndExclusion(t, f.root, f.c)
	testassert.True(t, ok, "the exit wrote no exclusion")
	wrong := withdrawn("withdrawn")
	wrong.Withdrawal = &ReviewWithdrawal{ExclusionID: "wrong", Decision: "decision-2"}
	unnamed := withdrawFacts(reviewdisposition.DupNone, reviewdisposition.RefEmpty)
	unnamed.Named = false
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.c, unnamed, "must name the exclusion", func() error { return f.submit(t, wrong) })
	undeclared := withdrawn("withdrawn")
	undeclared.Withdrawal = nil
	declared := withdrawFacts(reviewdisposition.DupNone, reviewdisposition.RefEmpty)
	declared.Declared = false
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.c, declared, "withdrawn requires withdrawal", func() error { return f.submit(t, undeclared) })
	noDecision := withdrawn("withdrawn")
	noDecision.Withdrawal = &ReviewWithdrawal{ExclusionID: exclusion.ExclusionID, Decision: " "}
	blank := withdrawFacts(reviewdisposition.DupNone, reviewdisposition.RefEmpty)
	blank.Bound = false
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.c, blank, "withdrawn requires withdrawal", func() error { return f.submit(t, noDecision) })
	d := withdrawn("withdrawn")
	d.Withdrawal = &ReviewWithdrawal{ExclusionID: exclusion.ExclusionID, Decision: "decision-2"}
	refinePair(t, f.root, f.run.RunID, f.gate.ID, f.c, withdrawFacts(reviewdisposition.DupNone, reviewdisposition.RefEmpty), func() error { return f.submit(t, d) })
	replay := withdrawFacts(reviewdisposition.DupSame, reviewdisposition.RefEmpty)
	refinePair(t, f.root, f.run.RunID, f.gate.ID, f.c, replay, func() error { return f.submit(t, d) })
	again := withdrawn("withdrawn-again")
	again.Withdrawal = d.Withdrawal
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.c, withdrawFacts(reviewdisposition.DupNone, reviewdisposition.RefEmpty), "predecessor CAS conflict",
		func() error { return f.submit(t, again) })
}

// Once the batch is closed no author record is accepted (theorem 8), and a ledger
// that repeats a record identifier is refused when it is read (theorem 6).
func TestClosedBatchAndRepeatedRecordRefuseDispositions(t *testing.T) {
	f := newRecordFixture(t, "PMQA")
	f.assign(t)
	ids := []string{f.a, f.b, f.c}
	for i, id := range ids {
		refinePair(t, f.root, f.run.RunID, f.gate.ID, id, submitFacts(reviewdisposition.StatusRejected, true, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty),
			func() error { return f.submit(t, f.recordOf("record-"+string(rune('a'+i)), id, f.gate, "rejected")) })
	}
	last := f.recordOf("record-nongate", f.a, f.nonGate, "rejected")
	refinePair(t, f.root, f.run.RunID, f.nonGate.ID, f.a, submitFacts(reviewdisposition.StatusRejected, false, false, reviewdisposition.DupNone, reviewdisposition.RefEmpty),
		func() error { return f.submit(t, last) })
	// A ledger that holds a record identifier twice is refused by the read.
	run, err := ReadReviewRun(f.root, f.run.RunID)
	testassert.NoErr(t, err)
	var stored dispositionLedger
	read := func(tx *Transaction) error { _, err := readReviewJSON(tx, ledgerName(run.RunID), &stored); return err }
	testassert.NoErr(t, WithTransaction(f.root, reviewScope(run.TaskIDs, true), read))
	tampered := stored
	tampered.Records = append(append([]ReviewDisposition{}, stored.Records...), stored.Records[0])
	testassert.NoErr(t, WithTransaction(f.root, reviewScope(run.TaskIDs, false), func(tx *Transaction) error {
		return tx.PutGroup(reviewControlGroup, ledgerName(run.RunID), reviewJSON(tampered))
	}))
	testassert.ErrContains(t, testassert.ErrOf(PublishReviewDisposition(f.root, run.BatchID)), "author record lineage", "a repeated record identifier")
	repeated := submitFacts(reviewdisposition.StatusRejected, true, false, reviewdisposition.DupConflict, reviewdisposition.RefLast)
	if next, ok := stepPair(reviewdisposition.State{Assigned: true, Chain: true}, repeated); ok || next != (reviewdisposition.State{Assigned: true, Chain: true}) {
		t.Fatal("the kernel accepts a repeated record identifier")
	}
	testassert.NoErr(t, WithTransaction(f.root, reviewScope(run.TaskIDs, false), func(tx *Transaction) error {
		return tx.PutGroup(reviewControlGroup, ledgerName(run.RunID), reviewJSON(stored))
	}))
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, f.root, map[string]ReviewRoleConclusion{"PMQA": passRole(f.run)})))
	if st := pairStateOf(t, f.root, f.run.RunID, f.gate.ID, f.a); !st.Closed {
		t.Fatalf("closed batch: %+v", st)
	}
	revision := f.recordOf("revised", f.a, f.gate, "rejected")
	revision.PreviousRecordID = "record-a"
	closed := submitFacts(reviewdisposition.StatusRejected, true, false, reviewdisposition.DupNone, reviewdisposition.RefLast)
	refusePair(t, f.root, f.run.RunID, f.gate.ID, f.a, closed, "batch already closed", func() error { return f.submit(t, revision) })
	testassert.False(t, reflect.DeepEqual(stored, tampered), "the tampered ledger equals the stored one")
}

// findingsStateOf is the kernel state of one run as the persisted records hold
// it, read the way the entrances project it.
func findingsStateOf(t *testing.T, root, runID string) reviewfindings.State {
	t.Helper()
	run, err := ReadReviewRun(root, runID)
	testassert.NoErr(t, err)
	var st reviewfindings.State
	err = WithTransaction(root, reviewScope(run.TaskIDs, true), func(tx *Transaction) error {
		report, _, err := tx.ReadGroup(reviewControlGroup, "runs/"+runID+"/originals/report.md")
		if err != nil {
			return err
		}
		facts, _, _ := reportFindingsFacts(report)
		var m ReviewInterpretation
		var legacy LegacyFindingMap
		var ledger dispositionLedger
		if facts.interp, err = readReviewJSON(tx, interpretationName(runID), &m); err != nil {
			return err
		}
		if facts.legacy, err = readReviewJSON(tx, "runs/"+runID+"/legacy-map.json", &legacy); err != nil {
			return err
		}
		if facts.assigned, err = readReviewJSON(tx, ledgerName(runID), &ledger); err != nil {
			return err
		}
		if facts.closed, err = reviewBatchClosed(tx, run); err != nil {
			return err
		}
		st = projectReviewFindings(run, facts)
		return nil
	})
	testassert.NoErr(t, err)
	return st
}

// findingsInvariant is the invariant of formal/KanderFormal/Proofs/ReviewFindings.lean
// that a projected state must satisfy, so a projection never leaves the states the
// proofs cover.
func findingsInvariant(t *testing.T, st reviewfindings.State) {
	t.Helper()
	available := reviewfindings.Available(st, findingsParams)
	switch {
	case !st.Opened:
		t.Fatalf("a published run projects as read in: %+v", st)
	case st.Structured && !st.Fenced:
		t.Fatalf("a structured report holds the marker: %+v", st)
	case st.Interp && (st.Schema != reviewfindings.SchemaReceiver || st.Structured):
		t.Fatalf("an interpretation exists only for an unstructured receiver report: %+v", st)
	case st.Legacy && (st.Schema != reviewfindings.SchemaLegacy || st.Fenced):
		t.Fatalf("a legacy mapping exists only for an unmarked legacy report: %+v", st)
	case st.Interp && st.Legacy:
		t.Fatalf("a run has at most one source: %+v", st)
	case st.Assigned && !available:
		t.Fatalf("an assignment needs the findings: %+v", st)
	}
}

// refineFindings runs action, which must succeed, and asserts that the run now
// projects to the kernel step of its projection from before.
func refineFindings(t *testing.T, root, runID string, event reviewfindings.Event, action func() error) {
	t.Helper()
	before := findingsStateOf(t, root, runID)
	findingsInvariant(t, before)
	testassert.NoErr(t, action())
	want, ok := stepFindings(before, event)
	testassert.True(t, ok, "the kernel refuses %+v on %+v", event, before)
	after := findingsStateOf(t, root, runID)
	findingsInvariant(t, after)
	testassert.Eq(t, after, want, "projection after %+v, kernel step %+v", after, want)
}

// refuseFindings runs action, which must fail with a message that contains want,
// and asserts that the kernel refuses the event and the projection is unchanged.
func refuseFindings(t *testing.T, root, runID string, event reviewfindings.Event, want string, action func() error) {
	t.Helper()
	before := findingsStateOf(t, root, runID)
	err := action()
	testassert.ErrContains(t, err, want, "want an error with %q", want)
	if next, ok := stepFindings(before, event); ok || next != before {
		t.Fatalf("the kernel accepts %+v on %+v", event, before)
	}
	testassert.Eq(t, findingsStateOf(t, root, runID), before, "a refused entrance changed the run")
}

func okAssign() reviewfindings.Assign {
	return reviewfindings.Assign{Provenance: true, Lineage: true, Covers: true, Members: true, Active: true, Owners: true, Same: true}
}

func okSource() (reviewfindings.Interpret, reviewfindings.MapLegacy) {
	return reviewfindings.Interpret{Valid: true, Same: true, Lineage: true}, reviewfindings.MapLegacy{Valid: true, Same: true, Lineage: true}
}

func findingsAssignment(run ReviewRun, items map[string][]string) ReviewAssignment {
	return ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "coordinator", Basis: "assignment", Items: items}
}

func legacyMap(run ReviewRun) LegacyFindingMap {
	f := emptyFindings()
	f.NonBlocking = []ReviewFinding{{ID: "OLD-01", Tier: "suggest", Text: "PASS", Evidence: "report.md:1"}}
	return LegacyFindingMap{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "human", Basis: "mapping", Complete: true,
		Findings: f, Locations: []LegacyFindingLocation{{FindingID: "OLD-01", StartLine: 1, EndLine: 1, Quote: "PASS"}}}
}

// A structured run takes its findings from the report: neither an interpretation
// nor a legacy mapping can replace it (theorem 1), and its assignment refines the
// kernel, is replayed without change, and conflicts with a different one when it
// is already stored (theorems 2 and 4).
func TestStructuredRunEntrancesRefineFindingsKernel(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "structured-a"), gateCard(t, root, "structured-b")}
	gatePlan(t, root, ids, archiveRequirements())
	f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "finding", Evidence: "x.go:1"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f}
	run := gateRun(t, root, archiveInput(ids, "structured", "PMQA"), findings)
	if st := findingsStateOf(t, root, run.RunID); !reviewfindings.Available(st, findingsParams) || reviewfindings.Pending(st, findingsParams) {
		t.Fatalf("a structured report has its findings: %+v", st)
	}
	interpret, mapLegacy := okSource()
	m := ReviewInterpretation{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "receiver", Basis: "reading", Complete: true, Findings: findings}
	refuseFindings(t, root, run.RunID, interpret, "provenance/completeness", func() error { return InterpretReview(root, m) })
	refuseFindings(t, root, run.RunID, mapLegacy, "cannot use legacy mapping", func() error {
		legacy := legacyMap(run)
		return MapLegacyReview(root, legacy)
	})
	assignment := findingsAssignment(run, map[string][]string{f.ID: {ids[0]}})
	for name, c := range map[string]struct {
		mutate func(*ReviewAssignment)
		fact   func(*reviewfindings.Assign)
		want   string
	}{
		"provenance": {func(a *ReviewAssignment) { a.Basis = "" }, func(e *reviewfindings.Assign) { e.Provenance = false }, "assignment provenance"},
		"coverage":   {func(a *ReviewAssignment) { a.Items = map[string][]string{} }, func(e *reviewfindings.Assign) { e.Covers = false }, "covering every finding"},
		"foreign":    {func(a *ReviewAssignment) { a.Items = map[string][]string{f.ID: {"20260101-outside-task"}} }, func(e *reviewfindings.Assign) { e.Members = false }, "foreign assignment"},
	} {
		t.Run(name, func(t *testing.T) {
			event := okAssign()
			c.fact(&event)
			bad := assignment
			c.mutate(&bad)
			refuseFindings(t, root, run.RunID, event, c.want, func() error { return AssignReviewFindings(root, bad) })
		})
	}
	refineFindings(t, root, run.RunID, okAssign(), func() error { return AssignReviewFindings(root, assignment) })
	refineFindings(t, root, run.RunID, okAssign(), func() error { return AssignReviewFindings(root, assignment) })
	other := findingsAssignment(run, map[string][]string{f.ID: {ids[1]}})
	conflict := okAssign()
	conflict.Same = false
	refuseFindings(t, root, run.RunID, conflict, "immutable assignment conflict", func() error { return AssignReviewFindings(root, other) })
}

// A schema 1 report takes neither source, and its assignment still goes through
// the kernel.
func TestReportSchemaRunTakesNoSource(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "schema-one")}
	gatePlan(t, root, ids, archiveRequirements())
	input := archiveInput(ids, "schema-one", "PMQA")
	input.FindingsSchema = 1
	run := gateRun(t, root, input, emptyFindings())
	st := findingsStateOf(t, root, run.RunID)
	testassert.False(t, st.Schema != reviewfindings.SchemaReport || !reviewfindings.Available(st, findingsParams), "%+v", st)
	interpret, mapLegacy := okSource()
	m := ReviewInterpretation{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "receiver", Basis: "reading", Complete: true, Findings: emptyFindings()}
	refuseFindings(t, root, run.RunID, interpret, "provenance/completeness", func() error { return InterpretReview(root, m) })
	refuseFindings(t, root, run.RunID, mapLegacy, "cannot use legacy mapping", func() error { return MapLegacyReview(root, legacyMap(run)) })
	refineFindings(t, root, run.RunID, okAssign(), func() error { return AssignReviewFindings(root, findingsAssignment(run, map[string][]string{})) })
}

// A receiver run whose report has no findings block waits for its interpretation:
// it cannot be assigned (theorem 3), takes no legacy mapping (theorem 1), stores
// one interpretation that a replay does not change and a different one cannot
// replace (theorem 2), and after its batch closes only replays it (theorem 8).
func TestPendingReceiverRunEntrancesRefineFindingsKernel(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "pending-a"), gateCard(t, root, "pending-b")}
	gatePlan(t, root, ids, archiveRequirements())
	run := receiverRun(t, root, archiveInput(ids, "pending", "PMQA"), "No findings in either section.\n")
	st := findingsStateOf(t, root, run.RunID)
	pending, err := ReviewNeedsInterpretation(root, run.RunID)
	testassert.False(t, err != nil || !pending || !reviewfindings.Pending(st, findingsParams) || reviewfindings.Available(st, findingsParams), "pending %v %v %+v", pending, err, st)
	interpret, mapLegacy := okSource()
	// Theorem 3: a pending run takes no assignment.
	refuseFindings(t, root, run.RunID, okAssign(), "needs review interpret", func() error {
		return AssignReviewFindings(root, findingsAssignment(run, map[string][]string{}))
	})
	// Theorem 1: a receiver run takes no legacy mapping.
	refuseFindings(t, root, run.RunID, mapLegacy, "cannot use legacy mapping", func() error { return MapLegacyReview(root, legacyMap(run)) })
	bad := zeroInterpretation(run, ReviewReportQuote{StartLine: 1, EndLine: 1, Quote: "No findings in either section."})
	bad.Complete = false
	invalid := interpret
	invalid.Valid = false
	refuseFindings(t, root, run.RunID, invalid, "provenance/completeness", func() error { return InterpretReview(root, bad) })
	m := zeroInterpretation(run, ReviewReportQuote{StartLine: 1, EndLine: 1, Quote: "No findings in either section."})
	refineFindings(t, root, run.RunID, interpret, func() error { return InterpretReview(root, m) })
	if pending, err = ReviewNeedsInterpretation(root, run.RunID); err != nil || pending {
		t.Fatalf("interpreted run still pending: %v %v", pending, err)
	}
	refineFindings(t, root, run.RunID, interpret, func() error { return InterpretReview(root, m) })
	changed := m
	changed.Author = "another-receiver"
	different := interpret
	different.Same = false
	refuseFindings(t, root, run.RunID, different, "immutable interpretation conflict", func() error { return InterpretReview(root, changed) })
	refineFindings(t, root, run.RunID, okAssign(), func() error { return AssignReviewFindings(root, findingsAssignment(run, map[string][]string{})) })
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
	if st = findingsStateOf(t, root, run.RunID); !st.Closed {
		t.Fatalf("closed batch: %+v", st)
	}
	// Theorem 8: the replay of the stored interpretation is accepted and changes
	// nothing; the assignment, which is also stored, is refused.
	refineFindings(t, root, run.RunID, interpret, func() error { return InterpretReview(root, m) })
	refuseFindings(t, root, run.RunID, okAssign(), "batch already closed", func() error {
		return AssignReviewFindings(root, findingsAssignment(run, map[string][]string{}))
	})
}

// A receiver run whose report holds a findings block has its findings and takes no
// interpretation (theorem 1): the kernel refuses a new interpretation for a
// structured report.
func TestStructuredReceiverRunTakesNoInterpretation(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "receiver-structured")}
	gatePlan(t, root, ids, archiveRequirements())
	report := "Review complete.\n```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\nNo findings in either section.\n"
	run := receiverRun(t, root, archiveInput(ids, "receiver-structured", "PMQA"), report)
	st := findingsStateOf(t, root, run.RunID)
	testassert.False(t, st.Schema != reviewfindings.SchemaReceiver || !st.Structured || reviewfindings.Pending(st, findingsParams), "%+v", st)
	interpret, _ := okSource()
	m := zeroInterpretation(run, ReviewReportQuote{StartLine: 5, EndLine: 5, Quote: "No findings in either section."})
	refuseFindings(t, root, run.RunID, interpret, "structured findings already available", func() error { return InterpretReview(root, m) })
	if pending, err := ReviewNeedsInterpretation(root, run.RunID); err != nil || pending {
		t.Fatalf("a structured report is not pending: %v %v", pending, err)
	}
	refineFindings(t, root, run.RunID, okAssign(), func() error { return AssignReviewFindings(root, findingsAssignment(run, map[string][]string{})) })
}

// A legacy run (schema 0) whose report has no findings block needs a mapping
// before it can be assigned; it takes no interpretation, and the stored mapping
// is replayed without change and cannot be replaced (theorems 1, 2, and 3).
func TestLegacyRunEntrancesRefineFindingsKernel(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "legacy-kernel")
	run := finalizedRun(t, root, archiveInput([]string{id}, "old", "PMQA"))
	publishRun(t, root, run.RunID)
	interpret, mapLegacy := okSource()
	if st := findingsStateOf(t, root, run.RunID); st.Schema != reviewfindings.SchemaLegacy || reviewfindings.Available(st, findingsParams) || reviewfindings.Pending(st, findingsParams) {
		t.Fatalf("an unmapped legacy report has no findings and is not pending: %+v", st)
	}
	findings := legacyMap(run).Findings
	assignment := findingsAssignment(run, map[string][]string{"OLD-01": {id}})
	refuseFindings(t, root, run.RunID, okAssign(), "legacy mapping required", func() error { return AssignReviewFindings(root, assignment) })
	m := ReviewInterpretation{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "receiver", Basis: "reading", Complete: true, Findings: findings}
	refuseFindings(t, root, run.RunID, interpret, "provenance/completeness", func() error { return InterpretReview(root, m) })
	refineFindings(t, root, run.RunID, mapLegacy, func() error { return MapLegacyReview(root, legacyMap(run)) })
	refineFindings(t, root, run.RunID, mapLegacy, func() error { return MapLegacyReview(root, legacyMap(run)) })
	changed := legacyMap(run)
	changed.Basis = "another mapping"
	different := mapLegacy
	different.Same = false
	refuseFindings(t, root, run.RunID, different, "immutable legacy map", func() error { return MapLegacyReview(root, changed) })
	refineFindings(t, root, run.RunID, okAssign(), func() error { return AssignReviewFindings(root, assignment) })
	testassert.False(t, reflect.DeepEqual(findingsStateOf(t, root, run.RunID), reviewfindings.Initial(findingsParams)), "the run projects as unread")
}

// An assignment gives no finding to a member that left the batch or to a card
// without an owner (theorem 4).
func TestAssignmentFactsAreJudgedByTheKernel(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "facts-stays"), gateCard(t, root, "facts-gone"), archiveCard(t, root, "facts-ownerless")}
	gatePlan(t, root, ids, archiveRequirements())
	run := gateRun(t, root, archiveInput(ids, "facts-run", "PMQA"), deadEndFindings())
	deadEndExit(t, root, ids[1], "trash")
	excluded := okAssign()
	excluded.Active = false
	refuseFindings(t, root, run.RunID, excluded, ids[1], func() error {
		return AssignReviewFindings(root, findingsAssignment(run, map[string][]string{"PMQA-01": {ids[1]}}))
	})
	ownerless := okAssign()
	ownerless.Owners = false
	refuseFindings(t, root, run.RunID, ownerless, "owner required", func() error {
		return AssignReviewFindings(root, findingsAssignment(run, map[string][]string{"PMQA-01": {ids[2]}}))
	})
	refineFindings(t, root, run.RunID, okAssign(), func() error {
		return AssignReviewFindings(root, findingsAssignment(run, map[string][]string{"PMQA-01": {ids[0]}}))
	})
}

package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

// abandonBoard is a one-card board with a sealed plan that requires PMQA. Its
// runs are finalized without being published, the state an abandon retires.
type abandonBoard struct {
	root string
	id   string
}

func newAbandonBoard(t *testing.T) abandonBoard {
	t.Helper()
	root := tempBoard(t)
	id := gateCard(t, root, "abandon-card")
	gatePlan(t, root, []string{id}, archiveRequirements())
	return abandonBoard{root: root, id: id}
}

// unpublished finalizes a successful run of the batch without publishing it.
func (b abandonBoard) unpublished(t *testing.T, runID string) ReviewRun {
	t.Helper()
	input := archiveInput([]string{b.id}, runID, "PMQA")
	run, _, err := PrepareReviewRun(b.root, input, nil, nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	run, err = FinalizeReviewRun(b.root, run, structuredReport(emptyFindings()))
	testassert.NoErr(t, err)
	return run
}

func (b abandonBoard) published(t *testing.T, runID string) ReviewRun {
	t.Helper()
	run := b.unpublished(t, runID)
	run = publishRun(t, b.root, run.RunID)
	assignGate(t, b.root, run, map[string][]string{})
	return run
}

func abandonRequest(runID string) ReviewAbandonRequest {
	return ReviewAbandonRequest{RunID: runID, Decision: "user decision 2026-11-19", Reason: "the writer secret was lost with the client host"}
}

// snapshotFiles lists every file of the card directory with its bytes.
func snapshotFiles(t *testing.T, root, id string) map[string]string {
	t.Helper()
	files := map[string]string{}
	dir := transactionSnapshot(t, root, id).Entry.Path
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		files[rel] = string(data)
		return err
	})
	testassert.NoErr(t, err)
	return files
}

// runRecord is the stored run.json of runID.
func runRecord(t *testing.T, root, runID string) string {
	t.Helper()
	data, err := os.ReadFile(control(root, "groups", reviewControlGroup, "runs", runID, "run.json"))
	testassert.NoErr(t, err)
	return string(data)
}

// abandonTouched is what an abandon that was refused must leave alone.
type abandonTouched struct {
	run   string
	card  Snapshot
	files map[string]string
}

func (b abandonBoard) touched(t *testing.T, runID string) abandonTouched {
	t.Helper()
	return abandonTouched{run: runRecord(t, b.root, runID), card: transactionSnapshot(t, b.root, b.id), files: snapshotFiles(t, b.root, b.id)}
}

func (b abandonBoard) requireUntouched(t *testing.T, runID string, before abandonTouched) {
	t.Helper()
	after := b.touched(t, runID)
	testassert.False(t, after.run != before.run || after.card.Revision != before.card.Revision || !reflect.DeepEqual(after.files, before.files), "a refused abandon wrote: run %v, card revision %d to %d", after.run != before.run, before.card.Revision, after.card.Revision)
}

func TestAbandonRetiresARunThatWasNeverPublished(t *testing.T) {
	b := newAbandonBoard(t)
	run := b.unpublished(t, "lost-writer")
	testassert.ErrContains(t, testassert.ErrOf(PublishReviewDisposition(b.root, "batch")), "lost-writer: incomplete publication", "an unpublished run did not block the aggregation")
	before := b.touched(t, run.RunID)
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(run.RunID)))
	stored, err := ReadReviewRun(b.root, run.RunID)
	testassert.NoErr(t, err)
	testassert.False(t, stored.Abandonment == nil || stored.Abandonment.Decision != "user decision 2026-11-19" || stored.Abandonment.Reason == "" || stored.Abandonment.AbandonedAt == "", "the abandonment is not recorded: %+v", stored.Abandonment)
	testassert.False(t, !stored.Published[b.id] || !containsID(stored.SkippedMembers, b.id), "the member is not settled: %+v", stored)
	after := b.touched(t, run.RunID)
	testassert.False(t, after.card.Revision != before.card.Revision || !reflect.DeepEqual(after.files, before.files), "the abandon wrote into the member card")
	if indexes, err := ParseReviewIndexes(after.card.Text); err != nil || len(indexes) != 0 {
		t.Fatalf("REVIEWS has rows after an abandon: %v %v", indexes, err)
	}
}

func TestAbandonRefusalsWriteNothing(t *testing.T) {
	english(t)
	tests := map[string]struct {
		setup   func(t *testing.T, b abandonBoard) string
		request func(runID string) ReviewAbandonRequest
		want    string
	}{
		"blank decision": {
			request: func(id string) ReviewAbandonRequest { r := abandonRequest(id); r.Decision = " \t"; return r },
			want:    "non-empty decision",
		},
		"blank reason": {
			request: func(id string) ReviewAbandonRequest { r := abandonRequest(id); r.Reason = "\n"; return r },
			want:    "non-empty decision",
		},
		"run not finalized": {
			setup: func(t *testing.T, b abandonBoard) string {
				run, _, err := PrepareReviewRun(b.root, archiveInput([]string{b.id}, "open-run", "PMQA"), nil, nil, archiveOriginals(), "test")
				testassert.NoErr(t, err)
				return run.RunID
			},
			want: "only a finalized run",
		},
		"a member holds a copy": {
			setup: func(t *testing.T, b abandonBoard) string { return b.published(t, "published-run").RunID },
			want:  "already holds a copy",
		},
		"batch is closed": {
			setup: func(t *testing.T, b abandonBoard) string {
				run := b.unpublished(t, "late-run")
				err := WithTransaction(b.root, reviewScope(run.TaskIDs, false), func(tx *Transaction) error {
					return tx.PutGroup(reviewControlGroup, closureName(run.BatchID), reviewJSON(ReviewClosure{Schema: 1, BatchID: run.BatchID}))
				})
				testassert.NoErr(t, err)
				return run.RunID
			},
			want: "is closed",
		},
		"another run names it as predecessor": {
			setup: func(t *testing.T, b abandonBoard) string {
				run := b.unpublished(t, "head-run")
				successor := run
				successor.RunID, successor.PreviousRunID, successor.ReviewedCommit = "tail-run", run.RunID, run.Commit
				err := WithTransaction(b.root, reviewScope(run.TaskIDs, false), func(tx *Transaction) error {
					return tx.PutGroup(reviewControlGroup, reviewRunName(successor.RunID), reviewJSON(successor))
				})
				testassert.NoErr(t, err)
				return run.RunID
			},
			want: "tail-run",
		},
		"no live member": {
			setup: func(t *testing.T, b abandonBoard) string {
				run := b.unpublished(t, "no-live")
				err := WithTransaction(b.root, LockScope{Tasks: []string{b.id}, ExclusiveBoard: true}, func(tx *Transaction) error {
					return tx.Relocate(b.id, "done")
				})
				testassert.NoErr(t, err)
				return run.RunID
			},
			want: "no member of this run is in working or review",
		},
		"run does not exist": {
			setup: func(t *testing.T, b abandonBoard) string { return "never-prepared" },
			want:  "no run with this ID",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			b := newAbandonBoard(t)
			runID := "decision-run"
			if test.setup != nil {
				runID = test.setup(t, b)
			} else {
				runID = b.unpublished(t, runID).RunID
			}
			request := abandonRequest(runID)
			if test.request != nil {
				request = test.request(runID)
			}
			var before abandonTouched
			if name != "run does not exist" {
				before = b.touched(t, runID)
			}
			err := AbandonReviewRunWithTransaction(b.root, request)
			testassert.ErrContains(t, err, test.want, "want a refusal with %q", test.want)
			if name != "run does not exist" {
				b.requireUntouched(t, runID, before)
			}
		})
	}
}

func TestAbandonReplayReturnsTheSameResultAndWritesNothing(t *testing.T) {
	english(t)
	b := newAbandonBoard(t)
	run := b.unpublished(t, "replay-run")
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(run.RunID)))
	before := b.touched(t, run.RunID)
	var first, second any
	capture := func(into *any) TransactionExtension {
		return TransactionExtension{After: func(tx *Transaction) error { *into = tx.OperationResult(); return nil }}
	}
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(run.RunID), capture(&first)))
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(run.RunID), capture(&second)))
	testassert.False(t, !reflect.DeepEqual(first, map[string]string{"run_id": run.RunID}) || !reflect.DeepEqual(first, second), "replay results differ: %v %v", first, second)
	b.requireUntouched(t, run.RunID, before)

	other := abandonRequest(run.RunID)
	other.Decision = "another decision"
	testassert.ErrContains(t, AbandonReviewRunWithTransaction(b.root, other), "already abandoned with another decision", "a different decision did not conflict")
	other = abandonRequest(run.RunID)
	other.Reason = "another reason"
	testassert.ErrContains(t, AbandonReviewRunWithTransaction(b.root, other), "already abandoned with another decision", "a different reason did not conflict")
	b.requireUntouched(t, run.RunID, before)
}

// closeBatchWith closes the batch with run as the PMQA conclusion.
func (b abandonBoard) closeBatchWith(t *testing.T, run ReviewRun) (ReviewClosure, error) {
	t.Helper()
	view, request := supersedeRequest(t, b.root, run, nil)
	closure, _, err := closeWith(t, b.root, view, request)
	return closure, err
}

func TestAbandonedRunNoLongerBlocksTheBatch(t *testing.T) {
	b := newAbandonBoard(t)
	lost := b.unpublished(t, "lost-run")
	good := b.published(t, "good-run")
	testassert.ErrContains(t, testassert.ErrOf(PublishReviewDisposition(b.root, "batch")), "lost-run: incomplete publication", "the unpublished run did not block the aggregation")
	if problems, err := CheckReviewEvidence(b.root, []string{b.id}); err != nil || len(problems) == 0 {
		t.Fatalf("check did not report the unpublished run: %v %v", problems, err)
	}
	goodBefore := runRecord(t, b.root, good.RunID)
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(lost.RunID)))
	testassert.Eq(t, runRecord(t, b.root, good.RunID), goodBefore, "the abandon rewrote another run of the batch")
	view, err := PublishReviewDisposition(b.root, "batch")
	testassert.NoErr(t, err, "the aggregation still fails after the abandon")
	testassert.False(t, len(view.Runs) != 1 || view.Runs[0].Run.RunID != good.RunID || view.Runs[0].Findings == nil, "the view lost the findings of the other run or kept the abandoned one: %+v", view.Runs)
	want := []ReviewAbandonedRun{{RunID: lost.RunID, Decision: "user decision 2026-11-19", Reason: abandonRequest("").Reason}}
	testassert.DeepEq(t, view.AbandonedRuns, want, "abandoned_runs = %+v", view.AbandonedRuns)
	if problems, err := CheckReviewEvidence(b.root, []string{b.id}); err != nil || len(problems) != 0 {
		t.Fatalf("check reports the abandoned run: %v %v", problems, err)
	}
	closure, err := b.closeBatchWith(t, good)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, closure.View.AbandonedRuns, want, "the closure lost the audit line: %+v", closure.View.AbandonedRuns)

	// The batch is closed and the card could be gone: the replay still answers.
	before := b.touched(t, lost.RunID)
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(lost.RunID)), "replay after the close")
	b.requireUntouched(t, lost.RunID, before)
}

func TestBatchViewWithoutAnAbandonedRunKeepsItsBytes(t *testing.T) {
	b := newAbandonBoard(t)
	b.published(t, "plain-run")
	view, err := ReadReviewBatchView(b.root, "batch")
	testassert.NoErr(t, err)
	testassert.NotContains(t, reviewJSON(view), `"abandoned_runs"`, "a view without an abandoned run carries the field")
	run, err := ReadReviewRun(b.root, "plain-run")
	testassert.NoErr(t, err)
	encoded := reviewJSON(run)
	testassert.NotContains(t, encoded, `"abandonment"`, "a run that was never abandoned carries the field: %s", encoded)
	var decoded ReviewRun
	if err := DecodeReviewJSON([]byte(encoded), &decoded); err != nil || reviewJSON(decoded) != encoded {
		t.Fatalf("re-encoding changed the run: %v", err)
	}
}

func TestClosingNeedsANewRunWhenTheOnlyRunWasAbandoned(t *testing.T) {
	b := newAbandonBoard(t)
	run := b.unpublished(t, "only-run")
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(run.RunID)))
	view, err := ReadReviewBatchView(b.root, "batch")
	testassert.NoErr(t, err)
	request := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: view.Batch.Revision, ViewHash: ReviewViewDigest(view), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(run)}}
	testassert.ErrContains(t, testassert.ErrOf3(ReviewClosureEdges(view, request)), "required successful role conclusion", "an abandoned run satisfied the role")
}

func TestAbandonedRunCannotBePreparedPublishedOrUsedAsPredecessor(t *testing.T) {
	english(t)
	b := newAbandonBoard(t)
	run := b.unpublished(t, "dead-run")
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(run.RunID)))
	const abandoned = "abandoned"

	input := archiveInput([]string{b.id}, "dead-run", "PMQA")
	testassert.ErrContains(t, testassert.ErrOf3(PrepareReviewRun(b.root, input, nil, nil, archiveOriginals(), "test")), abandoned, "the same run ID was prepared again")
	next := archiveInput([]string{b.id}, "next-run", "PMQA")
	next.PreviousRunID, next.ReviewedCommit = run.RunID, run.Commit
	testassert.ErrContains(t, testassert.ErrOf3(PrepareReviewRun(b.root, next, nil, nil, archiveOriginals(), "test")), abandoned, "an abandoned run became a predecessor")
	testassert.ErrContains(t, testassert.ErrOf(PublishReviewRunAtomic(b.root, run.RunID)), abandoned, "an abandoned run was published")
	if _, failures, err := PublishReviewRun(b.root, run.RunID); err != nil || len(failures) != 1 || !strings.Contains(failures[b.id].Error(), abandoned) {
		t.Fatalf("per-card publication of an abandoned run: %v %v", failures, err)
	}
	stored, err := ReadReviewRun(b.root, run.RunID)
	testassert.NoErr(t, err)
	err = WithTransaction(b.root, reviewScope(stored.TaskIDs, true), func(tx *Transaction) error { return verifyPublishedReview(tx, stored) })
	testassert.ErrContains(t, err, abandoned, "verifyPublishedReview accepted an abandoned run")
	testassert.ErrContains(t, ReviewPublicationComplete(b.root, run.RunID), abandoned, "ReviewPublicationComplete accepted an abandoned run")
	testassert.ErrContains(t, AssignReviewFindings(b.root, ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "coordinator", Basis: "x", Items: map[string][]string{}}), abandoned, "an abandoned run was consumed")
}

func TestPublishAfterTheAbandonIsRefusedByTheKernel(t *testing.T) {
	english(t)
	b := newAbandonBoard(t)
	run := b.unpublished(t, "raced-run")
	// The kernel refuses the publish of an abandoned run, whoever confirmed it.
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(run.RunID)))
	before := b.touched(t, run.RunID)
	testassert.ErrContains(t, testassert.ErrOf(PublishReviewRunAtomic(b.root, run.RunID)), "abandoned", "the confirmed publication ran after the abandon")
	b.requireUntouched(t, run.RunID, before)
}

func TestAbandonAfterPublishIsRefused(t *testing.T) {
	b := newAbandonBoard(t)
	run := b.published(t, "published-first")
	before := b.touched(t, run.RunID)
	testassert.Err(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(run.RunID)), "a published run was abandoned")
	b.requireUntouched(t, run.RunID, before)
}

func TestHintOnlyForFinalizedIncompletePublication(t *testing.T) {
	english(t)
	b := newAbandonBoard(t)
	b.unpublished(t, "hint-final")
	_, _, err := PrepareReviewRun(b.root, archiveInput([]string{b.id}, "hint-open", "PMQA"), nil, nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	problems, err := CheckReviewEvidence(b.root, []string{b.id})
	testassert.NoErr(t, err)
	var final, unfinished string
	for _, p := range problems {
		switch {
		case strings.Contains(p.Message, "hint-final: incomplete publication"):
			final = p.Message
		case strings.Contains(p.Message, "hint-open: incomplete publication"):
			unfinished = p.Message
		}
	}
	testassert.False(t, !strings.Contains(final, "kander review abandon") || !strings.Contains(final, "same run ID"), "check gives no next step for a finalized run: %q", final)
	testassert.False(t, unfinished == "" || strings.Contains(unfinished, "kander review abandon"), "check offers an abandon for a run that is not finalized: %q", unfinished)
	if _, err := PublishReviewDisposition(b.root, "batch"); err == nil || !strings.Contains(err.Error(), "incomplete publication") || !strings.Contains(err.Error(), "kander review abandon") {
		t.Fatalf("aggregation gives no next step: %v", err)
	}
}

// These probes pin how the two admissions of a plan treat a card that ran outside
// every plan: the creation of a plan and the add_members extension. Each case
// runs once with the unpublished run kept and once with it abandoned, so a test
// shows whether the abandonment changes the admission.

// strayFinished prepares and finalizes an unpublished run of card id in the batch
// batch, which no plan names. The run is the one an abandonment retires.
func strayFinished(t *testing.T, root, id, batch string) ReviewRun {
	t.Helper()
	in := archiveInput([]string{id}, "stray-lost", "PMQA")
	in.BatchID, in.Base, in.Commit = batch, sha("b"), sha("c")
	run, _, err := PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
		t.Fatal(err)
	}
	return run
}

// controlFiles reads the raw bytes of the named control files, keyed by name.
func controlFiles(t *testing.T, root string, names ...string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		for _, name := range names {
			raw, exists, e := tx.ReadGroup(reviewControlGroup, name)
			if e != nil {
				return e
			}
			got[name] = shownBytes(raw, exists)
		}
		return nil
	})
	testassert.NoErr(t, err)
	return got
}

// requireNoPlanFiles fails when a refused plan left a plan record, the pointer or
// the cycle record of the card, a record of its batch, or a history record.
func requireNoPlanFiles(t *testing.T, root, id, planID, batch string) {
	t.Helper()
	names := []string{
		planName(planID), taskPlanName(id), "tracked-cycles/" + id + ".json", reviewBatchName(batch),
		fmt.Sprintf("plan-history/%s/1.json", planID), fmt.Sprintf("plan-history/%s/2.json", planID),
	}
	for name, got := range controlFiles(t, root, names...) {
		testassert.Eq(t, got, absent, "a refused plan left %s: %s", name, got)
	}
	err := WithTransaction(root, reviewScope([]string{id}, true), func(tx *Transaction) error {
		text, e := tx.Read(id, "reviews/plan.json")
		if !errors.Is(e, os.ErrNotExist) {
			return fmt.Errorf("the plan copy of %s is not absent after a refused plan: %q, %v", id, text, e)
		}
		return nil
	})
	testassert.NoErr(t, err)
}

// cardSpec reads the card file of id.
func cardSpec(t *testing.T, root, id string) string {
	t.Helper()
	return transactionSnapshot(t, root, id).Text
}

// probePlan is a plan of one open batch over id. The batch does not share an ID
// with the stray one, so only the run record of the card can matter.
func probePlan(id string) ReviewPlan {
	return ReviewPlan{Schema: 1, PlanID: "probe-plan", Author: "coordinator", Basis: "probe", CWD: "/repo", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "first", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
	}}
}

// A card with no plan and an unpublished run in a batch of its own cannot enter a
// new plan whose batches do not name that batch, whether the run is kept or
// abandoned, and whether or not the input carries a batch resolution:
// createReviewPlan clears the input resolutions, and a resolution needs the plan
// that has the card.
func TestAbandonedOffPlanRunAndANewPlan(t *testing.T) {
	cases := []struct {
		name      string
		abandon   bool
		resolutes bool
	}{
		{"kept", false, false},
		{"abandoned", true, false},
		{"resolution in the input", true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			useEnglish(t)
			root := tempBoard(t)
			id := gateCard(t, root, "probe-new-plan")
			run := strayFinished(t, root, id, "stray")
			if c.abandon {
				testassert.NoErr(t, AbandonReviewRunWithTransaction(root, abandonRequest(run.RunID)))
			}
			before := controlFiles(t, root, reviewRunName(run.RunID), reviewBatchName("stray"))
			spec := cardSpec(t, root, id)
			p := probePlan(id)
			if c.resolutes {
				p.ResolvedBatches = []ReviewBatchResolution{{Request: ReviewBatchResolutionRequest{BatchID: "stray"}}}
			}
			err := CreateReviewPlan(root, p)
			testassert.ErrContains(t, err, "unplanned execution batch: stray", "the plan was not refused for the stray batch")
			requireNoPlanFiles(t, root, id, p.PlanID, "first")
			after := controlFiles(t, root, reviewRunName(run.RunID), reviewBatchName("stray"))
			for name, was := range before {
				testassert.Eq(t, after[name], was, "the refused plan changed %s", name)
			}
			testassert.Eq(t, cardSpec(t, root, id), spec, "the refused plan changed the card file")
		})
	}
}

// A started group card with no plan and an unpublished run outside the plan
// cannot be added to the plan of its group, kept or abandoned. The refusal names
// the card, the batch, and the plan, and changes nothing, the stray run and batch
// included. An abandoned card then gets a plan of its own that names the batch.
func TestAbandonedOffPlanRunAndAddMembers(t *testing.T) {
	for _, abandon := range []bool{false, true} {
		name := "kept"
		if abandon {
			name = "abandoned"
		}
		t.Run(name, func(t *testing.T) {
			var run ReviewRun
			w := newMembersWorldWithPrePlan(t, "probe-join-"+name, false, func(root, second string) {
				run = strayFinished(t, root, second, "stray")
			})
			if abandon {
				testassert.NoErr(t, AbandonReviewRunWithTransaction(w.root, abandonRequest(run.RunID)))
			}
			stray := []string{reviewRunName(run.RunID), reviewBatchName("stray")}
			before := controlFiles(t, w.root, stray...)
			err := w.extend(ReviewPlanExtension{AddMembers: []string{w.second}})
			testassert.Err(t, err, "the card joined the plan")
			want := fmt.Sprintf("%s has a run in batch stray, which no batch of plan %s names", w.second, w.plan.PlanID)
			testassert.Contains(t, err.Error(), want, "the refusal does not say %q: %v", want, err)
			w.untouched(t, "")
			for name, was := range controlFiles(t, w.root, stray...) {
				testassert.Eq(t, was, before[name], "the refused request changed %s", name)
			}
			if !abandon {
				return
			}
			// Once the group has no active parallel unsealed plan, the refused card still gets a plan of its own that names the stray batch.
			w.relocate(t, w.first, "archived")
			testassert.NoErr(t, CreateReviewPlan(w.root, strayAdoptingPlan(w.second, "probe-own")), "the card got no plan of its own")
			if id, ok := w.planOf(t, w.second); !ok || id != "probe-own" {
				t.Fatalf("the plan pointer of the card is %q", id)
			}
		})
	}
}

// A resolution on the plan cannot excuse the run of an added member: the facts of
// the addition ignore every resolution of the plan.
func TestAbandonedOffPlanResolutionDoesNotExcuseAnAddedMember(t *testing.T) {
	var run ReviewRun
	w := newMembersWorldWithPrePlan(t, "probe-resolved", false, func(root, second string) {
		run = strayFinished(t, root, second, "stray")
	})
	testassert.NoErr(t, AbandonReviewRunWithTransaction(w.root, abandonRequest(run.RunID)))
	p := w.plan
	p.ResolvedBatches = []ReviewBatchResolution{{Request: ReviewBatchResolutionRequest{BatchID: "stray"}}}
	err := WithTransaction(w.root, reviewScope([]string{w.first, w.second}, false), func(tx *Transaction) error {
		group, e := planGroup(tx, p)
		if e != nil {
			return e
		}
		ev, _, _, e := memberAdditionFacts(tx, p, group, w.second, true)
		if e != nil {
			return e
		}
		testassert.False(t, ev.CandidateClear, "a resolution of the plan excused the run of an added member")
		return nil
	})
	testassert.NoErr(t, err)
}

// strayAdoptingPlan is a plan whose only batch reuses the ID of the stray batch and
// repeats its binding, so the run of the card is a run of a planned batch.
func strayAdoptingPlan(id, planID string) ReviewPlan {
	return ReviewPlan{Schema: 1, PlanID: planID, Author: "coordinator", Basis: "probe", CWD: "/repo", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "stray", TaskIDs: []string{id}, Base: sha("b"), TargetCommit: sha("c"), Requirements: archiveRequirements()},
	}}
}

// The way out of the refusal is a plan that names the stray batch: the admission
// asks whether a batch of the plan names the run, and a plan batch with the ID and
// the binding of the stray one does. It holds whether the run is kept or
// abandoned, and a batch with another binding is refused.
func TestAbandonedOffPlanRunIsAdoptedByANewPlan(t *testing.T) {
	for _, abandon := range []bool{false, true} {
		name := "kept"
		if abandon {
			name = "abandoned"
		}
		t.Run(name, func(t *testing.T) {
			useEnglish(t)
			root := tempBoard(t)
			id := gateCard(t, root, "probe-adopt-"+name)
			run := strayFinished(t, root, id, "stray")
			if abandon {
				testassert.NoErr(t, AbandonReviewRunWithTransaction(root, abandonRequest(run.RunID)))
			}
			other := strayAdoptingPlan(id, "probe-other")
			other.Batches[0].TargetCommit = sha("d")
			testassert.ErrContains(t, CreateReviewPlan(root, other), "existing batch/plan mismatch", "a batch with another binding was not refused")
			testassert.NoErr(t, CreateReviewPlan(root, strayAdoptingPlan(id, "probe-adopt")), "the plan that names the stray batch was refused")
			progress, err := ReviewTaskProgress(root, id)
			testassert.False(t, err != nil || progress.PlanID != "probe-adopt", "the card is not planned: %+v, %v", progress, err)
			if batch, err := ReadReviewBatch(root, "stray"); err != nil || batch.PlanID != "probe-adopt" {
				t.Fatalf("the stray batch is not in the plan: %+v, %v", batch, err)
			}
		})
	}
}

// An unpublished run is never consumed: nothing reads its findings, so an abandon
// retires a run no record depends on.
func TestUnpublishedRunIsRefusedByEveryConsumer(t *testing.T) {
	b := newAbandonBoard(t)
	run := b.unpublished(t, "never-consumed")
	const want = "incomplete publication"
	testassert.ErrContains(t, AssignReviewFindings(b.root, ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "coordinator", Basis: "x", Items: map[string][]string{}}), want, "assign")
	testassert.ErrContains(t, InterpretReview(b.root, ReviewInterpretation{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "coordinator", Basis: "x", Complete: true}), want, "interpret")
	d := ReviewDisposition{RecordID: "record-x", RunID: run.RunID, FindingID: "PMQA-001", BatchID: run.BatchID, TaskID: b.id, Author: "codex", ReportHash: run.Hashes["report.md"], Status: "fixed", Basis: "x"}
	testassert.ErrContains(t, SubmitReviewDisposition(b.root, d, transactionSnapshot(t, b.root, b.id).Revision), want, "disposition")
}

// plainRun is a successful run record with only the identity fields set.
func plainRun(id, role string) ReviewRun {
	var run ReviewRun
	run.RunID, run.Role, run.ExecutionStatus = id, role, "ok"
	return run
}

func abandonedRun(id, role string) ReviewRun {
	run := plainRun(id, role)
	run.Abandonment = &ReviewAbandonment{Decision: "d", Reason: "r"}
	return run
}

func TestChainHeadsIgnoreAbandonedRuns(t *testing.T) {
	root := plainRun("root", "PMQA")
	dead := abandonedRun("dead", "PMQA")
	if heads := reviewChainHeads([]ReviewRun{root, dead}, "PMQA"); !slices.Equal(heads, []string{"root"}) {
		t.Fatalf("an abandoned ok run is a chain head: %v", heads)
	}
	dead.PreviousRunID = "root"
	if heads := reviewChainHeads([]ReviewRun{root, dead}, "PMQA"); !slices.Equal(heads, []string{"root"}) {
		t.Fatalf("an abandoned run made its predecessor referenced: %v", heads)
	}
	batch := ReviewBatch{BatchID: "b", Requirements: archiveRequirements()}
	if actions := duplicateRunActions(batch, []ReviewRun{root, abandonedRun("twin", "PMQA")}); len(actions) != 0 {
		t.Fatalf("an abandoned run is a duplicate head: %+v", actions)
	}
	if actions := duplicateRunActions(batch, []ReviewRun{root, plainRun("twin", "PMQA")}); len(actions) != 1 {
		t.Fatalf("two live heads are no duplicate: %+v", actions)
	}
}

func TestFixEvidenceIgnoresAnAbandonedSuccessor(t *testing.T) {
	run := plainRun("fixed-run", "PMQA")
	run.TaskIDs = []string{"task"}
	ref := DispatchFindingReference{FindingRef: FindingRef{RunID: run.RunID, FindingID: "PMQA-001"}}
	check := func(successor ReviewRun) []string {
		c := fixRunCheck{in: DispatchInput{TaskID: "task"}, runs: []ReviewRun{run, successor}}
		return c.problems(run, ref)
	}
	live := plainRun("later-run", "PMQA")
	live.PreviousRunID = run.RunID
	if problems := check(live); len(problems) != 1 || !strings.Contains(problems[0], "later-run") {
		t.Fatalf("a live successor does not supersede the round: %v", problems)
	}
	dead := live
	dead.Abandonment = &ReviewAbandonment{Decision: "d", Reason: "r"}
	if problems := check(dead); len(problems) != 0 {
		t.Fatalf("an abandoned successor superseded the round: %v", problems)
	}
}

func TestProgressAndPendingDispositionsSkipAnAbandonedRun(t *testing.T) {
	b := newAbandonBoard(t)
	b.published(t, "kept-run")
	lost := b.unpublished(t, "lost-run")
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(lost.RunID)))
	progress, err := ReviewTaskProgress(b.root, b.id)
	testassert.NoErr(t, err, "progress fails on an abandoned run")
	for _, item := range progress.Pending {
		testassert.NotContains(t, item, lost.RunID, "progress still waits on the abandoned run: %v", progress.Pending)
	}
	for _, action := range progress.NextActions {
		testassert.False(t, slices.Contains(action.RunIDs, lost.RunID), "a next action names the abandoned run: %+v", action)
	}
	var batch ReviewBatch
	err = WithTransaction(b.root, reviewScope([]string{b.id}, true), func(tx *Transaction) error {
		_, e := readReviewJSON(tx, reviewBatchName("batch"), &batch)
		if e != nil {
			return e
		}
		pending, e := checkPendingDispositions(tx, batch)
		testassert.Eq(t, len(pending), 0, "pending dispositions: %v", pending)
		return e
	})
	testassert.NoErr(t, err)
}

// The readers the plan expects to stay as they are: an abandoned run counts as
// settled, has no assignment ledger, and still names its members.
func TestSettledReadersTreatAnAbandonedRunAsSettled(t *testing.T) {
	b := newAbandonBoard(t)
	lost := b.unpublished(t, "settled-run")
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(lost.RunID)))
	err := WithTransaction(b.root, reviewScope([]string{b.id}, true), func(tx *Transaction) error {
		testassert.CheckNoErr(t, settledReviewBatch(tx, "batch"), "settledReviewBatch")
		var batch ReviewBatch
		if _, err := readReviewJSON(tx, reviewBatchName("batch"), &batch); err != nil {
			return err
		}
		testassert.CheckNoErr(t, requireAuthorDispositions(tx, batch), "requireAuthorDispositions")
		owed, err := withdrawalsOwed(tx, batch)
		testassert.CheckFalse(t, err != nil || len(owed) != 0, "withdrawalsOwed: %v %v", owed, err)
		testassert.CheckTrue(t, reviewRunComplete(transactionRun(t, tx, lost.RunID)), "an abandoned run is not complete")
		batchID, listed, err := unplannedReviewRun(tx, ReviewPlan{Batches: []ReviewPlanBatch{{BatchID: "batch"}}}, []string{b.id}, true, true)
		testassert.CheckFalse(t, err != nil || batchID != "" || !listed, "unplannedReviewRun: %q %v %v", batchID, listed, err)
		return nil
	})
	testassert.NoErr(t, err)
}

func transactionRun(t *testing.T, tx *Transaction, runID string) ReviewRun {
	t.Helper()
	var run ReviewRun
	if ok, err := readReviewJSON(tx, reviewRunName(runID), &run); err != nil || !ok {
		t.Fatalf("run %s: %v %v", runID, ok, err)
	}
	return run
}

func TestFrozenTaskContextSnapshotSkipsAnAbandonedRun(t *testing.T) {
	b := newAbandonBoard(t)
	lost := b.unpublished(t, "context-run")
	snapshot := func() string {
		var path string
		err := WithTransaction(b.root, reviewScope([]string{b.id}, true), func(tx *Transaction) error {
			var batch ReviewBatch
			if _, err := readReviewJSON(tx, reviewBatchName("batch"), &batch); err != nil {
				return err
			}
			var err error
			path, err = frozenTaskContextSnapshot(tx, batch, "")
			return err
		})
		testassert.NoErr(t, err)
		return path
	}
	testassert.NotEq(t, snapshot(), "", "the unpublished run is not a snapshot source")
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(lost.RunID)))
	testassert.Eq(t, snapshot(), "", "an abandoned run is a snapshot source")
}

func TestCoordinatorMirrorSkipsAnAbandonedRun(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "abandoned-mirror")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	gatePlan(t, root, []string{s.Entry.TaskID}, archiveRequirements())
	run, _, err := PrepareReviewRun(root, archiveInput([]string{s.Entry.TaskID}, "mirror-run", "PMQA"), nil, nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
		t.Fatal(err)
	}
	testassert.NoErr(t, MoveEntryTo(t, root, s.Entry.TaskID, "working"))
	testassert.NoErr(t, AbandonReviewRunWithTransaction(root, abandonRequest(run.RunID)))
	c = coordinatorReconcile(t, root, c)
	if m := c.Members[s.Entry.TaskID]; m.Review == nil || len(m.Review.Runs) != 0 {
		t.Fatalf("the mirror kept the abandoned run: %+v", m.Review)
	}
}

// MoveEntryTo moves a card to state with the plain entry move.
func MoveEntryTo(t *testing.T, root, id, state string) error {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	if s.Entry.State == state {
		return nil
	}
	_, err := MoveEntry(s.Entry, root, state)
	return err
}

func TestAbandonedStrayRunIsNotBoundByAResolution(t *testing.T) {
	s := defaultStrayBoard(t, "abandoned-stray")
	var lost ReviewRun
	withoutPlanPointer(t, s.root, s.ids, func() {
		run, _, err := PrepareReviewRun(s.root, strayRunInput(s.ids, strayBatchID, "stray-lost"), nil, nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		if lost, err = FinalizeReviewRun(s.root, run, structuredReport(emptyFindings())); err != nil {
			t.Fatal(err)
		}
	})
	testassert.Err(t, s.resolve(s.request(t, s.fixed())), "the unpublished stray run did not block the resolution")
	testassert.NoErr(t, AbandonReviewRunWithTransaction(s.root, ReviewAbandonRequest{RunID: lost.RunID, Decision: "d", Reason: "r"}))
	s.mustResolve(t)
	data, err := os.ReadFile(control(s.root, "groups", reviewControlGroup, "plan-history", s.plan, fmt.Sprintf("%d.json", s.revision(t))))
	testassert.NoErr(t, err)
	var history struct {
		Resolution ReviewBatchResolution `json:"resolution"`
	}
	testassert.NoErr(t, json.Unmarshal(data, &history))
	testassert.False(t, len(history.Resolution.Runs) != 1 || history.Resolution.Runs[0].RunID != s.run.RunID, "the resolution bound the abandoned run: %+v", history.Resolution.Runs)
}

// A historical batch outside the plan whose only run was abandoned has no run left:
// it is no unplanned batch, and nothing needs a resolution.
func TestAbandonedOnlyRunLeavesNoUnplannedBatch(t *testing.T) {
	s := &strayBoard{root: tempBoard(t)}
	s.ids = []string{gateCard(t, s.root, "only-stray")}
	s.plan = "plan-only-stray"
	p := ReviewPlan{Schema: 1, PlanID: s.plan, Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: s.ids, Batches: []ReviewPlanBatch{{BatchID: "b1", TaskIDs: s.ids, Base: strayFirst, TargetCommit: straySecond, Requirements: archiveRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(s.root, p))
	s.closeClean(t, "b1", strayFirst, straySecond, s.ids)
	var lost ReviewRun
	withoutPlanPointer(t, s.root, s.ids, func() {
		run, _, err := PrepareReviewRun(s.root, strayRunInput(s.ids, strayBatchID, "stray-only"), archiveRequirements(), nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		if lost, err = FinalizeReviewRun(s.root, run, structuredReport(emptyFindings())); err != nil {
			t.Fatal(err)
		}
	})
	testassert.Contains(t, s.problems(s.ids[0]), "unplanned execution batch: "+strayBatchID, "the stray batch is not reported before the abandon")
	testassert.NoErr(t, AbandonReviewRunWithTransaction(s.root, ReviewAbandonRequest{RunID: lost.RunID, Decision: "d", Reason: "r"}))
	testassert.NotContains(t, s.problems(s.ids[0]), "unplanned", "an abandoned run still makes an unplanned batch")
}

// The abandoned message names the run also when its members finished since, as
// the replacement run of the batch passed and the cards moved on.
func TestPrepareOfAnAbandonedRunSaysSoAfterTheMembersFinished(t *testing.T) {
	english(t)
	b := newAbandonBoard(t)
	run := b.unpublished(t, "finished-run")
	testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(run.RunID)))
	err := WithTransaction(b.root, LockScope{Tasks: []string{b.id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		return tx.Relocate(b.id, "done")
	})
	testassert.NoErr(t, err)
	_, _, err = PrepareReviewRun(b.root, archiveInput([]string{b.id}, run.RunID, "PMQA"), nil, nil, archiveOriginals(), "test")
	testassert.ErrContains(t, err, "abandoned", "the abandoned message is hidden by the member state")
}

// An abandoned run leaves the check and the completion gate, but a new plan and an
// added member still see the run record of a card: the admission of a card
// that ran outside every plan does not change.
func TestAbandonedRunStaysAnUnplannedRunForAddMembers(t *testing.T) {
	var run ReviewRun
	w := newMembersWorldWithPrePlan(t, "abandoned-join", false, func(root, second string) {
		in := archiveInput([]string{second}, "stray-lost", "PMQA")
		in.BatchID, in.Base, in.Commit = "stray", sha("b"), sha("c")
		var err error
		run, _, err = PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
			t.Fatal(err)
		}
	})
	testassert.NoErr(t, AbandonReviewRunWithTransaction(w.root, ReviewAbandonRequest{RunID: run.RunID, Decision: "d", Reason: "r"}))
	err := w.extend(ReviewPlanExtension{AddMembers: []string{w.second}})
	testassert.False(t, err == nil || !strings.Contains(err.Error(), w.second) || !strings.Contains(err.Error(), "stray"), "an abandoned run let its card join the plan: %v", err)
	if got, exists := w.planOf(t, w.second); exists {
		t.Fatalf("the card got a plan pointer: %s", got)
	}
}

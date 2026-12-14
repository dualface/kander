package board

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

type scanGateFixture struct {
	ids        []string
	closed     ReviewRun
	exempt     string
	exemptPlan ReviewPlan
}

func newScanGateFixture(t *testing.T, root string) scanGateFixture {
	t.Helper()
	var exempt []string
	for _, suffix := range []string{"a", "b", "c"} {
		id := standaloneScanGateCard(t, root, "scan-exempt-"+suffix)
		exemptReviewFixture(t, root, id)
		exempt = append(exempt, id)
	}
	closed := standaloneScanGateCard(t, root, "scan-closed")
	other := standaloneScanGateCard(t, root, "scan-other")
	open := standaloneScanGateCard(t, root, "scan-open")
	group := []string{gateCard(t, root, "scan-group-a"), gateCard(t, root, "scan-group-b")}
	run := scanFixtureReviewed(t, root, "closed", []string{closed})
	scanFixtureReviewed(t, root, "other", []string{other})
	scanFixtureReviewed(t, root, "group", group)
	scanFixturePlan(t, root, "open", []string{open})
	scanFixtureFill(t, root, 5, run)
	var p ReviewPlan
	testassert.NoErr(t, WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) (err error) {
		p, _, err = readTaskPlan(tx, exempt[0])
		return err
	}))
	return scanGateFixture{ids: append(append(exempt, closed, other, open), group...), closed: run, exempt: exempt[0], exemptPlan: p}
}

func standaloneScanGateCard(t *testing.T, root, slug string) string {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	text, err := setMetadata(readyText(s), FieldOwner, "codex")
	testassert.NoErr(t, err)
	text, err = setMetadata(text, FieldTaskBranch, "evidence")
	testassert.NoErr(t, err)
	id := s.Entry.TaskID
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if err := tx.Put(id, "spec.md", text); err != nil {
			return err
		}
		return tx.Relocate(id, "working")
	}))
	return id
}

func copyScanGateFixture(t *testing.T, base string) string {
	t.Helper()
	root := t.TempDir()
	testassert.NoErr(t, os.CopyFS(root, os.DirFS(base)))
	return root
}

func scanGateVariants() []string {
	return []string{"clean", "stray-file", "bad-name-dir", "missing-run-json", "malformed-json", "unknown-field",
		"identity-mismatch", "unplanned-run", "closed-run-changed", "foreign-member", "foreign-member-published",
		"plan-pointer-broken", "plan-invalid-member", "pending-record", "runs-symlink-member"}
}

func (f scanGateFixture) damage(t *testing.T, root, variant string) {
	t.Helper()
	const filler = "fill-0000"
	name := reviewRunName(f.closed.RunID)
	switch variant {
	case "clean":
	case "stray-file":
		scanFixtureWrite(t, root, "runs/stray", "stray")
	case "bad-name-dir":
		scanFixtureWrite(t, root, "runs/INVALID/placeholder", "placeholder")
	case "missing-run-json":
		testassert.NoErr(t, os.Remove(control(root, "groups", reviewControlGroup, reviewRunName(filler))))
	case "malformed-json":
		scanFixtureWrite(t, root, reviewRunName(filler), "{")
	case "unknown-field":
		scanFixtureWrite(t, root, reviewRunName(filler), `{"unknown":true}`)
	case "identity-mismatch":
		scanFixtureWrite(t, root, reviewRunName(filler), reviewJSON(f.closed))
	case "unplanned-run":
		run := f.closed
		run.RunID, run.BatchID, run.TaskIDs = filler, "unplanned", []string{f.exempt}
		scanFixtureWrite(t, root, reviewRunName(filler), reviewJSON(run))
	case "closed-run-changed":
		f.closed.DurationMS++
		scanFixtureWrite(t, root, name, reviewJSON(f.closed))
	case "foreign-member", "foreign-member-published":
		f.closed.TaskIDs = append(f.closed.TaskIDs, f.exempt)
		if variant == "foreign-member-published" {
			f.closed.Published = maps.Clone(f.closed.Published)
			f.closed.Published[f.exempt] = true
		}
		scanFixtureWrite(t, root, name, reviewJSON(f.closed))
	case "plan-pointer-broken":
		scanFixtureWrite(t, root, taskPlanName(f.exempt), "{")
	case "plan-invalid-member":
		f.exemptPlan.TaskIDs = append(f.exemptPlan.TaskIDs, "../invalid")
		scanFixtureWrite(t, root, planName(f.exemptPlan.PlanID), reviewJSON(f.exemptPlan))
	case "pending-record":
		s := transactionSnapshot(t, root, f.exempt)
		before := s.Text
		op := OperationRecord{Schema: 1, ID: "check-pending", Phase: "prepared", Revisions: map[string]uint64{f.exempt: s.Revision + 1},
			Files: []FileChange{{Path: filepath.Join("working", f.exempt, "spec.md"), Before: &before, After: before + "\n"}}}
		testassert.NoErr(t, writeOperation(root, control(root, "operations", "pending", op.ID+".json"), op, false))
	case "runs-symlink-member":
		if err := os.Symlink(control(root, "groups", reviewControlGroup, "runs", filler), control(root, "groups", reviewControlGroup, "runs", "linked")); err != nil {
			t.Skipf("creating symlinks: %v", err)
		}
	default:
		t.Fatalf("unknown variant %q", variant)
	}
}

func TestReviewScanLegacyEquivalence(t *testing.T) {
	base := tempBoard(t)
	f := newScanGateFixture(t, base)
	for _, variant := range append(scanGateVariants(), "no-runs", "empty-runs", "abandoned-run") {
		t.Run(variant, func(t *testing.T) {
			root := copyScanGateFixture(t, base)
			switch variant {
			case "no-runs", "empty-runs":
				path := control(root, "groups", reviewControlGroup, "runs")
				testassert.NoErr(t, os.RemoveAll(path))
				if variant == "empty-runs" {
					testassert.NoErr(t, os.Mkdir(path, 0o700))
				}
			case "abandoned-run":
				run := f.closed
				run.RunID, run.BatchID, run.TaskIDs = "fill-0000", "unplanned", []string{f.exempt}
				run.Abandonment = &ReviewAbandonment{}
				scanFixtureWrite(t, root, reviewRunName(run.RunID), reviewJSON(run))
			default:
				f.damage(t, root, variant)
			}
			testassert.NoErr(t, WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
				for range 2 {
					for _, id := range []string{f.closed.BatchID, "absent", "unplanned"} {
						b := ReviewBatch{BatchID: id}
						want, oldErr := legacyBatchRuns(tx, b)
						got, err := batchRuns(tx, b)
						testassert.CheckFalse(t, !reflect.DeepEqual(got, want) || scanError(err) != scanError(oldErr), "batch %s: got %v, %v; want %v, %v", id, got, err, want, oldErr)
					}
					for _, enforce := range []bool{false, true} {
						for _, skip := range []bool{false, true} {
							want, oldListed, oldErr := legacyUnplannedReviewRun(tx, f.exemptPlan, f.exemptPlan.TaskIDs, enforce, skip)
							got, listed, err := unplannedReviewRun(tx, f.exemptPlan, f.exemptPlan.TaskIDs, enforce, skip)
							testassert.CheckFalse(t, got != want || listed != oldListed || scanError(err) != scanError(oldErr), "enforce=%v, skip=%v: got %q,%v,%v; want %q,%v,%v", enforce, skip, got, listed, err, want, oldListed, oldErr)
						}
					}
				}
				return nil
			}))
		})
	}
}

func TestReviewGateBatchLegacyEquivalence(t *testing.T) {
	base := tempBoard(t)
	f := newScanGateFixture(t, base)
	for _, variant := range scanGateVariants() {
		t.Run(variant, func(t *testing.T) {
			root := copyScanGateFixture(t, base)
			f.damage(t, root, variant)
			for _, importHistory := range []bool{false, true} {
				current, legacy := CheckReviewGate, legacyCheckReviewGate
				if importHistory {
					current, legacy = checkImportReviewGate, legacyCheckImportReviewGate
				}
				got, want := current(root, f.ids), legacy(root, f.ids)
				testassert.CheckDeepEq(t, got, want, "gate import=%v: got %+v; want %+v", importHistory, got, want)
				gotCode, gotOut, gotLines, gotErr := checkBoard(root, nil, true, importHistory)
				wantCode, wantOut, wantLines, wantErr := legacyCheckBoard(root, nil, true, importHistory)
				slices.Sort(gotLines)
				slices.Sort(wantLines)
				testassert.CheckFalse(t, gotCode != wantCode || gotOut != wantOut || !slices.Equal(gotLines, wantLines) || scanError(gotErr) != scanError(wantErr), "board import=%v: got %d, %q, %q, %v; want %d, %q, %q, %v", importHistory, gotCode, gotOut, gotLines, gotErr, wantCode, wantOut, wantLines, wantErr)
				testassert.CheckFalse(t, variant == "clean" && (gotCode != 0 || len(got) != 0 || len(gotLines) != 0 || gotErr != nil), "clean fixture must pass: %d, %v, %v, %v", gotCode, got, gotLines, gotErr)
				testassert.CheckFalse(t, variant == "pending-record" && (len(got) != 1 || got[0].Path != f.exempt || !strings.Contains(got[0].Message, "check-pending")), "pending record should affect only its card: %+v", got)
			}
		})
	}
}

func scanError(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func listedScanFixtureNames(t *testing.T, root string) []string {
	t.Helper()
	entries, err := fs.ListDirectory(root, control(root, "groups", reviewControlGroup, "runs"))
	testassert.NoErr(t, err)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, reviewRunName(entry.Name))
	}
	return names
}

// These reference paths are copied from v2 at 32c18b75. The gate loops still
// call the current validator. The separate scan equivalence tests cover it.

func legacyBatchRuns(tx *Transaction, b ReviewBatch) ([]ReviewRun, error) {
	entries, err := fs.ListDirectory(tx.root, control(tx.root, "groups", reviewControlGroup, "runs"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []ReviewRun
	for _, entry := range entries {
		if !ValidReviewID(entry.Name) || entry.Kind != fs.KindDirectory {
			return nil, reviewError("invalid run entry")
		}
		var run ReviewRun
		exists, err := readReviewJSON(tx, reviewRunName(entry.Name), &run)
		if err != nil {
			return nil, err
		}
		if !exists || run.RunID != entry.Name {
			return nil, reviewError("invalid run identity")
		}
		if run.BatchID == b.BatchID {
			result = append(result, run)
		}
	}
	slices.SortFunc(result, func(a, b ReviewRun) int { return strings.Compare(a.RunID, b.RunID) })
	return result, nil
}

func legacyUnplannedReviewRun(tx *Transaction, p ReviewPlan, ids []string, enforce, skipAbandoned bool) (batch string, listed bool, err error) {
	planned := map[string]bool{}
	for _, b := range p.Batches {
		planned[b.BatchID] = true
	}
	entries, err := fs.ListDirectory(tx.root, control(tx.root, "groups", reviewControlGroup, "runs"))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	for _, entry := range entries {
		if !ValidReviewID(entry.Name) || entry.Kind != fs.KindDirectory {
			return "", true, reviewError("invalid run entry")
		}
		var run ReviewRun
		ok, e := readReviewJSON(tx, reviewRunName(entry.Name), &run)
		if e != nil {
			return "", true, e
		}
		if !ok {
			return "", true, reviewError("missing run")
		}
		if skipAbandoned && reviewRunAbandoned(run) {
			continue
		}
		for _, id := range ids {
			if enforce && containsID(run.TaskIDs, id) && !planned[run.BatchID] && resolvedBatch(p, run.BatchID) == nil {
				return run.BatchID, true, nil
			}
		}
	}
	return "", true, nil
}

func legacyCheckImportReviewGate(root string, ids []string) (problems []Problem) {
	for _, id := range ids {
		var problem *Problem
		scope, err := reviewGateScope(root, id, false)
		if err == nil {
			scope.ReadOnly = true
			err = WithTransaction(root, scope, func(tx *Transaction) error {
				_, err := validateTaskReviewMode(tx, id, false, true)
				if err != nil {
					found := reviewProblem(tx, id, err.Error(), err)
					problem = &found
				}
				return err
			})
		}
		if err != nil {
			if problem == nil {
				problem = &Problem{Path: id, Message: err.Error()}
			}
			problems = append(problems, *problem)
		}
	}
	return problems
}

func legacyCheckReviewGate(root string, ids []string) []Problem {
	var problems []Problem
	for _, id := range ids {
		if _, err := ReviewTaskProgress(root, id); err != nil {
			problems = append(problems, Problem{Path: id, Message: err.Error()})
		}
	}
	return problems
}

func legacyCollectBoardProblems(root string, taskIDs []string, includeAll, importHistory bool) (Board, []Problem, error) {
	var err error
	skipStates := map[string]struct{}{}
	if !includeAll {
		skipStates = deferredCheckStates
	}
	var board Board
	if len(taskIDs) > 0 {
		board, err = ScanTargets(root, taskIDs)
	} else {
		board, err = Scan(root)
	}
	if err != nil {
		return Board{}, nil, err
	}
	var allProblems []Problem
	if len(taskIDs) > 0 {
		allProblems = append(allProblems, board.Problems...)
	} else {
		for _, problem := range board.Problems {
			if problemInCheckScope(root, problem, includeAll) {
				allProblems = append(allProblems, problem)
			}
		}
	}
	for _, entry := range board.Entries {
		if len(taskIDs) == 0 && !includeAll {
			if _, skip := deferredCheckStates[entry.State]; skip {
				continue
			}
		}
		text, e := board.Document(entry.TaskID)
		if e != nil {
			// The dependency pass below aggregates this document error once.
			continue
		}
		if _, e = taskSize(entry, text); e != nil {
			allProblems = append(allProblems, Problem{Path: entry.Path, Message: e.Error()})
		} else if entry.IsDirectory() && len(fieldLines(text, FieldSize)) == 0 {
			allProblems = append(allProblems, Problem{Path: entry.Path, Message: t("board.size_missing", entry.TaskID)})
		}
	}
	reviewTasks := []string{}
	for id, entry := range board.Entries {
		if len(taskIDs) == 0 && !includeAll {
			if _, skip := deferredCheckStates[entry.State]; skip {
				continue
			}
		}
		if _, e := board.Document(id); e == nil {
			reviewTasks = append(reviewTasks, id)
		}
	}
	reviewProblems, reviewErr := CheckReviewEvidence(root, reviewTasks)
	if reviewErr != nil {
		allProblems = append(allProblems, Problem{Path: root, Message: reviewErr.Error()})
	}
	allProblems = append(allProblems, reviewProblems...)
	if importHistory {
		allProblems = append(allProblems, legacyCheckImportReviewGate(root, reviewTasks)...)
	} else {
		allProblems = append(allProblems, legacyCheckReviewGate(root, reviewTasks)...)
	}
	dependencyBoard := board
	if len(taskIDs) > 0 {
		dependencyBoard, err = Scan(root)
		if err != nil {
			return Board{}, nil, err
		}
	}
	var selected map[string]struct{}
	if len(taskIDs) > 0 {
		selected = map[string]struct{}{}
		for id := range board.Entries {
			selected[id] = struct{}{}
		}
	}
	allProblems = append(allProblems, dependencyProblems(dependencyBoard, selected, skipStates)...)
	allProblems = append(allProblems, contractProblems(board)...)
	allProblems = append(allProblems, integrationTargetProblems(board, dependencyBoard, includeAll || len(taskIDs) > 0)...)
	return board, allProblems, nil
}

func legacyCheckBoard(root string, taskIDs []string, includeAll, importHistory bool) (code int, stdout string, stderr []string, err error) {
	board, allProblems, err := legacyCollectBoardProblems(root, taskIDs, includeAll, importHistory)
	if err != nil {
		return 1, "", nil, err
	}
	checked := 0
	if len(taskIDs) > 0 || includeAll {
		checked = len(board.Entries)
	} else {
		for _, entry := range board.Entries {
			if _, skip := deferredCheckStates[entry.State]; !skip {
				checked++
			}
		}
	}
	// A compaction line is information: a lookup that failed is one more
	// problem, never the loss of the summary and the other diagnostics.
	notes, err := compactionNotes(root, board, taskIDs, includeAll)
	if err != nil && !slices.ContainsFunc(allProblems, func(p Problem) bool { return p.Message == err.Error() }) {
		allProblems = append(allProblems, Problem{Path: root, Message: err.Error()})
	}
	for _, problem := range allProblems {
		stderr = append(stderr, t("board.invalid", problem.Message))
	}
	if len(allProblems) > 0 {
		return 1, t(
			"board.checked_valid_invalid", itoa(checked), itoa(len(allProblems)),
		) + "\n" + notes, stderr, nil
	}
	return 0, t("board.ok_tasks", itoa(checked)) + "\n" + notes, nil, nil
}

// twinRuns publishes two parallel successful PMQA runs on the same commit and
// reviewer, both without findings.
func twinRuns(t *testing.T, root string, id string) (ReviewRun, ReviewRun) {
	t.Helper()
	gatePlan(t, root, []string{id}, archiveRequirements())
	a := gateRun(t, root, archiveInput([]string{id}, "twin-a", "PMQA"), emptyFindings())
	assignGate(t, root, a, map[string][]string{})
	b := gateRun(t, root, archiveInput([]string{id}, "twin-b", "PMQA"), emptyFindings())
	assignGate(t, root, b, map[string][]string{})
	return a, b
}

func supersedeRequest(t *testing.T, root string, conclusion ReviewRun, superseded map[string]ReviewSupersededRun) (ReviewBatchView, ReviewCloseRequest) {
	t.Helper()
	v, err := ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	return v, ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(conclusion)}, SupersededRuns: superseded}
}

func closeWith(t *testing.T, root string, v ReviewBatchView, r ReviewCloseRequest) (ReviewClosure, []ReviewGitEdge, error) {
	t.Helper()
	edges, _, err := ReviewClosureEdges(v, r)
	if err != nil {
		return ReviewClosure{}, nil, err
	}
	c, err := CloseReviewBatch(root, r, ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})
	return c, edges, err
}

// advanceAndRun advances the batch to target and publishes an incremental PMQA
// run after previous on it.
func advanceAndRun(t *testing.T, root, id string, previous ReviewRun, runID, target string, revision uint64) ReviewRun {
	t.Helper()
	testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: revision, Advance: ReviewAdvance{PreviousTarget: previous.Commit, Target: target, Reason: "member fix", Deliveries: map[string]string{target: id}}}))
	return incrementalRun(t, root, id, previous, runID)
}

func incrementalRun(t *testing.T, root, id string, previous ReviewRun, runID string) ReviewRun {
	t.Helper()
	v, err := ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	input := archiveInput([]string{id}, runID, "PMQA")
	input.PreviousRunID, input.ReviewedCommit, input.Commit = previous.RunID, previous.Commit, v.Batch.TargetCommit
	run := gateRun(t, root, input, emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	return run
}

func TestSupersededTwinRunClosesBatch(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "twin-close")
	a, b := twinRuns(t, root, id)

	v, r := supersedeRequest(t, root, a, nil)
	_, _, err := ReviewClosureEdges(v, r)
	testassert.Err(t, err, "unlinked twin closed without superseded_runs")
	for _, want := range []string{b.RunID, a.RunID, "superseded_runs"} {
		testassert.Contains(t, err.Error(), want, "close error lacks %q: %v", want, err)
	}

	// Conclude on a later commit so the superseded edge differs from every edge
	// the conclusion chain produces by itself.
	c := advanceAndRun(t, root, id, a, "twin-c", strings.Repeat("c", 40), 1)
	v, r = supersedeRequest(t, root, c, map[string]ReviewSupersededRun{b.RunID: {Replacement: c.RunID, Basis: "parallel duplicate of twin-a"}})
	_, edges, err := closeWith(t, root, v, r)
	testassert.NoErr(t, err)
	testassert.True(t, slices.Contains(edges, ReviewGitEdge{Ancestor: b.Commit, Descendant: c.Commit}), "superseded edge missing: %v", edges)
	p, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || p.Status != "closed", "progress after supersede close: %+v %v", p, err)
}

func TestSupersededRunsRejectInvalidEntries(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "twin-reject")
	a, b := twinRuns(t, root, id)
	other := gateCard(t, root, "twin-other")
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-other", Author: "coordinator", Basis: "second batch fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{other}, Batches: []ReviewPlanBatch{{BatchID: "other", TaskIDs: []string{other}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: archiveRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	foreignInput := archiveInput([]string{other}, "foreign", "PMQA")
	foreignInput.BatchID = "other"
	foreign := gateRun(t, root, foreignInput, emptyFindings())
	failedInput := archiveInput([]string{id}, "failed", "PMQA")
	failed, _, err := PrepareReviewRun(root, failedInput, nil, nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	failed.LaunchStatus, failed.ExecutionStatus, failed.ExitCode, failed.FailureReason = "started", "failed", 1, "fixture failure"
	if _, err = FinalizeReviewRun(root, failed, nil); err != nil {
		t.Fatal(err)
	}
	publishRun(t, root, failed.RunID)
	third := gateRun(t, root, archiveInput([]string{id}, "twin-third", "PMQA"), emptyFindings())
	assignGate(t, root, third, map[string][]string{})
	cases := map[string]map[string]ReviewSupersededRun{
		"other batch":           {b.RunID: {Replacement: a.RunID, Basis: "dup"}, foreign.RunID: {Replacement: a.RunID, Basis: "dup"}},
		"failed run":            {b.RunID: {Replacement: a.RunID, Basis: "dup"}, third.RunID: {Replacement: a.RunID, Basis: "dup"}, failed.RunID: {Replacement: a.RunID, Basis: "dup"}},
		"chain run":             {b.RunID: {Replacement: a.RunID, Basis: "dup"}, third.RunID: {Replacement: a.RunID, Basis: "dup"}, a.RunID: {Replacement: a.RunID, Basis: "dup"}},
		"replacement off chain": {b.RunID: {Replacement: third.RunID, Basis: "dup"}, third.RunID: {Replacement: a.RunID, Basis: "dup"}},
		"empty basis":           {b.RunID: {Replacement: a.RunID, Basis: " "}, third.RunID: {Replacement: a.RunID, Basis: "dup"}},
	}
	for name, superseded := range cases {
		t.Run(name, func(t *testing.T) {
			v, r := supersedeRequest(t, root, a, superseded)
			r.ResolvedFailures = map[string]string{failed.RunID: a.RunID}
			testassert.Err(t, testassert.ErrOf3(ReviewClosureEdges(v, r)), "invalid superseded_runs accepted")
		})
	}
	v, r := supersedeRequest(t, root, a, map[string]ReviewSupersededRun{b.RunID: {Replacement: a.RunID, Basis: "dup"}, third.RunID: {Replacement: a.RunID, Basis: "dup"}})
	r.ResolvedFailures = map[string]string{failed.RunID: a.RunID}
	testassert.NoErr(t, testassert.ErrOf3(ReviewClosureEdges(v, r)), "valid request rejected")
}

func TestSupersededRunRejectsReviewerSwitch(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "twin-reviewer")
	gatePlan(t, root, []string{id}, archiveRequirements())
	a := gateRun(t, root, archiveInput([]string{id}, "pm-a", "PMQA"), emptyFindings())
	assignGate(t, root, a, map[string][]string{})
	other := archiveInput([]string{id}, "pm-other-reviewer", "PMQA")
	other.Reviewer = "claude"
	b := gateRun(t, root, other, emptyFindings())
	assignGate(t, root, b, map[string][]string{})
	v, r := supersedeRequest(t, root, a, map[string]ReviewSupersededRun{b.RunID: {Replacement: a.RunID, Basis: "dup"}})
	testassert.ErrContains(t, testassert.ErrOf3(ReviewClosureEdges(v, r)), "twin", "reviewer switch accepted as duplicate")
}

func TestSupersededRunRejectsCrossRoleReplacement(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "twin-role")
	gatePlan(t, root, []string{id}, map[string]string{"PMQA": "required", "Security": "required"})
	a := gateRun(t, root, archiveInput([]string{id}, "pm-a", "PMQA"), emptyFindings())
	assignGate(t, root, a, map[string][]string{})
	sec := gateRun(t, root, archiveInput([]string{id}, "sec", "Security"), emptyFindings())
	assignGate(t, root, sec, map[string][]string{})
	secTwin := gateRun(t, root, archiveInput([]string{id}, "sec-twin", "Security"), emptyFindings())
	assignGate(t, root, secTwin, map[string][]string{})
	v, err := ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(a), "Security": passRole(sec)}}
	r.SupersededRuns = map[string]ReviewSupersededRun{secTwin.RunID: {Replacement: sec.RunID, Basis: "dup"}}
	testassert.NoErr(t, testassert.ErrOf3(ReviewClosureEdges(v, r)), "same-role replacement rejected")
	r.SupersededRuns = map[string]ReviewSupersededRun{secTwin.RunID: {Replacement: a.RunID, Basis: "dup"}}
	testassert.ErrContains(t, testassert.ErrOf3(ReviewClosureEdges(v, r)), "replacement", "cross-role replacement accepted")
}

func TestSupersededBranchMustMatchConclusion(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "twin-branch")
	a0, b0 := twinRuns(t, root, id)
	a1 := advanceAndRun(t, root, id, a0, "a1", strings.Repeat("c", 40), 1)
	b1 := incrementalRun(t, root, id, b0, "b1")
	branch := map[string]ReviewSupersededRun{b0.RunID: {Replacement: a0.RunID, Basis: "dup"}, b1.RunID: {Replacement: a1.RunID, Basis: "dup"}}
	v, r := supersedeRequest(t, root, a1, branch)
	testassert.NoErr(t, testassert.ErrOf3(ReviewClosureEdges(v, r)), "branch at the conclusion's commit rejected")
	a2 := advanceAndRun(t, root, id, a1, "a2", strings.Repeat("d", 40), 2)
	branch[b1.RunID] = ReviewSupersededRun{Replacement: a2.RunID, Basis: "dup"}
	v, r = supersedeRequest(t, root, a2, branch)
	testassert.ErrContains(t, testassert.ErrOf3(ReviewClosureEdges(v, r)), b1.RunID, "branch behind the conclusion accepted")
}

func TestSupersededTwinWithFixedMustFixClosesThroughIncrementalRun(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "twin-fixed")
	gatePlan(t, root, []string{id}, archiveRequirements())
	a := gateRun(t, root, archiveInput([]string{id}, "twin-a", "PMQA"), emptyFindings())
	assignGate(t, root, a, map[string][]string{})
	f := ReviewFinding{ID: "PM-01", Tier: "high", Text: "缺陷", Evidence: "x:1"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f}
	b := gateRun(t, root, archiveInput([]string{id}, "twin-b", "PMQA"), findings)
	testassert.ErrContains(t, testassert.ErrOf(ReadReviewBatchView(root, "batch")), b.RunID, "superseded run without assignment aggregated")

	assignGate(t, root, b, map[string][]string{f.ID: {id}})
	fix := strings.Repeat("c", 40)
	d := ReviewDisposition{RecordID: "fix", RunID: b.RunID, FindingID: f.ID, BatchID: "batch", TaskID: id, Author: "codex", ReportHash: b.Hashes["report.md"], Original: f.Text, Status: "fixed", Basis: "实际修复", FixCommit: fix, Verification: "复现测试通过"}
	testassert.NoErr(t, SubmitReviewDisposition(root, d, transactionSnapshot(t, root, id).Revision))
	testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: a.Commit, Target: fix, Reason: "member fix", Deliveries: map[string]string{fix: id}}}))
	v, r := supersedeRequest(t, root, a, map[string]ReviewSupersededRun{b.RunID: {Replacement: a.RunID, Basis: "dup"}})
	// Concluding with the twin claims the fix is an ancestor of the reviewed
	// commit, which Git verification refuses; a later run must conclude.
	if edges, _, err := ReviewClosureEdges(v, r); err != nil || !slices.Contains(edges, ReviewGitEdge{Ancestor: fix, Descendant: a.Commit}) {
		t.Fatalf("fixed must-fix lost its ancestry claim: %v %v", edges, err)
	}

	input := archiveInput([]string{id}, "twin-c", "PMQA")
	input.PreviousRunID, input.ReviewedCommit, input.Commit = a.RunID, a.Commit, fix
	c := gateRun(t, root, input, emptyFindings())
	assignGate(t, root, c, map[string][]string{})
	v, r = supersedeRequest(t, root, c, map[string]ReviewSupersededRun{b.RunID: {Replacement: c.RunID, Basis: "parallel duplicate of twin-a"}})
	testassert.NoErr(t, testassert.ErrOf3(closeWith(t, root, v, r)))
}

func TestClosureWithoutSupersededRunsKeepsStoredBytes(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "closure-bytes")
	gatePlan(t, root, []string{id}, archiveRequirements())
	run := gateRun(t, root, archiveInput([]string{id}, "only", "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
	s := transactionSnapshot(t, root, id)
	data, err := os.ReadFile(filepath.Join(s.Entry.Path, "reviews", "batches", "batch", "closed.json"))
	testassert.NoErr(t, err)
	stored, err := readClosure(root, "batch")
	testassert.NoErr(t, err)
	if legacy := legacyClosureJSON(stored); string(data) != legacy {
		t.Fatalf("closure bytes differ from the pre-superseded_runs format:\n%s\n%s", data, legacy)
	}
	p, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || p.Status != "closed" || p.NextActions != nil, "progress %+v %v", p, err)
	if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
		t.Fatalf("gate problems %v", problems)
	}
	if problems, err := CheckReviewEvidence(root, []string{id}); err != nil || len(problems) > 0 {
		t.Fatalf("evidence problems %v %v", problems, err)
	}
}

func TestProgressReportsDuplicateChainHeads(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "progress-heads")
	gatePlan(t, root, []string{id}, archiveRequirements())
	a := gateRun(t, root, archiveInput([]string{id}, "head-a", "PMQA"), emptyFindings())
	p, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || p.NextActions != nil, "single head reported: %+v %v", p, err)
	b := gateRun(t, root, archiveInput([]string{id}, "head-b", "PMQA"), emptyFindings())
	p, err = ReviewTaskProgress(root, id)
	testassert.NoErr(t, err)
	want := []ReviewNextAction{{Action: "supersede-duplicate-runs", BatchID: "batch", Role: "PMQA", RunIDs: []string{a.RunID, b.RunID}}}
	testassert.DeepEq(t, p.NextActions, want, "next actions %+v", p.NextActions)
}

// legacyCloseRequest and legacyClosure mirror the closure schema before
// superseded_runs existed; encoding through them yields the old stored bytes.
type legacyCloseRequest struct {
	Mechanical       []ReviewMechanicalAssessment    `json:"mechanical,omitempty"`
	BatchID          string                          `json:"batch_id"`
	ExpectedRevision uint64                          `json:"expected_revision"`
	ViewHash         string                          `json:"view_hash"`
	Author           string                          `json:"author"`
	Roles            map[string]ReviewRoleConclusion `json:"roles"`
	ResolvedFailures map[string]string               `json:"resolved_failures"`
	Opinions         []ReviewOpinion                 `json:"opinions"`
}
type legacyClosure struct {
	Schema       int                `json:"schema"`
	PlanID       string             `json:"plan_id"`
	BatchID      string             `json:"batch_id"`
	TargetCommit string             `json:"target_commit"`
	Request      legacyCloseRequest `json:"request"`
	Git          ReviewGitEvidence  `json:"git"`
	RoleStatuses map[string]string  `json:"role_statuses"`
	View         ReviewBatchView    `json:"view"`
	ClosedAt     string             `json:"closed_at"`
}

func legacyClosureJSON(c ReviewClosure) string {
	r := c.Request
	return reviewJSON(legacyClosure{Schema: c.Schema, PlanID: c.PlanID, BatchID: c.BatchID, TargetCommit: c.TargetCommit, Request: legacyCloseRequest{Mechanical: r.Mechanical, BatchID: r.BatchID, ExpectedRevision: r.ExpectedRevision, ViewHash: r.ViewHash, Author: r.Author, Roles: r.Roles, ResolvedFailures: r.ResolvedFailures, Opinions: r.Opinions}, Git: c.Git, RoleStatuses: c.RoleStatuses, View: c.View, ClosedAt: c.ClosedAt})
}

func readClosure(root, batch string) (c ReviewClosure, err error) {
	err = WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		_, e := readReviewJSON(tx, closureName(batch), &c)
		return e
	})
	return
}

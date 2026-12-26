package board

import (
	"regexp"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

var recordStart = regexp.MustCompile(`(?m)^( *)"submitted_revision": `)

func withStoredAuthorization(t *testing.T, text string) string {
	t.Helper()
	out := recordStart.ReplaceAllString(text, "$1\"authorization\": {\n$1  \"dispatch_id\": \"dispatch-1\",\n$1  \"epoch\": 3\n$1},\n$0")
	testassert.NotEq(t, out, text, "no disposition record in the document")
	return out
}

func storedAuthorizationClosure(t *testing.T) (root, id string, documents map[string]string) {
	t.Helper()
	root, id, _ = seedGateBoard(t, "stored-authorization", archiveRequirements())
	finding := ReviewFinding{ID: "PMQA-01", Tier: "medium", Text: "原始发现", Evidence: "a.go:1"}
	run := gateRun(t, root, archiveInput([]string{id}, "stored", "PMQA"), ReviewFindings{Findings: []ReviewFinding{finding}, NonBlocking: []ReviewFinding{}})
	assignGate(t, root, run, map[string][]string{finding.ID: {id}})
	record := gateRecord(t, root, run, id, finding, "rejected")
	mustPublishDisposition(t, root, "batch")
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
	testassert.NoErr(t, boardRenamePath(boardCardPath(root, "working", id), boardCardPath(root, "done", id)))

	card := boardCardPath(root, "done", id) + "/reviews/"
	view := card + "batches/batch/disposition.json"
	oldHash := ReviewDigest([]byte(boardReadPath(t, view)))
	documents = map[string]string{}
	for _, path := range []string{reviewPath(root, ledgerName(run.RunID)), card + run.RunID + "/dispositions/" + record.RecordID + ".json", view} {
		documents[path] = withStoredAuthorization(t, boardReadPath(t, path))
	}
	for _, path := range []string{reviewPath(root, closureName("batch")), card + "batches/batch/closed.json"} {
		text := withStoredAuthorization(t, boardReadPath(t, path))
		documents[path] = strings.ReplaceAll(text, oldHash, ReviewDigest([]byte(documents[view])))
	}
	for path, text := range documents {
		boardWritePath(t, path, text)
	}
	return root, id, documents
}

func boardCardPath(root, state, id string) string { return root + "/" + state + "/" + id }

func TestCheckReadsClosureWithStoredAuthorization(t *testing.T) {
	t.Parallel()
	root, id, documents := storedAuthorizationClosure(t)
	for _, ids := range [][]string{nil, {id}} {
		code, _, diagnostics, err := CheckBoard(root, ids, true)
		testassert.NoErr(t, err)
		testassert.False(t, code != 0 || len(diagnostics) != 0, "check %v: %d %v", ids, code, diagnostics)
	}
	for path, text := range documents {
		testassert.Eq(t, boardReadPath(t, path), text, "check rewrote %s", path)
	}
}

func TestStoredAuthorizationClosureKeepsBytesAndDigest(t *testing.T) {
	t.Parallel()
	root, _, documents := storedAuthorizationClosure(t)
	raw := documents[reviewPath(root, closureName("batch"))]
	var closure ReviewClosure
	testassert.NoErr(t, DecodeReviewJSON([]byte(raw), &closure))
	testassert.Eq(t, reviewJSON(closure), raw)
	testassert.Eq(t, ReviewViewDigest(closure.View), closure.Request.ViewHash)
}

func TestSubmitRefusesStoredOnlyAuthorization(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t, "PMQA")
	f.assign(t)
	ledger := reviewPath(f.root, ledgerName(f.run.RunID))
	refuse := func(d ReviewDisposition) {
		t.Helper()
		before, revision := boardReadPath(t, ledger), transactionSnapshot(t, f.root, f.a).Revision
		d.Authorization = &ExecutionAuthorization{DispatchID: "dispatch-1", Epoch: 3}
		testassert.ErrContains(t, f.submit(t, d), "authorization")
		testassert.Eq(t, boardReadPath(t, ledger), before, "a refused record reached the ledger")
		testassert.Eq(t, transactionSnapshot(t, f.root, f.a).Revision, revision)
	}
	plain := f.recordOf("plain", f.a, f.nonGate, "rejected")
	refuse(plain)
	testassert.NoErr(t, f.submit(t, plain))

	deadEndExit(t, f.root, f.a, "trash")
	exclusion, ok := deadEndExclusion(t, f.root, f.a)
	testassert.True(t, ok, "the exit wrote no exclusion")
	withdrawn := f.recordOf("withdrawn", f.a, f.gate, "withdrawn")
	withdrawn.Withdrawal = &ReviewWithdrawal{ExclusionID: exclusion.ExclusionID, Decision: "decision-2"}
	refuse(withdrawn)
	testassert.NoErr(t, f.submit(t, withdrawn))
}

type checkedBoard struct {
	code                  int
	output                string
	diagnostics, warnings []string
}

func checkWithWarnings(t *testing.T, root string, ids []string) checkedBoard {
	t.Helper()
	var c checkedBoard
	testassert.NoErr(t, testStoreRead(root, func(r *ReadTx) error {
		var err error
		c.code, c.output, c.diagnostics, c.warnings, err = r.CheckBoard(ids, true)
		return err
	}))
	return c
}

func moveGateCard(t *testing.T, root, id, state string) {
	t.Helper()
	testassert.NoErr(t, boardRenamePath(boardCardPath(root, "working", id), boardCardPath(root, state, id)))
}

func storeSharedMismatch(t *testing.T, root string, ids, members []string) string {
	t.Helper()
	id := historicalPlan(t, root, ids[:1], noReviewRequirements()).PlanID
	testassert.NoErr(t, WithTransaction(root, reviewScope(ids, false), func(tx *Transaction) error {
		var plan ReviewPlan
		if _, err := readReviewJSON(tx, planName(id), &plan); err != nil {
			return err
		}
		plan.TaskIDs, plan.Batches[0].TaskIDs, plan.Batches[0].TargetCommit = ids, members, sha("c")
		for _, task := range ids {
			card, err := tx.Snapshot(task)
			if err != nil {
				return err
			}
			plan.Cycles[task] = planCycle(card)
		}
		for _, task := range ids {
			if err := tx.PutGroup(reviewControlGroup, taskPlanName(task), reviewJSON(map[string]string{"plan_id": id})); err != nil {
				return err
			}
			if err := tx.PutGroup(reviewControlGroup, "tracked-cycles/"+task+".json", reviewJSON(map[string]string{"cycle": plan.Cycles[task]})); err != nil {
				return err
			}
			if err := tx.Put(task, "reviews/plan.json", reviewJSON(plan)); err != nil {
				return err
			}
		}
		var batch ReviewBatch
		if _, err := readReviewJSON(tx, reviewBatchName("batch"), &batch); err != nil {
			return err
		}
		batch.TaskIDs, batch.TargetCommit = members, sha("c")
		if err := tx.PutGroup(reviewControlGroup, reviewBatchName("batch"), reviewJSON(batch)); err != nil {
			return err
		}
		return tx.PutGroup(reviewControlGroup, planName(id), reviewJSON(plan))
	}))
	mustCloseNA(t, root, "batch")
	driftPlanTarget(t, root, ids, id, "batch", sha("b"))
	return "plan target " + sha("b") + " != batch target " + sha("c") + " for batch"
}

func mismatchedPair(t *testing.T) (root, first, second, mismatch string) {
	t.Helper()
	root = memBoard(t)
	first, second = gateCard(t, root, "mismatch-first"), gateCard(t, root, "mismatch-second")
	ids := []string{first, second}
	return root, first, second, storeSharedMismatch(t, root, ids, ids)
}

func TestCheckGradesTargetMismatchByCardStates(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"done", "archived", "trash"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			root, first, second, mismatch := mismatchedPair(t)
			moveGateCard(t, root, first, "done")
			moveGateCard(t, root, second, state)
			c := checkWithWarnings(t, root, nil)
			testassert.False(t, c.code != 0 || len(c.diagnostics) != 0, "%d %v", c.code, c.diagnostics)
			testassert.Len(t, c.warnings, 2, "%v", c.warnings)
			for i, id := range []string{first, second} {
				testassert.False(t, !strings.HasPrefix(c.warnings[i], id+": ") || !strings.Contains(c.warnings[i], mismatch), "%s: %q", id, c.warnings[i])
			}
			testassert.Contains(t, c.output, warningCountLine(2))
		})
	}
	for _, state := range []string{"backlog", "todo", "working", "handed_off", "review"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			root, first, second, mismatch := mismatchedPair(t)
			moveGateCard(t, root, first, "done")
			if state != "working" {
				moveGateCard(t, root, second, state)
			}
			for _, ids := range [][]string{nil, {first}, {second}} {
				c := checkWithWarnings(t, root, ids)
				testassert.False(t, c.code != 1 || len(c.warnings) != 0 || !strings.Contains(strings.Join(c.diagnostics, "\n"), mismatch), "check %v: %d %v %v", ids, c.code, c.warnings, c.diagnostics)
			}
		})
	}
}

func warningCountLine(n int) string { return t("check.warning_count", itoa(n)) }

func TestCheckGradesTargetMismatchByCheckedCardOutsideTheBatch(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	member, peer := gateCard(t, root, "batch-member"), gateCard(t, root, "plan-peer")
	storeSharedMismatch(t, root, []string{member, peer}, []string{member})
	moveGateCard(t, root, member, "done")

	c := checkWithWarnings(t, root, []string{member})
	testassert.False(t, c.code != 0 || len(c.warnings) != 1, "batch member: %d %v %v", c.code, c.warnings, c.diagnostics)
	c = checkWithWarnings(t, root, []string{peer})
	testassert.False(t, c.code != 1 || len(c.warnings) != 0, "active peer: %d %v %v", c.code, c.warnings, c.diagnostics)
}

func TestCheckListsWarningsAndErrorsTogether(t *testing.T) {
	t.Parallel()
	root, id, plan := seedGateBoard(t, "mismatched", archiveRequirements())
	mismatchedRun := gateRun(t, root, archiveInput([]string{id}, "mismatched-run", "PMQA"), emptyFindings())
	assignGate(t, root, mismatchedRun, map[string][]string{})
	testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: sha("b"), Target: sha("c"), Reason: "member fix", Deliveries: map[string]string{sha("c"): id}}}))
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(mismatchedRun)})))
	driftPlanTarget(t, root, []string{id}, plan.PlanID, "batch", sha("b"))
	moveGateCard(t, root, id, "done")

	clean := checkWithWarnings(t, root, nil)
	testassert.False(t, clean.code != 0 || len(clean.warnings) != 1 || len(clean.diagnostics) != 0, "the evidence and gate checks give one warning: %d %v %v", clean.code, clean.warnings, clean.diagnostics)

	damaged := gateCard(t, root, "damaged")
	testassert.NoErr(t, CreateReviewPlan(root, ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-damaged", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{damaged}, Batches: []ReviewPlanBatch{{BatchID: "damaged", TaskIDs: []string{damaged}, Base: sha("a"), TargetCommit: sha("b"), Requirements: archiveRequirements()}}}))
	input := archiveInput([]string{damaged}, "damaged-run", "PMQA")
	input.BatchID = "damaged"
	run := gateRun(t, root, input, emptyFindings())
	moveGateCard(t, root, damaged, "done")
	boardWritePath(t, boardCardPath(root, "done", damaged)+"/reviews/"+run.RunID+"/report.md", "tampered\n")

	c := checkWithWarnings(t, root, nil)
	testassert.Eq(t, c.code, 1)
	testassert.DeepEq(t, c.warnings, clean.warnings)
	joined := strings.Join(c.diagnostics, "\n")
	testassert.False(t, !strings.Contains(joined, damaged) || !strings.Contains(joined, "report.md: hash mismatch") || strings.Contains(joined, "plan target"), "%s", joined)
	testassert.Contains(t, c.output, warningCountLine(1))
}

func TestCheckReportsDamageOfTheRunThatHasATargetMismatch(t *testing.T) {
	t.Parallel()
	finding := ReviewFinding{ID: "PMQA-01", Tier: "medium", Text: "finding", Evidence: "a.go:1"}
	for _, c := range []struct {
		name, want string
		schema     int
		damage     func(t *testing.T, root, card, run string)
	}{
		{"card copy", "report.md: hash mismatch", 0, func(t *testing.T, _, card, run string) {
			boardWritePath(t, card+"/reviews/"+run+"/report.md", "tampered\n")
		}},
		{"stored original", "report.md: hash mismatch", 0, func(t *testing.T, root, _, run string) {
			boardWritePath(t, reviewPath(root, "runs/"+run+"/originals/report.md"), "tampered\n")
		}},
		{"unknown commit", "target outside batch", 0, func(t *testing.T, root, _, run string) {
			path := reviewPath(root, reviewRunName(run))
			boardWritePath(t, path, strings.ReplaceAll(boardReadPath(t, path), sha("b"), sha("d")))
		}},
		{"sidecar", "sidecar schema", 0, func(t *testing.T, root, _, run string) {
			boardWritePath(t, reviewPath(root, "runs/"+run+"/sidecar.json"), "tampered\n")
		}},
		{"interpretation", interpretationName("mismatched-run"), FindingsSchemaReceiver, func(t *testing.T, root, _, run string) {
			boardWritePath(t, reviewPath(root, interpretationName(run)), "tampered\n")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root, id, plan := seedGateBoard(t, "mismatched", archiveRequirements())
			input := archiveInput([]string{id}, "mismatched-run", "PMQA")
			input.FindingsSchema = c.schema
			run := gateRun(t, root, input, ReviewFindings{Findings: []ReviewFinding{finding}, NonBlocking: []ReviewFinding{}})
			assignGate(t, root, run, map[string][]string{finding.ID: {id}})
			gateRecord(t, root, run, id, finding, "rejected")
			mustPublishDisposition(t, root, "batch")
			testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: sha("b"), Target: sha("c"), Reason: "member fix", Deliveries: map[string]string{sha("c"): id}}}))
			testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
			driftPlanTarget(t, root, []string{id}, plan.PlanID, "batch", sha("b"))
			moveGateCard(t, root, id, "done")
			clean := checkWithWarnings(t, root, nil)
			testassert.False(t, clean.code != 0 || len(clean.warnings) != 1 || len(clean.diagnostics) != 0, "before the damage: %d %v %v", clean.code, clean.warnings, clean.diagnostics)

			c.damage(t, root, boardCardPath(root, "done", id), run.RunID)
			got := checkWithWarnings(t, root, nil)
			testassert.Eq(t, got.code, 1)
			testassert.DeepEq(t, got.warnings, clean.warnings)
			joined := strings.Join(got.diagnostics, "\n")
			testassert.False(t, !strings.Contains(joined, id) || !strings.Contains(joined, c.want) || strings.Contains(joined, "plan target"), "%s", joined)
		})
	}
}

func driftPlanTarget(t *testing.T, root string, ids []string, planID, batchID, target string) {
	t.Helper()
	testassert.NoErr(t, WithTransaction(root, reviewScope(ids, false), func(tx *Transaction) error {
		var p ReviewPlan
		ok, err := readReviewJSON(tx, planName(planID), &p)
		if err != nil {
			return err
		}
		if !ok {
			return reviewError("missing plan")
		}
		found := false
		for i := range p.Batches {
			if p.Batches[i].BatchID == batchID {
				p.Batches[i].TargetCommit = target
				found = true
				break
			}
		}
		if !found {
			return reviewError("missing plan batch")
		}
		if err := putPlanCopies(tx, p); err != nil {
			return err
		}
		return tx.PutGroup(reviewControlGroup, planName(planID), reviewJSON(p))
	}))
}

func closedMismatchedBatch(t *testing.T, slug string) (root, id string, run ReviewRun, record ReviewDisposition, clean checkedBoard) {
	t.Helper()
	root, id, plan := seedGateBoard(t, slug, archiveRequirements())
	finding := ReviewFinding{ID: "PMQA-01", Tier: "medium", Text: "finding", Evidence: "a.go:1"}
	run = gateRun(t, root, archiveInput([]string{id}, "mismatched-run", "PMQA"), ReviewFindings{Findings: []ReviewFinding{finding}, NonBlocking: []ReviewFinding{}})
	assignGate(t, root, run, map[string][]string{finding.ID: {id}})
	record = gateRecord(t, root, run, id, finding, "rejected")
	mustPublishDisposition(t, root, "batch")
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
	driftPlanTarget(t, root, []string{id}, plan.PlanID, "batch", sha("e"))
	moveGateCard(t, root, id, "done")
	clean = checkWithWarnings(t, root, nil)
	wantWarning := "plan target " + sha("e") + " != batch target " + sha("b") + " for batch"
	testassert.False(t, clean.code != 0 || len(clean.warnings) != 1 || len(clean.diagnostics) != 0 || !strings.HasPrefix(clean.warnings[0], id+": ") || !strings.Contains(clean.warnings[0], wantWarning), "before damage: %d %v %v", clean.code, clean.warnings, clean.diagnostics)
	return root, id, run, record, clean
}

func twoBatchClosedPlan(t *testing.T, slug string) (root, id, planID string) {
	t.Helper()
	root = memBoard(t)
	id = gateCard(t, root, slug)
	ids := []string{id}
	plan := ReviewPlan{
		Schema:         1,
		PlanID:         "plan-" + id,
		TaskIDs:        ids,
		Sealed:         true,
		Author:         "coordinator",
		Basis:          "two closed batches",
		CWD:            "/repo",
		ReportLanguage: "en",
		Batches: []ReviewPlanBatch{
			{BatchID: "b1", Base: sha("a"), TargetCommit: sha("b"), TaskIDs: ids, Requirements: archiveRequirements()},
			{BatchID: "b2", PreviousBatchID: "b1", Base: sha("b"), TargetCommit: sha("c"), TaskIDs: ids, Requirements: archiveRequirements()},
		},
	}
	testassert.NoErr(t, CreateReviewPlan(root, plan))
	for _, b := range plan.Batches {
		input := archiveInput(ids, "review-"+b.BatchID, "PMQA")
		input.BatchID, input.Base, input.Commit = b.BatchID, b.Base, b.TargetCommit
		run := gateRun(t, root, input, emptyFindings())
		assignGate(t, root, run, map[string][]string{})
		closeNamedBatch(t, root, b.BatchID, map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil)
	}
	return root, id, plan.PlanID
}

func TestCheckReportsGateDamageBehindTargetMismatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		want   string
		damage func(t *testing.T, root, id string, run ReviewRun, record ReviewDisposition)
	}{
		{
			name: "closure view",
			want: "closure evidence changed",
			damage: func(t *testing.T, root, id string, _ ReviewRun, record ReviewDisposition) {
				for _, path := range []string{reviewPath(root, closureName("batch")), boardCardPath(root, "done", id) + "/reviews/batches/batch/closed.json"} {
					before := boardReadPath(t, path)
					after := strings.ReplaceAll(before, record.Basis, "tampered closure view")
					testassert.NotEq(t, after, before, "basis missing in %s", path)
					boardWritePath(t, path, after)
				}
			},
		},
		{
			name: "disposition record",
			want: "author original mismatch",
			damage: func(t *testing.T, root, id string, run ReviewRun, record ReviewDisposition) {
				path := boardCardPath(root, "done", id) + "/reviews/" + run.RunID + "/dispositions/" + record.RecordID + ".json"
				boardWritePath(t, path, "tampered\n")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, id, run, record, clean := closedMismatchedBatch(t, "gate-damage-"+strings.ReplaceAll(tc.name, " ", "-"))
			tc.damage(t, root, id, run, record)
			got := checkWithWarnings(t, root, nil)
			testassert.Eq(t, got.code, 1)
			testassert.DeepEq(t, got.warnings, clean.warnings)
			joined := strings.Join(got.diagnostics, "\n")
			testassert.False(t, !strings.Contains(joined, tc.want) || strings.Contains(joined, "plan target"), "%s", joined)
		})
	}
	t.Run("unclosed disposition record", func(t *testing.T) {
		t.Parallel()
		root, id, _ := seedGateBoard(t, "gate-damage-unclosed-disposition", archiveRequirements())
		finding := ReviewFinding{ID: "PMQA-01", Tier: "medium", Text: "finding", Evidence: "a.go:1"}
		run := gateRun(t, root, archiveInput([]string{id}, "mismatched-run", "PMQA"), ReviewFindings{Findings: []ReviewFinding{finding}, NonBlocking: []ReviewFinding{}})
		assignGate(t, root, run, map[string][]string{finding.ID: {id}})
		record := gateRecord(t, root, run, id, finding, "rejected")
		driftBatchTarget(t, root, "batch", sha("c"))
		moveGateCard(t, root, id, "trash")
		clean := checkWithWarnings(t, root, nil)
		testassert.False(t, clean.code != 0 || len(clean.warnings) != 1 || len(clean.diagnostics) != 0, "before damage: %d %v %v", clean.code, clean.warnings, clean.diagnostics)

		boardWritePath(t, boardCardPath(root, "trash", id)+"/reviews/"+run.RunID+"/dispositions/"+record.RecordID+".json", "tampered\n")
		got := checkWithWarnings(t, root, nil)
		testassert.Eq(t, got.code, 1)
		testassert.DeepEq(t, got.warnings, clean.warnings)
		joined := strings.Join(got.diagnostics, "\n")
		testassert.False(t, !strings.Contains(joined, "author original mismatch") || strings.Contains(joined, "plan target"), "%s", joined)
	})
}

func twoBatchClosedNAPlan(t *testing.T, slug string) (root, id, planID string) {
	t.Helper()
	root = memBoard(t)
	id = gateCard(t, root, slug)
	ids := []string{id}
	plan := ReviewPlan{
		Schema:         1,
		PlanID:         "plan-" + id,
		TaskIDs:        ids,
		Sealed:         true,
		Author:         "coordinator",
		Basis:          "two N/A batches",
		CWD:            "/repo",
		ReportLanguage: "en",
		Batches: []ReviewPlanBatch{
			{BatchID: "b1", Base: sha("a"), TargetCommit: sha("b"), TaskIDs: ids, Requirements: noReviewRequirements()},
			{BatchID: "b2", PreviousBatchID: "b1", Base: sha("b"), TargetCommit: sha("c"), TaskIDs: ids, Requirements: noReviewRequirements()},
		},
	}
	testassert.NoErr(t, CreateReviewPlan(root, plan))
	mustCloseNA(t, root, "b1")
	mustCloseNA(t, root, "b2")
	return root, id, plan.PlanID
}

func TestCheckReportsSecondBatchClosureDamageBehindFirstBatchMismatch(t *testing.T) {
	t.Parallel()
	t.Run("closure view", func(t *testing.T) {
		t.Parallel()
		root, id, planID := twoBatchClosedPlan(t, "two-batch-damage")
		driftPlanTarget(t, root, []string{id}, planID, "b1", sha("e"))
		moveGateCard(t, root, id, "done")
		clean := checkWithWarnings(t, root, nil)
		wantWarning := "plan target " + sha("e") + " != batch target " + sha("b") + " for b1"
		testassert.False(t, clean.code != 0 || len(clean.warnings) != 1 || len(clean.diagnostics) != 0 || !strings.HasPrefix(clean.warnings[0], id+": ") || !strings.Contains(clean.warnings[0], wantWarning), "before damage: %d %v %v", clean.code, clean.warnings, clean.diagnostics)

		for _, path := range []string{reviewPath(root, closureName("b2")), boardCardPath(root, "done", id) + "/reviews/batches/b2/closed.json"} {
			before := boardReadPath(t, path)
			after := strings.Replace(before, "按任务范围明确归属", "tampered closure view", 1)
			testassert.NotEq(t, after, before, "assignment basis missing in %s", path)
			boardWritePath(t, path, after)
		}
		got := checkWithWarnings(t, root, nil)
		testassert.Eq(t, got.code, 1)
		testassert.DeepEq(t, got.warnings, clean.warnings)
		joined := strings.Join(got.diagnostics, "\n")
		testassert.False(t, !strings.Contains(joined, "closure evidence changed") || strings.Contains(joined, "plan target"), "%s", joined)
	})
	t.Run("unreadable closure", func(t *testing.T) {
		t.Parallel()
		root, id, planID := twoBatchClosedNAPlan(t, "two-batch-unreadable-closure")
		driftPlanTarget(t, root, []string{id}, planID, "b1", sha("e"))
		moveGateCard(t, root, id, "done")
		clean := checkWithWarnings(t, root, nil)
		wantWarning := "plan target " + sha("e") + " != batch target " + sha("b") + " for b1"
		testassert.False(t, clean.code != 0 || len(clean.warnings) != 1 || len(clean.diagnostics) != 0 || !strings.HasPrefix(clean.warnings[0], id+": ") || !strings.Contains(clean.warnings[0], wantWarning), "before damage: %d %v %v", clean.code, clean.warnings, clean.diagnostics)

		boardWritePath(t, reviewPath(root, closureName("b2")), "tampered\n")
		got := checkWithWarnings(t, root, nil)
		testassert.Eq(t, got.code, 1)
		testassert.DeepEq(t, got.warnings, clean.warnings)
		joined := strings.Join(got.diagnostics, "\n")
		testassert.False(t, !strings.Contains(joined, closureName("b2")) || strings.Contains(joined, "plan target"), "%s", joined)
	})
}

func TestCheckWarnsForEachMismatchedBatchInAPlan(t *testing.T) {
	t.Parallel()
	root, id, planID := twoBatchClosedNAPlan(t, "two-batch-mismatches")
	driftPlanTarget(t, root, []string{id}, planID, "b1", sha("e"))
	driftPlanTarget(t, root, []string{id}, planID, "b2", sha("f"))
	moveGateCard(t, root, id, "done")
	got := checkWithWarnings(t, root, nil)
	testassert.False(t, got.code != 0 || len(got.diagnostics) != 0, "%d %v", got.code, got.diagnostics)
	testassert.Len(t, got.warnings, 2, "%v", got.warnings)
	for i, want := range []string{
		"plan target " + sha("e") + " != batch target " + sha("b") + " for b1",
		"plan target " + sha("f") + " != batch target " + sha("c") + " for b2",
	} {
		testassert.False(t, !strings.HasPrefix(got.warnings[i], id+": ") || !strings.Contains(got.warnings[i], want), "%d: %q", i, got.warnings[i])
	}
	testassert.Contains(t, got.output, warningCountLine(2))
}

func TestDeferredTargetMismatchIsNotCachedInClosedPlans(t *testing.T) {
	t.Parallel()
	root, first, second, mismatch := mismatchedPair(t)
	planID := "plan-" + first

	testassert.NoErr(t, testStoreRead(root, func(r *ReadTx) error {
		tx := r.boardReadTx().reviewReadView()
		closedPlans := map[string]ReviewProgress{}

		tx.reviewReads.mismatches = make(map[string]*batchError)
		progress, err := validateReviewMember(tx, first, false, false, closedPlans)
		testassert.NoErr(t, err)
		testassert.Eq(t, progress.Status, "closed")
		testassert.NotNil(t, tx.deferredTargetMismatch("batch"))
		_, cached := closedPlans[planID]
		testassert.False(t, cached, "mismatched plan entered closedPlans cache")

		tx.reviewReads.mismatches = make(map[string]*batchError)
		_, err = validateReviewMember(tx, second, false, false, closedPlans)
		testassert.NoErr(t, err)
		testassert.NotNil(t, tx.deferredTargetMismatch("batch"))

		tx.reviewReads.mismatches = make(map[string]*batchError)
		_, err = validateReviewMember(tx, first, true, false, closedPlans)
		testassert.ErrContains(t, err, mismatch)
		return nil
	}))
}

package board

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func sha(c string) string { return strings.Repeat(c, 40) }

func TestReviewNoDeliveryDefinition(t *testing.T) {
	t.Parallel()
	na := noReviewRequirements()
	required := map[string]string{"PMQA": "required", "Security": "N/A: fixture"}
	cases := []struct {
		name string
		b    ReviewPlanBatch
		want bool
	}{
		{"same commit, all N/A", ReviewPlanBatch{Base: sha("a"), TargetCommit: sha("a"), Requirements: na}, true},
		{"different commits", ReviewPlanBatch{Base: sha("a"), TargetCommit: sha("b"), Requirements: na}, false},
		{"required role", ReviewPlanBatch{Base: sha("a"), TargetCommit: sha("a"), Requirements: required}, false},
		{"non-Git N/A batch", ReviewPlanBatch{Base: "N/A", TargetCommit: "N/A", Requirements: na}, false},
		{"short SHA", ReviewPlanBatch{Base: "abc", TargetCommit: "abc", Requirements: na}, false},
		{"missing requirements", ReviewPlanBatch{Base: sha("a"), TargetCommit: sha("a")}, false},
	}
	for _, c := range cases {
		testassert.CheckEq(t, ReviewNoDelivery(c.b), c.want, "%s", c.name)
	}
}

func noDeliveryPlan(t *testing.T, root, id string) {
	t.Helper()
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "no delivery commit", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("a"), Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
}

func closeWithEvidence(t *testing.T, root string, mark func(*ReviewGitEvidence)) (ReviewClosure, error) {
	t.Helper()
	v, err := ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)

	r := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{}}
	edges, _, err := ReviewClosureEdges(v, r)
	testassert.NoErr(t, err)

	evidence := ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	mark(&evidence)
	return CloseReviewBatch(root, r, evidence)
}

func batchClosed(t *testing.T, root string) bool {
	t.Helper()
	closed := false
	err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		var c ReviewClosure
		var e error
		closed, e = readReviewJSON(tx, closureName("batch"), &c)
		return e
	})
	testassert.NoErr(t, err)

	return closed
}

func TestNoDeliveryClosureIsBoundToANoDeliveryBatch(t *testing.T) {
	t.Parallel()
	observed := sha("c")
	t.Run("closes and passes the gate", func(t *testing.T) {
		root := memBoard(t)
		id := gateCard(t, root, "no-delivery-ok")
		noDeliveryPlan(t, root, id)
		c, err := closeWithEvidence(t, root, func(e *ReviewGitEvidence) { e.NoDelivery, e.ObservedHead = true, observed })
		testassert.NoErr(t, err)
		testassert.False(t, !c.Git.NoDelivery || c.Git.ObservedHead != observed || c.Git.Head != sha("a"), "%+v", c.Git)
		testassert.False(t, !strings.Contains(reviewJSON(c), `"no_delivery": true`) || !strings.Contains(reviewJSON(c), `"observed_head": "`+observed+`"`), reviewJSON(c))

		if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
			t.Fatalf("%v", problems)
		}
		if p, err := ReviewTaskProgress(root, id); err != nil || p.Status != "closed" {
			t.Fatalf("%+v %v", p, err)
		}
	})
	t.Run("a closure without the marker stays valid", func(t *testing.T) {
		root := memBoard(t)
		id := gateCard(t, root, "no-delivery-legacy")
		noDeliveryPlan(t, root, id)
		testassert.NoErr(t, testassert.ErrOf(closeWithEvidence(t, root, func(*ReviewGitEvidence) {
		})))

		if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
			t.Fatalf("%v", problems)
		}
	})
	t.Run("observed HEAD needs the marker, and the marker needs a full SHA", func(t *testing.T) {
		root := memBoard(t)
		id := gateCard(t, root, "no-delivery-shape")
		noDeliveryPlan(t, root, id)
		for name, mark := range map[string]func(*ReviewGitEvidence){
			"head without marker": func(e *ReviewGitEvidence) { e.ObservedHead = observed },
			"marker without head": func(e *ReviewGitEvidence) { e.NoDelivery = true },
			"short head":          func(e *ReviewGitEvidence) { e.NoDelivery, e.ObservedHead = true, "abc" },
		} {
			testassert.Err(t, testassert.ErrOf(closeWithEvidence(t, root, mark)), "%s accepted", name)
			testassert.False(t, batchClosed(t, root), "%s wrote a closure", name)
		}
	})
	t.Run("a batch with a delivery refuses the marker", func(t *testing.T) {
		root := memBoard(t)
		id := gateCard(t, root, "no-delivery-refused")
		gatePlan(t, root, []string{id}, noReviewRequirements())
		_, err := closeWithEvidence(t, root, func(e *ReviewGitEvidence) { e.NoDelivery, e.ObservedHead = true, observed })
		testassert.Err(t, err, "accepted: %v", err)
		testassert.False(t, batchClosed(t, root), "closure written")
	})
	t.Run("a required role is a delivery even when base equals target", func(t *testing.T) {
		root := memBoard(t)
		id := gateCard(t, root, "no-delivery-required")
		p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("a"), Requirements: archiveRequirements()}}}
		testassert.NoErr(t, CreateReviewPlan(root, p))

		run := gateRun(t, root, ReviewInput{RunID: "r1", BatchID: "batch", TaskIDs: []string{id}, Role: "PMQA", Reviewer: "codex", Model: "model", Effort: "high", CWD: "/repo", Base: sha("a"), Commit: sha("a"), ReportLanguage: "en"}, emptyFindings())
		assignGate(t, root, run, map[string][]string{})
		v, err := ReadReviewBatchView(root, "batch")
		testassert.NoErr(t, err)

		r := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(run)}}
		edges, _, err := ReviewClosureEdges(v, r)
		testassert.NoErr(t, err)

		_, err = CloseReviewBatch(root, r, ReviewGitEvidence{CWD: "/repo", Head: sha("a"), NoDelivery: true, ObservedHead: observed, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})
		testassert.Err(t, err, "marker accepted on a batch with a required role")
	})
}

func rewriteClosure(t *testing.T, root, id string, mutate func(*ReviewClosure)) {
	t.Helper()
	err := WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
		var c ReviewClosure
		if ok, e := readReviewJSON(tx, closureName("batch"), &c); e != nil || !ok {
			t.Fatalf("closure missing: %v", e)
		}
		mutate(&c)
		if e := tx.PutGroup(reviewControlGroup, closureName("batch"), reviewJSON(c)); e != nil {
			return e
		}
		return tx.Put(id, "reviews/batches/batch/closed.json", reviewJSON(c))
	})
	testassert.NoErr(t, err)
}

func TestForgedNoDeliveryMarkerFailsCheckAndDone(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "no-delivery-forged")
	gatePlan(t, root, []string{id}, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))

	if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
		t.Fatalf("honest closure: %v", problems)
	}
	rewriteClosure(t, root, id, func(c *ReviewClosure) { c.Git.NoDelivery, c.Git.ObservedHead = true, sha("c") })
	problems := CheckReviewGate(root, []string{id})
	testassert.NotEq(t, len(problems), 0, "check accepted a no-delivery marker on a batch with a delivery")

	s := transactionSnapshot(t, root, id)
	summary := strings.Replace(s.Text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\n完成", 1)
	updateSnapshot(t, root, s, summary)
	s = transactionSnapshot(t, root, id)
	testassert.Err(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "done", MoveOptions{Result: "completed"})), "done accepted a forged no-delivery closure")
}

func TestClosureWithoutNoDeliveryFieldsReencodesUnchanged(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "no-delivery-bytes")
	gatePlan(t, root, []string{id}, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))

	err := WithTransaction(root, reviewScope([]string{id}, true), func(tx *Transaction) error {
		raw, ok, e := tx.ReadGroup(reviewControlGroup, closureName("batch"))
		testassert.False(t, e != nil || !ok, "closure missing: %v", e)
		testassert.False(t, strings.Contains(string(raw), "no_delivery") || strings.Contains(string(raw), "observed_head"), "old shape gained fields: %s", raw)

		var c ReviewClosure
		if e = DecodeReviewJSON(raw, &c); e != nil {
			return e
		}
		testassert.Eq(t, reviewJSON(c), string(raw), "re-encoded bytes differ:\n%s\n%s", reviewJSON(c), raw)

		return nil
	})
	testassert.NoErr(t, err)
}

func closeNamedBatch(t *testing.T, root, batchID string, roles map[string]ReviewRoleConclusion, mark func(*ReviewGitEvidence)) {
	t.Helper()
	v, err := ReadReviewBatchView(root, batchID)
	testassert.NoErr(t, err)

	r := ReviewCloseRequest{BatchID: batchID, ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: roles}

	edges, _, err := ReviewClosureEdges(v, r)
	testassert.NoErr(t, err)

	evidence := ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}

	if mark != nil {
		mark(&evidence)
	}
	testassert.NoErr(t, testassert.ErrOf(CloseReviewBatch(root, r, evidence)))
}

func TestReviewPlanEmptyRange(t *testing.T) {
	t.Parallel()
	noDelivery := func(e *ReviewGitEvidence) { e.NoDelivery, e.ObservedHead = true, sha("c") }
	cases := []struct {
		name      string
		setup     func(t *testing.T, root, id string)
		want      bool
		wantError bool
		wantExcl  bool
	}{
		{
			name: "single same-SHA no-delivery batch",
			setup: func(t *testing.T, root, id string) {
				noDeliveryPlan(t, root, id)
				closeNamedBatch(t, root, "batch", map[string]ReviewRoleConclusion{}, noDelivery)
			},
			want: true,
		},
		{
			name: "different base and target SHAs",
			setup: func(t *testing.T, root, id string) {
				gatePlan(t, root, []string{id}, noReviewRequirements())
				closeNamedBatch(t, root, "batch", map[string]ReviewRoleConclusion{}, nil)
			},
			want: false,
		},
		{
			name: "same SHA with a required role",
			setup: func(t *testing.T, root, id string) {
				p := ReviewPlan{
					Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "fixture",
					CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id},
					Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("a"), Requirements: archiveRequirements()}},
				}
				testassert.NoErr(t, CreateReviewPlan(root, p))

				run := gateRun(t, root, ReviewInput{RunID: "r1", BatchID: "batch", TaskIDs: []string{id}, Role: "PMQA", Reviewer: "codex", Model: "model", Effort: "high", CWD: "/repo", Base: sha("a"), Commit: sha("a"), ReportLanguage: "en"}, emptyFindings())

				assignGate(t, root, run, map[string][]string{})
				closeNamedBatch(t, root, "batch", map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil)
			},
			want: false,
		},
		{
			name: "explicit N/A plan",
			setup: func(t *testing.T, root, id string) {
				p := ReviewPlan{
					Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "non-Git",
					CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id},
					Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: "N/A", TargetCommit: "N/A", Requirements: noReviewRequirements()}},
				}
				testassert.NoErr(t, CreateReviewPlan(root, p))

				closeNamedBatch(t, root, "batch", map[string]ReviewRoleConclusion{}, func(e *ReviewGitEvidence) {
					e.NotApplicable = "non-Git"
				})
			},
			want: false,
		},
		{
			name: "two consecutive same-SHA no-delivery batches",
			setup: func(t *testing.T, root, id string) {
				p := ReviewPlan{
					Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "no delivery commit",
					CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id},
					Batches: []ReviewPlanBatch{
						{BatchID: "b1", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("a"), Requirements: noReviewRequirements()},
						{BatchID: "b2", PreviousBatchID: "b1", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("a"), Requirements: noReviewRequirements()},
					},
				}
				testassert.NoErr(t, CreateReviewPlan(root, p))

				closeNamedBatch(t, root, "b1", map[string]ReviewRoleConclusion{}, noDelivery)
				closeNamedBatch(t, root, "b2", map[string]ReviewRoleConclusion{}, noDelivery)
			},
			want: true,
		},
		{
			name: "first batch A->B, second batch B->B",
			setup: func(t *testing.T, root, id string) {
				p := ReviewPlan{
					Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "fixture",
					CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id},
					Batches: []ReviewPlanBatch{
						{BatchID: "b1", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
						{BatchID: "b2", PreviousBatchID: "b1", TaskIDs: []string{id}, Base: sha("b"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
					},
				}
				testassert.NoErr(t, CreateReviewPlan(root, p))

				closeNamedBatch(t, root, "b1", map[string]ReviewRoleConclusion{}, nil)
				closeNamedBatch(t, root, "b2", map[string]ReviewRoleConclusion{}, noDelivery)
			},
			want: false,
		},
		{
			name: "first batch A->A, second batch A->B",
			setup: func(t *testing.T, root, id string) {
				p := ReviewPlan{
					Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "fixture",
					CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id},
					Batches: []ReviewPlanBatch{
						{BatchID: "b1", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("a"), Requirements: noReviewRequirements()},
						{BatchID: "b2", PreviousBatchID: "b1", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
					},
				}
				testassert.NoErr(t, CreateReviewPlan(root, p))

				closeNamedBatch(t, root, "b1", map[string]ReviewRoleConclusion{}, noDelivery)
				closeNamedBatch(t, root, "b2", map[string]ReviewRoleConclusion{}, nil)
			},
			want: false,
		},
		{
			name:      "no plan",
			setup:     func(*testing.T, string, string) {},
			want:      false,
			wantError: true,
		},
		{
			name: "no non-void batches",
			setup: func(t *testing.T, root, id string) {
				noDeliveryPlan(t, root, id)
				s := transactionSnapshot(t, root, id)
				testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "trash", MoveOptions{Result: "trashed", Reason: "fixture", Decision: "user-decision"})))
			},
			want:     false,
			wantExcl: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := memBoard(t)
			id := gateCard(t, root, "empty-range")
			tc.setup(t, root, id)

			scope, err := reviewGateScope(root, id, false)
			testassert.NoErr(t, err)

			scope.ReadOnly = true

			var helperGot bool
			var planExists bool
			var txProgress ReviewProgress
			var txErr error
			testassert.NoErr(t, WithTransaction(root, scope, func(tx *Transaction) error {
				var e error
				_, planExists, e = readTaskPlan(tx, id)
				if e != nil {
					return e
				}
				span, ok, e := taskPlanSpan(tx, id)
				if e != nil {
					return e
				}
				helperGot = ok && batchesEmptyRange(span.active)
				txProgress, txErr = IntegrationReview(tx, id)
				return nil
			}))
			testassert.False(t, tc.wantExcl && !planExists, "expected plan to still exist with only void batches")
			testassert.Eq(t, helperGot, tc.want, "activePlanBatches/batchesEmptyRange: got %v, want %v", helperGot, tc.want)

			rootProgress, rootErr := IntegrationReviewProgress(root, id)
			if tc.wantError {
				testassert.False(t, txErr == nil || rootErr == nil, "expected integration review error, got txErr=%v rootErr=%v", txErr, rootErr)
				testassert.False(t, txProgress.EmptyRange || rootProgress.EmptyRange, "expected EmptyRange=false on error, got tx=%v root=%v", txProgress.EmptyRange, rootProgress.EmptyRange)

				return
			}
			testassert.False(t, txErr != nil || rootErr != nil, "unexpected error: txErr=%v rootErr=%v", txErr, rootErr)
			testassert.False(t, tc.wantExcl && (txProgress.Status != "excluded" || rootProgress.Status != "excluded"), "expected excluded status, got tx=%q root=%q", txProgress.Status, rootProgress.Status)
			testassert.False(t, txProgress.EmptyRange != tc.want || rootProgress.EmptyRange != tc.want, "EmptyRange mismatch: tx=%v root=%v want=%v", txProgress.EmptyRange, rootProgress.EmptyRange, tc.want)
			testassert.Eq(t, txProgress.PlanTarget, rootProgress.PlanTarget, "PlanTarget mismatch: tx=%q root=%q", txProgress.PlanTarget, rootProgress.PlanTarget)

			raw, err := json.Marshal(rootProgress)
			testassert.NoErr(t, err)

			var fields map[string]any
			testassert.NoErr(t, json.Unmarshal(raw, &fields))

			for key := range fields {
				testassert.NotContains(t, strings.ToLower(key), "empty", "unexpected JSON field %q in ReviewProgress: %s", key, raw)
			}
		})
	}
}

func recoveryMember(t *testing.T, root, slug string) string {
	t.Helper()
	s := dispatchCard(t, root, slug)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "codex", Decision: "测试决定"})))

	return s.Entry.TaskID
}

func moveMember(t *testing.T, root, id, state string) {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, state)))
}

func batchAdvance(t *testing.T, root, batchID, target, task string) ReviewBatchAdvance {
	t.Helper()
	b, err := ReadReviewBatch(root, batchID)
	testassert.NoErr(t, err)

	return ReviewBatchAdvance{BatchID: batchID, ExpectedRevision: b.Revision, Advance: ReviewAdvance{PreviousTarget: b.TargetCommit, Target: target, Reason: "接收同批修复", Deliveries: map[string]string{target: task}}}
}

func TestReviewAdvanceRefusesMissingAuthorDisposition(t *testing.T) {
	t.Parallel()
	root, in, run, f := fixBindingFixture(t)
	beforeBatch, err := ReadReviewBatch(root, run.BatchID)
	testassert.NoErr(t, err)

	beforePlan, err := ReadReviewPlan(root, beforeBatch.PlanID)
	testassert.NoErr(t, err)

	err = AdvanceReviewBatch(root, batchAdvance(t, root, run.BatchID, strings.Repeat("c", 40), in.TaskID))
	testassert.False(t, err == nil || !strings.Contains(err.Error(), in.TaskID) || !strings.Contains(err.Error(), f.ID), "advance past an undispositioned finding: %v", err)

	batch, err := ReadReviewBatch(root, run.BatchID)
	testassert.NoErr(t, err)

	plan, err := ReadReviewPlan(root, beforeBatch.PlanID)
	testassert.NoErr(t, err)
	testassert.False(t, batch.Revision != beforeBatch.Revision || batch.TargetCommit != beforeBatch.TargetCommit || plan.Revision != beforePlan.Revision, "refused advance changed the batch or the plan")
}

func TestReviewAdvanceFileRefusesMissingAuthorDisposition(t *testing.T) {
	t.Parallel()
	root, in, run, f := fixBindingFixture(t)
	input := archiveInput([]string{in.TaskID}, "incremental", "PMQA")
	input.Commit = strings.Repeat("c", 40)
	input.PreviousRunID, input.ReviewedCommit = run.RunID, run.Commit
	x := batchAdvance(t, root, run.BatchID, input.Commit, in.TaskID)
	_, _, err := PrepareReviewRun(root, input, nil, &x.Advance, archiveOriginals(), "test")
	testassert.False(t, err == nil || !strings.Contains(err.Error(), in.TaskID) || !strings.Contains(err.Error(), f.ID), "advance file past an undispositioned finding: %v", err)

	batch, err := ReadReviewBatch(root, run.BatchID)
	testassert.NoErr(t, err)
	testassert.Eq(t, batch.TargetCommit, run.Commit, "refused advance file moved the target")
}

func TestReviewAdvanceAcceptsDispositionedMechanicalFinding(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "mechanical-advance")
	gatePlan(t, root, []string{id}, archiveRequirements())
	f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "修正文案", Evidence: "file.go:1"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f}
	run := gateRun(t, root, archiveInput([]string{id}, "mechanical-pmqa", "PMQA"), findings)
	assignGate(t, root, run, map[string][]string{f.ID: {id}})
	next := strings.Repeat("c", 40)
	record := ReviewDisposition{RecordID: "mechanical-fix", RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "fixed", Basis: "实际修复", FixCommit: next, Verification: "测试验证", Mechanical: "documentation"}
	testassert.NoErr(t, SubmitReviewDisposition(root, record, transactionSnapshot(t, root, id).Revision))
	testassert.NoErr(t, AdvanceReviewBatch(root, batchAdvance(t, root, run.BatchID, next, id)))
}

func fixBindingFixture(t *testing.T) (string, Entry, ReviewRun, ReviewFinding) {
	t.Helper()
	root, id, _ := seedGateBoard(t, "binding", archiveRequirements())
	f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "需要修复", Evidence: "file.go:1"}
	run := gateRun(t, root, archiveInput([]string{id}, "pm-binding", "PMQA"), findingsWith([]ReviewFinding{f}))
	assignGate(t, root, run, map[string][]string{f.ID: {id}})
	s := mustMoveID(t, root, id, "review")
	return root, s.Entry, run, f
}

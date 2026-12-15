package board

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func sha(c string) string { return strings.Repeat(c, 40) }

func TestReviewNoDeliveryDefinition(t *testing.T) {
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

// noDeliveryPlan plans one batch whose base equals its target, as a card with no
// delivery commit does.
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
	observed := sha("c")
	t.Run("closes and passes the gate", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "no-delivery-ok")
		noDeliveryPlan(t, root, id)
		c, err := closeWithEvidence(t, root, func(e *ReviewGitEvidence) { e.NoDelivery, e.ObservedHead = true, observed })
		testassert.NoErr(t, err)
		testassert.False(t, !c.Git.NoDelivery || c.Git.ObservedHead != observed || c.Git.Head != sha("a"), "%+v", c.Git)
		if !strings.Contains(reviewJSON(c), `"no_delivery": true`) || !strings.Contains(reviewJSON(c), `"observed_head": "`+observed+`"`) {
			t.Fatal(reviewJSON(c))
		}
		if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
			t.Fatalf("%v", problems)
		}
		if p, err := ReviewTaskProgress(root, id); err != nil || p.Status != "closed" {
			t.Fatalf("%+v %v", p, err)
		}
	})
	t.Run("a closure without the marker stays valid", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "no-delivery-legacy")
		noDeliveryPlan(t, root, id)
		testassert.NoErr(t, testassert.ErrOf(closeWithEvidence(t, root, func(*ReviewGitEvidence) {})))
		if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
			t.Fatalf("%v", problems)
		}
	})
	t.Run("observed HEAD needs the marker, and the marker needs a full SHA", func(t *testing.T) {
		root := tempBoard(t)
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
		root := tempBoard(t)
		id := gateCard(t, root, "no-delivery-refused")
		gatePlan(t, root, []string{id}, noReviewRequirements())
		_, err := closeWithEvidence(t, root, func(e *ReviewGitEvidence) { e.NoDelivery, e.ObservedHead = true, observed })
		testassert.Err(t, err, "accepted: %v", err)
		testassert.False(t, batchClosed(t, root), "closure written")
	})
	t.Run("a required role is a delivery even when base equals target", func(t *testing.T) {
		root := tempBoard(t)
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

// rewriteClosure replaces the stored closure and every card copy, as a forged or
// damaged record would look to the readers.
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
	root := tempBoard(t)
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
	root := tempBoard(t)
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
		if reviewJSON(c) != string(raw) {
			t.Fatalf("re-encoded bytes differ:\n%s\n%s", reviewJSON(c), raw)
		}
		return nil
	})
	testassert.NoErr(t, err)
}

func closeNamedBatch(t *testing.T, root, batchID string, roles map[string]ReviewRoleConclusion, mark func(*ReviewGitEvidence)) {
	t.Helper()
	v, err := ReadReviewBatchView(root, batchID)
	testassert.NoErr(t, err)
	r := ReviewCloseRequest{
		BatchID:          batchID,
		ExpectedRevision: v.Batch.Revision,
		ViewHash:         ReviewViewDigest(v),
		Author:           "coordinator",
		Roles:            roles,
	}
	edges, _, err := ReviewClosureEdges(v, r)
	testassert.NoErr(t, err)
	evidence := ReviewGitEvidence{
		CWD:        "/repo",
		Head:       v.Batch.TargetCommit,
		VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Edges:      edges,
	}
	if mark != nil {
		mark(&evidence)
	}
	testassert.NoErr(t, testassert.ErrOf(CloseReviewBatch(root, r, evidence)))
}

func TestReviewPlanEmptyRange(t *testing.T) {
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
					Batches: []ReviewPlanBatch{{
						BatchID: "batch", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("a"),
						Requirements: archiveRequirements(),
					}},
				}
				testassert.NoErr(t, CreateReviewPlan(root, p))
				run := gateRun(t, root, ReviewInput{
					RunID: "r1", BatchID: "batch", TaskIDs: []string{id}, Role: "PMQA",
					Reviewer: "codex", Model: "model", Effort: "high", CWD: "/repo",
					Base: sha("a"), Commit: sha("a"), ReportLanguage: "en",
				}, emptyFindings())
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
					Batches: []ReviewPlanBatch{{
						BatchID: "batch", TaskIDs: []string{id}, Base: "N/A", TargetCommit: "N/A",
						Requirements: noReviewRequirements(),
					}},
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
				testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "trash", MoveOptions{
					Result: "trashed", Reason: "fixture", Decision: "user-decision",
				})))
			},
			want:     false,
			wantExcl: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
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

			// EmptyRange must not appear in ReviewProgress JSON output.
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

// recoveryMember leaves a group member owned and in working, the state in which
// the plan, the review run, and the assignment are created.
func recoveryMember(t *testing.T, root, slug string) string {
	t.Helper()
	s := coordinatorCard(t, root, slug)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "codex", Decision: "测试决定"})))
	return s.Entry.TaskID
}

func moveMember(t *testing.T, root, id, state string) {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, state)))
}

func fixInput(t *testing.T, root, id, dispatch, base string, run ReviewRun, f ReviewFinding) DispatchInput {
	t.Helper()
	in := dispatchInput(transactionSnapshot(t, root, id), dispatch)
	in.Kind, in.Base = "fix", base
	in.Evidence.Fix = &DispatchFixBinding{BatchID: run.BatchID, Findings: []DispatchFindingReference{{FindingRef: FindingRef{run.RunID, f.ID}}}}
	return in
}

// fixRound completes one member's fix dispatch with an author record.
func fixRound(t *testing.T, root string, in DispatchInput, run ReviewRun, f ReviewFinding, delivery string) Dispatch {
	t.Helper()
	d := prepareTestDispatch(t, root, in)
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	s := transactionSnapshot(t, root, in.TaskID)
	record := ReviewDisposition{RecordID: "fixed-" + strings.ToLower(f.ID), RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: in.TaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "fixed", Basis: "验证本卡修复", FixCommit: delivery, Verification: "测试验证", Authorization: &d.Authorization}
	testassert.NoErr(t, SubmitReviewDisposition(root, record, s.Revision))
	s = transactionSnapshot(t, root, in.TaskID)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "review", MoveOptions{Authorization: d.Authorization, DeliveryCommit: delivery})))
	return d
}

func batchAdvance(t *testing.T, root, batchID, target, task string) ReviewBatchAdvance {
	t.Helper()
	b, err := ReadReviewBatch(root, batchID)
	testassert.NoErr(t, err)
	return ReviewBatchAdvance{BatchID: batchID, ExpectedRevision: b.Revision, Advance: ReviewAdvance{PreviousTarget: b.TargetCommit, Target: target, Reason: "接收同批修复", Deliveries: map[string]string{target: task}}}
}

// forceAdvance records an advance the way older binaries did, without the
// disposition gate, to build a batch that was stuck before the gate existed.
func forceAdvance(t *testing.T, root string, x ReviewBatchAdvance, tasks []string) {
	t.Helper()
	testassert.NoErr(t, WithTransaction(root, reviewScope(tasks, false), func(tx *Transaction) error {
		var b ReviewBatch
		if _, err := readReviewJSON(tx, reviewBatchName(x.BatchID), &b); err != nil {
			return err
		}
		b.Advances = append(b.Advances, x.Advance)
		b.TargetCommit = x.Advance.Target
		b.Revision++
		if err := tx.PutGroup(reviewControlGroup, reviewBatchName(b.BatchID), reviewJSON(b)); err != nil {
			return err
		}
		return syncPlannedBatchTarget(tx, b, reviewPlanTargetSyncRequest{Kind: "advance", PreviousTarget: x.Advance.PreviousTarget})
	}))
}

type stuckBatch struct {
	root     string
	ids      []string
	run      ReviewRun
	findings []ReviewFinding
	target   string
	c        CoordinatorCheckpoint
}

// stuckRecoveryBatch has three members with findings at one run. Two members
// finish their fix rounds, and the batch advances past the third member's run.
func stuckRecoveryBatch(t *testing.T) stuckBatch {
	t.Helper()
	root := tempBoard(t)
	ids := []string{recoveryMember(t, root, "first"), recoveryMember(t, root, "second"), recoveryMember(t, root, "third")}
	gatePlan(t, root, ids, archiveRequirements())
	findings := emptyFindings()
	items := map[string][]string{}
	for i, id := range ids {
		f := ReviewFinding{ID: []string{"PM-01", "PM-02", "PM-03"}[i], Tier: "medium", Text: "需要修复", Evidence: "file.go:1"}
		findings.Findings = append(findings.Findings, f)
		items[f.ID] = []string{id}
	}
	run := gateRun(t, root, archiveInput(ids, "recovery-pmqa", "PMQA"), findings)
	assignGate(t, root, run, items)
	for _, id := range ids {
		moveMember(t, root, id, "review")
	}
	c := coordinatorClaim(t, root, ids...)
	targets := []string{strings.Repeat("c", 40), strings.Repeat("d", 40)}
	for i, target := range targets {
		fixRound(t, root, fixInput(t, root, ids[i], "fix-"+ids[i], run.Commit, run, findings.Findings[i]), run, findings.Findings[i], target)
		c = coordinatorReconcile(t, root, c)
	}
	for i, target := range targets {
		forceAdvance(t, root, batchAdvance(t, root, run.BatchID, target, ids[i]), ids)
	}
	return stuckBatch{root, ids, run, findings.Findings, targets[1], c}
}

func TestReviewAdvanceRefusesMissingAuthorDisposition(t *testing.T) {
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
	root := tempBoard(t)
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

func TestFixDispatchBindsRunOnAdvanceChain(t *testing.T) {
	s := stuckRecoveryBatch(t)
	in := fixInput(t, s.root, s.ids[2], "fix-third", s.target, s.run, s.findings[2])
	testassert.NoErr(t, testassert.ErrOf(PrepareDispatch(s.root, in)), "third member's fix dispatch")
}

func TestFixDispatchStillRejectsForeignRuns(t *testing.T) {
	advanced := func(t *testing.T) (string, DispatchInput, ReviewRun, ReviewFinding) {
		t.Helper()
		root, in, run, f := fixBindingFixture(t)
		next := strings.Repeat("c", 40)
		forceAdvance(t, root, batchAdvance(t, root, run.BatchID, next, in.TaskID), []string{in.TaskID})
		in.Base = next
		return root, in, run, f
	}
	t.Run("off the chain", func(t *testing.T) {
		root, in, run, _ := advanced(t)
		testassert.NoErr(t, WithTransaction(root, reviewScope([]string{in.TaskID}, false), func(tx *Transaction) error {
			var b ReviewBatch
			if _, err := readReviewJSON(tx, reviewBatchName(run.BatchID), &b); err != nil {
				return err
			}
			b.Advances[0].PreviousTarget = strings.Repeat("e", 40)
			return tx.PutGroup(reviewControlGroup, reviewBatchName(run.BatchID), reviewJSON(b))
		}))
		testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, in)), "run outside the advance chain accepted")
	})
	t.Run("other batch", func(t *testing.T) {
		root, in, _, f := advanced(t)
		findings := emptyFindings()
		findings.Findings = []ReviewFinding{f}
		input := archiveInput([]string{in.TaskID}, "stray-pmqa", "PMQA")
		input.BatchID = "stray"
		// Only a binary from before the stray-batch refusal could add this run.
		pointer := control(root, "groups", reviewControlGroup, "task-plans", in.TaskID+".json")
		saved, err := os.ReadFile(pointer)
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.Remove(pointer))
		prepared, _, err := PrepareReviewRun(root, input, archiveRequirements(), nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.WriteFile(pointer, saved, 0o600))
		prepared.LaunchStatus, prepared.ExecutionStatus = "started", "ok"
		if prepared, err = FinalizeReviewRun(root, prepared, structuredReport(findings)); err != nil {
			t.Fatal(err)
		}
		stray := publishRun(t, root, prepared.RunID)
		assignGate(t, root, stray, map[string][]string{f.ID: {in.TaskID}})
		in.Evidence.Fix.Findings[0].RunID = stray.RunID
		testassert.ErrContains(t, testassert.ErrOf(PrepareDispatch(root, in)), stray.RunID+"/"+f.ID, "run of another batch")
	})
	t.Run("superseded", func(t *testing.T) {
		root, in, run, _ := advanced(t)
		input := archiveInput([]string{in.TaskID}, "successor", "PMQA")
		input.Commit = in.Base
		input.PreviousRunID, input.ReviewedCommit = run.RunID, run.Commit
		gateRun(t, root, input, emptyFindings())
		if _, err := PrepareDispatch(root, in); err == nil || !strings.Contains(err.Error(), run.RunID+"/PM-01") || !strings.Contains(err.Error(), "successor") {
			t.Fatalf("superseded run: %v", err)
		}
	})
	t.Run("task outside the run", func(t *testing.T) {
		root := tempBoard(t)
		ids := []string{recoveryMember(t, root, "member"), recoveryMember(t, root, "other")}
		gatePlan(t, root, ids, archiveRequirements())
		f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "需要修复", Evidence: "file.go:1"}
		findings := emptyFindings()
		findings.Findings = []ReviewFinding{f}
		run := gateRun(t, root, archiveInput(ids, "member-pmqa", "PMQA"), findings)
		assignGate(t, root, run, map[string][]string{f.ID: {ids[0]}})
		for _, id := range ids {
			moveMember(t, root, id, "review")
		}
		next := strings.Repeat("c", 40)
		forceAdvance(t, root, batchAdvance(t, root, run.BatchID, next, ids[0]), ids)
		testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, fixInput(t, root, ids[1], "foreign-task", next, run, f))), "finding bound to a member it is not assigned to")
	})
}

// The recovery path uses only supported commands after the stuck state: the
// third member's fix round, a real advance, an incremental run, and closure.
func TestStuckBatchRecoversThroughAdvanceChain(t *testing.T) {
	s := stuckRecoveryBatch(t)
	delivery := strings.Repeat("e", 40)
	in := fixInput(t, s.root, s.ids[2], "fix-third", s.target, s.run, s.findings[2])
	fixRound(t, s.root, in, s.run, s.findings[2], delivery)
	c := coordinatorReconcile(t, s.root, s.c)
	testassert.NoErr(t, AdvanceReviewBatch(s.root, batchAdvance(t, s.root, s.run.BatchID, delivery, s.ids[2])))
	testassert.Err(t, // The completed dispatch stays valid history although its base is no longer
		// the current target, and it is no longer sendable.
		ValidateDispatchEvidence(s.root, in.TaskID, in.ID), "old fix still sendable after the target moved")
	c = coordinatorReconcile(t, s.root, c)
	input := archiveInput(s.ids, "recovery-incremental", "PMQA")
	input.Commit = delivery
	input.PreviousRunID, input.ReviewedCommit = s.run.RunID, s.run.Commit
	passing := gateRun(t, s.root, input, emptyFindings())
	assignGate(t, s.root, passing, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, s.root, map[string]ReviewRoleConclusion{"PMQA": passRole(passing)})))
	c = coordinatorReconcile(t, s.root, c)
	for _, id := range s.ids {
		if c.Members[id].Review == nil || c.Members[id].Review.Status != "closed" {
			t.Fatalf("member %s not closed: %+v", id, c.Members[id].Review)
		}
	}
}

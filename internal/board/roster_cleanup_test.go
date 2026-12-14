package board

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func prepareOffPlanRun(t *testing.T, root, runID, batchID, base, commit string, members ...string) ReviewRun {
	t.Helper()
	in := archiveInput(members, runID, "PMQA")
	in.BatchID, in.Base, in.Commit = batchID, base, commit
	run, _, err := PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")
	testassert.NoErr(t, err, "PrepareReviewRun(%s)", runID)
	return run
}

func cardRevision(t *testing.T, root, id string) uint64 {
	t.Helper()
	var rev uint64
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		s, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		rev = s.Revision
		return nil
	}))
	return rev
}

func replaceTaskGroupLine(text, nextGroup string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "- "+FieldTaskGroup+":") {
			if nextGroup == "" {
				lines[i] = "- " + FieldTaskGroup + ":"
			} else {
				lines[i] = "- " + FieldTaskGroup + ": " + nextGroup
			}
			return strings.Join(lines, "\n")
		}
	}
	return text
}

func TestPathACreateReviewPlanRefusesUnplannedSiblingStrayAndAdopts(t *testing.T) {
	useEnglish(t)
	const group = "20261211-path-a-group"
	root := tempBoard(t)
	a := planGroupCard(t, root, "patha-a", group)
	b := planGroupCard(t, root, "patha-b", group)

	run := prepareOffPlanRun(t, root, "run-patha-stray", "batch-patha-stray", sha("a"), sha("b"), b)
	specABefore := cardSpec(t, root, a)

	// Path A negative control 1: unsealed plan omitting sibling B with stray run is refused.
	unsealed := simpleNAPlan("plan-patha-a", "batch-patha-a", false, sha("a"), sha("b"), a)
	err := CreateReviewPlan(root, unsealed)
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"batch-patha-stray", b})
	requireNoPlanFiles(t, root, a, unsealed.PlanID, "batch-patha-a")
	testassert.Eq(t, cardSpec(t, root, a), specABefore, "refused Path A create modified card A spec")

	// Path A negative control 2: even if the new plan reuses the same batch ID for A alone,
	// sibling B's off-plan run still refuses creation.
	colliding := simpleNAPlan("plan-patha-collide", "batch-patha-stray", false, sha("a"), sha("b"), a)
	err = CreateReviewPlan(root, colliding)
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"batch-patha-stray", b})
	if files := controlFiles(t, root, planName(colliding.PlanID), taskPlanName(a)); files[planName(colliding.PlanID)] != absent || files[taskPlanName(a)] != absent {
		t.Fatalf("refused colliding create wrote plan files: %+v", files)
	}

	// Finalize and publish B's pre-plan stray run, then adopt both A and B together into one group plan.
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	var errFin error
	if run, errFin = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); errFin != nil {
		t.Fatal(errFin)
	}
	run = publishRun(t, root, run.RunID)

	single := ReviewPlan{
		Schema:         1,
		Sealed:         true,
		PlanID:         "plan-patha-adopted",
		Author:         "coordinator",
		Basis:          "adopt sibling stray batch into single group plan",
		CWD:            "/repo",
		ReportLanguage: "zh-CN",
		TaskIDs:        []string{a, b},
		Batches: []ReviewPlanBatch{
			{BatchID: "batch-patha-stray", TaskIDs: []string{b}, Base: sha("a"), TargetCommit: sha("b"), Requirements: archiveRequirements()},
			{BatchID: "batch-patha-group", PreviousBatchID: "batch-patha-stray", TaskIDs: []string{a, b}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()},
		},
	}
	testassert.NoErr(t, CreateReviewPlan(root, single), "adopting stray sibling into single group plan")
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-patha-stray", map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil)))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-patha-group", map[string]ReviewRoleConclusion{}, nil)))
	if problems := CheckReviewGate(root, []string{a, b}); len(problems) != 0 {
		t.Fatalf("adopted plan gate problems: %v", problems)
	}
}

func TestPathBDropBatchesRefusesReopeningSealedPlanOnParallelOrStray(t *testing.T) {
	useEnglish(t)

	setupTwoBatchSealed := func(t *testing.T, group, slug string, advanceTail bool) (string, string, ReviewPlan) {
		t.Helper()
		root := tempBoard(t)
		a := planGroupCard(t, root, slug+"-a", group)
		p := ReviewPlan{
			Schema:         1,
			Sealed:         true,
			PlanID:         "plan-" + slug + "-sealed",
			Author:         "coordinator",
			Basis:          "two-batch sealed plan",
			CWD:            "/repo",
			ReportLanguage: "zh-CN",
			TaskIDs:        []string{a},
			Batches: []ReviewPlanBatch{
				{BatchID: "batch-" + slug + "-1", TaskIDs: []string{a}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
				{BatchID: "batch-" + slug + "-2", PreviousBatchID: "batch-" + slug + "-1", TaskIDs: []string{a}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()},
			},
		}
		testassert.NoErr(t, CreateReviewPlan(root, p))
		if advanceTail {
			// Advance trailing batch without runs while predecessor batch-1 stays open (tail-recovery path).
			testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{
				BatchID:          "batch-" + slug + "-2",
				ExpectedRevision: 1,
				Advance:          ReviewAdvance{PreviousTarget: sha("c"), Target: sha("d"), Reason: "tail advance before run", Deliveries: map[string]string{sha("d"): a}},
			}))
		} else {
			testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-"+slug+"-1", map[string]ReviewRoleConclusion{}, nil)))
		}
		return root, a, readOwedPlan(t, root, p.PlanID)
	}

	for _, advanceTail := range []bool{false, true} {
		mode := "untouched_tail"
		if advanceTail {
			mode = "advanced_tail_recovery"
		}

		t.Run("parallel_unsealed_plan_"+mode, func(t *testing.T) {
			group := "20261211-pathb-par-" + mode
			root, _, sealedPlan := setupTwoBatchSealed(t, group, "par"+mode[:3], advanceTail)
			// Fresh sibling joins group after P1 was sealed, and opens unsealed P2.
			b := planGroupCard(t, root, "pathb-par-b", group)
			p2 := simpleNAPlan("plan-pathb-p2", "batch-pathb-p2", false, sha("a"), sha("b"), b)
			testassert.NoErr(t, CreateReviewPlan(root, p2))

			dropID := sealedPlan.Batches[1].BatchID
			err := ExtendReviewPlan(root, ReviewPlanExtension{
				PlanID:           sealedPlan.PlanID,
				ExpectedRevision: sealedPlan.Revision,
				DropBatches:      []string{dropID},
				Author:           "coordinator",
				Basis:            "attempt reopen sealed plan while P2 is unsealed",
			})
			requireRefusal(t, err, "board.review_evidence_invalid", []string{group, p2.PlanID})
			after := readOwedPlan(t, root, sealedPlan.PlanID)
			testassert.False(t, !after.Sealed || after.Revision != sealedPlan.Revision || len(after.Batches) != 2, "refused Path B drop mutated sealed plan: %+v", after)

			// Positive control: once B leaves the group (P2 becomes inactive), drop succeeds and reopens P1.
			deadEndExit(t, root, b, "archived")
			testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{
				PlanID:           after.PlanID,
				ExpectedRevision: after.Revision,
				DropBatches:      []string{dropID},
				Author:           "coordinator",
				Basis:            "reopen sealed plan once parallel plan is inactive",
			}), "drop_batches after parallel plan exit")
			reopened := readOwedPlan(t, root, sealedPlan.PlanID)
			testassert.False(t, reopened.Sealed || len(reopened.Batches) != 1, "expected reopened 1-batch plan, got %+v", reopened)
		})

		t.Run("unplanned_sibling_stray_"+mode, func(t *testing.T) {
			group := "20261211-pathb-stray-" + mode
			root, _, sealedPlan := setupTwoBatchSealed(t, group, "str"+mode[:3], advanceTail)
			// Fresh sibling joins group after P1 was sealed, and creates an off-plan stray run.
			b := planGroupCard(t, root, "pathb-stray-b", group)
			prepareOffPlanRun(t, root, "run-pathb-stray", "batch-pathb-stray", sha("a"), sha("b"), b)

			dropID := sealedPlan.Batches[1].BatchID
			err := ExtendReviewPlan(root, ReviewPlanExtension{
				PlanID:           sealedPlan.PlanID,
				ExpectedRevision: sealedPlan.Revision,
				DropBatches:      []string{dropID},
				Author:           "coordinator",
				Basis:            "attempt reopen sealed plan while sibling B has stray run",
			})
			requireRefusal(t, err, "board.review_evidence_invalid", []string{"batch-pathb-stray", b})
			after := readOwedPlan(t, root, sealedPlan.PlanID)
			testassert.False(t, !after.Sealed || after.Revision != sealedPlan.Revision || len(after.Batches) != 2, "refused Path B stray drop mutated sealed plan: %+v", after)

			// Positive control: after sibling B leaves the group, drop succeeds and reopens P1.
			deadEndExit(t, root, b, "archived")
			testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{
				PlanID:           after.PlanID,
				ExpectedRevision: after.Revision,
				DropBatches:      []string{dropID},
				Author:           "coordinator",
				Basis:            "reopen sealed plan after stray sibling left",
			}), "drop_batches after stray sibling exit")
			reopened := readOwedPlan(t, root, sealedPlan.PlanID)
			testassert.False(t, reopened.Sealed || len(reopened.Batches) != 1, "expected reopened 1-batch plan, got %+v", reopened)
		})
	}
}

func TestPathCUpdateDocumentRefusesRegroupingReviewedOrPlannedCard(t *testing.T) {
	useEnglish(t)

	t.Run("unpublished_review_run_blocks_all_regroup_directions", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			fromGroup string
			toGroup   string
		}{
			{"standalone-to-group", "", "20261211-pathc-target"},
			{"group-to-other-group", "20261211-pathc-src", "20261211-pathc-dst"},
			{"group-to-standalone", "20261211-pathc-src", ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := tempBoard(t)
				var id string
				if tc.fromGroup == "" {
					id = gateCard(t, root, "pathc-unpub")
				} else {
					id = planGroupCard(t, root, "pathc-unpub", tc.fromGroup)
				}
				prepareOffPlanRun(t, root, "run-pathc-"+tc.name, "batch-pathc-"+tc.name, sha("a"), sha("b"), id)
				beforeSpec := cardSpec(t, root, id)
				beforeRev := cardRevision(t, root, id)

				err := UpdateDocument(root, id, UpdateOptions{
					Document:         "spec.md",
					Text:             replaceTaskGroupLine(beforeSpec, tc.toGroup),
					ExpectedRevision: beforeRev,
					ContractDecision: "user-decision-pathc",
				})
				requireRefusal(t, err, "board.review_evidence_invalid", []string{id, "review run records"})
				testassert.False(t, cardSpec(t, root, id) != beforeSpec || cardRevision(t, root, id) != beforeRev, "refused Path C regroup mutated spec or revision")
			})
		}
	})

	t.Run("published_review_index_blocks_regroup", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "pathc-pub")
		run := prepareOffPlanRun(t, root, "run-pathc-pub", "batch-pathc-pub", sha("a"), sha("b"), id)
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		var err error
		if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
			t.Fatal(err)
		}
		publishRun(t, root, run.RunID)
		beforeSpec := cardSpec(t, root, id)
		beforeRev := cardRevision(t, root, id)

		err = UpdateDocument(root, id, UpdateOptions{
			Document:         "spec.md",
			Text:             replaceTaskGroupLine(beforeSpec, "20261211-pathc-joined"),
			ExpectedRevision: beforeRev,
			ContractDecision: "user-decision-pub",
		})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{id, "review run records"})
		testassert.False(t, cardSpec(t, root, id) != beforeSpec || cardRevision(t, root, id) != beforeRev, "refused published-run regroup mutated card")
	})

	t.Run("planned_card_blocks_regroup", func(t *testing.T) {
		const group = "20261211-pathc-plan"
		root := tempBoard(t)
		id := planGroupCard(t, root, "pathc-planned", group)
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-pathc", "batch-pathc", false, sha("a"), sha("b"), id)))
		beforeSpec := cardSpec(t, root, id)
		beforeRev := cardRevision(t, root, id)

		err := UpdateDocument(root, id, UpdateOptions{
			Document:         "spec.md",
			Text:             replaceTaskGroupLine(beforeSpec, "20261211-pathc-other"),
			ExpectedRevision: beforeRev,
			ContractDecision: "user-decision-plan",
		})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{id, "plan-pathc"})
		testassert.False(t, cardSpec(t, root, id) != beforeSpec || cardRevision(t, root, id) != beforeRev, "refused planned-card regroup mutated card")
	})

	t.Run("unplanned_unreviewed_card_regroup_still_allowed", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "pathc-clean")
		beforeSpec := cardSpec(t, root, id)
		beforeRev := cardRevision(t, root, id)
		testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{
			Document:         "spec.md",
			Text:             replaceTaskGroupLine(beforeSpec, "20261211-pathc-clean-group"),
			ExpectedRevision: beforeRev,
			ContractDecision: "user-decision-clean",
		}), "regrouping unreviewed/unplanned card was refused")
		testassert.Eq(t, TaskGroupFrom(cardSpec(t, root, id)), "20261211-pathc-clean-group", "expected updated TASK_GROUP")
	})

	t.Run("archived_card_keeps_archived_final_refusal", func(t *testing.T) {
		const group = "20261211-pathc-archived"
		root := tempBoard(t)
		id := planGroupCard(t, root, "pathc-arch", group)
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-pathc-arch", "batch-pathc-arch", false, sha("a"), sha("b"), id)))
		deadEndExit(t, root, id, "archived")
		beforeSpec := cardSpec(t, root, id)
		beforeRev := cardRevision(t, root, id)

		err := UpdateDocument(root, id, UpdateOptions{
			Document:         "spec.md",
			Text:             replaceTaskGroupLine(beforeSpec, ""),
			ExpectedRevision: beforeRev,
			ContractDecision: "user-decision-arch",
		})
		requireRefusal(t, err, "board.archived_final", nil)
	})
}

func TestAddMembersRefusesReactivatingInactivePlanWithParallelOrStray(t *testing.T) {
	useEnglish(t)

	t.Run("parallel_unsealed_plan", func(t *testing.T) {
		const group = "20261211-reactivate-par"
		root := tempBoard(t)
		a := planGroupCard(t, root, "rp-a", group)
		b := planGroupCard(t, root, "rp-b", group)
		c := planGroupCard(t, root, "rp-c", group)

		p1 := simpleNAPlan("plan-rp-1", "batch-rp-1", false, sha("a"), sha("b"), a)
		testassert.NoErr(t, CreateReviewPlan(root, p1))
		deadEndExit(t, root, a, "archived")
		p2 := simpleNAPlan("plan-rp-2", "batch-rp-2", false, sha("a"), sha("b"), b)
		testassert.NoErr(t, CreateReviewPlan(root, p2))

		stored := readOwedPlan(t, root, p1.PlanID)
		err := ExtendReviewPlan(root, ReviewPlanExtension{
			PlanID:           stored.PlanID,
			ExpectedRevision: stored.Revision,
			AddMembers:       []string{c},
			Author:           "coordinator",
			Basis:            "attempt reactivating P1 while P2 is active unsealed",
		})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{group, p2.PlanID})
		after := readOwedPlan(t, root, p1.PlanID)
		testassert.False(t, after.Revision != stored.Revision || !slices.Equal(after.TaskIDs, stored.TaskIDs), "refused reactivation mutated P1: %+v", after)
	})

	t.Run("unplanned_sibling_stray_run", func(t *testing.T) {
		const group = "20261211-reactivate-stray"
		root := tempBoard(t)
		a := planGroupCard(t, root, "rs-a", group)
		b := planGroupCard(t, root, "rs-b", group)
		c := planGroupCard(t, root, "rs-c", group)

		p1 := simpleNAPlan("plan-rs-1", "batch-rs-1", false, sha("a"), sha("b"), a)
		testassert.NoErr(t, CreateReviewPlan(root, p1))
		deadEndExit(t, root, a, "archived")
		prepareOffPlanRun(t, root, "run-rs-stray", "batch-rs-stray", sha("a"), sha("b"), b)

		stored := readOwedPlan(t, root, p1.PlanID)
		err := ExtendReviewPlan(root, ReviewPlanExtension{
			PlanID:           stored.PlanID,
			ExpectedRevision: stored.Revision,
			AddMembers:       []string{c},
			Author:           "coordinator",
			Basis:            "attempt reactivating P1 while B holds stray batch",
		})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{"batch-rs-stray", b})
		after := readOwedPlan(t, root, p1.PlanID)
		testassert.False(t, after.Revision != stored.Revision || !slices.Equal(after.TaskIDs, stored.TaskIDs), "refused reactivation mutated P1: %+v", after)
	})
}

func TestDynamicAddMembersObligationBatchAndSealProgress(t *testing.T) {
	useEnglish(t)
	const group = "20261211-dynamic-add-group"
	root := tempBoard(t)
	a := planGroupCard(t, root, "da-a", group)
	b := planGroupCard(t, root, "da-b", group)

	p := simpleNAPlan("plan-da", "batch-da-1", false, sha("a"), sha("b"), a)
	testassert.NoErr(t, CreateReviewPlan(root, p))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-da-1", map[string]ReviewRoleConclusion{}, nil)))

	// Add B to the unsealed plan.
	cur := readOwedPlan(t, root, p.PlanID)
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{
		PlanID:           cur.PlanID,
		ExpectedRevision: cur.Revision,
		AddMembers:       []string{b},
		Author:           "coordinator",
		Basis:            "join B into active group plan",
	}), "add_members")

	// B is unassigned until a batch names it; both completion and plain seal are refused.
	prog, err := ReviewTaskProgress(root, b)
	testassert.NoErr(t, err)
	testassert.True(t, slices.Contains(prog.Pending, "unassigned-member"), "expected unassigned-member pending on B, got %+v", prog.Pending)
	testassert.Err(t, deadEndDone(t, root, b), "new member B moved to done before being assigned a batch")
	cur = readOwedPlan(t, root, p.PlanID)
	testassert.Err(t, ExtendReviewPlan(root, ReviewPlanExtension{
		PlanID:           cur.PlanID,
		ExpectedRevision: cur.Revision,
		Seal:             true,
		Author:           "coordinator",
		Basis:            "attempt seal before B has a batch",
	}), "plan sealed while newly added member B was unassigned")

	// Append batch 2 naming B with seal=true, close batch 2, and verify both A and B pass the gate.
	batch2 := ReviewPlanBatch{
		BatchID:         "batch-da-2",
		PreviousBatchID: "batch-da-1",
		TaskIDs:         []string{b},
		Base:            sha("b"),
		TargetCommit:    sha("c"),
		Requirements:    noReviewRequirements(),
	}
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{
		PlanID:           cur.PlanID,
		ExpectedRevision: cur.Revision,
		Batch:            &batch2,
		Seal:             true,
		Author:           "coordinator",
		Basis:            "cover B and seal group plan",
	}), "append batch for B + seal")
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-da-2", map[string]ReviewRoleConclusion{}, nil)))
	if problems := CheckReviewGate(root, []string{a, b}); len(problems) != 0 {
		t.Fatalf("gate problems after batch 2 closure: %v", problems)
	}
}

func groupSettlement(t *testing.T, root string) GroupEvidenceSettlement {
	t.Helper()
	value, err := GroupEvidenceSettled(context.Background(), root, coordinatorGroup)
	testassert.NoErr(t, err)
	return value
}

// The evidence of a group with a checkpoint stays while a member is still in
// flight, and while a completed wrap-up has no wrap-up Git evidence record:
// the next reconcile verifies that wrap-up in Git once. The reconcile that
// writes the record settles the group.
func TestGroupEvidenceSettlesAfterTheLastWrapUpRecord(t *testing.T) {
	root := tempBoard(t)
	a := coordinatorCard(t, root, "settle-a").Entry.TaskID
	b := coordinatorCard(t, root, "settle-b").Entry.TaskID
	ids := []string{a, b}
	c := coordinatorClaim(t, root, ids...)
	gatePlan(t, root, ids, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	d := prepareTestDispatch(t, root, coordinatorWrapInput(t, root, a, "wrap-settle"))
	verify := func(context.Context, CoordinatorGitFacts) error { return nil }
	reconcile := func() {
		t.Helper()
		var err error
		if c, err = ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), verify); err != nil {
			t.Fatal(err)
		}
		testassert.Eq(t, len(c.BlockedMembers()), 0, "%+v", c.Members)
	}
	reconcile()
	for _, state := range []string{"working", "done"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, state)))
	}
	if got := groupSettlement(t, root); got.Settled {
		t.Fatalf("a member in flight settled the group: %+v", got)
	}
	testassert.NoErr(t, deadEndDone(t, root, b))
	// Both members are done, but the wrap-up of a has no record yet.
	if got := groupSettlement(t, root); got.Settled {
		t.Fatalf("an unrecorded wrap-up settled the group: %+v", got)
	}
	reconcile()
	got := groupSettlement(t, root)
	want := []string{a, b}
	slices.Sort(want)
	testassert.False(t, !got.Settled || !slices.Equal(got.Done, want), "settlement after the record: %+v", got)
	// Even an existing witness cannot stand for a completed round whose
	// original binding is no longer readable.
	scope := LockScope{Tasks: []string{a}}
	testassert.NoErr(t, WithTransaction(root, scope, func(tx *Transaction) error {
		for _, name := range []string{"state", "intent"} {
			path := dispatchPath(d.Input.ID, name)
			raw, err := tx.Read(a, path)
			if err != nil {
				return err
			}
			var record Dispatch
			if err := json.Unmarshal([]byte(raw), &record); err != nil {
				return err
			}
			record.Input.Evidence.WrapUp = nil
			if err := tx.Put(a, path, reviewJSON(record)); err != nil {
				return err
			}
		}
		return nil
	}))
	if got := groupSettlement(t, root); got.Settled {
		t.Fatalf("a completed wrap-up without a binding settled the group: %+v", got)
	}
}

// When the last record exists before the last member finishes, the move into
// done is the step that settles the group: whichever of the two commits last,
// a read after it sees the group settled.
func TestGroupEvidenceSettlesOnTheLastMoveAfterTheRecords(t *testing.T) {
	root := tempBoard(t)
	a := coordinatorCard(t, root, "order-a").Entry.TaskID
	b := coordinatorCard(t, root, "order-b").Entry.TaskID
	ids := []string{a, b}
	c := coordinatorClaim(t, root, ids...)
	gatePlan(t, root, ids, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	d := prepareTestDispatch(t, root, coordinatorWrapInput(t, root, a, "wrap-order"))
	verify := func(context.Context, CoordinatorGitFacts) error { return nil }
	var err error
	if c, err = ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), verify); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"working", "done"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, state)))
	}
	testassert.NoErr(t, testassert.ErrOf(ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), verify)))
	if got := groupSettlement(t, root); got.Settled {
		t.Fatalf("a member in flight settled the group: %+v", got)
	}
	testassert.NoErr(t, deadEndDone(t, root, b))
	if got := groupSettlement(t, root); !got.Settled || len(got.Done) != 2 {
		t.Fatalf("the last move did not settle the group: %+v", got)
	}
}

// Archived and trash members are finished members, but only done members
// contribute to Done; terminated members are listed separately. A group without a checkpoint needs no
// wrap-up record.
func TestGroupEvidenceWithoutCheckpointCountsFinishedMembers(t *testing.T) {
	root := tempBoard(t)
	a := coordinatorCard(t, root, "plain-a").Entry.TaskID
	b := coordinatorCard(t, root, "plain-b").Entry.TaskID
	c := coordinatorCard(t, root, "plain-c").Entry.TaskID
	ids := []string{a, b, c}
	gatePlan(t, root, ids, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	testassert.NoErr(t, deadEndDone(t, root, a))
	deadEndExit(t, root, b, "archived")
	if got := groupSettlement(t, root); got.Settled {
		t.Fatalf("a member in flight settled the group: %+v", got)
	}
	deadEndExit(t, root, c, "trash")
	if got := groupSettlement(t, root); !slices.Equal(got.Terminated, []string{b, c}) {
		t.Fatalf("terminated members: %+v", got)
	}
	if got := groupSettlement(t, root); !got.Settled || !slices.Equal(got.Done, []string{a}) {
		t.Fatalf("settlement: %+v", got)
	}
}

func TestGroupEvidenceOfAnEmptyGroupIsNotSettled(t *testing.T) {
	root := tempBoard(t)
	if got := groupSettlement(t, root); got.Settled || len(got.Done) != 0 {
		t.Fatalf("an empty group settled: %+v", got)
	}
	testassert.Err(t, testassert.ErrOf(GroupEvidenceSettled(context.Background(), root, "not a group")), "an invalid group identity was accepted")
}

func TestHistoricalWrapRequiresTargetInOriginalPlan(t *testing.T) {
	root, in := bindTargetFixture(t, "history-plan-target", "", false)
	check := func() error {
		return WithTransaction(root, LockScope{Tasks: []string{in.TaskID}, Groups: []string{reviewControlGroup}, ReadOnly: true}, func(tx *Transaction) error {
			return validateDispatchWrapUp(tx, in, false, true)
		})
	}
	testassert.NoErr(t, check(), "recorded history")
	g := &in.Evidence.WrapUp.Git
	in.Base = strings.Repeat("c", 40)
	g.ReviewBase, g.ReviewTarget, g.SourceCommit = "", in.Base, in.Base
	testassert.ErrContains(t, check(), "historical review target", "target absent from the original plan")
}

package board

import (
	"slices"
	"strings"
	"testing"
)

func prepareOffPlanRun(t *testing.T, root, runID, batchID, base, commit string, members ...string) ReviewRun {
	t.Helper()
	in := archiveInput(members, runID, "PMQA")
	in.BatchID, in.Base, in.Commit = batchID, base, commit
	run, _, err := PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")
	if err != nil {
		t.Fatalf("PrepareReviewRun(%s): %v", runID, err)
	}
	return run
}

func cardRevision(t *testing.T, root, id string) uint64 {
	t.Helper()
	var rev uint64
	if err := WithTransaction(root, LockScope{Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		s, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		rev = s.Revision
		return nil
	}); err != nil {
		t.Fatal(err)
	}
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
	if cardSpec(t, root, a) != specABefore {
		t.Fatal("refused Path A create modified card A spec")
	}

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
	if err := CreateReviewPlan(root, single); err != nil {
		t.Fatalf("adopting stray sibling into single group plan failed: %v", err)
	}
	assignGate(t, root, run, map[string][]string{})
	if _, err := deadEndClose(t, root, "batch-patha-stray", map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := deadEndClose(t, root, "batch-patha-group", map[string]ReviewRoleConclusion{}, nil); err != nil {
		t.Fatal(err)
	}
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
		if err := CreateReviewPlan(root, p); err != nil {
			t.Fatal(err)
		}
		if advanceTail {
			// Advance trailing batch without runs while predecessor batch-1 stays open (tail-recovery path).
			if err := AdvanceReviewBatch(root, ReviewBatchAdvance{
				BatchID:          "batch-" + slug + "-2",
				ExpectedRevision: 1,
				Advance:          ReviewAdvance{PreviousTarget: sha("c"), Target: sha("d"), Reason: "tail advance before run", Deliveries: map[string]string{sha("d"): a}},
			}); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := deadEndClose(t, root, "batch-"+slug+"-1", map[string]ReviewRoleConclusion{}, nil); err != nil {
				t.Fatal(err)
			}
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
			if err := CreateReviewPlan(root, p2); err != nil {
				t.Fatal(err)
			}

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
			if !after.Sealed || after.Revision != sealedPlan.Revision || len(after.Batches) != 2 {
				t.Fatalf("refused Path B drop mutated sealed plan: %+v", after)
			}

			// Positive control: once B leaves the group (P2 becomes inactive), drop succeeds and reopens P1.
			deadEndExit(t, root, b, "archived")
			if err := ExtendReviewPlan(root, ReviewPlanExtension{
				PlanID:           after.PlanID,
				ExpectedRevision: after.Revision,
				DropBatches:      []string{dropID},
				Author:           "coordinator",
				Basis:            "reopen sealed plan once parallel plan is inactive",
			}); err != nil {
				t.Fatalf("drop_batches after parallel plan exit failed: %v", err)
			}
			reopened := readOwedPlan(t, root, sealedPlan.PlanID)
			if reopened.Sealed || len(reopened.Batches) != 1 {
				t.Fatalf("expected reopened 1-batch plan, got %+v", reopened)
			}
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
			if !after.Sealed || after.Revision != sealedPlan.Revision || len(after.Batches) != 2 {
				t.Fatalf("refused Path B stray drop mutated sealed plan: %+v", after)
			}

			// Positive control: after sibling B leaves the group, drop succeeds and reopens P1.
			deadEndExit(t, root, b, "archived")
			if err := ExtendReviewPlan(root, ReviewPlanExtension{
				PlanID:           after.PlanID,
				ExpectedRevision: after.Revision,
				DropBatches:      []string{dropID},
				Author:           "coordinator",
				Basis:            "reopen sealed plan after stray sibling left",
			}); err != nil {
				t.Fatalf("drop_batches after stray sibling exit failed: %v", err)
			}
			reopened := readOwedPlan(t, root, sealedPlan.PlanID)
			if reopened.Sealed || len(reopened.Batches) != 1 {
				t.Fatalf("expected reopened 1-batch plan, got %+v", reopened)
			}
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
				if cardSpec(t, root, id) != beforeSpec || cardRevision(t, root, id) != beforeRev {
					t.Fatal("refused Path C regroup mutated spec or revision")
				}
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
		if cardSpec(t, root, id) != beforeSpec || cardRevision(t, root, id) != beforeRev {
			t.Fatal("refused published-run regroup mutated card")
		}
	})

	t.Run("planned_card_blocks_regroup", func(t *testing.T) {
		const group = "20261211-pathc-plan"
		root := tempBoard(t)
		id := planGroupCard(t, root, "pathc-planned", group)
		if err := CreateReviewPlan(root, simpleNAPlan("plan-pathc", "batch-pathc", false, sha("a"), sha("b"), id)); err != nil {
			t.Fatal(err)
		}
		beforeSpec := cardSpec(t, root, id)
		beforeRev := cardRevision(t, root, id)

		err := UpdateDocument(root, id, UpdateOptions{
			Document:         "spec.md",
			Text:             replaceTaskGroupLine(beforeSpec, "20261211-pathc-other"),
			ExpectedRevision: beforeRev,
			ContractDecision: "user-decision-plan",
		})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{id, "plan-pathc"})
		if cardSpec(t, root, id) != beforeSpec || cardRevision(t, root, id) != beforeRev {
			t.Fatal("refused planned-card regroup mutated card")
		}
	})

	t.Run("unplanned_unreviewed_card_regroup_still_allowed", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "pathc-clean")
		beforeSpec := cardSpec(t, root, id)
		beforeRev := cardRevision(t, root, id)

		if err := UpdateDocument(root, id, UpdateOptions{
			Document:         "spec.md",
			Text:             replaceTaskGroupLine(beforeSpec, "20261211-pathc-clean-group"),
			ExpectedRevision: beforeRev,
			ContractDecision: "user-decision-clean",
		}); err != nil {
			t.Fatalf("regrouping unreviewed/unplanned card was refused: %v", err)
		}
		if got := TaskGroupFrom(cardSpec(t, root, id)); got != "20261211-pathc-clean-group" {
			t.Fatalf("expected updated TASK_GROUP, got %q", got)
		}
	})

	t.Run("archived_card_keeps_archived_final_refusal", func(t *testing.T) {
		const group = "20261211-pathc-archived"
		root := tempBoard(t)
		id := planGroupCard(t, root, "pathc-arch", group)
		if err := CreateReviewPlan(root, simpleNAPlan("plan-pathc-arch", "batch-pathc-arch", false, sha("a"), sha("b"), id)); err != nil {
			t.Fatal(err)
		}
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
		if err := CreateReviewPlan(root, p1); err != nil {
			t.Fatal(err)
		}
		deadEndExit(t, root, a, "archived")
		p2 := simpleNAPlan("plan-rp-2", "batch-rp-2", false, sha("a"), sha("b"), b)
		if err := CreateReviewPlan(root, p2); err != nil {
			t.Fatal(err)
		}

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
		if after.Revision != stored.Revision || !slices.Equal(after.TaskIDs, stored.TaskIDs) {
			t.Fatalf("refused reactivation mutated P1: %+v", after)
		}
	})

	t.Run("unplanned_sibling_stray_run", func(t *testing.T) {
		const group = "20261211-reactivate-stray"
		root := tempBoard(t)
		a := planGroupCard(t, root, "rs-a", group)
		b := planGroupCard(t, root, "rs-b", group)
		c := planGroupCard(t, root, "rs-c", group)

		p1 := simpleNAPlan("plan-rs-1", "batch-rs-1", false, sha("a"), sha("b"), a)
		if err := CreateReviewPlan(root, p1); err != nil {
			t.Fatal(err)
		}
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
		if after.Revision != stored.Revision || !slices.Equal(after.TaskIDs, stored.TaskIDs) {
			t.Fatalf("refused reactivation mutated P1: %+v", after)
		}
	})
}

func TestDynamicAddMembersObligationBatchAndSealProgress(t *testing.T) {
	useEnglish(t)
	const group = "20261211-dynamic-add-group"
	root := tempBoard(t)
	a := planGroupCard(t, root, "da-a", group)
	b := planGroupCard(t, root, "da-b", group)

	p := simpleNAPlan("plan-da", "batch-da-1", false, sha("a"), sha("b"), a)
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatal(err)
	}
	if _, err := deadEndClose(t, root, "batch-da-1", map[string]ReviewRoleConclusion{}, nil); err != nil {
		t.Fatal(err)
	}

	// Add B to the unsealed plan.
	cur := readOwedPlan(t, root, p.PlanID)
	if err := ExtendReviewPlan(root, ReviewPlanExtension{
		PlanID:           cur.PlanID,
		ExpectedRevision: cur.Revision,
		AddMembers:       []string{b},
		Author:           "coordinator",
		Basis:            "join B into active group plan",
	}); err != nil {
		t.Fatalf("add_members failed: %v", err)
	}

	// B is unassigned until a batch names it; both completion and plain seal are refused.
	prog, err := ReviewTaskProgress(root, b)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(prog.Pending, "unassigned-member") {
		t.Fatalf("expected unassigned-member pending on B, got %+v", prog.Pending)
	}
	if err := deadEndDone(t, root, b); err == nil {
		t.Fatal("new member B moved to done before being assigned a batch")
	}
	cur = readOwedPlan(t, root, p.PlanID)
	if err := ExtendReviewPlan(root, ReviewPlanExtension{
		PlanID:           cur.PlanID,
		ExpectedRevision: cur.Revision,
		Seal:             true,
		Author:           "coordinator",
		Basis:            "attempt seal before B has a batch",
	}); err == nil {
		t.Fatal("plan sealed while newly added member B was unassigned")
	}

	// Append batch 2 naming B with seal=true, close batch 2, and verify both A and B pass the gate.
	batch2 := ReviewPlanBatch{
		BatchID:         "batch-da-2",
		PreviousBatchID: "batch-da-1",
		TaskIDs:         []string{b},
		Base:            sha("b"),
		TargetCommit:    sha("c"),
		Requirements:    noReviewRequirements(),
	}
	if err := ExtendReviewPlan(root, ReviewPlanExtension{
		PlanID:           cur.PlanID,
		ExpectedRevision: cur.Revision,
		Batch:            &batch2,
		Seal:             true,
		Author:           "coordinator",
		Basis:            "cover B and seal group plan",
	}); err != nil {
		t.Fatalf("append batch for B + seal failed: %v", err)
	}
	if _, err := deadEndClose(t, root, "batch-da-2", map[string]ReviewRoleConclusion{}, nil); err != nil {
		t.Fatal(err)
	}
	if problems := CheckReviewGate(root, []string{a, b}); len(problems) != 0 {
		t.Fatalf("gate problems after batch 2 closure: %v", problems)
	}
}

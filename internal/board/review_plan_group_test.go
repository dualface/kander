package board

import (
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
	"github.com/dualface/kander/v2/internal/testassert"
)

func planGroupCard(t *testing.T, root, slug, group string) string {
	t.Helper()
	id := gateCard(t, root, slug)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		s, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		text, err := setMetadata(s.Text, FieldTaskGroup, group)
		if err != nil {
			return err
		}
		return tx.Put(id, "spec.md", text)
	}))
	return id
}

func simpleNAPlan(planID, batchID string, sealed bool, base, target string, members ...string) ReviewPlan {
	return ReviewPlan{
		Schema:         1,
		PlanID:         planID,
		Sealed:         sealed,
		Author:         "coordinator",
		Basis:          "group plan rule fixture",
		CWD:            "/repo",
		ReportLanguage: "zh-CN",
		TaskIDs:        members,
		Batches: []ReviewPlanBatch{{
			BatchID:      batchID,
			TaskIDs:      members,
			Base:         base,
			TargetCommit: target,
			Requirements: noReviewRequirements(),
		}},
	}
}

func TestGroupPlanCreationRefusesParallelUnsealedPlan(t *testing.T) {
	useEnglish(t)
	const group = "20261207-parallel-group"
	for _, sealed := range []bool{false, true} {
		name := "unsealed"
		if sealed {
			name = "sealed"
		}
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			a := planGroupCard(t, root, "par-a", group)
			b := planGroupCard(t, root, "par-b", group)
			first := simpleNAPlan("plan-group-primary", "batch-primary", false, sha("a"), sha("b"), a)
			testassert.NoErr(t, CreateReviewPlan(root, first))
			specBefore := cardSpec(t, root, b)
			second := simpleNAPlan("plan-parallel-b", "batch-parallel-b", sealed, sha("a"), sha("b"), b)
			err := CreateReviewPlan(root, second)
			requireRefusal(t, err, "board.review_evidence_invalid", []string{group, first.PlanID, "add_members"})
			requireNoPlanFiles(t, root, b, second.PlanID, "batch-parallel-b")
			testassert.Eq(t, cardSpec(t, root, b), specBefore, "refused parallel plan modified card spec")
		})
	}
}

func TestGroupPlanCreationAllowedWhenExistingPlansSealedOrInactive(t *testing.T) {
	useEnglish(t)
	cases := []struct {
		name  string
		setup func(t *testing.T, root, group, a, b string)
	}{
		{
			name: "existing plan is sealed",
			setup: func(t *testing.T, root, _, a, _ string) {
				testassert.NoErr(t, CreateHistoricalReviewPlan(root, simpleNAPlan("plan-sealed-old", "batch-sealed-old", true, sha("a"), sha("b"), a)))
			},
		},
		{
			name: "existing unsealed plan member is done",
			setup: func(t *testing.T, root, _, a, _ string) {
				testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-done-old", "batch-done-old", false, sha("a"), sha("b"), a)))
				relocateCards(t, root, "done", a)
			},
		},
		{
			name: "existing unsealed plan member is archived and excluded",
			setup: func(t *testing.T, root, _, a, _ string) {
				testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-arch-old", "batch-arch-old", false, sha("a"), sha("b"), a)))
				deadEndExit(t, root, a, "archived")
			},
		},
		{
			name: "existing unsealed plan member is trashed",
			setup: func(t *testing.T, root, _, a, _ string) {
				testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-trash-old", "batch-trash-old", false, sha("a"), sha("b"), a)))
				deadEndExit(t, root, a, "trash")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const group = "20261207-inactive-group"
			root := tempBoard(t)
			a := planGroupCard(t, root, "inact-a", group)
			b := planGroupCard(t, root, "inact-b", group)
			tc.setup(t, root, group, a, b)
			next := simpleNAPlan("plan-next-b", "batch-next-b", true, sha("a"), sha("b"), b)
			testassert.NoErr(t, CreateReviewPlan(root, next), "expected plan creation to succeed")
			stored, err := ReadReviewPlan(root, next.PlanID)
			testassert.False(t, err != nil || !stored.Sealed || !slices.Equal(stored.TaskIDs, []string{b}), "stored plan mismatch: %+v %v", stored, err)
		})
	}
}

func TestGroupPlanIdempotentReplayAllowedAfterGroupRules(t *testing.T) {
	useEnglish(t)
	const group = "20261207-replay-group"
	root := tempBoard(t)
	a := planGroupCard(t, root, "replay-a", group)
	p := simpleNAPlan("plan-replay", "batch-replay", true, sha("a"), sha("b"), a)
	testassert.NoErr(t, CreateReviewPlan(root, p))
	// A new unplanned member arrives in the same group; replaying the exact
	// same plan ID and content must still succeed.
	_ = planGroupCard(t, root, "replay-b", group)
	testassert.NoErr(t, CreateReviewPlan(root, p), "idempotent plan replay was refused")
}

func TestGroupPlanSealEntrancesRefuseAndAllowByUnplannedMembers(t *testing.T) {
	useEnglish(t)
	for _, siblingState := range []string{"working", "todo"} {
		t.Run("unplanned_in_"+siblingState, func(t *testing.T) {
			const group = "20261207-seal-entrances-group"
			setupPair := func(t *testing.T, slug string) (root, a, b string) {
				t.Helper()
				root = tempBoard(t)
				a = planGroupCard(t, root, slug+"-a", group)
				if siblingState == "todo" {
					b = modelTodoCard(t, root, slug+"-b", group).Entry.TaskID
				} else {
					b = planGroupCard(t, root, slug+"-b", group)
				}
				return root, a, b
			}

			t.Run("entrance_1_create_sealed", func(t *testing.T) {
				root, a, b := setupPair(t, "e1")
				specBefore := cardSpec(t, root, a)
				p := simpleNAPlan("plan-e1", "batch-e1", true, sha("a"), sha("b"), a)
				err := CreateReviewPlan(root, p)
				requireRefusal(t, err, "board.review_evidence_invalid", []string{group, b, "add_members", "coordinator remove-member"})
				requireNoPlanFiles(t, root, a, p.PlanID, "batch-e1")
				testassert.Eq(t, cardSpec(t, root, a), specBefore, "refused sealed create modified card spec")
				// Removing the unplanned member from the group (archived/excluded) lets create+seal succeed.
				deadEndExit(t, root, b, "archived")
				testassert.NoErr(t, CreateReviewPlan(root, p), "create with seal failed after unplanned member left")
			})

			t.Run("entrance_2_extend_seal", func(t *testing.T) {
				root, a, b := setupPair(t, "e2")
				p := simpleNAPlan("plan-e2", "batch-e2", false, sha("a"), sha("b"), a)
				testassert.NoErr(t, CreateReviewPlan(root, p))
				testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-e2", map[string]ReviewRoleConclusion{}, nil)))
				before := readOwedPlan(t, root, p.PlanID)
				err := ExtendReviewPlan(root, ReviewPlanExtension{
					PlanID:           before.PlanID,
					ExpectedRevision: before.Revision,
					Seal:             true,
					Author:           "coordinator",
					Basis:            "attempt early seal",
				})
				requireRefusal(t, err, "board.review_evidence_invalid", []string{group, b, "add_members", "coordinator remove-member"})
				after := readOwedPlan(t, root, p.PlanID)
				testassert.False(t, after.Revision != before.Revision || after.Sealed, "refused seal mutated plan: %+v", after)
				deadEndExit(t, root, b, "archived")
				testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{
					PlanID:           after.PlanID,
					ExpectedRevision: after.Revision,
					Seal:             true,
					Author:           "coordinator",
					Basis:            "seal after unplanned member left",
				}), "plain seal failed once group was covered")
				sealed := readOwedPlan(t, root, p.PlanID)
				testassert.True(t, sealed.Sealed, "plan was not sealed")
			})

			t.Run("entrance_3_extend_batch_and_seal", func(t *testing.T) {
				root, a, b := setupPair(t, "e3")
				p := simpleNAPlan("plan-e3", "batch-e3-1", false, sha("a"), sha("b"), a)
				testassert.NoErr(t, CreateReviewPlan(root, p))
				testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-e3-1", map[string]ReviewRoleConclusion{}, nil)))
				before := readOwedPlan(t, root, p.PlanID)
				nextBatch := ReviewPlanBatch{
					BatchID:         "batch-e3-2",
					PreviousBatchID: "batch-e3-1",
					TaskIDs:         []string{a},
					Base:            sha("b"),
					TargetCommit:    sha("c"),
					Requirements:    noReviewRequirements(),
				}
				err := ExtendReviewPlan(root, ReviewPlanExtension{
					PlanID:           before.PlanID,
					ExpectedRevision: before.Revision,
					Batch:            &nextBatch,
					Seal:             true,
					Author:           "coordinator",
					Basis:            "attempt batch+seal early",
				})
				requireRefusal(t, err, "board.review_evidence_invalid", []string{group, b, "add_members", "coordinator remove-member"})
				after := readOwedPlan(t, root, p.PlanID)
				testassert.False(t, after.Revision != before.Revision || after.Sealed || len(after.Batches) != 1, "refused batch+seal mutated plan: %+v", after)
				testassert.Eq(t, controlFiles(t, root, reviewBatchName(nextBatch.BatchID))[reviewBatchName(nextBatch.BatchID)], absent, "refused batch+seal wrote batch record")
				deadEndExit(t, root, b, "archived")
				testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{
					PlanID:           after.PlanID,
					ExpectedRevision: after.Revision,
					Batch:            &nextBatch,
					Seal:             true,
					Author:           "coordinator",
					Basis:            "batch+seal once group covered",
				}), "batch+seal failed once group was covered")
				sealed := readOwedPlan(t, root, p.PlanID)
				testassert.False(t, !sealed.Sealed || len(sealed.Batches) != 2, "batch+seal did not seal and append: %+v", sealed)
			})
		})
	}
}

func TestGroupPlanIgnoresTerminalPrunedAndPreUpgradeCards(t *testing.T) {
	useEnglish(t)
	t.Run("pruned_archived_members_do_not_block_create_or_seal", func(t *testing.T) {
		const group = "20261207-pruned-group"
		root := tempBoard(t)
		old := planGroupCard(t, root, "pruned-old", group)
		oldPlan := simpleNAPlan("plan-old", "batch-old", true, sha("a"), sha("b"), old)
		testassert.NoErr(t, CreateReviewPlan(root, oldPlan))
		deadEndExit(t, root, old, "archived")
		testassert.NoErr(t, testassert.ErrOf(PruneArchived(root)))
		// Verify prune deleted both pointer and exclusion record of the archived card.
		files := controlFiles(t, root, taskPlanName(old), exclusionName(old))
		testassert.False(t, files[taskPlanName(old)] != absent || files[exclusionName(old)] != absent, "expected pruned pointer and exclusion to be absent: %+v", files)
		fresh := planGroupCard(t, root, "pruned-fresh", group)
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-fresh", "batch-fresh", true, sha("b"), sha("c"), fresh)), "pruned archived card blocked new sealed plan")
	})

	t.Run("legacy_done_card_without_pointer_does_not_block_seal", func(t *testing.T) {
		const group = "20261207-legacy-done-group"
		root := tempBoard(t)
		legacy := planGroupCard(t, root, "legacy-done", group)
		relocateCards(t, root, "done", legacy)
		fresh := planGroupCard(t, root, "legacy-fresh", group)
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-legacy-fresh", "batch-legacy-fresh", true, sha("a"), sha("b"), fresh)), "legacy done card without pointer blocked sealed plan")
	})

	t.Run("pre_upgrade_two_plan_member_does_not_block_sealing_group_plan", func(t *testing.T) {
		const group = "20261207-preupgrade-group"
		root := tempBoard(t)
		a := planGroupCard(t, root, "pre-a", group)
		b := planGroupCard(t, root, "pre-b", group)
		c := planGroupCard(t, root, "pre-c", group)
		// Construct pre-upgrade state: b has its own sealed plan, a and c have an unsealed group plan.
		testassert.NoErr(t, CreateHistoricalReviewPlan(root, simpleNAPlan("plan-b-old", "batch-b-old", true, sha("a"), sha("b"), b)))
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-ac", "batch-ac", false, sha("a"), sha("c"), a, c)))
		testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-ac", map[string]ReviewRoleConclusion{}, nil)))
		ac := readOwedPlan(t, root, "plan-ac")
		testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{
			PlanID:           ac.PlanID,
			ExpectedRevision: ac.Revision,
			Seal:             true,
			Author:           "coordinator",
			Basis:            "seal group plan while b already has its own historical plan",
		}), "pre-upgrade card with its own plan blocked sealing the group plan")
	})
}

func TestGroupPlanStandaloneOrchestratedSelfExecutedNAAndRemoveMember(t *testing.T) {
	useEnglish(t)
	t.Run("standalone_cards_unchanged", func(t *testing.T) {
		root := tempBoard(t)
		a := planGroupCard(t, root, "solo-a", "")
		b := planGroupCard(t, root, "solo-b", "")
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-solo-a", "batch-solo-a", true, sha("a"), sha("b"), a)), "standalone sealed create")
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-solo-b", "batch-solo-b", false, sha("a"), sha("b"), b)), "standalone unsealed create")
		testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-solo-b", map[string]ReviewRoleConclusion{}, nil)))
		pb := readOwedPlan(t, root, "plan-solo-b")
		testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: pb.PlanID, ExpectedRevision: pb.Revision, Seal: true, Author: "codex", Basis: "seal standalone"}), "standalone seal")
	})

	t.Run("orchestrated_add_members_and_seal", func(t *testing.T) {
		const group = "20261207-orch-flow-group"
		root := tempBoard(t)
		a := planGroupCard(t, root, "orch-a", group)
		lateSnap := modelTodoCard(t, root, "orch-b", group)
		b := lateSnap.Entry.TaskID
		// Create unsealed group plan for a while b is still in todo.
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-orch", "batch-orch-1", false, sha("a"), sha("b"), a)))
		testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-orch-1", map[string]ReviewRoleConclusion{}, nil)))
		// Start b, join via add_members, append batch for b, close, and seal.
		startGroupCard(t, root, lateSnap)
		p := readOwedPlan(t, root, "plan-orch")
		testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, AddMembers: []string{b}, Author: "coordinator", Basis: "late member started"}))
		p = readOwedPlan(t, root, "plan-orch")
		second := ReviewPlanBatch{BatchID: "batch-orch-2", PreviousBatchID: "batch-orch-1", TaskIDs: []string{b}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()}
		testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Batch: &second, Seal: true, Author: "coordinator", Basis: "cover b and seal"}))
		testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-orch-2", map[string]ReviewRoleConclusion{}, nil)))
		if problems := CheckReviewGate(root, []string{a, b}); len(problems) != 0 {
			t.Fatalf("review gate problems: %v", problems)
		}
	})

	t.Run("self_executed_and_explicit_na_group_plan", func(t *testing.T) {
		const group = "20261207-self-na-group"
		root := tempBoard(t)
		a := planGroupCard(t, root, "self-a", group)
		b := planGroupCard(t, root, "self-b", group)
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-self-na", "batch-self-na", true, sha("a"), sha("b"), a, b)))
		testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-self-na", map[string]ReviewRoleConclusion{}, nil)))
		if problems := CheckReviewGate(root, []string{a, b}); len(problems) != 0 {
			t.Fatalf("review gate problems: %v", problems)
		}
	})

	t.Run("removed_member_is_standalone_and_does_not_block_group_seal", func(t *testing.T) {
		root := tempBoard(t)
		ids, ckpt := removeGroup(t, root, "rem-a", "rem-b")
		aSnap := transactionSnapshot(t, root, ids[0])
		startGroupCard(t, root, aSnap)
		ckpt = coordinatorReconcile(t, root, ckpt)
		// Before remove-member, sealing a's plan is refused because b is still an unplanned member of the group.
		err := CreateReviewPlan(root, simpleNAPlan("plan-rem-a", "batch-rem-a", true, sha("a"), sha("b"), ids[0]))
		requireRefusal(t, err, "board.review_evidence_invalid", []string{ckpt.GroupID, ids[1], "coordinator remove-member"})
		// Remove unstarted member b via coordinator remove-member (clears TASK_GROUP).
		testassert.NoErr(t, testassert.ErrOf(RemoveCoordinatorMember(t.Context(), root, removeRequest(ckpt, ids[1]))))
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-rem-a", "batch-rem-a", true, sha("a"), sha("b"), ids[0])), "group plan seal after remove-member")
		// Start removed card b as a standalone card and verify it can create and seal its own plan.
		bSnap := transactionSnapshot(t, root, ids[1])
		testassert.Eq(t, TaskGroupFrom(bSnap.Text), "", "removed card still has TASK_GROUP")
		startGroupCard(t, root, bSnap)
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-rem-b", "batch-rem-b", true, sha("a"), sha("c"), ids[1])), "removed card could not create and seal its own standalone plan")
	})
}

func TestGroupPlanGolfPreventionReplay(t *testing.T) {
	useEnglish(t)
	t.Run("card2_first_all_three_seal_entrances_refused", func(t *testing.T) {
		const group = "20261207-golf-replay-1"
		root := tempBoard(t)
		card1 := planGroupCard(t, root, "golf1-c1", group)
		card2 := planGroupCard(t, root, "golf1-c2", group)
		card3 := planGroupCard(t, root, "golf1-c3", group)

		// Entrance 1: card2 tries to create its own sealed plan.
		err := CreateReviewPlan(root, simpleNAPlan("plan-c2-sealed", "batch-c2-sealed", true, sha("a"), sha("b"), card2))
		requireRefusal(t, err, "board.review_evidence_invalid", []string{group, card1, card3, "add_members", "coordinator remove-member"})
		// Card2 creates an unsealed plan first, closes its batch, then tries entrances 2 and 3.
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-c2", "batch-c2-1", false, sha("a"), sha("b"), card2)))
		testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch-c2-1", map[string]ReviewRoleConclusion{}, nil)))
		p := readOwedPlan(t, root, "plan-c2")

		// Entrance 2: plain seal.
		err = ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Seal: true, Author: "codex", Basis: "seal card2 alone"})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{group, card1, card3, "add_members", "coordinator remove-member"})

		// Entrance 3: batch + seal.
		extra := ReviewPlanBatch{BatchID: "batch-c2-2", PreviousBatchID: "batch-c2-1", TaskIDs: []string{card2}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()}
		err = ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Batch: &extra, Seal: true, Author: "codex", Basis: "batch+seal card2 alone"})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{group, card1, card3, "add_members", "coordinator remove-member"})
	})

	t.Run("group_plan_first_unsealed_card2_parallel_plan_refused", func(t *testing.T) {
		const group = "20261207-golf-replay-2"
		root := tempBoard(t)
		card1 := planGroupCard(t, root, "golf2-c1", group)
		card2 := planGroupCard(t, root, "golf2-c2", group)
		card3 := planGroupCard(t, root, "golf2-c3", group)
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-group", "batch-group", false, sha("a"), sha("b"), card1, card3)))
		err := CreateReviewPlan(root, simpleNAPlan("plan-c2-own", "batch-c2-own", false, sha("a"), sha("b"), card2))
		requireRefusal(t, err, "board.review_evidence_invalid", []string{group, "plan-group", "add_members"})
		requireNoPlanFiles(t, root, card2, "plan-c2-own", "batch-c2-own")
	})
}

func TestGroupPlanKernelRefusalMappings(t *testing.T) {
	useEnglish(t)
	err := createRefusal("plan-k", reviewplan.Create{
		Batches: 1, Seal: true, CoversAll: true, Chain: true,
		NoUnplannedRuns: true, MembersFree: true, GroupFree: false, GroupCovered: false,
	})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"plan creation refused", "create", "GroupFree", "GroupCovered"})

	sealedState := reviewplan.State{Planned: true, Count: 1, Closed: make([]bool, 1), Touched: make([]bool, 1)}
	err = sealRefusal("plan-k", sealedState, reviewplan.Seal{Cas: true, AllAssigned: true, NoDropOwed: true, GroupCovered: false})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"plan extension refused", "seal", "GroupCovered"})

	err = appendRefusal("plan-k", sealedState, reviewplan.Params{MaxBatch: 2}, reviewplan.Append{
		Seal: true, Cas: true, Binding: true, MembersActive: true, PreviousClosed: true,
		Requirements: true, AllAssigned: true, NoDropOwed: true, GroupCovered: false,
	})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"plan extension refused", "append", "GroupCovered"})
	testassert.NotContains(t, err.Error(), "AllAssigned", "unexpected false fact in appendRefusal: %v", err)
}

func TestGroupPlanOffPlanRunRefusalAndStrictGroupFree(t *testing.T) {
	useEnglish(t)

	t.Run("new_off_plan_run_refused_while_unsealed_group_plan_exists", func(t *testing.T) {
		const group = "20261207-stray-block-group"
		root := tempBoard(t)
		a := planGroupCard(t, root, "sb-a", group)
		b := planGroupCard(t, root, "sb-b", group)
		testassert.NoErr(t, CreateReviewPlan(root, simpleNAPlan("plan-sb", "batch-sb", false, sha("a"), sha("b"), a)))
		in := archiveInput([]string{b}, "sb-stray-run", "PMQA")
		in.BatchID, in.Base, in.Commit = "sb-stray-batch", sha("a"), sha("b")
		_, _, err := PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")
		requireRefusal(t, err, "board.review_evidence_invalid", []string{group, "plan-sb", "add_members"})
		if got := controlFiles(t, root, reviewRunName(in.RunID), reviewBatchName(in.BatchID)); got[reviewRunName(in.RunID)] != absent || got[reviewBatchName(in.BatchID)] != absent {
			t.Fatalf("refused off-plan run wrote records: %+v", got)
		}
	})

	t.Run("stray_adopting_parallel_plan_is_still_refused_by_group_free", func(t *testing.T) {
		const group = "20261207-stray-strict-group"
		root := tempBoard(t)
		a := planGroupCard(t, root, "ss-a", group)
		b := planGroupCard(t, root, "ss-b", group)
		in := archiveInput([]string{b}, "ss-stray-run", "PMQA")
		in.BatchID, in.Base, in.Commit = "ss-stray", sha("a"), sha("b")
		run, _, err := PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
			t.Fatal(err)
		}
		run = publishRun(t, root, run.RunID)
		strayBefore := controlFiles(t, root, reviewRunName(run.RunID), reviewBatchName("ss-stray"))
		testassert.NoErr(t, CreateHistoricalReviewPlan(root, simpleNAPlan("plan-ss-group", "batch-ss-group", false, sha("a"), sha("b"), a)))
		specBefore := cardSpec(t, root, b)
		for _, sealed := range []bool{false, true} {
			adopt := ReviewPlan{
				Schema: 1, Sealed: sealed, PlanID: "plan-ss-b", Author: "coordinator", Basis: "attempt parallel stray adoption",
				CWD: "/repo", ReportLanguage: "zh-CN", TaskIDs: []string{b},
				Batches: []ReviewPlanBatch{{BatchID: "ss-stray", TaskIDs: []string{b}, Base: sha("a"), TargetCommit: sha("b"), Requirements: archiveRequirements()}},
			}
			err = CreateReviewPlan(root, adopt)
			requireRefusal(t, err, "board.review_evidence_invalid", []string{group, "plan-ss-group", "add_members"})
		}
		for name, got := range controlFiles(t, root, planName("plan-ss-b"), taskPlanName(b), "tracked-cycles/"+b+".json") {
			testassert.Eq(t, got, absent, "refused stray-adopting plan wrote %s: %s", name, got)
		}
		for name, was := range strayBefore {
			testassert.Eq(t, controlFiles(t, root, name)[name], was, "refused stray-adopting plan changed %s", name)
		}
		testassert.Eq(t, cardSpec(t, root, b), specBefore, "refused stray-adopting plan modified card spec")
	})

	t.Run("pre_plan_stray_batch_enters_single_group_plan_with_siblings", func(t *testing.T) {
		const group = "20261207-stray-single-group"
		root := tempBoard(t)
		a := planGroupCard(t, root, "sg-a", group)
		b := planGroupCard(t, root, "sg-b", group)
		in := archiveInput([]string{b}, "sg-stray-run", "PMQA")
		in.BatchID, in.Base, in.Commit = "sg-stray", sha("a"), sha("b")
		run, _, err := PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
			t.Fatal(err)
		}
		run = publishRun(t, root, run.RunID)
		strayBefore := controlFiles(t, root, reviewRunName(run.RunID))

		single := ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "plan-sg-single", Author: "coordinator", Basis: "single group plan adopting pre-plan stray batch",
			CWD: "/repo", ReportLanguage: "zh-CN", TaskIDs: []string{a, b},
			Batches: []ReviewPlanBatch{
				{BatchID: "sg-stray", TaskIDs: []string{b}, Base: sha("a"), TargetCommit: sha("b"), Requirements: archiveRequirements()},
				{BatchID: "sg-group", PreviousBatchID: "sg-stray", TaskIDs: []string{a, b}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()},
			},
		}
		testassert.NoErr(t, CreateReviewPlan(root, single), "single group plan adopting pre-plan stray batch")
		testassert.Eq(t, controlFiles(t, root, reviewRunName(run.RunID))[reviewRunName(run.RunID)], strayBefore[reviewRunName(run.RunID)], "stray run record changed when adopted into single group plan")
		testassert.ErrContains(t, deadEndDone(t, root, b), "sg-stray", "single group plan excused required PMQA review on sg-stray")
		assignGate(t, root, run, map[string][]string{})
		testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "sg-stray", map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil)))
		testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "sg-group", map[string]ReviewRoleConclusion{}, nil)))
		if problems := CheckReviewGate(root, []string{a, b}); len(problems) != 0 {
			t.Fatalf("review gate problems: %v", problems)
		}
	})
}

// TestCreateReviewPlanKeepsTheCallerPlan creates a plan whose members are out of order. The board
// records them sorted, and the plan the caller sent stays as it was: the service digests that
// request again when it stages the receipt of the operation.
func TestCreateReviewPlanKeepsTheCallerPlan(t *testing.T) {
	root := tempBoard(t)
	zeta, alpha := gateCard(t, root, "zeta"), gateCard(t, root, "alpha")
	ids := []string{zeta, alpha}
	members := []string{zeta, alpha}
	p := ReviewPlan{Schema: 1, PlanID: "caller-plan", Author: "coordinator", Basis: "fixture", CWD: "/repo", TaskIDs: ids, Batches: []ReviewPlanBatch{
		{BatchID: "caller-batch", TaskIDs: members, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlanWithTransaction(root, p, nil))
	want := []string{zeta, alpha}
	if !slices.Equal(p.TaskIDs, want) || !slices.Equal(p.Batches[0].TaskIDs, want) {
		t.Fatalf("caller plan changed: task_ids %v, batch task_ids %v", p.TaskIDs, p.Batches[0].TaskIDs)
	}
	if recorded := readOwedPlan(t, root, p.PlanID); !slices.IsSorted(recorded.Batches[0].TaskIDs) || !slices.IsSorted(recorded.TaskIDs) {
		t.Fatalf("recorded plan not normalized: %+v", recorded)
	}
}

// conflictPlan is a plan whose provenance carries values that no refusal may repeat.
func conflictPlan(planID, batchID string, base, target string, members ...string) ReviewPlan {
	requirements := map[string]string{"PMQA": "N/A: reason-token-pmqa", "Security": "N/A: reason-token-security"}
	return ReviewPlan{Schema: 1, PlanID: planID, Author: "author-token", Basis: "basis-token", CWD: "/cwd-token", TaskIDs: members, Batches: []ReviewPlanBatch{
		{BatchID: batchID, TaskIDs: members, Base: base, TargetCommit: target, Requirements: requirements},
	}}
}

// requirePlanIDConflict checks a refusal: it keeps its English prefix, names every part,
// carries the ID hint, and repeats no value a request holds besides IDs and fields.
func requirePlanIDConflict(t *testing.T, err error, parts ...string) {
	t.Helper()
	testassert.Err(t, err, "the plan was accepted")
	for _, part := range append(parts, "unique across the whole project") {
		testassert.Contains(t, err.Error(), part, "%q missing from %q", part, err)
	}
	for _, secret := range []string{"author-token", "basis-token", "/cwd-token", "reason-token", "N/A:"} {
		testassert.NotContains(t, err.Error(), secret, "%q written in %q", secret, err)
	}
}

// A plan that reuses the ID of a batch or a plan names that ID, who holds it, and
// the fields in which the new plan differs; what is accepted does not change.
func TestPlanIDConflictsNameTheHolderAndTheFields(t *testing.T) {
	t.Run("a batch held by another plan with another binding", func(t *testing.T) {
		useEnglish(t)
		root := tempBoard(t)
		first, second := gateCard(t, root, "conflict-first"), gateCard(t, root, "conflict-second")
		testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{second}, ExclusiveBoard: true}, func(tx *Transaction) error {
			s, err := tx.Snapshot(second)
			if err != nil {
				return err
			}
			text, err := setMetadata(s.Text, FieldTaskGroup, "")
			if err != nil {
				return err
			}
			return tx.Put(second, "spec.md", text)
		}))
		testassert.NoErr(t, CreateReviewPlan(root, conflictPlan("plan-one", "shared", sha("a"), sha("b"), first)))
		err := CreateReviewPlan(root, conflictPlan("plan-two", "shared", sha("a"), sha("c"), second))
		requirePlanIDConflict(t, err, "existing batch/plan mismatch", "batch shared", "plan plan-one (members: "+first+")", "differs from it in: target_commit, task_ids")
	})

	t.Run("a batch of a review run outside any plan", func(t *testing.T) {
		useEnglish(t)
		root := tempBoard(t)
		id := gateCard(t, root, "conflict-stray")
		strayFinished(t, root, id, "stray")
		p := strayAdoptingPlan(id, "plan-adopt")
		p.Batches[0].TargetCommit = sha("d")
		err := CreateReviewPlan(root, p)
		requirePlanIDConflict(t, err, "existing batch/plan mismatch", "batch stray", "a review run outside any plan (members: "+id+")", "differs from it in: target_commit.")
	})

	t.Run("a batch that already belongs to a plan with the same binding", func(t *testing.T) {
		useEnglish(t)
		root := tempBoard(t)
		holder, id := gateCard(t, root, "conflict-holder"), gateCard(t, root, "conflict-planned")
		// The record of a planned batch whose member has no plan pointer: the pointer
		// check comes first on every path the commands write, so the batch check is
		// reached only with a record like this one.
		planned := conflictPlan("plan-new", "planned", sha("a"), sha("b"), id)
		err := WithTransaction(root, reviewScope([]string{holder, id}, false), func(tx *Transaction) error {
			return tx.PutGroup(reviewControlGroup, reviewBatchName("planned"), reviewJSON(ReviewBatch{Schema: 1, BatchID: "planned", PlanID: "plan-old", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("b"), Requirements: planned.Batches[0].Requirements, ReportLanguage: "zh-CN", Revision: 1}))
		})
		testassert.NoErr(t, err)
		err = CreateReviewPlan(root, planned)
		requirePlanIDConflict(t, err, "batch already planned", "batch planned is already in plan plan-old (members: "+id+")")
	})

	t.Run("a plan ID with another content", func(t *testing.T) {
		useEnglish(t)
		root := tempBoard(t)
		id := gateCard(t, root, "conflict-plan")
		testassert.NoErr(t, CreateReviewPlan(root, conflictPlan("plan-one", "first", sha("a"), sha("b"), id)))
		again := conflictPlan("plan-one", "second", sha("a"), sha("b"), id)
		again.Basis = "another-basis-token"
		err := CreateReviewPlan(root, again)
		requirePlanIDConflict(t, err, "immutable review plan conflict", "plan plan-one already exists (members: "+id+")", "differs from it in: basis, batches.")
	})

	t.Run("a member that already has a plan", func(t *testing.T) {
		useEnglish(t)
		root := tempBoard(t)
		id := gateCard(t, root, "conflict-member")
		testassert.NoErr(t, CreateReviewPlan(root, conflictPlan("plan-one", "first", sha("a"), sha("b"), id)))
		err := CreateReviewPlan(root, conflictPlan("plan-two", "second", sha("a"), sha("b"), id))
		testassert.ErrContains(t, err, "execution already has a review plan: "+id+" (it belongs to plan plan-one)", "the member refusal does not name its plan")
		for _, secret := range []string{"author-token", "basis-token", "/cwd-token", "reason-token"} {
			testassert.NotContains(t, err.Error(), secret, "%q written in %q", secret, err)
		}
	})
}

func TestHistoricalPlanMemberKeepsCompletionAcrossPeerBatch(t *testing.T) {
	root := tempBoard(t)
	peer, delivered := gateCard(t, root, "peer"), gateCard(t, root, "delivered")
	ids := []string{peer, delivered}
	gatePlan(t, root, ids, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	testassert.NoErr(t, deadEndDone(t, root, delivered))
	deadEndReclaim(t, root, peer)
	plan := deadEndRebind(t, root, peer)
	b := ReviewPlanBatch{BatchID: "peer-cycle", PreviousBatchID: "batch", TaskIDs: ids[:1], Base: plan.Batches[0].TargetCommit, TargetCommit: strings.Repeat("f", 40), Requirements: noReviewRequirements()}
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: plan.Revision, Batch: &b, Author: "coordinator", Basis: "rebound peer"}))
	check := func(state string) {
		t.Helper()
		progress, err := ReviewTaskProgress(root, delivered)
		testassert.CheckFalse(t, err != nil || progress.Status != "closed" || len(progress.Pending) != 0, "review progress in %s: %+v, %v", state, progress, err)
		integration, err := IntegrationReviewProgress(root, delivered)
		testassert.CheckFalse(t, err != nil || integration.Status != "closed" || integration.PlanTarget != b.TargetCommit || len(integration.Pending) != 0, "integration in %s: %+v, %v", state, integration, err)
		other, err := IntegrationReviewProgress(root, peer)
		testassert.CheckFalse(t, err == nil || other.Status != "pending" || !slices.Contains(other.Pending, b.BatchID), "member with the open batch: %+v, %v", other, err)
	}
	check("done")
	deadEndExit(t, root, delivered, "archived")
	check("archived")
}

func TestIntegrationTargetFollowsLastBatchWithMembers(t *testing.T) {
	root := tempBoard(t)
	first, last := gateCard(t, root, "first"), gateCard(t, root, "last")
	ids := []string{first, last}
	a, b, c := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	plan := ReviewPlan{Schema: 1, Sealed: true, PlanID: "chain", Author: "coordinator", Basis: "batch coverage", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids,
		Batches: []ReviewPlanBatch{
			{BatchID: "batch", TaskIDs: ids[:1], Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
			{BatchID: "tail", PreviousBatchID: "batch", TaskIDs: ids[1:], Base: b, TargetCommit: c, Requirements: noReviewRequirements()},
		}}
	testassert.NoErr(t, CreateReviewPlan(root, plan))
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	deadEndExit(t, root, last, "trash")
	progress, err := IntegrationReviewProgress(root, first)
	testassert.False(t, err != nil || progress.Status != "closed" || progress.PlanTarget != b, "withdrawn tail supplied target: %+v, %v", progress, err)
	deadEndExit(t, root, first, "archived")
	err = WithTransaction(root, reviewScope(ids, true), func(tx *Transaction) error {
		span, found, err := taskPlanSpan(tx, first)
		testassert.CheckFalse(t, found || len(span.active) != 0, "all members withdrew but span survives: %+v", span)
		return err
	})
	testassert.NoErr(t, err)
}

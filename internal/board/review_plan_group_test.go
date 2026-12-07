package board

import (
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
)

func planGroupCard(t *testing.T, root, slug, group string) string {
	t.Helper()
	id := gateCard(t, root, slug)
	if err := WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		s, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		text, err := setMetadata(s.Text, FieldTaskGroup, group)
		if err != nil {
			return err
		}
		return tx.Put(id, "spec.md", text)
	}); err != nil {
		t.Fatal(err)
	}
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
			if err := CreateReviewPlan(root, first); err != nil {
				t.Fatal(err)
			}
			specBefore := cardSpec(t, root, b)
			second := simpleNAPlan("plan-parallel-b", "batch-parallel-b", sealed, sha("a"), sha("b"), b)
			err := CreateReviewPlan(root, second)
			requireRefusal(t, err, "board.review_evidence_invalid", []string{group, first.PlanID, "add_members"})
			requireNoPlanFiles(t, root, b, second.PlanID, "batch-parallel-b")
			if cardSpec(t, root, b) != specBefore {
				t.Fatal("refused parallel plan modified card spec")
			}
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
				if err := CreateHistoricalReviewPlan(root, simpleNAPlan("plan-sealed-old", "batch-sealed-old", true, sha("a"), sha("b"), a)); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "existing unsealed plan member is done",
			setup: func(t *testing.T, root, _, a, _ string) {
				if err := CreateReviewPlan(root, simpleNAPlan("plan-done-old", "batch-done-old", false, sha("a"), sha("b"), a)); err != nil {
					t.Fatal(err)
				}
				relocateCards(t, root, "done", a)
			},
		},
		{
			name: "existing unsealed plan member is archived and excluded",
			setup: func(t *testing.T, root, _, a, _ string) {
				if err := CreateReviewPlan(root, simpleNAPlan("plan-arch-old", "batch-arch-old", false, sha("a"), sha("b"), a)); err != nil {
					t.Fatal(err)
				}
				deadEndExit(t, root, a, "archived")
			},
		},
		{
			name: "existing unsealed plan member is trashed",
			setup: func(t *testing.T, root, _, a, _ string) {
				if err := CreateReviewPlan(root, simpleNAPlan("plan-trash-old", "batch-trash-old", false, sha("a"), sha("b"), a)); err != nil {
					t.Fatal(err)
				}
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
			if err := CreateReviewPlan(root, next); err != nil {
				t.Fatalf("expected plan creation to succeed: %v", err)
			}
			stored, err := ReadReviewPlan(root, next.PlanID)
			if err != nil || !stored.Sealed || !slices.Equal(stored.TaskIDs, []string{b}) {
				t.Fatalf("stored plan mismatch: %+v %v", stored, err)
			}
		})
	}
}

func TestGroupPlanIdempotentReplayAllowedAfterGroupRules(t *testing.T) {
	useEnglish(t)
	const group = "20261207-replay-group"
	root := tempBoard(t)
	a := planGroupCard(t, root, "replay-a", group)
	p := simpleNAPlan("plan-replay", "batch-replay", true, sha("a"), sha("b"), a)
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatal(err)
	}
	// A new unplanned member arrives in the same group; replaying the exact
	// same plan ID and content must still succeed.
	_ = planGroupCard(t, root, "replay-b", group)
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatalf("idempotent plan replay was refused: %v", err)
	}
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
				if cardSpec(t, root, a) != specBefore {
					t.Fatal("refused sealed create modified card spec")
				}
				// Removing the unplanned member from the group (archived/excluded) lets create+seal succeed.
				deadEndExit(t, root, b, "archived")
				if err := CreateReviewPlan(root, p); err != nil {
					t.Fatalf("create with seal failed after unplanned member left: %v", err)
				}
			})

			t.Run("entrance_2_extend_seal", func(t *testing.T) {
				root, a, b := setupPair(t, "e2")
				p := simpleNAPlan("plan-e2", "batch-e2", false, sha("a"), sha("b"), a)
				if err := CreateReviewPlan(root, p); err != nil {
					t.Fatal(err)
				}
				if _, err := deadEndClose(t, root, "batch-e2", map[string]ReviewRoleConclusion{}, nil); err != nil {
					t.Fatal(err)
				}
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
				if after.Revision != before.Revision || after.Sealed {
					t.Fatalf("refused seal mutated plan: %+v", after)
				}
				deadEndExit(t, root, b, "archived")
				if err := ExtendReviewPlan(root, ReviewPlanExtension{
					PlanID:           after.PlanID,
					ExpectedRevision: after.Revision,
					Seal:             true,
					Author:           "coordinator",
					Basis:            "seal after unplanned member left",
				}); err != nil {
					t.Fatalf("plain seal failed once group was covered: %v", err)
				}
				sealed := readOwedPlan(t, root, p.PlanID)
				if !sealed.Sealed {
					t.Fatal("plan was not sealed")
				}
			})

			t.Run("entrance_3_extend_batch_and_seal", func(t *testing.T) {
				root, a, b := setupPair(t, "e3")
				p := simpleNAPlan("plan-e3", "batch-e3-1", false, sha("a"), sha("b"), a)
				if err := CreateReviewPlan(root, p); err != nil {
					t.Fatal(err)
				}
				if _, err := deadEndClose(t, root, "batch-e3-1", map[string]ReviewRoleConclusion{}, nil); err != nil {
					t.Fatal(err)
				}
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
				if after.Revision != before.Revision || after.Sealed || len(after.Batches) != 1 {
					t.Fatalf("refused batch+seal mutated plan: %+v", after)
				}
				if got := controlFiles(t, root, reviewBatchName(nextBatch.BatchID))[reviewBatchName(nextBatch.BatchID)]; got != absent {
					t.Fatalf("refused batch+seal wrote batch record: %s", got)
				}
				deadEndExit(t, root, b, "archived")
				if err := ExtendReviewPlan(root, ReviewPlanExtension{
					PlanID:           after.PlanID,
					ExpectedRevision: after.Revision,
					Batch:            &nextBatch,
					Seal:             true,
					Author:           "coordinator",
					Basis:            "batch+seal once group covered",
				}); err != nil {
					t.Fatalf("batch+seal failed once group was covered: %v", err)
				}
				sealed := readOwedPlan(t, root, p.PlanID)
				if !sealed.Sealed || len(sealed.Batches) != 2 {
					t.Fatalf("batch+seal did not seal and append: %+v", sealed)
				}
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
		if err := CreateReviewPlan(root, oldPlan); err != nil {
			t.Fatal(err)
		}
		deadEndExit(t, root, old, "archived")
		if _, err := PruneArchived(root); err != nil {
			t.Fatal(err)
		}
		// Verify prune deleted both pointer and exclusion record of the archived card.
		files := controlFiles(t, root, taskPlanName(old), exclusionName(old))
		if files[taskPlanName(old)] != absent || files[exclusionName(old)] != absent {
			t.Fatalf("expected pruned pointer and exclusion to be absent: %+v", files)
		}
		fresh := planGroupCard(t, root, "pruned-fresh", group)
		if err := CreateReviewPlan(root, simpleNAPlan("plan-fresh", "batch-fresh", true, sha("b"), sha("c"), fresh)); err != nil {
			t.Fatalf("pruned archived card blocked new sealed plan: %v", err)
		}
	})

	t.Run("legacy_done_card_without_pointer_does_not_block_seal", func(t *testing.T) {
		const group = "20261207-legacy-done-group"
		root := tempBoard(t)
		legacy := planGroupCard(t, root, "legacy-done", group)
		relocateCards(t, root, "done", legacy)
		fresh := planGroupCard(t, root, "legacy-fresh", group)
		if err := CreateReviewPlan(root, simpleNAPlan("plan-legacy-fresh", "batch-legacy-fresh", true, sha("a"), sha("b"), fresh)); err != nil {
			t.Fatalf("legacy done card without pointer blocked sealed plan: %v", err)
		}
	})

	t.Run("pre_upgrade_two_plan_member_does_not_block_sealing_group_plan", func(t *testing.T) {
		const group = "20261207-preupgrade-group"
		root := tempBoard(t)
		a := planGroupCard(t, root, "pre-a", group)
		b := planGroupCard(t, root, "pre-b", group)
		c := planGroupCard(t, root, "pre-c", group)
		// Construct pre-upgrade state: b has its own sealed plan, a and c have an unsealed group plan.
		if err := CreateHistoricalReviewPlan(root, simpleNAPlan("plan-b-old", "batch-b-old", true, sha("a"), sha("b"), b)); err != nil {
			t.Fatal(err)
		}
		if err := CreateReviewPlan(root, simpleNAPlan("plan-ac", "batch-ac", false, sha("a"), sha("c"), a, c)); err != nil {
			t.Fatal(err)
		}
		if _, err := deadEndClose(t, root, "batch-ac", map[string]ReviewRoleConclusion{}, nil); err != nil {
			t.Fatal(err)
		}
		ac := readOwedPlan(t, root, "plan-ac")
		if err := ExtendReviewPlan(root, ReviewPlanExtension{
			PlanID:           ac.PlanID,
			ExpectedRevision: ac.Revision,
			Seal:             true,
			Author:           "coordinator",
			Basis:            "seal group plan while b already has its own historical plan",
		}); err != nil {
			t.Fatalf("pre-upgrade card with its own plan blocked sealing the group plan: %v", err)
		}
	})
}

func TestGroupPlanStandaloneOrchestratedSelfExecutedNAAndRemoveMember(t *testing.T) {
	useEnglish(t)
	t.Run("standalone_cards_unchanged", func(t *testing.T) {
		root := tempBoard(t)
		a := planGroupCard(t, root, "solo-a", "")
		b := planGroupCard(t, root, "solo-b", "")
		if err := CreateReviewPlan(root, simpleNAPlan("plan-solo-a", "batch-solo-a", true, sha("a"), sha("b"), a)); err != nil {
			t.Fatalf("standalone sealed create failed: %v", err)
		}
		if err := CreateReviewPlan(root, simpleNAPlan("plan-solo-b", "batch-solo-b", false, sha("a"), sha("b"), b)); err != nil {
			t.Fatalf("standalone unsealed create failed: %v", err)
		}
		if _, err := deadEndClose(t, root, "batch-solo-b", map[string]ReviewRoleConclusion{}, nil); err != nil {
			t.Fatal(err)
		}
		pb := readOwedPlan(t, root, "plan-solo-b")
		if err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: pb.PlanID, ExpectedRevision: pb.Revision, Seal: true, Author: "codex", Basis: "seal standalone"}); err != nil {
			t.Fatalf("standalone seal failed: %v", err)
		}
	})

	t.Run("orchestrated_add_members_and_seal", func(t *testing.T) {
		const group = "20261207-orch-flow-group"
		root := tempBoard(t)
		a := planGroupCard(t, root, "orch-a", group)
		lateSnap := modelTodoCard(t, root, "orch-b", group)
		b := lateSnap.Entry.TaskID
		// Create unsealed group plan for a while b is still in todo.
		if err := CreateReviewPlan(root, simpleNAPlan("plan-orch", "batch-orch-1", false, sha("a"), sha("b"), a)); err != nil {
			t.Fatal(err)
		}
		if _, err := deadEndClose(t, root, "batch-orch-1", map[string]ReviewRoleConclusion{}, nil); err != nil {
			t.Fatal(err)
		}
		// Start b, join via add_members, append batch for b, close, and seal.
		startGroupCard(t, root, lateSnap)
		p := readOwedPlan(t, root, "plan-orch")
		if err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, AddMembers: []string{b}, Author: "coordinator", Basis: "late member started"}); err != nil {
			t.Fatal(err)
		}
		p = readOwedPlan(t, root, "plan-orch")
		second := ReviewPlanBatch{BatchID: "batch-orch-2", PreviousBatchID: "batch-orch-1", TaskIDs: []string{b}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()}
		if err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Batch: &second, Seal: true, Author: "coordinator", Basis: "cover b and seal"}); err != nil {
			t.Fatal(err)
		}
		if _, err := deadEndClose(t, root, "batch-orch-2", map[string]ReviewRoleConclusion{}, nil); err != nil {
			t.Fatal(err)
		}
		if problems := CheckReviewGate(root, []string{a, b}); len(problems) != 0 {
			t.Fatalf("review gate problems: %v", problems)
		}
	})

	t.Run("self_executed_and_explicit_na_group_plan", func(t *testing.T) {
		const group = "20261207-self-na-group"
		root := tempBoard(t)
		a := planGroupCard(t, root, "self-a", group)
		b := planGroupCard(t, root, "self-b", group)
		if err := CreateReviewPlan(root, simpleNAPlan("plan-self-na", "batch-self-na", true, sha("a"), sha("b"), a, b)); err != nil {
			t.Fatal(err)
		}
		if _, err := deadEndClose(t, root, "batch-self-na", map[string]ReviewRoleConclusion{}, nil); err != nil {
			t.Fatal(err)
		}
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
		if _, err := RemoveCoordinatorMember(t.Context(), root, removeRequest(ckpt, ids[1])); err != nil {
			t.Fatal(err)
		}
		if err := CreateReviewPlan(root, simpleNAPlan("plan-rem-a", "batch-rem-a", true, sha("a"), sha("b"), ids[0])); err != nil {
			t.Fatalf("group plan seal after remove-member failed: %v", err)
		}
		// Start removed card b as a standalone card and verify it can create and seal its own plan.
		bSnap := transactionSnapshot(t, root, ids[1])
		if TaskGroupFrom(bSnap.Text) != "" {
			t.Fatalf("removed card still has TASK_GROUP: %q", TaskGroupFrom(bSnap.Text))
		}
		startGroupCard(t, root, bSnap)
		if err := CreateReviewPlan(root, simpleNAPlan("plan-rem-b", "batch-rem-b", true, sha("a"), sha("c"), ids[1])); err != nil {
			t.Fatalf("removed card could not create and seal its own standalone plan: %v", err)
		}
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
		if err := CreateReviewPlan(root, simpleNAPlan("plan-c2", "batch-c2-1", false, sha("a"), sha("b"), card2)); err != nil {
			t.Fatal(err)
		}
		if _, err := deadEndClose(t, root, "batch-c2-1", map[string]ReviewRoleConclusion{}, nil); err != nil {
			t.Fatal(err)
		}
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

		if err := CreateReviewPlan(root, simpleNAPlan("plan-group", "batch-group", false, sha("a"), sha("b"), card1, card3)); err != nil {
			t.Fatal(err)
		}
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
	if strings.Contains(err.Error(), "AllAssigned") {
		t.Fatalf("unexpected false fact in appendRefusal: %v", err)
	}
}

func TestGroupPlanOffPlanRunRefusalAndControlledStrayAdoption(t *testing.T) {
	useEnglish(t)

	t.Run("new_off_plan_run_refused_while_unsealed_group_plan_exists", func(t *testing.T) {
		const group = "20261207-stray-block-group"
		root := tempBoard(t)
		a := planGroupCard(t, root, "sb-a", group)
		b := planGroupCard(t, root, "sb-b", group)
		if err := CreateReviewPlan(root, simpleNAPlan("plan-sb", "batch-sb", false, sha("a"), sha("b"), a)); err != nil {
			t.Fatal(err)
		}
		in := archiveInput([]string{b}, "sb-stray-run", "PMQA")
		in.BatchID, in.Base, in.Commit = "sb-stray-batch", sha("a"), sha("b")
		_, _, err := PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")
		requireRefusal(t, err, "board.review_evidence_invalid", []string{group, "plan-sb", "add_members"})
		if got := controlFiles(t, root, reviewRunName(in.RunID), reviewBatchName(in.BatchID)); got[reviewRunName(in.RunID)] != absent || got[reviewBatchName(in.BatchID)] != absent {
			t.Fatalf("refused off-plan run wrote records: %+v", got)
		}
	})

	t.Run("pre_existing_stray_run_controlled_adoption_keeps_both_active_cards", func(t *testing.T) {
		const group = "20261207-stray-adopt-group"
		root := tempBoard(t)
		a := planGroupCard(t, root, "sa-a", group)
		b := planGroupCard(t, root, "sa-b", group)
		// Pre-existing off-plan run created before the group plan exists.
		in := archiveInput([]string{b}, "sa-stray-run", "PMQA")
		in.BatchID, in.Base, in.Commit = "sa-stray", sha("a"), sha("b")
		run, _, err := PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")
		if err != nil {
			t.Fatal(err)
		}
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
			t.Fatal(err)
		}
		run = publishRun(t, root, run.RunID)
		strayBefore := controlFiles(t, root, reviewRunName(run.RunID))

		// Group plan for a is created unsealed and its batch closes; add_members refuses b.
		if err := CreateReviewPlan(root, simpleNAPlan("plan-sa-group", "batch-sa-group", false, sha("a"), sha("b"), a)); err != nil {
			t.Fatal(err)
		}
		if _, err := deadEndClose(t, root, "batch-sa-group", map[string]ReviewRoleConclusion{}, nil); err != nil {
			t.Fatal(err)
		}
		gp := readOwedPlan(t, root, "plan-sa-group")
		if err := ExtendReviewPlan(root, ReviewPlanExtension{
			PlanID: gp.PlanID, ExpectedRevision: gp.Revision, AddMembers: []string{b}, Author: "coordinator", Basis: "join b",
		}); err == nil || !strings.Contains(err.Error(), "sa-stray") {
			t.Fatalf("add_members should refuse stray run: %v", err)
		}

		// Sealed adoption or mixed adoption with an extra batch are still refused by GroupFree.
		sealedAdopt := ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "plan-sa-b-sealed", Author: "coordinator", Basis: "sealed adopt",
			CWD: "/repo", ReportLanguage: "zh-CN", TaskIDs: []string{b},
			Batches: []ReviewPlanBatch{{BatchID: "sa-stray", TaskIDs: []string{b}, Base: sha("a"), TargetCommit: sha("b"), Requirements: archiveRequirements()}},
		}
		err = CreateReviewPlan(root, sealedAdopt)
		requireRefusal(t, err, "board.review_evidence_invalid", []string{group, "plan-sa-group", "add_members"})

		mixedAdopt := sealedAdopt
		mixedAdopt.PlanID, mixedAdopt.Sealed = "plan-sa-b-mixed", false
		mixedAdopt.Batches = append(mixedAdopt.Batches, ReviewPlanBatch{
			BatchID: "sa-extra", PreviousBatchID: "sa-stray", TaskIDs: []string{b}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements(),
		})
		err = CreateReviewPlan(root, mixedAdopt)
		requireRefusal(t, err, "board.review_evidence_invalid", []string{group, "plan-sa-group", "add_members"})

		// Narrow unsealed adoption exclusively naming the recorded stray batch succeeds while both cards stay active.
		adopt := ReviewPlan{
			Schema: 1, Sealed: false, PlanID: "plan-sa-b", Author: "coordinator", Basis: "adopt pre-existing stray batch",
			CWD: "/repo", ReportLanguage: "zh-CN", TaskIDs: []string{b},
			Batches: []ReviewPlanBatch{{BatchID: "sa-stray", TaskIDs: []string{b}, Base: sha("a"), TargetCommit: sha("b"), Requirements: archiveRequirements()}},
		}
		if err := CreateReviewPlan(root, adopt); err != nil {
			t.Fatalf("controlled unsealed stray adoption failed: %v", err)
		}
		// Original stray run record is preserved untouched.
		if got := controlFiles(t, root, reviewRunName(run.RunID))[reviewRunName(run.RunID)]; got != strayBefore[reviewRunName(run.RunID)] {
			t.Fatal("stray run record changed during adoption")
		}
		// Review obligations are NOT excused: b still requires closing sa-stray with PMQA before done.
		if progress, err := ReviewTaskProgress(root, b); err != nil || progress.Status != "pending" || !slices.Contains(progress.Pending, "sa-stray") {
			t.Fatalf("adopted stray plan did not keep sa-stray pending: %+v %v", progress, err)
		}
		if err := deadEndDone(t, root, b); err == nil || !strings.Contains(err.Error(), "sa-stray") {
			t.Fatalf("adopted stray plan excused required PMQA review on done: %v", err)
		}
		// Both cards remain active: seal group plan for a, close sa-stray with PMQA and seal b's plan.
		gp = readOwedPlan(t, root, "plan-sa-group")
		if err := ExtendReviewPlan(root, ReviewPlanExtension{
			PlanID: gp.PlanID, ExpectedRevision: gp.Revision, Seal: true, Author: "coordinator", Basis: "seal group plan after b adopted stray",
		}); err != nil {
			t.Fatalf("group plan failed to seal after b adopted stray: %v", err)
		}
		assignGate(t, root, run, map[string][]string{})
		if _, err := deadEndClose(t, root, "sa-stray", map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil); err != nil {
			t.Fatal(err)
		}
		bp := readOwedPlan(t, root, "plan-sa-b")
		if err := ExtendReviewPlan(root, ReviewPlanExtension{
			PlanID: bp.PlanID, ExpectedRevision: bp.Revision, Seal: true, Author: "coordinator", Basis: "seal adopted plan after PMQA close",
		}); err != nil {
			t.Fatalf("adopted plan failed to seal: %v", err)
		}
		if problems := CheckReviewGate(root, []string{a, b}); len(problems) != 0 {
			t.Fatalf("review gate problems with both active cards preserved: %v", problems)
		}
	})
}

package board

import (
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/handoffcontract"
	"github.com/dualface/kander/v2/internal/testassert"
)

func setHeaderField(text, field, value string) string {
	re := FieldLineRe(field)
	line := RenderField(field, value)
	if re.MatchString(text) {
		return re.ReplaceAllString(text, line)
	}
	return strings.Replace(text, "- LANGUAGE:", "- "+field+": "+value+"\n- LANGUAGE:", 1)
}

func setPrerequisites(text string, ids ...string) string {
	line := "PREREQUISITES: " + strings.Join(ids, ", ")
	if len(ids) == 0 {
		line = "PREREQUISITES: N/A"
	}
	return strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\n```text\n"+line+"\n```\n", 1)
}

func makeReadyTodoCard(t *testing.T, root, slug string, mutate func(string) string) Snapshot {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	text := readyText(s)
	if mutate != nil {
		text = mutate(text)
	}
	updateSnapshot(t, root, s, text)
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	moved := mustMoveEntry(t, root, s.Entry, "todo")
	return transactionSnapshot(t, root, moved.TaskID)
}

func TestHandoffRoleDerivationAndLinearGraph(t *testing.T) {
	t.Parallel()
	root := memBoard(t)

	solo := makeReadyTodoCard(t, root, "solo-card", nil)
	tail := makeReadyTodoCard(t, root, "chain-tail", func(text string) string {
		return setHeaderField(text, FieldIntegrationTarget, "v2")
	})
	mid := makeReadyTodoCard(t, root, "chain-mid", func(text string) string {
		text = setHeaderField(text, FieldIntegrationTarget, "v2")
		return setHeaderField(text, FieldHandoffTo, tail.Entry.TaskID)
	})
	head := makeReadyTodoCard(t, root, "chain-head", func(text string) string {
		text = setHeaderField(text, FieldIntegrationTarget, "v2")
		return setHeaderField(text, FieldHandoffTo, mid.Entry.TaskID)
	})

	binding := HandoffBindingFact{ProjectID: "p-1", Remote: "git@example.invalid:demo.git", Mode: "origin", BindingRevision: 1}
	withReadTx(t, root, func(r *ReadTx) {
		sv, err := InspectHandoffChain(r, solo.Entry.TaskID, binding, "develop")
		testassert.NoErr(t, err)
		testassert.Eq(t, sv.Role, HandoffRoleStandalone)

		hv, err := InspectHandoffChain(r, head.Entry.TaskID, binding, "develop")
		testassert.NoErr(t, err)
		testassert.Eq(t, hv.Role, HandoffRoleHead)
		testassert.Eq(t, hv.HeadTaskID, head.Entry.TaskID)
		testassert.Eq(t, hv.TailTaskID, tail.Entry.TaskID)
		testassert.Eq(t, hv.IncomingTaskID, "")
		testassert.Eq(t, hv.OutgoingTaskID, mid.Entry.TaskID)
		testassert.Eq(t, hv.IntegrationTarget, "v2")
		testassert.DeepEq(t, hv.Members, []string{head.Entry.TaskID, mid.Entry.TaskID, tail.Entry.TaskID})

		mv, err := InspectHandoffChain(r, mid.Entry.TaskID, binding, "develop")
		testassert.NoErr(t, err)
		testassert.Eq(t, mv.Role, HandoffRoleMiddle)
		testassert.Eq(t, mv.IncomingTaskID, head.Entry.TaskID)
		testassert.Eq(t, mv.OutgoingTaskID, tail.Entry.TaskID)

		tv, err := InspectHandoffChain(r, tail.Entry.TaskID, binding, "develop")
		testassert.NoErr(t, err)
		testassert.Eq(t, tv.Role, HandoffRoleTail)
		testassert.Eq(t, tv.IncomingTaskID, mid.Entry.TaskID)
		testassert.Eq(t, tv.OutgoingTaskID, "")
	})
}

func TestHandoffInvalidGraphsRejected(t *testing.T) {
	t.Parallel()
	binding := HandoffBindingFact{ProjectID: "p-1", Remote: "git@example.invalid:demo.git", Mode: "origin", BindingRevision: 1}

	t.Run("syntax fork and self-loop", func(t *testing.T) {
		t.Parallel()
		root := memBoard(t)
		s := transactionCard(t, root, "bad-syntax", false)
		requireBoardCode(t, tryUpdate(root, s, setHeaderField(s.Text, FieldHandoffTo, s.Entry.TaskID)), "board.handoff_self_loop")
		requireBoardCode(t, tryUpdate(root, s, setHeaderField(s.Text, FieldHandoffTo, "20261219-a-task, 20261219-b-task")), "board.handoff_invalid_target")
		requireBoardCode(t, tryUpdate(root, s, setHeaderField(s.Text, FieldHandoffTo, "other-project/20261219-a-task")), "board.handoff_invalid_target")
	})

	t.Run("cycle rejected", func(t *testing.T) {
		t.Parallel()
		root := memBoard(t)
		a := makeReadyTodoCard(t, root, "cyc-a", nil)
		b := makeReadyTodoCard(t, root, "cyc-b", func(text string) string {
			return setHeaderField(text, FieldHandoffTo, a.Entry.TaskID)
		})
		a = transactionSnapshot(t, root, a.Entry.TaskID)
		err := UpdateDocument(root, a.Entry.TaskID, UpdateOptions{
			Document:         "spec.md",
			Text:             setHeaderField(a.Text, FieldHandoffTo, b.Entry.TaskID),
			ExpectedRevision: a.Revision,
			ContractDecision: "DEC-CYCLE",
		})
		testassert.NoErr(t, err)
		withReadTx(t, root, func(r *ReadTx) {
			_, err := InspectHandoffChain(r, a.Entry.TaskID, binding, "develop")
			requireBoardCode(t, err, "board.handoff_cycle")
		})
	})

	t.Run("convergence rejected", func(t *testing.T) {
		t.Parallel()
		root := memBoard(t)
		c := makeReadyTodoCard(t, root, "conv-c", nil)
		makeReadyTodoCard(t, root, "conv-a", func(text string) string {
			return setHeaderField(text, FieldHandoffTo, c.Entry.TaskID)
		})
		makeReadyTodoCard(t, root, "conv-b", func(text string) string {
			return setHeaderField(text, FieldHandoffTo, c.Entry.TaskID)
		})
		withReadTx(t, root, func(r *ReadTx) {
			_, err := InspectHandoffChain(r, c.Entry.TaskID, binding, "develop")
			requireBoardCode(t, err, "board.handoff_convergence")
		})
	})

	t.Run("missing target allowed in draft rejected on execution and check", func(t *testing.T) {
		t.Parallel()
		root := memBoard(t)
		s := transactionCard(t, root, "missing-dst", false)
		text := setHeaderField(readyText(s), FieldHandoffTo, "20261219-nonexistent-task")
		testassert.NoErr(t, tryUpdate(root, s, text))
		s = transactionSnapshot(t, root, s.Entry.TaskID)
		todo := mustMoveEntry(t, root, s.Entry, "todo")
		withReadTx(t, root, func(r *ReadTx) {
			_, err := InspectHandoffChain(r, todo.TaskID, binding, "develop")
			requireBoardCode(t, err, "board.handoff_missing_target")
		})
		_, _, problems, err := CheckBoard(root, nil, true)
		testassert.NoErr(t, err)
		found := false
		for _, p := range problems {
			if strings.Contains(p, "20261219-nonexistent-task") {
				found = true
			}
		}
		testassert.True(t, found, "expected Check to report missing HANDOFF_TO target, got %v", problems)
	})

	t.Run("integration target mismatch explicit vs default", func(t *testing.T) {
		t.Parallel()
		root := memBoard(t)
		tail := makeReadyTodoCard(t, root, "tgt-tail", nil)
		head := makeReadyTodoCard(t, root, "tgt-head", func(text string) string {
			text = setHeaderField(text, FieldIntegrationTarget, "v2")
			return setHeaderField(text, FieldHandoffTo, tail.Entry.TaskID)
		})
		withReadTx(t, root, func(r *ReadTx) {
			_, err := InspectHandoffChain(r, head.Entry.TaskID, binding, "develop")
			requireBoardCode(t, err, "board.handoff_target_mismatch")
			_, err = InspectHandoffChain(r, head.Entry.TaskID, binding, "")
			requireBoardCode(t, err, "board.handoff_target_mismatch")
		})
	})

	t.Run("integration target mismatch head empty tail explicit", func(t *testing.T) {
		t.Parallel()
		root := memBoard(t)
		tail := makeReadyTodoCard(t, root, "tgt2-tail", func(text string) string {
			return setHeaderField(text, FieldIntegrationTarget, "v2")
		})
		head := makeReadyTodoCard(t, root, "tgt2-head", func(text string) string {
			return setHeaderField(text, FieldHandoffTo, tail.Entry.TaskID)
		})
		withReadTx(t, root, func(r *ReadTx) {
			_, err := InspectHandoffChain(r, head.Entry.TaskID, binding, "")
			requireBoardCode(t, err, "board.handoff_target_mismatch")
		})
	})

	t.Run("legacy task group forbidden in handoff", func(t *testing.T) {
		t.Parallel()
		root := memBoard(t)
		g := "20261219-legacy-group"
		tail := makeReadyTodoCard(t, root, "grp-tail", nil)
		head := makeReadyTodoCard(t, root, "grp-head", func(text string) string {
			return setHeaderField(text, FieldHandoffTo, tail.Entry.TaskID)
		})
		tail = transactionSnapshot(t, root, tail.Entry.TaskID)
		requireBoardCode(t, UpdateDocument(root, tail.Entry.TaskID, UpdateOptions{
			Document:         "spec.md",
			Text:             setHeaderField(tail.Text, FieldTaskGroup, g),
			ExpectedRevision: tail.Revision,
			ContractDecision: "DEC-GRP",
		}), "board.groups_retired")

		grouped := makeReadyTodoCard(t, root, "grp-member", nil)
		testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{grouped.Entry.TaskID}}, func(tx *Transaction) error {
			return tx.Put(grouped.Entry.TaskID, "spec.md", setHeaderField(grouped.Text, FieldTaskGroup, g))
		}))
		grouped = transactionSnapshot(t, root, grouped.Entry.TaskID)
		requireBoardCode(t, UpdateDocument(root, grouped.Entry.TaskID, UpdateOptions{
			Document:         "spec.md",
			Text:             setHeaderField(grouped.Text, FieldHandoffTo, head.Entry.TaskID),
			ExpectedRevision: grouped.Revision,
			ContractDecision: "DEC-GRP2",
		}), "board.groups_retired")

		other := transactionCard(t, root, "point-to-group", false)
		requireBoardCode(t, tryUpdate(root, other, setHeaderField(readyText(other), FieldHandoffTo, grouped.Entry.TaskID)), "board.handoff_group_forbidden")
	})
}

func TestHandoffPrerequisiteRulesAndCombinedWaitCycles(t *testing.T) {
	t.Parallel()
	binding := HandoffBindingFact{ProjectID: "p-1", Remote: "git@example.invalid:demo.git", Mode: "origin", BindingRevision: 1}

	t.Run("intra-chain prerequisite forbidden even without cycle", func(t *testing.T) {
		t.Parallel()
		root := memBoard(t)
		tail := makeReadyTodoCard(t, root, "intra-tail", nil)
		head := makeReadyTodoCard(t, root, "intra-head", func(text string) string {
			return setHeaderField(text, FieldHandoffTo, tail.Entry.TaskID)
		})
		tail = transactionSnapshot(t, root, tail.Entry.TaskID)
		testassert.NoErr(t, UpdateDocument(root, tail.Entry.TaskID, UpdateOptions{
			Document:         "spec.md",
			Text:             setPrerequisites(tail.Text, head.Entry.TaskID),
			ExpectedRevision: tail.Revision,
			ContractDecision: "DEC-INTRA",
		}))
		withReadTx(t, root, func(r *ReadTx) {
			_, err := InspectHandoffChain(r, head.Entry.TaskID, binding, "develop")
			requireBoardCode(t, err, "board.handoff_internal_prerequisite")
		})
	})

	t.Run("external prerequisite may reference only tail", func(t *testing.T) {
		t.Parallel()
		root := memBoard(t)
		tail := makeReadyTodoCard(t, root, "ext-tail", nil)
		head := makeReadyTodoCard(t, root, "ext-head", func(text string) string {
			return setHeaderField(text, FieldHandoffTo, tail.Entry.TaskID)
		})
		extBad := makeReadyTodoCard(t, root, "ext-bad", func(text string) string {
			return setPrerequisites(text, head.Entry.TaskID)
		})
		extGood := makeReadyTodoCard(t, root, "ext-good", func(text string) string {
			return setPrerequisites(text, tail.Entry.TaskID)
		})
		withReadTx(t, root, func(r *ReadTx) {
			requireBoardCode(t, ValidateExternalPrerequisiteTarget(r, extBad.Entry.TaskID, head.Entry.TaskID), "board.handoff_prerequisite_not_tail")
			testassert.NoErr(t, ValidateExternalPrerequisiteTarget(r, extGood.Entry.TaskID, tail.Entry.TaskID))
		})
	})

	t.Run("combined handoff and prerequisite wait cycle rejected", func(t *testing.T) {
		t.Parallel()
		root := memBoard(t)
		tail := makeReadyTodoCard(t, root, "wcyc-tail", nil)
		ext := makeReadyTodoCard(t, root, "wcyc-ext", func(text string) string {
			return setPrerequisites(text, tail.Entry.TaskID)
		})
		head := makeReadyTodoCard(t, root, "wcyc-head", func(text string) string {
			text = setHeaderField(text, FieldHandoffTo, tail.Entry.TaskID)
			return setPrerequisites(text, ext.Entry.TaskID)
		})
		withReadTx(t, root, func(r *ReadTx) {
			_, err := InspectHandoffChain(r, head.Entry.TaskID, binding, "develop")
			requireBoardCode(t, err, "board.dependency_cycle")
		})
	})
}

func TestHandoffFreezeImmutabilityAndTransitions(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	tail := makeReadyTodoCard(t, root, "frz-tail", func(text string) string {
		return setHeaderField(text, FieldIntegrationTarget, "v2")
	})
	head := makeReadyTodoCard(t, root, "frz-head", func(text string) string {
		text = setHeaderField(text, FieldIntegrationTarget, "v2")
		return setHeaderField(text, FieldHandoffTo, tail.Entry.TaskID)
	})
	other := makeReadyTodoCard(t, root, "frz-other", nil)

	binding := HandoffBindingFact{ProjectID: "p-1", Remote: "git@example.invalid:demo.git", Mode: "origin", BindingRevision: 1}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	withWriteTx(t, root, func(tx *Tx) {
		chain, err := InspectHandoffChain(&tx.ReadTx, head.Entry.TaskID, binding, "develop")
		testassert.NoErr(t, err)
		testassert.NoErr(t, tx.FreezeHandoffChain(chain, binding, "main-develop", "exec-1", now))
	})

	requireBoardCode(t, UpdateDocument(root, other.Entry.TaskID, UpdateOptions{
		Document:         "spec.md",
		Text:             setHeaderField(other.Text, FieldHandoffTo, head.Entry.TaskID),
		ExpectedRevision: other.Revision,
		ContractDecision: "DEC-INCOMING",
	}), "board.handoff_target_frozen")

	head = transactionSnapshot(t, root, head.Entry.TaskID)
	requireBoardCode(t, UpdateDocument(root, head.Entry.TaskID, UpdateOptions{
		Document:         "spec.md",
		Text:             setHeaderField(head.Text, FieldHandoffTo, other.Entry.TaskID),
		ExpectedRevision: head.Revision,
		ContractDecision: "DEC-MUTATE",
	}), "board.handoff_frozen_edge_immutable")

	requireBoardCode(t, UpdateDocument(root, head.Entry.TaskID, UpdateOptions{
		Document:         "spec.md",
		Text:             setHeaderField(head.Text, FieldIntegrationTarget, "main"),
		ExpectedRevision: head.Revision,
		ContractDecision: "DEC-TARGET",
	}), "board.handoff_frozen_edge_immutable")

	withReadTx(t, root, func(r *ReadTx) {
		changedBinding := binding
		changedBinding.Remote = "git@example.invalid:other.git"
		_, err := InspectHandoffChain(r, head.Entry.TaskID, changedBinding, "develop")
		requireBoardCode(t, err, "board.handoff_binding_mismatch")
	})

	working := mustMove(t, root, head.Entry, "working", MoveOptions{Owner: "codex"})
	_, err := MoveWithOptions(working, root, "handed_off", MoveOptions{})
	requireBoardCode(t, err, "board.handoff_transition_required")

	_, err = MoveWithOptions(working, root, "review", MoveOptions{})
	requireBoardCode(t, err, "board.handoff_non_tail_cannot_complete")

	handed, err := MoveWithOptions(working, root, "handed_off", MoveOptions{HandoffTransition: true})
	testassert.NoErr(t, err)
	testassert.Eq(t, handed.State, "handed_off")

	handedSnap := transactionSnapshot(t, root, handed.TaskID)
	testassert.False(t, TaskSatisfiesPrerequisite(handedSnap.Entry.State, handedSnap.Text), "handed_off must never satisfy prerequisites")

	for _, illegal := range []string{"working", "todo", "review", "done"} {
		_, err = MoveWithOptions(handed, root, illegal, MoveOptions{})
		testassert.True(t, err != nil, "handed_off -> %s must be rejected", illegal)
	}

	_, err = MoveWithOptions(tail.Entry, root, "trash", MoveOptions{Result: "trashed", Reason: "cancelled", Decision: "DEC-TRASH"})
	testassert.NoErr(t, err)
	withReadTx(t, root, func(r *ReadTx) {
		_, err := InspectHandoffChain(r, head.Entry.TaskID, binding, "develop")
		requireBoardCode(t, err, "board.handoff_broken_chain")
	})
}

func TestContractDigestInvarianceAndDrift(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := tickTodoCard(t, root, "digest-card")
	base := ContractDigest(s.Text)

	withImpl := strings.Replace(s.Text, "## IMPLEMENTATION\n\n<FILL_IN>", "## IMPLEMENTATION\n\nImplemented step 1.", 1)
	testassert.Eq(t, ContractDigest(withImpl), base, "IMPLEMENTATION update must not change ContractDigest")

	withSummary := strings.Replace(s.Text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\nDone.", 1)
	testassert.Eq(t, ContractDigest(withSummary), base, "SUMMARY update must not change ContractDigest")

	withTick := tickFirst(s.Text)
	testassert.Eq(t, ContractDigest(withTick), base, "ticking acceptance criterion must not change ContractDigest")

	withUpperTick := strings.Replace(s.Text, "- [ ] 第一条", "- [X] 第一条", 1)
	testassert.Eq(t, ContractDigest(withUpperTick), base, "uppercase acceptance tick must not change ContractDigest")

	withOwner := setHeaderField(s.Text, FieldOwner, "codex-2")
	testassert.Eq(t, ContractDigest(withOwner), base, "OWNER change must not change ContractDigest")

	withGoalDrift := strings.Replace(s.Text, "## GOAL\n\n已确定的任务范围", "## GOAL\n\n改变后的任务范围", 1)
	testassert.NotEq(t, ContractDigest(withGoalDrift), base, "GOAL change must drift ContractDigest")

	withTargetDrift := setHeaderField(s.Text, FieldIntegrationTarget, "release/v3")
	testassert.NotEq(t, ContractDigest(withTargetDrift), base, "INTEGRATION_TARGET change must drift ContractDigest")

	withHandoffDrift := setHeaderField(s.Text, FieldHandoffTo, "20261219-other-task")
	testassert.NotEq(t, ContractDigest(withHandoffDrift), base, "HANDOFF_TO change must drift ContractDigest")
}

func TestHandoffContractKernelGuards(t *testing.T) {
	t.Parallel()
	s := handoffcontract.Initial(handoffcontract.Params{})

	s, ok := StepHandoffContract(s, handoffcontract.ClaimHead{GraphValid: true, PrereqsReady: true, BindingReady: true})
	testassert.True(t, ok, "claim head must succeed")
	testassert.True(t, s.Frozen && s.PredHeld && s.PredGen == 1)

	_, ok = StepHandoffContract(s, handoffcontract.ClaimSuccessor{SameHost: true, AutoAdvance: false})
	testassert.False(t, ok, "skipping predecessor before handoff must fail")

	s, ok = StepHandoffContract(s, handoffcontract.GrantAuth{IsDraft: false, ContractMatch: true, TargetMatch: true, PolicyMatch: true})
	testassert.True(t, ok, "grant active auth must succeed")

	s, ok = StepHandoffContract(s, handoffcontract.CommitHandoff{G: 1, WtMatch: true, TargetMatch: true, BaseMatch: true})
	testassert.True(t, ok, "commit handoff must succeed")
	testassert.False(t, s.PredHeld, "old generation must lose authority after handoff")
	testassert.Eq(t, s.IntentState, handoffcontract.IntentStatePending)

	_, ok = StepHandoffContract(s, handoffcontract.PredWrite{G: 1})
	testassert.False(t, ok, "old generation write after handoff must fail")

	_, ok = StepHandoffContract(s, handoffcontract.ClaimSuccessor{SameHost: true, AutoAdvance: true})
	testassert.False(t, ok, "intent without stop-write must grant no WT authority")

	s, ok = StepHandoffContract(s, handoffcontract.ConfirmStopWrite{OriginHost: true, PayloadMatch: true})
	testassert.True(t, ok, "origin host stop-write must succeed")

	_, ok = StepHandoffContract(s, handoffcontract.ClaimSuccessor{SameHost: false, AutoAdvance: true})
	testassert.False(t, ok, "wrong host claim must fail")

	expired, ok := StepHandoffContract(s, handoffcontract.ExpireStopWrite{})
	testassert.True(t, ok)
	_, ok = StepHandoffContract(expired, handoffcontract.ClaimSuccessor{SameHost: true, AutoAdvance: true})
	testassert.False(t, ok, "expired stop-write must fail")

	drifted, ok := StepHandoffContract(s, handoffcontract.ContractDrift{})
	testassert.True(t, ok)
	_, ok = StepHandoffContract(drifted, handoffcontract.ClaimSuccessor{SameHost: true, AutoAdvance: true})
	testassert.False(t, ok, "contract drift must block auto-advance")

	revoked, ok := StepHandoffContract(s, handoffcontract.RevokeAuth{})
	testassert.True(t, ok)
	_, ok = StepHandoffContract(revoked, handoffcontract.ClaimSuccessor{SameHost: true, AutoAdvance: true})
	testassert.False(t, ok, "revoked auth must block auto-advance")

	s, ok = StepHandoffContract(s, handoffcontract.OrderSuccessor{SameHost: true, AutoAdvance: true})
	testassert.True(t, ok, "ordered auto-advance must succeed")
	s, ok = StepHandoffContract(s, handoffcontract.ClaimSuccessor{SameHost: true, AutoAdvance: true})
	testassert.True(t, ok, "claim successor must succeed")
	testassert.True(t, s.SuccHeld && !s.PredHeld)
}

func withReadTx(t *testing.T, root string, fn func(*ReadTx)) {
	t.Helper()
	err := testStoreRead(root, func(r *ReadTx) error {
		fn(r)
		return nil
	})
	testassert.NoErr(t, err)
}

func withWriteTx(t *testing.T, root string, fn func(*Tx)) {
	t.Helper()
	err := testStoreWrite(root, func(tx *Tx) error {
		fn(tx)
		return nil
	})
	testassert.NoErr(t, err)
}

func TestUpdateChainFreezeWorktreeRejectsConflict(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	tail := makeReadyTodoCard(t, root, "freeze-wt-tail", func(text string) string {
		return setHeaderField(text, FieldIntegrationTarget, "v2")
	})
	head := makeReadyTodoCard(t, root, "freeze-wt-head", func(text string) string {
		text = setHeaderField(text, FieldIntegrationTarget, "v2")
		return setHeaderField(text, FieldHandoffTo, tail.Entry.TaskID)
	})
	binding := HandoffBindingFact{ProjectID: "p-test", Remote: "origin", Mode: "origin", BindingRevision: 1}
	baseA := "1111111111111111111111111111111111111111"
	baseB := "2222222222222222222222222222222222222222"

	withWriteTx(t, root, func(tx *Tx) {
		chain, err := InspectHandoffChain(&tx.ReadTx, head.Entry.TaskID, binding, "develop")
		testassert.NoErr(t, err)
		testassert.NoErr(t, tx.FreezeHandoffChain(chain, binding, "main-develop", "exec-1", time.Now().UTC()))
		testassert.NoErr(t, tx.UpdateChainFreezeWorktree(chain.Members, baseA, "wt-a"))
		testassert.NoErr(t, tx.UpdateChainFreezeWorktree(chain.Members, baseA, "wt-a"))
	})

	err := testStoreWrite(root, func(tx *Tx) error {
		return tx.UpdateChainFreezeWorktree([]string{head.Entry.TaskID, tail.Entry.TaskID}, baseB, "")
	})
	testassert.Err(t, err)

	err = testStoreWrite(root, func(tx *Tx) error {
		return tx.UpdateChainFreezeWorktree([]string{head.Entry.TaskID, tail.Entry.TaskID}, baseA, "wt-b")
	})
	testassert.Err(t, err)

	withReadTx(t, root, func(r *ReadTx) {
		for _, id := range []string{head.Entry.TaskID, tail.Entry.TaskID} {
			f, found, err := r.GetHandoffFreeze(id)
			testassert.NoErr(t, err)
			testassert.True(t, found)
			testassert.Eq(t, f.HeadBaseCommit, baseA)
			testassert.Eq(t, f.WorktreeID, "wt-a")
		}
	})
}

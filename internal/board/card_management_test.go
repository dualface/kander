package board

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func projectSnapshot(t *testing.T, root, id string) (Snapshot, cardmanagement.State) {
	t.Helper()
	s := mustReadSnapshot(t, root, id)
	ks, ok := projectCardManagement(s)
	testassert.True(t, ok, "projectCardManagement(%s) failed for state %q", id, s.Entry.State)
	return s, ks
}

func mustNewTaskTx(t *testing.T, root string, in NewTaskInput) string {
	t.Helper()
	target, err := NewTaskWithTransaction(root, in)
	testassert.NoErr(t, err)
	return filepath.Base(target)
}

func prepareConfirmableRequestCard(t *testing.T, root, slug string) (string, Snapshot) {
	t.Helper()
	id := mustNewTaskTx(t, root, NewTaskInput{Kind: "feature", Slug: slug, Title: "Confirmable request", Language: "en", Submitter: "Alice", Description: "Original request text"})
	s := mustReadSnapshot(t, root, id)
	text := strings.ReplaceAll(s.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}))
	return id, mustReadSnapshot(t, root, id)
}

func TestCardManagementCreateAndRequestConfirmReconfirmRefinement(t *testing.T) {
	root := tempBoard(t)

	// 1. Create request card refines CreateCard.
	initState := cardmanagement.Initial(cardmanagement.Params{MaxConfirm: 2, MaxDecision: 2})
	id, s0 := prepareConfirmableRequestCard(t, root, "req-confirm")
	_, gotCreate := projectSnapshot(t, root, id)
	wantCreate, ok := cardmanagement.Step(initState, cardmanagement.CreateCard{
		SlugValid: true, TitleValid: true, KindValid: true, SubmitterValid: true,
		DescValid: true, IdFree: true, HasRequestDesc: true,
	}, cardmanagement.Params{MaxConfirm: 2, MaxDecision: 2})
	testassert.False(t, !ok || gotCreate != wantCreate, "create refinement mismatch: got %+v, want %+v (ok=%v)", gotCreate, wantCreate, ok)

	// 2. Plain move backlog -> todo on request card is refused and projection stays unchanged.
	requireBoardCode(t, testassert.ErrOf(MoveWithOptions(s0.Entry, root, "todo", MoveOptions{ExpectedRevision: &s0.Revision})), "board.confirmation_required")
	_, afterPlainRefusal := projectSnapshot(t, root, id)
	testassert.Eq(t, afterPlainRefusal, gotCreate, "refused plain move mutated projection")

	// 3. First ConfirmRequest transitions backlog -> todo and increments ConfirmCount 0 -> 1.
	confirmEv := cardmanagement.ConfirmRequest{CanonicalID: true, ExpectedRevNonZero: true, RevisionMatch: true, ActorPresent: true, HasCardReview: true}
	wantTodo1, ok := cardManagementStep(gotCreate, confirmEv)
	testassert.True(t, ok, "kernel refused valid first confirm")
	testassert.NoErr(t, ConfirmRequest(root, id, ConfirmInput{ExpectedRevision: s0.Revision, ConfirmedBy: "Alice", At: time.Now().UTC()}), "first ConfirmRequest")
	sTodo1, gotTodo1 := projectSnapshot(t, root, id)
	testassert.Eq(t, gotTodo1, wantTodo1, "first confirm refinement")

	// 4. Move todo -> backlog refines LifecycleMove(backlog), and re-entering todo requires a second ConfirmRequest.
	wantBack, ok := cardManagementStep(gotTodo1, cardmanagement.LifecycleMove{To: cardmanagement.ColumnBacklog})
	testassert.True(t, ok, "kernel refused todo -> backlog")
	mustMove(t, root, sTodo1.Entry, "backlog", MoveOptions{ExpectedRevision: &sTodo1.Revision})
	sBack, gotBack := projectSnapshot(t, root, id)
	testassert.Eq(t, gotBack, wantBack, "todo -> backlog refinement")
	requireBoardCode(t, testassert.ErrOf(MoveWithOptions(sBack.Entry, root, "todo", MoveOptions{ExpectedRevision: &sBack.Revision})), "board.confirmation_required")
	wantTodo2, ok := cardManagementStep(gotBack, confirmEv)
	testassert.True(t, ok, "kernel refused second confirm")
	testassert.NoErr(t, ConfirmRequest(root, id, ConfirmInput{ExpectedRevision: sBack.Revision, ConfirmedBy: "Bob", At: time.Now().UTC()}), "second ConfirmRequest")
	_, gotTodo2 := projectSnapshot(t, root, id)
	testassert.False(t, gotTodo2 != wantTodo2 || gotTodo2.ConfirmCount != 2, "second confirm refinement: got %+v, want %+v", gotTodo2, wantTodo2)
}

func TestCardManagementDocumentProtectionAndErrorPriorities(t *testing.T) {
	root := tempBoard(t)
	reqID, reqSnap := prepareConfirmableRequestCard(t, root, "doc-req")
	ordID := mustNewTaskTx(t, root, NewTaskInput{Kind: "chore", Slug: "doc-ord", Title: "Ordinary card", Language: "en"})
	ordSnap, _ := projectSnapshot(t, root, ordID)

	// 1. request.md is refused on a request card with update_hint_request, and allowed on an ordinary card.
	err := UpdateDocument(root, reqID, UpdateOptions{Document: "request.md", Text: "tamper", ExpectedRevision: reqSnap.Revision})
	requireBoardCode(t, err, "board.transaction_managed")
	testassert.Contains(t, err.Error(), tMessage("board.update_hint_request"), "request.md rejection missing hint: %v", err)
	testassert.NoErr(t, UpdateDocument(root, ordID, UpdateOptions{Document: "request.md", Text: "ordinary attachment", ExpectedRevision: ordSnap.Revision}), "ordinary card request.md")

	// 2. Producer-owned paths are rejected with update_hint_managed_path.
	for _, path := range []string{"reviews/run.json", "decisions/d1.json", "dispatches/x.json", "manifest.json", "checkpoint.json", "index.json"} {
		err = UpdateDocument(root, reqID, UpdateOptions{Document: path, Text: "{}", ExpectedRevision: reqSnap.Revision})
		requireBoardCode(t, err, "board.transaction_managed")
		testassert.Contains(t, err.Error(), tMessage("board.update_hint_managed_path"), "managed path %s missing hint: %v", path, err)
	}

	// 3. Archive card and verify exact error priorities:
	//    - non-spec attachment with ContractDecision MUST return board.transaction_invalid (NOT board.archived_final)
	//    - non-spec attachment without ContractDecision MUST return board.archived_final
	//    - direct tx.putBytes on archived spec.md with invalid SIZE MUST return board.archived_final BEFORE taskSize
	ordSnap, _ = projectSnapshot(t, root, ordID)
	mustMove(t, root, ordSnap.Entry, "archived", MoveOptions{Result: "cancelled", Reason: "stop", Decision: "user", ExpectedRevision: &ordSnap.Revision})
	archSnap, archState := projectSnapshot(t, root, ordID)
	testassert.Eq(t, archState.Column, cardmanagement.ColumnArchived, "column")
	requireBoardCode(t, UpdateDocument(root, ordID, UpdateOptions{Document: "notes.md", Text: "hi", ExpectedRevision: archSnap.Revision, ContractDecision: "decision-ref"}), "board.transaction_invalid")
	requireBoardCode(t, UpdateDocument(root, ordID, UpdateOptions{Document: "notes.md", Text: "hi", ExpectedRevision: archSnap.Revision}), "board.archived_final")
	requireBoardCode(t, WithTransaction(root, LockScope{Tasks: []string{ordID}}, func(tx *Transaction) error {
		return tx.Put(ordID, "spec.md", "# Broken\n\n- SIZE: bogus\n")
	}), "board.archived_final")

	// 4. Trash card STILL permits UpdateDocument on ordinary attachments (matching CardLifecycle),
	//    while blocking Assign, SetDecisionMode, and RecordDecision.
	trashID := mustNewTaskTx(t, root, NewTaskInput{Kind: "chore", Slug: "doc-trash", Title: "Trash card", Language: "en"})
	trashSnap, _ := projectSnapshot(t, root, trashID)
	mustMove(t, root, trashSnap.Entry, "trash", MoveOptions{Result: "trashed", Reason: "discard", Decision: "user", ExpectedRevision: &trashSnap.Revision})
	trashSnap, _ = projectSnapshot(t, root, trashID)
	testassert.NoErr(t, UpdateDocument(root, trashID, UpdateOptions{Document: "notes.md", Text: "still writable in trash", ExpectedRevision: trashSnap.Revision}), "trash attachment update")
}

func tMessage(key string) string { return t(key) }

func TestCardManagementAssignDecisionsAndDuplicateModeThreeWayCompat(t *testing.T) {
	root := tempBoard(t)
	id := mustNewTaskTx(t, root, NewTaskInput{Kind: "feature", Slug: "dec-card", Title: "Decision card", Language: "en"})
	setMode := func(taskID string, mode DecisionMode) error {
		return WithTransaction(root, LockScope{Tasks: []string{taskID}}, func(tx *Transaction) error {
			return tx.SetDecisionMode(taskID, mode)
		})
	}
	recordDec := func(taskID string, kind DecisionKind, in DecisionInput) error {
		return WithTransaction(root, LockScope{Tasks: []string{taskID}}, func(tx *Transaction) error {
			_, err := tx.RecordDecision(taskID, kind, in, time.Now().UTC())
			return err
		})
	}

	// 1. SetDecisionMode -> assignee refines kernel state.
	_, before := projectSnapshot(t, root, id)
	wantAssignee, ok := cardManagementStep(before, cardmanagement.SetDecisionMode{CanonicalID: true, ModeValid: true, Mode: cardmanagement.DecisionModeAssignee})
	testassert.True(t, ok, "kernel refused SetDecisionMode(assignee)")
	testassert.NoErr(t, setMode(id, DecisionModeAssignee), "SetDecisionMode(assignee)")
	_, afterAssignee := projectSnapshot(t, root, id)
	testassert.Eq(t, afterAssignee, wantAssignee, "SetDecisionMode refinement")

	// 2. In assignee mode, leader decision is refused (board.decision_reserved) while human succeeds.
	leaderIn := DecisionInput{Question: "Pick?", Options: []DecisionOption{{Key: "a", Label: "A"}}, Answer: "a", RecordedBy: "leader", Channel: "cli", Authorization: &DecisionAuthorization{GrantedBy: "Alice", Wording: "Go ahead", Date: "2026-12-10"}}
	humanIn := DecisionInput{Question: "Pick?", Options: []DecisionOption{{Key: "a", Label: "A"}}, Answer: "a", RecordedBy: "Alice", Channel: "web"}
	requireBoardCode(t, recordDec(id, DecisionLeader, leaderIn), "board.decision_reserved")

	wantHuman1, ok := cardManagementStep(afterAssignee, cardmanagement.RecordDecision{CanonicalID: true, Kind: cardmanagement.DecisionKindHuman, ChannelValid: true, QuestionValid: true, AnswerValid: true, OptionsValid: true, RecordedByValid: true})
	testassert.True(t, ok, "kernel refused human decision in assignee mode")
	testassert.NoErr(t, recordDec(id, DecisionHuman, humanIn), "human decision in assignee mode")
	_, afterHuman1 := projectSnapshot(t, root, id)
	testassert.Eq(t, afterHuman1, wantHuman1, "human decision refinement")

	// 3. Inject duplicate DECISION_MODE header lines on disk and verify exact three-way behavior:
	//    - SetDecisionMode -> board.transaction_invalid
	//    - RecordDecision(leader) -> board.decision_reserved
	//    - RecordDecision(human) -> ACCEPTED (DecisionCount increments 1 -> 2)
	sDup, _ := projectSnapshot(t, root, id)
	testkit.WriteFile(t, sDup.Entry.Document, strings.Replace(sDup.Text, "- DECISION_MODE: assignee", "- DECISION_MODE: leader\n- DECISION_MODE: leader", 1))
	requireBoardCode(t, setMode(id, DecisionModeLeader), "board.transaction_invalid")
	requireBoardCode(t, recordDec(id, DecisionLeader, leaderIn), "board.decision_reserved")

	_, beforeDupHuman := projectSnapshot(t, root, id)
	wantDupHuman, ok := cardManagementStep(beforeDupHuman, cardmanagement.RecordDecision{CanonicalID: true, Kind: cardmanagement.DecisionKindHuman, DupDecisionMode: true, ChannelValid: true, QuestionValid: true, AnswerValid: true, OptionsValid: true, RecordedByValid: true})
	testassert.True(t, ok, "kernel refused human decision on duplicate DECISION_MODE")
	testassert.NoErr(t, recordDec(id, DecisionHuman, humanIn), "human decision on duplicate DECISION_MODE")
	_, afterDupHuman := projectSnapshot(t, root, id)
	testassert.False(t, afterDupHuman != wantDupHuman || afterDupHuman.DecisionCount != 2, "dup human decision refinement: got %+v, want %+v", afterDupHuman, wantDupHuman)

	// 4. Final states (archived and trash) block Assign, SetDecisionMode, and RecordDecision.
	for _, tc := range []struct{ state, result, assignCode, decCode string }{
		{"archived", "cancelled", "board.archived_final", "board.archived_final"},
		{"trash", "trashed", "board.assign_trash", "board.decision_trash"},
	} {
		fid := mustNewTaskTx(t, root, NewTaskInput{Kind: "chore", Slug: "fin-" + tc.state, Title: "Final " + tc.state, Language: "en"})
		fsnap, _ := projectSnapshot(t, root, fid)
		mustMove(t, root, fsnap.Entry, tc.state, MoveOptions{Result: tc.result, Reason: "end", Decision: "user", ExpectedRevision: &fsnap.Revision})
		requireBoardCode(t, Assign(root, fid, "Alice", nil, TransactionExtension{}), tc.assignCode)
		requireBoardCode(t, setMode(fid, DecisionModeAssignee), tc.decCode)
		requireBoardCode(t, recordDec(fid, DecisionHuman, humanIn), tc.decCode)
	}
}

// Negative controls verifying that cardmanagement kernel guards reject unsafe bypasses directly.
func TestCardManagementKernelNegativeControls(t *testing.T) {
	p := cardmanagement.Params{MaxConfirm: 2, MaxDecision: 2}

	// Negative control 1: backlog request card MUST refuse LifecycleMove(todo) and CheckMoveAppliedToTodo.
	reqBacklog := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnBacklog, IsRequest: true}
	testassert.False(t, testassert.OkOf(cardmanagement.Step(reqBacklog, cardmanagement.LifecycleMove{To: cardmanagement.ColumnTodo}, p)), "negative control 1a: request card entered todo without confirm")
	reqTodo := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnTodo, IsRequest: true, ConfirmCount: 1}
	testassert.False(t, testassert.OkOf(cardmanagement.Step(reqTodo, cardmanagement.CheckMoveAppliedToTodo{RevAdvanced: true}, p)), "negative control 1b: plain move applied() accepted request card in todo")

	// Negative control 2: producer-owned path, request.md on request card, and archived PutDocument MUST refuse.
	basePut := cardmanagement.PutDocument{
		PathMatch: true, DigestMatch: true, Utf8Valid: true, RevisionMatch: true,
		ClaimHolderOk: true, WrapUpOk: true, PathSafe: true, SpecContentOk: true,
	}
	badManaged := basePut
	badManaged.PathKind = cardmanagement.DocPathKindProducerManaged
	testassert.False(t, testassert.OkOf(cardmanagement.Step(reqBacklog, badManaged, p)), "negative control 2a: producer-owned path accepted via PutDocument")
	badReqMd := basePut
	badReqMd.PathKind = cardmanagement.DocPathKindRequestMd
	testassert.False(t, testassert.OkOf(cardmanagement.Step(reqBacklog, badReqMd, p)), "negative control 2b: request.md accepted on request card")
	archived := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnArchived}
	okOrdinary := basePut
	okOrdinary.PathKind = cardmanagement.DocPathKindOrdinary
	testassert.False(t, testassert.OkOf(cardmanagement.Step(archived, okOrdinary, p)), "negative control 2c: archived card accepted PutDocument")

	// Negative control 3: leader decision with DupDecisionMode=true or assignee mode or missing auth MUST refuse;
	// human decision with HasAuthorization=true MUST refuse.
	activeLeader := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnWorking, DecisionMode: cardmanagement.DecisionModeLeader}
	leaderBase := cardmanagement.RecordDecision{
		CanonicalID: true, Kind: cardmanagement.DecisionKindLeader,
		ChannelValid: true, QuestionValid: true, AnswerValid: true, OptionsValid: true,
		RecordedByValid: true, HasAuthorization: true, AuthFieldsValid: true,
	}
	dupLeader := leaderBase
	dupLeader.DupDecisionMode = true
	testassert.False(t, testassert.OkOf(cardmanagement.Step(activeLeader, dupLeader, p)), "negative control 3a: leader decision accepted with duplicate DECISION_MODE")
	noAuthLeader := leaderBase
	noAuthLeader.HasAuthorization = false
	testassert.False(t, testassert.OkOf(cardmanagement.Step(activeLeader, noAuthLeader, p)), "negative control 3b: leader decision accepted without authorization")
	humanWithAuth := leaderBase
	humanWithAuth.Kind = cardmanagement.DecisionKindHuman
	testassert.False(t, testassert.OkOf(cardmanagement.Step(activeLeader, humanWithAuth, p)), "negative control 3c: human decision accepted with authorization")

	// Negative control 4: archived and trash MUST refuse AssignCard, SetDecisionMode, and RecordDecision.
	for _, col := range []cardmanagement.Column{cardmanagement.ColumnArchived, cardmanagement.ColumnTrash} {
		fin := cardmanagement.State{Exists: true, Column: col}
		testassert.False(t, testassert.OkOf(cardmanagement.Step(fin, cardmanagement.AssignCard{CanonicalID: true, AssigneeValid: true, AuthAllowed: true, RevisionMatch: true}, p)), "negative control 4a: column %d accepted AssignCard", col)
		testassert.False(t, testassert.OkOf(cardmanagement.Step(fin, cardmanagement.SetDecisionMode{CanonicalID: true, ModeValid: true, Mode: cardmanagement.DecisionModeAssignee}, p)), "negative control 4b: column %d accepted SetDecisionMode", col)
		humanOk := cardmanagement.RecordDecision{
			CanonicalID: true, Kind: cardmanagement.DecisionKindHuman,
			ChannelValid: true, QuestionValid: true, AnswerValid: true, OptionsValid: true, RecordedByValid: true,
		}
		testassert.False(t, testassert.OkOf(cardmanagement.Step(fin, humanOk, p)), "negative control 4c: column %d accepted RecordDecision", col)
	}
}

// Production-entry negative controls verifying that weakening individual
// cardmanagement kernel guards directly changes the production entry outcomes
// of NewTaskWithTransaction, UpdateDocument, and Assign (PMQA-003).
func TestCardManagementProductionEntryNegativeControls(t *testing.T) {
	withWeakenedKernel := func(t *testing.T, fn func(cardmanagement.State, cardmanagement.Event) (cardmanagement.State, bool)) {
		t.Helper()
		orig := cardManagementStep
		cardManagementStep = fn
		t.Cleanup(func() { cardManagementStep = orig })
	}

	// 1. NewTaskWithTransaction rejects empty/newline titles via CreateCard.TitleValid;
	// dropping TitleValid in the kernel makes NewTaskWithTransaction accept it.
	t.Run("create_title_guard", func(t *testing.T) {
		root := tempBoard(t)
		in := NewTaskInput{Kind: "feature", Slug: "bad-title", Title: "line1\nline2", Language: "en"}
		requireBoardCode(t, testassert.ErrOf(NewTaskWithTransaction(root, in)), "board.title_must_not_be_empty_or_contain_newlines")
		withWeakenedKernel(t, func(s cardmanagement.State, e cardmanagement.Event) (cardmanagement.State, bool) {
			if ev, ok := e.(cardmanagement.CreateCard); ok {
				ev.TitleValid = true
				return defaultCardManagementStep(s, ev)
			}
			return defaultCardManagementStep(s, e)
		})
		testassert.NoErr(t, testassert.ErrOf(NewTaskWithTransaction(root, in)), "dropping TitleValid did not bypass NewTaskWithTransaction guard")
	})

	// 2. UpdateDocument rejects managed-field edits via PutDocument.SpecContentOk;
	// dropping SpecContentOk in the kernel lets UpdateDocument write the edited OWNER.
	t.Run("update_managed_field_guard", func(t *testing.T) {
		root := tempBoard(t)
		id := mustNewTaskTx(t, root, NewTaskInput{Kind: "feature", Slug: "managed-owner", Title: "Managed", Language: "en"})
		snap, _ := projectSnapshot(t, root, id)
		opts := UpdateOptions{Document: "spec.md", Text: strings.Replace(snap.Text, "- OWNER:", "- OWNER: spoofed-agent", 1), ExpectedRevision: snap.Revision}
		requireBoardCode(t, UpdateDocument(root, id, opts), "board.transaction_managed")
		withWeakenedKernel(t, func(s cardmanagement.State, e cardmanagement.Event) (cardmanagement.State, bool) {
			if ev, ok := e.(cardmanagement.PutDocument); ok {
				ev.SpecContentOk = true
				return defaultCardManagementStep(s, ev)
			}
			return defaultCardManagementStep(s, e)
		})
		testassert.NoErr(t, UpdateDocument(root, id, opts), "dropping SpecContentOk did not bypass managed-field guard")
	})

	// 3. UpdateDocument rejects checkpointed TASK_GROUP changes via PutDocument.SpecContentOk;
	// dropping SpecContentOk lets UpdateDocument write the regrouped spec.md.
	t.Run("update_checkpointed_regroup_guard", func(t *testing.T) {
		root := tempBoard(t)
		const groupID = "20261210-cp-group"
		id := mustNewTaskTx(t, root, NewTaskInput{Kind: "feature", Slug: "regroup-card", Title: "Grouped", Language: "en"})
		snap, _ := projectSnapshot(t, root, id)
		testkit.WriteFile(t, control(root, "groups", groupID, "checkpoint.json"), `{"schema":1}`)
		opts := UpdateOptions{Document: "spec.md", Text: strings.Replace(snap.Text, "- TASK_GROUP:", "- TASK_GROUP: "+groupID, 1), ExpectedRevision: snap.Revision}
		requireBoardCode(t, UpdateDocument(root, id, opts), "board.update_group_checkpointed")
		withWeakenedKernel(t, func(s cardmanagement.State, e cardmanagement.Event) (cardmanagement.State, bool) {
			if ev, ok := e.(cardmanagement.PutDocument); ok {
				ev.SpecContentOk = true
				return defaultCardManagementStep(s, ev)
			}
			return defaultCardManagementStep(s, e)
		})
		testassert.NoErr(t, UpdateDocument(root, id, opts), "dropping SpecContentOk did not bypass checkpointed regroup guard")
	})

	// 4. UpdateDocument rejects producer-owned paths via PutDocument.PathKind;
	// dropping PathKind to ordinary lets UpdateDocument write reviews/r1.json.
	t.Run("update_producer_path_guard", func(t *testing.T) {
		root := tempBoard(t)
		id := mustNewTaskTx(t, root, NewTaskInput{Kind: "feature", Slug: "prod-path", Title: "Prod", Language: "en", Large: true})
		snap, _ := projectSnapshot(t, root, id)
		opts := UpdateOptions{Document: "reviews/r1.json", Text: "{}", ExpectedRevision: snap.Revision}
		requireBoardCode(t, UpdateDocument(root, id, opts), "board.transaction_managed")
		withWeakenedKernel(t, func(s cardmanagement.State, e cardmanagement.Event) (cardmanagement.State, bool) {
			if ev, ok := e.(cardmanagement.PutDocument); ok {
				ev.PathKind = cardmanagement.DocPathKindOrdinary
				return defaultCardManagementStep(s, ev)
			}
			return defaultCardManagementStep(s, e)
		})
		testassert.NoErr(t, UpdateDocument(root, id, opts), "dropping PathKind did not bypass producer-owned path guard")
	})

	// 5. Assign rejects invalid assignee names via AssignCard.AssigneeValid;
	// dropping AssigneeValid lets Assign proceed past the input guard.
	t.Run("assign_input_guard", func(t *testing.T) {
		root := tempBoard(t)
		id := mustNewTaskTx(t, root, NewTaskInput{Kind: "feature", Slug: "assign-ctl", Title: "Assign", Language: "en"})
		requireBoardCode(t, Assign(root, id, "bad\nname", nil, TransactionExtension{}), "board.person_field_invalid")
		withWeakenedKernel(t, func(s cardmanagement.State, e cardmanagement.Event) (cardmanagement.State, bool) {
			if ev, ok := e.(cardmanagement.AssignCard); ok {
				ev.AssigneeValid = true
				return defaultCardManagementStep(s, ev)
			}
			return defaultCardManagementStep(s, e)
		})
		testassert.NoErr(t, Assign(root, id, "bad\nname", nil, TransactionExtension{}), "dropping AssigneeValid did not bypass Assign input guard")
	})
}

const membershipTargetGroup = "20260920-target-group"

// writeGroupCard writes a directory card whose metadata and discussion bodies
// are given verbatim, so a test can produce ambiguous group ownership that the
// controlled update path would reject.
func writeGroupCard(t *testing.T, root, state, id, metadata, discussion string) {
	t.Helper()
	text := "# " + id + "\n\n- TYPE: Chore\n- SIZE: small\n" + metadata + "\n## GOAL\n\ngoal\n\n## DISCUSSION\n\n" + discussion + "\n"
	testkit.WriteFile(t, filepath.Join(root, state, id, "spec.md"), text)
}

// memberOfTarget is a well-formed member of the group under test.
func memberOfTarget(t *testing.T, root, id string) {
	t.Helper()
	writeGroupCard(t, root, "todo", id, "- TASK_GROUP: "+membershipTargetGroup+"\n", "notes")
}

func TestErrForRulesOutCardsOfOtherGroups(t *testing.T) {
	resetLang(t)
	cases := []struct {
		name, metadata, discussion string
		blocks                     bool
	}{
		{"invalid syntax cannot name a legal group", "- TASK_GROUP: not a group id\n", "notes", false},
		{"duplicate lines naming other groups", "- TASK_GROUP: 20260920-other-group\n- TASK_GROUP: 20260920-third-group\n", "notes", false},
		{"duplicate lines naming the target group", "- TASK_GROUP: 20260920-other-group\n- TASK_GROUP: " + membershipTargetGroup + "\n", "notes", true},
		// TaskGroupFrom falls back to the discussion value when the metadata
		// value is empty, so an empty duplicate line still hides a member.
		{"duplicate empty lines with a legacy discussion group", "- TASK_GROUP:\n- TASK_GROUP:\n", "TASK_GROUP: " + membershipTargetGroup, true},
		{"duplicate empty lines with a legacy value of another group", "- TASK_GROUP:\n- TASK_GROUP:\n", "TASK_GROUP: 20260920-other-group", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			memberOfTarget(t, root, "20260920-member-one-task")
			memberOfTarget(t, root, "20260920-member-two-task")
			writeGroupCard(t, root, "backlog", "20260920-broken-task", tc.metadata, tc.discussion)

			membership := mustScan(t, root).GroupMembership()
			testassert.NotNil(t, membership.ErrFor(), "unscoped check lost the problem")
			err := membership.ErrFor(membershipTargetGroup)
			if tc.blocks {
				testassert.Err(t, err, "ownership that could hide a member did not block")
				return
			}
			testassert.NoErr(t, err, "unrelated card blocked the expansion")
			testassert.DeepEq(t, membership.Groups[membershipTargetGroup], []string{"20260920-member-one-task", "20260920-member-two-task"}, "members changed under narrowing")
		})
	}
}

func TestErrForKeepsUnknownOwnershipBlocking(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	memberOfTarget(t, root, "20260920-member-one-task")
	// A directory card without spec.md is a scan problem: its ownership cannot
	// be read, so it could still be a member of any group.
	testassert.NoErr(t, os.MkdirAll(filepath.Join(root, "backlog", "20260920-empty-task"), 0o755))
	testassert.ErrContains(t, mustScan(t, root).GroupMembership().ErrFor(membershipTargetGroup), "20260920-empty-task", "unknown ownership")
}

func TestErrForKeepsDuplicateTaskIDsBlocking(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	memberOfTarget(t, root, "20260920-member-one-task")
	writeGroupCard(t, root, "backlog", "20260920-copied-task", "- TASK_GROUP: 20260920-other-group\n", "notes")
	writeGroupCard(t, root, "todo", "20260920-copied-task", "- TASK_GROUP: 20260920-other-group\n", "notes")
	testassert.ErrContains(t, mustScan(t, root).GroupMembership().ErrFor(membershipTargetGroup), "20260920-copied-task", "duplicate task ID")
}

func TestUnplannedExclusionRequiresProducerBinding(t *testing.T) {
	w := newMembersWorld(t, "unplanned-binding", false)
	sealExit(t, w.root, w.second, "trash")
	original, _ := deadEndExclusion(t, w.root, w.second)
	for _, tc := range []struct {
		name   string
		change func(*ReviewExclusion)
	}{
		{"cycle", func(e *ReviewExclusion) { e.Cycle = "other" }},
		{"group", func(e *ReviewExclusion) { e.TaskGroup = "20261208-other-group" }},
		{"plan", func(e *ReviewExclusion) { e.PlanID = w.plan.PlanID }},
		{"state", func(e *ReviewExclusion) { e.State = "archived" }},
		{"result", func(e *ReviewExclusion) { e.Result = "completed" }},
		{"producer move", func(e *ReviewExclusion) { e.FromState = "trash" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := original
			tc.change(&e)
			w.writeGroup(t, exclusionName(w.second), e)
			testassert.ErrContains(t, testassert.ErrOf(ReviewRemainingMembers(w.root, []string{w.first, w.second})), "exclusion does not match", "remaining members accepted mismatched exclusion")
			err := WithTransaction(w.root, reviewScope([]string{w.first, w.second}, true), func(tx *Transaction) error {
				_, err := ReviewRemainingMembersInTransaction(tx, []string{w.first, w.second})
				return err
			})
			testassert.ErrContains(t, err, "exclusion does not match", "transaction accepted mismatched exclusion")
			p, err := ReviewTaskProgress(w.root, w.second)
			testassert.False(t, err == nil || !strings.Contains(err.Error(), "exclusion does not match") || p.Status == "excluded", "mismatched exclusion: %+v %v", p, err)
		})
	}
	w.writeGroup(t, exclusionName(w.second), original)
	w.writeGroup(t, "tracked-cycles/"+w.second+".json", map[string]string{"cycle": original.Cycle})
	p, err := IntegrationReviewProgress(w.root, w.second)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "tracked execution plan missing") || p.Status == "excluded", "tracked plan loss: %+v %v", p, err)
}

// A damaged seal can cover a plan with a genuinely unassigned late member.
// The earlier member passes its own gate under that seal. It cannot answer
// Assigned or Done on behalf of the second member in the same transaction.
func TestGroupIntegrationReviewChecksEachMember(t *testing.T) {
	w := newMembersWorld(t, "shared-closed", false)
	testassert.NoErr(t, w.extend(ReviewPlanExtension{AddMembers: []string{w.second}}))
	w.refresh(t)
	w.plan.Sealed = true
	ids := []string{w.first, w.second}
	err := WithTransaction(w.root, reviewScope(ids, false), func(tx *Transaction) error {
		text := reviewJSON(w.plan)
		for _, id := range ids {
			if err := tx.Put(id, "reviews/plan.json", text); err != nil {
				return err
			}
		}
		return tx.PutGroup(reviewControlGroup, planName(w.plan.PlanID), text)
	})
	testassert.NoErr(t, err)
	scope := IntegrationScope(ids, "")
	err = WithTransaction(w.root, scope, func(tx *Transaction) error {
		review := GroupIntegrationReview(tx)
		for _, id := range ids {
			progress, err := review(id)
			want, wantErr := IntegrationReview(tx, id)
			testassert.False(t, id == w.first && (err != nil || progress.Status != "closed"), "first member: %+v, %v", progress, err)
			testassert.False(t, id == w.second && (err == nil || !slices.Contains(progress.Pending, "unassigned-member")), "unassigned member: %+v, %v", progress, err)
			testassert.False(t, !reflect.DeepEqual(progress, want) || (err == nil) != (wantErr == nil) || err != nil && err.Error() != wantErr.Error(), "group and individual gate differ for %s: %+v, %v; %+v, %v", id, progress, err, want, wantErr)
		}
		return nil
	})
	testassert.NoErr(t, err)
	// A new request must read every copy again, including that of a peer.
	err = WithTransaction(w.root, reviewScope(ids, false), func(tx *Transaction) error {
		return tx.Put(w.second, "reviews/plan.json", "{}")
	})
	testassert.NoErr(t, err)
	err = WithTransaction(w.root, scope, func(tx *Transaction) error {
		_, err := GroupIntegrationReview(tx)(w.first)
		testassert.ErrContains(t, err, "plan copy mismatch: "+w.second, "corrupted second copy should block the first member")
		return nil
	})
	testassert.NoErr(t, err)
}

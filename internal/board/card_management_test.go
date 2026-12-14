package board

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
	"github.com/dualface/kander/v2/internal/testassert"
)

func initTestBoard(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, col := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(root, col), 0o755))
	}
	return root
}

func assertBoardErrorCode(t *testing.T, err error, want string) {
	t.Helper()
	testassert.Err(t, err, "expected board error %q, got nil", want)
	var be *Error
	testassert.True(t, errors.As(err, &be), "expected *board.Error %q, got %T: %v", want, err, err)
	testassert.Eq(t, be.Code, want, "error code = %q, want %q (message: %s)", be.Code, want, be.Message)
}

func projectSnapshot(t *testing.T, root, id string) (Snapshot, cardmanagement.State) {
	t.Helper()
	s, err := ReadSnapshot(root, id)
	testassert.NoErr(t, err, "ReadSnapshot(%s)", id)
	ks, ok := projectCardManagement(s)
	testassert.True(t, ok, "projectCardManagement(%s) failed for state %q", id, s.Entry.State)
	return s, ks
}

func prepareConfirmableRequestCard(t *testing.T, root, slug string) (string, Snapshot) {
	t.Helper()
	target, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "feature", Slug: slug, Title: "Confirmable request", Language: "en",
		Submitter: "Alice", Description: "Original request text",
	})
	testassert.NoErr(t, err)
	id := filepath.Base(target)
	s, err := ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(s.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}))
	s, err = ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	return id, s
}

func TestCardManagementCreateAndRequestConfirmReconfirmRefinement(t *testing.T) {
	root := initTestBoard(t)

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
	if _, err := MoveWithOptions(s0.Entry, root, "todo", MoveOptions{ExpectedRevision: &s0.Revision}); err == nil {
		t.Fatal("expected plain backlog -> todo on request card to fail")
	} else {
		assertBoardErrorCode(t, err, "board.confirmation_required")
	}
	_, afterPlainRefusal := projectSnapshot(t, root, id)
	testassert.Eq(t, afterPlainRefusal, gotCreate, "refused plain move mutated projection: got %+v, want %+v", afterPlainRefusal, gotCreate)

	// 3. First ConfirmRequest transitions backlog -> todo and increments ConfirmCount 0 -> 1.
	confirmEv := cardmanagement.ConfirmRequest{
		CanonicalID: true, ExpectedRevNonZero: true, RevisionMatch: true,
		ActorPresent: true, HasCardReview: true, HasSubmitterQuestions: false,
	}
	wantTodo1, ok := cardManagementStep(gotCreate, confirmEv)
	testassert.True(t, ok, "kernel refused valid first confirm")
	testassert.NoErr(t, ConfirmRequest(root, id, ConfirmInput{
		ExpectedRevision: s0.Revision, ConfirmedBy: "Alice", At: time.Now().UTC(),
	}), "first ConfirmRequest")
	sTodo1, gotTodo1 := projectSnapshot(t, root, id)
	testassert.Eq(t, gotTodo1, wantTodo1, "first confirm refinement: got %+v, want %+v", gotTodo1, wantTodo1)

	// 4. Move todo -> backlog refines LifecycleMove(backlog), and re-entering todo requires a second ConfirmRequest.
	wantBack, ok := cardManagementStep(gotTodo1, cardmanagement.LifecycleMove{To: cardmanagement.ColumnBacklog})
	testassert.True(t, ok, "kernel refused todo -> backlog")
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(sTodo1.Entry, root, "backlog", MoveOptions{ExpectedRevision: &sTodo1.Revision})), "todo -> backlog")
	sBack, gotBack := projectSnapshot(t, root, id)
	testassert.Eq(t, gotBack, wantBack, "todo -> backlog refinement: got %+v, want %+v", gotBack, wantBack)
	if _, err := MoveWithOptions(sBack.Entry, root, "todo", MoveOptions{ExpectedRevision: &sBack.Revision}); err == nil {
		t.Fatal("expected plain move to todo after backlog return to fail")
	} else {
		assertBoardErrorCode(t, err, "board.confirmation_required")
	}
	wantTodo2, ok := cardManagementStep(gotBack, confirmEv)
	testassert.True(t, ok, "kernel refused second confirm")
	testassert.NoErr(t, ConfirmRequest(root, id, ConfirmInput{
		ExpectedRevision: sBack.Revision, ConfirmedBy: "Bob", At: time.Now().UTC(),
	}), "second ConfirmRequest")
	_, gotTodo2 := projectSnapshot(t, root, id)
	testassert.False(t, gotTodo2 != wantTodo2 || gotTodo2.ConfirmCount != 2, "second confirm refinement: got %+v, want %+v", gotTodo2, wantTodo2)
}

func TestCardManagementDocumentProtectionAndErrorPriorities(t *testing.T) {
	root := initTestBoard(t)
	reqID, reqSnap := prepareConfirmableRequestCard(t, root, "doc-req")
	ordTarget, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "doc-ord", Title: "Ordinary card", Language: "en",
	})
	testassert.NoErr(t, err)
	ordID := filepath.Base(ordTarget)
	ordSnap, _ := projectSnapshot(t, root, ordID)

	// 1. request.md is refused on a request card with update_hint_request, and allowed on an ordinary card.
	err = UpdateDocument(root, reqID, UpdateOptions{Document: "request.md", Text: "tamper", ExpectedRevision: reqSnap.Revision})
	assertBoardErrorCode(t, err, "board.transaction_managed")
	testassert.Contains(t, err.Error(), tMessage("board.update_hint_request"), "request.md rejection missing hint: %v", err)
	testassert.NoErr(t, UpdateDocument(root, ordID, UpdateOptions{Document: "request.md", Text: "ordinary attachment", ExpectedRevision: ordSnap.Revision}), "ordinary card request.md")

	// 2. Producer-owned paths are rejected with update_hint_managed_path.
	for _, path := range []string{"reviews/run.json", "decisions/d1.json", "dispatches/x.json", "manifest.json", "checkpoint.json", "index.json"} {
		err = UpdateDocument(root, reqID, UpdateOptions{Document: path, Text: "{}", ExpectedRevision: reqSnap.Revision})
		assertBoardErrorCode(t, err, "board.transaction_managed")
		testassert.Contains(t, err.Error(), tMessage("board.update_hint_managed_path"), "managed path %s missing hint: %v", path, err)
	}

	// 3. Archive card and verify exact error priorities:
	//    - non-spec attachment with ContractDecision MUST return board.transaction_invalid (NOT board.archived_final)
	//    - non-spec attachment without ContractDecision MUST return board.archived_final
	//    - direct tx.putBytes on archived spec.md with invalid SIZE MUST return board.archived_final BEFORE taskSize
	ordSnap, _ = projectSnapshot(t, root, ordID)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(ordSnap.Entry, root, "archived", MoveOptions{
		Result: "cancelled", Reason: "stop", Decision: "user", ExpectedRevision: &ordSnap.Revision,
	})), "archive card")
	archSnap, archState := projectSnapshot(t, root, ordID)
	testassert.Eq(t, archState.Column, cardmanagement.ColumnArchived, "column = %d, want archived", archState.Column)
	err = UpdateDocument(root, ordID, UpdateOptions{
		Document: "notes.md", Text: "hi", ExpectedRevision: archSnap.Revision, ContractDecision: "decision-ref",
	})
	assertBoardErrorCode(t, err, "board.transaction_invalid")

	err = UpdateDocument(root, ordID, UpdateOptions{
		Document: "notes.md", Text: "hi", ExpectedRevision: archSnap.Revision,
	})
	assertBoardErrorCode(t, err, "board.archived_final")

	err = WithTransaction(root, LockScope{Tasks: []string{ordID}}, func(tx *Transaction) error {
		return tx.Put(ordID, "spec.md", "# Broken\n\n- SIZE: bogus\n")
	})
	assertBoardErrorCode(t, err, "board.archived_final")

	// 4. Trash card STILL permits UpdateDocument on ordinary attachments (matching CardLifecycle),
	//    while blocking Assign, SetDecisionMode, and RecordDecision.
	trashTarget, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "doc-trash", Title: "Trash card", Language: "en",
	})
	testassert.NoErr(t, err)
	trashID := filepath.Base(trashTarget)
	trashSnap, _ := projectSnapshot(t, root, trashID)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(trashSnap.Entry, root, "trash", MoveOptions{
		Result: "trashed", Reason: "discard", Decision: "user", ExpectedRevision: &trashSnap.Revision,
	})), "trash card")
	trashSnap, _ = projectSnapshot(t, root, trashID)
	testassert.NoErr(t, UpdateDocument(root, trashID, UpdateOptions{
		Document: "notes.md", Text: "still writable in trash", ExpectedRevision: trashSnap.Revision,
	}), "trash attachment update")
}

func tMessage(key string) string { return t(key) }

func TestCardManagementAssignDecisionsAndDuplicateModeThreeWayCompat(t *testing.T) {
	root := initTestBoard(t)
	target, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "feature", Slug: "dec-card", Title: "Decision card", Language: "en",
	})
	testassert.NoErr(t, err)
	id := filepath.Base(target)

	// 1. SetDecisionMode -> assignee refines kernel state.
	_, before := projectSnapshot(t, root, id)
	wantAssignee, ok := cardManagementStep(before, cardmanagement.SetDecisionMode{
		CanonicalID: true, ModeValid: true, Mode: cardmanagement.DecisionModeAssignee, DupDecisionMode: false,
	})
	testassert.True(t, ok, "kernel refused SetDecisionMode(assignee)")
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		return tx.SetDecisionMode(id, DecisionModeAssignee)
	}), "SetDecisionMode(assignee)")
	_, afterAssignee := projectSnapshot(t, root, id)
	testassert.Eq(t, afterAssignee, wantAssignee, "SetDecisionMode refinement: got %+v, want %+v", afterAssignee, wantAssignee)

	// 2. In assignee mode, leader decision is refused (board.decision_reserved) while human succeeds.
	leaderIn := DecisionInput{
		Question: "Pick?", Options: []DecisionOption{{Key: "a", Label: "A"}}, Answer: "a",
		RecordedBy: "leader", Channel: "cli",
		Authorization: &DecisionAuthorization{GrantedBy: "Alice", Wording: "Go ahead", Date: "2026-12-10"},
	}
	humanIn := DecisionInput{
		Question: "Pick?", Options: []DecisionOption{{Key: "a", Label: "A"}}, Answer: "a",
		RecordedBy: "Alice", Channel: "web",
	}
	err = WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		_, err := tx.RecordDecision(id, DecisionLeader, leaderIn, time.Now().UTC())
		return err
	})
	assertBoardErrorCode(t, err, "board.decision_reserved")

	wantHuman1, ok := cardManagementStep(afterAssignee, cardmanagement.RecordDecision{
		CanonicalID: true, Kind: cardmanagement.DecisionKindHuman, DupDecisionMode: false,
		ChannelValid: true, QuestionValid: true, AnswerValid: true, OptionsValid: true, RecordedByValid: true,
	})
	testassert.True(t, ok, "kernel refused human decision in assignee mode")
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		_, err := tx.RecordDecision(id, DecisionHuman, humanIn, time.Now().UTC())
		return err
	}), "human decision in assignee mode")
	_, afterHuman1 := projectSnapshot(t, root, id)
	testassert.Eq(t, afterHuman1, wantHuman1, "human decision refinement: got %+v, want %+v", afterHuman1, wantHuman1)

	// 3. Inject duplicate DECISION_MODE header lines on disk and verify exact three-way behavior:
	//    - SetDecisionMode -> board.transaction_invalid
	//    - RecordDecision(leader) -> board.decision_reserved
	//    - RecordDecision(human) -> ACCEPTED (DecisionCount increments 1 -> 2)
	sDup, _ := projectSnapshot(t, root, id)
	dupText := strings.Replace(sDup.Text, "- DECISION_MODE: assignee", "- DECISION_MODE: leader\n- DECISION_MODE: leader", 1)
	testassert.NoErr(t, os.WriteFile(sDup.Entry.Document, []byte(dupText), 0o644))
	err = WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		return tx.SetDecisionMode(id, DecisionModeLeader)
	})
	assertBoardErrorCode(t, err, "board.transaction_invalid")

	err = WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		_, err := tx.RecordDecision(id, DecisionLeader, leaderIn, time.Now().UTC())
		return err
	})
	assertBoardErrorCode(t, err, "board.decision_reserved")

	_, beforeDupHuman := projectSnapshot(t, root, id)
	wantDupHuman, ok := cardManagementStep(beforeDupHuman, cardmanagement.RecordDecision{
		CanonicalID: true, Kind: cardmanagement.DecisionKindHuman, DupDecisionMode: true,
		ChannelValid: true, QuestionValid: true, AnswerValid: true, OptionsValid: true, RecordedByValid: true,
	})
	testassert.True(t, ok, "kernel refused human decision on duplicate DECISION_MODE")
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		_, err := tx.RecordDecision(id, DecisionHuman, humanIn, time.Now().UTC())
		return err
	}), "human decision on duplicate DECISION_MODE")
	_, afterDupHuman := projectSnapshot(t, root, id)
	testassert.False(t, afterDupHuman != wantDupHuman || afterDupHuman.DecisionCount != 2, "dup human decision refinement: got %+v, want %+v", afterDupHuman, wantDupHuman)

	// 4. Final states (archived and trash) block Assign, SetDecisionMode, and RecordDecision.
	for _, tc := range []struct {
		state      string
		result     string
		assignCode string
		decCode    string
	}{
		{"archived", "cancelled", "board.archived_final", "board.archived_final"},
		{"trash", "trashed", "board.assign_trash", "board.decision_trash"},
	} {
		tTarget, err := NewTaskWithTransaction(root, NewTaskInput{
			Kind: "chore", Slug: "fin-" + tc.state, Title: "Final " + tc.state, Language: "en",
		})
		testassert.NoErr(t, err)
		fid := filepath.Base(tTarget)
		fsnap, _ := projectSnapshot(t, root, fid)
		testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(fsnap.Entry, root, tc.state, MoveOptions{
			Result: tc.result, Reason: "end", Decision: "user", ExpectedRevision: &fsnap.Revision,
		})))
		assertBoardErrorCode(t, Assign(root, fid, "Alice", nil, TransactionExtension{}), tc.assignCode)
		err = WithTransaction(root, LockScope{Tasks: []string{fid}}, func(tx *Transaction) error {
			return tx.SetDecisionMode(fid, DecisionModeAssignee)
		})
		assertBoardErrorCode(t, err, tc.decCode)
		err = WithTransaction(root, LockScope{Tasks: []string{fid}}, func(tx *Transaction) error {
			_, err := tx.RecordDecision(fid, DecisionHuman, humanIn, time.Now().UTC())
			return err
		})
		assertBoardErrorCode(t, err, tc.decCode)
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
		_, err := NewTaskWithTransaction(root, NewTaskInput{Kind: "feature", Slug: "bad-title", Title: "line1\nline2", Language: "en"})
		assertBoardErrorCode(t, err, "board.title_must_not_be_empty_or_contain_newlines")

		withWeakenedKernel(t, func(s cardmanagement.State, e cardmanagement.Event) (cardmanagement.State, bool) {
			if ev, ok := e.(cardmanagement.CreateCard); ok {
				ev.TitleValid = true
				return defaultCardManagementStep(s, ev)
			}
			return defaultCardManagementStep(s, e)
		})
		testassert.NoErr(t, testassert.ErrOf(NewTaskWithTransaction(root, NewTaskInput{Kind: "feature", Slug: "bad-title", Title: "line1\nline2", Language: "en"})), "dropping TitleValid did not bypass NewTaskWithTransaction guard")
	})

	// 2. UpdateDocument rejects managed-field edits via PutDocument.SpecContentOk;
	// dropping SpecContentOk in the kernel lets UpdateDocument write the edited OWNER.
	t.Run("update_managed_field_guard", func(t *testing.T) {
		root := tempBoard(t)
		target, err := NewTaskWithTransaction(root, NewTaskInput{Kind: "feature", Slug: "managed-owner", Title: "Managed", Language: "en"})
		testassert.NoErr(t, err)
		id := filepath.Base(target)
		snap, _ := projectSnapshot(t, root, id)
		edited := strings.Replace(snap.Text, "- OWNER:", "- OWNER: spoofed-agent", 1)
		err = UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: edited, ExpectedRevision: snap.Revision})
		assertBoardErrorCode(t, err, "board.transaction_managed")

		withWeakenedKernel(t, func(s cardmanagement.State, e cardmanagement.Event) (cardmanagement.State, bool) {
			if ev, ok := e.(cardmanagement.PutDocument); ok {
				ev.SpecContentOk = true
				return defaultCardManagementStep(s, ev)
			}
			return defaultCardManagementStep(s, e)
		})
		testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: edited, ExpectedRevision: snap.Revision}), "dropping SpecContentOk did not bypass managed-field guard")
	})

	// 3. UpdateDocument rejects checkpointed TASK_GROUP changes via PutDocument.SpecContentOk;
	// dropping SpecContentOk lets UpdateDocument write the regrouped spec.md.
	t.Run("update_checkpointed_regroup_guard", func(t *testing.T) {
		root := tempBoard(t)
		const groupID = "20261210-cp-group"
		target, err := NewTaskWithTransaction(root, NewTaskInput{Kind: "feature", Slug: "regroup-card", Title: "Grouped", Language: "en"})
		testassert.NoErr(t, err)
		id := filepath.Base(target)
		snap, _ := projectSnapshot(t, root, id)
		cpPath := control(root, "groups", groupID, "checkpoint.json")
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(cpPath), 0o700))
		testassert.NoErr(t, os.WriteFile(cpPath, []byte(`{"schema":1}`), 0o600))
		regrouped := strings.Replace(snap.Text, "- TASK_GROUP:", "- TASK_GROUP: "+groupID, 1)
		err = UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: regrouped, ExpectedRevision: snap.Revision})
		assertBoardErrorCode(t, err, "board.update_group_checkpointed")

		withWeakenedKernel(t, func(s cardmanagement.State, e cardmanagement.Event) (cardmanagement.State, bool) {
			if ev, ok := e.(cardmanagement.PutDocument); ok {
				ev.SpecContentOk = true
				return defaultCardManagementStep(s, ev)
			}
			return defaultCardManagementStep(s, e)
		})
		testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: regrouped, ExpectedRevision: snap.Revision}), "dropping SpecContentOk did not bypass checkpointed regroup guard")
	})

	// 4. UpdateDocument rejects producer-owned paths via PutDocument.PathKind;
	// dropping PathKind to ordinary lets UpdateDocument write reviews/r1.json.
	t.Run("update_producer_path_guard", func(t *testing.T) {
		root := tempBoard(t)
		target, err := NewTaskWithTransaction(root, NewTaskInput{Kind: "feature", Slug: "prod-path", Title: "Prod", Language: "en", Large: true})
		testassert.NoErr(t, err)
		id := filepath.Base(target)
		snap, _ := projectSnapshot(t, root, id)
		err = UpdateDocument(root, id, UpdateOptions{Document: "reviews/r1.json", Text: "{}", ExpectedRevision: snap.Revision})
		assertBoardErrorCode(t, err, "board.transaction_managed")

		withWeakenedKernel(t, func(s cardmanagement.State, e cardmanagement.Event) (cardmanagement.State, bool) {
			if ev, ok := e.(cardmanagement.PutDocument); ok {
				ev.PathKind = cardmanagement.DocPathKindOrdinary
				return defaultCardManagementStep(s, ev)
			}
			return defaultCardManagementStep(s, e)
		})
		testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "reviews/r1.json", Text: "{}", ExpectedRevision: snap.Revision}), "dropping PathKind did not bypass producer-owned path guard")
	})

	// 5. Assign rejects invalid assignee names via AssignCard.AssigneeValid;
	// dropping AssigneeValid lets Assign proceed past the input guard.
	t.Run("assign_input_guard", func(t *testing.T) {
		root := tempBoard(t)
		target, err := NewTaskWithTransaction(root, NewTaskInput{Kind: "feature", Slug: "assign-ctl", Title: "Assign", Language: "en"})
		testassert.NoErr(t, err)
		id := filepath.Base(target)
		err = Assign(root, id, "bad\nname", nil, TransactionExtension{})
		assertBoardErrorCode(t, err, "board.person_field_invalid")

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
	dir := filepath.Join(root, state, id)
	testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	text := "# " + id + "\n\n- TYPE: Chore\n- SIZE: small\n" + metadata +
		"\n## GOAL\n\ngoal\n\n## DISCUSSION\n\n" + discussion + "\n"
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "spec.md"), []byte(text), 0o644))
}

// memberOfTarget is a well-formed member of the group under test.
func memberOfTarget(t *testing.T, root, id string) {
	t.Helper()
	writeGroupCard(t, root, "todo", id, "- TASK_GROUP: "+membershipTargetGroup+"\n", "notes")
}

func TestErrForRulesOutCardsOfOtherGroups(t *testing.T) {
	resetLang(t)
	cases := []struct {
		name       string
		metadata   string
		discussion string
		blocks     bool
	}{
		{
			name:       "invalid syntax cannot name a legal group",
			metadata:   "- TASK_GROUP: not a group id\n",
			discussion: "notes",
		},
		{
			name:       "duplicate lines naming other groups",
			metadata:   "- TASK_GROUP: 20260920-other-group\n- TASK_GROUP: 20260920-third-group\n",
			discussion: "notes",
		},
		{
			name:       "duplicate lines naming the target group",
			metadata:   "- TASK_GROUP: 20260920-other-group\n- TASK_GROUP: " + membershipTargetGroup + "\n",
			discussion: "notes",
			blocks:     true,
		},
		{
			// TaskGroupFrom falls back to the discussion value when the metadata
			// value is empty, so an empty duplicate line still hides a member.
			name:       "duplicate empty lines with a legacy discussion group",
			metadata:   "- TASK_GROUP:\n- TASK_GROUP:\n",
			discussion: "TASK_GROUP: " + membershipTargetGroup,
			blocks:     true,
		},
		{
			name:       "duplicate empty lines with a legacy value of another group",
			metadata:   "- TASK_GROUP:\n- TASK_GROUP:\n",
			discussion: "TASK_GROUP: 20260920-other-group",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			root := tempBoard(t)
			memberOfTarget(t, root, "20260920-member-one-task")
			memberOfTarget(t, root, "20260920-member-two-task")
			writeGroupCard(t, root, "backlog", "20260920-broken-task", testCase.metadata, testCase.discussion)

			scanned, err := Scan(root)
			testassert.NoErr(t, err)
			membership := scanned.GroupMembership()
			testassert.NotNil(t, membership.ErrFor(), "unscoped check lost the problem")
			err = membership.ErrFor(membershipTargetGroup)
			if testCase.blocks {
				testassert.Err(t, err, "ownership that could hide a member did not block")
				return
			}
			testassert.NoErr(t, err, "unrelated card blocked the expansion")
			members := membership.Groups[membershipTargetGroup]
			testassert.False(t, len(members) != 2 || members[0] != "20260920-member-one-task" || members[1] != "20260920-member-two-task", "members changed under narrowing: %v", members)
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
	scanned, err := Scan(root)
	testassert.NoErr(t, err)
	err = scanned.GroupMembership().ErrFor(membershipTargetGroup)
	testassert.Err(t, err, "unknown ownership did not block")
	testassert.Contains(t, err.Error(), "20260920-empty-task", "diagnostics lost: %v", err)
}

func TestErrForKeepsDuplicateTaskIDsBlocking(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	memberOfTarget(t, root, "20260920-member-one-task")
	writeGroupCard(t, root, "backlog", "20260920-copied-task", "- TASK_GROUP: 20260920-other-group\n", "notes")
	writeGroupCard(t, root, "todo", "20260920-copied-task", "- TASK_GROUP: 20260920-other-group\n", "notes")
	scanned, err := Scan(root)
	testassert.NoErr(t, err)
	err = scanned.GroupMembership().ErrFor(membershipTargetGroup)
	testassert.Err(t, err, "a duplicate task ID did not block")
	testassert.Contains(t, err.Error(), "20260920-copied-task", "diagnostics lost: %v", err)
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
	if p, err := IntegrationReviewProgress(w.root, w.second); err == nil || !strings.Contains(err.Error(), "tracked execution plan missing") || p.Status == "excluded" {
		t.Fatalf("tracked plan loss: %+v %v", p, err)
	}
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

package board

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
)

func initTestBoard(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, col := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		if err := os.MkdirAll(filepath.Join(root, col), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func assertBoardErrorCode(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected board error %q, got nil", want)
	}
	var be *Error
	if !errors.As(err, &be) {
		t.Fatalf("expected *board.Error %q, got %T: %v", want, err, err)
	}
	if be.Code != want {
		t.Fatalf("error code = %q, want %q (message: %s)", be.Code, want, be.Message)
	}
}

func projectSnapshot(t *testing.T, root, id string) (Snapshot, cardmanagement.State) {
	t.Helper()
	s, err := ReadSnapshot(root, id)
	if err != nil {
		t.Fatalf("ReadSnapshot(%s): %v", id, err)
	}
	ks, ok := projectCardManagement(s)
	if !ok {
		t.Fatalf("projectCardManagement(%s) failed for state %q", id, s.Entry.State)
	}
	return s, ks
}

func prepareConfirmableRequestCard(t *testing.T, root, slug string) (string, Snapshot) {
	t.Helper()
	target, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "feature", Slug: slug, Title: "Confirmable request", Language: "en",
		Submitter: "Alice", Description: "Original request text",
	})
	if err != nil {
		t.Fatal(err)
	}
	id := filepath.Base(target)
	s, err := ReadSnapshot(root, id)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(s.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}); err != nil {
		t.Fatal(err)
	}
	s, err = ReadSnapshot(root, id)
	if err != nil {
		t.Fatal(err)
	}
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
	if !ok || gotCreate != wantCreate {
		t.Fatalf("create refinement mismatch: got %+v, want %+v (ok=%v)", gotCreate, wantCreate, ok)
	}

	// 2. Plain move backlog -> todo on request card is refused and projection stays unchanged.
	if _, err := MoveWithOptions(s0.Entry, root, "todo", MoveOptions{ExpectedRevision: &s0.Revision}); err == nil {
		t.Fatal("expected plain backlog -> todo on request card to fail")
	} else {
		assertBoardErrorCode(t, err, "board.confirmation_required")
	}
	_, afterPlainRefusal := projectSnapshot(t, root, id)
	if afterPlainRefusal != gotCreate {
		t.Fatalf("refused plain move mutated projection: got %+v, want %+v", afterPlainRefusal, gotCreate)
	}

	// 3. First ConfirmRequest transitions backlog -> todo and increments ConfirmCount 0 -> 1.
	confirmEv := cardmanagement.ConfirmRequest{
		CanonicalID: true, ExpectedRevNonZero: true, RevisionMatch: true,
		ActorPresent: true, HasCardReview: true, HasSubmitterQuestions: false,
	}
	wantTodo1, ok := cardManagementStep(gotCreate, confirmEv)
	if !ok {
		t.Fatal("kernel refused valid first confirm")
	}
	if err := ConfirmRequest(root, id, ConfirmInput{
		ExpectedRevision: s0.Revision, ConfirmedBy: "Alice", At: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("first ConfirmRequest: %v", err)
	}
	sTodo1, gotTodo1 := projectSnapshot(t, root, id)
	if gotTodo1 != wantTodo1 {
		t.Fatalf("first confirm refinement: got %+v, want %+v", gotTodo1, wantTodo1)
	}

	// 4. Move todo -> backlog refines LifecycleMove(backlog), and re-entering todo requires a second ConfirmRequest.
	wantBack, ok := cardManagementStep(gotTodo1, cardmanagement.LifecycleMove{To: cardmanagement.ColumnBacklog})
	if !ok {
		t.Fatal("kernel refused todo -> backlog")
	}
	if _, err := MoveWithOptions(sTodo1.Entry, root, "backlog", MoveOptions{ExpectedRevision: &sTodo1.Revision}); err != nil {
		t.Fatalf("todo -> backlog: %v", err)
	}
	sBack, gotBack := projectSnapshot(t, root, id)
	if gotBack != wantBack {
		t.Fatalf("todo -> backlog refinement: got %+v, want %+v", gotBack, wantBack)
	}
	if _, err := MoveWithOptions(sBack.Entry, root, "todo", MoveOptions{ExpectedRevision: &sBack.Revision}); err == nil {
		t.Fatal("expected plain move to todo after backlog return to fail")
	} else {
		assertBoardErrorCode(t, err, "board.confirmation_required")
	}
	wantTodo2, ok := cardManagementStep(gotBack, confirmEv)
	if !ok {
		t.Fatal("kernel refused second confirm")
	}
	if err := ConfirmRequest(root, id, ConfirmInput{
		ExpectedRevision: sBack.Revision, ConfirmedBy: "Bob", At: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("second ConfirmRequest: %v", err)
	}
	_, gotTodo2 := projectSnapshot(t, root, id)
	if gotTodo2 != wantTodo2 || gotTodo2.ConfirmCount != 2 {
		t.Fatalf("second confirm refinement: got %+v, want %+v", gotTodo2, wantTodo2)
	}
}

func TestCardManagementDocumentProtectionAndErrorPriorities(t *testing.T) {
	root := initTestBoard(t)
	reqID, reqSnap := prepareConfirmableRequestCard(t, root, "doc-req")
	ordTarget, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "chore", Slug: "doc-ord", Title: "Ordinary card", Language: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	ordID := filepath.Base(ordTarget)
	ordSnap, _ := projectSnapshot(t, root, ordID)

	// 1. request.md is refused on a request card with update_hint_request, and allowed on an ordinary card.
	err = UpdateDocument(root, reqID, UpdateOptions{Document: "request.md", Text: "tamper", ExpectedRevision: reqSnap.Revision})
	assertBoardErrorCode(t, err, "board.transaction_managed")
	if !strings.Contains(err.Error(), tMessage("board.update_hint_request")) {
		t.Fatalf("request.md rejection missing hint: %v", err)
	}
	if err := UpdateDocument(root, ordID, UpdateOptions{Document: "request.md", Text: "ordinary attachment", ExpectedRevision: ordSnap.Revision}); err != nil {
		t.Fatalf("ordinary card request.md failed: %v", err)
	}

	// 2. Producer-owned paths are rejected with update_hint_managed_path.
	for _, path := range []string{"reviews/run.json", "decisions/d1.json", "dispatches/x.json", "manifest.json", "checkpoint.json", "index.json"} {
		err = UpdateDocument(root, reqID, UpdateOptions{Document: path, Text: "{}", ExpectedRevision: reqSnap.Revision})
		assertBoardErrorCode(t, err, "board.transaction_managed")
		if !strings.Contains(err.Error(), tMessage("board.update_hint_managed_path")) {
			t.Fatalf("managed path %s missing hint: %v", path, err)
		}
	}

	// 3. Archive card and verify exact error priorities:
	//    - non-spec attachment with ContractDecision MUST return board.transaction_invalid (NOT board.archived_final)
	//    - non-spec attachment without ContractDecision MUST return board.archived_final
	//    - direct tx.putBytes on archived spec.md with invalid SIZE MUST return board.archived_final BEFORE taskSize
	ordSnap, _ = projectSnapshot(t, root, ordID)
	if _, err := MoveWithOptions(ordSnap.Entry, root, "archived", MoveOptions{
		Result: "cancelled", Reason: "stop", Decision: "user", ExpectedRevision: &ordSnap.Revision,
	}); err != nil {
		t.Fatalf("archive card: %v", err)
	}
	archSnap, archState := projectSnapshot(t, root, ordID)
	if archState.Column != cardmanagement.ColumnArchived {
		t.Fatalf("column = %d, want archived", archState.Column)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	trashID := filepath.Base(trashTarget)
	trashSnap, _ := projectSnapshot(t, root, trashID)
	if _, err := MoveWithOptions(trashSnap.Entry, root, "trash", MoveOptions{
		Result: "trashed", Reason: "discard", Decision: "user", ExpectedRevision: &trashSnap.Revision,
	}); err != nil {
		t.Fatalf("trash card: %v", err)
	}
	trashSnap, _ = projectSnapshot(t, root, trashID)
	if err := UpdateDocument(root, trashID, UpdateOptions{
		Document: "notes.md", Text: "still writable in trash", ExpectedRevision: trashSnap.Revision,
	}); err != nil {
		t.Fatalf("trash attachment update failed: %v", err)
	}
}

func tMessage(key string) string { return t(key) }

func TestCardManagementAssignDecisionsAndDuplicateModeThreeWayCompat(t *testing.T) {
	root := initTestBoard(t)
	target, err := NewTaskWithTransaction(root, NewTaskInput{
		Kind: "feature", Slug: "dec-card", Title: "Decision card", Language: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	id := filepath.Base(target)

	// 1. SetDecisionMode -> assignee refines kernel state.
	_, before := projectSnapshot(t, root, id)
	wantAssignee, ok := cardManagementStep(before, cardmanagement.SetDecisionMode{
		CanonicalID: true, ModeValid: true, Mode: cardmanagement.DecisionModeAssignee, DupDecisionMode: false,
	})
	if !ok {
		t.Fatal("kernel refused SetDecisionMode(assignee)")
	}
	if err := WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		return tx.SetDecisionMode(id, DecisionModeAssignee)
	}); err != nil {
		t.Fatalf("SetDecisionMode(assignee): %v", err)
	}
	_, afterAssignee := projectSnapshot(t, root, id)
	if afterAssignee != wantAssignee {
		t.Fatalf("SetDecisionMode refinement: got %+v, want %+v", afterAssignee, wantAssignee)
	}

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
	if !ok {
		t.Fatal("kernel refused human decision in assignee mode")
	}
	if err := WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		_, err := tx.RecordDecision(id, DecisionHuman, humanIn, time.Now().UTC())
		return err
	}); err != nil {
		t.Fatalf("human decision in assignee mode: %v", err)
	}
	_, afterHuman1 := projectSnapshot(t, root, id)
	if afterHuman1 != wantHuman1 {
		t.Fatalf("human decision refinement: got %+v, want %+v", afterHuman1, wantHuman1)
	}

	// 3. Inject duplicate DECISION_MODE header lines on disk and verify exact three-way behavior:
	//    - SetDecisionMode -> board.transaction_invalid
	//    - RecordDecision(leader) -> board.decision_reserved
	//    - RecordDecision(human) -> ACCEPTED (DecisionCount increments 1 -> 2)
	sDup, _ := projectSnapshot(t, root, id)
	dupText := strings.Replace(sDup.Text, "- DECISION_MODE: assignee", "- DECISION_MODE: leader\n- DECISION_MODE: leader", 1)
	if err := os.WriteFile(sDup.Entry.Document, []byte(dupText), 0o644); err != nil {
		t.Fatal(err)
	}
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
	if !ok {
		t.Fatal("kernel refused human decision on duplicate DECISION_MODE")
	}
	if err := WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		_, err := tx.RecordDecision(id, DecisionHuman, humanIn, time.Now().UTC())
		return err
	}); err != nil {
		t.Fatalf("human decision on duplicate DECISION_MODE failed: %v", err)
	}
	_, afterDupHuman := projectSnapshot(t, root, id)
	if afterDupHuman != wantDupHuman || afterDupHuman.DecisionCount != 2 {
		t.Fatalf("dup human decision refinement: got %+v, want %+v", afterDupHuman, wantDupHuman)
	}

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
		if err != nil {
			t.Fatal(err)
		}
		fid := filepath.Base(tTarget)
		fsnap, _ := projectSnapshot(t, root, fid)
		if _, err := MoveWithOptions(fsnap.Entry, root, tc.state, MoveOptions{
			Result: tc.result, Reason: "end", Decision: "user", ExpectedRevision: &fsnap.Revision,
		}); err != nil {
			t.Fatal(err)
		}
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
	if _, ok := cardmanagement.Step(reqBacklog, cardmanagement.LifecycleMove{To: cardmanagement.ColumnTodo}, p); ok {
		t.Fatal("negative control 1a: request card entered todo without confirm")
	}
	reqTodo := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnTodo, IsRequest: true, ConfirmCount: 1}
	if _, ok := cardmanagement.Step(reqTodo, cardmanagement.CheckMoveAppliedToTodo{RevAdvanced: true}, p); ok {
		t.Fatal("negative control 1b: plain move applied() accepted request card in todo")
	}

	// Negative control 2: producer-owned path, request.md on request card, and archived PutDocument MUST refuse.
	basePut := cardmanagement.PutDocument{
		PathMatch: true, DigestMatch: true, Utf8Valid: true, RevisionMatch: true,
		ClaimHolderOk: true, WrapUpOk: true, PathSafe: true, SpecContentOk: true,
	}
	badManaged := basePut
	badManaged.PathKind = cardmanagement.DocPathKindProducerManaged
	if _, ok := cardmanagement.Step(reqBacklog, badManaged, p); ok {
		t.Fatal("negative control 2a: producer-owned path accepted via PutDocument")
	}
	badReqMd := basePut
	badReqMd.PathKind = cardmanagement.DocPathKindRequestMd
	if _, ok := cardmanagement.Step(reqBacklog, badReqMd, p); ok {
		t.Fatal("negative control 2b: request.md accepted on request card")
	}
	archived := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnArchived}
	okOrdinary := basePut
	okOrdinary.PathKind = cardmanagement.DocPathKindOrdinary
	if _, ok := cardmanagement.Step(archived, okOrdinary, p); ok {
		t.Fatal("negative control 2c: archived card accepted PutDocument")
	}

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
	if _, ok := cardmanagement.Step(activeLeader, dupLeader, p); ok {
		t.Fatal("negative control 3a: leader decision accepted with duplicate DECISION_MODE")
	}
	noAuthLeader := leaderBase
	noAuthLeader.HasAuthorization = false
	if _, ok := cardmanagement.Step(activeLeader, noAuthLeader, p); ok {
		t.Fatal("negative control 3b: leader decision accepted without authorization")
	}
	humanWithAuth := leaderBase
	humanWithAuth.Kind = cardmanagement.DecisionKindHuman
	if _, ok := cardmanagement.Step(activeLeader, humanWithAuth, p); ok {
		t.Fatal("negative control 3c: human decision accepted with authorization")
	}

	// Negative control 4: archived and trash MUST refuse AssignCard, SetDecisionMode, and RecordDecision.
	for _, col := range []cardmanagement.Column{cardmanagement.ColumnArchived, cardmanagement.ColumnTrash} {
		fin := cardmanagement.State{Exists: true, Column: col}
		if _, ok := cardmanagement.Step(fin, cardmanagement.AssignCard{CanonicalID: true, AssigneeValid: true, AuthAllowed: true, RevisionMatch: true}, p); ok {
			t.Fatalf("negative control 4a: column %d accepted AssignCard", col)
		}
		if _, ok := cardmanagement.Step(fin, cardmanagement.SetDecisionMode{CanonicalID: true, ModeValid: true, Mode: cardmanagement.DecisionModeAssignee}, p); ok {
			t.Fatalf("negative control 4b: column %d accepted SetDecisionMode", col)
		}
		humanOk := cardmanagement.RecordDecision{
			CanonicalID: true, Kind: cardmanagement.DecisionKindHuman,
			ChannelValid: true, QuestionValid: true, AnswerValid: true, OptionsValid: true, RecordedByValid: true,
		}
		if _, ok := cardmanagement.Step(fin, humanOk, p); ok {
			t.Fatalf("negative control 4c: column %d accepted RecordDecision", col)
		}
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
		if _, err := NewTaskWithTransaction(root, NewTaskInput{Kind: "feature", Slug: "bad-title", Title: "line1\nline2", Language: "en"}); err != nil {
			t.Fatalf("dropping TitleValid did not bypass NewTaskWithTransaction guard: %v", err)
		}
	})

	// 2. UpdateDocument rejects managed-field edits via PutDocument.SpecContentOk;
	// dropping SpecContentOk in the kernel lets UpdateDocument write the edited OWNER.
	t.Run("update_managed_field_guard", func(t *testing.T) {
		root := tempBoard(t)
		target, err := NewTaskWithTransaction(root, NewTaskInput{Kind: "feature", Slug: "managed-owner", Title: "Managed", Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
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
		if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: edited, ExpectedRevision: snap.Revision}); err != nil {
			t.Fatalf("dropping SpecContentOk did not bypass managed-field guard: %v", err)
		}
	})

	// 3. UpdateDocument rejects checkpointed TASK_GROUP changes via PutDocument.SpecContentOk;
	// dropping SpecContentOk lets UpdateDocument write the regrouped spec.md.
	t.Run("update_checkpointed_regroup_guard", func(t *testing.T) {
		root := tempBoard(t)
		const groupID = "20261210-cp-group"
		target, err := NewTaskWithTransaction(root, NewTaskInput{Kind: "feature", Slug: "regroup-card", Title: "Grouped", Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		id := filepath.Base(target)
		snap, _ := projectSnapshot(t, root, id)
		cpPath := control(root, "groups", groupID, "checkpoint.json")
		if err := os.MkdirAll(filepath.Dir(cpPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cpPath, []byte(`{"schema":1}`), 0o600); err != nil {
			t.Fatal(err)
		}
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
		if err := UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: regrouped, ExpectedRevision: snap.Revision}); err != nil {
			t.Fatalf("dropping SpecContentOk did not bypass checkpointed regroup guard: %v", err)
		}
	})

	// 4. UpdateDocument rejects producer-owned paths via PutDocument.PathKind;
	// dropping PathKind to ordinary lets UpdateDocument write reviews/r1.json.
	t.Run("update_producer_path_guard", func(t *testing.T) {
		root := tempBoard(t)
		target, err := NewTaskWithTransaction(root, NewTaskInput{Kind: "feature", Slug: "prod-path", Title: "Prod", Language: "en", Large: true})
		if err != nil {
			t.Fatal(err)
		}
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
		if err := UpdateDocument(root, id, UpdateOptions{Document: "reviews/r1.json", Text: "{}", ExpectedRevision: snap.Revision}); err != nil {
			t.Fatalf("dropping PathKind did not bypass producer-owned path guard: %v", err)
		}
	})

	// 5. Assign rejects invalid assignee names via AssignCard.AssigneeValid;
	// dropping AssigneeValid lets Assign proceed past the input guard.
	t.Run("assign_input_guard", func(t *testing.T) {
		root := tempBoard(t)
		target, err := NewTaskWithTransaction(root, NewTaskInput{Kind: "feature", Slug: "assign-ctl", Title: "Assign", Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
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
		if err := Assign(root, id, "bad\nname", nil, TransactionExtension{}); err != nil {
			t.Fatalf("dropping AssigneeValid did not bypass Assign input guard: %v", err)
		}
	})
}

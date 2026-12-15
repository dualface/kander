package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/boardimport"
)

func TestBoardImportShellRefinesKernel(t *testing.T) {
	p := boardimport.Params{}
	initState := boardimport.Initial(p)

	t.Run("record-layout", func(t *testing.T) {
		serviceClaim := ".kander/groups/00000000-service-group/claims/20261210-a-task.json"
		cases := []struct {
			name    string
			rel     string
			remnant bool
			kander  bool
			known   bool
		}{
			{"ordinary card", "backlog/20261210-a-task/spec.md", false, false, false},
			{"known dispatch record", ".kander/groups/00000000-dispatch-group/d1.json", false, true, true},
			{"atomic remnant under .kander", ".kander/groups/00000000-dispatch-group/.d1.json.42.123456789.tmp", true, true, false},
			{"unknown .kander file", ".kander/groups/00000000-unknown-group/x.json", false, true, false},
			{"v2 service claim", serviceClaim, false, true, false},
		}
		for _, tc := range cases {
			want, ok := boardimport.Step(initState, boardimport.CheckRecordLayout{
				IsAtomicRemnant: tc.remnant,
				UnderKander:     tc.kander,
				KnownRecord:     tc.known,
			}, p)
			if !ok {
				t.Fatalf("%s: kernel unexpectedly refused CheckRecordLayout", tc.name)
			}
			err := checkImportRecordLayout([]string{tc.rel})
			wantReject := want.Layout == boardimport.LayoutDecisionRejectUnknownRecord
			if wantReject != api.IsCode(err, api.CodeBoardRejected) {
				t.Fatalf("%s: layout=%v err=%v", tc.name, want.Layout, err)
			}
		}
	})

	t.Run("choose-import-mode", func(t *testing.T) {
		setupEmptyProject := func(t *testing.T) (*Server, *project) {
			t.Helper()
			s, err := Open(Options{DataDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			info, _, err := s.register(api.RegisterProject{Name: "demo"})
			if err != nil {
				t.Fatal(err)
			}
			proj, err := s.project(info.ID)
			if err != nil {
				t.Fatal(err)
			}
			return s, proj
		}
		source, _ := newImportFixture(t, "incoming")
		snap, err := board.ReadV1Directory(t.Context(), source, nil)
		if err != nil {
			t.Fatal(err)
		}

		_, projEmpty := setupEmptyProject(t)
		wantDirect, _ := boardimport.Step(initState, boardimport.ChooseImportMode{
			TargetHasEntries: false, TargetHasProblems: false, TargetHasPersistentRecord: false,
		}, p)
		var planEmpty sqliteImportPlan
		if err := projEmpty.readTx(t.Context(), func(r *board.ReadTx) error {
			var err error
			planEmpty, err = planSQLiteImport(r, snap, false)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if (wantDirect.Mode == boardimport.ImportModeMerge) != planEmpty.merge {
			t.Fatalf("empty target: kernel mode=%v shell merge=%v", wantDirect.Mode, planEmpty.merge)
		}

		_, projRec := setupEmptyProject(t)
		if err := projRec.writeTx(t.Context(), func(tx *board.Tx) error {
			return tx.PutGroupDocument("00000000-dispatch-group", "existing.json", []byte(`{"task_id":"20261210-a-task"}`))
		}); err != nil {
			t.Fatal(err)
		}
		wantMergeRec, _ := boardimport.Step(initState, boardimport.ChooseImportMode{
			TargetHasEntries: false, TargetHasProblems: false, TargetHasPersistentRecord: true,
		}, p)
		var planRec sqliteImportPlan
		if err := projRec.readTx(t.Context(), func(r *board.ReadTx) error {
			var err error
			planRec, err = planSQLiteImport(r, snap, false)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if (wantMergeRec.Mode == boardimport.ImportModeMerge) != planRec.merge {
			t.Fatalf("persistent record target: kernel mode=%v shell merge=%v", wantMergeRec.Mode, planRec.merge)
		}

		_, projCard := setupEmptyProject(t)
		if err := projCard.writeTx(t.Context(), func(tx *board.Tx) error {
			_, err := tx.NewTask(board.NewTaskInput{Kind: "chore", Slug: "existing", Title: "Existing", Language: "en"})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		wantMergeCard, _ := boardimport.Step(initState, boardimport.ChooseImportMode{
			TargetHasEntries: true, TargetHasProblems: false, TargetHasPersistentRecord: true,
		}, p)
		var planCard sqliteImportPlan
		if err := projCard.readTx(t.Context(), func(r *board.ReadTx) error {
			var err error
			planCard, err = planSQLiteImport(r, snap, false)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if (wantMergeCard.Mode == boardimport.ImportModeMerge) != planCard.merge {
			t.Fatalf("card target: kernel mode=%v shell merge=%v", wantMergeCard.Mode, planCard.merge)
		}
	})

	t.Run("admit-merge-refinement", func(t *testing.T) {
		target, shared := newImportFixture(t, "shared")
		source := filepath.Join(t.TempDir(), "kanban")
		if err := os.CopyFS(source, os.DirFS(target)); err != nil {
			t.Fatal(err)
		}
		editSpec(t, source, "backlog", shared, func(text string) string { return text + "\ndiverged\n" })
		addImportTask(t, source, "fresh")
		s, err := Open(Options{DataDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		proj, _ := importProject(t, s, target)
		snap, err := board.ReadV1Directory(t.Context(), source, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, skip := range []bool{false, true} {
			_, kernelAdmit := boardimport.Step(initState, boardimport.AdmitMerge{
				HasConflicts:  true,
				SkipConflicts: skip,
			}, p)
			var plan sqliteImportPlan
			err := proj.readTx(t.Context(), func(r *board.ReadTx) error {
				var e error
				plan, e = planSQLiteImport(r, snap, skip)
				return e
			})
			if kernelAdmit && err != nil {
				t.Fatalf("skip=%v: kernel admitted but shell failed: %v", skip, err)
			}
			if !kernelAdmit && !api.IsCode(err, api.CodeBoardRejected) {
				t.Fatalf("skip=%v: kernel refused but shell returned %v", skip, err)
			}
			if kernelAdmit && len(plan.addedCards) != 1 {
				t.Fatalf("skip=%v: added=%d, want 1", skip, len(plan.addedCards))
			}
		}
	})
}

func TestImportMergeMultiHopTransitiveClosure(t *testing.T) {
	target, cardA := newImportFixture(t, "hop-a")
	source := filepath.Join(t.TempDir(), "kanban")
	if err := os.CopyFS(source, os.DirFS(target)); err != nil {
		t.Fatal(err)
	}
	editSpec(t, source, "backlog", cardA, func(text string) string { return text + "\nconflicting edit\n" })
	cardB := addImportTask(t, source, "hop-b")
	cardC := addImportTask(t, source, "hop-c")
	cardD := addImportTask(t, source, "hop-d")
	cardE := addImportTask(t, source, "clean-e")

	const planPath = ".kander/groups/00000000-review-archive-group/plans/plan-ab.json"
	writeImportFixture(t, source, planPath, mustJSON(t, map[string]any{"task_ids": []string{cardA, cardB}}))

	const groupPath = ".kander/groups/20261210-hop-group/checkpoint.json"
	writeImportFixture(t, source, groupPath, mustJSON(t, map[string]any{"members": map[string]any{cardB: map[string]any{}, cardC: map[string]any{}}}))

	const batchPath = ".kander/groups/00000000-review-archive-group/batches/batch-cd.json"
	writeImportFixture(t, source, batchPath, mustJSON(t, map[string]any{"task_ids": []string{cardC, cardD}}))

	s, err := Open(Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	proj, _ := importProject(t, s, target)
	beforeDigest := projectSnapshotDigest(t, proj)

	_, err = s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: false}, nil)
	if !api.IsCode(err, api.CodeBoardRejected) {
		t.Fatalf("expected board rejection, got %v", err)
	}
	for _, id := range []string{cardA, cardB, cardC, cardD} {
		if !strings.Contains(err.Error(), id) {
			t.Errorf("strict rejection omitted transitive conflict %s: %v", id, err)
		}
	}
	if strings.Contains(err.Error(), cardE) {
		t.Errorf("strict rejection erroneously listed clean card %s: %v", cardE, err)
	}
	if afterDigest := projectSnapshotDigest(t, proj); afterDigest != beforeDigest {
		t.Fatal("strict rejection modified destination board")
	}

	res, err := s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: true}, nil)
	if err != nil {
		t.Fatalf("skipConflicts merge failed: %v", err)
	}
	if res.AddedTasks != 1 {
		t.Fatalf("AddedTasks=%d, want 1", res.AddedTasks)
	}
	wantSkipped := []api.ImportConflict{
		{Kind: "task", ID: cardA},
		{Kind: "task", ID: cardB},
		{Kind: "task", ID: cardC},
		{Kind: "task", ID: cardD},
	}
	slices.SortFunc(wantSkipped, func(a, b api.ImportConflict) int { return strings.Compare(a.ID, b.ID) })
	if !slices.Equal(res.SkippedConflicts, wantSkipped) {
		t.Fatalf("SkippedConflicts=%+v, want %+v", res.SkippedConflicts, wantSkipped)
	}
	if err := proj.readTx(t.Context(), func(r *board.ReadTx) error {
		if ok, err := r.TaskExists(cardE); err != nil || !ok {
			t.Fatalf("clean card %s was not copied", cardE)
		}
		for _, id := range []string{cardB, cardC, cardD} {
			if ok, err := r.TaskExists(id); err != nil || ok {
				t.Errorf("blocked card was copied: %s", id)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestImportMergeIdenticalCardWithDifferentRecord(t *testing.T) {
	target, cardU := newImportFixture(t, "ident-u")
	source := filepath.Join(t.TempDir(), "kanban")
	if err := os.CopyFS(source, os.DirFS(target)); err != nil {
		t.Fatal(err)
	}
	cardV := addImportTask(t, source, "peer-v")
	cardW := addImportTask(t, source, "clean-w")

	const diffDispatch = ".kander/groups/00000000-dispatch-group/disp-u.json"
	const sharedPlan = ".kander/groups/00000000-review-archive-group/plans/plan-uv.json"
	const onlyUDispatch = ".kander/groups/00000000-dispatch-group/disp-u-only.json"
	writeImportFixture(t, target, diffDispatch, mustJSON(t, map[string]any{"task_id": cardU, "round": 1}))
	writeImportFixture(t, source, diffDispatch, mustJSON(t, map[string]any{"task_id": cardU, "round": 2}))
	writeImportFixture(t, source, sharedPlan, mustJSON(t, map[string]any{"task_ids": []string{cardU, cardV}}))
	writeImportFixture(t, source, onlyUDispatch, mustJSON(t, map[string]any{"task_id": cardU, "round": 3}))

	s, err := Open(Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	proj, _ := importProject(t, s, target)

	res, err := s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: true}, nil)
	if err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	if !slices.Equal(res.ExistingTasks, []string{cardU}) {
		t.Fatalf("ExistingTasks=%v, want [%s]", res.ExistingTasks, cardU)
	}
	wantSkipped := []api.ImportConflict{
		{Kind: "dispatch", ID: "disp-u"},
		{Kind: "task", ID: cardV},
	}
	if !slices.Equal(res.SkippedConflicts, wantSkipped) {
		t.Fatalf("SkippedConflicts=%+v, want %+v (cardU must not be listed as task conflict)", res.SkippedConflicts, wantSkipped)
	}
	if res.AddedTasks != 1 {
		t.Fatalf("AddedTasks=%d, want 1 (only clean-w)", res.AddedTasks)
	}
	if err := proj.readTx(t.Context(), func(r *board.ReadTx) error {
		if ok, err := r.TaskExists(cardW); err != nil || !ok {
			t.Fatalf("clean card %s missing", cardW)
		}
		if ok, err := r.TaskExists(cardV); err != nil || ok {
			t.Errorf("blocked peer card %s was copied", cardV)
		}
		if _, found, err := r.ReadGroupDocument("00000000-dispatch-group", "disp-u-only.json"); err != nil || found {
			t.Errorf("blocked dispatch disp-u-only.json was copied")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestImportMergeOperationRecordAndUnownedRetention(t *testing.T) {
	target, cardA := newImportFixture(t, "op-a")
	source := filepath.Join(t.TempDir(), "kanban")
	if err := os.CopyFS(source, os.DirFS(target)); err != nil {
		t.Fatal(err)
	}
	editSpec(t, source, "backlog", cardA, func(text string) string { return text + "\nchanged\n" })
	cardB := addImportTask(t, source, "op-b")

	const opSharedAB = ".kander/operations/committed/0000000000000010-shared-ab.json"
	const opOnlyBlocked = ".kander/operations/committed/0000000000000011-only-a.json"
	const opUnowned = ".kander/operations/committed/0000000000000012-unowned.json"
	const opRemovedCard = ".kander/operations/committed/0000000000000013-removed.json"
	writeImportFixture(t, source, opSharedAB, mustJSON(t, map[string]any{
		"schema":       1,
		"operation_id": "0000000000000010-shared-ab",
		"phase":        "committed",
		"revisions":    map[string]any{cardA: 1, cardB: 1},
	}))
	writeImportFixture(t, source, opOnlyBlocked, mustJSON(t, map[string]any{
		"schema":       1,
		"operation_id": "0000000000000011-only-a",
		"phase":        "committed",
		"revisions":    map[string]any{cardA: 2},
	}))
	writeImportFixture(t, source, opUnowned, mustJSON(t, map[string]any{
		"schema":       1,
		"operation_id": "0000000000000012-unowned",
		"phase":        "committed",
	}))
	writeImportFixture(t, source, opRemovedCard, mustJSON(t, map[string]any{
		"schema":       1,
		"operation_id": "0000000000000013-removed",
		"phase":        "committed",
		"revisions":    map[string]any{"20260101-deleted-everywhere-task": 1},
	}))

	s, err := Open(Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	proj, _ := importProject(t, s, target)

	res, err := s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: true}, nil)
	if err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	if res.AddedTasks != 1 || !slices.Equal(res.SkippedConflicts, []api.ImportConflict{{Kind: "task", ID: cardA}}) {
		t.Fatalf("unexpected merge result: %+v", res)
	}
	if err := proj.readTx(t.Context(), func(r *board.ReadTx) error {
		if ok, err := r.TaskExists(cardB); err != nil || !ok {
			t.Errorf("expected card %s was not copied", cardB)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestImportMergeOrphanTargetClaimBlocksIncomingCard(t *testing.T) {
	target, _ := newImportFixture(t, "existing")
	source, claimedID := newImportFixture(t, "orphan-claimed")
	safeID := addImportTask(t, source, "safe-new")

	s, err := Open(Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	proj, _ := importProject(t, s, target)
	if err := proj.writeTx(t.Context(), func(tx *board.Tx) error {
		return proj.writeClaimTx(tx, claimRecord{TaskID: claimedID, Generation: 3})
	}); err != nil {
		t.Fatal(err)
	}
	beforeDigest := projectSnapshotDigest(t, proj)

	_, err = s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: false}, nil)
	if !api.IsCode(err, api.CodeBoardRejected) || !strings.Contains(err.Error(), claimedID) {
		t.Fatalf("orphan claim strict rejection: %v", err)
	}
	if afterDigest := projectSnapshotDigest(t, proj); afterDigest != beforeDigest {
		t.Fatal("strict rejection modified destination")
	}

	res, err := s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: true}, nil)
	if err != nil {
		t.Fatalf("skipConflicts merge failed: %v", err)
	}
	if res.AddedTasks != 1 || !slices.Equal(res.SkippedConflicts, []api.ImportConflict{{Kind: "task", ID: claimedID}}) {
		t.Fatalf("unexpected result: %+v", res)
	}
	if err := proj.readTx(t.Context(), func(r *board.ReadTx) error {
		if ok, err := r.TaskExists(safeID); err != nil || !ok {
			t.Fatalf("safe card %s missing", safeID)
		}
		if ok, err := r.TaskExists(claimedID); err != nil || ok {
			t.Fatalf("orphan-claimed card %s was copied", claimedID)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestBoardImportNegativeControls(t *testing.T) {
	p := boardimport.Params{}
	initState := boardimport.Initial(p)

	if _, ok := boardimport.Step(initState, boardimport.AdmitMerge{HasConflicts: true, SkipConflicts: false}, p); ok {
		t.Fatal("AdmitMerge accepted conflicts with SkipConflicts=false")
	}
	if _, ok := boardimport.Step(initState, boardimport.AdmitMerge{HasConflicts: true, SkipConflicts: true}, p); !ok {
		t.Fatal("AdmitMerge refused conflicts with SkipConflicts=true")
	}

	nonOp, _ := boardimport.Step(initState, boardimport.PropagateShared{
		RecordSame: false, IsOperation: false, AnyOwnerBlocked: true,
		TargetInSource: true, TargetIdentical: false, TargetBlocked: false,
	}, p)
	opRec, _ := boardimport.Step(initState, boardimport.PropagateShared{
		RecordSame: false, IsOperation: true, AnyOwnerBlocked: true,
		TargetInSource: true, TargetIdentical: false, TargetBlocked: false,
	}, p)
	sameRec, _ := boardimport.Step(initState, boardimport.PropagateShared{
		RecordSame: true, IsOperation: false, AnyOwnerBlocked: true,
		TargetInSource: true, TargetIdentical: false, TargetBlocked: false,
	}, p)
	if !nonOp.Changed || !nonOp.CardBlocked {
		t.Fatalf("non-operation non-same record failed to propagate: %+v", nonOp)
	}
	if opRec.Changed || opRec.CardBlocked || sameRec.Changed || sameRec.CardBlocked {
		t.Fatalf("operation or same record erroneously propagated: op=%+v same=%+v", opRec, sameRec)
	}

	direct, _ := boardimport.Step(initState, boardimport.PropagateDirectConflict{
		OwnerInSource: true, OwnerIdentical: true, OwnerBlocked: false,
	}, p)
	if !direct.CardIdentical || !direct.CardBlocked {
		t.Fatalf("PropagateDirectConflict broke dual-flag semantics: %+v", direct)
	}
	conflict, _ := boardimport.Step(initState, boardimport.CardConflict{Blocked: direct.CardBlocked, Identical: direct.CardIdentical}, p)
	sel, _ := boardimport.Step(initState, boardimport.SelectCard{Identical: direct.CardIdentical, Blocked: direct.CardBlocked}, p)
	if conflict.CardIsConflict || sel.CardAction != boardimport.CardActionExisting || sel.KeepDefaulted {
		t.Fatalf("dual-flag card misclassified: conflict=%+v select=%+v", conflict, sel)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
